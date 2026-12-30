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

func TestCLISecurityBoundariesTrashAndDraftIsolation(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acct := mail.AccountConfig{
		ID:       "acct-cli-sec",
		Provider: mail.ProviderIMAP,
		Email:    "me@sec.example",
		Label:    "安全测试箱",
	}
	fp := &fakeProvider{
		folders: []mail.Folder{
			{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox},
			{ID: "Drafts", AccountID: acct.ID, Name: "草稿箱", Role: mail.RoleDrafts},
			{ID: "Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash},
		},
		msgs: map[string][]mail.Message{
			"INBOX": {
				{
					ID:         acct.ID + ":INBOX:1",
					AccountID:  acct.ID,
					RemoteID:   "INBOX\x001",
					Subject:    "普通收件",
					FolderRole: mail.RoleInbox,
					FolderIDs:  []string{"INBOX"},
					Date:       time.Now(),
				},
			},
			"Trash": {
				{
					ID:         acct.ID + ":Trash:2",
					AccountID:  acct.ID,
					RemoteID:   "Trash\x002",
					Subject:    "已在废纸篓的邮件",
					Deleted:    true,
					FolderRole: mail.RoleTrash,
					FolderIDs:  []string{"Trash"},
					Date:       time.Now().Add(-time.Minute),
				},
			},
			"Drafts": {
				{
					ID:         acct.ID + ":Drafts:3",
					AccountID:  acct.ID,
					RemoteID:   "Drafts\x003",
					Subject:    "私密未发草稿",
					BodyText:   "绝对不能暴露给 CLI 的草稿正文",
					FolderRole: mail.RoleDrafts,
					FolderIDs:  []string{"Drafts"},
					Date:       time.Now().Add(-2 * time.Minute),
				},
			},
		},
	}
	eng.SetProviderForTest(acct, fp)
	for _, box := range []string{"INBOX", "Trash", "Drafts"} {
		if _, err := eng.SyncAccount(context.Background(), acct.ID, mail.SyncOptions{FolderID: box}); err != nil {
			t.Fatalf("SyncAccount(%s) failed: %v", box, err)
		}
	}

	rtPath := filepath.Join(t.TempDir(), "plume.run.json")
	srv, err := StartServer(eng, ServerOptions{
		Mode:        store.CLIAccessOrganize,
		RuntimePath: rtPath,
	})
	if err != nil {
		t.Fatalf("StartServer failed: %v", err)
	}
	defer srv.Close()

	cli, err := Discover(rtPath, "")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	ctx := context.Background()

	// 1. list / search / show 必须彻底隔离草稿
	listRes, err := cli.ListMessages(ctx, ListMessagesQuery{})
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	for _, m := range listRes.Messages {
		if strings.Contains(m.ID, "Drafts") || m.FolderRole == string(mail.RoleDrafts) {
			t.Fatalf("CLI list 不得暴露草稿箱邮件: %+v", m)
		}
	}
	if _, err := cli.ShowMessage(ctx, acct.ID+":Drafts:3", 200, false); err == nil {
		t.Fatal("CLI show 不得读取草稿箱邮件")
	}

	// 2. trash 必须拦截已在废纸篓的邮件，严禁触发永久删除
	if _, err := cli.TrashMessages(ctx, TrashMessagesRequest{IDs: []string{acct.ID + ":Trash:2"}}); err == nil {
		t.Fatal("CLI trash 必须拒绝已在废纸篓的邮件以防触发永久删除")
	}

	// 3. move 禁止目标为 Drafts 或 Trash
	if _, err := cli.MoveMessages(ctx, MoveMessagesRequest{IDs: []string{acct.ID + ":INBOX:1"}, ToFolder: "Drafts"}); err == nil {
		t.Fatal("CLI move 必须禁止移动邮件到草稿箱")
	}
	if _, err := cli.MoveMessages(ctx, MoveMessagesRequest{IDs: []string{acct.ID + ":INBOX:1"}, ToFolder: "Trash"}); err == nil {
		t.Fatal("CLI move 必须禁止直接移动邮件到废纸篓")
	}

	// 4. 带浏览器 Origin 头的请求必须被拒绝
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.Addr()+"/v1/status", nil)
	req.Header.Set("Authorization", "Bearer "+cli.token)
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("http request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("携带浏览器 Origin 的请求应返回 403，实际=%d", resp.StatusCode)
	}

	// 5. Discover 必须拒绝非回环地址防令牌外泄
	badRun := filepath.Join(t.TempDir(), "bad.run.json")
	_ = os.WriteFile(badRun, []byte(`{"pid":1,"addr":"evil.example:8080","token":"secret","mode":"readonly"}`), 0o600)
	if _, err := Discover(badRun, ""); err == nil {
		t.Fatal("Discover 必须拒绝非回环监听地址")
	}
}
