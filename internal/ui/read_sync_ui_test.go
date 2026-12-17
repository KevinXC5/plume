package ui

import (
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/mail"
)

// TestMarkAllCurrentReadMarksEntireThreadGroupsAndCopies 验证开启会话聚合后，
// 点击「全部已读」不仅标记每组首封 Lead，还会一并标记同组其余未读成员与跨目录同 MessageID 副本。
func TestMarkAllCurrentReadMarksEntireThreadGroupsAndCopies(t *testing.T) {
	m := NewMailModel(nil, true)
	m.groupByThread.Set(true)
	m.activeScope.Set(ScopeQuick)
	m.activeView.Set(ViewAllInbox)

	t1 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	msgs := []mail.Message{
		{
			ID: "a1:INBOX:2", RemoteID: "INBOX\x002", AccountID: "a1", Provider: mail.ProviderDemo,
			MessageID: "<thread-2@example.com>", Subject: "Re: 项目进度",
			Date: t2, Unread: false, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:INBOX:1", RemoteID: "INBOX\x001", AccountID: "a1", Provider: mail.ProviderDemo,
			MessageID: "<thread-1@example.com>", Subject: "项目进度",
			Date: t1, Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:AllMail:9", RemoteID: "AllMail\x009", AccountID: "a1", Provider: mail.ProviderDemo,
			MessageID: "<thread-1@example.com>", Subject: "项目进度",
			Date: t1, Unread: true, FolderRole: mail.RoleArchive, FolderIDs: []string{"AllMail"}, Archived: true,
		},
	}
	m.messages.Set(msgs)

	m.MarkAllCurrentRead()

	for _, msg := range m.messages.Peek() {
		if msg.Unread {
			t.Fatalf("全部已读后不应残留未读邮件（含聚合组内成员及跨目录副本），残留=%+v", msg)
		}
	}
}

// TestMarkReadAlsoMarksCrossFolderCopies 验证单封标已读会同步清除同账号同 MessageID 的跨目录副本未读状态。
func TestMarkReadAlsoMarksCrossFolderCopies(t *testing.T) {
	m := NewMailModel(nil, true)
	t1 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	m.messages.Set([]mail.Message{
		{
			ID: "a1:INBOX:10", RemoteID: "INBOX\x0010", AccountID: "a1", Provider: mail.ProviderDemo,
			MessageID: "<copy-10@example.com>", Subject: "通知",
			Date: t1, Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:Starred:88", RemoteID: "Starred\x0088", AccountID: "a1", Provider: mail.ProviderDemo,
			MessageID: "<copy-10@example.com>", Subject: "通知",
			Date: t1, Unread: true, FolderRole: mail.RoleStarred, FolderIDs: []string{"Starred"},
		},
	})

	m.MarkRead("a1:INBOX:10")

	for _, msg := range m.messages.Peek() {
		if msg.Unread {
			t.Fatalf("单封标已读后同 MessageID 跨目录副本也应为已读，实际=%+v", msg)
		}
	}
}
