package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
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
