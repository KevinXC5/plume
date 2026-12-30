package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
	"github.com/KevinXC5/plume/internal/version"
)

const (
	maxRequestBodyBytes = 4 << 20
	defaultListLimit    = 50
	maxListLimit        = 500
	defaultShowMaxChars = 8000
	maxShowMaxChars     = 100000
)

var (
	htmlScriptStyleRe = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	htmlBreakRe       = regexp.MustCompile(`(?i)</?(br|p|div|li|tr|h[1-6]|blockquote)[^>]*>`)
	htmlTagRe         = regexp.MustCompile(`(?s)<[^>]+>`)
	multiNewlineRe    = regexp.MustCompile(`\n{3,}`)
)

// Server 是内置在 Plume GUI 进程中的本地 HTTP/JSON 控制服务（仅监听 127.0.0.1）。
// 默认处于关闭状态，仅在用户主动选择 readonly / organize 档位时启动并写入 plume.run.json。
type Server struct {
	eng           *mail.Engine
	runtimePath   string
	token         string
	addr          string
	ln            net.Listener
	httpSrv       *http.Server
	onDataChanged func()

	mu     sync.RWMutex
	mode   string
	closed bool
}

// ServerOptions 控制服务配置项。
type ServerOptions struct {
	RuntimePath   string
	ListenAddr    string // 默认 127.0.0.1:0
	Mode          string // "readonly" | "organize"
	OnDataChanged func()
}

// DefaultRuntimeFilePath 返回当前环境下的默认运行时发现文件路径。
func DefaultRuntimeFilePath(dataDir string) string {
	if custom := strings.TrimSpace(os.Getenv("PLUME_RUN_FILE")); custom != "" {
		return custom
	}
	if d := strings.TrimSpace(dataDir); d != "" {
		return filepath.Join(d, runtimeFileName)
	}
	if envDir := strings.TrimSpace(os.Getenv("PLUME_DATA_DIR")); envDir != "" {
		return filepath.Join(envDir, runtimeFileName)
	}
	return filepath.Join(store.DefaultDir(), runtimeFileName)
}

// StartServer 启动本地控制服务并原子写入权限为 0600 的 plume.run.json。
func StartServer(eng *mail.Engine, opts ServerOptions) (*Server, error) {
	if eng == nil {
		return nil, errors.New("邮件引擎未初始化")
	}
	mode := store.NormalizeCLIAccessMode(opts.Mode)
	if mode == store.CLIAccessOff {
		return nil, errors.New("CLI 访问模式为关闭，不启动控制服务")
	}
	listenAddr := strings.TrimSpace(opts.ListenAddr)
	if listenAddr == "" {
		listenAddr = "127.0.0.1:0"
	}
	rtPath := strings.TrimSpace(opts.RuntimePath)
	if rtPath == "" {
		if eng.Store() != nil {
			rtPath = eng.Store().ControlRuntimePath()
		} else {
			rtPath = DefaultRuntimeFilePath("")
		}
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("生成本地控制令牌失败: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("监听本地控制端口失败 (%s): %w", listenAddr, err)
	}

	s := &Server{
		eng:           eng,
		runtimePath:   rtPath,
		token:         token,
		addr:          ln.Addr().String(),
		ln:            ln,
		mode:          mode,
		onDataChanged: opts.OnDataChanged,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/status", s.withAuth(false, s.handleStatus))
	mux.HandleFunc("/v1/accounts", s.withAuth(false, s.handleAccounts))
	mux.HandleFunc("/v1/folders", s.withAuth(false, s.handleFolders))
	mux.HandleFunc("/v1/sync", s.withAuth(false, s.handleSync))
	mux.HandleFunc("/v1/messages", s.withAuth(false, s.handleListMessages))
	mux.HandleFunc("/v1/search", s.withAuth(false, s.handleSearchMessages))
	mux.HandleFunc("/v1/messages/show", s.withAuth(false, s.handleShowMessage))
	mux.HandleFunc("/v1/rules", s.withAuth(false, s.handleListRules))

	// 以下写操作仅在 organize 模式下放行，readonly 模式统一拒绝（403）
	mux.HandleFunc("/v1/folders/create", s.withAuth(true, s.handleCreateFolder))
	mux.HandleFunc("/v1/folders/rename", s.withAuth(true, s.handleRenameFolder))
	mux.HandleFunc("/v1/messages/move", s.withAuth(true, s.handleMoveMessages))
	mux.HandleFunc("/v1/messages/archive", s.withAuth(true, s.handleArchiveMessages))
	mux.HandleFunc("/v1/messages/mark", s.withAuth(true, s.handleMarkMessages))
	mux.HandleFunc("/v1/messages/trash", s.withAuth(true, s.handleTrashMessages))
	mux.HandleFunc("/v1/messages/restore", s.withAuth(true, s.handleRestoreMessages))
	mux.HandleFunc("/v1/rules/add", s.withAuth(true, s.handleAddRule))
	mux.HandleFunc("/v1/rules/toggle", s.withAuth(true, s.handleToggleRule))
	mux.HandleFunc("/v1/rules/apply", s.withAuth(true, s.handleApplyRule))
	mux.HandleFunc("/v1/rules/delete", s.withAuth(true, s.handleDeleteRule))

	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.mu.Lock()
	err = s.writeRuntimeFileLocked()
	s.mu.Unlock()
	if err != nil {
		_ = ln.Close()
		return nil, err
	}

	go func() {
		if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[control] 本地控制服务异常退出: %v", err)
		}
	}()
	log.Printf("[control] 本地 CLI 控制服务已启动 (addr=%s, mode=%s)", s.addr, mode)
	return s, nil
}

// Addr 返回当前实际监听地址（如 127.0.0.1:54321）。
func (s *Server) Addr() string {
	if s == nil {
		return ""
	}
	return s.addr
}

// RuntimePath 返回当前运行时发现文件路径。
func (s *Server) RuntimePath() string {
	if s == nil {
		return ""
	}
	return s.runtimePath
}

// Mode 返回当前生效权限档位。
func (s *Server) Mode() string {
	if s == nil {
		return store.CLIAccessOff
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return store.CLIAccessOff
	}
	return s.mode
}

// SetMode 在服务运行期间热切换只读与整理权限，并同步更新 plume.run.json。
func (s *Server) SetMode(mode string) error {
	if s == nil {
		return nil
	}
	norm := store.NormalizeCLIAccessMode(mode)
	if norm == store.CLIAccessOff {
		return s.Close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("本地控制服务已关闭")
	}
	s.mode = norm
	return s.writeRuntimeFileLocked()
}

// Close 立即停止监听并删除 plume.run.json（确保仅清理本进程写入的发现文件）。
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mode = store.CLIAccessOff
	srv := s.httpSrv
	if s.runtimePath != "" {
		if cur, err := readRuntimeFile(s.runtimePath); err == nil && cur.Token == s.token {
			_ = os.Remove(s.runtimePath)
		}
	}
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	log.Printf("[control] 本地 CLI 控制服务已关闭")
	return nil
}

func (s *Server) writeRuntimeFileLocked() error {
	if strings.TrimSpace(s.runtimePath) == "" || s.closed {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.runtimePath), 0o700); err != nil {
		return fmt.Errorf("创建运行时目录失败: %w", err)
	}
	info := RuntimeInfo{
		PID:       os.Getpid(),
		Addr:      s.addr,
		Token:     s.token,
		Mode:      s.mode,
		Version:   version.Version,
		StartedAt: time.Now().Unix(),
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.runtimePath), ".plume-run-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.runtimePath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Server) notifyChanged() {
	if s.onDataChanged != nil {
		s.onDataChanged()
	}
}

func (s *Server) withAuth(requireOrganize bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 本地 CLI 客户端不携带浏览器 Origin；显式拦截跨站浏览器请求作为纵深防御
		if strings.TrimSpace(r.Header.Get("Origin")) != "" {
			writeErrorJSON(w, http.StatusForbidden, "禁止携带浏览器 Origin 访问本地控制接口")
			return
		}
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if !strings.HasPrefix(auth, prefix) {
			writeErrorJSON(w, http.StatusUnauthorized, "缺少本地控制鉴权令牌")
			return
		}
		got := strings.TrimSpace(strings.TrimPrefix(auth, prefix))
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			writeErrorJSON(w, http.StatusUnauthorized, "本地控制鉴权令牌无效")
			return
		}

		mode := s.Mode()
		if mode == store.CLIAccessOff {
			writeErrorJSON(w, http.StatusServiceUnavailable, "Plume 本地 CLI 访问已关闭")
			return
		}
		if requireOrganize && mode != store.CLIAccessOrganize {
			writeErrorJSON(w, http.StatusForbidden, "当前处于「仅读取与同步」模式，禁止执行修改操作；请在 Plume 设置 → AI 助手 中切换为「允许整理与建规则」")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	accts := s.eng.Accounts()
	msgs := s.eng.AllMessages()
	rules := s.eng.Rules("")
	writeJSON(w, http.StatusOK, StatusResponse{
		Running:        true,
		PID:            os.Getpid(),
		Version:        version.Version,
		Mode:           s.Mode(),
		Addr:           s.addr,
		AccountCount:   len(accts),
		CachedMessages: len(msgs),
		RuleCount:      len(rules),
	})
}

func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	accts := s.eng.Accounts()
	items := make([]AccountItem, 0, len(accts))
	for _, a := range accts {
		items = append(items, AccountItem{
			ID:          a.ID,
			Provider:    string(a.Provider),
			Email:       a.Email,
			DisplayName: a.DisplayName,
			Label:       a.Label,
			IsDefault:   a.IsDefault,
			LastSyncAt:  a.LastSyncAt,
			LastError:   a.LastError,
		})
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleFolders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	acctFilter := strings.TrimSpace(r.URL.Query().Get("account"))
	accts, err := s.selectAccounts(acctFilter)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}

	allMsgs := s.eng.AllMessages()
	loadedByFolder := map[string]int{}
	for _, msg := range allMsgs {
		for _, fid := range messageFolderKeys(msg) {
			loadedByFolder[msg.AccountID+"\x00"+strings.ToLower(fid)]++
		}
	}

	var out []FolderItem
	for _, a := range accts {
		for _, f := range s.eng.FoldersFor(a.ID) {
			page := s.eng.FolderPage(a.ID, f.ID)
			loaded := page.LoadedMessages
			if loaded == 0 {
				loaded = loadedByFolder[a.ID+"\x00"+strings.ToLower(f.ID)]
			}
			hasMore := page.HasMore
			if !hasMore && f.Total > 0 && loaded < f.Total {
				hasMore = true
			}
			out = append(out, FolderItem{
				ID:           f.ID,
				AccountID:    a.ID,
				AccountEmail: a.Email,
				Name:         f.Name,
				Role:         string(f.Role),
				Unread:       f.Unread,
				Total:        f.Total,
				RemoteTotal:  page.TotalMessages,
				LoadedCount:  loaded,
				HasMore:      hasMore,
				LastSyncedAt: f.LastSyncedAt,
			})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req SyncRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}

	accts, err := s.selectAccounts(req.Account)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(accts) == 0 {
		writeJSON(w, http.StatusOK, SyncResponse{Mode: "incremental"})
		return
	}

	ctx := r.Context()
	start := time.Now()
	if req.All {
		var targets []mail.FolderSyncTarget
		for _, a := range accts {
			if strings.TrimSpace(req.Folder) != "" {
				fid, ferr := s.resolveFolderID(a.ID, req.Folder)
				if ferr != nil {
					writeErrorJSON(w, http.StatusBadRequest, ferr.Error())
					return
				}
				targets = append(targets, mail.FolderSyncTarget{AccountID: a.ID, FolderID: fid})
				continue
			}
			if req.AllFolders {
				folders := s.eng.FoldersFor(a.ID)
				if len(folders) == 0 {
					targets = append(targets, mail.FolderSyncTarget{AccountID: a.ID, FolderID: "INBOX"})
					continue
				}
				for _, f := range folders {
					if f.Role == mail.RoleTrash || f.Role == mail.RoleSpam {
						continue
					}
					targets = append(targets, mail.FolderSyncTarget{AccountID: a.ID, FolderID: f.ID})
				}
				continue
			}
			inboxID := s.eng.FolderIDByRole(a.ID, mail.RoleInbox)
			if inboxID == "" {
				inboxID = "INBOX"
			}
			targets = append(targets, mail.FolderSyncTarget{AccountID: a.ID, FolderID: inboxID})
		}

		prog, doneFolders, syncErr := s.eng.SyncTargetsAll(ctx, targets, nil, s.notifyChanged)
		s.notifyChanged()
		resp := SyncResponse{
			Mode:          "full",
			Synced:        prog.Synced,
			Total:         prog.Total,
			Fetched:       prog.Fetched,
			Reused:        prog.Reused,
			FoldersSynced: doneFolders,
		}
		if syncErr != nil {
			resp.Errors = []string{syncErr.Error()}
		}
		log.Printf("[control] cli sync --all 完成 (folders=%d, synced=%d, fetched=%d, reused=%d, cost=%s)",
			doneFolders, prog.Synced, prog.Fetched, prog.Reused, time.Since(start).Round(time.Millisecond))
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// 增量同步模式
	var (
		totalSynced   int
		foldersSynced int
		errs          []string
	)
	if strings.TrimSpace(req.Account) == "" && strings.TrimSpace(req.Folder) == "" && req.Limit <= 0 && !req.AllFolders {
		n, err := s.eng.SyncAll(ctx)
		totalSynced = n
		foldersSynced = len(accts)
		if err != nil {
			errs = append(errs, err.Error())
		}
	} else {
		for _, a := range accts {
			var folderIDs []string
			if strings.TrimSpace(req.Folder) != "" {
				fid, ferr := s.resolveFolderID(a.ID, req.Folder)
				if ferr != nil {
					writeErrorJSON(w, http.StatusBadRequest, ferr.Error())
					return
				}
				folderIDs = []string{fid}
			} else if req.AllFolders {
				for _, f := range s.eng.FoldersFor(a.ID) {
					if f.Role == mail.RoleTrash || f.Role == mail.RoleSpam {
						continue
					}
					folderIDs = append(folderIDs, f.ID)
				}
				if len(folderIDs) == 0 {
					folderIDs = []string{"INBOX"}
				}
			} else {
				folderIDs = []string{"INBOX"}
			}
			for _, fid := range folderIDs {
				res, err := s.eng.SyncAccount(ctx, a.ID, mail.SyncOptions{
					FolderID:   fid,
					MaxResults: req.Limit,
				})
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s/%s: %v", a.Email, fid, err))
					continue
				}
				foldersSynced++
				if res != nil {
					totalSynced += len(res.Messages)
				}
			}
		}
	}
	s.notifyChanged()
	log.Printf("[control] cli sync 完成 (folders=%d, synced=%d, cost=%s)",
		foldersSynced, totalSynced, time.Since(start).Round(time.Millisecond))
	writeJSON(w, http.StatusOK, SyncResponse{
		Mode:          "incremental",
		Synced:        totalSynced,
		FoldersSynced: foldersSynced,
		Errors:        errs,
	})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	q := r.URL.Query()
	acctFilter := strings.TrimSpace(q.Get("account"))
	accts, err := s.selectAccounts(acctFilter)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	acctAllowed := make(map[string]mail.AccountConfig, len(accts))
	for _, a := range accts {
		acctAllowed[a.ID] = a
	}

	folderQuery := strings.TrimSpace(q.Get("folder"))
	fromQuery := strings.ToLower(strings.TrimSpace(q.Get("from")))
	unreadPtr, err := parseOptionalBool(q.Get("unread"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "unread 参数无效")
		return
	}
	starredPtr, err := parseOptionalBool(q.Get("starred"))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "starred 参数无效")
		return
	}
	sinceTime, err := parseOptionalTime(q.Get("since"), false)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "since 日期格式无效（支持 YYYY-MM-DD 或 RFC3339）")
		return
	}
	beforeTime, err := parseOptionalTime(q.Get("before"), true)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "before 日期格式无效（支持 YYYY-MM-DD 或 RFC3339）")
		return
	}
	offset := parseBoundedInt(q.Get("offset"), 0, 0, 1000000)
	limit := parseBoundedInt(q.Get("limit"), defaultListLimit, 1, maxListLimit)

	all := s.eng.AllMessages()
	filtered := make([]mail.Message, 0, min(len(all), limit))
	for _, msg := range all {
		if isCLIDraftMessage(msg) {
			continue
		}
		if _, ok := acctAllowed[msg.AccountID]; !ok {
			continue
		}
		if folderQuery != "" && !s.messageMatchesFolder(msg, folderQuery) {
			continue
		}
		if unreadPtr != nil && msg.Unread != *unreadPtr {
			continue
		}
		if starredPtr != nil && msg.Starred != *starredPtr {
			continue
		}
		if fromQuery != "" {
			if !strings.Contains(strings.ToLower(msg.FromEmail), fromQuery) &&
				!strings.Contains(strings.ToLower(msg.FromName), fromQuery) {
				continue
			}
		}
		if !sinceTime.IsZero() && msg.Date.Before(sinceTime) {
			continue
		}
		if !beforeTime.IsZero() && !msg.Date.Before(beforeTime) {
			continue
		}
		filtered = append(filtered, msg)
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Date.Equal(filtered[j].Date) {
			return filtered[i].ID < filtered[j].ID
		}
		return filtered[i].Date.After(filtered[j].Date)
	})

	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	items := make([]MessageSummary, 0, end-offset)
	for _, msg := range filtered[offset:end] {
		items = append(items, toMessageSummary(msg, acctAllowed[msg.AccountID].Email))
	}

	writeJSON(w, http.StatusOK, MessageListResponse{
		Total:    total,
		Offset:   offset,
		Limit:    limit,
		Messages: items,
	})
}

func (s *Server) handleSearchMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	if query == "" {
		writeErrorJSON(w, http.StatusBadRequest, "缺少搜索关键词 q")
		return
	}
	acctFilter := strings.TrimSpace(q.Get("account"))
	accts, err := s.selectAccounts(acctFilter)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	acctMap := make(map[string]mail.AccountConfig, len(accts))
	for _, a := range accts {
		acctMap[a.ID] = a
	}

	folderQuery := strings.TrimSpace(q.Get("folder"))
	field := parseSearchField(q.Get("field"))
	remote := strings.EqualFold(strings.TrimSpace(q.Get("remote")), "true") || q.Get("remote") == "1"
	limit := parseBoundedInt(q.Get("limit"), defaultListLimit, 1, maxListLimit)

	var matched []mail.Message
	if remote {
		seen := map[string]struct{}{}
		for _, a := range accts {
			fid := ""
			if folderQuery != "" {
				resolved, ferr := s.resolveFolderID(a.ID, folderQuery)
				if ferr != nil {
					continue
				}
				fid = resolved
			}
			msgs, serr := s.eng.SearchAccountStreamWithField(r.Context(), a.ID, fid, query, field, limit, nil)
			if serr != nil {
				continue
			}
			for _, msg := range msgs {
				if isCLIDraftMessage(msg) {
					continue
				}
				if _, dup := seen[msg.ID]; dup {
					continue
				}
				seen[msg.ID] = struct{}{}
				matched = append(matched, msg)
			}
		}
	} else {
		hits, serr := s.eng.LocalSearchHitsByField(r.Context(), query, field)
		if serr != nil {
			writeErrorJSON(w, http.StatusInternalServerError, fmt.Sprintf("本地搜索失败: %v", serr))
			return
		}
		for _, msg := range s.eng.AllMessages() {
			if isCLIDraftMessage(msg) {
				continue
			}
			if _, ok := acctMap[msg.AccountID]; !ok {
				continue
			}
			if folderQuery != "" && !s.messageMatchesFolder(msg, folderQuery) {
				continue
			}
			if !hits[msg.ID] && !fallbackFieldMatch(msg, query, field) {
				continue
			}
			matched = append(matched, msg)
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		return matched[i].Date.After(matched[j].Date)
	})
	total := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	items := make([]MessageSummary, 0, len(matched))
	for _, msg := range matched {
		items = append(items, toMessageSummary(msg, acctMap[msg.AccountID].Email))
	}
	writeJSON(w, http.StatusOK, MessageListResponse{
		Total:    total,
		Offset:   0,
		Limit:    limit,
		Messages: items,
	})
}

func (s *Server) handleShowMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeErrorJSON(w, http.StatusBadRequest, "缺少邮件 id")
		return
	}
	maxChars := parseBoundedInt(r.URL.Query().Get("maxChars"), defaultShowMaxChars, 20, maxShowMaxChars)
	fetchRemote := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("fetchRemote")), "true") || r.URL.Query().Get("fetchRemote") == "1"

	msg, ok := s.findMessageByID(id)
	if !ok {
		writeErrorJSON(w, http.StatusNotFound, "未找到指定邮件: "+id)
		return
	}

	fetchedNow := false
	if fetchRemote && (msg.BodyTruncated || (strings.TrimSpace(s.eng.LoadMessageText(msg)) == "" && strings.TrimSpace(s.eng.LoadMessageHTML(msg)) == "")) {
		if updated, fetched, err := s.eng.EnsureFullMessage(r.Context(), msg.AccountID, msg.ID); err == nil && updated != nil {
			msg = *updated
			fetchedNow = fetched
			if fetched {
				s.notifyChanged()
			}
		}
	}

	text := strings.TrimSpace(s.eng.LoadMessageText(msg))
	htmlBody := ""
	if text == "" {
		htmlBody = strings.TrimSpace(s.eng.LoadMessageHTML(msg))
		if htmlBody != "" {
			text = htmlToPlainText(htmlBody)
		}
	}
	if text == "" {
		text = strings.TrimSpace(msg.Snippet)
	}
	bodyMissing := text == ""
	fullChars := utf8.RuneCountInString(text)
	truncated := false
	if fullChars > maxChars {
		text = truncateRunes(text, maxChars)
		truncated = true
	}

	acctEmail := s.accountEmailByID(msg.AccountID)
	writeJSON(w, http.StatusOK, MessageDetail{
		MessageSummary: toMessageSummary(msg, acctEmail),
		Cc:             msg.Cc,
		BodyText:       text,
		BodyChars:      fullChars,
		Truncated:      truncated,
		FetchedNow:     fetchedNow,
		BodyMissing:    bodyMissing,
		HasHTML:        msg.HasHTML(),
	})
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	acctFilter := strings.TrimSpace(r.URL.Query().Get("account"))
	if acctFilter == "" {
		writeJSON(w, http.StatusOK, s.eng.Rules(""))
		return
	}
	acct, err := s.resolveSingleAccount(acctFilter)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.eng.Rules(acct.ID))
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req CreateFolderRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := s.resolveSingleAccount(req.Account)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := s.eng.CreateFolder(r.Context(), acct.ID, req.Name)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notifyChanged()
	log.Printf("[control] cli folder create (account=%s, folder=%s)", acct.Email, folder.ID)
	writeJSON(w, http.StatusOK, FolderItem{
		ID:           folder.ID,
		AccountID:    acct.ID,
		AccountEmail: acct.Email,
		Name:         folder.Name,
		Role:         string(folder.Role),
		Unread:       folder.Unread,
		Total:        folder.Total,
	})
}

func (s *Server) handleRenameFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req RenameFolderRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := s.resolveSingleAccount(req.Account)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	oldID, err := s.resolveFolderID(acct.ID, req.Folder)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	folder, err := s.eng.RenameFolder(r.Context(), acct.ID, oldID, req.NewName)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notifyChanged()
	log.Printf("[control] cli folder rename (account=%s, %s -> %s)", acct.Email, oldID, folder.ID)
	writeJSON(w, http.StatusOK, FolderItem{
		ID:           folder.ID,
		AccountID:    acct.ID,
		AccountEmail: acct.Email,
		Name:         folder.Name,
		Role:         string(folder.Role),
		Unread:       folder.Unread,
		Total:        folder.Total,
	})
}

func (s *Server) handleMoveMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req MoveMessagesRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.ToFolder) == "" {
		writeErrorJSON(w, http.StatusBadRequest, "缺少目标文件夹 toFolder")
		return
	}
	msgs, notFound := s.resolveMessagesByIDs(req.IDs)
	if len(msgs) == 0 {
		writeErrorJSON(w, http.StatusNotFound, "未匹配到任何有效邮件 ID")
		return
	}

	// 若显式传了 account，则校验并限定仅处理该账号邮件
	var fixedAcctID string
	if strings.TrimSpace(req.Account) != "" {
		acct, err := s.resolveSingleAccount(req.Account)
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, err.Error())
			return
		}
		fixedAcctID = acct.ID
	}

	byAccount := map[string][]mail.Message{}
	for _, m := range msgs {
		if fixedAcctID != "" && m.AccountID != fixedAcctID {
			notFound = append(notFound, m.ID)
			continue
		}
		byAccount[m.AccountID] = append(byAccount[m.AccountID], m)
	}
	if len(byAccount) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "所选邮件不属于指定账号")
		return
	}

	destByAcct := map[string]string{}
	for acctID := range byAccount {
		destID, err := s.resolveFolderID(acctID, req.ToFolder)
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, err.Error())
			return
		}
		role := s.folderRoleForID(acctID, destID)
		if role == mail.RoleDrafts {
			writeErrorJSON(w, http.StatusForbidden, "CLI 禁止将邮件移动到草稿箱")
			return
		}
		if role == mail.RoleTrash {
			writeErrorJSON(w, http.StatusBadRequest, "移动到废纸篓请使用 plume trash 命令")
			return
		}
		destByAcct[acctID] = destID
	}

	if req.DryRun {
		preview := make([]ActionPreviewItem, 0, len(msgs))
		for acctID, group := range byAccount {
			email := s.accountEmailByID(acctID)
			target := destByAcct[acctID]
			for _, m := range group {
				preview = append(preview, ActionPreviewItem{
					ID:         m.ID,
					Account:    email,
					FromEmail:  m.FromEmail,
					Subject:    m.Subject,
					TargetInfo: target,
				})
			}
		}
		writeJSON(w, http.StatusOK, ActionResult{
			Action:   "move",
			DryRun:   true,
			Matched:  len(preview),
			NotFound: notFound,
			Preview:  preview,
		})
		return
	}

	var (
		succeeded int
		failed    int
		errs      []string
		matched   int
	)
	for acctID, group := range byAccount {
		matched += len(group)
		moved, err := s.eng.MoveMessages(r.Context(), acctID, group, destByAcct[acctID])
		succeeded += moved
		if err != nil {
			failed += max(0, len(group)-moved)
			errs = append(errs, err.Error())
		}
	}
	s.notifyChanged()
	log.Printf("[control] cli move 完成 (matched=%d, succeeded=%d, failed=%d)", matched, succeeded, failed)
	writeJSON(w, http.StatusOK, ActionResult{
		Action:    "move",
		Matched:   matched,
		Succeeded: succeeded,
		Failed:    failed,
		NotFound:  notFound,
		Errors:    errs,
	})
}

func (s *Server) handleArchiveMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req ArchiveMessagesRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	msgs, notFound := s.resolveMessagesByIDs(req.IDs)
	if len(msgs) == 0 {
		writeErrorJSON(w, http.StatusNotFound, "未匹配到任何有效邮件 ID")
		return
	}
	action := "archive"
	if req.Undo {
		action = "unarchive"
	}
	if req.DryRun {
		preview := make([]ActionPreviewItem, 0, len(msgs))
		for _, m := range msgs {
			preview = append(preview, ActionPreviewItem{
				ID:         m.ID,
				Account:    s.accountEmailByID(m.AccountID),
				FromEmail:  m.FromEmail,
				Subject:    m.Subject,
				TargetInfo: action,
			})
		}
		writeJSON(w, http.StatusOK, ActionResult{
			Action:   action,
			DryRun:   true,
			Matched:  len(preview),
			NotFound: notFound,
			Preview:  preview,
		})
		return
	}

	var (
		succeeded int
		failed    int
		errs      []string
	)
	if req.Undo {
		for _, m := range msgs {
			if err := s.eng.Unarchive(r.Context(), m.AccountID, m.RemoteID); err != nil {
				failed++
				errs = append(errs, fmt.Sprintf("%s: %v", m.ID, err))
			} else {
				succeeded++
			}
		}
	} else {
		byAccount := map[string][]string{}
		for _, m := range msgs {
			byAccount[m.AccountID] = append(byAccount[m.AccountID], m.RemoteID)
		}
		for acctID, rids := range byAccount {
			if err := s.eng.ArchiveBatch(r.Context(), acctID, rids); err != nil {
				failed += len(rids)
				errs = append(errs, err.Error())
			} else {
				succeeded += len(rids)
			}
		}
	}
	s.notifyChanged()
	log.Printf("[control] cli %s 完成 (matched=%d, succeeded=%d, failed=%d)", action, len(msgs), succeeded, failed)
	writeJSON(w, http.StatusOK, ActionResult{
		Action:    action,
		Matched:   len(msgs),
		Succeeded: succeeded,
		Failed:    failed,
		NotFound:  notFound,
		Errors:    errs,
	})
}

func (s *Server) handleMarkMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req MarkMessagesRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Read == nil && req.Starred == nil {
		writeErrorJSON(w, http.StatusBadRequest, "请至少指定 read 或 starred 状态")
		return
	}
	msgs, notFound := s.resolveMessagesByIDs(req.IDs)
	if len(msgs) == 0 {
		writeErrorJSON(w, http.StatusNotFound, "未匹配到任何有效邮件 ID")
		return
	}

	byAccount := map[string][]string{}
	for _, m := range msgs {
		byAccount[m.AccountID] = append(byAccount[m.AccountID], m.RemoteID)
	}
	var (
		succeeded int
		failed    int
		errs      []string
	)
	for acctID, rids := range byAccount {
		acctOK := true
		if req.Read != nil {
			if err := s.eng.SetReadBatch(r.Context(), acctID, rids, *req.Read); err != nil {
				acctOK = false
				errs = append(errs, err.Error())
			}
		}
		if req.Starred != nil {
			if err := s.eng.SetStarredBatch(r.Context(), acctID, rids, *req.Starred); err != nil {
				acctOK = false
				errs = append(errs, err.Error())
			}
		}
		if acctOK {
			succeeded += len(rids)
		} else {
			failed += len(rids)
		}
	}
	s.notifyChanged()
	log.Printf("[control] cli mark 完成 (matched=%d, succeeded=%d, failed=%d)", len(msgs), succeeded, failed)
	writeJSON(w, http.StatusOK, ActionResult{
		Action:    "mark",
		Matched:   len(msgs),
		Succeeded: succeeded,
		Failed:    failed,
		NotFound:  notFound,
		Errors:    errs,
	})
}

func (s *Server) handleTrashMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req TrashMessagesRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	msgs, notFound := s.resolveMessagesByIDs(req.IDs)
	if len(msgs) == 0 {
		writeErrorJSON(w, http.StatusNotFound, "未匹配到任何有效邮件 ID")
		return
	}
	// 安全红线：CLI 严禁永久删除；对已在废纸篓的邮件必须拦截，避免 IMAP TrashBatch 触发 EXPUNGE
	eligible := make([]mail.Message, 0, len(msgs))
	var skippedTrash []string
	for _, m := range msgs {
		if isCLITrashMessage(m) {
			skippedTrash = append(skippedTrash, m.ID)
			continue
		}
		eligible = append(eligible, m)
	}
	if len(eligible) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "所选邮件已在废纸篓中；CLI 禁止永久删除操作")
		return
	}
	var errs []string
	if len(skippedTrash) > 0 {
		errs = append(errs, fmt.Sprintf("已跳过 %d 封已在废纸篓中的邮件（CLI 禁止永久删除）", len(skippedTrash)))
	}
	if req.DryRun {
		preview := make([]ActionPreviewItem, 0, len(eligible))
		for _, m := range eligible {
			preview = append(preview, ActionPreviewItem{
				ID:         m.ID,
				Account:    s.accountEmailByID(m.AccountID),
				FromEmail:  m.FromEmail,
				Subject:    m.Subject,
				TargetInfo: "Trash",
			})
		}
		writeJSON(w, http.StatusOK, ActionResult{
			Action:   "trash",
			DryRun:   true,
			Matched:  len(preview),
			NotFound: notFound,
			Errors:   errs,
			Preview:  preview,
		})
		return
	}

	succeeded, failed, _ := s.eng.TrashMessagesBatch(r.Context(), eligible, nil)
	s.notifyChanged()
	log.Printf("[control] cli trash 完成 (matched=%d, succeeded=%d, failed=%d, skippedTrash=%d)", len(eligible), succeeded, failed, len(skippedTrash))
	writeJSON(w, http.StatusOK, ActionResult{
		Action:    "trash",
		Matched:   len(eligible),
		Succeeded: succeeded,
		Failed:    failed,
		NotFound:  notFound,
		Errors:    errs,
	})
}

func (s *Server) handleRestoreMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req RestoreMessagesRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	msgs, notFound := s.resolveMessagesByIDs(req.IDs)
	if len(msgs) == 0 {
		writeErrorJSON(w, http.StatusNotFound, "未匹配到任何有效邮件 ID")
		return
	}
	var (
		succeeded int
		failed    int
		errs      []string
	)
	for _, m := range msgs {
		if _, _, err := s.eng.RestoreMessage(r.Context(), m); err != nil {
			failed++
			errs = append(errs, fmt.Sprintf("%s: %v", m.ID, err))
		} else {
			succeeded++
		}
	}
	s.notifyChanged()
	log.Printf("[control] cli restore 完成 (matched=%d, succeeded=%d, failed=%d)", len(msgs), succeeded, failed)
	writeJSON(w, http.StatusOK, ActionResult{
		Action:    "restore",
		Matched:   len(msgs),
		Succeeded: succeeded,
		Failed:    failed,
		NotFound:  notFound,
		Errors:    errs,
	})
}

func (s *Server) handleAddRule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req AddRuleRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := s.resolveSingleAccount(req.Account)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	targetID, err := s.resolveFolderID(acct.ID, req.TargetFolder)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	targetName := targetID
	for _, f := range s.eng.FoldersFor(acct.ID) {
		if f.ID == targetID {
			targetName = f.Name
			break
		}
	}
	matchType := mail.RuleMatchSender
	if strings.EqualFold(strings.TrimSpace(req.MatchType), string(mail.RuleMatchSubject)) {
		matchType = mail.RuleMatchSubject
	}
	rule, err := s.eng.AddRule(mail.AutoMoveRule{
		AccountID:        acct.ID,
		Name:             req.Name,
		Enabled:          true,
		MatchType:        matchType,
		MatchValue:       req.MatchValue,
		MatchDisplayName: req.MatchDisplayName,
		TargetFolderID:   targetID,
		TargetFolderName: targetName,
	})
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}

	var applied int
	if req.Apply {
		moved, aerr := s.eng.ApplyAutoMoveRule(r.Context(), rule)
		if aerr != nil {
			s.notifyChanged()
			writeErrorJSON(w, http.StatusInternalServerError, fmt.Sprintf("规则已保存（id=%s），但应用到存量邮件失败: %v", rule.ID, aerr))
			return
		}
		applied = moved
	}
	s.notifyChanged()
	log.Printf("[control] cli rule add 完成 (id=%s, account=%s, applied=%d)", rule.ID, acct.Email, applied)
	writeJSON(w, http.StatusOK, AddRuleResponse{
		Rule:         rule,
		AppliedCount: applied,
	})
}

func (s *Server) handleToggleRule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req ToggleRuleRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.eng.ToggleRule(strings.TrimSpace(req.ID), req.Enabled); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notifyChanged()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": req.ID, "enabled": req.Enabled})
}

func (s *Server) handleApplyRule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req RuleIDRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	id := strings.TrimSpace(req.ID)
	var target *mail.AutoMoveRule
	for _, rule := range s.eng.Rules("") {
		if rule.ID == id {
			cp := rule
			target = &cp
			break
		}
	}
	if target == nil {
		writeErrorJSON(w, http.StatusNotFound, "未找到指定规则: "+id)
		return
	}
	moved, err := s.eng.ApplyAutoMoveRule(r.Context(), *target)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notifyChanged()
	log.Printf("[control] cli rule apply 完成 (id=%s, moved=%d)", id, moved)
	writeJSON(w, http.StatusOK, ApplyRuleResponse{
		RuleID:     id,
		MovedCount: moved,
	})
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErrorJSON(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req RuleIDRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.eng.DeleteRule(strings.TrimSpace(req.ID)); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	s.notifyChanged()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": req.ID})
}

// --- 辅助匹配与格式化 ---

func (s *Server) selectAccounts(query string) ([]mail.AccountConfig, error) {
	accts := s.eng.Accounts()
	q := strings.TrimSpace(query)
	if q == "" {
		return accts, nil
	}
	acct, err := s.resolveSingleAccount(q)
	if err != nil {
		return nil, err
	}
	return []mail.AccountConfig{acct}, nil
}

func (s *Server) resolveSingleAccount(query string) (mail.AccountConfig, error) {
	accts := s.eng.Accounts()
	q := strings.TrimSpace(query)
	if q == "" {
		if len(accts) == 1 {
			return accts[0], nil
		}
		return mail.AccountConfig{}, errors.New("当前配置了多个邮箱账号，请通过 --account 指定账号 ID 或邮箱地址")
	}
	low := strings.ToLower(q)
	for _, a := range accts {
		if strings.EqualFold(a.ID, q) || strings.EqualFold(a.Email, q) {
			return a, nil
		}
	}
	var matches []mail.AccountConfig
	for _, a := range accts {
		if strings.EqualFold(a.Label, q) ||
			strings.Contains(strings.ToLower(a.Email), low) ||
			strings.Contains(strings.ToLower(a.DisplayName), low) {
			matches = append(matches, a)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return mail.AccountConfig{}, fmt.Errorf("账号关键词 %q 匹配到多个账号，请提供完整邮箱地址或 ID", query)
	}
	return mail.AccountConfig{}, fmt.Errorf("未找到匹配的邮箱账号: %q", query)
}

func (s *Server) resolveFolderID(accountID, query string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", errors.New("文件夹不能为空")
	}
	folders := s.eng.FoldersFor(accountID)
	for _, f := range folders {
		if f.ID == q {
			return f.ID, nil
		}
	}
	for _, f := range folders {
		if strings.EqualFold(f.ID, q) || strings.EqualFold(f.Name, q) {
			return f.ID, nil
		}
	}
	if role, ok := parseFolderRoleAlias(q); ok {
		if fid := s.eng.FolderIDByRole(accountID, role); fid != "" {
			return fid, nil
		}
		for _, f := range folders {
			if f.Role == role {
				return f.ID, nil
			}
		}
	}
	if strings.EqualFold(q, "INBOX") {
		return "INBOX", nil
	}
	return "", fmt.Errorf("账号中未找到文件夹 %q", query)
}

func (s *Server) messageMatchesFolder(msg mail.Message, folderQuery string) bool {
	q := strings.TrimSpace(folderQuery)
	if q == "" {
		return true
	}
	if role, ok := parseFolderRoleAlias(q); ok {
		if msg.FolderRole == role {
			return true
		}
	}
	for _, fid := range msg.FolderIDs {
		if strings.EqualFold(fid, q) {
			return true
		}
	}
	if resolved, err := s.resolveFolderID(msg.AccountID, q); err == nil {
		for _, fid := range msg.FolderIDs {
			if strings.EqualFold(fid, resolved) {
				return true
			}
		}
		if strings.EqualFold(resolved, "INBOX") && msg.FolderRole == mail.RoleInbox && len(msg.FolderIDs) == 0 {
			return true
		}
	}
	return false
}

func isCLIDraftMessage(m mail.Message) bool {
	return m.IsLocalDraft() || m.FolderRole == mail.RoleDrafts
}

func isCLITrashMessage(m mail.Message) bool {
	return m.Deleted || m.FolderRole == mail.RoleTrash
}

func (s *Server) folderRoleForID(accountID, folderID string) mail.FolderRole {
	for _, f := range s.eng.FoldersFor(accountID) {
		if strings.EqualFold(f.ID, folderID) {
			return f.Role
		}
	}
	if role, ok := parseFolderRoleAlias(folderID); ok {
		return role
	}
	return mail.RoleCustom
}

func (s *Server) findMessageByID(id string) (mail.Message, bool) {
	for _, m := range s.eng.AllMessages() {
		if m.ID == id {
			if isCLIDraftMessage(m) {
				return mail.Message{}, false
			}
			return m, true
		}
	}
	return mail.Message{}, false
}

func (s *Server) resolveMessagesByIDs(ids []string) ([]mail.Message, []string) {
	byID := map[string]mail.Message{}
	for _, m := range s.eng.AllMessages() {
		if isCLIDraftMessage(m) {
			continue
		}
		byID[m.ID] = m
	}
	seen := map[string]struct{}{}
	var (
		found    []mail.Message
		notFound []string
	)
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if m, ok := byID[id]; ok {
			found = append(found, m)
		} else {
			notFound = append(notFound, id)
		}
	}
	return found, notFound
}

func (s *Server) accountEmailByID(accountID string) string {
	for _, a := range s.eng.Accounts() {
		if a.ID == accountID {
			return a.Email
		}
	}
	return accountID
}

func toMessageSummary(m mail.Message, acctEmail string) MessageSummary {
	var attNames []string
	for _, att := range m.Attachments {
		if att.Inline {
			continue
		}
		if name := strings.TrimSpace(att.Filename); name != "" {
			attNames = append(attNames, name)
		}
	}
	acct := acctEmail
	if acct == "" {
		acct = m.AccountLabel
	}
	if acct == "" {
		acct = m.AccountID
	}
	return MessageSummary{
		ID:          m.ID,
		RemoteID:    m.RemoteID,
		ThreadID:    m.ThreadID,
		AccountID:   m.AccountID,
		Account:     acct,
		FolderRole:  string(m.FolderRole),
		FolderIDs:   m.FolderIDs,
		FromName:    m.FromName,
		FromEmail:   m.FromEmail,
		To:          m.To,
		Subject:     m.Subject,
		Snippet:     m.Snippet,
		Date:        m.Date,
		Unread:      m.Unread,
		Starred:     m.Starred,
		Archived:    m.Archived,
		Deleted:     m.Deleted,
		HasAttach:   m.HasAttach || len(attNames) > 0,
		Attachments: attNames,
	}
}

func messageFolderKeys(m mail.Message) []string {
	if len(m.FolderIDs) > 0 {
		return m.FolderIDs
	}
	if m.FolderRole == mail.RoleInbox {
		return []string{"INBOX"}
	}
	return nil
}

func parseFolderRoleAlias(q string) (mail.FolderRole, bool) {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "inbox", "收件箱":
		return mail.RoleInbox, true
	case "sent", "已发送":
		return mail.RoleSent, true
	case "drafts", "draft", "草稿箱":
		return mail.RoleDrafts, true
	case "archive", "all", "归档":
		return mail.RoleArchive, true
	case "trash", "deleted", "废纸篓", "已删除":
		return mail.RoleTrash, true
	case "spam", "junk", "垃圾邮件":
		return mail.RoleSpam, true
	case "starred", "红旗":
		return mail.RoleStarred, true
	default:
		return "", false
	}
}

func parseSearchField(raw string) mail.SearchField {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "from", "sender":
		return mail.SearchFieldFrom
	case "to", "recipient":
		return mail.SearchFieldTo
	case "subject":
		return mail.SearchFieldSubject
	case "body":
		return mail.SearchFieldBody
	case "attachment", "attach":
		return mail.SearchFieldAttachment
	default:
		return mail.SearchFieldAll
	}
}

func fallbackFieldMatch(msg mail.Message, query string, field mail.SearchField) bool {
	low := strings.ToLower(strings.TrimSpace(query))
	if low == "" {
		return true
	}
	matchFrom := func() bool {
		return strings.Contains(strings.ToLower(msg.FromEmail), low) || strings.Contains(strings.ToLower(msg.FromName), low)
	}
	matchTo := func() bool {
		for _, t := range msg.To {
			if strings.Contains(strings.ToLower(t), low) {
				return true
			}
		}
		return false
	}
	matchSubject := func() bool { return strings.Contains(strings.ToLower(msg.Subject), low) }
	matchBody := func() bool {
		return strings.Contains(strings.ToLower(msg.Snippet), low) || strings.Contains(strings.ToLower(msg.BodyText), low)
	}
	matchAttach := func() bool {
		for _, a := range msg.Attachments {
			if strings.Contains(strings.ToLower(a.Filename), low) {
				return true
			}
		}
		return false
	}
	switch field {
	case mail.SearchFieldFrom:
		return matchFrom()
	case mail.SearchFieldTo:
		return matchTo()
	case mail.SearchFieldSubject:
		return matchSubject()
	case mail.SearchFieldBody:
		return matchBody()
	case mail.SearchFieldAttachment:
		return matchAttach()
	default:
		return matchFrom() || matchTo() || matchSubject() || matchBody() || matchAttach()
	}
}

func htmlToPlainText(raw string) string {
	s := htmlScriptStyleRe.ReplaceAllString(raw, " ")
	s = htmlBreakRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.Join(strings.Fields(line), " ")
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return multiNewlineRe.ReplaceAllString(strings.Join(out, "\n"), "\n\n")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func parseOptionalBool(raw string) (*bool, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return nil, nil
	}
	switch v {
	case "true", "1", "yes":
		b := true
		return &b, nil
	case "false", "0", "no":
		b := false
		return &b, nil
	default:
		return nil, fmt.Errorf("无效布尔值: %q", raw)
	}
}

func parseOptionalTime(raw string, endOfDay bool) (time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		if endOfDay {
			return t.Add(24 * time.Hour), nil
		}
		return t, nil
	}
	return time.Time{}, fmt.Errorf("无效时间: %q", raw)
}

func parseBoundedInt(raw string, def, minVal, maxVal int) int {
	v := strings.TrimSpace(raw)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func decodeJSONBody(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
	if err != nil {
		return fmt.Errorf("读取请求体失败: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("解析 JSON 请求失败: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErrorJSON(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
