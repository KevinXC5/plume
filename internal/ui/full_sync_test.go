package ui

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

type fullSyncMockProvider struct {
	snoozeAndDraftMockProvider
	syncFn func(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error)
}

func (p *fullSyncMockProvider) Sync(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
	if p.syncFn != nil {
		return p.syncFn(ctx, opts)
	}
	return &mail.SyncResult{}, nil
}

// TestSyncAllCurrentFolderAsyncDispatchNotMisreportedAsCanceled 回归验证：
// 真实窗口中 m.dispatch 异步投递 UI 回调时，后台协程退出触发的 defer cancel()
// 会早于回调执行将 ctx.Err() 置为 context.Canceled；全量同步正常完成时不应误报“已停止同步”。
func TestSyncAllCurrentFolderAsyncDispatchNotMisreportedAsCanceled(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-full-sync",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮箱",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	if err := eng.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Total: 3},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders failed: %v", err)
	}

	var (
		syncCtxCh = make(chan context.Context, 4)
		now       = time.Now()
	)
	prov := &fullSyncMockProvider{
		syncFn: func(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
			syncCtxCh <- ctx
			msgs := make([]mail.Message, 0, 3)
			for i := 1; i <= 3; i++ {
				msgs = append(msgs, mail.Message{
					ID:         fmt.Sprintf("%s:INBOX:%d", acct.ID, i),
					RemoteID:   fmt.Sprintf("INBOX\x00%d", i),
					AccountID:  acct.ID,
					Provider:   mail.ProviderIMAP,
					Subject:    fmt.Sprintf("测试邮件 %d", i),
					Date:       now.Add(-time.Duration(i) * time.Minute),
					FolderRole: mail.RoleInbox,
					FolderIDs:  []string{"INBOX"},
				})
			}
			return &mail.SyncResult{
				Messages:      msgs,
				TotalMessages: 3,
				OldestSeq:     1,
				HasMore:       false,
				SyncedAt:      now,
			}, nil
		},
	}
	eng.SetProviderForTest(acct, prov)

	m := NewMailModel(eng, false)
	m.activeScope.Set(ScopeAccountFolder)
	m.activeAccountID.Set(acct.ID)
	m.activeFolderID.Set("INBOX")
	m.activeFolderTxt.Set("收件箱")

	// 模拟真实窗口的异步事件队列：只入队不立即执行，让后台协程先退出触发 defer cancel()
	uiQueue := make(chan func(), 64)
	m.dispatchFn = func(fn func()) {
		uiQueue <- fn
	}

	m.SyncAllCurrentFolder()

	var syncCtx context.Context
	select {
	case syncCtx = <-syncCtxCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待全量同步调用 Provider.Sync 超时")
	}

	// 等后台协程真正退出并执行完 defer cancel()，确保 ctx.Err() 此时已变成 context.Canceled
	select {
	case <-syncCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("等待后台全量同步协程退出超时")
	}
	if syncCtx.Err() != context.Canceled {
		t.Fatalf("期望后台协程退出后 ctx.Err() 为 context.Canceled，实际=%v", syncCtx.Err())
	}

	// 依次执行异步队列中积压的 UI 回调，直到全量同步状态复位
	deadline := time.After(3 * time.Second)
	for m.fullSyncActive.Peek() {
		select {
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatal("等待 UI 队列消费全量同步结束回调超时")
		}
	}

	ev := m.toastSig.Peek()
	if ev.toast == nil {
		t.Fatal("全量同步完成后应弹出成功通知，实际为 nil")
	}
	wantTitle := "已同步「收件箱」全部 3 封邮件"
	if ev.toast.Title != wantTitle {
		t.Fatalf("通知文案错误：got=%q, want=%q", ev.toast.Title, wantTitle)
	}
	if got := m.listToolbarConfirmID.Peek(); got != "sync-all" {
		t.Fatalf("工具栏确认态错误：got=%q, want %q", got, "sync-all")
	}
}

// TestSyncAllCurrentFolderEmptyAndManualCancel 验证空目录完成提示与主动取消时的停止提示均不受异步派发影响。
func TestSyncAllCurrentFolderEmptyAndManualCancel(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-full-sync-cases",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "测试邮箱",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	if err := eng.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders failed: %v", err)
	}

	var mode string
	started := make(chan struct{}, 2)
	doneCtxCh := make(chan context.Context, 4)
	prov := &fullSyncMockProvider{
		syncFn: func(ctx context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
			doneCtxCh <- ctx
			if mode == "cancel" {
				started <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return &mail.SyncResult{
				TotalMessages: 0,
				OldestSeq:     0,
				HasMore:       false,
				SyncedAt:      time.Now(),
			}, nil
		},
	}
	eng.SetProviderForTest(acct, prov)

	m := NewMailModel(eng, false)
	m.activeScope.Set(ScopeAccountFolder)
	m.activeAccountID.Set(acct.ID)
	m.activeFolderID.Set("INBOX")
	m.activeFolderTxt.Set("收件箱")

	uiQueue := make(chan func(), 64)
	m.dispatchFn = func(fn func()) {
		uiQueue <- fn
	}

	drainUntilIdle := func() {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for m.fullSyncActive.Peek() {
			select {
			case fn := <-uiQueue:
				fn()
			case <-deadline:
				t.Fatal("等待全量同步结束回调超时")
			}
		}
	}

	// 场景 1：空目录正常同步完成
	mode = "empty"
	m.SyncAllCurrentFolder()
	select {
	case c := <-doneCtxCh:
		<-c.Done()
	case <-time.After(3 * time.Second):
		t.Fatal("等待空目录同步协程退出超时")
	}
	drainUntilIdle()
	if got, want := m.toastSig.Peek().toast.Title, "「收件箱」暂无邮件"; got != want {
		t.Fatalf("空目录提示错误：got=%q, want=%q", got, want)
	}

	// 场景 2：用户主动点击停止
	mode = "cancel"
	m.SyncAllCurrentFolder()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("等待取消测试进入 Sync 超时")
	}
	m.CancelFullFolderSync()
	select {
	case c := <-doneCtxCh:
		<-c.Done()
	case <-time.After(3 * time.Second):
		t.Fatal("等待取消后同步协程退出超时")
	}
	drainUntilIdle()
	if got, want := m.toastSig.Peek().toast.Title, "已停止同步「收件箱」"; got != want {
		t.Fatalf("主动取消提示错误：got=%q, want=%q", got, want)
	}
}

// TestLoadMoreFooterShowsLoadedProgress 验证目录未拉到底时，列表底部按钮清晰展示「已加载 X / Y 封」且零信号违规。
func TestLoadMoreFooterShowsLoadedProgress(t *testing.T) {
	m := NewMailModel(nil, false)
	m.isDemoMode.Set(false)
	m.accounts.Set([]mail.AccountConfig{
		{ID: "acct-p", Email: "p@example.com", Label: "中移", Provider: mail.ProviderIMAP},
	})
	m.foldersByAcct.Set(map[string][]mail.Folder{
		"acct-p": {
			{ID: "INBOX", AccountID: "acct-p", Name: "收件箱", Role: mail.RoleInbox, Total: 1723},
		},
	})
	m.messages.Set([]mail.Message{
		{ID: "m1", AccountID: "acct-p", Provider: mail.ProviderIMAP, Subject: "测试邮件", FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"}, Date: time.Now()},
	})
	m.SelectAccountFolder("acct-p", "INBOX", "收件箱", mail.RoleInbox)
	m.folderHasMore.Set(true)
	m.folderLoadingMore.Set(false)
	m.folderLoadedCount.Set(785)
	m.folderTotalCount.Set(1723)

	tt := myui.NewTester(BuildAppView(m), 1360, 820)
	tt.SetScale(2)
	tt.Advance(200 * time.Millisecond)

	if !tt.HasText("加载更早邮件 · 已加载 785 / 1723 封") {
		t.Fatal("目录未拉到底时底部按钮应显示「加载更早邮件 · 已加载 785 / 1723 封」")
	}
	assertZeroSignalViolations(t, tt)
}

func startFakePagingIMAPServer(t *testing.T, total int, baseUID uint32) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听测试 IMAP 端口失败: %v", err)
	}
	parseRange := func(expr string, byUID bool) []int {
		var seqs []int
		for _, seg := range strings.Split(expr, ",") {
			if strings.Contains(seg, ":") {
				ab := strings.SplitN(seg, ":", 2)
				lo, _ := strconv.Atoi(ab[0])
				hi := total
				if byUID {
					hi = int(baseUID) + total - 1
				}
				if ab[1] != "*" {
					hi, _ = strconv.Atoi(ab[1])
				}
				if lo > hi {
					lo, hi = hi, lo
				}
				for seq := 1; seq <= total; seq++ {
					val := seq
					if byUID {
						val = int(baseUID) + seq - 1
					}
					if val >= lo && val <= hi {
						seqs = append(seqs, seq)
					}
				}
			} else {
				v, _ := strconv.Atoi(seg)
				for seq := 1; seq <= total; seq++ {
					val := seq
					if byUID {
						val = int(baseUID) + seq - 1
					}
					if val == v {
						seqs = append(seqs, seq)
					}
				}
			}
		}
		return seqs
	}

	writeFetchResp := func(w *bufio.Writer, seq int, includeBody bool) {
		uid := baseUID + uint32(seq-1)
		date := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC).AddDate(0, 0, seq)
		rfcDate := date.Format("Mon, 02 Jan 2006 15:04:05 -0700")
		if !includeBody {
			_, _ = fmt.Fprintf(w, "* %d FETCH (UID %d FLAGS (\\Seen))\r\n", seq, uid)
			return
		}
		rawMsg := fmt.Sprintf(
			"From: Sender %d <s%d@example.com>\r\nTo: Me <me@example.com>\r\nSubject: History Mail %d\r\nDate: %s\r\nMessage-ID: <hist-%d@example.com>\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nBody of mail %d\r\n",
			seq, seq, seq, rfcDate, seq, seq,
		)
		_, _ = fmt.Fprintf(w,
			"* %d FETCH (UID %d FLAGS (\\Seen) INTERNALDATE \"%s\" RFC822.SIZE %d ENVELOPE (\"%s\" \"History Mail %d\" ((\"Sender %d\" NIL \"s%d\" \"example.com\")) NIL NIL ((\"Me\" NIL \"me\" \"example.com\")) NIL NIL NIL \"<hist-%d@example.com>\") BODY[] {%d}\r\n%s)\r\n",
			seq, uid, date.Format("02-Jan-2006 15:04:05 -0700"), len(rawMsg), rfcDate, seq, seq, seq, seq, len(rawMsg), rawMsg,
		)
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				_, _ = w.WriteString("* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] Fake Paging IMAP Ready\r\n")
				_ = w.Flush()
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					parts := strings.SplitN(line, " ", 2)
					if len(parts) < 2 {
						continue
					}
					tag, rest := parts[0], parts[1]
					upper := strings.ToUpper(rest)
					switch {
					case strings.HasPrefix(upper, "CAPABILITY"):
						_, _ = fmt.Fprintf(w, "* CAPABILITY IMAP4rev1 AUTH=PLAIN\r\n%s OK CAPABILITY completed\r\n", tag)
					case strings.HasPrefix(upper, "LOGIN "), strings.HasPrefix(upper, "ID "), strings.HasPrefix(upper, "NOOP"):
						_, _ = fmt.Fprintf(w, "%s OK done\r\n", tag)
					case strings.HasPrefix(upper, "LIST "):
						_, _ = fmt.Fprintf(w, "* LIST (\\HasNoChildren) \"/\" \"INBOX\"\r\n%s OK LIST completed\r\n", tag)
					case strings.HasPrefix(upper, "SELECT "), strings.HasPrefix(upper, "EXAMINE "):
						_, _ = fmt.Fprintf(w, "* %d EXISTS\r\n* OK [UIDVALIDITY 1] UIDs valid\r\n* OK [UIDNEXT %d] Predicted next UID\r\n%s OK [READ-WRITE] SELECT completed\r\n", total, int(baseUID)+total, tag)
					case strings.HasPrefix(upper, "UID SEARCH "):
						fields := strings.Fields(rest)
						uidExpr := fields[len(fields)-1]
						seqs := parseRange(uidExpr, true)
						uids := make([]string, 0, len(seqs))
						for _, seq := range seqs {
							uids = append(uids, strconv.Itoa(int(baseUID)+seq-1))
						}
						if len(uids) > 0 {
							_, _ = fmt.Fprintf(w, "* SEARCH %s\r\n%s OK UID SEARCH completed\r\n", strings.Join(uids, " "), tag)
						} else {
							_, _ = fmt.Fprintf(w, "* SEARCH\r\n%s OK UID SEARCH completed\r\n", tag)
						}
					case strings.HasPrefix(upper, "UID FETCH "):
						fields := strings.Fields(rest)
						seqs := parseRange(fields[2], true)
						includeBody := strings.Contains(upper, "BODY") || strings.Contains(upper, "ENVELOPE")
						for _, seq := range seqs {
							writeFetchResp(w, seq, includeBody)
						}
						_, _ = fmt.Fprintf(w, "%s OK UID FETCH completed\r\n", tag)
					case strings.HasPrefix(upper, "FETCH "):
						fields := strings.Fields(rest)
						seqs := parseRange(fields[1], false)
						includeBody := strings.Contains(upper, "BODY") || strings.Contains(upper, "ENVELOPE")
						for _, seq := range seqs {
							writeFetchResp(w, seq, includeBody)
						}
						_, _ = fmt.Fprintf(w, "%s OK FETCH completed\r\n", tag)
					case strings.HasPrefix(upper, "LOGOUT"):
						_, _ = fmt.Fprintf(w, "* BYE\r\n%s OK LOGOUT completed\r\n", tag)
						_ = w.Flush()
						return
					default:
						_, _ = fmt.Fprintf(w, "%s OK done\r\n", tag)
					}
					_ = w.Flush()
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = ln.Close() }
}

// TestLoadMoreAfterRestartOverRealIMAPSkipsCachedTailAndReachesEnd 端到端全链路验证：
// 模拟真实重启场景（SQLite 已有尾部连续缓存 15 封 + 早期搜索残留 3 封，中间 12 封缺失），
// 通过真实 TCP IMAPProvider 执行首屏同步后点击「加载更早邮件」：
// 1. 第 1 次点击直接跳过尾部已缓存段，一步拉回 6 封新邮件（18/30 -> 24/30），不再空转；
// 2. 第 2 次点击拉完剩余 6 封并识别更早 3 封已缓存，直接触底 30/30 并隐藏按钮，全程 0 信号违规。
func TestLoadMoreAfterRestartOverRealIMAPSkipsCachedTailAndReachesEnd(t *testing.T) {
	const (
		totalMsgs = 30
		baseUID   = uint32(50000001)
	)
	port, closeSrv := startFakePagingIMAPServer(t, totalMsgs, baseUID)
	defer closeSrv()

	dataDir := t.TempDir()
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-real-paging",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "中移",
		IMAPHost: "127.0.0.1",
		IMAPPort: port,
		IMAPTLS:  mail.EncryptionNone,
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	// 1. 写入重启前已存在的缓存：早期搜索遗留 1..3 + 尾部连续缓存 16..30（共 18 封，中间 4..15 缺失）
	eng1, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine(1) failed: %v", err)
	}
	if err := eng1.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox, Total: totalMsgs, UIDValidity: 1},
	}); err != nil {
		t.Fatalf("ReplaceAccountFolders failed: %v", err)
	}
	var seed []mail.Message
	for _, seq := range []int{1, 2, 3, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30} {
		uid := baseUID + uint32(seq-1)
		seed = append(seed, mail.Message{
			ID:         fmt.Sprintf("%s:INBOX:%d", acct.ID, uid),
			RemoteID:   fmt.Sprintf("INBOX\x00%d", uid),
			AccountID:  acct.ID,
			Provider:   mail.ProviderIMAP,
			Subject:    fmt.Sprintf("History Mail %d", seq),
			Date:       time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC).AddDate(0, 0, seq),
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		})
	}
	if err := eng1.MailDB().UpsertMessages(seed); err != nil {
		t.Fatalf("UpsertMessages seed failed: %v", err)
	}
	eng1.Close()

	// 2. 重启 Engine（真实走 loadCaches()），挂真实 IMAPProvider 跑首屏同步（limit=10，把 OldestUID 设为第 21 封 50000021）
	eng2, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine(2) failed: %v", err)
	}
	defer eng2.Close()
	eng2.SetProviderForTest(acct, mail.NewIMAPProvider(acct, mail.AccountSecrets{Password: "secret"}))

	if _, err := eng2.SyncAccount(context.Background(), acct.ID, mail.SyncOptions{FolderID: "INBOX", MaxResults: 10}); err != nil {
		t.Fatalf("首屏同步失败: %v", err)
	}

	m := NewMailModel(eng2, false)
	m.syncLimit.Set(6) // 每次「加载更早邮件」拉 6 封
	m.SelectAccountFolder(acct.ID, "INBOX", "收件箱", mail.RoleInbox)
	m.syncCurrentFolderPageState()

	tt := myui.NewTester(BuildAppView(m), 1360, 820)
	tt.SetScale(2)
	tt.Advance(200 * time.Millisecond)

	// 校验初始状态：18 / 30 封
	if gotL, gotT := m.folderLoadedCount.Peek(), m.folderTotalCount.Peek(); gotL != 18 || gotT != 30 {
		t.Fatalf("首屏同步后期望 18/30，实际 %d/%d", gotL, gotT)
	}

	waitLoadDone := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if !m.folderLoadingMore.Peek() {
				tt.Advance(100 * time.Millisecond)
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("等待 LoadMoreCurrentFolder 完成超时")
	}

	// 3. 第 1 次点击「加载更早邮件」：必须一步跳过 16..20 缓存段，直接拉回 10..15（18 -> 24 封）
	m.LoadMoreCurrentFolder()
	waitLoadDone()
	if gotL, gotMore := m.folderLoadedCount.Peek(), m.folderHasMore.Peek(); gotL != 24 || !gotMore {
		t.Fatalf("第 1 次点击后期望 24/30 且 hasMore=true，实际 loaded=%d hasMore=%v", gotL, gotMore)
	}

	// 4. 第 2 次点击「加载更早邮件」：拉回最后缺失的 4..9，并识别 1..3 已缓存，直接触底 30/30 且 hasMore=false
	m.LoadMoreCurrentFolder()
	waitLoadDone()
	if gotL, gotMore := m.folderLoadedCount.Peek(), m.folderHasMore.Peek(); gotL != 30 || gotMore {
		t.Fatalf("第 2 次点击后期望 30/30 且 hasMore=false，实际 loaded=%d hasMore=%v", gotL, gotMore)
	}
	if tt.HasText("加载更早邮件") {
		t.Fatal("全部 30/30 封加载完成后底部按钮应彻底隐藏")
	}
	assertZeroSignalViolations(t, tt)
}
