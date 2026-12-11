package ui

import (
	"strings"

	"github.com/egoist/mygo"

	"github.com/KevinXC5/plume/internal/store"
	"github.com/KevinXC5/plume/internal/version"
)

// 系统菜单栏、Dock 菜单与托盘菜单项的稳定 ID，便于状态联动与自动化测试定位。
const (
	menuIDAppAbout       = "plume-app-about"
	menuIDAppCheckUpdate = "plume-app-check-update"
	menuIDAppSettings    = "plume-app-settings"
	menuIDAppAccounts    = "plume-app-accounts"
	menuIDAppAISettings  = "plume-app-ai-settings"

	menuIDFileCompose    = "plume-file-compose"
	menuIDFileSync       = "plume-file-sync"
	menuIDFileMarkAll    = "plume-file-mark-all-read"
	menuIDFileAddAccount = "plume-file-add-account"
	menuIDFileStorage    = "plume-file-storage"

	menuIDMailReply      = "plume-mail-reply"
	menuIDMailReplyAll   = "plume-mail-reply-all"
	menuIDMailForward    = "plume-mail-forward"
	menuIDMailToggleStar = "plume-mail-toggle-star"
	menuIDMailToggleRead = "plume-mail-toggle-read"
	menuIDMailArchive    = "plume-mail-archive"
	menuIDMailDelete     = "plume-mail-delete"
	menuIDMailAISummary  = "plume-mail-ai-summary"

	menuIDViewPalette        = "plume-view-palette"
	menuIDViewGoInbox        = "plume-view-go-inbox"
	menuIDViewGoUnread       = "plume-view-go-unread"
	menuIDViewGoFlagged      = "plume-view-go-flagged"
	menuIDViewGoSent         = "plume-view-go-sent"
	menuIDViewGoDrafts       = "plume-view-go-drafts"
	menuIDViewGoArchive      = "plume-view-go-archive"
	menuIDViewGoTrash        = "plume-view-go-trash"
	menuIDViewThemeSystem    = "plume-view-theme-system"
	menuIDViewThemeLight     = "plume-view-theme-light"
	menuIDViewThemeDark      = "plume-view-theme-dark"
	menuIDViewStyleSmartisan = "view.style.smartisan"
	menuIDViewStyleClassic   = "view.style.classic"
	menuIDViewToggleTheme    = "plume-view-toggle-theme"
	menuIDViewResetFilters   = "plume-view-reset-filters"

	menuIDWindowShowMain = "plume-window-show-main"

	menuIDHelpLogDir      = "plume-help-log-dir"
	menuIDHelpDiagnostics = "plume-help-diagnostics"
	menuIDHelpGitHub      = "plume-help-github"
	menuIDHelpIssues      = "plume-help-issues"
)

// appMenuController 统一管理系统菜单栏与 macOS Dock 右键菜单，并按需同步动态勾选态与更新徽标。
type appMenuController struct {
	model        *MailModel
	showWindowFn func()
	openURLFn    func(rawURL string)

	appMenu  *mygo.Menu
	dockMenu *mygo.Menu
}

// newAppMenuController 创建菜单控制器并构建全套系统菜单模板。
func newAppMenuController(model *MailModel, showWindowFn func()) *appMenuController {
	if showWindowFn == nil {
		showWindowFn = func() {}
	}
	c := &appMenuController{
		model:        model,
		showWindowFn: showWindowFn,
		openURLFn: func(rawURL string) {
			go func() { _ = mygo.Shell.OpenExternal(rawURL) }()
		},
	}
	c.appMenu = c.buildAppMenu()
	c.dockMenu = c.buildDockMenu()
	c.Sync()
	return c
}

func (c *appMenuController) AppMenu() *mygo.Menu  { return c.appMenu }
func (c *appMenuController) DockMenu() *mygo.Menu { return c.dockMenu }

// runUIAction 先把后台常驻的主窗口唤起到前台，再经 model.dispatch 在信号批处理上下文中执行界面操作。
func (c *appMenuController) runUIAction(revealWindow bool, fn func()) {
	if revealWindow && c.showWindowFn != nil {
		c.showWindowFn()
	}
	if c.model == nil || fn == nil {
		return
	}
	c.model.dispatch(fn)
}

func (c *appMenuController) buildAppMenu() *mygo.Menu {
	repoURL := "https://github.com/" + strings.Trim(strings.TrimSpace(version.GithubRepo), "/")
	issuesURL := repoURL + "/issues"

	return mygo.NewMenu([]*mygo.MenuItem{
		// 1. Plume 应用菜单（左上角 Apple 图标旁）
		{
			Label: "Plume",
			Submenu: []*mygo.MenuItem{
				{
					ID:    menuIDAppAbout,
					Label: "关于 Plume",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenSettingsTab("about") })
					},
				},
				{
					ID:    menuIDAppCheckUpdate,
					Label: "检查更新…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenCheckForUpdates() })
					},
				},
				mygo.Separator(),
				{
					ID:          menuIDAppSettings,
					Label:       "系统设置…",
					Accelerator: "CmdOrCtrl+,",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenSettingsTab("") })
					},
				},
				{
					ID:    menuIDAppAccounts,
					Label: "管理邮箱账号…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenManageAccounts() })
					},
				},
				{
					ID:    menuIDAppAISettings,
					Label: "AI 助手设置…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenAISettings() })
					},
				},
				mygo.Separator(),
				// 传入空非 nil 子菜单，使 macOS 将其注册为标准系统「服务」子菜单。
				{Role: mygo.RoleServices, Label: "服务", Submenu: []*mygo.MenuItem{}},
				mygo.Separator(),
				{Role: mygo.RoleHide, Label: "隐藏 Plume"},
				{Role: mygo.RoleHideOthers, Label: "隐藏其他"},
				{Role: mygo.RoleUnhide, Label: "全部显示"},
				mygo.Separator(),
				{Role: mygo.RoleQuit, Label: "退出 Plume"},
			},
		},

		// 2. 文件菜单（高频写信、同步、账号与清理）
		{
			Label: "文件",
			Submenu: []*mygo.MenuItem{
				{
					ID:          menuIDFileCompose,
					Label:       "写新邮件",
					Accelerator: "CmdOrCtrl+N",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenCompose("", "", "") })
					},
				},
				mygo.Separator(),
				{
					ID:          menuIDFileSync,
					Label:       "立即同步所有邮箱",
					Accelerator: "CmdOrCtrl+R",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.RefreshInbox() })
					},
				},
				{
					ID:    menuIDFileMarkAll,
					Label: "全部设为已读",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.MarkAllCurrentRead() })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDFileAddAccount,
					Label: "添加邮箱账号…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenAddAccount() })
					},
				},
				{
					ID:    menuIDFileStorage,
					Label: "存储与清理…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenSettingsTab("storage") })
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleClose, Label: "关闭窗口"},
			},
		},

		// 3. 编辑菜单（完整保留原生编辑角色，保证输入框与正文复制粘贴/撤销重做正常生效）
		{
			Label: "编辑",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleUndo, Label: "撤销"},
				{Role: mygo.RoleRedo, Label: "重做"},
				mygo.Separator(),
				{Role: mygo.RoleCut, Label: "剪切"},
				{Role: mygo.RoleCopy, Label: "复制"},
				{Role: mygo.RolePaste, Label: "粘贴"},
				{Role: mygo.RolePasteAndMatchStyle, Label: "粘贴并匹配样式"},
				{Role: mygo.RoleDelete, Label: "删除"},
				{Role: mygo.RoleSelectAll, Label: "全选"},
			},
		},

		// 4. 邮件菜单（当前选中邮件常用操作与 AI 摘要）
		{
			Label: "邮件",
			Submenu: []*mygo.MenuItem{
				{
					ID:    menuIDMailReply,
					Label: "回复",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenReplyCompose("回复", "") })
					},
				},
				{
					ID:    menuIDMailReplyAll,
					Label: "回复全部",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenReplyCompose("回复全部", "") })
					},
				},
				{
					ID:    menuIDMailForward,
					Label: "转发",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.OpenReplyCompose("转发", "") })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDMailToggleStar,
					Label: "切换红旗标星",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.ToggleSelectedStar() })
					},
				},
				{
					ID:    menuIDMailToggleRead,
					Label: "标记为已读 / 未读",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.ToggleSelectedRead() })
					},
				},
				{
					ID:    menuIDMailArchive,
					Label: "归档邮件",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.ArchiveSelected() })
					},
				},
				{
					ID:    menuIDMailDelete,
					Label: "移到已删除",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.DeleteSelected() })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDMailAISummary,
					Label: "AI 邮件摘要",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.ToggleAISummary() })
					},
				},
			},
		},

		// 5. 显示菜单（命令面板、快捷视图直达、外观模式与全屏）
		{
			Label: "显示",
			Submenu: []*mygo.MenuItem{
				{
					ID:          menuIDViewPalette,
					Label:       "命令面板…",
					Accelerator: "CmdOrCtrl+K",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() {
							c.model.palette.Open.Set(!c.model.palette.Open.Peek())
						})
					},
				},
				mygo.Separator(),
				{
					Label: "前往",
					Submenu: []*mygo.MenuItem{
						{
							ID:    menuIDViewGoInbox,
							Label: "所有收件箱",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewAllInbox) })
							},
						},
						{
							ID:    menuIDViewGoUnread,
							Label: "所有未读",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewAllUnread) })
							},
						},
						{
							ID:    menuIDViewGoFlagged,
							Label: "红旗邮件",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewFlagged) })
							},
						},
						{
							ID:    menuIDViewGoSent,
							Label: "已发送",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewSent) })
							},
						},
						{
							ID:    menuIDViewGoDrafts,
							Label: "草稿箱",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewDrafts) })
							},
						},
						{
							ID:    menuIDViewGoArchive,
							Label: "归档",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewArchive) })
							},
						},
						{
							ID:    menuIDViewGoTrash,
							Label: "已删除",
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(true, func() { c.model.SelectQuickView(ViewTrash) })
							},
						},
					},
				},
				mygo.Separator(),
				{
					Label: "外观模式",
					Submenu: []*mygo.MenuItem{
						{
							ID:    menuIDViewThemeSystem,
							Label: "跟随系统",
							Type:  mygo.MenuItemRadio,
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(false, func() { c.model.SetThemeMode("system") })
							},
						},
						{
							ID:    menuIDViewThemeLight,
							Label: "浅色模式",
							Type:  mygo.MenuItemRadio,
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(false, func() { c.model.SetThemeMode("light") })
							},
						},
						{
							ID:    menuIDViewThemeDark,
							Label: "深色模式",
							Type:  mygo.MenuItemRadio,
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(false, func() { c.model.SetThemeMode("dark") })
							},
						},
					},
				},
				{
					Label: "界面风格",
					Submenu: []*mygo.MenuItem{
						{
							ID:    menuIDViewStyleSmartisan,
							Label: "锤子 OS 拟物",
							Type:  mygo.MenuItemRadio,
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(false, func() { c.model.SetUIStyle(store.UIStyleSmartisan) })
							},
						},
						{
							ID:    menuIDViewStyleClassic,
							Label: "经典简约",
							Type:  mygo.MenuItemRadio,
							Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
								c.runUIAction(false, func() { c.model.SetUIStyle(store.UIStyleClassic) })
							},
						},
					},
				},
				{
					ID:          menuIDViewToggleTheme,
					Label:       "切换深浅外观",
					Accelerator: "Shift+CmdOrCtrl+D",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(false, func() { c.model.ToggleDarkMode() })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDViewResetFilters,
					Label: "重置筛选条件",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(true, func() { c.model.ResetFilters() })
					},
				},
				{Role: mygo.RoleToggleFullScreen, Label: "进入 / 退出全屏"},
			},
		},

		// 6. 窗口菜单（macOS 自动在末尾列出所有打开的窗口）
		{
			Role:  mygo.RoleWindow,
			Label: "窗口",
			Submenu: []*mygo.MenuItem{
				{
					ID:    menuIDWindowShowMain,
					Label: "显示主窗口",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.showWindowFn()
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleMinimize, Label: "最小化"},
				{Role: mygo.RoleZoom, Label: "缩放"},
				mygo.Separator(),
				{Role: mygo.RoleFront, Label: "前置全部窗口"},
			},
		},

		// 7. 帮助菜单（macOS 自动在顶部附加系统菜单搜索框）
		{
			Role:  mygo.RoleHelp,
			Label: "帮助",
			Submenu: []*mygo.MenuItem{
				{
					ID:    menuIDHelpLogDir,
					Label: "打开日志目录",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(false, func() { c.model.OpenLogDir() })
					},
				},
				{
					ID:    menuIDHelpDiagnostics,
					Label: "复制诊断信息",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.runUIAction(false, func() { c.model.CopyDiagnosticsInfo() })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDHelpGitHub,
					Label: "访问 GitHub 仓库",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.openURLFn(repoURL)
					},
				},
				{
					ID:    menuIDHelpIssues,
					Label: "反馈问题",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						c.openURLFn(issuesURL)
					},
				},
			},
		},
	})
}

func (c *appMenuController) buildDockMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "显示 Plume",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.showWindowFn()
			},
		},
		{
			Label: "写新邮件",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.runUIAction(true, func() { c.model.OpenCompose("", "", "") })
			},
		},
		{
			Label: "立即同步所有邮箱",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.runUIAction(false, func() { c.model.RefreshInbox() })
			},
		},
		mygo.Separator(),
		{
			Label: "系统设置…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.runUIAction(true, func() { c.model.OpenSettingsTab("") })
			},
		},
		{
			Label: "检查更新…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				c.runUIAction(true, func() { c.model.OpenCheckForUpdates() })
			},
		},
	})
}

// Sync 将当前外观模式与在线更新状态同步至原生菜单项（零轮询，仅在状态变化时按需调用）。
func (c *appMenuController) Sync() {
	if c == nil || c.model == nil {
		return
	}
	if c.appMenu != nil {
		mode := c.model.themeMode.Peek()
		switch mode {
		case "light":
			if it := c.appMenu.ItemByID(menuIDViewThemeLight); it != nil {
				it.SetChecked(true)
			}
		case "dark":
			if it := c.appMenu.ItemByID(menuIDViewThemeDark); it != nil {
				it.SetChecked(true)
			}
		default:
			if it := c.appMenu.ItemByID(menuIDViewThemeSystem); it != nil {
				it.SetChecked(true)
			}
		}

		style := store.NormalizeUIStyle(c.model.uiStyle.Peek())
		switch style {
		case store.UIStyleClassic:
			if it := c.appMenu.ItemByID(menuIDViewStyleClassic); it != nil {
				it.SetChecked(true)
			}
		default:
			if it := c.appMenu.ItemByID(menuIDViewStyleSmartisan); it != nil {
				it.SetChecked(true)
			}
		}

		badge := c.updateMenuBadge()
		if it := c.appMenu.ItemByID(menuIDAppCheckUpdate); it != nil {
			it.SetBadge(badge)
		}
	}
}

func (c *appMenuController) updateMenuBadge() string {
	if c.model == nil {
		return ""
	}
	if c.model.updateInstalledSig.Peek() {
		if c.model.updateAutoRestartState.Peek() == autoRestartStateScheduled {
			return "即将重启"
		}
		return "待重启"
	}
	if c.model.updateDownloadingSig.Peek() {
		return "下载中"
	}
	if strings.TrimSpace(c.model.updateAvailableSig.Peek()) != "" {
		return "有新版本"
	}
	if res := c.model.updateResultSig.Peek(); res != nil && res.HasUpdate {
		return "有新版本"
	}
	return ""
}
