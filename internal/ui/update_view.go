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

// renderFeatherProgressBar 渲染带平滑阻尼宽度动画（trProgress）的 Plume 羽色极光进度条（零高负载空转动画）。
func renderFeatherProgressBar(ratioFn func() float64, height float32) {
	myui.Box().Style(
		s.Width(s.Fill),
		s.Height(height),
		s.Radius(99),
		s.Background(colSubtleBg),
		s.Overflow(s.Clip),
	).Children(func() {
		myui.Box().Style(
			s.Height(s.Fill),
			s.Radius(99),
			s.Width(func() s.Length {
				r := ratioFn()
				if r < 0 {
					// 正在建立连接/握手阶段给出柔和起步占位，避免无限来回跑马灯消耗 CPU
					return s.Percent(16)
				}
				if r < 0.04 {
					r = 0.04
				}
				if r > 1 {
					r = 1
				}
				return s.Percent(float32(r * 100))
			}),
			myui.GradientFill(myui.LinearGradient{
				Angle: 90,
				Oklab: true,
				Stops: []myui.GradientStop{
					{Color: colComposeBgStart, At: 0},
					{Color: colComposeBgEnd, At: 1},
				},
			}),
			myui.Animate(trProgress),
		)
	})
}

// renderUpdateFloatingCard 在窗口右下角以 Arc UI 悬浮卡片形式展示后台签名增量更新进度或一键重启提示，
// 彻底避免压迫左上角 macOS 红绿灯与三栏工作区布局。
func renderUpdateFloatingCard(m *MailModel) {
	modeFn := func() updateBannerMode {
		if m.updateDownloadingSig.Get() && m.updateAvailableSig.Get() != "" {
			return updateBannerDownloading
		}
		if m.updateInstalledSig.Get() && m.readyUpdateVersion() != "" {
			return updateBannerReady
		}
		return updateBannerNone
	}
	isVisible := myui.NewMemo(func() bool {
		return modeFn() != updateBannerNone
	})

	myui.Show(isVisible, func() {
		myui.Overlay(func() {
			myui.Box().Style(
				s.Position(s.Absolute),
				s.Right(20),
				s.Bottom(20),
				s.Width(348),
			).Children(func() {
				myui.DynamicOn(modeFn, func(mode updateBannerMode) {
					switch mode {
					case updateBannerDownloading:
						myui.Column().Style(
							s.Width(s.Fill),
							s.Padding(14, 16),
							s.Radius(14),
							s.Gap(10),
							s.Background(colCardBg),
							s.BorderWidth(1),
							s.BorderColor(colBorder),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 14, Blur: 36, Color: colPopShadow},
								s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow},
							),
							s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.96)),
							s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.97)),
							myui.Animate(trPopup),
						).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
								myui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0), s.Grow(1)).Children(func() {
									myui.Row().Style(
										s.Width(26), s.Height(26), s.Radius(8), centerBoth, s.NoShrink(true),
										s.Background(colAccentSoft),
									).Children(func() {
										myui.Icon(icoDownload).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentIndigo))
									})
									myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										myui.Text(func() string {
											title, _, _, _ := m.updateProgressState()
											return title
										}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary), s.SingleLine(true))
										myui.Text(func() string {
											_, detail, _, _ := m.updateProgressState()
											return detail
										}).Style(s.FontSize(11), s.TextColor(colTextMuted), s.SingleLine(true))
									})
								})
								myui.Text(func() string {
									_, _, pct, _ := m.updateProgressState()
									return pct
								}).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colAccentIndigo), s.NoShrink(true))
							})

							renderFeatherProgressBar(func() float64 {
								_, _, _, ratio := m.updateProgressState()
								return ratio
							}, 6)

							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								myui.Row().Style(
									s.Padding(2, 6), s.Radius(6), s.Cursor(s.CursorPointer),
									s.Hover(s.Background(colSubtleBg)), myui.Animate(trTactile),
								).OnClick(func() {
									m.settingsTab.Set("updates")
									m.settingsOpen.Set(true)
								}).Children(func() {
									myui.Text("查看详情").Style(s.FontSize(11.5), s.TextColor(colTextSecondary))
								})
								myui.Row().Style(
									s.Padding(2, 8), s.Radius(6), s.Cursor(s.CursorPointer),
									s.Hover(s.Background(colDangerSoft)), myui.Animate(trTactile),
								).OnClick(func() {
									m.cancelUpdateDownload()
								}).Children(func() {
									myui.Text("取消").Style(s.FontSize(11.5), s.TextColor(colAccentRed))
								})
							})
						})

					case updateBannerReady:
						myui.Column().Style(
							s.Width(s.Fill),
							s.Padding(14, 16),
							s.Radius(14),
							s.Gap(10),
							s.Background(colCardBg),
							s.BorderWidth(1),
							s.BorderColor(colBorder),
							s.Shadow(
								s.BoxShadow{X: 0, Y: 14, Blur: 36, Color: colPopShadow},
								s.BoxShadow{X: 0, Y: 2, Blur: 8, Color: colSecBtnShadow},
							),
							s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.96)),
							s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.97)),
							myui.Animate(trPopup),
						).Children(func() {
							myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
								myui.Row().Style(
									s.Width(30), s.Height(30), s.Radius(9), centerBoth, s.NoShrink(true),
									s.Background(colSuccessSoft),
								).Children(func() {
									myui.Icon(icoCheck).Style(s.Width(15), s.Height(15), s.TextColor(colAccentGreen))
								})
								myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									myui.Text(func() string {
										return fmt.Sprintf("Plume %s 已准备就绪", m.readyUpdateVersion())
									}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
									myui.Text("Ed25519 签名校验通过，重启后立即生效").Style(s.FontSize(11.5), s.TextColor(colTextMuted))
								})
							})

							myui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
								myui.Row().Style(styleSecondaryBtn, s.Height(28), s.Padding(0, 12), centerBoth).OnClick(func() {
									m.settingsTab.Set("updates")
									m.settingsOpen.Set(true)
								}).Children(func() {
									myui.Text("查看日志").Style(s.FontSize(12), s.TextColor(colTextSecondary))
								})
								myui.Row().Style(
									s.Height(28), s.Padding(0, 14), s.Radius(8), centerBoth, s.Gap(5),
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
									s.Pressed(s.Scale(0.96)),
									myui.Animate(trTactile),
								).OnClick(func() {
									m.restartForUpdate()
								}).Children(func() {
									myui.Text("立即重启更新").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colComposeFg))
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
	currentVer := strings.TrimPrefix(strings.TrimSpace(mygo.App.Version()), "v")
	if currentVer == "" || currentVer == "0.0.0" {
		currentVer = strings.TrimPrefix(strings.TrimSpace(version.Version), "v")
	}

	statusText := func() string {
		readyVer := m.readyUpdateVersion()
		switch {
		case m.updateDownloadingSig.Get():
			title, _, _, _ := m.updateProgressState()
			return title
		case m.checkingUpdateSig.Get():
			return "正在向更新服务器检查新版本…"
		case m.updateErrSig.Get() != "":
			return m.updateErrSig.Get()
		case m.updateInstalledSig.Get():
			return fmt.Sprintf("新版本 %s 已完成 Ed25519 签名校验，重启后立即生效", readyVer)
		case m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != "":
			return fmt.Sprintf("发现新版本 %s，支持签名增量更新", m.updateAvailableSig.Get())
		case m.updateResultSig.Get() != nil:
			res := m.updateResultSig.Get()
			if res.HasUpdate {
				return fmt.Sprintf("发现新版本 %s", res.LatestVersion)
			}
			return "当前已是最新版本"
		default:
			return "支持后台自动检测与 Ed25519 签名增量补丁更新"
		}
	}

	myui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
		// 1. Plume 版本英雄卡片（羽色品牌徽标 + 版本跃迁胶囊 + 主操作按钮）
		myui.Column().Style(
			s.Width(s.Fill),
			s.Padding(18, 20),
			s.Radius(14),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Gap(14),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(14)).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(14), s.MinWidth(0), s.Grow(1)).Children(func() {
					// 羽色立体品牌图标
					myui.Row().Style(
						s.Width(46), s.Height(46), s.Radius(13), centerBoth, s.NoShrink(true),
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
							s.BoxShadow{X: 0, Y: 4, Blur: 12, Color: colComposeShadow},
						),
					).Children(func() {
						myui.Icon(icoFeather).Style(s.Width(22), s.Height(22), s.TextColor(s.Hex("#FFFFFF")))
					})

					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						myui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
							myui.Text("Plume").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(colTextPrimary))
							myui.Row().Style(
								s.Height(20), s.Padding(0, 8), s.Radius(999), centerBoth,
								s.Background(colSubtleBg), s.BorderWidth(1), s.BorderColor(colBorder),
							).Children(func() {
								myui.Text("v" + currentVer).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(colTextSecondary))
							})
							// 发现新版本时展示优雅的版本跃迁胶囊
							myui.Show(func() bool { return m.updateAvailableSig.Get() != "" || m.readyUpdateVersion() != "" }, func() {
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
											return colAccentIndigo
										}),
									)
								})
							})
						})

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
									return colAccentIndigo
								}
								return colTextMuted
							}),
						)
					})
				})

				// 右侧动作按钮组
				myui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
					// 已就绪：立即重启更新
					myui.Show(m.updateInstalledSig, func() {
						myui.Row().Style(
							s.Height(34), s.Padding(0, 16), s.Radius(8), centerBoth, s.Gap(6),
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
								s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colComposeShadow},
							),
							s.Pressed(s.Scale(0.96)),
							myui.Animate(trTactile),
						).OnClick(func() {
							m.restartForUpdate()
						}).Children(func() {
							myui.Icon(icoRefresh).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colComposeFg))
							myui.Text("立即重启更新").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colComposeFg))
						})
					})

					// 有可用原生更新：立即增量更新
					canInstall := myui.NewMemo(func() bool {
						return !m.updateInstalledSig.Get() && !m.updateDownloadingSig.Get() &&
							m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != ""
					})
					myui.Show(canInstall, func() {
						myui.Row().Style(
							s.Height(34), s.Padding(0, 16), s.Radius(8), centerBoth, s.Gap(6),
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
								s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colComposeShadow},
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
							s.Pressed(s.Scale(0.96)),
							myui.Animate(trTactile),
						).OnClick(func() {
							m.installNativeUpdate()
						}).Children(func() {
							myui.Icon(icoDownload).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colComposeFg))
							myui.Text("立即增量更新").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colComposeFg))
						})
					})

					// 回退外链下载（开发态未启用原生更新器时）
					hasFallbackURL := myui.NewMemo(func() bool {
						res := m.updateResultSig.Get()
						return !m.updateNativeEnabledSig.Get() && res != nil && res.HasUpdate && res.ReleaseURL != ""
					})
					myui.Show(hasFallbackURL, func() {
						myui.Row().Style(
							s.Height(34), s.Padding(0, 15), s.Radius(8), centerBoth,
							s.Cursor(s.CursorPointer),
							s.Background(colPrimaryBtnBg), s.Hover(s.Background(colPrimaryBtnHover)),
							s.Pressed(s.Scale(0.96)), myui.Animate(trTactile),
						).OnClick(func() {
							if res := m.updateResultSig.Peek(); res != nil && res.ReleaseURL != "" {
								url := res.ReleaseURL
								go func() { _ = mygo.Shell.OpenExternal(url) }()
							}
						}).Children(func() {
							myui.Text("前往下载").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
						})
					})

					// 下载中显示取消按钮；空闲时显示检查更新按钮
					myui.Show(m.updateDownloadingSig, func() {
						myui.Row().Style(
							styleSecondaryBtn, s.Height(34), s.Padding(0, 14), centerBoth,
						).OnClick(func() {
							m.cancelUpdateDownload()
						}).Children(func() {
							myui.Text("取消下载").Style(s.FontSize(12.5), s.TextColor(colAccentRed))
						})
					}, func() {
						myui.Row().Style(styleSecondaryBtn, s.Height(34), s.Padding(0, 14), centerBoth, s.Gap(6)).OnClick(func() {
							m.checkUpdate()
						}).Children(func() {
							myui.Icon(icoRefresh).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextSecondary))
							myui.Text(func() string {
								if m.checkingUpdateSig.Get() {
									return "检查中…"
								}
								return "检查更新"
							}).Style(s.FontSize(12.5), s.TextColor(colTextPrimary))
						})
					})
				})
			})

			// 2. 下载与校验平滑进度区（带分阶段胶囊 + 8px 羽色平滑阻尼进度条）
			myui.Show(m.updateDownloadingSig, func() {
				myui.Column().Style(
					s.Width(s.Fill),
					s.Padding(12, 14),
					s.Radius(10),
					s.Background(colCardBg),
					s.BorderWidth(1),
					s.BorderColor(colBorderSubtle),
					s.Gap(10),
					s.Enter(s.Opacity(0), s.Y(-6)),
					s.Exit(s.Opacity(0), s.Y(-4)),
					myui.Animate(trExpandPanel),
				).Children(func() {
					// 3 阶段状态胶囊
					myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						stageStep := func() int {
							_, _, _, ratio := m.updateProgressState()
							if ratio >= 1.0 {
								return 2 // 校验安装
							}
							if ratio > 0 {
								return 1 // 下载中
							}
							return 0 // 连接中
						}
						myui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
							for idx, lbl := range []string{"1. 连接服务器", "2. 下载增量补丁", "3. 签名校验安装"} {
								stepIdx := idx
								myui.Row().Style(
									s.Height(22), s.Padding(0, 8), s.Radius(999), centerBoth,
									s.Background(func() s.Color {
										if stageStep() == stepIdx {
											return colAccentSoft
										}
										return s.Transparent
									}),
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
												return colAccentIndigo
											}
											if cur > stepIdx {
												return colAccentGreen
											}
											return colTextMuted
										}),
									)
								})
							}
						})
						myui.Text(func() string {
							_, _, pct, _ := m.updateProgressState()
							return pct
						}).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(colAccentIndigo))
					})

					// 8px 羽色极光平滑阻尼进度条
					renderFeatherProgressBar(func() float64 {
						_, _, _, ratio := m.updateProgressState()
						return ratio
					}, 8)

					myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						myui.Text(func() string {
							_, detail, _, _ := m.updateProgressState()
							return detail
						}).Style(s.FontSize(11.5), s.TextColor(colTextMuted))
						myui.Text("Ed25519 签名验证保护").Style(s.FontSize(11), s.TextColor(colTextSubtle))
					})
				})
			})
		})

		// 3. 更新日志卡片（存在更新说明时优雅展示）
		myui.Show(func() bool { return m.activeUpdateNotes() != "" }, func() {
			m.updateMarkdownOpts.WrapCode = true
			if m.updateMarkdownOpts.OnLink == nil {
				m.updateMarkdownOpts.OnLink = func(dest string) {
					if myui.SafeToOpen(dest) {
						go func(u string) { _ = mygo.Shell.OpenExternal(u) }(dest)
					}
				}
			}
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(16, 18),
				s.Radius(12),
				s.Background(colMetaCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Gap(10),
			).Children(func() {
				myui.Text("更新日志").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
				myui.Column().Style(
					s.Width(s.Fill), s.Padding(12, 14), s.Radius(9),
					s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorderSubtle),
				).Children(func() {
					markdown.View(m.activeUpdateNotes, &m.updateMarkdownOpts)
				})
			})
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
	switch {
	case total > 0 && downloaded >= total:
		return fmt.Sprintf("正在校验并安装 %s…", ver),
			fmt.Sprintf("已下载 %s / %s", mail.FormatByteSize(total), mail.FormatByteSize(total)),
			"100%", 1.0
	case total > 0:
		r := min(1.0, max(0.0, float64(downloaded)/float64(total)))
		pct := min(100, int(downloaded*100/total))
		return fmt.Sprintf("正在下载增量更新 %s", ver),
			fmt.Sprintf("已下载 %s / %s", mail.FormatByteSize(downloaded), mail.FormatByteSize(total)),
			fmt.Sprintf("%d%%", pct), r
	case downloaded > 0:
		return fmt.Sprintf("正在下载增量更新 %s", ver),
			fmt.Sprintf("已下载 %s", mail.FormatByteSize(downloaded)),
			"", -1
	default:
		return fmt.Sprintf("正在准备下载 %s…", ver), "正在连接更新服务器…", "", -1
	}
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
