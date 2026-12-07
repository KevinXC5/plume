package ui

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/KevinXC5/plume/internal/ai"
	"github.com/KevinXC5/plume/internal/mail"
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
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colSubtleBg)),
		s.Pressed(s.Scale(0.98)),
		myui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			myui.Icon(icon).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextSecondary))
			myui.Text(label).Style(s.FontSize(12.5), s.TextColor(colTextPrimary))
		})
		if shortcut != "" {
			myui.Text(shortcut).Style(s.FontSize(11), s.TextColor(colTextMuted))
		}
	})
}

func renderCheckPopoverItem(label string, checked func() bool, onClick func()) {
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colSubtleBg)),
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
			s.TextColor(colTextPrimary),
		)
		myui.Show(checked, func() {
			myui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentBlue))
		})
	})
}

func renderOverlays(m *MailModel) {
	renderComposeDialog(m)
	renderContactHistoryDialog(m)
	renderManageAccountsDialog(m)
	renderSettingsDialog(m)
	renderCommandPalette(m)
	renderNewMailBanner(
		m.newMailPopup,
		m.OpenNewMailFromPopup,
		m.MarkNewMailReadFromPopup,
		func() { m.DismissNewMailPopup(0) },
	)
	renderArcToastViewport()
}

// renderAdaptiveDialog 随主窗口动态缩放的大弹窗容器（四周仅保留精致边距，适配任意窗口尺寸与全屏模式）。
func renderAdaptiveDialog(open *myui.Signal[bool], padY, padX float32, fn func(panel myui.Element)) {
	myui.DialogBase(open, func(backdrop, panel myui.Element) {
		backdrop.Style(
			s.Padding(padY, padX),
			s.Background(s.RGBA(0, 0, 0, 0.42)),
			centerBoth,
		)
		panel.Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MaxWidth(1480),
			s.MaxHeight(960),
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
		fn(panel)
	})
}

// renderComposeDialog 随主窗口自适应的大尺寸标准邮件撰写 / 回复 / 回复全部 / 转发弹窗。
func renderComposeDialog(m *MailModel) {
	renderAdaptiveDialog(m.composeOpen, 64, 108, func(panel myui.Element) {

		// 顶部标题栏
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(50),
			s.Padding(0, 20),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				myui.Icon(icoCompose).Style(s.Width(15), s.Height(15), s.TextColor(colAccentBlue))
				myui.Text(m.composeTitle).Style(s.FontSize(14.5), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
			})
			myui.Row().Style(
				s.Width(28), s.Height(28), s.Radius(7), centerBoth,
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
			).OnClick(func() {
				m.confirmSendPending.Set(false)
				m.composeOpen.Set(false)
			}).Children(func() {
				myui.Icon(icoClose).Style(s.Width(14), s.Height(14), s.TextColor(colTextMuted))
			})
		})

		// 收件人 / 抄送 / 主题与正文区域（弹性撑满弹窗全部高度，内置高频联系人实时自动补全）
		myui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(14, 24, 16, 24), s.Gap(8)).Children(func() {
			renderComposeRecipientRow(m, "收件人", "输入姓名、邮箱或 @联系人", m.composeTo)
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colBorderSubtle))
			renderComposeRecipientRow(m, "抄送", "输入抄送人邮箱", m.composeCc)
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colBorderSubtle))
			renderComposeFieldRow("主题", "输入邮件主题", m.composeSubject)
			myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colBorderSubtle))

			hasQuote := myui.NewMemo(func() bool {
				return strings.TrimSpace(m.composeQuotedBody.Get()) != ""
			})

			// 顶部正文输入区（自动撑满弹窗剩余空间，支持 @联系人 自动补全）
			myui.TextAreaBase(m.composeBody).
				Placeholder("撰写正文，输入 @ 可补全联系人…").
				OnSubmit(func() {
					m.SendComposedEmail(false)
				}).
				Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(160),
					s.Padding(10, 2),
					s.Background(s.Transparent),
					s.FontSize(14),
					s.LineHeight(1.7),
					s.TextColor(colTextPrimary),
				)

			// 正文 @联系人 自动补全候选条
			bodyMentions := myui.NewMemoFunc(func() []ContactEntry {
				return m.SuggestBodyMentionContacts(m.composeBody.Get())
			}, nil)
			hasBodyMentions := myui.NewMemo(func() bool {
				return len(bodyMentions.Get()) > 0
			})
			myui.Show(hasBodyMentions, func() {
				myui.Row().Style(
					s.Width(s.Fill), s.Padding(7, 10), s.Radius(9),
					s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
					s.Gap(6), s.Wrap(true), s.Align(s.Center),
				).Children(func() {
					myui.Text("提及联系人").Style(s.FontSize(11.5), s.TextColor(colTextMuted))
					myui.For(bodyMentions, func(c ContactEntry) string { return c.Email }, func(c ContactEntry) {
						entry := c
						avBg, avFg, avBorder := avatarColorsFor(entry.Email)
						myui.Row().Style(
							s.Padding(3, 9), s.Radius(999), s.Gap(6), s.Align(s.Center),
							s.Cursor(s.CursorPointer),
							s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
							s.Hover(s.Background(colAccentSoft), s.BorderColor(colAccentBlue)),
							myui.Animate(trTactile),
						).OnClick(func() {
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
							myui.Text(entry.Name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
							myui.Text(entry.Email).Style(s.FontSize(11), s.TextColor(colTextMuted))
						})
					})
				})
			})

			// 标准邮件引用原文区（回复 / 回复全部 / 转发自动附带）
			myui.Show(hasQuote, func() {
				myui.Column().Style(
					s.Width(s.Fill),
					s.Gap(6),
					s.Padding(8, 0, 0, 0),
					s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(colBorderSubtle),
				).Children(func() {
					myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						myui.Text(m.composeQuotedHeader).Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.TextColor(colTextMuted),
							s.SingleLine(true),
						)
						myui.Row().Style(
							s.Padding(2, 8), s.Radius(6),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
						).OnClick(func() {
							m.composeIncludeQuote.Set(!m.composeIncludeQuote.Peek())
						}).Children(func() {
							myui.Text(func() string {
								if m.composeIncludeQuote.Get() {
									return "不附带原文"
								}
								return "附带原文"
							}).Style(s.FontSize(11), s.TextColor(colAccentBlue))
						})
					})

					myui.Show(m.composeIncludeQuote, func() {
						myui.ScrollView().Style(
							s.Width(s.Fill),
							s.Height(124),
							s.Radius(8),
							s.Background(colMetaCardBg),
							s.BorderWidth(1),
							s.BorderColor(colBorderSubtle),
						).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Start)).Children(func() {
								myui.Box().Style(
									s.Width(3),
									s.Height(s.Fill),
									s.MinHeight(24),
									s.Radius(2),
									s.NoShrink(true),
									s.Background(colBorderStrong),
								)
								myui.Text(m.composeQuotedBody).Style(
									s.Grow(1),
									s.FontSize(12.5),
									s.LineHeight(1.6),
									s.TextColor(colTextSecondary),
								)
							})
						})
					})
				})
			})
		})

		// 底部栏：可切换发件账号 + 存草稿 + 发送
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 22),
			s.Background(colMetaCardBg),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(
				s.Padding(4, 8),
				s.Radius(7),
				s.Align(s.Center),
				s.Gap(6),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(colSubtleBg)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.CycleComposeAccount()
			}).Children(func() {
				myui.Text(func() string {
					fromID := m.composeFromID.Get()
					accts := m.accounts.Get()
					email := "未连接"
					for _, a := range accts {
						if a.ID == fromID {
							email = a.Email
							break
						}
					}
					if email == "未连接" && len(accts) > 0 {
						email = accts[0].Email
					}
					return "发件人：" + email
				}).Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
				myui.Show(func() bool { return len(m.accounts.Get()) > 1 }, func() {
					myui.Icon(icoChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
				})
			})

			myui.Row().Style(s.Gap(10)).Children(func() {
				myui.Row().Style(styleSecondaryBtn, s.Height(34), s.Padding(0, 14), centerBoth, s.Cursor(s.CursorPointer)).OnClick(func() {
					m.SendComposedEmail(true)
				}).Children(func() {
					myui.Text("存草稿").Style(s.FontSize(13), s.TextColor(colTextSecondary))
				})
				myui.Row().Style(
					s.Height(34),
					s.Padding(0, 18),
					s.Radius(9),
					s.Gap(6),
					centerBoth,
					s.Cursor(s.CursorPointer),
					s.Background(colPrimaryBtnBg),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
						s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colPrimaryBtnShadow},
					),
					s.Hover(s.Background(colPrimaryBtnHover)),
					s.Pressed(s.Scale(0.96)),
					myui.Animate(trTactile),
				).OnClick(func() {
					m.SendComposedEmail(false)
				}).Children(func() {
					myui.Icon(icoSend).Style(s.Width(13), s.Height(13), s.TextColor(colPrimaryBtnFg))
					myui.Text(func() string {
						if m.composeSending.Get() {
							return "发送中…"
						}
						if m.confirmSendPending.Get() {
							return "确认发送"
						}
						return "发送邮件"
					}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
				})
			})
		})
	})
}

func renderComposeFieldRow(label, placeholder string, sig *myui.Signal[string]) {
	myui.Row().Style(s.Width(s.Fill), s.Height(34), s.Align(s.Center), s.Gap(12)).Children(func() {
		myui.Text(label).Style(s.Width(50), s.NoShrink(true), s.FontSize(13), s.TextColor(colTextMuted))
		myui.TextInputBase(sig).
			Placeholder(placeholder).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13.5),
				s.TextColor(colTextPrimary),
				s.Background(s.Transparent),
			)
	})
}

// renderComposeRecipientRow 带实时高频联系人自动补全的收件人 / 抄送输入行。
func renderComposeRecipientRow(m *MailModel, label, placeholder string, sig *myui.Signal[string]) {
	suggestions := myui.NewMemoFunc(func() []ContactEntry {
		return m.SuggestRecipientContacts(sig.Get())
	}, nil)
	hasSug := myui.NewMemo(func() bool {
		return len(suggestions.Get()) > 0
	})

	myui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		renderComposeFieldRow(label, placeholder, sig)
		myui.Show(hasSug, func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(4, 0, 4, 62),
				s.Gap(6),
				s.Wrap(true),
			).Children(func() {
				myui.For(suggestions, func(c ContactEntry) string { return c.Email }, func(c ContactEntry) {
					entry := c
					avBg, avFg, avBorder := avatarColorsFor(entry.Email)
					myui.Row().Style(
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
					).OnClick(func() {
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
						myui.Text(entry.Name).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
						myui.Text(entry.Email).Style(s.FontSize(11.5), s.TextColor(colTextMuted))
					})
				})
			})
		})
	})
}

// renderContactHistoryDialog 点击发件人 / 收件人 / 抄送人弹出的自适应大尺寸「往来邮件」窗口。
func renderContactHistoryDialog(m *MailModel) {
	renderAdaptiveDialog(m.contactDialogOpen, 68, 120, func(panel myui.Element) {

		history := myui.NewMemoFunc(func() []mail.Message {
			all := m.MessagesWithContact(m.contactDialogEmail.Get())
			q := strings.ToLower(strings.TrimSpace(m.contactDialogSearch.Get()))
			if q == "" {
				return all
			}
			filtered := make([]mail.Message, 0, len(all))
			for _, msg := range all {
				if strings.Contains(strings.ToLower(msg.Subject), q) ||
					strings.Contains(strings.ToLower(msg.Snippet), q) ||
					strings.Contains(strings.ToLower(msg.BodyText), q) {
					filtered = append(filtered, msg)
				}
			}
			return filtered
		}, nil)

		// 顶部联系人信息栏
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(16, 22),
			s.Background(colMetaCardBg),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(colBorderSubtle),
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
					myui.Text(m.contactDialogName).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colTextPrimary), s.SingleLine(true))
					myui.Text(m.contactDialogEmail).Style(s.FontSize(12.5), s.TextColor(colTextMuted), s.SingleLine(true))
				})
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
				myui.Row().Style(
					s.Height(32), s.Padding(0, 14), s.Radius(8), s.Gap(6), centerBoth,
					s.Cursor(s.CursorPointer),
					s.Background(colPrimaryBtnBg),
					s.Hover(s.Background(colPrimaryBtnHover)),
					s.Pressed(s.Scale(0.96)),
					myui.Animate(trTactile),
				).OnClick(func() {
					email := m.contactDialogEmail.Peek()
					m.contactDialogOpen.Set(false)
					m.OpenCompose(email, "", "")
				}).Children(func() {
					myui.Icon(icoCompose).Style(s.Width(13), s.Height(13), s.TextColor(colPrimaryBtnFg))
					myui.Text("写邮件").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
				})

				myui.Row().Style(
					s.Width(28), s.Height(28), s.Radius(7), centerBoth,
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
				).OnClick(func() {
					m.contactDialogOpen.Set(false)
				}).Children(func() {
					myui.Icon(icoClose).Style(s.Width(14), s.Height(14), s.TextColor(colTextMuted))
				})
			})
		})

		// 往来邮件实时搜索栏
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(10, 16, 6, 16),
			s.Align(s.Center),
		).Children(func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(34),
				s.Padding(0, 10),
				s.Radius(9),
				s.Align(s.Center),
				s.Gap(8),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
			).Children(func() {
				myui.Icon(icoSearch).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextMuted), s.NoShrink(true))
				myui.TextInputBase(m.contactDialogSearch).
					Placeholder("搜索往来邮件").
					Style(
						s.Grow(1),
						s.MinWidth(0),
						s.FontSize(13),
						s.TextColor(colTextPrimary),
						s.Background(s.Transparent),
					)
				myui.Show(func() bool { return strings.TrimSpace(m.contactDialogSearch.Get()) != "" }, func() {
					myui.Row().Style(
						s.Width(20), s.Height(20), s.Radius(5), centerBoth, s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
					).OnClick(func() {
						m.contactDialogSearch.Set("")
					}).Children(func() {
						myui.Icon(icoClose).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
					})
				})
			})
		})

		// 往来邮件列表
		myui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			myui.Column().Style(s.Width(s.Fill), s.Padding(6, 16, 18, 16), s.Gap(6)).Children(func() {
				isEmpty := myui.NewMemo(func() bool { return len(history.Get()) == 0 })
				myui.Show(isEmpty, func() {
					myui.Column().Style(s.Width(s.Fill), s.Padding(60, 20), centerBoth, s.Gap(8)).Children(func() {
						myui.Icon(icoMail).Style(s.Width(28), s.Height(28), s.TextColor(colTextSubtle))
						myui.Text(func() string {
							if strings.TrimSpace(m.contactDialogSearch.Get()) != "" {
								return "未找到匹配的往来邮件"
							}
							return "暂无往来邮件"
						}).Style(s.FontSize(13.5), s.TextColor(colTextMuted))
					})
				})

				myui.For(history, func(e mail.Message) string { return e.ID }, func(msg mail.Message) {
					item := msg
					_, fullTime, _ := mail.FormatMessageTimes(item.Date)
					isFromContact := strings.EqualFold(extractEmailAddr(item.FromEmail), extractEmailAddr(m.contactDialogEmail.Peek()))
					dirLabel := "发给对方"
					dirBg := colAccentSoft
					dirFg := colAccentBlue
					if isFromContact {
						dirLabel = "来自对方"
						dirBg = colSubtleBg
						dirFg = colTextSecondary
					}
					myui.Column().Style(
						s.Width(s.Fill),
						s.Padding(11, 14),
						s.Radius(10),
						s.Gap(4),
						s.Cursor(s.CursorPointer),
						s.Background(colMetaCardBg),
						s.BorderWidth(1),
						s.BorderColor(colBorderSubtle),
						s.Hover(s.Background(colRowHover), s.BorderColor(colBorder)),
						myui.Animate(trTactile),
					).OnClick(func() {
						m.JumpToContactMessage(item)
					}).Children(func() {
						myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
							myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
								myui.Row().Style(s.Height(19), s.Padding(0, 7), s.Radius(5), centerBoth, s.Background(dirBg), s.NoShrink(true)).Children(func() {
									myui.Text(dirLabel).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(dirFg))
								})
								myui.Text(item.Subject).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary), s.SingleLine(true))
							})
							myui.Text(fullTime).Style(s.FontSize(11.5), s.TextColor(colTextMuted), s.NoShrink(true))
						})
						myui.Text(item.Snippet).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(colTextSecondary), s.SingleLine(true))
					})
				})
			})
		})
	})
}

// renderManageAccountsDialog 随主窗口自适应的双栏主从式「邮箱账号」管理大弹窗：
// 左栏为已添加邮箱列表 + 底部 `+` / `-` 增删栏；右栏按选中态无缝切换「编辑已有账号」或「添加新账号」。
func renderManageAccountsDialog(m *MailModel) {
	renderAdaptiveDialog(m.manageAccountsOpen, 64, 96, func(panel myui.Element) {

		myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 左栏：已添加邮箱账号列表 + 底部 `+` / `-` 操作条
			myui.Column().Style(
				s.Width(252),
				s.Height(s.Fill),
				s.NoShrink(true),
				s.Background(colSidebarBg),
				s.BorderWidth(0, 1, 0, 0),
				s.BorderColor(colBorder),
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(54),
					s.Padding(0, 16),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(colBorderSubtle),
				).Children(func() {
					myui.Text("邮箱账号").Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.TextColor(colTextPrimary))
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

						myui.Show(hasReal, func() {
							myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(ac mail.AccountConfig) {
								id := ac.ID
								prov := ac.Provider
								isSel := myui.NewMemo(func() bool {
									return m.manageSelectedID.Get() == id
								})
								myui.Row().Style(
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
								).OnClick(func() {
									m.SelectManageAccount(id)
								}).Children(func() {
									renderProviderBadge(prov, 22)
									myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(4)).Children(func() {
											title := accountSidebarTitle(ac)
											myui.Text(title).Style(
												s.FontSize(13),
												s.FontWeight(s.Medium),
												s.TextColor(colTextPrimary),
												s.SingleLine(true),
											)
											if ac.IsDefault {
												myui.Text("默认").Style(s.FontSize(10.5), s.TextColor(colAccentBlue), s.NoShrink(true))
											}
										})
										myui.Text(ac.Email).Style(
											s.FontSize(11.5),
											s.TextColor(colTextMuted),
											s.SingleLine(true),
										)
									})
								})
							})
						}, func() {
							myui.Column().Style(s.Width(s.Fill), s.Padding(32, 12), centerBoth, s.Gap(6)).Children(func() {
								myui.Icon(icoMail).Style(s.Width(24), s.Height(24), s.TextColor(colTextSubtle))
								myui.Text("暂无已连接邮箱").Style(s.FontSize(12.5), s.TextColor(colTextMuted))
							})
						})

						// 若点击了 `+` 正在添加新邮箱，在列表下方给一个轻量选中提示项
						isAdding := myui.NewMemo(func() bool {
							return m.manageSelectedID.Get() == ""
						})
						myui.Show(isAdding, func() {
							myui.Row().Style(
								s.Width(s.Fill),
								s.Padding(10, 12),
								s.Radius(10),
								s.Align(s.Center),
								s.Gap(9),
								s.Background(colAccentSoft),
								s.BorderWidth(1),
								s.BorderColor(colSelBorder),
							).Children(func() {
								myui.Icon(icoPlus).Style(s.Width(13), s.Height(13), s.TextColor(colAccentBlue))
								myui.Text("新邮箱账号").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colAccentBlue))
							})
						})
					})
				})

				// 底部标准 macOS `+` / `-` 工具栏
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(44),
					s.Padding(0, 12),
					s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(colBorderSubtle),
					s.Align(s.Center),
					s.Gap(6),
				).Children(func() {
					myui.Row().Style(
						styleSecondaryBtn,
						s.Width(30), s.Height(28), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
					).Tooltip("添加邮箱").OnClick(func() {
						m.StartAddAccount(mail.ProviderGmail)
					}).Children(func() {
						myui.Icon(icoPlus).Style(s.Width(14), s.Height(14), s.TextColor(colTextPrimary))
					})

					canDelete := myui.NewMemo(func() bool {
						return !m.isDemoMode.Get() && m.manageSelectedID.Get() != ""
					})
					myui.Row().Style(
						styleSecondaryBtn,
						s.Width(30), s.Height(28), s.Radius(7), centerBoth, s.Cursor(s.CursorPointer),
						s.Opacity(func() float32 {
							if canDelete.Get() {
								return 1
							}
							return 0.45
						}),
					).Tooltip("移除选中邮箱").OnClick(func() {
						if id := m.manageSelectedID.Peek(); id != "" && !m.isDemoMode.Peek() {
							m.RemoveAccount(id)
						}
					}).Children(func() {
						myui.Icon(icoMinus).Style(s.Width(14), s.Height(14), s.TextColor(colTextPrimary))
					})
				})
			})

			// 右栏：配置与编辑区
			myui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				// 右栏顶部栏
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(54),
					s.Padding(0, 22),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(colBorderSubtle),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					myui.Text(func() string {
						if m.manageSelectedID.Get() == "" {
							return "添加邮箱账号"
						}
						return "编辑邮箱配置"
					}).Style(s.FontSize(14.5), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))

					myui.Row().Style(
						s.Width(28), s.Height(28), s.Radius(7), centerBoth,
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
					).OnClick(func() {
						m.manageAccountsOpen.Set(false)
					}).Children(func() {
						myui.Icon(icoClose).Style(s.Width(14), s.Height(14), s.TextColor(colTextMuted))
					})
				})

				// 右栏内容区（滚动以防内容溢出）
				myui.ScrollView().Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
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
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(20, 24),
		s.Gap(16),
	).Children(func() {
		// 账号概览条 + 默认发件切换
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 16),
			s.Radius(11),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				myui.Box().Style(
					s.Width(10), s.Height(10), s.Radius(5),
					s.Background(func() s.Color {
						if hex := m.imapColorHex.Get(); hex != "" {
							return s.Hex(hex)
						}
						return colAccentBlue
					}),
				)
				myui.Column().Style(s.Gap(1)).Children(func() {
					myui.Text(m.imapEmail).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
					myui.Text(func() string {
						return mail.PresetByType(m.addProviderType.Get()).Title
					}).Style(s.FontSize(11.5), s.TextColor(colTextMuted))
				})
			})

			myui.Row().Style(
				styleSecondaryBtn,
				s.Height(28), s.Padding(0, 10), s.Radius(7), s.NoShrink(true), centerBoth, s.Gap(5),
				s.Cursor(s.CursorPointer),
				s.BorderColor(func() s.Color {
					if m.imapIsDefault.Get() {
						return colAccentBlue
					}
					return colBorder
				}),
			).OnClick(func() {
				m.imapIsDefault.Set(!m.imapIsDefault.Peek())
			}).Children(func() {
				myui.Show(m.imapIsDefault, func() {
					myui.Icon(icoCheck).Style(s.Width(12), s.Height(12), s.TextColor(colAccentBlue))
				})
				myui.Text(func() string {
					if m.imapIsDefault.Get() {
						return "默认发件账号"
					}
					return "设为默认发件"
				}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(func() s.Color {
					if m.imapIsDefault.Get() {
						return colAccentBlue
					}
					return colTextSecondary
				}))
			})
		})

		// 基本信息
		myui.Row().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			renderLabeledInput("发件人名称", "例如：Kevin", m.imapDisplayName, false)
			renderLabeledInput("侧栏标签", "例如：Gmail / 工作", m.imapLabel, false)
		})

		// 标识颜色选择器
		myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			myui.Text("标识颜色").Style(s.FontSize(12), s.TextColor(colTextSecondary))
			myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				for _, hex := range accountColorOptions {
					hex := hex
					isPick := myui.NewMemo(func() bool {
						return strings.EqualFold(m.imapColorHex.Get(), hex)
					})
					myui.Row().Style(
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
					).OnClick(func() {
						m.imapColorHex.Set(hex)
					}).Children(func() {
						myui.Show(isPick, func() {
							myui.Icon(icoCheck).Style(s.Width(12), s.Height(12), s.TextColor(s.Hex("#FFFFFF")))
						})
					})
				}
			})
		})

		// 更新授权码 / 密码
		renderLabeledInput("授权码 / 密码", "留空则保持原密码不变", m.imapPassword, true)

		// IMAP / SMTP 服务器参数
		myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			myui.Text("服务器参数").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
			myui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				renderLabeledInput("IMAP 服务器", "imap.example.com", m.imapHost, false)
				renderFixedWidthInput("端口", 84, m.imapPort)
			})
			myui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				renderLabeledInput("SMTP 服务器", "smtp.example.com", m.smtpHost, false)
				renderFixedWidthInput("端口", 84, m.smtpPort)
			})
		})

		renderAccountStatusBanner(m)

		// 底部按钮
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(10), s.Padding(4, 0, 0, 0)).Children(func() {
			myui.Row().Style(
				styleSecondaryBtn, s.Height(36), s.Padding(0, 16), s.Radius(9), centerBoth, s.Cursor(s.CursorPointer),
			).OnClick(func() {
				m.TestManagedAccount()
			}).Children(func() {
				myui.Text(func() string {
					if m.imapTesting.Get() {
						return "测试中…"
					}
					return "测试连接"
				}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
			})

			myui.Row().Style(
				s.Height(36), s.Padding(0, 20), s.Radius(9), s.Gap(6), centerBoth,
				s.Cursor(s.CursorPointer),
				s.Background(colPrimaryBtnBg),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
					s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colPrimaryBtnShadow},
				),
				s.Hover(s.Background(colPrimaryBtnHover)),
				s.Pressed(s.Scale(0.96)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.SaveManagedAccount()
			}).Children(func() {
				myui.Text(func() string {
					if m.imapBusy.Get() {
						return "保存中…"
					}
					return "保存修改"
				}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
			})
		})
	})
}

// renderAddAccountPane 右侧「添加新邮箱账号」向导面板。
func renderAddAccountPane(m *MailModel) {
	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(20, 24),
		s.Gap(16),
	).Children(func() {
		// 服务商分段选择轨道
		myui.Row().Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Padding(3),
			s.Radius(10),
			s.Background(colSegTrack),
			s.Gap(2),
		).Children(func() {
			for _, preset := range mail.AllPresets {
				p := preset
				isSel := myui.NewMemo(func() bool {
					return m.addProviderType.Get() == p.Type
				})
				myui.Box().Style(
					s.Grow(1),
					s.Height(s.Fill),
					s.Radius(7),
					s.Cursor(s.CursorPointer),
					s.Pressed(s.Scale(0.97)),
					myui.Animate(trTactile),
				).OnClick(func() {
					m.SelectAddProvider(p.Type)
				}).Children(func() {
					myui.Show(isSel, func() {
						myui.Box().Style(
							s.Position(s.Absolute),
							s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
							s.Radius(7),
							s.Background(colSegThumb),
							s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
							myui.Animate(trAddTab),
						)
					})
					myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), centerBoth, s.Gap(5)).Children(func() {
						myui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(s.Hex(p.ColorHex)))
						myui.Text(p.ShortLabel).Style(
							s.FontSize(12.5),
							s.FontWeight(func() s.Weight {
								if isSel.Get() {
									return s.Semibold
								}
								return s.Regular
							}),
							s.TextColor(func() s.Color {
								if isSel.Get() {
									return colTextPrimary
								}
								return colTextSecondary
							}),
						)
					})
				})
			}
		})

		myui.DynamicOn(m.addProviderType.Get, func(pt mail.ProviderType) {
			preset := mail.PresetByType(pt)
			renderAddProviderForm(m, preset)
		})
	})
}

func renderAddProviderForm(m *MailModel, preset mail.ProviderPreset) {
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
		// 服务商说明与获取链接
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 14),
			s.Radius(10),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Text(preset.Title).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
				myui.Text(preset.AuthHint).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(colTextMuted))
			})
			if preset.HelpURL != "" {
				helpURL := preset.HelpURL
				myui.Row().Style(
					styleSecondaryBtn, s.Height(30), s.Padding(0, 12), s.NoShrink(true),
					centerBoth, s.Gap(5), s.Cursor(s.CursorPointer),
				).OnClick(func() {
					go func() { _ = mygo.Shell.OpenExternal(helpURL) }()
				}).Children(func() {
					myui.Icon(icoGlobe).Style(s.Width(12), s.Height(12), s.TextColor(colAccentBlue))
					myui.Text("获取授权码").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colAccentBlue))
				})
			}
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			renderLabeledInput("邮箱地址", emailPlaceholder, m.imapEmail, false)
			renderLabeledInput("发件人名称", "例如：Kevin", m.imapDisplayName, false)
		})

		renderLabeledInput(passLabel, passPlaceholder, m.imapPassword, true)

		// IMAP / SMTP 服务器参数（两行宽敞排列，清晰易读）
		myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				renderLabeledInput("IMAP 服务器", "imap.example.com", m.imapHost, false)
				renderFixedWidthInput("端口", 84, m.imapPort)
			})
			myui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				renderLabeledInput("SMTP 服务器", "smtp.example.com", m.smtpHost, false)
				renderFixedWidthInput("端口", 84, m.smtpPort)
			})
		})

		renderAccountStatusBanner(m)

		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			myui.Row().Style(
				s.Height(36), s.Padding(0, 20), s.Radius(9), s.Gap(7), centerBoth,
				s.Cursor(s.CursorPointer),
				s.Background(colPrimaryBtnBg),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
					s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colPrimaryBtnShadow},
				),
				s.Hover(s.Background(colPrimaryBtnHover)),
				s.Pressed(s.Scale(0.96)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.SubmitIMAPAccount()
			}).Children(func() {
				myui.Icon(icoServer).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colPrimaryBtnFg))
				myui.Text(func() string {
					if m.imapBusy.Get() {
						return "正在连接并同步…"
					}
					return "验证并添加"
				}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
			})
		})
	})
}

func renderAccountStatusBanner(m *MailModel) {
	myui.Show(func() bool { return strings.TrimSpace(m.imapError.Get()) != "" }, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.Radius(8),
			s.Background(colDangerSoft), s.BorderWidth(1), s.BorderColor(colBorder),
		).Children(func() {
			myui.Text(m.imapError).Style(s.FontSize(12), s.TextColor(colAccentRed))
		})
	})
	myui.Show(func() bool { return strings.TrimSpace(m.imapSuccess.Get()) != "" }, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.Align(s.Center), s.Gap(6),
			s.Background(colSuccessSoft), s.BorderWidth(1), s.BorderColor(colBorder),
		).Children(func() {
			myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.TextColor(colAccentGreen))
			myui.Text(m.imapSuccess).Style(s.FontSize(12), s.TextColor(colAccentGreen))
		})
	})
}

func renderLabeledInput(label, placeholder string, sig *myui.Signal[string], password bool) {
	myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
		myui.Text(label).Style(s.FontSize(12), s.TextColor(colTextSecondary))
		inp := myui.TextInputBase(sig).Placeholder(placeholder)
		if password {
			inp = inp.Password(true)
		}
		inp.Style(
			s.Width(s.Fill), s.Height(35), s.Padding(0, 10), s.Radius(8),
			s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
			s.FontSize(13), s.TextColor(colTextPrimary),
		)
	})
}

func renderFixedWidthInput(label string, width float32, sig *myui.Signal[string]) {
	myui.Column().Style(s.Width(width), s.NoShrink(true), s.Gap(5)).Children(func() {
		myui.Text(label).Style(s.FontSize(12), s.TextColor(colTextSecondary))
		myui.TextInputBase(sig).Style(
			s.Width(s.Fill), s.Height(35), s.Padding(0, 9), s.Radius(8),
			s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
			s.FontSize(13), s.TextColor(colTextPrimary),
		)
	})
}

// renderSettingsDialog 随主窗口自适应的左右分栏专业设置中心：左栏 6 个分类导航，右栏承载对应偏好与配置。
func renderSettingsDialog(m *MailModel) {
	renderAdaptiveDialog(m.settingsOpen, 64, 96, func(panel myui.Element) {

		myui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// 左栏：6 个设置分类导航
			myui.Column().Style(
				s.Width(212),
				s.Height(s.Fill),
				s.NoShrink(true),
				s.Background(colSidebarBg),
				s.BorderWidth(0, 1, 0, 0),
				s.BorderColor(colBorder),
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(54),
					s.Padding(0, 18),
					s.Align(s.Center),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(colBorderSubtle),
				).Children(func() {
					myui.Text("设置").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colTextPrimary))
				})

				myui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Gap(3)).Children(func() {
					renderSettingsNavItem(m, "general", "通用与外观", icoSun)
					renderSettingsNavItem(m, "reading", "阅读与聚合", icoLayers)
					renderSettingsNavItem(m, "compose", "撰写与签名", icoCompose)
					renderSettingsNavItem(m, "ai", "AI 助手", icoSparkles)
					renderSettingsNavItem(m, "accounts", "邮箱账号", icoMail)
					renderSettingsNavItem(m, "updates", "软件更新", icoRefresh)
				})
			})

			// 右栏：当前分类的设置详情
			myui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(54),
					s.Padding(0, 24),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(colBorderSubtle),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					myui.Text(func() string {
						switch m.settingsTab.Get() {
						case "reading":
							return "阅读与聚合"
						case "compose":
							return "撰写与签名"
						case "ai":
							return "AI 助手"
						case "accounts":
							return "邮箱账号"
						case "updates":
							return "软件更新"
						default:
							return "通用与外观"
						}
					}).Style(s.FontSize(14.5), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))

					myui.Row().Style(
						s.Width(28), s.Height(28), s.Radius(7), centerBoth,
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
					).OnClick(func() {
						m.settingsOpen.Set(false)
					}).Children(func() {
						myui.Icon(icoClose).Style(s.Width(14), s.Height(14), s.TextColor(colTextMuted))
					})
				})

				myui.ScrollView().Style(
					s.Grow(1),
					s.Width(s.Fill),
					s.MinHeight(0),
				).Children(func() {
					myui.DynamicOn(m.settingsTab.Get, func(tab string) {
						switch tab {
						case "reading":
							renderSettingsReadingTab(m)
						case "compose":
							renderSettingsComposeTab(m)
						case "ai":
							renderSettingsAITab(m)
						case "accounts":
							renderSettingsAccountsTab(m)
						case "updates":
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
	isActive := myui.NewMemo(func() bool {
		return m.settingsTab.Get() == tabID
	})
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(36),
		s.Padding(0, 12),
		s.Radius(9),
		s.Align(s.Center),
		s.Gap(9),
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
	).OnClick(func() {
		m.settingsTab.Set(tabID)
	}).Children(func() {
		myui.Icon(icon).Style(
			s.Width(14.5), s.Height(14.5),
			s.TextColor(func() s.Color {
				if isActive.Get() {
					return colAccentBlue
				}
				return colTextSecondary
			}),
		)
		myui.Text(label).Style(
			s.FontSize(13),
			s.FontWeight(func() s.Weight {
				if isActive.Get() {
					return s.Medium
				}
				return s.Regular
			}),
			s.TextColor(colTextPrimary),
		)
	})
}

func renderSettingsCard(children func()) {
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
	myui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colBorderSubtle))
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
			myui.Text(title).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
			if desc != "" {
				myui.Text(desc).Style(s.FontSize(12), s.TextColor(colTextMuted))
			}
		})
		myui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(control)
	})
}

func renderSettingsToggle(checked *myui.Signal[bool], onChange func(bool)) {
	myui.Row().Style(
		s.Width(38),
		s.Height(22),
		s.Padding(3),
		s.Radius(11),
		s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if checked.Get() {
				return colPrimaryBtnBg
			}
			return colBorderStrong
		}),
		myui.Animate(trTactile),
	).OnClick(func() {
		onChange(!checked.Peek())
	}).Children(func() {
		myui.Box().Style(
			s.Width(16),
			s.Height(16),
			s.Radius(8),
			s.Background(s.Hex("#FFFFFF")),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.18)}),
			s.X(func() float32 {
				if checked.Get() {
					return 16
				}
				return 0
			}),
			myui.Animate(trTactile),
		)
	})
}

func renderSettingsSegmentOption(label string, active func() bool, onClick func()) {
	isActive := myui.NewMemo(active)
	myui.Row().Style(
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
	).OnClick(onClick).Children(func() {
		myui.Text(label).Style(
			s.FontSize(12),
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
}

func renderSettingsSegmentTrack(children func()) {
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
			renderSettingsRow("列表密度", "调整邮件列表的间距与信息展示紧凑度", func() {
				renderSettingsSegmentTrack(func() {
					renderSettingsSegmentOption("舒适", func() bool { return m.listDensity.Get() == "comfortable" }, func() { m.SetListDensity("comfortable") })
					renderSettingsSegmentOption("紧凑", func() bool { return m.listDensity.Get() == "compact" }, func() { m.SetListDensity("compact") })
				})
			})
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
		})
	})
}

func renderSettingsReadingTab(m *MailModel) {
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		renderSettingsCard(func() {
			renderSettingsRow("会话聚合", "按主题聚合往来邮件，仅保留最新一封", func() {
				renderSettingsToggle(m.groupByThread, func(v bool) { m.SetGroupByThread(v) })
			})
			renderSettingsDivider()
			renderSettingsRow("阅读时自动标为已读", "打开未读邮件后立即更新已读状态", func() {
				renderSettingsToggle(m.markReadOnOpen, func(v bool) { m.SetMarkReadOnOpen(v) })
			})
		})

		renderSettingsCard(func() {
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
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		renderSettingsCard(func() {
			renderSettingsRow("启用邮件签名", "撰写与回复邮件时自动附加签名", func() {
				renderSettingsToggle(m.signatureEnabled, func(v bool) { m.SetSignatureEnabled(v) })
			})
			renderSettingsDivider()
			myui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 14, 0), s.Gap(10)).Children(func() {
				myui.Text("签名内容").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
				myui.TextAreaBase(m.signatureText).
					Placeholder("例如：Kevin\nProduct Engineering").
					Style(
						s.Width(s.Fill),
						s.Height(104),
						s.Padding(10, 12),
						s.Radius(9),
						s.Background(colCardBg),
						s.BorderWidth(1),
						s.BorderColor(colBorder),
						s.FontSize(13),
						s.LineHeight(1.55),
						s.TextColor(colTextPrimary),
					)
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
					myui.Row().Style(
						styleSecondaryBtn, s.Height(32), s.Padding(0, 14), s.Radius(8), centerBoth,
						s.Cursor(s.CursorPointer),
					).OnClick(func() {
						m.SaveSignature()
					}).Children(func() {
						myui.Text("保存签名").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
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

func renderSettingsAITab(m *MailModel) {
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(16)).Children(func() {
		// 模型供应商选择
		myui.Column().Style(
			s.Width(s.Fill), s.Padding(16, 18), s.Radius(12),
			s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder), s.Gap(10),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Text("模型供应商").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
				myui.Show(m.aiKeyConfigured, func() {
					myui.Row().Style(
						s.Height(22), s.Padding(0, 8), s.Radius(999), centerBoth, s.Gap(4),
						s.Background(colSuccessSoft),
					).Children(func() {
						myui.Icon(icoCheck).Style(s.Width(11), s.Height(11), s.TextColor(colAccentGreen))
						myui.Text("已配置").Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colAccentGreen))
					})
				})
			})

			myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
				for _, preset := range ai.AllPresets {
					p := preset
					isSel := myui.NewMemo(func() bool { return m.aiProvider.Get() == p.ID })
					myui.Row().Style(
						s.Height(32),
						s.Padding(0, 13),
						s.Radius(999),
						centerBoth,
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
								return colAccentBlue
							}
							return colBorder
						}),
						s.Hover(s.Background(colSubtleBg)),
						s.Pressed(s.Scale(0.97)),
						myui.Animate(trTactile),
					).OnClick(func() {
						m.SelectAIProvider(p.ID)
					}).Children(func() {
						myui.Text(p.Name).Style(
							s.FontSize(12.5),
							s.FontWeight(func() s.Weight {
								if isSel.Get() {
									return s.Medium
								}
								return s.Regular
							}),
							s.TextColor(func() s.Color {
								if isSel.Get() {
									return colAccentBlue
								}
								return colTextPrimary
							}),
						)
					})
				}
			})
		})

		// 接口与凭据表单
		myui.Column().Style(
			s.Width(s.Fill), s.Padding(16, 18), s.Radius(12),
			s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder), s.Gap(13),
		).Children(func() {
			// Base URL
			myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				myui.Text("接口地址 Base URL").Style(s.FontSize(12), s.TextColor(colTextSecondary))
				myui.TextInputBase(m.aiBaseURL).
					Placeholder("https://api.deepseek.com/v1").
					Style(
						s.Width(s.Fill), s.Height(35), s.Padding(0, 10), s.Radius(8),
						s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						s.FontSize(13), s.TextColor(colTextPrimary),
					)
			})

			// API Key
			myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				myui.Text("API Key").Style(s.FontSize(12), s.TextColor(colTextSecondary))
				myui.TextInputBase(m.aiAPIKeyInput).
					Password(true).
					Placeholder(func() string {
						if m.aiKeyConfigured.Get() {
							return "已配置，留空保持不变"
						}
						if ph := ai.PresetByID(m.aiProvider.Get()).PlaceholderKey; ph != "" {
							return ph
						}
						return "输入 API Key"
					}).
					Style(
						s.Width(s.Fill), s.Height(35), s.Padding(0, 10), s.Radius(8),
						s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						s.FontSize(13), s.TextColor(colTextPrimary),
					)
			})

			// 模型名称
			myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				myui.Text("模型名称").Style(s.FontSize(12), s.TextColor(colTextSecondary))
				myui.TextInputBase(m.aiModel).
					Placeholder("deepseek-chat").
					Style(
						s.Width(s.Fill), s.Height(35), s.Padding(0, 10), s.Radius(8),
						s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						s.FontSize(13), s.TextColor(colTextPrimary),
					)
			})
		})

		// 测试与保存状态反馈条
		myui.Show(func() bool { return strings.TrimSpace(m.aiTestErr.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Padding(9, 12), s.Radius(8),
				s.Background(colDangerSoft), s.BorderWidth(1), s.BorderColor(colBorder),
			).Children(func() {
				myui.Text(m.aiTestErr).Style(s.FontSize(12), s.TextColor(colAccentRed))
			})
		})
		myui.Show(func() bool { return strings.TrimSpace(m.aiTestMsg.Get()) != "" }, func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Padding(9, 12), s.Radius(8), s.Align(s.Center), s.Gap(6),
				s.Background(colSuccessSoft), s.BorderWidth(1), s.BorderColor(colBorder),
			).Children(func() {
				myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.TextColor(colAccentGreen))
				myui.Text(m.aiTestMsg).Style(s.FontSize(12), s.TextColor(colAccentGreen))
			})
		})

		// 底部操作按钮
		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(10)).Children(func() {
			myui.Row().Style(
				styleSecondaryBtn, s.Height(35), s.Padding(0, 16), s.Radius(9), centerBoth,
				s.Cursor(s.CursorPointer),
			).OnClick(func() {
				m.TestAIConnection()
			}).Children(func() {
				myui.Text(func() string {
					if m.aiTesting.Get() {
						return "测试中…"
					}
					return "测试连接"
				}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
			})

			myui.Row().Style(
				s.Height(35), s.Padding(0, 18), s.Radius(9), centerBoth,
				s.Cursor(s.CursorPointer),
				s.Background(colPrimaryBtnBg),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
					s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colPrimaryBtnShadow},
				),
				s.Hover(s.Background(colPrimaryBtnHover)),
				s.Pressed(s.Scale(0.96)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.SaveAIConfig()
			}).Children(func() {
				myui.Text("保存配置").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
			})
		})
	})
}

func renderSettingsAccountsTab(m *MailModel) {
	myui.Column().Style(s.Width(s.Fill), s.Padding(22, 24), s.Gap(14)).Children(func() {
		hasReal := myui.NewMemo(func() bool {
			return !m.isDemoMode.Get() && len(m.accounts.Get()) > 0
		})
		myui.Show(hasReal, func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				myui.For(m.accounts, func(a mail.AccountConfig) string { return a.ID }, func(ac mail.AccountConfig) {
					id := ac.ID
					myui.Row().Style(
						s.Width(s.Fill), s.Padding(12, 14), s.Radius(10),
						s.Background(colMetaCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
						s.Align(s.Center), s.Justify(s.SpaceBetween),
					).Children(func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
							renderProviderBadge(ac.Provider, 22)
							myui.Column().Style(s.Gap(1)).Children(func() {
								myui.Text(accountSidebarTitle(ac)).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
								myui.Text(ac.Email).Style(s.FontSize(12), s.TextColor(colTextMuted))
							})
						})
						myui.Row().Style(styleSecondaryBtn, s.Height(28), s.Padding(0, 12), centerBoth, s.Cursor(s.CursorPointer)).OnClick(func() {
							m.settingsOpen.Set(false)
							m.SelectManageAccount(id)
							m.manageAccountsOpen.Set(true)
						}).Children(func() {
							myui.Text("编辑").Style(s.FontSize(12), s.TextColor(colTextPrimary))
						})
					})
				})
			})
		}, func() {
			myui.Text("暂未添加邮箱账号").Style(s.FontSize(13), s.TextColor(colTextMuted))
		})

		myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			myui.Row().Style(
				s.Height(34), s.Padding(0, 16), s.Radius(9), s.Gap(6), centerBoth,
				s.Cursor(s.CursorPointer),
				s.Background(colPrimaryBtnBg),
				s.Hover(s.Background(colPrimaryBtnHover)),
				myui.Animate(trTactile),
			).OnClick(func() {
				m.settingsOpen.Set(false)
				m.OpenManageAccounts()
			}).Children(func() {
				myui.Icon(icoPlus).Style(s.Width(13), s.Height(13), s.TextColor(colPrimaryBtnFg))
				myui.Text("管理与添加账号").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
			})
		})
	})
}

func renderCommandPalette(m *MailModel) {
	items := myui.NewMemoFunc(func() []command.Item {
		out := []command.Item{
			{ID: "act:compose", Title: "写邮件", Detail: "新建邮件", Keywords: "compose write mail 新建 写信", Shortcut: command.Shortcut{Mods: myui.Cmd, Key: myui.KeyN}},
			{ID: "act:accounts", Title: "邮箱账号管理", Detail: "添加或编辑邮箱", Keywords: "gmail imap qq 163 icloud 账号 登录"},
			{ID: "act:refresh", Title: "同步所有邮箱", Detail: "刷新邮件列表", Keywords: "refresh sync 刷新 同步", Shortcut: command.Shortcut{Mods: myui.Cmd, Key: myui.KeyR}},
			{ID: "act:readall", Title: "全部设为已读", Detail: "将当前列表未读邮件标记为已读", Keywords: "read all 已读"},
			{ID: "act:settings", Title: "打开设置", Detail: "外观、阅读、撰写、AI 与更新", Keywords: "settings update 更新 设置", Shortcut: command.Shortcut{Mods: myui.Cmd, Key: myui.KeyComma}},
			{ID: "act:ai-settings", Title: "AI 助手设置", Detail: "配置模型供应商与 API Key", Keywords: "ai llm deepseek openai api key 模型 设置"},
			{ID: "act:ai", Title: "AI 摘要", Detail: "展开或收起当前邮件摘要", Keywords: "ai summary 摘要"},
			{ID: "act:reply", Title: "回复当前邮件", Detail: "打开回复窗口", Keywords: "reply 回复"},
			{ID: "act:replyall", Title: "回复全部", Detail: "回复发件人及所有抄送人", Keywords: "reply all 回复全部"},
			{ID: "act:forward", Title: "转发当前邮件", Detail: "转发当前邮件内容", Keywords: "forward 转发"},
			{ID: "act:star", Title: "标星 / 取消标星", Detail: "切换红旗标星", Keywords: "star flag 标星 红旗"},
			{ID: "view:all-inbox", Title: "前往 · 所有收件箱", Detail: "快捷视图", Keywords: "inbox 收件箱"},
			{ID: "view:all-unread", Title: "前往 · 所有未读", Detail: "快捷视图", Keywords: "unread 未读"},
			{ID: "view:flagged", Title: "前往 · 红旗邮件", Detail: "快捷视图", Keywords: "flag 红旗 标星"},
			{ID: "view:sent", Title: "前往 · 已发送", Detail: "快捷视图", Keywords: "sent 已发送"},
		}
		for _, e := range m.messages.Get() {
			if e.Deleted {
				continue
			}
			ts, _, _ := mail.FormatMessageTimes(e.Date)
			out = append(out, command.Item{
				ID:       "mail:" + e.ID,
				Title:    e.FromName + " · " + e.Subject,
				Detail:   e.AccountLabel + " · " + ts,
				Keywords: e.FromName + " " + e.FromEmail + " " + e.Subject + " " + e.AccountLabel,
			})
		}
		return out
	}, nil)

	command.Palette(m.palette, items, func(id string) {
		switch {
		case id == "act:compose":
			m.OpenCompose("", "", "")
		case id == "act:accounts":
			m.OpenManageAccounts()
		case id == "act:refresh":
			m.RefreshInbox()
		case id == "act:readall":
			m.MarkAllCurrentRead()
		case id == "act:settings":
			m.settingsOpen.Set(true)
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
			m.activeScope.Set(ScopeQuick)
			m.activeView.Set(ViewAllInbox)
			m.activeAccountID.Set("")
			m.activeFolderID.Set("")
			m.SelectMessage(mailID)
		}
	})
}

func renderArcToastViewport() {
	myui.ToastViewportBase(func(v myui.Element) {
		v.Style(
			s.Position(s.Absolute),
			s.Bottom(20),
			s.Right(24),
			s.Gap(8),
			s.Align(s.End),
		)
	}, func(t myui.ToastParts) {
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
