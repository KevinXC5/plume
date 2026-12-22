package ui

import (
	"bufio"
	"context"
	"encoding/base64"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func startFakeOutlookIMAPForUI(t *testing.T, expectedUser, expectedToken string) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				select {
				case <-done:
					return
				default:
					return
				}
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.WriteString(c, "* OK [CAPABILITY IMAP4rev1 AUTH=XOAUTH2] Fake Outlook ready\r\n")
				br := bufio.NewReader(c)
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					parts := strings.SplitN(line, " ", 3)
					if len(parts) < 2 {
						continue
					}
					tag, cmd := parts[0], strings.ToUpper(parts[1])
					args := ""
					if len(parts) == 3 {
						args = parts[2]
					}
					switch cmd {
					case "AUTHENTICATE":
						fields := strings.Fields(args)
						rawB64 := ""
						if len(fields) >= 2 {
							rawB64 = fields[1]
						} else {
							_, _ = io.WriteString(c, "+ \r\n")
							respLine, _ := br.ReadString('\n')
							rawB64 = strings.TrimSpace(respLine)
						}
						decoded, _ := base64.StdEncoding.DecodeString(rawB64)
						want := "user=" + expectedUser + "\x01auth=Bearer " + expectedToken + "\x01\x01"
						if string(decoded) == want {
							_, _ = io.WriteString(c, tag+" OK AUTHENTICATE completed\r\n")
						} else {
							_, _ = io.WriteString(c, "+ eyJzdGF0dXMiOiI0MDEifQ==\r\n")
							_, _ = br.ReadString('\n')
							_, _ = io.WriteString(c, tag+" NO AUTHENTICATE failed\r\n")
						}
					case "EXAMINE", "SELECT":
						_, _ = io.WriteString(c, "* 0 EXISTS\r\n* 0 RECENT\r\n* OK [UIDVALIDITY 1]\r\n"+tag+" OK [READ-ONLY] SELECT completed\r\n")
					case "LIST":
						_, _ = io.WriteString(c, "* LIST () \"/\" \"INBOX\"\r\n"+tag+" OK LIST completed\r\n")
					case "LOGOUT":
						_, _ = io.WriteString(c, "* BYE\r\n"+tag+" OK LOGOUT\r\n")
						return
					default:
						_, _ = io.WriteString(c, tag+" OK\r\n")
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() {
		close(done)
		_ = ln.Close()
	}
}

func TestOutlookOAuthAddAndEditUIZeroViolations(t *testing.T) {
	t.Setenv("PLUME_OUTLOOK_CLIENT_ID", "")
	t.Setenv("PLUME_OUTLOOK_TENANT", "")

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	m := NewMailModel(eng, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(350 * time.Millisecond)

	// 1. 打开账号管理弹窗并切换到 Outlook 卡片
	m.OpenAddAccount()
	tt.Advance(300 * time.Millisecond)
	m.SelectAddProvider(mail.ProviderOutlook)
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText("使用微软账号登录") {
		t.Fatalf("切换到 Outlook 后应展示「使用微软账号登录」按钮，当前文本: %v", tt.Texts())
	}
	if tt.HasText("授权码 / 密码") {
		t.Fatal("Outlook OAuth 页面不应展示密码输入框")
	}

	// 2. 展开免费 4 步指引与高级选项，验证零信号违规
	if err := tt.Click("如何获取（免费 4 步）"); err != nil {
		t.Fatalf("点击展开指引失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("复制地址") {
		t.Fatal("展开指引后应展示「复制地址」按钮")
	}
	if err := tt.Click("高级选项（自定义租户、预设账号提示与服务器参数）"); err != nil {
		t.Fatalf("点击展开高级选项失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("租户（默认 common）") {
		t.Fatal("展开高级选项后应展示租户输入框")
	}

	// 3. 未填 Client ID 直接点击登录应给出清晰错误提示
	m.StartMicrosoftOAuthLogin()
	tt.Advance(200 * time.Millisecond)
	if !strings.Contains(m.imapError.Peek(), "Client ID") {
		t.Fatalf("未填 Client ID 应提示填写，实际=%q", m.imapError.Peek())
	}

	// 4. 注入模拟 OAuth 返回 + 本地回环已添加 Outlook 账号，验证编辑态切换为 OAuth 授权卡且支持重新授权 UI
	port, closeIMAP := startFakeOutlookIMAPForUI(t, "user@outlook.com", "tok-live-1")
	defer closeIMAP()

	// 先在引擎内写入一个已授权的 Outlook 账号以校验编辑面板渲染（不走公网）
	acct, err := eng.AddOAuthAccount(context.Background(), mail.AccountConfig{
		Provider: mail.ProviderIMAP,
		Email:    "user@outlook.com",
		Label:    "Outlook",
		IMAPHost: "127.0.0.1",
		IMAPPort: port,
		IMAPTLS:  mail.EncryptionNone,
	}, mail.AccountSecrets{
		AccessToken:  "tok-live-1",
		RefreshToken: "ref-live-1",
		TokenExpiry:  time.Now().Add(time.Hour),
		ClientID:     "demo-client-id-123",
		TenantID:     "common",
	})
	if err != nil {
		t.Fatalf("预设 OAuth 账号失败: %v", err)
	}
	// 将内存列表中的 Provider 标记为 ProviderOutlook 以验证编辑态 UI 展示
	acct.Provider = mail.ProviderOutlook
	m.accounts.Set([]mail.AccountConfig{acct})
	m.isDemoMode.Set(false)
	m.SelectManageAccount(acct.ID)
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText("重新授权登录") {
		t.Fatalf("编辑 Outlook 账号时应显示「重新授权登录」按钮，当前文本: %v", tt.Texts())
	}
	if tt.HasText("授权码 / 密码") {
		t.Fatal("编辑 Outlook 账号时不应显示密码输入框")
	}
	if m.oauthClientID.Peek() != "demo-client-id-123" {
		t.Fatalf("编辑 Outlook 账号应回填已保存的 Client ID，实际=%q", m.oauthClientID.Peek())
	}

	// 5. 顺带验证通过 onAuthorizeMicrosoft 钩子写入本地加密复用的 Client ID
	m.StartAddAccount(mail.ProviderOutlook)
	tt.Advance(200 * time.Millisecond)
	m.oauthClientID.Set("saved-client-id-999")
	m.onAuthorizeMicrosoft = func(ctx context.Context, req mail.MicrosoftAuthRequest) (*mail.MicrosoftAuthResult, error) {
		return nil, context.Canceled
	}
	m.StartMicrosoftOAuthLogin()
	tt.Advance(200 * time.Millisecond)
	gotID, _ := st.LoadMicrosoftOAuthClient()
	if gotID != "saved-client-id-999" {
		t.Fatalf("首次填写的 Client ID 应自动加密持久化到保险箱供复用，实际=%q", gotID)
	}

	m.CloseManageAccounts()
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

func TestOutlookOAuthVisualPreview(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_OUTLOOK_PREVIEW_DIR"))
	if outDir == "" {
		t.Skip("设置 PLUME_OUTLOOK_PREVIEW_DIR 以导出 Outlook UI 视觉走查截图")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	save := func(tt *myui.Tester, name string) {
		t.Helper()
		tt.Advance(400 * time.Millisecond)
		img := tt.Image()
		if img == nil {
			t.Fatalf("渲染 %s 失败", name)
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		assertZeroSignalViolations(t, tt)
	}

	// 1. 浅色添加向导（默认态 + 展开 4 步指引）
	mLight := NewMailModel(nil, true)
	mLight.darkMode.Set(false)
	mLight.OpenAddAccount()
	mLight.SelectAddProvider(mail.ProviderOutlook)
	ttLight := myui.NewTester(BuildAppView(mLight), 1320, 860)
	ttLight.SetScale(2)
	ttLight.SetDark(false)
	save(ttLight, "outlook-add-light.png")

	mLight.oauthGuideOpen.Set(true)
	save(ttLight, "outlook-add-guide-light.png")

	// 2. 深色编辑态（OAuth2 授权状态 + 重新授权登录）
	mDark := NewMailModel(nil, true)
	mDark.darkMode.Set(true)
	mDark.isDemoMode.Set(false)
	mDark.accounts.Set([]mail.AccountConfig{{
		ID:          "demo-outlook",
		Provider:    mail.ProviderOutlook,
		Email:       "alex@outlook.com",
		DisplayName: "Alex",
		Label:       "Outlook",
		ColorHex:    "#0078D4",
		IsDefault:   true,
	}})
	mDark.SelectManageAccount("demo-outlook")
	mDark.oauthStatusText.Set("已通过 Microsoft OAuth2 授权 · 令牌加密存于本地保险箱并自动刷新")
	mDark.manageAccountsOpen.Set(true)
	ttDark := myui.NewTester(BuildAppView(mDark), 1320, 860)
	ttDark.SetScale(2)
	ttDark.SetDark(true)
	save(ttDark, "outlook-edit-dark.png")
}
