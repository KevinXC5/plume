package mail

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/KevinXC5/plume/internal/store"
)

type readSyncTestProvider struct {
	mu           sync.Mutex
	unread       bool
	failSetRead  bool
	setReadCalls int
	syncStarted  chan struct{}
	releaseSync  chan struct{}
}

func (p *readSyncTestProvider) TestConnection(context.Context) error { return nil }

func (p *readSyncTestProvider) Sync(_ context.Context, opts SyncOptions) (*SyncResult, error) {
	p.mu.Lock()
	unreadSnapshot := p.unread
	startedCh := p.syncStarted
	releaseCh := p.releaseSync
	p.mu.Unlock()

	if startedCh != nil {
		close(startedCh)
	}
	if releaseCh != nil {
		<-releaseCh
	}

	msg := Message{
		ID:         "acct-read:INBOX:101",
		RemoteID:   "INBOX\x00101",
		AccountID:  "acct-read",
		Provider:   ProviderICloud,
		FromName:   "Kevin",
		FromEmail:  "kevin@example.com",
		Subject:    "test",
		Snippet:    "222",
		Date:       time.Date(2026, 12, 8, 16, 11, 0, 0, time.UTC),
		Unread:     unreadSnapshot,
		FolderRole: RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}
	if opts.OnBatch != nil {
		opts.OnBatch([]Message{msg})
	}
	folderUnread := 0
	if unreadSnapshot {
		folderUnread = 1
	}
	return &SyncResult{
		Folders: []Folder{{
			ID:     "INBOX",
			Name:   "收件箱",
			Role:   RoleInbox,
			Total:  1,
			Unread: folderUnread,
		}},
		Messages:      []Message{msg},
		SyncedAt:      time.Now(),
		TotalMessages: 1,
		OldestSeq:     1,
		HasMore:       false,
	}, nil
}

func (p *readSyncTestProvider) SetRead(_ context.Context, _ string, read bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setReadCalls++
	if p.failSetRead {
		return errors.New("i/o timeout")
	}
	p.unread = !read
	return nil
}

func (p *readSyncTestProvider) SetStarred(context.Context, string, bool) error   { return nil }
func (p *readSyncTestProvider) Archive(context.Context, string) error            { return nil }
func (p *readSyncTestProvider) Unarchive(context.Context, string) error          { return nil }
func (p *readSyncTestProvider) Trash(context.Context, string) error              { return nil }
func (p *readSyncTestProvider) Untrash(context.Context, string) error            { return nil }
func (p *readSyncTestProvider) Send(context.Context, SendRequest) (*Message, error) { return nil, nil }
func (p *readSyncTestProvider) SaveDraft(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *readSyncTestProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

func newReadSyncTestEngine(t *testing.T, prov *readSyncTestProvider) *Engine {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	t.Cleanup(eng.Close)

	acct := AccountConfig{
		ID:       "acct-read",
		Provider: ProviderICloud,
		Label:    "iCloud",
		Email:    "user@example.com",
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.mu.Unlock()
	return eng
}

// TestSetReadProtectedDuringInFlightSync 验证后台同步正在进行期间标记已读，
// 并发同步回写旧快照时不会把未读圆点与文件夹未读角标回滚为未读。
func TestSetReadProtectedDuringInFlightSync(t *testing.T) {
	prov := &readSyncTestProvider{unread: true}
	eng := newReadSyncTestEngine(t, prov)

	// 先完成一次初始同步建立缓存
	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}

	// 启动一轮在途同步，在抓取旧快照（Unread=true）后暂停等待
	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	prov.mu.Lock()
	prov.syncStarted = startedCh
	prov.releaseSync = releaseCh
	prov.mu.Unlock()

	syncDone := make(chan error, 1)
	go func() {
		_, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"})
		syncDone <- err
	}()
	<-startedCh

	// 在后台同步尚未结束时，用户点击邮件标为已读
	if err := eng.SetRead(context.Background(), "acct-read", "INBOX\x00101", true); err != nil {
		t.Fatalf("SetRead failed: %v", err)
	}

	// 放行在途同步（它携带的是点击之前拉取的 Unread=true 旧快照）
	close(releaseCh)
	if err := <-syncDone; err != nil {
		t.Fatalf("concurrent sync failed: %v", err)
	}

	msgs := eng.AllMessages()
	if len(msgs) != 1 || msgs[0].Unread {
		t.Fatalf("在途同步不应回滚已读状态，实际 msgs=%+v", msgs)
	}
	folders := eng.FoldersFor("acct-read")
	if len(folders) != 1 || folders[0].Unread != 0 {
		t.Fatalf("在途同步不应回滚文件夹未读数，实际 folders=%+v", folders)
	}
}

// TestSetReadFailureRetriedBeforeNextSync 验证远端标已读首次超时失败后，
// 下一次同步会自动先补发已读标记到远端，再拉取最新列表，不会导致蓝点回弹。
func TestSetReadFailureRetriedBeforeNextSync(t *testing.T) {
	prov := &readSyncTestProvider{unread: true, failSetRead: true}
	eng := newReadSyncTestEngine(t, prov)

	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}

	// 模拟远端首次标记已读超时失败
	if err := eng.SetRead(context.Background(), "acct-read", "INBOX\x00101", true); err == nil {
		t.Fatal("expected first SetRead to fail")
	}

	// 即使网络仍未恢复，期间触发同步也应继续保护本地已读状态不回滚
	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("sync while failing failed: %v", err)
	}
	if msgs := eng.AllMessages(); len(msgs) != 1 || msgs[0].Unread {
		t.Fatalf("远端补发尚未成功前不应回滚未读，实际=%+v", msgs)
	}
	if folders := eng.FoldersFor("acct-read"); len(folders) != 1 || folders[0].Unread != 0 {
		t.Fatalf("远端补发尚未成功前文件夹未读应保持 0，实际=%+v", folders)
	}

	// 网络恢复后，下一次同步应自动补发 SetRead，远端与本地最终均为已读
	prov.mu.Lock()
	prov.failSetRead = false
	prov.mu.Unlock()

	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("recovery sync failed: %v", err)
	}
	prov.mu.Lock()
	remoteUnread := prov.unread
	calls := prov.setReadCalls
	prov.mu.Unlock()
	if remoteUnread {
		t.Fatalf("自动补发后远端应已变为已读，setReadCalls=%d", calls)
	}
	if msgs := eng.AllMessages(); len(msgs) != 1 || msgs[0].Unread {
		t.Fatalf("恢复同步后本地应保持已读，实际=%+v", msgs)
	}
}

// TestSetReadAllowsRemoteUnreadChangeOnSubsequentSync 验证远端标已读确认完成后，
// 若后续用户在其他设备重新将邮件标为未读，新一轮同步可正常同步回未读状态。
func TestSetReadAllowsRemoteUnreadChangeOnSubsequentSync(t *testing.T) {
	prov := &readSyncTestProvider{unread: true}
	eng := newReadSyncTestEngine(t, prov)

	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}
	if err := eng.SetRead(context.Background(), "acct-read", "INBOX\x00101", true); err != nil {
		t.Fatalf("SetRead failed: %v", err)
	}

	// 确保后续同步的 syncStartedAt 严格晚于 syncedAt
	time.Sleep(2 * time.Millisecond)

	// 模拟用户在手机端把该邮件重新标为未读
	prov.mu.Lock()
	prov.unread = true
	prov.mu.Unlock()

	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("subsequent sync failed: %v", err)
	}
	if msgs := eng.AllMessages(); len(msgs) != 1 || !msgs[0].Unread {
		t.Fatalf("其他设备重新标未读后，新同步应恢复未读状态，实际=%+v", msgs)
	}
}

// TestIMAPProviderExpiredContextDoesNotResetHealthyConn 验证等待 poolMu 期间 ctx 已超时时，
// withPooledClient 直接返回超时错误，不会破坏健康的复用连接。
func TestIMAPProviderExpiredContextDoesNotResetHealthyConn(t *testing.T) {
	p := NewIMAPProvider(AccountConfig{
		ID:       "acct-pool",
		Provider: ProviderICloud,
		Email:    "user@example.com",
	}, AccountSecrets{Password: "secret"})

	healthyConn := newStubDeadlineCloser()
	p.pooledConn = healthyConn

	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	p.poolMu.Lock()
	err := p.runInPoolLocked(expiredCtx, true, func(_ *imapclient.Client, _ deadlineCloser) error {
		t.Fatal("expired context should not execute callback")
		return nil
	})
	p.poolMu.Unlock()

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	if healthyConn.closed.Load() || p.pooledConn != healthyConn {
		t.Fatalf("expired context must not close or clear healthy pooled connection")
	}
}

type multiFolderReadSyncProvider struct {
	mu            sync.Mutex
	msgsByFolder  map[string][]Message
	olderUpdates  map[string][]Message
	syncedFolders []string
	failSetRead   bool
	batchCalls    int
	remoteRead    map[string]bool
}

func (p *multiFolderReadSyncProvider) TestConnection(context.Context) error { return nil }

func (p *multiFolderReadSyncProvider) Sync(_ context.Context, opts SyncOptions) (*SyncResult, error) {
	box := opts.FolderID
	if box == "" {
		box = "INBOX"
	}
	p.mu.Lock()
	p.syncedFolders = append(p.syncedFolders, box)
	msgs := append([]Message(nil), p.msgsByFolder[box]...)
	older := append([]Message(nil), p.olderUpdates[box]...)
	for i := range msgs {
		if read, ok := p.remoteRead[msgs[i].RemoteID]; ok {
			msgs[i].Unread = !read
		}
	}
	folders := make([]Folder, 0, len(p.msgsByFolder))
	for fid, list := range p.msgsByFolder {
		unread := 0
		role := RoleCustom
		if fid == "INBOX" {
			role = RoleInbox
		}
		for _, m := range list {
			u := m.Unread
			if read, ok := p.remoteRead[m.RemoteID]; ok {
				u = !read
			}
			if u {
				unread++
			}
		}
		folders = append(folders, Folder{
			ID:     fid,
			Name:   fid,
			Role:   role,
			Total:  len(list),
			Unread: unread,
		})
	}
	p.mu.Unlock()
	return &SyncResult{
		Folders:       folders,
		Messages:      msgs,
		UpdatedOlder:  older,
		SyncedAt:      time.Now(),
		TotalMessages: uint32(len(msgs) + len(older)),
		OldestSeq:     1,
		HasMore:       len(older) > 0,
	}, nil
}

func (p *multiFolderReadSyncProvider) SetRead(_ context.Context, remoteID string, read bool) error {
	_, err := p.SetReadBatch(context.Background(), []string{remoteID}, read)
	return err
}

func (p *multiFolderReadSyncProvider) SetReadBatch(_ context.Context, remoteIDs []string, read bool) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.batchCalls++
	if p.failSetRead {
		return nil, errors.New("network unreachable")
	}
	if p.remoteRead == nil {
		p.remoteRead = make(map[string]bool)
	}
	for _, rid := range remoteIDs {
		p.remoteRead[rid] = read
	}
	return append([]string(nil), remoteIDs...), nil
}

func (p *multiFolderReadSyncProvider) SetStarred(context.Context, string, bool) error { return nil }
func (p *multiFolderReadSyncProvider) Archive(context.Context, string) error          { return nil }
func (p *multiFolderReadSyncProvider) Unarchive(context.Context, string) error        { return nil }
func (p *multiFolderReadSyncProvider) Trash(context.Context, string) error            { return nil }
func (p *multiFolderReadSyncProvider) Untrash(context.Context, string) error          { return nil }
func (p *multiFolderReadSyncProvider) Send(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *multiFolderReadSyncProvider) SaveDraft(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *multiFolderReadSyncProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

// TestPendingReadPersistedAcrossRestartAndFlushedInBatch 验证批量标已读遇到断网失败后落盘 SQLite，
// 应用重启后可自动恢复待重试队列，并在下次同步前一次性批量补发至远端并清理持久化记录。
func TestPendingReadPersistedAcrossRestartAndFlushedInBatch(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := AccountConfig{
		ID:       "acct-persist",
		Provider: ProviderIMAP,
		Label:    "公司邮",
		Email:    "work@example.com",
	}
	if err := st.SaveJSON("accounts.json", []AccountConfig{acct}); err != nil {
		t.Fatalf("save accounts failed: %v", err)
	}

	prov := &multiFolderReadSyncProvider{
		failSetRead: true,
		msgsByFolder: map[string][]Message{
			"INBOX": {
				{
					ID: "acct-persist:INBOX:10", RemoteID: "INBOX\x0010", AccountID: acct.ID,
					Subject: "m1", Date: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
					Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
				},
				{
					ID: "acct-persist:INBOX:11", RemoteID: "INBOX\x0011", AccountID: acct.ID,
					Subject: "m2", Date: time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC),
					Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
				},
			},
		},
	}

	eng1, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine 1 failed: %v", err)
	}
	eng1.mu.Lock()
	eng1.providers[acct.ID] = prov
	eng1.mu.Unlock()

	if _, err := eng1.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}
	if err := eng1.SetReadBatch(context.Background(), acct.ID, []string{"INBOX\x0010", "INBOX\x0011"}, true); err == nil {
		t.Fatal("expected batch SetRead to fail while offline")
	}
	eng1.Close()

	// 模拟重启并恢复网络
	prov.mu.Lock()
	prov.failSetRead = false
	prov.batchCalls = 0
	prov.mu.Unlock()

	st2, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New 2 failed: %v", err)
	}
	eng2, err := NewEngine(st2)
	if err != nil {
		t.Fatalf("NewEngine 2 failed: %v", err)
	}
	defer eng2.Close()
	eng2.mu.Lock()
	eng2.providers[acct.ID] = prov
	eng2.mu.Unlock()

	if _, err := eng2.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("recovery sync failed: %v", err)
	}

	prov.mu.Lock()
	batchCalls := prov.batchCalls
	r10 := prov.remoteRead["INBOX\x0010"]
	r11 := prov.remoteRead["INBOX\x0011"]
	prov.mu.Unlock()

	if batchCalls != 1 {
		t.Fatalf("重启恢复后应合并为 1 次批量补发，实际 batchCalls=%d", batchCalls)
	}
	if !r10 || !r11 {
		t.Fatalf("两封邮件应均已补发为已读，实际 r10=%v r11=%v", r10, r11)
	}
	leftOps, err := eng2.MailDB().LoadPendingReadOps(acct.ID)
	if err != nil {
		t.Fatalf("LoadPendingReadOps failed: %v", err)
	}
	if len(leftOps) != 0 {
		t.Fatalf("补发成功后 SQLite 待重试队列应已清空，实际残留 %d 条", len(leftOps))
	}
}

// TestSyncAccountAppliesUpdatedOlderFlagsWithoutMovingCursor 验证同步结果附带窗口外历史未读更新时，
// 内存与 SQLite 均同步为最新已读状态，且不会丢失窗口外历史邮件或破坏分页状态。
func TestSyncAccountAppliesUpdatedOlderFlagsWithoutMovingCursor(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-older", Provider: ProviderIMAP, Email: "older@example.com"}
	oldMsg := Message{
		ID: "acct-older:INBOX:5", RemoteID: "INBOX\x005", AccountID: acct.ID,
		Subject: "older-unread", Date: time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC),
		Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	newMsg := Message{
		ID: "acct-older:INBOX:80", RemoteID: "INBOX\x0080", AccountID: acct.ID,
		Subject: "latest", Date: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC),
		Unread: false, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}

	prov := &multiFolderReadSyncProvider{
		msgsByFolder: map[string][]Message{"INBOX": {newMsg}},
		olderUpdates: map[string][]Message{
			"INBOX": {func() Message {
				cp := oldMsg
				cp.Unread = false
				return cp
			}()},
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.messages[acct.ID] = []Message{newMsg, oldMsg}
	eng.mu.Unlock()
	if err := eng.MailDB().UpsertMessages([]Message{newMsg, oldMsg}); err != nil {
		t.Fatalf("seed db failed: %v", err)
	}

	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("SyncAccount failed: %v", err)
	}

	var foundOld *Message
	for _, m := range eng.AllMessages() {
		if m.ID == oldMsg.ID {
			cp := m
			foundOld = &cp
		}
	}
	if foundOld == nil || foundOld.Unread {
		t.Fatalf("窗口外历史未读邮件应同步为已读且保留在缓存中，实际=%+v", foundOld)
	}
	_, persisted, err := eng.MailDB().LoadAccountCache(acct.ID)
	if err != nil {
		t.Fatalf("LoadAccountCache failed: %v", err)
	}
	for _, m := range persisted {
		if m.ID == oldMsg.ID && m.Unread {
			t.Fatalf("SQLite 中的窗口外历史邮件也应已更新为已读")
		}
	}
}

// TestSyncAllSyncsActiveUnreadCustomFolders 验证 SyncAll 在同步 INBOX 之外，
// 会自动顺带同步存在本地未读邮件的自定义子文件夹，待全部已读后下一轮不再多余请求。
func TestSyncAllSyncsActiveUnreadCustomFolders(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-sub", Provider: ProviderIMAP, Email: "sub@example.com"}
	subUnread := Message{
		ID: "acct-sub:项目通知:20", RemoteID: "项目通知\x0020", AccountID: acct.ID,
		Subject: "sub-msg", Date: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC),
		Unread: true, FolderRole: RoleCustom, FolderIDs: []string{"项目通知"},
	}
	subReadRemote := subUnread
	subReadRemote.Unread = false

	prov := &multiFolderReadSyncProvider{
		msgsByFolder: map[string][]Message{
			"INBOX": {},
			"项目通知":  {subReadRemote},
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", Name: "收件箱", Role: RoleInbox},
		{ID: "项目通知", Name: "项目通知", Role: RoleCustom, Unread: 1},
	}
	eng.messages[acct.ID] = []Message{subUnread}
	eng.mu.Unlock()

	if _, err := eng.SyncAll(context.Background()); err != nil {
		t.Fatalf("first SyncAll failed: %v", err)
	}
	prov.mu.Lock()
	firstSynced := append([]string(nil), prov.syncedFolders...)
	prov.syncedFolders = nil
	prov.mu.Unlock()
	if !slices.Contains(firstSynced, "项目通知") {
		t.Fatalf("存在本地未读时 SyncAll 应顺带同步自定义目录「项目通知」，实际=%v", firstSynced)
	}
	for _, m := range eng.AllMessages() {
		if m.ID == subUnread.ID && m.Unread {
			t.Fatalf("自定义目录邮件应已同步为已读")
		}
	}

	// 第二轮同步时「项目通知」已无本地未读，不应再多余同步该子目录
	if _, err := eng.SyncAll(context.Background()); err != nil {
		t.Fatalf("second SyncAll failed: %v", err)
	}
	prov.mu.Lock()
	secondSynced := append([]string(nil), prov.syncedFolders...)
	prov.mu.Unlock()
	if slices.Contains(secondSynced, "项目通知") {
		t.Fatalf("自定义目录全部已读后下一轮 SyncAll 不应多余同步，实际=%v", secondSynced)
	}
}

// TestRealtimeInboxChangeEmitsDataChangedOnReadOnlyUpdate 验证当实时推送拉回的是他端标已读（无新未读邮件）时，
// 虽不触发新邮件弹窗，但仍会触发 onDataChanged 回调通知 UI 立即刷新列表。
func TestRealtimeInboxChangeEmitsDataChangedOnReadOnlyUpdate(t *testing.T) {
	prov := &readSyncTestProvider{unread: true}
	eng := newReadSyncTestEngine(t, prov)

	if _, err := eng.SyncAccount(context.Background(), "acct-read", SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}

	var newMailCount atomic.Int32
	var dataChangedCount atomic.Int32
	eng.SetOnNewMail(func(NewMailEvent) { newMailCount.Add(1) })
	eng.SetOnDataChanged(func() { dataChangedCount.Add(1) })

	// 模拟另一台设备将该邮件标为已读
	prov.mu.Lock()
	prov.unread = false
	prov.mu.Unlock()

	eng.handleRealtimeInboxChange(context.Background(), "acct-read")

	if newMailCount.Load() != 0 {
		t.Fatalf("纯已读变更不应触发新邮件提醒，实际=%d", newMailCount.Load())
	}
	if dataChangedCount.Load() != 1 {
		t.Fatalf("实时推送同步完成后应触发 1 次 onDataChanged 刷新 UI，实际=%d", dataChangedCount.Load())
	}
	if msgs := eng.AllMessages(); len(msgs) != 1 || msgs[0].Unread {
		t.Fatalf("引擎缓存应已更新为已读，实际=%+v", msgs)
	}
}

func TestCollectOlderUnreadUIDsAndApplyFetchedFlags(t *testing.T) {
	cached := map[uint32]Message{
		10: {ID: "a:INBOX:10", Unread: true, FolderIDs: []string{"INBOX"}},
		20: {ID: "a:INBOX:20", Unread: false, FolderIDs: []string{"INBOX"}},
		30: {ID: "a:INBOX:30", Unread: true, FolderIDs: []string{"INBOX"}},
		40: {ID: "a:INBOX:40", Unread: true, Deleted: true, FolderIDs: []string{"INBOX"}},
		50: {ID: "a:INBOX:50", Unread: true, FolderIDs: []string{"INBOX"}},
	}
	uids := collectOlderUnreadUIDs(cached, 50, 2)
	if !slices.Equal(uids, []imap.UID{30, 10}) {
		t.Fatalf("collectOlderUnreadUIDs = %v, want [30 10]", uids)
	}

	metas := []*imapclient.FetchMessageBuffer{
		{UID: 30, Flags: []imap.Flag{imap.FlagSeen, imap.FlagFlagged}},
		{UID: 10, Flags: []imap.Flag{}},
	}
	refreshed := applyFetchedFlagsToCached(metas, cached, "INBOX", RoleInbox)
	if refreshed[30].Unread || !refreshed[30].Starred {
		t.Fatalf("UID 30 应更新为已读且标星，实际=%+v", refreshed[30])
	}
	if !refreshed[10].Unread || refreshed[10].Starred {
		t.Fatalf("UID 10 应保持未读无星标，实际=%+v", refreshed[10])
	}
}

func TestHashUnseenUIDsOrderIndependent(t *testing.T) {
	h1 := hashUnseenUIDs([]imap.UID{101, 205, 88})
	h2 := hashUnseenUIDs([]imap.UID{88, 101, 205})
	h3 := hashUnseenUIDs([]imap.UID{88, 205})
	if h1 == 0 || h1 != h2 {
		t.Fatalf("相同未读集合无论顺序如何指纹应一致: h1=%d h2=%d", h1, h2)
	}
	if h1 == h3 {
		t.Fatalf("移除一个未读 UID 后指纹必须变化: h1=%d h3=%d", h1, h3)
	}
	if hashUnseenUIDs(nil) != 0 {
		t.Fatalf("空未读集合指纹应为 0")
	}
}
