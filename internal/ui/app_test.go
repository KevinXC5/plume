package ui

import (
	"testing"
	"time"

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

	// 4.1 触发邮件列表滑动悬停与阅读栏 Expanding Button Group 展开（验证零信号违规）
	m.hoveredMessageID.Set("demo:linear")
	m.toolbarHoveredID.Set("reply")
	m.toolbarConfirmID.Set("archive")
	tt.Advance(300 * time.Millisecond)
	m.hoveredMessageID.Set("")
	m.toolbarHoveredID.Set("")
	m.toolbarConfirmID.Set("")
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
	if updateCheckInterval != 30*time.Minute {
		t.Fatalf("后台自动检查周期应为 30 分钟，实际=%v", updateCheckInterval)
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
