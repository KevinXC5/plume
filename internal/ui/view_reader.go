package ui

import (
	"strconv"
	"strings"
	"time"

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

// readerGroupViewKey 描述阅读区顶层结构签名：仅当选中的组或其成员列表发生变化时重建，
// 组内手风琴切换展开项或单封标星/已读变化不触发整页重建。
type readerGroupViewKey struct {
	empty     bool
	groupKey  string
	kind      MessageGroupKind
	leadID    string
	memberSig string
}

func computeReaderGroupViewKey(g *MessageGroup) readerGroupViewKey {
	if g == nil || len(g.Messages) == 0 {
		return readerGroupViewKey{empty: true}
	}
	var b strings.Builder
	for i, msg := range g.Messages {
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString(msg.ID)
	}
	return readerGroupViewKey{
		groupKey:  g.Key,
		kind:      g.Kind,
		leadID:    g.LeadID,
		memberSig: b.String(),
	}
}

func renderReaderPane(m *MailModel) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textMutedCol := uiTextMutedCol()

	groupViewKey := myui.NewMemo(func() readerGroupViewKey {
		return computeReaderGroupViewKey(m.selectedGroup.Get())
	})

	myui.Column().Style(stylePaneCardShell).Children(func() {
		myui.Column().Style(paneCardAttr(smartisan)).Children(func() {
			renderReaderToolbar(m)

			myui.ScrollView().TrackScroll(m.readerScroll).Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.MinHeight(0),
			).Children(func() {
				myui.DynamicOn(groupViewKey.Get, func(vk readerGroupViewKey) {
					g := m.selectedGroup.Peek()
					if vk.empty || g == nil || len(g.Messages) == 0 {
						hasNoAccts := myui.NewMemo(func() bool { return len(m.accounts.Get()) == 0 })
						myui.Show(hasNoAccts, func() {
							// 全新安装无账号时的干净欢迎页（零虚假示例数据）
							myui.Column().Style(s.Width(s.Fill), s.Padding(120, 32), centerBoth, s.Gap(16)).Children(func() {
								renderPlumeAppLogo(m.darkMode, 58)
								myui.Column().Style(centerBoth, s.Gap(6)).Children(func() {
									myui.Text("欢迎使用 Plume").Style(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(textPriCol))
									myui.Text("轻盈如羽，信达瞬息 · 添加你的邮箱账号立即开始收发邮件").Style(s.FontSize(13), s.TextColor(textMutedCol))
								})
								welcomeAddHovered := myui.NewSignal(false)
								if smartisan {
									btnFg := primaryBtnTextColor(true)
									myui.Row().Style(
										s.Height(36), s.Padding(0, 20), centerBoth, s.Gap(7),
										s.Cursor(s.CursorPointer),
										smPrimaryButtonAttr(true, "accent", 8.5, true),
									).OnHover(func(in bool) {
										welcomeAddHovered.Set(in)
									}).OnClick(func() {
										m.OpenManageAccounts()
									}).Children(func() {
										myui.Icon(icoPlus).Style(
											s.Width(14), s.Height(14), s.TextColor(btnFg),
											s.Rotate(func() float32 {
												if welcomeAddHovered.Get() {
													return 90
												}
												return 0
											}),
											myui.Animate(trTactile),
										)
										myui.Text("添加第一个邮箱").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(btnFg))
									})
								} else {
									myui.Row().Style(
										s.Height(36), s.Padding(0, 20), s.Radius(999), centerBoth, s.Gap(7),
										s.Cursor(s.CursorPointer),
										s.Background(func() s.Color {
											if welcomeAddHovered.Get() {
												return colArcPrimaryHover
											}
											return colArcPrimaryBg
										}),
										s.BorderWidth(1), s.BorderColor(colArcPrimaryBorder),
										s.Shadow(func() s.BoxShadow {
											if welcomeAddHovered.Get() {
												return s.BoxShadow{X: 0, Y: 4, Blur: 12, Color: colPopShadow}
											}
											return s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow}
										}),
										s.Hover(s.Scale(1.035), s.Y(-0.5)),
										s.Pressed(s.Scale(0.93), s.Y(0.5)),
										myui.Animate(trTactile),
									).OnHover(func(in bool) {
										welcomeAddHovered.Set(in)
									}).OnClick(func() {
										m.OpenManageAccounts()
									}).Children(func() {
										myui.Icon(icoPlus).Style(
											s.Width(14), s.Height(14), s.TextColor(colArcPrimaryFg),
											s.Rotate(func() float32 {
												if welcomeAddHovered.Get() {
													return 90
												}
												return 0
											}),
											myui.Animate(trTactile),
										)
										myui.Text("添加第一个邮箱").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colArcPrimaryFg))
									})
								}
							})
						}, func() {
							myui.Column().Style(s.Width(s.Fill), s.Padding(80, 24), centerBoth, s.Gap(8)).Children(func() {
								myui.Icon(icoMail).Style(s.Width(32), s.Height(32), s.TextColor(colTextSubtle))
								myui.Text("选择一封邮件开始阅读").Style(s.FontSize(14), s.TextColor(textMutedCol))
							})
						})
						return
					}
					if len(g.Messages) > 1 {
						renderGroupedEmailsContent(m, *g)
						return
					}
					renderEmailDetailContent(m, g.Messages[0])
				})
			})
		})
	})
}

func renderReaderToolbar(m *MailModel) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	popItemHover := colNavHover
	if smartisan {
		popItemHover = smCardHover
	}
	rightPad := float32(20)
	if isWindowsUI() {
		rightPad = winReaderToolbarRightInset
	}
	var toolbarSurface s.Attr
	if smartisan {
		toolbarSurface = smChromeTopAttr(true)
	} else {
		toolbarSurface = s.Of(
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(colBorderSubtle),
		)
	}
	bottomPad := float32(0)
	if isDarwinUI() {
		// macOS 下与左/中栏及红绿灯垂直中心（25.5pt）保持同一水平基准线
		bottomPad = 7
	}
	myui.Row().Style(
		s.Width(s.Fill),
		s.Height(44),
		s.Padding(0, rightPad, bottomPad, 20),
		toolbarSurface,
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
	).DragWindow().Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			isDraftSelected := myui.NewMemo(func() bool {
				cur := m.selectedMessage.Get()
				return cur != nil && IsDraftMessage(*cur)
			})
			myui.Show(isDraftSelected, func() {
				if smartisan {
					btnFg := primaryBtnTextColor(true)
					myui.Row().Label("继续编辑").Style(
						smPrimaryButtonAttr(true, "accent", 7.5, true),
						s.Height(30),
						s.Padding(0, 12),
						centerBoth,
						s.Gap(6),
						s.Cursor(s.CursorPointer),
					).OnClick(func() {
						if cur := m.selectedMessage.Peek(); cur != nil {
							m.OpenDraftCompose(*cur)
						}
					}).Children(func() {
						myui.Icon(icoCompose).Style(s.Width(13), s.Height(13), s.TextColor(btnFg))
						myui.Text("继续编辑").Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(btnFg))
					})
				} else {
					renderArcActionButton(ArcActionButtonSpec{
						Variant:   ArcBtnPrimary,
						Height:    30,
						PaddingX:  13,
						FontSize:  12.5,
						IconSize:  13,
						IdleIcon:  icoCompose,
						IdleLabel: "继续编辑",
						OnClick: func() {
							if cur := m.selectedMessage.Peek(); cur != nil {
								m.OpenDraftCompose(*cur)
							}
						},
					})
				}
			})

			var snoozeBtn myui.Element
			// Arc UI Expanding Button Group：悬停按当前字数精确展宽并顺滑推动右侧图标，支持原地绿色确认反馈
			renderArcExpandingButtonGroup(m.toolbarHoveredID, m.toolbarConfirmID, []ArcExpandingAction{
				{
					ID:        "reply",
					Icon:      icoReply,
					Label:     "回复",
					VisibleFn: func() bool { return !isDraftSelected.Get() },
					OnClick: func() {
						m.OpenReplyCompose("回复", "")
					},
				},
				{
					ID:        "reply-all",
					Icon:      icoReplyAll,
					Label:     "回复全部",
					VisibleFn: func() bool { return !isDraftSelected.Get() },
					OnClick: func() {
						m.OpenReplyCompose("回复全部", "")
					},
				},
				{
					ID:        "forward",
					Icon:      icoForward,
					Label:     "转发",
					VisibleFn: func() bool { return !isDraftSelected.Get() },
					OnClick: func() {
						m.OpenReplyCompose("转发", "")
					},
				},
				{
					ID:           "archive",
					Icon:         icoArchive,
					Label:        "归档",
					ConfirmLabel: "已归档",
					VisibleFn:    func() bool { return !isDraftSelected.Get() },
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
					ID:    "snooze",
					Icon:  icoClock,
					Label: "稍后",
					IconColorFn: func() s.Color {
						if cur := m.selectedMessage.Get(); cur != nil && !cur.SnoozedUntil.IsZero() {
							return colAccentAmber
						}
						return colTextSecondary
					},
					LabelFn: func() string {
						if cur := m.selectedMessage.Get(); cur != nil && !cur.SnoozedUntil.IsZero() {
							return FormatSnoozeBadge(cur.SnoozedUntil)
						}
						return "稍后"
					},
					VisibleFn:            func() bool { return !isDraftSelected.Get() },
					ActiveFn:             m.snoozeMenuOpen.Get,
					KeepExpandedOnActive: true,
					AnchorRef:            &snoozeBtn,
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
				styleArcPopover(panel, 212)
				myui.DynamicOn(m.snoozeMenuOpen.Get, func(open bool) {
					if !open {
						return
					}
					cur := m.selectedMessage.Peek()
					if cur != nil && !cur.SnoozedUntil.IsZero() {
						renderPopoverItem(icoClose, "取消稍后提醒", FormatSnoozeBadge(cur.SnoozedUntil), func() {
							m.snoozeMenuOpen.Set(false)
							if target := m.selectedMessage.Peek(); target != nil {
								m.UnsnoozeMessage(target.ID)
							}
						})
					}
					for _, opt := range BuildSnoozeMenuOptions(time.Now()) {
						opt := opt
						renderPopoverItem(icoClock, opt.Label, opt.TimeHint, func() {
							m.snoozeMenuOpen.Set(false)
							if target := m.selectedMessage.Peek(); target != nil {
								m.SnoozeMessage(target.ID, opt.Target, opt.ToastDesc)
							}
						})
					}
				})
			})

			var moreBtn myui.Element
			moreHovered := myui.NewSignal("")
			renderArcExpandingButtonGroup(moreHovered, nil, []ArcExpandingAction{
				{
					ID:                   "more",
					Icon:                 icoMore,
					Label:                "更多",
					CollapsedWidth:       24,
					ActiveFn:             m.moreMenuOpen.Get,
					KeepExpandedOnActive: true,
					AnchorRef:            &moreBtn,
					OnClick: func() {
						m.moreMenuOpen.Set(!m.moreMenuOpen.Peek())
					},
				},
			})
			myui.Popover(moreBtn, m.moreMenuOpen, func(panel myui.Element) {
				styleArcPopover(panel, 196)
				renderPopoverItem(icoMailUnread, "标记为未读", "", func() {
					m.moreMenuOpen.Set(false)
					if cur := m.selectedMessage.Peek(); cur != nil {
						m.MarkUnread(cur.ID)
					}
				})
				myui.Row().Style(
					s.Width(s.Fill),
					s.Height(30),
					s.Padding(0, 9),
					s.Radius(7),
					s.Align(s.Center),
					s.Gap(8),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(popItemHover)),
					s.Pressed(s.Scale(0.98)),
					myui.Animate(trTactile),
				).OnClick(func() {
					m.moreMenuOpen.Set(false)
					if cur := m.selectedMessage.Peek(); cur != nil {
						m.ToggleAggregateSender(*cur)
					}
				}).Children(func() {
					myui.Icon(icoLayers).Style(s.Width(13.5), s.Height(13.5), s.TextColor(textSecCol))
					myui.Text(func() string {
						if cur := m.selectedMessage.Get(); cur != nil && m.IsSenderAggregated(cur.FromName, cur.FromEmail) {
							return "取消聚合该发件人"
						}
						return "聚合该发件人邮件"
					}).Style(s.FontSize(12.5), s.TextColor(textPriCol), s.SingleLine(true))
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

		// 右侧：AI 摘要可展开胶囊按钮（与左侧操作工具胶囊同源悬停展开与按压回弹动效）
		myui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
			aiHovered := myui.NewSignal("")
			renderArcExpandingButtonGroup(aiHovered, nil, []ArcExpandingAction{
				{
					ID:             "ai-summary",
					Icon:           icoSparkles,
					Label:          "AI 摘要",
					CollapsedWidth: 24,
					LabelFn: func() string {
						if m.aiSummaryOpen.Get() {
							return "收起摘要"
						}
						return "AI 摘要"
					},
					IconColorFn: func() s.Color {
						if m.aiSummaryOpen.Get() || aiHovered.Get() == "ai-summary" {
							return colAccentIndigo
						}
						return colTextSecondary
					},
					ActiveFn: m.aiSummaryOpen.Get,
					OnClick: func() {
						m.ToggleAISummary()
					},
				},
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
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()

	_, timeFull, timeCN := mail.FormatMessageTimes(email.Date)
	avatarSeed := email.FromEmail
	if avatarSeed == "" {
		avatarSeed = email.FromName
	}
	avBg, avFg, avBorder := avatarColorsFor(avatarSeed)

	var hintBannerSurface s.Attr
	var metaCardSurface s.Attr
	if smartisan {
		hintBannerSurface = s.Of(
			s.Radius(10.5),
			s.Background(smCardElevated),
			s.BorderWidth(1),
			s.BorderColor(smBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: smInputInset, Inset: true},
				s.BoxShadow{X: 0, Y: -0.75, Blur: 0, Color: smPressBotHi, Inset: true},
			),
		)
		metaCardSurface = s.Of(
			s.Radius(10),
			s.Background(smCardElevated),
			s.BorderWidth(1),
			s.BorderColor(smBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: smInputInset, Inset: true},
				s.BoxShadow{X: 0, Y: -0.75, Blur: 0, Color: smPressBotHi, Inset: true},
			),
		)
	} else {
		hintBannerSurface = s.Of(
			s.Radius(11),
			s.Background(colBannerBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
		)
		metaCardSurface = s.Of(
			s.Radius(10),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
		)
	}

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
				return !m.IsSenderAggregated(email.FromName, email.FromEmail)
			})
			myui.Show(showHint, func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(9, 14),
					hintBannerSurface,
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(12),
					s.Exit(s.Opacity(0), s.Y(-6)),
					myui.Animate(trExpandPanel),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(9), s.MinWidth(0), s.Grow(1)).Children(func() {
						myui.Icon(icoLayers).Style(s.Width(14.5), s.Height(14.5), s.TextColor(textSecCol))
						myui.Text(email.AggregateHint).Style(s.FontSize(12.5), s.TextColor(textSecCol))
					})
					myui.Row().Style(
						secondaryBtnAttr(),
						s.Height(27),
						s.Padding(0, 11),
						centerBoth,
					).OnClick(func() {
						m.AggregateSenderByMsg(email)
					}).Children(func() {
						myui.Text("立即聚合").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(textPriCol))
					})
				})
			})
		}

		// 2. AI 摘要弹簧展开卡片（对接真实 AI 缓存、加载态、错态与配置引导）
		renderAISummaryCard(m, email.ID)

		// 3. 邮件主标题
		myui.Text(email.Subject).Style(
			s.Width(s.Fill),
			s.FontSize(22),
			s.FontWeight(s.Bold),
			s.LineHeight(1.32),
			s.TextColor(textPriCol),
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
					s.Hover(s.Background(uiSubtleBg())),
					myui.Animate(trTactile),
				).Tooltip(email.FromEmail).OnClick(func() {
					m.OpenContactHistory(email.FromName, email.FromEmail)
				}).Children(func() {
					myui.Text(func() string {
						name, _ := m.ResolveContactDisplay(email.FromName, email.FromEmail)
						return name
					}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(textPriCol))
					myui.Text(email.FromEmail).Style(s.FontSize(13), s.TextColor(textMutedCol))
				})
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				myui.Text(timeFull).Style(s.FontSize(12), s.TextColor(textMutedCol))
				renderArcStandaloneExpandingPill(ArcExpandingAction{
					ID:    "meta-toggle",
					Icon:  icoChevronDown,
					Label: "详情",
					LabelFn: func() string {
						if m.metaExpanded.Get() {
							return "收起"
						}
						return "详情"
					},
					IconRotateFn: func() float32 {
						if m.metaExpanded.Get() {
							return 0
						}
						return -90
					},
					OnClick: func() {
						m.metaExpanded.Set(!m.metaExpanded.Peek())
					},
				}, 24, false)
			})
		})

		// 5. 默认展开的联系人详情卡片（发件人 / 收件人 / 抄送人均可点击查看历史往来邮件）
		myui.Show(m.metaExpanded, func() {
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(12, 16),
				metaCardSurface,
				s.Gap(8),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-4)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				renderMetaContactRow(m, "发件人", []string{formatSenderMetaAddr(email.FromName, email.FromEmail)})
				if len(email.To) > 0 {
					renderMetaContactRow(m, "收件人", email.To)
				}
				if len(email.Cc) > 0 {
					renderMetaContactRow(m, "抄送", email.Cc)
				}
				renderMetaRow("时间", timeCN)
			})
		})

		// 6. 一次性验证码快捷复制条（仅识别到高置信度验证码时出现，支持补拉正文后响应式更新）
		detailEmailID := email.ID
		detailOTP := myui.NewMemo(func() string {
			if cur := m.selectedMessage.Get(); cur != nil && cur.ID == detailEmailID {
				return m.ExtractVerificationCodeFor(*cur)
			}
			return m.ExtractVerificationCodeFor(email)
		})
		myui.DynamicOn(detailOTP.Get, func(code string) {
			renderVerificationCodeBar(m, "reader:"+detailEmailID, code)
		})

		// 6.5 订阅邮件一键后台退订条（自动识别 RFC 8058 / mailto / 页脚退订链接）
		detailUnsub := myui.NewMemo(func() mail.UnsubscribeInfo {
			if cur := m.selectedMessage.Get(); cur != nil && cur.ID == detailEmailID {
				return m.DetectUnsubscribeFor(*cur)
			}
			return m.DetectUnsubscribeFor(email)
		})
		myui.DynamicOn(detailUnsub.Get, func(info mail.UnsubscribeInfo) {
			curMsg := email
			if cur := m.selectedMessage.Peek(); cur != nil && cur.ID == detailEmailID {
				curMsg = *cur
			}
			renderUnsubscribeBar(m, curMsg, info)
		})

		// 7. 附件卡片区（紧邻收件人详情卡片下方，附带常见文件类型图标，点击一键下载并打开）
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
		renderEmailBodyContent(m, email)
	})
}

// renderGroupedEmailsContent 渲染聚合邮件组的手风琴堆叠视图：
// 顶部展示聚合总标题与账号标识，默认展开最新一封，下方按时间顺序折叠排列其余全部邮件。
func renderGroupedEmailsContent(m *MailModel, group MessageGroup) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textMutedCol := uiTextMutedCol()

	acctID := group.AccountID
	fallbackLabel := group.AccountLabel
	fallbackColorHex := group.AccountColorHex
	hasAcctBadge := myui.NewMemo(func() bool {
		lbl, _ := m.AccountBadgeFor(acctID, fallbackLabel, fallbackColorHex)
		return lbl != ""
	})
	leadSnap := group.Lead

	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(16, 24, 36, 24),
		s.Gap(12),
		s.Enter(s.Opacity(0), s.Y(6)),
		myui.Animate(trReaderEnter),
	).Children(func() {
		// 1. 聚合总标题栏（发件人聚合显示「xxx 的所有邮件」，会话聚合显示会话主题）
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(0, 2, 12, 2),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(uiBorderSubtleCol()),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(12),
		).Children(func() {
			myui.Text(func() string {
				if group.Kind == GroupSender {
					name, _ := m.ResolveContactDisplay(group.SenderName, group.SenderEmail)
					if strings.TrimSpace(name) == "" {
						name = group.SenderEmail
					}
					return name + " 的所有邮件"
				}
				return group.Title
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(16),
				s.FontWeight(s.Bold),
				s.TextColor(textPriCol),
				s.SingleLine(true),
			)

			myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
				myui.Text("共 " + strconv.Itoa(len(group.Messages)) + " 封").Style(
					s.FontSize(12),
					s.TextColor(textMutedCol),
					s.SingleLine(true),
				)
				myui.Show(hasAcctBadge, func() {
					var badgeSurface s.Attr
					if smartisan {
						badgeSurface = s.Dynamic(func() s.Attr {
							_, colHex := m.AccountBadgeFor(acctID, fallbackLabel, fallbackColorHex)
							bg, fg := tagColorsForHex(colHex)
							return smMiniTagAttr(true, fg, bg, 5.5)
						})
					} else {
						badgeSurface = s.Of(
							s.Radius(5),
							s.Background(func() s.Color {
								_, colHex := m.AccountBadgeFor(acctID, fallbackLabel, fallbackColorHex)
								bg, _ := tagColorsForHex(colHex)
								return bg
							}),
						)
					}
					myui.Row().Style(
						s.Height(19),
						s.Padding(0, 7),
						s.NoShrink(true),
						centerBoth,
						badgeSurface,
					).Children(func() {
						myui.Text(func() string {
							lbl, _ := m.AccountBadgeFor(acctID, fallbackLabel, fallbackColorHex)
							return lbl
						}).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.TextColor(func() s.Color {
								_, colHex := m.AccountBadgeFor(acctID, fallbackLabel, fallbackColorHex)
								_, fg := tagColorsForHex(colHex)
								return fg
							}),
						)
					})
				})
				if group.Kind == GroupSender {
					myui.Row().Style(
						secondaryBtnAttr(),
						s.Height(24),
						s.Padding(0, 9),
						centerBoth,
					).OnClick(func() {
						m.UnaggregateSenderByMsg(leadSnap)
					}).Children(func() {
						myui.Text("取消聚合").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(textPriCol))
					})
				}
			})
		})

		// 2. 手风琴堆叠列表：按时间从新到旧排列，点击任意折叠行切换展开并自动收起上一封
		myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for _, initialMsg := range group.Messages {
				renderGroupedAccordionItem(m, initialMsg)
			}
		})
	})
}

// renderGroupedAccordionItem 渲染聚合阅读区中的单封邮件卡片（折叠紧凑行 / 展开完整阅读卡）。
func renderGroupedAccordionItem(m *MailModel, initial mail.Message) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()
	rowHoverBg := uiRowHoverBg()

	msgID := initial.ID
	avatarSeed := initial.FromEmail
	if avatarSeed == "" {
		avatarSeed = initial.FromName
	}
	avBg, avFg, avBorder := avatarColorsFor(avatarSeed)

	// 从当前选中组实时投影该封邮件的最新状态（已读、标星、按需补拉后的完整正文）
	liveMsg := myui.NewMemoFunc(func() mail.Message {
		if g := m.selectedGroup.Get(); g != nil {
			for _, it := range g.Messages {
				if it.ID == msgID {
					return it
				}
			}
		}
		return initial
	}, nil)

	isExpanded := myui.NewMemo(func() bool {
		return m.expandedReaderID.Get() == msgID
	})
	isUnread := myui.NewMemo(func() bool {
		return liveMsg.Get().Unread
	})
	isStarred := myui.NewMemo(func() bool {
		return liveMsg.Get().Starred
	})
	hasAttach := myui.NewMemo(func() bool {
		return liveMsg.Get().HasAttach
	})

	// 注意：不使用 s.Exit 过渡动画包裹含原生 WebView 的展开体，避免切换瞬间出现双 WebView 挂载。
	myui.DynamicOn(isExpanded.Get, func(expanded bool) {
		msg := liveMsg.Peek()
		timeLabel := formatGroupMessageTime(msg.Date)
		_, _, timeCN := mail.FormatMessageTimes(msg.Date)

		if !expanded {
			// 折叠行：头像 + 发件人 + 主题 + 附件/标星 + 右侧时间，点击立即展开
			var collapsedSurface s.Attr
			if smartisan {
				collapsedSurface = s.Of(
					smCardAttr(true, 10),
					s.Hover(s.Background(smCardHover), s.BorderColor(smInputBorder)),
				)
			} else {
				collapsedSurface = s.Of(
					s.Radius(10),
					s.Background(colCardBg),
					s.BorderWidth(1),
					s.BorderColor(colBorderSubtle),
					s.Hover(s.Background(colRowHover), s.BorderColor(colBorder)),
				)
			}
			myui.Row().
				Label("展开邮件：" + msg.Subject).
				Style(
					s.Width(s.Fill),
					s.Padding(10, 14),
					collapsedSurface,
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(12),
					s.Cursor(s.CursorPointer),
					s.Pressed(s.Scale(0.995)),
					myui.Animate(trRow),
				).OnClick(func() {
				m.SelectReaderMessage(msgID)
			}).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(9), s.MinWidth(0), s.Grow(1)).Children(func() {
					myui.Show(isUnread, func() {
						if smartisan {
							renderStatusLed(smAccent, 6, true)
						} else {
							myui.Box().Style(
								s.Width(6),
								s.Height(6),
								s.Radius(3),
								s.NoShrink(true),
								s.Background(colAccentBlue),
							)
						}
					})
					myui.Row().Style(
						s.Width(26), s.Height(26), s.Radius(13), s.NoShrink(true),
						centerBoth,
						s.Background(avBg),
						s.BorderWidth(1),
						s.BorderColor(avBorder),
					).Children(func() {
						myui.Text(func() string {
							name, _ := m.ResolveContactDisplay(msg.FromName, msg.FromEmail)
							return contactAvatarInitial(name, msg.AvatarText)
						}).Style(
							s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(avFg),
						)
					})
					myui.Text(func() string {
						name, _ := m.ResolveContactDisplay(msg.FromName, msg.FromEmail)
						return name
					}).Style(
						s.FontSize(13),
						s.FontWeight(s.Semibold),
						s.TextColor(textPriCol),
						s.NoShrink(true),
						s.SingleLine(true),
					)
					myui.Text(msg.Subject).Style(
						s.FontSize(12.5),
						s.TextColor(textSecCol),
						s.SingleLine(true),
					)
					myui.Show(hasAttach, func() {
						myui.Icon(icoPaperclip).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.TextColor(textMutedCol))
					})
				})

				myui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
					myui.Show(isStarred, func() {
						myui.Icon(icoStarFilled).Style(s.Width(11.5), s.Height(11.5), s.TextColor(colAccentAmber))
					})
					myui.Text(timeLabel).Style(
						s.FontSize(12),
						s.TextColor(textMutedCol),
						s.SingleLine(true),
					)
				})
			})
			return
		}

		// 展开态阅读卡：发件人头部 + 可折叠元数据详情卡 + AI 摘要 + 主题 + 附件 + 完整正文
		var expandedCardSurface s.Attr
		var metaCardSurface s.Attr
		if smartisan {
			expandedCardSurface = s.Of(
				smCardAttr(true, 11.5),
				s.BorderColor(smInputBorder),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
					s.BoxShadow{X: 0, Y: 3, Blur: 10, Color: smCardShadow},
				),
			)
			metaCardSurface = s.Of(
				s.Radius(10),
				s.Background(smCardElevated),
				s.BorderWidth(1),
				s.BorderColor(smBorder),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: smInputInset, Inset: true},
					s.BoxShadow{X: 0, Y: -0.75, Blur: 0, Color: smPressBotHi, Inset: true},
				),
			)
		} else {
			expandedCardSurface = s.Of(
				s.Radius(12),
				s.Background(colCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 10, Color: colSecBtnShadow}),
			)
			metaCardSurface = s.Of(
				s.Radius(10),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
			)
		}
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(16, 20, 22, 20),
			expandedCardSurface,
			s.Gap(14),
		).Children(func() {
			// 发件人头部行（点击头部整行空白或头像/发件人/时间区均可收起当前卡片，与折叠行点击展开对称）
			myui.Row().
				Label("展开头部：" + msg.Subject).
				Style(
					s.Width(s.Fill),
					s.Padding(6, 8),
					s.Margin(-6, -8, 0, -8),
					s.Radius(8),
					s.Align(s.Start),
					s.Justify(s.SpaceBetween),
					s.Gap(12),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(rowHoverBg)),
					myui.Animate(trRow),
				).OnClick(func() {
				m.SelectReaderMessage(msgID)
			}).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(10), s.MinWidth(0), s.Grow(1)).Children(func() {
					myui.Row().Style(
						s.Width(34), s.Height(34), s.Radius(17), s.NoShrink(true),
						centerBoth,
						s.Background(avBg),
						s.BorderWidth(1),
						s.BorderColor(avBorder),
					).Children(func() {
						myui.Text(func() string {
							name, _ := m.ResolveContactDisplay(msg.FromName, msg.FromEmail)
							return contactAvatarInitial(name, msg.AvatarText)
						}).Style(
							s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(avFg),
						)
					})
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						myui.Row().Style(
							s.Align(s.Center), s.Gap(6), s.Wrap(true), s.MinWidth(0),
						).Children(func() {
							myui.Text(func() string {
								name, _ := m.ResolveContactDisplay(msg.FromName, msg.FromEmail)
								return name
							}).Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.TextColor(textPriCol))
							if msg.FromEmail != "" {
								myui.Text(msg.FromEmail).Style(s.FontSize(12.5), s.TextColor(textMutedCol))
							}
						})
						myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							if len(msg.To) > 0 {
								toCopy := msg.To
								myui.Text(func() string {
									return "发至 " + formatShortRecipient(m, toCopy)
								}).Style(
									s.FontSize(12),
									s.TextColor(textMutedCol),
									s.SingleLine(true),
								)
							}
							myui.Text(func() string {
								if m.metaExpanded.Get() {
									return "收起详情"
								}
								return "详情"
							}).Label("切换详情：" + msg.Subject).Style(
								s.FontSize(12),
								s.TextColor(textSecCol),
								s.Cursor(s.CursorPointer),
								s.Hover(s.TextColor(textPriCol)),
							).OnClick(func() {
								m.metaExpanded.Set(!m.metaExpanded.Peek())
							})
						})
					})
				})

				myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					renderArcStandaloneExpandingPill(ArcExpandingAction{
						ID:    "group-star-" + msgID,
						Label: "标星",
						LabelFn: func() string {
							if isStarred.Get() {
								return "取消红旗"
							}
							return "标星"
						},
						IconFn: func() *myui.SVG {
							if isStarred.Get() {
								return icoStarFilled
							}
							return icoStar
						},
						IconColorFn: func() s.Color {
							if isStarred.Get() {
								return colAccentAmber
							}
							return textMutedCol
						},
						OnClick: func() {
							m.ToggleStar(msgID)
						},
					}, 24, false)
					myui.Text(timeLabel).Style(s.FontSize(12), s.TextColor(textMutedCol), s.SingleLine(true))
					renderArcStandaloneExpandingPill(ArcExpandingAction{
						ID:           "group-collapse-" + msgID,
						ElementLabel: "收起邮件：" + msg.Subject,
						Icon:         icoChevronDown,
						Label:        "收起",
						IconRotateFn: func() float32 { return 180 },
						OnClick: func() {
							m.SelectReaderMessage(msgID)
						},
					}, 24, false)
				})
			})

			// 联系人与主题详情卡
			myui.Show(m.metaExpanded, func() {
				myui.Column().Style(
					s.Width(s.Fill),
					s.Padding(11, 14),
					metaCardSurface,
					s.Gap(7),
					s.Enter(s.Opacity(0), s.Y(-4)),
					s.Exit(s.Opacity(0), s.Y(-4)),
					myui.Animate(trExpandPanel),
				).Children(func() {
					renderMetaContactRow(m, "发件人", []string{formatSenderMetaAddr(msg.FromName, msg.FromEmail)})
					if len(msg.To) > 0 {
						renderMetaContactRow(m, "收件人", msg.To)
					}
					if len(msg.Cc) > 0 {
						renderMetaContactRow(m, "抄送", msg.Cc)
					}
					if strings.TrimSpace(msg.Subject) != "" {
						renderMetaRow("主题", msg.Subject)
					}
					renderMetaRow("时间", timeCN)
				})
			})

			// AI 智能摘要卡片（若打开）
			renderAISummaryCard(m, msgID)

			// 本封邮件主题标题
			if strings.TrimSpace(msg.Subject) != "" {
				myui.Text(msg.Subject).Style(
					s.Width(s.Fill),
					s.FontSize(15),
					s.FontWeight(s.Semibold),
					s.LineHeight(1.38),
					s.TextColor(textPriCol),
				)
			}

			// 一次性验证码快捷复制条（随补拉完整正文响应式更新）
			groupOTP := myui.NewMemo(func() string {
				return m.ExtractVerificationCodeFor(liveMsg.Get())
			})
			myui.DynamicOn(groupOTP.Get, func(code string) {
				renderVerificationCodeBar(m, "reader-group:"+msgID, code)
			})

			// 订阅邮件一键后台退订条（随补拉完整正文响应式更新）
			groupUnsub := myui.NewMemo(func() mail.UnsubscribeInfo {
				return m.DetectUnsubscribeFor(liveMsg.Get())
			})
			myui.DynamicOn(groupUnsub.Get, func(info mail.UnsubscribeInfo) {
				renderUnsubscribeBar(m, liveMsg.Peek(), info)
			})

			// 附件卡片区
			if len(msg.Attachments) > 0 {
				myui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
					myui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
						for _, att := range msg.Attachments {
							renderAttachmentCard(m, msg, att)
						}
					})
				})
			}

			// 演示头图（若存在）
			if msg.Hero != nil {
				renderHeroBanner(msg.Hero)
			}

			// 邮件正文（随补拉完整正文响应式更新）
			renderEmailBodyContentLive(m, liveMsg)
		})
	})
}

func formatShortRecipient(m *MailModel, to []string) string {
	if len(to) == 0 {
		return ""
	}
	raw := strings.TrimSpace(to[0])
	name, email := m.ResolveContactDisplay(extractDisplayName(raw), raw)
	label := name
	if label == "" {
		label = email
	}
	if label == "" {
		label = raw
	}
	if len(to) > 1 {
		return label + " 等 " + strconv.Itoa(len(to)) + " 人"
	}
	return label
}

func renderAISummaryCard(m *MailModel, emailID string) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()

	myui.Show(m.aiSummaryOpen, func() {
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

		var aiCardSurface s.Attr
		if smartisan {
			aiCardSurface = s.Of(
				smCardAttr(true, 11.5),
				myui.GradientFill(myui.LinearGradient{From: smChromeTopFrom, To: smCardElevated, Angle: 180}),
				s.BorderColor(smInputBorder),
			)
		} else {
			aiCardSurface = s.Of(
				s.Radius(12),
				s.Background(colAIBannerBg),
				s.BorderWidth(1),
				s.BorderColor(colAIBannerEdge),
			)
		}

		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(14, 16),
			aiCardSurface,
			s.Gap(10),
			s.Enter(s.Opacity(0), s.Y(-8), s.Scale(0.99)),
			s.Exit(s.Opacity(0), s.Y(-6), s.Scale(0.99)),
			myui.Animate(trExpandPanel),
		).Children(func() {
			headerStyle := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)}
			if smartisan {
				headerStyle = append(headerStyle, s.Padding(0, 0, 8, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(smBorderSubtle))
			}
			myui.Row().Style(headerStyle...).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					if smartisan {
						renderStatusLed(smAccent, 5.5, true)
						myui.Icon(icoSparkles).Style(s.Width(14), s.Height(14), s.TextColor(smAccent))
					} else {
						myui.Icon(icoSparkles).Style(s.Width(14), s.Height(14), s.TextColor(colTextPrimary))
					}
					myui.Text("AI 智能摘要").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(textPriCol))
				})
				renderArcCompactExpandingButtonGroup(nil, nil, []ArcExpandingAction{
					{
						ID:        "ai-regen",
						Icon:      icoRefresh,
						Label:     "重新生成",
						VisibleFn: canRegenerate.Get,
						OnClick: func() {
							m.RegenerateAISummary()
						},
					},
					{
						ID:    "ai-close",
						Icon:  icoClose,
						Label: "收起",
						OnClick: func() {
							m.aiSummaryOpen.Set(false)
						},
					},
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
							s.TextColor(textSecCol),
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
							s.TextColor(textSecCol),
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
							secondaryBtnAttr(),
							s.Height(28),
							s.Padding(0, 12),
							s.NoShrink(true),
							centerBoth,
						).OnClick(func() {
							m.RegenerateAISummary()
						}).Children(func() {
							myui.Text("重试").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(textPriCol))
						})
					})

				default:
					m.aiMarkdownOpts.WrapCode = true
					if m.aiMarkdownOpts.OnLink == nil {
						m.aiMarkdownOpts.OnLink = func(dest string) bool {
							if myui.SafeToOpen(dest) {
								go func(u string) { _ = mygo.Shell.OpenExternal(u) }(dest)
							}
							return true
						}
					}
					myui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						markdown.View(aiSummaryText, &m.aiMarkdownOpts)

						myui.Show(hasReplies, func() {
							replyBarStyle := []s.Attr{s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Padding(2, 0, 0, 0)}
							if smartisan {
								replyBarStyle = []s.Attr{
									s.Width(s.Fill), s.Gap(8), s.Wrap(true),
									s.Padding(10, 0, 0, 0),
									s.BorderWidth(1, 0, 0, 0),
									s.BorderColor(smBorderSubtle),
								}
							}
							myui.Row().Style(replyBarStyle...).Children(func() {
								myui.For(aiReplies, func(it indexedText) string {
									return strconv.Itoa(it.idx) + ":" + it.text
								}, func(it indexedText) {
									qr := it.text
									replyRadius := float32(999)
									if smartisan {
										replyRadius = 7.5
									}
									myui.Row().Style(
										secondaryBtnAttr(),
										s.Padding(5, 11),
										s.Radius(replyRadius),
										s.Gap(5),
										s.Align(s.Center),
									).OnClick(func() {
										m.OpenReplyCompose("回复", qr)
									}).Children(func() {
										myui.Icon(icoReply).Style(s.Width(11.5), s.Height(11.5), s.TextColor(textSecCol))
										myui.Text(qr).Style(s.FontSize(12), s.TextColor(textPriCol))
									})
								})
							})
						})
					})
				}
			})
		})
	})
}

// renderVerificationCodeBar 在邮件正文上方渲染克制的一次性验证码快捷复制条（未识别到验证码时不渲染任何节点）。
func renderVerificationCodeBar(m *MailModel, scopeKey, code string) {
	code = strings.TrimSpace(code)
	if code == "" {
		return
	}
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	accentFg := colAccentBlue
	if smartisan {
		accentFg = smAccent
	}

	isCopied := myui.NewMemo(func() bool {
		return m != nil && m.otpCopiedKey != nil && m.otpCopiedKey.Get() == scopeKey
	})

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(9, 12, 9, 14),
		s.Radius(11),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
		s.Background(func() s.Color {
			if isCopied.Get() {
				return colOTPCopiedBg
			}
			return colOTPCardBg
		}),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			if isCopied.Get() {
				return colOTPCopiedBorder
			}
			return colOTPCardBorder
		}),
		s.Enter(s.Opacity(0), s.Y(-3)),
		myui.Animate(trTactile),
	).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
			myui.Icon(icoShield).Style(
				s.Width(15),
				s.Height(15),
				s.NoShrink(true),
				s.TextColor(func() s.Color {
					if isCopied.Get() {
						return colOTPCopiedFg
					}
					return accentFg
				}),
			)
			myui.Text("验证码").Style(
				s.FontSize(12.5),
				s.FontWeight(s.Medium),
				s.TextColor(textSecCol),
				s.NoWrap(true),
			)
			myui.Text(code).Style(
				s.FontSize(15),
				s.FontWeight(s.Bold),
				s.TextColor(textPriCol),
				s.SingleLine(true),
			)
		})

		if smartisan {
			myui.Row().Label("复制验证码").Style(
				s.Height(28),
				s.Padding(0, 12),
				s.Gap(5),
				centerBoth,
				s.NoShrink(true),
				s.Cursor(s.CursorPointer),
				smButtonAttr(true, 7, true),
			).OnClick(func() {
				if m != nil {
					m.CopyVerificationCode(scopeKey, code)
				}
			}).Children(func() {
				myui.Icon(func() *myui.SVG {
					if isCopied.Get() {
						return icoCheck
					}
					return icoCopy
				}).Style(
					s.Width(12.5),
					s.Height(12.5),
					s.TextColor(func() s.Color {
						if isCopied.Get() {
							return colOTPCopiedFg
						}
						return smAccent
					}),
				)
				myui.Text(func() string {
					if isCopied.Get() {
						return "已复制"
					}
					return "复制验证码"
				}).Style(
					s.FontSize(12),
					s.FontWeight(s.Semibold),
					s.TextColor(func() s.Color {
						if isCopied.Get() {
							return colOTPCopiedFg
						}
						return textPriCol
					}),
					s.NoWrap(true),
				)
			})
			return
		}

		myui.Row().Label("复制验证码").Style(
			s.Height(28),
			s.Padding(0, 12),
			s.Radius(999),
			s.Gap(5),
			centerBoth,
			s.NoShrink(true),
			s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if isCopied.Get() {
					return colOTPCopiedFg
				}
				return colArcPrimaryBg
			}),
			s.Hover(s.Scale(1.03)),
			s.Pressed(s.Scale(0.95)),
			myui.Animate(trTactile),
		).OnClick(func() {
			if m != nil {
				m.CopyVerificationCode(scopeKey, code)
			}
		}).Children(func() {
			myui.Icon(func() *myui.SVG {
				if isCopied.Get() {
					return icoCheck
				}
				return icoCopy
			}).Style(s.Width(12.5), s.Height(12.5), s.TextColor(colArcPrimaryFg))
			myui.Text(func() string {
				if isCopied.Get() {
					return "已复制"
				}
				return "复制验证码"
			}).Style(
				s.FontSize(12),
				s.FontWeight(s.Semibold),
				s.TextColor(colArcPrimaryFg),
				s.NoWrap(true),
			)
		})
	})
}

var (
	colUnsubCardBg       = s.LightDark(s.RGBA(15, 23, 42, 0.035), s.RGBA(255, 255, 255, 0.055))
	colUnsubCardBorder   = s.LightDark(s.RGBA(15, 23, 42, 0.10), s.RGBA(255, 255, 255, 0.12))
	colUnsubWarnBg       = s.LightDark(s.RGBA(217, 119, 6, 0.08), s.RGBA(251, 191, 36, 0.13))
	colUnsubWarnBorder   = s.LightDark(s.RGBA(217, 119, 6, 0.22), s.RGBA(251, 191, 36, 0.28))
	colUnsubWarnFg       = s.LightDark(s.Hex("#B45309"), s.Hex("#FCD34D"))
	colUnsubErrBg        = s.LightDark(s.RGBA(220, 38, 38, 0.075), s.RGBA(248, 113, 113, 0.14))
	colUnsubErrBorder    = s.LightDark(s.RGBA(220, 38, 38, 0.22), s.RGBA(248, 113, 113, 0.30))
	colUnsubErrFg        = s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))
)

// renderUnsubscribeBar 在订阅邮件正文顶部渲染一键后台退订快捷条，点击后展示有限时长等待旋转动效（仅在请求在途挂载 Spinner，静置 0.0% CPU）。
func renderUnsubscribeBar(m *MailModel, msg mail.Message, info mail.UnsubscribeInfo) {
	if !info.Available() && !msg.Unsubscribed {
		return
	}
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()

	uiState := myui.NewMemo(func() unsubscribeUIState {
		return m.UnsubscribeStateFor(msg)
	})
	isPending := myui.NewMemo(func() bool { return uiState.Get().Status == unsubUIPending })
	isDone := myui.NewMemo(func() bool { return uiState.Get().Status == unsubUIDone })
	needsBrowser := myui.NewMemo(func() bool { return uiState.Get().Status == unsubUINeedsBrowser })
	isError := myui.NewMemo(func() bool { return uiState.Get().Status == unsubUIError })
	showBrowserBtn := myui.NewMemo(func() bool {
		st := uiState.Get()
		return (st.Status == unsubUINeedsBrowser || st.Status == unsubUIError) && strings.TrimSpace(st.BrowserURL) != ""
	})
	showMainUnsubBtn := myui.NewMemo(func() bool {
		return uiState.Get().Status != unsubUINeedsBrowser
	})

	defaultHint := "发现退订入口，支持后台一键退订"
	if info.Method == mail.UnsubscribeMailto {
		defaultHint = "点击后需确认，将发送退订邮件至 " + info.Mailto
	} else if info.Method == mail.UnsubscribeHTTP && info.Source == "body" {
		defaultHint = "识别到正文退订链接，支持后台尝试退订"
	}

	myui.Row().Style(
		s.Width(s.Fill),
		s.Padding(9, 12, 9, 14),
		s.Radius(11),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
		s.Background(func() s.Color {
			switch uiState.Get().Status {
			case unsubUIDone:
				return colOTPCopiedBg
			case unsubUINeedsBrowser:
				return colUnsubWarnBg
			case unsubUIError:
				return colUnsubErrBg
			default:
				return colUnsubCardBg
			}
		}),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			switch uiState.Get().Status {
			case unsubUIDone:
				return colOTPCopiedBorder
			case unsubUINeedsBrowser:
				return colUnsubWarnBorder
			case unsubUIError:
				return colUnsubErrBorder
			default:
				return colUnsubCardBorder
			}
		}),
		s.Enter(s.Opacity(0), s.Y(-3)),
		myui.Animate(trTactile),
	).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
			myui.Icon(func() *myui.SVG {
				if isDone.Get() {
					return icoCheck
				}
				return icoBellOff
			}).Style(
				s.Width(15),
				s.Height(15),
				s.NoShrink(true),
				s.TextColor(func() s.Color {
					switch uiState.Get().Status {
					case unsubUIDone:
						return colOTPCopiedFg
					case unsubUINeedsBrowser:
						return colUnsubWarnFg
					case unsubUIError:
						return colUnsubErrFg
					default:
						return textSecCol
					}
				}),
			)
			myui.Text(func() string {
				switch uiState.Get().Status {
				case unsubUIPending:
					return "正在后台退订…"
				case unsubUIDone:
					return "已退订"
				case unsubUINeedsBrowser:
					return "需网页确认"
				case unsubUIError:
					return "退订失败"
				default:
					return "订阅邮件"
				}
			}).Style(
				s.FontSize(12.5),
				s.FontWeight(s.Semibold),
				s.TextColor(func() s.Color {
					switch uiState.Get().Status {
					case unsubUIDone:
						return colOTPCopiedFg
					case unsubUINeedsBrowser:
						return colUnsubWarnFg
					case unsubUIError:
						return colUnsubErrFg
					default:
						return textPriCol
					}
				}),
				s.NoWrap(true),
			)
			myui.Text(func() string {
				st := uiState.Get()
				if strings.TrimSpace(st.Message) != "" {
					return st.Message
				}
				return defaultHint
			}).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(12),
				s.TextColor(textSecCol),
				s.SingleLine(true),
			)
		})

		myui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
			// 需要人工在浏览器确认（或失败提供安全兜底链接）时显示「浏览器打开」按钮
			myui.Show(showBrowserBtn, func() {
				btnSt := s.Of(
					s.Height(28),
					s.Padding(0, 11),
					s.Radius(999),
					s.Gap(5),
					centerBoth,
					s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Background(colArcPrimaryBg),
					s.Hover(s.Scale(1.03)),
					s.Pressed(s.Scale(0.95)),
					myui.Animate(trTactile),
				)
				btnFg := colArcPrimaryFg
				if smartisan {
					btnSt = s.Of(
						s.Height(28),
						s.Padding(0, 11),
						s.Gap(5),
						centerBoth,
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
						smButtonAttr(true, 7, true),
					)
					btnFg = textPriCol
				}
				myui.Row().Label("在浏览器打开退订").Style(btnSt).OnClick(func() {
					if m != nil {
						m.OpenUnsubscribeInBrowser(uiState.Peek().BrowserURL)
					}
				}).Children(func() {
					myui.Icon(icoExternalLink).Style(s.Width(12), s.Height(12), s.TextColor(btnFg))
					myui.Text("浏览器打开").Style(
						s.FontSize(12),
						s.FontWeight(s.Semibold),
						s.TextColor(btnFg),
						s.NoWrap(true),
					)
				})
			})

			// 主退订按钮：空闲 -> 退订中（挂载 Spinner 等待动画） -> 已退订（绿色） / 重试
			myui.Show(showMainUnsubBtn, func() {
				renderBtnContent := func(fgFn func() s.Color) {
					myui.Show(isPending, func() {
						myui.Spinner().Style(
							s.FontSize(11),
							s.TextColor(fgFn),
						)
					}, func() {
						myui.Icon(func() *myui.SVG {
							if isDone.Get() {
								return icoCheck
							}
							if isError.Get() {
								return icoRefresh
							}
							return icoBellOff
						}).Style(s.Width(12.5), s.Height(12.5), s.TextColor(fgFn))
					})
					myui.Text(func() string {
						switch uiState.Get().Status {
						case unsubUIConfirmMailto:
							return "确认发送"
						case unsubUIPending:
							return "退订中…"
						case unsubUIDone:
							return "已退订"
						case unsubUIError:
							return "重试退订"
						default:
							return "一键退订"
						}
					}).Style(
						s.FontSize(12),
						s.FontWeight(s.Semibold),
						s.TextColor(fgFn),
						s.NoWrap(true),
					)
				}

				if smartisan {
					fgFn := func() s.Color {
						switch uiState.Get().Status {
						case unsubUIDone:
							return colOTPCopiedFg
						case unsubUIError:
							return colUnsubErrFg
						default:
							return textPriCol
						}
					}
					myui.Row().Label("一键退订").Style(
						s.Height(28),
						s.Padding(0, 12),
						s.Gap(5),
						centerBoth,
						s.NoShrink(true),
						s.Cursor(func() s.CursorShape {
							if isPending.Get() || isDone.Get() {
								return s.CursorDefault
							}
							return s.CursorPointer
						}),
						s.Opacity(func() float32 {
							if isPending.Get() {
								return 0.82
							}
							return 1
						}),
						smButtonAttr(true, 7, true),
						myui.Animate(trTactile),
					).OnClick(func() {
						if m != nil && !isPending.Peek() && !isDone.Peek() {
							m.TriggerUnsubscribe(msg, info)
						}
					}).Children(func() {
						renderBtnContent(fgFn)
					})
					return
				}

				fgFn := func() s.Color {
					switch uiState.Get().Status {
					case unsubUIDone:
						return colOTPCopiedFg
					case unsubUIPending:
						return textPriCol
					case unsubUIError:
						return colUnsubErrFg
					default:
						return colArcPrimaryFg
					}
				}
				myui.Row().Label("一键退订").Style(
					s.Height(28),
					s.Padding(0, 12),
					s.Radius(999),
					s.Gap(5),
					centerBoth,
					s.NoShrink(true),
					s.Cursor(func() s.CursorShape {
						if isPending.Get() || isDone.Get() {
							return s.CursorDefault
						}
						return s.CursorPointer
					}),
					s.Background(func() s.Color {
						switch uiState.Get().Status {
						case unsubUIDone:
							return colOTPCopiedBg
						case unsubUIPending:
							return uiSubtleBg()
						case unsubUIError:
							return colUnsubErrBg
						default:
							return colArcPrimaryBg
						}
					}),
					s.BorderWidth(func() float32 {
						if isDone.Get() || isPending.Get() || isError.Get() {
							return 1
						}
						return 0
					}),
					s.BorderColor(func() s.Color {
						switch uiState.Get().Status {
						case unsubUIDone:
							return colOTPCopiedBorder
						case unsubUIError:
							return colUnsubErrBorder
						default:
							return colUnsubCardBorder
						}
					}),
					s.Hover(s.Scale(1.03)),
					s.Pressed(s.Scale(0.95)),
					myui.Animate(trTactile),
				).OnClick(func() {
					if m != nil && !isPending.Peek() && !isDone.Peek() {
						m.TriggerUnsubscribe(msg, info)
					}
				}).Children(func() {
					renderBtnContent(fgFn)
				})
			})
		})
	})
	_ = needsBrowser
}

func renderEmailBodyContent(m *MailModel, email mail.Message) {
	bodyBg := colMainBg
	if isSmartisanUI() {
		bodyBg = smCard
	}
	useHTML := myui.NewMemo(func() bool {
		return email.HasHTML() && (m.htmlViewCapable || m.htmlView.Get() != nil) && !m.preferPlainText.Get()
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
			s.Background(bodyBg),
		).Children(func() {
			myui.DynamicOn(m.htmlView.Get, func(wv *mygo.WebView) {
				if wv != nil {
					myui.WebView(wv).Style(s.Width(s.Fill), s.Height(s.Fill))
				}
			})
		})
	}, func() {
		renderPlainTextBody(m.ResolveMessageText(email))
	})
}

func renderEmailBodyContentLive(m *MailModel, liveMsg *myui.Memo[mail.Message]) {
	bodyBg := colMainBg
	if isSmartisanUI() {
		bodyBg = smCard
	}
	useHTML := myui.NewMemo(func() bool {
		return liveMsg.Get().HasHTML() && (m.htmlViewCapable || m.htmlView.Get() != nil) && !m.preferPlainText.Get()
	})
	plainBody := myui.NewMemo(func() string {
		cur := liveMsg.Get()
		if useHTML.Get() {
			return ""
		}
		return m.ResolveMessageText(cur)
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
			s.Background(bodyBg),
		).Children(func() {
			myui.DynamicOn(m.htmlView.Get, func(wv *mygo.WebView) {
				if wv != nil {
					myui.WebView(wv).Style(s.Width(s.Fill), s.Height(s.Fill))
				}
			})
		})
	}, func() {
		myui.DynamicOn(plainBody.Get, func(body string) {
			renderPlainTextBody(body)
		})
	})
}

func renderAttachmentCard(m *MailModel, email mail.Message, att mail.Attachment) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()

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

	var cardBase s.Attr
	if smartisan {
		cardBase = s.Of(
			s.Cursor(s.CursorPointer),
			s.Radius(10),
			myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
			s.BorderWidth(1),
			s.BorderColor(smInputBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
				s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: smCardShadow},
			),
			s.Hover(
				myui.GradientFill(myui.LinearGradient{From: smBtnHoverFrom, To: smBtnHoverTo, Angle: 180}),
				s.Y(-0.5),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
					s.BoxShadow{X: 0, Y: 3, Blur: 7, Color: smCardShadow},
				),
			),
			s.Pressed(
				s.Background(smPressBg),
				s.Y(0.5),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smPressTopShd, Inset: true},
					s.BoxShadow{X: 0, Y: -1, Blur: 0, Color: smPressBotHi, Inset: true},
				),
			),
			myui.Animate(trTactile),
		)
	} else {
		cardBase = s.Of(secondaryBtnAttr(), s.Radius(10))
	}

	myui.Row().Style(
		cardBase,
		s.Padding(8, 10),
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
				s.TextColor(textPriCol),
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
					s.TextColor(textMutedCol),
					s.SingleLine(true),
				)
				myui.Show(showActions, func() {
					actionRadius := float32(999)
					actionHovBg := colExpandPillBg
					actionHovBdr := colExpandPillBorder
					actionHovShd := colSecBtnShadow
					saveCol := colAccentBlue
					if smartisan {
						actionRadius = 5.5
						actionHovBg = smCard
						actionHovBdr = smInputBorder
						actionHovShd = smCardShadow
						saveCol = smAccent
					}
					myui.Row().Style(s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
						myui.Row().Style(
							s.Height(19),
							s.Padding(0, 6),
							s.Radius(actionRadius),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.BorderWidth(1),
							s.BorderColor(s.Transparent),
							s.Hover(
								s.Background(actionHovBg),
								s.BorderColor(actionHovBdr),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: actionHovShd}),
							),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						).OnClick(func() {
							m.CopyAttachment(email, att)
						}).Children(func() {
							myui.Text("复制").Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.TextColor(textSecCol),
								s.SingleLine(true),
							)
						})
						myui.Row().Style(
							s.Height(19),
							s.Padding(0, 6),
							s.Radius(actionRadius),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(s.Transparent),
							s.BorderWidth(1),
							s.BorderColor(s.Transparent),
							s.Hover(
								s.Background(actionHovBg),
								s.BorderColor(actionHovBdr),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: actionHovShd}),
							),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						).OnClick(func() {
							m.SaveAttachmentAs(email, att)
						}).Children(func() {
							myui.Text("保存").Style(
								s.FontSize(11),
								s.FontWeight(s.Medium),
								s.TextColor(saveCol),
								s.SingleLine(true),
							)
						})
						myui.Row().Style(
							s.Width(19),
							s.Height(19),
							s.Radius(actionRadius),
							centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(func() s.Color {
								if menuActive.Get() {
									return actionHovBg
								}
								return s.Transparent
							}),
							s.BorderWidth(1),
							s.BorderColor(func() s.Color {
								if menuActive.Get() {
									return actionHovBdr
								}
								return s.Transparent
							}),
							s.Hover(
								s.Background(actionHovBg),
								s.BorderColor(actionHovBdr),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: actionHovShd}),
							),
							s.Pressed(s.Scale(0.92)),
							myui.Animate(trTactile),
						).OnPointer(func(ev myui.PointerEvent) {
							if ev.Kind == myui.PointerPress && ev.Button == 0 {
								openAttachmentContextMenu(m.attachContextMenu, ev.Window.X, ev.Window.Y+12, email, att)
							}
						}).OnClick(func() {
							// 消费点击事件避免冒泡触发外层卡片默认保存弹窗
						}).Children(func() {
							myui.Icon(icoMore).Style(s.Width(12), s.Height(12), s.TextColor(textSecCol))
						})
					})
				})
			})
		})
	})
}

func renderPlainTextBody(body string) {
	textPriCol := uiTextPrimaryCol()
	paras := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n")
	myui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 2, 0), s.Gap(14)).Children(func() {
		for _, para := range paras {
			p := strings.TrimSpace(para)
			if p == "" {
				continue
			}
			myui.Text(p).Selectable().Style(
				s.Width(s.Fill),
				s.FontSize(14.5),
				s.LineHeight(1.78),
				s.TextColor(textPriCol),
			)
		}
	})
}

func renderMetaRow(label, value string) {
	myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
		myui.Text(label).Style(s.Width(44), s.NoShrink(true), s.FontSize(12), s.TextColor(uiTextMutedCol()))
		myui.Text(value).Style(s.Grow(1), s.FontSize(12.5), s.TextColor(uiTextPrimaryCol()))
	})
}

const (
	metaContactChipHeight       float32 = 22
	metaContactRowGap           float32 = 5
	metaContactsMaxVisibleRows  int     = 5
	metaContactsScrollBottomPad float32 = 2
	// 默认最大高度精确对齐整数行联系人标签，并预留底部 2px 阴影余量（距下一行顶部仍有 3px 安全空隙），避免截断或遮挡。
	metaContactsScrollMaxHeight float32 = float32(metaContactsMaxVisibleRows)*metaContactChipHeight +
		float32(metaContactsMaxVisibleRows-1)*metaContactRowGap +
		metaContactsScrollBottomPad
)

func formatSenderMetaAddr(name, email string) string {
	n := strings.TrimSpace(name)
	em := strings.TrimSpace(email)
	if n != "" && em != "" {
		return n + " <" + em + ">"
	}
	if em != "" {
		return em
	}
	if n != "" {
		return n
	}
	return "未知发件人"
}

func renderMetaContactRow(m *MailModel, label string, addrs []string) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textMutedCol := uiTextMutedCol()

	valid := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			valid = append(valid, trimmed)
		}
	}
	if len(valid) == 0 {
		return
	}

	var chipSurface s.Attr
	if smartisan {
		chipSurface = s.Of(
			smMiniTagAttr(true, smBorder, smCard, 6.5),
			s.Hover(s.Background(smAccentSoft), s.BorderColor(smBorderStrong)),
		)
	} else {
		chipSurface = s.Of(
			s.Radius(6),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorderSubtle),
			s.Hover(s.Background(colAccentSoft), s.BorderColor(colSelBorder)),
		)
	}

	renderChip := func(raw string) {
		rawName := extractDisplayName(raw)
		emailAddr := strings.TrimSpace(extractEmailAddr(raw))
		tip := emailAddr
		if tip == "" {
			tip = raw
		}
		myui.Row().Style(
			s.Height(metaContactChipHeight),
			s.Padding(0, 7),
			s.Align(s.Center),
			s.Gap(2),
			s.Cursor(s.CursorPointer),
			chipSurface,
			s.Pressed(s.Scale(0.97)),
			myui.Animate(trTactile),
		).Tooltip(tip).OnClick(func() {
			m.OpenContactHistory(rawName, raw)
		}).Children(func() {
			myui.Text(func() string {
				name, _ := m.ResolveContactDisplay(rawName, raw)
				return name
			}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(textPriCol), s.SingleLine(true))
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
					}).Style(s.FontSize(11.5), s.TextColor(textMutedCol), s.SingleLine(true))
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
			s.TextColor(textMutedCol),
		)
		myui.ScrollView().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MaxHeight(metaContactsScrollMaxHeight),
		).Children(func() {
			myui.Row().Style(
				s.Width(s.Fill),
				s.Wrap(true),
				s.Gap(metaContactRowGap),
				s.Align(s.Center),
				s.Padding(0, 0, metaContactsScrollBottomPad, 0),
			).Children(func() {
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
