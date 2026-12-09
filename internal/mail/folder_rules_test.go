package mail

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

// mockFolderRulesProvider 模拟支持文件夹增删改、批量云端移动与免正文云端检索的 IMAP Provider。
type mockFolderRulesProvider struct {
	mu               sync.Mutex
	accountID        string
	folders          []Folder
	remoteMsgs       map[string][]Message // folderID -> messages
	moveBatchCalls   int
	lastMoveBatchLen int
	searchMoveCalls  int
}

func newMockFolderRulesProvider(acctID string) *mockFolderRulesProvider {
	return &mockFolderRulesProvider{
		accountID: acctID,
		folders: []Folder{
			{ID: "INBOX", AccountID: acctID, Name: "收件箱", Role: RoleInbox},
			{ID: "Sent", AccountID: acctID, Name: "已发送", Role: RoleSent},
			{ID: "Trash", AccountID: acctID, Name: "已删除", Role: RoleTrash},
		},
		remoteMsgs: map[string][]Message{},
	}
}

func (p *mockFolderRulesProvider) TestConnection(context.Context) error { return nil }
func (p *mockFolderRulesProvider) SetRead(context.Context, string, bool) error {
	return nil
}
func (p *mockFolderRulesProvider) SetStarred(context.Context, string, bool) error {
	return nil
}
func (p *mockFolderRulesProvider) Archive(context.Context, string) error { return nil }
func (p *mockFolderRulesProvider) Unarchive(context.Context, string) error {
	return nil
}
func (p *mockFolderRulesProvider) Trash(context.Context, string) error   { return nil }
func (p *mockFolderRulesProvider) Untrash(context.Context, string) error { return nil }
func (p *mockFolderRulesProvider) Send(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *mockFolderRulesProvider) SaveDraft(context.Context, SendRequest) (*Message, error) {
	return nil, nil
}
func (p *mockFolderRulesProvider) DownloadAttachment(context.Context, string, string) ([]byte, error) {
	return nil, nil
}

func (p *mockFolderRulesProvider) Sync(_ context.Context, opts SyncOptions) (*SyncResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	box := opts.FolderID
	if box == "" {
		box = "INBOX"
	}
	msgs := append([]Message(nil), p.remoteMsgs[box]...)
	folders := append([]Folder(nil), p.folders...)
	return &SyncResult{
		Folders:       folders,
		Messages:      msgs,
		SyncedAt:      time.Now(),
		TotalMessages: uint32(len(msgs)),
		OldestSeq:     1,
		HasMore:       false,
		UIDValidity:   100,
	}, nil
}

func (p *mockFolderRulesProvider) CreateFolder(_ context.Context, name string) (Folder, []Folder, error) {
	clean, err := sanitizeFolderName(name)
	if err != nil {
		return Folder{}, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	f := Folder{
		ID:        clean,
		AccountID: p.accountID,
		Name:      clean,
		Role:      RoleCustom,
	}
	p.folders = append(p.folders, f)
	sortFolders(p.folders)
	return f, append([]Folder(nil), p.folders...), nil
}

func (p *mockFolderRulesProvider) RenameFolder(_ context.Context, oldID, newName string) (Folder, []Folder, error) {
	clean, err := sanitizeFolderName(newName)
	if err != nil {
		return Folder{}, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	newID := buildRenamedMailboxID(oldID, clean)
	var renamed Folder
	for i := range p.folders {
		if p.folders[i].ID == oldID {
			p.folders[i].ID = newID
			p.folders[i].Name = clean
			renamed = p.folders[i]
			break
		}
	}
	if msgs, ok := p.remoteMsgs[oldID]; ok {
		delete(p.remoteMsgs, oldID)
		for i := range msgs {
			msgs[i].FolderIDs = []string{newID}
			msgs[i].RemoteID = strings.Replace(msgs[i].RemoteID, oldID+"\x00", newID+"\x00", 1)
		}
		p.remoteMsgs[newID] = msgs
	}
	sortFolders(p.folders)
	return renamed, append([]Folder(nil), p.folders...), nil
}

func (p *mockFolderRulesProvider) DeleteFolder(_ context.Context, folderID string) ([]Folder, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := make([]Folder, 0, len(p.folders))
	for _, f := range p.folders {
		if f.ID != folderID {
			next = append(next, f)
		}
	}
	p.folders = next
	delete(p.remoteMsgs, folderID)
	return append([]Folder(nil), p.folders...), nil
}

func (p *mockFolderRulesProvider) MoveBatch(_ context.Context, remoteIDs []string, destBox string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.moveBatchCalls++
	p.lastMoveBatchLen = len(remoteIDs)
	moved := make([]string, 0, len(remoteIDs))
	set := make(map[string]bool, len(remoteIDs))
	for _, rid := range remoteIDs {
		set[rid] = true
	}
	for srcBox, list := range p.remoteMsgs {
		if strings.EqualFold(srcBox, destBox) {
			continue
		}
		kept := make([]Message, 0, len(list))
		for _, m := range list {
			if set[m.RemoteID] {
				moved = append(moved, m.RemoteID)
				cp := m
				cp.FolderIDs = []string{destBox}
				cp.FolderRole = roleForIMAPMailbox(destBox, p.folders)
				p.remoteMsgs[destBox] = append(p.remoteMsgs[destBox], cp)
				continue
			}
			kept = append(kept, m)
		}
		p.remoteMsgs[srcBox] = kept
	}
	return moved, nil
}

func (p *mockFolderRulesProvider) SearchAndMove(_ context.Context, srcBox, destBox string, rule AutoMoveRule) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.searchMoveCalls++
	list := p.remoteMsgs[srcBox]
	var moved []string
	kept := make([]Message, 0, len(list))
	for _, m := range list {
		if rule.MatchesFields(m.FromName, m.FromEmail, m.Subject) {
			moved = append(moved, m.RemoteID)
			cp := m
			cp.FolderIDs = []string{destBox}
			cp.FolderRole = roleForIMAPMailbox(destBox, p.folders)
			p.remoteMsgs[destBox] = append(p.remoteMsgs[destBox], cp)
			continue
		}
		kept = append(kept, m)
	}
	p.remoteMsgs[srcBox] = kept
	return moved, nil
}

func TestAutoMoveRuleMatchingAndValidation(t *testing.T) {
	r := AutoMoveRule{
		AccountID:      "acct-1",
		Enabled:        true,
		MatchType:      RuleMatchSender,
		MatchValue:     "品质服务部 <PZFWB@example.com>",
		TargetFolderID: "品质服务部",
	}
	r.Normalize()
	if err := r.Validate(); err != nil {
		t.Fatalf("合法规则校验失败: %v", err)
	}
	if r.MatchValue != "pzfwb@example.com" {
		t.Fatalf("应自动提取并小写化邮箱，实际=%q", r.MatchValue)
	}
	if !r.Matches(Message{AccountID: "acct-1", FromEmail: "PZFWB@EXAMPLE.COM"}) {
		t.Fatal("应忽略大小写匹配发件人邮箱")
	}
	if r.Matches(Message{AccountID: "acct-1", FromEmail: "other@example.com"}) {
		t.Fatal("不应误匹配其他发件人")
	}
	if r.Matches(Message{AccountID: "acct-2", FromEmail: "pzfwb@example.com"}) {
		t.Fatal("不应跨账号匹配")
	}

	subRule := AutoMoveRule{
		AccountID:      "acct-1",
		Enabled:        true,
		MatchType:      RuleMatchSubject,
		MatchValue:     "周报",
		TargetFolderID: "周报归档",
	}
	subRule.Normalize()
	if !subRule.Matches(Message{AccountID: "acct-1", Subject: "【研发部】第 48 周周报汇总"}) {
		t.Fatal("主题关键词规则应命中包含该词的主题")
	}

	invalid := AutoMoveRule{
		AccountID:      "acct-1",
		MatchType:      RuleMatchSender,
		MatchValue:     "a@example.com",
		TargetFolderID: "INBOX",
	}
	if err := invalid.Validate(); err == nil {
		t.Fatal("目标为 INBOX 时应拒绝通过校验")
	}
}

func TestEngineFolderCRUDAndRuleLinkage(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{
		ID:       "acct-work",
		Provider: ProviderIMAP,
		Email:    "user@corp.example",
		Label:    "工作邮箱",
	}
	prov := newMockFolderRulesProvider(acct.ID)
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = append([]Folder(nil), prov.folders...)
	_ = eng.saveAccountsLocked()
	eng.mu.Unlock()

	ctx := context.Background()

	// 1. 云端新建文件夹
	created, err := eng.CreateFolder(ctx, acct.ID, "品质服务部")
	if err != nil {
		t.Fatalf("CreateFolder 失败: %v", err)
	}
	if created.ID != "品质服务部" || created.Role != RoleCustom {
		t.Fatalf("新建文件夹属性不符: %+v", created)
	}

	// 添加指向该文件夹的自动规则，并向该目录预置一封缓存邮件
	savedRule, err := eng.AddRule(AutoMoveRule{
		AccountID:        acct.ID,
		Enabled:          true,
		MatchType:        RuleMatchSender,
		MatchValue:       "qa@corp.example",
		TargetFolderID:   created.ID,
		TargetFolderName: created.Name,
	})
	if err != nil {
		t.Fatalf("AddRule 失败: %v", err)
	}
	cachedMsg := Message{
		ID:         acct.ID + ":品质服务部:10",
		RemoteID:   "品质服务部\x0010",
		AccountID:  acct.ID,
		FromEmail:  "qa@corp.example",
		Subject:    "质检流程通知",
		Date:       time.Now(),
		FolderRole: RoleCustom,
		FolderIDs:  []string{"品质服务部"},
	}
	eng.mu.Lock()
	eng.messages[acct.ID] = []Message{cachedMsg}
	eng.mu.Unlock()
	_ = eng.db.UpsertMessages([]Message{cachedMsg})

	// 2. 云端重命名文件夹 -> 应自动迁移缓存邮件 RemoteID/FolderIDs 并联动更新规则目标
	renamed, err := eng.RenameFolder(ctx, acct.ID, "品质服务部", "质量管理部")
	if err != nil {
		t.Fatalf("RenameFolder 失败: %v", err)
	}
	if renamed.ID != "质量管理部" || renamed.Name != "质量管理部" {
		t.Fatalf("重命名结果异常: %+v", renamed)
	}
	rulesAfterRename := eng.Rules(acct.ID)
	if len(rulesAfterRename) != 1 || rulesAfterRename[0].TargetFolderID != "质量管理部" || rulesAfterRename[0].TargetFolderName != "质量管理部" {
		t.Fatalf("重命名后规则未联动更新: %+v", rulesAfterRename)
	}
	allMsgs := eng.AllMessages()
	if len(allMsgs) != 1 || !slices.Contains(allMsgs[0].FolderIDs, "质量管理部") || allMsgs[0].RemoteID != "质量管理部\x0010" {
		t.Fatalf("重命名后本地邮件目录或 RemoteID 未迁移: %+v", allMsgs)
	}

	// 3. 云端删除文件夹 -> 应清理该目录缓存邮件并自动停用关联规则
	if err := eng.DeleteFolder(ctx, acct.ID, "质量管理部"); err != nil {
		t.Fatalf("DeleteFolder 失败: %v", err)
	}
	if len(eng.AllMessages()) != 0 {
		t.Fatalf("删除目录后应清理专属缓存邮件，实际剩余=%d", len(eng.AllMessages()))
	}
	rulesAfterDelete := eng.Rules(acct.ID)
	if len(rulesAfterDelete) != 1 || rulesAfterDelete[0].ID != savedRule.ID || rulesAfterDelete[0].Enabled {
		t.Fatalf("删除目录后关联规则应自动停用: %+v", rulesAfterDelete)
	}
}

func TestEngineBatchMoveAndAutoRuleOnInboxSync(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close()

	acct := AccountConfig{
		ID:       "acct-corp",
		Provider: ProviderIMAP,
		Email:    "me@corp.example",
		Label:    "中移",
	}
	prov := newMockFolderRulesProvider(acct.ID)
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = append([]Folder(nil), prov.folders...)
	_ = eng.saveAccountsLocked()
	eng.mu.Unlock()

	ctx := context.Background()
	dest, err := eng.CreateFolder(ctx, acct.ID, "品质服务部")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}

	now := time.Now()
	msg1 := Message{
		ID: acct.ID + ":INBOX:101", RemoteID: "INBOX\x00101", AccountID: acct.ID,
		FromName: "品质服务部", FromEmail: "pzfwb@corp.example",
		Subject: "【质量文化】到货质检流程", Date: now.Add(-2 * time.Minute),
		Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	msg2 := Message{
		ID: acct.ID + ":INBOX:102", RemoteID: "INBOX\x00102", AccountID: acct.ID,
		FromName: "品质服务部", FromEmail: "pzfwb@corp.example",
		Subject: "【质量文化】周度通报", Date: now.Add(-1 * time.Minute),
		Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	msg3 := Message{
		ID: acct.ID + ":INBOX:103", RemoteID: "INBOX\x00103", AccountID: acct.ID,
		FromName: "同事甲", FromEmail: "colleague@corp.example",
		Subject: "今天下午需求评审", Date: now,
		Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	prov.remoteMsgs["INBOX"] = []Message{msg1, msg2, msg3}
	eng.mu.Lock()
	eng.messages[acct.ID] = []Message{msg1, msg2, msg3}
	eng.mu.Unlock()
	_ = eng.db.UpsertMessages([]Message{msg1, msg2, msg3})

	// 1. 批量移动两封邮件 -> 验证单次 MoveBatch 调用而非逐封请求
	moved, err := eng.MoveMessages(ctx, acct.ID, []Message{msg1, msg2}, dest.ID)
	if err != nil {
		t.Fatalf("MoveMessages 失败: %v", err)
	}
	if moved != 2 || prov.moveBatchCalls != 1 || prov.lastMoveBatchLen != 2 {
		t.Fatalf("应通过单次批量请求移动 2 封邮件，实际 moved=%d calls=%d batchLen=%d", moved, prov.moveBatchCalls, prov.lastMoveBatchLen)
	}

	// 2. 配置自动规则后同步新到达的 INBOX 邮件 -> 自动移走命中邮件，且只通知留在收件箱的新邮件
	rule, err := eng.AddRule(AutoMoveRule{
		AccountID:        acct.ID,
		Enabled:          true,
		MatchType:        RuleMatchSender,
		MatchValue:       "pzfwb@corp.example",
		TargetFolderID:   dest.ID,
		TargetFolderName: dest.Name,
	})
	if err != nil {
		t.Fatalf("AddRule: %v", err)
	}

	// 模拟新到两封邮件：一封命中规则、一封普通邮件
	newAuto := Message{
		ID: acct.ID + ":INBOX:201", RemoteID: "INBOX\x00201", AccountID: acct.ID,
		FromName: "品质服务部", FromEmail: "pzfwb@corp.example",
		Subject: "新质检公告", Date: now.Add(1 * time.Minute),
		Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	newNormal := Message{
		ID: acct.ID + ":INBOX:202", RemoteID: "INBOX\x00202", AccountID: acct.ID,
		FromName: "项目经理", FromEmail: "pm@corp.example",
		Subject: "上线确认", Date: now.Add(2 * time.Minute),
		Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	prov.remoteMsgs["INBOX"] = []Message{msg3, newAuto, newNormal}

	var notifiedIDs []string
	eng.SetOnNewMail(func(ev NewMailEvent) {
		for _, m := range ev.Messages {
			notifiedIDs = append(notifiedIDs, m.ID)
		}
	})

	if _, err := eng.SyncAccount(ctx, acct.ID, SyncOptions{FolderID: "INBOX"}); err != nil {
		t.Fatalf("SyncAccount 失败: %v", err)
	}
	// newAuto 应已被自动移到目标文件夹且不在收件箱通知列表中
	if len(notifiedIDs) != 1 || notifiedIDs[0] != newNormal.ID {
		t.Fatalf("已自动移动的邮件不应触发收件箱新邮件通知，实际通知=%v", notifiedIDs)
	}
	if len(prov.remoteMsgs[dest.ID]) != 3 {
		t.Fatalf("云端目标目录应有 3 封邮件，实际=%d", len(prov.remoteMsgs[dest.ID]))
	}
	rulesNow := eng.Rules(acct.ID)
	if rulesNow[0].ID != rule.ID || rulesNow[0].MatchedCount != 1 {
		t.Fatalf("规则累计命中计数应为 1，实际=%+v", rulesNow)
	}

	// 3. 测试 ApplyAutoMoveRule 对云端历史存量一键归类
	oldMatch := Message{
		ID: acct.ID + ":INBOX:301", RemoteID: "INBOX\x00301", AccountID: acct.ID,
		FromName: "品质服务部", FromEmail: "pzfwb@corp.example",
		Subject: "历史质检通告", Date: now.Add(-24 * time.Hour),
		Unread: false, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"},
	}
	prov.remoteMsgs["INBOX"] = append(prov.remoteMsgs["INBOX"], oldMatch)
	histMoved, err := eng.ApplyAutoMoveRule(ctx, rule)
	if err != nil {
		t.Fatalf("ApplyAutoMoveRule 失败: %v", err)
	}
	if histMoved != 1 || prov.searchMoveCalls != 1 {
		t.Fatalf("应通过云端检索移动 1 封历史邮件，实际 histMoved=%d calls=%d", histMoved, prov.searchMoveCalls)
	}
}

func BenchmarkUpdateMessagesFlagsSingleVsBatch(b *testing.B) {
	dir := b.TempDir()
	db, err := OpenMailDB(dir + "/bench.db")
	if err != nil {
		b.Fatalf("OpenMailDB: %v", err)
	}
	defer db.Close()

	const n = 100
	msgs := make([]Message, n)
	now := time.Now()
	for i := 0; i < n; i++ {
		msgs[i] = Message{
			ID:         fmt.Sprintf("acct:INBOX:%d", i+1),
			RemoteID:   fmt.Sprintf("INBOX\x00%d", i+1),
			AccountID:  "acct",
			Subject:    fmt.Sprintf("测试邮件 %d", i+1),
			Date:       now.Add(-time.Duration(i) * time.Minute),
			FolderRole: RoleCustom,
			FolderIDs:  []string{"品质服务部"},
		}
	}
	if err := db.UpsertMessages(msgs); err != nil {
		b.Fatalf("UpsertMessages: %v", err)
	}

	b.Run("PerMessageLoop_100", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			for j := range msgs {
				if err := db.UpdateMessageFlags(msgs[j]); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("SingleTxBatch_100", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := db.UpdateMessagesFlagsBatch(msgs); err != nil {
				b.Fatal(err)
			}
		}
	})
}
