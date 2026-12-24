package ui

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

type segTab struct {
	id    string
	label string
}

func renderListServiceIcon(m *MailModel, rowMsg *myui.Memo[mail.Message]) {
	type badge struct {
		provider mail.ProviderType
		address  string
	}
	myui.DynamicOn(func() badge {
		cur := rowMsg.Get()
		for _, account := range m.accounts.Get() {
			if account.ID == cur.AccountID {
				p := account.Provider
				if p == mail.ProviderDemo {
					switch cur.AccountID {
					case "demo-personal":
						p = mail.Provider163
					case "demo-icloud":
						p = mail.ProviderICloud
					}
				}
				return badge{p, account.Email}
			}
		}
		p := cur.Provider
		if p == mail.ProviderDemo {
			switch cur.AccountID {
			case "demo-personal":
				p = mail.Provider163
			case "demo-icloud":
				p = mail.ProviderICloud
			}
		}
		return badge{p, cur.AccountLabel}
	}, func(b badge) {
		myui.Row().Label("所属邮箱").Tooltip(b.address).Style(s.NoShrink(true), centerBoth).Children(func() {
			renderProviderBadge(b.provider, 17)
		})
	})
}

func renderEmailListPane(m *MailModel, collapse *myui.Animated) {
	smartisan := isSmartisanUI()
	textPri := uiTextPrimaryCol()
	textSec := uiTextSecondaryCol()
	textMuted := uiTextMutedCol()
	accentCol := uiAccentCol()
	accentSoft := uiAccentSoftBg()

	segTabs := myui.NewMemoFunc(func() []segTab {
		tabs := []segTab{{id: "", label: "全部"}}
		for _, a := range m.accounts.Get() {
			lbl := a.Label
			if lbl == "" {
				lbl = a.DisplayName
			}
			tabs = append(tabs, segTab{id: a.ID, label: lbl})
			if len(tabs) >= 6 {
				break
			}
		}
		return tabs
	}, slices.Equal)

	// 侧边栏收起时，邮件列表去掉独立悬浮卡片壳，直接融入左侧深色/浅色画布与 52px 细图标栏浑然一体，
	// 彻底避免卡片左边框切过红绿灯；展开时恢复独立悬浮圆角卡片。
	isCollapsed := myui.NewMemo(func() bool {
		return m.sidebarCollapsed.Get()
	})
	cardShellAttr := s.Dynamic(func() s.Attr {
		if isCollapsed.Get() {
			return s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 2, 0, 0))
		}
		return stylePaneCardShell
	})
	collapsedFlatAttr := s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Transparent),
		s.Radius(0),
		s.Overflow(s.Clip),
		s.BorderWidth(0),
		s.BorderColor(s.Transparent),
		s.Shadow([]s.BoxShadow{}),
	)
	expandedCardAttr := paneCardAttr(smartisan)
	listContainerAttr := s.Dynamic(func() s.Attr {
		if isCollapsed.Get() {
			return collapsedFlatAttr
		}
		return expandedCardAttr
	})

	myui.Column().Style(cardShellAttr).Children(func() {
		myui.Column().Style(listContainerAttr).Children(func() {
			// 顶部标题栏（可拖动窗口；拟物风展开态采用独立物理渐变顶栏，收起态融入画布无分割壳）
			sortHovered := myui.NewSignal(false)
			sortHighlighted := myui.NewMemo(func() bool {
				return sortHovered.Get() || m.sortMenuOpen.Get()
			})
			var headerChromeAttr s.Attr
			if smartisan {
				smTopChrome := smChromeTopAttr(true)
				headerChromeAttr = s.Dynamic(func() s.Attr {
					if isCollapsed.Get() {
						return s.Of()
					}
					return smTopChrome
				})
			}
			var sortSurface s.Attr
			if smartisan {
				smSortIdle := s.Of(
					s.Radius(7.5),
					s.Background(s.Transparent),
					s.BorderWidth(1),
					s.BorderColor(s.Transparent),
					s.Shadow(s.BoxShadow{}),
				)
				smSortHover := smButtonAttr(true, 7.5, false)
				smSortPressed := smPressedAttr(true, 7.5, smBorderStrong, false)
				sortSurface = s.Of(
					s.Dynamic(func() s.Attr {
						if m.sortMenuOpen.Get() {
							return smSortPressed
						}
						if sortHovered.Get() {
							return smSortHover
						}
						return smSortIdle
					}),
					s.Pressed(s.Scale(0.96), s.Y(0.5)),
					myui.Animate(trTactile),
				)
			} else {
				sortSurface = s.Of(
					s.Radius(999),
					s.Background(func() s.Color {
						if m.sortMenuOpen.Get() {
							return colExpandPillBg
						}
						if sortHovered.Get() {
							return colExpandTrackBg
						}
						return s.Transparent
					}),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						if sortHighlighted.Get() {
							return colExpandPillBorder
						}
						return s.Transparent
					}),
					s.Shadow(func() s.BoxShadow {
						if sortHighlighted.Get() {
							return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
						}
						return s.BoxShadow{}
					}),
					s.Hover(s.Scale(1.02)),
					s.Pressed(s.Scale(0.94)),
					myui.Animate(trTactile),
				)
			}
			barReader := myui.Current().TitleBar()
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(func() s.Length {
					// 展开态顶栏底边 = 4(外) + 2(壳) + 1(边框) + 44 = 51pt；收起态无壳无边框，顶栏高 47pt 保持底边严格 51pt 齐平
					if isCollapsed.Get() {
						return s.Px(47)
					}
					return s.Px(44)
				}),
				s.Dynamic(func() s.Attr {
					if isDarwinUI() {
						p := collapse.Get()
						// 展开态中心 = 7 + (44-7)/2 = 25.5pt；收起态中心 = 4 + (47-4)/2 = 25.5pt（均严格对齐红绿灯中线）；
						// 收起后按 c.TitleBar() 动态让出红绿灯右侧固定切换按钮，全屏无红绿灯时自动贴左对齐
						bottomPad := float32(7)
						if isCollapsed.Get() {
							bottomPad = 4
						}
						targetPad := darwinCollapsedListPadLeft(m, barReader.Get())
						return s.Of(s.Padding(0, 14-2*p, bottomPad, 10+(targetPad-10)*p), s.Gap(8))
					}
					topPad := float32(4)
					if isCollapsed.Get() {
						// 收起态无壳无边框，topPad=7 保持与展开态及左/右栏一致的 29pt 垂直中线
						topPad = 7
					}
					return s.Of(s.Padding(topPad, 14, 4, 10), s.Gap(8))
				}),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				headerChromeAttr,
			).DragWindow().Children(func() {
				sortTrigger := myui.Row().Label("排序方式").Style(
					s.Height(30),
					s.Padding(0, 9),
					s.MinWidth(0),
					s.Shrink(1),
					s.Align(s.Center),
					s.Gap(5),
					s.Cursor(s.CursorPointer),
					sortSurface,
				).OnHover(func(in bool) {
					sortHovered.Set(in)
				}).OnClick(func() {
					m.sortMenuOpen.Set(!m.sortMenuOpen.Peek())
				}).Children(func() {
					myui.Text(m.currentPaneTitle).Style(
						s.FontSize(15),
						s.FontWeight(s.Bold),
						s.TextColor(uiTextPrimaryCol()),
						s.SingleLine(true),
						s.MinWidth(0),
					)
					myui.Icon(icoChevronDown).Style(
						s.Width(13),
						s.Height(13),
						s.NoShrink(true),
						s.TextColor(func() s.Color {
							if smartisan && m.sortMenuOpen.Get() {
								return smAccent
							}
							if sortHighlighted.Get() {
								return textPri
							}
							return textMuted
						}),
						s.Rotate(func() float32 {
							if m.sortMenuOpen.Get() {
								return 180
							}
							return 0
						}),
						s.Y(func() float32 {
							if sortHovered.Get() && !m.sortMenuOpen.Get() {
								return 1.5
							}
							return 0
						}),
						myui.Animate(trTactile),
					)
				})

				myui.Popover(sortTrigger, m.sortMenuOpen, func(panel myui.Element) {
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

				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					// 独立同源可展开胶囊「同步全部」按钮（紧贴操作胶囊组左侧，高 30px 完全齐平）：
					// 静置为紧凑圆形图标，悬停展宽「同步全部」；全量同步进行中自动展宽显示实时进度（悬停可点停），完成后短暂绿色勾选确认。
					syncAllHovered := myui.NewSignal(false)
					syncAllRunning := m.activeFolderFullSyncing
					syncAllConfirm := myui.NewMemo(func() bool {
						return !syncAllRunning.Get() && m.listToolbarConfirmID.Get() == "sync-all"
					})
					syncAllStopHover := myui.NewMemo(func() bool {
						return syncAllRunning.Get() && syncAllHovered.Get()
					})
					syncAllShowSpinner := myui.NewMemo(func() bool {
						return syncAllRunning.Get() && !syncAllHovered.Get()
					})
					syncAllShowIcon := myui.NewMemo(func() bool {
						return !syncAllShowSpinner.Get()
					})
					syncAllExpanded := myui.NewMemo(func() bool {
						return syncAllRunning.Get() || syncAllConfirm.Get() || syncAllHovered.Get()
					})
					syncAllLabel := myui.NewMemo(func() string {
						if syncAllConfirm.Get() {
							return "已同步全部"
						}
						if syncAllStopHover.Get() {
							return "停止同步"
						}
						if syncAllRunning.Get() {
							synced := m.fullSyncSynced.Get()
							total := m.fullSyncTotal.Get()
							if total > 0 {
								return strconv.Itoa(synced) + "/" + strconv.Itoa(total)
							}
							if synced > 0 {
								return "已同步 " + strconv.Itoa(synced)
							}
							return "同步中…"
						}
						return "同步全部"
					})

					var syncAllSurface s.Attr
					if smartisan {
						smSyncIdle := smButtonAttr(true, 7.5, false)
						smSyncHover := s.Of(
							s.Radius(7.5),
							myui.GradientFill(myui.LinearGradient{From: smBtnHoverFrom, To: smBtnHoverTo, Angle: 180}),
							s.BorderWidth(1),
							s.BorderColor(smInputBorder),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: smCardShadow},
								s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
							),
						)
						smSyncStop := s.Of(
							smButtonAttr(true, 7.5, false),
							s.BorderColor(colArcErrorBorder),
						)
						smSyncConfirm := s.Of(
							s.Radius(7.5),
							s.Background(colArcSuccessBg),
							s.BorderWidth(1),
							s.BorderColor(colArcSuccessBorder),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
								s.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Color: smCardShadow},
							),
						)
						syncAllSurface = s.Of(
							s.Dynamic(func() s.Attr {
								if syncAllConfirm.Get() {
									return smSyncConfirm
								}
								if syncAllStopHover.Get() {
									return smSyncStop
								}
								if syncAllExpanded.Get() {
									return smSyncHover
								}
								return smSyncIdle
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
						syncAllSurface = s.Of(
							s.Radius(999),
							s.Background(func() s.Color {
								if syncAllConfirm.Get() {
									return colArcSuccessBg
								}
								if syncAllStopHover.Get() {
									return colDangerSoft
								}
								if syncAllExpanded.Get() {
									return colExpandPillBg
								}
								return colSecBtnBg
							}),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color {
								if syncAllConfirm.Get() {
									return colArcSuccessBorder
								}
								if syncAllStopHover.Get() {
									return colArcErrorBorder
								}
								if syncAllExpanded.Get() {
									return colExpandPillBorder
								}
								return colBorder
							}),
							s.Shadow(func() s.BoxShadow {
								if syncAllConfirm.Get() {
									return s.BoxShadow{}
								}
								if syncAllExpanded.Get() {
									return s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}
								}
								return s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}
							}),
							s.Pressed(s.Scale(0.93)),
							myui.Animate(trExpandBtn),
						)
					}

					myui.Row().Label("同步全部").Tooltip("同步当前文件夹所有邮件").Style(
						s.Height(30),
						s.Width(func() s.Length {
							if syncAllExpanded.Get() {
								return s.Px(estimateExpandedPillWidthWithPad(syncAllLabel.Get(), 7))
							}
							return s.Px(30)
						}),
						s.Padding(0, 7),
						s.Align(s.Center),
						s.Justify(s.Start),
						s.Overflow(s.Clip),
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						syncAllSurface,
					).OnHover(func(in bool) {
						syncAllHovered.Set(in)
					}).OnClick(func() {
						m.SyncAllCurrentFolder()
					}).Children(func() {
						myui.Row().Style(s.Width(14), s.Height(14), centerBoth, s.NoShrink(true)).Children(func() {
							// 仅全量同步运行期间挂载 Spinner，结束或悬停切换停止图标时立即卸载，严守静置零 CPU 红线
							myui.Show(syncAllShowSpinner, func() {
								spinCol := colAccentIndigo
								if smartisan {
									spinCol = smAccent
								}
								myui.Spinner().Style(s.FontSize(11.5), s.TextColor(spinCol))
							})
							myui.Show(syncAllShowIcon, func() {
								myui.Icon(func() *myui.SVG {
									if syncAllConfirm.Get() {
										return icoCheck
									}
									if syncAllStopHover.Get() {
										return icoClose
									}
									return icoCloudDownload
								}).Style(
									s.Width(14),
									s.Height(14),
									s.TextColor(func() s.Color {
										if syncAllConfirm.Get() {
											return colArcSuccessIcon
										}
										if syncAllStopHover.Get() {
											return colAccentRed
										}
										if syncAllHovered.Get() {
											return textPri
										}
										return textSec
									}),
								)
							})
						})
						myui.Box().Style(
							s.Padding(0, 0, 0, 5),
							s.NoShrink(true),
							s.Opacity(func() float32 {
								if syncAllExpanded.Get() {
									return 1
								}
								return 0
							}),
							s.X(func() float32 {
								if syncAllExpanded.Get() {
									return 0
								}
								return -3
							}),
							myui.Animate(trMorphBtn),
						).Children(func() {
							myui.Text(syncAllLabel.Get).Style(
								s.FontSize(11.5),
								s.FontWeight(s.Medium),
								s.FontFeatures("tnum"),
								s.NoWrap(true),
								s.NoShrink(true),
								s.TextColor(func() s.Color {
									if syncAllConfirm.Get() {
										return colArcSuccessFg
									}
									if syncAllStopHover.Get() {
										return colAccentRed
									}
									return textPri
								}),
							)
						})
					})

					var filterBtn myui.Element
					// 同源可展开胶囊组：悬停平滑展宽渐显文案，提供多选开关、全部已读、清空非收件箱目录与筛选入口
					renderArcExpandingButtonGroup(m.listToolbarHoveredID, m.listToolbarConfirmID, []ArcExpandingAction{
						{
							ID:    "multi-select",
							Icon:  icoListChecks,
							Label: "多选",
							LabelFn: func() string {
								if m.multiSelectMode.Get() || len(m.selectedIDs.Get()) > 1 {
									return "退出多选"
								}
								return "多选"
							},
							IconColorFn: func() s.Color {
								if m.multiSelectMode.Get() || len(m.selectedIDs.Get()) > 1 {
									return accentCol
								}
								if m.listToolbarHoveredID.Get() == "multi-select" {
									return textPri
								}
								return textSec
							},
							BadgeDotFn: func() bool {
								return m.multiSelectMode.Get() || len(m.selectedIDs.Get()) > 1
							},
							ActiveFn: func() bool {
								return m.multiSelectMode.Get() || len(m.selectedIDs.Get()) > 1
							},
							OnClick: func() {
								m.ToggleMultiSelectMode()
							},
						},
						{
							ID:           "mark-read",
							Icon:         icoCheckDouble,
							Label:        "全部已读",
							ConfirmLabel: "已标已读",
							OnClick: func() {
								m.MarkAllCurrentRead()
							},
						},
						{
							ID:    "clear-folder",
							Icon:  icoTrash,
							Label: "清空",
							LabelFn: func() string {
								if m.clearFolderBusy.Get() {
									return "清空中…"
								}
								return "清空"
							},
							ConfirmLabel:         "已清空",
							Tooltip:              "删除当前文件夹所有邮件",
							Danger:               true,
							VisibleFn:            m.canClearCurrentFolder.Get,
							DisabledFn:           m.clearFolderBusy.Get,
							ActiveFn:             m.clearFolderMenuOpen.Get,
							KeepExpandedOnActive: true,
							PopoverOpen:          m.clearFolderMenuOpen,
							PopoverFn: func(panel myui.Element) {
								styleArcPopover(panel, 208)
								isTrashFolder := m.currentFolderIsTrash
								notTrashFolder := myui.NewMemo(func() bool { return !isTrashFolder.Get() })
								confirmTrash := myui.NewMemo(func() bool { return m.clearFolderConfirmMode.Get() == "trash" })
								confirmPerm := myui.NewMemo(func() bool { return m.clearFolderConfirmMode.Get() == "permanent" })

								myui.Row().Style(s.Width(s.Fill), s.Padding(4, 9, 6, 9), s.Align(s.Center)).Children(func() {
									myui.Text(func() string {
										if isTrashFolder.Get() {
											return "清空当前废纸篓"
										}
										return "删除当前文件夹全部邮件"
									}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(colTextMuted), s.NoWrap(true))
								})

								// 非废纸篓：支持「全部移至废纸篓」
								myui.Show(notTrashFolder, func() {
									trashItemHoverBg := colNavHover
									if smartisan {
										trashItemHoverBg = smCardHover
									}
									myui.Row().Style(
										s.Width(s.Fill),
										s.Height(30),
										s.Padding(0, 9),
										s.Radius(7),
										s.Align(s.Center),
										s.Gap(8),
										s.Cursor(s.CursorPointer),
										s.Background(func() s.Color {
											if confirmTrash.Get() {
												return accentSoft
											}
											return s.Transparent
										}),
										s.Hover(s.Background(trashItemHoverBg)),
										s.Pressed(s.Scale(0.98)),
										myui.Animate(trTactile),
									).OnClick(func() {
										if m.clearFolderConfirmMode.Peek() != "trash" {
											m.clearFolderConfirmMode.Set("trash")
											return
										}
										m.ClearCurrentFolderAll(false)
									}).Children(func() {
										myui.Icon(icoTrash).Style(
											s.Width(13), s.Height(13), s.NoShrink(true),
											s.TextColor(func() s.Color {
												if confirmTrash.Get() {
													return accentCol
												}
												return textSec
											}),
										)
										myui.Text(func() string {
											if confirmTrash.Get() {
												return "确认全部移至废纸篓"
											}
											return "全部移至废纸篓"
										}).Style(
											s.FontSize(12.5),
											s.FontWeight(func() s.Weight {
												if confirmTrash.Get() {
													return s.Semibold
												}
												return s.Medium
											}),
											s.TextColor(func() s.Color {
												if confirmTrash.Get() {
													return accentCol
												}
												return textPri
											}),
											s.NoWrap(true),
										)
									})
								})

								// 全部彻底删除 / 彻底清空废纸篓（二次确认防误触）
								myui.Row().Style(
									s.Width(s.Fill),
									s.Height(30),
									s.Padding(0, 9),
									s.Radius(7),
									s.Align(s.Center),
									s.Gap(8),
									s.Cursor(s.CursorPointer),
									s.Background(func() s.Color {
										if confirmPerm.Get() {
											return colDangerSoft
										}
										return s.Transparent
									}),
									s.Hover(s.Background(colDangerSoft)),
									s.Pressed(s.Scale(0.98)),
									myui.Animate(trTactile),
								).OnClick(func() {
									if m.clearFolderConfirmMode.Peek() != "permanent" {
										m.clearFolderConfirmMode.Set("permanent")
										return
									}
									m.ClearCurrentFolderAll(true)
								}).Children(func() {
									myui.Icon(icoTrash).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(colAccentRed))
									myui.Text(func() string {
										if isTrashFolder.Get() {
											if confirmPerm.Get() {
												return "确认彻底清空废纸篓"
											}
											return "彻底清空废纸篓"
										}
										if confirmPerm.Get() {
											return "确认全部彻底删除"
										}
										return "全部彻底删除"
									}).Style(
										s.FontSize(12.5),
										s.FontWeight(func() s.Weight {
											if confirmPerm.Get() {
												return s.Semibold
											}
											return s.Medium
										}),
										s.TextColor(colAccentRed),
										s.NoWrap(true),
									)
								})
							},
							OnClick: func() {
								next := !m.clearFolderMenuOpen.Peek()
								m.clearFolderConfirmMode.Set("")
								m.clearFolderMenuOpen.Set(next)
							},
						},
						{
							ID:    "filter",
							Icon:  icoSliders,
							Label: "筛选",
							LabelFn: func() string {
								if n := m.activeFilterN.Get(); n > 0 {
									return "筛选 · " + strconv.Itoa(n)
								}
								return "筛选"
							},
							IconColorFn: func() s.Color {
								if m.activeFilterN.Get() > 0 {
									return accentCol
								}
								if m.listToolbarHoveredID.Get() == "filter" || m.filterMenuOpen.Get() {
									return textPri
								}
								return textSec
							},
							BadgeDotFn: func() bool {
								return m.activeFilterN.Get() > 0
							},
							ActiveFn:             m.filterMenuOpen.Get,
							KeepExpandedOnActive: true,
							AnchorRef:            &filterBtn,
							OnClick: func() {
								m.filterMenuOpen.Set(!m.filterMenuOpen.Peek())
							},
						},
					})

					myui.Popover(filterBtn, m.filterMenuOpen, func(panel myui.Element) {
						styleArcPopover(panel, 176)
						renderCheckPopoverItem("仅看未读邮件", m.filterOnlyUnread.Get, func() {
							m.clearUnreadSticky()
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
						myui.Show(func() bool { return m.activeFilterN.Get() > 0 }, func() {
							myui.Column().Style(s.Width(s.Fill)).Children(func() {
								myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(4, 0), s.Background(uiBorderSubtleCol()))
								renderPopoverItem(icoClose, "清除所有筛选", "", func() {
									m.clearUnreadSticky()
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

			// 搜索输入框（本地内存即时过滤 + 本地 SQLite FTS5 全文检索 + 防抖自动云端搜索 + 回车立即检索）
			myui.Watch(m.searchQuery.Get, func(next, prev string) {
				if next == prev {
					return
				}
				m.ScheduleLocalSearch()
				m.ScheduleRemoteSearch()
			})
			searchOuterPad := s.Padding(2, 14, 8, 14)
			var searchWellAttr s.Attr
			if smartisan {
				searchOuterPad = s.Padding(8, 14, 8, 14)
				searchWellAttr = smInputAttr(true, 8)
			} else {
				searchWellAttr = s.Of(
					s.Radius(9),
					s.Background(colMetaCardBg),
					s.BorderWidth(1),
					s.BorderColor(colBorder),
				)
			}
			myui.Row().Style(
				s.Width(s.Fill),
				searchOuterPad,
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(34),
					s.Padding(0, 10),
					searchWellAttr,
					s.Align(s.Center),
					s.Gap(8),
				).Children(func() {
					myui.Icon(icoSearch).Style(s.Width(13.5), s.Height(13.5), s.NoShrink(true), s.TextColor(uiTextMutedCol()))
					myui.TextInputBase(m.searchQuery).
						Placeholder("搜索邮件").
						OnSubmit(func() {
							m.SearchRemote()
						}).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(13),
							s.TextColor(uiTextPrimaryCol()),
							s.Background(s.Transparent),
						)
					myui.Show(m.remoteSearchBusy, func() {
						myui.Spinner().Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
					})
					myui.Show(func() bool { return strings.TrimSpace(m.searchQuery.Get()) != "" }, func() {
						var clearBtnAttr s.Attr
						if smartisan {
							clearBtnAttr = smButtonAttr(true, 9, true)
						} else {
							clearBtnAttr = s.Of(
								s.Radius(9),
								s.Hover(s.Background(colSubtleBg)),
							)
						}
						myui.Row().Style(
							s.Width(18), s.Height(18), centerBoth, s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							clearBtnAttr,
						).Tooltip("清空搜索").OnClick(func() {
							m.searchQuery.Set("")
						}).Children(func() {
							myui.Icon(icoClose).Style(s.Width(10.5), s.Height(10.5), s.TextColor(uiTextMutedCol()))
						})
					})
				})
			})

			// 搜索范围筛选与匹配联系人快捷项（仅在输入搜索关键词时展开，默认搜全部，可一键单选字段或点击联系人精确检索）
			hasSearchQuery := myui.NewMemo(func() bool {
				return strings.TrimSpace(m.searchQuery.Get()) != ""
			})
			searchContactSugs := myui.NewMemoFunc(func() []ContactEntry {
				q := strings.TrimSpace(m.searchQuery.Get())
				if q == "" {
					return nil
				}
				return m.SuggestSearchContacts(q)
			}, nil)
			hasSearchContactSugs := myui.NewMemo(func() bool {
				return len(searchContactSugs.Get()) > 0
			})
			myui.Show(hasSearchQuery, func() {
				type searchFieldOpt struct {
					field mail.SearchField
					label string
				}
				fieldOpts := []searchFieldOpt{
					{field: mail.SearchFieldAll, label: "全部"},
					{field: mail.SearchFieldFrom, label: "发件人"},
					{field: mail.SearchFieldTo, label: "收件人"},
					{field: mail.SearchFieldSubject, label: "主题"},
					{field: mail.SearchFieldBody, label: "正文"},
					{field: mail.SearchFieldAttachment, label: "附件"},
				}
				myui.Column().Style(
					s.Width(s.Fill),
					s.Padding(0, 14, 8, 14),
					s.Gap(6),
				).Children(func() {
					myui.Row().Style(
						s.Width(s.Fill),
						s.Wrap(true),
						s.Align(s.Center),
						s.Gap(4),
					).Children(func() {
						for _, opt := range fieldOpts {
							opt := opt
							isFieldActive := myui.NewMemo(func() bool {
								return mail.NormalizeSearchField(m.searchField.Get()) == opt.field
							})
							myui.Row().
								Label("搜索范围：" + opt.label).
								Style(
									s.Height(22),
									s.Padding(0, 8),
									centerBoth,
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if isFieldActive.Get() {
											if smartisan {
												return s.Of(
													s.Radius(6),
													s.Background(smAccent),
													s.BorderWidth(1),
													s.BorderColor(smAccent),
												)
											}
											return s.Of(
												s.Radius(6),
												s.Background(accentSoft),
												s.BorderWidth(1),
												s.BorderColor(accentCol),
											)
										}
										if smartisan {
											return smButtonAttr(true, 6, true)
										}
										return s.Of(
											s.Radius(6),
											s.Background(colSubtleBg),
											s.BorderWidth(1),
											s.BorderColor(s.Transparent),
											s.Hover(s.Background(colRowHover)),
										)
									}),
								).
								OnClick(func() {
									if isFieldActive.Peek() && opt.field != mail.SearchFieldAll {
										m.SetSearchField(mail.SearchFieldAll)
										return
									}
									m.SetSearchField(opt.field)
								}).
								Children(func() {
									myui.Text(opt.label).Style(
										s.FontSize(11),
										s.NoWrap(true),
										s.FontWeight(func() s.Weight {
											if isFieldActive.Get() {
												return s.Semibold
											}
											return s.Regular
										}),
										s.TextColor(func() s.Color {
											if isFieldActive.Get() {
												if smartisan {
													return s.RGB(255, 255, 255)
												}
												return accentCol
											}
											return textSec
										}),
									)
								})
						}
					})

					myui.Show(hasSearchContactSugs, func() {
						myui.Column().Style(
							s.Width(s.Fill),
							s.Gap(4),
						).Children(func() {
							myui.For(searchContactSugs, func(c ContactEntry) string { return c.Email }, func(c ContactEntry) {
								disp := strings.TrimSpace(c.Name)
								if disp == "" {
									disp = c.Email
								}
								var chipAttr s.Attr
								if smartisan {
									chipAttr = smButtonAttr(true, 7, true)
								} else {
									chipAttr = s.Of(
										s.Radius(7),
										s.Background(colMetaCardBg),
										s.BorderWidth(1),
										s.BorderColor(colBorderSubtle),
										s.Hover(s.Background(colRowHover)),
									)
								}
								myui.Row().
									Label("按联系人检索：" + disp).
									Tooltip("点击按 " + c.Email + " 精确检索往来邮件").
									Style(
										s.Width(s.Fill),
										s.Height(26),
										s.Padding(0, 8),
										s.Align(s.Center),
										s.Gap(6),
										s.Cursor(s.CursorPointer),
										chipAttr,
									).
									OnClick(func() {
										m.ApplySearchContactSuggestion(c.Email)
									}).
									Children(func() {
										myui.Icon(icoContacts).Style(s.Width(11.5), s.Height(11.5), s.NoShrink(true), s.TextColor(accentCol))
										myui.Spans(func() []myui.Span {
											return buildSearchHighlightSpans(disp, m.searchQuery.Get())
										}).Style(
											s.FontSize(11.5),
											s.FontWeight(s.Medium),
											s.TextColor(textPri),
											s.NoWrap(true),
											s.NoShrink(true),
										)
										myui.Spans(func() []myui.Span {
											return buildSearchHighlightSpans("<"+c.Email+">", m.searchQuery.Get())
										}).Style(
											s.Grow(1),
											s.MinWidth(0),
											s.FontSize(11),
											s.TextColor(textMuted),
											s.SingleLine(true),
										)
									})
							})
						})
					})
				})
			})

			// 同心圆角账号分段控制器（仅在全局快捷视图且存在多个账号时显示，避免单账号或具体邮箱目录冗余占位）
			showSegTabs := myui.NewMemo(func() bool {
				return m.activeScope.Get() == ScopeQuick && len(m.accounts.Get()) > 1
			})
			myui.Show(showSegTabs, func() {
				segTrackAttr := s.Of(
					s.Radius(10),
					s.Background(colSegTrack),
				)
				segItemR := float32(7)
				if smartisan {
					segTrackAttr = smWellAttr(true, 8.5)
					segItemR = 6.5
				}
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(2, 14, 10, 14),
				).Children(func() {
					myui.Row().Style(
						s.Width(s.Fill),
						s.Height(32),
						s.Padding(3),
						segTrackAttr,
						s.Gap(2),
					).Children(func() {
						myui.For(segTabs, func(t segTab) string { return t.id }, func(seg segTab) {
							isActive := myui.NewMemo(func() bool {
								return m.activeAccountID.Get() == seg.id
							})
							myui.Box().Label("筛选账号："+seg.label).Style(
								s.Grow(1),
								s.Height(s.Fill),
								s.Radius(segItemR),
								s.Cursor(s.CursorPointer),
								s.Pressed(s.Scale(0.97)),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.SelectAccount(seg.id)
							}).Children(func() {
								myui.Show(isActive, func() {
									if smartisan {
										myui.Box().Style(
											s.Position(s.Absolute),
											s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
											smButtonAttr(true, 6.5, false),
											myui.Animate(trSegThumb),
										)
										return
									}
									myui.Box().Style(
										s.Position(s.Absolute),
										s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
										s.Radius(7),
										s.Background(colSegThumb),
										s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
										myui.Animate(trSegThumb),
									)
								})
								myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), centerBoth).Children(func() {
									myui.Text(seg.label).Style(
										s.FontSize(12.5),
										s.FontWeight(func() s.Weight {
											if isActive.Get() {
												if smartisan {
													return s.Semibold
												}
												return s.Medium
											}
											return s.Regular
										}),
										s.TextColor(func() s.Color {
											if isActive.Get() {
												return textPri
											}
											return textSec
										}),
										s.SingleLine(true),
									)
								})
							})
						})
					})
				})
			})

			// 多选批量操作条（点击顶栏「多选」、按 Cmd+A 或 Cmd/Shift 多选时展开）
			hasMultiSel := myui.NewMemo(func() bool {
				return m.multiSelectMode.Get() || len(m.selectedIDs.Get()) > 1
			})
			myui.Show(hasMultiSel, func() {
				allFilteredChecked := myui.NewMemo(func() bool {
					list := m.filteredMessages.Get()
					if len(list) == 0 {
						return false
					}
					sel := m.selectedIDs.Get()
					if len(sel) < len(list) {
						return false
					}
					for _, item := range list {
						if !sel[item.ID] {
							return false
						}
					}
					return true
				})
				var batchBarAttr s.Attr
				selAllRadius := float32(999)
				if smartisan {
					batchBarAttr = s.Of(
						s.Radius(8.5),
						s.Background(smAccentSoft),
						s.BorderWidth(1),
						s.BorderColor(smBorderStrong),
						s.Shadow(
							s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
							s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
						),
					)
					selAllRadius = 6.5
				} else {
					batchBarAttr = s.Of(
						s.Radius(9),
						s.Background(colAccentSoft),
						s.BorderWidth(1),
						s.BorderColor(colSelBorder),
					)
				}
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(0, 14, 8, 14),
				).Children(func() {
					myui.Row().Style(
						s.Width(s.Fill),
						s.Height(34),
						s.Padding(0, 10),
						batchBarAttr,
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(6),
					).Children(func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
							myui.Text(func() string {
								sel := m.selectedIDs.Get()
								if len(sel) == 0 {
									return "请选择邮件"
								}
								groups := m.filteredGroupByLead.Get()
								total := 0
								for selID := range sel {
									if g, ok := groups[selID]; ok && len(g.Messages) > 0 {
										total += len(g.Messages)
									} else {
										total++
									}
								}
								return "已选 " + strconv.Itoa(total) + " 封"
							}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(uiTextPrimaryCol()), s.NoShrink(true))

							myui.Row().Style(
								secondaryBtnAttr(),
								s.Height(22),
								s.Padding(0, 9),
								s.Radius(selAllRadius),
								centerBoth,
							).OnClick(func() {
								m.ToggleSelectAllFiltered()
							}).Children(func() {
								selAllFg := colTextSecondary
								if smartisan {
									selAllFg = smText
								}
								myui.Text(func() string {
									if allFilteredChecked.Get() {
										return "取消全选"
									}
									return "全选"
								}).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(selAllFg), s.NoShrink(true))
							})
						})

						inTrashMultiSel := myui.NewMemo(func() bool {
							if m.activeScope.Get() == ScopeQuick {
								return m.activeView.Get() == ViewTrash
							}
							acctID := m.activeAccountID.Get()
							folderID := m.activeFolderID.Get()
							for _, f := range m.foldersByAcct.Get()[acctID] {
								if f.ID == folderID {
									return f.Role == mail.RoleTrash
								}
							}
							return false
						})
						notTrashMultiSel := myui.NewMemo(func() bool { return !inTrashMultiSel.Get() })

						renderArcCompactExpandingButtonGroup(nil, nil, []ArcExpandingAction{
							{
								ID:    "batch-read",
								Icon:  icoCheckDouble,
								Label: "已读",
								OnClick: func() {
									m.SetMessagesRead(m.SelectedBatchMessages(), true)
								},
							},
							{
								ID:        "batch-restore",
								Icon:      icoInbox,
								Label:     "还原",
								VisibleFn: inTrashMultiSel.Get,
								OnClick: func() {
									if batch := m.SelectedBatchMessages(); len(batch) > 0 {
										m.RestoreMessages(batch[0])
									}
								},
							},
							{
								ID:        "batch-archive",
								Icon:      icoArchive,
								Label:     "归档",
								VisibleFn: notTrashMultiSel.Get,
								OnClick: func() {
									if batch := m.SelectedBatchMessages(); len(batch) > 0 {
										m.ArchiveMessages(batch[0])
									}
								},
							},
							{
								ID:        "batch-delete",
								Icon:      icoTrash,
								Label:     "删除",
								Danger:    true,
								VisibleFn: notTrashMultiSel.Get,
								OnClick: func() {
									if batch := m.SelectedBatchMessages(); len(batch) > 0 {
										m.DeleteMessages(batch[0])
									}
								},
							},
							{
								ID:        "batch-perm-delete",
								Icon:      icoTrash,
								Label:     "彻底删除",
								Danger:    true,
								VisibleFn: inTrashMultiSel.Get,
								OnClick: func() {
									if batch := m.SelectedBatchMessages(); len(batch) > 0 {
										m.PermanentDeleteMessages(batch[0])
									}
								},
							},
							{
								ID:    "batch-cancel",
								Icon:  icoClose,
								Label: "取消",
								OnClick: func() {
									m.ClearMultiSelection()
								},
							},
						})
					})
				})
			})

			// 邮件列表区域：采用 myui.List 虚拟滚动，仅挂载可视区附近少量行节点，
			// 无论目录内有 50 封还是上万封邮件，UI 节点与原生堆占用均保持恒定低水位。
			myui.Column().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.MinHeight(0),
			).Children(func() {
				isEmpty := myui.NewMemo(func() bool { return len(m.filteredIDs.Get()) == 0 })
				hasItems := myui.NewMemo(func() bool { return !isEmpty.Get() })
				hasActiveFilter := myui.NewMemo(func() bool {
					return !m.activeFolderSyncing.Get() && !m.remoteSearchBusy.Get() && (m.activeFilterN.Get() > 0 || strings.TrimSpace(m.searchQuery.Get()) != "")
				})

				myui.Show(isEmpty, func() {
					myui.Column().Style(
						s.Grow(1),
						s.Width(s.Fill),
						s.Padding(56, 20),
						centerBoth,
						s.Gap(10),
					).Children(func() {
						myui.Icon(icoInbox).Style(s.Width(28), s.Height(28), s.TextColor(uiTextMutedCol()))
						myui.Text(func() string {
							if len(m.accounts.Get()) == 0 {
								return "尚未添加邮箱"
							}
							if m.remoteSearchBusy.Get() {
								return "正在搜索云端邮件…"
							}
							if m.activeFolderSyncing.Get() {
								return "正在同步该文件夹邮件…"
							}
							if m.activeFilterN.Get() > 0 || strings.TrimSpace(m.searchQuery.Get()) != "" {
								return "当前筛选条件下没有匹配邮件"
							}
							return "该文件夹暂无邮件"
						}).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
						myui.Show(func() bool { return len(m.accounts.Get()) == 0 }, func() {
							plusCol := colAccentIndigo
							if smartisan {
								plusCol = smAccent
							}
							myui.Row().Style(
								secondaryBtnAttr(),
								s.Padding(6, 14),
								s.Gap(5),
								centerBoth,
							).OnClick(func() {
								m.OpenManageAccounts()
							}).Children(func() {
								myui.Icon(icoPlus).Style(s.Width(12), s.Height(12), s.TextColor(plusCol))
								myui.Text("添加邮箱").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
							})
						})
						myui.Show(hasActiveFilter, func() {
							myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								myui.Show(func() bool { return strings.TrimSpace(m.searchQuery.Get()) != "" && !m.isDemoMode.Get() }, func() {
									myui.Row().Style(
										secondaryBtnAttr(),
										s.Padding(6, 12),
										centerBoth,
									).OnClick(func() {
										m.SearchRemote()
									}).Children(func() {
										myui.Text("搜索云端邮件").Style(s.FontSize(12), s.TextColor(uiTextPrimaryCol()))
									})
								})
								myui.Row().Style(
									secondaryBtnAttr(),
									s.Padding(6, 12),
									centerBoth,
								).OnClick(func() {
									m.ResetFilters()
								}).Children(func() {
									myui.Text("重置全部筛选").Style(s.FontSize(12), s.TextColor(uiTextPrimaryCol()))
								})
							})
						})
					})
				})

				myui.Show(hasItems, func() {
					listScroll := myui.NewScrollState()
					// 停在列表顶部时开启 KeepOffset，让后台新到达的邮件直接出现在第 0 行而不被锚定藏到视口上方；
					// 往下翻阅历史邮件时自动关闭 KeepOffset，顶部插入新邮件不会打断当前阅读位置。
					atTop := myui.NewMemo(func() bool {
						return listScroll.Y() <= 2
					})
					listEl := myui.List(m.filteredIDs, func(id string) string { return id }, func(id string, _ myui.ListRow) {
						renderEmailRow(m, id)
					}).
						EstimatedRowHeight(84).
						Overscan(4).
						RowStyle(s.Radius(0)).
						KeepOffset(atTop).
						NearEnd(8).
						EndReached(func(_ int) {
							if m.folderHasMore.Peek() && !m.folderLoadingMore.Peek() && !m.activeFolderFullSyncing.Peek() {
								go m.dispatch(func() {
									m.LoadMoreCurrentFolder()
								})
							}
						}).
						Style(
							s.Grow(1),
							s.Width(s.Fill),
							s.MinHeight(0),
							s.Padding(2, 0, 8, 0),
						)
					listEl.TrackScroll(listScroll)

					// 响应视图切换回顶、通知/往来邮件跳转定位与键盘上下选择滚动跟随
					myui.Watch(m.listScrollReq.Get, func(req, prev listScrollRequest) {
						if req.seq == 0 || req.seq == prev.seq {
							return
						}
						if req.mode == listScrollModeTop || req.targetID == "" {
							listEl.ScrollTo(0, s.Start)
							return
						}
						ids := m.filteredIDs.Peek()
						idx := slices.Index(ids, req.targetID)
						if idx < 0 {
							if req.mode == listScrollModeCenter {
								listEl.ScrollTo(0, s.Start)
							}
							return
						}
						switch req.mode {
						case listScrollModeCenter:
							if idx == 0 {
								listEl.ScrollTo(0, s.Start)
							} else {
								listEl.ScrollTo(idx, s.Center)
							}
						case listScrollModeReveal:
							listEl.ScrollTo(idx, 0)
						default:
							listEl.ScrollTo(idx, s.Start)
						}
					})

					// 底部历史分页加载提示与手动触发按钮：仅当滚近/触达末端且云端仍有更早邮件或正在加载时显示，
					// 全部历史加载完成后立即隐藏，避免无更多邮件时仍误显示「加载更早邮件」。
					showLoadMore := myui.NewMemo(func() bool {
						if m.isDemoMode.Get() || m.activeFolderFullSyncing.Get() {
							return false
						}
						if m.folderLoadingMore.Get() {
							return true
						}
						return m.folderHasMore.Get() && listEl.AtEnd()
					})
					myui.Show(showLoadMore, func() {
						myui.Row().Style(
							s.Width(s.Fill),
							s.Padding(6, 10, 10, 10),
							s.NoShrink(true),
							centerBoth,
						).Children(func() {
							myui.Row().Style(
								secondaryBtnAttr(),
								s.Height(30), s.Padding(0, 14), centerBoth, s.Gap(6),
							).OnClick(func() {
								m.LoadMoreCurrentFolder()
							}).Children(func() {
								myui.Text(func() string {
									if m.folderLoadingMore.Get() {
										return "正在加载更早邮件…"
									}
									total := m.folderTotalCount.Get()
									loaded := m.folderLoadedCount.Get()
									if total > 0 && loaded > 0 && loaded < total {
										return "加载更早邮件 · 已加载 " + strconv.Itoa(loaded) + " / " + strconv.Itoa(total) + " 封"
									}
									if total > 0 {
										return "加载更早邮件 · 共 " + strconv.Itoa(total) + " 封"
									}
									return "加载更早邮件"
								}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(uiTextSecondaryCol()))
							})
						})
					})
				})
			})
		})
	})
}

func renderEmailRow(m *MailModel, id string) {
	smartisan := isSmartisanUI()

	rowMsg := myui.NewMemoFunc(func() mail.Message {
		return m.filteredByID.Get()[id]
	}, messageRowVisualEqual)
	snap := rowMsg.Peek()
	acctID := snap.AccountID

	isMultiMode := myui.NewMemo(func() bool {
		return m.multiSelectMode.Get() || len(m.selectedIDs.Get()) > 1
	})
	isMultiChecked := myui.NewMemo(func() bool {
		sel := m.selectedIDs.Get()
		return isMultiMode.Get() && sel[id]
	})
	isPreviewing := myui.NewMemo(func() bool {
		return m.selectedID.Get() == id
	})
	isSelected := myui.NewMemo(func() bool {
		if isMultiMode.Get() {
			return isMultiChecked.Get()
		}
		return isPreviewing.Get()
	})
	isUnread := myui.NewMemo(func() bool { return rowMsg.Get().Unread })
	isStarred := myui.NewMemo(func() bool { return rowMsg.Get().Starred })
	hasAttach := myui.NewMemo(func() bool { return rowMsg.Get().HasAttach })
	groupCount := myui.NewMemo(func() int {
		if g, ok := m.filteredGroupByLead.Get()[id]; ok {
			return len(g.Messages)
		}
		return 1
	})
	hasGroupBadge := myui.NewMemo(func() bool {
		return groupCount.Get() > 1
	})
	hasAcctBadge := myui.NewMemo(func() bool {
		cur := rowMsg.Get()
		lbl, _ := m.AccountBadgeFor(cur.AccountID, cur.AccountLabel, cur.AccountColorHex)
		return lbl != ""
	})

	var rowSurface s.Attr
	if smartisan {
		smRowSelShadows := []s.BoxShadow{
			{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
			{X: 0, Y: 1.5, Blur: 4, Color: smCardShadow},
		}
		smRowEmptyShadows := []s.BoxShadow{}
		rowSurface = s.Of(
			s.Radius(9),
			s.Background(func() s.Color {
				if isSelected.Get() {
					return smCardSelected
				}
				return s.Transparent
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if isSelected.Get() {
					return smBorderStrong
				}
				if isMultiMode.Get() && isPreviewing.Get() {
					return smInputBorder
				}
				return s.Transparent
			}),
			s.Shadow(func() []s.BoxShadow {
				if isSelected.Get() {
					return smRowSelShadows
				}
				return smRowEmptyShadows
			}),
			s.Hover(s.Background(smCardHover)),
			s.Pressed(s.Scale(0.99)),
			myui.Animate(trRow),
		)
	} else {
		rowSurface = s.Of(
			s.Radius(11),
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
				if isMultiMode.Get() && isPreviewing.Get() {
					return colBorderStrong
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
			myui.Animate(trRow),
		)
	}

	myui.Box().Style(
		s.Width(s.Fill),
		s.Padding(2, 10),
	).Children(func() {
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(func() s.Edges {
				if m.listDensity != nil && m.listDensity.Get() == "compact" {
					return s.Pad(7, 11)
				}
				return s.Pad(11, 12)
			}),
			s.Gap(11),
			s.Align(s.Start),
			s.Cursor(s.CursorPointer),
			rowSurface,
		).OnPointer(func(ev myui.PointerEvent) {
			if isContextMenuTrigger(ev) {
				sel := m.selectedIDs.Peek()
				if !(m.IsMultiSelectActive() && sel[id]) {
					m.ClearMultiSelection()
				}
				lead := rowMsg.Peek()
				targetCount := len(m.TargetMessagesFor(lead))
				if targetCount <= 0 {
					targetCount = 1
				}
				handleMailContextMenuPointer(m.contextMenu, ev, lead, targetCount)
				return
			}
			if ev.Kind == myui.PointerPress && ev.Button == 0 {
				switch {
				case ev.Mods&myui.Shift != 0:
					m.SelectMessageRange(id, ev.Mods&myui.Cmd != 0 || m.IsMultiSelectActive())
				case ev.Mods&myui.Cmd != 0 || m.IsMultiSelectActive():
					m.ToggleSelectMessage(id)
				default:
					m.SelectMessage(id)
				}
			}
		}).Children(func() {
			// 拟物风选中行左侧最前端 2.5px 圆角工业蓝高亮指示竖条（绝对定位零抖动，呼应锤子 OS 精工选中态）
			if smartisan {
				myui.Show(isSelected, func() {
					myui.Box().Style(
						s.Position(s.Absolute),
						s.Left(3.5),
						s.Top(8),
						s.Bottom(8),
						s.Width(2.5),
						s.Radius(99),
						s.Background(smAccent),
						s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 3.5, Color: smAccent.Alpha(0.55)}),
					)
				})
			}

			// 32px 低饱和莫兰迪磨砂圆形头像（多选态自动切换为立体工业蓝/高对比勾选圆章）
			var avatarSurface s.Attr
			if smartisan {
				smCheckedAvatar := s.Of(
					myui.GradientFill(myui.LinearGradient{From: smAccent, To: smAccentBot, Angle: 180}),
					s.BorderWidth(1),
					s.BorderColor(s.RGBA(0, 0, 0, 0.16)),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.34), Inset: true},
						s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: smSwLedGlow},
					),
				)
				smUncheckedBox := s.Of(
					s.Background(smCardElevated),
					s.BorderWidth(1.5),
					s.BorderColor(smInputBorder),
				)
				smAvatarHi := s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
					s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smCardShadow},
				)
				avatarSurface = s.Dynamic(func() s.Attr {
					if isMultiChecked.Get() {
						return smCheckedAvatar
					}
					if !m.showListAvatars.Get() {
						return smUncheckedBox
					}
					cur := rowMsg.Get()
					seed := cur.FromEmail
					if seed == "" {
						seed = cur.FromName
					}
					avBg, _, avBorder := avatarColorsFor(seed)
					return s.Of(
						s.Background(avBg),
						s.BorderWidth(1),
						s.BorderColor(avBorder),
						smAvatarHi,
					)
				})
			} else {
				avatarSurface = s.Of(
					s.Background(func() s.Color {
						if isMultiChecked.Get() {
							return colArcPrimaryBg
						}
						if !m.showListAvatars.Get() {
							return s.Transparent
						}
						cur := rowMsg.Get()
						seed := cur.FromEmail
						if seed == "" {
							seed = cur.FromName
						}
						avBg, _, _ := avatarColorsFor(seed)
						return avBg
					}),
					s.BorderWidth(func() float32 {
						if !m.showListAvatars.Get() && !isMultiChecked.Get() {
							return 1.5
						}
						return 1
					}),
					s.BorderColor(func() s.Color {
						if isMultiChecked.Get() {
							return colArcPrimaryBorder
						}
						if !m.showListAvatars.Get() {
							return colBorderStrong
						}
						cur := rowMsg.Get()
						seed := cur.FromEmail
						if seed == "" {
							seed = cur.FromName
						}
						_, _, avBorder := avatarColorsFor(seed)
						return avBorder
					}),
				)
			}
			// 隐藏头像时平时不占位；进入多选模式后统一展示 20px 勾选圆框，避免勾选瞬间整行文字跳动
			myui.Row().Hidden(func() bool {
				return !m.showListAvatars.Get() && !isMultiMode.Get()
			}).Style(
				s.Width(func() s.Length {
					if !m.showListAvatars.Get() {
						return s.Px(20)
					}
					return s.Px(32)
				}),
				s.Height(func() s.Length {
					if !m.showListAvatars.Get() {
						return s.Px(20)
					}
					return s.Px(32)
				}),
				s.Radius(func() float32 {
					if !m.showListAvatars.Get() {
						return 10
					}
					return 16
				}),
				s.NoShrink(true),
				s.Margin(2, 0, 0, 0),
				centerBoth,
				avatarSurface,
			).Children(func() {
				checkFg := primaryBtnTextColor(smartisan)
				myui.Show(isMultiChecked, func() {
					myui.Icon(icoCheck).Style(
						s.Width(func() s.Length {
							if !m.showListAvatars.Get() {
								return s.Px(12)
							}
							return s.Px(15)
						}),
						s.Height(func() s.Length {
							if !m.showListAvatars.Get() {
								return s.Px(12)
							}
							return s.Px(15)
						}),
						s.TextColor(checkFg),
					)
				}, func() {
					myui.Show(m.showListAvatars, func() {
						myui.Text(func() string {
							cur := rowMsg.Get()
							name, _ := m.ResolveContactDisplay(cur.FromName, cur.FromEmail)
							return contactAvatarInitial(name, cur.AvatarText)
						}).Style(
							s.FontSize(13),
							s.FontWeight(s.Semibold),
							s.TextColor(func() s.Color {
								cur := rowMsg.Get()
								seed := cur.FromEmail
								if seed == "" {
									seed = cur.FromName
								}
								_, avFg, _ := avatarColorsFor(seed)
								return avFg
							}),
						)
					})
				})
			})

			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				// 第 1 行：未读蓝点（拟物风为发光蓝 LED 灯珠） + 发件人 | 标星 + 时间
				myui.Row().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(6),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0), s.Grow(1)).Children(func() {
						myui.Show(isUnread, func() {
							if smartisan {
								renderStatusLed(smAccent, 6, true)
								return
							}
							myui.Box().Style(
								s.Width(6),
								s.Height(6),
								s.Radius(3),
								s.NoShrink(true),
								s.Background(colAccentBlue),
							)
						})
						myui.Spans(func() []myui.Span {
							cur := rowMsg.Get()
							name, _ := m.ResolveContactDisplay(cur.FromName, cur.FromEmail)
							q := strings.TrimSpace(m.searchQuery.Get())
							field := m.searchField.Get()
							if q == "" || !shouldHighlightSender(field) {
								return []myui.Span{{Text: name}}
							}
							disp := formatSearchSenderDisplay(name, cur.FromEmail, q, field)
							return buildSearchHighlightSpans(disp, q)
						}).Style(
							s.FontSize(13),
							s.FontWeight(s.Semibold),
							s.TextColor(uiTextPrimaryCol()),
							s.SingleLine(true),
						)
					})

					myui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
						isSnoozedRow := myui.NewMemo(func() bool {
							return !rowMsg.Get().SnoozedUntil.IsZero()
						})
						myui.Show(isSnoozedRow, func() {
							myui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
								myui.Icon(icoClock).Style(s.Width(10.5), s.Height(10.5), s.TextColor(colAccentAmber))
								myui.Text(func() string {
									return FormatSnoozeBadge(rowMsg.Get().SnoozedUntil)
								}).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.FontFeatures("tnum"), s.TextColor(colAccentAmber), s.SingleLine(true))
							})
						})
						myui.Show(isStarred, func() {
							myui.Icon(icoStarFilled).Style(s.Width(11), s.Height(11), s.TextColor(colAccentAmber))
						})
						myui.Show(func() bool { return !isSnoozedRow.Get() }, func() {
							myui.Text(func() string {
								timeShort, _, _ := mail.FormatMessageTimes(rowMsg.Get().Date)
								return timeShort
							}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(uiTextMutedCol()), s.SingleLine(true))
						})
					})
				})

				// 第 2 行：主题 + 附件图标 | 聚合数与账号标签靠最右严格垂直对齐
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0), s.Grow(1)).Children(func() {
						myui.Spans(func() []myui.Span {
							cur := rowMsg.Get()
							subj := cur.Subject
							if strings.TrimSpace(subj) == "" {
								if IsDraftMessage(cur) {
									subj = "（无主题草稿）"
								} else {
									subj = "（无主题）"
								}
							}
							q := strings.TrimSpace(m.searchQuery.Get())
							field := m.searchField.Get()
							if q == "" || !shouldHighlightSubject(field) {
								return []myui.Span{{Text: subj}}
							}
							return buildSearchHighlightSpans(subj, q)
						}).Style(
							s.FontSize(12.5),
							s.FontWeight(s.Medium),
							s.TextColor(uiTextPrimaryCol()),
							s.SingleLine(true),
						)
						myui.Show(hasAttach, func() {
							myui.Icon(icoPaperclip).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(uiTextMutedCol()))
						})
					})
					myui.Row().Style(s.Align(s.Center), s.Gap(5), s.NoShrink(true)).Children(func() {
						myui.Show(hasGroupBadge, func() {
							var groupBadgeAttr s.Attr
							if smartisan {
								groupBadgeAttr = smMiniTagAttr(true, smTextSec, smCardElevated, 5)
							} else {
								groupBadgeAttr = s.Of(
									s.Radius(999),
									s.Background(colSubtleBg),
									s.BorderWidth(1),
									s.BorderColor(colBorderSubtle),
								)
							}
							myui.Row().Style(
								s.Height(17),
								s.MinWidth(20),
								s.Padding(0, 5),
								s.NoShrink(true),
								centerBoth,
								groupBadgeAttr,
							).Tooltip("聚合邮件").Children(func() {
								myui.Text(func() string {
									return formatGroupCountBadge(groupCount.Get())
								}).Style(
									s.FontSize(10.5),
									s.FontWeight(s.Semibold),
									s.FontFeatures("tnum"),
									s.TextColor(uiTextSecondaryCol()),
									s.SingleLine(true),
								)
							})
						})
						myui.Show(func() bool { return m.listServiceIcons.Get() && hasAcctBadge.Get() }, func() {
							renderListServiceIcon(m, rowMsg)
						})
						myui.Show(func() bool { return !m.listServiceIcons.Get() && hasAcctBadge.Get() }, func() {
							var acctTagAttr s.Attr
							if smartisan {
								acctTagAttr = s.Dynamic(func() s.Attr {
									cur := rowMsg.Get()
									_, colHex := m.AccountBadgeFor(acctID, cur.AccountLabel, cur.AccountColorHex)
									bg, fg := tagColorsForHex(colHex)
									return smMiniTagAttr(true, fg, bg, 5)
								})
							} else {
								acctTagAttr = s.Of(
									s.Radius(4),
									s.Background(func() s.Color {
										cur := rowMsg.Get()
										_, colHex := m.AccountBadgeFor(acctID, cur.AccountLabel, cur.AccountColorHex)
										bg, _ := tagColorsForHex(colHex)
										return bg
									}),
								)
							}
							myui.Row().Style(
								s.Height(17),
								s.Padding(0, 6),
								s.NoShrink(true),
								centerBoth,
								acctTagAttr,
							).Children(func() {
								myui.Text(func() string {
									cur := rowMsg.Get()
									lbl, _ := m.AccountBadgeFor(acctID, cur.AccountLabel, cur.AccountColorHex)
									return lbl
								}).Style(
									s.FontSize(10.5),
									s.FontWeight(s.Medium),
									s.FontFeatures("tnum"),
									s.TextColor(func() s.Color {
										cur := rowMsg.Get()
										_, colHex := m.AccountBadgeFor(acctID, cur.AccountLabel, cur.AccountColorHex)
										_, fg := tagColorsForHex(colHex)
										return fg
									}),
								)
							})
						})
					})
				})

				// 第 3 行：摘要预览（搜索时按命中位置展示上下文/收件人/附件并高亮关键词）
				myui.Spans(func() []myui.Span {
					cur := rowMsg.Get()
					q := strings.TrimSpace(m.searchQuery.Get())
					field := m.searchField.Get()
					if q == "" || !shouldHighlightPreview(field) {
						return []myui.Span{{Text: cur.Snippet}}
					}
					excerpt := m.searchExcerptFor(cur.ID, q, field)
					preview := buildSearchPreviewTextWithExcerpt(cur, q, field, excerpt)
					return buildSearchHighlightSpans(preview, q)
				}).Style(
					s.Width(s.Fill),
					s.FontSize(12),
					s.TextColor(uiTextMutedCol()),
					s.SingleLine(true),
				)
			})
		})
	})
}
