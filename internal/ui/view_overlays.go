package ui

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/ai"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

var accountColorOptions = []string{
	"#EA4335", // 红色
	"#2563EB", // 蓝色
	"#16A34A", // 绿色
	"#D97706", // 琥珀
	"#7C3AED", // 紫色
	"#0284C7", // 天蓝
}

func styleArcPopover(panel myui.Element, width float32) {
	if isSmartisanUI() {
		panel.Style(
			s.Width(width),
			s.Padding(5),
			smPopoverPanelAttr(true, 11),
			s.Gap(2),
			s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(-5)),
			s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(-3)),
			myui.Animate(trPopup),
		)
		return
	}
	panel.Style(
		s.Width(width),
		s.Padding(5),
		s.Radius(11),
		s.Background(colCardBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 24, Color: colPopShadow}),
		s.Gap(2),
		s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(-5)),
		s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(-3)),
		myui.Animate(trPopup),
	)
}

func renderPopoverItem(icon *myui.SVG, label, shortcut string, onClick func()) {
	hoverBg := colSubtleBg
	if isSmartisanUI() {
		hoverBg = smCardHover
	}
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Scale(0.98)),
		myui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.Icon(icon).Style(s.Width(13.5), s.Height(13.5), s.TextColor(uiTextSecondaryCol()))
			myui.Text(label).Style(s.FontSize(12.5), s.TextColor(uiTextPrimaryCol()))
		})
		if shortcut != "" {
			myui.Text(shortcut).Style(s.FontSize(11), s.TextColor(uiTextMutedCol()))
		}
	})
}

func renderCheckPopoverItem(label string, checked func() bool, onClick func()) {
	hoverBg := colSubtleBg
	if isSmartisanUI() {
		hoverBg = smCardHover
	}
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hoverBg)),
		s.Pressed(s.Scale(0.98)),
		myui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		myui.Text(label).Style(
			s.FontSize(12.5),
			s.FontWeight(func() s.Weight {
				if checked() {
					return s.Medium
				}
				return s.Regular
			}),
			s.TextColor(uiTextPrimaryCol()),
		)
		myui.Show(checked, func() {
			myui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.TextColor(uiAccentCol()))
		})
	})
}

func renderOverlays(m *MailModel) {
	renderComposeDialog(m)
	renderComposeContactPickerDialog(m)
	renderContactsDialog(m)
	renderContactHistoryDialog(m)
	renderManageAccountsDialog(m)
	renderSettingsDialog(m)
	renderAutoRuleDialog(m)
	renderFolderDialog(m)
	renderCommandPalette(m)
	renderSidebarContextMenuOverlay(m)
	renderNewMailBanner(
		m.newMailPopup,
		m.otpCopiedKey,
		func() bool { return m.updateFloatingCardMode() != updateBannerNone },
		m.OpenNewMailFromPopup,
		m.MarkNewMailReadFromPopup,
		m.CopyVerificationCode,
		func() { m.DismissNewMailPopup(0) },
	)
	renderMailContextMenuOverlay(m.contextMenu, MailContextMenuActions{
		OnEditDraft: func(msg mail.Message) {
			m.SelectMessage(msg.ID)
			m.OpenDraftCompose(msg)
		},
		OnCancelSnooze: func(msg mail.Message) {
			m.UnsnoozeMessage(msg.ID)
		},
		OnReply: func(msg mail.Message) {
			m.SelectMessage(msg.ID)
			m.OpenReplyCompose("回复", "")
		},
		OnReplyAll: func(msg mail.Message) {
			m.SelectMessage(msg.ID)
			m.OpenReplyCompose("回复全部", "")
		},
		OnForward: func(msg mail.Message) {
			m.SelectMessage(msg.ID)
			m.OpenReplyCompose("转发", "")
		},
		OnToggleRead: func(msg mail.Message) {
			m.ToggleReadByID(msg)
		},
		OnToggleStar: func(msg mail.Message) {
			m.ToggleStarByID(msg)
		},
		OnAISummary: func(msg mail.Message) {
			m.SelectMessage(msg.ID)
			if !m.aiSummaryOpen.Peek() {
				m.ToggleAISummary()
			} else {
				m.RegenerateAISummary()
			}
		},
		OnContactHistory: func(msg mail.Message) {
			m.OpenContactHistory(msg.FromName, msg.FromEmail)
		},
		IsSenderAggregated: func(msg mail.Message) bool {
			return m.IsSenderAggregated(msg.FromName, msg.FromEmail)
		},
		OnToggleAggregateSender: func(msg mail.Message) {
			m.ToggleAggregateSender(msg)
		},
		OnCopySubject: func(msg mail.Message) {
			m.CopyToClipboard(msg.Subject, "邮件主题")
		},
		OnCopySender: func(msg mail.Message) {
			m.CopyToClipboard(msg.FromEmail, "发件人邮箱")
		},
		MovableFolders: func(acctID string) []mail.Folder {
			return m.MovableFoldersForAccount(acctID)
		},
		OnMoveToFolder: func(msg mail.Message, folder mail.Folder) {
			m.MoveMessagesToFolder(msg, folder)
		},
		OnAutoMoveSender: func(msg mail.Message) {
			m.OpenCreateAutoRuleFromMessage(msg, mail.RuleMatchSender)
		},
		OnAutoMoveSubject: func(msg mail.Message) {
			m.OpenCreateAutoRuleFromMessage(msg, mail.RuleMatchSubject)
		},
		OnCreateFolder: func(acctID string) {
			m.OpenCreateFolderDialog(acctID, nil)
		},
		OnArchive: func(msg mail.Message) {
			m.ArchiveMessages(msg)
		},
		OnMarkPromotion: func(msg mail.Message) {
			m.MarkMessagesPromotion(msg)
		},
		OnMarkSpam: func(msg mail.Message) {
			m.MarkMessagesSpam(msg)
		},
		RestoreLabel: func(msg mail.Message) string {
			return m.RestoreMenuLabel(msg)
		},
		OnRestore: func(msg mail.Message) {
			m.RestoreMessages(msg)
		},
		OnTrash: func(msg mail.Message) {
			m.DeleteMessages(msg)
		},
		OnPermanentDelete: func(msg mail.Message) {
			m.PermanentDeleteMessages(msg)
		},
	})
	renderAttachmentContextMenuOverlay(m.attachContextMenu, AttachmentContextMenuActions{
		OnOpen: func(msg mail.Message, att mail.Attachment) {
			m.OpenAttachment(msg, att)
		},
		OnRevealInFolder: func(msg mail.Message, att mail.Attachment) {
			m.RevealAttachmentInFolder(msg, att)
		},
		OnCopy: func(msg mail.Message, att mail.Attachment) {
			m.CopyAttachment(msg, att)
		},
		OnSaveAs: func(msg mail.Message, att mail.Attachment) {
			m.SaveAttachmentAs(msg, att)
		},
		OnSaveToDownloads: func(msg mail.Message, att mail.Attachment) {
			m.SaveAttachmentToDownloads(msg, att)
		},
	})
	renderUpdateFloatingCard(m)
	renderArcToastViewport(m)
}

// renderAdaptiveDialog 随主窗口动态缩放的大弹窗容器（四周仅保留精致边距，适配任意窗口尺寸与全屏模式）。
func renderAdaptiveDialog(open *myui.Signal[bool], padY, padX float32, fn func(panel myui.Element)) {
	myui.DialogBase(open, func(backdrop, panel myui.Element) {
		backdrop.Style(
			s.Padding(padY, padX),
			s.Background(s.RGBA(0, 0, 0, 0.42)),
			centerBoth,
		)
		if isSmartisanUI() {
			panel.Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MaxWidth(1860),
				s.MaxHeight(1120),
				s.Padding(0),
				smModalPanelAttr(true, 14),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(10)),
				s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(6)),
				myui.Animate(trDialog),
			)
		} else {
			panel.Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.MaxWidth(1860),
				s.MaxHeight(1120),
				s.Padding(0),
				s.Radius(16),
				s.Background(colCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 22, Blur: 58, Color: colModalShadow}),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(10)),
				s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(6)),
				myui.Animate(trDialog),
			)
		}
		fn(panel)
	})
}

// renderComposeDialog 随主窗口自适应的标准邮件撰写 / 回复 / 回复全部 / 转发弹窗：
// 简洁顶部栏（标题 + 存草稿 / 发送 / 关闭）+ 紧凑四行邮件头 + 常驻专业 Markdown 工具栏（内置附件入口）+ 通栏单一滚动正文区。
func renderComposeDialog(m *MailModel) {
	renderAdaptiveDialog(m.composeOpen, 64, 108, func(panel myui.Element) {
		smartisan := isSmartisanUI()
		hasQuote := myui.NewMemo(func() bool {
			return strings.TrimSpace(m.composeQuotedBody.Get()) != "" ||
				strings.TrimSpace(m.composeQuotedHTML.Get()) != ""
		})
		hasAttachments := myui.NewMemo(func() bool {
			return len(m.composeAttachments.Get()) > 0 || m.draftAttachmentStatus.Get() != ""
		})

		// 1. 简洁顶部栏（左：弹窗标题；右：存草稿 + 发送 + 关闭）
		titleIconCol := colAccentIndigo
		if smartisan {
			titleIconCol = smAccent
		}
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(46),
			s.Padding(0, 18),
			smChromeTopAttr(smartisan),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			// 左：弹窗标题
			myui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
				myui.Icon(icoFeather).Style(s.Width(14.5), s.Height(14.5), s.TextColor(titleIconCol))
				myui.Text(m.composeTitle).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
			})

			// 右：存草稿 + 发送 + 关闭
			myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				renderArcActionButton(ArcActionButtonSpec{
					State:        m.composeDraftState,
					Variant:      ArcBtnSecondary,
					Height:       31,
					PaddingX:     13,
					FontSize:     12.5,
					IconSize:     13.5,
					IdleIcon:     icoDraft,
					IdleLabel:    "存草稿",
					PendingLabel: "保存中…",
					SuccessLabel: "已保存",
					ErrorLabel:   "保存失败",
					Tooltip:      "保存到草稿箱",
					OnClick: func() {
						m.SendComposedEmail(true)
					},
				})

				renderArcActionButton(ArcActionButtonSpec{
					State:    m.composeSendState,
					Variant:  ArcBtnPrimary,
					Height:   31,
					PaddingX: 15,
					FontSize: 12.5,
					IconSize: 13.5,
					IdleIcon: icoSend,
					IdleLabelFn: func() string {
						if m.confirmSendPending.Get() {
							return "确认发送"
						}
						return "发送"
					},
					PendingLabel: "发送中…",
					SuccessLabel: "已发送",
					ErrorLabel:   "发送失败",
					Tooltip:      "发送邮件",
					OnClick: func() {
						m.SendComposedEmail(false)
					},
				})

				renderDialogCloseBtn(func() {
					m.confirmSendPending.Set(false)
					m.composeFromMenuOpen.Set(false)
					m.CloseComposeContactPicker()
					m.composeOpen.Set(false)
				})
			})
		})

		// 2. 紧凑邮件头（收件人 / 可折叠抄送 / 主题 / 发件人 + 签名，零冗余空隙）
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(2, 20, 0, 20),
			s.Background(uiCardBg()),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(uiBorderSubtleCol()),
		).Children(func() {
			renderComposeRecipientRow(m, "to", "收件人：", "输入姓名、邮箱或 @联系人", m.composeTo)
			myui.Show(m.composeCcExpanded, func() {
				myui.Column().Style(s.Width(s.Fill)).Children(func() {
					myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(uiBorderSubtleCol()))
					renderComposeRecipientRow(m, "cc", "抄送：", "输入抄送人邮箱", m.composeCc)
				})
			})
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(uiBorderSubtleCol()))
			renderComposeFieldRow("主题：", "输入邮件主题", m.composeSubject)
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(uiBorderSubtleCol()))

			// 第 4 行：发件人下拉选择 + 签名快捷开关（1:1 呼应 Apple Mail）
			myui.Row().Style(s.Width(s.Fill), s.Height(33), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Grow(1)).Children(func() {
					myui.Text("发件人：").Style(s.Width(52), s.NoShrink(true), s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
					fromHovered := myui.NewSignal(false)
					fromHighlighted := myui.NewMemo(func() bool {
						return fromHovered.Get() || m.composeFromMenuOpen.Get()
					})
					var fromTriggerSt s.Attr
					if smartisan {
						smFromOpen := smPressedAttr(true, 7, smBorderStrong, true)
						smFromBtn := smButtonAttr(true, 7, true)
						smFromPlain := s.Of(s.Radius(7), s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent))
						fromTriggerSt = s.Of(
							s.Height(26), s.Padding(0, 9), s.Align(s.Center), s.Gap(5),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if len(m.accounts.Get()) <= 1 {
									return smFromPlain
								}
								if m.composeFromMenuOpen.Get() {
									return smFromOpen
								}
								return smFromBtn
							}),
						)
					} else {
						fromTriggerSt = s.Of(
							s.Height(26), s.Padding(0, 8), s.Radius(999), s.Align(s.Center), s.Gap(5),
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if m.composeFromMenuOpen.Get() {
									return colExpandPillBg
								}
								if fromHovered.Get() {
									return colExpandTrackBg
								}
								return s.Transparent
							}),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color {
								if fromHighlighted.Get() {
									return colExpandPillBorder
								}
								return s.Transparent
							}),
							s.Shadow(func() s.BoxShadow {
								if fromHighlighted.Get() {
									return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
								}
								return s.BoxShadow{}
							}),
							s.Hover(s.Scale(1.015)),
							s.Pressed(s.Scale(0.95)),
							myui.Animate(trTactile),
						)
					}
					fromTrigger := myui.Row().Style(fromTriggerSt).OnHover(func(in bool) {
						fromHovered.Set(in)
					}).OnClick(func() {
						if len(m.accounts.Peek()) <= 1 {
							return
						}
						m.composeFromMenuOpen.Set(!m.composeFromMenuOpen.Peek())
					}).Children(func() {
						myui.Text(func() string {
							fromID := m.composeFromID.Get()
							accts := m.accounts.Get()
							for _, a := range accts {
								if a.ID == fromID {
									return a.Email
								}
							}
							if len(accts) > 0 {
								return accts[0].Email
							}
							return "未连接邮箱"
						}).Style(s.FontSize(13), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
						myui.Show(func() bool { return len(m.accounts.Get()) > 1 }, func() {
							myui.Icon(icoChevronDown).Style(
								s.Width(11.5), s.Height(11.5),
								s.TextColor(func() s.Color {
									if fromHighlighted.Get() {
										if smartisan && m.composeFromMenuOpen.Get() {
											return smAccent
										}
										if smartisan {
											return smText
										}
										return colTextPrimary
									}
									if smartisan {
										return smTextMuted
									}
									return colTextMuted
								}),
								s.Rotate(func() float32 {
									if m.composeFromMenuOpen.Get() {
										return 180
									}
									return 0
								}),
								myui.Animate(trTactile),
							)
						})
					})

					myui.Popover(fromTrigger, m.composeFromMenuOpen, func(panel myui.Element) {
						styleArcPopover(panel, 308)
						myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(a mail.AccountConfig) {
							acct := a
							dotColor := uiAccentCol()
							if strings.TrimSpace(acct.ColorHex) != "" {
								dotColor = s.Hex(acct.ColorHex)
							}
							tag := strings.TrimSpace(acct.Label)
							if tag == "" || strings.EqualFold(tag, acct.Email) {
								tag = ""
							}
							isSelected := myui.NewMemo(func() bool {
								fromID := m.composeFromID.Get()
								if fromID == "" {
									if accts := m.accounts.Get(); len(accts) > 0 {
										return accts[0].ID == acct.ID
									}
									return false
								}
								return fromID == acct.ID
							})
							selBg := colAccentSoft
							hovBg := colSubtleBg
							if smartisan {
								selBg = smCardSelected
								hovBg = smCardHover
							}
							myui.Row().Style(
								s.Width(s.Fill),
								s.Height(34),
								s.Padding(0, 8),
								s.Radius(7),
								s.Align(s.Center),
								s.Justify(s.SpaceBetween),
								s.Gap(8),
								s.Cursor(s.CursorPointer),
								s.Background(func() s.Color {
									if isSelected.Get() {
										return selBg
									}
									return s.Transparent
								}),
								s.Hover(s.Background(hovBg)),
								s.Pressed(s.Scale(0.98)),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.SelectComposeAccount(acct.ID)
							}).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
									if smartisan {
										renderStatusLed(dotColor, 7, false)
									} else {
										myui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotColor), s.NoShrink(true))
									}
									myui.Text(acct.Email).Style(
										s.FontSize(12.5),
										s.FontWeight(func() s.Weight {
											if isSelected.Get() {
												return s.Medium
											}
											return s.Regular
										}),
										s.TextColor(uiTextPrimaryCol()),
										s.SingleLine(true),
										s.MinWidth(0),
										s.Grow(1),
									)
									if tag != "" {
										if smartisan {
											myui.Row().Style(
												s.Padding(1, 6), s.NoShrink(true),
												smMiniTagAttr(true, smTextMuted, smCardElevated, 5),
											).Children(func() {
												myui.Text(tag).Style(s.FontSize(10.5), s.TextColor(smTextSec))
											})
										} else {
											myui.Text(tag).Style(
												s.Padding(1, 6),
												s.Radius(5),
												s.Background(colSubtleBg),
												s.FontSize(10.5),
												s.TextColor(colTextMuted),
												s.NoShrink(true),
											)
										}
									}
								})
								myui.Show(isSelected, func() {
									myui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.TextColor(uiAccentCol()), s.NoShrink(true))
								})
							})
						})
					})
				})

				hasAcctSig := myui.NewMemo(func() bool {
					fromID := m.composeFromID.Get()
					if fromID == "" {
						if accts := m.accounts.Get(); len(accts) > 0 {
							fromID = accts[0].ID
						}
					}
					_, ok := m.AccountSignatureGet(fromID)
					return ok
				})
				sigActive := myui.NewMemo(func() bool {
					return hasAcctSig.Get() && m.composeSigEnabled.Get()
				})

				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					myui.Text("签名：").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
					var sigBtnSt s.Attr
					if smartisan {
						smSigOn := smPressedAttr(true, 7, colAccentGreen.Alpha(0.45), true)
						smSigOff := smButtonAttr(true, 7, true)
						sigBtnSt = s.Of(
							s.Height(24), s.Padding(0, 10), s.Gap(6), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if sigActive.Get() {
									return smSigOn
								}
								return smSigOff
							}),
						)
					} else {
						sigBtnSt = s.Of(
							s.Height(23), s.Padding(0, 10), s.Radius(999), s.Gap(5), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if sigActive.Get() {
									return colAccentSoft
								}
								return colMetaCardBg
							}),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color {
								if sigActive.Get() {
									return colSelBorder
								}
								return colBorder
							}),
							s.Hover(
								s.Background(colExpandPillBg),
								s.BorderColor(colExpandPillBorder),
								s.Y(-0.5),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
							),
							s.Pressed(s.Scale(0.94), s.Y(0.5)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(sigBtnSt).Tooltip("切换当前邮件签名，未配置时可直达设置").OnClick(func() {
						m.ToggleComposeSignatureInline()
					}).Children(func() {
						myui.Show(sigActive, func() {
							if smartisan {
								renderStatusLed(colAccentGreen, 6, true)
							} else {
								myui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(colAccentGreen), s.NoShrink(true))
							}
						})
						myui.Text(func() string {
							if !hasAcctSig.Get() {
								return "未配置"
							}
							if m.composeSigEnabled.Get() {
								return "开启"
							}
							return "关闭"
						}).Style(
							s.FontSize(11.5),
							s.FontWeight(func() s.Weight {
								if sigActive.Get() {
									return s.Medium
								}
								return s.Regular
							}),
							s.TextColor(func() s.Color {
								if !hasAcctSig.Get() {
									if smartisan {
										return smTextMuted
									}
									return colTextMuted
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

		// 3. 默认常驻的专业 Markdown 格式与附件工具栏
		renderComposeMarkdownToolbar(m, hasQuote, hasAttachments)

		// 4. 已添加的本地附件胶囊栏
		myui.Show(hasAttachments, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(7, 20),
				s.Background(uiMetaBg()),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(uiBorderSubtleCol()),
				s.Gap(8),
				s.Wrap(true),
				s.Align(s.Center),
			).Children(func() {
				myui.Show(func() bool { return m.draftAttachmentStatus.Get() != "" }, func() {
					myui.Text(m.draftAttachmentStatus).Style(s.FontSize(12), s.TextColor(uiTextPrimaryCol()), s.Cursor(s.CursorPointer)).OnClick(m.retryDraftAttachments)
				})
				myui.Show(func() bool { return m.draftAttachmentStatus.Get() != draftLoading && len(m.draftMissing.Get()) > 0 }, func() {
					myui.For(m.draftMissing, func(item draftAttachment) int { return item.index }, func(item draftAttachment) {
						name := sanitizeAttachmentFilename(item.att.Filename)
						label := name
						if chars := []rune(name); len(chars) > 23 {
							label = string(chars[:12]) + "…" + string(chars[len(chars)-9:])
						}
						myui.Row().Style(s.Height(26), s.Padding(0, 9), s.Radius(7), s.Align(s.Center), s.Background(colDangerSoft), s.Cursor(s.CursorPointer)).Tooltip("仅从当前编辑内容中移除 " + name).OnClick(func() {
							m.removeFailedDraftAttachment(item)
						}).Children(func() {
							myui.Text("移除 "+label).Style(s.FontSize(12), s.TextColor(colAccentRed))
						})
					})
				})
				myui.For(m.composeAttachments, func(a mail.OutgoingAttachment) string { return a.Path }, func(att mail.OutgoingAttachment) {
					item := att
					var attPillSt s.Attr
					if smartisan {
						attPillSt = s.Of(
							s.Height(27), s.Padding(0, 9), s.Gap(6), s.Align(s.Center),
							smCardAttr(true, 7.5),
						)
					} else {
						attPillSt = s.Of(
							s.Height(26), s.Padding(0, 8), s.Radius(7), s.Gap(6), s.Align(s.Center),
							s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						)
					}
					myui.Row().Style(attPillSt).Children(func() {
						myui.Icon(icoPaperclip).Style(s.Width(12), s.Height(12), s.TextColor(uiTextMutedCol()))
						myui.Text(item.Filename).Style(s.FontSize(12), s.TextColor(uiTextPrimaryCol()))
						myui.Text(mail.FormatByteSize(item.Size)).Style(s.FontSize(11), s.TextColor(uiTextMutedCol()))
						rmHovered := myui.NewSignal(false)
						myui.Row().Style(
							s.Width(17), s.Height(17), s.Radius(999), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if rmHovered.Get() {
									return colDangerSoft
								}
								return s.Transparent
							}),
							s.Hover(s.Scale(1.1)),
							s.Pressed(s.Scale(0.9)),
							myui.Animate(trTactile),
						).OnHover(func(in bool) {
							rmHovered.Set(in)
						}).OnClick(func() {
							m.RemoveComposeAttachment(item.Path)
						}).Children(func() {
							myui.Icon(icoClose).Style(
								s.Width(10), s.Height(10),
								s.TextColor(func() s.Color {
									if rmHovered.Get() {
										return colAccentRed
									}
									if smartisan {
										return smTextMuted
									}
									return colTextMuted
								}),
							)
						})
					})
				})
			})
		})

		// 5. 通栏一体化滚动正文区（正文输入框 + 正文下方直接平铺原邮件内容，单一滚动条一滑到底）
		myui.ScrollView().Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Background(uiCardBg()),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.MinHeight(s.Fill),
				s.Padding(14, 22, 28, 22),
				s.Gap(12),
			).Children(func() {
				// 动态估算正文高度：无签名与原文时自动铺满剩余画布，有原文或签名时保持紧凑起步高度并随输入自然延展
				showSigBlock := myui.NewMemo(func() bool {
					return m.composeSigEnabled.Get() && strings.TrimSpace(m.composeSigText.Get()) != ""
				})
				isStandaloneBody := myui.NewMemo(func() bool {
					return !showSigBlock.Get() && !(hasQuote.Get() && m.composeIncludeQuote.Get())
				})
				useRichEditor := myui.NewMemo(func() bool {
					return m.composeEditorCapable || m.composeEditorView.Get() != nil
				})
				editorHeight := myui.NewMemo(func() float32 {
					h := m.composeEditorHeight.Get()
					if hasQuote.Get() && m.composeIncludeQuote.Get() {
						if h < 120 {
							h = 120
						}
					} else if showSigBlock.Get() {
						if h < 180 {
							h = 180
						}
					} else {
						if h < 300 {
							h = 300
						}
					}
					return h
				})
				bodyHeight := myui.NewMemo(func() float32 {
					txt := m.composeBody.Get()
					lines := 1
					for _, seg := range strings.Split(txt, "\n") {
						rlen := len([]rune(seg))
						lines += max(1, (rlen+52)/52)
					}
					h := float32(lines)*24 + 28
					if hasQuote.Get() && m.composeIncludeQuote.Get() {
						if h < 104 {
							h = 104
						}
					} else if showSigBlock.Get() {
						if h < 180 {
							h = 180
						}
					} else {
						if h < 340 {
							h = 340
						}
					}
					return h
				})

				myui.Show(useRichEditor, func() {
					myui.Box().Style(
						s.Width(s.Fill),
						s.MinHeight(func() s.Length { return s.Px(editorHeight.Get()) }),
						s.Grow(func() float32 {
							if isStandaloneBody.Get() {
								return 1
							}
							return 0
						}),
						s.Background(uiCardBg()),
					).Children(func() {
						myui.DynamicOn(m.composeEditorView.Get, func(wv *mygo.WebView) {
							if wv != nil {
								myui.WebView(wv).Style(s.Width(s.Fill), s.Height(s.Fill))
							}
						})
					})
				}, func() {
					myui.TextAreaBase(m.composeBody).
						Placeholder("撰写正文，输入 @ 可补全联系人…").
						OnSubmit(func() {
							m.SendComposedEmail(false)
						}).
						Style(
							s.Width(s.Fill),
							s.MinHeight(func() s.Length { return s.Px(bodyHeight.Get()) }),
							s.Grow(func() float32 {
								if isStandaloneBody.Get() {
									return 1
								}
								return 0
							}),
							s.Padding(2, 0),
							s.Background(s.Transparent),
							s.FontSize(14),
							s.LineHeight(1.7),
							s.TextColor(uiTextPrimaryCol()),
						)
				})

				// 正文 @联系人 自动补全候选条（富文本编辑器取光标前上下文，纯文本降级模式取正文尾部）
				bodyMentions := myui.NewMemoFunc(func() []ContactEntry {
					if useRichEditor.Get() {
						return m.SuggestBodyMentionContacts(m.composeMentionContext.Get())
					}
					return m.SuggestBodyMentionContacts(m.composeBody.Get())
				}, nil)
				hasBodyMentions := myui.NewMemo(func() bool {
					return len(bodyMentions.Get()) > 0
				})
				myui.Show(hasBodyMentions, func() {
					var mentionBarSt s.Attr
					if smartisan {
						mentionBarSt = s.Of(
							s.Width(s.Fill), s.Padding(7, 10),
							smWellAttr(true, 9),
							s.Gap(6), s.Wrap(true), s.Align(s.Center),
						)
					} else {
						mentionBarSt = s.Of(
							s.Width(s.Fill), s.Padding(7, 10), s.Radius(9),
							s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
							s.Gap(6), s.Wrap(true), s.Align(s.Center),
						)
					}
					myui.Row().Style(mentionBarSt).Children(func() {
						myui.Text("提及联系人").Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
						myui.For(bodyMentions, func(c ContactEntry) string {
							return c.Email + "|" + c.Name + "|" + c.Group + "|" + strconv.FormatBool(c.Starred)
						}, func(c ContactEntry) {
							entry := c
							avBg, avFg, avBorder := avatarColorsFor(entry.Email)
							var mentionPillSt s.Attr
							if smartisan {
								mentionPillSt = s.Of(
									s.Padding(4, 9), s.Gap(6), s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									smButtonAttr(true, 7.5, true),
								)
							} else {
								mentionPillSt = s.Of(
									s.Padding(3, 9), s.Radius(999), s.Gap(6), s.Align(s.Center),
									s.Cursor(s.CursorPointer),
									s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
									s.Hover(s.Background(colAccentSoft), s.BorderColor(colAccentBlue)),
									myui.Animate(trTactile),
								)
							}
							myui.Row().Style(mentionPillSt).OnClick(func() {
								m.ApplyBodyMention(entry)
							}).Children(func() {
								myui.Row().Style(
									s.Width(16), s.Height(16), s.Radius(8), centerBoth,
									s.Background(avBg), s.BorderWidth(1), s.BorderColor(avBorder),
								).Children(func() {
									myui.Text(mail.AvatarInitials(entry.Name, entry.Email)).Style(
										s.FontSize(9), s.FontWeight(s.Semibold), s.TextColor(avFg),
									)
								})
								if entry.Starred {
									myui.Icon(icoStarFilled).Style(s.Width(10.5), s.Height(10.5), s.TextColor(colAccentAmber))
								}
								myui.Text(entry.Name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
								if groups := mail.ParseContactGroups(entry.Group); len(groups) > 0 {
									myui.Row().Style(
										s.Height(16), s.Padding(0, 5), centerBoth,
										smMiniTagAttr(smartisan, colAccentBlue, colAccentSoft, 4),
									).Children(func() {
										myui.Text(groups[0]).Style(s.FontSize(9.5), s.FontWeight(s.Medium), s.TextColor(uiAccentCol()))
									})
								}
								myui.Text(entry.Email).Style(s.FontSize(11), s.TextColor(uiTextMutedCol()))
							})
						})
					})
				})

				// 独立签名块：以精致的 1px 水平分割线取代生硬的 "--"，保持正文编辑区纯净
				myui.Show(showSigBlock, func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(2, 0, 6, 0),
						s.Gap(10),
					).Children(func() {
						myui.Box().Style(
							s.Width(56),
							s.Height(1),
							s.Background(uiBorderCol()),
						)
						myui.Text(m.composeSigText).Selectable().Style(
							s.Width(s.Fill),
							s.FontSize(13),
							s.LineHeight(1.68),
							s.TextColor(uiTextSecondaryCol()),
						)
					})
				})

				// 附带原邮件内容：HTML 原文使用原生 WebView 完整保留表格与富排版，纯文本原文沿用简洁竖线引用
				showQuote := myui.NewMemo(func() bool {
					return hasQuote.Get() && m.composeIncludeQuote.Get()
				})
				hasQuotedHTML := myui.NewMemo(func() bool {
					return (m.composeQuoteCapable || m.composeQuoteView.Get() != nil) && strings.TrimSpace(m.composeQuotedHTML.Get()) != ""
				})
				hasQuotedMeta := myui.NewMemo(func() bool {
					return hasQuotedHTML.Get() && strings.TrimSpace(m.composeQuotedMeta.Get()) != ""
				})
				quoteAccent := colAccentIndigo
				if smartisan {
					quoteAccent = smAccent
				}
				myui.Show(showQuote, func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(8, 0, 4, 0),
						s.Gap(10),
					).Children(func() {
						myui.Row().Style(
							s.Width(s.Fill),
							s.Padding(0, 0, 0, 12),
							s.BorderWidth(0, 0, 0, 2),
							s.BorderColor(quoteAccent),
						).Children(func() {
							myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
								myui.Text(m.composeQuotedHeader).Style(
									s.Width(s.Fill),
									s.FontSize(12.5),
									s.FontWeight(s.Medium),
									s.TextColor(quoteAccent),
								)
								myui.Show(hasQuotedMeta, func() {
									var metaBoxSt s.Attr
									if smartisan {
										metaBoxSt = s.Of(s.Width(s.Fill), s.Padding(8, 12), smWellAttr(true, 8))
									} else {
										metaBoxSt = s.Of(
											s.Width(s.Fill),
											s.Padding(8, 12),
											s.Radius(8),
											s.Background(colSubtleBg),
											s.BorderWidth(1),
											s.BorderColor(colBorderSubtle),
										)
									}
									myui.Box().Style(metaBoxSt).Children(func() {
										myui.Text(m.composeQuotedMeta).Selectable().Style(
											s.Width(s.Fill),
											s.FontSize(12),
											s.LineHeight(1.6),
											s.TextColor(uiTextSecondaryCol()),
										)
									})
								})
								myui.Show(hasQuotedHTML, func() {
									myui.Box().Style(
										s.Width(s.Fill),
										s.Height(func() s.Length {
											h := m.composeQuoteHeight.Get()
											if h < 140 {
												h = 140
											}
											return s.Px(h)
										}),
										s.Radius(10),
										s.Overflow(s.Clip),
										s.Background(uiCardBg()),
									).Children(func() {
										myui.DynamicOn(m.composeQuoteView.Get, func(wv *mygo.WebView) {
											if wv != nil {
												myui.WebView(wv).Style(s.Width(s.Fill), s.Height(s.Fill))
											}
										})
									})
								}, func() {
									myui.Text(m.composeQuotedBody).Selectable().Style(
										s.Width(s.Fill),
										s.FontSize(13.5),
										s.LineHeight(1.72),
										s.TextColor(uiTextSecondaryCol()),
									)
								})
							})
						})
					})
				})
			})
		})
	})
}

// renderComposeMarkdownToolbar 渲染默认展开的专业分组式富文本格式与附件工具栏。
func renderComposeMarkdownToolbar(m *MailModel, hasQuote, hasAttachments *myui.Memo[bool]) {
	smartisan := isSmartisanUI()
	type mdToolItem struct {
		icon    *myui.SVG
		cmd     string
		snippet string
		tip     string
	}
	groups := [][]mdToolItem{
		{
			{icoMdHeading, "h2", "\n## 标题\n", "标题"},
			{icoMdBold, "bold", "**加粗文字**", "加粗"},
			{icoMdItalic, "italic", "*斜体文字*", "斜体"},
			{icoMdStrikethrough, "strike", "~~删除线文字~~", "删除线"},
			{icoCode, "code", "`代码`", "行内代码"},
		},
		{
			{icoMdList, "ul", "\n- 列表项\n", "无序列表"},
			{icoMdListOrdered, "ol", "\n1. 列表项\n", "有序列表"},
			{icoMdListTodo, "todo", "\n- [ ] 待办事项\n", "任务列表"},
			{icoMdQuote, "quote", "\n> 引用内容\n", "引用"},
		},
		{
			{icoMdCodeBlock, "codeblock", "\n```\n代码内容\n```\n", "代码块"},
			{icoMdLink, "link", "[链接文字](https://)", "链接"},
			{icoMdTable, "table", "\n| 列 1 | 列 2 | 列 3 |\n| --- | --- | --- |\n|  |  |  |\n", "插入表格"},
			{icoMdDivider, "hr", "\n---\n", "分割线"},
			{icoMdClearFormat, "clear", "", "清除格式"},
		},
	}

	renderSep := func() {
		myui.Box().Style(
			s.Width(1),
			s.Height(14),
			s.Margin(0, 5),
			s.Background(colBorderStrong),
			s.NoShrink(true),
		)
	}

	barGap := float32(2)
	if smartisan {
		barGap = 7
	}
	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(5, 16),
		smChromeTopAttr(smartisan),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(8),
	).Children(func() {
		// 左：分组式 Markdown 图标工具条 + 添加附件
		myui.Row().Style(s.Align(s.Center), s.Gap(barGap), s.Wrap(true), s.MinWidth(0), s.Grow(1)).Children(func() {
			if smartisan {
				toolBtnSt := s.Of(
					s.Width(26),
					s.Height(24),
					centerBoth,
					s.Cursor(s.CursorPointer),
					smButtonAttr(true, 5.5, true),
				)
				for _, grp := range groups {
					myui.Row().Style(
						s.Padding(2),
						s.Gap(2),
						s.Align(s.Center),
						smWellAttr(true, 7.5),
					).Children(func() {
						for _, item := range grp {
							tool := item
							myui.Row().Style(toolBtnSt).Tooltip(tool.tip).OnClick(func() {
								m.ExecComposeFormat(tool.cmd, tool.snippet)
							}).Children(func() {
								myui.Icon(tool.icon).Style(s.Width(14), s.Height(14), s.TextColor(smTextSec))
							})
						}
					})
				}
			} else {
				for gi, grp := range groups {
					if gi > 0 {
						renderSep()
					}
					for _, item := range grp {
						tool := item
						myui.Row().Style(
							s.Width(28),
							s.Height(26),
							s.Radius(999),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.BorderWidth(1),
							s.BorderColor(s.Transparent),
							s.Hover(
								s.Background(colExpandPillBg),
								s.BorderColor(colExpandPillBorder),
								s.Scale(1.06),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
							),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						).Tooltip(tool.tip).OnClick(func() {
							m.ExecComposeFormat(tool.cmd, tool.snippet)
						}).Children(func() {
							myui.Icon(tool.icon).Style(s.Width(14.5), s.Height(14.5), s.TextColor(colTextSecondary))
						})
					}
				}
				renderSep()
			}

			// 添加附件按钮（内置于工具栏中，有附件时展示圆角计数徽标）
			var attBtnSt s.Attr
			if smartisan {
				smAttOn := smPressedAttr(true, 7, smBorderStrong, true)
				smAttOff := smButtonAttr(true, 7, true)
				attBtnSt = s.Of(
					s.Height(28),
					s.Padding(0, 10),
					s.Gap(5),
					s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						if hasAttachments.Get() {
							return smAttOn
						}
						return smAttOff
					}),
				)
			} else {
				attBtnSt = s.Of(
					s.Height(26),
					s.Padding(0, 9),
					s.Radius(999),
					s.Gap(5),
					s.Align(s.Center),
					s.Cursor(s.CursorPointer),
					s.Background(func() s.Color {
						if hasAttachments.Get() {
							return colAccentSoft
						}
						return s.Transparent
					}),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						if hasAttachments.Get() {
							return colSelBorder
						}
						return s.Transparent
					}),
					s.Hover(
						s.Background(colExpandPillBg),
						s.BorderColor(colExpandPillBorder),
						s.Y(-0.5),
						s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
					),
					s.Pressed(s.Scale(0.94), s.Y(0.5)),
					myui.Animate(trTactile),
				)
			}
			myui.Row().Style(attBtnSt).OnClick(func() {
				m.PickComposeAttachments()
			}).Children(func() {
				myui.Icon(icoPaperclip).Style(
					s.Width(14),
					s.Height(14),
					s.TextColor(func() s.Color {
						if hasAttachments.Get() {
							if smartisan {
								return smAccent
							}
							return colTextPrimary
						}
						if smartisan {
							return smTextSec
						}
						return colTextSecondary
					}),
				)
				myui.Text("附件").Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.TextColor(func() s.Color {
						if hasAttachments.Get() {
							if smartisan {
								return smAccent
							}
							return colTextPrimary
						}
						if smartisan {
							return smTextSec
						}
						return colTextSecondary
					}),
				)
				myui.Show(hasAttachments, func() {
					badgeAttr, badgeFg := smCounterBadgeAttr(smartisan, true)
					myui.Row().Style(
						s.Height(16),
						s.MinWidth(16),
						s.Padding(0, 4),
						centerBoth,
						badgeAttr,
					).Children(func() {
						myui.Text(func() string {
							return strconv.Itoa(len(m.composeAttachments.Get()))
						}).Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(badgeFg))
					})
				})
			})
		})

		// 右：回复/转发存在原邮件时的「附带原文」切换开关
		myui.Show(hasQuote, func() {
			var quoteBtnSt s.Attr
			if smartisan {
				smQuoteOn := smPressedAttr(true, 7, smBorderStrong, true)
				smQuoteOff := smButtonAttr(true, 7, true)
				quoteBtnSt = s.Of(
					s.Height(26),
					s.Padding(0, 10),
					s.Gap(5),
					centerBoth,
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						if m.composeIncludeQuote.Get() {
							return smQuoteOn
						}
						return smQuoteOff
					}),
				)
			} else {
				quoteBtnSt = s.Of(
					s.Height(24),
					s.Padding(0, 10),
					s.Radius(999),
					s.Gap(5),
					centerBoth,
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Background(func() s.Color {
						if m.composeIncludeQuote.Get() {
							return colAccentSoft
						}
						return colCardBg
					}),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						if m.composeIncludeQuote.Get() {
							return colSelBorder
						}
						return colBorder
					}),
					s.Hover(
						s.Background(colExpandPillBg),
						s.BorderColor(colExpandPillBorder),
						s.Y(-0.5),
						s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
					),
					s.Pressed(s.Scale(0.94), s.Y(0.5)),
					myui.Animate(trTactile),
				)
			}
			myui.Row().Style(quoteBtnSt).OnClick(func() {
				m.composeIncludeQuote.Set(!m.composeIncludeQuote.Peek())
			}).Children(func() {
				if smartisan {
					myui.Show(m.composeIncludeQuote, func() {
						renderStatusLed(smAccent, 5.5, true)
					})
				}
				myui.Text(func() string {
					if m.composeIncludeQuote.Get() {
						return "已附带原文"
					}
					return "附带原文"
				}).Style(
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.TextColor(func() s.Color {
						if m.composeIncludeQuote.Get() {
							if smartisan {
								return smAccent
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
		})
	})
}

func renderComposeFieldRow(label, placeholder string, sig *myui.Signal[string]) {
	myui.Row().Style(s.Width(s.Fill), s.Height(33), s.Align(s.Center), s.Gap(10)).Children(func() {
		myui.Text(label).Style(s.Width(52), s.NoShrink(true), s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
		myui.TextInputBase(sig).
			Placeholder(placeholder).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13),
				s.TextColor(uiTextPrimaryCol()),
				s.Background(s.Transparent),
			)
	})
}

// renderComposeRecipientRow 带实时高频联系人自动补全与联系人多选入口的收件人 / 抄送输入行。
func renderComposeRecipientRow(m *MailModel, target, label, placeholder string, sig *myui.Signal[string]) {
	smartisan := isSmartisanUI()
	suggestions := myui.NewMemoFunc(func() []ContactEntry {
		return m.SuggestRecipientContacts(sig.Get())
	}, nil)
	hasSug := myui.NewMemo(func() bool {
		return len(suggestions.Get()) > 0
	})
	pickTip := "从已保存联系人选择收件人"
	if target == "cc" {
		pickTip = "从已保存联系人选择抄送人"
	}

	var ccBtnSt s.Attr
	var addBtnSt s.Attr
	if smartisan {
		smBtn := smButtonAttr(true, 6.5, true)
		smPressed := smPressedAttr(true, 6.5, smAccent, true)
		ccBtnSt = s.Of(
			s.Height(22), s.Padding(0, 8), s.Align(s.Center), s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if m.composeCcExpanded.Get() {
					return smPressed
				}
				return smBtn
			}),
		)
		addBtnSt = s.Of(
			s.Width(22), s.Height(22), centerBoth, s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			smBtn,
		)
	} else {
		ccBtnSt = s.Of(
			s.Height(22), s.Padding(0, 8), s.Radius(6), s.Align(s.Center), s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if m.composeCcExpanded.Get() {
					return colAccentSoft
				}
				return colSubtleBg
			}),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color {
				if m.composeCcExpanded.Get() {
					return colAccentBlue
				}
				return colBorder
			}),
			s.Hover(s.Background(colAccentSoft), s.BorderColor(colAccentBlue)),
			s.Pressed(s.Scale(0.95)),
			myui.Animate(trTactile),
		)
		addBtnSt = s.Of(
			s.Width(22), s.Height(22), s.Radius(6), centerBoth, s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Background(colSubtleBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Hover(s.Background(colAccentSoft), s.BorderColor(colAccentBlue)),
			s.Pressed(s.Scale(0.93)),
			myui.Animate(trTactile),
		)
	}

	myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Height(33), s.Align(s.Center), s.Gap(10)).Children(func() {
			myui.Text(label).Style(s.Width(52), s.NoShrink(true), s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
			myui.TextInputBase(sig).
				Placeholder(placeholder).
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(13),
					s.TextColor(uiTextPrimaryCol()),
					s.Background(s.Transparent),
				)
			myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				if target == "to" {
					myui.Row().Style(ccBtnSt).Tooltip(func() string {
						if m.composeCcExpanded.Get() {
							return "收起抄送栏（抄送为空时可收起）"
						}
						return "展开抄送栏"
					}).OnClick(func() {
						m.ToggleComposeCcExpanded()
					}).Children(func() {
						myui.Text("抄送").Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.TextColor(func() s.Color {
								if m.composeCcExpanded.Get() {
									return uiAccentCol()
								}
								return uiTextSecondaryCol()
							}),
						)
					})
				}
				myui.Row().Style(addBtnSt).Tooltip(pickTip).OnClick(func() {
					m.OpenComposeContactPicker(target)
				}).Children(func() {
					myui.Icon(icoPlus).Style(s.Width(12), s.Height(12), s.TextColor(uiTextSecondaryCol()))
				})
			})
		})
		myui.Show(hasSug, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(4, 0, 4, 62),
				s.Gap(6),
				s.Wrap(true),
			).Children(func() {
				myui.For(suggestions, func(c ContactEntry) string {
					return c.Email + "|" + c.Name + "|" + c.Group + "|" + strconv.FormatBool(c.Starred)
				}, func(c ContactEntry) {
					entry := c
					avBg, avFg, avBorder := avatarColorsFor(entry.Email)
					var sugSt s.Attr
					if smartisan {
						sugSt = s.Of(
							s.Padding(4, 10),
							s.Gap(6),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 8, true),
						)
					} else {
						sugSt = s.Of(
							s.Padding(4, 10),
							s.Radius(8),
							s.Gap(6),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.Background(colMetaCardBg),
							s.BorderWidth(1),
							s.BorderColor(colBorder),
							s.Hover(s.Background(colAccentSoft), s.BorderColor(colAccentBlue)),
							s.Pressed(s.Scale(0.97)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(sugSt).OnClick(func() {
						m.ApplyRecipientSuggestion(sig, entry)
					}).Children(func() {
						myui.Row().Style(
							s.Width(18), s.Height(18), s.Radius(9), centerBoth,
							s.Background(avBg),
							s.BorderWidth(1),
							s.BorderColor(avBorder),
						).Children(func() {
							myui.Text(mail.AvatarInitials(entry.Name, entry.Email)).Style(
								s.FontSize(9.5), s.FontWeight(s.Semibold), s.TextColor(avFg),
							)
						})
						if entry.Starred {
							myui.Icon(icoStarFilled).Style(s.Width(11), s.Height(11), s.TextColor(colAccentAmber))
						}
						myui.Text(entry.Name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
						if groups := mail.ParseContactGroups(entry.Group); len(groups) > 0 {
							myui.Row().Style(
								s.Height(17), s.Padding(0, 6), centerBoth,
								smMiniTagAttr(smartisan, colAccentBlue, colAccentSoft, 4),
							).Children(func() {
								myui.Text(groups[0]).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(uiAccentCol()))
							})
						}
						myui.Text(entry.Email).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
					})
				})
			})
		})
	})
}

// renderComposeContactPickerDialog 渲染写信收件人/抄送栏的「选择联系人」多选弹窗（支持搜索、星标优先、多选去重加入）。
func renderComposeContactPickerDialog(m *MailModel) {
	myui.DialogBase(m.composeContactPickerOpen, func(backdrop, panel myui.Element) {
		smartisan := isSmartisanUI()
		backdrop.Style(
			s.Padding(48, 36),
			s.Background(s.RGBA(0, 0, 0, 0.36)),
			centerBoth,
		)
		if smartisan {
			panel.Style(
				s.Width(500),
				s.Height(520),
				s.MaxWidth(560),
				s.MaxHeight(600),
				s.Padding(0),
				smModalPanelAttr(true, 14),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(8)),
				s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(4)),
				myui.Animate(trDialog),
			)
		} else {
			panel.Style(
				s.Width(500),
				s.Height(520),
				s.MaxWidth(560),
				s.MaxHeight(600),
				s.Padding(0),
				s.Radius(14),
				s.Background(colCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colModalShadow}),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(8)),
				s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(4)),
				myui.Animate(trDialog),
			)
		}

		candidates := myui.NewMemoFunc(m.ComposeContactPickerCandidates, nil)
		existingSet := myui.NewMemoFunc(m.ComposeContactPickerExistingSet, nil)
		hasCandidates := myui.NewMemo(func() bool { return len(candidates.Get()) > 0 })
		hasQuery := myui.NewMemo(func() bool { return strings.TrimSpace(m.composeContactPickerQuery.Get()) != "" })
		selectedCount := myui.NewMemo(func() int { return len(m.composeContactPickerSelected.Get()) })

		myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 1. 顶部标题栏
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(46),
				s.Padding(0, 16),
				smChromeTopAttr(smartisan),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(10),
			).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Icon(icoContacts).Style(s.Width(15), s.Height(15), s.TextColor(uiAccentCol()))
					myui.Text(func() string {
						if m.composeContactPickerTarget.Get() == "cc" {
							return "选择抄送人"
						}
						return "选择收件人"
					}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
				})
				renderDialogCloseBtn(func() {
					m.CloseComposeContactPicker()
				})
			})

			// 2. 搜索框区域
			var searchWrapSt s.Attr
			if smartisan {
				searchWrapSt = s.Of(s.Width(s.Fill), s.Height(34), s.Padding(0, 10), s.Align(s.Center), s.Gap(8), smWellAttr(true, 9))
			} else {
				searchWrapSt = s.Of(
					s.Width(s.Fill), s.Height(34), s.Padding(0, 10), s.Radius(9),
					s.Align(s.Center), s.Gap(8),
					s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorder),
				)
			}
			myui.Box().Style(
				s.Width(s.Fill),
				s.Padding(10, 16),
				s.Background(uiCardBg()),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(uiBorderSubtleCol()),
			).Children(func() {
				myui.Row().Style(searchWrapSt).Children(func() {
					myui.Icon(icoSearch).Style(s.Width(13.5), s.Height(13.5), s.NoShrink(true), s.TextColor(uiTextMutedCol()))
					myui.TextInputBase(m.composeContactPickerQuery).
						Placeholder("按姓名、邮箱或分组搜索联系人…").
						Style(
							s.Grow(1), s.MinWidth(0), s.FontSize(13),
							s.TextColor(uiTextPrimaryCol()), s.Background(s.Transparent),
						)
					myui.Show(hasQuery, func() {
						myui.Row().Style(
							s.Width(20), s.Height(20), s.Radius(10), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(colSubtleBg)),
						).Tooltip("清空搜索").OnClick(func() {
							m.composeContactPickerQuery.Set("")
						}).Children(func() {
							myui.Icon(icoClose).Style(s.Width(10.5), s.Height(10.5), s.TextColor(uiTextMutedCol()))
						})
					})
				})
			})

			// 3. 联系人多选滚动列表
			myui.ScrollView().Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
				s.Background(uiCardBg()),
			).Children(func() {
				myui.Show(hasCandidates, func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(3)).Children(func() {
						myui.For(candidates, func(c ContactEntry) string {
							return c.Email + "|" + c.Name + "|" + c.Group + "|" + strconv.FormatBool(c.Starred)
						}, func(c ContactEntry) {
							entry := c
							emailKey := strings.ToLower(strings.TrimSpace(extractEmailAddr(entry.Email)))
							avBg, avFg, avBorder := avatarColorsFor(entry.Email)
							isExisting := myui.NewMemo(func() bool {
								return existingSet.Get()[emailKey]
							})
							isSelected := myui.NewMemo(func() bool {
								return m.composeContactPickerSelected.Get()[emailKey]
							})
							rowHovered := myui.NewSignal(false)
							rowHoverBg := colSubtleBg
							rowSelBg := colAccentSoft
							if smartisan {
								rowHoverBg = smCardHover
								rowSelBg = smCardSelected
							}
							myui.Row().Style(
								s.Width(s.Fill),
								s.Padding(8, 10),
								s.Radius(9),
								s.Align(s.Center),
								s.Gap(10),
								s.Cursor(func() s.CursorShape {
									if isExisting.Get() {
										return s.CursorDefault
									}
									return s.CursorPointer
								}),
								s.Background(func() s.Color {
									if isSelected.Get() {
										return rowSelBg
									}
									if !isExisting.Get() && rowHovered.Get() {
										return rowHoverBg
									}
									return s.Transparent
								}),
								myui.Animate(trTactile),
							).OnHover(func(in bool) {
								rowHovered.Set(in)
							}).OnClick(func() {
								if isExisting.Peek() {
									return
								}
								m.ToggleComposeContactPickerEmail(entry.Email)
							}).Children(func() {
								// 复选框
								myui.Row().Style(
									s.Width(17), s.Height(17), s.Radius(5), centerBoth, s.NoShrink(true),
									s.Background(func() s.Color {
										if isSelected.Get() {
											return uiAccentCol()
										}
										if isExisting.Get() {
											return colSubtleBg
										}
										return s.Transparent
									}),
									s.BorderWidth(1.5),
									s.BorderColor(func() s.Color {
										if isSelected.Get() {
											return uiAccentCol()
										}
										return uiBorderCol()
									}),
								).Children(func() {
									myui.Show(func() bool { return isSelected.Get() || isExisting.Get() }, func() {
										myui.Icon(icoCheck).Style(
											s.Width(11), s.Height(11),
											s.TextColor(func() s.Color {
												if isSelected.Get() {
													return s.Hex("#FFFFFF")
												}
												return uiTextMutedCol()
											}),
										)
									})
								})

								// 头像
								myui.Row().Style(
									s.Width(28), s.Height(28), s.Radius(14), centerBoth, s.NoShrink(true),
									s.Background(avBg), s.BorderWidth(1), s.BorderColor(avBorder),
								).Children(func() {
									myui.Text(mail.AvatarInitials(entry.Name, entry.Email)).Style(
										s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(avFg),
									)
								})

								// 姓名 + 分组 + 邮箱
								myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									myui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
										if entry.Starred {
											myui.Icon(icoStarFilled).Style(s.Width(11.5), s.Height(11.5), s.NoShrink(true), s.TextColor(colAccentAmber))
										}
										myui.Text(entry.Name).Style(
											s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()),
											s.SingleLine(true),
										)
										if groups := mail.ParseContactGroups(entry.Group); len(groups) > 0 {
											myui.Row().Style(
												s.Height(17), s.Padding(0, 6), centerBoth, s.NoShrink(true),
												smMiniTagAttr(smartisan, colAccentBlue, colAccentSoft, 4),
											).Children(func() {
												myui.Text(groups[0]).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(uiAccentCol()))
											})
										}
									})
									myui.Text(entry.Email).Style(
										s.FontSize(11.5), s.TextColor(uiTextMutedCol()), s.SingleLine(true),
									)
								})

								// 已存在目标栏的提示标签
								myui.Show(isExisting, func() {
									myui.Row().Style(
										s.Height(20), s.Padding(0, 7), s.Radius(6), centerBoth, s.NoShrink(true),
										s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorder),
									).Children(func() {
										myui.Text("已添加").Style(s.FontSize(10.5), s.TextColor(uiTextMutedCol()))
									})
								})
							})
						})
					})
				}, func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(56, 24), centerBoth, s.Gap(8)).Children(func() {
						myui.Icon(icoContacts).Style(s.Width(28), s.Height(28), s.TextColor(uiTextMutedCol()))
						myui.Text(func() string {
							if hasQuery.Get() {
								return "未找到匹配的联系人"
							}
							return "暂无已保存的联系人"
						}).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
						myui.Text("可在左侧边栏「联系人」中添加常用联系人，或直接在输入框键入邮箱").Style(
							s.FontSize(12), s.TextColor(uiTextMutedCol()),
						)
					})
				})
			})

			// 4. 底部操作栏
			var cancelSt s.Attr
			var confirmSt s.Attr
			if smartisan {
				cancelSt = s.Of(s.Height(30), s.Padding(0, 14), centerBoth, s.Cursor(s.CursorPointer), smButtonAttr(true, 8, true))
				confirmSt = s.Of(s.Height(30), s.Padding(0, 16), centerBoth, s.Cursor(s.CursorPointer), smPrimaryButtonAttr(true, "accent", 8, true))
			} else {
				cancelSt = s.Of(
					s.Height(30), s.Padding(0, 14), s.Radius(8), centerBoth, s.Cursor(s.CursorPointer),
					s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorder),
					s.Hover(s.Background(colMetaCardBg)), s.Pressed(s.Scale(0.97)), myui.Animate(trTactile),
				)
				confirmSt = s.Of(
					s.Height(30), s.Padding(0, 16), s.Radius(8), centerBoth, s.Cursor(s.CursorPointer),
					s.Background(colAccentBlue), s.Hover(s.Opacity(0.92)), s.Pressed(s.Scale(0.97)), myui.Animate(trTactile),
				)
			}
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(52),
				s.Padding(0, 16),
				s.Background(uiCardBg()),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(uiBorderSubtleCol()),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(10),
			).Children(func() {
				myui.Text(func() string {
					n := selectedCount.Get()
					if n > 0 {
						return fmt.Sprintf("已选 %d 位联系人", n)
					}
					return "点击联系人可多选"
				}).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))

				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Row().Style(cancelSt).OnClick(func() {
						m.CloseComposeContactPicker()
					}).Children(func() {
						myui.Text("取消").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					})
					myui.Row().Style(confirmSt).OnClick(func() {
						m.ConfirmComposeContactPicker()
					}).Children(func() {
						myui.Text(func() string {
							n := selectedCount.Get()
							if n > 0 {
								return fmt.Sprintf("确认添加 (%d)", n)
							}
							return "确认添加"
						}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
					})
				})
			})
		})
	})
}

// renderContactHistoryDialog 点击发件人 / 收件人 / 抄送人弹出的自适应大尺寸「往来邮件」窗口。
func renderContactHistoryDialog(m *MailModel) {
	renderAdaptiveDialog(m.contactDialogOpen, 68, 120, func(panel myui.Element) {
		smartisan := isSmartisanUI()

		myui.Watch(m.contactDialogSearch.Get, func(next, prev string) {
			if next == prev {
				return
			}
			m.ScheduleContactLocalSearch()
		})

		history := myui.NewMemoFunc(func() []mail.Message {
			all := m.MessagesWithContact(m.contactDialogEmail.Get())
			q := strings.ToLower(strings.TrimSpace(m.contactDialogSearch.Get()))
			if q == "" {
				return all
			}
			ftsQ := m.contactSearchQuery.Get()
			ftsHits := m.contactSearchHits.Get()
			filtered := make([]mail.Message, 0, len(all))
			for _, msg := range all {
				if (ftsQ == q && ftsHits[msg.ID]) ||
					mail.MessageMatchesSearchField(msg, q, mail.SearchFieldAll) {
					filtered = append(filtered, msg)
				}
			}
			return filtered
		}, nil)

		isMultiSel := myui.NewMemo(func() bool {
			return m.contactDialogMultiSelect.Get() || len(m.contactDialogSelectedIDs.Get()) > 0
		})
		selectedCount := myui.NewMemo(func() int {
			sel := m.contactDialogSelectedIDs.Get()
			if len(sel) == 0 {
				return 0
			}
			n := 0
			for _, item := range history.Get() {
				if sel[item.ID] {
					n++
				}
			}
			return n
		})
		allHistoryChecked := myui.NewMemo(func() bool {
			list := history.Get()
			if len(list) == 0 {
				return false
			}
			return selectedCount.Get() == len(list)
		})
		hasSelection := myui.NewMemo(func() bool { return selectedCount.Get() > 0 })
		showMultiSelectBtn := myui.NewMemo(func() bool {
			return isMultiSel.Get() || len(history.Get()) > 0
		})

		// 顶部联系人信息栏
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(16, 22),
			smChromeTopAttr(smartisan),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(12), s.MinWidth(0), s.Grow(1)).Children(func() {
				myui.Row().Style(
					s.Width(40), s.Height(40), s.Radius(20), centerBoth, s.NoShrink(true),
					s.Background(func() s.Color {
						bg, _, _ := avatarColorsFor(m.contactDialogEmail.Get())
						return bg
					}),
					s.BorderWidth(1),
					s.BorderColor(func() s.Color {
						_, _, bd := avatarColorsFor(m.contactDialogEmail.Get())
						return bd
					}),
				).Children(func() {
					myui.Text(func() string {
						return mail.AvatarInitials(m.contactDialogName.Get(), m.contactDialogEmail.Get())
					}).Style(
						s.FontSize(15),
						s.FontWeight(s.Semibold),
						s.TextColor(func() s.Color {
							_, fg, _ := avatarColorsFor(m.contactDialogEmail.Get())
							return fg
						}),
					)
				})
				myui.Column().Style(s.Gap(2), s.MinWidth(0)).Children(func() {
					myui.Text(m.contactDialogName).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
					myui.Text(m.contactDialogEmail).Style(s.FontSize(12.5), s.TextColor(uiTextMutedCol()), s.SingleLine(true))
				})
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
				myui.Show(showMultiSelectBtn, func() {
					multiBtnRadius := float32(999)
					if smartisan {
						multiBtnRadius = 7.5
					}
					myui.Row().Label("多选往来邮件").Style(
						secondaryBtnAttr(),
						s.Height(30),
						s.Padding(0, 11),
						s.Radius(multiBtnRadius),
						centerBoth,
						s.Gap(6),
						s.Background(func() s.Color {
							if isMultiSel.Get() {
								if smartisan {
									return smAccentSoft
								}
								return colAccentSoft
							}
							if smartisan {
								return smCardElevated
							}
							return colArcSecondaryBg
						}),
						s.BorderColor(func() s.Color {
							if isMultiSel.Get() {
								if smartisan {
									return smBorderStrong
								}
								return colSelBorder
							}
							if smartisan {
								return smBorder
							}
							return colBorder
						}),
					).Tooltip("多选管理往来邮件（可批量移至废纸篓或彻底删除）").OnClick(func() {
						m.ToggleContactDialogMultiSelect()
					}).Children(func() {
						myui.Icon(icoListChecks).Style(s.Width(13), s.Height(13), s.TextColor(func() s.Color {
							if isMultiSel.Get() {
								if smartisan {
									return smAccent
								}
								return colTextPrimary
							}
							return uiTextSecondaryCol()
						}))
						myui.Text(func() string {
							if isMultiSel.Get() {
								return "完成多选"
							}
							return "多选"
						}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.NoShrink(true))
					})
				})

				renderComposeButton(false, func() {
					email := m.contactDialogEmail.Peek()
					m.CloseContactHistoryDialog()
					m.OpenCompose(email, "", "")
				})

				renderDialogCloseBtn(func() {
					m.CloseContactHistoryDialog()
				})
			})
		})

		// 往来邮件实时搜索栏
		var searchWrapBg s.Attr
		var searchBoxSt s.Attr
		if smartisan {
			searchWrapBg = smCanvasAttr(true)
			searchBoxSt = s.Of(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Align(s.Center),
				s.Gap(8),
				smInputAttr(true, 8),
			)
		} else {
			searchWrapBg = s.Background(s.Transparent)
			searchBoxSt = s.Of(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(9),
				s.Align(s.Center),
				s.Gap(8),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
			)
		}
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(10, 16, 6, 16),
			s.Align(s.Center),
			searchWrapBg,
		).Children(func() {
			myui.Row().Style(searchBoxSt).Children(func() {
				myui.Icon(icoSearch).Style(s.Width(13.5), s.Height(13.5), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
				myui.TextInputBase(m.contactDialogSearch).
					Placeholder("搜索往来邮件").
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.TextColor(uiTextPrimaryCol()),
						s.Background(s.Transparent),
					)
				myui.Show(func() bool { return strings.TrimSpace(m.contactDialogSearch.Get()) != "" }, func() {
					myui.Row().Style(
						s.Width(20), s.Height(20), s.Radius(5), centerBoth, s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(uiRowHoverBg())), myui.Animate(trTactile),
					).OnClick(func() {
						m.contactDialogSearch.Set("")
					}).Children(func() {
						myui.Icon(icoClose).Style(s.Width(12), s.Height(12), s.TextColor(uiTextMutedCol()))
					})
				})
			})
		})

		// 往来邮件多选批量操作条（点击「多选」或按 Cmd/Shift 多选时展开，支持移至废纸篓与二次确认彻底删除）
		myui.Show(isMultiSel, func() {
			var batchBarAttr s.Attr
			pillRadius := float32(999)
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
				pillRadius = 6.5
			} else {
				batchBarAttr = s.Of(
					s.Radius(9),
					s.Background(colAccentSoft),
					s.BorderWidth(1),
					s.BorderColor(colSelBorder),
				)
			}
			confirmingPerm := myui.NewMemo(func() bool {
				return m.contactDialogConfirmPerm.Get() && selectedCount.Get() > 0
			})
			notConfirmingPerm := myui.NewMemo(func() bool { return !confirmingPerm.Get() })

			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(2, 16, 6, 16),
				searchWrapBg,
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(36),
					s.Padding(0, 12),
					batchBarAttr,
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
						myui.Text(func() string {
							n := selectedCount.Get()
							if n == 0 {
								return "请选择往来邮件"
							}
							return "已选 " + strconv.Itoa(n) + " 封"
						}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(uiTextPrimaryCol()), s.NoShrink(true))

						myui.Row().Label("全选往来邮件").Style(
							secondaryBtnAttr(),
							s.Height(24),
							s.Padding(0, 10),
							s.Radius(pillRadius),
							centerBoth,
						).OnClick(func() {
							m.ToggleContactDialogSelectAll(history.Peek())
						}).Children(func() {
							selAllFg := colTextSecondary
							if smartisan {
								selAllFg = smText
							}
							myui.Text(func() string {
								if allHistoryChecked.Get() {
									return "取消全选"
								}
								return "全选"
							}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(selAllFg), s.NoShrink(true))
						})
					})

					// 常规批量删除动作：移至废纸篓 / 彻底删除 / 取消
					myui.Show(notConfirmingPerm, func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
							myui.Row().Label("移至废纸篓").Style(
								secondaryBtnAttr(),
								s.Height(25),
								s.Padding(0, 10),
								s.Radius(pillRadius),
								centerBoth,
								s.Gap(5),
								s.Opacity(func() float32 {
									if hasSelection.Get() {
										return 1
									}
									return 0.45
								}),
							).OnClick(func() {
								if selectedCount.Peek() == 0 {
									return
								}
								m.TrashSelectedContactDialogMessages(history.Peek())
							}).Children(func() {
								myui.Icon(icoTrash).Style(s.Width(12), s.Height(12), s.TextColor(uiTextPrimaryCol()))
								myui.Text("移至废纸篓").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.NoShrink(true))
							})

							myui.Row().Label("彻底删除").Style(
								s.Height(25),
								s.Padding(0, 10),
								s.Radius(pillRadius),
								centerBoth,
								s.Gap(5),
								s.Background(colArcErrorBg),
								s.BorderWidth(1),
								s.BorderColor(colArcErrorBorder),
								s.Opacity(func() float32 {
									if hasSelection.Get() {
										return 1
									}
									return 0.45
								}),
								s.Cursor(s.CursorPointer),
								myui.Animate(trTactile),
							).OnClick(func() {
								if selectedCount.Peek() == 0 {
									return
								}
								m.contactDialogConfirmPerm.Set(true)
							}).Children(func() {
								myui.Icon(icoTrash).Style(s.Width(12), s.Height(12), s.TextColor(colArcErrorIcon))
								myui.Text("彻底删除").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colArcErrorFg), s.NoShrink(true))
							})

							myui.Row().Label("取消多选").Style(
								secondaryBtnAttr(),
								s.Height(25),
								s.Padding(0, 10),
								s.Radius(pillRadius),
								centerBoth,
							).OnClick(func() {
								m.ResetContactDialogSelection()
							}).Children(func() {
								myui.Text("取消").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()), s.NoShrink(true))
							})
						})
					})

					// 彻底删除二次确认态，防误删不可逆操作
					myui.Show(confirmingPerm, func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
							myui.Text(func() string {
								return "确认彻底删除 " + strconv.Itoa(selectedCount.Get()) + " 封？不可恢复"
							}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colArcErrorIcon), s.NoShrink(true))

							myui.Row().Label("确认彻底删除").Style(
								s.Height(25),
								s.Padding(0, 11),
								s.Radius(pillRadius),
								centerBoth,
								s.Background(colArcErrorIcon),
								s.Cursor(s.CursorPointer),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.PermanentDeleteSelectedContactDialogMessages(history.Peek())
							}).Children(func() {
								myui.Text("确认彻底删除").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colPrimaryBtnFg), s.NoShrink(true))
							})

							myui.Row().Label("返回").Style(
								secondaryBtnAttr(),
								s.Height(25),
								s.Padding(0, 10),
								s.Radius(pillRadius),
								centerBoth,
							).OnClick(func() {
								m.contactDialogConfirmPerm.Set(false)
							}).Children(func() {
								myui.Text("返回").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()), s.NoShrink(true))
							})
						})
					})
				})
			})
		})

		// 往来邮件列表
		scrollBg := s.Background(s.Transparent)
		if smartisan {
			scrollBg = smCanvasAttr(true)
		}
		myui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
			scrollBg,
		).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(6, 16, 18, 16), s.Gap(6)).Children(func() {
				isEmpty := myui.NewMemo(func() bool { return len(history.Get()) == 0 })
				myui.Show(isEmpty, func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(60, 20), centerBoth, s.Gap(8)).Children(func() {
						myui.Icon(icoMail).Style(s.Width(28), s.Height(28), s.TextColor(uiTextMutedCol()))
						myui.Text(func() string {
							if strings.TrimSpace(m.contactDialogSearch.Get()) != "" {
								return "未找到匹配的往来邮件"
							}
							return "暂无往来邮件"
						}).Style(s.FontSize(13.5), s.TextColor(uiTextMutedCol()))
					})
				})

				myui.For(history, func(e mail.Message) string { return e.ID }, func(msg mail.Message) {
					item := msg
					itemID := item.ID
					_, fullTime, _ := mail.FormatMessageTimes(item.Date)
					dirLabel, dirBg, dirFg := classifyContactHistoryRelation(item, extractEmailAddr(m.contactDialogEmail.Peek()))
					isChecked := myui.NewMemo(func() bool {
						return m.contactDialogSelectedIDs.Get()[itemID]
					})
					var rowCardSt s.Attr
					if smartisan {
						rowCardSt = s.Of(
							s.Width(s.Fill),
							s.Padding(11, 14),
							s.Gap(10),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							smCardAttr(true, 10),
							s.Background(func() s.Color {
								if isChecked.Get() {
									return smAccentSoft
								}
								return smCardElevated
							}),
							s.BorderColor(func() s.Color {
								if isChecked.Get() {
									return smBorderStrong
								}
								return smBorder
							}),
							s.Hover(s.Background(smCardHover)),
							myui.Animate(trTactile),
						)
					} else {
						rowCardSt = s.Of(
							s.Width(s.Fill),
							s.Padding(11, 14),
							s.Radius(10),
							s.Gap(10),
							s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if isChecked.Get() {
									return colAccentSoft
								}
								return colMetaCardBg
							}),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color {
								if isChecked.Get() {
									return colSelBorder
								}
								return colBorderSubtle
							}),
							s.Hover(s.Background(colRowHover), s.BorderColor(colBorder)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(rowCardSt).OnPointer(func(ev myui.PointerEvent) {
						if ev.Kind != myui.PointerPress || ev.Button != 0 {
							return
						}
						switch {
						case ev.Mods&myui.Shift != 0:
							m.SelectContactDialogRange(history.Peek(), itemID, ev.Mods&myui.Cmd != 0 || m.contactDialogMultiSelect.Peek())
						case ev.Mods&myui.Cmd != 0 || m.contactDialogMultiSelect.Peek() || len(m.contactDialogSelectedIDs.Peek()) > 0:
							m.ToggleContactDialogMessage(itemID)
						default:
							m.JumpToContactMessage(item)
						}
					}).Children(func() {
						// 多选复选框（多选态下展示，支持圆角打勾视觉反馈）
						myui.Show(isMultiSel, func() {
							myui.Row().Style(
								s.Width(18), s.Height(18), s.Radius(5), centerBoth, s.NoShrink(true),
								s.Background(func() s.Color {
									if isChecked.Get() {
										if smartisan {
											return smAccent
										}
										return colArcControlOn
									}
									if smartisan {
										return smCardElevated
									}
									return colCardBg
								}),
								s.BorderWidth(1.5),
								s.BorderColor(func() s.Color {
									if isChecked.Get() {
										if smartisan {
											return smAccent
										}
										return colArcControlOn
									}
									if smartisan {
										return smInputBorder
									}
									return colBorderStrong
								}),
							).Children(func() {
								myui.Show(isChecked, func() {
									checkFg := colArcControlGlyph
									if smartisan {
										checkFg = colPrimaryBtnFg
									}
									myui.Icon(icoCheck).Style(s.Width(11), s.Height(11), s.TextColor(checkFg))
								})
							})
						})

						myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
									myui.Row().Style(
										s.Height(19), s.Padding(0, 7), centerBoth, s.NoShrink(true),
										smMiniTagAttr(smartisan, dirFg, dirBg, 5),
									).Children(func() {
										myui.Text(dirLabel).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(dirFg))
									})
									myui.Text(item.Subject).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
								})
								myui.Text(fullTime).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
							})
							myui.Text(item.Snippet).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(uiTextSecondaryCol()), s.SingleLine(true))
						})
					})
				})
			})
		})
	})
}

// classifyContactHistoryRelation 区分双向往来邮件方向：来自对方 / 发给对方 / 抄送对方。
func classifyContactHistoryRelation(item mail.Message, contactEmail string) (label string, bg, fg s.Color) {
	fromAddr := strings.TrimSpace(extractEmailAddr(item.FromEmail))
	contactEmail = strings.TrimSpace(contactEmail)

	if contactEmail != "" && strings.EqualFold(fromAddr, contactEmail) {
		return "来自对方", colSuccessSoft, colAccentGreen
	}
	for _, raw := range item.To {
		if contactEmail != "" && strings.EqualFold(strings.TrimSpace(extractEmailAddr(raw)), contactEmail) {
			return "发给对方", colAccentSoft, colAccentBlue
		}
	}
	return "抄送对方", colAccentSoft, colAccentBlue
}

// renderManageAccountsDialog 随主窗口自适应的双栏主从式「邮箱账号」管理大弹窗：
// 左栏为已添加邮箱列表 + 底部 `+` / `-` 增删栏；右栏按选中态无缝切换「编辑已有账号」或「添加新账号」。
func renderManageAccountsDialog(m *MailModel) {
	renderAdaptiveDialog(m.manageAccountsOpen, 36, 52, func(panel myui.Element) {
		smartisan := isSmartisanUI()

		myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 左栏：已添加邮箱账号列表 + 底部 `+` / `-` 操作条
			myui.Column().Style(
				s.Width(276),
				s.Height(s.Fill),
				s.NoShrink(true),
				smCanvasAttr(smartisan),
				s.BorderWidth(0, 1, 0, 0),
				s.BorderColor(uiBorderCol()),
			).Children(func() {
				var leftHeadSt s.Attr
				if smartisan {
					leftHeadSt = s.Of(
						s.Width(s.Fill), s.Height(54), s.Padding(0, 16),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
						smChromeTopAttr(true),
					)
				} else {
					leftHeadSt = s.Of(
						s.Width(s.Fill), s.Height(54), s.Padding(0, 16),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
						s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorderSubtle),
					)
				}
				myui.Row().Style(leftHeadSt).Children(func() {
					myui.Text("邮箱账号").Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.TextColor(uiTextPrimaryCol()))
				})

				myui.ScrollView().Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
				).Children(func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Gap(4)).Children(func() {
						hasReal := myui.NewMemo(func() bool {
							return !m.isDemoMode.Get() && len(m.accounts.Get()) > 0
						})

						smAcctSel := smButtonAttr(true, 9, false)
						smAcctIdle := s.Of(
							s.Radius(9),
							s.Background(s.Transparent),
							s.BorderWidth(1),
							s.BorderColor(s.Transparent),
							s.Hover(s.Background(smCardHover)),
							myui.Animate(trTactile),
						)

						myui.Show(hasReal, func() {
							myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(ac mail.AccountConfig) {
								id := ac.ID
								prov := ac.Provider
								isSel := myui.NewMemo(func() bool {
									return m.manageSelectedID.Get() == id
								})
								var rowSt s.Attr
								if smartisan {
									rowSt = s.Of(
										s.Width(s.Fill),
										s.Padding(10, 12),
										s.Align(s.Center),
										s.Gap(10),
										s.Cursor(s.CursorPointer),
										s.Dynamic(func() s.Attr {
											if isSel.Get() {
												return smAcctSel
											}
											return smAcctIdle
										}),
									)
								} else {
									rowSt = s.Of(
										s.Width(s.Fill),
										s.Padding(10, 12),
										s.Radius(10),
										s.Align(s.Center),
										s.Gap(10),
										s.Cursor(s.CursorPointer),
										s.Background(func() s.Color {
											if isSel.Get() {
												return colNavSelected
											}
											return s.Transparent
										}),
										s.BorderWidth(1),
										s.BorderColor(func() s.Color {
											if isSel.Get() {
												return colBorder
											}
											return s.Transparent
										}),
										s.Shadow(func() s.BoxShadow {
											if isSel.Get() {
												return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
											}
											return s.BoxShadow{}
										}),
										s.Hover(s.Background(colNavHover)),
										myui.Animate(trTactile),
									)
								}
								myui.Row().Style(rowSt).OnClick(func() {
									m.SelectManageAccount(id)
								}).Children(func() {
									renderProviderBadge(prov, 22)
									myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(4)).Children(func() {
											title := accountSidebarTitle(ac)
											myui.Text(title).Style(
												s.FontSize(13),
												s.FontWeight(func() s.Weight {
													if smartisan && isSel.Get() {
														return s.Semibold
													}
													return s.Medium
												}),
												s.TextColor(uiTextPrimaryCol()),
												s.SingleLine(true),
											)
											if ac.IsDefault {
												if smartisan {
													myui.Row().Style(
														s.Height(18), s.Padding(0, 6), centerBoth, s.NoShrink(true),
														smMiniTagAttr(true, smAccent, smAccentSoft, 5),
													).Children(func() {
														myui.Text("默认").Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(smAccent))
													})
												} else {
													myui.Text("默认").Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(colTextSecondary), s.NoShrink(true))
												}
											}
										})
										myui.Text(ac.Email).Style(
											s.FontSize(11.5),
											s.TextColor(uiTextMutedCol()),
											s.SingleLine(true),
										)
									})
								})
							})
						}, func() {
							myui.Column().Style(s.Width(s.Fill), s.Padding(32, 12), centerBoth, s.Gap(6)).Children(func() {
								myui.Icon(icoMail).Style(s.Width(24), s.Height(24), s.TextColor(uiTextMutedCol()))
								myui.Text("暂无已连接邮箱").Style(s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
							})
						})

						// 若点击了 `+` 正在添加新邮箱，在列表下方给一个轻量选中提示项
						isAdding := myui.NewMemo(func() bool {
							return m.manageSelectedID.Get() == ""
						})
						myui.Show(isAdding, func() {
							var addRowSt s.Attr
							addFg := colArcSelFg
							if smartisan {
								addRowSt = s.Of(
									s.Width(s.Fill), s.Padding(10, 12), s.Align(s.Center), s.Gap(9),
									smPressedAttr(true, 9, smBorderStrong, false),
								)
								addFg = smAccent
							} else {
								addRowSt = s.Of(
									s.Width(s.Fill),
									s.Padding(10, 12),
									s.Radius(10),
									s.Align(s.Center),
									s.Gap(9),
									s.Background(colAccentSoft),
									s.BorderWidth(1),
									s.BorderColor(colSelBorder),
								)
							}
							myui.Row().Style(addRowSt).Children(func() {
								myui.Icon(icoPlus).Style(s.Width(13), s.Height(13), s.TextColor(addFg))
								myui.Text("新邮箱账号").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(addFg))
							})
						})
					})
				})

				// 底部可展开胶囊 `+` / `-` 工具栏
				var leftFootSt s.Attr
				if smartisan {
					leftFootSt = s.Of(
						s.Width(s.Fill), s.Height(44), s.Padding(0, 12), s.Align(s.Center),
						smChromeBottomAttr(true),
					)
				} else {
					leftFootSt = s.Of(
						s.Width(s.Fill),
						s.Height(44),
						s.Padding(0, 12),
						s.BorderWidth(1, 0, 0, 0),
						s.BorderColor(colBorderSubtle),
						s.Align(s.Center),
					)
				}
				myui.Row().Style(leftFootSt).Children(func() {
					canDelete := myui.NewMemo(func() bool {
						return !m.isDemoMode.Get() && m.manageSelectedID.Get() != ""
					})
					renderArcExpandingButtonGroup(nil, nil, []ArcExpandingAction{
						{
							ID:    "acct-add",
							Icon:  icoPlus,
							Label: "添加邮箱",
							OnClick: func() {
								m.StartAddAccount(mail.ProviderGmail)
							},
						},
						{
							ID:         "acct-remove",
							Icon:       icoMinus,
							Label:      "移除",
							Danger:     true,
							DisabledFn: func() bool { return !canDelete.Get() },
							OnClick: func() {
								if id := m.manageSelectedID.Peek(); id != "" && !m.isDemoMode.Peek() {
									m.RemoveAccount(id)
								}
							},
						},
					})
				})
			})

			// 右栏：配置与编辑区
			myui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				// 右栏顶部栏
				var rightHeadSt s.Attr
				if smartisan {
					rightHeadSt = s.Of(
						s.Width(s.Fill), s.Height(54), s.Padding(0, 22),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
						smChromeTopAttr(true),
					)
				} else {
					rightHeadSt = s.Of(
						s.Width(s.Fill),
						s.Height(54),
						s.Padding(0, 22),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(colBorderSubtle),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
					)
				}
				myui.Row().Style(rightHeadSt).Children(func() {
					myui.Text(func() string {
						if m.manageSelectedID.Get() == "" {
							return "添加邮箱账号"
						}
						return "编辑邮箱配置"
					}).Style(s.FontSize(14.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))

					renderDialogCloseBtn(func() {
						m.CloseManageAccounts()
					})
				})

				// 右栏内容区（滚动以防内容溢出）
				rightScrollBg := s.Background(s.Transparent)
				if smartisan {
					rightScrollBg = smCanvasAttr(true)
				}
				myui.ScrollView().Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
					rightScrollBg,
				).Children(func() {
					isEditing := myui.NewMemo(func() bool {
						return m.manageSelectedID.Get() != ""
					})
					myui.Show(isEditing, func() {
						renderEditAccountPane(m)
					}, func() {
						renderAddAccountPane(m)
					})
				})
			})
		})
	})
}

// renderEditAccountPane 右侧「编辑已有账号」完整面板。
func renderEditAccountPane(m *MailModel) {
	smartisan := isSmartisanUI()
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(20, 24),
		s.Gap(16),
	).Children(func() {
		// 账号概览条 + 默认发件切换
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 16),
			smCardAttr(smartisan, 11),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
				myui.DynamicOn(m.addProviderType.Get, func(pt mail.ProviderType) {
					renderProviderTileStatic(pt, 36, true)
				})
				myui.Column().Style(s.Gap(2)).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
						myui.Text(m.imapEmail).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
						myui.Box().Style(
							s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true),
							s.Background(func() s.Color {
								if hex := m.imapColorHex.Get(); hex != "" {
									return s.Hex(hex)
								}
								if smartisan {
									return smAccent
								}
								return colAccentBlue
							}),
						)
					})
					myui.Text(func() string {
						return mail.PresetByType(m.addProviderType.Get()).Title
					}).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
				})
			})

			var defBtnSt s.Attr
			if smartisan {
				smDefOn := smPressedAttr(true, 7.5, smBorderStrong, true)
				smDefOff := smButtonAttr(true, 7.5, true)
				defBtnSt = s.Of(
					s.Height(29), s.Padding(0, 12), s.NoShrink(true), centerBoth, s.Gap(5),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						if m.imapIsDefault.Get() {
							return smDefOn
						}
						return smDefOff
					}),
				)
			} else {
				defBtnSt = s.Of(
					secondaryBtnAttr(),
					s.Height(28), s.Padding(0, 11), s.Radius(999), s.NoShrink(true), centerBoth, s.Gap(5),
					s.Cursor(s.CursorPointer),
					s.Background(func() s.Color {
						if m.imapIsDefault.Get() {
							return colAccentSoft
						}
						return colCardBg
					}),
					s.BorderColor(func() s.Color {
						if m.imapIsDefault.Get() {
							return colArcSelBorder
						}
						return colBorder
					}),
				)
			}
			myui.Row().Style(defBtnSt).OnClick(func() {
				m.imapIsDefault.Set(!m.imapIsDefault.Peek())
			}).Children(func() {
				myui.Show(m.imapIsDefault, func() {
					chkCol := colArcSelFg
					if smartisan {
						chkCol = smAccent
					}
					myui.Icon(icoCheck).Style(s.Width(12), s.Height(12), s.TextColor(chkCol))
				})
				myui.Text(func() string {
					if m.imapIsDefault.Get() {
						return "默认发件账号"
					}
					return "设为默认发件"
				}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(func() s.Color {
					if m.imapIsDefault.Get() {
						if smartisan {
							return smAccent
						}
						return colArcSelFg
					}
					if smartisan {
						return smTextSec
					}
					return colTextSecondary
				}))
			})
		})

		// 基本信息
		myui.Row().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			renderLabeledInput("邮箱名称", "例如：公司邮箱 / Gmail", m.imapLabel, false)
			renderLabeledInput("发件人名称", "例如：Alex", m.imapDisplayName, false)
		})

		// 标识颜色选择器
		myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			myui.Text("标识颜色").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
			myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				for _, hex := range accountColorOptions {
					hex := hex
					isPick := myui.NewMemo(func() bool {
						return strings.EqualFold(m.imapColorHex.Get(), hex)
					})
					var swatchSt s.Attr
					if smartisan {
						swatchSt = s.Of(
							s.Width(26), s.Height(26), s.Radius(13), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Hex(hex)),
							s.BorderWidth(2),
							s.BorderColor(func() s.Color {
								if isPick.Get() {
									return smText
								}
								return s.RGBA(255, 255, 255, 0.45)
							}),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true},
								s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smCardShadow},
							),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						)
					} else {
						swatchSt = s.Of(
							s.Width(26), s.Height(26), s.Radius(13), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Hex(hex)),
							s.BorderWidth(2),
							s.BorderColor(func() s.Color {
								if isPick.Get() {
									return colTextPrimary
								}
								return s.Transparent
							}),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(swatchSt).OnClick(func() {
						m.imapColorHex.Set(hex)
					}).Children(func() {
						myui.Show(isPick, func() {
							myui.Icon(icoCheck).Style(s.Width(12), s.Height(12), s.TextColor(s.Hex("#FFFFFF")))
						})
					})
				}
			})
		})

		// 凭据认证区：Outlook 走 OAuth2 浏览器授权卡片与重授权入口；其余服务商保留授权码/密码输入框
		isOAuthEdit := myui.NewMemo(func() bool {
			return m.addProviderType.Get() == mail.ProviderOutlook
		})
		myui.Show(isOAuthEdit, func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(12, 14),
					smCardAttr(smartisan, 10),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(12),
				).Children(func() {
					myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
						myui.Icon(icoShield).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(colAccentBlue))
						myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							myui.Text("Microsoft OAuth2 授权").Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
							myui.Text(m.oauthStatusText).Style(s.FontSize(11.5), s.LineHeight(1.4), s.TextColor(uiTextMutedCol()))
						})
					})
					renderArcActionButton(ArcActionButtonSpec{
						State:        m.oauthReauthState,
						Variant:      ArcBtnSecondary,
						Height:       32,
						PaddingX:     12,
						FontSize:     12,
						IconSize:     12.5,
						IdleIcon:     icoRefresh,
						IdleLabel:    "重新授权登录",
						PendingLabel: "等待授权…",
						SuccessLabel: "已重新授权",
						ErrorLabel:   "授权失败",
						OnClick: func() {
							m.ReauthorizeMicrosoftAccount()
						},
					})
				})

				myui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					renderLabeledInput("Microsoft Client ID", "粘贴 Entra 应用程序（客户端）ID", m.oauthClientID, false)
					renderFixedWidthInput("租户（可选）", 150, m.oauthTenantID)
				})
			})
		})
		myui.Show(func() bool { return !isOAuthEdit.Get() }, func() {
			renderLabeledInput("授权码 / 密码", "留空则保持原密码不变", m.imapPassword, true)
		})

		renderAccountServers(m, true)

		renderAccountStatusBanner(m)

		// 底部按钮
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(10), s.Padding(4, 0, 0, 0)).Children(func() {
			renderArcActionButton(ArcActionButtonSpec{
				State:        m.imapTestState,
				Variant:      ArcBtnSecondary,
				Height:       35,
				PaddingX:     16,
				FontSize:     13,
				IconSize:     13.5,
				IdleLabel:    "测试连接",
				PendingLabel: "测试中…",
				SuccessLabel: "连接成功",
				ErrorLabel:   "连接失败",
				OnClick: func() {
					m.TestManagedAccount()
				},
			})

			renderArcActionButton(ArcActionButtonSpec{
				State:        m.imapSaveState,
				Variant:      ArcBtnPrimary,
				Height:       35,
				PaddingX:     20,
				FontSize:     13,
				IconSize:     13.5,
				IdleLabel:    "保存修改",
				PendingLabel: "保存中…",
				SuccessLabel: "已保存",
				ErrorLabel:   "保存失败",
				OnClick: func() {
					m.SaveManagedAccount()
				},
			})
		})
	})
}

// providerCardMeta 返回服务商选择卡片上展示的精炼标题与域名/协议副标。
func providerCardMeta(pt mail.ProviderType, fallback string) (name, domain string) {
	switch pt {
	case mail.ProviderGmail:
		return "Gmail", "gmail.com"
	case mail.ProviderOutlook:
		return "Outlook", "outlook.com / M365"
	case mail.ProviderQQ:
		return "QQ 邮箱", "qq.com"
	case mail.Provider163:
		return "网易 163", "163.com"
	case mail.ProviderICloud:
		return "iCloud", "icloud.com"
	case mail.ProviderIMAP:
		return "自定义", "IMAP / SMTP"
	default:
		return fallback, "IMAP / SMTP"
	}
}

// renderAddAccountPane 右侧「添加新邮箱账号」向导面板。
func renderAddAccountPane(m *MailModel) {
	smartisan := isSmartisanUI()
	smProvSel := s.Of(
		smPressedAttr(true, 11, smAccent, true),
		s.BorderWidth(1.5),
		s.BorderColor(smAccent),
		s.Shadow(s.BoxShadow{X: 0, Y: 1.5, Blur: 7, Color: smAccentSoft}),
	)
	smProvIdle := smButtonAttr(true, 11, true)

	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(20, 24),
		s.Gap(14),
	).Children(func() {
		// 3×2 等宽品牌服务商选择卡片网格（紧凑横向排布，带统一 Logo 瓷片底座、Magic Move 选中滑移底壳与右上角勾标）
		myui.Column().Style(
			s.Width(s.Fill),
			s.Gap(10),
		).Children(func() {
			const cols = 3
			for rowStart := 0; rowStart < len(mail.AllPresets); rowStart += cols {
				rowEnd := min(rowStart+cols, len(mail.AllPresets))
				rowPresets := mail.AllPresets[rowStart:rowEnd]
				rowTypes := make([]mail.ProviderType, len(rowPresets))
				for i, rp := range rowPresets {
					rowTypes[i] = rp.Type
				}
				myui.Row().Style(
					s.Width(s.Fill),
					s.Gap(10),
					s.ZIndex(func() int {
						cur := m.addProviderType.Get()
						for _, pt := range rowTypes {
							if cur == pt {
								return 2
							}
						}
						return 0
					}),
				).Children(func() {
					for _, preset := range rowPresets {
						p := preset
						cardTitle, cardSub := providerCardMeta(p.Type, p.ShortLabel)
						isSel := myui.NewMemo(func() bool {
							return m.addProviderType.Get() == p.Type
						})
						isHovered := myui.NewSignal(false)

						var cardSt s.Attr
						if smartisan {
							cardSt = s.Of(
								s.Grow(1),
								s.MinWidth(0),
								s.Height(62),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									if isSel.Get() {
										return smProvSel
									}
									return smProvIdle
								}),
							)
						} else {
							cardSt = s.Of(
								s.Grow(1),
								s.MinWidth(0),
								s.Height(62),
								s.Radius(12),
								s.Cursor(s.CursorPointer),
								s.Background(func() s.Color {
									if isSel.Get() {
										return s.Transparent
									}
									if isHovered.Get() {
										return colProviderCardHoverBg
									}
									return colProviderCardBg
								}),
								s.BorderWidth(1),
								s.BorderColor(func() s.Color {
									if isSel.Get() {
										return s.Transparent
									}
									if isHovered.Get() {
										return colBorderStrong
									}
									return colBorder
								}),
								s.Shadow(func() s.BoxShadow {
									if !isSel.Get() && isHovered.Get() {
										return s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colProviderCardHoverShd}
									}
									return s.BoxShadow{}
								}),
								s.Pressed(s.Scale(0.98)),
								myui.Animate(trTactile),
							)
						}

						myui.Box().Style(
							cardSt,
							s.ZIndex(func() int {
								if isSel.Get() {
									return 2
								}
								return 0
							}),
						).OnHover(func(h bool) {
							isHovered.Set(h)
						}).OnClick(func() {
							m.SelectAddProvider(p.Type)
						}).Children(func() {
							// 简约风选中态高对比悬浮底壳：通过 Magic Move 物理弹簧在卡片间丝滑滑移
							if !smartisan {
								myui.Show(isSel, func() {
									myui.Box().Style(
										s.Position(s.Absolute),
										s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
										s.Radius(12),
										s.Background(colProviderCardSelBg),
										s.BorderWidth(1.5),
										s.BorderColor(colProviderCardSelBorder),
										s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 14, Color: colProviderCardSelShd}),
										myui.Animate(trAddTab),
									)
								})
							}

							// 右上角精致选中对勾徽章
							myui.Show(isSel, func() {
								if smartisan {
									myui.Row().Style(
										s.Position(s.Absolute),
										s.Top(7), s.Right(7),
										s.Width(16), s.Height(16), s.Radius(99),
										centerBoth,
										s.Background(smAccent),
										s.Shadow(
											s.BoxShadow{X: 0, Y: 0.8, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true},
											s.BoxShadow{X: 0, Y: 1, Blur: 4, Color: smSwLedGlow},
										),
										s.Enter(s.Opacity(0), s.Scale(0.65)),
										myui.Animate(trTactile),
									).Children(func() {
										myui.Icon(icoCheck).Style(s.Width(9.5), s.Height(9.5), s.TextColor(s.Hex("#FFFFFF")))
									})
								} else {
									myui.Row().Style(
										s.Position(s.Absolute),
										s.Top(7), s.Right(7),
										s.Width(16), s.Height(16), s.Radius(8),
										centerBoth,
										s.Background(colArcControlOn),
										s.Enter(s.Opacity(0), s.Scale(0.65)),
										myui.Animate(trTactile),
									).Children(func() {
										myui.Icon(icoCheck).Style(s.Width(9.5), s.Height(9.5), s.TextColor(colArcControlGlyph))
									})
								}
							})

							// 横向紧凑排版：品牌 Logo 瓷片底座 + 品牌名 + 域名/协议副标
							myui.Row().Style(
								s.Width(s.Fill),
								s.Height(s.Fill),
								s.Padding(0, 12),
								s.Align(s.Center),
								s.Gap(10),
							).Children(func() {
								renderProviderTile(p.Type, 34, isSel)

								myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									myui.Text(cardTitle).Style(
										s.FontSize(12.5),
										s.SingleLine(true),
										s.FontWeight(func() s.Weight {
											if isSel.Get() {
												return s.Semibold
											}
											return s.Medium
										}),
										s.TextColor(func() s.Color {
											if isSel.Get() {
												if smartisan {
													return smAccent
												}
												return colTextPrimary
											}
											if smartisan {
												return smTextSec
											}
											return colTextSecondary
										}),
									)
									myui.Text(cardSub).Style(
										s.FontSize(10.5),
										s.SingleLine(true),
										s.TextColor(uiTextMutedCol()),
									)
								})
							})
						})
					}
				})
			}
		})

		myui.DynamicOn(m.addProviderType.Get, func(pt mail.ProviderType) {
			preset := mail.PresetByType(pt)
			if preset.IsOAuth {
				renderAddOAuthProviderForm(m, preset)
				return
			}
			renderAddProviderForm(m, preset)
		})
	})
}

// renderAddOAuthProviderForm 渲染 Outlook / Microsoft 365 的浏览器 OAuth2（PKCE）添加向导。
func renderAddOAuthProviderForm(m *MailModel, preset mail.ProviderPreset) {
	smartisan := isSmartisanUI()
	helpLabel := preset.HelpLabel
	if helpLabel == "" {
		helpLabel = "打开注册页"
	}

	myui.Column().Style(
		s.Width(s.Fill),
		s.Gap(13),
		s.Enter(s.Opacity(0), s.Y(4)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 顶部说明卡片 + Entra 后台快捷入口
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 14),
			smCardAttr(smartisan, 11),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(12)).Children(func() {
				renderProviderTileStatic(preset.Type, 34, true)
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					myui.Text(preset.Title).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
					myui.Text(preset.AuthHint).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(uiTextMutedCol()))
				})
			})
			if preset.HelpURL != "" {
				helpURL := preset.HelpURL
				myui.Row().Style(
					secondaryBtnAttr(), s.Height(30), s.Padding(0, 12), s.NoShrink(true),
					centerBoth, s.Gap(5), s.Cursor(s.CursorPointer),
				).OnClick(func() {
					go func() { _ = mygo.Shell.OpenExternal(helpURL) }()
				}).Children(func() {
					myui.Icon(icoExternalLink).Style(s.Width(12), s.Height(12), s.TextColor(uiTextSecondaryCol()))
					myui.Text(helpLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
				})
			}
		})

		// Microsoft Client ID 输入框 + 折叠式 4 步免费注册指引
		myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Text("Microsoft Client ID（一次填写，本地加密复用）").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
				myui.Row().Style(
					s.Align(s.Center), s.Gap(4), s.Padding(2, 6), s.Radius(6),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colSubtleBg)),
				).OnClick(func() {
					m.oauthGuideOpen.Set(!m.oauthGuideOpen.Peek())
				}).Children(func() {
					myui.Text(func() string {
						if m.oauthGuideOpen.Get() {
							return "收起指引"
						}
						return "如何获取（免费 4 步）"
					}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(uiAccentCol()))
				})
			})

			inp := myui.TextInputBase(m.oauthClientID).Placeholder("粘贴 Entra 应用程序（客户端）ID，例如 xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx")
			if smartisan {
				inp.Style(
					s.Width(s.Fill), s.Height(35), s.Padding(0, 10),
					smInputAttr(true, 8),
					s.FontSize(13), s.TextColor(smText),
				)
			} else {
				inp.Style(
					s.Width(s.Fill), s.Height(35), s.Padding(0, 10), s.Radius(8),
					s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
					s.FontSize(13), s.TextColor(colTextPrimary),
				)
			}

			myui.Show(m.oauthGuideOpen, func() {
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(11, 13), s.Gap(5),
					smCardAttr(smartisan, 9),
				).Children(func() {
					myui.Text("1. 打开 Entra 注册页 → 新注册，受支持账户类型选「任何组织目录和个人 Microsoft 账户」。").Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(uiTextSecondaryCol()))
					myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
						myui.Text("2. 重定向 URI 平台选「公共客户端/本机（移动和桌面应用程序）」，地址填 http://localhost。").Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(uiTextSecondaryCol()))
						myui.Row().Style(
							secondaryBtnAttr(), s.Height(24), s.Padding(0, 8), s.Radius(6), s.NoShrink(true),
							centerBoth, s.Gap(4), s.Cursor(s.CursorPointer),
						).OnClick(func() {
							m.CopyMicrosoftRedirectURI()
						}).Children(func() {
							myui.Icon(icoCopy).Style(s.Width(11), s.Height(11), s.TextColor(uiTextSecondaryCol()))
							myui.Text("复制地址").Style(s.FontSize(11), s.TextColor(uiTextPrimaryCol()))
						})
					})
					myui.Text("3. 进入「身份验证」开启「允许公共客户端流」（无需创建 Client Secret）。").Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(uiTextSecondaryCol()))
					myui.Text("4. 进入「API 权限」添加委托权限 openid、profile、email、offline_access、IMAP.AccessAsUser.All、SMTP.Send，复制概述页的应用程序（客户端）ID 粘贴到上方即可。").Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(uiTextSecondaryCol()))
				})
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			renderLabeledInput("邮箱名称", "例如：Outlook / 公司 M365", m.imapLabel, false)
			renderLabeledInput("发件人名称（可选）", "留空自动读取微软账号名称", m.imapDisplayName, false)
		})

		// 可折叠高级参数（提示邮箱、自定义租户、自定义 IMAP/SMTP 主机）
		myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			myui.Row().Style(
				s.Align(s.Center), s.Gap(5), s.Padding(2, 0),
				s.Cursor(s.CursorPointer),
			).OnClick(func() {
				m.imapAdvancedOpen.Set(!m.imapAdvancedOpen.Peek())
			}).Children(func() {
				myui.Icon(func() *myui.SVG {
					if m.imapAdvancedOpen.Get() {
						return icoChevronDown
					}
					return icoChevronRt
				}).Style(s.Width(13), s.Height(13), s.TextColor(uiTextMutedCol()))
				myui.Text("高级选项（自定义租户、预设账号提示与服务器参数）").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
			})

			myui.Show(m.imapAdvancedOpen, func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					myui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
						renderLabeledInput("登录提示邮箱（可选）", "name@outlook.com（留空由浏览器选择）", m.imapEmail, false)
						renderFixedWidthInput("租户（默认 common）", 160, m.oauthTenantID)
					})
					renderAccountServers(m, false)
				})
			})
		})

		renderAccountStatusBanner(m)

		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			renderArcActionButton(ArcActionButtonSpec{
				State:        m.imapAddState,
				Variant:      ArcBtnPrimary,
				Height:       36,
				PaddingX:     20,
				FontSize:     13,
				IconSize:     13.5,
				IdleIcon:     icoExternalLink,
				IdleLabel:    "使用微软账号登录",
				PendingLabel: "等待浏览器授权…",
				SuccessLabel: "登录成功",
				ErrorLabel:   "登录失败",
				OnClick: func() {
					m.StartMicrosoftOAuthLogin()
				},
			})
		})
	})
}

func renderAddProviderForm(m *MailModel, preset mail.ProviderPreset) {
	smartisan := isSmartisanUI()
	emailPlaceholder := "name@example.com"
	passLabel := "授权码 / 密码"
	passPlaceholder := "输入授权码或密码"
	switch preset.Type {
	case mail.ProviderGmail:
		emailPlaceholder = "name@gmail.com"
		passLabel = "应用专用密码"
		passPlaceholder = "输入 16 位应用专用密码"
	case mail.ProviderQQ:
		emailPlaceholder = "name@qq.com"
		passLabel = "授权码"
		passPlaceholder = "输入 16 位 QQ 邮箱授权码"
	case mail.Provider163:
		emailPlaceholder = "name@163.com"
		passLabel = "授权密码"
		passPlaceholder = "输入 163 邮箱授权密码"
	case mail.ProviderICloud:
		emailPlaceholder = "name@icloud.com"
		passLabel = "App 专用密码"
		passPlaceholder = "输入 Apple App 专用密码"
	}

	myui.Column().Style(
		s.Width(s.Fill),
		s.Gap(14),
		s.Enter(s.Opacity(0), s.Y(4)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 服务商说明与获取链接（带品牌 Logo 呼应顶部选择卡片）
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 14),
			smCardAttr(smartisan, 11),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(12)).Children(func() {
				renderProviderTileStatic(preset.Type, 34, true)
				myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					myui.Text(preset.Title).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
					myui.Text(preset.AuthHint).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(uiTextMutedCol()))
				})
			})
			if preset.HelpURL != "" {
				helpURL := preset.HelpURL
				myui.Row().Style(
					secondaryBtnAttr(), s.Height(30), s.Padding(0, 12), s.NoShrink(true),
					centerBoth, s.Gap(5), s.Cursor(s.CursorPointer),
				).OnClick(func() {
					go func() { _ = mygo.Shell.OpenExternal(helpURL) }()
				}).Children(func() {
					myui.Icon(icoExternalLink).Style(s.Width(12), s.Height(12), s.TextColor(uiTextSecondaryCol()))
					myui.Text("获取授权码").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
				})
			}
		})

		renderLabeledInput("邮箱地址", emailPlaceholder, m.imapEmail, false)

		myui.Row().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			renderLabeledInput("邮箱名称", "例如：公司邮箱 / Gmail", m.imapLabel, false)
			renderLabeledInput("发件人名称", "例如：Alex", m.imapDisplayName, false)
		})

		renderLabeledInput(passLabel, passPlaceholder, m.imapPassword, true)

		renderAccountServers(m, false)

		renderAccountStatusBanner(m)

		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			renderArcActionButton(ArcActionButtonSpec{
				State:        m.imapAddState,
				Variant:      ArcBtnPrimary,
				Height:       36,
				PaddingX:     20,
				FontSize:     13,
				IconSize:     13.5,
				IdleIcon:     icoServer,
				IdleLabel:    "验证并添加",
				PendingLabel: "正在验证…",
				SuccessLabel: "添加成功",
				ErrorLabel:   "连接失败",
				OnClick: func() {
					m.SubmitIMAPAccount()
				},
			})
		})
	})
}

func encryptionLabel(mode string) string {
	switch mode {
	case mail.EncryptionStartTLS:
		return "STARTTLS"
	case mail.EncryptionNone:
		return "不加密"
	default:
		return "SSL/TLS"
	}
}

func renderAccountServers(m *MailModel, editing bool) {
	custom := myui.NewMemo(func() bool { return m.addProviderType.Get() == mail.ProviderIMAP })
	row := func(protocol string, host, port, mode *myui.Signal[string], defaultPort func(string) int) {
		myui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			renderLabeledInput(protocol+" 服务器", strings.ToLower(protocol)+".example.com", host, false)
			renderFixedWidthInput("端口", 84, port)
			myui.Show(custom, func() {
				myui.Column().Style(s.Width(128), s.NoShrink(true), s.Gap(5)).Children(func() {
					myui.Text("加密方式").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
					modes := []string{mail.EncryptionTLS, mail.EncryptionStartTLS, mail.EncryptionNone}
					input := myui.SelectNamed(mode, modes, encryptionLabel).Label(protocol + " 加密方式")
					input.Style(s.Width(s.Fill), s.MinWidth(0), s.Height(35), s.Padding(0, 10), s.Radius(8),
						s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
						s.FontSize(13), s.TextColor(uiTextPrimaryCol()))
					if isSmartisanUI() {
						input.Style(smInputAttr(true, 8))
					}
					input.OnChange(func() {
						m.cancelPendingIMAPOp()
						// 只联动常用端口，保留自建服务器的非标准端口。
						raw := strings.TrimSpace(port.Peek())
						for _, choice := range modes {
							if raw == "" || raw == strconv.Itoa(defaultPort(choice)) {
								port.Set(strconv.Itoa(defaultPort(mode.Peek())))
								break
							}
						}
					})
				})
			})
		})
	}
	myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		if editing {
			myui.Text("服务器参数").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
		}
		row("IMAP", m.imapHost, m.imapPort, m.imapTLS, mail.DefaultIMAPPort)
		row("SMTP", m.smtpHost, m.smtpPort, m.smtpTLS, mail.DefaultSMTPPort)
		myui.Show(func() bool {
			return custom.Get() && (m.imapTLS.Get() == mail.EncryptionNone || m.smtpTLS.Get() == mail.EncryptionNone)
		}, func() {
			myui.Row().Style(s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.Background(colDangerSoft)).Children(func() {
				myui.Text("不加密时，密码和邮件内容可能被截获。请仅在可信网络中使用。").Style(
					s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.45), s.TextColor(colAccentRed))
			})
		})
	})
}

func renderAccountStatusBanner(m *MailModel) {
	smartisan := isSmartisanUI()
	myui.Show(func() bool { return strings.TrimSpace(m.imapPendingHint.Get()) != "" }, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.MinWidth(0),
			s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
			smCardAttr(smartisan, 8),
		).Children(func() {
			myui.Text(m.imapPendingHint).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.45), s.TextColor(uiTextSecondaryCol()),
			)
			myui.Row().Style(
				secondaryBtnAttr(), s.Height(26), s.Padding(0, 10), s.Radius(7), s.NoShrink(true),
				centerBoth, s.Cursor(s.CursorPointer),
			).OnClick(func() {
				m.cancelPendingIMAPOp()
			}).Children(func() {
				myui.Text("取消").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
			})
		})
	})
	myui.Show(func() bool { return strings.TrimSpace(m.imapError.Get()) != "" }, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.MinWidth(0),
			s.Background(colDangerSoft), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
		).Children(func() {
			myui.Text(m.imapError).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.45), s.TextColor(colAccentRed),
			)
		})
	})
	myui.Show(func() bool { return strings.TrimSpace(m.imapSuccess.Get()) != "" }, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.MinWidth(0), s.Align(s.Center), s.Gap(6),
			s.Background(colSuccessSoft), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
		).Children(func() {
			myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(colAccentGreen))
			myui.Text(m.imapSuccess).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.45), s.TextColor(colAccentGreen),
			)
		})
	})
}

func renderLabeledInput(label, placeholder string, sig *myui.Signal[string], password bool) {
	smartisan := isSmartisanUI()
	myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
		myui.Text(label).Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
		inp := myui.TextInputBase(sig).Placeholder(placeholder)
		if password {
			inp = inp.Password(true)
		}
		if smartisan {
			inp.Style(
				s.Width(s.Fill), s.Height(35), s.Padding(0, 10),
				smInputAttr(true, 8),
				s.FontSize(13), s.TextColor(smText),
			)
		} else {
			inp.Style(
				s.Width(s.Fill), s.Height(35), s.Padding(0, 10), s.Radius(8),
				s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
				s.FontSize(13), s.TextColor(colTextPrimary),
			)
		}
	})
}

func renderFixedWidthInput(label string, width float32, sig *myui.Signal[string]) {
	smartisan := isSmartisanUI()
	myui.Column().Style(s.Width(width), s.NoShrink(true), s.Gap(5)).Children(func() {
		myui.Text(label).Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
		inp := myui.TextInputBase(sig)
		if smartisan {
			inp.Style(
				s.Width(s.Fill), s.Height(35), s.Padding(0, 9),
				smInputAttr(true, 8),
				s.FontSize(13), s.TextColor(smText),
			)
		} else {
			inp.Style(
				s.Width(s.Fill), s.Height(35), s.Padding(0, 9), s.Radius(8),
				s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
				s.FontSize(13), s.TextColor(colTextPrimary),
			)
		}
	})
}

// renderSettingsDialog 随主窗口自适应的左右分栏专业设置中心：宽敞大气的大屏自适应比例。
func renderSettingsDialog(m *MailModel) {
	renderAdaptiveDialog(m.settingsOpen, 36, 52, func(panel myui.Element) {
		smartisan := isSmartisanUI()

		myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 左栏：设置分类导航
			myui.Column().Style(
				s.Width(228),
				s.Height(s.Fill),
				s.NoShrink(true),
				smCanvasAttr(smartisan),
				s.BorderWidth(0, 1, 0, 0),
				s.BorderColor(uiBorderCol()),
			).Children(func() {
				var leftHeadSt s.Attr
				if smartisan {
					leftHeadSt = s.Of(
						s.Width(s.Fill), s.Height(54), s.Padding(0, 18), s.Align(s.Center),
						smChromeTopAttr(true),
					)
				} else {
					leftHeadSt = s.Of(
						s.Width(s.Fill),
						s.Height(54),
						s.Padding(0, 18),
						s.Align(s.Center),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(colBorderSubtle),
					)
				}
				myui.Row().Style(leftHeadSt).Children(func() {
					myui.Text("设置").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(uiTextPrimaryCol()))
				})

				myui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Gap(3)).Children(func() {
					renderSettingsNavItem(m, "general", "通用与外观", icoSun)
					renderSettingsNavItem(m, "reading", "阅读与聚合", icoLayers)
					renderSettingsNavItem(m, "rules", "自动规则", icoWandRule)
					renderSettingsNavItem(m, "compose", "撰写与签名", icoCompose)
					renderSettingsNavItem(m, "notifications", "通知提醒", icoBell)
					renderSettingsNavItem(m, "ai", "AI 助手", icoSparkles)
					renderSettingsNavItem(m, "accounts", "邮箱账号", icoMail)
					renderSettingsNavItem(m, "storage", "存储与清理", icoArchive)
					renderSettingsNavItem(m, "about", "关于", icoInfo)
				})
			})

			// 右栏：当前分类的设置详情
			myui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				var rightHeadSt s.Attr
				if smartisan {
					rightHeadSt = s.Of(
						s.Width(s.Fill), s.Height(54), s.Padding(0, 24),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
						smChromeTopAttr(true),
					)
				} else {
					rightHeadSt = s.Of(
						s.Width(s.Fill),
						s.Height(54),
						s.Padding(0, 24),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(colBorderSubtle),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
					)
				}
				myui.Row().Style(rightHeadSt).Children(func() {
					myui.Text(func() string {
						switch m.settingsTab.Get() {
						case "reading":
							return "阅读与聚合"
						case "rules":
							return "自动规则"
						case "compose":
							return "撰写与签名"
						case "notifications":
							return "通知提醒"
						case "ai":
							return "AI 助手"
						case "accounts":
							switch m.settingsAccountsMode.Get() {
							case "add":
								return "邮箱账号 · 添加新账号"
							case "edit":
								return "邮箱账号 · 编辑配置"
							default:
								return "邮箱账号"
							}
						case "storage":
							return "存储与清理"
						case "about", "updates":
							return "关于"
						default:
							return "通用与外观"
						}
					}).Style(s.FontSize(14.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))

					renderDialogCloseBtn(func() {
						m.CloseSettings()
					})
				})

				scrollBg := s.Background(s.Transparent)
				if smartisan {
					scrollBg = smCanvasAttr(true)
				}
				myui.ScrollView().Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
					scrollBg,
				).Children(func() {
					myui.DynamicOn(m.settingsTab.Get, func(tab string) {
						switch tab {
						case "reading":
							renderSettingsReadingTab(m)
						case "rules":
							renderSettingsRulesTab(m)
						case "compose":
							renderSettingsComposeTab(m)
						case "notifications":
							renderSettingsNotificationsTab(m)
						case "ai":
							renderSettingsAITab(m)
						case "accounts":
							renderSettingsAccountsTab(m)
						case "storage":
							renderSettingsStorageTab(m)
						case "about", "updates":
							myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
								renderUpdateSettingsSection(m)
							})
						default:
							renderSettingsGeneralTab(m)
						}
					})
				})
			})
		})
	})
}

func renderSettingsNavItem(m *MailModel, tabID, label string, icon *myui.SVG) {
	smartisan := isSmartisanUI()
	isActive := myui.NewMemo(func() bool {
		cur := m.settingsTab.Get()
		if tabID == "about" && cur == "updates" {
			return true
		}
		return cur == tabID
	})
	showAboutDot := myui.NewMemo(func() bool {
		if tabID != "about" {
			return false
		}
		return m.updateInstalledSig.Get() || m.updateAvailableSig.Get() != "" ||
			(m.updateResultSig.Get() != nil && m.updateResultSig.Get().HasUpdate)
	})

	var navSt s.Attr
	if smartisan {
		smNavActive := smButtonAttr(true, 8, false)
		smNavIdle := s.Of(
			s.Radius(8),
			s.Background(s.Transparent),
			s.BorderWidth(1),
			s.BorderColor(s.Transparent),
			s.Hover(s.Background(smCardHover)),
			myui.Animate(trTactile),
		)
		navSt = s.Of(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(0, 12),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isActive.Get() {
					return smNavActive
				}
				return smNavIdle
			}),
		)
	} else {
		navSt = s.Of(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(0, 12),
			s.Radius(9),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Cursor(s.CursorPointer),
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
			s.Shadow(func() s.BoxShadow {
				if isActive.Get() {
					return s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}
				}
				return s.BoxShadow{}
			}),
			s.Hover(s.Background(colNavHover)),
			myui.Animate(trTactile),
		)
	}

	myui.Row().Style(navSt).OnClick(func() {
		m.SelectSettingsTab(tabID)
	}).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
			myui.Icon(icon).Style(
				s.Width(14.5), s.Height(14.5),
				s.TextColor(func() s.Color {
					if isActive.Get() {
						if smartisan {
							return smAccent
						}
						return colTextPrimary
					}
					if smartisan {
						return smTextSec
					}
					return colTextSecondary
				}),
			)
			myui.Text(label).Style(
				s.FontSize(13),
				s.FontWeight(func() s.Weight {
					if isActive.Get() {
						if smartisan {
							return s.Semibold
						}
						return s.Medium
					}
					return s.Regular
				}),
				s.TextColor(uiTextPrimaryCol()),
			)
		})
		myui.Show(showAboutDot, func() {
			if smartisan {
				myui.DynamicOn(m.updateInstalledSig.Get, func(installed bool) {
					if installed {
						renderStatusLed(colAccentGreen, 6.5, true)
					} else {
						renderStatusLed(smAccent, 6.5, true)
					}
				})
			} else {
				myui.Box().Style(
					s.Width(7), s.Height(7), s.Radius(4),
					s.Background(func() s.Color {
						if m.updateInstalledSig.Get() {
							return colAccentGreen
						}
						return colArcControlOn
					}),
				)
			}
		})
	})
}

func renderSettingsCard(children func()) {
	if isSmartisanUI() {
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(4, 18),
			smCardAttr(true, 11.5),
		).Children(children)
		return
	}
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(4, 18),
		s.Radius(12),
		s.Background(colMetaCardBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
	).Children(children)
}

func renderSettingsDivider() {
	myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(uiBorderSubtleCol()))
}

func renderSettingsRow(title, desc string, control func()) {
	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(13, 0),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(16),
	).Children(func() {
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			myui.Text(title).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
			if desc != "" {
				myui.Text(desc).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
			}
		})
		myui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(control)
	})
}

func renderSettingsToggle(checked *myui.Signal[bool], onChange func(bool), label ...string) {
	renderArcSwitch(checked, onChange, label...)
}

func renderSettingsSegmentOption(label string, active func() bool, onClick func()) {
	smartisan := isSmartisanUI()
	isActive := myui.NewMemo(active)
	var optSt s.Attr
	if smartisan {
		smOptActive := smButtonAttr(true, 6.5, false)
		smOptIdle := s.Of(
			s.Radius(6.5),
			s.Background(s.Transparent),
			s.BorderWidth(1),
			s.BorderColor(s.Transparent),
		)
		optSt = s.Of(
			s.Height(s.Fill),
			s.Padding(0, 11),
			centerBoth,
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isActive.Get() {
					return smOptActive
				}
				return smOptIdle
			}),
		)
	} else {
		optSt = s.Of(
			s.Height(s.Fill),
			s.Padding(0, 11),
			s.Radius(7),
			centerBoth,
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if isActive.Get() {
					return colSegThumb
				}
				return s.Transparent
			}),
			s.Shadow(func() s.BoxShadow {
				if isActive.Get() {
					return s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}
				}
				return s.BoxShadow{}
			}),
			myui.Animate(trTactile),
		)
	}
	myui.Row().Style(optSt).OnClick(onClick).Children(func() {
		myui.Text(label).Style(
			s.FontSize(12),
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

func renderSettingsSegmentTrack(children func()) {
	if isSmartisanUI() {
		myui.Row().Style(
			s.Height(32),
			s.Padding(3),
			smWellAttr(true, 8.5),
			s.Gap(2),
		).Children(children)
		return
	}
	myui.Row().Style(
		s.Height(32),
		s.Padding(3),
		s.Radius(9),
		s.Background(colSegTrack),
		s.Gap(2),
	).Children(children)
}

func renderSettingsGeneralTab(m *MailModel) {
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		renderSettingsCard(func() {
			renderSettingsRow("外观", "选择浅色、深色或跟随系统主题", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("跟随系统", func() bool { return m.themeMode.Get() == "system" }, func() { m.SetThemeMode("system") })
					renderSettingsSegmentOption("浅色", func() bool { return m.themeMode.Get() == "light" }, func() { m.SetThemeMode("light") })
					renderSettingsSegmentOption("深色", func() bool { return m.themeMode.Get() == "dark" }, func() { m.SetThemeMode("dark") })
				})
			})
			renderSettingsDivider()
			renderPlumeUIStylePicker(m)
			renderSettingsDivider()
			renderSettingsRow("列表密度", "调整邮件列表的间距与信息展示紧凑度", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("舒适", func() bool { return m.listDensity.Get() == "comfortable" }, func() { m.SetListDensity("comfortable") })
					renderSettingsSegmentOption("紧凑", func() bool { return m.listDensity.Get() == "compact" }, func() { m.SetListDensity("compact") })
				})
			})
			renderSettingsDivider()
			renderSettingsRow("显示发件人头像", "关闭后可为邮件标题和摘要留出更多空间", func() {
				renderSettingsToggle(m.showListAvatars, m.SetShowListAvatars, "显示发件人头像开关")
			})
			renderSettingsDivider()
			renderSettingsRow("邮箱标识", "在邮件列表右侧标明所属邮箱，悬停图标可查看地址", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("颜色标签", func() bool { return !m.listServiceIcons.Get() }, func() {
						m.listServiceIcons.Set(false)
						m.SavePrefs()
					})
					renderSettingsSegmentOption("服务图标", m.listServiceIcons.Get, func() {
						m.listServiceIcons.Set(true)
						m.SavePrefs()
					})
				})
			})
			if runtime.GOOS == "darwin" {
				renderSettingsDivider()
				renderSettingsRow("隐藏程序坞（Dock）图标", "仅保留顶部菜单栏图标，可随时从菜单栏打开主窗口或退出应用", func() {
					renderSettingsToggle(m.hideDockIcon, m.SetHideDockIcon, "隐藏程序坞图标开关")
				})
			}
		})

		renderSettingsCard(func() {
			renderSettingsRow("自动同步频率", "定期在后台拉取新邮件", func() {
				renderSettingsSegmentTrack(func() {
					for _, opt := range []struct {
						mins  int
						label string
					}{
						{1, "1 分钟"},
						{3, "3 分钟"},
						{5, "5 分钟"},
						{15, "15 分钟"},
						{0, "手动"},
					} {
						mins := opt.mins
						renderSettingsSegmentOption(opt.label, func() bool { return m.autoSyncMinutes.Get() == mins }, func() {
							m.SetAutoSyncMinutes(mins)
						})
					}
				})
			})
			renderSettingsDivider()
			renderSettingsRow("默认同步邮件数", "每次同步文件夹默认拉取的封数（滚动到底可继续加载更早历史）", func() {
				renderSettingsSegmentTrack(func() {
					for _, opt := range []struct {
						count int
						label string
					}{
						{30, "30 封"},
						{50, "50 封"},
						{100, "100 封"},
						{200, "200 封"},
					} {
						cnt := opt.count
						renderSettingsSegmentOption(opt.label, func() bool { return m.syncLimit.Get() == cnt }, func() {
							m.SetSyncLimit(cnt)
						})
					}
				})
			})
		})

		renderSettingsProxySection(m)
	})
}

func renderSettingsReadingTab(m *MailModel) {
	smartisan := isSmartisanUI()
	aggItems := myui.NewMemoFunc(func() []AggregatedSenderItem {
		return m.AggregatedSenderItems()
	}, nil)
	hasAggSenders := myui.NewMemo(func() bool {
		return len(aggItems.Get()) > 0
	})

	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		// 1. 聚合设置卡片：会话聚合与已聚合发件人集中归拢，对齐标准设置行边距
		renderSettingsCard(func() {
			renderSettingsRow("会话聚合", "按主题合并往来邮件，默认展开最新一封并按序折叠其余邮件", func() {
				renderSettingsToggle(m.groupByThread, func(v bool) { m.SetGroupByThread(v) })
			})
			renderSettingsDivider()
			myui.Column().Style(s.Width(s.Fill), s.Padding(13, 0)).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(16),
				).Children(func() {
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						myui.Text("已聚合发件人").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
						myui.Text("同一发件人的全部邮件将归为一组，右键邮件即可随时加入或取消").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
					})
					var countPillSt s.Attr
					if smartisan {
						countPillSt = s.Of(
							s.Height(24), s.Padding(0, 10), s.NoShrink(true), centerBoth,
							smMiniTagAttr(true, smTextSec, smCardElevated, 6),
						)
					} else {
						countPillSt = s.Of(
							s.Height(24),
							s.Padding(0, 10),
							s.Radius(999),
							s.NoShrink(true),
							centerBoth,
							s.Background(colSubtleBg),
						)
					}
					myui.Row().Style(countPillSt).Children(func() {
						myui.Text(func() string {
							n := len(aggItems.Get())
							if n == 0 {
								return "暂无"
							}
							return strconv.Itoa(n) + " 位"
						}).Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.TextColor(func() s.Color {
								if hasAggSenders.Get() {
									if smartisan {
										return smTextSec
									}
									return colTextSecondary
								}
								if smartisan {
									return smTextMuted
								}
								return colTextMuted
							}),
							s.SingleLine(true),
						)
					})
				})

				myui.Show(hasAggSenders, func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(10, 0, 0, 0), s.Gap(6)).Children(func() {
						myui.For(aggItems, func(it AggregatedSenderItem) string {
							return it.Key
						}, func(it AggregatedSenderItem) {
							key := it.Key
							var itemSt s.Attr
							if smartisan {
								itemSt = s.Of(
									s.Width(s.Fill), s.Padding(8, 12),
									smWellAttr(true, 9),
									s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
								)
							} else {
								itemSt = s.Of(
									s.Width(s.Fill),
									s.Padding(8, 12),
									s.Radius(9),
									s.Background(colCardBg),
									s.BorderWidth(1),
									s.BorderColor(colBorder),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Gap(10),
								)
							}
							myui.Row().Style(itemSt).Children(func() {
								myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
									myui.Text(it.Name).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
									if it.Email != "" && it.Email != it.Name {
										myui.Text(it.Email).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()), s.SingleLine(true))
									}
								})
								myui.Row().Style(
									secondaryBtnAttr(),
									s.Height(25),
									s.Padding(0, 10),
									s.NoShrink(true),
									centerBoth,
								).OnClick(func() {
									m.UnaggregateSenderKey(key)
								}).Children(func() {
									myui.Text("取消聚合").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
								})
							})
						})
					})
				})
			})
		})

		// 2. 阅读偏好卡片
		renderSettingsCard(func() {
			renderSettingsRow("阅读时自动标为已读", "打开未读邮件后立即更新已读状态", func() {
				renderSettingsToggle(m.markReadOnOpen, func(v bool) { m.SetMarkReadOnOpen(v) })
			})
			renderSettingsDivider()
			renderSettingsRow("默认正文格式", "控制富文本邮件的默认展示方式", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("原版排版", func() bool { return !m.preferPlainText.Get() }, func() {
						m.preferPlainText.Set(false)
						m.SavePrefs()
					})
					renderSettingsSegmentOption("纯文本", func() bool { return m.preferPlainText.Get() }, func() {
						m.preferPlainText.Set(true)
						m.SavePrefs()
					})
				})
			})
			renderSettingsDivider()
			renderSettingsRow("阻止加载远程图片", "屏蔽外链图片与追踪像素以保护隐私", func() {
				renderSettingsToggle(m.blockRemoteImages, func(v bool) { m.SetBlockRemoteImages(v) })
			})
		})
	})
}

func renderSettingsComposeTab(m *MailModel) {
	smartisan := isSmartisanUI()
	hasAccounts := myui.NewMemo(func() bool {
		return len(m.accounts.Get()) > 0
	})
	noAccounts := myui.NewMemo(func() bool {
		return len(m.accounts.Get()) == 0
	})
	activeSigAcctID := myui.NewMemo(func() string {
		accts := m.accounts.Get()
		if len(accts) == 0 {
			return ""
		}
		cur := strings.TrimSpace(m.sigEditAccountID.Get())
		for _, a := range accts {
			if a.ID == cur {
				return cur
			}
		}
		return accts[0].ID
	})
	hasDraftOrSavedSig := myui.NewMemo(func() bool {
		if strings.TrimSpace(m.signatureText.Get()) != "" {
			return true
		}
		_, ok := m.AccountSignatureGet(activeSigAcctID.Get())
		return ok
	})

	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		renderSettingsCard(func() {
			// 1. 卡片头部：按邮箱独立配置说明
			myui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 10, 0), s.Gap(3)).Children(func() {
				myui.Text("邮箱独立签名").Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
				myui.Text("为每个邮箱分别配置专属签名，配置后发邮件时默认开启并随发件人自动切换").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
			})

			// 无账号引导态
			myui.Show(noAccounts, func() {
				var emptyBoxSt s.Attr
				if smartisan {
					emptyBoxSt = s.Of(
						s.Width(s.Fill), s.Padding(14, 16),
						smWellAttr(true, 9),
						s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
					)
				} else {
					emptyBoxSt = s.Of(
						s.Width(s.Fill), s.Padding(14, 16), s.Radius(10),
						s.Background(colSubtleBg), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
					)
				}
				myui.Row().Style(emptyBoxSt).Children(func() {
					myui.Text("添加邮箱账号后即可为各邮箱单独配置签名").Style(s.FontSize(12.5), s.TextColor(uiTextSecondaryCol()))
					myui.Row().Style(
						secondaryBtnAttr(), s.Height(29), s.Padding(0, 12), centerBoth,
					).OnClick(func() {
						m.settingsOpen.Set(false)
						m.OpenManageAccounts()
					}).Children(func() {
						myui.Text("添加邮箱").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					})
				})
				myui.Box().Style(s.Height(10))
			})

			// 有账号时的多邮箱独立签名配置区
			myui.Show(hasAccounts, func() {
				smSigCardSel := smPressedAttr(true, 8.5, smBorderStrong, true)
				smSigCardIdle := smButtonAttr(true, 8.5, true)

				// 2. 横向邮箱切换胶囊栏（带品牌 Logo + 简称 + 签名状态圆点）
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(2, 0, 12, 0),
					s.Gap(8),
					s.Wrap(true),
					s.Align(s.Center),
				).Children(func() {
					myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(a mail.AccountConfig) {
						acct := a
						isCur := myui.NewMemo(func() bool {
							return activeSigAcctID.Get() == acct.ID
						})
						hasSig := myui.NewMemo(func() bool {
							_, ok := m.AccountSignatureGet(acct.ID)
							return ok
						})
						sigOn := myui.NewMemo(func() bool {
							cfg, ok := m.AccountSignatureGet(acct.ID)
							return ok && cfg.Enabled
						})
						label := strings.TrimSpace(acct.Label)
						if label == "" {
							label = acct.Email
						}

						var acctPillSt s.Attr
						if smartisan {
							acctPillSt = s.Of(
								s.Height(32),
								s.Padding(0, 11),
								s.Gap(7),
								s.Align(s.Center),
								s.Cursor(s.CursorPointer),
								s.Dynamic(func() s.Attr {
									if isCur.Get() {
										return smSigCardSel
									}
									return smSigCardIdle
								}),
							)
						} else {
							acctPillSt = s.Of(
								s.Height(32),
								s.Padding(0, 11),
								s.Radius(9),
								s.Gap(7),
								s.Align(s.Center),
								s.Cursor(s.CursorPointer),
								s.Background(func() s.Color {
									if isCur.Get() {
										return colAccentSoft
									}
									return colCardBg
								}),
								s.BorderWidth(1),
								s.BorderColor(func() s.Color {
									if isCur.Get() {
										return colArcSelBorder
									}
									return colBorder
								}),
								s.Hover(s.Background(colNavHover)),
								s.Pressed(s.Scale(0.97)),
								myui.Animate(trTactile),
							)
						}
						myui.Row().Style(acctPillSt).Tooltip(acct.Email).OnClick(func() {
							m.SelectSignatureAccount(acct.ID)
						}).Children(func() {
							renderProviderBadge(acct.Provider, 15)
							myui.Text(label).Style(
								s.FontSize(12.5),
								s.FontWeight(func() s.Weight {
									if isCur.Get() {
										return s.Semibold
									}
									return s.Medium
								}),
								s.TextColor(func() s.Color {
									if isCur.Get() {
										if smartisan {
											return smAccent
										}
										return colTextPrimary
									}
									if smartisan {
										return smTextSec
									}
									return colTextSecondary
								}),
								s.SingleLine(true),
							)
							myui.Show(hasSig, func() {
								if smartisan {
									myui.DynamicOn(sigOn.Get, func(on bool) {
										if on {
											renderStatusLed(colAccentGreen, 6, true)
										} else {
											renderStatusLed(smTextMuted, 5.5, false)
										}
									})
								} else {
									myui.Box().Style(
										s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
										s.Background(func() s.Color {
											if sigOn.Get() {
												return colAccentGreen
											}
											return colTextSubtle
										}),
									)
								}
							})
						})
					})
				})

				renderSettingsDivider()

				// 3. 当前选中邮箱地址 + 签名状态徽标
				activeSigOn := myui.NewMemo(func() bool {
					cfg, ok := m.AccountSignatureGet(activeSigAcctID.Get())
					return ok && cfg.Enabled
				})
				myui.Row().Style(
					s.Width(s.Fill), s.Padding(11, 0, 2, 0),
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
						myui.Text("当前配置邮箱").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
						myui.Text(func() string {
							id := activeSigAcctID.Get()
							for _, a := range m.accounts.Get() {
								if a.ID == id {
									return a.Email
								}
							}
							return ""
						}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true))
					})

					var sigStatusSt s.Attr
					if smartisan {
						onTag := smMiniTagAttr(true, colAccentGreen, colSuccessSoft, 6)
						offTag := smMiniTagAttr(true, smTextMuted, smCardElevated, 6)
						sigStatusSt = s.Of(
							s.Height(23), s.Padding(0, 9), centerBoth, s.Gap(5), s.NoShrink(true),
							s.Dynamic(func() s.Attr {
								if activeSigOn.Get() {
									return onTag
								}
								return offTag
							}),
						)
					} else {
						sigStatusSt = s.Of(
							s.Height(22), s.Padding(0, 8), s.Radius(999), centerBoth, s.NoShrink(true),
							s.Background(func() s.Color {
								if activeSigOn.Get() {
									return colSuccessSoft
								}
								return colSubtleBg
							}),
						)
					}
					myui.Row().Style(sigStatusSt).Children(func() {
						if smartisan {
							myui.Show(activeSigOn, func() {
								renderStatusLed(colAccentGreen, 5.5, true)
							})
						}
						myui.Text(func() string {
							cfg, ok := m.AccountSignatureGet(activeSigAcctID.Get())
							if !ok {
								return "未配置"
							}
							if cfg.Enabled {
								return "默认开启"
							}
							return "已保存 · 默认关闭"
						}).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.TextColor(func() s.Color {
								if activeSigOn.Get() {
									if smartisan {
										return colAccentGreen
									}
									return colArcSuccessFg
								}
								if smartisan {
									return smTextMuted
								}
								return colTextMuted
							}),
						)
					})
				})

				// 4. 默认开启开关
				renderSettingsRow("发邮件时默认开启", "使用当前邮箱撰写或回复邮件时自动附加签名", func() {
					renderSettingsToggle(m.signatureEnabled, func(v bool) { m.SetSignatureEnabled(v) })
				})

				// 5. 签名编辑区与底部操作行
				myui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 14, 0), s.Gap(10)).Children(func() {
					myui.Text("签名内容").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
					sigArea := myui.TextAreaBase(m.signatureText).
						Placeholder("例如：Alex Chen\nProduct Engineering")
					if smartisan {
						sigArea.Style(
							s.Width(s.Fill),
							s.Height(112),
							s.Padding(10, 12),
							smTextAreaAttr(true, 9),
							s.FontSize(13),
							s.LineHeight(1.55),
							s.TextColor(smText),
						)
					} else {
						sigArea.Style(
							s.Width(s.Fill),
							s.Height(112),
							s.Padding(10, 12),
							s.Radius(9),
							s.Background(colCardBg),
							s.BorderWidth(1),
							s.BorderColor(colBorder),
							s.FontSize(13),
							s.LineHeight(1.55),
							s.TextColor(colTextPrimary),
						)
					}
					myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
						myui.Text(func() string {
							if strings.TrimSpace(m.signatureText.Get()) == "" {
								return "填写签名并保存后，该邮箱发邮件将默认开启签名"
							}
							if m.signatureEnabled.Get() {
								return "发邮件时将以 -- 分隔并自动附加在正文末尾"
							}
							return "保存后可在写邮件窗口右上角按需临时开启"
						}).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))

						myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
							myui.Show(hasDraftOrSavedSig, func() {
								var clearBtnSt s.Attr
								if smartisan {
									clearBtnSt = s.Of(
										secondaryBtnAttr(),
										s.Height(33), s.Padding(0, 13), centerBoth,
									)
								} else {
									clearBtnSt = s.Of(
										s.Height(33), s.Padding(0, 13), s.Radius(999), centerBoth,
										s.Cursor(s.CursorPointer),
										s.Background(colArcSecondaryBg),
										s.BorderWidth(1), s.BorderColor(colBorderStrong),
										s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
										s.Hover(
											s.Background(colArcSecondaryHover),
											s.Y(-0.5),
											s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}),
										),
										s.Pressed(s.Scale(0.94), s.Y(0.5)),
										myui.Animate(trTactile),
									)
								}
								myui.Row().Style(clearBtnSt).OnClick(func() {
									m.ClearSignature()
								}).Children(func() {
									myui.Text("清空").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
								})
							})

							renderArcActionButton(ArcActionButtonSpec{
								State:        m.sigSaveState,
								Variant:      ArcBtnPrimary,
								Height:       33,
								PaddingX:     16,
								FontSize:     12.5,
								IconSize:     13,
								IdleLabel:    "保存签名",
								SuccessLabel: "已保存",
								OnClick: func() {
									m.SaveSignature()
								},
							})
						})
					})
				})
			})
		})

		renderSettingsCard(func() {
			renderSettingsRow("回复时附带原邮件", "回复邮件时默认引用历史往来正文", func() {
				renderSettingsToggle(m.includeQuoteOnReply, func(v bool) { m.SetIncludeQuoteOnReply(v) })
			})
			renderSettingsDivider()
			renderSettingsRow("发送前二次确认", "点击发送后再次确认，避免误发", func() {
				renderSettingsToggle(m.confirmBeforeSend, func(v bool) { m.SetConfirmBeforeSend(v) })
			})
		})
	})
}

func renderSettingsNotificationsTab(m *MailModel) {
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		renderSettingsCard(func() {
			renderSettingsRow("开启新邮件通知", "收到新邮件时主动发送提醒（关闭后静默收信）", func() {
				renderSettingsToggle(m.notifyEnabled, func(v bool) { m.SetNotifyEnabled(v) })
			})
			renderSettingsDivider()
			renderSettingsRow("系统桌面通知", "通过系统通知中心推送新邮件，应用在前台时自动改用应用内弹窗", func() {
				renderSettingsToggle(m.notifySystem, func(v bool) { m.SetNotifySystem(v) })
			})
			renderSettingsDivider()
			renderSettingsRow("应用内新邮件弹窗", "新邮件到达时在窗口内弹出可交互预览卡片", func() {
				renderSettingsToggle(m.notifyInAppPopup, func(v bool) { m.SetNotifyInAppPopup(v) })
			})
		})

		renderSettingsCard(func() {
			renderSettingsRow("显示邮件正文预览", "关闭后通知仅展示发件人与主题，避免隐私外泄", func() {
				renderSettingsToggle(m.notifyPreview, func(v bool) { m.SetNotifyPreview(v) })
			})
			renderSettingsDivider()
			renderSettingsRow("播放通知提示音", "系统通知到达时播放默认提示音（关闭即静音推送）", func() {
				renderSettingsToggle(m.notifySound, func(v bool) { m.SetNotifySound(v) })
			})
		})

		renderSettingsCard(func() {
			renderSettingsRow("通知效果测试", "立即发送一条模拟新邮件提醒，检查系统通知权限与卡片展示效果", func() {
				renderArcActionButton(ArcActionButtonSpec{
					State:        m.notifyTestState,
					Variant:      ArcBtnPrimary,
					Height:       33,
					PaddingX:     16,
					FontSize:     12.5,
					IconSize:     13.5,
					IdleIcon:     icoBell,
					IdleLabel:    "发送测试通知",
					PendingLabel: "发送中…",
					SuccessLabel: "已发送",
					ErrorLabel:   "发送失败",
					OnClick: func() {
						m.SendTestNotification()
					},
				})
			})
		})

		myui.Show(func() bool { return strings.TrimSpace(m.notifyTestErr.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.MinWidth(0),
				s.Background(colDangerSoft), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
			).Children(func() {
				myui.Text(m.notifyTestErr).Style(
					s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.45), s.TextColor(colAccentRed),
				)
			})
		})
		myui.Show(func() bool { return strings.TrimSpace(m.notifyTestMsg.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.MinWidth(0), s.Align(s.Center), s.Gap(6),
				s.Background(colSuccessSoft), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
			).Children(func() {
				myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(colAccentGreen))
				myui.Text(m.notifyTestMsg).Style(
					s.Grow(1), s.MinWidth(0), s.FontSize(12), s.LineHeight(1.45), s.TextColor(colAccentGreen),
				)
			})
		})
	})
}

func renderSettingsAITab(m *MailModel) {
	smartisan := isSmartisanUI()
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		// 顶部三标签切换栏：将「模型供应商」「通用设置」与「本地 CLI」清晰隔离
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
			renderSettingsSegmentTrack(func() {
				renderSettingsSegmentOption("模型供应商", func() bool {
					tab := m.aiSettingsSubTab.Get()
					return tab != "general" && tab != "cli"
				}, func() {
					m.aiSettingsSubTab.Set("provider")
				})
				renderSettingsSegmentOption("通用设置", func() bool { return m.aiSettingsSubTab.Get() == "general" }, func() {
					m.aiSettingsSubTab.Set("general")
				})
				renderSettingsSegmentOption("本地 CLI", func() bool { return m.aiSettingsSubTab.Get() == "cli" }, func() {
					m.aiSettingsSubTab.Set("cli")
				})
			})

			myui.Show(m.aiKeyConfigured, func() {
				var readySt s.Attr
				if smartisan {
					readySt = s.Of(
						s.Height(25), s.Padding(0, 10), centerBoth, s.Gap(6),
						smMiniTagAttr(true, colAccentGreen, colSuccessSoft, 7),
					)
				} else {
					readySt = s.Of(
						s.Height(24), s.Padding(0, 10), s.Radius(999), centerBoth, s.Gap(5),
						s.Background(colSuccessSoft),
					)
				}
				myui.Row().Style(readySt).Children(func() {
					if smartisan {
						renderStatusLed(colAccentGreen, 6, true)
					} else {
						myui.Icon(icoCheck).Style(s.Width(11), s.Height(11), s.TextColor(colAccentGreen))
					}
					myui.Text(func() string {
						if model := strings.TrimSpace(m.aiModel.Get()); model != "" {
							return "已就绪 · " + model
						}
						return "已就绪"
					}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(colAccentGreen))
				})
			})
		})

		myui.DynamicOn(m.aiSettingsSubTab.Get, func(subTab string) {
			switch subTab {
			case "general":
				renderSettingsAIGeneralPane(m)
			case "cli":
				renderSettingsAICLIPane(m)
			default:
				renderSettingsAIProviderPane(m)
			}
		})
	})
}

func renderSettingsAIProviderPane(m *MailModel) {
	smartisan := isSmartisanUI()
	// 仅展示点击「获取模型」后从远端拉取到的模型清单，初始保持干净为空，且不截断数量。
	hasFetchedModels := myui.NewMemo(func() bool {
		return len(m.aiAvailableModels.Get()) > 0
	})
	visibleModels := myui.NewMemoFunc(func() []string {
		fetched := m.aiAvailableModels.Get()
		if len(fetched) == 0 {
			return nil
		}
		q := strings.ToLower(strings.TrimSpace(m.aiModelFilter.Get()))
		if q == "" {
			return fetched
		}
		out := make([]string, 0, len(fetched))
		for _, id := range fetched {
			if strings.Contains(strings.ToLower(id), q) {
				out = append(out, id)
			}
		}
		return out
	}, slices.Equal)
	hasVisibleModels := myui.NewMemo(func() bool {
		return len(visibleModels.Get()) > 0
	})
	hasModelFilter := myui.NewMemo(func() bool {
		return strings.TrimSpace(m.aiModelFilter.Get()) != ""
	})
	modelListHeight := myui.NewMemo(func() float32 {
		n := len(visibleModels.Get())
		if n == 0 {
			return 92
		}
		h := float32(n)*38 + 12
		if h > 220 {
			return 220
		}
		if h < 64 {
			return 64
		}
		return h
	})

	myui.Column().Style(
		s.Width(s.Fill), s.Gap(16),
		s.Enter(s.Opacity(0), s.Y(4)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 1. 模型供应商选择（含 9 大常用预设与官网获取 Key 快捷入口）
		myui.Column().Style(
			s.Width(s.Fill), s.Padding(16, 18), s.Gap(10),
			smCardAttr(smartisan, 11.5),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Text("模型供应商").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
				myui.Show(func() bool { return ai.PresetByID(m.aiProvider.Get()).KeyHelpURL != "" }, func() {
					var helpBtnSt s.Attr
					if smartisan {
						helpBtnSt = s.Of(
							s.Height(25), s.Padding(0, 10), centerBoth, s.Gap(4),
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 6.5, true),
						)
					} else {
						helpBtnSt = s.Of(
							s.Height(24), s.Padding(0, 10), s.Radius(999), centerBoth, s.Gap(4),
							s.Cursor(s.CursorPointer),
							s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
							s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
							s.Hover(
								s.Background(colExpandPillBg),
								s.BorderColor(colExpandPillBorder),
								s.Y(-0.5),
								s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 5, Color: colSecBtnShadow}),
							),
							s.Pressed(s.Scale(0.94), s.Y(0.5)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(helpBtnSt).OnClick(func() {
						if u := ai.PresetByID(m.aiProvider.Peek()).KeyHelpURL; u != "" {
							go func() { _ = mygo.Shell.OpenExternal(u) }()
						}
					}).Children(func() {
						myui.Icon(icoGlobe).Style(s.Width(11.5), s.Height(11.5), s.TextColor(uiTextSecondaryCol()))
						myui.Text("获取 API Key").Style(s.FontSize(11.5), s.TextColor(uiTextSecondaryCol()))
					})
				})
			})

			myui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Wrap(true)).Children(func() {
				for _, preset := range ai.AllPresets {
					p := preset
					renderArcChip(p.Name, func() bool { return m.aiProvider.Get() == p.ID }, func() {
						m.SelectAIProvider(p.ID)
					})
				}
			})
		})

		// 2. 接口、凭据与远端模型拉取选择卡片
		myui.Column().Style(
			s.Width(s.Fill), s.Padding(16, 18), s.Gap(13),
			smCardAttr(smartisan, 11.5),
		).Children(func() {
			// Base URL
			myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				myui.Text("接口地址 Base URL").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
				baseURLInput := myui.TextInputBase(m.aiBaseURL).
					Placeholder("https://api.deepseek.com/v1")
				if smartisan {
					baseURLInput.Style(
						s.Width(s.Fill), s.Height(36), s.Padding(0, 10),
						smInputAttr(true, 8),
						s.FontSize(13), s.TextColor(smText),
					)
				} else {
					baseURLInput.Style(
						s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Radius(8),
						s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						s.FontSize(13), s.TextColor(colTextPrimary),
					)
				}
			})

			// API Key（眼睛图标内嵌于输入框右侧）
			myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				myui.Text("API Key").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
				var apiKeyWrapSt s.Attr
				if smartisan {
					apiKeyWrapSt = s.Of(
						s.Width(s.Fill), s.Height(36), s.Padding(0, 5, 0, 10),
						smInputAttr(true, 8),
						s.Align(s.Center), s.Gap(6),
					)
				} else {
					apiKeyWrapSt = s.Of(
						s.Width(s.Fill), s.Height(36), s.Padding(0, 5, 0, 10), s.Radius(8),
						s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						s.Align(s.Center), s.Gap(6),
					)
				}
				myui.Row().Style(apiKeyWrapSt).Children(func() {
					myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center)).Children(func() {
						myui.DynamicOn(m.aiShowAPIKey.Get, func(show bool) {
							myui.TextInputBase(m.aiAPIKeyInput).
								Password(!show).
								Placeholder(func() string {
									if !ai.PresetByID(m.aiProvider.Get()).RequiresKey {
										return "本地模型无需填写 API Key"
									}
									if m.aiKeyConfigured.Get() {
										return "已加密保存，留空保持不变"
									}
									if ph := ai.PresetByID(m.aiProvider.Get()).PlaceholderKey; ph != "" {
										return ph
									}
									return "输入 API Key"
								}).
								Style(
									s.Width(s.Fill), s.Height(32), s.Padding(0),
									s.Background(s.Transparent),
									s.FontSize(13), s.TextColor(uiTextPrimaryCol()),
								)
						})
					})

					var eyeBtnSt s.Attr
					if smartisan {
						smEyeShow := smPressedAttr(true, 5.5, smBorderStrong, true)
						smEyeHide := smButtonAttr(true, 5.5, true)
						eyeBtnSt = s.Of(
							s.Width(28), s.Height(25), centerBoth, s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if m.aiShowAPIKey.Get() {
									return smEyeShow
								}
								return smEyeHide
							}),
						)
					} else {
						eyeBtnSt = s.Of(
							s.Width(28), s.Height(26), s.Radius(6), centerBoth, s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.Hover(s.Background(colRowHover)),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(eyeBtnSt).Tooltip(func() string {
						if m.aiShowAPIKey.Get() {
							return "隐藏密钥"
						}
						return "显示密钥"
					}).OnClick(func() {
						m.ToggleAIShowAPIKey()
					}).Children(func() {
						myui.DynamicOn(m.aiShowAPIKey.Get, func(show bool) {
							ico := icoEye
							icoCol := uiTextMutedCol()
							if show {
								ico = icoEyeOff
								if smartisan {
									icoCol = smAccent
								}
							}
							myui.Icon(ico).Style(s.Width(14), s.Height(14), s.TextColor(icoCol))
						})
					})
				})
			})

			// 模型选择（极简标题行展示当前已选模型 + 右侧「获取模型」，拉取后展开可搜索单选列表）
			hasSelectedModel := myui.NewMemo(func() bool {
				return strings.TrimSpace(m.aiModel.Get()) != ""
			})
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
						myui.Text("模型").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()), s.NoShrink(true))
						myui.Show(hasSelectedModel, func() {
							var modelBadgeSt s.Attr
							if smartisan {
								modelBadgeSt = s.Of(
									s.Height(24), s.Padding(0, 9), centerBoth, s.Gap(6),
									smMiniTagAttr(true, smAccent, smAccentSoft, 6.5),
								)
							} else {
								modelBadgeSt = s.Of(
									s.Height(24), s.Padding(0, 9), s.Radius(999), centerBoth, s.Gap(5),
									s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
								)
							}
							myui.Row().Style(modelBadgeSt).Children(func() {
								if smartisan {
									renderStatusLed(smAccent, 5.5, true)
								} else {
									myui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(colArcControlOn), s.NoShrink(true))
								}
								modelTextCol := colTextPrimary
								if smartisan {
									modelTextCol = smAccent
								}
								myui.Text(m.aiModel).Style(
									s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(modelTextCol), s.SingleLine(true),
								)
							})
						})
					})
					renderArcActionButton(ArcActionButtonSpec{
						State:        m.aiModelsState,
						Variant:      ArcBtnSecondary,
						Height:       30,
						PaddingX:     13,
						FontSize:     12,
						IconSize:     12.5,
						IdleIcon:     icoRefresh,
						IdleLabel:    "获取模型",
						PendingLabel: "获取中…",
						SuccessLabel: "已获取",
						ErrorLabel:   "获取失败",
						OnClick: func() {
							m.FetchAIModels()
						},
					})
				})

				// 拉取模型错误提示
				myui.Show(func() bool { return strings.TrimSpace(m.aiModelsErr.Get()) != "" }, func() {
					myui.Text(m.aiModelsErr).Style(s.FontSize(11.5), s.TextColor(colAccentRed))
				})

				// 点击获取模型后展开：内置快速搜索条 + 定高可滚动全量模型单选面板
				myui.Show(hasFetchedModels, func() {
					var panelWrapSt s.Attr
					if smartisan {
						panelWrapSt = s.Of(
							s.Width(s.Fill), s.Overflow(s.Clip),
							smCardAttr(true, 10),
							s.Enter(s.Opacity(0), s.Y(-4)),
							myui.Animate(trExpandPanel),
						)
					} else {
						panelWrapSt = s.Of(
							s.Width(s.Fill), s.Radius(10), s.Overflow(s.Clip),
							s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
							s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow}),
							s.Enter(s.Opacity(0), s.Y(-4)),
							myui.Animate(trExpandPanel),
						)
					}
					myui.Column().Style(panelWrapSt).Children(func() {
						// 顶部快速搜索栏 + 命中计数徽标
						if smartisan {
							myui.Row().Style(
								s.Width(s.Fill), s.Padding(7, 10),
								smChromeTopAttr(true),
								s.Align(s.Center), s.Gap(8),
							).Children(func() {
								myui.Row().Style(
									s.Grow(1), s.MinWidth(0), s.Height(30), s.Padding(0, 9),
									smInputAttr(true, 7.5),
									s.Align(s.Center), s.Gap(7),
								).Children(func() {
									myui.Icon(icoSearch).Style(s.Width(13), s.Height(13), s.TextColor(smTextMuted), s.NoShrink(true))
									myui.TextInputBase(m.aiModelFilter).
										Placeholder("搜索模型…").
										Style(
											s.Grow(1), s.MinWidth(0), s.Height(24), s.Padding(0),
											s.FontSize(12.5), s.TextColor(smText), s.Background(s.Transparent),
										)
									myui.Show(hasModelFilter, func() {
										myui.Row().Style(
											s.Width(18), s.Height(18), s.Radius(5), centerBoth, s.NoShrink(true),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(smCardHover)),
											s.Pressed(s.Scale(0.9)),
											myui.Animate(trTactile),
										).Tooltip("清空搜索").OnClick(func() {
											m.aiModelFilter.Set("")
										}).Children(func() {
											myui.Icon(icoClose).Style(s.Width(10.5), s.Height(10.5), s.TextColor(smTextMuted))
										})
									})
								})
								myui.Row().Style(
									s.Height(22), s.Padding(0, 8), centerBoth, s.NoShrink(true),
									smMiniTagAttr(true, smTextSec, smCardElevated, 6),
								).Children(func() {
									myui.Text(func() string {
										total := len(m.aiAvailableModels.Get())
										shown := len(visibleModels.Get())
										if strings.TrimSpace(m.aiModelFilter.Get()) != "" {
											return strconv.Itoa(shown) + " / " + strconv.Itoa(total)
										}
										return strconv.Itoa(total) + " 个模型"
									}).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(smTextSec))
								})
							})
						} else {
							myui.Row().Style(
								s.Width(s.Fill), s.Height(38), s.Padding(0, 10, 0, 12),
								s.Background(colMetaCardBg),
								s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorderSubtle),
								s.Align(s.Center), s.Gap(8),
							).Children(func() {
								myui.Icon(icoSearch).Style(s.Width(13), s.Height(13), s.TextColor(colTextMuted), s.NoShrink(true))
								myui.TextInputBase(m.aiModelFilter).
									Placeholder("搜索模型…").
									Style(
										s.Grow(1), s.MinWidth(0), s.Height(28), s.Padding(0),
										s.FontSize(12.5), s.TextColor(colTextPrimary), s.Background(s.Transparent),
									)
								myui.Show(hasModelFilter, func() {
									myui.Row().Style(
										s.Width(20), s.Height(20), s.Radius(999), centerBoth, s.NoShrink(true),
										s.Cursor(s.CursorPointer),
										s.Background(colSubtleBg),
										s.Hover(s.Background(colRowHover)),
										s.Pressed(s.Scale(0.9)),
										myui.Animate(trTactile),
									).Tooltip("清空搜索").OnClick(func() {
										m.aiModelFilter.Set("")
									}).Children(func() {
										myui.Icon(icoClose).Style(s.Width(10.5), s.Height(10.5), s.TextColor(colTextMuted))
									})
								})
								myui.Row().Style(
									s.Height(21), s.Padding(0, 8), s.Radius(999), centerBoth, s.NoShrink(true),
									s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorderSubtle),
								).Children(func() {
									myui.Text(func() string {
										total := len(m.aiAvailableModels.Get())
										shown := len(visibleModels.Get())
										if strings.TrimSpace(m.aiModelFilter.Get()) != "" {
											return strconv.Itoa(shown) + " / " + strconv.Itoa(total)
										}
										return strconv.Itoa(total) + " 个模型"
									}).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
								})
							})
						}

						// 定高可滚动模型单选列表
						myui.Show(hasVisibleModels, func() {
							smRadioOn := s.Of(
								s.Width(16), s.Height(16), s.Radius(999), centerBoth, s.NoShrink(true),
								myui.GradientFill(myui.LinearGradient{From: smAccent, To: smAccentBot, Angle: 180}),
								s.BorderWidth(0.75), s.BorderColor(s.RGBA(0, 0, 0, 0.16)),
								s.Shadow(
									s.BoxShadow{X: 0, Y: 0.8, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true},
									s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: smSwLedGlow},
								),
							)
							smRadioOff := s.Of(
								s.Width(16), s.Height(16), s.Radius(999), centerBoth, s.NoShrink(true),
								s.Background(smInputBg),
								s.BorderWidth(1), s.BorderColor(smInputBorder),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: smInputInset, Inset: true}),
							)
							myui.ScrollView().Style(
								s.Width(s.Fill),
								s.Height(func() s.Length { return s.Px(modelListHeight.Get()) }),
								s.Background(uiCardBg()),
							).Children(func() {
								myui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(2)).Children(func() {
									myui.For(visibleModels, func(id string) string { return id }, func(modelID string) {
										mid := modelID
										isSelected := myui.NewMemo(func() bool {
											return strings.TrimSpace(m.aiModel.Get()) == mid
										})
										selBg := uiRowSelectedBg()
										selBdr := colBorder
										if smartisan {
											selBdr = smBorderStrong
										}
										myui.Row().Style(
											s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Radius(7),
											s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
											s.Cursor(s.CursorPointer),
											s.Background(func() s.Color {
												if isSelected.Get() {
													return selBg
												}
												return s.Transparent
											}),
											s.BorderWidth(1),
											s.BorderColor(func() s.Color {
												if isSelected.Get() {
													return selBdr
												}
												return s.Transparent
											}),
											s.Hover(s.Background(uiRowHoverBg())),
											myui.Animate(trTactile),
										).OnClick(func() {
											m.aiModel.Set(mid)
										}).Children(func() {
											myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
												// 精致单选指示环（拟物：微凹圆槽 + 工业蓝立体圆钮；简约：主题单色圆点）
												if smartisan {
													myui.Row().Style(
														s.Dynamic(func() s.Attr {
															if isSelected.Get() {
																return smRadioOn
															}
															return smRadioOff
														}),
													).Children(func() {
														myui.Show(isSelected, func() {
															myui.Icon(icoCheck).Style(s.Width(10), s.Height(10), s.TextColor(s.Hex("#FFFFFF")))
														})
													})
												} else {
													myui.Row().Style(
														s.Width(16), s.Height(16), s.Radius(999), centerBoth, s.NoShrink(true),
														s.Background(func() s.Color {
															if isSelected.Get() {
																return colArcControlOn
															}
															return s.Transparent
														}),
														s.BorderWidth(1.25),
														s.BorderColor(func() s.Color {
															if isSelected.Get() {
																return colArcControlOn
															}
															return colBorderStrong
														}),
														myui.Animate(trTactile),
													).Children(func() {
														myui.Show(isSelected, func() {
															myui.Icon(icoCheck).Style(s.Width(10), s.Height(10), s.TextColor(colArcControlGlyph))
														})
													})
												}

												myui.Text(mid).Style(
													s.Grow(1), s.MinWidth(0), s.SingleLine(true),
													s.FontSize(12.5),
													s.FontWeight(func() s.Weight {
														if isSelected.Get() {
															return s.Semibold
														}
														return s.Regular
													}),
													s.TextColor(func() s.Color {
														if smartisan {
															if isSelected.Get() {
																return smAccent
															}
															return smText
														}
														return colTextPrimary
													}),
												)
											})

											myui.Show(isSelected, func() {
												var curTagSt s.Attr
												curTagFg := colTextSecondary
												if smartisan {
													curTagSt = s.Of(
														s.Height(20), s.Padding(0, 7), centerBoth, s.NoShrink(true),
														smMiniTagAttr(true, smAccent, smAccentSoft, 5.5),
													)
													curTagFg = smAccent
												} else {
													curTagSt = s.Of(
														s.Height(20), s.Padding(0, 7), s.Radius(999), centerBoth, s.NoShrink(true),
														s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
													)
												}
												myui.Row().Style(curTagSt).Children(func() {
													myui.Text("当前").Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(curTagFg))
												})
											})
										})
									})
								})
							})
						}, func() {
							// 无搜索命中空态（支持一键采用输入值或清空筛选）
							myui.Column().Style(
								s.Width(s.Fill), s.Height(100), centerBoth, s.Gap(10),
								s.Background(uiCardBg()),
							).Children(func() {
								myui.Text("未找到匹配的模型").Style(s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
								myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
									var emptyBtnSt, emptyClearSt s.Attr
									if smartisan {
										emptyBtnSt = s.Of(secondaryBtnAttr(), s.Height(26), s.Padding(0, 11), centerBoth)
										emptyClearSt = s.Of(secondaryBtnAttr(), s.Height(26), s.Padding(0, 10), centerBoth)
									} else {
										emptyBtnSt = s.Of(secondaryBtnAttr(), s.Height(26), s.Padding(0, 11), s.Radius(999), centerBoth)
										emptyClearSt = s.Of(secondaryBtnAttr(), s.Height(26), s.Padding(0, 10), s.Radius(999), centerBoth)
									}
									myui.Show(hasModelFilter, func() {
										myui.Row().Style(emptyBtnSt).OnClick(func() {
											if custom := strings.TrimSpace(m.aiModelFilter.Peek()); custom != "" {
												m.aiModel.Set(custom)
											}
										}).Children(func() {
											myui.Text("使用该模型名").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
										})
									})
									myui.Row().Style(emptyClearSt).OnClick(func() {
										m.aiModelFilter.Set("")
									}).Children(func() {
										myui.Text("清空搜索").Style(s.FontSize(11.5), s.TextColor(uiTextSecondaryCol()))
									})
								})
							})
						})
					})
				})
			})
		})

		// 3. 测试与保存状态反馈条
		myui.Show(func() bool { return strings.TrimSpace(m.aiTestErr.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Padding(9, 12), s.Radius(8),
				s.Background(colDangerSoft), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
			).Children(func() {
				myui.Text(m.aiTestErr).Style(s.FontSize(12), s.TextColor(colAccentRed))
			})
		})
		myui.Show(func() bool { return strings.TrimSpace(m.aiTestMsg.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Padding(9, 12), s.Radius(10), s.Align(s.Center), s.Gap(6),
				s.Background(colArcSuccessBg), s.BorderWidth(1), s.BorderColor(colArcSuccessBorder),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.TextColor(colArcSuccessIcon))
				myui.Text(m.aiTestMsg).Style(s.FontSize(12), s.TextColor(colArcSuccessFg))
			})
		})

		// 4. 底部操作按钮（Arc 状态过渡胶囊）
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(10)).Children(func() {
			renderArcActionButton(ArcActionButtonSpec{
				State:        m.aiTestState,
				Variant:      ArcBtnSecondary,
				Height:       35,
				PaddingX:     16,
				FontSize:     13,
				IconSize:     13.5,
				IdleLabel:    "测试连接",
				PendingLabel: "测试中…",
				SuccessLabel: "连接成功",
				ErrorLabel:   "连接失败",
				OnClick: func() {
					m.TestAIConnection()
				},
			})

			renderArcActionButton(ArcActionButtonSpec{
				State:        m.aiSaveState,
				Variant:      ArcBtnPrimary,
				Height:       35,
				PaddingX:     18,
				FontSize:     13,
				IconSize:     13.5,
				IdleLabel:    "保存配置",
				PendingLabel: "保存中…",
				SuccessLabel: "已保存",
				ErrorLabel:   "保存失败",
				OnClick: func() {
					m.SaveAIConfig()
				},
			})
		})
	})
}

func renderSettingsAIGeneralPane(m *MailModel) {
	smartisan := isSmartisanUI()
	myui.Column().Style(
		s.Width(s.Fill), s.Gap(16),
		s.Enter(s.Opacity(0), s.Y(4)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 1. 通用 AI 摘要偏好（修改即自动生效，跨供应商共享）
		renderSettingsCard(func() {
			renderSettingsRow("摘要输出语言", "控制 AI 邮件摘要的默认生成语言", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("跟随邮件", func() bool { return m.aiLanguage.Get() == "auto" }, func() {
						m.aiLanguage.Set("auto")
						m.SavePrefs()
					})
					renderSettingsSegmentOption("简体中文", func() bool { return m.aiLanguage.Get() == "zh" }, func() {
						m.aiLanguage.Set("zh")
						m.SavePrefs()
					})
					renderSettingsSegmentOption("English", func() bool { return m.aiLanguage.Get() == "en" }, func() {
						m.aiLanguage.Set("en")
						m.SavePrefs()
					})
				})
			})
			renderSettingsDivider()
			renderSettingsRow("摘要风格", "选择要点详略与重点偏好", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("精炼要点", func() bool { return m.aiStyle.Get() == "concise" }, func() {
						m.aiStyle.Set("concise")
						m.SavePrefs()
					})
					renderSettingsSegmentOption("行动待办", func() bool { return m.aiStyle.Get() == "action" }, func() {
						m.aiStyle.Set("action")
						m.SavePrefs()
					})
					renderSettingsSegmentOption("详细解读", func() bool { return m.aiStyle.Get() == "detailed" }, func() {
						m.aiStyle.Set("detailed")
						m.SavePrefs()
					})
				})
			})
			renderSettingsDivider()
			renderSettingsRow("阅读邮件自动展开摘要", "选中新邮件时自动调用已配置的 AI 生成要点", func() {
				renderSettingsToggle(m.aiAutoSummary, func(v bool) {
					m.aiAutoSummary.Set(v)
					m.SavePrefs()
				})
			})
		})

		// 2. 自定义补充指令（独立保存，与模型供应商配置解耦）
		renderSettingsCard(func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 14, 0), s.Gap(10)).Children(func() {
				myui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					myui.Text("自定义补充指令（可选）").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					myui.Text("生成邮件摘要时附加的个性化要求，对所有模型供应商通用").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
				})
				promptArea := myui.TextAreaBase(m.aiCustomPrompt).
					Placeholder("例如：重点提取截止日期、金额数字和需要我回复的待办事项")
				if smartisan {
					promptArea.Style(
						s.Width(s.Fill),
						s.Height(92),
						s.Padding(10, 12),
						smTextAreaAttr(true, 9),
						s.FontSize(13),
						s.LineHeight(1.55),
						s.TextColor(smText),
					)
				} else {
					promptArea.Style(
						s.Width(s.Fill),
						s.Height(92),
						s.Padding(10, 12),
						s.Radius(9),
						s.Background(colCardBg),
						s.BorderWidth(1),
						s.BorderColor(colBorder),
						s.FontSize(13),
						s.LineHeight(1.55),
						s.TextColor(colTextPrimary),
					)
				}
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
					renderArcActionButton(ArcActionButtonSpec{
						State:        m.aiPromptSaveState,
						Variant:      ArcBtnPrimary,
						Height:       33,
						PaddingX:     16,
						FontSize:     12.5,
						IconSize:     13,
						IdleLabel:    "保存指令",
						SuccessLabel: "已保存",
						OnClick: func() {
							m.SaveAICustomPrompt()
						},
					})
				})
			})
		})
	})
}

func renderSettingsAICLIPane(m *MailModel) {
	smartisan := isSmartisanUI()
	isEnabled := myui.NewMemo(func() bool {
		return store.NormalizeCLIAccessMode(m.cliAccessMode.Get()) != store.CLIAccessOff
	})
	hasErr := myui.NewMemo(func() bool {
		return strings.TrimSpace(m.cliStatusErr.Get()) != ""
	})

	myui.Column().Style(
		s.Width(s.Fill), s.Gap(16),
		s.Enter(s.Opacity(0), s.Y(4)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 1. 权限档位控制卡片（默认关闭，开启建链、关闭删链）
		renderSettingsCard(func() {
			renderSettingsRow("本地 CLI 访问权限", "默认彻底关闭；仅开启后监听 127.0.0.1 随机端口并创建 plume 命令软链，关闭时自动移除软链", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("关闭", func() bool {
						return store.NormalizeCLIAccessMode(m.cliAccessMode.Get()) == store.CLIAccessOff
					}, func() {
						m.SetCLIAccessMode(store.CLIAccessOff)
					})
					renderSettingsSegmentOption("仅读取与同步", func() bool {
						return store.NormalizeCLIAccessMode(m.cliAccessMode.Get()) == store.CLIAccessReadOnly
					}, func() {
						m.SetCLIAccessMode(store.CLIAccessReadOnly)
					})
					renderSettingsSegmentOption("允许整理与建规则", func() bool {
						return store.NormalizeCLIAccessMode(m.cliAccessMode.Get()) == store.CLIAccessOrganize
					}, func() {
						m.SetCLIAccessMode(store.CLIAccessOrganize)
					})
				})
			})
			renderSettingsDivider()
			myui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 14, 0), s.Gap(8)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					if smartisan {
						myui.Show(isEnabled, func() {
							renderStatusLed(colAccentGreen, 7, true)
						}, func() {
							renderStatusLed(smTextMuted, 7, false)
						})
					} else {
						myui.Box().Style(
							s.Width(7), s.Height(7), s.Radius(999), s.NoShrink(true),
							s.Background(func() s.Color {
								if isEnabled.Get() {
									return colAccentGreen
								}
								return colTextMuted
							}),
						)
					}
					myui.Text(m.cliStatusText).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(12.5), s.LineHeight(1.45),
						s.TextColor(func() s.Color {
							if isEnabled.Get() {
								return uiTextPrimaryCol()
							}
							return uiTextMutedCol()
						}),
					)
				})

				myui.Show(hasErr, func() {
					myui.Text(m.cliStatusErr).Style(
						s.Width(s.Fill), s.FontSize(12), s.LineHeight(1.45), s.TextColor(colAccentRed),
					)
				})
			})
		})

		// 2. 能力边界与快速示例卡片
		renderSettingsCard(func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 14, 0), s.Gap(10)).Children(func() {
				myui.Text("安全边界与常用命令（专为本地 AI 整理邮件设计）").Style(
					s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()),
				)
				myui.Text("• 仅读取与同步：开放 status / accounts / folders / sync（含 --all 全量同步）/ list / search / show / rules list，不含邮箱密码或 OAuth 令牌。").Style(
					s.FontSize(12), s.LineHeight(1.5), s.TextColor(uiTextSecondaryCol()),
				)
				myui.Text("• 允许整理与建规则：额外开放 folder create|rename / move / archive / mark / trash / restore / rules add|toggle|apply|delete，批量动作均支持 --dry-run 预演。").Style(
					s.FontSize(12), s.LineHeight(1.5), s.TextColor(uiTextSecondaryCol()),
				)
				myui.Text("• 永不开放高危动作：CLI 严禁发送邮件、读写草稿、永久删除邮件或增删账号。").Style(
					s.FontSize(12), s.LineHeight(1.5), s.TextColor(uiTextMutedCol()),
				)
				myui.Row().Style(
					s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
					s.Background(uiSubtleBg()), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
				).Children(func() {
					myui.Text("plume sync --all --json && plume list --folder INBOX --limit 100 --json").Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(uiTextPrimaryCol()),
					)
					myui.Row().Style(s.Of(secondaryBtnAttr(), s.Height(26), s.Padding(0, 10), centerBoth)).OnClick(func() {
						m.CopyToClipboard("plume sync --all --json && plume list --folder INBOX --limit 100 --json", "CLI 示例命令")
					}).Children(func() {
						myui.Text("复制命令").Style(s.FontSize(11.5), s.TextColor(uiTextSecondaryCol()))
					})
				})
			})
		})
	})
}

// renderSettingsStorageTab 存储与空间清理中心：本地缓存/日志清理 + 远端大文件/附件/全部邮件/按时间段深度清理。
func renderSettingsStorageTab(m *MailModel) {
	smartisan := isSmartisanUI()
	summary := myui.NewMemoFunc(func() mail.CleanupSummary {
		return m.CleanupSummaryNow()
	}, nil)

	candidates := myui.NewMemoFunc(func() []mail.CleanupCandidate {
		list := summary.Get().Candidates
		if len(list) > 80 {
			return list[:80]
		}
		return list
	}, nil)

	type cleanupSelStat struct {
		count int
		bytes int64
	}
	selectedStats := myui.NewMemo(func() cleanupSelStat {
		sel := m.cleanupSelectedIDs.Get()
		var st cleanupSelStat
		for _, c := range summary.Get().Candidates {
			if sel[c.Message.ID] {
				st.count++
				st.bytes += c.EstimatedBytes
			}
		}
		return st
	})

	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		// 1. 本地磁盘占用概览与一键清理
		renderSettingsCard(func() {
			renderSettingsRow("本地邮件缓存", "清理离线邮件和预览文件，保留本地草稿及其附件", func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Text(func() string {
						st := m.storageStats.Get()
						return mail.FormatByteSize(st.CacheBytes)
					}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
					myui.Row().Style(
						secondaryBtnAttr(),
						s.Height(30),
						s.Padding(0, 11),
						s.Gap(5),
						centerBoth,
					).OnClick(func() {
						m.OpenLocalCacheDir()
					}).Children(func() {
						myui.Icon(icoFolder).Style(s.Width(12.5), s.Height(12.5), s.TextColor(uiTextSecondaryCol()))
						myui.Text("打开目录").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					})
					renderArcActionButton(ArcActionButtonSpec{
						State:        m.cacheClearState,
						Variant:      ArcBtnSecondary,
						Height:       30,
						PaddingX:     13,
						FontSize:     12,
						IconSize:     12.5,
						IdleLabel:    "清空缓存",
						SuccessLabel: "已清空",
						OnClick: func() {
							m.ClearLocalCacheNow()
						},
					})
				})
			})
			renderSettingsDivider()
			renderSettingsRow("运行日志", "清理本机历史调试与诊断日志文件", func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Text(func() string {
						st := m.storageStats.Get()
						return mail.FormatByteSize(st.LogBytes)
					}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
					myui.Row().Style(
						secondaryBtnAttr(),
						s.Height(30),
						s.Padding(0, 11),
						s.Gap(5),
						centerBoth,
					).OnClick(func() {
						m.OpenLocalLogsDir()
					}).Children(func() {
						myui.Icon(icoFolder).Style(s.Width(12.5), s.Height(12.5), s.TextColor(uiTextSecondaryCol()))
						myui.Text("打开目录").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					})
					renderArcActionButton(ArcActionButtonSpec{
						State:        m.logClearState,
						Variant:      ArcBtnSecondary,
						Height:       30,
						PaddingX:     13,
						FontSize:     12,
						IconSize:     12.5,
						IdleLabel:    "清理日志",
						SuccessLabel: "已清理",
						ErrorLabel:   "清理失败",
						OnClick: func() {
							m.ClearLocalLogsNow()
						},
					})
				})
			})
		})

		// 2. 邮箱空间深度清理筛选器
		myui.Column().Style(
			s.Width(s.Fill), s.Padding(16, 18), s.Gap(14),
			smCardAttr(smartisan, 11.5),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Column().Style(s.Gap(2)).Children(func() {
					myui.Text("邮箱空间清理").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
					myui.Text("按大文件、附件、时间范围精准筛选并清理远端邮件，彻底释放邮箱配额").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
				})
			})

			// 目标邮箱筛选
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				myui.Text("目标邮箱").Style(s.Width(60), s.FontSize(12), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
				renderCleanupChip("全部邮箱", func() bool { return m.cleanupAccountID.Get() == "" }, func() {
					m.cleanupAccountID.Set("")
					m.cleanupSelectedIDs.Set(map[string]bool{})
					m.cleanupConfirmPerm.Set(false)
				})
				myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(ac mail.AccountConfig) {
					aid := ac.ID
					lbl := accountSidebarTitle(ac)
					renderCleanupChip(lbl, func() bool { return m.cleanupAccountID.Get() == aid }, func() {
						m.cleanupAccountID.Set(aid)
						m.cleanupSelectedIDs.Set(map[string]bool{})
						m.cleanupConfirmPerm.Set(false)
					})
				})
			})

			// 清理模式（4 大维度）
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				myui.Text("清理类型").Style(s.Width(60), s.FontSize(12), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
				modes := []struct {
					mode  mail.CleanupMode
					label string
				}{
					{mail.CleanupModeLarge, "大文件邮件"},
					{mail.CleanupModeAttachments, "所有含附件邮件"},
					{mail.CleanupModeAll, "所有邮件"},
					{mail.CleanupModeTrashSpam, "废纸篓与垃圾邮件"},
				}
				for _, item := range modes {
					cm := item.mode
					renderCleanupChip(item.label, func() bool { return m.cleanupMode.Get() == cm }, func() {
						m.cleanupMode.Set(cm)
						m.cleanupSelectedIDs.Set(map[string]bool{})
						m.cleanupConfirmPerm.Set(false)
					})
				}
			})

			// 大文件阈值（仅在「大文件邮件」模式显示）
			myui.Show(func() bool { return m.cleanupMode.Get() == mail.CleanupModeLarge }, func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
					myui.Text("体积阈值").Style(s.Width(60), s.FontSize(12), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
					for _, mb := range []int{1, 5, 10, 20} {
						v := mb
						renderCleanupChip("大于 "+strconv.Itoa(v)+" MB", func() bool { return m.cleanupMinSizeMB.Get() == v }, func() {
							m.cleanupMinSizeMB.Set(v)
							m.cleanupSelectedIDs.Set(map[string]bool{})
							m.cleanupConfirmPerm.Set(false)
						})
					}
				})
			})

			// 按时间范围筛选
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				myui.Text("时间范围").Style(s.Width(60), s.FontSize(12), s.TextColor(uiTextMutedCol()), s.NoShrink(true))
				times := []struct {
					days  int
					label string
				}{
					{0, "全部时间"},
					{30, "1 个月前"},
					{90, "3 个月前"},
					{180, "6 个月前"},
					{365, "1 年前"},
				}
				for _, t := range times {
					d := t.days
					renderCleanupChip(t.label, func() bool { return m.cleanupOlderDays.Get() == d }, func() {
						m.cleanupOlderDays.Set(d)
						m.cleanupSelectedIDs.Set(map[string]bool{})
						m.cleanupConfirmPerm.Set(false)
					})
				}
			})

			// 跳过红旗保护开关 + 全选/反选统计栏
			renderSettingsDivider()
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
					renderSettingsToggle(m.cleanupSkipStarred, func(v bool) {
						m.cleanupSkipStarred.Set(v)
						m.cleanupSelectedIDs.Set(map[string]bool{})
						m.cleanupConfirmPerm.Set(false)
					})
					myui.Text("保护红旗重要邮件（不参与清理）").Style(s.FontSize(12.5), s.TextColor(uiTextSecondaryCol()))
				})

				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Text(func() string {
						sum := summary.Get()
						return "共命中 " + strconv.Itoa(sum.TotalCount) + " 封 · 约 " + mail.FormatByteSize(sum.TotalBytes)
					}).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))

					myui.Row().Style(secondaryBtnAttr(), s.Height(26), s.Padding(0, 10), centerBoth).OnClick(func() {
						st := selectedStats.Peek()
						if st.count > 0 && st.count >= summary.Peek().TotalCount {
							m.SelectAllCleanupCandidates(false)
						} else {
							m.SelectAllCleanupCandidates(true)
						}
					}).Children(func() {
						myui.Text(func() string {
							st := selectedStats.Get()
							if st.count > 0 && st.count >= summary.Get().TotalCount {
								return "取消全选"
							}
							return "全选"
						}).Style(s.FontSize(11.5), s.TextColor(uiTextPrimaryCol()))
					})
				})
			})

			// 3. 命中候选邮件列表（支持逐封勾选）
			myui.Show(func() bool { return summary.Get().TotalCount == 0 }, func() {
				var emptyCleanSt s.Attr
				if smartisan {
					emptyCleanSt = s.Of(s.Width(s.Fill), s.Padding(28, 16), centerBoth, smWellAttr(true, 10))
				} else {
					emptyCleanSt = s.Of(
						s.Width(s.Fill), s.Padding(28, 16), s.Radius(10), centerBoth,
						s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorderSubtle),
					)
				}
				myui.Row().Style(emptyCleanSt).Children(func() {
					myui.Text("当前筛选条件下没有需要清理的邮件").Style(s.FontSize(12.5), s.TextColor(uiTextMutedCol()))
				})
			}, func() {
				var candScrollSt s.Attr
				if smartisan {
					candScrollSt = s.Of(
						s.Width(s.Fill),
						s.Height(230),
						smInputAttr(true, 10),
					)
				} else {
					candScrollSt = s.Of(
						s.Width(s.Fill),
						s.Height(230),
						s.Radius(10),
						s.Background(colCardBg),
						s.BorderWidth(1),
						s.BorderColor(colBorderSubtle),
					)
				}
				smChkOn := s.Of(
					s.Width(16), s.Height(16), s.Radius(4.5), centerBoth, s.NoShrink(true),
					myui.GradientFill(myui.LinearGradient{From: smAccent, To: smAccentBot, Angle: 180}),
					s.BorderWidth(0.75), s.BorderColor(s.RGBA(0, 0, 0, 0.16)),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 0.8, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true},
						s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smSwLedGlow},
					),
				)
				smChkOff := s.Of(
					s.Width(16), s.Height(16), s.Radius(4.5), centerBoth, s.NoShrink(true),
					s.Background(smInputBg),
					s.BorderWidth(1), s.BorderColor(smInputBorder),
					s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: smInputInset, Inset: true}),
				)
				myui.ScrollView().Style(candScrollSt).Children(func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(4)).Children(func() {
						myui.For(candidates, func(c mail.CleanupCandidate) string { return c.Message.ID }, func(cand mail.CleanupCandidate) {
							item := cand
							msgID := item.Message.ID
							isChecked := myui.NewMemo(func() bool { return m.cleanupSelectedIDs.Get()[msgID] })
							shortDate, _, _ := mail.FormatMessageTimes(item.Message.Date)
							myui.Row().Style(
								s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Align(s.Center), s.Gap(10),
								s.Cursor(s.CursorPointer),
								s.Background(func() s.Color {
									if isChecked.Get() {
										if smartisan {
											return smCardSelected
										}
										return colRowSelected
									}
									return s.Transparent
								}),
								s.Hover(s.Background(uiRowHoverBg())),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.ToggleCleanupSelect(msgID)
							}).Children(func() {
								// 勾选方框（拟物：未选微凹方槽 / 选中工业蓝立体勾；简约：Arc 单色方框）
								if smartisan {
									myui.Row().Style(
										s.Dynamic(func() s.Attr {
											if isChecked.Get() {
												return smChkOn
											}
											return smChkOff
										}),
									).Children(func() {
										myui.Show(isChecked, func() {
											myui.Icon(icoCheck).Style(s.Width(11), s.Height(11), s.TextColor(s.Hex("#FFFFFF")))
										})
									})
								} else {
									myui.Row().Style(
										s.Width(16), s.Height(16), s.Radius(4), centerBoth, s.NoShrink(true),
										s.Background(func() s.Color {
											if isChecked.Get() {
												return colArcControlOn
											}
											return colMetaCardBg
										}),
										s.BorderWidth(1),
										s.BorderColor(func() s.Color {
											if isChecked.Get() {
												return colArcControlOn
											}
											return colBorderStrong
										}),
										myui.Animate(trTactile),
									).Children(func() {
										myui.Show(isChecked, func() {
											myui.Icon(icoCheck).Style(s.Width(11), s.Height(11), s.TextColor(colArcControlGlyph))
										})
									})
								}

								myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									myui.Text(item.Message.Subject).Style(
										s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()), s.SingleLine(true),
									)
									myui.Text(item.Message.FromName + " · " + shortDate).Style(
										s.FontSize(11.5), s.TextColor(uiTextMutedCol()), s.SingleLine(true),
									)
								})

								myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
									if item.AttachCount > 0 {
										var attTagSt s.Attr
										if smartisan {
											attTagSt = s.Of(
												s.Height(19), s.Padding(0, 6), centerBoth,
												smMiniTagAttr(true, smTextSec, smCardElevated, 4.5),
											)
										} else {
											attTagSt = s.Of(
												s.Height(18), s.Padding(0, 6), s.Radius(4), centerBoth,
												s.Background(colSubtleBg),
											)
										}
										myui.Row().Style(attTagSt).Children(func() {
											myui.Text(strconv.Itoa(item.AttachCount) + " 附件").Style(s.FontSize(10.5), s.TextColor(uiTextSecondaryCol()))
										})
									}
									sizeCol := colAccentIndigo
									if smartisan {
										sizeCol = smAccent
									}
									myui.Text(mail.FormatByteSize(item.EstimatedBytes)).Style(
										s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(sizeCol),
									)
								})
							})
						})
					})
				})
			})

			// 4. 清理执行栏（进度 + 移至废纸篓 + 二次确认彻底删除）
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
				myui.Text(func() string {
					if m.cleanupRunning.Get() {
						return m.cleanupProgressText.Get()
					}
					st := selectedStats.Get()
					if st.count == 0 {
						return "请勾选需要清理的邮件"
					}
					return "已选 " + strconv.Itoa(st.count) + " 封 · 预计释放 " + mail.FormatByteSize(st.bytes)
				}).Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))

				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					renderArcActionButton(ArcActionButtonSpec{
						State:        m.cleanupTrashState,
						Variant:      ArcBtnSecondary,
						Height:       33,
						PaddingX:     15,
						FontSize:     12.5,
						IconSize:     13,
						IdleLabel:    "移至废纸篓",
						PendingLabel: "清理中…",
						SuccessLabel: "已清理",
						ErrorLabel:   "清理失败",
						OnClick: func() {
							m.ExecuteCleanup(false)
						},
					})

					var permDelSt s.Attr
					if smartisan {
						permDelSt = s.Of(
							s.Height(33), s.Padding(0, 15), centerBoth, s.Gap(5),
							s.Cursor(s.CursorPointer),
							smPrimaryButtonAttr(true, "danger", 8, true),
						)
					} else {
						permDelSt = s.Of(
							s.Height(33), s.Padding(0, 15), s.Radius(999), centerBoth, s.Gap(5),
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if m.cleanupConfirmPerm.Get() {
									return colAccentRed
								}
								return colArcErrorBg
							}),
							s.BorderWidth(1),
							s.BorderColor(colArcErrorBorder),
							s.Pressed(s.Scale(0.96)),
							myui.Animate(trTactile),
						)
					}
					myui.Row().Style(permDelSt).OnClick(func() {
						m.ExecuteCleanup(true)
					}).Children(func() {
						myui.Icon(icoTrash).Style(
							s.Width(13), s.Height(13),
							s.TextColor(func() s.Color {
								if smartisan || m.cleanupConfirmPerm.Get() {
									return s.Hex("#FFFFFF")
								}
								return colAccentRed
							}),
						)
						myui.Text(func() string {
							if m.cleanupConfirmPerm.Get() {
								return "再次点击确认永久删除"
							}
							return "彻底删除释放空间"
						}).Style(
							s.FontSize(12.5),
							s.FontWeight(func() s.Weight {
								if smartisan {
									return s.Semibold
								}
								return s.Medium
							}),
							s.TextColor(func() s.Color {
								if smartisan || m.cleanupConfirmPerm.Get() {
									return s.Hex("#FFFFFF")
								}
								return colAccentRed
							}),
						)
					})
				})
			})
		})
	})
}

func renderCleanupChip(label string, active func() bool, onClick func()) {
	renderArcChip(label, active, onClick)
}

func renderSettingsAccountsTab(m *MailModel) {
	smartisan := isSmartisanUI()
	myui.DynamicOn(m.settingsAccountsMode.Get, func(mode string) {
		switch mode {
		case "add":
			myui.Column().Style(
				s.Width(s.Fill),
				s.Enter(s.Opacity(0), s.Y(4)),
				myui.Animate(trReaderEnter),
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill), s.Padding(16, 24, 0, 24),
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
				).Children(func() {
					myui.Row().Style(
						secondaryBtnAttr(), s.Height(30), s.Padding(0, 12),
						centerBoth, s.Gap(6), s.Cursor(s.CursorPointer),
					).OnClick(func() {
						m.cancelPendingIMAPOp()
						m.settingsAccountsMode.Set("")
					}).Children(func() {
						myui.Icon(icoArrowLeft).Style(s.Width(13), s.Height(13), s.TextColor(uiTextSecondaryCol()))
						myui.Text("返回邮箱列表").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					})

					myui.Text(func() string {
						if m.isDemoMode.Get() {
							return "当前尚未连接真实邮箱"
						}
						return "已连接 " + strconv.Itoa(len(m.accounts.Get())) + " 个邮箱"
					}).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
				})

				renderAddAccountPane(m)
			})

		case "edit":
			myui.Column().Style(
				s.Width(s.Fill),
				s.Enter(s.Opacity(0), s.Y(4)),
				myui.Animate(trReaderEnter),
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill), s.Padding(16, 24, 0, 24),
					s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12),
				).Children(func() {
					myui.Row().Style(
						secondaryBtnAttr(), s.Height(30), s.Padding(0, 12),
						centerBoth, s.Gap(6), s.Cursor(s.CursorPointer),
					).OnClick(func() {
						m.cancelPendingIMAPOp()
						m.settingsAccountsMode.Set("")
					}).Children(func() {
						myui.Icon(icoArrowLeft).Style(s.Width(13), s.Height(13), s.TextColor(uiTextSecondaryCol()))
						myui.Text("返回邮箱列表").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
					})

					myui.Row().Style(
						secondaryBtnAttr(), s.Height(30), s.Padding(0, 12),
						centerBoth, s.Gap(6), s.Cursor(s.CursorPointer),
					).OnClick(func() {
						if id := m.manageSelectedID.Peek(); id != "" && !m.isDemoMode.Peek() {
							m.RemoveAccount(id)
						}
					}).Children(func() {
						myui.Icon(icoTrash).Style(s.Width(13), s.Height(13), s.TextColor(colAccentRed))
						myui.Text("移除邮箱").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colAccentRed))
					})
				})

				renderEditAccountPane(m)
			})

		default:
			myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(14)).Children(func() {
				hasReal := myui.NewMemo(func() bool {
					return !m.isDemoMode.Get() && len(m.accounts.Get()) > 0
				})
				myui.Show(hasReal, func() {
					myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(ac mail.AccountConfig) {
							id := ac.ID
							myui.Row().Style(
								s.Width(s.Fill), s.Padding(12, 14),
								smCardAttr(smartisan, 11),
								s.Align(s.Center), s.Justify(s.SpaceBetween),
							).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
									renderProviderBadge(ac.Provider, 22)
									myui.Column().Style(s.Gap(1)).Children(func() {
										myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
											myui.Text(accountSidebarTitle(ac)).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
											if ac.IsDefault {
												if smartisan {
													myui.Row().Style(
														s.Height(18), s.Padding(0, 6), centerBoth, s.NoShrink(true),
														smMiniTagAttr(true, smAccent, smAccentSoft, 5),
													).Children(func() {
														myui.Text("默认").Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(smAccent))
													})
												} else {
													myui.Text("默认").Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
												}
											}
										})
										myui.Text(ac.Email).Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
									})
								})
								renderArcActionButton(ArcActionButtonSpec{
									Variant:   ArcBtnSecondary,
									Height:    29,
									PaddingX:  13,
									FontSize:  12,
									IdleLabel: "编辑",
									OnClick: func() {
										m.SelectManageAccount(id)
										m.settingsAccountsMode.Set("edit")
									},
								})
							})
						})
					})
				}, func() {
					myui.Text("暂未添加邮箱账号").Style(s.FontSize(13), s.TextColor(uiTextMutedCol()))
				})

				myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
					renderArcActionButton(ArcActionButtonSpec{
						Variant:   ArcBtnPrimary,
						Height:    35,
						PaddingX:  16,
						FontSize:  12.5,
						IconSize:  13.5,
						IdleIcon:  icoPlus,
						IdleLabel: "添加邮箱账号",
						OnClick: func() {
							m.StartAddAccount(mail.ProviderGmail)
							m.settingsAccountsMode.Set("add")
						},
					})
				})
			})
		}
	})
}

type paletteEntry struct {
	ID          string
	Group       string // "快捷操作" | "前往视图" | "最近邮件"
	Title       string
	Detail      string
	Keywords    string
	Shortcuts   []string // 如 ["⌘", "N"]
	Icon        *myui.SVG
	AvatarName  string // 邮件条目发件人姓名（非空时渲染头像圆标）
	AvatarEmail string
	SectionHead bool // 渲染时标记是否为所在分组的首项
}

func renderCommandPalette(m *MailModel) {
	// 关闭时自动清空检索词，保证每次 ⌘K 打开都清爽就绪
	myui.Watch(m.palette.Open.Get, func(open, _ bool) {
		if !open {
			m.palette.Query.Set("")
		}
	})

	myui.DialogBase(m.palette.Open, func(backdrop, panel myui.Element) {
		smartisan := isSmartisanUI()
		activeID := myui.NewSignal("")

		// 汇总所有可执行命令、快捷视图与邮件条目，并按关键词实时过滤与分组标记
		filtered := myui.NewMemoFunc(func() []paletteEntry {
			q := strings.ToLower(strings.TrimSpace(m.palette.Query.Get()))
			terms := strings.Fields(q)
			matches := func(e paletteEntry) bool {
				if len(terms) == 0 {
					return true
				}
				hay := strings.ToLower(e.Title + " " + e.Detail + " " + e.Keywords + " " + e.Group)
				for _, t := range terms {
					if !strings.Contains(hay, t) {
						return false
					}
				}
				return true
			}

			uiStyleDetail := "当前：经典简约"
			if m.IsSmartisan() {
				uiStyleDetail = "当前：锤子 OS 拟物"
			}

			base := []paletteEntry{
				{ID: "act:compose", Group: "快捷操作", Title: "写邮件", Detail: "新建邮件", Keywords: "compose write mail 新建 写信", Shortcuts: primaryModifierTokens("N"), Icon: icoCompose},
				{ID: "act:contacts", Group: "快捷操作", Title: "打开联系人管理", Detail: "管理通讯录、分组与星标联系人", Keywords: "contacts addressbook people 联系人 通讯录 名片", Icon: icoContacts},
				{ID: "act:refresh", Group: "快捷操作", Title: "同步所有邮箱", Detail: "刷新全部账号邮件列表", Keywords: "refresh sync 刷新 同步", Shortcuts: primaryModifierTokens("R"), Icon: icoRefresh},
				{ID: "act:accounts", Group: "快捷操作", Title: "邮箱账号管理", Detail: "添加或编辑邮箱账号", Keywords: "gmail imap qq 163 icloud 账号 登录", Icon: icoMail},
				{ID: "act:readall", Group: "快捷操作", Title: "全部设为已读", Detail: "将当前列表未读邮件标记为已读", Keywords: "read all 已读", Icon: icoCheckDouble},
				{ID: "act:ai", Group: "快捷操作", Title: "AI 摘要", Detail: "展开或收起当前邮件智能摘要", Keywords: "ai summary 摘要", Icon: icoSparkles},
				{ID: "act:reply", Group: "快捷操作", Title: "回复当前邮件", Detail: "向发件人撰写回复", Keywords: "reply 回复", Icon: icoReply},
				{ID: "act:replyall", Group: "快捷操作", Title: "回复全部", Detail: "回复发件人及所有抄送人", Keywords: "reply all 回复全部", Icon: icoReplyAll},
				{ID: "act:forward", Group: "快捷操作", Title: "转发当前邮件", Detail: "转发当前邮件内容", Keywords: "forward 转发", Icon: icoForward},
				{ID: "act:star", Group: "快捷操作", Title: "标星 / 取消标星", Detail: "切换红旗标星状态", Keywords: "star flag 标星 红旗", Icon: icoStar},
				{ID: "act:toggle-ui-style", Group: "快捷操作", Title: "切换界面风格", Detail: uiStyleDetail, Keywords: "style theme smartisan classic 风格 拟物 锤子 简约 主题 外观", Icon: icoSun},
				{ID: "act:settings", Group: "快捷操作", Title: "打开设置", Detail: "外观、阅读、撰写、AI 与更新", Keywords: "settings update 更新 设置", Shortcuts: primaryModifierTokens(","), Icon: icoSettings},
				{ID: "act:ai-settings", Group: "快捷操作", Title: "AI 助手设置", Detail: "配置模型供应商与 API Key", Keywords: "ai llm deepseek openai api key 模型 设置", Icon: icoSliders},

				{ID: "view:all-inbox", Group: "前往视图", Title: "所有收件箱", Detail: "聚合查看全部邮箱收件箱", Keywords: "inbox 收件箱", Icon: icoInbox},
				{ID: "view:all-unread", Group: "前往视图", Title: "所有未读", Detail: "仅查看尚未阅读的邮件", Keywords: "unread 未读", Icon: icoMailUnread},
				{ID: "view:flagged", Group: "前往视图", Title: "红旗邮件", Detail: "查看已标星的重要邮件", Keywords: "flag 红旗 标星", Icon: icoFlag},
				{ID: "view:sent", Group: "前往视图", Title: "已发送", Detail: "查看已发出的邮件记录", Keywords: "sent 已发送", Icon: icoSend},
			}

			out := make([]paletteEntry, 0, len(base)+12)
			for _, item := range base {
				if matches(item) {
					out = append(out, item)
				}
			}

			// 邮件条目：无检索词时展示最近 6 封，有检索词时最多展示 20 封匹配邮件，兼顾速度与覆盖
			mailLimit := 6
			if len(terms) > 0 {
				mailLimit = 20
			}
			mailCount := 0
			for _, e := range m.messages.Get() {
				if e.Deleted {
					continue
				}
				ts, _, _ := mail.FormatMessageTimes(e.Date)
				entry := paletteEntry{
					ID:          "mail:" + e.ID,
					Group:       "最近邮件",
					Title:       e.Subject,
					Detail:      e.FromName + " · " + e.AccountLabel + " · " + ts,
					Keywords:    e.FromName + " " + e.FromEmail + " " + e.Subject + " " + e.AccountLabel,
					AvatarName:  e.FromName,
					AvatarEmail: e.FromEmail,
				}
				if len(terms) > 0 {
					entry.Group = "匹配邮件"
				}
				if matches(entry) {
					out = append(out, entry)
					mailCount++
					if mailCount >= mailLimit {
						break
					}
				}
			}

			lastGroup := ""
			for i := range out {
				if out[i].Group != lastGroup {
					out[i].SectionHead = true
					lastGroup = out[i].Group
				}
			}
			return out
		}, nil)

		// 纯派生选中项 ID：若当前 activeID 仍在过滤结果中则保持，否则自动回落首项（零 Effect 写信号）
		resolvedActiveID := myui.NewMemo(func() string {
			list := filtered.Get()
			if len(list) == 0 {
				return ""
			}
			cur := activeID.Get()
			for _, it := range list {
				if it.ID == cur {
					return cur
				}
			}
			return list[0].ID
		})

		hasQuery := myui.NewMemo(func() bool {
			return strings.TrimSpace(m.palette.Query.Get()) != ""
		})
		isEmpty := myui.NewMemo(func() bool {
			return len(filtered.Get()) == 0
		})

		runAction := func(id string) {
			if id == "" {
				return
			}
			m.palette.Open.Set(false)
			switch {
			case id == "act:compose":
				m.OpenCompose("", "", "")
			case id == "act:contacts":
				m.OpenContactsDialog()
			case id == "act:accounts":
				m.OpenManageAccounts()
			case id == "act:refresh":
				m.RefreshInbox()
			case id == "act:readall":
				m.MarkAllCurrentRead()
			case id == "act:settings":
				m.settingsOpen.Set(true)
			case id == "act:toggle-ui-style":
				m.ToggleUIStyle()
			case id == "act:ai-settings":
				m.OpenAISettings()
			case id == "act:ai":
				m.ToggleAISummary()
			case id == "act:reply":
				m.OpenReplyCompose("回复", "")
			case id == "act:replyall":
				m.OpenReplyCompose("回复全部", "")
			case id == "act:forward":
				m.OpenReplyCompose("转发", "")
			case id == "act:star":
				if cur := m.selectedMessage.Peek(); cur != nil {
					m.ToggleStar(cur.ID)
				}
			case strings.HasPrefix(id, "view:"):
				m.SelectQuickView(QuickViewID(strings.TrimPrefix(id, "view:")))
			case strings.HasPrefix(id, "mail:"):
				mailID := strings.TrimPrefix(id, "mail:")
				m.OpenMessageByID(mailID)
			}
		}

		stepSelection := func(delta int) {
			list := filtered.Peek()
			if len(list) == 0 {
				return
			}
			cur := resolvedActiveID.Peek()
			idx := 0
			for i, it := range list {
				if it.ID == cur {
					idx = i
					break
				}
			}
			next := idx + delta
			if next < 0 {
				next = len(list) - 1
			} else if next >= len(list) {
				next = 0
			}
			activeID.Set(list[next].ID)
		}

		handleKey := func(k myui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case myui.KeyDown:
				stepSelection(1)
				return true
			case myui.KeyUp:
				stepSelection(-1)
				return true
			case myui.KeyPageDown:
				stepSelection(6)
				return true
			case myui.KeyPageUp:
				stepSelection(-6)
				return true
			case myui.KeyEscape:
				m.palette.Open.Set(false)
				return true
			default:
				return false
			}
		}

		backdrop.Style(
			s.Padding(86, 24, 36, 24),
			s.Background(s.RGBA(0, 0, 0, 0.36)),
			s.Align(s.Center),
			s.Justify(s.Start),
		)

		if smartisan {
			panel.Style(
				s.Width(680),
				s.MaxWidth(s.Percent(92)),
				s.Height(540),
				s.MaxHeight(s.Percent(84)),
				s.Padding(0),
				smModalPanelAttr(true, 14),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(-8)),
				s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(-4)),
				myui.Animate(trDialog),
			).OnKey(handleKey)
		} else {
			panel.Style(
				s.Width(680),
				s.MaxWidth(s.Percent(92)),
				s.Height(540),
				s.MaxHeight(s.Percent(84)),
				s.Padding(0),
				s.Radius(16),
				s.Background(colCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 24, Blur: 64, Color: colModalShadow}),
				s.Overflow(s.Clip),
				s.Enter(s.Opacity(0), s.Scale(0.97), s.Y(-8)),
				s.Exit(s.Opacity(0), s.Scale(0.98), s.Y(-4)),
				myui.Animate(trDialog),
			).OnKey(handleKey)
		}

		// 1. 顶部搜索栏（拟物：金属渐变顶栏 + 微凹输入槽 + 机械 ESC 键帽；简约：无边框一体化搜索栏）
		if smartisan {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(56),
				s.Padding(0, 14),
				smChromeTopAttr(true),
				s.Align(s.Center),
				s.Gap(10),
			).Children(func() {
				myui.Row().Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(36),
					s.Padding(0, 11),
					smInputAttr(true, 8),
					s.Align(s.Center),
					s.Gap(9),
				).Children(func() {
					myui.Icon(icoSearch).Style(s.Width(15), s.Height(15), s.TextColor(smTextMuted), s.NoShrink(true))

					input := myui.TextInputBase(m.palette.Query).
						Placeholder("搜索命令、视图或邮件…").
						OnSubmit(func() {
							runAction(resolvedActiveID.Peek())
						}).
						Style(
							s.Grow(1),
							s.MinWidth(0),
							s.FontSize(14),
							s.TextColor(smText),
							s.Background(s.Transparent),
						)
					input.AutoFocus().FocusRing(false).OnKey(handleKey)

					myui.Show(hasQuery, func() {
						myui.Row().Style(
							s.Width(20), s.Height(20), s.Radius(5), centerBoth, s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(smCardHover)),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						).Tooltip("清空搜索").OnClick(func() {
							m.palette.Query.Set("")
						}).Children(func() {
							myui.Icon(icoClose).Style(s.Width(11.5), s.Height(11.5), s.TextColor(smTextMuted))
						})
					})
				})

				myui.Row().Style(
					s.Height(24), s.Padding(0, 8), centerBoth, s.NoShrink(true),
					smKeycapAttr(true),
					s.Cursor(s.CursorPointer),
					s.Pressed(s.Y(0.5)),
					myui.Animate(trTactile),
				).OnClick(func() {
					m.palette.Open.Set(false)
				}).Children(func() {
					myui.Text("ESC").Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(smTextSec))
				})
			})
		} else {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(54),
				s.Padding(0, 18),
				s.Background(colCardBg),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colBorderSubtle),
				s.Align(s.Center),
				s.Gap(11),
			).Children(func() {
				myui.Icon(icoSearch).Style(s.Width(16), s.Height(16), s.TextColor(colTextMuted), s.NoShrink(true))

				input := myui.TextInputBase(m.palette.Query).
					Placeholder("搜索命令、视图或邮件…").
					OnSubmit(func() {
						runAction(resolvedActiveID.Peek())
					}).
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(14.5),
						s.TextColor(colTextPrimary),
						s.Background(s.Transparent),
					)
				input.AutoFocus().FocusRing(false).OnKey(handleKey)

				myui.Show(hasQuery, func() {
					myui.Row().Style(
						s.Width(22), s.Height(22), s.Radius(6), centerBoth, s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Background(colSubtleBg),
						s.Hover(s.Background(colNavHover)),
						s.Pressed(s.Scale(0.92)),
						myui.Animate(trTactile),
					).Tooltip("清空搜索").OnClick(func() {
						m.palette.Query.Set("")
					}).Children(func() {
						myui.Icon(icoClose).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
					})
				})

				myui.Row().Style(
					s.Height(22), s.Padding(0, 7), s.Radius(6), centerBoth, s.NoShrink(true),
					s.Background(colMetaCardBg),
					s.BorderWidth(1), s.BorderColor(colBorderStrong),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colNavHover)),
					myui.Animate(trTactile),
				).OnClick(func() {
					m.palette.Open.Set(false)
				}).Children(func() {
					myui.Text("ESC").Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
				})
			})
		}

		// 2. 分组命令与邮件列表滚动区
		myui.ScrollView().Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Background(uiCardBg()),
		).Children(func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(8, 10, 12, 10),
				s.Gap(2),
			).Children(func() {
				myui.Show(isEmpty, func() {
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(72, 20),
						centerBoth,
						s.Gap(10),
					).Children(func() {
						myui.Icon(icoSearch).Style(s.Width(26), s.Height(26), s.TextColor(uiTextMutedCol()))
						myui.Text("未找到匹配的命令或邮件").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
						myui.Text("换个关键词试试，或按 ESC 关闭面板").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
					})
				})

				smIcoSel := smButtonAttr(true, 7, false)
				smIcoIdle := smWellAttr(true, 7)
				selBg := colAccentSoft
				selBdr := colSelBorder
				if smartisan {
					selBg = smCardSelected
					selBdr = smBorderStrong
				}

				myui.For(filtered, func(it paletteEntry) string {
					if it.SectionHead {
						return it.ID + "|H|" + it.Group
					}
					return it.ID
				}, func(it paletteEntry) {
					entry := it
					isSelected := myui.NewMemo(func() bool {
						return resolvedActiveID.Get() == entry.ID
					})

					if entry.SectionHead {
						myui.Row().Style(
							s.Width(s.Fill),
							s.Padding(8, 10, 4, 10),
							s.Align(s.Center),
						).Children(func() {
							myui.Text(entry.Group).Style(
								s.FontSize(11),
								s.FontWeight(s.Semibold),
								s.TextColor(uiTextMutedCol()),
							)
						})
					}

					myui.Row().Style(
						s.Width(s.Fill),
						s.Height(42),
						s.Padding(0, 10),
						s.Radius(9),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(12),
						s.Cursor(s.CursorPointer),
						s.Background(func() s.Color {
							if isSelected.Get() {
								return selBg
							}
							return s.Transparent
						}),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if isSelected.Get() {
								return selBdr
							}
							return s.Transparent
						}),
						s.Pressed(s.Scale(0.99)),
						myui.Animate(trTactile),
					).OnHover(func(in bool) {
						if in {
							activeID.Set(entry.ID)
						}
					}).OnClick(func() {
						runAction(entry.ID)
					}).Children(func() {
						// 左侧图标/头像 + 标题 + 副说明
						myui.Row().Style(s.Align(s.Center), s.Gap(11), s.MinWidth(0), s.Grow(1)).Children(func() {
							if entry.AvatarEmail != "" {
								avBg, avFg, avBorder := avatarColorsFor(entry.AvatarEmail)
								myui.Row().Style(
									s.Width(28), s.Height(28), s.Radius(14), centerBoth, s.NoShrink(true),
									s.Background(avBg),
									s.BorderWidth(1), s.BorderColor(avBorder),
								).Children(func() {
									myui.Text(mail.AvatarInitials(entry.AvatarName, entry.AvatarEmail)).Style(
										s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(avFg),
									)
								})
							} else {
								var icoBoxSt s.Attr
								if smartisan {
									icoBoxSt = s.Of(
										s.Width(28), s.Height(28), centerBoth, s.NoShrink(true),
										s.Dynamic(func() s.Attr {
											if isSelected.Get() {
												return smIcoSel
											}
											return smIcoIdle
										}),
									)
								} else {
									icoBoxSt = s.Of(
										s.Width(28), s.Height(28), s.Radius(8), centerBoth, s.NoShrink(true),
										s.Background(func() s.Color {
											if isSelected.Get() {
												return colCardBg
											}
											return colSubtleBg
										}),
										s.BorderWidth(1),
										s.BorderColor(func() s.Color {
											if isSelected.Get() {
												return colBorder
											}
											return s.Transparent
										}),
									)
								}
								myui.Row().Style(icoBoxSt).Children(func() {
									ico := entry.Icon
									if ico == nil {
										ico = icoCommand
									}
									myui.Icon(ico).Style(
										s.Width(14), s.Height(14),
										s.TextColor(func() s.Color {
											if isSelected.Get() {
												if smartisan {
													return smAccent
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

							myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
								myui.Text(entry.Title).Style(
									s.FontSize(13),
									s.FontWeight(func() s.Weight {
										if isSelected.Get() {
											return s.Semibold
										}
										return s.Medium
									}),
									s.TextColor(uiTextPrimaryCol()),
									s.SingleLine(true),
								)
								if entry.Detail != "" {
									myui.Text(entry.Detail).Style(
										s.FontSize(12),
										s.TextColor(uiTextMutedCol()),
										s.SingleLine(true),
										s.MinWidth(0),
										s.Grow(1),
									)
								}
							})
						})

						// 右侧实体风格机械按键帽或选中回车提示
						if len(entry.Shortcuts) > 0 {
							myui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
								for _, keyLabel := range entry.Shortcuts {
									k := keyLabel
									myui.Row().Style(
										s.Height(22), s.MinWidth(22), s.Padding(0, 6), centerBoth,
										smKeycapAttr(smartisan),
									).Children(func() {
										myui.Text(k).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
									})
								}
							})
						} else {
							myui.Show(isSelected, func() {
								myui.Row().Style(
									s.Height(22), s.Padding(0, 7), centerBoth, s.NoShrink(true),
									smKeycapAttr(smartisan),
								).Children(func() {
									myui.Text("↵").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(uiTextMutedCol()))
								})
							})
						}
					})
				})
			})
		})

		// 3. 底部极简状态与键盘操作提示栏
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(0, 18),
			smChromeBottomAttr(smartisan),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				myui.Icon(icoFeather).Style(s.Width(12.5), s.Height(12.5), s.TextColor(uiTextMutedCol()))
				myui.Text(func() string {
					n := len(filtered.Get())
					if hasQuery.Get() {
						return "找到 " + strconv.Itoa(n) + " 项结果"
					}
					return "共 " + strconv.Itoa(n) + " 项快捷入口"
				}).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
				renderPaletteKeyHint("↑↓", "选择")
				renderPaletteKeyHint("↵", "执行")
				renderPaletteKeyHint("ESC", "关闭")
			})
		})
	})
}

func renderPaletteKeyHint(keyText, actionText string) {
	smartisan := isSmartisanUI()
	myui.Row().Style(s.Align(s.Center), s.Gap(5)).Children(func() {
		myui.Row().Style(
			s.Height(19), s.Padding(0, 5.5), centerBoth,
			smKeycapAttr(smartisan),
		).Children(func() {
			myui.Text(keyText).Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(uiTextSecondaryCol()))
		})
		myui.Text(actionText).Style(s.FontSize(11), s.TextColor(uiTextMutedCol()))
	})
}

func renderArcToastViewport(m *MailModel) {
	smartisan := isSmartisanUI()
	myui.ToastViewportBase(func(v myui.Element) {
		v.Style(
			s.Position(s.Absolute),
			s.Bottom(func() s.Length {
				hasUpdate := m.updateFloatingCardMode() != updateBannerNone
				hasBottomMail := newMailBannerBottomAnchored() && m.newMailPopup.Get() != nil
				switch {
				case hasUpdate && hasBottomMail:
					return s.Px(344)
				case hasBottomMail:
					return s.Px(208)
				case hasUpdate:
					return s.Px(148)
				default:
					return s.Px(20)
				}
			}),
			s.Right(24),
			s.Gap(8),
			s.Align(s.End),
		)
	}, func(t myui.ToastParts) {
		if smartisan {
			renderSmartisanToastItem(t)
			return
		}
		t.Root.Style(
			s.Padding(9, 14),
			s.Radius(11),
			s.Background(colToastBg),
			s.BorderWidth(1),
			s.BorderColor(colToastBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 10, Blur: 28, Color: colToastShadow}),
			s.Enter(s.Opacity(0), s.Y(14), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.96)),
			myui.Animate(trPopup),
		)
		myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			myui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentGreen))
			myui.Text(t.Title).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(s.Hex("#FFFFFF")))
			if t.Action != "" {
				t.ActionButton().Style(
					s.Padding(3, 9),
					s.Radius(6),
					s.Cursor(s.CursorPointer),
					s.Background(s.RGBA(255, 255, 255, 0.14)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.22))),
					s.Pressed(s.Scale(0.95)),
					myui.Animate(trTactile),
				).Children(func() {
					myui.Text(t.Action).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(s.Hex("#FFFFFF")))
				})
			}
		})
	})
}
