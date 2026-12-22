package ui

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// BuildAppView 构建 Plume 完整三栏原生界面（单次挂载 + 细粒度信号驱动，零空转动画）。
func BuildAppView(m *MailModel) func() {
	return func() {
		c := myui.Current()

		// Toast 事件桥接
		myui.Watch(m.toastSig.Get, func(ev, prev toastEvent) {
			if ev.seq == 0 || ev.seq == prev.seq || ev.toast == nil || ev.toast.Title == "" {
				return
			}
			c.AddToast(*ev.toast)
		})

		// 深浅色主题与 macOS Dock 双图标实时联动
		myui.Watch(m.darkMode.Get, func(dark, prev bool) {
			if dark == prev || m.onThemeChange == nil {
				return
			}
			m.onThemeChange(dark)
		})

		// 未读邮件数量与 macOS 菜单栏、Windows 系统托盘及系统角标实时联动
		myui.Watch(m.unreadCount.Get, func(unread, prev int) {
			if unread == prev || m.onUnreadChange == nil {
				return
			}
			m.onUnreadChange(unread)
		})

		// 菜单栏弹出卡片实时同步（仅在未读摘要或同步态变更且 Popover 可见时触发刷新）
		type trayPopoverSyncKey struct {
			unread      int
			syncing     bool
			msgCount    int
			topUnreadID string
		}
		myui.Watch(func() trayPopoverSyncKey {
			msgs := m.messages.Get()
			topID := ""
			for i := range msgs {
				if msgs[i].Unread && !msgs[i].Deleted && !msgs[i].Archived {
					topID = msgs[i].ID
					break
				}
			}
			return trayPopoverSyncKey{
				unread:      m.unreadCount.Get(),
				syncing:     m.syncing.Get(),
				msgCount:    len(msgs),
				topUnreadID: topID,
			}
		}, func(cur, prev trayPopoverSyncKey) {
			if cur == prev || m.onTrayStateChange == nil {
				return
			}
			m.onTrayStateChange()
		})

		// 无论点击关闭按钮、遮罩或按 Esc 关闭邮箱管理弹窗，均立刻取消在途连接并复位表单状态
		myui.Watch(m.manageAccountsOpen.Get, func(open, prev bool) {
			if prev && !open {
				m.cancelPendingIMAPOp()
			}
		})

		// 监听撰写邮件/发信/账号配置/清空目录状态，保障自动更新重启绝不打断正在进行的操作
		myui.Watch(func() bool {
			return m.composeOpen.Get() || m.composeSending.Get() || m.imapBusy.Get() || m.clearFolderBusy.Get()
		}, func(busy, prev bool) {
			if busy == prev {
				return
			}
			m.handleAutoRestartBusyChange(busy)
		})

		// HTML 邮件内容按需刷新至单例原生 WebView（仅在选中邮件、外观、界面风格、远程图片策略或纯文本偏好变化时触发一次）
		type htmlRenderKey struct {
			id         string
			dark       bool
			smartisan  bool
			plain      bool
			blockImg   bool
			hasHTML    bool
			ref        string
			len        int
			bytes      int
			fullLoaded bool
		}
		myui.Watch(func() htmlRenderKey {
			cur := m.selectedMessage.Get()
			if cur == nil {
				return htmlRenderKey{
					dark:      m.darkMode.Get(),
					smartisan: m.IsSmartisan(),
					plain:     m.preferPlainText.Get(),
					blockImg:  m.blockRemoteImages.Get(),
				}
			}
			return htmlRenderKey{
				id:         cur.ID,
				dark:       m.darkMode.Get(),
				smartisan:  m.IsSmartisan(),
				plain:      m.preferPlainText.Get(),
				blockImg:   m.blockRemoteImages.Get(),
				hasHTML:    cur.HasHTML(),
				ref:        cur.BodyHTMLRef,
				len:        len(cur.BodyHTML),
				bytes:      cur.BodyHTMLBytes,
				fullLoaded: cur.BodyFullLoaded,
			}
		}, func(next, prev htmlRenderKey) {
			if next == prev || (m.onLoadMessageHTML == nil && m.onLoadHTML == nil) {
				return
			}
			if next.plain || !next.hasHTML {
				if m.onReleaseHTMLView != nil {
					m.onReleaseHTMLView()
				}
				return
			}
			if cur := m.selectedMessage.Peek(); cur != nil && cur.HasHTML() {
				if m.onLoadMessageHTML != nil {
					m.onLoadMessageHTML(*cur, next.dark)
					return
				}
				if rawHTML := m.ResolveMessageHTMLForRender(*cur); rawHTML != "" {
					m.onLoadHTML(rawHTML, next.dark)
				}
			}
		})

		// 撰写/回复弹窗内附带 HTML 原文时按需加载至独立原生 WebView，完整保留表格与富文本排版
		type composeQuoteKey struct {
			open      bool
			include   bool
			dark      bool
			smartisan bool
			blockImg  bool
			htmlLen   int
			htmlHead  string
		}
		myui.Watch(func() composeQuoteKey {
			raw := m.composeQuotedHTML.Get()
			head := raw
			if len(head) > 128 {
				head = head[:128]
			}
			return composeQuoteKey{
				open:      m.composeOpen.Get(),
				include:   m.composeIncludeQuote.Get(),
				dark:      m.darkMode.Get(),
				smartisan: m.IsSmartisan(),
				blockImg:  m.blockRemoteImages.Get(),
				htmlLen:   len(raw),
				htmlHead:  head,
			}
		}, func(next, prev composeQuoteKey) {
			if next == prev {
				return
			}
			if !next.open || !next.include || next.htmlLen == 0 {
				if m.onReleaseComposeQuoteView != nil {
					m.onReleaseComposeQuoteView()
				} else if m.onLoadComposeQuoteHTML != nil {
					m.onLoadComposeQuoteHTML("", next.dark)
				}
				return
			}
			if m.onLoadComposeQuoteHTML != nil {
				m.onLoadComposeQuoteHTML(m.composeQuotedHTML.Peek(), next.dark)
			}
		})

		// 写信/回复富文本编辑器按需创建与即刻销毁；主题/风格切换时仅实时换肤，绝不重载丢失正文与选区
		type composeEditorKey struct {
			open bool
			seq  uint64
		}
		myui.Watch(func() composeEditorKey {
			return composeEditorKey{
				open: m.composeOpen.Get(),
				seq:  m.composeEditorSeq.Get(),
			}
		}, func(next, prev composeEditorKey) {
			if next == prev {
				return
			}
			if !next.open {
				if m.onReleaseComposeEditor != nil {
					m.onReleaseComposeEditor()
				}
				return
			}
			if m.onOpenComposeEditor != nil {
				m.onOpenComposeEditor(
					m.composeBodyHTML.Peek(),
					m.composeBody.Peek(),
					m.darkMode.Peek(),
					m.IsSmartisanPeek(),
				)
			}
		})

		type composeEditorThemeKey struct {
			open      bool
			dark      bool
			smartisan bool
		}
		myui.Watch(func() composeEditorThemeKey {
			return composeEditorThemeKey{
				open:      m.composeOpen.Get(),
				dark:      m.darkMode.Get(),
				smartisan: m.IsSmartisan(),
			}
		}, func(next, prev composeEditorThemeKey) {
			if next == prev || !next.open {
				return
			}
			if m.onSetComposeEditorTheme != nil {
				m.onSetComposeEditorTheme(next.dark, next.smartisan)
			}
		})

		// 全局快捷键
		myui.Shortcut(myui.Cmd, myui.KeyK, func() {
			m.palette.Open.Set(!m.palette.Open.Peek())
		})
		myui.Shortcut(myui.Cmd, myui.KeyN, func() {
			m.OpenCompose("", "", "")
		})
		myui.Shortcut(myui.Cmd|myui.Shift, myui.KeyD, func() {
			m.ToggleDarkMode()
		})
		myui.Shortcut(myui.Cmd, myui.KeyR, func() {
			m.RefreshInbox()
		})
		myui.Shortcut(myui.Cmd, myui.KeyBackslash, func() {
			m.ToggleSidebarCollapsed()
		})
		myui.Shortcut(myui.Cmd, myui.KeyComma, func() {
			if m.settingsOpen.Peek() {
				m.CloseSettings()
			} else {
				m.settingsOpen.Set(true)
			}
		})
		myui.Shortcut(myui.Cmd, myui.KeyW, func() {
			if m.win != nil && !m.win.IsDestroyed() {
				m.win.Close()
			}
		})
		myui.Shortcut(myui.Cmd, myui.KeyQ, func() {
			if m.win != nil && !m.win.IsDestroyed() {
				mygo.App.Quit()
			}
		})
		myui.Shortcut(myui.Cmd, myui.KeyA, func() {
			m.SelectAllFiltered()
		})
		myui.Shortcut(myui.Cmd, myui.KeyBackspace, func() {
			m.DeleteSelected()
		})
		myui.Shortcut(0, myui.KeyEscape, func() {
			if m.IsMultiSelectActive() {
				m.ClearMultiSelection()
			}
		})

		// 仅在拟物/简约界面风格切换时重建布局子树；浅/深色切换由 s.LightDark + 响应式 myui.Themed 零重建无缝换肤
		myui.OnCleanup(func() {
			unbindContextUIStyle(c)
		})
		myui.DynamicOn(m.IsSmartisan, func(smartisan bool) {
			bindContextUIStyle(c, smartisan)
			myui.Themed(func() *myui.Theme {
				return buildAppTheme(m.darkMode.Get(), smartisan)
			}).Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				smCanvasAttr(smartisan),
			).Children(func() {
				myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					// 三栏可拖拽主工作区（左侧融合画布 + 中/右独立悬浮圆角卡片，默认 236px | 364px | 自适应，双击间隙复位）
					// 收起时丝滑收缩为 52px 细图标栏，保留高频写信/同步/视图/账号/设置入口，原拖拽宽度保持不变。
					collapse := myui.AnimateTo(func() float32 {
						if m.sidebarCollapsed.Get() {
							return 1
						}
						return 0
					}, myui.Animation{Duration: 220 * time.Millisecond, Ease: myui.EaseInOut})

					// 细图标侧栏仅在收起过渡及收起态挂载，展开态零节点开销
					myui.Show(func() bool { return collapse.Get() > 0.01 }, func() {
						myui.Box().Style(
							s.Position(s.Absolute),
							s.Left(0),
							s.Top(0),
							s.Bottom(0),
							s.Width(sidebarRailWidth),
							s.Opacity(func() float32 {
								p := (collapse.Get() - 0.35) / 0.65
								if p < 0 {
									return 0
								}
								if p > 1 {
									return 1
								}
								return p
							}),
						).Children(func() {
							renderSidebarRail(m)
						})
					})

					myui.Split(m.sidebarWidth, func() {
						myui.Box().Style(
							s.Width(s.Fill),
							s.Height(s.Fill),
							s.Opacity(func() float32 {
								op := 1 - collapse.Get()*1.5
								if op < 0 {
									return 0
								}
								return op
							}),
						).Children(func() {
							renderSidebar(m)
						})
					}, func() {
						myui.Split(m.listWidth, func() {
							renderEmailListPane(m, collapse)
						}, func() {
							renderReaderPane(m)
						}).
							Gap(0).
							Reset(364).
							Limits(myui.SplitLimits{FirstMin: 300, FirstMax: 480, SecondMin: 460}).
							Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4, 4, 3, 0))
					}).
						Gap(0).
						Collapsed(func() bool { return collapse.Get() >= 1 }).
						Reset(244).
						Limits(myui.SplitLimits{FirstMin: 196, FirstMax: 310, SecondMin: 780}).
						Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0),
							s.Left(func() float32 {
								p := collapse.Get()
								if p >= 1 {
									return sidebarRailWidth
								}
								return -p * (m.sidebarWidth.Get() - sidebarRailWidth)
							}))
					// 固定在窗口左上角（macOS 红绿灯正右侧 / Windows 细图标栏顶部居中）的侧边栏切换按钮：
					// 展开与收起时按钮坐标纹丝不动，收起后中栏平滑滑至其右侧，鼠标零位移即可来回切换。
					toggleLeft := float32(12)
					toggleTop := float32(15) // 15 + 28/2 = 29pt，与 Windows/Linux 三栏顶栏垂直中线精确齐平
					if isDarwinUI() {
						// 绿灯右缘在 ~68px，按钮宽 28（图标 16 居中于 84..100），左右距绿灯与写邮件按钮视觉对称舒展
						toggleLeft = 78
						toggleTop = 11.5 // 11.5 + 28/2 = 25.5pt，与 macOS 红绿灯垂直中线精确齐平
					}
					myui.Box().Style(
						s.Position(s.Absolute),
						s.Left(toggleLeft),
						s.Top(toggleTop),
					).Children(func() {
						renderSidebarToggle(m)
					})
				})

				// 弹窗、命令面板与定制 Toast
				renderOverlays(m)
			})
		})
	}
}
