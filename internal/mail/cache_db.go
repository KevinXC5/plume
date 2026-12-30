package mail

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	mailDBSchemaVersion        = 5
	sqliteBodyRefPrefix        = "sqlite:"
	sqliteTextRefPrefix        = "sqlite-txt:"
	InlineImageRefPrefix       = "plume-img://"
	InlineImageURLPathPrefix   = "/inline-img/"
	inlineImageRefPrefix       = InlineImageRefPrefix
	inlineImageMinExtractBytes = 128
	htmlCompressMinBytes       = 512
	maxDecompressBodyBytes     = 64 << 20

	bodyCompressNone = 0
	bodyCompressZlib = 1
)

var dataURIImagePattern = regexp.MustCompile(`(?i)data:(image/[a-z0-9.+-]+);base64,([A-Za-z0-9+/=\r\n\t ]+)`)

// IsSafeInlineImageContentType 仅允许非脚本化的静态/动图位图 MIME 类型，严禁 image/svg+xml 或 text/html 等活跃文档。
func IsSafeInlineImageContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	switch ct {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp",
		"image/bmp", "image/avif", "image/x-icon", "image/vnd.microsoft.icon", "image/tiff":
		return true
	default:
		return false
	}
}

type inlineImageBlob struct {
	hash        string
	contentType string
	data        []byte
}

type preparedHTMLBody struct {
	hasNewHTML       bool
	hasHTML          bool
	rawBytes         int
	payload          []byte
	compressType     int
	images           []inlineImageBlob
	refHashes        []string
	hasNewText       bool
	hasText          bool
	textRawBytes     int
	textPayload      []byte
	textCompressType int
}

// MailDB 基于纯 Go SQLite（modernc.org/sqlite，WAL 模式）持久化各账号的文件夹、邮件元数据、
// zlib 压缩 HTML 正文、256 桶去重原始二进制内嵌图与 FTS5 本地全文检索索引。
type MailDB struct {
	mu            sync.RWMutex
	path          string
	partsDir      string
	db            *sql.DB
	closed        bool
	partsMu       sync.Mutex
	inFlightParts map[string]int
}

// OpenMailDB 打开并初始化指定路径的 SQLite 邮件缓存数据库。
func OpenMailDB(dbPath string) (*MailDB, error) {
	cleanPath := filepath.Clean(strings.TrimSpace(dbPath))
	if cleanPath == "" || cleanPath == "." {
		return nil, errors.New("无效的 SQLite 数据库路径")
	}
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o700); err != nil {
		return nil, fmt.Errorf("创建缓存数据库目录失败: %w", err)
	}

	db, err := sql.Open("sqlite", cleanPath)
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite 失败: %w", err)
	}
	// 单连接池 + WAL 模式在桌面端兼顾并发安全与零 SQLITE_BUSY，同时保证所有 PRAGMA 稳定生效。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	m := &MailDB{
		path:          cleanPath,
		partsDir:      filepath.Join(filepath.Dir(cleanPath), "parts"),
		db:            db,
		inFlightParts: map[string]int{},
	}
	if err := m.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	_ = os.Chmod(cleanPath, 0o600)
	return m, nil
}

// Path 返回当前 SQLite 数据库文件路径。
func (m *MailDB) Path() string {
	if m == nil {
		return ""
	}
	return m.path
}

// PartsDir 返回内嵌图片 256 桶原始二进制分桶目录路径。
func (m *MailDB) PartsDir() string {
	if m == nil {
		return ""
	}
	return m.partsDir
}

// Close 优雅执行 WAL checkpoint 并关闭 SQLite 连接。
func (m *MailDB) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return nil
	}
	m.closed = true
	_, _ = m.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	err := m.db.Close()
	m.db = nil
	return err
}

func (m *MailDB) initSchema() error {
	pragmas := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA synchronous = NORMAL;`,
		`PRAGMA foreign_keys = ON;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA temp_store = DEFAULT;`,
		`PRAGMA cache_size = -3000;`,
	}
	for _, p := range pragmas {
		if _, err := m.db.Exec(p); err != nil {
			return fmt.Errorf("初始化 SQLite PRAGMA 失败 (%s): %w", p, err)
		}
	}

	var curVersion int
	_ = m.db.QueryRow(`PRAGMA user_version;`).Scan(&curVersion)
	if curVersion > 0 && curVersion < 2 {
		// v1 -> v2 重建正文与图片表避免旧列冲突；v2 -> v3 仅对 folders 做无损加列迁移，保留全部本地缓存。
		_, _ = m.db.Exec(`DROP TABLE IF EXISTS message_images;`)
		_, _ = m.db.Exec(`DROP TABLE IF EXISTS message_bodies;`)
	}
	if curVersion > 0 && curVersion < 5 {
		// v5 起全文索引升级为 rowid 对齐的 trigram 分词器（消除 UNINDEXED 全表扫描并原生加速中英文子串检索）。
		_, _ = m.db.Exec(`DROP TABLE IF EXISTS messages_fts;`)
	}

	ddl := []string{
		`CREATE TABLE IF NOT EXISTS folders (
			account_id     TEXT NOT NULL,
			id             TEXT NOT NULL,
			name           TEXT NOT NULL DEFAULT '',
			role           TEXT NOT NULL DEFAULT '',
			unread         INTEGER NOT NULL DEFAULT 0,
			total          INTEGER NOT NULL DEFAULT 0,
			color_hex      TEXT NOT NULL DEFAULT '',
			sort_order     INTEGER NOT NULL DEFAULT 0,
			updated_at     INTEGER NOT NULL DEFAULT 0,
			uid_validity   INTEGER NOT NULL DEFAULT 0,
			last_synced_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, id)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_folders_account_sort
			ON folders (account_id, sort_order, id);`,

		`CREATE TABLE IF NOT EXISTS messages (
			id                 TEXT PRIMARY KEY,
			account_id         TEXT NOT NULL,
			remote_id          TEXT NOT NULL,
			thread_id          TEXT NOT NULL DEFAULT '',
			message_id         TEXT NOT NULL DEFAULT '',
			in_reply_to        TEXT NOT NULL DEFAULT '',
			references_json    TEXT NOT NULL DEFAULT '[]',
			snoozed_until      INTEGER NOT NULL DEFAULT 0,
			list_unsubscribe      TEXT NOT NULL DEFAULT '',
			list_unsubscribe_post TEXT NOT NULL DEFAULT '',
			unsubscribed          INTEGER NOT NULL DEFAULT 0,
			account_label      TEXT NOT NULL DEFAULT '',
			account_color_hex  TEXT NOT NULL DEFAULT '',
			provider           TEXT NOT NULL DEFAULT '',
			from_name          TEXT NOT NULL DEFAULT '',
			from_email         TEXT NOT NULL DEFAULT '',
			to_json            TEXT NOT NULL DEFAULT '[]',
			cc_json            TEXT NOT NULL DEFAULT '[]',
			subject            TEXT NOT NULL DEFAULT '',
			snippet            TEXT NOT NULL DEFAULT '',
			body_text          TEXT NOT NULL DEFAULT '',
			has_text           INTEGER NOT NULL DEFAULT 0,
			body_text_bytes    INTEGER NOT NULL DEFAULT 0,
			has_html           INTEGER NOT NULL DEFAULT 0,
			body_html_bytes    INTEGER NOT NULL DEFAULT 0,
			body_truncated     INTEGER NOT NULL DEFAULT 0,
			body_full_loaded   INTEGER NOT NULL DEFAULT 0,
			date_unix_ns       INTEGER NOT NULL DEFAULT 0,
			unread             INTEGER NOT NULL DEFAULT 0,
			starred            INTEGER NOT NULL DEFAULT 0,
			archived           INTEGER NOT NULL DEFAULT 0,
			deleted            INTEGER NOT NULL DEFAULT 0,
			folder_role        TEXT NOT NULL DEFAULT '',
			folder_ids_json    TEXT NOT NULL DEFAULT '[]',
			attachments_json   TEXT NOT NULL DEFAULT '[]',
			has_attach         INTEGER NOT NULL DEFAULT 0,
			avatar_text        TEXT NOT NULL DEFAULT '',
			avatar_color_hex   TEXT NOT NULL DEFAULT '',
			aggregate_hint     TEXT NOT NULL DEFAULT '',
			hero_json          TEXT NOT NULL DEFAULT '',
			ai_summary_json    TEXT NOT NULL DEFAULT '[]',
			quick_replies_json TEXT NOT NULL DEFAULT '[]',
			updated_at         INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_account_date
			ON messages (account_id, date_unix_ns DESC, id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_account_remote
			ON messages (account_id, remote_id);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_account_role_date
			ON messages (account_id, folder_role, date_unix_ns DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_thread
			ON messages (account_id, thread_id);`,

		`CREATE TABLE IF NOT EXISTS message_bodies (
			message_id         TEXT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
			body_html          BLOB NOT NULL DEFAULT X'',
			compress_type      INTEGER NOT NULL DEFAULT 0,
			raw_bytes          INTEGER NOT NULL DEFAULT 0,
			body_text          BLOB NOT NULL DEFAULT X'',
			text_compress_type INTEGER NOT NULL DEFAULT 0,
			text_raw_bytes     INTEGER NOT NULL DEFAULT 0,
			updated_at         INTEGER NOT NULL DEFAULT 0
		);`,

		`CREATE TABLE IF NOT EXISTS message_images (
			message_id   TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			content_hash TEXT NOT NULL,
			content_type TEXT NOT NULL,
			byte_size    INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (message_id, content_hash)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_message_images_hash
			ON message_images (content_hash);`,

		`CREATE TABLE IF NOT EXISTS trash_origins (
			account_id  TEXT NOT NULL,
			match_key   TEXT NOT NULL,
			folder_id   TEXT NOT NULL,
			folder_name TEXT NOT NULL DEFAULT '',
			deleted_at  INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, match_key)
		);`,

		`CREATE TABLE IF NOT EXISTS pending_read_ops (
			account_id TEXT NOT NULL,
			remote_id  TEXT NOT NULL,
			read       INTEGER NOT NULL DEFAULT 1,
			updated_at INTEGER NOT NULL DEFAULT 0,
			retries    INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, remote_id)
		);`,

		`CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
			subject,
			from_name,
			from_email,
			snippet,
			body_text,
			tokenize = 'trigram'
		);`,
	}

	for _, stmt := range ddl {
		if _, err := m.db.Exec(stmt); err != nil {
			return fmt.Errorf("初始化 SQLite 表结构失败: %w", err)
		}
	}
	// 无损迁移旧版表结构：补充缺失列，不丢失任何已缓存邮件。
	if err := m.ensureTableColumn("folders", "uid_validity", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("folders", "last_synced_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "has_text", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "body_text_bytes", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "in_reply_to", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "references_json", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "snoozed_until", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "list_unsubscribe", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "list_unsubscribe_post", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("messages", "unsubscribed", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("message_bodies", "body_text", "BLOB NOT NULL DEFAULT X''"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("message_bodies", "text_compress_type", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.ensureTableColumn("message_bodies", "text_raw_bytes", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := m.migrateToV5(curVersion); err != nil {
		return err
	}
	if _, err := m.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d;`, mailDBSchemaVersion)); err != nil {
		return fmt.Errorf("更新 SQLite schema 版本失败: %w", err)
	}
	if err := m.initContactsSchema(); err != nil {
		return err
	}
	return nil
}

// migrateToV5 将旧版驻留于 messages 主表的明文 body_text 分批压缩迁入 message_bodies，
// 并在升级到 v5 时按整数 rowid 重建 trigram 全文检索索引，全程流式分批避免大库占满内存。
func (m *MailDB) migrateToV5(prevVersion int) error {
	var hasInlineText int
	_ = m.db.QueryRow(`SELECT 1 FROM messages WHERE body_text != '' LIMIT 1`).Scan(&hasInlineText)
	needRebuildFTS := (prevVersion > 0 && prevVersion < 5) || hasInlineText == 1
	if hasInlineText == 0 && !needRebuildFTS {
		return nil
	}

	const batchSize = 250
	now := time.Now().UnixNano()

	if hasInlineText == 1 {
		type legacyTextRow struct {
			id   string
			text string
		}
		for {
			rows, err := m.db.Query(`SELECT id, body_text FROM messages WHERE body_text != '' LIMIT ?`, batchSize)
			if err != nil {
				return fmt.Errorf("读取待迁移旧纯文本正文失败: %w", err)
			}
			batch := make([]legacyTextRow, 0, batchSize)
			for rows.Next() {
				var r legacyTextRow
				if err := rows.Scan(&r.id, &r.text); err != nil {
					_ = rows.Close()
					return err
				}
				batch = append(batch, r)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
			if len(batch) == 0 {
				break
			}

			tx, err := m.db.Begin()
			if err != nil {
				return err
			}
			upBody, err := tx.Prepare(`
				INSERT INTO message_bodies (message_id, body_text, text_compress_type, text_raw_bytes, updated_at)
				VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(message_id) DO UPDATE SET
					body_text          = excluded.body_text,
					text_compress_type = excluded.text_compress_type,
					text_raw_bytes     = excluded.text_raw_bytes,
					updated_at         = excluded.updated_at
			`)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			upMsg, err := tx.Prepare(`UPDATE messages SET body_text = '', has_text = 1, body_text_bytes = ? WHERE id = ?`)
			if err != nil {
				_ = upBody.Close()
				_ = tx.Rollback()
				return err
			}
			for _, item := range batch {
				payload, cType := compressHTMLPayload(item.text)
				rawLen := len(item.text)
				if _, err := upBody.Exec(item.id, payload, cType, rawLen, now); err != nil {
					_ = upMsg.Close()
					_ = upBody.Close()
					_ = tx.Rollback()
					return err
				}
				if _, err := upMsg.Exec(rawLen, item.id); err != nil {
					_ = upMsg.Close()
					_ = upBody.Close()
					_ = tx.Rollback()
					return err
				}
			}
			_ = upMsg.Close()
			_ = upBody.Close()
			if err := tx.Commit(); err != nil {
				return err
			}
		}
	}

	if needRebuildFTS {
		type ftsSeedRow struct {
			rowID     int64
			subject   string
			fromName  string
			fromEmail string
			snippet   string
			bodyText  string
		}
		var lastRowID int64
		for {
			rows, err := m.db.Query(`
				SELECT m.rowid, m.subject, m.from_name, m.from_email, m.snippet, m.body_text,
				       COALESCE(b.body_text, X''), COALESCE(b.text_compress_type, 0)
				FROM messages m
				LEFT JOIN message_bodies b ON b.message_id = m.id
				WHERE m.rowid > ?
				ORDER BY m.rowid ASC
				LIMIT ?
			`, lastRowID, batchSize)
			if err != nil {
				return fmt.Errorf("读取全文索引重建数据失败: %w", err)
			}
			batch := make([]ftsSeedRow, 0, batchSize)
			for rows.Next() {
				var (
					r          ftsSeedRow
					inlineText string
					extPayload []byte
					extComp    int
				)
				if err := rows.Scan(&r.rowID, &r.subject, &r.fromName, &r.fromEmail, &r.snippet, &inlineText, &extPayload, &extComp); err != nil {
					_ = rows.Close()
					return err
				}
				if len(extPayload) > 0 {
					if dec, dErr := decompressHTMLPayload(extPayload, extComp); dErr == nil {
						r.bodyText = dec
					}
				}
				if r.bodyText == "" {
					r.bodyText = inlineText
				}
				lastRowID = r.rowID
				batch = append(batch, r)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
			if len(batch) == 0 {
				break
			}

			tx, err := m.db.Begin()
			if err != nil {
				return err
			}
			delStmt, err := tx.Prepare(`DELETE FROM messages_fts WHERE rowid = ?`)
			if err != nil {
				_ = tx.Rollback()
				return err
			}
			insStmt, err := tx.Prepare(`
				INSERT INTO messages_fts (rowid, subject, from_name, from_email, snippet, body_text)
				VALUES (?, ?, ?, ?, ?, ?)
			`)
			if err != nil {
				_ = delStmt.Close()
				_ = tx.Rollback()
				return err
			}
			for _, r := range batch {
				if _, err := delStmt.Exec(r.rowID); err != nil {
					_ = insStmt.Close()
					_ = delStmt.Close()
					_ = tx.Rollback()
					return err
				}
				if _, err := insStmt.Exec(r.rowID, r.subject, r.fromName, r.fromEmail, r.snippet, r.bodyText); err != nil {
					_ = insStmt.Close()
					_ = delStmt.Close()
					_ = tx.Rollback()
					return err
				}
			}
			_ = insStmt.Close()
			_ = delStmt.Close()
			if err := tx.Commit(); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureTableColumn 幂等检查并追加缺失的表列，保证老版本本地数据库平滑无损升级。
func (m *MailDB) ensureTableColumn(table, column, colDef string) error {
	rows, err := m.db.Query(fmt.Sprintf(`PRAGMA table_info(%s);`, table))
	if err != nil {
		return fmt.Errorf("检查表结构 %s 失败: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid       int
			name      string
			colType   string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return err
		}
		if strings.EqualFold(name, column) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := m.db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s;`, table, column, colDef)); err != nil {
		return fmt.Errorf("迁移表 %s 新增列 %s 失败: %w", table, column, err)
	}
	return nil
}

// formatSQLiteBodyRef 构造外置 SQLite HTML 引用标识，附带字节长度便于 UI 精准感知正文补拉更新。
func formatSQLiteBodyRef(msgID string, htmlBytes int) string {
	if msgID == "" || htmlBytes <= 0 {
		return ""
	}
	return fmt.Sprintf("%s%s#%d", sqliteBodyRefPrefix, msgID, htmlBytes)
}

// parseSQLiteBodyRef 从 BodyHTMLRef 解析出对应的 message_id。
func parseSQLiteBodyRef(ref string) string {
	trimmed := strings.TrimSpace(ref)
	if !strings.HasPrefix(trimmed, sqliteBodyRefPrefix) {
		return ""
	}
	rest := strings.TrimPrefix(trimmed, sqliteBodyRefPrefix)
	if idx := strings.LastIndexByte(rest, '#'); idx > 0 {
		rest = rest[:idx]
	}
	return rest
}

// formatSQLiteTextRef 构造外置 SQLite 纯文本引用标识，附带字节长度便于体积统计与变更感知。
func formatSQLiteTextRef(msgID string, textBytes int) string {
	if msgID == "" || textBytes <= 0 {
		return ""
	}
	return fmt.Sprintf("%s%s#%d", sqliteTextRefPrefix, msgID, textBytes)
}

// parseSQLiteTextRef 从 BodyTextRef 解析出对应的 message_id。
func parseSQLiteTextRef(ref string) string {
	trimmed := strings.TrimSpace(ref)
	if !strings.HasPrefix(trimmed, sqliteTextRefPrefix) {
		return ""
	}
	rest := strings.TrimPrefix(trimmed, sqliteTextRefPrefix)
	if idx := strings.LastIndexByte(rest, '#'); idx > 0 {
		rest = rest[:idx]
	}
	return rest
}

// partFilePath 返回指定内容哈希对应的 256 桶原始二进制文件路径（parts/<2hex>/<hash>）。
func (m *MailDB) partFilePath(hash string) string {
	clean := strings.ToLower(strings.TrimSpace(hash))
	if len(clean) < 4 {
		return ""
	}
	return filepath.Join(m.partsDir, clean[:2], clean)
}

// writePartFile 将内嵌图片原始二进制原子写入 256 桶目录，已存在同大小文件时直接复用（跨邮件自动去重）。
func (m *MailDB) writePartFile(hash string, data []byte) error {
	dst := m.partFilePath(hash)
	if dst == "" {
		return errors.New("无效的图片内容哈希")
	}
	if fi, err := os.Stat(dst); err == nil && !fi.IsDir() && fi.Size() == int64(len(data)) {
		return nil
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// extractInlineImages 将 HTML 中的 base64 内嵌图片解码为原始二进制并用紧凑占位符替换，消除 33% base64 膨胀。
func extractInlineImages(rawHTML string) (string, []inlineImageBlob) {
	if !strings.Contains(strings.ToLower(rawHTML), "data:image/") {
		return rawHTML, nil
	}
	seen := map[string]struct{}{}
	var blobs []inlineImageBlob

	stripped := dataURIImagePattern.ReplaceAllStringFunc(rawHTML, func(match string) string {
		sub := dataURIImagePattern.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		ct := strings.ToLower(strings.TrimSpace(sub[1]))
		if !IsSafeInlineImageContentType(ct) {
			return match
		}
		b64Clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == '\t' || r == ' ' {
				return -1
			}
			return r
		}, sub[2])
		if b64Clean == "" {
			return match
		}
		raw, err := base64.StdEncoding.DecodeString(b64Clean)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(b64Clean, "="))
			if err != nil {
				return match
			}
		}
		if len(raw) < inlineImageMinExtractBytes {
			return match
		}
		sum := sha256.Sum256(raw)
		hash := hex.EncodeToString(sum[:])
		if _, ok := seen[hash]; !ok {
			seen[hash] = struct{}{}
			blobs = append(blobs, inlineImageBlob{
				hash:        hash,
				contentType: ct,
				data:        raw,
			})
		}
		return inlineImageRefPrefix + hash
	})
	return stripped, blobs
}

// compressHTMLPayload 对较长 HTML 正文执行 zlib（BestSpeed）压缩，仅在确实变小时启用压缩标记。
func compressHTMLPayload(html string) ([]byte, int) {
	raw := []byte(html)
	if len(raw) < htmlCompressMinBytes {
		return raw, bodyCompressNone
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	if err != nil {
		return raw, bodyCompressNone
	}
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return raw, bodyCompressNone
	}
	if err := zw.Close(); err != nil {
		return raw, bodyCompressNone
	}
	if buf.Len() >= len(raw) {
		return raw, bodyCompressNone
	}
	return buf.Bytes(), bodyCompressZlib
}

// decompressHTMLPayload 按压缩标记将数据库中的正文还原为 UTF-8 HTML 字符串。
func decompressHTMLPayload(payload []byte, compressType int) (string, error) {
	if len(payload) == 0 {
		return "", nil
	}
	if compressType != bodyCompressZlib {
		return string(payload), nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, maxDecompressBodyBytes+1))
	if err != nil {
		return "", err
	}
	if len(out) > maxDecompressBodyBytes {
		return "", fmt.Errorf("解压正文体积超过安全上限 (%d MiB)", maxDecompressBodyBytes>>20)
	}
	return string(out), nil
}

func (m *MailDB) pinInFlightPart(hash string) {
	if hash == "" {
		return
	}
	m.partsMu.Lock()
	if m.inFlightParts == nil {
		m.inFlightParts = map[string]int{}
	}
	m.inFlightParts[hash]++
	m.partsMu.Unlock()
}

func (m *MailDB) unpinInFlightParts(hashes []string) {
	if len(hashes) == 0 {
		return
	}
	m.partsMu.Lock()
	for _, h := range hashes {
		if n := m.inFlightParts[h]; n <= 1 {
			delete(m.inFlightParts, h)
		} else {
			m.inFlightParts[h] = n - 1
		}
	}
	m.partsMu.Unlock()
}

func (m *MailDB) isPartInFlight(hash string) bool {
	if hash == "" {
		return false
	}
	m.partsMu.Lock()
	n := m.inFlightParts[hash]
	m.partsMu.Unlock()
	return n > 0
}

// prepareHTMLBodies 在开启 SQLite 事务前完成图片拆解、磁盘分桶落盘与 HTML zlib 压缩，最小化写事务持锁时长；
// 同时通过 inFlightParts 引用计数保护刚写盘的图片不被并发孤儿清理误删，调用方必须在事务结束后执行返回的 release。
func (m *MailDB) prepareHTMLBodies(msgs []Message) ([]preparedHTMLBody, []string, func(), error) {
	prepared := make([]preparedHTMLBody, len(msgs))
	var pinned []string
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		m.unpinInFlightParts(pinned)
	}
	for i := range msgs {
		msg := msgs[i]
		if msg.ID == "" {
			continue
		}
		rawHTML := msg.BodyHTML
		if rawHTML != "" {
			stripped, blobs := extractInlineImages(rawHTML)
			for _, b := range blobs {
				m.pinInFlightPart(b.hash)
				pinned = append(pinned, b.hash)
				if err := m.writePartFile(b.hash, b.data); err != nil {
					release()
					return nil, nil, func() {}, fmt.Errorf("写入内嵌图片二进制缓存失败: %w", err)
				}
			}
			payload, cType := compressHTMLPayload(stripped)
			// 同时收集正文里已存在的 plume-img://<hash> 占位符，避免回写消息时清空其 message_images 引用被误删
			refHashes := extractInlineImageHashes(stripped)
			prepared[i] = preparedHTMLBody{
				hasNewHTML:   true,
				hasHTML:      true,
				rawBytes:     len(rawHTML),
				payload:      payload,
				compressType: cType,
				images:       blobs,
				refHashes:    refHashes,
			}
		} else if msg.BodyHTMLRef != "" {
			prepared[i].hasHTML = true
			prepared[i].rawBytes = msg.BodyHTMLBytes
		}

		rawText := msg.BodyText
		if rawText != "" {
			tPayload, tType := compressHTMLPayload(rawText)
			prepared[i].hasNewText = true
			prepared[i].hasText = true
			prepared[i].textRawBytes = len(rawText)
			prepared[i].textPayload = tPayload
			prepared[i].textCompressType = tType
		} else if msg.BodyTextRef != "" {
			prepared[i].hasText = true
			prepared[i].textRawBytes = msg.BodyTextBytes
		}
	}
	return prepared, pinned, release, nil
}

// LoadAccountCache 读取指定账号的全部文件夹与邮件列表（HTML 正文保持懒加载不常驻内存）。
func (m *MailDB) LoadAccountCache(accountID string) ([]Folder, []Message, error) {
	if m == nil || accountID == "" {
		return nil, nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return nil, nil, sql.ErrConnDone
	}

	fRows, err := m.db.Query(`
		SELECT id, account_id, name, role, unread, total, color_hex, uid_validity, last_synced_at
		FROM folders
		WHERE account_id = ?
		ORDER BY sort_order ASC, id ASC
	`, accountID)
	if err != nil {
		return nil, nil, err
	}
	var folders []Folder
	for fRows.Next() {
		var f Folder
		var role string
		var uidValidity int64
		var lastSyncedNs int64
		if err := fRows.Scan(&f.ID, &f.AccountID, &f.Name, &role, &f.Unread, &f.Total, &f.ColorHex, &uidValidity, &lastSyncedNs); err != nil {
			_ = fRows.Close()
			return nil, nil, err
		}
		f.Role = FolderRole(role)
		if uidValidity > 0 {
			f.UIDValidity = uint32(uidValidity)
		}
		if lastSyncedNs > 0 {
			f.LastSyncedAt = time.Unix(0, lastSyncedNs)
		}
		folders = append(folders, f)
	}
	if err := fRows.Err(); err != nil {
		_ = fRows.Close()
		return nil, nil, err
	}
	_ = fRows.Close()

	mRows, err := m.db.Query(`
		SELECT
			id, account_id, remote_id, thread_id, message_id,
			in_reply_to, references_json, snoozed_until,
			list_unsubscribe, list_unsubscribe_post, unsubscribed,
			account_label, account_color_hex, provider,
			from_name, from_email, to_json, cc_json,
			subject, snippet, body_text, has_text, body_text_bytes,
			has_html, body_html_bytes, body_truncated, body_full_loaded,
			date_unix_ns, unread, starred, archived, deleted,
			folder_role, folder_ids_json, attachments_json, has_attach,
			avatar_text, avatar_color_hex, aggregate_hint,
			hero_json, ai_summary_json, quick_replies_json
		FROM messages
		WHERE account_id = ?
		ORDER BY date_unix_ns DESC, id DESC
	`, accountID)
	if err != nil {
		return nil, nil, err
	}
	defer mRows.Close()

	var msgs []Message
	for mRows.Next() {
		var (
			msg              Message
			provider         string
			folderRole       string
			referencesJSON   string
			toJSON           string
			ccJSON           string
			folderIDsJSON    string
			attachmentsJSON  string
			heroJSON         string
			aiSummaryJSON    string
			quickRepliesJSON string
			inlineText       string
			snoozedUnixNs    int64
			unsubscribed     int
			dateUnixNs       int64
			hasText          int
			hasHTML          int
			bodyTruncated    int
			bodyFullLoaded   int
			unread           int
			starred          int
			archived         int
			deleted          int
			hasAttach        int
		)
		err := mRows.Scan(
			&msg.ID, &msg.AccountID, &msg.RemoteID, &msg.ThreadID, &msg.MessageID,
			&msg.InReplyTo, &referencesJSON, &snoozedUnixNs,
			&msg.ListUnsubscribe, &msg.ListUnsubscribePost, &unsubscribed,
			&msg.AccountLabel, &msg.AccountColorHex, &provider,
			&msg.FromName, &msg.FromEmail, &toJSON, &ccJSON,
			&msg.Subject, &msg.Snippet, &inlineText, &hasText, &msg.BodyTextBytes,
			&hasHTML, &msg.BodyHTMLBytes, &bodyTruncated, &bodyFullLoaded,
			&dateUnixNs, &unread, &starred, &archived, &deleted,
			&folderRole, &folderIDsJSON, &attachmentsJSON, &hasAttach,
			&msg.AvatarText, &msg.AvatarColorHex, &msg.AggregateHint,
			&heroJSON, &aiSummaryJSON, &quickRepliesJSON,
		)
		if err != nil {
			return nil, nil, err
		}
		msg.Provider = ProviderType(provider)
		msg.FolderRole = FolderRole(folderRole)
		if snoozedUnixNs > 0 {
			msg.SnoozedUntil = time.Unix(0, snoozedUnixNs)
		}
		msg.Unsubscribed = unsubscribed != 0
		if dateUnixNs != 0 {
			msg.Date = time.Unix(0, dateUnixNs)
		}
		msg.BodyTruncated = bodyTruncated != 0
		msg.BodyFullLoaded = bodyFullLoaded != 0
		msg.Unread = unread != 0
		msg.Starred = starred != 0
		msg.Archived = archived != 0
		msg.Deleted = deleted != 0
		msg.HasAttach = hasAttach != 0
		if hasText != 0 || inlineText != "" {
			sizeHint := msg.BodyTextBytes
			if sizeHint <= 0 {
				sizeHint = len(inlineText)
			}
			if sizeHint <= 0 {
				sizeHint = 1
			}
			msg.BodyTextBytes = sizeHint
			msg.BodyTextRef = formatSQLiteTextRef(msg.ID, sizeHint)
		}
		if hasHTML != 0 {
			sizeHint := msg.BodyHTMLBytes
			if sizeHint <= 0 {
				sizeHint = 1
			}
			msg.BodyHTMLRef = formatSQLiteBodyRef(msg.ID, sizeHint)
		}
		unmarshalJSONString(referencesJSON, &msg.References)
		unmarshalJSONString(toJSON, &msg.To)
		unmarshalJSONString(ccJSON, &msg.Cc)
		unmarshalJSONString(folderIDsJSON, &msg.FolderIDs)
		unmarshalJSONString(attachmentsJSON, &msg.Attachments)
		unmarshalJSONString(aiSummaryJSON, &msg.AISummaryPoints)
		unmarshalJSONString(quickRepliesJSON, &msg.QuickReplies)
		if strings.TrimSpace(heroJSON) != "" {
			var hero HeroCard
			if json.Unmarshal([]byte(heroJSON), &hero) == nil {
				msg.Hero = &hero
			}
		}
		msgs = append(msgs, msg)
	}
	if err := mRows.Err(); err != nil {
		return nil, nil, err
	}
	return folders, msgs, nil
}

// ReplaceAccountFolders 在事务内全量更新指定账号的文件夹列表（保留原始排序）。
func (m *MailDB) ReplaceAccountFolders(accountID string, folders []Folder) error {
	if m == nil || accountID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := replaceAccountFoldersTx(tx, accountID, folders, time.Now().UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceAccountFoldersTx(tx *sql.Tx, accountID string, folders []Folder, now int64) error {
	// 先读取已有文件夹的同步元数据，防止纯 LIST 刷新把其他目录的 uid_validity / last_synced_at / total 覆盖清零。
	type folderSyncMeta struct {
		total        int
		uidValidity  int64
		lastSyncedNs int64
	}
	prevMeta := make(map[string]folderSyncMeta)
	if rows, err := tx.Query(`SELECT id, total, uid_validity, last_synced_at FROM folders WHERE account_id = ?`, accountID); err == nil {
		for rows.Next() {
			var id string
			var meta folderSyncMeta
			if rows.Scan(&id, &meta.total, &meta.uidValidity, &meta.lastSyncedNs) == nil {
				prevMeta[id] = meta
			}
		}
		_ = rows.Close()
	}

	if _, err := tx.Exec(`DELETE FROM folders WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if len(folders) == 0 {
		return nil
	}
	stmt, err := tx.Prepare(`
		INSERT INTO folders (account_id, id, name, role, unread, total, color_hex, sort_order, updated_at, uid_validity, last_synced_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(account_id, id) DO UPDATE SET
			name           = excluded.name,
			role           = excluded.role,
			unread         = excluded.unread,
			total          = excluded.total,
			color_hex      = excluded.color_hex,
			sort_order     = excluded.sort_order,
			updated_at     = excluded.updated_at,
			uid_validity   = excluded.uid_validity,
			last_synced_at = excluded.last_synced_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i, f := range folders {
		acctID := f.AccountID
		if acctID == "" {
			acctID = accountID
		}
		total := f.Total
		uidValidity := int64(f.UIDValidity)
		var lastSyncedNs int64
		if !f.LastSyncedAt.IsZero() {
			lastSyncedNs = f.LastSyncedAt.UnixNano()
		}
		if prev, ok := prevMeta[f.ID]; ok {
			if uidValidity == 0 && prev.uidValidity > 0 {
				uidValidity = prev.uidValidity
			}
			if lastSyncedNs == 0 && prev.lastSyncedNs > 0 {
				lastSyncedNs = prev.lastSyncedNs
				if total == 0 && prev.total > 0 {
					total = prev.total
				}
			}
		}
		if _, err := stmt.Exec(acctID, f.ID, f.Name, string(f.Role), f.Unread, total, f.ColorHex, i, now, uidValidity, lastSyncedNs); err != nil {
			return err
		}
	}
	return nil
}

// UpdateFolderSyncState 单独更新指定文件夹的远端总数、可选未读数、UIDVALIDITY 与最近成功同步时间。
// 当 unread >= 0 时一并覆盖该文件夹的未读数，避免单目录同步清空后残留过期远端未读计数。
func (m *MailDB) UpdateFolderSyncState(accountID, folderID string, total int, unread int, uidValidity uint32, syncedAt time.Time) error {
	if m == nil || accountID == "" || folderID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	var syncedNs int64
	if !syncedAt.IsZero() {
		syncedNs = syncedAt.UnixNano()
	}
	now := time.Now().UnixNano()
	_, err := m.db.Exec(`
		UPDATE folders
		SET total = ?,
		    unread = CASE WHEN ? >= 0 THEN ? ELSE unread END,
		    uid_validity = CASE WHEN ? > 0 THEN ? ELSE uid_validity END,
		    last_synced_at = CASE WHEN ? > 0 THEN ? ELSE last_synced_at END,
		    updated_at = ?
		WHERE account_id = ? AND id = ?
	`, total, unread, unread, int64(uidValidity), int64(uidValidity), syncedNs, syncedNs, now, accountID, folderID)
	return err
}

// UpdateFoldersCounts 在单个事务中批量更新指定账号下受影响文件夹的未读数与邮件总数。
func (m *MailDB) UpdateFoldersCounts(accountID string, updatedFolders []Folder) error {
	if m == nil || accountID == "" || len(updatedFolders) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`UPDATE folders SET unread = ?, total = ?, updated_at = ? WHERE account_id = ? AND id = ?`)
	if err != nil {
		return err
	}
	now := time.Now().UnixNano()
	for _, f := range updatedFolders {
		if f.ID == "" {
			continue
		}
		if _, err := stmt.Exec(f.Unread, f.Total, now, accountID, f.ID); err != nil {
			_ = stmt.Close()
			return err
		}
	}
	_ = stmt.Close()
	return tx.Commit()
}

// UpsertMessages 在单个事务内批量写入或更新邮件元数据、压缩 HTML 正文、内嵌图索引与 FTS5 索引。
// 写入后会自动将入参副本中的 BodyHTML 清空并填充 BodyHTMLRef/BodyHTMLBytes，避免 HTML 常驻内存。
func (m *MailDB) UpsertMessages(msgs []Message) error {
	if m == nil || len(msgs) == 0 {
		return nil
	}
	prepared, pinned, release, err := m.prepareHTMLBodies(msgs)
	if err != nil {
		return err
	}
	defer release()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		release()
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		release()
		m.pruneOrphanPartsLocked(pinned)
		return err
	}
	defer func() { _ = tx.Rollback() }()

	orphanCandidates, err := upsertMessagesTx(tx, msgs, prepared, time.Now().UnixNano())
	if err != nil {
		_ = tx.Rollback()
		release()
		m.pruneOrphanPartsLocked(pinned)
		return err
	}
	if err := tx.Commit(); err != nil {
		release()
		m.pruneOrphanPartsLocked(pinned)
		return err
	}
	release()
	m.pruneOrphanPartsLocked(orphanCandidates)
	return nil
}

// ApplySyncBatch 在一个事务中原子提交文件夹更新、增量邮件写入与被移出窗口的邮件删除。
func (m *MailDB) ApplySyncBatch(accountID string, folders []Folder, updateFolders bool, upserts []Message, deleteIDs []string) error {
	if m == nil || accountID == "" {
		return nil
	}
	if !updateFolders && len(upserts) == 0 && len(deleteIDs) == 0 {
		return nil
	}
	var (
		prepared []preparedHTMLBody
		pinned   []string
		release  = func() {}
	)
	if len(upserts) > 0 {
		var err error
		prepared, pinned, release, err = m.prepareHTMLBodies(upserts)
		if err != nil {
			return err
		}
		defer release()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		release()
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		release()
		m.pruneOrphanPartsLocked(pinned)
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
			release()
			m.pruneOrphanPartsLocked(pinned)
		}
	}()

	now := time.Now().UnixNano()
	var orphanCandidates []string
	if updateFolders {
		if err := replaceAccountFoldersTx(tx, accountID, folders, now); err != nil {
			return err
		}
	}
	if len(deleteIDs) > 0 {
		delHashes, err := deleteMessagesByIDsTx(tx, deleteIDs)
		if err != nil {
			return err
		}
		orphanCandidates = append(orphanCandidates, delHashes...)
	}
	if len(upserts) > 0 {
		updHashes, err := upsertMessagesTx(tx, upserts, prepared, now)
		if err != nil {
			return err
		}
		orphanCandidates = append(orphanCandidates, updHashes...)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	release()
	m.pruneOrphanPartsLocked(orphanCandidates)
	return nil
}

func upsertMessagesTx(tx *sql.Tx, msgs []Message, prepared []preparedHTMLBody, now int64) ([]string, error) {
	msgStmt, err := tx.Prepare(`
		INSERT INTO messages (
			id, account_id, remote_id, thread_id, message_id,
			in_reply_to, references_json, snoozed_until,
			list_unsubscribe, list_unsubscribe_post, unsubscribed,
			account_label, account_color_hex, provider,
			from_name, from_email, to_json, cc_json,
			subject, snippet, body_text, has_text, body_text_bytes,
			has_html, body_html_bytes, body_truncated, body_full_loaded,
			date_unix_ns, unread, starred, archived, deleted,
			folder_role, folder_ids_json, attachments_json, has_attach,
			avatar_text, avatar_color_hex, aggregate_hint,
			hero_json, ai_summary_json, quick_replies_json, updated_at
		) VALUES (
			?, ?, ?, ?, ?,
			?, ?, ?,
			?, ?, ?,
			?, ?, ?,
			?, ?, ?, ?,
			?, ?, '', ?, ?,
			?, ?, ?, ?,
			?, ?, ?, ?, ?,
			?, ?, ?, ?,
			?, ?, ?,
			?, ?, ?, ?
		)
		ON CONFLICT(id) DO UPDATE SET
			account_id         = excluded.account_id,
			remote_id          = excluded.remote_id,
			thread_id          = excluded.thread_id,
			message_id         = excluded.message_id,
			in_reply_to        = CASE WHEN excluded.in_reply_to != '' THEN excluded.in_reply_to ELSE messages.in_reply_to END,
			references_json    = CASE WHEN excluded.references_json != '[]' THEN excluded.references_json ELSE messages.references_json END,
			snoozed_until      = CASE WHEN excluded.snoozed_until > 0 THEN excluded.snoozed_until ELSE messages.snoozed_until END,
			list_unsubscribe      = CASE WHEN excluded.list_unsubscribe != '' THEN excluded.list_unsubscribe ELSE messages.list_unsubscribe END,
			list_unsubscribe_post = CASE WHEN excluded.list_unsubscribe_post != '' THEN excluded.list_unsubscribe_post ELSE messages.list_unsubscribe_post END,
			unsubscribed          = CASE WHEN excluded.unsubscribed != 0 THEN 1 ELSE messages.unsubscribed END,
			account_label      = excluded.account_label,
			account_color_hex  = excluded.account_color_hex,
			provider           = excluded.provider,
			from_name          = excluded.from_name,
			from_email         = excluded.from_email,
			to_json            = excluded.to_json,
			cc_json            = excluded.cc_json,
			subject            = excluded.subject,
			snippet            = excluded.snippet,
			body_text          = '',
			has_text           = excluded.has_text,
			body_text_bytes    = excluded.body_text_bytes,
			has_html           = excluded.has_html,
			body_html_bytes    = excluded.body_html_bytes,
			body_truncated     = excluded.body_truncated,
			body_full_loaded   = excluded.body_full_loaded,
			date_unix_ns       = excluded.date_unix_ns,
			unread             = excluded.unread,
			starred            = excluded.starred,
			archived           = excluded.archived,
			deleted            = excluded.deleted,
			folder_role        = excluded.folder_role,
			folder_ids_json    = excluded.folder_ids_json,
			attachments_json   = excluded.attachments_json,
			has_attach         = excluded.has_attach,
			avatar_text        = excluded.avatar_text,
			avatar_color_hex   = excluded.avatar_color_hex,
			aggregate_hint     = excluded.aggregate_hint,
			hero_json          = excluded.hero_json,
			ai_summary_json    = excluded.ai_summary_json,
			quick_replies_json = excluded.quick_replies_json,
			updated_at         = excluded.updated_at
	`)
	if err != nil {
		return nil, err
	}
	defer msgStmt.Close()

	rowIDStmt, err := tx.Prepare(`SELECT rowid FROM messages WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	defer rowIDStmt.Close()

	bodyHTMLUpsertStmt, err := tx.Prepare(`
		INSERT INTO message_bodies (message_id, body_html, compress_type, raw_bytes, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(message_id) DO UPDATE SET
			body_html     = excluded.body_html,
			compress_type = excluded.compress_type,
			raw_bytes     = excluded.raw_bytes,
			updated_at    = excluded.updated_at
	`)
	if err != nil {
		return nil, err
	}
	defer bodyHTMLUpsertStmt.Close()

	bodyHTMLClearStmt, err := tx.Prepare(`
		UPDATE message_bodies
		SET body_html = X'', compress_type = 0, raw_bytes = 0, updated_at = ?
		WHERE message_id = ?
	`)
	if err != nil {
		return nil, err
	}
	defer bodyHTMLClearStmt.Close()

	bodyTextUpsertStmt, err := tx.Prepare(`
		INSERT INTO message_bodies (message_id, body_text, text_compress_type, text_raw_bytes, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(message_id) DO UPDATE SET
			body_text          = excluded.body_text,
			text_compress_type = excluded.text_compress_type,
			text_raw_bytes     = excluded.text_raw_bytes,
			updated_at         = excluded.updated_at
	`)
	if err != nil {
		return nil, err
	}
	defer bodyTextUpsertStmt.Close()

	bodyTextClearStmt, err := tx.Prepare(`
		UPDATE message_bodies
		SET body_text = X'', text_compress_type = 0, text_raw_bytes = 0, updated_at = ?
		WHERE message_id = ?
	`)
	if err != nil {
		return nil, err
	}
	defer bodyTextClearStmt.Close()

	bodyTextReadStmt, err := tx.Prepare(`SELECT body_text, text_compress_type FROM message_bodies WHERE message_id = ?`)
	if err != nil {
		return nil, err
	}
	defer bodyTextReadStmt.Close()

	bodyDeleteStmt, err := tx.Prepare(`DELETE FROM message_bodies WHERE message_id = ?`)
	if err != nil {
		return nil, err
	}
	defer bodyDeleteStmt.Close()

	imgQueryStmt, err := tx.Prepare(`SELECT content_hash FROM message_images WHERE message_id = ?`)
	if err != nil {
		return nil, err
	}
	defer imgQueryStmt.Close()

	imgDeleteStmt, err := tx.Prepare(`DELETE FROM message_images WHERE message_id = ?`)
	if err != nil {
		return nil, err
	}
	defer imgDeleteStmt.Close()

	imgInsertStmt, err := tx.Prepare(`
		INSERT OR REPLACE INTO message_images (message_id, content_hash, content_type, byte_size)
		VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		return nil, err
	}
	defer imgInsertStmt.Close()

	ftsDeleteStmt, err := tx.Prepare(`DELETE FROM messages_fts WHERE rowid = ?`)
	if err != nil {
		return nil, err
	}
	defer ftsDeleteStmt.Close()

	ftsInsertStmt, err := tx.Prepare(`
		INSERT INTO messages_fts (rowid, subject, from_name, from_email, snippet, body_text)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, err
	}
	defer ftsInsertStmt.Close()

	var orphanCandidates []string
	collectOldImageHashes := func(msgID string) {
		rows, qErr := imgQueryStmt.Query(msgID)
		if qErr != nil {
			return
		}
		for rows.Next() {
			var h string
			if rows.Scan(&h) == nil && h != "" {
				orphanCandidates = append(orphanCandidates, h)
			}
		}
		_ = rows.Close()
	}

	for i := range msgs {
		msg := &msgs[i]
		if msg.ID == "" {
			continue
		}
		prep := prepared[i]
		ftsBodyText := msg.BodyText

		var snoozedUnixNs int64
		if !msg.SnoozedUntil.IsZero() {
			snoozedUnixNs = msg.SnoozedUntil.UnixNano()
		}
		var dateUnixNs int64
		if !msg.Date.IsZero() {
			dateUnixNs = msg.Date.UnixNano()
		}
		heroJSON := ""
		if msg.Hero != nil {
			if b, err := json.Marshal(msg.Hero); err == nil {
				heroJSON = string(b)
			}
		}

		if _, err := msgStmt.Exec(
			msg.ID, msg.AccountID, msg.RemoteID, msg.ThreadID, msg.MessageID,
			msg.InReplyTo, marshalJSONString(msg.References, "[]"), snoozedUnixNs,
			msg.ListUnsubscribe, msg.ListUnsubscribePost, boolToInt(msg.Unsubscribed),
			msg.AccountLabel, msg.AccountColorHex, string(msg.Provider),
			msg.FromName, msg.FromEmail, marshalJSONString(msg.To, "[]"), marshalJSONString(msg.Cc, "[]"),
			msg.Subject, msg.Snippet, boolToInt(prep.hasText), prep.textRawBytes,
			boolToInt(prep.hasHTML), prep.rawBytes, boolToInt(msg.BodyTruncated), boolToInt(msg.BodyFullLoaded),
			dateUnixNs, boolToInt(msg.Unread), boolToInt(msg.Starred), boolToInt(msg.Archived), boolToInt(msg.Deleted),
			string(msg.FolderRole), marshalJSONString(msg.FolderIDs, "[]"), marshalJSONString(msg.Attachments, "[]"), boolToInt(msg.HasAttach),
			msg.AvatarText, msg.AvatarColorHex, msg.AggregateHint,
			heroJSON, marshalJSONString(msg.AISummaryPoints, "[]"), marshalJSONString(msg.QuickReplies, "[]"), now,
		); err != nil {
			return nil, err
		}

		if !prep.hasHTML && !prep.hasText {
			collectOldImageHashes(msg.ID)
			if _, err := bodyDeleteStmt.Exec(msg.ID); err != nil {
				return nil, err
			}
			if _, err := imgDeleteStmt.Exec(msg.ID); err != nil {
				return nil, err
			}
			msg.BodyHTML = ""
			msg.BodyHTMLRef = ""
			msg.BodyHTMLBytes = 0
			msg.BodyText = ""
			msg.BodyTextRef = ""
			msg.BodyTextBytes = 0
		} else {
			// HTML 正文分离存储：有新 HTML 时写入压缩正文与去重图片索引；仅有 BodyHTMLRef 时保留已有完整正文；无 HTML 则清理该列。
			if prep.hasNewHTML {
				type imgMeta struct {
					ct   string
					size int
				}
				existingMeta := map[string]imgMeta{}
				if rows, qErr := tx.Query(`SELECT content_hash, content_type, byte_size FROM message_images WHERE message_id = ?`, msg.ID); qErr == nil {
					for rows.Next() {
						var h, ct string
						var sz int
						if rows.Scan(&h, &ct, &sz) == nil {
							existingMeta[h] = imgMeta{ct: ct, size: sz}
						}
					}
					_ = rows.Close()
				}
				collectOldImageHashes(msg.ID)
				if _, err := bodyHTMLUpsertStmt.Exec(msg.ID, prep.payload, prep.compressType, prep.rawBytes, now); err != nil {
					return nil, err
				}
				if _, err := imgDeleteStmt.Exec(msg.ID); err != nil {
					return nil, err
				}
				insertedHashes := make(map[string]struct{}, len(prep.images)+len(prep.refHashes))
				for _, img := range prep.images {
					if _, err := imgInsertStmt.Exec(msg.ID, img.hash, img.contentType, len(img.data)); err != nil {
						return nil, err
					}
					insertedHashes[img.hash] = struct{}{}
				}
				// 保留 HTML 中已引用的 plume-img://<hash> 关联记录，防止引用计数归零误删磁盘图片
				for _, h := range prep.refHashes {
					if _, done := insertedHashes[h]; done {
						continue
					}
					meta, ok := existingMeta[h]
					if !ok {
						var ct string
						var sz int
						if tx.QueryRow(`SELECT content_type, byte_size FROM message_images WHERE content_hash = ? LIMIT 1`, h).Scan(&ct, &sz) == nil {
							meta = imgMeta{ct: ct, size: sz}
						}
					}
					if meta.ct == "" {
						meta.ct = "image/png"
					}
					if _, err := imgInsertStmt.Exec(msg.ID, h, meta.ct, meta.size); err != nil {
						return nil, err
					}
					insertedHashes[h] = struct{}{}
				}
				msg.BodyHTMLBytes = prep.rawBytes
				msg.BodyHTMLRef = formatSQLiteBodyRef(msg.ID, prep.rawBytes)
				msg.BodyHTML = ""
			} else if !prep.hasHTML {
				collectOldImageHashes(msg.ID)
				if _, err := bodyHTMLClearStmt.Exec(now, msg.ID); err != nil {
					return nil, err
				}
				if _, err := imgDeleteStmt.Exec(msg.ID); err != nil {
					return nil, err
				}
				msg.BodyHTML = ""
				msg.BodyHTMLRef = ""
				msg.BodyHTMLBytes = 0
			}

			// 纯文本正文分离压缩存储：写入后立即清空内存中的 BodyText 并转为 BodyTextRef，消除常驻堆膨胀。
			if prep.hasNewText {
				if _, err := bodyTextUpsertStmt.Exec(msg.ID, prep.textPayload, prep.textCompressType, prep.textRawBytes, now); err != nil {
					return nil, err
				}
				msg.BodyTextBytes = prep.textRawBytes
				msg.BodyTextRef = formatSQLiteTextRef(msg.ID, prep.textRawBytes)
				msg.BodyText = ""
			} else if !prep.hasText {
				if _, err := bodyTextClearStmt.Exec(now, msg.ID); err != nil {
					return nil, err
				}
				msg.BodyText = ""
				msg.BodyTextRef = ""
				msg.BodyTextBytes = 0
			} else if ftsBodyText == "" {
				var (
					extPayload []byte
					extComp    int
				)
				if rErr := bodyTextReadStmt.QueryRow(msg.ID).Scan(&extPayload, &extComp); rErr == nil && len(extPayload) > 0 {
					if dec, dErr := decompressHTMLPayload(extPayload, extComp); dErr == nil {
						ftsBodyText = dec
					} else {
						// 解压异常时保留已有 FTS 文本，避免静默把全文检索索引清空
						var existingFTS string
						if tx.QueryRow(`SELECT body_text FROM messages_fts WHERE rowid = (SELECT rowid FROM messages WHERE id = ?)`, msg.ID).Scan(&existingFTS) == nil {
							ftsBodyText = existingFTS
						}
					}
				}
			}
		}

		var rowID int64
		if err := rowIDStmt.QueryRow(msg.ID).Scan(&rowID); err != nil {
			return nil, err
		}
		if _, err := ftsDeleteStmt.Exec(rowID); err != nil {
			return nil, err
		}
		if _, err := ftsInsertStmt.Exec(
			rowID, msg.Subject, msg.FromName, msg.FromEmail, msg.Snippet, ftsBodyText,
		); err != nil {
			return nil, err
		}
	}
	return orphanCandidates, nil
}

// IsValidInlineImageHash 严格校验内嵌图片 SHA-256 哈希（64 位小写十六进制），防止路径穿越。
func IsValidInlineImageHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// extractInlineImageHashes 线性扫描 HTML 中的 plume-img://<64hex> 占位符，返回去重后的哈希列表。
func extractInlineImageHashes(htmlStr string) []string {
	if !strings.Contains(htmlStr, inlineImageRefPrefix) {
		return nil
	}
	var hashes []string
	seen := make(map[string]struct{})
	rest := htmlStr
	for {
		idx := strings.Index(rest, inlineImageRefPrefix)
		if idx < 0 {
			break
		}
		rest = rest[idx+len(inlineImageRefPrefix):]
		if len(rest) < 64 {
			break
		}
		cand := strings.ToLower(rest[:64])
		if IsValidInlineImageHash(cand) {
			if _, ok := seen[cand]; !ok {
				seen[cand] = struct{}{}
				hashes = append(hashes, cand)
			}
			rest = rest[64:]
		}
	}
	return hashes
}

// LoadBodyHTMLRaw 仅从 message_bodies 读取并透明解压单封邮件的原始 HTML，
// 保留紧凑的 plume-img://<hash> 占位符而不展开 Base64，供原生 WebView 配合自定义协议毫秒级流式加载大图。
func (m *MailDB) LoadBodyHTMLRaw(messageIDOrRef string) (string, error) {
	if m == nil {
		return "", os.ErrNotExist
	}
	msgID := parseSQLiteBodyRef(messageIDOrRef)
	if msgID == "" {
		msgID = strings.TrimSpace(messageIDOrRef)
	}
	if msgID == "" {
		return "", os.ErrNotExist
	}

	m.mu.RLock()
	if m.closed || m.db == nil {
		m.mu.RUnlock()
		return "", sql.ErrConnDone
	}

	var (
		payload      []byte
		compressType int
	)
	err := m.db.QueryRow(`SELECT body_html, compress_type FROM message_bodies WHERE message_id = ?`, msgID).Scan(&payload, &compressType)
	m.mu.RUnlock()
	if errors.Is(err, sql.ErrNoRows) {
		return "", os.ErrNotExist
	}
	if err != nil {
		return "", err
	}
	return decompressHTMLPayload(payload, compressType)
}

// ResolveInlineImage 按内容哈希解析 256 桶内嵌图片本地文件路径与 MIME 类型，供自定义协议直接流式输出。
func (m *MailDB) ResolveInlineImage(hash string) (filePath, contentType string, ok bool) {
	if m == nil {
		return "", "", false
	}
	clean := strings.ToLower(strings.TrimSpace(hash))
	if !IsValidInlineImageHash(clean) {
		return "", "", false
	}
	partPath := m.partFilePath(clean)
	if partPath == "" {
		return "", "", false
	}
	fi, err := os.Stat(partPath)
	if err != nil || fi.IsDir() || fi.Size() <= 0 {
		return "", "", false
	}

	m.mu.RLock()
	if !m.closed && m.db != nil {
		_ = m.db.QueryRow(`SELECT content_type FROM message_images WHERE content_hash = ? LIMIT 1`, clean).Scan(&contentType)
	}
	m.mu.RUnlock()

	contentType = strings.TrimSpace(contentType)
	if !IsSafeInlineImageContentType(contentType) {
		contentType = ""
		if f, oErr := os.Open(partPath); oErr == nil {
			var sniff [512]byte
			n, _ := f.Read(sniff[:])
			_ = f.Close()
			if n > 0 {
				detected := http.DetectContentType(sniff[:n])
				if IsSafeInlineImageContentType(detected) {
					contentType = detected
				}
			}
		}
	}
	if !IsSafeInlineImageContentType(contentType) {
		// 拒绝通过 /inline-img/ 下发 SVG、HTML 或未知活跃类型，防止旧缓存数据引发同源脚本执行
		return "", "", false
	}
	return partPath, contentType, true
}

// ExpandInlineImages 按需将 HTML 中的 plume-img://<hash> 还原为自包含的 data URI（用于发信引用或兼容导出）。
func (m *MailDB) ExpandInlineImages(htmlStr string) string {
	if m == nil || !strings.Contains(htmlStr, inlineImageRefPrefix) {
		return htmlStr
	}
	hashes := extractInlineImageHashes(htmlStr)
	if len(hashes) == 0 {
		return htmlStr
	}
	replacements := make([]string, 0, len(hashes)*2)
	for _, hash := range hashes {
		partPath, ct, ok := m.ResolveInlineImage(hash)
		if !ok {
			continue
		}
		raw, rErr := os.ReadFile(partPath)
		if rErr != nil || len(raw) == 0 {
			continue
		}
		dataURI := "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(raw)
		replacements = append(replacements, inlineImageRefPrefix+hash, dataURI)
	}
	if len(replacements) == 0 {
		return htmlStr
	}
	return strings.NewReplacer(replacements...).Replace(htmlStr)
}

// LoadBodyText 按需从 message_bodies 表读取并透明解压单封邮件的完整纯文本正文。
func (m *MailDB) LoadBodyText(messageIDOrRef string) (string, error) {
	if m == nil {
		return "", os.ErrNotExist
	}
	msgID := parseSQLiteTextRef(messageIDOrRef)
	if msgID == "" {
		msgID = strings.TrimSpace(messageIDOrRef)
	}
	if msgID == "" {
		return "", os.ErrNotExist
	}

	m.mu.RLock()
	if m.closed || m.db == nil {
		m.mu.RUnlock()
		return "", sql.ErrConnDone
	}

	var (
		payload      []byte
		compressType int
		rawBytes     int
	)
	err := m.db.QueryRow(
		`SELECT body_text, text_compress_type, text_raw_bytes FROM message_bodies WHERE message_id = ?`,
		msgID,
	).Scan(&payload, &compressType, &rawBytes)
	if err == nil && (len(payload) > 0 || rawBytes > 0) {
		m.mu.RUnlock()
		return decompressHTMLPayload(payload, compressType)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.mu.RUnlock()
		return "", err
	}

	var legacyText string
	lErr := m.db.QueryRow(`SELECT body_text FROM messages WHERE id = ?`, msgID).Scan(&legacyText)
	m.mu.RUnlock()
	if errors.Is(lErr, sql.ErrNoRows) {
		return "", os.ErrNotExist
	}
	if lErr != nil {
		return "", lErr
	}
	return legacyText, nil
}

// LoadBodyHTML 按需从 message_bodies 表读取并透明解压单封邮件的完整 HTML，
// 若正文含拆存内嵌图占位符（plume-img://<hash>），自动从 256 桶二进制文件按需还原为 data URI。
func (m *MailDB) LoadBodyHTML(messageIDOrRef string) (string, error) {
	htmlStr, err := m.LoadBodyHTMLRaw(messageIDOrRef)
	if err != nil {
		return "", err
	}
	if !strings.Contains(htmlStr, inlineImageRefPrefix) {
		return htmlStr, nil
	}
	return m.ExpandInlineImages(htmlStr), nil
}

// UpdateReadState 在单个事务中精准更新指定邮件已读状态及受影响文件夹的未读计数。
func (m *MailDB) UpdateReadState(accountID, remoteID string, unread bool, updatedFolders []Folder) error {
	if m == nil || accountID == "" || remoteID == "" {
		return nil
	}
	return m.UpdateReadStates(accountID, []string{remoteID}, unread, updatedFolders)
}

// UpdateReadStates 在单个事务中批量更新多封邮件的已读状态及受影响文件夹的未读计数。
func (m *MailDB) UpdateReadStates(accountID string, remoteIDs []string, unread bool, updatedFolders []Folder) error {
	if m == nil || accountID == "" || len(remoteIDs) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UnixNano()
	msgStmt, err := tx.Prepare(`UPDATE messages SET unread = ?, updated_at = ? WHERE account_id = ? AND remote_id = ?`)
	if err != nil {
		return err
	}
	unreadVal := boolToInt(unread)
	for _, rid := range remoteIDs {
		if rid == "" {
			continue
		}
		if _, err := msgStmt.Exec(unreadVal, now, accountID, rid); err != nil {
			_ = msgStmt.Close()
			return err
		}
	}
	_ = msgStmt.Close()
	if len(updatedFolders) > 0 {
		stmt, err := tx.Prepare(`UPDATE folders SET unread = ?, updated_at = ? WHERE account_id = ? AND id = ?`)
		if err != nil {
			return err
		}
		for _, f := range updatedFolders {
			if _, err := stmt.Exec(f.Unread, now, accountID, f.ID); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		_ = stmt.Close()
	}
	return tx.Commit()
}

// UpdateMessagesSnooze 在单事务内精准更新一组邮件的「稍后提醒」到期时间戳（until 为零值表示取消/到期清除），
// markUnread 为 true 时顺带将已到期唤醒的邮件置为未读以便在收件箱醒目呈现。
func (m *MailDB) UpdateMessagesSnooze(ids []string, until time.Time, markUnread bool) error {
	if m == nil || len(ids) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	query := `UPDATE messages SET snoozed_until = ?, updated_at = ? WHERE id = ?`
	if markUnread {
		query = `UPDATE messages SET snoozed_until = ?, unread = 1, updated_at = ? WHERE id = ?`
	}
	stmt, err := tx.Prepare(query)
	if err != nil {
		return err
	}
	defer stmt.Close()

	var untilNs int64
	if !until.IsZero() {
		untilNs = until.UnixNano()
	}
	now := time.Now().UnixNano()
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, err := stmt.Exec(untilNs, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateMessageFlags 精准更新单封邮件的状态字段（已读、星标、归档、删除、所属目录），避免全量重写。
func (m *MailDB) UpdateMessageFlags(msg Message) error {
	if m == nil || msg.ID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	_, err := m.db.Exec(`
		UPDATE messages
		SET unread = ?, starred = ?, archived = ?, deleted = ?,
		    folder_role = ?, folder_ids_json = ?, updated_at = ?
		WHERE id = ?
	`,
		boolToInt(msg.Unread),
		boolToInt(msg.Starred),
		boolToInt(msg.Archived),
		boolToInt(msg.Deleted),
		string(msg.FolderRole),
		marshalJSONString(msg.FolderIDs, "[]"),
		time.Now().UnixNano(),
		msg.ID,
	)
	return err
}

// UpdateMessagesFlagsBatch 在单事务内使用预编译语句批量更新多封邮件的目录与标记，
// 将大批量移动/规则归类的磁盘落盘开销降低 1~2 个数量级。
func (m *MailDB) UpdateMessagesFlagsBatch(msgs []Message) error {
	if m == nil || len(msgs) == 0 {
		return nil
	}
	if len(msgs) == 1 {
		return m.UpdateMessageFlags(msgs[0])
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		UPDATE messages
		SET unread = ?, starred = ?, archived = ?, deleted = ?,
		    folder_role = ?, folder_ids_json = ?, updated_at = ?
		WHERE id = ?
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().UnixNano()
	for _, msg := range msgs {
		if msg.ID == "" {
			continue
		}
		if _, err := stmt.Exec(
			boolToInt(msg.Unread),
			boolToInt(msg.Starred),
			boolToInt(msg.Archived),
			boolToInt(msg.Deleted),
			string(msg.FolderRole),
			marshalJSONString(msg.FolderIDs, "[]"),
			now,
			msg.ID,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateAccountDisplay 批量刷新指定账号下全部缓存邮件的标签与色值。
func (m *MailDB) UpdateAccountDisplay(accountID, label, colorHex string) error {
	if m == nil || accountID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	_, err := m.db.Exec(
		`UPDATE messages SET account_label = ?, account_color_hex = ?, updated_at = ? WHERE account_id = ?`,
		label, colorHex, time.Now().UnixNano(), accountID,
	)
	return err
}

// DeleteMessageByID 删除单封邮件（外键自动级联清理 message_bodies 与 message_images，并回收孤儿图片文件）。
func (m *MailDB) DeleteMessageByID(id string) error {
	if m == nil || id == "" {
		return nil
	}
	return m.DeleteMessagesByIDs([]string{id})
}

// DeleteMessagesByIDs 在单个事务中批量删除指定 ID 的邮件及其正文、图片引用与全文索引，并清理零引用二进制图文件。
func (m *MailDB) DeleteMessagesByIDs(ids []string) error {
	if m == nil || len(ids) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	orphanCandidates, err := deleteMessagesByIDsTx(tx, ids)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	m.pruneOrphanPartsLocked(orphanCandidates)
	return nil
}

func deleteMessagesByIDsTx(tx *sql.Tx, ids []string) ([]string, error) {
	imgQuery, err := tx.Prepare(`SELECT content_hash FROM message_images WHERE message_id = ?`)
	if err != nil {
		return nil, err
	}
	defer imgQuery.Close()

	rowIDQuery, err := tx.Prepare(`SELECT rowid FROM messages WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	defer rowIDQuery.Close()

	delMsg, err := tx.Prepare(`DELETE FROM messages WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	defer delMsg.Close()

	delFTS, err := tx.Prepare(`DELETE FROM messages_fts WHERE rowid = ?`)
	if err != nil {
		return nil, err
	}
	defer delFTS.Close()

	var hashes []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if rows, qErr := imgQuery.Query(id); qErr == nil {
			for rows.Next() {
				var h string
				if rows.Scan(&h) == nil && h != "" {
					hashes = append(hashes, h)
				}
			}
			_ = rows.Close()
		}
		var rowID int64
		if rErr := rowIDQuery.QueryRow(id).Scan(&rowID); rErr == nil {
			if _, err := delFTS.Exec(rowID); err != nil {
				return nil, err
			}
		}
		if _, err := delMsg.Exec(id); err != nil {
			return nil, err
		}
	}
	return hashes, nil
}

// DeleteAccountData 删除指定账号的全部文件夹、邮件、压缩正文、图片引用与全文索引，并清理零引用图片文件。
func (m *MailDB) DeleteAccountData(accountID string) error {
	if m == nil || accountID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var hashes []string
	if rows, qErr := tx.Query(`
		SELECT DISTINCT mi.content_hash
		FROM message_images mi
		JOIN messages m ON m.id = mi.message_id
		WHERE m.account_id = ?
	`, accountID); qErr == nil {
		for rows.Next() {
			var h string
			if rows.Scan(&h) == nil && h != "" {
				hashes = append(hashes, h)
			}
		}
		_ = rows.Close()
	}

	if _, err := tx.Exec(`DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE account_id = ?)`, accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM messages WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM folders WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM trash_origins WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM pending_read_ops WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	m.pruneOrphanPartsLocked(hashes)
	return nil
}

// pruneOrphanPartsLocked 仅删除已无任何邮件引用的 256 桶内嵌图片原始二进制文件，保障去重安全且零泄漏。
func (m *MailDB) pruneOrphanPartsLocked(candidates []string) {
	if len(candidates) == 0 || m.closed || m.db == nil {
		return
	}
	seen := make(map[string]struct{}, len(candidates))
	for _, hash := range candidates {
		if hash == "" {
			continue
		}
		if _, dup := seen[hash]; dup {
			continue
		}
		seen[hash] = struct{}{}
		if m.isPartInFlight(hash) {
			continue
		}

		var exists int
		err := m.db.QueryRow(`SELECT 1 FROM message_images WHERE content_hash = ? LIMIT 1`, hash).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			if p := m.partFilePath(hash); p != "" {
				_ = os.Remove(p)
			}
		}
	}
}

// ClearAll 保留仅存于本地的草稿，正文和图片关联由外键级联清理。
func (m *MailDB) ClearAll() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	// 伪 UID 中含 NUL，须按字节匹配。先保留草稿，全文索引与主表共享 rowid。
	if _, err = tx.Exec(`DELETE FROM messages WHERE instr(CAST(remote_id AS BLOB), ?) != 1`, []byte(localDraftPrefix)); err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, q := range []string{
		`DELETE FROM messages_fts WHERE rowid NOT IN (SELECT rowid FROM messages);`,
		`DELETE FROM folders;`,
		`DELETE FROM trash_origins;`,
		`DELETE FROM pending_read_ops;`,
	} {
		if _, err := tx.Exec(q); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, _ = m.db.Exec(`VACUUM;`)
	// VACUUM 会对无 INTEGER PRIMARY KEY 的 messages 表重排 rowid，必须同步重建残余草稿的 messages_fts，
	// 防止保留草稿的 rowid 与 FTS5 永久错位（导致搜索不到草稿或删除草稿后私密正文永久残留）。
	if rErr := m.rebuildFTSLocked(); rErr != nil {
		return rErr
	}
	_, _ = m.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	_, _ = m.db.Exec(`PRAGMA shrink_memory;`)
	// 同一张内嵌图可能同时被草稿和普通邮件引用。
	rows, err := m.db.Query("SELECT DISTINCT content_hash FROM message_images")
	if err != nil {
		return err
	}
	defer rows.Close()
	keep := make(map[string]bool)
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return err
		}
		keep[hash] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if m.partsDir == "" {
		return nil
	}
	return filepath.WalkDir(m.partsDir, func(path string, d os.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() || !IsValidInlineImageHash(d.Name()) || keep[d.Name()] || m.isPartInFlight(d.Name()) {
			return nil
		}
		return os.Remove(path)
	})
}

// ShrinkMemory 收缩 SQLite 内存页缓存并按需截断 WAL，适合窗口隐藏后台休眠或大批量同步完成后调用。
func (m *MailDB) ShrinkMemory(truncateWAL bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return
	}
	if truncateWAL {
		_, _ = m.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	} else {
		_, _ = m.db.Exec(`PRAGMA wal_checkpoint(PASSIVE);`)
	}
	_, _ = m.db.Exec(`PRAGMA shrink_memory;`)
}

// TrashOriginRecord 记录移入废纸篓前邮件的原始文件夹，便于在废纸篓中一键还原回原目录。
type TrashOriginRecord struct {
	MatchKey   string
	FolderID   string
	FolderName string
}

// SaveTrashOrigin 持久化一封邮件移入废纸篓前的原目录信息。
func (m *MailDB) SaveTrashOrigin(accountID, matchKey, folderID, folderName string) error {
	if m == nil || accountID == "" || matchKey == "" || folderID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	_, err := m.db.Exec(`
		INSERT INTO trash_origins (account_id, match_key, folder_id, folder_name, deleted_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, match_key) DO UPDATE SET
			folder_id   = excluded.folder_id,
			folder_name = excluded.folder_name,
			deleted_at  = excluded.deleted_at
	`, accountID, matchKey, folderID, folderName, time.Now().UnixNano())
	return err
}

// DeleteTrashOrigin 移除已还原或已彻底删除邮件的原目录记录。
func (m *MailDB) DeleteTrashOrigin(accountID, matchKey string) error {
	if m == nil || accountID == "" || matchKey == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	_, err := m.db.Exec(`DELETE FROM trash_origins WHERE account_id = ? AND match_key = ?`, accountID, matchKey)
	return err
}

// LoadTrashOrigins 读取指定账号记录的废纸篓邮件原目录映射。
func (m *MailDB) LoadTrashOrigins(accountID string) ([]TrashOriginRecord, error) {
	if m == nil || accountID == "" {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return nil, sql.ErrConnDone
	}
	rows, err := m.db.Query(`
		SELECT match_key, folder_id, folder_name
		FROM trash_origins
		WHERE account_id = ?
	`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrashOriginRecord
	for rows.Next() {
		var r TrashOriginRecord
		if err := rows.Scan(&r.MatchKey, &r.FolderID, &r.FolderName); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PendingReadRecord 表示持久化在本地 SQLite 中、待同步至远端 IMAP 的已读/未读变更记录。
type PendingReadRecord struct {
	AccountID string
	RemoteID  string
	Read      bool
	UpdatedAt time.Time
	Retries   int
}

// SavePendingReadOps 在单个事务中批量持久化待同步的已读/未读状态变更，避免断网或合盖重启后丢单。
func (m *MailDB) SavePendingReadOps(ops []PendingReadRecord) error {
	if m == nil || len(ops) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`
		INSERT INTO pending_read_ops (account_id, remote_id, read, updated_at, retries)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account_id, remote_id) DO UPDATE SET
			read       = excluded.read,
			updated_at = excluded.updated_at,
			retries    = excluded.retries
	`)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if op.AccountID == "" || op.RemoteID == "" {
			continue
		}
		ts := op.UpdatedAt
		if ts.IsZero() {
			ts = time.Now()
		}
		if _, err := stmt.Exec(op.AccountID, op.RemoteID, boolToInt(op.Read), ts.UnixNano(), op.Retries); err != nil {
			_ = stmt.Close()
			return err
		}
	}
	_ = stmt.Close()
	return tx.Commit()
}

// DeletePendingReadOps 批量删除已确认同步至远端（或已过期放弃）的待同步已读记录。
func (m *MailDB) DeletePendingReadOps(accountID string, remoteIDs []string) error {
	if m == nil || accountID == "" || len(remoteIDs) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`DELETE FROM pending_read_ops WHERE account_id = ? AND remote_id = ?`)
	if err != nil {
		return err
	}
	for _, rid := range remoteIDs {
		if rid == "" {
			continue
		}
		if _, err := stmt.Exec(accountID, rid); err != nil {
			_ = stmt.Close()
			return err
		}
	}
	_ = stmt.Close()
	return tx.Commit()
}

// LoadPendingReadOps 读取指定账号尚未确认同步到远端的已读/未读记录。
func (m *MailDB) LoadPendingReadOps(accountID string) ([]PendingReadRecord, error) {
	if m == nil || accountID == "" {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return nil, sql.ErrConnDone
	}
	rows, err := m.db.Query(`
		SELECT remote_id, read, updated_at, retries
		FROM pending_read_ops
		WHERE account_id = ?
	`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingReadRecord
	for rows.Next() {
		var (
			rid       string
			readInt   int
			updatedNs int64
			retries   int
		)
		if err := rows.Scan(&rid, &readInt, &updatedNs, &retries); err != nil {
			return nil, err
		}
		var ts time.Time
		if updatedNs > 0 {
			ts = time.Unix(0, updatedNs)
		}
		out = append(out, PendingReadRecord{
			AccountID: accountID,
			RemoteID:  rid,
			Read:      readInt != 0,
			UpdatedAt: ts,
			Retries:   retries,
		})
	}
	return out, rows.Err()
}

// SearchLocalIDs 基于 SQLite rowid 对齐的 FTS5 trigram 索引执行本地毫秒级全文搜索，返回按时间倒序排列的邮件 ID 列表。
// 3 字符及以上的中英文任意子串直走 trigram 倒排索引；1~2 字符短词在 messages_fts 上叠加 LIKE 过滤，完整覆盖外置压缩正文。
func (m *MailDB) SearchLocalIDs(accountID, query string, limit int) ([]string, error) {
	return m.SearchLocalIDsByField(accountID, query, SearchFieldAll, limit)
}

// SearchLocalIDsByField 按指定搜索字段执行本地 SQLite FTS5 / 元数据检索。
func (m *MailDB) SearchLocalIDsByField(accountID, query string, field SearchField, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	var ids []string
	err := m.visitLocalIDsByField(context.Background(), accountID, query, field, limit, func(id string) { ids = append(ids, id) })
	return ids, err
}

// 视图复用完整命中集合，先截断再按账号、目录或联系人过滤会漏掉旧邮件。
// 直接逐行收集 ID，无需在 SQLite 排序或加载正文。
func (m *MailDB) visitLocalIDs(ctx context.Context, accountID, query string, limit int, visit func(string)) error {
	return m.visitLocalIDsByField(ctx, accountID, query, SearchFieldAll, limit, visit)
}

func (m *MailDB) visitLocalIDsByField(ctx context.Context, accountID, query string, field SearchField, limit int, visit func(string)) error {
	return m.visitLocalHitsByField(ctx, accountID, query, field, limit, false, func(id, _ string) {
		visit(id)
	})
}

func (m *MailDB) visitLocalHitsByField(ctx context.Context, accountID, query string, field SearchField, limit int, withExcerpt bool, visit func(id, excerpt string)) error {
	q := strings.TrimSpace(query)
	if m == nil || q == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	f := NormalizeSearchField(field)

	// 收件人与附件文件名存储在主表 JSON 列中，直接按分词 LIKE 检索
	if f == SearchFieldTo || f == SearchFieldAttachment {
		tokens := strings.Fields(q)
		if len(tokens) == 0 {
			return nil
		}
		var (
			sqlBuf strings.Builder
			args   []any
		)
		sqlBuf.WriteString(`SELECT m.id FROM messages m WHERE 1 = 1`)
		if accountID != "" {
			sqlBuf.WriteString(` AND m.account_id = ?`)
			args = append(args, accountID)
		}
		if f == SearchFieldAttachment {
			sqlBuf.WriteString(` AND m.has_attach = 1`)
		}
		for _, tok := range tokens {
			pat := "%" + escapeLike(strings.ToLower(tok)) + "%"
			if f == SearchFieldTo {
				sqlBuf.WriteString(` AND (lower(m.to_json) LIKE ? ESCAPE '\' OR lower(m.cc_json) LIKE ? ESCAPE '\')`)
				args = append(args, pat, pat)
			} else {
				sqlBuf.WriteString(` AND lower(m.attachments_json) LIKE ? ESCAPE '\'`)
				args = append(args, pat)
			}
		}
		if limit > 0 {
			sqlBuf.WriteString(` ORDER BY m.date_unix_ns DESC, m.id DESC LIMIT ?`)
			args = append(args, limit)
		}
		rows, err := m.db.QueryContext(ctx, sqlBuf.String(), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			visit(id, "")
		}
		return rows.Err()
	}

	wantExcerpt := withExcerpt && (f == SearchFieldAll || f == SearchFieldBody)
	ftsQuery, shortTokens := splitTrigramAndShortTokensByField(q, f)
	var (
		sqlBuf strings.Builder
		args   []any
	)
	if wantExcerpt {
		sqlBuf.WriteString(`
		SELECT m.id, f.snippet, f.body_text
		FROM messages_fts f
		JOIN messages m ON m.rowid = f.rowid
		WHERE 1 = 1`)
	} else {
		sqlBuf.WriteString(`
		SELECT m.id
		FROM messages_fts f
		JOIN messages m ON m.rowid = f.rowid
		WHERE 1 = 1`)
	}
	if accountID != "" {
		sqlBuf.WriteString(` AND m.account_id = ?`)
		args = append(args, accountID)
	}
	if ftsQuery != "" {
		sqlBuf.WriteString(` AND messages_fts MATCH ?`)
		args = append(args, ftsQuery)
	}
	for _, tok := range shortTokens {
		pat := "%" + escapeLike(strings.ToLower(tok)) + "%"
		switch f {
		case SearchFieldFrom:
			sqlBuf.WriteString(` AND (lower(f.from_name) LIKE ? ESCAPE '\' OR lower(f.from_email) LIKE ? ESCAPE '\')`)
			args = append(args, pat, pat)
		case SearchFieldSubject:
			sqlBuf.WriteString(` AND lower(f.subject) LIKE ? ESCAPE '\'`)
			args = append(args, pat)
		case SearchFieldBody:
			sqlBuf.WriteString(` AND (lower(f.snippet) LIKE ? ESCAPE '\' OR lower(f.body_text) LIKE ? ESCAPE '\')`)
			args = append(args, pat, pat)
		default:
			sqlBuf.WriteString(` AND (
				lower(f.subject) LIKE ? ESCAPE '\' OR
				lower(f.from_name) LIKE ? ESCAPE '\' OR
				lower(f.from_email) LIKE ? ESCAPE '\' OR
				lower(f.snippet) LIKE ? ESCAPE '\' OR
				lower(f.body_text) LIKE ? ESCAPE '\'
			)`)
			args = append(args, pat, pat, pat, pat, pat)
		}
	}
	if limit > 0 {
		sqlBuf.WriteString(` ORDER BY m.date_unix_ns DESC, m.id DESC LIMIT ?`)
		args = append(args, limit)
	}

	rows, err := m.db.QueryContext(ctx, sqlBuf.String(), args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	tokens := splitSearchTokens(q)
	for rows.Next() {
		if wantExcerpt {
			var id, snippet, bodyText string
			if err := rows.Scan(&id, &snippet, &bodyText); err != nil {
				return err
			}
			excerpt := ""
			// 仅当默认摘要本身未包含关键词、而外置正文深处命中时，裁剪一段紧凑上下文传给列表高亮
			if !textMatchesSearchTokens(snippet, tokens) {
				if ex, ok := ExtractSearchExcerpt(bodyText, q); ok {
					excerpt = ex
				}
			}
			visit(id, excerpt)
		} else {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			visit(id, "")
		}
	}
	return rows.Err()
}

// splitTrigramAndShortTokens 将搜索串拆分为 >=3 字符的 FTS5 trigram 短语查询与 1~2 字符的短词列表。
func splitTrigramAndShortTokens(raw string) (ftsQuery string, shortTokens []string) {
	return splitTrigramAndShortTokensByField(raw, SearchFieldAll)
}

func splitTrigramAndShortTokensByField(raw string, field SearchField) (ftsQuery string, shortTokens []string) {
	raw = strings.ReplaceAll(raw, "\x00", "")
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return "", nil
	}
	colPrefix := ""
	switch NormalizeSearchField(field) {
	case SearchFieldFrom:
		colPrefix = "{from_name from_email} : "
	case SearchFieldSubject:
		colPrefix = "subject : "
	case SearchFieldBody:
		colPrefix = "{snippet body_text} : "
	}
	var ftsParts []string
	for _, f := range fields {
		if utf8.RuneCountInString(f) >= 3 {
			cleaned := strings.ReplaceAll(f, `"`, `""`)
			if cleaned != "" {
				ftsParts = append(ftsParts, colPrefix+`"`+cleaned+`"`)
			}
		} else if f != "" {
			shortTokens = append(shortTokens, f)
		}
	}
	return strings.Join(ftsParts, " AND "), shortTokens
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// rebuildFTSLocked 清空并按当前 messages.rowid 重建全量 messages_fts 索引（须在持有 m.mu 写锁时调用）。
func (m *MailDB) rebuildFTSLocked() error {
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM messages_fts;`); err != nil {
		return err
	}
	rows, err := tx.Query(`
		SELECT m.rowid, m.subject, m.from_name, m.from_email, m.snippet, m.body_text,
		       b.body_text, b.text_compress_type
		FROM messages m
		LEFT JOIN message_bodies b ON b.message_id = m.id
	`)
	if err != nil {
		return err
	}
	type ftsRow struct {
		rowID    int64
		subject  string
		fromName string
		fromAddr string
		snippet  string
		bodyText string
	}
	var pending []ftsRow
	for rows.Next() {
		var (
			r          ftsRow
			inlineBody string
			extPayload []byte
			extComp    sql.NullInt64
		)
		if err := rows.Scan(&r.rowID, &r.subject, &r.fromName, &r.fromAddr, &r.snippet, &inlineBody, &extPayload, &extComp); err != nil {
			_ = rows.Close()
			return err
		}
		if len(extPayload) > 0 {
			if dec, dErr := decompressHTMLPayload(extPayload, int(extComp.Int64)); dErr == nil {
				r.bodyText = dec
			} else {
				r.bodyText = inlineBody
			}
		} else {
			r.bodyText = inlineBody
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(pending) > 0 {
		stmt, err := tx.Prepare(`INSERT INTO messages_fts (rowid, subject, from_name, from_email, snippet, body_text) VALUES (?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, r := range pending {
			if _, err := stmt.Exec(r.rowID, r.subject, r.fromName, r.fromAddr, r.snippet, r.bodyText); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

type messageIDRename struct {
	OldID     string
	NewID     string
	RemoteID  string
	FolderIDs []string
}

// RenameMessageIDs 在重命名文件夹时于单个事务内原子迁移消息主键、外置正文与内嵌图关联，避免外键级联丢失正文或产生重复记录。
func (m *MailDB) RenameMessageIDs(renames []messageIDRename) error {
	if m == nil || len(renames) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	// 临时关闭外键约束以便直接更新被外键引用的主表 id，同时严格在同事务内同步更新子表，事务结束后立即恢复。
	if _, err := m.db.Exec(`PRAGMA foreign_keys = OFF;`); err != nil {
		return err
	}
	defer func() { _, _ = m.db.Exec(`PRAGMA foreign_keys = ON;`) }()

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UnixNano()
	for _, r := range renames {
		if r.OldID == "" || r.NewID == "" || r.OldID == r.NewID {
			continue
		}
		// 若目标新 ID 已意外存在，先删掉可能残留的冲突行再迁移
		if _, err := tx.Exec(`DELETE FROM message_images WHERE message_id = ?`, r.NewID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM message_bodies WHERE message_id = ?`, r.NewID); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, r.NewID); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`UPDATE messages SET id = ?, remote_id = ?, folder_ids_json = ?, updated_at = ? WHERE id = ?`,
			r.NewID, r.RemoteID, marshalJSONString(r.FolderIDs, "[]"), now, r.OldID,
		); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE message_bodies SET message_id = ?, updated_at = ? WHERE message_id = ?`, r.NewID, now, r.OldID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE message_images SET message_id = ? WHERE message_id = ?`, r.NewID, r.OldID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkMessageUnsubscribed 持久化记录单封邮件已成功完成退订。
func (m *MailDB) MarkMessageUnsubscribed(id string) error {
	if m == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	_, err := m.db.Exec(`UPDATE messages SET unsubscribed = 1, updated_at = ? WHERE id = ?`, time.Now().UnixNano(), id)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func marshalJSONString(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 || string(b) == "null" {
		return fallback
	}
	return string(b)
}

func unmarshalJSONString(raw string, dst any) {
	if strings.TrimSpace(raw) == "" {
		return
	}
	_ = json.Unmarshal([]byte(raw), dst)
}
