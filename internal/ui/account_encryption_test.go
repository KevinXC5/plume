package ui

import (
	"testing"

	"github.com/KevinXC5/plume/internal/mail"
	myui "github.com/egoist/mygo/ui"
)

func TestAccountEncryptionForm(t *testing.T) {
	m := NewMailModel(nil, true)
	m.StartAddAccount(mail.ProviderIMAP)
	tt := myui.NewTester(func() { renderAccountServers(m, false) }, 640, 420)
	choose := func(protocol, label string) {
		t.Helper()
		for _, text := range []string{protocol + " 加密方式", label} {
			if err := tt.Click(text); err != nil {
				t.Fatalf("点击 %s 失败: %v", text, err)
			}
		}
		tt.Frame()
		assertZeroSignalViolations(t, tt)
	}
	check := func(imap, smtp string, in, out int, warn bool) {
		t.Helper()
		cfg, ok := m.accountFormConfig()
		if !ok || cfg.IMAPTLS != imap || cfg.SMTPTLS != smtp || cfg.IMAPPort != in || cfg.SMTPPort != out {
			t.Fatalf("表单配置错误: %+v", cfg)
		}
		if tt.HasText("密码和邮件内容可能被截获") != warn {
			t.Fatalf("风险提示不符合预期: %v", tt.Texts())
		}
	}
	check("tls", "tls", 993, 465, false)
	choose("SMTP", "不加密")
	check("tls", "none", 993, 25, true)
	choose("IMAP", "不加密")
	choose("SMTP", "STARTTLS")
	check("none", "starttls", 143, 587, true)
	choose("IMAP", "SSL/TLS")
	check("tls", "starttls", 993, 587, false)
	m.smtpPort.Set("2525")
	choose("SMTP", "SSL/TLS")
	check("tls", "tls", 993, 2525, false)
	m.smtpPort.Set("65536")
	if _, ok := m.accountFormConfig(); ok {
		t.Fatal("越界端口未拦截")
	}

	m.accounts.Set([]mail.AccountConfig{{ID: "test", Provider: mail.ProviderIMAP, IMAPTLS: "none", IMAPPort: 1143, SMTPTLS: "tls", SMTPPort: 587}})
	m.SelectManageAccount("test")
	tt.Frame()
	check("none", "starttls", 1143, 587, true)
	m.StartAddAccount(mail.ProviderICloud)
	tt.Frame()
	check("tls", "starttls", 993, 587, false)
	if tt.HasText("加密方式") {
		t.Fatal("预设邮箱不应显示自定义加密选项")
	}
	m.SelectAddProvider(mail.ProviderIMAP)
	tt.Frame()
	check("tls", "tls", 993, 465, false)
	assertZeroSignalViolations(t, tt)
}
