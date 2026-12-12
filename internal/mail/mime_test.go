package mail

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseAddressAndMIME(t *testing.T) {
	name, email := ParseAddress(`"Craft Studio" <team@craft.studio>`)
	if name != "Craft Studio" || email != "team@craft.studio" {
		t.Fatalf("unexpected parse result: %q <%s>", name, email)
	}

	raw, err := BuildRFC2822Message("Plume 测试", "sender@example.com", SendRequest{
		To:       []string{"alice@example.com"},
		Cc:       []string{"bob@example.com"},
		Subject:  "中文主题测试",
		BodyText: "你好，Plume 邮件正文。",
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message 意外失败: %v", err)
	}
	if !strings.Contains(string(raw), "MIME-Version: 1.0") {
		t.Fatalf("missing MIME header: %s", string(raw))
	}
	parsed := ParseMIMEBody(raw)
	if !strings.Contains(parsed.Text, "你好，Plume 邮件正文。") {
		t.Fatalf("unexpected decoded body: %q", parsed.Text)
	}
}

func TestPresetsAndHTMLSanitize(t *testing.T) {
	cfg := AccountConfig{Provider: Provider163, Email: "demo@163.com"}
	ApplyPreset(&cfg)
	if cfg.IMAPHost != "imap.163.com" || !cfg.RequireIMAPID {
		t.Fatalf("163 preset not applied: %+v", cfg)
	}

	clean := SanitizeHTML(`<div>Hello</div><script>alert(1)</script><a onclick="evil()">Link</a>`)
	if strings.Contains(clean, "<script") || strings.Contains(clean, "onclick") {
		t.Fatalf("unsafe html remained: %s", clean)
	}
	plain := HTMLToPlainText(`<h1>标题</h1><p>第一段</p><p>第二段</p>`)
	if !strings.Contains(plain, "标题") || !strings.Contains(plain, "第二段") {
		t.Fatalf("unexpected plain text: %q", plain)
	}
}

func TestNeedsFullBodyPreserveAndPromotionBox(t *testing.T) {
	// 1. 截断标记触发按需完整拉取；已完整拉取后不再重复触发
	truncated := Message{
		ID:            "acct:INBOX:1",
		RemoteID:      "INBOX\x001",
		Provider:      ProviderIMAP,
		BodyTruncated: true,
	}
	if !truncated.NeedsFullBody() {
		t.Fatal("BodyTruncated=true 应触发 NeedsFullBody")
	}

	// 2. 兼容老缓存（未写标记但 HTML 体积接近 512 KiB）
	legacy := Message{
		ID:            "acct:INBOX:2",
		RemoteID:      "INBOX\x002",
		Provider:      ProviderIMAP,
		BodyHTMLBytes: 503505,
	}
	if !legacy.NeedsFullBody() {
		t.Fatal("旧版接近 512 KiB 的缓存邮件应自动触发 NeedsFullBody")
	}

	// 3. 完整拉取后再次同步收到截断版时，必须保留本地完整正文
	fullPrev := Message{
		ID:             "acct:INBOX:1",
		RemoteID:       "INBOX\x001",
		BodyHTMLRef:    "bodies/full.html",
		BodyHTMLBytes:  2 << 20,
		BodyFullLoaded: true,
	}
	incomingTrunc := Message{
		ID:            "acct:INBOX:1",
		RemoteID:      "INBOX\x001",
		BodyHTMLRef:   "bodies/trunc.html",
		BodyHTMLBytes: 500 * 1024,
		BodyTruncated: true,
		Unread:        false,
	}
	merged := mergeFolderMessages([]Message{fullPrev}, []Message{incomingTrunc})
	if len(merged) != 1 || !merged[0].BodyFullLoaded || merged[0].BodyTruncated || merged[0].BodyHTMLBytes != 2<<20 {
		t.Fatalf("合并同步后意外丢弃了已完整拉取的正文: %+v", merged)
	}

	// 4. 推广邮件目录自动识别
	promo := findPromotionMailbox([]Folder{
		{ID: "INBOX", Name: "收件箱"},
		{ID: "广告邮件", Name: "广告邮件"},
	})
	if promo != "广告邮件" {
		t.Fatalf("应识别到 广告邮件 目录，实际=%q", promo)
	}

	// 5. 云端搜索目录选择：Gmail 优先 All Mail，其他邮局覆盖收件箱+已发送+归档
	gmailBoxes := pickSearchFolders(ProviderGmail, []Folder{
		{ID: "INBOX", Role: RoleInbox},
		{ID: "[Gmail]/Sent Mail", Role: RoleSent},
		{ID: "[Gmail]/All Mail", Role: RoleArchive},
	})
	if len(gmailBoxes) != 1 || gmailBoxes[0] != "[Gmail]/All Mail" {
		t.Fatalf("Gmail 搜索目录应优先 All Mail，实际=%v", gmailBoxes)
	}
	corpBoxes := pickSearchFolders(ProviderIMAP, []Folder{
		{ID: "INBOX", Role: RoleInbox},
		{ID: "Sent Items", Role: RoleSent},
		{ID: "Archive", Role: RoleArchive},
	})
	if len(corpBoxes) != 3 || corpBoxes[0] != "INBOX" || corpBoxes[1] != "Sent Items" || corpBoxes[2] != "Archive" {
		t.Fatalf("企业邮局搜索目录应覆盖收件箱/已发送/归档，实际=%v", corpBoxes)
	}

	// 6. 旧缓存把带 Content-ID 的内嵌图误存为普通附件时，即使 BodyFullLoaded=true 也应自动触发补拉自愈
	legacyInlineBug := Message{
		ID:             "acct:INBOX:99",
		RemoteID:       "INBOX\x0099",
		Provider:       ProviderIMAP,
		BodyFullLoaded: true,
		HasAttach:      true,
		Attachments: []Attachment{
			{
				ID:          "part-2",
				Filename:    "Catch(11-27-14-05).jpg",
				ContentType: "image/jpeg",
				Size:        366400,
				ContentID:   "_Foxmail.1@ddd3bde2-8667-dcda-51ff-797b09521670",
				Inline:      false,
			},
		},
	}
	if !legacyInlineBug.NeedsFullBody() {
		t.Fatal("旧缓存中含 ContentID 的未内嵌图片附件应触发 NeedsFullBody 自动修复")
	}
}

func TestParseMIMEBody_InlineImagesEmbeddedNotAttachments(t *testing.T) {
	// 1. 模拟 Foxmail / 企业邮箱典型结构：
	//    - 图片1无 Content-Disposition（仅 Content-Type + name + Content-ID）且出现在 text/html 之前
	//    - 图片2写为 Content-Disposition: attachment 但带 Content-ID 且在 HTML 中通过大写 CID: 与 URL 编码引用
	//    - 图片3是真正的独立图片附件（Content-Disposition: attachment 且未被 HTML 引用）
	raw := strings.Join([]string{
		"From: sender@example.com",
		"To: user@example.com",
		"Subject: Inline Image Test",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="MIX"`,
		"",
		"--MIX",
		`Content-Type: multipart/related; boundary="REL"`,
		"",
		"--REL",
		`Content-Type: image/jpeg; name="Catch(11-27-14-05).jpg"`,
		"Content-Transfer-Encoding: base64",
		"Content-ID: <_Foxmail.1@abc-123>",
		"",
		"/9j/4AAQSkZJRgABAQAAAQABAAD/",
		"--REL",
		`Content-Type: text/html; charset="utf-8"`,
		"",
		`<html><body><p>请查看海报：</p><img src="cid:_Foxmail.1@abc-123" width="800"><img src="CID:_Foxmail.2%40def-456"></body></html>`,
		"--REL",
		`Content-Type: image/png; name="poster.png"`,
		`Content-Disposition: attachment; filename="poster.png"`,
		"Content-Transfer-Encoding: base64",
		"Content-ID: <_Foxmail.2@def-456>",
		"",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
		"--REL--",
		"--MIX",
		`Content-Type: image/png; name="real-attachment.png"`,
		`Content-Disposition: attachment; filename="real-attachment.png"`,
		"Content-Transfer-Encoding: base64",
		"",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
		"--MIX--",
		"",
	}, "\r\n")

	parsed := ParseMIMEBody([]byte(raw))
	if strings.Contains(strings.ToLower(parsed.HTML), "cid:") {
		t.Fatalf("HTML 中仍有未替换的 cid 引用: %s", parsed.HTML)
	}
	if !strings.Contains(parsed.HTML, "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD/") {
		t.Fatalf("未将缺省 disposition 的 Foxmail 内嵌图转为 data URI: %s", parsed.HTML)
	}
	if !strings.Contains(parsed.HTML, "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=") {
		t.Fatalf("未将 attachment+CID 内嵌图转为 data URI: %s", parsed.HTML)
	}
	if len(parsed.Attachments) != 1 {
		t.Fatalf("应只保留 1 个真正的独立图片附件，实际=%d: %+v", len(parsed.Attachments), parsed.Attachments)
	}
	if parsed.Attachments[0].Filename != "real-attachment.png" || parsed.Attachments[0].ContentID != "" {
		t.Fatalf("独立附件元数据异常: %+v", parsed.Attachments[0])
	}

	// 2. 模拟 Apple Mail 纯文本 + Content-Disposition: inline 无 cid 图片：直接转入正文显示、不放附件栏
	rawInlineNoCID := strings.Join([]string{
		"From: ios@example.com",
		"To: user@example.com",
		"Subject: Inline Photo",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="IOS"`,
		"",
		"--IOS",
		`Content-Type: text/plain; charset="utf-8"`,
		"",
		"这是现场照片：",
		"--IOS",
		`Content-Type: image/png; name="photo.png"`,
		`Content-Disposition: inline; filename="photo.png"`,
		"Content-Transfer-Encoding: base64",
		"",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
		"--IOS--",
		"",
	}, "\r\n")

	parsedInline := ParseMIMEBody([]byte(rawInlineNoCID))
	if len(parsedInline.Attachments) != 0 {
		t.Fatalf("inline 图片不应进入附件列表，实际=%+v", parsedInline.Attachments)
	}
	if !strings.Contains(parsedInline.HTML, "这是现场照片：") || !strings.Contains(parsedInline.HTML, "data:image/png;base64,") {
		t.Fatalf("纯文本 + inline 图片应生成包含图片的 HTML 正文: %s", parsedInline.HTML)
	}
}

// TestBuildReplyQuoteHTMLAndMultipartAlternative 验证回复/转发含复杂表格与样式的原 HTML 邮件时：
// 1. 完整保留原 <style> 与 <table> 表格结构并剔除危险脚本；
// 2. BuildRFC2822Message 封装为标准 multipart/alternative（含附件时嵌套在 multipart/mixed 中）；
// 3. ParseMIMEBody 往返解析能完整还原正文文本、表格 HTML 与附件。
func TestBuildReplyQuoteHTMLAndMultipartAlternative(t *testing.T) {
	origHTML := `<!doctype html><html><head><style>table.report{border-collapse:collapse;}td{border:1px solid #999;}</style></head>` +
		`<body><script>alert(1)</script><table class="report"><tr><th>指标</th><th>收入(万)</th></tr><tr><td>工业数转</td><td>593.61</td></tr></table></body></html>`

	quotedHTML := BuildReplyQuoteHTML("收到，已核对指标。\n辛苦！", "在 2026年12月5日 21:40，发件人 <a@example.com> 写道：", "", origHTML, false)
	if !strings.Contains(quotedHTML, "table.report") || !strings.Contains(quotedHTML, `<table class="report">`) || !strings.Contains(quotedHTML, "593.61") {
		t.Fatalf("回复 HTML 应完整保留原邮件样式与表格结构，实际=%s", quotedHTML)
	}
	if strings.Contains(strings.ToLower(quotedHTML), "<script") {
		t.Fatalf("回复 HTML 应剔除危险脚本标签，实际=%s", quotedHTML)
	}
	if !strings.Contains(quotedHTML, "收到，已核对指标。<br>") {
		t.Fatalf("回复 HTML 应保留用户回复正文及换行，实际=%s", quotedHTML)
	}

	// 1. 无附件：标准 multipart/alternative
	rawAlt, err := BuildRFC2822Message("测试发件人", "me@example.com", SendRequest{
		To:       []string{"peer@example.com"},
		Subject:  "Re: 周报",
		BodyText: "收到，已核对指标。",
		BodyHTML: quotedHTML,
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message (alternative) 意外失败: %v", err)
	}
	if !strings.Contains(string(rawAlt), "multipart/alternative") {
		t.Fatalf("带 BodyHTML 的邮件应封装 multipart/alternative，实际头=%s", string(rawAlt[:min(300, len(rawAlt))]))
	}
	parsedAlt := ParseMIMEBody(rawAlt)
	if !strings.Contains(parsedAlt.Text, "收到，已核对指标。") {
		t.Fatalf("multipart/alternative 纯文本兜底段解析异常: %q", parsedAlt.Text)
	}
	if !strings.Contains(parsedAlt.HTML, `<table class="report">`) || !strings.Contains(parsedAlt.HTML, "593.61") {
		t.Fatalf("multipart/alternative HTML 段应完整保留原表格: %q", parsedAlt.HTML)
	}

	// 2. 带附件：multipart/mixed 内嵌 multipart/alternative
	tmpFile := t.TempDir() + "/summary.txt"
	if err := os.WriteFile(tmpFile, []byte("attachment-data"), 0o600); err != nil {
		t.Fatalf("write temp attachment failed: %v", err)
	}
	rawMixed, err := BuildRFC2822Message("测试发件人", "me@example.com", SendRequest{
		To:          []string{"peer@example.com"},
		Subject:     "Fwd: 周报",
		BodyText:    "请查收附件与原表格。",
		BodyHTML:    quotedHTML,
		Attachments: []OutgoingAttachment{{Path: tmpFile, Filename: "summary.txt", MIMEType: "text/plain"}},
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message (mixed) 意外失败: %v", err)
	}
	if !strings.Contains(string(rawMixed), "multipart/mixed") || !strings.Contains(string(rawMixed), "multipart/alternative") {
		t.Fatalf("带 BodyHTML 与附件的邮件应封装 multipart/mixed + multipart/alternative")
	}
	parsedMixed := ParseMIMEBody(rawMixed)
	if !strings.Contains(parsedMixed.HTML, `<table class="report">`) || len(parsedMixed.Attachments) != 1 || parsedMixed.Attachments[0].Filename != "summary.txt" {
		t.Fatalf("带附件往返解析应同时保留原表格 HTML 与附件，html=%q atts=%+v", parsedMixed.HTML, parsedMixed.Attachments)
	}
}

// TestBuildComposedEmailHTMLSignatureDivider 验证所有带签名场景（新建、回复纯文本、回复 HTML 表格）
// 均生成跨收件端稳定渲染的标准 <hr> 水平细线，且通过 multipart/alternative 发信绝不把 "--" 暴露给收件人。
func TestBuildComposedEmailHTMLSignatureDivider(t *testing.T) {
	sig := "Alex Chen\n研发部"

	// 1. 新建邮件带签名（无引用原文）
	newHTML := BuildComposedEmailHTML("你好，请查收方案。", sig, "", "", "", "", false)
	if !strings.Contains(newHTML, "<hr ") || !strings.Contains(newHTML, "Alex Chen") || strings.Contains(newHTML, "--\n") {
		t.Fatalf("新建带签名邮件应渲染标准 <hr> 水平细线且不含 --，实际=%q", newHTML)
	}
	raw, err := BuildRFC2822Message("Alex", "alex@example.com", SendRequest{
		To:       []string{"peer@example.com"},
		Subject:  "方案确认",
		BodyText: "你好，请查收方案。\n\n──────────\n" + sig,
		BodyHTML: newHTML,
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message (signature) 意外失败: %v", err)
	}
	if !strings.Contains(string(raw), "multipart/alternative") {
		t.Fatalf("带签名的邮件应自动封装 multipart/alternative，确保收件端优先渲染 HTML 分割线")
	}
	parsed := ParseMIMEBody(raw)
	if !strings.Contains(parsed.HTML, "<hr ") || strings.Contains(parsed.HTML, "--") || strings.Contains(parsed.Text, "--") {
		t.Fatalf("收件端解析结果应包含真实 <hr> 分割线且不应出现 --，html=%q text=%q", parsed.HTML, parsed.Text)
	}

	// 2. 回复纯文本邮件带签名（无 HTML 原文时自动保留纯文本引用）
	replyPlainHTML := BuildComposedEmailHTML("收到，明天对齐。", sig, "在 2026年12月5日，同事 <b@example.com> 写道：", "", "", "请确认下周排期。", false)
	if !strings.Contains(replyPlainHTML, "<hr ") || !strings.Contains(replyPlainHTML, "<blockquote") || !strings.Contains(replyPlainHTML, "请确认下周排期。") {
		t.Fatalf("回复纯文本邮件带签名时 HTML 应同时包含 <hr> 签名线与引用原文，实际=%q", replyPlainHTML)
	}
}

func TestWrapEmailHTMLBlockquoteStyling(t *testing.T) {
	raw := `<blockquote><div>各位领导、同事：测试正文</div></blockquote>`
	wrapped := WrapEmailHTMLWithOptions(raw, true, 7, false)

	if strings.Contains(wrapped, "%!") {
		t.Fatalf("wrapped HTML contains fmt formatting error")
	}
	if !strings.Contains(wrapped, "blockquote {\n    margin: 0;\n    padding: 0;\n    border: none;\n    background: transparent;\n    color: inherit;\n  }") {
		t.Fatalf("expected neutral base blockquote style to avoid styling layout blockquotes as quotes")
	}
	for _, want := range []string{
		`blockquote[type="cite"]`,
		`blockquote.gmail_quote`,
		`blockquote.plume-quote`,
		`classifyBlockquotes(root);`,
		`border-left-color`,
	} {
		if !strings.Contains(wrapped, want) {
			t.Fatalf("wrapped HTML missing expected quote handling %q", want)
		}
	}
}

func TestWrapEmailHTMLRewritesInlineImageAndSanitizesLargeDataURI(t *testing.T) {
	hash := strings.Repeat("a1", 32)
	compact := `<p>海报</p><img src="plume-img://` + hash + `" data-mce-src="plume-img://` + hash + `"><script>evil()</script><a onclick="bad()" href="https://example.com">link</a>`
	wrapped := WrapEmailHTMLWithOptions(compact, false, 7, true)

	if strings.Contains(wrapped, "plume-img://") {
		t.Fatalf("WrapEmailHTMLWithOptions 应将 plume-img:// 改写为同源路径 /inline-img/")
	}
	if strings.Count(wrapped, "/inline-img/"+hash) != 2 {
		t.Fatalf("应改写出 2 处 /inline-img/<hash> 路径")
	}
	if !strings.Contains(wrapped, "img-src 'self' data:;") {
		t.Fatalf("屏蔽远程图片时 CSP 仍应放行同源 'self' 以加载内嵌图片")
	}
	if strings.Contains(wrapped, "<script>evil()") || strings.Contains(wrapped, "onclick=") {
		t.Fatalf("应彻底清理危险脚本与事件属性")
	}
	if !strings.Contains(wrapped, "img.decoding = 'async'") {
		t.Fatalf("应启用图片异步解码以降低长图排版卡顿")
	}

	// 验证超大 Base64 位图（约 8 MB）走快速掩码路径：既保留完整原图，又正确移除脚本且耗时极短
	bigB64 := strings.Repeat("AbCdEfGh01234567", 262144) // 4 MiB * 2 = 8 MiB
	hugeHTML := `<div onclick="x()"><script>alert(1)</script><img src="data:image/png;base64,` + bigB64 + `" data-mce-src="data:image/png;base64,` + bigB64 + `"></div>`
	start := time.Now()
	sanitized := SanitizeHTML(hugeHTML)
	elapsed := time.Since(start)
	if strings.Contains(sanitized, "onclick=") || strings.Contains(sanitized, "<script>") {
		t.Fatalf("大体积 HTML 清洗后仍残留危险脚本或事件属性")
	}
	if strings.Count(sanitized, bigB64) != 2 {
		t.Fatalf("大体积 Base64 位图应无损保留")
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("8 MiB Base64 HTML 清洗耗时过长: %v", elapsed)
	}
}

func TestResolveIMAPFromFallbackAndRawHeader(t *testing.T) {
	// 1. IMAP ENVELOPE 返回空地址（如系统邮件 From 头不规范），从原始 MIME 头自动还原真实发件人
	raw := []byte("From: =?UTF-8?B?5Lit56e7572R5aSn?= <wangda@corp.example>\r\nSubject: 学习提醒\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n您好")
	parsed := ParseMIMEBody(raw)
	name, email := resolveIMAPFrom(nil, parsed)
	if name != "中移网大" || email != "wangda@corp.example" {
		t.Fatalf("应从原始 RFC 2822 邮件头还原发件人，实际 name=%q email=%q", name, email)
	}

	// 2. 连原始邮件头也没有任何发件人时，应兜底显示「未知发件人」而非空字符串
	emptyParsed := ParseMIMEBody([]byte("Subject: 无发件人\r\n\r\n正文"))
	name2, email2 := resolveIMAPFrom(nil, emptyParsed)
	if name2 != "未知发件人" || email2 != "" {
		t.Fatalf("空发件人应兜底为未知发件人，实际 name=%q email=%q", name2, email2)
	}
}
