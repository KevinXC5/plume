package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestFolderAndRuleOverlaysZeroSignalViolations(t *testing.T) {
	m := NewMailModel(nil, false)
	acct := mail.AccountConfig{
		ID:       "acct-work",
		Provider: mail.ProviderIMAP,
		Email:    "user@corp.example",
		Label:    "中移",
		ColorHex: "#2563EB",
	}
	folders := []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox},
		{ID: "品质服务部", AccountID: acct.ID, Name: "品质服务部", Role: mail.RoleCustom},
		{ID: "财务部", AccountID: acct.ID, Name: "财务部", Role: mail.RoleCustom},
		{ID: "Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash},
	}
	msg := mail.Message{
		ID:         acct.ID + ":INBOX:1",
		RemoteID:   "INBOX\x001",
		AccountID:  acct.ID,
		Provider:   mail.ProviderIMAP,
		FromName:   "品质服务部",
		FromEmail:  "pzfwb@corp.example",
		Subject:    "【质量文化】到货质检流程",
		Date:       time.Now(),
		Unread:     true,
		FolderRole: mail.RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}

	m.accounts.Set([]mail.AccountConfig{acct})
	m.foldersByAcct.Set(map[string][]mail.Folder{acct.ID: folders})
	m.messages.Set([]mail.Message{msg})
	m.expandedAcct.Set(map[string]bool{acct.ID: true})
	m.autoRules.Set([]mail.AutoMoveRule{
		{
			ID:               "rule-1",
			AccountID:        acct.ID,
			Name:             "来自 品质服务部",
			Enabled:          true,
			MatchType:        mail.RuleMatchSender,
			MatchValue:       "pzfwb@corp.example",
			TargetFolderID:   "品质服务部",
			TargetFolderName: "品质服务部",
			MatchedCount:     12,
		},
	})

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(300 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 侧边栏账号右键菜单 & 自定义文件夹右键菜单
	m.sidebarMenu.Set(SidebarContextMenuState{
		Open: true, Kind: SidebarMenuAccount, X: 80, Y: 260, AccountID: acct.ID,
	})
	tt.Advance(200 * time.Millisecond)
	m.sidebarMenu.Set(SidebarContextMenuState{
		Open: true, Kind: SidebarMenuFolder, X: 96, Y: 320,
		AccountID: acct.ID, FolderID: "品质服务部", FolderName: "品质服务部", FolderRole: mail.RoleCustom,
	})
	tt.Advance(200 * time.Millisecond)
	m.sidebarMenu.Set(SidebarContextMenuState{Open: false})
	tt.Advance(150 * time.Millisecond)

	// 2. 邮件右键菜单（含「移动」二级子菜单）
	m.contextMenu.Set(MailContextMenuState{
		Open: true, X: 420, Y: 260, Msg: msg, TargetCount: 1,
	})
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("移动"); err != nil {
		t.Fatalf("点击邮件右键菜单「移动」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	m.contextMenu.Set(MailContextMenuState{Open: false})
	tt.Advance(150 * time.Millisecond)

	// 3. 新建 / 重命名 / 删除文件夹弹窗
	m.OpenCreateFolderDialog(acct.ID, nil)
	tt.Advance(200 * time.Millisecond)
	m.CloseFolderDialog()
	tt.Advance(150 * time.Millisecond)

	m.OpenRenameFolderDialog(acct.ID, "品质服务部", "品质服务部")
	tt.Advance(200 * time.Millisecond)
	m.CloseFolderDialog()
	tt.Advance(150 * time.Millisecond)

	m.OpenDeleteFolderDialog(acct.ID, "品质服务部", "品质服务部")
	tt.Advance(200 * time.Millisecond)
	m.CloseFolderDialog()
	tt.Advance(150 * time.Millisecond)

	// 4. 自动移动规则创建弹窗（按发件人 / 按主题关键词）
	m.OpenCreateAutoRuleFromMessage(msg, mail.RuleMatchSender)
	tt.Advance(200 * time.Millisecond)
	if got := m.ruleDialogTargetID.Peek(); got != "品质服务部" {
		t.Fatalf("应自动推荐同名目标文件夹「品质服务部」，实际=%q", got)
	}
	m.CloseRuleDialog()
	tt.Advance(150 * time.Millisecond)

	m.OpenCreateAutoRuleFromMessage(msg, mail.RuleMatchSubject)
	tt.Advance(200 * time.Millisecond)
	if got := m.ruleDialogValue.Peek(); got != "质量文化" {
		t.Fatalf("应从【质量文化】智能提取主题关键词，实际=%q", got)
	}
	m.CloseRuleDialog()
	tt.Advance(150 * time.Millisecond)

	// 5. 设置页「自动规则」标签页
	m.OpenAutoRulesSettings("")
	tt.Advance(250 * time.Millisecond)
	m.CloseSettings()
	tt.Advance(200 * time.Millisecond)

	// 6. 验证文件夹拖拽重排同步到侧栏、移动菜单与规则目标目录
	m.ReorderFolder(acct.ID, "财务部", "品质服务部")
	tt.Advance(150 * time.Millisecond)
	ordered := m.OrderedFoldersForAccount(acct.ID)
	if len(ordered) < 3 || ordered[1].ID != "财务部" || ordered[2].ID != "品质服务部" {
		t.Fatalf("拖拽重排后文件夹顺序不符: %+v", ordered)
	}
	movable := m.MovableFoldersForAccount(acct.ID)
	if len(movable) < 3 || movable[1].ID != "财务部" {
		t.Fatalf("右键移动菜单应同步采用自定义文件夹顺序: %+v", movable)
	}

	assertZeroSignalViolations(t, tt)
}

func TestSidebarBadgeIndexAccuracy(t *testing.T) {
	foldersByAcct := map[string][]mail.Folder{
		"a1": {
			{ID: "INBOX", AccountID: "a1", Name: "收件箱", Role: mail.RoleInbox, Unread: 5},
			{ID: "品质服务部", AccountID: "a1", Name: "品质服务部", Role: mail.RoleCustom, Unread: 3},
			{ID: "未同步目录", AccountID: "a1", Name: "未同步目录", Role: mail.RoleCustom, Unread: 4},
			{ID: "垃圾邮件", AccountID: "a1", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 1},
			{ID: "Sent", AccountID: "a1", Name: "已发送", Role: mail.RoleSent, Unread: 1},
			{ID: "Trash", AccountID: "a1", Name: "已删除", Role: mail.RoleTrash, Unread: 2},
		},
	}
	msgs := []mail.Message{
		{ID: "a1:1", AccountID: "a1", Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}},
		{ID: "a1:2", AccountID: "a1", Unread: false, Starred: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}},
		{ID: "a1:3", AccountID: "a1", Unread: true, FolderRole: mail.RoleCustom, FolderIDs: []string{"品质服务部"}},
		{ID: "a1:4", AccountID: "a1", Unread: true, Deleted: true, FolderRole: mail.RoleTrash, FolderIDs: []string{"Trash"}},
		{ID: "a1:5", AccountID: "a1", Unread: true, FolderRole: mail.RoleSpam, FolderIDs: []string{"垃圾邮件"}},
		{ID: "a1:6", AccountID: "a1", Unread: true, FolderRole: mail.RoleSent, FolderIDs: []string{"Sent"}},
	}
	idx := computeSidebarBadgeIndex(msgs, foldersByAcct)
	if idx.inboxUnread != 1 || idx.allUnread != 2 || idx.flaggedCount != 1 {
		t.Fatalf("全局计数不符: %+v", idx)
	}
	// a1 子文件夹展示角标总和：INBOX(1) + 品质服务部(1) + 未同步目录(4) + 垃圾邮件(1) = 7，账号行严格等于子文件夹总和
	subSum := 0
	for _, f := range foldersByAcct["a1"] {
		subSum += idx.folderUnread[acctFolderKey{acctID: "a1", folderID: f.ID}]
	}
	if idx.acctUnread["a1"] != 7 || idx.acctUnread["a1"] != subSum {
		t.Fatalf("账号未读数应严格等于子文件夹角标总和 7，实际 acct=%d subSum=%d", idx.acctUnread["a1"], subSum)
	}
	if idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "INBOX"}] != 1 ||
		idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "品质服务部"}] != 1 ||
		idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "未同步目录"}] != 4 ||
		idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "垃圾邮件"}] != 1 {
		t.Fatalf("文件夹未读数不符: %+v", idx.folderUnread)
	}
	if idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "Trash"}] != 0 ||
		idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "Sent"}] != 0 {
		t.Fatalf("废纸篓与已发送不应显示未读徽章，实际 Trash=%d Sent=%d",
			idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "Trash"}],
			idx.folderUnread[acctFolderKey{acctID: "a1", folderID: "Sent"}])
	}

	// 已同步且明确为空的目录（LastSyncedAt 非零且 Total == 0）不得回退读取过期远端 Unread
	syncedEmptyFolders := map[string][]mail.Folder{
		"a1": {
			{ID: "[Gmail]/Spam", AccountID: "a1", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 7, Total: 0, LastSyncedAt: time.Now()},
			{ID: "未同步目录", AccountID: "a1", Name: "未同步目录", Role: mail.RoleCustom, Unread: 4, Total: 0},
		},
	}
	emptyIdx := computeSidebarBadgeIndex(nil, syncedEmptyFolders)
	if got := emptyIdx.folderUnread[acctFolderKey{acctID: "a1", folderID: "[Gmail]/Spam"}]; got != 0 {
		t.Fatalf("已同步空目录不应回退过期远端未读数，实际=%d", got)
	}
	if got := emptyIdx.folderUnread[acctFolderKey{acctID: "a1", folderID: "未同步目录"}]; got != 4 {
		t.Fatalf("未同步目录应保留远端未读数 4，实际=%d", got)
	}
	if got := emptyIdx.acctUnread["a1"]; got != 4 {
		t.Fatalf("账号未读总数应等于可见子目录总和 4，实际=%d", got)
	}
}

// TestSpamSelectAllDeleteClearsSidebarUnreadBadges 验证垃圾邮件目录全选删除后，
// 侧边栏垃圾邮件文件夹未读角标与账号总未读角标立即归零，不会回退显示旧的远端 Folder.Unread。
func TestSpamSelectAllDeleteClearsSidebarUnreadBadges(t *testing.T) {
	m := NewMailModel(nil, false)
	now := time.Now()
	acct := mail.AccountConfig{
		ID:       "acct-gmail",
		Provider: mail.ProviderGmail,
		Label:    "Gmail",
		Email:    "demo@gmail.com",
	}
	m.accounts.Set([]mail.AccountConfig{acct})
	m.expandedAcct.Set(map[string]bool{acct.ID: true})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		acct.ID: {
			{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 0, Total: 0, LastSyncedAt: now},
			{ID: "[Gmail]/Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash, Unread: 0, Total: 0, LastSyncedAt: now},
			{ID: "[Gmail]/Spam", AccountID: acct.ID, Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 7, Total: 7, LastSyncedAt: now},
		},
	})
	spamMsgs := make([]mail.Message, 7)
	for i := range spamMsgs {
		spamMsgs[i] = mail.Message{
			ID:         fmt.Sprintf("%s:spam:%d", acct.ID, i+1),
			RemoteID:   fmt.Sprintf("[Gmail]/Spam\x00%d", i+1),
			AccountID:  acct.ID,
			Provider:   mail.ProviderDemo,
			Subject:    fmt.Sprintf("推广垃圾邮件 %d", i+1),
			Date:       now.Add(-time.Duration(i) * time.Minute),
			Unread:     true,
			FolderRole: mail.RoleSpam,
			FolderIDs:  []string{"[Gmail]/Spam"},
		}
	}
	m.messages.Set(spamMsgs)
	tt := myui.NewTester(BuildAppView(m), 1360, 860)
	tt.SetScale(2)
	m.SelectAccountFolder(acct.ID, "[Gmail]/Spam", "垃圾邮件", mail.RoleSpam)
	tt.Advance(250 * time.Millisecond)

	spamKey := acctFolderKey{acctID: acct.ID, folderID: "[Gmail]/Spam"}
	if got := m.sidebarBadges.Peek().folderUnread[spamKey]; got != 7 {
		t.Fatalf("删除前垃圾邮件未读数应为 7，实际=%d", got)
	}
	if got := m.sidebarBadges.Peek().acctUnread[acct.ID]; got != 7 {
		t.Fatalf("删除前 Gmail 账号未读数应为 7，实际=%d", got)
	}

	// 1. 全选并删除全部 7 封垃圾邮件
	m.ToggleSelectAllFiltered()
	batch := m.SelectedBatchMessages()
	if len(batch) != 7 {
		t.Fatalf("全选应选中 7 封垃圾邮件，实际=%d", len(batch))
	}
	m.DeleteMessages(batch[0])
	tt.Advance(150 * time.Millisecond)

	if got := len(m.filteredMessages.Peek()); got != 0 {
		t.Fatalf("全选删除后垃圾邮件列表应为空，实际=%d", got)
	}
	if got := m.sidebarBadges.Peek().folderUnread[spamKey]; got != 0 {
		t.Fatalf("全选删除后垃圾邮件未读角标应归零，实际=%d", got)
	}
	if got := m.sidebarBadges.Peek().acctUnread[acct.ID]; got != 0 {
		t.Fatalf("全选删除后 Gmail 账号未读角标应归零，实际=%d", got)
	}
	for _, f := range m.foldersByAcct.Peek()[acct.ID] {
		if f.ID == "[Gmail]/Spam" && f.Unread != 0 {
			t.Fatalf("foldersByAcct 中垃圾邮件 Unread 应同步归零，实际=%d", f.Unread)
		}
	}

	// 2. 单独测试单封未读邮件删除后立即归零（覆盖 DeleteMessage 路径）
	singleMsg := mail.Message{
		ID:         acct.ID + ":spam:single",
		RemoteID:   "[Gmail]/Spam\x0099",
		AccountID:  acct.ID,
		Provider:   mail.ProviderDemo,
		Subject:    "最后一封垃圾邮件",
		Date:       now,
		Unread:     true,
		FolderRole: mail.RoleSpam,
		FolderIDs:  []string{"[Gmail]/Spam"},
	}
	m.foldersByAcct.Set(map[string][]mail.Folder{
		acct.ID: {
			{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 0, Total: 0},
			{ID: "[Gmail]/Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash, Unread: 0, Total: 0},
			{ID: "[Gmail]/Spam", AccountID: acct.ID, Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 1, Total: 1},
		},
	})
	m.messages.Set([]mail.Message{singleMsg})
	tt.Advance(100 * time.Millisecond)
	m.DeleteMessage(singleMsg.ID)
	tt.Advance(100 * time.Millisecond)
	if got := m.sidebarBadges.Peek().folderUnread[spamKey]; got != 0 {
		t.Fatalf("单封删空后垃圾邮件未读角标应归零，实际=%d", got)
	}

	// 3. 测试彻底删除清空未读邮件后同样归零（覆盖 PermanentDeleteMessages 路径）
	m.foldersByAcct.Set(map[string][]mail.Folder{
		acct.ID: {
			{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 0, Total: 0},
			{ID: "[Gmail]/Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash, Unread: 0, Total: 0},
			{ID: "[Gmail]/Spam", AccountID: acct.ID, Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 1, Total: 1},
		},
	})
	m.messages.Set([]mail.Message{singleMsg})
	tt.Advance(100 * time.Millisecond)
	m.PermanentDeleteMessages(singleMsg)
	tt.Advance(100 * time.Millisecond)
	if got := m.sidebarBadges.Peek().folderUnread[spamKey]; got != 0 {
		t.Fatalf("彻底删空后垃圾邮件未读角标应归零，实际=%d", got)
	}

	assertZeroSignalViolations(t, tt)
}

// TestReloadFromEngineSyncsFolderUnreadAfterClear 验证：
// 1. foldersMapEqual 能感知 Unread / Total / 同步态变化，同时对仅时间戳刷新的同值快照保持去重；
// 2. 真实引擎将「Gmail · 垃圾邮件」彻底清空并清零目录计数后，reloadFromEngine() 必须把新计数同步到
//    m.foldersByAcct，使侧边栏垃圾邮件角标与 Gmail 账号角标立即归零，不残留旧值。
func TestReloadFromEngineSyncsFolderUnreadAfterClear(t *testing.T) {
	now := time.Now()
	base := map[string][]mail.Folder{
		"acct-gmail": {
			{ID: "[Gmail]/Spam", AccountID: "acct-gmail", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 2, Total: 2, LastSyncedAt: now},
		},
	}
	sameWithNewerTs := map[string][]mail.Folder{
		"acct-gmail": {
			{ID: "[Gmail]/Spam", AccountID: "acct-gmail", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 2, Total: 2, LastSyncedAt: now.Add(time.Minute)},
		},
	}
	if !foldersMapEqual(base, sameWithNewerTs) {
		t.Fatal("仅 LastSyncedAt 时间戳推进且计数未变时，foldersMapEqual 应返回 true 以避免无意义广播")
	}
	clearedUnread := map[string][]mail.Folder{
		"acct-gmail": {
			{ID: "[Gmail]/Spam", AccountID: "acct-gmail", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 0, Total: 2, LastSyncedAt: now},
		},
	}
	if foldersMapEqual(base, clearedUnread) {
		t.Fatal("文件夹 Unread 变化时，foldersMapEqual 必须返回 false")
	}
	clearedTotal := map[string][]mail.Folder{
		"acct-gmail": {
			{ID: "[Gmail]/Spam", AccountID: "acct-gmail", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 2, Total: 0, LastSyncedAt: now},
		},
	}
	if foldersMapEqual(base, clearedTotal) {
		t.Fatal("文件夹 Total 变化时，foldersMapEqual 必须返回 false")
	}
	unsynced := map[string][]mail.Folder{
		"acct-gmail": {
			{ID: "[Gmail]/Spam", AccountID: "acct-gmail", Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 2, Total: 2},
		},
	}
	if foldersMapEqual(unsynced, base) {
		t.Fatal("文件夹从未同步变为已同步时，foldersMapEqual 必须返回 false")
	}

	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-gmail",
		Provider: mail.ProviderGmail,
		Label:    "Gmail",
		Email:    "demo@gmail.com",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng1, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine(1) failed: %v", err)
	}
	initFolders := []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 0, Total: 0, LastSyncedAt: now},
		{ID: "[Gmail]/Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash, Unread: 0, Total: 0, LastSyncedAt: now},
		{ID: "[Gmail]/Spam", AccountID: acct.ID, Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 2, Total: 2, LastSyncedAt: now},
	}
	initMsgs := []mail.Message{
		{
			ID:         acct.ID + ":spam:1",
			RemoteID:   "[Gmail]/Spam\x001",
			AccountID:  acct.ID,
			Provider:   mail.ProviderGmail,
			Subject:    "垃圾邮件 1",
			Date:       now,
			Unread:     true,
			FolderRole: mail.RoleSpam,
			FolderIDs:  []string{"[Gmail]/Spam"},
		},
		{
			ID:         acct.ID + ":spam:2",
			RemoteID:   "[Gmail]/Spam\x002",
			AccountID:  acct.ID,
			Provider:   mail.ProviderGmail,
			Subject:    "垃圾邮件 2",
			Date:       now.Add(-time.Minute),
			Unread:     true,
			FolderRole: mail.RoleSpam,
			FolderIDs:  []string{"[Gmail]/Spam"},
		},
	}
	if err := eng1.MailDB().ApplySyncBatch(acct.ID, initFolders, true, initMsgs, nil); err != nil {
		eng1.Close()
		t.Fatalf("seed ApplySyncBatch failed: %v", err)
	}
	eng1.Close()

	// 重新打开引擎，确保 UI 从真实引擎加载初始状态（垃圾邮件角标=2，Gmail 账号角标=2）
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine(2) failed: %v", err)
	}
	defer eng.Close()

	m := NewMailModel(eng, false)
	m.expandedAcct.Set(map[string]bool{acct.ID: true})
	tt := myui.NewTester(BuildAppView(m), 1360, 860)
	tt.SetScale(2)
	m.SelectAccountFolder(acct.ID, "[Gmail]/Spam", "垃圾邮件", mail.RoleSpam)
	tt.Advance(200 * time.Millisecond)

	spamKey := acctFolderKey{acctID: acct.ID, folderID: "[Gmail]/Spam"}
	if got := m.sidebarBadges.Peek().folderUnread[spamKey]; got != 2 {
		t.Fatalf("清空前垃圾邮件角标应为 2，实际=%d", got)
	}
	if got := m.sidebarBadges.Peek().acctUnread[acct.ID]; got != 2 {
		t.Fatalf("清空前 Gmail 账号角标应为 2，实际=%d", got)
	}

	// 模拟真实后端 ClearFolderAllMessages 落盘后（文件夹结构不变，仅计数清零且邮件移除）触发 reloadFromEngine()
	clearedFolders := []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Unread: 0, Total: 0, LastSyncedAt: now},
		{ID: "[Gmail]/Trash", AccountID: acct.ID, Name: "已删除", Role: mail.RoleTrash, Unread: 0, Total: 0, LastSyncedAt: now},
		{ID: "[Gmail]/Spam", AccountID: acct.ID, Name: "垃圾邮件", Role: mail.RoleSpam, Unread: 0, Total: 0, LastSyncedAt: now},
	}
	if err := eng.MailDB().ApplySyncBatch(acct.ID, clearedFolders, true, nil, []string{initMsgs[0].ID, initMsgs[1].ID}); err != nil {
		t.Fatalf("clear ApplySyncBatch failed: %v", err)
	}
	eng.Close()

	engAfter, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine(3) failed: %v", err)
	}
	defer engAfter.Close()
	m.engine = engAfter
	m.reloadFromEngine()
	tt.Advance(200 * time.Millisecond)

	if got := len(m.filteredMessages.Peek()); got != 0 {
		t.Fatalf("清空后垃圾邮件列表应为空，实际=%d", got)
	}
	if got := m.sidebarBadges.Peek().folderUnread[spamKey]; got != 0 {
		t.Fatalf("清空并 reloadFromEngine 后垃圾邮件角标应归零，实际=%d", got)
	}
	if got := m.sidebarBadges.Peek().acctUnread[acct.ID]; got != 0 {
		t.Fatalf("清空并 reloadFromEngine 后 Gmail 账号角标应归零，实际=%d", got)
	}
	for _, f := range m.foldersByAcct.Peek()[acct.ID] {
		if f.ID == "[Gmail]/Spam" {
			if f.Unread != 0 || f.Total != 0 || f.LastSyncedAt.IsZero() {
				t.Fatalf("reloadFromEngine 后 foldersByAcct 垃圾邮件计数与同步态应更新，实际=%+v", f)
			}
		}
	}

	assertZeroSignalViolations(t, tt)
}

func BenchmarkSidebarBadgesLegacyVsSinglePass(b *testing.B) {
	// 构造典型企业邮箱场景：2 个账号、24 个文件夹、5000 封本地缓存邮件
	foldersByAcct := map[string][]mail.Folder{}
	for a := 0; a < 2; a++ {
		aid := fmt.Sprintf("acct-%d", a)
		fl := []mail.Folder{
			{ID: "INBOX", AccountID: aid, Name: "收件箱", Role: mail.RoleInbox},
			{ID: "Sent", AccountID: aid, Name: "已发送", Role: mail.RoleSent},
			{ID: "Trash", AccountID: aid, Name: "已删除", Role: mail.RoleTrash},
		}
		for f := 0; f < 9; f++ {
			name := fmt.Sprintf("部门目录-%d", f)
			fl = append(fl, mail.Folder{ID: name, AccountID: aid, Name: name, Role: mail.RoleCustom})
		}
		foldersByAcct[aid] = fl
	}
	msgs := make([]mail.Message, 5000)
	now := time.Now()
	for i := range msgs {
		aid := fmt.Sprintf("acct-%d", i%2)
		fl := foldersByAcct[aid]
		f := fl[i%len(fl)]
		msgs[i] = mail.Message{
			ID:         fmt.Sprintf("%s:%d", aid, i),
			RemoteID:   fmt.Sprintf("%s\x00%d", f.ID, i),
			AccountID:  aid,
			Subject:    fmt.Sprintf("邮件主题 %d", i),
			Date:       now.Add(-time.Duration(i) * time.Minute),
			Unread:     i%5 == 0,
			Starred:    i%17 == 0,
			Deleted:    f.Role == mail.RoleTrash,
			FolderRole: f.Role,
			FolderIDs:  []string{f.ID},
		}
	}

	b.Run("LegacyPerFolderScan_5000Msgs_24Folders", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			// 模拟原先：4 个快捷视图 + 2 个账号 + 24 个文件夹分别全量遍历 msgs
			sink := 0
			for _, v := range []QuickViewID{ViewAllInbox, ViewAllUnread, ViewFlagged, ViewDrafts} {
				seen := map[string]bool{}
				for _, e := range msgs {
					if matchQuickView(e, v) && markUniqueMsg(seen, e) {
						sink++
					}
				}
			}
			for aid, fl := range foldersByAcct {
				synced := map[string]bool{}
				for _, msg := range msgs {
					if msg.AccountID != aid {
						continue
					}
					for _, fid := range msg.FolderIDs {
						synced[strings.ToLower(strings.TrimSpace(fid))] = true
					}
					if msg.Unread && !msg.Deleted && !msg.Archived {
						sink++
					}
				}
				for _, f := range fl {
					if f.Role == mail.RoleSent || f.Role == mail.RoleTrash {
						continue
					}
					for _, msg := range msgs {
						if msg.AccountID == aid && matchAccountFolder(msg, f.ID, f.Role) && msg.Unread && !msg.Deleted {
							sink++
						}
					}
				}
			}
			if sink == -1 {
				b.Fatal("unreachable")
			}
		}
	})

	b.Run("OptimizedSinglePassIndex_5000Msgs_24Folders", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			idx := computeSidebarBadgeIndex(msgs, foldersByAcct)
			if idx.allUnread < 0 {
				b.Fatal("unreachable")
			}
		}
	})
}
