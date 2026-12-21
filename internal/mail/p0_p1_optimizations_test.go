package mail

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	stdmail "net/mail"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/KevinXC5/plume/internal/store"
)

func TestMailDBLazyBodyTextAndLegacyV4Migration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy_v4.db")

	// 1. 手工构造 v4 旧版数据库：messages 主表直接存储明文大段 body_text，messages_fts 为旧版 unicode61
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite failed: %v", err)
	}
	v4Setup := []string{
		`PRAGMA journal_mode = WAL;`,
		`CREATE TABLE folders (
			account_id TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT '', unread INTEGER NOT NULL DEFAULT 0,
			total INTEGER NOT NULL DEFAULT 0, color_hex TEXT NOT NULL DEFAULT '',
			sort_order INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
			uid_validity INTEGER NOT NULL DEFAULT 0, last_synced_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, id)
		);`,
		`CREATE TABLE messages (
			id TEXT PRIMARY KEY, account_id TEXT NOT NULL, remote_id TEXT NOT NULL,
			thread_id TEXT NOT NULL DEFAULT '', message_id TEXT NOT NULL DEFAULT '',
			account_label TEXT NOT NULL DEFAULT '', account_color_hex TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '', from_name TEXT NOT NULL DEFAULT '',
			from_email TEXT NOT NULL DEFAULT '', to_json TEXT NOT NULL DEFAULT '[]',
			cc_json TEXT NOT NULL DEFAULT '[]', subject TEXT NOT NULL DEFAULT '',
			snippet TEXT NOT NULL DEFAULT '', body_text TEXT NOT NULL DEFAULT '',
			has_html INTEGER NOT NULL DEFAULT 0, body_html_bytes INTEGER NOT NULL DEFAULT 0,
			body_truncated INTEGER NOT NULL DEFAULT 0, body_full_loaded INTEGER NOT NULL DEFAULT 0,
			date_unix_ns INTEGER NOT NULL DEFAULT 0, unread INTEGER NOT NULL DEFAULT 0,
			starred INTEGER NOT NULL DEFAULT 0, archived INTEGER NOT NULL DEFAULT 0,
			deleted INTEGER NOT NULL DEFAULT 0, folder_role TEXT NOT NULL DEFAULT '',
			folder_ids_json TEXT NOT NULL DEFAULT '[]', attachments_json TEXT NOT NULL DEFAULT '[]',
			has_attach INTEGER NOT NULL DEFAULT 0, avatar_text TEXT NOT NULL DEFAULT '',
			avatar_color_hex TEXT NOT NULL DEFAULT '', aggregate_hint TEXT NOT NULL DEFAULT '',
			hero_json TEXT NOT NULL DEFAULT '', ai_summary_json TEXT NOT NULL DEFAULT '[]',
			quick_replies_json TEXT NOT NULL DEFAULT '[]', updated_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE message_bodies (
			message_id TEXT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
			body_html BLOB NOT NULL DEFAULT X'', compress_type INTEGER NOT NULL DEFAULT 0,
			raw_bytes INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE VIRTUAL TABLE messages_fts USING fts5(
			message_id UNINDEXED, account_id UNINDEXED,
			subject, from_name, from_email, snippet, body_text, tokenize = 'unicode61'
		);`,
		`PRAGMA user_version = 4;`,
	}
	for _, q := range v4Setup {
		if _, err := rawDB.Exec(q); err != nil {
			_ = rawDB.Close()
			t.Fatalf("setup v4 statement failed (%s): %v", q, err)
		}
	}

	legacyBody := strings.Repeat("历史纯文本长邮件段落内容，", 300) + "尾部唯一标识：跨代际迁移零丢失校验码9527。"
	if _, err := rawDB.Exec(`
		INSERT INTO messages (id, account_id, remote_id, subject, snippet, body_text, date_unix_ns, unread, folder_role, folder_ids_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'inbox', '["INBOX"]')
	`, "acct-v4:INBOX:1", "acct-v4", "INBOX\x001", "第四季度账单汇总", "历史纯文本长邮件段落内容", legacyBody, time.Now().UnixNano()); err != nil {
		_ = rawDB.Close()
		t.Fatalf("insert legacy row failed: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB failed: %v", err)
	}

	// 2. 使用 OpenMailDB 打开触发 v4 -> v5 无损压缩迁移与 trigram FTS 重建
	mdb, err := OpenMailDB(dbPath)
	if err != nil {
		t.Fatalf("OpenMailDB v5 migration failed: %v", err)
	}
	defer mdb.Close()

	var inlineRemains string
	if err := mdb.db.QueryRow(`SELECT body_text FROM messages WHERE id = ?`, "acct-v4:INBOX:1").Scan(&inlineRemains); err != nil {
		t.Fatalf("query migrated messages row failed: %v", err)
	}
	if inlineRemains != "" {
		t.Fatalf("迁移后 messages 主表的 body_text 应清空瘦身，实际长度=%d", len(inlineRemains))
	}

	_, loaded, err := mdb.LoadAccountCache("acct-v4")
	if err != nil || len(loaded) != 1 {
		t.Fatalf("LoadAccountCache failed: len=%d err=%v", len(loaded), err)
	}
	msg := loaded[0]
	if msg.BodyText != "" {
		t.Fatalf("LoadAccountCache 不应将 BodyText 常驻内存，实际长度=%d", len(msg.BodyText))
	}
	if !msg.HasText() || msg.BodyTextBytes != len(legacyBody) {
		t.Fatalf("外置纯文本元数据不准确: HasText=%v bytes=%d want=%d", msg.HasText(), msg.BodyTextBytes, len(legacyBody))
	}
	totalEst, _ := EstimateMessageBytes(msg)
	if totalEst < int64(len(legacyBody)) {
		t.Fatalf("懒加载后 EstimateMessageBytes 应计入 BodyTextBytes，实际=%d 期望>=%d", totalEst, len(legacyBody))
	}

	gotText, err := mdb.LoadBodyText(msg.BodyTextRef)
	if err != nil || gotText != legacyBody {
		t.Fatalf("LoadBodyText 解压还原不一致: err=%v len=%d want=%d", err, len(gotText), len(legacyBody))
	}

	// 3. 验证迁移后的 trigram FTS5 能直接命中外置正文尾部的中文关键词
	hits, err := mdb.SearchLocalIDs("acct-v4", "零丢失校验码9527", 10)
	if err != nil || len(hits) != 1 || hits[0] != msg.ID {
		t.Fatalf("v4->v5 迁移后 FTS5 搜索外置正文失败: hits=%v err=%v", hits, err)
	}

	// 4. 验证仅持 BodyTextRef（内存 BodyText 为空）做元数据 Upsert 时不会覆盖丢失外置正文与 FTS 索引
	msg.Starred = true
	if err := mdb.UpsertMessages([]Message{msg}); err != nil {
		t.Fatalf("UpsertMessages with BodyTextRef failed: %v", err)
	}
	gotAfterUpsert, err := mdb.LoadBodyText(msg.ID)
	if err != nil || gotAfterUpsert != legacyBody {
		t.Fatalf("仅引用态 Upsert 后外置正文不应丢失: err=%v len=%d", err, len(gotAfterUpsert))
	}
	hitsAfter, err := mdb.SearchLocalIDs("acct-v4", "零丢失校验码9527", 10)
	if err != nil || len(hitsAfter) != 1 || hitsAfter[0] != msg.ID {
		t.Fatalf("仅引用态 Upsert 后 FTS5 正文索引不应丢失: hits=%v err=%v", hitsAfter, err)
	}
}

func TestMailDBTrigramFTSAndShortTokenSearch(t *testing.T) {
	db, err := OpenMailDB(filepath.Join(t.TempDir(), "fts_trigram.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()

	now := time.Now()
	msgs := []Message{
		{
			ID:        "a1:INBOX:1",
			AccountID: "a1",
			RemoteID:  "INBOX\x001",
			FromName:  "王工",
			FromEmail: "wang@cmict.com",
			Subject:   "常规运维通告",
			Snippet:   "摘要不含正文深处秘密词",
			BodyText:  strings.Repeat("前置常规说明文本。", 60) + "核心结论：已启用多活容灾网关与 PostgreSQL 读写分离。",
			Date:      now.Add(-time.Minute),
		},
		{
			ID:        "a1:INBOX:2",
			AccountID: "a1",
			RemoteID:  "INBOX\x002",
			FromName:  "李娜",
			FromEmail: "lina@studio.dev",
			Subject:   "设计评审",
			Snippet:   "周四下午见",
			BodyText:  "本次重点核对 AI 摘要卡片与暗色对比度。",
			Date:      now,
		},
	}
	if err := db.UpsertMessages(msgs); err != nil {
		t.Fatalf("UpsertMessages failed: %v", err)
	}

	// >=3 字中文子串（仅在外置压缩正文中出现）
	if ids, err := db.SearchLocalIDs("a1", "多活容灾网关", 10); err != nil || len(ids) != 1 || ids[0] != "a1:INBOX:1" {
		t.Fatalf("中文 trigram 正文搜索失败: ids=%v err=%v", ids, err)
	}
	// >=3 字符英文大小写不敏感子串
	if ids, err := db.SearchLocalIDs("a1", "postgresql", 10); err != nil || len(ids) != 1 || ids[0] != "a1:INBOX:1" {
		t.Fatalf("英文大小写不敏感 trigram 搜索失败: ids=%v err=%v", ids, err)
	}
	// 1~2 字符短词（"AI" 与 "李"）
	if ids, err := db.SearchLocalIDs("a1", "AI", 10); err != nil || len(ids) != 1 || ids[0] != "a1:INBOX:2" {
		t.Fatalf("2 字符短词外置正文搜索失败: ids=%v err=%v", ids, err)
	}
	if ids, err := db.SearchLocalIDs("a1", "李", 10); err != nil || len(ids) != 1 || ids[0] != "a1:INBOX:2" {
		t.Fatalf("单字发件人搜索失败: ids=%v err=%v", ids, err)
	}
	// 混合（2 字短词 + >=3 字 trigram 词）
	if ids, err := db.SearchLocalIDs("a1", "王工 读写分离", 10); err != nil || len(ids) != 1 || ids[0] != "a1:INBOX:1" {
		t.Fatalf("短词+长词组合搜索失败: ids=%v err=%v", ids, err)
	}
	// 删除后 rowid 索引同步清理
	if err := db.DeleteMessageByID("a1:INBOX:1"); err != nil {
		t.Fatalf("DeleteMessageByID failed: %v", err)
	}
	if ids, err := db.SearchLocalIDs("a1", "多活容灾网关", 10); err != nil || len(ids) != 0 {
		t.Fatalf("删除邮件后 FTS 应不再命中: ids=%v err=%v", ids, err)
	}
}

func TestBodyStructureTruncatedAttachmentsAndPartDecode(t *testing.T) {
	// 模拟一封 512 KiB 截断邮件：
	// Section 1.1: text/html（引用了 cid:logo-1）
	// Section 1.2: image/png（内联 cid:logo-1，不应出现在附件栏）
	// Section 2: application/pdf（在 512 KiB 处只被读到 4096 字节，真实 Base64 编码体积对应约 3 MiB）
	// Section 3: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet（完全在 512 KiB 之外，parsedAtts 中缺失）
	bs := &imap.BodyStructureMultiPart{
		Subtype: "mixed",
		Children: []imap.BodyStructure{
			&imap.BodyStructureMultiPart{
				Subtype: "related",
				Children: []imap.BodyStructure{
					&imap.BodyStructureSinglePart{
						Type:    "text",
						Subtype: "html",
						Size:    600 * 1024,
					},
					&imap.BodyStructureSinglePart{
						Type:     "image",
						Subtype:  "png",
						ID:       "<logo-1>",
						Encoding: "base64",
						Size:     8192,
						Extended: &imap.BodyStructureSinglePartExt{
							Disposition: &imap.BodyStructureDisposition{
								Value:  "attachment",
								Params: map[string]string{"filename": "logo.png"},
							},
						},
					},
				},
			},
			&imap.BodyStructureSinglePart{
				Type:     "application",
				Subtype:  "pdf",
				Encoding: "base64",
				Size:     4 * 1024 * 1024,
				Extended: &imap.BodyStructureSinglePartExt{
					Disposition: &imap.BodyStructureDisposition{
						Value:  "attachment",
						Params: map[string]string{"filename": "=?UTF-8?B?5p625p6E6K+E5a6h5qCH5YeGLnBkZg==?="}, // 架构评审标准.pdf
					},
				},
			},
			&imap.BodyStructureSinglePart{
				Type:     "application",
				Subtype:  "xlsx",
				Encoding: "base64",
				Size:     2 * 1024 * 1024,
				Extended: &imap.BodyStructureSinglePartExt{
					Disposition: &imap.BodyStructureDisposition{
						Value:  "attachment",
						Params: map[string]string{"filename": "budget-2027.xlsx"},
					},
				},
			},
		},
	}

	partialParsed := []Attachment{
		{
			ID:          "part-2",
			Filename:    "架构评审标准.pdf",
			ContentType: "application/pdf",
			Size:        4096, // 截断后的残缺大小
		},
	}
	htmlBody := `<html><body><img src="cid:logo-1"><p>正文</p></body></html>`
	merged := mergeAttachmentsWithBodyStructure(bs, partialParsed, htmlBody, map[string]string{"logo-1": "data:image/png;base64,AA=="}, true)
	if len(merged) != 2 {
		t.Fatalf("应包含 2 个真实附件且排除 cid 内联图，实际=%+v", merged)
	}
	if merged[0].ID != "part-2" || merged[0].Section != "2" || merged[0].Size <= 2*1024*1024 {
		t.Fatalf("截断附件体积与 Section 应由 BODYSTRUCTURE 修正，实际=%+v", merged[0])
	}
	if merged[1].ID != "part-3" || merged[1].Section != "3" || merged[1].Filename != "budget-2027.xlsx" || merged[1].Size <= 1024*1024 {
		t.Fatalf("位于 512 KiB 之后的第二个附件应由 BODYSTRUCTURE 补齐，实际=%+v", merged[1])
	}

	// 验证按旧 ID ("part-3") 和新 Section ("3" / "sec-3") 均可精确定位到对应 MIME Section 路径
	for _, queryID := range []string{"part-3", "sec-3", "3"} {
		path, sp, ok := resolveAttachmentPartFromBodyStructure(bs, queryID)
		if !ok || len(path) != 1 || path[0] != 3 || sp == nil || sp.Subtype != "xlsx" {
			t.Fatalf("resolveAttachmentPartFromBodyStructure(%q) 失败: ok=%v path=%v sp=%v", queryID, ok, path, sp)
		}
	}

	// 验证单 Part 编码流解码与 25 MiB 上限保护
	origPayload := bytes.Repeat([]byte("Plume-Section-Download-OK!"), 1024)
	b64Lines := base64.StdEncoding.EncodeToString(origPayload)
	var wrapped bytes.Buffer
	for i := 0; i < len(b64Lines); i += 76 {
		end := min(i+76, len(b64Lines))
		wrapped.WriteString(b64Lines[i:end])
		wrapped.WriteString("\r\n")
	}
	decoded, err := decodeIMAPPartBytes(wrapped.Bytes(), "base64", maxAttachmentDownloadBytes)
	if err != nil || !bytes.Equal(decoded, origPayload) {
		t.Fatalf("decodeIMAPPartBytes base64 还原失败: err=%v len=%d want=%d", err, len(decoded), len(origPayload))
	}

	oversized := bytes.Repeat([]byte{'X'}, maxAttachmentDownloadBytes+512)
	if _, err := decodeIMAPPartBytes(oversized, "binary", maxAttachmentDownloadBytes); !errors.Is(err, ErrAttachmentTooLarge) {
		t.Fatalf("超出 25 MiB 必须返回 ErrAttachmentTooLarge，实际 err=%v", err)
	}
}

func TestBuildRFC2822MessageIDAndRFC2047AddressEncoding(t *testing.T) {
	raw, err := BuildRFC2822Message("Smith, John", "john.smith@example.org", SendRequest{
		To:       []string{"张三 <zhangsan@example.com>", "plain@example.com"},
		Cc:       []string{"李四(财务部) <lisi@example.com>"},
		Subject:  "合同终稿确认",
		BodyText: "请查收合同终稿。",
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message failed: %v", err)
	}

	// 校验邮件头区域（\r\n\r\n 之前）为纯 7-bit ASCII，不含任何裸 UTF-8 字节
	hdrEnd := bytes.Index(raw, []byte("\r\n\r\n"))
	if hdrEnd <= 0 {
		t.Fatalf("未找到 RFC 2822 头部分隔空行")
	}
	headerBytes := raw[:hdrEnd]
	for i, b := range headerBytes {
		if b >= 0x80 {
			t.Fatalf("邮件头第 %d 字节存在未做 RFC 2047 编码的 8-bit 字节 0x%02x:\n%s", i, b, string(headerBytes))
		}
	}

	parsedMsg, err := stdmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("net/mail.ReadMessage 解析失败: %v", err)
	}

	msgID := strings.TrimSpace(parsedMsg.Header.Get("Message-ID"))
	if !strings.HasPrefix(msgID, "<") || !strings.HasSuffix(msgID, "@example.org>") {
		t.Fatalf("Message-ID 格式不符合预期: %q", msgID)
	}

	fromList, err := stdmail.ParseAddressList(parsedMsg.Header.Get("From"))
	if err != nil || len(fromList) != 1 || fromList[0].Name != "Smith, John" || fromList[0].Address != "john.smith@example.org" {
		t.Fatalf("带逗号发件人解析异常: list=%+v err=%v", fromList, err)
	}

	toList := ParseAddressList(parsedMsg.Header.Get("To"))
	if len(toList) != 2 || toList[0] != "张三 <zhangsan@example.com>" || toList[1] != "plain@example.com" {
		t.Fatalf("To 中文显示名与纯邮箱解码还原异常: %+v (raw=%q)", toList, parsedMsg.Header.Get("To"))
	}

	ccList := ParseAddressList(parsedMsg.Header.Get("Cc"))
	if len(ccList) != 1 || ccList[0] != "李四(财务部) <lisi@example.com>" {
		t.Fatalf("Cc 含括号中文名解码还原异常: %+v (raw=%q)", ccList, parsedMsg.Header.Get("Cc"))
	}

	// CRLF 注入防护测试
	if _, err := BuildRFC2822Message("测试", "a@b.com", SendRequest{
		To:      []string{"张三\r\nBcc: hacker@evil.com <a@b.com>"},
		Subject: "注入测试",
	}); err == nil {
		t.Fatalf("包含 CRLF 的收件人必须拒绝生成邮件")
	}
}

type batchStarArchiveStubProvider struct {
	phase2StubProvider
	starBatchCalls    atomic.Int32
	archiveBatchCalls atomic.Int32
	singleStarCalls   atomic.Int32
	singleArchCalls   atomic.Int32
}

func (p *batchStarArchiveStubProvider) SetStarred(context.Context, string, bool) error {
	p.singleStarCalls.Add(1)
	return nil
}

func (p *batchStarArchiveStubProvider) SetStarredBatch(_ context.Context, remoteIDs []string, _ bool) ([]string, error) {
	p.starBatchCalls.Add(1)
	return append([]string(nil), remoteIDs...), nil
}

func (p *batchStarArchiveStubProvider) Archive(context.Context, string) error {
	p.singleArchCalls.Add(1)
	return nil
}

func (p *batchStarArchiveStubProvider) ArchiveBatch(_ context.Context, remoteIDs []string) ([]string, error) {
	p.archiveBatchCalls.Add(1)
	return append([]string(nil), remoteIDs...), nil
}

func TestEngineBatchStarAndArchive(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	acct := AccountConfig{ID: "acct-batch", Provider: ProviderIMAP, Email: "batch@example.com"}
	if err := st.SaveJSON("accounts.json", []AccountConfig{acct}); err != nil {
		t.Fatalf("save accounts.json failed: %v", err)
	}
	prov := &batchStarArchiveStubProvider{}

	const total = 18
	seed := make([]Message, total)
	rids := make([]string, total)
	for i := 0; i < total; i++ {
		rid := "INBOX\x00" + string(rune('A'+i))
		if i >= 10 {
			rid = "Work\x00" + string(rune('A'+i))
		}
		rids[i] = rid
		seed[i] = Message{
			ID:         acct.ID + ":" + rid,
			RemoteID:   rid,
			AccountID:  acct.ID,
			Subject:    "批量操作测试",
			Date:       time.Now(),
			FolderRole: RoleInbox,
			FolderIDs:  []string{"INBOX"},
		}
	}
	if err := eng.db.UpsertMessages(seed); err != nil {
		t.Fatalf("UpsertMessages failed: %v", err)
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.messages[acct.ID] = seed
	eng.mu.Unlock()

	if err := eng.SetStarredBatch(context.Background(), acct.ID, rids, true); err != nil {
		t.Fatalf("SetStarredBatch failed: %v", err)
	}
	if err := eng.ArchiveBatch(context.Background(), acct.ID, rids); err != nil {
		t.Fatalf("ArchiveBatch failed: %v", err)
	}
	if prov.starBatchCalls.Load() != 1 || prov.singleStarCalls.Load() != 0 {
		t.Fatalf("期望 1 次批量标星调用、0 次逐封调用，实际 batch=%d single=%d", prov.starBatchCalls.Load(), prov.singleStarCalls.Load())
	}
	if prov.archiveBatchCalls.Load() != 1 || prov.singleArchCalls.Load() != 0 {
		t.Fatalf("期望 1 次批量归档调用、0 次逐封调用，实际 batch=%d single=%d", prov.archiveBatchCalls.Load(), prov.singleArchCalls.Load())
	}
	eng.Close()

	// 重启验证单事务批量落盘结果
	eng2, err := NewEngine(st)
	if err != nil {
		t.Fatalf("reopen NewEngine failed: %v", err)
	}
	defer eng2.Close()

	reloaded := eng2.AllMessages()
	if len(reloaded) != total {
		t.Fatalf("期望 %d 封邮件，实际 %d", total, len(reloaded))
	}
	for _, m := range reloaded {
		if !m.Starred || !m.Archived {
			t.Fatalf("重启后星标/归档标志未持久化: id=%s starred=%v archived=%v", m.ID, m.Starred, m.Archived)
		}
	}
}
