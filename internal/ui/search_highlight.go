package ui

import (
	"sort"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

var (
	// 包级一次性注册浅/深色自适应高亮色，避免占用动态 LightDark 配额。
	colSearchHitBg     = s.LightDark(s.Hex("#FEF08A"), s.RGBA(250, 204, 21, 0.34))
	colSearchHitFg     = s.LightDark(s.Hex("#18181B"), s.Hex("#FEF9C3"))
	searchHitSpanStyle = s.Of(
		s.Background(colSearchHitBg),
		s.TextColor(colSearchHitFg),
		s.Radius(3),
		s.Padding(0, 2),
	)
)

type runeRange struct {
	start int
	end   int
}

// searchHighlightTerms 将搜索框输入拆分为去重后的小写关键词列表（支持空格多词与整体短语）。
func searchHighlightTerms(query string) [][]rune {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	parts := strings.Fields(q)
	if len(parts) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(parts))
	out := make([][]rune, 0, len(parts))
	for _, p := range parts {
		pl := strings.ToLower(p)
		if pl == "" || seen[pl] {
			continue
		}
		seen[pl] = true
		out = append(out, []rune(pl))
	}
	return out
}

func findSearchRuneRanges(text string, terms [][]rune) []runeRange {
	if text == "" || len(terms) == 0 {
		return nil
	}
	src := []rune(text)
	lower := make([]rune, len(src))
	for i, r := range src {
		lower[i] = unicode.ToLower(r)
	}
	var ranges []runeRange
	for _, tok := range terms {
		tlen := len(tok)
		if tlen == 0 || tlen > len(lower) {
			continue
		}
		for i := 0; i <= len(lower)-tlen; {
			matched := true
			for j := 0; j < tlen; j++ {
				if lower[i+j] != tok[j] {
					matched = false
					break
				}
			}
			if matched {
				ranges = append(ranges, runeRange{start: i, end: i + tlen})
				i += tlen
			} else {
				i++
			}
		}
	}
	if len(ranges) <= 1 {
		return ranges
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].start != ranges[j].start {
			return ranges[i].start < ranges[j].start
		}
		return ranges[i].end < ranges[j].end
	})
	merged := ranges[:0]
	for _, rg := range ranges {
		if len(merged) == 0 || rg.start > merged[len(merged)-1].end {
			merged = append(merged, rg)
		} else if rg.end > merged[len(merged)-1].end {
			merged[len(merged)-1].end = rg.end
		}
	}
	return merged
}

func textMatchesSearchTerms(text string, terms [][]rune) bool {
	return len(findSearchRuneRanges(text, terms)) > 0
}

// buildSearchHighlightSpans 将文本按搜索关键词切分为普通/高亮交替的 Span 列表。
func buildSearchHighlightSpans(text, query string) []myui.Span {
	if text == "" {
		return nil
	}
	terms := searchHighlightTerms(query)
	if len(terms) == 0 {
		return []myui.Span{{Text: text}}
	}
	ranges := findSearchRuneRanges(text, terms)
	if len(ranges) == 0 {
		return []myui.Span{{Text: text}}
	}
	src := []rune(text)
	spans := make([]myui.Span, 0, len(ranges)*2+1)
	cursor := 0
	for _, rg := range ranges {
		if rg.start > cursor {
			spans = append(spans, myui.Span{Text: string(src[cursor:rg.start])})
		}
		spans = append(spans, myui.Span{
			Text:  string(src[rg.start:rg.end]),
			Style: searchHitSpanStyle,
		})
		cursor = rg.end
	}
	if cursor < len(src) {
		spans = append(spans, myui.Span{Text: string(src[cursor:])})
	}
	return spans
}

func shouldHighlightSender(field mail.SearchField) bool {
	f := mail.NormalizeSearchField(field)
	return f == mail.SearchFieldAll || f == mail.SearchFieldFrom
}

func shouldHighlightSubject(field mail.SearchField) bool {
	f := mail.NormalizeSearchField(field)
	return f == mail.SearchFieldAll || f == mail.SearchFieldSubject
}

func shouldHighlightPreview(field mail.SearchField) bool {
	f := mail.NormalizeSearchField(field)
	return f == mail.SearchFieldAll || f == mail.SearchFieldBody || f == mail.SearchFieldTo || f == mail.SearchFieldAttachment
}

// formatSearchSenderDisplay 在发件人邮箱命中关键词但显示名未包含该词时，附带邮箱地址以便直观高亮。
func formatSearchSenderDisplay(displayName, fromEmail, query string, field mail.SearchField) string {
	if !shouldHighlightSender(field) {
		return displayName
	}
	terms := searchHighlightTerms(query)
	if len(terms) == 0 {
		return displayName
	}
	if textMatchesSearchTerms(displayName, terms) {
		return displayName
	}
	email := strings.TrimSpace(fromEmail)
	if email != "" && !strings.EqualFold(strings.TrimSpace(displayName), email) && textMatchesSearchTerms(email, terms) {
		return displayName + " (" + email + ")"
	}
	return displayName
}

// collapseWhitespaceForPreview 将正文中的换行与连续空白压缩为单空格，便于在单行摘要里截取上下文窗口。
func collapseWhitespaceForPreview(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(s), 512))
	lastSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if b.Len() > 0 && !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

// extractMatchedBodyExcerpt 从正文中围绕首个命中关键词截取上下文预览片段（前约 12 字 + 后约 72 字）。
func extractMatchedBodyExcerpt(bodyText string, terms [][]rune) (string, bool) {
	if bodyText == "" || len(terms) == 0 {
		return "", false
	}
	clean := collapseWhitespaceForPreview(bodyText)
	if clean == "" {
		return "", false
	}
	ranges := findSearchRuneRanges(clean, terms)
	if len(ranges) == 0 {
		return "", false
	}
	runes := []rune(clean)
	hit := ranges[0]
	const beforeCtx = 12
	const afterCtx = 72
	start := hit.start - beforeCtx
	prefix := ""
	if start > 0 {
		prefix = "…"
	} else {
		start = 0
	}
	end := hit.end + afterCtx
	if end > len(runes) {
		end = len(runes)
	}
	return prefix + string(runes[start:end]), true
}

// buildSearchPreviewText 为搜索结果列表生成最贴近命中位置的第 3 行预览文本。
func buildSearchPreviewText(cur mail.Message, query string, field mail.SearchField) string {
	return buildSearchPreviewTextWithExcerpt(cur, query, field, "")
}

// buildSearchPreviewTextWithExcerpt 为搜索结果列表生成最贴近命中位置的第 3 行预览文本：
// - 默认摘要已命中时直接使用原摘要；
// - 正文深处命中时优先从内存正文提取，若正文已外置压缩至 SQLite 则复用 FTS5/远端预裁剪的 cachedExcerpt；
// - 按收件人或附件筛选（或全部模式下仅命中收件人/附件）时展示对应命中的收件人或附件文件名。
func buildSearchPreviewTextWithExcerpt(cur mail.Message, query string, field mail.SearchField, cachedExcerpt string) string {
	terms := searchHighlightTerms(query)
	if len(terms) == 0 {
		return cur.Snippet
	}
	f := mail.NormalizeSearchField(field)

	findMatchedRecipient := func() (string, bool) {
		for _, addr := range cur.To {
			if textMatchesSearchTerms(addr, terms) {
				return "收件人：" + addr, true
			}
		}
		for _, addr := range cur.Cc {
			if textMatchesSearchTerms(addr, terms) {
				return "抄送：" + addr, true
			}
		}
		return "", false
	}
	findMatchedAttachment := func() (string, bool) {
		for _, att := range cur.Attachments {
			if textMatchesSearchTerms(att.Filename, terms) {
				return "附件：" + att.Filename, true
			}
		}
		return "", false
	}
	findBodyExcerpt := func() (string, bool) {
		if excerpt, ok := extractMatchedBodyExcerpt(cur.BodyText, terms); ok {
			return excerpt, true
		}
		if cachedExcerpt != "" && textMatchesSearchTerms(cachedExcerpt, terms) {
			return cachedExcerpt, true
		}
		if cur.BodyHTML != "" {
			if excerpt, ok := extractMatchedBodyExcerpt(mail.HTMLToPlainText(cur.BodyHTML), terms); ok {
				return excerpt, true
			}
		}
		return "", false
	}

	switch f {
	case mail.SearchFieldFrom, mail.SearchFieldSubject:
		return cur.Snippet
	case mail.SearchFieldTo:
		if s, ok := findMatchedRecipient(); ok {
			return s
		}
		return cur.Snippet
	case mail.SearchFieldAttachment:
		if s, ok := findMatchedAttachment(); ok {
			return s
		}
		return cur.Snippet
	case mail.SearchFieldBody:
		if textMatchesSearchTerms(cur.Snippet, terms) {
			return cur.Snippet
		}
		if excerpt, ok := findBodyExcerpt(); ok {
			return excerpt
		}
		return cur.Snippet
	default: // SearchFieldAll
		if textMatchesSearchTerms(cur.Snippet, terms) {
			return cur.Snippet
		}
		if excerpt, ok := findBodyExcerpt(); ok {
			return excerpt
		}
		if s, ok := findMatchedRecipient(); ok {
			return s
		}
		if s, ok := findMatchedAttachment(); ok {
			return s
		}
		return cur.Snippet
	}
}
