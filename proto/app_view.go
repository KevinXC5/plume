package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func arcTheme(dark bool) *ui.Theme {
	if dark {
		t := ui.DarkTheme()
		t.Background = s.Hex("#1A1B1E")
		t.Surface = s.Hex("#23252B")
		t.SurfaceHover = s.Hex("#2B2E36")
		t.Border = s.Hex("#2A2C32")
		t.Text = s.Hex("#F3F4F6")
		t.TextMuted = s.Hex("#8A8F9D")
		t.Accent = s.Hex("#60A5FA")
		t.AccentText = s.Hex("#141517")
		return t
	}
	t := ui.LightTheme()
	t.Background = s.Hex("#FFFFFF")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#F7F7F8")
	t.Border = s.Hex("#EAEAEA")
	t.Text = s.Hex("#171717")
	t.TextMuted = s.Hex("#8A8D96")
	t.Accent = s.Hex("#171717")
	t.AccentText = s.Hex("#FFFFFF")
	return t
}

// buildAppView 构建 ArcMail 完整三栏应用视图树（单次挂载 + 信号驱动）
func buildAppView(m *MailModel) func() {
	return func() {
		c := ui.Current()

		// 响应式 Toast 桥接：仅在事件序号推进时派发，避免持有跨生命周期 Context
		ui.Watch(m.toastSig.Get, func(ev, prev toastEvent) {
			if ev.seq == 0 || ev.seq == prev.seq || ev.toast == nil || ev.toast.Title == "" {
				return
			}
			c.AddToast(*ev.toast)
		})

		// 同步系统窗口外观（仅在真机运行挂载了回调时生效）
		ui.Watch(m.darkMode.Get, func(dark, prev bool) {
			if dark == prev || m.onThemeChange == nil {
				return
			}
			m.onThemeChange(dark)
		})

		// 全局窗口快捷键：⌘K 命令面板、⌘N 新建邮件、⌘⇧D 切换深浅色、⌘R 刷新
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			m.palette.Open.Set(!m.palette.Open.Peek())
		})
		ui.Shortcut(ui.Cmd, ui.KeyN, func() {
			m.OpenCompose("", "", "")
		})
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyD, func() {
			m.darkMode.Set(!m.darkMode.Peek())
		})
		ui.Shortcut(ui.Cmd, ui.KeyR, func() {
			m.RefreshInbox()
		})

		// 顶层响应式 Themed：切换浅/深色零重建视图树，s.LightDark 毫秒级无缝换肤
		ui.Themed(func() *ui.Theme {
			return arcTheme(m.darkMode.Get())
		}).Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(colMainBg),
		).Children(func() {
			// 三栏可拖拽布局（默认 236px | 364px | 自适应，双击分割线复位）
			ui.Split(m.sidebarWidth, func() {
				renderSidebar(m)
			}, func() {
				ui.Split(m.listWidth, func() {
					renderEmailListPane(m)
				}, func() {
					renderReaderPane(m)
				}).
					Gap(0).
					Reset(364).
					Limits(ui.SplitLimits{FirstMin: 300, FirstMax: 480, SecondMin: 460}).
					Style(s.Width(s.Fill), s.Height(s.Fill))
			}).
				Gap(0).
				Reset(236).
				Limits(ui.SplitLimits{FirstMin: 196, FirstMax: 310, SecondMin: 780}).
				Style(s.Width(s.Fill), s.Height(s.Fill))

			// 弹窗、命令面板与定制 Toast 浮层
			renderOverlays(m)
		})
	}
}
