package mail

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const (
	// RFC 2177 建议客户端在 29 分钟内重发 IDLE；本地代理与家用 NAT 常见空闲超时约 5 分钟，
	// 取 4 分钟定期优雅续期，兼顾 0.0% CPU 静置与防止长连接半开假活。
	imapIdleRefreshInterval = 4 * time.Minute
	imapIdleDebounce        = 800 * time.Millisecond
	imapIdleDialTimeout     = 25 * time.Second
	imapIdleCmdTimeout      = 15 * time.Second
	imapIdleCloseTimeout    = 8 * time.Second
	// 不支持真 IDLE 推送的服务器（如 163、中移、QQ 等）走 30s 轻量 NOOP 准实时探查，
	// 复用同一条长连接仅发极小探查包，兼顾及时收信与 0.0% 静置 CPU。
	imapNoopFallbackPeriod = 30 * time.Second
)

// isUnreliableIdleServer 识别虽在 CAPABILITY 中声明 IDLE、但实际挂起期间不主动推送
// * N EXISTS 的邮箱服务端（如 QQ 邮箱及腾讯企业邮），避免等待 4 分钟 IDLE 续期才收到新邮件。
func isUnreliableIdleServer(acct AccountConfig) bool {
	if acct.Provider == ProviderQQ {
		return true
	}
	host := strings.ToLower(strings.TrimSpace(acct.IMAPHost))
	return host == "imap.qq.com" || host == "imap.exmail.qq.com" || strings.HasSuffix(host, ".qq.com")
}

// shouldUseNoopPolling 判断账号是否应使用轻量 NOOP 准实时探查替代长挂 IDLE。
func shouldUseNoopPolling(acct AccountConfig, caps imap.CapSet) bool {
	if isUnreliableIdleServer(acct) {
		return true
	}
	return caps != nil && !caps.Has(imap.CapIMAP4rev2) && !caps.Has(imap.CapIdle)
}

var imapIdleBackoffSteps = []time.Duration{
	3 * time.Second,
	6 * time.Second,
	15 * time.Second,
	30 * time.Second,
}

// WatchInbox 在独立于常规连接池的专用 IMAP 长连接上运行 RFC 2177 IDLE 实时推送监听。
// 阻塞等待服务端推送 * N EXISTS / EXPUNGE（内核级 socket 等待，0.0% CPU），
// 并在断线时按 3s -> 6s -> 15s -> 30s 指数退避自动重连，直至 ctx 取消并干净关闭连接。
func (p *IMAPProvider) WatchInbox(ctx context.Context, onChange func()) {
	if ctx == nil {
		return
	}
	backoffIdx := 0
	hadSession := false

	for {
		if ctx.Err() != nil {
			return
		}

		stable, err := p.runIdleSession(ctx, hadSession, onChange)
		if ctx.Err() != nil {
			return
		}
		if stable {
			backoffIdx = 0
			hadSession = true
		}

		delay := imapIdleBackoffSteps[backoffIdx]
		if backoffIdx < len(imapIdleBackoffSteps)-1 {
			backoffIdx++
		}
		if err != nil {
			log.Printf("[imap-idle] 账号 %s 推送连接中断，%v 后自动重连: %v", p.accountConfig().Email, delay, err)
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// runIdleSession 建立一条专用 IDLE 推送连接并循环维护 INBOX 实时监听，
// 返回 stable=true 表示该连接曾成功进入监听状态（用于重置退避计数）。
// reconnected=true 表示本次为断线重连恢复，首次 Select 后会触发一次 onChange 补拉断线期间到达的新邮件。
func (p *IMAPProvider) runIdleSession(ctx context.Context, reconnected bool, onChange func()) (bool, error) {
	notifyCh := make(chan struct{}, 1)
	triggerNotify := func() {
		select {
		case notifyCh <- struct{}{}:
		default:
		}
	}

	var (
		stateMu         sync.Mutex
		lastNumMessages uint32
		initialized     bool
	)

	handler := &imapclient.UnilateralDataHandler{
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data == nil || data.NumMessages == nil {
				return
			}
			n := *data.NumMessages
			stateMu.Lock()
			if !initialized {
				lastNumMessages = n
				stateMu.Unlock()
				return
			}
			changed := n != lastNumMessages
			lastNumMessages = n
			stateMu.Unlock()
			if changed {
				triggerNotify()
			}
		},
		Expunge: func(_ uint32) {
			stateMu.Lock()
			if !initialized {
				stateMu.Unlock()
				return
			}
			if lastNumMessages > 0 {
				lastNumMessages--
			}
			stateMu.Unlock()
			triggerNotify()
		},
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, imapIdleDialTimeout)
	c, conn, err := p.dialFreshWithOptions(dialCtx, &imapclient.Options{
		UnilateralDataHandler: handler,
	})
	dialCancel()
	if err != nil {
		return false, err
	}

	// 监听 ctx 取消：立即关闭底层连接，确保任意阻塞中的 Select / Idle / Wait 毫秒级退出、零泄露。
	sessionDone := make(chan struct{})
	var closeOnce sync.Once
	closeClient := func() {
		closeOnce.Do(func() {
			closeIMAPClientSafe(c, conn)
		})
	}
	go func() {
		select {
		case <-ctx.Done():
			closeClient()
		case <-sessionDone:
		}
	}()
	defer func() {
		close(sessionDone)
		closeClient()
	}()

	acct := p.accountConfig()
	unreliableIdle := isUnreliableIdleServer(acct)
	var caps imap.CapSet
	if !unreliableIdle {
		// 部分 IMAP 服务器在 LOGIN 响应中不附带更新后的 CAPABILITY（未认证前不暴露 IDLE），
		// 若当前缓存能力集未声明 IDLE，显式发一次 CAPABILITY 刷新认证后的真实能力。
		caps = c.Caps()
		if caps == nil || (!caps.Has(imap.CapIMAP4rev2) && !caps.Has(imap.CapIdle)) {
			applyConnDeadline(ctx, conn, imapIdleCmdTimeout)
			if freshCaps, capErr := c.Capability().Wait(); capErr == nil && freshCaps != nil {
				caps = freshCaps
			}
			if conn != nil {
				_ = conn.SetDeadline(time.Time{})
			}
		}
	}
	useNoopPolling := shouldUseNoopPolling(acct, caps)
	stable := false
	firstSelect := true
	needReconnectSync := reconnected

	for {
		if ctx.Err() != nil {
			return stable, ctx.Err()
		}

		// 使用标准 SELECT（本专用连接仅执行 SELECT + IDLE/NOOP，不执行 FETCH/STORE，绝不会改动未读标记），
		// 相比只读 EXAMINE 对 iCloud 及部分企业邮的单向 EXISTS 推送兼容性更稳定。
		applyConnDeadline(ctx, conn, imapIdleCmdTimeout)
		sel, err := c.Select("INBOX", nil).Wait()
		if conn != nil {
			_ = conn.SetDeadline(time.Time{})
		}
		if err != nil {
			return stable, err
		}

		stateMu.Lock()
		prevNum := lastNumMessages
		lastNumMessages = sel.NumMessages
		initialized = true
		stateMu.Unlock()

		// 清空本轮 Select 响应期间可能产生的旧通道信号
		drainSignal(notifyCh)

		if needReconnectSync {
			needReconnectSync = false
			if onChange != nil {
				onChange()
			}
		} else if !firstSelect && sel.NumMessages != prevNum {
			if onChange != nil {
				onChange()
			}
			if !sleepWithContext(ctx, imapIdleDebounce) {
				return stable, ctx.Err()
			}
			continue
		}
		firstSelect = false

		// 不支持真 RFC 2177 IDLE 的服务器：降级为 30s 轻量 NOOP 准实时探查
		if useNoopPolling {
			if !stable {
				stable = true
				if unreliableIdle {
					log.Printf("[imap-idle] 账号 %s 服务端 IDLE 不主动推送，启用 %v 轻量 NOOP 准实时探查 (messages=%d)",
						acct.Email, imapNoopFallbackPeriod, sel.NumMessages)
				} else {
					log.Printf("[imap-idle] 账号 %s 服务端未声明 IDLE 能力，启用 %v 轻量 NOOP 准实时探查 (messages=%d)",
						acct.Email, imapNoopFallbackPeriod, sel.NumMessages)
				}
			}
			if !sleepWithContext(ctx, imapNoopFallbackPeriod) {
				return stable, ctx.Err()
			}
			applyConnDeadline(ctx, conn, imapIdleCmdTimeout)
			err = c.Noop().Wait()
			if conn != nil {
				_ = conn.SetDeadline(time.Time{})
			}
			if err != nil {
				return stable, err
			}
			select {
			case <-notifyCh:
				if onChange != nil {
					onChange()
				}
				if !sleepWithContext(ctx, imapIdleDebounce) {
					return stable, ctx.Err()
				}
			default:
			}
			continue
		}

		// 发送 IDLE 并等待服务端返回 continuation 确认，随后清除 deadline 进入零 CPU 内核阻塞等待。
		applyConnDeadline(ctx, conn, imapIdleCmdTimeout)
		idleCmd, err := c.Idle()
		if conn != nil {
			_ = conn.SetDeadline(time.Time{})
		}
		if err != nil {
			return stable, err
		}

		if !stable {
			stable = true
			log.Printf("[imap-idle] 账号 %s 已建立 INBOX 实时推送通道 (messages=%d)", acct.Email, sel.NumMessages)
		}

		waitErrCh := make(chan error, 1)
		go func() {
			waitErrCh <- idleCmd.Wait()
		}()

		refreshTimer := time.NewTimer(imapIdleRefreshInterval)
		select {
		case <-ctx.Done():
			refreshTimer.Stop()
			closeClient()
			<-waitErrCh
			return stable, ctx.Err()

		case err = <-waitErrCh:
			refreshTimer.Stop()
			return stable, err

		case <-refreshTimer.C:
			// 按 RFC 2177 规范定期优雅发送 DONE 退出并重发 IDLE，防止 NAT 静默断连。
			if err := stopIdleGracefully(conn, idleCmd, waitErrCh); err != nil {
				return stable, err
			}

		case <-notifyCh:
			refreshTimer.Stop()
			stopErr := stopIdleGracefully(conn, idleCmd, waitErrCh)
			if onChange != nil && ctx.Err() == nil {
				onChange()
			}
			if stopErr != nil {
				return stable, stopErr
			}
			// 短暂去抖（800ms）后再重新 Select + IDLE，合并连续到达的多封新邮件
			if !sleepWithContext(ctx, imapIdleDebounce) {
				return stable, ctx.Err()
			}
		}
	}
}

func stopIdleGracefully(conn interface{ SetDeadline(time.Time) error }, idleCmd *imapclient.IdleCommand, waitErrCh <-chan error) error {
	if conn != nil {
		_ = conn.SetDeadline(time.Now().Add(imapIdleCloseTimeout))
		defer func() { _ = conn.SetDeadline(time.Time{}) }()
	}
	closeErr := idleCmd.Close()
	waitErr := <-waitErrCh
	if closeErr != nil {
		return closeErr
	}
	return waitErr
}

func drainSignal(ch <-chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
