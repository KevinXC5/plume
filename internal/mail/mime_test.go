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
}
