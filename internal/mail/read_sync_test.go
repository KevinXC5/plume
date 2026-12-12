package mail

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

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
