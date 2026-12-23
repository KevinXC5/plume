package mail

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/KevinXC5/plume/internal/store"
)

func TestIsRetryableIMAPErrRejectsProtocolAndBusinessErrors(t *testing.T) {
	nonRetryable := []error{
		context.Canceled,
		context.DeadlineExceeded,
		ErrUIDExpungeUnsupported,
		ErrNoTrashFolder,
		ErrAttachmentTooLarge,
		&imap.Error{Type: imap.StatusResponseTypeNo, Text: "mailbox missing"},
		&imap.Error{Type: imap.StatusResponseTypeBad, Text: "syntax error"},
	}
	for _, err := range nonRetryable {
		if isRetryableIMAPErr(err) {
			t.Fatalf("非传输类错误不应触发重连重放: %v", err)
		}
	}
	if !isRetryableIMAPErr(io.EOF) {
		t.Fatal("传输层 EOF 应判定为可安全重连的只读重试错误")
	}
}

func TestMailDBInFlightPartsProtectedFromOrphanPrune(t *testing.T) {
	db, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	defer db.Close()

	hash := strings.Repeat("b2", 32)
	if err := db.writePartFile(hash, []byte("png-bytes")); err != nil {
		t.Fatalf("writePartFile failed: %v", err)
	}
	partPath := db.partFilePath(hash)

	// 在途保护期间，即使数据库中尚无 message_images 引用，孤儿清理也不得删除该文件
	db.pinInFlightPart(hash)
	db.mu.Lock()
	db.pruneOrphanPartsLocked([]string{hash})
	db.mu.Unlock()
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("受 inFlight 保护的内嵌图被并发孤儿清理误删: %v", err)
	}

	// 释放保护后再清理，无引用文件才被回收
	db.unpinInFlightParts([]string{hash})
	db.mu.Lock()
	db.pruneOrphanPartsLocked([]string{hash})
	db.mu.Unlock()
	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Fatalf("释放保护后孤儿内嵌图应被回收，实际 stat err=%v", err)
	}
}

type phase2StubProvider struct {
	mu           sync.Mutex
	syncFn       func(ctx context.Context, opts SyncOptions) (*SyncResult, error)
	fetchBodyFn  func(ctx context.Context, remoteID string) (ParsedBody, error)
	lastSyncOpts SyncOptions
}

func (p *phase2StubProvider) Type() ProviderType                                  { return ProviderIMAP }
func (p *phase2StubProvider) TestConnection(context.Context) error                { return nil }
func (p *phase2StubProvider) ListFolders(context.Context) ([]Folder, error)       { return nil, nil }
func (p *phase2StubProvider) SetRead(context.Context, string, bool) error         { return nil }
func (p *phase2StubProvider) SetStarred(context.Context, string, bool) error      { return nil }
func (p *phase2StubProvider) Archive(context.Context, string) error               { return nil }
func (p *phase2StubProvider) Unarchive(context.Context, string) error             { return nil }
func (p *phase2StubProvider) Move(context.Context, string, string) error          { return nil }
func (p *phase2StubProvider) Trash(context.Context, string) error                 { return nil }
func (p *phase2StubProvider) Untrash(context.Context, string) error               { return nil }
func (p *phase2StubProvider) PermanentDelete(context.Context, string) error       { return nil }
func (p *phase2StubProvider) Send(context.Context, SendRequest) (*Message, error) { return nil, nil }
func (p *phase2StubProvider) SaveDraft(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *phase2StubProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, errors.New("unsupported")
}
func (p *phase2StubProvider) Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
	p.mu.Lock()
	p.lastSyncOpts = opts
	fn := p.syncFn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts)
	}
	return &SyncResult{SyncedAt: time.Now()}, nil
}
func (p *phase2StubProvider) FetchMessageBody(ctx context.Context, remoteID string) (ParsedBody, error) {
	if p.fetchBodyFn != nil {
		return p.fetchBodyFn(ctx, remoteID)
	}
	return ParsedBody{}, nil
}

func TestUIDValidityChangeDoesNotReuseOldBody(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-uidv", Provider: ProviderIMAP, Email: "uidv@example.com"}
	prov := &phase2StubProvider{}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = []Folder{{ID: "INBOX", Name: "收件箱", Role: RoleInbox, UIDValidity: 100}}
	eng.folderUIDValidity[acct.ID+"\x00INBOX"] = 100
	eng.messages[acct.ID] = []Message{
		{
			ID:             acct.ID + ":INBOX\x001",
			RemoteID:       "INBOX\x001",
			AccountID:      acct.ID,
			Subject:        "旧邮件主题",
			BodyText:       "这是旧邮箱代际的私密正文",
			BodyFullLoaded: true,
			FolderIDs:      []string{"INBOX"},
			FolderRole:     RoleInbox,
			Date:           time.Now().Add(-time.Hour),
		},
	}
	eng.mu.Unlock()

	// 远端邮箱重建：UIDVALIDITY 从 100 变为 200，并复用了 UID=1
	prov.syncFn = func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
		if opts.OnUIDValidityChanged != nil {
			opts.OnUIDValidityChanged(200)
		}
		newMsg := Message{
			ID:            acct.ID + ":INBOX\x001",
			RemoteID:      "INBOX\x001",
			AccountID:     acct.ID,
			Subject:       "新邮件主题",
			BodyText:      "全新邮箱代际的正文内容",
			BodyTruncated: true,
			FolderIDs:     []string{"INBOX"},
			FolderRole:    RoleInbox,
			Date:          time.Now(),
		}
		if opts.OnBatch != nil {
			opts.OnBatch([]Message{newMsg})
		}
		return &SyncResult{
			Messages:      []Message{newMsg},
			TotalMessages: 1,
			OldestSeq:     1,
			OldestUID:     1,
			UIDValidity:   200,
			SyncedAt:      time.Now(),
		}, nil
	}

	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("SyncAccount failed: %v", err)
	}
	msgs := eng.AllMessages()
	if len(msgs) != 1 {
		t.Fatalf("期望 1 封邮件，实际 %d", len(msgs))
	}
	if msgs[0].BodyText != "" {
		t.Fatalf("落盘后内存 BodyText 应清空按需懒加载，实际=%q", msgs[0].BodyText)
	}
	loadedBody := eng.LoadMessageText(msgs[0])
	if strings.Contains(loadedBody, "旧邮箱代际") || loadedBody != "全新邮箱代际的正文内容" {
		t.Fatalf("UIDVALIDITY 变更后绝不能复用旧正文，实际 LoadMessageText=%q", loadedBody)
	}
}

func TestRemoveAccountPreventsInFlightSyncResurrection(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-rm", Provider: ProviderIMAP, Email: "rm@example.com"}
	inSync := make(chan struct{})
	proceed := make(chan struct{})
	prov := &phase2StubProvider{
		syncFn: func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
			close(inSync)
			<-proceed
			msg := Message{
				ID:         acct.ID + ":INBOX\x009",
				RemoteID:   "INBOX\x009",
				AccountID:  acct.ID,
				Subject:    "不应复活的邮件",
				FolderIDs:  []string{"INBOX"},
				FolderRole: RoleInbox,
				Date:       time.Now(),
			}
			if opts.OnBatch != nil {
				opts.OnBatch([]Message{msg})
			}
			return &SyncResult{Messages: []Message{msg}, SyncedAt: time.Now()}, nil
		},
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX"})
	}()

	<-inSync
	if err := eng.RemoveAccount(acct.ID); err != nil {
		t.Fatalf("RemoveAccount failed: %v", err)
	}
	close(proceed)
	<-done

	for _, m := range eng.AllMessages() {
		if m.AccountID == acct.ID {
			t.Fatalf("已删除账号的邮件在途同步后被复活: %+v", m)
		}
	}
}

func TestLoadOlderMessagesUsesStableBeforeUID(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-uidpage", Provider: ProviderIMAP, Email: "page@example.com"}
	prov := &phase2StubProvider{
		syncFn: func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
			return &SyncResult{
				Messages: []Message{{
					ID:         acct.ID + ":INBOX\x0080",
					RemoteID:   "INBOX\x0080",
					AccountID:  acct.ID,
					FolderIDs:  []string{"INBOX"},
					FolderRole: RoleInbox,
					Date:       time.Now().Add(-2 * time.Hour),
				}},
				TotalMessages: 200,
				OldestSeq:     50,
				OldestUID:     80,
				HasMore:       true,
				SyncedAt:      time.Now(),
			}, nil
		},
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folderPages[acct.ID+"\x00INBOX"] = FolderPageState{
		TotalMessages: 200,
		OldestSeq:     100,
		OldestUID:     120,
		HasMore:       true,
	}
	eng.mu.Unlock()

	if _, _, err := eng.LoadOlderMessages(context.Background(), acct.ID, "INBOX", 30, nil); err != nil {
		t.Fatalf("LoadOlderMessages failed: %v", err)
	}
	prov.mu.Lock()
	gotBeforeUID := prov.lastSyncOpts.BeforeUID
	gotBeforeSeq := prov.lastSyncOpts.BeforeSeq
	prov.mu.Unlock()
	if gotBeforeUID != 120 || gotBeforeSeq != 0 {
		t.Fatalf("有稳定 OldestUID 时应使用 BeforeUID=120 分页而非序列号，实际 BeforeUID=%d BeforeSeq=%d", gotBeforeUID, gotBeforeSeq)
	}
	page := eng.FolderPage(acct.ID, "INBOX")
	if page.OldestUID != 80 {
		t.Fatalf("翻页后 OldestUID 应前移至 80，实际 %d", page.OldestUID)
	}
}

func TestLoadOlderMessagesByUIDReachingEndPreventsSubsequentSyncRebound(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-uid-end", Provider: ProviderIMAP, Email: "end@example.com"}
	phase := "load_older"
	now := time.Now()
	prov := &phase2StubProvider{
		syncFn: func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
			if phase == "load_older" {
				// 模拟 BeforeUID 翻页到达最后一页：IMAPProvider 返回 OldestSeq=0、HasMore=false
				return &SyncResult{
					Messages: []Message{{
						ID:         acct.ID + ":INBOX\x0010",
						RemoteID:   "INBOX\x0010",
						AccountID:  acct.ID,
						FolderIDs:  []string{"INBOX"},
						FolderRole: RoleInbox,
						Date:       now.Add(-48 * time.Hour),
					}},
					TotalMessages: 142,
					OldestSeq:     0,
					OldestUID:     10,
					HasMore:       false,
					SyncedAt:      now,
				}, nil
			}
			// 模拟后续首屏常规同步，远端删了 1 封导致 TotalMessages 减少、OldestSeq 比初始 93 更小
			return &SyncResult{
				Messages: []Message{{
					ID:         acct.ID + ":INBOX\x00200",
					RemoteID:   "INBOX\x00200",
					AccountID:  acct.ID,
					FolderIDs:  []string{"INBOX"},
					FolderRole: RoleInbox,
					Date:       now,
				}},
				TotalMessages: 141,
				OldestSeq:     92,
				OldestUID:     150,
				HasMore:       true,
				SyncedAt:      now.Add(time.Minute),
			}, nil
		},
	}

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.messages[acct.ID] = []Message{
		{ID: acct.ID + ":INBOX\x00200", RemoteID: "INBOX\x00200", AccountID: acct.ID, FolderIDs: []string{"INBOX"}, FolderRole: RoleInbox, Date: now},
		{ID: acct.ID + ":INBOX:local-draft-1", RemoteID: localDraftPrefix + "1", AccountID: acct.ID, FolderIDs: []string{"INBOX"}, FolderRole: RoleDrafts, Date: now},
	}
	eng.folderPages[acct.ID+"\x00INBOX"] = FolderPageState{
		TotalMessages: 142,
		OldestSeq:     93,
		OldestUID:     50,
		HasMore:       true,
	}
	eng.mu.Unlock()

	_, hasMore, err := eng.LoadOlderMessages(context.Background(), acct.ID, "INBOX", 50, nil)
	if err != nil {
		t.Fatalf("LoadOlderMessages failed: %v", err)
	}
	if hasMore {
		t.Fatal("触底后 LoadOlderMessages 应返回 hasMore=false")
	}
	ps := eng.FolderPage(acct.ID, "INBOX")
	if ps.HasMore || ps.OldestSeq != 1 {
		t.Fatalf("BeforeUID 触底后应归 1 且 HasMore=false，实际 %+v", ps)
	}
	if ps.LoadedMessages != 2 {
		t.Fatalf("FolderPage.LoadedMessages 应统计非本地草稿缓存封数=2，实际 %d", ps.LoadedMessages)
	}

	// 紧接着触发一次常规首屏同步，已触底的目录不应因删信后 res.OldestSeq=92<93 把 HasMore 翻回 true
	phase = "periodic_refresh"
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX", MaxResults: 50}); err != nil {
		t.Fatalf("periodic SyncAccount failed: %v", err)
	}
	psAfter := eng.FolderPage(acct.ID, "INBOX")
	if psAfter.HasMore || psAfter.OldestSeq != 1 {
		t.Fatalf("触底后的目录在后续常规同步后不应回弹为 HasMore=true，实际 %+v", psAfter)
	}
}

func TestEnsureFullMessagePreservesConcurrentReadState(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-full", Provider: ProviderIMAP, Email: "full@example.com"}
	msgID := acct.ID + ":INBOX\x005"
	prov := &phase2StubProvider{
		fetchBodyFn: func(_ context.Context, _ string) (ParsedBody, error) {
			// 模拟拉取完整正文期间，用户已将该邮件标为已读并加星
			eng.mu.Lock()
			eng.messages[acct.ID][0].Unread = false
			eng.messages[acct.ID][0].Starred = true
			eng.mu.Unlock()
			return ParsedBody{Text: "完整补拉正文内容", HTML: "<p>完整补拉正文内容</p>"}, nil
		},
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.messages[acct.ID] = []Message{{
		ID:            msgID,
		RemoteID:      "INBOX\x005",
		AccountID:     acct.ID,
		Unread:        true,
		Starred:       false,
		BodyTruncated: true,
		FolderIDs:     []string{"INBOX"},
		FolderRole:    RoleInbox,
		Date:          time.Now(),
	}}
	eng.mu.Unlock()

	updated, ok, err := eng.EnsureFullMessage(context.Background(), acct.ID, msgID)
	if err != nil || !ok || updated == nil {
		t.Fatalf("EnsureFullMessage failed: ok=%v err=%v", ok, err)
	}
	if updated.Unread || !updated.Starred || !updated.BodyFullLoaded {
		t.Fatalf("EnsureFullMessage 回写不得覆盖并发已读/加星状态: Unread=%v Starred=%v Full=%v", updated.Unread, updated.Starred, updated.BodyFullLoaded)
	}
}

func TestSelectOlderUIDWindowSkipsCachedTailWithoutSkippingMiddleHoles(t *testing.T) {
	// 模拟真实收件箱：前部有云端搜索遗留的旧 UID（1..3），中间 4..10 未缓存，尾部 11..20 为重启前已连续缓存的历史邮件
	allUIDs := make([]imap.UID, 0, 20)
	for i := 1; i <= 20; i++ {
		allUIDs = append(allUIDs, imap.UID(i))
	}
	cached := map[uint32]Message{}
	for _, u := range []uint32{1, 2, 3, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20} {
		cached[u] = Message{ID: "cached"}
	}

	// 1. 首次分页（每页 4 封）：应跳过尾部 11..20，直接命中 7, 8, 9, 10，且 hasMore=true（4..6 仍未缓存）
	win1, oldest1, more1 := selectOlderUIDWindow(allUIDs, 4, cached, true)
	if len(win1) != 4 || win1[0] != 7 || win1[3] != 10 || oldest1 != 7 || !more1 {
		t.Fatalf("第一页应直达 7..10 且 hasMore=true，实际 win=%v oldest=%d more=%v", win1, oldest1, more1)
	}

	// 2. 下一页（< 7）：候选 1..6，4..6 未缓存、1..3 已缓存；每页 4 封取出 3..6，但 1..2 已全在缓存，应直接 hasMore=false 触底
	win2, oldest2, more2 := selectOlderUIDWindow(allUIDs[:6], 4, cached, true)
	if len(win2) != 4 || win2[0] != 3 || win2[3] != 6 || oldest2 != 3 || more2 {
		t.Fatalf("第二页拉完 4..6 后剩余 1..2 均已缓存，应直接 hasMore=false，实际 win=%v oldest=%d more=%v", win2, oldest2, more2)
	}

	// 3. 全部已缓存时应直接返回空窗口与 hasMore=false
	winAll, oldestAll, moreAll := selectOlderUIDWindow(allUIDs[:3], 4, cached, true)
	if len(winAll) != 0 || oldestAll != 1 || moreAll {
		t.Fatalf("全部已缓存时应直接触底，实际 win=%v oldest=%d more=%v", winAll, oldestAll, moreAll)
	}

	// 4. UIDVALIDITY 变更（canUseCache=false）不得跳过任何 UID
	winReset, oldestReset, moreReset := selectOlderUIDWindow(allUIDs, 4, cached, false)
	if len(winReset) != 4 || winReset[0] != 17 || winReset[3] != 20 || oldestReset != 17 || !moreReset {
		t.Fatalf("canUseCache=false 时应从尾部 17..20 重新拉取，实际 win=%v oldest=%d more=%v", winReset, oldestReset, moreReset)
	}
}
