package ui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/KevinXC5/plume/internal/mail"
)

// indexedText 为动态渲染的文本列表提供稳定唯一键值。
type indexedText struct {
	idx  int
	text string
}

func renderReaderPane(m *MailModel) {
	myui.Column().Style(stylePaneCardShell).Children(func() {
		myui.Column().Style(stylePaneCard).Children(func() {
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
								renderPlumeAppLogo(m.darkMode, 58)
								myui.Column().Style(centerBoth, s.Gap(6)).Children(func() {
									myui.Text("欢迎使用 Plume").Style(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(colTextPrimary))
									myui.Text("轻盈如羽，信达瞬息 · 添加你的邮箱账号立即开始收发邮件").Style(s.FontSize(13), s.TextColor(colTextMuted))
								})
								myui.Row().Style(
									s.Height(36), s.Padding(0, 20), s.Radius(999), centerBoth, s.Gap(7),
									s.Cursor(s.CursorPointer),
									s.Background(colArcPrimaryBg),
									s.BorderWidth(1), s.BorderColor(colArcPrimaryBorder),
									s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow}),
									s.Hover(s.Background(colArcPrimaryHover)),
									s.Pressed(s.Scale(0.97)),
									myui.Animate(trTactile),
								).OnClick(func() {
									m.OpenManageAccounts()
								}).Children(func() {
									myui.Icon(icoPlus).Style(s.Width(14), s.Height(14), s.TextColor(colArcPrimaryFg))
									myui.Text("添加第一个邮箱").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colArcPrimaryFg))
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
	})
}

func renderReaderToolbar(m *MailModel) {
	rightPad := float32(20)
	if isWindowsUI() {
		rightPad = winReaderToolbarRightInset
	}
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(44),
		s.Padding(0, rightPad, 0, 20),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(colBorderSubtle),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
	).DragWindow().Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			var snoozeBtn myui.Element
			// Arc UI Expanding Button Group：悬停按当前字数精确展宽并顺滑推动右侧图标，支持原地绿色确认反馈
			renderArcExpandingButtonGroup(m.toolbarHoveredID, m.toolbarConfirmID, []ArcExpandingAction{
				{
					ID:    "reply",
					Icon:  icoReply,
					Label: "回复",
					OnClick: func() {
						m.OpenReplyCompose("回复", "")
					},
				},
				{
					ID:    "reply-all",
					Icon:  icoReplyAll,
					Label: "回复全部",
					OnClick: func() {
						m.OpenReplyCompose("回复全部", "")
					},
				},
				{
					ID:    "forward",
					Icon:  icoForward,
					Label: "转发",
					OnClick: func() {
						m.OpenReplyCompose("转发", "")
					},
				},
				{
					ID:           "archive",
					Icon:         icoArchive,
					Label:        "归档",
					ConfirmLabel: "已归档",
					OnClick: func() {
						if cur := m.selectedMessage.Peek(); cur != nil {
							m.ArchiveMessage(cur.ID)
							m.flashToolbarConfirm("archive")
						}
					},
				},
				{
					ID: "star",
					IconFn: func() *myui.SVG {
						if cur := m.selectedMessage.Get(); cur != nil && cur.Starred {
							return icoStarFilled
						}
						return icoStar
					},
					IconColorFn: func() s.Color {
						if cur := m.selectedMessage.Get(); cur != nil && cur.Starred {
							return colAccentAmber
						}
						return colTextSecondary
					},
					Label: "标星",
					LabelFn: func() string {
						if cur := m.selectedMessage.Get(); cur != nil && cur.Starred {
							return "取消红旗"
						}
						return "标星"
					},
					OnClick: func() {
						if cur := m.selectedMessage.Peek(); cur != nil {
							m.ToggleStar(cur.ID)
						}
					},
				},
				{
					ID:        "snooze",
					Icon:      icoClock,
					Label:     "稍后",
					AnchorRef: &snoozeBtn,
					OnClick: func() {
						m.snoozeMenuOpen.Set(!m.snoozeMenuOpen.Peek())
					},
				},
				{
					ID:           "delete",
					Icon:         icoTrash,
					Label:        "删除",
					ConfirmLabel: "已删除",
					Danger:       true,
					OnClick: func() {
						if cur := m.selectedMessage.Peek(); cur != nil {
							m.DeleteMessage(cur.ID)
							m.flashToolbarConfirm("delete")
						}
					},
				},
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
				renderPopoverItem(icoCommand, "打开命令面板", primaryShortcutLabel("K"), func() {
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
				_, _, hasReal := m.AISummaryTextFor(emailID)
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
			aiSummaryText := func() string {
				txt, _, _ := m.AISummaryTextFor(emailID)
				return txt
			}
			aiReplies := myui.NewMemoFunc(func() []indexedText {
				_, reps, _ := m.AISummaryTextFor(emailID)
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
						myui.Icon(icoSparkles).Style(s.Width(14), s.Height(14), s.TextColor(colTextPrimary))
						myui.Text("AI 智能摘要").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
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
							renderArcActionButton(ArcActionButtonSpec{
								Variant:   ArcBtnPrimary,
								Height:    29,
								PaddingX:  13,
								FontSize:  12,
								IdleLabel: "前往配置 AI",
								OnClick: func() {
									m.OpenAISettings()
								},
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
						m.aiMarkdownOpts.WrapCode = true
						if m.aiMarkdownOpts.OnLink == nil {
							m.aiMarkdownOpts.OnLink = func(dest string) {
								if myui.SafeToOpen(dest) {
									go func(u string) { _ = mygo.Shell.OpenExternal(u) }(dest)
								}
							}
						}
						myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
							markdown.View(aiSummaryText, &m.aiMarkdownOpts)

							myui.Show(hasReplies, func() {
								myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Padding(2, 0, 0, 0)).Children(func() {
									myui.For(aiReplies, func(it indexedText) string {
										return strconv.Itoa(it.idx) + ":" + it.text
									}, func(it indexedText) {
										qr := it.text
										myui.Row().Style(
											styleSecondaryBtn,
											s.Padding(5, 11),
											s.Radius(999),
											s.Gap(5),
											s.Align(s.Center),
										).OnClick(func() {
											m.OpenReplyCompose("回复", qr)
										}).Children(func() {
											myui.Icon(icoReply).Style(s.Width(11.5), s.Height(11.5), s.TextColor(colTextSecondary))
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

		// 6. 附件卡片区（紧邻收件人详情卡片下方，附带常见文件类型图标，点击一键下载并打开）
		if len(email.Attachments) > 0 {
			myui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
					for _, att := range email.Attachments {
						renderAttachmentCard(m, email, att)
					}
				})
			})
		}

		// 7. 演示视觉头图（若存在）
		if email.Hero != nil {
			renderHeroBanner(email.Hero)
		}

		// 8. 邮件正文：真实 HTML 邮件优先在单例原生 WKWebView 中安全渲染，可随时切纯净纯文本
		useHTML := myui.NewMemo(func() bool {
			return email.HasHTML() && m.htmlView != nil && !m.preferPlainText.Get()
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
	})
}

func renderAttachmentCard(m *MailModel, email mail.Message, att mail.Attachment) {
	tip := att.Filename
	if att.Size > 0 {
		tip += " (" + mail.FormatByteSize(att.Size) + ")"
	}
	hovered := myui.NewSignal(false)
	menuActive := myui.NewMemo(func() bool {
		st := m.attachContextMenu.Get()
		return st.Open && st.Msg.ID == email.ID && st.Att.ID == att.ID
	})
	showActions := myui.NewMemo(func() bool {
		return hovered.Get() || menuActive.Get()
	})

	myui.Row().Style(
		styleSecondaryBtn,
		s.Padding(8, 10),
		s.Radius(10),
		s.Gap(9),
		s.MinWidth(236),
		s.MaxWidth(296),
		s.Align(s.Center),
	).Tooltip(tip).OnHover(func(in bool) {
		hovered.Set(in)
	}).OnPointer(func(ev myui.PointerEvent) {
		if isContextMenuTrigger(ev) {
			openAttachmentContextMenu(m.attachContextMenu, ev.Window.X, ev.Window.Y, email, att)
		}
	}).OnClick(func() {
		// 默认点击附件卡片触发「另存为」弹窗选择目标保存位置
		m.SaveAttachmentAs(email, att)
	}).Children(func() {
		renderAttachmentTypeIcon(att.Filename, att.ContentType)
		myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			myui.Text(att.Filename).Style(
				s.FontSize(12),
				s.FontWeight(s.Medium),
				s.TextColor(colTextPrimary),
				s.SingleLine(true),
			)
			myui.Row().Style(
				s.Width(s.Fill),
				s.Height(18),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(6),
			).Children(func() {
				myui.Text(mail.FormatByteSize(att.Size)).Style(
					s.FontSize(11),
					s.TextColor(colTextMuted),
					s.SingleLine(true),
				)
				myui.Show(showActions, func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
						myui.Row().Style(
							s.Height(18),
							s.Padding(0, 5),
							s.Radius(4),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.Hover(s.Background(colNavHover)),
						).Tooltip("复制文件").OnClick(func() {
							m.CopyAttachment(email, att)
						}).Children(func() {
							myui.Text("复制").Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.TextColor(colTextSecondary),
								s.SingleLine(true),
							)
						})
						myui.Row().Style(
							s.Height(18),
							s.Padding(0, 5),
							s.Radius(4),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.Hover(s.Background(colNavHover)),
						).Tooltip("选择位置保存").OnClick(func() {
							m.SaveAttachmentAs(email, att)
						}).Children(func() {
							myui.Text("保存").Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.TextColor(colAccentBlue),
								s.SingleLine(true),
							)
						})
						myui.Row().Style(
							s.Width(18),
							s.Height(18),
							s.Radius(4),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if menuActive.Get() {
									return colNavHover
								}
								return s.Transparent
							}),
							s.Hover(s.Background(colNavHover)),
						).Tooltip("更多操作").OnPointer(func(ev myui.PointerEvent) {
							if ev.Kind == myui.PointerPress && ev.Button == 0 {
								openAttachmentContextMenu(m.attachContextMenu, ev.Window.X, ev.Window.Y+12, email, att)
							}
						}).OnClick(func() {
							// 消费点击事件避免冒泡触发外层卡片默认保存弹窗
						}).Children(func() {
							myui.Icon(icoMore).Style(s.Width(12), s.Height(12), s.TextColor(colTextSecondary))
						})
					})
				})
			})
		})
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

const metaContactsScrollMaxHeight float32 = 108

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

	renderChip := func(raw string) {
		rawName := extractDisplayName(raw)
		emailAddr := strings.TrimSpace(extractEmailAddr(raw))
		tip := emailAddr
		if tip == "" {
			tip = raw
		}
		myui.Row().Style(
			s.Padding(2, 7),
			s.Radius(6),
			s.Align(s.Center),
			s.Gap(2),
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
			}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
			if emailAddr != "" {
				showEmail := myui.NewMemo(func() bool {
					name, resolvedEmail := m.ResolveContactDisplay(rawName, raw)
					addr := resolvedEmail
					if addr == "" {
						addr = emailAddr
					}
					return addr != "" && !strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(addr))
				})
				myui.Show(showEmail, func() {
					myui.Text(func() string {
						_, resolvedEmail := m.ResolveContactDisplay(rawName, raw)
						addr := resolvedEmail
						if addr == "" {
							addr = emailAddr
						}
						return "<" + addr + ">"
					}).Style(s.FontSize(11.5), s.TextColor(colTextMuted))
				})
			}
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
		myui.ScrollView().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MaxHeight(metaContactsScrollMaxHeight),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5), s.Align(s.Center)).Children(func() {
				for _, raw := range valid {
					renderChip(raw)
				}
			})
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
