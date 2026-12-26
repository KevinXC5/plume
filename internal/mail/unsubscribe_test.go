package mail

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectUnsubscribePriorityAndHTMLFallback(t *testing.T) {
	// 1. RFC 8058 One-Click 最高优先级
	u1 := DetectUnsubscribeFromContent(
		"<mailto:unsub@news.example.com?subject=unsubscribe>, <https://news.example.com/unsub/abc123>",
		"List-Unsubscribe=One-Click",
		`<a href="https://news.example.com/footer-unsub">Unsubscribe</a>`,
		"",
	)
	if u1.Method != UnsubscribeOneClick || u1.URL != "https://news.example.com/unsub/abc123" || u1.Source != "header" {
		t.Fatalf("应优先识别 RFC 8058 One-Click，实际=%+v", u1)
	}

	// 2. 无 One-Click 头但含 mailto: 时优先 mailto（可纯后台发信）
	u2 := DetectUnsubscribeFromContent(
		"<mailto:list-unsub@org.example.com?subject=Leave%20List>, <https://org.example.com/prefs>",
		"",
		"",
		"",
	)
	if u2.Method != UnsubscribeMailto || u2.Mailto != "list-unsub@org.example.com" || u2.MailtoSubject != "Leave List" || u2.FallbackURL != "https://org.example.com/prefs" {
		t.Fatalf("无 One-Click 时应优先识别 mailto，实际=%+v", u2)
	}

	// 3. 无邮件头时从 HTML 页脚精准提取中文退订链接，不误选隐私政策
	htmlBody := `<html><body>
		<p>本周精选内容推荐...</p>
		<footer>
			<a href="https://shop.example.com/privacy">隐私政策</a> |
			<a href="https://shop.example.com/resub">重新订阅</a> |
			<a href="https://shop.example.com/mail/unsub?uid=99">取消订阅</a>
		</footer>
	</body></html>`
	u3 := DetectUnsubscribeFromContent("", "", htmlBody, "")
	if u3.Method != UnsubscribeHTTP || u3.URL != "https://shop.example.com/mail/unsub?uid=99" || u3.Source != "body" {
		t.Fatalf("应从 HTML 页脚提取取消订阅链接，实际=%+v", u3)
	}

	// 4. 英文 Click here + URL 含 unsubscribe
	htmlEn := `<div><p>Don't want these emails? <a href="https://digest.example.com/opt-out?t=xyz">Click here</a>.</p></div>`
	u4 := DetectUnsubscribeFromContent("", "", htmlEn, "")
	if u4.Method != UnsubscribeHTTP || u4.URL != "https://digest.example.com/opt-out?t=xyz" {
		t.Fatalf("应识别英文 Click here 退订链接，实际=%+v", u4)
	}

	// 5. 普通个人邮件不应识别出退订入口
	u5 := DetectUnsubscribeFromContent("", "", `<p>明早 10 点开会，参考文档：<a href="https://docs.example.com/plan">项目计划</a></p>`, "")
	if u5.Available() {
		t.Fatalf("普通工作邮件不应识别出退订入口，实际=%+v", u5)
	}

	// 6. SSRF 校验必须拦截本机与内网地址
	for _, bad := range []string{
		"http://news.example.com/unsub",
		"https://127.0.0.1/unsub",
		"https://localhost/unsub",
		"https://192.168.1.1/unsub",
		"https://10.0.0.5/unsub",
		"javascript:alert(1)",
	} {
		if _, err := ValidateUnsubscribeURL(bad); err == nil {
			t.Fatalf("不安全的退订地址 %q 应被拦截", bad)
		}
	}
}

func TestParseMIMEBodyExtractsListUnsubscribeHeaders(t *testing.T) {
	raw := []byte(
		"From: Weekly Digest <digest@example.com>\r\n" +
			"Subject: Weekly Tech News\r\n" +
			"List-Unsubscribe: <https://digest.example.com/oneclick?id=42>, <mailto:unsub@digest.example.com>\r\n" +
			"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
			"Hello subscribers!\r\n",
	)
	parsed := ParseMIMEBody(raw)
	if !strings.Contains(parsed.ListUnsubscribe, "https://digest.example.com/oneclick?id=42") {
		t.Fatalf("ParseMIMEBody 未解析 List-Unsubscribe 头，实际=%q", parsed.ListUnsubscribe)
	}
	if parsed.ListUnsubscribePost != "List-Unsubscribe=One-Click" {
		t.Fatalf("ParseMIMEBody 未解析 List-Unsubscribe-Post 头，实际=%q", parsed.ListUnsubscribePost)
	}
}

func TestUnsubscribeExecutionModes(t *testing.T) {
	prevAllow := allowLoopbackUnsubscribeForTest
	allowLoopbackUnsubscribeForTest = true
	defer func() { allowLoopbackUnsubscribeForTest = prevAllow }()

	var gotMethod, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oneclick":
			gotMethod = r.Method
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		case "/direct-done":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html><body><h1>您已成功退订本邮件列表</h1></body></html>"))
		case "/needs-confirm":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html><body><form method="post"><button type="submit">确认退订</button></form></body></html>`))
		case "/needs-login":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html><body><p>请先登录</p><input type="password" name="pwd"></body></html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var eng *Engine

	// 1. RFC 8058 POST One-Click
	res1 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m1"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    srv.URL + "/oneclick",
	})
	if res1.Status != UnsubscribeStatusDone || gotMethod != http.MethodPost || gotBody != "List-Unsubscribe=One-Click" {
		t.Fatalf("One-Click 退订失败: res=%+v method=%q body=%q", res1, gotMethod, gotBody)
	}

	// 2. 直接确认退订的 GET 页面
	res2 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m2"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    srv.URL + "/direct-done",
	})
	if res2.Status != UnsubscribeStatusDone {
		t.Fatalf("确认退订页面应返回 Done，实际=%+v", res2)
	}

	// 3. 带确认表单的页面应诚实返回 NeedsBrowser
	res3 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m3"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    srv.URL + "/needs-confirm",
	})
	if res3.Status != UnsubscribeStatusNeedsBrowser || res3.BrowserURL != srv.URL+"/needs-confirm" {
		t.Fatalf("带二次确认表单页面应返回 NeedsBrowser，实际=%+v", res3)
	}

	// 4. 带密码登录框的页面应返回 NeedsBrowser
	res4 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m4"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    srv.URL + "/needs-login",
	})
	if res4.Status != UnsubscribeStatusNeedsBrowser {
		t.Fatalf("需要登录页面应返回 NeedsBrowser，实际=%+v", res4)
	}
}
