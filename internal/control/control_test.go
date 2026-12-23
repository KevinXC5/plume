package control

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

type fakeProvider struct {
	folders []mail.Folder
	msgs    map[string][]mail.Message
}

func newFakeProvider(acctID string) *fakeProvider {
	now := time.Now().Truncate(time.Second)
	return &fakeProvider{
		folders: []mail.Folder{
			{ID: "INBOX", AccountID: acctID, Name: "收件箱", Role: mail.RoleInbox, Unread: 2, Total: 2},
			{ID: "Finance", AccountID: acctID, Name: "财务账单", Role: mail.RoleCustom, Unread: 0, Total: 0},
			{ID: "Archive", AccountID: acctID, Name: "归档", Role: mail.RoleArchive, Unread: 0, Total: 0},
			{ID: "Trash", AccountID: acctID, Name: "废纸篓", Role: mail.RoleTrash, Unread: 0, Total: 0},
		},
		msgs: map[string][]mail.Message{
			"INBOX": {
				{
					ID:         acctID + ":INBOX#101",
					RemoteID:   "INBOX#101",
					AccountID:  acctID,
					FromName:   "财务系统",
					FromEmail:  "billing@acme.example",
					To:         []string{"me@acme.example"},
					Subject:    "3 月云服务账单通知",
					Snippet:    "本期账单金额 ¥128.00",
					BodyText:   "您好，本期账单金额 ¥128.00，请核对明细。",
					Date:       now.Add(-1 * time.Hour),
					Unread:     true,
					FolderRole: mail.RoleInbox,
					FolderIDs:  []string{"INBOX"},
				},
				{
					ID:         acctID + ":INBOX#102",
					RemoteID:   "INBOX#102",
					AccountID:  acctID,
					FromName:   "研发周报",
					FromEmail:  "team@acme.example",
					To:         []string{"me@acme.example"},
					Subject:    "本周迭代进展同步",
					Snippet:    "CLI 与控制服务已完成联调",
					BodyText:   "本周主要完成了 Plume CLI 与控制服务模块。",
					Date:       now.Add(-2 * time.Hour),
					Unread:     true,
					FolderRole: mail.RoleInbox,
					FolderIDs:  []string{"INBOX"},
				},
			},
		},
	}
}

func (f *fakeProvider) Type() mail.ProviderType { return mail.ProviderIMAP }
func (f *fakeProvider) TestConnection(context.Context) error { return nil }
func (f *fakeProvider) FetchFolders(context.Context) ([]mail.Folder, error) {
	out := make([]mail.Folder, len(f.folders))
	copy(out, f.folders)
	return out, nil
}
func (f *fakeProvider) Sync(_ context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
	box := opts.FolderID
	if box == "" {
		box = "INBOX"
	}
	list := f.msgs[box]
	cp := make([]mail.Message, len(list))
	copy(cp, list)
	return &mail.SyncResult{
		Folders:       f.folders,
		Messages:      cp,
		TotalMessages: uint32(len(cp)),
		OldestSeq:     1,
		HasMore:       false,
	}, nil
}
func (f *fakeProvider) SetRead(context.Context, string, bool) error     { return nil }
func (f *fakeProvider) SetStarred(context.Context, string, bool) error  { return nil }
func (f *fakeProvider) Archive(context.Context, string) error           { return nil }
func (f *fakeProvider) Unarchive(context.Context, string) error         { return nil }
func (f *fakeProvider) Trash(context.Context, string) error             { return nil }
func (f *fakeProvider) Untrash(context.Context, string) error           { return nil }
func (f *fakeProvider) Send(context.Context, mail.SendRequest) (*mail.Message, error) {
	return nil, nil
}
func (f *fakeProvider) SaveDraft(context.Context, mail.SendRequest) (*mail.Message, error) {
	return nil, nil
}
func (f *fakeProvider) DeleteDraft(context.Context, string) error { return nil }
func (f *fakeProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}
func (f *fakeProvider) FetchFullMessage(context.Context, string) (*mail.Message, error) {
	return nil, nil
}
func (f *fakeProvider) CreateFolder(_ context.Context, name string) (mail.Folder, []mail.Folder, error) {
	nf := mail.Folder{ID: name, AccountID: f.folders[0].AccountID, Name: name, Role: mail.RoleCustom}
	f.folders = append(f.folders, nf)
	cp := make([]mail.Folder, len(f.folders))
	copy(cp, f.folders)
	return nf, cp, nil
}
func (f *fakeProvider) RenameFolder(_ context.Context, oldID, newName string) (mail.Folder, []mail.Folder, error) {
	var renamed mail.Folder
	for i := range f.folders {
		if f.folders[i].ID == oldID {
			f.folders[i].ID = newName
			f.folders[i].Name = newName
			renamed = f.folders[i]
			break
		}
	}
	cp := make([]mail.Folder, len(f.folders))
	copy(cp, f.folders)
	return renamed, cp, nil
}
func (f *fakeProvider) DeleteFolder(_ context.Context, folderID string) ([]mail.Folder, error) {
	cp := make([]mail.Folder, len(f.folders))
	copy(cp, f.folders)
	return cp, nil
}
func (f *fakeProvider) MoveBatch(_ context.Context, remoteIDs []string, destBox string) ([]string, error) {
	return remoteIDs, nil
}
func (f *fakeProvider) Close() error { return nil }

func setupTestEngine(t *testing.T) (*mail.Engine, *store.Store, mail.AccountConfig) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })

	acct := mail.AccountConfig{
		ID:          "acc-work",
		Provider:    mail.ProviderIMAP,
		Email:       "me@acme.example",
		DisplayName: "Work",
		Label:       "工作",
	}
	prov := newFakeProvider(acct.ID)
	eng.SetProviderForTest(acct, prov)
	if _, err := eng.SyncAccount(context.Background(), acct.ID, mail.SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}
	return eng, st, acct
}

func TestServerModesAuthAndOrganizeFlow(t *testing.T) {
	eng, st, acct := setupTestEngine(t)
	rtPath := filepath.Join(st.RootDir(), "plume.run.json")

	// 1. 默认 off 不应启动
	if _, err := StartServer(eng, ServerOptions{RuntimePath: rtPath, Mode: store.CLIAccessOff}); err == nil {
		t.Fatalf("expected error when starting with mode=off")
	}

	// 2. 以 readonly 启动
	changedCount := 0
	srv, err := StartServer(eng, ServerOptions{
		RuntimePath:   rtPath,
		Mode:          store.CLIAccessReadOnly,
		OnDataChanged: func() { changedCount++ },
	})
	if err != nil {
		t.Fatalf("StartServer failed: %v", err)
	}
	defer srv.Close()

	// 未携带合法 Bearer Token 应返回 401
	req, _ := http.NewRequest(http.MethodGet, "http://"+srv.Addr()+"/v1/status", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 正常发现客户端
	cli, err := Discover(rtPath, "")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	ctx := context.Background()

	// 只读接口均可用
	status, err := cli.Status(ctx)
	if err != nil || status.Mode != store.CLIAccessReadOnly || status.AccountCount != 1 {
		t.Fatalf("unexpected status: %+v err=%v", status, err)
	}
	accts, err := cli.Accounts(ctx)
	if err != nil || len(accts) != 1 || accts[0].Email != acct.Email {
		t.Fatalf("unexpected accounts: %+v err=%v", accts, err)
	}
	folders, err := cli.Folders(ctx, acct.Email)
	if err != nil || len(folders) < 2 {
		t.Fatalf("unexpected folders: %+v err=%v", folders, err)
	}
	listResp, err := cli.ListMessages(ctx, ListMessagesQuery{Account: acct.Email, Folder: "INBOX"})
	if err != nil || listResp.Total != 2 {
		t.Fatalf("unexpected list: %+v err=%v", listResp, err)
	}
	searchResp, err := cli.SearchMessages(ctx, SearchMessagesQuery{Query: "账单", Account: acct.Email})
	if err != nil || searchResp.Total != 1 {
		t.Fatalf("unexpected search: %+v err=%v", searchResp, err)
	}
	detail, err := cli.ShowMessage(ctx, listResp.Messages[0].ID, 20, false)
	if err != nil || !detail.Truncated || detail.BodyChars <= 20 {
		t.Fatalf("unexpected detail: %+v err=%v", detail, err)
	}

	// 全量同步在 readonly 下也应放行
	syncResp, err := cli.Sync(ctx, SyncRequest{Account: acct.Email, All: true})
	if err != nil || syncResp.Mode != "full" || syncResp.FoldersSynced != 1 {
		t.Fatalf("unexpected sync --all: %+v err=%v", syncResp, err)
	}

	// readonly 模式下写操作必须被 403 拒绝
	if _, err := cli.MoveMessages(ctx, MoveMessagesRequest{
		Account:  acct.Email,
		ToFolder: "财务账单",
		IDs:      []string{listResp.Messages[0].ID},
	}); err == nil || !strings.Contains(err.Error(), "仅读取与同步") {
		t.Fatalf("expected readonly forbidden error, got %v", err)
	}

	// 3. 热切换为 organize 模式后，写操作、dry-run 与规则均可用
	if err := srv.SetMode(store.CLIAccessOrganize); err != nil {
		t.Fatalf("SetMode failed: %v", err)
	}
	dryRes, err := cli.MoveMessages(ctx, MoveMessagesRequest{
		Account:  acct.Email,
		ToFolder: "财务账单",
		IDs:      []string{acct.ID + ":INBOX#101"},
		DryRun:   true,
	})
	if err != nil || !dryRes.DryRun || len(dryRes.Preview) != 1 {
		t.Fatalf("unexpected dry-run move: %+v err=%v", dryRes, err)
	}

	moveRes, err := cli.MoveMessages(ctx, MoveMessagesRequest{
		Account:  acct.Email,
		ToFolder: "财务账单",
		IDs:      []string{acct.ID + ":INBOX#101"},
	})
	if err != nil || moveRes.Succeeded != 1 {
		t.Fatalf("unexpected move: %+v err=%v", moveRes, err)
	}

	createdFolder, err := cli.CreateFolder(ctx, CreateFolderRequest{Account: acct.Email, Name: "AI整理"})
	if err != nil || createdFolder.Name != "AI整理" {
		t.Fatalf("CreateFolder failed: %+v err=%v", createdFolder, err)
	}
	renamedFolder, err := cli.RenameFolder(ctx, RenameFolderRequest{Account: acct.Email, Folder: "AI整理", NewName: "AI已分类"})
	if err != nil || renamedFolder.Name != "AI已分类" {
		t.Fatalf("RenameFolder failed: %+v err=%v", renamedFolder, err)
	}
	readTrue := true
	starTrue := true
	markRes, err := cli.MarkMessages(ctx, MarkMessagesRequest{
		IDs:     []string{acct.ID + ":INBOX#102"},
		Read:    &readTrue,
		Starred: &starTrue,
	})
	if err != nil || markRes.Succeeded != 1 {
		t.Fatalf("MarkMessages failed: %+v err=%v", markRes, err)
	}
	trashRes, err := cli.TrashMessages(ctx, TrashMessagesRequest{IDs: []string{acct.ID + ":INBOX#102"}})
	if err != nil || trashRes.Succeeded != 1 {
		t.Fatalf("TrashMessages failed: %+v err=%v", trashRes, err)
	}
	restoreRes, err := cli.RestoreMessages(ctx, RestoreMessagesRequest{IDs: []string{acct.ID + ":INBOX#102"}})
	if err != nil || restoreRes.Succeeded != 1 {
		t.Fatalf("RestoreMessages failed: %+v err=%v", restoreRes, err)
	}

	ruleRes, err := cli.AddRule(ctx, AddRuleRequest{
		Account:      acct.Email,
		MatchType:    "sender",
		MatchValue:   "billing@acme.example",
		TargetFolder: "财务账单",
	})
	if err != nil || ruleRes.Rule.ID == "" {
		t.Fatalf("AddRule failed: %+v err=%v", ruleRes, err)
	}
	rules, err := cli.ListRules(ctx, acct.Email)
	if err != nil || len(rules) != 1 {
		t.Fatalf("ListRules failed: %+v err=%v", rules, err)
	}
	if err := cli.ToggleRule(ctx, ruleRes.Rule.ID, false); err != nil {
		t.Fatalf("ToggleRule failed: %v", err)
	}
	if err := cli.DeleteRule(ctx, ruleRes.Rule.ID); err != nil {
		t.Fatalf("DeleteRule failed: %v", err)
	}
	if changedCount == 0 {
		t.Fatalf("expected onDataChanged callback to fire")
	}

	// 4. 关闭服务后，plume.run.json 必须被自动删除
	if err := srv.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := os.Stat(rtPath); !os.IsNotExist(err) {
		t.Fatalf("expected plume.run.json removed on close, stat err=%v", err)
	}
}
