package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderReaderPane(m *MailModel) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colMainBg),
	).Children(func() {
		// 顶部操作栏（50px 高，对齐中栏，可拖动窗口）
		renderReaderToolbar(m)

		// 主阅读滚动区（切换邮件触发轻盈入场动效）
		ui.ScrollView().Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			ui.DynamicOn(m.selectedID.Get, func(string) {
				cur := m.selectedEmail.Peek()
				if cur == nil {
					ui.Column().Style(s.Width(s.Fill), s.Padding(80, 24), centerBoth, s.Gap(8)).Children(func() {
						ui.Icon(icoMail).Style(s.Width(32), s.Height(32), s.TextColor(colTextSubtle))
						ui.Text("选择一封邮件开始阅读").Style(s.FontSize(14), s.TextColor(colTextMuted))
					})
					return
				}
				renderEmailDetailContent(m, *cur)
			})
		})

		// 底部快捷回复滑入抽屉（点击回复/转发/AI 建议芯片平滑弹起）
		ui.Show(m.quickReplyOpen, func() {
			renderQuickReplyDrawer(m)
		})
	})
}

func renderReaderToolbar(m *MailModel) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(50),
		s.Padding(0, 20),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colBorderSubtle),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
	).DragWindow().Children(func() {
		// 左侧线性图标操作组
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			renderToolbarIcon(icoReply, colTextSecondary, func() {
				m.OpenQuickReply("回复", "")
			})
			renderToolbarIcon(icoReplyAll, colTextSecondary, func() {
				m.OpenQuickReply("回复全部", "")
			})
			renderToolbarIcon(icoForward, colTextSecondary, func() {
				m.OpenQuickReply("转发", "")
			})

			ui.Box().Style(s.Width(1), s.Height(16), s.Margin(0, 6), s.Background(colBorder))

			renderToolbarIcon(icoArchive, colTextSecondary, func() {
				if cur := m.selectedEmail.Peek(); cur != nil {
					m.ArchiveEmail(cur.ID)
				}
			})
			renderToolbarIcon(icoTrash, colTextSecondary, func() {
				if cur := m.selectedEmail.Peek(); cur != nil {
					m.DeleteEmail(cur.ID)
				}
			})

			// 标星按钮（实时切换实心琥珀金星）
			ui.Row().Style(styleToolbarIconBtn).OnClick(func() {
				if cur := m.selectedEmail.Peek(); cur != nil {
					m.ToggleStar(cur.ID)
				}
			}).Children(func() {
				ui.Icon(func() *ui.SVG {
					if cur := m.selectedEmail.Get(); cur != nil && cur.Starred {
						return icoStarFilled
					}
					return icoStar
				}).Style(
					s.Width(15.5),
					s.Height(15.5),
					s.TextColor(func() s.Color {
						if cur := m.selectedEmail.Get(); cur != nil && cur.Starred {
							return colAccentAmber
						}
						return colTextSecondary
					}),
				)
			})

			// 稍后处理 Popover
			snoozeBtn := ui.Row().Style(styleToolbarIconBtn).OnClick(func() {
				m.snoozeMenuOpen.Set(!m.snoozeMenuOpen.Peek())
			}).Children(func() {
				ui.Icon(icoClock).Style(s.Width(15.5), s.Height(15.5), s.TextColor(colTextSecondary))
			})
			ui.Popover(snoozeBtn, m.snoozeMenuOpen, func(panel ui.Element) {
				styleArcPopover(panel, 184)
				renderPopoverItem(icoClock, "今天晚些", "18:00", func() {
					m.snoozeMenuOpen.Set(false)
					m.Notify("已设为今天 18:00 再次提醒")
				})
				renderPopoverItem(icoClock, "明天上午", "09:00", func() {
					m.snoozeMenuOpen.Set(false)
					m.Notify("已设为明天 09:00 再次提醒")
				})
				renderPopoverItem(icoClock, "下周一上午", "09:00", func() {
					m.snoozeMenuOpen.Set(false)
					m.Notify("已设为下周一 09:00 再次提醒")
				})
			})

			// 更多 Popover
			moreBtn := ui.Row().Style(styleToolbarIconBtn).OnClick(func() {
				m.moreMenuOpen.Set(!m.moreMenuOpen.Peek())
			}).Children(func() {
				ui.Icon(icoMore).Style(s.Width(15.5), s.Height(15.5), s.TextColor(colTextSecondary))
			})
			ui.Popover(moreBtn, m.moreMenuOpen, func(panel ui.Element) {
				styleArcPopover(panel, 176)
				renderPopoverItem(icoMailUnread, "标记为未读", "", func() {
					m.moreMenuOpen.Set(false)
					if cur := m.selectedEmail.Peek(); cur != nil {
						m.MarkUnread(cur.ID)
					}
				})
				renderPopoverItem(icoSparkles, "切换 AI 摘要", "", func() {
					m.moreMenuOpen.Set(false)
					m.aiSummaryOpen.Set(!m.aiSummaryOpen.Peek())
				})
				renderPopoverItem(icoCommand, "打开命令面板", "⌘K", func() {
					m.moreMenuOpen.Set(false)
					m.palette.Open.Set(true)
				})
			})
		})

		// 右侧 Arc UI 白底微影「AI 摘要」胶囊按钮
		ui.Row().Style(
			styleSecondaryBtn,
			s.Height(30),
			s.Padding(0, 12),
			s.Radius(9),
			s.Align(s.Center),
			s.Gap(6),
			s.Background(func() s.Color {
				if m.aiSummaryOpen.Get() {
					return colAIBannerBg
				}
				return colSecBtnBg
			}),
			s.BorderColor(func() s.Color {
				if m.aiSummaryOpen.Get() {
					return colAIBannerEdge
				}
				return colBorder
			}),
		).OnClick(func() {
			m.aiSummaryOpen.Set(!m.aiSummaryOpen.Peek())
		}).Children(func() {
			ui.Icon(icoSparkles).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentIndigo))
			ui.Text("AI 摘要").Style(
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.TextColor(func() s.Color {
					if m.aiSummaryOpen.Get() {
						return colAccentIndigo
					}
					return colTextPrimary
				}),
			)
		})
	})
}

func renderToolbarIcon(icon *ui.SVG, color s.Color, onClick func()) {
	ui.Row().Style(styleToolbarIconBtn).OnClick(onClick).Children(func() {
		ui.Icon(icon).Style(s.Width(15.5), s.Height(15.5), s.TextColor(color))
	})
}

func renderEmailDetailContent(m *MailModel, email EmailItem) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(18, 28, 36, 28),
		s.Gap(16),
		s.Enter(s.Opacity(0), s.Y(8)),
		ui.Animate(trReaderEnter),
	).Children(func() {
		// 1. 智能聚合提示条（若该发件人有聚合提示且尚未聚合）
		if email.AggregateHint != "" {
			showHint := ui.NewMemo(func() bool {
				return !m.aggregatedSenders.Get()[email.Sender]
			})
			ui.Show(showHint, func() {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(9, 14),
					s.Radius(11),
					s.Background(colBannerBg),
					s.BorderWidth(1),
					s.BorderColor(colBorder),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(12),
					s.Exit(s.Opacity(0), s.Y(-6)),
					ui.Animate(trExpandPanel),
				).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(9), s.MinWidth(0), s.Grow(1)).Children(func() {
						ui.Icon(icoLayers).Style(s.Width(14.5), s.Height(14.5), s.TextColor(colTextSecondary))
						ui.Text(email.AggregateHint).Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
					})
					ui.Row().Style(
						styleSecondaryBtn,
						s.Height(27),
						s.Padding(0, 11),
						centerBoth,
					).OnClick(func() {
						m.AggregateSender(email.Sender)
					}).Children(func() {
						ui.Text("立即聚合").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
					})
				})
			})
		}

		// 2. AI 摘要弹簧展开卡片
		ui.Show(m.aiSummaryOpen, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(14, 16),
				s.Radius(12),
				s.Background(colAIBannerBg),
				s.BorderWidth(1),
				s.BorderColor(colAIBannerEdge),
				s.Gap(10),
				s.Enter(s.Opacity(0), s.Y(-8), s.Scale(0.99)),
				s.Exit(s.Opacity(0), s.Y(-6), s.Scale(0.99)),
				ui.Animate(trExpandPanel),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Icon(icoSparkles).Style(s.Width(14), s.Height(14), s.TextColor(colAccentIndigo))
						ui.Text("AI 智能摘要").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colAccentIndigo))
					})
					ui.Row().Style(
						s.Width(22),
						s.Height(22),
						s.Radius(6),
						centerBoth,
						s.Hover(s.Background(colSubtleBg)),
						ui.Animate(trTactile),
					).OnClick(func() {
						m.aiSummaryOpen.Set(false)
					}).Children(func() {
						ui.Icon(icoClose).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
					})
				})

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for _, pt := range email.AISummaryPoints {
						pt := pt
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
							ui.Box().Style(
								s.Width(5),
								s.Height(5),
								s.Radius(3),
								s.Margin(7, 0, 0, 0),
								s.Background(colAccentIndigo),
							)
							ui.Text(pt).Style(s.Grow(1), s.FontSize(13), s.LineHeight(1.6), s.TextColor(colTextPrimary))
						})
					}
				})

				// 智能建议快捷回复芯片
				if len(email.QuickReplies) > 0 {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Padding(4, 0, 0, 0)).Children(func() {
						for _, qr := range email.QuickReplies {
							qr := qr
							ui.Row().Style(
								styleSecondaryBtn,
								s.Padding(5, 10),
								s.Radius(999),
								s.Gap(5),
								s.Align(s.Center),
							).OnClick(func() {
								m.OpenQuickReply("回复", qr)
							}).Children(func() {
								ui.Icon(icoReply).Style(s.Width(11.5), s.Height(11.5), s.TextColor(colAccentIndigo))
								ui.Text(qr).Style(s.FontSize(12), s.TextColor(colTextPrimary))
							})
						}
					})
				}
			})
		})

		// 3. 邮件主标题
		ui.Text(email.Subject).Style(
			s.Width(s.Fill),
			s.FontSize(22),
			s.FontWeight(s.Bold),
			s.LineHeight(1.32),
			s.TextColor(colTextPrimary),
		)

		// 4. 发件人行（头像 + 名称 + 邮箱 + 时间 + 展开详情开关）
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Row().Style(
					s.Width(36),
					s.Height(36),
					s.Radius(18),
					centerBoth,
					s.Background(email.AvatarColor),
				).Children(func() {
					ui.Text(email.AvatarText).Style(
						s.FontSize(14),
						s.FontWeight(s.Semibold),
						s.TextColor(s.Hex("#FFFFFF")),
					)
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(email.Sender).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
					ui.Text(email.SenderEmail).Style(s.FontSize(13), s.TextColor(colTextMuted))
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(email.TimeFull).Style(s.FontSize(12), s.TextColor(colTextMuted))
				ui.Row().Style(
					s.Width(24),
					s.Height(24),
					s.Radius(6),
					centerBoth,
					s.Hover(s.Background(colSubtleBg)),
					ui.Animate(trTactile),
				).OnClick(func() {
					m.metaExpanded.Set(!m.metaExpanded.Peek())
				}).Children(func() {
					ui.Icon(icoChevronDown).Style(
						s.Width(13),
						s.Height(13),
						s.TextColor(colTextMuted),
						s.Rotate(func() float32 {
							if m.metaExpanded.Get() {
								return 0
							}
							return -90
						}),
						ui.Animate(trTactile),
					)
				})
			})
		})

		// 5. 可折叠元信息轻卡片
		ui.Show(m.metaExpanded, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Padding(12, 16),
				s.Radius(10),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Gap(6),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				ui.Animate(trExpandPanel),
			).Children(func() {
				renderMetaRow("发件人", email.Sender+" <"+email.SenderEmail+">")
				renderMetaRow("收件人", email.Recipient)
				renderMetaRow("时间", email.TimeCN)
			})
		})

		// 6. 可选 Hero Banner 卡片（1:1 复刻 Craft 3.0 深空靛紫渐变卡片）
		if email.Hero != nil {
			renderHeroBanner(email.Hero)
		}

		// 7. 邮件中文正文段落
		ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 2, 0), s.Gap(14)).Children(func() {
			for _, para := range email.Paragraphs {
				ui.Text(para).Style(
					s.Width(s.Fill),
					s.FontSize(14.5),
					s.LineHeight(1.78),
					s.TextColor(colTextPrimary),
				)
			}
		})

		// 8. 附件卡片区（如林致远的设计规范附件）
		if len(email.Attachments) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true), s.Padding(4, 0)).Children(func() {
				for _, att := range email.Attachments {
					att := att
					ui.Row().Style(
						styleSecondaryBtn,
						s.Padding(10, 14),
						s.Radius(10),
						s.Gap(10),
						s.Align(s.Center),
					).OnClick(func() {
						m.Notify("已预览附件：" + att.Name)
					}).Children(func() {
						ui.Row().Style(
							s.Width(32),
							s.Height(32),
							s.Radius(8),
							centerBoth,
							s.Background(colSubtleBg),
						).Children(func() {
							ui.Icon(icoPaperclip).Style(s.Width(15), s.Height(15), s.TextColor(colTextSecondary))
						})
						ui.Column().Style(s.Gap(2)).Children(func() {
							ui.Text(att.Name).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
							ui.Text(att.Kind + " · " + att.Size).Style(s.FontSize(11), s.TextColor(colTextMuted))
						})
					})
				}
			})
		}

		// 9. 主 CTA 按钮（Arc UI 标志性纯墨黑微立体触感按钮）
		if email.CTALabel != "" {
			ui.Row().Style(s.Padding(6, 0, 0, 0)).Children(func() {
				ui.Row().Style(
					s.Height(38),
					s.Padding(0, 18),
					s.Radius(9),
					s.Gap(8),
					s.Align(s.Center),
					s.Background(colPrimaryBtnBg),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
						s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colPrimaryBtnShadow},
					),
					s.Hover(s.Background(colPrimaryBtnHover), s.Y(-1)),
					s.Pressed(s.Scale(0.96), s.Y(0)),
					ui.Animate(trTactile),
				).OnClick(func() {
					if email.ID == "mail-craft" {
						m.changelogOpen.Set(true)
					} else {
						m.Notify("已打开：" + email.CTALabel)
					}
				}).Children(func() {
					ui.Text(email.CTALabel).Style(
						s.FontSize(13),
						s.FontWeight(s.Medium),
						s.TextColor(colPrimaryBtnFg),
					)
					ui.Icon(icoArrowRight).Style(s.Width(14), s.Height(14), s.TextColor(colPrimaryBtnFg))
				})
			})
		}
	})
}

func renderMetaRow(label, value string) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
		ui.Text(label).Style(s.Width(44), s.FontSize(12), s.TextColor(colTextMuted))
		ui.Text(value).Style(s.FontSize(12.5), s.TextColor(colTextPrimary))
	})
}

func renderHeroBanner(hero *HeroCard) {
	ui.Box().Style(
		s.Width(s.Fill),
		s.Height(208),
		s.Radius(14),
		s.Overflow(s.Clip),
		ui.GradientFill(ui.LinearGradient{
			Angle: 125,
			Oklab: true,
			Stops: []ui.GradientStop{
				{Color: hero.To, At: 0},
				{Color: hero.Mid, At: 0.48},
				{Color: hero.From, At: 1},
			},
		}),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.16), Inset: true},
			s.BoxShadow{X: 0, Y: 8, Blur: 24, Color: s.RGBA(20, 16, 59, 0.16)},
		),
	).Children(func() {
		// 左下与右上柔和径向光晕层，还原星夜景深
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.Bottom(0),
			s.Left(0),
			ui.GradientFill(ui.RadialGradient{
				Center: ui.Point{X: 0.22, Y: 0.78},
				Oklab:  true,
				Stops: []ui.GradientStop{
					{Color: hero.Glow, At: 0},
					{Color: s.Transparent, At: 0.72},
				},
			}),
		)
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.Bottom(0),
			s.Left(0),
			ui.GradientFill(ui.RadialGradient{
				Center: ui.Point{X: 0.84, Y: 0.22},
				Oklab:  true,
				Stops: []ui.GradientStop{
					{Color: s.RGBA(147, 197, 253, 0.18), At: 0},
					{Color: s.Transparent, At: 0.65},
				},
			}),
		)

		// 居中排版文字与徽标
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			centerBoth,
			s.Padding(24),
			s.Gap(10),
		).Children(func() {
			ui.Row().Style(
				s.Height(22),
				s.Padding(0, 12),
				s.Radius(11),
				centerBoth,
				s.Background(s.RGBA(255, 255, 255, 0.12)),
				s.BorderWidth(1),
				s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
			).Children(func() {
				ui.Text(hero.Badge).Style(
					s.FontSize(10.5),
					s.FontWeight(s.Semibold),
					s.TextColor(s.RGBA(255, 255, 255, 0.90)),
				)
			})

			ui.Text(hero.Title).Style(
				s.FontSize(26),
				s.FontWeight(s.Bold),
				s.TextColor(s.Hex("#FFFFFF")),
			)

			ui.Text(hero.Subtitle).Style(
				s.FontSize(13.5),
				s.TextColor(s.RGBA(255, 255, 255, 0.78)),
			)
		})
	})
}

func renderQuickReplyDrawer(m *MailModel) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(14, 24, 16, 24),
		s.Background(colCardBg),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(colBorder),
		s.Gap(10),
		s.Enter(s.Opacity(0), s.Y(18)),
		s.Exit(s.Opacity(0), s.Y(14)),
		ui.Animate(trExpandPanel),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Icon(icoReply).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextSecondary))
				ui.Text(func() string {
					cur := m.selectedEmail.Get()
					if cur == nil {
						return m.quickReplyMode.Get()
					}
					return m.quickReplyMode.Get() + " · " + cur.Sender
				}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
			})
			ui.Row().Style(
				s.Width(24),
				s.Height(24),
				s.Radius(6),
				centerBoth,
				s.Hover(s.Background(colSubtleBg)),
				ui.Animate(trTactile),
			).OnClick(func() {
				m.quickReplyOpen.Set(false)
			}).Children(func() {
				ui.Icon(icoClose).Style(s.Width(13), s.Height(13), s.TextColor(colTextMuted))
			})
		})

		ui.TextArea(m.quickReplyText).
			Placeholder("输入回复内容，按 ⌘+Enter 快速发送…").
			OnSubmit(func() {
				m.SendQuickReply()
			}).
			Style(
				s.Width(s.Fill),
				s.Height(78),
				s.Padding(10, 12),
				s.Radius(9),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.FontSize(13),
				s.TextColor(colTextPrimary),
			)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("⌘ + Enter 快速发送").Style(s.FontSize(11.5), s.TextColor(colTextMuted))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Row().Style(styleSecondaryBtn, s.Height(30), s.Padding(0, 12), centerBoth).OnClick(func() {
					m.quickReplyOpen.Set(false)
				}).Children(func() {
					ui.Text("取消").Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
				})
				ui.Row().Style(
					s.Height(30),
					s.Padding(0, 14),
					s.Radius(8),
					s.Gap(6),
					centerBoth,
					s.Background(colPrimaryBtnBg),
					s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true}),
					s.Hover(s.Background(colPrimaryBtnHover)),
					s.Pressed(s.Scale(0.96)),
					ui.Animate(trTactile),
				).OnClick(func() {
					m.SendQuickReply()
				}).Children(func() {
					ui.Icon(icoSend).Style(s.Width(12.5), s.Height(12.5), s.TextColor(colPrimaryBtnFg))
					ui.Text("发送").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
				})
			})
		})
	})
}
