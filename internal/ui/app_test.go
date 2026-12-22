package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/ai"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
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

func TestListAppearancePreferences(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	m := NewMailModel(eng, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(400 * time.Millisecond)
	if !m.showListAvatars.Peek() || m.listServiceIcons.Peek() {
		t.Fatal("默认应显示头像和颜色标签")
	}
	m.OpenSettingsTab("general")
	tt.Advance(400 * time.Millisecond)
	for _, label := range []string{"显示发件人头像开关", "服务图标"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(300 * time.Millisecond)
	}
	m.CloseSettings()
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("所属邮箱"); !ok || m.showListAvatars.Peek() {
		t.Fatal("列表外观未切换")
	}
	// 隐藏头像进入多选模式后，勾选前后整行正文水平位置应保持稳定不跳动
	m.ToggleMultiSelectMode()
	tt.Advance(250 * time.Millisecond)
	beforeSel, ok := tt.Find("所属邮箱")
	if !ok {
		t.Fatal("多选模式下应仍显示所属邮箱服务图标")
	}
	m.ToggleSelectMessage("demo:craft")
	tt.Advance(250 * time.Millisecond)
	afterSel, ok := tt.Find("所属邮箱")
	if !ok || beforeSel.X != afterSel.X {
		t.Fatalf("隐藏头像多选勾选前后列表行水平位置发生跳动: %v → %v", beforeSel.X, afterSel.X)
	}
	m.ClearMultiSelection()
	tt.Advance(200 * time.Millisecond)

	// 验证侧边栏收起状态持久化
	m.ToggleSidebarCollapsed()
	tt.Advance(300 * time.Millisecond)
	prefs := st.LoadPrefs()
	if !prefs.HideListAvatars || !prefs.ListServiceIcons || !prefs.SidebarCollapsed {
		t.Fatalf("列表与侧栏偏好未保存: %+v", prefs)
	}
	restarted := NewMailModel(eng, true)
	if !restarted.sidebarCollapsed.Peek() {
		t.Fatal("重启后应恢复侧边栏收起状态")
	}
	assertZeroSignalViolations(t, tt)
}

func TestSidebarToggleAlignmentAcrossPlatforms(t *testing.T) {
	prev := platformOverride
	defer func() { platformOverride = prev }()

	for _, plat := range []string{"darwin", "windows"} {
		t.Run(plat, func(t *testing.T) {
			platformOverride = plat
			m := NewMailModel(nil, true)
			tt := myui.NewTester(BuildAppView(m), 1440, 900)
			tt.Advance(300 * time.Millisecond)

			for _, label := range []string{"收起侧边栏", "展开侧边栏"} {
				if err := tt.Click(label); err != nil {
					t.Fatalf("[%s] 点击 %s 失败: %v", plat, label, err)
				}
				tt.Advance(300 * time.Millisecond)
				nextLabel := "收起侧边栏"
				if m.sidebarCollapsed.Peek() {
					nextLabel = "展开侧边栏"
				}
				btn, ok := tt.Find(nextLabel)
				syncAll, ok2 := tt.Find("同步全部")
				if !ok || !ok2 {
					t.Fatalf("[%s] 找不到顶栏按钮: btn=%v syncAll=%v", plat, ok, ok2)
				}
				if btn.Y+btn.H/2 != syncAll.Y+syncAll.H/2 {
					t.Fatalf("[%s] %s 后侧栏切换按钮与同步全部未居中对齐: %v vs %v", plat, label, btn, syncAll)
				}
			}
			assertZeroSignalViolations(t, tt)
		})
	}

	// 验证 macOS 不同红绿灯安全区（macOS 15 / macOS 26 / 全屏隐藏红绿灯）通过 c.TitleBar() 动态响应
	t.Run("darwin-titlebar-dynamic", func(t *testing.T) {
		platformOverride = "darwin"
		m := NewMailModel(nil, true)
		tt := myui.NewTester(BuildAppView(m), 1440, 900)
		tt.Advance(200 * time.Millisecond)

		cases := []struct {
			name    string
			bar     myui.TitleBar
			wantX   float32
			minSort float32
		}{
			{name: "macos15", bar: myui.TitleBar{Height: 51, Left: 68}, wantX: 79, minSort: 115},
			{name: "macos26", bar: myui.TitleBar{Height: 51, Left: 79}, wantX: 90, minSort: 126},
			{name: "fullscreen", bar: myui.TitleBar{Height: 51, Left: 0}, wantX: 12, minSort: 60},
		}
		if err := tt.Click("收起侧边栏"); err != nil {
			t.Fatalf("收起侧边栏失败: %v", err)
		}
		tt.Advance(300 * time.Millisecond)

		for _, tc := range cases {
			tt.SetTitleBar(tc.bar)
			tt.Advance(50 * time.Millisecond)
			btn, ok := tt.Find("展开侧边栏")
			sortBtn, ok2 := tt.Find("排序方式")
			if !ok || !ok2 {
				t.Fatalf("[%s] 找不到顶栏控件: btn=%v sort=%v", tc.name, ok, ok2)
			}
			if btn.X != tc.wantX {
				t.Fatalf("[%s] 侧栏切换按钮 X 期望 %.1f，实际 %.1f", tc.name, tc.wantX, btn.X)
			}
			if sortBtn.X < tc.minSort {
				t.Fatalf("[%s] 收起态排序按钮位置过左可能与切换按钮重叠: sort.X=%.1f < %.1f (btn=%v)", tc.name, sortBtn.X, tc.minSort, btn)
			}
		}
		assertZeroSignalViolations(t, tt)
	})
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

	width := m.sidebarWidth.Peek()
	for _, label := range []string{"收起侧边栏", "展开侧边栏"} {
		before, _ := tt.Find("同步全部")
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(110 * time.Millisecond)
		mid, _ := tt.Find("同步全部")
		tt.Advance(140 * time.Millisecond)
		after, _ := tt.Find("同步全部")
		if mid.X <= min(before.X, after.X) || mid.X >= max(before.X, after.X) {
			t.Fatalf("%s 未平滑移动: %v → %v → %v", label, before.X, mid.X, after.X)
		}
		nextLabel := "收起侧边栏"
		if m.sidebarCollapsed.Peek() {
			nextLabel = "展开侧边栏"
		}
		button, ok := tt.Find(nextLabel)
		if !ok || button.Y+button.H/2 != after.Y+after.H/2 {
			t.Fatalf("侧栏切换按钮与同步全部按钮未居中对齐: %v, %v", button, after)
		}
		if m.sidebarCollapsed.Peek() != (label == "收起侧边栏") || m.sidebarWidth.Peek() != width {
			t.Fatalf("%s 后侧栏状态或宽度不正确", label)
		}
		if m.sidebarCollapsed.Peek() {
			// 收起后细图标栏应保留写邮件、同步、快捷视图及悬停邮箱子文件夹菜单
			if _, ok := tt.Find("写邮件"); !ok {
				t.Fatal("收起为细图标栏后应仍保留「写邮件」入口")
			}
			if _, ok := tt.Find("红旗邮件"); !ok {
				t.Fatal("收起为细图标栏后应仍保留系统视图图标入口")
			}
			if err := tt.Hover("邮箱：工作"); err != nil {
				t.Fatalf("悬停细栏邮箱图标失败: %v", err)
			}
			tt.Advance(300 * time.Millisecond)
			if err := tt.Click("工作：已发送"); err != nil {
				t.Fatalf("点击细栏悬停弹出的子文件夹失败: %v", err)
			}
			tt.Advance(200 * time.Millisecond)
			if m.activeScope.Peek() != ScopeAccountFolder || m.activeAccountID.Peek() != "demo-work" {
				t.Fatalf("点击细栏子文件夹后未切换到目标账号文件夹: scope=%v acct=%s", m.activeScope.Peek(), m.activeAccountID.Peek())
			}
			// 单击邮箱图标应直接切回该邮箱收件箱
			if err := tt.Click("邮箱：iCloud"); err != nil {
				t.Fatalf("单击细栏邮箱图标直达收件箱失败: %v", err)
			}
			tt.Advance(200 * time.Millisecond)
			if m.activeAccountID.Peek() != "demo-icloud" || m.activeFolderID.Peek() != "INBOX" {
				t.Fatalf("单击细栏邮箱图标未直达收件箱: acct=%s folder=%s", m.activeAccountID.Peek(), m.activeFolderID.Peek())
			}
			m.SelectQuickView(ViewAllInbox)
			tt.Advance(150 * time.Millisecond)
		}
	}
	// 左栏「同步」单击直接全局刷新，中栏「同步全部」独立保留
	if _, ok := tt.Find("同步全部"); !ok {
		t.Fatal("中栏应保留独立的「同步全部」按钮")
	}
	angle := m.refreshAngle.Peek()
	if err := tt.Click("同步"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if m.refreshAngle.Peek() != angle+360 {
		t.Fatalf("点击左栏同步应直接执行一次全局刷新，实际角度=%v (期望=%v)", m.refreshAngle.Peek(), angle+360)
	}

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
	if normalizeUpdatePolicy("auto_restart") != UpdatePolicyAutoRestart {
		t.Fatal("auto_restart 策略识别失败")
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

	// 2. 使用账号 A 打开写邮件弹窗，应默认开启独立签名块且正文框保持纯净不含 "--"
	m.activeAccountID.Set(acctA.ID)
	m.OpenCompose("partner@example.com", "合作推进", "你好，请查收附件。")
	tt.Advance(250 * time.Millisecond)
	if !m.composeSigEnabled.Peek() || m.composeSigText.Peek() != "Alex Chen\n中移物联网" {
		t.Fatalf("账号 A 写邮件应默认开启独立签名块，sigOn=%v sig=%q", m.composeSigEnabled.Peek(), m.composeSigText.Peek())
	}
	if strings.Contains(m.composeBody.Peek(), "--") {
		t.Fatalf("正文输入区不应混入原始 -- 分割符，body=%q", m.composeBody.Peek())
	}

	// 3. 撰写窗内临时关闭签名应精准隐藏独立签名块，且不修改账号 A 的全局默认开启设置
	m.ToggleComposeSignatureInline()
	tt.Advance(150 * time.Millisecond)
	if m.composeSigEnabled.Peek() || m.composeSigText.Peek() != "" {
		t.Fatalf("临时关闭签名后应隐藏独立签名块，sigOn=%v sig=%q", m.composeSigEnabled.Peek(), m.composeSigText.Peek())
	}
	if cfgAgain, _ := m.AccountSignatureFor(acctA.ID); !cfgAgain.Enabled {
		t.Fatal("单封邮件临时关闭签名不应污染账号全局默认开启状态")
	}
	// 再切回开启
	m.ToggleComposeSignatureInline()
	if !m.composeSigEnabled.Peek() || m.composeSigText.Peek() != "Alex Chen\n中移物联网" {
		t.Fatalf("重新开启签名应恢复账号 A 独立签名块，sig=%q", m.composeSigText.Peek())
	}

	// 4. 点击撰写窗内的发件人下拉触发器应弹出账号选择菜单，选择未配置签名的账号 B 后自动关闭签名并收起菜单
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
	if m.composeSigEnabled.Peek() || m.composeSigText.Peek() != "" {
		t.Fatalf("切到未配置签名的账号 B 后应隐藏旧签名块，sigOn=%v sig=%q", m.composeSigEnabled.Peek(), m.composeSigText.Peek())
	}

	// 5. 切回账号 A 并发送新建邮件：校验发出的 HTML 包含跨客户端 <hr> 分割线，纯文本兜底不含 "--"
	m.SelectComposeAccount(acctA.ID)
	tt.Advance(100 * time.Millisecond)
	m.SendComposedEmail(false)
	tt.Advance(150 * time.Millisecond)
	sentMsgs := m.messages.Peek()
	if len(sentMsgs) == 0 || !strings.Contains(sentMsgs[0].BodyHTML, "<hr ") || !strings.Contains(sentMsgs[0].BodyHTML, "Alex Chen") {
		t.Fatalf("带签名发出的新建邮件应自动生成含 <hr> 分割线的 HTML，实际=%q", sentMsgs[0].BodyHTML)
	}
	if strings.Contains(sentMsgs[0].BodyText, "--") {
		t.Fatalf("纯文本兜底段不应包含生硬的 --，实际=%q", sentMsgs[0].BodyText)
	}

	// 6. 未配置签名的账号 B 打开撰写并点击签名按钮，应直接跳转设置页并选中账号 B
	m.OpenCompose("partner@example.com", "测试", "")
	m.SelectComposeAccount(acctB.ID)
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

// TestActiveFolderSyncingIsolationAndEmptyPrompt 验证列表空态「正在同步该文件夹邮件…」严格绑定当前选中目录，
// 后台其他文件夹或账号正在同步时，不会误伤当前已为空的文件夹显示。
func TestActiveFolderSyncingIsolationAndEmptyPrompt(t *testing.T) {
	m := NewMailModel(nil, true)
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-work", Provider: mail.ProviderIMAP, Email: "work@example.com", Label: "工作"},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-work": {
			{ID: "INBOX", AccountID: "acct-work", Name: "收件箱", Role: mail.RoleInbox},
			{ID: "专网服务", AccountID: "acct-work", Name: "专网服务", Role: mail.RoleCustom},
			{ID: "员工服务", AccountID: "acct-work", Name: "员工服务", Role: mail.RoleCustom},
		},
	})
	m.messages.Set(nil)

	tt := myui.NewTester(BuildAppView(m), 1280, 820)
	tt.Advance(100 * time.Millisecond)

	// 模拟后台正在同步「专网服务」
	m.beginFolderSyncOp("acct-work", "专网服务")
	// 用户当前切到「员工服务」（空列表），不应被「专网服务」的同步态串台误导
	m.SelectAccountFolder("acct-work", "员工服务", "员工服务", mail.RoleCustom)
	tt.Advance(100 * time.Millisecond)

	if !m.syncing.Peek() {
		t.Fatal("全局 m.syncing 应为 true（后台有其他文件夹正在同步）")
	}
	if m.activeFolderSyncing.Peek() {
		t.Fatal("当前停留在「员工服务」时 activeFolderSyncing 不应受「专网服务」同步影响")
	}
	if _, ok := tt.Find("正在同步该文件夹邮件…"); ok {
		t.Fatal("其他文件夹同步期间，当前空目录不应误显示「正在同步该文件夹邮件…」")
	}
	if _, ok := tt.Find("该文件夹暂无邮件"); !ok {
		t.Fatal("未在同步的空目录应显示「该文件夹暂无邮件」")
	}

	// 切到真正正在同步中的「专网服务」，此时才应显示「正在同步该文件夹邮件…」
	m.SelectAccountFolder("acct-work", "专网服务", "专网服务", mail.RoleCustom)
	tt.Advance(100 * time.Millisecond)

	if !m.activeFolderSyncing.Peek() {
		t.Fatal("切到正在同步的「专网服务」后 activeFolderSyncing 应为 true")
	}
	if _, ok := tt.Find("正在同步该文件夹邮件…"); !ok {
		t.Fatal("正在同步且列表尚为空的当前目录应显示「正在同步该文件夹邮件…」")
	}

	m.endFolderSyncOp("acct-work", "专网服务", true)
	tt.Advance(100 * time.Millisecond)

	if m.syncing.Peek() || m.activeFolderSyncing.Peek() {
		t.Fatal("同步结束后全局与当前目录同步状态均应复位为 false")
	}
	assertZeroSignalViolations(t, tt)
}

// TestDeleteMessagesVisibleInBothQuickTrashAndAccountTrash 验证将邮件移入废纸篓后：
// 1. 原账号文件夹立即消失；
// 2. 顶部快捷视图「已删除」与该账号下的「已删除」文件夹均立即 0ms 可见。
func TestDeleteMessagesVisibleInBothQuickTrashAndAccountTrash(t *testing.T) {
	m := NewMailModel(nil, true)
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-work", Provider: mail.ProviderIMAP, Email: "work@example.com", Label: "工作"},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-work": {
			{ID: "INBOX", AccountID: "acct-work", Name: "收件箱", Role: mail.RoleInbox},
			{ID: "已删除", AccountID: "acct-work", Name: "已删除", Role: mail.RoleTrash},
			{ID: "综合部", AccountID: "acct-work", Name: "综合部", Role: mail.RoleCustom},
		},
	})
	m1 := mail.Message{
		ID:         "acct-work:综合部:1",
		AccountID:  "acct-work",
		RemoteID:   "综合部\x001",
		Provider:   mail.ProviderDemo,
		Subject:    "综合部待删邮件 1",
		Date:       time.Now(),
		FolderRole: mail.RoleCustom,
		FolderIDs:  []string{"综合部"},
	}
	m2 := mail.Message{
		ID:         "acct-work:综合部:2",
		AccountID:  "acct-work",
		RemoteID:   "综合部\x002",
		Provider:   mail.ProviderDemo,
		Subject:    "综合部待删邮件 2",
		Date:       time.Now().Add(-time.Minute),
		FolderRole: mail.RoleCustom,
		FolderIDs:  []string{"综合部"},
	}
	m.messages.Set([]mail.Message{m1, m2})

	m.SelectAccountFolder("acct-work", "综合部", "综合部", mail.RoleCustom)
	if got := len(m.filteredMessages.Peek()); got != 2 {
		t.Fatalf("删除前综合部应有 2 封邮件，实际=%d", got)
	}

	// 多选两封邮件并移至废纸篓
	m.selectedIDs.Set(map[string]bool{m1.ID: true, m2.ID: true})
	m.DeleteMessages(m1)

	if got := len(m.filteredMessages.Peek()); got != 0 {
		t.Fatalf("删除后原目录「综合部」应立即清空，实际剩余=%d", got)
	}

	// 1. 切到账号下的「已删除」文件夹应立即看到 2 封
	m.SelectAccountFolder("acct-work", "已删除", "已删除", mail.RoleTrash)
	if got := len(m.filteredMessages.Peek()); got != 2 {
		t.Fatalf("账号下「已删除」目录应立即显示刚移入的 2 封邮件，实际=%d", got)
	}

	// 2. 切到顶部快捷视图「已删除」也应立即看到 2 封
	m.SelectQuickView(ViewTrash)
	if got := len(m.filteredMessages.Peek()); got != 2 {
		t.Fatalf("顶部快捷视图「已删除」应立即显示刚移入的 2 封邮件，实际=%d", got)
	}
}

// TestTrashContextMenuShowsRestoreInsteadOfMoveToTrash 验证废纸篓中右键菜单将「移至废纸篓」替换为「移回收件箱」，
// 且点击后能立即还原回收件箱并保持零信号违规。
func TestTrashContextMenuShowsRestoreInsteadOfMoveToTrash(t *testing.T) {
	m := NewMailModel(nil, true)
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-work", Provider: mail.ProviderIMAP, Email: "work@example.com", Label: "工作"},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-work": {
			{ID: "INBOX", AccountID: "acct-work", Name: "收件箱", Role: mail.RoleInbox},
			{ID: "已删除", AccountID: "acct-work", Name: "已删除", Role: mail.RoleTrash},
		},
	})
	trashMsg := mail.Message{
		ID:         "acct-work:已删除:1",
		AccountID:  "acct-work",
		RemoteID:   "已删除\x001",
		Provider:   mail.ProviderDemo,
		FromName:   "测试发件人",
		FromEmail:  "tester@example.com",
		Subject:    "废纸篓测试邮件",
		Date:       time.Now(),
		Deleted:    true,
		FolderRole: mail.RoleTrash,
		FolderIDs:  []string{"已删除"},
	}
	m.messages.Set([]mail.Message{trashMsg})
	m.SelectAccountFolder("acct-work", "已删除", "已删除", mail.RoleTrash)

	tt := myui.NewTester(BuildAppView(m), 1280, 820)
	tt.Advance(100 * time.Millisecond)

	m.contextMenu.Set(MailContextMenuState{
		Open:        true,
		X:           320,
		Y:           220,
		Msg:         trashMsg,
		TargetCount: 1,
	})
	tt.Advance(200 * time.Millisecond)

	if _, ok := tt.Find("移至废纸篓"); ok {
		t.Fatal("废纸篓中的邮件右键菜单不应再出现「移至废纸篓」")
	}
	if _, ok := tt.Find("移回收件箱"); !ok {
		t.Fatal("废纸篓中的邮件右键菜单应显示「移回收件箱」")
	}
	if _, ok := tt.Find("彻底删除"); !ok {
		t.Fatal("废纸篓中的邮件右键菜单应继续保留「彻底删除」")
	}

	m.RestoreMessages(trashMsg)
	tt.Advance(100 * time.Millisecond)

	if got := len(m.filteredMessages.Peek()); got != 0 {
		t.Fatalf("还原后废纸篓应清空，实际剩余=%d", got)
	}
	m.SelectAccountFolder("acct-work", "INBOX", "收件箱", mail.RoleInbox)
	if got := len(m.filteredMessages.Peek()); got != 1 {
		t.Fatalf("还原后收件箱应立即出现该邮件，实际=%d", got)
	}
	assertZeroSignalViolations(t, tt)
}

// TestSelectAllShortcutInFolderAndModalGuard 验证在文件夹内按 Cmd+A（或触发 selectAll 编辑菜单命令）
// 可一键全选当前列表邮件，按 Esc 清空多选，且弹窗打开时不会误触发列表全选。
func TestSelectAllShortcutInFolderAndModalGuard(t *testing.T) {
	m := NewMailModel(nil, true)
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-work", Provider: mail.ProviderIMAP, Email: "work@example.com", Label: "工作"},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-work": {
			{ID: "INBOX", AccountID: "acct-work", Name: "收件箱", Role: mail.RoleInbox},
			{ID: "学习发展", AccountID: "acct-work", Name: "学习发展", Role: mail.RoleCustom},
		},
	})
	now := time.Now()
	m.messages.Set([]mail.Message{
		{ID: "acct-work:学习发展:1", AccountID: "acct-work", Provider: mail.ProviderDemo, Subject: "课程通知 1", Date: now, FolderRole: mail.RoleCustom, FolderIDs: []string{"学习发展"}},
		{ID: "acct-work:学习发展:2", AccountID: "acct-work", Provider: mail.ProviderDemo, Subject: "课程通知 2", Date: now.Add(-time.Minute), FolderRole: mail.RoleCustom, FolderIDs: []string{"学习发展"}},
		{ID: "acct-work:学习发展:3", AccountID: "acct-work", Provider: mail.ProviderDemo, Subject: "课程通知 3", Date: now.Add(-2 * time.Minute), FolderRole: mail.RoleCustom, FolderIDs: []string{"学习发展"}},
		{ID: "acct-work:INBOX:9", AccountID: "acct-work", Provider: mail.ProviderDemo, Subject: "收件箱其他邮件", Date: now, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}},
	})
	m.SelectAccountFolder("acct-work", "学习发展", "学习发展", mail.RoleCustom)

	tt := myui.NewTester(BuildAppView(m), 1280, 820)
	tt.Advance(100 * time.Millisecond)

	// 1. 按 Cmd+A 全选当前「学习发展」文件夹中的 3 封邮件（不波及收件箱）
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Advance(100 * time.Millisecond)
	if got := len(m.selectedIDs.Peek()); got != 3 {
		t.Fatalf("Cmd+A 后应全选当前文件夹的 3 封邮件，实际=%d", got)
	}
	if _, ok := tt.Find("已选 3 封"); !ok {
		t.Fatal("Cmd+A 全选后应显示顶部多选工具栏「已选 3 封」")
	}

	// 2. 按 Esc 清空多选
	tt.Key(0, myui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if got := len(m.selectedIDs.Peek()); got != 0 {
		t.Fatalf("按 Esc 后应清空多选，实际剩余=%d", got)
	}

	// 3. 打开设置弹窗期间按 Cmd+A 不应误触发列表全选
	m.settingsOpen.Set(true)
	tt.Advance(100 * time.Millisecond)
	tt.Key(myui.Cmd, myui.KeyA)
	tt.Advance(100 * time.Millisecond)
	if got := len(m.selectedIDs.Peek()); got != 0 {
		t.Fatalf("弹窗打开时 Cmd+A 不应误触发列表全选，实际=%d", got)
	}
	m.settingsOpen.Set(false)
	tt.Advance(100 * time.Millisecond)

	// 4. 开启显式多选模式后，普通左键单击邮件应切换勾选并同步右侧预览，且不退出多选模式
	m.ToggleMultiSelectMode()
	tt.Advance(100 * time.Millisecond)
	if !m.IsMultiSelectActive() {
		t.Fatal("ToggleMultiSelectMode 应进入多选模式")
	}
	if _, ok := tt.Find("请选择邮件"); !ok {
		t.Fatal("刚开启多选模式未勾选邮件时应显示「请选择邮件」")
	}
	// 直接左键单击第 2 封邮件行：既被勾选又同步右侧预览
	if err := tt.Click("课程通知 2"); err != nil {
		t.Fatalf("应能左键点击「课程通知 2」邮件行: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if !m.selectedIDs.Peek()["acct-work:学习发展:2"] || m.selectedID.Peek() != "acct-work:学习发展:2" {
		t.Fatalf("多选态下左键单击应勾选并同步预览，selectedIDs=%v selectedID=%s", m.selectedIDs.Peek(), m.selectedID.Peek())
	}
	// 再左键单击第 3 封邮件行：累加勾选并切换右侧预览到第 3 封
	if err := tt.Click("课程通知 3"); err != nil {
		t.Fatalf("应能左键点击「课程通知 3」邮件行: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if len(m.selectedIDs.Peek()) != 2 || m.selectedID.Peek() != "acct-work:学习发展:3" {
		t.Fatalf("多选态下继续左键单击应累加勾选并预览，selectedIDs=%v selectedID=%s", m.selectedIDs.Peek(), m.selectedID.Peek())
	}
	// 再点击第 3 封取消勾选，仍应留在多选模式
	if err := tt.Click("课程通知 3"); err != nil {
		t.Fatalf("应能再次左键点击「课程通知 3」取消勾选: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	if !m.IsMultiSelectActive() || len(m.selectedIDs.Peek()) != 1 {
		t.Fatalf("多选态下取消勾选不应意外退出多选模式，active=%v selectedIDs=%v", m.IsMultiSelectActive(), m.selectedIDs.Peek())
	}
	// 点击多选条中的「全选」按钮应选中全部 3 封
	m.ToggleSelectAllFiltered()
	tt.Advance(100 * time.Millisecond)
	if len(m.selectedIDs.Peek()) != 3 {
		t.Fatalf("ToggleSelectAllFiltered 应全选 3 封，实际=%d", len(m.selectedIDs.Peek()))
	}
	// 验证「设置 -> 存储与清理」展示「打开目录」按钮
	m.OpenSettingsTab("storage")
	tt.Advance(150 * time.Millisecond)
	if _, ok := tt.Find("打开目录"); !ok {
		t.Fatal("设置 -> 存储与清理页面应展示「打开目录」按钮")
	}
	m.CloseSettings()
	tt.Advance(100 * time.Millisecond)

	assertZeroSignalViolations(t, tt)
}

// TestReplyComposePreservesHTMLTableQuoteAndLoadsPreview 验证回复含表格的 HTML 邮件时：
// 1. composeQuotedHTML 完整保留原始表格 HTML（不拍平、不截断）；
// 2. 打开撰写弹窗且开启附带原文时，自动触发 onLoadComposeQuoteHTML 渲染原 HTML；
// 3. 发送后生成的邮件同时保留完整表格 HTML，且零信号违规。
func TestReplyComposePreservesHTMLTableQuoteAndLoadsPreview(t *testing.T) {
	m := NewMailModel(nil, true)
	tableHTML := `<html><head><style>table{border-collapse:collapse;}</style></head><body><table><tr><th>指标</th><th>数值</th></tr><tr><td>工业数转</td><td>593.61</td></tr></table></body></html>`
	orig := mail.Message{
		ID:         "demo-table-1",
		AccountID:  "demo-1",
		Provider:   mail.ProviderDemo,
		FromName:   "产品团队",
		FromEmail:  "team@example.com",
		To:         []string{"me@example.com"},
		Subject:    "周报表格",
		BodyText:   "指标\n数值\n工业数转\n593.61",
		BodyHTML:   tableHTML,
		Date:       time.Now(),
		FolderRole: mail.RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}
	m.messages.Set([]mail.Message{orig})
	m.SelectMessage(orig.ID)

	var loadedQuoteHTML string
	m.onLoadComposeQuoteHTML = func(raw string, _ bool) {
		loadedQuoteHTML = raw
	}

	tt := myui.NewTester(BuildAppView(m), 1280, 820)
	tt.Advance(100 * time.Millisecond)

	m.OpenReplyCompose("回复全部", "收到，已核对。")
	tt.Advance(150 * time.Millisecond)

	if !strings.Contains(m.composeQuotedHTML.Peek(), "<table>") || !strings.Contains(m.composeQuotedHTML.Peek(), "593.61") {
		t.Fatalf("回复弹窗应完整保留原始表格 HTML，实际=%q", m.composeQuotedHTML.Peek())
	}
	if !strings.Contains(loadedQuoteHTML, "<table>") {
		t.Fatalf("打开回复弹窗时应触发 onLoadComposeQuoteHTML 加载原始表格 HTML，实际=%q", loadedQuoteHTML)
	}

	// 发送演示回复，校验生成的已发送邮件保留了完整表格 HTML
	m.SendComposedEmail(false)
	tt.Advance(150 * time.Millisecond)

	msgs := m.messages.Peek()
	if len(msgs) == 0 || !strings.Contains(msgs[0].BodyHTML, "<table>") || !strings.Contains(msgs[0].BodyHTML, "收到，已核对。") {
		t.Fatalf("发送后的回复邮件应同时包含回复正文与原始表格 HTML，实际=%+v", msgs[0].BodyHTML)
	}
	assertZeroSignalViolations(t, tt)
}

func TestAISettingsModelPickerAndKeyToggle(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1280, 860)
	tt.Advance(100 * time.Millisecond)

	m.settingsTab.Set("ai")
	m.settingsOpen.Set(true)
	tt.Advance(200 * time.Millisecond)

	// 1. 初始不应出现旧版外置「显示密钥」文本按钮，也不应展示预设推荐模型胶囊
	if err := tt.Click("显示密钥"); err == nil {
		t.Fatal("API Key 密钥切换已改为文本框内嵌眼睛图标，不应再存在外置「显示密钥」按钮")
	}
	if err := tt.Click("deepseek-reasoner"); err == nil {
		t.Fatal("未点击获取模型前列表应初始为空，不应预先展示预设模型胶囊")
	}

	// 2. 模拟远端拉取 48 个模型（超过旧版 36 个硬截断）
	models := make([]string, 0, 48)
	for i := 1; i <= 47; i++ {
		models = append(models, fmt.Sprintf("vendor/model-%02d", i))
	}
	models = append(models, "deepseek-v4-flash")
	m.aiAvailableModels.Set(models)
	tt.Advance(200 * time.Millisecond)

	// 3. 搜索过滤第 48 个模型并单选
	m.aiModelFilter.Set("v4-flash")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("deepseek-v4-flash"); err != nil {
		t.Fatalf("搜索后应展示并可单选拉取到的第 48 个模型: %v", err)
	}
	tt.Advance(120 * time.Millisecond)
	if m.aiModel.Peek() != "deepseek-v4-flash" {
		t.Fatalf("单选模型后应同步回填 aiModel，实际=%q", m.aiModel.Peek())
	}

	// 4. 搜索无命中时展示空态并支持清空搜索
	m.aiModelFilter.Set("not-exists-xyz")
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("清空搜索"); err != nil {
		t.Fatalf("无匹配时应支持点击「清空搜索」: %v", err)
	}
	tt.Advance(120 * time.Millisecond)
	if m.aiModelFilter.Peek() != "" {
		t.Fatalf("点击清空搜索后筛选词应为空，实际=%q", m.aiModelFilter.Peek())
	}

	// 5. 切换深色主题检查零信号违规
	tt.SetDark(true)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

// TestDeleteSelectsNextMessageForRapidDeletion 验证删除邮件后的默认选中策略：
// 1. 删除中间邮件自动顺延选中紧邻下一封，支持连续快速删除；
// 2. 删除末尾邮件回退选中上一封，删空后清空选中；
// 3. 删除非当前选中邮件时保持当前阅读焦点不变；
// 4. 多选批量删除与废纸篓彻底删除同样顺延选中下一封；
// 5. 聚合分组内删除单封时优先顺延同组下一封，同组删空后顺延至下一组。
func TestDeleteSelectsNextMessageForRapidDeletion(t *testing.T) {
	base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)
	makeMsg := func(id, subj, fromEmail string, offsetMin int, threadID string) mail.Message {
		return mail.Message{
			ID:         id,
			AccountID:  "acct-1",
			RemoteID:   "INBOX\x00" + id,
			Provider:   mail.ProviderDemo,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
			FromName:   fromEmail,
			FromEmail:  fromEmail,
			Subject:    subj,
			ThreadID:   threadID,
			Date:       base.Add(-time.Duration(offsetMin) * time.Minute),
		}
	}

	m := NewMailModel(nil, false)
	m.activeView.Set(ViewAllInbox)
	m.activeAccountID.Set("")
	m.activeFolderID.Set("")
	m.SetGroupByThread(false)

	msgs := []mail.Message{
		makeMsg("m1", "第一封", "a@example.com", 1, ""),
		makeMsg("m2", "第二封", "b@example.com", 2, ""),
		makeMsg("m3", "第三封", "c@example.com", 3, ""),
		makeMsg("m4", "第四封", "d@example.com", 4, ""),
	}
	m.messages.Set(msgs)
	m.SelectMessage("m2")

	// 1. 删除非当前选中的 m4，应保持当前焦点 m2 不变
	m.DeleteMessage("m4")
	if got := m.selectedID.Peek(); got != "m2" {
		t.Fatalf("删除非当前选中邮件后应保持焦点 m2，实际=%q", got)
	}

	// 重新还原 4 封，验证连续删除 m2 -> m3 -> m4 -> m1 -> 空
	m.messages.Set(msgs)
	m.SelectMessage("m2")
	m.DeleteMessage("m2")
	if got := m.selectedID.Peek(); got != "m3" {
		t.Fatalf("删除 m2 后应顺延选中下一封 m3，实际=%q", got)
	}
	if cur := m.selectedMessage.Peek(); cur == nil || cur.ID != "m3" {
		t.Fatalf("删除 m2 后阅读区应切到 m3，实际=%+v", cur)
	}

	m.DeleteSelected()
	if got := m.selectedID.Peek(); got != "m4" {
		t.Fatalf("继续删除 m3 后应顺延选中 m4，实际=%q", got)
	}

	m.DeleteSelected()
	if got := m.selectedID.Peek(); got != "m1" {
		t.Fatalf("删除末尾 m4 后应退选上一封 m1，实际=%q", got)
	}

	m.DeleteSelected()
	if got := m.selectedID.Peek(); got != "" {
		t.Fatalf("删空列表后应清空选中，实际=%q", got)
	}

	// 2. 多选批量删除 m2、m3，应顺延选中 m4
	m.messages.Set(msgs)
	m.SelectMessage("m2")
	m.selectedIDs.Set(map[string]bool{"m2": true, "m3": true})
	m.DeleteMessages(msgs[1])
	if got := m.selectedID.Peek(); got != "m4" {
		t.Fatalf("多选删除 m2/m3 后应顺延选中 m4，实际=%q", got)
	}

	// 3. 废纸篓中彻底删除中间项，应顺延选中下一封；删末尾退选上一封
	trashMsgs := []mail.Message{
		{ID: "t1", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleTrash, Deleted: true, Subject: "删1", Date: base.Add(-1 * time.Minute)},
		{ID: "t2", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleTrash, Deleted: true, Subject: "删2", Date: base.Add(-2 * time.Minute)},
		{ID: "t3", AccountID: "acct-1", Provider: mail.ProviderDemo, FolderRole: mail.RoleTrash, Deleted: true, Subject: "删3", Date: base.Add(-3 * time.Minute)},
	}
	m.activeView.Set(ViewTrash)
	m.messages.Set(trashMsgs)
	m.SelectMessage("t2")
	m.PermanentDeleteMessages(trashMsgs[1])
	if got := m.selectedID.Peek(); got != "t3" {
		t.Fatalf("彻底删除 t2 后应顺延选中 t3，实际=%q", got)
	}
	m.PermanentDeleteMessages(trashMsgs[2])
	if got := m.selectedID.Peek(); got != "t1" {
		t.Fatalf("彻底删除末尾 t3 后应退选上一封 t1，实际=%q", got)
	}

	// 4. 聚合分组内删除单封时优先顺延同组下一封，同组删空后再顺延至下一组
	m.activeView.Set(ViewAllInbox)
	m.SetGroupByThread(true)
	grouped := []mail.Message{
		makeMsg("g1-1", "同一会话", "a@example.com", 1, "th-1"),
		makeMsg("g1-2", "Re: 同一会话", "b@example.com", 2, "th-1"),
		makeMsg("g2-1", "下一封独立邮件", "c@example.com", 3, "th-2"),
	}
	m.messages.Set(grouped)
	m.SelectMessage("g1-1")
	m.DeleteMessage("g1-1")
	if got := m.selectedID.Peek(); got != "g1-2" {
		t.Fatalf("聚合组内删掉领头 g1-1 后应顺延选中同组 g1-2，实际=%q", got)
	}
	if cur := m.selectedMessage.Peek(); cur == nil || cur.ID != "g1-2" {
		t.Fatalf("聚合组内删掉领头 g1-1 后阅读区应切到 g1-2，实际=%+v", cur)
	}
	m.DeleteMessage("g1-2")
	if got := m.selectedID.Peek(); got != "g2-1" {
		t.Fatalf("聚合组删空后应顺延选中下一组 g2-1，实际=%q", got)
	}
}

func TestInlineImageProtocolHandler(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}

	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0x7f}, 1024)...)
	sum := sha256.Sum256(pngBytes)
	hash := hex.EncodeToString(sum[:])
	htmlWithImg := `<p>poster</p><img src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngBytes) + `">`

	msg := mail.Message{
		ID:         "acct-proto:INBOX:1",
		AccountID:  "acct-proto",
		RemoteID:   "INBOX\x001",
		Subject:    "协议直出测试",
		BodyHTML:   htmlWithImg,
		FolderRole: mail.RoleInbox,
		Date:       time.Now(),
	}
	db, err := mail.OpenMailDB(st.MailDBPath())
	if err != nil {
		t.Fatalf("OpenMailDB failed: %v", err)
	}
	if err := db.UpsertMessages([]mail.Message{msg}); err != nil {
		_ = db.Close()
		t.Fatalf("UpsertMessages failed: %v", err)
	}
	_ = db.Close()

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("mail.NewEngine failed: %v", err)
	}
	defer eng.Close()

	// 校验 LoadMessageHTMLForRender 返回紧凑占位符
	storedMsg := mail.Message{ID: msg.ID, BodyHTMLRef: "sqlite:" + msg.ID + "#2048"}
	renderHTML := eng.LoadMessageHTMLForRender(storedMsg)
	if !strings.Contains(renderHTML, mail.InlineImageRefPrefix+hash) || strings.Contains(renderHTML, "data:image/") {
		t.Fatalf("LoadMessageHTMLForRender 应返回紧凑占位符而非 Base64: %q", renderHTML)
	}

	h := newInlineImageHandler(eng)

	// 1. 合法 GET 请求应直接返回原始二进制、image/png 与强缓存头
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, mailWebViewBaseURL+"inline-img/"+hash, nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("expected image/png, got %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("expected no-store Cache-Control to avoid WebKit duplicate image cache bloat, got %q", cc)
	}
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("returned binary mismatch: got %d want %d", rec.Body.Len(), len(pngBytes))
	}

	// 2. 非法路径/哈希与非 GET 方法应拒绝
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, mailWebViewBaseURL+"inline-img/../../etc/passwd", nil))
	if recBad.Code != http.StatusNotFound {
		t.Fatalf("路径穿越请求应返回 404，实际=%d", recBad.Code)
	}
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, mailWebViewBaseURL+"inline-img/"+hash, nil))
	if recPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 请求应返回 405，实际=%d", recPost.Code)
	}
}

func TestAutoRestartUpdatePolicyFlow(t *testing.T) {
	m := NewMailModel(nil, true)
	m.autoRestartDelay = 40 * time.Millisecond

	restarted := make(chan struct{}, 4)
	upMgr := &UpdateManager{
		installed:        true,
		installedVersion: "0.2.0",
		restartFn: func() {
			restarted <- struct{}{}
		},
	}
	m.bindUpdater(upMgr)

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 1. 打开设置 → 关于，确认展示「自动更新并重启」策略选项
	m.OpenSettingsTab("about")
	tt.Advance(150 * time.Millisecond)
	if !tt.HasExactText("自动更新并重启") {
		t.Fatal("关于页更新策略列表应展示「自动更新并重启」选项")
	}

	// 2. 正在撰写邮件时切到「自动更新并重启」且有就绪版本，必须自动延后，绝不打断写信
	m.settingsOpen.Set(false)
	m.composeOpen.Set(true)
	tt.Advance(100 * time.Millisecond)

	m.SetUpdatePolicy(UpdatePolicyAutoRestart)
	upMgr.readyFn(UpdateStatus{
		Enabled:          true,
		Available:        "0.2.0",
		Installed:        true,
		InstalledVersion: "0.2.0",
	})
	tt.Advance(100 * time.Millisecond)
	if got := m.updateAutoRestartState.Peek(); got != autoRestartStateDeferred {
		t.Fatalf("撰写邮件期间自动重启应处于 deferred 延后态，实际=%q", got)
	}
	select {
	case <-restarted:
		t.Fatal("撰写邮件期间不得触发自动重启")
	case <-time.After(80 * time.Millisecond):
	}

	// 关闭撰写窗口后自动恢复安排并在缓冲结束后执行重启
	m.composeOpen.Set(false)
	tt.Advance(100 * time.Millisecond)
	if got := m.updateAutoRestartState.Peek(); got != autoRestartStateScheduled {
		t.Fatalf("关闭撰写窗口后应恢复 scheduled 自动重启态，实际=%q", got)
	}
	select {
	case <-restarted:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("关闭撰写窗口后应在缓冲期结束后触发自动重启")
	}

	// 3. 倒计时期间点击「稍后」应跳过当前版本，不再重复自动重启；直到出现更新版本才再次触发
	upMgr.mu.Lock()
	upMgr.installedVersion = "0.2.1"
	upMgr.mu.Unlock()
	upMgr.readyFn(UpdateStatus{
		Enabled:          true,
		Available:        "0.2.1",
		Installed:        true,
		InstalledVersion: "0.2.1",
	})
	tt.Advance(20 * time.Millisecond)
	if got := m.updateAutoRestartState.Peek(); got != autoRestartStateScheduled {
		t.Fatalf("0.2.1 就绪后应进入 scheduled 态，实际=%q", got)
	}
	m.deferAutoRestartForCurrentUpdate()
	tt.Advance(20 * time.Millisecond)
	if got := m.updateAutoRestartState.Peek(); got != autoRestartStateNone {
		t.Fatalf("点击稍后后应清空自动重启态，实际=%q", got)
	}
	// 再次收到同一版本 ready 通知不应再次打扰
	upMgr.readyFn(UpdateStatus{
		Enabled:          true,
		Available:        "0.2.1",
		Installed:        true,
		InstalledVersion: "0.2.1",
	})
	select {
	case <-restarted:
		t.Fatal("用户对 0.2.1 选择稍后后不应再次自动重启")
	case <-time.After(90 * time.Millisecond):
	}

	// 新版本 0.2.2 到来时应重新自动重启
	upMgr.mu.Lock()
	upMgr.installedVersion = "0.2.2"
	upMgr.mu.Unlock()
	upMgr.readyFn(UpdateStatus{
		Enabled:          true,
		Available:        "0.2.2",
		Installed:        true,
		InstalledVersion: "0.2.2",
	})
	select {
	case <-restarted:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("更新的 0.2.2 版本就绪后应自动触发重启")
	}

	// 4. 倒计时期间切走策略（改为 auto_download）必须立即取消待执行的自动重启
	upMgr.mu.Lock()
	upMgr.installedVersion = "0.2.3"
	upMgr.mu.Unlock()
	upMgr.readyFn(UpdateStatus{
		Enabled:          true,
		Available:        "0.2.3",
		Installed:        true,
		InstalledVersion: "0.2.3",
	})
	m.SetUpdatePolicy(UpdatePolicyAutoDownload)
	tt.Advance(20 * time.Millisecond)
	if got := m.updateAutoRestartState.Peek(); got != autoRestartStateNone {
		t.Fatalf("切离自动重启策略后应取消自动重启，实际=%q", got)
	}
	select {
	case <-restarted:
		t.Fatal("切离自动重启策略后不得再触发自动重启")
	case <-time.After(90 * time.Millisecond):
	}

	assertZeroSignalViolations(t, tt)
}

func TestClearCurrentFolderDoubleConfirmFlow(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	// 1. 收件箱严禁展示一键清空入口
	m.SelectQuickView(ViewAllInbox)
	tt.Advance(150 * time.Millisecond)
	if m.canClearCurrentFolder.Peek() {
		t.Fatal("收件箱不得允许一键清空")
	}

	// 2. 切到已归档目录，验证二次确认「全部移至废纸篓」
	msgs := append([]mail.Message(nil), m.messages.Peek()...)
	if len(msgs) < 2 {
		t.Fatalf("演示模式邮件数不足，实际=%d", len(msgs))
	}
	msgs[0].Archived = true
	msgs[0].Deleted = false
	msgs[1].Archived = true
	msgs[1].Deleted = false
	m.messages.Set(msgs)
	m.SelectQuickView(ViewArchive)
	tt.Advance(200 * time.Millisecond)
	if len(m.filteredMessages.Peek()) < 2 {
		t.Fatalf("已归档目录应至少有 2 封邮件，实际=%d", len(m.filteredMessages.Peek()))
	}
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("点击「清空」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("全部移至废纸篓"); err != nil {
		t.Fatalf("第一次点击「全部移至废纸篓」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if len(m.filteredMessages.Peek()) == 0 {
		t.Fatal("未二次确认前不应删除任何邮件")
	}
	if err := tt.Click("确认全部移至废纸篓"); err != nil {
		t.Fatalf("第二次确认移至废纸篓失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if len(m.filteredMessages.Peek()) != 0 {
		t.Fatalf("移至废纸篓后已归档列表应为空，实际剩余=%d", len(m.filteredMessages.Peek()))
	}

	// 3. 切到废纸篓，验证二次确认「彻底清空废纸篓」
	m.SelectQuickView(ViewTrash)
	tt.Advance(200 * time.Millisecond)
	if len(m.filteredMessages.Peek()) == 0 {
		t.Fatal("废纸篓应包含刚移入的邮件")
	}
	if err := tt.Click("清空"); err != nil {
		t.Fatalf("废纸篓点击「清空」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if tt.HasExactText("全部移至废纸篓") || !tt.HasExactText("彻底清空废纸篓") {
		t.Fatal("废纸篓清空菜单应仅展示「彻底清空废纸篓」")
	}
	if err := tt.Click("彻底清空废纸篓"); err != nil {
		t.Fatalf("第一次点击「彻底清空废纸篓」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("确认彻底清空废纸篓"); err != nil {
		t.Fatalf("第二次确认彻底清空废纸篓失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if len(m.filteredMessages.Peek()) != 0 {
		t.Fatalf("彻底清空废纸篓后列表应为空，实际=%d", len(m.filteredMessages.Peek()))
	}

	// 4. 验证非演示模式下没有更多历史邮件（含 total==0）时底部不误显示「加载更早邮件」
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-a", Email: "a@example.com", Label: "中移", Provider: mail.ProviderIMAP},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-a": {
			{ID: "已删除", AccountID: "acct-a", Name: "已删除", Role: mail.RoleTrash},
		},
	})
	m.messages.Set([]mail.Message{
		{ID: "m-tr-1", AccountID: "acct-a", Provider: mail.ProviderIMAP, Subject: "废纸篓邮件", Deleted: true, FolderRole: mail.RoleTrash, FolderIDs: []string{"已删除"}, Date: time.Now()},
	})
	m.SelectAccountFolder("acct-a", "已删除", "已删除", mail.RoleTrash)
	m.folderHasMore.Set(false)
	m.folderLoadingMore.Set(false)
	m.folderTotalCount.Set(0)
	tt.Advance(200 * time.Millisecond)
	if tt.HasText("加载更早邮件") {
		t.Fatal("没有更多历史邮件时底部不应误显示「加载更早邮件」")
	}
	assertZeroSignalViolations(t, tt)
}

// TestAllUnreadKeepsOpenedMessageUntilLeaveOrRefresh 验证在「所有未读」视图或「仅看未读」筛选下：
// 1. 点击未读邮件打开阅读并自动标为已读后，该邮件本会话内继续保留在列表中，不会还没读完就瞬间消失；
// 2. 切换视图再切回、手动刷新、点击全部已读或主动右键标已读后，已读邮件才自然移出未读列表；
// 3. 全程零 MyGo 信号违规。
func TestAllUnreadKeepsOpenedMessageUntilLeaveOrRefresh(t *testing.T) {
	m := NewMailModel(nil, true)
	now := time.Now()
	m.messages.Set([]mail.Message{
		{ID: "u1", AccountID: "demo-work", Provider: mail.ProviderDemo, Subject: "未读一", Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Date: now},
		{ID: "u2", AccountID: "demo-work", Provider: mail.ProviderDemo, Subject: "未读二", Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Date: now.Add(-time.Minute)},
		{ID: "u3", AccountID: "demo-work", Provider: mail.ProviderDemo, Subject: "未读三", Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Date: now.Add(-2 * time.Minute)},
	})
	m.markReadOnOpen.Set(true)
	m.SelectQuickView(ViewAllUnread)

	tt := myui.NewTester(BuildAppView(m), 1360, 820)
	tt.SetScale(2)
	tt.Advance(200 * time.Millisecond)

	if len(m.filteredMessages.Peek()) != 3 || m.unreadCount.Peek() != 3 {
		t.Fatalf("初始所有未读应为 3 封，实际 list=%d unread=%d", len(m.filteredMessages.Peek()), m.unreadCount.Peek())
	}

	// 1. 模拟真实鼠标点击列表中的「未读一」：应标为已读（未读角标减 1），但仍稳稳留在列表中显示
	if err := tt.Click("未读一"); err != nil {
		t.Fatalf("点击列表中的「未读一」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.unreadCount.Peek() != 2 {
		t.Fatalf("点开 u1 后未读数应变为 2，实际=%d", m.unreadCount.Peek())
	}
	if len(m.filteredMessages.Peek()) != 3 || !tt.HasText("未读一") {
		t.Fatalf("点开 u1 后不应立即从「所有未读」列表消失，实际剩余=%d", len(m.filteredMessages.Peek()))
	}
	if cur := m.selectedMessage.Peek(); cur == nil || cur.ID != "u1" {
		t.Fatalf("阅读区应稳定停留在 u1，实际=%+v", cur)
	}

	// 2. 继续模拟真实鼠标点击「未读二」：u1 与 u2 均保留在当前列表中，列表不跳动
	if err := tt.Click("未读二"); err != nil {
		t.Fatalf("点击列表中的「未读二」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.unreadCount.Peek() != 1 || len(m.filteredMessages.Peek()) != 3 || !tt.HasText("未读一") || !tt.HasText("未读二") {
		t.Fatalf("连续阅读 u2 后未读数应为 1、列表仍保持 3 封，实际 unread=%d list=%d", m.unreadCount.Peek(), len(m.filteredMessages.Peek()))
	}

	// 3. 点击切到「所有收件箱」再点回「所有未读」：已读完的 u1、u2 自然移出，只剩真正未读的 u3
	if err := tt.Click("所有收件箱"); err != nil {
		t.Fatalf("点击「所有收件箱」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("所有未读"); err != nil {
		t.Fatalf("切回「所有未读」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	list := m.filteredMessages.Peek()
	if len(list) != 1 || list[0].ID != "u3" {
		t.Fatalf("切走再切回「所有未读」后应只剩 u3，实际=%+v", list)
	}

	// 4. 在「所有收件箱」开启「仅看未读邮件」筛选点开 u3，同样保留在列表中；主动右键标已读则立即移出
	m.SelectQuickView(ViewAllInbox)
	m.filterOnlyUnread.Set(true)
	tt.Advance(150 * time.Millisecond)
	m.SelectMessage("u3")
	tt.Advance(200 * time.Millisecond)
	if len(m.filteredMessages.Peek()) != 1 || m.filteredMessages.Peek()[0].ID != "u3" {
		t.Fatalf("「仅看未读」筛选下点开 u3 不应瞬间消失，实际=%+v", m.filteredMessages.Peek())
	}
	m.SetMessagesRead([]mail.Message{m.filteredMessages.Peek()[0]}, true)
	tt.Advance(150 * time.Millisecond)
	if len(m.filteredMessages.Peek()) != 0 {
		t.Fatalf("主动执行标为已读后应立即移出未读列表，实际剩余=%d", len(m.filteredMessages.Peek()))
	}
	assertZeroSignalViolations(t, tt)
}

func TestAISummaryCacheBoundedLRU(t *testing.T) {
	m := NewMailModel(nil, true)
	total := maxCachedAISummaries + 16
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("msg-%03d", i)
		m.putAISummaryCache(id, ai.SummaryResult{Summary: "摘要 " + id})
	}
	cache := m.aiSummaries.Peek()
	if len(cache) != maxCachedAISummaries {
		t.Fatalf("AI 摘要缓存应严格控制在上限 %d 条，实际=%d", maxCachedAISummaries, len(cache))
	}
	if _, ok := cache["msg-000"]; ok {
		t.Fatalf("最旧的 msg-000 应被淘汰")
	}
	latestID := fmt.Sprintf("msg-%03d", total-1)
	if _, ok := cache[latestID]; !ok {
		t.Fatalf("最新的 %s 应保留在缓存中", latestID)
	}
}

func TestStateEqualitySkipsNoopBackgroundReload(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	a1 := []mail.AccountConfig{{ID: "acc-1", Email: "a@example.com", Label: "工作", LastSyncAt: now}}
	a2 := []mail.AccountConfig{{ID: "acc-1", Email: "a@example.com", Label: "工作", LastSyncAt: now.Add(5 * time.Minute)}}
	if !accountsEqual(a1, a2) {
		t.Fatalf("仅 LastSyncAt 更新不应触发账号信号重算")
	}
	a2[0].LastError = "timeout"
	if accountsEqual(a1, a2) {
		t.Fatalf("LastError 变更必须被 accountsEqual 识别")
	}

	m1 := []mail.Message{{
		ID:        "m1",
		AccountID: "acc-1",
		Subject:   "Hello",
		Snippet:   "World",
		Unread:    true,
		Date:      now,
		FolderIDs: []string{"INBOX"},
	}}
	m2 := append([]mail.Message(nil), m1...)
	m2[0].FolderIDs = []string{"INBOX"}
	if !messagesEqual(m1, m2) {
		t.Fatalf("内容完全相同的邮件切片应判定相等")
	}
	m2[0].Unread = false
	if messagesEqual(m1, m2) {
		t.Fatalf("Unread 状态变更必须被 messagesEqual 识别")
	}
}

func TestVirtualListAndWebViewLazyRelease(t *testing.T) {
	m := NewMailModel(nil, false)
	now := time.Now()
	const total = 400
	msgs := make([]mail.Message, 0, total)
	for i := 0; i < total; i++ {
		bodyHTML := ""
		if i == 0 {
			bodyHTML = "<p>富文本邮件</p>"
		}
		msgs = append(msgs, mail.Message{
			ID:         fmt.Sprintf("v-%03d", i),
			AccountID:  "acc-1",
			FromName:   fmt.Sprintf("发件人 %03d", i),
			FromEmail:  fmt.Sprintf("user%03d@example.com", i),
			Subject:    fmt.Sprintf("虚拟列表邮件主题 %03d", i),
			Snippet:    "摘要内容",
			BodyText:   "纯文本正文",
			BodyHTML:   bodyHTML,
			Date:       now.Add(-time.Duration(i) * time.Minute),
			Unread:     i%2 == 0,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		})
	}
	m.accounts.Set([]mail.AccountConfig{{ID: "acc-1", Label: "测试", Email: "me@example.com", ColorHex: "#2563EB"}})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acc-1": {{ID: "INBOX", AccountID: "acc-1", Name: "收件箱", Role: mail.RoleInbox}},
	})
	m.messages.Set(msgs)
	m.selectedID.Set("v-000")

	var loadedHTML, releasedHTML, loadedQuote, releasedQuote int
	m.onLoadMessageHTML = func(_ mail.Message, _ bool) { loadedHTML++ }
	m.onReleaseHTMLView = func() { releasedHTML++ }
	m.onLoadComposeQuoteHTML = func(_ string, _ bool) { loadedQuote++ }
	m.onReleaseComposeQuoteView = func() { releasedQuote++ }

	tt := myui.NewTester(BuildAppView(m), 1400, 860)
	tt.Advance(150 * time.Millisecond)

	// 虚拟滚动应仅挂载可视区附近行：顶部首封存在，尾部第 399 封尚未挂载
	if !tt.HasText("虚拟列表邮件主题 000") {
		t.Fatalf("虚拟列表应渲染首屏可见邮件 v-000")
	}
	if tt.HasText("虚拟列表邮件主题 399") {
		t.Fatalf("虚拟列表不应全量挂载屏幕外第 400 封邮件 v-399")
	}

	// 切到纯文本邮件 v-001 应触发阅读器 WebView 释放回调；再切回富文本 v-000 应触发按需加载
	m.SelectMessage("v-001")
	tt.Advance(100 * time.Millisecond)
	if releasedHTML == 0 {
		t.Fatalf("切换到纯文本邮件后应触发 onReleaseHTMLView")
	}
	m.SelectMessage("v-000")
	tt.Advance(100 * time.Millisecond)
	if loadedHTML == 0 {
		t.Fatalf("切回 HTML 邮件后应触发 onLoadMessageHTML 按需重建/加载")
	}

	// 打开带 HTML 原文的写信弹窗应按需加载，关闭后应立刻触发释放回调
	m.composeQuotedHTML.Set("<table><tr><td>原文</td></tr></table>")
	m.composeIncludeQuote.Set(true)
	m.composeOpen.Set(true)
	tt.Advance(100 * time.Millisecond)
	if loadedQuote == 0 {
		t.Fatalf("打开含 HTML 引用的写信弹窗应按需触发 onLoadComposeQuoteHTML")
	}
	m.composeOpen.Set(false)
	tt.Advance(100 * time.Millisecond)
	if releasedQuote == 0 {
		t.Fatalf("关闭写信弹窗后应立即触发 onReleaseComposeQuoteView 销毁 WebView")
	}
	assertZeroSignalViolations(t, tt)
}

func TestVirtualListPrependVisibleAtTopAndNotificationJump(t *testing.T) {
	m := NewMailModel(nil, false)
	now := time.Now()
	const total = 80
	msgs := make([]mail.Message, 0, total)
	for i := 0; i < total; i++ {
		msgs = append(msgs, mail.Message{
			ID:         fmt.Sprintf("m-%03d", i),
			AccountID:  "acc-1",
			FromName:   fmt.Sprintf("发件人 %03d", i),
			FromEmail:  fmt.Sprintf("sender%03d@example.com", i),
			Subject:    fmt.Sprintf("列表邮件主题 %03d", i),
			Snippet:    "测试摘要",
			BodyText:   "测试正文",
			Date:       now.Add(-time.Duration(i+10) * time.Minute),
			Unread:     false,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		})
	}
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acc-1", Label: "主邮箱", Email: "me@example.com", ColorHex: "#2563EB"},
		{ID: "acc-2", Label: "副邮箱", Email: "sub@example.com", ColorHex: "#10B981"},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acc-1": {
			{ID: "INBOX", AccountID: "acc-1", Name: "收件箱", Role: mail.RoleInbox},
			{ID: "JIRA", AccountID: "acc-1", Name: "JIRA", Role: mail.RoleCustom},
		},
		"acc-2": {
			{ID: "INBOX", AccountID: "acc-2", Name: "收件箱", Role: mail.RoleInbox},
		},
	})
	m.messages.Set(msgs)
	m.selectedID.Set("m-000")

	tt := myui.NewTester(BuildAppView(m), 1400, 860)
	tt.Advance(120 * time.Millisecond)
	if !tt.HasText("列表邮件主题 000") {
		t.Fatalf("初始应展示顶部首封邮件 m-000")
	}

	// 场景 1：列表停在顶部时，后台新到达两封最新邮件插入顶部，虚拟列表应通过 KeepOffset 直接露出最新邮件
	new1 := mail.Message{
		ID:         "new-1",
		AccountID:  "acc-1",
		FromName:   "SEAGM",
		FromEmail:  "order@seagm.example.com",
		Subject:    "订单确认通知 NEW-1",
		Snippet:    "支付成功",
		BodyText:   "新邮件正文 1",
		Date:       now.Add(-1 * time.Minute),
		Unread:     true,
		FolderRole: mail.RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}
	new2 := mail.Message{
		ID:         "new-2",
		AccountID:  "acc-1",
		FromName:   "Fiuu",
		FromEmail:  "pay@fiuu.example.com",
		Subject:    "付款回执通知 NEW-2",
		Snippet:    "交易完成",
		BodyText:   "新邮件正文 2",
		Date:       now,
		Unread:     true,
		FolderRole: mail.RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}
	updated := append([]mail.Message{new2, new1}, msgs...)
	m.messages.Set(updated)
	tt.Advance(120 * time.Millisecond)

	if !tt.HasText("付款回执通知 NEW-2") || !tt.HasText("订单确认通知 NEW-1") {
		t.Fatalf("停在顶部时顶部插入的新邮件应直接显示在可视区，不应被锚定藏在视口上方")
	}

	// 场景 2：用户打开了设置页、切到副邮箱并启用了搜索词和过滤条件，此时点击位于列表较后位置的邮件通知
	deepTarget := msgs[50]
	m.settingsOpen.Set(true)
	m.activeAccountID.Set("acc-2")
	m.searchQuery.Set("不可能匹配的词")
	m.filterOnlyUnread.Set(true)
	m.filterOnlyStar.Set(true)
	tt.Advance(80 * time.Millisecond)

	m.OpenNewMailFromPopup(deepTarget)
	tt.Advance(150 * time.Millisecond)

	if m.settingsOpen.Peek() {
		t.Fatalf("点击通知跳转后应自动关闭设置弹窗")
	}
	if m.activeScope.Peek() != ScopeQuick || m.activeView.Peek() != ViewAllInbox || m.activeAccountID.Peek() != "" {
		t.Fatalf("点击收件箱邮件通知后应切回所有收件箱全部账号，实际 scope=%v view=%v acct=%q",
			m.activeScope.Peek(), m.activeView.Peek(), m.activeAccountID.Peek())
	}
	if m.searchQuery.Peek() != "" || m.filterOnlyUnread.Peek() || m.filterOnlyStar.Peek() {
		t.Fatalf("点击通知跳转后应清空搜索词与筛选条件")
	}
	if m.selectedID.Peek() != deepTarget.ID || m.activeReaderID.Peek() != deepTarget.ID {
		t.Fatalf("选中态应同步到目标邮件 %q，实际 selected=%q reader=%q",
			deepTarget.ID, m.selectedID.Peek(), m.activeReaderID.Peek())
	}
	if !tt.HasText("列表邮件主题 050") {
		t.Fatalf("点击通知跳转到第 50 封邮件后，左侧虚拟列表应滚动将其露出到可视区")
	}

	// 场景 3：从第 50 封位置再点击顶部新邮件通知，列表应滚回顶部并高亮该新邮件
	m.OpenNewMailFromPopup(new1)
	tt.Advance(150 * time.Millisecond)
	if m.selectedID.Peek() != new1.ID {
		t.Fatalf("期望选中 %q，实际 %q", new1.ID, m.selectedID.Peek())
	}
	if !tt.HasText("订单确认通知 NEW-1") {
		t.Fatalf("点击顶部新邮件通知后，左侧虚拟列表应滚回并展示该邮件")
	}

	// 场景 4：自定义文件夹邮件跳转应切换到对应账号文件夹并展开侧边栏账号
	customMsg := mail.Message{
		ID:         "custom-1",
		AccountID:  "acc-1",
		FromName:   "JIRA Bot",
		FromEmail:  "jira@example.com",
		Subject:    "自定义目录工单提醒",
		Snippet:    "状态变更",
		BodyText:   "工单正文",
		Date:       now.Add(-2 * time.Minute),
		Unread:     true,
		FolderRole: mail.RoleCustom,
		FolderIDs:  []string{"JIRA"},
	}
	m.messages.Set(append([]mail.Message{customMsg}, updated...))
	m.JumpToContactMessage(customMsg)
	tt.Advance(120 * time.Millisecond)
	if m.activeScope.Peek() != ScopeAccountFolder || m.activeAccountID.Peek() != "acc-1" || m.activeFolderID.Peek() != "JIRA" {
		t.Fatalf("自定义文件夹邮件跳转应切到对应账号文件夹，实际 scope=%v acct=%q folder=%q",
			m.activeScope.Peek(), m.activeAccountID.Peek(), m.activeFolderID.Peek())
	}
	if m.selectedID.Peek() != customMsg.ID || !tt.HasText("自定义目录工单提醒") {
		t.Fatalf("自定义文件夹邮件跳转后应选中并显示该邮件")
	}

	assertZeroSignalViolations(t, tt)
}

func TestOpenMissingMessageShowsToastAndResetsView(t *testing.T) {
	m := NewMailModel(nil, false)
	now := time.Now()
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acc-1", Label: "工作邮", Email: "me@example.com", ColorHex: "#2563EB"},
	})
	m.messages.Set([]mail.Message{
		{
			ID:         "m-keep",
			AccountID:  "acc-1",
			FromName:   "产品组",
			FromEmail:  "pm@example.com",
			Subject:    "仍存在的未读邮件",
			Snippet:    "正文摘要",
			BodyText:   "正文内容",
			Date:       now,
			Unread:     true,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
	})
	m.selectedID.Set("m-keep")

	tt := myui.NewTester(BuildAppView(m), 1400, 860)
	tt.Advance(80 * time.Millisecond)

	// 1. 点击测试通知 ID 不应触发缺失提示或切换当前视图
	prevSeq := m.toastSig.Peek().seq
	m.OpenMessageByID("test-notify-123456")
	tt.Advance(40 * time.Millisecond)
	if m.toastSig.Peek().seq != prevSeq {
		t.Fatalf("测试通知不应弹出未找到邮件提示")
	}

	// 2. 点击已被撤回/删除的系统通知：应关闭弹窗、清空筛选、切至「所有未读」并弹出轻提示
	m.settingsOpen.Set(true)
	m.searchQuery.Set("已撤回关键词")
	m.filterOnlyStar.Set(true)
	m.OpenMessageByID("recalled-msg-id")
	tt.Advance(80 * time.Millisecond)

	if m.settingsOpen.Peek() {
		t.Fatalf("点击失效通知后应关闭设置弹窗")
	}
	if m.searchQuery.Peek() != "" || m.filterOnlyStar.Peek() {
		t.Fatalf("点击失效通知后应清空搜索词与筛选条件")
	}
	if m.activeScope.Peek() != ScopeQuick || m.activeView.Peek() != ViewAllUnread {
		t.Fatalf("点击失效通知后应切回所有未读视图，实际 scope=%v view=%v", m.activeScope.Peek(), m.activeView.Peek())
	}
	ev := m.toastSig.Peek()
	if ev.toast == nil || ev.toast.Title != "未找到该邮件，可能已被撤回或删除" {
		t.Fatalf("点击失效通知应弹出明确轻提示，实际 toast=%+v", ev.toast)
	}
	if !tt.HasText("未找到该邮件，可能已被撤回或删除") {
		t.Fatalf("界面应渲染失效通知轻提示文案")
	}

	// 3. 点击应用内新邮件弹窗时若该邮件刚被撤回移除，也应走统一轻提示
	seqBeforePopup := m.toastSig.Peek().seq
	m.ShowNewMailPopup(mail.NewMailEvent{
		Account: mail.AccountConfig{ID: "acc-1", Label: "工作邮"},
		Messages: []mail.Message{
			{ID: "recalled-popup-id", AccountID: "acc-1", Subject: "已撤回弹窗邮件"},
		},
	})
	tt.Advance(40 * time.Millisecond)
	m.OpenNewMailFromPopup(mail.Message{ID: "recalled-popup-id", AccountID: "acc-1", Subject: "已撤回弹窗邮件"})
	tt.Advance(80 * time.Millisecond)

	if m.newMailPopup.Peek() != nil {
		t.Fatalf("点击后应关闭应用内新邮件弹窗")
	}
	if m.toastSig.Peek().seq == seqBeforePopup {
		t.Fatalf("点击已被撤回的应用内弹窗邮件应弹出轻提示")
	}

	assertZeroSignalViolations(t, tt)
}
