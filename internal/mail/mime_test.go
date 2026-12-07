package mail

import (
	"strings"
	"testing"
)

func TestParseAddressAndMIME(t *testing.T) {
	name, email := ParseAddress(`"Craft Studio" <team@craft.studio>`)
	if name != "Craft Studio" || email != "team@craft.studio" {
		t.Fatalf("unexpected parse result: %q <%s>", name, email)
	}

	raw := BuildRFC2822Message("Plume 测试", "sender@example.com", SendRequest{
		To:       []string{"alice@example.com"},
		Cc:       []string{"bob@example.com"},
		Subject:  "中文主题测试",
		BodyText: "你好，Plume 邮件正文。",
	})
	if !strings.Contains(string(raw), "MIME-Version: 1.0") {
		t.Fatalf("missing MIME header: %s", string(raw))
	}
	parsed := ParseMIMEBody(raw)
	if !strings.Contains(parsed.Text, "你好，Plume 邮件正文。") {
		t.Fatalf("unexpected decoded body: %q", parsed.Text)
	}
}

func TestPresetsAndHTMLSanitize(t *testing.T) {
	cfg := AccountConfig{Provider: Provider163, Email: "demo@163.com"}
	ApplyPreset(&cfg)
	if cfg.IMAPHost != "imap.163.com" || !cfg.RequireIMAPID {
		t.Fatalf("163 preset not applied: %+v", cfg)
	}

	clean := SanitizeHTML(`<div>Hello</div><script>alert(1)</script><a onclick="evil()">Link</a>`)
	if strings.Contains(clean, "<script") || strings.Contains(clean, "onclick") {
		t.Fatalf("unsafe html remained: %s", clean)
	}
	plain := HTMLToPlainText(`<h1>标题</h1><p>第一段</p><p>第二段</p>`)
	if !strings.Contains(plain, "标题") || !strings.Contains(plain, "第二段") {
		t.Fatalf("unexpected plain text: %q", plain)
	}
}
