package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

// NewMailEvent 描述同步或实时推送检测到的新到达未读邮件事件。
type NewMailEvent struct {
	Account  AccountConfig
	Messages []Message
}

// inboxWatcher 由支持实时云端推送的 Provider（如 IMAPProvider）实现。
type inboxWatcher interface {
	WatchInbox(ctx context.Context, onChange func())
}

// readBatchProvider 由支持按目录批量 UID STORE 已读/未读状态的 Provider（如 IMAPProvider）实现。
type readBatchProvider interface {
	SetReadBatch(ctx context.Context, remoteIDs []string, read bool) ([]string, error)
}

// starBatchProvider 由支持按目录批量 UID STORE 红旗状态的 Provider（如 IMAPProvider）实现。
type starBatchProvider interface {
	SetStarredBatch(ctx context.Context, remoteIDs []string, starred bool) ([]string, error)
}

// archiveBatchProvider 由支持按目录批量归档邮件的 Provider（如 IMAPProvider）实现。
type archiveBatchProvider interface {
	ArchiveBatch(ctx context.Context, remoteIDs []string) ([]string, error)
}

type pushWatcherEntry struct {
	gen    uint64
	cancel context.CancelFunc
}

const (
	defaultSyncLimitValue = 50
	minSyncLimitValue     = 10
	maxSyncLimitValue     = 500
	pendingReadMaxRetries = 12
	pendingReadRetryTTL   = 24 * time.Hour
)

// pendingReadOp 记录本地已乐观提交但远端尚未确认（或刚确认）的已读/未读状态，
// 用于防止并发后台同步用旧快照回滚未读圆点，并在远端标记失败时于下次同步前自动补发。
type pendingReadOp struct {
	accountID string
	remoteID  string
	read      bool
	seq       uint64
	updatedAt time.Time
	syncedAt  time.Time
	inFlight  bool
	failed    bool
	retries   int
}

// pendingMoveOp 保护刚在云端成功 COPY/MOVE 到目标目录的邮件，防止部分 IMAP 服务器（如异步索引邮箱）
// 在几百毫秒内返回尚未包含该邮件的旧目录快照，误把本地已迁入的邮件冲掉。
type pendingMoveOp struct {
	accountID string
	folderID  string
	matchKey  string
	msg       Message
	expiresAt time.Time
}

// FolderPageState 记录单个账号某文件夹的远端邮件总数、本地已加载封数与历史分页游标状态。
type FolderPageState struct {
	TotalMessages  uint32
	LoadedMessages int
	OldestSeq      uint32
	OldestUID      uint32
	HasMore        bool
	LoadingMore    bool
}

func clampSyncLimit(limit int) int {
	if limit <= 0 {
		return defaultSyncLimitValue
	}
	if limit < minSyncLimitValue {
		return minSyncLimitValue
	}
	if limit > maxSyncLimitValue {
		return maxSyncLimitValue
	}
	return limit
}

// Engine 负责管理全部真实邮箱账号、本地 SQLite 秒开缓存、长连接复用池、常用文件夹预同步与 IMAP IDLE 实时推送。
type Engine struct {
	draftMu           sync.Mutex // 串行化本地附件引用写入与缓存清理
	mu                sync.RWMutex
	store             *store.Store
	db                *MailDB
	accounts          []AccountConfig
	folders           map[string][]Folder
	messages          map[string][]Message
	providers         map[string]Provider
	lastFolderSync    map[string]time.Time         // "accountID\x00folderID" -> 上次成功同步时间
	folderUIDValidity map[string]uint32            // "accountID\x00folderID" -> IMAP UIDVALIDITY
	inFlight          map[string]chan struct{}     // "accountID\x00folderID" -> 正在同步中去重与完成通知
	fullBodyInFlight  map[string]bool              // messageID -> 正在补拉完整正文去重
	defaultSyncLimit  int                          // 默认单次同步封数（10~500，默认 50）
	folderPages       map[string]FolderPageState   // "accountID\x00folderID" -> 远端历史分页状态
	pendingRead       map[string]pendingReadOp     // "accountID\x00remoteID" -> 待同步/刚同步的已读状态保护
	pendingReadSeq    uint64                       // 已读状态操作单调递增序号，防止旧请求覆盖新操作
	pendingDeletes    map[string]pendingDeleteOp   // "accountID\x00remoteID" -> 在途/刚完成的移至废纸篓或彻底删除保护
	pendingDeleteSeq  uint64                       // 删除操作单调递增序号，防止旧回滚误清新操作
	pendingMoves      map[string]pendingMoveOp     // "accountID\x00folderID\x00matchKey" -> 刚迁移邮件的异步索引保护
	trashOrigins      map[string]TrashOriginRecord // "accountID\x00matchKey" -> 移入废纸篓前的原文件夹记录
	rules             []AutoMoveRule               // 自动移动分类规则列表（持久化于 rules.json）

	// 独立推送管理锁（绝不与 mu 嵌套加锁，杜绝死锁并支持动态增删账号启停 IDLE）
	pushMu            sync.Mutex
	pushCtx           context.Context
	pushCancel        context.CancelFunc
	pushGen           uint64
	pushWatchers      map[string]pushWatcherEntry
	onNewMail         func(NewMailEvent)
	onDataChanged     func()
	notifiedRemoteIDs map[string]map[string]struct{} // accountID -> 本次运行已触发过通知的邮件标识去重集

	dataVersion atomic.Uint64 // 单调递增数据版本号，供 UI 拒绝乱序旧快照覆盖新状态
}

// DataVersion 返回引擎当前单调递增的数据版本号。
func (e *Engine) DataVersion() uint64 {
	if e == nil {
		return 0
	}
	return e.dataVersion.Load()
}

func (e *Engine) bumpDataVersion() {
	if e != nil {
		e.dataVersion.Add(1)
	}
}

func (e *Engine) accountExistsLocked(accountID string) bool {
	for _, a := range e.accounts {
		if a.ID == accountID {
			return true
		}
	}
	return false
}

// minUIDInMessages 计算一组邮件在指定文件夹中最小的非零 IMAP UID，供稳定 UID 分页使用。
func minUIDInMessages(msgs []Message, targetBox string) uint32 {
	var minUID uint32
	for _, m := range msgs {
		box, uid, err := splitRemoteID(m.RemoteID)
		if err != nil || uid == 0 {
			continue
		}
		if targetBox != "" && box != targetBox {
			continue
		}
		u := uint32(uid)
		if minUID == 0 || u < minUID {
			minUID = u
		}
	}
	return minUID
}

// 本地草稿的伪 UID 不属于任何 IMAP 代际，不能参与远端缺失对账。
const localDraftPrefix = "Drafts\x00draft-"

func (m Message) IsLocalDraft() bool {
	return strings.HasPrefix(m.RemoteID, localDraftPrefix)
}

// removeFolderMessages 移除旧代际的远端邮件。
func removeFolderMessages(existing []Message, targetBox string) []Message {
	if len(existing) == 0 || targetBox == "" {
		return existing
	}
	out := make([]Message, 0, len(existing))
	for _, m := range existing {
		if m.IsLocalDraft() {
			out = append(out, m)
			continue
		}
		box, _, err := splitRemoteID(m.RemoteID)
		if err == nil && box == targetBox {
			continue
		}
		if slices.Contains(m.FolderIDs, targetBox) && len(m.FolderIDs) <= 1 {
			continue
		}
		out = append(out, m)
	}
	return out
}

func NewEngine(st *store.Store) (*Engine, error) {
	syncLimit := defaultSyncLimitValue
	var db *MailDB
	if st != nil {
		syncLimit = clampSyncLimit(st.LoadPrefs().SyncLimit)
		var err error
		db, err = OpenMailDB(st.MailDBPath())
		if err != nil {
			return nil, fmt.Errorf("初始化本地邮件 SQLite 数据库失败: %w", err)
		}
	}
	e := &Engine{
		store:             st,
		db:                db,
		folders:           map[string][]Folder{},
		messages:          map[string][]Message{},
		providers:         map[string]Provider{},
		lastFolderSync:    map[string]time.Time{},
		folderUIDValidity: map[string]uint32{},
		inFlight:          map[string]chan struct{}{},
		fullBodyInFlight:  map[string]bool{},
		defaultSyncLimit:  syncLimit,
		folderPages:       map[string]FolderPageState{},
		pendingRead:       map[string]pendingReadOp{},
		pendingDeletes:    map[string]pendingDeleteOp{},
		pendingMoves:      map[string]pendingMoveOp{},
		trashOrigins:      map[string]TrashOriginRecord{},
		pushWatchers:      map[string]pushWatcherEntry{},
		notifiedRemoteIDs: map[string]map[string]struct{}{},
	}
	if err := e.loadAccounts(); err != nil {
		if e.db != nil {
			_ = e.db.Close()
		}
		return nil, err
	}
	e.loadRules()
	e.loadCaches()
	return e, nil
}

// SetDefaultSyncLimit 设置单次默认同步封数（限制在 10~500 范围，<=0 回退默认 50）。
func (e *Engine) SetDefaultSyncLimit(limit int) {
	n := clampSyncLimit(limit)
	e.mu.Lock()
	e.defaultSyncLimit = n
	e.mu.Unlock()
}

// DefaultSyncLimit 返回当前单次默认同步封数（10~500，默认 50）。
func (e *Engine) DefaultSyncLimit() int {
	e.mu.RLock()
	n := e.defaultSyncLimit
	e.mu.RUnlock()
	return clampSyncLimit(n)
}

// FolderPage 返回指定账号文件夹当前的远端历史分页状态与本地已加载封数。
func (e *Engine) FolderPage(accountID, folderID string) FolderPageState {
	targetBox := strings.TrimSpace(folderID)
	if targetBox == "" {
		targetBox = "INBOX"
	}
	key := accountID + "\x00" + targetBox
	e.mu.RLock()
	st := e.folderPages[key]
	loaded := 0
	for _, msg := range e.messages[accountID] {
		if msg.IsLocalDraft() {
			continue
		}
		if slices.Contains(msg.FolderIDs, targetBox) {
			loaded++
		}
	}
	e.mu.RUnlock()
	st.LoadedMessages = loaded
	return st
}

func (e *Engine) Store() *store.Store { return e.store }

// MailDB 返回底层 SQLite 邮件缓存数据库句柄（供本地检索与存储扩展使用）。
func (e *Engine) MailDB() *MailDB { return e.db }

// Close 停止全部实时推送监听、释放所有账号的 IMAP 长连接池并优雅关闭 SQLite 数据库。
func (e *Engine) Close() {
	e.stopAllWatchers()

	e.mu.Lock()
	provs := make([]Provider, 0, len(e.providers))
	for _, p := range e.providers {
		provs = append(provs, p)
	}
	e.providers = map[string]Provider{}
	e.mu.Unlock()

	for _, p := range provs {
		if c, ok := p.(interface{ Close() }); ok {
			c.Close()
		}
	}
	if e.db != nil {
		_ = e.db.Close()
	}
}

func (e *Engine) loadAccounts() error {
	var list []AccountConfig
	if err := e.store.LoadJSON("accounts.json", &list); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	e.mu.Lock()
	e.accounts = list
	e.mu.Unlock()
	return nil
}

func (e *Engine) saveAccountsLocked() error {
	return e.store.SaveJSON("accounts.json", e.accounts)
}

func (e *Engine) loadCaches() {
	if e.db == nil {
		return
	}
	e.mu.Lock()
	accounts := append([]AccountConfig(nil), e.accounts...)
	e.mu.Unlock()

	var allCached []Message
	for _, acct := range accounts {
		folders, msgs, err := e.db.LoadAccountCache(acct.ID)
		if err != nil {
			log.Printf("[mail] 加载 SQLite 缓存失败 (account=%s): %v", acct.ID, err)
			continue
		}
		localByFolder := make(map[string]int, len(folders))
		for i := range msgs {
			if acct.Label != "" {
				msgs[i].AccountLabel = acct.Label
			}
			if acct.ColorHex != "" {
				msgs[i].AccountColorHex = acct.ColorHex
			}
			if msgs[i].IsLocalDraft() {
				continue
			}
			for _, fid := range msgs[i].FolderIDs {
				localByFolder[fid]++
			}
		}
		e.mu.Lock()
		if len(folders) > 0 {
			e.folders[acct.ID] = folders
			for _, f := range folders {
				key := acct.ID + "\x00" + f.ID
				if f.UIDValidity > 0 {
					e.folderUIDValidity[key] = f.UIDValidity
				}
				if !f.LastSyncedAt.IsZero() {
					e.lastFolderSync[key] = f.LastSyncedAt
				}
				// 重启后从持久化总数与本地实际缓存封数恢复历史分页游标，确保底部「加载更早邮件」立即可用
				if f.Total > 0 {
					localCnt := localByFolder[f.ID]
					if localCnt < f.Total {
						oldest := uint32(f.Total - localCnt + 1)
						if oldest < 2 {
							oldest = 2
						}
						e.folderPages[key] = FolderPageState{
							TotalMessages: uint32(f.Total),
							OldestSeq:     oldest,
							HasMore:       true,
						}
					} else {
						e.folderPages[key] = FolderPageState{
							TotalMessages: uint32(f.Total),
							OldestSeq:     1,
							HasMore:       false,
						}
					}
				}
			}
		}
		if len(msgs) > 0 {
			e.messages[acct.ID] = msgs
			allCached = append(allCached, msgs...)
		}
		if origins, oerr := e.db.LoadTrashOrigins(acct.ID); oerr == nil {
			for _, rec := range origins {
				if rec.MatchKey != "" && rec.FolderID != "" {
					e.trashOrigins[acct.ID+"\x00"+rec.MatchKey] = rec
				}
			}
		}
		var expiredPendingIDs []string
		if pendingOps, perr := e.db.LoadPendingReadOps(acct.ID); perr == nil && len(pendingOps) > 0 {
			now := time.Now()
			for _, rec := range pendingOps {
				if rec.RemoteID == "" {
					continue
				}
				ts := rec.UpdatedAt
				if ts.IsZero() {
					ts = now
				}
				if now.Sub(ts) > pendingReadRetryTTL || rec.Retries >= pendingReadMaxRetries {
					expiredPendingIDs = append(expiredPendingIDs, rec.RemoteID)
					continue
				}
				e.pendingReadSeq++
				e.pendingRead[pendingReadKey(acct.ID, rec.RemoteID)] = pendingReadOp{
					accountID: acct.ID,
					remoteID:  rec.RemoteID,
					read:      rec.Read,
					seq:       e.pendingReadSeq,
					updatedAt: ts,
					failed:    true,
					retries:   rec.Retries,
				}
			}
		}
		e.mu.Unlock()
		if len(expiredPendingIDs) > 0 {
			_ = e.db.DeletePendingReadOps(acct.ID, expiredPendingIDs)
		}
	}
	if len(allCached) > 0 {
		e.recordContactsFromMessages(allCached, false)
	}
}

// preserveExistingFullBodiesLocked 在落盘前用内存里已有的完整正文、稍后提醒状态与完整引用链保护入参批次，
// 防止 512 KiB 截断同步或轻量元数据刷新覆盖此前补拉好的完整正文与本地定时提醒。
func (e *Engine) preserveExistingFullBodiesLocked(accountID string, incoming []Message) []Message {
	out := append([]Message(nil), incoming...)
	existing := e.messages[accountID]
	if len(existing) == 0 || len(out) == 0 {
		return out
	}
	// 只为当前页建立索引，不复制整个账号的完整正文记录。
	idx := make(map[string]int, len(out))
	for i := range out {
		idx[out[i].ID] = i
	}
	for i := range existing {
		if j, ok := idx[existing[i].ID]; ok {
			out[j] = preserveFullBody(existing[i], out[j])
		}
	}
	return out
}

// LoadMessageText 按需返回单封邮件的完整纯文本正文（优先内存字段，外置存储时从 SQLite 透明解压加载）。
func (e *Engine) LoadMessageText(msg Message) string {
	if msg.BodyText != "" {
		return msg.BodyText
	}
	if e == nil || e.db == nil {
		return ""
	}
	key := msg.BodyTextRef
	if key == "" {
		key = msg.ID
	}
	raw, err := e.db.LoadBodyText(key)
	if err != nil {
		return ""
	}
	return raw
}

// SearchLocalIDs 基于本地 SQLite FTS5 trigram 全文索引执行毫秒级中英文检索，返回命中的邮件 ID 列表。
func (e *Engine) SearchLocalIDs(accountID, query string, limit int) ([]string, error) {
	if e == nil || e.db == nil {
		return nil, nil
	}
	return e.db.SearchLocalIDs(accountID, query, limit)
}

// LocalSearchHits 提供跨视图可复用的完整 ID 集合，不受分页 API 的条数限制。
func (e *Engine) LocalSearchHits(ctx context.Context, query string) (map[string]bool, error) {
	return e.LocalSearchHitsByField(ctx, query, SearchFieldAll)
}

// LocalSearchHitsByField 按指定搜索字段执行本地 SQLite 检索，返回完整命中 ID 集合。
func (e *Engine) LocalSearchHitsByField(ctx context.Context, query string, field SearchField) (map[string]bool, error) {
	hits, _, err := e.LocalSearchHitsWithExcerptsByField(ctx, query, field)
	return hits, err
}

// LocalSearchHitsWithExcerptsByField 按指定搜索字段执行本地 SQLite 检索，
// 除返回完整命中 ID 集合外，还为「正文深处命中（默认摘要不含关键词）」的邮件提取紧凑上下文片段供列表高亮。
func (e *Engine) LocalSearchHitsWithExcerptsByField(ctx context.Context, query string, field SearchField) (map[string]bool, map[string]string, error) {
	hits := make(map[string]bool)
	excerpts := make(map[string]string)
	if e == nil || e.db == nil {
		return hits, excerpts, nil
	}
	err := e.db.visitLocalHitsByField(ctx, "", query, field, 0, true, func(id, excerpt string) {
		hits[id] = true
		if excerpt != "" {
			excerpts[id] = excerpt
		}
	})
	if err != nil {
		return nil, nil, err
	}
	return hits, excerpts, nil
}

// LoadMessageHTML 返回单封邮件自包含的完整 HTML（含 data URI 内嵌图，适合导出或需要完整文本的场景）。
func (e *Engine) LoadMessageHTML(msg Message) string {
	if msg.BodyHTML != "" {
		return msg.BodyHTML
	}
	if e.db == nil {
		return ""
	}
	key := msg.BodyHTMLRef
	if key == "" {
		key = msg.ID
	}
	raw, err := e.db.LoadBodyHTML(key)
	if err != nil {
		return ""
	}
	return raw
}

// LoadMessageHTMLForRender 返回单封邮件用于原生 WebView 渲染的紧凑 HTML：
// 保留 plume-img://<hash> 占位符而不展开大体积 Base64，配合自定义协议流式加载内嵌大图，避免主线程卡顿与内存暴涨。
func (e *Engine) LoadMessageHTMLForRender(msg Message) string {
	if msg.BodyHTML != "" {
		return msg.BodyHTML
	}
	if e.db == nil {
		return ""
	}
	key := msg.BodyHTMLRef
	if key == "" {
		key = msg.ID
	}
	raw, err := e.db.LoadBodyHTMLRaw(key)
	if err != nil {
		return ""
	}
	return raw
}

// ResolveInlineImage 按内容哈希解析 256 桶内嵌图片的本地路径与 MIME 类型。
func (e *Engine) ResolveInlineImage(hash string) (filePath, contentType string, ok bool) {
	if e == nil || e.db == nil {
		return "", "", false
	}
	return e.db.ResolveInlineImage(hash)
}

// ExpandInlineImages 将 HTML 中的 plume-img://<hash> 占位符按需还原为标准 data URI（供外发回复/转发邮件使用）。
func (e *Engine) ExpandInlineImages(htmlStr string) string {
	if e == nil || e.db == nil {
		return htmlStr
	}
	return e.db.ExpandInlineImages(htmlStr)
}

func (e *Engine) Accounts() []AccountConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]AccountConfig, len(e.accounts))
	copy(out, e.accounts)
	return out
}

func (e *Engine) FoldersFor(accountID string) []Folder {
	e.mu.RLock()
	defer e.mu.RUnlock()
	src := e.folders[accountID]
	out := make([]Folder, 0, len(src))
	for _, f := range src {
		if IsNonSelectableContainerMailbox(f.ID) {
			continue
		}
		out = append(out, f)
	}
	e.applyPendingDeleteFolderDeltasLocked(accountID, out)
	return out
}

func (e *Engine) AllMessages() []Message {
	e.mu.RLock()
	var out []Message
	if len(e.pendingDeletes) == 0 {
		for _, list := range e.messages {
			out = append(out, list...)
		}
	} else {
		for _, list := range e.messages {
			for _, m := range list {
				if projected, keep := e.projectMessageForPendingDeleteLocked(m); keep {
					out = append(out, projected)
				}
			}
		}
	}
	e.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Date.After(out[j].Date)
	})
	return out
}

func (e *Engine) newProviderForAccount(cfg AccountConfig, sec AccountSecrets) *IMAPProvider {
	prov := NewIMAPProvider(cfg, sec)
	accountID := cfg.ID
	if accountID != "" {
		prov.SetSecretsUpdatedCallback(func(updated AccountSecrets) {
			e.mu.RLock()
			exists := e.accountExistsLocked(accountID)
			e.mu.RUnlock()
			if !exists {
				return
			}
			if err := e.saveSecret(accountID, updated); err != nil {
				log.Printf("[mail] 持久化账号 %s 刷新后的 OAuth 令牌失败: %v", accountID, err)
			}
		})
	}
	return prov
}

// AddIMAPAccount 测试连接通过后保存 Gmail / QQ / 163 / iCloud / 自定义 IMAP 账号与授权码。
func (e *Engine) AddIMAPAccount(ctx context.Context, cfg AccountConfig, password string) (AccountConfig, error) {
	cfg.Email = strings.TrimSpace(cfg.Email)
	if cfg.Email == "" {
		return AccountConfig{}, errors.New("请填写邮箱地址")
	}
	if strings.TrimSpace(password) == "" {
		return AccountConfig{}, errors.New("请填写授权码或密码")
	}
	ApplyPreset(&cfg)
	if cfg.IMAPHost == "" {
		return AccountConfig{}, errors.New("请填写 IMAP 服务器地址")
	}

	if cfg.ID == "" {
		// 先检查是否已有同邮箱同类型账号，若存在直接沿用旧 ID 与默认发件标记，
		// 避免 newProviderForAccount 固化临时 ID 导致同步与后续操作全面错位。
		e.mu.RLock()
		for _, a := range e.accounts {
			if strings.EqualFold(a.Email, cfg.Email) && a.Provider == cfg.Provider {
				cfg.ID = a.ID
				cfg.IsDefault = a.IsDefault
				if cfg.CreatedAt.IsZero() {
					cfg.CreatedAt = a.CreatedAt
				}
				break
			}
		}
		e.mu.RUnlock()
		if cfg.ID == "" {
			cfg.ID = fmt.Sprintf("%s-%d", cfg.Provider, time.Now().UnixNano())
		}
	}
	if cfg.CreatedAt.IsZero() {
		cfg.CreatedAt = time.Now()
	}

	sec := AccountSecrets{Password: password}
	prov := e.newProviderForAccount(cfg, sec)
	if err := prov.TestConnection(ctx); err != nil {
		prov.Close()
		return AccountConfig{}, err
	}

	e.mu.Lock()
	if len(e.accounts) == 0 {
		cfg.IsDefault = true
	}
	replaced := false
	for i, a := range e.accounts {
		if strings.EqualFold(a.Email, cfg.Email) && a.Provider == cfg.Provider {
			cfg.ID = a.ID
			if a.IsDefault {
				cfg.IsDefault = true
			}
			e.accounts[i] = cfg
			replaced = true
			break
		}
	}
	if !replaced {
		e.accounts = append(e.accounts, cfg)
	}
	prov.UpdateAccountConfig(cfg)
	if err := e.saveSecret(cfg.ID, sec); err != nil {
		e.mu.Unlock()
		prov.Close()
		return AccountConfig{}, fmt.Errorf("保存授权码失败: %w", err)
	}
	if err := e.saveAccountsLocked(); err != nil {
		e.mu.Unlock()
		prov.Close()
		return AccountConfig{}, fmt.Errorf("保存账号配置失败: %w", err)
	}
	var oldProv Provider
	if old, ok := e.providers[cfg.ID]; ok {
		oldProv = old
	}
	e.providers[cfg.ID] = prov
	e.mu.Unlock()

	if oldProv != nil {
		if c, cok := oldProv.(interface{ Close() }); cok {
			c.Close()
		}
	}
	// 若实时推送已启动，为新增/更新的账号自动开启或重启 IDLE 监听
	e.ensureAccountWatcher(cfg)
	return cfg, nil
}

// AddOAuthAccount 验证 IMAP XOAUTH2 连通性后保存 OAuth2 邮箱账号（如 Outlook / Microsoft 365）并将令牌加密写入 vault.enc。
func (e *Engine) AddOAuthAccount(ctx context.Context, cfg AccountConfig, sec AccountSecrets) (AccountConfig, error) {
	cfg.Email = strings.TrimSpace(cfg.Email)
	if cfg.Email == "" {
		return AccountConfig{}, errors.New("未能从微软授权响应中识别邮箱地址，请手动填写邮箱地址后重试")
	}
	if strings.TrimSpace(sec.AccessToken) == "" && strings.TrimSpace(sec.RefreshToken) == "" {
		return AccountConfig{}, errors.New("缺少 OAuth2 访问令牌，请重新授权登录")
	}
	ApplyPreset(&cfg)
	if cfg.IMAPHost == "" {
		return AccountConfig{}, errors.New("请填写 IMAP 服务器地址")
	}

	e.mu.RLock()
	for _, a := range e.accounts {
		if strings.EqualFold(a.Email, cfg.Email) && a.Provider == cfg.Provider {
			cfg.ID = a.ID
			if cfg.CreatedAt.IsZero() {
				cfg.CreatedAt = a.CreatedAt
			}
			cfg.LastSyncAt = a.LastSyncAt
			break
		}
	}
	e.mu.RUnlock()

	if cfg.ID == "" {
		cfg.ID = fmt.Sprintf("%s-%d", cfg.Provider, time.Now().UnixNano())
	}
	if cfg.CreatedAt.IsZero() {
		cfg.CreatedAt = time.Now()
	}

	prov := e.newProviderForAccount(cfg, sec)
	if err := prov.TestConnection(ctx); err != nil {
		prov.Close()
		return AccountConfig{}, err
	}
	// TestConnection 期间如触发过刷新，落盘使用最新令牌快照
	latestSec := prov.secretsSnapshot()

	e.mu.Lock()
	if len(e.accounts) == 0 {
		cfg.IsDefault = true
	}
	replaced := false
	for i, a := range e.accounts {
		if a.ID == cfg.ID {
			if a.IsDefault {
				cfg.IsDefault = true
			}
			e.accounts[i] = cfg
			replaced = true
			break
		}
	}
	if !replaced {
		e.accounts = append(e.accounts, cfg)
	}
	if err := e.saveSecret(cfg.ID, latestSec); err != nil {
		e.mu.Unlock()
		prov.Close()
		return AccountConfig{}, fmt.Errorf("保存 OAuth 令牌失败: %w", err)
	}
	if err := e.saveAccountsLocked(); err != nil {
		e.mu.Unlock()
		prov.Close()
		return AccountConfig{}, fmt.Errorf("保存账号配置失败: %w", err)
	}
	var oldProv Provider
	if old, ok := e.providers[cfg.ID]; ok {
		oldProv = old
	}
	e.providers[cfg.ID] = prov
	e.mu.Unlock()

	if oldProv != nil {
		if c, cok := oldProv.(interface{ Close() }); cok {
			c.Close()
		}
	}
	e.ensureAccountWatcher(cfg)
	return cfg, nil
}

// ReauthorizeOAuthAccount 为已有 OAuth2 账号替换新授权令牌并验证连通性（保留原账号 ID 与本地邮件缓存）。
func (e *Engine) ReauthorizeOAuthAccount(ctx context.Context, accountID string, sec AccountSecrets, authEmail string) (AccountConfig, error) {
	e.mu.RLock()
	var prev AccountConfig
	found := false
	for _, a := range e.accounts {
		if a.ID == accountID {
			prev = a
			found = true
			break
		}
	}
	e.mu.RUnlock()
	if !found {
		return AccountConfig{}, errors.New("账号不存在")
	}
	if trimmed := strings.TrimSpace(authEmail); trimmed != "" && !strings.EqualFold(trimmed, prev.Email) {
		return AccountConfig{}, fmt.Errorf("浏览器登录的微软账号（%s）与当前账号（%s）不一致，请使用原邮箱账号重新授权", trimmed, prev.Email)
	}
	prov := e.newProviderForAccount(prev, sec)
	if err := prov.TestConnection(ctx); err != nil {
		prov.Close()
		return AccountConfig{}, err
	}
	latestSec := prov.secretsSnapshot()

	e.mu.Lock()
	if !e.accountExistsLocked(accountID) {
		e.mu.Unlock()
		prov.Close()
		return AccountConfig{}, errors.New("账号已被移除")
	}
	if err := e.saveSecret(accountID, latestSec); err != nil {
		e.mu.Unlock()
		prov.Close()
		return AccountConfig{}, fmt.Errorf("保存新 OAuth 令牌失败: %w", err)
	}
	var oldProv Provider
	if old, ok := e.providers[accountID]; ok {
		oldProv = old
	}
	e.providers[accountID] = prov
	e.mu.Unlock()

	if oldProv != nil {
		if c, cok := oldProv.(interface{ Close() }); cok {
			c.Close()
		}
	}
	e.ensureAccountWatcher(prev)
	return prev, nil
}

// AccountOAuthMeta 返回账号的非敏感 OAuth 配置元数据，供 UI 展示授权状态（绝不返回任何令牌明文）。
type AccountOAuthMeta struct {
	IsOAuth         bool
	HasRefreshToken bool
	ClientID        string
	TenantID        string
	TokenExpiry     time.Time
}

// LoadAccountOAuthMeta 读取指定账号的非敏感 OAuth 状态元数据。
func (e *Engine) LoadAccountOAuthMeta(accountID string) AccountOAuthMeta {
	e.mu.RLock()
	var acct AccountConfig
	found := false
	for _, a := range e.accounts {
		if a.ID == accountID {
			acct = a
			found = true
			break
		}
	}
	e.mu.RUnlock()
	if !found {
		return AccountOAuthMeta{}
	}
	sec, err := e.loadSecret(accountID)
	if err != nil {
		return AccountOAuthMeta{IsOAuth: acct.Provider == ProviderOutlook}
	}
	return AccountOAuthMeta{
		IsOAuth:         IsOAuthAccount(acct, sec),
		HasRefreshToken: strings.TrimSpace(sec.RefreshToken) != "",
		ClientID:        strings.TrimSpace(sec.ClientID),
		TenantID:        strings.TrimSpace(sec.TenantID),
		TokenExpiry:     sec.TokenExpiry,
	}
}

// ReorderAccounts 将 fromID 账号拖动移动到 toID 账号所在位置，并持久化保存最新顺序。
func (e *Engine) ReorderAccounts(fromID, toID string) error {
	if fromID == "" || toID == "" || fromID == toID {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	fromIdx, toIdx := -1, -1
	for i, a := range e.accounts {
		if a.ID == fromID {
			fromIdx = i
		}
		if a.ID == toID {
			toIdx = i
		}
	}
	if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
		return nil
	}
	moved := e.accounts[fromIdx]
	e.accounts = append(e.accounts[:fromIdx], e.accounts[fromIdx+1:]...)
	if toIdx > len(e.accounts) {
		toIdx = len(e.accounts)
	}
	e.accounts = append(e.accounts[:toIdx], append([]AccountConfig{moved}, e.accounts[toIdx:]...)...)
	return e.saveAccountsLocked()
}

// UpdateAccount 更新已有邮箱账号的配置（显示名、标签、标识颜色、默认发件、服务器参数及可选新授权码）。
// 当 newPassword 为空时自动沿用系统钥匙串中已保存的原授权码；修改服务器参数或新授权码时会先验证连通性。
func (e *Engine) UpdateAccount(ctx context.Context, cfg AccountConfig, newPassword string) (AccountConfig, error) {
	cfg.Email = strings.TrimSpace(cfg.Email)
	if cfg.ID == "" {
		return AccountConfig{}, errors.New("缺少账号标识")
	}
	if cfg.Email == "" {
		return AccountConfig{}, errors.New("请填写邮箱地址")
	}
	ApplyPreset(&cfg)
	if cfg.IMAPHost == "" {
		return AccountConfig{}, errors.New("请填写 IMAP 服务器地址")
	}

	e.mu.RLock()
	var prev AccountConfig
	found := false
	for _, a := range e.accounts {
		if a.ID == cfg.ID {
			prev = a
			found = true
			break
		}
	}
	e.mu.RUnlock()
	if !found {
		return AccountConfig{}, errors.New("账号不存在")
	}

	cfg.CreatedAt = prev.CreatedAt
	cfg.LastSyncAt = prev.LastSyncAt

	sec, err := e.loadSecret(cfg.ID)
	if err != nil {
		sec = AccountSecrets{}
	}
	isOAuth := IsOAuthAccount(cfg, sec)
	passwordChanged := !isOAuth && strings.TrimSpace(newPassword) != ""
	if passwordChanged {
		sec.Password = strings.TrimSpace(newPassword)
	}
	if !isOAuth && strings.TrimSpace(sec.Password) == "" {
		return AccountConfig{}, errors.New("请输入授权码或密码")
	}
	if isOAuth && strings.TrimSpace(sec.AccessToken) == "" && strings.TrimSpace(sec.RefreshToken) == "" {
		return AccountConfig{}, ErrOAuthReauthRequired
	}

	connChanged := passwordChanged ||
		!strings.EqualFold(prev.Email, cfg.Email) ||
		!strings.EqualFold(prev.Username, cfg.Username) ||
		!strings.EqualFold(prev.IMAPHost, cfg.IMAPHost) ||
		prev.IMAPPort != cfg.IMAPPort ||
		!strings.EqualFold(prev.IMAPTLS, cfg.IMAPTLS) ||
		!strings.EqualFold(prev.SMTPHost, cfg.SMTPHost) ||
		prev.SMTPPort != cfg.SMTPPort ||
		!strings.EqualFold(prev.SMTPTLS, cfg.SMTPTLS)

	var newProv Provider
	if connChanged {
		prov := e.newProviderForAccount(cfg, sec)
		if err := prov.TestConnection(ctx); err != nil {
			prov.Close()
			return AccountConfig{}, err
		}
		// 若旧实例在测试窗口内刚好刷新了 OAuth 令牌，把保险箱最新凭据同步进新实例避免回退旧 RefreshToken
		if isOAuth {
			if latestSec, lerr := e.loadSecret(cfg.ID); lerr == nil {
				prov.UpdateSecrets(latestSec)
			}
		}
		newProv = prov
	}

	e.mu.Lock()
	for i := range e.accounts {
		if cfg.IsDefault && e.accounts[i].ID != cfg.ID {
			e.accounts[i].IsDefault = false
		}
		if e.accounts[i].ID == cfg.ID {
			e.accounts[i] = cfg
		}
	}
	if passwordChanged {
		if err := e.saveSecret(cfg.ID, sec); err != nil {
			e.mu.Unlock()
			if c, ok := newProv.(interface{ Close() }); ok {
				c.Close()
			}
			return AccountConfig{}, fmt.Errorf("保存授权码失败: %w", err)
		}
	}
	if err := e.saveAccountsLocked(); err != nil {
		e.mu.Unlock()
		if c, ok := newProv.(interface{ Close() }); ok {
			c.Close()
		}
		return AccountConfig{}, fmt.Errorf("保存账号配置失败: %w", err)
	}
	// 同步刷新本地缓存消息中的账号标签与色值，并在解锁后单条 SQL 更新数据库
	updatedDisplay := false
	if msgs, ok := e.messages[cfg.ID]; ok {
		for i := range msgs {
			msgs[i].AccountLabel = cfg.Label
			msgs[i].AccountColorHex = cfg.ColorHex
		}
		e.messages[cfg.ID] = msgs
		updatedDisplay = true
	}
	var oldProv Provider
	var cfgUpdProv interface{ UpdateAccountConfig(AccountConfig) }
	if newProv != nil {
		if old, ok := e.providers[cfg.ID]; ok {
			oldProv = old
		}
		e.providers[cfg.ID] = newProv
	} else if curProv, ok := e.providers[cfg.ID]; ok {
		if upd, ok := curProv.(interface{ UpdateAccountConfig(AccountConfig) }); ok {
			cfgUpdProv = upd
		}
	}
	e.mu.Unlock()
	if cfgUpdProv != nil {
		cfgUpdProv.UpdateAccountConfig(cfg)
	}
	if updatedDisplay && e.db != nil {
		_ = e.db.UpdateAccountDisplay(cfg.ID, cfg.Label, cfg.ColorHex)
	}

	if oldProv != nil {
		if c, cok := oldProv.(interface{ Close() }); cok {
			c.Close()
		}
	}
	if connChanged {
		e.ensureAccountWatcher(cfg)
	}
	return cfg, nil
}

// TestAccountConnection 使用当前表单参数（未输入新密码则沿用原密码/OAuth 令牌）测试账号连通性。
func (e *Engine) TestAccountConnection(ctx context.Context, cfg AccountConfig, newPassword string) error {
	ApplyPreset(&cfg)
	var sec AccountSecrets
	if cfg.ID != "" {
		if loaded, err := e.loadSecret(cfg.ID); err == nil {
			sec = loaded
		}
	}
	if IsOAuthAccount(cfg, sec) {
		if strings.TrimSpace(sec.AccessToken) == "" && strings.TrimSpace(sec.RefreshToken) == "" {
			return ErrOAuthReauthRequired
		}
		prov := e.newProviderForAccount(cfg, sec)
		defer func() {
			prov.Close()
			// 若测试连接过程中触发了 OAuth 令牌轮换，必须同步回运行中的正式 Provider，防止旧实例后续报 invalid_grant
			if cfg.ID != "" {
				if latestSec, lerr := e.loadSecret(cfg.ID); lerr == nil {
					e.mu.RLock()
					curProv := e.providers[cfg.ID]
					e.mu.RUnlock()
					if upd, ok := curProv.(interface{ UpdateSecrets(AccountSecrets) }); ok {
						upd.UpdateSecrets(latestSec)
					}
				}
			}
		}()
		if err := prov.TestConnection(ctx); err != nil {
			return err
		}
		if cfg.SMTPHost != "" {
			return prov.testSMTP(ctx)
		}
		return nil
	}
	pw := strings.TrimSpace(newPassword)
	if pw == "" {
		pw = strings.TrimSpace(sec.Password)
	}
	if pw == "" {
		return errors.New("请填写授权码或密码")
	}
	prov := e.newProviderForAccount(cfg, AccountSecrets{Password: pw})
	defer prov.Close()
	if err := prov.TestConnection(ctx); err != nil {
		return err
	}
	// 自定义邮箱可独立设置两种加密方式，测试发信只验证登录，不投递邮件。
	if cfg.Provider == ProviderIMAP && cfg.SMTPHost != "" {
		return prov.testSMTP(ctx)
	}
	return nil
}

func (e *Engine) RemoveAccount(accountID string) error {
	// 先立即停止对应账号的实时推送 goroutine，杜绝泄露
	e.stopAccountWatcher(accountID)

	e.mu.Lock()
	next := make([]AccountConfig, 0, len(e.accounts))
	for _, a := range e.accounts {
		if a.ID != accountID {
			next = append(next, a)
		}
	}
	if len(next) > 0 {
		hasDefault := false
		for _, a := range next {
			if a.IsDefault {
				hasDefault = true
				break
			}
		}
		if !hasDefault {
			next[0].IsDefault = true
		}
	}
	e.accounts = next
	delete(e.folders, accountID)
	delete(e.messages, accountID)
	e.bumpDataVersion()
	prefix := accountID + "\x00"
	for k := range e.lastFolderSync {
		if strings.HasPrefix(k, prefix) {
			delete(e.lastFolderSync, k)
		}
	}
	for k := range e.folderUIDValidity {
		if strings.HasPrefix(k, prefix) {
			delete(e.folderUIDValidity, k)
		}
	}
	for k := range e.folderPages {
		if strings.HasPrefix(k, prefix) {
			delete(e.folderPages, k)
		}
	}
	for k := range e.pendingRead {
		if strings.HasPrefix(k, prefix) {
			delete(e.pendingRead, k)
		}
	}
	for k := range e.pendingDeletes {
		if strings.HasPrefix(k, prefix) {
			delete(e.pendingDeletes, k)
		}
	}
	for k := range e.pendingMoves {
		if strings.HasPrefix(k, prefix) {
			delete(e.pendingMoves, k)
		}
	}
	for k := range e.trashOrigins {
		if strings.HasPrefix(k, prefix) {
			delete(e.trashOrigins, k)
		}
	}
	if len(e.rules) > 0 {
		keptRules := e.rules[:0]
		for _, r := range e.rules {
			if r.AccountID != accountID {
				keptRules = append(keptRules, r)
			}
		}
		e.rules = keptRules
		_ = e.saveRulesLocked()
	}
	oldProv := e.providers[accountID]
	delete(e.providers, accountID)
	err := e.saveAccountsLocked()
	e.mu.Unlock()

	if oldProv != nil {
		if c, ok := oldProv.(interface{ Close() }); ok {
			c.Close()
		}
	}
	_ = e.store.DeleteSecret("acct:" + accountID)
	if e.db != nil {
		_ = e.db.DeleteAccountData(accountID)
	}
	return err
}

func (e *Engine) saveSecret(accountID string, sec AccountSecrets) error {
	raw, err := json.Marshal(sec)
	if err != nil {
		return err
	}
	return e.store.SetSecret("acct:"+accountID, raw)
}

func (e *Engine) loadSecret(accountID string) (AccountSecrets, error) {
	raw, err := e.store.GetSecret("acct:" + accountID)
	if err != nil {
		return AccountSecrets{}, err
	}
	var sec AccountSecrets
	if err := json.Unmarshal(raw, &sec); err != nil {
		return AccountSecrets{}, err
	}
	return sec, nil
}

func (e *Engine) providerFor(accountID string) (Provider, AccountConfig, error) {
	e.mu.RLock()
	var acct AccountConfig
	found := false
	for _, a := range e.accounts {
		if a.ID == accountID {
			acct = a
			found = true
			break
		}
	}
	prov := e.providers[accountID]
	e.mu.RUnlock()

	if !found {
		return nil, AccountConfig{}, fmt.Errorf("未找到账号 %s", accountID)
	}
	if prov != nil {
		return prov, acct, nil
	}

	sec, err := e.loadSecret(accountID)
	if err != nil {
		return nil, acct, fmt.Errorf("读取账号凭据失败: %w", err)
	}
	prov = e.newProviderForAccount(acct, sec)
	e.mu.Lock()
	stillExists := false
	for _, a := range e.accounts {
		if a.ID == accountID {
			stillExists = true
			break
		}
	}
	if !stillExists {
		e.mu.Unlock()
		if c, ok := prov.(interface{ Close() }); ok {
			c.Close()
		}
		return nil, AccountConfig{}, fmt.Errorf("未找到账号 %s", accountID)
	}
	if existing := e.providers[accountID]; existing != nil {
		e.mu.Unlock()
		if c, ok := prov.(interface{ Close() }); ok {
			c.Close()
		}
		return existing, acct, nil
	}
	e.providers[accountID] = prov
	e.mu.Unlock()
	return prov, acct, nil
}

// RecentlySyncedFolder 检查某文件夹是否在指定冷却窗口内刚同步过，避免用户快速连点重复打扰远端。
func (e *Engine) RecentlySyncedFolder(accountID, folderID string, within time.Duration) bool {
	if folderID == "" {
		folderID = "INBOX"
	}
	key := accountID + "\x00" + folderID
	e.mu.RLock()
	last := e.lastFolderSync[key]
	_, busy := e.inFlight[key]
	e.mu.RUnlock()
	return busy || (!last.IsZero() && time.Since(last) < within)
}

// waitInFlight 零轮询阻塞等待同目录前序在途同步完成，支持 ctx 取消。
func (e *Engine) waitInFlight(ctx context.Context, flightKey string) error {
	e.mu.RLock()
	done := e.inFlight[flightKey]
	e.mu.RUnlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SyncAccount 同步单个账号的指定文件夹（默认 INBOX），支持流式批次增量合并、历史分页游标与局部缓存更新，
// 绝不擦除其他已预同步文件夹或已翻页加载的历史邮件。
// SearchAccount 对指定账号执行云端 IMAP 全文检索并安全合并结果进内存缓存：
// - folderID 非空时仅检索该目录；
// - folderID 为空时智能覆盖主要目录（Gmail 优先 [Gmail]/All Mail，其余邮箱优先收件箱/已发送/归档并继续覆盖自定义文件夹）。
func (e *Engine) SearchAccount(ctx context.Context, accountID, folderID, query string, maxResults int) ([]Message, error) {
	return e.SearchAccountStreamWithField(ctx, accountID, folderID, query, SearchFieldAll, maxResults, nil)
}

// SearchAccountStream 是 SearchAccount 的流式增量版本：每当远端任意目录拉回一批匹配邮件，
// 立刻写入引擎缓存并通过 onBatch 回传给上层，无需苦等所有目录或所有账号全部扫完才上屏。
func (e *Engine) SearchAccountStream(ctx context.Context, accountID, folderID, query string, maxResults int, onBatch func([]Message)) ([]Message, error) {
	return e.SearchAccountStreamWithField(ctx, accountID, folderID, query, SearchFieldAll, maxResults, onBatch)
}

// SearchAccountStreamWithField 支持按指定字段（全部/发件人/收件人/主题/正文/附件）执行流式云端检索。
func (e *Engine) SearchAccountStreamWithField(ctx context.Context, accountID, folderID, query string, field SearchField, maxResults int, onBatch func([]Message)) ([]Message, error) {
	q := strings.TrimSpace(query)
	if q == "" || accountID == "" {
		return nil, nil
	}
	if maxResults <= 0 {
		maxResults = 30
	}
	f := NormalizeSearchField(field)

	var targetFolders []string
	if dir := strings.TrimSpace(folderID); dir != "" {
		targetFolders = []string{dir}
	} else {
		_, acct, err := e.providerFor(accountID)
		if err != nil {
			return nil, err
		}
		folders := e.FoldersFor(accountID)
		targetFolders = pickSearchFolders(acct.Provider, folders)
	}

	altQueries := e.resolveSearchAltQueries(accountID, q, f)

	var (
		all     []Message
		seen    = make(map[string]bool)
		lastErr error
	)
	emitUnique := func(batch []Message) {
		if len(batch) == 0 {
			return
		}
		fresh := make([]Message, 0, len(batch))
		for _, m := range batch {
			if !seen[m.ID] {
				seen[m.ID] = true
				all = append(all, m)
				fresh = append(fresh, m)
			}
		}
		if len(fresh) > 0 && onBatch != nil {
			onBatch(fresh)
		}
	}

	for _, box := range targetFolders {
		if ctx.Err() != nil || len(all) >= maxResults {
			break
		}
		remain := maxResults - len(all)
		res, err := e.SyncAccount(ctx, accountID, SyncOptions{
			FolderID:    box,
			Query:       q,
			SearchField: f,
			AltQueries:  altQueries,
			MaxResults:  remain,
			OnBatch:     emitUnique,
			Priority:    true,
		})
		if err != nil {
			lastErr = err
			continue
		}
		if res == nil || len(res.Messages) == 0 {
			continue
		}
		// 兼容未在 Provider 内调用 OnBatch 的实现（如 MockProvider）
		emitUnique(res.Messages)
	}

	if len(all) > 0 {
		e.mu.Lock()
		resolved := e.preserveExistingFullBodiesLocked(accountID, all)
		e.mu.Unlock()
		if e.db != nil {
			_ = e.db.UpsertMessages(resolved)
		}
		e.mu.Lock()
		e.messages[accountID] = mergeFolderMessages(e.messages[accountID], resolved)
		e.mu.Unlock()
		all = resolved
		sort.SliceStable(all, func(i, j int) bool {
			return all[i].Date.After(all[j].Date)
		})
	}
	if len(all) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return all, nil
}

// resolveSearchAltQueries 当用户用中文等非 ASCII 姓名搜索邮件（全部/发件人/收件人）时，
// 从本地已缓存邮件与联系人中反查对应的纯 ASCII 邮箱地址，供 IMAP 侧走高速单键 ASCII SEARCH。
func (e *Engine) resolveSearchAltQueries(accountID, query string, field SearchField) []string {
	q := strings.TrimSpace(query)
	if q == "" || isASCIIString(q) {
		return nil
	}
	switch NormalizeSearchField(field) {
	case SearchFieldAll, SearchFieldFrom, SearchFieldTo:
	default:
		return nil
	}
	const maxAltQueries = 5
	ql := strings.ToLower(q)
	seen := make(map[string]bool)
	var out []string
	addEmail := func(raw string) {
		if len(out) >= maxAltQueries {
			return
		}
		_, em := ParseAddress(raw)
		em = strings.ToLower(strings.TrimSpace(em))
		if em == "" || !strings.Contains(em, "@") || !isASCIIString(em) || seen[em] {
			return
		}
		seen[em] = true
		out = append(out, em)
	}

	// 1. 优先查当前账号已缓存邮件中的显示名匹配
	e.mu.RLock()
	msgs := e.messages[accountID]
	for i := range msgs {
		m := &msgs[i]
		if strings.Contains(strings.ToLower(m.FromName), ql) {
			addEmail(m.FromEmail)
		}
		for _, addr := range m.To {
			name, em := ParseAddress(addr)
			if strings.Contains(strings.ToLower(name), ql) {
				addEmail(em)
			}
		}
		for _, addr := range m.Cc {
			name, em := ParseAddress(addr)
			if strings.Contains(strings.ToLower(name), ql) {
				addEmail(em)
			}
		}
		if len(out) >= maxAltQueries {
			break
		}
	}
	e.mu.RUnlock()

	// 2. 补充通讯录中按姓名/昵称/备注匹配的联系人邮箱
	if len(out) < maxAltQueries && e.db != nil {
		if contacts, err := e.db.ListContacts(ContactFilter{Query: q}); err == nil {
			for _, c := range contacts {
				if strings.Contains(strings.ToLower(c.DisplayName), ql) || strings.Contains(strings.ToLower(c.Notes), ql) {
					addEmail(c.Email)
				}
				if len(out) >= maxAltQueries {
					break
				}
			}
		}
	}
	return out
}

// pickSearchFolders 为全局云端搜索选择覆盖最全且不重复拉取的目录集合：
// - Gmail 的 [Gmail]/All Mail 已包含全部标签邮件，一次检索即可全覆盖；
// - 其余邮局按「收件箱 → 已发送 → 归档 → 自定义文件夹」顺序排列，排除废纸篓、垃圾邮件、草稿箱、星标及不可选容器目录。
func pickSearchFolders(provider ProviderType, folders []Folder) []string {
	var inboxID, sentID, archiveID string
	var customIDs []string
	for _, f := range folders {
		id := strings.TrimSpace(f.ID)
		if id == "" {
			continue
		}
		switch f.Role {
		case RoleInbox:
			if inboxID == "" {
				inboxID = id
			}
		case RoleSent:
			if sentID == "" {
				sentID = id
			}
		case RoleArchive:
			if archiveID == "" {
				archiveID = id
			}
		case RoleCustom:
			// 跳过类似 [Gmail] / [Google Mail] 的只含子目录不可选容器节点
			if IsNonSelectableContainerMailbox(id) {
				continue
			}
			customIDs = append(customIDs, id)
		}
	}
	if inboxID == "" {
		inboxID = "INBOX"
	}
	// Gmail 的 [Gmail]/All Mail 已包含收件箱、已发送、归档及自定义标签全部邮件，一次 SEARCH 即可完整命中
	if provider == ProviderGmail && archiveID != "" {
		return []string{archiveID}
	}
	seen := make(map[string]bool)
	var out []string
	appendUnique := func(id string) {
		if id == "" {
			return
		}
		key := strings.ToLower(id)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, id)
	}
	appendUnique(inboxID)
	appendUnique(sentID)
	appendUnique(archiveID)
	for _, id := range customIDs {
		appendUnique(id)
	}
	return out
}

func (e *Engine) SyncAccount(ctx context.Context, accountID string, opts SyncOptions) (*SyncResult, error) {
	return e.syncAccount(ctx, accountID, opts, nil)
}

// 全量同步传入已完成的邮件 ID，分页时跳过刚刚处理的 UID，并将小批次合并到页末提交。
func (e *Engine) syncAccount(ctx context.Context, accountID string, opts SyncOptions, seenIDs map[string]bool) (*SyncResult, error) {
	targetBox := strings.TrimSpace(opts.FolderID)
	if targetBox == "" {
		targetBox = "INBOX"
	}
	flightKey := accountID + "\x00" + targetBox
	if opts.Query == "" {
		e.mu.Lock()
		if _, busy := e.inFlight[flightKey]; busy {
			e.mu.Unlock()
			return nil, nil
		}
		doneCh := make(chan struct{})
		e.inFlight[flightKey] = doneCh
		e.mu.Unlock()
		defer func() {
			e.mu.Lock()
			delete(e.inFlight, flightKey)
			e.mu.Unlock()
			close(doneCh)
		}()
	}

	prov, acct, err := e.providerFor(accountID)
	if err != nil {
		e.recordAccountError(accountID, err.Error())
		return nil, err
	}

	// 常规同步拉取远端列表前，先补发该账号之前失败待重试的已读/未读标记，避免远端旧状态回滚本地蓝点
	if opts.Query == "" {
		e.flushFailedPendingReads(ctx, accountID, prov)
	}
	syncStartedAt := time.Now()

	// 仅针对收件箱常规最新同步检测新到达未读邮件，且必须在流式 OnBatch 写入缓存前抓取基线快照，
	// 避免定时同步/手动刷新提前把新邮件写入本地缓存后吞掉提醒。
	isHistoryPaging := opts.BeforeSeq > 0 || opts.BeforeUID > 0
	trackNewMail := opts.Query == "" && !isHistoryPaging && strings.EqualFold(targetBox, "INBOX")
	var (
		beforeRemoteIDs  map[string]struct{}
		latestInboxDate  time.Time
		hasInboxBaseline bool
	)
	if trackNewMail {
		beforeRemoteIDs, latestInboxDate, hasInboxBaseline = e.snapshotInboxSyncBaseline(accountID, flightKey)
	}

	userOnBatch := opts.OnBatch
	syncOpts := opts
	syncOpts.FolderID = targetBox
	if syncOpts.MaxResults <= 0 {
		syncOpts.MaxResults = e.DefaultSyncLimit()
	}
	var uidValidityReset atomic.Bool
	if syncOpts.Query == "" {
		// 收集目标文件夹已缓存的 UID -> Message 映射与 UIDVALIDITY，供 IMAPProvider 执行轻量 UID+FLAGS 增量同步，
		// 避免对已同步邮件重复下载正文。
		e.mu.RLock()
		if existingMsgs := e.messages[accountID]; len(existingMsgs) > 0 {
			cachedUIDs := make(map[uint32]Message)
			for i := range existingMsgs {
				m := &existingMsgs[i]
				if seenIDs[m.ID] {
					continue
				}
				if !slices.Contains(m.FolderIDs, targetBox) {
					continue
				}
				box, uid, perr := splitRemoteID(m.RemoteID)
				if perr == nil && uid > 0 && box == targetBox {
					cachedUIDs[uint32(uid)] = *m
				}
			}
			if len(cachedUIDs) > 0 {
				syncOpts.CachedUIDs = cachedUIDs
			}
		}
		syncOpts.CachedUIDValidity = e.folderUIDValidity[flightKey]
		e.mu.RUnlock()

		syncOpts.OnUIDValidityChanged = func(newVal uint32) {
			uidValidityReset.Store(true)
			log.Printf("[mail] 检测到文件夹 UIDVALIDITY 变更 (account=%s folder=%q old=%d new=%d)，失效旧代际缓存防正文错配",
				accountID, targetBox, syncOpts.CachedUIDValidity, newVal)
		}
	}
	var partial []Message
	var commitPartial func([]Message)
	if syncOpts.Query == "" || userOnBatch != nil {
		syncOpts.OnBatch = func(batch []Message) {
			resolved := batch
			if len(batch) > 0 {
				e.mu.Lock()
				if !e.accountExistsLocked(accountID) {
					e.mu.Unlock()
					return
				}
				// UIDVALIDITY 已变化时严禁复用旧 UID 的正文，防止新旧邮件正文张冠李戴
				if !uidValidityReset.Load() {
					resolved = e.preserveExistingFullBodiesLocked(accountID, batch)
				}
				resolved = e.filterPendingDeletesLocked(accountID, syncStartedAt, resolved)
				if len(resolved) == 0 {
					e.mu.Unlock()
					return
				}
				e.applyPendingReadOverridesLocked(accountID, syncStartedAt, resolved, false)
				newForContacts := e.filterNewMessagesLocked(accountID, resolved)
				e.mu.Unlock()
				if e.db != nil {
					if err := e.db.UpsertMessages(resolved); err != nil {
						log.Printf("[mail] 流式写入 SQLite 缓存失败 (account=%s): %v", accountID, err)
					} else if len(newForContacts) > 0 {
						e.recordContactsFromMessages(newForContacts, true)
					}
				}
				e.mu.Lock()
				if !e.accountExistsLocked(accountID) {
					e.mu.Unlock()
					return
				}
				resolved = e.filterPendingDeletesLocked(accountID, syncStartedAt, resolved)
				if len(resolved) == 0 {
					e.mu.Unlock()
					return
				}
				e.applyPendingReadOverridesLocked(accountID, syncStartedAt, resolved, false)
				e.messages[accountID] = mergeFolderMessages(e.messages[accountID], resolved)
				e.bumpDataVersion()
				e.mu.Unlock()
			}
			if seenIDs == nil && userOnBatch != nil {
				userOnBatch(resolved)
			}
		}
		if seenIDs != nil {
			// 成功时只提交整页。中断时复用普通同步的增量写入，不能用半页结果覆盖整个目录。
			commitPartial = syncOpts.OnBatch
			syncOpts.OnBatch = func(batch []Message) {
				if len(batch) == 0 {
					return
				}
				if partial == nil {
					partial = make([]Message, 0, fullFolderSyncPageSize)
				}
				partial = append(partial, batch...)
				if userOnBatch != nil {
					userOnBatch(batch)
				}
			}
		}
	}

	log.Printf("[mail] 开始同步账号 %s (%s) folder=%q queryLen=%d beforeSeq=%d beforeUID=%d limit=%d cached=%d",
		acct.Email, acct.Provider, targetBox, len([]rune(syncOpts.Query)), syncOpts.BeforeSeq, syncOpts.BeforeUID, syncOpts.MaxResults, len(syncOpts.CachedUIDs))
	res, err := prov.Sync(ctx, syncOpts)
	if err != nil {
		if len(partial) > 0 && !uidValidityReset.Load() {
			commitPartial(partial)
		}
		if errors.Is(err, context.Canceled) {
			log.Printf("[mail] 同步账号 %s (%s) 已取消", acct.Email, targetBox)
			return nil, err
		}
		log.Printf("[mail] 同步账号 %s (%s) 失败: %v", acct.Email, targetBox, err)
		e.recordAccountError(accountID, err.Error())
		return nil, err
	}
	if res.SyncedAt.IsZero() {
		res.SyncedAt = time.Now()
	}
	if syncOpts.Query == "" && syncOpts.CachedUIDValidity > 0 && res.UIDValidity > 0 && syncOpts.CachedUIDValidity != res.UIDValidity {
		uidValidityReset.Store(true)
	}
	uidChanged := uidValidityReset.Load()

	folderUnreadDelta := map[string]int{}
	if syncOpts.Query == "" && (len(res.Messages) > 0 || len(res.UpdatedOlder) > 0) {
		e.mu.Lock()
		if !e.accountExistsLocked(accountID) {
			e.mu.Unlock()
			return nil, context.Canceled
		}
		resolvedRes := res.Messages
		if !uidChanged && len(resolvedRes) > 0 {
			resolvedRes = e.preserveExistingFullBodiesLocked(accountID, res.Messages)
		}
		if len(resolvedRes) > 0 {
			resolvedRes = e.filterPendingDeletesLocked(accountID, syncStartedAt, resolvedRes)
		}
		if len(resolvedRes) > 0 {
			mergeFolderUnreadDelta(folderUnreadDelta, e.applyPendingReadOverridesLocked(accountID, syncStartedAt, resolvedRes, false))
		}
		resolvedOlder := res.UpdatedOlder
		if !uidChanged && len(resolvedOlder) > 0 {
			resolvedOlder = e.preserveExistingFullBodiesLocked(accountID, res.UpdatedOlder)
			resolvedOlder = e.filterPendingDeletesLocked(accountID, syncStartedAt, resolvedOlder)
			mergeFolderUnreadDelta(folderUnreadDelta, e.applyPendingReadOverridesLocked(accountID, syncStartedAt, resolvedOlder, false))
		}
		var changedIdxs []int
		if len(resolvedRes) > 0 {
			if uidChanged {
				changedIdxs = make([]int, len(resolvedRes))
				for i := range resolvedRes {
					changedIdxs[i] = i
				}
			} else {
				changedIdxs = diffChangedMessageIndices(e.messages[accountID], resolvedRes)
			}
		}
		var olderChangedIdxs []int
		if !uidChanged && len(resolvedOlder) > 0 {
			olderChangedIdxs = diffChangedMessageIndices(e.messages[accountID], resolvedOlder)
		}
		newForContacts := e.filterNewMessagesLocked(accountID, resolvedRes)
		e.mu.Unlock()
		if e.db != nil && (len(changedIdxs) > 0 || len(olderChangedIdxs) > 0) {
			toPersist := make([]Message, 0, len(changedIdxs)+len(olderChangedIdxs))
			for _, idx := range changedIdxs {
				toPersist = append(toPersist, resolvedRes[idx])
			}
			for _, idx := range olderChangedIdxs {
				toPersist = append(toPersist, resolvedOlder[idx])
			}
			if err := e.db.UpsertMessages(toPersist); err != nil {
				log.Printf("[mail] 写入 SQLite 邮件缓存失败 (account=%s): %v", accountID, err)
			} else {
				for i, idx := range changedIdxs {
					resolvedRes[idx] = toPersist[i]
				}
				base := len(changedIdxs)
				for i, idx := range olderChangedIdxs {
					resolvedOlder[idx] = toPersist[base+i]
				}
				if len(newForContacts) > 0 {
					e.recordContactsFromMessages(newForContacts, true)
				}
			}
		}
		res.Messages = resolvedRes
		res.UpdatedOlder = resolvedOlder
	}

	var (
		foldersToSave    []Folder
		updateFolders    bool
		updateSingleMeta bool
		singleMetaUnread = -1
		deleteIDs        []string
	)
	e.mu.Lock()
	if !e.accountExistsLocked(accountID) {
		e.mu.Unlock()
		return nil, context.Canceled
	}
	if syncOpts.Query == "" && (len(res.Messages) > 0 || len(res.UpdatedOlder) > 0) {
		res.Messages = e.filterPendingDeletesLocked(accountID, syncStartedAt, res.Messages)
		res.UpdatedOlder = e.filterPendingDeletesLocked(accountID, syncStartedAt, res.UpdatedOlder)
		prunePending := !isHistoryPaging
		if len(res.UpdatedOlder) > 0 && !uidChanged {
			mergeFolderUnreadDelta(folderUnreadDelta, e.applyPendingReadOverridesLocked(accountID, syncStartedAt, res.UpdatedOlder, false))
		}
		if len(res.Messages) > 0 {
			mergeFolderUnreadDelta(folderUnreadDelta, e.applyPendingReadOverridesLocked(accountID, syncStartedAt, res.Messages, prunePending))
		} else if prunePending {
			e.pruneCompletedPendingReadsLocked(accountID, syncStartedAt)
		}
	} else if syncOpts.Query == "" && !isHistoryPaging {
		e.pruneCompletedPendingReadsLocked(accountID, syncStartedAt)
	}
	if syncOpts.Query == "" && !isHistoryPaging {
		e.pruneExpiredPendingDeletesLocked(time.Now())
	}
	if syncOpts.Query == "" && res.UIDValidity > 0 {
		e.folderUIDValidity[flightKey] = res.UIDValidity
	}
	if len(res.Folders) > 0 {
		adjustedFolders := mergeFolderSyncMetadata(e.folders[accountID], res.Folders, targetBox, res, syncOpts.Query == "" && !isHistoryPaging)
		applyFolderUnreadDelta(adjustedFolders, folderUnreadDelta)
		res.Folders = adjustedFolders
		e.folders[accountID] = adjustedFolders
		foldersToSave = append([]Folder(nil), adjustedFolders...)
		updateFolders = true
	} else if syncOpts.Query == "" && !isHistoryPaging {
		// 即使未返回全量文件夹列表，也要在内存与数据库持久化当前目录的同步时间与 UIDVALIDITY
		cur := append([]Folder(nil), e.folders[accountID]...)
		for i := range cur {
			if cur[i].ID == targetBox {
				cur[i].Total = int(res.TotalMessages)
				if res.UIDValidity > 0 {
					cur[i].UIDValidity = res.UIDValidity
				}
				cur[i].LastSyncedAt = res.SyncedAt
				e.folders[accountID] = cur
				break
			}
		}
		updateSingleMeta = true
	}
	if syncOpts.Query == "" {
		page := e.folderPages[flightKey]
		if uidChanged {
			// UIDVALIDITY 变更后旧分页游标全部失效，重置为新代际起点
			page = FolderPageState{}
		}
		page.TotalMessages = res.TotalMessages
		resOldestUID := res.OldestUID
		if resOldestUID == 0 {
			resOldestUID = minUIDInMessages(res.Messages, targetBox)
		}
		if isHistoryPaging {
			// 历史翻页遇 UIDVALIDITY 变更同样必须先整夹清理旧代际缓存，防止新旧 UID 撞号导致正文永久张冠李戴
			prevMsgs := e.messages[accountID]
			if uidChanged {
				cleared := removeFolderMessages(prevMsgs, targetBox)
				nextMsgs := mergeFolderMessages(cleared, res.Messages)
				e.messages[accountID] = nextMsgs
				deleteIDs = diffRemovedMessageIDs(prevMsgs, nextMsgs)
			} else {
				// 历史翻页：增量合并旧邮件并前移游标（优先维护稳定 UID 游标）
				e.messages[accountID] = mergeHistoryPage(prevMsgs, res.Messages)
			}
			if resOldestUID > 0 && (page.OldestUID == 0 || resOldestUID < page.OldestUID) {
				page.OldestUID = resOldestUID
			}
			if res.OldestSeq > 0 && (page.OldestSeq == 0 || res.OldestSeq < page.OldestSeq) {
				page.OldestSeq = res.OldestSeq
			}
			if !res.HasMore || (syncOpts.BeforeUID > 0 && (resOldestUID <= 1 || len(res.Messages) == 0)) || (syncOpts.BeforeUID == 0 && res.OldestSeq <= 1) {
				// 无论是按序列号还是按 BeforeUID 翻页，确认已经触底后一律将 OldestSeq 归 1，
				// 防止后续首屏常规同步在目录删信后因 res.OldestSeq < page.OldestSeq 把 HasMore 误翻回 true。
				page.OldestSeq = 1
				page.HasMore = false
			} else {
				page.HasMore = true
			}
		} else {
			// 常规最新同步：最新窗口内以远端为准（准确清除已删/移走邮件），同时保留此前已翻页加载的更老历史邮件
			// 若检测到 UIDVALIDITY 变更，先整夹清理旧代际缓存再写入全新同步结果，彻底杜绝新旧正文混用。
			prevMsgs := e.messages[accountID]
			var nextMsgs []Message
			if uidChanged {
				cleared := removeFolderMessages(prevMsgs, targetBox)
				nextMsgs = mergeFolderMessages(cleared, res.Messages)
			} else {
				nextMsgs = replaceLatestFolderWindow(prevMsgs, targetBox, res.Messages, res.HasMore)
				if len(res.UpdatedOlder) > 0 {
					nextMsgs = applyOlderMessageFlagUpdates(nextMsgs, res.UpdatedOlder)
				}
				nextMsgs = e.reconcilePendingMovesLocked(accountID, targetBox, res.Messages, nextMsgs)
				nextMsgs = e.preserveInFlightDeletedLocked(accountID, prevMsgs, nextMsgs)
			}
			e.messages[accountID] = nextMsgs
			deleteIDs = diffRemovedMessageIDs(prevMsgs, nextMsgs)
			e.lastFolderSync[flightKey] = res.SyncedAt
			// 当本地已完整同步当前目录（无更早历史页，或远端明确为空）时，以最新本地状态校准该目录未读数，
			// 避免服务器未返回全量 LIST-STATUS 或缓存滞后时残留过期的 Folder.Unread。
			if !res.HasMore || (res.TotalMessages == 0 && len(res.Messages) == 0) {
				exactUnread := countFolderUnreadInMessages(nextMsgs, targetBox)
				if cur := e.folders[accountID]; len(cur) > 0 {
					for i := range cur {
						if strings.EqualFold(cur[i].ID, targetBox) {
							if cur[i].Unread != exactUnread {
								cp := append([]Folder(nil), cur...)
								cp[i].Unread = exactUnread
								e.folders[accountID] = cp
								if updateFolders {
									foldersToSave = append([]Folder(nil), cp...)
								}
							}
							if updateSingleMeta {
								singleMetaUnread = exactUnread
							}
							break
						}
					}
				}
			}
			if res.TotalMessages == 0 || len(res.Messages) == 0 {
				page.OldestSeq = res.OldestSeq
				page.OldestUID = resOldestUID
				page.HasMore = false
			} else {
				if resOldestUID > 0 && (page.OldestUID == 0 || resOldestUID < page.OldestUID) {
					page.OldestUID = resOldestUID
				}
				if page.OldestSeq == 0 ||
					(res.OldestSeq > 0 && res.OldestSeq < page.OldestSeq) ||
					page.OldestSeq > res.TotalMessages {
					page.OldestSeq = res.OldestSeq
					page.HasMore = res.HasMore || res.OldestSeq > 1
				}
			}
		}
		e.folderPages[flightKey] = page
	}
	for i := range e.accounts {
		if e.accounts[i].ID == accountID {
			e.accounts[i].LastSyncAt = res.SyncedAt
			e.accounts[i].LastError = ""
		}
	}
	_ = e.saveAccountsLocked()
	e.bumpDataVersion()
	e.mu.Unlock()

	if e.db != nil && syncOpts.Query == "" && (updateFolders || len(deleteIDs) > 0) {
		if err := e.db.ApplySyncBatch(accountID, foldersToSave, updateFolders, nil, deleteIDs); err != nil {
			log.Printf("[mail] 提交 SQLite 同步批次失败 (account=%s): %v", accountID, err)
		}
	}
	if e.db != nil && updateSingleMeta {
		if err := e.db.UpdateFolderSyncState(accountID, targetBox, int(res.TotalMessages), singleMetaUnread, res.UIDValidity, res.SyncedAt); err != nil {
			log.Printf("[mail] 更新 SQLite 文件夹同步状态失败 (account=%s, folder=%s): %v", accountID, targetBox, err)
		}
	}
	log.Printf("[mail] 同步账号 %s (%s) 完成: %d 封邮件 (复用=%d 新拉=%d), %d 个文件夹, total=%d oldest=%d hasMore=%v",
		acct.Email, targetBox, len(res.Messages), res.ReusedCount, res.FetchedCount, len(res.Folders), res.TotalMessages, res.OldestSeq, res.HasMore)
	if trackNewMail {
		// 收件箱同步完成后，先执行已启用的自动移动规则（零规则 O(1) 跳过），再对留在收件箱的新邮件发提醒。
		notifyMsgs, _ := e.applyInboxAutoMoveRules(ctx, accountID, res.Messages)
		e.emitNewMailNotifications(acct, notifyMsgs, beforeRemoteIDs, latestInboxDate, hasInboxBaseline)
	}
	return res, nil
}

// LoadOlderMessages 分页加载指定账号文件夹更早的历史邮件；每批流式到达后立即触发 onBatch 通知上层渲染。
func (e *Engine) LoadOlderMessages(ctx context.Context, accountID, folderID string, limit int, onBatch func()) (loaded int, hasMore bool, err error) {
	targetBox := strings.TrimSpace(folderID)
	if targetBox == "" {
		targetBox = "INBOX"
	}
	flightKey := accountID + "\x00" + targetBox

	e.mu.Lock()
	page := e.folderPages[flightKey]
	if page.LoadingMore || !page.HasMore || (page.OldestUID <= 1 && page.OldestSeq <= 1) {
		e.mu.Unlock()
		return 0, page.HasMore, nil
	}
	beforeUID := page.OldestUID
	beforeSeq := page.OldestSeq
	page.LoadingMore = true
	e.folderPages[flightKey] = page
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		cur := e.folderPages[flightKey]
		cur.LoadingMore = false
		e.folderPages[flightKey] = cur
		e.mu.Unlock()
	}()

	if limit <= 0 {
		limit = e.DefaultSyncLimit()
	}
	syncOpt := SyncOptions{
		FolderID:   targetBox,
		MaxResults: limit,
		OnBatch: func(_ []Message) {
			if onBatch != nil {
				onBatch()
			}
		},
	}
	if beforeUID > 1 {
		syncOpt.BeforeUID = beforeUID
	} else {
		syncOpt.BeforeSeq = beforeSeq
	}
	var (
		res     *SyncResult
		syncErr error
	)
	// 若当前目录正被定时同步或 IDLE 推送占用，先等待其在途同步结束再执行历史翻页，
	// 避免 syncAccount 因 inFlight 去重直接返回 nil 造成按钮闪一下却没拉到数据。
	for attempt := 0; attempt < 3; attempt++ {
		if werr := e.waitInFlight(ctx, flightKey); werr != nil {
			latest := e.FolderPage(accountID, targetBox)
			return 0, latest.HasMore, werr
		}
		res, syncErr = e.SyncAccount(ctx, accountID, syncOpt)
		if syncErr != nil || res != nil {
			break
		}
	}
	latest := e.FolderPage(accountID, targetBox)
	if syncErr != nil {
		return 0, latest.HasMore, syncErr
	}
	if res == nil {
		return 0, latest.HasMore, nil
	}
	// 若重启后首次走 BeforeSeq 路径且整页均命中本地缓存，趁已建立的 OldestUID 立即用 BeforeUID 跳过已缓存段直达未缓存邮件
	if beforeUID <= 1 && res.FetchedCount == 0 && latest.HasMore && latest.OldestUID > 1 {
		syncOpt.BeforeSeq = 0
		syncOpt.BeforeUID = latest.OldestUID
		var (
			res2 *SyncResult
			err2 error
		)
		for attempt := 0; attempt < 3; attempt++ {
			if werr := e.waitInFlight(ctx, flightKey); werr != nil {
				latest = e.FolderPage(accountID, targetBox)
				return len(res.Messages), latest.HasMore, werr
			}
			res2, err2 = e.SyncAccount(ctx, accountID, syncOpt)
			if err2 != nil || res2 != nil {
				break
			}
		}
		latest = e.FolderPage(accountID, targetBox)
		if err2 != nil {
			return len(res.Messages), latest.HasMore, err2
		}
		if res2 != nil {
			return len(res2.Messages), latest.HasMore, nil
		}
	}
	return len(res.Messages), latest.HasMore, nil
}

// FolderSyncTarget 描述一个待全量同步的远端文件夹目标。
type FolderSyncTarget struct {
	AccountID string
	FolderID  string
}

// FolderAllSyncProgress 记录文件夹全量同步的实时进度与统计。
type FolderAllSyncProgress struct {
	Synced  int // 已扫描并同步的邮件数（含缓存复用与新拉取）
	Total   int // 远端文件夹已知总邮件数（首屏未返回前为 0）
	Fetched int // 本次从远端新下载正文的邮件数
	Reused  int // 本次命中本地缓存直接复用的邮件数
}

const fullFolderSyncPageSize = 60

// SyncFolderAll 将指定账号目标文件夹的全部远端邮件按页流式增量同步到本地缓存：
// - 每页自动复用本地 CachedUIDs 仅下载缺失正文并同步最新已读/红旗状态，每小批汇报进度，每页写 SQLite 并触发 onBatch；
// - 支持通过 ctx 随时安全取消，已落库的历史邮件完整保留；
// - 若全程无错误扫完整个目录（到达序号 1），自动清理该目录在远端已彻底删除的历史残留邮件。
func (e *Engine) SyncFolderAll(
	ctx context.Context,
	accountID, folderID string,
	onProgress func(FolderAllSyncProgress),
	onBatch func(),
) (FolderAllSyncProgress, error) {
	targetBox := strings.TrimSpace(folderID)
	if targetBox == "" {
		targetBox = "INBOX"
	}
	flightKey := accountID + "\x00" + targetBox

	var (
		prog       FolderAllSyncProgress
		beforeSeq  uint32
		seenIDs    = make(map[string]bool)
		remoteKeys = make(map[string]struct{})
		completed  bool
	)
	emitProgress := func() {
		if onProgress != nil {
			onProgress(prog)
		}
	}

	for pageNum := 0; ; pageNum++ {
		if err := ctx.Err(); err != nil {
			return prog, err
		}

		// 若该目录正被后台预同步或常规刷新占用，零轮询等待其完成，绝不误判为已同步结束
		var (
			res *SyncResult
			err error
		)
		for attempt := 0; attempt < 4; attempt++ {
			if werr := e.waitInFlight(ctx, flightKey); werr != nil {
				return prog, werr
			}
			pageBefore := beforeSeq
			pageBaseSynced := prog.Synced
			pageBatchCount := 0
			res, err = e.syncAccount(ctx, accountID, SyncOptions{
				FolderID:   targetBox,
				MaxResults: fullFolderSyncPageSize,
				BeforeSeq:  pageBefore,
				Priority:   true,
				OnBatch: func(batch []Message) {
					if len(batch) > 0 {
						pageBatchCount += len(batch)
						nextSynced := pageBaseSynced + pageBatchCount
						if prog.Total > 0 && nextSynced > prog.Total {
							nextSynced = prog.Total
						}
						if nextSynced > prog.Synced {
							prog.Synced = nextSynced
							emitProgress()
						}
					}
				},
			}, seenIDs)
			if err != nil {
				if pageBatchCount > 0 && onBatch != nil {
					onBatch()
				}
				return prog, err
			}
			if res != nil {
				break
			}
		}
		if res == nil {
			return prog, nil
		}

		for _, m := range res.Messages {
			seenIDs[m.ID] = true
			if key := TrashOriginKey(m); key != "" {
				remoteKeys[key] = struct{}{}
			}
		}
		// 每页一次更新列表，最后一页在全量对账完成后更新。
		if onBatch != nil && res.HasMore && res.OldestSeq > 1 {
			onBatch()
		}
		prog.Fetched += res.FetchedCount
		prog.Reused += res.ReusedCount

		if int(res.TotalMessages) > prog.Total {
			prog.Total = int(res.TotalMessages)
		}
		if res.TotalMessages == 0 {
			prog.Total = 0
			prog.Synced = len(seenIDs)
			emitProgress()
			completed = true
			break
		}

		if res.OldestSeq > 0 && res.TotalMessages >= res.OldestSeq {
			covered := int(res.TotalMessages-res.OldestSeq) + 1
			if covered > prog.Synced {
				prog.Synced = covered
			}
		} else if len(seenIDs) > prog.Synced {
			prog.Synced = len(seenIDs)
		}
		if prog.Total > 0 && prog.Synced > prog.Total {
			prog.Synced = prog.Total
		}
		emitProgress()

		if !res.HasMore || res.OldestSeq <= 1 {
			if prog.Total > 0 {
				prog.Synced = prog.Total
				emitProgress()
			}
			completed = true
			break
		}
		// 防死循环保护：若异常 Provider 返回的 OldestSeq 未严格前移，终止翻页避免无限请求
		if beforeSeq > 0 && res.OldestSeq >= beforeSeq {
			break
		}
		beforeSeq = res.OldestSeq
	}

	if completed && ctx.Err() == nil {
		e.reconcileFullFolderMessages(accountID, targetBox, seenIDs, remoteKeys)
		if onBatch != nil {
			onBatch()
		}
	}
	return prog, nil
}

// SyncTargetsAll 并发全量同步一组目标文件夹（单目标直接执行，多目标如「所有收件箱」并发汇总进度）。
func (e *Engine) SyncTargetsAll(
	ctx context.Context,
	targets []FolderSyncTarget,
	onProgress func(FolderAllSyncProgress),
	onBatch func(),
) (FolderAllSyncProgress, int, error) {
	if len(targets) == 0 {
		return FolderAllSyncProgress{}, 0, nil
	}
	if len(targets) == 1 {
		prog, err := e.SyncFolderAll(ctx, targets[0].AccountID, targets[0].FolderID, onProgress, onBatch)
		if err != nil {
			return prog, 0, err
		}
		return prog, 1, nil
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		perTarget = make([]FolderAllSyncProgress, len(targets))
		doneCount int
		firstErr  error
	)
	aggregateLocked := func() FolderAllSyncProgress {
		var sum FolderAllSyncProgress
		for _, p := range perTarget {
			sum.Synced += p.Synced
			sum.Total += p.Total
			sum.Fetched += p.Fetched
			sum.Reused += p.Reused
		}
		return sum
	}

	for idx, tgt := range targets {
		i, t := idx, tgt
		wg.Add(1)
		go func() {
			defer wg.Done()
			prog, err := e.SyncFolderAll(ctx, t.AccountID, t.FolderID, func(p FolderAllSyncProgress) {
				mu.Lock()
				perTarget[i] = p
				agg := aggregateLocked()
				mu.Unlock()
				if onProgress != nil {
					onProgress(agg)
				}
			}, onBatch)
			mu.Lock()
			perTarget[i] = prog
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				doneCount++
			}
			agg := aggregateLocked()
			mu.Unlock()
			if onProgress != nil {
				onProgress(agg)
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	finalProg := aggregateLocked()
	mu.Unlock()
	return finalProg, doneCount, firstErr
}

// reconcileFullFolderMessages 在单目录完整扫到序号 1 后，清理该目录本地残留的远端已删除旧邮件，
// 同时保留刚迁入尚在异步索引保护期内的邮件以及仍归属其他标签/文件夹的多标签邮件。
func (e *Engine) reconcileFullFolderMessages(accountID, folderID string, seenIDs map[string]bool, remoteKeys map[string]struct{}) {
	var (
		deleteIDs []string
		toUpdate  []Message
	)
	e.mu.Lock()
	existing := e.messages[accountID]
	if len(existing) == 0 {
		e.mu.Unlock()
		return
	}
	kept := make([]Message, 0, len(existing))
	for _, m := range existing {
		if m.IsLocalDraft() || !slices.Contains(m.FolderIDs, folderID) || seenIDs[m.ID] {
			kept = append(kept, m)
			continue
		}
		// 若该邮件同时属于其他文件夹（如 Gmail 多标签），仅剥离当前文件夹标签，保留其余归属
		remain := make([]string, 0, len(m.FolderIDs)-1)
		for _, fid := range m.FolderIDs {
			if fid != folderID {
				remain = append(remain, fid)
			}
		}
		if len(remain) > 0 {
			m.FolderIDs = remain
			kept = append(kept, m)
			toUpdate = append(toUpdate, m)
		} else {
			deleteIDs = append(deleteIDs, m.ID)
		}
	}
	kept = e.reconcileMoveKeysLocked(accountID, folderID, remoteKeys, kept)
	// 若 pendingMoves 保护留住了某封邮件，避免误从 SQLite 删除
	if len(deleteIDs) > 0 {
		keptSet := make(map[string]bool, len(kept))
		for _, m := range kept {
			keptSet[m.ID] = true
		}
		filteredDel := deleteIDs[:0]
		for _, id := range deleteIDs {
			if !keptSet[id] {
				filteredDel = append(filteredDel, id)
			}
		}
		deleteIDs = filteredDel
	}
	e.messages[accountID] = kept
	flightKey := accountID + "\x00" + folderID
	page := e.folderPages[flightKey]
	page.OldestSeq = 1
	page.HasMore = false
	e.folderPages[flightKey] = page
	e.mu.Unlock()

	if e.db != nil {
		if len(toUpdate) > 0 {
			if err := e.db.UpsertMessages(toUpdate); err != nil {
				log.Printf("[mail] 更新全量同步剥离标签邮件失败 (account=%s): %v", accountID, err)
			}
		}
		if len(deleteIDs) > 0 {
			if err := e.db.ApplySyncBatch(accountID, nil, false, nil, deleteIDs); err != nil {
				log.Printf("[mail] 清理全量同步已删除历史邮件失败 (account=%s): %v", accountID, err)
			}
		}
	}
}

// PresyncCommonFolders 复用账号主 IMAP 长连接，在后台静默顺序同步全部未在冷却期内的文件夹
// （优先已发送/草稿箱/红旗/已删除/归档，随后全部自定义子文件夹，最后垃圾邮件），
// 配合 UID 轻量增量同步与持久化冷却，确保所有目录自动入库、点击 0ms 瞬出。
func (e *Engine) PresyncCommonFolders(ctx context.Context, accountID string, onFolderDone func()) {
	e.PresyncAccountFolders(ctx, accountID, nil, onFolderDone)
}

// PresyncAccountFolders 是 PresyncCommonFolders 的增强版，支持通过 onFolderState 感知每个目录的静默同步起止。
func (e *Engine) PresyncAccountFolders(ctx context.Context, accountID string, onFolderState func(folderID string, syncing bool), onFolderDone func()) {
	folders := e.FoldersFor(accountID)
	if len(folders) == 0 {
		return
	}

	var coreTargets, customTargets, lowTargets []Folder
	for _, f := range folders {
		if f.ID == "" || f.Role == RoleInbox || strings.EqualFold(f.ID, "INBOX") {
			continue
		}
		switch f.Role {
		case RoleSent, RoleDrafts, RoleStarred, RoleTrash, RoleArchive:
			coreTargets = append(coreTargets, f)
		case RoleSpam:
			lowTargets = append(lowTargets, f)
		default:
			customTargets = append(customTargets, f)
		}
	}
	targets := make([]Folder, 0, len(coreTargets)+len(customTargets)+len(lowTargets))
	targets = append(targets, coreTargets...)
	targets = append(targets, customTargets...)
	targets = append(targets, lowTargets...)

	for _, f := range targets {
		if ctx.Err() != nil {
			return
		}
		if e.RecentlySyncedFolder(accountID, f.ID, 5*time.Minute) {
			continue
		}
		if onFolderState != nil {
			onFolderState(f.ID, true)
		}
		fCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		var batchFn func([]Message)
		if onFolderDone != nil {
			batchFn = func(_ []Message) { onFolderDone() }
		}
		_, err := e.SyncAccount(fCtx, accountID, SyncOptions{
			FolderID:   f.ID,
			MaxResults: 30,
			OnBatch:    batchFn,
		})
		cancel()
		if onFolderState != nil {
			onFolderState(f.ID, false)
		}
		if err == nil && onFolderDone != nil {
			onFolderDone()
		}
		// 目录间轻微让步 40ms，保持极低 CPU 占用并把连接池让给随时到来的交互写操作
		select {
		case <-ctx.Done():
			return
		case <-time.After(40 * time.Millisecond):
		}
	}
}

// SyncAll 同步全部已连接账号的收件箱。
func (e *Engine) SyncAll(ctx context.Context) (syncedCount int, firstErr error) {
	return e.SyncAllStream(ctx, nil)
}

// SyncAllStream 并发流式同步全部已连接账号收件箱，每个账号独立限时且每拉回一批立即回调 onBatch 渐进刷新列表，
// 单个海外或慢速邮箱超时绝不阻塞其他邮箱结果上屏。
func (e *Engine) SyncAllStream(ctx context.Context, onBatch func()) (syncedCount int, firstErr error) {
	accounts := e.Accounts()
	if len(accounts) == 0 {
		return 0, nil
	}
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	for _, a := range accounts {
		acctID := a.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			acctCtx, cancel := context.WithTimeout(ctx, 22*time.Second)
			defer cancel()
			var batchFn func([]Message)
			if onBatch != nil {
				batchFn = func(_ []Message) { onBatch() }
			}
			_, err := e.SyncAccount(acctCtx, acctID, SyncOptions{
				FolderID:   "INBOX",
				MaxResults: e.DefaultSyncLimit(),
				OnBatch:    batchFn,
			})
			mu.Lock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				syncedCount++
			}
			mu.Unlock()

			// 若该账号本地存在含未读邮件的非收件箱活跃目录（如自动归类或服务端过滤的自定义文件夹），
			// 顺带执行轻量增量同步，确保另一台设备标为已读后这些目录也能及时同步。
			if err == nil && ctx.Err() == nil {
				for _, fid := range e.activeUnreadNonInboxFolders(acctID, 8) {
					if ctx.Err() != nil {
						break
					}
					subCtx, subCancel := context.WithTimeout(ctx, 15*time.Second)
					_, subErr := e.SyncAccount(subCtx, acctID, SyncOptions{
						FolderID:   fid,
						MaxResults: e.DefaultSyncLimit(),
						OnBatch:    batchFn,
					})
					subCancel()
					if subErr != nil && !errors.Is(subErr, context.Canceled) {
						log.Printf("[mail] 顺带同步未读子目录失败 (account=%s folder=%q): %v", acctID, fid, subErr)
					}
				}
			}
		}()
	}
	wg.Wait()
	return syncedCount, firstErr
}

// NeedsRoleSync 判断指定账号集合下目标角色（如已发送/草稿箱/归档/已删除）是否有尚未在冷却期内同步过的目录。
func (e *Engine) NeedsRoleSync(accountIDs []string, role FolderRole, within time.Duration) bool {
	if role == "" {
		return false
	}
	allAccts := e.Accounts()
	if len(allAccts) == 0 {
		return false
	}
	filterSet := map[string]bool{}
	for _, id := range accountIDs {
		if id = strings.TrimSpace(id); id != "" {
			filterSet[id] = true
		}
	}
	for _, a := range allAccts {
		if len(filterSet) > 0 && !filterSet[a.ID] {
			continue
		}
		folderID := ""
		for _, f := range e.FoldersFor(a.ID) {
			if f.Role == role {
				folderID = f.ID
				break
			}
		}
		if folderID == "" && role == RoleInbox {
			folderID = "INBOX"
		}
		if folderID != "" && !e.RecentlySyncedFolder(a.ID, folderID, within) {
			return true
		}
	}
	return false
}

// SyncRoleStream 并发流式同步指定账号集合中对应角色（如已发送/草稿箱/红旗/归档/已删除）的远端目录：
// 每个账号独立限时，谁先拉回一批谁立刻通过 onBatch 增量上屏，彻底避免单个超时账号堵住全部列表。
func (e *Engine) SyncRoleStream(ctx context.Context, accountIDs []string, role FolderRole, limit int, onBatch func()) (syncedCount int, firstErr error) {
	if role == "" {
		return 0, nil
	}
	if limit <= 0 {
		limit = e.DefaultSyncLimit()
	}
	allAccts := e.Accounts()
	if len(allAccts) == 0 {
		return 0, nil
	}
	filterSet := map[string]bool{}
	for _, id := range accountIDs {
		if id = strings.TrimSpace(id); id != "" {
			filterSet[id] = true
		}
	}

	type syncTarget struct {
		acctID   string
		folderID string
	}
	var targets []syncTarget
	for _, a := range allAccts {
		if len(filterSet) > 0 && !filterSet[a.ID] {
			continue
		}
		folders := e.FoldersFor(a.ID)
		folderID := ""
		for _, f := range folders {
			if f.Role == role {
				folderID = f.ID
				break
			}
		}
		if folderID == "" && role == RoleInbox {
			folderID = "INBOX"
		}
		if folderID == "" || e.RecentlySyncedFolder(a.ID, folderID, 3*time.Minute) {
			continue
		}
		targets = append(targets, syncTarget{acctID: a.ID, folderID: folderID})
	}
	if len(targets) == 0 {
		return 0, nil
	}

	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	for _, tgt := range targets {
		tgt := tgt
		wg.Add(1)
		go func() {
			defer wg.Done()
			acctCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			var batchFn func([]Message)
			if onBatch != nil {
				batchFn = func(_ []Message) { onBatch() }
			}
			_, err := e.SyncAccount(acctCtx, tgt.acctID, SyncOptions{
				FolderID:   tgt.folderID,
				MaxResults: limit,
				OnBatch:    batchFn,
			})
			mu.Lock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				syncedCount++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return syncedCount, firstErr
}

func (e *Engine) recordAccountError(accountID, msg string) {
	e.mu.Lock()
	for i := range e.accounts {
		if e.accounts[i].ID == accountID {
			e.accounts[i].LastError = msg
		}
	}
	e.mu.Unlock()
}

func preserveFullBody(prev, next Message) Message {
	if !prev.SnoozedUntil.IsZero() && next.SnoozedUntil.IsZero() {
		next.SnoozedUntil = prev.SnoozedUntil
	}
	if prev.Unsubscribed {
		next.Unsubscribed = true
	}
	if next.ListUnsubscribe == "" && prev.ListUnsubscribe != "" {
		next.ListUnsubscribe = prev.ListUnsubscribe
	}
	if next.ListUnsubscribePost == "" && prev.ListUnsubscribePost != "" {
		next.ListUnsubscribePost = prev.ListUnsubscribePost
	}
	if next.InReplyTo == "" && prev.InReplyTo != "" {
		next.InReplyTo = prev.InReplyTo
	}
	if len(next.References) == 0 && len(prev.References) > 0 {
		next.References = prev.References
	}
	if prev.BodyFullLoaded && !prev.HasEmbeddedImageAttachment() && next.BodyTruncated {
		next.BodyText = prev.BodyText
		next.BodyTextRef = prev.BodyTextRef
		next.BodyTextBytes = prev.BodyTextBytes
		next.BodyHTML = prev.BodyHTML
		next.BodyHTMLRef = prev.BodyHTMLRef
		next.BodyHTMLBytes = prev.BodyHTMLBytes
		next.Attachments = prev.Attachments
		next.HasAttach = prev.HasAttach
		next.BodyTruncated = false
		next.BodyFullLoaded = true
	}
	return next
}

// replaceFolderMessages 仅替换指定文件夹的旧缓存并保留其余文件夹的全部已缓存邮件。
func replaceFolderMessages(existing []Message, folderID string, incoming []Message) []Message {
	richByID := make(map[string]Message)
	out := make([]Message, 0, len(existing)+len(incoming))
	for _, m := range existing {
		if m.BodyFullLoaded || !m.SnoozedUntil.IsZero() || m.InReplyTo != "" || len(m.References) > 0 || m.ListUnsubscribe != "" || m.Unsubscribed {
			richByID[m.ID] = m
		}
		if !m.IsLocalDraft() && slices.Contains(m.FolderIDs, folderID) {
			continue
		}
		out = append(out, m)
	}
	for _, m := range incoming {
		if prev, ok := richByID[m.ID]; ok {
			m = preserveFullBody(prev, m)
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.After(out[j].Date)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// 已排序的历史页通常只需追加。遇到重叠 UID、时间乱序或同秒排序冲突时回退到通用合并。
func mergeHistoryPage(existing, incoming []Message) []Message {
	if len(incoming) == 0 {
		return existing
	}
	newer := func(a, b *Message) bool { return a.Date.After(b.Date) || (a.Date.Equal(b.Date) && a.ID > b.ID) }
	ids := make(map[string]bool, len(incoming))
	for i := range incoming {
		msg := &incoming[i]
		if ids[msg.ID] || (i > 0 && !newer(&incoming[i-1], msg)) {
			return mergeFolderMessages(existing, incoming)
		}
		ids[msg.ID] = true
	}
	for i := range existing {
		if ids[existing[i].ID] || !newer(&existing[i], &incoming[0]) || (i > 0 && !newer(&existing[i-1], &existing[i])) {
			return mergeFolderMessages(existing, incoming)
		}
	}
	return append(existing, incoming...)
}

// mergeFolderMessages 按邮件 ID 去重增量合并（更新同 ID 邮件最新状态，保留其余所有已有邮件），按时间倒序稳定排列。
func mergeFolderMessages(existing, incoming []Message) []Message {
	byID := make(map[string]int, len(existing)+len(incoming))
	out := make([]Message, 0, len(existing)+len(incoming))
	for _, m := range existing {
		if idx, ok := byID[m.ID]; ok {
			out[idx] = preserveFullBody(out[idx], m)
			continue
		}
		byID[m.ID] = len(out)
		out = append(out, m)
	}
	for _, m := range incoming {
		if idx, ok := byID[m.ID]; ok {
			out[idx] = preserveFullBody(out[idx], m)
			continue
		}
		byID[m.ID] = len(out)
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.After(out[j].Date)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// replaceLatestFolderWindow 更新指定文件夹的最新窗口缓存：
// - 若云端已拉满全部邮件（!hasMore）或本次结果为空，直接整目录替换，彻底清除云端已删邮件；
// - 若云端还有更早邮件（hasMore），最新窗口内以本次远端为准，同时保留比窗口更早的已翻页历史邮件。
func replaceLatestFolderWindow(existing []Message, folderID string, incoming []Message, hasMore bool) []Message {
	if !hasMore || len(incoming) == 0 {
		return replaceFolderMessages(existing, folderID, incoming)
	}

	var (
		minUID     uint32
		hasAllUIDs = true
		oldestDate time.Time
	)
	for i, m := range incoming {
		if i == 0 || m.Date.Before(oldestDate) {
			oldestDate = m.Date
		}
		_, uid, err := splitRemoteID(m.RemoteID)
		if err != nil || uid == 0 {
			hasAllUIDs = false
		} else if minUID == 0 || uint32(uid) < minUID {
			minUID = uint32(uid)
		}
	}

	fullByID := make(map[string]Message)
	kept := make([]Message, 0, len(existing))
	for _, m := range existing {
		if m.BodyFullLoaded || !m.SnoozedUntil.IsZero() || m.InReplyTo != "" || len(m.References) > 0 || m.ListUnsubscribe != "" || m.Unsubscribed {
			fullByID[m.ID] = m
		}
		if m.IsLocalDraft() || !slices.Contains(m.FolderIDs, folderID) {
			kept = append(kept, m)
			continue
		}
		// 同一文件夹内：仅保留比本次最新窗口更早的历史邮件；必须校验 RemoteID 所属目录与当前 folderID 一致，
		// 防止从其他目录移入、原 UID 较小的邮件跨 UID 空间误判为历史邮件而永久残留成重复幽灵条目
		if hasAllUIDs && minUID > 0 {
			if box, uid, err := splitRemoteID(m.RemoteID); err == nil && strings.EqualFold(box, folderID) && uid > 0 && uint32(uid) < minUID {
				kept = append(kept, m)
			}
			continue
		}
		if !oldestDate.IsZero() && m.Date.Before(oldestDate) {
			kept = append(kept, m)
		}
	}
	resolvedIncoming := make([]Message, len(incoming))
	for i, m := range incoming {
		if prev, ok := fullByID[m.ID]; ok {
			m = preserveFullBody(prev, m)
		}
		resolvedIncoming[i] = m
	}
	return mergeFolderMessages(kept, resolvedIncoming)
}

// applyOlderMessageFlagUpdates 将窗口外历史邮件的最新已读/红旗标志原地合入现有缓存，不改变列表成员集合与分页游标。
func applyOlderMessageFlagUpdates(existing []Message, updates []Message) []Message {
	if len(existing) == 0 || len(updates) == 0 {
		return existing
	}
	byID := make(map[string]Message, len(updates))
	for _, m := range updates {
		byID[m.ID] = m
	}
	out := append([]Message(nil), existing...)
	for i := range out {
		if upd, ok := byID[out[i].ID]; ok {
			out[i].Unread = upd.Unread
			out[i].Starred = upd.Starred
		}
	}
	return out
}

// activeUnreadNonInboxFolders 返回指定账号本地缓存中仍包含未读邮件的非收件箱活跃目录列表
// （排除废纸篓、垃圾箱、已发送与草稿箱），供定时同步顺带核对这些目录的跨设备已读状态。
func (e *Engine) activeUnreadNonInboxFolders(accountID string, maxFolders int) []string {
	if accountID == "" || maxFolders <= 0 {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()

	roleByID := make(map[string]FolderRole, len(e.folders[accountID]))
	for _, f := range e.folders[accountID] {
		roleByID[f.ID] = f.Role
	}
	unreadByFolder := make(map[string]int)
	for _, m := range e.messages[accountID] {
		if !m.Unread || m.Deleted {
			continue
		}
		for _, fid := range m.FolderIDs {
			fid = strings.TrimSpace(fid)
			if fid == "" || strings.EqualFold(fid, "INBOX") {
				continue
			}
			role := roleByID[fid]
			if role == "" {
				role = m.FolderRole
			}
			switch role {
			case RoleInbox, RoleTrash, RoleSpam, RoleSent, RoleDrafts:
				continue
			}
			unreadByFolder[fid]++
		}
	}
	if len(unreadByFolder) == 0 {
		return nil
	}
	out := make([]string, 0, len(unreadByFolder))
	for fid := range unreadByFolder {
		out = append(out, fid)
	}
	sort.Slice(out, func(i, j int) bool {
		if unreadByFolder[out[i]] != unreadByFolder[out[j]] {
			return unreadByFolder[out[i]] > unreadByFolder[out[j]]
		}
		return out[i] < out[j]
	})
	if len(out) > maxFolders {
		out = out[:maxFolders]
	}
	return out
}

func mergeMessages(existing, incoming []Message) []Message {
	return mergeFolderMessages(existing, incoming)
}

func pendingReadKey(accountID, remoteID string) string {
	return accountID + "\x00" + remoteID
}

func mergeFolderUnreadDelta(dst, src map[string]int) {
	for folderID, delta := range src {
		if delta == 0 {
			continue
		}
		dst[folderID] += delta
	}
}

func applyFolderUnreadDelta(folders []Folder, deltas map[string]int) {
	if len(deltas) == 0 {
		return
	}
	for i := range folders {
		if d := deltas[folders[i].ID]; d != 0 {
			folders[i].Unread += d
			if folders[i].Unread < 0 {
				folders[i].Unread = 0
			}
		}
	}
}

func messageCountsForFolderUnread(m Message) bool {
	return m.Unread && !m.Deleted && !m.Archived
}

func messageFolderIDsForCount(m Message) []string {
	if len(m.FolderIDs) > 0 {
		out := make([]string, 0, len(m.FolderIDs))
		seen := make(map[string]struct{}, len(m.FolderIDs))
		for _, fid := range m.FolderIDs {
			fid = strings.TrimSpace(fid)
			if fid == "" {
				continue
			}
			low := strings.ToLower(fid)
			if _, ok := seen[low]; ok {
				continue
			}
			seen[low] = struct{}{}
			out = append(out, fid)
		}
		if len(out) > 0 {
			return out
		}
	}
	if box, _, err := splitRemoteID(m.RemoteID); err == nil && strings.TrimSpace(box) != "" {
		return []string{strings.TrimSpace(box)}
	}
	return nil
}

func recordFolderDeltaTransition(unreadDeltas, totalDeltas map[string]int, before, after *Message) {
	if before != nil {
		beforeUnread := messageCountsForFolderUnread(*before)
		for _, fid := range messageFolderIDsForCount(*before) {
			totalDeltas[fid]--
			if beforeUnread {
				unreadDeltas[fid]--
			}
		}
	}
	if after != nil {
		afterUnread := messageCountsForFolderUnread(*after)
		for _, fid := range messageFolderIDsForCount(*after) {
			totalDeltas[fid]++
			if afterUnread {
				unreadDeltas[fid]++
			}
		}
	}
}

func countFolderUnreadInMessages(msgs []Message, folderID string) int {
	target := strings.TrimSpace(folderID)
	if target == "" {
		return 0
	}
	unread := 0
	for i := range msgs {
		m := &msgs[i]
		if !messageCountsForFolderUnread(*m) {
			continue
		}
		for _, fid := range m.FolderIDs {
			if strings.EqualFold(strings.TrimSpace(fid), target) {
				unread++
				break
			}
		}
	}
	return unread
}

// applyFolderCountDeltasLocked 在持有 e.mu 时按净差值更新指定账号受影响文件夹的 Unread / Total，
// 返回发生变更的文件夹切片供锁外落盘 SQLite。
func (e *Engine) applyFolderCountDeltasLocked(accountID string, unreadDeltas, totalDeltas map[string]int) []Folder {
	if len(unreadDeltas) == 0 && len(totalDeltas) == 0 {
		return nil
	}
	folders := e.folders[accountID]
	if len(folders) == 0 {
		return nil
	}
	resolveDelta := func(m map[string]int, folderID string) int {
		if d, ok := m[folderID]; ok {
			return d
		}
		total := 0
		for k, v := range m {
			if v != 0 && strings.EqualFold(k, folderID) {
				total += v
			}
		}
		return total
	}
	var (
		nextFolders []Folder
		updated     []Folder
	)
	for i := range folders {
		ud := resolveDelta(unreadDeltas, folders[i].ID)
		td := resolveDelta(totalDeltas, folders[i].ID)
		if ud == 0 && td == 0 {
			continue
		}
		nextUnread := folders[i].Unread + ud
		if nextUnread < 0 {
			nextUnread = 0
		}
		nextTotal := folders[i].Total + td
		if nextTotal < 0 {
			nextTotal = 0
		}
		if nextUnread == folders[i].Unread && nextTotal == folders[i].Total {
			continue
		}
		if nextFolders == nil {
			nextFolders = append([]Folder(nil), folders...)
		}
		nextFolders[i].Unread = nextUnread
		nextFolders[i].Total = nextTotal
		updated = append(updated, nextFolders[i])
	}
	if nextFolders != nil {
		e.folders[accountID] = nextFolders
	}
	return updated
}

func (e *Engine) persistFolderCounts(accountID string, updatedFolders []Folder) {
	if e.db == nil || len(updatedFolders) == 0 {
		return
	}
	if err := e.db.UpdateFoldersCounts(accountID, updatedFolders); err != nil {
		log.Printf("[mail] 更新 SQLite 文件夹未读计数失败 (account=%s): %v", accountID, err)
	}
}

// mergeFolderSyncMetadata 将已有文件夹缓存中的 UIDValidity / LastSyncedAt / Total 合并进新拉取的目录列表，
// 并对本次刚完成常规同步的 targetBox 写入最新同步时间戳、远端总数与 UIDVALIDITY。
func mergeFolderSyncMetadata(prev, incoming []Folder, targetBox string, res *SyncResult, recordTargetSync bool) []Folder {
	prevByID := make(map[string]Folder, len(prev))
	for _, f := range prev {
		prevByID[f.ID] = f
	}
	out := make([]Folder, len(incoming))
	for i, f := range incoming {
		if old, ok := prevByID[f.ID]; ok {
			if f.UIDValidity == 0 && old.UIDValidity > 0 {
				f.UIDValidity = old.UIDValidity
			}
			if f.LastSyncedAt.IsZero() && !old.LastSyncedAt.IsZero() {
				f.LastSyncedAt = old.LastSyncedAt
				if f.Total == 0 && old.Total > 0 {
					f.Total = old.Total
				}
			}
		}
		if f.ID == targetBox && res != nil {
			if res.UIDValidity > 0 {
				f.UIDValidity = res.UIDValidity
			}
			if recordTargetSync {
				f.Total = int(res.TotalMessages)
				if !res.SyncedAt.IsZero() {
					f.LastSyncedAt = res.SyncedAt
				}
			}
		}
		out[i] = f
	}
	return out
}

// diffChangedMessageIndices 对比本次同步结果与内存已有缓存，仅挑出新增或状态/内容发生变化的邮件索引，
// 并将已经通过流式 OnBatch 落盘为 BodyHTMLRef 的同内容邮件原地切换为外置引用，避免重复写 SQLite 与正文常驻内存。
func diffChangedMessageIndices(existing []Message, incoming []Message) []int {
	if len(incoming) == 0 {
		return nil
	}
	byID := make(map[string]*Message, len(incoming))
	for i := range incoming {
		byID[incoming[i].ID] = nil
	}
	for i := range existing {
		if _, ok := byID[existing[i].ID]; ok {
			byID[existing[i].ID] = &existing[i]
		}
	}
	var changed []int
	for i := range incoming {
		inc := &incoming[i]
		prev := byID[inc.ID]
		if prev == nil {
			changed = append(changed, i)
			continue
		}
		// 若 OnBatch 刚落盘已将同一份 HTML / 纯文本转为外置 Ref，原地剥离避免重复写入与内存滞留
		if inc.BodyHTML != "" && prev.BodyHTMLRef != "" &&
			len(inc.BodyHTML) == prev.BodyHTMLBytes &&
			inc.BodyFullLoaded == prev.BodyFullLoaded &&
			inc.BodyTruncated == prev.BodyTruncated {
			inc.BodyHTML = ""
			inc.BodyHTMLRef = prev.BodyHTMLRef
			inc.BodyHTMLBytes = prev.BodyHTMLBytes
		}
		if inc.BodyText != "" && prev.BodyTextRef != "" &&
			len(inc.BodyText) == prev.BodyTextBytes &&
			inc.BodyFullLoaded == prev.BodyFullLoaded &&
			inc.BodyTruncated == prev.BodyTruncated {
			inc.BodyText = ""
			inc.BodyTextRef = prev.BodyTextRef
			inc.BodyTextBytes = prev.BodyTextBytes
		}
		if inc.BodyHTML != "" ||
			inc.BodyText != "" ||
			inc.Unread != prev.Unread ||
			inc.Starred != prev.Starred ||
			inc.Archived != prev.Archived ||
			inc.Deleted != prev.Deleted ||
			inc.FolderRole != prev.FolderRole ||
			inc.BodyTruncated != prev.BodyTruncated ||
			inc.BodyFullLoaded != prev.BodyFullLoaded ||
			inc.BodyHTMLRef != prev.BodyHTMLRef ||
			inc.BodyHTMLBytes != prev.BodyHTMLBytes ||
			inc.BodyTextRef != prev.BodyTextRef ||
			inc.BodyTextBytes != prev.BodyTextBytes ||
			inc.Subject != prev.Subject ||
			inc.FromName != prev.FromName ||
			inc.FromEmail != prev.FromEmail ||
			inc.Snippet != prev.Snippet ||
			inc.InReplyTo != prev.InReplyTo ||
			!slices.Equal(inc.References, prev.References) ||
			!inc.SnoozedUntil.Equal(prev.SnoozedUntil) ||
			inc.ListUnsubscribe != prev.ListUnsubscribe ||
			inc.ListUnsubscribePost != prev.ListUnsubscribePost ||
			inc.Unsubscribed != prev.Unsubscribed ||
			inc.HasAttach != prev.HasAttach ||
			!inc.Date.Equal(prev.Date) ||
			!slices.Equal(inc.FolderIDs, prev.FolderIDs) {
			changed = append(changed, i)
		}
	}
	return changed
}

// applyPendingReadOverridesLocked 在后台同步快照落库前，保护尚未完成、待重试或晚于本次同步开始才落盘的已读状态，
// 防止正在进行的后台同步用拉取开始前的旧 Flags 回滚蓝点，并返回各目录未读计数修正差值。
func (e *Engine) applyPendingReadOverridesLocked(accountID string, syncStartedAt time.Time, msgs []Message, prune bool) map[string]int {
	if len(e.pendingRead) == 0 {
		return nil
	}
	var deltas map[string]int
	now := time.Now()
	for i := range msgs {
		key := pendingReadKey(accountID, msgs[i].RemoteID)
		op, ok := e.pendingRead[key]
		if !ok {
			continue
		}
		if now.Sub(op.updatedAt) > pendingReadRetryTTL {
			if prune {
				delete(e.pendingRead, key)
			}
			continue
		}
		// 仅当操作在途、失败待重试，或本次同步是在远端确认完成之前发起的，才强制保留本地状态
		shouldProtect := op.inFlight || op.failed || op.syncedAt.IsZero() || !syncStartedAt.After(op.syncedAt)
		if shouldProtect {
			wantUnread := !op.read
			if msgs[i].Unread != wantUnread {
				delta := -1
				if wantUnread {
					delta = 1
				}
				msgs[i].Unread = wantUnread
				if deltas == nil {
					deltas = make(map[string]int)
				}
				for _, fid := range msgs[i].FolderIDs {
					deltas[fid] += delta
				}
			}
		} else if prune {
			delete(e.pendingRead, key)
		}
	}
	if prune {
		e.pruneCompletedPendingReadsLocked(accountID, syncStartedAt)
	}
	return deltas
}

func (e *Engine) pruneCompletedPendingReadsLocked(accountID string, syncStartedAt time.Time) {
	now := time.Now()
	for key, op := range e.pendingRead {
		if op.accountID != accountID {
			continue
		}
		if now.Sub(op.updatedAt) > pendingReadRetryTTL {
			delete(e.pendingRead, key)
			continue
		}
		if !op.inFlight && !op.failed && !op.syncedAt.IsZero() && syncStartedAt.After(op.syncedAt) {
			delete(e.pendingRead, key)
		}
	}
}

func (e *Engine) finishPendingRead(accountID, remoteID string, seq uint64, succeeded bool) {
	e.finishPendingReads(accountID, map[string]uint64{remoteID: seq}, succeeded)
}

func (e *Engine) finishPendingReads(accountID string, seqByRemote map[string]uint64, succeeded bool) {
	if accountID == "" || len(seqByRemote) == 0 {
		return
	}
	var (
		toDelete  []string
		toPersist []PendingReadRecord
	)
	e.mu.Lock()
	now := time.Now()
	for remoteID, seq := range seqByRemote {
		if remoteID == "" {
			continue
		}
		key := pendingReadKey(accountID, remoteID)
		cur, ok := e.pendingRead[key]
		if !ok || cur.seq != seq {
			continue
		}
		cur.inFlight = false
		if succeeded {
			cur.failed = false
			cur.syncedAt = now
			e.pendingRead[key] = cur
			toDelete = append(toDelete, remoteID)
			continue
		}
		cur.retries++
		if cur.retries >= pendingReadMaxRetries {
			delete(e.pendingRead, key)
			toDelete = append(toDelete, remoteID)
			continue
		}
		cur.failed = true
		e.pendingRead[key] = cur
		toPersist = append(toPersist, PendingReadRecord{
			AccountID: cur.accountID,
			RemoteID:  cur.remoteID,
			Read:      cur.read,
			UpdatedAt: cur.updatedAt,
			Retries:   cur.retries,
		})
	}
	e.mu.Unlock()

	if e.db != nil {
		if len(toDelete) > 0 {
			_ = e.db.DeletePendingReadOps(accountID, toDelete)
		}
		if len(toPersist) > 0 {
			_ = e.db.SavePendingReadOps(toPersist)
		}
	}
}

func (e *Engine) flushFailedPendingReads(ctx context.Context, accountID string, prov Provider) {
	now := time.Now()
	var (
		ops       []pendingReadOp
		expiredID []string
	)
	e.mu.Lock()
	for key, op := range e.pendingRead {
		if op.accountID != accountID || !op.failed || op.inFlight {
			continue
		}
		if now.Sub(op.updatedAt) > pendingReadRetryTTL || op.retries >= pendingReadMaxRetries {
			delete(e.pendingRead, key)
			expiredID = append(expiredID, op.remoteID)
			continue
		}
		op.inFlight = true
		op.failed = false
		e.pendingRead[key] = op
		ops = append(ops, op)
	}
	e.mu.Unlock()

	if e.db != nil && len(expiredID) > 0 {
		_ = e.db.DeletePendingReadOps(accountID, expiredID)
	}
	if len(ops) == 0 {
		return
	}

	restoreOnCancel := func(rem []pendingReadOp) {
		e.mu.Lock()
		for _, op := range rem {
			key := pendingReadKey(op.accountID, op.remoteID)
			if cur, ok := e.pendingRead[key]; ok && cur.seq == op.seq {
				cur.inFlight = false
				cur.failed = true
				e.pendingRead[key] = cur
			}
		}
		e.mu.Unlock()
	}

	// 若 Provider 支持批量 SetReadBatch，按目标状态分组一次批量补发，避免重启/断网恢复后逐条排队超时。
	if batchProv, ok := prov.(readBatchProvider); ok && len(ops) > 1 {
		var readOps, unreadOps []pendingReadOp
		for _, op := range ops {
			if op.read {
				readOps = append(readOps, op)
			} else {
				unreadOps = append(unreadOps, op)
			}
		}
		runGroup := func(group []pendingReadOp, read bool) bool {
			if len(group) == 0 {
				return true
			}
			if ctx.Err() != nil {
				restoreOnCancel(group)
				return false
			}
			rids := make([]string, len(group))
			seqByRemote := make(map[string]uint64, len(group))
			for i, op := range group {
				rids[i] = op.remoteID
				seqByRemote[op.remoteID] = op.seq
			}
			opCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			doneIDs, err := batchProv.SetReadBatch(opCtx, rids, read)
			cancel()
			if len(doneIDs) > 0 {
				doneSeq := make(map[string]uint64, len(doneIDs))
				for _, rid := range doneIDs {
					if seq, exists := seqByRemote[rid]; exists {
						doneSeq[rid] = seq
						delete(seqByRemote, rid)
					}
				}
				e.finishPendingReads(accountID, doneSeq, true)
			}
			if len(seqByRemote) > 0 {
				if ctx.Err() != nil {
					var rem []pendingReadOp
					for _, op := range group {
						if _, left := seqByRemote[op.remoteID]; left {
							rem = append(rem, op)
						}
					}
					restoreOnCancel(rem)
					return false
				}
				if err != nil {
					log.Printf("[mail] 同步前批量补发远端已读状态部分失败: %v", err)
				}
				e.finishPendingReads(accountID, seqByRemote, false)
			}
			return true
		}
		if !runGroup(readOps, true) {
			restoreOnCancel(unreadOps)
			return
		}
		runGroup(unreadOps, false)
		return
	}

	for idx, op := range ops {
		if ctx.Err() != nil {
			// 外层同步已取消时，将剩余未补发的条目放回待重试队列且不消耗重试次数
			restoreOnCancel(ops[idx:])
			return
		}
		opCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := prov.SetRead(opCtx, op.remoteID, op.read)
		cancel()
		if err != nil {
			log.Printf("[mail] 同步前自动补发远端已读状态失败: %v", err)
			e.finishPendingRead(op.accountID, op.remoteID, op.seq, false)
			continue
		}
		e.finishPendingRead(op.accountID, op.remoteID, op.seq, true)
	}
}

// SetReadLocal 立即同步更新引擎内存与本地缓存中的已读状态及对应目录未读计数，
// 并登记持久化待同步保护，防止在远端 IMAP 标记完成前被补拉正文或后台同步回滚为未读。
func (e *Engine) SetReadLocal(accountID, remoteID string, read bool) {
	e.setReadLocal(accountID, remoteID, read)
}

// SetReadBatchLocal 批量乐观更新多封邮件的本地已读状态并单事务持久化待同步队列。
func (e *Engine) SetReadBatchLocal(accountID string, remoteIDs []string, read bool) {
	e.setReadBatchLocal(accountID, remoteIDs, read)
}

func (e *Engine) setReadLocal(accountID, remoteID string, read bool) uint64 {
	if accountID == "" || remoteID == "" {
		return 0
	}
	seqs := e.setReadBatchLocal(accountID, []string{remoteID}, read)
	return seqs[remoteID]
}

func (e *Engine) setReadBatchLocal(accountID string, remoteIDs []string, read bool) map[string]uint64 {
	if accountID == "" || len(remoteIDs) == 0 {
		return nil
	}
	dedup := make([]string, 0, len(remoteIDs))
	seen := make(map[string]bool, len(remoteIDs))
	for _, rid := range remoteIDs {
		if rid == "" || seen[rid] {
			continue
		}
		seen[rid] = true
		dedup = append(dedup, rid)
	}
	if len(dedup) == 0 {
		return nil
	}

	now := time.Now()
	seqs := make(map[string]uint64, len(dedup))
	persistOps := make([]PendingReadRecord, 0, len(dedup))

	e.mu.Lock()
	for _, rid := range dedup {
		e.pendingReadSeq++
		opSeq := e.pendingReadSeq
		seqs[rid] = opSeq
		key := pendingReadKey(accountID, rid)
		e.pendingRead[key] = pendingReadOp{
			accountID: accountID,
			remoteID:  rid,
			read:      read,
			seq:       opSeq,
			updatedAt: now,
			inFlight:  true,
		}
		persistOps = append(persistOps, PendingReadRecord{
			AccountID: accountID,
			RemoteID:  rid,
			Read:      read,
			UpdatedAt: now,
		})
	}

	list := e.messages[accountID]
	changed := false
	folderDeltas := make(map[string]int)
	wantUnread := !read
	next := make([]Message, len(list))
	copy(next, list)
	for i := range next {
		if !seen[next[i].RemoteID] {
			continue
		}
		if next[i].Unread != wantUnread {
			d := -1
			if wantUnread {
				d = 1
			}
			next[i].Unread = wantUnread
			for _, fid := range next[i].FolderIDs {
				folderDeltas[fid] += d
			}
			changed = true
		}
	}
	var updatedFolders []Folder
	if changed {
		e.messages[accountID] = next
		e.bumpDataVersion()
		if len(folderDeltas) > 0 {
			folders := append([]Folder(nil), e.folders[accountID]...)
			for i := range folders {
				if d := folderDeltas[folders[i].ID]; d != 0 {
					folders[i].Unread += d
					if folders[i].Unread < 0 {
						folders[i].Unread = 0
					}
					updatedFolders = append(updatedFolders, folders[i])
				}
			}
			e.folders[accountID] = folders
		}
	}
	e.mu.Unlock()

	if e.db != nil {
		if changed {
			_ = e.db.UpdateReadStates(accountID, dedup, wantUnread, updatedFolders)
		}
		_ = e.db.SavePendingReadOps(persistOps)
	}
	return seqs
}

func (e *Engine) SetRead(ctx context.Context, accountID, remoteID string, read bool) error {
	// 先乐观落入引擎缓存并登记持久化在途保护，避免与并发补拉正文或后台同步产生竞态回滚
	opSeq := e.setReadLocal(accountID, remoteID, read)
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		e.finishPendingRead(accountID, remoteID, opSeq, false)
		return err
	}
	if err := prov.SetRead(ctx, remoteID, read); err != nil {
		e.finishPendingRead(accountID, remoteID, opSeq, false)
		return err
	}
	e.finishPendingRead(accountID, remoteID, opSeq, true)
	return nil
}

// SetReadBatch 批量标记指定账号下多封邮件的已读/未读状态：
// 单事务完成本地乐观提交与持久化保护，远端优先走单次按目录聚合的 UID STORE，失败项自动进入持久化重试队列。
func (e *Engine) SetReadBatch(ctx context.Context, accountID string, remoteIDs []string, read bool) error {
	if accountID == "" || len(remoteIDs) == 0 {
		return nil
	}
	seqByRemote := e.setReadBatchLocal(accountID, remoteIDs, read)
	if len(seqByRemote) == 0 {
		return nil
	}
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		e.finishPendingReads(accountID, seqByRemote, false)
		return err
	}
	if batchProv, ok := prov.(readBatchProvider); ok {
		rids := make([]string, 0, len(seqByRemote))
		for rid := range seqByRemote {
			rids = append(rids, rid)
		}
		doneIDs, berr := batchProv.SetReadBatch(ctx, rids, read)
		if len(doneIDs) > 0 {
			doneSeq := make(map[string]uint64, len(doneIDs))
			for _, rid := range doneIDs {
				if seq, exists := seqByRemote[rid]; exists {
					doneSeq[rid] = seq
					delete(seqByRemote, rid)
				}
			}
			e.finishPendingReads(accountID, doneSeq, true)
		}
		if len(seqByRemote) > 0 {
			e.finishPendingReads(accountID, seqByRemote, false)
		}
		return berr
	}

	var firstErr error
	for rid, seq := range seqByRemote {
		if err := prov.SetRead(ctx, rid, read); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			e.finishPendingRead(accountID, rid, seq, false)
			continue
		}
		e.finishPendingRead(accountID, rid, seq, true)
	}
	return firstErr
}

func (e *Engine) SetStarred(ctx context.Context, accountID, remoteID string, starred bool) error {
	return e.SetStarredBatch(ctx, accountID, []string{remoteID}, starred)
}

// SetStarredBatch 按账号批量设置或取消多封邮件的红旗状态（远端按源文件夹单次 SELECT + UID STORE，本地单事务落盘）。
func (e *Engine) SetStarredBatch(ctx context.Context, accountID string, remoteIDs []string, starred bool) error {
	if accountID == "" || len(remoteIDs) == 0 {
		return nil
	}
	dedup := dedupNonEmptyStrings(remoteIDs)
	if len(dedup) == 0 {
		return nil
	}
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return err
	}
	var (
		doneIDs  []string
		firstErr error
	)
	if batchProv, ok := prov.(starBatchProvider); ok {
		doneIDs, firstErr = batchProv.SetStarredBatch(ctx, dedup, starred)
	} else {
		for _, rid := range dedup {
			if err := prov.SetStarred(ctx, rid, starred); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			doneIDs = append(doneIDs, rid)
		}
	}
	if len(doneIDs) > 0 {
		e.updateCachedMessagesBatch(accountID, doneIDs, func(m *Message) bool {
			if m.Starred == starred {
				return false
			}
			m.Starred = starred
			return true
		})
	}
	return firstErr
}

type archiveWithResultProvider interface {
	ArchiveWithResult(ctx context.Context, remoteID string) (string, error)
}

type unarchiveHintProvider interface {
	UnarchiveWithHint(ctx context.Context, remoteID, messageID string) (string, error)
}

type trashWithResultProvider interface {
	TrashWithResult(ctx context.Context, remoteID string) (string, error)
}

type untrashHintProvider interface {
	UntrashToWithHint(ctx context.Context, remoteID, messageID, destBox string) (string, error)
}

func (e *Engine) Archive(ctx context.Context, accountID, remoteID string) error {
	_, err := e.ArchiveWithResult(ctx, accountID, remoteID)
	return err
}

// ArchiveWithResult 归档单封邮件并在服务器返回 COPYUID 时同步更新本地 RemoteID，返回最新 RemoteID 供撤销使用。
func (e *Engine) ArchiveWithResult(ctx context.Context, accountID, remoteID string) (string, error) {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return "", err
	}
	var newRemoteID string
	if ap, ok := prov.(archiveWithResultProvider); ok {
		newRemoteID, err = ap.ArchiveWithResult(ctx, remoteID)
	} else {
		err = prov.Archive(ctx, remoteID)
	}
	if err != nil {
		return "", err
	}
	archiveFolderID := e.FolderIDByRole(accountID, RoleArchive)
	e.updateCachedMessage(accountID, remoteID, func(m *Message) bool {
		m.Archived = true
		if newRemoteID != "" {
			m.RemoteID = newRemoteID
		}
		if archiveFolderID != "" {
			m.FolderRole = RoleArchive
			m.FolderIDs = []string{archiveFolderID}
		}
		return true
	})
	if newRemoteID != "" {
		return newRemoteID, nil
	}
	return remoteID, nil
}

// ArchiveBatch 按账号批量归档多封邮件（远端按源文件夹单次 SELECT 批量移动/移出收件箱，本地单事务落盘）。
func (e *Engine) ArchiveBatch(ctx context.Context, accountID string, remoteIDs []string) error {
	if accountID == "" || len(remoteIDs) == 0 {
		return nil
	}
	dedup := dedupNonEmptyStrings(remoteIDs)
	if len(dedup) == 0 {
		return nil
	}
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return err
	}
	var (
		doneIDs  []string
		firstErr error
	)
	if batchProv, ok := prov.(archiveBatchProvider); ok {
		doneIDs, firstErr = batchProv.ArchiveBatch(ctx, dedup)
	} else {
		for _, rid := range dedup {
			if err := prov.Archive(ctx, rid); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			doneIDs = append(doneIDs, rid)
		}
	}
	if len(doneIDs) > 0 {
		e.updateCachedMessagesBatch(accountID, doneIDs, func(m *Message) bool {
			if m.Archived {
				return false
			}
			m.Archived = true
			return true
		})
	}
	return firstErr
}

func dedupNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, s := range items {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func (e *Engine) updateCachedMessagesBatch(accountID string, remoteIDs []string, mutate func(*Message) bool) {
	if accountID == "" || len(remoteIDs) == 0 {
		return
	}
	targetSet := make(map[string]bool, len(remoteIDs))
	for _, rid := range remoteIDs {
		if rid != "" {
			targetSet[rid] = true
		}
	}
	if len(targetSet) == 0 {
		return
	}

	var (
		updated        []Message
		updatedFolders []Folder
	)
	e.mu.Lock()
	list := e.messages[accountID]
	if len(list) > 0 {
		unreadDeltas := make(map[string]int)
		totalDeltas := make(map[string]int)
		next := make([]Message, len(list))
		copy(next, list)
		for i := range next {
			if targetSet[next[i].RemoteID] {
				before := next[i]
				if mutate(&next[i]) {
					after := next[i]
					recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, &after)
					updated = append(updated, after)
				}
			}
		}
		if len(updated) > 0 {
			e.messages[accountID] = next
			updatedFolders = e.applyFolderCountDeltasLocked(accountID, unreadDeltas, totalDeltas)
			e.bumpDataVersion()
		}
	}
	e.mu.Unlock()

	if len(updated) > 0 && e.db != nil {
		_ = e.db.UpdateMessagesFlagsBatch(updated)
	}
	e.persistFolderCounts(accountID, updatedFolders)
}

func (e *Engine) Unarchive(ctx context.Context, accountID, remoteID string) error {
	return e.UnarchiveWithHint(ctx, accountID, remoteID, "")
}

// UnarchiveWithHint 将已归档邮件还原至收件箱，支持借助 Message-ID 在服务器未返回 COPYUID 时定位云端真实 UID。
func (e *Engine) UnarchiveWithHint(ctx context.Context, accountID, remoteID, messageID string) error {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return err
	}
	curRemoteID := remoteID
	msgID := strings.TrimSpace(messageID)
	if msgID == "" {
		e.mu.RLock()
		for _, m := range e.messages[accountID] {
			if m.RemoteID == remoteID {
				msgID = strings.TrimSpace(m.MessageID)
				break
			}
		}
		e.mu.RUnlock()
	}
	var newRemoteID string
	if up, ok := prov.(unarchiveHintProvider); ok {
		newRemoteID, err = up.UnarchiveWithHint(ctx, curRemoteID, msgID)
	} else {
		err = prov.Unarchive(ctx, curRemoteID)
	}
	if err != nil {
		return err
	}
	e.updateCachedMessage(accountID, curRemoteID, func(m *Message) bool {
		m.Archived = false
		m.FolderRole = RoleInbox
		m.FolderIDs = []string{"INBOX"}
		if newRemoteID != "" {
			m.RemoteID = newRemoteID
		}
		return true
	})
	return nil
}

// FolderIDByRole 查找指定账号中某标准角色（如 RoleTrash / RoleArchive）对应的真实文件夹 ID。
func (e *Engine) FolderIDByRole(accountID string, role FolderRole) string {
	e.mu.RLock()
	folders := e.folders[accountID]
	for _, f := range folders {
		if f.Role == role && f.ID != "" {
			e.mu.RUnlock()
			return f.ID
		}
	}
	e.mu.RUnlock()
	return ""
}

func (e *Engine) invalidateFolderSyncCooldown(accountID, folderID string) {
	folderID = strings.TrimSpace(folderID)
	if accountID == "" || folderID == "" {
		return
	}
	e.mu.Lock()
	delete(e.lastFolderSync, accountID+"\x00"+folderID)
	e.mu.Unlock()
}

type untrashToProvider interface {
	UntrashTo(ctx context.Context, remoteID, destBox string) error
}

// TrashOriginKey 生成跨文件夹移动后仍保持稳定的邮件指纹（优先 RFC 2822 Message-ID），
// 用于记住通过 Plume 移入废纸篓的邮件原本所在文件夹。
func TrashOriginKey(msg Message) string {
	if mid := strings.TrimSpace(msg.MessageID); mid != "" {
		return "mid:" + strings.ToLower(mid)
	}
	if msg.FromEmail != "" || msg.Subject != "" {
		return fmt.Sprintf("fp:%s\x00%s\x00%d",
			strings.ToLower(strings.TrimSpace(msg.FromEmail)),
			strings.TrimSpace(msg.Subject),
			msg.Date.Unix(),
		)
	}
	return ""
}

// RestoreTargetFor 查询废纸篓中某封邮件的还原目标文件夹：
// 若本地记录了该邮件删前的原目录且该目录仍存在，返回原目录 ID 与名称；否则回退返回 ("INBOX", "收件箱")。
func (e *Engine) RestoreTargetFor(msg Message) (folderID string, folderName string) {
	if msg.AccountID == "" {
		return "INBOX", "收件箱"
	}
	matchKey := TrashOriginKey(msg)
	if matchKey == "" {
		return "INBOX", "收件箱"
	}
	e.mu.RLock()
	rec, ok := e.trashOrigins[msg.AccountID+"\x00"+matchKey]
	folders := e.folders[msg.AccountID]
	e.mu.RUnlock()
	if !ok || strings.TrimSpace(rec.FolderID) == "" || strings.EqualFold(rec.FolderID, "INBOX") {
		return "INBOX", "收件箱"
	}
	for _, f := range folders {
		if f.ID == rec.FolderID {
			if f.Role == RoleTrash {
				return "INBOX", "收件箱"
			}
			name := strings.TrimSpace(f.Name)
			if name == "" {
				name = rec.FolderName
			}
			if name == "" {
				name = f.ID
			}
			return f.ID, name
		}
	}
	return "INBOX", "收件箱"
}

func (e *Engine) recordTrashOrigin(accountID string, msg Message, origFolderID string) {
	origFolderID = strings.TrimSpace(origFolderID)
	if accountID == "" || origFolderID == "" {
		return
	}
	matchKey := TrashOriginKey(msg)
	if matchKey == "" {
		return
	}
	origName := origFolderID
	e.mu.RLock()
	for _, f := range e.folders[accountID] {
		if f.ID == origFolderID {
			if f.Role == RoleTrash {
				e.mu.RUnlock()
				return
			}
			if strings.TrimSpace(f.Name) != "" {
				origName = f.Name
			}
			break
		}
	}
	e.mu.RUnlock()

	rec := TrashOriginRecord{
		MatchKey:   matchKey,
		FolderID:   origFolderID,
		FolderName: origName,
	}
	e.mu.Lock()
	e.trashOrigins[accountID+"\x00"+matchKey] = rec
	e.mu.Unlock()
	if e.db != nil {
		_ = e.db.SaveTrashOrigin(accountID, matchKey, origFolderID, origName)
	}
}

func (e *Engine) clearTrashOrigin(accountID string, msg Message) {
	matchKey := TrashOriginKey(msg)
	if accountID == "" || matchKey == "" {
		return
	}
	e.mu.Lock()
	delete(e.trashOrigins, accountID+"\x00"+matchKey)
	e.mu.Unlock()
	if e.db != nil {
		_ = e.db.DeleteTrashOrigin(accountID, matchKey)
	}
}

func (e *Engine) folderRoleByID(accountID, folderID string) FolderRole {
	if strings.EqualFold(strings.TrimSpace(folderID), "INBOX") {
		return RoleInbox
	}
	e.mu.RLock()
	for _, f := range e.folders[accountID] {
		if f.ID == folderID {
			r := f.Role
			e.mu.RUnlock()
			return r
		}
	}
	e.mu.RUnlock()
	return RoleCustom
}

func pendingMoveKey(accountID, folderID, matchKey string) string {
	return accountID + "\x00" + folderID + "\x00" + matchKey
}

func (e *Engine) registerPendingMove(accountID, folderID string, msg Message) {
	folderID = strings.TrimSpace(folderID)
	matchKey := TrashOriginKey(msg)
	if accountID == "" || folderID == "" || matchKey == "" {
		return
	}
	e.mu.Lock()
	e.pendingMoves[pendingMoveKey(accountID, folderID, matchKey)] = pendingMoveOp{
		accountID: accountID,
		folderID:  folderID,
		matchKey:  matchKey,
		msg:       msg,
		expiresAt: time.Now().Add(15 * time.Second),
	}
	e.mu.Unlock()
}

// HasPendingMoveInFolder 判断某账号目标文件夹内是否仍有刚迁入但尚未被远端索引返回的邮件，
// 供上层决定是否在短暂延迟后补查一次远端目录以对齐新 UID。
func (e *Engine) HasPendingMoveInFolder(accountID, folderID string) bool {
	folderID = strings.TrimSpace(folderID)
	if accountID == "" || folderID == "" {
		return false
	}
	now := time.Now()
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, op := range e.pendingMoves {
		if op.accountID == accountID && op.folderID == folderID && now.Before(op.expiresAt) {
			return true
		}
	}
	return false
}

// reconcilePendingMovesLocked 在目录同步落盘前核对刚迁入的保护条目：
// 若远端已返回同指纹邮件，自动解除保护无缝替换为远端新 UID；若远端尚未索引到，保留本地迁入条目防回滚。
func (e *Engine) reconcilePendingMovesLocked(accountID, folderID string, remoteIncoming, merged []Message) []Message {
	if len(e.pendingMoves) == 0 {
		return merged
	}
	remoteKeys := make(map[string]struct{}, len(remoteIncoming))
	for _, m := range remoteIncoming {
		if k := TrashOriginKey(m); k != "" {
			remoteKeys[k] = struct{}{}
		}
	}
	return e.reconcileMoveKeysLocked(accountID, folderID, remoteKeys, merged)
}

func (e *Engine) reconcileMoveKeysLocked(accountID, folderID string, remoteKeys map[string]struct{}, merged []Message) []Message {
	now := time.Now()
	var preserve []Message
	for key, op := range e.pendingMoves {
		if !now.Before(op.expiresAt) {
			delete(e.pendingMoves, key)
			continue
		}
		if op.accountID != accountID || op.folderID != folderID {
			continue
		}
		if _, arrived := remoteKeys[op.matchKey]; arrived {
			delete(e.pendingMoves, key)
			continue
		}
		preserve = append(preserve, op.msg)
	}
	if len(preserve) == 0 {
		return merged
	}
	return mergeFolderMessages(merged, preserve)
}

func (e *Engine) Trash(ctx context.Context, accountID, remoteID string) error {
	_, err := e.TrashWithResult(ctx, accountID, remoteID)
	return err
}

// TrashWithResult 将单封邮件移入废纸篓（或已在废纸篓则彻底清除），并在支持 COPYUID 时同步更新本地 RemoteID 返回给调用方。
func (e *Engine) TrashWithResult(ctx context.Context, accountID, remoteID string) (string, error) {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return "", err
	}
	// 在移动前捕获原邮件快照与原文件夹，以便后续从废纸篓还原回原位置与准确登记 pendingDelete
	var (
		origMsg      Message
		hasOrigMsg   bool
		origFolderID string
	)
	if box, _, perr := splitRemoteID(remoteID); perr == nil && box != "" {
		origFolderID = box
	}
	e.mu.RLock()
	for _, m := range e.messages[accountID] {
		if m.RemoteID == remoteID {
			origMsg = m
			hasOrigMsg = true
			if origFolderID == "" && len(m.FolderIDs) > 0 {
				origFolderID = m.FolderIDs[0]
			}
			break
		}
	}
	e.mu.RUnlock()

	pendingItem := Message{AccountID: accountID, RemoteID: remoteID}
	if hasOrigMsg {
		pendingItem = origMsg
	}
	pendingTarget := []Message{pendingItem}
	delSeq := e.beginPendingDeletes(pendingTarget, pendingDeleteTrash)
	defer e.EndPendingDeletes(pendingTarget, delSeq)

	var newRemoteID string
	if tp, ok := prov.(trashWithResultProvider); ok {
		newRemoteID, err = tp.TrashWithResult(ctx, remoteID)
	} else {
		err = prov.Trash(ctx, remoteID)
	}
	if err != nil {
		return "", err
	}
	trashFolderID := e.FolderIDByRole(accountID, RoleTrash)
	if hasOrigMsg && !origMsg.Deleted && origMsg.FolderRole != RoleTrash && origFolderID != "" && origFolderID != trashFolderID {
		e.recordTrashOrigin(accountID, origMsg, origFolderID)
	}
	var movedMsg Message
	var hasMoved bool
	e.updateCachedMessage(accountID, remoteID, func(m *Message) bool {
		// 若原邮件已在废纸篓中，说明本次已在云端彻底删除，从本地缓存直接移除。
		if m.Deleted || m.FolderRole == RoleTrash {
			return false
		}
		m.Deleted = true
		m.Archived = false
		m.FolderRole = RoleTrash
		if newRemoteID != "" {
			m.RemoteID = newRemoteID
		}
		if trashFolderID != "" {
			m.FolderIDs = []string{trashFolderID}
		} else {
			m.FolderIDs = nil
		}
		movedMsg = *m
		hasMoved = true
		return true
	})
	if hasMoved && trashFolderID != "" {
		e.registerPendingMove(accountID, trashFolderID, movedMsg)
	}
	e.markPendingDeleteDone(accountID, []string{remoteID}, pendingDeleteTrash)
	if trashFolderID != "" {
		e.invalidateFolderSyncCooldown(accountID, trashFolderID)
	}
	if newRemoteID != "" {
		return newRemoteID, nil
	}
	return remoteID, nil
}

func (e *Engine) Untrash(ctx context.Context, accountID, remoteID string) error {
	return e.UntrashTo(ctx, accountID, remoteID, "INBOX")
}

// UntrashTo 将废纸篓中的指定邮件移回目标文件夹（destBox 为空时默认移回 INBOX），并同步更新本地缓存与冷却。
func (e *Engine) UntrashTo(ctx context.Context, accountID, remoteID, destBox string) error {
	return e.UntrashToWithHint(ctx, accountID, remoteID, "", destBox)
}

// UntrashToWithHint 将废纸篓中的邮件移回目标文件夹，支持借助 Message-ID 定位云端最新 UID，防止撤回删除静默失效。
func (e *Engine) UntrashToWithHint(ctx context.Context, accountID, remoteID, messageID, destBox string) error {
	e.ClearPendingDelete(accountID, remoteID)
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return err
	}
	targetBox := strings.TrimSpace(destBox)
	if targetBox == "" {
		targetBox = "INBOX"
	}
	curRemoteID := remoteID
	msgID := strings.TrimSpace(messageID)
	if msgID == "" {
		e.mu.RLock()
		for _, m := range e.messages[accountID] {
			if m.RemoteID == remoteID {
				msgID = strings.TrimSpace(m.MessageID)
				break
			}
		}
		e.mu.RUnlock()
	}
	var newRemoteID string
	if up, ok := prov.(untrashHintProvider); ok {
		newRemoteID, err = up.UntrashToWithHint(ctx, curRemoteID, msgID, targetBox)
		if err != nil {
			return err
		}
	} else if up, ok := prov.(untrashToProvider); ok {
		if err := up.UntrashTo(ctx, curRemoteID, targetBox); err != nil {
			return err
		}
	} else {
		targetBox = "INBOX"
		if err := prov.Untrash(ctx, curRemoteID); err != nil {
			return err
		}
	}
	trashFolderID := e.FolderIDByRole(accountID, RoleTrash)
	targetRole := e.folderRoleByID(accountID, targetBox)
	var restoredMsg Message
	var hasRestored bool
	e.updateCachedMessage(accountID, curRemoteID, func(m *Message) bool {
		m.Deleted = false
		m.Archived = targetRole == RoleArchive
		m.FolderRole = targetRole
		m.FolderIDs = []string{targetBox}
		if newRemoteID != "" {
			m.RemoteID = newRemoteID
		}
		restoredMsg = *m
		hasRestored = true
		return true
	})
	if hasRestored {
		e.clearTrashOrigin(accountID, restoredMsg)
		e.registerPendingMove(accountID, targetBox, restoredMsg)
	}
	e.invalidateFolderSyncCooldown(accountID, targetBox)
	if trashFolderID != "" {
		e.invalidateFolderSyncCooldown(accountID, trashFolderID)
	}
	return nil
}

// RestoreMessage 将废纸篓中的邮件还原到其原目录（无记录时自动移回 INBOX），并返回实际目标目录 ID 与展示名称。
func (e *Engine) RestoreMessage(ctx context.Context, msg Message) (string, string, error) {
	targetID, targetName := e.RestoreTargetFor(msg)
	if err := e.UntrashTo(ctx, msg.AccountID, msg.RemoteID, targetID); err != nil {
		return targetID, targetName, err
	}
	e.clearTrashOrigin(msg.AccountID, msg)
	return targetID, targetName, nil
}

// updateCachedMessage 在远端状态变更成功后同步更新内存与本地磁盘缓存，确保云端与本地双向一致。
// mutate 返回 false 时表示将该邮件从缓存中彻底移除（例如从废纸篓永久删除）。
func (e *Engine) updateCachedMessage(accountID, remoteID string, mutate func(*Message) bool) {
	e.mu.Lock()
	list := e.messages[accountID]
	changed := false
	next := make([]Message, 0, len(list))
	var updatedMsgs []Message
	var removedIDs []string
	unreadDeltas := make(map[string]int)
	totalDeltas := make(map[string]int)
	for _, m := range list {
		if m.RemoteID == remoteID {
			changed = true
			before := m
			if mutate(&m) {
				after := m
				recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, &after)
				next = append(next, after)
				updatedMsgs = append(updatedMsgs, after)
			} else {
				recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, nil)
				removedIDs = append(removedIDs, before.ID)
			}
			continue
		}
		next = append(next, m)
	}
	if !changed {
		e.mu.Unlock()
		return
	}
	e.messages[accountID] = next
	updatedFolders := e.applyFolderCountDeltasLocked(accountID, unreadDeltas, totalDeltas)
	e.bumpDataVersion()
	e.mu.Unlock()

	if e.db != nil {
		for _, m := range updatedMsgs {
			_ = e.db.UpdateMessageFlags(m)
		}
		if len(removedIDs) > 0 {
			_ = e.db.DeleteMessagesByIDs(removedIDs)
		}
	}
	e.persistFolderCounts(accountID, updatedFolders)
}

// SetOnNewMail 注册新邮件实时到达回调，由 IMAP IDLE 推送触发后在后台 goroutine 中调用。
func (e *Engine) SetOnNewMail(fn func(NewMailEvent)) {
	e.pushMu.Lock()
	e.onNewMail = fn
	e.pushMu.Unlock()
}

// SetOnDataChanged 注册实时推送同步完成后的通用数据变更回调（涵盖他端标已读、标星、删信等无新未读邮件的场景）。
func (e *Engine) SetOnDataChanged(fn func()) {
	e.pushMu.Lock()
	e.onDataChanged = fn
	e.pushMu.Unlock()
}

func (e *Engine) emitDataChanged() {
	e.pushMu.Lock()
	cb := e.onDataChanged
	e.pushMu.Unlock()
	if cb != nil {
		cb()
	}
}

// StartRealtimePush 为全部已连接真实账号启动 IMAP IDLE 实时云端推送监听。
// 重复调用会自动优雅关闭旧的监听集合后再拉起新集合；退出 ctx 取消时自动清理全部 goroutine。
func (e *Engine) StartRealtimePush(ctx context.Context) {
	if ctx == nil {
		return
	}
	e.stopAllWatchers()

	pushCtx, pushCancel := context.WithCancel(ctx)
	e.pushMu.Lock()
	e.pushCtx = pushCtx
	e.pushCancel = pushCancel
	e.pushWatchers = map[string]pushWatcherEntry{}
	e.pushMu.Unlock()

	for _, acct := range e.Accounts() {
		e.ensureAccountWatcher(acct)
	}
}

func (e *Engine) ensureAccountWatcher(acct AccountConfig) {
	if acct.ID == "" || acct.Provider == ProviderDemo {
		return
	}

	e.pushMu.Lock()
	baseCtx := e.pushCtx
	if baseCtx == nil || baseCtx.Err() != nil {
		e.pushMu.Unlock()
		return
	}
	if old, ok := e.pushWatchers[acct.ID]; ok {
		old.cancel()
		delete(e.pushWatchers, acct.ID)
	}
	e.pushGen++
	gen := e.pushGen
	wCtx, wCancel := context.WithCancel(baseCtx)
	e.pushWatchers[acct.ID] = pushWatcherEntry{gen: gen, cancel: wCancel}
	e.pushMu.Unlock()

	acctID := acct.ID
	go func() {
		defer func() {
			wCancel()
			e.pushMu.Lock()
			if cur, ok := e.pushWatchers[acctID]; ok && cur.gen == gen {
				delete(e.pushWatchers, acctID)
			}
			e.pushMu.Unlock()
		}()

		prov, _, err := e.providerFor(acctID)
		if err != nil {
			log.Printf("[imap-idle] 账号 %s 初始化推送连接失败: %v", acct.Email, err)
			return
		}
		watcher, ok := prov.(inboxWatcher)
		if !ok {
			return
		}
		watcher.WatchInbox(wCtx, func() {
			e.handleRealtimeInboxChange(wCtx, acctID)
		})
	}()
}

func (e *Engine) stopAccountWatcher(accountID string) {
	e.pushMu.Lock()
	entry, ok := e.pushWatchers[accountID]
	if ok {
		delete(e.pushWatchers, accountID)
	}
	delete(e.notifiedRemoteIDs, accountID)
	e.pushMu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
	}
}

func (e *Engine) stopAllWatchers() {
	e.pushMu.Lock()
	oldCancel := e.pushCancel
	watchers := e.pushWatchers
	e.pushCancel = nil
	e.pushCtx = nil
	e.pushWatchers = map[string]pushWatcherEntry{}
	e.pushMu.Unlock()

	for _, entry := range watchers {
		if entry.cancel != nil {
			entry.cancel()
		}
	}
	if oldCancel != nil {
		oldCancel()
	}
}

// handleRealtimeInboxChange 响应某个账号的 IMAP IDLE / NOOP 变更推送：
// 立即对 INBOX 执行增量同步（MaxResults=24，同时顺带刷新云端最新文件夹列表），
// 新到达未读邮件的差集比对、去重与 onNewMail 回调由 SyncAccount 统一触发。
func (e *Engine) handleRealtimeInboxChange(ctx context.Context, accountID string) {
	if ctx.Err() != nil {
		return
	}

	for attempt := 0; attempt < 2; attempt++ {
		syncCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		res, err := e.SyncAccount(syncCtx, accountID, SyncOptions{
			FolderID:   "INBOX",
			MaxResults: 24,
		})
		cancel()
		if err != nil {
			log.Printf("[imap-idle] 推送触发增量同步失败 (%s): %v", accountID, err)
			return
		}
		if res != nil {
			// 无论本次推送是否包含新到达未读邮件，均通知上层刷新（覆盖另一台设备标已读/删信/标星）
			e.emitDataChanged()
			return
		}
		// 若恰好撞上同文件夹正在同步（inFlight 去重返回 nil），稍等后补拉一次确保不漏新信
		if !sleepWithContext(ctx, 600*time.Millisecond) {
			return
		}
	}
}

func messageNotifyKey(m Message) string {
	if rid := strings.TrimSpace(m.RemoteID); rid != "" {
		return rid
	}
	return strings.TrimSpace(m.ID)
}

func messageInInbox(m Message) bool {
	if len(m.FolderIDs) == 0 {
		return true
	}
	for _, f := range m.FolderIDs {
		if strings.EqualFold(strings.TrimSpace(f), "INBOX") {
			return true
		}
	}
	return false
}

// snapshotInboxSyncBaseline 采集本次 INBOX 同步前本地已知邮件标识、最新收件箱邮件时间及是否已有同步基线。
func (e *Engine) snapshotInboxSyncBaseline(accountID, flightKey string) (known map[string]struct{}, latestInboxDate time.Time, hasBaseline bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	list := e.messages[accountID]
	known = make(map[string]struct{}, len(list))
	for _, m := range list {
		if k := messageNotifyKey(m); k != "" {
			known[k] = struct{}{}
		}
		if messageInInbox(m) {
			hasBaseline = true
			if m.Date.After(latestInboxDate) {
				latestInboxDate = m.Date
			}
		}
	}
	if !hasBaseline && !e.lastFolderSync[flightKey].IsZero() {
		hasBaseline = true
	}
	return known, latestInboxDate, hasBaseline
}

// emitNewMailNotifications 统一筛选 INBOX 同步新增的未读邮件，经内存去重后触发 onNewMail 回调。
func (e *Engine) emitNewMailNotifications(
	acct AccountConfig,
	synced []Message,
	beforeKnown map[string]struct{},
	latestInboxDate time.Time,
	hasBaseline bool,
) {
	if len(synced) == 0 {
		return
	}
	const (
		coldStartWindow   = 15 * time.Minute
		dateSkewTolerance = 1 * time.Hour
		maxNotifiedPerAcc = 2000
	)
	now := time.Now()
	candidates := make([]Message, 0)
	for _, m := range synced {
		if !m.Unread || m.Deleted || m.Archived {
			continue
		}
		key := messageNotifyKey(m)
		if key == "" {
			continue
		}
		if _, existed := beforeKnown[key]; existed {
			continue
		}
		if !hasBaseline {
			// 冷启动（首次添加账号或清空缓存后首次同步）：仅提醒最近 15 分钟内到达的新邮件，避免历史未读刷屏。
			if now.Sub(m.Date) > coldStartWindow {
				continue
			}
		} else if !latestInboxDate.IsZero() && !m.Date.IsZero() && m.Date.Before(latestInboxDate.Add(-dateSkewTolerance)) {
			// 已有缓存时排除明显早于本地最新邮件的历史老信（例如调大同步封数拉回旧未读）。
			continue
		}
		candidates = append(candidates, m)
	}
	if len(candidates) == 0 {
		return
	}

	e.pushMu.Lock()
	cb := e.onNewMail
	if cb == nil {
		e.pushMu.Unlock()
		return
	}
	seen := e.notifiedRemoteIDs[acct.ID]
	if seen == nil {
		seen = make(map[string]struct{}, len(candidates))
		e.notifiedRemoteIDs[acct.ID] = seen
	} else if len(seen) > maxNotifiedPerAcc {
		// 超过上限时重建集合，防止长驻进程内存缓慢增长
		seen = make(map[string]struct{}, len(candidates))
		e.notifiedRemoteIDs[acct.ID] = seen
	}
	newUnread := make([]Message, 0, len(candidates))
	for _, m := range candidates {
		key := messageNotifyKey(m)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		newUnread = append(newUnread, m)
	}
	e.pushMu.Unlock()

	if len(newUnread) == 0 {
		return
	}
	sort.SliceStable(newUnread, func(i, j int) bool {
		return newUnread[i].Date.After(newUnread[j].Date)
	})
	cb(NewMailEvent{
		Account:  acct,
		Messages: newUnread,
	})
}

func (e *Engine) accountByID(accountID string) (AccountConfig, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, a := range e.accounts {
		if a.ID == accountID {
			return a, true
		}
	}
	return AccountConfig{}, false
}

func (e *Engine) Send(ctx context.Context, req SendRequest) (*Message, error) {
	prov, _, err := e.providerFor(req.AccountID)
	if err != nil {
		return nil, err
	}
	msg, err := prov.Send(ctx, req)
	if err != nil {
		return nil, err
	}
	if msg != nil {
		if len(msg.FolderIDs) == 0 {
			if sentID := e.FolderIDByRole(req.AccountID, RoleSent); sentID != "" {
				msg.FolderIDs = []string{sentID}
			}
		}
		slim := *msg
		if e.db != nil {
			batch := []Message{slim}
			if err := e.db.UpsertMessages(batch); err != nil {
				log.Printf("[mail] 持久化已发送邮件到本地缓存失败 (account=%s, id=%s): %v", req.AccountID, msg.ID, err)
			} else {
				slim = batch[0]
			}
		}
		e.recordContactsFromMessages([]Message{*msg}, true)
		e.mu.Lock()
		e.messages[req.AccountID] = mergeMessages(e.messages[req.AccountID], []Message{slim})
		e.mu.Unlock()
	} else if len(req.To) > 0 || len(req.Cc) > 0 {
		e.recordContactsFromMessages([]Message{{
			To:         req.To,
			Cc:         req.Cc,
			Date:       time.Now(),
			FolderRole: RoleSent,
		}}, true)
	}
	return msg, nil
}

func (e *Engine) SaveDraft(ctx context.Context, req SendRequest) (*Message, error) {
	e.draftMu.Lock()
	defer e.draftMu.Unlock()
	// 清理操作可能先于异步保存完成。不能把已删除的下载缓存写成新草稿的唯一附件引用。
	if e.store != nil {
		for _, att := range req.Attachments {
			rel, err := filepath.Rel(e.store.AttachmentsDir(), att.Path)
			if err == nil && filepath.IsLocal(rel) {
				if fi, err := os.Stat(att.Path); err != nil || !fi.Mode().IsRegular() {
					return nil, fmt.Errorf("草稿附件 %q 已失效，请重新加载", att.Filename)
				}
			}
		}
	}
	prov, _, err := e.providerFor(req.AccountID)
	if err != nil {
		return nil, err
	}
	msg, err := prov.SaveDraft(ctx, req)
	if err != nil {
		return nil, err
	}
	if msg != nil {
		if len(msg.FolderIDs) == 0 {
			if draftID := e.FolderIDByRole(req.AccountID, RoleDrafts); draftID != "" {
				msg.FolderIDs = []string{draftID}
			}
		}
		slim := *msg
		if e.db != nil {
			batch := []Message{slim}
			if err := e.db.UpsertMessages(batch); err != nil {
				return nil, fmt.Errorf("持久化草稿到本地数据库失败: %w", err)
			}
			slim = batch[0]
		}
		e.mu.Lock()
		e.messages[req.AccountID] = mergeMessages(e.messages[req.AccountID], []Message{slim})
		e.mu.Unlock()
	}
	return msg, nil
}

// EnsureFullMessage 在邮件列表同步阶段被 512 KiB 截断时，按 UID 拉取远端完整正文（含高清内嵌图与全部附件元数据），
// 持久化更新缓存并标记 BodyFullLoaded=true，后续打开直接命中本地完整缓存。
func (e *Engine) EnsureFullMessage(ctx context.Context, accountID, messageID string) (*Message, bool, error) {
	if accountID == "" || messageID == "" {
		return nil, false, nil
	}
	e.mu.Lock()
	var target *Message
	for i := range e.messages[accountID] {
		if e.messages[accountID][i].ID == messageID {
			cp := e.messages[accountID][i]
			target = &cp
			break
		}
	}
	if target == nil || !target.NeedsFullBody() {
		e.mu.Unlock()
		return target, false, nil
	}
	if e.fullBodyInFlight[messageID] {
		e.mu.Unlock()
		return target, false, nil
	}
	e.fullBodyInFlight[messageID] = true
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		delete(e.fullBodyInFlight, messageID)
		e.mu.Unlock()
	}()

	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return target, false, err
	}
	fetcher, ok := prov.(interface {
		FetchMessageBody(context.Context, string) (ParsedBody, error)
	})
	if !ok {
		return target, false, nil
	}

	parsed, err := fetcher.FetchMessageBody(ctx, target.RemoteID)
	if err != nil {
		return target, false, err
	}

	updatedMsg := *target
	if strings.TrimSpace(updatedMsg.FromName) == "" && strings.TrimSpace(parsed.FromName) != "" {
		updatedMsg.FromName = strings.TrimSpace(parsed.FromName)
	}
	if strings.TrimSpace(updatedMsg.FromEmail) == "" && strings.TrimSpace(parsed.FromEmail) != "" {
		updatedMsg.FromEmail = strings.TrimSpace(parsed.FromEmail)
	}
	if strings.TrimSpace(updatedMsg.FromName) == "" {
		if updatedMsg.FromEmail != "" {
			updatedMsg.FromName = updatedMsg.FromEmail
		} else {
			updatedMsg.FromName = "未知发件人"
		}
	}
	if updatedMsg.AvatarText == "" || updatedMsg.AvatarText == "?" {
		updatedMsg.AvatarText = AvatarInitials(updatedMsg.FromName, updatedMsg.FromEmail)
		updatedMsg.AvatarColorHex = AvatarColorFor(updatedMsg.FromEmail)
	}
	if updatedMsg.MessageID == "" && parsed.MessageID != "" {
		updatedMsg.MessageID = parsed.MessageID
	}
	if updatedMsg.InReplyTo == "" && parsed.InReplyTo != "" {
		updatedMsg.InReplyTo = parsed.InReplyTo
	}
	if len(updatedMsg.References) == 0 && len(parsed.References) > 0 {
		updatedMsg.References = parsed.References
	}
	if updatedMsg.ListUnsubscribe == "" && parsed.ListUnsubscribe != "" {
		updatedMsg.ListUnsubscribe = parsed.ListUnsubscribe
	}
	if updatedMsg.ListUnsubscribePost == "" && parsed.ListUnsubscribePost != "" {
		updatedMsg.ListUnsubscribePost = parsed.ListUnsubscribePost
	}
	if parsed.Text != "" {
		updatedMsg.BodyText = parsed.Text
		updatedMsg.BodyTextRef = ""
		updatedMsg.BodyTextBytes = len(parsed.Text)
	}
	if parsed.HTML != "" {
		updatedMsg.BodyHTML = parsed.HTML
		updatedMsg.BodyHTMLRef = ""
		updatedMsg.BodyHTMLBytes = len(parsed.HTML)
	}
	// 以完整正文重新解析得到的附件列表为准（若旧缓存曾把内嵌图片误列为附件，此处会自动清空）
	updatedMsg.Attachments = parsed.Attachments
	updatedMsg.HasAttach = len(parsed.Attachments) > 0
	updatedMsg.Snippet = BuildSnippet(updatedMsg.Snippet, updatedMsg.BodyText, updatedMsg.BodyHTML)
	updatedMsg.BodyTruncated = false
	updatedMsg.BodyFullLoaded = true

	var found bool
	e.mu.Lock()
	for i := range e.messages[accountID] {
		if e.messages[accountID][i].ID == messageID {
			// 保留并发期间可能更新的已读/星标/文件夹/稍后处理/退订状态，避免落盘 SQLite 时清零
			cur := e.messages[accountID][i]
			updatedMsg.Unread = cur.Unread
			updatedMsg.Starred = cur.Starred
			updatedMsg.Archived = cur.Archived
			updatedMsg.Deleted = cur.Deleted
			updatedMsg.FolderRole = cur.FolderRole
			updatedMsg.FolderIDs = cur.FolderIDs
			updatedMsg.SnoozedUntil = cur.SnoozedUntil
			updatedMsg.Unsubscribed = cur.Unsubscribed
			found = true
			break
		}
	}
	e.mu.Unlock()

	if found && e.db != nil {
		batch := []Message{updatedMsg}
		if err := e.db.UpsertMessages(batch); err == nil {
			updatedMsg = batch[0]
		}
	}
	if found {
		stillExists := false
		var needResyncFlags *Message
		e.mu.Lock()
		for i := range e.messages[accountID] {
			if e.messages[accountID][i].ID == messageID {
				// 二次加锁写回时仅更新正文、附件与发件人补全字段，绝不覆盖写盘期间并发修改的已读/星标/目录/退订状态
				cur := e.messages[accountID][i]
				stateChanged := cur.Unread != updatedMsg.Unread ||
					cur.Starred != updatedMsg.Starred ||
					cur.Archived != updatedMsg.Archived ||
					cur.Deleted != updatedMsg.Deleted ||
					cur.FolderRole != updatedMsg.FolderRole ||
					!cur.SnoozedUntil.Equal(updatedMsg.SnoozedUntil) ||
					cur.Unsubscribed != updatedMsg.Unsubscribed
				cur.FromName = updatedMsg.FromName
				cur.FromEmail = updatedMsg.FromEmail
				cur.MessageID = updatedMsg.MessageID
				cur.InReplyTo = updatedMsg.InReplyTo
				cur.References = updatedMsg.References
				if cur.ListUnsubscribe == "" && updatedMsg.ListUnsubscribe != "" {
					cur.ListUnsubscribe = updatedMsg.ListUnsubscribe
				}
				if cur.ListUnsubscribePost == "" && updatedMsg.ListUnsubscribePost != "" {
					cur.ListUnsubscribePost = updatedMsg.ListUnsubscribePost
				}
				cur.AvatarText = updatedMsg.AvatarText
				cur.AvatarColorHex = updatedMsg.AvatarColorHex
				cur.BodyText = updatedMsg.BodyText
				cur.BodyTextRef = updatedMsg.BodyTextRef
				cur.BodyTextBytes = updatedMsg.BodyTextBytes
				cur.BodyHTML = updatedMsg.BodyHTML
				cur.BodyHTMLRef = updatedMsg.BodyHTMLRef
				cur.BodyHTMLBytes = updatedMsg.BodyHTMLBytes
				cur.Attachments = updatedMsg.Attachments
				cur.HasAttach = updatedMsg.HasAttach
				cur.Snippet = updatedMsg.Snippet
				cur.BodyTruncated = updatedMsg.BodyTruncated
				cur.BodyFullLoaded = updatedMsg.BodyFullLoaded
				e.messages[accountID][i] = cur
				updatedMsg = cur
				stillExists = true
				if stateChanged {
					cp := cur
					needResyncFlags = &cp
				}
				e.bumpDataVersion()
				break
			}
		}
		e.mu.Unlock()
		if e.db != nil {
			if !stillExists {
				// 写库期间邮件被并发彻底删除，立即清理刚写入的复活记录，防止重启后死灰复燃
				_ = e.db.DeleteMessagesByIDs([]string{messageID})
				found = false
			} else if needResyncFlags != nil {
				_ = e.db.UpdateMessagesFlagsBatch([]Message{*needResyncFlags})
			}
		}
	}
	return &updatedMsg, found, nil
}

func (e *Engine) DownloadAttachment(ctx context.Context, accountID, remoteID, attachmentID string) ([]byte, error) {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return nil, err
	}
	return prov.DownloadAttachment(ctx, remoteID, attachmentID)
}

// SetMessagesSnooze 更新指定邮件的「稍后提醒」到期时间并持久化写入本地 SQLite（until 为零值表示取消提醒）。
func (e *Engine) SetMessagesSnooze(ids []string, until time.Time) error {
	if e == nil || len(ids) == 0 {
		return nil
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			idSet[id] = true
		}
	}
	if len(idSet) == 0 {
		return nil
	}

	var touchedIDs []string
	e.mu.Lock()
	for acctID, list := range e.messages {
		changed := false
		next := make([]Message, len(list))
		copy(next, list)
		for i := range next {
			if idSet[next[i].ID] {
				if !next[i].SnoozedUntil.Equal(until) {
					next[i].SnoozedUntil = until
					changed = true
				}
				touchedIDs = append(touchedIDs, next[i].ID)
			}
		}
		if changed {
			e.messages[acctID] = next
		}
	}
	if len(touchedIDs) > 0 {
		e.bumpDataVersion()
	}
	e.mu.Unlock()

	if e.db != nil && len(touchedIDs) > 0 {
		return e.db.UpdateMessagesSnooze(touchedIDs, until, false)
	}
	return nil
}

// WakeSnoozedMessages 将已到期的稍后提醒邮件清除定时、标记为未读（便于收件箱醒目回浮）并持久化落盘。
func (e *Engine) WakeSnoozedMessages(ids []string) []Message {
	if e == nil || len(ids) == 0 {
		return nil
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			idSet[id] = true
		}
	}
	if len(idSet) == 0 {
		return nil
	}

	var (
		woken      []Message
		touchedIDs []string
	)
	e.mu.Lock()
	for acctID, list := range e.messages {
		changed := false
		next := make([]Message, len(list))
		copy(next, list)
		for i := range next {
			if !idSet[next[i].ID] {
				continue
			}
			if !next[i].SnoozedUntil.IsZero() || !next[i].Unread {
				next[i].SnoozedUntil = time.Time{}
				next[i].Unread = true
				changed = true
			}
			touchedIDs = append(touchedIDs, next[i].ID)
			woken = append(woken, next[i])
		}
		if changed {
			e.messages[acctID] = next
		}
	}
	if len(touchedIDs) > 0 {
		e.bumpDataVersion()
	}
	e.mu.Unlock()

	if e.db != nil && len(touchedIDs) > 0 {
		_ = e.db.UpdateMessagesSnooze(touchedIDs, time.Time{}, true)
	}
	return woken
}

// DeleteDraftMessage 在草稿编辑发送完成或被新版草稿替换后彻底移除旧草稿：
// 本地草稿（伪 UID "draft-*"）直接清理本地缓存，远端 IMAP 真实草稿同步从服务器永久删除。
func (e *Engine) DeleteDraftMessage(ctx context.Context, draft Message) error {
	if e == nil || draft.ID == "" {
		return nil
	}
	_, uid, splitErr := splitRemoteID(draft.RemoteID)
	isLocalOnlyDraft := splitErr != nil || uid == 0 || draft.IsLocalDraft() || draft.Provider == ProviderDemo
	if isLocalOnlyDraft {
		e.removeCachedMessagesByID(draft.AccountID, []string{draft.ID})
		if e.db != nil {
			return e.db.DeleteMessageByID(draft.ID)
		}
		return nil
	}
	return e.PermanentDeleteMessage(ctx, draft)
}

// SetProviderForTest 仅供跨包集成测试注入模拟 Provider，避免真实外网连接。
func (e *Engine) SetProviderForTest(acct AccountConfig, prov Provider) {
	if e == nil || acct.ID == "" || prov == nil {
		return
	}
	e.mu.Lock()
	found := false
	for i := range e.accounts {
		if e.accounts[i].ID == acct.ID {
			e.accounts[i] = acct
			found = true
			break
		}
	}
	if !found {
		e.accounts = append(e.accounts, acct)
	}
	e.providers[acct.ID] = prov
	e.mu.Unlock()
}

// MarkSpam 将指定邮件标为垃圾邮件并同步更新本地缓存（移入垃圾邮件目录并标记已读）。
func (e *Engine) MarkSpam(ctx context.Context, msg Message) (string, error) {
	prov, _, err := e.providerFor(msg.AccountID)
	if err != nil {
		return "", err
	}
	var targetBox string
	if sp, ok := prov.(interface {
		MarkSpam(context.Context, string) (string, error)
	}); ok {
		targetBox, err = sp.MarkSpam(ctx, msg.RemoteID)
		if err != nil {
			return "", err
		}
	} else {
		if err := prov.Trash(ctx, msg.RemoteID); err != nil {
			return "", err
		}
	}
	e.updateCachedMessage(msg.AccountID, msg.RemoteID, func(m *Message) bool {
		m.Unread = false
		m.FolderRole = RoleSpam
		if targetBox != "" {
			m.FolderIDs = []string{targetBox}
		}
		return true
	})
	return targetBox, nil
}

// MarkPromotion 将指定邮件标为推广邮件并同步更新本地缓存（移入推广/广告目录或归档移出收件箱）。
func (e *Engine) MarkPromotion(ctx context.Context, msg Message) (string, error) {
	prov, _, err := e.providerFor(msg.AccountID)
	if err != nil {
		return "", err
	}
	var targetBox string
	if pp, ok := prov.(interface {
		MarkPromotion(context.Context, string) (string, error)
	}); ok {
		targetBox, err = pp.MarkPromotion(ctx, msg.RemoteID)
		if err != nil {
			return "", err
		}
	} else {
		if err := prov.Archive(ctx, msg.RemoteID); err != nil {
			return "", err
		}
	}
	e.updateCachedMessage(msg.AccountID, msg.RemoteID, func(m *Message) bool {
		m.Unread = false
		if targetBox != "" {
			m.FolderIDs = []string{targetBox}
			m.FolderRole = RoleCustom
		} else {
			m.Archived = true
		}
		return true
	})
	return targetBox, nil
}

// PermanentDeleteMessage 直接在云端永久清除指定邮件（IMAP EXPUNGE）并从本地缓存移除。
func (e *Engine) PermanentDeleteMessage(ctx context.Context, msg Message) error {
	prov, _, err := e.providerFor(msg.AccountID)
	if err != nil {
		return err
	}
	pendingTarget := []Message{msg}
	delSeq := e.beginPendingDeletes(pendingTarget, pendingDeletePermanent)
	defer e.EndPendingDeletes(pendingTarget, delSeq)
	if pd, ok := prov.(interface {
		PermanentDelete(context.Context, string) error
	}); ok {
		if err := pd.PermanentDelete(ctx, msg.RemoteID); err != nil {
			return err
		}
	} else if err := prov.Trash(ctx, msg.RemoteID); err != nil {
		return err
	}

	e.mu.Lock()
	cur := e.messages[msg.AccountID]
	kept := make([]Message, 0, len(cur))
	unreadDeltas := make(map[string]int)
	totalDeltas := make(map[string]int)
	removedAny := false
	for _, it := range cur {
		if it.ID != msg.ID {
			kept = append(kept, it)
		} else {
			removedAny = true
			before := it
			recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, nil)
		}
	}
	e.messages[msg.AccountID] = kept
	var updatedFolders []Folder
	if removedAny {
		updatedFolders = e.applyFolderCountDeltasLocked(msg.AccountID, unreadDeltas, totalDeltas)
		e.bumpDataVersion()
	}
	e.mu.Unlock()
	if e.db != nil {
		_ = e.db.DeleteMessageByID(msg.ID)
	}
	e.markPendingDeleteDone(msg.AccountID, []string{msg.RemoteID}, pendingDeletePermanent)
	e.persistFolderCounts(msg.AccountID, updatedFolders)
	return nil
}

type permanentDeleteBatchProvider interface {
	PermanentDeleteBatch(ctx context.Context, remoteIDs []string, onChunkDone func(doneRemoteIDs []string)) error
}

type trashBatchProvider interface {
	TrashBatch(ctx context.Context, remoteIDs []string, onChunkDone func(doneRemoteIDs []string)) error
}

// PermanentDeleteMessagesBatch 按账号并发、同文件夹 UIDSet 批量彻底清除邮件，并一次性更新本地内存与 SQLite 缓存。
// 对于未实现批量接口的 Provider 自动回退逐封删除；支持每片完成后通过 onProgress 汇报累计进度。
func (e *Engine) PermanentDeleteMessagesBatch(ctx context.Context, msgs []Message, onProgress func(done int)) (succeeded int, failed int) {
	if len(msgs) == 0 {
		return 0, 0
	}
	var (
		acctOrder []string
		byAcct    = make(map[string][]Message)
	)
	for _, m := range msgs {
		if m.Provider == ProviderDemo || m.AccountID == "" {
			continue
		}
		if _, ok := byAcct[m.AccountID]; !ok {
			acctOrder = append(acctOrder, m.AccountID)
		}
		byAcct[m.AccountID] = append(byAcct[m.AccountID], m)
	}
	if len(acctOrder) == 0 {
		return 0, 0
	}
	batchSeq := e.beginPendingDeletes(msgs, pendingDeletePermanent)
	defer e.EndPendingDeletes(msgs, batchSeq)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		cbMu      sync.Mutex
		totalDone int
		totalFail int
	)
	reportProgress := func(delta int) {
		if delta <= 0 {
			return
		}
		cbMu.Lock()
		defer cbMu.Unlock()
		mu.Lock()
		totalDone += delta
		cur := totalDone
		mu.Unlock()
		if onProgress != nil {
			onProgress(cur)
		}
	}

	for _, acctID := range acctOrder {
		id := acctID
		list := byAcct[id]
		wg.Add(1)
		go func() {
			defer wg.Done()
			prov, _, err := e.providerFor(id)
			if err != nil {
				mu.Lock()
				totalFail += len(list)
				mu.Unlock()
				return
			}

			if bp, ok := prov.(permanentDeleteBatchProvider); ok {
				byRemote := make(map[string][]Message, len(list))
				remoteIDs := make([]string, 0, len(list))
				for _, m := range list {
					if _, exists := byRemote[m.RemoteID]; !exists {
						remoteIDs = append(remoteIDs, m.RemoteID)
					}
					byRemote[m.RemoteID] = append(byRemote[m.RemoteID], m)
				}
				succeededRemotes := make(map[string]bool, len(remoteIDs))
				delIDSet := make(map[string]bool, len(list))
				var delIDs []string
				batchErr := bp.PermanentDeleteBatch(ctx, remoteIDs, func(doneRemoteIDs []string) {
					var chunkCount int
					var chunkDelIDs []string
					for _, rid := range doneRemoteIDs {
						if succeededRemotes[rid] {
							continue
						}
						succeededRemotes[rid] = true
						for _, m := range byRemote[rid] {
							if !delIDSet[m.ID] {
								delIDSet[m.ID] = true
								delIDs = append(delIDs, m.ID)
								chunkDelIDs = append(chunkDelIDs, m.ID)
								chunkCount++
							}
						}
					}
					if len(chunkDelIDs) > 0 {
						e.removeCachedMessagesByID(id, chunkDelIDs)
					}
					if len(doneRemoteIDs) > 0 {
						e.markPendingDeleteDone(id, doneRemoteIDs, pendingDeletePermanent)
					}
					reportProgress(chunkCount)
				})
				if batchErr != nil {
					log.Printf("[mail] 批量彻底删除失败 (account=%s, done=%d/%d): %v", id, len(delIDs), len(list), batchErr)
				}
				if rem := len(list) - len(delIDs); rem > 0 {
					mu.Lock()
					totalFail += rem
					mu.Unlock()
				}
				return
			}

			// 回退路径：未实现批量接口的 Provider 逐封执行
			localFail := 0
			for _, m := range list {
				if err := e.PermanentDeleteMessage(ctx, m); err != nil {
					localFail++
				} else {
					reportProgress(1)
				}
			}
			if localFail > 0 {
				mu.Lock()
				totalFail += localFail
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return totalDone, totalFail
}

// TrashMessagesBatch 按账号并发、同文件夹 UIDSet 批量移至废纸篓（已在废纸篓的直接彻底清除），
// 自动记录原目录归属与异步索引保护，并批量提交 SQLite 更新。
func (e *Engine) TrashMessagesBatch(ctx context.Context, msgs []Message, onProgress func(done int)) (succeeded int, failed int, touchedAccts []string) {
	if len(msgs) == 0 {
		return 0, 0, nil
	}
	var (
		acctOrder []string
		byAcct    = make(map[string][]Message)
	)
	for _, m := range msgs {
		if m.Provider == ProviderDemo || m.AccountID == "" {
			continue
		}
		if _, ok := byAcct[m.AccountID]; !ok {
			acctOrder = append(acctOrder, m.AccountID)
		}
		byAcct[m.AccountID] = append(byAcct[m.AccountID], m)
	}
	if len(acctOrder) == 0 {
		return 0, 0, nil
	}
	batchSeq := e.beginPendingDeletes(msgs, pendingDeleteTrash)
	defer e.EndPendingDeletes(msgs, batchSeq)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		totalDone int
		totalFail int
		touched   []string
	)
	reportProgress := func(delta int) {
		if delta <= 0 {
			return
		}
		mu.Lock()
		totalDone += delta
		cur := totalDone
		mu.Unlock()
		if onProgress != nil {
			onProgress(cur)
		}
	}

	for _, acctID := range acctOrder {
		id := acctID
		list := byAcct[id]
		wg.Add(1)
		go func() {
			defer wg.Done()
			prov, _, err := e.providerFor(id)
			if err != nil {
				mu.Lock()
				totalFail += len(list)
				mu.Unlock()
				return
			}

			if bp, ok := prov.(trashBatchProvider); ok {
				// 预先捕获原邮件快照与原文件夹，供后续废纸篓还原
				origByRemote := make(map[string]Message, len(list))
				origFolderByRemote := make(map[string]string, len(list))
				e.mu.RLock()
				for _, cached := range e.messages[id] {
					origByRemote[cached.RemoteID] = cached
				}
				e.mu.RUnlock()

				byRemote := make(map[string][]Message, len(list))
				remoteIDs := make([]string, 0, len(list))
				for _, m := range list {
					if _, exists := byRemote[m.RemoteID]; !exists {
						remoteIDs = append(remoteIDs, m.RemoteID)
						origFolder := ""
						if box, _, perr := splitRemoteID(m.RemoteID); perr == nil && box != "" {
							origFolder = box
						} else if cached, ok := origByRemote[m.RemoteID]; ok && len(cached.FolderIDs) > 0 {
							origFolder = cached.FolderIDs[0]
						} else if len(m.FolderIDs) > 0 {
							origFolder = m.FolderIDs[0]
						}
						origFolderByRemote[m.RemoteID] = origFolder
					}
					byRemote[m.RemoteID] = append(byRemote[m.RemoteID], m)
				}

				trashFolderID := e.FolderIDByRole(id, RoleTrash)
				succeededRemotes := make(map[string]bool, len(remoteIDs))
				doneCount := 0
				batchErr := bp.TrashBatch(ctx, remoteIDs, func(doneRemoteIDs []string) {
					var (
						chunkRemotes []string
						chunkCount   int
					)
					for _, rid := range doneRemoteIDs {
						if succeededRemotes[rid] {
							continue
						}
						succeededRemotes[rid] = true
						chunkRemotes = append(chunkRemotes, rid)
						chunkCount += len(byRemote[rid])
						if orig, ok := origByRemote[rid]; ok {
							origFolder := origFolderByRemote[rid]
							if !orig.Deleted && orig.FolderRole != RoleTrash && origFolder != "" && origFolder != trashFolderID {
								e.recordTrashOrigin(id, orig, origFolder)
							}
						}
					}
					if len(chunkRemotes) > 0 {
						e.applyTrashedBatchLocal(id, chunkRemotes, trashFolderID)
						e.markPendingDeleteDone(id, chunkRemotes, pendingDeleteTrash)
						doneCount += chunkCount
						reportProgress(chunkCount)
					}
				})
				if batchErr != nil {
					log.Printf("[mail] 批量移至废纸篓失败 (account=%s, done=%d/%d): %v", id, doneCount, len(list), batchErr)
				}
				if doneCount > 0 {
					if trashFolderID != "" {
						e.invalidateFolderSyncCooldown(id, trashFolderID)
					}
					mu.Lock()
					touched = append(touched, id)
					mu.Unlock()
				}
				if rem := len(list) - doneCount; rem > 0 {
					mu.Lock()
					totalFail += rem
					mu.Unlock()
				}
				return
			}

			// 回退路径：未实现批量接口的 Provider 逐封执行
			localFail := 0
			localDone := 0
			for _, m := range list {
				if err := e.Trash(ctx, id, m.RemoteID); err != nil {
					localFail++
				} else {
					localDone++
					reportProgress(1)
				}
			}
			mu.Lock()
			if localDone > 0 {
				touched = append(touched, id)
			}
			totalFail += localFail
			mu.Unlock()
		}()
	}
	wg.Wait()
	return totalDone, totalFail, touched
}

func (e *Engine) removeCachedMessagesByID(accountID string, ids []string) {
	if len(ids) == 0 {
		return
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	e.mu.Lock()
	cur := e.messages[accountID]
	kept := make([]Message, 0, len(cur))
	unreadDeltas := make(map[string]int)
	totalDeltas := make(map[string]int)
	removedAny := false
	for _, m := range cur {
		if !idSet[m.ID] {
			kept = append(kept, m)
		} else {
			removedAny = true
			before := m
			recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, nil)
		}
	}
	e.messages[accountID] = kept
	var updatedFolders []Folder
	if removedAny {
		updatedFolders = e.applyFolderCountDeltasLocked(accountID, unreadDeltas, totalDeltas)
		e.bumpDataVersion()
	}
	e.mu.Unlock()
	if e.db != nil {
		if err := e.db.ApplySyncBatch(accountID, nil, false, nil, ids); err != nil {
			log.Printf("[mail] 批量删除 SQLite 邮件缓存失败 (account=%s): %v", accountID, err)
		}
	}
	e.persistFolderCounts(accountID, updatedFolders)
}

func (e *Engine) applyTrashedBatchLocal(accountID string, remoteIDs []string, trashFolderID string) {
	if len(remoteIDs) == 0 {
		return
	}
	remSet := make(map[string]bool, len(remoteIDs))
	for _, rid := range remoteIDs {
		remSet[rid] = true
	}
	var (
		updated        []Message
		deleteIDs      []string
		movedMsgs      []Message
		updatedFolders []Folder
	)
	e.mu.Lock()
	cur := e.messages[accountID]
	next := make([]Message, 0, len(cur))
	unreadDeltas := make(map[string]int)
	totalDeltas := make(map[string]int)
	for _, m := range cur {
		if !remSet[m.RemoteID] {
			next = append(next, m)
			continue
		}
		before := m
		// 已在废纸篓中的邮件已从云端彻底清除，直接移出本地缓存
		if m.Deleted || m.FolderRole == RoleTrash {
			recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, nil)
			deleteIDs = append(deleteIDs, m.ID)
			continue
		}
		m.Deleted = true
		m.Archived = false
		m.FolderRole = RoleTrash
		if trashFolderID != "" {
			m.FolderIDs = []string{trashFolderID}
		} else {
			m.FolderIDs = nil
		}
		after := m
		recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, &after)
		next = append(next, after)
		updated = append(updated, after)
		movedMsgs = append(movedMsgs, after)
	}
	e.messages[accountID] = next
	updatedFolders = e.applyFolderCountDeltasLocked(accountID, unreadDeltas, totalDeltas)
	e.bumpDataVersion()
	e.mu.Unlock()

	if trashFolderID != "" {
		for _, m := range movedMsgs {
			e.registerPendingMove(accountID, trashFolderID, m)
		}
	}
	if e.db != nil {
		if len(updated) > 0 {
			if err := e.db.UpsertMessages(updated); err != nil {
				log.Printf("[mail] 批量更新 SQLite 废纸篓状态失败 (account=%s): %v", accountID, err)
			}
		}
		if len(deleteIDs) > 0 {
			if err := e.db.ApplySyncBatch(accountID, nil, false, nil, deleteIDs); err != nil {
				log.Printf("[mail] 批量删除 SQLite 已清除邮件失败 (account=%s): %v", accountID, err)
			}
		}
	}
	e.persistFolderCounts(accountID, updatedFolders)
}

type clearFolderAllProvider interface {
	ClearFolderAll(ctx context.Context, folderID string, permanent bool) (int, error)
}

// ClearFolderAllMessages 清空指定账号的非收件箱远端文件夹全部邮件（支持全部移至废纸篓或全部彻底删除），
// 并同步更新本地内存、SQLite 缓存、文件夹计数与分页状态；严禁对收件箱（INBOX / RoleInbox）执行。
func (e *Engine) ClearFolderAllMessages(ctx context.Context, accountID, folderID string, permanent bool) (int, error) {
	targetBox := strings.TrimSpace(folderID)
	if accountID == "" || targetBox == "" {
		return 0, errors.New("未指定待清空的文件夹")
	}
	role := e.folderRoleByID(accountID, targetBox)
	if strings.EqualFold(targetBox, "INBOX") || role == RoleInbox {
		return 0, errors.New("禁止一键清空收件箱")
	}

	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return 0, err
	}

	trashFolderID := e.FolderIDByRole(accountID, RoleTrash)
	isTrash := role == RoleTrash || (trashFolderID != "" && strings.EqualFold(targetBox, trashFolderID))
	if !permanent && !isTrash && trashFolderID == "" {
		return 0, ErrNoTrashFolder
	}
	effectivePermanent := permanent || isTrash

	var clearedCount int
	if cp, ok := prov.(clearFolderAllProvider); ok {
		n, cerr := cp.ClearFolderAll(ctx, targetBox, effectivePermanent)
		if cerr != nil {
			return 0, cerr
		}
		clearedCount = n
	} else {
		// 回退：对未实现整目录清空接口的 Provider，基于当前缓存中该目录的邮件执行批量删除/移至废纸篓
		e.mu.RLock()
		var cachedInFolder []Message
		for _, m := range e.messages[accountID] {
			if slices.Contains(m.FolderIDs, targetBox) || (role != "" && role != RoleCustom && m.FolderRole == role) {
				cachedInFolder = append(cachedInFolder, m)
			}
		}
		e.mu.RUnlock()
		if len(cachedInFolder) > 0 {
			var fail int
			if effectivePermanent {
				clearedCount, fail = e.PermanentDeleteMessagesBatch(ctx, cachedInFolder, nil)
			} else {
				clearedCount, fail, _ = e.TrashMessagesBatch(ctx, cachedInFolder, nil)
			}
			if fail > 0 && clearedCount == 0 {
				return 0, errors.New("清空文件夹失败")
			}
		}
	}

	e.applyClearedFolderLocal(accountID, targetBox, role, trashFolderID, effectivePermanent)
	if !effectivePermanent && trashFolderID != "" {
		e.invalidateFolderSyncCooldown(accountID, trashFolderID)
	}
	e.invalidateFolderSyncCooldown(accountID, targetBox)
	return clearedCount, nil
}

// ClearTargetsAllMessages 并发清空一组非收件箱目标文件夹的全部邮件，汇总总清理封数与受影响账号。
func (e *Engine) ClearTargetsAllMessages(ctx context.Context, targets []FolderSyncTarget, permanent bool) (cleared int, failed int, touchedAccts []string, firstErr error) {
	if len(targets) == 0 {
		return 0, 0, nil, nil
	}
	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		touchedSeen = map[string]bool{}
	)
	for _, tgt := range targets {
		t := tgt
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := e.ClearFolderAllMessages(ctx, t.AccountID, t.FolderID, permanent)
			mu.Lock()
			if err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			} else {
				cleared += n
				if !touchedSeen[t.AccountID] {
					touchedSeen[t.AccountID] = true
					touchedAccts = append(touchedAccts, t.AccountID)
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return cleared, failed, touchedAccts, firstErr
}

func (e *Engine) applyClearedFolderLocal(accountID, folderID string, role FolderRole, trashFolderID string, permanent bool) {
	var (
		deleteIDs      []string
		updatedMsgs    []Message
		movedMsgs      []Message
		updatedFolders []Folder
		saveFolders    bool
	)
	now := time.Now()
	e.mu.Lock()
	cur := e.messages[accountID]
	kept := make([]Message, 0, len(cur))
	for _, m := range cur {
		// 本地草稿仅存于本机，清空目录时严禁删除或篡改其归属
		if m.IsLocalDraft() {
			kept = append(kept, m)
			continue
		}
		hasFolder := false
		for _, fid := range m.FolderIDs {
			if strings.EqualFold(fid, folderID) {
				hasFolder = true
				break
			}
		}
		inFolder := hasFolder || (role != "" && role != RoleCustom && len(m.FolderIDs) == 0 && m.FolderRole == role)
		if !inFolder {
			kept = append(kept, m)
			continue
		}
		if permanent {
			// 多标签邮件仅剥离当前文件夹标签，保留其余归属
			remain := make([]string, 0, len(m.FolderIDs))
			for _, fid := range m.FolderIDs {
				if !strings.EqualFold(fid, folderID) {
					remain = append(remain, fid)
				}
			}
			if len(remain) > 0 {
				m.FolderIDs = remain
				kept = append(kept, m)
				updatedMsgs = append(updatedMsgs, m)
			} else {
				deleteIDs = append(deleteIDs, m.ID)
			}
			continue
		}
		// 全部移至废纸篓
		m.Deleted = true
		m.Archived = false
		m.FolderRole = RoleTrash
		if trashFolderID != "" {
			m.FolderIDs = []string{trashFolderID}
		} else {
			m.FolderIDs = nil
		}
		kept = append(kept, m)
		updatedMsgs = append(updatedMsgs, m)
		movedMsgs = append(movedMsgs, m)
	}
	e.messages[accountID] = kept

	flightKey := accountID + "\x00" + folderID
	e.folderPages[flightKey] = FolderPageState{
		TotalMessages: 0,
		OldestSeq:     0,
		HasMore:       false,
	}
	if folders := e.folders[accountID]; len(folders) > 0 {
		nextFolders := append([]Folder(nil), folders...)
		for i := range nextFolders {
			if strings.EqualFold(nextFolders[i].ID, folderID) {
				nextFolders[i].Total = 0
				nextFolders[i].Unread = 0
				nextFolders[i].LastSyncedAt = now
				saveFolders = true
				break
			}
		}
		if saveFolders {
			e.folders[accountID] = nextFolders
			updatedFolders = nextFolders
		}
	}
	e.bumpDataVersion()
	e.mu.Unlock()

	if !permanent && trashFolderID != "" {
		for _, m := range movedMsgs {
			if folderID != trashFolderID {
				e.recordTrashOrigin(accountID, m, folderID)
			}
			e.registerPendingMove(accountID, trashFolderID, m)
		}
	}
	if e.db != nil {
		if len(updatedMsgs) > 0 {
			if err := e.db.UpsertMessages(updatedMsgs); err != nil {
				log.Printf("[mail] 清空文件夹后批量更新 SQLite 邮件失败 (account=%s): %v", accountID, err)
			}
		}
		if saveFolders || len(deleteIDs) > 0 {
			if err := e.db.ApplySyncBatch(accountID, updatedFolders, saveFolders, nil, deleteIDs); err != nil {
				log.Printf("[mail] 清空文件夹后提交 SQLite 清理失败 (account=%s): %v", accountID, err)
			}
		}
	}
}

// diffRemovedMessageIDs 找出 prev 中存在但 next 中已移除的邮件 ID 集合。
func diffRemovedMessageIDs(prev, next []Message) []string {
	if len(prev) == 0 {
		return nil
	}
	kept := make(map[string]struct{}, len(next))
	for _, m := range next {
		kept[m.ID] = struct{}{}
	}
	var removed []string
	for _, m := range prev {
		if m.ID != "" {
			if _, ok := kept[m.ID]; !ok {
				removed = append(removed, m.ID)
			}
		}
	}
	return removed
}

// ClearLocalCache 只清理可从服务器重建的数据，保留本地草稿及其附件。
func (e *Engine) ClearLocalCache() error {
	e.draftMu.Lock()
	defer e.draftMu.Unlock()
	if e.db != nil {
		if err := e.db.ClearAll(); err != nil {
			return err
		}
	}
	keep := make(map[string]bool)
	e.mu.Lock()
	for id, msgs := range e.messages {
		var drafts []Message
		for _, msg := range msgs {
			if !msg.IsLocalDraft() {
				continue
			}
			drafts = append(drafts, msg)
			for _, att := range msg.Attachments {
				if att.LocalPath != "" {
					keep[att.LocalPath] = true
				}
			}
		}
		e.messages[id] = drafts
	}
	e.lastFolderSync = map[string]time.Time{}
	e.folderUIDValidity = map[string]uint32{}
	e.folderPages = map[string]FolderPageState{}
	e.pendingRead = map[string]pendingReadOp{}
	e.pendingDeletes = map[string]pendingDeleteOp{}
	e.pendingMoves = map[string]pendingMoveOp{}
	e.trashOrigins = map[string]TrashOriginRecord{}
	e.bumpDataVersion()
	e.mu.Unlock()
	if e.store != nil {
		if err := e.store.ClearAttachmentsExcept(keep); err != nil {
			return err
		}
	}
	runtime.GC()
	debug.FreeOSMemory()
	return nil
}

// ReclaimMemory 在窗口隐藏进入后台休眠或大批量同步完成后温和回收 SQLite 页缓存与 Go 空闲内存页。
func (e *Engine) ReclaimMemory(aggressive bool) {
	if e != nil && e.db != nil {
		e.db.ShrinkMemory(aggressive)
	}
	if aggressive {
		runtime.GC()
	}
	debug.FreeOSMemory()
}
