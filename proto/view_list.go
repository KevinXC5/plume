package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type accountSegment struct {
	id    AccountID
	label string
}

var accountSegments = []accountSegment{
	{id: AccountAll, label: "全部"},
	{id: AccountWork, label: "工作"},
	{id: AccountPers, label: "个人"},
	{id: AccountICloud, label: "iCloud"},
}

func renderEmailListPane(m *MailModel) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colMainBg),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(colBorder),
	).Children(func() {
		// 顶部标题栏（可拖动窗口）
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(50),
			s.Padding(8, 14, 4, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).DragWindow().Children(func() {
			// 当前视图名称 + 排序下拉
			sortTrigger := ui.Row().Style(
				s.Padding(4, 6),
				s.Radius(7),
				s.Align(s.Center),
				s.Gap(4),
				s.Hover(s.Background(colSubtleBg)),
				s.Pressed(s.Scale(0.97)),
				ui.Animate(trTactile),
			).OnClick(func() {
				m.sortMenuOpen.Set(!m.sortMenuOpen.Peek())
			}).Children(func() {
				ui.Text(func() string { return folderTitle(m.activeFolder.Get()) }).Style(
					s.FontSize(15),
					s.FontWeight(s.Bold),
					s.TextColor(colTextPrimary),
				)
				ui.Icon(icoChevronDown).Style(s.Width(13), s.Height(13), s.TextColor(colTextMuted))
			})

			ui.Popover(sortTrigger, m.sortMenuOpen, func(panel ui.Element) {
				styleArcPopover(panel, 160)
				renderCheckPopoverItem("最新优先", func() bool { return m.sortMode.Get() == "newest" }, func() {
					m.sortMode.Set("newest")
					m.sortMenuOpen.Set(false)
				})
				renderCheckPopoverItem("最早优先", func() bool { return m.sortMode.Get() == "oldest" }, func() {
					m.sortMode.Set("oldest")
					m.sortMenuOpen.Set(false)
				})
				renderCheckPopoverItem("未读置顶", func() bool { return m.sortMode.Get() == "unread" }, func() {
					m.sortMode.Set("unread")
					m.sortMenuOpen.Set(false)
				})
			})

			// 右侧 AI 助手按钮 & 筛选按钮
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Row().Style(
					styleSecondaryBtn,
					s.Width(30),
					s.Height(28),
					centerBoth,
				).OnClick(func() {
					m.aiSummaryOpen.Set(!m.aiSummaryOpen.Peek())
				}).Children(func() {
					ui.Icon(icoSparkles).Style(
						s.Width(13.5),
						s.Height(13.5),
						s.TextColor(func() s.Color {
							if m.aiSummaryOpen.Get() {
								return colAccentIndigo
							}
							return colTextSecondary
						}),
					)
				})

				filterBtn := ui.Box().Style(
					styleSecondaryBtn,
					s.Width(30),
					s.Height(28),
				).OnClick(func() {
					m.filterMenuOpen.Set(!m.filterMenuOpen.Peek())
				}).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), centerBoth).Children(func() {
						ui.Icon(icoSliders).Style(
							s.Width(13.5),
							s.Height(13.5),
							s.TextColor(func() s.Color {
								if m.activeFilterN.Get() > 0 {
									return colAccentBlue
								}
								return colTextSecondary
							}),
						)
					})
					hasFilters := ui.NewMemo(func() bool { return m.activeFilterN.Get() > 0 })
					ui.Show(hasFilters, func() {
						ui.Box().Style(
							s.Position(s.Absolute),
							s.Top(3),
							s.Right(3),
							s.Width(6),
							s.Height(6),
							s.Radius(3),
							s.Background(colAccentBlue),
						)
					})
				})

				ui.Popover(filterBtn, m.filterMenuOpen, func(panel ui.Element) {
					styleArcPopover(panel, 176)
					renderCheckPopoverItem("仅看未读邮件", m.filterOnlyUnread.Get, func() {
						m.filterOnlyUnread.Set(!m.filterOnlyUnread.Peek())
						m.ensureSelectionVisible()
					})
					renderCheckPopoverItem("仅看含附件", m.filterOnlyAttach.Get, func() {
						m.filterOnlyAttach.Set(!m.filterOnlyAttach.Peek())
						m.ensureSelectionVisible()
					})
					renderCheckPopoverItem("仅看红旗标星", m.filterOnlyStar.Get, func() {
						m.filterOnlyStar.Set(!m.filterOnlyStar.Peek())
						m.ensureSelectionVisible()
					})
					ui.Show(func() bool { return m.activeFilterN.Get() > 0 }, func() {
						ui.Column().Style(s.Width(s.Fill)).Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(4, 0), s.Background(colBorderSubtle))
							renderPopoverItem(icoClose, "清除所有筛选", "", func() {
								m.filterOnlyUnread.Set(false)
								m.filterOnlyAttach.Set(false)
								m.filterOnlyStar.Set(false)
								m.filterMenuOpen.Set(false)
							})
						})
					})
				})
			})
		})

		// Arc UI Search Field（实时过滤 + ⌘K 命令面板入口）
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(4, 14, 8, 14),
		).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(9),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Align(s.Center),
				s.Gap(8),
			).Children(func() {
				ui.Icon(icoSearch).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextMuted))
				ui.TextInputBase(m.searchQuery).
					Placeholder("搜索邮件").
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.TextColor(colTextPrimary),
						s.Background(s.Transparent),
					)
				// ⌘K 快捷键芯片（点击直接弹出命令面板）
				ui.Row().Style(
					s.Height(20),
					s.Padding(0, 6),
					s.Radius(5),
					s.Background(colSecBtnBg),
					s.BorderWidth(1),
					s.BorderColor(colBorder),
					centerBoth,
					s.Hover(s.BorderColor(colBorderStrong)),
					s.Pressed(s.Scale(0.93)),
					ui.Animate(trTactile),
				).OnClick(func() {
					m.palette.Open.Set(true)
				}).Children(func() {
					ui.Text("⌘K").Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
				})
			})
		})

		// 同心圆角分段控制器（外 10px、内边距 3px、选中白滑块 7px + Magic Move 弹簧平移）
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(2, 14, 10, 14),
		).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(32),
				s.Padding(3),
				s.Radius(10),
				s.Background(colSegTrack),
				s.Gap(2),
			).Children(func() {
				for _, seg := range accountSegments {
					seg := seg
					isActive := ui.NewMemo(func() bool {
						return m.activeAccount.Get() == seg.id
					})
					ui.Box().Style(
						s.Grow(1),
						s.Height(s.Fill),
						s.Radius(7),
						s.Pressed(s.Scale(0.97)),
						ui.Animate(trTactile),
					).OnClick(func() {
						m.SelectAccount(seg.id)
					}).Children(func() {
						ui.Show(isActive, func() {
							ui.Box().Style(
								s.Position(s.Absolute),
								s.Top(0),
								s.Right(0),
								s.Bottom(0),
								s.Left(0),
								s.Radius(7),
								s.Background(colSegThumb),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
								ui.Animate(trSegThumb),
							)
						})
						ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), centerBoth).Children(func() {
							ui.Text(seg.label).Style(
								s.FontSize(12.5),
								s.FontWeight(func() s.Weight {
									if isActive.Get() {
										return s.Medium
									}
									return s.Regular
								}),
								s.TextColor(func() s.Color {
									if isActive.Get() {
										return colTextPrimary
									}
									return colTextSecondary
								}),
							)
						})
					})
				}
			})
		})

		// 邮件列表（ForStore 细粒度按行更新，切换选中态与已读态零全量重建）
		ui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(2, 10, 16, 10),
				s.Gap(4),
			).Children(func() {
				isEmpty := ui.NewMemo(func() bool { return len(m.filteredEmails.Get()) == 0 })
				ui.Show(isEmpty, func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(48, 20),
						centerBoth,
						s.Gap(10),
					).Children(func() {
						ui.Icon(icoInbox).Style(s.Width(28), s.Height(28), s.TextColor(colTextSubtle))
						ui.Text("当前条件下没有邮件").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
						ui.Row().Style(
							styleSecondaryBtn,
							s.Padding(6, 12),
						).OnClick(func() {
							m.ResetFilters()
						}).Children(func() {
							ui.Text("重置全部筛选").Style(s.FontSize(12), s.TextColor(colTextPrimary))
						})
					})
				})

				ui.ForStore(m.filteredEmails, func(e EmailItem) string { return e.ID }, func(item *ui.Store[EmailItem]) {
					renderEmailRow(m, item)
				})
			})
		})
	})
}

func renderEmailRow(m *MailModel, item *ui.Store[EmailItem]) {
	// 静态字段通过 Peek 读取，避免产生不必要的订阅
	snap := item.Peek()
	id := snap.ID
	avatarText := snap.AvatarText
	avatarColor := snap.AvatarColor
	sender := snap.Sender
	subject := snap.Subject
	preview := snap.Preview
	acct := snap.Account
	acctLabel := snap.AccountLabel
	timeShort := snap.TimeShort
	hasAttach := snap.HasAttachment

	// 可变状态精确订阅
	isSelected := ui.NewMemo(func() bool { return m.selectedID.Get() == id })
	isUnread := item.Select(func(e *EmailItem) bool { return e.Unread })
	isStarred := item.Select(func(e *EmailItem) bool { return e.Starred })

	tagBg, tagFg := accountTagColors(acct)

	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(11, 12),
		s.Radius(11),
		s.Gap(11),
		s.Align(s.Start),
		s.Background(func() s.Color {
			if isSelected.Get() {
				return colRowSelected
			}
			return s.Transparent
		}),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			if isSelected.Get() {
				return colSelBorder
			}
			return s.Transparent
		}),
		s.Shadow(func() s.BoxShadow {
			if isSelected.Get() {
				return s.BoxShadow{X: 0, Y: 1, Blur: 4, Color: colSecBtnShadow}
			}
			return s.BoxShadow{}
		}),
		s.Hover(s.Background(colRowHover)),
		s.Pressed(s.Scale(0.99)),
		ui.Animate(trRow),
	).OnClick(func() {
		m.SelectEmail(id)
	}).Children(func() {
		// 32px 彩色圆形头像
		ui.Row().Style(
			s.Width(32),
			s.Height(32),
			s.Radius(16),
			s.Margin(2, 0, 0, 0),
			centerBoth,
			s.Background(avatarColor),
		).Children(func() {
			ui.Text(avatarText).Style(
				s.FontSize(13),
				s.FontWeight(s.Semibold),
				s.TextColor(s.Hex("#FFFFFF")),
			)
		})

		// 右侧文本列
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			// 第 1 行：未读蓝点 + 发件人 | 来源标签 + 时间
			ui.Row().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(6),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0), s.Grow(1)).Children(func() {
					ui.Show(isUnread, func() {
						ui.Box().Style(
							s.Width(6),
							s.Height(6),
							s.Radius(3),
							s.Background(colAccentBlue),
							s.Exit(s.Opacity(0), s.Scale(0.2)),
							ui.Animate(trTactile),
						)
					})
					ui.Text(sender).Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.TextColor(colTextPrimary),
						s.SingleLine(true),
					)
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
					ui.Show(isStarred, func() {
						ui.Icon(icoStarFilled).Style(s.Width(11), s.Height(11), s.TextColor(colAccentAmber))
					})
					if acctLabel != "" {
						ui.Row().Style(
							s.Height(17),
							s.Padding(0, 6),
							s.Radius(4),
							centerBoth,
							s.Background(tagBg),
						).Children(func() {
							ui.Text(acctLabel).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(tagFg))
						})
					}
					ui.Text(timeShort).Style(s.FontSize(11), s.TextColor(colTextMuted))
				})
			})

			// 第 2 行：邮件主题 + 紧贴末尾的回形针附件图标
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5)).Children(func() {
				ui.Text(subject).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(colTextPrimary),
					s.SingleLine(true),
				)
				if hasAttach {
					ui.Icon(icoPaperclip).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
				}
			})

			// 第 3 行：单行浅色摘要
			ui.Text(preview).Style(
				s.Width(s.Fill),
				s.FontSize(12),
				s.TextColor(colTextMuted),
				s.SingleLine(true),
			)
		})
	})
}

func accountTagColors(a AccountID) (s.Color, s.Color) {
	switch a {
	case AccountPers:
		return colTagPersBg, colTagPersFg
	case AccountICloud:
		return colTagCloudBg, colTagCloudFg
	default:
		return colTagWorkBg, colTagWorkFg
	}
}
