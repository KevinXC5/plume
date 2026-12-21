package mail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/KevinXC5/plume/internal/store"
)

func TestSanitizeHTMLAndWrapEmailHTMLBlocksXSSAndTrackers(t *testing.T) {
	payloads := []string{
		`<scr<script>ipt nonce="plume-layout">alert(1)</script >`,
		`<script nonce="plume-layout">alert(2)</script >`,
		`<a href="javascript:alert(3)" onclick="alert(4)">点我</a>`,
		`<base href="https://evil.example/"><iframe src="https://evil.example/"></iframe>`,
		`<img src="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+PC9zdmc+" onerror="evil()">`,
	}
	for _, p := range payloads {
		clean := SanitizeHTML(p)
		lower := strings.ToLower(clean)
		if strings.Contains(lower, "<script") || strings.Contains(lower, "<iframe") ||
			strings.Contains(lower, "<base") || strings.Contains(lower, "javascript:") ||
			strings.Contains(lower, "onclick=") || strings.Contains(lower, "onerror=") ||
			strings.Contains(lower, "data:image/svg+xml") {
			t.Fatalf("SanitizeHTML 未彻底清除恶意负载 %q -> %q", p, clean)
		}
	}

	wrapped1 := WrapEmailHTMLWithOptions(`<p>正文</p><script nonce="plume-layout">alert(1)</script >`, false, 1, true)
	wrapped2 := WrapEmailHTMLWithOptions(`<p>正文</p>`, false, 2, true)

	if strings.Contains(wrapped1, "nonce-plume-layout") || strings.Contains(wrapped1, `nonce="plume-layout"`) {
		t.Fatalf("不应继续使用硬编码静态 CSP Nonce")
	}
	reNonce := regexp.MustCompile(`script-src 'nonce-([0-9a-f]{32})';`)
	m1 := reNonce.FindStringSubmatch(wrapped1)
	m2 := reNonce.FindStringSubmatch(wrapped2)
	if len(m1) != 2 || len(m2) != 2 {
		t.Fatalf("期望生成 32 位十六进制随机 CSP Nonce")
	}
	if m1[1] == m2[1] {
		t.Fatalf("两次渲染不应复用相同 CSP Nonce: %s", m1[1])
	}
	if !strings.Contains(wrapped1, `<script nonce="`+m1[1]+`">`) {
		t.Fatalf("内联布局脚本 nonce 与 CSP 头不匹配")
	}
	if !strings.Contains(wrapped1, "default-src 'none';") || !strings.Contains(wrapped1, "style-src 'unsafe-inline';") {
		t.Fatalf("开启屏蔽远程图片时应彻底收紧 CSP，实际未命中 default-src 'none' 与无外链 style-src")
	}
}

func TestBuildRFC2822MessageFailsOnMissingAttachmentAndCRLF(t *testing.T) {
	_, err := BuildRFC2822Message("测试", "sender@example.com", SendRequest{
		To:       []string{"peer@example.com"},
		Subject:  "带缺失附件",
		BodyText: "正文",
		Attachments: []OutgoingAttachment{
			{Path: filepath.Join(t.TempDir(), "not-exists.pdf"), Filename: "not-exists.pdf"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "not-exists.pdf") {
		t.Fatalf("缺失附件时必须中止发信并提示附件名，实际 err=%v", err)
	}

	_, err = BuildRFC2822Message("测试", "sender@example.com", SendRequest{
		To:       []string{"peer@example.com\r\nBcc: evil@example.com"},
		Subject:  "头注入测试",
		BodyText: "正文",
	})
	if err == nil {
		t.Fatal("包含 CRLF 换行的收件人头必须被拒绝")
	}
}

func TestExtractMIMEAttachmentRejectsOversized(t *testing.T) {
	// 构造超过 25 MiB 的简单 multipart 邮件，验证不会静默截断返回成功
	var buf bytes.Buffer
	buf.WriteString("Content-Type: multipart/mixed; boundary=BOUND\r\n\r\n")
	buf.WriteString("--BOUND\r\nContent-Type: text/plain\r\n\r\nhello\r\n")
	buf.WriteString("--BOUND\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"huge.bin\"\r\n\r\n")
	buf.Write(bytes.Repeat([]byte{'A'}, maxAttachmentDownloadBytes+1024))
	buf.WriteString("\r\n--BOUND--\r\n")

	_, ok, err := extractMIMEAttachment(buf.Bytes(), "part-2")
	if !errors.Is(err, ErrAttachmentTooLarge) || ok {
		t.Fatalf("超过 25 MiB 附件必须返回 ErrAttachmentTooLarge，实际 ok=%v err=%v", ok, err)
	}
}

func TestSaveDraftPersistsAcrossEngineRestart(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	acct := AccountConfig{
		ID:       "acct-draft",
		Provider: ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮局",
	}
	prov := NewIMAPProvider(acct, AccountSecrets{Password: "pass"})
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = []Folder{{ID: "Drafts", Name: "草稿箱", Role: RoleDrafts}}
	eng.mu.Unlock()
	_ = eng.db.ReplaceAccountFolders(acct.ID, []Folder{{ID: "Drafts", Name: "草稿箱", Role: RoleDrafts}})

	saved, err := eng.SaveDraft(context.Background(), SendRequest{
		AccountID: acct.ID,
		To:        []string{"alice@example.com"},
		Subject:   "重要方案草稿",
		BodyText:  "第一版草稿正文",
		Attachments: []OutgoingAttachment{
			{Path: "/tmp/spec.pdf", Filename: "spec.pdf", MIMEType: "application/pdf", Size: 4096},
		},
	})
	if err != nil || saved == nil {
		t.Fatalf("SaveDraft failed: msg=%v err=%v", saved, err)
	}
	if err := eng.store.SaveJSON("accounts.json", []AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}
	eng.Close()

	// 重启新建 Engine，验证草稿完整保留
	eng2, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine restart failed: %v", err)
	}
	defer eng2.Close()

	var found *Message
	for _, m := range eng2.AllMessages() {
		if m.ID == saved.ID {
			cp := m
			found = &cp
			break
		}
	}
	if found == nil {
		t.Fatalf("重启后草稿丢失，期望找到 id=%s", saved.ID)
	}
	if found.BodyText != "" || !found.HasText() {
		t.Fatalf("重启后内存 BodyText 应保持外置懒加载，实际 BodyText=%q Ref=%q", found.BodyText, found.BodyTextRef)
	}
	if found.FolderRole != RoleDrafts || eng2.LoadMessageText(*found) != "第一版草稿正文" || len(found.Attachments) != 1 || found.Attachments[0].Filename != "spec.pdf" {
		t.Fatalf("重启后草稿内容不完整: %+v", found)
	}
}

func TestReplaceFoldersPreservesTrashOrigins(t *testing.T) {
	db, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()

	acctID := "acct-origin"
	if err := db.ReplaceAccountFolders(acctID, []Folder{
		{ID: "INBOX", Name: "收件箱", Role: RoleInbox},
		{ID: "Trash", Name: "废纸篓", Role: RoleTrash},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders initial failed: %v", err)
	}
	if err := db.SaveTrashOrigin(acctID, "msg-1", "INBOX", "收件箱"); err != nil {
		t.Fatalf("SaveTrashOrigin failed: %v", err)
	}

	// 再次刷新文件夹列表，不应误清 trash_origins
	if err := db.ReplaceAccountFolders(acctID, []Folder{
		{ID: "INBOX", Name: "收件箱", Role: RoleInbox},
		{ID: "Trash", Name: "废纸篓", Role: RoleTrash},
		{ID: "Archive", Name: "归档", Role: RoleArchive},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders refresh failed: %v", err)
	}
	origins, err := db.LoadTrashOrigins(acctID)
	if err != nil {
		t.Fatalf("LoadTrashOrigins failed: %v", err)
	}
	if len(origins) != 1 || origins[0].MatchKey != "msg-1" || origins[0].FolderID != "INBOX" {
		t.Fatalf("刷新目录后 trash_origins 应完整保留，实际 %+v", origins)
	}
}

func TestClearFolderAllRefusesPermanentDeleteWhenNoTrash(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-notrash", Provider: ProviderIMAP, Email: "u@example.com"}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = NewIMAPProvider(acct, AccountSecrets{Password: "pass"})
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", Name: "收件箱", Role: RoleInbox},
		{ID: "Promo", Name: "推广", Role: RoleCustom},
	}
	eng.mu.Unlock()

	_, err = eng.ClearFolderAllMessages(context.Background(), acct.ID, "Promo", false)
	if !errors.Is(err, ErrNoTrashFolder) {
		t.Fatalf("无废纸篓且非永久清空时必须返回 ErrNoTrashFolder，实际 err=%v", err)
	}
}

func TestDialSOCKS5NilUserNoPanicAndLengthChecks(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 16)
				_, _ = conn.Read(buf)
				// 服务端强制要求用户名密码认证 (0x02)
				_, _ = conn.Write([]byte{0x05, 0x02})
				_, _ = io.ReadAll(conn)
			}(c)
		}
	}()

	proxyURL, _ := url.Parse("socks5://" + ln.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// 未配账密时必须返回明确错误而不是 nil pointer panic
	if _, err := dialSOCKS5(ctx, proxyURL, "imap.example.com:993"); err == nil {
		t.Fatal("期望未配凭据时 SOCKS5 认证报错，实际返回 nil")
	}

	// 用户名超过 255 字节必须报错拦截
	longUser := strings.Repeat("u", 260)
	proxyLong, _ := url.Parse("socks5://" + longUser + ":p@" + ln.Addr().String())
	if _, err := dialSOCKS5(ctx, proxyLong, "imap.example.com:993"); err == nil || !strings.Contains(err.Error(), "255") {
		t.Fatalf("超长 SOCKS5 用户名必须返回长度错误，实际 err=%v", err)
	}
}

func TestIMAPSendRespectsContextCancelAfterConnect(t *testing.T) {
	// 本地模拟建连后永久挂起不发 220 欢迎语的 SMTP 服务器
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	defer close(done)
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer c.Close()
		<-done
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	acct := AccountConfig{
		ID:       "acct-smtp-hang",
		Provider: ProviderIMAP,
		Email:    "me@example.com",
		SMTPHost: host,
		SMTPPort: port,
		SMTPTLS:  "starttls",
	}
	prov := NewIMAPProvider(acct, AccountSecrets{Password: "pass"})
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = prov.Send(ctx, SendRequest{
		AccountID: acct.ID,
		To:        []string{"peer@example.com"},
		Subject:   "超时测试",
		BodyText:  "正文",
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("卡死 SMTP 服务器必须超时报错")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("SMTP 发送未遵守上下文超时，耗时过长: %v", elapsed)
	}
}

type mockIMAPExpungeServer struct {
	mu             sync.Mutex
	caps           string
	searchDeleted  func() ([]uint32, error)
	deletedFlags   map[uint32]bool
	presentUIDs    map[uint32]bool
	copiedTo       map[string][]uint32
	commands       []string
	failUIDExpunge bool
}

func newMockIMAPExpungeServer(t *testing.T, caps string, uids []uint32, preDeleted []uint32) (*imapclient.Client, *mockIMAPExpungeServer, func()) {
	t.Helper()
	srv := &mockIMAPExpungeServer{
		caps:         caps,
		deletedFlags: make(map[uint32]bool),
		presentUIDs:  make(map[uint32]bool),
		copiedTo:     make(map[string][]uint32),
	}
	for _, u := range uids {
		srv.presentUIDs[u] = true
	}
	for _, u := range preDeleted {
		srv.deletedFlags[u] = true
	}

	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer serverConn.Close()
		w := bufio.NewWriter(serverConn)
		_, _ = fmt.Fprintf(w, "* OK [CAPABILITY %s] Mock IMAP ready\r\n", srv.caps)
		_ = w.Flush()

		scanner := bufio.NewScanner(serverConn)
		for scanner.Scan() {
			line := scanner.Text()
			parts := strings.SplitN(line, " ", 2)
			if len(parts) < 2 {
				continue
			}
			tag, rest := parts[0], parts[1]
			upper := strings.ToUpper(rest)

			srv.mu.Lock()
			srv.commands = append(srv.commands, rest)
			srv.mu.Unlock()

			switch {
			case strings.HasPrefix(upper, "CAPABILITY"):
				_, _ = fmt.Fprintf(w, "* CAPABILITY %s\r\n%s OK CAPABILITY completed\r\n", srv.caps, tag)
			case strings.HasPrefix(upper, "UID COPY "):
				fields := strings.Fields(rest)
				uidList := parseMockUIDList(fields[2])
				dest := strings.Trim(fields[3], `"`)
				srv.mu.Lock()
				srv.copiedTo[dest] = append(srv.copiedTo[dest], uidList...)
				srv.mu.Unlock()
				_, _ = fmt.Fprintf(w, "%s OK COPY completed\r\n", tag)
			case strings.HasPrefix(upper, "UID SEARCH "):
				srv.mu.Lock()
				custom := srv.searchDeleted
				srv.mu.Unlock()
				if custom != nil {
					res, err := custom()
					if err != nil {
						_, _ = fmt.Fprintf(w, "%s NO %s\r\n", tag, err.Error())
						_ = w.Flush()
						continue
					}
					var nums []string
					for _, u := range res {
						nums = append(nums, strconv.FormatUint(uint64(u), 10))
					}
					if len(nums) > 0 {
						_, _ = fmt.Fprintf(w, "* SEARCH %s\r\n", strings.Join(nums, " "))
					} else {
						_, _ = fmt.Fprintf(w, "* SEARCH\r\n")
					}
					_, _ = fmt.Fprintf(w, "%s OK SEARCH completed\r\n", tag)
					_ = w.Flush()
					continue
				}
				srv.mu.Lock()
				var matched []uint32
				for u := range srv.presentUIDs {
					if srv.deletedFlags[u] {
						matched = append(matched, u)
					}
				}
				srv.mu.Unlock()
				sort.Slice(matched, func(i, j int) bool { return matched[i] < matched[j] })
				if len(matched) > 0 {
					nums := make([]string, len(matched))
					for i, u := range matched {
						nums[i] = strconv.FormatUint(uint64(u), 10)
					}
					_, _ = fmt.Fprintf(w, "* SEARCH %s\r\n", strings.Join(nums, " "))
				} else {
					_, _ = fmt.Fprintf(w, "* SEARCH\r\n")
				}
				_, _ = fmt.Fprintf(w, "%s OK SEARCH completed\r\n", tag)
			case strings.HasPrefix(upper, "UID STORE "):
				fields := strings.Fields(rest)
				uidList := parseMockUIDList(fields[2])
				op := strings.ToUpper(fields[3])
				srv.mu.Lock()
				for _, u := range uidList {
					if !srv.presentUIDs[u] {
						continue
					}
					if strings.HasPrefix(op, "+FLAGS") {
						srv.deletedFlags[u] = true
					} else if strings.HasPrefix(op, "-FLAGS") {
						delete(srv.deletedFlags, u)
					}
				}
				srv.mu.Unlock()
				_, _ = fmt.Fprintf(w, "%s OK STORE completed\r\n", tag)
			case strings.HasPrefix(upper, "UID EXPUNGE "):
				srv.mu.Lock()
				fail := srv.failUIDExpunge
				srv.mu.Unlock()
				if fail {
					_, _ = fmt.Fprintf(w, "%s NO UID EXPUNGE rejected\r\n", tag)
					_ = w.Flush()
					continue
				}
				fields := strings.Fields(rest)
				uidList := parseMockUIDList(fields[2])
				srv.mu.Lock()
				for _, u := range uidList {
					if srv.presentUIDs[u] && srv.deletedFlags[u] {
						delete(srv.presentUIDs, u)
						delete(srv.deletedFlags, u)
					}
				}
				srv.mu.Unlock()
				_, _ = fmt.Fprintf(w, "%s OK UID EXPUNGE completed\r\n", tag)
			case upper == "EXPUNGE":
				srv.mu.Lock()
				for u := range srv.presentUIDs {
					if srv.deletedFlags[u] {
						delete(srv.presentUIDs, u)
						delete(srv.deletedFlags, u)
					}
				}
				srv.mu.Unlock()
				_, _ = fmt.Fprintf(w, "%s OK EXPUNGE completed\r\n", tag)
			case upper == "LOGOUT":
				_, _ = fmt.Fprintf(w, "* BYE logout\r\n%s OK LOGOUT completed\r\n", tag)
				_ = w.Flush()
				return
			default:
				_, _ = fmt.Fprintf(w, "%s OK\r\n", tag)
			}
			_ = w.Flush()
		}
	}()

	c := imapclient.New(clientConn, nil)
	if err := c.WaitGreeting(); err != nil {
		t.Fatalf("WaitGreeting failed: %v", err)
	}
	cleanup := func() {
		_ = c.Close()
		_ = clientConn.Close()
		<-done
	}
	return c, srv, cleanup
}

func parseMockUIDList(expr string) []uint32 {
	var out []uint32
	for _, seg := range strings.Split(expr, ",") {
		if a, b, ok := strings.Cut(seg, ":"); ok {
			start, _ := strconv.ParseUint(a, 10, 32)
			end, _ := strconv.ParseUint(b, 10, 32)
			for u := start; u <= end; u++ {
				out = append(out, uint32(u))
			}
			continue
		}
		if v, err := strconv.ParseUint(seg, 10, 32); err == nil {
			out = append(out, uint32(v))
		}
	}
	return out
}

func TestIMAPMoveAndExpungeWithoutUIDPlusProtectsOtherDeleted(t *testing.T) {
	// 模拟中移企业邮箱等不支持 MOVE 和 UIDPLUS 的传统 IMAP4rev1 服务器，
	// 且目录中预先存在其他客户端标记了 \Deleted 的 UID=100。
	c, srv, cleanup := newMockIMAPExpungeServer(t, "IMAP4rev1", []uint32{100, 200, 300}, []uint32{100})
	defer cleanup()

	prov := NewIMAPProvider(AccountConfig{ID: "acct-legacy", Provider: ProviderIMAP}, AccountSecrets{Password: "pass"})
	var uidSet imap.UIDSet
	uidSet.AddNum(200)

	if err := prov.moveUIDLocked(c, uidSet, "Trash"); err != nil {
		t.Fatalf("无 MOVE/UIDPLUS 服务器移动邮件失败: %v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.copiedTo["Trash"]) != 1 || srv.copiedTo["Trash"][0] != 200 {
		t.Fatalf("期望 UID=200 已复制到 Trash，实际 %+v", srv.copiedTo)
	}
	if srv.presentUIDs[200] {
		t.Fatal("目标邮件 UID=200 应已从源目录清除")
	}
	if !srv.presentUIDs[100] || !srv.deletedFlags[100] {
		t.Fatalf("同目录其他客户端预先标记删除的 UID=100 必须完好保留且维持 \\Deleted 标记: present=%v deleted=%v", srv.presentUIDs[100], srv.deletedFlags[100])
	}
	if !srv.presentUIDs[300] || srv.deletedFlags[300] {
		t.Fatalf("正常邮件 UID=300 不应受影响: present=%v deleted=%v", srv.presentUIDs[300], srv.deletedFlags[300])
	}
}

func TestIMAPExpungeWithoutUIDPlusRefusesBlindExpungeWhenSearchFails(t *testing.T) {
	c, srv, cleanup := newMockIMAPExpungeServer(t, "IMAP4rev1", []uint32{100, 200}, []uint32{100})
	defer cleanup()

	srv.mu.Lock()
	srv.searchDeleted = func() ([]uint32, error) {
		return nil, errors.New("search unsupported")
	}
	srv.mu.Unlock()

	prov := NewIMAPProvider(AccountConfig{ID: "acct-nosearch", Provider: ProviderIMAP}, AccountSecrets{Password: "pass"})
	var uidSet imap.UIDSet
	uidSet.AddNum(200)

	err := prov.markAndExpungeUIDLocked(c, uidSet)
	if !errors.Is(err, ErrUIDExpungeUnsupported) {
		t.Fatalf("无法检索同目录已标删邮件时必须返回 ErrUIDExpungeUnsupported，实际 err=%v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if !srv.presentUIDs[100] || !srv.presentUIDs[200] {
		t.Fatalf("中止清除后两封邮件均必须完好保留: present=%+v", srv.presentUIDs)
	}
	if srv.deletedFlags[200] {
		t.Fatal("前置检查失败时不应给目标 UID=200 残留 \\Deleted 标记")
	}
	for _, cmd := range srv.commands {
		if strings.EqualFold(cmd, "EXPUNGE") {
			t.Fatalf("检索失败时绝不允许盲目下发整夹 EXPUNGE，命令序列=%v", srv.commands)
		}
	}
}

func TestIMAPExpungeWithUIDPlusUsesFastPath(t *testing.T) {
	c, srv, cleanup := newMockIMAPExpungeServer(t, "IMAP4rev1 UIDPLUS", []uint32{100, 200}, []uint32{100})
	defer cleanup()

	prov := NewIMAPProvider(AccountConfig{ID: "acct-uidplus", Provider: ProviderIMAP}, AccountSecrets{Password: "pass"})
	var uidSet imap.UIDSet
	uidSet.AddNum(200)

	if err := prov.markAndExpungeUIDLocked(c, uidSet); err != nil {
		t.Fatalf("支持 UIDPLUS 时定向清除失败: %v", err)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.presentUIDs[200] || !srv.presentUIDs[100] {
		t.Fatalf("期望仅清除 UID=200 且保留 UID=100，实际 present=%+v", srv.presentUIDs)
	}
	for _, cmd := range srv.commands {
		if strings.EqualFold(cmd, "EXPUNGE") || strings.HasPrefix(strings.ToUpper(cmd), "UID SEARCH") {
			t.Fatalf("支持 UIDPLUS 时应直接走 UID EXPUNGE 快路径，不应发 %q，命令序列=%v", cmd, srv.commands)
		}
	}
}
