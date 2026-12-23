package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

type fullSyncMockProvider struct {
	snoozeAndDraftMockProvider
	syncFn func(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error)
}

func (p *fullSyncMockProvider) Sync(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
	if p.syncFn != nil {
		return p.syncFn(ctx, opts)
	}
	return &mail.SyncResult{}, nil
}

// TestSyncAllCurrentFolderAsyncDispatchNotMisreportedAsCanceled 回归验证：
// 真实窗口中 m.dispatch 异步投递 UI 回调时，后台协程退出触发的 defer cancel()
// 会早于回调执行将 ctx.Err() 置为 context.Canceled；全量同步正常完成时不应误报“已停止同步”。
func TestSyncAllCurrentFolderAsyncDispatchNotMisreportedAsCanceled(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-full-sync",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮箱",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	if err := eng.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Total: 3},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders failed: %v", err)
	}

	var (
		syncCtxCh = make(chan context.Context, 4)
		now       = time.Now()
	)
	prov := &fullSyncMockProvider{
		syncFn: func(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
			syncCtxCh <- ctx
			msgs := make([]mail.Message, 0, 3)
			for i := 1; i <= 3; i++ {
				msgs = append(msgs, mail.Message{
					ID:         fmt.Sprintf("%s:INBOX:%d", acct.ID, i),
					RemoteID:   fmt.Sprintf("INBOX\x00%d", i),
					AccountID:  acct.ID,
					Provider:   mail.ProviderIMAP,
					Subject:    fmt.Sprintf("测试邮件 %d", i),
					Date:       now.Add(-time.Duration(i) * time.Minute),
					FolderRole: mail.RoleInbox,
					FolderIDs:  []string{"INBOX"},
				})
			}
			return &mail.SyncResult{
				Messages:      msgs,
				TotalMessages: 3,
				OldestSeq:     1,
				HasMore:       false,
				SyncedAt:      now,
			}, nil
		},
	}
	eng.SetProviderForTest(acct, prov)

	m := NewMailModel(eng, false)
	m.activeScope.Set(ScopeAccountFolder)
	m.activeAccountID.Set(acct.ID)
	m.activeFolderID.Set("INBOX")
	m.activeFolderTxt.Set("收件箱")

	// 模拟真实窗口的异步事件队列：只入队不立即执行，让后台协程先退出触发 defer cancel()
	uiQueue := make(chan func(), 64)
	m.dispatchFn = func(fn func()) {
		uiQueue <- fn
	}

	m.SyncAllCurrentFolder()

	var syncCtx context.Context
	select {
	case syncCtx = <-syncCtxCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待全量同步调用 Provider.Sync 超时")
	}

	// 等后台协程真正退出并执行完 defer cancel()，确保 ctx.Err() 此时已变成 context.Canceled
	select {
	case <-syncCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("等待后台全量同步协程退出超时")
	}
	if syncCtx.Err() != context.Canceled {
		t.Fatalf("期望后台协程退出后 ctx.Err() 为 context.Canceled，实际=%v", syncCtx.Err())
	}

	// 依次执行异步队列中积压的 UI 回调，直到全量同步状态复位
	deadline := time.After(3 * time.Second)
	for m.fullSyncActive.Peek() {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatal("等待 UI 队列消费全量同步结束回调超时")
		}
	}

	ev := m.toastSig.Peek()
	if ev.toast == nil {
		t.Fatal("全量同步完成后应弹出成功通知，实际为 nil")
	}
	wantTitle := "已同步「收件箱」全部 3 封邮件"
	if ev.toast.Title != wantTitle {
		t.Fatalf("通知文案错误：got=%q, want=%q", ev.toast.Title, wantTitle)
	}
	if got := m.listToolbarConfirmID.Peek(); got != "sync-all" {
		t.Fatalf("工具栏确认态错误：got=%q, want %q", got, "sync-all")
	}
}

// TestSyncAllCurrentFolderEmptyAndManualCancel 验证空目录完成提示与主动取消时的停止提示均不受异步派发影响。
func TestSyncAllCurrentFolderEmptyAndManualCancel(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-full-sync-cases",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮箱",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	if err := eng.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders failed: %v", err)
	}

	var mode string
	started := make(chan struct{}, 2)
	doneCtxCh := make(chan context.Context, 4)
	prov := &fullSyncMockProvider{
		syncFn: func(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
			doneCtxCh <- ctx
			if mode == "cancel" {
				started <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &mail.SyncResult{
				TotalMessages: 0,
				OldestSeq:     0,
				HasMore:       false,
				SyncedAt:      time.Now(),
			}, nil
		},
	}
	eng.SetProviderForTest(acct, prov)

	m := NewMailModel(eng, false)
	m.activeScope.Set(ScopeAccountFolder)
	m.activeAccountID.Set(acct.ID)
	m.activeFolderID.Set("INBOX")
	m.activeFolderTxt.Set("收件箱")

	uiQueue := make(chan func(), 64)
	m.dispatchFn = func(fn func()) {
		uiQueue <- fn
	}

	drainUntilIdle := func() {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for m.fullSyncActive.Peek() {
			select {
			case fn := <-uiQueue:
				fn()
			case <-deadline:
				t.Fatal("等待全量同步结束回调超时")
			}
		}
	}

	// 场景 1：空目录正常同步完成
	mode = "empty"
	m.SyncAllCurrentFolder()
	select {
	case c := <-doneCtxCh:
		<-c.Done()
	case <-time.After(3 * time.Second):
		t.Fatal("等待空目录同步协程退出超时")
	}
	drainUntilIdle()
	if got, want := m.toastSig.Peek().toast.Title, "「收件箱」暂无邮件"; got != want {
		t.Fatalf("空目录提示错误：got=%q, want=%q", got, want)
	}

	// 场景 2：用户主动点击停止
	mode = "cancel"
	m.SyncAllCurrentFolder()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("等待取消测试进入 Sync 超时")
	}
	m.CancelFullFolderSync()
	select {
	case c := <-doneCtxCh:
		<-c.Done()
	case <-time.After(3 * time.Second):
		t.Fatal("等待取消后同步协程退出超时")
	}
	drainUntilIdle()
	if got, want := m.toastSig.Peek().toast.Title, "已停止同步「收件箱」"; got != want {
		t.Fatalf("主动取消提示错误：got=%q, want=%q", got, want)
	}
}

// TestLoadMoreFooterShowsLoadedProgress 验证目录未拉到底时，列表底部按钮清晰展示「已加载 X / Y 封」且零信号违规。
func TestLoadMoreFooterShowsLoadedProgress(t *testing.T) {
	m := NewMailModel(nil, false)
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-p", Email: "p@example.com", Label: "中移", Provider: mail.ProviderIMAP},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-p": {
			{ID: "INBOX", AccountID: "acct-p", Name: "收件箱", Role: mail.RoleInbox, Total: 1723},
		},
	})
	m.messages.Set([]mail.Message{
		{ID: "m1", AccountID: "acct-p", Provider: mail.ProviderIMAP, Subject: "测试邮件", FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Date: time.Now()},
	})
	m.SelectAccountFolder("acct-p", "INBOX", "收件箱", mail.RoleInbox)
	m.folderHasMore.Set(true)
	m.folderLoadingMore.Set(false)
	m.folderLoadedCount.Set(785)
	m.folderTotalCount.Set(1723)

	tt := myui.NewTester(BuildAppView(m), 1360, 820)
	tt.SetScale(2)
	tt.Advance(200 * time.Millisecond)

	if !tt.HasText("加载更早邮件 · 已加载 785 / 1723 封") {
		t.Fatal("目录未拉到底时底部按钮应显示「加载更早邮件 · 已加载 785 / 1723 封」")
	}
	assertZeroSignalViolations(t, tt)
}
