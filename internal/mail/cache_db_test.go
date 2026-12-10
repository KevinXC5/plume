package mail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

func TestMailDBPersistReloadAndLazyBodyHTML(t *testing.T) {
	root := t.TempDir()
	st, err := store.New(root)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}

	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	acct := AccountConfig{
		ID:       "acct-sql-1",
		Provider: Provider163,
		Email:    "user@163.com",
		Label:    "163 邮箱",
		ColorHex: "#DC2626",
	}
	now := time.Now().Truncate(time.Second)
	largeHTML := "<html><body><h1>产品周报</h1><p>" + strings.Repeat("正文内容", 8000) + "</p></body></html>"

	prov := &stubSyncProvider{
		emitBat: true,
		messages: []Message{
			{
				ID:              "acct-sql-1:INBOX:101",
				RemoteID:        "INBOX 101",
				ThreadID:        "thread-1",
				MessageID:       "<msg-101@163.com>",
				AccountID:       acct.ID,
				AccountLabel:    acct.Label,
				AccountColorHex: acct.ColorHex,
				Provider:        Provider163,
				FromName:        "张三",
				FromEmail:       "zhangsan@example.com",
				To:              []string{"user@163.com"},
				Cc:              []string{"boss@example.com"},
				Subject:         "关于中移物联网架构评审的通知",
				Snippet:         "请查阅最新产品周报与架构方案",
				BodyText:        "请查阅最新产品周报与架构方案，包含 SQLite 迁移说明。",
				BodyHTML:        largeHTML,
				BodyFullLoaded:  true,
				Date:            now,
				Unread:          true,
				Starred:         true,
				FolderRole:      RoleInbox,
				FolderIDs:       []string{"INBOX"},
				Attachments: []Attachment{{
					ID:          "att-1",
					Filename:    "architecture.pdf",
					ContentType: "application/pdf",
					Size:        102400,
				}},
				HasAttach:       true,
				AvatarText:      "张",
				AvatarColorHex:  "#2563EB",
				AISummaryPoints: []string{"本周完成存储层迁移", "下周进入压测"},
				QuickReplies:    []string{"收到，已阅"},
			},
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	if err := eng.saveAccountsLocked(); err != nil {
		eng.mu.Unlock()
		t.Fatalf("saveAccountsLocked failed: %v", err)
	}
	eng.providers[acct.ID] = prov
	eng.mu.Unlock()

	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("SyncAccount failed: %v", err)
	}

	// 验证入库后内存中的 HTML 已清空瘦身，但可通过 LoadMessageHTML 毫秒级按需读取
	msgs := eng.AllMessages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].BodyHTML != "" {
		t.Fatalf("expected in-memory BodyHTML to be cleared after SQLite persistence")
	}
	if !msgs[0].HasHTML() || msgs[0].BodyHTMLBytes != len(largeHTML) {
		t.Fatalf("unexpected HTML metadata: hasHTML=%v bytes=%d want=%d", msgs[0].HasHTML(), msgs[0].BodyHTMLBytes, len(largeHTML))
	}
	if got := eng.LoadMessageHTML(msgs[0]); got != largeHTML {
		t.Fatalf("LoadMessageHTML mismatch: got len=%d want len=%d", len(got), len(largeHTML))
	}

	// 验证收到 512 KiB 截断同步时不会覆写已经完整加载的 HTML 正文
	truncMsg := msgs[0]
	truncMsg.BodyHTML = "<p>truncated</p>"
	truncMsg.BodyHTMLRef = ""
	truncMsg.BodyHTMLBytes = len(truncMsg.BodyHTML)
	truncMsg.BodyTruncated = true
	truncMsg.BodyFullLoaded = false
	prov.setMessages([]Message{truncMsg})
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("second SyncAccount failed: %v", err)
	}
	if got := eng.LoadMessageHTML(eng.AllMessages()[0]); got != largeHTML {
		t.Fatalf("expected full HTML to be preserved against truncated sync, got len=%d want len=%d", len(got), len(largeHTML))
	}

	// 验证标已读单行更新持久化（不触发全量重写）
	eng.SetReadLocal(acct.ID, "INBOX 101", true)

	// 关闭引擎并重新启动新实例，验证 SQLite 冷启动恢复完整无损
	eng.Close()

	// 确认不再生成旧版按账号拆分的 JSON 缓存文件
	if _, err := os.Stat(st.MailDBPath()); err != nil {
		t.Fatalf("expected SQLite mail.db to exist: %v", err)
	}
	if _, err := os.Stat(root + "/cache/" + acct.ID + ".json"); !os.IsNotExist(err) {
		t.Fatalf("expected legacy account JSON cache not to exist")
	}

	eng2, err := NewEngine(st)
	if err != nil {
		t.Fatalf("reopen NewEngine failed: %v", err)
	}
	t.Cleanup(eng2.Close)

	reloaded := eng2.AllMessages()
	if len(reloaded) != 1 {
		t.Fatalf("expected 1 reloaded message, got %d", len(reloaded))
	}
	gotMsg := reloaded[0]
	if gotMsg.Subject != "关于中移物联网架构评审的通知" || gotMsg.Unread != false || !gotMsg.Starred {
		t.Fatalf("unexpected reloaded message fields: %+v", gotMsg)
	}
	if len(gotMsg.Attachments) != 1 || gotMsg.Attachments[0].Filename != "architecture.pdf" {
		t.Fatalf("unexpected reloaded attachments: %+v", gotMsg.Attachments)
	}
	if len(gotMsg.AISummaryPoints) != 2 || len(gotMsg.QuickReplies) != 1 {
		t.Fatalf("unexpected reloaded AI fields: summary=%+v replies=%+v", gotMsg.AISummaryPoints, gotMsg.QuickReplies)
	}
	if html := eng2.LoadMessageHTML(gotMsg); html != largeHTML {
		t.Fatalf("reloaded LoadMessageHTML mismatch: got len=%d want len=%d", len(html), len(largeHTML))
	}

	// 验证 FTS5（英文）与中文子串本地搜索
	enIDs, err := eng2.MailDB().SearchLocalIDs(acct.ID, "SQLite", 20)
	if err != nil || len(enIDs) != 1 || enIDs[0] != gotMsg.ID {
		t.Fatalf("expected English FTS search hit, ids=%v err=%v", enIDs, err)
	}
	zhIDs, err := eng2.MailDB().SearchLocalIDs(acct.ID, "物联网", 20)
	if err != nil || len(zhIDs) != 1 || zhIDs[0] != gotMsg.ID {
		t.Fatalf("expected Chinese substring search hit, ids=%v err=%v", zhIDs, err)
	}

	// 验证 ClearLocalCache 清空全部邮件缓存与正文，但保留账号
	eng2.ClearLocalCache()
	if len(eng2.AllMessages()) != 0 {
		t.Fatalf("expected empty messages after ClearLocalCache, got %d", len(eng2.AllMessages()))
	}
	if html := eng2.LoadMessageHTML(gotMsg); html != "" {
		t.Fatalf("expected empty HTML after ClearLocalCache, got len=%d", len(html))
	}
	if len(eng2.Accounts()) != 1 {
		t.Fatalf("ClearLocalCache should preserve accounts, got %d", len(eng2.Accounts()))
	}
}

func TestMailDBConcurrentAccessAndCascadeDelete(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	db, err := OpenMailDB(st.MailDBPath())
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	const workers = 6
	const perWorker = 15
	var wg sync.WaitGroup
	errCh := make(chan error, workers*perWorker)

	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			acctID := fmt.Sprintf("acct-%d", w%2)
			for i := 0; i < perWorker; i++ {
				id := fmt.Sprintf("%s:INBOX:%d-%d", acctID, w, i)
				msg := Message{
					ID:         id,
					AccountID:  acctID,
					RemoteID:   fmt.Sprintf("INBOX %d-%d", w, i),
					Subject:    fmt.Sprintf("Concurrent Mail %d-%d", w, i),
					BodyText:   "并发压力测试邮件正文",
					BodyHTML:   fmt.Sprintf("<p>body %d-%d</p>", w, i),
					Date:       time.Now(),
					Unread:     true,
					FolderRole: RoleInbox,
					FolderIDs:  []string{"INBOX"},
				}
				if err := db.UpsertMessages([]Message{msg}); err != nil {
					errCh <- err
					return
				}
				if err := db.UpdateReadState(acctID, msg.RemoteID, false, nil); err != nil {
					errCh <- err
					return
				}
				if _, err := db.LoadBodyHTML(id); err != nil {
					errCh <- err
					return
				}
				if _, err := db.SearchLocalIDs(acctID, "Concurrent", 10); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent MailDB operation failed: %v", err)
	}

	// 验证删除单个账号时外键级联清理正文与索引
	if err := db.DeleteAccountData("acct-0"); err != nil {
		t.Fatalf("DeleteAccountData failed: %v", err)
	}
	_, msgs0, err := db.LoadAccountCache("acct-0")
	if err != nil || len(msgs0) != 0 {
		t.Fatalf("expected acct-0 empty after delete, len=%d err=%v", len(msgs0), err)
	}
	if _, err := db.LoadBodyHTML("acct-0:INBOX:0-0"); !os.IsNotExist(err) {
		t.Fatalf("expected acct-0 body HTML cascaded deleted, got err=%v", err)
	}
	_, msgs1, err := db.LoadAccountCache("acct-1")
	if err != nil || len(msgs1) == 0 {
		t.Fatalf("expected acct-1 untouched after deleting acct-0, len=%d err=%v", len(msgs1), err)
	}
}

func TestMailDBZlibCompressionAndInlineImageDedupGC(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	db, err := OpenMailDB(st.MailDBPath())
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// 构造两张内嵌图片（>128B）：sharedPNG 被两封邮件复用，onlyJPEG 仅被 msgB 引用
	sharedPNG := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0x42, 0x24, 0x99, 0x11}, 600)...)
	onlyJPEG := append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{0x7a, 0x33, 0x18, 0xc0}, 500)...)

	sharedSum := sha256.Sum256(sharedPNG)
	sharedHash := hex.EncodeToString(sharedSum[:])
	onlySum := sha256.Sum256(onlyJPEG)
	onlyHash := hex.EncodeToString(onlySum[:])

	sharedURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(sharedPNG)
	onlyURI := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(onlyJPEG)

	htmlA := `<html><body><div class="header">` + strings.Repeat("<p>重复的 HTML 正文段落用于验证 zlib 高压缩比。</p>", 40) +
		`<img src="` + sharedURI + `"></div></body></html>`
	htmlB := `<html><body><div class="body">` + strings.Repeat("<p>另一封带相同公司签名 Logo 与独立截图的邮件。</p>", 30) +
		`<img src="` + sharedURI + `"><img src="` + onlyURI + `"></div></body></html>`

	msgA := Message{
		ID:         "acct-img:INBOX:1",
		AccountID:  "acct-img",
		RemoteID:   "INBOX 1",
		Subject:    "含内嵌图邮件 A",
		BodyHTML:   htmlA,
		Date:       time.Now(),
		FolderRole: RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}
	msgB := Message{
		ID:         "acct-img:INBOX:2",
		AccountID:  "acct-img",
		RemoteID:   "INBOX 2",
		Subject:    "含内嵌图邮件 B",
		BodyHTML:   htmlB,
		Date:       time.Now().Add(time.Minute),
		FolderRole: RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}

	if err := db.UpsertMessages([]Message{msgA, msgB}); err != nil {
		t.Fatalf("UpsertMessages failed: %v", err)
	}

	// 1. 验证 message_bodies 已启用 zlib 压缩且不含冗长 base64
	var (
		storedBlob   []byte
		compressType int
	)
	if err := db.db.QueryRow(`SELECT body_html, compress_type FROM message_bodies WHERE message_id = ?`, msgA.ID).Scan(&storedBlob, &compressType); err != nil {
		t.Fatalf("query message_bodies failed: %v", err)
	}
	if compressType != bodyCompressZlib {
		t.Fatalf("expected compress_type=%d (zlib), got %d", bodyCompressZlib, compressType)
	}
	if len(storedBlob) >= len(htmlA)/4 {
		t.Fatalf("expected compressed HTML without base64 to be much smaller: blob=%d orig=%d", len(storedBlob), len(htmlA))
	}
	strippedA, err := decompressHTMLPayload(storedBlob, compressType)
	if err != nil {
		t.Fatalf("decompressHTMLPayload failed: %v", err)
	}
	if strings.Contains(strippedA, "data:image/") || !strings.Contains(strippedA, inlineImageRefPrefix+sharedHash) {
		t.Fatalf("expected stripped HTML to hold compact image ref, got snippet=%q", strippedA[:min(len(strippedA), 200)])
	}

	// 2. 验证 256 桶磁盘二进制文件真实存在且为无 base64 膨胀的原始字节
	sharedPartPath := filepath.Join(db.PartsDir(), sharedHash[:2], sharedHash)
	onlyPartPath := filepath.Join(db.PartsDir(), onlyHash[:2], onlyHash)
	rawSharedDisk, err := os.ReadFile(sharedPartPath)
	if err != nil {
		t.Fatalf("expected shared PNG binary part on disk: %v", err)
	}
	if !bytes.Equal(rawSharedDisk, sharedPNG) {
		t.Fatalf("shared PNG binary content mismatch: got len=%d want len=%d", len(rawSharedDisk), len(sharedPNG))
	}
	rawOnlyDisk, err := os.ReadFile(onlyPartPath)
	if err != nil || !bytes.Equal(rawOnlyDisk, onlyJPEG) {
		t.Fatalf("only JPEG binary part mismatch: err=%v len=%d", err, len(rawOnlyDisk))
	}

	// 3. 验证按需加载 HTML 100% 透明还原为原始 data URI
	gotA, err := db.LoadBodyHTML(msgA.ID)
	if err != nil || gotA != htmlA {
		t.Fatalf("LoadBodyHTML(msgA) mismatch: err=%v len=%d want=%d", err, len(gotA), len(htmlA))
	}
	gotB, err := db.LoadBodyHTML(msgB.ID)
	if err != nil || gotB != htmlB {
		t.Fatalf("LoadBodyHTML(msgB) mismatch: err=%v len=%d want=%d", err, len(gotB), len(htmlB))
	}

	// 4. 删除 msgB：独有 JPEG 应自动回收，共享 PNG 因 msgA 仍引用必须保留
	if err := db.DeleteMessageByID(msgB.ID); err != nil {
		t.Fatalf("DeleteMessageByID(msgB) failed: %v", err)
	}
	if _, err := os.Stat(onlyPartPath); !os.IsNotExist(err) {
		t.Fatalf("expected unreferenced JPEG part deleted, err=%v", err)
	}
	if _, err := os.Stat(sharedPartPath); err != nil {
		t.Fatalf("expected shared PNG still present while msgA exists: %v", err)
	}
	if gotA2, err := db.LoadBodyHTML(msgA.ID); err != nil || gotA2 != htmlA {
		t.Fatalf("msgA HTML should still render after deleting msgB: err=%v", err)
	}

	// 5. 再删除 msgA：共享 PNG 零引用后也应彻底回收
	if err := db.DeleteMessageByID(msgA.ID); err != nil {
		t.Fatalf("DeleteMessageByID(msgA) failed: %v", err)
	}
	if _, err := os.Stat(sharedPartPath); !os.IsNotExist(err) {
		t.Fatalf("expected shared PNG part garbage-collected after deleting last reference, err=%v", err)
	}
}

func TestInspectLocalStorageDirsSkipsNestedLogsDir(t *testing.T) {
	cacheDir := t.TempDir()
	logsDir := filepath.Join(cacheDir, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatalf("mkdir logsDir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "mail.db"), bytes.Repeat([]byte("a"), 2048), 0o600); err != nil {
		t.Fatalf("write mail.db failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "plume.log"), bytes.Repeat([]byte("b"), 512), 0o600); err != nil {
		t.Fatalf("write plume.log failed: %v", err)
	}

	stats := InspectLocalStorageDirs(cacheDir, logsDir)
	if stats.CacheBytes != 2048 || stats.CacheFiles != 1 {
		t.Fatalf("expected CacheBytes=2048 CacheFiles=1 (excluding nested logsDir), got %+v", stats)
	}
	if stats.LogBytes != 512 || stats.LogFiles != 1 {
		t.Fatalf("expected LogBytes=512 LogFiles=1, got %+v", stats)
	}
	if stats.TotalBytes != 2560 {
		t.Fatalf("expected TotalBytes=2560, got %d", stats.TotalBytes)
	}
}

func TestLoadBodyHTMLRawAndResolveInlineImage(t *testing.T) {
	db, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()

	// 模拟 TinyMCE 同图双属性引用（src + data-mce-src）的大体积 PNG
	bigPNG := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0x42}, 65536)...)
	bigSum := sha256.Sum256(bigPNG)
	bigHash := hex.EncodeToString(bigSum[:])
	bigURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(bigPNG)
	rawHTML := fmt.Sprintf(`<p>质检一图通</p><img src="%s" data-mce-src="%s">`, bigURI, bigURI)

	msg := Message{
		ID:         "acct-1:INBOX:100",
		AccountID:  "acct-1",
		RemoteID:   "INBOX\x00100",
		Subject:    "大长图测试",
		BodyHTML:   rawHTML,
		FolderRole: RoleInbox,
		Date:       time.Now(),
	}
	if err := db.UpsertMessages([]Message{msg}); err != nil {
		t.Fatalf("UpsertMessages failed: %v", err)
	}

	// 1. LoadBodyHTMLRaw 必须返回紧凑的 plume-img://<hash>，绝不展开 Base64
	compact, err := db.LoadBodyHTMLRaw(msg.ID)
	if err != nil {
		t.Fatalf("LoadBodyHTMLRaw failed: %v", err)
	}
	if strings.Contains(compact, "data:image/") {
		t.Fatalf("LoadBodyHTMLRaw 不应展开 Base64 data URI")
	}
	wantToken := InlineImageRefPrefix + bigHash
	if strings.Count(compact, wantToken) != 2 {
		t.Fatalf("应保留 2 处 %s 占位符，实际=%q", wantToken, compact)
	}
	if len(compact) > 512 {
		t.Fatalf("紧凑 HTML 应仅几百字节，实际=%d", len(compact))
	}

	// 2. ResolveInlineImage 应返回原始二进制文件路径与正确 MIME，并拒绝非法哈希/路径穿越
	partPath, ct, ok := db.ResolveInlineImage(bigHash)
	if !ok || ct != "image/png" {
		t.Fatalf("ResolveInlineImage 失败: ok=%v ct=%q path=%q", ok, ct, partPath)
	}
	diskData, err := os.ReadFile(partPath)
	if err != nil || !bytes.Equal(diskData, bigPNG) {
		t.Fatalf("磁盘二进制与原图不一致: err=%v len=%d", err, len(diskData))
	}
	for _, bad := range []string{"", "../etc/passwd", "not-a-hash", strings.Repeat("z", 64), strings.Repeat("0", 64)} {
		if _, _, badOK := db.ResolveInlineImage(bad); badOK {
			t.Fatalf("非法或不存在哈希 %q 不应解析成功", bad)
		}
	}

	// 3. ExpandInlineImages 应可将双处占位符精确还原为原始自包含 HTML
	if expanded := db.ExpandInlineImages(compact); expanded != rawHTML {
		t.Fatalf("ExpandInlineImages 还原结果不一致: got len=%d want len=%d", len(expanded), len(rawHTML))
	}
}

func TestMailDBShrinkMemoryAndBoundedLiteral(t *testing.T) {
	db, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()

	err = db.UpsertMessages([]Message{{
		ID:        "acct-shrink:INBOX:1",
		RemoteID:  "1",
		AccountID: "acct-shrink",
		Subject:   "收缩测试",
		BodyHTML:  "<p>" + strings.Repeat("hello ", 400) + "</p>",
		Date:      time.Now(),
		FolderIDs: []string{"INBOX"},
	}})
	if err != nil {
		t.Fatalf("UpsertMessages failed: %v", err)
	}

	// 验证轻度与深度收缩均不影响后续正文按需读取
	db.ShrinkMemory(false)
	db.ShrinkMemory(true)

	got, err := db.LoadBodyHTML("acct-shrink:INBOX:1")
	if err != nil || !strings.Contains(got, "hello") {
		t.Fatalf("ShrinkMemory 后正文读取异常: err=%v len=%d", err, len(got))
	}

	// 验证 readBoundedLiteral 对超长流截断并排空剩余字节，避免 IMAP 帧错位
	src := strings.NewReader(strings.Repeat("x", 1024))
	limited, err := readBoundedLiteral(src, 128)
	if err != nil {
		t.Fatalf("readBoundedLiteral failed: %v", err)
	}
	if len(limited) != 128 {
		t.Fatalf("expected 128 bytes, got %d", len(limited))
	}
	if src.Len() != 0 {
		t.Fatalf("超出上限的剩余字节应已安全排空，实际剩余=%d", src.Len())
	}
}
