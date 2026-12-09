package ui

import (
	"context"
	"log"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/applog"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
	"github.com/KevinXC5/plume/internal/version"
)

const (
	mailWebViewScheme  = "plume-mail"
	mailWebViewBaseURL = "plume-mail://localhost/"
	emptyMailHTML      = "<!doctype html><html><body style=\"margin:0;background:transparent;\"></body></html>"
)

// newInlineImageHandler 为原生 WebView 提供同源自定义协议流式图片服务（/inline-img/<sha256>），
// 直接从 256 桶原始二进制文件按块流式输出，彻底消除 Base64 膨胀与主线程拷贝卡顿。
func newInlineImageHandler(engine *mail.Engine) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if engine == nil || !strings.HasPrefix(r.URL.Path, mail.InlineImageURLPathPrefix) {
			http.NotFound(w, r)
			return
		}
		hash := strings.TrimPrefix(r.URL.Path, mail.InlineImageURLPathPrefix)
		if idx := strings.IndexByte(hash, '/'); idx >= 0 {
			hash = hash[:idx]
		}
		filePath, contentType, ok := engine.ResolveInlineImage(hash)
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(filePath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || fi.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, hash, fi.ModTime(), f)
	})
}

// RunOptions 配置 Plume 桌面客户端启动参数。
type RunOptions struct {
	DataDir   string
	ForceDark bool
	ForceDemo bool
}

// Run 启动 Plume 原生桌面客户端（纯 Go 零 CGO，macOS Metal / Windows D3D11）。
func Run(opts RunOptions) error {
	defer applog.RecoverAndLog("plume-main")

	st, err := store.New(opts.DataDir)
	if err != nil {
		return err
	}
	if _, lerr := applog.Init(applog.Options{
		FilePath:     st.LogPath(),
		MirrorStderr: true,
	}); lerr != nil {
		log.Printf("[plume] 初始化滚动日志失败，继续使用 stderr: %v", lerr)
	}
	defer applog.Close()

	// 严禁覆盖 mygo build 通过 -ldflags 注入的 mygo.App.Version()，仅在未注入时兜底回退。
	if v := strings.TrimSpace(mygo.App.Version()); v == "" || v == "0.0.0" {
		mygo.App.SetVersion(version.Version)
	}
	mygo.App.SetName("Plume")
	mygo.App.SetLocale("zh-Hans")

	// 单实例保护：窗口隐藏后台常驻期间再次点击桌面图标时，直接唤起已有窗口而不是重复启动进程。
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}

	engine, err := mail.NewEngine(st)
	if err != nil {
		return err
	}
	// 在创建任何窗口与 WebView 前注册内嵌图片自定义协议，确保 macOS WKWebView 与 Windows WebView2 均支持流式直出大图。
	if perr := mygo.Protocol.Handle(mailWebViewScheme, newInlineImageHandler(engine)); perr != nil {
		log.Printf("[ui] 注册内嵌图片自定义协议失败: %v", perr)
	}
	model := NewMailModel(engine, opts.ForceDemo)
	if opts.ForceDark {
		model.themeMode.Set("dark")
		model.darkMode.Set(true)
	}

	applyThemeMode := func(mode string) {
		switch mode {
		case "dark":
			mygo.Theme.SetSource(mygo.ThemeDark)
			model.darkMode.Set(true)
			applyPlatformAppIcon(true)
		case "light":
			mygo.Theme.SetSource(mygo.ThemeLight)
			model.darkMode.Set(false)
			applyPlatformAppIcon(false)
		default:
			mygo.Theme.SetSource(mygo.ThemeSystem)
			isDark := mygo.Theme.IsDark()
			model.darkMode.Set(isDark)
			applyPlatformAppIcon(isDark)
		}
	}
	model.onThemeModeChange = applyThemeMode
	model.onThemeChange = func(dark bool) {
		applyPlatformAppIcon(dark)
	}

	// quitting 为 true 时才允许窗口真正关闭并退出进程；常规点击关闭按钮/Cmd+W 仅隐藏窗口到后台常驻。
	var quitting atomic.Bool
	var (
		trayMu   sync.Mutex
		trayCtrl *trayController
	)

	model.onUnreadChange = func(unread int) {
		trayMu.Lock()
		tc := trayCtrl
		trayMu.Unlock()
		if tc != nil {
			tc.UpdateUnread(unread)
		}
	}
	model.onTrayStateChange = func() {
		trayMu.Lock()
		tc := trayCtrl
		trayMu.Unlock()
		if tc != nil {
			tc.RefreshPopover()
		}
	}

	showMainWindow := func() {
		win := model.win
		if win == nil || win.IsDestroyed() {
			return
		}
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
		if runtime.GOOS == "darwin" {
			mygo.App.Focus()
		}
	}

	upMgr := newUpdateManager(func() {
		mygo.RunOnMain(func() {
			log.Printf("[updater] 正在重启以应用新版本")
			quitting.Store(true)
			armRelaunchWatchdog()
			mygo.App.Relaunch()
		})
	})
	model.bindUpdater(upMgr)

	// macOS 顶部原生系统菜单栏与 Dock 右键菜单（含关于、检查更新、系统设置、账号管理、写邮件、同步与外观切换）
	if runtime.GOOS == "darwin" {
		menuCtrl := newAppMenuController(model, showMainWindow)
		model.onMenuSync = menuCtrl.Sync
		mygo.App.SetMenu(menuCtrl.AppMenu())
		mygo.App.Dock.SetMenu(menuCtrl.DockMenu())
	}

	// 注册 OnWindowAllClosed 防止最后窗口隐藏或关闭时自动退出；Cmd+Q / Ctrl+Q / 托盘退出才结束进程。
	mygo.App.OnWindowAllClosed(func() {})
	// macOS 点击 Dock 图标或 Spotlight 重新激活应用时，立刻恢复隐藏的主窗口。
	mygo.App.OnActivate(func(_ bool) {
		showMainWindow()
	})
	// Windows / macOS 再次启动应用图标时，把后台隐藏的主窗口唤起到前台。
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		showMainWindow()
	})

	mygo.App.OnReady(func() {
		model.notifySysSupported.Set(mygo.NotificationsSupported())
		applyThemeMode(model.themeMode.Peek())
		// 跟随系统外观模式时，实时响应 macOS 深/浅色切换并同步 Dock 双图标
		mygo.Theme.OnUpdated(func() {
			if model.themeMode.Peek() == "system" {
				isDark := mygo.Theme.IsDark()
				model.dispatch(func() {
					model.darkMode.Set(isDark)
				})
				applyPlatformAppIcon(isDark)
			}
		})

		winOpts := buildInitialWindowOptions(model)
		win := mygo.NewWindow(winOpts)
		model.win = win
		if _, _, _, _, _, wasMaxed := model.SavedWindowBounds(); wasMaxed {
			win.Maximize()
		}

		// 监听窗口移动、缩放与最大化变化，300ms 防抖落盘，关闭或退出前强制立即保存
		var saveGeomMu sync.Mutex
		var saveGeomTimer *time.Timer
		captureAndScheduleSave := func(immediate bool) {
			if win.IsDestroyed() || win.IsMinimized() || win.IsFullScreen() {
				return
			}
			b := win.Bounds()
			model.RecordWindowBounds(b.X, b.Y, b.Width, b.Height, win.IsMaximized())
			saveGeomMu.Lock()
			if saveGeomTimer != nil {
				saveGeomTimer.Stop()
				saveGeomTimer = nil
			}
			if immediate {
				saveGeomMu.Unlock()
				model.SavePrefs()
				return
			}
			saveGeomTimer = time.AfterFunc(300*time.Millisecond, func() {
				model.SavePrefs()
			})
			saveGeomMu.Unlock()
		}
		win.OnMove(func() { captureAndScheduleSave(false) })
		win.OnResize(func() { captureAndScheduleSave(false) })
		win.OnMaximize(func() { captureAndScheduleSave(false) })
		win.OnUnmaximize(func() { captureAndScheduleSave(false) })
		win.OnClose(func(e *mygo.CloseEvent) {
			captureAndScheduleSave(true)
			// 非显式退出（Cmd+Q / Ctrl+Q / 托盘退出 / 更新重启 / 系统注销）时，拦截关闭并隐藏到后台常驻。
			if !quitting.Load() {
				e.PreventDefault()
				if win.IsFullScreen() {
					win.SetFullScreen(false)
				}
				win.Hide()
			}
		})

		// macOS 菜单栏与 Windows（及其他桌面平台）系统托盘：常驻后台并实时显示右上角未读角标与弹出卡片。
		tc := newTrayController(model.unreadCount.Peek(), trayCallbacks{
			Snapshot: func() trayPopoverSnapshot {
				return buildTrayPopoverSnapshot(model)
			},
			OnShowWindow: func() {
				showMainWindow()
			},
			OnOpenUnread: func() {
				showMainWindow()
				model.dispatch(func() {
					model.CloseSettings()
					model.SelectQuickView(ViewAllUnread)
				})
			},
			OnOpenInbox: func() {
				showMainWindow()
				model.dispatch(func() {
					model.CloseSettings()
					model.SelectQuickView(ViewAllInbox)
				})
			},
			OnOpenMessage: func(msgID string) {
				showMainWindow()
				model.dispatch(func() {
					model.OpenMessageByID(msgID)
				})
			},
			OnMarkRead: func(msgID string) {
				model.dispatch(func() {
					model.MarkRead(msgID)
				})
			},
			OnOpenCompose: func() {
				showMainWindow()
				model.dispatch(func() {
					model.OpenCompose("", "", "")
				})
			},
			OnSyncNow: func() {
				model.dispatch(func() {
					model.RefreshInbox()
				})
			},
			OnQuit: func() {
				mygo.App.Quit()
			},
		})
		trayMu.Lock()
		trayCtrl = tc
		trayMu.Unlock()
		// 兜底补刷一次，确保初始化期间发生的未读变动也立即同步到托盘
		tc.UpdateUnread(model.unreadCount.Peek())

		// 创建窗口级单例原生 WKWebView 复用渲染 HTML 邮件正文与回复/转发附带原文（ScrollToContainer 避免双滚动条）
		setupAutoHeightWebView := func(heightSig *myui.Signal[float32], initHeight float32) (*mygo.WebView, func(rawHTML string, dark bool), func(msg mail.Message, dark bool), error) {
			wv, werr := win.NewWebView(mygo.WebViewOptions{
				BackgroundColor:   "light-dark(#FFFFFF, #1A1B1E)",
				Transparent:       false,
				ScrollToContainer: true,
			})
			if werr != nil {
				return nil, nil, nil, werr
			}
			pg := wv.Page()
			pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
				if isExternalHTTP(req.URL) {
					target := req.URL
					go func() { _ = mygo.Shell.OpenExternal(target) }()
				}
				return nil
			})
			pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
				lowerURL := strings.ToLower(strings.TrimSpace(e.URL))
				if isExternalHTTP(e.URL) &&
					!strings.HasPrefix(lowerURL, "https://plume.local/") &&
					!strings.HasPrefix(lowerURL, "http://"+mailWebViewScheme+".localhost/") {
					e.PreventDefault()
					target := e.URL
					go func() { _ = mygo.Shell.OpenExternal(target) }()
				}
			})
			var htmlLoadSeq atomic.Uint64
			applyMeasuredHeight := func(seq uint64, rawH float32) {
				if htmlLoadSeq.Load() != seq || rawH <= 0 {
					return
				}
				clamped := float32(math.Min(math.Max(float64(rawH)+16, 120), 12000))
				model.dispatch(func() {
					if htmlLoadSeq.Load() == seq {
						heightSig.Set(clamped)
					}
				})
			}

			measureHTMLHeight := func(seq uint64) {
				if htmlLoadSeq.Load() != seq {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				const js = `(() => {
					const root = document.getElementById('plume-mail-root');
					if (!root) return 180;
					const rect = root.getBoundingClientRect();
					let maxBottom = rect.height;
					const children = root.children;
					for (let i = 0; i < children.length; i++) {
						const r = children[i].getBoundingClientRect();
						const b = r.bottom - rect.top;
						if (b > maxBottom) maxBottom = b;
					}
					return Math.ceil(Math.max(rect.height, maxBottom));
				})()`
				val, err := pg.EvalContext(ctx, js)
				if err != nil || htmlLoadSeq.Load() != seq {
					return
				}
				if h, ok := toFloat32Height(val); ok {
					applyMeasuredHeight(seq, h)
				}
			}

			// 主通道：通过页面内 ResizeObserver + title 事件毫秒级接收真实高度，绝不卡等慢图片/破图，零轮询
			pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
				if e == nil || !strings.HasPrefix(e.Title, "plume-h:") {
					return
				}
				parts := strings.Split(e.Title, ":")
				if len(parts) != 3 {
					return
				}
				seq, err1 := strconv.ParseUint(parts[1], 10, 64)
				hVal, err2 := strconv.ParseFloat(parts[2], 64)
				if err1 == nil && err2 == nil {
					applyMeasuredHeight(seq, float32(hVal))
				}
			})

			// 双保险通道：DOM 解析完成与全部资源加载完成后各校准一次
			pg.OnDOMReady(func() {
				seq := htmlLoadSeq.Load()
				go measureHTMLHeight(seq)
			})
			pg.OnDidFinishLoad(func() {
				seq := htmlLoadSeq.Load()
				go measureHTMLHeight(seq)
			})

			// 后台 goroutine 执行 HTML 清洗与包装，结合递增序号丢弃过时切换任务，确保点击邮件主线程零阻塞。
			scheduleLoad := func(seq uint64, rawHTML string, dark, blockRemote bool) {
				if strings.TrimSpace(rawHTML) == "" {
					if htmlLoadSeq.Load() == seq {
						pg.LoadHTML(emptyMailHTML, mailWebViewBaseURL)
					}
					return
				}
				wrapped := mail.WrapEmailHTMLWithOptions(rawHTML, dark, seq, blockRemote)
				if htmlLoadSeq.Load() == seq {
					pg.LoadHTML(wrapped, mailWebViewBaseURL)
				}
			}

			loader := func(rawHTML string, dark bool) {
				seq := htmlLoadSeq.Add(1)
				heightSig.Set(initHeight)
				if strings.TrimSpace(rawHTML) == "" {
					pg.LoadHTML(emptyMailHTML, mailWebViewBaseURL)
					return
				}
				blockRemote := model.blockRemoteImages.Peek()
				go scheduleLoad(seq, rawHTML, dark, blockRemote)
			}

			msgLoader := func(msg mail.Message, dark bool) {
				seq := htmlLoadSeq.Add(1)
				heightSig.Set(initHeight)
				blockRemote := model.blockRemoteImages.Peek()
				go func() {
					if htmlLoadSeq.Load() != seq {
						return
					}
					rawHTML := model.ResolveMessageHTMLForRender(msg)
					if htmlLoadSeq.Load() != seq {
						return
					}
					scheduleLoad(seq, rawHTML, dark, blockRemote)
				}()
			}
			return wv, loader, msgLoader, nil
		}

		if wv, loader, msgLoader, werr := setupAutoHeightWebView(model.htmlBodyHeight, 540); werr == nil {
			model.htmlView = wv
			model.onLoadHTML = loader
			model.onLoadMessageHTML = msgLoader
			// 若首封默认选中邮件即含 HTML（内联或外置按需加载），立即异步渲染一次；若被截断则后台补拉完整正文
			if cur := model.selectedMessage.Peek(); cur != nil {
				if cur.HasHTML() && !model.preferPlainText.Peek() {
					model.onLoadMessageHTML(*cur, model.darkMode.Peek())
				}
				model.ensureFullBodyForID(cur.ID)
			}
		} else {
			log.Printf("[ui] 创建原生 HTML 阅读视图失败，将回退纯文本渲染: %v", werr)
		}

		if qwv, qloader, _, qwerr := setupAutoHeightWebView(model.composeQuoteHeight, 360); qwerr == nil {
			model.composeQuoteView = qwv
			model.onLoadComposeQuoteHTML = qloader
		} else {
			log.Printf("[ui] 创建撰写原文 HTML 预览视图失败，将回退纯文本渲染: %v", qwerr)
		}

		win.Show()

		isMainWindowActive := func() bool {
			return win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() && win.IsFocused()
		}

		// 绑定新邮件到达回调（由 IMAP IDLE 实时推送、后台定时同步与手动刷新统一去重触发）：
		// 毫秒级刷新列表，并按窗口前后台状态智能分流应用内弹窗与系统桌面通知，避免双重提醒重叠
		pushCtx, pushCancel := context.WithCancel(context.Background())
		engine.SetOnNewMail(func(ev mail.NewMailEvent) {
			model.reloadFromEngine()
			if len(ev.Messages) == 0 {
				return
			}
			notifyOn := model.notifyEnabled.Peek()
			sysOn := model.notifySystem.Peek()
			inAppOn := model.notifyInAppPopup.Peek()
			sysSupported := model.notifySysSupported.Peek() || mygo.NotificationsSupported()
			windowActive := isMainWindowActive()
			showInApp, sendSystem := resolveNewMailNotifyChannels(notifyOn, sysOn, sysSupported, inAppOn, windowActive)
			acctLabel := strings.TrimSpace(ev.Account.Label)
			if acctLabel == "" {
				acctLabel = string(ev.Account.Provider)
			}
			log.Printf("[notify] 收到 %d 封新未读邮件 (account=%s, enabled=%v, system=%v, supported=%v, inApp=%v, active=%v -> showInApp=%v, sendSystem=%v)",
				len(ev.Messages), acctLabel, notifyOn, sysOn, sysSupported, inAppOn, windowActive, showInApp, sendSystem)
			if !showInApp && !sendSystem {
				return
			}
			previewOn := model.notifyPreview.Peek()
			if showInApp {
				popupEv := ev
				if !previewOn {
					msgsCopy := make([]mail.Message, len(ev.Messages))
					copy(msgsCopy, ev.Messages)
					for i := range msgsCopy {
						msgsCopy[i].Snippet = "已隐藏正文预览"
					}
					popupEv.Messages = msgsCopy
				}
				model.ShowNewMailPopup(popupEv)
			}
			first := ev.Messages[0]
			if sendSystem {
				sender := strings.TrimSpace(first.FromName)
				if sender == "" {
					sender = strings.TrimSpace(first.FromEmail)
				}
				if sender == "" {
					sender = "新邮件"
				}
				title := sender
				if acctLabel != "" {
					title = sender + " · " + acctLabel
				}
				sub := strings.TrimSpace(first.Subject)
				if sub == "" {
					sub = "（无主题）"
				}
				body := first.Snippet
				if !previewOn {
					body = "您收到新邮件"
				}
				if len(ev.Messages) > 1 {
					body = sender + " 等发来 " + strconv.Itoa(len(ev.Messages)) + " 封新邮件"
				}
				n := mygo.NewNotification(mygo.NotificationOptions{
					ID:       "plume-mail-" + first.ID,
					Title:    title,
					Subtitle: sub,
					Body:     body,
					Silent:   !model.notifySound.Peek(),
					Group:    "plume-new-mail",
				})
				n.OnClick(func() {
					mygo.RunOnMain(func() {
						showMainWindow()
						model.OpenNewMailFromPopup(first)
					})
				})
				go func(msgID, label string) {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					if err := n.ShowContext(ctx); err != nil {
						log.Printf("[notify] 发送系统通知失败 (account=%s, id=%s): %v", label, msgID, err)
						return
					}
					log.Printf("[notify] 系统通知已投递 (account=%s, id=%s)", label, msgID)
				}(first.ID, acctLabel)
			}
		})
		engine.StartRealtimePush(pushCtx)
		go func() {
			<-model.stopCh
			pushCancel()
		}()

		// 启动后延迟 1.5 秒静默增量同步已有真实账号，随后按用户设置的同步频率低频兜底同步（零高 CPU 负载）
		go startAutoSyncLoop(model)
		// 启动后台签名增量更新检查
		upMgr.StartBackground(model.stopCh)
	})

	mygo.App.OnQuitCanceled(func() {
		quitting.Store(false)
	})

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting.Store(true)
		model.cancelAutoRestart(false)
		if model.win != nil && !model.win.IsDestroyed() && !model.win.IsMinimized() && !model.win.IsFullScreen() {
			b := model.win.Bounds()
			model.RecordWindowBounds(b.X, b.Y, b.Width, b.Height, model.win.IsMaximized())
		}
		select {
		case <-model.stopCh:
		default:
			close(model.stopCh)
		}
		// 先快速保存偏好与清理托盘，网络引擎关闭在独立 goroutine 中异步执行，严禁阻塞主线程事件循环
		model.SavePrefs()
		trayMu.Lock()
		tc := trayCtrl
		trayCtrl = nil
		trayMu.Unlock()
		if tc != nil {
			tc.Destroy()
		}
		go engine.Close()
	})

	return mygo.App.Run()
}

func startAutoSyncLoop(m *MailModel) {
	if m.engine == nil {
		return
	}
	initTimer := time.NewTimer(1500 * time.Millisecond)
	defer initTimer.Stop()
	select {
	case <-m.stopCh:
		return
	case <-initTimer.C:
		if len(m.engine.Accounts()) > 0 {
			m.dispatch(func() { m.RefreshInbox() })
		}
	}

	// 绑定应用退出信号，确保 Cmd+Q 时立刻取消正在进行的后台自动同步
	loopCtx, loopCancel := context.WithCancel(context.Background())
	defer loopCancel()
	go func() {
		select {
		case <-m.stopCh:
			loopCancel()
		case <-loopCtx.Done():
		}
	}()

	// 每 1 分钟检查一次是否到达用户设定的自动同步周期（支持 0=手动，1/3/5/15 分钟动态生效）
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	lastSyncAt := time.Now()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			mins := m.autoSyncMinutes.Peek()
			if mins <= 0 {
				continue
			}
			if time.Since(lastSyncAt) < time.Duration(mins)*time.Minute-2*time.Second {
				continue
			}
			if len(m.engine.Accounts()) > 0 && !m.syncing.Peek() {
				lastSyncAt = time.Now()
				ctx, cancel := context.WithTimeout(loopCtx, 50*time.Second)
				_, _ = m.engine.SyncAll(ctx)
				cancel()
				if loopCtx.Err() != nil {
					return
				}
				m.reloadFromEngine()
			}
		}
	}
}

func isExternalHTTP(raw string) bool {
	l := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "mailto:")
}

func toFloat32Height(v any) (float32, bool) {
	switch n := v.(type) {
	case float64:
		return float32(n), n > 0
	case float32:
		return n, n > 0
	case int:
		return float32(n), n > 0
	case int64:
		return float32(n), n > 0
	default:
		return 0, false
	}
}

// buildInitialWindowOptions 从本地偏好还原上次窗口尺寸与坐标，并做多显示器可见性校验，防止拔掉外接屏后窗口越界。
func buildInitialWindowOptions(model *MailModel) mygo.WindowOptions {
	return buildInitialWindowOptionsForDisplays(model, mygo.Screen.Displays(), mygo.Screen.PrimaryDisplay())
}

// buildInitialWindowOptionsForDisplays 根据给定的显示器列表构建初始窗口配置（纯逻辑，便于单元测试验证跨平台参数）。
func buildInitialWindowOptionsForDisplays(model *MailModel, displays []mygo.Display, primary mygo.Display) mygo.WindowOptions {
	const (
		defaultW = 1440
		defaultH = 900
		minW     = 1060
		minH     = 680
	)
	x, y, w, h, hasPos, _ := model.SavedWindowBounds()
	if w < minW {
		w = defaultW
	}
	if h < minH {
		h = defaultH
	}

	opts := mygo.WindowOptions{
		Title:         "Plume",
		Width:         w,
		Height:        h,
		MinWidth:      minW,
		MinHeight:     minH,
		TitleBarStyle: mygo.TitleBarHiddenInset,
		Content:       myui.View(BuildAppView(model)),
	}
	if isWindowsUI() {
		opts.TitleBarHeight = winTitleBarHeight
	}

	if hasPos && isRectVisibleOnDisplays(mygo.Rectangle{X: x, Y: y, Width: w, Height: h}, displays) {
		opts.Position = &mygo.Point{X: x, Y: y}
		return opts
	}

	// 若上次所在外接屏已断开，按主屏工作区限制宽高并自动居中
	if primary.WorkArea.Width > 0 && primary.WorkArea.Height > 0 {
		if opts.Width > primary.WorkArea.Width {
			opts.Width = max(minW, primary.WorkArea.Width-40)
		}
		if opts.Height > primary.WorkArea.Height {
			opts.Height = max(minH, primary.WorkArea.Height-40)
		}
	}
	return opts
}

// isRectVisibleOnDisplays 校验窗口矩形是否至少有足够标题栏与内容区域落在某个在线显示器的工作区内。
func isRectVisibleOnDisplays(r mygo.Rectangle, displays []mygo.Display) bool {
	if len(displays) == 0 {
		return true
	}
	for _, d := range displays {
		wa := d.WorkArea
		if wa.Width <= 0 || wa.Height <= 0 {
			wa = d.Bounds
		}
		left := max(r.X, wa.X)
		top := max(r.Y, wa.Y)
		right := min(r.X+r.Width, wa.X+wa.Width)
		bottom := min(r.Y+r.Height, wa.Y+wa.Height)
		// 至少有 200x100 在可见工作区内，且顶部标题栏未完全跑出屏幕上沿
		if right-left >= 200 && bottom-top >= 100 && r.Y >= wa.Y-20 {
			return true
		}
	}
	return false
}
