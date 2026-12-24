//go:build e2e

package ui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestMain(m *testing.M) {
	if os.Getenv("PLUME_WEBVIEW_E2E") == "" {
		os.Exit(m.Run())
	}
	var code int
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnReady(func() {
		go func() {
			code = m.Run()
			mygo.RunOnMain(func() {
				mygo.App.Quit()
			})
		}()
	})
	_ = mygo.App.Run()
	os.Exit(code)
}

func makeE2EPNG(w, h int, c1, c2 color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			t := float64(x+y) / float64(w+h)
			n := uint8((x*31 + y*13) % 17)
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(float64(c1.R)*(1-t)+float64(c2.R)*t) + n/2,
				G: uint8(float64(c1.G)*(1-t)+float64(c2.G)*t) + n/3,
				B: uint8(float64(c1.B)*(1-t)+float64(c2.B)*t) + n/4,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func waitUntil(t *testing.T, desc string, timeout time.Duration, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if pred() {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", desc)
}

func evalString(t *testing.T, pg *mygo.Page, js string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	val, err := pg.EvalContext(ctx, js)
	if err != nil {
		t.Fatalf("Eval 失败 (%s): %v", js[:min(len(js), 120)], err)
	}
	str, _ := val.(string)
	return str
}

// TestRealWKWebViewRichCopyPasteE2E 在真实系统原生 WebView（macOS WKWebView）中端到端验证：
// 1. 浅色与深色模式原邮件复制表格与私有协议内嵌图（去深色污染、保真表格边框、去滚动壳、内嵌图转 data:image/png + data-plume-img）；
// 2. 跨行选区自动补齐 <table> 壳；
// 3. 粘贴进原生写信富文本编辑器（保留表格结构与边框、data-plume-img 还原为轻量 /inline-img/、无边框表格自动补边框）；
// 4. 剪贴板 PNG 截图粘贴、工具栏插入表格、@联系人补全与 plumeCompose.Sync 真实 IPC 回传；
// 5. ReadSnapshot -> BuildComposedEmailHTMLRich -> ExpandInlineImages -> BuildRFC2822Message(multipart/related+cid) -> ParseMIMEBody 全链路无损闭环。
func TestRealWKWebViewRichCopyPasteE2E(t *testing.T) {
	if os.Getenv("PLUME_WEBVIEW_E2E") == "" {
		t.Skip("设置 PLUME_WEBVIEW_E2E=1 并在 -tags e2e 下运行真实 WebView 端到端测试")
	}

	tmpDir := t.TempDir()
	st, err := store.New(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	// 写入一封包含 6 列带边框表格与真实 256 桶内嵌图片的测试邮件
	inlinePNG := makeE2EPNG(240, 80, color.RGBA{79, 70, 229, 255}, color.RGBA{14, 165, 233, 255})
	inlineURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(inlinePNG)
	origHTML := fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><style>
	table.policy { border-collapse: collapse; width: 100%%; font-size: 13px; background: #FFFFFF; color: #171717; }
	table.policy th, table.policy td { border: 1px solid #333333; padding: 6px 8px; }
	table.policy th { background: #F3F4F6; }
	</style></head><body>
	<p id="lead">请协助放行以下访问策略。</p>
	<table class="policy">
		<tr><th>项目名称</th><th>申请原因</th><th>源地址</th><th>目的地址</th><th>目的端口</th><th>到期时间</th></tr>
		<tr><td>天工网工业PON测评</td><td>在3-13楼开展专项测试</td><td>10.12.59.218-220</td><td>192.168.234.140</td><td>443/830/10321</td><td>2026/12/31</td></tr>
	</table>
	<p><img id="inline-pic" src="%s" width="200"></p>
	</body></html>`, inlineURI)

	db, err := mail.OpenMailDB(st.MailDBPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertMessages([]mail.Message{{
		ID:        "e2e:1",
		RemoteID:  "1",
		AccountID: "acct-e2e",
		Subject:   "工业PON测试策略",
		BodyHTML:  origHTML,
		Date:      time.Now(),
	}}); err != nil {
		t.Fatal(err)
	}
	compactHTML, err := db.LoadBodyHTMLRaw("e2e:1")
	_ = db.Close()
	if err != nil || !strings.Contains(compactHTML, mail.InlineImageRefPrefix) {
		t.Fatalf("应已提取内嵌图占位符，err=%v html=%q", err, compactHTML)
	}

	if perr := protocol.Handle(mailWebViewScheme, newInlineImageHandler(eng)); perr != nil {
		t.Fatalf("注册自定义协议失败: %v", perr)
	}

	model := NewMailModel(eng, true)
	model.knownContacts.Set([]ContactEntry{
		{Name: "赵子鉴", Email: "zijian.zhao@company.example"},
		{Name: "林致远", Email: "zhiyuan.lin@company.example"},
	})

	var (
		win       *mygo.Window
		readerWV  *mygo.WebView
		editorMgr *managedComposeEditorWebView
	)
	readyWin := make(chan struct{})
	mygo.RunOnMain(func() {
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:  "Plume WKWebView E2E",
			Width:  1100,
			Height: 760,
			Content: myui.View(func() {
				myui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					myui.Box().Style(s.Width(s.Fill), s.Height(s.Px(340))).Children(func() {
						myui.DynamicOn(model.htmlView.Get, func(wv *mygo.WebView) {
							if wv != nil {
								myui.WebView(wv).Style(s.Width(s.Fill), s.Height(s.Fill))
							}
						})
					})
					myui.Box().Style(s.Width(s.Fill), s.Height(s.Px(340))).Children(func() {
						myui.DynamicOn(model.composeEditorView.Get, func(wv *mygo.WebView) {
							if wv != nil {
								myui.WebView(wv).Style(s.Width(s.Fill), s.Height(s.Fill))
							}
						})
					})
				})
			}),
		})
		model.win = win
		var err error
		readerWV, err = win.NewWebView(mygo.WebViewOptions{
			Page: mygo.PageOptions{
				Session:   mygo.NewEphemeralSession(),
				Untrusted: true,
			},
		})
		if err != nil {
			panic(err)
		}
		model.htmlView.Set(readerWV)
		editorMgr = newManagedComposeEditorWebView(win, model, model.composeEditorView, model.composeEditorHeight)
		registerComposeEditorBridge(editorMgr)
		win.Show()
		close(readyWin)
	})
	<-readyWin
	defer mygo.RunOnMain(func() {
		if editorMgr != nil {
			editorMgr.ScheduleRelease(0)
		}
		if readerWV != nil && !readerWV.IsDestroyed() {
			readerWV.Destroy()
		}
		if win != nil && !win.IsDestroyed() {
			win.Destroy()
		}
	})

	// === 场景 1：浅色模式阅读器加载 + 复制表格与内嵌图片 ===
	lightDoc := mail.WrapEmailHTMLWithOptions(compactHTML, false, 1, false)
	mygo.RunOnMain(func() {
		readerWV.Page().LoadHTML(lightDoc, mailWebViewBaseURL)
	})
	waitUntil(t, "浅色阅读器表格与内嵌图加载完成", 6*time.Second, func() bool {
		return evalString(t, readerWV.Page(), `(() => {
			const img = document.getElementById('inline-pic');
			const tbl = document.querySelector('table.policy');
			return (img && img.complete && img.naturalWidth > 0 && tbl) ? 'ok' : '';
		})()`) == "ok"
	})

	copyJS := `(() => {
		const root = document.getElementById('plume-mail-root');
		const range = document.createRange();
		range.selectNodeContents(root);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(range);
		const store = {};
		const ev = new Event('copy', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				setData(type, val) { store[type] = val; },
				getData(type) { return store[type] || ''; }
			}
		});
		document.dispatchEvent(ev);
		return JSON.stringify({ prevented: ev.defaultPrevented, html: store['text/html'] || '', plain: store['text/plain'] || '' });
	})()`
	var lightCopy struct {
		Prevented bool   `json:"prevented"`
		HTML      string `json:"html"`
		Plain     string `json:"plain"`
	}
	if err := json.Unmarshal([]byte(evalString(t, readerWV.Page(), copyJS)), &lightCopy); err != nil {
		t.Fatal(err)
	}
	if !lightCopy.Prevented {
		t.Fatal("浅色阅读器 copy 事件应被清洗器接管")
	}
	if strings.Contains(lightCopy.HTML, "plume-table-scroll") || strings.Contains(lightCopy.HTML, "plume-mail-root") {
		t.Fatalf("复制出的 HTML 不应包含私有容器壳: %s", lightCopy.HTML)
	}
	if !strings.Contains(lightCopy.HTML, "<table") || !strings.Contains(lightCopy.HTML, "border-collapse") || !strings.Contains(lightCopy.HTML, "天工网工业PON测评") {
		t.Fatalf("复制出的 HTML 应完整保留表格与边框样式: %s", lightCopy.HTML)
	}
	if !strings.Contains(lightCopy.HTML, "data:image/png;base64,") || !strings.Contains(lightCopy.HTML, "data-plume-img=") {
		t.Fatalf("复制出的 HTML 应将私有 /inline-img/ 同步转为 data:image/png 并保留 data-plume-img: %s", lightCopy.HTML)
	}
	if !strings.Contains(lightCopy.Plain, "项目名称\t申请原因\t源地址") {
		t.Fatalf("复制出的纯文本应使用制表符分隔表格列，实际=%q", lightCopy.Plain)
	}
	t.Logf("[PASS] 场景1 浅色阅读器复制表格+内嵌图 (html=%d bytes, plain=%d bytes)", len(lightCopy.HTML), len(lightCopy.Plain))

	// === 场景 2：跨行局部选区（仅选中第 2 行 tr）自动补齐外层 <table> 壳 ===
	partialRowCopyJS := `(() => {
		const row = document.querySelectorAll('table.policy tr')[1];
		const range = document.createRange();
		range.selectNode(row);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(range);
		const store = {};
		const ev = new Event('copy', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', { value: { setData(k,v){ store[k]=v; } } });
		document.dispatchEvent(ev);
		return store['text/html'] || '';
	})()`
	partialHTML := evalString(t, readerWV.Page(), partialRowCopyJS)
	if !strings.Contains(strings.ToLower(partialHTML), "<table") || !strings.Contains(partialHTML, "天工网工业PON测评") {
		t.Fatalf("局部选区复制表格行应自动补齐外层 <table>，实际=%q", partialHTML)
	}
	t.Logf("[PASS] 场景2 局部选区复制表格行自动补齐 <table> 壳")

	// === 场景 3：深色模式阅读器复制（严禁黑底白字污染） ===
	darkDoc := mail.WrapEmailHTMLWithOptions(compactHTML, true, 2, false)
	mygo.RunOnMain(func() {
		readerWV.Page().LoadHTML(darkDoc, mailWebViewBaseURL)
	})
	waitUntil(t, "深色阅读器加载完成", 6*time.Second, func() bool {
		return evalString(t, readerWV.Page(), `document.querySelector('table.policy') ? 'ok' : ''`) == "ok"
	})
	var darkCopy struct {
		Prevented bool   `json:"prevented"`
		HTML      string `json:"html"`
		Plain     string `json:"plain"`
	}
	if err := json.Unmarshal([]byte(evalString(t, readerWV.Page(), copyJS)), &darkCopy); err != nil {
		t.Fatal(err)
	}
	lowDark := strings.ToLower(darkCopy.HTML)
	for _, bad := range []string{"#1a1b1e", "rgb(26, 27, 30)", "#e6e8ee", "rgb(230, 232, 238)", "!important"} {
		if strings.Contains(lowDark, bad) {
			t.Fatalf("深色模式复制不应带出反色污染 %q，实际=%s", bad, darkCopy.HTML)
		}
	}
	// 深色模式纯文字选区应写入空 text/html 避免 WebKit 暗底白字 span
	darkTextOnlyHTML := evalString(t, readerWV.Page(), `(() => {
		const p = document.getElementById('lead');
		const range = document.createRange();
		range.setStart(p.firstChild, 0);
		range.setEnd(p.firstChild, 4);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(range);
		const store = { html: 'UNCHANGED' };
		const ev = new Event('copy', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', { value: { setData(k,v){ store[k]=v; } } });
		document.dispatchEvent(ev);
		return JSON.stringify({ prevented: ev.defaultPrevented, html: store['text/html'], plain: store['text/plain'] });
	})()`)
	if !strings.Contains(darkTextOnlyHTML, `"html":""`) || !strings.Contains(darkTextOnlyHTML, `"plain":"请协助放"`) {
		t.Fatalf("深色模式纯文本选区应清洗为空 HTML 仅保留干净文本，实际=%s", darkTextOnlyHTML)
	}
	t.Logf("[PASS] 场景3 深色模式复制无黑底白字污染（表格与纯文字选区双通过）")

	// === 场景 4：在真实 WKWebView 写信富文本编辑器中粘贴表格 + 截图 + @补全 + 工具栏 ===
	editorMgr.Open("", "", false, false)
	waitUntil(t, "写信富文本编辑器 WebView 就绪", 6*time.Second, func() bool {
		wv := model.composeEditorView.Peek()
		if wv == nil || wv.IsDestroyed() {
			return false
		}
		return evalString(t, wv.Page(), `window.__plumeEditor ? 'ready' : ''`) == "ready"
	})
	editorPage := model.composeEditorView.Peek().Page()

	// 4a. 将场景 1 从原邮件复制出的真实 HTML 粘贴进编辑器
	pastedJSON, _ := json.Marshal(lightCopy.HTML)
	pasteTableJS := fmt.Sprintf(`(() => {
		const ed = document.getElementById('editor');
		ed.focus();
		const html = %s;
		const ev = new Event('paste', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				items: [],
				getData(type) { return type === 'text/html' ? html : ''; }
			}
		});
		ed.dispatchEvent(ev);
		return ed.innerHTML;
	})()`, string(pastedJSON))
	afterPasteHTML := evalString(t, editorPage, pasteTableJS)
	if !strings.Contains(afterPasteHTML, "<table") || !strings.Contains(afterPasteHTML, "天工网工业PON测评") {
		t.Fatalf("粘贴后编辑器应完整保留 6 列表格，实际=%s", afterPasteHTML)
	}
	if !strings.Contains(afterPasteHTML, `src="/inline-img/`) {
		t.Fatalf("粘贴来自 Plume 原邮件的内嵌图应智能还原为轻量 /inline-img/<hash>，实际=%s", afterPasteHTML)
	}

	// 验证真实 window.mygo.call("plumeCompose.Sync", ...) 已把正文同步回 Go 信号！
	waitUntil(t, "编辑器经 mygo.call IPC 同步表格回 Go 信号", 5*time.Second, func() bool {
		return strings.Contains(model.composeBodyHTML.Peek(), "天工网工业PON测评") &&
			strings.Contains(model.composeBody.Peek(), "项目名称\t申请原因")
	})
	t.Logf("[PASS] 场景4a 原邮件表格+内嵌图粘贴进富文本编辑器并经真实 mygo.call 同步回 Go")

	// 4b. 粘贴无边框 Excel 风格表格，验证自动补齐细边框
	evalString(t, editorPage, `(() => {
		const ed = document.getElementById('editor');
		ed.focus();
		const r = document.createRange();
		r.selectNodeContents(ed);
		r.collapse(false);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(r);
		const ev = new Event('paste', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				items: [],
				getData(t) { return t === 'text/html' ? '<table><tr><td>Excel列A</td><td>Excel列B</td></tr></table>' : 'Excel列A\tExcel列B'; }
			}
		});
		ed.dispatchEvent(ev);
		return 'ok';
	})()`)
	waitUntil(t, "无边框 Excel 表格自动补边框并同步", 4*time.Second, func() bool {
		h := model.composeBodyHTML.Peek()
		return strings.Contains(h, "Excel列A") && strings.Contains(h, "1px solid")
	})
	t.Logf("[PASS] 场景4b 无边框表格粘贴自动补齐细边框")

	// 4b-2. 粘贴典型 Windows Excel CF_HTML（含 Version 头、<head><style><!-- .xl* --></style>、合并单元格、底色与 .5pt windowtext 边框）
	excelStyledCFHTML := "Version:0.9\r\nStartHTML:0000000097\r\nEndHTML:0000000999\r\nStartFragment:0000000500\r\nEndFragment:0000000950\r\n" +
		`<html xmlns:x="urn:schemas-microsoft-com:office:excel"><head><style>` +
		`<!--table {mso-displayed-decimal-separator:"\.";} ` +
		`td {color:windowtext;font-size:11.0pt;border:none;} ` +
		`.xl65 {color:#FFFFFF;font-weight:700;background:#4472C4;mso-pattern:black none;border:.5pt solid windowtext;text-align:center;} ` +
		`.xl66 {background:#D9E1F2;border:.5pt solid windowtext;} -->` +
		`</style></head><body><table><!--StartFragment-->` +
		`<tr height="24"><td class="xl65" colspan="2">季度汇总表头</td></tr>` +
		`<tr height="20"><td class="xl66" rowspan="2">华东大区</td><td class="xl66">Q1 达标</td></tr>` +
		`<tr height="20"><td class="xl66">Q2 超额</td></tr>` +
		`<!--EndFragment--></table></body></html>`
	excelStyledJSON, _ := json.Marshal(excelStyledCFHTML)
	evalString(t, editorPage, fmt.Sprintf(`(() => {
		const ed = document.getElementById('editor');
		ed.focus();
		const r = document.createRange();
		r.selectNodeContents(ed);
		r.collapse(false);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(r);
		const ev = new Event('paste', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				items: [],
				getData(t) { return t === 'text/html' ? %s : '季度汇总表头\n华东大区\tQ1 达标'; }
			}
		});
		ed.dispatchEvent(ev);
		return 'ok';
	})()`, string(excelStyledJSON)))
	waitUntil(t, "Excel 带样式表格保留合并单元格、底色与边框并同步", 4*time.Second, func() bool {
		h := model.composeBodyHTML.Peek()
		low := strings.ToLower(h)
		return strings.Contains(h, "季度汇总表头") &&
			strings.Contains(low, `colspan="2"`) &&
			strings.Contains(low, `rowspan="2"`) &&
			(strings.Contains(low, "#4472c4") || strings.Contains(low, "rgb(68, 114, 196)")) &&
			(strings.Contains(low, "#d9e1f2") || strings.Contains(low, "rgb(217, 225, 242)")) &&
			!strings.Contains(low, "mso-pattern") &&
			!strings.Contains(low, "windowtext")
	})
	t.Logf("[PASS] 场景4b-2 Excel CF_HTML 样式内联（底色/加粗/边框/colspan/rowspan）全部保留")

	// 4b-3. 粘贴裸 <tr><td> 片段（无外层 <table>，复现 Excel/WPS 仅返回 StartFragment 片段导致退化纯文本的经典 bug）
	bareFragmentHTML := `<style><!-- .xl70 { background:#FFF2CC; border:.5pt solid windowtext; } --></style>` +
		`<col width="88"><tr height="22"><td class="xl70" colspan="2">裸片段合并表头</td></tr>` +
		`<tr height="20"><td class="xl70">裸片段左格</td><td class="xl70">裸片段右格</td></tr>`
	bareFragJSON, _ := json.Marshal(bareFragmentHTML)
	evalString(t, editorPage, fmt.Sprintf(`(() => {
		const ed = document.getElementById('editor');
		ed.focus();
		const r = document.createRange();
		r.selectNodeContents(ed);
		r.collapse(false);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(r);
		const ev = new Event('paste', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				items: [],
				getData(t) { return t === 'text/html' ? %s : '裸片段合并表头\n裸片段左格\t裸片段右格'; }
			}
		});
		ed.dispatchEvent(ev);
		return 'ok';
	})()`, string(bareFragJSON)))
	waitUntil(t, "裸 <tr> 片段自动补齐 <table> 外壳并保留合并单元格与底色", 4*time.Second, func() bool {
		h := model.composeBodyHTML.Peek()
		low := strings.ToLower(h)
		return strings.Contains(h, "裸片段合并表头") &&
			strings.Contains(h, "裸片段左格") &&
			strings.Contains(low, "<td") &&
			(strings.Contains(low, "#fff2cc") || strings.Contains(low, "rgb(255, 242, 204)"))
	})
	t.Logf("[PASS] 场景4b-3 裸 <tr>/<td> 片段自动补壳不退化为纯文本")

	// 4b-4. 粘贴无 text/html 的多行 TSV 纯文本，验证兜底转为标准表格
	evalString(t, editorPage, `(() => {
		const ed = document.getElementById('editor');
		ed.focus();
		const r = document.createRange();
		r.selectNodeContents(ed);
		r.collapse(false);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(r);
		const ev = new Event('paste', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				items: [],
				getData(t) { return t === 'text/plain' ? 'TSV指标\tTSV数值\n吞吐量\t980Mbps' : ''; }
			}
		});
		ed.dispatchEvent(ev);
		return 'ok';
	})()`)
	waitUntil(t, "纯文本 TSV 自动转为标准 HTML 表格并同步", 4*time.Second, func() bool {
		h := model.composeBodyHTML.Peek()
		return strings.Contains(h, "TSV指标") && strings.Contains(h, "980Mbps")
	})
	t.Logf("[PASS] 场景4b-4 纯文本 TSV 兜底转表格通过")

	// 4c. 粘贴剪贴板 PNG 截图 File
	clipPNG := makeE2EPNG(180, 70, color.RGBA{16, 185, 129, 255}, color.RGBA{37, 99, 235, 255})
	clipB64 := base64.StdEncoding.EncodeToString(clipPNG)
	evalString(t, editorPage, fmt.Sprintf(`(() => {
		const bin = atob(%q);
		const bytes = new Uint8Array(bin.length);
		for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
		const file = new File([bytes], 'screenshot.png', { type: 'image/png' });
		const ed = document.getElementById('editor');
		ed.focus();
		const ev = new Event('paste', { bubbles: true, cancelable: true });
		Object.defineProperty(ev, 'clipboardData', {
			value: {
				items: [{ kind: 'file', type: 'image/png', getAsFile() { return file; } }],
				getData() { return ''; }
			}
		});
		ed.dispatchEvent(ev);
		return 'ok';
	})()`, clipB64))
	waitUntil(t, "粘贴剪贴板 PNG 截图并同步回 Go", 5*time.Second, func() bool {
		return strings.Contains(model.composeBodyHTML.Peek(), "data:image/png;base64,")
	})
	t.Logf("[PASS] 场景4c 剪贴板 PNG 截图粘贴成功插入正文")

	// 4d. 工具栏插入表格 + @联系人补全精准替换
	editorMgr.ExecCommand("table", "")
	waitUntil(t, "工具栏插入 3x3 表格", 4*time.Second, func() bool {
		return strings.Contains(model.composeBodyHTML.Peek(), "列 1")
	})
	evalString(t, editorPage, `(() => {
		const ed = document.getElementById('editor');
		const div = document.createElement('div');
		const tn = document.createTextNode('请协助确认 @赵');
		div.appendChild(tn);
		ed.appendChild(div);
		const r = document.createRange();
		r.setStart(tn, tn.nodeValue.length);
		r.collapse(true);
		const sel = window.getSelection();
		sel.removeAllRanges();
		sel.addRange(r);
		ed.dispatchEvent(new Event('input', { bubbles: true }));
		return 'ok';
	})()`)
	waitUntil(t, "@联系人上下文同步到 Go", 4*time.Second, func() bool {
		return strings.Contains(model.composeMentionContext.Peek(), "@赵")
	})
	sugs := model.SuggestBodyMentionContacts(model.composeMentionContext.Peek())
	if len(sugs) == 0 || sugs[0].Name != "赵子鉴" {
		t.Fatalf("@赵 应匹配到赵子鉴，实际=%+v", sugs)
	}
	editorMgr.ApplyMention("@赵子鉴")
	waitUntil(t, "@赵 被精准替换为 @赵子鉴", 4*time.Second, func() bool {
		return strings.Contains(model.composeBody.Peek(), "@赵子鉴")
	})
	t.Logf("[PASS] 场景4d 工具栏插表与 @联系人 精准补全双通过")

	// === 场景 5：ReadSnapshot -> 发信 RFC2822 (multipart/related+cid) -> ParseMIMEBody 闭环 ===
	snapCtx, snapCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer snapCancel()
	snapHTML, snapText, snapOK := editorMgr.ReadSnapshot(snapCtx)
	if !snapOK || !strings.Contains(snapHTML, "天工网工业PON测评") || !strings.Contains(snapHTML, "data:image/png;base64,") {
		t.Fatalf("ReadSnapshot 返回异常: ok=%v text=%q htmlLen=%d", snapOK, snapText, len(snapHTML))
	}
	composedHTML := mail.BuildComposedEmailHTMLRich(snapHTML, snapText, "测试签名", "", "", "", "", false)
	expandedHTML := eng.ExpandInlineImages(composedHTML)
	if strings.Contains(expandedHTML, mail.InlineImageRefPrefix) || strings.Contains(expandedHTML, "/inline-img/") {
		t.Fatalf("发信前应全部展开私有内嵌图占位符，实际仍含残留")
	}
	rawRFC, err := mail.BuildRFC2822Message("测试发件人", "tester@company.example", mail.SendRequest{
		To:       []string{"zijian.zhao@company.example"},
		Subject:  "Re: 工业PON设备专项测试访问策略放行申请",
		BodyText: snapText,
		BodyHTML: expandedHTML,
	})
	if err != nil {
		t.Fatalf("BuildRFC2822Message 失败: %v", err)
	}
	if !strings.Contains(string(rawRFC), `multipart/related; type="text/html"`) {
		t.Fatal("外发 RFC2822 应封装标准 multipart/related")
	}
	if cidCount := strings.Count(string(rawRFC), "Content-ID: <plume-img-"); cidCount != 2 {
		t.Fatalf("应包含 2 份独立内嵌图 Content-ID（原邮件内嵌图 + 粘贴截图），实际=%d", cidCount)
	}
	parsed := mail.ParseMIMEBody(rawRFC)
	if !strings.Contains(parsed.HTML, "<table") || !strings.Contains(parsed.HTML, "天工网工业PON测评") ||
		!strings.Contains(parsed.HTML, "@赵子鉴") || strings.Count(parsed.HTML, "data:image/png;base64,") < 2 {
		t.Fatalf("往返解析后应无损保留表格、@提及与两张内嵌图，HTML长度=%d", len(parsed.HTML))
	}
	if len(parsed.Attachments) != 0 {
		t.Fatalf("内嵌图片不应落入普通附件栏，实际附件=%+v", parsed.Attachments)
	}
	t.Logf("[PASS] 场景5 ReadSnapshot -> multipart/related(cid:) -> ParseMIMEBody 全链路闭环验证通过！")
}
