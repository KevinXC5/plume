package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net/smtp"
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
	secrets AccountSecrets

	// 关闭控制与在途连接打断句柄（独立轻量锁，确保 Close() 永不等待 poolMu / quickMu 阻塞主线程）
	closeMu      sync.Mutex
	closed       bool
	activeCancel context.CancelFunc
	activeConn   deadlineCloser
	quickCancel  context.CancelFunc
	quickConn    deadlineCloser

	// 账号级 IMAP 长连接复用池（受互斥锁保护，自动保活、断线重连与空闲回收）
	poolMu         sync.Mutex
	pooledClient   *imapclient.Client
	pooledConn     deadlineCloser
	pooledLastUsed time.Time
	cachedFolders  []Folder
	foldersAt      time.Time

	// 轻量优先写操作串行锁：当 poolMu 被长耗时同步占用时，允许标已读/红旗走独立短连接立即落远端，避免等锁超时
	quickMu sync.Mutex
}

func NewIMAPProvider(account AccountConfig, secrets AccountSecrets) *IMAPProvider {
	ApplyPreset(&account)
	return &IMAPProvider{
		account: account,
		secrets: secrets,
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
	if p.poolMu.TryLock() {
		p.resetConnLocked()
		p.poolMu.Unlock()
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
	if p.pooledConn != nil {
		p.clearActiveConn(p.pooledConn)
	}
	if p.pooledClient != nil {
		_ = p.pooledClient.Close()
		p.pooledClient = nil
	}
	p.pooledConn = nil
	p.pooledLastUsed = time.Time{}
}

func (p *IMAPProvider) cleanPassword() string {
	pw := strings.TrimSpace(p.secrets.Password)
	if p.account.Provider == ProviderGmail || p.account.Provider == ProviderQQ {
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
	tlsCfg := &tls.Config{
		ServerName: p.account.IMAPHost,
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
	if strings.EqualFold(p.account.IMAPTLS, "starttls") {
		rawConn, err := dialTCPWithProxy(ctx, p.account.IMAPHost, p.account.IMAPPort)
		if err != nil {
			return nil, nil, fmt.Errorf("连接 IMAP 服务器 %s:%d 失败: %w", p.account.IMAPHost, p.account.IMAPPort, err)
		}
		applyConnDeadline(ctx, rawConn, 15*time.Second)
		if opts == nil {
			opts = &imapclient.Options{}
		}
		opts.TLSConfig = tlsCfg
		c, err = imapclient.NewStartTLS(rawConn, opts)
		if err != nil {
			_ = rawConn.Close()
			return nil, nil, fmt.Errorf("IMAP STARTTLS 握手失败: %w", err)
		}
		deadlineFn = rawConn
	} else {
		tlsConn, err := dialTLSWithProxy(ctx, p.account.IMAPHost, p.account.IMAPPort, tlsCfg)
		if err != nil {
			return nil, nil, fmt.Errorf("连接 IMAPS 服务器 %s:%d 失败: %w", p.account.IMAPHost, p.account.IMAPPort, err)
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

	// 关键协议兼容：必须先等待服务器发送 * OK 欢迎语，再发 LOGIN。
	// QQ 邮箱（XMIMAP4Server）等服务器不支持 greeting 前抢发命令，否则会直接丢弃 LOGIN 导致死锁。
	if err := c.WaitGreeting(); err != nil {
		_ = c.Close()
		return nil, nil, fmt.Errorf("等待 IMAP 服务器响应失败: %w", err)
	}

	user := strings.TrimSpace(p.account.Username)
	if user == "" {
		user = strings.TrimSpace(p.account.Email)
	}
	if err := c.Login(user, p.cleanPassword()).Wait(); err != nil {
		_ = c.Close()
		return nil, nil, fmt.Errorf("IMAP 登录失败（请核对邮箱地址与应用专用密码/授权码）: %w", err)
	}

	if p.account.RequireIMAPID || strings.Contains(strings.ToLower(p.account.IMAPHost), "163.com") || strings.Contains(strings.ToLower(p.account.IMAPHost), "126.com") {
		_, _ = c.ID(&imap.IDData{
			Name:    "Plume",
			Version: "0.1.0",
			Vendor:  "PlumeMail",
		}).Wait()
	}

	_ = deadlineFn.SetDeadline(time.Time{})
	select {
	case <-ctx.Done():
		_ = c.Close()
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
	if p.isClosed() {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.poolMu.Lock()
	defer func() {
		if p.isClosed() {
			p.resetConnLocked()
		}
		p.poolMu.Unlock()
	}()
	return p.runInPoolLocked(ctx, fn)
}

// withPriorityClient 供标记已读/红旗等高优先级轻量写操作使用：
// - 连接池空闲时直接复用已有长连接（零额外连接开销）；
// - 若连接池正被长达十余秒的后台同步占用，则通过独立串行短连接立即提交远端，彻底避免等锁耗尽超时。
func (p *IMAPProvider) withPriorityClient(ctx context.Context, fn func(c *imapclient.Client) error) error {
	if p.isClosed() {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.poolMu.TryLock() {
		defer func() {
			if p.isClosed() {
				p.resetConnLocked()
			}
			p.poolMu.Unlock()
		}()
		return p.runInPoolLocked(ctx, fn)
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
	if p.poolMu.TryLock() {
		defer func() {
			if p.isClosed() {
				p.resetConnLocked()
			}
			p.poolMu.Unlock()
		}()
		return p.runInPoolLocked(ctx, fn)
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
		_ = c.Close()
		return context.Canceled
	}
	defer func() {
		p.clearQuickConn(dc)
		_ = c.Close()
	}()

	applyConnDeadline(opCtx, dc, 20*time.Second)
	stopAbort := context.AfterFunc(opCtx, func() {
		if dc != nil {
			_ = dc.SetDeadline(time.Unix(1, 0))
			_ = dc.Close()
		}
	})
	err = fn(c)
	stopAbort()
	if dc != nil && !p.isClosed() {
		_ = dc.SetDeadline(time.Time{})
	}
	return err
}

func (p *IMAPProvider) runInPoolLocked(ctx context.Context, fn func(c *imapclient.Client) error) error {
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
			_ = c.Close()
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
		err := fn(c)
		stopAbort()
		if conn != nil && !p.isClosed() {
			_ = conn.SetDeadline(time.Time{})
		}
		return err
	}

	c, reused, err := ensure()
	if err != nil {
		return err
	}
	if err := runWithDeadline(c); err != nil {
		p.resetConnLocked()
		if reused && opCtx.Err() == nil && !p.isClosed() {
			c2, dc2, derr := p.dialFresh(opCtx)
			if derr != nil {
				return err
			}
			if !p.registerActiveConn(dc2) {
				_ = c2.Close()
				return context.Canceled
			}
			p.pooledClient = c2
			p.pooledConn = dc2
			p.pooledLastUsed = time.Now()
			if err2 := runWithDeadline(c2); err2 != nil {
				p.resetConnLocked()
				return err2
			}
			p.pooledLastUsed = time.Now()
			return nil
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

func (p *IMAPProvider) listFoldersLocked(c *imapclient.Client, forceRefresh bool, allowStale bool) ([]Folder, error) {
	if !forceRefresh && len(p.cachedFolders) > 0 && (allowStale || time.Since(p.foldersAt) < imapFolderCacheTTL) {
		out := make([]Folder, len(p.cachedFolders))
		copy(out, p.cachedFolders)
		return out, nil
	}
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
		if slices.Contains(mb.Attrs, imap.MailboxAttrNoSelect) {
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
	p.cachedFolders = folders
	p.foldersAt = time.Now()
	out := make([]Folder, len(folders))
	copy(out, folders)
	return out, nil
}

func (p *IMAPProvider) Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error) {
	var result *SyncResult
	err := p.withPooledClient(ctx, func(c *imapclient.Client) error {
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
			UID:          true,
			Flags:        true,
			Envelope:     true,
			InternalDate: true,
			RFC822Size:   true,
			BodySection:  []*imap.FetchItemBodySection{bodySection},
		}
		folderRole := roleForIMAPMailbox(targetBox, folders)

		var (
			messages  []Message
			oldestSeq uint32
			hasMore   bool
		)

		if q != "" {
			// 两阶段流式快搜：
			// 1. 先查邮件头索引（Subject/From/To/Cc），命中的最新批次立即流式 Fetch 并通过 OnBatch 上屏；
			// 2. 若未达到上限再做一次全文补齐（TEXT，失败时回退 BODY），已拉过的序号直接去重跳过，零结果绝不重复扫描。
			if sel.NumMessages > 0 {
				fetchedSeqs := make(map[uint32]bool)
				fetchSearchSeqs := func(nums []uint32, remain int) error {
					if len(nums) == 0 || remain <= 0 {
						return nil
					}
					filtered := make([]uint32, 0, len(nums))
					for _, n := range nums {
						if !fetchedSeqs[n] {
							filtered = append(filtered, n)
						}
					}
					if len(filtered) == 0 {
						return nil
					}
					sort.Slice(filtered, func(i, j int) bool { return filtered[i] < filtered[j] })
					if len(filtered) > remain {
						filtered = filtered[len(filtered)-remain:]
					}
					// 从最新到最旧按每批 10 封拉取，首批命中瞬间推给 UI 渲染
					const searchBatchSize = 10
					for end := len(filtered); end > 0; end -= searchBatchSize {
						if err := ctx.Err(); err != nil {
							return err
						}
						start := max(0, end-searchBatchSize)
						chunk := filtered[start:end]
						var seqSet imap.SeqSet
						seqSet.AddNum(chunk...)
						applyConnDeadline(ctx, p.pooledConn, 15*time.Second)
						fetched, ferr := c.Fetch(seqSet, fetchOpts).Collect()
						if ferr != nil {
							return fmt.Errorf("拉取邮件内容失败: %w", ferr)
						}
						for _, n := range chunk {
							fetchedSeqs[n] = true
						}
						batchMsgs := make([]Message, 0, len(fetched))
						for _, item := range fetched {
							batchMsgs = append(batchMsgs, p.convertIMAPMessage(item, bodySection, partialLimit, targetBox, folderRole))
						}
						sort.SliceStable(batchMsgs, func(i, j int) bool {
							return batchMsgs[i].Date.After(batchMsgs[j].Date)
						})
						messages = append(messages, batchMsgs...)
						if opts.OnBatch != nil && len(batchMsgs) > 0 {
							opts.OnBatch(batchMsgs)
						}
					}
					return nil
				}

				applyConnDeadline(ctx, p.pooledConn, 10*time.Second)
				headerNums, headerOK := searchMailboxHeadersLocked(c, q)
				if len(headerNums) > 0 {
					if ferr := fetchSearchSeqs(headerNums, maxResults); ferr != nil {
						return ferr
					}
				}

				// 还有剩余配额时补查全文（正文等），且不重复扫描已成功返回 0 结果的查询
				if len(messages) < maxResults && ctx.Err() == nil {
					applyConnDeadline(ctx, p.pooledConn, 12*time.Second)
					fullNums := searchMailboxFullTextLocked(c, q, headerOK)
					if len(fullNums) > 0 {
						if ferr := fetchSearchSeqs(fullNums, maxResults-len(messages)); ferr != nil {
							return ferr
						}
					}
				}

				sort.SliceStable(messages, func(i, j int) bool {
					return messages[i].Date.After(messages[j].Date)
				})
			}
		} else {
			// 非搜索模式：支持分页游标 BeforeSeq 与从新到旧流式分批拉取
			if opts.BeforeSeq == 1 {
				result = &SyncResult{
					Folders:       folders,
					Messages:      nil,
					SyncedAt:      time.Now(),
					TotalMessages: sel.NumMessages,
					OldestSeq:     1,
					HasMore:       false,
				}
				return nil
			}
			if sel.NumMessages > 0 {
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
				curEnd := end
				batchIdx := 0
				for curEnd >= start {
					if err := ctx.Err(); err != nil {
						return err
					}
					batchSize := nextBatchSize
					if batchIdx == 0 {
						batchSize = firstBatchSize
					}
					batchIdx++
					curStart := start
					if curEnd-start >= batchSize {
						curStart = curEnd - batchSize + 1
					}
					var batchSet imap.SeqSet
					batchSet.AddRange(curStart, curEnd)

					// 每批单独续期连接超时，避免大批量同步被单次默认超时误杀
					applyConnDeadline(ctx, p.pooledConn, 20*time.Second)
					fetched, err := c.Fetch(batchSet, fetchOpts).Collect()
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
					if opts.OnBatch != nil && len(batchMsgs) > 0 {
						opts.OnBatch(batchMsgs)
					}

					if curStart <= start {
						break
					}
					curEnd = curStart - 1
				}
				sort.SliceStable(messages, func(i, j int) bool {
					return messages[i].Date.After(messages[j].Date)
				})
				oldestSeq = start
				hasMore = start > 1
			}
		}

		result = &SyncResult{
			Folders:       folders,
			Messages:      messages,
			SyncedAt:      time.Now(),
			TotalMessages: sel.NumMessages,
			OldestSeq:     oldestSeq,
			HasMore:       hasMore,
		}
		return nil
	})
	return result, err
}

// searchMailboxHeadersLocked 优先查询邮件头索引（Subject/From/To/Cc），在主流 IMAP 服务器上可毫秒级返回。
// 第二个返回值表示嵌套 OR 头部查询是否已被服务器接受执行。
func searchMailboxHeadersLocked(c *imapclient.Client, q string) ([]uint32, bool) {
	headerOr := &imap.SearchCriteria{
		Or: [][2]imap.SearchCriteria{{
			{Or: [][2]imap.SearchCriteria{{
				{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: q}}},
				{Header: []imap.SearchCriteriaHeaderField{{Key: "From", Value: q}}},
			}}},
			{Or: [][2]imap.SearchCriteria{{
				{Header: []imap.SearchCriteriaHeaderField{{Key: "To", Value: q}}},
				{Header: []imap.SearchCriteriaHeaderField{{Key: "Cc", Value: q}}},
			}}},
		}},
	}
	if sr, err := c.Search(headerOr, nil).Wait(); err == nil {
		nums := sr.AllSeqNums()
		sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
		return nums, true
	}
	return nil, false
}

// searchMailboxFullTextLocked 补齐全文（正文/头部）检索：
// - 若服务端支持 TEXT 且成功执行（err == nil），即使返回 0 条也立即结束，绝不对空结果重复全盘扫描；
// - 若 TEXT 报协议错误则回退 BODY；若此前嵌套 OR 头部查询也失败，再按需补查 Subject/From。
func searchMailboxFullTextLocked(c *imapclient.Client, q string, headerOrOK bool) []uint32 {
	if sr, err := c.Search(&imap.SearchCriteria{Text: []string{q}}, nil).Wait(); err == nil {
		nums := sr.AllSeqNums()
		sort.Slice(nums, func(i, j int) bool { return nums[i] < nums[j] })
		return nums
	}

	seen := make(map[uint32]bool)
	var out []uint32
	appendRes := func(crit *imap.SearchCriteria) {
		sr, err := c.Search(crit, nil).Wait()
		if err != nil {
			return
		}
		for _, n := range sr.AllSeqNums() {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	if !headerOrOK {
		appendRes(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: q}}})
		appendRes(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "From", Value: q}}})
		appendRes(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "To", Value: q}}})
		appendRes(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Cc", Value: q}}})
	}
	appendRes(&imap.SearchCriteria{Body: []string{q}})
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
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
	uidStr := strconv.FormatUint(uint64(buf.UID), 10)
	fromName, fromEmail := p.account.Email, p.account.Email
	subject := "（无主题）"
	var toList, ccList []string
	var msgID string
	dt := buf.InternalDate

	if env := buf.Envelope; env != nil {
		if s := DecodeHeader(env.Subject); s != "" {
			subject = s
		}
		if len(env.From) > 0 {
			a := env.From[0]
			fromEmail = a.Addr()
			fromName = DecodeHeader(a.Name)
			if fromName == "" {
				fromName = fromEmail
			}
		}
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
		if !env.Date.IsZero() {
			dt = env.Date
		}
	}
	if dt.IsZero() {
		dt = time.Now()
	}

	var parsed ParsedBody
	raw := buf.FindBodySection(sec)
	if len(raw) > 0 {
		parsed = ParseMIMEBody(raw)
	}
	if partialLimit <= 0 {
		partialLimit = imapSyncPartialBodyBytes
	}
	bodyTruncated := int64(len(raw)) >= partialLimit || (buf.RFC822Size > 0 && int64(len(raw)) < buf.RFC822Size)
	bodyFullLoaded := !bodyTruncated && len(raw) > 0

	unread := !slices.Contains(buf.Flags, imap.FlagSeen)
	starred := slices.Contains(buf.Flags, imap.FlagFlagged) || role == RoleStarred

	acct := p.accountConfig()
	msg := Message{
		ID:              acct.ID + ":" + box + ":" + uidStr,
		RemoteID:        box + "\x00" + uidStr,
		ThreadID:        msgID,
		MessageID:       msgID,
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
	return msg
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

// expungeUIDLocked 优先使用 UIDPLUS / IMAP4rev2 的 UID EXPUNGE 精准清除指定 UID，
// 若服务器不支持或返回错误则自动回退到标准 EXPUNGE，确保删除干净生效。
func (p *IMAPProvider) expungeUIDLocked(c *imapclient.Client, uidSet imap.UIDSet) error {
	caps := c.Caps()
	if caps != nil && (caps.Has(imap.CapIMAP4rev2) || caps.Has(imap.CapUIDPlus)) {
		if err := c.UIDExpunge(uidSet).Close(); err == nil {
			return nil
		}
	}
	return c.Expunge().Close()
}

// moveUIDLocked 将指定 UID 移动到目标文件夹：
// 优先在服务器声明支持 MOVE / IMAP4rev2 时调用 UID MOVE；
// 若不支持或 MOVE 失败，自动回退为标准 UID COPY + STORE(\Deleted) + EXPUNGE，确保 100% 在云端真正迁出。
func (p *IMAPProvider) moveUIDLocked(c *imapclient.Client, uidSet imap.UIDSet, destBox string) error {
	caps := c.Caps()
	if caps != nil && (caps.Has(imap.CapIMAP4rev2) || caps.Has(imap.CapMove)) {
		if _, err := c.Move(uidSet, destBox).Wait(); err == nil {
			return nil
		}
	}
	if _, err := c.Copy(uidSet, destBox).Wait(); err != nil {
		return fmt.Errorf("复制邮件到 %s 失败: %w", destBox, err)
	}
	if err := c.Store(uidSet, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagDeleted},
	}, nil).Close(); err != nil {
		return fmt.Errorf("标记源邮件删除失败: %w", err)
	}
	if err := p.expungeUIDLocked(c, uidSet); err != nil {
		return fmt.Errorf("清除源目录邮件失败: %w", err)
	}
	return nil
}

// resolveRoleBoxLocked 查找指定角色（如 RoleTrash / RoleArchive）对应的真实云端文件夹名称；
// 若当前缓存中未命中则强制拉取最新云端文件夹列表再匹配，并对常见服务商命名做兜底。
func (p *IMAPProvider) resolveRoleBoxLocked(c *imapclient.Client, role FolderRole) (string, []Folder) {
	find := func(folders []Folder) string {
		for _, f := range folders {
			if f.Role == role {
				return f.ID
			}
		}
		var candidates []string
		switch role {
		case RoleTrash:
			switch p.account.Provider {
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

	folders, err := p.listFoldersLocked(c, false, false)
	if err == nil {
		if box := find(folders); box != "" {
			return box, folders
		}
	}
	// 未命中时强制刷新一次云端列表（避免首次操作或云端新建文件夹导致缓存滞后）
	if fresh, ferr := p.listFoldersLocked(c, true, false); ferr == nil {
		return find(fresh), fresh
	}
	return "", folders
}

func (p *IMAPProvider) storeFlag(ctx context.Context, remoteID string, flag imap.Flag, add bool) error {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	return p.withPriorityClient(ctx, func(c *imapclient.Client) error {
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		op := imap.StoreFlagsDel
		if add {
			op = imap.StoreFlagsAdd
		}
		return c.Store(uidSet, &imap.StoreFlags{
			Op:     op,
			Silent: true,
			Flags:  []imap.Flag{flag},
		}, nil).Close()
	})
}

func (p *IMAPProvider) SetRead(ctx context.Context, remoteID string, read bool) error {
	return p.storeFlag(ctx, remoteID, imap.FlagSeen, read)
}

func (p *IMAPProvider) SetStarred(ctx context.Context, remoteID string, starred bool) error {
	return p.storeFlag(ctx, remoteID, imap.FlagFlagged, starred)
}

func (p *IMAPProvider) Archive(ctx context.Context, remoteID string) error {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	return p.withPooledClient(ctx, func(c *imapclient.Client) error {
		var archiveBox string
		if p.account.Provider != ProviderGmail {
			archiveBox, _ = p.resolveRoleBoxLocked(c, RoleArchive)
		}
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		// Gmail 归档语义：从当前标签（如 INBOX）删除并 Expunge，邮件自动保留在 [Gmail]/All Mail 中。
		if p.account.Provider == ProviderGmail {
			if strings.EqualFold(box, "INBOX") || roleForIMAPName(box) != RoleArchive {
				if err := c.Store(uidSet, &imap.StoreFlags{
					Op:     imap.StoreFlagsAdd,
					Silent: true,
					Flags:  []imap.Flag{imap.FlagDeleted},
				}, nil).Close(); err != nil {
					return err
				}
				return p.expungeUIDLocked(c, uidSet)
			}
			return nil
		}
		// 非 Gmail（iCloud / QQ / 163 / 自定义 IMAP）：若有独立归档目录则移入归档，否则标为已读以免丢信。
		if archiveBox != "" && !strings.EqualFold(archiveBox, box) {
			return p.moveUIDLocked(c, uidSet, archiveBox)
		}
		return c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagSeen},
		}, nil).Close()
	})
}

func (p *IMAPProvider) Unarchive(ctx context.Context, remoteID string) error {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	if strings.EqualFold(box, "INBOX") {
		return nil
	}
	return p.withPooledClient(ctx, func(c *imapclient.Client) error {
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		return p.moveUIDLocked(c, uidSet, "INBOX")
	})
}

func (p *IMAPProvider) Trash(ctx context.Context, remoteID string) error {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	return p.withPooledClient(ctx, func(c *imapclient.Client) error {
		trashBox, folders := p.resolveRoleBoxLocked(c, RoleTrash)
		inTrash := (trashBox != "" && strings.EqualFold(box, trashBox)) || roleForIMAPMailbox(box, folders) == RoleTrash

		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)

		// 若邮件已在废纸篓中再次删除，直接标记 \Deleted 并 Expunge 在云端彻底清除。
		if inTrash {
			if err := c.Store(uidSet, &imap.StoreFlags{
				Op:     imap.StoreFlagsAdd,
				Silent: true,
				Flags:  []imap.Flag{imap.FlagDeleted},
			}, nil).Close(); err != nil {
				return err
			}
			return p.expungeUIDLocked(c, uidSet)
		}

		// 找到真实云端废纸篓名称时，优先 UID MOVE（不支持或失败则自动回退 UID COPY + STORE(\Deleted) + EXPUNGE）。
		if trashBox != "" {
			return p.moveUIDLocked(c, uidSet, trashBox)
		}

		// 极少数无废纸篓目录的自建服务器：直接标记删除并清除。
		if err := c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close(); err != nil {
			return err
		}
		return p.expungeUIDLocked(c, uidSet)
	})
}

// PermanentDelete 直接在云端对邮件标记 \Deleted 并执行 EXPUNGE，立即永久删除以释放邮箱服务器配额。
func (p *IMAPProvider) PermanentDelete(ctx context.Context, remoteID string) error {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	return p.withPooledClient(ctx, func(c *imapclient.Client) error {
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		if err := c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close(); err != nil {
			return err
		}
		return p.expungeUIDLocked(c, uidSet)
	})
}

// MarkSpam 将邮件标为垃圾邮件：自动定位云端垃圾箱（Spam/Junk/垃圾邮件）并移动，同时标为已读。
func (p *IMAPProvider) MarkSpam(ctx context.Context, remoteID string) (string, error) {
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return "", err
	}
	var targetBox string
	err = p.withPooledClient(ctx, func(c *imapclient.Client) error {
		spamBox, _ := p.resolveRoleBoxLocked(c, RoleSpam)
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
	err = p.withPooledClient(ctx, func(c *imapclient.Client) error {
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
		if p.account.Provider == ProviderGmail {
			if strings.EqualFold(box, "INBOX") || roleForIMAPName(box) != RoleArchive {
				if err := c.Store(uidSet, &imap.StoreFlags{
					Op:     imap.StoreFlagsAdd,
					Silent: true,
					Flags:  []imap.Flag{imap.FlagDeleted},
				}, nil).Close(); err != nil {
					return err
				}
				return p.expungeUIDLocked(c, uidSet)
			}
			return nil
		}
		if archiveBox, _ := p.resolveRoleBoxLocked(c, RoleArchive); archiveBox != "" && !strings.EqualFold(archiveBox, box) {
			targetBox = archiveBox
			return p.moveUIDLocked(c, uidSet, archiveBox)
		}
		return nil
	})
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
	box, uid, err := splitRemoteID(remoteID)
	if err != nil {
		return err
	}
	return p.withPooledClient(ctx, func(c *imapclient.Client) error {
		trashBox, folders := p.resolveRoleBoxLocked(c, RoleTrash)
		inTrash := (trashBox != "" && strings.EqualFold(box, trashBox)) || roleForIMAPMailbox(box, folders) == RoleTrash
		if _, err := c.Select(box, nil).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		if inTrash && !strings.EqualFold(box, "INBOX") {
			return p.moveUIDLocked(c, uidSet, "INBOX")
		}
		return c.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsDel,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close()
	})
}

func (p *IMAPProvider) Send(ctx context.Context, req SendRequest) (*Message, error) {
	acct := p.accountConfig()
	rawMsg := BuildRFC2822Message(acct.DisplayName, acct.Email, req)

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

	user := strings.TrimSpace(acct.Username)
	if user == "" {
		user = acct.Email
	}
	auth := smtp.PlainAuth("", user, p.cleanPassword(), acct.SMTPHost)
	tlsCfg := &tls.Config{ServerName: acct.SMTPHost, MinVersion: tls.VersionTLS12}

	var client *smtp.Client
	var err error
	if strings.EqualFold(acct.SMTPTLS, "starttls") || acct.SMTPPort == 587 {
		conn, derr := dialTCPWithProxy(ctx, acct.SMTPHost, acct.SMTPPort)
		if derr != nil {
			return nil, fmt.Errorf("连接 SMTP %s:%d 失败: %w", acct.SMTPHost, acct.SMTPPort, derr)
		}
		client, err = smtp.NewClient(conn, acct.SMTPHost)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		if err = client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("SMTP STARTTLS 握手失败: %w", err)
		}
	} else {
		conn, derr := dialTLSWithProxy(ctx, acct.SMTPHost, acct.SMTPPort, tlsCfg)
		if derr != nil {
			return nil, fmt.Errorf("连接 SMTPS %s:%d 失败: %w", acct.SMTPHost, acct.SMTPPort, derr)
		}
		client, err = smtp.NewClient(conn, acct.SMTPHost)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	defer client.Close()

	if err = client.Auth(auth); err != nil {
		return nil, fmt.Errorf("SMTP 认证失败（请检查应用专用密码/授权码）: %w", err)
	}
	if err = client.Mail(acct.Email); err != nil {
		return nil, err
	}
	for _, rcpt := range recipients {
		if err = client.Rcpt(rcpt); err != nil {
			return nil, err
		}
	}
	w, err := client.Data()
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(rawMsg); err != nil {
		_ = w.Close()
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	_ = client.Quit()

	remoteID := fmt.Sprintf("Sent\x00smtp-%d", time.Now().UnixNano())
	msg := &Message{
		ID:              acct.ID + ":" + remoteID,
		RemoteID:        remoteID,
		AccountID:       acct.ID,
		AccountLabel:    acct.Label,
		AccountColorHex: acct.ColorHex,
		Provider:        acct.Provider,
		FromName:        "我 → " + strings.Join(req.To, ", "),
		FromEmail:       acct.Email,
		To:              req.To,
		Cc:              req.Cc,
		Subject:         req.Subject,
		Snippet:         BuildSnippet("", req.BodyText, ""),
		BodyText:        req.BodyText,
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
	remoteID := fmt.Sprintf("Drafts\x00draft-%d", time.Now().UnixNano())
	msg := &Message{
		ID:              acct.ID + ":" + remoteID,
		RemoteID:        remoteID,
		AccountID:       acct.ID,
		AccountLabel:    acct.Label,
		AccountColorHex: acct.ColorHex,
		Provider:        acct.Provider,
		FromName:        "草稿 · " + strings.Join(req.To, ", "),
		FromEmail:       acct.Email,
		To:              req.To,
		Cc:              req.Cc,
		Subject:         "[草稿] " + req.Subject,
		Snippet:         BuildSnippet("", req.BodyText, ""),
		BodyText:        req.BodyText,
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
		items, err := c.Fetch(uidSet, &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
		if err != nil || len(items) == 0 {
			return fmt.Errorf("拉取完整邮件正文失败: %w", err)
		}
		raw := items[0].FindBodySection(sec)
		if len(raw) == 0 {
			return errors.New("邮件正文为空")
		}
		parsed = ParseMIMEBody(raw)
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
	err = p.withPooledClient(ctx, func(c *imapclient.Client) error {
		if _, err := c.Select(box, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			return err
		}
		var uidSet imap.UIDSet
		uidSet.AddNum(uid)
		sec := &imap.FetchItemBodySection{Peek: true}
		items, err := c.Fetch(uidSet, &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
		if err != nil || len(items) == 0 {
			return fmt.Errorf("拉取附件所在邮件失败: %w", err)
		}
		raw := items[0].FindBodySection(sec)
		if len(raw) == 0 {
			return errors.New("邮件正文为空")
		}
		data, ok := extractMIMEAttachment(raw, attachmentID)
		if !ok {
			log.Printf("[imap] 未找到附件 %s", attachmentID)
			return errors.New("未找到对应附件数据")
		}
		out = data
		return nil
	})
	return out, err
}

func extractMIMEAttachment(raw []byte, targetID string) ([]byte, bool) {
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return nil, false
	}
	if entity == nil {
		return nil, false
	}
	return findAttachmentPart(entity, targetID, 0)
}

func findAttachmentPart(e *message.Entity, targetID string, partIdx int) ([]byte, bool) {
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
				if data, ok := findAttachmentPart(p, targetID, partIdx*100+idx); ok {
					return data, true
				}
			}
		}
		return nil, false
	}
	if fmt.Sprintf("part-%d", partIdx) == targetID {
		data, err := io.ReadAll(io.LimitReader(e.Body, 25<<20))
		return data, err == nil
	}
	return nil, false
}
