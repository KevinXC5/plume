package mail

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrapEmailHTMLCopyCleanerNoFmtErrors(t *testing.T) {
	raw := `<table><tr><th>项目名称</th><th>目的端口</th></tr><tr><td>天工网</td><td>443</td></tr></table>`
	for _, dark := range []bool{false, true} {
		out := WrapEmailHTMLWithOptions(raw, dark, 7, false)
		if strings.Contains(out, "%!") {
			t.Fatalf("WrapEmailHTMLWithOptions(dark=%v) 存在格式化异常", dark)
		}
		for _, want := range []string{"bindRichCopyCleaner", "recordDarkOverride", "data-plume-img", "plume-table-scroll"} {
			if !strings.Contains(out, want) {
				t.Fatalf("WrapEmailHTMLWithOptions(dark=%v) 缺少预期脚本片段 %q", dark, want)
			}
		}
	}
}

func TestHTMLToPlainTextPreservesTableTabs(t *testing.T) {
	raw := `<table><tr><th>项目名称</th><th>源地址</th><th>到期时间</th></tr><tr><td>天工网</td><td>10.12.59.218</td><td>2026/12/31</td></tr></table>`
	got := HTMLToPlainText(raw)
	wantLine1 := "项目名称\t源地址\t到期时间"
	wantLine2 := "天工网\t10.12.59.218\t2026/12/31"
	if !strings.Contains(got, wantLine1) || !strings.Contains(got, wantLine2) {
		t.Fatalf("HTMLToPlainText 应使用制表符保留表格列分隔，实际=%q", got)
	}
	snip := BuildSnippet("", "", raw)
	if strings.Contains(snip, "\n") {
		t.Fatalf("BuildSnippet 应保持单行摘要，实际=%q", snip)
	}
}

func TestSanitizeComposeHTMLPreservesTableAndStripsXSS(t *testing.T) {
	hash := strings.Repeat("a", 64)
	dirty := `
		<style>body{background:red}</style>
		<script>alert(1)</script>
		<table border="1" class="MsoNormalTable plume-table-scroll" style="border-collapse:collapse;position:fixed;" onclick="evil()">
			<tr>
				<th colspan="2" style="border:1px solid #000;background-color:#F8FAFC;expression(alert(1))">项目名称</th>
			</tr>
			<tr>
				<td contenteditable="true" id="cell1">天工网</td>
				<td>
					<a href="https://example.com/doc">文档</a>
					<a href="javascript:alert(2)">危险链接</a>
					<img src="plume-mail://localhost/inline-img/` + hash + `" data-plume-img="` + hash + `" onerror="evil()">
				</td>
			</tr>
		</table>
	`
	clean := SanitizeComposeHTML(dirty)
	if strings.Contains(clean, "<script") || strings.Contains(clean, "<style") || strings.Contains(clean, "onclick") ||
		strings.Contains(clean, "onerror") || strings.Contains(clean, "javascript:") || strings.Contains(clean, "contenteditable") ||
		strings.Contains(clean, "position: fixed") || strings.Contains(clean, "expression(") || strings.Contains(clean, "MsoNormalTable") ||
		strings.Contains(clean, "plume-table-scroll") {
		t.Fatalf("SanitizeComposeHTML 未彻底剥除不安全或私有属性: %q", clean)
	}
	if !strings.Contains(clean, "<table") || !strings.Contains(clean, `colspan="2"`) ||
		!strings.Contains(clean, "border-collapse: collapse") || !strings.Contains(clean, "https://example.com/doc") {
		t.Fatalf("SanitizeComposeHTML 未完整保留表格与安全链接: %q", clean)
	}
	wantImgSrc := `src="plume-img://` + hash + `"`
	if !strings.Contains(clean, wantImgSrc) {
		t.Fatalf("SanitizeComposeHTML 应将本地内嵌图规范为 %s，实际=%q", wantImgSrc, clean)
	}

	if empty := SanitizeComposeHTML("<div><br></div><p>&nbsp;</p>"); empty != "" {
		t.Fatalf("仅含空换行与空白的编辑器 HTML 应判空，实际=%q", empty)
	}
}

func TestBuildComposedEmailHTMLRich_MarkdownFallback(t *testing.T) {
	md := "## 放行申请\n请协助处理 **工业PON** 策略与 *测试环境*，参考 [规范](https://example.com/spec) 和 [恶意](javascript:alert(1))。\n- [x] 已核对地址\n- [ ] 待放行端口\n1. 第一步\n> 备注信息\n`port 443`\n---\n```\nallow tcp 443\n```"
	out := BuildComposedEmailHTMLRich("", md, "", "", "", "", "", false)
	for _, want := range []string{
		"<h2", "<strong>工业PON</strong>", "<em>测试环境</em>",
		`href="https://example.com/spec"`, "☑ ", "☐ ", "<ol", "<blockquote", "<code", "<hr", "<pre",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Markdown 兜底渲染缺少 %q，输出=%q", want, out)
		}
	}
	if strings.Contains(strings.ToLower(out), `href="javascript:`) {
		t.Fatalf("Markdown 链接渲染不应放行 javascript: 协议，输出=%q", out)
	}
}

func TestBuildRFC2822Message_MultipartRelatedCIDInlineImages(t *testing.T) {
	// 1x1 透明 PNG
	pngBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatalf("解码测试 PNG 失败: %v", err)
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	replyHTML := `<table><tr><td>状态</td><td><img src="` + dataURI + `"><img src="` + dataURI + `"></td></tr></table>`
	composedHTML := BuildComposedEmailHTMLRich(replyHTML, "状态", "", "", "", "", "", false)

	// 同时测试带一个普通文件附件的 multipart/mixed -> multipart/alternative -> multipart/related 结构
	attPath := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(attPath, []byte("hello attachment"), 0o600); err != nil {
		t.Fatalf("写入临时附件失败: %v", err)
	}

	raw, err := BuildRFC2822Message("测试发件人", "sender@example.com", SendRequest{
		To:       []string{"rcpt@example.com"},
		Subject:  "带表格与截图的回复",
		BodyText: "状态",
		BodyHTML: composedHTML,
		Attachments: []OutgoingAttachment{
			{Path: attPath, Filename: "report.txt", MIMEType: "text/plain"},
		},
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message 失败: %v", err)
	}
	rawStr := string(raw)
	if !strings.Contains(rawStr, `multipart/related; type="text/html"`) {
		t.Fatalf("含内嵌图外发邮件应封装 multipart/related，实际头片段=%q", rawStr[:min(len(rawStr), 800)])
	}
	if strings.Count(rawStr, "Content-ID: <plume-img-") != 1 {
		t.Fatalf("同内容重复内嵌图应去重仅打包 1 份 Content-ID，实际次数=%d", strings.Count(rawStr, "Content-ID: <plume-img-"))
	}

	// 往返经 ParseMIMEBody 解析：正文应完整保留表格与还原后的 data:image/png，且附件栏仅有 report.txt
	parsed := ParseMIMEBody(raw)
	if !strings.Contains(parsed.HTML, "<table") || !strings.Contains(parsed.HTML, "data:image/png;base64,") {
		t.Fatalf("往返解析后应完整保留表格与内嵌图片，HTML=%q", parsed.HTML)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "report.txt" {
		t.Fatalf("内嵌图片不应误落入普通附件栏，实际附件=%+v", parsed.Attachments)
	}
}
