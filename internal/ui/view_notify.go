package ui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// NewMailPopupItem 描述右上角新邮件实时推送（或稍后提醒到期）悬浮通知卡片的展示数据。
type NewMailPopupItem struct {
	Seq              uint64
	Message          mail.Message
	Account          mail.AccountConfig
	ExtraCount       int
	IsSnoozeWake     bool
	VerificationCode string
}

var (
	colOTPCardBg       = s.LightDark(s.RGBA(37, 99, 235, 0.065), s.RGBA(96, 165, 250, 0.12))
	colOTPCardBorder   = s.LightDark(s.RGBA(37, 99, 235, 0.16), s.RGBA(96, 165, 250, 0.24))
	colOTPCopiedBg     = s.LightDark(s.RGBA(22, 163, 74, 0.12), s.RGBA(74, 222, 128, 0.18))
	colOTPCopiedBorder = s.LightDark(s.RGBA(22, 163, 74, 0.28), s.RGBA(74, 222, 128, 0.34))
	colOTPCopiedFg     = s.LightDark(s.Hex("#15803D"), s.Hex("#86EFAC"))
)

// newMailBannerBottomAnchored 返回应用内新邮件弹窗是否应锚定在窗口右下角。
// macOS 系统通知横幅固定出现在屏幕右上角，应用内弹窗放在窗口右下角可彻底避免重叠；
// Windows 系统通知在屏幕右下角，应用内弹窗保持在窗口右上角互不干扰。
func newMailBannerBottomAnchored() bool {
	return isDarwinUI()
}

// resolveNewMailNotifyChannels 根据通知开关与主窗口前台活跃状态决定本次新邮件的投递通道：
// - 系统通知与应用内弹窗同时开启时，前台聚焦仅弹应用内卡片，后台/未聚焦仅推系统通知，杜绝双重弹窗重叠；
// - 仅开启其中一项（或运行环境不支持系统通知）时，严格按已开启通道投递。
func resolveNewMailNotifyChannels(notifyOn, sysOn, sysSupported, inAppOn, windowActive bool) (showInApp, sendSystem bool) {
	if !notifyOn {
		return false, false
	}
	canSys := sysOn && sysSupported
	if canSys && inAppOn {
		if windowActive {
			return true, false
		}
		return false, true
	}
	return inAppOn, canSys
}

// renderNewMailBanner 渲染应用内新邮件悬浮通知卡片（完全自包含，可一行挂接到叠加层）。
// 采用有限时长的弹簧入场与平滑淡出动效，零无限循环动画，静置保持 0.0% CPU。
func renderNewMailBanner(
	item *myui.Signal[*NewMailPopupItem],
	copiedKey *myui.Signal[string],
	hasUpdateCard func() bool,
	onOpen func(mail.Message),
	onMarkRead func(mail.Message),
	onCopyCode func(scopeKey, code string),
	onDismiss func(),
) {
	if item == nil {
		return
	}

	items := myui.NewMemoFunc(func() []NewMailPopupItem {
		cur := item.Get()
		if cur == nil {
			return nil
		}
		return []NewMailPopupItem{*cur}
	}, nil)

	myui.For(items, func(ev NewMailPopupItem) string {
		return fmt.Sprintf("new-mail-banner:%d:%s:%s", ev.Seq, ev.Message.ID, ev.VerificationCode)
	}, func(ev NewMailPopupItem) {
		renderNewMailBannerCard(ev, copiedKey, hasUpdateCard, onOpen, onMarkRead, onCopyCode, onDismiss)
	})
}

func renderNewMailBannerCard(
	ev NewMailPopupItem,
	copiedKey *myui.Signal[string],
	hasUpdateCard func() bool,
	onOpen func(mail.Message),
	onMarkRead func(mail.Message),
	onCopyCode func(scopeKey, code string),
	onDismiss func(),
) {
	msg := ev.Message
	acctLabel := strings.TrimSpace(ev.Account.Label)
	if acctLabel == "" {
		acctLabel = strings.TrimSpace(ev.Account.DisplayName)
	}
	if acctLabel == "" {
		acctLabel = strings.TrimSpace(msg.AccountLabel)
	}
	if acctLabel == "" {
		acctLabel = strings.TrimSpace(ev.Account.Email)
	}

	sender := strings.TrimSpace(msg.FromName)
	if sender == "" {
		sender = strings.TrimSpace(msg.FromEmail)
	}
	if sender == "" {
		sender = "未知发件人"
	}

	subject := strings.TrimSpace(msg.Subject)
	if subject == "" {
		subject = "（无主题）"
	}

	preview := formatNotifyPreview(msg.Snippet, msg.BodyText)
	arrivedAt := formatNotifyTime(msg.Date)

	avatarSeed := strings.TrimSpace(msg.FromEmail)
	if avatarSeed == "" {
		avatarSeed = sender
	}
	avBg, avFg, avBorder := avatarColorsFor(avatarSeed)
	avatarText := strings.TrimSpace(msg.AvatarText)
	if avatarText == "" {
		avatarText = mail.AvatarInitials(sender, msg.FromEmail)
	}

	provider := ev.Account.Provider
	if provider == "" {
		provider = msg.Provider
	}

	anchorStyle := s.Top(58)
	if newMailBannerBottomAnchored() {
		anchorStyle = s.Bottom(func() s.Length {
			if hasUpdateCard != nil && hasUpdateCard() {
				return s.Px(156)
			}
			return s.Px(20)
		})
	}

	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()
	subtleBg := uiSubtleBg()
	rowHoverBg := uiRowHoverBg()

	acctColorHex := strings.TrimSpace(ev.Account.ColorHex)
	if acctColorHex == "" {
		acctColorHex = strings.TrimSpace(msg.AccountColorHex)
	}

	var cardSurface s.Attr
	if smartisan {
		cardSurface = smModalPanelAttr(true, 12)
	} else {
		cardSurface = s.Of(
			s.Radius(14),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 14, Blur: 36, Color: colModalShadow}),
		)
	}

	myui.Column().Style(
		s.Position(s.Absolute),
		anchorStyle,
		s.Right(18),
		s.Width(364),
		cardSurface,
		s.Overflow(s.Clip),
		s.Enter(s.Opacity(0), s.X(28), s.Scale(0.97)),
		s.Exit(s.Opacity(0), s.X(20), s.Scale(0.97)),
		myui.Animate(trPopup),
	).Children(func() {
		// 顶部 3px 品牌柔光渐变细条
		myui.Box().Style(
			s.Width(s.Fill),
			s.Height(3),
			myui.GradientFill(notifyAccentGradient(provider)),
		)

		// 顶部微标签行：品牌徽标 + 新邮件·账号 + 到达时间 + 关闭按钮
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(10, 12, 6, 14),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
		).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0), s.Grow(1)).Children(func() {
				renderProviderBadge(provider, 15)
				bannerKind := "新邮件"
				if ev.IsSnoozeWake {
					bannerKind = "稍后提醒"
				}
				if smartisan {
					myui.Text(bannerKind).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Semibold),
						s.TextColor(textSecCol),
						s.NoWrap(true),
					)
					if acctLabel != "" {
						tagBg, tagFg := smAccentSoft, smAccent
						if acctColorHex != "" {
							tagBg, tagFg = tagColorsForHex(acctColorHex)
						}
						myui.Row().Style(
							s.Height(18),
							s.Padding(0, 6.5),
							s.NoShrink(true),
							centerBoth,
							smMiniTagAttr(true, tagFg, tagBg, 5.5),
						).Children(func() {
							myui.Text(acctLabel).Style(
								s.FontSize(10.5),
								s.FontWeight(s.Semibold),
								s.TextColor(tagFg),
								s.SingleLine(true),
							)
						})
					}
				} else {
					headerText := bannerKind
					if acctLabel != "" {
						headerText = bannerKind + " · " + acctLabel
					}
					myui.Text(headerText).Style(
						s.FontSize(11.5),
						s.FontWeight(s.Medium),
						s.TextColor(colTextSecondary),
						s.SingleLine(true),
					)
				}
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				myui.Text(arrivedAt).Style(
					s.FontSize(11),
					s.TextColor(textMutedCol),
				)
				myui.Row().Style(
					s.Width(22),
					s.Height(22),
					s.Radius(6),
					centerBoth,
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(subtleBg)),
					s.Pressed(s.Scale(0.92)),
					myui.Animate(trTactile),
				).Tooltip("关闭通知").OnClick(func() {
					if onDismiss != nil {
						onDismiss()
					}
				}).Children(func() {
					myui.Icon(icoClose).Style(s.Width(12.5), s.Height(12.5), s.TextColor(textMutedCol))
				})
			})
		})

		// 主体内容行（点击整块直接打开该邮件）：34px 柔和莫兰迪头像 + 发件人粗体 + 主题 + 两行以内摘要
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(4, 14, 12, 14),
			s.Gap(11),
			s.Align(s.Start),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(rowHoverBg)),
			myui.Animate(trTactile),
		).OnClick(func() {
			if onOpen != nil {
				onOpen(msg)
			}
		}).Children(func() {
			// 34px 莫兰迪磨砂头像
			myui.Row().Style(
				s.Width(34),
				s.Height(34),
				s.Radius(17),
				s.NoShrink(true),
				s.Margin(2, 0, 0, 0),
				centerBoth,
				s.Background(avBg),
				s.BorderWidth(1),
				s.BorderColor(avBorder),
			).Children(func() {
				myui.Text(avatarText).Style(
					s.FontSize(13),
					s.FontWeight(s.Semibold),
					s.TextColor(avFg),
				)
			})

			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				// 发件人 + 附件标识
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
					myui.Text(sender).Style(
						s.FontSize(13),
						s.FontWeight(s.Bold),
						s.TextColor(textPriCol),
						s.SingleLine(true),
					)
					if msg.HasAttach {
						myui.Icon(icoPaperclip).Style(
							s.Width(11.5),
							s.Height(11.5),
							s.NoShrink(true),
							s.TextColor(textMutedCol),
						)
					}
				})

				// 邮件主题
				myui.Text(subject).Style(
					s.Width(s.Fill),
					s.FontSize(12.5),
					s.FontWeight(s.Medium),
					s.TextColor(textPriCol),
					s.SingleLine(true),
				)

				// 两行以内摘要预览
				if preview != "" {
					myui.Text(preview).Style(
						s.Width(s.Fill),
						s.FontSize(11.8),
						s.LineHeight(1.45),
						s.MaxHeight(36),
						s.Overflow(s.Clip),
						s.TextColor(textSecCol),
					)
				}
			})
		})

		// 仅识别到一次性验证码时显示专属快捷复制条（点击仅复制验证码本身并原地反馈「已复制」）
		if code := strings.TrimSpace(ev.VerificationCode); code != "" {
			scopeKey := fmt.Sprintf("popup:%d:%s", ev.Seq, msg.ID)
			isCopied := myui.NewMemo(func() bool {
				return copiedKey != nil && copiedKey.Get() == scopeKey
			})
			accentFg := colAccentBlue
			if smartisan {
				accentFg = smAccent
			}
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(0, 14, 10, 14),
			).Children(func() {
				myui.Row().Style(
					s.Width(s.Fill),
					s.Padding(6, 8, 6, 10),
					s.Radius(9),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Gap(8),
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
					myui.Animate(trTactile),
				).Children(func() {
					myui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Grow(1)).Children(func() {
						myui.Icon(icoShield).Style(
							s.Width(13.5),
							s.Height(13.5),
							s.NoShrink(true),
							s.TextColor(func() s.Color {
								if isCopied.Get() {
									return colOTPCopiedFg
								}
								return accentFg
							}),
						)
						myui.Text("验证码").Style(
							s.FontSize(11.5),
							s.FontWeight(s.Medium),
							s.TextColor(textSecCol),
							s.NoWrap(true),
						)
						myui.Text(code).Style(
							s.FontSize(13.5),
							s.FontWeight(s.Bold),
							s.TextColor(textPriCol),
							s.SingleLine(true),
						)
					})

					if smartisan {
						myui.Row().Label("复制验证码").Style(
							s.Height(25),
							s.Padding(0, 9),
							s.Gap(4),
							centerBoth,
							s.NoShrink(true),
							s.Cursor(s.CursorPointer),
							smButtonAttr(true, 6.5, true),
						).OnClick(func() {
							if onCopyCode != nil {
								onCopyCode(scopeKey, code)
							}
						}).Children(func() {
							myui.Icon(func() *myui.SVG {
								if isCopied.Get() {
									return icoCheck
								}
								return icoCopy
							}).Style(
								s.Width(11.5),
								s.Height(11.5),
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
								s.FontSize(11.5),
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
					} else {
						myui.Row().Label("复制验证码").Style(
							s.Height(25),
							s.Padding(0, 10),
							s.Radius(999),
							s.Gap(4),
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
							if onCopyCode != nil {
								onCopyCode(scopeKey, code)
							}
						}).Children(func() {
							myui.Icon(func() *myui.SVG {
								if isCopied.Get() {
									return icoCheck
								}
								return icoCopy
							}).Style(s.Width(11.5), s.Height(11.5), s.TextColor(colArcPrimaryFg))
							myui.Text(func() string {
								if isCopied.Get() {
									return "已复制"
								}
								return "复制验证码"
							}).Style(
								s.FontSize(11.5),
								s.FontWeight(s.Semibold),
								s.TextColor(colArcPrimaryFg),
								s.NoWrap(true),
							)
						})
					}
				})
			})
		}

		// 底部快捷操作条：剩余新邮件计数 + 「标为已读」次按钮 + 「查看」主按钮
		var footerSurface s.Attr
		if smartisan {
			footerSurface = smChromeBottomAttr(true)
		} else {
			footerSurface = s.Of(
				s.Background(colMetaCardBg),
				s.BorderWidth(1, 0, 0, 0),
				s.BorderColor(colBorderSubtle),
			)
		}
		myui.Row().Style(
			s.Width(s.Fill),
			s.Padding(8, 12, 9, 14),
			footerSurface,
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(8),
		).Children(func() {
			if ev.ExtraCount > 0 {
				if smartisan {
					myui.Row().Style(
						s.Height(20),
						s.Padding(0, 7.5),
						s.Align(s.Center),
						s.Gap(5),
						smMiniTagAttr(true, smAccent, smAccentSoft, 6),
					).Children(func() {
						renderStatusLed(smAccent, 5, true)
						myui.Text(fmt.Sprintf("还有 %d 封新邮件", ev.ExtraCount)).Style(
							s.FontSize(11),
							s.FontWeight(s.Semibold),
							s.TextColor(smAccent),
						)
					})
				} else {
					myui.Row().Style(
						s.Padding(2, 8),
						s.Radius(999),
						s.Background(colAccentSoft),
						s.Align(s.Center),
					).Children(func() {
						myui.Text(fmt.Sprintf("还有 %d 封新邮件", ev.ExtraCount)).Style(
							s.FontSize(11),
							s.FontWeight(s.Medium),
							s.TextColor(colAccentBlue),
						)
					})
				}
			} else {
				myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					if smartisan {
						renderStatusLed(colAccentGreen, 5.5, true)
					}
					footerStatus := "实时推送已送达"
					if ev.IsSnoozeWake {
						footerStatus = "定时提醒已到期"
					}
					myui.Text(footerStatus).Style(
						s.FontSize(11),
						s.TextColor(textMutedCol),
					)
				})
			}

			myui.Row().Style(s.Align(s.Center), s.Gap(7), s.NoShrink(true)).Children(func() {
				if smartisan {
					// 锤子 OS 轻拟物：7.5px 精工键帽次按钮与工业蓝立体主按键
					myui.Row().Style(
						secondaryBtnAttr(),
						s.Height(27),
						s.Padding(0, 10),
						centerBoth,
						s.Gap(5),
						s.NoShrink(true),
					).OnClick(func() {
						if onMarkRead != nil {
							onMarkRead(msg)
						}
					}).Children(func() {
						myui.Icon(icoCheck).Style(s.Width(12), s.Height(12), s.TextColor(textSecCol))
						myui.Text("标为已读").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(textPriCol))
					})

					myui.Row().Style(
						smPrimaryButtonAttr(true, "accent", 7.5, true),
						s.Height(27),
						s.Padding(0, 12),
						centerBoth,
						s.NoShrink(true),
						s.Cursor(s.CursorPointer),
					).OnClick(func() {
						if onOpen != nil {
							onOpen(msg)
						}
					}).Children(func() {
						myui.Text("查看").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(primaryBtnTextColor(true)))
					})
				} else {
					// 「标为已读」与「查看」统一 Arc 单色圆角胶囊按钮
					renderArcActionButton(ArcActionButtonSpec{
						Variant:   ArcBtnSecondary,
						Height:    27,
						PaddingX:  11,
						FontSize:  11.5,
						IconSize:  12,
						IdleIcon:  icoCheck,
						IdleLabel: "标为已读",
						OnClick: func() {
							if onMarkRead != nil {
								onMarkRead(msg)
							}
						},
					})

					renderArcActionButton(ArcActionButtonSpec{
						Variant:   ArcBtnPrimary,
						Height:    27,
						PaddingX:  13,
						FontSize:  11.5,
						IdleLabel: "查看",
						OnClick: func() {
							if onOpen != nil {
								onOpen(msg)
							}
						},
					})
				}
			})
		})
	})
}

func notifyAccentGradient(pt mail.ProviderType) myui.LinearGradient {
	switch pt {
	case mail.ProviderGmail:
		return myui.LinearGradient{
			Angle: 90,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: s.Hex("#EA4335"), At: 0},
				{Color: s.Hex("#FBBC05"), At: 0.52},
				{Color: s.Hex("#3B82F6"), At: 1},
			},
		}
	case mail.ProviderOutlook:
		return myui.LinearGradient{
			Angle: 90,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: s.Hex("#0078D4"), At: 0},
				{Color: s.Hex("#28A8EA"), At: 1},
			},
		}
	case mail.Provider163:
		return myui.LinearGradient{
			Angle: 90,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: s.Hex("#D9232E"), At: 0},
				{Color: s.Hex("#F97316"), At: 1},
			},
		}
	case mail.ProviderICloud:
		return myui.LinearGradient{
			Angle: 90,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: s.Hex("#0EA5E9"), At: 0},
				{Color: s.Hex("#6366F1"), At: 1},
			},
		}
	default:
		return myui.LinearGradient{
			Angle: 90,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: s.Hex("#2563EB"), At: 0},
				{Color: s.Hex("#6366F1"), At: 0.55},
				{Color: s.Hex("#0EA5E9"), At: 1},
			},
		}
	}
}

func formatNotifyTime(t time.Time) string {
	if t.IsZero() {
		return "刚刚"
	}
	diff := time.Since(t)
	if diff >= -time.Minute && diff < 2*time.Minute {
		return "刚刚"
	}
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	short, _, _ := mail.FormatMessageTimes(t)
	if short != "" {
		return short
	}
	return t.Format("01/02 15:04")
}

func formatNotifyPreview(snippet, bodyText string) string {
	raw := strings.TrimSpace(snippet)
	if raw == "" {
		raw = strings.TrimSpace(bodyText)
	}
	if raw == "" {
		return ""
	}
	// 规整连续空白与换行为单空格，保证在两行裁切容器内排版清爽
	collapsed := strings.Join(strings.Fields(raw), " ")
	runes := []rune(collapsed)
	if len(runes) > 76 {
		return string(runes[:76]) + "…"
	}
	return collapsed
}
