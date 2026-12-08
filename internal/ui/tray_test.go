package ui

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

func TestTrayUnreadFormatting(t *testing.T) {
	if got := formatMacTrayTitle(0); got != "" {
		t.Fatalf("0 未读时 macOS 菜单栏标题应为空，实际=%q", got)
	}
	if got := formatMacTrayTitle(-3); got != "" {
		t.Fatalf("负数未读时 macOS 菜单栏标题应为空，实际=%q", got)
	}
	if got := formatMacTrayTitle(7); got != "7" {
		t.Fatalf("7 封未读标题异常: %q", got)
	}
	if got := formatMacTrayTitle(99); got != "99" {
		t.Fatalf("99 封未读标题异常: %q", got)
	}
	if got := formatMacTrayTitle(100); got != "99+" {
		t.Fatalf("100 封未读应折叠为 99+，实际=%q", got)
	}

	if got := formatTrayToolTip(0); got != "Plume 邮件客户端" {
		t.Fatalf("0 未读 Tooltip 异常: %q", got)
	}
	if got := formatTrayToolTip(128); got != "Plume · 128 封未读邮件" {
		t.Fatalf("128 未读 Tooltip 应显示精确数量，实际=%q", got)
	}

	if lbl, badge := formatUnreadMenuItem(0); lbl != "暂无未读邮件" || badge != "" {
		t.Fatalf("0 未读菜单项异常: label=%q badge=%q", lbl, badge)
	}
	if lbl, badge := formatUnreadMenuItem(128); lbl != "未读邮件" || badge != "128" {
		t.Fatalf("128 未读菜单项应显示精确数字徽章: label=%q badge=%q", lbl, badge)
	}
}

func TestMacTrayTemplateIconPNG(t *testing.T) {
	raw := macTrayTemplateIcon()
	if len(raw) == 0 {
		t.Fatal("macOS 菜单栏模板图标 PNG 不应为空")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("解码 macOS 模板图标失败: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != macTrayIconWidth || b.Dy() != macTrayIconHeight {
		t.Fatalf("模板图标尺寸应为 %dx%d，实际=%dx%d", macTrayIconWidth, macTrayIconHeight, b.Dx(), b.Dy())
	}

	opaqueBlack := 0
	transparent := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 0 {
				transparent++
				continue
			}
			// 模板图标仅使用纯黑像素配合透明度
			if c.R != 0 || c.G != 0 || c.B != 0 {
				t.Fatalf("模板图标像素 (%d,%d) 必须为纯黑通道，实际=%+v", x, y, c)
			}
			if c.A > 200 {
				opaqueBlack++
			}
		}
	}
	if opaqueBlack < 60 || transparent < 200 {
		t.Fatalf("模板图标前景/透明比例异常: opaqueBlack=%d transparent=%d", opaqueBlack, transparent)
	}
}

func TestWindowsTrayIconBadgeRenderingAndCache(t *testing.T) {
	for _, dark := range []bool{false, true} {
		zero := windowsTrayIconPNG(dark, 0)
		one := windowsTrayIconPNG(dark, 1)
		twoDigits := windowsTrayIconPNG(dark, 42)
		over99 := windowsTrayIconPNG(dark, 128)
		over99Again := windowsTrayIconPNG(dark, 256)

		if len(zero) == 0 || len(one) == 0 || len(twoDigits) == 0 || len(over99) == 0 {
			t.Fatalf("Windows 托盘图标 PNG 不应为空 (dark=%v)", dark)
		}
		if bytes.Equal(zero, one) {
			t.Fatalf("有未读与无未读托盘图标应存在视觉差异 (dark=%v)", dark)
		}
		if bytes.Equal(one, twoDigits) || bytes.Equal(twoDigits, over99) {
			t.Fatalf("不同未读数的角标图标应不同 (dark=%v)", dark)
		}
		if !bytes.Equal(over99, over99Again) {
			t.Fatalf("超过 99 封未读应复用 99+ 角标缓存 (dark=%v)", dark)
		}

		// 验证 1 封未读时右上角区域存在明显的红色角标像素与白色数字像素
		img, err := png.Decode(bytes.NewReader(one))
		if err != nil {
			t.Fatalf("解码 Windows 托盘图标失败: %v", err)
		}
		b := img.Bounds()
		if b.Dx() != winTrayIconSize || b.Dy() != winTrayIconSize {
			t.Fatalf("Windows 托盘图标尺寸应为 %dx%d，实际=%dx%d", winTrayIconSize, winTrayIconSize, b.Dx(), b.Dy())
		}
		redPixels := 0
		whitePixels := 0
		for y := 0; y < winTrayIconSize/2+4; y++ {
			for x := winTrayIconSize / 2; x < winTrayIconSize; x++ {
				c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				if c.A > 220 && c.R > 200 && c.G < 80 && c.B < 80 {
					redPixels++
				}
				if c.A > 220 && c.R > 240 && c.G > 240 && c.B > 240 {
					whitePixels++
				}
			}
		}
		if redPixels < 150 || whitePixels < 40 {
			t.Fatalf("Windows 托盘未读角标像素异常 (dark=%v): red=%d white=%d", dark, redPixels, whitePixels)
		}
	}
}

func TestUnreadChangeHookReactsToReadToggle(t *testing.T) {
	m := NewMailModel(nil, true)
	var reported []int
	m.onUnreadChange = func(unread int) {
		reported = append(reported, unread)
	}

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(300 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	initUnread := m.unreadCount.Peek()
	if initUnread <= 0 {
		t.Fatalf("演示模式初始应包含未读邮件，实际=%d", initUnread)
	}

	// 将当前列表全部标为已读，验证未读回调立刻同步到 0
	m.MarkAllCurrentRead()
	tt.Advance(200 * time.Millisecond)
	if got := m.unreadCount.Peek(); got != 0 {
		t.Fatalf("全部标已读后未读数应为 0，实际=%d", got)
	}
	if len(reported) == 0 || reported[len(reported)-1] != 0 {
		t.Fatalf("未读清零时未触发 onUnreadChange(0)，回调记录=%v", reported)
	}

	// 再将首封邮件标为未读，验证未读回调立刻同步回 1
	msgs := m.messages.Peek()
	if len(msgs) == 0 {
		t.Fatal("演示邮件列表不应为空")
	}
	m.MarkUnread(msgs[0].ID)
	tt.Advance(200 * time.Millisecond)
	if got := m.unreadCount.Peek(); got != 1 {
		t.Fatalf("重新标未读后未读数应为 1，实际=%d", got)
	}
	if reported[len(reported)-1] != 1 {
		t.Fatalf("标未读时未触发 onUnreadChange(1)，回调记录=%v", reported)
	}

	assertZeroSignalViolations(t, tt)
}
