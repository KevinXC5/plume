package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/control"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestIsGUILaunch(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"gui"}, true},
		{[]string{"--dark"}, true},
		{[]string{"--demo", "--data-dir", "/tmp/p"}, true},
		{[]string{"--data-dir=/tmp/p"}, true},
		{[]string{"--data-dir", "/tmp/p", "status"}, false},
		{[]string{"status"}, false},
		{[]string{"--json", "list"}, false},
		{[]string{"help"}, false},
	}
	for _, tc := range cases {
		if got := isGUILaunch(tc.args); got != tc.want {
			t.Fatalf("isGUILaunch(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
	if hasHelpFlag([]string{"help"}) || hasHelpFlag([]string{"--", "--help"}) {
		t.Fatal("普通位置参数 help 或 -- 之后的 --help 不应被误判为帮助请求")
	}
	if !hasHelpFlag([]string{"--help"}) || !hasHelpFlag([]string{"-h"}) {
		t.Fatal("标准 -h / --help 应被识别为帮助请求")
	}
}

type cliFakeProvider struct {
	folders []mail.Folder
	msgs    []mail.Message
}

func (f *cliFakeProvider) TestConnection(context.Context) error { return nil }
func (f *cliFakeProvider) Sync(_ context.Context, _ mail.SyncOptions) (*mail.SyncResult, error) {
	return &mail.SyncResult{
		Folders:       f.folders,
		Messages:      f.msgs,
		TotalMessages: uint32(len(f.msgs)),
		OldestSeq:     1,
		HasMore:       false,
	}, nil
}
func (f *cliFakeProvider) SetRead(context.Context, string, bool) error     { return nil }
func (f *cliFakeProvider) SetStarred(context.Context, string, bool) error  { return nil }
func (f *cliFakeProvider) Archive(context.Context, string) error           { return nil }
func (f *cliFakeProvider) Unarchive(context.Context, string) error         { return nil }
func (f *cliFakeProvider) Trash(context.Context, string) error             { return nil }
func (f *cliFakeProvider) Untrash(context.Context, string) error           { return nil }
func (f *cliFakeProvider) Send(context.Context, mail.SendRequest) (*mail.Message, error) {
	return nil, nil
}
func (f *cliFakeProvider) SaveDraft(context.Context, mail.SendRequest) (*mail.Message, error) {
	return nil, nil
}
func (f *cliFakeProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}
func (f *cliFakeProvider) MoveBatch(_ context.Context, ids []string, _ string) ([]string, error) {
	return ids, nil
}

func TestRunCLIEndToEnd(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	acct := mail.AccountConfig{
		ID:       "acc-1",
		Provider: mail.ProviderIMAP,
		Email:    "ai@example.com",
		Label:    "AI",
	}
	prov := &cliFakeProvider{
		folders: []mail.Folder{
			{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 1, Total: 1},
			{ID: "Bills", AccountID: acct.ID, Name: "账单", Role: mail.RoleCustom},
		},
		msgs: []mail.Message{
			{
				ID:         acct.ID + ":INBOX#1",
				RemoteID:   "INBOX#1",
				AccountID:  acct.ID,
				FromName:   "BillBot",
				FromEmail:  "bill@example.com",
				Subject:    "月度账单",
				Snippet:    "请查收本月账单",
				BodyText:   "本月账单明细如下",
				Date:       time.Now(),
				Unread:     true,
				FolderRole: mail.RoleInbox,
				FolderIDs:  []string{"INBOX"},
			},
		},
	}
	eng.SetProviderForTest(acct, prov)
	if _, err := eng.SyncAccount(context.Background(), acct.ID, mail.SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatal(err)
	}

	rtPath := filepath.Join(st.RootDir(), "plume.run.json")
	srv, err := control.StartServer(eng, control.ServerOptions{
		RuntimePath: rtPath,
		Mode:        store.CLIAccessOrganize,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var out, errBuf bytes.Buffer
	if err := runCLIWithIO([]string{"--run-file", rtPath, "--json", "list", "--unread"}, strings.NewReader(""), &out, &errBuf); err != nil {
		t.Fatalf("cli list failed: %v", err)
	}
	var listRes control.MessageListResponse
	if err := json.Unmarshal(out.Bytes(), &listRes); err != nil || listRes.Total != 1 {
		t.Fatalf("unexpected cli list json: %s err=%v", out.String(), err)
	}

	// 通过 --stdin 批量移动（dry-run）
	out.Reset()
	if err := runCLIWithIO(
		[]string{"--run-file", rtPath, "--json", "move", "--to", "账单", "--stdin", "--dry-run"},
		strings.NewReader(acct.ID+":INBOX#1\n"),
		&out, &errBuf,
	); err != nil {
		t.Fatalf("cli move dry-run failed: %v", err)
	}
	var actRes control.ActionResult
	if err := json.Unmarshal(out.Bytes(), &actRes); err != nil || !actRes.DryRun || actRes.Matched != 1 {
		t.Fatalf("unexpected cli move dry-run json: %s err=%v", out.String(), err)
	}
}
