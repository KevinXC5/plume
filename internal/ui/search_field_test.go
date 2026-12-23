package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

func TestSearchFieldSelectorAndContactSuggestionZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	msgs := []mail.Message{
		{
			ID:        "m-from",
			AccountID: "demo-work",
			FromName:  "林晨",
			FromEmail: "linchen@example.org",
			To:        []string{"周明 <zhouming@example.org>"},
			Subject:   "周例会纪要",
			Snippet:   "本周进展正常",
			BodyText:  "请同步下周计划",
			Attachments: []mail.Attachment{
				{ID: "a1", Filename: "迭代排期.pdf", Size: 2048},
			},
			HasAttach:  true,
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-to",
			AccountID:  "demo-work",
			FromName:   "周明",
			FromEmail:  "zhouming@example.org",
			To:         []string{"林晨 <linchen@example.org>"},
			Subject:    "需求评审邀请",
			Snippet:    "请准时参会",
			BodyText:   "会议室 302",
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-subj",
			AccountID:  "demo-work",
			FromName:   "韩雪",
			FromEmail:  "hanxue@example.org",
			To:         []string{"团队 <team@example.org>"},
			Subject:    "关于林晨负责模块的发布说明",
			Snippet:    "发布窗口确认",
			BodyText:   "灰度比例 10%",
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-unrelated",
			AccountID:  "demo-work",
			FromName:   "系统通知",
			FromEmail:  "noreply@example.org",
			To:         []string{"我 <me@example.org>"},
			Subject:    "无关日志告警",
			Snippet:    "磁盘使用率正常",
			BodyText:   "无需处理",
			FolderRole: mail.RoleInbox,
		},
	}
	m.messages.Set(msgs)
	tt.Advance(100 * time.Millisecond)

	// 1. 搜索框为空时不显示搜索范围选项
	if _, ok := tt.Find("搜索范围：发件人"); ok {
		t.Fatal("搜索框为空时不应展开搜索范围筛选条")
	}

	// 2. 输入关键词「林晨」默认搜全部，并展开搜索范围条与联系人快捷项
	m.searchQuery.Set("林晨")
	tt.Advance(150 * time.Millisecond)
	if got := len(m.filteredMessages.Peek()); got != 3 {
		t.Fatalf("默认全部模式搜索「林晨」应命中 3 封，实际=%d", got)
	}
	for _, lbl := range []string{"搜索范围：全部", "搜索范围：发件人", "搜索范围：收件人", "搜索范围：主题", "搜索范围：正文", "搜索范围：附件"} {
		if _, ok := tt.Find(lbl); !ok {
			t.Fatalf("输入搜索词后应显示 %s 范围选项", lbl)
		}
	}
	if _, ok := tt.Find("按联系人检索：林晨"); !ok {
		t.Fatal("输入已知联系人姓名时应显示匹配联系人快捷项")
	}

	// 3. 切到「发件人」：仅命中 m-from；即使异常远端命中包含无关邮件也不应误显
	m.remoteSearchQuery.Set("林晨")
	m.remoteSearchField.Set(mail.SearchFieldFrom)
	m.remoteSearchHits.Set(map[string]bool{"m-unrelated": true})
	m.SetSearchField(mail.SearchFieldFrom)
	tt.Advance(100 * time.Millisecond)
	gotFrom := m.filteredMessages.Peek()
	if len(gotFrom) != 1 || gotFrom[0].ID != "m-from" {
		t.Fatalf("按发件人搜索「林晨」应仅命中 m-from 且过滤无关远端脏数据，实际=%+v", gotFrom)
	}

	// 4. 切到「收件人」与「主题」
	m.SetSearchField(mail.SearchFieldTo)
	tt.Advance(100 * time.Millisecond)
	gotTo := m.filteredMessages.Peek()
	if len(gotTo) != 1 || gotTo[0].ID != "m-to" {
		t.Fatalf("按收件人搜索「林晨」应仅命中 m-to，实际=%+v", gotTo)
	}

	m.SetSearchField(mail.SearchFieldSubject)
	tt.Advance(100 * time.Millisecond)
	gotSubj := m.filteredMessages.Peek()
	if len(gotSubj) != 1 || gotSubj[0].ID != "m-subj" {
		t.Fatalf("按主题搜索「林晨」应仅命中 m-subj，实际=%+v", gotSubj)
	}

	// 5. 按附件文件名搜索「排期」
	m.searchQuery.Set("排期")
	m.SetSearchField(mail.SearchFieldAttachment)
	tt.Advance(100 * time.Millisecond)
	gotAtt := m.filteredMessages.Peek()
	if len(gotAtt) != 1 || gotAtt[0].ID != "m-from" {
		t.Fatalf("按附件搜索「排期」应仅命中 m-from，实际=%+v", gotAtt)
	}

	// 6. 点击联系人快捷项：填入其邮箱并切回全往来检索
	m.ApplySearchContactSuggestion("linchen@example.org")
	tt.Advance(100 * time.Millisecond)
	if m.searchQuery.Peek() != "linchen@example.org" || m.searchField.Peek() != mail.SearchFieldAll {
		t.Fatalf("点击联系人快捷项应填入邮箱并复位到全部往来检索，query=%q field=%q", m.searchQuery.Peek(), m.searchField.Peek())
	}
	if got := len(m.filteredMessages.Peek()); got != 2 {
		t.Fatalf("按 linchen@example.org 检索应命中发件与收件共 2 封，实际=%d", got)
	}

	// 7. 清空搜索框后自动复位范围到全部
	m.SetSearchField(mail.SearchFieldFrom)
	m.searchQuery.Set("")
	tt.Advance(150 * time.Millisecond)
	if m.searchField.Peek() != mail.SearchFieldAll {
		t.Fatalf("清空搜索框后搜索范围应复位为全部，实际=%q", m.searchField.Peek())
	}

	assertZeroSignalViolations(t, tt)
}
