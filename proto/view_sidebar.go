package main

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderSidebar(m *MailModel) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colSidebarBg),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(colBorder),
	).Children(func() {
		// 顶部标题栏安全区（macOS 原生红绿灯由 TitleBarHiddenInset 落位，整个区可拖动窗口）
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(40),
			s.Padding(0, 14),
			s.Align(s.Center),
		).DragWindow()

		// 顶部操作行：Arc UI 经典纯墨黑 Split Button「写邮件」+ 刷新按钮
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(2, 12, 12, 12),
			s.Gap(8),
			s.Align(s.Center),
		).Children(func() {
			// Split Button 外容器
			splitBtn := ui.Row().Style(
				s.Grow(1),
				s.Height(34),
				s.Radius(9),
				s.Background(colPrimaryBtnBg),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
					s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colPrimaryBtnShadow},
				),
				s.Overflow(s.Clip),
				s.Align(s.Center),
			).Children(func() {
				// 左主触发区：写邮件
				ui.Row().Style(
					s.Grow(1),
					s.Height(s.Fill),
					centerBoth,
					s.Gap(6),
					s.Hover(s.Background(colPrimaryBtnHover)),
					s.Pressed(s.Scale(0.97)),
					ui.Animate(trTactile),
				).OnClick(func() {
					m.OpenCompose("", "", "")
				}).Children(func() {
					ui.Icon(icoCompose).Style(s.Width(14), s.Height(14), s.TextColor(colPrimaryBtnFg))
					ui.Text("写邮件").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
				})

				// Split Button 内置细竖分割线
				ui.Box().Style(s.Width(1), s.Height(16), s.Background(colPrimaryBtnSplit))

				// 右下拉触发区：快速写信模板
				ui.Row().Style(
					s.Width(30),
					s.Height(s.Fill),
					centerBoth,
					s.Hover(s.Background(colPrimaryBtnHover)),
					s.Pressed(s.Scale(0.94)),
					ui.Animate(trTactile),
				).OnClick(func() {
					m.composeMenuOpen.Set(!m.composeMenuOpen.Peek())
				}).Children(func() {
					ui.Icon(icoChevronDown).Style(s.Width(13), s.Height(13), s.TextColor(colPrimaryBtnFg))
				})
			})

			ui.Popover(splitBtn, m.composeMenuOpen, func(panel ui.Element) {
				styleArcPopover(panel, 186)
				renderPopoverItem(icoCompose, "新建空白邮件", "⌘N", func() {
					m.composeMenuOpen.Set(false)
					m.OpenCompose("", "", "")
				})
				renderPopoverItem(icoDraft, "使用周报模板", "", func() {
					m.composeMenuOpen.Set(false)
					m.OpenCompose("team@company.example", "【周报】产品与客户端研发进度同步", "各位好，本周核心进展如下：\n1. 完成 Plume 原生桌面原型与动效联调\n2. 下周计划推进离线全文检索与多账号同步")
				})
				renderPopoverItem(icoClock, "创建定时邮件", "", func() {
					m.composeMenuOpen.Set(false)
					m.OpenCompose("zhiyuan.lin@company.example", "【定时】明天上午设计走查提醒", "致远，提醒明天上午 10:00 一起过一下 Plume 组件细节。")
				})
			})

			// 刷新按钮（点击 360° 丝滑旋转）
			ui.Row().Style(
				styleSecondaryBtn,
				s.Width(34),
				s.Height(34),
				centerBoth,
			).OnClick(func() {
				m.RefreshInbox()
			}).Children(func() {
				ui.Icon(icoRefresh).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(colTextSecondary),
					s.Rotate(m.refreshAngle),
					ui.Animate(trSpin),
				)
			})
		})

		// 中部可滚动导航区
		ui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(2, 10, 14, 10),
				s.Gap(2),
			).Children(func() {
				// 快捷视图分组标题
				ui.Text("快捷视图").Style(
					s.Padding(4, 8, 6, 8),
					s.FontSize(11),
					s.FontWeight(s.Medium),
					s.TextColor(colTextMuted),
				)

				renderSidebarNavItem(m, FolderAllInbox, "所有收件箱", icoInbox, colTextPrimary, m.inboxCount, true)
				renderSidebarNavItem(m, FolderAllUnread, "所有未读", icoMail, colTextSecondary, m.unreadCount, false)
				renderSidebarNavItem(m, FolderFlagged, "红旗邮件", icoFlag, colTextSecondary, m.flaggedCount, false)
				renderSidebarNavItem(m, FolderDrafts, "草稿箱", icoDraft, colTextSecondary, m.draftsCount, false)

				// 邮箱分组标题 + 管理
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(16, 8, 6, 8),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					ui.Text("邮箱").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
					ui.Text("管理").Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.TextColor(colTextSecondary),
						s.Hover(s.TextColor(colTextPrimary)),
						ui.Animate(trTactile),
					).OnClick(func() {
						m.manageAccountsOpen.Set(true)
					})
				})

				// 账号 1：工作邮箱（默认展开）
				renderAccountGroupHeader(m, "工作邮箱", s.Hex("#2563EB"), m.workExpanded, nil, AccountWork)
				ui.Show(m.workExpanded, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(2, 0, 4, 12),
						s.Gap(1),
						s.Enter(s.Opacity(0), s.Y(-4)),
						s.Exit(s.Opacity(0), s.Y(-4)),
						ui.Animate(trExpandPanel),
					).Children(func() {
						renderSidebarNavItem(m, FolderAllInbox, "收件箱", icoMail, colTextSecondary, nil, false)
						renderSidebarNavItem(m, FolderAllUnread, "未读邮件", icoMailUnread, colTextSecondary, nil, false)
						renderSidebarNavItem(m, FolderFlagged, "红旗邮件", icoFlag, colTextSecondary, nil, false)
						renderSidebarNavItem(m, FolderDrafts, "草稿箱", icoDraft, colTextSecondary, nil, false)
						renderSidebarNavItem(m, FolderSent, "已发送", icoSend, colTextSecondary, nil, false)
						renderSidebarNavItem(m, FolderProduct, "产品研发", icoFolder, s.Hex("#2563EB"), nil, false)
						renderSidebarNavItem(m, FolderDesign, "设计评审", icoFolder, s.Hex("#7C3AED"), nil, false)
						renderSidebarNavItem(m, FolderWeekly, "项目周报", icoFolder, s.Hex("#16A34A"), nil, false)
						renderSidebarNavItem(m, FolderArchive, "归档", icoArchive, colTextSecondary, nil, false)
						renderSidebarNavItem(m, FolderTrash, "已删除", icoTrash, colTextSecondary, nil, false)
					})
				})

				// 折叠账号 2：个人 163
				renderAccountGroupHeader(m, "个人 163", s.Hex("#DC2626"), m.personalExpanded, m.personalCount, AccountPers)
				ui.Show(m.personalExpanded, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(2, 0, 4, 12),
						s.Gap(1),
						s.Enter(s.Opacity(0), s.Y(-4)),
						s.Exit(s.Opacity(0), s.Y(-4)),
						ui.Animate(trExpandPanel),
					).Children(func() {
						renderAccountQuickLink(m, "个人收件箱", AccountPers, FolderAllInbox)
						renderAccountQuickLink(m, "个人未读", AccountPers, FolderAllUnread)
					})
				})

				// 折叠账号 3：iCloud
				renderAccountGroupHeader(m, "iCloud", s.Hex("#0284C7"), m.icloudExpanded, nil, AccountICloud)
				ui.Show(m.icloudExpanded, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(2, 0, 4, 12),
						s.Gap(1),
						s.Enter(s.Opacity(0), s.Y(-4)),
						s.Exit(s.Opacity(0), s.Y(-4)),
						ui.Animate(trExpandPanel),
					).Children(func() {
						renderAccountQuickLink(m, "iCloud 收件箱", AccountICloud, FolderAllInbox)
					})
				})

				// 折叠账号 4：alex@studio.dev
				renderAccountGroupHeader(m, "alex@studio.dev", s.Hex("#6366F1"), m.studioExpanded, nil, AccountAll)
				ui.Show(m.studioExpanded, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(2, 0, 4, 12),
						s.Gap(1),
						s.Enter(s.Opacity(0), s.Y(-4)),
						s.Exit(s.Opacity(0), s.Y(-4)),
						ui.Animate(trExpandPanel),
					).Children(func() {
						renderAccountQuickLink(m, "全部聚合收件箱", AccountAll, FolderAllInbox)
					})
				})
			})
		})

		// 左栏底部极简状态条（浅/深色零重建一键切换 + ⌘K 命令面板入口）
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(40),
			s.Padding(0, 12),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Row().Style(
				s.Padding(4, 8),
				s.Radius(7),
				s.Gap(5),
				s.Align(s.Center),
				s.Hover(s.Background(colNavHover)),
				s.Pressed(s.Scale(0.95)),
				ui.Animate(trTactile),
			).OnClick(func() {
				m.darkMode.Set(!m.darkMode.Peek())
			}).Children(func() {
				ui.Icon(func() *ui.SVG {
					if m.darkMode.Get() {
						return icoSun
					}
					return icoMoon
				}).Style(s.Width(13), s.Height(13), s.TextColor(colTextSecondary))
				ui.Text(func() string {
					if m.darkMode.Get() {
						return "浅色"
					}
					return "深色"
				}).Style(s.FontSize(11.5), s.TextColor(colTextSecondary))
			})

			ui.Row().Style(
				s.Padding(4, 8),
				s.Radius(7),
				s.Gap(4),
				s.Align(s.Center),
				s.Hover(s.Background(colNavHover)),
				s.Pressed(s.Scale(0.95)),
				ui.Animate(trTactile),
			).OnClick(func() {
				m.palette.Open.Set(true)
			}).Children(func() {
				ui.Icon(icoCommand).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
				ui.Text("命令面板").Style(s.FontSize(11), s.TextColor(colTextMuted))
			})
		})
	})
}

func renderSidebarNavItem(
	m *MailModel,
	folder FolderID,
	label string,
	icon *ui.SVG,
	iconColor s.Color,
	badge *ui.Memo[int],
	darkBadge bool,
) {
	// 快捷视图中的项使用 Magic Move 物理滑移白卡；子文件夹点击同样同步选中
	isPrimaryQuick := badge != nil
	active := ui.NewMemo(func() bool {
		return m.activeFolder.Get() == folder && (isPrimaryQuick || folder != FolderAllInbox && folder != FolderAllUnread && folder != FolderFlagged && folder != FolderDrafts)
	})

	ui.Box().Style(
		s.Width(s.Fill),
		s.Height(31),
		s.Radius(8),
		s.Hover(s.Background(colNavHover)),
		s.Pressed(s.Scale(0.985)),
		ui.Animate(trTactile),
	).OnClick(func() {
		m.SelectFolder(folder)
	}).Children(func() {
		// Magic Move 选中白卡层
		ui.Show(active, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Right(0),
				s.Bottom(0),
				s.Left(0),
				s.Radius(8),
				s.Background(colNavSelected),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
				ui.Animate(trNavPill),
			)
		})

		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(0, 9),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(icon).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if active.Get() && iconColor == colTextSecondary {
							return colTextPrimary
						}
						return iconColor
					}),
				)
				ui.Text(label).Style(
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
				hasBadge := ui.NewMemo(func() bool { return badge.Get() > 0 })
				ui.Show(hasBadge, func() {
					bg := colBadgeLightBg
					fg := colBadgeLightFg
					if darkBadge {
						bg = colBadgeDarkBg
						fg = colBadgeDarkFg
					}
					ui.Row().Style(
						s.MinWidth(20),
						s.Height(18),
						s.Padding(0, 6),
						s.Radius(9),
						centerBoth,
						s.Background(bg),
					).Children(func() {
						ui.Text(func() string { return strconv.Itoa(badge.Get()) }).Style(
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

func renderAccountGroupHeader(
	m *MailModel,
	name string,
	dotColor s.Color,
	expanded *ui.Signal[bool],
	badge *ui.Memo[int],
	acct AccountID,
) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Hover(s.Background(colNavHover)),
		s.Pressed(s.Scale(0.985)),
		ui.Animate(trTactile),
	).OnClick(func() {
		expanded.Set(!expanded.Peek())
		m.SelectAccount(acct)
	}).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(icoChevronRt).Style(
				s.Width(12),
				s.Height(12),
				s.TextColor(colTextMuted),
				s.Rotate(func() float32 {
					if expanded.Get() {
						return 90
					}
					return 0
				}),
				ui.Animate(trTactile),
			)
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotColor))
			ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
		})

		if badge != nil {
			hasBadge := ui.NewMemo(func() bool { return badge.Get() > 0 })
			ui.Show(hasBadge, func() {
				ui.Row().Style(
					s.MinWidth(20),
					s.Height(18),
					s.Padding(0, 6),
					s.Radius(9),
					centerBoth,
					s.Background(colBadgeLightBg),
				).Children(func() {
					ui.Text(func() string { return strconv.Itoa(badge.Get()) }).Style(
						s.FontSize(11),
						s.FontWeight(s.Medium),
						s.TextColor(colBadgeLightFg),
					)
				})
			})
		}
	})
}

func renderAccountQuickLink(m *MailModel, label string, acct AccountID, folder FolderID) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(28),
		s.Padding(0, 10),
		s.Radius(7),
		s.Align(s.Center),
		s.Gap(8),
		s.Hover(s.Background(colNavHover)),
		ui.Animate(trTactile),
	).OnClick(func() {
		m.activeAccount.Set(acct)
		m.activeFolder.Set(folder)
		m.ensureSelectionVisible()
	}).Children(func() {
		ui.Icon(icoInbox).Style(s.Width(13), s.Height(13), s.TextColor(colTextMuted))
		ui.Text(label).Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
	})
}
