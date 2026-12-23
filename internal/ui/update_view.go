package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/version"
)

type updateBannerMode int

const (
	updateBannerNone updateBannerMode = iota
	updateBannerDownloading
	updateBannerReady
)

// updateNoteSection 表示按版本号拆分后的单条更新日志卡片。
type updateNoteSection struct {
	Version string
	Body    string
}

// parseUpdateNoteSections 将单版本或跨多版本的 Markdown 日志按「### x.y.z」拆分为独立版本卡片列表。
func parseUpdateNoteSections(raw, fallbackVersion string) []updateNoteSection {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var out []updateNoteSection
	var curVer string
	var curLines []string

	flush := func() {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if curVer != "" && body != "" {
			out = append(out, updateNoteSection{Version: curVer, Body: body})
		}
		curVer = ""
		curLines = nil
	}

	for _, line := range strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n") {
		if rest, ok := strings.CutPrefix(line, "### "); ok {
			if _, valid := parseThreePartVersion(rest); valid {
				flush()
				curVer = strings.TrimPrefix(strings.TrimSpace(rest), "v")
				continue
			}
		}
		if curVer == "" {
			// 无多版本小标题，按单版本日志整体返回
			ver := strings.TrimPrefix(strings.TrimSpace(fallbackVersion), "v")
			return []updateNoteSection{{Version: ver, Body: trimmed}}
		}
		curLines = append(curLines, line)
	}
	flush()
	if len(out) == 0 {
		ver := strings.TrimPrefix(strings.TrimSpace(fallbackVersion), "v")
		return []updateNoteSection{{Version: ver, Body: trimmed}}
	}
	return out
}

// updateFloatingCardMode 返回右下角悬浮更新卡片的展示模式；
// 当用户已在「设置 → 关于」页面内查看更新时自动隐藏，避免重复显示。
func (m *MailModel) updateFloatingCardMode() updateBannerMode {
	if m.settingsOpen.Get() {
		tab := m.settingsTab.Get()
		if tab == "about" || tab == "updates" {
			return updateBannerNone
		}
	}
	if m.updateDownloadingSig.Get() && m.updateAvailableSig.Get() != "" {
		return updateBannerDownloading
	}
	if m.updateInstalledSig.Get() && m.readyUpdateVersion() != "" {
		return updateBannerReady
	}
	return updateBannerNone
}

// renderFeatherProgressBar 渲染带平滑阻尼宽度动画（trProgress）的 Plume 羽色极光进度条（零高负载空转动画）。
func renderFeatherProgressBar(ratioFn func() float64, height float32) {
	smartisan := isSmartisanUI()
	var trackSurface s.Attr
	var fillSurface s.Attr
	if smartisan {
		trackSurface = smWellAttr(true, 99)
		fillSurface = s.Of(
			myui.GradientFill(myui.LinearGradient{
				From:  smAccent,
				To:    smAccentBot,
				Angle: 180,
			}),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true}),
		)
	} else {
		trackSurface = s.Of(s.Radius(99), s.Background(colSubtleBg))
		fillSurface = myui.GradientFill(myui.LinearGradient{
			Angle: 90,
			Oklab: true,
			Stops: []myui.GradientStop{
				{Color: colArcControlOn, At: 0},
				{Color: colArcControlOn, At: 1},
			},
		})
	}
	myui.Box().Style(
		s.Width(s.Fill),
		s.Height(height),
		trackSurface,
		s.Overflow(s.Clip),
	).Children(func() {
		myui.Box().Style(
			s.Height(s.Fill),
			s.Radius(99),
			s.Width(func() s.Length {
				r := ratioFn()
				if r <= 0 {
					// 握手起步阶段保持极轻 3% 占位，避免真实字节到达时进度条向左回退
					return s.Percent(3)
				}
				if r < 0.03 {
					r = 0.03
				}
				if r > 1 {
					r = 1
				}
				return s.Percent(float32(r * 100))
			}),
			fillSurface,
			myui.Animate(trProgress),
		)
	})
}

// renderUpdateFloatingCard 在窗口右下角以悬浮卡片形式展示后台下载进度或简洁重启提示，
// 避免遮挡左上角红绿灯与「关于」页面内容。
func renderUpdateFloatingCard(m *MailModel) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()

	var floatCardSurface s.Attr
	if smartisan {
		floatCardSurface = smModalPanelAttr(true, 12)
	} else {
		floatCardSurface = s.Of(
			s.Radius(14),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 14, Blur: 36, Color: colPopShadow},
				s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow},
			),
		)
	}

	isVisible := myui.NewMemo(func() bool {
		return m.updateFloatingCardMode() != updateBannerNone
	})

	myui.Show(isVisible, func() {
		myui.Overlay(func() {
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Right(20),
				s.Bottom(20),
				s.Width(324),
			).Children(func() {
				myui.DynamicOn(m.updateFloatingCardMode, func(mode updateBannerMode) {
					switch mode {
					case updateBannerDownloading:
						myui.Column().Style(
							s.Width(s.Fill),
							s.Padding(14, 16),
							s.Gap(10),
							floatCardSurface,
							s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.96)),
							s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.97)),
							myui.Animate(trPopup),
						).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
									var iconBadgeSt s.Attr
									iconCol := colArcSelFg
									if smartisan {
										iconBadgeSt = smMiniTagAttr(true, smAccent, smAccentSoft, 7.5)
										iconCol = smAccent
									} else {
										iconBadgeSt = s.Of(s.Radius(8), s.Background(colAccentSoft))
									}
									myui.Row().Style(
										s.Width(26), s.Height(26), centerBoth, s.NoShrink(true),
										iconBadgeSt,
									).Children(func() {
										myui.Icon(icoDownload).Style(s.Width(13.5), s.Height(13.5), s.TextColor(iconCol))
									})
									myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										myui.Text(func() string {
											title, _, _, _ := m.updateProgressState()
											return title
										}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(textPriCol), s.SingleLine(true))
										myui.Text(func() string {
											_, detail, _, _ := m.updateProgressState()
											return detail
										}).Style(s.FontSize(11), s.TextColor(textMutedCol), s.SingleLine(true))
									})
								})
								myui.Text(func() string {
									_, _, pct, _ := m.updateProgressState()
									return pct
								}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(textPriCol), s.NoShrink(true))
							})

							renderFeatherProgressBar(func() float64 {
								_, _, _, ratio := m.updateProgressState()
								return ratio
							}, 6)

							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								if smartisan {
									myui.Row().Style(
										secondaryBtnAttr(),
										s.Height(25), s.Padding(0, 10), centerBoth,
									).OnClick(func() {
										m.settingsTab.Set("about")
										m.settingsOpen.Set(true)
									}).Children(func() {
										myui.Text("查看详情").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(textSecCol))
									})
									myui.Row().Style(
										secondaryBtnAttr(),
										s.Height(25), s.Padding(0, 10), centerBoth,
									).OnClick(func() {
										m.cancelUpdateDownload()
									}).Children(func() {
										myui.Text("取消").Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(colAccentRed))
									})
								} else {
									myui.Row().Style(
										s.Height(24), s.Padding(0, 9), s.Radius(999), centerBoth, s.Cursor(s.CursorPointer),
										s.Background(s.Transparent),
										s.BorderWidth(1), s.BorderColor(s.Transparent),
										s.Hover(
											s.Background(colExpandPillBg),
											s.BorderColor(colExpandPillBorder),
											s.Y(-0.5),
											s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
										),
										s.Pressed(s.Scale(0.94), s.Y(0.5)),
										myui.Animate(trTactile),
									).OnClick(func() {
										m.settingsTab.Set("about")
										m.settingsOpen.Set(true)
									}).Children(func() {
										myui.Text("查看详情").Style(s.FontSize(11.5), s.TextColor(colTextSecondary))
									})
									myui.Row().Style(
										s.Height(24), s.Padding(0, 10), s.Radius(999), centerBoth, s.Cursor(s.CursorPointer),
										s.Background(s.Transparent),
										s.BorderWidth(1), s.BorderColor(s.Transparent),
										s.Hover(
											s.Background(colDangerSoft),
											s.BorderColor(colArcErrorBorder),
											s.Y(-0.5),
											s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
										),
										s.Pressed(s.Scale(0.94), s.Y(0.5)),
										myui.Animate(trTactile),
									).OnClick(func() {
										m.cancelUpdateDownload()
									}).Children(func() {
										myui.Text("取消").Style(s.FontSize(11.5), s.TextColor(colAccentRed))
									})
								}
							})
						})

					case updateBannerReady:
						autoRestartScheduled := myui.NewMemo(func() bool {
							return m.updateAutoRestartState.Get() == autoRestartStateScheduled
						})
						hasAutoRestartHint := myui.NewMemo(func() bool {
							return m.updateAutoRestartState.Get() != autoRestartStateNone
						})
						myui.Column().Style(
							s.Width(s.Fill),
							s.Padding(14, 16),
							s.Gap(12),
							floatCardSurface,
							s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.96)),
							s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.97)),
							myui.Animate(trPopup),
						).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
								var readyBadgeSt s.Attr
								if smartisan {
									readyBadgeSt = smMiniTagAttr(true, colAccentGreen, colSuccessSoft, 7.5)
								} else {
									readyBadgeSt = s.Of(s.Radius(8), s.Background(colSuccessSoft))
								}
								myui.Row().Style(
									s.Width(28), s.Height(28), centerBoth, s.NoShrink(true),
									readyBadgeSt,
								).Children(func() {
									myui.Icon(icoCheck).Style(s.Width(14.5), s.Height(14.5), s.TextColor(colAccentGreen))
								})
								myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
										if smartisan {
											renderStatusLed(colAccentGreen, 5.5, true)
										}
										myui.Text(func() string {
											return fmt.Sprintf("Plume %s 已就绪", m.readyUpdateVersion())
										}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(textPriCol))
									})
									myui.Show(hasAutoRestartHint, func() {
										myui.Text(func() string {
											if m.updateAutoRestartState.Get() == autoRestartStateDeferred {
												return "完成当前操作后自动重启"
											}
											return "即将自动重启以完成更新"
										}).Style(s.FontSize(11.5), s.TextColor(textMutedCol))
									})
								})
							})

							myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
								myui.Show(autoRestartScheduled, func() {
									if smartisan {
										myui.Row().Style(
											secondaryBtnAttr(),
											s.Height(28), s.Padding(0, 12), centerBoth,
										).OnClick(func() {
											m.deferAutoRestartForCurrentUpdate()
										}).Children(func() {
											myui.Text("稍后").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(textPriCol))
										})
									} else {
										myui.Row().Style(
											s.Height(28), s.Padding(0, 12), s.Radius(999), centerBoth,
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
										).OnClick(func() {
											m.deferAutoRestartForCurrentUpdate()
										}).Children(func() {
											myui.Text("稍后").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colArcSecondaryFg))
										})
									}
								}, func() {
									if smartisan {
										myui.Row().Style(
											secondaryBtnAttr(),
											s.Height(28), s.Padding(0, 12), centerBoth,
										).OnClick(func() {
											m.settingsTab.Set("about")
											m.settingsOpen.Set(true)
										}).Children(func() {
											myui.Text("查看日志").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(textPriCol))
										})
									} else {
										myui.Row().Style(
											s.Height(28), s.Padding(0, 12), s.Radius(999), centerBoth,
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
										).OnClick(func() {
											m.settingsTab.Set("about")
											m.settingsOpen.Set(true)
										}).Children(func() {
											myui.Text("查看日志").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colArcSecondaryFg))
										})
									}
								})
								renderArcActionButton(ArcActionButtonSpec{
									Variant:   ArcBtnPrimary,
									Height:    28,
									PaddingX:  14,
									FontSize:  12,
									IconSize:  12.5,
									IdleLabel: "重启更新",
									OnClick: func() {
										m.restartForUpdate()
									},
								})
							})
						})
					}
				})
			})
		})
	})
}

func renderUpdateSettingsSection(m *MailModel) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()
	borderSubtleCol := uiBorderSubtleCol()

	currentVer := strings.TrimPrefix(strings.TrimSpace(mygo.App.Version()), "v")
	if currentVer == "" || currentVer == "0.0.0" {
		currentVer = strings.TrimPrefix(strings.TrimSpace(version.Version), "v")
	}
	repo := strings.Trim(strings.TrimSpace(version.GithubRepo), "/")
	if repo == "" {
		repo = "KevinXC5/plume"
	}
	websiteURL := strings.TrimSpace(version.WebsiteURL)
	if websiteURL == "" {
		websiteURL = "https://kevinxc5.github.io/plume-site/"
	}
	repoURL := "https://github.com/" + repo
	releasesURL := repoURL + "/releases"
	issuesURL := repoURL + "/issues"

	statusText := func() string {
		readyVer := m.readyUpdateVersion()
		switch {
		case m.updateDownloadingSig.Get():
			title, _, _, _ := m.updateProgressState()
			return title
		case m.checkingUpdateSig.Get():
			return "正在检查更新…"
		case m.updateErrSig.Get() != "":
			return m.updateErrSig.Get()
		case m.updateInstalledSig.Get():
			switch m.updateAutoRestartState.Get() {
			case autoRestartStateScheduled:
				return fmt.Sprintf("新版本 %s 已就绪，即将自动重启更新", readyVer)
			case autoRestartStateDeferred:
				return fmt.Sprintf("新版本 %s 已就绪，完成当前操作后自动重启", readyVer)
			default:
				return fmt.Sprintf("新版本 %s 已就绪，重启后生效", readyVer)
			}
		case m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != "":
			return fmt.Sprintf("发现新版本 %s", m.updateAvailableSig.Get())
		case m.updateResultSig.Get() != nil:
			res := m.updateResultSig.Get()
			if res.HasUpdate {
				return fmt.Sprintf("发现新版本 %s", res.LatestVersion)
			}
			return "当前已是最新版本"
		default:
			return "轻量、原生的桌面智能邮件客户端"
		}
	}

	statusLedTone := func() string {
		switch {
		case m.updateErrSig.Get() != "":
			return "error"
		case m.updateInstalledSig.Get():
			return "success"
		case m.updateDownloadingSig.Get(), m.checkingUpdateSig.Get():
			return "accent"
		case m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != "":
			return "accent"
		case m.updateResultSig.Get() != nil:
			if m.updateResultSig.Get().HasUpdate {
				return "accent"
			}
			return "success"
		default:
			return "idle"
		}
	}

	heroCardSurface := smCardAttr(false, 14)
	if smartisan {
		heroCardSurface = smCardAttr(true, 11.5)
	}
	groupCardSurface := smCardAttr(false, 12)
	if smartisan {
		groupCardSurface = smCardAttr(true, 11.5)
	}

	myui.Column().Style(s.Width(s.Fill), s.Gap(18)).Children(func() {
		// 1. 顶部品牌英雄卡 + 软件更新主区
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(18, 20),
			heroCardSurface,
			s.Gap(14),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(14)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(14), s.MinWidth(0), s.Grow(1)).Children(func() {
					// Plume 真实官方双形态应用图标（与 macOS Dock 图标 100% 一致）
					renderPlumeAppLogo(m.darkMode, 50)

					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
							myui.Text("Plume").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(textPriCol))
							if smartisan {
								myui.Row().Style(
									s.Height(20), s.Padding(0, 8), centerBoth,
									smMiniTagAttr(true, smTextSec, smCardElevated, 6),
								).Children(func() {
									myui.Text("v" + currentVer).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(textSecCol))
								})
							} else {
								myui.Row().Style(
									s.Height(20), s.Padding(0, 8), s.Radius(999), centerBoth,
									s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorder),
								).Children(func() {
									myui.Text("v" + currentVer).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
								})
							}
							// 发现新版本时展示版本跃迁徽标
							myui.Show(func() bool { return m.updateAvailableSig.Get() != "" || m.readyUpdateVersion() != "" }, func() {
								if smartisan {
									myui.DynamicOn(m.updateInstalledSig.Get, func(installed bool) {
										fg, bg := smAccent, smAccentSoft
										if installed {
											fg, bg = colAccentGreen, colSuccessSoft
										}
										myui.Row().Style(
											s.Height(20), s.Padding(0, 8), centerBoth, s.Gap(5),
											smMiniTagAttr(true, fg, bg, 6),
										).Children(func() {
											renderStatusLed(fg, 5, true)
											myui.Text(func() string {
												target := m.readyUpdateVersion()
												if target == "" {
													target = m.updateAvailableSig.Get()
												}
												return "→ " + target
											}).Style(
												s.FontSize(11),
												s.FontWeight(s.Semibold),
												s.TextColor(fg),
											)
										})
									})
								} else {
									myui.Row().Style(
										s.Height(20), s.Padding(0, 8), s.Radius(999), centerBoth,
										s.Background(func() s.Color {
											if m.updateInstalledSig.Get() {
												return colSuccessSoft
											}
											return colAccentSoft
										}),
									).Children(func() {
										myui.Text(func() string {
											target := m.readyUpdateVersion()
											if target == "" {
												target = m.updateAvailableSig.Get()
											}
											return "→ " + target
										}).Style(
											s.FontSize(11),
											s.FontWeight(s.Semibold),
											s.TextColor(func() s.Color {
												if m.updateInstalledSig.Get() {
													return colAccentGreen
												}
												return colArcSelFg
											}),
										)
									})
								}
							})
						})

						myui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
							if smartisan {
								myui.DynamicOn(statusLedTone, func(tone string) {
									switch tone {
									case "error":
										renderStatusLed(colAccentRed, 6, true)
									case "success":
										renderStatusLed(colAccentGreen, 6, true)
									case "accent":
										renderStatusLed(smAccent, 6, true)
									default:
										renderStatusLed(smTextMuted, 5.5, false)
									}
								})
							}
							myui.Text(statusText).Style(
								s.FontSize(12.5),
								s.TextColor(func() s.Color {
									if m.updateErrSig.Get() != "" {
										return colAccentRed
									}
									if m.updateInstalledSig.Get() {
										return colAccentGreen
									}
									if m.updateAvailableSig.Get() != "" {
										return textPriCol
									}
									return textMutedCol
								}),
							)
						})
					})
				})

				// 右侧动作按钮组（统一高对比按键 + 状态过渡动画）
				myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
					// 已就绪：重启更新（自动重启缓冲中额外提供「稍后」按钮）
					autoRestartPending := myui.NewMemo(func() bool {
						return m.updateInstalledSig.Get() && m.updateAutoRestartState.Get() == autoRestartStateScheduled
					})
					myui.Show(autoRestartPending, func() {
						renderArcActionButton(ArcActionButtonSpec{
							Variant:   ArcBtnSecondary,
							Height:    34,
							PaddingX:  14,
							FontSize:  12.5,
							IdleLabel: "稍后重启",
							OnClick: func() {
								m.deferAutoRestartForCurrentUpdate()
							},
						})
					})
					myui.Show(m.updateInstalledSig, func() {
						renderArcActionButton(ArcActionButtonSpec{
							Variant:   ArcBtnPrimary,
							Height:    34,
							PaddingX:  16,
							FontSize:  12.5,
							IconSize:  13.5,
							IdleIcon:  icoRefresh,
							IdleLabel: "重启更新",
							OnClick: func() {
								m.restartForUpdate()
							},
						})
					})

					// 有可用原生更新：立即更新
					canInstall := myui.NewMemo(func() bool {
						return !m.updateInstalledSig.Get() && !m.updateDownloadingSig.Get() &&
							m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != ""
					})
					myui.Show(canInstall, func() {
						renderArcActionButton(ArcActionButtonSpec{
							Variant:   ArcBtnPrimary,
							Height:    34,
							PaddingX:  16,
							FontSize:  12.5,
							IconSize:  13.5,
							IdleIcon:  icoDownload,
							IdleLabel: "立即更新",
							OnClick: func() {
								m.installNativeUpdate()
							},
						})
					})

					// 回退外链下载（开发态未启用原生更新器时）
					hasFallbackURL := myui.NewMemo(func() bool {
						res := m.updateResultSig.Get()
						return !m.updateNativeEnabledSig.Get() && res != nil && res.HasUpdate && res.ReleaseURL != ""
					})
					myui.Show(hasFallbackURL, func() {
						renderArcActionButton(ArcActionButtonSpec{
							Variant:   ArcBtnPrimary,
							Height:    34,
							PaddingX:  15,
							FontSize:  12.5,
							IdleLabel: "前往下载",
							OnClick: func() {
								if res := m.updateResultSig.Peek(); res != nil && res.ReleaseURL != "" {
									url := res.ReleaseURL
									go func() { _ = mygo.Shell.OpenExternal(url) }()
								}
							},
						})
					})

					// 下载中显示取消按钮；空闲时显示动态状态「检查更新」按钮
					myui.Show(m.updateDownloadingSig, func() {
						if smartisan {
							myui.Row().Style(
								secondaryBtnAttr(),
								s.Height(34), s.Padding(0, 14), centerBoth,
							).OnClick(func() {
								m.cancelUpdateDownload()
							}).Children(func() {
								myui.Text("取消下载").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colAccentRed))
							})
						} else {
							myui.Row().Style(
								s.Height(34), s.Padding(0, 14), s.Radius(999), centerBoth,
								s.Cursor(s.CursorPointer),
								s.Background(colArcSecondaryBg),
								s.BorderWidth(1), s.BorderColor(colBorderStrong),
								s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
								s.Hover(
									s.Background(colDangerSoft),
									s.BorderColor(colArcErrorBorder),
									s.Y(-0.5),
									s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}),
								),
								s.Pressed(s.Scale(0.94), s.Y(0.5)),
								myui.Animate(trTactile),
							).OnClick(func() {
								m.cancelUpdateDownload()
							}).Children(func() {
								myui.Text("取消下载").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colAccentRed))
							})
						}
					}, func() {
						renderArcActionButton(ArcActionButtonSpec{
							State:        m.updateCheckState,
							Variant:      ArcBtnSecondary,
							Height:       34,
							PaddingX:     15,
							FontSize:     12.5,
							IconSize:     13.5,
							IdleIcon:     icoRefresh,
							IdleLabel:    "检查更新",
							PendingLabel: "检查中…",
							SuccessLabel: "检查完成",
							ErrorLabel:   "检查失败",
							OnClick: func() {
								m.checkUpdate()
							},
						})
					})
				})
			})

			// 下载进度面板（3 阶段精简胶囊 + 8px 单调平滑进度条）
			myui.Show(m.updateDownloadingSig, func() {
				var progressPanelSurface s.Attr
				if smartisan {
					progressPanelSurface = smWellAttr(true, 9.5)
				} else {
					progressPanelSurface = s.Of(
						s.Radius(10),
						s.Background(colCardBg),
						s.BorderWidth(1),
						s.BorderColor(colBorderSubtle),
					)
				}
				myui.Column().Style(
					s.Width(s.Fill),
					s.Padding(12, 14),
					progressPanelSurface,
					s.Gap(10),
					s.Enter(s.Opacity(0), s.Y(-6)),
					s.Exit(s.Opacity(0), s.Y(-4)),
					myui.Animate(trExpandPanel),
				).Children(func() {
					myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						stageStep := func() int {
							_, _, _, ratio := m.updateProgressState()
							if ratio >= 1.0 {
								return 2
							}
							if ratio > 0 {
								return 1
							}
							return 0
						}
						myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							for idx, lbl := range []string{"1. 连接中", "2. 下载更新", "3. 准备安装"} {
								stepIdx := idx
								var stepSt s.Attr
								if smartisan {
									activeTag := smMiniTagAttr(true, smAccent, smAccentSoft, 6)
									idleTag := s.Of(s.Radius(6), s.Background(s.Transparent))
									stepSt = s.Dynamic(func() s.Attr {
										if stageStep() == stepIdx {
											return activeTag
										}
										return idleTag
									})
								} else {
									stepSt = s.Of(
										s.Radius(999),
										s.Background(func() s.Color {
											if stageStep() == stepIdx {
												return colAccentSoft
											}
											return s.Transparent
										}),
									)
								}
								myui.Row().Style(
									s.Height(22), s.Padding(0, 8), centerBoth,
									stepSt,
								).Children(func() {
									myui.Text(lbl).Style(
										s.FontSize(11),
										s.FontWeight(func() s.Weight {
											if stageStep() == stepIdx {
												return s.Medium
											}
											return s.Regular
										}),
										s.TextColor(func() s.Color {
											cur := stageStep()
											if cur == stepIdx {
												if smartisan {
													return smAccent
												}
												return colTextPrimary
											}
											if cur > stepIdx {
												return colAccentGreen
											}
											return textMutedCol
										}),
									)
								})
							}
						})
						myui.Text(func() string {
							_, _, pct, _ := m.updateProgressState()
							return pct
						}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(textPriCol))
					})

					renderFeatherProgressBar(func() float64 {
						_, _, _, ratio := m.updateProgressState()
						return ratio
					}, 8)

					myui.Text(func() string {
						_, detail, _, _ := m.updateProgressState()
						return detail
					}).Style(s.FontSize(11.5), s.TextColor(textMutedCol))
				})
			})
		})

		// 2. 分版本时间线卡片式「更新日志」（单版本直接展示，跨多版本时最新版本展开、历史跨版本可折叠）
		hasNotes := myui.NewMemo(func() bool { return m.activeUpdateNotes() != "" })
		myui.Show(hasNotes, func() {
			m.updateMarkdownOpts.WrapCode = true
			if m.updateMarkdownOpts.OnLink == nil {
				m.updateMarkdownOpts.OnLink = func(dest string) bool {
					if myui.SafeToOpen(dest) {
						go func(u string) { _ = mygo.Shell.OpenExternal(u) }(dest)
					}
					return true
				}
			}
			myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				renderAboutGroupHeader("更新日志", "")
				type updateNotesKey struct {
					notes  string
					target string
				}
				myui.DynamicOn(func() updateNotesKey {
					return updateNotesKey{
						notes:  m.activeUpdateNotes(),
						target: m.activeUpdateTargetVersion(),
					}
				}, func(snap updateNotesKey) {
					sections := parseUpdateNoteSections(snap.notes, snap.target)
					myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						for idx, sec := range sections {
							secIdx := idx
							secVer := sec.Version
							secBody := sec.Body
							isLatest := secIdx == 0
							expanded := myui.NewMemo(func() bool {
								if isLatest {
									return !m.updateExpandedVers.Get()["collapse:"+secVer]
								}
								return m.updateExpandedVers.Get()[secVer]
							})
							myui.Column().Style(
								s.Width(s.Fill),
								groupCardSurface,
								s.Overflow(s.Clip),
							).Children(func() {
								// 版本卡片头部（多版本时点击可折叠/展开）
								hdrHoverBg := colSubtleBg
								if smartisan {
									hdrHoverBg = smCardHover
								}
								myui.Row().Style(
									s.Width(s.Fill),
									s.Padding(11, 16),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Cursor(s.CursorPointer),
									s.Hover(s.Background(hdrHoverBg)),
									myui.Animate(trTactile),
								).OnClick(func() {
									if isLatest {
										m.ToggleUpdateNoteVersion("collapse:" + secVer)
									} else {
										m.ToggleUpdateNoteVersion(secVer)
									}
								}).Children(func() {
									myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
										if secVer != "" {
											if smartisan {
												vFg, vBg := smTextSec, smCardElevated
												if isLatest {
													vFg, vBg = smAccent, smAccentSoft
												}
												myui.Row().Style(
													s.Height(20), s.Padding(0, 8), centerBoth,
													smMiniTagAttr(true, vFg, vBg, 6),
												).Children(func() {
													myui.Text("v" + secVer).Style(
														s.FontSize(11), s.FontWeight(s.Semibold),
														s.TextColor(vFg),
													)
												})
											} else {
												myui.Row().Style(
													s.Height(20), s.Padding(0, 8), s.Radius(999), centerBoth,
													s.Background(func() s.Color {
														if isLatest {
															return colAccentSoft
														}
														return colSubtleBg
													}),
												).Children(func() {
													myui.Text("v" + secVer).Style(
														s.FontSize(11), s.FontWeight(s.Semibold),
														s.TextColor(func() s.Color {
															if isLatest {
																return colArcSelFg
															}
															return colTextSecondary
														}),
													)
												})
											}
										}
										if isLatest {
											if smartisan {
												myui.Row().Style(
													s.Height(19), s.Padding(0, 7), centerBoth, s.Gap(5),
													smMiniTagAttr(true, colAccentGreen, colSuccessSoft, 5.5),
												).Children(func() {
													renderStatusLed(colAccentGreen, 5, true)
													myui.Text("最新").Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(colAccentGreen))
												})
											} else {
												myui.Row().Style(
													s.Height(18), s.Padding(0, 7), s.Radius(999), centerBoth,
													s.Background(colSuccessSoft),
												).Children(func() {
													myui.Text("最新").Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(colAccentGreen))
												})
											}
										} else {
											myui.Text("包含于本次升级").Style(s.FontSize(11.5), s.TextColor(textMutedCol))
										}
									})
									myui.Icon(icoChevronDown).Style(
										s.Width(13), s.Height(13),
										s.TextColor(textMutedCol),
										s.Rotate(func() float32 {
											if expanded.Get() {
												return 0
											}
											return -90
										}),
										myui.Animate(trTactile),
									)
								})

								myui.Show(expanded, func() {
									bodyBg := colCardBg
									if smartisan {
										bodyBg = smCardElevated
									}
									myui.Column().Style(
										s.Width(s.Fill),
										s.Padding(12, 16),
										s.Background(bodyBg),
										s.BorderWidth(1, 0, 0, 0),
										s.BorderColor(borderSubtleCol),
									).Children(func() {
										markdown.View(func() string { return secBody }, &m.updateMarkdownOpts)
									})
								})
							})
						}
					})
				})
			})
		})

		// 3. 分类：更新设置（自动检查频率与是否自动下载策略）
		myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			renderAboutGroupHeader("更新", "软件打开时自动检查一次，之后每隔 5 分钟自动检查一次")
			myui.Column().Style(
				s.Width(s.Fill),
				groupCardSurface,
				s.Overflow(s.Clip),
			).Children(func() {
				renderUpdatePolicyOption(
					m,
					UpdatePolicyAutoRestart,
					"自动更新并重启",
					"",
					"检测到新版本后自动下载并在就绪后重启应用，写邮件时自动延后",
					false,
				)
				renderUpdatePolicyOption(
					m,
					UpdatePolicyAutoDownload,
					"自动下载更新",
					"推荐",
					"检测到新版本后自动在后台下载，完成后提示重启更新",
					true,
				)
				renderUpdatePolicyOption(
					m,
					UpdatePolicyCheckOnly,
					"仅检测不下载",
					"",
					"检测到新版本时仅显示红点提醒，由你手动决定何时下载",
					true,
				)
				renderUpdatePolicyOption(
					m,
					UpdatePolicyManual,
					"仅手动检查",
					"",
					"关闭后台定时检测，仅在手动点击「检查更新」时联网检查",
					true,
				)
			})
		})

		// 4. 分类：项目与官网（官方网站 / GitHub 仓库 / Releases / 问题反馈 / 日志与诊断）
		myui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			renderAboutGroupHeader("项目与官网", "")
			myui.Column().Style(
				s.Width(s.Fill),
				groupCardSurface,
				s.Overflow(s.Clip),
			).Children(func() {
				renderAboutLinkRow(icoGlobe, "官方网站", "kevinxc5.github.io/plume-site · 产品介绍与多平台下载", "打开", true, false, func() {
					go func() { _ = mygo.Shell.OpenExternal(websiteURL) }()
				})
				renderAboutLinkRow(icoCode, "GitHub 仓库", "github.com/"+repo+" · 项目源代码与开源协议", "打开", true, true, func() {
					go func() { _ = mygo.Shell.OpenExternal(repoURL) }()
				})
				renderAboutLinkRow(icoTag, "版本历史（Releases）", "查看全部历史发行版与完整更新记录", "打开", true, true, func() {
					go func() { _ = mygo.Shell.OpenExternal(releasesURL) }()
				})
				renderAboutLinkRow(icoBug, "问题反馈与建议（Issues）", "提交使用问题、Bug 报告或功能建议", "打开", true, true, func() {
					go func() { _ = mygo.Shell.OpenExternal(issuesURL) }()
				})
				renderAboutLinkRow(icoFolderOpen, "打开日志目录", "在文件管理器中查看本地运行与同步日志", "打开", false, true, func() {
					m.OpenLogDir()
				})
				renderAboutLinkRow(icoCopy, "复制版本与环境信息", "一键复制版本号、Commit 与平台信息用于反馈", "复制", false, true, func() {
					m.CopyDiagnosticsInfo()
				})
			})
		})
	})
}

func renderAboutGroupHeader(title, subtitle string) {
	myui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(0, 2)).Children(func() {
		myui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(uiTextPrimaryCol()))
		if subtitle != "" {
			myui.Text(subtitle).Style(s.FontSize(11.5), s.TextColor(uiTextMutedCol()))
		}
	})
}

func renderUpdatePolicyOption(m *MailModel, policy, title, badge, desc string, topDivider bool) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textMutedCol := uiTextMutedCol()

	selected := myui.NewMemo(func() bool {
		return normalizeUpdatePolicy(m.updatePolicy.Get()) == policy
	})
	selBg := colAccentSoft
	hovBg := colSubtleBg
	if smartisan {
		selBg = smCardSelected
		hovBg = smCardHover
	}
	rowStyle := []s.Attr{
		s.Width(s.Fill),
		s.Padding(12, 16),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if selected.Get() {
				return selBg
			}
			return s.Transparent
		}),
		s.Hover(s.Background(hovBg)),
		myui.Animate(trTactile),
	}
	if topDivider {
		rowStyle = append(rowStyle, s.BorderWidth(1, 0, 0, 0), s.BorderColor(uiBorderSubtleCol()))
	}
	myui.Row().Style(rowStyle...).OnClick(func() {
		m.SetUpdatePolicy(policy)
	}).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(12), s.Grow(1), s.MinWidth(0)).Children(func() {
			// 单选圆点指示器（拟物：工业蓝光晕圆钮；简约：Arc 单色圆点）
			if smartisan {
				onShadow := []s.BoxShadow{
					{X: 0, Y: 0.8, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true},
					{X: 0, Y: 1, Blur: 4, Color: smSwLedGlow},
				}
				offShadow := []s.BoxShadow{
					{X: 0, Y: 1, Blur: 2, Color: smWellInset, Inset: true},
				}
				myui.Row().Style(
					s.Width(17), s.Height(17), s.Radius(999), centerBoth, s.NoShrink(true),
					s.BorderWidth(1.5),
					s.BorderColor(func() s.Color {
						if selected.Get() {
							return smAccent
						}
						return smInputBorder
					}),
					s.Background(func() s.Color {
						if selected.Get() {
							return smAccent
						}
						return smWellBg
					}),
					s.Shadow(func() []s.BoxShadow {
						if selected.Get() {
							return onShadow
						}
						return offShadow
					}),
				).Children(func() {
					myui.Show(selected, func() {
						myui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(s.Hex("#FFFFFF")))
					})
				})
			} else {
				myui.Row().Style(
					s.Width(17), s.Height(17), s.Radius(999), centerBoth, s.NoShrink(true),
					s.BorderWidth(1.5),
					s.BorderColor(func() s.Color {
						if selected.Get() {
							return colArcControlOn
						}
						return colBorderStrong
					}),
					s.Background(func() s.Color {
						if selected.Get() {
							return colArcControlOn
						}
						return s.Transparent
					}),
				).Children(func() {
					myui.Show(selected, func() {
						myui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(colArcControlGlyph))
					})
				})
			}

			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					myui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(textPriCol))
					if badge != "" {
						if smartisan {
							myui.Row().Style(
								s.Height(18), s.Padding(0, 7), centerBoth,
								smMiniTagAttr(true, smAccent, smAccentSoft, 5.5),
							).Children(func() {
								myui.Text(badge).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(smAccent))
							})
						} else {
							myui.Row().Style(
								s.Height(18), s.Padding(0, 7), s.Radius(999), centerBoth,
								s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorder),
							).Children(func() {
								myui.Text(badge).Style(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
							})
						}
					}
				})
				myui.Text(desc).Style(s.FontSize(11.5), s.TextColor(textMutedCol))
			})
		})
	})
}

func renderAboutLinkRow(icon *myui.SVG, title, subtitle, actionLabel string, external, topDivider bool, onClick func()) {
	smartisan := isSmartisanUI()
	textPriCol := uiTextPrimaryCol()
	textSecCol := uiTextSecondaryCol()
	textMutedCol := uiTextMutedCol()
	borderSubtleCol := uiBorderSubtleCol()

	hovBg := colSubtleBg
	if smartisan {
		hovBg = smCardHover
	}
	rowStyle := []s.Attr{
		s.Width(s.Fill),
		s.Padding(12, 16),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(12),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(hovBg)),
		s.Pressed(s.Scale(0.995)),
		myui.Animate(trTactile),
	}
	if topDivider {
		rowStyle = append(rowStyle, s.BorderWidth(1, 0, 0, 0), s.BorderColor(borderSubtleCol))
	}
	myui.Row().Style(rowStyle...).OnClick(onClick).Children(func() {
		myui.Row().Style(s.Align(s.Center), s.Gap(11), s.Grow(1), s.MinWidth(0)).Children(func() {
			var tileSt s.Attr
			if smartisan {
				tileSt = smButtonAttr(true, 8, false)
			} else {
				tileSt = s.Of(s.Radius(8), s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorderSubtle))
			}
			myui.Row().Style(
				s.Width(30), s.Height(30), centerBoth, s.NoShrink(true),
				tileSt,
			).Children(func() {
				myui.Icon(icon).Style(s.Width(14.5), s.Height(14.5), s.TextColor(textSecCol))
			})
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(textPriCol))
				myui.Text(subtitle).Style(s.FontSize(11.5), s.TextColor(textMutedCol), s.SingleLine(true))
			})
		})
		myui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
			if actionLabel != "" {
				myui.Text(actionLabel).Style(s.FontSize(12), s.TextColor(textSecCol))
			}
			if external {
				myui.Icon(icoExternalLink).Style(s.Width(12.5), s.Height(12.5), s.TextColor(textMutedCol))
			} else {
				myui.Icon(icoChevronRt).Style(s.Width(13), s.Height(13), s.TextColor(textMutedCol))
			}
		})
	})
}

func (m *MailModel) updateProgressState() (title, detail, pctLabel string, ratio float64) {
	ver := strings.TrimSpace(m.updateAvailableSig.Get())
	if ver == "" {
		ver = "新版本"
	}
	downloaded := m.updateDownloadedSig.Get()
	total := m.updateTotalSig.Get()
	maxRatio := m.updateMaxRatioSig.Get()
	switch {
	case total > 0 && downloaded >= total:
		return fmt.Sprintf("正在准备安装 %s…", ver),
			fmt.Sprintf("已下载 %s / %s", mail.FormatByteSize(total), mail.FormatByteSize(total)),
			"100%", 1.0
	case total > 0:
		r := min(1.0, max(0.0, float64(downloaded)/float64(total)))
		if maxRatio > r {
			r = maxRatio
		}
		pct := min(100, int(r*100))
		return fmt.Sprintf("正在下载 %s", ver),
			fmt.Sprintf("已下载 %s / %s", mail.FormatByteSize(downloaded), mail.FormatByteSize(total)),
			fmt.Sprintf("%d%%", pct), r
	case downloaded > 0:
		return fmt.Sprintf("正在下载 %s", ver),
			fmt.Sprintf("已下载 %s", mail.FormatByteSize(downloaded)),
			"", maxRatio
	default:
		return fmt.Sprintf("正在准备下载 %s…", ver), "正在连接更新服务器…", "", maxRatio
	}
}

func (m *MailModel) activeUpdateTargetVersion() string {
	if v := strings.TrimSpace(m.readyUpdateVersion()); v != "" {
		return v
	}
	if v := strings.TrimSpace(m.updateAvailableSig.Get()); v != "" {
		return v
	}
	if res := m.updateResultSig.Get(); res != nil && res.HasUpdate {
		return strings.TrimSpace(res.LatestVersion)
	}
	return ""
}

func (m *MailModel) activeUpdateNotes() string {
	if m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != "" {
		if notes := strings.TrimSpace(m.updateNotesSig.Get()); notes != "" {
			return notes
		}
	}
	if res := m.updateResultSig.Get(); res != nil && res.HasUpdate {
		if notes := strings.TrimSpace(res.ReleaseNotes); notes != "" {
			return notes
		}
	}
	return ""
}
