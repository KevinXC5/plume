package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/KevinXC5/plume/internal/netcfg"
)

func TestDetectUnsubscribePriorityAndHTMLFallback(t *testing.T) {
	// 1. RFC 8058 One-Click 最高优先级
	u1 := DetectUnsubscribeFromContent(
		"<mailto:unsub@news.example.com?subject=unsubscribe>, <https://news.example.com/unsub/abc123>",
		"List-Unsubscribe=One-Click",
		`<a href="https://news.example.com/footer-unsub">Unsubscribe</a>`,
		"",
	)
	if u1.Method != UnsubscribeOneClick || u1.URL != "https://news.example.com/unsub/abc123" || u1.Source != "header" {
		t.Fatalf("应优先识别 RFC 8058 One-Click，实际=%+v", u1)
	}

	// 2. 无 One-Click 头但含 mailto: 时优先 mailto（可纯后台发信）
	u2 := DetectUnsubscribeFromContent(
		"<mailto:list-unsub@org.example.com?subject=Leave%20List>, <https://org.example.com/prefs>",
		"",
		"",
		"",
	)
	if u2.Method != UnsubscribeMailto || u2.Mailto != "list-unsub@org.example.com" || u2.MailtoSubject != "Leave List" || u2.FallbackURL != "https://org.example.com/prefs" {
		t.Fatalf("无 One-Click 时应优先识别 mailto，实际=%+v", u2)
	}

	// 3. 无邮件头时从 HTML 页脚精准提取中文退订链接，不误选隐私政策
	htmlBody := `<html><body>
		<p>本周精选内容推荐...</p>
		<footer>
			<a href="https://shop.example.com/privacy">隐私政策</a> |
			<a href="https://shop.example.com/resub">重新订阅</a> |
			<a href="https://shop.example.com/mail/unsub?uid=99">取消订阅</a>
		</footer>
	</body></html>`
	u3 := DetectUnsubscribeFromContent("", "", htmlBody, "")
	if u3.Method != UnsubscribeHTTP || u3.URL != "https://shop.example.com/mail/unsub?uid=99" || u3.Source != "body" {
		t.Fatalf("应从 HTML 页脚提取取消订阅链接，实际=%+v", u3)
	}

	// 4. 英文 Click here + URL 含 unsubscribe
	htmlEn := `<div><p>Don't want these emails? <a href="https://digest.example.com/opt-out?t=xyz">Click here</a>.</p></div>`
	u4 := DetectUnsubscribeFromContent("", "", htmlEn, "")
	if u4.Method != UnsubscribeHTTP || u4.URL != "https://digest.example.com/opt-out?t=xyz" {
		t.Fatalf("应识别英文 Click here 退订链接，实际=%+v", u4)
	}

	// 5. 普通个人邮件不应识别出退订入口
	u5 := DetectUnsubscribeFromContent("", "", `<p>明早 10 点开会，参考文档：<a href="https://docs.example.com/plan">项目计划</a></p>`, "")
	if u5.Available() {
		t.Fatalf("普通工作邮件不应识别出退订入口，实际=%+v", u5)
	}

	// 6. SSRF 校验必须拦截本机与内网地址
	for _, bad := range []string{
		"http://news.example.com/unsub",
		"https://127.0.0.1/unsub",
		"https://localhost/unsub",
		"https://localhost./unsub",
		"https://[::1]/unsub",
		"https://192.168.1.1/unsub",
		"https://10.0.0.5/unsub",
		"javascript:alert(1)",
	} {
		if _, err := ValidateUnsubscribeURL(bad); err == nil {
			t.Fatalf("不安全的退订地址 %q 应被拦截", bad)
		}
	}
}

func TestParseMIMEBodyExtractsListUnsubscribeHeaders(t *testing.T) {
	raw := []byte(
		"From: Weekly Digest <digest@example.com>\r\n" +
			"Subject: Weekly Tech News\r\n" +
			"List-Unsubscribe: <https://digest.example.com/oneclick?id=42>, <mailto:unsub@digest.example.com>\r\n" +
			"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
			"Hello subscribers!\r\n",
	)
	parsed := ParseMIMEBody(raw)
	if !strings.Contains(parsed.ListUnsubscribe, "https://digest.example.com/oneclick?id=42") {
		t.Fatalf("ParseMIMEBody 未解析 List-Unsubscribe 头，实际=%q", parsed.ListUnsubscribe)
	}
	if parsed.ListUnsubscribePost != "List-Unsubscribe=One-Click" {
		t.Fatalf("ParseMIMEBody 未解析 List-Unsubscribe-Post 头，实际=%q", parsed.ListUnsubscribePost)
	}
}

func TestUnsubscribeExecutionModes(t *testing.T) {
	prevAllow := allowLoopbackUnsubscribeForTest
	allowLoopbackUnsubscribeForTest = true
	defer func() { allowLoopbackUnsubscribeForTest = prevAllow }()

	var gotMethod, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oneclick":
			gotMethod = r.Method
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		case "/direct-done":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html><body><h1>您已成功退订本邮件列表</h1></body></html>"))
		case "/needs-confirm":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html><body><form method="post"><button type="submit">确认退订</button></form></body></html>`))
		case "/needs-login":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html><body><p>请先登录</p><input type="password" name="pwd"></body></html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var eng *Engine

	// 1. RFC 8058 POST One-Click
	res1 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m1"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    srv.URL + "/oneclick",
	})
	if res1.Status != UnsubscribeStatusDone || gotMethod != http.MethodPost || gotBody != "List-Unsubscribe=One-Click" {
		t.Fatalf("One-Click 退订失败: res=%+v method=%q body=%q", res1, gotMethod, gotBody)
	}

	// 2. 直接确认退订的 GET 页面
	res2 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m2"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    srv.URL + "/direct-done",
	})
	if res2.Status != UnsubscribeStatusDone {
		t.Fatalf("确认退订页面应返回 Done，实际=%+v", res2)
	}

	// 3. 带确认表单的页面应诚实返回 NeedsBrowser
	res3 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m3"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    srv.URL + "/needs-confirm",
	})
	if res3.Status != UnsubscribeStatusNeedsBrowser || res3.BrowserURL != srv.URL+"/needs-confirm" {
		t.Fatalf("带二次确认表单页面应返回 NeedsBrowser，实际=%+v", res3)
	}

	// 4. 带密码登录框的页面应返回 NeedsBrowser
	res4 := eng.UnsubscribeMessage(context.Background(), Message{ID: "m4"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    srv.URL + "/needs-login",
	})
	if res4.Status != UnsubscribeStatusNeedsBrowser {
		t.Fatalf("需要登录页面应返回 NeedsBrowser，实际=%+v", res4)
	}
}

// startTestHTTPConnectProxy 启动一个本地 HTTP CONNECT 代理，将所有目标隧道转发到 targetAddr。
func startTestHTTPConnectProxy(t *testing.T, targetAddr string) (proxyAddr string, hits *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen connect proxy: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	hits = &atomic.Int32{}
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(clientConn net.Conn) {
				defer clientConn.Close()
				br := bufio.NewReader(clientConn)
				req, rerr := http.ReadRequest(br)
				if rerr != nil || req.Method != http.MethodConnect {
					_, _ = io.WriteString(clientConn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
					return
				}
				hits.Add(1)
				up, derr := net.Dial("tcp", targetAddr)
				if derr != nil {
					_, _ = io.WriteString(clientConn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer up.Close()
				_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				done := make(chan struct{}, 2)
				go func() {
					_, _ = io.Copy(up, br)
					done <- struct{}{}
				}()
				go func() {
					_, _ = io.Copy(clientConn, up)
					done <- struct{}{}
				}()
				<-done
			}(c)
		}
	}()
	return ln.Addr().String(), hits
}

// startTestSOCKS5Proxy 启动一个本地无认证 SOCKS5 代理，将域名连接隧道转发到 targetAddr。
func startTestSOCKS5Proxy(t *testing.T, targetAddr string) (proxyAddr string, hits *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5 proxy: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	hits = &atomic.Int32{}
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(clientConn net.Conn) {
				defer clientConn.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(clientConn, hdr); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(clientConn, methods); err != nil {
					return
				}
				if _, err := clientConn.Write([]byte{0x05, 0x00}); err != nil {
					return
				}
				reqHdr := make([]byte, 4)
				if _, err := io.ReadFull(clientConn, reqHdr); err != nil || reqHdr[1] != 0x01 {
					return
				}
				switch reqHdr[3] {
				case 0x01:
					_, _ = io.CopyN(io.Discard, clientConn, 4+2)
				case 0x03:
					lb := make([]byte, 1)
					if _, err := io.ReadFull(clientConn, lb); err != nil {
						return
					}
					_, _ = io.CopyN(io.Discard, clientConn, int64(lb[0])+2)
				case 0x04:
					_, _ = io.CopyN(io.Discard, clientConn, 16+2)
				default:
					return
				}
				hits.Add(1)
				up, derr := net.Dial("tcp", targetAddr)
				if derr != nil {
					_, _ = clientConn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = clientConn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				done := make(chan struct{}, 2)
				go func() {
					_, _ = io.Copy(up, clientConn)
					done <- struct{}{}
				}()
				go func() {
					_, _ = io.Copy(clientConn, up)
					done <- struct{}{}
				}()
				<-done
			}(c)
		}
	}()
	return ln.Addr().String(), hits
}

func TestUnsubscribeWorksThroughLocalProxiesWithSSRFGuardEnabled(t *testing.T) {
	// 保持生产防 SSRF 开关开启（allowLoopbackUnsubscribeForTest = false），验证本地代理不再被误拦
	prevAllow := allowLoopbackUnsubscribeForTest
	prevTLS := unsubscribeTestTLSConfig
	prevSysProxy := unsubscribeSystemProxyFunc
	prevLookup := unsubscribeLookupIP
	prevCfg := netcfg.Get()
	allowLoopbackUnsubscribeForTest = false
	unsubscribeTestTLSConfig = &tls.Config{InsecureSkipVerify: true}
	defer func() {
		allowLoopbackUnsubscribeForTest = prevAllow
		unsubscribeTestTLSConfig = prevTLS
		unsubscribeSystemProxyFunc = prevSysProxy
		unsubscribeLookupIP = prevLookup
		netcfg.Set(prevCfg)
	}()

	var gotOneClickBody string
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oneclick":
			b, _ := io.ReadAll(r.Body)
			gotOneClickBody = string(b)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		case "/done":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html><body>You have been unsubscribed.</body></html>"))
		case "/redir-loopback":
			http.Redirect(w, r, "https://127.0.0.1/internal", http.StatusFound)
		case "/redir-http":
			http.Redirect(w, r, "http://unsub.example.test/plain", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tlsSrv.Close()

	httpProxyAddr, httpProxyHits := startTestHTTPConnectProxy(t, tlsSrv.Listener.Addr().String())
	socksProxyAddr, socksProxyHits := startTestSOCKS5Proxy(t, tlsSrv.Listener.Addr().String())

	var eng *Engine

	// 1. 自定义本地 HTTP 代理（127.0.0.1）执行 RFC 8058 One-Click 成功
	netcfg.Set(netcfg.ProxyConfig{
		Mode:    netcfg.ModeCustom,
		Address: "http://" + httpProxyAddr,
	})
	res1 := eng.UnsubscribeMessage(context.Background(), Message{ID: "p1"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    "https://unsub.example.test/oneclick",
	})
	if res1.Status != UnsubscribeStatusDone || gotOneClickBody != "List-Unsubscribe=One-Click" {
		t.Fatalf("经由本地 HTTP 代理执行 One-Click 退订应成功，实际=%+v body=%q", res1, gotOneClickBody)
	}
	if httpProxyHits.Load() != 1 {
		t.Fatalf("期望命中本地 HTTP 代理 1 次，实际=%d", httpProxyHits.Load())
	}

	// 2. 系统代理模式返回 http://127.0.0.1:... 执行 One-Click 成功（复现 macOS 系统代理 127.0.0.1:7890 场景）
	sysHTTPURL, _ := url.Parse("http://" + httpProxyAddr)
	unsubscribeSystemProxyFunc = func(req *http.Request) (*url.URL, error) {
		return sysHTTPURL, nil
	}
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeSystem})
	res2 := eng.UnsubscribeMessage(context.Background(), Message{ID: "p2"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    "https://unsub.example.test/oneclick",
	})
	if res2.Status != UnsubscribeStatusDone {
		t.Fatalf("系统代理模式下经由 127.0.0.1 代理执行退订应成功，实际=%+v", res2)
	}
	if httpProxyHits.Load() != 2 {
		t.Fatalf("期望系统代理模式累计命中本地代理 2 次，实际=%d", httpProxyHits.Load())
	}

	// 2.5 系统代理模式返回 socks5://127.0.0.1:... 时经由 SOCKS5 通道执行退订成功
	sysSocksURL, _ := url.Parse("socks5://" + socksProxyAddr)
	unsubscribeSystemProxyFunc = func(req *http.Request) (*url.URL, error) {
		return sysSocksURL, nil
	}
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeSystem})
	res2b := eng.UnsubscribeMessage(context.Background(), Message{ID: "p2b"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    "https://unsub.example.test/done",
	})
	if res2b.Status != UnsubscribeStatusDone {
		t.Fatalf("系统代理模式返回本地 SOCKS5 时执行退订应成功，实际=%+v", res2b)
	}
	if socksProxyHits.Load() != 1 {
		t.Fatalf("期望系统代理 SOCKS5 模式命中本地 SOCKS5 代理 1 次，实际=%d", socksProxyHits.Load())
	}

	// 2.6 系统代理模式返回 nil（如命中系统绕过列表）时回退带 DNS 防 SSRF 校验的直连路径
	unsubscribeSystemProxyFunc = func(req *http.Request) (*url.URL, error) {
		return nil, nil
	}
	unsubscribeLookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	res2c := eng.UnsubscribeMessage(context.Background(), Message{ID: "p2c"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    "https://rebind.example.test/oneclick",
	})
	if res2c.Status != UnsubscribeStatusFailed || !strings.Contains(res2c.Message, "已拦截") {
		t.Fatalf("系统代理未命中回退直连时，解析到 127.0.0.1 应被 SSRF 校验拦截，实际=%+v", res2c)
	}
	unsubscribeSystemProxyFunc = prevSysProxy
	unsubscribeLookupIP = prevLookup

	// 3. 自定义本地 SOCKS5 代理（127.0.0.1）执行 HTTP GET 退订成功
	netcfg.Set(netcfg.ProxyConfig{
		Mode:    netcfg.ModeCustom,
		Address: "socks5://" + socksProxyAddr,
	})
	res3 := eng.UnsubscribeMessage(context.Background(), Message{ID: "p3"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    "https://unsub.example.test/done",
	})
	if res3.Status != UnsubscribeStatusDone {
		t.Fatalf("经由本地 SOCKS5 代理执行退订应成功，实际=%+v", res3)
	}
	if socksProxyHits.Load() != 2 {
		t.Fatalf("期望自定义 SOCKS5 代理累计命中 2 次，实际=%d", socksProxyHits.Load())
	}

	// 4. 开启代理时仍必须拦截内网/本机退订目标与危险重定向
	netcfg.Set(netcfg.ProxyConfig{
		Mode:    netcfg.ModeCustom,
		Address: "http://" + httpProxyAddr,
	})
	beforeHits := httpProxyHits.Load()
	resBad := eng.UnsubscribeMessage(context.Background(), Message{ID: "p4"}, UnsubscribeInfo{
		Method: UnsubscribeOneClick,
		URL:    "https://127.0.0.1/unsub",
	})
	if resBad.Status != UnsubscribeStatusFailed || httpProxyHits.Load() != beforeHits {
		t.Fatalf("开启代理时本机退订地址必须直接被拦截且不发往代理，实际=%+v hits=%d->%d", resBad, beforeHits, httpProxyHits.Load())
	}

	resRedirLoop := eng.UnsubscribeMessage(context.Background(), Message{ID: "p5"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    "https://unsub.example.test/redir-loopback",
	})
	if resRedirLoop.Status != UnsubscribeStatusFailed {
		t.Fatalf("重定向到 127.0.0.1 的退订请求应被拦截，实际=%+v", resRedirLoop)
	}

	resRedirHTTP := eng.UnsubscribeMessage(context.Background(), Message{ID: "p6"}, UnsubscribeInfo{
		Method: UnsubscribeHTTP,
		URL:    "https://unsub.example.test/redir-http",
	})
	if resRedirHTTP.Status != UnsubscribeStatusFailed {
		t.Fatalf("降级重定向到明文 HTTP 的退订请求应被拦截，实际=%+v", resRedirHTTP)
	}
}

func TestSafeUnsubscribeDirectDialBlocksPrivateDNSAndPrefersValidatedIP(t *testing.T) {
	prevLookup := unsubscribeLookupIP
	defer func() { unsubscribeLookupIP = prevLookup }()

	// 1. DNS Rebinding 解析到内网或回环 IP 时必须拦截，不触发底层拨号
	for _, badIP := range []string{"127.0.0.1", "10.0.0.8", "192.168.1.9", "169.254.169.254", "::1"} {
		dialed := false
		unsubscribeLookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP(badIP)}}, nil
		}
		dialFn := safeUnsubscribeDirectDial(func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed = true
			return nil, errors.New("should not dial")
		})
		if _, err := dialFn(context.Background(), "tcp", "rebind.example.test:443"); err == nil || !strings.Contains(err.Error(), "已拦截") {
			t.Fatalf("解析到内网 IP %s 应被拦截，实际 err=%v", badIP, err)
		}
		if dialed {
			t.Fatalf("解析到内网 IP %s 不应触发底层拨号", badIP)
		}
	}

	// 2. 双栈解析返回公网 IPv6 + IPv4 时优先直接拨号已校验的公网 IPv4（避免二次解析 TOCTOU）
	unsubscribeLookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{
			{IP: net.ParseIP("2606:4700:4700::1111")},
			{IP: net.ParseIP("93.184.216.34")},
		}, nil
	}
	var gotAddr string
	sentinel := errors.New("mock dial ok")
	dialFn := safeUnsubscribeDirectDial(func(ctx context.Context, network, addr string) (net.Conn, error) {
		if gotAddr == "" {
			gotAddr = addr
		}
		return nil, sentinel
	})
	_, _ = dialFn(context.Background(), "tcp", "news.example.test:443")
	if gotAddr != "93.184.216.34:443" {
		t.Fatalf("期望直连优先拨号已校验的公网 IPv4 93.184.216.34:443，实际=%q", gotAddr)
	}
}

func TestUnwrapUnsubscribeErrStripsSensitiveURL(t *testing.T) {
	uErr := &url.Error{
		Op:  "Post",
		URL: "https://mailer.example.com/unsub?token=SUPER_SECRET_TOKEN_999&email=user@example.com",
		Err: errors.New("proxyconnect tcp: dial tcp 127.0.0.1:7890: connect: connection refused"),
	}
	got := unwrapUnsubscribeErr(uErr)
	if strings.Contains(got, "SUPER_SECRET_TOKEN_999") || strings.Contains(got, "user@example.com") {
		t.Fatalf("脱敏错误不应包含退订链接中的个人 token 或邮箱，实际=%q", got)
	}
	if !strings.Contains(got, "connection refused") {
		t.Fatalf("脱敏错误应保留底层网络原因，实际=%q", got)
	}
}
