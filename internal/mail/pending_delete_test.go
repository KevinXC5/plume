package mail

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

type pendingDeleteStubProvider struct {
	phase2StubProvider
	trashBatchFn func(ctx context.Context, remoteIDs []string, onChunkDone func([]string)) error
	permBatchFn  func(ctx context.Context, remoteIDs []string, onChunkDone func([]string)) error
}

func (p *pendingDeleteStubProvider) TrashBatch(ctx context.Context, remoteIDs []string, onChunkDone func([]string)) error {
	if p.trashBatchFn != nil {
		return p.trashBatchFn(ctx, remoteIDs, onChunkDone)
	}
	if onChunkDone != nil {
		onChunkDone(remoteIDs)
	}
	return nil
}
func (p *pendingDeleteStubProvider) PermanentDeleteBatch(ctx context.Context, remoteIDs []string, onChunkDone func([]string)) error {
	if p.permBatchFn != nil {
		return p.permBatchFn(ctx, remoteIDs, onChunkDone)
	}
	if onChunkDone != nil {
		onChunkDone(remoteIDs)
	}
	return nil
}

// TestPendingDeletePreventsReappearDuringInFlightAndStaleSync 验证：
// 1. 多选移至废纸篓在云端执行期间，AllMessages/FoldersFor 与并发 SyncAccount 绝不会把待删邮件闪回原目录；
// 2. 在删除完成前就已发起、删除完成后才返回的滞后 SyncAccount，同样无法把刚删掉的邮件写回原目录；
// 3. 彻底删除部分失败时，仅真正失败的邮件会在清理保护后恢复，成功项继续保持移除。
func TestPendingDeletePreventsReappearDuringInFlightAndStaleSync(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{ID: "acct-del-race", Provider: ProviderIMAP, Email: "del@example.com"}
	now := time.Now()
	m1 := Message{ID: acct.ID + ":INBOX:1", RemoteID: "INBOX\x001", AccountID: acct.ID, Provider: ProviderIMAP, Subject: "邮件1", Date: now, Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"}}
	m2 := Message{ID: acct.ID + ":INBOX:2", RemoteID: "INBOX\x002", AccountID: acct.ID, Provider: ProviderIMAP, Subject: "邮件2", Date: now.Add(-time.Minute), Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"}}
	m3 := Message{ID: acct.ID + ":INBOX:3", RemoteID: "INBOX\x003", AccountID: acct.ID, Provider: ProviderIMAP, Subject: "保留邮件3", Date: now.Add(-2 * time.Minute), Unread: false, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"}}

	trashEntered := make(chan struct{})
	trashRelease := make(chan struct{})
	var staleSyncOnce sync.Once
	staleSyncEntered := make(chan struct{})
	staleSyncRelease := make(chan struct{})

	prov := &pendingDeleteStubProvider{
		phase2StubProvider: phase2StubProvider{
			syncFn: func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
				// 模拟云端仍返回删前旧快照（含 m1、m2、m3）
				firstCall := false
				staleSyncOnce.Do(func() {
					firstCall = true
					close(staleSyncEntered)
				})
				if firstCall {
					<-staleSyncRelease
				}
				return &SyncResult{
					Messages:      []Message{m1, m2, m3},
					TotalMessages: 3,
					OldestSeq:     1,
					HasMore:       false,
					SyncedAt:      time.Now(),
				}, nil
			},
		},
		trashBatchFn: func(_ context.Context, remoteIDs []string, onChunkDone func([]string)) error {
			close(trashEntered)
			<-trashRelease
			onChunkDone(remoteIDs)
			return nil
		},
	}

	eng.SetProviderForTest(acct, prov)
	eng.mu.Lock()
	eng.folders[acct.ID] = []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox, Unread: 2, Total: 3},
		{ID: "Trash", AccountID: acct.ID, Name: "已删除", Role: RoleTrash, Unread: 0, Total: 0},
	}
	eng.messages[acct.ID] = []Message{m1, m2, m3}
	eng.mu.Unlock()

	// 先启动一个“删除前发起”的滞后 SyncAccount，卡在网络返回前
	staleDone := make(chan error, 1)
	go func() {
		_, serr := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "INBOX", MaxResults: 50})
		staleDone <- serr
	}()
	<-staleSyncEntered

	// 同步登记在途移至废纸篓，并在后台执行 TrashMessagesBatch
	targets := []Message{m1, m2}
	uiSeq := eng.BeginPendingTrash(targets)
	trashDone := make(chan struct{})
	go func() {
		defer close(trashDone)
		eng.TrashMessagesBatch(context.Background(), targets, nil)
		eng.EndPendingDeletes(targets, uiSeq)
	}()
	<-trashEntered

	// 场景 1：TrashBatch 在途期间，AllMessages 与 FoldersFor 不得把 m1/m2 闪回 INBOX
	snap := eng.AllMessages()
	for _, msg := range snap {
		if (msg.ID == m1.ID || msg.ID == m2.ID) && slices.Contains(msg.FolderIDs, "INBOX") {
			t.Fatalf("在途移至废纸篓期间，%s 不应闪回 INBOX: %+v", msg.ID, msg)
		}
	}
	for _, f := range eng.FoldersFor(acct.ID) {
		if f.ID == "INBOX" && f.Unread != 0 {
			t.Fatalf("在途移至废纸篓期间，INBOX 未读数不应闪回，期望 0 实际 %d", f.Unread)
		}
	}

	// 放行 TrashBatch 完成，再放行之前发起的滞后 SyncAccount
	close(trashRelease)
	<-trashDone
	close(staleSyncRelease)
	if serr := <-staleDone; serr != nil {
		t.Fatalf("stale SyncAccount failed: %v", serr)
	}

	// 场景 2：滞后 SyncAccount 返回的旧快照不得把已移至废纸篓的 m1/m2 写回 INBOX
	for _, msg := range eng.AllMessages() {
		if (msg.ID == m1.ID || msg.ID == m2.ID) && slices.Contains(msg.FolderIDs, "INBOX") {
			t.Fatalf("滞后同步不得把已移至废纸篓的 %s 写回 INBOX: %+v", msg.ID, msg)
		}
	}

	// 场景 3：多选彻底删除部分失败时（m1 成功、m2 失败），在途期间两者都隐藏；结束后仅 m2 恢复
	p1 := Message{ID: acct.ID + ":Trash:11", RemoteID: "Trash\x0011", AccountID: acct.ID, Provider: ProviderIMAP, Subject: "废纸篓1", Date: now, Deleted: true, FolderRole: RoleTrash, FolderIDs: []string{"Trash"}}
	p2 := Message{ID: acct.ID + ":Trash:12", RemoteID: "Trash\x0012", AccountID: acct.ID, Provider: ProviderIMAP, Subject: "废纸篓2", Date: now.Add(-time.Minute), Deleted: true, FolderRole: RoleTrash, FolderIDs: []string{"Trash"}}
	eng.mu.Lock()
	eng.messages[acct.ID] = []Message{p1, p2, m3}
	eng.mu.Unlock()

	permEntered := make(chan struct{})
	permRelease := make(chan struct{})
	prov.permBatchFn = func(_ context.Context, remoteIDs []string, onChunkDone func([]string)) error {
		close(permEntered)
		<-permRelease
		onChunkDone([]string{p1.RemoteID})
		return errors.New("mock partial expunge error")
	}

	permTargets := []Message{p1, p2}
	permSeq := eng.BeginPendingPermanentDelete(permTargets)
	permDone := make(chan int, 1)
	go func() {
		_, failed := eng.PermanentDeleteMessagesBatch(context.Background(), permTargets, nil)
		eng.EndPendingDeletes(permTargets, permSeq)
		permDone <- failed
	}()
	<-permEntered

	// 在途期间 p1/p2 均应隐藏
	for _, msg := range eng.AllMessages() {
		if msg.ID == p1.ID || msg.ID == p2.ID {
			t.Fatalf("在途彻底删除期间 %s 不应闪回", msg.ID)
		}
	}

	close(permRelease)
	if failed := <-permDone; failed != 1 {
		t.Fatalf("期望部分失败数=1，实际=%d", failed)
	}
	var hasP1, hasP2 bool
	for _, msg := range eng.AllMessages() {
		if msg.ID == p1.ID {
			hasP1 = true
		}
		if msg.ID == p2.ID {
			hasP2 = true
		}
	}
	if hasP1 || !hasP2 {
		t.Fatalf("部分彻底删除结束后期望 p1 已删、p2 恢复，实际 hasP1=%v hasP2=%v", hasP1, hasP2)
	}
}
