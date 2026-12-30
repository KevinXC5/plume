package netcfg

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

const (
	// ModeSystem 跟随系统代理设置与环境变量（默认）。
	ModeSystem = "system"
	// ModeCustom 使用 Plume 软件内独立配置的自定义代理。
	ModeCustom = "custom"
	// ModeDirect 强制直连，忽略系统代理与环境变量。
	ModeDirect = "direct"

	// SchemeHTTP HTTP 代理协议。
	SchemeHTTP = "http"
	// SchemeHTTPS HTTPS 代理协议。
	SchemeHTTPS = "https"
	// SchemeSOCKS5 SOCKS5 代理协议（远端解析域名）。
	SchemeSOCKS5 = "socks5"
	// SchemeSOCKS5H SOCKS5 远端解析域名协议别名。
	SchemeSOCKS5H = "socks5h"

	// DefaultProbeTarget 默认代理连通性探测目标（Gmail IMAP TLS 端口）。
	DefaultProbeTarget = "imap.gmail.com:993"
	// fallbackWebProbeTarget 邮件端口被代理节点拒绝时的通用外网端口兜底探测目标。
	fallbackWebProbeTarget = "www.google.com:443"
)

// ProxyConfig 描述 Plume 统一网络代理配置。
// Password 仅存于内存与本地加密保险箱 vault.enc，严禁序列化到明文 JSON 或日志。
type ProxyConfig struct {
	Mode           string
	Address        string
	Username       string
	Password       string
	BypassDomestic bool
}

// TestResult 描述一次代理连通性探测的结果与耗时诊断。
type TestResult struct {
	OK           bool
	Latency      time.Duration
	Via          string
	Summary      string
	Detail       string
	MailPortNote string
}

var (
	runtimeMu  sync.RWMutex
	runtimeCfg = DefaultConfig()
	runtimeGen uint64
)

// DefaultConfig 返回默认网络代理配置（跟随系统，国内邮箱直连优先）。
func DefaultConfig() ProxyConfig {
	return ProxyConfig{
		Mode:           ModeSystem,
		BypassDomestic: true,
	}
}

// NormalizeMode 规范化代理模式，空值或无效值默认回退为 system。
func NormalizeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ModeCustom:
		return ModeCustom
	case ModeDirect:
		return ModeDirect
	default:
		return ModeSystem
	}
}

// NormalizeScheme 规范化代理协议，仅支持 http / https / socks5 / socks5h，默认回退 http。
func NormalizeScheme(scheme string) string {
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case SchemeHTTPS:
		return SchemeHTTPS
	case SchemeSOCKS5:
		return SchemeSOCKS5
	case SchemeSOCKS5H:
		return SchemeSOCKS5H
	default:
		return SchemeHTTP
	}
}

// NormalizeAddress 校验并规范化代理地址，返回不含账密的标准 "<scheme>://<host>:<port>" 与解析后的 URL。
// 若 raw 未包含协议头，则使用 defaultScheme（空值默认 http）。
func NormalizeAddress(raw string, defaultScheme string) (normalized string, parsed *url.URL, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil, nil
	}
	if !strings.Contains(s, "://") {
		s = NormalizeScheme(defaultScheme) + "://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", nil, fmt.Errorf("代理地址格式无效: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case SchemeHTTP, SchemeHTTPS, SchemeSOCKS5, SchemeSOCKS5H:
	default:
		return "", nil, fmt.Errorf("不支持的代理协议 %q，仅支持 http、https、socks5、socks5h", u.Scheme)
	}
	if u.Host == "" {
		return "", nil, errors.New("代理地址缺少主机名与端口（示例：127.0.0.1:7890）")
	}
	if u.Path != "" && u.Path != "/" {
		return "", nil, errors.New("代理地址不应包含路径，请填写 host:port 格式")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", nil, errors.New("代理地址不应包含查询参数或锚点")
	}
	host, portStr, splitErr := net.SplitHostPort(u.Host)
	if splitErr != nil || strings.TrimSpace(host) == "" {
		return "", nil, errors.New("代理地址需包含主机与端口（示例：127.0.0.1:7890）")
	}
	port, portErr := strconv.Atoi(portStr)
	if portErr != nil || port <= 0 || port > 65535 {
		return "", nil, fmt.Errorf("代理端口无效: %q（需在 1～65535 之间）", portStr)
	}

	cleanHost := net.JoinHostPort(host, strconv.Itoa(port))
	outURL := &url.URL{
		Scheme: scheme,
		Host:   cleanHost,
		User:   u.User,
	}
	return scheme + "://" + cleanHost, outURL, nil
}

// StripAddressCredentials 剥离代理地址中可能内嵌的 user:pass@ 凭据，防止误写入明文配置。
func StripAddressCredentials(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if norm, _, err := NormalizeAddress(s, SchemeHTTP); err == nil && norm != "" {
		return norm
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.User != nil {
			u.User = nil
			return u.String()
		}
	}
	// 无协议头但内嵌 user:pass@host 的畸形地址同样必须剥离凭据，防止明文密码落盘
	if at := strings.LastIndexByte(s, '@'); at >= 0 {
		return strings.TrimSpace(s[at+1:])
	}
	return s
}

// ParseSchemeAndHost 将代理地址拆分为 UI 协议选项（"http" 或 "socks5"）与主机端口部分。
func ParseSchemeAndHost(addr string) (uiScheme string, hostPort string) {
	s := strings.TrimSpace(addr)
	if s == "" {
		return SchemeHTTP, ""
	}
	if !strings.Contains(s, "://") {
		return SchemeHTTP, s
	}
	u, err := url.Parse(s)
	if err != nil {
		return SchemeHTTP, s
	}
	switch strings.ToLower(u.Scheme) {
	case SchemeSOCKS5, SchemeSOCKS5H:
		return SchemeSOCKS5, u.Host
	case SchemeHTTPS:
		// 保留 https:// 前缀以便用户感知 HTTPS 代理
		return SchemeHTTP, "https://" + u.Host
	default:
		return SchemeHTTP, u.Host
	}
}

// BuildAddress 根据 UI 选择的协议和地址输入组合出代理地址字符串。
func BuildAddress(uiScheme string, hostInput string) string {
	s := strings.TrimSpace(hostInput)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			low := strings.ToLower(u.Scheme)
			// 若用户手工输入了 https:// 或 socks5h:// 且与当前 UI 大类一致，保留精确协议；否则以所选协议为准
			if uiScheme == SchemeHTTP && low == SchemeHTTPS {
				return s
			}
			if uiScheme == SchemeSOCKS5 && low == SchemeSOCKS5H {
				return s
			}
			// 若用户直接粘贴完整地址，保留粘贴地址中的主机与（可能的）账密给后续规范化剥离
			u.Scheme = NormalizeScheme(uiScheme)
			return u.String()
		}
		return s
	}
	return NormalizeScheme(uiScheme) + "://" + s
}

// Normalize 规范化 ProxyConfig（若 Address 内嵌账密则自动提取到 Username/Password 并剥离明文地址）。
func (c ProxyConfig) Normalize() ProxyConfig {
	out := ProxyConfig{
		Mode:           NormalizeMode(c.Mode),
		Address:        strings.TrimSpace(c.Address),
		Username:       strings.TrimSpace(c.Username),
		Password:       c.Password,
		BypassDomestic: c.BypassDomestic,
	}
	if out.Address != "" {
		if norm, parsed, err := NormalizeAddress(out.Address, SchemeHTTP); err == nil {
			out.Address = norm
			if parsed != nil && parsed.User != nil {
				if out.Username == "" {
					out.Username = parsed.User.Username()
				}
				if out.Password == "" {
					if pw, ok := parsed.User.Password(); ok {
						out.Password = pw
					}
				}
			}
		}
	}
	return out
}

// Validate 校验代理配置合法性；仅在 custom 模式下强制要求合法代理地址与凭据长度限制。
func (c ProxyConfig) Validate() error {
	norm := c.Normalize()
	if norm.Mode != ModeCustom {
		return nil
	}
	if strings.TrimSpace(c.Address) == "" {
		return errors.New("请填写自定义代理服务器地址与端口（例如 127.0.0.1:7890）")
	}
	_, parsed, err := NormalizeAddress(c.Address, SchemeHTTP)
	if err != nil {
		return err
	}
	if parsed != nil && (parsed.Scheme == SchemeSOCKS5 || parsed.Scheme == SchemeSOCKS5H) {
		if len(norm.Username) > 255 || len(norm.Password) > 255 {
			return errors.New("SOCKS5 代理用户名或密码长度不能超过 255 字节")
		}
	}
	return nil
}

// CustomProxyURL 构造带可选认证信息的自定义代理 URL。
func (c ProxyConfig) CustomProxyURL() (*url.URL, error) {
	norm := c.Normalize()
	if norm.Mode != ModeCustom {
		return nil, nil
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	_, u, err := NormalizeAddress(norm.Address, SchemeHTTP)
	if err != nil {
		return nil, err
	}
	if norm.Username != "" || norm.Password != "" {
		u.User = url.UserPassword(norm.Username, norm.Password)
	} else {
		u.User = nil
	}
	return u, nil
}

// RedactedAddress 返回不含密码的可展示代理地址（用于日志与界面提示）。
func (c ProxyConfig) RedactedAddress() string {
	norm := c.Normalize()
	if norm.Address == "" {
		return ""
	}
	_, u, err := NormalizeAddress(norm.Address, SchemeHTTP)
	if err != nil || u == nil {
		return StripAddressCredentials(norm.Address)
	}
	if norm.Username != "" {
		return fmt.Sprintf("%s://%s:***@%s", u.Scheme, norm.Username, u.Host)
	}
	return fmt.Sprintf("%s://%s", u.Scheme, u.Host)
}

// Set 更新全局生效的网络代理配置并递增版本号（即时生效，并发安全）。
func Set(cfg ProxyConfig) uint64 {
	norm := cfg.Normalize()
	runtimeMu.Lock()
	runtimeCfg = norm
	runtimeGen++
	gen := runtimeGen
	runtimeMu.Unlock()
	return gen
}

// Get 返回当前全局生效的网络代理配置快照。
func Get() ProxyConfig {
	runtimeMu.RLock()
	cfg := runtimeCfg
	runtimeMu.RUnlock()
	return cfg
}

// Generation 返回当前代理配置版本号，供连接池判断配置是否变更。
func Generation() uint64 {
	runtimeMu.RLock()
	gen := runtimeGen
	runtimeMu.RUnlock()
	return gen
}

// IsDomesticMailHost 判断目标域名是否属于常见国内邮箱服务商。
func IsDomesticMailHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	domesticSuffixes := []string{
		"qq.com", "163.com", "126.com", "yeah.net", "188.com",
		"aliyun.com", "alimail.com", "sina.com", "sohu.com",
		"139.com", "189.cn", "wo.cn", "feishu.cn", "dingtalk.com",
	}
	for _, s := range domesticSuffixes {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

// IsLoopbackHost 判断主机名是否为本机回环地址（localhost / 127.0.0.1 / ::1 等）。
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// IsLoopbackURL 判断 URL 是否指向本机回环服务（如本地 Ollama）。
func IsLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return IsLoopbackHost(u.Hostname())
}

// matchesNoProxyEnv 检查目标主机是否命中 NO_PROXY / no_proxy 环境变量绕过规则。
func matchesNoProxyEnv(targetHost string, targetPort int) bool {
	noProxy := strings.TrimSpace(os.Getenv("NO_PROXY"))
	if noProxy == "" {
		noProxy = strings.TrimSpace(os.Getenv("no_proxy"))
	}
	if noProxy == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(targetHost))
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	ip := net.ParseIP(host)
	portStr := strconv.Itoa(targetPort)
	for _, entry := range strings.Split(noProxy, ",") {
		rule := strings.ToLower(strings.TrimSpace(entry))
		if rule == "" {
			continue
		}
		if rule == "*" {
			return true
		}
		if ip != nil {
			if _, cidr, err := net.ParseCIDR(rule); err == nil && cidr.Contains(ip) {
				return true
			}
		}
		ruleHost := rule
		rulePort := ""
		if h, p, err := net.SplitHostPort(rule); err == nil {
			ruleHost = h
			rulePort = p
		}
		if rulePort != "" && rulePort != portStr {
			continue
		}
		if strings.HasPrefix(ruleHost, "[") && strings.HasSuffix(ruleHost, "]") {
			ruleHost = ruleHost[1 : len(ruleHost)-1]
		}
		trimmedRule := strings.TrimPrefix(ruleHost, ".")
		if host == trimmedRule || strings.HasSuffix(host, "."+trimmedRule) {
			return true
		}
	}
	return false
}

// ResolveSystemProxyURL 从系统代理配置（mygo/netproxy）与环境变量解析代理地址。
func ResolveSystemProxyURL(targetHost string, targetPort int) *url.URL {
	if IsLoopbackHost(targetHost) || matchesNoProxyEnv(targetHost, targetPort) {
		return nil
	}
	probeURL := &url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(targetHost, strconv.Itoa(targetPort)),
	}
	if tr := netproxy.Transport(); tr != nil && tr.Proxy != nil {
		if u, err := tr.Proxy(&http.Request{URL: probeURL}); err == nil && u != nil && u.Host != "" {
			return u
		}
		// 若系统代理对通用公网地址有配置但对当前目标返回 nil，说明当前目标命中了系统绕过列表，直接直连
		genericProbe := &url.URL{Scheme: "https", Host: "plume-proxy-probe.invalid:443"}
		if gu, gerr := tr.Proxy(&http.Request{URL: genericProbe}); gerr == nil && gu != nil && gu.Host != "" {
			return nil
		}
	}
	for _, envKey := range []string{"ALL_PROXY", "all_proxy", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
			if _, u, err := NormalizeAddress(raw, SchemeHTTP); err == nil && u != nil && u.Host != "" {
				return u
			}
		}
	}
	return nil
}

// ResolveProxyURL 按当前全局代理配置解析目标地址应使用的代理 URL。
func ResolveProxyURL(targetHost string, targetPort int) *url.URL {
	return ResolveProxyURLFor(Get(), targetHost, targetPort)
}

// ResolveProxyURLFor 按指定代理配置解析目标地址应使用的代理 URL。
func ResolveProxyURLFor(cfg ProxyConfig, targetHost string, targetPort int) *url.URL {
	if IsLoopbackHost(targetHost) {
		return nil
	}
	norm := cfg.Normalize()
	switch norm.Mode {
	case ModeDirect:
		return nil
	case ModeCustom:
		u, err := norm.CustomProxyURL()
		if err != nil {
			return nil
		}
		return u
	default:
		return ResolveSystemProxyURL(targetHost, targetPort)
	}
}

// HTTPTransport 基于当前全局代理配置创建标准 *http.Transport（回环地址始终直连）。
func HTTPTransport(headerTimeout time.Duration) *http.Transport {
	return HTTPTransportFor(Get(), headerTimeout)
}

// HTTPTransportFor 基于指定代理配置创建标准 *http.Transport（回环地址始终直连）。
func HTTPTransportFor(cfg ProxyConfig, headerTimeout time.Duration) *http.Transport {
	norm := cfg.Normalize()
	dialer := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext

	base := http.DefaultTransport.(*http.Transport).Clone()
	base.DialContext = dialer
	base.TLSHandshakeTimeout = 10 * time.Second
	base.IdleConnTimeout = 60 * time.Second
	base.MaxIdleConns = 32
	if headerTimeout > 0 {
		base.ResponseHeaderTimeout = headerTimeout
	}

	switch norm.Mode {
	case ModeDirect:
		base.Proxy = nil
		return base
	case ModeCustom:
		proxyURL, err := norm.CustomProxyURL()
		if err != nil || proxyURL == nil {
			// 配置无效时不静默走系统代理，保持直连兜底并在显式校验/测试中提示
			base.Proxy = nil
			return base
		}
		switch strings.ToLower(proxyURL.Scheme) {
		case SchemeSOCKS5, SchemeSOCKS5H:
			base.Proxy = nil
			base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if host, _, splitErr := net.SplitHostPort(addr); splitErr == nil && IsLoopbackHost(host) {
					return dialer(ctx, network, addr)
				}
				return DialSOCKS5(ctx, proxyURL, addr)
			}
		default:
			clonedURL := cloneURL(proxyURL)
			base.Proxy = func(req *http.Request) (*url.URL, error) {
				if req != nil && req.URL != nil && IsLoopbackHost(req.URL.Hostname()) {
					return nil, nil
				}
				return clonedURL, nil
			}
		}
		return base
	default:
		var sysProxy func(*http.Request) (*url.URL, error)
		if sysTr := netproxy.Transport(); sysTr != nil && sysTr.Proxy != nil {
			sysProxy = sysTr.Proxy
		} else {
			sysProxy = http.ProxyFromEnvironment
		}
		base.Proxy = func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil && IsLoopbackHost(req.URL.Hostname()) {
				return nil, nil
			}
			return sysProxy(req)
		}
		return base
	}
}

func cloneURL(u *url.URL) *url.URL {
	if u == nil {
		return nil
	}
	cp := *u
	if u.User != nil {
		user := *u.User
		cp.User = &user
	}
	return &cp
}

// DialThroughProxy 通过指定 HTTP/HTTPS CONNECT 或 SOCKS5 代理建立到目标地址的 TCP 隧道。
func DialThroughProxy(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	if proxyURL == nil || proxyURL.Host == "" {
		return nil, errors.New("代理地址为空")
	}
	scheme := strings.ToLower(proxyURL.Scheme)
	switch scheme {
	case SchemeSOCKS5, SchemeSOCKS5H:
		return DialSOCKS5(ctx, proxyURL, targetAddr)
	default:
		return DialHTTPConnect(ctx, proxyURL, targetAddr)
	}
}

func bindProxyHandshakeCtx(ctx context.Context, conn net.Conn) func() bool {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	return context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
}

// DialHTTPConnect 通过 HTTP/HTTPS 代理执行 CONNECT 隧道握手（支持 TLS 加密代理与 Basic 认证）。
func DialHTTPConnect(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
	rawConn, err := d.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	conn := rawConn
	stopWatch := bindProxyHandshakeCtx(ctx, conn)
	finishErr := func(e error) error {
		stopWatch()
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return e
	}

	if strings.EqualFold(proxyURL.Scheme, SchemeHTTPS) {
		proxyHost := proxyURL.Hostname()
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: proxyHost,
			MinVersion: tls.VersionTLS12,
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return nil, finishErr(fmt.Errorf("与 HTTPS 代理建立 TLS 连接失败: %w", err))
		}
		conn = tlsConn
	}

	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: PlumeMail/0.1\r\n", targetAddr, targetAddr)
	if proxyURL.User != nil {
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("\r\n")

	if _, err := io.WriteString(conn, b.String()); err != nil {
		return nil, finishErr(err)
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, finishErr(fmt.Errorf("读取代理 CONNECT 响应失败: %w", err))
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		return nil, finishErr(fmt.Errorf("代理要求身份认证或用户名/密码错误 (%s)", resp.Status))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, finishErr(fmt.Errorf("代理拒绝 CONNECT %s: %s", targetAddr, resp.Status))
	}

	if !stopWatch() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

// DialSOCKS5 通过 SOCKS5 代理建立到目标地址的 TCP 隧道（远端解析域名，支持用户名密码认证）。
func DialSOCKS5(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, err
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return nil, fmt.Errorf("无效端口: %s", portStr)
	}

	d := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	stopWatch := bindProxyHandshakeCtx(ctx, conn)
	finishErr := func(e error) error {
		stopWatch()
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return e
	}

	hasAuth := proxyURL.User != nil
	if hasAuth {
		_, err = conn.Write([]byte{0x05, 0x02, 0x00, 0x02})
	} else {
		_, err = conn.Write([]byte{0x05, 0x01, 0x00})
	}
	if err != nil {
		return nil, finishErr(err)
	}

	methodResp := make([]byte, 2)
	if _, err := io.ReadFull(conn, methodResp); err != nil {
		return nil, finishErr(err)
	}
	if methodResp[0] != 0x05 || methodResp[1] == 0xFF {
		return nil, finishErr(errors.New("SOCKS5 代理握手被拒绝（可能需提供用户名与密码）"))
	}
	switch methodResp[1] {
	case 0x00:
		// 无需认证
	case 0x02:
		if proxyURL.User == nil {
			return nil, finishErr(errors.New("SOCKS5 代理要求用户名密码认证但未配置凭据"))
		}
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		if len(user) > 255 || len(pass) > 255 {
			return nil, finishErr(errors.New("SOCKS5 代理用户名或密码超过 255 字节上限"))
		}
		req := make([]byte, 0, 3+len(user)+len(pass))
		req = append(req, 0x01, byte(len(user)))
		req = append(req, user...)
		req = append(req, byte(len(pass)))
		req = append(req, pass...)
		if _, err := conn.Write(req); err != nil {
			return nil, finishErr(err)
		}
		authResp := make([]byte, 2)
		if _, err := io.ReadFull(conn, authResp); err != nil || authResp[1] != 0x00 {
			return nil, finishErr(errors.New("SOCKS5 认证失败，请检查用户名与密码"))
		}
	default:
		return nil, finishErr(fmt.Errorf("SOCKS5 代理返回不支持的认证方式 (method=0x%02x)", methodResp[1]))
	}

	if len(host) == 0 || len(host) > 255 {
		return nil, finishErr(errors.New("SOCKS5 目标主机名长度非法"))
	}
	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00, 0x03, byte(len(host)))
	req = append(req, host...)
	req = append(req, byte(portNum>>8), byte(portNum&0xff))
	if _, err := conn.Write(req); err != nil {
		return nil, finishErr(err)
	}

	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, finishErr(err)
	}
	if hdr[1] != 0x00 {
		return nil, finishErr(fmt.Errorf("SOCKS5 连接目标失败 (rep=%d)", hdr[1]))
	}
	switch hdr[3] {
	case 0x01:
		_, err = io.CopyN(io.Discard, conn, 4+2)
	case 0x03:
		lenBuf := make([]byte, 1)
		if _, err = io.ReadFull(conn, lenBuf); err == nil {
			_, err = io.CopyN(io.Discard, conn, int64(lenBuf[0])+2)
		}
	case 0x04:
		_, err = io.CopyN(io.Discard, conn, 16+2)
	}
	if err != nil {
		return nil, finishErr(err)
	}

	if !stopWatch() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// TestProxy 实际验证代理服务器连通性与隧道握手，返回耗时和中文诊断信息。
// targetAddr 为空时默认探测 imap.gmail.com:993；若节点拦截邮件端口，会自动补充探测通用 443 端口以给出清晰诊断。
func TestProxy(ctx context.Context, cfg ProxyConfig, targetAddr string) (TestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm := cfg.Normalize()
	usedDefaultTarget := strings.TrimSpace(targetAddr) == ""
	if usedDefaultTarget {
		targetAddr = DefaultProbeTarget
	}
	targetHost, targetPortStr, splitErr := net.SplitHostPort(targetAddr)
	if splitErr != nil || targetHost == "" {
		return TestResult{}, fmt.Errorf("无效探测目标地址: %q", targetAddr)
	}
	targetPort, _ := strconv.Atoi(targetPortStr)

	switch norm.Mode {
	case ModeDirect:
		start := time.Now()
		d := &net.Dialer{Timeout: 6 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", targetAddr)
		if err != nil {
			return TestResult{}, fmt.Errorf("直连 %s 失败: %v", targetAddr, describeProbeErr(err))
		}
		_ = conn.Close()
		lat := time.Since(start)
		return TestResult{
			OK:      true,
			Latency: lat,
			Via:     "直连",
			Summary: fmt.Sprintf("直连成功 · %d ms（%s）", lat.Milliseconds(), targetAddr),
		}, nil

	case ModeSystem:
		sysURL := ResolveSystemProxyURL(targetHost, targetPort)
		if sysURL == nil {
			start := time.Now()
			d := &net.Dialer{Timeout: 6 * time.Second}
			conn, err := d.DialContext(ctx, "tcp", targetAddr)
			if err != nil {
				return TestResult{}, fmt.Errorf("未检测到系统代理，直连 %s 失败: %v", targetAddr, describeProbeErr(err))
			}
			_ = conn.Close()
			lat := time.Since(start)
			return TestResult{
				OK:      true,
				Latency: lat,
				Via:     "直连（未检测到系统代理）",
				Summary: fmt.Sprintf("未检测到系统代理，直连 %s 成功 · %d ms", targetAddr, lat.Milliseconds()),
			}, nil
		}
		return probeViaProxyURL(ctx, sysURL, targetAddr, targetPort, usedDefaultTarget, "系统代理")

	default:
		if err := cfg.Validate(); err != nil {
			return TestResult{}, err
		}
		proxyURL, err := cfg.CustomProxyURL()
		if err != nil {
			return TestResult{}, err
		}
		return probeViaProxyURL(ctx, proxyURL, targetAddr, targetPort, usedDefaultTarget, "自定义代理")
	}
}

func probeViaProxyURL(ctx context.Context, proxyURL *url.URL, targetAddr string, targetPort int, usedDefaultTarget bool, viaLabel string) (TestResult, error) {
	safeProxy := fmt.Sprintf("%s://%s", strings.ToLower(proxyURL.Scheme), proxyURL.Host)

	// 1. 先检查代理端口本身是否可达，给用户区分“代理未启动”与“节点转发失败”
	portCtx, cancelPort := context.WithTimeout(ctx, 4*time.Second)
	d := &net.Dialer{Timeout: 4 * time.Second}
	raw, err := d.DialContext(portCtx, "tcp", proxyURL.Host)
	cancelPort()
	if err != nil {
		return TestResult{}, fmt.Errorf("无法连接到%s %s（请确认代理软件已启动且地址端口正确）：%s", viaLabel, safeProxy, describeProbeErr(err))
	}
	_ = raw.Close()

	// 2. 执行完整代理握手与目标隧道建立
	start := time.Now()
	tunnelCtx, cancelTunnel := context.WithTimeout(ctx, 8*time.Second)
	conn, err := DialThroughProxy(tunnelCtx, proxyURL, targetAddr)
	cancelTunnel()
	if err == nil {
		_ = conn.Close()
		lat := time.Since(start)
		return TestResult{
			OK:      true,
			Latency: lat,
			Via:     safeProxy,
			Summary: fmt.Sprintf("代理连接成功 · %d ms（%s → %s）", lat.Milliseconds(), safeProxy, targetAddr),
		}, nil
	}

	// 3. 若测试默认邮件端口失败（且非认证错误），补测通用 443 端口以识别节点限制邮件端口的情况
	if usedDefaultTarget && isMailPort(targetPort) && !isAuthError(err) && ctx.Err() == nil {
		fbStart := time.Now()
		fbCtx, cancelFB := context.WithTimeout(ctx, 6*time.Second)
		fbConn, fbErr := DialThroughProxy(fbCtx, proxyURL, fallbackWebProbeTarget)
		cancelFB()
		if fbErr == nil {
			_ = fbConn.Close()
			lat := time.Since(fbStart)
			note := fmt.Sprintf("代理 %s 可连通外网（%d ms），但当前节点拦截了邮件端口 %s，建议切换允许邮件端口的节点", safeProxy, lat.Milliseconds(), targetAddr)
			return TestResult{
				OK:           true,
				Latency:      lat,
				Via:          safeProxy,
				Summary:      note,
				Detail:       describeProbeErr(err),
				MailPortNote: note,
			}, nil
		}
	}

	if isMailPort(targetPort) && !isAuthError(err) {
		return TestResult{}, fmt.Errorf("代理 %s 握手 %s 失败：%s（提示：部分代理节点会限制 %d 邮件端口，可切换节点或检查代理规则）", safeProxy, targetAddr, describeProbeErr(err), targetPort)
	}
	return TestResult{}, fmt.Errorf("代理 %s 握手 %s 失败：%s", safeProxy, targetAddr, describeProbeErr(err))
}

func isMailPort(port int) bool {
	return port == 993 || port == 465 || port == 587
}

func isAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "认证") || strings.Contains(msg, "407")
}

func describeProbeErr(err error) string {
	if err == nil {
		return "未知错误"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接超时"
	}
	if errors.Is(err, context.Canceled) {
		return "连接已取消"
	}
	return err.Error()
}
