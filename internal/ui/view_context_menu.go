package ui

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

const (
	mailContextMenuWidth     float32 = 216
	mailContextSubmenuWidth  float32 = 164
	mailMoveSubmenuWidth     float32 = 268
	mailContextMenuEstHeight float32 = 518 // 含多选标题、发件人聚合、移动、标为不重要、彻底删除等项
	mailContextMenuEdgePad   float32 = 8
)

// 右键菜单专用 Lucide 矢量图标（包级一次性解析，复用 icons.go 的 lucideSVG）。
var (
	icoCtxCopy   = lucideSVG(`<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>`)
	icoCtxAtSign = lucideSVG(`<circle cx="12" cy="12" r="4"/><path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"/>`)
)

// 包级共享 Arc UI 右键菜单样式，避免渲染期重复构造样式与阴影对象。
var (
	styleMailContextMenuPanel = s.Of(
		s.Position(s.Absolute),
		s.Width(mailContextMenuWidth),
		s.Padding(6),
		s.Radius(12),
		s.Background(colCardBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 12, Blur: 32, Color: colPopShadow},
			s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow},
		),
		s.Gap(1),
		s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(-6)),
		s.Exit(s.Opacity(0), s.Scale(0.96), s.Y(-3)),
		myui.Animate(trPopup),
	)

	styleMailContextMenuItem = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 9),
		s.Radius(7),
		s.Align(s.Center),
		s.Gap(9),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(colNavHover)),
		s.Pressed(s.Scale(0.98)),
		myui.Animate(trTactile),
	)

	styleMailContextMenuDangerItem = s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 9),
		s.Radius(7),
		s.Align(s.Center),
		s.Gap(9),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(colDangerSoft)),
		s.Pressed(s.Scale(0.98)),
		myui.Animate(trTactile),
	)
)

// mailContextMenuPanelAttr 返回自适应当前风格的右键菜单浮层容器样式。
func mailContextMenuPanelAttr(smartisan bool) s.Attr {
	if !smartisan {
		return styleMailContextMenuPanel
	}
	return s.Of(
		s.Position(s.Absolute),
		s.Width(mailContextMenuWidth),
		s.Padding(6),
		smPopoverPanelAttr(true, 11),
		s.Gap(1),
		s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(-6)),
		s.Exit(s.Opacity(0), s.Scale(0.96), s.Y(-3)),
		myui.Animate(trPopup),
	)
}

// mailContextMenuItemAttr 返回自适应当前风格的右键菜单项样式。
func mailContextMenuItemAttr(smartisan, danger bool) s.Attr {
	if !smartisan {
		if danger {
			return styleMailContextMenuDangerItem
		}
		return styleMailContextMenuItem
	}
	hoverBg := smCardHover
	if danger {
		hoverBg = colDangerSoft
	}
	return s.Of(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 9),
		s.Radius(6.5),
		s.Align(s.Center),
		s.Gap(9),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Scale(0.98)),
		myui.Animate(trTactile),
	)
}

// MailContextMenuState 描述邮件列表右键菜单的开关状态、窗口坐标、目标邮件快照与多选数量。
type MailContextMenuState struct {
	Open        bool
	X           float32
	Y           float32
	Msg         mail.Message
	TargetCount int
}

// newMailContextMenuState 创建右键菜单状态信号。
// 因 mail.Message 包含切片字段不满足 comparable，需使用 myui.NewSignalFunc 并比较关键展示字段。
func newMailContextMenuState() *myui.Signal[MailContextMenuState] {
	return myui.NewSignalFunc(MailContextMenuState{}, func(a, b MailContextMenuState) bool {
		return a.Open == b.Open &&
			a.X == b.X &&
			a.Y == b.Y &&
			a.TargetCount == b.TargetCount &&
			a.Msg.ID == b.Msg.ID &&
			a.Msg.Unread == b.Msg.Unread &&
			a.Msg.Starred == b.Msg.Starred &&
			a.Msg.Deleted == b.Msg.Deleted &&
			a.Msg.SnoozedUntil.Equal(b.Msg.SnoozedUntil) &&
			a.Msg.FolderRole == b.Msg.FolderRole &&
			a.Msg.Subject == b.Msg.Subject &&
			a.Msg.FromEmail == b.Msg.FromEmail &&
			a.Msg.FromName == b.Msg.FromName &&
			a.Msg.AccountID == b.Msg.AccountID
	})
}

// MailContextMenuActions 定义右键菜单各操作项的业务回调。
type MailContextMenuActions struct {
	OnEditDraft             func(msg mail.Message)
	OnCancelSnooze          func(msg mail.Message)
	OnReply                 func(msg mail.Message)
	OnReplyAll              func(msg mail.Message)
	OnForward               func(msg mail.Message)
	OnToggleRead            func(msg mail.Message)
	OnToggleStar            func(msg mail.Message)
	OnAISummary             func(msg mail.Message)
	OnContactHistory        func(msg mail.Message)
	IsSenderAggregated      func(msg mail.Message) bool
	OnToggleAggregateSender func(msg mail.Message)
	OnCopySubject           func(msg mail.Message)
	OnCopySender            func(msg mail.Message)
	MovableFolders          func(acctID string) []mail.Folder
	OnMoveToFolder          func(msg mail.Message, folder mail.Folder)
	OnAutoMoveSender        func(msg mail.Message)
	OnAutoMoveSubject       func(msg mail.Message)
	OnCreateFolder          func(acctID string)
	OnArchive               func(msg mail.Message)
	OnMarkPromotion         func(msg mail.Message)
	OnMarkSpam              func(msg mail.Message)
	RestoreLabel            func(msg mail.Message) string
	OnRestore               func(msg mail.Message)
	OnTrash                 func(msg mail.Message)
	OnPermanentDelete       func(msg mail.Message)
}

// isContextMenuTrigger 判断指针按下事件是否为右键点击或 macOS Control+左键点击。
// 注意 Windows 下 Cmd==Ctrl 用于局部多选，不能把 Ctrl+左键误判为右键菜单。
func isContextMenuTrigger(ev myui.PointerEvent) bool {
	if ev.Kind != myui.PointerPress {
		return false
	}
	if ev.Button == 1 {
		return true
	}
	return myui.Cmd != myui.Ctrl && ev.Button == 0 && ev.Mods&myui.Ctrl != 0
}

// handleMailContextMenuPointer 供邮件列表行在 OnPointer 中直接调用，命中右键时打开菜单并记录窗口坐标。
func handleMailContextMenuPointer(state *myui.Signal[MailContextMenuState], ev myui.PointerEvent, msg mail.Message, targetCount int) bool {
	if state == nil || !isContextMenuTrigger(ev) {
		return false
	}
	if targetCount < 1 {
		targetCount = 1
	}
	state.Set(MailContextMenuState{
		Open:        true,
		X:           ev.Window.X,
		Y:           ev.Window.Y,
		Msg:         msg,
		TargetCount: targetCount,
	})
	return true
}

// clampContextMenuPos 根据窗口尺寸与菜单估算尺寸防溢出定位，靠近右/下边界时自动向左上偏移。
func clampContextMenuPos(x, y, winW, winH, menuW, menuH float32) (float32, float32) {
	edge := mailContextMenuEdgePad

	posX := x
	if winW > 0 && posX+menuW+edge > winW {
		if flipped := x - menuW; flipped >= edge {
			posX = flipped
		} else {
			posX = winW - menuW - edge
		}
	}
	if posX < edge {
		posX = edge
	}

	posY := y
	if winH > 0 && posY+menuH+edge > winH {
		if flipped := y - menuH; flipped >= edge {
			posY = flipped
		} else {
			posY = winH - menuH - edge
		}
	}
	if posY < edge {
		posY = edge
	}

	return posX, posY
}

// renderMailContextMenuOverlay 渲染邮件右键菜单浮层（支持简约与锤子 OS 轻拟物双风格）。
func renderMailContextMenuOverlay(state *myui.Signal[MailContextMenuState], actions MailContextMenuActions) {
	if state == nil {
		return
	}
	smartisan := isSmartisanUI()
	itemHoverBg := colNavHover
	if smartisan {
		itemHoverBg = uiRowHoverBg()
	}
	iconSecCol := uiTextSecondaryCol()
	textPriCol := uiTextPrimaryCol()
	textMutedCol := uiTextMutedCol()
	accentCol := uiAccentCol()

	winSize := myui.Current().Size()
	isOpen := myui.NewMemo(func() bool {
		return state.Get().Open
	})

	closeMenu := func() {
		cur := state.Peek()
		if !cur.Open {
			return
		}
		cur.Open = false
		state.Set(cur)
	}

	invoke := func(fn func(mail.Message)) {
		msg := state.Peek().Msg
		closeMenu()
		if fn != nil {
			fn(msg)
		}
	}

	myui.Show(isOpen, func() {
		// 仅在菜单打开期间订阅坐标与邮件状态，关闭卸载后零常驻计算开销。
		menuPos := myui.NewMemo(func() myui.Point {
			st := state.Get()
			sz := winSize.Get()
			x, y := clampContextMenuPos(st.X, st.Y, sz.Width, sz.Height, mailContextMenuWidth, mailContextMenuEstHeight)
			return myui.Point{X: x, Y: y}
		})
		isUnread := myui.NewMemo(func() bool {
			return state.Get().Msg.Unread
		})
		isStarred := myui.NewMemo(func() bool {
			return state.Get().Msg.Starred
		})
		isInTrash := myui.NewMemo(func() bool {
			msg := state.Get().Msg
			return msg.Deleted || msg.FolderRole == mail.RoleTrash
		})
		isDraft := myui.NewMemo(func() bool {
			st := state.Get()
			return IsDraftMessage(st.Msg) && st.TargetCount <= 1
		})
		isSnoozed := myui.NewMemo(func() bool {
			msg := state.Get().Msg
			return !msg.Deleted && !msg.SnoozedUntil.IsZero()
		})
		notInTrash := myui.NewMemo(func() bool {
			return !isInTrash.Get()
		})
		restoreLabel := myui.NewMemo(func() string {
			if actions.RestoreLabel != nil {
				if lbl := strings.TrimSpace(actions.RestoreLabel(state.Get().Msg)); lbl != "" {
					return lbl
				}
			}
			return "移回收件箱"
		})
		isSenderAgg := myui.NewMemo(func() bool {
			if actions.IsSenderAggregated == nil {
				return false
			}
			return actions.IsSenderAggregated(state.Get().Msg)
		})
		targetCount := myui.NewMemo(func() int {
			return state.Get().TargetCount
		})
		activeSubmenu := myui.NewSignal("") // "" | "move" | "unimportant"
		moveSubOpen := myui.NewMemo(func() bool { return activeSubmenu.Get() == "move" })
		unimportantSubOpen := myui.NewMemo(func() bool { return activeSubmenu.Get() == "unimportant" })
		closeSubmenu := func() {
			if activeSubmenu.Peek() != "" {
				activeSubmenu.Set("")
			}
		}
		moveFolders := myui.NewMemoFunc(func() []mail.Folder {
			if actions.MovableFolders == nil {
				return nil
			}
			return actions.MovableFolders(state.Get().Msg.AccountID)
		}, slices.Equal)
		autoMoveSenderLabel := myui.NewMemo(func() string {
			msg := state.Get().Msg
			name := strings.TrimSpace(msg.FromName)
			if name == "" {
				name = strings.TrimSpace(msg.FromEmail)
			}
			runes := []rune(name)
			if len(runes) > 8 {
				name = string(runes[:7]) + "…"
			}
			if name == "" {
				return "自动移动该发件人的所有邮件"
			}
			return "自动移动" + name + "的所有邮件"
		})
		moveSubmenuPos := myui.NewMemo(func() myui.Point {
			p := menuPos.Get()
			sz := winSize.Get()
			subX := p.X + mailContextMenuWidth - 4
			if sz.Width > 0 && subX+mailMoveSubmenuWidth+mailContextMenuEdgePad > sz.Width {
				if flipped := p.X - mailMoveSubmenuWidth + 4; flipped >= mailContextMenuEdgePad {
					subX = flipped
				} else {
					subX = sz.Width - mailMoveSubmenuWidth - mailContextMenuEdgePad
				}
			}
			rowOffset := float32(340)
			if targetCount.Get() > 1 {
				rowOffset += 28
			}
			subY := p.Y + rowOffset
			estH := float32(126 + len(moveFolders.Get())*31)
			if estH > 380 {
				estH = 380
			}
			if sz.Height > 0 && subY+estH+mailContextMenuEdgePad > sz.Height {
				subY = sz.Height - estH - mailContextMenuEdgePad
			}
			if subY < mailContextMenuEdgePad {
				subY = mailContextMenuEdgePad
			}
			return myui.Point{X: subX, Y: subY}
		})
		submenuPos := myui.NewMemo(func() myui.Point {
			p := menuPos.Get()
			sz := winSize.Get()
			// 默认在主菜单右侧弹出二级菜单，靠近窗口右缘时自动翻转到左侧
			subX := p.X + mailContextMenuWidth - 4
			if sz.Width > 0 && subX+mailContextSubmenuWidth+mailContextMenuEdgePad > sz.Width {
				if flipped := p.X - mailContextSubmenuWidth + 4; flipped >= mailContextMenuEdgePad {
					subX = flipped
				} else {
					subX = sz.Width - mailContextSubmenuWidth - mailContextMenuEdgePad
				}
			}
			// 对齐主菜单中的「标为不重要」行位置
			rowOffset := float32(403)
			if targetCount.Get() > 1 {
				rowOffset += 28
			}
			subY := p.Y + rowOffset
			const subH float32 = 76
			if sz.Height > 0 && subY+subH+mailContextMenuEdgePad > sz.Height {
				subY = sz.Height - subH - mailContextMenuEdgePad
			}
			if subY < mailContextMenuEdgePad {
				subY = mailContextMenuEdgePad
			}
			return myui.Point{X: subX, Y: subY}
		})

		myui.Overlay(func() {
			// 全屏透明点击遮罩：点击菜单外任意位置（左键或右键）立即关闭并阻止误触底层元素。
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Right(0),
				s.Bottom(0),
				s.Left(0),
				s.Background(s.Transparent),
			).OnPointer(func(ev myui.PointerEvent) {
				if ev.Kind == myui.PointerPress {
					closeMenu()
				}
			})

			// 悬浮菜单面板（支持 Escape 立即关闭与阻尼弹簧进出动效）。
			myui.Column().
				Role(myui.RoleMenu).
				Style(
					mailContextMenuPanelAttr(smartisan),
					s.Left(func() float32 { return menuPos.Get().X }),
					s.Top(func() float32 { return menuPos.Get().Y }),
				).
				OverlayShortcut(0, myui.KeyEscape, closeMenu).
				Children(func() {
					// 多选模式下在顶部展示选中数量提示
					myui.Show(func() bool { return targetCount.Get() > 1 }, func() {
						myui.Row().Style(
							s.Width(s.Fill),
							s.Padding(4, 9, 5, 9),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(6),
						).Children(func() {
							if smartisan {
								myui.Text("批量操作").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(textMutedCol))
								myui.Row().Style(
									s.Height(19),
									s.Padding(0, 7),
									centerBoth,
									smMiniTagAttr(true, smAccent, smAccentSoft, 5.5),
								).Children(func() {
									myui.Text(func() string {
										return "已选 " + strconv.Itoa(targetCount.Get()) + " 封"
									}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(smAccent))
								})
							} else {
								myui.Text(func() string {
									return "已选 " + strconv.Itoa(targetCount.Get()) + " 封邮件"
								}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(colTextSecondary))
							}
						})
						renderMailContextMenuDivider()
					})

					// 草稿专属快捷入口：继续编辑草稿
					myui.Show(isDraft, func() {
						renderMailContextMenuItem(icoCompose, accentCol, "继续编辑草稿", false, closeSubmenu, func() {
							invoke(actions.OnEditDraft)
						})
						renderMailContextMenuDivider()
					})

					// 稍后提醒邮件专属快捷入口：取消稍后提醒
					myui.Show(isSnoozed, func() {
						renderMailContextMenuItem(icoClock, colAccentAmber, "取消稍后提醒", false, closeSubmenu, func() {
							invoke(actions.OnCancelSnooze)
						})
						renderMailContextMenuDivider()
					})

					// 组 1：回复、回复全部、转发
					renderMailContextMenuItem(icoReply, iconSecCol, "回复", false, closeSubmenu, func() {
						invoke(actions.OnReply)
					})
					renderMailContextMenuItem(icoReplyAll, iconSecCol, "回复全部", false, closeSubmenu, func() {
						invoke(actions.OnReplyAll)
					})
					renderMailContextMenuItem(icoForward, iconSecCol, "转发", false, closeSubmenu, func() {
						invoke(actions.OnForward)
					})

					renderMailContextMenuDivider()

					// 组 2：已读/未读切换、红旗切换、AI 智能摘要
					renderMailContextMenuDynamicItem(
						func() *myui.SVG {
							if isUnread.Get() {
								return icoMail
							}
							return icoMailUnread
						},
						nil,
						func() string {
							if isUnread.Get() {
								return "标记为已读"
							}
							return "标记为未读"
						},
						closeSubmenu,
						func() {
							invoke(actions.OnToggleRead)
						},
					)
					renderMailContextMenuDynamicItem(
						func() *myui.SVG {
							if isStarred.Get() {
								return icoStarFilled
							}
							return icoFlag
						},
						nil,
						func() string {
							if isStarred.Get() {
								return "取消红旗"
							}
							return "添加红旗"
						},
						closeSubmenu,
						func() {
							invoke(actions.OnToggleStar)
						},
					)
					renderMailContextMenuItem(icoSparkles, iconSecCol, "AI 智能摘要", false, closeSubmenu, func() {
						invoke(actions.OnAISummary)
					})

					renderMailContextMenuDivider()

					// 组 3：往来邮件、按发件人聚合、复制主题、复制发件人邮箱
					renderMailContextMenuItem(icoLayers, iconSecCol, "查看往来邮件", false, closeSubmenu, func() {
						invoke(actions.OnContactHistory)
					})
					renderMailContextMenuDynamicItem(
						func() *myui.SVG { return icoLayers },
						nil,
						func() string {
							if isSenderAgg.Get() {
								return "取消聚合该发件人"
							}
							return "聚合该发件人邮件"
						},
						closeSubmenu,
						func() {
							invoke(actions.OnToggleAggregateSender)
						},
					)
					renderMailContextMenuItem(icoCtxCopy, iconSecCol, "复制邮件主题", false, closeSubmenu, func() {
						invoke(actions.OnCopySubject)
					})
					renderMailContextMenuItem(icoCtxAtSign, iconSecCol, "复制发件人邮箱", false, closeSubmenu, func() {
						invoke(actions.OnCopySender)
					})

					renderMailContextMenuDivider()

					// 组 4：移动（含自动移动规则与目标文件夹二级菜单）、归档、标为不重要、移至废纸篓、彻底删除
					myui.Row().
						Role(myui.RoleMenuItem).
						Label("移动").
						Style(
							mailContextMenuItemAttr(smartisan, false),
							s.Justify(s.SpaceBetween),
							s.Background(func() s.Color {
								if moveSubOpen.Get() {
									return itemHoverBg
								}
								return s.Transparent
							}),
						).
						OnHover(func(in bool) {
							if in {
								activeSubmenu.Set("move")
							}
						}).
						OnClick(func() {
							activeSubmenu.Set("move")
						}).
						Children(func() {
							myui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
								myui.Icon(icoFolderMove).Style(
									s.Width(13.5),
									s.Height(13.5),
									s.NoShrink(true),
									s.TextColor(iconSecCol),
								)
								myui.Text("移动").Style(
									s.FontSize(12.5),
									s.FontWeight(s.Regular),
									s.TextColor(textPriCol),
									s.SingleLine(true),
								)
							})
							myui.Icon(icoChevronRt).Style(
								s.Width(12.5),
								s.Height(12.5),
								s.NoShrink(true),
								s.TextColor(textMutedCol),
							)
						})

					renderMailContextMenuItem(icoArchive, iconSecCol, "归档", false, closeSubmenu, func() {
						invoke(actions.OnArchive)
					})
					myui.Row().
						Role(myui.RoleMenuItem).
						Label("标为不重要").
						Style(
							mailContextMenuItemAttr(smartisan, false),
							s.Justify(s.SpaceBetween),
							s.Background(func() s.Color {
								if unimportantSubOpen.Get() {
									return itemHoverBg
								}
								return s.Transparent
							}),
						).
						OnHover(func(in bool) {
							if in {
								activeSubmenu.Set("unimportant")
							}
						}).
						OnClick(func() {
							activeSubmenu.Set("unimportant")
						}).
						Children(func() {
							myui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
								myui.Icon(icoShield).Style(
									s.Width(13.5),
									s.Height(13.5),
									s.NoShrink(true),
									s.TextColor(iconSecCol),
								)
								myui.Text("标为不重要").Style(
									s.FontSize(12.5),
									s.FontWeight(s.Regular),
									s.TextColor(textPriCol),
									s.SingleLine(true),
								)
							})
							myui.Icon(icoChevronRt).Style(
								s.Width(12.5),
								s.Height(12.5),
								s.NoShrink(true),
								s.TextColor(textMutedCol),
							)
						})
					myui.Show(isInTrash, func() {
						renderMailContextMenuDynamicItem(
							func() *myui.SVG { return icoInbox },
							nil,
							func() string { return restoreLabel.Get() },
							closeSubmenu,
							func() {
								invoke(actions.OnRestore)
							},
						)
					})
					myui.Show(notInTrash, func() {
						renderMailContextMenuItem(icoTrash, colAccentRed, "移至废纸篓", true, closeSubmenu, func() {
							invoke(actions.OnTrash)
						})
					})
					renderMailContextMenuItem(icoClose, colAccentRed, "彻底删除", true, closeSubmenu, func() {
						invoke(actions.OnPermanentDelete)
					})
				})

			// 二级子菜单：移动 -> 自动移动策略 + 目标文件夹列表 + 新建文件夹
			myui.Show(moveSubOpen, func() {
				myui.Column().
					Role(myui.RoleMenu).
					Style(
						mailContextMenuPanelAttr(smartisan),
						s.Width(mailMoveSubmenuWidth),
						s.Left(func() float32 { return moveSubmenuPos.Get().X }),
						s.Top(func() float32 { return moveSubmenuPos.Get().Y }),
					).
					Children(func() {
						renderMailContextMenuDynamicItem(
							func() *myui.SVG { return icoWandRule },
							nil,
							func() string { return autoMoveSenderLabel.Get() },
							nil,
							func() {
								invoke(actions.OnAutoMoveSender)
							},
						)
						renderMailContextMenuItem(icoSliders, iconSecCol, "自动移动特定主题关键词的邮件", false, nil, func() {
							invoke(actions.OnAutoMoveSubject)
						})

						renderMailContextMenuDivider()

						myui.ScrollView().Style(
							s.Width(s.Fill),
							s.MaxHeight(260),
						).Children(func() {
							myui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
								myui.For(moveFolders, func(f mail.Folder) string { return f.AccountID + ":" + f.ID }, func(f mail.Folder) {
									folderSnap := f
									inCur := myui.NewMemo(func() bool {
										return IsMessageInFolder(state.Get().Msg, folderSnap.ID)
									})
									myui.Row().
										Role(myui.RoleMenuItem).
										Label(folderSnap.Name).
										Style(
											mailContextMenuItemAttr(smartisan, false),
											s.Justify(s.SpaceBetween),
										).
										OnClick(func() {
											msg := state.Peek().Msg
											closeMenu()
											if actions.OnMoveToFolder != nil {
												actions.OnMoveToFolder(msg, folderSnap)
											}
										}).
										Children(func() {
											myui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
												myui.Icon(folderIcon(folderSnap.Role)).Style(
													s.Width(13.5),
													s.Height(13.5),
													s.NoShrink(true),
													s.TextColor(iconSecCol),
												)
												myui.Text(folderSnap.Name).Style(
													s.FontSize(12.5),
													s.FontWeight(s.Regular),
													s.TextColor(func() s.Color {
														if inCur.Get() {
															return textMutedCol
														}
														return textPriCol
													}),
													s.SingleLine(true),
												)
											})
											myui.Show(inCur, func() {
												myui.Icon(icoCheck).Style(
													s.Width(12.5),
													s.Height(12.5),
													s.NoShrink(true),
													s.TextColor(textMutedCol),
												)
											})
										})
								})
							})
						})

						renderMailContextMenuDivider()

						renderMailContextMenuItem(icoFolderPlus, accentCol, "新建文件夹", false, nil, func() {
							acctID := state.Peek().Msg.AccountID
							closeMenu()
							if actions.OnCreateFolder != nil {
								actions.OnCreateFolder(acctID)
							}
						})
					})
			})

			// 二级子菜单：标为不重要 -> 推广邮件 / 垃圾邮件
			myui.Show(unimportantSubOpen, func() {
				myui.Column().
					Role(myui.RoleMenu).
					Style(
						mailContextMenuPanelAttr(smartisan),
						s.Width(mailContextSubmenuWidth),
						s.Left(func() float32 { return submenuPos.Get().X }),
						s.Top(func() float32 { return submenuPos.Get().Y }),
					).
					Children(func() {
						renderMailContextMenuItem(icoTag, iconSecCol, "推广邮件", false, nil, func() {
							invoke(actions.OnMarkPromotion)
						})
						renderMailContextMenuItem(icoBug, iconSecCol, "垃圾邮件", false, nil, func() {
							invoke(actions.OnMarkSpam)
						})
					})
			})
		})
	})
}

func renderMailContextMenuItem(icon *myui.SVG, iconColor s.Color, label string, danger bool, onHoverIn func(), onClick func()) {
	smartisan := isSmartisanUI()
	itemStyle := mailContextMenuItemAttr(smartisan, danger)
	textColor := uiTextPrimaryCol()
	if danger {
		textColor = colAccentRed
	}
	row := myui.Row().
		Role(myui.RoleMenuItem).
		Label(label).
		Style(itemStyle).
		OnClick(onClick)
	if onHoverIn != nil {
		row.OnHover(func(in bool) {
			if in {
				onHoverIn()
			}
		})
	}
	row.Children(func() {
		myui.Icon(icon).Style(
			s.Width(13.5),
			s.Height(13.5),
			s.NoShrink(true),
			s.TextColor(iconColor),
		)
		myui.Text(label).Style(
			s.FontSize(12.5),
			s.FontWeight(s.Regular),
			s.TextColor(textColor),
			s.SingleLine(true),
		)
	})
}

func renderMailContextMenuDynamicItem(
	icon func() *myui.SVG,
	iconColor func() s.Color,
	label func() string,
	onHoverIn func(),
	onClick func(),
) {
	smartisan := isSmartisanUI()
	colorAttr := s.TextColor(uiTextSecondaryCol())
	if iconColor != nil {
		colorAttr = s.TextColor(iconColor)
	}
	row := myui.Row().
		Role(myui.RoleMenuItem).
		Label(label).
		Style(mailContextMenuItemAttr(smartisan, false)).
		OnClick(onClick)
	if onHoverIn != nil {
		row.OnHover(func(in bool) {
			if in {
				onHoverIn()
			}
		})
	}
	row.Children(func() {
		myui.Icon(icon).Style(
			s.Width(13.5),
			s.Height(13.5),
			s.NoShrink(true),
			colorAttr,
		)
		myui.Text(label).Style(
			s.FontSize(12.5),
			s.FontWeight(s.Regular),
			s.TextColor(uiTextPrimaryCol()),
			s.SingleLine(true),
		)
	})
}

func renderMailContextMenuDivider() {
	myui.Box().
		Role(myui.RoleSeparator).
		Style(
			s.Width(s.Fill),
			s.Height(1),
			s.Margin(4, 6),
			s.Background(uiBorderSubtleCol()),
		)
}

const (
	attachContextMenuWidth     float32 = 188
	attachContextMenuEstHeight float32 = 196
)

// AttachmentContextMenuState 描述附件右键/更多菜单的开关状态、窗口坐标与目标附件快照。
type AttachmentContextMenuState struct {
	Open bool
	X    float32
	Y    float32
	Msg  mail.Message
	Att  mail.Attachment
}

func newAttachmentContextMenuState() *myui.Signal[AttachmentContextMenuState] {
	return myui.NewSignalFunc(AttachmentContextMenuState{}, func(a, b AttachmentContextMenuState) bool {
		return a.Open == b.Open &&
			a.X == b.X &&
			a.Y == b.Y &&
			a.Msg.ID == b.Msg.ID &&
			a.Att.ID == b.Att.ID &&
			a.Att.Filename == b.Att.Filename
	})
}

func openAttachmentContextMenu(state *myui.Signal[AttachmentContextMenuState], x, y float32, msg mail.Message, att mail.Attachment) {
	if state == nil {
		return
	}
	state.Set(AttachmentContextMenuState{
		Open: true,
		X:    x,
		Y:    y,
		Msg:  msg,
		Att:  att,
	})
}

// AttachmentContextMenuActions 定义附件右键菜单各项业务回调。
type AttachmentContextMenuActions struct {
	OnOpen            func(msg mail.Message, att mail.Attachment)
	OnRevealInFolder  func(msg mail.Message, att mail.Attachment)
	OnCopy            func(msg mail.Message, att mail.Attachment)
	OnSaveAs          func(msg mail.Message, att mail.Attachment)
	OnSaveToDownloads func(msg mail.Message, att mail.Attachment)
}

// renderAttachmentContextMenuOverlay 渲染附件右键/更多操作菜单浮层。
func renderAttachmentContextMenuOverlay(state *myui.Signal[AttachmentContextMenuState], actions AttachmentContextMenuActions) {
	if state == nil {
		return
	}
	smartisan := isSmartisanUI()
	iconSecCol := uiTextSecondaryCol()

	winSize := myui.Current().Size()
	isOpen := myui.NewMemo(func() bool {
		return state.Get().Open
	})

	closeMenu := func() {
		cur := state.Peek()
		if !cur.Open {
			return
		}
		cur.Open = false
		state.Set(cur)
	}

	invoke := func(fn func(mail.Message, mail.Attachment)) {
		st := state.Peek()
		closeMenu()
		if fn != nil {
			fn(st.Msg, st.Att)
		}
	}

	myui.Show(isOpen, func() {
		menuPos := myui.NewMemo(func() myui.Point {
			st := state.Get()
			sz := winSize.Get()
			x, y := clampContextMenuPos(st.X, st.Y, sz.Width, sz.Height, attachContextMenuWidth, attachContextMenuEstHeight)
			return myui.Point{X: x, Y: y}
		})

		myui.Overlay(func() {
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Right(0),
				s.Bottom(0),
				s.Left(0),
				s.Background(s.Transparent),
			).OnPointer(func(ev myui.PointerEvent) {
				if ev.Kind == myui.PointerPress {
					closeMenu()
				}
			})

			myui.Column().
				Role(myui.RoleMenu).
				Label("附件操作菜单").
				Style(
					mailContextMenuPanelAttr(smartisan),
					s.Width(attachContextMenuWidth),
					s.Left(func() float32 { return menuPos.Get().X }),
					s.Top(func() float32 { return menuPos.Get().Y }),
				).
				OverlayShortcut(0, myui.KeyEscape, closeMenu).
				Children(func() {
					renderMailContextMenuItem(icoExternalLink, iconSecCol, "打开", false, nil, func() {
						invoke(actions.OnOpen)
					})
					renderMailContextMenuItem(icoFolderOpen, iconSecCol, "打开所在目录", false, nil, func() {
						invoke(actions.OnRevealInFolder)
					})
					renderMailContextMenuItem(icoCopy, iconSecCol, "复制", false, nil, func() {
						invoke(actions.OnCopy)
					})

					renderMailContextMenuDivider()

					renderMailContextMenuItem(icoDownload, iconSecCol, "保存…", false, nil, func() {
						invoke(actions.OnSaveAs)
					})
					renderMailContextMenuItem(icoFolder, iconSecCol, "保存至「下载」", false, nil, func() {
						invoke(actions.OnSaveToDownloads)
					})
				})
		})
	})
}
