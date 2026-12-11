package ui

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// 文件夹与自动规则专用 Lucide 图标（包级一次性解析）。
var (
	icoFolderPlus = lucideSVG(`<path d="M12 10v6"/><path d="M9 13h6"/><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
	icoFolderMove = lucideSVG(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/><path d="M12 10v6"/><path d="m15 13-3 3-3-3"/>`)
	icoEditPencil = lucideSVG(`<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/>`)
	icoPlayCircle = lucideSVG(`<polygon points="6 3 20 12 6 21 6 3"/>`)
	icoWandRule   = lucideSVG(`<path d="M15 4V2"/><path d="M15 16v-2"/><path d="M8 9h2"/><path d="M20 9h2"/><path d="M17.8 11.8 19 13"/><path d="M15 9h.01"/><path d="M17.8 6.2 19 5"/><path d="m3 21 9-9"/><path d="M12.2 6.2 11 5"/>`)
)

const (
	sidebarContextMenuWidth     float32 = 196
	sidebarContextMenuEstHeight float32 = 224
)

// SidebarContextMenuKind 区分侧边栏右键目标（账号头或文件夹行）。
type SidebarContextMenuKind string

const (
	SidebarMenuAccount SidebarContextMenuKind = "account"
	SidebarMenuFolder  SidebarContextMenuKind = "folder"
)

// SidebarContextMenuState 描述侧边栏账号/文件夹右键菜单的状态快照。
type SidebarContextMenuState struct {
	Open       bool
	Kind       SidebarContextMenuKind
	X          float32
	Y          float32
	AccountID  string
	FolderID   string
	FolderName string
	FolderRole mail.FolderRole
}

func newSidebarContextMenuState() *myui.Signal[SidebarContextMenuState] {
	return myui.NewSignal(SidebarContextMenuState{})
}

func openSidebarAccountMenu(state *myui.Signal[SidebarContextMenuState], ev myui.PointerEvent, acctID string) bool {
	if state == nil || !isContextMenuTrigger(ev) || acctID == "" {
		return false
	}
	state.Set(SidebarContextMenuState{
		Open:      true,
		Kind:      SidebarMenuAccount,
		X:         ev.Window.X,
		Y:         ev.Window.Y,
		AccountID: acctID,
	})
	return true
}

func openSidebarFolderMenu(state *myui.Signal[SidebarContextMenuState], ev myui.PointerEvent, acctID, folderID, folderName string, role mail.FolderRole) bool {
	if state == nil || !isContextMenuTrigger(ev) || acctID == "" || folderID == "" {
		return false
	}
	state.Set(SidebarContextMenuState{
		Open:       true,
		Kind:       SidebarMenuFolder,
		X:          ev.Window.X,
		Y:          ev.Window.Y,
		AccountID:  acctID,
		FolderID:   folderID,
		FolderName: folderName,
		FolderRole: role,
	})
	return true
}

// renderSidebarContextMenuOverlay 渲染侧边栏账号与文件夹的 Arc 风格右键菜单浮层。
func renderSidebarContextMenuOverlay(m *MailModel) {
	state := m.sidebarMenu
	if state == nil {
		return
	}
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

	myui.Show(isOpen, func() {
		menuPos := myui.NewMemo(func() myui.Point {
			st := state.Get()
			sz := winSize.Get()
			x, y := clampContextMenuPos(st.X, st.Y, sz.Width, sz.Height, sidebarContextMenuWidth, sidebarContextMenuEstHeight)
			return myui.Point{X: x, Y: y}
		})
		isAccountMenu := myui.NewMemo(func() bool {
			return state.Get().Kind == SidebarMenuAccount
		})
		isFolderMenu := myui.NewMemo(func() bool {
			return state.Get().Kind == SidebarMenuFolder
		})
		isCustomFolder := myui.NewMemo(func() bool {
			st := state.Get()
			return st.Kind == SidebarMenuFolder && st.FolderRole == mail.RoleCustom
		})

		myui.Overlay(func() {
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				s.Background(s.Transparent),
			).OnPointer(func(ev myui.PointerEvent) {
				if ev.Kind == myui.PointerPress {
					closeMenu()
				}
			})

			smartisan := isSmartisanUI()
			menuPanelSt := s.Of(
				styleMailContextMenuPanel,
				s.Width(sidebarContextMenuWidth),
				s.Left(func() float32 { return menuPos.Get().X }),
				s.Top(func() float32 { return menuPos.Get().Y }),
			)
			if smartisan {
				menuPanelSt = s.Of(
					s.Position(s.Absolute),
					s.Width(sidebarContextMenuWidth),
					s.Padding(6),
					smPopoverPanelAttr(true, 11),
					s.Gap(1),
					s.Left(func() float32 { return menuPos.Get().X }),
					s.Top(func() float32 { return menuPos.Get().Y }),
					s.Enter(s.Opacity(0), s.Scale(0.94), s.Y(-6)),
					s.Exit(s.Opacity(0), s.Scale(0.96), s.Y(-3)),
					myui.Animate(trPopup),
				)
			}

			myui.Column().
				Role(myui.RoleMenu).
				Style(menuPanelSt).
				OverlayShortcut(0, myui.KeyEscape, closeMenu).
				Children(func() {
					myui.Show(isAccountMenu, func() {
						renderMailContextMenuItem(icoRefresh, colTextSecondary, "收新邮件", false, nil, func() {
							acctID := state.Peek().AccountID
							closeMenu()
							m.SyncSingleAccount(acctID)
						})
						renderMailContextMenuItem(icoFolderPlus, colTextSecondary, "新建文件夹", false, nil, func() {
							acctID := state.Peek().AccountID
							closeMenu()
							m.OpenCreateFolderDialog(acctID, nil)
						})
						renderMailContextMenuDivider()
						renderMailContextMenuItem(icoCtxCopy, colTextSecondary, "复制邮箱地址", false, nil, func() {
							acctID := state.Peek().AccountID
							closeMenu()
							m.CopyAccountEmail(acctID)
						})
						renderMailContextMenuItem(icoSliders, colTextSecondary, "管理自动规则", false, nil, func() {
							acctID := state.Peek().AccountID
							closeMenu()
							m.OpenAutoRulesSettings(acctID)
						})
						renderMailContextMenuItem(icoSettings, colTextSecondary, "账号设置", false, nil, func() {
							acctID := state.Peek().AccountID
							closeMenu()
							m.OpenAccountSettings(acctID)
						})
					})

					myui.Show(isFolderMenu, func() {
						renderMailContextMenuItem(icoRefresh, colTextSecondary, "同步此文件夹", false, nil, func() {
							st := state.Peek()
							closeMenu()
							m.SyncSingleFolder(st.AccountID, st.FolderID, st.FolderName)
						})
						renderMailContextMenuItem(icoFolderPlus, colTextSecondary, "新建文件夹", false, nil, func() {
							acctID := state.Peek().AccountID
							closeMenu()
							m.OpenCreateFolderDialog(acctID, nil)
						})
						myui.Show(isCustomFolder, func() {
							renderMailContextMenuDivider()
							renderMailContextMenuItem(icoEditPencil, colTextSecondary, "重命名文件夹", false, nil, func() {
								st := state.Peek()
								closeMenu()
								m.OpenRenameFolderDialog(st.AccountID, st.FolderID, st.FolderName)
							})
							renderMailContextMenuItem(icoTrash, colAccentRed, "删除文件夹", true, nil, func() {
								st := state.Peek()
								closeMenu()
								m.OpenDeleteFolderDialog(st.AccountID, st.FolderID, st.FolderName)
							})
						})
					})
				})
		})
	})
}

// renderFolderDialog 渲染「新建 / 重命名 / 删除文件夹」的轻巧 Arc 模态弹窗。
func renderFolderDialog(m *MailModel) {
	isDelete := myui.NewMemo(func() bool { return m.folderDialogMode.Get() == "delete" })
	notDelete := myui.NewMemo(func() bool { return m.folderDialogMode.Get() != "delete" })
	hasErr := myui.NewMemo(func() bool { return strings.TrimSpace(m.folderDialogErr.Get()) != "" })

	myui.DialogBase(m.folderDialogOpen, func(backdrop, panel myui.Element) {
		smartisan := isSmartisanUI()
		backdrop.Style(
			s.Padding(24),
			s.Background(s.RGBA(0, 0, 0, 0.42)),
			centerBoth,
		)
		if smartisan {
			panel.Style(
				s.Width(408),
				smModalPanelAttr(true, 13),
				s.Padding(20, 22),
				s.Gap(14),
			)
		} else {
			panel.Style(
				s.Width(408),
				s.Background(colCardBg),
				s.Radius(14),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colPopShadow},
					s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow},
				),
				s.Padding(20, 22),
				s.Gap(14),
			)
		}
		myui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
						// 顶部标题与关闭按钮
						myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							myui.Column().Style(s.Gap(2)).Children(func() {
								myui.Text(func() string {
									switch m.folderDialogMode.Get() {
									case "rename":
										return "重命名文件夹"
									case "delete":
										return "删除文件夹"
									default:
										return "新建文件夹"
									}
								}).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
								myui.Text(func() string {
									return m.AccountLabelByID(m.folderDialogAcctID.Get())
								}).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
							})
							renderDialogCloseBtn(func() { m.CloseFolderDialog() })
						})

						// 新建 / 重命名输入框
						myui.Show(notDelete, func() {
							myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								myui.Text("文件夹名称").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
								nameInput := myui.TextInputBase(m.folderDialogName).
									Placeholder("输入文件夹名称").
									OnSubmit(func() { m.SubmitFolderDialog() })
								if smartisan {
									nameInput.Style(
										s.Width(s.Fill), s.Height(36), s.Padding(0, 11),
										smInputAttr(true, 8),
										s.FontSize(13), s.TextColor(smText),
									)
								} else {
									nameInput.Style(
										s.Width(s.Fill), s.Height(36), s.Padding(0, 11), s.Radius(8),
										s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
										s.FontSize(13), s.TextColor(colTextPrimary),
									)
								}
								myui.Text("更改将同步到邮箱服务端").Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
							})
						})

						// 删除确认文案
						myui.Show(isDelete, func() {
							delCardBdr := colBorderSubtle
							if smartisan {
								delCardBdr = colArcErrorBorder
							}
							myui.Column().Style(
								s.Width(s.Fill),
								s.Padding(12, 14),
								s.Radius(10),
								s.Background(colDangerSoft),
								s.BorderWidth(1),
								s.BorderColor(delCardBdr),
								s.Gap(4),
							).Children(func() {
								myui.Text(func() string {
									return "确定删除文件夹「" + m.folderDialogOldName.Get() + "」吗？"
								}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colAccentRed))
								myui.Text("该操作会同步删除云端目录及其中邮件，且无法撤销。").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
							})
						})

						// 错误提示
						myui.Show(hasErr, func() {
							myui.Text(m.folderDialogErr).Style(s.FontSize(12), s.TextColor(colAccentRed))
						})

						// 底部操作栏
						myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).Children(func() {
							var cancelBtnSt s.Attr
							if smartisan {
								cancelBtnSt = s.Of(
									secondaryBtnAttr(),
									s.Height(32), s.Padding(0, 14), centerBoth,
								)
							} else {
								cancelBtnSt = s.Of(
									s.Height(32), s.Padding(0, 14), s.Radius(999), centerBoth,
									s.Cursor(s.CursorPointer),
									s.Background(colSecBtnBg),
									s.BorderWidth(1), s.BorderColor(colBorder),
									s.Hover(s.Background(colNavHover)),
									s.Pressed(s.Scale(0.97)),
									myui.Animate(trTactile),
								)
							}
							myui.Row().Style(cancelBtnSt).OnClick(func() {
								m.CloseFolderDialog()
							}).Children(func() {
								myui.Text("取消").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
							})

							var confirmBtnSt s.Attr
							if smartisan {
								accentBtn := smPrimaryButtonAttr(true, "accent", 8, true)
								dangerBtn := smPrimaryButtonAttr(true, "danger", 8, true)
								confirmBtnSt = s.Of(
									s.Height(32), s.Padding(0, 16), centerBoth,
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if isDelete.Get() {
											return dangerBtn
										}
										return accentBtn
									}),
									s.Opacity(func() float32 {
										if m.folderDialogBusy.Get() {
											return 0.65
										}
										return 1
									}),
								)
							} else {
								confirmBtnSt = s.Of(
									s.Height(32), s.Padding(0, 16), s.Radius(999), centerBoth,
									s.Cursor(s.CursorPointer),
									s.Background(func() s.Color {
										if isDelete.Get() {
											return colAccentRed
										}
										return colArcPrimaryBg
									}),
									s.Opacity(func() float32 {
										if m.folderDialogBusy.Get() {
											return 0.65
										}
										return 1
									}),
									s.Hover(s.Y(-0.5)),
									s.Pressed(s.Scale(0.97)),
									myui.Animate(trTactile),
								)
							}
							myui.Row().Style(confirmBtnSt).OnClick(func() {
								m.SubmitFolderDialog()
							}).Children(func() {
								myui.Text(func() string {
									if m.folderDialogBusy.Get() {
										switch m.folderDialogMode.Get() {
										case "rename":
											return "正在重命名…"
										case "delete":
											return "正在删除…"
										default:
											return "正在创建…"
										}
									}
									switch m.folderDialogMode.Get() {
									case "rename":
										return "确认重命名"
									case "delete":
										return "确认删除"
									default:
										return "创建文件夹"
									}
								}).Style(
									s.FontSize(12.5),
									s.FontWeight(s.Semibold),
									s.TextColor(func() s.Color {
										if smartisan || isDelete.Get() {
											return s.Hex("#FFFFFF")
										}
										return colArcPrimaryFg
									}),
								)
							})
						})
		})
	})
}

// renderAutoRuleDialog 渲染「自动移动规则」创建弹窗（支持按发件人/按主题关键词、目标目录选择与快捷新建文件夹）。
func renderAutoRuleDialog(m *MailModel) {
	hasErr := myui.NewMemo(func() bool { return strings.TrimSpace(m.ruleDialogErr.Get()) != "" })
	multiAccts := myui.NewMemo(func() bool { return len(m.accounts.Get()) > 1 })
	targetFolders := myui.NewMemoFunc(func() []sidebarFolderItem {
		acctID := m.ruleDialogAcctID.Get()
		list := m.RuleTargetFoldersForAccount(acctID)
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
	noTargetFolders := myui.NewMemo(func() bool { return len(targetFolders.Get()) == 0 })

	myui.DialogBase(m.ruleDialogOpen, func(backdrop, panel myui.Element) {
		smartisan := isSmartisanUI()
		backdrop.Style(
			s.Padding(24),
			s.Background(s.RGBA(0, 0, 0, 0.42)),
			centerBoth,
		)
		if smartisan {
			panel.Style(
				s.Width(476),
				smModalPanelAttr(true, 13),
				s.Padding(20, 22),
				s.Gap(14),
			)
		} else {
			panel.Style(
				s.Width(476),
				s.Background(colCardBg),
				s.Radius(14),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colPopShadow},
					s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow},
				),
				s.Padding(20, 22),
				s.Gap(14),
			)
		}
		myui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
						// 标题栏
						myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							myui.Column().Style(s.Gap(2)).Children(func() {
								myui.Text("自动移动邮件规则").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
								myui.Text(func() string {
									return m.AccountLabelByID(m.ruleDialogAcctID.Get())
								}).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
							})
							renderDialogCloseBtn(func() { m.CloseRuleDialog() })
						})

						// 多账号切换胶囊
						myui.Show(multiAccts, func() {
							acctItems := myui.NewMemoFunc(func() []sidebarAccountItem {
								list := m.accounts.Get()
								out := make([]sidebarAccountItem, 0, len(list))
								for _, a := range list {
									t := strings.TrimSpace(a.Label)
									if t == "" {
										t = a.Email
									}
									out = append(out, sidebarAccountItem{id: a.ID, provider: a.Provider, title: t})
								}
								return out
							}, slices.Equal)
							smChipSel := smPressedAttr(true, 7.5, smBorderStrong, true)
							smChipIdle := smButtonAttr(true, 7.5, true)
							myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
								myui.For(acctItems, func(it sidebarAccountItem) string { return it.id }, func(it sidebarAccountItem) {
									aid := it.id
									active := myui.NewMemo(func() bool { return m.ruleDialogAcctID.Get() == aid })
									var chipSt s.Attr
									if smartisan {
										chipSt = s.Of(
											s.Height(28), s.Padding(0, 10), s.Align(s.Center), s.Gap(6),
											s.Cursor(s.CursorPointer),
											s.Dynamic(func() s.Attr {
												if active.Get() {
													return smChipSel
												}
												return smChipIdle
											}),
										)
									} else {
										chipSt = s.Of(
											s.Height(28), s.Padding(0, 10), s.Radius(999), s.Align(s.Center), s.Gap(6),
											s.Cursor(s.CursorPointer),
											s.Background(func() s.Color {
												if active.Get() {
													return colArcPrimaryBg
												}
												return colSubtleBg
											}),
											s.BorderWidth(1),
											s.BorderColor(func() s.Color {
												if active.Get() {
													return colArcPrimaryBorder
												}
												return colBorder
											}),
											myui.Animate(trTactile),
										)
									}
									myui.Row().Style(chipSt).OnClick(func() {
										m.ruleDialogAcctID.Set(aid)
										m.ruleDialogTargetID.Set(m.suggestTargetFolderID(aid, "", ""))
									}).Children(func() {
										renderProviderBadge(it.provider, 13)
										myui.Text(it.title).Style(
											s.FontSize(12),
											s.FontWeight(func() s.Weight {
												if smartisan && active.Get() {
													return s.Semibold
												}
												return s.Medium
											}),
											s.TextColor(func() s.Color {
												if active.Get() {
													if smartisan {
														return smAccent
													}
													return colArcPrimaryFg
												}
												if smartisan {
													return smText
												}
												return colTextPrimary
											}),
										)
									})
								})
							})
						})

						// 匹配维度切换（按发件人 / 按主题关键词）
						myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							var trackSt s.Attr
							if smartisan {
								trackSt = s.Of(s.Padding(3), smWellAttr(true, 8.5), s.Gap(4))
							} else {
								trackSt = s.Of(
									s.Padding(3), s.Radius(10), s.Background(colSubtleBg),
									s.BorderWidth(1), s.BorderColor(colBorderSubtle), s.Gap(4),
								)
							}
							smSegActive := smButtonAttr(true, 6.5, false)
							smSegIdle := s.Of(s.Radius(6.5), s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent))
							myui.Row().Style(trackSt).Children(func() {
								renderRuleTypeTab := func(rt mail.AutoMoveRuleType, label string) {
									active := myui.NewMemo(func() bool { return m.ruleDialogMatchType.Get() == rt })
									var tabSt s.Attr
									if smartisan {
										tabSt = s.Of(
											s.Grow(1), s.Height(28), centerBoth, s.Cursor(s.CursorPointer),
											s.Dynamic(func() s.Attr {
												if active.Get() {
													return smSegActive
												}
												return smSegIdle
											}),
										)
									} else {
										tabSt = s.Of(
											s.Grow(1), s.Height(28), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
											s.Background(func() s.Color {
												if active.Get() {
													return colCardBg
												}
												return s.Transparent
											}),
											s.Shadow(func() s.BoxShadow {
												if active.Get() {
													return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
												}
												return s.BoxShadow{}
											}),
											myui.Animate(trTactile),
										)
									}
									myui.Row().Style(tabSt).OnClick(func() {
										m.ruleDialogMatchType.Set(rt)
									}).Children(func() {
										myui.Text(label).Style(
											s.FontSize(12.5),
											s.FontWeight(func() s.Weight {
												if active.Get() {
													return s.Semibold
												}
												return s.Regular
											}),
											s.TextColor(func() s.Color {
												if active.Get() {
													if smartisan {
														return smText
													}
													return colTextPrimary
												}
												if smartisan {
													return smTextSec
												}
												return colTextSecondary
											}),
										)
									})
								}
								renderRuleTypeTab(mail.RuleMatchSender, "按发件人")
								renderRuleTypeTab(mail.RuleMatchSubject, "按主题关键词")
							})

							myui.Text(func() string {
								if m.ruleDialogMatchType.Get() == mail.RuleMatchSubject {
									return "主题包含关键词"
								}
								return "发件人邮箱"
							}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))

							valInput := myui.TextInputBase(m.ruleDialogValue).
								Placeholder(func() string {
									if m.ruleDialogMatchType.Get() == mail.RuleMatchSubject {
										return "输入主题关键词"
									}
									return "输入发件人邮箱地址"
								}).
								OnSubmit(func() { m.SubmitRuleDialog() })
							if smartisan {
								valInput.Style(
									s.Width(s.Fill), s.Height(36), s.Padding(0, 11),
									smInputAttr(true, 8),
									s.FontSize(13), s.TextColor(smText),
								)
							} else {
								valInput.Style(
									s.Width(s.Fill), s.Height(36), s.Padding(0, 11), s.Radius(8),
									s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
									s.FontSize(13), s.TextColor(colTextPrimary),
								)
							}
						})

						// 目标文件夹选择（内置快捷新建文件夹按钮）
						myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								myui.Text("移动至文件夹").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
								var newFolderBtnSt s.Attr
								if smartisan {
									newFolderBtnSt = s.Of(
										s.Height(25), s.Padding(0, 9), s.Align(s.Center), s.Gap(4),
										s.Cursor(s.CursorPointer),
										smButtonAttr(true, 6.5, true),
									)
								} else {
									newFolderBtnSt = s.Of(
										s.Height(24), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.Gap(4),
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(colNavHover)),
										myui.Animate(trTactile),
									)
								}
								myui.Row().Style(newFolderBtnSt).OnClick(func() {
									acctID := m.ruleDialogAcctID.Peek()
									m.OpenCreateFolderDialog(acctID, func(created mail.Folder) {
										if created.ID != "" {
											m.ruleDialogTargetID.Set(created.ID)
										}
									})
								}).Children(func() {
									myui.Icon(icoFolderPlus).Style(s.Width(12.5), s.Height(12.5), s.TextColor(uiAccentCol()))
									myui.Text("新建文件夹").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiAccentCol()))
								})
							})

							var listBoxSt s.Attr
							if smartisan {
								listBoxSt = s.Of(
									s.Width(s.Fill),
									s.Height(156),
									smInputAttr(true, 9),
									s.Overflow(s.Clip),
								)
							} else {
								listBoxSt = s.Of(
									s.Width(s.Fill),
									s.Height(156),
									s.Radius(10),
									s.Background(colMetaCardBg),
									s.BorderWidth(1),
									s.BorderColor(colBorder),
									s.Overflow(s.Clip),
								)
							}
							myui.Box().Style(listBoxSt).Children(func() {
								myui.Show(noTargetFolders, func() {
									myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), centerBoth, s.Gap(4)).Children(func() {
										myui.Text("暂无可用目标文件夹").Style(s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
										myui.Text("点击右上角新建文件夹").Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
									})
								})
								myui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(5)).Children(func() {
									myui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
										myui.For(targetFolders, func(f sidebarFolderItem) string { return f.accountID + ":" + f.id }, func(f sidebarFolderItem) {
											fid := f.id
											selected := myui.NewMemo(func() bool { return m.ruleDialogTargetID.Get() == fid })
											var rowSt s.Attr
											if smartisan {
												rowSt = s.Of(
													s.Width(s.Fill),
													s.Height(30),
													s.Padding(0, 9),
													s.Radius(6.5),
													s.Align(s.Center),
													s.Justify(s.SpaceBetween),
													s.Cursor(s.CursorPointer),
													s.Background(func() s.Color {
														if selected.Get() {
															return smCardSelected
														}
														return s.Transparent
													}),
													s.BorderWidth(1),
													s.BorderColor(func() s.Color {
														if selected.Get() {
															return smBorderStrong
														}
														return s.Transparent
													}),
													s.Hover(s.Background(smCardHover)),
													myui.Animate(trTactile),
												)
											} else {
												rowSt = s.Of(
													s.Width(s.Fill),
													s.Height(30),
													s.Padding(0, 9),
													s.Radius(7),
													s.Align(s.Center),
													s.Justify(s.SpaceBetween),
													s.Cursor(s.CursorPointer),
													s.Background(func() s.Color {
														if selected.Get() {
															return colNavSelected
														}
														return s.Transparent
													}),
													s.Hover(s.Background(colNavHover)),
													myui.Animate(trTactile),
												)
											}
											myui.Row().Style(rowSt).OnClick(func() {
												m.ruleDialogTargetID.Set(fid)
											}).Children(func() {
												myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
													myui.Icon(folderIcon(f.role)).Style(
														s.Width(13.5), s.Height(13.5), s.NoShrink(true),
														s.TextColor(func() s.Color {
															if selected.Get() {
																if smartisan {
																	return smAccent
																}
																return colTextPrimary
															}
															if smartisan {
																return smTextMuted
															}
															return colTextMuted
														}),
													)
													myui.Text(f.name).Style(
														s.FontSize(12.5),
														s.FontWeight(func() s.Weight {
															if selected.Get() {
																return s.Medium
															}
															return s.Regular
														}),
														s.TextColor(func() s.Color {
															if smartisan {
																if selected.Get() {
																	return smAccent
																}
																return smText
															}
															return colTextPrimary
														}),
														s.SingleLine(true),
													)
												})
												myui.Show(selected, func() {
													myui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.NoShrink(true), s.TextColor(uiAccentCol()))
												})
											})
										})
									})
								})
							})
						})

						// 同时清理收件箱历史存量开关
						var applyRowSt s.Attr
						if smartisan {
							applyRowSt = s.Of(
								s.Width(s.Fill), s.Padding(10, 12),
								smWellAttr(true, 9.5),
								s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
							)
						} else {
							applyRowSt = s.Of(
								s.Width(s.Fill), s.Padding(10, 12), s.Radius(10),
								s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorderSubtle),
								s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
							)
						}
						myui.Row().Style(applyRowSt).Children(func() {
							myui.Column().Style(s.Gap(2), s.Grow(1), s.MinWidth(0)).Children(func() {
								myui.Text("立即移动收件箱已有邮件").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
								myui.Text("通过云端检索批量移入目标文件夹并同步服务端").Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
							})
							renderArcSwitch(m.ruleDialogApplyNow, func(v bool) {
								m.ruleDialogApplyNow.Set(v)
							})
						})

						myui.Show(hasErr, func() {
							myui.Text(m.ruleDialogErr).Style(s.FontSize(12), s.TextColor(colAccentRed))
						})

						// 底部按钮
						myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).Children(func() {
							var cancelSt s.Attr
							if smartisan {
								cancelSt = s.Of(secondaryBtnAttr(), s.Height(32), s.Padding(0, 14), centerBoth)
							} else {
								cancelSt = s.Of(
									s.Height(32), s.Padding(0, 14), s.Radius(999), centerBoth,
									s.Cursor(s.CursorPointer),
									s.Background(colSecBtnBg),
									s.BorderWidth(1), s.BorderColor(colBorder),
									s.Hover(s.Background(colNavHover)),
									s.Pressed(s.Scale(0.97)),
									myui.Animate(trTactile),
								)
							}
							myui.Row().Style(cancelSt).OnClick(func() {
								m.CloseRuleDialog()
							}).Children(func() {
								myui.Text("取消").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
							})

							var saveSt s.Attr
							if smartisan {
								saveSt = s.Of(
									s.Height(32), s.Padding(0, 16), centerBoth,
									s.Cursor(s.CursorPointer),
									smPrimaryButtonAttr(true, "accent", 8, true),
									s.Opacity(func() float32 {
										if m.ruleDialogBusy.Get() {
											return 0.65
										}
										return 1
									}),
								)
							} else {
								saveSt = s.Of(
									s.Height(32), s.Padding(0, 16), s.Radius(999), centerBoth,
									s.Cursor(s.CursorPointer),
									s.Background(colArcPrimaryBg),
									s.Opacity(func() float32 {
										if m.ruleDialogBusy.Get() {
											return 0.65
										}
										return 1
									}),
									s.Hover(s.Background(colArcPrimaryHover)),
									s.Pressed(s.Scale(0.97)),
									myui.Animate(trTactile),
								)
							}
							myui.Row().Style(saveSt).OnClick(func() {
								m.SubmitRuleDialog()
							}).Children(func() {
								myui.Text(func() string {
									if m.ruleDialogBusy.Get() {
										return "正在同步移动…"
									}
									if m.ruleDialogApplyNow.Get() {
										return "保存并移动"
									}
									return "保存规则"
								}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(primaryBtnTextColor(smartisan)))
							})
						})
		})
	})
}

// renderSettingsRulesTab 渲染设置页「自动规则」管理标签页。
func renderSettingsRulesTab(m *MailModel) {
	filteredRules := myui.NewMemoFunc(func() []mail.AutoMoveRule {
		all := m.autoRules.Get()
		filterAcct := m.rulesFilterAcctID.Get()
		if filterAcct == "" {
			return all
		}
		out := make([]mail.AutoMoveRule, 0, len(all))
		for _, r := range all {
			if r.AccountID == filterAcct {
				out = append(out, r)
			}
		}
		return out
	}, slices.Equal)
	hasRules := myui.NewMemo(func() bool { return len(filteredRules.Get()) > 0 })
	noRules := myui.NewMemo(func() bool { return len(filteredRules.Get()) == 0 })

	acctItems := myui.NewMemoFunc(func() []sidebarAccountItem {
		list := m.accounts.Get()
		out := make([]sidebarAccountItem, 0, len(list))
		for _, a := range list {
			t := strings.TrimSpace(a.Label)
			if t == "" {
				t = a.Email
			}
			out = append(out, sidebarAccountItem{id: a.ID, provider: a.Provider, title: t})
		}
		return out
	}, slices.Equal)

	smartisan := isSmartisanUI()
	smFilterSel := smPressedAttr(true, 7.5, smBorderStrong, true)
	smFilterIdle := smButtonAttr(true, 7.5, true)

	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		// 顶部说明与新建按钮
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			myui.Column().Style(s.Gap(3), s.Grow(1), s.MinWidth(0)).Children(func() {
				myui.Text("收件箱自动分类规则").Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
				myui.Text("新邮件到达时自动在云端移至指定文件夹，所有设备同步生效").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
			})
			var newRuleBtnSt s.Attr
			if smartisan {
				newRuleBtnSt = s.Of(
					s.Height(32), s.Padding(0, 14), centerBoth, s.Gap(6), s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					smPrimaryButtonAttr(true, "accent", 8, true),
				)
			} else {
				newRuleBtnSt = s.Of(
					s.Height(32), s.Padding(0, 14), s.Radius(999), centerBoth, s.Gap(6), s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Background(colArcPrimaryBg),
					s.Hover(s.Background(colArcPrimaryHover)),
					s.Pressed(s.Scale(0.97)),
					myui.Animate(trTactile),
				)
			}
			myui.Row().Style(newRuleBtnSt).OnClick(func() {
				m.OpenCreateAutoRuleBlank(m.rulesFilterAcctID.Peek())
			}).Children(func() {
				myui.Icon(icoWandRule).Style(s.Width(13), s.Height(13), s.TextColor(primaryBtnTextColor(smartisan)))
				myui.Text("新建规则").Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(primaryBtnTextColor(smartisan)))
			})
		})

		// 账号筛选栏
		myui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
			allActive := myui.NewMemo(func() bool { return m.rulesFilterAcctID.Get() == "" })
			var allChipSt s.Attr
			if smartisan {
				allChipSt = s.Of(
					s.Height(28), s.Padding(0, 11), centerBoth,
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						if allActive.Get() {
							return smFilterSel
						}
						return smFilterIdle
					}),
				)
			} else {
				allChipSt = s.Of(
					s.Height(28), s.Padding(0, 11), s.Radius(999), centerBoth,
					s.Cursor(s.CursorPointer),
					s.Background(func() s.Color {
						if allActive.Get() {
							return colArcPrimaryBg
						}
						return colSubtleBg
					}),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						if allActive.Get() {
							return colArcPrimaryBorder
						}
						return colBorder
					}),
					myui.Animate(trTactile),
				)
			}
			myui.Row().Style(allChipSt).OnClick(func() {
				m.rulesFilterAcctID.Set("")
			}).Children(func() {
				myui.Text("全部账号").Style(
					s.FontSize(12),
					s.FontWeight(func() s.Weight {
						if smartisan && allActive.Get() {
							return s.Semibold
						}
						return s.Medium
					}),
					s.TextColor(func() s.Color {
						if allActive.Get() {
							if smartisan {
								return smAccent
							}
							return colArcPrimaryFg
						}
						if smartisan {
							return smText
						}
						return colTextPrimary
					}),
				)
			})

			myui.For(acctItems, func(it sidebarAccountItem) string { return it.id }, func(it sidebarAccountItem) {
				aid := it.id
				active := myui.NewMemo(func() bool { return m.rulesFilterAcctID.Get() == aid })
				var acctChipSt s.Attr
				if smartisan {
					acctChipSt = s.Of(
						s.Height(28), s.Padding(0, 10), s.Align(s.Center), s.Gap(6),
						s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							if active.Get() {
								return smFilterSel
							}
							return smFilterIdle
						}),
					)
				} else {
					acctChipSt = s.Of(
						s.Height(28), s.Padding(0, 10), s.Radius(999), s.Align(s.Center), s.Gap(6),
						s.Cursor(s.CursorPointer),
						s.Background(func() s.Color {
							if active.Get() {
								return colArcPrimaryBg
							}
							return colSubtleBg
						}),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if active.Get() {
								return colArcPrimaryBorder
							}
							return colBorder
						}),
						myui.Animate(trTactile),
					)
				}
				myui.Row().Style(acctChipSt).OnClick(func() {
					m.rulesFilterAcctID.Set(aid)
				}).Children(func() {
					renderProviderBadge(it.provider, 13)
					myui.Text(it.title).Style(
						s.FontSize(12),
						s.FontWeight(func() s.Weight {
							if smartisan && active.Get() {
								return s.Semibold
							}
							return s.Medium
						}),
						s.TextColor(func() s.Color {
							if active.Get() {
								if smartisan {
									return smAccent
								}
								return colArcPrimaryFg
							}
							if smartisan {
								return smText
							}
							return colTextPrimary
						}),
					)
				})
			})
		})

		// 空态引导
		myui.Show(noRules, func() {
			renderSettingsCard(func() {
				myui.Column().Style(s.Width(s.Fill), s.Padding(24, 16), centerBoth, s.Gap(6)).Children(func() {
					myui.Icon(icoWandRule).Style(s.Width(22), s.Height(22), s.TextColor(uiTextMutedCol()))
					myui.Text("暂无自动移动规则").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					myui.Text("在邮件列表右键「移动」或点击上方「新建规则」即可快速配置").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
				})
			})
		})

		// 规则卡片列表
		myui.Show(hasRules, func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				myui.For(filteredRules, func(r mail.AutoMoveRule) string {
					return r.ID + ":" + strconv.FormatBool(r.Enabled) + ":" + r.TargetFolderID + ":" + strconv.Itoa(r.MatchedCount)
				}, func(rule mail.AutoMoveRule) {
					ruleSnap := rule
					enabledSig := myui.NewSignal(ruleSnap.Enabled)
					isRunning := myui.NewMemo(func() bool { return m.ruleRunningID.Get() == ruleSnap.ID })
					matchTag := "发件人"
					if ruleSnap.MatchType == mail.RuleMatchSubject {
						matchTag = "主题关键词"
					}
					acctName := m.AccountLabelByID(ruleSnap.AccountID)

					renderSettingsCard(func() {
						myui.Row().Style(
							s.Width(s.Fill), s.Padding(12, 14), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
						).Children(func() {
							myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
									myui.Text(ruleSnap.Name).Style(
										s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true),
									)
									if acctName != "" {
										var acctTagSt s.Attr
										if smartisan {
											acctTagSt = s.Of(
												s.Height(20), s.Padding(0, 7), centerBoth, s.NoShrink(true),
												smMiniTagAttr(true, smTextSec, smCardElevated, 5.5),
											)
										} else {
											acctTagSt = s.Of(
												s.Height(19), s.Padding(0, 7), s.Radius(999), centerBoth, s.Background(colSubtleBg), s.NoShrink(true),
											)
										}
										myui.Row().Style(acctTagSt).Children(func() {
											myui.Text(acctName).Style(s.FontSize(11), s.TextColor(uiTextSecondaryCol()))
										})
									}
								})

								myui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
									myui.Text(matchTag + "：" + ruleSnap.MatchValue).Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
									myui.Icon(icoArrowRight).Style(s.Width(12), s.Height(12), s.TextColor(uiTextMutedCol()))
									var folderTagSt s.Attr
									folderIcoCol := colTextSecondary
									folderTxtCol := colTextPrimary
									if smartisan {
										folderTagSt = s.Of(
											s.Height(21), s.Padding(0, 7), s.Align(s.Center), s.Gap(4),
											smMiniTagAttr(true, smAccent, smAccentSoft, 5.5),
										)
										folderIcoCol = smAccent
										folderTxtCol = smAccent
									} else {
										folderTagSt = s.Of(
											s.Height(20), s.Padding(0, 7), s.Radius(6), s.Align(s.Center), s.Gap(4), s.Background(colNavHover),
										)
									}
									myui.Row().Style(folderTagSt).Children(func() {
										myui.Icon(icoFolder).Style(s.Width(11.5), s.Height(11.5), s.TextColor(folderIcoCol))
										myui.Text(ruleSnap.TargetFolderName).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(folderTxtCol))
									})
									if ruleSnap.MatchedCount > 0 {
										myui.Text("已移动 " + strconv.Itoa(ruleSnap.MatchedCount) + " 封").Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
									}
								})
							})

							myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
								var runBtnSt s.Attr
								if smartisan {
									runBtnSt = s.Of(
										secondaryBtnAttr(),
										s.Height(28), s.Padding(0, 10), s.Align(s.Center), s.Gap(5),
									)
								} else {
									runBtnSt = s.Of(
										s.Height(28), s.Padding(0, 10), s.Radius(999), s.Align(s.Center), s.Gap(5),
										s.Cursor(s.CursorPointer),
										s.Background(colSecBtnBg),
										s.BorderWidth(1), s.BorderColor(colBorder),
										s.Hover(s.Background(colNavHover)),
										s.Pressed(s.Scale(0.96)),
										myui.Animate(trTactile),
									)
								}
								myui.Row().Style(runBtnSt).OnClick(func() {
									m.RunAutoRuleNow(ruleSnap)
								}).Children(func() {
									myui.Icon(icoPlayCircle).Style(s.Width(11), s.Height(11), s.TextColor(uiTextSecondaryCol()))
									myui.Text(func() string {
										if isRunning.Get() {
											return "执行中…"
										}
										return "立即执行"
									}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
								})

								renderArcSwitch(enabledSig, func(v bool) {
									enabledSig.Set(v)
									m.ToggleAutoRule(ruleSnap.ID, v)
								})

								var delBtnSt s.Attr
								if smartisan {
									delBtnSt = s.Of(
										s.Width(28), s.Height(28), centerBoth,
										s.Cursor(s.CursorPointer),
										smButtonAttr(true, 7, true),
									)
								} else {
									delBtnSt = s.Of(
										s.Width(28), s.Height(28), s.Radius(7), centerBoth,
										s.Cursor(s.CursorPointer),
										s.Hover(s.Background(colDangerSoft)),
										s.Pressed(s.Scale(0.95)),
										myui.Animate(trTactile),
									)
								}
								myui.Row().Label("删除规则").Style(delBtnSt).OnClick(func() {
									m.DeleteAutoRule(ruleSnap.ID)
								}).Children(func() {
									myui.Icon(icoTrash).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentRed))
								})
							})
						})
					})
				})
			})
		})
	})
}
