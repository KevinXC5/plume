package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

func assertZeroSignalViolations(t *testing.T, tt *myui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("检测到 Untracked 信号读取: %+v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("检测到 StaticEffects: %+v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("检测到 OwnedWrites: %+v", got)
	}
	if got := tt.StoreWrites(); len(got) > 0 {
		t.Fatalf("检测到 StoreWrites: %+v", got)
	}
}

func TestPlumeUIInteractionsAndZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(400 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if cur := m.selectedMessage.Peek(); cur == nil || cur.ID != "demo:craft" {
		t.Fatalf("默认应选中 demo:craft，实际: %+v", cur)
	}

	// 1. 切换账号分段「工作」
	if err := tt.Click("筛选账号：工作"); err != nil {
		t.Fatalf("点击「工作」失败: %v", err)
	}
	tt.Advance(350 * time.Millisecond)
	for _, msg := range m.filteredMessages.Peek() {
		if msg.AccountID != "demo-work" {
			t.Fatalf("工作分段混入其他账号邮件: %+v", msg)
		}
	}

	// 2. 切回「全部」并展开 AI 摘要
	if err := tt.Click("筛选账号：全部"); err != nil {
		t.Fatalf("点击「全部」失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("AI 摘要"); err != nil {
		t.Fatalf("点击「AI 摘要」失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	if !m.aiSummaryOpen.Peek() {
		t.Fatal("AI 摘要面板应处于展开状态")
	}

	// 3. 打开邮箱账号管理并切换 Gmail / QQ / 163 / iCloud / 自定义 IMAP
	m.manageAccountsOpen.Set(true)
	tt.Advance(350 * time.Millisecond)
	for _, pt := range []mail.ProviderType{mail.ProviderQQ, mail.Provider163, mail.ProviderICloud, mail.ProviderIMAP, mail.ProviderGmail} {
		m.SelectAddProvider(pt)
		tt.Advance(200 * time.Millisecond)
	}
	m.manageAccountsOpen.Set(false)
	tt.Advance(250 * time.Millisecond)

	// 4. 打开设置并切换到「关于」页（验证多版本更新日志、策略选项、官网链接与悬浮卡互斥）
	m.updateAvailableSig.Set("0.1.2")
	m.updateNotesSig.Set("### 0.1.2\n- 新增关于页分类与自动下载策略\n\n### 0.1.1\n- 移除示例数据")
	m.updateInstalledSig.Set(true)
	m.updateInstalledVerSig.Set("0.1.2")
	m.settingsTab.Set("about")
	m.settingsOpen.Set(true)
	tt.Advance(300 * time.Millisecond)
	if mode := m.updateFloatingCardMode(); mode != updateBannerNone {
		t.Fatalf("在「关于」页内打开时右下角悬浮卡片应自动隐藏，实际=%v", mode)
	}
	m.settingsOpen.Set(false)
	tt.Advance(250 * time.Millisecond)
	if mode := m.updateFloatingCardMode(); mode != updateBannerReady {
		t.Fatalf("关闭「关于」页后右下角悬浮卡片应显示就绪态，实际=%v", mode)
	}

	// 4.1 触发邮件列表滑动悬停与三栏顶部 Expanding Button Group 展开/确认反馈（验证零信号违规）
	m.hoveredMessageID.Set("demo:linear")
	m.toolbarHoveredID.Set("reply")
	m.toolbarConfirmID.Set("archive")
	m.listToolbarHoveredID.Set("filter")
	m.listToolbarConfirmID.Set("mark-read")
	m.sidebarConfirmID.Set("refresh")
	m.sortMenuOpen.Set(true)
	m.moreMenuOpen.Set(true)
	tt.Advance(300 * time.Millisecond)
	m.hoveredMessageID.Set("")
	m.toolbarHoveredID.Set("")
	m.toolbarConfirmID.Set("")
	m.listToolbarHoveredID.Set("")
	m.listToolbarConfirmID.Set("")
	m.sidebarConfirmID.Set("")
	m.sortMenuOpen.Set(false)
	m.moreMenuOpen.Set(false)
	tt.Advance(200 * time.Millisecond)

	// 4.2 依次点击顶部升级后的胶囊按钮（排序方式、更多、全部已读、同步）确保无信号违规与点击异常
	for _, label := range []string{"排序方式", "更多", "全部已读", "同步"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("点击顶部胶囊按钮「%s」失败: %v", label, err)
		}
		tt.Advance(220 * time.Millisecond)
	}
	m.sortMenuOpen.Set(false)
	m.moreMenuOpen.Set(false)
	tt.Advance(200 * time.Millisecond)

	// 5. 切换深色模式（零重建换肤）
	m.ToggleDarkMode()
	tt.SetDark(true)
	tt.Advance(350 * time.Millisecond)

	// 6. 写邮件与发送
	m.OpenCompose("dev@studio.dev", "Plume 单元测试", "零 CGO 原生客户端验证通过。")
	tt.Advance(300 * time.Millisecond)
	m.SendComposedEmail(false)
	tt.Advance(350 * time.Millisecond)
	if m.composeOpen.Peek() {
		t.Fatal("发送邮件后撰写弹窗应关闭")
	}

	assertZeroSignalViolations(t, tt)
}

func TestUpdatePolicyAndMultiVersionNotes(t *testing.T) {
	if updateCheckInterval != 5*time.Minute {
		t.Fatalf("后台自动检查周期应为 5 分钟，实际=%v", updateCheckInterval)
	}
	if normalizeUpdatePolicy("") != UpdatePolicyAutoDownload {
		t.Fatal("空策略应回退为默认自动下载")
	}
	if normalizeUpdatePolicy("check_only") != UpdatePolicyCheckOnly {
		t.Fatal("check_only 策略识别失败")
	}
	if normalizeUpdatePolicy("manual") != UpdatePolicyManual {
		t.Fatal("manual 策略识别失败")
	}

	multi := "### 0.1.3\n- 新特性 A\n\n### 0.1.2\n- 优化 B\n\n### 0.1.1\n- 修复 C"
	secs := parseUpdateNoteSections(multi, "0.1.3")
	if len(secs) != 3 || secs[0].Version != "0.1.3" || secs[2].Version != "0.1.1" {
		t.Fatalf("多版本更新日志拆分异常: %+v", secs)
	}

	single := "#### 本次更新\n- 单版本说明"
	secs2 := parseUpdateNoteSections(single, "0.1.2")
	if len(secs2) != 1 || secs2[0].Version != "0.1.2" {
		t.Fatalf("单版本更新日志解析异常: %+v", secs2)
	}
}

func TestManageAccountsResetOnSwitchAndClose(t *testing.T) {
	m := NewMailModel(nil, true)
	m.StartAddAccount(mail.ProviderGmail)
	m.imapEmail.Set("test@gmail.com")
	m.imapPassword.Set("secret")
	m.imapBusy.Set(true)
	m.imapTesting.Set(true)
	m.imapAddState.Set(ActionPending)
	m.imapSaveState.Set(ActionPending)
	m.imapTestState.Set(ActionPending)
	m.imapError.Set("模拟错误")

	// 切换服务商标签必须立即清空输入与重置繁忙态
	m.SelectAddProvider(mail.ProviderIMAP)
	if m.imapBusy.Peek() || m.imapTesting.Peek() {
		t.Fatal("切换服务商后繁忙态未重置")
	}
	if m.imapAddState.Peek() != ActionIdle || m.imapSaveState.Peek() != ActionIdle || m.imapTestState.Peek() != ActionIdle {
		t.Fatal("切换服务商后按钮状态机未复位")
	}
	if m.imapEmail.Peek() != "" || m.imapPassword.Peek() != "" || m.imapLabel.Peek() != "" {
		t.Fatalf("切换至自定义 IMAP 时表单应已重置，实际 email=%q label=%q", m.imapEmail.Peek(), m.imapLabel.Peek())
	}

	// 模拟保存中再关闭弹窗，必须彻底复位
	m.imapBusy.Set(true)
	m.imapSaveState.Set(ActionPending)
	m.manageAccountsOpen.Set(true)
	m.CloseManageAccounts()
	if m.manageAccountsOpen.Peek() || m.imapBusy.Peek() || m.imapSaveState.Peek() != ActionIdle {
		t.Fatal("关闭邮箱管理弹窗后状态未彻底复位")
	}
}

func TestReorderAccountsAndExpandingPillWidth(t *testing.T) {
	m := NewMailModel(nil, true)
	orig := m.accounts.Peek()
	if len(orig) < 3 {
		t.Fatalf("演示模式应至少有 3 个邮箱账号，实际=%d", len(orig))
	}
	firstID, thirdID := orig[0].ID, orig[2].ID
	m.ReorderAccount(thirdID, firstID)
	after := m.accounts.Peek()
	if after[0].ID != thirdID || after[1].ID != firstID {
		t.Fatalf("拖动排序后顺序异常: got %s, %s", after[0].ID, after[1].ID)
	}

	w2 := estimateExpandedPillWidth("标星")
	w4 := estimateExpandedPillWidth("取消红旗")
	if w2 >= w4 || w2 > 70 || w4 > 98 {
		t.Fatalf("胶囊宽度应紧贴当前文案字数: 标星=%.1f, 取消红旗=%.1f", w2, w4)
	}
}

func TestMultiSelectAndBatchContextActions(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(300 * time.Millisecond)

	list := m.filteredMessages.Peek()
	if len(list) < 4 {
		t.Fatalf("演示列表应至少包含 4 封邮件，实际=%d", len(list))
	}

	// 1. 单击选中第 0 封，再 Cmd+点击第 2 封（局部多选）
	m.SelectMessage(list[0].ID)
	m.ToggleSelectMessage(list[2].ID)
	tt.Advance(150 * time.Millisecond)
	sel := m.selectedIDs.Peek()
	if len(sel) != 2 || !sel[list[0].ID] || !sel[list[2].ID] {
		t.Fatalf("Cmd 局部多选结果异常: %+v", sel)
	}

	// 2. Shift+点击第 3 封（以当前锚点第 2 封到第 3 封顺序区间多选）
	m.SelectMessage(list[0].ID)
	m.SelectMessageRange(list[3].ID, false)
	tt.Advance(150 * time.Millisecond)
	sel = m.selectedIDs.Peek()
	if len(sel) != 4 {
		t.Fatalf("Shift 顺序区间多选应选中 4 封，实际=%d (%+v)", len(sel), sel)
	}

	// 3. 右键菜单打开（含多选数量 + 标为不重要二级菜单 + 彻底删除），验证零信号违规
	m.contextMenu.Set(MailContextMenuState{
		Open:        true,
		X:           320,
		Y:           220,
		Msg:         list[1],
		TargetCount: len(sel),
	})
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("标为不重要"); err != nil {
		t.Fatalf("点击「标为不重要」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("推广邮件"); err != nil {
		t.Fatalf("点击二级菜单「推广邮件」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if len(m.selectedIDs.Peek()) != 0 {
		t.Fatalf("批量标为推广邮件后应自动清空多选态，实际=%+v", m.selectedIDs.Peek())
	}

	// 4. 再次选中 2 封执行彻底删除
	rem := m.filteredMessages.Peek()
	if len(rem) >= 2 {
		beforeN := len(m.messages.Peek())
		m.SelectMessage(rem[0].ID)
		m.ToggleSelectMessage(rem[1].ID)
		m.PermanentDeleteMessages(rem[0])
		tt.Advance(150 * time.Millisecond)
		if afterN := len(m.messages.Peek()); afterN != beforeN-2 {
			t.Fatalf("批量彻底删除后总数应减少 2，实际 before=%d after=%d", beforeN, afterN)
		}
	}

	// 5. 设置内「邮箱账号」页内切换与「通知提醒」页及测试通知（零弹窗闪屏 + 零信号违规）
	m.settingsTab.Set("accounts")
	m.settingsOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	m.StartAddAccount(mail.ProviderGmail)
	m.settingsAccountsMode.Set("add")
	m.imapPendingHint.Set("正在连接 imap.gmail.com:993 验证账号（剩余 20 秒超时）…")
	tt.Advance(200 * time.Millisecond)
	if !m.settingsOpen.Peek() || m.manageAccountsOpen.Peek() {
		t.Fatal("设置页内添加邮箱不应关闭设置弹窗或弹出第二个管理弹窗")
	}
	m.SelectSettingsTab("notifications")
	tt.Advance(200 * time.Millisecond)
	if m.settingsAccountsMode.Peek() != "" || m.imapPendingHint.Peek() != "" {
		t.Fatal("切换设置分类后应自动复位账号页内状态与验证提示")
	}
	m.SetNotifySystem(false)
	m.SetNotifyInAppPopup(true)
	m.SendTestNotification()
	tt.Advance(200 * time.Millisecond)
	if m.newMailPopup.Peek() == nil {
		t.Fatal("测试通知应弹出应用内新邮件预览卡片")
	}
	m.CloseSettings()
	tt.Advance(200 * time.Millisecond)

	// 6. 校验常见附件格式角标识别
	for _, tc := range []struct {
		file, ct, wantTag, wantBg string
	}{
		{"报表.xlsx", "", "XLS", "#16A34A"},
		{"方案.docx", "", "DOC", "#2563EB"},
		{"演示.pptx", "", "PPT", "#EA580C"},
		{"合同.pdf", "", "PDF", "#DC2626"},
		{"海报.png", "image/png", "", "#0891B2"},
		{"资料.zip", "", "", "#7C3AED"},
	} {
		got := attachmentBadgeFor(tc.file, tc.ct)
		if got.tag != tc.wantTag || got.bgHex != tc.wantBg {
			t.Fatalf("附件 %s 图标识别异常: got=%+v want tag=%q bg=%q", tc.file, got, tc.wantTag, tc.wantBg)
		}
	}

	assertZeroSignalViolations(t, tt)
}

func TestFullFieldAndRemoteHitSearch(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 构造覆盖收件人、抄送、已发送目录与远端命中缓存的测试邮件
	msgs := []mail.Message{
		{
			ID:         "m-to",
			AccountID:  "demo-work",
			FromName:   "刘朝阳",
			FromEmail:  "lcy@example.com",
			To:         []string{"郭涛 <guotao@example.com>"},
			Subject:    "项目规范同步",
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-sent-cc",
			AccountID:  "demo-work",
			FromName:   "我",
			FromEmail:  "me@example.com",
			Cc:         []string{"郭涛 <guotao@example.com>"},
			Subject:    "季度总结",
			FolderRole: mail.RoleSent,
		},
		{
			ID:         "m-remote-only",
			AccountID:  "demo-work",
			FromName:   "系统通知",
			FromEmail:  "sys@example.com",
			Subject:    "纯 HTML 正文命中",
			FolderRole: mail.RoleInbox,
		},
	}
	m.messages.Set(msgs)
	m.remoteSearchQuery.Set("郭涛")
	m.remoteSearchHits.Set(map[string]bool{"m-remote-only": true})
	m.searchQuery.Set("郭涛")
	tt.Advance(200 * time.Millisecond)

	got := m.filteredMessages.Peek()
	if len(got) != 3 {
		t.Fatalf("在所有收件箱搜索「郭涛」应同时命中收件人、已发送抄送与远端命中共 3 封，实际=%d (%+v)", len(got), got)
	}

	m.searchQuery.Set("")
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

func TestImmediateReadClearAndAttachmentContextMenu(t *testing.T) {
	m := NewMailModel(nil, true)
	m.groupByThread.Set(true)
	m.markReadOnOpen.Set(true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(150 * time.Millisecond)

	now := time.Now()
	msgs := []mail.Message{
		{
			ID:         "acct1:INBOX:10",
			AccountID:  "acct1",
			MessageID:  "<same-msg@example.com>",
			Subject:    "Re: 季度评审材料",
			FromName:   "张敏",
			FromEmail:  "zm@example.com",
			Date:       now,
			Unread:     true,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
			HasAttach:  true,
			Attachments: []mail.Attachment{
				{ID: "part-2", Filename: "评审材料:最终版.zip", ContentType: "application/zip", Size: 13_300_000},
			},
		},
		{
			ID:         "acct1:ALL:10",
			AccountID:  "acct1",
			MessageID:  "<same-msg@example.com>",
			Subject:    "Re: 季度评审材料",
			FromName:   "张敏",
			FromEmail:  "zm@example.com",
			Date:       now,
			Unread:     true,
			FolderRole: mail.RoleArchive,
			FolderIDs:  []string{"[Gmail]/All Mail"},
		},
		{
			ID:         "acct1:INBOX:9",
			AccountID:  "acct1",
			MessageID:  "<older-msg@example.com>",
			Subject:    "季度评审材料",
			FromName:   "张敏",
			FromEmail:  "zm@example.com",
			Date:       now.Add(-time.Hour),
			Unread:     true,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
	}
	m.messages.Set(msgs)
	tt.Advance(150 * time.Millisecond)

	if m.unreadCount.Peek() == 0 {
		t.Fatal("初始应存在未读邮件")
	}
	m.SelectMessage("acct1:INBOX:10")
	tt.Advance(100 * time.Millisecond)

	if got := m.filteredMessages.Peek(); len(got) != 1 || got[0].Unread {
		t.Fatalf("选中未读会话邮件后应立即清除聚合行未读状态，实际=%+v", got)
	}
	if m.unreadCount.Peek() != 0 {
		t.Fatalf("选中未读邮件后跨目录副本与同会话未读应全部清零，实际 unreadCount=%d", m.unreadCount.Peek())
	}

	// 验证附件右键菜单打开与关闭无信号违规
	openAttachmentContextMenu(m.attachContextMenu, 520, 340, msgs[0], msgs[0].Attachments[0])
	tt.Advance(150 * time.Millisecond)
	if !m.attachContextMenu.Peek().Open {
		t.Fatal("附件右键菜单应处于打开状态")
	}
	cur := m.attachContextMenu.Peek()
	cur.Open = false
	m.attachContextMenu.Set(cur)
	tt.Advance(150 * time.Millisecond)

	// 验证跨平台非法文件名清洗（Windows 禁止 : * ? 等字符）
	if clean := sanitizeAttachmentFilename(`评审材料:最终版?.zip`); clean != "评审材料_最终版_.zip" {
		t.Fatalf("文件名清洗结果异常: %q", clean)
	}

	assertZeroSignalViolations(t, tt)
}

func TestAISettingsSubTabsSeparation(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(150 * time.Millisecond)

	// 1. 打开 AI 助手设置，默认进入「模型供应商」子标签
	m.OpenAISettings()
	tt.Advance(200 * time.Millisecond)
	if m.aiSettingsSubTab.Peek() != "provider" {
		t.Fatalf("未配置 AI 时默认应进入 provider 子标签，实际=%q", m.aiSettingsSubTab.Peek())
	}

	// 2. 点击切换到「通用设置」子标签，并独立保存自定义补充指令
	if err := tt.Click("通用设置"); err != nil {
		t.Fatalf("点击「通用设置」子标签失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.aiSettingsSubTab.Peek() != "general" {
		t.Fatalf("切换后应处于 general 子标签，实际=%q", m.aiSettingsSubTab.Peek())
	}
	m.aiCustomPrompt.Set("  重点提取截止日期与待办  ")
	tt.Advance(100 * time.Millisecond)
	if err := tt.Click("保存指令"); err != nil {
		t.Fatalf("点击「保存指令」按钮失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if got := m.aiCustomPrompt.Peek(); got != "重点提取截止日期与待办" {
		t.Fatalf("保存补充指令后应自动去除首尾空白，实际=%q", got)
	}
	if m.aiPromptSaveState.Peek() != ActionSuccess {
		t.Fatalf("保存补充指令后按钮状态应切为 ActionSuccess，实际=%v", m.aiPromptSaveState.Peek())
	}

	// 3. 切回「模型供应商」子标签，确认零信号违规
	if err := tt.Click("模型供应商"); err != nil {
		t.Fatalf("切回「模型供应商」子标签失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.aiSettingsSubTab.Peek() != "provider" {
		t.Fatalf("切回后应处于 provider 子标签，实际=%q", m.aiSettingsSubTab.Peek())
	}

	m.CloseSettings()
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

func TestApplicationMenuActionsAndSync(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	showCount := 0
	var openedURLs []string
	ctrl := newAppMenuController(m, func() { showCount++ })
	ctrl.openURLFn = func(rawURL string) { openedURLs = append(openedURLs, rawURL) }
	m.onMenuSync = ctrl.Sync

	appMenu := ctrl.AppMenu()
	topItems := appMenu.Items()
	wantTop := []string{"Plume", "文件", "编辑", "邮件", "显示", "窗口", "帮助"}
	if len(topItems) != len(wantTop) {
		t.Fatalf("顶层菜单数量不符: got=%d want=%d", len(topItems), len(wantTop))
	}
	for i, want := range wantTop {
		if topItems[i].Label != want {
			t.Fatalf("顶层菜单[%d]标题不符: got=%q want=%q", i, topItems[i].Label, want)
		}
	}

	mustItem := func(id string) *mygo.MenuItem {
		t.Helper()
		it := appMenu.ItemByID(id)
		if it == nil {
			t.Fatalf("菜单项 %q 未找到", id)
		}
		return it
	}

	// 1. 校验快捷键与系统设置、关于、账号管理、AI 设置、存储清理的联动（含弹窗互斥）
	if got := mustItem(menuIDAppSettings).Accelerator; got != "CmdOrCtrl+," {
		t.Fatalf("系统设置快捷键不符: got=%q", got)
	}
	if got := mustItem(menuIDFileCompose).Accelerator; got != "CmdOrCtrl+N" {
		t.Fatalf("写新邮件快捷键不符: got=%q", got)
	}
	if got := mustItem(menuIDFileSync).Accelerator; got != "CmdOrCtrl+R" {
		t.Fatalf("同步快捷键不符: got=%q", got)
	}
	if got := mustItem(menuIDViewPalette).Accelerator; got != "CmdOrCtrl+K" {
		t.Fatalf("命令面板快捷键不符: got=%q", got)
	}

	mustItem(menuIDAppAbout).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if !m.settingsOpen.Peek() || m.settingsTab.Peek() != "about" {
		t.Fatalf("点击关于 Plume 后应打开设置关于页，open=%v tab=%q", m.settingsOpen.Peek(), m.settingsTab.Peek())
	}

	mustItem(menuIDAppAccounts).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if !m.manageAccountsOpen.Peek() || m.settingsOpen.Peek() {
		t.Fatalf("点击管理邮箱账号后应打开账号弹窗并关闭设置弹窗，accounts=%v settings=%v", m.manageAccountsOpen.Peek(), m.settingsOpen.Peek())
	}

	mustItem(menuIDAppAISettings).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if !m.settingsOpen.Peek() || m.settingsTab.Peek() != "ai" || m.manageAccountsOpen.Peek() {
		t.Fatalf("点击 AI 助手设置后应切到 ai 页并关闭账号弹窗，open=%v tab=%q accounts=%v", m.settingsOpen.Peek(), m.settingsTab.Peek(), m.manageAccountsOpen.Peek())
	}

	mustItem(menuIDFileStorage).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if !m.settingsOpen.Peek() || m.settingsTab.Peek() != "storage" {
		t.Fatalf("点击存储与清理后应切到 storage 页，open=%v tab=%q", m.settingsOpen.Peek(), m.settingsTab.Peek())
	}
	m.CloseSettings()

	// 2. 校验写新邮件、命令面板与快捷视图切换
	mustItem(menuIDFileCompose).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if !m.composeOpen.Peek() {
		t.Fatal("点击写新邮件后撰写弹窗应打开")
	}
	m.composeOpen.Set(false)

	// 验证命令面板菜单项开关状态切换（独立模型，避免触发 MyGo 上游 command.Palette 内部 list.KeepFocus OwnedWrites）
	mPalette := NewMailModel(nil, true)
	ctrlPalette := newAppMenuController(mPalette, nil)
	paletteItem := ctrlPalette.AppMenu().ItemByID(menuIDViewPalette)
	paletteItem.Click(nil, nil)
	if !mPalette.palette.Open.Peek() {
		t.Fatal("点击命令面板后应打开命令面板")
	}
	paletteItem.Click(nil, nil)
	if mPalette.palette.Open.Peek() {
		t.Fatal("再次点击命令面板后应关闭命令面板")
	}

	mustItem(menuIDViewGoFlagged).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if m.activeView.Peek() != ViewFlagged {
		t.Fatalf("点击前往红旗邮件后视图应为 ViewFlagged，实际=%v", m.activeView.Peek())
	}
	mustItem(menuIDViewGoInbox).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)

	// 2.1 校验「邮件」菜单对当前选中邮件的操作（标星、AI 摘要）
	origStar := m.selectedMessage.Peek().Starred
	mustItem(menuIDMailToggleStar).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if m.selectedMessage.Peek().Starred == origStar {
		t.Fatal("点击切换红旗标星后选中邮件标星状态应反转")
	}
	mustItem(menuIDMailAISummary).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if !m.aiSummaryOpen.Peek() {
		t.Fatal("点击 AI 邮件摘要后摘要面板应展开")
	}

	// 3. 校验外观模式单选与 model.SetThemeMode 双向同步
	mustItem(menuIDViewThemeDark).Click(nil, nil)
	tt.Advance(150 * time.Millisecond)
	if m.themeMode.Peek() != "dark" || !mustItem(menuIDViewThemeDark).IsChecked() || mustItem(menuIDViewThemeLight).IsChecked() {
		t.Fatalf("切到深色模式后菜单单选态未同步，mode=%q dark=%v light=%v",
			m.themeMode.Peek(), mustItem(menuIDViewThemeDark).IsChecked(), mustItem(menuIDViewThemeLight).IsChecked())
	}
	m.SetThemeMode("light")
	if !mustItem(menuIDViewThemeLight).IsChecked() || mustItem(menuIDViewThemeDark).IsChecked() {
		t.Fatalf("代码侧切换浅色模式后菜单单选态未同步，light=%v dark=%v",
			mustItem(menuIDViewThemeLight).IsChecked(), mustItem(menuIDViewThemeDark).IsChecked())
	}

	// 4. 校验检查更新徽标联动（有新版本 / 下载中 / 待重启）
	checkItem := mustItem(menuIDAppCheckUpdate)
	if checkItem.Badge != "" {
		t.Fatalf("初始检查更新徽标应为空，实际=%q", checkItem.Badge)
	}
	m.applyUpdateStatus(UpdateStatus{Enabled: true, Available: "0.2.0"})
	if checkItem.Badge != "有新版本" {
		t.Fatalf("发现新版本后徽标应为「有新版本」，实际=%q", checkItem.Badge)
	}
	m.updateDownloadingSig.Set(true)
	m.syncMenu()
	if checkItem.Badge != "下载中" {
		t.Fatalf("下载更新中徽标应为「下载中」，实际=%q", checkItem.Badge)
	}
	m.updateDownloadingSig.Set(false)
	m.applyUpdateStatus(UpdateStatus{Enabled: true, Available: "0.2.0", Installed: true, InstalledVersion: "0.2.0"})
	if checkItem.Badge != "待重启" {
		t.Fatalf("安装完成后徽标应为「待重启」，实际=%q", checkItem.Badge)
	}

	// 5. 校验帮助菜单外链与 Dock 菜单基本项
	mustItem(menuIDHelpGitHub).Click(nil, nil)
	mustItem(menuIDHelpIssues).Click(nil, nil)
	if len(openedURLs) != 2 || !strings.Contains(openedURLs[0], "github.com/") || !strings.HasSuffix(openedURLs[1], "/issues") {
		t.Fatalf("帮助菜单外链异常: %+v", openedURLs)
	}
	if len(ctrl.DockMenu().Items()) < 5 {
		t.Fatalf("Dock 菜单项数量过少: %d", len(ctrl.DockMenu().Items()))
	}
	if showCount == 0 {
		t.Fatal("菜单交互应调用 showWindowFn 唤起主窗口")
	}

	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

func TestComposeMarkdownToolbarAndDraftButton(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 打开新建邮件弹窗：Markdown 工具栏应默认展开（不再有顶部「格式」切换按钮），附件在工具栏内，存草稿在发送旁
	m.OpenCompose("alex@studio.dev", "工具栏验收", "")
	m.composeAttachments.Set([]mail.OutgoingAttachment{
		{Path: "/tmp/spec.pdf", Filename: "spec.pdf", Size: 2048},
	})
	tt.Advance(300 * time.Millisecond)

	// 验证 Markdown 工具栏格式片段插入（无需先点开关即可直接使用）
	m.InsertComposeFormat("\n## 标题\n")
	m.InsertComposeFormat("**加粗文字**")
	m.InsertComposeFormat("\n- [ ] 待办事项\n")
	body := m.composeBody.Peek()
	if !strings.Contains(body, "## 标题") || !strings.Contains(body, "**加粗文字**") || !strings.Contains(body, "- [ ] 待办事项") {
		t.Fatalf("Markdown 工具栏插入内容异常: %q", body)
	}

	// 验证顶部右侧「存草稿」按钮可直接点击保存并关闭弹窗
	if err := tt.Click("存草稿"); err != nil {
		t.Fatalf("点击右侧「存草稿」按钮失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if m.composeOpen.Peek() {
		t.Fatal("点击「存草稿」后撰写弹窗应关闭")
	}

	assertZeroSignalViolations(t, tt)
}

func TestRedesignedCommandPaletteAndZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)

	// 打开快捷命令面板并输入过滤词
	m.palette.Open.Set(true)
	tt.Advance(250 * time.Millisecond)
	m.palette.Query.Set("设置")
	tt.Advance(200 * time.Millisecond)

	// 点击「打开设置」应关闭命令面板并打开设置窗口，同时自动清空检索词
	if err := tt.Click("打开设置"); err != nil {
		t.Fatalf("点击命令面板「打开设置」失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if m.palette.Open.Peek() {
		t.Fatal("执行命令后快捷命令面板应自动关闭")
	}
	if !m.settingsOpen.Peek() {
		t.Fatal("执行「打开设置」后设置窗口应已打开")
	}
	if m.palette.Query.Peek() != "" {
		t.Fatalf("关闭命令面板后检索词应清空，实际=%q", m.palette.Query.Peek())
	}

	assertZeroSignalViolations(t, tt)
}

func TestPerAccountSignaturesAndComposeSync(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)

	accts := m.accounts.Peek()
	if len(accts) < 2 {
		t.Fatalf("演示模式应至少包含 2 个邮箱账号，实际=%d", len(accts))
	}
	acctA, acctB := accts[0], accts[1]

	// 1. 在设置页为账号 A 配置签名并保存，应自动默认开启；账号 B 保持未配置
	m.OpenSignatureSettings(acctA.ID)
	tt.Advance(200 * time.Millisecond)
	m.signatureText.Set("Alex Chen\n中移物联网")
	m.SaveSignature()
	tt.Advance(200 * time.Millisecond)

	cfgA, okA := m.AccountSignatureFor(acctA.ID)
	if !okA || !cfgA.Enabled || cfgA.Text != "Alex Chen\n中移物联网" {
		t.Fatalf("首次为账号 A 保存签名应自动默认开启，实际 ok=%v cfg=%+v", okA, cfgA)
	}
	if _, okB := m.AccountSignatureFor(acctB.ID); okB {
		t.Fatal("账号 B 未配置签名，不应受账号 A 影响")
	}
	m.settingsOpen.Set(false)

	// 2. 使用账号 A 打开写邮件弹窗，应默认开启并自动附加账号 A 签名
	m.activeAccountID.Set(acctA.ID)
	m.OpenCompose("partner@example.com", "合作推进", "你好，请查收附件。")
	tt.Advance(250 * time.Millisecond)
	if !m.composeSigEnabled.Peek() || !strings.Contains(m.composeBody.Peek(), "Alex Chen\n中移物联网") {
		t.Fatalf("账号 A 写邮件应默认开启并附加专属签名，sigOn=%v body=%q", m.composeSigEnabled.Peek(), m.composeBody.Peek())
	}

	// 3. 撰写窗内临时关闭签名应精准移除签名块，且不修改账号 A 的全局默认开启设置
	m.ToggleComposeSignatureInline()
	tt.Advance(150 * time.Millisecond)
	if m.composeSigEnabled.Peek() || strings.Contains(m.composeBody.Peek(), "Alex Chen") {
		t.Fatalf("临时关闭签名后应干净移除签名块，sigOn=%v body=%q", m.composeSigEnabled.Peek(), m.composeBody.Peek())
	}
	if cfgAgain, _ := m.AccountSignatureFor(acctA.ID); !cfgAgain.Enabled {
		t.Fatal("单封邮件临时关闭签名不应污染账号全局默认开启状态")
	}
	// 再切回开启
	m.ToggleComposeSignatureInline()
	if !m.composeSigEnabled.Peek() || !strings.Contains(m.composeBody.Peek(), "Alex Chen\n中移物联网") {
		t.Fatalf("重新开启签名应恢复附加账号 A 签名，body=%q", m.composeBody.Peek())
	}

	// 4. 点击撰写窗内的发件人下拉触发器应弹出账号选择菜单，选择未配置签名的账号 B 后自动剥离旧签名并收起菜单
	if err := tt.Click(acctA.Email); err != nil {
		t.Fatalf("点击发件人下拉触发器失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if !m.composeFromMenuOpen.Peek() {
		t.Fatal("点击发件人后应展开发件账号下拉选择菜单")
	}
	if err := tt.Click(acctB.Email); err != nil {
		t.Fatalf("在发件人下拉菜单中点击账号 B 失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.composeFromMenuOpen.Peek() {
		t.Fatal("选中发件账号后应自动收起下拉选择菜单")
	}
	if m.composeFromID.Peek() != acctB.ID {
		t.Fatalf("切换发件账号后应为 %s，实际=%s", acctB.ID, m.composeFromID.Peek())
	}
	if m.composeSigEnabled.Peek() || strings.Contains(m.composeBody.Peek(), "Alex Chen") {
		t.Fatalf("切到未配置签名的账号 B 后应剥离旧签名，sigOn=%v body=%q", m.composeSigEnabled.Peek(), m.composeBody.Peek())
	}

	// 5. 未配置签名的账号点击撰写窗签名按钮，应直接跳转设置页并选中账号 B
	m.ToggleComposeSignatureInline()
	tt.Advance(200 * time.Millisecond)
	if !m.settingsOpen.Peek() || m.settingsTab.Peek() != "compose" || m.sigEditAccountID.Peek() != acctB.ID {
		t.Fatalf("点击未配置签名的账号应直达设置页并选中 %s，实际 open=%v tab=%q acct=%q",
			acctB.ID, m.settingsOpen.Peek(), m.settingsTab.Peek(), m.sigEditAccountID.Peek())
	}

	assertZeroSignalViolations(t, tt)
}

func TestWindowsTitleBarInsetBrandAndShortcuts(t *testing.T) {
	orig := platformOverride
	t.Cleanup(func() { platformOverride = orig })

	// 1. Windows 平台：验证 TitleBarHeight、右上角三键安全避让、左上角 Plume 标识及 Ctrl 快捷键文案
	platformOverride = "windows"
	m := NewMailModel(nil, true)
	winOpts := buildInitialWindowOptionsForDisplays(m, nil, mygo.Display{})
	if winOpts.TitleBarHeight != winTitleBarHeight {
		t.Fatalf("Windows 窗口 TitleBarHeight 应为 %d，实际=%d", winTitleBarHeight, winOpts.TitleBarHeight)
	}

	const winW float32 = 1320
	tt := myui.NewTester(BuildAppView(m), winW, 880)
	tt.SetScale(2)
	tt.Advance(300 * time.Millisecond)

	// 右上角 AI 摘要按钮右边缘必须严格位于 MyGo Windows 三键区（宽 138 DIP）左侧，彻底消除重叠误触
	aiRect, ok := tt.Find("AI 摘要")
	if !ok {
		t.Fatal("Windows 界面中应能定位到「AI 摘要」按钮")
	}
	if rightEdge := aiRect.X + aiRect.W; rightEdge > winW-138 {
		t.Fatalf("Windows 下「AI 摘要」按钮右边缘 %.1f 超出安全区 %.1f，将与原生三键重叠", rightEdge, winW-138)
	}

	// 左上角应显示 Plume 品牌标识
	if _, ok := tt.Find("Plume"); !ok {
		t.Fatal("Windows 左上角标题安全区应显示 Plume 标识")
	}

	// 打开更多操作菜单：命令面板快捷键应显示 Ctrl+K 而非 ⌘K
	m.moreMenuOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("Ctrl+K"); !ok {
		t.Fatal("Windows 下更多操作菜单应显示 Ctrl+K")
	}
	if _, ok := tt.Find("⌘K"); ok {
		t.Fatal("Windows 下更多操作菜单不应出现 ⌘K")
	}
	m.moreMenuOpen.Set(false)

	// 打开命令面板：快捷键徽章应显示 Ctrl 而非 ⌘
	m.palette.Open.Set(true)
	tt.Advance(250 * time.Millisecond)
	if _, ok := tt.Find("Ctrl"); !ok {
		t.Fatal("Windows 下命令面板快捷键徽章应显示 Ctrl")
	}
	if _, ok := tt.Find("⌘"); ok {
		t.Fatal("Windows 下命令面板不应出现 ⌘ 符号")
	}
	m.palette.Open.Set(false)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 2. macOS 平台：验证保持默认 TitleBarHeight 与 ⌘ 快捷键文案
	platformOverride = "darwin"
	if got := buildInitialWindowOptionsForDisplays(m, nil, mygo.Display{}).TitleBarHeight; got != 0 {
		t.Fatalf("macOS 窗口 TitleBarHeight 应保持 0，实际=%d", got)
	}
	if got := primaryShortcutLabel("K"); got != "⌘K" {
		t.Fatalf("macOS 快捷键文案应为 ⌘K，实际=%q", got)
	}
	if toks := primaryModifierTokens("N"); len(toks) != 2 || toks[0] != "⌘" || toks[1] != "N" {
		t.Fatalf("macOS 键帽应为 [⌘ N]，实际=%v", toks)
	}
}

func TestThreadAndSenderAggregationAccordionAndZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	m.markReadOnOpen.Set(true)
	var loadedHTMLs []string
	m.onLoadHTML = func(rawHTML string, _ bool) {
		loadedHTMLs = append(loadedHTMLs, rawHTML)
	}

	now := time.Now()
	msgs := []mail.Message{
		{
			ID:           "a1:ms:3",
			AccountID:    "acct-163",
			AccountLabel: "163",
			FromName:     "Microsoft 帐户团队",
			FromEmail:    "account-security-noreply@accountprotection.microsoft.com",
			To:           []string{"c842869737@163.com"},
			Subject:      "连接到 Microsoft 帐户的新应用",
			BodyText:     "Violentmonkey 已连接到 Microsoft 帐户",
			BodyHTML:     "<p>Violentmonkey HTML</p>",
			Date:         now,
			Unread:       true,
			FolderRole:   mail.RoleInbox,
			FolderIDs:    []string{"INBOX"},
		},
		{
			ID:           "a1:ms:2",
			AccountID:    "acct-163",
			AccountLabel: "163",
			FromName:     "Microsoft 帐户团队",
			FromEmail:    "account-security-noreply@accountprotection.microsoft.com",
			To:           []string{"c842869737@163.com"},
			Subject:      "已添加 Microsoft 帐户安全信息",
			BodyText:     "已添加新的安全信息",
			BodyHTML:     "<p>Security Info HTML</p>",
			Date:         now.Add(-2 * time.Hour),
			Unread:       true,
			FolderRole:   mail.RoleInbox,
			FolderIDs:    []string{"INBOX"},
		},
		{
			ID:           "a1:ms:1",
			AccountID:    "acct-163",
			AccountLabel: "163",
			FromName:     "Microsoft 帐户团队",
			FromEmail:    "account-security-noreply@accountprotection.microsoft.com",
			To:           []string{"c842869737@163.com"},
			Subject:      "你的一次性代码",
			BodyText:     "你的一次性代码为 123456",
			Date:         now.Add(-24 * time.Hour),
			Unread:       false,
			FolderRole:   mail.RoleInbox,
			FolderIDs:    []string{"INBOX"},
		},
		{
			ID:           "a1:th:2",
			AccountID:    "acct-work",
			AccountLabel: "工作",
			FromName:     "李明",
			FromEmail:    "lm@example.com",
			To:           []string{"me@example.com"},
			Subject:      "Re: 季度发布计划",
			BodyText:     "最新补充：周五前冻结代码。",
			Date:         now.Add(-30 * time.Minute),
			Unread:       false,
			FolderRole:   mail.RoleInbox,
			FolderIDs:    []string{"INBOX"},
		},
		{
			ID:           "a1:th:1",
			AccountID:    "acct-work",
			AccountLabel: "工作",
			FromName:     "王芳",
			FromEmail:    "wf@example.com",
			To:           []string{"me@example.com"},
			Subject:      "季度发布计划",
			BodyText:     "初版季度发布排期如下。",
			Date:         now.Add(-4 * time.Hour),
			Unread:       false,
			FolderRole:   mail.RoleInbox,
			FolderIDs:    []string{"INBOX"},
		},
	}
	m.messages.Set(msgs)
	m.SetGroupByThread(true)
	m.SelectMessage("a1:th:2")

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 1. 验证按主题会话聚合：同主题 2 封合并为 1 行，默认展开最新一封，下面折叠排列历史封
	g := m.selectedGroup.Peek()
	if g == nil || g.Kind != GroupThread || len(g.Messages) != 2 {
		t.Fatalf("应命中按主题会话聚合组且含 2 封邮件，实际=%+v", g)
	}
	if g.Messages[0].ID != "a1:th:2" || g.Messages[1].ID != "a1:th:1" {
		t.Fatalf("会话组内应按时间降序排列，实际=%s, %s", g.Messages[0].ID, g.Messages[1].ID)
	}
	if m.expandedReaderID.Peek() != "a1:th:2" {
		t.Fatalf("会话聚合默认应展开最新一封 a1:th:2，实际=%q", m.expandedReaderID.Peek())
	}

	// 手风琴点击下方折叠的历史邮件，应切换展开该封并收起上一封，左侧列表选中行不变
	if err := tt.Click("展开邮件：季度发布计划"); err != nil {
		t.Fatalf("点击折叠的历史邮件失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if m.expandedReaderID.Peek() != "a1:th:1" {
		t.Fatalf("手风琴点击后应展开 a1:th:1，实际=%q", m.expandedReaderID.Peek())
	}
	if m.selectedID.Peek() != "a1:th:2" {
		t.Fatalf("手风琴切换不应改变左侧聚合代表行选中态，实际=%q", m.selectedID.Peek())
	}
	if cur := m.selectedMessage.Peek(); cur == nil || cur.ID != "a1:th:1" {
		t.Fatalf("当前操作目标 selectedMessage 应切到展开的 a1:th:1，实际=%+v", cur)
	}

	// 点击展开卡片顶部「收起详情 / 详情」应只切换元数据卡片，不收起整封邮件
	prevMeta := m.metaExpanded.Peek()
	if err := tt.Click("切换详情：季度发布计划"); err != nil {
		t.Fatalf("点击详情切换按钮失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if m.metaExpanded.Peek() == prevMeta {
		t.Fatal("点击详情按钮后应切换 metaExpanded 状态")
	}
	if m.expandedReaderID.Peek() != "a1:th:1" {
		t.Fatalf("点击详情按钮不应收起邮件卡片，实际 expandedReaderID=%q", m.expandedReaderID.Peek())
	}

	// 点击展开卡片顶部空白/头部区域，应直接收起当前卡片，且不会误触打开往来邮件弹窗
	if err := tt.Click("展开头部：季度发布计划"); err != nil {
		t.Fatalf("点击展开卡片头部区域失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if m.expandedReaderID.Peek() != "" {
		t.Fatalf("点击展开卡片头部区域后应收起卡片，实际=%q", m.expandedReaderID.Peek())
	}
	if m.contactDialogOpen.Peek() {
		t.Fatal("点击展开卡片头部区域不应弹出往来邮件弹窗")
	}

	// 2. 验证按发件人聚合（不同主题合并成「xxx 的所有邮件」）
	m.ToggleAggregateSender(msgs[0])
	tt.Advance(200 * time.Millisecond)
	m.SelectMessage("a1:ms:3")
	tt.Advance(200 * time.Millisecond)

	sg := m.selectedGroup.Peek()
	if sg == nil || sg.Kind != GroupSender || len(sg.Messages) != 3 {
		t.Fatalf("开启发件人聚合后应合并同发件人不同主题共 3 封邮件，实际=%+v", sg)
	}
	if sg.Messages[0].ID != "a1:ms:3" || sg.Messages[1].ID != "a1:ms:2" || sg.Messages[2].ID != "a1:ms:1" {
		t.Fatalf("发件人聚合组应按时间降序排列，实际=%v", []string{sg.Messages[0].ID, sg.Messages[1].ID, sg.Messages[2].ID})
	}
	if m.expandedReaderID.Peek() != "a1:ms:3" {
		t.Fatalf("发件人聚合默认应展开最新一封 a1:ms:3，实际=%q", m.expandedReaderID.Peek())
	}
	// 打开聚合组仅标记展开的第 1 封已读，第 2 封未展开仍保留未读状态
	if sg.Messages[0].Unread {
		t.Fatal("默认展开的第 1 封邮件应已标为已读")
	}
	if !sg.Messages[1].Unread {
		t.Fatal("尚未展开的历史邮件 a1:ms:2 应保持未读状态")
	}

	// 展开第 2 封未读历史邮件：应立即标为已读并触发 HTML 正文加载
	prevHTMLLoads := len(loadedHTMLs)
	if err := tt.Click("展开邮件：已添加 Microsoft 帐户安全信息"); err != nil {
		t.Fatalf("点击展开第 2 封历史邮件失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.expandedReaderID.Peek() != "a1:ms:2" {
		t.Fatalf("点击后应展开 a1:ms:2，实际=%q", m.expandedReaderID.Peek())
	}
	if sgAfter := m.selectedGroup.Peek(); sgAfter == nil || sgAfter.Messages[1].Unread {
		t.Fatal("展开未读历史邮件 a1:ms:2 后应立即标为已读")
	}
	if len(loadedHTMLs) <= prevHTMLLoads || !strings.Contains(loadedHTMLs[len(loadedHTMLs)-1], "Security Info HTML") {
		t.Fatalf("切换展开 HTML 历史邮件应刷新单例 WebView，实际加载记录=%v", loadedHTMLs)
	}

	// 3. 验证设置页「阅读与聚合」列出已聚合发件人且零信号违规
	m.settingsTab.Set("reading")
	m.settingsOpen.Set(true)
	tt.Advance(200 * time.Millisecond)
	if items := m.AggregatedSenderItems(); len(items) != 1 {
		t.Fatalf("已聚合发件人列表应有 1 项，实际=%+v", items)
	}
	m.settingsOpen.Set(false)
	tt.Advance(150 * time.Millisecond)

	// 4. 取消发件人聚合后列表恢复为 3 封独立邮件（加上会话组的 1 项共 4 项）
	m.ToggleAggregateSender(msgs[0])
	tt.Advance(200 * time.Millisecond)
	if got := m.filteredMessages.Peek(); len(got) != 4 {
		t.Fatalf("取消发件人聚合后列表应恢复为 4 项（3 封独立 + 1 个会话组），实际=%d", len(got))
	}

	assertZeroSignalViolations(t, tt)
}

func TestAggregatedGroupContextDeleteAndBatchExpansion(t *testing.T) {
	m := NewMailModel(nil, true)
	m.groupByThread.Set(true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(150 * time.Millisecond)

	now := time.Now()
	msgs := []mail.Message{
		{
			ID: "a1:agg:3", RemoteID: "INBOX 3", AccountID: "a1", Provider: mail.ProviderDemo,
			FromName: "GitHub", FromEmail: "notifications@github.com",
			Subject: "PR #3 merged", BodyText: "b3", Date: now.Add(-1 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:agg:2", RemoteID: "INBOX 2", AccountID: "a1", Provider: mail.ProviderDemo,
			FromName: "GitHub", FromEmail: "notifications@github.com",
			Subject: "PR #2 review", BodyText: "b2", Date: now.Add(-2 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:agg:1", RemoteID: "INBOX 1", AccountID: "a1", Provider: mail.ProviderDemo,
			FromName: "GitHub", FromEmail: "notifications@github.com",
			Subject: "Issue #1 opened", BodyText: "b1", Date: now.Add(-3 * time.Minute),
			Unread: false, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:th:2", RemoteID: "INBOX 22", ThreadID: "th-del", AccountID: "a1", Provider: mail.ProviderDemo,
			FromName: "Alice", FromEmail: "alice@example.com",
			Subject: "Re: 发布计划", BodyText: "t2", Date: now.Add(-4 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:th:1", RemoteID: "INBOX 21", ThreadID: "th-del", AccountID: "a1", Provider: mail.ProviderDemo,
			FromName: "Bob", FromEmail: "bob@example.com",
			Subject: "发布计划", BodyText: "t1", Date: now.Add(-5 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
	}
	m.messages.Set(msgs)
	m.ToggleAggregateSender(msgs[0])
	tt.Advance(200 * time.Millisecond)

	// 1. 列表应折叠为 2 行：GitHub 3 封聚合组 + 发布计划 2 封会话组
	rows := m.filteredMessages.Peek()
	if len(rows) != 2 {
		t.Fatalf("期望列表折叠为 2 个聚合组，实际=%d", len(rows))
	}
	if targets := m.TargetMessagesFor(rows[0]); len(targets) != 3 {
		t.Fatalf("右键 GitHub 聚合组应命中全部 3 封邮件，实际=%d", len(targets))
	}

	// 2. 删除 GitHub 聚合组 -> 3 封全部移至废纸篓，收件箱只剩会话组
	m.DeleteMessages(rows[0])
	tt.Advance(200 * time.Millisecond)
	remRows := m.filteredMessages.Peek()
	if len(remRows) != 1 || remRows[0].ID != "a1:th:2" {
		t.Fatalf("删除聚合组后收件箱应仅剩会话组 a1:th:2，实际=%+v", remRows)
	}
	deletedCount := 0
	for _, msg := range m.messages.Peek() {
		if strings.HasPrefix(msg.ID, "a1:agg:") && msg.Deleted {
			deletedCount++
		}
	}
	if deletedCount != 3 {
		t.Fatalf("GitHub 聚合组内全部 3 封邮件均应标为已删除，实际=%d", deletedCount)
	}

	// 3. 彻底删除会话聚合组 -> 组内 2 封均从列表彻底移除
	m.PermanentDeleteMessages(remRows[0])
	tt.Advance(200 * time.Millisecond)
	if got := m.filteredMessages.Peek(); len(got) != 0 {
		t.Fatalf("彻底删除会话聚合组后收件箱应为空，实际=%d", len(got))
	}
	for _, msg := range m.messages.Peek() {
		if strings.HasPrefix(msg.ID, "a1:th:") {
			t.Fatalf("会话聚合组内所有邮件应已被彻底移除，仍残留=%s", msg.ID)
		}
	}

	assertZeroSignalViolations(t, tt)
}

func TestNewMailNotifyChannelRoutingAndMacOSPlacement(t *testing.T) {
	// 1. 校验前后台智能分流规则：双开时前台仅应用内弹窗、后台仅系统通知；单开时严格按单项投递
	cases := []struct {
		name         string
		notifyOn     bool
		sysOn        bool
		sysSupported bool
		inAppOn      bool
		windowActive bool
		wantInApp    bool
		wantSys      bool
	}{
		{"总开关关闭", false, true, true, true, true, false, false},
		{"双开且窗口前台活跃_仅弹应用内卡片", true, true, true, true, true, true, false},
		{"双开且窗口后台未聚焦_仅推系统通知", true, true, true, true, false, false, true},
		{"仅开系统通知_前台也发系统通知", true, true, true, false, true, false, true},
		{"仅开系统通知_后台发系统通知", true, true, true, false, false, false, true},
		{"仅开应用内弹窗_前台弹卡片", true, false, true, true, true, true, false},
		{"仅开应用内弹窗_后台弹卡片", true, false, true, true, false, true, false},
		{"双开但环境不支持系统通知_退回应用内卡片", true, true, false, true, false, true, false},
	}
	for _, tc := range cases {
		gotInApp, gotSys := resolveNewMailNotifyChannels(tc.notifyOn, tc.sysOn, tc.sysSupported, tc.inAppOn, tc.windowActive)
		if gotInApp != tc.wantInApp || gotSys != tc.wantSys {
			t.Fatalf("%s: got=(inApp=%v, sys=%v), want=(inApp=%v, sys=%v)",
				tc.name, gotInApp, gotSys, tc.wantInApp, tc.wantSys)
		}
	}

	orig := platformOverride
	t.Cleanup(func() { platformOverride = orig })

	sampleEv := mail.NewMailEvent{
		Account: mail.AccountConfig{
			Label:    "163",
			Provider: mail.Provider163,
		},
		Messages: []mail.Message{
			{
				ID:        "notify-pos-1",
				FromName:  "kevinxc",
				FromEmail: "kevin@example.com",
				Subject:   "Re: test",
				Snippet:   "这是一封用于校验应用内通知卡片位置的测试邮件",
				Date:      time.Now(),
			},
		},
	}

	// 2. macOS 平台：应用内新邮件弹窗锚定在窗口右下角，彻底避开 macOS 屏幕右上角系统通知横幅
	platformOverride = "darwin"
	mMac := NewMailModel(nil, true)
	const winH float32 = 880
	ttMac := myui.NewTester(BuildAppView(mMac), 1320, winH)
	ttMac.Advance(200 * time.Millisecond)
	mMac.ShowNewMailPopup(sampleEv)
	ttMac.Advance(300 * time.Millisecond)

	rectMac, ok := ttMac.Find("实时推送已送达")
	if !ok {
		t.Fatal("macOS 下应渲染应用内新邮件弹窗")
	}
	if rectMac.Y < winH/2 {
		t.Fatalf("macOS 下应用内新邮件弹窗应位于窗口下半区（右下角）避让系统通知，实际 Y=%.1f (winH=%.1f)", rectMac.Y, winH)
	}

	// 当更新浮动卡片同时显示时，macOS 右下角新邮件弹窗应自动上移避让
	mMac.updateInstalledSig.Set(true)
	mMac.updateInstalledVerSig.Set("9.9.9")
	ttMac.Advance(300 * time.Millisecond)
	rectMacRaised, ok := ttMac.Find("实时推送已送达")
	if !ok {
		t.Fatal("更新卡片存在时应用内新邮件弹窗应保持可见")
	}
	if rectMacRaised.Y >= rectMac.Y-80 {
		t.Fatalf("更新卡片显示时 macOS 新邮件弹窗应明显上移避让，之前 Y=%.1f 之后 Y=%.1f", rectMac.Y, rectMacRaised.Y)
	}
	assertZeroSignalViolations(t, ttMac)

	// 3. Windows 平台：系统通知位于屏幕右下角，应用内新邮件弹窗保持在窗口右上角
	platformOverride = "windows"
	mWin := NewMailModel(nil, true)
	ttWin := myui.NewTester(BuildAppView(mWin), 1320, winH)
	ttWin.Advance(200 * time.Millisecond)
	mWin.ShowNewMailPopup(sampleEv)
	ttWin.Advance(300 * time.Millisecond)

	rectWin, ok := ttWin.Find("实时推送已送达")
	if !ok {
		t.Fatal("Windows 下应渲染应用内新邮件弹窗")
	}
	if rectWin.Y > winH/2 {
		t.Fatalf("Windows 下应用内新邮件弹窗应位于窗口上半区（右上角），实际 Y=%.1f (winH=%.1f)", rectWin.Y, winH)
	}
	assertZeroSignalViolations(t, ttWin)
}
