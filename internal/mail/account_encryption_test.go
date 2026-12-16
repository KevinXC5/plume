package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestAccountEncryptionDefaults(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		in, out int
	}{
		{"tls", 993, 465}, {"starttls", 143, 587}, {"none", 143, 25},
	} {
		cfg := AccountConfig{Provider: ProviderIMAP, IMAPTLS: tc.mode, SMTPTLS: tc.mode}
		ApplyPreset(&cfg)
		if cfg.IMAPPort != tc.in || cfg.SMTPPort != tc.out {
			t.Fatalf("默认端口错误: %+v", cfg)
		}
	}
	for _, cfg := range []AccountConfig{
		{Provider: ProviderIMAP, IMAPPort: 143, SMTPPort: 25},
		{Provider: ProviderIMAP, IMAPTLS: "unknown", SMTPTLS: "unknown"},
		{Provider: ProviderGmail, IMAPTLS: "none", SMTPTLS: "none"},
	} {
		ApplyPreset(&cfg)
		if cfg.IMAPTLS != "tls" || cfg.SMTPTLS != "tls" {
			t.Fatalf("不应降级加密: %+v", cfg)
		}
	}
	for _, mode := range []string{"tls", "starttls", "none"} {
		cfg := AccountConfig{Provider: ProviderIMAP, IMAPTLS: mode, SMTPTLS: mode, SMTPPort: 587, SMTPModeSet: true}
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var restored AccountConfig
		if err = json.Unmarshal(data, &restored); err != nil {
			t.Fatal(err)
		}
		ApplyPreset(&restored)
		if restored.SMTPTLS != mode || restored.IMAPTLS != mode || restored.SMTPPort != 587 {
			t.Fatalf("显式配置被端口覆盖: %+v", restored)
		}
	}
}

// 仅绑定回环地址，用脚本模拟单次协议会话，避免连接真实邮局。
func localMailServer(t *testing.T, serve func(*textproto.Conn) error) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(4 * time.Second))
		done <- serve(textproto.NewConn(c))
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		if err := <-done; err != nil {
			t.Errorf("模拟服务器: %v", err)
		}
	})
	return ln.Addr().(*net.TCPAddr).Port
}

func TestCustomAccountPlainConnection(t *testing.T) {
	imapPort := localMailServer(t, func(c *textproto.Conn) error {
		c.PrintfLine("* OK [CAPABILITY IMAP4rev1] ready")
		for {
			line, err := c.ReadLine()
			if err != nil {
				return err
			}
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return fmt.Errorf("缺少 IMAP 命令")
			}
			switch fields[1] {
			case "LOGIN", "CAPABILITY":
				c.PrintfLine("* CAPABILITY IMAP4rev1")
			case "EXAMINE":
				c.PrintfLine("* 0 EXISTS")
				return c.PrintfLine("%s OK [READ-ONLY] done", fields[0])
			default:
				return fmt.Errorf("意外 IMAP 命令 %s", fields[1])
			}
			c.PrintfLine("%s OK done", fields[0])
		}
	})
	smtpPort := localSMTPServer(t, false)
	cfg := AccountConfig{Provider: ProviderIMAP, Email: "test@example.com", IMAPHost: "127.0.0.1", IMAPPort: imapPort, IMAPTLS: "none", SMTPHost: "127.0.0.1", SMTPPort: smtpPort, SMTPTLS: "none"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := (&Engine{}).TestAccountConnection(ctx, cfg, "demo"); err != nil {
		t.Fatal(err)
	}
}

func TestSMTPRejectsStartTLSWithoutDowngrade(t *testing.T) {
	port := localMailServer(t, func(c *textproto.Conn) error {
		c.PrintfLine("220 mail.example.com ready")
		if _, err := c.ReadLine(); err != nil {
			return err
		}
		c.PrintfLine("250-STARTTLS\r\n250 AUTH PLAIN")
		if line, err := c.ReadLine(); err != nil || line != "STARTTLS" {
			return fmt.Errorf("未先请求 STARTTLS")
		}
		c.PrintfLine("454 TLS unavailable")
		if _, err := c.ReadLine(); err == nil {
			return fmt.Errorf("握手失败后仍发送了命令")
		}
		return nil
	})
	cfg := AccountConfig{Provider: ProviderIMAP, Email: "test@example.com", SMTPHost: "127.0.0.1", SMTPPort: port, SMTPTLS: "starttls"}
	p := NewIMAPProvider(cfg, AccountSecrets{Password: "demo"})
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.testSMTP(ctx); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("未报告握手错误: %v", err)
	}
}

// 测试连接应在认证后退出，发信应完整提交一封邮件到本地模拟服务器。
func localSMTPServer(t *testing.T, send bool) int {
	t.Helper()
	return localMailServer(t, func(c *textproto.Conn) error {
		c.PrintfLine("220 mail.example.com ready")
		auth := "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00test@example.com\x00demo"))
		type step struct{ want, reply string }
		steps := []step{
			{"EHLO localhost", "250-mail.example.com\r\n250 AUTH PLAIN"},
			{auth, "235 OK"},
		}
		if send {
			steps = append(steps,
				step{"MAIL FROM:<test@example.com>", "250 OK"},
				step{"RCPT TO:<peer@example.com>", "250 OK"},
				step{"DATA", "354 Send message"},
			)
		}
		steps = append(steps, step{"QUIT", "221 Bye"})
		for _, step := range steps {
			line, err := c.ReadLine()
			if err != nil {
				return err
			}
			if line != step.want {
				return fmt.Errorf("SMTP %s 请求不符合预期", strings.Fields(step.want)[0])
			}
			c.PrintfLine("%s", step.reply)
			if line == "DATA" {
				msg, err := c.ReadDotBytes()
				if err != nil || !strings.Contains(string(msg), "peer@example.com") {
					return fmt.Errorf("未收到完整邮件: %v", err)
				}
				c.PrintfLine("250 OK")
			}
		}
		return nil
	})
}

func TestCustomAccountPlainSend(t *testing.T) {
	cfg := AccountConfig{Provider: ProviderIMAP, Email: "test@example.com", SMTPHost: "127.0.0.1", SMTPPort: localSMTPServer(t, true), SMTPTLS: "none"}
	p := NewIMAPProvider(cfg, AccountSecrets{Password: "demo"})
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := p.Send(ctx, SendRequest{To: []string{"peer@example.com"}, Subject: "测试", BodyText: "仅投递到本地模拟服务器"})
	if err != nil {
		t.Fatal(err)
	}
}
