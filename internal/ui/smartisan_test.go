package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestUIStyleNormalizationAndPersistence(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", store.UIStyleClassic},
		{"   ", store.UIStyleClassic},
		{"smartisan", store.UIStyleSmartisan},
		{"SMARTISAN", store.UIStyleSmartisan},
		{"  Smartisan  ", store.UIStyleSmartisan},
		{"unknown", store.UIStyleClassic},
		{"classic", store.UIStyleClassic},
		{"CLASSIC", store.UIStyleClassic},
		{" minimal ", store.UIStyleClassic},
		{"arc", store.UIStyleClassic},
		{"ARC", store.UIStyleClassic},
	}
	for _, tc := range cases {
		if got := store.NormalizeUIStyle(tc.in); got != tc.want {
			t.Fatalf("NormalizeUIStyle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("创建临时 Store 失败: %v", err)
	}

	// 1. 首次加载默认应为原版经典简约风格
	prefs := st.LoadPrefs()
	if prefs.UIStyle != store.UIStyleClassic {
		t.Fatalf("默认 UIStyle 应为 %q，实际=%q", store.UIStyleClassic, prefs.UIStyle)
	}

	// 2. 保存为锤子 OS 拟物并重新构造 Store 读取验证落盘
	prefs.UIStyle = store.UIStyleSmartisan
	if err := st.SavePrefs(prefs); err != nil {
		t.Fatalf("保存 UIStyleSmartisan 失败: %v", err)
	}
	st2, err := store.New(dir)
	if err != nil {
		t.Fatalf("重新打开 Store 失败: %v", err)
	}
	reloaded := st2.LoadPrefs()
	if reloaded.UIStyle != store.UIStyleSmartisan {
		t.Fatalf("重读 UIStyle 应为 %q，实际=%q", store.UIStyleSmartisan, reloaded.UIStyle)
	}

	// 3. 保存为经典简约并重读
	reloaded.UIStyle = store.UIStyleClassic
	if err := st2.SavePrefs(reloaded); err != nil {
		t.Fatalf("保存 UIStyleClassic 失败: %v", err)
	}
	if got := st2.LoadPrefs().UIStyle; got != store.UIStyleClassic {
		t.Fatalf("重读 UIStyle 应为 %q，实际=%q", store.UIStyleClassic, got)
	}

	// 4. 非法值写入 prefs.json 时重读应自动规范化回经典简约
	reloaded.UIStyle = "invalid-style"
	if err := st2.SavePrefs(reloaded); err != nil {
		t.Fatalf("写入非法 UIStyle 失败: %v", err)
	}
	if got := st2.LoadPrefs().UIStyle; got != store.UIStyleClassic {
		t.Fatalf("非法 UIStyle 重读应回退为 %q，实际=%q", store.UIStyleClassic, got)
	}
}

func TestLightDarkPaletteWithinLimit(t *testing.T) {
	light := s.Hex("#010203")
	dark := s.Hex("#040506")
	got := s.LightDark(light, dark)
	if got == light {
		t.Fatalf("s.LightDark 返回了原始浅色 %v，说明全局动态配色槽位已触及 MyGo 224 对上限！", got)
	}
}

func TestSmartisanAndClassicViewsSignalHygiene(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(350 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 在锤子 OS 浅色 / 锤子 OS 深色 / 经典简约浅色 / 经典简约深色四种组合间来回切换
	combos := []struct {
		style string
		mode  string
		dark  bool
	}{
		{store.UIStyleSmartisan, "light", false},
		{store.UIStyleSmartisan, "dark", true},
		{store.UIStyleClassic, "light", false},
		{store.UIStyleClassic, "dark", true},
		{store.UIStyleSmartisan, "light", false},
	}
	for _, cb := range combos {
		m.SetUIStyle(cb.style)
		m.SetThemeMode(cb.mode)
		tt.SetDark(cb.dark)
		tt.Advance(250 * time.Millisecond)
		assertZeroSignalViolations(t, tt)
	}

	// 2. 打开设置中心并切到「通用与外观」，验证「界面风格：拟物」「界面风格：简约」双卡片可见且可点击切换
	m.OpenSettingsTab("about")
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("通用与外观"); err != nil {
		t.Fatalf("点击设置导航「通用与外观」失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if m.settingsTab.Peek() != "general" {
		t.Fatalf("点击「通用与外观」后 settingsTab 应为 general，实际=%q", m.settingsTab.Peek())
	}

	if err := tt.Click("界面风格：简约"); err != nil {
		t.Fatalf("在设置页点击「界面风格：简约」卡片失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if got := m.uiStyle.Peek(); got != store.UIStyleClassic {
		t.Fatalf("点击「界面风格：简约」后 uiStyle 应为 %q，实际=%q", store.UIStyleClassic, got)
	}
	assertZeroSignalViolations(t, tt)

	if err := tt.Click("界面风格：拟物"); err != nil {
		t.Fatalf("在设置页点击「界面风格：拟物」卡片失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if got := m.uiStyle.Peek(); got != store.UIStyleSmartisan {
		t.Fatalf("点击「界面风格：拟物」后 uiStyle 应为 %q，实际=%q", store.UIStyleSmartisan, got)
	}
	m.CloseSettings()
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 3. 在拟物与简约两种风格下分别打开撰写邮件弹窗并触发 Toast，验证全程零信号违规
	for _, style := range []string{store.UIStyleSmartisan, store.UIStyleClassic} {
		m.SetUIStyle(style)
		tt.Advance(200 * time.Millisecond)

		m.OpenCompose("design@smartisan.test", "界面风格联调", "锤子拟物与经典简约双风格验证。")
		tt.Advance(250 * time.Millisecond)
		if !m.composeOpen.Peek() {
			t.Fatalf("style=%s 下打开撰写弹窗失败", style)
		}
		m.Notify("操作已完成：" + style)
		tt.Advance(250 * time.Millisecond)
		m.composeOpen.Set(false)
		tt.Advance(200 * time.Millisecond)
		assertZeroSignalViolations(t, tt)
	}

	// 4. 顺带验证托盘弹出卡片在 Smartisan=true 与 Smartisan=false 及浅/深色切换时零信号违规且按钮可点
	m.SetUIStyle(store.UIStyleSmartisan)
	snap := buildTrayPopoverSnapshot(m)
	if !snap.Smartisan {
		t.Fatal("锤子 OS 风格下 buildTrayPopoverSnapshot.Smartisan 应为 true")
	}
	trayState := newTrayPopoverSignal(snap)
	var syncClicked, composeClicked, showClicked, quitClicked bool
	trayActions := trayPopoverActions{
		OnShowWindow:  func() { showClicked = true },
		OnOpenCompose: func() { composeClicked = true },
		OnSyncNow:     func() { syncClicked = true },
		OnQuit:        func() { quitClicked = true },
	}
	trayTT := myui.NewTester(buildTrayPopoverView(trayState, trayActions), trayPopoverWidth, float32(estimateTrayPopoverHeight(snap)))
	trayTT.SetScale(2)
	trayTT.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, trayTT)

	for _, label := range []string{"同步", "写邮件", "打开 Plume", "退出"} {
		if err := trayTT.Click(label); err != nil {
			t.Fatalf("拟物托盘卡片点击「%s」失败: %v", label, err)
		}
		trayTT.Advance(150 * time.Millisecond)
	}
	if !syncClicked || !composeClicked || !showClicked || !quitClicked {
		t.Fatalf("拟物托盘卡片快捷按钮回调未完整触发: sync=%v compose=%v show=%v quit=%v",
			syncClicked, composeClicked, showClicked, quitClicked)
	}

	// 切换深色与经典风格以及 0 未读空态
	trayTT.SetDark(true)
	trayTT.Advance(150 * time.Millisecond)
	trayState.Set(trayPopoverSnapshot{UnreadCount: 0, Syncing: false, HasAccounts: true, Smartisan: true})
	trayTT.Advance(150 * time.Millisecond)
	trayState.Set(trayPopoverSnapshot{UnreadCount: snap.UnreadCount, Syncing: false, HasAccounts: true, Smartisan: false, Previews: snap.Previews})
	trayTT.SetDark(false)
	trayTT.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, trayTT)
}

func TestMenuUIStyleRadioSync(t *testing.T) {
	m := NewMailModel(nil, true)
	ctrl := newAppMenuController(m, nil)
	m.onMenuSync = ctrl.Sync

	appMenu := ctrl.AppMenu()
	itemSmartisan := appMenu.ItemByID(menuIDViewStyleSmartisan)
	itemClassic := appMenu.ItemByID(menuIDViewStyleClassic)
	if itemSmartisan == nil || itemClassic == nil {
		t.Fatalf("界面风格菜单项未注册: smartisan=%v classic=%v", itemSmartisan, itemClassic)
	}
	if itemSmartisan.Type != mygo.MenuItemRadio || itemClassic.Type != mygo.MenuItemRadio {
		t.Fatalf("界面风格菜单项必须为 Radio 单选类型: smartisan=%v classic=%v", itemSmartisan.Type, itemClassic.Type)
	}
	if itemSmartisan.Label != "锤子 OS 拟物" || itemClassic.Label != "经典简约" {
		t.Fatalf("界面风格菜单项文案不符: smartisan=%q classic=%q", itemSmartisan.Label, itemClassic.Label)
	}

	// 初始默认为经典简约
	if !itemClassic.IsChecked() || itemSmartisan.IsChecked() {
		t.Fatalf("初始勾选状态异常: smartisan=%v classic=%v", itemSmartisan.IsChecked(), itemClassic.IsChecked())
	}

	// 1. 菜单点击切换到「锤子 OS 拟物」
	itemSmartisan.Click(nil, nil)
	if m.uiStyle.Peek() != store.UIStyleSmartisan {
		t.Fatalf("点击「锤子 OS 拟物」后 model.uiStyle 应为 %q，实际=%q", store.UIStyleSmartisan, m.uiStyle.Peek())
	}
	if !itemSmartisan.IsChecked() || itemClassic.IsChecked() {
		t.Fatalf("点击「锤子 OS 拟物」后菜单勾选态未同步: smartisan=%v classic=%v", itemSmartisan.IsChecked(), itemClassic.IsChecked())
	}

	// 2. 菜单点击切回「经典简约」
	itemClassic.Click(nil, nil)
	if m.uiStyle.Peek() != store.UIStyleClassic {
		t.Fatalf("点击「经典简约」后 model.uiStyle 应为 %q，实际=%q", store.UIStyleClassic, m.uiStyle.Peek())
	}
	if !itemClassic.IsChecked() || itemSmartisan.IsChecked() {
		t.Fatalf("点击「经典简约」后菜单勾选态未同步: smartisan=%v classic=%v", itemSmartisan.IsChecked(), itemClassic.IsChecked())
	}

	// 3. 代码侧 m.SetUIStyle 双向同步菜单勾选态
	m.SetUIStyle(store.UIStyleSmartisan)
	if !itemSmartisan.IsChecked() || itemClassic.IsChecked() {
		t.Fatalf("代码侧切到 smartisan 后菜单勾选态未同步: smartisan=%v classic=%v", itemSmartisan.IsChecked(), itemClassic.IsChecked())
	}
	m.SetUIStyle(store.UIStyleClassic)
	if !itemClassic.IsChecked() || itemSmartisan.IsChecked() {
		t.Fatalf("代码侧切回 classic 后菜单勾选态未同步: smartisan=%v classic=%v", itemSmartisan.IsChecked(), itemClassic.IsChecked())
	}
}

// TestRenderSmartisanAuditScreenshots 仅在设置 PLUME_VERIFY_SHOTS_DIR 时离屏渲染多张锤子 OS 视觉验收图。
func TestRenderSmartisanAuditScreenshots(t *testing.T) {
	outDir := os.Getenv("PLUME_VERIFY_SHOTS_DIR")
	if outDir == "" {
		t.Skip("设置 PLUME_VERIFY_SHOTS_DIR 以导出锤子 OS 视觉走查截图")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("创建走查目录失败: %v", err)
	}
	save := func(tt *myui.Tester, name string, dark bool) {
		t.Helper()
		tt.Advance(500 * time.Millisecond)
		raw := tt.Image()
		if raw == nil {
			t.Fatalf("渲染 %s 失败: Image() 为空", name)
		}
		framed := frameAsMacOSWindow(raw, dark, 2.0)
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("创建 %s 失败: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, framed); err != nil {
			t.Fatalf("编码 %s 失败: %v", name, err)
		}
	}
	makeModel := func(dark bool) (*MailModel, *myui.Tester) {
		m := NewMailModel(nil, true)
		m.uiStyle.Set(store.UIStyleSmartisan)
		m.darkMode.Set(dark)
		if dark {
			m.themeMode.Set("dark")
		} else {
			m.themeMode.Set("light")
		}
		m.isDemoMode.Set(false)
		m.accounts.Set([]mail.AccountConfig{
			{ID: "demo-work", Provider: mail.ProviderGmail, Email: "alex@studio.dev", DisplayName: "Alex Chen", Label: "Gmail", ColorHex: "#EA4335", IsDefault: true},
			{ID: "demo-personal", Provider: mail.Provider163, Email: "alex_mail@163.example", DisplayName: "Alex", Label: "163", ColorHex: "#DC2626"},
			{ID: "demo-icloud", Provider: mail.ProviderICloud, Email: "alex@icloud.example", DisplayName: "Alex", Label: "iCloud", ColorHex: "#0284C7"},
		})
		msgs := mail.DemoMessages()
		for i := range msgs {
			switch msgs[i].AccountID {
			case "demo-work":
				msgs[i].AccountLabel = "Gmail"
				msgs[i].AccountColorHex = "#EA4335"
			case "demo-personal":
				msgs[i].AccountLabel = "163"
				msgs[i].AccountColorHex = "#DC2626"
			case "demo-icloud":
				msgs[i].AccountLabel = "iCloud"
				msgs[i].AccountColorHex = "#0284C7"
			}
			if msgs[i].ID == "demo:craft" {
				msgs[i].HasAttach = true
				msgs[i].Attachments = []mail.Attachment{
					{ID: "att-1", Filename: "Q4-Design-System-Tokens.pdf", ContentType: "application/pdf", Size: 2516582},
					{ID: "att-2", Filename: "Component-Metrics.xlsx", ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Size: 700416},
				}
			}
		}
		m.messages.Set(msgs)
		m.expandedAcct.Set(map[string]bool{"demo-work": true})
		m.selectedID.Set("demo:craft")
		m.metaExpanded.Set(true)
		tt := myui.NewTester(BuildAppView(m), 1320, 880)
		tt.SetScale(2)
		tt.SetDark(dark)
		tt.Advance(500 * time.Millisecond)
		return m, tt
	}

	// 1. 浅色锤子 OS 主界面 + Toast
	mLight, ttLight := makeModel(false)
	mLight.Notify("已切换为锤子 OS 拟物风格")
	save(ttLight, "sm-light-home.png", false)

	// 2. 深色锤子 OS 主界面
	_, ttDark := makeModel(true)
	save(ttDark, "sm-dark-home.png", true)

	// 3. 浅色设置中心（通用与外观 + 双风格预览选择器 + 分段器）
	mSetL, ttSetL := makeModel(false)
	mSetL.settingsTab.Set("general")
	mSetL.settingsOpen.Set(true)
	save(ttSetL, "sm-light-settings-general.png", false)

	// 4. 深色设置中心（通用与外观）
	mSetD, ttSetD := makeModel(true)
	mSetD.settingsTab.Set("general")
	mSetD.settingsOpen.Set(true)
	save(ttSetD, "sm-dark-settings-general.png", true)

	// 5. 浅色 AI 助手设置页（Chip / 输入框 / 按钮 / 模型搜索槽 / 状态铭牌）
	mAI, ttAI := makeModel(false)
	mAI.aiProvider.Set("deepseek")
	mAI.aiBaseURL.Set("https://api.deepseek.com/v1")
	mAI.aiModel.Set("deepseek-chat")
	mAI.aiKeyConfigured.Set(true)
	mAI.aiAvailableModels.Set([]string{"deepseek-chat", "deepseek-reasoner", "deepseek-v3.2"})
	mAI.settingsTab.Set("ai")
	mAI.settingsOpen.Set(true)
	save(ttAI, "sm-light-ai-settings.png", false)

	// 6. 浅色撰写邮件弹窗 + 阅读与聚合开关页
	mComp, ttComp := makeModel(false)
	mComp.OpenCompose("alex@studio.dev", "锤子 OS 轻拟物视觉细节走查", "正文排布与微凹输入框、实体按键帽、发光蓝灯开关、金属铭牌标签均已就位。")
	save(ttComp, "sm-light-compose.png", false)

	mRead, ttRead := makeModel(true)
	mRead.settingsTab.Set("reading")
	mRead.settingsOpen.Set(true)
	save(ttRead, "sm-dark-reading-switches.png", true)
}
