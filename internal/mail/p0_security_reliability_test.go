package mail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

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
	if found.FolderRole != RoleDrafts || found.BodyText != "第一版草稿正文" || len(found.Attachments) != 1 || found.Attachments[0].Filename != "spec.pdf" {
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
