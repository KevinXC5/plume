package ui

import (
	"log"
	"runtime"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
)

// trayCallbacks 定义托盘菜单、弹出卡片与点击事件回调，解耦窗口与业务状态操作。
type trayCallbacks struct {
	Snapshot                 func() trayPopoverSnapshot
	OnShowWindow             func()
	OnOpenUnread             func()
	OnOpenInbox              func()
	OnOpenMessage            func(msgID string)
	OnMarkRead               func(msgID string)
	OnCopyCode               func(msgID, code string)
	OnDeleteMessage          func(msgID string)
	OnPermanentDeleteMessage func(msgID string)
	OnOpenCompose            func()
	OnSyncNow                func()
	OnQuit                   func()
}

// trayController 统一管理 macOS 菜单栏与 Windows（及其他桌面平台）系统托盘，
// 实时同步右上角未读角标、深浅外观、原生毛玻璃弹出卡片与系统 Dock/任务栏角标。
type trayController struct {
	mu             sync.Mutex
	tray           *mygo.Tray
	contextMenu    *mygo.Menu
	unreadItem     *mygo.MenuItem
	panel          *mygo.Window
	panelState     *myui.Signal[trayPopoverSnapshot]
	panelSmartisan bool
	unread         int
	initialized    bool
	darkBar        bool
	destroyed      bool
	cb             trayCallbacks
}

// trayPopoverBackgroundColor 返回菜单栏弹出卡片的不透明自适应底色（浅/深色自动切换，
// 在 macOS 上连同 NSPopover 顶部箭头一并填色，彻底杜绝背后亮色窗口透底导致的文字发灰）。
func trayPopoverBackgroundColor(smartisan bool) string {
	if smartisan {
		return "light-dark(#FFFFFF, #25262A)"
	}
	return "light-dark(#FFFFFF, #1C1D22)"
}

// formatUnreadMenuItem 生成托盘快捷菜单顶部「未读邮件」状态项的清晰文案与徽章（不使用会退化为直角方块的背景徽标）。
func formatUnreadMenuItem(unread int) (label, badge string) {
	if unread <= 0 {
		return "暂无未读邮件", ""
	}
	return strconv.Itoa(unread) + " 封未读邮件", ""
}

func makeTrayMenuIcon(svg *myui.SVG) *mygo.MenuIcon {
	if svg == nil {
		return nil
	}
	icon, err := mygo.NewMenuIconSVG(svg, true)
	if err != nil {
		return nil
	}
	return icon
}

func newTrayController(initialUnread int, cb trayCallbacks) *trayController {
	if initialUnread < 0 {
		initialUnread = 0
	}
	tc := &trayController{
		unread: initialUnread,
		cb:     cb,
	}

	initLabel, initBadge := formatUnreadMenuItem(initialUnread)
	unreadItem := &mygo.MenuItem{
		ID:    "plume-tray-unread",
		Label: initLabel,
		Badge: initBadge,
		Icon:  makeTrayMenuIcon(icoMail),
		Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			tc.mu.Lock()
			hasUnread := tc.unread > 0
			tc.mu.Unlock()
			if hasUnread {
				if tc.cb.OnOpenUnread != nil {
					tc.cb.OnOpenUnread()
				}
				return
			}
			if tc.cb.OnOpenInbox != nil {
				tc.cb.OnOpenInbox()
			}
		},
	}
	tc.unreadItem = unreadItem

	trayMenu := mygo.NewMenu([]*mygo.MenuItem{
		unreadItem,
		mygo.Separator(),
		{
			ID:    "plume-tray-show",
			Label: "打开 Plume",
			Icon:  makeTrayMenuIcon(icoInbox),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if tc.cb.OnShowWindow != nil {
					tc.cb.OnShowWindow()
				}
			},
		},
		{
			ID:    "plume-tray-compose",
			Label: "写邮件",
			Icon:  makeTrayMenuIcon(icoCompose),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if tc.cb.OnOpenCompose != nil {
					tc.cb.OnOpenCompose()
				}
			},
		},
		{
			ID:    "plume-tray-sync",
			Label: "立即同步",
			Icon:  makeTrayMenuIcon(icoRefresh),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if tc.cb.OnSyncNow != nil {
					tc.cb.OnSyncNow()
				}
			},
		},
		mygo.Separator(),
		{
			ID:          "plume-tray-quit",
			Label:       "退出 Plume",
			Accelerator: "CmdOrCtrl+Q",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if tc.cb.OnQuit != nil {
					tc.cb.OnQuit()
				}
			},
		},
	})
	tc.contextMenu = trayMenu

	opts := mygo.TrayOptions{
		ID:      "plume-main-tray",
		ToolTip: formatTrayToolTip(initialUnread),
	}

	tc.darkBar = mygo.Theme.IsDark()
	if runtime.GOOS == "darwin" {
		// macOS 菜单栏采用信封+左上羽毛图标 + 右上角红底白字未读角标（不拼接右侧文字）；
		// 不直接绑定静态 Menu，以便左键打开原生毛玻璃 Popover，右键弹出快捷菜单。
		iconPNG, isTemplate := macTrayIconPNG(tc.darkBar, initialUnread)
		opts.Icon = iconPNG
		opts.IconIsTemplate = isTemplate
	} else {
		opts.Menu = trayMenu
		opts.Icon = windowsTrayIconPNG(tc.darkBar, initialUnread)
		opts.IconIsTemplate = false
	}

	t, err := mygo.NewTray(opts)
	if err != nil {
		log.Printf("[ui] 创建菜单栏/系统托盘图标失败: %v", err)
		mygo.App.SetBadgeCount(initialUnread)
		return tc
	}

	tc.tray = t
	tc.initialized = true

	// 创建后立刻校正一次真实菜单栏/任务栏深浅外观（壁纸半透明或独立任务栏色可能与 App 主题不同）
	if actualDark := t.Dark(); actualDark != tc.darkBar {
		tc.darkBar = actualDark
		tc.applyIcon(t, actualDark, initialUnread)
	}
	t.OnAppearanceChange(func() {
		tc.syncAppearance()
	})

	if runtime.GOOS == "darwin" {
		t.OnClick(func() {
			tc.TogglePopover()
		})
		t.OnRightClick(func() {
			tc.popupContextMenu()
		})
	} else {
		// Windows 上左键单击托盘图标直接唤起主窗口，右键自动弹出菜单。
		t.OnClick(func() {
			if tc.cb.OnShowWindow != nil {
				tc.cb.OnShowWindow()
			}
		})
	}

	// 同步 macOS Dock 与 Windows 任务栏系统角标
	mygo.App.SetBadgeCount(initialUnread)
	return tc
}

func (tc *trayController) applyIcon(t *mygo.Tray, darkBar bool, unread int) {
	if t == nil {
		return
	}
	if runtime.GOOS == "darwin" {
		iconPNG, isTemplate := macTrayIconPNG(darkBar, unread)
		_ = t.SetIcon(iconPNG, isTemplate)
		return
	}
	_ = t.SetIcon(windowsTrayIconPNG(darkBar, unread), false)
}

// TogglePopover 打开或关闭 macOS 菜单栏原生毛玻璃弹出卡片。
func (tc *trayController) TogglePopover() {
	if tc == nil {
		return
	}
	tc.mu.Lock()
	if tc.destroyed || tc.tray == nil {
		tc.mu.Unlock()
		return
	}
	if tc.panel != nil {
		panel := tc.panel
		tc.panel = nil
		tc.panelState = nil
		tc.mu.Unlock()
		panel.Close()
		return
	}
	t := tc.tray
	snapFn := tc.cb.Snapshot
	unread := tc.unread
	tc.mu.Unlock()

	snap := trayPopoverSnapshot{UnreadCount: unread, HasAccounts: true}
	if snapFn != nil {
		snap = snapFn()
	}

	state := newTrayPopoverSignal(snap)
	actions := trayPopoverActions{
		OnShowWindow: func() {
			tc.ClosePopover()
			if tc.cb.OnShowWindow != nil {
				tc.cb.OnShowWindow()
			}
		},
		OnOpenUnread: func() {
			tc.ClosePopover()
			if tc.cb.OnOpenUnread != nil {
				tc.cb.OnOpenUnread()
			}
		},
		OnOpenMessage: func(msgID string) {
			tc.ClosePopover()
			if tc.cb.OnOpenMessage != nil {
				tc.cb.OnOpenMessage(msgID)
			}
		},
		OnMarkRead: func(msgID string) {
			if tc.cb.OnMarkRead != nil {
				tc.cb.OnMarkRead(msgID)
			}
		},
		OnCopyCode: func(msgID, code string) {
			if tc.cb.OnCopyCode != nil {
				tc.cb.OnCopyCode(msgID, code)
			}
		},
		OnDeleteMessage: func(msgID string) {
			if tc.cb.OnDeleteMessage != nil {
				tc.cb.OnDeleteMessage(msgID)
			}
		},
		OnPermanentDeleteMessage: func(msgID string) {
			if tc.cb.OnPermanentDeleteMessage != nil {
				tc.cb.OnPermanentDeleteMessage(msgID)
			}
		},
		OnOpenCompose: func() {
			tc.ClosePopover()
			if tc.cb.OnOpenCompose != nil {
				tc.cb.OnOpenCompose()
			}
		},
		OnSyncNow: func() {
			if tc.cb.OnSyncNow != nil {
				tc.cb.OnSyncNow()
			}
		},
		OnQuit: func() {
			tc.ClosePopover()
			if tc.cb.OnQuit != nil {
				tc.cb.OnQuit()
			}
		},
	}

	panel := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:            t,
		Placement:       mygo.PlacementBottom,
		Gap:             4,
		Width:           trayPopoverWidth,
		Height:          estimateTrayPopoverHeight(snap),
		FitContent:      true,
		MinWidth:        trayPopoverWidth,
		MaxWidth:        trayPopoverWidth,
		MinHeight:       trayPopoverMinHeight,
		MaxHeight:       trayPopoverMaxHeight,
		Focusable:       true,
		Shadow:          true,
		Popover:         true,
		BackgroundColor: trayPopoverBackgroundColor(snap.Smartisan),
		Content:         myui.View(buildTrayPopoverView(state, actions)),
	})

	tc.mu.Lock()
	if tc.destroyed {
		tc.mu.Unlock()
		panel.Close()
		return
	}
	tc.panel = panel
	tc.panelState = state
	tc.panelSmartisan = snap.Smartisan
	tc.mu.Unlock()

	panel.OnClosed(func() {
		tc.mu.Lock()
		if tc.panel == panel {
			tc.panel = nil
			tc.panelState = nil
		}
		tc.mu.Unlock()
	})
}

// ClosePopover 若弹出卡片当前可见则关闭它。
func (tc *trayController) ClosePopover() {
	if tc == nil {
		return
	}
	tc.mu.Lock()
	panel := tc.panel
	tc.panel = nil
	tc.panelState = nil
	tc.mu.Unlock()
	if panel != nil {
		panel.Close()
	}
}

// RefreshPopover 仅在弹出卡片已打开时同步最新未读预览与同步状态（关闭时零开销）。
func (tc *trayController) RefreshPopover() {
	if tc == nil {
		return
	}
	tc.mu.Lock()
	if tc.destroyed || tc.panel == nil || tc.panelState == nil {
		tc.mu.Unlock()
		return
	}
	panel := tc.panel
	state := tc.panelState
	prevSmartisan := tc.panelSmartisan
	snapFn := tc.cb.Snapshot
	tc.mu.Unlock()

	if snapFn == nil || panel.IsDestroyed() {
		return
	}
	snap := snapFn()
	if snap.Smartisan != prevSmartisan {
		tc.mu.Lock()
		if tc.panel == panel {
			tc.panelSmartisan = snap.Smartisan
		}
		tc.mu.Unlock()
		_ = panel.SetBackgroundColor(trayPopoverBackgroundColor(snap.Smartisan))
	}
	panel.Update(func() {
		state.Set(snap)
	})
}

func (tc *trayController) popupContextMenu() {
	if tc == nil {
		return
	}
	tc.ClosePopover()
	tc.mu.Lock()
	if tc.destroyed || tc.tray == nil || tc.contextMenu == nil {
		tc.mu.Unlock()
		return
	}
	t := tc.tray
	menu := tc.contextMenu
	tc.mu.Unlock()

	// 临时挂载菜单以供本次右键弹出，结束后清除以保持左键单击打开 Popover
	t.SetMenu(menu)
	defer t.SetMenu(nil)
	t.PopUpMenu()
}

// UpdateUnread 在未读邮件数量变化时增量更新菜单栏/托盘角标、快捷菜单状态项、弹出卡片与系统角标。
func (tc *trayController) UpdateUnread(unread int) {
	if tc == nil {
		return
	}
	if unread < 0 {
		unread = 0
	}

	tc.mu.Lock()
	if tc.destroyed || (tc.initialized && tc.unread == unread) {
		tc.mu.Unlock()
		return
	}
	tc.unread = unread
	tc.initialized = true
	t := tc.tray
	item := tc.unreadItem
	darkBar := tc.darkBar
	tc.mu.Unlock()

	if item != nil {
		label, badge := formatUnreadMenuItem(unread)
		item.SetLabel(label)
		item.SetBadge(badge)
	}

	if t != nil {
		t.SetToolTip(formatTrayToolTip(unread))
		tc.applyIcon(t, darkBar, unread)
	}

	mygo.App.SetBadgeCount(unread)
	tc.RefreshPopover()
}

func (tc *trayController) syncAppearance() {
	if tc == nil {
		return
	}
	tc.mu.Lock()
	if tc.destroyed || tc.tray == nil {
		tc.mu.Unlock()
		return
	}
	t := tc.tray
	prevDark := tc.darkBar
	tc.mu.Unlock()

	dark := t.Dark()
	if dark == prevDark {
		return
	}

	tc.mu.Lock()
	if tc.destroyed {
		tc.mu.Unlock()
		return
	}
	tc.darkBar = dark
	unread := tc.unread
	tc.mu.Unlock()

	tc.applyIcon(t, dark, unread)
}

// Destroy 在应用退出前清理弹出卡片、托盘图标与系统角标。
func (tc *trayController) Destroy() {
	if tc == nil {
		return
	}
	tc.mu.Lock()
	if tc.destroyed {
		tc.mu.Unlock()
		return
	}
	tc.destroyed = true
	panel := tc.panel
	tc.panel = nil
	tc.panelState = nil
	t := tc.tray
	tc.tray = nil
	tc.mu.Unlock()

	if panel != nil {
		panel.Close()
	}
	if t != nil {
		t.Destroy()
	}
	mygo.App.SetBadgeCount(0)
}
