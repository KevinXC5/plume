package mail

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

type stubDeadlineCloser struct {
	closed      atomic.Bool
	deadlineSet atomic.Bool
	closeCh     chan struct{}
}

func newStubDeadlineCloser() *stubDeadlineCloser {
	return &stubDeadlineCloser{closeCh: make(chan struct{})}
}

func (s *stubDeadlineCloser) SetDeadline(time.Time) error {
	s.deadlineSet.Store(true)
	return nil
}

func (s *stubDeadlineCloser) Close() error {
	if s.closed.CompareAndSwap(false, true) {
		close(s.closeCh)
	}
	return nil
}

// TestIMAPProviderCloseNonBlockingWhilePoolLocked 验证后台同步持有 poolMu 卡在慢网络读写时，
// 调用 Close() 永不阻塞等待锁，并会立刻取消在途上下文且关闭活跃底层连接。
func TestIMAPProviderCloseNonBlockingWhilePoolLocked(t *testing.T) {
	p := NewIMAPProvider(AccountConfig{
		ID:       "acct-slow",
		Provider: ProviderGmail,
		Email:    "slow@example.com",
	}, AccountSecrets{Password: "test-secret"})

	stubConn := newStubDeadlineCloser()
	opCtx, opCancel := context.WithCancel(context.Background())
	defer opCancel()

	// 模拟后台同步正长期持有 poolMu 且阻塞在网络读包上
	p.poolMu.Lock()
	p.pooledConn = stubConn
	p.closeMu.Lock()
	p.activeCancel = opCancel
	p.activeConn = stubConn
	p.closeMu.Unlock()

	closeDone := make(chan struct{})
	start := time.Now()
	go func() {
		p.Close()
		close(closeDone)
	}()

	select {
	case <-closeDone:
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Fatalf("IMAPProvider.Close() 耗时过长 (%v)，疑似阻塞等待 poolMu", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		p.poolMu.Unlock()
		t.Fatal("IMAPProvider.Close() 在 poolMu 被占用时发生阻塞卡死")
	}

	// 验证在途上下文与活跃连接已被立即打断
	select {
	case <-opCtx.Done():
	case <-time.After(200 * time.Millisecond):
		p.poolMu.Unlock()
		t.Fatal("IMAPProvider.Close() 未立即取消在途上下文")
	}
	if !stubConn.closed.Load() || !stubConn.deadlineSet.Load() {
		p.poolMu.Unlock()
		t.Fatalf("IMAPProvider.Close() 未立即设置超时并关闭活跃底层连接: closed=%v deadlineSet=%v",
			stubConn.closed.Load(), stubConn.deadlineSet.Load())
	}

	p.poolMu.Unlock()

	// 已关闭的 Provider 应直接拒绝后续请求并返回 context.Canceled
	if err := p.withPooledClient(context.Background(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("关闭后的 withPooledClient 返回 %v，期望 context.Canceled", err)
	}
}

// TestCollectFetchSafeReturnsImmediatelyOnMidLiteralCancel 验证读取邮件正文 literal 途中
// 被主动取消并关闭底层连接时，collectFetchSafe 毫秒级返回 context.Canceled，绝不触发 go-imap/v2 discard 死锁。
func TestCollectFetchSafeReturnsImmediatelyOnMidLiteralCancel(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()

	// 模拟 IMAP 服务端：发出 greeting 后接收 FETCH 命令，写出一半 4096 字节正文 literal 后暂停阻塞
	literalHalfSent := make(chan struct{})
	go func() {
		_, _ = serverConn.Write([]byte("* OK [CAPABILITY IMAP4rev1] ready\r\n"))
		br := bufio.NewReader(serverConn)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			// 仅发送声明 4096 字节但只传前 12 字节的正文 literal，模拟大邮件传输途中用户点击「停止同步」
			if strings.Contains(strings.ToUpper(line), "FETCH") {
				_, _ = serverConn.Write([]byte("* 1 FETCH (UID 101 BODY[] {4096}\r\nHello World!"))
				close(literalHalfSent)
				break
			}
		}
		// 保持连接打开直到客户端主动强关
		buf := make([]byte, 64)
		for {
			if _, rerr := serverConn.Read(buf); rerr != nil {
				return
			}
		}
	}()

	c := imapclient.New(clientConn, nil)
	if err := c.WaitGreeting(); err != nil {
		t.Fatalf("WaitGreeting failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopAbort := context.AfterFunc(ctx, func() {
		_ = clientConn.SetDeadline(time.Unix(1, 0))
		_ = clientConn.Close()
	})
	defer stopAbort()

	var seqSet imap.SeqSet
	seqSet.AddNum(1)
	sec := &imap.FetchItemBodySection{Peek: true}

	doneCh := make(chan error, 1)
	go func() {
		_, ferr := collectFetchSafe(ctx, c.Fetch(seqSet, &imap.FetchOptions{
			UID:         true,
			BodySection: []*imap.FetchItemBodySection{sec},
		}))
		doneCh <- ferr
	}()

	select {
	case <-literalHalfSent:
	case <-time.After(2 * time.Second):
		t.Fatal("等待模拟服务端发送半截 literal 超时")
	}

	// 稍微等待客户端进入 literal Read 阻塞态，然后立即取消
	time.Sleep(30 * time.Millisecond)
	cancelStart := time.Now()
	cancel()

	select {
	case err := <-doneCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消后应返回 context.Canceled，实际=%v", err)
		}
		if elapsed := time.Since(cancelStart); elapsed > 500*time.Millisecond {
			t.Fatalf("collectFetchSafe 响应取消耗时过长: %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("读取正文 literal 途中取消发生永久死锁（go-imap/v2 discard 死锁未规避）")
	}
}
