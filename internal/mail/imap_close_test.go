package mail

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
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
