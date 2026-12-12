package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

func isDomesticMailHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	domesticSuffixes := []string{
		"qq.com", "163.com", "126.com", "yeah.net", "188.com",
		"aliyun.com", "alimail.com", "sina.com", "sohu.com",
		"139.com", "189.cn", "wo.cn", "feishu.cn", "dingtalk.com",
	}
	for _, s := range domesticSuffixes {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

func resolveProxyURL(targetHost string, targetPort int) *url.URL {
	probeURL := &url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(targetHost, strconv.Itoa(targetPort)),
	}
	if tr := netproxy.Transport(); tr != nil && tr.Proxy != nil {
		if u, err := tr.Proxy(&http.Request{URL: probeURL}); err == nil && u != nil && u.Host != "" {
			return u
		}
	}
	for _, envKey := range []string{"ALL_PROXY", "all_proxy", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
			if u, err := url.Parse(raw); err == nil && u.Host != "" {
				return u
			}
		}
	}
	return nil
}

const (
	directAttemptTimeout = 8 * time.Second
	proxyAttemptTimeout  = 10 * time.Second
)

type tlsRaceResult struct {
	conn *tls.Conn
	err  error
	via  string
}

func drainTLSResults(ch chan tlsRaceResult, wg *sync.WaitGroup) {
	go func() {
		wg.Wait()
		close(ch)
		for extra := range ch {
			if extra.conn != nil {
				_ = extra.conn.Close()
			}
		}
	}()
}

func dialTCPWithProxy(ctx context.Context, host string, port int) (net.Conn, error) {
	return dialTCPWithResolvedProxy(ctx, host, port, resolveProxyURL(host, port))
}

func dialTCPWithResolvedProxy(ctx context.Context, host string, port int, proxyURL *url.URL) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialDirect := func(c context.Context) (net.Conn, error) {
		d := &net.Dialer{Timeout: directAttemptTimeout, KeepAlive: 30 * time.Second}
		return d.DialContext(c, "tcp", addr)
	}
	conn, err := dialDirect(ctx)
	if err == nil || proxyURL == nil {
		return conn, err
	}
	pconn, perr := dialThroughProxy(ctx, proxyURL, addr)
	if perr == nil {
		return pconn, nil
	}
	return nil, formatCombinedDialError(addr, port, true, []string{
		formatViaError("direct", proxyURL, err),
		formatViaError("proxy", proxyURL, perr),
	})
}

// dialDirectMultiIPTLS 对同一域名解析出的多个 IP（同时兼容 IPv4 与 IPv6，IPv4 优先，最多取 4 个）
// 执行并发 TLS 握手竞速；遇到单次瞬时丢包时自动短退避重试一次，大幅提升 Gmail 等海外域名直连成功率。
func dialDirectMultiIPTLS(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	conn, err := dialDirectMultiIPTLSAttempt(ctx, host, port, tlsCfg)
	if err == nil || ctx.Err() != nil {
		return conn, err
	}
	// 仅在剩余时间充裕时快速退避重试一轮（防偶发单次 SYN 丢包）
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 6*time.Second {
		t := time.NewTimer(350 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, err
		case <-t.C:
		}
		if retryConn, retryErr := dialDirectMultiIPTLSAttempt(ctx, host, port, tlsCfg); retryErr == nil {
			return retryConn, nil
		} else if retryErr != nil && !errors.Is(retryErr, context.DeadlineExceeded) && !errors.Is(retryErr, context.Canceled) {
			err = retryErr
		}
	}
	return nil, err
}

func dialDirectMultiIPTLSAttempt(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	attemptCtx, cancelAttempt := context.WithTimeout(ctx, directAttemptTimeout)
	defer cancelAttempt()
	return dialDirectMultiIPTLSOnce(attemptCtx, host, port, tlsCfg)
}

func dialDirectMultiIPTLSOnce(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	portStr := strconv.Itoa(port)
	lookupCtx, cancelLookup := context.WithTimeout(ctx, 4*time.Second)
	rawIPs, err := net.DefaultResolver.LookupIP(lookupCtx, "ip", host)
	cancelLookup()
	if err != nil || len(rawIPs) == 0 {
		// 退回标准域名直连
		d := &net.Dialer{Timeout: directAttemptTimeout, KeepAlive: 30 * time.Second}
		raw, derr := d.DialContext(ctx, "tcp", net.JoinHostPort(host, portStr))
		if derr != nil {
			return nil, derr
		}
		tc := tls.Client(raw, tlsCfg.Clone())
		if herr := tc.HandshakeContext(ctx); herr != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("TLS 握手失败: %w", herr)
		}
		return tc, nil
	}

	// 去重并按 IPv4 优先、IPv6 补充排列，最多并发 4 个地址竞速
	var v4, v6 []net.IP
	seen := map[string]bool{}
	for _, ip := range rawIPs {
		key := ip.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if ip.To4() != nil {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	ips := append(v4, v6...)
	limit := min(len(ips), 4)
	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan tlsRaceResult, limit)
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		target := net.JoinHostPort(ips[i].String(), portStr)
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			d := &net.Dialer{Timeout: directAttemptTimeout, KeepAlive: 30 * time.Second}
			raw, derr := d.DialContext(raceCtx, "tcp", addr)
			if derr != nil {
				ch <- tlsRaceResult{err: derr, via: addr}
				return
			}
			tc := tls.Client(raw, tlsCfg.Clone())
			if herr := tc.HandshakeContext(raceCtx); herr != nil {
				_ = raw.Close()
				ch <- tlsRaceResult{err: fmt.Errorf("TLS 握手失败 (%s): %w", addr, herr), via: addr}
				return
			}
			select {
			case ch <- tlsRaceResult{conn: tc, via: addr}:
			case <-raceCtx.Done():
				_ = tc.Close()
				ch <- tlsRaceResult{err: raceCtx.Err(), via: addr}
			}
		}(target)
	}

	var lastErr error
	for i := 0; i < limit; i++ {
		select {
		case r := <-ch:
			if r.err == nil && r.conn != nil {
				cancel()
				drainTLSResults(ch, &wg)
				return r.conn, nil
			}
			if r.err != nil {
				lastErr = r.err
			}
		case <-raceCtx.Done():
			drainTLSResults(ch, &wg)
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, raceCtx.Err()
		}
	}
	return nil, lastErr
}

// dialTLSWithProxy 在完整 TLS 握手层执行多 IP 直连与代理隧道竞速（Happy Eyeballs）。
func dialTLSWithProxy(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	return dialTLSWithResolvedProxy(ctx, host, port, tlsCfg, resolveProxyURL(host, port))
}

func dialTLSWithResolvedProxy(ctx context.Context, host string, port int, tlsCfg *tls.Config, proxyURL *url.URL) (*tls.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	if proxyURL == nil || isDomesticMailHost(host) {
		tc, err := dialDirectMultiIPTLS(ctx, host, port, tlsCfg)
		if err == nil || proxyURL == nil {
			if err != nil {
				return nil, formatCombinedDialError(addr, port, false, []string{formatViaError("direct", nil, err)})
			}
			return tc, nil
		}
		pCtx, pCancel := context.WithTimeout(ctx, proxyAttemptTimeout)
		defer pCancel()
		raw, perr := dialThroughProxy(pCtx, proxyURL, addr)
		if perr != nil {
			return nil, formatCombinedDialError(addr, port, true, []string{
				formatViaError("direct", proxyURL, err),
				formatViaError("proxy", proxyURL, perr),
			})
		}
		ptc := tls.Client(raw, tlsCfg.Clone())
		if herr := ptc.HandshakeContext(pCtx); herr != nil {
			_ = raw.Close()
			return nil, formatCombinedDialError(addr, port, true, []string{
				formatViaError("direct", proxyURL, err),
				formatViaError("proxy", proxyURL, fmt.Errorf("TLS 握手失败: %w", herr)),
			})
		}
		return ptc, nil
	}

	dialProxyTLS := func(c context.Context) (*tls.Conn, error) {
		pCtx, pCancel := context.WithTimeout(c, proxyAttemptTimeout)
		defer pCancel()
		raw, err := dialThroughProxy(pCtx, proxyURL, addr)
		if err != nil {
			return nil, err
		}
		tc := tls.Client(raw, tlsCfg.Clone())
		if err := tc.HandshakeContext(pCtx); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("TLS 握手失败: %w", err)
		}
		return tc, nil
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan tlsRaceResult, 2)
	var wg sync.WaitGroup
	launch := func(via string, fn func(context.Context) (*tls.Conn, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := fn(raceCtx)
			if err != nil {
				ch <- tlsRaceResult{err: err, via: via}
				return
			}
			select {
			case ch <- tlsRaceResult{conn: c, via: via}:
			case <-raceCtx.Done():
				_ = c.Close()
				ch <- tlsRaceResult{err: raceCtx.Err(), via: via}
			}
		}()
	}

	launch("direct", func(c context.Context) (*tls.Conn, error) {
		return dialDirectMultiIPTLS(c, host, port, tlsCfg)
	})
	launch("proxy", dialProxyTLS)

	var errs []string
	got := map[string]bool{}
	for range 2 {
		select {
		case r := <-ch:
			got[r.via] = true
			if r.err == nil && r.conn != nil {
				cancel()
				drainTLSResults(ch, &wg)
				return r.conn, nil
			}
			if r.err != nil {
				errs = append(errs, formatViaError(r.via, proxyURL, r.err))
			}
		case <-raceCtx.Done():
			drainTLSResults(ch, &wg)
			for _, via := range []string{"direct", "proxy"} {
				if !got[via] {
					errs = append(errs, formatViaError(via, proxyURL, raceCtx.Err()))
				}
			}
			return nil, formatCombinedDialError(addr, port, true, errs)
		}
	}
	return nil, formatCombinedDialError(addr, port, true, errs)
}

func formatViaError(via string, proxyURL *url.URL, err error) string {
	detail := describeDialErr(err)
	if via == "proxy" {
		if proxyURL != nil && proxyURL.Host != "" {
			return fmt.Sprintf("代理(%s)失败: %s", proxyURL.Host, detail)
		}
		return fmt.Sprintf("代理失败: %s", detail)
	}
	return fmt.Sprintf("直连失败: %s", detail)
}

func describeDialErr(err error) string {
	if err == nil {
		return "未知错误"
	}
	if errors.Is(err, io.EOF) {
		return fmt.Sprintf("连接被远端断开 (%v)", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if strings.Contains(err.Error(), "TLS 握手") {
			return "TLS 握手超时"
		}
		return "连接超时"
	}
	if errors.Is(err, context.Canceled) {
		return "连接已取消"
	}
	return err.Error()
}

func formatCombinedDialError(addr string, port int, usedProxy bool, errs []string) error {
	reason := strings.Join(errs, "；")
	if reason == "" {
		reason = "连接超时"
	}
	if usedProxy && (port == 993 || port == 465 || port == 587) {
		return fmt.Errorf("无法连接 %s：%s（提示：部分代理节点会限制 %d 邮件端口，可切换允许邮件端口的节点或检查网络）", addr, reason, port)
	}
	return fmt.Errorf("无法连接 %s：%s", addr, reason)
}

func dialThroughProxy(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	scheme := strings.ToLower(proxyURL.Scheme)
	switch scheme {
	case "socks5", "socks5h":
		return dialSOCKS5(ctx, proxyURL, targetAddr)
	default:
		return dialHTTPConnect(ctx, proxyURL, targetAddr)
	}
}

func bindProxyHandshakeCtx(ctx context.Context, conn net.Conn) func() bool {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	}
	return context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
}

func dialHTTPConnect(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	stopWatch := bindProxyHandshakeCtx(ctx, conn)
	finishErr := func(e error) error {
		stopWatch()
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return e
	}

	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: PlumeMail/0.1\r\n", targetAddr, targetAddr)
	if proxyURL.User != nil {
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("\r\n")

	if _, err := io.WriteString(conn, b.String()); err != nil {
		return nil, finishErr(err)
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, finishErr(fmt.Errorf("读取代理 CONNECT 响应失败: %w", err))
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, finishErr(fmt.Errorf("代理拒绝 CONNECT %s: %s", targetAddr, resp.Status))
	}

	if !stopWatch() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func dialSOCKS5(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, err
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return nil, fmt.Errorf("无效端口: %s", portStr)
	}

	d := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	stopWatch := bindProxyHandshakeCtx(ctx, conn)
	finishErr := func(e error) error {
		stopWatch()
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return e
	}

	hasAuth := proxyURL.User != nil
	if hasAuth {
		_, err = conn.Write([]byte{0x05, 0x02, 0x00, 0x02})
	} else {
		_, err = conn.Write([]byte{0x05, 0x01, 0x00})
	}
	if err != nil {
		return nil, finishErr(err)
	}

	methodResp := make([]byte, 2)
	if _, err := io.ReadFull(conn, methodResp); err != nil {
		return nil, finishErr(err)
	}
	if methodResp[0] != 0x05 || methodResp[1] == 0xFF {
		return nil, finishErr(errors.New("SOCKS5 代理握手被拒绝"))
	}
	switch methodResp[1] {
	case 0x00:
		// 无需认证
	case 0x02:
		if proxyURL.User == nil {
			return nil, finishErr(errors.New("SOCKS5 代理要求用户名密码认证但未配置凭据"))
		}
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		if len(user) > 255 || len(pass) > 255 {
			return nil, finishErr(errors.New("SOCKS5 代理用户名或密码超过 255 字节上限"))
		}
		req := make([]byte, 0, 3+len(user)+len(pass))
		req = append(req, 0x01, byte(len(user)))
		req = append(req, user...)
		req = append(req, byte(len(pass)))
		req = append(req, pass...)
		if _, err := conn.Write(req); err != nil {
			return nil, finishErr(err)
		}
		authResp := make([]byte, 2)
		if _, err := io.ReadFull(conn, authResp); err != nil || authResp[1] != 0x00 {
			return nil, finishErr(errors.New("SOCKS5 认证失败"))
		}
	default:
		return nil, finishErr(fmt.Errorf("SOCKS5 代理返回不支持的认证方式 (method=0x%02x)", methodResp[1]))
	}

	if len(host) == 0 || len(host) > 255 {
		return nil, finishErr(errors.New("SOCKS5 目标主机名长度非法"))
	}
	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00, 0x03, byte(len(host)))
	req = append(req, host...)
	req = append(req, byte(portNum>>8), byte(portNum&0xff))
	if _, err := conn.Write(req); err != nil {
		return nil, finishErr(err)
	}

	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, finishErr(err)
	}
	if hdr[1] != 0x00 {
		return nil, finishErr(fmt.Errorf("SOCKS5 连接目标失败 (rep=%d)", hdr[1]))
	}
	switch hdr[3] {
	case 0x01:
		_, err = io.CopyN(io.Discard, conn, 4+2)
	case 0x03:
		lenBuf := make([]byte, 1)
		if _, err = io.ReadFull(conn, lenBuf); err == nil {
			_, err = io.CopyN(io.Discard, conn, int64(lenBuf[0])+2)
		}
	case 0x04:
		_, err = io.CopyN(io.Discard, conn, 16+2)
	}
	if err != nil {
		return nil, finishErr(err)
	}

	if !stopWatch() {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }
