package mail

import (
	"strings"
	"testing"
)

func TestParseAddressAndMIME(t *testing.T) {
	name, email := ParseAddress(`"Craft Studio" <team@craft.studio>`)
	if name != "Craft Studio" || email != "team@craft.studio" {
		t.Fatalf("unexpected parse result: %q <%s>", name, email)
	}

	raw := BuildRFC2822Message("Plume 测试", "sender@example.com", SendRequest{
		To:       []string{"alice@example.com"},
		Cc:       []string{"bob@example.com"},
		Subject:  "中文主题测试",
		BodyText: "你好，Plume 邮件正文。",
	})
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
