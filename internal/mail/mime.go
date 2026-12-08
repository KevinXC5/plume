package mail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	"golang.org/x/net/html"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func init() {
	// 注册完整中文与常见国际字符集，彻底避免 QQ/163/企业邮箱 GBK/GB18030 邮件乱码。
	charset.RegisterEncoding("gb2312", simplifiedchinese.GB18030)
	charset.RegisterEncoding("gbk", simplifiedchinese.GB18030)
	charset.RegisterEncoding("gb18030", simplifiedchinese.GB18030)
	charset.RegisterEncoding("hz-gb-2312", simplifiedchinese.HZGB2312)
	charset.RegisterEncoding("big5", traditionalchinese.Big5)
	charset.RegisterEncoding("shift_jis", japanese.ShiftJIS)
	charset.RegisterEncoding("iso-2022-jp", japanese.ISO2022JP)
	charset.RegisterEncoding("euc-jp", japanese.EUCJP)
	charset.RegisterEncoding("euc-kr", korean.EUCKR)
	charset.RegisterEncoding("iso-8859-1", charmap.ISO8859_1)
	charset.RegisterEncoding("windows-1252", charmap.Windows1252)
}

var mimeWordDecoder = &mime.WordDecoder{
	CharsetReader: charset.Reader,
}

// DecodeHeader 解码 RFC 2047 邮件头（支持 UTF-8 / GBK / GB18030 / Big5 等编码）。
func DecodeHeader(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	decoded, err := mimeWordDecoder.DecodeHeader(raw)
	if err != nil {
		return raw
	}
	return decoded
}

// ParseAddress 解析 "姓名 <email@example.com>" 为展示名与纯邮箱地址。
func ParseAddress(raw string) (name, email string) {
	decoded := DecodeHeader(raw)
	if addr, err := mail.ParseAddress(decoded); err == nil {
		name = strings.TrimSpace(DecodeHeader(addr.Name))
		email = strings.TrimSpace(addr.Address)
		if name == "" {
			if at := strings.IndexByte(email, '@'); at > 0 {
				name = email[:at]
			} else {
				name = email
			}
		}
		return name, email
	}
	// 兜底提取尖括号内的邮箱
	if lt := strings.LastIndexByte(decoded, '<'); lt >= 0 {
		if gt := strings.IndexByte(decoded[lt:], '>'); gt > 1 {
			email = strings.TrimSpace(decoded[lt+1 : lt+gt])
			name = strings.Trim(strings.TrimSpace(decoded[:lt]), `"' `)
			if name == "" {
				name = email
			}
			return name, email
		}
	}
	return decoded, decoded
}

// ParseAddressList 解析多个收件人地址。
func ParseAddressList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if list, err := mail.ParseAddressList(DecodeHeader(raw)); err == nil {
		out := make([]string, 0, len(list))
		for _, a := range list {
			if a.Name != "" {
				out = append(out, fmt.Sprintf("%s <%s>", DecodeHeader(a.Name), a.Address))
			} else {
				out = append(out, a.Address)
			}
		}
		return out
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(DecodeHeader(p)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ParsedBody 保存解析完整 MIME 邮件后的正文、内联图片与附件列表。
type ParsedBody struct {
	Text        string
	HTML        string
	Attachments []Attachment
	InlineData  map[string]string // cid -> data:mime;base64,...
}

// ParseMIMEBody 解析任意 RFC 2822 / MIME 字节流，提取纯文本、HTML 正文、内联图片与附件元数据。
func ParseMIMEBody(raw []byte) ParsedBody {
	res := ParsedBody{InlineData: map[string]string{}}
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		res.Text = strings.TrimSpace(string(raw))
		return res
	}
	if entity == nil {
		return res
	}
	walkMIMEEntity(entity, &res, 0)
	// 将 HTML 中的 cid: 引用替换为 data URI，确保邮件内嵌图无需外网也能直接展示
	if res.HTML != "" && len(res.InlineData) > 0 {
		for cid, uri := range res.InlineData {
			res.HTML = strings.ReplaceAll(res.HTML, "cid:"+cid, uri)
			res.HTML = strings.ReplaceAll(res.HTML, "CID:"+cid, uri)
		}
	}
	if res.Text == "" && res.HTML != "" {
		res.Text = HTMLToPlainText(res.HTML)
	}
	return res
}

func walkMIMEEntity(e *message.Entity, out *ParsedBody, partIdx int) {
	if mr := e.MultipartReader(); mr != nil {
		idx := 0
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil && !message.IsUnknownCharset(err) {
				break
			}
			if p != nil {
				idx++
				walkMIMEEntity(p, out, partIdx*100+idx)
			}
		}
		return
	}

	ct, params, _ := e.Header.ContentType()
	ct = strings.ToLower(strings.TrimSpace(ct))
	if ct == "" {
		ct = "text/plain"
	}
	disp, dispParams, _ := e.Header.ContentDisposition()
	disp = strings.ToLower(strings.TrimSpace(disp))

	filename := DecodeHeader(dispParams["filename"])
	if filename == "" {
		filename = DecodeHeader(params["name"])
	}
	cid := strings.Trim(strings.TrimSpace(e.Header.Get("Content-ID")), "<>")

	data, _ := io.ReadAll(io.LimitReader(e.Body, 12<<20)) // 单 part 保护上限 12 MiB

	if disp == "attachment" || (filename != "" && ct != "text/plain" && ct != "text/html") {
		att := Attachment{
			ID:          fmt.Sprintf("part-%d", partIdx),
			Filename:    filename,
			ContentType: ct,
			Size:        int64(len(data)),
			ContentID:   cid,
			Inline:      disp == "inline" && cid != "",
		}
		if att.Filename == "" {
			att.Filename = "附件-" + att.ID
		}
		if att.Inline && strings.HasPrefix(ct, "image/") && len(data) <= 12<<20 {
			out.InlineData[cid] = fmt.Sprintf("data:%s;base64,%s", ct, base64.StdEncoding.EncodeToString(data))
		} else {
			out.Attachments = append(out.Attachments, att)
		}
		return
	}

	if cid != "" && strings.HasPrefix(ct, "image/") && len(data) <= 12<<20 {
		out.InlineData[cid] = fmt.Sprintf("data:%s;base64,%s", ct, base64.StdEncoding.EncodeToString(data))
		return
	}

	switch ct {
	case "text/plain":
		if out.Text == "" {
			out.Text = strings.TrimSpace(string(data))
		}
	case "text/html":
		if out.HTML == "" {
			out.HTML = strings.TrimSpace(string(data))
		}
	}
}

var (
	reMultiBlank = regexp.MustCompile(`\n{3,}`)
	reMultiSpace = regexp.MustCompile(`[ \t]{2,}`)
	reScriptTag  = regexp.MustCompile(`(?is)<(script|iframe|object|embed|form)[^>]*>.*?</(script|iframe|object|embed|form)>`)
	reSelfScript = regexp.MustCompile(`(?is)<(script|iframe|object|embed|meta\s+http-equiv=["']?refresh)[^>]*/?>`)
	reOnEvent    = regexp.MustCompile(`(?i)\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
)

// SanitizeHTML 清理潜在危险脚本、iframe 与事件属性，保留邮件原有美观排版。
func SanitizeHTML(raw string) string {
	s := reScriptTag.ReplaceAllString(raw, "")
	s = reSelfScript.ReplaceAllString(s, "")
	s = reOnEvent.ReplaceAllString(s, "")
	return s
}

// hasRichHTMLStyling 判断邮件 HTML 是否包含自带背景色、复杂表格或图片等富排版结构。
func hasRichHTMLStyling(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "<table") ||
		strings.Contains(lower, "bgcolor") ||
		strings.Contains(lower, "background:") ||
		strings.Contains(lower, "background-color") ||
		strings.Contains(lower, "<style") ||
		strings.Contains(lower, "<img")
}

// WrapEmailHTML 将邮件 HTML 包装为自适应深浅色、安全隔离、响应式宽度的完整阅读文档。
func WrapEmailHTML(rawHTML string, dark bool) string {
	return WrapEmailHTMLWithSeq(rawHTML, dark, 0)
}

// WrapEmailHTMLWithSeq 在安全包装的基础上附加带序号的零轮询 ResizeObserver 高度上报通道，
// 供原生 WKWebView 毫秒级精准适配正文高度，并自动隐藏加载失败的破图框与 1x1 追踪像素。
func WrapEmailHTMLWithSeq(rawHTML string, dark bool, seq uint64) string {
	return WrapEmailHTMLWithOptions(rawHTML, dark, seq, false)
}

// WrapEmailHTMLWithOptions 支持额外通过 CSP 隐私保护策略阻止加载远程外链图片与追踪像素。
func WrapEmailHTMLWithOptions(rawHTML string, dark bool, seq uint64, blockRemoteImages bool) string {
	clean := SanitizeHTML(rawHTML)
	rich := hasRichHTMLStyling(clean)
	imgSrcPolicy := "img-src 'self' data: https: http:;"
	if blockRemoteImages {
		imgSrcPolicy = "img-src 'self' data:;"
	}

	outerBg := "#FFFFFF"
	cardBg := "#FFFFFF"
	fg := "#171717"
	muted := "#595959"
	link := "#2563EB"
	border := "#EAEAEA"
	quoteBg := "#F8F9FB"
	colorScheme := "light"
	rootExtraCSS := "padding: 6px 4px 16px 4px;"
	darkOverrideCSS := ""

	scrollThumb := "rgba(100, 116, 139, 0.28)"
	scrollHover := "rgba(84, 98, 234, 0.56)"
	if dark {
		outerBg = "#1A1B1E"
		cardBg = "#1A1B1E"
		fg = "#E6E8EE"
		muted = "#9FA5B4"
		link = "#60A5FA"
		border = "#2D3039"
		quoteBg = "#22242B"
		scrollThumb = "rgba(148, 163, 184, 0.28)"
		scrollHover = "rgba(129, 140, 248, 0.62)"
		colorScheme = "dark"
		rootExtraCSS = "background: #1A1B1E; color: #E6E8EE; padding: 10px 6px 18px 6px;"
		if rich {
			darkOverrideCSS = `
  #plume-mail-root a { color: #60A5FA; }
  #plume-mail-root img { filter: brightness(0.92); }
`
		} else {
			darkOverrideCSS = `
  #plume-mail-root, #plume-mail-root p, #plume-mail-root div, #plume-mail-root span, #plume-mail-root li {
    color: #E6E8EE !important;
    background-color: transparent !important;
  }
  #plume-mail-root a { color: #60A5FA !important; }
`
		}
	}

	return fmt.Sprintf(`<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta name="color-scheme" content="%s">
<meta http-equiv="Content-Security-Policy" content="default-src 'self' data: https: http:; %s script-src 'nonce-plume-layout'; object-src 'none'; frame-src 'none'; style-src 'unsafe-inline' https: http:;">
<base target="_blank">
<style>
  html, body {
    margin: 0 !important;
    padding: 0 !important;
    height: auto !important;
    min-height: 0 !important;
    background: %s !important;
    color: %s;
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Helvetica Neue", sans-serif;
    font-size: 14.5px;
    line-height: 1.72;
    -webkit-font-smoothing: antialiased;
    overflow-x: hidden !important;
    overflow-y: hidden !important;
    word-break: break-word;
  }
  #plume-mail-root {
    display: flow-root;
    max-width: 100%%;
    box-sizing: border-box;
    overflow-x: auto;
    overflow-y: hidden;
    -webkit-overflow-scrolling: touch;
    background: %s;
    %s
  }
  .plume-table-scroll {
    max-width: 100%%;
    overflow-x: auto;
    overflow-y: hidden;
    -webkit-overflow-scrolling: touch;
    padding-bottom: 4px;
  }
  #plume-mail-root::-webkit-scrollbar,
  .plume-table-scroll::-webkit-scrollbar {
    height: 6px;
    width: 6px;
  }
  #plume-mail-root::-webkit-scrollbar-track,
  .plume-table-scroll::-webkit-scrollbar-track {
    background: transparent;
  }
  #plume-mail-root::-webkit-scrollbar-thumb,
  .plume-table-scroll::-webkit-scrollbar-thumb {
    background: %s;
    border-radius: 3px;
  }
  #plume-mail-root::-webkit-scrollbar-thumb:hover,
  .plume-table-scroll::-webkit-scrollbar-thumb:hover {
    background: %s;
  }
  img {
    max-width: 100%% !important;
    height: auto !important;
    border-radius: 6px;
  }
  a {
    color: %s;
    text-decoration: none;
  }
  a:hover {
    text-decoration: underline;
  }
  blockquote {
    margin: 10px 0;
    padding: 8px 14px;
    border-left: 3px solid %s;
    background: %s;
    color: %s;
    border-radius: 0 8px 8px 0;
  }
  pre, code {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 12.5px;
    white-space: pre-wrap;
    word-break: break-word;
  }
  hr {
    border: none;
    border-top: 1px solid %s;
    margin: 16px 0;
  }
  %s
</style>
</head>
<body>
<div id="plume-mail-root">%s</div>
<script nonce="plume-layout">
(() => {
  const seq = %d;
  let lastH = -1;
  function report() {
    const root = document.getElementById('plume-mail-root');
    if (!root) return;
    const rect = root.getBoundingClientRect();
    let maxB = rect.height;
    const kids = root.children;
    for (let i = 0; i < kids.length; i++) {
      const r = kids[i].getBoundingClientRect();
      const b = r.bottom - rect.top;
      if (b > maxB) maxB = b;
    }
    const h = Math.ceil(Math.max(rect.height, maxB, root.scrollHeight));
    if (h > 0 && h !== lastH) {
      lastH = h;
      document.title = 'plume-h:' + seq + ':' + h;
    }
  }
  function wrapWideTables(root) {
    if (!root) return;
    const tables = root.querySelectorAll('table');
    for (let i = 0; i < tables.length; i++) {
      const tbl = tables[i];
      if (!tbl.parentNode || (tbl.parentElement && tbl.parentElement.closest('table'))) continue;
      if (tbl.parentElement && tbl.parentElement.classList && tbl.parentElement.classList.contains('plume-table-scroll')) continue;
      const wrap = document.createElement('div');
      wrap.className = 'plume-table-scroll';
      tbl.parentNode.insertBefore(wrap, tbl);
      wrap.appendChild(tbl);
    }
  }
  function bindImages() {
    const imgs = document.querySelectorAll('img');
    for (let i = 0; i < imgs.length; i++) {
      const img = imgs[i];
      const hideBroken = () => { img.style.display = 'none'; report(); };
      const checkTiny = () => {
        if (img.naturalWidth <= 2 && img.naturalHeight <= 2) {
          img.style.display = 'none';
        }
        report();
      };
      img.addEventListener('error', hideBroken, { once: true });
      img.addEventListener('load', checkTiny, { once: true });
      if (img.complete) {
        if (img.naturalWidth === 0) {
          img.style.display = 'none';
        } else if (img.naturalWidth <= 2 && img.naturalHeight <= 2) {
          img.style.display = 'none';
        }
      }
    }
  }
  const isDark = %t;
  function parseRGB(str) {
    if (!str) return null;
    const m = str.match(/rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)(?:\s*,\s*([\d.]+))?\s*\)/i);
    if (!m) return null;
    return { r: +m[1], g: +m[2], b: +m[3], a: m[4] === undefined ? 1 : parseFloat(m[4]) };
  }
  function lum(c) {
    return (0.299 * c.r + 0.587 * c.g + 0.114 * c.b) / 255;
  }
  // Dark Reader 风格智能深色重映射：浅色背景融入深灰画布、暗字提亮保证高对比度，完整保留图片与深色按钮原色
  function adaptDarkReader(root) {
    if (!isDark || !root) return;
    const all = root.querySelectorAll('*');
    for (let i = 0; i < all.length; i++) {
      const el = all[i];
      const tag = el.tagName;
      if (tag === 'IMG' || tag === 'SVG' || tag === 'VIDEO' || tag === 'CANVAS' || tag === 'PICTURE') continue;
      const cs = getComputedStyle(el);
      const bg = parseRGB(cs.backgroundColor);
      let keptDarkBg = false;
      if (bg && bg.a > 0.08) {
        const l = lum(bg);
        const sat = (Math.max(bg.r, bg.g, bg.b) - Math.min(bg.r, bg.g, bg.b)) / 255;
        if (l > 0.88 && sat < 0.12) {
          el.style.setProperty('background-color', '#1A1B1E', 'important');
        } else if (l > 0.66 && sat < 0.16) {
          el.style.setProperty('background-color', '#23252C', 'important');
        } else if (l > 0.68) {
          // 淡彩背景卡片（如淡蓝/淡黄提醒条）转为柔和深透同色系
          el.style.setProperty('background-color', 'rgba(' + bg.r + ',' + bg.g + ',' + bg.b + ',0.16)', 'important');
        } else if (l < 0.45) {
          keptDarkBg = true;
        }
      }
      const fg = parseRGB(cs.color);
      if (fg && fg.a > 0.1 && !keptDarkBg) {
        const l = lum(fg);
        const isBlueish = fg.b > fg.r + 30 && fg.b > 110;
        if (tag === 'A' || isBlueish) {
          if (l < 0.58) el.style.setProperty('color', '#60A5FA', 'important');
        } else if (l < 0.25) {
          el.style.setProperty('color', '#E6E8EE', 'important');
        } else if (l < 0.52) {
          el.style.setProperty('color', '#B0B6C4', 'important');
        }
      }
      const bc = parseRGB(cs.borderTopColor);
      if (bc && bc.a > 0.1 && lum(bc) > 0.68) {
        el.style.setProperty('border-color', '#2E313B', 'important');
      }
    }
  }
  const root = document.getElementById('plume-mail-root');
  wrapWideTables(root);
  adaptDarkReader(root);
  if (root && typeof ResizeObserver !== 'undefined') {
    new ResizeObserver(() => report()).observe(root);
  }
  bindImages();
  report();
  window.addEventListener('load', () => { bindImages(); report(); }, { once: true });
})();
</script>
</body>
</html>`, colorScheme, imgSrcPolicy, outerBg, fg, cardBg, rootExtraCSS, scrollThumb, scrollHover, link, border, quoteBg, muted, border, darkOverrideCSS, clean, seq, dark)
}

// HTMLToPlainText 将 HTML 邮件转为干净易读的纯文本（用于列表预览、搜索索引与纯文本阅读模式）。
func HTMLToPlainText(raw string) string {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "head", "noscript", "title":
				return
			case "br":
				b.WriteByte('\n')
			case "p", "div", "tr", "li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote":
				b.WriteByte('\n')
			}
		}
		if n.Type == html.TextNode {
			txt := strings.ReplaceAll(n.Data, "\u00a0", " ")
			txt = strings.TrimSpace(txt)
			if txt != "" {
				b.WriteString(txt)
				b.WriteByte(' ')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "p", "div", "tr", "li", "h1", "h2", "h3", "blockquote":
				b.WriteByte('\n')
			}
		}
	}
	walk(doc)
	lines := strings.Split(b.String(), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(reMultiSpace.ReplaceAllString(line, " "))
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	res := strings.Join(cleaned, "\n")
	return strings.TrimSpace(reMultiBlank.ReplaceAllString(res, "\n\n"))
}

// BuildSnippet 从正文生成适合邮件列表单行展示的精简预览。
func BuildSnippet(snippet, bodyText, bodyHTML string) string {
	s := strings.TrimSpace(snippet)
	if s == "" {
		s = strings.TrimSpace(bodyText)
	}
	if s == "" && bodyHTML != "" {
		s = HTMLToPlainText(bodyHTML)
	}
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
	runes := []rune(s)
	if len(runes) > 96 {
		return string(runes[:96]) + "…"
	}
	return s
}

// BuildLocalSummary 使用零开销本地启发式算法提炼真实邮件的关键要点与建议回复芯片，
// 让每封真实收到的 Gmail / IMAP 邮件都开箱具备可用的 AI 摘要与快捷回复体验。
func BuildLocalSummary(msg *Message) (points []string, replies []string) {
	text := strings.TrimSpace(msg.BodyText)
	if text == "" && msg.BodyHTML != "" {
		text = HTMLToPlainText(msg.BodyHTML)
	}
	lines := strings.Split(text, "\n")
	for _, l := range lines {
		l = strings.TrimSpace(l)
		runes := []rune(l)
		if len(runes) < 12 {
			continue
		}
		if strings.HasPrefix(strings.ToLower(l), "http://") || strings.HasPrefix(strings.ToLower(l), "https://") {
			continue
		}
		if len(runes) > 76 {
			l = string(runes[:76]) + "…"
		}
		points = append(points, l)
		if len(points) >= 3 {
			break
		}
	}
	if len(points) == 0 {
		if msg.Snippet != "" {
			points = append(points, msg.Snippet)
		} else {
			points = append(points, fmt.Sprintf("来自 %s 的邮件：%s", msg.FromName, msg.Subject))
		}
	}
	if len(msg.Attachments) > 0 {
		points = append(points, fmt.Sprintf("包含 %d 个附件（%s）。", len(msg.Attachments), msg.Attachments[0].Filename))
	}

	fromLower := strings.ToLower(msg.FromEmail + " " + msg.FromName)
	isAutomated := strings.Contains(fromLower, "noreply") ||
		strings.Contains(fromLower, "no-reply") ||
		strings.Contains(fromLower, "donotreply") ||
		strings.Contains(fromLower, "notification") ||
		strings.Contains(fromLower, "support@") ||
		strings.Contains(fromLower, "info@") ||
		strings.Contains(fromLower, "team@") ||
		strings.Contains(fromLower, "newsletter") ||
		strings.Contains(fromLower, "billing@") ||
		strings.Contains(fromLower, "mailer")

	if isAutomated {
		return points, nil
	}

	lower := strings.ToLower(msg.Subject + " " + text)
	switch {
	case strings.Contains(lower, "meeting") || strings.Contains(lower, "会议") || strings.Contains(lower, "invite"):
		replies = []string{"收到，届时准时参加。", "时间可能需要调整，稍后与你确认。"}
	case strings.Contains(lower, "pull request") || strings.Contains(lower, "code review") || strings.Contains(lower, "代码评审") || strings.Contains(lower, "评审"):
		replies = []string{"收到，我尽快查看并反馈。", "已审阅，没有问题。"}
	case strings.Contains(lower, "invoice") || strings.Contains(lower, "账单") || strings.Contains(lower, "receipt"):
		replies = []string{"已收到账单，核对无误。"}
	default:
		replies = []string{"收到，感谢告知。", "好的，我这边尽快跟进。"}
	}
	return points, replies
}

// BuildRFC2822Message 构造符合标准 RFC 2822 的 UTF-8 邮件原始字节（无附件走单段纯文本，有附件自动封装 multipart/mixed）。
func BuildRFC2822Message(fromName, fromEmail string, req SendRequest) []byte {
	var b bytes.Buffer
	fromHeader := fromEmail
	if strings.TrimSpace(fromName) != "" {
		fromHeader = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", fromName), fromEmail)
	}
	fmt.Fprintf(&b, "From: %s\r\n", fromHeader)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(req.To, ", "))
	if len(req.Cc) > 0 {
		fmt.Fprintf(&b, "Cc: %s\r\n", strings.Join(req.Cc, ", "))
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", req.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	if strings.TrimSpace(req.InReplyTo) != "" {
		fmt.Fprintf(&b, "In-Reply-To: %s\r\n", strings.TrimSpace(req.InReplyTo))
	}
	if strings.TrimSpace(req.References) != "" {
		fmt.Fprintf(&b, "References: %s\r\n", strings.TrimSpace(req.References))
	}
	fmt.Fprintf(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "X-Mailer: Plume Mail\r\n")

	writeBase64Lines := func(dst *bytes.Buffer, raw []byte) {
		encoded := base64.StdEncoding.EncodeToString(raw)
		for i := 0; i < len(encoded); i += 76 {
			end := min(i+76, len(encoded))
			dst.WriteString(encoded[i:end])
			dst.WriteString("\r\n")
		}
	}

	// 读取有效本地附件
	type loadedAttach struct {
		filename string
		mimeType string
		data     []byte
	}
	var loaded []loadedAttach
	for _, att := range req.Attachments {
		raw, err := os.ReadFile(att.Path)
		if err != nil {
			continue
		}
		fname := strings.TrimSpace(att.Filename)
		if fname == "" {
			fname = filepath.Base(att.Path)
		}
		mt := strings.TrimSpace(att.MIMEType)
		if mt == "" {
			if byExt := mime.TypeByExtension(filepath.Ext(fname)); byExt != "" {
				mt = byExt
			} else {
				mt = "application/octet-stream"
			}
		}
		loaded = append(loaded, loadedAttach{filename: fname, mimeType: mt, data: raw})
	}

	if len(loaded) == 0 {
		fmt.Fprintf(&b, "Content-Type: text/plain; charset=UTF-8\r\n")
		fmt.Fprintf(&b, "Content-Transfer-Encoding: base64\r\n")
		fmt.Fprintf(&b, "\r\n")
		writeBase64Lines(&b, []byte(req.BodyText))
		return b.Bytes()
	}

	mw := multipart.NewWriter(&b)
	boundary := mw.Boundary()
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)

	// 第一部分：UTF-8 正文
	fmt.Fprintf(&b, "--%s\r\n", boundary)
	fmt.Fprintf(&b, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprintf(&b, "Content-Transfer-Encoding: base64\r\n\r\n")
	writeBase64Lines(&b, []byte(req.BodyText))

	// 其余部分：本地文件附件
	for _, att := range loaded {
		encName := mime.QEncoding.Encode("utf-8", att.filename)
		fmt.Fprintf(&b, "\r\n--%s\r\n", boundary)
		fmt.Fprintf(&b, "Content-Type: %s; name=%q\r\n", att.mimeType, encName)
		fmt.Fprintf(&b, "Content-Disposition: attachment; filename=%q\r\n", encName)
		fmt.Fprintf(&b, "Content-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Lines(&b, att.data)
	}
	fmt.Fprintf(&b, "\r\n--%s--\r\n", boundary)
	return b.Bytes()
}

// FormatMessageTimes 生成列表短时间、阅读区完整时间与中文详情时间。
func FormatMessageTimes(t time.Time) (short, full, cn string) {
	if t.IsZero() {
		return "", "", ""
	}
	local := t.Local()
	now := time.Now().Local()
	y1, m1, d1 := local.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		short = local.Format("15:04")
	case local.AddDate(0, 0, 1).Format("2006-01-02") == now.Format("2006-01-02"):
		short = "昨天"
	case y1 == y2:
		short = local.Format("01/02")
	default:
		short = local.Format("2006/01")
	}
	full = local.Format("2006/01/02 15:04")
	cn = fmt.Sprintf("%d年%d月%d日 %02d:%02d", y1, int(m1), d1, local.Hour(), local.Minute())
	return short, full, cn
}
