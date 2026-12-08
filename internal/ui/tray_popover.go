package ui

import (
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

const (
	trayPopoverWidth       = 336
	trayPopoverMaxPreviews = 4
	trayPopoverMinHeight   = 176
	trayPopoverMaxHeight   = 472
)

// 托盘原生毛玻璃弹出卡片专用语义调色板（包级一次性注册，浅/深色自动跟随系统外观）
var (
	colTrayPopDivider       = s.LightDark(s.RGBA(15, 23, 42, 0.08), s.RGBA(255, 255, 255, 0.09))
	colTrayPopRowHover      = s.LightDark(s.RGBA(15, 23, 42, 0.055), s.RGBA(255, 255, 255, 0.085))
	colTrayPopBtnBg         = s.LightDark(s.RGBA(15, 23, 42, 0.045), s.RGBA(255, 255, 255, 0.07))
	colTrayPopBtnHover      = s.LightDark(s.RGBA(15, 23, 42, 0.09), s.RGBA(255, 255, 255, 0.13))
	colTrayPopBtnBorder     = s.LightDark(s.RGBA(15, 23, 42, 0.08), s.RGBA(255, 255, 255, 0.10))
	colTrayPopBadgeBg       = s.LightDark(s.Hex("#EF4444"), s.Hex("#EF4444"))
	colTrayPopBadgeFg       = s.Hex("#FFFFFF")
	colTrayPopOkBg          = s.LightDark(s.RGBA(22, 163, 74, 0.11), s.RGBA(74, 222, 128, 0.14))
	colTrayPopOkFg          = s.LightDark(s.Hex("#15803D"), s.Hex("#86EFAC"))
	colTrayPopQuitHoverBg   = s.LightDark(s.RGBA(220, 38, 38, 0.10), s.RGBA(248, 113, 113, 0.16))
	colTrayPopQuitHoverFg   = s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))
	colTrayPopEmptyCircleBg = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(255, 255, 255, 0.07))
	colTrayPopFallbackBg    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1E2025"))
	colTrayPopFallbackEdge  = s.LightDark(s.RGBA(15, 23, 42, 0.10), s.RGBA(255, 255, 255, 0.12))
)

// trayUnreadPreview 表示菜单栏弹出卡片中的单条未读邮件摘要。
type trayUnreadPreview struct {
	ID         string
	Sender     string
	AvatarSeed string
	AvatarText string
	Subject    string
	Snippet    string
	TimeText   string
}

// trayPopoverSnapshot 表示菜单栏弹出卡片的一次不可变状态快照。
type trayPopoverSnapshot struct {
	UnreadCount int
	Syncing     bool
	HasAccounts bool
	Previews    []trayUnreadPreview
}

func trayPopoverSnapshotEqual(a, b trayPopoverSnapshot) bool {
	if a.UnreadCount != b.UnreadCount || a.Syncing != b.Syncing || a.HasAccounts != b.HasAccounts || len(a.Previews) != len(b.Previews) {
		return false
	}
	for i := range a.Previews {
		if a.Previews[i] != b.Previews[i] {
			return false
		}
	}
	return true
}

func newTrayPopoverSignal(initial trayPopoverSnapshot) *myui.Signal[trayPopoverSnapshot] {
	return myui.NewSignalFunc(initial, trayPopoverSnapshotEqual)
}

// trayPopoverActions 定义菜单栏弹出卡片内部的全部用户交互回调。
type trayPopoverActions struct {
	OnShowWindow  func()
	OnOpenUnread  func()
	OnOpenMessage func(msgID string)
	OnMarkRead    func(msgID string)
	OnOpenCompose func()
	OnSyncNow     func()
	OnQuit        func()
}

// buildTrayPopoverSnapshot 从 MailModel 当前状态采集菜单栏弹出卡片的只读快照（最多取最新 4 封未读）。
func buildTrayPopoverSnapshot(m *MailModel) trayPopoverSnapshot {
	if m == nil {
		return trayPopoverSnapshot{}
	}
	unreadTotal := m.unreadCount.Peek()
	if unreadTotal < 0 {
		unreadTotal = 0
	}
	msgs := m.messages.Peek()
	unreadMsgs := make([]mail.Message, 0, min(len(msgs), trayPopoverMaxPreviews*2))
	for _, msg := range msgs {
		if !msg.Unread || msg.Deleted || msg.Archived {
			continue
		}
		if msg.FolderRole == mail.RoleDrafts || msg.FolderRole == mail.RoleSent || msg.FolderRole == mail.RoleTrash {
			continue
		}
		unreadMsgs = append(unreadMsgs, msg)
	}
	sort.SliceStable(unreadMsgs, func(i, j int) bool {
		return unreadMsgs[i].Date.After(unreadMsgs[j].Date)
	})
	if len(unreadMsgs) > trayPopoverMaxPreviews {
		unreadMsgs = unreadMsgs[:trayPopoverMaxPreviews]
	}

	previews := make([]trayUnreadPreview, 0, len(unreadMsgs))
	for _, msg := range unreadMsgs {
		sender := strings.TrimSpace(msg.FromName)
		if sender == "" {
			sender = strings.TrimSpace(msg.FromEmail)
		}
		if sender == "" {
			sender = "未知发件人"
		}
		if resolved, _ := m.ResolveContactDisplay(sender, msg.FromEmail); strings.TrimSpace(resolved) != "" {
			sender = strings.TrimSpace(resolved)
		}
		subject := strings.TrimSpace(msg.Subject)
		if subject == "" {
			subject = "无主题"
		}
		snippet := formatNotifyPreview(msg.Snippet, msg.BodyText)
		if snippet == subject {
			snippet = ""
		}
		avatarSeed := strings.TrimSpace(msg.FromEmail)
		if avatarSeed == "" {
			avatarSeed = sender
		}
		avatarText := strings.TrimSpace(msg.AvatarText)
		if avatarText == "" {
			avatarText = mail.AvatarInitials(sender, msg.FromEmail)
		}
		previews = append(previews, trayUnreadPreview{
			ID:         msg.ID,
			Sender:     sender,
			AvatarSeed: avatarSeed,
			AvatarText: avatarText,
			Subject:    subject,
			Snippet:    snippet,
			TimeText:   formatNotifyTime(msg.Date),
		})
	}

	hasAccounts := true
	if m.engine != nil {
		hasAccounts = len(m.engine.Accounts()) > 0
	}

	return trayPopoverSnapshot{
		UnreadCount: unreadTotal,
		Syncing:     m.syncing.Peek(),
		HasAccounts: hasAccounts,
		Previews:    previews,
	}
}

// estimateTrayPopoverHeight 按当前快照估算首帧高度，消除 Popover 展开首帧抖动。
func estimateTrayPopoverHeight(snap trayPopoverSnapshot) int {
	const (
		headerH = 51
		footerH = 46
	)
	bodyH := 124 // 空态高度
	if len(snap.Previews) > 0 {
		bodyH = 14
		for _, p := range snap.Previews {
			if p.Snippet != "" {
				bodyH += 61
			} else {
				bodyH += 47
			}
		}
		if snap.UnreadCount > len(snap.Previews) {
			bodyH += 32
		}
	} else if snap.UnreadCount > 0 {
		bodyH = 66
	}
	h := headerH + bodyH + footerH
	if h < trayPopoverMinHeight {
		h = trayPopoverMinHeight
	}
	if h > trayPopoverMaxHeight {
		h = trayPopoverMaxHeight
	}
	return h
}

// buildTrayPopoverView 构建 macOS 菜单栏原生毛玻璃弹出卡片视图（单次挂载 + 细粒度信号驱动，零常驻动效）。
func buildTrayPopoverView(state *myui.Signal[trayPopoverSnapshot], actions trayPopoverActions) func() {
	return func() {
		c := myui.Current()
		c.Root().Style(s.Background(s.Transparent))
		vibrant := c.Vibrancy()

		unreadCount := myui.NewMemo(func() int {
			return state.Get().UnreadCount
		})
		hasUnread := myui.NewMemo(func() bool {
			return unreadCount.Get() > 0
		})
		syncing := myui.NewMemo(func() bool {
			return state.Get().Syncing
		})
		hasAccounts := myui.NewMemo(func() bool {
			return state.Get().HasAccounts
		})
		previews := myui.NewMemoFunc(func() []trayUnreadPreview {
			return state.Get().Previews
		}, func(a, b []trayUnreadPreview) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i] != b[i] {
					return false
				}
			}
			return true
		})
		hasPreviews := myui.NewMemo(func() bool {
			return len(previews.Get()) > 0
		})
		hasMoreUnread := myui.NewMemo(func() bool {
			n := unreadCount.Get()
			p := len(previews.Get())
			return p > 0 && n > p
		})
		unreadWithoutList := myui.NewMemo(func() bool {
			return unreadCount.Get() > 0 && len(previews.Get()) == 0
		})

		myui.Column().Style(
			s.Width(trayPopoverWidth),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				if vibrant.Get() {
					return s.Background(s.Transparent)
				}
				if runtime.GOOS == "windows" {
					return s.Background(colTrayPopFallbackBg)
				}
				return s.Of(
					s.Background(colTrayPopFallbackBg),
					s.Radius(12),
					s.BorderWidth(1),
					s.BorderColor(colTrayPopFallbackEdge),
				)
			}),
		).Children(func() {
			// 1. 顶部栏：品牌标识 + 状态胶囊 + 快捷同步/写信按钮
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(12, 12, 10, 14),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
			).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
					// 精致迷你 Plume 品牌羽标
					myui.Row().Style(
						s.Width(22),
						s.Height(22),
						s.Radius(6),
						s.NoShrink(true),
						centerBoth,
						myui.GradientFill(myui.LinearGradient{
							Angle: 135,
							Stops: []myui.GradientStop{
								{Color: colComposeBgStart, At: 0},
								{Color: colComposeBgEnd, At: 1},
							},
						}),
					).Children(func() {
						myui.Icon(icoFeather).Style(s.Width(12), s.Height(12), s.TextColor(colComposeFg))
					})

					myui.Text("Plume").Style(
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.TextColor(colTextPrimary),
					)

					// 未读数量圆角红标 / 全部已读柔绿胶囊
					myui.Show(hasUnread, func() {
						myui.Row().Style(
							s.Height(19),
							s.Padding(0, 7, 0, 7),
							s.Radius(9.5),
							centerBoth,
							s.Background(colTrayPopBadgeBg),
						).Children(func() {
							myui.Text(func() string {
								n := unreadCount.Get()
								if n > 99 {
									return "99+ 未读"
								}
								return strconv.Itoa(n) + " 未读"
							}).Style(
								s.FontSize(11),
								s.FontWeight(s.Semibold),
								s.TextColor(colTrayPopBadgeFg),
								s.SingleLine(true),
							)
						})
					}, func() {
						myui.Row().Style(
							s.Height(19),
							s.Padding(0, 7, 0, 7),
							s.Radius(9.5),
							centerBoth,
							s.Background(colTrayPopOkBg),
						).Children(func() {
							myui.Text("全部已读").Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.TextColor(colTrayPopOkFg),
								s.SingleLine(true),
							)
						})
					})
				})

				// 右侧快捷工具组：同步 + 写邮件
				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					traySyncAngle := myui.NewSignal(float32(0))
					renderArcStandaloneExpandingPill(ArcExpandingAction{
						ID:    "tray-sync",
						Icon:  icoRefresh,
						Label: "同步",
						IconColorFn: func() s.Color {
							if syncing.Get() {
								return colAccentIndigo
							}
							return colTextSecondary
						},
						IconRotateFn: traySyncAngle.Get,
						DisabledFn:   syncing.Get,
						OnClick: func() {
							if syncing.Peek() || actions.OnSyncNow == nil {
								return
							}
							traySyncAngle.Set(traySyncAngle.Peek() + 360)
							actions.OnSyncNow()
						},
					}, 28, true)

					trayComposeHovered := myui.NewSignal(false)
					myui.Row().Label("写邮件").Style(
						s.Height(28),
						s.Padding(0, 10, 0, 9),
						s.Radius(999),
						s.Gap(5),
						centerBoth,
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Background(func() s.Color {
							if trayComposeHovered.Get() {
								return colArcPrimaryHover
							}
							return colArcPrimaryBg
						}),
						s.BorderWidth(1),
						s.BorderColor(colArcPrimaryBorder),
						s.Shadow(func() s.BoxShadow {
							if trayComposeHovered.Get() {
								return s.BoxShadow{X: 0, Y: 3, Blur: 10, Color: colPopShadow}
							}
							return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
						}),
						s.Hover(s.Scale(1.035), s.Y(-0.5)),
						s.Pressed(s.Scale(0.93), s.Y(0.5)),
						myui.Animate(trExpandBtn),
					).OnHover(func(in bool) {
						trayComposeHovered.Set(in)
					}).OnClick(func() {
						if actions.OnOpenCompose != nil {
							actions.OnOpenCompose()
						}
					}).Children(func() {
						myui.Icon(icoCompose).Style(
							s.Width(12.5),
							s.Height(12.5),
							s.TextColor(colArcPrimaryFg),
							s.Rotate(func() float32 {
								if trayComposeHovered.Get() {
									return -8
								}
								return 0
							}),
							s.Scale(func() float32 {
								if trayComposeHovered.Get() {
									return 1.08
								}
								return 1
							}),
							myui.Animate(trExpandBtn),
						)
						myui.Text("写邮件").Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.TextColor(colArcPrimaryFg),
							s.SingleLine(true),
						)
					})
				})
			})

			// 顶部分隔线
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colTrayPopDivider))

			// 2. 中间主体：最新未读邮件预览 / 未读入口 / 清爽 Inbox Zero
			myui.Show(hasPreviews, func() {
				myui.Column().Style(
					s.Width(s.Fill),
					s.Padding(6, 6, 6, 6),
					s.Gap(2),
				).Children(func() {
					myui.For(previews, func(item trayUnreadPreview) string {
						return item.ID + "|" + item.TimeText + "|" + item.Subject
					}, func(item trayUnreadPreview) {
						renderTrayPreviewRow(item, actions)
					})

					myui.Show(hasMoreUnread, func() {
						myui.Row().Style(
							s.Width(s.Fill),
							s.Height(30),
							s.Padding(0, 10, 0, 10),
							s.Radius(8),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Gap(4),
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.Hover(s.Background(colTrayPopRowHover)),
							s.Pressed(s.Scale(0.98)),
							myui.Animate(trTactile),
						).OnClick(func() {
							if actions.OnOpenUnread != nil {
								actions.OnOpenUnread()
							}
						}).Children(func() {
							myui.Text(func() string {
								return fmt.Sprintf("查看全部 %d 封未读", unreadCount.Get())
							}).Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.TextColor(colAccentBlue),
								s.SingleLine(true),
							)
							myui.Icon(icoChevronRt).Style(s.Width(13), s.Height(13), s.TextColor(colAccentBlue))
						})
					})
				})
			}, func() {
				myui.Show(unreadWithoutList, func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(8, 8, 8, 8)).Children(func() {
						myui.Row().Style(
							s.Width(s.Fill),
							s.Padding(12, 12, 12, 12),
							s.Radius(9),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Cursor(s.CursorPointer),
							s.Background(colTrayPopBtnBg),
							s.Hover(s.Background(colTrayPopRowHover)),
							s.Pressed(s.Scale(0.98)),
							myui.Animate(trTactile),
						).OnClick(func() {
							if actions.OnOpenUnread != nil {
								actions.OnOpenUnread()
							}
						}).Children(func() {
							myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								myui.Icon(icoMail).Style(s.Width(15), s.Height(15), s.TextColor(colAccentBlue))
								myui.Text(func() string {
									return fmt.Sprintf("查看 %d 封未读邮件", unreadCount.Get())
								}).Style(
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.TextColor(colTextPrimary),
								)
							})
							myui.Icon(icoChevronRt).Style(s.Width(14), s.Height(14), s.TextColor(colTextMuted))
						})
					})
				}, func() {
					// 0 未读：清爽克制的 Inbox Zero 状态
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(22, 16, 22, 16),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Gap(8),
					).Children(func() {
						myui.Row().Style(
							s.Width(36),
							s.Height(36),
							s.Radius(18),
							centerBoth,
							s.Background(colTrayPopEmptyCircleBg),
						).Children(func() {
							myui.Icon(icoCheck).Style(s.Width(17), s.Height(17), s.TextColor(colTrayPopOkFg))
						})
						myui.Text("所有邮件均已阅读").Style(
							s.FontSize(13),
							s.FontWeight(s.Medium),
							s.TextColor(colTextPrimary),
						)
						myui.Text(func() string {
							if !hasAccounts.Get() {
								return "打开 Plume 添加邮箱账号"
							}
							if syncing.Get() {
								return "正在同步最新邮件…"
							}
							return "收件箱保持清爽"
						}).Style(
							s.FontSize(11.5),
							s.TextColor(colTextMuted),
						)
					})
				})
			})

			// 底部分隔线
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colTrayPopDivider))

			// 3. 底部快捷栏：打开 Plume + 退出
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(7, 8, 8, 8),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
			).Children(func() {
				myui.Row().Style(
					s.Height(30),
					s.Padding(0, 10, 0, 9),
					s.Radius(8),
					s.Align(s.Center),
					s.Gap(6),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Hover(s.Background(colTrayPopRowHover)),
					s.Pressed(s.Scale(0.97)),
					myui.Animate(trTactile),
				).OnClick(func() {
					if actions.OnShowWindow != nil {
						actions.OnShowWindow()
					}
				}).Children(func() {
					myui.Icon(icoInbox).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextSecondary))
					myui.Text("打开 Plume").Style(
						s.FontSize(12.5),
						s.FontWeight(s.Medium),
						s.TextColor(colTextPrimary),
					)
				})

				myui.Row().Style(
					s.Height(30),
					s.Padding(0, 10, 0, 10),
					s.Radius(8),
					centerBoth,
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Hover(s.Background(colTrayPopQuitHoverBg)),
					s.Pressed(s.Scale(0.96)),
					myui.Animate(trTactile),
				).OnClick(func() {
					if actions.OnQuit != nil {
						actions.OnQuit()
					}
				}).Children(func() {
					myui.Text("退出").Style(
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.TextColor(colTextSecondary),
						s.Hover(s.TextColor(colTrayPopQuitHoverFg)),
					)
				})
			})
		})
	}
}

// renderTrayPreviewRow 渲染单条未读预览卡片：左侧点击直达阅读，右侧独立勾选按钮一键标已读。
func renderTrayPreviewRow(item trayUnreadPreview, actions trayPopoverActions) {
	avBg, avFg, avBorder := avatarColorsFor(item.AvatarSeed)
	msgID := item.ID

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(7, 6, 7, 8),
		s.Radius(9),
		s.Align(s.Center),
		s.Gap(6),
		s.Background(s.Transparent),
		s.Hover(s.Background(colTrayPopRowHover)),
		myui.Animate(trTactile),
	).Children(func() {
		// 主体区：点击直达该封邮件
		myui.Row().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.Align(s.Start),
			s.Gap(9),
			s.Cursor(s.CursorPointer),
		).OnClick(func() {
			if actions.OnOpenMessage != nil {
				actions.OnOpenMessage(msgID)
			}
		}).Children(func() {
			myui.Row().Style(
				s.Width(30),
				s.Height(30),
				s.Radius(15),
				s.NoShrink(true),
				s.Margin(1, 0, 0, 0),
				centerBoth,
				s.Background(avBg),
				s.BorderWidth(1),
				s.BorderColor(avBorder),
			).Children(func() {
				myui.Text(item.AvatarText).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.TextColor(avFg),
				)
			})

			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(6),
				).Children(func() {
					myui.Text(item.Sender).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(12.5),
						s.FontWeight(s.Semibold),
						s.TextColor(colTextPrimary),
						s.SingleLine(true),
					)
					myui.Text(item.TimeText).Style(
						s.NoShrink(true),
						s.FontSize(11),
						s.TextColor(colTextMuted),
						s.SingleLine(true),
					)
				})

				myui.Text(item.Subject).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.TextColor(colTextSecondary),
					s.SingleLine(true),
				)

				if item.Snippet != "" {
					myui.Text(item.Snippet).Style(
						s.Width(s.Fill),
						s.FontSize(11),
						s.TextColor(colTextMuted),
						s.SingleLine(true),
					)
				}
			})
		})

		// 右侧独立一键标已读可展开胶囊按钮，与主体互为兄弟节点避免点击冒泡
		renderArcStandaloneExpandingPill(ArcExpandingAction{
			ID:    "tray-read-" + msgID,
			Icon:  icoCheck,
			Label: "已读",
			OnClick: func() {
				if actions.OnMarkRead != nil {
					actions.OnMarkRead(msgID)
				}
			},
		}, 24, false)
	})
}
