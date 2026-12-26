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
	trayPopoverWidth       = 404
	trayPopoverMaxPreviews = 4
	trayPopoverMinHeight   = 176
	trayPopoverMaxHeight   = 496
)

// 托盘弹出卡片专用高可读语义调色板（包级一次性注册，浅/深色自动跟随系统外观）
var (
	colTrayPopDivider       = s.LightDark(s.RGBA(15, 23, 42, 0.08), s.RGBA(255, 255, 255, 0.085))
	colTrayPopRowHover      = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(255, 255, 255, 0.075))
	colTrayPopBtnBg         = s.LightDark(s.RGBA(15, 23, 42, 0.045), s.RGBA(255, 255, 255, 0.07))
	colTrayPopSubject       = s.LightDark(s.Hex("#27272A"), s.Hex("#E2E5EC"))
	colTrayPopMuted         = s.LightDark(s.Hex("#5E626E"), s.Hex("#9EA5B5"))
	colTrayPopBadgeBg       = s.Hex("#EF4444")
	colTrayPopBadgeFg       = s.Hex("#FFFFFF")
	colTrayPopOkBg          = s.LightDark(s.RGBA(22, 163, 74, 0.11), s.RGBA(74, 222, 128, 0.14))
	colTrayPopOkHoverBg     = s.LightDark(s.Hex("#16A34A"), s.Hex("#15803D"))
	colTrayPopOkBorder      = s.LightDark(s.RGBA(22, 163, 74, 0.28), s.RGBA(74, 222, 128, 0.34))
	colTrayPopOkFg          = s.LightDark(s.Hex("#15803D"), s.Hex("#86EFAC"))
	colTrayPopDelBg         = s.LightDark(s.RGBA(220, 38, 38, 0.085), s.RGBA(248, 113, 113, 0.13))
	colTrayPopDelBorder     = s.LightDark(s.RGBA(220, 38, 38, 0.24), s.RGBA(248, 113, 113, 0.32))
	colTrayPopDelHoverSolid = s.LightDark(s.Hex("#DC2626"), s.Hex("#B91C1C"))
	colTrayPopQuitHoverBg   = s.LightDark(s.RGBA(220, 38, 38, 0.16), s.RGBA(248, 113, 113, 0.22))
	colTrayPopQuitHoverFg   = s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))
	colTrayPopEmptyCircleBg = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(255, 255, 255, 0.07))
	colTrayPopFallbackBg    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1C1D22"))
	colTrayPopFallbackEdge  = s.LightDark(s.RGBA(15, 23, 42, 0.10), s.RGBA(255, 255, 255, 0.12))
)

// trayUnreadPreview 表示菜单栏弹出卡片中的单条未读邮件摘要。
type trayUnreadPreview struct {
	ID               string
	Sender           string
	AvatarSeed       string
	AvatarText       string
	Subject          string
	Snippet          string
	TimeText         string
	VerificationCode string
}

// trayPopoverSnapshot 表示菜单栏弹出卡片的一次不可变状态快照。
type trayPopoverSnapshot struct {
	UnreadCount int
	Syncing     bool
	HasAccounts bool
	Smartisan   bool
	DarkMode    bool
	Previews    []trayUnreadPreview
}

func trayPopoverSnapshotEqual(a, b trayPopoverSnapshot) bool {
	if a.UnreadCount != b.UnreadCount || a.Syncing != b.Syncing || a.HasAccounts != b.HasAccounts || a.Smartisan != b.Smartisan || a.DarkMode != b.DarkMode || len(a.Previews) != len(b.Previews) {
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
	OnShowWindow             func()
	OnOpenUnread             func()
	OnOpenMessage            func(msgID string)
	OnMarkRead               func(msgID string)
	OnCopyCode               func(msgID, code string)
	OnDeleteMessage          func(msgID string)
	OnPermanentDeleteMessage func(msgID string)
	OnOpenCompose            func()
	OnSyncNow                func()
	OnQuit                   func()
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
			ID:               msg.ID,
			Sender:           sender,
			AvatarSeed:       avatarSeed,
			AvatarText:       avatarText,
			Subject:          subject,
			Snippet:          snippet,
			TimeText:         formatNotifyTime(msg.Date),
			VerificationCode: m.ExtractVerificationCodeFor(msg),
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
		Smartisan:   m.IsSmartisanPeek(),
		DarkMode:    m.darkMode.Peek(),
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
				bodyH += 66
			} else {
				bodyH += 50
			}
		}
		if snap.UnreadCount > len(snap.Previews) {
			bodyH += 34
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
		smartisanMemo := myui.NewMemo(func() bool {
			return state.Get().Smartisan
		})
		darkModeMemo := myui.NewMemo(func() bool {
			return state.Get().DarkMode
		})
		copiedMsgID := myui.NewSignal("")

		myui.OnCleanup(func() {
			unbindContextUIStyle(c)
		})

		myui.DynamicOn(smartisanMemo.Get, func(smartisan bool) {
			bindContextUIStyle(c, smartisan)
			dividerCol := colTrayPopDivider
			titleCol := colTextPrimary
			mutedCol := colTrayPopMuted
			if smartisan {
				dividerCol = smBorder
				titleCol = smText
			}

			myui.Column().Style(
				s.Width(trayPopoverWidth),
				s.Overflow(s.Clip),
				s.Dynamic(func() s.Attr {
					if vibrant.Get() {
						return s.Background(s.Transparent)
					}
					if smartisan {
						if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
							return s.Background(smCard)
						}
						return s.Of(
							s.Background(smCard),
							s.Radius(12),
							s.BorderWidth(1),
							s.BorderColor(smInputBorder),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
								s.BoxShadow{X: 0, Y: 8, Blur: 24, Color: colPopShadow},
								s.BoxShadow{X: 0, Y: 1.5, Blur: 4, Color: smCardShadow},
							),
						)
					}
					if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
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
				// 1. 顶部栏：品牌标识 + 状态胶囊/精工铭牌 + 快捷同步/写信按钮
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(12, 12, 10, 14),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
						// 使用 Plume 官方应用 Logo（自动随深/浅色切换，与 Dock 图标一致）
						renderPlumeAppLogoFunc(darkModeMemo.Get, 22)

						myui.Text("Plume").Style(
							s.FontSize(13.5),
							s.FontWeight(s.Semibold),
							s.TextColor(titleCol),
						)

						// 未读数量徽章 / 全部已读状态标识（拟物升级为精工铭牌 + 发光 LED 灯珠）
						myui.Show(hasUnread, func() {
							if smartisan {
								myui.Row().Style(
									s.Height(20),
									s.Padding(0, 7, 0, 6),
									s.Gap(5),
									centerBoth,
									smMiniTagAttr(true, smDangerTop, colTrayPopQuitHoverBg, 6),
								).Children(func() {
									renderStatusLed(smDangerTop, 5.5, true)
									myui.Text(func() string {
										n := unreadCount.Get()
										if n > 99 {
											return "99+ 未读"
										}
										return strconv.Itoa(n) + " 未读"
									}).Style(
										s.FontSize(11),
										s.FontWeight(s.Semibold),
										s.TextColor(smDangerTop),
										s.SingleLine(true),
									)
								})
								return
							}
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
							if smartisan {
								myui.Row().Style(
									s.Height(20),
									s.Padding(0, 7, 0, 6),
									s.Gap(5),
									centerBoth,
									smMiniTagAttr(true, colTrayPopOkFg, colTrayPopOkBg, 6),
								).Children(func() {
									renderStatusLed(smSuccessTop, 5.5, true)
									myui.Text("全部已读").Style(
										s.FontSize(11),
										s.FontWeight(s.Medium),
										s.TextColor(colTrayPopOkFg),
										s.SingleLine(true),
									)
								})
								return
							}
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
						if smartisan {
							// 锤子实体微凸键帽「同步」按钮
							myui.Row().Label("同步").Style(
								s.Height(28),
								s.Padding(0, 9, 0, 8),
								s.Gap(5),
								centerBoth,
								s.NoShrink(true),
								s.Cursor(s.CursorPointer),
								smButtonAttr(true, 7.5, true),
								s.Opacity(func() float32 {
									if syncing.Get() {
										return 0.65
									}
									return 1
								}),
							).OnClick(func() {
								if syncing.Peek() || actions.OnSyncNow == nil {
									return
								}
								traySyncAngle.Set(traySyncAngle.Peek() + 360)
								actions.OnSyncNow()
							}).Children(func() {
								myui.Icon(icoRefresh).Style(
									s.Width(13),
									s.Height(13),
									s.TextColor(func() s.Color {
										if syncing.Get() {
											return smAccent
										}
										return smTextSec
									}),
									s.Rotate(traySyncAngle.Get),
									myui.Animate(trTactile),
								)
								myui.Text("同步").Style(
									s.FontSize(11.5),
									s.FontWeight(s.Medium),
									s.TextColor(smTextSec),
									s.SingleLine(true),
								)
							})

							// 锤子工业蓝立体主按键「写邮件」
							trayComposeHovered := myui.NewSignal(false)
							myui.Row().Label("写邮件").Style(
								s.Height(28),
								s.Padding(0, 10, 0, 9),
								s.Gap(5),
								centerBoth,
								s.NoShrink(true),
								s.Cursor(s.CursorPointer),
								smPrimaryButtonAttr(true, "primary", 7.5, true),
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
									s.TextColor(s.Hex("#FFFFFF")),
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
									myui.Animate(trTactile),
								)
								myui.Text("写邮件").Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.TextColor(s.Hex("#FFFFFF")),
									s.SingleLine(true),
								)
							})
							return
						}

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
							myui.Animate(trTactile),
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
								myui.Animate(trTactile),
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
				myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(dividerCol))

				// 2. 中间主体：最新未读邮件预览 / 未读入口 / 清爽 Inbox Zero
				myui.Show(hasPreviews, func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(6, 6, 6, 6),
						s.Gap(3),
					).Children(func() {
						myui.For(previews, func(item trayUnreadPreview) string {
							return item.ID + "|" + item.TimeText + "|" + item.Subject + "|" + item.VerificationCode
						}, func(item trayUnreadPreview) {
							renderTrayPreviewRow(item, actions, copiedMsgID, smartisan)
						})

						myui.Show(hasMoreUnread, func() {
							moreBtnSt := s.Of(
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
							)
							moreAccent := colAccentBlue
							if smartisan {
								moreBtnSt = s.Of(
									s.Width(s.Fill),
									s.Height(30),
									s.Padding(0, 10, 0, 10),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Gap(4),
									s.Cursor(s.CursorPointer),
									smButtonAttr(true, 7.5, true),
								)
								moreAccent = smAccent
							}
							myui.Row().Style(moreBtnSt).OnClick(func() {
								if actions.OnOpenUnread != nil {
									actions.OnOpenUnread()
								}
							}).Children(func() {
								myui.Text(func() string {
									return fmt.Sprintf("查看全部 %d 封未读", unreadCount.Get())
								}).Style(
									s.FontSize(12),
									s.FontWeight(s.Medium),
									s.TextColor(moreAccent),
									s.SingleLine(true),
								)
								myui.Icon(icoChevronRt).Style(s.Width(13), s.Height(13), s.TextColor(moreAccent))
							})
						})
					})
				}, func() {
					myui.Show(unreadWithoutList, func() {
						myui.Column().Style(s.Width(s.Fill), s.Padding(8, 8, 8, 8)).Children(func() {
							entrySt := s.Of(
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
							)
							entryAccent := colAccentBlue
							if smartisan {
								entrySt = s.Of(
									s.Width(s.Fill),
									s.Padding(12, 12, 12, 12),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Cursor(s.CursorPointer),
									smButtonAttr(true, 8.5, true),
								)
								entryAccent = smAccent
							}
							myui.Row().Style(entrySt).OnClick(func() {
								if actions.OnOpenUnread != nil {
									actions.OnOpenUnread()
								}
							}).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
									if smartisan {
										renderStatusLed(smAccent, 6, true)
									}
									myui.Icon(icoMail).Style(s.Width(15), s.Height(15), s.TextColor(entryAccent))
									myui.Text(func() string {
										return fmt.Sprintf("查看 %d 封未读邮件", unreadCount.Get())
									}).Style(
										s.FontSize(12.5),
										s.FontWeight(s.Medium),
										s.TextColor(titleCol),
									)
								})
								myui.Icon(icoChevronRt).Style(s.Width(14), s.Height(14), s.TextColor(mutedCol))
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
							emptyCircleSt := s.Of(
								s.Width(36),
								s.Height(36),
								s.Radius(18),
								centerBoth,
								s.Background(colTrayPopEmptyCircleBg),
							)
							if smartisan {
								emptyCircleSt = s.Of(
									s.Width(36),
									s.Height(36),
									centerBoth,
									smWellAttr(true, 18),
								)
							}
							myui.Row().Style(emptyCircleSt).Children(func() {
								myui.Icon(icoCheck).Style(s.Width(17), s.Height(17), s.TextColor(colTrayPopOkFg))
							})
							myui.Text("所有邮件均已阅读").Style(
								s.FontSize(13),
								s.FontWeight(s.Medium),
								s.TextColor(titleCol),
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
								s.TextColor(mutedCol),
							)
						})
					})
				})

				// 底部分隔线
				myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(dividerCol))

				// 3. 底部快捷栏：打开 Plume + 退出
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(7, 8, 8, 8),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
				).Children(func() {
					if smartisan {
						myui.Row().Style(
							s.Height(30),
							s.Padding(0, 11, 0, 10),
							s.Align(s.Center),
							s.Gap(6),
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 7.5, true),
						).OnClick(func() {
							if actions.OnShowWindow != nil {
								actions.OnShowWindow()
							}
						}).Children(func() {
							myui.Icon(icoInbox).Style(s.Width(13.5), s.Height(13.5), s.TextColor(smTextSec))
							myui.Text("打开 Plume").Style(
								s.FontSize(12.5),
								s.FontWeight(s.Medium),
								s.TextColor(smText),
							)
						})

						myui.Row().Style(
							s.Height(30),
							s.Padding(0, 11, 0, 11),
							centerBoth,
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 7.5, true),
						).OnClick(func() {
							if actions.OnQuit != nil {
								actions.OnQuit()
							}
						}).Children(func() {
							myui.Text("退出").Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.TextColor(smTextSec),
								s.Hover(s.TextColor(colTrayPopQuitHoverFg)),
							)
						})
						return
					}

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
		})
	}
}

// renderTrayPreviewRow 渲染单条未读预览卡片：左侧点击直达阅读，右侧排布可选验证码一键复制胶囊、
// 悬停展开式「已读（绿）」与「删除（红）」按钮（点击删除弹出废纸篓/彻底删除浮层）。
func renderTrayPreviewRow(
	item trayUnreadPreview,
	actions trayPopoverActions,
	copiedMsgID *myui.Signal[string],
	smartisan bool,
) {
	avBg, avFg, avBorder := avatarColorsFor(item.AvatarSeed)
	msgID := item.ID
	code := strings.TrimSpace(item.VerificationCode)
	rowHoverBg := colTrayPopRowHover
	primaryCol := colTextPrimary
	subjectCol := colTrayPopSubject
	mutedCol := colTrayPopMuted
	accentFg := colAccentBlue
	if smartisan {
		rowHoverBg = smCardHover
		primaryCol = smText
		accentFg = smAccent
	}

	isCopied := myui.NewMemo(func() bool {
		return copiedMsgID != nil && copiedMsgID.Get() == msgID
	})
	delMenuOpen := myui.NewSignal(false)

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(8, 10, 8, 9),
		s.Radius(9),
		s.Align(s.Start),
		s.Gap(10),
		s.Background(s.Transparent),
		s.Hover(s.Background(rowHoverBg)),
		myui.Animate(trTactile),
	).Children(func() {
		// 左侧头像：点击直达该封邮件
		myui.Row().Style(
			s.Width(30),
			s.Height(30),
			s.Radius(15),
			s.NoShrink(true),
			s.Margin(2, 0, 0, 0),
			centerBoth,
			s.Cursor(s.CursorPointer),
			s.Background(avBg),
			s.BorderWidth(1),
			s.BorderColor(avBorder),
		).OnClick(func() {
			if actions.OnOpenMessage != nil {
				actions.OnOpenMessage(msgID)
			}
		}).Children(func() {
			myui.Text(item.AvatarText).Style(
				s.FontSize(12),
				s.FontWeight(s.Semibold),
				s.TextColor(avFg),
			)
		})

		// 右侧主体列：第 1 排满宽「发件人 + 右对齐时间」，第 2 排左「主题/摘要」+ 右「操作按钮组」，时间与按钮互不挤占
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			// 第 1 排：发件人 + 贴齐最右边的时间（点击打开邮件）
			myui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(8),
				s.Cursor(s.CursorPointer),
			).OnClick(func() {
				if actions.OnOpenMessage != nil {
					actions.OnOpenMessage(msgID)
				}
			}).Children(func() {
				myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(5)).Children(func() {
					if smartisan {
						renderStatusLed(smAccent, 5, true)
					}
					myui.Text(item.Sender).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.TextColor(primaryCol),
						s.SingleLine(true),
					)
				})
				myui.Text(item.TimeText).Style(
					s.NoShrink(true),
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.TextColor(mutedCol),
					s.SingleLine(true),
				)
			})

			// 第 2 排：左「主题 + 摘要」（点击打开邮件）+ 右「可选验证码胶囊 + 已读 + 删除」（兄弟节点不冒泡）
			myui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Gap(8),
			).Children(func() {
				myui.Column().Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Gap(2),
					s.Cursor(s.CursorPointer),
				).OnClick(func() {
					if actions.OnOpenMessage != nil {
						actions.OnOpenMessage(msgID)
					}
				}).Children(func() {
					myui.Text(item.Subject).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.FontWeight(s.Medium),
						s.TextColor(subjectCol),
						s.SingleLine(true),
					)

					if item.Snippet != "" {
						myui.Text(item.Snippet).Style(
							s.Width(s.Fill),
							s.FontSize(11.5),
							s.TextColor(mutedCol),
							s.SingleLine(true),
						)
					}
				})

				// 右侧独立快捷操作区（可选验证码复制胶囊 + 已读 + 删除）
				myui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
					if code != "" {
						myui.Row().Label("复制验证码").Tooltip("点击复制验证码").Style(
							s.Height(24),
							s.Padding(0, 8, 0, 9),
							s.Radius(999),
							s.Gap(4.5),
							centerBoth,
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if isCopied.Get() {
									return colOTPCopiedBg
								}
								return colOTPCardBg
							}),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color {
								if isCopied.Get() {
									return colOTPCopiedBorder
								}
								return colOTPCardBorder
							}),
							s.Hover(s.Scale(1.03)),
							s.Pressed(s.Scale(0.95)),
							myui.Animate(trTactile),
						).OnClick(func() {
							if copiedMsgID != nil {
								copiedMsgID.Set(msgID)
							}
							if actions.OnCopyCode != nil {
								actions.OnCopyCode(msgID, code)
							}
						}).Children(func() {
							myui.Text(func() string {
								if isCopied.Get() {
									return "已复制"
								}
								return code
							}).Style(
								s.FontSize(11.5),
								s.FontWeight(s.Semibold),
								s.TextColor(func() s.Color {
									if isCopied.Get() {
										return colOTPCopiedFg
									}
									return accentFg
								}),
								s.SingleLine(true),
							)
							myui.Icon(func() *myui.SVG {
								if isCopied.Get() {
									return icoCheck
								}
								return icoCopy
							}).Style(
								s.Width(11),
								s.Height(11),
								s.TextColor(func() s.Color {
									if isCopied.Get() {
										return colOTPCopiedFg
									}
									return accentFg
								}),
							)
						})
					}

					var delBtn myui.Element
					renderDeleteMenu := func(panel myui.Element) {
						styleArcPopover(panel, 126)
						myui.Row().Label("移至废纸篓").Style(
							s.Width(s.Fill),
							s.Height(30),
							s.Padding(0, 9),
							s.Radius(7),
							s.Align(s.Center),
							s.Gap(7),
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.Hover(s.Background(rowHoverBg)),
							s.Pressed(s.Scale(0.97)),
							myui.Animate(trTactile),
						).OnClick(func() {
							delMenuOpen.Set(false)
							if actions.OnDeleteMessage != nil {
								actions.OnDeleteMessage(msgID)
							}
						}).Children(func() {
							myui.Icon(icoTrash).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(mutedCol))
							myui.Text("移至废纸篓").Style(
								s.FontSize(12),
								s.FontWeight(s.Medium),
								s.TextColor(primaryCol),
								s.SingleLine(true),
							)
						})

						myui.Row().Label("彻底删除").Style(
							s.Width(s.Fill),
							s.Height(30),
							s.Padding(0, 9),
							s.Radius(7),
							s.Align(s.Center),
							s.Gap(7),
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.Hover(s.Background(colTrayPopQuitHoverBg)),
							s.Pressed(s.Scale(0.97)),
							myui.Animate(trTactile),
						).OnClick(func() {
							delMenuOpen.Set(false)
							if actions.OnPermanentDeleteMessage != nil {
								actions.OnPermanentDeleteMessage(msgID)
							}
						}).Children(func() {
							myui.Icon(icoClose).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(colTrayPopQuitHoverFg))
							myui.Text("彻底删除").Style(
								s.FontSize(12),
								s.FontWeight(s.Semibold),
								s.TextColor(colTrayPopQuitHoverFg),
								s.SingleLine(true),
							)
						})
					}

					if smartisan {
						myui.Row().Label("已读").Tooltip("标为已读").Style(
							s.Width(25),
							s.Height(24),
							s.NoShrink(true),
							centerBoth,
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 6.5, true),
						).OnClick(func() {
							delMenuOpen.Set(false)
							if actions.OnMarkRead != nil {
								actions.OnMarkRead(msgID)
							}
						}).Children(func() {
							myui.Icon(icoCheck).Style(s.Width(12), s.Height(12), s.TextColor(colTrayPopOkFg))
						})

						delBtn = myui.Row().Label("删除").Tooltip("删除邮件").Style(
							s.Width(25),
							s.Height(24),
							s.NoShrink(true),
							centerBoth,
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 6.5, true),
						).OnClick(func() {
							delMenuOpen.Set(!delMenuOpen.Peek())
						}).Children(func() {
							myui.Icon(icoTrash).Style(
								s.Width(12),
								s.Height(12),
								s.TextColor(colTrayPopQuitHoverFg),
							)
						})
						myui.Popover(delBtn, delMenuOpen, renderDeleteMenu)
						return
					}

					// Arc 风格带淡绿/淡红底色与细腻边框的圆形胶囊按钮，悬停平滑展开文字（点击删除弹出浮层菜单）
					renderArcStandaloneExpandingPill(ArcExpandingAction{
						ID:    "tray-read-" + msgID,
						Icon:  icoCheck,
						Label: "已读",
						IconColorFn: func() s.Color {
							return colTrayPopOkFg
						},
						LabelColorFn: func() s.Color {
							return colTrayPopOkFg
						},
						IdleBgFn: func() s.Color {
							return colTrayPopOkBg
						},
						IdleBorderFn: func() s.Color {
							return colTrayPopOkBorder
						},
						HoverBgFn: func() s.Color {
							return colTrayPopOkHoverBg
						},
						HoverBorderFn: func() s.Color {
							return colTrayPopOkHoverBg
						},
						HoverFgFn: func() s.Color {
							return s.Hex("#FFFFFF")
						},
						OnClick: func() {
							delMenuOpen.Set(false)
							if actions.OnMarkRead != nil {
								actions.OnMarkRead(msgID)
							}
						},
					}, 24, false)

					renderArcStandaloneExpandingPill(ArcExpandingAction{
						ID:                   "tray-delete-" + msgID,
						Icon:                 icoTrash,
						Label:                "删除",
						Danger:               true,
						ActiveFn:             delMenuOpen.Get,
						KeepExpandedOnActive: true,
						IconColorFn: func() s.Color {
							return colTrayPopQuitHoverFg
						},
						LabelColorFn: func() s.Color {
							return colTrayPopQuitHoverFg
						},
						IdleBgFn: func() s.Color {
							return colTrayPopDelBg
						},
						IdleBorderFn: func() s.Color {
							return colTrayPopDelBorder
						},
						HoverBgFn: func() s.Color {
							return colTrayPopDelHoverSolid
						},
						HoverBorderFn: func() s.Color {
							return colTrayPopDelHoverSolid
						},
						HoverFgFn: func() s.Color {
							return s.Hex("#FFFFFF")
						},
						OnClick: func() {
							delMenuOpen.Set(!delMenuOpen.Peek())
						},
						PopoverOpen: delMenuOpen,
						PopoverFn:   renderDeleteMenu,
					}, 24, false)
				})
			})
		})
	})
}
