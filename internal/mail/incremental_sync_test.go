package mail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// TestMailDBUpgradeV2ToV3PreservesCache 验证旧版 v2 SQLite 缓存库升级到 v3 时，
// 会无损追加 folders.uid_validity 与 folders.last_synced_at 列，且绝不丢失已有邮件和压缩 HTML 正文。
func TestMailDBUpgradeV2ToV3PreservesCache(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mail.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite failed: %v", err)
	}
	legacyDDL := []string{
		`CREATE TABLE folders (
			account_id TEXT NOT NULL,
			id         TEXT NOT NULL,
			name       TEXT NOT NULL DEFAULT '',
			role       TEXT NOT NULL DEFAULT '',
			unread     INTEGER NOT NULL DEFAULT 0,
			total      INTEGER NOT NULL DEFAULT 0,
			color_hex  TEXT NOT NULL DEFAULT '',
			sort_order INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, id)
		);`,
		`CREATE TABLE messages (
			id                 TEXT PRIMARY KEY,
			account_id         TEXT NOT NULL,
			remote_id          TEXT NOT NULL,
			thread_id          TEXT NOT NULL DEFAULT '',
			message_id         TEXT NOT NULL DEFAULT '',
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
		`CREATE TABLE message_bodies (
			message_id    TEXT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
			body_html     BLOB NOT NULL DEFAULT X'',
			compress_type INTEGER NOT NULL DEFAULT 0,
			raw_bytes     INTEGER NOT NULL DEFAULT 0,
			updated_at    INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE message_images (
			message_id   TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
			content_hash TEXT NOT NULL,
			content_type TEXT NOT NULL,
			byte_size    INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (message_id, content_hash)
		);`,
		`INSERT INTO folders (account_id, id, name, role, unread, total, color_hex, sort_order, updated_at)
		 VALUES ('acct-1', '员工服务', '员工服务', 'custom', 0, 12, '#3B82F6', 1, 100);`,
		`INSERT INTO messages (id, account_id, remote_id, subject, has_html, body_html_bytes, folder_role, folder_ids_json)
		 VALUES ('acct-1:员工服务:42', 'acct-1', '员工服务' || char(0) || '42', '旧版缓存邮件', 1, 20, 'custom', '["员工服务"]');`,
		`INSERT INTO message_bodies (message_id, body_html, compress_type, raw_bytes, updated_at)
		 VALUES ('acct-1:员工服务:42', CAST('<p>保留正文</p>' AS BLOB), 0, 20, 100);`,
		`PRAGMA user_version = 2;`,
	}
	for _, stmt := range legacyDDL {
		if _, err := rawDB.Exec(stmt); err != nil {
			_ = rawDB.Close()
			t.Fatalf("exec legacy ddl failed: %v", err)
		}
	}
	_ = rawDB.Close()

	db, err := OpenMailDB(dbPath)
	if err != nil {
		t.Fatalf("OpenMailDB upgrade failed: %v", err)
	}
	defer db.Close()

	folders, msgs, err := db.LoadAccountCache("acct-1")
	if err != nil {
		t.Fatalf("LoadAccountCache after upgrade failed: %v", err)
	}
	if len(folders) != 1 || folders[0].ID != "员工服务" {
		t.Fatalf("期望保留旧文件夹，实际=%+v", folders)
	}
	if len(msgs) != 1 || msgs[0].Subject != "旧版缓存邮件" {
		t.Fatalf("期望无损保留旧邮件，实际=%+v", msgs)
	}
	html, err := db.LoadBodyHTML("acct-1:员工服务:42")
	if err != nil || html != "<p>保留正文</p>" {
		t.Fatalf("期望无损保留旧 HTML 正文，实际 html=%q err=%v", html, err)
	}
}

// TestPlanIncrementalWindowReusesCachedUIDAndUpdatesFlags 验证 IMAP UID 轻量增量同步规划：
// 1. 命中本地缓存的 UID 直接复用正文并按最新 Flags 更新未读/红旗；
// 2. 未命中缓存的新 UID 进入缺失序号队列；
// 3. 首次升级校验 Message-ID 不一致时拒绝错误复用并重新拉取。
func TestPlanIncrementalWindowReusesCachedUIDAndUpdatesFlags(t *testing.T) {
	cached := map[uint32]Message{
		101: {
			ID:             "acct-1:员工服务:101",
			AccountID:      "acct-1",
			RemoteID:       "员工服务\x00101",
			MessageID:      "<m101@example.com>",
			Subject:        "历史缓存邮件 101",
			BodyText:       "正文 101",
			BodyHTMLRef:    "sqlite:acct-1:员工服务:101#120",
			BodyHTMLBytes:  120,
			BodyFullLoaded: true,
			Unread:         true,
			Starred:        false,
			FolderRole:     RoleCustom,
			FolderIDs:      []string{"员工服务"},
		},
		102: {
			ID:          "acct-1:员工服务:102",
			AccountID:   "acct-1",
			RemoteID:    "员工服务\x00102",
			MessageID:   "<old-m102@example.com>",
			Subject:     "被重建 UID 的旧缓存 102",
			Unread:      false,
			FolderRole:  RoleCustom,
			FolderIDs:   []string{"员工服务"},
		},
	}

	metas := []*imapclient.FetchMessageBuffer{
		{
			SeqNum:   1,
			UID:      101,
			Flags:    []imap.Flag{imap.FlagSeen, imap.FlagFlagged},
			Envelope: &imap.Envelope{MessageID: "<m101@example.com>"},
		},
		{
			SeqNum:   2,
			UID:      102,
			Flags:    []imap.Flag{},
			Envelope: &imap.Envelope{MessageID: "<new-m102@example.com>"},
		},
		{
			SeqNum:   3,
			UID:      103,
			Flags:    []imap.Flag{},
			Envelope: &imap.Envelope{MessageID: "<m103@example.com>"},
		},
	}

	reused, missing := planIncrementalWindow(1, 3, "员工服务", RoleCustom, metas, cached, true)
	if len(reused) != 1 {
		t.Fatalf("期望复用 1 封邮件，实际=%d (%+v)", len(reused), reused)
	}
	if reused[0].ID != "acct-1:员工服务:101" {
		t.Fatalf("复用的邮件 ID 错误: %s", reused[0].ID)
	}
	if reused[0].Unread || !reused[0].Starred {
		t.Fatalf("复用邮件应同步最新远端 Flags（已读+红旗），实际 Unread=%v Starred=%v", reused[0].Unread, reused[0].Starred)
	}
	if reused[0].BodyHTMLRef != "sqlite:acct-1:员工服务:101#120" || !reused[0].BodyFullLoaded {
		t.Fatalf("复用邮件应完整保留本地正文外置引用与标记，实际=%+v", reused[0])
	}
	if len(missing) != 2 || missing[0] != 2 || missing[1] != 3 {
		t.Fatalf("期望缺失序号为 [2, 3]，实际=%v", missing)
	}
}

type incrementalStubProvider struct {
	syncFn      func(ctx context.Context, opts SyncOptions) (*SyncResult, error)
	untrashToFn func(ctx context.Context, remoteID, destBox string) error
}

func (p *incrementalStubProvider) TestConnection(context.Context) error { return nil }
func (p *incrementalStubProvider) Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
	return p.syncFn(ctx, opts)
}
func (p *incrementalStubProvider) SetRead(context.Context, string, bool) error     { return nil }
func (p *incrementalStubProvider) SetStarred(context.Context, string, bool) error  { return nil }
func (p *incrementalStubProvider) Archive(context.Context, string) error           { return nil }
func (p *incrementalStubProvider) Unarchive(context.Context, string) error         { return nil }
func (p *incrementalStubProvider) Trash(context.Context, string) error             { return nil }
func (p *incrementalStubProvider) Untrash(context.Context, string) error           { return nil }
func (p *incrementalStubProvider) UntrashTo(ctx context.Context, remoteID, destBox string) error {
	if p.untrashToFn != nil {
		return p.untrashToFn(ctx, remoteID, destBox)
	}
	return nil
}
func (p *incrementalStubProvider) Send(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *incrementalStubProvider) SaveDraft(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *incrementalStubProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

// TestEnginePersistsFolderSyncMetaAcrossRestartAndPassesCachedUIDs 验证：
// 1. 自定义文件夹同步完成后，UIDValidity 与 LastSyncedAt 会持久化到 SQLite；
// 2. 随后同步 INBOX 刷新全量文件夹列表时不会覆盖清零自定义文件夹的同步元数据；
// 3. 重启 Engine 后 RecentlySyncedFolder 仍能识别刚同步过的自定义文件夹；
// 4. 再次同步时 Engine 会把本地 CachedUIDs 与 CachedUIDValidity 传给 Provider；
// 5. 主动取消 (context.Canceled) 不会污染账号 LastError。
func TestEnginePersistsFolderSyncMetaAcrossRestartAndPassesCachedUIDs(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	acct := AccountConfig{
		ID:       "acct-work",
		Provider: ProviderIMAP,
		Email:    "work@example.com",
		Label:    "工作",
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	if err := eng.saveAccountsLocked(); err != nil {
		eng.mu.Unlock()
		t.Fatalf("saveAccountsLocked failed: %v", err)
	}
	eng.mu.Unlock()

	now := time.Now().Truncate(time.Second)
	var capturedCachedCount int
	var capturedUIDValidity uint32
	prov := &incrementalStubProvider{
		syncFn: func(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			capturedCachedCount = len(opts.CachedUIDs)
			capturedUIDValidity = opts.CachedUIDValidity
			baseFolders := []Folder{
				{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox},
				{ID: "员工服务", AccountID: acct.ID, Name: "员工服务", Role: RoleCustom},
			}
			if opts.FolderID == "员工服务" {
				return &SyncResult{
					Folders: baseFolders,
					Messages: []Message{
						{
							ID:         acct.ID + ":员工服务:88",
							AccountID:  acct.ID,
							RemoteID:   "员工服务\x0088",
							Subject:    "员工服务通知",
							BodyText:   "内容",
							Date:       now,
							Unread:     true,
							FolderRole: RoleCustom,
							FolderIDs:  []string{"员工服务"},
						},
					},
					SyncedAt:      now,
					TotalMessages: 1,
					OldestSeq:     1,
					HasMore:       false,
					UIDValidity:   20261208,
					FetchedCount:  1,
				}, nil
			}
			return &SyncResult{
				Folders:       baseFolders,
				Messages:      nil,
				SyncedAt:      now.Add(time.Second),
				TotalMessages: 0,
				UIDValidity:   999,
			}, nil
		},
	}

	eng.mu.Lock()
	eng.providers[acct.ID] = prov
	eng.mu.Unlock()

	// 1. 首次同步自定义文件夹「员工服务」
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "员工服务"}); err != nil {
		t.Fatalf("sync custom folder failed: %v", err)
	}
	// 2. 紧接着同步 INBOX（返回的 Folders 中「员工服务」无元数据），验证不洗掉「员工服务」的同步时间与 UIDValidity
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("sync inbox failed: %v", err)
	}
	// 3. 模拟主动取消同步，不应污染账号 LastError
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := eng.SyncAccount(cancelCtx, acct.ID, SyncOptions{FolderID: "员工服务"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if accts := eng.Accounts(); len(accts) != 1 || accts[0].LastError != "" {
		t.Fatalf("主动取消同步不应写入账号 LastError，实际=%+v", accts)
	}

	eng.Close()

	// 4. 模拟应用重启：重新打开 Engine，检查跨重启持久化的冷却与 UIDVALIDITY
	st2, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New reload failed: %v", err)
	}
	eng2, err := NewEngine(st2)
	if err != nil {
		t.Fatalf("NewEngine reload failed: %v", err)
	}
	defer eng2.Close()

	if !eng2.RecentlySyncedFolder(acct.ID, "员工服务", 5*time.Minute) {
		t.Fatal("重启后 RecentlySyncedFolder 应命中持久化的上次同步时间")
	}

	eng2.mu.Lock()
	eng2.providers[acct.ID] = prov
	eng2.mu.Unlock()
	if _, err := eng2.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "员工服务"}); err != nil {
		t.Fatalf("re-sync after restart failed: %v", err)
	}
	if capturedCachedCount != 1 || capturedUIDValidity != 20261208 {
		t.Fatalf("重启后再次同步应透传本地缓存 UID(1) 与 UIDValidity(20261208)，实际 cached=%d uidValidity=%d",
			capturedCachedCount, capturedUIDValidity)
	}
}

// TestIMAPProviderAcquirePoolRespectsContextCancel 验证当长连接池正被慢文件夹占用时，
// 后续排队请求在 ctx 被取消（用户已切换到其他文件夹）后会毫秒级立即退出，杜绝队头阻塞。
func TestIMAPProviderAcquirePoolRespectsContextCancel(t *testing.T) {
	p := NewIMAPProvider(AccountConfig{
		ID:       "acct-queue",
		Provider: ProviderIMAP,
		Email:    "queue@example.com",
	}, AccountSecrets{Password: "secret"})

	// 模拟前一个文件夹正持有连接池
	if err := p.acquirePool(context.Background()); err != nil {
		t.Fatalf("acquirePool first failed: %v", err)
	}
	defer p.releasePool()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	start := time.Now()
	go func() {
		errCh <- p.withPooledClient(ctx, func(*imapclient.Client) error { return nil })
	}()

	time.Sleep(25 * time.Millisecond)
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("期望返回 context.Canceled，实际=%v", err)
		}
		if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
			t.Fatalf("取消排队等待耗时过长: %v", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("withPooledClient 在连接池被占用且 ctx 取消后未能及时退出")
	}
}

// TestPresyncAccountFoldersCoversCustomFoldersAndTrashUpdatesFolderIDs 验证：
// 1. 后台自动预同步覆盖核心目录与所有自定义子文件夹，并跳过已在冷却期内的目录；
// 2. Engine.Trash 会将缓存邮件的 FolderIDs 切到账号真实废纸篓目录并失效废纸篓冷却。
func TestPresyncAccountFoldersCoversCustomFoldersAndTrashUpdatesFolderIDs(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{
		ID:       "acct-auto",
		Provider: ProviderIMAP,
		Email:    "auto@example.com",
	}
	var syncedOrder []string
	prov := &incrementalStubProvider{
		syncFn: func(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
			syncedOrder = append(syncedOrder, opts.FolderID)
			return &SyncResult{
				SyncedAt:      time.Now(),
				TotalMessages: 0,
				UIDValidity:   100,
			}, nil
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox},
		{ID: "已发送", AccountID: acct.ID, Name: "已发送", Role: RoleSent},
		{ID: "已删除", AccountID: acct.ID, Name: "已删除", Role: RoleTrash},
		{ID: "综合部", AccountID: acct.ID, Name: "综合部", Role: RoleCustom},
		{ID: "财务部", AccountID: acct.ID, Name: "财务部", Role: RoleCustom},
	}
	eng.messages[acct.ID] = []Message{
		{
			ID:         acct.ID + ":INBOX:7",
			AccountID:  acct.ID,
			RemoteID:   "INBOX\x007",
			Subject:    "待删除邮件",
			FolderRole: RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
	}
	eng.mu.Unlock()

	eng.PresyncAccountFolders(context.Background(), acct.ID, nil, nil)

	want := map[string]bool{"已发送": true, "已删除": true, "综合部": true, "财务部": true}
	if len(syncedOrder) != len(want) {
		t.Fatalf("期望后台自动预同步 4 个非收件箱目录，实际=%v", syncedOrder)
	}
	for _, f := range syncedOrder {
		if !want[f] {
			t.Fatalf("意外同步了目录 %q (all=%v)", f, syncedOrder)
		}
	}

	// 验证 Trash 同步将 FolderIDs 切到账号真实废纸篓「已删除」，并清零废纸篓冷却
	if err := eng.Trash(context.Background(), acct.ID, "INBOX\x007"); err != nil {
		t.Fatalf("Trash failed: %v", err)
	}
	msgs := eng.AllMessages()
	if len(msgs) != 1 || !msgs[0].Deleted || msgs[0].FolderRole != RoleTrash || len(msgs[0].FolderIDs) != 1 || msgs[0].FolderIDs[0] != "已删除" {
		t.Fatalf("Trash 后缓存邮件应归属账号废纸篓「已删除」，实际=%+v", msgs)
	}
	if eng.RecentlySyncedFolder(acct.ID, "已删除", 5*time.Minute) {
		t.Fatal("Trash 后应立即失效废纸篓目录冷却，便于及时对齐云端新 UID")
	}
}

// TestTrashOriginPersistsAcrossRestartAndRestoresToOriginalFolder 验证：
// 1. 从自定义目录「综合部」移入废纸篓会持久化原目录映射（按 Message-ID 跨 UID 关联）；
// 2. 重启后即便废纸篓里的邮件已更换远端新 UID，RestoreTargetFor 仍能精准识别「综合部」；
// 3. RestoreMessage 调用 UntrashTo 将其移回「综合部」，且无记录的跨端删除邮件自动回退移回「INBOX」。
func TestTrashOriginPersistsAcrossRestartAndRestoresToOriginalFolder(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	acct := AccountConfig{
		ID:       "acct-restore",
		Provider: ProviderIMAP,
		Email:    "restore@example.com",
	}
	var restoredDest string
	prov := &incrementalStubProvider{
		untrashToFn: func(_ context.Context, _ string, destBox string) error {
			restoredDest = destBox
			return nil
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	_ = eng.saveAccountsLocked()
	eng.providers[acct.ID] = prov
	folders := []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox},
		{ID: "已删除", AccountID: acct.ID, Name: "已删除", Role: RoleTrash},
		{ID: "综合部", AccountID: acct.ID, Name: "综合部", Role: RoleCustom},
	}
	eng.folders[acct.ID] = folders
	_ = eng.db.ReplaceAccountFolders(acct.ID, folders)
	origMsg := Message{
		ID:         acct.ID + ":综合部:15",
		AccountID:  acct.ID,
		RemoteID:   "综合部\x0015",
		MessageID:  "<dept-15@example.com>",
		Subject:    "综合部月度通报",
		Date:       time.Now(),
		FolderRole: RoleCustom,
		FolderIDs:  []string{"综合部"},
	}
	eng.messages[acct.ID] = []Message{origMsg}
	_ = eng.db.UpsertMessages([]Message{origMsg})
	eng.mu.Unlock()

	if err := eng.Trash(context.Background(), acct.ID, origMsg.RemoteID); err != nil {
		t.Fatalf("Trash failed: %v", err)
	}
	eng.Close()

	// 模拟重启并从服务器废纸篓拉回了带新 UID 的同 Message-ID 邮件
	st2, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New reload failed: %v", err)
	}
	eng2, err := NewEngine(st2)
	if err != nil {
		t.Fatalf("NewEngine reload failed: %v", err)
	}
	defer eng2.Close()

	eng2.mu.Lock()
	eng2.providers[acct.ID] = prov
	syncedTrashMsg := Message{
		ID:         acct.ID + ":已删除:901",
		AccountID:  acct.ID,
		RemoteID:   "已删除\x00901",
		MessageID:  "<dept-15@example.com>",
		Subject:    "综合部月度通报",
		Date:       origMsg.Date,
		Deleted:    true,
		FolderRole: RoleTrash,
		FolderIDs:  []string{"已删除"},
	}
	eng2.messages[acct.ID] = []Message{syncedTrashMsg}
	eng2.mu.Unlock()

	fid, fname := eng2.RestoreTargetFor(syncedTrashMsg)
	if fid != "综合部" || fname != "综合部" {
		t.Fatalf("期望还原目标为「综合部」，实际 id=%q name=%q", fid, fname)
	}

	// 无原目录记录的邮件应自动回退到收件箱
	unknownTrashMsg := Message{
		ID:         acct.ID + ":已删除:902",
		AccountID:  acct.ID,
		RemoteID:   "已删除\x00902",
		MessageID:  "<other-client@example.com>",
		Deleted:    true,
		FolderRole: RoleTrash,
		FolderIDs:  []string{"已删除"},
	}
	if ufid, ufname := eng2.RestoreTargetFor(unknownTrashMsg); ufid != "INBOX" || ufname != "收件箱" {
		t.Fatalf("无来源记录应回退 INBOX，实际 id=%q name=%q", ufid, ufname)
	}

	gotID, gotName, err := eng2.RestoreMessage(context.Background(), syncedTrashMsg)
	if err != nil {
		t.Fatalf("RestoreMessage failed: %v", err)
	}
	if gotID != "综合部" || gotName != "综合部" || restoredDest != "综合部" {
		t.Fatalf("期望移回「综合部」，实际 got=(%q,%q) remoteDest=%q", gotID, gotName, restoredDest)
	}
	msgs := eng2.AllMessages()
	if len(msgs) != 1 || msgs[0].Deleted || msgs[0].FolderRole != RoleCustom || len(msgs[0].FolderIDs) != 1 || msgs[0].FolderIDs[0] != "综合部" {
		t.Fatalf("还原后本地缓存邮件应回到「综合部」，实际=%+v", msgs)
	}
}

// TestPendingMoveProtectsAgainstDelayedRemoteTrashIndex 验证当服务器存在异步索引延迟时：
// 1. 移入废纸篓后首次同步废纸篓若远端仍返回旧快照（未含新移入邮件），本地不会把刚删的邮件冲掉；
// 2. 随后远端返回带新 UID、同 Message-ID 的邮件时，自动去重替换为远端新条目并解除保护。
func TestPendingMoveProtectsAgainstDelayedRemoteTrashIndex(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{
		ID:       "acct-delay",
		Provider: ProviderIMAP,
		Email:    "delay@example.com",
	}
	now := time.Now().Truncate(time.Second)
	syncCall := 0
	prov := &incrementalStubProvider{
		syncFn: func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
			syncCall++
			if syncCall == 1 {
				// 第一次同步：模拟服务器异步索引未就绪，仍返回空废纸篓
				return &SyncResult{
					SyncedAt:      now.Add(time.Second),
					TotalMessages: 0,
					UIDValidity:   500,
				}, nil
			}
			// 第二次同步：服务器索引追上，返回带新 UID 的同一封邮件
			return &SyncResult{
				Messages: []Message{
					{
						ID:         acct.ID + ":已删除:999",
						AccountID:  acct.ID,
						RemoteID:   "已删除\x00999",
						MessageID:  "<learn-88@example.com>",
						Subject:    "学习发展通知",
						Date:       now,
						Deleted:    true,
						FolderRole: RoleTrash,
						FolderIDs:  []string{"已删除"},
					},
				},
				SyncedAt:      now.Add(2 * time.Second),
				TotalMessages: 1,
				OldestSeq:     1,
				UIDValidity:   500,
			}, nil
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox},
		{ID: "已删除", AccountID: acct.ID, Name: "已删除", Role: RoleTrash},
		{ID: "学习发展", AccountID: acct.ID, Name: "学习发展", Role: RoleCustom},
	}
	eng.messages[acct.ID] = []Message{
		{
			ID:         acct.ID + ":学习发展:88",
			AccountID:  acct.ID,
			RemoteID:   "学习发展\x0088",
			MessageID:  "<learn-88@example.com>",
			Subject:    "学习发展通知",
			Date:       now,
			FolderRole: RoleCustom,
			FolderIDs:  []string{"学习发展"},
		},
	}
	eng.mu.Unlock()

	if err := eng.Trash(context.Background(), acct.ID, "学习发展\x0088"); err != nil {
		t.Fatalf("Trash failed: %v", err)
	}
	if !eng.HasPendingMoveInFolder(acct.ID, "已删除") {
		t.Fatal("Trash 后应登记已删除目录的 pendingMove 保护")
	}

	// 第一次同步：远端仍返回 0 封，本地必须保留刚移入的这 1 封且维持保护状态
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "已删除"}); err != nil {
		t.Fatalf("first sync trash failed: %v", err)
	}
	if msgs := eng.AllMessages(); len(msgs) != 1 || !msgs[0].Deleted || msgs[0].FolderIDs[0] != "已删除" {
		t.Fatalf("远端旧快照不应冲掉刚移入废纸篓的邮件，实际=%+v", msgs)
	}
	if !eng.HasPendingMoveInFolder(acct.ID, "已删除") {
		t.Fatal("远端尚未返回新邮件时应保持 pendingMove 保护以便触发补查")
	}

	// 第二次同步：远端返回带新 UID 的同 Message-ID 邮件，自动去重替换并解除保护
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "已删除"}); err != nil {
		t.Fatalf("second sync trash failed: %v", err)
	}
	msgs := eng.AllMessages()
	if len(msgs) != 1 || msgs[0].RemoteID != "已删除\x00999" {
		t.Fatalf("远端索引就绪后应平滑替换为新 UID 且不重复，实际=%+v", msgs)
	}
	if eng.HasPendingMoveInFolder(acct.ID, "已删除") {
		t.Fatal("远端已返回对应邮件后应自动解除 pendingMove 保护")
	}
}

// TestSyncFolderAllPaginatesReconcilesAndCancels 验证 SyncFolderAll 与 SyncTargetsAll：
// 1. 跨越多个分页（140 封 / 每页 60 封）自动连续向前翻页直至 OldestSeq==1，流式汇报进度；
// 2. 扫完整个目录后自动清理远端已删除的历史幽灵邮件，同时保留多标签邮件在其他目录中的归属；
// 3. 若恰好撞上同目录在途同步，零轮询等待前序完成后继续执行，不提前误判结束；
// 4. 中途取消 ctx 时立即停止翻页且保留已落库邮件，绝不误删本地历史邮件。
func TestSyncFolderAllPaginatesReconcilesAndCancels(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{
		ID:       "acct-full",
		Email:    "full@example.com",
		Provider: ProviderIMAP,
	}
	const totalMsgs = 140
	baseTime := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	var (
		mu             sync.Mutex
		calls          []uint32
		gateFirstPage  chan struct{}
		firstPageReady chan struct{}
		cancelAtPage2  context.CancelFunc
	)
	prov := &incrementalStubProvider{
		syncFn: func(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
			mu.Lock()
			calls = append(calls, opts.BeforeSeq)
			gate := gateFirstPage
			ready := firstPageReady
			cancelFn := cancelAtPage2
			mu.Unlock()

			if opts.BeforeSeq == 0 && ready != nil && gate != nil {
				close(ready)
				<-gate
			}
			if opts.BeforeSeq > 0 && cancelFn != nil {
				cancelFn()
				return nil, ctx.Err()
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}

			var end uint32 = totalMsgs
			if opts.BeforeSeq > 0 {
				end = opts.BeforeSeq - 1
			}
			limit := opts.MaxResults
			if limit <= 0 {
				limit = 60
			}
			var start uint32 = 1
			if end > uint32(limit) {
				start = end - uint32(limit) + 1
			}
			msgs := make([]Message, 0, end-start+1)
			for seq := end; seq >= start; seq-- {
				uid := seq + 100
				msgs = append(msgs, Message{
					ID:         fmt.Sprintf("%s:INBOX:%d", acct.ID, uid),
					AccountID:  acct.ID,
					RemoteID:   fmt.Sprintf("INBOX\x00%d", uid),
					Subject:    fmt.Sprintf("历史邮件 #%d", seq),
					Date:       baseTime.Add(-time.Duration(totalMsgs-seq) * time.Minute),
					FolderRole: RoleInbox,
					FolderIDs:  []string{"INBOX"},
				})
			}
			if opts.OnBatch != nil && len(msgs) > 0 {
				opts.OnBatch(msgs)
			}
			return &SyncResult{
				Messages:      msgs,
				SyncedAt:      time.Now(),
				TotalMessages: totalMsgs,
				OldestSeq:     start,
				HasMore:       start > 1,
				UIDValidity:   20261209,
				FetchedCount:  len(msgs),
			}, nil
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox},
		{ID: "Archive", AccountID: acct.ID, Name: "归档", Role: RoleArchive},
	}
	// 预置 1 封处于历史区间（UID < 最新窗口）且远端已删的纯 INBOX 幽灵邮件 + 1 封同时在 INBOX 与 Archive 的多标签邮件
	eng.messages[acct.ID] = []Message{
		{
			ID:         acct.ID + ":INBOX:10",
			AccountID:  acct.ID,
			RemoteID:   "INBOX\x0010",
			Subject:    "远端已删历史幽灵",
			Date:       baseTime.Add(-48 * time.Hour),
			FolderRole: RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
		{
			ID:         acct.ID + ":INBOX:20",
			AccountID:  acct.ID,
			RemoteID:   "INBOX\x0020",
			Subject:    "仅从收件箱移出的多标签邮件",
			Date:       baseTime.Add(-24 * time.Hour),
			FolderRole: RoleArchive,
			FolderIDs:  []string{"INBOX", "Archive"},
		},
	}
	eng.mu.Unlock()
	if eng.db != nil {
		if err := eng.db.UpsertMessages(eng.AllMessages()); err != nil {
			t.Fatalf("seed db failed: %v", err)
		}
	}

	// 1. 并发启动一次在途普通同步，验证 SyncFolderAll 会阻塞等待它完成后再拉全 3 页
	gateFirstPage = make(chan struct{})
	firstPageReady = make(chan struct{})
	inFlightDone := make(chan struct{})
	go func() {
		defer close(inFlightDone)
		_, _ = eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX", MaxResults: 20})
	}()
	<-firstPageReady

	var progressSnapshots []FolderAllSyncProgress
	fullDone := make(chan struct{})
	var (
		fullProg FolderAllSyncProgress
		fullErr  error
	)
	go func() {
		defer close(fullDone)
		fullProg, fullErr = eng.SyncFolderAll(context.Background(), acct.ID, "INBOX", func(p FolderAllSyncProgress) {
			progressSnapshots = append(progressSnapshots, p)
		}, nil)
	}()

	// 放行前序在途同步，并清除门闩让后续全量翻页直接跑通
	mu.Lock()
	g := gateFirstPage
	gateFirstPage = nil
	firstPageReady = nil
	mu.Unlock()
	close(g)
	<-inFlightDone
	<-fullDone

	if fullErr != nil {
		t.Fatalf("SyncFolderAll failed: %v", fullErr)
	}
	if fullProg.Total != totalMsgs || fullProg.Synced != totalMsgs {
		t.Fatalf("全量同步进度应达到 %d/%d，实际=%+v", totalMsgs, totalMsgs, fullProg)
	}
	if len(progressSnapshots) == 0 {
		t.Fatal("全量同步应持续回报进度快照")
	}

	ps := eng.FolderPage(acct.ID, "INBOX")
	if ps.HasMore || ps.OldestSeq != 1 || ps.TotalMessages != totalMsgs {
		t.Fatalf("全量同步完成后分页游标应归零到底，实际=%+v", ps)
	}

	var inboxCount int
	var foundGhost, foundMultiArchive, multiStillInInbox bool
	for _, m := range eng.AllMessages() {
		if m.ID == acct.ID+":INBOX:10" {
			foundGhost = true
		}
		if m.ID == acct.ID+":INBOX:20" {
			for _, fid := range m.FolderIDs {
				if fid == "Archive" {
					foundMultiArchive = true
				}
				if fid == "INBOX" {
					multiStillInInbox = true
				}
			}
		}
		for _, fid := range m.FolderIDs {
			if fid == "INBOX" {
				inboxCount++
				break
			}
		}
	}
	if inboxCount != totalMsgs {
		t.Fatalf("INBOX 全量同步后应正好保留 %d 封邮件，实际=%d", totalMsgs, inboxCount)
	}
	if foundGhost {
		t.Fatal("远端已删除的历史幽灵邮件应在全量同步完成后被彻底清理")
	}
	if !foundMultiArchive || multiStillInInbox {
		t.Fatalf("多标签邮件应仅剥离 INBOX 标签并保留 Archive 归属，archive=%v inbox=%v", foundMultiArchive, multiStillInInbox)
	}

	// 2. 验证中途取消时立即停止且绝不误删本地历史邮件
	cancelCtx, cancel := context.WithCancel(context.Background())
	mu.Lock()
	cancelAtPage2 = cancel
	mu.Unlock()
	_, cerr := eng.SyncFolderAll(cancelCtx, acct.ID, "INBOX", nil, nil)
	if !errors.Is(cerr, context.Canceled) {
		t.Fatalf("取消全量同步应返回 context.Canceled，实际=%v", cerr)
	}
	afterCancelCount := 0
	for _, m := range eng.AllMessages() {
		for _, fid := range m.FolderIDs {
			if fid == "INBOX" {
				afterCancelCount++
				break
			}
		}
	}
	if afterCancelCount != totalMsgs {
		t.Fatalf("中途取消全量同步不应清理本地已有历史邮件，期望=%d 实际=%d", totalMsgs, afterCancelCount)
	}
}
