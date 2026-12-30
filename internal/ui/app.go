package ui

import (
	"context"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/protocol"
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

	// 极致轻量生命周期阈值：
	// - 窗口隐藏 10s 后自动销毁 WebView 并收缩 SQLite/Go 内存，彻底消除后台 200MB+ WebContent 驻留；
	// - 阅读器切换至纯文本/空目录持续 20s 后自动释放 WebView；
	// - 同一 WebView 累计切换 24 封 HTML 邮件或流式加载超 16 MiB 内嵌图后，在下次切邮件时无缝换新回收旧进程 Image IO 解码缓存。
	windowHibernateDelay           = 10 * time.Second
	plainIdleReleaseDelay          = 20 * time.Second
	htmlViewRecycleMaxLoads        = 24
	htmlViewRecycleMaxInlineBytes  = 16 << 20
)

// newInlineImageHandler 为原生 WebView 提供同源自定义协议流式图片服务（/inline-img/<sha256>），
// 直接从 256 桶原始二进制文件按块流式输出，彻底消除 Base64 膨胀与主线程拷贝卡顿。
func newInlineImageHandler(engine *mail.Engine) http.Handler {
	return newInlineImageHandlerWithCounter(engine, nil)
}

func newInlineImageHandlerWithCounter(engine *mail.Engine, servedBytes *atomic.Int64) http.Handler {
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
		if !ok || !mail.IsSafeInlineImageContentType(contentType) {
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
		if servedBytes != nil && r.Method == http.MethodGet {
			servedBytes.Add(fi.Size())
		}
		w.Header().Set("Content-Type", contentType)
		// 强制沙箱 CSP，杜绝任何情况下的脚本执行；同时禁用缓存以防 WebContent 进程内存滚雪球。
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, hash, fi.ModTime(), f)
	})
}

// isAllowedMailWebViewDocumentURL 严格校验邮件阅读器/写信编辑器允许停留的主框架文档地址，
// 仅放行 LoadHTML 根文档（精确根路径）与空白文档，禁止导航至 /inline-img/ 子路径或外部/自定义协议。
func isAllowedMailWebViewDocumentURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	if lower == "about:blank" || lower == "about:srcdoc" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	pathOK := u.Path == "" || u.Path == "/"
	if !pathOK {
		return false
	}
	if scheme == mailWebViewScheme && host == "localhost" {
		return true
	}
	if (scheme == "http" || scheme == "https") && host == mailWebViewScheme+".localhost" {
		return true
	}
	return false
}

// managedAutoHeightWebView 管理原生 WebView 的按需创建、自动高度适配、大图累计轮换回收与空闲/隐藏自动销毁。
type managedAutoHeightWebView struct {
	win               *mygo.Window
	model             *MailModel
	viewSig           *myui.Signal[*mygo.WebView]
	heightSig         *myui.Signal[float32]
	initHeight        float32
	recycleMaxLoads   int
	recycleMaxImgSize int64
	servedImgBytes    *atomic.Int64
	logTag            string

	mu           sync.Mutex
	wv           *mygo.WebView
	loadCount    int
	imgBytesBase int64
	releaseTimer *time.Timer
	loadSeq      atomic.Uint64
}

func newManagedAutoHeightWebView(
	win *mygo.Window,
	model *MailModel,
	viewSig *myui.Signal[*mygo.WebView],
	heightSig *myui.Signal[float32],
	initHeight float32,
	recycleMaxLoads int,
	recycleMaxImgSize int64,
	servedImgBytes *atomic.Int64,
	logTag string,
) *managedAutoHeightWebView {
	return &managedAutoHeightWebView{
		win:               win,
		model:             model,
		viewSig:           viewSig,
		heightSig:         heightSig,
		initHeight:        initHeight,
		recycleMaxLoads:   recycleMaxLoads,
		recycleMaxImgSize: recycleMaxImgSize,
		servedImgBytes:    servedImgBytes,
		logTag:            logTag,
	}
}

func (mw *managedAutoHeightWebView) HasLiveWebView() bool {
	if mw == nil {
		return false
	}
	mw.mu.Lock()
	wv := mw.wv
	mw.mu.Unlock()
	return wv != nil && !wv.IsDestroyed()
}

func (mw *managedAutoHeightWebView) CancelRelease() {
	if mw == nil {
		return
	}
	mw.mu.Lock()
	if mw.releaseTimer != nil {
		mw.releaseTimer.Stop()
		mw.releaseTimer = nil
	}
	mw.mu.Unlock()
}

// ScheduleRelease 在 delay 后自动销毁底层 WebView 释放 WebContent 进程；delay <= 0 时立即销毁。
func (mw *managedAutoHeightWebView) ScheduleRelease(delay time.Duration) {
	if mw == nil {
		return
	}
	seq := mw.loadSeq.Add(1)
	mw.mu.Lock()
	if mw.releaseTimer != nil {
		mw.releaseTimer.Stop()
		mw.releaseTimer = nil
	}
	if delay <= 0 {
		mw.mu.Unlock()
		mw.destroyIfSeq(seq)
		return
	}
	mw.releaseTimer = time.AfterFunc(delay, func() {
		mw.destroyIfSeq(seq)
	})
	mw.mu.Unlock()
}

func (mw *managedAutoHeightWebView) destroyIfSeq(expectedSeq uint64) {
	if mw == nil || mw.loadSeq.Load() != expectedSeq {
		return
	}
	mygo.RunOnMain(func() {
		if mw.loadSeq.Load() != expectedSeq {
			return
		}
		mw.mu.Lock()
		old := mw.wv
		mw.wv = nil
		mw.loadCount = 0
		if mw.servedImgBytes != nil {
			mw.imgBytesBase = mw.servedImgBytes.Load()
		}
		if mw.releaseTimer != nil {
			mw.releaseTimer.Stop()
			mw.releaseTimer = nil
		}
		mw.mu.Unlock()

		if mw.win != nil && !mw.win.IsDestroyed() {
			mw.win.Update(func() {
				mw.viewSig.Set(nil)
			})
		} else {
			mw.viewSig.Set(nil)
		}
		if old != nil && !old.IsDestroyed() {
			old.Destroy()
		}
	})
}

func (mw *managedAutoHeightWebView) applyMeasuredHeight(seq uint64, rawH float32) {
	if mw.loadSeq.Load() != seq || rawH <= 0 {
		return
	}
	clamped := float32(math.Min(math.Max(float64(rawH)+16, 120), 12000))
	mw.model.dispatch(func() {
		if mw.loadSeq.Load() == seq {
			mw.heightSig.Set(clamped)
		}
	})
}

func (mw *managedAutoHeightWebView) measureHTMLHeight(wv *mygo.WebView, seq uint64) {
	if wv == nil || wv.IsDestroyed() || mw.loadSeq.Load() != seq {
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
	val, err := wv.Page().EvalContext(ctx, js)
	if err != nil || mw.loadSeq.Load() != seq {
		return
	}
	if h, ok := toFloat32Height(val); ok {
		mw.applyMeasuredHeight(seq, h)
	}
}

func (mw *managedAutoHeightWebView) createWebViewOnMain() (*mygo.WebView, error) {
	if mw.win == nil || mw.win.IsDestroyed() {
		return nil, os.ErrClosed
	}
	// 每次新建均使用独立无盘内存会话（EphemeralSession）与 Untrusted 沙箱：
	// 杜绝 WebKit 磁盘缓存膨胀、隔离第三方邮件内容并确保 Destroy 时整进程内存被彻底回收。
	bgExpr := "light-dark(#FFFFFF, #1A1B1E)"
	if mw.model != nil && mw.model.IsSmartisanPeek() {
		bgExpr = "light-dark(#FFFFFF, #25262A)"
	}
	wv, err := mw.win.NewWebView(mygo.WebViewOptions{
		BackgroundColor:   bgExpr,
		Transparent:       false,
		ScrollToContainer: true,
		Page: mygo.PageOptions{
			Session:   mygo.NewEphemeralSession(),
			Untrusted: true,
		},
	})
	if err != nil {
		return nil, err
	}
	pg := wv.Page()
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if req.UserInitiated && isExternalHTTP(req.URL) {
			target := req.URL
			go func() { _ = mygo.Shell.OpenExternal(target) }()
		}
		return nil
	})
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if isAllowedMailWebViewDocumentURL(e.URL) {
			return
		}
		// 默认拒绝一切非预期主框架导航（包括 /inline-img/、file://、data: 与系统自定义协议），仅允许安全外部链接交由系统浏览器打开
		e.PreventDefault()
		if isExternalHTTP(e.URL) {
			target := e.URL
			go func() { _ = mygo.Shell.OpenExternal(target) }()
		}
	})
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
			mw.applyMeasuredHeight(seq, float32(hVal))
		}
	})
	// 双保险通道：DOM 解析完成与全部资源加载完成后各校准一次
	pg.OnDOMReady(func() {
		seq := mw.loadSeq.Load()
		go mw.measureHTMLHeight(wv, seq)
	})
	pg.OnDidFinishLoad(func() {
		seq := mw.loadSeq.Load()
		go mw.measureHTMLHeight(wv, seq)
	})
	return wv, nil
}

func (mw *managedAutoHeightWebView) loadWrappedHTML(seq uint64, wrapped string) {
	if mw.loadSeq.Load() != seq {
		return
	}
	mygo.RunOnMain(func() {
		if mw.loadSeq.Load() != seq || mw.win == nil || mw.win.IsDestroyed() {
			return
		}
		// 窗口处于隐藏、最小化或应用级隐藏（Cmd+H）休眠态时绝不创建或唤醒 WebView，待下次显示/恢复窗口时再毫秒级按需恢复
		if !mw.win.IsVisible() || mw.win.IsMinimized() || isPlatformAppHidden() {
			return
		}

		mw.mu.Lock()
		cur := mw.wv
		needCreate := cur == nil || cur.IsDestroyed()
		needRecycle := false
		var curImgBytes int64
		if mw.servedImgBytes != nil {
			curImgBytes = mw.servedImgBytes.Load()
		}
		if !needCreate {
			if mw.recycleMaxLoads > 0 && mw.loadCount >= mw.recycleMaxLoads {
				needRecycle = true
			} else if mw.recycleMaxImgSize > 0 && curImgBytes-mw.imgBytesBase >= mw.recycleMaxImgSize {
				needRecycle = true
			}
		}
		mw.mu.Unlock()

		var oldToDestroy *mygo.WebView
		if needCreate || needRecycle {
			nextWV, err := mw.createWebViewOnMain()
			if err != nil {
				log.Printf("[ui] 按需创建原生 WebView 失败 (%s): %v", mw.logTag, err)
				return
			}
			mw.mu.Lock()
			// 若在创建期间已有更新的加载/释放请求，立刻丢弃新建实例
			if mw.loadSeq.Load() != seq {
				mw.mu.Unlock()
				nextWV.Destroy()
				return
			}
			oldToDestroy = mw.wv
			mw.wv = nextWV
			mw.loadCount = 1
			mw.imgBytesBase = curImgBytes
			cur = nextWV
			mw.mu.Unlock()

			mw.win.Update(func() {
				mw.viewSig.Set(nextWV)
			})
			if oldToDestroy != nil && !oldToDestroy.IsDestroyed() {
				oldToDestroy.Destroy()
			}
		} else {
			mw.mu.Lock()
			mw.loadCount++
			mw.mu.Unlock()
		}

		if cur != nil && !cur.IsDestroyed() && mw.loadSeq.Load() == seq {
			cur.Page().LoadHTML(wrapped, mailWebViewBaseURL)
		}
	})
}

func (mw *managedAutoHeightWebView) LoadHTML(rawHTML string, dark bool) {
	if mw == nil {
		return
	}
	mw.CancelRelease()
	if strings.TrimSpace(rawHTML) == "" {
		mw.ScheduleRelease(0)
		return
	}
	seq := mw.loadSeq.Add(1)
	if mw.model != nil {
		mw.model.dispatch(func() {
			mw.heightSig.Set(mw.initHeight)
		})
	} else {
		mw.heightSig.Set(mw.initHeight)
	}
	blockRemote := mw.model.blockRemoteImages.Peek()
	smartisan := mw.model != nil && mw.model.IsSmartisanPeek()
	go func() {
		if mw.loadSeq.Load() != seq {
			return
		}
		wrapped := mail.WrapEmailHTMLWithOptions(rawHTML, dark, seq, blockRemote)
		if dark && smartisan {
			wrapped = strings.ReplaceAll(wrapped, "#1A1B1E", "#25262A")
		}
		mw.loadWrappedHTML(seq, wrapped)
	}()
}

func (mw *managedAutoHeightWebView) LoadMessageHTML(msg mail.Message, dark bool) {
	if mw == nil {
		return
	}
	mw.CancelRelease()
	seq := mw.loadSeq.Add(1)
	if mw.model != nil {
		mw.model.dispatch(func() {
			mw.heightSig.Set(mw.initHeight)
		})
	} else {
		mw.heightSig.Set(mw.initHeight)
	}
	blockRemote := mw.model.blockRemoteImages.Peek()
	smartisan := mw.model != nil && mw.model.IsSmartisanPeek()
	go func() {
		if mw.loadSeq.Load() != seq {
			return
		}
		rawHTML := mw.model.ResolveMessageHTMLForRender(msg)
		if mw.loadSeq.Load() != seq {
			return
		}
		if strings.TrimSpace(rawHTML) == "" {
			mw.ScheduleRelease(plainIdleReleaseDelay)
			return
		}
		wrapped := mail.WrapEmailHTMLWithOptions(rawHTML, dark, seq, blockRemote)
		if dark && smartisan {
			wrapped = strings.ReplaceAll(wrapped, "#1A1B1E", "#25262A")
		}
		mw.loadWrappedHTML(seq, wrapped)
	}()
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
	var servedInlineImgBytes atomic.Int64
	// 在创建任何窗口与 WebView 前注册内嵌图片自定义协议，确保 macOS WKWebView 与 Windows WebView2 均支持流式直出大图。
	if perr := protocol.Handle(mailWebViewScheme, newInlineImageHandlerWithCounter(engine, &servedInlineImgBytes)); perr != nil {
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
		trayMu        sync.Mutex
		trayCtrl      *trayController
		webMgrMu      sync.Mutex
		htmlWebMgr    *managedAutoHeightWebView
		quoteWebMgr   *managedAutoHeightWebView
		editorWebMgr  *managedComposeEditorWebView
		hibernateMu   sync.Mutex
		hibernateTmr  *time.Timer
	)

	cancelWindowHibernate := func() {
		hibernateMu.Lock()
		if hibernateTmr != nil {
			hibernateTmr.Stop()
			hibernateTmr = nil
		}
		hibernateMu.Unlock()
	}

	scheduleWindowHibernate := func() {
		hibernateMu.Lock()
		if hibernateTmr != nil {
			hibernateTmr.Stop()
		}
		hibernateTmr = time.AfterFunc(windowHibernateDelay, func() {
			if quitting.Load() {
				return
			}
			mygo.RunOnMain(func() {
				if quitting.Load() || model.win == nil || model.win.IsDestroyed() {
					return
				}
				// 仅在窗口确已不可见、最小化或应用处于系统级隐藏（Cmd+H）时休眠回收，绝不误伤副屏仍在浏览的失焦窗口。
				if model.win.IsVisible() && !model.win.IsMinimized() && !isPlatformAppHidden() {
					return
				}
				webMgrMu.Lock()
				hm, qm, em := htmlWebMgr, quoteWebMgr, editorWebMgr
				webMgrMu.Unlock()
				releasedWeb := false
				if hm != nil && hm.HasLiveWebView() {
					hm.ScheduleRelease(0)
					releasedWeb = true
				}
				if qm != nil && qm.HasLiveWebView() {
					qm.ScheduleRelease(0)
					releasedWeb = true
				}
				if em != nil && em.HasLiveWebView() {
					em.ScheduleRelease(0)
					releasedWeb = true
				}
				log.Printf("[ui] 窗口隐藏休眠：已释放原生 WebView (released=%v) 并收缩本地缓存内存", releasedWeb)
				go engine.ReclaimMemory(true)
			})
		})
		hibernateMu.Unlock()
	}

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

	restoreVisibleWebViews := func() {
		cancelWindowHibernate()
		// 若此前隐藏/最小化休眠释放了 WebView，窗口恢复可见后立即按需无缝重建当前正在阅读的 HTML 邮件与写信引用
		webMgrMu.Lock()
		hm, qm, em := htmlWebMgr, quoteWebMgr, editorWebMgr
		webMgrMu.Unlock()
		if hm != nil && !hm.HasLiveWebView() && !model.preferPlainText.Peek() {
			if cur := model.selectedMessage.Peek(); cur != nil && cur.HasHTML() {
				hm.LoadMessageHTML(*cur, model.darkMode.Peek())
			}
		}
		if em != nil && !em.HasLiveWebView() && model.composeOpen.Peek() {
			em.Open(model.composeBodyHTML.Peek(), model.composeBody.Peek(), model.darkMode.Peek(), model.IsSmartisanPeek())
		}
		if qm != nil && !qm.HasLiveWebView() && model.composeOpen.Peek() && model.composeIncludeQuote.Peek() {
			if rawQ := strings.TrimSpace(model.composeQuotedHTML.Peek()); rawQ != "" {
				qm.LoadHTML(rawQ, model.darkMode.Peek())
			}
		}
	}

	showMainWindow := func() {
		cancelWindowHibernate()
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
			activatePlatformApp()
		}
		restoreVisibleWebViews()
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

	const mailNotifyIDPrefix = "plume-mail-"
	var (
		pendingNotifyMu sync.Mutex
		pendingNotifyID string
	)
	handleSystemNotificationClick := func(notifyID string) {
		notifyID = strings.TrimSpace(notifyID)
		log.Printf("[notify] 点击系统通知 (id=%s)", notifyID)
		if model.win == nil || model.win.IsDestroyed() {
			pendingNotifyMu.Lock()
			pendingNotifyID = notifyID
			pendingNotifyMu.Unlock()
			return
		}
		model.dispatch(func() {
			if msgID, ok := strings.CutPrefix(notifyID, mailNotifyIDPrefix); ok && strings.TrimSpace(msgID) != "" {
				model.OpenMessageByID(msgID)
			}
			showMainWindow()
		})
	}
	// 应用级系统通知点击回调：统一承接当前进程通知、重启后通知中心留存的历史通知，以及点击通知冷启动应用的跳转。
	mygo.App.OnNotificationClick(handleSystemNotificationClick)

	mygo.App.OnReady(func() {
		model.notifySysSupported.Set(mygo.NotificationsSupported())
		model.refreshBgSnapshot()
		installPlatformOTPNotificationSupport(func(code string) {
			log.Printf("[notify] 已通过系统通知一键复制验证码 (len=%d)", len(code))
		})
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

		webAvailable := mygo.WebViewAvailable()
		model.htmlViewCapable = webAvailable
		model.composeEditorCapable = webAvailable
		model.composeQuoteCapable = webAvailable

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
				model.dispatch(func() {
					model.SavePrefs()
				})
			})
			saveGeomMu.Unlock()
		}
		win.OnMove(func() { captureAndScheduleSave(false) })
		win.OnResize(func() { captureAndScheduleSave(false) })
		win.OnMaximize(func() { captureAndScheduleSave(false) })
		win.OnUnmaximize(func() { captureAndScheduleSave(false) })
		win.OnHide(func() {
			if !quitting.Load() {
				scheduleWindowHibernate()
			}
		})
		win.OnMinimize(func() {
			if !quitting.Load() {
				scheduleWindowHibernate()
			}
		})
		// macOS Cmd+H 系统隐藏 App 触发 OnBlur 时 isHidden 可能稍晚 1 帧才生效，
		// 因此失焦后统一挂起 10s 一次性检查定时器，到期再精确核验 IsVisible / IsMinimized / isPlatformAppHidden。
		win.OnBlur(func() {
			if !quitting.Load() && !win.IsDestroyed() {
				scheduleWindowHibernate()
			}
		})
		win.OnFocus(func() { restoreVisibleWebViews() })
		win.OnShow(func() { restoreVisibleWebViews() })
		win.OnRestore(func() { restoreVisibleWebViews() })
		watchPlatformAppVisibility(func() {
			if !quitting.Load() {
				scheduleWindowHibernate()
			}
		}, func() {
			restoreVisibleWebViews()
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			captureAndScheduleSave(true)
			// 非显式退出（Cmd+Q / Ctrl+Q / 托盘退出 / 更新重启 / 系统注销）时，拦截关闭并隐藏到后台常驻，
			// 同时启动 10s 休眠回收定时器自动销毁 WebView 并收缩 SQLite/Go 空闲内存。
			if !quitting.Load() {
				e.PreventDefault()
				if win.IsFullScreen() {
					win.SetFullScreen(false)
				}
				win.Hide()
				scheduleWindowHibernate()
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
				model.dispatch(func() {
					model.OpenMessageByID(msgID)
					showMainWindow()
				})
			},
			OnMarkRead: func(msgID string) {
				model.dispatch(func() {
					model.MarkRead(msgID)
				})
			},
			OnCopyCode: func(_ string, code string) {
				code = strings.TrimSpace(code)
				if code == "" {
					return
				}
				mygo.Clipboard.WriteText(code)
			},
			OnDeleteMessage: func(msgID string) {
				model.dispatch(func() {
					model.DeleteMessage(msgID)
				})
			},
			OnPermanentDeleteMessage: func(msgID string) {
				model.dispatch(func() {
					model.PermanentDeleteMessageByID(msgID)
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

		// 极致轻量按需 WebView 管理器：
		// 1. 阅读器 htmlView 仅在真正打开 HTML 邮件时按需创建，切纯文本/空目录延迟释放、窗口隐藏 10s 自动销毁、大图累计自动轮换回收；
		// 2. 写信引用 composeQuoteView 启动时不预创建（0 进程 0 MB），仅在打开含 HTML 原文的回复/转发弹窗时现场创建，关闭即刻销毁。
		if webAvailable {
			hm := newManagedAutoHeightWebView(
				win,
				model,
				model.htmlView,
				model.htmlBodyHeight,
				540,
				htmlViewRecycleMaxLoads,
				htmlViewRecycleMaxInlineBytes,
				&servedInlineImgBytes,
				"reader-html",
			)
			qm := newManagedAutoHeightWebView(
				win,
				model,
				model.composeQuoteView,
				model.composeQuoteHeight,
				360,
				0,
				0,
				nil,
				"compose-quote",
			)
			em := newManagedComposeEditorWebView(
				win,
				model,
				model.composeEditorView,
				model.composeEditorHeight,
			)
			registerComposeEditorBridge(em)
			webMgrMu.Lock()
			htmlWebMgr = hm
			quoteWebMgr = qm
			editorWebMgr = em
			webMgrMu.Unlock()

			model.htmlViewCapable = true
			model.composeEditorCapable = true
			model.composeQuoteCapable = true
			model.onLoadHTML = hm.LoadHTML
			model.onLoadMessageHTML = hm.LoadMessageHTML
			model.onReleaseHTMLView = func() {
				hm.ScheduleRelease(plainIdleReleaseDelay)
			}
			model.onLoadComposeQuoteHTML = qm.LoadHTML
			model.onReleaseComposeQuoteView = func() {
				qm.ScheduleRelease(0)
			}
			model.onOpenComposeEditor = em.Open
			model.onReleaseComposeEditor = func() {
				em.ScheduleRelease(0)
			}
			model.onSetComposeEditorTheme = em.SetTheme
			model.onExecComposeEditorCmd = em.ExecCommand
			model.onApplyComposeEditorMention = em.ApplyMention
			model.onReadComposeEditorSnapshot = em.ReadSnapshot
		} else {
			log.Printf("[ui] 当前运行环境不支持原生 WebView，将回退纯文本渲染")
		}

		if runtime.GOOS == "darwin" {
			model.onHideDockIconChanged = func(hidden bool) {
				mygo.RunOnMain(func() {
					applyPlatformDockHidden(hidden, model.darkMode.Peek())
					if win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() {
						mygo.App.Focus()
						activatePlatformApp()
						win.Focus()
					}
				})
			}
			if model.hideDockIcon.Peek() {
				applyPlatformDockHidden(true, model.darkMode.Peek())
			}
		}

		win.Show()
		if runtime.GOOS == "darwin" && model.hideDockIcon.Peek() {
			mygo.App.Focus()
			activatePlatformApp()
			win.Focus()
		}

		pendingNotifyMu.Lock()
		pendingID := pendingNotifyID
		pendingNotifyID = ""
		pendingNotifyMu.Unlock()
		if pendingID != "" {
			handleSystemNotificationClick(pendingID)
		}

		// 窗口可见后，若首封默认选中邮件即含 HTML，立即按需异步创建并渲染；若被截断则后台补拉完整正文
		if cur := model.selectedMessage.Peek(); cur != nil {
			if cur.HasHTML() && !model.preferPlainText.Peek() && model.onLoadMessageHTML != nil {
				model.onLoadMessageHTML(*cur, model.darkMode.Peek())
			}
			model.ensureFullBodyForID(cur.ID)
		}

		isMainWindowActive := func() bool {
			return win != nil && !win.IsDestroyed() && win.IsVisible() && !win.IsMinimized() && win.IsFocused()
		}

		// 绑定「稍后提醒」到期唤醒通知（按前后台分流应用内悬浮卡与系统桌面通知，点击直接跳转打开邮件）
		model.onSnoozeWakeNotify = func(ev mail.NewMailEvent) {
			if len(ev.Messages) == 0 {
				return
			}
			snap := model.BackgroundSnapshot()
			sysSupported := snap.NotifySysSupported || mygo.NotificationsSupported()
			showInApp, sendSystem := resolveNewMailNotifyChannels(
				snap.NotifyEnabled, snap.NotifySystem, sysSupported, snap.NotifyInAppPopup, isMainWindowActive(),
			)
			if !showInApp && !sendSystem {
				return
			}
			if showInApp {
				popupEv := ev
				if !snap.NotifyPreview {
					msgsCopy := make([]mail.Message, len(ev.Messages))
					copy(msgsCopy, ev.Messages)
					for i := range msgsCopy {
						msgsCopy[i].Snippet = "已隐藏正文预览"
					}
					popupEv.Messages = msgsCopy
				}
				model.showMailPopupWithKind(popupEv, true)
			}
			if sendSystem {
				first := ev.Messages[0]
				sender := strings.TrimSpace(first.FromName)
				if sender == "" {
					sender = strings.TrimSpace(first.FromEmail)
				}
				if sender == "" {
					sender = "邮件提醒"
				}
				title := "稍后提醒 · " + sender
				sub := strings.TrimSpace(first.Subject)
				if sub == "" {
					sub = "（无主题）"
				}
				body := first.Snippet
				if !snap.NotifyPreview {
					body = "您设置的稍后提醒邮件已到期"
				}
				n := mygo.NewNotification(mygo.NotificationOptions{
					ID:       mailNotifyIDPrefix + first.ID,
					Title:    title,
					Subtitle: sub,
					Body:     body,
					Silent:   !snap.NotifySound,
					Group:    "plume-snooze-mail",
				})
				n.OnClick(func() { n.Close() })
				go func(msgID string) {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					if err := n.ShowContext(ctx); err != nil {
						log.Printf("[notify] 发送稍后提醒系统通知失败 (id=%s): %v", msgID, err)
					}
				}(first.ID)
			}
		}
		model.rescheduleSnoozeTimer()

		// 演示模式（--demo）严禁接入真实邮箱的实时推送、新邮件通知与后台自动同步，彻底杜绝真实邮件泄漏到演示界面。
		if !opts.ForceDemo {
			// 绑定新邮件到达回调（由 IMAP IDLE 实时推送、后台定时同步与手动刷新统一去重触发）：
			// 毫秒级刷新列表，并按窗口前后台状态智能分流应用内弹窗与系统桌面通知，避免双重提醒重叠
			pushCtx, pushCancel := context.WithCancel(context.Background())
			// 绑定实时推送通用数据变更回调（涵盖另一台设备标已读、标星、删信等无新未读邮件的场景）
			engine.SetOnDataChanged(func() {
				model.reloadFromEngine()
			})
			engine.SetOnNewMail(func(ev mail.NewMailEvent) {
				model.reloadFromEngine()
				if len(ev.Messages) == 0 {
					return
				}
				snap := model.BackgroundSnapshot()
				notifyOn := snap.NotifyEnabled
				sysOn := snap.NotifySystem
				inAppOn := snap.NotifyInAppPopup
				sysSupported := snap.NotifySysSupported || mygo.NotificationsSupported()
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
				previewOn := snap.NotifyPreview
				if showInApp {
					popupEv := ev
					if !previewOn {
						msgsCopy := make([]mail.Message, len(ev.Messages))
						copy(msgsCopy, ev.Messages)
						for i := range msgsCopy {
							msgsCopy[i].Snippet = "已隐藏正文预览"
							msgsCopy[i].BodyText = ""
							msgsCopy[i].BodyHTML = ""
							msgsCopy[i].BodyTextRef = ""
							msgsCopy[i].BodyHTMLRef = ""
						}
						popupEv.Messages = msgsCopy
					}
					model.ShowNewMailPopup(popupEv)
				}
				first := ev.Messages[0]
				if sendSystem {
					notifyMsg := first
					otpCode := ""
					if previewOn {
						for i := range ev.Messages {
							if c := model.ExtractVerificationCodeFor(ev.Messages[i]); c != "" {
								notifyMsg = ev.Messages[i]
								otpCode = c
								break
							}
						}
					}
					sender := strings.TrimSpace(notifyMsg.FromName)
					if sender == "" {
						sender = strings.TrimSpace(notifyMsg.FromEmail)
					}
					if sender == "" {
						sender = "新邮件"
					}
					title := sender
					if acctLabel != "" {
						title = sender + " · " + acctLabel
					}
					sub := strings.TrimSpace(notifyMsg.Subject)
					if sub == "" {
						sub = "（无主题）"
					}
					body := notifyMsg.Snippet
					if !previewOn {
						body = "您收到新邮件"
					} else if otpCode != "" {
						if trimmed := strings.TrimSpace(body); trimmed != "" && !strings.HasPrefix(trimmed, "验证码") {
							body = "验证码：" + otpCode + "\n" + trimmed
						} else if trimmed == "" {
							body = "验证码：" + otpCode
						}
						if len(ev.Messages) > 1 {
							body += "\n另有 " + strconv.Itoa(len(ev.Messages)-1) + " 封新邮件"
						}
					} else if len(ev.Messages) > 1 {
						body = sender + " 等发来 " + strconv.Itoa(len(ev.Messages)) + " 封新邮件"
					}
					notifyID := mailNotifyIDPrefix + notifyMsg.ID
					silent := !snap.NotifySound
					if otpCode != "" {
						go func(msgID, label, nID, nTitle, nSub, nBody, code string, isSilent bool) {
							handled, err := sendPlatformOTPNotification(nID, nTitle, nSub, nBody, "plume-new-mail", code, isSilent)
							if handled {
								if err != nil {
									log.Printf("[notify] 发送系统验证码通知失败 (account=%s, id=%s): %v", label, msgID, err)
									return
								}
								log.Printf("[notify] 系统验证码通知已投递 (account=%s, id=%s)", label, msgID)
								return
							}
							n := mygo.NewNotification(mygo.NotificationOptions{
								ID:       nID,
								Title:    nTitle,
								Subtitle: nSub,
								Body:     nBody,
								Silent:   isSilent,
								Group:    "plume-new-mail",
							})
							n.OnClick(func() { n.Close() })
							ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
							defer cancel()
							if err := n.ShowContext(ctx); err != nil {
								log.Printf("[notify] 发送系统通知失败 (account=%s, id=%s): %v", label, msgID, err)
								return
							}
							log.Printf("[notify] 系统通知已投递 (account=%s, id=%s)", label, msgID)
						}(notifyMsg.ID, acctLabel, notifyID, title, sub, body, otpCode, silent)
					} else {
						n := mygo.NewNotification(mygo.NotificationOptions{
							ID:       notifyID,
							Title:    title,
							Subtitle: sub,
							Body:     body,
							Silent:   silent,
							Group:    "plume-new-mail",
						})
						// 跳转由全局 App.OnNotificationClick 统一承接，此处仅在点击后撤掉通知中心该条目
						n.OnClick(func() {
							n.Close()
						})
						go func(msgID, label string) {
							ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
							defer cancel()
							if err := n.ShowContext(ctx); err != nil {
								log.Printf("[notify] 发送系统通知失败 (account=%s, id=%s): %v", label, msgID, err)
								return
							}
							log.Printf("[notify] 系统通知已投递 (account=%s, id=%s)", label, msgID)
						}(notifyMsg.ID, acctLabel)
					}
				}
			})
			engine.StartRealtimePush(pushCtx)
			go func() {
				<-model.stopCh
				pushCancel()
			}()

			// 启动后延迟 1.5 秒静默增量同步已有真实账号，随后按用户设置的同步频率低频兜底同步（零高 CPU 负载）
			go startAutoSyncLoop(model)
		}
		// 若用户在设置页开启了本地 CLI 访问，按持久化权限档位恢复本地控制服务（默认关闭则不监听不建链）
		model.StartCLIIfEnabled()
		// 启动后台签名增量更新检查
		upMgr.StartBackground(model.stopCh)
	})

	mygo.App.OnQuitCanceled(func() {
		quitting.Store(false)
	})

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting.Store(true)
		closeCopiedHUD()
		cancelWindowHibernate()
		model.cancelAutoRestart(false)
		webMgrMu.Lock()
		hm, qm := htmlWebMgr, quoteWebMgr
		webMgrMu.Unlock()
		if hm != nil {
			hm.ScheduleRelease(0)
		}
		if qm != nil {
			qm.ScheduleRelease(0)
		}
		if model.win != nil && !model.win.IsDestroyed() && !model.win.IsMinimized() && !model.win.IsFullScreen() {
			b := model.win.Bounds()
			model.RecordWindowBounds(b.X, b.Y, b.Width, b.Height, model.win.IsMaximized())
		}
		select {
		case <-model.stopCh:
		default:
			close(model.stopCh)
		}
		// 先快速保存偏好、停止本地 CLI 控制服务并清理托盘，网络引擎关闭在独立 goroutine 中异步执行，严禁阻塞主线程事件循环
		model.StopCLIControl()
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
			snap := m.BackgroundSnapshot()
			mins := snap.AutoSyncMinutes
			if mins <= 0 {
				continue
			}
			if time.Since(lastSyncAt) < time.Duration(mins)*time.Minute-2*time.Second {
				continue
			}
			if len(m.engine.Accounts()) > 0 && !snap.Syncing {
				lastSyncAt = time.Now()
				ctx, cancel := context.WithTimeout(loopCtx, 50*time.Second)
				n, _ := m.engine.SyncAll(ctx)
				cancel()
				if loopCtx.Err() != nil {
					return
				}
				m.reloadFromEngine()
				if n > 0 {
					m.engine.ReclaimMemory(false)
				}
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
