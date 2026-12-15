package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KevinXC5/plume/internal/netcfg"
)

func isDomesticMailHost(host string) bool {
	return netcfg.IsDomesticMailHost(host)
}

func resolveProxyURL(targetHost string, targetPort int) *url.URL {
	return netcfg.ResolveProxyURL(targetHost, targetPort)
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

type tcpRaceResult struct {
	conn net.Conn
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

func drainTCPResults(ch chan tcpRaceResult, wg *sync.WaitGroup) {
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
	return dialTCPWithConfig(ctx, host, port, netcfg.Get())
}

func dialTCPWithConfig(ctx context.Context, host string, port int, cfg netcfg.ProxyConfig) (net.Conn, error) {
	norm := cfg.Normalize()
	if netcfg.IsLoopbackHost(host) || norm.Mode == netcfg.ModeDirect {
		return dialTCPWithResolvedProxy(ctx, host, port, nil)
	}
	if norm.Mode == netcfg.ModeCustom {
		proxyURL, err := norm.CustomProxyURL()
		if err != nil || proxyURL == nil {
			if err == nil {
				err = errors.New("未配置自定义代理地址")
			}
			return nil, fmt.Errorf("自定义代理配置无效: %w", err)
		}
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		if !norm.BypassDomestic {
			return dialTCPProxyOnly(ctx, addr, port, proxyURL)
		}
		if isDomesticMailHost(host) {
			return dialTCPWithResolvedProxy(ctx, host, port, proxyURL)
		}
		return dialTCPRaceProxyAndDirect(ctx, host, port, proxyURL)
	}
	return dialTCPWithResolvedProxy(ctx, host, port, netcfg.ResolveProxyURLFor(norm, host, port))
}

func dialTCPProxyOnly(ctx context.Context, addr string, port int, proxyURL *url.URL) (net.Conn, error) {
	pCtx, pCancel := context.WithTimeout(ctx, proxyAttemptTimeout)
	defer pCancel()
	conn, err := dialThroughProxy(pCtx, proxyURL, addr)
	if err != nil {
		return nil, formatCombinedDialError(addr, port, true, []string{formatViaError("proxy", proxyURL, err)})
	}
	return conn, nil
}

func dialTCPRaceProxyAndDirect(ctx context.Context, host string, port int, proxyURL *url.URL) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan tcpRaceResult, 2)
	var wg sync.WaitGroup
	launch := func(via string, fn func(context.Context) (net.Conn, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := fn(raceCtx)
			if err != nil {
				ch <- tcpRaceResult{err: err, via: via}
				return
			}
			select {
			case ch <- tcpRaceResult{conn: c, via: via}:
			case <-raceCtx.Done():
				_ = c.Close()
				ch <- tcpRaceResult{err: raceCtx.Err(), via: via}
			}
		}()
	}

	launch("proxy", func(c context.Context) (net.Conn, error) {
		pCtx, pCancel := context.WithTimeout(c, proxyAttemptTimeout)
		defer pCancel()
		return dialThroughProxy(pCtx, proxyURL, addr)
	})
	launch("direct", func(c context.Context) (net.Conn, error) {
		d := &net.Dialer{Timeout: directAttemptTimeout, KeepAlive: 30 * time.Second}
		return d.DialContext(c, "tcp", addr)
	})

	var errs []string
	got := map[string]bool{}
	for range 2 {
		select {
		case r := <-ch:
			got[r.via] = true
			if r.err == nil && r.conn != nil {
				cancel()
				drainTCPResults(ch, &wg)
				return r.conn, nil
			}
			if r.err != nil {
				errs = append(errs, formatViaError(r.via, proxyURL, r.err))
			}
		case <-raceCtx.Done():
			drainTCPResults(ch, &wg)
			for _, via := range []string{"proxy", "direct"} {
				if !got[via] {
					errs = append(errs, formatViaError(via, proxyURL, raceCtx.Err()))
				}
			}
			return nil, formatCombinedDialError(addr, port, true, errs)
		}
	}
	return nil, formatCombinedDialError(addr, port, true, errs)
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

// dialTLSWithProxy 在完整 TLS 握手层按当前统一网络代理配置执行直连、自定义代理或竞速拨号。
func dialTLSWithProxy(ctx context.Context, host string, port int, tlsCfg *tls.Config) (*tls.Conn, error) {
	return dialTLSWithConfig(ctx, host, port, tlsCfg, netcfg.Get())
}

func dialTLSWithConfig(ctx context.Context, host string, port int, tlsCfg *tls.Config, cfg netcfg.ProxyConfig) (*tls.Conn, error) {
	norm := cfg.Normalize()
	if netcfg.IsLoopbackHost(host) || norm.Mode == netcfg.ModeDirect {
		return dialTLSWithResolvedProxy(ctx, host, port, tlsCfg, nil)
	}
	if norm.Mode == netcfg.ModeCustom {
		proxyURL, err := norm.CustomProxyURL()
		if err != nil || proxyURL == nil {
			if err == nil {
				err = errors.New("未配置自定义代理地址")
			}
			return nil, fmt.Errorf("自定义代理配置无效: %w", err)
		}
		if !norm.BypassDomestic {
			return dialTLSProxyOnly(ctx, host, port, tlsCfg, proxyURL)
		}
		return dialTLSWithResolvedProxy(ctx, host, port, tlsCfg, proxyURL)
	}
	return dialTLSWithResolvedProxy(ctx, host, port, tlsCfg, netcfg.ResolveProxyURLFor(norm, host, port))
}

func dialTLSProxyOnly(ctx context.Context, host string, port int, tlsCfg *tls.Config, proxyURL *url.URL) (*tls.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	pCtx, pCancel := context.WithTimeout(ctx, proxyAttemptTimeout)
	defer pCancel()
	raw, err := dialThroughProxy(pCtx, proxyURL, addr)
	if err != nil {
		return nil, formatCombinedDialError(addr, port, true, []string{formatViaError("proxy", proxyURL, err)})
	}
	tc := tls.Client(raw, tlsCfg.Clone())
	if herr := tc.HandshakeContext(pCtx); herr != nil {
		_ = raw.Close()
		return nil, formatCombinedDialError(addr, port, true, []string{
			formatViaError("proxy", proxyURL, fmt.Errorf("TLS 握手失败: %w", herr)),
		})
	}
	return tc, nil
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
	return netcfg.DialThroughProxy(ctx, proxyURL, targetAddr)
}

func dialHTTPConnect(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	return netcfg.DialHTTPConnect(ctx, proxyURL, targetAddr)
}

func dialSOCKS5(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	return netcfg.DialSOCKS5(ctx, proxyURL, targetAddr)
}
