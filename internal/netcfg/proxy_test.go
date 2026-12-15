package netcfg

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeAndValidate(t *testing.T) {
	if got := NormalizeMode(""); got != ModeSystem {
		t.Fatalf("空模式应默认 system，实际=%q", got)
	}
	if got := NormalizeMode("UNKNOWN"); got != ModeSystem {
		t.Fatalf("未知模式应默认 system，实际=%q", got)
	}
	if got := NormalizeMode("DIRECT"); got != ModeDirect {
		t.Fatalf("DIRECT 规范化失败，实际=%q", got)
	}
	if got := NormalizeMode("custom"); got != ModeCustom {
		t.Fatalf("custom 规范化失败，实际=%q", got)
	}

	norm, u, err := NormalizeAddress("127.0.0.1:7890", SchemeHTTP)
	if err != nil || norm != "http://127.0.0.1:7890" || u.Host != "127.0.0.1:7890" {
		t.Fatalf("裸地址规范化失败: norm=%q u=%v err=%v", norm, u, err)
	}
	norm, _, err = NormalizeAddress("127.0.0.1:7891", SchemeSOCKS5)
	if err != nil || norm != "socks5://127.0.0.1:7891" {
		t.Fatalf("SOCKS5 裸地址规范化失败: norm=%q err=%v", norm, err)
	}
	norm, _, err = NormalizeAddress("socks5h://[::1]:1080", SchemeHTTP)
	if err != nil || norm != "socks5h://[::1]:1080" {
		t.Fatalf("IPv6 socks5h 地址规范化失败: norm=%q err=%v", norm, err)
	}

	for _, bad := range []string{
		"ftp://127.0.0.1:7890",
		"127.0.0.1",
		"127.0.0.1:0",
		"127.0.0.1:70000",
		"http://127.0.0.1:7890/extra",
		"http://127.0.0.1:7890?a=1",
	} {
		if _, _, err := NormalizeAddress(bad, SchemeHTTP); err == nil {
			t.Fatalf("非法地址 %q 应返回错误", bad)
		}
	}

	// 内嵌账密应自动提取到 Username/Password，同时 Address 剥离明文凭据
	cfg := ProxyConfig{
		Mode:    ModeCustom,
		Address: "socks5://alice:TopSecret123@127.0.0.1:7891",
	}.Normalize()
	if cfg.Address != "socks5://127.0.0.1:7891" {
		t.Fatalf("规范化后地址不应含账密，实际=%q", cfg.Address)
	}
	if cfg.Username != "alice" || cfg.Password != "TopSecret123" {
		t.Fatalf("未能提取内嵌账密: user=%q pass=%q", cfg.Username, cfg.Password)
	}
	if red := cfg.RedactedAddress(); strings.Contains(red, "TopSecret123") || !strings.Contains(red, "alice:***@127.0.0.1:7891") {
		t.Fatalf("脱敏展示异常: %q", red)
	}

	// custom 模式空地址必须报错；direct / system 空地址允许通过
	if err := (ProxyConfig{Mode: ModeCustom}).Validate(); err == nil {
		t.Fatal("custom 模式缺少地址应报错")
	}
	if err := (ProxyConfig{Mode: ModeDirect}).Validate(); err != nil {
		t.Fatalf("direct 模式不应报错: %v", err)
	}

	sc, hp := ParseSchemeAndHost("socks5://127.0.0.1:1080")
	if sc != SchemeSOCKS5 || hp != "127.0.0.1:1080" {
		t.Fatalf("ParseSchemeAndHost 结果异常: sc=%q hp=%q", sc, hp)
	}
	if built := BuildAddress(SchemeSOCKS5, "127.0.0.1:1080"); built != "socks5://127.0.0.1:1080" {
		t.Fatalf("BuildAddress 结果异常: %q", built)
	}
}

func TestResolveProxyModesAndLoopback(t *testing.T) {
	t.Cleanup(func() { Set(DefaultConfig()) })

	t.Setenv("ALL_PROXY", "http://127.0.0.1:9999")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("HTTP_PROXY", "")

	// direct 模式必须忽略环境变量与系统代理
	if u := ResolveProxyURLFor(ProxyConfig{Mode: ModeDirect}, "imap.gmail.com", 993); u != nil {
		t.Fatalf("direct 模式应返回 nil，实际=%v", u)
	}
	// custom 模式返回自定义代理
	customCfg := ProxyConfig{
		Mode:     ModeCustom,
		Address:  "socks5://127.0.0.1:7891",
		Username: "bob",
		Password: "pwd",
	}
	u := ResolveProxyURLFor(customCfg, "imap.gmail.com", 993)
	if u == nil || u.Scheme != "socks5" || u.Host != "127.0.0.1:7891" || u.User.Username() != "bob" {
		t.Fatalf("custom 模式解析异常: %v", u)
	}
	// 回环目标永远直连
	if u := ResolveProxyURLFor(customCfg, "127.0.0.1", 11434); u != nil {
		t.Fatalf("回环地址应直连，实际=%v", u)
	}
	if u := ResolveProxyURLFor(customCfg, "localhost", 11434); u != nil {
		t.Fatalf("localhost 应直连，实际=%v", u)
	}
	// system 模式识别环境代理
	sysU := ResolveProxyURLFor(ProxyConfig{Mode: ModeSystem}, "imap.gmail.com", 993)
	if sysU == nil || sysU.Host == "" {
		t.Fatalf("system 模式应读取代理，实际=%v", sysU)
	}
}

// startMockHTTPConnectProxy 启动支持可选 Basic 认证与可选转发目标的本地 HTTP CONNECT 代理。
func startMockHTTPConnectProxy(t *testing.T, expectUser, expectPass string, rejectTargets map[string]int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动模拟 HTTP 代理失败: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				_ = req.Body.Close()

				if expectUser != "" || expectPass != "" {
					want := "Basic " + base64.StdEncoding.EncodeToString([]byte(expectUser+":"+expectPass))
					if req.Header.Get("Proxy-Authorization") != want {
						_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
						return
					}
				}

				if code, deny := rejectTargets[req.Host]; deny {
					_, _ = io.WriteString(conn, "HTTP/1.1 "+http.StatusText(code)+"\r\nContent-Length: 0\r\n\r\n")
					if code == http.StatusForbidden {
						_, _ = io.WriteString(conn, "")
					}
					return
				}

				if req.Method == http.MethodConnect {
					up, err := net.DialTimeout("tcp", req.Host, 2*time.Second)
					if err != nil {
						_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
						return
					}
					defer up.Close()
					_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
					var wg sync.WaitGroup
					wg.Add(2)
					go func() { defer wg.Done(); _, _ = io.Copy(up, br) }()
					go func() { defer wg.Done(); _, _ = io.Copy(conn, up) }()
					wg.Wait()
					return
				}

				// 普通 HTTP 代理请求（用于验证 http.Transport 经 HTTP 代理转发）
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nvia-http-p")
			}(c)
		}
	}()
	return ln.Addr().String()
}

// startMockSOCKS5Proxy 启动支持可选用户名密码认证的本地 SOCKS5 代理。
func startMockSOCKS5Proxy(t *testing.T, expectUser, expectPass string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动模拟 SOCKS5 代理失败: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(conn, hdr); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(conn, methods); err != nil {
					return
				}
				needAuth := expectUser != "" || expectPass != ""
				if needAuth {
					hasUserPass := false
					for _, m := range methods {
						if m == 0x02 {
							hasUserPass = true
						}
					}
					if !hasUserPass {
						_, _ = conn.Write([]byte{0x05, 0xFF})
						return
					}
					_, _ = conn.Write([]byte{0x05, 0x02})
					ver := make([]byte, 2)
					if _, err := io.ReadFull(conn, ver); err != nil {
						return
					}
					uBuf := make([]byte, int(ver[1]))
					if _, err := io.ReadFull(conn, uBuf); err != nil {
						return
					}
					pLen := make([]byte, 1)
					if _, err := io.ReadFull(conn, pLen); err != nil {
						return
					}
					pBuf := make([]byte, int(pLen[0]))
					if _, err := io.ReadFull(conn, pBuf); err != nil {
						return
					}
					if string(uBuf) != expectUser || string(pBuf) != expectPass {
						_, _ = conn.Write([]byte{0x01, 0x01})
						return
					}
					_, _ = conn.Write([]byte{0x01, 0x00})
				} else {
					_, _ = conn.Write([]byte{0x05, 0x00})
				}

				reqHdr := make([]byte, 4)
				if _, err := io.ReadFull(conn, reqHdr); err != nil {
					return
				}
				var host string
				switch reqHdr[3] {
				case 0x03:
					l := make([]byte, 1)
					if _, err := io.ReadFull(conn, l); err != nil {
						return
					}
					hb := make([]byte, int(l[0]))
					if _, err := io.ReadFull(conn, hb); err != nil {
						return
					}
					host = string(hb)
				case 0x01:
					ipb := make([]byte, 4)
					if _, err := io.ReadFull(conn, ipb); err != nil {
						return
					}
					host = net.IP(ipb).String()
				default:
					_, _ = conn.Write([]byte{0x05, 0x08, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				pb := make([]byte, 2)
				if _, err := io.ReadFull(conn, pb); err != nil {
					return
				}
				port := int(pb[0])<<8 | int(pb[1])
				target := net.JoinHostPort(host, (&net.TCPAddr{Port: port}).String()[1:])
				up, err := net.DialTimeout("tcp", target, 2*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); _, _ = io.Copy(up, conn) }()
				go func() { defer wg.Done(); _, _ = io.Copy(conn, up) }()
				wg.Wait()
			}(c)
		}
	}()
	return ln.Addr().String()
}

func TestTestProxy_HTTPAndSOCKS5WithAuth(t *testing.T) {
	// 启动一个本地回显目标端口模拟远端服务器
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echoLn.Close() })
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	targetAddr := echoLn.Addr().String()

	httpProxyAddr := startMockHTTPConnectProxy(t, "u1", "p1", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// HTTP CONNECT 认证成功
	res, err := TestProxy(ctx, ProxyConfig{
		Mode:     ModeCustom,
		Address:  "http://" + httpProxyAddr,
		Username: "u1",
		Password: "p1",
	}, targetAddr)
	if err != nil || !res.OK {
		t.Fatalf("HTTP CONNECT 代理探测应成功: res=%+v err=%v", res, err)
	}

	// HTTP CONNECT 认证失败（且报错不泄露密码）
	_, err = TestProxy(ctx, ProxyConfig{
		Mode:     ModeCustom,
		Address:  "http://" + httpProxyAddr,
		Username: "u1",
		Password: "WrongSecretPassword",
	}, targetAddr)
	if err == nil || !strings.Contains(err.Error(), "认证") {
		t.Fatalf("HTTP 认证错误应返回明确提示，实际=%v", err)
	}
	if strings.Contains(err.Error(), "WrongSecretPassword") {
		t.Fatalf("错误信息不应泄露代理密码: %v", err)
	}

	// SOCKS5 认证成功
	socksAddr := startMockSOCKS5Proxy(t, "alice", "s5pass")
	res, err = TestProxy(ctx, ProxyConfig{
		Mode:     ModeCustom,
		Address:  "socks5://" + socksAddr,
		Username: "alice",
		Password: "s5pass",
	}, targetAddr)
	if err != nil || !res.OK {
		t.Fatalf("SOCKS5 代理探测应成功: res=%+v err=%v", res, err)
	}

	// SOCKS5 认证失败
	_, err = TestProxy(ctx, ProxyConfig{
		Mode:     ModeCustom,
		Address:  "socks5://" + socksAddr,
		Username: "alice",
		Password: "bad",
	}, targetAddr)
	if err == nil || !strings.Contains(err.Error(), "认证") {
		t.Fatalf("SOCKS5 认证错误应返回明确提示，实际=%v", err)
	}
}

func TestHTTPTransportFor_CustomAndDirect(t *testing.T) {
	// 1. 本地回环服务：无论 custom 配了什么不可达代理，访问 127.0.0.1 必须始终直连
	loopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "loop-ok")
	}))
	t.Cleanup(loopSrv.Close)

	badProxyCfg := ProxyConfig{
		Mode:    ModeCustom,
		Address: "http://127.0.0.1:1",
	}
	client := &http.Client{Transport: HTTPTransportFor(badProxyCfg, 2*time.Second), Timeout: 3 * time.Second}
	resp, err := client.Get(loopSrv.URL)
	if err != nil {
		t.Fatalf("回环地址应绕过自定义代理直连，实际失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "loop-ok" {
		t.Fatalf("回环响应异常: %q", string(body))
	}

	// 2. 自定义 HTTP 代理：访问非回环域名应命中代理（含 Basic 认证）
	httpProxyAddr := startMockHTTPConnectProxy(t, "userA", "passA", nil)
	httpCfg := ProxyConfig{
		Mode:     ModeCustom,
		Address:  "http://" + httpProxyAddr,
		Username: "userA",
		Password: "passA",
	}
	pClient := &http.Client{Transport: HTTPTransportFor(httpCfg, 2*time.Second), Timeout: 3 * time.Second}
	resp2, err := pClient.Get("http://example.invalid/ping")
	if err != nil {
		t.Fatalf("自定义 HTTP 代理请求失败: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(b2) != "via-http-p" {
		t.Fatalf("未命中模拟 HTTP 代理，实际=%q", string(b2))
	}

	// 3. 自定义 SOCKS5 代理：通过 SOCKS5 转发到 mock HTTP 后端
	// 使用非回环 Host 但实际监听在 127.0.0.1，通过自定义 SOCKS5 重写目标以验证走 SOCKS5 DialContext
	backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via-socks5-backend")
	}))
	t.Cleanup(backendSrv.Close)

	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socksLn.Close() })
	backendAddr := strings.TrimPrefix(backendSrv.URL, "http://")
	go func() {
		for {
			c, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(conn, hdr); err != nil {
					return
				}
				methods := make([]byte, int(hdr[1]))
				_, _ = io.ReadFull(conn, methods)
				_, _ = conn.Write([]byte{0x05, 0x00})
				reqHdr := make([]byte, 4)
				if _, err := io.ReadFull(conn, reqHdr); err != nil {
					return
				}
				if reqHdr[3] == 0x03 {
					l := make([]byte, 1)
					_, _ = io.ReadFull(conn, l)
					_, _ = io.CopyN(io.Discard, conn, int64(l[0])+2)
				}
				up, err := net.DialTimeout("tcp", backendAddr, 2*time.Second)
				if err != nil {
					return
				}
				defer up.Close()
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); _, _ = io.Copy(up, conn) }()
				go func() { defer wg.Done(); _, _ = io.Copy(conn, up) }()
				wg.Wait()
			}(c)
		}
	}()

	s5Client := &http.Client{
		Transport: HTTPTransportFor(ProxyConfig{
			Mode:    ModeCustom,
			Address: "socks5://" + socksLn.Addr().String(),
		}, 2*time.Second),
		Timeout: 3 * time.Second,
	}
	resp3, err := s5Client.Get("http://api.remote.test/v1")
	if err != nil {
		t.Fatalf("自定义 SOCKS5 代理 HTTP 请求失败: %v", err)
	}
	b3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if string(b3) != "via-socks5-backend" {
		t.Fatalf("未命中模拟 SOCKS5 代理，实际=%q", string(b3))
	}
}

func TestRuntimeConfigConcurrency(t *testing.T) {
	t.Cleanup(func() { Set(DefaultConfig()) })
	baseGen := Generation()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				Set(ProxyConfig{
					Mode:           ModeCustom,
					Address:        "http://127.0.0.1:7890",
					BypassDomestic: idx%2 == 0,
				})
				_ = Get()
			}
		}(i)
	}
	wg.Wait()
	if Generation() <= baseGen {
		t.Fatal("并发 Set 后 Generation 应递增")
	}
}
