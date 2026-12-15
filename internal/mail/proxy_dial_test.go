package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
)

// startSilentListener 启动一个只接收 TCP 连接但不回写任何数据的监听端，用于模拟握手挂起与超时。
func startSilentListener(t *testing.T) (host string, port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听测试端口失败: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			// 保持连接打开但不响应，测试结束后随 listener 一并释放
			go func(conn net.Conn) {
				buf := make([]byte, 64)
				for {
					if _, rerr := conn.Read(buf); rerr != nil {
						_ = conn.Close()
						return
					}
				}
			}(c)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

func TestDialDirectMultiIPTLSOnce_TimeoutNoDeadlock(t *testing.T) {
	host, port := startSilentListener(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()

	start := time.Now()
	conn, err := dialDirectMultiIPTLSOnce(ctx, host, port, &tls.Config{ServerName: host})
	if conn != nil {
		_ = conn.Close()
		t.Fatal("预期超时失败，不应建立连接")
	}
	if err == nil {
		t.Fatal("预期返回超时错误")
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("超时后未及时返回（疑似死锁），耗时=%v", elapsed)
	}
}

func TestDialTLSWithResolvedProxy_TimeoutNoDeadlockAndDetailedError(t *testing.T) {
	// 1. 模拟直连挂起（静默端口）+ HTTP CONNECT 代理返回 200 后立刻 EOF 断开
	silentHost, silentPort := startSilentListener(t)

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动模拟代理失败: %v", err)
	}
	t.Cleanup(func() { _ = proxyLn.Close() })
	go func() {
		for {
			c, aerr := proxyLn.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, rerr := http.ReadRequest(br)
				if rerr != nil {
					return
				}
				_ = req.Body.Close()
				_, _ = conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				// 模拟代理节点限制 993 端口：收到 ClientHello 前或后立即断开
				_ = conn.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
				buf := make([]byte, 512)
				_, _ = conn.Read(buf)
			}(c)
		}
	}()

	proxyURL, _ := url.Parse("http://" + proxyLn.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	conn, derr := dialTLSWithResolvedProxy(ctx, silentHost, silentPort, &tls.Config{ServerName: silentHost}, proxyURL)
	if conn != nil {
		_ = conn.Close()
		t.Fatal("预期连接失败")
	}
	if derr == nil {
		t.Fatal("预期返回详细错误")
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("竞速超时未及时退出（疑似死锁），耗时=%v", elapsed)
	}
	msg := derr.Error()
	if !strings.Contains(msg, "直连失败") || !strings.Contains(msg, "代理(") {
		t.Fatalf("错误信息缺少直连或代理的具体失败原因: %s", msg)
	}
}

func TestDialTLSWithResolvedProxy_MailPortPreservesActualCauses(t *testing.T) {
	// 模拟代理拒绝 CONNECT 403，且直连端口无监听（connection refused）
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proxyLn.Close() })
	go func() {
		for {
			c, aerr := proxyLn.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				if req, rerr := http.ReadRequest(br); rerr == nil {
					_ = req.Body.Close()
					_, _ = conn.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n"))
				}
			}(c)
		}
	}()

	proxyURL, _ := url.Parse("http://user:secret@" + proxyLn.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// 验证邮件端口错误文案既保留具体原因（403 Forbidden + 直连失败），又不泄露代理密码
	err = formatCombinedDialError("imap.gmail.com:993", 993, true, []string{
		formatViaError("direct", proxyURL, errors.New("connection refused")),
		formatViaError("proxy", proxyURL, errors.New("代理拒绝 CONNECT imap.gmail.com:993: 403 Forbidden")),
	})
	msg := err.Error()
	if !strings.Contains(msg, "connection refused") || !strings.Contains(msg, "403 Forbidden") {
		t.Fatalf("邮件端口错误未保留具体原因: %s", msg)
	}
	if strings.Contains(msg, "secret") {
		t.Fatalf("错误消息不应泄露代理凭据: %s", msg)
	}
	if !strings.Contains(msg, "限制 993 邮件端口") {
		t.Fatalf("走代理失败时应包含邮件端口提示: %s", msg)
	}

	// 无代理时不应误报“代理节点限制端口”
	directOnlyErr := formatCombinedDialError("imap.gmail.com:993", 993, false, []string{
		formatViaError("direct", nil, context.DeadlineExceeded),
	})
	if strings.Contains(directOnlyErr.Error(), "代理节点") {
		t.Fatalf("无代理直连失败不应出现代理节点提示: %s", directOnlyErr.Error())
	}

	// TLS 握手阶段超时应保留“TLS 握手超时”而不是笼统折叠为“连接超时”
	tlsTimeoutDesc := describeDialErr(errors.Join(errors.New("TLS 握手失败"), context.DeadlineExceeded))
	if tlsTimeoutDesc != "TLS 握手超时" {
		t.Fatalf("TLS 握手超时文案不准确: %s", tlsTimeoutDesc)
	}

	// 验证真实调用 dialTLSWithResolvedProxy 对本地关闭端口+403代理立即返回双方错误
	_, derr := dialTLSWithResolvedProxy(ctx, "127.0.0.1", closedPort, &tls.Config{ServerName: "127.0.0.1"}, proxyURL)
	if derr == nil {
		t.Fatal("预期返回连接失败错误")
	}
	if !strings.Contains(derr.Error(), "直连失败") || !strings.Contains(derr.Error(), "403 Forbidden") {
		t.Fatalf("实际拨号错误应包含直连与代理双方详情，实际: %s", derr.Error())
	}
}

func TestDialSOCKS5_RespectsContextCancel(t *testing.T) {
	host, port := startSilentListener(t)
	proxyURL, _ := url.Parse("socks5://" + net.JoinHostPort(host, "1"))
	proxyURL.Host = net.JoinHostPort(host, itoa(port))

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()

	start := time.Now()
	conn, err := dialSOCKS5(ctx, proxyURL, "imap.gmail.com:993")
	if conn != nil {
		_ = conn.Close()
		t.Fatal("预期 SOCKS5 超时失败")
	}
	if err == nil {
		t.Fatal("预期返回超时错误")
	}
	var netErr net.Error
	if !errors.Is(err, context.DeadlineExceeded) && !(errors.As(err, &netErr) && netErr.Timeout()) {
		t.Fatalf("预期返回超时错误，实际: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1000*time.Millisecond {
		t.Fatalf("SOCKS5 握手未及时响应取消，耗时=%v", elapsed)
	}
}

func itoa(n int) string {
	return (&net.TCPAddr{Port: n}).String()[1:]
}

func TestDialTCPWithConfig_CustomHTTPConnectAndSOCKS5Auth(t *testing.T) {
	t.Cleanup(func() { netcfg.Set(netcfg.DefaultConfig()) })

	// 本地模拟目标服务：连上即回写 "IMAP-OK\r\n"
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = targetLn.Close() })
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.WriteString(conn, "IMAP-OK\r\n")
			}(c)
		}
	}()
	backendAddr := targetLn.Addr().String()

	// 1. 本地模拟带 Basic 认证的 HTTP CONNECT 代理，将 imap.gmail.test:993 转发到本地目标服务
	httpProxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = httpProxyLn.Close() })
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("mailuser:mailpass"))
	go func() {
		for {
			c, err := httpProxyLn.Accept()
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
				if req.Header.Get("Proxy-Authorization") != wantAuth {
					_, _ = io.WriteString(conn, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
					return
				}
				up, err := net.DialTimeout("tcp", backendAddr, 2*time.Second)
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
			}(c)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// 通过全局 custom HTTP 代理成功拨号到不可直连的 imap.gmail.test:993
	netcfg.Set(netcfg.ProxyConfig{
		Mode:           netcfg.ModeCustom,
		Address:        "http://" + httpProxyLn.Addr().String(),
		Username:       "mailuser",
		Password:       "mailpass",
		BypassDomestic: false,
	})
	conn, err := dialTCPWithProxy(ctx, "imap.gmail.test", 993)
	if err != nil {
		t.Fatalf("custom HTTP CONNECT 拨号失败: %v", err)
	}
	line, _ := bufio.NewReader(conn).ReadString('\n')
	_ = conn.Close()
	if line != "IMAP-OK\r\n" {
		t.Fatalf("经 HTTP 代理读取响应异常: %q", line)
	}

	// 2. 本地模拟带账密认证的 SOCKS5 代理
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socksLn.Close() })
	go func() {
		for {
			c, err := socksLn.Accept()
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
				_, _ = conn.Write([]byte{0x05, 0x02})
				ver := make([]byte, 2)
				if _, err := io.ReadFull(conn, ver); err != nil {
					return
				}
				ub := make([]byte, int(ver[1]))
				_, _ = io.ReadFull(conn, ub)
				pl := make([]byte, 1)
				_, _ = io.ReadFull(conn, pl)
				pb := make([]byte, int(pl[0]))
				_, _ = io.ReadFull(conn, pb)
				if string(ub) != "s5user" || string(pb) != "s5secret" {
					_, _ = conn.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = conn.Write([]byte{0x01, 0x00})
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

	netcfg.Set(netcfg.ProxyConfig{
		Mode:           netcfg.ModeCustom,
		Address:        "socks5://" + socksLn.Addr().String(),
		Username:       "s5user",
		Password:       "s5secret",
		BypassDomestic: true,
	})
	s5Conn, err := dialTCPWithProxy(ctx, "imap.gmail.test", 993)
	if err != nil {
		t.Fatalf("custom SOCKS5 拨号失败: %v", err)
	}
	s5Line, _ := bufio.NewReader(s5Conn).ReadString('\n')
	_ = s5Conn.Close()
	if s5Line != "IMAP-OK\r\n" {
		t.Fatalf("经 SOCKS5 代理读取响应异常: %q", s5Line)
	}

	// 3. direct 模式：即使配置了环境变量代理，也必须忽略代理纯直连，对不可达域名直接失败不走代理
	t.Setenv("ALL_PROXY", "http://"+httpProxyLn.Addr().String())
	netcfg.Set(netcfg.ProxyConfig{Mode: netcfg.ModeDirect})
	if u := resolveProxyURL("imap.gmail.test", 993); u != nil {
		t.Fatalf("direct 模式不应解析出任何代理，实际=%v", u)
	}
	directCtx, directCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer directCancel()
	if c, derr := dialTCPWithProxy(directCtx, "imap.gmail.test", 993); derr == nil {
		_ = c.Close()
		t.Fatal("direct 模式不应通过环境代理连上不可解析域名")
	}
}
