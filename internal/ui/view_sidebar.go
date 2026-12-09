package ui

import (
	"slices"
	"strconv"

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

func renderSidebar(m *MailModel) {
	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colSidebarBg),
	).Children(func() {
		// 顶部标题栏操作区（高 51px，与中栏/右栏顶栏视觉齐平）：
		// - macOS：左侧避让红绿灯（76px），中间保留窗口拖拽区，右侧放置高对比「写邮件」胶囊 + 同源「同步」展开胶囊；
		// - Windows/Linux：左侧保留轻量 Plume 标识，右侧对齐放置同样两个高频操作按钮。
		composeHovered := myui.NewSignal(false)
		refreshHovered := myui.NewSignal("")
		refreshExpanded := myui.NewMemo(func() bool {
			return refreshHovered.Get() == "refresh" || m.sidebarConfirmID.Get() == "refresh"
		})
		showComposeLabel := myui.NewMemo(func() bool {
			w := m.sidebarWidth.Get()
			if isDarwinUI() {
				// 当右侧刷新胶囊展开且侧栏处于紧凑宽度时，写邮件胶囊丝滑让位成正圆图标，避免挤占红绿灯区域
				if refreshExpanded.Get() && w < 252 {
					return false
				}
				return w >= 210 || composeHovered.Get()
			}
			if refreshExpanded.Get() && w < 268 {
				return false
			}
			return w >= 218 || composeHovered.Get()
		})

		renderTopActions := func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				// 高对比主胶囊「写邮件」按钮（30px 高；悬停微浮起+笔图标微扬，按压弹性回弹，窄栏悬停自动展宽）
				myui.Row().Label("写邮件").Style(
					s.Height(30),
					s.Width(func() s.Length {
						if showComposeLabel.Get() {
							return s.Px(73)
						}
						return s.Px(30)
					}),
					s.Padding(0, 7),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Overflow(s.Clip),
					s.Cursor(s.CursorPointer),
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
				).OnHover(func(in bool) {
					composeHovered.Set(in)
				}).OnClick(func() {
					m.OpenCompose("", "", "")
				}).Children(func() {
					myui.Row().Style(s.Width(14), s.Height(14), centerBoth, s.NoShrink(true)).Children(func() {
						myui.Icon(icoCompose).Style(
							s.Width(13),
							s.Height(13),
							s.TextColor(colArcPrimaryFg),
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
							s.TextColor(colArcPrimaryFg),
							s.SingleLine(true),
							s.NoShrink(true),
						)
					})
				})

				// 无外框独立可展开胶囊「同步」按钮（30px 高与左侧写邮件完全齐平；悬停平滑展宽浮现「同步」，点击有界 360° 旋转，完成后原地绿色勾选「已同步」）
				refreshIsConfirm := myui.NewMemo(func() bool {
					return m.sidebarConfirmID.Get() == "refresh"
				})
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
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Start),
					s.Overflow(s.Clip),
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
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
									return colAccentIndigo
								}
								if refreshExpanded.Get() {
									return colTextPrimary
								}
								return colTextSecondary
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
								return colTextPrimary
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
				s.Padding(7, 12, 0, 76),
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
				s.Padding(7, 12, 0, 14),
				s.Gap(8),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
			).DragWindow().Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
					renderPlumeAppLogo(m.darkMode, 20)
					myui.Text("Plume").Style(
						s.FontSize(13.5),
						s.FontWeight(s.Semibold),
						s.TextColor(colTextPrimary),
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
				renderSidebarQuickItem(m, ViewAllInbox, "所有收件箱", icoInbox, colTextPrimary, m.inboxCount, true)
				renderSidebarQuickItem(m, ViewAllUnread, "所有未读", icoMail, colTextSecondary, m.unreadCount, false)
				renderSidebarQuickItem(m, ViewFlagged, "红旗邮件", icoFlag, colTextSecondary, m.flaggedCount, false)
				renderSidebarQuickItem(m, ViewSent, "已发送", icoSend, colTextSecondary, nil, false)
				renderSidebarQuickItem(m, ViewDrafts, "草稿箱", icoDraft, colTextSecondary, m.draftsCount, false)
				renderSidebarQuickItem(m, ViewArchive, "归档", icoArchive, colTextSecondary, nil, false)
				renderSidebarQuickItem(m, ViewTrash, "已删除", icoTrash, colTextSecondary, nil, false)

				// 邮箱分组标题 + 紧凑可展开胶囊操作（+ 添加 / 滑块 管理）
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(14, 4, 6, 8),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					myui.Text("邮箱").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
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
					myui.Row().Style(
						s.Width(s.Fill),
						s.Height(32),
						s.Margin(4, 2, 0, 2),
						s.Padding(0, 10),
						s.Radius(8),
						s.Align(s.Center),
						s.Gap(7),
						s.Cursor(s.CursorPointer),
						s.Background(colSubtleBg),
						s.BorderWidth(1),
						s.BorderColor(colBorder),
						s.Hover(s.Background(colNavHover), s.BorderColor(colBorderStrong)),
						s.Pressed(s.Scale(0.98)),
						myui.Animate(trTactile),
					).OnClick(func() {
						m.OpenManageAccounts()
					}).Children(func() {
						myui.Icon(icoPlus).Style(s.Width(13), s.Height(13), s.TextColor(colTextPrimary))
						myui.Text("添加第一个邮箱").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
					})
				})
			})
		})

		// 左栏底部极简「设置」胶囊入口（悬停浮雕胶囊+齿轮微旋 45°，有新版本可用或已就绪时右侧点亮克制提示圆点）
		hasUpdateBadge := myui.NewMemo(func() bool {
			return m.updateInstalledSig.Get() || m.updateDownloadingSig.Get() || m.updateAvailableSig.Get() != ""
		})
		settingsHovered := myui.NewSignal(false)
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(42),
			s.Padding(0, 10),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(
				s.Height(28),
				s.Padding(0, 10),
				s.Radius(999),
				s.Gap(6),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if settingsHovered.Get() {
						return colExpandPillBg
					}
					return s.Transparent
				}),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if settingsHovered.Get() {
						return colExpandPillBorder
					}
					return s.Transparent
				}),
				s.Shadow(func() s.BoxShadow {
					if settingsHovered.Get() {
						return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
					}
					return s.BoxShadow{}
				}),
				s.Hover(s.Scale(1.02)),
				s.Pressed(s.Scale(0.94)),
				myui.Animate(trTactile),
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
							return colTextPrimary
						}
						return colTextSecondary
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
							return colTextPrimary
						}
						return colTextSecondary
					}),
				)
				myui.Show(hasUpdateBadge, func() {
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
	// 仅在顶部「快捷视图」作用域下才亮白卡，点击下方具体邮箱文件夹时彻底不联动
	active := myui.NewMemo(func() bool {
		return m.activeScope.Get() == ScopeQuick && m.activeView.Get() == view
	})

	myui.Box().Style(
		s.Width(s.Fill),
		s.Height(33),
		s.Radius(9),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colNavHover)),
		s.Pressed(s.Scale(0.985)),
		myui.Animate(trTactile),
	).OnClick(func() {
		m.SelectQuickView(view)
	}).Children(func() {
		myui.Show(active, func() {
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
				myui.Icon(icon).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if active.Get() && iconColor == colTextSecondary {
							return colTextPrimary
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
							return colTextPrimary
						}
						return colTextSecondary
					}),
				)
			})

			if badge != nil {
				hasBadge := myui.NewMemo(func() bool { return badge.Get() > 0 })
				myui.Show(hasBadge, func() {
					bg := colBadgeLightBg
					fg := colBadgeLightFg
					if darkBadge {
						bg = colBadgeDarkBg
						fg = colBadgeDarkFg
					}
					myui.Row().Style(
						s.MinWidth(20),
						s.Height(18),
						s.Padding(0, 6),
						s.Radius(9),
						centerBoth,
						s.Background(bg),
					).Children(func() {
						myui.Text(func() string { return strconv.Itoa(badge.Get()) }).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.TextColor(fg),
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
		// 拖动悬停至该邮箱上方时，浮现精致的 2px Arc 单色插入指示线
		myui.Show(isDragOver, func() {
			myui.Box().Style(
				s.Width(s.Fill),
				s.Height(2),
				s.Margin(0, 8, 2, 8),
				s.Radius(99),
				s.Background(colArcControlOn),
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
			s.Hover(s.Background(colNavHover)),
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
						s.TextColor(colTextMuted),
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
				myui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary), s.SingleLine(true))
			})

			hasUnread := myui.NewMemo(func() bool { return acctUnread.Get() > 0 })
			myui.Show(hasUnread, func() {
				myui.Row().Style(
					s.MinWidth(20),
					s.Height(18),
					s.Padding(0, 6),
					s.Radius(9),
					centerBoth,
					s.Background(colBadgeLightBg),
				).Children(func() {
					myui.Text(func() string { return strconv.Itoa(acctUnread.Get()) }).Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.TextColor(colBadgeLightFg),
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
						if folderRole == mail.RoleSent || folderRole == mail.RoleDrafts || folderRole == mail.RoleTrash || folderRole == mail.RoleSpam {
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
								s.Background(colArcControlOn),
							)
						})

						myui.Box().Style(
							s.Width(s.Fill),
							s.Height(29),
							s.Radius(8),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(colNavHover)),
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
								myui.Row().Style(s.Width(16), s.Height(16), s.NoShrink(true), centerBoth).Children(func() {
									myui.Icon(ico).Style(
										s.Width(14),
										s.Height(14),
										s.TextColor(func() s.Color {
											if isFolderActive.Get() {
												return colTextPrimary
											}
											return colTextMuted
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
											return colTextPrimary
										}
										return colTextSecondary
									}),
									s.SingleLine(true),
								)
							})

							myui.Show(hasFolderUnread, func() {
								myui.Row().Style(
									s.MinWidth(18),
									s.Height(17),
									s.Padding(0, 5),
									s.Radius(9),
									s.NoShrink(true),
									centerBoth,
									s.Background(colBadgeLightBg),
								).Children(func() {
									myui.Text(func() string { return strconv.Itoa(folderUnread.Get()) }).Style(
										s.FontSize(10.5),
										s.FontWeight(s.Medium),
										s.TextColor(colBadgeLightFg),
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

// renderComposeButton 渲染全应用统一风格的 Arc 单色高对比圆角胶囊「写邮件」主按钮：
// 深色模式下为纯净高亮白底深炭黑字，浅色模式下为深炭黑底纯白字，轻盈高级且无蓝紫渐变噪音。
func renderComposeButton(fullWidth bool, onClick func()) {
	sizeAttrs := s.Of(s.Height(32), s.Padding(0, 15))
	fontSize := float32(12.5)
	iconSize := float32(13.5)
	if fullWidth {
		sizeAttrs = s.Of(s.Grow(1), s.Height(34))
		fontSize = 13
		iconSize = 14
	}
	myui.Row().Style(
		sizeAttrs,
		s.Radius(999),
		centerBoth,
		s.Gap(7),
		s.Cursor(s.CursorPointer),
		s.Background(colArcPrimaryBg),
		s.BorderWidth(1),
		s.BorderColor(colArcPrimaryBorder),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
		s.Hover(s.Background(colArcPrimaryHover)),
		s.Pressed(s.Scale(0.97)),
		myui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		myui.Icon(icoCompose).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(colArcPrimaryFg))
		myui.Text("写邮件").Style(s.FontSize(fontSize), s.FontWeight(s.Semibold), s.TextColor(colArcPrimaryFg))
	})
}
