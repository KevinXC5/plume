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

	// 4. 打开设置与在线更新弹窗
	m.settingsOpen.Set(true)
	tt.Advance(300 * time.Millisecond)
	m.settingsOpen.Set(false)
	tt.Advance(250 * time.Millisecond)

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
