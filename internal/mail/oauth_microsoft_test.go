package mail

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/store"
)

func buildTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return hdr + "." + payload + ".sig"
}

func TestAuthorizeMicrosoftPKCELoopbackAndSMTPSelection(t *testing.T) {
	origBase := microsoftOAuthBaseURL
	origNet := netcfg.Get()
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	t.Cleanup(func() {
		microsoftOAuthBaseURL = origBase
		netcfg.Set(origNet)
	})

	var (
		gotChallenge   string
		gotRedirectURI string
		gotVerifier    string
		gotCode        string
		gotScope       string
	)

	idTok := buildTestJWT(t, map[string]any{
		"email":              "alice@outlook.com",
		"preferred_username": "alice@outlook.com",
		"name":               "Alice Chen",
		"tid":                MicrosoftConsumerTenantID,
	})

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/common/oauth2/v2.0/token" {
			t.Errorf("unexpected token path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		vals, _ := url.ParseQuery(string(body))
		gotVerifier = vals.Get("code_verifier")
		gotCode = vals.Get("code")
		gotScope = vals.Get("scope")
		if vals.Get("grant_type") != "authorization_code" {
			t.Errorf("unexpected grant_type: %q", vals.Get("grant_type"))
		}
		if vals.Get("redirect_uri") != gotRedirectURI {
			t.Errorf("redirect_uri mismatch: got=%q want=%q", vals.Get("redirect_uri"), gotRedirectURI)
		}
		sum := sha256.Sum256([]byte(gotVerifier))
		calcChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if calcChallenge != gotChallenge {
			t.Errorf("PKCE challenge mismatch: calc=%q want=%q", calcChallenge, gotChallenge)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type":    "Bearer",
			"expires_in":    3600,
			"access_token":  "ms-access-token-1",
			"refresh_token": "ms-refresh-token-1",
			"id_token":      idTok,
		})
	}))
	defer tokenSrv.Close()
	microsoftOAuthBaseURL = tokenSrv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := AuthorizeMicrosoft(ctx, MicrosoftAuthRequest{
		ClientID:  "11111111-2222-3333-4444-555555555555",
		TenantID:  "",
		LoginHint: "alice@outlook.com",
		OpenBrowser: func(authURL string) error {
			u, err := url.Parse(authURL)
			if err != nil {
				return err
			}
			q := u.Query()
			gotChallenge = q.Get("code_challenge")
			gotRedirectURI = q.Get("redirect_uri")
			if q.Get("code_challenge_method") != "S256" {
				return fmt.Errorf("missing S256 method: %q", q.Get("code_challenge_method"))
			}
			if !strings.HasPrefix(gotRedirectURI, "http://localhost:") || strings.HasSuffix(gotRedirectURI, "/") {
				return fmt.Errorf("redirect_uri 格式不符合 Entra http://localhost 规则: %q", gotRedirectURI)
			}
			if q.Get("login_hint") != "alice@outlook.com" {
				return fmt.Errorf("login_hint 丢失: %q", q.Get("login_hint"))
			}
			go func() {
				// 顺便模拟浏览器附带请求 /favicon.ico，确保不干扰回调结果
				if resp, err := http.Get(gotRedirectURI + "/favicon.ico"); err == nil {
					_ = resp.Body.Close()
				}
				cbURL := gotRedirectURI + "?code=auth-code-xyz&state=" + url.QueryEscape(q.Get("state"))
				if resp, err := http.Get(cbURL); err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("AuthorizeMicrosoft failed: %v", err)
	}
	if gotCode != "auth-code-xyz" {
		t.Fatalf("unexpected auth code: %q", gotCode)
	}
	if !strings.Contains(gotScope, "IMAP.AccessAsUser.All") || !strings.Contains(gotScope, "SMTP.Send") {
		t.Fatalf("scope 缺少 IMAP/SMTP 权限: %q", gotScope)
	}
	if res.Email != "alice@outlook.com" || res.DisplayName != "Alice Chen" {
		t.Fatalf("id_token 解析异常: %+v", res)
	}
	if res.Secrets.AccessToken != "ms-access-token-1" || res.Secrets.RefreshToken != "ms-refresh-token-1" {
		t.Fatalf("令牌保存异常: %+v", res.Secrets)
	}
	if got := DefaultOutlookSMTPHost(res.Email, res.TokenTenantID); got != "smtp-mail.outlook.com" {
		t.Fatalf("个人版 SMTP 推荐异常: got=%q", got)
	}
	if got := DefaultOutlookSMTPHost("bob@contoso.com", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"); got != "smtp.office365.com" {
		t.Fatalf("Microsoft 365 组织账号 SMTP 推荐异常: got=%q", got)
	}
}

func TestAuthorizeMicrosoftStateMismatchAndFriendlyErrors(t *testing.T) {
	origNet := netcfg.Get()
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	t.Cleanup(func() { netcfg.Set(origNet) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := AuthorizeMicrosoft(ctx, MicrosoftAuthRequest{
		ClientID: "test-client-id",
		OpenBrowser: func(authURL string) error {
			u, _ := url.Parse(authURL)
			redir := u.Query().Get("redirect_uri")
			go func() {
				resp, _ := http.Get(redir + "?code=abc&state=tampered-state")
				if resp != nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("state 不匹配应被拦截，实际 err=%v", err)
	}

	if err := formatMicrosoftOAuthError("access_denied", "user cancelled"); !strings.Contains(err.Error(), "取消") {
		t.Fatalf("access_denied 错误提示不友好: %v", err)
	}
	if err := formatMicrosoftOAuthError("invalid_request", "AADSTS50011: The redirect URI does not match"); !strings.Contains(err.Error(), "http://localhost") {
		t.Fatalf("AADSTS50011 提示应包含 http://localhost: %v", err)
	}
	if err := formatMicrosoftOAuthError("invalid_grant", "AADSTS70008: expired"); !errors.Is(err, ErrOAuthReauthRequired) {
		t.Fatalf("invalid_grant 应映射为 ErrOAuthReauthRequired: %v", err)
	}
}

func TestRefreshMicrosoftTokenUsesConfiguredProxy(t *testing.T) {
	origBase := microsoftOAuthBaseURL
	origNet := netcfg.Get()
	t.Cleanup(func() {
		microsoftOAuthBaseURL = origBase
		netcfg.Set(origNet)
	})

	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type":    "Bearer",
			"expires_in":    3600,
			"access_token":  "proxied-access-token-2",
			"refresh_token": "proxied-refresh-token-2",
		})
	}))
	defer proxySrv.Close()

	// 使用非回环域名触发自定义 HTTP 代理，由本地 mock HTTP 代理直接拦截并应答
	microsoftOAuthBaseURL = "http://mock-ms-login.example.test"
	netcfg.Set(netcfg.ProxyConfig{
		Mode:           netcfg.ModeCustom,
		Address:        proxySrv.URL,
		BypassDomestic: false,
	})

	updated, err := RefreshMicrosoftToken(context.Background(), AccountSecrets{
		ClientID:     "client-123",
		TenantID:     "common",
		RefreshToken: "old-refresh-token",
	})
	if err != nil {
		t.Fatalf("RefreshMicrosoftToken via proxy failed: %v", err)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("期望令牌刷新请求走项目自定义代理 1 次，实际=%d", proxyHits.Load())
	}
	if updated.AccessToken != "proxied-access-token-2" || updated.RefreshToken != "proxied-refresh-token-2" {
		t.Fatalf("刷新结果异常: %+v", updated)
	}
	if updated.TokenExpiry.Before(time.Now().Add(30 * time.Minute)) {
		t.Fatalf("刷新后的 TokenExpiry 异常: %v", updated.TokenExpiry)
	}
}

func TestXOAuth2SASLAndSMTPAuth(t *testing.T) {
	sc := newXOAuth2SASLClient("user@outlook.com", "tok123")
	mech, ir, err := sc.Start()
	if err != nil || mech != "XOAUTH2" {
		t.Fatalf("SASL Start 失败: mech=%q err=%v", mech, err)
	}
	wantIR := "user=user@outlook.com\x01auth=Bearer tok123\x01\x01"
	if string(ir) != wantIR {
		t.Fatalf("XOAUTH2 载荷不对: got=%q want=%q", string(ir), wantIR)
	}
	nextResp, err := sc.Next([]byte(`{"status":"401"}`))
	if err != nil || len(nextResp) != 0 {
		t.Fatalf("SASL Next 面对错误质询应返回空字节切片，实际 resp=%q err=%v", string(nextResp), err)
	}

	smtpAuth := newXOAuth2SMTPAuth("smtp-mail.outlook.com", "user@outlook.com", "tok123")
	if _, _, err := smtpAuth.Start(&smtp.ServerInfo{Name: "smtp-mail.outlook.com", TLS: false, Auth: []string{"XOAUTH2"}}); err == nil {
		t.Fatal("未加密 SMTP 连接必须拒绝发送 OAuth2 令牌")
	}
	mech, ir, err = smtpAuth.Start(&smtp.ServerInfo{Name: "smtp-mail.outlook.com", TLS: true, Auth: []string{"LOGIN", "XOAUTH2"}})
	if err != nil || mech != "XOAUTH2" || string(ir) != wantIR {
		t.Fatalf("SMTP XOAUTH2 Start 异常: mech=%q ir=%q err=%v", mech, string(ir), err)
	}
	resp, err := smtpAuth.Next([]byte("error"), true)
	if err != nil || len(resp) != 0 {
		t.Fatalf("SMTP XOAUTH2 Next 异常: resp=%q err=%v", string(resp), err)
	}
}

// startFakeXOAuth2IMAPServer 启动本地明文模拟 IMAP 服务器，仅接受 validToken 的 AUTHENTICATE XOAUTH2 登录。
func startFakeXOAuth2IMAPServer(t *testing.T, expectedUser, validToken string) (host string, port int, authAttempts *atomic.Int32, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	var wg sync.WaitGroup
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
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				_, _ = io.WriteString(c, "* OK [CAPABILITY IMAP4rev1 AUTH=XOAUTH2] Fake Outlook IMAP ready\r\n")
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
					tag := parts[0]
					cmd := strings.ToUpper(parts[1])
					args := ""
					if len(parts) == 3 {
						args = parts[2]
					}
					switch cmd {
					case "AUTHENTICATE":
						attempts.Add(1)
						fields := strings.Fields(args)
						var rawB64 string
						if len(fields) >= 2 {
							rawB64 = fields[1]
						} else {
							_, _ = io.WriteString(c, "+ \r\n")
							respLine, rerr := br.ReadString('\n')
							if rerr != nil {
								return
							}
							rawB64 = strings.TrimSpace(respLine)
						}
						decoded, _ := base64.StdEncoding.DecodeString(rawB64)
						want := string(buildXOAuth2InitialResponse(expectedUser, validToken))
						if string(decoded) == want {
							_, _ = io.WriteString(c, tag+" OK AUTHENTICATE completed\r\n")
						} else {
							_, _ = io.WriteString(c, "+ eyJzdGF0dXMiOiI0MDEifQ==\r\n")
							_, _ = br.ReadString('\n')
							_, _ = io.WriteString(c, tag+" NO AUTHENTICATE failed\r\n")
						}
					case "EXAMINE", "SELECT":
						_, _ = io.WriteString(c, "* 0 EXISTS\r\n* 0 RECENT\r\n* OK [UIDVALIDITY 1]\r\n"+tag+" OK [READ-ONLY] SELECT completed\r\n")
					case "LOGOUT":
						_, _ = io.WriteString(c, "* BYE logging out\r\n"+tag+" OK LOGOUT completed\r\n")
						return
					default:
						_, _ = io.WriteString(c, tag+" OK completed\r\n")
					}
				}
			}(conn)
		}
	}()

	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port, &attempts, func() {
		close(done)
		_ = ln.Close()
		wg.Wait()
	}
}

func TestIMAPProviderXOAuth2RefreshRetryAndEnginePersistence(t *testing.T) {
	origBase := microsoftOAuthBaseURL
	origNet := netcfg.Get()
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	t.Cleanup(func() {
		microsoftOAuthBaseURL = origBase
		netcfg.Set(origNet)
	})

	// 模拟微软令牌刷新接口：用 old-refresh 换出 fresh-token-2 与 new-refresh-2
	var refreshCalls atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type":    "Bearer",
			"expires_in":    3600,
			"access_token":  "fresh-token-2",
			"refresh_token": "new-refresh-2",
		})
	}))
	defer tokenSrv.Close()
	microsoftOAuthBaseURL = tokenSrv.URL

	host, port, authAttempts, closeIMAP := startFakeXOAuth2IMAPServer(t, "alice@outlook.com", "fresh-token-2")
	defer closeIMAP()

	// 本地模拟使用自定义 IMAP 端口 + EncryptionNone（测试环境回环直连），借 ProviderIMAP + RefreshToken 测完整 XOAUTH2 强制刷新重试闭环
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	cfg := AccountConfig{
		Provider: ProviderIMAP,
		Email:    "alice@outlook.com",
		Label:    "Outlook",
		IMAPHost: host,
		IMAPPort: port,
		IMAPTLS:  EncryptionNone,
		SMTPHost: "",
	}
	// 故意传入尚未到期但已被服务端失效的 stale-token-1，验证首次 AUTHENTICATE 失败后自动强制刷新并重试成功
	initialSec := AccountSecrets{
		AccessToken:  "stale-token-1",
		RefreshToken: "old-refresh",
		TokenExpiry:  time.Now().Add(30 * time.Minute),
		ClientID:     "client-abc",
		TenantID:     "common",
	}

	acct, err := eng.AddOAuthAccount(context.Background(), cfg, initialSec)
	if err != nil {
		t.Fatalf("AddOAuthAccount 期望自动刷新并重试成功，实际失败: %v", err)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("期望强制刷新 1 次，实际=%d", refreshCalls.Load())
	}
	if authAttempts.Load() != 2 {
		t.Fatalf("期望首次旧令牌失败 + 刷新后重试成功共 2 次认证，实际=%d", authAttempts.Load())
	}

	// 验证刷新后的新令牌已加密落盘回 vault.enc
	savedSec, err := eng.loadSecret(acct.ID)
	if err != nil {
		t.Fatalf("loadSecret failed: %v", err)
	}
	if savedSec.AccessToken != "fresh-token-2" || savedSec.RefreshToken != "new-refresh-2" {
		t.Fatalf("刷新后的令牌未持久化回保险箱: %+v", savedSec)
	}

	// 验证修改显示名无需密码即可保存
	acct.DisplayName = "Alice New"
	updated, err := eng.UpdateAccount(context.Background(), acct, "")
	if err != nil {
		t.Fatalf("UpdateAccount 对 OAuth 账号免密更新失败: %v", err)
	}
	if updated.DisplayName != "Alice New" {
		t.Fatalf("更新后 DisplayName 不符: %+v", updated)
	}

	// 验证重新授权若换错邮箱会被拦截
	if _, err := eng.ReauthorizeOAuthAccount(context.Background(), acct.ID, savedSec, "other@outlook.com"); err == nil {
		t.Fatal("重新授权邮箱不一致应被拒绝")
	}

	// 验证元数据读取不泄露令牌且正确反映状态
	meta := eng.LoadAccountOAuthMeta(acct.ID)
	if !meta.IsOAuth || !meta.HasRefreshToken || meta.ClientID != "client-abc" {
		t.Fatalf("LoadAccountOAuthMeta 返回异常: %+v", meta)
	}
	_ = tls.VersionTLS12
	_ = strconv.Itoa(port)
}
