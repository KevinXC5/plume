package mail

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	stdhtml "html"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var (
	reComposeInlineURL = regexp.MustCompile(`(?i)^(?:plume-mail://localhost)?/inline-img/([0-9a-f]{64})(?:[?#].*)?$`)
	reUnsafeCSSExpr    = regexp.MustCompile(`(?i)(?:expression\s*\(|javascript\s*:|vbscript\s*:|behavior\s*:|-moz-binding\s*:|@import|url\s*\()`)
	reCSSPosFixed      = regexp.MustCompile(`(?i)\bposition\s*:\s*(?:fixed|sticky)\b`)
	reMdInlineCode     = regexp.MustCompile("`([^`\n]+)`")
	reMdLink           = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)
	reMdBold           = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reMdStrike         = regexp.MustCompile(`~~([^~\n]+)~~`)
	reMdItalic         = regexp.MustCompile(`(^|[^*])\*([^*\n]+)\*($|[^*])`)
	reMdOrderedItem    = regexp.MustCompile(`^\d+\.\s+(.+)$`)
)

// NormalizeComposeInlineImageSrc 将富文本编辑器中出现的同源内嵌图路径统一还原为 plume-img://<64hex>，
// 便于发信前通过 Engine.ExpandInlineImages 还原原始图片二进制。
func NormalizeComposeInlineImageSrc(src string) string {
	trimmed := strings.TrimSpace(src)
	if m := reComposeInlineURL.FindStringSubmatch(trimmed); len(m) == 2 {
		return InlineImageRefPrefix + strings.ToLower(m[1])
	}
	return trimmed
}

// sanitizeComposeInlineStyle 过滤危险 CSS 表达（含注释/转义绕过）、url() 与破坏邮件布局的 fixed/sticky 定位，保留表格与排版样式。
func sanitizeComposeInlineStyle(raw string) string {
	s := strings.TrimSpace(stripCSSCommentsAndEscapes(raw))
	if s == "" {
		return ""
	}
	parts := strings.Split(s, ";")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		decl := strings.TrimSpace(part)
		if decl == "" {
			continue
		}
		if reUnsafeCSSExpr.MatchString(decl) || reCSSPosFixed.MatchString(decl) {
			continue
		}
		colon := strings.IndexByte(decl, ':')
		if colon <= 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(decl[:colon]))
		val := strings.TrimSpace(decl[colon+1:])
		if prop == "" || val == "" {
			continue
		}
		// 丢弃编辑态或阅读器私有 CSS 属性，避免污染收件端排版
		if strings.HasPrefix(prop, "--") || prop == "caret-color" || prop == "user-select" || prop == "-webkit-user-select" || prop == "outline" {
			continue
		}
		kept = append(kept, prop+": "+val)
	}
	return strings.Join(kept, "; ")
}

// isSafeComposeURL 校验撰写正文中的图片地址（额外放行内部 plume-img:// 与 /inline-img/ 占位符）。
func isSafeComposeURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(trimmed), InlineImageRefPrefix) {
		return true
	}
	if reComposeInlineURL.MatchString(trimmed) {
		return true
	}
	return isSafeEmailURL(trimmed)
}

// isSafeComposeLinkURL 校验撰写正文中的超链接属性，禁止指向内部 /inline-img/ 或 plume-img:// 路径。
func isSafeComposeLinkURL(raw string) bool {
	return isSafeEmailLinkURL(raw)
}

func sanitizeComposeNode(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.ElementNode:
			tag := strings.ToLower(c.Data)
			if _, blocked := dangerousEmailTags[tag]; blocked || !isValidEmailTagName(tag) ||
				tag == "style" || tag == "head" || tag == "title" || tag == "meta" || tag == "link" {
				n.RemoveChild(c)
				c = next
				continue
			}
			if len(c.Attr) > 0 {
				var plumeImgHash string
				for _, a := range c.Attr {
					if strings.EqualFold(strings.TrimSpace(a.Key), "data-plume-img") {
						cand := strings.ToLower(strings.TrimSpace(a.Val))
						if IsValidInlineImageHash(cand) {
							plumeImgHash = cand
						}
					}
				}
				kept := c.Attr[:0]
				hasSrc := false
				for _, a := range c.Attr {
					key := strings.ToLower(strings.TrimSpace(a.Key))
					if strings.HasPrefix(key, "on") ||
						strings.HasPrefix(key, "data-plume-") ||
						key == "nonce" ||
						key == "srcdoc" ||
						key == "formaction" ||
						key == "contenteditable" ||
						key == "spellcheck" ||
						key == "draggable" ||
						key == "id" {
						continue
					}
					switch key {
					case "class":
						// 清除 Word/WPS 与 Plume 编辑态私有类名，保留普通样式语义
						var cleanCls []string
						for _, cls := range strings.Fields(a.Val) {
							low := strings.ToLower(cls)
							if strings.HasPrefix(low, "plume-") || strings.HasPrefix(low, "mso") || strings.HasPrefix(low, "apple-") {
								continue
							}
							cleanCls = append(cleanCls, cls)
						}
						if len(cleanCls) == 0 {
							continue
						}
						a.Val = strings.Join(cleanCls, " ")
					case "style":
						cleanSt := sanitizeComposeInlineStyle(a.Val)
						if cleanSt == "" {
							continue
						}
						a.Val = cleanSt
					case "src":
						if tag == "img" && plumeImgHash != "" {
							a.Val = InlineImageRefPrefix + plumeImgHash
							hasSrc = true
						} else {
							norm := NormalizeComposeInlineImageSrc(a.Val)
							if !isSafeComposeURL(norm) {
								continue
							}
							a.Val = norm
							hasSrc = true
						}
					case "background", "poster":
						if !isSafeComposeURL(a.Val) {
							continue
						}
					case "href", "action", "cite", "codebase", "data", "xlink:href":
						if !isSafeComposeLinkURL(a.Val) {
							continue
						}
					case "srcset":
						if !isSafeEmailSrcset(a.Val) {
							continue
						}
					}
					kept = append(kept, a)
				}
				if tag == "img" && plumeImgHash != "" && !hasSrc {
					kept = append(kept, html.Attribute{Key: "src", Val: InlineImageRefPrefix + plumeImgHash})
				}
				c.Attr = kept
			}
			sanitizeComposeNode(c)
		case html.CommentNode:
			n.RemoveChild(c)
		default:
			sanitizeComposeNode(c)
		}
		c = next
	}
}

func hasMeaningfulComposeContent(n *html.Node) bool {
	if n == nil {
		return false
	}
	if n.Type == html.TextNode {
		cleaned := strings.ReplaceAll(n.Data, "\u00a0", " ")
		cleaned = strings.ReplaceAll(cleaned, "\u200b", "")
		if strings.TrimSpace(cleaned) != "" {
			return true
		}
	}
	if n.Type == html.ElementNode {
		switch strings.ToLower(n.Data) {
		case "img", "hr", "table":
			return true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasMeaningfulComposeContent(c) {
			return true
		}
	}
	return false
}

// SanitizeComposeHTML 净化写信/回复富文本编辑器产出的 HTML 片段：
// 移除脚本、编辑态属性与危险 CSS，统一本地内嵌图占位符，完整保留表格、边框、列表、链接、样式与图片。
func SanitizeComposeHTML(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	skeleton, spans := maskLargeBitmapDataURIs(trimmed)
	doc, err := html.Parse(strings.NewReader("<!doctype html><html><body>" + skeleton + "</body></html>"))
	if err != nil {
		return ""
	}
	sanitizeComposeNode(doc)
	body := findHTMLNode(doc, "body")
	if body == nil || !hasMeaningfulComposeContent(body) {
		return ""
	}
	var buf bytes.Buffer
	buf.Grow(len(skeleton))
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&buf, c)
	}
	return strings.TrimSpace(unmaskLargeBitmapDataURIs(buf.String(), spans))
}

// HasComposeRichMarkdown 检测纯文本正文中是否包含可渲染为 HTML 的 Markdown 常用语法或分割线。
func HasComposeRichMarkdown(text string) bool {
	if HasPlainDividerLine(text) {
		return true
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if strings.Contains(normalized, "```") ||
		reMdBold.MatchString(normalized) ||
		reMdStrike.MatchString(normalized) ||
		reMdInlineCode.MatchString(normalized) ||
		reMdLink.MatchString(normalized) ||
		reMdItalic.MatchString(normalized) {
		return true
	}
	for _, line := range strings.Split(normalized, "\n") {
		tr := strings.TrimSpace(line)
		if strings.HasPrefix(tr, "# ") || strings.HasPrefix(tr, "## ") || strings.HasPrefix(tr, "### ") ||
			strings.HasPrefix(tr, "- ") || strings.HasPrefix(tr, "* ") ||
			strings.HasPrefix(tr, "> ") || reMdOrderedItem.MatchString(tr) {
			return true
		}
	}
	return false
}

// renderMarkdownInlineHTML 将单行文本中的安全 Markdown 行内语法（加粗、斜体、删除线、行内代码、链接）转为 HTML。
func renderMarkdownInlineHTML(line string) string {
	// 先提取行内代码占位，防止代码内的 * / ~ / [] 被再次格式化
	var codeSpans []string
	masked := reMdInlineCode.ReplaceAllStringFunc(line, func(m string) string {
		sub := reMdInlineCode.FindStringSubmatch(m)
		codeHTML := `<code style="font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12.5px;background:#F3F4F6;padding:1px 5px;border-radius:4px;color:#111827;">` +
			stdhtml.EscapeString(sub[1]) + `</code>`
		idx := len(codeSpans)
		codeSpans = append(codeSpans, codeHTML)
		return fmt.Sprintf("\x00CODE%d\x00", idx)
	})

	// 再提取合法超链接占位
	var linkSpans []string
	masked = reMdLink.ReplaceAllStringFunc(masked, func(m string) string {
		sub := reMdLink.FindStringSubmatch(m)
		label, href := sub[1], strings.TrimSpace(sub[2])
		lower := strings.ToLower(href)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "mailto:") {
			return m
		}
		linkHTML := `<a href="` + stdhtml.EscapeString(href) + `" style="color:#2563EB;text-decoration:underline;">` + stdhtml.EscapeString(label) + `</a>`
		idx := len(linkSpans)
		linkSpans = append(linkSpans, linkHTML)
		return fmt.Sprintf("\x00LINK%d\x00", idx)
	})

	escaped := stdhtml.EscapeString(masked)
	escaped = reMdBold.ReplaceAllString(escaped, `<strong>$1</strong>`)
	escaped = reMdStrike.ReplaceAllString(escaped, `<del>$1</del>`)
	escaped = reMdItalic.ReplaceAllString(escaped, `${1}<em>${2}</em>${3}`)
	escaped = strings.ReplaceAll(escaped, "  ", "&nbsp;&nbsp;")
	escaped = strings.ReplaceAll(escaped, "\t", "&nbsp;&nbsp;&nbsp;&nbsp;")

	for i, l := range linkSpans {
		escaped = strings.ReplaceAll(escaped, fmt.Sprintf("\x00LINK%d\x00", i), l)
	}
	for i, c := range codeSpans {
		escaped = strings.ReplaceAll(escaped, fmt.Sprintf("\x00CODE%d\x00", i), c)
	}
	return escaped
}

// plainOrMarkdownToHTMLFragment 在纯文本降级模式下将 Markdown 语法（标题、列表、引用、代码块、行内格式与分割线）
// 渲染为标准内联样式 HTML；若不含 Markdown 语法则走原有纯文本转义。
func plainOrMarkdownToHTMLFragment(text string) string {
	if !HasComposeRichMarkdown(text) {
		return plainTextToHTMLFragment(text)
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var b strings.Builder

	inCode := false
	var codeLines []string
	listMode := "" // "ul" | "ol"
	closeList := func() {
		if listMode == "ul" {
			b.WriteString("</ul>")
		} else if listMode == "ol" {
			b.WriteString("</ol>")
		}
		listMode = ""
	}

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			closeList()
			if !inCode {
				inCode = true
				codeLines = codeLines[:0]
			} else {
				inCode = false
				b.WriteString(`<pre style="margin:8px 0;padding:10px 12px;background:#F8FAFC;border:1px solid #E5E7EB;border-radius:6px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12.5px;line-height:1.55;white-space:pre-wrap;color:#111827;"><code>`)
				b.WriteString(stdhtml.EscapeString(strings.Join(codeLines, "\n")))
				b.WriteString(`</code></pre>`)
			}
			continue
		}
		if inCode {
			codeLines = append(codeLines, line)
			continue
		}
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			closeList()
			b.WriteString(`<hr size="1" noshade="noshade" color="#D1D5DB" style="border:none;border-top:1px solid #D1D5DB;height:1px;margin:14px 0;background:transparent;">`)
			continue
		}
		if strings.HasPrefix(trimmed, "### ") {
			closeList()
			b.WriteString(`<h3 style="margin:12px 0 6px 0;font-size:15px;font-weight:600;line-height:1.4;">`)
			b.WriteString(renderMarkdownInlineHTML(strings.TrimPrefix(trimmed, "### ")))
			b.WriteString(`</h3>`)
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			closeList()
			b.WriteString(`<h2 style="margin:14px 0 6px 0;font-size:17px;font-weight:600;line-height:1.38;">`)
			b.WriteString(renderMarkdownInlineHTML(strings.TrimPrefix(trimmed, "## ")))
			b.WriteString(`</h2>`)
			continue
		}
		if strings.HasPrefix(trimmed, "# ") {
			closeList()
			b.WriteString(`<h1 style="margin:14px 0 8px 0;font-size:20px;font-weight:700;line-height:1.32;">`)
			b.WriteString(renderMarkdownInlineHTML(strings.TrimPrefix(trimmed, "# ")))
			b.WriteString(`</h1>`)
			continue
		}
		if strings.HasPrefix(trimmed, "> ") {
			closeList()
			b.WriteString(`<blockquote style="margin:6px 0;padding:4px 12px;border-left:3px solid #D1D5DB;color:#595959;">`)
			b.WriteString(renderMarkdownInlineHTML(strings.TrimPrefix(trimmed, "> ")))
			b.WriteString(`</blockquote>`)
			continue
		}
		if strings.HasPrefix(trimmed, "- [ ] ") || strings.HasPrefix(trimmed, "- [x] ") || strings.HasPrefix(trimmed, "- [X] ") {
			if listMode != "ul" {
				closeList()
				listMode = "ul"
				b.WriteString(`<ul style="margin:6px 0;padding-left:20px;list-style:none;">`)
			}
			checked := strings.HasPrefix(trimmed, "- [x] ") || strings.HasPrefix(trimmed, "- [X] ")
			box := "☐ "
			if checked {
				box = "☑ "
			}
			b.WriteString(`<li style="margin:2px 0;">`)
			b.WriteString(box)
			b.WriteString(renderMarkdownInlineHTML(trimmed[6:]))
			b.WriteString(`</li>`)
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			if listMode != "ul" {
				closeList()
				listMode = "ul"
				b.WriteString(`<ul style="margin:6px 0;padding-left:22px;">`)
			}
			b.WriteString(`<li style="margin:2px 0;">`)
			b.WriteString(renderMarkdownInlineHTML(trimmed[2:]))
			b.WriteString(`</li>`)
			continue
		}
		if m := reMdOrderedItem.FindStringSubmatch(trimmed); len(m) == 2 {
			if listMode != "ol" {
				closeList()
				listMode = "ol"
				b.WriteString(`<ol style="margin:6px 0;padding-left:22px;">`)
			}
			b.WriteString(`<li style="margin:2px 0;">`)
			b.WriteString(renderMarkdownInlineHTML(m[1]))
			b.WriteString(`</li>`)
			continue
		}
		closeList()
		if trimmed == "" {
			b.WriteString("<br>\n")
			continue
		}
		b.WriteString(`<div style="margin:0 0 2px 0;">`)
		b.WriteString(renderMarkdownInlineHTML(line))
		b.WriteString("</div>")
	}
	closeList()
	if inCode && len(codeLines) > 0 {
		b.WriteString(`<pre style="margin:8px 0;padding:10px 12px;background:#F8FAFC;border:1px solid #E5E7EB;border-radius:6px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12.5px;white-space:pre-wrap;color:#111827;"><code>`)
		b.WriteString(stdhtml.EscapeString(strings.Join(codeLines, "\n")))
		b.WriteString(`</code></pre>`)
	}
	return b.String()
}

// BuildComposedEmailHTMLRich 将富文本正文（或 Markdown/纯文本兜底正文）、独立签名块与可选原始邮件
// 无损拼装为标准 UTF-8 HTML 邮件，完整保留粘贴的表格、样式、链接与内嵌截图。
func BuildComposedEmailHTMLRich(replyHTML, replyPlain, signatureText, quoteHeader, forwardMeta, origHTML, origPlain string, isForward bool) string {
	cleanReplyHTML := SanitizeComposeHTML(replyHTML)
	sig := strings.TrimSpace(signatureText)
	styles, origBody := ExtractEmailHTMLFragment(origHTML)
	if origBody == "" {
		if plain := strings.TrimSpace(origPlain); plain != "" {
			origBody = plainTextToHTMLFragment(plain)
		}
	}
	hasQuote := origBody != "" || strings.TrimSpace(forwardMeta) != ""
	hasRichReply := cleanReplyHTML != "" || HasComposeRichMarkdown(replyPlain)
	if !hasRichReply && !hasQuote && sig == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=\"utf-8\">")
	if styles != "" {
		b.WriteString("\n")
		b.WriteString(styles)
		b.WriteString("\n")
	}
	b.WriteString("</head><body style=\"margin:0;padding:0;font-family:-apple-system,BlinkMacSystemFont,'PingFang SC','Microsoft YaHei',sans-serif;font-size:14px;line-height:1.65;color:#171717;\">")

	if cleanReplyHTML != "" {
		b.WriteString("<div style=\"margin:0 0 16px 0;\">")
		b.WriteString(cleanReplyHTML)
		b.WriteString("</div>")
	} else if reply := strings.TrimSpace(replyPlain); reply != "" {
		b.WriteString("<div style=\"margin:0 0 16px 0;\">")
		b.WriteString(plainOrMarkdownToHTMLFragment(replyPlain))
		b.WriteString("</div>")
	}

	if sig != "" {
		b.WriteString("<div style=\"margin:16px 0 18px 0;\">")
		b.WriteString(`<hr align="left" width="56" size="1" noshade="noshade" color="#D1D5DB" style="border:none;border-top:1px solid #D1D5DB;height:1px;width:56px;margin:0 0 10px 0;text-align:left;background:transparent;">`)
		b.WriteString("<div style=\"font-size:13px;line-height:1.68;color:#595959;\">")
		b.WriteString(plainTextToHTMLFragment(sig))
		b.WriteString("</div></div>")
	}

	if hasQuote {
		if isForward {
			b.WriteString("<div style=\"margin-top:16px;padding-top:12px;border-top:1px solid #E5E7EB;\">")
			if hdr := strings.TrimSpace(quoteHeader); hdr != "" {
				b.WriteString("<div style=\"font-size:12.5px;font-weight:600;color:#4F46E5;margin-bottom:6px;\">")
				b.WriteString(stdhtml.EscapeString(hdr))
				b.WriteString("</div>")
			}
			if meta := strings.TrimSpace(forwardMeta); meta != "" {
				b.WriteString("<div style=\"font-size:12.5px;color:#595959;background:#F8F9FB;padding:10px 12px;border-radius:8px;margin-bottom:14px;line-height:1.6;\">")
				b.WriteString(plainTextToHTMLFragment(meta))
				b.WriteString("</div>")
			}
			if origBody != "" {
				b.WriteString("<div>")
				b.WriteString(origBody)
				b.WriteString("</div>")
			}
			b.WriteString("</div>")
		} else {
			b.WriteString("<div style=\"margin-top:16px;\">")
			if hdr := strings.TrimSpace(quoteHeader); hdr != "" {
				b.WriteString("<div style=\"font-size:12.5px;color:#4F46E5;margin-bottom:8px;\">")
				b.WriteString(stdhtml.EscapeString(hdr))
				b.WriteString("</div>")
			}
			b.WriteString("<blockquote style=\"margin:0;padding:0 0 0 12px;border-left:2px solid #C7D2FE;\">")
			b.WriteString(origBody)
			b.WriteString("</blockquote></div>")
		}
	}
	b.WriteString("</body></html>")
	return b.String()
}

type cidInlinePart struct {
	contentID   string
	contentType string
	filename    string
	data        []byte
}

func inlineExtForImageMIME(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	default:
		return ".png"
	}
}

// extractDataURIImagesToCID 将发信 HTML 中的 data:image/...;base64,... 内联图片提取为标准 RFC 2387 cid: 部件，
// 兼容 Outlook / Gmail / 企业邮箱对 data: URI 图片的严格拦截策略，同时按内容哈希自动去重。
func extractDataURIImagesToCID(rawHTML string) (string, []cidInlinePart) {
	if indexDataImagePrefix(rawHTML) < 0 {
		return rawHTML, nil
	}
	var out strings.Builder
	out.Grow(len(rawHTML))
	seen := make(map[string]string)
	var parts []cidInlinePart

	rest := rawHTML
	for len(rest) > 0 {
		idx := indexDataImagePrefix(rest)
		if idx < 0 {
			out.WriteString(rest)
			break
		}
		var quote byte
		for p := idx - 1; p >= 0; p-- {
			c := rest[p]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
			}
			break
		}
		out.WriteString(rest[:idx])
		sub := rest[idx:]
		end := scanDataURIAttrEnd(sub, quote)
		uri := sub[:end]
		rest = sub[end:]

		ct, b64, ok := parseBitmapDataURI(uri)
		if !ok {
			out.WriteString(uri)
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(b64, "="))
		}
		if err != nil || len(decoded) == 0 {
			out.WriteString(uri)
			continue
		}
		sum := sha256.Sum256(decoded)
		hash16 := hex.EncodeToString(sum[:8])
		cid, exists := seen[hash16]
		if !exists {
			cid = "plume-img-" + hash16 + "@plume.local"
			seen[hash16] = cid
			parts = append(parts, cidInlinePart{
				contentID:   cid,
				contentType: ct,
				filename:    "image-" + hash16[:8] + inlineExtForImageMIME(ct),
				data:        decoded,
			})
		}
		out.WriteString("cid:")
		out.WriteString(cid)
	}
	if len(parts) == 0 {
		return rawHTML, nil
	}
	return out.String(), parts
}

// indexDataImagePrefix 在原串字节坐标系下执行纯 ASCII 大小写不敏感查找，避免变长 Unicode（如 İ）导致切片越界 panic。
func indexDataImagePrefix(s string) int {
	const needle = "data:image/"
	nLen := len(needle)
	if len(s) < nLen {
		return -1
	}
	for i := 0; i <= len(s)-nLen; i++ {
		matched := true
		for j := 0; j < nLen; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

// scanDataURIAttrEnd 按 HTML 属性定界提取完整 data:image/ URI，保留 Base64 内部 76 列折行空白以便解码器完整还原。
func scanDataURIAttrEnd(s string, quote byte) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote || c == '<' || c == '>' {
				return i
			}
			continue
		}
		switch c {
		case '"', '\'', ')', '>', '<':
			return i
		}
	}
	return len(s)
}

func parseBitmapDataURI(uri string) (contentType, b64Payload string, ok bool) {
	lower := strings.ToLower(uri)
	if !strings.HasPrefix(lower, "data:image/") {
		return "", "", false
	}
	comma := strings.IndexByte(uri, ',')
	if comma <= 5 {
		return "", "", false
	}
	meta := strings.ToLower(uri[5:comma])
	if !strings.Contains(meta, ";base64") {
		return "", "", false
	}
	ct := meta
	if semi := strings.IndexByte(ct, ';'); semi >= 0 {
		ct = ct[:semi]
	}
	ct = strings.TrimSpace(ct)
	switch ct {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp", "image/bmp":
		if ct == "image/jpg" {
			ct = "image/jpeg"
		}
	default:
		return "", "", false
	}
	payload := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, uri[comma+1:])
	if payload == "" {
		return "", "", false
	}
	return ct, payload, true
}
