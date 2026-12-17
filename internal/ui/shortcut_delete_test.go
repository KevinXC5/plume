package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// TestCmdBackspaceDeletesSelectedAndRespectsFocusAndModals 验证选中邮件后按 Cmd+Backspace
// 可删除单封及多选邮件，且在搜索框输入或弹窗开启时不会误删邮件，同时保持零信号违规。
func TestCmdBackspaceDeletesSelectedAndRespectsFocusAndModals(t *testing.T) {
	m := NewMailModel(nil, true)
	m.SetGroupByThread(false)
	base := time.Date(2026, 12, 17, 16, 0, 0, 0, time.UTC)
	msgs := []mail.Message{
		{ID: "d1", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Subject: "邮件一", Date: base.Add(-1 * time.Minute)},
		{ID: "d2", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Subject: "邮件二", Date: base.Add(-2 * time.Minute)},
		{ID: "d3", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Subject: "邮件三", Date: base.Add(-3 * time.Minute)},
		{ID: "d4", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Subject: "邮件四", Date: base.Add(-4 * time.Minute)},
	}
	m.messages.Set(msgs)
	m.SelectMessage("d1")

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 1. 单选 d1 后按 Cmd+Backspace，应删除 d1 并顺延选中 d2
	tt.Key(myui.Cmd, myui.KeyBackspace)
	tt.Advance(100 * time.Millisecond)
	if got := m.selectedID.Peek(); got != "d2" {
		t.Fatalf("Cmd+Backspace 删除 d1 后应顺延选中 d2，实际=%q", got)
	}
	if len(m.filteredMessages.Peek()) != 3 {
		t.Fatalf("删除 d1 后收件箱应剩 3 封，实际=%d", len(m.filteredMessages.Peek()))
	}

	// 2. 多选 d2、d3 后按 Cmd+Backspace，应批量删除并顺延选中 d4
	m.selectedIDs.Set(map[string]bool{"d2": true, "d3": true})
	m.multiSelectMode.Set(true)
	tt.Key(myui.Cmd, myui.KeyBackspace)
	tt.Advance(100 * time.Millisecond)
	if got := m.selectedID.Peek(); got != "d4" {
		t.Fatalf("多选 Cmd+Backspace 删除 d2/d3 后应顺延选中 d4，实际=%q", got)
	}
	if len(m.filteredMessages.Peek()) != 1 {
		t.Fatalf("批量删除后收件箱应剩 1 封，实际=%d", len(m.filteredMessages.Peek()))
	}

	// 3. 弹窗打开时按 Cmd+Backspace 不应误删邮件
	m.OpenCompose("", "", "")
	tt.Advance(100 * time.Millisecond)
	tt.Key(myui.Cmd, myui.KeyBackspace)
	tt.Advance(100 * time.Millisecond)
	if len(m.filteredMessages.Peek()) != 1 {
		t.Fatalf("撰写弹窗打开时按 Cmd+Backspace 不应误删邮件，实际剩 %d 封", len(m.filteredMessages.Peek()))
	}
	m.composeOpen.Set(false)
	tt.Advance(100 * time.Millisecond)

	// 4. 聚焦搜索输入框后按 Cmd+Backspace 仅编辑搜索词，不应误删邮件
	if err := tt.Focus("搜索邮件"); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tt.Type("邮件")
	tt.Advance(50 * time.Millisecond)
	tt.Key(myui.Cmd, myui.KeyBackspace)
	tt.Advance(100 * time.Millisecond)
	if len(m.filteredMessages.Peek()) != 1 {
		t.Fatalf("搜索框聚焦时按 Cmd+Backspace 不应误删邮件，实际剩 %d 封", len(m.filteredMessages.Peek()))
	}

	assertZeroSignalViolations(t, tt)
}
