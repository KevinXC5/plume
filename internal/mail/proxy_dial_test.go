package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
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
