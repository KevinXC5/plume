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

// renderUpdateTopBanner 在窗口顶部展示后台签名增量更新的下载进度条或一键重启提示。
func renderUpdateTopBanner(m *MailModel) {
	modeFn := func() updateBannerMode {
		if m.updateDownloadingSig.Get() && m.updateAvailableSig.Get() != "" {
			return updateBannerDownloading
		}
		if m.updateInstalledSig.Get() && m.readyUpdateVersion() != "" {
			return updateBannerReady
		}
		return updateBannerNone
	}

	myui.DynamicOn(modeFn, func(mode updateBannerMode) {
		switch mode {
		case updateBannerDownloading:
			myui.Column().Style(
				s.Width(s.Fill),
				s.Padding(8, 16),
				s.Gap(6),
				s.Background(colAccentSoft),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colBorder),
				s.Enter(s.Opacity(0), s.Y(-8)),
				s.Exit(s.Opacity(0), s.Y(-8)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10)).Children(func() {
					myui.Text(func() string {
						title, detail, _, _ := m.updateProgressState()
						if detail != "" {
							return title + " · " + detail
						}
						return title
					}).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colAccentBlue))

					myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
						myui.Text(func() string {
							_, _, pct, _ := m.updateProgressState()
							return pct
						}).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(colAccentBlue))
						myui.Row().Style(
							styleSecondaryBtn, s.Height(24), s.Padding(0, 10), centerBoth,
						).OnClick(func() {
							m.cancelUpdateDownload()
						}).Children(func() {
							myui.Text("取消").Style(s.FontSize(11.5), s.TextColor(colAccentRed))
						})
					})
				})
				myui.ProgressBar(func() float64 {
					_, _, _, ratio := m.updateProgressState()
					return ratio
				}).Style(s.Width(s.Fill), s.Height(4), s.Radius(99), s.Background(colSubtleBg), s.TextColor(colAccentBlue))
			})

		case updateBannerReady:
			myui.Row().Style(
				s.Width(s.Fill),
				s.Padding(8, 16),
				s.Gap(10),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Background(colSuccessSoft),
				s.BorderWidth(0, 0, 1, 0),
				s.BorderColor(colBorder),
				s.Enter(s.Opacity(0), s.Y(-8)),
				s.Exit(s.Opacity(0), s.Y(-8)),
				myui.Animate(trExpandPanel),
			).Children(func() {
				myui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
					myui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(colAccentGreen))
					myui.Text(func() string {
						return fmt.Sprintf("Plume %s 签名增量更新已就绪，重启后生效", m.readyUpdateVersion())
					}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colAccentGreen))
				})
				myui.Row().Style(
					s.Height(26), s.Padding(0, 12), s.Radius(7), centerBoth,
					s.Cursor(s.CursorPointer),
					s.Background(colAccentGreen),
					s.Pressed(s.Scale(0.96)),
					myui.Animate(trTactile),
				).OnClick(func() {
					m.restartForUpdate()
				}).Children(func() {
					myui.Text("立即重启").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
				})
			})
		}
	})
}

func renderUpdateSettingsSection(m *MailModel) {
	statusText := func() string {
		readyVer := m.readyUpdateVersion()
		switch {
		case m.updateDownloadingSig.Get():
			title, _, _, _ := m.updateProgressState()
			return title
		case m.checkingUpdateSig.Get():
			return "正在检查新版本…"
		case m.updateErrSig.Get() != "":
			return m.updateErrSig.Get()
		case m.updateInstalledSig.Get():
			return fmt.Sprintf("新版本 %s 已下载校验完成，重启后生效", readyVer)
		case m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != "":
			return fmt.Sprintf("发现新版本 %s（支持 Ed25519 签名增量更新）", m.updateAvailableSig.Get())
		case m.updateResultSig.Get() != nil:
			res := m.updateResultSig.Get()
			if res.HasUpdate {
				return fmt.Sprintf("发现新版本 %s", res.LatestVersion)
			}
			return "当前已是最新版本"
		default:
			return fmt.Sprintf("当前版本 %s", version.Full())
		}
	}

	myui.Column().Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Radius(11),
		s.Background(colMetaCardBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Gap(10),
	).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				myui.Text("版本与在线增量更新").Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
				myui.Text(statusText).Style(
					s.FontSize(11.5),
					s.TextColor(func() s.Color {
						if m.updateErrSig.Get() != "" {
							return colAccentRed
						}
						if m.updateInstalledSig.Get() || m.updateAvailableSig.Get() != "" {
							return colAccentGreen
						}
						return colTextMuted
					}),
				)
			})

			myui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
				myui.Show(m.updateInstalledSig, func() {
					myui.Row().Style(
						s.Height(30), s.Padding(0, 12), s.Radius(8), centerBoth,
						s.Cursor(s.CursorPointer),
						s.Background(colAccentGreen), s.Pressed(s.Scale(0.96)), myui.Animate(trTactile),
					).OnClick(func() {
						m.restartForUpdate()
					}).Children(func() {
						myui.Text("立即重启").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(s.Hex("#FFFFFF")))
					})
				})

				canInstall := myui.NewMemo(func() bool {
					return !m.updateInstalledSig.Get() && !m.updateDownloadingSig.Get() &&
						m.updateNativeEnabledSig.Get() && m.updateAvailableSig.Get() != ""
				})
				myui.Show(canInstall, func() {
					myui.Row().Style(
						s.Height(30), s.Padding(0, 12), s.Radius(8), centerBoth,
						s.Cursor(s.CursorPointer),
						s.Background(colPrimaryBtnBg), s.Hover(s.Background(colPrimaryBtnHover)),
						s.Pressed(s.Scale(0.96)), myui.Animate(trTactile),
					).OnClick(func() {
						m.installNativeUpdate()
					}).Children(func() {
						myui.Text("立即增量更新").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
					})
				})

				hasFallbackURL := myui.NewMemo(func() bool {
					res := m.updateResultSig.Get()
					return !m.updateNativeEnabledSig.Get() && res != nil && res.HasUpdate && res.ReleaseURL != ""
				})
				myui.Show(hasFallbackURL, func() {
					myui.Row().Style(
						s.Height(30), s.Padding(0, 12), s.Radius(8), centerBoth,
						s.Cursor(s.CursorPointer),
						s.Background(colPrimaryBtnBg), s.Hover(s.Background(colPrimaryBtnHover)),
						s.Pressed(s.Scale(0.96)), myui.Animate(trTactile),
					).OnClick(func() {
						if res := m.updateResultSig.Peek(); res != nil && res.ReleaseURL != "" {
							url := res.ReleaseURL
							go func() { _ = mygo.Shell.OpenExternal(url) }()
						}
					}).Children(func() {
						myui.Text("前往下载").Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
					})
				})

				myui.Show(func() bool { return !m.updateDownloadingSig.Get() }, func() {
					myui.Row().Style(styleSecondaryBtn, s.Height(30), s.Padding(0, 11), centerBoth, s.Gap(5)).OnClick(func() {
						m.checkUpdate()
					}).Children(func() {
						myui.Icon(icoRefresh).Style(s.Width(13), s.Height(13), s.TextColor(colTextSecondary))
						myui.Text(func() string {
							if m.checkingUpdateSig.Get() {
								return "检查中…"
							}
							return "检查更新"
						}).Style(s.FontSize(12), s.TextColor(colTextPrimary))
					})
				})
			})
		})

		myui.Show(m.updateDownloadingSig, func() {
			myui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				myui.ProgressBar(func() float64 {
					_, _, _, ratio := m.updateProgressState()
					return ratio
				}).Style(s.Width(s.Fill), s.Height(6), s.Radius(99), s.Background(colSubtleBg), s.TextColor(colAccentBlue))
				myui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
					myui.Text(func() string {
						_, detail, _, _ := m.updateProgressState()
						return detail
					}).Style(s.FontSize(11), s.TextColor(colTextMuted))
					myui.Text(func() string {
						_, _, pct, _ := m.updateProgressState()
						return pct
					}).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(colAccentBlue))
				})
			})
		})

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
				s.Width(s.Fill), s.Padding(10, 12), s.Radius(8),
				s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorderSubtle),
			).Children(func() {
				markdown.View(m.activeUpdateNotes, &m.updateMarkdownOpts)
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
