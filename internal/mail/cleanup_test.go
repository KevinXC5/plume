package mail

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/applog"
	"github.com/KevinXC5/plume/internal/store"
)

func TestEstimateMessageBytes(t *testing.T) {
	// 1. 空邮件至少包含 1024 字节基础邮件头开销。
	total, attachBytes := EstimateMessageBytes(Message{})
	if total != 1024 || attachBytes != 0 {
		t.Fatalf("空邮件估算错误: got total=%d attach=%d, want 1024 / 0", total, attachBytes)
	}

	// 2. 正文与多附件累加，且忽略异常负值附件大小。
	msg := Message{
		BodyText: strings.Repeat("a", 500),
		BodyHTML: strings.Repeat("b", 1500),
		Attachments: []Attachment{
			{ID: "1", Filename: "doc.pdf", Size: 2 << 20},
			{ID: "2", Filename: "img.png", Size: 512 << 10},
			{ID: "3", Filename: "bad.bin", Size: -100},
		},
	}
	wantAttach := int64((2 << 20) + (512 << 10))
	wantTotal := int64(1024+500+1500) + wantAttach
	total, attachBytes = EstimateMessageBytes(msg)
	if attachBytes != wantAttach {
		t.Fatalf("附件字节估算错误: got %d, want %d", attachBytes, wantAttach)
	}
	if total != wantTotal {
		t.Fatalf("总字节估算错误: got %d, want %d", total, wantTotal)
	}
}

func TestCleanupModes(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	messages := []Message{
		{
			ID:        "a1:large-10m",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -10),
			BodyText:  "大附件视频",
			HasAttach: true,
			Attachments: []Attachment{
				{ID: "att1", Filename: "video.mp4", Size: 10 << 20},
			},
			FolderRole: RoleInbox,
		},
		{
			ID:        "a1:large-2m",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -20),
			BodyText:  "中等文档",
			HasAttach: true,
			Attachments: []Attachment{
				{ID: "att2", Filename: "deck.pdf", Size: 2 << 20},
			},
			FolderRole: RoleInbox,
		},
		{
			ID:         "a1:small-attach-flag",
			AccountID:  "a1",
			Date:       now.AddDate(0, 0, -5),
			BodyText:   "仅标记 HasAttach 的小邮件",
			HasAttach:  true,
			FolderRole: RoleInbox,
		},
		{
			ID:        "a1:small-attach-slice",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -4),
			BodyText:  "Attachments 非空但 HasAttach=false",
			Attachments: []Attachment{
				{ID: "att3", Filename: "note.txt", Size: 4096},
			},
			FolderRole: RoleSent,
		},
		{
			ID:         "a1:plain-small",
			AccountID:  "a1",
			Date:       now.AddDate(0, 0, -3),
			BodyText:   "普通纯文本邮件",
			FolderRole: RoleInbox,
		},
		{
			ID:        "a1:deleted-large",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -15),
			Deleted:   true,
			HasAttach: true,
			Attachments: []Attachment{
				{ID: "att4", Filename: "deleted.zip", Size: 15 << 20},
			},
			FolderRole: RoleInbox,
		},
		{
			ID:         "a1:trash-role",
			AccountID:  "a1",
			Date:       now.AddDate(0, 0, -8),
			BodyText:   "在废纸篓目录中",
			FolderRole: RoleTrash,
		},
		{
			ID:         "a1:spam-role",
			AccountID:  "a1",
			Date:       now.AddDate(0, 0, -12),
			BodyText:   "垃圾广告邮件",
			FolderRole: RoleSpam,
		},
	}

	// 1. CleanupModeLarge：默认 1MB 阈值，过滤掉已删除邮件。
	largeDefault := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeLarge,
		SkipStarred: true,
		Now:         now,
	})
	assertCandidateIDs(t, "CleanupModeLarge(default 1MB)", largeDefault, []string{
		"a1:large-10m",
		"a1:large-2m",
	})

	// 2. CleanupModeLarge：自定义 5MB 阈值。
	large5M := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:         CleanupModeLarge,
		MinSizeBytes: 5 << 20,
		SkipStarred:  true,
		Now:          now,
	})
	assertCandidateIDs(t, "CleanupModeLarge(5MB)", large5M, []string{
		"a1:large-10m",
	})

	// 3. CleanupModeLarge：自定义 20MB 阈值无命中。
	large20M := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:         CleanupModeLarge,
		MinSizeBytes: 20 << 20,
		SkipStarred:  true,
		Now:          now,
	})
	if large20M.TotalCount != 0 || large20M.TotalBytes != 0 {
		t.Fatalf("20MB 阈值应无命中: got count=%d bytes=%d", large20M.TotalCount, large20M.TotalBytes)
	}

	// 4. CleanupModeAttachments：命中 HasAttach 或 len(Attachments)>0 的未删除邮件。
	attRes := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeAttachments,
		SkipStarred: true,
		Now:         now,
	})
	assertCandidateIDs(t, "CleanupModeAttachments", attRes, []string{
		"a1:large-10m",
		"a1:large-2m",
		"a1:small-attach-slice",
		"a1:small-attach-flag",
	})
	if attRes.TotalAttaches != 3 {
		t.Fatalf("CleanupModeAttachments 附件总数错误: got %d, want 3", attRes.TotalAttaches)
	}

	// 5. CleanupModeAll：全部未删除邮件（包含 RoleTrash/RoleSpam 且 Deleted=false 的邮件，不含 Deleted=true）。
	allRes := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeAll,
		SkipStarred: true,
		Now:         now,
	})
	if allRes.TotalCount != 7 {
		t.Fatalf("CleanupModeAll 命中数错误: got %d, want 7", allRes.TotalCount)
	}
	for _, c := range allRes.Candidates {
		if c.Message.Deleted {
			t.Fatalf("CleanupModeAll 不应包含已删除邮件: %s", c.Message.ID)
		}
	}

	// 6. CleanupModeTrashSpam：仅命中 Deleted / RoleTrash / RoleSpam。
	trashRes := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeTrashSpam,
		SkipStarred: true,
		Now:         now,
	})
	assertCandidateIDs(t, "CleanupModeTrashSpam", trashRes, []string{
		"a1:deleted-large",
		"a1:trash-role",
		"a1:spam-role",
	})

	// 7. 未知模式返回空结果。
	unknownRes := FilterCleanupCandidates(messages, CleanupFilter{
		Mode: CleanupMode("unknown"),
		Now:  now,
	})
	if unknownRes.TotalCount != 0 {
		t.Fatalf("未知模式应返回空结果: got %d", unknownRes.TotalCount)
	}
}

func TestCleanupTimeThresholds(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	messages := []Message{
		{ID: "d-10", AccountID: "a1", Date: now.AddDate(0, 0, -10)},
		{ID: "d-30-exact", AccountID: "a1", Date: now.AddDate(0, 0, -30)}, // 恰好等于 cutoff，不算早于
		{ID: "d-31", AccountID: "a1", Date: now.AddDate(0, 0, -31)},
		{ID: "d-95", AccountID: "a1", Date: now.AddDate(0, 0, -95)},
		{ID: "d-400", AccountID: "a1", Date: now.AddDate(0, 0, -400)},
		{ID: "d-zero", AccountID: "a1", Date: time.Time{}}, // 零时间
	}

	// OlderThanDays=0：不限时间（包含所有未删除邮件，含零时间）。
	res0 := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:          CleanupModeAll,
		OlderThanDays: 0,
		Now:           now,
	})
	if res0.TotalCount != 6 {
		t.Fatalf("OlderThanDays=0 应命中全部 6 封: got %d", res0.TotalCount)
	}

	// OlderThanDays=30：命中 31/95/400 天前，排除 10/30(exact)/零时间。
	res30 := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:          CleanupModeAll,
		OlderThanDays: 30,
		Now:           now,
	})
	assertCandidateIDs(t, "OlderThanDays=30", res30, []string{"d-400", "d-95", "d-31"})

	// OlderThanDays=90：命中 95/400 天前。
	res90 := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:          CleanupModeAll,
		OlderThanDays: 90,
		Now:           now,
	})
	assertCandidateIDs(t, "OlderThanDays=90", res90, []string{"d-400", "d-95"})

	// OlderThanDays=365：仅命中 400 天前。
	res365 := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:          CleanupModeAll,
		OlderThanDays: 365,
		Now:           now,
	})
	assertCandidateIDs(t, "OlderThanDays=365", res365, []string{"d-400"})

	// Now 为零值时自动回退 time.Now()。
	realNowMsgs := []Message{
		{ID: "old-real", AccountID: "a1", Date: time.Now().AddDate(-2, 0, 0)},
		{ID: "new-real", AccountID: "a1", Date: time.Now().Add(-time.Hour)},
	}
	resDefaultNow := FilterCleanupCandidates(realNowMsgs, CleanupFilter{
		Mode:          CleanupModeAll,
		OlderThanDays: 365,
	})
	assertCandidateIDs(t, "Now 默认取当前时间", resDefaultNow, []string{"old-real"})
}

func TestCleanupSkipStarredAndAccountFilter(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	messages := []Message{
		{ID: "a1:star", AccountID: "a1", Date: now.AddDate(0, 0, -50), Starred: true, BodyText: strings.Repeat("x", 200)},
		{ID: "a1:norm", AccountID: "a1", Date: now.AddDate(0, 0, -50), Starred: false, BodyText: strings.Repeat("x", 100)},
		{ID: "a2:star", AccountID: "a2", Date: now.AddDate(0, 0, -50), Starred: true, BodyText: strings.Repeat("x", 300)},
		{ID: "a2:norm", AccountID: "a2", Date: now.AddDate(0, 0, -50), Starred: false, BodyText: strings.Repeat("x", 50)},
	}

	// 1. 全部账号 + SkipStarred=true：仅返回非星标邮件。
	resSkip := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeAll,
		SkipStarred: true,
		Now:         now,
	})
	assertCandidateIDs(t, "SkipStarred=true", resSkip, []string{"a1:norm", "a2:norm"})

	// 2. 全部账号 + SkipStarred=false：包含星标邮件。
	resKeep := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeAll,
		SkipStarred: false,
		Now:         now,
	})
	assertCandidateIDs(t, "SkipStarred=false", resKeep, []string{"a2:star", "a1:star", "a1:norm", "a2:norm"})

	// 3. 指定账号 a1 + SkipStarred=false。
	resAcct := FilterCleanupCandidates(messages, CleanupFilter{
		AccountID:   "a1",
		Mode:        CleanupModeAll,
		SkipStarred: false,
		Now:         now,
	})
	assertCandidateIDs(t, "AccountID=a1", resAcct, []string{"a1:star", "a1:norm"})
}

func TestCleanupDedupAndSorting(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	messages := []Message{
		{
			ID:        "same-size-newer",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -10),
			BodyText:  strings.Repeat("a", 500),
		},
		{
			ID:        "same-size-older",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -40),
			BodyText:  strings.Repeat("b", 500),
		},
		{
			ID:        "biggest",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -2),
			BodyText:  strings.Repeat("c", 100),
			Attachments: []Attachment{
				{ID: "att1", Size: 3 << 20},
				{ID: "att2", Size: 1 << 20},
			},
			HasAttach: true,
		},
		// 重复 ID 应被去重，不重复计入汇总。
		{
			ID:        "biggest",
			AccountID: "a1",
			Date:      now.AddDate(0, 0, -2),
			BodyText:  strings.Repeat("c", 100),
			Attachments: []Attachment{
				{ID: "att1", Size: 3 << 20},
				{ID: "att2", Size: 1 << 20},
			},
			HasAttach: true,
		},
	}

	summary := FilterCleanupCandidates(messages, CleanupFilter{
		Mode:        CleanupModeAll,
		SkipStarred: true,
		Now:         now,
	})

	// 排序应为：biggest (最大) -> same-size-older (同体积更旧) -> same-size-newer (同体积较新)。
	assertCandidateIDs(t, "去重与排序", summary, []string{
		"biggest",
		"same-size-older",
		"same-size-newer",
	})

	wantBigBytes := int64(1024 + 100 + (4 << 20))
	wantSmallBytes := int64(1024 + 500)
	wantTotalBytes := wantBigBytes + wantSmallBytes*2

	if summary.TotalCount != 3 {
		t.Fatalf("TotalCount 错误: got %d, want 3", summary.TotalCount)
	}
	if summary.TotalBytes != wantTotalBytes {
		t.Fatalf("TotalBytes 错误: got %d, want %d", summary.TotalBytes, wantTotalBytes)
	}
	if summary.TotalAttaches != 2 {
		t.Fatalf("TotalAttaches 错误: got %d, want 2", summary.TotalAttaches)
	}
	if summary.Candidates[0].AttachBytes != 4<<20 || summary.Candidates[0].AttachCount != 2 {
		t.Fatalf("候选项附件统计错误: got bytes=%d count=%d",
			summary.Candidates[0].AttachBytes, summary.Candidates[0].AttachCount)
	}
}

func TestLocalStorageInspectAndClearLogs(t *testing.T) {
	// 1. 空目录与不存在目录应安全返回零值，不报错。
	if st := InspectLocalStorage(""); st != (LocalStorageStats{}) {
		t.Fatalf("空路径应返回零值: got %+v", st)
	}
	missingDir := filepath.Join(t.TempDir(), "not-exists")
	if st := InspectLocalStorage(missingDir); st != (LocalStorageStats{}) {
		t.Fatalf("不存在目录应返回零值: got %+v", st)
	}
	if freed, err := ClearLocalLogs(missingDir); err != nil || freed != 0 {
		t.Fatalf("清理不存在目录应返回 0, nil: got freed=%d err=%v", freed, err)
	}

	// 2. 构造 cache/ 与 logs/ 文件，验证统计精度。
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache")
	cacheSub := filepath.Join(cacheDir, "nested")
	logsDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(cacheSub, 0o700); err != nil {
		t.Fatalf("创建 cache 子目录失败: %v", err)
	}
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatalf("创建 logs 目录失败: %v", err)
	}

	writeTestFile(t, filepath.Join(cacheDir, "a1.json"), 1200)
	writeTestFile(t, filepath.Join(cacheSub, "a2.json"), 800)

	// 初始化活跃日志，模拟正在写入的 plume.log 与历史滚动日志。
	activeLogPath := filepath.Join(logsDir, "plume.log")
	logger, err := applog.Init(applog.Options{
		FilePath:     activeLogPath,
		MaxFileBytes: 1 << 20,
		MaxBackups:   3,
	})
	if err != nil {
		t.Fatalf("初始化 applog 失败: %v", err)
	}
	t.Cleanup(func() {
		applog.Close()
		_ = logger.Close()
	})

	if _, err := logger.Write([]byte(strings.Repeat("L", 300))); err != nil {
		t.Fatalf("写入活跃日志失败: %v", err)
	}
	writeTestFile(t, filepath.Join(logsDir, "plume.log.1"), 500)
	writeTestFile(t, filepath.Join(logsDir, "plume.log.2"), 700)

	stats := InspectLocalStorage(root)
	if stats.CacheFiles != 2 || stats.CacheBytes != 2000 {
		t.Fatalf("缓存统计错误: got files=%d bytes=%d, want 2 / 2000", stats.CacheFiles, stats.CacheBytes)
	}
	if stats.LogFiles != 3 || stats.LogBytes != 1500 {
		t.Fatalf("日志统计错误: got files=%d bytes=%d, want 3 / 1500", stats.LogFiles, stats.LogBytes)
	}
	if stats.TotalBytes != 3500 {
		t.Fatalf("总占用统计错误: got %d, want 3500", stats.TotalBytes)
	}

	// 3. 执行 ClearLocalLogs：旧备份日志被删除，当前活跃日志保留但清零，缓存不受影响。
	freed, err := ClearLocalLogs(root)
	if err != nil {
		t.Fatalf("ClearLocalLogs 返回错误: %v", err)
	}
	if freed != 1500 {
		t.Fatalf("释放字节数错误: got %d, want 1500", freed)
	}

	// 活跃日志文件应保留且已清零。
	activeInfo, err := os.Stat(activeLogPath)
	if err != nil {
		t.Fatalf("活跃日志文件应被保留: %v", err)
	}
	if activeInfo.Size() != 0 {
		t.Fatalf("活跃日志文件应被清零: got size=%d", activeInfo.Size())
	}

	// 历史备份日志应已被删除。
	for _, oldName := range []string{"plume.log.1", "plume.log.2"} {
		if _, err := os.Stat(filepath.Join(logsDir, oldName)); !os.IsNotExist(err) {
			t.Fatalf("旧日志文件 %s 应已被删除: err=%v", oldName, err)
		}
	}

	// 再次巡检确认缓存未受影响且日志占用归零。
	after := InspectLocalStorage(root)
	if after.CacheFiles != 2 || after.CacheBytes != 2000 {
		t.Fatalf("清理日志不应影响缓存: got %+v", after)
	}
	if after.LogBytes != 0 || after.LogFiles != 1 {
		t.Fatalf("清理后日志统计异常: got %+v", after)
	}
}

// 编译期验证 PermanentDeleter 接口签名符合预期。
type stubPermanentDeleter struct{}

func (stubPermanentDeleter) PermanentDelete(ctx context.Context, remoteID string) error {
	return nil
}

var _ PermanentDeleter = stubPermanentDeleter{}

func writeTestFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o600); err != nil {
		t.Fatalf("写入测试文件失败 (%s): %v", path, err)
	}
}

func assertCandidateIDs(t *testing.T, label string, summary CleanupSummary, wantIDs []string) {
	t.Helper()
	if len(summary.Candidates) != len(wantIDs) {
		got := make([]string, 0, len(summary.Candidates))
		for _, c := range summary.Candidates {
			got = append(got, c.Message.ID)
		}
		t.Fatalf("%s 命中数量不符: got %v (%d), want %v (%d)", label, got, len(got), wantIDs, len(wantIDs))
	}
	for i, want := range wantIDs {
		if got := summary.Candidates[i].Message.ID; got != want {
			t.Fatalf("%s 第 %d 项不符: got %q, want %q", label, i, got, want)
		}
	}
}

type batchStubProvider struct {
	incrementalStubProvider
	mu            sync.Mutex
	permBatchCall int
	permBatchIDs  []string
	trashBatchCnt int
	trashBatchIDs []string
	clearCalls    []struct {
		folder    string
		permanent bool
	}
	clearResult int
}

func (p *batchStubProvider) PermanentDeleteBatch(_ context.Context, remoteIDs []string, onChunkDone func([]string)) error {
	p.mu.Lock()
	p.permBatchCall++
	p.permBatchIDs = append(p.permBatchIDs, remoteIDs...)
	p.mu.Unlock()
	if onChunkDone != nil {
		onChunkDone(remoteIDs)
	}
	return nil
}

func (p *batchStubProvider) TrashBatch(_ context.Context, remoteIDs []string, onChunkDone func([]string)) error {
	p.mu.Lock()
	p.trashBatchCnt++
	p.trashBatchIDs = append(p.trashBatchIDs, remoteIDs...)
	p.mu.Unlock()
	if onChunkDone != nil {
		onChunkDone(remoteIDs)
	}
	return nil
}

func (p *batchStubProvider) ClearFolderAll(_ context.Context, folderID string, permanent bool) (int, error) {
	p.mu.Lock()
	p.clearCalls = append(p.clearCalls, struct {
		folder    string
		permanent bool
	}{folder: folderID, permanent: permanent})
	res := p.clearResult
	p.mu.Unlock()
	return res, nil
}

// TestBatchDeleteAndClearFolderAllMessages 验证：
// 1. groupRemoteIDsByBox 按文件夹聚合且去重；
// 2. PermanentDeleteMessagesBatch / TrashMessagesBatch 走单次批量通道而非逐封串行，且多账号并发正确落盘；
// 3. ClearFolderAllMessages 严禁清空收件箱，对非收件箱目录支持移至废纸篓与彻底清空并清零计数与分页游标。
func TestBatchDeleteAndClearFolderAllMessages(t *testing.T) {
	// 1. 分组去重校验
	order, byBox, err := groupRemoteIDsByBox([]string{"INBOX\x001", "JIRA\x008", "INBOX\x002", "INBOX\x001", "JIRA\x009"})
	if err != nil {
		t.Fatalf("groupRemoteIDsByBox unexpected err: %v", err)
	}
	if len(order) != 2 || order[0] != "INBOX" || order[1] != "JIRA" || len(byBox["INBOX"]) != 2 || len(byBox["JIRA"]) != 2 {
		t.Fatalf("groupRemoteIDsByBox 分组异常: order=%v byBox=%+v", order, byBox)
	}

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Close()

	acctA := AccountConfig{ID: "acct-a", Email: "a@example.com", Provider: ProviderIMAP}
	acctB := AccountConfig{ID: "acct-b", Email: "b@example.com", Provider: Provider163}
	provA := &batchStubProvider{clearResult: 120}
	provB := &batchStubProvider{clearResult: 30}
	now := time.Now()

	eng.mu.Lock()
	eng.accounts = []AccountConfig{acctA, acctB}
	eng.providers[acctA.ID] = provA
	eng.providers[acctB.ID] = provB
	eng.folders[acctA.ID] = []Folder{
		{ID: "INBOX", AccountID: acctA.ID, Name: "收件箱", Role: RoleInbox, Total: 5, Unread: 1},
		{ID: "宣传邮件", AccountID: acctA.ID, Name: "宣传邮件", Role: RoleCustom, Total: 120, Unread: 3},
		{ID: "已删除", AccountID: acctA.ID, Name: "已删除", Role: RoleTrash, Total: 2},
	}
	eng.folders[acctB.ID] = []Folder{
		{ID: "INBOX", AccountID: acctB.ID, Name: "收件箱", Role: RoleInbox},
		{ID: "Trash", AccountID: acctB.ID, Name: "已删除", Role: RoleTrash},
	}
	eng.messages[acctA.ID] = []Message{
		{ID: "a:1", AccountID: acctA.ID, RemoteID: "INBOX\x001", MessageID: "<a1@ex>", FolderRole: RoleInbox, FolderIDs: []string{"INBOX"}, Date: now},
		{ID: "a:2", AccountID: acctA.ID, RemoteID: "INBOX\x002", MessageID: "<a2@ex>", FolderRole: RoleInbox, FolderIDs: []string{"INBOX"}, Date: now},
		{ID: "a:p1", AccountID: acctA.ID, RemoteID: "宣传邮件\x0010", MessageID: "<ap1@ex>", FolderRole: RoleCustom, FolderIDs: []string{"宣传邮件"}, Date: now},
		{ID: "a:p2", AccountID: acctA.ID, RemoteID: "宣传邮件\x0011", MessageID: "<ap2@ex>", FolderRole: RoleCustom, FolderIDs: []string{"宣传邮件"}, Date: now},
		{ID: "a:t1", AccountID: acctA.ID, RemoteID: "已删除\x0099", MessageID: "<at1@ex>", Deleted: true, FolderRole: RoleTrash, FolderIDs: []string{"已删除"}, Date: now},
	}
	eng.messages[acctB.ID] = []Message{
		{ID: "b:1", AccountID: acctB.ID, RemoteID: "Trash\x005", Deleted: true, FolderRole: RoleTrash, FolderIDs: []string{"Trash"}, Date: now},
		{ID: "b:2", AccountID: acctB.ID, RemoteID: "Trash\x006", Deleted: true, FolderRole: RoleTrash, FolderIDs: []string{"Trash"}, Date: now},
	}
	eng.folderPages[acctA.ID+"\x00宣传邮件"] = FolderPageState{TotalMessages: 120, OldestSeq: 70, HasMore: true}
	eng.mu.Unlock()
	if eng.db != nil {
		_ = eng.db.UpsertMessages(eng.AllMessages())
	}

	// 2. 多账号并发批量彻底删除（3 封跨越 2 账号 -> 每个账号各仅调 1 次批量方法）
	var lastProg int
	done, fail := eng.PermanentDeleteMessagesBatch(context.Background(), []Message{
		{ID: "a:t1", AccountID: acctA.ID, RemoteID: "已删除\x0099"},
		{ID: "b:1", AccountID: acctB.ID, RemoteID: "Trash\x005"},
		{ID: "b:2", AccountID: acctB.ID, RemoteID: "Trash\x006"},
	}, func(cur int) {
		lastProg = cur
	})
	if done != 3 || fail != 0 || lastProg != 3 {
		t.Fatalf("批量彻底删除统计异常: done=%d fail=%d prog=%d", done, fail, lastProg)
	}
	if provA.permBatchCall != 1 || provB.permBatchCall != 1 {
		t.Fatalf("每账号应只调用 1 次批量彻底删除，实际 provA=%d provB=%d", provA.permBatchCall, provB.permBatchCall)
	}

	// 3. 批量移至废纸篓（单次批量调用并登记 pendingMove）
	done, fail, touched := eng.TrashMessagesBatch(context.Background(), []Message{
		{ID: "a:1", AccountID: acctA.ID, RemoteID: "INBOX\x001", MessageID: "<a1@ex>", FolderIDs: []string{"INBOX"}},
		{ID: "a:2", AccountID: acctA.ID, RemoteID: "INBOX\x002", MessageID: "<a2@ex>", FolderIDs: []string{"INBOX"}},
	}, nil)
	if done != 2 || fail != 0 || len(touched) != 1 || provA.trashBatchCnt != 1 {
		t.Fatalf("批量移至废纸篓异常: done=%d fail=%d touched=%v calls=%d", done, fail, touched, provA.trashBatchCnt)
	}
	if !eng.HasPendingMoveInFolder(acctA.ID, "已删除") {
		t.Fatal("批量移至废纸篓后应登记废纸篓目录 pendingMove 保护")
	}

	// 4. ClearFolderAllMessages 严禁清空收件箱
	if _, err := eng.ClearFolderAllMessages(context.Background(), acctA.ID, "INBOX", false); err == nil {
		t.Fatal("ClearFolderAllMessages 必须拒绝清空 INBOX")
	}

	// 5. 清空自定义目录「宣传邮件」全部移至废纸篓
	verBeforeClear := eng.DataVersion()
	n, err := eng.ClearFolderAllMessages(context.Background(), acctA.ID, "宣传邮件", false)
	if err != nil || n != 120 {
		t.Fatalf("清空「宣传邮件」至废纸篓失败: n=%d err=%v", n, err)
	}
	if eng.DataVersion() <= verBeforeClear {
		t.Fatalf("清空文件夹后应递增 DataVersion: before=%d after=%d", verBeforeClear, eng.DataVersion())
	}
	if ps := eng.FolderPage(acctA.ID, "宣传邮件"); ps.TotalMessages != 0 || ps.HasMore {
		t.Fatalf("清空目录后分页状态应清零，实际=%+v", ps)
	}
	for _, f := range eng.FoldersFor(acctA.ID) {
		if f.ID == "宣传邮件" {
			if f.Unread != 0 || f.Total != 0 || f.LastSyncedAt.IsZero() {
				t.Fatalf("清空目录后内存文件夹计数与同步态应归零并标记已同步，实际=%+v", f)
			}
		}
	}
	if dbFolders, _, err := eng.db.LoadAccountCache(acctA.ID); err != nil {
		t.Fatalf("读取持久化文件夹失败: %v", err)
	} else {
		for _, f := range dbFolders {
			if f.ID == "宣传邮件" && (f.Unread != 0 || f.Total != 0 || f.LastSyncedAt.IsZero()) {
				t.Fatalf("清空目录后 SQLite 文件夹计数与同步态应持久化归零，实际=%+v", f)
			}
		}
	}
	for _, m := range eng.AllMessages() {
		if m.ID == "a:p1" || m.ID == "a:p2" {
			if !m.Deleted || m.FolderRole != RoleTrash {
				t.Fatalf("移至废纸篓后邮件 %s 应处于废纸篓状态，实际=%+v", m.ID, m)
			}
		}
	}

	// 6. 彻底清空「已删除」废纸篓
	if _, err := eng.ClearFolderAllMessages(context.Background(), acctA.ID, "已删除", true); err != nil {
		t.Fatalf("彻底清空废纸篓失败: %v", err)
	}
	for _, m := range eng.AllMessages() {
		if m.AccountID == acctA.ID && m.FolderRole == RoleTrash {
			t.Fatalf("彻底清空废纸篓后不应残留废纸篓邮件: %+v", m)
		}
	}
}

// TestDeleteAndSyncUpdateFolderUnreadPersisted 验证：
// 1. 垃圾邮件全选移至废纸篓后，内存与 SQLite 中的垃圾邮件文件夹未读数与总数均立即归零；
// 2. 批量彻底删除与单封移至废纸篓同样同步扣减源文件夹未读计数并持久化；
// 3. 单目录同步远端返回空文件夹（无全量 Folders）时，自动将过期 Folder.Unread 校准清零；
// 4. IMAPProvider.invalidateFolderCache 清除文件夹缓存时间戳，避免写后同步回放旧 UNSEEN。
func TestDeleteAndSyncUpdateFolderUnreadPersisted(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	acct := AccountConfig{ID: "acct-gmail", Provider: ProviderGmail, Label: "Gmail", Email: "demo@gmail.com"}
	if err := st.SaveJSON("accounts.json", []AccountConfig{acct}); err != nil {
		t.Fatalf("save accounts failed: %v", err)
	}

	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	now := time.Now()
	prov := &batchStubProvider{
		incrementalStubProvider: incrementalStubProvider{
			syncFn: func(_ context.Context, opts SyncOptions) (*SyncResult, error) {
				// 模拟单目录同步远端已空且未返回全量 Folders
				return &SyncResult{
					Messages:      nil,
					SyncedAt:      now.Add(time.Minute),
					TotalMessages: 0,
					HasMore:       false,
					UIDValidity:   2026,
				}, nil
			},
		},
	}

	initFolders := []Folder{
		{ID: "INBOX", AccountID: acct.ID, Name: "收件箱", Role: RoleInbox, Unread: 1, Total: 1, LastSyncedAt: now},
		{ID: "[Gmail]/Spam", AccountID: acct.ID, Name: "垃圾邮件", Role: RoleSpam, Unread: 3, Total: 3, LastSyncedAt: now},
		{ID: "工作邮件", AccountID: acct.ID, Name: "工作邮件", Role: RoleCustom, Unread: 2, Total: 2, LastSyncedAt: now},
		{ID: "空目录", AccountID: acct.ID, Name: "空目录", Role: RoleCustom, Unread: 4, Total: 4},
		{ID: "[Gmail]/Trash", AccountID: acct.ID, Name: "已删除", Role: RoleTrash, Unread: 0, Total: 0},
	}
	initMsgs := []Message{
		{ID: "g:s1", AccountID: acct.ID, RemoteID: "[Gmail]/Spam\x001", Unread: true, FolderRole: RoleSpam, FolderIDs: []string{"[Gmail]/Spam"}, Date: now},
		{ID: "g:s2", AccountID: acct.ID, RemoteID: "[Gmail]/Spam\x002", Unread: true, FolderRole: RoleSpam, FolderIDs: []string{"[Gmail]/Spam"}, Date: now},
		{ID: "g:s3", AccountID: acct.ID, RemoteID: "[Gmail]/Spam\x003", Unread: true, FolderRole: RoleSpam, FolderIDs: []string{"[Gmail]/Spam"}, Date: now},
		{ID: "g:w1", AccountID: acct.ID, RemoteID: "工作邮件\x001", Unread: true, FolderRole: RoleCustom, FolderIDs: []string{"工作邮件"}, Date: now},
		{ID: "g:w2", AccountID: acct.ID, RemoteID: "工作邮件\x002", Unread: true, FolderRole: RoleCustom, FolderIDs: []string{"工作邮件"}, Date: now},
		{ID: "g:i1", AccountID: acct.ID, RemoteID: "INBOX\x001", Unread: true, FolderRole: RoleInbox, FolderIDs: []string{"INBOX"}, Date: now},
	}
	if err := eng.db.ApplySyncBatch(acct.ID, initFolders, true, nil, nil); err != nil {
		t.Fatalf("seed folders failed: %v", err)
	}
	if err := eng.db.UpsertMessages(initMsgs); err != nil {
		t.Fatalf("seed messages failed: %v", err)
	}
	eng.mu.Lock()
	eng.accounts = []AccountConfig{acct}
	eng.providers[acct.ID] = prov
	eng.folders[acct.ID] = append([]Folder(nil), initFolders...)
	eng.messages[acct.ID] = append([]Message(nil), initMsgs...)
	eng.mu.Unlock()

	findFolder := func(e *Engine, fid string) Folder {
		for _, f := range e.FoldersFor(acct.ID) {
			if f.ID == fid {
				return f
			}
		}
		t.Fatalf("未找到文件夹 %s", fid)
		return Folder{}
	}

	// 1. 全选删除垃圾邮件（批量移至废纸篓）
	done, fail, _ := eng.TrashMessagesBatch(context.Background(), initMsgs[:3], nil)
	if done != 3 || fail != 0 {
		t.Fatalf("TrashMessagesBatch 失败: done=%d fail=%d", done, fail)
	}
	if spam := findFolder(eng, "[Gmail]/Spam"); spam.Unread != 0 || spam.Total != 0 {
		t.Fatalf("垃圾邮件全部删除后内存文件夹计数应归零，实际 unread=%d total=%d", spam.Unread, spam.Total)
	}

	// 2. 批量彻底删除「工作邮件」全部未读邮件
	done, fail = eng.PermanentDeleteMessagesBatch(context.Background(), initMsgs[3:5], nil)
	if done != 2 || fail != 0 {
		t.Fatalf("PermanentDeleteMessagesBatch 失败: done=%d fail=%d", done, fail)
	}
	if work := findFolder(eng, "工作邮件"); work.Unread != 0 || work.Total != 0 {
		t.Fatalf("工作邮件全部彻底删除后计数应归零，实际 unread=%d total=%d", work.Unread, work.Total)
	}

	// 3. 单封移至废纸篓（INBOX）
	if err := eng.Trash(context.Background(), acct.ID, "INBOX\x001"); err != nil {
		t.Fatalf("Trash INBOX failed: %v", err)
	}
	if inbox := findFolder(eng, "INBOX"); inbox.Unread != 0 || inbox.Total != 0 {
		t.Fatalf("INBOX 单封删除后计数应归零，实际 unread=%d total=%d", inbox.Unread, inbox.Total)
	}

	// 4. 单目录同步发现远端为空目录（无 Folders 返回），校准旧 Unread=4 归零
	if _, err := eng.SyncAccount(context.Background(), acct.ID, SyncOptions{FolderID: "空目录"}); err != nil {
		t.Fatalf("SyncAccount 空目录 failed: %v", err)
	}
	if emptyDir := findFolder(eng, "空目录"); emptyDir.Unread != 0 || emptyDir.Total != 0 {
		t.Fatalf("单目录同步为空后 Unread/Total 应归零，实际 unread=%d total=%d", emptyDir.Unread, emptyDir.Total)
	}

	// 5. 关闭并重启新 Engine，验证 SQLite 持久化后的文件夹未读数全部保持归零
	eng.Close()
	eng2, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine reload failed: %v", err)
	}
	defer eng2.Close()
	for _, fid := range []string{"[Gmail]/Spam", "工作邮件", "INBOX", "空目录"} {
		if f := findFolder(eng2, fid); f.Unread != 0 {
			t.Fatalf("重启从 SQLite 加载后文件夹 %s 未读数应为 0，实际=%d", fid, f.Unread)
		}
	}

	// 6. 验证 IMAPProvider.invalidateFolderCache 清除缓存时间戳
	imapProv := NewIMAPProvider(acct, AccountSecrets{})
	imapProv.foldersMu.Lock()
	imapProv.cachedFolders = initFolders
	imapProv.foldersAt = time.Now()
	imapProv.foldersMu.Unlock()
	imapProv.invalidateFolderCache()
	imapProv.foldersMu.Lock()
	gotAt := imapProv.foldersAt
	imapProv.foldersMu.Unlock()
	if !gotAt.IsZero() {
		t.Fatalf("invalidateFolderCache 应清空 foldersAt，实际=%v", gotAt)
	}
}
