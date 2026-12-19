package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"
)

func TestTrayUnreadFormatting(t *testing.T) {
	if got := formatTrayBadge(0); got != "" {
		t.Fatalf("0 未读时角标应为空，实际=%q", got)
	}
	if got := formatTrayBadge(-3); got != "" {
		t.Fatalf("负数未读时角标应为空，实际=%q", got)
	}
	if got := formatTrayBadge(7); got != "7" {
		t.Fatalf("7 封未读角标异常: %q", got)
	}
	if got := formatTrayBadge(99); got != "99" {
		t.Fatalf("99 封未读角标异常: %q", got)
	}
	if got := formatTrayBadge(100); got != "99+" {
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
	if lbl, badge := formatUnreadMenuItem(128); lbl != "128 封未读邮件" || badge != "" {
		t.Fatalf("128 未读菜单项应采用清晰文案且不使用直角背景徽章: label=%q badge=%q", lbl, badge)
	}
}

func TestMacTrayIconPNGAndBadge(t *testing.T) {
	raw, isTemplate := macTrayIconPNG(false, 0)
	if !isTemplate {
		t.Fatal("0 未读时 macOS 菜单栏图标应为模板图标")
	}
	if len(raw) == 0 {
		t.Fatal("macOS 菜单栏模板图标 PNG 不应为空")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("解码 macOS 模板图标失败: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != macTrayBaseWidth || b.Dy() != macTrayIconHeight {
		t.Fatalf("0 未读模板图标尺寸应为 %dx%d，实际=%dx%d", macTrayBaseWidth, macTrayIconHeight, b.Dx(), b.Dy())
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
	if opaqueBlack < 200 || transparent < 800 {
		t.Fatalf("模板图标前景/透明比例异常: opaqueBlack=%d transparent=%d", opaqueBlack, transparent)
	}

	// 验证有未读时：深/浅色菜单栏分别返回带右上角红底白字角标的非模板高清图标
	for _, dark := range []bool{false, true} {
		one, tpl1 := macTrayIconPNG(dark, 1)
		two, tpl2 := macTrayIconPNG(dark, 42)
		over99, tpl3 := macTrayIconPNG(dark, 128)
		over99Again, _ := macTrayIconPNG(dark, 256)

		if tpl1 || tpl2 || tpl3 {
			t.Fatalf("有未读时 macOS 菜单栏图标应关闭模板模式以保留红底白字角标 (dark=%v)", dark)
		}
		if bytes.Equal(one, two) || bytes.Equal(two, over99) {
			t.Fatalf("不同未读数的 macOS 图标应不同 (dark=%v)", dark)
		}
		if !bytes.Equal(over99, over99Again) {
			t.Fatalf("超过 99 封未读应复用 99+ 缓存 (dark=%v)", dark)
		}

		oneImg, err := png.Decode(bytes.NewReader(one))
		if err != nil {
			t.Fatalf("解码 1 未读 macOS 图标失败: %v", err)
		}
		ob := oneImg.Bounds()
		if ob.Dy() != macTrayIconHeight || ob.Dx() != macTrayIconWidthForBadge("1") {
			t.Fatalf("1 未读图标尺寸异常: %dx%d", ob.Dx(), ob.Dy())
		}
		redPixels := 0
		whitePixels := 0
		for y := 0; y < macTrayIconHeight/2+6; y++ {
			for x := ob.Dx() / 2; x < ob.Dx(); x++ {
				c := color.NRGBAModel.Convert(oneImg.At(x, y)).(color.NRGBA)
				if c.A > 220 && c.R > 210 && c.G < 80 && c.B < 80 {
					redPixels++
				}
				if c.A > 220 && c.R > 240 && c.G > 240 && c.B > 240 {
					whitePixels++
				}
			}
		}
		if redPixels < 250 || whitePixels < 50 {
			t.Fatalf("macOS 右上角未读角标像素异常 (dark=%v): red=%d white=%d", dark, redPixels, whitePixels)
		}
	}

	lightOne, _ := macTrayIconPNG(false, 1)
	darkOne, _ := macTrayIconPNG(true, 1)
	if bytes.Equal(lightOne, darkOne) {
		t.Fatal("深色与浅色菜单栏下的有未读图标前景色应有差异")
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
		if redPixels < 150 || whitePixels < 30 {
			t.Fatalf("Windows 托盘未读角标像素异常 (dark=%v): red=%d white=%d", dark, redPixels, whitePixels)
		}
	}
}

func TestTrayPopoverViewZeroSignalViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	snap := buildTrayPopoverSnapshot(m)
	if snap.UnreadCount <= 0 || len(snap.Previews) == 0 {
		t.Fatalf("演示模式下托盘弹出卡片应包含未读预览，实际 unread=%d previews=%d", snap.UnreadCount, len(snap.Previews))
	}

	state := newTrayPopoverSignal(snap)
	var openedID, markedID string
	var composeClicked, syncClicked, showClicked, quitClicked bool

	actions := trayPopoverActions{
		OnShowWindow:  func() { showClicked = true },
		OnOpenUnread:  func() {},
		OnOpenMessage: func(id string) { openedID = id },
		OnMarkRead:    func(id string) { markedID = id },
		OnOpenCompose: func() { composeClicked = true },
		OnSyncNow:     func() { syncClicked = true },
		OnQuit:        func() { quitClicked = true },
	}

	h := estimateTrayPopoverHeight(snap)
	tt := myui.NewTester(buildTrayPopoverView(state, actions), trayPopoverWidth, float32(h))
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 切换到 0 未读空态与同步中态，验证全程零信号违规
	state.Set(trayPopoverSnapshot{UnreadCount: 0, Syncing: true, HasAccounts: true})
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 切换回多封未读态（含“查看全部”入口）
	many := snap
	many.UnreadCount = 12
	state.Set(many)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if got := trayPopoverBackgroundColor(false); got != "light-dark(#FFFFFF, #1C1D22)" {
		t.Fatalf("默认风格菜单栏弹窗背景色异常: got=%q", got)
	}
	if got := trayPopoverBackgroundColor(true); got != "light-dark(#FFFFFF, #25262A)" {
		t.Fatalf("锤子风格菜单栏弹窗背景色异常: got=%q", got)
	}

	_, _, _, _, _, _ = openedID, markedID, composeClicked, syncClicked, showClicked, quitClicked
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

	m.MarkAllCurrentRead()
	tt.Advance(200 * time.Millisecond)
	if got := m.unreadCount.Peek(); got != 0 {
		t.Fatalf("全部标已读后未读数应为 0，实际=%d", got)
	}
	if len(reported) == 0 || reported[len(reported)-1] != 0 {
		t.Fatalf("未读清零时未触发 onUnreadChange(0)，回调记录=%v", reported)
	}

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

	// 验证新增的 MarkRead 立即清除未读
	m.MarkRead(msgs[0].ID)
	tt.Advance(200 * time.Millisecond)
	if got := m.unreadCount.Peek(); got != 0 {
		t.Fatalf("MarkRead 后未读数应归零，实际=%d", got)
	}

	assertZeroSignalViolations(t, tt)
}

// TestExportTrayVisualPreview 按需导出菜单栏图标对比图与弹出卡片预览图（仅在 PLUME_TRAY_PREVIEW_DIR 设置时运行）。
func TestExportTrayVisualPreview(t *testing.T) {
	outDir := os.Getenv("PLUME_TRAY_PREVIEW_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. 导出浅色与深色菜单栏图标条（覆盖 0~9 全部数字与两位数、99+）
	counts := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 48, 99, 128}
	sheet := image.NewNRGBA(image.Rect(0, 0, 1780, 260))
	// 上半深色菜单栏（类似用户截图灰蓝背景），下半浅色菜单栏
	draw.Draw(sheet, image.Rect(0, 0, 1780, 130), &image.Uniform{C: color.NRGBA{R: 78, G: 88, B: 100, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(sheet, image.Rect(0, 130, 1780, 260), &image.Uniform{C: color.NRGBA{R: 238, G: 240, B: 244, A: 255}}, image.Point{}, draw.Src)

	for rowIdx, dark := range []bool{true, false} {
		curX := 28
		baseY := rowIdx*130 + 29
		for _, n := range counts {
			raw, isTpl := macTrayIconPNG(dark, n)
			src, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			sb := src.Bounds()
			for y := 0; y < sb.Dy(); y++ {
				for x := 0; x < sb.Dx(); x++ {
					c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
					if isTpl && dark && c.A > 0 {
						// 模拟 macOS 深色菜单栏自动将模板图标着为白色
						c.R, c.G, c.B = 255, 255, 255
					}
					blendOver(sheet, curX+x, baseY+y, c)
				}
			}
			curX += sb.Dx() + 34
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, sheet); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "tray_icons_preview.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. 导出弹出卡片浅色与深色预览
	m := NewMailModel(nil, true)
	snap := buildTrayPopoverSnapshot(m)
	snap.UnreadCount = 6
	for _, tc := range []struct {
		name string
		dark bool
		snap trayPopoverSnapshot
	}{
		{"popover_unread_light.png", false, snap},
		{"popover_unread_dark.png", true, snap},
		{"popover_empty_light.png", false, trayPopoverSnapshot{UnreadCount: 0, HasAccounts: true}},
	} {
		state := newTrayPopoverSignal(tc.snap)
		h := estimateTrayPopoverHeight(tc.snap)
		tt := myui.NewTester(buildTrayPopoverView(state, trayPopoverActions{}), trayPopoverWidth, float32(h))
		tt.SetScale(2)
		tt.SetDark(tc.dark)
		tt.Advance(250 * time.Millisecond)
		shot := tt.Image()
		var pbuf bytes.Buffer
		if err := png.Encode(&pbuf, shot); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, tc.name), pbuf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
