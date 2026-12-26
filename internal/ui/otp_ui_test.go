package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestNewMailPopupVerificationCodeCopyAndPrivacy(t *testing.T) {
	m := NewMailModel(nil, true)
	m.SetNotifyPreview(true)
	var copiedText string
	m.onClipboardWriteText = func(s string) { copiedText = s }

	tt := myui.NewTester(BuildAppView(m), 1280, 820)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)

	otpMsg := mail.Message{
		ID:        "otp-popup-1",
		AccountID: "acct-demo",
		FromName:  "登录安全中心",
		FromEmail: "security@example.com",
		Subject:   "验证码测试",
		Snippet:   "验证码：453678，5 分钟内有效。",
		BodyText:  "您的登录验证码：453678，请在 5 分钟内完成验证。",
		Date:      time.Now(),
		Unread:    true,
	}

	m.ShowNewMailPopup(mail.NewMailEvent{
		Account:  mail.AccountConfig{ID: "acct-demo", Label: "测试邮箱", Provider: mail.ProviderQQ},
		Messages: []mail.Message{otpMsg},
	})
	tt.Advance(250 * time.Millisecond)

	popup := m.newMailPopup.Peek()
	if popup == nil || popup.VerificationCode != "453678" {
		t.Fatalf("验证码邮件弹窗应提取验证码 453678，实际=%+v", popup)
	}
	if _, ok := tt.Find("复制验证码"); !ok {
		t.Fatal("新邮件弹窗应显示「复制验证码」按钮")
	}

	if err := tt.Click("复制验证码"); err != nil {
		t.Fatalf("点击弹窗「复制验证码」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)

	if copiedText != "453678" {
		t.Fatalf("点击复制后应只将纯验证码本身写入剪贴板，实际=%q", copiedText)
	}
	if toastEv := m.toastSig.Peek(); toastEv.toast != nil {
		t.Fatalf("原地已有绿色「已复制」反馈时不应重复弹出右下角 Toast，实际=%+v", toastEv.toast)
	}
	if !tt.HasText("已复制") {
		t.Fatal("点击复制后按钮文案应原地切换为「已复制」")
	}

	// 普通非验证码邮件不应显示「复制验证码」按钮
	normalMsg := mail.Message{
		ID:        "normal-popup-2",
		AccountID: "acct-demo",
		FromName:  "财务通知",
		FromEmail: "billing@example.com",
		Subject:   "3 月云服务账单",
		Snippet:   "本期账单金额 ¥1288.00，订单号 893201。",
		Date:      time.Now(),
		Unread:    true,
	}
	m.ShowNewMailPopup(mail.NewMailEvent{
		Account:  mail.AccountConfig{ID: "acct-demo", Label: "测试邮箱", Provider: mail.ProviderQQ},
		Messages: []mail.Message{normalMsg},
	})
	tt.Advance(250 * time.Millisecond)
	if popup := m.newMailPopup.Peek(); popup == nil || popup.VerificationCode != "" {
		t.Fatalf("普通账单邮件不应识别出验证码，实际=%+v", popup)
	}
	if _, ok := tt.Find("复制验证码"); ok {
		t.Fatal("普通邮件弹窗不应出现「复制验证码」按钮")
	}

	// 关闭「显示正文预览」隐私开关时，即便收到验证码邮件也不应暴露验证码
	m.SetNotifyPreview(false)
	m.ShowNewMailPopup(mail.NewMailEvent{
		Account:  mail.AccountConfig{ID: "acct-demo", Label: "测试邮箱", Provider: mail.ProviderQQ},
		Messages: []mail.Message{otpMsg},
	})
	tt.Advance(250 * time.Millisecond)
	if popup := m.newMailPopup.Peek(); popup == nil || popup.VerificationCode != "" {
		t.Fatalf("隐藏正文预览时不应暴露验证码，实际=%+v", popup)
	}
	if _, ok := tt.Find("复制验证码"); ok {
		t.Fatal("隐藏正文预览时弹窗不应渲染「复制验证码」按钮")
	}

	assertZeroSignalViolations(t, tt)
}

func TestReaderVerificationCodeBarBothThemes(t *testing.T) {
	m := NewMailModel(nil, true)
	var copiedText string
	m.onClipboardWriteText = func(s string) { copiedText = s }
	otpMsg := mail.Message{
		ID:        "reader-otp-1",
		AccountID: "acct-demo",
		FromName:  "GitHub",
		FromEmail: "noreply@github.com",
		Subject:   "[GitHub] Please verify your device",
		Snippet:   "Verification code: 741920",
		BodyText:  "A sign in attempt requires further verification.\n\nVerification code:\n\n741920\n",
		Date:      time.Now(),
		Unread:    true,
	}
	normalMsg := mail.Message{
		ID:        "reader-normal-2",
		AccountID: "acct-demo",
		FromName:  "产品周报",
		FromEmail: "team@example.com",
		Subject:   "本周研发进展同步",
		Snippet:   "本周已完成性能优化与稳定性验收。",
		BodyText:  "本周已完成性能优化与稳定性验收。",
		Date:      time.Now().Add(-time.Minute),
	}
	m.messages.Set([]mail.Message{otpMsg, normalMsg})
	m.SelectMessage(otpMsg.ID)

	tt := myui.NewTester(BuildAppView(m), 1360, 860)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)

	for _, style := range []string{store.UIStyleClassic, store.UIStyleSmartisan} {
		m.SetUIStyle(style)
		m.SelectMessage(otpMsg.ID)
		m.otpCopiedKey.Set("")
		tt.Advance(200 * time.Millisecond)

		if _, ok := tt.Find("复制验证码"); !ok {
			t.Fatalf("风格 %s 下验证码邮件正文顶部应显示「复制验证码」按钮", style)
		}
		if err := tt.Click("复制验证码"); err != nil {
			t.Fatalf("风格 %s 下点击正文「复制验证码」失败: %v", style, err)
		}
		tt.Advance(150 * time.Millisecond)
		if copiedText != "741920" {
			t.Fatalf("风格 %s 下应仅复制纯验证码 741920，实际=%q", style, copiedText)
		}
		if !tt.HasText("已复制") {
			t.Fatalf("风格 %s 下点击正文验证码按钮后应切换为「已复制」", style)
		}

		// 切到普通邮件后验证码快捷条应消失
		m.SelectMessage(normalMsg.ID)
		tt.Advance(200 * time.Millisecond)
		if _, ok := tt.Find("复制验证码"); ok {
			t.Fatalf("风格 %s 下普通邮件正文顶部不应显示验证码复制按钮", style)
		}
	}

	assertZeroSignalViolations(t, tt)
}

func TestTrayPopoverOTPAndQuickDeleteModes(t *testing.T) {
	m := NewMailModel(nil, true)
	otpMsg := mail.Message{
		ID:        "tray-otp-1",
		AccountID: "acct-demo",
		FromName:  "验证码发件人",
		FromEmail: "842869737@qq.com",
		Subject:   "验证码测试",
		Snippet:   "验证码：453678",
		BodyText:  "验证码：453678",
		Date:      time.Now(),
		Unread:    true,
	}
	otherMsg := mail.Message{
		ID:        "tray-normal-2",
		AccountID: "acct-demo",
		FromName:  "项目周报",
		FromEmail: "pm@example.com",
		Subject:   "下周排期确认",
		Snippet:   "请查收下周排期表。",
		BodyText:  "请查收下周排期表。",
		Date:      time.Now().Add(-2 * time.Minute),
		Unread:    true,
	}
	m.messages.Set([]mail.Message{otpMsg, otherMsg})
	m.unreadCount.Set(2)

	snap := buildTrayPopoverSnapshot(m)
	if len(snap.Previews) != 2 {
		t.Fatalf("托盘快照应包含 2 条未读预览，实际=%d", len(snap.Previews))
	}
	if snap.Previews[0].VerificationCode != "453678" {
		t.Fatalf("首条验证码邮件应识别出 453678，实际=%q", snap.Previews[0].VerificationCode)
	}
	if snap.Previews[1].VerificationCode != "" {
		t.Fatalf("普通未读邮件不应识别出验证码，实际=%q", snap.Previews[1].VerificationCode)
	}

	state := newTrayPopoverSignal(snap)
	var openedID, copiedID, copiedCode, trashedID, purgedID string
	actions := trayPopoverActions{
		OnOpenMessage:            func(id string) { openedID = id },
		OnCopyCode:               func(id, code string) { copiedID, copiedCode = id, code },
		OnDeleteMessage:          func(id string) { trashedID = id },
		OnPermanentDeleteMessage: func(id string) { purgedID = id },
	}

	h := estimateTrayPopoverHeight(snap)
	tt := myui.NewTester(buildTrayPopoverView(state, actions), trayPopoverWidth, float32(h+120))
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)

	// 1. 点击验证码复制胶囊：只复制验证码，不冒泡打开邮件
	if err := tt.Click("复制验证码"); err != nil {
		t.Fatalf("点击托盘「复制验证码」胶囊失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if copiedID != otpMsg.ID || copiedCode != "453678" {
		t.Fatalf("托盘复制验证码回调异常: id=%q code=%q", copiedID, copiedCode)
	}
	if openedID != "" {
		t.Fatalf("点击验证码复制胶囊不应冒泡触发打开邮件，实际 openedID=%q", openedID)
	}
	if !tt.HasText("已复制 453678") {
		t.Fatal("点击托盘复制胶囊后应原地切换为「已复制 453678」")
	}

	// 2. 定位两条未读行的删除按钮（通过 AccessAll 按行 Y 坐标去重定位各自坐标）
	var delRects []myui.Rect
	for _, info := range tt.AccessAll() {
		if info.Name != "删除" || info.Bounds.Empty() {
			continue
		}
		dup := false
		for _, prev := range delRects {
			dy := info.Bounds.Y - prev.Y
			if dy < 0 {
				dy = -dy
			}
			if dy < 20 {
				dup = true
				break
			}
		}
		if !dup {
			delRects = append(delRects, info.Bounds)
		}
	}
	if len(delRects) < 2 {
		t.Fatalf("两条未读预览都应有删除图标按钮，实际=%d", len(delRects))
	}
	clickRect := func(r myui.Rect) {
		tt.ClickAt(r.Center())
	}

	// 点击首行删除 -> 悬浮弹出小菜单（仅含「移至废纸篓」和「彻底删除」），点外部区域自动关闭
	clickRect(delRects[0])
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("移至废纸篓"); !ok {
		t.Fatal("点击删除图标后应在旁边浮出「移至废纸篓」选项")
	}
	if _, ok := tt.Find("彻底删除"); !ok {
		t.Fatal("点击删除图标后应在旁边浮出「彻底删除」选项")
	}
	tt.ClickAt(myui.Point{X: 12, Y: 12})
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("移至废纸篓"); ok {
		t.Fatal("点击浮层外部区域后应自动关闭删除菜单")
	}

	clickRect(delRects[0])
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("移至废纸篓"); err != nil {
		t.Fatalf("点击「移至废纸篓」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if trashedID != otpMsg.ID {
		t.Fatalf("点击「移至废纸篓」应触发 OnDeleteMessage(%q)，实际=%q", otpMsg.ID, trashedID)
	}

	// 点击第二行删除 -> 彻底删除
	clickRect(delRects[1])
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("彻底删除"); err != nil {
		t.Fatalf("点击「彻底删除」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if purgedID != otherMsg.ID {
		t.Fatalf("点击「彻底删除」应触发 OnPermanentDeleteMessage(%q)，实际=%q", otherMsg.ID, purgedID)
	}

	// 3. 切换 Smartisan 风格与深色模式验证官方 Logo 及按钮均零违规
	smartSnap := snap
	smartSnap.Smartisan = true
	smartSnap.DarkMode = true
	state.Set(smartSnap)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 4. 验证 PermanentDeleteMessageByID 仅删除单封邮件，不误伤主列表已多选的其他邮件
	m.selectedIDs.Set(map[string]bool{otherMsg.ID: true})
	m.PermanentDeleteMessageByID(otpMsg.ID)
	remaining := m.messages.Peek()
	if len(remaining) != 1 || remaining[0].ID != otherMsg.ID {
		t.Fatalf("PermanentDeleteMessageByID 不应误删其他多选邮件，剩余=%+v", remaining)
	}
}
