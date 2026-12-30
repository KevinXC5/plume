package mail

import (
	"context"
	"encoding/base64"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
	"github.com/KevinXC5/plume/internal/store"
)

func TestSecuritySVGInlineBlockedAndRawtextDOMSanitized(t *testing.T) {
	// 1. SVG 内嵌图禁止提取落盘，且旧库中即使存在非安全类型文件也拒绝经 ResolveInlineImage 下发
	svgPayload := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200"><script>alert('xss')</script><rect width="200" height="200" fill="red"/></svg>`
	svgDataURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svgPayload))
	stripped, blobs := extractInlineImages(`<img src="` + svgDataURI + `"><a href="` + svgDataURI + `">x</a>`)
	if len(blobs) != 0 || strings.Contains(stripped, InlineImageRefPrefix) {
		t.Fatalf("SVG 内嵌图不得提取为 plume-img:// 落盘，blobs=%d stripped=%q", len(blobs), stripped)
	}
	if ct := resolveImageContentType("image/svg+xml", "evil.svg"); ct != "" {
		t.Fatalf("resolveImageContentType 必须拒绝 image/svg+xml，实际=%q", ct)
	}
	if ct := resolveImageContentType("application/octet-stream", "evil.svg"); ct != "" {
		t.Fatalf("resolveImageContentType 必须拒绝 .svg 后缀，实际=%q", ct)
	}

	db, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()
	hash := strings.Repeat("ab", 32)
	if err := db.writePartFile(hash, []byte(svgPayload)); err != nil {
		t.Fatalf("writePartFile failed: %v", err)
	}
	if _, ct, ok := db.ResolveInlineImage(hash); ok {
		t.Fatalf("ResolveInlineImage 不应下发 SVG/活跃文档，实际 ok=true ct=%q", ct)
	}

	// 2. rawtext 标签 + 正则切 <style> 组合绕过被彻底阻断
	rawBypass := `<noembed><style></noembed><xmp></style><img src=x onerror=alert(1)><script>alert(2)</script></xmp><plaintext>leak`
	clean := SanitizeHTML(rawBypass)
	lowClean := strings.ToLower(clean)
	for _, bad := range []string{"<noembed", "<xmp", "<plaintext", "<script", "onerror="} {
		if strings.Contains(lowClean, bad) {
			t.Fatalf("SanitizeHTML 未清除高危标签 %q: %q", bad, clean)
		}
	}
	styles, fragBody := ExtractEmailHTMLFragment(rawBypass)
	lowFrag := strings.ToLower(styles + "\n" + fragBody)
	for _, bad := range []string{"<script", "onerror=", "<noembed", "<xmp", "<plaintext"} {
		if strings.Contains(lowFrag, bad) {
			t.Fatalf("ExtractEmailHTMLFragment 释放了危险内容 %q: styles=%q body=%q", bad, styles, fragBody)
		}
	}

	// 3. 阅读器与写信清洗阻断 <a href="/inline-img/..."> 与 CSS 注释/转义绕过
	linkHTML := `<a href="/inline-img/` + hash + `" style="pos/**/ition: fixed; inset: 0; color: #111">click</a>`
	cleanLink := SanitizeHTML(linkHTML)
	if strings.Contains(cleanLink, "/inline-img/") || strings.Contains(strings.ToLower(cleanLink), "fixed") {
		t.Fatalf("SanitizeHTML 应阻断 /inline-img/ 链接与 CSS 注释绕过 fixed，实际=%q", cleanLink)
	}
	if !strings.Contains(strings.ToLower(cleanLink), "color") {
		t.Fatalf("SanitizeHTML 应保留合法颜色排版样式，实际=%q", cleanLink)
	}

	cleanCompose := SanitizeComposeHTML(linkHTML)
	if strings.Contains(cleanCompose, "/inline-img/") || strings.Contains(strings.ToLower(cleanCompose), "fixed") {
		t.Fatalf("SanitizeComposeHTML 应阻断 /inline-img/ 链接与 CSS 注释绕过 fixed，实际=%q", cleanCompose)
	}
}

func TestUnicodeCaseExpansionNoPanicAndFoldedBase64Compose(t *testing.T) {
	// 1. 含大量土耳其语大写 İ（U+0130，小写化 2B -> 3B）时不得触发切片越界 panic
	prefix := strings.Repeat("İ", 64)
	htmlIn := `<html><body><p>` + prefix + `</p></body></html>`
	out := appendHTMLBeforeBodyClose(htmlIn, `<div>ok</div>`)
	if !strings.Contains(out, `<div>ok</div></body>`) {
		t.Fatalf("appendHTMLBeforeBodyClose 结果异常: %q", out)
	}

	// 2. 发信侧含 İ 且带 76 列折行 Base64 data:image/png 应完整提取为 cid: 且无残余垃圾
	pngRaw := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("PIXELDATA0123456789", 8))
	b64 := base64.StdEncoding.EncodeToString(pngRaw)
	var folded strings.Builder
	for i := 0; i < len(b64); i += 76 {
		end := min(i+76, len(b64))
		if i > 0 {
			folded.WriteString("\r\n")
		}
		folded.WriteString(b64[i:end])
	}
	composeHTML := `<div>` + prefix + `<img src="data:image/png;base64,` + folded.String() + `"></div>`
	replaced, parts := extractDataURIImagesToCID(composeHTML)
	if len(parts) != 1 {
		t.Fatalf("期望提取 1 张折行 Base64 内嵌图，实际=%d", len(parts))
	}
	if string(parts[0].data) != string(pngRaw) {
		t.Fatalf("折行 Base64 解码字节被截断或损坏: got=%d want=%d", len(parts[0].data), len(pngRaw))
	}
	if strings.Contains(replaced, "\r\n") || !strings.Contains(replaced, `src="cid:plume-img-`) {
		t.Fatalf("替换后的 src 含残余折行垃圾或缺少 cid: %q", replaced)
	}

	// 3. replaceCIDInHTML 重复引用大图受预算保护不触发内存放大 OOM
	bigDataURI := "data:image/png;base64," + strings.Repeat("A", 1<<20) // 1 MiB
	manyRefs := strings.Repeat(`<img src="cid:boom">`, 100)            // 无保护会分配 ~100 MiB
	resHTML, ok := replaceCIDInHTML(manyRefs, "boom", bigDataURI)
	if !ok {
		t.Fatal("replaceCIDInHTML 应在预算内至少替换有效次数")
	}
	if len(resHTML) > maxInlineHTMLExpandBytes+len(manyRefs) {
		t.Fatalf("replaceCIDInHTML 超出安全内存预算: got=%d limit=%d", len(resHTML), maxInlineHTMLExpandBytes)
	}
}

func TestClearAllRebuildsFTSAndPreservesPlumeImgRefs(t *testing.T) {
	db, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()

	// 先插入多封普通邮件，确保后续本地草稿 rowid > 1
	normalMsgs := make([]Message, 0, 5)
	for i := 1; i <= 5; i++ {
		normalMsgs = append(normalMsgs, Message{
			ID:        "acct:INBOX:" + string(rune('0'+i)),
			AccountID: "acct",
			RemoteID:  "INBOX\x00" + string(rune('0'+i)),
			Subject:   "普通邮件",
			BodyText:  "普通正文内容",
			Date:      time.Now().Add(-time.Duration(i) * time.Minute),
		})
	}
	if err := db.UpsertMessages(normalMsgs); err != nil {
		t.Fatalf("UpsertMessages normal failed: %v", err)
	}

	// 插入带内嵌图片的本地草稿（rowid = 6）
	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 256)...)
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	draft := Message{
		ID:         "acct:Drafts:draft-fts-1",
		AccountID:  "acct",
		RemoteID:   "Drafts\x00draft-fts-1",
		Subject:    "季度战略绝密方案",
		BodyText:   "星辰计划详细预算表",
		BodyHTML:   `<p>星辰计划</p><img src="` + dataURI + `">`,
		FolderRole: RoleDrafts,
		FolderIDs:  []string{"Drafts"},
		Date:       time.Now(),
	}
	if err := db.UpsertMessages([]Message{draft}); err != nil {
		t.Fatalf("UpsertMessages draft failed: %v", err)
	}

	// 验证再以已抽离的 plume-img:// 回写草稿时不会清空 message_images 引用计数
	rawStoredHTML, err := db.LoadBodyHTMLRaw(draft.ID)
	if err != nil || !strings.Contains(rawStoredHTML, InlineImageRefPrefix) {
		t.Fatalf("期望草稿正文已抽离为 plume-img://，实际=%q err=%v", rawStoredHTML, err)
	}
	hashes := extractInlineImageHashes(rawStoredHTML)
	if len(hashes) != 1 {
		t.Fatalf("期望提取到 1 个图片 hash，实际=%v", hashes)
	}
	draft.BodyHTML = rawStoredHTML
	if err := db.UpsertMessages([]Message{draft}); err != nil {
		t.Fatalf("回写带 plume-img:// 草稿失败: %v", err)
	}
	if _, _, ok := db.ResolveInlineImage(hashes[0]); !ok {
		t.Fatal("回写 plume-img:// 后磁盘内嵌图不应被孤儿清理误删")
	}

	// ClearAll 删除普通邮件并执行 VACUUM（重排草稿 rowid 从 6 -> 1），验证 FTS5 仍能精准搜到草稿
	if err := db.ClearAll(); err != nil {
		t.Fatalf("ClearAll failed: %v", err)
	}
	ids, err := db.SearchLocalIDsByField("acct", "星辰计划", SearchFieldAll, 20)
	if err != nil {
		t.Fatalf("ClearAll 后搜索草稿失败: %v", err)
	}
	foundDraft := false
	for _, id := range ids {
		if id == draft.ID {
			foundDraft = true
			break
		}
	}
	if !foundDraft {
		t.Fatalf("ClearAll + VACUUM 后本地草稿 FTS5 索引错位，未能搜到草稿 %s，got=%v", draft.ID, ids)
	}
	// NUL 字节搜索词不得触发 fts5 syntax error
	if _, err := db.SearchLocalIDsByField("acct", "星辰\x00计划", SearchFieldAll, 20); err != nil {
		t.Fatalf("含 NUL 字节搜索词不应报错: %v", err)
	}
	// 草稿图片在 ClearAll 后依然完整保留
	if _, _, ok := db.ResolveInlineImage(hashes[0]); !ok {
		t.Fatal("ClearAll 后本地草稿引用的内嵌图不应被误删")
	}

	// 并发 MarkMessageUnsubscribed 与 Close 不得 panic
	db.Close()
	if err := db.MarkMessageUnsubscribed(draft.ID); err == nil {
		t.Fatal("关闭后的数据库应返回错误且不 panic")
	}
}

func TestCleanupAndClearFolderProtectLocalDrafts(t *testing.T) {
	draft := Message{
		ID:         "acct:Drafts:draft-protect",
		AccountID:  "acct",
		RemoteID:   "Drafts\x00draft-protect",
		Subject:    "未发本地大草稿",
		FolderRole: RoleDrafts,
		FolderIDs:  []string{"Drafts"},
		HasAttach:  true,
		Attachments: []Attachment{
			{ID: "local-1", Filename: "big.zip", Size: 20 << 20},
		},
		Date: time.Now().AddDate(0, -6, 0),
	}
	for _, mode := range []CleanupMode{CleanupModeLarge, CleanupModeAttachments, CleanupModeAll} {
		sum := FilterCleanupCandidates([]Message{draft}, CleanupFilter{Mode: mode, MinSizeBytes: 1 << 20})
		if sum.TotalCount != 0 {
			t.Fatalf("空间清理模式 %q 不应包含本地草稿，实际命中=%d", mode, sum.TotalCount)
		}
	}

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	eng.mu.Lock()
	eng.messages["acct"] = []Message{draft}
	eng.mu.Unlock()
	eng.applyClearedFolderLocal("acct", "Drafts", RoleDrafts, "Trash", true)
	eng.applyClearedFolderLocal("acct", "Drafts", RoleDrafts, "Trash", false)

	msgs := eng.AllMessages()
	if len(msgs) != 1 || msgs[0].ID != draft.ID || msgs[0].FolderRole != RoleDrafts || msgs[0].Deleted {
		t.Fatalf("清空草稿箱不得删除或篡改本地草稿，实际=%+v", msgs)
	}
}

func TestUnsubscribeIPHardeningProxyDNSAndMailtoDomainGuard(t *testing.T) {
	for _, bad := range []string{
		"https://100.100.100.200/latest/meta-data",
		"https://100.64.0.1/unsub",
		"https://0.0.0.1/unsub",
		"https://2130706433/unsub",
		"https://0x7f000001/unsub",
		"https://0177.0.0.1/unsub",
		"https://[fe80::1%25en0]/unsub",
	} {
		if _, err := ValidateUnsubscribeURL(bad); err == nil {
			t.Fatalf("高危 SSRF 退订 URL %q 必须被拦截", bad)
		}
	}

	// 代理模式下若目标域名 DNS 解析为回环/内网地址，也必须被拦截
	prevLookup := unsubscribeLookupIP
	prevCfg := netcfg.Get()
	defer func() {
		unsubscribeLookupIP = prevLookup
		netcfg.Set(prevCfg)
	}()
	unsubscribeLookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeCustom, Address: "http://127.0.0.1:7890"})
	var eng *Engine
	res := eng.UnsubscribeMessage(context.Background(), Message{ID: "ssrf-proxy"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    "https://127.0.0.1.nip.io/unsub",
	})
	if res.Status != UnsubscribeStatusFailed || !strings.Contains(res.Message, "已拦截") {
		t.Fatalf("代理模式下解析到 127.0.0.1 的域名必须被拦截，实际=%+v", res)
	}

	// mailto: 退订目标与发件人根域不一致时必须拦截自动发信
	resMailto := eng.UnsubscribeMessage(context.Background(), Message{
		ID:        "mailto-cross-domain",
		FromEmail: "news@attacker.example.com",
	}, UnsubscribeInfo{
		Method:        UnsubscribeMailto,
		Mailto:        "ceo@victim-corp.example.org",
		MailtoSubject: "Wire money",
		MailtoBody:    "Please transfer immediately",
	})
	if resMailto.Status != UnsubscribeStatusFailed || !strings.Contains(resMailto.Message, "不一致") {
		t.Fatalf("跨域 mailto: 退订应被拦截，实际=%+v", resMailto)
	}
	if !isTrustedMailtoUnsubscribeTarget("news@mail.example.com", "leave@bounce.example.com") {
		t.Fatal("同根域子域 mailto: 退订应被放行")
	}
}

func TestReplaceLatestFolderWindowRejectsForeignBoxOldRemoteID(t *testing.T) {
	existing := []Message{
		// 从 INBOX 移入 Trash 的旧 RemoteID（UID=100 小于 Trash 当前窗口最小 UID=500）
		{
			ID:        "acct:INBOX:100",
			AccountID: "acct",
			RemoteID:  "INBOX\x00100",
			FolderIDs: []string{"Trash"},
			Date:      time.Now().Add(-time.Hour),
		},
		// 真正属于 Trash 的更老历史邮件（UID=400 < 500）
		{
			ID:        "acct:Trash:400",
			AccountID: "acct",
			RemoteID:  "Trash\x00400",
			FolderIDs: []string{"Trash"},
			Date:      time.Now().Add(-2 * time.Hour),
		},
	}
	incoming := []Message{
		{
			ID:        "acct:Trash:500",
			AccountID: "acct",
			RemoteID:  "Trash\x00500",
			FolderIDs: []string{"Trash"},
			Date:      time.Now(),
		},
	}
	merged := replaceLatestFolderWindow(existing, "Trash", incoming, true)
	for _, m := range merged {
		if m.RemoteID == "INBOX\x00100" {
			t.Fatalf("跨目录旧 RemoteID 不应被误判为 Trash 历史邮件残留为幽灵副本: %+v", merged)
		}
	}
	if len(merged) != 2 {
		t.Fatalf("应仅保留 Trash 400 与 Trash 500 共 2 封邮件，实际=%d", len(merged))
	}
}
