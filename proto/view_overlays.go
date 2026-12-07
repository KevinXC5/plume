package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// styleArcPopover 统一的 Arc UI 轻浮影 Popover 容器样式与弹簧弹出动效
func styleArcPopover(panel ui.Element, width float32) {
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
		ui.Animate(trPopup),
	)
}

func renderPopoverItem(icon *ui.SVG, label, shortcut string, onClick func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Hover(s.Background(colSubtleBg)),
		s.Pressed(s.Scale(0.98)),
		ui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(icon).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colTextSecondary))
			ui.Text(label).Style(s.FontSize(12.5), s.TextColor(colTextPrimary))
		})
		if shortcut != "" {
			ui.Text(shortcut).Style(s.FontSize(11), s.TextColor(colTextMuted))
		}
	})
}

func renderCheckPopoverItem(label string, checked func() bool, onClick func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.Padding(0, 8),
		s.Radius(7),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Hover(s.Background(colSubtleBg)),
		s.Pressed(s.Scale(0.98)),
		ui.Animate(trTactile),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(
			s.FontSize(12.5),
			s.FontWeight(func() s.Weight {
				if checked() {
					return s.Medium
				}
				return s.Regular
			}),
			s.TextColor(colTextPrimary),
		)
		ui.Show(checked, func() {
			ui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentBlue))
		})
	})
}

// renderOverlays 挂载全局弹窗、命令面板与定制 Arc UI 风格 Toast
func renderOverlays(m *MailModel) {
	renderComposeDialog(m)
	renderManageAccountsDialog(m)
	renderChangelogDialog(m)
	renderCommandPalette(m)
	renderArcToastViewport()
}

func renderComposeDialog(m *MailModel) {
	ui.Dialog(m.composeOpen, func(panel ui.Element) {
		panel.Style(
			s.Width(540),
			s.Padding(0),
			s.Radius(14),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colModalShadow}),
			s.Overflow(s.Clip),
			s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(12)),
			s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(8)),
			ui.Animate(trDialog),
		)

		// 标题栏
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(48),
			s.Padding(0, 18),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(icoCompose).Style(s.Width(15), s.Height(15), s.TextColor(colTextPrimary))
				ui.Text("新建邮件").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
			})
			ui.Row().Style(
				s.Width(26),
				s.Height(26),
				s.Radius(7),
				centerBoth,
				s.Hover(s.Background(colSubtleBg)),
				ui.Animate(trTactile),
			).OnClick(func() {
				m.composeOpen.Set(false)
			}).Children(func() {
				ui.Icon(icoClose).Style(s.Width(14), s.Height(14), s.TextColor(colTextMuted))
			})
		})

		// 表单主体
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 18), s.Gap(10)).Children(func() {
			renderComposeFieldRow("收件人", "team@studio.dev", m.composeTo)
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colBorderSubtle))
			renderComposeFieldRow("主题", "输入邮件主题", m.composeSubject)
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colBorderSubtle))

			ui.TextAreaBase(m.composeBody).
				Placeholder("写点什么吧… 按 ⌘+Enter 直接发送").
				OnSubmit(func() {
					m.SendComposedEmail()
				}).
				Style(
					s.Width(s.Fill),
					s.Height(180),
					s.Padding(8, 2),
					s.Background(s.Transparent),
					s.FontSize(13.5),
					s.LineHeight(1.65),
					s.TextColor(colTextPrimary),
				)
		})

		// 底部发送栏
		ui.Row().Style(
			s.Width(s.Fill),
			s.Padding(12, 18),
			s.Background(colMetaCardBg),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colBorderSubtle),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
		).Children(func() {
			ui.Text("发件账号：alex@studio.dev").Style(s.FontSize(12), s.TextColor(colTextMuted))
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Row().Style(styleSecondaryBtn, s.Height(32), s.Padding(0, 14), centerBoth).OnClick(func() {
					m.composeOpen.Set(false)
				}).Children(func() {
					ui.Text("取消").Style(s.FontSize(12.5), s.TextColor(colTextSecondary))
				})
				ui.Row().Style(
					s.Height(32),
					s.Padding(0, 16),
					s.Radius(8),
					s.Gap(6),
					centerBoth,
					s.Background(colPrimaryBtnBg),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: colPrimaryBtnInner, Inset: true},
						s.BoxShadow{X: 0, Y: 2, Blur: 5, Color: colPrimaryBtnShadow},
					),
					s.Hover(s.Background(colPrimaryBtnHover)),
					s.Pressed(s.Scale(0.96)),
					ui.Animate(trTactile),
				).OnClick(func() {
					m.SendComposedEmail()
				}).Children(func() {
					ui.Icon(icoSend).Style(s.Width(13), s.Height(13), s.TextColor(colPrimaryBtnFg))
					ui.Text("发送邮件").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
				})
			})
		})
	})
}

func renderComposeFieldRow(label, placeholder string, sig *ui.Signal[string]) {
	ui.Row().Style(s.Width(s.Fill), s.Height(30), s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Text(label).Style(s.Width(48), s.FontSize(12.5), s.TextColor(colTextMuted))
		ui.TextInputBase(sig).
			Placeholder(placeholder).
			Style(
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(13),
				s.TextColor(colTextPrimary),
				s.Background(s.Transparent),
			)
	})
}

func renderManageAccountsDialog(m *MailModel) {
	ui.Dialog(m.manageAccountsOpen, func(panel ui.Element) {
		panel.Style(
			s.Width(420),
			s.Padding(18),
			s.Radius(14),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colModalShadow}),
			s.Gap(12),
			s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(10)),
			s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(6)),
			ui.Animate(trDialog),
		)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("已连接邮箱账号").Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(colTextPrimary))
			ui.Row().Style(s.Width(24), s.Height(24), s.Radius(6), centerBoth, s.Hover(s.Background(colSubtleBg))).OnClick(func() {
				m.manageAccountsOpen.Set(false)
			}).Children(func() {
				ui.Icon(icoClose).Style(s.Width(13), s.Height(13), s.TextColor(colTextMuted))
			})
		})

		accounts := []struct {
			name, addr, status string
			dot                s.Color
		}{
			{"工作邮箱", "alex@company.example", "IMAP IDLE 实时同步", s.Hex("#2563EB")},
			{"个人 163", "alex_mail@163.example", "IMAP 已连接", s.Hex("#DC2626")},
			{"iCloud", "alex@icloud.example", "推送已开启", s.Hex("#0284C7")},
			{"Studio 自定义域", "alex@studio.dev", "默认发件账号", s.Hex("#6366F1")},
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for _, ac := range accounts {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(10, 12),
					s.Radius(10),
					s.Background(colMetaCardBg),
					s.BorderWidth(1),
					s.BorderColor(colBorderSubtle),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
						ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(ac.dot))
						ui.Column().Style(s.Gap(1)).Children(func() {
							ui.Text(ac.name).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
							ui.Text(ac.addr).Style(s.FontSize(11.5), s.TextColor(colTextMuted))
						})
					})
					ui.Text(ac.status).Style(s.FontSize(11), s.TextColor(colAccentGreen))
				})
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(4, 0, 0, 0)).Children(func() {
			ui.Row().Style(styleSecondaryBtn, s.Height(30), s.Padding(0, 14), centerBoth).OnClick(func() {
				m.manageAccountsOpen.Set(false)
			}).Children(func() {
				ui.Text("完成").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colTextPrimary))
			})
		})
	})
}

func renderChangelogDialog(m *MailModel) {
	ui.Dialog(m.changelogOpen, func(panel ui.Element) {
		panel.Style(
			s.Width(480),
			s.Padding(20),
			s.Radius(14),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colModalShadow}),
			s.Gap(14),
			s.Enter(s.Opacity(0), s.Scale(0.96), s.Y(10)),
			s.Exit(s.Opacity(0), s.Scale(0.97), s.Y(6)),
			ui.Animate(trDialog),
		)

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text("Craft 3.0 完整更新日志").Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(colTextPrimary))
			ui.Row().Style(s.Width(24), s.Height(24), s.Radius(6), centerBoth, s.Hover(s.Background(colSubtleBg))).OnClick(func() {
				m.changelogOpen.Set(false)
			}).Children(func() {
				ui.Icon(icoClose).Style(s.Width(13), s.Height(13), s.TextColor(colTextMuted))
			})
		})

		notes := []string{
			"• 全新「合集视图」：支持将文档卡片按表格、看板与画廊三种视图一键切换。",
			"• 跨区块实时协作引擎：毫秒级增量同步，多人同时编辑零冲突。",
			"• 页面收藏夹与样式主题：支持自定义圆角、字距与浅/深色自动跟随。",
			"• 原生桌面性能提升：超大文档冷打开速度提升 2.3×，滚动稳定 120fps。",
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			for _, n := range notes {
				ui.Text(n).Style(s.FontSize(13), s.LineHeight(1.65), s.TextColor(colTextPrimary))
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			ui.Row().Style(
				s.Height(32),
				s.Padding(0, 16),
				s.Radius(8),
				centerBoth,
				s.Background(colPrimaryBtnBg),
				s.Hover(s.Background(colPrimaryBtnHover)),
				s.Pressed(s.Scale(0.96)),
				ui.Animate(trTactile),
			).OnClick(func() {
				m.changelogOpen.Set(false)
			}).Children(func() {
				ui.Text("知道了").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(colPrimaryBtnFg))
			})
		})
	})
}

func renderCommandPalette(m *MailModel) {
	items := ui.NewMemoFunc(func() []command.Item {
		out := []command.Item{
			{ID: "act:compose", Title: "新建邮件", Detail: "打开写邮件弹窗", Keywords: "compose write mail 新建 写信", Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyN}},
			{ID: "act:ai", Title: "切换 AI 智能摘要", Detail: "展开或收起当前邮件的 AI 摘要卡片", Keywords: "ai summary 摘要"},
			{ID: "act:theme", Title: "切换浅色 / 深色外观", Detail: "零重建即时切换 Arc UI 深浅色主题", Keywords: "theme dark light 主题 深色 浅色", Shortcut: command.Shortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeyD}},
			{ID: "act:refresh", Title: "立即刷新所有邮箱", Detail: "同步最新未读与文件夹状态", Keywords: "refresh sync 刷新"},
			{ID: "act:reply", Title: "快捷回复当前邮件", Detail: "在阅读区底部滑出快捷回复框", Keywords: "reply 回复"},
			{ID: "act:star", Title: "标星 / 取消标星当前邮件", Detail: "同步更新左侧红旗邮件计数", Keywords: "star flag 标星 红旗"},
			{ID: "act:reset", Title: "重置全部筛选条件", Detail: "回到所有收件箱并清除搜索关键字", Keywords: "reset filter 重置 筛选"},
			{ID: "folder:all-inbox", Title: "前往 · 所有收件箱", Detail: "快捷视图", Keywords: "inbox 收件箱"},
			{ID: "folder:all-unread", Title: "前往 · 所有未读", Detail: "快捷视图", Keywords: "unread 未读"},
			{ID: "folder:flagged", Title: "前往 · 红旗邮件", Detail: "快捷视图", Keywords: "flag 红旗 标星"},
		}
		for _, e := range m.emails.Get() {
			if e.Deleted {
				continue
			}
			out = append(out, command.Item{
				ID:       "mail:" + e.ID,
				Title:    e.Sender + " · " + e.Subject,
				Detail:   e.AccountLabel + " · " + e.TimeShort,
				Keywords: e.Sender + " " + e.Subject + " " + e.AccountLabel,
			})
		}
		return out
	}, nil)

	command.Palette(m.palette, items, func(id string) {
		switch {
		case id == "act:compose":
			m.OpenCompose("", "", "")
		case id == "act:ai":
			m.aiSummaryOpen.Set(!m.aiSummaryOpen.Peek())
		case id == "act:theme":
			m.darkMode.Set(!m.darkMode.Peek())
		case id == "act:refresh":
			m.RefreshInbox()
		case id == "act:reply":
			m.OpenQuickReply("回复", "")
		case id == "act:star":
			if cur := m.selectedEmail.Peek(); cur != nil {
				m.ToggleStar(cur.ID)
			}
		case id == "act:reset":
			m.ResetFilters()
		case strings.HasPrefix(id, "folder:"):
			m.SelectFolder(FolderID(strings.TrimPrefix(id, "folder:")))
		case strings.HasPrefix(id, "mail:"):
			mailID := strings.TrimPrefix(id, "mail:")
			m.activeFolder.Set(FolderAllInbox)
			m.activeAccount.Set(AccountAll)
			m.SelectEmail(mailID)
		}
	})
}

// renderArcToastViewport 定制 Arc UI 风格底部胶囊通知（支持撤销按钮与弹簧进出）
func renderArcToastViewport() {
	ui.ToastViewportBase(func(v ui.Element) {
		v.Style(
			s.Position(s.Absolute),
			s.Bottom(20),
			s.Right(24),
			s.Gap(8),
			s.Align(s.End),
		)
	}, func(t ui.ToastParts) {
		t.Root.Style(
			s.Padding(9, 14),
			s.Radius(11),
			s.Background(colToastBg),
			s.BorderWidth(1),
			s.BorderColor(colToastBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 10, Blur: 28, Color: colToastShadow}),
			s.Enter(s.Opacity(0), s.Y(14), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.96)),
			ui.Animate(trPopup),
		)
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Icon(icoCheck).Style(s.Width(13.5), s.Height(13.5), s.TextColor(colAccentGreen))
			ui.Text(t.Title).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(s.Hex("#FFFFFF")))
			if t.Action != "" {
				t.ActionButton().Style(
					s.Padding(3, 9),
					s.Radius(6),
					s.Background(s.RGBA(255, 255, 255, 0.14)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.22))),
					s.Pressed(s.Scale(0.95)),
					ui.Animate(trTactile),
				).Children(func() {
					ui.Text(t.Action).Style(s.FontSize(11.5), s.FontWeight(s.Medium), s.TextColor(s.Hex("#FFFFFF")))
				})
			}
		})
	})
}
