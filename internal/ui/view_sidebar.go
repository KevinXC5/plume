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
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(colBorder),
	).Children(func() {
		// 顶部标题栏安全区（macOS 红绿灯落位 + 可拖动窗口）
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(40),
			s.Padding(0, 14),
			s.Align(s.Center),
			s.Justify(s.End),
		).DragWindow().Children(func() {
			myui.Show(func() bool { return m.syncStatus.Get() != "" }, func() {
				myui.Text(m.syncStatus).Style(s.FontSize(10.5), s.TextColor(colTextMuted), s.SingleLine(true))
			})
		})

		// 顶部操作行：简洁「写邮件」主按钮 + 刷新按钮
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(2, 12, 12, 12),
			s.Gap(8),
			s.Align(s.Center),
		).Children(func() {
			// Arc UI 极光羽染「写邮件」主按钮：严格对齐 34px 高度与 8px 圆角，取自 Plume 图标羽毛的薰衣草紫 × 冰川天蓝配色
			myui.Row().Style(
				s.Grow(1),
				s.Height(34),
				s.Radius(8),
				centerBoth,
				s.Gap(8),
				s.Cursor(s.CursorPointer),
				s.BorderWidth(1),
				s.BorderColor(colComposeBorder),
				myui.GradientFill(myui.LinearGradient{
					Angle: 120,
					Oklab: true,
					Stops: []myui.GradientStop{
						{Color: colComposeBgStart, At: 0},
						{Color: colComposeBgEnd, At: 1},
					},
				}),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colComposeInnerHi, Inset: true},
					s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colComposeShadow},
				),
				s.Hover(
					s.BorderColor(colComposeBorderHover),
					myui.GradientFill(myui.LinearGradient{
						Angle: 120,
						Oklab: true,
						Stops: []myui.GradientStop{
							{Color: colComposeHoverStart, At: 0},
							{Color: colComposeHoverEnd, At: 1},
						},
					}),
				),
				s.Pressed(s.Scale(0.975)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.OpenCompose("", "", "")
			}).Children(func() {
				// 图标同源羽毛微徽标（薰衣草紫 → 冰川天蓝渐变底 + 洁白羽笔）
				myui.Row().Style(
					s.Width(20),
					s.Height(20),
					s.Radius(6),
					centerBoth,
					myui.GradientFill(myui.LinearGradient{
						Angle: 135,
						Oklab: true,
						Stops: []myui.GradientStop{
							{Color: colComposeBadgeStart, At: 0},
							{Color: colComposeBadgeEnd, At: 1},
						},
					}),
					s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colComposeBadgeShadow}),
				).Children(func() {
					myui.Icon(icoFeather).Style(s.Width(11.5), s.Height(11.5), s.TextColor(s.Hex("#FFFFFF")))
				})
				myui.Text("写邮件").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colComposeFg))
			})

			// 刷新按钮（有界 520ms 顺时针旋转一次，绝无后台空转）
			myui.Row().Style(
				styleSecondaryBtn,
				s.Width(34),
				s.Height(34),
				centerBoth,
			).Tooltip("同步所有邮箱").OnClick(func() {
				m.RefreshInbox()
			}).Children(func() {
				myui.Icon(icoRefresh).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if m.syncing.Get() {
							return colAccentBlue
						}
						return colTextSecondary
					}),
					s.Rotate(m.refreshAngle),
					myui.Animate(trSpin),
				)
			})
		})

		// 中部可滚动导航区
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
				myui.Text("快捷视图").Style(
					s.Padding(4, 8, 6, 8),
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.TextColor(colTextMuted),
				)

				renderSidebarQuickItem(m, ViewAllInbox, "所有收件箱", icoInbox, colTextPrimary, m.inboxCount, true)
				renderSidebarQuickItem(m, ViewAllUnread, "所有未读", icoMail, colTextSecondary, m.unreadCount, false)
				renderSidebarQuickItem(m, ViewFlagged, "红旗邮件", icoFlag, colTextSecondary, m.flaggedCount, false)
				renderSidebarQuickItem(m, ViewSent, "已发送", icoSend, colTextSecondary, nil, false)
				renderSidebarQuickItem(m, ViewDrafts, "草稿箱", icoDraft, colTextSecondary, m.draftsCount, false)
				renderSidebarQuickItem(m, ViewArchive, "归档", icoArchive, colTextSecondary, nil, false)
				renderSidebarQuickItem(m, ViewTrash, "已删除", icoTrash, colTextSecondary, nil, false)

				// 演示模式引导卡片：提醒可一键连接真实 Gmail / QQ / 163 / iCloud / IMAP
				myui.Show(m.isDemoMode, func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Margin(12, 2, 4, 2),
						s.Padding(11, 12),
						s.Radius(11),
						s.Background(colAIBannerBg),
						s.BorderWidth(1),
						s.BorderColor(colAIBannerEdge),
						s.Gap(8),
						s.Enter(s.Opacity(0), s.Y(4)),
						myui.Animate(trExpandPanel),
					).Children(func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							myui.Icon(icoFeather).Style(s.Width(13), s.Height(13), s.TextColor(colAccentIndigo))
							myui.Text("演示收件箱").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colAccentIndigo))
						})
						myui.Text("支持 Gmail、QQ、163、iCloud 授权码与自定义 IMAP。").Style(
							s.FontSize(11),
							s.LineHeight(1.45),
							s.TextColor(colTextSecondary),
						)
						myui.Row().Style(
							s.Width(s.Fill),
							s.Height(28),
							s.Radius(7),
							centerBoth,
							s.Gap(5),
							s.Cursor(s.CursorPointer),
							s.Background(colPrimaryBtnBg),
							s.Hover(s.Background(colPrimaryBtnHover)),
							s.Pressed(s.Scale(0.96)),
							myui.Animate(trTactile),
						).OnClick(func() {
							m.OpenManageAccounts()
						}).Children(func() {
							myui.Icon(icoPlus).Style(s.Width(12), s.Height(12), s.TextColor(colPrimaryBtnFg))
							myui.Text("添加邮箱").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
						})
					})
				})

				// 邮箱分组标题 + 管理
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(14, 8, 6, 8),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					myui.Text("邮箱").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
					myui.Row().Style(
						s.Padding(2, 6),
						s.Radius(6),
						s.Align(s.Center),
						s.Gap(3),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(colNavHover)),
						myui.Animate(trTactile),
					).OnClick(func() {
						m.OpenManageAccounts()
					}).Children(func() {
						myui.Icon(icoPlus).Style(s.Width(11), s.Height(11), s.TextColor(colTextSecondary))
						myui.Text("管理").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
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
			})
		})

		// 左栏底部仅保留极简「设置」入口（外观默认跟随系统，归入系统设置）
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(42),
			s.Padding(0, 10),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
		).Children(func() {
			myui.Row().Style(
				s.Padding(6, 8),
				s.Radius(8),
				s.Gap(6),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(colNavHover)),
				s.Pressed(s.Scale(0.96)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.settingsOpen.Set(true)
			}).Children(func() {
				myui.Icon(icoSettings).Style(s.Width(14), s.Height(14), s.TextColor(colTextSecondary))
				myui.Text("设置").Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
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
		s.Height(31),
		s.Radius(8),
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

func renderSidebarAccountTree(m *MailModel, acct sidebarAccountItem) {
	acctID := acct.id
	provider := acct.provider
	title := acct.title

	isExpanded := myui.NewMemo(func() bool {
		return m.expandedAcct.Get()[acctID]
	})
	acctUnread := myui.NewMemo(func() int {
		n := 0
		for _, msg := range m.messages.Get() {
			if msg.AccountID == acctID && msg.Unread && !msg.Deleted && !msg.Archived {
				n++
			}
		}
		return n
	})

	// 账号分组头（只折叠/展开该邮箱文件夹树，不篡改上方快捷视图）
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
	).OnClick(func() {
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
			list := m.foldersByAcct.Get()[acctID]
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

				myui.Box().Style(
					s.Width(s.Fill),
					s.Height(29),
					s.Radius(8),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colNavHover)),
					s.Pressed(s.Scale(0.985)),
					myui.Animate(trTactile),
				).OnClick(func() {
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
						s.Gap(8),
					).Children(func() {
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
								if isFolderActive.Get() {
									return s.Medium
								}
								return s.Regular
							}),
							s.TextColor(func() s.Color {
								if isFolderActive.Get() {
									return colTextPrimary
								}
								return colTextSecondary
							}),
							s.SingleLine(true),
						)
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
