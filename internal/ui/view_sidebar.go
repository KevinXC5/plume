package ui

import (
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// sidebarAccountItem 仅保留侧边栏渲染所需的稳定账号字段，隔离 LastSyncAt 等动态字段避免同步完成时触发整栏重建闪屏。
type sidebarAccountItem struct {
	id       string
	provider mail.ProviderType
	title    string
}

// sidebarFolderItem 仅保留子文件夹行渲染所需的稳定字段，避免同步时计数或元数据刷新触发折叠面板重建闪烁。
type sidebarFolderItem struct {
	accountID string
	id        string
	name      string
	role      mail.FolderRole
}

// sidebarRailWidth 定义侧边栏收起后的细图标栏宽度。
const sidebarRailWidth float32 = 52

// attachKettuTooltip 为按钮挂载带尖角指示与浅/深色自适应材质的悬浮气泡提示（Kettu 风格）。
func attachKettuTooltip(m *MailModel, anchor myui.Element, textVal any, peekText func() string, shortcut string, place myui.Placement) {
	anchor.TooltipPlacement(place)
	renderTip := func(tip myui.Element) {
		dark := m.darkMode.Peek()
		bg := s.RGBA(255, 255, 255, 0.98)
		border := s.RGBA(15, 23, 42, 0.11)
		fg := s.Hex("#1F2329")
		muted := s.Hex("#6B7280")
		shadows := []s.BoxShadow{
			{X: 0, Y: 4, Blur: 14, Color: s.RGBA(15, 23, 42, 0.12)},
			{X: 0, Y: 1, Blur: 3, Color: s.RGBA(15, 23, 42, 0.08)},
		}
		if dark {
			bg = s.RGBA(44, 46, 52, 0.96)
			border = s.RGBA(255, 255, 255, 0.14)
			fg = s.Hex("#F2F3F6")
			muted = s.Hex("#9CA3AF")
			shadows = []s.BoxShadow{
				{X: 0, Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.48)},
				{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.08), Inset: true},
			}
		}
		tip.Style(
			s.Background(s.Transparent),
			s.Padding(0),
			s.Overflow(s.Visible),
		)
		myui.Box().Style(s.Overflow(s.Visible)).Children(func() {
			myui.Row().Style(
				s.Height(28),
				s.Padding(0, 10),
				s.Gap(6),
				s.Align(s.Center),
				s.Radius(8),
				s.Background(bg),
				s.BorderWidth(1),
				s.BorderColor(border),
				s.Shadow(shadows),
			).Children(func() {
				myui.Text(peekText()).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.TextColor(fg),
					s.NoWrap(true),
				)
				if shortcut != "" {
					myui.Text(shortcut).Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.TextColor(muted),
						s.NoWrap(true),
					)
				}
			})
			switch place.Side {
			case myui.SideRight:
				// 指向正左方图标中心的精致尖角（8x8 旋转 45°，底/左边描边与气泡 1px 边框无缝衔接）
				myui.Box().Style(
					s.Position(s.Absolute),
					s.Left(-3.5),
					s.Top(10),
					s.Width(8),
					s.Height(8),
					s.Rotate(45),
					s.Background(bg),
					s.BorderWidth(0, 0, 1, 1),
					s.BorderColor(border),
				)
			case myui.SideBottom:
				// 指向正上方按钮中心的精致尖角（8x8 旋转 45°，顶/左边描边与气泡 1px 边框无缝衔接）
				myui.Box().Style(
					s.Position(s.Absolute),
					s.Left(10),
					s.Top(-3.5),
					s.Width(8),
					s.Height(8),
					s.Rotate(45),
					s.Background(bg),
					s.BorderWidth(1, 0, 0, 1),
					s.BorderColor(border),
				)
			}
		})
	}
	switch v := textVal.(type) {
	case string:
		myui.TooltipBase(anchor, v, renderTip)
	case func() string:
		myui.TooltipBase(anchor, v, renderTip)
	}
}

// renderSidebarToggle 渲染固定在窗口左上角（macOS 红绿灯右侧 / Windows 顶部最左侧）的侧边栏收起/展开按钮。
func renderSidebarToggle(m *MailModel) {
	smartisan := isSmartisanUI()
	textPri := uiTextPrimaryCol()
	textSec := uiTextSecondaryCol()
	hoverBg := colSubtleBg
	radius := float32(8)
	if smartisan {
		hoverBg = smCardHover
		radius = 7.5
	}
	shortcut := "Ctrl+\\"
	if isDarwinUI() {
		shortcut = "⌘\\"
	}
	hovered := myui.NewSignal(false)
	btn := myui.Row().Label(func() string {
		if m.sidebarCollapsed.Get() {
			return "展开侧边栏"
		}
		return "收起侧边栏"
	}).Style(
		s.Width(28), s.Height(28), s.NoShrink(true), centerBoth,
		s.Radius(radius), s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Scale(0.92)), myui.Animate(trTactile),
	).OnHover(func(in bool) {
		hovered.Set(in)
	}).OnClick(func() {
		m.ToggleSidebarCollapsed()
	}).Children(func() {
		// 分层侧栏图标：外框固定，内部竖分隔线随收起/展开状态与悬停方向真实滑移（有界弹性过渡，静置零开销）
		strokeCol := func() s.Color {
			if hovered.Get() {
				return textPri
			}
			return textSec
		}
		myui.Box().Style(
			s.Width(16),
			s.Height(13.5),
			s.Radius(3),
			s.BorderWidth(1.5),
			s.BorderColor(strokeCol),
			s.Overflow(s.Clip),
			s.Scale(func() float32 {
				if hovered.Get() {
					return 1.05
				}
				return 1
			}),
			myui.Animate(trExpandBtn),
		).Children(func() {
			// 侧栏区淡填充，随收起/展开及悬停推拉同步伸缩宽度
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Bottom(0),
				s.Left(0),
				s.Width(func() s.Length {
					collapsed := m.sidebarCollapsed.Get()
					hov := hovered.Get()
					switch {
					case collapsed && hov:
						return s.Px(5.5) // 收起态悬停：向右拉出，暗示即将展开
					case collapsed:
						return s.Px(3.0) // 收起态静置：紧凑细栏
					case hov:
						return s.Px(3.2) // 展开态悬停：向左推合，暗示即将收起
					default:
						return s.Px(5.5) // 展开态静置：标准侧栏
					}
				}),
				s.Background(func() s.Color {
					if hovered.Get() {
						return textPri.Alpha(0.16)
					}
					return s.Transparent
				}),
				s.BorderWidth(0, 1.5, 0, 0),
				s.BorderColor(strokeCol),
				myui.Animate(trExpandBtn),
			)
		})
	})
	attachKettuTooltip(
		m,
		btn,
		func() string {
			if m.sidebarCollapsed.Get() {
				return "展开侧边栏 (" + shortcut + ")"
			}
			return "收起侧边栏 (" + shortcut + ")"
		},
		func() string {
			if m.sidebarCollapsed.Peek() {
				return "展开侧边栏"
			}
			return "收起侧边栏"
		},
		shortcut,
		myui.Placement{Side: myui.SideBottom, Align: s.Start, Offset: 8},
	)
}

// renderSidebarRail 渲染侧边栏收起后的紧凑细图标栏（52px），保留写信、全局同步、核心视图、邮箱及底部入口。
func renderSidebarRail(m *MailModel) {
	smartisan := isSmartisanUI()
	textPri := uiTextPrimaryCol()
	textSec := uiTextSecondaryCol()
	accentCol := uiAccentCol()
	dividerCol := colBorderSubtle
	if smartisan {
		dividerCol = smBorder
	}
	// 细图标栏所有按钮的 Tooltip 统一向右居中弹出，避免顶部按钮遮挡 macOS 红绿灯
	railTipPlace := myui.Placement{Side: myui.SideRight, Align: s.Center, Offset: 10}

	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Align(s.Center),
		smCanvasAttr(smartisan),
	).Children(func() {
		// 右缘 1px 极淡竖线仅从顶栏下方（51px）开始绘制，保证顶部 0..51px 与收起态融体列表浑然一体
		myui.Box().Style(
			s.Position(s.Absolute),
			s.Top(51),
			s.Bottom(10),
			s.Right(0),
			s.Width(1),
			s.Background(dividerCol),
		)

		// 顶部 51px：macOS 避让红绿灯，Windows/Linux 留空给左上角固定侧边栏切换按钮居中落位
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(51),
			s.NoShrink(true),
			centerBoth,
		).DragWindow()

		// 顶部高频动作区：写邮件 + 全局同步
		composeFg := primaryBtnTextColor(smartisan)
		var composeSurface s.Attr
		if smartisan {
			composeSurface = s.Of(
				smPrimaryButtonAttr(true, "accent", 8, true),
				myui.Animate(trTactile),
			)
		} else {
			composeSurface = s.Of(
				s.Radius(9),
				s.Background(colArcPrimaryBg),
				s.BorderWidth(1),
				s.BorderColor(colArcPrimaryBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
				s.Hover(s.Background(colArcPrimaryHover), s.Scale(1.04)),
				s.Pressed(s.Scale(0.93)),
				myui.Animate(trTactile),
			)
		}
		refreshIsConfirm := myui.NewMemo(func() bool {
			return m.sidebarConfirmID.Get() == "refresh"
		})
		var syncSurface s.Attr
		if smartisan {
			syncIdle := smButtonAttr(true, 8, false)
			syncConfirm := s.Of(
				s.Radius(8),
				s.Background(colArcSuccessBg),
				s.BorderWidth(1),
				s.BorderColor(colArcSuccessBorder),
			)
			syncSurface = s.Of(
				s.Dynamic(func() s.Attr {
					if refreshIsConfirm.Get() {
						return syncConfirm
					}
					return syncIdle
				}),
				s.Pressed(s.Scale(0.93)),
				myui.Animate(trTactile),
			)
		} else {
			syncSurface = s.Of(
				s.Radius(9),
				s.Background(func() s.Color {
					if refreshIsConfirm.Get() {
						return colArcSuccessBg
					}
					return s.Transparent
				}),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if refreshIsConfirm.Get() {
						return colArcSuccessBorder
					}
					return s.Transparent
				}),
				s.Hover(s.Background(colNavHover)),
				s.Pressed(s.Scale(0.93)),
				myui.Animate(trTactile),
			)
		}

		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(2, 0, 8, 0),
			s.Gap(6),
			s.Align(s.Center),
			s.NoShrink(true),
		).Children(func() {
			composeHovered := myui.NewSignal(false)
			composeBtn := myui.Row().Label("写邮件").Style(
				s.Width(32), s.Height(32), centerBoth, s.Cursor(s.CursorPointer),
				s.Hover(s.Y(-1)), composeSurface,
			).OnHover(func(in bool) {
				composeHovered.Set(in)
			}).OnClick(func() {
				m.OpenCompose("", "", "")
			}).Children(func() {
				// 分层写邮件图标：方框固定，悬停时铅笔独立抬笔运笔
				myui.Box().Style(s.Width(14), s.Height(14), s.Overflow(s.Visible)).Children(func() {
					myui.Icon(icoComposeBox).Style(
						s.Position(s.Absolute), s.Top(0), s.Left(0),
						s.Width(14), s.Height(14), s.TextColor(composeFg),
					)
					myui.Icon(icoComposePen).Style(
						s.Position(s.Absolute), s.Top(0), s.Left(0),
						s.Width(14), s.Height(14), s.TextColor(composeFg),
						s.X(func() float32 {
							if composeHovered.Get() {
								return 1.6
							}
							return 0
						}),
						s.Y(func() float32 {
							if composeHovered.Get() {
								return -1.8
							}
							return 0
						}),
						s.Rotate(func() float32 {
							if composeHovered.Get() {
								return -10
							}
							return 0
						}),
						myui.Animate(trExpandBtn),
					)
				})
			})
			composeShortcut := "Ctrl+N"
			if isDarwinUI() {
				composeShortcut = "⌘N"
			}
			attachKettuTooltip(m, composeBtn, "写邮件", func() string { return "写邮件" }, composeShortcut, railTipPlace)

			syncHovered := myui.NewSignal(false)
			syncBtn := myui.Row().Label("同步").Style(
				s.Width(32), s.Height(32), centerBoth, s.Cursor(s.CursorPointer),
				s.Hover(s.Y(-0.5)), syncSurface,
			).OnHover(func(in bool) {
				syncHovered.Set(in)
			}).OnClick(func() {
				m.RefreshInbox()
			}).Children(func() {
				myui.Icon(func() *myui.SVG {
					if refreshIsConfirm.Get() {
						return icoCheck
					}
					return icoRefresh
				}).Style(
					s.Width(14.5), s.Height(14.5),
					s.TextColor(func() s.Color {
						if refreshIsConfirm.Get() {
							return colArcSuccessIcon
						}
						if m.syncing.Get() {
							return accentCol
						}
						if syncHovered.Get() {
							return textPri
						}
						return textSec
					}),
					s.Rotate(func() float32 {
						deg := m.refreshAngle.Get()
						if syncHovered.Get() && !refreshIsConfirm.Get() {
							deg += 180
						}
						return deg
					}),
					myui.Animate(trSpin),
				)
			})
			syncShortcut := "Ctrl+R"
			if isDarwinUI() {
				syncShortcut = "⌘R"
			}
			attachKettuTooltip(m, syncBtn, "同步全部邮箱", func() string { return "同步全部邮箱" }, syncShortcut, railTipPlace)
		})

		myui.Box().Style(s.Width(24), s.Height(1), s.Background(dividerCol), s.NoShrink(true))

		// 中部可滚动图标导航区：系统视图 + 已添加邮箱图标
		myui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(8, 0, 10, 0),
				s.Gap(4),
				s.Align(s.Center),
			).Children(func() {
				railActiveSurface := func(isActive *myui.Memo[bool]) s.Attr {
					if smartisan {
						itemActive := s.Of(
							s.Radius(8),
							myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
							s.BorderWidth(1),
							s.BorderColor(smInputBorder),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
								s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
							),
						)
						itemIdle := s.Of(s.Radius(8), s.Background(s.Transparent), s.Hover(s.Background(smCardHover)))
						return s.Of(
							s.Dynamic(func() s.Attr {
								if isActive.Get() {
									return itemActive
								}
								return itemIdle
							}),
							s.Pressed(s.Scale(0.93)),
							myui.Animate(trTactile),
						)
					}
					return s.Of(
						s.Radius(8),
						s.Background(func() s.Color {
							if isActive.Get() {
								return colNavSelected
							}
							return s.Transparent
						}),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if isActive.Get() {
								return colBorder
							}
							return s.Transparent
						}),
						s.Hover(s.Background(colNavHover)),
						s.Pressed(s.Scale(0.93)),
						myui.Animate(trTactile),
					)
				}

				// 分层复合动态图标：每个视图拆分为底座与可动零件，悬停时仅内部结构按物理语义运动
				renderLayeredQuickIcon := func(view QuickViewID, fallback *myui.SVG, hovered *myui.Signal[bool], colFn func() s.Color) {
					const sz float32 = 16
					baseLayer := func(svg *myui.SVG) {
						myui.Icon(svg).Style(
							s.Position(s.Absolute), s.Top(0), s.Left(0),
							s.Width(sz), s.Height(sz), s.TextColor(colFn),
						)
					}
					myui.Box().Style(s.Width(sz), s.Height(sz), s.Overflow(s.Visible)).Children(func() {
						switch view {
						case ViewAllInbox:
							// 托盘底座不动，凹槽轻弹 + 上方小箭头落入收件箱
							baseLayer(icoInboxTray)
							myui.Icon(icoInboxSlot).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Y(func() float32 {
									if hovered.Get() {
										return 1.0
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
							myui.Icon(icoInboxDrop).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Opacity(func() float32 {
									if hovered.Get() {
										return 1
									}
									return 0
								}),
								s.Y(func() float32 {
									if hovered.Get() {
										return 0
									}
									return -4
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewAllUnread:
							// 信封外框不动，顶部折盖向上掀开
							baseLayer(icoMailBody)
							myui.Icon(icoMailFlap).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Y(func() float32 {
									if hovered.Get() {
										return -2.4
									}
									return 0
								}),
								s.Scale(func() float32 {
									if hovered.Get() {
										return 0.94
									}
									return 1
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewFlagged:
							// 旗杆垂直固定，旗面迎风向右上方飘展
							baseLayer(icoFlagPole)
							myui.Icon(icoFlagCloth).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.X(func() float32 {
									if hovered.Get() {
										return 1.4
									}
									return 0
								}),
								s.Y(func() float32 {
									if hovered.Get() {
										return -1.2
									}
									return 0
								}),
								s.Rotate(func() float32 {
									if hovered.Get() {
										return -8
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewSnoozed:
							// 时钟表盘圆环不动，内部指针顺时针实转 90°
							baseLayer(icoClockRing)
							myui.Icon(icoClockHands).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Rotate(func() float32 {
									if hovered.Get() {
										return 90
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewSent:
							// 纸飞机向右上起飞，尾部浮现双气流尾迹
							myui.Icon(icoSendTrail).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Opacity(func() float32 {
									if hovered.Get() {
										return 0.85
									}
									return 0
								}),
								s.X(func() float32 {
									if hovered.Get() {
										return 0
									}
									return -2
								}),
								s.Y(func() float32 {
									if hovered.Get() {
										return 0
									}
									return 2
								}),
								myui.Animate(trExpandBtn),
							)
							myui.Icon(icoSend).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.X(func() float32 {
									if hovered.Get() {
										return 2.2
									}
									return 0
								}),
								s.Y(func() float32 {
									if hovered.Get() {
										return -2.2
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewDrafts:
							// 纸张外框不动，纸内文字行轻快右展书写
							baseLayer(icoDraftSheet)
							myui.Icon(icoDraftLines).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.X(func() float32 {
									if hovered.Get() {
										return 1.2
									}
									return 0
								}),
								s.Y(func() float32 {
									if hovered.Get() {
										return -0.8
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewArchive:
							// 归档箱体不动，顶部箱盖向上掀开
							baseLayer(icoArchiveBody)
							myui.Icon(icoArchiveLid).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Y(func() float32 {
									if hovered.Get() {
										return -2.8
									}
									return 0
								}),
								s.Rotate(func() float32 {
									if hovered.Get() {
										return -6
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
						case ViewTrash:
							// 垃圾桶桶身不动，桶盖向左上斜掀打开
							baseLayer(icoTrashBody)
							myui.Icon(icoTrashLid).Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0),
								s.Width(sz), s.Height(sz), s.TextColor(colFn),
								s.Y(func() float32 {
									if hovered.Get() {
										return -2.8
									}
									return 0
								}),
								s.Rotate(func() float32 {
									if hovered.Get() {
										return -16
									}
									return 0
								}),
								myui.Animate(trExpandBtn),
							)
						default:
							baseLayer(fallback)
						}
					})
				}

				renderRailQuickBtn := func(view QuickViewID, title string, icon *myui.SVG, badge *myui.Memo[int], showDot bool) {
					isActive := myui.NewMemo(func() bool {
						return m.activeScope.Get() == ScopeQuick && m.activeView.Get() == view
					})
					itemSurface := railActiveSurface(isActive)
					hovered := myui.NewSignal(false)
					colFn := func() s.Color {
						if isActive.Get() {
							if smartisan {
								return smAccent
							}
							return textPri
						}
						if hovered.Get() {
							return textPri
						}
						return textSec
					}
					quickBtn := myui.Row().Label(title).Style(
						s.Width(34), s.Height(34), centerBoth, s.Cursor(s.CursorPointer), itemSurface,
					).OnHover(func(in bool) {
						hovered.Set(in)
					}).OnClick(func() {
						m.SelectQuickView(view)
					}).Children(func() {
						renderLayeredQuickIcon(view, icon, hovered, colFn)
						if showDot && badge != nil {
							myui.Show(func() bool { return badge.Get() > 0 }, func() {
								myui.Box().Style(
									s.Position(s.Absolute),
									s.Top(5),
									s.Right(5),
									s.Width(6),
									s.Height(6),
									s.Radius(3),
									s.Background(accentCol),
								)
							})
						}
					})
					attachKettuTooltip(
						m,
						quickBtn,
						func() string {
							if badge != nil {
								if n := badge.Get(); n > 0 {
									return title + " (" + strconv.Itoa(n) + ")"
								}
							}
							return title
						},
						func() string {
							if badge != nil {
								if n := badge.Peek(); n > 0 {
									return title + " · " + strconv.Itoa(n)
								}
							}
							return title
						},
						"",
						railTipPlace,
					)
				}

				renderRailQuickBtn(ViewAllInbox, "所有收件箱", icoInbox, m.inboxCount, true)
				renderRailQuickBtn(ViewAllUnread, "所有未读", icoMail, m.unreadCount, true)
				renderRailQuickBtn(ViewFlagged, "红旗邮件", icoFlag, m.flaggedCount, false)
				renderRailQuickBtn(ViewSnoozed, "稍后处理", icoClock, m.snoozedCount, false)
				renderRailQuickBtn(ViewSent, "已发送", icoSend, nil, false)
				renderRailQuickBtn(ViewDrafts, "草稿箱", icoDraft, m.draftsCount, false)
				renderRailQuickBtn(ViewArchive, "归档", icoArchive, nil, false)
				renderRailQuickBtn(ViewTrash, "已删除", icoTrash, nil, false)

				// 已连接邮箱图标入口（点击快速切换至对应邮箱收件箱）
				railAccts := myui.NewMemoFunc(func() []sidebarAccountItem {
					accts := m.accounts.Get()
					out := make([]sidebarAccountItem, 0, len(accts))
					for _, a := range accts {
						out = append(out, sidebarAccountItem{
							id:       a.ID,
							provider: a.Provider,
							title:    accountSidebarTitle(a),
						})
					}
					return out
				}, slices.Equal)

				myui.Show(func() bool { return len(railAccts.Get()) > 0 }, func() {
					myui.Box().Style(s.Width(24), s.Height(1), s.Margin(4, 0, 4, 0), s.Background(dividerCol), s.NoShrink(true))
				})

				// 已连接邮箱图标入口：左键单击直达该邮箱收件箱，悬停（220ms 防误触）在右侧浮出全部子文件夹菜单
				railCtx := myui.Current()
				var activeRailMenu *myui.Signal[bool]
				var openTimer, closeTimer func()
				cancelRailTimers := func() {
					if openTimer != nil {
						openTimer()
						openTimer = nil
					}
					if closeTimer != nil {
						closeTimer()
						closeTimer = nil
					}
				}
				myui.OnCleanup(cancelRailTimers)

				myui.For(railAccts, func(a sidebarAccountItem) string { return a.id }, func(acct sidebarAccountItem) {
					acctID := acct.id
					title := acct.title
					provider := acct.provider
					if provider == mail.ProviderDemo {
						switch acctID {
						case "demo-personal":
							provider = mail.Provider163
						case "demo-icloud":
							provider = mail.ProviderICloud
						}
					}
					isAcctActive := myui.NewMemo(func() bool {
						return m.activeScope.Get() == ScopeAccountFolder && m.activeAccountID.Get() == acctID
					})
					acctUnread := myui.NewMemo(func() int {
						return m.sidebarBadges.Get().acctUnread[acctID]
					})
					acctSurface := railActiveSurface(isAcctActive)
					acctMenuOpen := myui.NewSignal(false)

					openThisMenu := func() {
						if activeRailMenu != nil && activeRailMenu != acctMenuOpen {
							activeRailMenu.Set(false)
						}
						activeRailMenu = acctMenuOpen
						acctMenuOpen.Set(true)
					}
					scheduleCloseMenu := func() {
						if closeTimer != nil {
							closeTimer()
							closeTimer = nil
						}
						closeTimer = railCtx.After(200*time.Millisecond, func() {
							closeTimer = nil
							acctMenuOpen.Set(false)
							if activeRailMenu == acctMenuOpen {
								activeRailMenu = nil
							}
						})
					}

					acctHovered := myui.NewSignal(false)
					acctAnchor := myui.Row().Label("邮箱：" + title).Style(
						s.Width(34), s.Height(34), centerBoth, s.Cursor(s.CursorPointer), acctSurface,
					).OnHover(func(in bool) {
						acctHovered.Set(in)
						if in {
							cancelRailTimers()
							// 已有其他邮箱浮层展开时立即无缝切换，首次悬停延迟 220ms 防止鼠标路过误弹
							if activeRailMenu != nil && activeRailMenu.Peek() {
								openThisMenu()
								return
							}
							openTimer = railCtx.After(220*time.Millisecond, func() {
								openTimer = nil
								openThisMenu()
							})
							return
						}
						if openTimer != nil {
							openTimer()
							openTimer = nil
						}
						if acctMenuOpen.Peek() {
							scheduleCloseMenu()
						}
					}).OnPointer(func(ev myui.PointerEvent) {
						if isContextMenuTrigger(ev) {
							cancelRailTimers()
							acctMenuOpen.Set(false)
							openSidebarAccountMenu(m.sidebarMenu, ev, acctID)
						}
					}).OnClick(func() {
						cancelRailTimers()
						acctMenuOpen.Set(false)
						if activeRailMenu == acctMenuOpen {
							activeRailMenu = nil
						}
						m.SelectAccountFolder(acctID, "INBOX", "收件箱", mail.RoleInbox)
					}).Children(func() {
						myui.Box().Style(
							centerBoth,
							s.Y(func() float32 {
								if acctHovered.Get() {
									return -1.5
								}
								return 0
							}),
							s.Rotate(func() float32 {
								if acctHovered.Get() {
									return -5
								}
								return 0
							}),
							s.Scale(func() float32 {
								if acctHovered.Get() {
									return 1.10
								}
								return 1
							}),
							myui.Animate(trExpandBtn),
						).Children(func() {
							renderProviderBadge(provider, 18)
						})
						myui.Show(func() bool { return acctUnread.Get() > 0 }, func() {
							myui.Box().Style(
								s.Position(s.Absolute),
								s.Top(4),
								s.Right(4),
								s.Width(6),
								s.Height(6),
								s.Radius(3),
								s.Background(accentCol),
							)
						})
					})

					myui.Popover(acctAnchor, acctMenuOpen, func(panel myui.Element) {
						styleArcPopover(panel, 212)
						panel.OnHover(func(in bool) {
							if in {
								if closeTimer != nil {
									closeTimer()
									closeTimer = nil
								}
								return
							}
							scheduleCloseMenu()
						})
						// 顶部账号标题与邮箱地址
						acctEmail := ""
						for _, a := range m.accounts.Peek() {
							if a.ID == acctID {
								acctEmail = a.Email
								break
							}
						}
						myui.Row().Style(
							s.Width(s.Fill),
							s.Padding(6, 10, 7, 10),
							s.Gap(8),
							s.Align(s.Center),
							s.BorderWidth(0, 0, 1, 0),
							s.BorderColor(dividerCol),
						).Children(func() {
							renderProviderBadge(provider, 16)
							myui.Column().Style(s.MinWidth(0), s.Grow(1), s.Gap(1)).Children(func() {
								myui.Text(title).Style(
									s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(textPri), s.SingleLine(true),
								)
								if acctEmail != "" && acctEmail != title {
									myui.Text(acctEmail).Style(
										s.FontSize(11), s.TextColor(uiTextMutedCol()), s.SingleLine(true),
									)
								}
							})
						})

						// 该账号全部文件夹（含自定义子文件夹，支持多文件夹滚动；Popover 每次打开重新构建，使用 Peek 避免 Untracked 信号读取）
						folders := applyFolderOrder(m.foldersByAcct.Peek()[acctID], m.folderOrders.Peek()[acctID])
						if len(folders) == 0 {
							folders = []mail.Folder{
								{AccountID: acctID, ID: "INBOX", Name: "收件箱", Role: mail.RoleInbox},
								{AccountID: acctID, ID: "STARRED", Name: "红旗邮件", Role: mail.RoleStarred},
								{AccountID: acctID, ID: "SENT", Name: "已发送", Role: mail.RoleSent},
								{AccountID: acctID, ID: "DRAFT", Name: "草稿箱", Role: mail.RoleDrafts},
								{AccountID: acctID, ID: "TRASH", Name: "已删除", Role: mail.RoleTrash},
							}
						}
						itemHover := colNavHover
						if smartisan {
							itemHover = smCardHover
						}
						myui.ScrollView().Style(
							s.Width(s.Fill),
							s.MaxHeight(340),
						).Children(func() {
							myui.Column().Style(s.Width(s.Fill), s.Padding(4, 4), s.Gap(1)).Children(func() {
								for _, f := range folders {
									fID := f.ID
									fName := f.Name
									fRole := f.Role
									fIcon := folderIcon(fRole)
									isCur := m.activeScope.Peek() == ScopeAccountFolder &&
										m.activeAccountID.Peek() == acctID &&
										m.activeFolderID.Peek() == fID
									unread := 0
									if folderShowsUnreadBadge(fRole) {
										unread = m.sidebarBadges.Peek().folderUnread[acctFolderKey{acctID: acctID, folderID: fID}]
									}
									rowBg := s.Transparent
									fg := textSec
									if isCur {
										rowBg = colNavSelected
										if smartisan {
											rowBg = smCardSelected
										}
										fg = textPri
									}
									myui.Row().Label(title + "：" + fName).Style(
										s.Width(s.Fill),
										s.Height(30),
										s.Padding(0, 8),
										s.Radius(7),
										s.Align(s.Center),
										s.Justify(s.SpaceBetween),
										s.Gap(8),
										s.Background(rowBg),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(itemHover)),
									).OnClick(func() {
										cancelRailTimers()
										acctMenuOpen.Set(false)
										if activeRailMenu == acctMenuOpen {
											activeRailMenu = nil
										}
										m.SelectAccountFolder(acctID, fID, fName, fRole)
									}).Children(func() {
										myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
											myui.Icon(fIcon).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(fg))
											myui.Text(fName).Style(
												s.FontSize(12.5),
												s.FontWeight(func() s.Weight {
													if isCur {
														return s.Medium
													}
													return s.Regular
												}()),
												s.TextColor(fg),
												s.SingleLine(true),
											)
										})
										if unread > 0 {
											myui.Text(strconv.Itoa(unread)).Style(
												s.FontSize(11),
												s.FontWeight(s.Medium),
												s.FontFeatures("tnum"),
												s.NoShrink(true),
												s.TextColor(uiTextMutedCol()),
											)
										}
									})
								}
							})
						})
					}, myui.Placement{
						Side:       myui.SideRight,
						Align:      s.Start,
						Offset:     8,
						EdgeMargin: 10,
					})
				})
			})
		})

		// 底部固定入口：联系人 + 设置（保留更新状态小点）
		hasUpdateBadge := myui.NewMemo(func() bool {
			return m.updateInstalledSig.Get() || m.updateDownloadingSig.Get() || m.updateAvailableSig.Get() != ""
		})
		hoverBg := colNavHover
		if smartisan {
			hoverBg = smCardHover
		}
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(8, 0, 10, 0),
			s.Gap(4),
			s.Align(s.Center),
			s.NoShrink(true),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(dividerCol),
		).Children(func() {
			contactsHovered := myui.NewSignal(false)
			contactsBtn := myui.Row().Label("联系人").Style(
				s.Width(34), s.Height(34), s.Radius(8), centerBoth,
				s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Scale(0.93)), myui.Animate(trTactile),
			).OnHover(func(in bool) {
				contactsHovered.Set(in)
			}).OnClick(func() {
				m.OpenContactsDialog()
			}).Children(func() {
				// 分层联系人图标：主人物轻浮，右侧副人物独立滑出探身
				contactsCol := func() s.Color {
					if contactsHovered.Get() {
						return textPri
					}
					return textSec
				}
				myui.Box().Style(s.Width(16), s.Height(16), s.Overflow(s.Visible)).Children(func() {
					myui.Icon(icoContactsPrimary).Style(
						s.Position(s.Absolute), s.Top(0), s.Left(0),
						s.Width(16), s.Height(16), s.TextColor(contactsCol),
						s.Y(func() float32 {
							if contactsHovered.Get() {
								return -0.8
							}
							return 0
						}),
						myui.Animate(trExpandBtn),
					)
					myui.Icon(icoContactsSecond).Style(
						s.Position(s.Absolute), s.Top(0), s.Left(0),
						s.Width(16), s.Height(16), s.TextColor(contactsCol),
						s.X(func() float32 {
							if contactsHovered.Get() {
								return 1.8
							}
							return 0
						}),
						s.Y(func() float32 {
							if contactsHovered.Get() {
								return -0.8
							}
							return 0
						}),
						myui.Animate(trExpandBtn),
					)
				})
			})
			attachKettuTooltip(m, contactsBtn, "联系人", func() string { return "联系人" }, "", railTipPlace)

			settingsHovered := myui.NewSignal(false)
			settingsBtn := myui.Row().Label("设置").Style(
				s.Width(34), s.Height(34), s.Radius(8), centerBoth,
				s.Cursor(s.CursorPointer), s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Scale(0.93)), myui.Animate(trTactile),
			).OnHover(func(in bool) {
				settingsHovered.Set(in)
			}).OnClick(func() {
				if hasUpdateBadge.Peek() {
					m.settingsTab.Set("about")
				}
				m.settingsOpen.Set(true)
			}).Children(func() {
				myui.Icon(icoSettings).Style(
					s.Width(16), s.Height(16),
					s.TextColor(func() s.Color {
						if settingsHovered.Get() {
							return textPri
						}
						return textSec
					}),
					s.Rotate(func() float32 {
						if settingsHovered.Get() {
							return 90
						}
						return 0
					}),
					myui.Animate(trExpandBtn),
				)
				myui.Show(hasUpdateBadge, func() {
					myui.Box().Style(
						s.Position(s.Absolute),
						s.Top(6),
						s.Right(6),
						s.Width(6),
						s.Height(6),
						s.Radius(3),
						s.Background(func() s.Color {
							if m.updateInstalledSig.Get() {
								return colAccentGreen
							}
							return colArcControlOn
						}),
					)
				})
			})
			settingsShortcut := "Ctrl+,"
			if isDarwinUI() {
				settingsShortcut = "⌘,"
			}
			attachKettuTooltip(m, settingsBtn, "设置", func() string { return "设置" }, settingsShortcut, railTipPlace)
		})
	})
}

func renderSidebar(m *MailModel) {
	smartisan := isSmartisanUI()
	textPri := uiTextPrimaryCol()
	textSec := uiTextSecondaryCol()

	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		smCanvasAttr(smartisan),
	).Children(func() {
		// 顶部标题栏操作区（高 51px，与中栏/右栏顶栏视觉齐平）：
		// - macOS：左侧避让红绿灯（76px），中间保留窗口拖拽区，右侧放置高对比「写邮件」胶囊 + 同源「同步」展开胶囊；
		// - Windows/Linux：左侧保留轻量 Plume 标识，右侧对齐放置同样两个高频操作按钮。
		composeHovered := myui.NewSignal(false)
		refreshHovered := myui.NewSignal("")
		refreshExpanded := myui.NewMemo(func() bool {
			return refreshHovered.Get() == "refresh" || m.sidebarConfirmID.Get() == "refresh"
		})
		barReader := myui.Current().TitleBar()
		showComposeLabel := myui.NewMemo(func() bool {
			w := m.sidebarWidth.Get()
			if isDarwinUI() {
				// 左侧动态预留红绿灯 + 固定侧栏切换按钮安全区；窄栏或刷新胶囊展开时，写邮件胶囊丝滑收缩为正圆图标避免碰撞
				padLeft := darwinSidebarTopPadLeft(m, barReader.Get())
				if refreshExpanded.Get() && w < padLeft+164 {
					return false
				}
				return w >= padLeft+120 || composeHovered.Get()
			}
			if refreshExpanded.Get() && w < 292 {
				return false
			}
			return w >= 242 || composeHovered.Get()
		})

		renderTopActions := func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				// 顶部「写邮件」主按钮（30px 高，窄栏自动收起为 30x30 图标键）：
				// 拟物风使用 8px 精工倒角工业蓝立体主按键 + 纯白图标与文字；简约风保持原黑/白单色胶囊。
				composeFg := primaryBtnTextColor(smartisan)
				var composeSurface s.Attr
				if smartisan {
					composeSurface = s.Of(
						smPrimaryButtonAttr(true, "accent", 8, true),
						myui.Animate(trExpandBtn),
					)
				} else {
					composeSurface = s.Of(
						s.Radius(999),
						s.Background(func() s.Color {
							if composeHovered.Get() {
								return colArcPrimaryHover
							}
							return colArcPrimaryBg
						}),
						s.BorderWidth(1),
						s.BorderColor(colArcPrimaryBorder),
						s.Shadow(func() s.BoxShadow {
							if composeHovered.Get() {
								return s.BoxShadow{X: 0, Y: 3, Blur: 10, Color: colPopShadow}
							}
							return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
						}),
						s.Hover(s.Scale(1.035), s.Y(-0.5)),
						s.Pressed(s.Scale(0.93), s.Y(0.5)),
						myui.Animate(trExpandBtn),
					)
				}
				myui.Row().Label("写邮件").Style(
					s.Height(30),
					s.Width(func() s.Length {
						if showComposeLabel.Get() {
							return s.Px(73)
						}
						return s.Px(30)
					}),
					s.Padding(0, 7),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Overflow(s.Clip),
					s.Cursor(s.CursorPointer),
					composeSurface,
				).OnHover(func(in bool) {
					composeHovered.Set(in)
				}).OnClick(func() {
					m.OpenCompose("", "", "")
				}).Children(func() {
					myui.Row().Style(s.Width(14), s.Height(14), centerBoth, s.NoShrink(true)).Children(func() {
						myui.Icon(icoCompose).Style(
							s.Width(13),
							s.Height(13),
							s.TextColor(composeFg),
							s.Rotate(func() float32 {
								if composeHovered.Get() {
									return -8
								}
								return 0
							}),
							s.Scale(func() float32 {
								if composeHovered.Get() {
									return 1.08
								}
								return 1
							}),
							myui.Animate(trExpandBtn),
						)
					})
					myui.Box().Style(
						s.Padding(0, 0, 0, 5),
						s.NoShrink(true),
						s.Opacity(func() float32 {
							if showComposeLabel.Get() {
								return 1
							}
							return 0
						}),
						s.X(func() float32 {
							if showComposeLabel.Get() {
								return 0
							}
							return -3
						}),
						myui.Animate(trExpandBtn),
					).Children(func() {
						myui.Text("写邮件").Style(
							s.FontSize(12),
							s.FontWeight(s.Semibold),
							s.TextColor(composeFg),
							s.SingleLine(true),
							s.NoShrink(true),
						)
					})
				})

				// 顶部可展开「同步」按钮（30px 高与左侧写邮件完全齐平；悬停平滑展宽浮现「同步」，点击有界 360° 旋转，完成后原地绿色勾选「已同步」）：
				// 拟物风使用 8px 实体微凸物理键帽与翡翠绿浮雕确认铭牌；简约风保持原圆角胶囊。
				refreshIsConfirm := myui.NewMemo(func() bool {
					return m.sidebarConfirmID.Get() == "refresh"
				})
				var refreshSurface s.Attr
				if smartisan {
					smRefreshIdle := smButtonAttr(true, 8, false)
					smRefreshHover := s.Of(
						s.Radius(8),
						myui.GradientFill(myui.LinearGradient{From: smBtnHoverFrom, To: smBtnHoverTo, Angle: 180}),
						s.BorderWidth(1),
						s.BorderColor(smInputBorder),
						s.Shadow(
							s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: smCardShadow},
							s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
						),
					)
					smRefreshConfirm := s.Of(
						s.Radius(8),
						s.Background(colArcSuccessBg),
						s.BorderWidth(1),
						s.BorderColor(colArcSuccessBorder),
						s.Shadow(
							s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
							s.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Color: smCardShadow},
						),
					)
					refreshSurface = s.Of(
						s.Dynamic(func() s.Attr {
							if refreshIsConfirm.Get() {
								return smRefreshConfirm
							}
							if refreshExpanded.Get() {
								return smRefreshHover
							}
							return smRefreshIdle
						}),
						s.Pressed(
							s.Background(smPressBg),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smPressTopShd, Inset: true},
								s.BoxShadow{X: 0, Y: -1, Blur: 0, Color: smPressBotHi, Inset: true},
							),
							s.Y(0.5),
						),
						myui.Animate(trExpandBtn),
					)
				} else {
					refreshSurface = s.Of(
						s.Radius(999),
						s.Background(func() s.Color {
							if refreshIsConfirm.Get() {
								return colArcSuccessBg
							}
							if refreshExpanded.Get() {
								return colExpandPillBg
							}
							return colSecBtnBg
						}),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if refreshIsConfirm.Get() {
								return colArcSuccessBorder
							}
							if refreshExpanded.Get() {
								return colExpandPillBorder
							}
							return colBorder
						}),
						s.Shadow(func() s.BoxShadow {
							if refreshIsConfirm.Get() {
								return s.BoxShadow{}
							}
							if refreshExpanded.Get() {
								return s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}
							}
							return s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}
						}),
						s.Hover(s.Y(-0.5)),
						s.Pressed(s.Scale(0.93), s.Y(0.5)),
						myui.Animate(trExpandBtn),
					)
				}
				myui.Row().Label("同步").Style(
					s.Height(30),
					s.Width(func() s.Length {
						if refreshIsConfirm.Get() {
							return s.Px(75)
						}
						if refreshExpanded.Get() {
							return s.Px(63)
						}
						return s.Px(30)
					}),
					s.Padding(0, 7),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Overflow(s.Clip),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					refreshSurface,
				).OnHover(func(in bool) {
					if in {
						refreshHovered.Set("refresh")
					} else if refreshHovered.Peek() == "refresh" {
						refreshHovered.Set("")
					}
				}).OnClick(func() {
					m.RefreshInbox()
				}).Children(func() {
					myui.Row().Style(s.Width(14), s.Height(14), centerBoth, s.NoShrink(true)).Children(func() {
						myui.Icon(func() *myui.SVG {
							if refreshIsConfirm.Get() {
								return icoCheck
							}
							return icoRefresh
						}).Style(
							s.Width(13.5),
							s.Height(13.5),
							s.TextColor(func() s.Color {
								if refreshIsConfirm.Get() {
									return colArcSuccessIcon
								}
								if m.syncing.Get() {
									if smartisan {
										return smAccent
									}
									return colAccentIndigo
								}
								if refreshExpanded.Get() {
									return textPri
								}
								return textSec
							}),
							s.Rotate(m.refreshAngle),
							myui.Animate(trSpin),
						)
					})
					myui.Box().Style(
						s.Padding(0, 0, 0, 5),
						s.NoShrink(true),
						s.Opacity(func() float32 {
							if refreshExpanded.Get() {
								return 1
							}
							return 0
						}),
						s.X(func() float32 {
							if refreshExpanded.Get() {
								return 0
							}
							return -3
						}),
						myui.Animate(trExpandBtn),
					).Children(func() {
						myui.Text(func() string {
							if refreshIsConfirm.Get() {
								return "已同步"
							}
							return "同步"
						}).Style(
							s.FontSize(12),
							s.FontWeight(s.Medium),
							s.SingleLine(true),
							s.NoShrink(true),
							s.TextColor(func() s.Color {
								if refreshIsConfirm.Get() {
									return colArcSuccessFg
								}
								return textPri
							}),
						)
					})
				})
			})
		}

		if isDarwinUI() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(51),
				s.Padding(func() s.Edges {
					return s.Pad(0, 10, 0, darwinSidebarTopPadLeft(m, barReader.Get()))
				}),
				s.Align(s.Center),
				s.Justify(s.End),
			).DragWindow().Children(func() {
				myui.Box().Style(s.Grow(1), s.Height(s.Fill))
				renderTopActions()
			})
		} else {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(51),
				s.Padding(7, 12, 0, 46),
				s.Gap(8),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
			).DragWindow().Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
					renderPlumeAppLogo(m.darkMode, 20)
					myui.Text("Plume").Style(
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.TextColor(uiTextPrimaryCol()),
						s.SingleLine(true),
					)
				})
				renderTopActions()
			})
		}

		// 中部可滚动导航区（顶部与中栏「搜索邮件」输入框像素级水平齐平）
		myui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(2, 10, 14, 10),
				s.Gap(2),
			).Children(func() {
				renderSidebarQuickItem(m, ViewAllInbox, "所有收件箱", icoInbox, uiTextPrimaryCol(), m.inboxCount, true)
				renderSidebarQuickItem(m, ViewAllUnread, "所有未读", icoMail, uiTextSecondaryCol(), m.unreadCount, false)
				renderSidebarQuickItem(m, ViewFlagged, "红旗邮件", icoFlag, uiTextSecondaryCol(), m.flaggedCount, false)
				renderSidebarQuickItem(m, ViewSnoozed, "稍后处理", icoClock, uiTextSecondaryCol(), m.snoozedCount, false)
				renderSidebarQuickItem(m, ViewSent, "已发送", icoSend, uiTextSecondaryCol(), nil, false)
				renderSidebarQuickItem(m, ViewDrafts, "草稿箱", icoDraft, uiTextSecondaryCol(), m.draftsCount, false)
				renderSidebarQuickItem(m, ViewArchive, "归档", icoArchive, uiTextSecondaryCol(), nil, false)
				renderSidebarQuickItem(m, ViewTrash, "已删除", icoTrash, uiTextSecondaryCol(), nil, false)

				// 邮箱分组标题 + 紧凑可展开胶囊操作（+ 添加 / 滑块 管理）
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(14, 4, 6, 8),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					myui.Text("邮箱").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(uiTextMutedCol()))
					renderArcCompactExpandingButtonGroup(nil, nil, []ArcExpandingAction{
						{
							ID:    "add-account",
							Icon:  icoPlus,
							Label: "添加",
							OnClick: func() {
								m.StartAddAccount(mail.ProviderGmail)
								m.manageAccountsOpen.Set(true)
							},
						},
						{
							ID:    "manage-account",
							Icon:  icoSliders,
							Label: "管理",
							OnClick: func() {
								m.OpenManageAccounts()
							},
						},
					})
				})

				// 动态渲染全部已连接（或演示）账号及其折叠文件夹（投影稳定字段 + 等值比较，彻底消除同步时整栏闪屏）
				sidebarAccts := myui.NewMemoFunc(func() []sidebarAccountItem {
					accts := m.accounts.Get()
					out := make([]sidebarAccountItem, 0, len(accts))
					for _, a := range accts {
						out = append(out, sidebarAccountItem{
							id:       a.ID,
							provider: a.Provider,
							title:    accountSidebarTitle(a),
						})
					}
					return out
				}, slices.Equal)

				myui.For(sidebarAccts, func(a sidebarAccountItem) string { return a.id }, func(acct sidebarAccountItem) {
					renderSidebarAccountTree(m, acct)
				})

				// 尚未添加任何邮箱时，在邮箱分组下提供清爽空态入口
				myui.Show(func() bool { return len(sidebarAccts.Get()) == 0 }, func() {
					var addEmptyAttr s.Attr
					if smartisan {
						addEmptyAttr = smButtonAttr(true, 8, true)
					} else {
						addEmptyAttr = s.Of(
							s.Radius(8),
							s.Background(colSubtleBg),
							s.BorderWidth(1),
							s.BorderColor(colBorder),
							s.Hover(s.Background(colNavHover), s.BorderColor(colBorderStrong)),
							s.Pressed(s.Scale(0.98)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(
						s.Width(s.Fill),
						s.Height(32),
						s.Margin(4, 2, 0, 2),
						s.Padding(0, 10),
						s.Align(s.Center),
						s.Gap(7),
						s.Cursor(s.CursorPointer),
						addEmptyAttr,
					).OnClick(func() {
						m.OpenManageAccounts()
					}).Children(func() {
						plusCol := colTextPrimary
						if smartisan {
							plusCol = smAccent
						}
						myui.Icon(icoPlus).Style(s.Width(13), s.Height(13), s.TextColor(plusCol))
						myui.Text("添加第一个邮箱").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
					})
				})
			})
		})

		// 左栏底部「设置」与「联系人」入口（悬停浮雕键帽/胶囊，双风格对称排布）
		hasUpdateBadge := myui.NewMemo(func() bool {
			return m.updateInstalledSig.Get() || m.updateDownloadingSig.Get() || m.updateAvailableSig.Get() != ""
		})
		settingsHovered := myui.NewSignal(false)
		contactsHovered := myui.NewSignal(false)
		var footerChromeAttr s.Attr
		if smartisan {
			footerChromeAttr = smChromeBottomAttr(true)
		} else {
			footerChromeAttr = s.Of(
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(colBorderSubtle),
			)
		}
		makeFooterBtnAttr := func(hovered *myui.Signal[bool]) s.Attr {
			if smartisan {
				smSetIdle := s.Of(
					s.Radius(7.5),
					s.Background(s.Transparent),
					s.BorderWidth(1),
					s.BorderColor(s.Transparent),
					s.Shadow(s.BoxShadow{}),
				)
				smSetHover := smButtonAttr(true, 7.5, false)
				return s.Of(
					s.Dynamic(func() s.Attr {
						if hovered.Get() {
							return smSetHover
						}
						return smSetIdle
					}),
					s.Pressed(
						s.Background(smPressBg),
						s.Shadow(
							s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smPressTopShd, Inset: true},
							s.BoxShadow{X: 0, Y: -1, Blur: 0, Color: smPressBotHi, Inset: true},
						),
						s.Y(0.5),
					),
					myui.Animate(trTactile),
				)
			}
			return s.Of(
				s.Radius(999),
				s.Background(func() s.Color {
					if hovered.Get() {
						return colExpandPillBg
					}
					return s.Transparent
				}),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if hovered.Get() {
						return colExpandPillBorder
					}
					return s.Transparent
				}),
				s.Shadow(func() s.BoxShadow {
					if hovered.Get() {
						return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
					}
					return s.BoxShadow{}
				}),
				s.Hover(s.Scale(1.02)),
				s.Pressed(s.Scale(0.94)),
				myui.Animate(trTactile),
			)
		}
		settingsBtnAttr := makeFooterBtnAttr(settingsHovered)
		contactsBtnAttr := makeFooterBtnAttr(contactsHovered)
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(42),
			s.Padding(0, 10),
			footerChromeAttr,
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Label("设置").Style(
				s.Height(28),
				s.Padding(0, 9),
				s.Gap(6),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				settingsBtnAttr,
			).OnHover(func(in bool) {
				settingsHovered.Set(in)
			}).OnClick(func() {
				if hasUpdateBadge.Peek() {
					m.settingsTab.Set("about")
				}
				m.settingsOpen.Set(true)
			}).Children(func() {
				myui.Icon(icoSettings).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if settingsHovered.Get() {
							return textPri
						}
						return textSec
					}),
					s.Rotate(func() float32 {
						if settingsHovered.Get() {
							return 45
						}
						return 0
					}),
					myui.Animate(trTactile),
				)
				myui.Text("设置").Style(
					s.FontSize(12.5),
					s.TextColor(func() s.Color {
						if settingsHovered.Get() {
							return textPri
						}
						return textSec
					}),
				)
				myui.Show(hasUpdateBadge, func() {
					if smartisan {
						myui.Show(m.updateInstalledSig, func() {
							renderStatusLed(colAccentGreen, 6.5, true)
						}, func() {
							renderStatusLed(smAccent, 6.5, true)
						})
						return
					}
					myui.Box().Style(
						s.Width(7), s.Height(7), s.Radius(4),
						s.Background(func() s.Color {
							if m.updateInstalledSig.Get() {
								return colAccentGreen
							}
							return colArcControlOn
						}),
					)
				})
			})

			myui.Row().Label("联系人").Style(
				s.Height(28),
				s.Padding(0, 9),
				s.Gap(6),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				contactsBtnAttr,
			).OnHover(func(in bool) {
				contactsHovered.Set(in)
			}).OnClick(func() {
				m.OpenContactsDialog()
			}).Children(func() {
				myui.Icon(icoContacts).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if contactsHovered.Get() {
							return textPri
						}
						return textSec
					}),
				)
				myui.Text("联系人").Style(
					s.FontSize(12.5),
					s.TextColor(func() s.Color {
						if contactsHovered.Get() {
							return textPri
						}
						return textSec
					}),
					s.SingleLine(true),
				)
			})
		})
	})
}

func renderSidebarQuickItem(
	m *MailModel,
	view QuickViewID,
	label string,
	icon *myui.SVG,
	iconColor s.Color,
	badge *myui.Memo[int],
	darkBadge bool,
) {
	smartisan := isSmartisanUI()
	hoverBg := colNavHover
	if smartisan {
		hoverBg = uiRowHoverBg()
	}
	// 仅在顶部「快捷视图」作用域下才亮选中卡，点击下方具体邮箱文件夹时彻底不联动
	active := myui.NewMemo(func() bool {
		return m.activeScope.Get() == ScopeQuick && m.activeView.Get() == view
	})

	myui.Box().Style(
		s.Width(s.Fill),
		s.Height(33),
		s.Radius(9),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Scale(0.985)),
		myui.Animate(trTactile),
	).OnClick(func() {
		m.SelectQuickView(view)
	}).Children(func() {
		myui.Show(active, func() {
			if smartisan {
				myui.Box().Style(
					s.Position(s.Absolute),
					s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
					s.Radius(8),
					myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
					s.BorderWidth(1),
					s.BorderColor(smInputBorder),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
						s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
					),
					myui.Animate(trNavPill),
				)
				return
			}
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Radius(8),
				s.Background(colNavSelected),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
				myui.Animate(trNavPill),
			)
		})

		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(0, 9),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				priCol := uiTextPrimaryCol()
				secCol := uiTextSecondaryCol()
				myui.Icon(icon).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if active.Get() && (iconColor == colTextSecondary || iconColor == secCol) {
							return priCol
						}
						return iconColor
					}),
				)
				myui.Text(label).Style(
					s.FontSize(13),
					s.FontWeight(func() s.Weight {
						if active.Get() {
							return s.Medium
						}
						return s.Regular
					}),
					s.TextColor(func() s.Color {
						if active.Get() {
							return priCol
						}
						return secCol
					}),
				)
			})

			if badge != nil {
				hasBadge := myui.NewMemo(func() bool { return badge.Get() > 0 })
				myui.Show(hasBadge, func() {
					badgeAttr, badgeFg := smCounterBadgeAttr(smartisan, darkBadge)
					myui.Row().Style(
						s.MinWidth(20),
						s.Height(18),
						s.Padding(0, 6),
						centerBoth,
						badgeAttr,
					).Children(func() {
						myui.Text(func() string { return strconv.Itoa(badge.Get()) }).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.FontFeatures("tnum"),
							s.TextColor(badgeFg),
						)
					})
				})
			}
		})
	})
}

// sidebarAccountDrag 表示侧栏邮箱拖动排序的拖拽载荷。
type sidebarAccountDrag struct {
	id string
}

// sidebarFolderDrag 表示侧栏同账号下文件夹拖动排序的拖拽载荷。
type sidebarFolderDrag struct {
	acctID   string
	folderID string
}

func renderSidebarAccountTree(m *MailModel, acct sidebarAccountItem) {
	smartisan := isSmartisanUI()
	hoverBg := colNavHover
	dragLineCol := colArcControlOn
	if smartisan {
		hoverBg = uiRowHoverBg()
		dragLineCol = smAccent
	}
	acctID := acct.id
	provider := acct.provider
	title := acct.title

	isExpanded := myui.NewMemo(func() bool {
		return m.expandedAcct.Get()[acctID]
	})
	isDragging := myui.NewSignal(false)
	isDragOver := myui.NewSignal(false)
	acctUnread := myui.NewMemo(func() int {
		return m.sidebarBadges.Get().acctUnread[acctID]
	})

	myui.Column().Style(
		s.Width(s.Fill),
		s.Opacity(func() float32 {
			if isDragging.Get() {
				return 0.42
			}
			return 1
		}),
		myui.Animate(trTactile),
	).OnDragOver(func(v sidebarAccountDrag, over bool) {
		if v.id == acctID {
			isDragOver.Set(false)
			return
		}
		isDragOver.Set(over)
	}).OnDrop(func(v sidebarAccountDrag, _ myui.Point) {
		isDragOver.Set(false)
		if v.id != "" && v.id != acctID {
			m.ReorderAccount(v.id, acctID)
		}
	}).Children(func() {
		// 拖动悬停至该邮箱上方时，浮现精致的 2px 插入指示线
		myui.Show(isDragOver, func() {
			myui.Box().Style(
				s.Width(s.Fill),
				s.Height(2),
				s.Margin(0, 8, 2, 8),
				s.Radius(99),
				s.Background(dragLineCol),
			)
		})

		// 账号分组头（支持按住垂直拖动排序，点击折叠/展开该邮箱文件夹树）
		// 像素对齐：左内边距 8 + 12px 箭头 + 6px 间距 = 26px（Logo 左缘），16px Logo + 8px 间距 = 50px（标题左缘）
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(30),
			s.Padding(0, 8),
			s.Radius(7),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBg)),
			s.Pressed(s.Scale(0.985)),
			myui.Animate(trTactile),
		).Drag(sidebarAccountDrag{id: acctID}).
			DragAxis(s.Vertical).
			OnDragging(func(d bool) { isDragging.Set(d) }).
			OnPointer(func(ev myui.PointerEvent) {
				openSidebarAccountMenu(m.sidebarMenu, ev, acctID)
			}).
			OnClick(func() {
				m.ToggleAccountExpanded(acctID)
			}).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					myui.Icon(icoChevronRt).Style(
						s.Width(12),
						s.Height(12),
						s.TextColor(uiTextMutedCol()),
						s.Rotate(func() float32 {
							if isExpanded.Get() {
								return 90
							}
							return 0
						}),
						myui.Animate(trTactile),
					)
					renderProviderBadge(provider, 16)
				})
				myui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
			})

			hasUnread := myui.NewMemo(func() bool { return acctUnread.Get() > 0 })
			myui.Show(hasUnread, func() {
				badgeAttr, badgeFg := smCounterBadgeAttr(smartisan, false)
				myui.Row().Style(
					s.MinWidth(20),
					s.Height(18),
					s.Padding(0, 6),
					centerBoth,
					badgeAttr,
				).Children(func() {
					myui.Text(func() string { return strconv.Itoa(acctUnread.Get()) }).Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.FontFeatures("tnum"),
						s.TextColor(badgeFg),
					)
				})
			})
		})

		// 展开后的子文件夹 / Gmail 标签列表（投影稳定字段 + 等值比较，防止后台同步触发折叠树抖动）
		myui.Show(isExpanded, func() {
			acctFolders := myui.NewMemoFunc(func() []sidebarFolderItem {
				list := m.OrderedFoldersForAccount(acctID)
				if len(list) == 0 {
					return []sidebarFolderItem{
						{accountID: acctID, id: "INBOX", name: "收件箱", role: mail.RoleInbox},
						{accountID: acctID, id: "STARRED", name: "红旗邮件", role: mail.RoleStarred},
						{accountID: acctID, id: "SENT", name: "已发送", role: mail.RoleSent},
						{accountID: acctID, id: "DRAFT", name: "草稿箱", role: mail.RoleDrafts},
						{accountID: acctID, id: "TRASH", name: "已删除", role: mail.RoleTrash},
					}
				}
				out := make([]sidebarFolderItem, 0, len(list))
				for _, f := range list {
					out = append(out, sidebarFolderItem{
						accountID: f.AccountID,
						id:        f.ID,
						name:      f.Name,
						role:      f.Role,
					})
				}
				return out
			}, slices.Equal)

			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(2, 0, 4, 18),
				s.Gap(1),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				myui.For(acctFolders, func(f sidebarFolderItem) string { return f.accountID + ":" + f.id }, func(f sidebarFolderItem) {
					ico := folderIcon(f.role)
					folderID := f.id
					folderName := f.name
					folderRole := f.role
					isFolderActive := myui.NewMemo(func() bool {
						return m.activeScope.Get() == ScopeAccountFolder &&
							m.activeAccountID.Get() == acctID &&
							m.activeFolderID.Get() == folderID
					})
					// O(1) 复用单趟扫描徽章索引，消除每个文件夹行重复全量扫描邮件列表
					folderBadgeKey := acctFolderKey{acctID: acctID, folderID: folderID}
					folderUnread := myui.NewMemo(func() int {
						if !folderShowsUnreadBadge(folderRole) {
							return 0
						}
						return m.sidebarBadges.Get().folderUnread[folderBadgeKey]
					})
					hasFolderUnread := myui.NewMemo(func() bool { return folderUnread.Get() > 0 })
					isFolderDragging := myui.NewSignal(false)
					isFolderDragOver := myui.NewSignal(false)

					myui.Column().Style(
						s.Width(s.Fill),
						s.Opacity(func() float32 {
							if isFolderDragging.Get() {
								return 0.42
							}
							return 1
						}),
						myui.Animate(trTactile),
					).OnDragOver(func(v sidebarFolderDrag, over bool) {
						if v.acctID != acctID || v.folderID == folderID {
							isFolderDragOver.Set(false)
							return
						}
						isFolderDragOver.Set(over)
					}).OnDrop(func(v sidebarFolderDrag, _ myui.Point) {
						isFolderDragOver.Set(false)
						if v.acctID == acctID && v.folderID != "" && v.folderID != folderID {
							m.ReorderFolder(acctID, v.folderID, folderID)
						}
					}).Children(func() {
						myui.Show(isFolderDragOver, func() {
							myui.Box().Style(
								s.Width(s.Fill),
								s.Height(2),
								s.Margin(0, 6, 2, 6),
								s.Radius(99),
								s.Background(dragLineCol),
							)
						})

						myui.Box().Style(
							s.Width(s.Fill),
							s.Height(29),
							s.Radius(8),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(hoverBg)),
							s.Pressed(s.Scale(0.985)),
							myui.Animate(trTactile),
						).Drag(sidebarFolderDrag{acctID: acctID, folderID: folderID}).
							DragAxis(s.Vertical).
							OnDragging(func(d bool) { isFolderDragging.Set(d) }).
							OnPointer(func(ev myui.PointerEvent) {
								openSidebarFolderMenu(m.sidebarMenu, ev, acctID, folderID, folderName, folderRole)
							}).OnClick(func() {
							m.SelectAccountFolder(acctID, folderID, folderName, folderRole)
						}).Children(func() {
							myui.Show(isFolderActive, func() {
								if smartisan {
									myui.Box().Style(
										s.Position(s.Absolute),
										s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
										s.Radius(8),
										myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
										s.BorderWidth(1),
										s.BorderColor(smInputBorder),
										s.Shadow(
											s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
											s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
										),
										myui.Animate(trNavPill),
									)
									return
								}
								myui.Box().Style(
									s.Position(s.Absolute),
									s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
									s.Radius(8),
									s.Background(colNavSelected),
									s.BorderWidth(1),
									s.BorderColor(colBorder),
									s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
									myui.Animate(trNavPill),
								)
							})
							// 子文件夹内部行：外层左缩进 18 + 行左内边距 8 = 26px，与上方 16px Logo 及 50px 文字左缘精确一线对齐
							myui.Row().Style(
								s.Width(s.Fill),
								s.Height(s.Fill),
								s.Padding(0, 8),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Gap(6),
							).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
									fPriCol := uiTextPrimaryCol()
									fSecCol := uiTextSecondaryCol()
									fMutedCol := uiTextMutedCol()
									myui.Row().Style(s.Width(16), s.Height(16), s.NoShrink(true), centerBoth).Children(func() {
										myui.Icon(ico).Style(
											s.Width(14),
											s.Height(14),
											s.TextColor(func() s.Color {
												if isFolderActive.Get() {
													return fPriCol
												}
												return fMutedCol
											}),
										)
									})
									myui.Text(folderName).Style(
										s.FontSize(12.5),
										s.FontWeight(func() s.Weight {
											if isFolderActive.Get() || hasFolderUnread.Get() {
												return s.Medium
											}
											return s.Regular
										}),
										s.TextColor(func() s.Color {
											if isFolderActive.Get() || hasFolderUnread.Get() {
												return fPriCol
											}
											return fSecCol
										}),
										s.SingleLine(true),
									)
								})

								myui.Show(hasFolderUnread, func() {
									badgeAttr, badgeFg := smCounterBadgeAttr(smartisan, false)
									myui.Row().Style(
										s.MinWidth(18),
										s.Height(17),
										s.Padding(0, 5),
										s.NoShrink(true),
										centerBoth,
										badgeAttr,
									).Children(func() {
										myui.Text(func() string { return strconv.Itoa(folderUnread.Get()) }).Style(
											s.FontSize(10.5),
											s.FontWeight(s.Medium),
											s.FontFeatures("tnum"),
											s.TextColor(badgeFg),
										)
									})
								})
							})
						})
					})
				})
			})
		})
	})
}

func folderIcon(role mail.FolderRole) *myui.SVG {
	switch role {
	case mail.RoleInbox:
		return icoMail
	case mail.RoleStarred:
		return icoFlag
	case mail.RoleSent:
		return icoSend
	case mail.RoleDrafts:
		return icoDraft
	case mail.RoleArchive:
		return icoArchive
	case mail.RoleTrash:
		return icoTrash
	default:
		return icoFolder
	}
}

// renderComposeButton 渲染全应用统一风格的「写邮件」主按钮：
// 拟物风采用 8px 精工工业蓝立体主按键 + 纯白图文；简约风采用 Arc 单色高对比圆角胶囊。
func renderComposeButton(fullWidth bool, onClick func()) {
	smartisan := isSmartisanUI()
	sizeAttrs := s.Of(s.Height(32), s.Padding(0, 15))
	fontSize := float32(12.5)
	iconSize := float32(13.5)
	if fullWidth {
		sizeAttrs = s.Of(s.Grow(1), s.Height(34))
		fontSize = 13
		iconSize = 14
	}
	fg := primaryBtnTextColor(smartisan)
	var btnSurface s.Attr
	if smartisan {
		btnSurface = smPrimaryButtonAttr(true, "accent", 8, true)
	} else {
		btnSurface = s.Of(
			s.Radius(999),
			s.Background(colArcPrimaryBg),
			s.BorderWidth(1),
			s.BorderColor(colArcPrimaryBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
			s.Hover(s.Background(colArcPrimaryHover)),
			s.Pressed(s.Scale(0.97)),
			myui.Animate(trTactile),
		)
	}
	myui.Row().Style(
		sizeAttrs,
		centerBoth,
		s.Gap(7),
		s.Cursor(s.CursorPointer),
		btnSurface,
	).OnClick(onClick).Children(func() {
		myui.Icon(icoCompose).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(fg))
		myui.Text("写邮件").Style(s.FontSize(fontSize), s.FontWeight(s.Semibold), s.TextColor(fg))
	})
}
