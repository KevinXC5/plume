package mail

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	stdhtml "html"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

var (
	mimeWordDecoder  = &mime.WordDecoder{CharsetReader: charset.Reader}
	rfcAddressParser = &mail.AddressParser{WordDecoder: mimeWordDecoder}
)

// DecodeHeader 解码 RFC 2047 邮件头（支持 UTF-8 / GBK / GB18030 / Big5 等编码，
// 并自动兼容直接写入原始 GBK/GB18030 字节的非规范企业系统邮件头）。
func DecodeHeader(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !utf8.ValidString(raw) {
		if decodedBytes, err := simplifiedchinese.GB18030.NewDecoder().Bytes([]byte(raw)); err == nil && len(decodedBytes) > 0 {
			raw = strings.TrimSpace(string(decodedBytes))
		}
	}
	decoded, err := mimeWordDecoder.DecodeHeader(raw)
	if err != nil {
		return raw
	}
	if !utf8.ValidString(decoded) {
		if decodedBytes, err := simplifiedchinese.GB18030.NewDecoder().Bytes([]byte(decoded)); err == nil && len(decodedBytes) > 0 {
			return strings.TrimSpace(string(decodedBytes))
		}
	}
	return decoded
}

// DecodeCharsetBytes 按指定字符集将原始文本字节流解码为 UTF-8 字符串，
// 兼容 GBK / GB18030 / Big5 等中文编码，并在未声明字符集且非合法 UTF-8 时回退 GB18030。
func DecodeCharsetBytes(raw []byte, charsetName string) string {
	if len(raw) == 0 {
		return ""
	}
	cs := strings.ToLower(strings.TrimSpace(charsetName))
	if cs != "" && cs != "utf-8" && cs != "utf8" && cs != "us-ascii" && cs != "ascii" {
		if r, err := charset.Reader(cs, bytes.NewReader(raw)); err == nil && r != nil {
			if decoded, rerr := io.ReadAll(r); rerr == nil && len(decoded) > 0 {
				return string(decoded)
			}
		}
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw); err == nil && len(decoded) > 0 {
		return string(decoded)
	}
	return string(raw)
}

// ParseAddress 解析 "姓名 <email@example.com>" 为展示名与纯邮箱地址。
func ParseAddress(raw string) (name, email string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" && utf8.ValidString(trimmed) {
		if addr, err := rfcAddressParser.Parse(trimmed); err == nil {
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
	}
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

// extractFromFromHeader 从原始 RFC 2822 邮件头按优先级（From → Sender → Reply-To → Return-Path）提取发件人，
// 用于在 IMAP ENVELOPE 遇到不规范企业系统邮件头返回空地址时兜底还原真实发件人。
func extractFromFromHeader(h message.Header) (name, email string) {
	for _, key := range []string{"From", "Sender", "Reply-To", "Return-Path"} {
		val := strings.TrimSpace(h.Get(key))
		if val == "" || val == "<>" {
			continue
		}
		n, em := ParseAddress(val)
		n = strings.Trim(strings.TrimSpace(n), `"'<> `)
		em = strings.Trim(strings.TrimSpace(em), `"'<> `)
		if n == "" && em == "" {
			continue
		}
		if name == "" {
			name = n
		}
		if email == "" && strings.Contains(em, "@") {
			email = em
		}
		if name != "" && email != "" {
			return name, email
		}
	}
	if name == "" {
		name = email
	}
	return name, email
}

// ParseAddressList 解析多个收件人地址。
func ParseAddressList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if utf8.ValidString(raw) {
		if list, err := rfcAddressParser.ParseList(raw); err == nil {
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

// ParsedBody 保存解析完整 MIME 邮件后的正文、内联图片、附件元数据、引用关系及原始邮件头中的发件人兜底信息。
type ParsedBody struct {
	Text                 string
	HTML                 string
	Attachments          []Attachment
	InlineData           map[string]string // cid -> data:mime;base64,...
	CompleteTextSections map[string]bool   // 已确认完整读到 MIME 分段边界的非附件文本分段（如 "1.1"、"1.2"）
	FromName             string
	FromEmail            string
	MessageID            string
	InReplyTo            string
	References           []string
	ListUnsubscribe      string
	ListUnsubscribePost  string
}

// NormalizeMessageIDToken 剥离 RFC 5322 Message-ID 外层尖括号与空白并统一小写，用于跨端稳定比对引用链。
func NormalizeMessageIDToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if lt := strings.IndexByte(s, '<'); lt >= 0 {
		if gt := strings.IndexByte(s[lt+1:], '>'); gt >= 0 {
			s = s[lt+1 : lt+1+gt]
		}
	}
	s = strings.Trim(strings.TrimSpace(s), "<>\"' \t\r\n")
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	return strings.ToLower(s)
}

// ExtractMessageIDTokens 从 In-Reply-To 或 References 邮件头提取去重保序的规范化 Message-ID 列表。
func ExtractMessageIDTokens(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	var (
		out  []string
		seen map[string]struct{}
	)
	add := func(cand string) {
		tok := NormalizeMessageIDToken(cand)
		if tok == "" {
			return
		}
		if seen == nil {
			seen = make(map[string]struct{}, 4)
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}

	// 优先提取所有标准 <...> 包裹的 Message-ID
	foundBracket := false
	rest := s
	for {
		lt := strings.IndexByte(rest, '<')
		if lt < 0 {
			break
		}
		after := rest[lt+1:]
		gt := strings.IndexByte(after, '>')
		if gt < 0 {
			break
		}
		foundBracket = true
		add(after[:gt])
		rest = after[gt+1:]
	}
	if foundBracket {
		return out
	}
	for _, f := range strings.Fields(s) {
		add(f)
	}
	return out
}

const (
	maxMIMEDepth             = 32
	maxInlineHTMLExpandBytes = 32 << 20
)

// mimePartCandidate 暂存遍历 MIME 树时遇到的候选附件/内嵌资源，
// 待整棵树遍历完拿到完整 HTML 后，再统一准确区分“正文内嵌图片”与“普通附件”。
type mimePartCandidate struct {
	partIdx         int
	partIDOverflow  bool
	section         string
	filename        string
	contentType     string
	disposition     string
	contentID       string
	contentLocation string
	inRelated       bool
	size            int64
	data            []byte
}

func sanitizeParsedAttachmentName(raw string) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	// 防止恶意邮件头通过路径分隔符或相对目录穿越
	s = strings.ReplaceAll(s, "\\", "/")
	base := filepath.Base(s)
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." {
		return ""
	}
	return base
}

func formatIMAPPartPath(path []int) string {
	if len(path) == 0 {
		return ""
	}
	if len(path) == 1 {
		return strconv.Itoa(path[0])
	}
	var b strings.Builder
	for i, n := range path {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(strconv.Itoa(n))
	}
	return b.String()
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
	res.FromName, res.FromEmail = extractFromFromHeader(entity.Header)
	if mids := ExtractMessageIDTokens(entity.Header.Get("Message-ID")); len(mids) > 0 {
		res.MessageID = mids[0]
	}
	if irts := ExtractMessageIDTokens(entity.Header.Get("In-Reply-To")); len(irts) > 0 {
		res.InReplyTo = irts[0]
	}
	res.References = ExtractMessageIDTokens(entity.Header.Get("References"))
	if res.InReplyTo != "" && !slices.Contains(res.References, res.InReplyTo) {
		res.References = append(res.References, res.InReplyTo)
	}
	res.ListUnsubscribe = strings.TrimSpace(entity.Header.Get("List-Unsubscribe"))
	res.ListUnsubscribePost = strings.TrimSpace(entity.Header.Get("List-Unsubscribe-Post"))
	var candidates []mimePartCandidate
	walkMIMEEntity(entity, &res, &candidates, 0, false, nil, false, false, 0)

	// 统一处理图片内嵌与普通附件：
	// 1. 凡是被 HTML 通过 cid: 或 Content-Location 引用的图片（无论 Content-Disposition 是 inline、空还是 Foxmail/企业邮常见的 attachment），
	//    一律转为 data URI 直接嵌入正文，不作为普通附件展示；
	// 2. 显式声明 Content-Disposition: inline 的图片即使 HTML 未显式写 cid:（如 Apple Mail / 纯文本插图），也直接追加展示在正文中；
	// 3. 其余未被引用的普通文件与独立图片附件保留在 Attachments 中。
	type extraInlineImg struct {
		alt     string
		dataURI string
	}
	var extraInline []extraInlineImg

	for _, c := range candidates {
		imgCT := resolveImageContentType(c.contentType, c.filename)
		canEmbed := imgCT != "" && len(c.data) > 0 && len(c.data) <= 12<<20
		if canEmbed {
			dataURI := fmt.Sprintf("data:%s;base64,%s", imgCT, base64.StdEncoding.EncodeToString(c.data))
			embedded := false
			if res.HTML != "" && c.contentID != "" {
				if updated, ok := replaceCIDInHTML(res.HTML, c.contentID, dataURI); ok {
					res.HTML = updated
					res.InlineData[c.contentID] = dataURI
					embedded = true
				}
			}
			if !embedded && res.HTML != "" && c.contentLocation != "" {
				if updated, ok := replaceLocationInHTML(res.HTML, c.contentLocation, dataURI); ok {
					res.HTML = updated
					if c.contentID != "" {
						res.InlineData[c.contentID] = dataURI
					}
					embedded = true
				}
			}
			if embedded {
				continue
			}
			// 显式 inline（且未在 HTML 中用 cid: 引用）的图片直接展示在正文中，避免落入附件栏
			if c.disposition == "inline" {
				if c.contentID != "" {
					res.InlineData[c.contentID] = dataURI
				}
				extraInline = append(extraInline, extraInlineImg{
					alt:     c.filename,
					dataURI: dataURI,
				})
				continue
			}
		}

		// 保留为普通附件（清空已确认未被 HTML 引用的 ContentID，避免触发旧缓存自愈重拉循环）
		attID := fmt.Sprintf("part-%d", c.partIdx)
		if c.partIDOverflow || c.partIdx < 0 {
			attID = "sec-" + c.section
		}
		attSize := c.size
		if attSize == 0 && len(c.data) > 0 {
			attSize = int64(len(c.data))
		}
		att := Attachment{
			ID:          attID,
			Section:     c.section,
			Filename:    c.filename,
			ContentType: c.contentType,
			Size:        attSize,
			Inline:      false,
		}
		if att.Filename == "" {
			if c.contentType == "message/rfc822" {
				att.Filename = "forwarded-" + att.ID + ".eml"
			} else {
				att.Filename = "附件-" + att.ID
			}
		}
		res.Attachments = append(res.Attachments, att)
	}

	if len(extraInline) > 0 {
		var imgBlocks strings.Builder
		for _, img := range extraInline {
			alt := stdhtml.EscapeString(img.alt)
			imgBlocks.WriteString(`<div style="margin-top:12px;"><img src="`)
			imgBlocks.WriteString(img.dataURI)
			imgBlocks.WriteString(`" alt="`)
			imgBlocks.WriteString(alt)
			imgBlocks.WriteString(`" style="max-width:100%;height:auto;border-radius:6px;"></div>`)
		}
		if res.HTML == "" {
			if strings.TrimSpace(res.Text) != "" {
				res.HTML = `<div style="white-space:pre-wrap;">` + stdhtml.EscapeString(res.Text) + `</div>` + imgBlocks.String()
			} else {
				res.HTML = imgBlocks.String()
			}
		} else {
			res.HTML = appendHTMLBeforeBodyClose(res.HTML, imgBlocks.String())
		}
	}

	if res.Text == "" && res.HTML != "" {
		res.Text = HTMLToPlainText(res.HTML)
	}
	return res
}

func walkMIMEEntity(e *message.Entity, out *ParsedBody, candidates *[]mimePartCandidate, partIdx int, partOverflow bool, partPath []int, inRelated, inAlternative bool, depth int) ([]string, bool) {
	if depth > maxMIMEDepth {
		return nil, false
	}
	ct, params, _ := e.Header.ContentType()
	ct = strings.ToLower(strings.TrimSpace(ct))

	if mr := e.MultipartReader(); mr != nil {
		childRelated := inRelated || ct == "multipart/related"
		childAlternative := ct == "multipart/alternative"
		idx := 0
		var (
			allComplete  []string
			prevSections []string
			prevClean    bool
		)
		commitPrev := func() {
			if prevClean && len(prevSections) > 0 {
				if out.CompleteTextSections == nil {
					out.CompleteTextSections = make(map[string]bool)
				}
				for _, sec := range prevSections {
					out.CompleteTextSections[sec] = true
				}
				allComplete = append(allComplete, prevSections...)
			}
			prevSections = nil
			prevClean = false
		}
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				// 抵达合法的 multipart 闭合边界，确认上一个子段完整未截断
				commitPrev()
				return allComplete, true
			}
			if err != nil && !message.IsUnknownCharset(err) {
				// 原始字节流在当前位置截断，不能把上一个子段标记为完整
				return allComplete, false
			}
			// 已进入下一子段，说明上一个子段已完整抵达其结束边界
			commitPrev()
			if p != nil {
				idx++
				childPath := append(slices.Clone(partPath), idx)
				nextOverflow := partOverflow || len(childPath) > 8 || partIdx > (1<<50)/100
				nextIdx := 0
				if !nextOverflow {
					nextIdx = partIdx*100 + idx
				}
				prevSections, prevClean = walkMIMEEntity(p, out, candidates, nextIdx, nextOverflow, childPath, childRelated, childAlternative, depth+1)
			}
		}
	}

	if ct == "" {
		ct = "text/plain"
	}
	disp, dispParams, _ := e.Header.ContentDisposition()
	disp = strings.ToLower(strings.TrimSpace(disp))

	filename := sanitizeParsedAttachmentName(DecodeHeader(dispParams["filename"]))
	if filename == "" {
		filename = sanitizeParsedAttachmentName(DecodeHeader(params["name"]))
	}
	cid := strings.Trim(strings.TrimSpace(e.Header.Get("Content-ID")), "<>")
	cloc := strings.TrimSpace(e.Header.Get("Content-Location"))

	isAttachmentOrResource := disp == "attachment" ||
		ct == "message/rfc822" ||
		(filename != "" && ct != "text/plain" && ct != "text/html") ||
		strings.HasPrefix(ct, "image/") ||
		(cid != "" && ct != "text/plain" && ct != "text/html")

	const maxPartBytes = 12 << 20 // 单 part 保护上限 12 MiB
	if isAttachmentOrResource {
		secPath := partPath
		if len(secPath) == 0 {
			secPath = []int{1}
		}
		imgCT := resolveImageContentType(ct, filename)
		var (
			data     []byte
			size     int64
			readErr  error
			hitLimit bool
		)
		if imgCT != "" {
			// 仅可内嵌位图才需要读入字节以做 cid:/inline 嵌入；普通文档附件流式计数即可，避免单封邮件滞留数百 MB 堆内存
			data, readErr = io.ReadAll(io.LimitReader(e.Body, maxPartBytes+1))
			hitLimit = len(data) > maxPartBytes
			if hitLimit {
				data = data[:maxPartBytes]
			}
			size = int64(len(data))
		} else {
			n, cerr := io.Copy(io.Discard, io.LimitReader(e.Body, maxAttachmentDownloadBytes+1))
			readErr = cerr
			hitLimit = n > maxAttachmentDownloadBytes
			if hitLimit {
				n = maxAttachmentDownloadBytes
			}
			size = n
		}
		*candidates = append(*candidates, mimePartCandidate{
			partIdx:         partIdx,
			partIDOverflow:  partOverflow,
			section:         formatIMAPPartPath(secPath),
			filename:        filename,
			contentType:     ct,
			disposition:     disp,
			contentID:       cid,
			contentLocation: cloc,
			inRelated:       inRelated,
			size:            size,
			data:            data,
		})
		return nil, readErr == nil && !hitLimit
	}

	data, readErr := io.ReadAll(io.LimitReader(e.Body, maxPartBytes+1))
	hitLimit := len(data) > maxPartBytes
	if hitLimit {
		data = data[:maxPartBytes]
	}

	decodeBodyText := func(raw []byte) string {
		if utf8.Valid(raw) {
			return strings.TrimSpace(string(raw))
		}
		return strings.TrimSpace(DecodeCharsetBytes(raw, params["charset"]))
	}

	captured := false
	switch ct {
	case "text/plain":
		chunk := decodeBodyText(data)
		if chunk != "" {
			if out.Text == "" {
				out.Text = chunk
				captured = true
			} else if !inAlternative {
				// multipart/mixed 中合并多段纯文本（如企业安全网关警示段 + 真实正文），避免丢正文
				out.Text = out.Text + "\n\n" + chunk
				captured = true
			}
		}
	case "text/html":
		chunk := decodeBodyText(data)
		if chunk != "" {
			if out.HTML == "" {
				out.HTML = chunk
				captured = true
			} else if !inAlternative {
				// multipart/mixed 中合并多段 HTML 正文，避免安全网关首段横幅吞掉后续真实正文
				out.HTML = appendHTMLBeforeBodyClose(out.HTML, "<div>"+chunk+"</div>")
				captured = true
			}
		}
	}
	if captured && len(partPath) > 0 && readErr == nil && !hitLimit {
		return []string{formatIMAPPartPath(partPath)}, true
	}
	return nil, readErr == nil && !hitLimit
}

// resolveImageContentType 返回安全的位图 image/* MIME 类型，兼容部分客户端将内嵌图片标为 application/octet-stream 的情况。
// 明确排除 image/svg+xml 等可携带脚本的活跃文档格式。
func resolveImageContentType(ct, filename string) string {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if strings.HasPrefix(ct, "image/") {
		if IsSafeInlineImageContentType(ct) {
			return ct
		}
		return ""
	}
	if ct != "" && ct != "application/octet-stream" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".avif":
		return "image/avif"
	case ".ico":
		return "image/x-icon"
	case ".tif", ".tiff":
		return "image/tiff"
	}
	return ""
}

// replaceCIDInHTML 在 HTML 中大小写不敏感地替换 cid:<id> 引用（兼容 URL 编码与常见属性边界）。
func replaceCIDInHTML(htmlStr, cid, dataURI string) (string, bool) {
	cid = strings.Trim(strings.TrimSpace(cid), "<>")
	if htmlStr == "" || cid == "" {
		return htmlStr, false
	}
	seen := map[string]bool{}
	var variants []string
	addVariant := func(v string) {
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		variants = append(variants, regexp.QuoteMeta(v))
	}
	addVariant(cid)
	addVariant(url.PathEscape(cid))
	addVariant(url.QueryEscape(cid))

	pattern := `(?i)cid:(?:` + strings.Join(variants, "|") + `)(?:["'\s)>]|$)`
	re, err := regexp.Compile(pattern)
	if err != nil {
		return htmlStr, false
	}
	locs := re.FindAllStringIndex(htmlStr, -1)
	if len(locs) == 0 {
		return htmlStr, false
	}
	// 防止恶意邮件重复引用数百次同一大图触发数 GB 内存放大 OOM
	maxAllowed := len(locs)
	if len(dataURI) > 0 && int64(len(htmlStr))+int64(len(locs))*int64(len(dataURI)) > maxInlineHTMLExpandBytes {
		budget := maxInlineHTMLExpandBytes - len(htmlStr)
		if budget < len(dataURI) {
			return htmlStr, false
		}
		maxAllowed = budget / len(dataURI)
		if maxAllowed <= 0 {
			return htmlStr, false
		}
		locs = locs[:maxAllowed]
	}
	var sb strings.Builder
	sb.Grow(len(htmlStr) + len(locs)*len(dataURI))
	last := 0
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		// 若末尾包含分隔符（引号/空白/右括号/右尖括号），将其保留在替换之后
		replaceEnd := end
		if end > start {
			tail := htmlStr[end-1]
			if tail == '"' || tail == '\'' || tail == ')' || tail == '>' || tail == ' ' || tail == '\t' || tail == '\r' || tail == '\n' {
				replaceEnd = end - 1
			}
		}
		sb.WriteString(htmlStr[last:start])
		sb.WriteString(dataURI)
		last = replaceEnd
	}
	sb.WriteString(htmlStr[last:])
	return sb.String(), true
}

// replaceLocationInHTML 替换 HTML 中通过 Content-Location 引用的内嵌图片地址。
func replaceLocationInHTML(htmlStr, location, dataURI string) (string, bool) {
	location = strings.TrimSpace(location)
	if htmlStr == "" || location == "" {
		return htmlStr, false
	}
	re, err := regexp.Compile(`(?i)(src\s*=\s*)(["'])` + regexp.QuoteMeta(location) + `(["'])`)
	if err != nil {
		return htmlStr, false
	}
	locs := re.FindAllStringSubmatchIndex(htmlStr, -1)
	if len(locs) == 0 {
		return htmlStr, false
	}
	if len(dataURI) > 0 && int64(len(htmlStr))+int64(len(locs))*int64(len(dataURI)) > maxInlineHTMLExpandBytes {
		budget := maxInlineHTMLExpandBytes - len(htmlStr)
		if budget < len(dataURI) {
			return htmlStr, false
		}
		maxAllowed := budget / len(dataURI)
		if maxAllowed <= 0 {
			return htmlStr, false
		}
		locs = locs[:maxAllowed]
	}
	var sb strings.Builder
	sb.Grow(len(htmlStr) + len(locs)*len(dataURI))
	last := 0
	for _, m := range locs {
		// m[0]:m[1] 整体匹配；m[2]:m[3] src=；m[4]:m[5] 开引号；m[6]:m[7] 闭引号
		sb.WriteString(htmlStr[last:m[5]])
		sb.WriteString(dataURI)
		last = m[6]
	}
	sb.WriteString(htmlStr[last:])
	return sb.String(), true
}

// lastIndexFoldASCII 在原串字节坐标系下反向查找纯 ASCII 子串（大小写不敏感），
// 避免 strings.ToLower 遇到变长 Unicode（如土耳其语 İ）后字节偏移错位引发切片越界 panic。
func lastIndexFoldASCII(s, needleLower string) int {
	nLen := len(needleLower)
	if nLen == 0 || len(s) < nLen {
		return -1
	}
	for i := len(s) - nLen; i >= 0; i-- {
		matched := true
		for j := 0; j < nLen; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needleLower[j] {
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

func appendHTMLBeforeBodyClose(htmlStr, fragment string) string {
	if idx := lastIndexFoldASCII(htmlStr, "</body>"); idx >= 0 {
		return htmlStr[:idx] + fragment + htmlStr[idx:]
	}
	return htmlStr + fragment
}

var (
	reMultiBlank  = regexp.MustCompile(`\n{3,}`)
	reMultiSpace  = regexp.MustCompile(`[ \t]{2,}`)
	reStyleBlock  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reBodyExtract = regexp.MustCompile(`(?is)<body[^>]*>(.*)</body>`)
	reHeadBlock   = regexp.MustCompile(`(?is)<head[^>]*>.*?</head>`)
	reHTMLShell   = regexp.MustCompile(`(?is)<!doctype[^>]*>|</?html[^>]*>|</?body[^>]*>`)
)

// maskLargeBitmapDataURIs 将超长位图 data:image/...;base64,... 临时替换为极短占位符，
// 避免正则清洗与小写转换在数十 MB Base64 负载上做无效扫描与内存拷贝，同时避免误伤 Base64 内容。
func maskLargeBitmapDataURIs(raw string) (string, []string) {
	if len(raw) < 8192 {
		return raw, nil
	}
	var (
		b     strings.Builder
		spans []string
		last  int
	)
	n := len(raw)
	for i := 0; i < n; {
		// 快速寻找 'd' 或 'D' 开头的 "data:image/"
		rel := strings.IndexAny(raw[i:], "dD")
		if rel < 0 {
			break
		}
		pos := i + rel
		if pos+11 > n || !strings.EqualFold(raw[pos:pos+11], "data:image/") {
			i = pos + 1
			continue
		}
		// 仅保护常见位图类型，不跳过 svg 等潜在含脚本标记的格式
		semi := strings.IndexByte(raw[pos+11:min(n, pos+40)], ';')
		if semi <= 0 {
			i = pos + 11
			continue
		}
		subtype := strings.ToLower(raw[pos+11 : pos+11+semi])
		switch subtype {
		case "png", "jpeg", "jpg", "gif", "webp", "bmp", "avif", "x-icon", "vnd.microsoft.icon", "tiff":
		default:
			i = pos + 11 + semi
			continue
		}
		b64PrefixStart := pos + 11 + semi
		if b64PrefixStart+8 > n || !strings.EqualFold(raw[b64PrefixStart:b64PrefixStart+8], ";base64,") {
			i = b64PrefixStart
			continue
		}
		j := b64PrefixStart + 8
		for j < n {
			c := raw[j]
			if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
				c == '+' || c == '/' || c == '=' || c == '\r' || c == '\n' || c == '\t' || c == ' ' {
				j++
				continue
			}
			break
		}
		if j-(b64PrefixStart+8) >= 4096 {
			if b.Len() == 0 {
				b.Grow(min(len(raw), 65536))
			}
			b.WriteString(raw[last:pos])
			token := fmt.Sprintf("__PLUME_B64_MASK_%d__", len(spans))
			b.WriteString(token)
			spans = append(spans, raw[pos:j])
			last = j
		}
		i = j
	}
	if len(spans) == 0 {
		return raw, nil
	}
	b.WriteString(raw[last:])
	return b.String(), spans
}

func unmaskLargeBitmapDataURIs(skeleton string, spans []string) string {
	if len(spans) == 0 {
		return skeleton
	}
	extra := 0
	for _, sp := range spans {
		extra += len(sp)
	}
	var b strings.Builder
	b.Grow(len(skeleton) + extra)
	rest := skeleton
	for i, sp := range spans {
		token := fmt.Sprintf("__PLUME_B64_MASK_%d__", i)
		idx := strings.Index(rest, token)
		if idx < 0 {
			continue
		}
		b.WriteString(rest[:idx])
		b.WriteString(sp)
		rest = rest[idx+len(token):]
	}
	b.WriteString(rest)
	return b.String()
}

// RewriteInlineImageRefs 将 HTML 中的 plume-img://<64hex> 占位符替换为指定路径前缀（如 /inline-img/），
// 供原生 WebView 通过同源自定义协议流式加载原始二进制图片。
func RewriteInlineImageRefs(rawHTML, prefix string) string {
	if prefix == "" || !strings.Contains(rawHTML, InlineImageRefPrefix) {
		return rawHTML
	}
	var b strings.Builder
	b.Grow(len(rawHTML))
	rest := rawHTML
	changed := false
	for {
		idx := strings.Index(rest, InlineImageRefPrefix)
		if idx < 0 {
			break
		}
		after := rest[idx+len(InlineImageRefPrefix):]
		if len(after) >= 64 {
			cand := strings.ToLower(after[:64])
			if IsValidInlineImageHash(cand) {
				b.WriteString(rest[:idx])
				b.WriteString(prefix)
				b.WriteString(cand)
				rest = after[64:]
				changed = true
				continue
			}
		}
		b.WriteString(rest[:idx+len(InlineImageRefPrefix)])
		rest = after
	}
	if !changed {
		return rawHTML
	}
	b.WriteString(rest)
	return b.String()
}

// dangerousEmailTags 邮件正文中必须整棵移除的高危标签（彻底封堵 XSS、rawtext 拼合绕过、元刷新、表单劫持与 base 劫持）。
var dangerousEmailTags = map[string]struct{}{
	"script":           {},
	"iframe":           {},
	"frame":            {},
	"frameset":         {},
	"object":           {},
	"embed":            {},
	"applet":           {},
	"form":             {},
	"base":             {},
	"meta":             {},
	"link":             {},
	"title":            {},
	"noembed":          {},
	"noframes":         {},
	"noscript":         {},
	"xmp":              {},
	"plaintext":        {},
	"template":         {},
	"foreignobject":    {},
	"animate":          {},
	"animatemotion":    {},
	"animatetransform": {},
	"set":              {},
}

// isSafeEmailLinkURL 校验跳转/引用类属性（href/action/cite 等），阻断危险协议与同源内部图片路径导航。
func isSafeEmailLinkURL(raw string) bool {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	norm := strings.ToLower(b.String())
	if norm == "" || strings.HasPrefix(norm, "#") {
		return true
	}
	if strings.HasPrefix(norm, InlineImageRefPrefix) ||
		strings.HasPrefix(norm, InlineImageURLPathPrefix) ||
		strings.HasPrefix(norm, "plume-mail://") ||
		strings.HasPrefix(norm, "http://plume-mail.localhost") ||
		strings.HasPrefix(norm, "https://plume-mail.localhost") ||
		strings.HasPrefix(norm, "https://plume.local") ||
		strings.HasPrefix(norm, "http://plume.local") ||
		strings.HasPrefix(norm, "cid:") ||
		strings.HasPrefix(norm, "data:") {
		return false
	}
	for _, allowed := range []string{"http://", "https://", "mailto:", "tel:"} {
		if strings.HasPrefix(norm, allowed) {
			return true
		}
	}
	return !strings.Contains(norm, ":")
}

// stripCSSCommentsAndEscapes 剥离 CSS 注释与简单反斜杠转义，用于抵御 pos/**/ition、\69 mport 等绕过。
func stripCSSCommentsAndEscapes(raw string) string {
	var noComment strings.Builder
	noComment.Grow(len(raw))
	for i := 0; i < len(raw); {
		if i+1 < len(raw) && raw[i] == '/' && raw[i+1] == '*' {
			end := strings.Index(raw[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 2
			continue
		}
		noComment.WriteByte(raw[i])
		i++
	}
	s := noComment.String()
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			j := i + 1
			hexVal := 0
			hexLen := 0
			for j < len(s) && hexLen < 6 {
				c := s[j]
				var d int
				switch {
				case c >= '0' && c <= '9':
					d = int(c - '0')
				case c >= 'a' && c <= 'f':
					d = int(c-'a') + 10
				case c >= 'A' && c <= 'F':
					d = int(c-'A') + 10
				default:
					d = -1
				}
				if d < 0 {
					break
				}
				hexVal = hexVal*16 + d
				hexLen++
				j++
			}
			if hexLen > 0 {
				if j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\r' || s[j] == '\n' || s[j] == '\f') {
					j++
				}
				if hexVal > 0 && hexVal <= 0x10FFFF {
					out.WriteRune(rune(hexVal))
				}
				i = j
				continue
			}
			out.WriteByte(s[i+1])
			i += 2
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

var (
	reEmailCSSDanger     = regexp.MustCompile(`(?i)(?:@import|expression\s*\(|javascript\s*:|vbscript\s*:|behavior\s*:|-moz-binding\s*:|data\s*:\s*(?:text/html|image/svg))`)
	reEmailCSSFixedPos   = regexp.MustCompile(`(?i)\bposition\s*:\s*(?:fixed|sticky)\b`)
	reEmailCSSImportRule = regexp.MustCompile(`(?i)@import\b[^;{}]*(?:;|$)`)
	reEmailCSSUnsafeDecl = regexp.MustCompile(`(?i)(?:^|[;{])\s*(?:position\s*:\s*(?:fixed|sticky)|(?:behavior|-moz-binding)\s*:[^;{}]*|[^;{}]*(?:expression\s*\(|javascript\s*:|vbscript\s*:|data\s*:\s*(?:text/html|image/svg))[^;{}]*)`)
)

// sanitizeEmailInlineStyle 清理邮件元素的内联 style 属性，抵御 CSS 注释/转义绕过与全屏覆盖伪造，保留正常排版样式。
func sanitizeEmailInlineStyle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	norm := stripCSSCommentsAndEscapes(s)
	parts := strings.Split(norm, ";")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		decl := strings.TrimSpace(part)
		if decl == "" {
			continue
		}
		if reEmailCSSDanger.MatchString(decl) || reEmailCSSFixedPos.MatchString(decl) {
			continue
		}
		kept = append(kept, decl)
	}
	return strings.Join(kept, "; ")
}

// sanitizeEmailCSSBlock 清理邮件 <style> 标签内容，阻断 @import、fixed/sticky 覆盖与危险脚本表达式，同时保留原邮件排版规则。
func sanitizeEmailCSSBlock(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	norm := stripCSSCommentsAndEscapes(raw)
	norm = reEmailCSSImportRule.ReplaceAllString(norm, "")
	norm = reEmailCSSUnsafeDecl.ReplaceAllStringFunc(norm, func(match string) string {
		if strings.HasPrefix(match, "{") {
			return "{"
		}
		if strings.HasPrefix(match, ";") {
			return ";"
		}
		return ""
	})
	return strings.TrimSpace(norm)
}

// isSafeEmailURL 校验邮件属性中的 URL 协议，阻断 javascript:/vbscript:/data:text/html/SVG 脚本等攻击向量。
func isSafeEmailURL(raw string) bool {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	norm := strings.ToLower(b.String())
	if norm == "" || strings.HasPrefix(norm, "#") || strings.HasPrefix(norm, "/") || strings.HasPrefix(norm, "__plume_b64_mask_") {
		return true
	}
	for _, allowed := range []string{
		"http://",
		"https://",
		"mailto:",
		"tel:",
		"cid:",
		"plume-img://",
		"data:image/png;",
		"data:image/jpeg;",
		"data:image/jpg;",
		"data:image/gif;",
		"data:image/webp;",
		"data:image/bmp;",
		"data:image/avif;",
		"data:image/x-icon;",
		"data:image/vnd.microsoft.icon;",
		"data:image/tiff;",
	} {
		if strings.HasPrefix(norm, allowed) {
			return true
		}
	}
	// 不含协议分隔符的相对路径放行；含未知/危险协议（如 javascript:、vbscript:、data:text/html）一律拒绝
	return !strings.Contains(norm, ":")
}

func isSafeEmailSrcset(raw string) bool {
	for _, entry := range strings.Split(raw, ",") {
		fields := strings.Fields(strings.TrimSpace(entry))
		if len(fields) == 0 {
			continue
		}
		if !isSafeEmailURL(fields[0]) {
			return false
		}
	}
	return true
}

// isValidEmailTagName 仅允许标准 ASCII 字母、数字与连字符构成的 HTML 标签名，
// 防止 HTML5 解析器将 `<scr<script>` 等畸形输入保留为含 `<` 的自定义元素。
func isValidEmailTagName(tag string) bool {
	if tag == "" {
		return false
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// sanitizeDOMNode 递归净化 HTML DOM 节点：剥除危险/畸形标签子树、事件处理器属性、nonce 与不安全协议 URL。
func sanitizeDOMNode(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.ElementNode:
			tag := strings.ToLower(c.Data)
			if _, blocked := dangerousEmailTags[tag]; blocked || !isValidEmailTagName(tag) {
				n.RemoveChild(c)
				c = next
				continue
			}
			if len(c.Attr) > 0 {
				kept := c.Attr[:0]
				for _, a := range c.Attr {
					key := strings.ToLower(strings.TrimSpace(a.Key))
					if strings.HasPrefix(key, "on") || key == "nonce" || key == "srcdoc" || key == "formaction" {
						continue
					}
					switch key {
					case "href", "action", "cite", "codebase", "data", "xlink:href":
						if !isSafeEmailLinkURL(a.Val) {
							continue
						}
					case "src", "background", "poster":
						if !isSafeEmailURL(a.Val) {
							continue
						}
					case "style":
						cleanSt := sanitizeEmailInlineStyle(a.Val)
						if cleanSt == "" {
							continue
						}
						a.Val = cleanSt
					case "srcset":
						if !isSafeEmailSrcset(a.Val) {
							continue
						}
					}
					kept = append(kept, a)
				}
				c.Attr = kept
			}
			if tag == "style" {
				var cssBuf strings.Builder
				for sc := c.FirstChild; sc != nil; sc = sc.NextSibling {
					if sc.Type == html.TextNode {
						cssBuf.WriteString(sc.Data)
					}
				}
				cleanCSS := sanitizeEmailCSSBlock(cssBuf.String())
				for sc := c.FirstChild; sc != nil; {
					sNext := sc.NextSibling
					c.RemoveChild(sc)
					sc = sNext
				}
				if cleanCSS == "" {
					n.RemoveChild(c)
					c = next
					continue
				}
				c.AppendChild(&html.Node{Type: html.TextNode, Data: cleanCSS})
				c = next
				continue
			}
			sanitizeDOMNode(c)
		case html.CommentNode:
			// 移除 HTML 注释，避免条件注释或解析差异被利用
			n.RemoveChild(c)
		default:
			sanitizeDOMNode(c)
		}
		c = next
	}
}

func findHTMLNode(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && strings.EqualFold(n.Data, tag) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findHTMLNode(c, tag); found != nil {
			return found
		}
	}
	return nil
}

// sanitizeHTMLDOM 基于标准 HTML5 DOM 解析器清洗恶意标签与属性，彻底杜绝正则拼合绕过。
func sanitizeHTMLDOM(skeleton string) string {
	doc, err := html.Parse(strings.NewReader(skeleton))
	if err != nil {
		return stdhtml.EscapeString(skeleton)
	}
	sanitizeDOMNode(doc)

	var buf bytes.Buffer
	buf.Grow(len(skeleton))
	if head := findHTMLNode(doc, "head"); head != nil {
		for c := head.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "style") {
				_ = html.Render(&buf, c)
			}
		}
	}
	if body := findHTMLNode(doc, "body"); body != nil {
		for c := body.FirstChild; c != nil; c = c.NextSibling {
			_ = html.Render(&buf, c)
		}
	}
	return buf.String()
}

// generateCSPNonce 为每次邮件阅读器文档渲染生成 128-bit 随机密码学 Nonce，防止静态 Nonce 被恶意脚本命中。
func generateCSPNonce() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("plume-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// SanitizeHTML 基于 DOM 解析清理潜在危险脚本、iframe、事件属性与危险协议 URL，保留邮件原有美观排版。
func SanitizeHTML(raw string) string {
	skeleton, spans := maskLargeBitmapDataURIs(raw)
	s := sanitizeHTMLDOM(skeleton)
	return unmaskLargeBitmapDataURIs(s, spans)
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
	rewritten := RewriteInlineImageRefs(rawHTML, InlineImageURLPathPrefix)
	skeleton, spans := maskLargeBitmapDataURIs(rewritten)
	s := sanitizeHTMLDOM(skeleton)
	rich := hasRichHTMLStyling(s)
	clean := unmaskLargeBitmapDataURIs(s, spans)
	nonce := generateCSPNonce()
	cspPolicy := fmt.Sprintf(
		"default-src 'self' data: https: http:; img-src 'self' data: https: http:; style-src 'unsafe-inline' https: http:; object-src 'none'; frame-src 'none'; base-uri 'none'; form-action 'none'; script-src 'nonce-%s';",
		nonce,
	)
	if blockRemoteImages {
		cspPolicy = fmt.Sprintf(
			"default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; font-src 'self' data:; media-src 'none'; connect-src 'none'; object-src 'none'; frame-src 'none'; base-uri 'none'; form-action 'none'; script-src 'nonce-%s';",
			nonce,
		)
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
  #plume-mail-root hr { border-top-color: #3A3F4B; }
`
		} else {
			darkOverrideCSS = `
  #plume-mail-root, #plume-mail-root p, #plume-mail-root div, #plume-mail-root span, #plume-mail-root li {
    color: #E6E8EE !important;
    background-color: transparent !important;
  }
  #plume-mail-root a { color: #60A5FA !important; }
  #plume-mail-root hr { border-top-color: #3A3F4B !important; }
`
		}
	}

	return fmt.Sprintf(`<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta name="color-scheme" content="%s">
<meta http-equiv="Content-Security-Policy" content="%s">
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
    margin: 0;
    padding: 0;
    border: none;
    background: transparent;
    color: inherit;
  }
  blockquote[type="cite"],
  blockquote.gmail_quote,
  blockquote.yahoo_quoted,
  blockquote.protonmail_quote,
  blockquote.ox-quote,
  blockquote.plume-quote {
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
<script nonce="%s">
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
  function hasVisibleBefore(root, target) {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT);
    let node;
    while ((node = walker.nextNode())) {
      if (node === target) return false;
      if (node.nodeType === 3) {
        const p = node.parentElement;
        if (p && (p.tagName === 'STYLE' || p.tagName === 'SCRIPT' || p.tagName === 'NOSCRIPT' || p.tagName === 'TITLE')) {
          continue;
        }
        if (node.nodeValue && node.nodeValue.replace(/[\s\u00a0\u200b]+/g, '').length > 0) {
          return true;
        }
      } else if (node.nodeType === 1) {
        const tag = node.tagName;
        if (tag === 'IMG' || tag === 'HR' || tag === 'SVG') {
          return true;
        }
      }
    }
    return false;
  }
  // 区分真正的回复/正文引用与企业邮箱（Foxmail/Coremail/OA 等）用来做缩进或整信包裹的 blockquote
  function classifyBlockquotes(root) {
    if (!root) return;
    const bqs = root.querySelectorAll('blockquote');
    for (let i = 0; i < bqs.length; i++) {
      const bq = bqs[i];
      const typeAttr = (bq.getAttribute('type') || '').toLowerCase();
      const cls = bq.classList;
      const parent = bq.parentElement;
      const prev = bq.previousElementSibling;
      const explicitQuote =
        typeAttr === 'cite' ||
        cls.contains('gmail_quote') ||
        cls.contains('yahoo_quoted') ||
        cls.contains('protonmail_quote') ||
        cls.contains('ox-quote') ||
        (parent && parent.classList && (parent.classList.contains('gmail_quote') || parent.classList.contains('yahoo_quoted'))) ||
        (prev && prev.classList && (prev.classList.contains('moz-cite-prefix') || prev.classList.contains('gmail_attr')));
      if (explicitQuote) {
        cls.add('plume-quote');
        continue;
      }
      const blStyle = (bq.style.borderLeftStyle || '').toLowerCase();
      const blWidthRaw = (bq.style.borderLeftWidth || '').trim();
      const blWidth = blWidthRaw === '' ? NaN : parseFloat(blWidthRaw);
      const hasInlineLeftBorder = blStyle && blStyle !== 'none' && blStyle !== 'hidden' && (isNaN(blWidth) || blWidth > 0);
      if (hasInlineLeftBorder) {
        cls.add('plume-quote');
        continue;
      }
      // 显式去边框，或仅用 margin-left/padding-left 做编辑器缩进的 blockquote，按普通排版处理
      const noBorderInline = blStyle === 'none' || blStyle === 'hidden' || bq.style.borderLeftWidth === '0px' || bq.style.borderLeftWidth === '0';
      const ml = (bq.style.marginLeft || '').trim();
      const pl = (bq.style.paddingLeft || '').trim();
      const indentOnlyInline = (ml !== '' && ml !== '0' && ml !== '0px') || (pl !== '' && pl !== '0' && pl !== '0px');
      if (noBorderInline || indentOnlyInline) {
        continue;
      }
      // 若 blockquote 位于整封邮件最开头（前面无任何可见正文），视为外层容器而非引用块
      if (!hasVisibleBefore(root, bq)) {
        continue;
      }
      cls.add('plume-quote');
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
      if (!img.decoding) {
        img.decoding = 'async';
      }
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
  const darkAdapted = new WeakMap();
  function parseRGB(str) {
    if (!str) return null;
    const m = str.match(/rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)(?:\s*,\s*([\d.]+))?\s*\)/i);
    if (!m) return null;
    return { r: +m[1], g: +m[2], b: +m[3], a: m[4] === undefined ? 1 : parseFloat(m[4]) };
  }
  function lum(c) {
    return (0.299 * c.r + 0.587 * c.g + 0.114 * c.b) / 255;
  }
  function recordDarkOverride(el, prop, origComputed) {
    let rec = darkAdapted.get(el);
    if (!rec) {
      rec = {};
      darkAdapted.set(el, rec);
    }
    if (!rec[prop]) {
      rec[prop] = {
        inlineVal: el.style.getPropertyValue(prop),
        inlinePrio: el.style.getPropertyPriority(prop),
        computed: origComputed || ''
      };
    }
  }
  // Dark Reader 风格智能深色重映射：浅色背景融入深灰画布、暗字提亮保证高对比度，完整保留图片与深色按钮原色
  // 同时记录覆盖前的原始颜色，确保复制富文本时还原原始浅色样式而非污染剪贴板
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
          recordDarkOverride(el, 'background-color', cs.backgroundColor);
          el.style.setProperty('background-color', '#1A1B1E', 'important');
        } else if (l > 0.66 && sat < 0.16) {
          recordDarkOverride(el, 'background-color', cs.backgroundColor);
          el.style.setProperty('background-color', '#23252C', 'important');
        } else if (l > 0.68) {
          // 淡彩背景卡片（如淡蓝/淡黄提醒条）转为柔和深透同色系
          recordDarkOverride(el, 'background-color', cs.backgroundColor);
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
          if (l < 0.58) {
            recordDarkOverride(el, 'color', cs.color);
            el.style.setProperty('color', '#60A5FA', 'important');
          }
        } else if (l < 0.25) {
          recordDarkOverride(el, 'color', cs.color);
          el.style.setProperty('color', '#E6E8EE', 'important');
        } else if (l < 0.52) {
          recordDarkOverride(el, 'color', cs.color);
          el.style.setProperty('color', '#B0B6C4', 'important');
        }
      }
      const bc = parseRGB(cs.borderTopColor);
      if (bc && bc.a > 0.1 && lum(bc) > 0.68) {
        recordDarkOverride(el, 'border-color', cs.borderTopColor);
        el.style.setProperty('border-color', '#2E313B', 'important');
      }
      const blc = parseRGB(cs.borderLeftColor);
      if (blc && blc.a > 0.1 && parseFloat(cs.borderLeftWidth) > 0 && lum(blc) > 0.68) {
        recordDarkOverride(el, 'border-left-color', cs.borderLeftColor);
        el.style.setProperty('border-left-color', '#2E313B', 'important');
      }
    }
  }
  // 清洗复制内容：还原深色反色样式、剥离私有包装容器、保真表格边框并转换私有协议内嵌图
  function bindRichCopyCleaner(root) {
    if (!root) return;
    const inlineImgRe = /\/inline-img\/([0-9a-f]{64})(?:[?#].*)?$/i;
    function unwrapNode(el) {
      const parent = el.parentNode;
      if (!parent) return;
      while (el.firstChild) parent.insertBefore(el.firstChild, el);
      parent.removeChild(el);
    }
    function restoreOrCleanDarkStyle(cloneEl, origEl) {
      const rec = origEl ? darkAdapted.get(origEl) : null;
      if (rec) {
        const props = ['background-color', 'color', 'border-color', 'border-left-color'];
        for (let i = 0; i < props.length; i++) {
          const p = props[i];
          if (!rec[p]) continue;
          if (rec[p].inlineVal) {
            cloneEl.style.setProperty(p, rec[p].inlineVal, rec[p].inlinePrio || '');
          } else {
            cloneEl.style.removeProperty(p);
          }
        }
      }
    }
    function origColorOrComputed(origEl, prop, computedVal) {
      const rec = origEl ? darkAdapted.get(origEl) : null;
      if (rec && rec[prop] && rec[prop].computed) return rec[prop].computed;
      return computedVal;
    }
    function inlineTableStyles(cloneEl, origEl) {
      if (!origEl) return;
      const tag = cloneEl.tagName;
      const cs = getComputedStyle(origEl);
      if (tag === 'TABLE') {
        if (!cloneEl.style.borderCollapse && cs.borderCollapse) {
          cloneEl.style.borderCollapse = cs.borderCollapse;
        }
        if (cs.borderCollapse === 'separate' && !cloneEl.style.borderSpacing && cs.borderSpacing) {
          cloneEl.style.borderSpacing = cs.borderSpacing;
        }
        if (!cloneEl.style.fontSize && cs.fontSize) {
          cloneEl.style.fontSize = cs.fontSize;
        }
        const sides = ['Top', 'Right', 'Bottom', 'Left'];
        for (let i = 0; i < sides.length; i++) {
          const side = sides[i];
          const w = parseFloat(cs['border' + side + 'Width']);
          const st = cs['border' + side + 'Style'];
          if (w > 0 && st && st !== 'none' && st !== 'hidden' && !cloneEl.style['border' + side]) {
            const col = origColorOrComputed(origEl, 'border-color', cs['border' + side + 'Color']);
            cloneEl.style['border' + side] = cs['border' + side + 'Width'] + ' ' + st + ' ' + col;
          }
        }
      } else if (tag === 'TD' || tag === 'TH') {
        const sides = ['Top', 'Right', 'Bottom', 'Left'];
        for (let i = 0; i < sides.length; i++) {
          const side = sides[i];
          const w = parseFloat(cs['border' + side + 'Width']);
          const st = cs['border' + side + 'Style'];
          if (w > 0 && st && st !== 'none' && st !== 'hidden' && !cloneEl.style['border' + side]) {
            const col = origColorOrComputed(origEl, 'border-color', cs['border' + side + 'Color']);
            cloneEl.style['border' + side] = cs['border' + side + 'Width'] + ' ' + st + ' ' + col;
          }
        }
        if (!cloneEl.style.padding && cs.padding && cs.padding !== '0px') {
          cloneEl.style.padding = cs.padding;
        }
        if (!cloneEl.style.textAlign && cs.textAlign && cs.textAlign !== 'start') {
          cloneEl.style.textAlign = cs.textAlign;
        }
        if (!cloneEl.style.verticalAlign && cs.verticalAlign && cs.verticalAlign !== 'baseline') {
          cloneEl.style.verticalAlign = cs.verticalAlign;
        }
        if (tag === 'TH' && !cloneEl.style.fontWeight && cs.fontWeight) {
          cloneEl.style.fontWeight = cs.fontWeight;
        }
        const origBg = origColorOrComputed(origEl, 'background-color', cs.backgroundColor);
        const bgRGB = parseRGB(origBg);
        if (bgRGB && bgRGB.a > 0.05 && !cloneEl.style.backgroundColor) {
          const isDarkCanvas = isDark && bgRGB.r < 45 && bgRGB.g < 45 && bgRGB.b < 55;
          if (!isDarkCanvas) {
            cloneEl.style.backgroundColor = origBg;
          }
        }
      }
    }
    function convertInlineImgToDataURL(origImg) {
      if (!origImg || !origImg.complete || origImg.naturalWidth <= 0 || origImg.naturalHeight <= 0) return '';
      try {
        const maxDim = 2048;
        let w = origImg.naturalWidth;
        let h = origImg.naturalHeight;
        if (w > maxDim || h > maxDim) {
          const scale = Math.min(maxDim / w, maxDim / h);
          w = Math.max(1, Math.round(w * scale));
          h = Math.max(1, Math.round(h * scale));
        }
        const cvs = document.createElement('canvas');
        cvs.width = w;
        cvs.height = h;
        const ctx = cvs.getContext('2d');
        if (!ctx) return '';
        ctx.drawImage(origImg, 0, 0, w, h);
        const url = cvs.toDataURL('image/png');
        return url && url.indexOf('data:image/') === 0 ? url : '';
      } catch (_) {
        return '';
      }
    }
    function serializeCleanPlain(container) {
      const out = [];
      function walk(node) {
        if (!node) return;
        if (node.nodeType === 3) {
          out.push(node.nodeValue || '');
          return;
        }
        if (node.nodeType !== 1) return;
        const tag = node.tagName;
        if (tag === 'STYLE' || tag === 'SCRIPT' || tag === 'NOSCRIPT') return;
        if (tag === 'BR') {
          out.push('\n');
          return;
        }
        if (tag === 'TR') {
          const cells = [];
          for (let i = 0; i < node.children.length; i++) {
            const c = node.children[i];
            if (c.tagName === 'TD' || c.tagName === 'TH') {
              const t = (c.innerText || c.textContent || '').replace(/\r\n?/g, '\n').replace(/\n+/g, ' ').trim();
              cells.push(t);
            }
          }
          if (cells.length > 0) {
            out.push(cells.join('\t') + '\n');
            return;
          }
        }
        const isBlock = /^(P|DIV|LI|H[1-6]|BLOCKQUOTE|PRE|TABLE|HR)$/.test(tag);
        if (isBlock && out.length > 0 && !/\n$/.test(out[out.length - 1])) {
          out.push('\n');
        }
        for (let i = 0; i < node.childNodes.length; i++) {
          walk(node.childNodes[i]);
        }
        if (isBlock && out.length > 0 && !/\n$/.test(out[out.length - 1])) {
          out.push('\n');
        }
      }
      walk(container);
      return out.join('').replace(/\u00a0/g, ' ').replace(/\n{3,}/g, '\n\n').trim();
    }
    document.addEventListener('copy', (e) => {
      if (!e.clipboardData) return;
      const sel = window.getSelection();
      if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return;
      const range = sel.getRangeAt(0);
      const ancestor = range.commonAncestorContainer;
      const ancestorEl = ancestor.nodeType === 1 ? ancestor : ancestor.parentElement;
      if (!ancestorEl || !root.contains(ancestorEl)) return;

      const tagged = [];
      const cidMap = new Map();
      let cidSeq = 0;
      try {
        const scope = ancestorEl;
        const markEl = (el) => {
          if (!el || el.nodeType !== 1 || el.hasAttribute('data-plume-cid')) return;
          const id = String(++cidSeq);
          el.setAttribute('data-plume-cid', id);
          tagged.push(el);
          cidMap.set(id, el);
        };
        markEl(scope);
        const desc = scope.querySelectorAll('*');
        for (let i = 0; i < desc.length; i++) {
          if (range.intersectsNode(desc[i])) markEl(desc[i]);
        }

        const box = document.createElement('div');
        box.appendChild(range.cloneContents());

        // 若选区在表格内部且克隆出散落的 tr/td/th，自动补齐外层 table 结构以完整保留表格
        const origTable = ancestorEl.closest ? ancestorEl.closest('table') : null;
        if (origTable && !box.querySelector('table')) {
          const firstElem = box.firstElementChild;
          if (firstElem && /^(TBODY|THEAD|TFOOT|TR|TD|TH)$/.test(firstElem.tagName)) {
            const tbl = document.createElement('table');
            ['border', 'cellpadding', 'cellspacing', 'width'].forEach((attr) => {
              if (origTable.hasAttribute(attr)) tbl.setAttribute(attr, origTable.getAttribute(attr));
            });
            if (origTable.getAttribute('style')) tbl.setAttribute('style', origTable.getAttribute('style'));
            restoreOrCleanDarkStyle(tbl, origTable);
            inlineTableStyles(tbl, origTable);
            const tbody = document.createElement('tbody');
            if (/^(TD|TH)$/.test(firstElem.tagName)) {
              const tr = document.createElement('tr');
              while (box.firstChild) tr.appendChild(box.firstChild);
              tbody.appendChild(tr);
            } else if (firstElem.tagName === 'TR') {
              while (box.firstChild) tbody.appendChild(box.firstChild);
            } else {
              while (box.firstChild) tbl.appendChild(box.firstChild);
            }
            if (tbody.childNodes.length > 0) tbl.appendChild(tbody);
            box.appendChild(tbl);
          }
        }

        // 解包 Plume 私有包装节点
        const wraps = box.querySelectorAll('#plume-mail-root, .plume-table-scroll');
        for (let i = wraps.length - 1; i >= 0; i--) unwrapNode(wraps[i]);

        // 逐节点清理深色覆盖、保真表格样式并转换私有协议内嵌图
        const clonedAll = box.querySelectorAll('*');
        for (let i = 0; i < clonedAll.length; i++) {
          const cel = clonedAll[i];
          const cid = cel.getAttribute('data-plume-cid');
          const oel = cid ? cidMap.get(cid) : null;
          if (cid) cel.removeAttribute('data-plume-cid');
          if (cel.classList) {
            cel.classList.remove('plume-table-scroll', 'plume-quote');
            if (cel.classList.length === 0) cel.removeAttribute('class');
          }
          restoreOrCleanDarkStyle(cel, oel);
          inlineTableStyles(cel, oel);
          if (cel.tagName === 'IMG') {
            const rawSrc = cel.getAttribute('src') || '';
            const m = rawSrc.match(inlineImgRe);
            if (m) {
              const hash = m[1].toLowerCase();
              cel.setAttribute('data-plume-img', hash);
              const dataURL = convertInlineImgToDataURL(oel);
              if (dataURL) cel.setAttribute('src', dataURL);
            }
          }
          if (cel.getAttribute('style') === '') cel.removeAttribute('style');
        }

        const hasElements = box.querySelector('*') !== null;
        const plain = hasElements ? serializeCleanPlain(box) : (sel.toString() || '');
        if (!hasElements && !isDark) {
          return;
        }
        e.clipboardData.setData('text/plain', plain);
        if (hasElements) {
          e.clipboardData.setData('text/html', box.innerHTML);
        } else {
          // 深色模式下纯文字选区仅写入干净文本，避免 WebKit 带出暗底白字 span
          e.clipboardData.setData('text/html', '');
        }
        e.preventDefault();
      } finally {
        for (let i = 0; i < tagged.length; i++) {
          tagged[i].removeAttribute('data-plume-cid');
        }
      }
    });
  }
  const root = document.getElementById('plume-mail-root');
  classifyBlockquotes(root);
  wrapWideTables(root);
  adaptDarkReader(root);
  bindRichCopyCleaner(root);
  if (root && typeof ResizeObserver !== 'undefined') {
    new ResizeObserver(() => report()).observe(root);
  }
  bindImages();
  report();
  window.addEventListener('load', () => { bindImages(); report(); }, { once: true });
})();
</script>
</body>
</html>`, colorScheme, cspPolicy, outerBg, fg, cardBg, rootExtraCSS, scrollThumb, scrollHover, link, border, quoteBg, muted, border, darkOverrideCSS, clean, nonce, seq, dark)
}

// HTMLToPlainText 将 HTML 邮件转为干净易读的纯文本（用于列表预览、搜索索引与纯文本阅读模式）。
// 表格单元格之间保留制表符 \t 分隔，避免表格内容拍扁粘连。
func HTMLToPlainText(raw string) string {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	var b strings.Builder
	hasNextTableCell := func(n *html.Node) bool {
		for sib := n.NextSibling; sib != nil; sib = sib.NextSibling {
			if sib.Type == html.ElementNode {
				tag := strings.ToLower(sib.Data)
				if tag == "td" || tag == "th" {
					return true
				}
			}
		}
		return false
	}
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
			case "td", "th":
				if hasNextTableCell(n) {
					b.WriteByte('\t')
				}
			case "p", "div", "tr", "li", "h1", "h2", "h3", "blockquote":
				b.WriteByte('\n')
			}
		}
	}
	walk(doc)
	lines := strings.Split(b.String(), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.ContainsRune(line, '\t') {
			cols := strings.Split(line, "\t")
			for i, col := range cols {
				cols[i] = strings.TrimSpace(reMultiSpace.ReplaceAllString(col, " "))
			}
			joined := strings.TrimSpace(strings.Join(cols, "\t"))
			if joined != "" {
				cleaned = append(cleaned, joined)
			}
			continue
		}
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

// ExtractEmailHTMLFragment 基于 DOM 解析清理脚本并剥离外层 <!doctype>/<html>/<head>/<body> 壳，
// 同时完整保留原邮件的安全 <style> 样式块与正文 DOM（含复杂表格、合并单元格与列表排版），彻底避免正则切割导致的绕过风险。
func ExtractEmailHTMLFragment(rawHTML string) (styles string, body string) {
	if strings.TrimSpace(rawHTML) == "" {
		return "", ""
	}
	skeleton, spans := maskLargeBitmapDataURIs(rawHTML)
	doc, err := html.Parse(strings.NewReader(skeleton))
	if err != nil {
		return "", stdhtml.EscapeString(strings.TrimSpace(rawHTML))
	}
	sanitizeDOMNode(doc)

	var styleNodes []*html.Node
	var collectStyles func(*html.Node)
	collectStyles = func(n *html.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "style") {
				n.RemoveChild(c)
				styleNodes = append(styleNodes, c)
			} else {
				collectStyles(c)
			}
			c = next
		}
	}
	collectStyles(doc)

	if len(styleNodes) > 0 {
		var styleBuf bytes.Buffer
		for i, sn := range styleNodes {
			if i > 0 {
				styleBuf.WriteByte('\n')
			}
			_ = html.Render(&styleBuf, sn)
		}
		styles = strings.TrimSpace(unmaskLargeBitmapDataURIs(styleBuf.String(), spans))
	}

	var bodyBuf bytes.Buffer
	if bodyNode := findHTMLNode(doc, "body"); bodyNode != nil {
		for c := bodyNode.FirstChild; c != nil; c = c.NextSibling {
			_ = html.Render(&bodyBuf, c)
		}
	}
	body = strings.TrimSpace(unmaskLargeBitmapDataURIs(bodyBuf.String(), spans))
	return styles, body
}

// HasPlainDividerLine 判断纯文本正文中是否包含独立一行的水平分割线标记（--- / *** / ___）。
func HasPlainDividerLine(text string) bool {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			return true
		}
	}
	return false
}

// plainTextToHTMLFragment 将用户输入的纯文本安全转义为保留换行、空格与水平分割线的 HTML 片段。
func plainTextToHTMLFragment(text string) string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var b strings.Builder
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			b.WriteString(`<hr size="1" noshade="noshade" color="#D1D5DB" style="border:none;border-top:1px solid #D1D5DB;height:1px;margin:14px 0;background:transparent;">`)
			continue
		}
		escaped := html.EscapeString(line)
		escaped = strings.ReplaceAll(escaped, "  ", "&nbsp;&nbsp;")
		escaped = strings.ReplaceAll(escaped, "\t", "&nbsp;&nbsp;&nbsp;&nbsp;")
		b.WriteString(escaped)
		if i < len(lines)-1 {
			b.WriteString("<br>\n")
		}
	}
	return b.String()
}

// BuildReplyQuoteHTML 将用户的回复/转发正文与原始 HTML 邮件无损拼装为完整的 UTF-8 HTML 邮件。
func BuildReplyQuoteHTML(replyPlain, quoteHeader, forwardMeta, origHTML string, isForward bool) string {
	return BuildComposedEmailHTML(replyPlain, "", quoteHeader, forwardMeta, origHTML, "", isForward)
}

// BuildComposedEmailHTML 将用户正文、独立签名块（使用跨客户端 100% 兼容的标准 <hr> 水平细线而非 "--"）
// 与可选原始邮件（优先保留原始 HTML 表格与样式，无 HTML 时兜底纯文本原文）拼装为标准 UTF-8 HTML 邮件。
func BuildComposedEmailHTML(replyPlain, signatureText, quoteHeader, forwardMeta, origHTML, origPlain string, isForward bool) string {
	return BuildComposedEmailHTMLRich("", replyPlain, signatureText, quoteHeader, forwardMeta, origHTML, origPlain, isForward)
}

// hasHeaderControlChar 检查邮件头字段是否包含回车/换行或 NUL 控制字符，防止 CRLF 邮件头注入。
func hasHeaderControlChar(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

// GenerateRFC2822MessageID 基于发件人域名、UTC 时间戳与 96-bit 密码学随机数生成符合 RFC 5322 的全局唯一 Message-ID。
func GenerateRFC2822MessageID(fromEmail string) string {
	domain := extractSafeMessageIDDomain(fromEmail)
	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Sprintf("<%d.plume@%s>", time.Now().UTC().UnixNano(), domain)
	}
	return fmt.Sprintf("<%d.%s@%s>", time.Now().UTC().Unix(), hex.EncodeToString(rnd[:]), domain)
}

func normalizeRFC2822MessageID(raw, fromEmail string) string {
	s := strings.TrimSpace(raw)
	if s == "" || hasHeaderControlChar(s) {
		return GenerateRFC2822MessageID(fromEmail)
	}
	s = strings.Trim(s, "<> \t")
	if s == "" {
		return GenerateRFC2822MessageID(fromEmail)
	}
	if !strings.Contains(s, "@") {
		s = s + "@" + extractSafeMessageIDDomain(fromEmail)
	}
	return "<" + s + ">"
}

func extractSafeMessageIDDomain(fromEmail string) string {
	s := strings.TrimSpace(fromEmail)
	if _, em := ParseAddress(s); em != "" {
		s = em
	}
	at := strings.LastIndexByte(s, '@')
	if at < 0 || at+1 >= len(s) {
		return "plume.local"
	}
	dom := strings.Trim(strings.TrimSpace(s[at+1:]), "<>[] ")
	if dom == "" || strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") || strings.Contains(dom, "..") {
		return "plume.local"
	}
	for i := 0; i < len(dom); i++ {
		c := dom[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.') {
			return "plume.local"
		}
	}
	return dom
}

// formatRFC2822AddressItem 将单个邮件地址（如 "张三 <a@b.com>" 或 "a@b.com"）格式化为标准 RFC 5322 + RFC 2047 编码头字段。
func formatRFC2822AddressItem(raw, fieldLabel string) (string, error) {
	if hasHeaderControlChar(raw) {
		return "", fmt.Errorf("%s地址包含非法控制字符", fieldLabel)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	decoded := DecodeHeader(trimmed)
	// 若形如 "姓名(部门) <a@b.com>" 且姓名未加双引号，优先完整提取尖括号前姓名，防止 net/mail 将半角括号当成 RFC 5322 注释剥离。
	if !strings.HasPrefix(decoded, `"`) {
		if lt := strings.LastIndexByte(decoded, '<'); lt > 0 && strings.HasSuffix(decoded, ">") {
			rawName := strings.TrimSpace(decoded[:lt])
			cleanAddr := strings.TrimSpace(decoded[lt+1 : len(decoded)-1])
			if strings.ContainsAny(rawName, "()") && strings.Contains(cleanAddr, "@") && !strings.ContainsAny(cleanAddr, " \t<>") {
				cleanName := strings.Trim(rawName, `"' `)
				if hasHeaderControlChar(cleanName) || hasHeaderControlChar(cleanAddr) {
					return "", fmt.Errorf("%s地址包含非法控制字符", fieldLabel)
				}
				return (&mail.Address{Name: cleanName, Address: cleanAddr}).String(), nil
			}
		}
	}
	if parsed, err := mail.ParseAddress(decoded); err == nil && strings.TrimSpace(parsed.Address) != "" {
		cleanAddr := strings.TrimSpace(parsed.Address)
		cleanName := strings.TrimSpace(DecodeHeader(parsed.Name))
		if hasHeaderControlChar(cleanName) || hasHeaderControlChar(cleanAddr) {
			return "", fmt.Errorf("%s地址包含非法控制字符", fieldLabel)
		}
		if cleanName == "" {
			return cleanAddr, nil
		}
		return (&mail.Address{Name: cleanName, Address: cleanAddr}).String(), nil
	}
	// 兜底提取尖括号前的显示名与邮箱地址
	if lt := strings.LastIndexByte(decoded, '<'); lt >= 0 {
		if gt := strings.IndexByte(decoded[lt:], '>'); gt > 1 {
			cleanAddr := strings.TrimSpace(decoded[lt+1 : lt+gt])
			cleanName := strings.Trim(strings.TrimSpace(decoded[:lt]), `"' `)
			if hasHeaderControlChar(cleanName) || hasHeaderControlChar(cleanAddr) {
				return "", fmt.Errorf("%s地址包含非法控制字符", fieldLabel)
			}
			if strings.Contains(cleanAddr, "@") && !strings.ContainsAny(cleanAddr, " \t<>") {
				if cleanName == "" {
					return cleanAddr, nil
				}
				return (&mail.Address{Name: cleanName, Address: cleanAddr}).String(), nil
			}
		}
	}
	return trimmed, nil
}

func formatRFC2822AddressList(addrs []string, fieldLabel string) (string, error) {
	formatted := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		item, err := formatRFC2822AddressItem(raw, fieldLabel)
		if err != nil {
			return "", err
		}
		if item != "" {
			formatted = append(formatted, item)
		}
	}
	return strings.Join(formatted, ", "), nil
}

// BuildRFC2822Message 构造符合标准 RFC 2822 的 UTF-8 邮件原始字节：
// - 仅纯文本且无附件时走单段 text/plain；
// - 含 BodyHTML 时自动封装 multipart/alternative（text/plain + text/html）；
// - 含附件时自动外层封装 multipart/mixed（有 HTML 时内嵌 multipart/alternative）。
// 任意邮件头非法控制字符或附件读取失败均返回明确错误，绝不静默丢弃附件发信。
func BuildRFC2822Message(fromName, fromEmail string, req SendRequest) ([]byte, error) {
	var out bytes.Buffer
	if err := WriteRFC2822Message(&out, fromName, fromEmail, req); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func messageHeaders(fromName, fromEmail string, req SendRequest) ([]byte, error) {
	if hasHeaderControlChar(fromName) || hasHeaderControlChar(fromEmail) {
		return nil, fmt.Errorf("发件人头包含非法控制字符")
	}
	if hasHeaderControlChar(req.MessageID) {
		return nil, fmt.Errorf("邮件 Message-ID 包含非法控制字符")
	}
	if hasHeaderControlChar(req.Subject) {
		return nil, fmt.Errorf("邮件主题包含非法控制字符")
	}
	toHeader, err := formatRFC2822AddressList(req.To, "收件人")
	if err != nil {
		return nil, err
	}
	ccHeader, err := formatRFC2822AddressList(req.Cc, "抄送")
	if err != nil {
		return nil, err
	}
	if hasHeaderControlChar(req.InReplyTo) || hasHeaderControlChar(req.References) {
		return nil, fmt.Errorf("引用邮件头包含非法控制字符")
	}

	var b bytes.Buffer
	cleanFromEmail := strings.TrimSpace(fromEmail)
	cleanFromName := strings.TrimSpace(fromName)
	fromHeader := cleanFromEmail
	if cleanFromName != "" {
		fromHeader = (&mail.Address{Name: cleanFromName, Address: cleanFromEmail}).String()
	}
	msgID := normalizeRFC2822MessageID(req.MessageID, cleanFromEmail)

	fmt.Fprintf(&b, "From: %s\r\n", fromHeader)
	fmt.Fprintf(&b, "To: %s\r\n", toHeader)
	if ccHeader != "" {
		fmt.Fprintf(&b, "Cc: %s\r\n", ccHeader)
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", req.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: %s\r\n", msgID)
	if strings.TrimSpace(req.InReplyTo) != "" {
		fmt.Fprintf(&b, "In-Reply-To: %s\r\n", strings.TrimSpace(req.InReplyTo))
	}
	if strings.TrimSpace(req.References) != "" {
		fmt.Fprintf(&b, "References: %s\r\n", strings.TrimSpace(req.References))
	}
	fmt.Fprintf(&b, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "X-Mailer: Plume Mail\r\n")

	return b.Bytes(), nil
}

// 每 57 字节产生一行 76 字符的 Base64。除最后一块外，读取缓冲区必须是 57 的整数倍。
func writeBase64Lines(dst *bufio.Writer, raw []byte) error {
	var line [78]byte
	for len(raw) > 0 {
		n := min(len(raw), 57)
		base64.StdEncoding.Encode(line[:], raw[:n])
		end := base64.StdEncoding.EncodedLen(n)
		line[end], line[end+1] = '\r', '\n'
		if _, err := dst.Write(line[:end+2]); err != nil {
			return err
		}
		raw = raw[n:]
	}
	return nil
}

func writeAttachment(dst *bufio.Writer, att OutgoingAttachment, buf []byte) error {
	f, err := os.Open(att.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("不是普通文件")
	}
	for remaining := info.Size(); remaining > 0; {
		chunk := buf[:min(int64(len(buf)), remaining)]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return err
		}
		if err := writeBase64Lines(dst, chunk); err != nil {
			return err
		}
		remaining -= int64(len(chunk))
	}
	return nil
}

// WriteRFC2822Message 顺序读取每个附件，编码后直接写入目标。写失败时调用者必须放弃整封邮件。
func WriteRFC2822Message(w io.Writer, fromName, fromEmail string, req SendRequest) error {
	header, err := messageHeaders(fromName, fromEmail, req)
	if err != nil {
		return err
	}
	return writeMessageBody(w, header, req)
}

func writeMessageBody(w io.Writer, header []byte, req SendRequest) error {
	// bufio 会保留首次写失败，所有正常返回路径均检查 Flush。
	b := bufio.NewWriterSize(w, 32<<10)
	if _, err := b.Write(header); err != nil {
		return err
	}
	writeAlternativeBody := func(dst *bufio.Writer, altBoundary, plainText, htmlText string) {
		fmt.Fprintf(dst, "--%s\r\n", altBoundary)
		fmt.Fprintf(dst, "Content-Type: text/plain; charset=UTF-8\r\n")
		fmt.Fprintf(dst, "Content-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Lines(dst, []byte(plainText))
		fmt.Fprintf(dst, "\r\n--%s\r\n", altBoundary)

		rewrittenHTML, inlineImgs := extractDataURIImagesToCID(htmlText)
		if len(inlineImgs) == 0 {
			fmt.Fprintf(dst, "Content-Type: text/html; charset=UTF-8\r\n")
			fmt.Fprintf(dst, "Content-Transfer-Encoding: base64\r\n\r\n")
			writeBase64Lines(dst, []byte(rewrittenHTML))
		} else {
			// 包含内嵌图片时升级为标准 multipart/related + cid:，避免 Outlook/Gmail/企业邮箱拦截 data: URI 图片
			relBoundary := multipart.NewWriter(&bytes.Buffer{}).Boundary()
			fmt.Fprintf(dst, "Content-Type: multipart/related; type=\"text/html\"; boundary=%q\r\n\r\n", relBoundary)
			fmt.Fprintf(dst, "--%s\r\n", relBoundary)
			fmt.Fprintf(dst, "Content-Type: text/html; charset=UTF-8\r\n")
			fmt.Fprintf(dst, "Content-Transfer-Encoding: base64\r\n\r\n")
			writeBase64Lines(dst, []byte(rewrittenHTML))
			for _, img := range inlineImgs {
				encName := mime.QEncoding.Encode("utf-8", img.filename)
				fmt.Fprintf(dst, "\r\n--%s\r\n", relBoundary)
				fmt.Fprintf(dst, "Content-Type: %s; name=%q\r\n", img.contentType, encName)
				fmt.Fprintf(dst, "Content-ID: <%s>\r\n", img.contentID)
				fmt.Fprintf(dst, "Content-Disposition: inline; filename=%q\r\n", encName)
				fmt.Fprintf(dst, "Content-Transfer-Encoding: base64\r\n\r\n")
				writeBase64Lines(dst, img.data)
			}
			fmt.Fprintf(dst, "\r\n--%s--\r\n", relBoundary)
		}
		fmt.Fprintf(dst, "\r\n--%s--\r\n", altBoundary)
	}

	hasHTML := strings.TrimSpace(req.BodyHTML) != ""

	if len(req.Attachments) == 0 && !hasHTML {
		fmt.Fprintf(b, "Content-Type: text/plain; charset=UTF-8\r\n")
		fmt.Fprintf(b, "Content-Transfer-Encoding: base64\r\n")
		fmt.Fprintf(b, "\r\n")
		writeBase64Lines(b, []byte(req.BodyText))
		return b.Flush()
	}

	if len(req.Attachments) == 0 && hasHTML {
		altBoundary := multipart.NewWriter(&bytes.Buffer{}).Boundary()
		fmt.Fprintf(b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", altBoundary)
		writeAlternativeBody(b, altBoundary, req.BodyText, req.BodyHTML)
		return b.Flush()
	}

	mw := multipart.NewWriter(b)
	boundary := mw.Boundary()
	fmt.Fprintf(b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)

	// 第一部分：正文（纯文本或内嵌 multipart/alternative）
	fmt.Fprintf(b, "--%s\r\n", boundary)
	if hasHTML {
		altBoundary := multipart.NewWriter(&bytes.Buffer{}).Boundary()
		fmt.Fprintf(b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", altBoundary)
		writeAlternativeBody(b, altBoundary, req.BodyText, req.BodyHTML)
	} else {
		fmt.Fprintf(b, "Content-Type: text/plain; charset=UTF-8\r\n")
		fmt.Fprintf(b, "Content-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Lines(b, []byte(req.BodyText))
	}

	buf := make([]byte, 57*512)
	for _, att := range req.Attachments {
		name := strings.TrimSpace(att.Filename)
		if name == "" {
			name = filepath.Base(att.Path)
		}
		mt := strings.TrimSpace(att.MIMEType)
		if mt == "" {
			mt = mime.TypeByExtension(filepath.Ext(name))
		}
		if mt == "" {
			mt = "application/octet-stream"
		}
		if hasHeaderControlChar(mt) || hasHeaderControlChar(name) {
			return fmt.Errorf("附件头包含非法控制字符")
		}
		encName := mime.QEncoding.Encode("utf-8", name)
		fmt.Fprintf(b, "\r\n--%s\r\n", boundary)
		fmt.Fprintf(b, "Content-Type: %s; name=%q\r\n", mt, encName)
		fmt.Fprintf(b, "Content-Disposition: attachment; filename=%q\r\n", encName)
		fmt.Fprintf(b, "Content-Transfer-Encoding: base64\r\n\r\n")
		if err := writeAttachment(b, att, buf); err != nil {
			return fmt.Errorf("写入附件 %q 失败: %w", name, err)
		}
	}
	fmt.Fprintf(b, "\r\n--%s--\r\n", boundary)
	return b.Flush()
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
