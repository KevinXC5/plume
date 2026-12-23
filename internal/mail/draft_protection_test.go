package mail

import (
	"context"
	"github.com/KevinXC5/plume/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalDraftSurvivesSyncClearAndRestart(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := AccountConfig{ID: "draft-test", Provider: ProviderIMAP, Email: "test@example.com"}
	if err = st.SaveJSON("accounts.json", []AccountConfig{a}); err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.SetProviderForTest(a, NewIMAPProvider(a, AccountSecrets{}))
	e.folders[a.ID] = []Folder{{ID: "Drafts", Role: RoleDrafts}}
	file := filepath.Join(st.AttachmentsDir(), "drafts", "proposal.pdf")
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("pdf"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	body := "待确认的方案"
	html := "<p>方案</p><img src=\"data:image/png;base64," + strings.Repeat("YWJj", 128) + "\">"
	draft, err := e.SaveDraft(ctx, SendRequest{AccountID: a.ID, BodyText: body, BodyHTML: html, Attachments: []OutgoingAttachment{{Path: file, Filename: "proposal.pdf", Size: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	verify := func(eng *Engine) {
		t.Helper()
		msgs := eng.AllMessages()
		if len(msgs) != 1 || msgs[0].ID != draft.ID || eng.LoadMessageText(msgs[0]) != body || eng.LoadMessageHTML(msgs[0]) != html {
			t.Fatal("本地草稿或正文丢失")
		}
		ids, err := eng.SearchLocalIDs(a.ID, "待确认", 10)
		if err != nil || len(ids) != 1 || ids[0] != draft.ID {
			t.Fatalf("草稿检索失败 %v %v", ids, err)
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "pdf" {
			t.Fatal("草稿附件丢失")
		}
	}
	verify(e)
	e.SetProviderForTest(a, &stubSyncProvider{})
	if _, err := e.SyncAccount(ctx, a.ID, SyncOptions{FolderID: "Drafts"}); err != nil {
		t.Fatal(err)
	}
	verify(e)
	if _, err := e.SyncFolderAll(ctx, a.ID, "Drafts", nil, nil); err != nil {
		t.Fatal(err)
	}
	verify(e)
	if got := removeFolderMessages(e.AllMessages(), "Drafts"); len(got) != 1 {
		t.Fatal("UID 代际重置误删草稿")
	}
	if got := replaceLatestFolderWindow(e.AllMessages(), "Drafts", []Message{{ID: "server", RemoteID: "Drafts\x0042"}}, true); len(got) != 2 {
		t.Fatal("分页误删草稿")
	}
	if err := e.ClearLocalCache(); err != nil {
		t.Fatal(err)
	}
	verify(e)
	e.Close()
	restarted, err := NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	verify(restarted)
}
