package ui

import (
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestUILazyBodyTextFTSSearchAndBatchOpsZeroViolations(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:          "acct-ui-fts",
		Provider:    mail.ProviderIMAP,
		Email:       "user@example.com",
		DisplayName: "测试用户",
		Label:       "主力邮箱",
		ColorHex:    "#2563EB",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	now := time.Now()
	seed := []mail.Message{
		{
			ID:         acct.ID + ":INBOX:10",
			RemoteID:   "INBOX\x0010",
			AccountID:  acct.ID,
			Provider:   mail.ProviderIMAP,
			FromName:   "基础设施团队",
			FromEmail:  "infra@example.com",
			Subject:    "季度网关维护记录",
			Snippet:    "常规例行巡检摘要",
			BodyText:   strings.Repeat("前序巡检指标均处于正常区间。\n", 40) + "深层排障记录：端到端量子加密凭证已完成双机轮换。",
			Date:       now,
			Unread:     true,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
		{
			ID:         acct.ID + ":INBOX:11",
			RemoteID:   "INBOX\x0011",
			AccountID:  acct.ID,
			Provider:   mail.ProviderIMAP,
			FromName:   "行政通知",
			FromEmail:  "admin@example.com",
			Subject:    "园区班车时刻表更新",
			Snippet:    "下周一起执行新时刻表",
			BodyText:   "请各位同事留意早晚班车发车站点调整。",
			Date:       now.Add(-5 * time.Minute),
			Unread:     false,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
	}
	if err := eng.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 1, Total: 2},
		{ID: "Archive", AccountID: acct.ID, Name: "归档", Role: mail.RoleArchive},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders failed: %v", err)
	}
	if err := eng.MailDB().UpsertMessages(seed); err != nil {
		t.Fatalf("UpsertMessages failed: %v", err)
	}
	eng.Close()

	// 重新打开 Engine，确保所有邮件均处于纯外置懒加载态（内存 BodyText == ""）
	eng2, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("reopen NewEngine failed: %v", err)
	}
	defer eng2.Close()

	for _, msg := range eng2.AllMessages() {
		if msg.BodyText != "" {
			t.Fatalf("重启后内存 BodyText 必须为空以节省堆占用，实际=%q", msg.BodyText)
		}
	}

	m := NewMailModel(eng2, false)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(350 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 验证纯文本阅读器与回复引用能按需透明加载外置压缩正文
	if cur := m.selectedMessage.Peek(); cur == nil || !strings.Contains(m.ResolveMessageText(*cur), "端到端量子加密凭证") {
		t.Fatalf("ResolveMessageText 未能按需读取外置纯文本正文: cur=%+v", cur)
	}

	// 2. 验证搜索框接通 SQLite FTS5 trigram：搜索仅存在于外置正文末尾的关键词
	m.searchQuery.Set("量子加密凭证")
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	filtered := m.filteredMessages.Peek()
	if len(filtered) != 1 || filtered[0].ID != acct.ID+":INBOX:10" {
		t.Fatalf("UI 搜索框应通过本地 FTS5 命中外置纯文本正文，实际命中=%d (%+v)", len(filtered), filtered)
	}

	// 搜索不存在词应返回 0 条
	m.searchQuery.Set("绝不存在的火星关键词")
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if len(m.filteredMessages.Peek()) != 0 {
		t.Fatalf("搜索不存在关键词期望 0 条，实际=%d", len(m.filteredMessages.Peek()))
	}

	// 清空搜索框立即恢复 2 条
	m.searchQuery.Set("")
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if len(m.filteredMessages.Peek()) != 2 {
		t.Fatalf("清空搜索框应恢复 2 封邮件，实际=%d", len(m.filteredMessages.Peek()))
	}

	// 3. 验证全选后批量标星与批量归档无信号违规
	m.ToggleSelectAllFiltered()
	tt.Advance(100 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	batch := m.SelectedBatchMessages()
	if len(batch) != 2 {
		t.Fatalf("全选期望 2 封邮件，实际=%d", len(batch))
	}
	m.ToggleStarByID(batch[0])
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// ToggleStarByID 保持多选选中态，直接批量归档（ArchiveMessages 归档后自动清空多选并移入归档）
	m.ArchiveMessages(batch[0])
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if len(m.filteredMessages.Peek()) != 0 {
		t.Fatalf("批量归档后收件箱应为空，实际剩余=%d", len(m.filteredMessages.Peek()))
	}
}

func TestLocalSearchIncludesOlderBodyOnlyMatches(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	msgs := make([]mail.Message, 0, 501)
	for i := 0; i <= 500; i++ {
		id := time.Unix(int64(i+1), 0).UTC().Format(time.RFC3339)
		acct := "new"
		if i == 0 {
			acct = "old"
		}
		msgs = append(msgs, mail.Message{ID: id, AccountID: acct, RemoteID: id, Date: time.Unix(int64(i+1), 0), BodyText: "排障记录", FolderIDs: []string{"Archive"}, FolderRole: mail.RoleArchive})
	}
	if err := e.MailDB().UpsertMessages(msgs); err != nil {
		t.Fatal(err)
	}
	m := NewMailModel(e, false)
	m.isDemoMode.Set(false)
	m.searchQuery.Set("排障记录")
	m.ScheduleLocalSearch()
	m.contactDialogSearch.Set("记录")
	m.ScheduleContactLocalSearch()
	if !m.localSearchHits.Peek()[msgs[0].ID] || !m.contactSearchHits.Peek()[msgs[0].ID] {
		t.Fatal("列表或联系人搜索遗漏旧账号的正文命中")
	}
}
