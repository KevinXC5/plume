package mail

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

type stubSyncProvider struct {
	mu       sync.Mutex
	messages []Message
	emitBat  bool
}

func (p *stubSyncProvider) setMessages(msgs []Message) {
	p.mu.Lock()
	defer p.mu.Unlock()
	copied := make([]Message, len(msgs))
	copy(copied, msgs)
	p.messages = copied
}

func (p *stubSyncProvider) TestConnection(context.Context) error { return nil }

func (p *stubSyncProvider) Sync(_ context.Context, opts SyncOptions) (*SyncResult, error) {
	p.mu.Lock()
	msgs := make([]Message, len(p.messages))
	copy(msgs, p.messages)
	emitBat := p.emitBat
	p.mu.Unlock()

	// 模拟真实 IMAP 流式同步在 Sync 返回前先经 OnBatch 将新邮件写入本地缓存
	if emitBat && opts.OnBatch != nil && len(msgs) > 0 {
		opts.OnBatch(msgs)
	}
	return &SyncResult{
		Folders:       []Folder{{ID: "INBOX", Name: "收件箱", Role: RoleInbox}},
		Messages:      msgs,
		SyncedAt:      time.Now(),
		TotalMessages: uint32(len(msgs)),
		OldestSeq:     1,
		HasMore:       false,
	}, nil
}

func (p *stubSyncProvider) SetRead(context.Context, string, bool) error               { return nil }
func (p *stubSyncProvider) SetStarred(context.Context, string, bool) error            { return nil }
func (p *stubSyncProvider) Archive(context.Context, string) error                     { return nil }
func (p *stubSyncProvider) Unarchive(context.Context, string) error                   { return nil }
func (p *stubSyncProvider) Trash(context.Context, string) error                       { return nil }
func (p *stubSyncProvider) Untrash(context.Context, string) error                     { return nil }
func (p *stubSyncProvider) Send(context.Context, SendRequest) (*Message, error)       { return nil, nil }
func (p *stubSyncProvider) SaveDraft(context.Context, SendRequest) (*Message, error)  { return nil, nil }
func (p *stubSyncProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

func newTestNotifyEngine(t *testing.T, initial []Message) (*Engine, *stubSyncProvider, AccountConfig) {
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
		ID:       "acct-test-1",
		Provider: ProviderIMAP,
		Email:    "tester@example.com",
		Label:    "测试邮箱",
	}
	prov := &stubSyncProvider{emitBat: true}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	if len(initial) > 0 {
		eng.messages[acct.ID] = append([]Message(nil), initial...)
	}
	eng.mu.Unlock()
	return eng, prov, acct
}

func TestSyncAllTriggersNewMailAndDeduplicatesWithRealtimePush(t *testing.T) {
	now := time.Now()
	existing := Message{
		ID:        "m-old",
		AccountID: "acct-test-1",
		RemoteID:  "INBOX 100",
		FolderIDs: []string{"INBOX"},
		FromName:  "Alice",
		Subject:   "Old mail",
		Date:      now.Add(-10 * time.Minute),
		Unread:    true,
	}
	eng, prov, acct := newTestNotifyEngine(t, []Message{existing})

	var (
		mu     sync.Mutex
		events []NewMailEvent
	)
	eng.SetOnNewMail(func(ev NewMailEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	newUnread := Message{
		ID:        "m-new-unread",
		AccountID: acct.ID,
		RemoteID:  "INBOX 101",
		FolderIDs: []string{"INBOX"},
		FromName:  "Bob",
		Subject:   "New arrival",
		Date:      now.Add(-1 * time.Minute),
		Unread:    true,
	}
	newRead := Message{
		ID:        "m-new-read",
		AccountID: acct.ID,
		RemoteID:  "INBOX 102",
		FolderIDs: []string{"INBOX"},
		FromName:  "Carol",
		Subject:   "Already read elsewhere",
		Date:      now,
		Unread:    false,
	}
	prov.setMessages([]Message{newRead, newUnread, existing})

	// 1. 后台定时同步 SyncAll 拉回新邮件（即使流式 OnBatch 先写入缓存），应立即触发一次通知
	if synced, err := eng.SyncAll(context.Background()); err != nil || synced != 1 {
		t.Fatalf("SyncAll() = (%d, %v), want (1, nil)", synced, err)
	}
	mu.Lock()
	if len(events) != 1 {
		mu.Unlock()
		t.Fatalf("got %d events after SyncAll, want 1", len(events))
	}
	if len(events[0].Messages) != 1 || events[0].Messages[0].RemoteID != "INBOX 101" {
		mu.Unlock()
		t.Fatalf("unexpected notified messages: %+v", events[0].Messages)
	}
	mu.Unlock()

	// 2. 紧接着 IDLE / NOOP 推送补拉同一批邮件，去重机制应保证绝不重复通知
	eng.handleRealtimeInboxChange(context.Background(), acct.ID)
	mu.Lock()
	gotCount := len(events)
	mu.Unlock()
	if gotCount != 1 {
		t.Fatalf("got %d events after duplicate realtime sync, want 1", gotCount)
	}
}

func TestSyncAccountColdStartAndWindowExpansionGuards(t *testing.T) {
	now := time.Now()
	eng, prov, acct := newTestNotifyEngine(t, nil)

	var (
		mu     sync.Mutex
		events []NewMailEvent
	)
	eng.SetOnNewMail(func(ev NewMailEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	// 冷启动：远端包含 1 封 2 小时前的历史未读和 1 封 3 分钟前的新未读，仅应提醒最近 15 分钟内的新未读
	oldCold := Message{
		ID:        "m-cold-old",
		AccountID: acct.ID,
		RemoteID:  "INBOX 200",
		FolderIDs: []string{"INBOX"},
		Date:      now.Add(-2 * time.Hour),
		Unread:    true,
	}
	recentCold := Message{
		ID:        "m-cold-recent",
		AccountID: acct.ID,
		RemoteID:  "INBOX 201",
		FolderIDs: []string{"INBOX"},
		Date:      now.Add(-3 * time.Minute),
		Unread:    true,
	}
	prov.setMessages([]Message{recentCold, oldCold})

	if _, err := eng.SyncAll(context.Background()); err != nil {
		t.Fatalf("cold SyncAll failed: %v", err)
	}
	mu.Lock()
	if len(events) != 1 || len(events[0].Messages) != 1 || events[0].Messages[0].RemoteID != "INBOX 201" {
		mu.Unlock()
		t.Fatalf("cold start notified unexpected messages: %+v", events)
	}
	mu.Unlock()

	// 已有缓存后：模拟调大同步封数拉回 3 天前的老未读（应被过滤）+ 1 封带 20 分钟投递延迟的新邮件（应正常通知）
	expandedAncient := Message{
		ID:        "m-ancient",
		AccountID: acct.ID,
		RemoteID:  "INBOX 150",
		FolderIDs: []string{"INBOX"},
		Date:      now.Add(-72 * time.Hour),
		Unread:    true,
	}
	delayedNew := Message{
		ID:        "m-delayed-new",
		AccountID: acct.ID,
		RemoteID:  "INBOX 202",
		FolderIDs: []string{"INBOX"},
		Date:      now.Add(-20 * time.Minute),
		Unread:    true,
	}
	prov.setMessages([]Message{recentCold, delayedNew, oldCold, expandedAncient})

	if _, err := eng.SyncAll(context.Background()); err != nil {
		t.Fatalf("second SyncAll failed: %v", err)
	}
	mu.Lock()
	if len(events) != 2 || len(events[1].Messages) != 1 || events[1].Messages[0].RemoteID != "INBOX 202" {
		mu.Unlock()
		t.Fatalf("window expansion guard unexpected events: %+v", events)
	}
	mu.Unlock()
}

func TestSyncAccountIgnoresNonInboxPaginationAndSearch(t *testing.T) {
	now := time.Now()
	eng, prov, acct := newTestNotifyEngine(t, nil)

	var (
		mu     sync.Mutex
		events []NewMailEvent
	)
	eng.SetOnNewMail(func(ev NewMailEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	prov.setMessages([]Message{{
		ID:        "m-non-inbox",
		AccountID: acct.ID,
		RemoteID:  "Sent 1",
		FolderIDs: []string{"Sent"},
		Date:      now,
		Unread:    true,
	}})

	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "Sent"}); err != nil {
		t.Fatalf("SyncAccount Sent failed: %v", err)
	}
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX", BeforeSeq: 50}); err != nil {
		t.Fatalf("SyncAccount BeforeSeq failed: %v", err)
	}
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX", Query: "test"}); err != nil {
		t.Fatalf("SyncAccount Query failed: %v", err)
	}

	mu.Lock()
	got := len(events)
	mu.Unlock()
	if got != 0 {
		t.Fatalf("expected 0 events for non-inbox/pagination/search syncs, got %d", got)
	}
}

func TestSearchAccountStreamIncrementalCallbackAndDedupe(t *testing.T) {
	now := time.Now()
	eng, prov, acct := newTestNotifyEngine(t, nil)
	eng.mu.Lock()
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox},
		{ID: "Sent", AccountID: acct.ID, Name: "已发送", Role: RoleSent},
		{ID: "Archive", AccountID: acct.ID, Name: "归档", Role: RoleArchive},
	}
	eng.mu.Unlock()

	prov.setMessages([]Message{
		{
			ID:        acct.ID + ":INBOX:101",
			AccountID: acct.ID,
			RemoteID:  "INBOX\x00101",
			Subject:   "郭涛项目进展",
			Date:      now,
			FolderIDs: []string{"INBOX"},
		},
		{
			ID:        acct.ID + ":INBOX:102",
			AccountID: acct.ID,
			RemoteID:  "INBOX\x00102",
			Subject:   "郭涛会议纪要",
			Date:      now.Add(-time.Minute),
			FolderIDs: []string{"INBOX"},
		},
	})

	var streamed []string
	res, err := eng.SearchAccountStream(context.Background(), acct.ID, "", "郭涛", 2, func(batch []Message) {
		for _, m := range batch {
			streamed = append(streamed, m.ID)
		}
	})
	if err != nil {
		t.Fatalf("SearchAccountStream failed: %v", err)
	}
	if len(res) != 2 || len(streamed) != 2 {
		t.Fatalf("应流式回调并去重返回 2 封邮件，实际 res=%d streamed=%d", len(res), len(streamed))
	}
	// 验证命中结果已实时合入引擎缓存
	if len(eng.AllMessages()) < 2 {
		t.Fatalf("搜索命中的邮件应已写入引擎缓存，实际=%d", len(eng.AllMessages()))
	}
}

func TestSyncRoleStreamConcurrentPartialSuccess(t *testing.T) {
	now := time.Now()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	fastAcct := AccountConfig{ID: "acct-fast", Provider: ProviderIMAP, Email: "fast@example.com", Label: "中移"}
	slowAcct := AccountConfig{ID: "acct-slow", Provider: ProviderGmail, Email: "slow@gmail.com", Label: "Gmail"}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	t.Cleanup(eng.Close)

	fastProv := &stubSyncProvider{
		emitBat: true,
		messages: []Message{{
			ID:        "acct-fast:Trash:1",
			AccountID: fastAcct.ID,
			RemoteID:  "Trash\x001",
			Subject:   "中移已删除邮件",
			Deleted:   true,
			FolderIDs: []string{"Trash"},
			Date:      now,
		}},
	}
	slowProv := &blockingErrorProvider{err: context.DeadlineExceeded}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{fastAcct, slowAcct}
	eng.providers[fastAcct.ID] = fastProv
	eng.providers[slowAcct.ID] = slowProv
	eng.folders[fastAcct.ID] = []Folder{{ID: "Trash", AccountID: fastAcct.ID, Name: "已删除", Role: RoleTrash}}
	eng.folders[slowAcct.ID] = []Folder{{ID: "[Gmail]/Trash", AccountID: slowAcct.ID, Name: "已删除", Role: RoleTrash}}
	eng.mu.Unlock()

	var batchCalls int
	var mu sync.Mutex
	n, firstErr := eng.SyncRoleStream(context.Background(), nil, RoleTrash, 30, func() {
		mu.Lock()
		batchCalls++
		mu.Unlock()
	})
	if n != 1 {
		t.Fatalf("快账号应成功同步 1 个，实际 n=%d", n)
	}
	if firstErr == nil {
		t.Fatal("慢账号超时错误应保留返回")
	}
	mu.Lock()
	gotBatches := batchCalls
	mu.Unlock()
	if gotBatches == 0 {
		t.Fatal("快账号首批结果应立即触发流式 onBatch 回调")
	}
	if len(eng.AllMessages()) != 1 || eng.AllMessages()[0].Subject != "中移已删除邮件" {
		t.Fatalf("快账号已删除邮件应已落入缓存可立即显示，实际=%+v", eng.AllMessages())
	}
}

type blockingErrorProvider struct {
	stubSyncProvider
	err error
}

func (b *blockingErrorProvider) Sync(_ context.Context, _ SyncOptions) (*SyncResult, error) {
	time.Sleep(40 * time.Millisecond)
	return nil, b.err
}
