package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	myui "github.com/egoist/mygo/ui"
)

// composeEditorSyncPayload 是写信富文本编辑器同步回 Go 状态的负载。
type composeEditorSyncPayload struct {
	Session uint64  `json:"session"`
	HTML    string  `json:"html"`
	Text    string  `json:"text"`
	Mention string  `json:"mention"`
	Height  float32 `json:"height"`
}

// composeEditorBridge 为写信富文本编辑器提供受严格 Page 身份校验的 Go 回调服务，
// 仅允许当前活跃的写信编辑器 WebView 页面调用，与不可信邮件阅读器完全隔离。
type composeEditorBridge struct {
	mu  sync.RWMutex
	mgr *managedComposeEditorWebView
}

var (
	globalComposeBridge     = &composeEditorBridge{}
	globalComposeBridgeOnce sync.Once
)

func registerComposeEditorBridge(mgr *managedComposeEditorWebView) {
	globalComposeBridge.mu.Lock()
	globalComposeBridge.mgr = mgr
	globalComposeBridge.mu.Unlock()
	globalComposeBridgeOnce.Do(func() {
		mygo.BindAs("plumeCompose", globalComposeBridge)
	})
}

func (b *composeEditorBridge) activeManagerFor(ctx context.Context) *managedComposeEditorWebView {
	b.mu.RLock()
	mgr := b.mgr
	b.mu.RUnlock()
	if mgr == nil {
		return nil
	}
	caller := mygo.CallerPage(ctx)
	if caller == nil || !mgr.isActivePage(caller) {
		return nil
	}
	return mgr
}

// Sync 接收富文本编辑器防抖推送的正文 HTML、纯文本、光标前 @提及 上下文与内容高度。
func (b *composeEditorBridge) Sync(ctx context.Context, p composeEditorSyncPayload) {
	mgr := b.activeManagerFor(ctx)
	if mgr == nil {
		return
	}
	mgr.handleSync(p)
}

// Submit 响应编辑器内 Cmd+Enter / Ctrl+Enter 快捷发送。
func (b *composeEditorBridge) Submit(ctx context.Context, p composeEditorSyncPayload) {
	mgr := b.activeManagerFor(ctx)
	if mgr == nil {
		return
	}
	mgr.handleSubmit(p)
}

// Notify 允许编辑器在粘贴超大图片压缩或异常提示时弹出轻提示。
func (b *composeEditorBridge) Notify(ctx context.Context, msg string) {
	mgr := b.activeManagerFor(ctx)
	if mgr == nil || mgr.model == nil {
		return
	}
	txt := strings.TrimSpace(msg)
	if txt == "" {
		return
	}
	mgr.model.dispatch(func() {
		mgr.model.Notify(txt)
	})
}

// managedComposeEditorWebView 管理写信/回复富文本编辑器 WebView 的按需创建、主题联动、命令执行与即刻销毁。
type managedComposeEditorWebView struct {
	win       *mygo.Window
	model     *MailModel
	viewSig   *myui.Signal[*mygo.WebView]
	heightSig *myui.Signal[float32]

	mu           sync.Mutex
	wv           *mygo.WebView
	activePage   *mygo.Page
	releaseTimer *time.Timer
	sessionSeq   atomic.Uint64
}

func newManagedComposeEditorWebView(
	win *mygo.Window,
	model *MailModel,
	viewSig *myui.Signal[*mygo.WebView],
	heightSig *myui.Signal[float32],
) *managedComposeEditorWebView {
	return &managedComposeEditorWebView{
		win:       win,
		model:     model,
		viewSig:   viewSig,
		heightSig: heightSig,
	}
}

func (mw *managedComposeEditorWebView) isActivePage(p *mygo.Page) bool {
	if mw == nil || p == nil {
		return false
	}
	mw.mu.Lock()
	ok := mw.activePage != nil && mw.activePage == p && mw.wv != nil && !mw.wv.IsDestroyed()
	mw.mu.Unlock()
	return ok
}

func (mw *managedComposeEditorWebView) HasLiveWebView() bool {
	if mw == nil {
		return false
	}
	mw.mu.Lock()
	wv := mw.wv
	mw.mu.Unlock()
	return wv != nil && !wv.IsDestroyed()
}

func (mw *managedComposeEditorWebView) CancelRelease() {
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

func (mw *managedComposeEditorWebView) ScheduleRelease(delay time.Duration) {
	if mw == nil {
		return
	}
	seq := mw.sessionSeq.Add(1)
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

func (mw *managedComposeEditorWebView) destroyIfSeq(expectedSeq uint64) {
	if mw == nil || mw.sessionSeq.Load() != expectedSeq {
		return
	}
	mygo.RunOnMain(func() {
		if mw.sessionSeq.Load() != expectedSeq {
			return
		}
		mw.mu.Lock()
		old := mw.wv
		mw.wv = nil
		mw.activePage = nil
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

func (mw *managedComposeEditorWebView) applyMeasuredHeight(seq uint64, rawH float32) {
	if mw.sessionSeq.Load() != seq || rawH <= 0 {
		return
	}
	clamped := float32(math.Min(math.Max(float64(rawH)+16, 120), 12000))
	mw.model.dispatch(func() {
		if mw.sessionSeq.Load() == seq {
			mw.heightSig.Set(clamped)
		}
	})
}

func (mw *managedComposeEditorWebView) handleSync(p composeEditorSyncPayload) {
	if mw == nil || mw.model == nil || mw.sessionSeq.Load() != p.Session {
		return
	}
	clamped := float32(0)
	if p.Height > 0 {
		clamped = float32(math.Min(math.Max(float64(p.Height)+16, 120), 12000))
	}
	mw.model.dispatch(func() {
		if mw.sessionSeq.Load() != p.Session {
			return
		}
		mw.model.composeBodyHTML.Set(p.HTML)
		mw.model.composeBody.Set(p.Text)
		mw.model.composeMentionContext.Set(p.Mention)
		if clamped > 0 {
			mw.heightSig.Set(clamped)
		}
	})
}

func (mw *managedComposeEditorWebView) handleSubmit(p composeEditorSyncPayload) {
	if mw == nil || mw.model == nil || mw.sessionSeq.Load() != p.Session {
		return
	}
	mw.model.dispatch(func() {
		if mw.sessionSeq.Load() != p.Session {
			return
		}
		mw.model.composeBodyHTML.Set(p.HTML)
		mw.model.composeBody.Set(p.Text)
		mw.model.composeMentionContext.Set(p.Mention)
		mw.model.SendComposedEmail(false)
	})
}

func (mw *managedComposeEditorWebView) createWebViewOnMain(dark, smartisan bool) (*mygo.WebView, error) {
	if mw.win == nil || mw.win.IsDestroyed() {
		return nil, os.ErrClosed
	}
	bgExpr := "light-dark(#FFFFFF, #1A1B1E)"
	if smartisan {
		bgExpr = "light-dark(#FFFFFF, #25262A)"
	}
	wv, err := mw.win.NewWebView(mygo.WebViewOptions{
		BackgroundColor:   bgExpr,
		Transparent:       false,
		ScrollToContainer: true,
		Page: mygo.PageOptions{
			Session: mygo.NewEphemeralSession(),
		},
	})
	if err != nil {
		return nil, err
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
		if lowerURL == "" || strings.HasPrefix(lowerURL, "about:") ||
			strings.HasPrefix(lowerURL, mailWebViewBaseURL) ||
			strings.HasPrefix(lowerURL, "http://"+mailWebViewScheme+".localhost/") {
			return
		}
		e.PreventDefault()
		if isExternalHTTP(e.URL) {
			target := e.URL
			go func() { _ = mygo.Shell.OpenExternal(target) }()
		}
	})
	pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		if e == nil || !strings.HasPrefix(e.Title, "plume-ed-h:") {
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
	return wv, nil
}

// Open 按需创建（或重置）富文本编辑器并加载初始内容。
func (mw *managedComposeEditorWebView) Open(initialHTML, initialPlain string, dark, smartisan bool) {
	if mw == nil {
		return
	}
	mw.CancelRelease()
	seq := mw.sessionSeq.Add(1)
	if mw.model != nil {
		mw.model.dispatch(func() {
			mw.heightSig.Set(180)
		})
	} else {
		mw.heightSig.Set(180)
	}
	docHTML := buildComposeEditorHTML(seq, initialHTML, initialPlain, dark, smartisan)
	mygo.RunOnMain(func() {
		if mw.sessionSeq.Load() != seq || mw.win == nil || mw.win.IsDestroyed() {
			return
		}
		if !mw.win.IsVisible() || mw.win.IsMinimized() || isPlatformAppHidden() {
			return
		}
		mw.mu.Lock()
		cur := mw.wv
		needCreate := cur == nil || cur.IsDestroyed()
		mw.mu.Unlock()

		var oldToDestroy *mygo.WebView
		if needCreate {
			nextWV, err := mw.createWebViewOnMain(dark, smartisan)
			if err != nil {
				log.Printf("[ui] 创建写信富文本编辑器 WebView 失败: %v", err)
				return
			}
			mw.mu.Lock()
			if mw.sessionSeq.Load() != seq {
				mw.mu.Unlock()
				nextWV.Destroy()
				return
			}
			oldToDestroy = mw.wv
			mw.wv = nextWV
			mw.activePage = nextWV.Page()
			cur = nextWV
			mw.mu.Unlock()

			mw.win.Update(func() {
				mw.viewSig.Set(nextWV)
			})
			if oldToDestroy != nil && !oldToDestroy.IsDestroyed() {
				oldToDestroy.Destroy()
			}
		}
		if cur != nil && !cur.IsDestroyed() && mw.sessionSeq.Load() == seq {
			cur.Page().LoadHTML(docHTML, mailWebViewBaseURL)
		}
	})
}

// SetTheme 在深浅色或界面风格切换时无缝刷新编辑器配色，不丢失正文内容与光标选区。
func (mw *managedComposeEditorWebView) SetTheme(dark, smartisan bool) {
	if mw == nil {
		return
	}
	mw.mu.Lock()
	wv := mw.wv
	mw.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return
	}
	js := fmt.Sprintf("window.__plumeEditor && window.__plumeEditor.setTheme(%t, %t);", dark, smartisan)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_, _ = wv.Page().EvalContext(ctx, js)
	}()
}

// ExecCommand 执行富文本工具栏格式化命令（作用于当前选区或光标）。
func (mw *managedComposeEditorWebView) ExecCommand(cmd, value string) {
	if mw == nil {
		return
	}
	mw.mu.Lock()
	wv := mw.wv
	mw.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return
	}
	cmdJSON, _ := json.Marshal(cmd)
	valJSON, _ := json.Marshal(value)
	js := fmt.Sprintf("window.__plumeEditor && window.__plumeEditor.exec(%s, %s);", string(cmdJSON), string(valJSON))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = wv.Page().EvalContext(ctx, js)
	}()
}

// ApplyMention 在编辑器光标处精准替换 `@关键词` 为指定联系人称呼。
func (mw *managedComposeEditorWebView) ApplyMention(mention string) {
	if mw == nil {
		return
	}
	mw.mu.Lock()
	wv := mw.wv
	mw.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return
	}
	valJSON, _ := json.Marshal(mention)
	js := fmt.Sprintf("window.__plumeEditor && window.__plumeEditor.applyMention(%s);", string(valJSON))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = wv.Page().EvalContext(ctx, js)
	}()
}

// ReadSnapshot 同步读取编辑器最新一毫秒的富文本 HTML 与纯文本快照，确保点击发送/存草稿零丢字。
func (mw *managedComposeEditorWebView) ReadSnapshot(ctx context.Context) (htmlStr, textStr string, ok bool) {
	if mw == nil {
		return "", "", false
	}
	mw.mu.Lock()
	wv := mw.wv
	mw.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return "", "", false
	}
	val, err := wv.Page().EvalContext(ctx, "window.__plumeEditor ? JSON.stringify(window.__plumeEditor.snapshot()) : ''")
	if err != nil {
		return "", "", false
	}
	raw, _ := val.(string)
	if strings.TrimSpace(raw) == "" {
		return "", "", false
	}
	var snap struct {
		HTML string `json:"html"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return "", "", false
	}
	return snap.HTML, snap.Text, true
}

func generateEditorCSPNonce() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("plume-ed-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

func composeInitialPlainToHTML(plain string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(plain, "\r\n", "\n"), "\r", "\n")
	if strings.TrimSpace(normalized) == "" {
		return ""
	}
	lines := strings.Split(normalized, "\n")
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteString("<br>")
		}
		esc := stdhtml.EscapeString(line)
		esc = strings.ReplaceAll(esc, "  ", "&nbsp;&nbsp;")
		b.WriteString(esc)
	}
	return b.String()
}

// buildComposeEditorHTML 生成写信/回复原生富文本编辑器的完整 HTML 文档。
func buildComposeEditorHTML(session uint64, initialHTML, initialPlain string, dark, smartisan bool) string {
	nonce := generateEditorCSPNonce()
	csp := fmt.Sprintf(
		"default-src 'self' data: blob:; img-src 'self' data: blob: https: http:; style-src 'unsafe-inline'; connect-src 'self'; object-src 'none'; frame-src 'none'; base-uri 'none'; form-action 'none'; script-src 'nonce-%s';",
		nonce,
	)
	initBody := strings.TrimSpace(initialHTML)
	if initBody == "" {
		initBody = composeInitialPlainToHTML(initialPlain)
	}
	initJSON, _ := json.Marshal(initBody)

	repl := strings.NewReplacer(
		"__CSP__", csp,
		"__NONCE__", nonce,
		"__SESSION__", strconv.FormatUint(session, 10),
		"__DARK__", strconv.FormatBool(dark),
		"__SMARTISAN__", strconv.FormatBool(smartisan),
		"__INIT_HTML__", string(initJSON),
	)
	return repl.Replace(composeEditorDocTemplate)
}

const composeEditorDocTemplate = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="__CSP__">
<style>
  :root {
    --bg: #FFFFFF;
    --fg: #171717;
    --muted: #9CA3AF;
    --border: #D1D5DB;
    --subtle-bg: #F8FAFC;
    --accent: #2563EB;
    --quote-border: #C7D2FE;
    --code-bg: #F3F4F6;
  }
  html.dark {
    --bg: #1A1B1E;
    --fg: #E6E8EE;
    --muted: #7C8496;
    --border: #3A3F4B;
    --subtle-bg: #23252C;
    --accent: #60A5FA;
    --quote-border: #4F5B78;
    --code-bg: #262932;
  }
  html.dark.smartisan {
    --bg: #25262A;
    --subtle-bg: #2D2F36;
  }
  html, body {
    margin: 0;
    padding: 0;
    background: var(--bg);
    color: var(--fg);
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Microsoft YaHei", sans-serif;
    font-size: 14px;
    line-height: 1.7;
    -webkit-font-smoothing: antialiased;
    overflow: hidden;
  }
  #editor {
    min-height: 108px;
    padding: 2px 0 12px 0;
    outline: none;
    word-break: break-word;
    color: var(--fg);
    background: transparent;
    caret-color: var(--accent);
  }
  #editor:empty::before {
    content: attr(data-placeholder);
    color: var(--muted);
    pointer-events: none;
    display: block;
  }
  #editor p { margin: 0 0 6px 0; }
  #editor h1, #editor h2, #editor h3 { margin: 10px 0 6px 0; line-height: 1.38; }
  #editor h2 { font-size: 17px; font-weight: 600; }
  #editor a { color: var(--accent); text-decoration: underline; }
  #editor blockquote {
    margin: 8px 0;
    padding: 4px 12px;
    border-left: 3px solid var(--quote-border);
    color: var(--muted);
  }
  #editor pre {
    margin: 8px 0;
    padding: 10px 12px;
    background: var(--subtle-bg);
    border: 1px solid var(--border);
    border-radius: 6px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 12.5px;
    line-height: 1.55;
    white-space: pre-wrap;
  }
  #editor code {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 12.5px;
    background: var(--code-bg);
    padding: 1px 5px;
    border-radius: 4px;
  }
  #editor pre code { background: transparent; padding: 0; }
  #editor hr {
    border: none;
    border-top: 1px solid var(--border);
    margin: 12px 0;
  }
  #editor table {
    border-collapse: collapse;
    max-width: 100%;
    margin: 8px 0;
    font-size: 13.5px;
  }
  #editor td, #editor th {
    min-width: 36px;
    vertical-align: top;
    word-break: break-word;
  }
  #editor img {
    max-width: 100%;
    height: auto;
    border-radius: 6px;
    margin: 6px 0;
    display: inline-block;
  }
  #editor ul, #editor ol {
    margin: 6px 0;
    padding-left: 22px;
  }
</style>
</head>
<body>
<div id="editor" contenteditable="true" spellcheck="false" data-placeholder="撰写正文，输入 @ 可补全联系人，支持粘贴表格与截图…"></div>
<script nonce="__NONCE__">
(() => {
  const SESSION = __SESSION__;
  const editor = document.getElementById('editor');
  let lastRange = null;
  let lastH = -1;
  let syncTimer = null;

  function applyTheme(dark, smartisan) {
    document.documentElement.classList.toggle('dark', !!dark);
    document.documentElement.classList.toggle('smartisan', !!smartisan);
  }
  applyTheme(__DARK__, __SMARTISAN__);

  const ALLOWED_TAGS = new Set([
    'A','ABBR','B','BLOCKQUOTE','BR','CAPTION','CODE','COL','COLGROUP',
    'DEL','DIV','EM','FONT','H1','H2','H3','H4','H5','H6','HR','I','IMG',
    'LI','MARK','OL','P','PRE','S','SMALL','SPAN','STRIKE','STRONG','SUB',
    'SUP','TABLE','TBODY','TD','TFOOT','TH','THEAD','TR','U','UL'
  ]);
  const BLOCKED_SUBTREE = new Set([
    'SCRIPT','STYLE','META','LINK','TITLE','HEAD','IFRAME','OBJECT','EMBED',
    'APPLET','FORM','INPUT','BUTTON','SELECT','TEXTAREA','NOSCRIPT','SVG','MATH'
  ]);
  const INLINE_IMG_RE = /^(?:plume-mail:\/\/localhost)?\/inline-img\/([0-9a-f]{64})(?:[?#].*)?$/i;

  function isSafeURL(raw, allowInline) {
    if (!raw) return false;
    const s = raw.trim();
    if (!s) return false;
    const low = s.toLowerCase();
    if (low.startsWith('http://') || low.startsWith('https://') || low.startsWith('mailto:')) return true;
    if (allowInline && (low.startsWith('data:image/') || INLINE_IMG_RE.test(s))) return true;
    return false;
  }

  function cleanInlineStyle(rawStyle) {
    if (!rawStyle) return '';
    const parts = rawStyle.split(';');
    const kept = [];
    for (let i = 0; i < parts.length; i++) {
      const decl = parts[i].trim();
      if (!decl) continue;
      if (/expression\s*\(|javascript\s*:|vbscript\s*:|behavior\s*:|@import/i.test(decl)) continue;
      const idx = decl.indexOf(':');
      if (idx <= 0) continue;
      const prop = decl.slice(0, idx).trim().toLowerCase();
      const val = decl.slice(idx + 1).trim();
      if (!prop || !val) continue;
      if (prop.startsWith('--') || prop === 'position' || prop === 'z-index' || prop === 'user-select' || prop === '-webkit-user-select' || prop === 'outline' || prop === 'caret-color') {
        continue;
      }
      // 保留表格与常见富文本样式，过滤 Word/WebKit 冗余私有属性
      if (prop.startsWith('mso-') || prop.startsWith('-webkit-text-stroke')) continue;
      kept.push(prop + ': ' + val);
    }
    return kept.join('; ');
  }

  function tableHasExplicitBorder(tbl) {
    const bAttr = (tbl.getAttribute('border') || '').trim();
    if (bAttr && bAttr !== '0' && bAttr !== 'none') return true;
    const tblSt = (tbl.getAttribute('style') || '').toLowerCase();
    if (/border(?:-(?:top|right|bottom|left))?\s*:/.test(tblSt) && !/border\s*:\s*(?:none|0(?:px)?)\b/.test(tblSt)) {
      return true;
    }
    const cells = tbl.querySelectorAll('td, th');
    for (let i = 0; i < cells.length; i++) {
      const cst = (cells[i].getAttribute('style') || '').toLowerCase();
      if (/border(?:-(?:top|right|bottom|left))?\s*:/.test(cst) && !/border\s*:\s*(?:none|0(?:px)?)\b/.test(cst)) {
        return true;
      }
    }
    return false;
  }

  function ensureTableReadableStyles(root) {
    const tables = root.querySelectorAll('table');
    for (let i = 0; i < tables.length; i++) {
      const tbl = tables[i];
      if (!tbl.style.borderCollapse) tbl.style.borderCollapse = 'collapse';
      if (!tbl.style.maxWidth) tbl.style.maxWidth = '100%';
      const hasBorder = tableHasExplicitBorder(tbl);
      const cells = tbl.querySelectorAll('td, th');
      for (let j = 0; j < cells.length; j++) {
        const cell = cells[j];
        if (!hasBorder && !cell.style.border && !cell.style.borderTop && !cell.style.borderLeft) {
          cell.style.border = '1px solid #D1D5DB';
        }
        if (!cell.style.padding && !cell.style.paddingTop && !cell.style.paddingLeft) {
          cell.style.padding = '6px 10px';
        }
        if (!cell.style.verticalAlign) {
          cell.style.verticalAlign = 'top';
        }
      }
    }
  }

  function sanitizeNode(node, doc) {
    if (node.nodeType === 3) {
      return doc.createTextNode(node.nodeValue || '');
    }
    if (node.nodeType !== 1) return null;
    const tag = node.tagName.toUpperCase();
    if (BLOCKED_SUBTREE.has(tag)) return null;

    if (!ALLOWED_TAGS.has(tag)) {
      const frag = doc.createDocumentFragment();
      for (let i = 0; i < node.childNodes.length; i++) {
        const c = sanitizeNode(node.childNodes[i], doc);
        if (c) frag.appendChild(c);
      }
      return frag;
    }

    const el = doc.createElement(tag.toLowerCase());
    if (tag === 'A') {
      const href = node.getAttribute('href') || '';
      if (isSafeURL(href, false)) {
        el.setAttribute('href', href.trim());
        el.setAttribute('target', '_blank');
        el.setAttribute('rel', 'noopener noreferrer');
      }
    } else if (tag === 'IMG') {
      const plumeHash = (node.getAttribute('data-plume-img') || '').trim().toLowerCase();
      const rawSrc = (node.getAttribute('src') || '').trim();
      if (/^[0-9a-f]{64}$/.test(plumeHash)) {
        el.setAttribute('src', '/inline-img/' + plumeHash);
        el.setAttribute('data-plume-img', plumeHash);
      } else {
        const m = rawSrc.match(INLINE_IMG_RE);
        if (m) {
          const h = m[1].toLowerCase();
          el.setAttribute('src', '/inline-img/' + h);
          el.setAttribute('data-plume-img', h);
        } else if (isSafeURL(rawSrc, true)) {
          el.setAttribute('src', rawSrc);
        } else {
          return null;
        }
      }
      const alt = node.getAttribute('alt');
      if (alt) el.setAttribute('alt', alt);
      const w = node.getAttribute('width');
      if (w && /^\d+(?:px|%)?$/.test(w.trim())) el.setAttribute('width', w.trim());
    } else if (tag === 'TABLE') {
      ['border', 'cellpadding', 'cellspacing', 'width', 'align'].forEach((a) => {
        const v = node.getAttribute(a);
        if (v !== null && v.trim() !== '') el.setAttribute(a, v.trim());
      });
    } else if (tag === 'TD' || tag === 'TH') {
      ['colspan', 'rowspan', 'width', 'align', 'valign', 'bgcolor'].forEach((a) => {
        const v = node.getAttribute(a);
        if (v !== null && v.trim() !== '') el.setAttribute(a, v.trim());
      });
    } else if (tag === 'COL' || tag === 'COLGROUP') {
      ['span', 'width'].forEach((a) => {
        const v = node.getAttribute(a);
        if (v !== null && v.trim() !== '') el.setAttribute(a, v.trim());
      });
    } else if (tag === 'FONT') {
      const color = node.getAttribute('color');
      if (color) el.style.color = color.trim();
    }

    const st = cleanInlineStyle(node.getAttribute('style') || '');
    if (st) el.setAttribute('style', st);

    for (let i = 0; i < node.childNodes.length; i++) {
      const c = sanitizeNode(node.childNodes[i], doc);
      if (c) el.appendChild(c);
    }
    return el;
  }

  function sanitizePastedHTML(rawHTML) {
    const parser = new DOMParser();
    const parsed = parser.parseFromString(rawHTML, 'text/html');
    const out = document.createElement('div');
    if (parsed && parsed.body) {
      for (let i = 0; i < parsed.body.childNodes.length; i++) {
        const clean = sanitizeNode(parsed.body.childNodes[i], document);
        if (clean) out.appendChild(clean);
      }
    }
    ensureTableReadableStyles(out);
    return out.innerHTML;
  }

  function compressImageFile(file) {
    return new Promise((resolve) => {
      const reader = new FileReader();
      reader.onerror = () => resolve('');
      reader.onload = () => {
        const origDataURL = typeof reader.result === 'string' ? reader.result : '';
        if (!origDataURL.startsWith('data:image/')) {
          resolve('');
          return;
        }
        // GIF 动图直接保留原文件避免帧丢失；小图直接保留原画质
        if (file.type === 'image/gif' || file.size <= 700 * 1024) {
          resolve(origDataURL);
          return;
        }
        const img = new Image();
        img.onerror = () => resolve(origDataURL);
        img.onload = () => {
          try {
            const maxDim = 1920;
            let w = img.naturalWidth || img.width;
            let h = img.naturalHeight || img.height;
            if (w <= 0 || h <= 0) {
              resolve(origDataURL);
              return;
            }
            const resized = w > maxDim || h > maxDim;
            if (resized) {
              const scale = Math.min(maxDim / w, maxDim / h);
              w = Math.max(1, Math.round(w * scale));
              h = Math.max(1, Math.round(h * scale));
            }
            const cvs = document.createElement('canvas');
            cvs.width = w;
            cvs.height = h;
            const ctx = cvs.getContext('2d');
            if (!ctx) {
              resolve(origDataURL);
              return;
            }
            ctx.drawImage(img, 0, 0, w, h);
            const jpegURL = cvs.toDataURL('image/jpeg', 0.88);
            if (jpegURL && jpegURL.length < origDataURL.length * 0.85) {
              resolve(jpegURL);
            } else if (resized) {
              const pngURL = cvs.toDataURL('image/png');
              resolve(pngURL && pngURL.length < origDataURL.length ? pngURL : origDataURL);
            } else {
              resolve(origDataURL);
            }
          } catch (_) {
            resolve(origDataURL);
          }
        };
        img.src = origDataURL;
      };
      reader.readAsDataURL(file);
    });
  }

  function insertImageFile(file) {
    compressImageFile(file).then((dataURL) => {
      if (!dataURL) return;
      restoreSelection();
      const html = '<img src="' + dataURL + '" style="max-width:100%;height:auto;border-radius:6px;margin:6px 0;" alt="粘贴图片">';
      document.execCommand('insertHTML', false, html);
      saveSelection();
      scheduleSync(true);
    });
  }

  function saveSelection() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0) return;
    const r = sel.getRangeAt(0);
    if (editor.contains(r.commonAncestorContainer)) {
      lastRange = r.cloneRange();
    }
  }

  function restoreSelection() {
    editor.focus();
    const sel = window.getSelection();
    if (!sel) return;
    if (lastRange && editor.contains(lastRange.commonAncestorContainer)) {
      sel.removeAllRanges();
      sel.addRange(lastRange);
      return;
    }
    if (sel.rangeCount === 0 || !editor.contains(sel.getRangeAt(0).commonAncestorContainer)) {
      const r = document.createRange();
      r.selectNodeContents(editor);
      r.collapse(false);
      sel.removeAllRanges();
      sel.addRange(r);
    }
  }

  function serializePlain(container) {
    const out = [];
    function walk(node) {
      if (!node) return;
      if (node.nodeType === 3) {
        out.push(node.nodeValue || '');
        return;
      }
      if (node.nodeType !== 1) return;
      const tag = node.tagName;
      if (tag === 'BR') { out.push('\n'); return; }
      if (tag === 'HR') { out.push('\n---\n'); return; }
      if (tag === 'IMG') { out.push('[图片]'); return; }
      if (tag === 'TR') {
        const cols = [];
        for (let i = 0; i < node.children.length; i++) {
          const c = node.children[i];
          if (c.tagName === 'TD' || c.tagName === 'TH') {
            cols.push((c.innerText || c.textContent || '').replace(/\r\n?/g, '\n').replace(/\n+/g, ' ').trim());
          }
        }
        if (cols.length > 0) {
          out.push(cols.join('\t') + '\n');
          return;
        }
      }
      const isBlock = /^(P|DIV|LI|H[1-6]|BLOCKQUOTE|PRE|TABLE)$/.test(tag);
      if (isBlock && out.length > 0 && !/\n$/.test(out[out.length - 1])) out.push('\n');
      for (let i = 0; i < node.childNodes.length; i++) walk(node.childNodes[i]);
      if (isBlock && out.length > 0 && !/\n$/.test(out[out.length - 1])) out.push('\n');
    }
    walk(container);
    return out.join('').replace(/\u00a0/g, ' ').replace(/\u200b/g, '').replace(/\n{3,}/g, '\n\n').trim();
  }

  function getCaretMentionContext() {
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || !sel.isCollapsed) return '';
    const r = sel.getRangeAt(0);
    if (!editor.contains(r.startContainer)) return '';
    if (r.startContainer.nodeType === 3) {
      const before = (r.startContainer.nodeValue || '').slice(0, r.startOffset);
      return before.length > 120 ? before.slice(before.length - 120) : before;
    }
    return '';
  }

  function measureHeight() {
    const rect = editor.getBoundingClientRect();
    const h = Math.ceil(Math.max(rect.height, editor.scrollHeight, 108));
    if (h > 0 && h !== lastH) {
      lastH = h;
      document.title = 'plume-ed-h:' + SESSION + ':' + h;
    }
    return h;
  }

  function getSnapshot() {
    const rawHTML = editor.innerHTML;
    const plain = serializePlain(editor);
    const hasMedia = !!editor.querySelector('img, table, hr');
    const cleanHTML = (!plain && !hasMedia) ? '' : rawHTML;
    return {
      session: SESSION,
      html: cleanHTML,
      text: plain,
      mention: getCaretMentionContext(),
      height: measureHeight()
    };
  }

  function pushSyncNow() {
    const snap = getSnapshot();
    if (window.mygo && typeof window.mygo.call === 'function') {
      window.mygo.call('plumeCompose.Sync', snap).catch(() => {});
    }
  }

  function scheduleSync(immediate) {
    measureHeight();
    if (syncTimer) {
      clearTimeout(syncTimer);
      syncTimer = null;
    }
    if (immediate) {
      pushSyncNow();
      return;
    }
    syncTimer = setTimeout(() => {
      syncTimer = null;
      pushSyncNow();
    }, 60);
  }

  // 富文本粘贴：支持剪贴板截图、表格/Word/网页富文本 HTML、与 Shift 纯文本粘贴
  editor.addEventListener('paste', (e) => {
    if (!e.clipboardData) return;
    const htmlData = e.clipboardData.getData('text/html') || '';
    const plainData = e.clipboardData.getData('text/plain') || '';
    const items = e.clipboardData.items || [];
    const imageFiles = [];
    for (let i = 0; i < items.length; i++) {
      if (items[i].kind === 'file' && items[i].type && items[i].type.indexOf('image/') === 0) {
        const f = items[i].getAsFile();
        if (f) imageFiles.push(f);
      }
    }

    // 若存在图片文件，且没有包含文字/表格的富文本 HTML（排除仅包裹单张图片的 HTML），按截图/图片插入
    const htmlHasRichTextOrTable = htmlData && (
      /<table\b/i.test(htmlData) ||
      plainData.trim().length > 0
    );
    if (imageFiles.length > 0 && !htmlHasRichTextOrTable) {
      e.preventDefault();
      for (let i = 0; i < imageFiles.length; i++) {
        insertImageFile(imageFiles[i]);
      }
      return;
    }

    if (htmlData.trim() !== '') {
      e.preventDefault();
      const cleaned = sanitizePastedHTML(htmlData);
      if (cleaned.trim() !== '') {
        document.execCommand('insertHTML', false, cleaned);
      } else if (plainData) {
        document.execCommand('insertText', false, plainData);
      }
      saveSelection();
      scheduleSync(true);
      return;
    }

    // 纯文本粘贴默认放行后立即同步
    setTimeout(() => {
      saveSelection();
      scheduleSync(true);
    }, 0);
  });

  // 支持从外部直接拖入图片到正文
  editor.addEventListener('dragover', (e) => {
    if (e.dataTransfer && e.dataTransfer.types && Array.from(e.dataTransfer.types).includes('Files')) {
      e.preventDefault();
    }
  });
  editor.addEventListener('drop', (e) => {
    if (!e.dataTransfer || !e.dataTransfer.files || e.dataTransfer.files.length === 0) return;
    const imgs = [];
    for (let i = 0; i < e.dataTransfer.files.length; i++) {
      const f = e.dataTransfer.files[i];
      if (f && f.type && f.type.indexOf('image/') === 0) imgs.push(f);
    }
    if (imgs.length > 0) {
      e.preventDefault();
      for (let i = 0; i < imgs.length; i++) insertImageFile(imgs[i]);
    }
  });

  // 从编辑区复制内容到外部时，同步把私有 /inline-img/<hash> 转为通用 data URL 避免外贴裂图
  editor.addEventListener('copy', (e) => {
    if (!e.clipboardData) return;
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return;
    const range = sel.getRangeAt(0);
    if (!editor.contains(range.commonAncestorContainer)) return;
    const box = document.createElement('div');
    box.appendChild(range.cloneContents());
    const imgs = box.querySelectorAll('img');
    let touched = false;
    for (let i = 0; i < imgs.length; i++) {
      const cloneImg = imgs[i];
      const src = cloneImg.getAttribute('src') || '';
      const m = src.match(INLINE_IMG_RE);
      if (!m) continue;
      const hash = m[1].toLowerCase();
      cloneImg.setAttribute('data-plume-img', hash);
      const origImg = editor.querySelector('img[data-plume-img="' + hash + '"], img[src*="' + hash + '"]');
      if (origImg && origImg.complete && origImg.naturalWidth > 0) {
        try {
          const cvs = document.createElement('canvas');
          cvs.width = origImg.naturalWidth;
          cvs.height = origImg.naturalHeight;
          const ctx = cvs.getContext('2d');
          if (ctx) {
            ctx.drawImage(origImg, 0, 0);
            const url = cvs.toDataURL('image/png');
            if (url.startsWith('data:image/')) {
              cloneImg.setAttribute('src', url);
              touched = true;
            }
          }
        } catch (_) {}
      }
    }
    if (touched) {
      e.clipboardData.setData('text/html', box.innerHTML);
      e.clipboardData.setData('text/plain', serializePlain(box));
      e.preventDefault();
    }
  });

  // 键盘增强：Cmd/Ctrl+Enter 发送；表格内 Tab/Shift+Tab 切换单元格（末格 Tab 新增行）
  editor.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      const snap = getSnapshot();
      if (window.mygo && typeof window.mygo.call === 'function') {
        window.mygo.call('plumeCompose.Submit', snap).catch(() => {});
      }
      return;
    }
    if (e.key === 'Tab') {
      const sel = window.getSelection();
      if (sel && sel.rangeCount > 0) {
        const node = sel.anchorNode;
        const el = node && node.nodeType === 1 ? node : (node ? node.parentElement : null);
        const cell = el && el.closest ? el.closest('td, th') : null;
        if (cell) {
          e.preventDefault();
          const tbl = cell.closest('table');
          const cells = tbl ? Array.from(tbl.querySelectorAll('td, th')) : [];
          const idx = cells.indexOf(cell);
          if (idx >= 0) {
            const nextIdx = e.shiftKey ? idx - 1 : idx + 1;
            if (nextIdx >= 0 && nextIdx < cells.length) {
              const nr = document.createRange();
              nr.selectNodeContents(cells[nextIdx]);
              nr.collapse(false);
              sel.removeAllRanges();
              sel.addRange(nr);
            } else if (!e.shiftKey && tbl) {
              const row = cell.parentElement;
              const colCount = row ? row.children.length : 1;
              const newRow = document.createElement('tr');
              for (let c = 0; c < colCount; c++) {
                const td = document.createElement('td');
                const ref = row && row.children[c];
                td.style.border = (ref && ref.style.border) || '1px solid #D1D5DB';
                td.style.padding = (ref && ref.style.padding) || '6px 10px';
                td.innerHTML = '<br>';
                newRow.appendChild(td);
              }
              (row.parentElement || tbl).appendChild(newRow);
              const nr = document.createRange();
              nr.selectNodeContents(newRow.firstChild);
              nr.collapse(true);
              sel.removeAllRanges();
              sel.addRange(nr);
              scheduleSync(false);
            }
          }
          saveSelection();
        }
      }
    }
  });

  editor.addEventListener('input', () => { saveSelection(); scheduleSync(false); });
  editor.addEventListener('keyup', () => { saveSelection(); scheduleSync(false); });
  editor.addEventListener('mouseup', () => { saveSelection(); scheduleSync(false); });
  editor.addEventListener('blur', () => { saveSelection(); pushSyncNow(); });

  function execFormat(cmd, value) {
    restoreSelection();
    const sel = window.getSelection();
    const selectedText = sel ? sel.toString() : '';
    switch (cmd) {
      case 'h2': {
        const curBlock = (document.queryCommandValue('formatBlock') || '').toLowerCase();
        document.execCommand('formatBlock', false, curBlock === 'h2' ? 'div' : 'h2');
        break;
      }
      case 'bold':
        document.execCommand('bold', false);
        break;
      case 'italic':
        document.execCommand('italic', false);
        break;
      case 'strike':
        document.execCommand('strikeThrough', false);
        break;
      case 'code': {
        const text = selectedText || '代码';
        const esc = text.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
        document.execCommand('insertHTML', false, '<code style="font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12.5px;background:#F3F4F6;padding:1px 5px;border-radius:4px;">' + esc + '</code>&nbsp;');
        break;
      }
      case 'ul':
        document.execCommand('insertUnorderedList', false);
        break;
      case 'ol':
        document.execCommand('insertOrderedList', false);
        break;
      case 'todo': {
        const text = selectedText || '待办事项';
        const esc = text.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
        document.execCommand('insertHTML', false, '<div>☐ ' + esc + '</div>');
        break;
      }
      case 'quote': {
        const curBlock = (document.queryCommandValue('formatBlock') || '').toLowerCase();
        document.execCommand('formatBlock', false, curBlock === 'blockquote' ? 'div' : 'blockquote');
        break;
      }
      case 'codeblock': {
        const text = selectedText || '代码内容';
        const esc = text.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
        document.execCommand('insertHTML', false, '<pre style="margin:8px 0;padding:10px 12px;background:#F8FAFC;border:1px solid #E5E7EB;border-radius:6px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12.5px;white-space:pre-wrap;"><code>' + esc + '</code></pre><div><br></div>');
        break;
      }
      case 'link': {
        let href = (value || '').trim();
        if (!href && isSafeURL(selectedText, false)) {
          href = selectedText.trim();
        }
        if (href && isSafeURL(href, false)) {
          if (selectedText) {
            document.execCommand('createLink', false, href);
          } else {
            const escH = href.replace(/&/g,'&amp;').replace(/"/g,'&quot;').replace(/</g,'&lt;');
            document.execCommand('insertHTML', false, '<a href="' + escH + '" target="_blank" style="color:#2563EB;text-decoration:underline;">' + escH + '</a>&nbsp;');
          }
        } else {
          const label = selectedText || '链接文字';
          const escL = label.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
          document.execCommand('insertHTML', false, '<a href="https://" target="_blank" style="color:#2563EB;text-decoration:underline;">' + escL + '</a>&nbsp;');
          if (window.mygo && typeof window.mygo.call === 'function') {
            window.mygo.call('plumeCompose.Notify', '提示：先复制网址再点「链接」可直接套用超链接').catch(() => {});
          }
        }
        break;
      }
      case 'table': {
        const html = '<table style="border-collapse:collapse;width:100%;max-width:100%;margin:8px 0;font-size:13.5px;">' +
          '<thead><tr>' +
          '<th style="border:1px solid #D1D5DB;padding:6px 10px;background:#F8FAFC;text-align:left;font-weight:600;">列 1</th>' +
          '<th style="border:1px solid #D1D5DB;padding:6px 10px;background:#F8FAFC;text-align:left;font-weight:600;">列 2</th>' +
          '<th style="border:1px solid #D1D5DB;padding:6px 10px;background:#F8FAFC;text-align:left;font-weight:600;">列 3</th>' +
          '</tr></thead><tbody><tr>' +
          '<td style="border:1px solid #D1D5DB;padding:6px 10px;"><br></td>' +
          '<td style="border:1px solid #D1D5DB;padding:6px 10px;"><br></td>' +
          '<td style="border:1px solid #D1D5DB;padding:6px 10px;"><br></td>' +
          '</tr><tr>' +
          '<td style="border:1px solid #D1D5DB;padding:6px 10px;"><br></td>' +
          '<td style="border:1px solid #D1D5DB;padding:6px 10px;"><br></td>' +
          '<td style="border:1px solid #D1D5DB;padding:6px 10px;"><br></td>' +
          '</tr></tbody></table><div><br></div>';
        document.execCommand('insertHTML', false, html);
        break;
      }
      case 'hr':
        document.execCommand('insertHTML', false, '<hr style="border:none;border-top:1px solid #D1D5DB;margin:12px 0;"><div><br></div>');
        break;
      case 'clear':
        document.execCommand('removeFormat', false);
        break;
    }
    saveSelection();
    scheduleSync(true);
  }

  function applyMention(mentionText) {
    restoreSelection();
    const sel = window.getSelection();
    if (!sel || sel.rangeCount === 0) return;
    const r = sel.getRangeAt(0);
    if (r.startContainer.nodeType === 3) {
      const txt = r.startContainer.nodeValue || '';
      const before = txt.slice(0, r.startOffset);
      const atIdx = before.lastIndexOf('@');
      if (atIdx >= 0) {
        const repRange = document.createRange();
        repRange.setStart(r.startContainer, atIdx);
        repRange.setEnd(r.startContainer, r.startOffset);
        sel.removeAllRanges();
        sel.addRange(repRange);
      }
    }
    const esc = String(mentionText || '').replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;');
    document.execCommand('insertHTML', false, '<span style="color:#2563EB;font-weight:500;">' + esc + '</span>&nbsp;');
    saveSelection();
    scheduleSync(true);
  }

  const initHTML = __INIT_HTML__;
  if (initHTML) {
    editor.innerHTML = initHTML;
  }

  if (typeof ResizeObserver !== 'undefined') {
    new ResizeObserver(() => measureHeight()).observe(editor);
  }
  measureHeight();
  setTimeout(() => {
    measureHeight();
    if (initHTML) pushSyncNow();
  }, 30);

  window.__plumeEditor = {
    setTheme: applyTheme,
    exec: execFormat,
    applyMention: applyMention,
    snapshot: getSnapshot
  };
})();
</script>
</body>
</html>
`
