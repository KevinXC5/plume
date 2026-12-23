package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestThreadGroupingByReferencesPreventsUnrelatedSameSubjectMerge(t *testing.T) {
	m := NewMailModel(nil, true)
	m.groupByThread.Set(true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	now := time.Now()
	msgs := []mail.Message{
		{
			ID: "a1:inv:jd", RemoteID: "INBOX\x001", AccountID: "a1", Provider: mail.ProviderIMAP,
			MessageID: "<jd-inv-001@jd.com>",
			FromName:  "京东发票服务", FromEmail: "invoice@jd.com", To: []string{"me@work.com"},
			Subject: "电子发票", BodyText: "您的京东订单电子发票已开具", Date: now.Add(-1 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:inv:didi", RemoteID: "INBOX\x002", AccountID: "a1", Provider: mail.ProviderIMAP,
			MessageID: "<didi-inv-002@didiglobal.com>",
			FromName:  "滴滴出行", FromEmail: "billing@didiglobal.com", To: []string{"me@work.com"},
			Subject: "电子发票", BodyText: "您的行程电子发票已送达", Date: now.Add(-2 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:c:3", RemoteID: "INBOX\x005", AccountID: "a1", Provider: mail.ProviderIMAP,
			MessageID:  "<c3@finance.com>",
			InReplyTo:  "c2@legal.com",
			References: []string{"c1@client.com", "c2@legal.com"},
			FromName:   "财务审批", FromEmail: "fin@work.com", To: []string{"me@work.com"},
			Subject: "Re: 最终付款节点确认", BodyText: "付款条款已核准", Date: now.Add(-3 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:c:2", RemoteID: "INBOX\x004", AccountID: "a1", Provider: mail.ProviderIMAP,
			MessageID:  "<c2@legal.com>",
			InReplyTo:  "c1@client.com",
			References: []string{"c1@client.com"},
			FromName:   "法务部", FromEmail: "legal@work.com", To: []string{"me@work.com"},
			Subject: "回复：年度采购合同评审 - 法务修订意见", BodyText: "请补充违约责任条款", Date: now.Add(-10 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
		{
			ID: "a1:c:1", RemoteID: "INBOX\x003", AccountID: "a1", Provider: mail.ProviderIMAP,
			MessageID: "<c1@client.com>",
			FromName:  "合作方张总", FromEmail: "zhang@client.com", To: []string{"me@work.com"},
			Subject: "年度采购合同评审", BodyText: "附件为合同初稿", Date: now.Add(-20 * time.Minute),
			Unread: true, FolderRole: mail.RoleInbox, FolderIDs: []string{"INBOX"},
		},
	}
	m.messages.Set(msgs)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 期望列表共有 3 行：京东《电子发票》（单封）、滴滴《电子发票》（单封）、合同评审引用链会话组（3 封跨标题聚合）
	groups := m.filteredGroups.Peek()
	if len(groups) != 3 {
		t.Fatalf("期望 3 个列表项（2 封独立同名发票 + 1 个 3 封引用链会话组），实际=%d: %+v", len(groups), groups)
	}
	if len(groups[0].Messages) != 1 || groups[0].LeadID != "a1:inv:jd" {
		t.Fatalf("京东电子发票应保持单封独立，实际=%+v", groups[0])
	}
	if len(groups[1].Messages) != 1 || groups[1].LeadID != "a1:inv:didi" {
		t.Fatalf("滴滴电子发票应保持单封独立，实际=%+v", groups[1])
	}
	if len(groups[2].Messages) != 3 || groups[2].Kind != GroupThread {
		t.Fatalf("跨标题变更的 3 封引用链邮件应聚合成同一会话组，实际 count=%d kind=%v", len(groups[2].Messages), groups[2].Kind)
	}

	// 点开京东发票标已读，绝不能连带把滴滴发票也误标为已读
	m.SelectMessage("a1:inv:jd")
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	for _, item := range m.messages.Peek() {
		if item.ID == "a1:inv:didi" && !item.Unread {
			t.Fatalf("点开京东电子发票不应误将无关的滴滴电子发票标为已读")
		}
	}
}

type snoozeAndDraftMockProvider struct {
	syncMessages []mail.Message
	sentCount    atomic.Int32
	lastSentReq  mail.SendRequest
}

func (p *snoozeAndDraftMockProvider) TestConnection(context.Context) error { return nil }
func (p *snoozeAndDraftMockProvider) Sync(_ context.Context, opts mail.SyncOptions) (*mail.SyncResult, error) {
	if opts.OnBatch != nil && len(p.syncMessages) > 0 {
		opts.OnBatch(p.syncMessages)
	}
	return &mail.SyncResult{
		Folders: []mail.Folder{
			{ID: "INBOX", Name: "收件箱", Role: mail.RoleInbox},
			{ID: "Sent", Name: "已发送", Role: mail.RoleSent},
			{ID: "Drafts", Name: "草稿箱", Role: mail.RoleDrafts},
		},
		Messages:      p.syncMessages,
		TotalMessages: uint32(len(p.syncMessages)),
		OldestSeq:     1,
		OldestUID:     1,
		SyncedAt:      time.Now(),
	}, nil
}
func (p *snoozeAndDraftMockProvider) SetRead(context.Context, string, bool) error    { return nil }
func (p *snoozeAndDraftMockProvider) SetStarred(context.Context, string, bool) error { return nil }
func (p *snoozeAndDraftMockProvider) Archive(context.Context, string) error          { return nil }
func (p *snoozeAndDraftMockProvider) Unarchive(context.Context, string) error        { return nil }
func (p *snoozeAndDraftMockProvider) Trash(context.Context, string) error            { return nil }
func (p *snoozeAndDraftMockProvider) Untrash(context.Context, string) error          { return nil }
func (p *snoozeAndDraftMockProvider) Send(_ context.Context, req mail.SendRequest) (*mail.Message, error) {
	p.sentCount.Add(1)
	p.lastSentReq = req
	rid := "Sent\x00smtp-test-1"
	return &mail.Message{
		ID:         req.AccountID + ":" + rid,
		RemoteID:   rid,
		MessageID:  mail.GenerateRFC2822MessageID("me@example.com"),
		AccountID:  req.AccountID,
		Provider:   mail.ProviderIMAP,
		FromName:   "我",
		FromEmail:  "me@example.com",
		To:         req.To,
		Cc:         req.Cc,
		Subject:    req.Subject,
		Snippet:    mail.BuildSnippet("", req.BodyText, req.BodyHTML),
		BodyText:   req.BodyText,
		BodyHTML:   req.BodyHTML,
		Date:       time.Now(),
		FolderRole: mail.RoleSent,
		FolderIDs:  []string{"Sent"},
	}, nil
}
func (p *snoozeAndDraftMockProvider) SaveDraft(_ context.Context, req mail.SendRequest) (*mail.Message, error) {
	return NewIMAPDraftHelper(req), nil
}
func (p *snoozeAndDraftMockProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

func NewIMAPDraftHelper(req mail.SendRequest) *mail.Message {
	prov := mail.NewIMAPProvider(mail.AccountConfig{
		ID:       req.AccountID,
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
	}, mail.AccountSecrets{})
	msg, _ := prov.SaveDraft(context.Background(), req)
	return msg
}

func TestSnoozePersistenceInboxHideSidebarViewAndDueWake(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-snooze",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "工作邮箱",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	now := time.Now()
	remoteSnap := []mail.Message{
		{
			ID:         acct.ID + ":INBOX\x00101",
			RemoteID:   "INBOX\x00101",
			AccountID:  acct.ID,
			Provider:   mail.ProviderIMAP,
			FromName:   "产品总监",
			FromEmail:  "pm@example.com",
			Subject:    "明天上午需审批的预算单",
			Snippet:    "请在明早十点前确认",
			BodyText:   "预算明细见正文。",
			Date:       now,
			Unread:     true,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
		{
			ID:         acct.ID + ":INBOX\x00102",
			RemoteID:   "INBOX\x00102",
			AccountID:  acct.ID,
			Provider:   mail.ProviderIMAP,
			FromName:   "运维告警",
			FromEmail:  "ops@example.com",
			Subject:    "日常巡检正常",
			Snippet:    "所有节点健康",
			BodyText:   "零异常。",
			Date:       now.Add(-5 * time.Minute),
			Unread:     true,
			FolderRole: mail.RoleInbox,
			FolderIDs:  []string{"INBOX"},
		},
	}
	prov := &snoozeAndDraftMockProvider{syncMessages: remoteSnap}
	eng.SetProviderForTest(acct, prov)
	if _, err := eng.SyncAccount(context.Background(), acct.ID, mail.SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("initial SyncAccount failed: %v", err)
	}

	m := NewMailModel(eng, false)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if len(m.filteredMessages.Peek()) != 2 || m.inboxCount.Peek() != 2 {
		t.Fatalf("初始收件箱应有 2 封未读邮件，实际 list=%d unread=%d", len(m.filteredMessages.Peek()), m.inboxCount.Peek())
	}

	// 1. 将第一封邮件设为 2 小时后稍后提醒
	snoozeTarget := time.Now().Add(2 * time.Hour).Truncate(time.Minute)
	targetID := acct.ID + ":INBOX\x00101"
	m.SnoozeMessage(targetID, snoozeTarget, "明天 09:00")
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if len(m.filteredMessages.Peek()) != 1 || m.filteredMessages.Peek()[0].ID == targetID {
		t.Fatalf("设置稍后提醒后邮件应从收件箱暂隐并顺延选中下一封，实际=%+v", m.filteredMessages.Peek())
	}
	if m.snoozedCount.Peek() != 1 || m.inboxCount.Peek() != 1 {
		t.Fatalf("徽章计数异常: snoozed=%d inboxUnread=%d", m.snoozedCount.Peek(), m.inboxCount.Peek())
	}

	// 2. 模拟后台 IMAP 再次同步（远端快照不含 SnoozedUntil），验证不会冲掉本地定时提醒
	if _, err := eng.SyncAccount(context.Background(), acct.ID, mail.SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("resync failed: %v", err)
	}
	eng.Close()

	// 3. 重启引擎与模型，验证 SQLite 完整持久化恢复 SnoozedUntil
	eng2, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("reopen NewEngine failed: %v", err)
	}
	defer eng2.Close()

	m2 := NewMailModel(eng2, false)
	m2.SetNotifySystem(false)
	m2.SetNotifyInAppPopup(true)
	tt2 := myui.NewTester(BuildAppView(m2), 1440, 900)
	tt2.SetScale(2)
	tt2.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt2)

	if m2.snoozedCount.Peek() != 1 || len(m2.filteredMessages.Peek()) != 1 {
		t.Fatalf("重启后稍后提醒状态丢失: snoozed=%d inboxLen=%d", m2.snoozedCount.Peek(), len(m2.filteredMessages.Peek()))
	}

	// 切换到侧边栏「稍后处理」视图查看待提醒邮件
	m2.SelectQuickView(ViewSnoozed)
	tt2.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt2)
	if len(m2.filteredMessages.Peek()) != 1 || m2.filteredMessages.Peek()[0].ID != targetID {
		t.Fatalf("稍后处理视图应展示待提醒邮件，实际=%+v", m2.filteredMessages.Peek())
	}

	// 4. 推进时间触发到期唤醒：验证清除定时、重新作为未读回到收件箱，并弹出「稍后提醒」悬浮通知卡
	m2.SelectQuickView(ViewAllInbox)
	tt2.Advance(100 * time.Millisecond)
	woken := m2.ProcessDueSnoozes(snoozeTarget.Add(time.Second))
	tt2.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt2)

	if len(woken) != 1 || woken[0].ID != targetID {
		t.Fatalf("到期应唤醒目标邮件，实际 woken=%+v", woken)
	}
	if m2.snoozedCount.Peek() != 0 || len(m2.filteredMessages.Peek()) != 2 {
		t.Fatalf("唤醒后邮件应重回收件箱且稍后计数清零: snoozed=%d inboxLen=%d", m2.snoozedCount.Peek(), len(m2.filteredMessages.Peek()))
	}
	popup := m2.newMailPopup.Peek()
	if popup == nil || !popup.IsSnoozeWake || popup.Message.ID != targetID {
		t.Fatalf("到期唤醒应弹出 IsSnoozeWake 应用内提醒卡片，实际=%+v", popup)
	}
	if !tt2.HasText("稍后提醒") {
		t.Fatalf("悬浮提醒卡片应渲染「稍后提醒」标题")
	}
}

func TestDraftContinueEditingRestoresAttachmentsAndCleansOldDraftOnSend(t *testing.T) {
	tmpDir := t.TempDir()
	attPath := filepath.Join(tmpDir, "proposal.pdf")
	if err := os.WriteFile(attPath, []byte("%PDF-1.7 draft attachment content"), 0o600); err != nil {
		t.Fatalf("write temp attachment failed: %v", err)
	}

	st, err := store.New(filepath.Join(tmpDir, "data"))
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := mail.AccountConfig{
		ID:       "acct-draft-flow",
		Provider: mail.ProviderIMAP,
		Email:    "me@example.com",
		Label:    "主力邮",
	}
	if err := st.SaveJSON("accounts.json", []mail.AccountConfig{acct}); err != nil {
		t.Fatalf("SaveJSON accounts failed: %v", err)
	}

	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	prov := &snoozeAndDraftMockProvider{}
	eng.SetProviderForTest(acct, prov)
	_ = eng.MailDB().ReplaceAccountFolders(acct.ID, []mail.Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: mail.RoleInbox},
		{ID: "Sent", AccountID: acct.ID, Name: "已发送", Role: mail.RoleSent},
		{ID: "Drafts", AccountID: acct.ID, Name: "草稿箱", Role: mail.RoleDrafts},
	})

	savedDraft, err := eng.SaveDraft(context.Background(), mail.SendRequest{
		AccountID: acct.ID,
		To:        []string{"client@example.com"},
		Cc:        []string{"team@example.com"},
		Subject:   "Q1 合作方案初稿",
		BodyText:  "第一版草稿正文，待补充报价。",
		Attachments: []mail.OutgoingAttachment{
			{Path: attPath, Filename: "proposal.pdf", MIMEType: "application/pdf", Size: 33},
		},
	})
	if err != nil || savedDraft == nil {
		t.Fatalf("SaveDraft failed: draft=%v err=%v", savedDraft, err)
	}

	m := NewMailModel(eng, false)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if m.draftsCount.Peek() != 1 {
		t.Fatalf("期望草稿箱徽章为 1，实际=%d", m.draftsCount.Peek())
	}

	// 1. 切入草稿箱并点击阅读区顶栏的「继续编辑」按钮
	m.SelectQuickView(ViewDrafts)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if !tt.HasText("继续编辑") {
		t.Fatalf("选中草稿时阅读区顶栏应展示「继续编辑」按钮")
	}
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatalf("点击「继续编辑」失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if !m.composeOpen.Peek() || m.composeTitle.Peek() != "编辑草稿" {
		t.Fatalf("应打开编辑草稿弹窗，实际 open=%v title=%q", m.composeOpen.Peek(), m.composeTitle.Peek())
	}
	if m.composeTo.Peek() != "client@example.com" || m.composeCc.Peek() != "team@example.com" {
		t.Fatalf("收件人/抄送回填不完整: to=%q cc=%q", m.composeTo.Peek(), m.composeCc.Peek())
	}
	if m.composeSubject.Peek() != "Q1 合作方案初稿" || !strings.Contains(m.composeBody.Peek(), "第一版草稿正文") {
		t.Fatalf("草稿主题或外置正文回填异常: subject=%q body=%q", m.composeSubject.Peek(), m.composeBody.Peek())
	}
	if len(m.composeAttachments.Peek()) != 1 || m.composeAttachments.Peek()[0].Path != attPath {
		t.Fatalf("草稿本地附件路径回填异常: %+v", m.composeAttachments.Peek())
	}

	// 2. 在无头视图下测试 Demo 同步发信清理旧草稿（全程零信号违规）
	mDemo := NewMailModel(nil, true)
	ttDemo := myui.NewTester(BuildAppView(mDemo), 1440, 900)
	ttDemo.SetScale(2)
	ttDemo.Advance(200 * time.Millisecond)
	mDemo.OpenCompose("peer@studio.dev", "草稿闭环测试", "第一稿内容")
	mDemo.SendComposedEmail(true)
	ttDemo.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, ttDemo)
	if mDemo.draftsCount.Peek() != 1 {
		t.Fatalf("存草稿后草稿箱应有 1 封草稿，实际=%d", mDemo.draftsCount.Peek())
	}
	mDemo.SelectQuickView(ViewDrafts)
	ttDemo.Advance(150 * time.Millisecond)
	if err := ttDemo.Click("继续编辑"); err != nil {
		t.Fatalf("点击 Demo 草稿「继续编辑」失败: %v", err)
	}
	ttDemo.Advance(150 * time.Millisecond)
	mDemo.composeSubject.Set("草稿转正发送")
	mDemo.SendComposedEmail(false)
	ttDemo.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, ttDemo)
	if mDemo.draftsCount.Peek() != 0 {
		t.Fatalf("继续编辑并发送后旧草稿应清零，实际=%d", mDemo.draftsCount.Peek())
	}

	// 3. 在真实 Engine + SQLite 模型上验证异步发送后 SQLite 旧草稿持久化清除
	mReal := NewMailModel(eng, false)
	mReal.OpenDraftCompose(*savedDraft)
	mReal.composeSubject.Set("Q1 合作方案正式版")
	mReal.composeBody.Set("最终核定版合作方案，请查收附件。")
	mReal.SendComposedEmail(false)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (prov.sentCount.Load() == 0 || mReal.draftsCount.Peek() != 0) {
		time.Sleep(15 * time.Millisecond)
	}
	if prov.sentCount.Load() != 1 || prov.lastSentReq.Subject != "Q1 合作方案正式版" || len(prov.lastSentReq.Attachments) != 1 {
		t.Fatalf("草稿继续编辑后发送参数异常: count=%d req=%+v", prov.sentCount.Load(), prov.lastSentReq)
	}
	if mReal.draftsCount.Peek() != 0 {
		t.Fatalf("真实引擎发送后旧草稿应自动从 SQLite 与内存清理，实际 draftsCount=%d", mReal.draftsCount.Peek())
	}
}

type draftDownloadProvider struct {
	snoozeAndDraftMockProvider
	release chan struct{}
	calls   atomic.Int32
	saves   atomic.Int32
	deletes atomic.Int32
}

func (p *draftDownloadProvider) DownloadAttachment(ctx context.Context, remote, id string) ([]byte, error) {
	if p.calls.Add(1) == 1 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.release:
			return nil, os.ErrNotExist
		}
	}
	return []byte("pdf"), nil
}
func (p *draftDownloadProvider) SaveDraft(ctx context.Context, r mail.SendRequest) (*mail.Message, error) {
	p.saves.Add(1)
	return p.snoozeAndDraftMockProvider.SaveDraft(ctx, r)
}
func (p *draftDownloadProvider) PermanentDelete(context.Context, string) error {
	p.deletes.Add(1)
	return nil
}

func TestDraftAttachmentGateAndRetry(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	p := &draftDownloadProvider{release: make(chan struct{})}
	a := mail.AccountConfig{ID: "draft-test", Provider: mail.ProviderIMAP, Email: "user@example.com"}
	e.SetProviderForTest(a, p)
	m := NewMailModel(e, false)
	m.confirmBeforeSend.Set(false)
	m.OpenDraftCompose(mail.Message{ID: "cloud", AccountID: a.ID, Provider: a.Provider, RemoteID: "Drafts\x0042", FolderRole: mail.RoleDrafts, Subject: "测试", BodyText: "测试", To: []string{"recipient@example.com"}, Attachments: []mail.Attachment{{ID: "1", Filename: "a.pdf"}, {ID: "2", Filename: "b.pdf"}}})
	check := func() {
		t.Helper()
		for _, asDraft := range []bool{true, false} {
			m.SendComposedEmail(asDraft)
			if m.composeSending.Peek() || p.saves.Load() != 0 || p.sentCount.Load() != 0 || p.deletes.Load() != 0 {
				t.Fatal("附件未就绪时不应提交或删除原稿")
			}
		}
	}
	wait := func(f func() bool) {
		t.Helper()
		until := time.Now().Add(2 * time.Second)
		for !f() {
			if time.Now().After(until) {
				t.Fatal("等待附件状态超时")
			}
			time.Sleep(time.Millisecond)
		}
	}
	check()
	close(p.release)
	wait(func() bool { return strings.Contains(m.draftAttachmentStatus.Peek(), "重试") })
	check()
	m.retryDraftAttachments()
	wait(func() bool { return m.draftAttachmentStatus.Peek() == "" })
	if len(m.composeAttachments.Peek()) != 2 || p.calls.Load() != 3 {
		t.Fatal("仅应重试失败的附件")
	}
	m.SendComposedEmail(true)
	wait(func() bool { return !m.composeSending.Peek() })
	if p.saves.Load() != 1 || p.deletes.Load() != 0 {
		t.Fatal("另存到本机时应保留远端原稿")
	}
}

func TestDraftZeroByteAttachment(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	a := mail.AccountConfig{ID: "empty", Provider: mail.ProviderIMAP, Email: "user@example.com"}
	e.SetProviderForTest(a, &snoozeAndDraftMockProvider{})
	m := NewMailModel(e, false)
	draft := mail.Message{AccountID: a.ID, Provider: a.Provider, RemoteID: "Drafts\x0042"}
	att := mail.Attachment{ID: "1", Filename: "empty.txt"}
	file, err := m.loadDraftAttachment(draft, att)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(file.Path); err != nil || fi.Size() != 0 || file.Filename != att.Filename {
		t.Fatalf("空附件落盘异常 %v %v", file, err)
	}
	att.Size = 64
	if _, err := m.loadDraftAttachment(draft, att); err == nil {
		t.Fatal("服务器未返回已知非空文件的内容，不能标记为已就绪")
	}
}

func TestDraftRemoveFailedAttachmentsIndividually(t *testing.T) {
	m := NewMailModel(nil, true)
	valid := filepath.Join(t.TempDir(), "valid.txt")
	if err := os.WriteFile(valid, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	m.OpenDraftCompose(mail.Message{ID: "missing", Provider: mail.ProviderDemo, RemoteID: "Drafts\x00draft-1", FolderRole: mail.RoleDrafts, Subject: "编辑中的内容", BodyText: "保留正文", Attachments: []mail.Attachment{
		{Filename: "a.pdf", LocalPath: valid + ".a"}, {Filename: "b.pdf", LocalPath: valid + ".b"}, {Filename: "valid.txt", LocalPath: valid},
	}})
	until := time.Now().Add(2 * time.Second)
	for m.draftAttachmentStatus.Peek() == draftLoading && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(250 * time.Millisecond)
	for i, label := range []string{"移除 a.pdf", "移除 b.pdf"} {
		m.SendComposedEmail(true)
		if !m.composeOpen.Peek() || len(m.draftMissing.Peek()) != 2-i {
			t.Fatal("未明确移除前不能另存")
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(150 * time.Millisecond)
		if tt.HasText(label) {
			t.Fatal("未移除指定失效附件")
		}
		assertZeroSignalViolations(t, tt)
	}
	if m.draftAttachmentsBlocked() || len(m.composeAttachments.Peek()) != 1 || m.composeAttachments.Peek()[0].Path != valid || m.composeBody.Peek() != "保留正文" {
		t.Fatal("移除失败项应保留正文及可用附件并解除拦截")
	}
	m.SendComposedEmail(true)
	if m.composeOpen.Peek() {
		t.Fatal("移除失效附件后应能另存")
	}
}
