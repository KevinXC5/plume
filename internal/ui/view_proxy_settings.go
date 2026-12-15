package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/netcfg"
)

// renderSettingsProxySection 在「设置 → 通用与外观」中渲染软件内独立网络代理配置卡片。
// 同时适配 Classic 与 Smartisan 双风格以及浅色/深色双主题。
func renderSettingsProxySection(m *MailModel) {
	ps := m.ensureProxyState()
	smartisan := isSmartisanUI()

	isCustom := myui.NewMemo(func() bool {
		return ps.mode.Get() == netcfg.ModeCustom
	})
	hasErr := myui.NewMemo(func() bool {
		return strings.TrimSpace(ps.testErr.Get()) != ""
	})
	hasMsg := myui.NewMemo(func() bool {
		return strings.TrimSpace(ps.testMsg.Get()) != ""
	})

	inputBoxAttr := func() s.Attr {
		if smartisan {
			return s.Of(
				s.Width(s.Fill), s.Height(36), s.Padding(0, 10),
				smInputAttr(true, 8),
				s.FontSize(13), s.TextColor(smText),
			)
		}
		return s.Of(
			s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Radius(8),
			s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
			s.FontSize(13), s.TextColor(colTextPrimary),
		)
	}

	renderSettingsCard(func() {
		// 1. 代理模式选择行
		renderSettingsRow("网络代理", "为 Gmail、海外 AI 接口与更新检查配置独立代理，无需开启系统全局代理", func() {
			renderSettingsSegmentTrack(func() {
				renderSettingsSegmentOption("跟随系统", func() bool { return ps.mode.Get() == netcfg.ModeSystem }, func() {
					m.SetProxyMode(netcfg.ModeSystem)
				})
				renderSettingsSegmentOption("自定义", func() bool { return ps.mode.Get() == netcfg.ModeCustom }, func() {
					m.SetProxyMode(netcfg.ModeCustom)
				})
				renderSettingsSegmentOption("强制直连", func() bool { return ps.mode.Get() == netcfg.ModeDirect }, func() {
					m.SetProxyMode(netcfg.ModeDirect)
				})
			})
		})

		// 2. 自定义模式展开配置表单；非自定义模式展示当前模式说明与一键连通性测试
		myui.Show(isCustom, func() {
			renderSettingsDivider()
			myui.Column().Style(s.Width(s.Fill), s.Padding(14, 0, 14, 0), s.Gap(13)).Children(func() {
				// 协议 + 服务器地址与端口（顶部标题水平齐平，控件 36px 垂直居中对齐）
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).Children(func() {
					myui.Column().Style(s.NoShrink(true), s.Gap(5)).Children(func() {
						myui.Text("代理协议").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
						myui.Row().Style(s.Height(36), s.Align(s.Center)).Children(func() {
							renderSettingsSegmentTrack(func() {
								renderSettingsSegmentOption("HTTP", func() bool { return ps.scheme.Get() != netcfg.SchemeSOCKS5 }, func() {
									m.SetProxyScheme(netcfg.SchemeHTTP)
								})
								renderSettingsSegmentOption("SOCKS5", func() bool { return ps.scheme.Get() == netcfg.SchemeSOCKS5 }, func() {
									m.SetProxyScheme(netcfg.SchemeSOCKS5)
								})
							})
						})
					})

					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						myui.Text("代理服务器地址与端口").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
						myui.TextInputBase(ps.address).
							Placeholder(func() string {
								if ps.scheme.Get() == netcfg.SchemeSOCKS5 {
									return "例如 127.0.0.1:7891 或 socks5://127.0.0.1:1080"
								}
								return "例如 127.0.0.1:7890 或 http://127.0.0.1:7890"
							}).
							Style(inputBoxAttr())
					})
				})

				// 可选用户名与密码（两列并排，密码支持掩码切换并加密保存于 vault.enc）
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).Children(func() {
					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						myui.Text("用户名（可选）").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
						myui.TextInputBase(ps.username).
							Placeholder("无认证可留空").
							Style(inputBoxAttr())
					})

					myui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
						myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							myui.Text("密码（可选）").Style(s.FontSize(12), s.TextColor(uiTextSecondaryCol()))
							myui.Show(ps.passwordConfigured, func() {
								myui.Row().Style(
									s.Padding(0, 4), s.Radius(4), s.Cursor(s.CursorPointer),
									s.Hover(s.Background(uiRowHoverBg())),
								).OnClick(func() {
									m.ClearProxyPassword()
								}).Children(func() {
									myui.Text("清除已存密码").Style(s.FontSize(11), s.TextColor(colAccentRed))
								})
							})
						})

						var pwdWrapSt s.Attr
						if smartisan {
							pwdWrapSt = s.Of(
								s.Width(s.Fill), s.Height(36), s.Padding(0, 5, 0, 10),
								smInputAttr(true, 8),
								s.Align(s.Center), s.Gap(6),
							)
						} else {
							pwdWrapSt = s.Of(
								s.Width(s.Fill), s.Height(36), s.Padding(0, 5, 0, 10), s.Radius(8),
								s.Background(colCardBg), s.BorderWidth(1), s.BorderColor(colBorder),
								s.Align(s.Center), s.Gap(6),
							)
						}

						myui.Row().Style(pwdWrapSt).Children(func() {
							myui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center)).Children(func() {
								myui.DynamicOn(ps.showPassword.Get, func(show bool) {
									myui.TextInputBase(ps.password).
										Password(!show).
										Placeholder(func() string {
											if ps.passwordConfigured.Get() {
												return "已加密保存，留空保持不变"
											}
											return "无认证可留空"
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
										if ps.showPassword.Get() {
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
								if ps.showPassword.Get() {
									return "隐藏密码"
								}
								return "显示密码"
							}).OnClick(func() {
								m.ToggleProxyShowPassword()
							}).Children(func() {
								myui.DynamicOn(ps.showPassword.Get, func(show bool) {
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
				})

				renderSettingsDivider()

				// 国内邮箱直连优先开关
				renderSettingsRow("国内邮箱直连优先", "QQ、163、阿里云等国内邮箱优先直连，关闭后全部邮箱流量均走自定义代理", func() {
					renderSettingsToggle(ps.bypassDomestic, func(v bool) {
						m.SetProxyBypassDomestic(v)
					})
				})

				// 状态反馈条
				renderProxyFeedbackBanners(ps, hasErr, hasMsg)

				// 底部操作栏：测试代理连接 + 保存配置
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
					myui.Text("密码将通过 AES-256-GCM 加密保存在本地保险箱，不写入明文配置。").Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.TextColor(uiTextMutedCol()),
					)
					myui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(10)).Children(func() {
						renderArcActionButton(ArcActionButtonSpec{
							State:        ps.testState,
							Variant:      ArcBtnSecondary,
							Height:       34,
							PaddingX:     14,
							FontSize:     12.5,
							IconSize:     13,
							IdleLabel:    "测试代理连接",
							PendingLabel: "探测中…",
							SuccessLabel: "连接正常",
							ErrorLabel:   "连接失败",
							OnClick: func() {
								m.TestProxyConnection()
							},
						})
						renderArcActionButton(ArcActionButtonSpec{
							State:        ps.saveState,
							Variant:      ArcBtnPrimary,
							Height:       34,
							PaddingX:     16,
							FontSize:     12.5,
							IconSize:     13,
							IdleLabel:    "保存配置",
							PendingLabel: "保存中…",
							SuccessLabel: "已保存",
							ErrorLabel:   "保存失败",
							OnClick: func() {
								m.SaveProxyConfig()
							},
						})
					})
				})
			})
		}, func() {
			renderSettingsDivider()
			myui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 13, 0), s.Gap(10)).Children(func() {
				myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12)).Children(func() {
					myui.Text(func() string {
						if ps.mode.Get() == netcfg.ModeDirect {
							return "已忽略系统代理与环境变量，所有邮件、远端 AI 与更新请求均直接连接。"
						}
						return "自动读取系统代理设置与环境变量（ALL_PROXY / HTTPS_PROXY），国内邮箱默认直连优先。"
					}).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(uiTextMutedCol()))

					renderArcActionButton(ArcActionButtonSpec{
						State:        ps.testState,
						Variant:      ArcBtnSecondary,
						Height:       30,
						PaddingX:     12,
						FontSize:     12,
						IconSize:     12.5,
						IdleLabel:    "测试代理连接",
						PendingLabel: "探测中…",
						SuccessLabel: "连接正常",
						ErrorLabel:   "连接失败",
						OnClick: func() {
							m.TestProxyConnection()
						},
					})
				})
				renderProxyFeedbackBanners(ps, hasErr, hasMsg)
			})
		})
	})
}

func renderProxyFeedbackBanners(ps *proxySettingsState, hasErr, hasMsg *myui.Memo[bool]) {
	myui.Show(hasErr, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.Radius(8),
			s.Background(colDangerSoft), s.BorderWidth(1), s.BorderColor(uiBorderCol()),
		).Children(func() {
			myui.Text(ps.testErr).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(colAccentRed))
		})
	})
	myui.Show(hasMsg, func() {
		myui.Row().Style(
			s.Width(s.Fill), s.Padding(9, 12), s.Radius(10), s.Align(s.Center), s.Gap(6),
			s.Background(colArcSuccessBg), s.BorderWidth(1), s.BorderColor(colArcSuccessBorder),
			s.Enter(s.Opacity(0), s.Y(-4)),
			s.Exit(s.Opacity(0), s.Y(-4)),
			myui.Animate(trExpandPanel),
		).Children(func() {
			myui.Icon(icoCheck).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(colArcSuccessIcon))
			myui.Text(ps.testMsg).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(colArcSuccessFg))
		})
	})
}
