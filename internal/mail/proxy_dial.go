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

func dialTCPWithProxy(ctx context.Context, host string, port int) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	proxyURL := resolveProxyURL(host, port)
	dialDirect := func(c context.Context) (net.Conn, error) {
		d := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
		return d.DialContext(c, "tcp", addr)
	}
	conn, err := dialDirect(ctx)
	if err == nil || proxyURL == nil {
		return conn, err
	}
	if pconn, perr := dialThroughProxy(ctx, proxyURL, addr); perr == nil {
		return pconn, nil
	}
	return nil, err
}

// dialDirectMultiIPTLS 对同一域名解析出的多个 IP（同时兼容 IPv4 与 IPv6，IPv4 优先，最多取 4 个）
// 执行并发 TLS 握手竞速；遇到单次瞬时丢包时自动短退避重试一次，大幅提升 Gmail 等海外域名直连成功率。
func dialDirectMultiIPTLS(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	conn, err := dialDirectMultiIPTLSOnce(ctx, host, port, tlsCfg)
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
		if retryConn, retryErr := dialDirectMultiIPTLSOnce(ctx, host, port, tlsCfg); retryErr == nil {
			return retryConn, nil
		}
	}
	return nil, err
}

func dialDirectMultiIPTLSOnce(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	portStr := strconv.Itoa(port)
	lookupCtx, cancelLookup := context.WithTimeout(ctx, 4*time.Second)
	rawIPs, err := net.DefaultResolver.LookupIP(lookupCtx, "ip", host)
	cancelLookup()
	if err != nil || len(rawIPs) == 0 {
		// 退回标准域名直连
		d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		raw, derr := d.DialContext(ctx, "tcp", net.JoinHostPort(host, portStr))
		if derr != nil {
			return nil, derr
		}
		tc := tls.Client(raw, tlsCfg.Clone())
		if herr := tc.HandshakeContext(ctx); herr != nil {
			_ = raw.Close()
			return nil, herr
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

	type res struct {
		conn *tls.Conn
		err  error
	}
	ch := make(chan res, limit)
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		target := net.JoinHostPort(ips[i].String(), portStr)
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
			raw, derr := d.DialContext(raceCtx, "tcp", addr)
			if derr != nil {
				select {
				case ch <- res{err: derr}:
				case <-raceCtx.Done():
				}
				return
			}
			tc := tls.Client(raw, tlsCfg.Clone())
			if herr := tc.HandshakeContext(raceCtx); herr != nil {
				_ = raw.Close()
				select {
				case ch <- res{err: herr}:
				case <-raceCtx.Done():
				}
				return
			}
			select {
			case ch <- res{conn: tc}:
			case <-raceCtx.Done():
				_ = tc.Close()
			}
		}(target)
	}

	var lastErr error
	for i := 0; i < limit; i++ {
		r := <-ch
		if r.err == nil && r.conn != nil {
			cancel()
			go func() {
				wg.Wait()
				close(ch)
				for extra := range ch {
					if extra.conn != nil {
						_ = extra.conn.Close()
					}
				}
			}()
			return r.conn, nil
		}
		if r.err != nil {
			lastErr = r.err
		}
	}
	return nil, lastErr
}

// dialTLSWithProxy 在完整 TLS 握手层执行多 IP 直连与代理隧道竞速（Happy Eyeballs）。
func dialTLSWithProxy(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	proxyURL := resolveProxyURL(host, port)

	if proxyURL == nil || isDomesticMailHost(host) {
		tc, err := dialDirectMultiIPTLS(ctx, host, port, tlsCfg)
		if err == nil || proxyURL == nil {
			return tc, err
		}
		raw, perr := dialThroughProxy(ctx, proxyURL, addr)
		if perr != nil {
			return nil, err
		}
		ptc := tls.Client(raw, tlsCfg.Clone())
		if herr := ptc.HandshakeContext(ctx); herr != nil {
			_ = raw.Close()
			return nil, err
		}
		return ptc, nil
	}

	dialProxyTLS := func(c context.Context) (*tls.Conn, error) {
		raw, err := dialThroughProxy(c, proxyURL, addr)
		if err != nil {
			return nil, err
		}
		tc := tls.Client(raw, tlsCfg.Clone())
		if err := tc.HandshakeContext(c); err != nil {
			_ = raw.Close()
			return nil, err
		}
		return tc, nil
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type res struct {
		conn *tls.Conn
		err  error
		via  string
	}
	ch := make(chan res, 2)
	var wg sync.WaitGroup
	launch := func(via string, fn func(context.Context) (*tls.Conn, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := fn(raceCtx)
			select {
			case ch <- res{conn: c, err: err, via: via}:
			case <-raceCtx.Done():
				if c != nil {
					_ = c.Close()
				}
			}
		}()
	}

	launch("direct", func(c context.Context) (*tls.Conn, error) {
		return dialDirectMultiIPTLS(c, host, port, tlsCfg)
	})
	launch("proxy", dialProxyTLS)

	var errs []string
	for range 2 {
		r := <-ch
		if r.err == nil && r.conn != nil {
			cancel()
			go func() {
				wg.Wait()
				close(ch)
				for extra := range ch {
					if extra.conn != nil {
						_ = extra.conn.Close()
					}
				}
			}()
			return r.conn, nil
		}
		if r.err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", r.via, r.err))
		}
	}
	if port == 993 || port == 465 || port == 587 {
		return nil, fmt.Errorf("无法连接 %s：直连与当前代理均超时或被断开（部分代理节点会限制 %d 邮件端口，建议切换允许邮件端口的节点或检查网络后重试）", addr, port)
	}
	return nil, fmt.Errorf("直连与代理均无法完成 TLS 握手 (%s): %s", addr, strings.Join(errs, "; "))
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

func dialHTTPConnect(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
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
		_ = conn.Close()
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("读取代理 CONNECT 响应失败: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("代理拒绝 CONNECT %s: %s", targetAddr, resp.Status)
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
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	hasAuth := proxyURL.User != nil
	if hasAuth {
		_, err = conn.Write([]byte{0x05, 0x02, 0x00, 0x02})
	} else {
		_, err = conn.Write([]byte{0x05, 0x01, 0x00})
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	methodResp := make([]byte, 2)
	if _, err := io.ReadFull(conn, methodResp); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if methodResp[0] != 0x05 || methodResp[1] == 0xFF {
		_ = conn.Close()
		return nil, errors.New("SOCKS5 代理握手被拒绝")
	}
	if methodResp[1] == 0x02 {
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		req := make([]byte, 0, 3+len(user)+len(pass))
		req = append(req, 0x01, byte(len(user)))
		req = append(req, user...)
		req = append(req, byte(len(pass)))
		req = append(req, pass...)
		if _, err := conn.Write(req); err != nil {
			_ = conn.Close()
			return nil, err
		}
		authResp := make([]byte, 2)
		if _, err := io.ReadFull(conn, authResp); err != nil || authResp[1] != 0x00 {
			_ = conn.Close()
			return nil, errors.New("SOCKS5 认证失败")
		}
	}

	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00, 0x03, byte(len(host)))
	req = append(req, host...)
	req = append(req, byte(portNum>>8), byte(portNum&0xff))
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, err
	}

	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if hdr[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 连接目标失败 (rep=%d)", hdr[1])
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
		_ = conn.Close()
		return nil, err
	}

	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }
