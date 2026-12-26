package mail

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	otpMaxBodyRunes = 2400
)

var (
	reOTPURL         = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s<>"'()（）【】\[\]]+`)
	reOTPEmail       = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
	reOTPHexColor    = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b`)
	reOTPDateYMD     = regexp.MustCompile(`\b(?:19|20)\d{2}[-/.年](?:0?[1-9]|1[0-2])[-/.月](?:0?[1-9]|[12]\d|3[01])日?\b`)
	reOTPTimeHMS     = regexp.MustCompile(`\b(?:[01]?\d|2[0-3]):[0-5]\d(?::[0-5]\d)?\b`)
	reOTPCurrencyPre = regexp.MustCompile(`(?i)(?:[¥￥$€£]|RMB|CNY|USD|HKD|EUR)\s*\d[\d,]*(?:\.\d+)?`)
	reOTPCurrencySuf = regexp.MustCompile(`(?i)\b\d[\d,]*(?:\.\d+)?\s*(?:元|美元|港币|欧元|人民币|RMB|CNY|USD|HKD|EUR)\b`)

	// 正向强验证码关键词（命中其一才允许提取，避免普通数字邮件误报）
	reOTPStrongKeyword = regexp.MustCompile(`(?i)(?:动态验证码|短信验证码|邮箱验证码|登录验证码|安全验证码|注册验证码|一次性验证码|身份验证代码|验证代码|验证码|校验码|动态码|安全码|确认码|登录码|激活码|动态口令|安全口令|一次性密码|一次性代码|verification\s+code|verify\s+code|security\s+code|login\s+code|log-in\s+code|sign-in\s+code|signin\s+code|one-time\s+(?:code|password|passcode)|one\s+time\s+(?:code|password|passcode)|auth(?:entication)?\s+code|confirmation\s+code|confirm\s+code|access\s+code|recovery\s+code|2fa\s+code|mfa\s+code|otp\s+code|pin\s+code|two-factor\s+code|two\s+factor\s+code|verification\s+pin|secret\s+code|passcode|\botp\b|\b2fa\b)`)

	// 海外极简模板短语（如 "Your code is 123456"、"Use 123456 to verify"）
	reOTPWeakPhrase = regexp.MustCompile(`(?i)(?:your\s+(?:login\s+|sign-in\s+|verification\s+|security\s+|one-time\s+)?code\s*(?:is|:)|enter\s+(?:this\s+|the\s+)?(?:following\s+)?code|use\s+(?:this\s+|the\s+)?code|code\s+below|verify\s+your\s+(?:email|account|identity|login|sign-in))`)

	// 常见纯数字 / 分组数字 / 字母数字混合候选
	reOTPCandidate = regexp.MustCompile(`[A-Za-z0-9]{4,8}|[0-9]{3}[\s\-][0-9]{3}|[0-9]{4}[\s\-][0-9]{4}|[A-Z0-9]{3,4}-[A-Z0-9]{3,4}`)

	// 紧贴候选码之前的负向标签（出现则直接排除该候选）
	reOTPNegativeBefore = regexp.MustCompile(`(?i)(?:订单号|订单编号|交易单号|商户单号|运单号|快递单号|物流单号|取件码|提货码|核销码|优惠码|兑换码|折扣码|邀请码|推荐码|推广码|发票代码|发票号码|纳税人识别号|税号|邮政编码|邮编|区号|电话|手机|客服|热线|工单号?|编号|卡号|账号|账户|户号|余额|金额|端口|错误码|状态码|版本号?|order\s*(?:no\.?|number|id|#)|invoice\s*(?:no\.?|number|id|#)|tracking\s*(?:no\.?|number|id|#)|coupon\s*code|promo(?:tion)?\s*code|discount\s*code|voucher\s*code|referral\s*code|invite\s*code|error\s*code|status\s*code|zip\s*code|postal\s*code|port|ticket\s*(?:no\.?|id|#)|case\s*(?:no\.?|id|#)|ref(?:erence)?\s*(?:no\.?|id|#)|tel|phone|ext\.?)\s*[:：#为是]?\s*$`)

	// 紧贴候选码之后的负向单位（如 5 分钟、1800 秒、2026 年、1080px）
	reOTPNegativeAfter = regexp.MustCompile(`(?i)^\s*(?:分钟|小时|秒钟?|天|日|月|年|分|元|美元|人民币|px|pt|em|rem|%|℃|°C|GB|MB|KB|TB|ms|mins?|minutes?|hours?|hrs?|secs?|seconds?|days?|years?)`)

	// 紧贴候选码前后的强关联修饰（紧跟关键词后、或紧跟“是您的验证码”前）
	reOTPAfterKeyword = regexp.MustCompile(`(?i)(?:验证码|校验码|动态码|安全码|确认码|登录码|激活码|动态口令|安全口令|一次性密码|一次性代码|验证代码|verification\s+code|verify\s+code|security\s+code|login\s+code|sign-in\s+code|one-time\s+(?:code|password|passcode)|auth(?:entication)?\s+code|confirmation\s+code|access\s+code|passcode|\botp\b|\b2fa\b|your\s+code\s+is|code\s+is|code\s*[:：]|enter\s+(?:this\s+|the\s+)?code|use\s+(?:this\s+|the\s+)?code)\s*(?:是|为|如下|is|are|:|：|-|—|–)?\s*[\s\r\n"'\x60【\[（(「『<]*$`)

	reOTPBeforeKeyword = regexp.MustCompile(`(?i)^[\s"'\x60】\]）)」』>]*\s*(?:是您的|为您的|是你本次的|是你的|为您本次的|为您的本次|是本次|is\s+your|is\s+the)\s*(?:[^。！!？?\r\n]{0,18})(?:验证码|校验码|动态码|安全码|确认码|登录码|口令|一次性密码|code|passcode|otp|pin)`)

	// 常见非验证码技术缩写黑名单（防止如 UTF8 / SHA256 / BASE64 / HTTP2 等混入）
	otpTechBlacklist = map[string]struct{}{
		"UTF8": {}, "UTF16": {}, "UTF32": {},
		"SHA1": {}, "SHA256": {}, "SHA512": {}, "MD5": {},
		"BASE64": {}, "BASE32": {}, "HTML5": {}, "CSS3": {},
		"HTTP1": {}, "HTTP2": {}, "HTTP3": {},
		"IPV4": {}, "IPV6": {}, "TLS12": {}, "TLS13": {}, "SSL3": {},
		"H264": {}, "H265": {}, "MP3": {}, "MP4": {}, "MPEG4": {},
		"WIN10": {}, "WIN11": {}, "IOS17": {}, "IOS18": {}, "IOS26": {},
		"MACOS14": {}, "MACOS15": {}, "MACOS26": {},
		"OAUTH2": {}, "2FA": {}, "B2B": {}, "B2C": {}, "C2C": {}, "P2P": {},
		"Q1": {}, "Q2": {}, "Q3": {}, "Q4": {},
	}
)

// ExtractMessageVerificationCode 从单封邮件的主题与正文/摘要中本地提取一次性验证码。
// 未识别到高置信度验证码时返回空字符串。
func ExtractMessageVerificationCode(msg Message) string {
	return ExtractVerificationCode(msg.Subject, msg.BodyText, msg.BodyHTML, msg.Snippet)
}

// ExtractVerificationCode 从邮件主题、纯文本正文、HTML 正文和摘要中提取一次性验证码。
// 纯本地启发式识别，无网络依赖；采用「强语义门禁 + 就近打分 + 误报排雷」策略。
func ExtractVerificationCode(subject, bodyText, bodyHTML, snippet string) string {
	cleanSubject := sanitizeOTPText(subject)

	body := strings.TrimSpace(bodyText)
	if body == "" && strings.TrimSpace(bodyHTML) != "" {
		body = HTMLToPlainText(bodyHTML)
	}
	if body == "" {
		body = strings.TrimSpace(snippet)
	}
	body = truncateOTPRunes(body, otpMaxBodyRunes)
	cleanBody := sanitizeOTPText(body)

	// 若纯文本正文过短且摘要包含额外信息，补充拼入
	if cleanSnippet := sanitizeOTPText(snippet); cleanSnippet != "" && !strings.Contains(cleanBody, cleanSnippet) {
		if cleanBody == "" {
			cleanBody = cleanSnippet
		} else if len([]rune(cleanBody)) < 120 {
			cleanBody = cleanBody + "\n" + cleanSnippet
		}
	}

	if cleanSubject == "" && cleanBody == "" {
		return ""
	}

	// 整封邮件必须通过语义门禁（主题或正文前段至少命中强验证码词或海外模板短语）
	subjectHasStrong := reOTPStrongKeyword.MatchString(cleanSubject)
	bodyHasStrong := reOTPStrongKeyword.MatchString(cleanBody)
	hasWeakPhrase := reOTPWeakPhrase.MatchString(cleanSubject) || reOTPWeakPhrase.MatchString(cleanBody)

	if !subjectHasStrong && !bodyHasStrong && !hasWeakPhrase {
		return ""
	}

	// 若仅命中弱短语（如 "Your code is"），且整封邮件同时包含明显促销/订单/错误码语义且无任何验证语境，直接跳过
	if !subjectHasStrong && !bodyHasStrong && !hasVerifyContext(cleanSubject+"\n"+cleanBody) {
		return ""
	}

	bestCode := ""
	bestScore := 0

	if cleanSubject != "" {
		if code, score := extractBestCodeFromText(cleanSubject, subjectHasStrong, true); score > bestScore {
			bestCode = code
			bestScore = score
		}
	}

	if cleanBody != "" {
		if code, score := extractBestCodeFromText(cleanBody, bodyHasStrong || subjectHasStrong, false); score > bestScore {
			bestCode = code
			bestScore = score
		}
	}

	if bestScore < 45 {
		return ""
	}
	return bestCode
}

func hasVerifyContext(text string) bool {
	lower := strings.ToLower(text)
	for _, kw := range []string{
		"verify", "verification", "sign in", "sign-in", "signin",
		"log in", "log-in", "login", "authenticate", "authentication",
		"security", "confirm", "account", "expire", "valid for", "one-time",
		"验证", "登录", "注册", "安全", "确认", "有效", "分钟",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func truncateOTPRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func sanitizeOTPText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// 清理零宽字符与不可见控制字符（保留换行用于独立行识别）
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff', '\u00ad':
			return -1
		case '\r':
			return '\n'
		case '\t':
			return ' '
		default:
			return r
		}
	}, s)

	// 剔除极易产生误报的固定结构（URL、邮箱、CSS 颜色、日期、时间、金额）
	s = reOTPURL.ReplaceAllString(s, " ")
	s = reOTPEmail.ReplaceAllString(s, " ")
	s = reOTPHexColor.ReplaceAllString(s, " ")
	s = reOTPDateYMD.ReplaceAllString(s, " ")
	s = reOTPTimeHMS.ReplaceAllString(s, " ")
	s = reOTPCurrencyPre.ReplaceAllString(s, " ")
	s = reOTPCurrencySuf.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func extractBestCodeFromText(text string, hasStrongKeyword bool, isSubject bool) (string, int) {
	kwLocs := reOTPStrongKeyword.FindAllStringIndex(text, -1)
	if len(kwLocs) == 0 {
		kwLocs = reOTPWeakPhrase.FindAllStringIndex(text, -1)
	}

	candLocs := reOTPCandidate.FindAllStringIndex(text, -1)
	if len(candLocs) == 0 {
		return "", 0
	}

	bestCode := ""
	bestScore := 0

	for _, loc := range candLocs {
		start, end := loc[0], loc[1]
		if !hasCleanBoundaries(text, start, end) {
			continue
		}

		raw := text[start:end]
		before := text[:start]
		after := text[end:]

		// 负向上下文直接排除
		if hasNegativeContext(before, after) {
			continue
		}

		anchoredAfter := isAnchoredAfterKeyword(before)
		anchoredBefore := isAnchoredBeforeKeyword(after)
		standalone := isStandaloneLine(text, start, end)

		norm, isAllDigits, ok := normalizeOTPCandidate(raw, anchoredAfter || anchoredBefore)
		if !ok {
			continue
		}

		// 4 位纯数字在 1900~2099 年份区间内时，仅允许紧贴强关键词的锚定形态
		if isAllDigits && len(norm) == 4 && norm >= "1900" && norm <= "2099" && !anchoredAfter && !anchoredBefore {
			continue
		}

		// 小写字母+数字混合码风险较高，要求必须有强锚定
		if !isAllDigits && hasLowerASCII(norm) && !anchoredAfter && !anchoredBefore {
			continue
		}

		score := 0

		// 1. 语境位置打分
		switch {
		case anchoredAfter:
			score += 100
		case anchoredBefore:
			score += 92
		case standalone && hasStrongKeyword:
			score += 82
		default:
			// 计算到最近关键词的字符距离
			dist := nearestKeywordDistance(start, end, kwLocs)
			switch {
			case dist >= 0 && dist <= 24:
				score += 75
			case dist > 24 && dist <= 64:
				score += 58
			case dist > 64 && dist <= 140:
				score += 46
			case hasStrongKeyword && isAllDigits && len(norm) == 6 && start < 400:
				score += 48
			default:
				continue
			}
		}

		// 2. 形态加分（优先常见 6 位数字验证码）
		if isAllDigits {
			switch len(norm) {
			case 6:
				score += 20
			case 4, 8:
				score += 12
			default:
				score += 8
			}
		} else {
			// 字母+数字混合验证码（必须同时含字母与数字）
			if len(norm) == 6 || len(norm) == 8 {
				score += 6
			} else {
				score += 2
			}
			// 非锚定且非独立行的混合码降权，避免随机单号/版本号胜出
			if !anchoredAfter && !anchoredBefore && !standalone {
				score -= 22
			}
		}

		// 3. 正文完整上下文略优于纯主题同分项；主题直接锚定时给予微幅加分
		if isSubject && (anchoredAfter || anchoredBefore) {
			score += 4
		}

		// 4. 括号包裹（如 【453678】）加分
		if isBracketed(before, after) {
			score += 8
		}

		if score > bestScore {
			bestScore = score
			bestCode = norm
		}
	}

	return bestCode, bestScore
}

func hasCleanBoundaries(text string, start, end int) bool {
	if start > 0 {
		prev := lastRune(text[:start])
		if isASCIILetterOrDigit(prev) || prev == '_' {
			return false
		}
	}
	if end < len(text) {
		next := firstRune(text[end:])
		if isASCIILetterOrDigit(next) || next == '_' {
			return false
		}
	}
	return true
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func lastRune(s string) rune {
	var last rune
	for _, r := range s {
		last = r
	}
	return last
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func hasNegativeContext(before, after string) bool {
	tail := tailWindow(before, 48)
	if reOTPNegativeBefore.MatchString(tail) {
		return true
	}
	head := headWindow(after, 24)
	if reOTPNegativeAfter.MatchString(head) {
		return true
	}
	// 紧邻端口冒号如 :8080 且前面像域名/IP 时排除
	trimmedBefore := strings.TrimRight(tail, " ")
	if strings.HasSuffix(trimmedBefore, ":") && len(trimmedBefore) >= 2 {
		ch := trimmedBefore[len(trimmedBefore)-2]
		if (ch >= '0' && ch <= '9') || ch == 't' || ch == 'm' || ch == 'n' {
			// 仅当不是 "code:" 这类强前缀时拦截
			if !reOTPAfterKeyword.MatchString(tail) {
				lowerTail := strings.ToLower(trimmedBefore)
				if strings.HasSuffix(lowerTail, "localhost:") || strings.HasSuffix(lowerTail, ".com:") || strings.HasSuffix(lowerTail, ".cn:") || (ch >= '0' && ch <= '9') {
					return true
				}
			}
		}
	}
	return false
}

func isAnchoredAfterKeyword(before string) bool {
	return reOTPAfterKeyword.MatchString(tailWindow(before, 80))
}

func isAnchoredBeforeKeyword(after string) bool {
	return reOTPBeforeKeyword.MatchString(headWindow(after, 80))
}

func isStandaloneLine(text string, start, end int) bool {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	lineEndRel := strings.IndexByte(text[end:], '\n')
	lineEnd := len(text)
	if lineEndRel >= 0 {
		lineEnd = end + lineEndRel
	}
	prefix := strings.Trim(text[lineStart:start], " \t\"'`【[（(「『<>*•·-")
	suffix := strings.Trim(text[end:lineEnd], " \t\"'`】]）)」』>*•·.")
	return prefix == "" && suffix == ""
}

func isBracketed(before, after string) bool {
	b := strings.TrimRight(before, " \t")
	a := strings.TrimLeft(after, " \t")
	if b == "" || a == "" {
		return false
	}
	prev := lastRune(b)
	next := firstRune(a)
	switch prev {
	case '【':
		return next == '】'
	case '[':
		return next == ']'
	case '「':
		return next == '」'
	case '"':
		return next == '"'
	case '\'':
		return next == '\''
	}
	return false
}

func nearestKeywordDistance(start, end int, kwLocs [][]int) int {
	if len(kwLocs) == 0 {
		return -1
	}
	best := -1
	for _, kw := range kwLocs {
		var d int
		switch {
		case start >= kw[1]:
			d = start - kw[1]
		case kw[0] >= end:
			d = kw[0] - end
		default:
			d = 0
		}
		if best < 0 || d < best {
			best = d
		}
	}
	return best
}

func normalizeOTPCandidate(raw string, anchored bool) (code string, allDigits bool, ok bool) {
	// 分组数字（如 "123 456"、"123-456"、"1234 5678"）去分隔符还原为纯数字
	hasSep := strings.ContainsAny(raw, " -")
	if hasSep {
		stripped := strings.ReplaceAll(strings.ReplaceAll(raw, " ", ""), "-", "")
		if isDigitsOnly(stripped) && len(stripped) >= 4 && len(stripped) <= 8 {
			return stripped, true, true
		}
		// 字母+数字带连字符分组（如 "A3K-9B2" 或 "AB12-CD34"）保留连字符
		if strings.Contains(raw, "-") && !strings.Contains(raw, " ") {
			hasDigit, hasUpper, hasLower := classifyASCII(stripped)
			if hasDigit && hasUpper && !hasLower && len(stripped) >= 6 && len(stripped) <= 8 {
				return raw, false, true
			}
		}
		return "", false, false
	}

	if isDigitsOnly(raw) {
		if len(raw) < 4 || len(raw) > 8 {
			return "", false, false
		}
		return raw, true, true
	}

	// 字母+数字混合码：必须同时包含数字和字母，杜绝普通英文单词被误判
	hasDigit, hasUpper, hasLower := classifyASCII(raw)
	if !hasDigit || (!hasUpper && !hasLower) {
		return "", false, false
	}
	upper := strings.ToUpper(raw)
	if _, blocked := otpTechBlacklist[upper]; blocked {
		return "", false, false
	}
	// 纯版本号形态如 v1234 / V2026 排除
	if (raw[0] == 'v' || raw[0] == 'V') && isDigitsOnly(raw[1:]) {
		return "", false, false
	}
	// 非锚定形态下，仅放行全大写+数字的 5~8 位混合码（如 Steam / 部分海外 2FA 码）
	if !anchored && (hasLower || len(raw) < 5) {
		return "", false, false
	}
	return raw, false, true
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func classifyASCII(s string) (hasDigit, hasUpper, hasLower bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		}
	}
	return
}

func hasLowerASCII(s string) bool {
	for _, r := range s {
		if unicode.IsLower(r) {
			return true
		}
	}
	return false
}

func tailWindow(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[len(runes)-maxRunes:])
}

func headWindow(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}
