package mail

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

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
	subject = strings.TrimSpace(q.Get("subject"))
	if subject == "" {
		subject = "Unsubscribe"
	}
	body = strings.TrimSpace(q.Get("body"))
	if body == "" {
		body = "Please unsubscribe this email address from the mailing list."
	}
	return addr, subject, body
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

func isDisallowedUnsubscribeHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isDisallowedUnsubscribeIP(ip)
	}
	return false
}

func isDisallowedUnsubscribeIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() ||
		ip.IsMulticast()
}

func newUnsubscribeHTTPClient() *http.Client {
	tr := netcfg.HTTPTransport(unsubscribeHTTPTimeout)
	if tr == nil {
		tr = &http.Transport{}
	}

	if !allowLoopbackUnsubscribeForTest {
		origDial := tr.DialContext
		if origDial == nil {
			d := &net.Dialer{Timeout: 8 * time.Second}
			origDial = d.DialContext
		}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				host = addr
			}
			hostLower := strings.ToLower(strings.TrimSpace(host))
			if isDisallowedUnsubscribeHost(hostLower) {
				return nil, errors.New("已拦截内网或本机退订连接")
			}
			// 若未配置代理，直接校验解析出的 IP，防止 DNS Rebinding 指向内网
			if netcfg.ResolveProxyURL(hostLower, 443) == nil {
				if ips, err := net.DefaultResolver.LookupIPAddr(ctx, hostLower); err == nil {
					for _, ip := range ips {
						if isDisallowedUnsubscribeIP(ip.IP) {
							return nil, errors.New("已拦截解析到内网地址的退订目标")
						}
					}
				}
			}
			return origDial(ctx, network, addr)
		}
	}

	return &http.Client{
		Timeout:   unsubscribeHTTPTimeout,
		Transport: tr,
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
			Subject:   info.MailtoSubject,
			BodyText:  info.MailtoBody,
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
	resp, err := client.Do(req)
	if err != nil {
		return UnsubscribeResult{
			Status:     UnsubscribeStatusFailed,
			Method:     UnsubscribeOneClick,
			Message:    "退订请求连接失败，请检查网络或代理",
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
	resp, err := client.Do(req)
	if err != nil {
		return UnsubscribeResult{
			Status:     UnsubscribeStatusFailed,
			Method:     UnsubscribeHTTP,
			Message:    "后台访问退订链接失败，可重试或改用浏览器打开",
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
