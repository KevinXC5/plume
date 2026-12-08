package ui

import (
	"log"
	"runtime"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
)

// trayCallbacks 定义托盘菜单和点击事件回调，解耦窗口与业务状态操作。
type trayCallbacks struct {
	OnShowWindow  func()
	OnOpenUnread  func()
	OnOpenInbox   func()
	OnOpenCompose func()
	OnSyncNow     func()
	OnQuit        func()
}

// trayController 统一管理 macOS 菜单栏与 Windows（及其他桌面平台）系统托盘，
// 实时同步未读邮件数量、深浅外观与系统 Dock/任务栏角标。
type trayController struct {
	mu           sync.Mutex
	tray         *mygo.Tray
	unreadItem   *mygo.MenuItem
	unread       int
	initialized  bool
	darkBar      bool
	destroyed    bool
	onOpenUnread func()
	onOpenInbox  func()
}

// formatUnreadMenuItem 生成托盘菜单顶部「未读邮件」状态项的文案与徽章。
func formatUnreadMenuItem(unread int) (label, badge string) {
	if unread <= 0 {
		return "暂无未读邮件", ""
	}
	return "未读邮件", strconv.Itoa(unread)
}

func newTrayController(initialUnread int, cb trayCallbacks) *trayController {
	if initialUnread < 0 {
		initialUnread = 0
	}
	tc := &trayController{
		unread:       initialUnread,
		onOpenUnread: cb.OnOpenUnread,
		onOpenInbox:  cb.OnOpenInbox,
	}

	initLabel, initBadge := formatUnreadMenuItem(initialUnread)
	unreadItem := &mygo.MenuItem{
		ID:    "plume-tray-unread",
		Label: initLabel,
		Badge: initBadge,
		Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			tc.mu.Lock()
			hasUnread := tc.unread > 0
			tc.mu.Unlock()
			if hasUnread {
				if tc.onOpenUnread != nil {
					tc.onOpenUnread()
				}
				return
			}
			if tc.onOpenInbox != nil {
				tc.onOpenInbox()
			}
		},
	}
	if initialUnread > 0 {
		unreadItem.BadgeShape = mygo.BadgeShapePill
		unreadItem.BadgeColor = "#EF4444"
		unreadItem.BadgeTextColor = "#FFFFFF"
	}
	tc.unreadItem = unreadItem

	trayMenu := mygo.NewMenu([]*mygo.MenuItem{
		unreadItem,
		mygo.Separator(),
		{
			ID:    "plume-tray-show",
			Label: "显示 Plume",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if cb.OnShowWindow != nil {
					cb.OnShowWindow()
				}
			},
		},
		{
			ID:    "plume-tray-compose",
			Label: "写邮件",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if cb.OnOpenCompose != nil {
					cb.OnOpenCompose()
				}
			},
		},
		{
			ID:    "plume-tray-sync",
			Label: "立即同步",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if cb.OnSyncNow != nil {
					cb.OnSyncNow()
				}
			},
		},
		mygo.Separator(),
		{
			ID:          "plume-tray-quit",
			Label:       "退出 Plume",
			Accelerator: "CmdOrCtrl+Q",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if cb.OnQuit != nil {
					cb.OnQuit()
				}
			},
		},
	})

	opts := mygo.TrayOptions{
		ID:      "plume-main-tray",
		ToolTip: formatTrayToolTip(initialUnread),
		Menu:    trayMenu,
	}

	if runtime.GOOS == "darwin" {
		// macOS 菜单栏采用单色透明模板图标 + 右侧等宽数字未读数，原生融入浅/深/Liquid Glass 菜单栏。
		opts.Icon = macTrayTemplateIcon()
		opts.IconIsTemplate = true
		opts.Title = formatMacTrayTitle(initialUnread)
	} else {
		// Windows 等平台采用带右上角红底白字未读角标的高清托盘图标。
		tc.darkBar = mygo.Theme.IsDark()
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

	if runtime.GOOS != "darwin" {
		// Windows 上左键单击托盘图标直接唤起主窗口，右键自动弹出菜单。
		t.OnClick(func() {
			if cb.OnShowWindow != nil {
				cb.OnShowWindow()
			}
		})
		// 创建后校正一次真实任务栏深浅色（Windows 任务栏外观与 App 深浅模式可能独立设置）。
		if actualDark := t.Dark(); actualDark != tc.darkBar {
			tc.darkBar = actualDark
			_ = t.SetIcon(windowsTrayIconPNG(actualDark, initialUnread), false)
		}
		t.OnAppearanceChange(func() {
			tc.syncAppearance()
		})
	}

	// 同步 macOS Dock 与 Windows 任务栏系统角标
	mygo.App.SetBadgeCount(initialUnread)
	return tc
}

// UpdateUnread 在未读邮件数量变化时增量更新菜单栏/托盘未读展示、菜单状态项与系统角标。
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
		if unread > 0 {
			item.SetBadgeShape(mygo.BadgeShapePill)
			item.SetBadgeColor("#EF4444")
			item.SetBadgeTextColor("#FFFFFF")
		} else {
			item.SetBadgeShape("")
			item.SetBadgeColor("")
			item.SetBadgeTextColor("")
		}
	}

	if t != nil {
		t.SetToolTip(formatTrayToolTip(unread))
		if runtime.GOOS == "darwin" {
			t.SetTitle(formatMacTrayTitle(unread))
		} else {
			_ = t.SetIcon(windowsTrayIconPNG(darkBar, unread), false)
		}
	}

	mygo.App.SetBadgeCount(unread)
}

func (tc *trayController) syncAppearance() {
	if tc == nil || runtime.GOOS == "darwin" {
		return
	}
	tc.mu.Lock()
	if tc.destroyed || tc.tray == nil {
		tc.mu.Unlock()
		return
	}
	t := tc.tray
	unread := tc.unread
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
	unread = tc.unread
	tc.mu.Unlock()

	_ = t.SetIcon(windowsTrayIconPNG(dark, unread), false)
}

// Destroy 在应用退出前清理托盘图标与系统角标。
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
	t := tc.tray
	tc.tray = nil
	tc.mu.Unlock()

	if t != nil {
		t.Destroy()
	}
	mygo.App.SetBadgeCount(0)
}
