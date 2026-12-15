package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// 联系人管理专用 Lucide 矢量图标（包级一次性解析）。
var (
	icoContacts = lucideSVG(`<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>`)
	icoUserPlus = lucideSVG(`<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><line x1="19" x2="19" y1="8" y2="14"/><line x1="22" x2="16" y1="11" y2="11"/>`)
)

var defaultContactGroupPresets = []string{"同事", "客户", "家人", "合作伙伴"}

// renderContactsDialog 渲染独立自适应「联系人」管理大弹窗，完整适配 Classic / Smartisan 双风格与浅/深色双主题。
func renderContactsDialog(m *MailModel) {
	if m.contacts == nil {
		return
	}
	cs := m.contacts

	renderAdaptiveDialog(cs.open, 44, 68, func(panel myui.Element) {
		smartisan := isSmartisanUI()

		hasQuery := myui.NewMemo(func() bool {
			return strings.TrimSpace(cs.search.Get()) != ""
		})
		hasGroups := myui.NewMemo(func() bool {
			return len(cs.groups.Get()) > 0
		})
		isEmpty := myui.NewMemo(func() bool {
			return len(cs.filtered.Get()) == 0
		})

		myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 1. 顶部标题与全局操作栏
			renderContactsHeader(m, cs, smartisan, hasQuery)

			// 2. 筛选范围与动态分组标签栏
			renderContactsFilterBar(m, cs, smartisan, hasGroups)

			// 3. 主体区：左侧联系人列表 + 右侧按需展开的新建/编辑表单面板
			bodyBg := s.Background(s.Transparent)
			if smartisan {
				bodyBg = smCanvasAttr(true)
			}
			myui.Row().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.MinHeight(0),
				bodyBg,
			).Children(func() {
				// 左侧联系人列表滚动区
				myui.ScrollView().Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(s.Fill),
				).Children(func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(12, 18, 20, 18),
						s.Gap(8),
					).Children(func() {
						myui.Show(isEmpty, func() {
							renderContactsEmptyState(m, cs, smartisan)
						})

						myui.For(cs.filtered, func(c mail.Contact) string { return c.Email }, func(initial mail.Contact) {
							renderContactRowCard(m, cs, initial, smartisan)
						})
					})
				})

				// 右侧按需展开的新建/编辑联系人表单面板
				myui.Show(cs.formOpen, func() {
					renderContactFormDrawer(m, cs, smartisan)
				})
			})
		})
	})
}

func renderContactsHeader(m *MailModel, cs *contactsState, smartisan bool, hasQuery *myui.Memo[bool]) {
	var searchBoxSt s.Attr
	if smartisan {
		searchBoxSt = s.Of(
			s.Width(250),
			s.Height(32),
			s.Padding(0, 10),
			s.Align(s.Center),
			s.Gap(7),
			smInputAttr(true, 8),
		)
	} else {
		searchBoxSt = s.Of(
			s.Width(250),
			s.Height(32),
			s.Padding(0, 10),
			s.Radius(9),
			s.Align(s.Center),
			s.Gap(7),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
		)
	}

	var createBtnSt s.Attr
	createFg := primaryBtnTextColor(smartisan)
	if smartisan {
		createBtnSt = s.Of(
			s.Height(32),
			s.Padding(0, 12),
			s.Align(s.Center),
			s.Gap(6),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			smPrimaryButtonAttr(true, "accent", 8, true),
		)
	} else {
		createBtnSt = s.Of(
			s.Height(32),
			s.Padding(0, 13),
			s.Radius(999),
			s.Align(s.Center),
			s.Gap(6),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Background(colArcPrimaryBg),
			s.BorderWidth(1),
			s.BorderColor(colArcPrimaryBorder),
			s.Hover(s.Background(colArcPrimaryHover)),
			s.Pressed(s.Scale(0.96)),
			myui.Animate(trTactile),
		)
	}

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(14, 20),
		smChromeTopAttr(smartisan),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
	).Children(func() {
		// 左侧标题与计数
		myui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0)).Children(func() {
			var badgeSt s.Attr
			if smartisan {
				badgeSt = s.Of(s.Width(32), s.Height(32), centerBoth, smButtonAttr(true, 9, false))
			} else {
				badgeSt = s.Of(
					s.Width(32), s.Height(32), s.Radius(9), centerBoth,
					s.Background(colSubtleBg),
					s.BorderWidth(1), s.BorderColor(colBorder),
				)
			}
			myui.Row().Style(badgeSt, s.NoShrink(true)).Children(func() {
				myui.Icon(icoContacts).Style(s.Width(16), s.Height(16), s.TextColor(uiTextPrimaryCol()))
			})
			myui.Column().Style(s.Gap(1), s.MinWidth(0)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Text("联系人").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
					countBadgeAttr, countBadgeFg := smCounterBadgeAttr(smartisan, false)
					myui.Row().Style(
						s.Height(20),
						s.Padding(0, 8),
						centerBoth,
						countBadgeAttr,
					).Children(func() {
						myui.Text(func() string {
							total := cs.counts.Get().All
							shown := len(cs.filtered.Get())
							if shown == total {
								return fmt.Sprintf("%d 位", total)
							}
							return fmt.Sprintf("%d / %d 位", shown, total)
						}).Style(s.FontSize(11), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(countBadgeFg), s.SingleLine(true))
					})
				})
				myui.Text("通讯录自动收录往来联系人，支持分组管理与写信优先补全").Style(
					s.FontSize(11.5), s.TextColor(uiTextMutedCol()), s.SingleLine(true),
				)
			})
		})

		// 右侧搜索框 + 新建联系人 + 关闭按钮
		myui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
			myui.Row().Style(searchBoxSt).Children(func() {
				myui.Icon(icoSearch).Style(s.Width(13.5), s.Height(13.5), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
				myui.TextInputBase(cs.search).
					Placeholder("搜索姓名、邮箱、分组或备注").
					Label("搜索联系人").
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(12.5),
						s.TextColor(uiTextPrimaryCol()),
						s.Background(s.Transparent),
					)
				myui.Show(hasQuery, func() {
					myui.Row().Label("清空联系人搜索").Style(
						s.Width(18), s.Height(18), s.Radius(5), centerBoth, s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(uiRowHoverBg())),
						myui.Animate(trTactile),
					).OnClick(func() {
						cs.search.Set("")
					}).Children(func() {
						myui.Icon(icoClose).Style(s.Width(11), s.Height(11), s.TextColor(uiTextMutedCol()))
					})
				})
			})

			myui.Row().Label("新建联系人").Style(createBtnSt).OnClick(func() {
				m.StartCreateContact()
			}).Children(func() {
				myui.Icon(icoUserPlus).Style(s.Width(13.5), s.Height(13.5), s.TextColor(createFg))
				myui.Text("新建联系人").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(createFg), s.SingleLine(true))
			})

			renderDialogCloseBtn(func() {
				m.CloseContactsDialog()
			})
		})
	})
}

func renderContactsFilterBar(m *MailModel, cs *contactsState, smartisan bool, hasGroups *myui.Memo[bool]) {
	barBg := s.Background(colMainBg)
	if smartisan {
		barBg = smCanvasAttr(true)
	}
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(10, 20, 10, 20),
		s.Gap(8),
		barBg,
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(uiBorderSubtleCol()),
	).Children(func() {
		// 第一行：范围筛选（全部 / 星标 / 手动添加 / 自动收录）
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			renderContactScopePill(m, cs, smartisan, "all", "全部", func() int { return cs.counts.Get().All })
			renderContactScopePill(m, cs, smartisan, "starred", "星标", func() int { return cs.counts.Get().Starred })
			renderContactScopePill(m, cs, smartisan, mail.ContactSourceManual, "手动添加", func() int { return cs.counts.Get().Manual })
			renderContactScopePill(m, cs, smartisan, mail.ContactSourceAuto, "自动收录", func() int { return cs.counts.Get().Auto })
		})

		// 第二行：动态分组标签 Chip（有分组时展示）
		myui.Show(hasGroups, func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(4), s.Padding(0, 4, 0, 0), s.NoShrink(true)).Children(func() {
					myui.Icon(icoTag).Style(s.Width(11.5), s.Height(11.5), s.TextColor(uiTextMutedCol()))
					myui.Text("分组").Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()), s.SingleLine(true))
				})
				myui.For(cs.groups, func(g mail.ContactGroupCount) string { return g.Name }, func(initial mail.ContactGroupCount) {
					groupName := initial.Name
					isActive := myui.NewMemo(func() bool {
						return strings.EqualFold(cs.group.Get(), groupName)
					})
					groupCount := myui.NewMemo(func() int {
						for _, item := range cs.groups.Get() {
							if strings.EqualFold(item.Name, groupName) {
								return item.Count
							}
						}
						return 0
					})
					renderContactGroupChip(smartisan, groupName, groupCount, isActive, func() {
						m.ToggleContactsGroup(groupName)
					})
				})
			})
		})
	})
}

func renderContactScopePill(m *MailModel, cs *contactsState, smartisan bool, scopeID, label string, countFn func() int) {
	textSec := uiTextSecondaryCol()
	textMuted := uiTextMutedCol()
	isSel := myui.NewMemo(func() bool {
		return cs.scope.Get() == scopeID
	})
	var pillSt s.Attr
	if smartisan {
		selSt := smPressedAttr(true, 7.5, smBorderStrong, true)
		unselSt := smButtonAttr(true, 7.5, true)
		pillSt = s.Of(
			s.Height(28),
			s.Padding(0, 11),
			s.Align(s.Center),
			s.Gap(6),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isSel.Get() {
					return selSt
				}
				return unselSt
			}),
		)
	} else {
		pillSt = s.Of(
			s.Height(28),
			s.Padding(0, 11),
			s.Radius(999),
			s.Align(s.Center),
			s.Gap(6),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if isSel.Get() {
					return colAccentSoft
				}
				return colCardBg
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if isSel.Get() {
					return colArcSelBorder
				}
				return colBorder
			}),
			s.Hover(s.Background(colNavHover)),
			s.Pressed(s.Scale(0.97)),
			myui.Animate(trTactile),
		)
	}

	myui.Row().Label("筛选" + label).Style(pillSt).OnClick(func() {
		m.SetContactsScope(scopeID)
	}).Children(func() {
		myui.Text(label).Style(
			s.FontSize(12),
			s.FontWeight(func() s.Weight {
				if isSel.Get() {
					return s.Semibold
				}
				return s.Regular
			}),
			s.TextColor(func() s.Color {
				if isSel.Get() {
					if smartisan {
						return smAccent
					}
					return colArcSelFg
				}
				return textSec
			}),
			s.SingleLine(true),
		)
		myui.Text(func() string { return strconv.Itoa(countFn()) }).Style(
			s.FontSize(11),
			s.FontFeatures("tnum"),
			s.TextColor(func() s.Color {
				if isSel.Get() {
					if smartisan {
						return smAccent
					}
					return colArcSelFg
				}
				return textMuted
			}),
			s.SingleLine(true),
		)
	})
}

func renderContactGroupChip(smartisan bool, name string, count *myui.Memo[int], isActive *myui.Memo[bool], onClick func()) {
	textSec := uiTextSecondaryCol()
	var st s.Attr
	if smartisan {
		selSt := smPressedAttr(true, 6.5, smAccent, true)
		unselSt := smButtonAttr(true, 6.5, true)
		st = s.Of(
			s.Height(24),
			s.Padding(0, 9),
			s.Align(s.Center),
			s.Gap(4),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isActive.Get() {
					return selSt
				}
				return unselSt
			}),
		)
	} else {
		st = s.Of(
			s.Height(24),
			s.Padding(0, 9),
			s.Radius(999),
			s.Align(s.Center),
			s.Gap(4),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if isActive.Get() {
					return colAccentSoft
				}
				return colSubtleBg
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if isActive.Get() {
					return colArcSelBorder
				}
				return colBorder
			}),
			s.Hover(s.Background(colNavHover)),
			s.Pressed(s.Scale(0.97)),
			myui.Animate(trTactile),
		)
	}
	myui.Row().Label("分组 " + name).Style(st).OnClick(onClick).Children(func() {
		myui.Text(name).Style(
			s.FontSize(11.5),
			s.FontWeight(func() s.Weight {
				if isActive.Get() {
					return s.Medium
				}
				return s.Regular
			}),
			s.TextColor(func() s.Color {
				if isActive.Get() {
					if smartisan {
						return smAccent
					}
					return colArcSelFg
				}
				return textSec
			}),
			s.SingleLine(true),
		)
		myui.Text(func() string { return strconv.Itoa(count.Get()) }).Style(
			s.FontSize(10.5),
			s.FontFeatures("tnum"),
			s.TextColor(uiTextMutedCol()),
			s.SingleLine(true),
		)
	})
}

func renderContactsEmptyState(m *MailModel, cs *contactsState, smartisan bool) {
	hasFilter := myui.NewMemo(func() bool {
		return strings.TrimSpace(cs.search.Get()) != "" || cs.scope.Get() != "all" || cs.group.Get() != ""
	})
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(64, 24),
		centerBoth,
		s.Gap(10),
	).Children(func() {
		myui.Icon(icoContacts).Style(s.Width(30), s.Height(30), s.TextColor(uiTextMutedCol()))
		myui.Text(func() string {
			if hasFilter.Get() {
				return "未找到匹配的联系人"
			}
			return "通讯录暂时为空"
		}).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
		myui.Text(func() string {
			if hasFilter.Get() {
				return "尝试调整搜索关键词，或重置筛选条件查看全部联系人"
			}
			return "同步或发送邮件时会自动收录联系人，你也可以点击「新建联系人」手动添加"
		}).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))

		myui.Show(hasFilter, func() {
			var resetSt s.Attr
			if smartisan {
				resetSt = s.Of(s.Height(30), s.Padding(0, 12), centerBoth, s.Cursor(s.CursorPointer), smButtonAttr(true, 8, true))
			} else {
				resetSt = s.Of(
					s.Height(30), s.Padding(0, 12), s.Radius(8), centerBoth, s.Cursor(s.CursorPointer),
					s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
					s.Hover(s.Background(colRowHover)),
					myui.Animate(trTactile),
				)
			}
			myui.Row().Style(resetSt).OnClick(func() {
				cs.search.Set("")
				cs.scope.Set("all")
				cs.group.Set("")
			}).Children(func() {
				myui.Text("重置筛选").Style(s.FontSize(12), s.TextColor(uiTextPrimaryCol()))
			})
		})
	})
}

func renderContactRowCard(m *MailModel, cs *contactsState, initial mail.Contact, smartisan bool) {
	emailKey := strings.ToLower(initial.Email)
	avBg, avFg, avBorder := avatarColorsFor(emailKey)
	textSec := uiTextSecondaryCol()
	textMuted := uiTextMutedCol()

	// 通过 byEmail 响应读取该联系人最新状态，切换星标或保存编辑时零闪烁局部更新
	cur := myui.NewMemo(func() mail.Contact {
		if latest, ok := cs.byEmail.Get()[emailKey]; ok {
			return latest
		}
		return initial
	})
	isConfirmDel := myui.NewMemo(func() bool {
		return cs.confirmDeleteEmail.Get() == emailKey
	})
	notConfirmDel := myui.NewMemo(func() bool {
		return cs.confirmDeleteEmail.Get() != emailKey
	})
	isEditingThis := myui.NewMemo(func() bool {
		return cs.formOpen.Get() && cs.formMode.Get() == "edit" && strings.EqualFold(cs.formOrigEmail.Get(), emailKey)
	})
	groupsMemo := myui.NewMemoFunc(func() []string {
		return mail.ParseContactGroups(cur.Get().GroupName)
	}, slices.Equal)
	hasNotes := myui.NewMemo(func() bool {
		return strings.TrimSpace(cur.Get().Notes) != ""
	})

	var cardSt s.Attr
	if smartisan {
		idleSt := smCardAttr(true, 10)
		editSt := s.Of(
			smCardAttr(true, 10),
			s.BorderColor(smAccent),
		)
		cardSt = s.Of(
			s.Width(s.Fill),
			s.Padding(12, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
			s.Dynamic(func() s.Attr {
				if isEditingThis.Get() {
					return editSt
				}
				return idleSt
			}),
			s.Hover(s.Background(smCardHover)),
			myui.Animate(trTactile),
		)
	} else {
		cardSt = s.Of(
			s.Width(s.Fill),
			s.Padding(12, 14),
			s.Radius(11),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
			s.Background(func() s.Color {
				if isEditingThis.Get() {
					return colRowSelected
				}
				return colMetaCardBg
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if isEditingThis.Get() {
					return colArcSelBorder
				}
				return colBorderSubtle
			}),
			s.Hover(s.Background(colRowHover), s.BorderColor(colBorder)),
			myui.Animate(trTactile),
		)
	}

	myui.Row().Style(cardSt).Children(func() {
		// 左侧：头像 + 联系人信息
		myui.Row().Style(s.Align(s.Center), s.Gap(12), s.MinWidth(0), s.Grow(1)).Children(func() {
			// 头像圆标
			myui.Row().Style(
				s.Width(38), s.Height(38), s.Radius(19), centerBoth, s.NoShrink(true),
				s.Background(avBg),
				s.BorderWidth(1),
				s.BorderColor(avBorder),
			).Children(func() {
				myui.Text(func() string {
					c := cur.Get()
					return mail.AvatarInitials(c.DisplayName, c.Email)
				}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(avFg))
			})

			// 姓名、标签、邮箱、备注与往来摘要
			myui.Column().Style(s.Gap(3), s.MinWidth(0), s.Grow(1)).Children(func() {
				// 第一行：姓名 + 来源微标 + 分组标签
				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					myui.Text(func() string {
						c := cur.Get()
						if strings.TrimSpace(c.DisplayName) != "" {
							return c.DisplayName
						}
						return c.Email
					}).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))

					// 来源小标签
					myui.Row().Style(
						s.Height(18), s.Padding(0, 6), centerBoth, s.NoShrink(true),
						s.Radius(5),
						s.Background(colSubtleBg),
						s.BorderWidth(1),
						s.BorderColor(colBorderSubtle),
					).Children(func() {
						myui.Text(func() string {
							if cur.Get().Source == mail.ContactSourceManual {
								return "手动"
							}
							return "自动"
						}).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(uiTextMutedCol()), s.SingleLine(true))
					})

					// 分组标签列表
					myui.For(groupsMemo, func(g string) string { return g }, func(g string) {
						groupText := g
						myui.Row().Style(
							s.Height(18), s.Padding(0, 7), centerBoth, s.NoShrink(true),
							smMiniTagAttr(smartisan, colAccentBlue, colAccentSoft, 5),
						).Children(func() {
							myui.Text(groupText).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(uiAccentCol()), s.SingleLine(true))
						})
					})
				})

				// 第二行：邮箱地址 + 备注摘要
				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
					myui.Text(emailKey).Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()), s.SingleLine(true), s.NoShrink(true))
					myui.Show(hasNotes, func() {
						myui.Text("·").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
						myui.Text(func() string { return cur.Get().Notes }).Style(
							s.FontSize(12), s.TextColor(uiTextMutedCol()), s.SingleLine(true), s.MinWidth(0), s.Grow(1),
						)
					})
				})

				// 第三行：往来次数与最近联系时间
				myui.Text(func() string {
					return formatContactActivitySummary(cur.Get())
				}).Style(s.FontSize(11), s.TextColor(uiTextMutedCol()), s.SingleLine(true))
			})
		})

		// 右侧：操作按钮条（星标 / 写信 / 往来邮件 / 编辑 / 删除或二次确认）
		myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
			// 星标切换
			renderContactDynamicIconAction(smartisan, "切换星标 "+emailKey, func() *myui.SVG {
				if cur.Get().Starred {
					return icoStarFilled
				}
				return icoStar
			}, func() s.Color {
				if cur.Get().Starred {
					return colAccentAmber
				}
				return textMuted
			}, func() {
				m.ToggleContactStar(emailKey)
			})

			// 一键写信
			renderContactTextAction(smartisan, icoCompose, "写信", "写信给 "+emailKey, func() {
				m.ComposeToContact(emailKey)
			})

			// 往来邮件
			renderContactTextAction(smartisan, icoMail, "往来", "查看往来邮件 "+emailKey, func() {
				m.OpenHistoryForContact(emailKey)
			})

			// 编辑
			renderContactStaticIconAction(smartisan, "编辑联系人 "+emailKey, icoEditPencil, textSec, func() {
				m.StartEditContact(emailKey)
			})

			// 删除（两步防误删内联确认）
			myui.Show(notConfirmDel, func() {
				renderContactStaticIconAction(smartisan, "删除联系人 "+emailKey, icoTrash, textMuted, func() {
					m.RequestDeleteContact(emailKey)
				})
			})
			myui.Show(isConfirmDel, func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
					myui.Row().Label("确认删除 "+emailKey).Style(
						s.Height(26), s.Padding(0, 9), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
						s.Background(colArcErrorBg),
						s.BorderWidth(1), s.BorderColor(colArcErrorBorder),
						s.Pressed(s.Scale(0.96)),
						myui.Animate(trTactile),
					).OnClick(func() {
						m.ConfirmDeleteContact(emailKey)
					}).Children(func() {
						myui.Text("确认删除").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(colArcErrorFg), s.SingleLine(true))
					})

					myui.Row().Label("取消删除 "+emailKey).Style(
						s.Height(26), s.Padding(0, 8), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
						s.Background(colSubtleBg),
						s.BorderWidth(1), s.BorderColor(colBorder),
						s.Hover(s.Background(colRowHover)),
						myui.Animate(trTactile),
					).OnClick(func() {
						m.CancelDeleteContact()
					}).Children(func() {
						myui.Text("取消").Style(s.FontSize(11.5), s.TextColor(uiTextSecondaryCol()), s.SingleLine(true))
					})
				})
			})
		})
	})
}

func contactIconActionStyle(smartisan bool) s.Attr {
	if smartisan {
		return s.Of(s.Width(28), s.Height(28), centerBoth, s.Cursor(s.CursorPointer), smButtonAttr(true, 7, true))
	}
	return s.Of(
		s.Width(28), s.Height(28), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
		s.Background(colCardBg),
		s.BorderWidth(1), s.BorderColor(colBorder),
		s.Hover(s.Background(colSubtleBg), s.BorderColor(colBorderStrong)),
		s.Pressed(s.Scale(0.94)),
		myui.Animate(trTactile),
	)
}

func renderContactStaticIconAction(smartisan bool, label string, icon *myui.SVG, color s.Color, onClick func()) {
	myui.Row().Label(label).Style(contactIconActionStyle(smartisan)).OnClick(onClick).Children(func() {
		myui.Icon(icon).Style(s.Width(13.5), s.Height(13.5), s.TextColor(color))
	})
}

func renderContactDynamicIconAction(smartisan bool, label string, iconFn func() *myui.SVG, colorFn func() s.Color, onClick func()) {
	myui.Row().Label(label).Style(contactIconActionStyle(smartisan)).OnClick(onClick).Children(func() {
		myui.Icon(iconFn).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colorFn))
	})
}

func renderContactTextAction(smartisan bool, icon *myui.SVG, text, label string, onClick func()) {
	var st s.Attr
	if smartisan {
		st = s.Of(s.Height(28), s.Padding(0, 9), s.Gap(5), centerBoth, s.Cursor(s.CursorPointer), smButtonAttr(true, 7, true))
	} else {
		st = s.Of(
			s.Height(28), s.Padding(0, 9), s.Radius(7), s.Gap(5), centerBoth, s.Cursor(s.CursorPointer),
			s.Background(colCardBg),
			s.BorderWidth(1), s.BorderColor(colBorder),
			s.Hover(s.Background(colSubtleBg), s.BorderColor(colBorderStrong)),
			s.Pressed(s.Scale(0.96)),
			myui.Animate(trTactile),
		)
	}
	myui.Row().Label(label).Style(st).OnClick(onClick).Children(func() {
		myui.Icon(icon).Style(s.Width(12.5), s.Height(12.5), s.TextColor(uiTextSecondaryCol()))
		myui.Text(text).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
	})
}

func formatContactActivitySummary(c mail.Contact) string {
	var parts []string
	if c.InteractionCount > 0 {
		parts = append(parts, fmt.Sprintf("往来 %d 次", c.InteractionCount))
	} else {
		parts = append(parts, "尚未往来")
	}
	if !c.LastContactedAt.IsZero() {
		shortTime, _, _ := mail.FormatMessageTimes(c.LastContactedAt)
		if shortTime != "" {
			parts = append(parts, "最近联系 "+shortTime)
		}
	}
	return strings.Join(parts, " · ")
}

func renderContactFormDrawer(m *MailModel, cs *contactsState, smartisan bool) {
	hasErr := myui.NewMemo(func() bool {
		return strings.TrimSpace(cs.formErr.Get()) != ""
	})
	quickGroups := myui.NewMemoFunc(func() []string {
		seen := map[string]bool{}
		out := make([]string, 0, len(defaultContactGroupPresets)+4)
		add := func(name string) {
			n := strings.TrimSpace(name)
			if n == "" {
				return
			}
			k := strings.ToLower(n)
			if seen[k] {
				return
			}
			seen[k] = true
			out = append(out, n)
		}
		for _, g := range defaultContactGroupPresets {
			add(g)
		}
		for _, g := range cs.groups.Get() {
			add(g.Name)
		}
		return out
	}, slices.Equal)

	drawerBg := s.Background(colCardBg)
	if smartisan {
		drawerBg = smCardAttr(true, 0)
	}

	myui.Column().Style(
		s.Width(340),
		s.Height(s.Fill),
		s.NoShrink(true),
		drawerBg,
		s.BorderWidth(0, 0, 0, 1),
		s.BorderColor(uiBorderCol()),
	).Children(func() {
		// 表单顶栏
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(14, 18),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(uiBorderSubtleCol()),
		).Children(func() {
			myui.Text(func() string {
				if cs.formMode.Get() == "edit" {
					return "编辑联系人"
				}
				return "新建联系人"
			}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))

			myui.Row().Label("关闭联系人表单").Style(
				s.Width(26), s.Height(26), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
				s.Hover(s.Background(uiRowHoverBg())),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.CloseContactForm()
			}).Children(func() {
				myui.Icon(icoClose).Style(s.Width(13), s.Height(13), s.TextColor(uiTextMutedCol()))
			})
		})

		// 表单字段滚动区
		myui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(16, 18), s.Gap(14)).Children(func() {
				renderContactFormInputField(smartisan, "姓名", "例如：林致远", "联系人姓名", cs.formName)
				renderContactFormInputField(smartisan, "邮箱地址", "name@example.com", "联系人邮箱", cs.formEmail)

				// 分组标签输入 + 快捷分组建议
				myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					renderContactFormInputField(smartisan, "分组标签", "多个分组用逗号分隔，如：同事, 客户", "联系人分组", cs.formGroup)
					myui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true)).Children(func() {
						myui.For(quickGroups, func(g string) string { return g }, func(g string) {
							tag := g
							selected := myui.NewMemo(func() bool {
								for _, curG := range mail.ParseContactGroups(cs.formGroup.Get()) {
									if strings.EqualFold(curG, tag) {
										return true
									}
								}
								return false
							})
							renderArcChip(tag, selected.Get, func() {
								m.AppendContactFormGroup(tag)
							})
						})
					})
				})

				// 备注输入
				var notesSt s.Attr
				if smartisan {
					notesSt = s.Of(s.Width(s.Fill), s.Height(76), s.Padding(8, 10), smTextAreaAttr(true, 8))
				} else {
					notesSt = s.Of(
						s.Width(s.Fill), s.Height(76), s.Padding(8, 10), s.Radius(8),
						s.Background(colMetaCardBg),
						s.BorderWidth(1), s.BorderColor(colBorder),
					)
				}
				myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					myui.Text("备注").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
					myui.TextAreaBase(cs.formNotes).
						Placeholder("记录公司、职位或合作备注…").
						Label("联系人备注").
						Style(
							notesSt,
							s.FontSize(12.5),
							s.LineHeight(1.5),
							s.TextColor(uiTextPrimaryCol()),
						)
				})

				// 星标联系人开关
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, 12),
					s.Radius(9),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Background(colMetaCardBg),
					s.BorderWidth(1),
					s.BorderColor(colBorderSubtle),
				).Children(func() {
					myui.Column().Style(s.Gap(1)).Children(func() {
						myui.Text("设为星标联系人").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
						myui.Text("星标联系人在列表与写信补全中优先展示").Style(s.FontSize(11), s.TextColor(uiTextMutedCol()))
					})
					renderArcSwitch(cs.formStarred, func(v bool) {
						cs.formStarred.Set(v)
					})
				})

				// 校验错误提示条
				myui.Show(hasErr, func() {
					myui.Row().Style(
						s.Width(s.Fill),
						s.Padding(9, 11),
						s.Radius(8),
						s.Align(s.Center),
						s.Gap(7),
						s.Background(colArcErrorBg),
						s.BorderWidth(1),
						s.BorderColor(colArcErrorBorder),
					).Children(func() {
						myui.Icon(icoInfo).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colArcErrorIcon), s.NoShrink(true))
						myui.Text(cs.formErr).Style(s.FontSize(12), s.TextColor(colArcErrorFg), s.Grow(1))
					})
				})
			})
		})

		// 表单底部保存与取消操作栏
		var cancelBtnSt, saveBtnSt s.Attr
		saveFg := primaryBtnTextColor(smartisan)
		if smartisan {
			cancelBtnSt = s.Of(s.Height(34), s.Padding(0, 14), centerBoth, s.Cursor(s.CursorPointer), smButtonAttr(true, 8, true))
			saveBtnSt = s.Of(s.Height(34), s.Grow(1), centerBoth, s.Cursor(s.CursorPointer), smPrimaryButtonAttr(true, "accent", 8, true))
		} else {
			cancelBtnSt = s.Of(
				s.Height(34), s.Padding(0, 14), s.Radius(9), centerBoth, s.Cursor(s.CursorPointer),
				s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
				s.Hover(s.Background(colRowHover)),
				myui.Animate(trTactile),
			)
			saveBtnSt = s.Of(
				s.Height(34), s.Grow(1), s.Radius(9), centerBoth, s.Cursor(s.CursorPointer),
				s.Background(colArcPrimaryBg), s.BorderWidth(1), s.BorderColor(colArcPrimaryBorder),
				s.Hover(s.Background(colArcPrimaryHover)),
				s.Pressed(s.Scale(0.98)),
				myui.Animate(trTactile),
			)
		}

		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 18),
			s.Gap(8),
			s.Align(s.Center),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(uiBorderSubtleCol()),
		).Children(func() {
			myui.Row().Label("取消保存联系人").Style(cancelBtnSt).OnClick(func() {
				m.CloseContactForm()
			}).Children(func() {
				myui.Text("取消").Style(s.FontSize(12.5), s.TextColor(uiTextSecondaryCol()))
			})
			myui.Row().Label("保存联系人").Style(saveBtnSt).OnClick(func() {
				m.SaveContactForm()
			}).Children(func() {
				myui.Text("保存联系人").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(saveFg))
			})
		})
	})
}

func renderContactFormInputField(smartisan bool, title, placeholder, label string, sig *myui.Signal[string]) {
	var boxSt s.Attr
	if smartisan {
		boxSt = s.Of(s.Width(s.Fill), s.Height(34), s.Padding(0, 10), s.Align(s.Center), smInputAttr(true, 8))
	} else {
		boxSt = s.Of(
			s.Width(s.Fill), s.Height(34), s.Padding(0, 10), s.Radius(8), s.Align(s.Center),
			s.Background(colMetaCardBg),
			s.BorderWidth(1), s.BorderColor(colBorder),
		)
	}
	myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
		myui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
		myui.Row().Style(boxSt).Children(func() {
			myui.TextInputBase(sig).
				Placeholder(placeholder).
				Label(label).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(12.5),
					s.TextColor(uiTextPrimaryCol()),
					s.Background(s.Transparent),
				)
		})
	})
}
