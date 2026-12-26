package ui

import (
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

const (
	copiedHUDWidth    = 252
	copiedHUDHeight   = 52
	copiedHUDDuration = 1700 * time.Millisecond
)

var (
	copiedHUDMu    sync.Mutex
	copiedHUDWin   *mygo.Window
	copiedHUDTimer *time.Timer
	copiedHUDSeq   uint64

	colCopiedHUDBg     = s.LightDark(s.RGBA(24, 24, 27, 0.92), s.RGBA(36, 38, 46, 0.95))
	colCopiedHUDBorder = s.LightDark(s.RGBA(255, 255, 255, 0.14), s.RGBA(255, 255, 255, 0.16))
	colCopiedHUDFg     = s.Hex("#FFFFFF")
	colCopiedHUDCode   = s.Hex("#86EFAC")
	colCopiedHUDIconBg = s.RGBA(34, 197, 94, 0.22)
)

// showCopiedHUD 在当前活跃屏幕顶部弹出极轻量、不抢焦点的「已复制」胶囊提示，
// 1.7 秒后自动销毁，专用于后台系统通知点击「复制验证码」等主窗口不可见场景。
func showCopiedHUD(title, code string) {
	title = strings.TrimSpace(title)
	code = strings.TrimSpace(code)
	if title == "" {
		title = "已复制验证码"
	}

	mygo.RunOnMain(func() {
		copiedHUDMu.Lock()
		copiedHUDSeq++
		seq := copiedHUDSeq
		if copiedHUDTimer != nil {
			copiedHUDTimer.Stop()
			copiedHUDTimer = nil
		}
		if copiedHUDWin != nil {
			old := copiedHUDWin
			copiedHUDWin = nil
			if !old.IsDestroyed() {
				old.Close()
			}
		}
		copiedHUDMu.Unlock()

		// 定位在鼠标所在显示器的顶部居中（避开系统菜单栏）
		disp := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
		work := disp.WorkArea
		if work.Width <= 0 || work.Height <= 0 {
			work = mygo.Screen.PrimaryDisplay().WorkArea
		}
		posX := work.X + (work.Width-copiedHUDWidth)/2
		posY := work.Y + 18

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:             "Plume 提示",
			Width:             copiedHUDWidth,
			Height:            copiedHUDHeight,
			Position:          &mygo.Point{X: posX, Y: posY},
			Frameless:         true,
			Transparent:       true,
			Panel:             true,
			DisableFocus:      true,
			AlwaysOnTop:       true,
			IgnoreMouseEvents: true,
			SkipTaskbar:       true,
			DisableResize:     true,
			DisableMove:       true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableClose:      true,
			DisableShadow:     true,
			Content: myui.View(func() {
				myui.Current().Root().Style(s.Background(s.Transparent))
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					centerBoth,
					s.Padding(4),
				).Children(func() {
					myui.Row().Style(
						s.Height(40),
						s.Padding(0, 16, 0, 11),
						s.Radius(20),
						s.Align(s.Center),
						s.Gap(9),
						s.Background(colCopiedHUDBg),
						s.BorderWidth(1),
						s.BorderColor(colCopiedHUDBorder),
						s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.24)}),
						s.Enter(s.Opacity(0), s.Y(-8), s.Scale(0.95)),
						myui.Animate(trPopup),
					).Children(func() {
						myui.Row().Style(
							s.Width(22),
							s.Height(22),
							s.Radius(11),
							centerBoth,
							s.NoShrink(true),
							s.Background(colCopiedHUDIconBg),
						).Children(func() {
							myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.TextColor(colCopiedHUDCode))
						})
						myui.Text(title).Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.TextColor(colCopiedHUDFg),
							s.SingleLine(true),
						)
						if code != "" {
							myui.Text(code).Style(
								s.FontSize(13.5),
								s.FontWeight(s.Bold),
								s.TextColor(colCopiedHUDCode),
								s.SingleLine(true),
							)
						}
					})
				})
			}),
		})

		copiedHUDMu.Lock()
		if copiedHUDSeq != seq {
			copiedHUDMu.Unlock()
			if !win.IsDestroyed() {
				win.Close()
			}
			return
		}
		copiedHUDWin = win
		copiedHUDTimer = time.AfterFunc(copiedHUDDuration, func() {
			mygo.RunOnMain(func() {
				copiedHUDMu.Lock()
				if copiedHUDSeq != seq {
					copiedHUDMu.Unlock()
					return
				}
				w := copiedHUDWin
				copiedHUDWin = nil
				copiedHUDTimer = nil
				copiedHUDMu.Unlock()
				if w != nil && !w.IsDestroyed() {
					w.Close()
				}
			})
		})
		copiedHUDMu.Unlock()
	})
}

// closeCopiedHUD 在应用退出时立即清理可能仍在显示的后台轻提示窗。
func closeCopiedHUD() {
	copiedHUDMu.Lock()
	copiedHUDSeq++
	if copiedHUDTimer != nil {
		copiedHUDTimer.Stop()
		copiedHUDTimer = nil
	}
	w := copiedHUDWin
	copiedHUDWin = nil
	copiedHUDMu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
	}
}
