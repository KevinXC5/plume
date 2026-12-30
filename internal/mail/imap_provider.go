package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
)

const (
	imapConnIdleTTL            = 3 * time.Minute
	imapConnNoopAfter          = 20 * time.Second
	imapFolderCacheTTL         = 30 * time.Second
	imapSyncPartialBodyBytes   = 512 * 1024
	imapSearchPartialBodyBytes = 64 * 1024 // 云端搜索列表阶段仅抓取前 64 KiB 摘要，点开时按需补拉完整正文
)

// deadlineCloser 抽象支持超时控制与强制关闭打断的底层网络连接（net.Conn / tls.Conn）。
type deadlineCloser interface {
	SetDeadline(time.Time) error
	Close() error
}

// IMAPProvider 实现纯 Go 零 CGO 的通用 IMAP4 + SMTP 邮箱接入（带多 IP Happy Eyeballs 代理拨号
// 与账号级 IMAP 长连接复用池，切文件夹与操作邮件毫秒级响应且绝不并发轰炸服务器）。
type IMAPProvider struct {
	cfgMu   sync.RWMutex
	account AccountConfig

	// 凭据与 OAuth2 令牌刷新同步控制（refreshMu 串行化网络刷新，authMu 保护 secrets 读写，绝不与 poolMu 嵌套）
	authMu           sync.RWMutex
	refreshMu        sync.Mutex
	secrets          AccountSecrets
	onSecretsUpdated func(AccountSecrets)
	refreshTokenFn   func(context.Context, AccountSecrets) (AccountSecrets, error)

	// 关闭控制与在途连接打断句柄（独立轻量锁，确保 Close() 永不等待 poolMu / quickMu 阻塞主线程）
	closeMu      sync.Mutex
	closed       bool
	activeCancel context.CancelFunc
	activeConn   deadlineCloser
	quickCancel  context.CancelFunc
	quickConn    deadlineCloser

	// 账号级 IMAP 长连接复用池（受可取消信号量 + 互斥锁保护，自动保活、断线重连与空闲回收）
	poolSem        chan struct{}
	poolMu         sync.Mutex
	pooledClient   *imapclient.Client
	pooledConn     deadlineCloser
	pooledLastUsed time.Time

	// 文件夹列表缓存锁（独立于 poolMu，确保主连接与优先短连接并发读取/刷新文件夹列表零竞态）
	foldersMu     sync.Mutex
	cachedFolders []Folder
	foldersAt     time.Time

	// 轻量优先操作串行锁：当 poolMu 被后台同步占用时，允许标已读/红旗/移入废纸篓及前台点击目录走独立短连接，避免等锁超时
	quickMu sync.Mutex
}

// closeIMAPClientSafe 安全关闭 IMAP 客户端与底层连接：
// 先强制将底层网络连接置为过期并关闭以立即释放 FD 与打断读阻塞，随后异步限时等待 c.Close()，
// 彻底规避 go-imap/v2 在读取正文 literal 途中遭遇断线/取消时因 fetchLiteralReader 未关闭通知通道导致的永久死锁。
func closeIMAPClientSafe(c *imapclient.Client, conn deadlineCloser) {
	if conn != nil {
		_ = conn.SetDeadline(time.Unix(1, 0))
		_ = conn.Close()
	}
	if c == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.Close()
	}()
	select {
	case <-done:
	case <-time.After(150 * time.Millisecond):
	}
}

const maxIMAPFetchLiteralBytes = 36 << 20 // 单次 IMAP literal 内存保护上限 36 MiB（足够覆盖 25 MiB 原始附件 Base64 编码流，同时防超大附件撑爆内存）

// readBoundedLiteral 安全读取 IMAP literal 字节流：最多保留 limit 字节，超出部分排空以保持连接协议帧完整。
func readBoundedLiteral(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil {
		return b, err
	}
	if int64(len(b)) >= limit {
		if _, derr := io.Copy(io.Discard, r); derr != nil {
			return b, derr
		}
	}
	return b, nil
}

// collectFetchSafe 安全收集 IMAP FETCH 响应，规避 go-imap/v2 在读取正文 literal 途中遭遇断线/超时/取消时，
// 因 FetchMessageData.Collect() 触发 defer discard() 与 handleFetch 相互等待导致的永久死锁：
// 一旦读取 literal 发生错误或 ctx 已取消，直接返回（不调用 discard/Close），交由外层销毁断连并毫秒级退出。
func collectFetchSafe(ctx context.Context, cmd *imapclient.FetchCommand) ([]*imapclient.FetchMessageBuffer, error) {
	var out []*imapclient.FetchMessageBuffer
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		msg := cmd.Next()
		if msg == nil {
			break
		}
		buf := &imapclient.FetchMessageBuffer{SeqNum: msg.SeqNum}
		for {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			item := msg.Next()
			if item == nil {
				break
			}
			switch v := item.(type) {
			case imapclient.FetchItemDataBodySection:
				var b []byte
				if v.Literal != nil {
					var err error
					b, err = readBoundedLiteral(v.Literal, maxIMAPFetchLiteralBytes)
					if err != nil {
						if cerr := ctx.Err(); cerr != nil {
							return out, cerr
						}
						return out, err
					}
				}
				buf.BodySection = append(buf.BodySection, imapclient.FetchBodySectionBuffer{
					Section: v.Section,
					Bytes:   b,
				})
			case imapclient.FetchItemDataBinarySection:
				var b []byte
				if v.Literal != nil {
					var err error
					b, err = readBoundedLiteral(v.Literal, maxIMAPFetchLiteralBytes)
					if err != nil {
						if cerr := ctx.Err(); cerr != nil {
							return out, cerr
						}
						return out, err
					}
				}
				buf.BinarySection = append(buf.BinarySection, imapclient.FetchBinarySectionBuffer{
					Section: v.Section,
					Bytes:   b,
				})
			case imapclient.FetchItemDataFlags:
				buf.Flags = v.Flags
			case imapclient.FetchItemDataEnvelope:
				buf.Envelope = v.Envelope
			case imapclient.FetchItemDataInternalDate:
				buf.InternalDate = v.Time
			case imapclient.FetchItemDataRFC822Size:
				buf.RFC822Size = v.Size
			case imapclient.FetchItemDataUID:
				buf.UID = v.UID
			case imapclient.FetchItemDataBodyStructure:
				buf.BodyStructure = v.BodyStructure
			case imapclient.FetchItemDataBinarySectionSize:
				buf.BinarySectionSize = append(buf.BinarySectionSize, v)
			case imapclient.FetchItemDataModSeq:
				buf.ModSeq = v.ModSeq
			}
		}
		out = append(out, buf)
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	return out, cmd.Close()
}

func NewIMAPProvider(account AccountConfig, secrets AccountSecrets) *IMAPProvider {
	ApplyPreset(&account)
	return &IMAPProvider{
		account: account,
		secrets: secrets,
		poolSem: make(chan struct{}, 1),
	}
}

// acquirePool 获取账号级长连接池使用权；排队期间响应 ctx 取消，避免用户快速连切多个文件夹造成队头阻塞。
func (p *IMAPProvider) acquirePool(ctx context.Context) error {
	if p.poolSem != nil {
		select {
		case p.poolSem <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p.poolMu.Lock()
	if err := ctx.Err(); err != nil {
		p.poolMu.Unlock()
		if p.poolSem != nil {
			<-p.poolSem
		}
		return err
	}
	return nil
}

// tryAcquirePool 非阻塞尝试获取账号级长连接池使用权。
func (p *IMAPProvider) tryAcquirePool() bool {
	if p.poolSem != nil {
		select {
		case p.poolSem <- struct{}{}:
		default:
			return false
		}
	}
	if !p.poolMu.TryLock() {
		if p.poolSem != nil {
			<-p.poolSem
		}
		return false
	}
	return true
}

func (p *IMAPProvider) releasePool() {
	p.poolMu.Unlock()
	if p.poolSem != nil {
		<-p.poolSem
	}
}

func (p *IMAPProvider) accountConfig() AccountConfig {
	p.cfgMu.RLock()
	cfg := p.account
	p.cfgMu.RUnlock()
	return cfg
}

// UpdateAccountConfig 在邮箱名称、发件人名称或标识色修改后同步刷新 Provider 内持有的配置，
// 使用独立轻量锁 cfgMu，绝不与正在进行网络同步的 poolMu 互斥或形成死锁。
func (p *IMAPProvider) UpdateAccountConfig(cfg AccountConfig) {
	ApplyPreset(&cfg)
	p.cfgMu.Lock()
	p.account = cfg
	p.cfgMu.Unlock()
}

// Close 主动关闭并释放长连接（移除账号或退出应用时调用）。
// 永不阻塞等待 poolMu：立即取消在途操作并关闭底层连接，空闲时直接清理，正忙时由被唤醒的持锁方自行收尾。
func (p *IMAPProvider) Close() {
	p.closeMu.Lock()
	p.closed = true
	cancel := p.activeCancel
	conn := p.activeConn
	qCancel := p.quickCancel
	qConn := p.quickConn
	p.activeCancel = nil
	p.activeConn = nil
	p.quickCancel = nil
	p.quickConn = nil
	p.closeMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.SetDeadline(time.Unix(1, 0))
		_ = conn.Close()
	}
	if qCancel != nil {
		qCancel()
	}
	if qConn != nil {
		_ = qConn.SetDeadline(time.Unix(1, 0))
		_ = qConn.Close()
	}
	if p.tryAcquirePool() {
		p.resetConnLocked()
		p.releasePool()
	}
}

func (p *IMAPProvider) isClosed() bool {
	p.closeMu.Lock()
	closed := p.closed
	p.closeMu.Unlock()
	return closed
}

func (p *IMAPProvider) registerActiveConn(conn deadlineCloser) bool {
	p.closeMu.Lock()
	if p.closed {
		p.closeMu.Unlock()
		return false
	}
	p.activeConn = conn
	p.closeMu.Unlock()
	return true
}

func (p *IMAPProvider) clearActiveConn(conn deadlineCloser) {
	p.closeMu.Lock()
	if p.activeConn == conn {
		p.activeConn = nil
	}
	p.closeMu.Unlock()
}

func (p *IMAPProvider) registerQuickConn(conn deadlineCloser) bool {
	p.closeMu.Lock()
	if p.closed {
		p.closeMu.Unlock()
		return false
	}
	p.quickConn = conn
	p.closeMu.Unlock()
	return true
}

func (p *IMAPProvider) clearQuickConn(conn deadlineCloser) {
	p.closeMu.Lock()
	if p.quickConn == conn {
		p.quickConn = nil
	}
	p.closeMu.Unlock()
}

func (p *IMAPProvider) resetConnLocked() {
	c := p.pooledClient
	conn := p.pooledConn
	p.pooledClient = nil
	p.pooledConn = nil
	p.pooledLastUsed = time.Time{}
	if conn != nil {
		p.clearActiveConn(conn)
	}
	closeIMAPClientSafe(c, conn)
}

func (p *IMAPProvider) secretsSnapshot() AccountSecrets {
	p.authMu.RLock()
	sec := p.secrets
	p.authMu.RUnlock()
	return sec
}

// SetSecretsUpdatedCallback 注册 OAuth 令牌自动刷新后的持久化回调（由 Engine 注入以写回 vault.enc）。
func (p *IMAPProvider) SetSecretsUpdatedCallback(fn func(AccountSecrets)) {
	p.authMu.Lock()
	p.onSecretsUpdated = fn
	p.authMu.Unlock()
}

// UpdateSecrets 原地刷新 Provider 持有的凭据（用于重新授权后热更新令牌）。
func (p *IMAPProvider) UpdateSecrets(sec AccountSecrets) {
	p.authMu.Lock()
	p.secrets = sec
	p.authMu.Unlock()
}

func (p *IMAPProvider) isOAuth() bool {
	return IsOAuthAccount(p.accountConfig(), p.secretsSnapshot())
}

func (p *IMAPProvider) hasRefreshToken() bool {
	return strings.TrimSpace(p.secretsSnapshot().RefreshToken) != ""
}

// ensureOAuthToken 返回当前可用的 OAuth2 AccessToken；临期或强制刷新时串行化自动换新并持久化回保险箱。
func (p *IMAPProvider) ensureOAuthToken(ctx context.Context, forceRefresh bool) (string, error) {
	return p.ensureOAuthTokenWithFailed(ctx, forceRefresh, "")
}

// ensureOAuthTokenWithFailed 支持传入刚才认证失败的旧令牌做 CAS 比对，避免并发连接重复轮换刷新令牌。
func (p *IMAPProvider) ensureOAuthTokenWithFailed(ctx context.Context, forceRefresh bool, failedToken string) (string, error) {
	now := time.Now()
	cur := p.secretsSnapshot()
	if !forceRefresh && strings.TrimSpace(cur.AccessToken) != "" &&
		(cur.TokenExpiry.IsZero() || now.Add(oauthRefreshSkew).Before(cur.TokenExpiry)) {
		return strings.TrimSpace(cur.AccessToken), nil
	}

	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()

	latest := p.secretsSnapshot()
	if !forceRefresh && strings.TrimSpace(latest.AccessToken) != "" &&
		(latest.TokenExpiry.IsZero() || time.Now().Add(oauthRefreshSkew).Before(latest.TokenExpiry)) {
		return strings.TrimSpace(latest.AccessToken), nil
	}
	// 并发场景下若其他 goroutine 已经完成了刷新并更换了新令牌，直接复用新令牌避免重复请求微软端点
	cmpToken := strings.TrimSpace(failedToken)
	if cmpToken == "" {
		cmpToken = strings.TrimSpace(cur.AccessToken)
	}
	if forceRefresh && strings.TrimSpace(latest.AccessToken) != "" &&
		strings.TrimSpace(latest.AccessToken) != cmpToken &&
		(latest.TokenExpiry.IsZero() || time.Now().Add(oauthRefreshSkew).Before(latest.TokenExpiry)) {
		return strings.TrimSpace(latest.AccessToken), nil
	}

	if strings.TrimSpace(latest.RefreshToken) == "" {
		if !forceRefresh && strings.TrimSpace(latest.AccessToken) != "" {
			return strings.TrimSpace(latest.AccessToken), nil
		}
		return "", ErrOAuthReauthRequired
	}

	refreshFn := RefreshMicrosoftToken
	p.authMu.RLock()
	if p.refreshTokenFn != nil {
		refreshFn = p.refreshTokenFn
	}
	p.authMu.RUnlock()

	updated, err := refreshFn(ctx, latest)
	if err != nil {
		return "", err
	}

	p.authMu.Lock()
	p.secrets = updated
	cb := p.onSecretsUpdated
	p.authMu.Unlock()
	if cb != nil {
		cb(updated)
	}
	return strings.TrimSpace(updated.AccessToken), nil
}

func (p *IMAPProvider) cleanPassword() string {
	acct := p.accountConfig()
	pw := strings.TrimSpace(p.secretsSnapshot().Password)
	if acct.Provider == ProviderGmail || acct.Provider == ProviderQQ {
		pw = strings.ReplaceAll(pw, " ", "")
	}
	return pw
}

func (p *IMAPProvider) dialFresh(ctx context.Context) (*imapclient.Client, deadlineCloser, error) {
	return p.dialFreshWithOptions(ctx, nil)
}

// dialFreshWithOptions 建立一条全新的已认证 IMAP 连接（复用多 IP TLS 竞速、代理拨号、WaitGreeting 防死锁与 RFC 2971 ID 握手），
// 允许传入自定义 imapclient.Options（例如 IMAP IDLE 专用的 UnilateralDataHandler）。
func (p *IMAPProvider) dialFreshWithOptions(ctx context.Context, baseOpts *imapclient.Options) (*imapclient.Client, deadlineCloser, error) {
	return p.dialFreshWithOptionsAttempt(ctx, baseOpts, true)
}

func (p *IMAPProvider) dialFreshWithOptionsAttempt(ctx context.Context, baseOpts *imapclient.Options, allowOAuthRetry bool) (*imapclient.Client, deadlineCloser, error) {
	acct := p.accountConfig()
	useOAuth := p.isOAuth()
	var oauthToken string
	if useOAuth {
		var err error
		oauthToken, err = p.ensureOAuthToken(ctx, false)
		if err != nil {
			return nil, nil, err
		}
	}

	tlsCfg := &tls.Config{
		ServerName: acct.IMAPHost,
		MinVersion: tls.VersionTLS12,
	}

	var opts *imapclient.Options
	if baseOpts != nil {
		copied := *baseOpts
		opts = &copied
	}

	var (
		c          *imapclient.Client
		deadlineFn deadlineCloser
	)
	if acct.IMAPTLS == EncryptionStartTLS || acct.IMAPTLS == EncryptionNone {
		rawConn, err := dialTCPWithProxy(ctx, acct.IMAPHost, acct.IMAPPort)
		if err != nil {
			return nil, nil, fmt.Errorf("连接 IMAP 服务器 %s:%d 失败: %w", acct.IMAPHost, acct.IMAPPort, err)
		}
		applyConnDeadline(ctx, rawConn, 15*time.Second)
		if acct.IMAPTLS == EncryptionNone {
			c = imapclient.New(rawConn, opts)
		} else {
			if opts == nil {
				opts = &imapclient.Options{}
			}
			opts.TLSConfig = tlsCfg
			c, err = imapclient.NewStartTLS(rawConn, opts)
			if err != nil {
				_ = rawConn.Close()
				return nil, nil, fmt.Errorf("IMAP STARTTLS 握手失败: %w", err)
			}
		}
		deadlineFn = rawConn
	} else {
		tlsConn, err := dialTLSWithProxy(ctx, acct.IMAPHost, acct.IMAPPort, tlsCfg)
		if err != nil {
			return nil, nil, fmt.Errorf("连接 IMAPS 服务器 %s:%d 失败: %w", acct.IMAPHost, acct.IMAPPort, err)
		}
		applyConnDeadline(ctx, tlsConn, 15*time.Second)
		c = imapclient.New(tlsConn, opts)
		deadlineFn = tlsConn
	}

	// 监听 ctx 取消，确保握手/登录阶段遇到退出或超时可立即打断阻塞读包
	stopAbort := context.AfterFunc(ctx, func() {
		if deadlineFn != nil {
			_ = deadlineFn.SetDeadline(time.Unix(1, 0))
			_ = deadlineFn.Close()
		}
	})
	defer stopAbort()

	// 关键协议兼容：必须先等待服务器发送 * OK 欢迎语，再发 LOGIN / AUTHENTICATE。
	// QQ 邮箱（XMIMAP4Server）等服务器不支持 greeting 前抢发命令，否则会直接丢弃 LOGIN 导致死锁。
	if err := c.WaitGreeting(); err != nil {
		closeIMAPClientSafe(c, deadlineFn)
		return nil, nil, fmt.Errorf("等待 IMAP 服务器响应失败: %w", err)
	}

	user := strings.TrimSpace(acct.Username)
	if user == "" {
		user = strings.TrimSpace(acct.Email)
	}
	if useOAuth {
		if err := c.Authenticate(newXOAuth2SASLClient(user, oauthToken)); err != nil {
			closeIMAPClientSafe(c, deadlineFn)
			if allowOAuthRetry && ctx.Err() == nil && p.hasRefreshToken() {
				if _, rerr := p.ensureOAuthTokenWithFailed(ctx, true, oauthToken); rerr != nil {
					if errors.Is(rerr, ErrOAuthReauthRequired) {
						return nil, nil, rerr
					}
				} else {
					return p.dialFreshWithOptionsAttempt(ctx, baseOpts, false)
				}
			}
			return nil, nil, fmt.Errorf("IMAP OAuth2 认证失败（请确认该微软账号已开启 IMAP 访问，或在账号管理中重新授权登录）: %w", err)
		}
	} else {
		if err := c.Login(user, p.cleanPassword()).Wait(); err != nil {
			closeIMAPClientSafe(c, deadlineFn)
			return nil, nil, fmt.Errorf("IMAP 登录失败（请核对邮箱地址与应用专用密码/授权码）: %w", err)
		}
	}

	if acct.RequireIMAPID || strings.Contains(strings.ToLower(acct.IMAPHost), "163.com") || strings.Contains(strings.ToLower(acct.IMAPHost), "126.com") {
		_, _ = c.ID(&imap.IDData{
			Name:    "Plume",
			Version: "0.1.0",
			Vendor:  "PlumeMail",
		}).Wait()
	}

	_ = deadlineFn.SetDeadline(time.Time{})
	select {
	case <-ctx.Done():
		closeIMAPClientSafe(c, deadlineFn)
		return nil, nil, ctx.Err()
	default:
	}
	return c, deadlineFn, nil
}

func applyConnDeadline(ctx context.Context, conn interface{ SetDeadline(time.Time) error }, fallback time.Duration) {
	if conn == nil {
		return
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
		return
	}
	_ = conn.SetDeadline(time.Now().Add(fallback))
}

// withPooledClient 在复用池锁内执行 IMAP 操作：
// 1. 优先复用已有已认证长连接（空闲超 20s 时 NOOP 探活，超 3 分钟自动新建）；
// 2. 每次操作按 ctx 施加底层连接超时保护，杜绝服务器无响应导致的永久挂起；
// 3. 若复用连接意外断开，自动透明重连并重试一次操作，调用方零感知；
// 4. 配合 Close() 非阻塞打断机制，退出或删除账号时可毫秒级中止在途连接。
func (p *IMAPProvider) withPooledClient(ctx context.Context, fn func(c *imapclient.Client) error) error {
	return p.withPooledClientConn(ctx, func(c *imapclient.Client, _ deadlineCloser) error {
		return fn(c)
	})
}

func (p *IMAPProvider) withPooledClientConn(ctx context.Context, fn func(c *imapclient.Client, conn deadlineCloser) error) error {
	if p.isClosed() {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.acquirePool(ctx); err != nil {
		return err
	}
	defer func() {
		if p.isClosed() {
			p.resetConnLocked()
		}
		p.releasePool()
	}()
	return p.runInPoolLocked(ctx, true, fn)
}

// withPriorityClient 供移入废纸篓、归档、移动与删除等高优先级写操作使用：
// 默认禁止在复用连接失败后盲目重连重放非幂等闭包，避免服务端已执行但响应丢失时产生重复副本。
func (p *IMAPProvider) withPriorityClient(ctx context.Context, fn func(c *imapclient.Client) error) error {
	return p.withPriorityClientConnMode(ctx, false, func(c *imapclient.Client, _ deadlineCloser) error {
		return fn(c)
	})
}

func (p *IMAPProvider) withPriorityClientConn(ctx context.Context, fn func(c *imapclient.Client, conn deadlineCloser) error) error {
	return p.withPriorityClientConnMode(ctx, false, fn)
}

// withPriorityReadConn 供前台优先只读拉取（如切文件夹同步）与严格幂等操作使用，传输断连时可安全重连重试。
func (p *IMAPProvider) withPriorityReadConn(ctx context.Context, fn func(c *imapclient.Client, conn deadlineCloser) error) error {
	return p.withPriorityClientConnMode(ctx, true, fn)
}

func (p *IMAPProvider) withPriorityClientConnMode(ctx context.Context, allowRetry bool, fn func(c *imapclient.Client, conn deadlineCloser) error) error {
	if p.isClosed() {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.tryAcquirePool() {
		defer func() {
			if p.isClosed() {
				p.resetConnLocked()
			}
			p.releasePool()
		}()
		return p.runInPoolLocked(ctx, allowRetry, fn)
	}

	p.quickMu.Lock()
	defer p.quickMu.Unlock()
	if p.isClosed() {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 等候 quickMu 期间若后台同步已释放连接池，优先复用长连接
	if p.tryAcquirePool() {
		defer func() {
			if p.isClosed() {
				p.resetConnLocked()
			}
			p.releasePool()
		}()
		return p.runInPoolLocked(ctx, allowRetry, fn)
	}

	opCtx, opCancel := context.WithCancel(ctx)
	p.closeMu.Lock()
	if p.closed {
		p.closeMu.Unlock()
		opCancel()
		return context.Canceled
	}
	p.quickCancel = opCancel
	p.closeMu.Unlock()
	defer func() {
		p.closeMu.Lock()
		p.quickCancel = nil
		p.closeMu.Unlock()
		opCancel()
	}()

	c, dc, err := p.dialFresh(opCtx)
	if err != nil {
		return err
	}
	if !p.registerQuickConn(dc) {
		closeIMAPClientSafe(c, dc)
		return context.Canceled
	}
	defer func() {
		p.clearQuickConn(dc)
		closeIMAPClientSafe(c, dc)
	}()

	applyConnDeadline(opCtx, dc, 20*time.Second)
	stopAbort := context.AfterFunc(opCtx, func() {
		if dc != nil {
			_ = dc.SetDeadline(time.Unix(1, 0))
			_ = dc.Close()
		}
	})
	err = fn(c, dc)
	stopAbort()
	if dc != nil && !p.isClosed() {
		_ = dc.SetDeadline(time.Time{})
	}
	if err != nil && opCtx.Err() != nil {
		return opCtx.Err()
	}
	return err
}

// isRetryableIMAPErr 判定 IMAP 操作失败是否属于可安全重连的传输断连错误；
// 服务端明确返回的协议响应错误（NO/BAD）与业务错误绝不重连重放。
func isRetryableIMAPErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrUIDExpungeUnsupported) || errors.Is(err, ErrNoTrashFolder) ||
		errors.Is(err, ErrAttachmentTooLarge) || errors.Is(err, ErrOAuthReauthRequired) {
		return false
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		return false
	}
	return true
}

func (p *IMAPProvider) runInPoolLocked(ctx context.Context, allowRetry bool, fn func(c *imapclient.Client, conn deadlineCloser) error) error {
	// 等锁期间若调用方 ctx 已超时/取消，直接返回，避免用过期 deadline 破坏健康的复用长连接
	if err := ctx.Err(); err != nil {
		return err
	}
	opCtx, opCancel := context.WithCancel(ctx)
	p.closeMu.Lock()
	if p.closed {
		p.closeMu.Unlock()
		opCancel()
		return context.Canceled
	}
	p.activeCancel = opCancel
	p.activeConn = p.pooledConn
	p.closeMu.Unlock()

	defer func() {
		p.closeMu.Lock()
		p.activeCancel = nil
		p.closeMu.Unlock()
		opCancel()
	}()

	ensure := func() (*imapclient.Client, bool, error) {
		if p.pooledClient != nil {
			idle := time.Since(p.pooledLastUsed)
			if idle > imapConnIdleTTL {
				p.resetConnLocked()
			} else if idle > imapConnNoopAfter {
				applyConnDeadline(opCtx, p.pooledConn, 10*time.Second)
				err := p.pooledClient.Noop().Wait()
				if p.pooledConn != nil {
					_ = p.pooledConn.SetDeadline(time.Time{})
				}
				if err != nil {
					p.resetConnLocked()
				} else {
					return p.pooledClient, true, nil
				}
			} else {
				return p.pooledClient, true, nil
			}
		}
		c, dc, err := p.dialFresh(opCtx)
		if err != nil {
			return nil, false, err
		}
		if !p.registerActiveConn(dc) {
			closeIMAPClientSafe(c, dc)
			return nil, false, context.Canceled
		}
		p.pooledClient = c
		p.pooledConn = dc
		p.pooledLastUsed = time.Now()
		return c, false, nil
	}

	runWithDeadline := func(c *imapclient.Client) error {
		conn := p.pooledConn
		applyConnDeadline(opCtx, conn, 25*time.Second)
		stopAbort := context.AfterFunc(opCtx, func() {
			if conn != nil {
				_ = conn.SetDeadline(time.Unix(1, 0))
				_ = conn.Close()
			}
		})
		err := fn(c, conn)
		stopAbort()
		if conn != nil && !p.isClosed() {
			if serr := conn.SetDeadline(time.Time{}); serr != nil {
				// 内部容错路径若因 FETCH 异常主动关闭了脏连接，须立刻从连接池摘除，避免死锁连接被放回复用
				p.resetConnLocked()
			}
		}
		return err
	}

	c, reused, err := ensure()
	if err != nil {
		return err
	}
	if err := runWithDeadline(c); err != nil {
		p.resetConnLocked()
		if allowRetry && reused && isRetryableIMAPErr(err) && opCtx.Err() == nil && !p.isClosed() {
			c2, dc2, derr := p.dialFresh(opCtx)
			if derr != nil {
				return err
			}
			if !p.registerActiveConn(dc2) {
				closeIMAPClientSafe(c2, dc2)
				return context.Canceled
			}
			p.pooledClient = c2
			p.pooledConn = dc2
			p.pooledLastUsed = time.Now()
			if err2 := runWithDeadline(c2); err2 != nil {
				p.resetConnLocked()
				if opCtx.Err() != nil {
					return opCtx.Err()
				}
				return err2
			}
			p.pooledLastUsed = time.Now()
			return nil
		}
		if opCtx.Err() != nil {
			return opCtx.Err()
		}
		return err
	}
	p.pooledLastUsed = time.Now()
	return nil
}

func (p *IMAPProvider) TestConnection(ctx context.Context) error {
	return p.withPooledClient(ctx, func(c *imapclient.Client) error {
		_, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("无法打开收件箱: %w", err)
		}
		return nil
	})
}

func (p *IMAPProvider) invalidateFolderCache() {
	p.foldersMu.Lock()
	p.foldersAt = time.Time{}
	p.foldersMu.Unlock()
}

// IsNonSelectableContainerMailbox 判断是否为 Gmail 等服务商仅用于挂载系统子目录的不可选虚拟父容器
// （如 "[Gmail]"、"[Google Mail]"），防止缺少 \Noselect 标记时误展示在侧边栏且无法删除。
func IsNonSelectableContainerMailbox(id string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(id), "/")
	return strings.EqualFold(trimmed, "[Gmail]") || strings.EqualFold(trimmed, "[Google Mail]")
}

func (p *IMAPProvider) listFoldersLocked(c *imapclient.Client, forceRefresh bool, allowStale bool) ([]Folder, error) {
	p.foldersMu.Lock()
	if !forceRefresh && len(p.cachedFolders) > 0 && (allowStale || time.Since(p.foldersAt) < imapFolderCacheTTL) {
		out := make([]Folder, len(p.cachedFolders))
		copy(out, p.cachedFolders)
		p.foldersMu.Unlock()
		return out, nil
	}
	p.foldersMu.Unlock()
	var listOpts *imap.ListOptions
	if caps := c.Caps(); caps.Has(imap.CapListStatus) || caps.Has(imap.CapIMAP4rev2) {
		listOpts = &imap.ListOptions{
			ReturnStatus: &imap.StatusOptions{NumUnseen: true},
		}
	}
	mailboxes, err := c.List("", "*", listOpts).Collect()
	if err != nil && listOpts != nil {
		// 部分邮件服务器对 LIST-STATUS 兼容不佳时，优雅回退标准 LIST
		mailboxes, err = c.List("", "*", nil).Collect()
	}
	if err != nil {
		return nil, fmt.Errorf("拉取邮箱文件夹失败: %w", err)
	}
	acct := p.accountConfig()
	folders := make([]Folder, 0, len(mailboxes))
	for _, mb := range mailboxes {
		if slices.Contains(mb.Attrs, imap.MailboxAttrNoSelect) || IsNonSelectableContainerMailbox(mb.Mailbox) {
			continue
		}
		role, displayName := classifyIMAPMailbox(mb)
		unread := 0
		if mb.Status != nil && mb.Status.NumUnseen != nil {
			unread = int(*mb.Status.NumUnseen)
		}
		folders = append(folders, Folder{
			ID:        mb.Mailbox,
			AccountID: acct.ID,
			Name:      displayName,
			Role:      role,
			Unread:    unread,
			ColorHex:  AvatarColorFor(displayName),
		})
	}
	sortFolders(folders)
	p.foldersMu.Lock()
	p.cachedFolders = folders
	p.foldersAt = time.Now()
	p.foldersMu.Unlock()
	out := make([]Folder, len(folders))
	copy(out, folders)
	return out, nil
}

func (p *IMAPProvider) Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
	var result *SyncResult
	runClient := p.withPooledClientConn
	if opts.Priority {
		runClient = p.withPriorityReadConn
	}
	err := runClient(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		targetBox := strings.TrimSpace(opts.FolderID)
		if targetBox == "" {
			targetBox = "INBOX"
		}
		q := strings.TrimSpace(opts.Query)
		// 手动刷新、定时同步或 IDLE 唤醒同步 INBOX 时总是强制向云端拉取最新文件夹列表，
		// 确保网页端/手机端新建、重命名或删除的文件夹第一时间双向同步；历史翻页与搜索直接复用缓存列表省去多余往返。
		forceList := q == "" && opts.BeforeSeq == 0 && (strings.TrimSpace(opts.FolderID) == "" || strings.EqualFold(targetBox, "INBOX"))
		folders, err := p.listFoldersLocked(c, forceList, q != "")
		if err != nil {
			return err
		}

		sel, err := c.Select(targetBox, &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return fmt.Errorf("打开文件夹 %s 失败: %w", targetBox, err)
		}

		maxResults := opts.MaxResults
		if maxResults <= 0 {
			maxResults = 50
		}

		// 列表同步每封抓取前 512 KiB；云端搜索阶段仅抓前 64 KiB 以加速出结果，点开阅读时自动按需补拉完整正文。
		partialLimit := int64(imapSyncPartialBodyBytes)
		if q != "" {
			partialLimit = imapSearchPartialBodyBytes
		}
		bodySection := &imap.FetchItemBodySection{
			Peek:    true,
			Partial: &imap.SectionPartial{Offset: 0, Size: partialLimit},
		}
		fetchOpts := &imap.FetchOptions{
			UID:           true,
			Flags:         true,
			Envelope:      true,
			InternalDate:  true,
			RFC822Size:    true,
			BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
			BodySection:   []*imap.FetchItemBodySection{bodySection},
		}
		folderRole := roleForIMAPMailbox(targetBox, folders)

		var (
			messages     []Message
			oldestSeq    uint32
			hasMore      bool
			reusedCount  int
			fetchedCount int
		)

		if q != "" {
			// 多阶段高兼容流式快搜：
			// 1. 全程使用 RFC 3501 最基础单键 SEARCH（避开部分非标准 IMAP 服务器对嵌套 OR 解析异常吐全箱的缺陷），
			//    并按 SearchField 精准下发（结合联系人反查出的 ASCII AltQueries 加速命中）；
			// 2. 自动检测服务端「异常吐全箱」脏响应并立即丢弃，对每批拉回的邮件执行二次字段核验，杜绝无关邮件；
			// 3. 标准支持 UTF-8 / ESEARCH 的现代 IMAP 邮箱直走原生搜索、零额外扫描开销；仅当服务端 SEARCH 报错/异常，
			//    或老旧 IMAP4rev1 服务器中文搜索 0 命中时，才自动降级轻量 UID+ENVELOPE / BODYSTRUCTURE 分批扫描。
			if sel.NumMessages > 0 {
				searchField := NormalizeSearchField(opts.SearchField)
				fetchedSeqs := make(map[uint32]bool)
				fetchSearchSeqs := func(nums []uint32, remain int, trustTruncatedBody bool) error {
					if len(nums) == 0 || remain <= 0 {
						return nil
					}
					filtered := make([]uint32, 0, len(nums))
					for _, n := range nums {
						if n > 0 && n <= sel.NumMessages && !fetchedSeqs[n] {
							filtered = append(filtered, n)
						}
					}
					if len(filtered) == 0 {
						return nil
					}
					sort.Slice(filtered, func(i, j int) bool { return filtered[i] < filtered[j] })
					maxProbe := remain * 2
					if maxProbe < 20 {
						maxProbe = 20
					}
					if len(filtered) > maxProbe {
						filtered = filtered[len(filtered)-maxProbe:]
					}
					// 从最新到最旧按每批 10 封拉取，首批命中瞬间推给 UI 渲染
					const searchBatchSize = 10
					addedTotal := 0
					for end := len(filtered); end > 0 && addedTotal < remain; end -= searchBatchSize {
						if err := ctx.Err(); err != nil {
							return err
						}
						start := max(0, end-searchBatchSize)
						chunk := filtered[start:end]
						var seqSet imap.SeqSet
						seqSet.AddNum(chunk...)
						applyConnDeadline(ctx, conn, 15*time.Second)
						fetched, ferr := collectFetchSafe(ctx, c.Fetch(seqSet, fetchOpts))
						if ferr != nil {
							return fmt.Errorf("拉取邮件内容失败: %w", ferr)
						}
						for _, n := range chunk {
							fetchedSeqs[n] = true
						}
						batchMsgs := make([]Message, 0, len(fetched))
						for _, item := range fetched {
							msg, completeTextSecs := p.convertIMAPMessageWithMeta(item, bodySection, partialLimit, targetBox, folderRole)
							matched := verifyFetchedSearchMatch(msg, q, searchField, opts.AltQueries)
							if !matched && trustTruncatedBody &&
								(searchField == SearchFieldAll || searchField == SearchFieldBody) &&
								msg.BodyTruncated {
								matched = fetchAndVerifyTruncatedBodyLocked(
									ctx, c, conn, item.SeqNum, item.BodyStructure, completeTextSecs,
									&msg, q, searchField, opts.AltQueries,
								)
							}
							if !matched {
								continue
							}
							batchMsgs = append(batchMsgs, msg)
						}
						sort.SliceStable(batchMsgs, func(i, j int) bool {
							return batchMsgs[i].Date.After(batchMsgs[j].Date)
						})
						if len(batchMsgs) > remain-addedTotal {
							batchMsgs = batchMsgs[:remain-addedTotal]
						}
						addedTotal += len(batchMsgs)
						messages = append(messages, batchMsgs...)
						if opts.OnBatch != nil && len(batchMsgs) > 0 {
							opts.OnBatch(batchMsgs)
						}
					}
					return nil
				}

				acctSnap := p.accountConfig()
				nonASCII := !isASCIIString(q)
				reliableUTF8 := supportsReliableUTF8Search(acctSnap.Provider, c.Caps())
				serverBroken := false

				// 1. 优先执行轻量、单键的邮件头/条件 SEARCH
				headerNums, headerBroken := searchMailboxByFieldLocked(ctx, c, conn, acctSnap.Email, targetBox, sel.NumMessages, q, searchField, opts.AltQueries)
				if headerBroken {
					serverBroken = true
				}
				if len(headerNums) > 0 && ctx.Err() == nil {
					if ferr := fetchSearchSeqs(headerNums, maxResults-len(messages), false); ferr != nil {
						return ferr
					}
				}

				// 2. 附件名搜索：仅当非 ASCII 或服务端搜索未命中时，轻量扫描 BODYSTRUCTURE（零正文流量），凑满即停
				if searchField == SearchFieldAttachment && len(messages) < maxResults && ctx.Err() == nil {
					needAttachScan := nonASCII || serverBroken || len(headerNums) == 0
					if needAttachScan {
						maxScan := searchEnvelopeScanLimit(folderRole)
						if ferr := scanMailboxAttachmentsLocked(ctx, c, conn, sel.NumMessages, maxScan, q, fetchedSeqs, func(hitSeqs []uint32) (bool, error) {
							if err := fetchSearchSeqs(hitSeqs, maxResults-len(messages), false); err != nil {
								return true, err
							}
							return len(messages) >= maxResults, nil
						}); ferr != nil {
							return ferr
						}
					}
				}

				// 3. 轻量 UID+ENVELOPE 批扫描兜底：
				//    - 服务端 SEARCH 报错或异常吐全箱时触发；
				//    - 非 ASCII 关键词在老旧 IMAP4rev1 服务器上 0 命中时触发（现代 UTF-8/ESEARCH 邮箱不触发，保持零额外开销）。
				needEnvelopeFallback := serverBroken || (nonASCII && len(headerNums) == 0 && !reliableUTF8)
				if searchField != SearchFieldBody && searchField != SearchFieldAttachment &&
					needEnvelopeFallback && len(messages) < maxResults && ctx.Err() == nil {
					maxScan := searchEnvelopeScanLimit(folderRole)
					if ferr := scanMailboxEnvelopesLocked(ctx, c, conn, sel.NumMessages, maxScan, q, searchField, opts.AltQueries, fetchedSeqs, func(hitSeqs []uint32) (bool, error) {
						if err := fetchSearchSeqs(hitSeqs, maxResults-len(messages), false); err != nil {
							return true, err
						}
						return len(messages) >= maxResults, nil
					}); ferr != nil {
						return ferr
					}
				}

				// 4. 正文/全字段补齐：仅在 All / Body 模式且仍有配额时调用单键 BODY/TEXT 搜索
				if (searchField == SearchFieldAll || searchField == SearchFieldBody) &&
					!serverBroken && len(messages) < maxResults && ctx.Err() == nil {
					fullNums, fullBogus := searchMailboxBodyLocked(ctx, c, conn, acctSnap.Email, targetBox, sel.NumMessages, q, searchField)
					if len(fullNums) > 0 && !fullBogus {
						if ferr := fetchSearchSeqs(fullNums, maxResults-len(messages), true); ferr != nil {
							return ferr
						}
					}
				}

				sort.SliceStable(messages, func(i, j int) bool {
					return messages[i].Date.After(messages[j].Date)
				})
			}
		} else {
			// 非搜索模式：检测 UIDVALIDITY 变更、支持稳定 UID 游标 BeforeUID 与兼容 BeforeSeq 翻页
			if opts.CachedUIDValidity > 0 && sel.UIDValidity > 0 && opts.CachedUIDValidity != sel.UIDValidity {
				if opts.OnUIDValidityChanged != nil {
					opts.OnUIDValidityChanged(sel.UIDValidity)
				}
			}
			var oldestUID uint32
			if opts.BeforeUID == 1 || (opts.BeforeUID == 0 && opts.BeforeSeq == 1) {
				result = &SyncResult{
					Folders:       folders,
					Messages:      nil,
					SyncedAt:      time.Now(),
					TotalMessages: sel.NumMessages,
					OldestSeq:     1,
					OldestUID:     1,
					HasMore:       false,
					UIDValidity:   sel.UIDValidity,
				}
				return nil
			}
			if sel.NumMessages > 0 && opts.BeforeUID > 1 {
				// 稳定 UID 游标翻页：使用 UID SEARCH UID 1:(BeforeUID-1)，完全免疫翻页期间 EXPUNGE 序列号漂移
				var uidRange imap.UIDSet
				uidRange.AddRange(1, imap.UID(opts.BeforeUID-1))
				applyConnDeadline(ctx, conn, 15*time.Second)
				sdata, serr := c.UIDSearch(&imap.SearchCriteria{
					UID: []imap.UIDSet{uidRange},
				}, nil).Wait()
				if serr != nil {
					return fmt.Errorf("按 UID 分页检索历史邮件失败: %w", serr)
				}
				allUIDs := sdata.AllUIDs()
				sort.Slice(allUIDs, func(i, j int) bool { return allUIDs[i] < allUIDs[j] })
				if len(allUIDs) > 0 {
					canUseCache := len(opts.CachedUIDs) > 0 &&
						(opts.CachedUIDValidity == 0 || sel.UIDValidity == 0 || opts.CachedUIDValidity == sel.UIDValidity)
					var windowUIDs []imap.UID
					windowUIDs, oldestUID, hasMore = selectOlderUIDWindow(allUIDs, maxResults, opts.CachedUIDs, canUseCache)

					const (
						firstBatchSize = 4
						nextBatchSize  = 8
					)
					messages = make([]Message, 0, len(windowUIDs))
					var (
						missingUIDs   []imap.UID
						cachedHitUIDs []imap.UID
					)
					if canUseCache {
						for _, u := range windowUIDs {
							if _, ok := opts.CachedUIDs[uint32(u)]; ok {
								cachedHitUIDs = append(cachedHitUIDs, u)
							} else {
								missingUIDs = append(missingUIDs, u)
							}
						}
						if len(cachedHitUIDs) > 0 {
							var hitSet imap.UIDSet
							hitSet.AddNum(cachedHitUIDs...)
							applyConnDeadline(ctx, conn, 15*time.Second)
							flagMetas, ferr := collectFetchSafe(ctx, c.Fetch(hitSet, &imap.FetchOptions{
								UID:   true,
								Flags: true,
							}))
							if ferr != nil {
								return ferr
							}
							refreshed := applyFetchedFlagsToCached(flagMetas, opts.CachedUIDs, targetBox, folderRole)
							for _, u := range cachedHitUIDs {
								if upd, ok := refreshed[uint32(u)]; ok {
									messages = append(messages, upd)
								} else if cached, ok := opts.CachedUIDs[uint32(u)]; ok {
									messages = append(messages, cached)
								}
								reusedCount++
							}
						}
					} else {
						missingUIDs = append(missingUIDs, windowUIDs...)
					}

					batchIdx := 0
					for pos := len(missingUIDs); pos > 0; {
						if err := ctx.Err(); err != nil {
							return err
						}
						batchSize := nextBatchSize
						if batchIdx == 0 {
							batchSize = firstBatchSize
						}
						batchIdx++
						lo := max(0, pos-batchSize)
						chunk := missingUIDs[lo:pos]
						pos = lo

						var batchUIDSet imap.UIDSet
						batchUIDSet.AddNum(chunk...)
						applyConnDeadline(ctx, conn, 20*time.Second)
						fetched, err := collectFetchSafe(ctx, c.Fetch(batchUIDSet, fetchOpts))
						if err != nil {
							return fmt.Errorf("按 UID 拉取历史邮件内容失败: %w", err)
						}
						batchMsgs := make([]Message, 0, len(fetched))
						for _, item := range fetched {
							batchMsgs = append(batchMsgs, p.convertIMAPMessage(item, bodySection, partialLimit, targetBox, folderRole))
						}
						sort.SliceStable(batchMsgs, func(i, j int) bool {
							return batchMsgs[i].Date.After(batchMsgs[j].Date)
						})
						messages = append(messages, batchMsgs...)
						fetchedCount += len(batchMsgs)
						if opts.OnBatch != nil && len(batchMsgs) > 0 {
							opts.OnBatch(batchMsgs)
						}
					}
					sort.SliceStable(messages, func(i, j int) bool {
						return messages[i].Date.After(messages[j].Date)
					})
				}
			} else if sel.NumMessages > 0 {
				var end uint32
				if opts.BeforeSeq == 0 {
					end = sel.NumMessages
				} else {
					end = opts.BeforeSeq - 1
					if end > sel.NumMessages {
						end = sel.NumMessages
					}
				}
				if end == 0 {
					result = &SyncResult{
						Folders:       folders,
						Messages:      nil,
						SyncedAt:      time.Now(),
						TotalMessages: sel.NumMessages,
						OldestSeq:     1,
						HasMore:       false,
						UIDValidity:   sel.UIDValidity,
					}
					return nil
				}

				var start uint32 = 1
				if end > uint32(maxResults) {
					start = end - uint32(maxResults) + 1
				}

				// 首批仅拉取最新 4 封确保首屏毫秒级出内容，后续按每批 8 封分段 Fetch 并通过 OnBatch 流式回传渲染
				const (
					firstBatchSize uint32 = 4
					nextBatchSize  uint32 = 8
				)
				messages = make([]Message, 0, end-start+1)

				// 若本地已缓存该文件夹邮件且 UIDVALIDITY 有效，先发极轻量的 UID+FLAGS 列表校验，
				// 直接复用本地正文缓存并同步最新已读/红旗标记，仅下载真正缺失的新邮件正文。
				canUseCache := len(opts.CachedUIDs) > 0 &&
					(opts.CachedUIDValidity == 0 || sel.UIDValidity == 0 || opts.CachedUIDValidity == sel.UIDValidity)
				var missingSeqs []uint32
				if canUseCache {
					var metaSet imap.SeqSet
					metaSet.AddRange(start, end)
					verifyMsgID := opts.CachedUIDValidity == 0 && sel.UIDValidity > 0
					metaOpts := &imap.FetchOptions{
						UID:      true,
						Flags:    true,
						Envelope: verifyMsgID,
					}
					applyConnDeadline(ctx, conn, 15*time.Second)
					metaFetched, merr := collectFetchSafe(ctx, c.Fetch(metaSet, metaOpts))
					if merr != nil {
						return fmt.Errorf("校验文件夹增量列表失败: %w", merr)
					}
					reused, missing := planIncrementalWindow(start, end, targetBox, folderRole, metaFetched, opts.CachedUIDs, verifyMsgID)
					reusedCount = len(reused)
					messages = append(messages, reused...)
					missingSeqs = missing
				} else {
					missingSeqs = make([]uint32, 0, end-start+1)
					for seq := start; seq <= end; seq++ {
						missingSeqs = append(missingSeqs, seq)
					}
				}

				batchIdx := 0
				for pos := len(missingSeqs); pos > 0; {
					if err := ctx.Err(); err != nil {
						return err
					}
					batchSize := int(nextBatchSize)
					if batchIdx == 0 {
						batchSize = int(firstBatchSize)
					}
					batchIdx++
					lo := max(0, pos-batchSize)
					chunk := missingSeqs[lo:pos]
					pos = lo

					var batchSet imap.SeqSet
					batchSet.AddNum(chunk...)

					// 每批单独续期连接超时，避免大批量同步被单次默认超时误杀
					applyConnDeadline(ctx, conn, 20*time.Second)
					fetched, err := collectFetchSafe(ctx, c.Fetch(batchSet, fetchOpts))
					if err != nil {
						return fmt.Errorf("拉取邮件内容失败: %w", err)
					}
					batchMsgs := make([]Message, 0, len(fetched))
					for _, item := range fetched {
						batchMsgs = append(batchMsgs, p.convertIMAPMessage(item, bodySection, partialLimit, targetBox, folderRole))
					}
					sort.SliceStable(batchMsgs, func(i, j int) bool {
						return batchMsgs[i].Date.After(batchMsgs[j].Date)
					})
					messages = append(messages, batchMsgs...)
					fetchedCount += len(batchMsgs)
					if opts.OnBatch != nil && len(batchMsgs) > 0 {
						opts.OnBatch(batchMsgs)
					}
				}
				sort.SliceStable(messages, func(i, j int) bool {
					return messages[i].Date.After(messages[j].Date)
				})
				oldestSeq = start
				oldestUID = minUIDInMessages(messages, targetBox)
				hasMore = start > 1
			}
			var updatedOlder []Message
			// 常规最新窗口同步时，顺带对窗口之外本地仍标记未读的历史 UID 发一次极轻量的 UID FETCH (UID FLAGS)，
			// 确保即使今日收信超过单次同步上限，另一台设备标为已读的较早邮件也能准确同步。
			if opts.BeforeSeq == 0 && opts.BeforeUID == 0 && oldestUID > 1 && len(opts.CachedUIDs) > 0 &&
				(opts.CachedUIDValidity == 0 || sel.UIDValidity == 0 || opts.CachedUIDValidity == sel.UIDValidity) && ctx.Err() == nil {
				olderUIDs := collectOlderUnreadUIDs(opts.CachedUIDs, oldestUID, 200)
				for pos := 0; pos < len(olderUIDs) && ctx.Err() == nil; pos += imapBatchOpChunkSize {
					endPos := min(pos+imapBatchOpChunkSize, len(olderUIDs))
					var uidSet imap.UIDSet
					uidSet.AddNum(olderUIDs[pos:endPos]...)
					applyConnDeadline(ctx, conn, 15*time.Second)
					flagMetas, ferr := collectFetchSafe(ctx, c.Fetch(uidSet, &imap.FetchOptions{
						UID:   true,
						Flags: true,
					}))
					if ferr != nil {
						log.Printf("[mail] 校验窗口外历史未读标志失败 (folder=%q): %v", targetBox, ferr)
						// collectFetchSafe 异常退出可能残留未排空的 FETCH 响应，必须立即关闭底层连接防止连接池死锁
						if conn != nil {
							_ = conn.Close()
						}
						break
					}
					refreshed := applyFetchedFlagsToCached(flagMetas, opts.CachedUIDs, targetBox, folderRole)
					for _, u := range olderUIDs[pos:endPos] {
						upd, ok := refreshed[uint32(u)]
						if !ok {
							continue
						}
						prev := opts.CachedUIDs[uint32(u)]
						if upd.Unread != prev.Unread || upd.Starred != prev.Starred {
							updatedOlder = append(updatedOlder, upd)
						}
					}
				}
			}
			result = &SyncResult{
				Folders:       folders,
				Messages:      messages,
				UpdatedOlder:  updatedOlder,
				SyncedAt:      time.Now(),
				TotalMessages: sel.NumMessages,
				OldestSeq:     oldestSeq,
				OldestUID:     oldestUID,
				HasMore:       hasMore,
				UIDValidity:   sel.UIDValidity,
				ReusedCount:   reusedCount,
				FetchedCount:  fetchedCount,
			}
			return nil
		}

		result = &SyncResult{
			Folders:       folders,
			Messages:      messages,
			SyncedAt:      time.Now(),
			TotalMessages: sel.NumMessages,
			OldestSeq:     oldestSeq,
			OldestUID:     minUIDInMessages(messages, targetBox),
			HasMore:       hasMore,
			UIDValidity:   sel.UIDValidity,
			ReusedCount:   reusedCount,
			FetchedCount:  fetchedCount,
		}
		return nil
	})
	return result, err
}

// planIncrementalWindow 对比远端轻量元数据（UID + Flags）与本地缓存：
// 命中缓存的邮件直接复用本地正文并按最新 Flags 刷新未读/红旗状态，未命中或校验不通过的序号加入缺失列表按需下载。
func planIncrementalWindow(
	start, end uint32,
	targetBox string,
	folderRole FolderRole,
	metas []*imapclient.FetchMessageBuffer,
	cachedUIDs map[uint32]Message,
	verifyMessageID bool,
) (reused []Message, missingSeqs []uint32) {
	if start == 0 || end < start {
		return nil, nil
	}
	reusedSeqs := make(map[uint32]bool, len(metas))
	reused = make([]Message, 0, len(metas))
	for _, item := range metas {
		if item == nil || item.SeqNum < start || item.SeqNum > end || item.UID == 0 {
			continue
		}
		cached, ok := cachedUIDs[uint32(item.UID)]
		if !ok {
			continue
		}
		// 若旧缓存因早期不规范 ENVELOPE 丢失了发件人（头像回退为 "?"），重新拉取一次以自动还原真实发件人
		if strings.TrimSpace(cached.FromName) == "" && strings.TrimSpace(cached.FromEmail) == "" && cached.AvatarText == "?" {
			continue
		}
		if verifyMessageID && item.Envelope != nil {
			envMsgID := strings.TrimSpace(item.Envelope.MessageID)
			cachedMsgID := strings.TrimSpace(cached.MessageID)
			if envMsgID != "" && cachedMsgID != "" && envMsgID != cachedMsgID {
				continue
			}
		}
		cp := cached
		cp.Unread = !slices.Contains(item.Flags, imap.FlagSeen)
		cp.Starred = slices.Contains(item.Flags, imap.FlagFlagged) || folderRole == RoleStarred
		cp.FolderRole = folderRole
		cp.Archived = folderRole == RoleArchive
		cp.Deleted = folderRole == RoleTrash
		if !slices.Contains(cp.FolderIDs, targetBox) {
			cp.FolderIDs = append(append([]string(nil), cp.FolderIDs...), targetBox)
		}
		reused = append(reused, cp)
		reusedSeqs[item.SeqNum] = true
	}
	missingSeqs = make([]uint32, 0, int(end-start+1)-len(reusedSeqs))
	for seq := start; seq <= end; seq++ {
		if !reusedSeqs[seq] {
			missingSeqs = append(missingSeqs, seq)
		}
	}
	return reused, missingSeqs
}

// collectOlderUnreadUIDs 收集处于当前最新同步窗口之外（UID < minWindowUID）且本地仍标记为未读的缓存 UID，
// 按 UID 降序优先返回最新的最多 maxCount 条，供同步时顺带执行轻量 FLAGS 校验。
func collectOlderUnreadUIDs(cachedUIDs map[uint32]Message, minWindowUID uint32, maxCount int) []imap.UID {
	if len(cachedUIDs) == 0 || minWindowUID <= 1 || maxCount <= 0 {
		return nil
	}
	uids := make([]uint32, 0)
	for uid, msg := range cachedUIDs {
		if uid > 0 && uid < minWindowUID && msg.Unread && !msg.Deleted {
			uids = append(uids, uid)
		}
	}
	if len(uids) == 0 {
		return nil
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] > uids[j] })
	if len(uids) > maxCount {
		uids = uids[:maxCount]
	}
	out := make([]imap.UID, len(uids))
	for i, u := range uids {
		out[i] = imap.UID(u)
	}
	return out
}

// applyFetchedFlagsToCached 将服务端返回的最新 UID+FLAGS 合并到本地缓存邮件副本中，刷新已读与红旗状态。
func applyFetchedFlagsToCached(
	metas []*imapclient.FetchMessageBuffer,
	cachedUIDs map[uint32]Message,
	targetBox string,
	folderRole FolderRole,
) map[uint32]Message {
	if len(metas) == 0 || len(cachedUIDs) == 0 {
		return nil
	}
	out := make(map[uint32]Message, len(metas))
	for _, item := range metas {
		if item == nil || item.UID == 0 {
			continue
		}
		cached, ok := cachedUIDs[uint32(item.UID)]
		if !ok {
			continue
		}
		cp := cached
		cp.Unread = !slices.Contains(item.Flags, imap.FlagSeen)
		cp.Starred = slices.Contains(item.Flags, imap.FlagFlagged) || folderRole == RoleStarred
		if targetBox != "" && !slices.Contains(cp.FolderIDs, targetBox) {
			cp.FolderIDs = append(append([]string(nil), cp.FolderIDs...), targetBox)
		}
		out[uint32(item.UID)] = cp
	}
	return out
}

const (
	imapSearchEnvelopeMaxScanPrimary = 2500 // 主目录（收件箱/已发送/归档）信封兜底扫描上限
	imapSearchEnvelopeMaxScanOther   = 1000 // 自定义目录信封兜底扫描上限
)

func searchEnvelopeScanLimit(role FolderRole) uint32 {
	switch role {
	case RoleInbox, RoleSent, RoleArchive:
		return imapSearchEnvelopeMaxScanPrimary
	default:
		return imapSearchEnvelopeMaxScanOther
	}
}

const (
	imapSearchVerifyPartMaxBytes  = 1 << 20 // 定向文本正文核验单分段上限 1 MiB（跳过附件与内嵌图片）
	imapSearchVerifyTotalMaxBytes = 2 << 20 // 单封邮件定向文本正文核验累计上限 2 MiB
	imapSearchVerifyMaxParts      = 4       // 单封邮件最多补拉 4 个缺失文本分段
)

type imapTextPartSpec struct {
	partPath  []int
	section   string
	mediaType string
	encoding  string
	charset   string
	size      uint32
}

// collectBodyTextParts 从 IMAP BODYSTRUCTURE 中提取所有非附件文字正文分段（text/plain 与 text/html）。
func collectBodyTextParts(bs imap.BodyStructure) []imapTextPartSpec {
	if bs == nil {
		return nil
	}
	var out []imapTextPartSpec
	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		ct := strings.ToLower(strings.TrimSpace(sp.MediaType()))
		if ct == "" {
			ct = "text/plain"
		}
		if ct != "text/plain" && ct != "text/html" {
			return true
		}
		if d := sp.Disposition(); d != nil && strings.EqualFold(strings.TrimSpace(d.Value), "attachment") {
			return true
		}
		secPath := slices.Clone(path)
		if len(secPath) == 0 {
			secPath = []int{1}
		}
		cs := ""
		for k, v := range sp.Params {
			if strings.EqualFold(k, "charset") {
				cs = strings.TrimSpace(v)
				break
			}
		}
		out = append(out, imapTextPartSpec{
			partPath:  secPath,
			section:   formatIMAPPartPath(secPath),
			mediaType: ct,
			encoding:  sp.Encoding,
			charset:   cs,
			size:      sp.Size,
		})
		return true
	})
	return out
}

// missingBodyTextParts 返回尚未在前 64 KiB 完整解出的正文文本分段；
// 若全部文本分段已在前 64 KiB 完整读到 MIME 边界（例如带大附件的普通邮件），返回空切片，无需任何额外网络请求。
func missingBodyTextParts(bs imap.BodyStructure, completeSections map[string]bool) []imapTextPartSpec {
	parts := collectBodyTextParts(bs)
	if len(parts) == 0 {
		return nil
	}
	var missing []imapTextPartSpec
	for _, sp := range parts {
		if !completeSections[sp.section] {
			missing = append(missing, sp)
		}
	}
	return missing
}

// verifyFetchedSearchMatch 对拉回的候选邮件执行严格字段核验，严禁仅因邮件体积/附件超 64 KiB 而免检放行。
func verifyFetchedSearchMatch(msg Message, q string, field SearchField, altQueries []string) bool {
	return MessageMatchesSearchField(msg, q, field, altQueries...)
}

// fetchAndVerifyTruncatedBodyLocked 仅在邮件的文字正文分段确实未在前 64 KiB 完整读出时，
// 通过 BODY.PEEK[partPath] 定向拉取缺失文本分段（完全跳过大附件与内嵌图）并严格核验是否命中关键词。
func fetchAndVerifyTruncatedBodyLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	seqNum uint32,
	bs imap.BodyStructure,
	completeTextSections map[string]bool,
	msg *Message,
	q string,
	field SearchField,
	altQueries []string,
) bool {
	if msg == nil || seqNum == 0 || ctx.Err() != nil {
		return false
	}

	var specs []imapTextPartSpec
	if bs != nil {
		specs = missingBodyTextParts(bs, completeTextSections)
		if len(specs) == 0 {
			// 所有文字正文分段已在前 64 KiB 内完整读出，仅附件/图片被截断，零额外流量直接淘汰
			return false
		}
	} else {
		// 极少数不返回 BODYSTRUCTURE 的老旧服务器兜底仅拉取第 1 分段前 512 KiB
		specs = []imapTextPartSpec{{
			partPath:  []int{1},
			section:   "1",
			mediaType: "text/plain",
		}}
	}

	type fetchPartReq struct {
		spec imapTextPartSpec
		sec  *imap.FetchItemBodySection
	}
	var (
		reqs      []fetchPartReq
		sections  []*imap.FetchItemBodySection
		budgetRem = int64(imapSearchVerifyTotalMaxBytes)
	)
	for _, sp := range specs {
		if len(reqs) >= imapSearchVerifyMaxParts || budgetRem <= 0 {
			break
		}
		partLimit := int64(imapSearchVerifyPartMaxBytes)
		if bs == nil {
			partLimit = 512 * 1024
		}
		if partLimit > budgetRem {
			partLimit = budgetRem
		}
		sec := &imap.FetchItemBodySection{
			Part: sp.partPath,
			Peek: true,
		}
		// 仅当未返回 BODYSTRUCTURE、未标明大小或单分段超出上限时才附带部分偏移参数，
		// 常规文本分段直接发送标准 BODY.PEEK[part] 以兼容老旧企业邮服务器。
		if bs == nil || sp.size == 0 || int64(sp.size) > partLimit {
			sec.Partial = &imap.SectionPartial{Offset: 0, Size: partLimit}
		}
		reqs = append(reqs, fetchPartReq{spec: sp, sec: sec})
		sections = append(sections, sec)
		if bs != nil && sp.size > 0 && int64(sp.size) < partLimit {
			budgetRem -= int64(sp.size)
		} else {
			budgetRem -= partLimit
		}
	}
	if len(sections) == 0 {
		return false
	}

	var seqSet imap.SeqSet
	seqSet.AddNum(seqNum)
	applyConnDeadline(ctx, conn, 10*time.Second)
	items, err := collectFetchSafe(ctx, c.Fetch(seqSet, &imap.FetchOptions{
		BodySection: sections,
	}))
	if err != nil {
		// FETCH literal 读错/超时后必须关闭底层连接，避免 go-imap 后台读循环卡死在 <-done 污染连接池
		if conn != nil {
			_ = conn.Close()
		}
		return false
	}
	if len(items) == 0 {
		return false
	}

	var extraPlainParts []string
	var extraHTML string
	for _, req := range reqs {
		rawPart := items[0].FindBodySection(req.sec)
		if len(rawPart) == 0 {
			continue
		}
		decoded, derr := decodeIMAPPartBytes(rawPart, req.spec.encoding, imapSearchVerifyPartMaxBytes)
		if derr != nil || len(decoded) == 0 {
			continue
		}
		text := DecodeCharsetBytes(decoded, req.spec.charset)
		if strings.TrimSpace(text) == "" {
			continue
		}
		if req.spec.mediaType == "text/html" {
			if extraHTML == "" {
				extraHTML = text
			}
			if plain := HTMLToPlainText(text); plain != "" {
				extraPlainParts = append(extraPlainParts, plain)
			}
		} else {
			extraPlainParts = append(extraPlainParts, strings.TrimSpace(text))
		}
	}
	if len(extraPlainParts) == 0 && extraHTML == "" {
		return false
	}

	probe := *msg
	joinedExtra := strings.Join(extraPlainParts, "\n")
	if joinedExtra != "" {
		if probe.BodyText == "" {
			probe.BodyText = joinedExtra
		} else if !strings.Contains(probe.BodyText, joinedExtra) {
			probe.BodyText = probe.BodyText + "\n" + joinedExtra
		}
	}
	if probe.BodyHTML == "" && extraHTML != "" {
		probe.BodyHTML = extraHTML
	}
	if !MessageMatchesSearchField(probe, q, field, altQueries...) {
		return false
	}

	// 核验真命中后把补齐的正文写回 msg，便于搜索结果高亮上下文并写入本地 FTS5
	msg.BodyText = probe.BodyText
	if msg.BodyHTML == "" && extraHTML != "" {
		msg.BodyHTML = extraHTML
	}
	msg.Snippet = BuildSnippet("", msg.BodyText, msg.BodyHTML)
	return true
}

func splitRawSearchTerms(raw string) []string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return nil
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// supportsReliableUTF8Search 判断服务端是否具备可靠的现代 UTF-8 SEARCH 能力；
// 对具备此类能力的标准邮箱（Gmail / iCloud / Outlook / 支持 IMAP4rev2/UTF8=ACCEPT/ESEARCH 的邮局），
// 服务端正常返回 0 条时无需再额外触发轻量 ENVELOPE 扫描，保持零多余开销。
func supportsReliableUTF8Search(provider ProviderType, caps imap.CapSet) bool {
	switch provider {
	case ProviderGmail, ProviderICloud, ProviderOutlook:
		return true
	}
	if caps == nil {
		return false
	}
	return caps.Has(imap.CapIMAP4rev2) ||
		caps.Has(imap.CapUTF8Accept) ||
		caps.Has(imap.CapESearch) ||
		caps.Has(imap.Cap("X-GM-EXT-1"))
}

// runSingleIMAPSearchLocked 执行单键标准 IMAP SEARCH，并检测部分非标准服务器「解析异常却返回整箱序号」的脏响应。
func runSingleIMAPSearchLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	acctEmail, box string,
	totalMsgs uint32,
	keyLabel string,
	crit *imap.SearchCriteria,
	verifyField SearchField,
	verifyHeader bool,
	q string,
	altQueries []string,
) (nums []uint32, ok bool, bogus bool) {
	if ctx.Err() != nil {
		return nil, false, false
	}
	applyConnDeadline(ctx, conn, 8*time.Second)
	sr, err := c.Search(crit, nil).Wait()
	if err != nil {
		log.Printf("[imap-search] %s (%s) %s SEARCH 失败 (queryLen=%d): %v", acctEmail, box, keyLabel, len([]rune(q)), err)
		return nil, false, false
	}
	nums = sr.AllSeqNums()
	if len(nums) == 0 {
		return nil, true, false
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })

	// 异常吐全箱检测：若返回条数达到总邮件数 90% 及以上，抽样拉最新 3 封核验是否真命中
	if totalMsgs >= 20 && len(nums) >= int(totalMsgs)*9/10 {
		if verifyHeader {
			sampleN := 3
			if len(nums) < sampleN {
				sampleN = len(nums)
			}
			var seqSet imap.SeqSet
			seqSet.AddNum(nums[len(nums)-sampleN:]...)
			applyConnDeadline(ctx, conn, 8*time.Second)
			items, ferr := collectFetchSafe(ctx, c.Fetch(seqSet, &imap.FetchOptions{
				UID:      true,
				Envelope: true,
			}))
			if ferr != nil {
				if conn != nil {
					_ = conn.Close()
				}
				return nil, false, true
			}
			if len(items) > 0 {
				matched := 0
				for _, item := range items {
					if envelopeMatchesSearch(item.Envelope, q, verifyField, altQueries) {
						matched++
					}
				}
				if matched == 0 {
					log.Printf("[imap-search] %s (%s) %s SEARCH 异常返回全箱 (%d/%d) 且抽样 0 命中，已丢弃并切换兜底扫描",
						acctEmail, box, keyLabel, len(nums), totalMsgs)
					return nil, false, true
				}
			}
		} else if len([]rune(q)) >= 3 {
			// 长词全文检索返回 90%+ 整箱，高概率为服务端忽略条件，直接丢弃防拉爆无关邮件
			log.Printf("[imap-search] %s (%s) %s SEARCH 异常返回全箱 (%d/%d)，已丢弃",
				acctEmail, box, keyLabel, len(nums), totalMsgs)
			return nil, false, true
		} else {
			// 1~2 字短词全文检索返回 90%+ 整箱时，抽样拉最新 3 封严格核验正文与信封，0 命中立即判定脏响应丢弃
			sampleN := 3
			if len(nums) < sampleN {
				sampleN = len(nums)
			}
			var seqSet imap.SeqSet
			seqSet.AddNum(nums[len(nums)-sampleN:]...)
			sampleSec := &imap.FetchItemBodySection{
				Peek:    true,
				Partial: &imap.SectionPartial{Offset: 0, Size: imapSearchPartialBodyBytes},
			}
			applyConnDeadline(ctx, conn, 10*time.Second)
			items, ferr := collectFetchSafe(ctx, c.Fetch(seqSet, &imap.FetchOptions{
				UID:           true,
				Envelope:      true,
				RFC822Size:    true,
				BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
				BodySection:   []*imap.FetchItemBodySection{sampleSec},
			}))
			if ferr != nil {
				if conn != nil {
					_ = conn.Close()
				}
				return nil, false, true
			}
			if len(items) > 0 {
				matched := 0
				for _, item := range items {
					if sampleItemMatchesBodySearchLocked(ctx, c, conn, item, sampleSec, q, verifyField, altQueries) {
						matched++
						break
					}
				}
				if matched == 0 {
					log.Printf("[imap-search] %s (%s) %s SEARCH 短词异常返回全箱 (%d/%d) 且抽样 0 命中，已丢弃",
						acctEmail, box, keyLabel, len(nums), totalMsgs)
					return nil, false, true
				}
			}
		}
	}
	return nums, true, false
}

// sampleItemMatchesBodySearchLocked 对全箱异常抽样拉回的单封候选邮件执行严格正文与信封核验。
func sampleItemMatchesBodySearchLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	item *imapclient.FetchMessageBuffer,
	sec *imap.FetchItemBodySection,
	q string,
	field SearchField,
	altQueries []string,
) bool {
	if item == nil {
		return false
	}
	if NormalizeSearchField(field) == SearchFieldAll && envelopeMatchesSearch(item.Envelope, q, SearchFieldAll, altQueries) {
		return true
	}
	raw := item.FindBodySection(sec)
	var parsed ParsedBody
	if len(raw) > 0 {
		parsed = ParseMIMEBody(raw)
	}
	msg := Message{
		Snippet:       BuildSnippet("", parsed.Text, parsed.HTML),
		BodyText:      parsed.Text,
		BodyHTML:      parsed.HTML,
		BodyTruncated: int64(len(raw)) >= imapSearchPartialBodyBytes || (item.RFC822Size > 0 && int64(len(raw)) < item.RFC822Size),
	}
	if env := item.Envelope; env != nil {
		msg.Subject = DecodeHeader(env.Subject)
		msg.FromName, msg.FromEmail = resolveIMAPFrom(env, parsed)
		for _, a := range env.To {
			if a.Name != "" {
				msg.To = append(msg.To, fmt.Sprintf("%s <%s>", DecodeHeader(a.Name), a.Addr()))
			} else {
				msg.To = append(msg.To, a.Addr())
			}
		}
		for _, a := range env.Cc {
			msg.Cc = append(msg.Cc, a.Addr())
		}
	}
	if item.BodyStructure != nil {
		msg.Attachments = mergeAttachmentsWithBodyStructure(item.BodyStructure, parsed.Attachments, parsed.HTML, parsed.InlineData, msg.BodyTruncated)
	}
	if verifyFetchedSearchMatch(msg, q, field, altQueries) {
		return true
	}
	if msg.BodyTruncated {
		return fetchAndVerifyTruncatedBodyLocked(
			ctx, c, conn, item.SeqNum, item.BodyStructure, parsed.CompleteTextSections,
			&msg, q, field, altQueries,
		)
	}
	return false
}

// searchMailboxByFieldLocked 按 SearchField 发出最基础的单键 SEARCH（不使用嵌套 OR），
// 同时支持用中文联系人反查出的 ASCII AltQueries 直接高速命中历史往来邮件。
func searchMailboxByFieldLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	acctEmail, box string,
	totalMsgs uint32,
	q string,
	field SearchField,
	altQueries []string,
) (nums []uint32, serverBroken bool) {
	f := NormalizeSearchField(field)
	if f == SearchFieldBody {
		return nil, false
	}

	seen := make(map[uint32]bool)
	addNums := func(res []uint32) {
		for _, n := range res {
			if !seen[n] {
				seen[n] = true
				nums = append(nums, n)
			}
		}
	}

	runHeader := func(key, val string, vf SearchField) (ok, bogus bool) {
		terms := splitRawSearchTerms(val)
		if len(terms) == 0 {
			return true, false
		}
		headers := make([]imap.SearchCriteriaHeaderField, 0, len(terms))
		for _, term := range terms {
			headers = append(headers, imap.SearchCriteriaHeaderField{Key: key, Value: term})
		}
		crit := &imap.SearchCriteria{Header: headers}
		res, ok, bogus := runSingleIMAPSearchLocked(ctx, c, conn, acctEmail, box, totalMsgs, key, crit, vf, true, q, altQueries)
		if ok {
			addNums(res)
		} else {
			serverBroken = true
		}
		return ok, bogus
	}

	// 1. 若有中文姓名反查出的纯 ASCII 邮箱地址，优先用 ASCII 发单键 FROM/TO/CC（绝大多数邮局毫秒命中）
	for _, alt := range altQueries {
		if ctx.Err() != nil {
			break
		}
		switch f {
		case SearchFieldFrom:
			if _, bogus := runHeader("From", alt, SearchFieldFrom); bogus {
				return nil, true
			}
		case SearchFieldTo:
			if _, bogus := runHeader("To", alt, SearchFieldTo); bogus {
				return nil, true
			}
			if _, bogus := runHeader("Cc", alt, SearchFieldTo); bogus {
				return nil, true
			}
		case SearchFieldAll:
			if _, bogus := runHeader("From", alt, SearchFieldAll); bogus {
				return nil, true
			}
			if _, bogus := runHeader("To", alt, SearchFieldAll); bogus {
				return nil, true
			}
			if _, bogus := runHeader("Cc", alt, SearchFieldAll); bogus {
				return nil, true
			}
		}
	}

	// 2. 主关键词单键查询
	switch f {
	case SearchFieldFrom:
		runHeader("From", q, SearchFieldFrom)
	case SearchFieldTo:
		if _, bogus := runHeader("To", q, SearchFieldTo); !bogus {
			runHeader("Cc", q, SearchFieldTo)
		}
	case SearchFieldSubject:
		runHeader("Subject", q, SearchFieldSubject)
	case SearchFieldAttachment:
		// 仅纯 ASCII 附件名尝试一次 TEXT 快搜，随后结合 BODYSTRUCTURE 精确核验/兜底
		if isASCIIString(q) {
			if terms := splitRawSearchTerms(q); len(terms) > 0 {
				res, ok, bogus := runSingleIMAPSearchLocked(ctx, c, conn, acctEmail, box, totalMsgs, "TEXT",
					&imap.SearchCriteria{Text: terms}, SearchFieldAttachment, false, q, nil)
				if ok {
					addNums(res)
				} else if bogus {
					serverBroken = true
				}
			}
		}
	default: // SearchFieldAll
		for _, key := range []string{"Subject", "From", "To", "Cc"} {
			if ctx.Err() != nil {
				break
			}
			_, bogus := runHeader(key, q, SearchFieldAll)
			if bogus {
				// 检测到服务端对单键也吐全箱，立即停止后续同类探测，交由信封扫描兜底
				break
			}
		}
	}

	sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
	return nums, serverBroken
}

// searchMailboxBodyLocked 对正文或全字段执行单键 BODY/TEXT 检索。
func searchMailboxBodyLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	acctEmail, box string,
	totalMsgs uint32,
	q string,
	field SearchField,
) (nums []uint32, bogus bool) {
	terms := splitRawSearchTerms(q)
	if len(terms) == 0 {
		return nil, false
	}
	f := NormalizeSearchField(field)
	if f == SearchFieldBody {
		res, ok, b := runSingleIMAPSearchLocked(ctx, c, conn, acctEmail, box, totalMsgs, "BODY",
			&imap.SearchCriteria{Body: terms}, SearchFieldBody, false, q, nil)
		if ok {
			return res, false
		}
		if b {
			return nil, true
		}
		res, ok, b = runSingleIMAPSearchLocked(ctx, c, conn, acctEmail, box, totalMsgs, "TEXT",
			&imap.SearchCriteria{Text: terms}, SearchFieldBody, false, q, nil)
		if ok {
			return res, false
		}
		return nil, b
	}

	res, ok, b := runSingleIMAPSearchLocked(ctx, c, conn, acctEmail, box, totalMsgs, "TEXT",
		&imap.SearchCriteria{Text: terms}, SearchFieldAll, false, q, nil)
	if ok {
		return res, false
	}
	if b {
		return nil, true
	}
	res, ok, b = runSingleIMAPSearchLocked(ctx, c, conn, acctEmail, box, totalMsgs, "BODY",
		&imap.SearchCriteria{Body: terms}, SearchFieldAll, false, q, nil)
	if ok {
		return res, false
	}
	return nil, b
}

// envelopeMatchesSearch 在本地解码 RFC 2047 信封头后按指定搜索字段精准匹配，用于中文兜底扫描与全箱异常抽样核验。
func envelopeMatchesSearch(env *imap.Envelope, q string, field SearchField, altQueries []string) bool {
	if env == nil {
		return false
	}
	tokens := splitSearchTokens(q)
	if len(tokens) == 0 {
		return true
	}
	ql := strings.ToLower(strings.TrimSpace(q))
	alts := make([]string, 0, len(altQueries))
	for _, a := range altQueries {
		if al := strings.ToLower(strings.TrimSpace(a)); al != "" && al != ql {
			alts = append(alts, al)
		}
	}
	matchAltList := func(addrs []imap.Address) bool {
		if len(alts) == 0 {
			return false
		}
		for _, a := range addrs {
			addr := strings.ToLower(a.Addr())
			for _, al := range alts {
				if strings.Contains(addr, al) {
					return true
				}
			}
		}
		return false
	}
	appendAddrs := func(b *strings.Builder, addrs []imap.Address) {
		for _, a := range addrs {
			if name := DecodeHeader(a.Name); name != "" {
				b.WriteString(name)
				b.WriteByte(' ')
			}
			if addr := a.Addr(); addr != "" {
				b.WriteString(addr)
				b.WriteByte(' ')
			}
		}
	}

	switch NormalizeSearchField(field) {
	case SearchFieldFrom:
		if matchAltList(env.From) {
			return true
		}
		var b strings.Builder
		appendAddrs(&b, env.From)
		return textMatchesSearchTokens(b.String(), tokens)
	case SearchFieldTo:
		if matchAltList(env.To) || matchAltList(env.Cc) {
			return true
		}
		var b strings.Builder
		appendAddrs(&b, env.To)
		appendAddrs(&b, env.Cc)
		return textMatchesSearchTokens(b.String(), tokens)
	case SearchFieldSubject:
		return textMatchesSearchTokens(DecodeHeader(env.Subject), tokens)
	case SearchFieldBody, SearchFieldAttachment:
		return false
	default:
		if matchAltList(env.From) || matchAltList(env.To) || matchAltList(env.Cc) {
			return true
		}
		var b strings.Builder
		b.WriteString(DecodeHeader(env.Subject))
		b.WriteByte(' ')
		appendAddrs(&b, env.From)
		appendAddrs(&b, env.To)
		appendAddrs(&b, env.Cc)
		return textMatchesSearchTokens(b.String(), tokens)
	}
}

// scanMailboxEnvelopesLocked 倒序分批仅拉取 UID+ENVELOPE（不拉正文）并在本地解码匹配，
// 解决部分老旧 IMAP 服务器不支持中文 UTF-8 SEARCH 或不解码 RFC 2047 邮件头的问题。
func scanMailboxEnvelopesLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	totalMsgs, maxScan uint32,
	q string,
	field SearchField,
	altQueries []string,
	fetchedSeqs map[uint32]bool,
	onHits func(hitSeqs []uint32) (stop bool, err error),
) error {
	if totalMsgs == 0 || maxScan == 0 {
		return nil
	}
	startSeq := uint32(1)
	if totalMsgs > maxScan {
		startSeq = totalMsgs - maxScan + 1
	}
	for hi := totalMsgs; hi >= startSeq; {
		if err := ctx.Err(); err != nil {
			return err
		}
		lo := startSeq
		if hi > startSeq+imapEnvelopeScanChunkSize-1 {
			lo = hi - imapEnvelopeScanChunkSize + 1
		}
		var seqSet imap.SeqSet
		seqSet.AddRange(lo, hi)
		applyConnDeadline(ctx, conn, 12*time.Second)
		items, err := collectFetchSafe(ctx, c.Fetch(seqSet, &imap.FetchOptions{
			UID:      true,
			Envelope: true,
		}))
		if err != nil {
			return err
		}
		var hits []uint32
		for _, item := range items {
			if item.SeqNum == 0 || fetchedSeqs[item.SeqNum] || item.Envelope == nil {
				continue
			}
			if envelopeMatchesSearch(item.Envelope, q, field, altQueries) {
				hits = append(hits, item.SeqNum)
			}
		}
		if len(hits) > 0 {
			stop, err := onHits(hits)
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
		}
		if lo <= startSeq || lo == 1 {
			break
		}
		hi = lo - 1
	}
	return nil
}

// scanMailboxAttachmentsLocked 倒序分批仅拉取 UID+BODYSTRUCTURE（零正文流量）匹配附件文件名。
func scanMailboxAttachmentsLocked(
	ctx context.Context,
	c *imapclient.Client,
	conn deadlineCloser,
	totalMsgs, maxScan uint32,
	q string,
	fetchedSeqs map[uint32]bool,
	onHits func(hitSeqs []uint32) (stop bool, err error),
) error {
	ql := strings.ToLower(strings.TrimSpace(q))
	if totalMsgs == 0 || maxScan == 0 || ql == "" {
		return nil
	}
	startSeq := uint32(1)
	if totalMsgs > maxScan {
		startSeq = totalMsgs - maxScan + 1
	}
	for hi := totalMsgs; hi >= startSeq; {
		if err := ctx.Err(); err != nil {
			return err
		}
		lo := startSeq
		if hi > startSeq+imapEnvelopeScanChunkSize-1 {
			lo = hi - imapEnvelopeScanChunkSize + 1
		}
		var seqSet imap.SeqSet
		seqSet.AddRange(lo, hi)
		applyConnDeadline(ctx, conn, 12*time.Second)
		items, err := collectFetchSafe(ctx, c.Fetch(seqSet, &imap.FetchOptions{
			UID:           true,
			BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		}))
		if err != nil {
			return err
		}
		var hits []uint32
		for _, item := range items {
			if item.SeqNum == 0 || fetchedSeqs[item.SeqNum] || item.BodyStructure == nil {
				continue
			}
			if bodyStructureMatchesAttachmentName(item.BodyStructure, ql) {
				hits = append(hits, item.SeqNum)
			}
		}
		if len(hits) > 0 {
			stop, err := onHits(hits)
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
		}
		if lo <= startSeq || lo == 1 {
			break
		}
		hi = lo - 1
	}
	return nil
}

func bodyStructureMatchesAttachmentName(bs imap.BodyStructure, qLower string) bool {
	tokens := splitSearchTokens(qLower)
	if bs == nil || len(tokens) == 0 {
		return false
	}
	matched := false
	bs.Walk(func(_ []int, part imap.BodyStructure) bool {
		if matched {
			return false
		}
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		if name := decodeBodyStructureFilename(sp); name != "" && textMatchesSearchTokens(name, tokens) {
			matched = true
			return false
		}
		return true
	})
	return matched
}

func sortFolders(folders []Folder) {
	weight := func(r FolderRole) int {
		switch r {
		case RoleInbox:
			return 1
		case RoleStarred:
			return 2
		case RoleSent:
			return 3
		case RoleDrafts:
			return 4
		case RoleArchive:
			return 5
		case RoleTrash:
			return 6
		case RoleSpam:
			return 7
		default:
			return 10
		}
	}
	sort.SliceStable(folders, func(i, j int) bool {
		wi, wj := weight(folders[i].Role), weight(folders[j].Role)
		if wi != wj {
			return wi < wj
		}
		return folders[i].Name < folders[j].Name
	})
}

func roleForIMAPMailbox(box string, folders []Folder) FolderRole {
	for _, f := range folders {
		if f.ID == box {
			return f.Role
		}
	}
	return roleForIMAPName(box)
}

func (p *IMAPProvider) convertIMAPMessage(buf *imapclient.FetchMessageBuffer, sec *imap.FetchItemBodySection, partialLimit int64, box string, role FolderRole) Message {
	msg, _ := p.convertIMAPMessageWithMeta(buf, sec, partialLimit, box, role)
	return msg
}

func (p *IMAPProvider) convertIMAPMessageWithMeta(buf *imapclient.FetchMessageBuffer, sec *imap.FetchItemBodySection, partialLimit int64, box string, role FolderRole) (Message, map[string]bool) {
	uidStr := strconv.FormatUint(uint64(buf.UID), 10)
	fromName, fromEmail := "", ""
	subject := "（无主题）"
	var toList, ccList []string
	var msgID, inReplyTo string
	var refs []string
	dt := buf.InternalDate

	var parsed ParsedBody
	raw := buf.FindBodySection(sec)
	if len(raw) > 0 {
		parsed = ParseMIMEBody(raw)
	}

	if env := buf.Envelope; env != nil {
		if s := DecodeHeader(env.Subject); s != "" {
			subject = s
		}
		fromName, fromEmail = resolveIMAPFrom(env, parsed)
		for _, a := range env.To {
			if a.Name != "" {
				toList = append(toList, fmt.Sprintf("%s <%s>", DecodeHeader(a.Name), a.Addr()))
			} else {
				toList = append(toList, a.Addr())
			}
		}
		for _, a := range env.Cc {
			ccList = append(ccList, a.Addr())
		}
		msgID = strings.TrimSpace(env.MessageID)
		for _, r := range env.InReplyTo {
			if tok := NormalizeMessageIDToken(r); tok != "" {
				inReplyTo = tok
				break
			}
		}
		if !env.Date.IsZero() {
			dt = env.Date
		}
	} else {
		fromName, fromEmail = resolveIMAPFrom(nil, parsed)
	}
	if msgID == "" && parsed.MessageID != "" {
		msgID = parsed.MessageID
	}
	if inReplyTo == "" && parsed.InReplyTo != "" {
		inReplyTo = parsed.InReplyTo
	}
	if len(parsed.References) > 0 {
		refs = append(refs, parsed.References...)
	}
	if inReplyTo != "" && !slices.Contains(refs, inReplyTo) {
		refs = append(refs, inReplyTo)
	}
	threadID := msgID
	if len(refs) > 0 {
		threadID = refs[0]
	} else if inReplyTo != "" {
		threadID = inReplyTo
	}
	if dt.IsZero() {
		dt = time.Now()
	}
	if partialLimit <= 0 {
		partialLimit = imapSyncPartialBodyBytes
	}
	bodyTruncated := int64(len(raw)) >= partialLimit || (buf.RFC822Size > 0 && int64(len(raw)) < buf.RFC822Size)
	bodyFullLoaded := !bodyTruncated && len(raw) > 0
	if buf.BodyStructure != nil {
		parsed.Attachments = mergeAttachmentsWithBodyStructure(buf.BodyStructure, parsed.Attachments, parsed.HTML, parsed.InlineData, bodyTruncated)
	}

	unread := !slices.Contains(buf.Flags, imap.FlagSeen)
	starred := slices.Contains(buf.Flags, imap.FlagFlagged) || role == RoleStarred

	acct := p.accountConfig()
	msg := Message{
		ID:              acct.ID + ":" + box + ":" + uidStr,
		RemoteID:        box + "\x00" + uidStr,
		ThreadID:        threadID,
		MessageID:           msgID,
		InReplyTo:           inReplyTo,
		References:          refs,
		ListUnsubscribe:     parsed.ListUnsubscribe,
		ListUnsubscribePost: parsed.ListUnsubscribePost,
		AccountID:       acct.ID,
		AccountLabel:    acct.Label,
		AccountColorHex: acct.ColorHex,
		Provider:        acct.Provider,
		FromName:        fromName,
		FromEmail:       fromEmail,
		To:              toList,
		Cc:              ccList,
		Subject:         subject,
		Snippet:         BuildSnippet("", parsed.Text, parsed.HTML),
		BodyText:        parsed.Text,
		BodyHTML:        parsed.HTML,
		BodyTruncated:   bodyTruncated,
		BodyFullLoaded:  bodyFullLoaded,
		Date:            dt,
		Unread:          unread,
		Starred:         starred,
		Archived:        role == RoleArchive,
		Deleted:         role == RoleTrash,
		FolderRole:      role,
		FolderIDs:       []string{box},
		Attachments:     parsed.Attachments,
		HasAttach:       len(parsed.Attachments) > 0,
		AvatarText:      AvatarInitials(fromName, fromEmail),
		AvatarColorHex:  AvatarColorFor(fromEmail),
	}
	msg.AISummaryPoints, msg.QuickReplies = BuildLocalSummary(&msg)
	return msg, parsed.CompleteTextSections
}

// resolveIMAPFrom 依次从 IMAP ENVELOPE（From → Sender → ReplyTo）与原始 RFC 2822 邮件头中解析发件人，
// 防止企业系统邮件头不规范（如无域名地址或原始 GBK 编码）导致发件人显示为空。
func resolveIMAPFrom(env *imap.Envelope, parsed ParsedBody) (fromName, fromEmail string) {
	pick := func(addrs []imap.Address) {
		for _, a := range addrs {
			addr := strings.TrimSpace(a.Addr())
			if addr == "" && strings.TrimSpace(a.Mailbox) != "" {
				addr = strings.TrimSpace(a.Mailbox)
			}
			name := strings.Trim(strings.TrimSpace(DecodeHeader(a.Name)), `"'<> `)
			if fromEmail == "" && addr != "" {
				fromEmail = addr
			}
			if fromName == "" && name != "" {
				fromName = name
			}
			if fromName != "" && fromEmail != "" {
				return
			}
		}
	}
	if env != nil {
		pick(env.From)
		if fromName == "" || fromEmail == "" {
			pick(env.Sender)
		}
		if fromName == "" || fromEmail == "" {
			pick(env.ReplyTo)
		}
	}
	if fromName == "" && strings.TrimSpace(parsed.FromName) != "" {
		fromName = strings.TrimSpace(parsed.FromName)
	}
	if fromEmail == "" && strings.TrimSpace(parsed.FromEmail) != "" {
		fromEmail = strings.TrimSpace(parsed.FromEmail)
	}
	if fromName == "" {
		fromName = fromEmail
	}
	if fromName == "" {
		fromName = "未知发件人"
	}
	return fromName, fromEmail
}

func splitRemoteID(remoteID string) (box string, uid imap.UID, err error) {
	box = "INBOX"
	uidStr := remoteID
	if idx := strings.LastIndexByte(remoteID, 0); idx >= 0 {
		box = strings.TrimSpace(remoteID[:idx])
		if box == "" {
			box = "INBOX"
		}
		uidStr = remoteID[idx+1:]
	}
	n, err := strconv.ParseUint(strings.TrimSpace(uidStr), 10, 32)
	if err != nil {
		return "", 0, fmt.Errorf("无效 IMAP UID: %s", remoteID)
	}
	return box, imap.UID(n), nil
}

func classifyIMAPMailbox(mb *imap.ListData) (FolderRole, string) {
	for _, attr := range mb.Attrs {
		switch attr {
		case imap.MailboxAttrSent:
			return RoleSent, "已发送"
		case imap.MailboxAttrDrafts:
			return RoleDrafts, "草稿箱"
		case imap.MailboxAttrTrash:
			return RoleTrash, "已删除"
		case imap.MailboxAttrArchive, imap.MailboxAttrAll:
			return RoleArchive, "所有邮件"
		case imap.MailboxAttrJunk:
			return RoleSpam, "垃圾邮件"
		case imap.MailboxAttrFlagged:
			return RoleStarred, "红旗邮件"
		}
	}
	role := roleForIMAPName(mb.Mailbox)
	switch role {
	case RoleInbox:
		return RoleInbox, "收件箱"
	case RoleStarred:
		return RoleStarred, "红旗邮件"
	case RoleSent:
		return RoleSent, "已发送"
	case RoleDrafts:
		return RoleDrafts, "草稿箱"
	case RoleTrash:
		return RoleTrash, "已删除"
	case RoleArchive:
		return RoleArchive, "归档"
	case RoleSpam:
		return RoleSpam, "垃圾邮件"
	default:
		name := strings.TrimPrefix(mb.Mailbox, "[Gmail]/")
		return RoleCustom, name
	}
}

func roleForIMAPName(name string) FolderRole {
	l := strings.ToLower(strings.TrimSpace(name))
	switch {
	case l == "inbox":
		return RoleInbox
	case strings.Contains(l, "starred") || strings.Contains(l, "已加星标") || strings.Contains(l, "红旗"):
		return RoleStarred
	case strings.Contains(l, "sent") || strings.Contains(l, "已发"):
		return RoleSent
	case strings.Contains(l, "draft") || strings.Contains(l, "草稿"):
		return RoleDrafts
	case strings.Contains(l, "trash") || strings.Contains(l, "deleted") || strings.Contains(l, "已删除") || strings.Contains(l, "回收站"):
		return RoleTrash
	case strings.Contains(l, "archive") || strings.Contains(l, "all mail") || strings.Contains(l, "归档") || strings.Contains(l, "所有邮件"):
		return RoleArchive
	case strings.Contains(l, "junk") || strings.Contains(l, "spam") || strings.Contains(l, "垃圾"):
		return RoleSpam
	default:
		return RoleCustom
	}
}

var (
	// ErrUIDExpungeUnsupported 服务端不支持 UIDPLUS / IMAP4rev2，拒绝回退整夹 EXPUNGE 以防误删其他客户端标记删除的邮件。
	ErrUIDExpungeUnsupported = errors.New("服务器不支持按 UID 定向清除，已中止删除以避免误删同目录其他邮件")
	// ErrNoTrashFolder 服务端不存在废纸篓目录时拒绝静默转为永久删除。
	ErrNoTrashFolder = errors.New("未找到云端废纸篓目录，已取消操作以避免永久删除邮件")
	// ErrAttachmentTooLarge 附件超过单次内存下载上限时显式报错，绝不返回截断损坏的文件。
	ErrAttachmentTooLarge = errors.New("附件体积超过 25 MiB 下载上限")
)

const maxAttachmentDownloadBytes = 25 << 20

// storeDeletedFlagBatched 分批为指定 UID 列表添加或移除 \Deleted 标记，避免单条 IMAP 命令过长；
// 返回已成功处理的 UID 切片，便于中途失败时精确回滚。
func storeDeletedFlagBatched(c *imapclient.Client, uids []imap.UID, add bool) ([]imap.UID, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	op := imap.StoreFlagsDel
	if add {
		op = imap.StoreFlagsAdd
	}
	done := make([]imap.UID, 0, len(uids))
	for start := 0; start < len(uids); start += imapMoveBatchChunkSize {
		end := min(start+imapMoveBatchChunkSize, len(uids))
		chunk := uids[start:end]
		var set imap.UIDSet
		set.AddNum(chunk...)
		if err := c.Store(set, &imap.StoreFlags{
			Op:     op,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close(); err != nil {
			return done, err
		}
		done = append(done, chunk...)
	}
	return done, nil
}

// markAndExpungeUIDLocked 将指定 UID 标记为 \Deleted 并精准清除：
// 1. 优先在服务器支持 UIDPLUS / IMAP4rev2 时使用 UID EXPUNGE；
// 2. 对不支持 UIDPLUS 的传统 IMAP4rev1 服务器，先通过 UID SEARCH DELETED 定位并临时摘除同目录其他邮件的 \Deleted 标记，
//    仅对本次目标执行 EXPUNGE 后再恢复其他邮件的 \Deleted 标记，兼顾兼容性与防误删底线。
func (p *IMAPProvider) markAndExpungeUIDLocked(c *imapclient.Client, uidSet imap.UIDSet) error {
	caps := c.Caps()
	if caps != nil && (caps.Has(imap.CapIMAP4rev2) || caps.Has(imap.CapUIDPlus)) {
		if err := c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close(); err != nil {
			return fmt.Errorf("标记源邮件删除失败: %w", err)
		}
		err := c.UIDExpunge(uidSet).Close()
		if err == nil {
			return nil
		}
		var imapErr *imap.Error
		if errors.As(err, &imapErr) {
			log.Printf("[mail] IMAP UID EXPUNGE 返回协议错误，回退安全隔离 EXPUNGE: uid=%s err=%v", uidSet.String(), err)
			return p.expungeUIDIsolatedLocked(c, uidSet, true)
		}
		_ = c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsDel,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close()
		return fmt.Errorf("按 UID 定向清除失败: %w", err)
	}
	return p.expungeUIDIsolatedLocked(c, uidSet, false)
}

// expungeUIDIsolatedLocked 在不支持 UIDPLUS 的 IMAP4rev1 服务器上执行安全隔离 EXPUNGE：
// 通过 UID SEARCH DELETED 保护同目录其他客户端提前标记 \Deleted 的邮件不被顺带清除；
// 若无法检索已标删邮件或保护失败，拒绝裸调 EXPUNGE 以守住防误删红线。
func (p *IMAPProvider) expungeUIDIsolatedLocked(c *imapclient.Client, uidSet imap.UIDSet, alreadyMarked bool) error {
	undoTarget := func() {
		_ = c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsDel,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close()
	}

	sdata, err := c.UIDSearch(&imap.SearchCriteria{
		Flag: []imap.Flag{imap.FlagDeleted},
	}, nil).Wait()
	if err != nil {
		if alreadyMarked {
			undoTarget()
		}
		return fmt.Errorf("%w: 检索同目录待删邮件失败: %v", ErrUIDExpungeUnsupported, err)
	}

	var otherDeleted []imap.UID
	for _, u := range sdata.AllUIDs() {
		if !uidSet.Contains(u) {
			otherDeleted = append(otherDeleted, u)
		}
	}

	if len(otherDeleted) > 0 {
		cleared, cerr := storeDeletedFlagBatched(c, otherDeleted, false)
		if cerr != nil {
			if len(cleared) > 0 {
				_, _ = storeDeletedFlagBatched(c, cleared, true)
			}
			if alreadyMarked {
				undoTarget()
			}
			return fmt.Errorf("保护同目录其他待删邮件失败，已中止清除: %w", cerr)
		}
		log.Printf("[mail] 无 UIDPLUS 服务器安全隔离 EXPUNGE: 临时保护同目录其他 %d 封已标记删除邮件", len(otherDeleted))
	}

	restoreOther := func() {
		if len(otherDeleted) == 0 {
			return
		}
		if _, rerr := storeDeletedFlagBatched(c, otherDeleted, true); rerr != nil {
			log.Printf("[mail] 恢复同目录其他邮件 \\Deleted 标记失败 (count=%d): %v", len(otherDeleted), rerr)
		}
	}

	if !alreadyMarked {
		if err := c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close(); err != nil {
			restoreOther()
			return fmt.Errorf("标记源邮件删除失败: %w", err)
		}
	}

	expErr := c.Expunge().Close()
	restoreOther()
	if expErr != nil {
		undoTarget()
		return fmt.Errorf("清除邮件失败: %w", expErr)
	}
	return nil
}

// moveUIDLocked 将指定 UID 移动到目标文件夹：
// 优先在服务器声明支持 MOVE / IMAP4rev2 时调用 UID MOVE；
// 若不支持或 MOVE 失败，自动回退为标准 UID COPY + 安全定向清除（UID EXPUNGE 或隔离保护后的 EXPUNGE）。
func (p *IMAPProvider) moveUIDLocked(c *imapclient.Client, uidSet imap.UIDSet, destBox string) error {
	_, err := p.moveUIDWithDestLocked(c, uidSet, destBox)
	return err
}

func uidSetFromNumSet(ns imap.NumSet) (imap.UIDSet, bool) {
	switch v := ns.(type) {
	case imap.UIDSet:
		return v, true
	case *imap.UIDSet:
		if v != nil {
			return *v, true
		}
	}
	return nil, false
}

func mapUIDPairNumSets(srcNS, dstNS imap.NumSet) map[imap.UID]imap.UID {
	srcSet, ok1 := uidSetFromNumSet(srcNS)
	dstSet, ok2 := uidSetFromNumSet(dstNS)
	if !ok1 || !ok2 {
		return nil
	}
	return mapUIDPairSets(srcSet, dstSet)
}

func mapUIDPairSets(srcSet, dstSet imap.UIDSet) map[imap.UID]imap.UID {
	srcNums, sok := srcSet.Nums()
	dstNums, dok := dstSet.Nums()
	if !sok || !dok || len(srcNums) == 0 || len(srcNums) != len(dstNums) {
		return nil
	}
	out := make(map[imap.UID]imap.UID, len(srcNums))
	for i := range srcNums {
		if srcNums[i] > 0 && dstNums[i] > 0 {
			out[srcNums[i]] = dstNums[i]
		}
	}
	return out
}

func mapCopyDataUIDs(cd *imap.CopyData) map[imap.UID]imap.UID {
	if cd == nil {
		return nil
	}
	return mapUIDPairSets(cd.SourceUIDs, cd.DestUIDs)
}

func (p *IMAPProvider) moveUIDWithDestLocked(c *imapclient.Client, uidSet imap.UIDSet, destBox string) (map[imap.UID]imap.UID, error) {
	caps := c.Caps()
	hasMove := caps != nil && (caps.Has(imap.CapIMAP4rev2) || caps.Has(imap.CapMove))
	if hasMove {
		md, err := c.Move(uidSet, destBox).Wait()
		if err == nil {
			var dstUIDs any
			var mapped map[imap.UID]imap.UID
			if md != nil {
				dstUIDs = md.DestUIDs
				mapped = mapUIDPairNumSets(md.SourceUIDs, md.DestUIDs)
			}
			log.Printf("[mail] IMAP UID MOVE 完成: dest=%q uid=%s dstUID=%v", destBox, uidSet.String(), dstUIDs)
			return mapped, nil
		}
		log.Printf("[mail] IMAP UID MOVE 失败回退 COPY: dest=%q uid=%s err=%v", destBox, uidSet.String(), err)
	}
	cd, err := c.Copy(uidSet, destBox).Wait()
	if err != nil {
		return nil, fmt.Errorf("复制邮件到 %s 失败: %w", destBox, err)
	}
	var dstUIDs any
	if cd != nil {
		dstUIDs = cd.DestUIDs
	}
	log.Printf("[mail] IMAP UID COPY 完成: dest=%q uid=%s dstUID=%v", destBox, uidSet.String(), dstUIDs)
	if err := p.markAndExpungeUIDLocked(c, uidSet); err != nil {
		return nil, fmt.Errorf("清除源目录邮件失败: %w", err)
	}
	return mapCopyDataUIDs(cd), nil
}

// findUIDByMessageIDLocked 在指定云端目录中按 RFC 2822 Message-ID 定位目标邮件的最新 UID，
// 用于在服务器未返回 COPYUID 或旧 RemoteID 尚未同步对齐时精确恢复被归档/删入废纸篓的邮件。
func (p *IMAPProvider) findUIDByMessageIDLocked(c *imapclient.Client, box, messageID string) (imap.UID, bool) {
	tok := NormalizeMessageIDToken(messageID)
	if strings.TrimSpace(box) == "" || tok == "" {
		return 0, false
	}
	if _, err := c.Select(box, nil).Wait(); err != nil {
		return 0, false
	}
	for _, candidate := range []string{"<" + tok + ">", tok} {
		crit := &imap.SearchCriteria{
			Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: candidate}},
		}
		sr, err := c.UIDSearch(crit, nil).Wait()
		if err != nil {
			continue
		}
		uids := sr.AllUIDs()
		if len(uids) > 0 {
			return uids[len(uids)-1], true
		}
	}
	return 0, false
}

// resolveRoleBoxLocked 查找指定角色（如 RoleTrash / RoleArchive）对应的真实云端文件夹名称；
// 优先复用已缓存的文件夹列表避免每次删信都额外发 LIST；未命中时再强制刷新云端列表，若拉取失败明确返回错误避免误走永久删除分支。
func (p *IMAPProvider) resolveRoleBoxLocked(c *imapclient.Client, role FolderRole) (string, []Folder, error) {
	find := func(folders []Folder) string {
		for _, f := range folders {
			if f.Role == role {
				return f.ID
			}
		}
		var candidates []string
		switch role {
		case RoleTrash:
			switch p.accountConfig().Provider {
			case ProviderGmail:
				candidates = []string{"[Gmail]/Trash", "[Gmail]/Bin", "[Gmail]/已删除邮件", "Trash"}
			case ProviderQQ, Provider163, ProviderICloud:
				candidates = []string{"Deleted Messages", "Trash", "Deleted", "已删除"}
			default:
				candidates = []string{"Deleted Messages", "Trash", "Deleted Items", "Deleted", "已删除"}
			}
		case RoleArchive:
			candidates = []string{"Archive", "归档", "[Gmail]/All Mail", "[Gmail]/所有邮件"}
		}
		for _, cand := range candidates {
			for _, f := range folders {
				if strings.EqualFold(f.ID, cand) || strings.EqualFold(f.Name, cand) {
					return f.ID
				}
			}
		}
		return ""
	}

	folders, err := p.listFoldersLocked(c, false, true)
	if err == nil {
		if box := find(folders); box != "" {
			return box, folders, nil
		}
	}
	// 未命中时强制刷新一次云端列表（避免首次操作或云端新建文件夹导致缓存滞后）
	fresh, ferr := p.listFoldersLocked(c, true, false)
	if ferr != nil {
		return "", folders, ferr
	}
	return find(fresh), fresh, nil
}

func (p *IMAPProvider) storeFlag(ctx context.Context, remoteID string, flag imap.Flag, add bool) error {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	// +FLAGS / -FLAGS 属于严格幂等操作，走 withPriorityReadConn 允许复用连接遇传输断连时自动重连重试一次。
	return p.withPriorityReadConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		applyConnDeadline(ctx, conn, 15*time.Second)
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		op := imap.StoreFlagsDel
		if add {
			op = imap.StoreFlagsAdd
		}
		applyConnDeadline(ctx, conn, 15*time.Second)
		return c.Store(uidSet, &imap.StoreFlags{
			Op:     op,
			Silent: true,
			Flags:  []imap.Flag{flag},
		}, nil).Close()
	})
}

func (p *IMAPProvider) SetRead(ctx context.Context, remoteID string, read bool) error {
	err := p.storeFlag(ctx, remoteID, imap.FlagSeen, read)
	if err == nil {
		p.invalidateFolderCache()
	}
	return err
}

// SetReadBatch 按文件夹聚合 UID，单次 SELECT 后按每批 100 封使用 UID STORE 批量标记已读/未读，
// 返回本次已成功确认提交到远端的 remoteID 列表，大幅降低批量标已读的网络往返与丢单风险。
func (p *IMAPProvider) SetReadBatch(ctx context.Context, remoteIDs []string, read bool) ([]string, error) {
	done, err := p.storeFlagBatch(ctx, remoteIDs, imap.FlagSeen, read)
	if len(done) > 0 {
		p.invalidateFolderCache()
	}
	return done, err
}

// SetStarredBatch 按文件夹聚合 UID，单次 SELECT 后按每批 100 封使用 UID STORE 批量设置或取消红旗标记。
func (p *IMAPProvider) SetStarredBatch(ctx context.Context, remoteIDs []string, starred bool) ([]string, error) {
	return p.storeFlagBatch(ctx, remoteIDs, imap.FlagFlagged, starred)
}

func (p *IMAPProvider) storeFlagBatch(ctx context.Context, remoteIDs []string, flag imap.Flag, add bool) ([]string, error) {
	if len(remoteIDs) == 0 {
		return nil, nil
	}
	boxOrder, byBox, parseErr := groupRemoteIDsByBox(remoteIDs)
	if len(boxOrder) == 0 {
		return nil, parseErr
	}
	op := imap.StoreFlagsDel
	if add {
		op = imap.StoreFlagsAdd
	}
	doneSet := make(map[string]bool, len(remoteIDs))
	succeeded := make([]string, 0, len(remoteIDs))
	firstErr := parseErr
	err := p.withPriorityReadConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		for _, box := range boxOrder {
			if err := ctx.Err(); err != nil {
				return err
			}
			// 若复用连接重试时该目录已全部处理完毕，直接跳过
			items := byBox[box]
			pending := make([]imapBoxUIDItem, 0, len(items))
			for _, it := range items {
				if !doneSet[it.remoteID] {
					pending = append(pending, it)
				}
			}
			if len(pending) == 0 {
				continue
			}
			applyConnDeadline(ctx, conn, 15*time.Second)
			if _, err := c.Select(box, nil).Wait(); err != nil {
				if isRetryableIMAPErr(err) {
					return err
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			for start := 0; start < len(pending); start += imapBatchOpChunkSize {
				if err := ctx.Err(); err != nil {
					return err
				}
				end := min(start+imapBatchOpChunkSize, len(pending))
				chunk := pending[start:end]
				var uidSet imap.UIDSet
				for _, it := range chunk {
					uidSet.AddNum(it.uid)
				}
				applyConnDeadline(ctx, conn, 20*time.Second)
				if err := c.Store(uidSet, &imap.StoreFlags{
					Op:     op,
					Silent: true,
					Flags:  []imap.Flag{flag},
				}, nil).Close(); err != nil {
					if isRetryableIMAPErr(err) {
						return err
					}
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				for _, it := range chunk {
					if !doneSet[it.remoteID] {
						doneSet[it.remoteID] = true
						succeeded = append(succeeded, it.remoteID)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return succeeded, err
	}
	return succeeded, firstErr
}

func (p *IMAPProvider) SetStarred(ctx context.Context, remoteID string, starred bool) error {
	return p.storeFlag(ctx, remoteID, imap.FlagFlagged, starred)
}

// ArchiveBatch 按源文件夹聚合 UID 批量归档多封邮件（每源目录仅 1 次 SELECT，按 100 封分块提交）。
func (p *IMAPProvider) ArchiveBatch(ctx context.Context, remoteIDs []string) ([]string, error) {
	if len(remoteIDs) == 0 {
		return nil, nil
	}
	boxOrder, byBox, parseErr := groupRemoteIDsByBox(remoteIDs)
	if len(boxOrder) == 0 {
		return nil, parseErr
	}
	doneSet := make(map[string]bool, len(remoteIDs))
	succeeded := make([]string, 0, len(remoteIDs))
	firstErr := parseErr
	err := p.withPriorityClientConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		acct := p.accountConfig()
		var archiveBox string
		if acct.Provider != ProviderGmail {
			applyConnDeadline(ctx, conn, 15*time.Second)
			archiveBox, _, _ = p.resolveRoleBoxLocked(c, RoleArchive)
		}
		for _, box := range boxOrder {
			if err := ctx.Err(); err != nil {
				return err
			}
			items := byBox[box]
			pending := make([]imapBoxUIDItem, 0, len(items))
			for _, it := range items {
				if !doneSet[it.remoteID] {
					pending = append(pending, it)
				}
			}
			if len(pending) == 0 {
				continue
			}
			applyConnDeadline(ctx, conn, 20*time.Second)
			if _, err := c.Select(box, nil).Wait(); err != nil {
				if isRetryableIMAPErr(err) {
					return err
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			for start := 0; start < len(pending); start += imapBatchOpChunkSize {
				if err := ctx.Err(); err != nil {
					return err
				}
				end := min(start+imapBatchOpChunkSize, len(pending))
				chunk := pending[start:end]
				var uidSet imap.UIDSet
				for _, it := range chunk {
					uidSet.AddNum(it.uid)
				}
				applyConnDeadline(ctx, conn, 25*time.Second)
				var opErr error
				if acct.Provider == ProviderGmail {
					if strings.EqualFold(box, "INBOX") || roleForIMAPName(box) != RoleArchive {
						opErr = p.markAndExpungeUIDLocked(c, uidSet)
					}
				} else if archiveBox != "" && !strings.EqualFold(archiveBox, box) {
					opErr = p.moveUIDLocked(c, uidSet, archiveBox)
				} else {
					opErr = c.Store(uidSet, &imap.StoreFlags{
						Op:     imap.StoreFlagsAdd,
						Silent: true,
						Flags:  []imap.Flag{imap.FlagSeen},
					}, nil).Close()
				}
				if opErr != nil {
					if isRetryableIMAPErr(opErr) {
						return opErr
					}
					if firstErr == nil {
						firstErr = opErr
					}
					continue
				}
				for _, it := range chunk {
					if !doneSet[it.remoteID] {
						doneSet[it.remoteID] = true
						succeeded = append(succeeded, it.remoteID)
					}
				}
			}
		}
		return nil
	})
	if len(succeeded) > 0 {
		p.invalidateFolderCache()
	}
	if err != nil {
		return succeeded, err
	}
	return succeeded, firstErr
}

func (p *IMAPProvider) Archive(ctx context.Context, remoteID string) error {
	_, err := p.ArchiveWithResult(ctx, remoteID)
	return err
}

func (p *IMAPProvider) ArchiveWithResult(ctx context.Context, remoteID string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	var newRemoteID string
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		acct := p.accountConfig()
		var archiveBox string
		if acct.Provider != ProviderGmail {
			archiveBox, _, _ = p.resolveRoleBoxLocked(c, RoleArchive)
		}
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		// Gmail 归档语义：从当前标签（如 INBOX）删除并 Expunge，邮件自动保留在 [Gmail]/All Mail 中。
		if acct.Provider == ProviderGmail {
			if strings.EqualFold(box, "INBOX") || roleForIMAPName(box) != RoleArchive {
				return p.markAndExpungeUIDLocked(c, uidSet)
			}
			return nil
		}
		// 非 Gmail（iCloud / QQ / 163 / 自定义 IMAP）：若有独立归档目录则移入归档，否则标为已读以免丢信。
		if archiveBox != "" && !strings.EqualFold(archiveBox, box) {
			dstMap, merr := p.moveUIDWithDestLocked(c, uidSet, archiveBox)
			if merr != nil {
				return merr
			}
			if dstUID, ok := dstMap[uid]; ok && dstUID > 0 {
				newRemoteID = archiveBox + "\x00" + strconv.FormatUint(uint64(dstUID), 10)
			}
			return nil
		}
		return c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagSeen},
		}, nil).Close()
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return newRemoteID, err
}

func (p *IMAPProvider) Unarchive(ctx context.Context, remoteID string) error {
	_, err := p.UnarchiveWithHint(ctx, remoteID, "")
	return err
}

// UnarchiveWithHint 将已归档邮件移回 INBOX；若传入的是归档前旧 RemoteID（位于 INBOX）或 Gmail 归档，
// 自动前往归档目录（或 [Gmail]/All Mail）按 Message-ID 定位云端真实 UID 后还原。
func (p *IMAPProvider) UnarchiveWithHint(ctx context.Context, remoteID, messageID string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	var newRemoteID string
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		acct := p.accountConfig()
		srcBox := box
		srcUID := uid
		if strings.EqualFold(srcBox, "INBOX") {
			if NormalizeMessageIDToken(messageID) == "" {
				return nil
			}
			archiveBox, _, _ := p.resolveRoleBoxLocked(c, RoleArchive)
			if archiveBox == "" && acct.Provider == ProviderGmail {
				archiveBox = "[Gmail]/All Mail"
			}
			if archiveBox == "" || strings.EqualFold(archiveBox, "INBOX") {
				return nil
			}
			foundUID, ok := p.findUIDByMessageIDLocked(c, archiveBox, messageID)
			if !ok {
				return nil
			}
			srcBox = archiveBox
			srcUID = foundUID
		} else {
			if _, err := c.Select(srcBox, nil).Wait(); err != nil {
				return err
			}
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(srcUID)
		if acct.Provider == ProviderGmail {
			// Gmail 从 [Gmail]/All Mail 还原至 INBOX 须 COPY（不能 MOVE/EXPUNGE，否则会移出全部邮件）
			cd, cerr := c.Copy(uidSet, "INBOX").Wait()
			if cerr != nil {
				return cerr
			}
			if dstUID, ok := mapCopyDataUIDs(cd)[srcUID]; ok && dstUID > 0 {
				newRemoteID = "INBOX\x00" + strconv.FormatUint(uint64(dstUID), 10)
			}
			return nil
		}
		dstMap, merr := p.moveUIDWithDestLocked(c, uidSet, "INBOX")
		if merr != nil {
			return merr
		}
		if dstUID, ok := dstMap[srcUID]; ok && dstUID > 0 {
			newRemoteID = "INBOX\x00" + strconv.FormatUint(uint64(dstUID), 10)
		}
		return nil
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return newRemoteID, err
}

func (p *IMAPProvider) Trash(ctx context.Context, remoteID string) error {
	_, err := p.TrashWithResult(ctx, remoteID)
	return err
}

func (p *IMAPProvider) TrashWithResult(ctx context.Context, remoteID string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	var newRemoteID string
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		trashBox, folders, err := p.resolveRoleBoxLocked(c, RoleTrash)
		if err != nil {
			return fmt.Errorf("定位云端废纸篓目录失败: %w", err)
		}
		inTrash := (trashBox != "" && strings.EqualFold(box, trashBox)) || roleForIMAPMailbox(box, folders) == RoleTrash

		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)

		// 若邮件已在废纸篓中再次删除，直接标记 \Deleted 并安全清除。
		if inTrash {
			return p.markAndExpungeUIDLocked(c, uidSet)
		}

		// 找到真实云端废纸篓名称时，优先 UID MOVE（不支持或失败则自动回退 UID COPY + STORE(\Deleted) + UID EXPUNGE）。
		if trashBox != "" {
			log.Printf("[mail] IMAP Trash 移动开始: src=%q uid=%d trashBox=%q", box, uid, trashBox)
			dstMap, merr := p.moveUIDWithDestLocked(c, uidSet, trashBox)
			if merr != nil {
				return merr
			}
			if dstUID, ok := dstMap[uid]; ok && dstUID > 0 {
				newRemoteID = trashBox + "\x00" + strconv.FormatUint(uint64(dstUID), 10)
			}
			return nil
		}
		log.Printf("[mail] IMAP Trash 未匹配废纸篓目录，拒绝静默永久删除: src=%q uid=%d", box, uid)
		return ErrNoTrashFolder
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return newRemoteID, err
}

// PermanentDelete 直接在云端对邮件标记 \Deleted 并执行 EXPUNGE，立即永久删除以释放邮箱服务器配额。
func (p *IMAPProvider) PermanentDelete(ctx context.Context, remoteID string) error {
	return p.PermanentDeleteBatch(ctx, []string{remoteID}, nil)
}

const imapBatchOpChunkSize = 100

type imapBoxUIDItem struct {
	uid      imap.UID
	remoteID string
}

// groupRemoteIDsByBox 按远端文件夹聚合去重 UID，保留首次出现的目录顺序，便于单次 SELECT 批量操作。
func groupRemoteIDsByBox(remoteIDs []string) ([]string, map[string][]imapBoxUIDItem, error) {
	var boxOrder []string
	byBox := make(map[string][]imapBoxUIDItem)
	seen := make(map[string]bool, len(remoteIDs))
	var firstErr error
	for _, rid := range remoteIDs {
		if seen[rid] {
			continue
		}
		seen[rid] = true
		box, uid, err := splitRemoteID(rid)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if _, ok := byBox[box]; !ok {
			boxOrder = append(boxOrder, box)
		}
		byBox[box] = append(byBox[box], imapBoxUIDItem{uid: uid, remoteID: rid})
	}
	return boxOrder, byBox, firstErr
}

// PermanentDeleteBatch 按文件夹聚合 UID，单次 SELECT 后按每批 100 封使用 UID STORE + UID EXPUNGE 批量彻底删除。
func (p *IMAPProvider) PermanentDeleteBatch(ctx context.Context, remoteIDs []string, onChunkDone func(doneRemoteIDs []string)) error {
	if len(remoteIDs) == 0 {
		return nil
	}
	boxOrder, byBox, parseErr := groupRemoteIDsByBox(remoteIDs)
	if len(boxOrder) == 0 {
		return parseErr
	}
	var firstErr = parseErr
	err := p.withPriorityClientConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		for _, box := range boxOrder {
			if err := ctx.Err(); err != nil {
				return err
			}
			applyConnDeadline(ctx, conn, 20*time.Second)
			if _, err := c.Select(box, nil).Wait(); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			items := byBox[box]
			for start := 0; start < len(items); start += imapBatchOpChunkSize {
				if err := ctx.Err(); err != nil {
					return err
				}
				end := min(start+imapBatchOpChunkSize, len(items))
				chunk := items[start:end]
				var uidSet imap.UIDSet
				doneIDs := make([]string, len(chunk))
				for i, it := range chunk {
					uidSet.AddNum(it.uid)
					doneIDs[i] = it.remoteID
				}
				applyConnDeadline(ctx, conn, 25*time.Second)
				if err := p.markAndExpungeUIDLocked(c, uidSet); err != nil {
					return err
				}
				p.invalidateFolderCache()
				if onChunkDone != nil {
					onChunkDone(doneIDs)
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return firstErr
}

// TrashBatch 按文件夹聚合 UID，单次 SELECT 后按每批 100 封使用 UID MOVE（或回退 COPY+STORE+EXPUNGE）批量移至废纸篓；
// 若源目录本身已是废纸篓或服务器无废纸篓目录，则直接批量彻底删除。
func (p *IMAPProvider) TrashBatch(ctx context.Context, remoteIDs []string, onChunkDone func(doneRemoteIDs []string)) error {
	if len(remoteIDs) == 0 {
		return nil
	}
	boxOrder, byBox, parseErr := groupRemoteIDsByBox(remoteIDs)
	if len(boxOrder) == 0 {
		return parseErr
	}
	var firstErr = parseErr
	err := p.withPriorityClientConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		applyConnDeadline(ctx, conn, 20*time.Second)
		trashBox, folders, err := p.resolveRoleBoxLocked(c, RoleTrash)
		if err != nil {
			return fmt.Errorf("定位云端废纸篓目录失败: %w", err)
		}
		for _, box := range boxOrder {
			if err := ctx.Err(); err != nil {
				return err
			}
			inTrash := (trashBox != "" && strings.EqualFold(box, trashBox)) || roleForIMAPMailbox(box, folders) == RoleTrash
			applyConnDeadline(ctx, conn, 20*time.Second)
			if _, err := c.Select(box, nil).Wait(); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			items := byBox[box]
			for start := 0; start < len(items); start += imapBatchOpChunkSize {
				if err := ctx.Err(); err != nil {
					return err
				}
				end := min(start+imapBatchOpChunkSize, len(items))
				chunk := items[start:end]
				var uidSet imap.UIDSet
				doneIDs := make([]string, len(chunk))
				for i, it := range chunk {
					uidSet.AddNum(it.uid)
					doneIDs[i] = it.remoteID
				}
				applyConnDeadline(ctx, conn, 25*time.Second)
				if inTrash {
					if err := p.markAndExpungeUIDLocked(c, uidSet); err != nil {
						return err
					}
				} else if trashBox == "" {
					return ErrNoTrashFolder
				} else {
					if err := p.moveUIDLocked(c, uidSet, trashBox); err != nil {
						return err
					}
				}
				p.invalidateFolderCache()
				if onChunkDone != nil {
					onChunkDone(doneIDs)
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return firstErr
}

// ClearFolderAll 使用 IMAP 范围命令（1:N）秒级清空指定非收件箱远端文件夹的全部邮件：
// - 严禁对 INBOX / RoleInbox 执行整目录清空；
// - permanent=false 且源目录非废纸篓时全部移至废纸篓；
// - permanent=true 或源目录本身为废纸篓/无废纸篓目录时直接 STORE \Deleted + EXPUNGE 彻底清除。
func (p *IMAPProvider) ClearFolderAll(ctx context.Context, folderID string, permanent bool) (int, error) {
	targetBox := strings.TrimSpace(folderID)
	if targetBox == "" || strings.EqualFold(targetBox, "INBOX") {
		return 0, errors.New("禁止一键清空收件箱")
	}

	var clearedCount int
	err := p.withPriorityClientConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		applyConnDeadline(ctx, conn, 20*time.Second)
		trashBox, folders, err := p.resolveRoleBoxLocked(c, RoleTrash)
		if err != nil {
			if !permanent {
				return fmt.Errorf("定位云端废纸篓目录失败: %w", err)
			}
			folders, _ = p.listFoldersLocked(c, false, true)
		}
		if roleForIMAPMailbox(targetBox, folders) == RoleInbox {
			return errors.New("禁止一键清空收件箱")
		}

		applyConnDeadline(ctx, conn, 20*time.Second)
		sel, err := c.Select(targetBox, nil).Wait()
		if err != nil {
			return fmt.Errorf("打开文件夹 %s 失败: %w", targetBox, err)
		}
		if sel.NumMessages == 0 {
			clearedCount = 0
			return nil
		}

		var allSeq imap.SeqSet
		allSeq.AddRange(1, sel.NumMessages)
		inTrash := (trashBox != "" && strings.EqualFold(targetBox, trashBox)) || roleForIMAPMailbox(targetBox, folders) == RoleTrash

		applyConnDeadline(ctx, conn, 45*time.Second)
		if !permanent && !inTrash && trashBox == "" {
			return ErrNoTrashFolder
		}
		if permanent || inTrash {
			if err := c.Store(allSeq, &imap.StoreFlags{
				Op:     imap.StoreFlagsAdd,
				Silent: true,
				Flags:  []imap.Flag{imap.FlagDeleted},
			}, nil).Close(); err != nil {
				return fmt.Errorf("标记文件夹邮件删除失败: %w", err)
			}
			if err := c.Expunge().Close(); err != nil {
				return fmt.Errorf("彻底清除文件夹邮件失败: %w", err)
			}
		} else {
			caps := c.Caps()
			moved := false
			if caps != nil && (caps.Has(imap.CapIMAP4rev2) || caps.Has(imap.CapMove)) {
				if _, merr := c.Move(allSeq, trashBox).Wait(); merr == nil {
					moved = true
				} else {
					log.Printf("[mail] IMAP 整目录 MOVE 失败回退 COPY: src=%q dest=%q count=%d err=%v", targetBox, trashBox, sel.NumMessages, merr)
				}
			}
			if !moved {
				if _, cerr := c.Copy(allSeq, trashBox).Wait(); cerr != nil {
					return fmt.Errorf("复制文件夹邮件至废纸篓失败: %w", cerr)
				}
				if err := c.Store(allSeq, &imap.StoreFlags{
					Op:     imap.StoreFlagsAdd,
					Silent: true,
					Flags:  []imap.Flag{imap.FlagDeleted},
				}, nil).Close(); err != nil {
					return fmt.Errorf("标记源文件夹邮件删除失败: %w", err)
				}
				if err := c.Expunge().Close(); err != nil {
					return fmt.Errorf("清除源文件夹邮件失败: %w", err)
				}
			}
		}

		clearedCount = int(sel.NumMessages)
		log.Printf("[mail] 清空文件夹完成: folder=%q permanent=%v count=%d", targetBox, permanent || inTrash, clearedCount)
		return nil
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return clearedCount, err
}

// MarkSpam 将邮件标为垃圾邮件：自动定位云端垃圾箱（Spam/Junk/垃圾邮件）并移动，同时标为已读。
func (p *IMAPProvider) MarkSpam(ctx context.Context, remoteID string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	var targetBox string
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		spamBox, _, _ := p.resolveRoleBoxLocked(c, RoleSpam)
		targetBox = spamBox
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		_ = c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagSeen},
		}, nil).Close()
		if spamBox != "" && !strings.EqualFold(box, spamBox) {
			return p.moveUIDLocked(c, uidSet, spamBox)
		}
		return nil
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return targetBox, err
}

// MarkPromotion 将邮件标为推广邮件：优先移入邮箱已有的「广告邮件 / 推广 / 订阅邮件」目录；
// 若服务器未提供专门的推广目录，则自动归档移出收件箱并标为已读。
func (p *IMAPProvider) MarkPromotion(ctx context.Context, remoteID string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	var targetBox string
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		folders, _ := p.listFoldersLocked(c, false, true)
		promoBox := findPromotionMailbox(folders)
		targetBox = promoBox
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		_ = c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagSeen},
		}, nil).Close()
		if promoBox != "" && !strings.EqualFold(box, promoBox) {
			return p.moveUIDLocked(c, uidSet, promoBox)
		}
		// 无专门推广目录时回退归档逻辑：Gmail 移出 INBOX，其他邮局移至归档目录
		if p.accountConfig().Provider == ProviderGmail {
			if strings.EqualFold(box, "INBOX") || roleForIMAPName(box) != RoleArchive {
				return p.markAndExpungeUIDLocked(c, uidSet)
			}
			return nil
		}
		if archiveBox, _, _ := p.resolveRoleBoxLocked(c, RoleArchive); archiveBox != "" && !strings.EqualFold(archiveBox, box) {
			targetBox = archiveBox
			return p.moveUIDLocked(c, uidSet, archiveBox)
		}
		return nil
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return targetBox, err
}

func findPromotionMailbox(folders []Folder) string {
	keywords := []string{"广告邮件", "推广邮件", "推广", "促销", "promotions", "promotion", "订阅邮件", "广告", "ads", "newsletter"}
	for _, kw := range keywords {
		for _, f := range folders {
			lowID := strings.ToLower(f.ID)
			lowName := strings.ToLower(f.Name)
			if strings.Contains(lowID, kw) || strings.Contains(lowName, kw) {
				return f.ID
			}
		}
	}
	return ""
}

func (p *IMAPProvider) Untrash(ctx context.Context, remoteID string) error {
	return p.UntrashTo(ctx, remoteID, "INBOX")
}

// UntrashTo 将废纸篓中的邮件移回指定目标文件夹（destBox 为空时默认移回 INBOX）。
func (p *IMAPProvider) UntrashTo(ctx context.Context, remoteID, destBox string) error {
	_, err := p.UntrashToWithHint(ctx, remoteID, "", destBox)
	return err
}

// UntrashToWithHint 将废纸篓中的邮件移回指定目标文件夹；当服务器未返回 COPYUID 导致调用方持有旧 RemoteID 时，
// 自动到云端废纸篓按 Message-ID 定位真实 UID 并移回 targetBox，彻底避免撤回删除静默失效。
func (p *IMAPProvider) UntrashToWithHint(ctx context.Context, remoteID, messageID, destBox string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	targetBox := strings.TrimSpace(destBox)
	if targetBox == "" {
		targetBox = "INBOX"
	}
	var newRemoteID string
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		trashBox, folders, _ := p.resolveRoleBoxLocked(c, RoleTrash)
		inTrash := (trashBox != "" && strings.EqualFold(box, trashBox)) || roleForIMAPMailbox(box, folders) == RoleTrash
		srcBox := box
		srcUID := uid
		if !inTrash && trashBox != "" && NormalizeMessageIDToken(messageID) != "" {
			if foundUID, ok := p.findUIDByMessageIDLocked(c, trashBox, messageID); ok {
				srcBox = trashBox
				srcUID = foundUID
				inTrash = true
			}
		}
		if _, err := c.Select(srcBox, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(srcUID)
		if inTrash && !strings.EqualFold(srcBox, targetBox) {
			log.Printf("[mail] IMAP Untrash 还原开始: src=%q uid=%d dest=%q", srcBox, srcUID, targetBox)
			dstMap, merr := p.moveUIDWithDestLocked(c, uidSet, targetBox)
			if merr != nil {
				return merr
			}
			if dstUID, ok := dstMap[srcUID]; ok && dstUID > 0 {
				newRemoteID = targetBox + "\x00" + strconv.FormatUint(uint64(dstUID), 10)
			}
			return nil
		}
		return c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsDel,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close()
	})
	if err == nil {
		p.invalidateFolderCache()
	}
	return newRemoteID, err
}

const (
	imapMoveBatchChunkSize     = 200
	imapEnvelopeScanChunkSize  = 500
	imapRuleFallbackMaxScanSeq = 2000 // 当服务端不支持非 ASCII UID SEARCH 时，轻量信封扫描上限（最新 2000 封）
)

func sanitizeFolderName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return "", errors.New("文件夹名称不能为空")
	}
	if strings.ContainsAny(clean, "\r\n\x00") {
		return "", errors.New("文件夹名称包含非法字符")
	}
	if len([]rune(clean)) > 64 {
		return "", errors.New("文件夹名称不能超过 64 个字符")
	}
	return clean, nil
}

func isProtectedSystemRole(role FolderRole) bool {
	switch role {
	case RoleInbox, RoleStarred, RoleSent, RoleDrafts, RoleTrash, RoleSpam, RoleArchive:
		return true
	default:
		return false
	}
}

func detectMailboxPrefix(folders []Folder) string {
	for _, f := range folders {
		if strings.HasPrefix(f.ID, "INBOX.") {
			return "INBOX."
		}
		if strings.HasPrefix(f.ID, "INBOX/") {
			return "INBOX/"
		}
	}
	return ""
}

func buildRenamedMailboxID(oldID, newName string) string {
	if idx := strings.LastIndexAny(oldID, "/."); idx >= 0 {
		return oldID[:idx+1] + newName
	}
	return newName
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

// CreateFolder 在 IMAP 服务端真实创建新文件夹，自动兼容带 INBOX. 前缀的邮局并刷新文件夹列表缓存。
func (p *IMAPProvider) CreateFolder(ctx context.Context, name string) (Folder, []Folder, error) {
	cleanName, err := sanitizeFolderName(name)
	if err != nil {
		return Folder{}, nil, err
	}
	var (
		created Folder
		folders []Folder
	)
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		existing, _ := p.listFoldersLocked(c, false, true)
		targetID := cleanName
		if err := c.Create(targetID, nil).Wait(); err != nil {
			// 部分 Dovecot/企业邮局要求自定义目录位于 INBOX. 命名空间下，自动探测回退一次
			prefix := detectMailboxPrefix(existing)
			if prefix != "" && !strings.HasPrefix(cleanName, prefix) {
				altID := prefix + cleanName
				if err2 := c.Create(altID, nil).Wait(); err2 == nil {
					targetID = altID
				} else {
					return fmt.Errorf("云端创建文件夹失败: %w", err)
				}
			} else {
				return fmt.Errorf("云端创建文件夹失败: %w", err)
			}
		}
		_ = c.Subscribe(targetID).Wait()
		refreshed, rerr := p.listFoldersLocked(c, true, false)
		if rerr == nil {
			folders = refreshed
			for _, f := range refreshed {
				if f.ID == targetID || strings.EqualFold(f.Name, cleanName) {
					created = f
					break
				}
			}
		}
		if created.ID == "" {
			acct := p.accountConfig()
			created = Folder{
				ID:        targetID,
				AccountID: acct.ID,
				Name:      cleanName,
				Role:      RoleCustom,
				ColorHex:  AvatarColorFor(cleanName),
			}
		}
		log.Printf("[mail] IMAP CREATE 文件夹成功: id=%q name=%q", created.ID, created.Name)
		return nil
	})
	return created, folders, err
}

// RenameFolder 在 IMAP 服务端重命名自定义文件夹并同步刷新文件夹列表缓存。
func (p *IMAPProvider) RenameFolder(ctx context.Context, oldID, newName string) (Folder, []Folder, error) {
	oldID = strings.TrimSpace(oldID)
	if oldID == "" {
		return Folder{}, nil, errors.New("未指定待重命名的文件夹")
	}
	cleanName, err := sanitizeFolderName(newName)
	if err != nil {
		return Folder{}, nil, err
	}
	var (
		renamed Folder
		folders []Folder
	)
	err = p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		existing, _ := p.listFoldersLocked(c, false, true)
		if isProtectedSystemRole(roleForIMAPMailbox(oldID, existing)) || strings.EqualFold(oldID, "INBOX") {
			return errors.New("系统默认文件夹不支持重命名")
		}
		newID := buildRenamedMailboxID(oldID, cleanName)
		if newID == oldID {
			for _, f := range existing {
				if f.ID == oldID {
					renamed = f
					break
				}
			}
			folders = existing
			return nil
		}
		// 切回只读 INBOX，避免部分服务器拒绝重命名当前 SELECTED 的目录
		_, _ = c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
		if err := c.Rename(oldID, newID).Wait(); err != nil {
			return fmt.Errorf("云端重命名文件夹失败: %w", err)
		}
		_ = c.Unsubscribe(oldID).Wait()
		_ = c.Subscribe(newID).Wait()
		refreshed, rerr := p.listFoldersLocked(c, true, false)
		if rerr == nil {
			folders = refreshed
			for _, f := range refreshed {
				if f.ID == newID {
					renamed = f
					break
				}
			}
		}
		if renamed.ID == "" {
			acct := p.accountConfig()
			renamed = Folder{
				ID:        newID,
				AccountID: acct.ID,
				Name:      cleanName,
				Role:      RoleCustom,
				ColorHex:  AvatarColorFor(cleanName),
			}
		}
		log.Printf("[mail] IMAP RENAME 文件夹成功: old=%q new=%q", oldID, renamed.ID)
		return nil
	})
	return renamed, folders, err
}

// DeleteFolder 在 IMAP 服务端删除自定义文件夹并刷新文件夹列表缓存。
func (p *IMAPProvider) DeleteFolder(ctx context.Context, folderID string) ([]Folder, error) {
	folderID = strings.TrimSpace(folderID)
	if folderID == "" {
		return nil, errors.New("未指定待删除的文件夹")
	}
	var folders []Folder
	err := p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		existing, _ := p.listFoldersLocked(c, false, true)
		if isProtectedSystemRole(roleForIMAPMailbox(folderID, existing)) || strings.EqualFold(folderID, "INBOX") {
			return errors.New("系统默认文件夹不支持删除")
		}
		// 删除前先切离待删目录，避免服务器拒绝删除当前选中状态下的文件夹
		_, _ = c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
		if err := c.Delete(folderID).Wait(); err != nil {
			return fmt.Errorf("云端删除文件夹失败: %w", err)
		}
		_ = c.Unsubscribe(folderID).Wait()
		if refreshed, rerr := p.listFoldersLocked(c, true, false); rerr == nil {
			folders = refreshed
		}
		log.Printf("[mail] IMAP DELETE 文件夹成功: id=%q", folderID)
		return nil
	})
	return folders, err
}

// Move 将单封邮件在云端移动到指定目标文件夹。
func (p *IMAPProvider) Move(ctx context.Context, remoteID, destBox string) error {
	_, err := p.MoveBatch(ctx, []string{remoteID}, destBox)
	return err
}

// MoveBatch 按源文件夹聚合 UID 批量执行云端 UID MOVE（每源目录仅 1 次 SELECT，按 200 封分块移动），
// 相比逐封移动减少 1~2 个数量级网络往返。返回成功移出的 remoteID 列表。
func (p *IMAPProvider) MoveBatch(ctx context.Context, remoteIDs []string, destBox string) ([]string, error) {
	destBox = strings.TrimSpace(destBox)
	if destBox == "" {
		return nil, errors.New("目标文件夹不能为空")
	}
	if len(remoteIDs) == 0 {
		return nil, nil
	}

	type groupedItem struct {
		uid      imap.UID
		remoteID string
	}
	groups := make(map[string][]groupedItem)
	order := make([]string, 0, 2)
	for _, rid := range remoteIDs {
		box, uid, err := splitRemoteID(rid)
		if err != nil || uid == 0 {
			continue
		}
		if strings.EqualFold(box, destBox) {
			continue
		}
		if _, exists := groups[box]; !exists {
			order = append(order, box)
		}
		groups[box] = append(groups[box], groupedItem{uid: uid, remoteID: rid})
	}
	if len(order) == 0 {
		return nil, nil
	}

	moved := make([]string, 0, len(remoteIDs))
	err := p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		for _, srcBox := range order {
			items := groups[srcBox]
			if len(items) == 0 {
				continue
			}
			if _, err := c.Select(srcBox, nil).Wait(); err != nil {
				return fmt.Errorf("打开源文件夹 %s 失败: %w", srcBox, err)
			}
			for start := 0; start < len(items); start += imapMoveBatchChunkSize {
				end := start + imapMoveBatchChunkSize
				if end > len(items) {
					end = len(items)
				}
				var uidSet imap.UIDSet
				for _, it := range items[start:end] {
					uidSet.AddNum(it.uid)
				}
				if err := p.moveUIDLocked(c, uidSet, destBox); err != nil {
					return err
				}
				for _, it := range items[start:end] {
					moved = append(moved, it.remoteID)
				}
			}
		}
		return nil
	})
	if len(moved) > 0 {
		p.invalidateFolderCache()
	}
	return moved, err
}

// SearchAndMove 在指定源文件夹（通常为 INBOX）中免正文下载检索全部命中 rule 的历史邮件，
// 并按批量 UID MOVE 一次性移至 destBox，返回已移动的源 remoteID 列表。
func (p *IMAPProvider) SearchAndMove(ctx context.Context, srcBox, destBox string, rule AutoMoveRule) ([]string, error) {
	srcBox = strings.TrimSpace(srcBox)
	if srcBox == "" {
		srcBox = "INBOX"
	}
	destBox = strings.TrimSpace(destBox)
	if destBox == "" || strings.EqualFold(srcBox, destBox) {
		return nil, nil
	}
	if !rule.Enabled {
		rule.Enabled = true
	}

	var moved []string
	err := p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		sel, err := c.Select(srcBox, nil).Wait()
		if err != nil {
			return fmt.Errorf("打开文件夹 %s 失败: %w", srcBox, err)
		}
		if sel == nil || sel.NumMessages == 0 {
			return nil
		}

		matchedUIDs, err := p.findMatchingUIDsLocked(c, sel.NumMessages, rule)
		if err != nil {
			return err
		}
		if len(matchedUIDs) == 0 {
			return nil
		}
		log.Printf("[mail] 规则云端命中 %d 封历史邮件: src=%q dest=%q rule=%q", len(matchedUIDs), srcBox, destBox, rule.Name)
		for start := 0; start < len(matchedUIDs); start += imapMoveBatchChunkSize {
			end := start + imapMoveBatchChunkSize
			if end > len(matchedUIDs) {
				end = len(matchedUIDs)
			}
			var uidSet imap.UIDSet
			for _, u := range matchedUIDs[start:end] {
				uidSet.AddNum(u)
			}
			if err := p.moveUIDLocked(c, uidSet, destBox); err != nil {
				return err
			}
			for _, u := range matchedUIDs[start:end] {
				moved = append(moved, srcBox+"\x00"+strconv.FormatUint(uint64(u), 10))
			}
		}
		return nil
	})
	if len(moved) > 0 {
		p.invalidateFolderCache()
	}
	return moved, err
}

// findMatchingUIDsLocked 优先走服务端 UID SEARCH（零正文流量），对非 ASCII 关键词或不支持的服务器优雅降级为轻量 ENVELOPE 批扫描。
func (p *IMAPProvider) findMatchingUIDsLocked(c *imapclient.Client, total uint32, rule AutoMoveRule) ([]imap.UID, error) {
	val := strings.TrimSpace(rule.MatchValue)
	if val == "" || total == 0 {
		return nil, nil
	}
	headerKey := "From"
	if rule.MatchType == RuleMatchSubject {
		headerKey = "Subject"
	}

	// 1. ASCII 条件（绝大多数邮箱地址与英文关键词）先走服务端 UID SEARCH，再强制做轻量 ENVELOPE 核验防子串误杀或服务端异常吐全箱
	if isASCIIString(val) {
		crit := &imap.SearchCriteria{
			Header: []imap.SearchCriteriaHeaderField{{Key: headerKey, Value: val}},
		}
		if sr, err := c.UIDSearch(crit, nil).Wait(); err == nil {
			uids := sr.AllUIDs()
			if len(uids) == 0 {
				return nil, nil
			}
			return verifyUIDsByEnvelopeLocked(c, uids, rule)
		}
	} else {
		// 2. 非 ASCII（如中文主题关键词）：先尝试标准 UID SEARCH；部分邮局支持 UTF-8 直接命中，随后同样严格做 ENVELOPE 核验
		crit := &imap.SearchCriteria{
			Header: []imap.SearchCriteriaHeaderField{{Key: headerKey, Value: val}},
		}
		if sr, err := c.UIDSearch(crit, nil).Wait(); err == nil {
			if uids := sr.AllUIDs(); len(uids) > 0 {
				return verifyUIDsByEnvelopeLocked(c, uids, rule)
			}
		}
	}

	// 3. 优雅回退：分批仅拉取 UID + ENVELOPE（极小信封头，零正文/附件下载）在本地精准匹配
	startSeq := uint32(1)
	if total > imapRuleFallbackMaxScanSeq {
		startSeq = total - imapRuleFallbackMaxScanSeq + 1
	}
	var matched []imap.UID
	for hi := total; hi >= startSeq; {
		lo := startSeq
		if hi > startSeq+imapEnvelopeScanChunkSize-1 {
			lo = hi - imapEnvelopeScanChunkSize + 1
		}
		var seqSet imap.SeqSet
		seqSet.AddRange(lo, hi)
		items, err := c.Fetch(seqSet, &imap.FetchOptions{
			UID:      true,
			Envelope: true,
		}).Collect()
		if err != nil {
			return matched, err
		}
		for _, item := range items {
			if item.UID == 0 || item.Envelope == nil {
				continue
			}
			if envelopeMatchesRule(item.Envelope, rule) {
				matched = append(matched, item.UID)
			}
		}
		if lo <= startSeq {
			break
		}
		hi = lo - 1
	}
	return matched, nil
}

func verifyUIDsByEnvelopeLocked(c *imapclient.Client, uids []imap.UID, rule AutoMoveRule) ([]imap.UID, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	var verified []imap.UID
	for start := 0; start < len(uids); start += imapEnvelopeScanChunkSize {
		end := start + imapEnvelopeScanChunkSize
		if end > len(uids) {
			end = len(uids)
		}
		var uidSet imap.UIDSet
		for _, u := range uids[start:end] {
			uidSet.AddNum(u)
		}
		items, err := c.Fetch(uidSet, &imap.FetchOptions{
			UID:      true,
			Envelope: true,
		}).Collect()
		if err != nil {
			// 核验失败时严禁把未经核验的全量 SEARCH 结果交出去批量移动，避免非标准邮局吐全箱导致误移整个收件箱
			return nil, fmt.Errorf("核验规则匹配信封失败，已中止批量移动以防误移: %w", err)
		}
		for _, item := range items {
			if item.UID != 0 && item.Envelope != nil && envelopeMatchesRule(item.Envelope, rule) {
				verified = append(verified, item.UID)
			}
		}
	}
	return verified, nil
}

func envelopeMatchesRule(env *imap.Envelope, rule AutoMoveRule) bool {
	if env == nil {
		return false
	}
	subject := DecodeHeader(env.Subject)
	var fromName, fromEmail string
	if len(env.From) > 0 {
		fromEmail = env.From[0].Addr()
		fromName = DecodeHeader(env.From[0].Name)
	}
	return rule.MatchesFields(fromName, fromEmail, subject)
}

// 明文 SMTP 仅用于用户明确选择不加密的自定义服务器。加密连接仍由标准库校验。
type unencryptedSMTPAuth struct {
	host, username, password string
}

func (a unencryptedSMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if server.Name != a.host || server.TLS {
		return "", nil, errors.New("SMTP 服务器或加密方式不匹配")
	}
	if !slices.ContainsFunc(server.Auth, func(method string) bool { return strings.EqualFold(method, "PLAIN") }) {
		return "", nil, errors.New("服务器未声明支持 AUTH PLAIN")
	}
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

func (unencryptedSMTPAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("SMTP PLAIN 认证响应异常")
	}
	return nil, nil
}

// 测试连接与发信共用完整握手和认证。握手失败时直接断开，绝不回退到明文。
func (p *IMAPProvider) withSMTP(ctx context.Context, acct AccountConfig, fn func(*smtp.Client, deadlineCloser) error) error {
	return p.withSMTPAttempt(ctx, acct, true, fn)
}

func (p *IMAPProvider) withSMTPAttempt(ctx context.Context, acct AccountConfig, allowOAuthRetry bool, fn func(*smtp.Client, deadlineCloser) error) error {
	useOAuth := p.isOAuth()
	var oauthToken string
	if useOAuth {
		var err error
		oauthToken, err = p.ensureOAuthToken(ctx, false)
		if err != nil {
			return err
		}
	}

	tlsCfg := &tls.Config{ServerName: acct.SMTPHost, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	plain := acct.Provider == ProviderIMAP && acct.SMTPTLS == EncryptionNone && !useOAuth
	if plain || acct.SMTPTLS == EncryptionStartTLS {
		conn, err = dialTCPWithProxy(ctx, acct.SMTPHost, acct.SMTPPort)
	} else {
		conn, err = dialTLSWithProxy(ctx, acct.SMTPHost, acct.SMTPPort, tlsCfg)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP %s:%d 失败: %w", acct.SMTPHost, acct.SMTPPort, err)
	}
	closed := false
	closeConn := func() {
		if !closed {
			closed = true
			_ = conn.Close()
		}
	}
	defer closeConn()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()
	applyConnDeadline(ctx, conn, 30*time.Second)
	client, err := smtp.NewClient(conn, acct.SMTPHost)
	if err != nil {
		return err
	}
	if acct.SMTPTLS == EncryptionStartTLS {
		if err = client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("SMTP STARTTLS 握手失败: %w", err)
		}
	}
	user := strings.TrimSpace(acct.Username)
	if user == "" {
		user = acct.Email
	}
	var auth smtp.Auth
	if useOAuth {
		auth = newXOAuth2SMTPAuth(acct.SMTPHost, user, oauthToken)
	} else {
		password := p.cleanPassword()
		auth = smtp.PlainAuth("", user, password, acct.SMTPHost)
		if plain {
			auth = unencryptedSMTPAuth{acct.SMTPHost, user, password}
		}
	}
	applyConnDeadline(ctx, conn, 30*time.Second)
	if err = client.Auth(auth); err != nil {
		if useOAuth && allowOAuthRetry && ctx.Err() == nil && p.hasRefreshToken() {
			stopCancel()
			closeConn()
			if _, rerr := p.ensureOAuthTokenWithFailed(ctx, true, oauthToken); rerr != nil {
				if errors.Is(rerr, ErrOAuthReauthRequired) {
					return rerr
				}
			} else {
				return p.withSMTPAttempt(ctx, acct, false, fn)
			}
		}
		if useOAuth {
			return fmt.Errorf("SMTP OAuth2 认证失败（请确认该微软账号已启用经过身份验证的 SMTP，或核对 SMTP 主机设置）: %w", err)
		}
		return fmt.Errorf("SMTP 认证失败（请检查应用专用密码/授权码）: %w", err)
	}
	if err = fn(client, conn); err != nil {
		return err
	}
	applyConnDeadline(ctx, conn, 10*time.Second)
	_ = client.Quit()
	return nil
}

func (p *IMAPProvider) testSMTP(ctx context.Context) error {
	return p.withSMTP(ctx, p.accountConfig(), func(*smtp.Client, deadlineCloser) error { return nil })
}

func (p *IMAPProvider) Send(ctx context.Context, req SendRequest) (*Message, error) {
	acct := p.accountConfig()
	if strings.TrimSpace(req.MessageID) == "" {
		req.MessageID = GenerateRFC2822MessageID(acct.Email)
	} else {
		req.MessageID = normalizeRFC2822MessageID(req.MessageID, acct.Email)
	}
	header, err := messageHeaders(acct.DisplayName, acct.Email, req)
	if err != nil {
		return nil, err
	}

	recipients := make([]string, 0, len(req.To)+len(req.Cc))
	for _, r := range append(append([]string{}, req.To...), req.Cc...) {
		_, em := ParseAddress(r)
		if em != "" {
			recipients = append(recipients, em)
		}
	}
	if len(recipients) == 0 {
		return nil, errors.New("收件人邮箱不能为空")
	}

	err = p.withSMTP(ctx, acct, func(client *smtp.Client, conn deadlineCloser) error {
		applyConnDeadline(ctx, conn, 30*time.Second)
		if err := client.Mail(acct.Email); err != nil {
			return err
		}
		for _, rcpt := range recipients {
			applyConnDeadline(ctx, conn, 30*time.Second)
			if err := client.Rcpt(rcpt); err != nil {
				return err
			}
		}
		applyConnDeadline(ctx, conn, 60*time.Second)
		w, err := client.Data()
		if err != nil {
			return err
		}
		if err = writeMessageBody(w, header, req); err != nil {
			// DATA 的 Close 会提交邮件。读取或编码中断时直接断开连接，避免提交残缺的邮件。
			_ = conn.Close()
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	remoteID := fmt.Sprintf("Sent\x00smtp-%d", time.Now().UnixNano())
	inReplyTo := NormalizeMessageIDToken(req.InReplyTo)
	refs := ExtractMessageIDTokens(req.References)
	if inReplyTo != "" && !slices.Contains(refs, inReplyTo) {
		refs = append(refs, inReplyTo)
	}
	threadID := strings.TrimSpace(req.ThreadID)
	if threadID == "" && len(refs) > 0 {
		threadID = refs[0]
	}
	if threadID == "" {
		threadID = strings.TrimSpace(req.InReplyTo)
	}
	if threadID == "" {
		threadID = req.MessageID
	}
	msg := &Message{
		ID:              acct.ID + ":" + remoteID,
		RemoteID:        remoteID,
		ThreadID:        threadID,
		MessageID:       req.MessageID,
		InReplyTo:       inReplyTo,
		References:      refs,
		AccountID:       acct.ID,
		AccountLabel:    acct.Label,
		AccountColorHex: acct.ColorHex,
		Provider:        acct.Provider,
		FromName:        "我 → " + strings.Join(req.To, ", "),
		FromEmail:       acct.Email,
		To:              req.To,
		Cc:              req.Cc,
		Subject:         req.Subject,
		Snippet:         BuildSnippet("", req.BodyText, req.BodyHTML),
		BodyText:        req.BodyText,
		BodyHTML:        req.BodyHTML,
		BodyFullLoaded:  true,
		Date:            time.Now(),
		FolderRole:      RoleSent,
		AvatarText:      AvatarInitials(acct.DisplayName, acct.Email),
		AvatarColorHex:  acct.ColorHex,
	}
	msg.AISummaryPoints, msg.QuickReplies = BuildLocalSummary(msg)
	return msg, nil
}

func (p *IMAPProvider) SaveDraft(_ context.Context, req SendRequest) (*Message, error) {
	acct := p.accountConfig()
	remoteID := fmt.Sprintf("%s%d", localDraftPrefix, time.Now().UnixNano())
	var atts []Attachment
	for i, a := range req.Attachments {
		fname := strings.TrimSpace(a.Filename)
		if fname == "" {
			fname = filepath.Base(a.Path)
		}
		atts = append(atts, Attachment{
			ID:          fmt.Sprintf("draft-att-%d", i+1),
			LocalPath:   strings.TrimSpace(a.Path),
			Filename:    fname,
			ContentType: a.MIMEType,
			Size:        a.Size,
		})
	}
	inReplyTo := NormalizeMessageIDToken(req.InReplyTo)
	refs := ExtractMessageIDTokens(req.References)
	if inReplyTo != "" && !slices.Contains(refs, inReplyTo) {
		refs = append(refs, inReplyTo)
	}
	msg := &Message{
		ID:              acct.ID + ":" + remoteID,
		RemoteID:        remoteID,
		ThreadID:        strings.TrimSpace(req.ThreadID),
		InReplyTo:       inReplyTo,
		References:      refs,
		AccountID:       acct.ID,
		AccountLabel:    acct.Label,
		AccountColorHex: acct.ColorHex,
		Provider:        acct.Provider,
		FromName:        "草稿 · " + strings.Join(req.To, ", "),
		FromEmail:       acct.Email,
		To:              req.To,
		Cc:              req.Cc,
		Subject:         strings.TrimSpace(req.Subject),
		Snippet:         BuildSnippet("", req.BodyText, req.BodyHTML),
		BodyText:        req.BodyText,
		BodyHTML:        req.BodyHTML,
		BodyFullLoaded:  true,
		Attachments:     atts,
		HasAttach:       len(atts) > 0,
		Date:            time.Now(),
		FolderRole:      RoleDrafts,
		AvatarText:      "草",
		AvatarColorHex:  "#64748B",
	}
	return msg, nil
}

// FetchMessageBody 按 UID 拉取单封邮件的完整 RFC 2822 正文（不截断），用于还原 512 KiB 以上的高清内嵌图与长正文。
func (p *IMAPProvider) FetchMessageBody(ctx context.Context, remoteID string) (ParsedBody, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return ParsedBody{}, err
	}
	var parsed ParsedBody
	err = p.withPooledClient(ctx, func(c *imapclient.Client) error {
		if _, err := c.Select(box, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		sec := &imap.FetchItemBodySection{Peek: true}
		items, err := collectFetchSafe(ctx, c.Fetch(uidSet, &imap.FetchOptions{
			BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
			BodySection:   []*imap.FetchItemBodySection{sec},
		}))
		if err != nil {
			return fmt.Errorf("拉取完整邮件正文失败: %w", err)
		}
		if len(items) == 0 {
			return errors.New("拉取完整邮件正文失败: 服务器未返回该邮件")
		}
		raw := items[0].FindBodySection(sec)
		if len(raw) == 0 {
			return errors.New("邮件正文为空")
		}
		parsed = ParseMIMEBody(raw)
		if items[0].BodyStructure != nil {
			parsed.Attachments = mergeAttachmentsWithBodyStructure(items[0].BodyStructure, parsed.Attachments, parsed.HTML, parsed.InlineData, false)
		}
		return nil
	})
	return parsed, err
}

func (p *IMAPProvider) DownloadAttachment(ctx context.Context, remoteID, attachmentID string) ([]byte, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return nil, err
	}
	var out []byte
	err = p.withPooledClientConn(ctx, func(c *imapclient.Client, conn deadlineCloser) error {
		applyConnDeadline(ctx, conn, 20*time.Second)
		if _, err := c.Select(box, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)

		// 优先通过极轻量 BODYSTRUCTURE 定位目标附件的精确 MIME section，仅下载单个附件 part 并流式解码，
		// 彻底避免下载单个小附件时重拉整封多附件大邮件，以及整封邮件超 32 MiB 导致末尾附件被截断的问题。
		applyConnDeadline(ctx, conn, 15*time.Second)
		bsItems, bsErr := collectFetchSafe(ctx, c.Fetch(uidSet, &imap.FetchOptions{
			BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		}))
		if bsErr != nil {
			// BODYSTRUCTURE FETCH 异常后不得在同一脏连接上继续发整封邮件 FETCH，直接报错让外层重置连接池
			return bsErr
		}
		if len(bsItems) > 0 && bsItems[0].BodyStructure != nil {
			if partPath, sp, ok := resolveAttachmentPartFromBodyStructure(bsItems[0].BodyStructure, attachmentID); ok && len(partPath) > 0 {
				// 编码体积明显超过 25 MiB 原始上限（留 1 MiB 容差）时直接零流量拦截
				if est := estimateDecodedPartSize(int64(sp.Size), sp.Encoding); est > maxAttachmentDownloadBytes+(1<<20) {
					return ErrAttachmentTooLarge
				}
				partSec := &imap.FetchItemBodySection{
					Part: partPath,
					Peek: true,
				}
				applyConnDeadline(ctx, conn, 60*time.Second)
				partItems, pErr := collectFetchSafe(ctx, c.Fetch(uidSet, &imap.FetchOptions{
					BodySection: []*imap.FetchItemBodySection{partSec},
				}))
				if pErr != nil {
					return fmt.Errorf("按 MIME 分段拉取附件失败: %w", pErr)
				}
				if len(partItems) > 0 {
					rawPart := partItems[0].FindBodySection(partSec)
					if len(rawPart) > 0 || sp.Size == 0 {
						decoded, dErr := decodeIMAPPartBytes(rawPart, sp.Encoding, maxAttachmentDownloadBytes)
						if dErr != nil {
							return dErr
						}
						out = decoded
						return nil
					}
				}
			}
		}

		// 兼容回退：服务端未返回有效 BODYSTRUCTURE 时退回整封拉取提取
		sec := &imap.FetchItemBodySection{Peek: true}
		applyConnDeadline(ctx, conn, 60*time.Second)
		items, err := collectFetchSafe(ctx, c.Fetch(uidSet, &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{sec}}))
		if err != nil {
			return fmt.Errorf("拉取附件所在邮件失败: %w", err)
		}
		if len(items) == 0 {
			return errors.New("拉取附件所在邮件失败: 服务器未返回该邮件")
		}
		raw := items[0].FindBodySection(sec)
		if len(raw) == 0 {
			return errors.New("邮件正文为空")
		}
		data, ok, aerr := extractMIMEAttachment(raw, attachmentID)
		if aerr != nil {
			return aerr
		}
		if !ok {
			log.Printf("[imap] 未找到附件 %s", attachmentID)
			return errors.New("未找到对应附件数据")
		}
		out = data
		return nil
	})
	return out, err
}

// legacyPartIDForPath 计算与 ParseMIMEBody 完全一致的兼容附件 ID（如 [2] -> "part-2", [1,2] -> "part-102"）；
// 若某层子分段序号超过 99（百进制编码会碰撞），返回 false 以便改用无歧义的 "sec-<path>"。
func legacyPartIDForPath(topIsSingle bool, path []int) (string, bool) {
	if topIsSingle {
		return "part-0", true
	}
	if len(path) == 0 {
		return "", false
	}
	idx := 0
	for _, p := range path {
		if p <= 0 || p >= 100 {
			return "", false
		}
		idx = idx*100 + p
	}
	return fmt.Sprintf("part-%d", idx), true
}

func decodeBodyStructureFilename(sp *imap.BodyStructureSinglePart) string {
	if sp == nil {
		return ""
	}
	if fn := strings.TrimSpace(DecodeHeader(sp.Filename())); fn != "" {
		return fn
	}
	if sp.Extended != nil && sp.Extended.Disposition != nil {
		for k, v := range sp.Extended.Disposition.Params {
			if strings.EqualFold(k, "filename") || strings.EqualFold(k, "filename*") {
				if fn := strings.TrimSpace(DecodeHeader(v)); fn != "" {
					return fn
				}
			}
		}
	}
	for k, v := range sp.Params {
		if strings.EqualFold(k, "name") || strings.EqualFold(k, "name*") {
			if fn := strings.TrimSpace(DecodeHeader(v)); fn != "" {
				return fn
			}
		}
	}
	return ""
}

func estimateDecodedPartSize(encodedSize int64, encoding string) int64 {
	if encodedSize <= 0 {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		lines := encodedSize / 78
		clean := encodedSize - lines*2
		if clean < 0 {
			clean = encodedSize
		}
		return (clean * 3) / 4
	default:
		return encodedSize
	}
}

// mergeAttachmentsWithBodyStructure 利用 IMAP BODYSTRUCTURE 补齐列表 512 KiB 部分抓取阶段未能触达的附件元数据与真实体积，
// 并为已有附件补齐精确的 MIME section 路径供单 part 按需下载使用。
func mergeAttachmentsWithBodyStructure(
	bs imap.BodyStructure,
	parsedAtts []Attachment,
	parsedHTML string,
	inlineData map[string]string,
	bodyTruncated bool,
) []Attachment {
	if bs == nil {
		return parsedAtts
	}
	_, topIsSingle := bs.(*imap.BodyStructureSinglePart)
	out := slices.Clone(parsedAtts)
	byID := make(map[string]int, len(out))
	bySection := make(map[string]int, len(out))
	for i := range out {
		byID[out[i].ID] = i
		if out[i].Section != "" {
			bySection[out[i].Section] = i
		}
	}
	lowerHTML := strings.ToLower(parsedHTML)

	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		secPath := slices.Clone(path)
		if len(secPath) == 0 {
			secPath = []int{1}
		}
		secStr := formatIMAPPartPath(secPath)
		legacyID, hasLegacy := legacyPartIDForPath(topIsSingle, secPath)
		attID := "sec-" + secStr
		if hasLegacy {
			attID = legacyID
		}

		ct := strings.ToLower(strings.TrimSpace(sp.MediaType()))
		if ct == "" {
			ct = "text/plain"
		}
		disp := ""
		if d := sp.Disposition(); d != nil {
			disp = strings.ToLower(strings.TrimSpace(d.Value))
		}
		filename := decodeBodyStructureFilename(sp)
		cid := strings.Trim(strings.TrimSpace(sp.ID), "<>")
		cloc := ""
		if sp.Extended != nil {
			cloc = strings.TrimSpace(sp.Extended.Location)
		}

		// 若已存在于 parsedAtts 中，补全 Section 并修正截断导致的不完整体积（包括 12 MiB 单 part 内存保护截断）
		existingIdx := -1
		if idx, exists := bySection[secStr]; exists {
			existingIdx = idx
		} else if hasLegacy {
			if idx, exists := byID[legacyID]; exists {
				existingIdx = idx
			}
		}
		estSize := estimateDecodedPartSize(int64(sp.Size), sp.Encoding)
		if existingIdx >= 0 {
			if out[existingIdx].Section == "" {
				out[existingIdx].Section = secStr
			}
			if (bodyTruncated || out[existingIdx].Size >= 12<<20) && estSize > out[existingIdx].Size {
				out[existingIdx].Size = estSize
			}
			if filename != "" && strings.HasPrefix(out[existingIdx].Filename, "附件-") {
				out[existingIdx].Filename = filename
			}
			return sp.MessageRFC822 == nil
		}

		isAttachmentOrResource := disp == "attachment" ||
			(filename != "" && ct != "text/plain" && ct != "text/html") ||
			strings.HasPrefix(ct, "image/") ||
			(cid != "" && ct != "text/plain" && ct != "text/html")
		if !isAttachmentOrResource {
			return sp.MessageRFC822 == nil
		}

		// 排除已在 HTML 正文中通过 cid: / Content-Location 内嵌或显式 inline 的正文插图
		if resolveImageContentType(ct, filename) != "" {
			if disp == "inline" {
				return sp.MessageRFC822 == nil
			}
			if cid != "" {
				if inlineData != nil && inlineData[cid] != "" {
					return sp.MessageRFC822 == nil
				}
				if lowerHTML != "" && strings.Contains(lowerHTML, "cid:"+strings.ToLower(cid)) {
					return sp.MessageRFC822 == nil
				}
			}
			if cloc != "" && parsedHTML != "" && strings.Contains(parsedHTML, cloc) {
				return sp.MessageRFC822 == nil
			}
		}

		// 仅在邮件列表抓取被截断（或 ParseMIMEBody 因单 part 12 MiB 上限未读到末尾分段）时，补齐后面尚未扫到的真实附件
		if !bodyTruncated && len(parsedAtts) > 0 && sp.Size < 12<<20 {
			return sp.MessageRFC822 == nil
		}

		if filename == "" {
			filename = "附件-" + attID
		}
		newAtt := Attachment{
			ID:          attID,
			Section:     secStr,
			Filename:    filename,
			ContentType: ct,
			Size:        estSize,
			Inline:      false,
		}
		byID[newAtt.ID] = len(out)
		bySection[secStr] = len(out)
		out = append(out, newAtt)
		return sp.MessageRFC822 == nil
	})

	return out
}

func resolveAttachmentPartFromBodyStructure(bs imap.BodyStructure, attachmentID string) ([]int, *imap.BodyStructureSinglePart, bool) {
	if bs == nil || strings.TrimSpace(attachmentID) == "" {
		return nil, nil, false
	}
	target := strings.TrimSpace(attachmentID)
	wantSec := strings.TrimPrefix(target, "sec-")
	_, topIsSingle := bs.(*imap.BodyStructureSinglePart)

	var (
		foundPath []int
		foundPart *imap.BodyStructureSinglePart
	)
	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		if foundPart != nil {
			return false
		}
		sp, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		secPath := slices.Clone(path)
		if len(secPath) == 0 {
			secPath = []int{1}
		}
		secStr := formatIMAPPartPath(secPath)
		if target == secStr || ("sec-"+secStr) == target || (wantSec != target && wantSec == secStr) {
			foundPath = secPath
			foundPart = sp
			return false
		}
		if legacyID, ok := legacyPartIDForPath(topIsSingle, secPath); ok && legacyID == target {
			foundPath = secPath
			foundPart = sp
			return false
		}
		return sp.MessageRFC822 == nil
	})
	return foundPath, foundPart, foundPart != nil
}

type whitespaceSkippingReader struct {
	src []byte
	pos int
}

func (r *whitespaceSkippingReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) && r.pos < len(r.src) {
		b := r.src[r.pos]
		r.pos++
		if b == '\r' || b == '\n' || b == ' ' || b == '\t' {
			continue
		}
		p[n] = b
		n++
	}
	if n == 0 && r.pos >= len(r.src) {
		return 0, io.EOF
	}
	return n, nil
}

// decodeIMAPPartBytes 按 Content-Transfer-Encoding 流式解码单个 IMAP BODY[section] 字节流，
// 严格执行 maxBytes（25 MiB）上限保护，超限时立即返回 ErrAttachmentTooLarge。
func decodeIMAPPartBytes(raw []byte, encoding string, maxBytes int64) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		wsReader := &whitespaceSkippingReader{src: raw}
		dec := base64.NewDecoder(base64.StdEncoding, wsReader)
		out, err := io.ReadAll(io.LimitReader(dec, maxBytes+1))
		if int64(len(out)) > maxBytes {
			return nil, ErrAttachmentTooLarge
		}
		if err != nil {
			// 兼容部分非规范邮件客户端发出的无 '=' 填充 Base64 分段
			clean := make([]byte, 0, len(raw))
			for _, b := range raw {
				if b != '\r' && b != '\n' && b != ' ' && b != '\t' {
					clean = append(clean, b)
				}
			}
			clean = bytes.TrimRight(clean, "=")
			rawDec := base64.NewDecoder(base64.RawStdEncoding, bytes.NewReader(clean))
			out2, err2 := io.ReadAll(io.LimitReader(rawDec, maxBytes+1))
			if err2 != nil {
				return nil, fmt.Errorf("解码 Base64 附件失败: %w", err)
			}
			if int64(len(out2)) > maxBytes {
				return nil, ErrAttachmentTooLarge
			}
			return out2, nil
		}
		return out, nil

	case "quoted-printable":
		qp := quotedprintable.NewReader(bytes.NewReader(raw))
		out, err := io.ReadAll(io.LimitReader(qp, maxBytes+1))
		if err != nil {
			return nil, fmt.Errorf("解码 Quoted-Printable 附件失败: %w", err)
		}
		if int64(len(out)) > maxBytes {
			return nil, ErrAttachmentTooLarge
		}
		return out, nil

	default:
		if int64(len(raw)) > maxBytes {
			return nil, ErrAttachmentTooLarge
		}
		return raw, nil
	}
}

func extractMIMEAttachment(raw []byte, targetID string) ([]byte, bool, error) {
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return nil, false, nil
	}
	if entity == nil {
		return nil, false, nil
	}
	return findAttachmentPart(entity, targetID, 0, false, nil, 0)
}

func findAttachmentPart(e *message.Entity, targetID string, partIdx int, partOverflow bool, partPath []int, depth int) ([]byte, bool, error) {
	if depth > maxMIMEDepth {
		return nil, false, nil
	}
	if mr := e.MultipartReader(); mr != nil {
		idx := 0
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil && !message.IsUnknownCharset(err) {
				break
			}
			if p != nil {
				idx++
				childPath := append(slices.Clone(partPath), idx)
				nextOverflow := partOverflow || len(childPath) > 8 || partIdx > (1<<50)/100
				nextIdx := 0
				if !nextOverflow {
					nextIdx = partIdx*100 + idx
				}
				data, ok, ferr := findAttachmentPart(p, targetID, nextIdx, nextOverflow, childPath, depth+1)
				if ferr != nil || ok {
					return data, ok, ferr
				}
			}
		}
		return nil, false, nil
	}
	secPath := partPath
	if len(secPath) == 0 {
		secPath = []int{1}
	}
	secStr := formatIMAPPartPath(secPath)
	matchLegacy := !partOverflow && fmt.Sprintf("part-%d", partIdx) == targetID
	if matchLegacy || "sec-"+secStr == targetID || secStr == targetID {
		data, err := io.ReadAll(io.LimitReader(e.Body, maxAttachmentDownloadBytes+1))
		if err != nil {
			return nil, false, fmt.Errorf("读取附件数据失败: %w", err)
		}
		if len(data) > maxAttachmentDownloadBytes {
			return nil, false, ErrAttachmentTooLarge
		}
		return data, true, nil
	}
	return nil, false, nil
}

// selectOlderUIDWindow 从按 UID 升序排列的历史候选集合中选取待拉取的一页窗口：
// 重启后若本地已连续缓存大量较新历史邮件，跳过尾部连续已缓存 UID，一步定位到第一封未缓存邮件，
// 避免「加载更早邮件」反复空转复用已缓存页；同时严格保留中间所有未缓存空洞。
func selectOlderUIDWindow(allUIDs []imap.UID, maxResults int, cachedUIDs map[uint32]Message, canUseCache bool) (windowUIDs []imap.UID, oldestUID uint32, hasMore bool) {
	if len(allUIDs) == 0 {
		return nil, 0, false
	}
	winEnd := len(allUIDs)
	if canUseCache {
		for winEnd > 0 {
			if _, ok := cachedUIDs[uint32(allUIDs[winEnd-1])]; !ok {
				break
			}
			winEnd--
		}
		if winEnd == 0 {
			// 更早的所有远端 UID 均已在本地缓存齐全，直接触底
			return nil, uint32(allUIDs[0]), false
		}
	}
	winStart := 0
	if winEnd > maxResults {
		winStart = winEnd - maxResults
	}
	windowUIDs = allUIDs[winStart:winEnd]
	oldestUID = uint32(windowUIDs[0])
	if !canUseCache {
		return windowUIDs, oldestUID, winStart > 0
	}
	for i := winStart - 1; i >= 0; i-- {
		if _, ok := cachedUIDs[uint32(allUIDs[i])]; !ok {
			hasMore = true
			break
		}
	}
	return windowUIDs, oldestUID, hasMore
}
