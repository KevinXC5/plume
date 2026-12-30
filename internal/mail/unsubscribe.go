package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"github.com/KevinXC5/plume/internal/applog"
	"github.com/KevinXC5/plume/internal/netcfg"
)

// UnsubscribeMethod 表示识别到的邮件退订协议类型。
type UnsubscribeMethod string

const (
	UnsubscribeNone     UnsubscribeMethod = ""
	UnsubscribeOneClick UnsubscribeMethod = "one-click" // RFC 8058 POST List-Unsubscribe=One-Click
	UnsubscribeMailto   UnsubscribeMethod = "mailto"    // RFC 2369 mailto: 后台发送退订信
	UnsubscribeHTTP     UnsubscribeMethod = "http"      // 普通 HTTPS 头或正文页脚退订链接
)

// UnsubscribeInfo 描述单封邮件中识别出的最佳退订入口。
type UnsubscribeInfo struct {
	Method        UnsubscribeMethod
	URL           string // HTTPS 退订链接
	Mailto        string // mailto: 目标邮箱
	MailtoSubject string // mailto: 预设主题
	MailtoBody    string // mailto: 预设正文
	FallbackURL   string // 可选备用网页链接
	Source        string // "header" | "body"
}

// Available 返回是否识别到了可用的退订方式。
func (u UnsubscribeInfo) Available() bool {
	return u.Method != UnsubscribeNone && (u.URL != "" || u.Mailto != "")
}

// UnsubscribeStatus 表示后台一键退订的执行结果状态。
type UnsubscribeStatus string

const (
	UnsubscribeStatusDone         UnsubscribeStatus = "done"          // 后台退订已确认成功
	UnsubscribeStatusNeedsBrowser UnsubscribeStatus = "needs_browser" // 目标页需人工确认/登录/人机验证
	UnsubscribeStatusFailed       UnsubscribeStatus = "failed"        // 网络或协议请求失败
)

// UnsubscribeResult 描述一次后台退订动作的最终结果。
type UnsubscribeResult struct {
	Status     UnsubscribeStatus
	Method     UnsubscribeMethod
	Message    string
	BrowserURL string
}

// allowLoopbackUnsubscribeForTest 仅用于单元测试本地 httptest 服务，生产构建始终为 false。
var allowLoopbackUnsubscribeForTest bool

// unsubscribeTestTLSConfig 仅用于单元测试自定义 HTTPS 证书校验，生产始终为 nil。
var unsubscribeTestTLSConfig *tls.Config

// unsubscribeLookupIP 封装直连域名解析函数，便于单元测试模拟 DNS Rebinding 场景。
var unsubscribeLookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

// unsubscribeSystemProxyFunc 仅用于单元测试注入系统代理决策，生产始终为 nil（走 netproxy.Transport().Proxy）。
var unsubscribeSystemProxyFunc func(*http.Request) (*url.URL, error)

const (
	unsubscribeMaxHTMLScanBytes = 256 * 1024
	unsubscribeMaxRespBytes     = 64 * 1024
	unsubscribeHTTPTimeout      = 12 * time.Second
)

var (
	reUnsubAngleToken = regexp.MustCompile(`<([^<>]+)>`)
	reUnsubAnchorTag  = regexp.MustCompile(`(?is)<a\b([^>]*)>(.*?)</a>`)
	reUnsubHrefAttr   = regexp.MustCompile(`(?is)\bhref\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s"'=<>` + "`" + `]+))`)
	reUnsubTitleAttr  = regexp.MustCompile(`(?is)\b(?:title|aria-label)\s*=\s*(?:"([^"]+)"|'([^']+)')`)
	reUnsubPlainURL   = regexp.MustCompile(`(?i)https://[^\s<>"'()（）【】\[\]]+`)
	reUnsubHTMLTag    = regexp.MustCompile(`(?is)<[^>]+>`)

	// 正文锚文本强退订词
	reUnsubAnchorStrong = regexp.MustCompile(`(?i)(?:一键退订|点此退订|邮件退订|退订邮件|退订此类邮件|退订本邮件|退订通知|退订推送|取消订阅|取消接收|不再接收|停止接收|退订|\bunsubscribe\b|\bopt[\s\-]?out\b|stop\s+receiving|remove\s+(?:me|my\s+email))`)
	// 正文锚文本订阅偏好词（次优）
	reUnsubAnchorManage = regexp.MustCompile(`(?i)(?:订阅管理|管理订阅|邮件偏好|通知设置|退订设置|email\s+preferences|manage\s+(?:your\s+)?(?:preferences|subscriptions)|notification\s+settings|subscription\s+preferences)`)
	// 通用点击提示词（须配合 URL 含退订语义才采信）
	reUnsubAnchorGeneric = regexp.MustCompile(`(?i)(?:点此|点击这里|点击此处|这里|此处|\bclick\s+here\b|\bhere\b)`)
	// 排除“重新订阅”等反向语义
	reUnsubAnchorExclude = regexp.MustCompile(`(?i)(?:重新订阅|立即订阅|免费订阅|订阅我们|\bresubscribe\b|privacy\s+policy|隐私政策|隐私条款|用户协议|terms\s+of\s+service)`)
	// URL 含退订语义
	reUnsubURLKeyword = regexp.MustCompile(`(?i)(?:unsubscribe|opt[\-_]?out|unsub\b|list[\-_]?unsub|mail[\-_]?unsub|remove[\-_]?sub|cancel[\-_]?sub)`)

	// 退订页面成功确认语义
	reUnsubPageSuccess = regexp.MustCompile(`(?i)(?:退订成功|已成功退订|您已退订|已退订|已取消订阅|取消订阅成功|已成功取消订阅|不再向您发送|不再接收此类邮件|已将您从.*?移除|successfully\s+unsubscribed|you\s+have\s+been\s+unsubscribed|you\s+are\s+(?:now\s+)?unsubscribed|unsubscribed\s+successfully|opt[\-\s]?out\s+(?:confirmed|complete|successful)|removed\s+from\s+(?:our\s+|this\s+)?(?:mailing\s+)?list|you\s+will\s+no\s+longer\s+receive)`)
	// 退订页面需要人工介入信号（人机验证、密码登录、二次确认按钮）
	reUnsubPageCaptcha = regexp.MustCompile(`(?i)(?:g-recaptcha|h-captcha|cf-turnstile|challenges\.cloudflare\.com|verify\s+you\s+are\s+human|i\s+am\s+not\s+a\s+robot|请完成人机验证|安全验证)`)
	reUnsubPageLogin   = regexp.MustCompile(`(?is)(?:<input\b[^>]*type\s*=\s*["']?password["']?[^>]*>|请先登录|登录后管理|sign\s+in\s+to\s+(?:manage|unsubscribe)|log\s+in\s+to\s+(?:manage|unsubscribe))`)
	reUnsubPageForm    = regexp.MustCompile(`(?is)<form\b[^>]*>.*?(?:confirm\s+unsubscribe|确认退订|确认取消订阅|提交退订|save\s+preferences|保存设置|update\s+preferences|reason\s+for\s+unsubscribing|退订原因).*?</form>`)
)

// DetectMessageUnsubscribe 从邮件头与正文内容中自动识别最佳退订入口。
func DetectMessageUnsubscribe(msg Message) UnsubscribeInfo {
	return DetectUnsubscribeFromContent(msg.ListUnsubscribe, msg.ListUnsubscribePost, msg.BodyHTML, msg.BodyText)
}

// DetectUnsubscribeFromContent 按「RFC 8058 One-Click > mailto: > 邮件头 HTTPS > 正文页脚链接」优先级识别退订入口。
func DetectUnsubscribeFromContent(listUnsub, listUnsubPost, bodyHTML, bodyText string) UnsubscribeInfo {
	// 1. 优先解析标准 RFC 2369 / RFC 8058 邮件头
	if hdr := parseListUnsubscribeHeader(listUnsub, listUnsubPost); hdr.Available() {
		return hdr
	}
	// 2. 解析 HTML 正文页脚的退订链接（覆盖未写标准头及历史缓存邮件）
	if link := extractUnsubscribeLinkFromHTML(bodyHTML); link != "" {
		return UnsubscribeInfo{
			Method:      UnsubscribeHTTP,
			URL:         link,
			FallbackURL: link,
			Source:      "body",
		}
	}
	// 3. 纯文本正文退订链接兜底
	if link := extractUnsubscribeLinkFromText(bodyText); link != "" {
		return UnsubscribeInfo{
			Method:      UnsubscribeHTTP,
			URL:         link,
			FallbackURL: link,
			Source:      "body",
		}
	}
	return UnsubscribeInfo{}
}

func parseListUnsubscribeHeader(rawHeader, rawPost string) UnsubscribeInfo {
	rawHeader = strings.TrimSpace(rawHeader)
	if rawHeader == "" {
		return UnsubscribeInfo{}
	}
	matches := reUnsubAngleToken.FindAllStringSubmatch(rawHeader, -1)
	var httpsURL string
	var mailtoAddr, mailtoSubj, mailtoBody string

	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		tok := strings.TrimSpace(m[1])
		lower := strings.ToLower(tok)
		if strings.HasPrefix(lower, "https://") && httpsURL == "" {
			if clean, err := ValidateUnsubscribeURL(tok); err == nil {
				httpsURL = clean
			}
			continue
		}
		if strings.HasPrefix(lower, "mailto:") && mailtoAddr == "" {
			addr, subj, body := parseMailtoUnsubscribe(tok)
			if addr != "" {
				mailtoAddr, mailtoSubj, mailtoBody = addr, subj, body
			}
		}
	}

	isOneClick := strings.Contains(strings.ToLower(rawPost), "list-unsubscribe=one-click")
	if isOneClick && httpsURL != "" {
		return UnsubscribeInfo{
			Method:        UnsubscribeOneClick,
			URL:           httpsURL,
			Mailto:        mailtoAddr,
			MailtoSubject: mailtoSubj,
			MailtoBody:    mailtoBody,
			FallbackURL:   httpsURL,
			Source:        "header",
		}
	}
	if mailtoAddr != "" {
		return UnsubscribeInfo{
			Method:        UnsubscribeMailto,
			Mailto:        mailtoAddr,
			MailtoSubject: mailtoSubj,
			MailtoBody:    mailtoBody,
			FallbackURL:   httpsURL,
			Source:        "header",
		}
	}
	if httpsURL != "" {
		return UnsubscribeInfo{
			Method:      UnsubscribeHTTP,
			URL:         httpsURL,
			FallbackURL: httpsURL,
			Source:      "header",
		}
	}
	return UnsubscribeInfo{}
}

func parseMailtoUnsubscribe(raw string) (addr, subject, body string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "mailto") {
		return "", "", ""
	}
	addr = strings.TrimSpace(u.Opaque)
	if idx := strings.IndexByte(addr, ','); idx >= 0 {
		addr = strings.TrimSpace(addr[:idx])
	}
	if addr == "" || !strings.Contains(addr, "@") || strings.ContainsAny(addr, " \t\r\n<>") {
		return "", "", ""
	}
	q := u.Query()
	subject = sanitizeUnsubscribeMailtoText(q.Get("subject"), 120, false)
	if subject == "" {
		subject = "Unsubscribe"
	}
	body = sanitizeUnsubscribeMailtoText(q.Get("body"), 500, true)
	if body == "" {
		body = "Please unsubscribe this email address from the mailing list."
	}
	return addr, subject, body
}

func sanitizeUnsubscribeMailtoText(raw string, maxRunes int, allowNewline bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r == '\r' || r == '\n' {
			if !allowNewline {
				r = ' '
			}
		} else if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// extractEmailOrgDomain 提取邮箱地址的可注册根域名，用于校验 mailto: 退订收件域是否与发件域一致。
func extractEmailOrgDomain(addr string) string {
	addr = strings.ToLower(strings.TrimSpace(addr))
	at := strings.LastIndexByte(addr, '@')
	if at < 0 || at+1 >= len(addr) {
		return ""
	}
	host := strings.Trim(strings.TrimSpace(addr[at+1:]), ".>")
	parts := strings.Split(host, ".")
	if len(parts) < 2 {
		return host
	}
	lastTwo := parts[len(parts)-2] + "." + parts[len(parts)-1]
	switch lastTwo {
	case "com.cn", "net.cn", "org.cn", "gov.cn", "edu.cn", "ac.cn",
		"co.uk", "org.uk", "ac.uk", "gov.uk",
		"co.jp", "ne.jp", "or.jp", "ac.jp",
		"com.au", "net.au", "org.au",
		"com.hk", "com.tw", "com.sg", "com.br", "co.kr":
		if len(parts) >= 3 {
			return parts[len(parts)-3] + "." + lastTwo
		}
	}
	return lastTwo
}

// isTrustedMailtoUnsubscribeTarget 校验 mailto: 退订目标邮箱是否与发件人同主域，防止恶意邮件借受害者身份向第三方任意发信。
func isTrustedMailtoUnsubscribeTarget(fromEmail, mailtoAddr string) bool {
	fromDom := extractEmailOrgDomain(fromEmail)
	if fromDom == "" {
		return true
	}
	targetDom := extractEmailOrgDomain(mailtoAddr)
	return targetDom != "" && targetDom == fromDom
}

func extractUnsubscribeLinkFromHTML(rawHTML string) string {
	rawHTML = strings.TrimSpace(rawHTML)
	if rawHTML == "" {
		return ""
	}
	// 大 HTML 邮件退订链接几乎全部位于尾部页脚，优先截取末尾 256 KiB 扫描兼顾速度与命中率
	scan := rawHTML
	if len(scan) > unsubscribeMaxHTMLScanBytes {
		scan = scan[len(scan)-unsubscribeMaxHTMLScanBytes:]
	}

	locs := reUnsubAnchorTag.FindAllStringSubmatchIndex(scan, -1)
	if len(locs) == 0 {
		return ""
	}

	bestURL := ""
	bestScore := 0
	totalLen := len(scan)

	for _, loc := range locs {
		if len(loc) < 6 {
			continue
		}
		attrs := scan[loc[2]:loc[3]]
		inner := scan[loc[4]:loc[5]]

		hrefMatch := reUnsubHrefAttr.FindStringSubmatch(attrs)
		if len(hrefMatch) < 4 {
			continue
		}
		href := hrefMatch[1]
		if href == "" {
			href = hrefMatch[2]
		}
		if href == "" {
			href = hrefMatch[3]
		}
		href = strings.TrimSpace(html.UnescapeString(href))
		cleanURL, err := ValidateUnsubscribeURL(href)
		if err != nil {
			continue
		}

		anchorText := strings.TrimSpace(html.UnescapeString(reUnsubHTMLTag.ReplaceAllString(inner, " ")))
		anchorText = strings.Join(strings.Fields(anchorText), " ")
		if tm := reUnsubTitleAttr.FindStringSubmatch(attrs); len(tm) >= 3 {
			extra := strings.TrimSpace(html.UnescapeString(tm[1] + " " + tm[2]))
			if extra != "" {
				anchorText = strings.TrimSpace(anchorText + " " + extra)
			}
		}

		if anchorText != "" && reUnsubAnchorExclude.MatchString(anchorText) && !reUnsubAnchorStrong.MatchString(anchorText) {
			continue
		}

		urlHasUnsub := reUnsubURLKeyword.MatchString(cleanURL)
		score := 0

		switch {
		case anchorText != "" && reUnsubAnchorStrong.MatchString(anchorText):
			score += 100
		case anchorText != "" && reUnsubAnchorGeneric.MatchString(anchorText) && urlHasUnsub:
			score += 78
		case anchorText != "" && reUnsubAnchorManage.MatchString(anchorText):
			score += 62
		case anchorText == "" && urlHasUnsub:
			score += 55
		default:
			// 附近上下文（<a> 前 40 字符）带强退订词且链接像退订地址（例如“如需退订，请点击：链接”）
			preStart := loc[0] - 60
			if preStart < 0 {
				preStart = 0
			}
			preText := reUnsubHTMLTag.ReplaceAllString(scan[preStart:loc[0]], " ")
			if reUnsubAnchorStrong.MatchString(preText) && (urlHasUnsub || len([]rune(anchorText)) <= 12) {
				score += 72
			} else {
				continue
			}
		}

		if urlHasUnsub {
			score += 24
		}
		// 位于邮件后 35%（页脚区）加分
		if totalLen > 0 && loc[0] >= totalLen*65/100 {
			score += 15
		}
		// 锚文本简洁聚焦（避免误选整段正文包裹的超长 <a>）
		if len([]rune(anchorText)) > 48 {
			score -= 25
		}

		if score > bestScore {
			bestScore = score
			bestURL = cleanURL
		}
	}

	if bestScore < 60 {
		return ""
	}
	return bestURL
}

func extractUnsubscribeLinkFromText(bodyText string) string {
	bodyText = strings.TrimSpace(bodyText)
	if bodyText == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(bodyText, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if !reUnsubAnchorStrong.MatchString(line) && !reUnsubAnchorManage.MatchString(line) {
			continue
		}
		// 检查本行及紧邻下一行中的 HTTPS URL
		window := line
		if i+1 < len(lines) {
			window += " " + strings.TrimSpace(lines[i+1])
		}
		for _, raw := range reUnsubPlainURL.FindAllString(window, -1) {
			trimmed := strings.TrimRight(raw, ".,;:!?）)】]>'\"")
			if clean, err := ValidateUnsubscribeURL(trimmed); err == nil {
				return clean
			}
		}
	}
	return ""
}

// ValidateUnsubscribeURL 校验退订链接必须为安全公网 HTTPS 地址（防 SSRF 访问本机与内网资源）。
func ValidateUnsubscribeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("退订链接为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("退订链接格式无效: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" {
		if !(allowLoopbackUnsubscribeForTest && scheme == "http") {
			return "", errors.New("仅支持安全的 HTTPS 退订链接")
		}
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", errors.New("退订链接缺少主机名")
	}
	if !allowLoopbackUnsubscribeForTest {
		if isDisallowedUnsubscribeHost(host) {
			return "", errors.New("已拦截内网或本机退订地址")
		}
	}
	return u.String(), nil
}

var (
	_, cgnatCIDR, _       = net.ParseCIDR("100.64.0.0/10")
	_, thisNetworkCIDR, _ = net.ParseCIDR("0.0.0.0/8")
	_, nat64CIDR, _       = net.ParseCIDR("64:ff9b::/96")
	_, benchmarkCIDR, _   = net.ParseCIDR("198.18.0.0/15")
)

// isAmbiguousNumericHost 识别非标准 IPv4 字面量（如纯十进制 2130706433、十六进制 0x7f000001、八进制 0177.0.0.1），
// 防止绕过 net.ParseIP 校验直达内网或回环地址。
func isAmbiguousNumericHost(h string) bool {
	if h == "" {
		return false
	}
	parts := strings.Split(h, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return false
	}
	allNumeric := true
	hasNonStd := false
	for _, p := range parts {
		if p == "" {
			return false
		}
		if strings.HasPrefix(p, "0x") || strings.HasPrefix(p, "0X") {
			if len(p) == 2 {
				allNumeric = false
				break
			}
			for i := 2; i < len(p); i++ {
				c := p[i]
				if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
					allNumeric = false
					break
				}
			}
			hasNonStd = true
		} else {
			for i := 0; i < len(p); i++ {
				if p[i] < '0' || p[i] > '9' {
					allNumeric = false
					break
				}
			}
			if allNumeric && len(p) > 1 && p[0] == '0' {
				hasNonStd = true
			}
		}
		if !allNumeric {
			break
		}
	}
	return allNumeric && (len(parts) < 4 || hasNonStd)
}

func isDisallowedUnsubscribeHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	// 剥离 IPv6 Zone ID（如 fe80::1%en0）后再做 IP 校验
	if zoneIdx := strings.IndexByte(h, '%'); zoneIdx >= 0 {
		h = h[:zoneIdx]
	}
	h = strings.TrimSuffix(h, ".")
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if isAmbiguousNumericHost(h) {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return isDisallowedUnsubscribeIP(ip)
	}
	return false
}

func isDisallowedUnsubscribeIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() ||
		ip.IsMulticast() {
		return true
	}
	if (cgnatCIDR != nil && cgnatCIDR.Contains(ip)) ||
		(thisNetworkCIDR != nil && thisNetworkCIDR.Contains(ip)) ||
		(nat64CIDR != nil && nat64CIDR.Contains(ip)) ||
		(benchmarkCIDR != nil && benchmarkCIDR.Contains(ip)) {
		return true
	}
	return false
}

// verifyProxyUnsubscribeHostDNS 在走代理前做带超时的 DNS 预检：
// 若目标域名在本地可解析且命中任意内网/回环/CGNAT IP，立即阻断（防 nip.io 或内网 DNS 经代理穿透 SSRF）；
// 若本地 DNS 无法解析（如代理独占解析的外网域名），则放行交由代理处理。
func verifyProxyUnsubscribeHostDNS(ctx context.Context, host string) error {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.Trim(h, "[]")
	if h == "" || net.ParseIP(h) != nil {
		return nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := unsubscribeLookupIP(lookupCtx, h)
	if err != nil || len(ips) == 0 {
		return nil
	}
	for _, ipAddr := range ips {
		if isDisallowedUnsubscribeIP(ipAddr.IP) {
			return errors.New("已拦截解析到内网地址的退订目标")
		}
	}
	return nil
}

// unsubscribeRoundTripper 将退订请求的“代理路由”与“直连路由”彻底隔离：
//   - 无论直连还是代理，所有目标 URL 均先通过 ValidateUnsubscribeURL 阻断非 HTTPS 与本机/内网字面量地址；
//   - 命中系统代理或自定义代理时，走独立代理 Transport 连接代理服务器，避免误把 127.0.0.1 / 局域网代理当成 SSRF 拦截；
//   - 直连时走带 DNS 解析校验与 IP 直拨的防 SSRF DialContext，防止 DNS Rebinding 指向内网。
type unsubscribeRoundTripper struct {
	cfg           netcfg.ProxyConfig
	allowLoopback bool
	tlsConfig     *tls.Config
	systemProxyFn func(*http.Request) (*url.URL, error)

	mu             sync.Mutex
	directTr       *http.Transport
	customProxyTr  *http.Transport
	systemProxyTrs map[string]*http.Transport
}

func newUnsubscribeRoundTripper(cfg netcfg.ProxyConfig) *unsubscribeRoundTripper {
	sysProxy := unsubscribeSystemProxyFunc
	if sysProxy == nil {
		if sysTr := netproxy.Transport(); sysTr != nil && sysTr.Proxy != nil {
			sysProxy = sysTr.Proxy
		} else {
			sysProxy = http.ProxyFromEnvironment
		}
	}
	return &unsubscribeRoundTripper{
		cfg:           cfg.Normalize(),
		allowLoopback: allowLoopbackUnsubscribeForTest,
		tlsConfig:     unsubscribeTestTLSConfig,
		systemProxyFn: sysProxy,
	}
}

func (rt *unsubscribeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("无效的退订请求")
	}
	if !rt.allowLoopback {
		if _, err := ValidateUnsubscribeURL(req.URL.String()); err != nil {
			return nil, err
		}
	}

	switch rt.cfg.Mode {
	case netcfg.ModeDirect:
		return rt.getDirectTransport().RoundTrip(req)

	case netcfg.ModeCustom:
		proxyURL, err := rt.cfg.CustomProxyURL()
		if err != nil || proxyURL == nil {
			return rt.getDirectTransport().RoundTrip(req)
		}
		if rt.allowLoopback && netcfg.IsLoopbackHost(req.URL.Hostname()) {
			return rt.getDirectTransport().RoundTrip(req)
		}
		if !rt.allowLoopback {
			if err := verifyProxyUnsubscribeHostDNS(req.Context(), req.URL.Hostname()); err != nil {
				return nil, err
			}
		}
		return rt.getCustomProxyTransport().RoundTrip(req)

	default:
		proxyURL, err := rt.resolveSystemProxy(req)
		if err != nil {
			return nil, err
		}
		if proxyURL == nil {
			return rt.getDirectTransport().RoundTrip(req)
		}
		if !rt.allowLoopback {
			if err := verifyProxyUnsubscribeHostDNS(req.Context(), req.URL.Hostname()); err != nil {
				return nil, err
			}
		}
		return rt.getSystemProxyTransport(proxyURL).RoundTrip(req)
	}
}

func (rt *unsubscribeRoundTripper) resolveSystemProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil || netcfg.IsLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	if rt.systemProxyFn == nil {
		return nil, nil
	}
	u, err := rt.systemProxyFn(req)
	if err != nil {
		return nil, err
	}
	if u == nil || strings.TrimSpace(u.Host) == "" {
		return nil, nil
	}
	return u, nil
}

func (rt *unsubscribeRoundTripper) applyTestTLS(tr *http.Transport) {
	if tr != nil && rt.tlsConfig != nil {
		tr.TLSClientConfig = rt.tlsConfig.Clone()
	}
}

func (rt *unsubscribeRoundTripper) getDirectTransport() *http.Transport {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.directTr != nil {
		return rt.directTr
	}
	tr := netcfg.HTTPTransportFor(netcfg.ProxyConfig{Mode: netcfg.ModeDirect}, unsubscribeHTTPTimeout)
	if tr == nil {
		tr = &http.Transport{}
	}
	tr.Proxy = nil
	if !rt.allowLoopback {
		baseDial := tr.DialContext
		if baseDial == nil {
			d := &net.Dialer{Timeout: 8 * time.Second}
			baseDial = d.DialContext
		}
		tr.DialContext = safeUnsubscribeDirectDial(baseDial)
	}
	rt.applyTestTLS(tr)
	rt.directTr = tr
	return tr
}

func (rt *unsubscribeRoundTripper) getCustomProxyTransport() *http.Transport {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.customProxyTr != nil {
		return rt.customProxyTr
	}
	tr := netcfg.HTTPTransportFor(rt.cfg, unsubscribeHTTPTimeout)
	if tr == nil {
		tr = &http.Transport{}
	}
	rt.applyTestTLS(tr)
	rt.customProxyTr = tr
	return tr
}

func (rt *unsubscribeRoundTripper) getSystemProxyTransport(proxyURL *url.URL) *http.Transport {
	key := proxyURL.String()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.systemProxyTrs == nil {
		rt.systemProxyTrs = make(map[string]*http.Transport, 2)
	}
	if tr, ok := rt.systemProxyTrs[key]; ok {
		return tr
	}
	tr := netcfg.HTTPTransportFor(netcfg.ProxyConfig{Mode: netcfg.ModeDirect}, unsubscribeHTTPTimeout)
	if tr == nil {
		tr = &http.Transport{}
	}
	scheme := strings.ToLower(strings.TrimSpace(proxyURL.Scheme))
	switch scheme {
	case netcfg.SchemeSOCKS5, netcfg.SchemeSOCKS5H:
		cloned := cloneUnsubscribeURL(proxyURL)
		tr.Proxy = nil
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return netcfg.DialSOCKS5(ctx, cloned, addr)
		}
	default:
		cloned := cloneUnsubscribeURL(proxyURL)
		tr.Proxy = http.ProxyURL(cloned)
	}
	rt.applyTestTLS(tr)
	rt.systemProxyTrs[key] = tr
	return tr
}

func (rt *unsubscribeRoundTripper) CloseIdleConnections() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.directTr != nil {
		rt.directTr.CloseIdleConnections()
	}
	if rt.customProxyTr != nil {
		rt.customProxyTr.CloseIdleConnections()
	}
	for _, tr := range rt.systemProxyTrs {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
}

func cloneUnsubscribeURL(u *url.URL) *url.URL {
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

func safeUnsubscribeDirectDial(baseDial func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errors.New("无效的退订目标地址")
		}
		hostLower := strings.ToLower(strings.TrimSpace(host))
		if isDisallowedUnsubscribeHost(hostLower) {
			return nil, errors.New("已拦截内网或本机退订连接")
		}
		if ip := net.ParseIP(strings.Trim(hostLower, "[]")); ip != nil {
			if isDisallowedUnsubscribeIP(ip) {
				return nil, errors.New("已拦截内网或本机退订连接")
			}
			return baseDial(ctx, network, net.JoinHostPort(ip.String(), port))
		}

		// 直连模式下先解析并全量校验目标 IP，再直接按已校验的公网 IP 拨号，消除 DNS Rebinding TOCTOU 窗口
		ips, err := unsubscribeLookupIP(ctx, hostLower)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("无法解析退订目标主机地址")
		}
		ordered := make([]net.IP, 0, len(ips))
		var v6s []net.IP
		for _, ipAddr := range ips {
			if isDisallowedUnsubscribeIP(ipAddr.IP) {
				return nil, errors.New("已拦截解析到内网地址的退订目标")
			}
			if ipAddr.IP.To4() != nil {
				ordered = append(ordered, ipAddr.IP)
			} else {
				v6s = append(v6s, ipAddr.IP)
			}
		}
		ordered = append(ordered, v6s...)

		var lastErr error
		for i, ip := range ordered {
			dialCtx := ctx
			var cancel context.CancelFunc
			// 多 IP（如 IPv4 + IPv6 双栈）时限制单次尝试时长，避免某个不可达地址耗尽整体超时
			if len(ordered) > 1 && i < len(ordered)-1 {
				dialCtx, cancel = context.WithTimeout(ctx, 4*time.Second)
			}
			conn, derr := baseDial(dialCtx, network, net.JoinHostPort(ip.String(), port))
			if cancel != nil {
				cancel()
			}
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
			if ctx.Err() != nil {
				break
			}
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("连接退订服务器失败")
	}
}

func newUnsubscribeHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   unsubscribeHTTPTimeout,
		Transport: newUnsubscribeRoundTripper(netcfg.Get()),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("退订跳转次数过多")
			}
			if _, err := ValidateUnsubscribeURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func unsubscribeLogHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || strings.TrimSpace(u.Host) == "" {
		return "<invalid>"
	}
	return u.Hostname()
}

// unwrapUnsubscribeErr 剥离 *url.Error 携带的完整退订 URL（含个人退订 token），仅保留底层网络错误用于脱敏日志。
func unwrapUnsubscribeErr(err error) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return applog.Sanitize(ue.Err.Error())
	}
	return applog.Sanitize(err.Error())
}

func formatUnsubscribeRequestErr(method UnsubscribeMethod, err error) string {
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "已拦截") {
			return "已拦截不安全的退订连接"
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
			return "退订请求超时，请重试或改用浏览器打开"
		}
	}
	if method == UnsubscribeOneClick {
		return "退订请求连接失败，请检查网络或代理"
	}
	return "后台访问退订链接失败，可重试或改用浏览器打开"
}

// MarkMessageUnsubscribed 持久化记录单封邮件已完成退订（同步更新内存缓存与 SQLite）。
func (e *Engine) MarkMessageUnsubscribed(messageID string) {
	messageID = strings.TrimSpace(messageID)
	if e == nil || messageID == "" {
		return
	}
	if e.db != nil {
		_ = e.db.MarkMessageUnsubscribed(messageID)
	}
	e.mu.Lock()
	for acctID, list := range e.messages {
		for i := range list {
			if list[i].ID == messageID {
				list[i].Unsubscribed = true
				e.messages[acctID] = list
				break
			}
		}
	}
	e.mu.Unlock()
}

// UnsubscribeMessage 按三层协议策略在后台静默执行退订，无需打开浏览器；
// 仅当目标网页明确要求人工确认、登录或人机验证时返回 NeedsBrowser 交由上层引导。
func (e *Engine) UnsubscribeMessage(ctx context.Context, msg Message, info UnsubscribeInfo) UnsubscribeResult {
	if !info.Available() {
		return UnsubscribeResult{
			Status:  UnsubscribeStatusFailed,
			Message: "未在该邮件中找到可用的退订入口",
		}
	}

	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, unsubscribeHTTPTimeout)
	defer cancel()

	switch info.Method {
	case UnsubscribeOneClick:
		res := executeOneClickUnsubscribe(reqCtx, info)
		if res.Status == UnsubscribeStatusDone && e != nil {
			e.MarkMessageUnsubscribed(msg.ID)
		}
		return res

	case UnsubscribeMailto:
		if !isTrustedMailtoUnsubscribeTarget(msg.FromEmail, info.Mailto) {
			if info.FallbackURL != "" {
				fallbackRes := executeHTTPGetUnsubscribe(reqCtx, info.FallbackURL)
				if fallbackRes.Status == UnsubscribeStatusDone && e != nil {
					e.MarkMessageUnsubscribed(msg.ID)
				}
				return fallbackRes
			}
			return UnsubscribeResult{
				Status:  UnsubscribeStatusFailed,
				Method:  UnsubscribeMailto,
				Message: "退订目标邮箱与发件域名不一致，已拦截自动发信",
			}
		}
		if e == nil {
			return UnsubscribeResult{
				Status:     UnsubscribeStatusFailed,
				Method:     UnsubscribeMailto,
				Message:    "邮件引擎未就绪，无法发送退订请求",
				BrowserURL: info.FallbackURL,
			}
		}
		_, err := e.Send(reqCtx, SendRequest{
			AccountID: msg.AccountID,
			To:        []string{info.Mailto},
			Subject:   sanitizeUnsubscribeMailtoText(info.MailtoSubject, 120, false),
			BodyText:  sanitizeUnsubscribeMailtoText(info.MailtoBody, 500, true),
		})
		if err == nil {
			e.MarkMessageUnsubscribed(msg.ID)
			return UnsubscribeResult{
				Status:  UnsubscribeStatusDone,
				Method:  UnsubscribeMailto,
				Message: "已后台发送退订请求邮件",
			}
		}
		// mailto 发送失败且存在 HTTPS 备用链接时，顺带尝试后台 HTTP 退订
		if info.FallbackURL != "" {
			fallbackRes := executeHTTPGetUnsubscribe(reqCtx, info.FallbackURL)
			if fallbackRes.Status == UnsubscribeStatusDone {
				e.MarkMessageUnsubscribed(msg.ID)
			}
			return fallbackRes
		}
		return UnsubscribeResult{
			Status:  UnsubscribeStatusFailed,
			Method:  UnsubscribeMailto,
			Message: "后台发送退订邮件失败: " + err.Error(),
		}

	case UnsubscribeHTTP:
		res := executeHTTPGetUnsubscribe(reqCtx, info.URL)
		if res.Status == UnsubscribeStatusDone && e != nil {
			e.MarkMessageUnsubscribed(msg.ID)
		}
		return res
	}

	return UnsubscribeResult{
		Status:  UnsubscribeStatusFailed,
		Message: "不支持的退订协议类型",
	}
}

func executeOneClickUnsubscribe(ctx context.Context, info UnsubscribeInfo) UnsubscribeResult {
	cleanURL, err := ValidateUnsubscribeURL(info.URL)
	if err != nil {
		return UnsubscribeResult{
			Status:  UnsubscribeStatusFailed,
			Method:  UnsubscribeOneClick,
			Message: err.Error(),
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cleanURL, strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		return UnsubscribeResult{
			Status:     UnsubscribeStatusFailed,
			Method:     UnsubscribeOneClick,
			Message:    "构造退订请求失败",
			BrowserURL: cleanURL,
		}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Plume-Mail/1.0")

	client := newUnsubscribeHTTPClient()
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[unsubscribe] one-click 请求失败 (host=%s mode=%s): %s",
			unsubscribeLogHost(cleanURL), netcfg.Get().Mode, unwrapUnsubscribeErr(err))
		return UnsubscribeResult{
			Status:     UnsubscribeStatusFailed,
			Method:     UnsubscribeOneClick,
			Message:    formatUnsubscribeRequestErr(UnsubscribeOneClick, err),
			BrowserURL: cleanURL,
		}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return UnsubscribeResult{
			Status:  UnsubscribeStatusDone,
			Method:  UnsubscribeOneClick,
			Message: "已完成后台一键退订",
		}
	}
	if resp.StatusCode == http.StatusMethodNotAllowed {
		return executeHTTPGetUnsubscribe(ctx, cleanURL)
	}
	log.Printf("[unsubscribe] one-click 返回 HTTP %d (host=%s)，需网页确认",
		resp.StatusCode, unsubscribeLogHost(cleanURL))
	return UnsubscribeResult{
		Status:     UnsubscribeStatusNeedsBrowser,
		Method:     UnsubscribeOneClick,
		Message:    fmt.Sprintf("服务器返回 %d，需在网页确认退订", resp.StatusCode),
		BrowserURL: cleanURL,
	}
}

func executeHTTPGetUnsubscribe(ctx context.Context, rawURL string) UnsubscribeResult {
	cleanURL, err := ValidateUnsubscribeURL(rawURL)
	if err != nil {
		return UnsubscribeResult{
			Status:  UnsubscribeStatusFailed,
			Method:  UnsubscribeHTTP,
			Message: err.Error(),
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return UnsubscribeResult{
			Status:     UnsubscribeStatusFailed,
			Method:     UnsubscribeHTTP,
			Message:    "构造退订请求失败",
			BrowserURL: cleanURL,
		}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	client := newUnsubscribeHTTPClient()
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[unsubscribe] http GET 请求失败 (host=%s mode=%s): %s",
			unsubscribeLogHost(cleanURL), netcfg.Get().Mode, unwrapUnsubscribeErr(err))
		return UnsubscribeResult{
			Status:     UnsubscribeStatusFailed,
			Method:     UnsubscribeHTTP,
			Message:    formatUnsubscribeRequestErr(UnsubscribeHTTP, err),
			BrowserURL: cleanURL,
		}
	}
	defer resp.Body.Close()

	finalURL := cleanURL
	if resp.Request != nil && resp.Request.URL != nil {
		if validated, verr := ValidateUnsubscribeURL(resp.Request.URL.String()); verr == nil {
			finalURL = validated
		}
	}

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, unsubscribeMaxRespBytes))
	bodyStr := string(rawBody)
	plainText := strings.Join(strings.Fields(html.UnescapeString(reUnsubHTMLTag.ReplaceAllString(bodyStr, " "))), " ")

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return UnsubscribeResult{
			Status:     UnsubscribeStatusNeedsBrowser,
			Method:     UnsubscribeHTTP,
			Message:    fmt.Sprintf("退订页面返回 %d，需在浏览器中打开确认", resp.StatusCode),
			BrowserURL: finalURL,
		}
	}

	if reUnsubPageCaptcha.MatchString(bodyStr) || reUnsubPageLogin.MatchString(bodyStr) {
		return UnsubscribeResult{
			Status:     UnsubscribeStatusNeedsBrowser,
			Method:     UnsubscribeHTTP,
			Message:    "该发件人需要登录或安全验证，请在浏览器完成",
			BrowserURL: finalURL,
		}
	}

	hasSuccess := reUnsubPageSuccess.MatchString(plainText)
	hasConfirmForm := reUnsubPageForm.MatchString(bodyStr)
	if hasSuccess && !hasConfirmForm {
		return UnsubscribeResult{
			Status:  UnsubscribeStatusDone,
			Method:  UnsubscribeHTTP,
			Message: "已在后台完成退订",
		}
	}

	return UnsubscribeResult{
		Status:     UnsubscribeStatusNeedsBrowser,
		Method:     UnsubscribeHTTP,
		Message:    "该页面需手动点击确认退订，可在浏览器中打开",
		BrowserURL: finalURL,
	}
}
