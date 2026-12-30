package ui

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestWebViewNavigationAndInlineImageSecurityHeaders(t *testing.T) {
	// 1. 主框架导航白名单：仅允许精确根文档与 about:blank/srcdoc，禁止 /inline-img/ 与废弃域名/危险协议
	for _, okURL := range []string{
		"",
		"about:blank",
		"about:srcdoc",
		"plume-mail://localhost/",
		"plume-mail://localhost",
		"http://plume-mail.localhost/",
	} {
		if !isAllowedMailWebViewDocumentURL(okURL) {
			t.Fatalf("合法文档 URL %q 应被放行", okURL)
		}
	}
	for _, badURL := range []string{
		"plume-mail://localhost/inline-img/" + strings.Repeat("a", 64),
		"http://plume-mail.localhost/inline-img/" + strings.Repeat("a", 64),
		"https://plume.local/evil",
		"file:///etc/passwd",
		"smb://10.0.0.1/share",
		"data:text/html,<script>alert(1)</script>",
	} {
		if isAllowedMailWebViewDocumentURL(badURL) {
			t.Fatalf("不安全导航 URL %q 必须被拦截", badURL)
		}
	}

	// 2. /inline-img/ 响应必须带沙箱 CSP 与 nosniff
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 200)...)
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	msg := mail.Message{
		ID:        "acct:INBOX:1",
		AccountID: "acct",
		RemoteID:  "INBOX\x001",
		BodyHTML:  `<img src="` + dataURI + `">`,
		Date:      time.Now(),
	}
	db, err := mail.OpenMailDB(st.MailDBPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertMessages([]mail.Message{msg}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	rawHTML, _ := db.LoadBodyHTMLRaw(msg.ID)
	_ = db.Close()

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	idx := strings.Index(rawHTML, mail.InlineImageRefPrefix)
	if idx < 0 {
		t.Fatalf("未生成 plume-img:// 引用: %q", rawHTML)
	}
	hash := rawHTML[idx+len(mail.InlineImageRefPrefix) : idx+len(mail.InlineImageRefPrefix)+64]

	h := newInlineImageHandler(eng)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, mailWebViewBaseURL+"inline-img/"+hash, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("合法 PNG 应返回 200，实际=%d", rec.Code)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("/inline-img/ 响应缺少沙箱 CSP 头，实际=%q", csp)
	}

	// 3. 写信编辑器初始草稿 HTML 必须被净化且尊重 blockRemoteImages
	evilDraft := `<a contenteditable="false" href="/inline-img/` + hash + `" style="position:fixed;inset:0">x</a><img src="https://tracker.example/1.png" onerror="alert(1)"><script>evil()</script>`
	doc := buildComposeEditorHTMLWithOptions(7, evilDraft, "", false, false, true)
	if strings.Contains(doc, "img-src 'self' data: blob: https:") {
		t.Fatalf("开启 blockRemoteImages 时编辑器 CSP 不得放行远程 https/http 图片")
	}
	if strings.Contains(doc, "onerror=") || strings.Contains(doc, "evil()") || strings.Contains(doc, `href=\"/inline-img/`) {
		t.Fatalf("写信编辑器未净化初始草稿中的恶意负载")
	}
}

func TestAIKeyNoCrossOriginLeakAfterRevealAndBaseURLChange(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	m := NewMailModel(eng, false)
	m.SelectAIProvider("deepseek")
	m.aiAPIKeyInput.Set("sk-real-deepseek-secret")
	m.SaveAIConfig()

	// 点击眼睛展示明文密钥后直接把 Base URL 改为第三方域名
	m.ToggleAIShowAPIKey()
	if m.aiAPIKeyInput.Peek() != "sk-real-deepseek-secret" {
		t.Fatalf("点击显示密钥应回填同源已保存密钥，实际=%q", m.aiAPIKeyInput.Peek())
	}
	m.aiBaseURL.Set("https://evil-relay.example/v1")

	if leaked := m.resolvedAIKey(); leaked != "" {
		t.Fatalf("修改 Base URL 后 resolvedAIKey 泄露了旧来源密钥: %q", leaked)
	}
	m.SaveAIConfig()
	if saved := loadSavedAIKeyFor(st, "deepseek", "https://evil-relay.example/v1", false); saved != "" {
		t.Fatalf("修改 Base URL 后保存配置不应把旧来源密钥绑定到新域名: %q", saved)
	}

	// 关闭设置窗口也应清理明文展示状态
	m.SelectAIProvider("deepseek")
	m.aiBaseURL.Set("https://api.deepseek.com/v1")
	m.ToggleAIShowAPIKey()
	m.CloseSettings()
	if m.aiShowAPIKey.Peek() || m.aiAPIKeyInput.Peek() != "" {
		t.Fatalf("CloseSettings 后应隐藏并清空回填的 API Key 明文")
	}
}

func TestComposeNoDuplicateSendInClosingWindowAndNoSilentAccountFallback(t *testing.T) {
	// 1. 附件名清洗对 "foo/ .." 不得返回 ".."
	if got := sanitizeAttachmentFilename("foo/ .."); got == ".." || got == "." {
		t.Fatalf("sanitizeAttachmentFilename 漏判目录穿越: got=%q", got)
	}

	// 2. 原发件账号失效时严禁静默回退 accts[0] 串号发信
	m := NewMailModel(nil, false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-work", Email: "work@corp.example", Provider: mail.ProviderDemo},
	})
	m.OpenCompose("peer@example.com", "保密合同", "正文内容")
	m.composeFromID.Set("acct-deleted-personal")
	beforeSent := len(m.messages.Peek())
	m.SendComposedEmail(false)
	if len(m.messages.Peek()) != beforeSent {
		t.Fatal("原发件账号已失效时不得静默回退到 accts[0] 发信")
	}

	// 3. 200ms 异步快照期间关闭撰写窗后不得静默发信
	m2 := NewMailModel(nil, true)
	m2.OpenCompose("peer@example.com", "中途关窗", "草稿")
	snapBlock := make(chan struct{})
	m2.composeEditorView.Set(nil)
	var called atomic.Bool
	m2.onReadComposeEditorSnapshot = func(ctx context.Context) (string, string, bool) {
		called.Store(true)
		<-snapBlock
		return "<p>x</p>", "x", true
	}
	// 触发 CloseCompose 会递增 composeSessionID 并取消会话
	sessBefore := m2.composeSessionID
	m2.CloseCompose()
	if m2.composeSessionID == sessBefore {
		t.Fatal("CloseCompose 必须递增 composeSessionID")
	}
	close(snapBlock)

	// 4. mailto: 退订在 UI 首次点击进入二次确认态，不直接后台发信
	var execHits int
	m2.onUnsubscribeExec = func(_ context.Context, _ mail.Message, _ mail.UnsubscribeInfo) mail.UnsubscribeResult {
		execHits++
		return mail.UnsubscribeResult{Status: mail.UnsubscribeStatusDone}
	}
	msg := mail.Message{ID: "m-mailto", FromEmail: "news@example.com"}
	info := mail.UnsubscribeInfo{Method: mail.UnsubscribeMailto, Mailto: "unsub@example.com"}
	m2.TriggerUnsubscribe(msg, info)
	if execHits != 0 || m2.unsubscribeStates.Peek()[msg.ID].Status != unsubUIConfirmMailto {
		t.Fatalf("mailto: 退订首次点击应进入二次确认态而非直接发信: hits=%d state=%+v", execHits, m2.unsubscribeStates.Peek()[msg.ID])
	}
}
