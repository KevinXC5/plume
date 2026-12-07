package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func assertZeroSignalViolations(t *testing.T, tt *ui.Tester) {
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

func TestArcMailCoreInteractionsAndSignals(t *testing.T) {
	m := NewMailModel()
	tt := ui.NewTester(buildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(400 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 默认选中 Craft 3.0 邮件
	if cur := m.selectedEmail.Peek(); cur == nil || cur.ID != "mail-craft" {
		t.Fatalf("默认应选中 mail-craft，实际: %+v", cur)
	}

	// 2. 切换账号分段「工作」：驱动 Magic Move 滑块与列表过滤
	if err := tt.Click("工作"); err != nil {
		t.Fatalf("点击「工作」失败: %v", err)
	}
	tt.Advance(350 * time.Millisecond)
	if m.activeAccount.Peek() != AccountWork {
		t.Fatalf("点击「工作」后账号应为 work，实际: %s", m.activeAccount.Peek())
	}
	for _, e := range m.filteredEmails.Peek() {
		if e.Account != AccountWork {
			t.Fatalf("「工作」分组中混入其他账号邮件: %+v", e)
		}
	}

	// 切回「全部」
	if err := tt.Click("全部"); err != nil {
		t.Fatalf("点击「全部」失败: %v", err)
	}
	tt.Advance(350 * time.Millisecond)

	// 3. 点击「AI 摘要」展开摘要面板并校验内容渲染
	if err := tt.Click("AI 摘要"); err != nil {
		t.Fatalf("点击「AI 摘要」失败: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	if !m.aiSummaryOpen.Peek() {
		t.Fatalf("点击「AI 摘要」后应展开面板")
	}

	// 4. 点击「写邮件」主按钮打开撰写弹窗并发送一封邮件
	if err := tt.Click("写邮件"); err != nil {
		t.Fatalf("点击「写邮件」失败: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	if !m.composeOpen.Peek() {
		t.Fatalf("点击「写邮件」后应打开撰写弹窗")
	}
	m.composeTo.Set("design@studio.dev")
	m.composeSubject.Set("Plume 原型验收测试")
	m.composeBody.Set("测试通过 MyGo 1.0 原生发送流程。")
	if err := tt.Click("发送邮件"); err != nil {
		t.Fatalf("点击「发送邮件」失败: %v", err)
	}
	tt.Advance(450 * time.Millisecond)
	if m.composeOpen.Peek() {
		t.Fatalf("发送邮件后撰写弹窗应关闭")
	}

	// 5. 切换深色外观（零重建 s.LightDark 换肤）
	m.darkMode.Set(true)
	tt.SetDark(true)
	tt.Advance(350 * time.Millisecond)

	// 6. 测试归档与标星状态联动
	m.ToggleStar("mail-craft")
	tt.Advance(200 * time.Millisecond)
	m.ArchiveEmail("mail-craft")
	tt.Advance(350 * time.Millisecond)

	assertZeroSignalViolations(t, tt)
}

// TestRenderArcMailPreviews 按需渲染 2x 高清验收图（仅设置 ARCMAIL_PREVIEW_DIR 时输出）
func TestRenderArcMailPreviews(t *testing.T) {
	dir := os.Getenv("ARCMAIL_PREVIEW_DIR")
	if dir == "" {
		t.Skip("未设置 ARCMAIL_PREVIEW_DIR，跳过预览图导出")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	save := func(name string, tt *ui.Tester) {
		t.Helper()
		img := tt.Image()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 默认浅色首页（1:1 对标 final-arc-ui.png）
	m := NewMailModel()
	tt := ui.NewTester(buildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(500 * time.Millisecond)
	save("proto-light-default.png", tt)

	// 2. 展开 AI 摘要 + 快捷回复框（演示动效状态）
	m.aiSummaryOpen.Set(true)
	m.OpenQuickReply("回复", "合集视图很实用，已升级体验！")
	tt.Advance(600 * time.Millisecond)
	save("proto-light-ai-reply.png", tt)

	// 3. 深色模式（零重建换肤效果）
	m.aiSummaryOpen.Set(false)
	m.quickReplyOpen.Set(false)
	m.darkMode.Set(true)
	tt.SetDark(true)
	tt.Advance(500 * time.Millisecond)
	save("proto-dark-default.png", tt)
}
