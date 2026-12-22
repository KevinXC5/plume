package mail

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/store"
)

const (
	// DefaultMicrosoftTenantID 默认使用 common 租户，同时兼容个人版 Outlook.com / Hotmail 与 Microsoft 365。
	DefaultMicrosoftTenantID = "common"

	// MicrosoftOAuthScopes 申请标准 OIDC 身份声明与 Exchange Online IMAP/SMTP XOAUTH2 权限。
	// 不混用 Microsoft Graph 资源 scope，确保颁发的 access_token audience 始终匹配 outlook.office.com。
	MicrosoftOAuthScopes = "openid profile email offline_access https://outlook.office.com/IMAP.AccessAsUser.All https://outlook.office.com/SMTP.Send"

	// oauthRefreshSkew 在令牌过期前提前 2 分钟触发自动刷新，避免临期令牌导致连接握手失败。
	oauthRefreshSkew = 2 * time.Minute
)

// DefaultMicrosoftClientID 预留可选内置 Microsoft Entra ID 公开客户端 ID（默认留空，由用户自配或构建时 -ldflags 注入）。
var DefaultMicrosoftClientID = ""

// microsoftOAuthBaseURL 可在单元测试中替换为本地 httptest 服务地址。
var microsoftOAuthBaseURL = "https://login.microsoftonline.com"

// ErrOAuthReauthRequired 表示 OAuth 刷新令牌已失效或被撤销，需要用户在账号管理中重新浏览器授权登录。
var ErrOAuthReauthRequired = errors.New("微软账号授权已过期或被撤销，请在邮箱账号管理中点击「重新授权登录」")

// MicrosoftAuthRequest 描述发起一次微软 OAuth2 浏览器授权所需的参数。
type MicrosoftAuthRequest struct {
	ClientID    string
	TenantID    string
	LoginHint   string
	OpenBrowser func(authURL string) error
}

// MicrosoftAuthResult 保存一次浏览器 OAuth2 授权完成后获得的身份与令牌信息。
type MicrosoftAuthResult struct {
	Email         string
	DisplayName   string
	TokenTenantID string // 从 id_token 的 tid 声明解析出的真实租户 ID，用于区分个人版与 Microsoft 365
	Secrets       AccountSecrets
}

type microsoftTokenResponse struct {
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	ExpiresIn        int    `json:"expires_in"`
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	IDToken          string `json:"id_token"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type microsoftIDTokenClaims struct {
	Email             string `json:"email"`
	PreferredUsername string `json:"preferred_username"`
	UPN               string `json:"upn"`
	Name              string `json:"name"`
	TenantID          string `json:"tid"`
}

// NormalizeMicrosoftTenant 规范化微软 Entra ID 租户参数，空值回退 common，非法字符返回错误。
func NormalizeMicrosoftTenant(raw string) (string, error) {
	t := strings.Trim(strings.TrimSpace(raw), "/")
	if t == "" {
		return DefaultMicrosoftTenantID, nil
	}
	for _, r := range t {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			continue
		}
		return "", fmt.Errorf("租户标识 %q 包含非法字符，请输入 common、consumers、organizations、租户 GUID 或组织域名", raw)
	}
	return t, nil
}

// ResolveMicrosoftClientConfig 按优先级解析生效的 Microsoft Client ID 与租户：
// 1. 显式传入覆盖值；
// 2. Store（环境变量 PLUME_OUTLOOK_CLIENT_ID / 本地加密保险箱 / oauth-microsoft.json）；
// 3. 编译期预留默认值 DefaultMicrosoftClientID / common。
func ResolveMicrosoftClientConfig(st *store.Store, overrideClientID, overrideTenantID string) (clientID, tenantID string) {
	var storedID, storedTenant string
	if st != nil {
		storedID, storedTenant = st.LoadMicrosoftOAuthClient()
	}
	clientID = strings.TrimSpace(overrideClientID)
	if clientID == "" {
		clientID = strings.TrimSpace(storedID)
	}
	if clientID == "" {
		clientID = strings.TrimSpace(DefaultMicrosoftClientID)
	}

	tenantID = strings.TrimSpace(overrideTenantID)
	if tenantID == "" {
		tenantID = strings.TrimSpace(storedTenant)
	}
	if tenantID == "" {
		tenantID = DefaultMicrosoftTenantID
	}
	return clientID, tenantID
}

func microsoftAuthorizeEndpoint(tenant string) string {
	base := strings.TrimRight(microsoftOAuthBaseURL, "/")
	return fmt.Sprintf("%s/%s/oauth2/v2.0/authorize", base, url.PathEscape(tenant))
}

func microsoftTokenEndpoint(tenant string) string {
	base := strings.TrimRight(microsoftOAuthBaseURL, "/")
	return fmt.Sprintf("%s/%s/oauth2/v2.0/token", base, url.PathEscape(tenant))
}

func newOAuthHTTPClient() *http.Client {
	return &http.Client{
		Transport: netcfg.HTTPTransport(20 * time.Second),
		Timeout:   30 * time.Second,
	}
}

func generatePKCE() (verifier, challenge string, err error) {
	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", "", fmt.Errorf("生成 PKCE 随机串失败: %w", err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func generateOAuthState() (string, error) {
	raw := make([]byte, 24)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", fmt.Errorf("生成 OAuth state 失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

type oauthCallbackOutcome struct {
	code string
	err  error
}

type loopbackOAuthServer struct {
	redirectURI string
	resultCh    chan oauthCallbackOutcome
	server      *http.Server
	listeners   []net.Listener
	closeOnce   sync.Once
}

func (s *loopbackOAuthServer) Close() {
	s.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.server.Shutdown(ctx)
		for _, ln := range s.listeners {
			_ = ln.Close()
		}
	})
}

// startLoopbackOAuthServer 启动一次性本地回环回调监听（IPv4 + 可选同端口 IPv6），
// 返回严格符合 Entra ID 规则的 http://localhost:<port> 重定向地址（无子路径与尾部斜杠）。
func startLoopbackOAuthServer(expectedState string) (*loopbackOAuthServer, error) {
	ln4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("启动本地 OAuth 回调监听失败: %w", err)
	}
	port := ln4.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{ln4}
	// 同步尝试监听同端口 IPv6 回环，兼容优先将 localhost 解析为 ::1 的浏览器环境
	if ln6, err6 := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", port)); err6 == nil {
		listeners = append(listeners, ln6)
	}

	resultCh := make(chan oauthCallbackOutcome, 1)
	var deliverOnce sync.Once
	deliver := func(out oauthCallbackOutcome) {
		deliverOnce.Do(func() {
			resultCh <- out
		})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		q := r.URL.Query()
		if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
			errDesc := strings.TrimSpace(q.Get("error_description"))
			friendly := formatMicrosoftOAuthError(errCode, errDesc)
			writeOAuthResultHTML(w, http.StatusBadRequest, false, "授权未完成", friendly.Error())
			deliver(oauthCallbackOutcome{err: friendly})
			return
		}

		gotState := q.Get("state")
		if len(gotState) == 0 || subtle.ConstantTimeCompare([]byte(gotState), []byte(expectedState)) != 1 {
			err := errors.New("OAuth 状态校验失败（state 不匹配），请重新发起登录")
			writeOAuthResultHTML(w, http.StatusBadRequest, false, "安全校验失败", err.Error())
			deliver(oauthCallbackOutcome{err: err})
			return
		}

		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			err := errors.New("微软授权回调未返回授权码，请重试")
			writeOAuthResultHTML(w, http.StatusBadRequest, false, "未收到授权码", err.Error())
			deliver(oauthCallbackOutcome{err: err})
			return
		}

		writeOAuthResultHTML(w, http.StatusOK, true, "微软账号授权成功", "已收到授权凭据，你可以关闭此标签页并返回 Plume。")
		deliver(oauthCallbackOutcome{code: code})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	for _, ln := range listeners {
		l := ln
		go func() {
			_ = srv.Serve(l)
		}()
	}

	return &loopbackOAuthServer{
		redirectURI: fmt.Sprintf("http://localhost:%d", port),
		resultCh:    resultCh,
		server:      srv,
		listeners:   listeners,
	}, nil
}

func writeOAuthResultHTML(w http.ResponseWriter, status int, ok bool, title, detail string) {
	accent := "#0078D4"
	badge := "✓"
	if !ok {
		accent = "#DC2626"
		badge = "!"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s - Plume</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:#F5F7FA;color:#111827}
.card{max-width:440px;margin:24px;padding:28px 32px;border-radius:16px;background:#FFFFFF;box-shadow:0 12px 32px rgba(15,23,42,.08);text-align:center}
.badge{width:44px;height:44px;margin:0 auto 14px;border-radius:999px;display:flex;align-items:center;justify-content:center;background:%s;color:#FFF;font-size:22px;font-weight:700}
h1{margin:0 0 10px;font-size:19px;font-weight:600}
p{margin:0;font-size:14px;line-height:1.6;color:#4B5563;word-break:break-word}
</style>
</head>
<body>
<div class="card">
<div class="badge">%s</div>
<h1>%s</h1>
<p>%s</p>
</div>
</body>
</html>`, html.EscapeString(title), accent, badge, html.EscapeString(title), html.EscapeString(detail))
}

// AuthorizeMicrosoft 执行完整的浏览器 OAuth2 授权码 + PKCE（S256）登录闭环。
func AuthorizeMicrosoft(ctx context.Context, req MicrosoftAuthRequest) (*MicrosoftAuthResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clientID := strings.TrimSpace(req.ClientID)
	if clientID == "" {
		return nil, errors.New("请先填写 Microsoft Entra ID 的应用程序（客户端）ID（Client ID）")
	}
	if strings.ContainsAny(clientID, " \t\r\n") {
		return nil, errors.New("Client ID 不能包含空白字符，请核对后重试")
	}
	tenant, err := NormalizeMicrosoftTenant(req.TenantID)
	if err != nil {
		return nil, err
	}
	if req.OpenBrowser == nil {
		return nil, errors.New("未提供系统浏览器打开回调")
	}

	verifier, challenge, err := generatePKCE()
	if err != nil {
		return nil, err
	}
	state, err := generateOAuthState()
	if err != nil {
		return nil, err
	}

	srv, err := startLoopbackOAuthServer(state)
	if err != nil {
		return nil, err
	}
	defer srv.Close()

	params := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {srv.redirectURI},
		"response_mode":         {"query"},
		"scope":                 {MicrosoftOAuthScopes},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	if hint := strings.TrimSpace(req.LoginHint); hint != "" {
		params.Set("login_hint", hint)
	}
	authURL := microsoftAuthorizeEndpoint(tenant) + "?" + params.Encode()

	if err := req.OpenBrowser(authURL); err != nil {
		return nil, fmt.Errorf("打开系统浏览器发起微软授权失败: %w", err)
	}

	var outcome oauthCallbackOutcome
	select {
	case outcome = <-srv.resultCh:
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("等待微软浏览器授权超时，请重新点击登录并在浏览器中完成确认")
		}
		return nil, context.Canceled
	}
	if outcome.err != nil {
		return nil, outcome.err
	}

	return exchangeMicrosoftAuthCode(ctx, clientID, tenant, srv.redirectURI, outcome.code, verifier)
}

func exchangeMicrosoftAuthCode(ctx context.Context, clientID, tenant, redirectURI, code, verifier string) (*MicrosoftAuthResult, error) {
	form := url.Values{
		"client_id":     {clientID},
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
		"scope":         {MicrosoftOAuthScopes},
	}
	tok, err := postMicrosoftToken(ctx, tenant, form)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return nil, errors.New("微软授权响应未返回访问令牌（access_token）")
	}

	claims := parseMicrosoftIDTokenClaims(tok.IDToken)
	email := firstNonEmptyTrimmed(claims.Email, claims.PreferredUsername, claims.UPN)
	displayName := strings.TrimSpace(claims.Name)
	expiry := computeTokenExpiry(tok.ExpiresIn)

	return &MicrosoftAuthResult{
		Email:         email,
		DisplayName:   displayName,
		TokenTenantID: strings.TrimSpace(claims.TenantID),
		Secrets: AccountSecrets{
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			TokenExpiry:  expiry,
			ClientID:     clientID,
			TenantID:     tenant,
		},
	}, nil
}

// RefreshMicrosoftToken 使用加密保存的 refresh_token 向微软端点换取新的 access_token（全程走项目代理配置）。
func RefreshMicrosoftToken(ctx context.Context, sec AccountSecrets) (AccountSecrets, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clientID := strings.TrimSpace(sec.ClientID)
	if clientID == "" {
		clientID = strings.TrimSpace(DefaultMicrosoftClientID)
	}
	if clientID == "" {
		return AccountSecrets{}, fmt.Errorf("%w（缺少 Microsoft Client ID）", ErrOAuthReauthRequired)
	}
	refreshTok := strings.TrimSpace(sec.RefreshToken)
	if refreshTok == "" {
		return AccountSecrets{}, ErrOAuthReauthRequired
	}
	tenant, err := NormalizeMicrosoftTenant(sec.TenantID)
	if err != nil {
		tenant = DefaultMicrosoftTenantID
	}

	form := url.Values{
		"client_id":     {clientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshTok},
		"scope":         {MicrosoftOAuthScopes},
	}
	tok, err := postMicrosoftToken(ctx, tenant, form)
	if err != nil {
		return AccountSecrets{}, err
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return AccountSecrets{}, errors.New("刷新微软访问令牌失败：服务端未返回 access_token")
	}

	updated := sec
	updated.ClientID = clientID
	updated.TenantID = tenant
	updated.AccessToken = tok.AccessToken
	if strings.TrimSpace(tok.RefreshToken) != "" {
		updated.RefreshToken = tok.RefreshToken
	}
	updated.TokenExpiry = computeTokenExpiry(tok.ExpiresIn)
	return updated, nil
}

func postMicrosoftToken(ctx context.Context, tenant string, form url.Values) (*microsoftTokenResponse, error) {
	endpoint := microsoftTokenEndpoint(tenant)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("构造微软令牌请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")

	client := newOAuthHTTPClient()
	resp, err := client.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, context.Canceled
		}
		return nil, fmt.Errorf("连接微软登录服务失败（请检查网络或代理设置）: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取微软令牌响应失败: %w", err)
	}

	var parsed microsoftTokenResponse
	if jerr := json.Unmarshal(body, &parsed); jerr != nil {
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("微软令牌服务返回异常状态 %s", resp.Status)
		}
		return nil, fmt.Errorf("解析微软令牌响应失败: %w", jerr)
	}
	if parsed.Error != "" || resp.StatusCode >= 400 {
		return nil, formatMicrosoftOAuthError(parsed.Error, parsed.ErrorDescription)
	}
	return &parsed, nil
}

func computeTokenExpiry(expiresIn int) time.Time {
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	return time.Now().Add(time.Duration(expiresIn) * time.Second)
}

// parseMicrosoftIDTokenClaims 解析 JWT 形态 id_token 的载荷字段（该令牌直接来自微软 HTTPS token 端点响应）。
func parseMicrosoftIDTokenClaims(idToken string) microsoftIDTokenClaims {
	parts := strings.Split(strings.TrimSpace(idToken), ".")
	if len(parts) < 2 {
		return microsoftIDTokenClaims{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return microsoftIDTokenClaims{}
	}
	var claims microsoftIDTokenClaims
	_ = json.Unmarshal(raw, &claims)
	return claims
}

func firstNonEmptyTrimmed(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func formatMicrosoftOAuthError(errCode, errDesc string) error {
	code := strings.ToLower(strings.TrimSpace(errCode))
	desc := strings.TrimSpace(errDesc)
	upper := strings.ToUpper(desc)

	switch {
	case code == "access_denied":
		return errors.New("你已取消微软账号授权登录")
	case strings.Contains(upper, "AADSTS50011"):
		return errors.New("微软应用重定向 URI 不匹配（AADSTS50011）：请在 Entra 后台「身份验证 → 移动和桌面应用程序」添加 http://localhost")
	case strings.Contains(upper, "AADSTS700016"):
		return errors.New("未找到该 Microsoft Client ID 或受支持账户类型不匹配（AADSTS700016）：请核对 Client ID 并确认已选择「任何组织目录和个人 Microsoft 账户」")
	case strings.Contains(upper, "AADSTS7000218"):
		return errors.New("微软应用未开启公共客户端流（AADSTS7000218）：请在 Entra 后台「身份验证」中开启「允许公共客户端流」，且不要添加 Client Secret")
	case strings.Contains(upper, "AADSTS50194") || strings.Contains(upper, "AADSTS50020"):
		return errors.New("该应用未允许当前微软账号类型登录：请在 Entra 后台确认受支持的账户类型包含「个人 Microsoft 账户」与多租户，或在高级选项填写指定租户 ID")
	case code == "consent_required" || strings.Contains(upper, "AADSTS65001") || strings.Contains(upper, "AADSTS90094"):
		return errors.New("该组织租户要求管理员审批此应用权限：请联系 IT 管理员授权，或在高级选项使用本组织内的 Client ID")
	case code == "invalid_grant" || code == "interaction_required" ||
		strings.Contains(upper, "AADSTS70008") || strings.Contains(upper, "AADSTS50173") ||
		strings.Contains(upper, "AADSTS70000"):
		return ErrOAuthReauthRequired
	case desc != "":
		// 仅保留首行可读摘要，避免把超长 Trace ID 堆栈直接堆到界面上
		if idx := strings.IndexAny(desc, "\r\n"); idx > 0 {
			desc = strings.TrimSpace(desc[:idx])
		}
		if code != "" {
			return fmt.Errorf("微软授权失败（%s）：%s", code, desc)
		}
		return fmt.Errorf("微软授权失败：%s", desc)
	case code != "":
		return fmt.Errorf("微软授权失败（%s）", code)
	default:
		return errors.New("微软授权失败，请重试")
	}
}
