package ui

import (
	"context"
	"log"
	"math"
	"strconv"
	"strings"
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

	engine, err := mail.NewEngine(st)
	if err != nil {
		return err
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

	upMgr := newUpdateManager(func() {
		mygo.RunOnMain(func() {
			log.Printf("[updater] 正在重启以应用新版本")
			armRelaunchWatchdog()
			mygo.App.Relaunch()
		})
	})
	model.bindUpdater(upMgr)

	mygo.App.OnReady(func() {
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

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:         "Plume",
			Width:         1440,
			Height:        900,
			MinWidth:      1060,
			MinHeight:     680,
			TitleBarStyle: mygo.TitleBarHiddenInset,
			Content:       myui.View(BuildAppView(model)),
		})
		model.win = win

		// 创建窗口级单例原生 WKWebView 复用渲染 HTML 邮件（ScrollToContainer 避免双滚动条）
		if wv, werr := win.NewWebView(mygo.WebViewOptions{
			BackgroundColor:   "light-dark(#FFFFFF, #1A1B1E)",
			Transparent:       false,
			ScrollToContainer: true,
		}); werr == nil {
			model.htmlView = wv
			pg := wv.Page()
			pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
				if isExternalHTTP(req.URL) {
					target := req.URL
					go func() { _ = mygo.Shell.OpenExternal(target) }()
				}
				return nil
			})
			pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
				if isExternalHTTP(e.URL) && !strings.HasPrefix(e.URL, "https://plume.local/") {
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
						model.htmlBodyHeight.Set(clamped)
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
			model.onLoadHTML = func(rawHTML string, dark bool) {
				seq := htmlLoadSeq.Add(1)
				// 初始占位设为 540px 避免切邮件瞬间正文被腰斩，ResizeObserver 会在 ~15ms 内精准收敛到真实高度
				model.htmlBodyHeight.Set(540)
				wrapped := mail.WrapEmailHTMLWithOptions(rawHTML, dark, seq, model.blockRemoteImages.Peek())
				pg.LoadHTML(wrapped, "https://plume.local/")
			}
			// 若首封默认选中邮件即含 HTML，立即渲染一次
			if cur := model.selectedMessage.Peek(); cur != nil && cur.BodyHTML != "" && !model.preferPlainText.Peek() {
				model.onLoadHTML(cur.BodyHTML, model.darkMode.Peek())
			}
		} else {
			log.Printf("[ui] 创建原生 HTML 阅读视图失败，将回退纯文本渲染: %v", werr)
		}

		win.Show()

		// 绑定 RFC 2177 IMAP IDLE 实时推送：新邮件到达时毫秒级刷新列表 + 弹出高颜值右上角卡片 + 联动系统通知
		pushCtx, pushCancel := context.WithCancel(context.Background())
		engine.SetOnNewMail(func(ev mail.NewMailEvent) {
			model.reloadFromEngine()
			if len(ev.Messages) == 0 {
				return
			}
			model.ShowNewMailPopup(ev)
			first := ev.Messages[0]
			if mygo.NotificationsSupported() {
				sub := first.Subject
				if sub == "" {
					sub = "（无主题）"
				}
				body := first.Snippet
				if len(ev.Messages) > 1 {
					body = first.FromName + " 等发来 " + strconv.Itoa(len(ev.Messages)) + " 封新邮件"
				}
				n := mygo.NewNotification(mygo.NotificationOptions{
					ID:       "plume-mail-" + first.ID,
					Title:    first.FromName + " · " + ev.Account.Label,
					Subtitle: sub,
					Body:     body,
					Group:    "plume-new-mail",
				})
				n.OnClick(func() {
					mygo.RunOnMain(func() {
						win.Show()
						model.OpenNewMailFromPopup(first)
					})
				})
				go func() { _ = n.Show() }()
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

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		select {
		case <-model.stopCh:
		default:
			close(model.stopCh)
		}
		engine.Close()
		model.SavePrefs()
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
			if time.Since(lastSyncAt) < time.Duration(mins)*time.Minute {
				continue
			}
			if len(m.engine.Accounts()) > 0 && !m.syncing.Peek() {
				lastSyncAt = time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
				_, _ = m.engine.SyncAll(ctx)
				cancel()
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
