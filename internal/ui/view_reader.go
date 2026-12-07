package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// indexedText 为动态渲染的文本列表提供稳定唯一键值。
type indexedText struct {
	idx  int
	text string
}

func renderReaderPane(m *MailModel) {
	myui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colMainBg),
	).Children(func() {
		renderReaderToolbar(m)

		myui.ScrollView().TrackScroll(m.readerScroll).Style(
			s.Grow(1),
			s.Width(s.Fill),
			s.MinHeight(0),
		).Children(func() {
			myui.DynamicOn(m.selectedID.Get, func(string) {
				cur := m.selectedMessage.Peek()
				if cur == nil {
					hasNoAccts := myui.NewMemo(func() bool { return len(m.accounts.Get()) == 0 })
					myui.Show(hasNoAccts, func() {
						// 全新安装无账号时的 Arc UI 干净欢迎页（零虚假示例数据）
						myui.Column().Style(s.Width(s.Fill), s.Padding(120, 32), centerBoth, s.Gap(16)).Children(func() {
							myui.Row().Style(
								s.Width(54), s.Height(54), s.Radius(15), centerBoth,
								myui.GradientFill(myui.LinearGradient{
									Angle: 132,
									Oklab: true,
									Stops: []myui.GradientStop{
										{Color: colComposeBgStart, At: 0},
										{Color: colComposeBgEnd, At: 1},
									},
								}),
								s.Shadow(
									s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colComposeInnerHi, Inset: true},
									s.BoxShadow{X: 0, Y: 8, Blur: 22, Color: colComposeShadow},
								),
							).Children(func() {
								myui.Icon(icoFeather).Style(s.Width(26), s.Height(26), s.TextColor(s.Hex("#FFFFFF")))
							})
							myui.Column().Style(centerBoth, s.Gap(6)).Children(func() {
								myui.Text("欢迎使用 Plume").Style(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(colTextPrimary))
								myui.Text("轻盈如羽，信达瞬息 · 添加你的邮箱账号立即开始收发邮件").Style(s.FontSize(13), s.TextColor(colTextMuted))
							})
							myui.Row().Style(
								s.Height(36), s.Padding(0, 20), s.Radius(9), centerBoth, s.Gap(7),
								s.Cursor(s.CursorPointer),
								s.BorderWidth(1), s.BorderColor(colComposeBorder),
								myui.GradientFill(myui.LinearGradient{
									Angle: 132,
									Oklab: true,
									Stops: []myui.GradientStop{
										{Color: colComposeBgStart, At: 0},
										{Color: colComposeBgEnd, At: 1},
									},
								}),
								s.Shadow(
									s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colComposeInnerHi, Inset: true},
									s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colComposeShadow},
								),
								s.Hover(
									s.BorderColor(colComposeBorderHover),
									myui.GradientFill(myui.LinearGradient{
										Angle: 132,
										Oklab: true,
										Stops: []myui.GradientStop{
											{Color: colComposeHoverStart, At: 0},
											{Color: colComposeHoverEnd, At: 1},
										},
									}),
								),
								s.Pressed(s.Scale(0.97)),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.OpenManageAccounts()
							}).Children(func() {
								myui.Icon(icoPlus).Style(s.Width(14), s.Height(14), s.TextColor(colComposeFg))
								myui.Text("添加第一个邮箱").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colComposeFg))
							})
						})
					}, func() {
						myui.Column().Style(s.Width(s.Fill), s.Padding(80, 24), centerBoth, s.Gap(8)).Children(func() {
							myui.Icon(icoMail).Style(s.Width(32), s.Height(32), s.TextColor(colTextSubtle))
							myui.Text("选择一封邮件开始阅读").Style(s.FontSize(14), s.TextColor(colTextMuted))
						})
					})
					return
				}
				renderEmailDetailContent(m, *cur)
			})
		})
	})
}

func renderReaderToolbar(m *MailModel) {
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(50),
		s.Padding(0, 20),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colBorderSubtle),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
	).DragWindow().Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			renderToolbarIcon(icoReply, "回复", colTextSecondary, func() {
				m.OpenReplyCompose("回复", "")
			})
			renderToolbarIcon(icoReplyAll, "回复全部", colTextSecondary, func() {
				m.OpenReplyCompose("回复全部", "")
			})
			renderToolbarIcon(icoForward, "转发", colTextSecondary, func() {
				m.OpenReplyCompose("转发", "")
			})

			myui.Box().Style(s.Width(1), s.Height(16), s.Margin(0, 6), s.Background(colBorder))

			renderToolbarIcon(icoArchive, "归档", colTextSecondary, func() {
				if cur := m.selectedMessage.Peek(); cur != nil {
					m.ArchiveMessage(cur.ID)
				}
			})
			renderToolbarIcon(icoTrash, "移至已删除", colTextSecondary, func() {
				if cur := m.selectedMessage.Peek(); cur != nil {
					m.DeleteMessage(cur.ID)
				}
			})

			myui.Row().Style(styleToolbarIconBtn).Tooltip("标星 / 红旗").OnClick(func() {
				if cur := m.selectedMessage.Peek(); cur != nil {
					m.ToggleStar(cur.ID)
				}
			}).Children(func() {
				myui.Icon(func() *myui.SVG {
					if cur := m.selectedMessage.Get(); cur != nil && cur.Starred {
						return icoStarFilled
					}
					return icoStar
				}).Style(
					s.Width(15.5),
					s.Height(15.5),
					s.TextColor(func() s.Color {
						if cur := m.selectedMessage.Get(); cur != nil && cur.Starred {
							return colAccentAmber
						}
						return colTextSecondary
					}),
				)
			})

			snoozeBtn := myui.Row().Style(styleToolbarIconBtn).Tooltip("稍后提醒").OnClick(func() {
				m.snoozeMenuOpen.Set(!m.snoozeMenuOpen.Peek())
			}).Children(func() {
				myui.Icon(icoClock).Style(s.Width(15.5), s.Height(15.5), s.TextColor(colTextSecondary))
			})
			myui.Popover(snoozeBtn, m.snoozeMenuOpen, func(panel myui.Element) {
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

			moreBtn := myui.Row().Style(styleToolbarIconBtn).Tooltip("更多操作").OnClick(func() {
				m.moreMenuOpen.Set(!m.moreMenuOpen.Peek())
			}).Children(func() {
				myui.Icon(icoMore).Style(s.Width(15.5), s.Height(15.5), s.TextColor(colTextSecondary))
			})
			myui.Popover(moreBtn, m.moreMenuOpen, func(panel myui.Element) {
				styleArcPopover(panel, 186)
				renderPopoverItem(icoMailUnread, "标记为未读", "", func() {
					m.moreMenuOpen.Set(false)
					if cur := m.selectedMessage.Peek(); cur != nil {
						m.MarkUnread(cur.ID)
					}
				})
				renderPopoverItem(icoCode, "切换富文本 / 纯文本", "", func() {
					m.moreMenuOpen.Set(false)
					m.preferPlainText.Set(!m.preferPlainText.Peek())
					m.SavePrefs()
				})
				renderPopoverItem(icoSparkles, "切换 AI 摘要", "", func() {
					m.moreMenuOpen.Set(false)
					m.ToggleAISummary()
				})
				renderPopoverItem(icoCommand, "打开命令面板", "⌘K", func() {
					m.moreMenuOpen.Set(false)
					m.palette.Open.Set(true)
				})
			})
		})

		// 右侧：AI 摘要纯图标按钮（与左侧工具栏图标同风格）
		myui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			myui.Row().Style(styleToolbarIconBtn).Label("AI 摘要").Tooltip("AI 摘要").OnClick(func() {
				m.ToggleAISummary()
			}).Children(func() {
				myui.Icon(icoSparkles).Style(
					s.Width(15.5),
					s.Height(15.5),
					s.TextColor(func() s.Color {
						if m.aiSummaryOpen.Get() {
							return colAccentIndigo
						}
						return colTextSecondary
					}),
				)
			})
		})
	})
}

func renderToolbarIcon(icon *myui.SVG, tip string, color s.Color, onClick func()) {
	myui.Row().Style(styleToolbarIconBtn).Tooltip(tip).OnClick(onClick).Children(func() {
		myui.Icon(icon).Style(s.Width(15.5), s.Height(15.5), s.TextColor(color))
	})
}

func renderEmailDetailContent(m *MailModel, email mail.Message) {
	_, timeFull, timeCN := mail.FormatMessageTimes(email.Date)
	avatarSeed := email.FromEmail
	if avatarSeed == "" {
		avatarSeed = email.FromName
	}
	avBg, avFg, avBorder := avatarColorsFor(avatarSeed)

	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(18, 28, 36, 28),
		s.Gap(16),
		s.Enter(s.Opacity(0), s.Y(6)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 1. 智能聚合提示条
		if email.AggregateHint != "" {
			showHint := myui.NewMemo(func() bool {
				return !m.aggregatedSenders.Get()[email.FromName]
			})
			myui.Show(showHint, func() {
				myui.Row().Style(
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
					myui.Animate(trExpandPanel),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(9), s.MinWidth(0), s.Grow(1)).Children(func() {
						myui.Icon(icoLayers).Style(s.Width(14.5), s.Height(14.5), s.TextColor(colTextSecondary))
						myui.Text(email.AggregateHint).Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
					})
					myui.Row().Style(
						styleSecondaryBtn,
						s.Height(27),
						s.Padding(0, 11),
						centerBoth,
					).OnClick(func() {
						m.AggregateSender(email.FromName)
					}).Children(func() {
						myui.Text("立即聚合").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
					})
				})
			})
		}

		// 2. AI 摘要弹簧展开卡片（对接真实 AI 缓存、加载态、错态与配置引导）
		myui.Show(m.aiSummaryOpen, func() {
			emailID := email.ID
			canRegenerate := myui.NewMemo(func() bool {
				return m.aiKeyConfigured.Get() && !m.aiSummaryLoading.Get()
			})
			cardMode := myui.NewMemo(func() string {
				_, _, hasReal := m.AISummaryFor(emailID)
				if !m.aiKeyConfigured.Get() && !hasReal {
					return "unconfigured"
				}
				if m.aiSummaryLoading.Get() {
					return "loading"
				}
				if m.aiSummaryErr.Get() != "" {
					return "error"
				}
				return "content"
			})
			aiPoints := myui.NewMemoFunc(func() []indexedText {
				pts, _, _ := m.AISummaryFor(emailID)
				out := make([]indexedText, len(pts))
				for i, pt := range pts {
					out[i] = indexedText{idx: i, text: pt}
				}
				return out
			}, nil)
			aiReplies := myui.NewMemoFunc(func() []indexedText {
				_, reps, _ := m.AISummaryFor(emailID)
				out := make([]indexedText, len(reps))
				for i, qr := range reps {
					out[i] = indexedText{idx: i, text: qr}
				}
				return out
			}, nil)
			hasReplies := myui.NewMemo(func() bool {
				return len(aiReplies.Get()) > 0
			})

			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(14, 16),
				s.Radius(12),
				s.Background(colAIBannerBg),
				s.BorderWidth(1),
				s.BorderColor(colAIBannerEdge),
				s.Gap(10),
				s.Enter(s.Opacity(0), s.Y(-8), s.Scale(0.99)),
				s.Exit(s.Opacity(0), s.Y(-6), s.Scale(0.99)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						myui.Icon(icoSparkles).Style(s.Width(14), s.Height(14), s.TextColor(colAccentIndigo))
						myui.Text("AI 智能摘要").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colAccentIndigo))
					})
					myui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
						myui.Show(canRegenerate, func() {
							myui.Row().Style(
								s.Width(22), s.Height(22), s.Radius(6), centerBoth,
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(colSubtleBg)),
								s.Pressed(s.Scale(0.94)),
								myui.Animate(trTactile),
							).Tooltip("重新生成").OnClick(func() {
								m.RegenerateAISummary()
							}).Children(func() {
								myui.Icon(icoRefresh).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
							})
						})
						myui.Row().Style(
							s.Width(22), s.Height(22), s.Radius(6), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
						).OnClick(func() {
							m.aiSummaryOpen.Set(false)
						}).Children(func() {
							myui.Icon(icoClose).Style(s.Width(12), s.Height(12), s.TextColor(colTextMuted))
						})
					})
				})

				myui.DynamicOn(cardMode.Get, func(mode string) {
					switch mode {
					case "unconfigured":
						myui.Row().Style(
							s.Width(s.Fill),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(12),
						).Children(func() {
							myui.Text("尚未配置 AI 模型，配置后可自动提炼邮件核心要点与回复建议。").Style(
								s.Grow(1),
								s.FontSize(12.5),
								s.LineHeight(1.55),
								s.TextColor(colTextSecondary),
							)
							myui.Row().Style(
								s.Height(28),
								s.Padding(0, 12),
								s.Radius(7),
								s.NoShrink(true),
								centerBoth,
								s.Cursor(s.CursorPointer),
								s.Background(colPrimaryBtnBg),
								s.Hover(s.Background(colPrimaryBtnHover)),
								s.Pressed(s.Scale(0.96)),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.OpenAISettings()
							}).Children(func() {
								myui.Text("前往配置 AI").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
							})
						})

					case "loading":
						myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
							myui.Text("正在使用 AI 分析邮件内容…").Style(
								s.FontSize(13),
								s.TextColor(colTextSecondary),
							)
						})

					case "error":
						myui.Row().Style(
							s.Width(s.Fill),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(12),
						).Children(func() {
							myui.Text(m.aiSummaryErr).Style(
								s.Grow(1),
								s.FontSize(12.5),
								s.LineHeight(1.55),
								s.TextColor(colAccentRed),
							)
							myui.Row().Style(
								styleSecondaryBtn,
								s.Height(28),
								s.Padding(0, 12),
								s.NoShrink(true),
								centerBoth,
							).OnClick(func() {
								m.RegenerateAISummary()
							}).Children(func() {
								myui.Text("重试").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
							})
						})

					default:
						myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							myui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
								myui.For(aiPoints, func(it indexedText) string {
									return strconv.Itoa(it.idx) + ":" + it.text
								}, func(it indexedText) {
									myui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(8)).Children(func() {
										myui.Box().Style(
											s.Width(5), s.Height(5), s.Radius(3),
											s.Margin(7, 0, 0, 0), s.NoShrink(true),
											s.Background(colAccentIndigo),
										)
										myui.Text(it.text).Style(s.Grow(1), s.FontSize(13), s.LineHeight(1.6), s.TextColor(colTextPrimary))
									})
								})
							})

							myui.Show(hasReplies, func() {
								myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Padding(4, 0, 0, 0)).Children(func() {
									myui.For(aiReplies, func(it indexedText) string {
										return strconv.Itoa(it.idx) + ":" + it.text
									}, func(it indexedText) {
										qr := it.text
										myui.Row().Style(
											styleSecondaryBtn,
											s.Padding(5, 10),
											s.Radius(999),
											s.Gap(5),
											s.Align(s.Center),
										).OnClick(func() {
											m.OpenReplyCompose("回复", qr)
										}).Children(func() {
											myui.Icon(icoReply).Style(s.Width(11.5), s.Height(11.5), s.TextColor(colAccentIndigo))
											myui.Text(qr).Style(s.FontSize(12), s.TextColor(colTextPrimary))
										})
									})
								})
							})
						})
					}
				})
			})
		})

		// 3. 邮件主标题
		myui.Text(email.Subject).Style(
			s.Width(s.Fill),
			s.FontSize(22),
			s.FontWeight(s.Bold),
			s.LineHeight(1.32),
			s.TextColor(colTextPrimary),
		)

		// 4. 发件人行（自动从往来联系人簿解析中文名）
		myui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Grow(1)).Children(func() {
				myui.Row().Style(
					s.Width(36), s.Height(36), s.Radius(18), s.NoShrink(true),
					centerBoth,
					s.Background(avBg),
					s.BorderWidth(1),
					s.BorderColor(avBorder),
				).Children(func() {
					myui.Text(func() string {
						name, _ := m.ResolveContactDisplay(email.FromName, email.FromEmail)
						return contactAvatarInitial(name, email.AvatarText)
					}).Style(
						s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(avFg),
					)
				})
				myui.Row().Style(
					s.Align(s.Center), s.Gap(6), s.Wrap(true), s.MinWidth(0),
					s.Padding(3, 6), s.Radius(7),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colSubtleBg)),
					myui.Animate(trTactile),
				).Tooltip(email.FromEmail).OnClick(func() {
					m.OpenContactHistory(email.FromName, email.FromEmail)
				}).Children(func() {
					myui.Text(func() string {
						name, _ := m.ResolveContactDisplay(email.FromName, email.FromEmail)
						return name
					}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
					myui.Text(email.FromEmail).Style(s.FontSize(13), s.TextColor(colTextMuted))
				})
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				myui.Text(timeFull).Style(s.FontSize(12), s.TextColor(colTextMuted))
				myui.Row().Style(
					s.Width(24), s.Height(24), s.Radius(6), centerBoth,
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
				).OnClick(func() {
					m.metaExpanded.Set(!m.metaExpanded.Peek())
				}).Children(func() {
					myui.Icon(icoChevronDown).Style(
						s.Width(13), s.Height(13), s.TextColor(colTextMuted),
						s.Rotate(func() float32 {
							if m.metaExpanded.Get() {
								return 0
							}
							return -90
						}),
						myui.Animate(trTactile),
					)
				})
			})
		})

		// 5. 默认展开的联系人详情卡片（发件人 / 收件人 / 抄送人均可点击查看历史往来邮件）
		myui.Show(m.metaExpanded, func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(12, 16),
				s.Radius(10),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Gap(8),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				renderMetaContactRow(m, "发件人", []string{email.FromName + " <" + email.FromEmail + ">"})
				if len(email.To) > 0 {
					renderMetaContactRow(m, "收件人", email.To)
				}
				if len(email.Cc) > 0 {
					renderMetaContactRow(m, "抄送", email.Cc)
				}
				renderMetaRow("时间", timeCN)
			})
		})

		// 6. 演示视觉头图（若存在）
		if email.Hero != nil {
			renderHeroBanner(email.Hero)
		}

		// 7. 邮件正文：真实 HTML 邮件优先在单例原生 WKWebView 中安全渲染，可随时切纯净纯文本
		useHTML := myui.NewMemo(func() bool {
			return email.BodyHTML != "" && m.htmlView != nil && !m.preferPlainText.Get()
		})
		myui.Show(useHTML, func() {
			myui.Box().Style(
				s.Width(s.Fill),
				s.Height(func() s.Length {
					h := m.htmlBodyHeight.Get()
					if h < 120 {
						h = 120
					}
					return s.Px(h)
				}),
				s.Radius(12),
				s.Overflow(s.Clip),
				s.Background(colMainBg),
			).Children(func() {
				myui.WebView(m.htmlView).Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		}, func() {
			renderPlainTextBody(email.BodyText)
		})

		// 8. 附件卡片区（点击一键下载并支持直接打开）
		if len(email.Attachments) > 0 {
			myui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(6, 0, 0, 0)).Children(func() {
				myui.Text("附件").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextMuted))
				myui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true)).Children(func() {
					for _, att := range email.Attachments {
						att := att
						myui.Row().Style(
							styleSecondaryBtn,
							s.Padding(10, 14),
							s.Radius(10),
							s.Gap(10),
							s.Align(s.Center),
						).OnClick(func() {
							m.DownloadAndOpenAttachment(email, att)
						}).Children(func() {
							myui.Row().Style(
								s.Width(32), s.Height(32), s.Radius(8),
								centerBoth, s.Background(colSubtleBg),
							).Children(func() {
								myui.Icon(icoDownload).Style(s.Width(15), s.Height(15), s.TextColor(colTextSecondary))
							})
							myui.Column().Style(s.Gap(2)).Children(func() {
								myui.Text(att.Filename).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
								myui.Text(mail.FormatByteSize(att.Size)).Style(s.FontSize(11), s.TextColor(colTextMuted))
							})
						})
					}
				})
			})
		}
	})
}

func renderPlainTextBody(body string) {
	paras := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n")
	myui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 2, 0), s.Gap(14)).Children(func() {
		for _, para := range paras {
			p := strings.TrimSpace(para)
			if p == "" {
				continue
			}
			myui.Text(p).Style(
				s.Width(s.Fill),
				s.FontSize(14.5),
				s.LineHeight(1.78),
				s.TextColor(colTextPrimary),
			)
		}
	})
}

func renderMetaRow(label, value string) {
	myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
		myui.Text(label).Style(s.Width(44), s.NoShrink(true), s.FontSize(12), s.TextColor(colTextMuted))
		myui.Text(value).Style(s.Grow(1), s.FontSize(12.5), s.TextColor(colTextPrimary))
	})
}

const maxVisibleMetaContacts = 6

func renderMetaContactRow(m *MailModel, label string, addrs []string) {
	valid := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			valid = append(valid, trimmed)
		}
	}
	if len(valid) == 0 {
		return
	}

	needCollapse := len(valid) > maxVisibleMetaContacts
	expanded := myui.NewSignal(false)

	renderChip := func(raw string) {
		rawName := extractDisplayName(raw)
		emailAddr := strings.TrimSpace(extractEmailAddr(raw))
		tip := emailAddr
		if tip == "" {
			tip = raw
		}
		myui.Row().Style(
			s.Padding(2, 8),
			s.Radius(6),
			s.Cursor(s.CursorPointer),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorderSubtle),
			s.Hover(s.Background(colAccentSoft), s.BorderColor(colSelBorder)),
			s.Pressed(s.Scale(0.97)),
			myui.Animate(trTactile),
		).Tooltip(tip).OnClick(func() {
			m.OpenContactHistory(rawName, raw)
		}).Children(func() {
			myui.Text(func() string {
				name, _ := m.ResolveContactDisplay(rawName, raw)
				return name
			}).Style(s.FontSize(12.5), s.TextColor(colTextPrimary))
		})
	}

	myui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).Children(func() {
		myui.Text(label).Style(
			s.Width(44),
			s.NoShrink(true),
			s.Padding(4, 0, 0, 0),
			s.FontSize(12),
			s.TextColor(colTextMuted),
		)
		myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			firstCount := len(valid)
			if needCollapse {
				firstCount = maxVisibleMetaContacts
			}
			for _, raw := range valid[:firstCount] {
				renderChip(raw)
			}
			if needCollapse {
				rest := valid[firstCount:]
				myui.Show(expanded, func() {
					for _, raw := range rest {
						renderChip(raw)
					}
				})
				moreCount := len(rest)
				myui.Row().Style(
					s.Padding(2, 8),
					s.Radius(6),
					s.Cursor(s.CursorPointer),
					s.Background(colSubtleBg),
					s.BorderWidth(1),
					s.BorderColor(colBorder),
					s.Hover(s.Background(colNavHover), s.BorderColor(colBorderStrong)),
					s.Pressed(s.Scale(0.97)),
					myui.Animate(trTactile),
				).OnClick(func() {
					expanded.Set(!expanded.Peek())
				}).Children(func() {
					myui.Text(func() string {
						if expanded.Get() {
							return "收起"
						}
						return "查看更多 (+" + strconv.Itoa(moreCount) + ")"
					}).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
				})
			}
		})
	})
}

func renderHeroBanner(hero *mail.HeroCard) {
	myui.Box().Style(
		s.Width(s.Fill),
		s.Height(204),
		s.Radius(14),
		s.Overflow(s.Clip),
		myui.GradientFill(myui.LinearGradient{
			Angle: 125,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: s.Hex(hero.ToHex), At: 0},
				{Color: s.Hex(hero.MidHex), At: 0.48},
				{Color: s.Hex(hero.FromHex), At: 1},
			},
		}),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.16), Inset: true},
			s.BoxShadow{X: 0, Y: 8, Blur: 24, Color: s.RGBA(20, 16, 59, 0.16)},
		),
	).Children(func() {
		myui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			centerBoth,
			s.Padding(24),
			s.Gap(10),
		).Children(func() {
			myui.Row().Style(
				s.Height(22), s.Padding(0, 12), s.Radius(11), centerBoth,
				s.Background(s.RGBA(255, 255, 255, 0.12)),
				s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
			).Children(func() {
				myui.Text(hero.Badge).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(s.RGBA(255, 255, 255, 0.90)))
			})
			myui.Text(hero.Title).Style(s.FontSize(26), s.FontWeight(s.Bold), s.TextColor(s.Hex("#FFFFFF")))
			myui.Text(hero.Subtitle).Style(s.FontSize(13.5), s.TextColor(s.RGBA(255, 255, 255, 0.78)))
		})
	})
}
