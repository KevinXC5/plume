package mail

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/KevinXC5/plume/internal/applog"
)

const (
	// defaultMessageHeaderBytes 单封邮件的基础信头与元数据估算开销（1 KiB）。
	defaultMessageHeaderBytes int64 = 1024
	// defaultLargeCleanupMinBytes CleanupModeLarge 未指定阈值时的默认下限（1 MiB）。
	defaultLargeCleanupMinBytes int64 = 1 << 20
)

// LocalStorageStats 描述数据目录下本地缓存与日志文件的磁盘占用情况。
type LocalStorageStats struct {
	CacheBytes int64
	LogBytes   int64
	TotalBytes int64
	CacheFiles int
	LogFiles   int
}

// InspectLocalStorage 统计 dataDir 下 cache/ 与 logs/ 目录的文件数及字节数。
// 若目录不存在或不可访问，安全跳过并返回零值统计，不返回错误。
func InspectLocalStorage(dataDir string) LocalStorageStats {
	root := strings.TrimSpace(dataDir)
	if root == "" {
		return LocalStorageStats{}
	}
	return InspectLocalStorageDirs(filepath.Join(root, "cache"), filepath.Join(root, "logs"))
}

// InspectLocalStorageDirs 分别统计独立的缓存目录与日志目录占用情况（适配配置/缓存/日志分离的平台标准目录）。
// 当 logsDir 位于 cacheDir 内部（例如 Windows 的 %LocalAppData%\Plume\logs）时，自动跳过 logsDir 子树避免重复计入缓存。
func InspectLocalStorageDirs(cacheDir, logsDir string) LocalStorageStats {
	cacheDir = strings.TrimSpace(cacheDir)
	logsDir = strings.TrimSpace(logsDir)

	var cacheBytes, logBytes int64
	var cacheFiles, logFiles int
	if cacheDir != "" {
		cacheBytes, cacheFiles = inspectDirUsage(cacheDir, logsDir)
	}
	if logsDir != "" {
		logBytes, logFiles = inspectDirUsage(logsDir, "")
	}
	return LocalStorageStats{
		CacheBytes: cacheBytes,
		LogBytes:   logBytes,
		TotalBytes: cacheBytes + logBytes,
		CacheFiles: cacheFiles,
		LogFiles:   logFiles,
	}
}

// inspectDirUsage 递归统计指定目录下普通文件的总字节数与文件数；skipDir 非空时跳过该子目录。
func inspectDirUsage(dir, skipDir string) (bytes int64, files int) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return 0, 0
	}
	normSkip := normalizePath(skipDir)

	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if normSkip != "" && isSameLocalPath(path, normSkip) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		if sz := fi.Size(); sz > 0 {
			bytes += sz
		}
		files++
		return nil
	})
	return bytes, files
}

// ClearLocalLogs 清理 dataDir/logs 下的旧日志文件并返回本次释放的字节数。
func ClearLocalLogs(dataDir string) (freed int64, err error) {
	root := strings.TrimSpace(dataDir)
	if root == "" {
		return 0, nil
	}
	return ClearLocalLogsDir(filepath.Join(root, "logs"))
}

// ClearLocalLogsDir 清理指定日志目录下的旧日志文件并返回本次释放的字节数。
// 对于当前正在写入的活跃日志文件会保留文件本身并尝试清零；若文件被占用无法删除或截断，则安全跳过不报错。
func ClearLocalLogsDir(logsDir string) (freed int64, err error) {
	logsDir = strings.TrimSpace(logsDir)
	if logsDir == "" {
		return 0, nil
	}

	info, statErr := os.Stat(logsDir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return 0, nil
		}
		return 0, statErr
	}
	if !info.IsDir() {
		return 0, nil
	}

	activeLog := normalizePath(applog.CurrentPath())

	_ = filepath.WalkDir(logsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		fi, infoErr := d.Info()
		if infoErr != nil || !fi.Mode().IsRegular() {
			return nil
		}
		size := fi.Size()

		// 当前正在写入的活跃日志保留文件本身，仅尝试截断清零；失败时静默跳过。
		if activeLog != "" && isSameLocalPath(path, activeLog) {
			if size > 0 {
				if truncErr := os.Truncate(path, 0); truncErr == nil {
					freed += size
				}
			}
			return nil
		}

		// 旧日志文件优先删除；若被其他进程占用（如 Windows 文件锁），降级尝试截断清零，仍失败则跳过不报错。
		if rmErr := os.Remove(path); rmErr == nil {
			if size > 0 {
				freed += size
			}
			return nil
		}
		if size > 0 {
			if truncErr := os.Truncate(path, 0); truncErr == nil {
				freed += size
			}
		}
		return nil
	})

	return freed, nil
}

// normalizePath 将文件路径标准化为清洁绝对路径，便于跨平台比对。
func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return filepath.Clean(abs)
}

// isSameLocalPath 判断两个路径是否指向同一本地文件。
func isSameLocalPath(a, b string) bool {
	na := normalizePath(a)
	nb := normalizePath(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	// 兜底处理符号链接或大小写不敏感文件系统（如 macOS/Windows）。
	ia, errA := os.Stat(na)
	ib, errB := os.Stat(nb)
	if errA == nil && errB == nil {
		return os.SameFile(ia, ib)
	}
	return false
}

// CleanupMode 表示邮件空间清理的筛选模式。
type CleanupMode string

const (
	CleanupModeLarge       CleanupMode = "large"       // 大文件/大邮件
	CleanupModeAttachments CleanupMode = "attachments" // 含附件邮件
	CleanupModeAll         CleanupMode = "all"         // 全部邮件（可结合时间范围）
	CleanupModeTrashSpam   CleanupMode = "trash_spam"  // 废纸篓与垃圾邮件
)

// CleanupFilter 描述邮件空间清理的筛选条件。
type CleanupFilter struct {
	AccountID     string      // "" 表示全部邮箱
	Mode          CleanupMode // 清理模式
	MinSizeBytes  int64       // CleanupModeLarge 时生效，如 1MB/5MB/10MB/20MB（<=0 默认 1MB）
	OlderThanDays int         // 0 表示不限时间；30/90/180/365 表示早于 N 天前
	SkipStarred   bool        // 默认建议 true，跳过红旗/星标重要邮件
	Now           time.Time   // 可选基准时间，零值默认取 time.Now()
}

// CleanupCandidate 描述一封命中清理条件的候选邮件及其体积估算信息。
type CleanupCandidate struct {
	Message        Message
	EstimatedBytes int64
	AttachBytes    int64
	AttachCount    int
}

// CleanupSummary 汇总一次空间清理筛选后的候选邮件列表与占用指标。
type CleanupSummary struct {
	Candidates    []CleanupCandidate
	TotalCount    int
	TotalBytes    int64
	TotalAttaches int
}

// EstimateMessageBytes 综合纯文本正文、HTML 正文与所有附件大小估算单封邮件占用体积，
// 至少包含 1024 字节的基础邮件头开销。
func EstimateMessageBytes(msg Message) (total int64, attachBytes int64) {
	for _, att := range msg.Attachments {
		if att.Size > 0 {
			attachBytes += att.Size
		}
	}
	htmlBytes := int64(len(msg.BodyHTML))
	if msg.BodyHTMLBytes > len(msg.BodyHTML) {
		htmlBytes = int64(msg.BodyHTMLBytes)
	}
	textBytes := int64(len(msg.BodyText))
	if msg.BodyTextBytes > len(msg.BodyText) {
		textBytes = int64(msg.BodyTextBytes)
	}
	bodyBytes := textBytes + htmlBytes
	total = defaultMessageHeaderBytes + bodyBytes + attachBytes
	if total < defaultMessageHeaderBytes {
		total = defaultMessageHeaderBytes
	}
	return total, attachBytes
}

// FilterCleanupCandidates 根据筛选条件从邮件集合中挑选可清理候选，
// 执行按消息 ID 去重、按体积降序（同体积按时间从旧到新）排序并汇总统计指标。
func FilterCleanupCandidates(messages []Message, f CleanupFilter) CleanupSummary {
	if len(messages) == 0 {
		return CleanupSummary{}
	}

	now := f.Now
	if now.IsZero() {
		now = time.Now()
	}

	var cutoff time.Time
	hasAgeLimit := f.OlderThanDays > 0
	if hasAgeLimit {
		cutoff = now.AddDate(0, 0, -f.OlderThanDays)
	}

	minSize := f.MinSizeBytes
	if minSize <= 0 {
		minSize = defaultLargeCleanupMinBytes
	}

	accountFilter := strings.TrimSpace(f.AccountID)
	seen := make(map[string]struct{}, len(messages))
	candidates := make([]CleanupCandidate, 0, len(messages))

	for _, msg := range messages {
		// 按 msg.ID 去重；若未设置 ID 则尝试使用 AccountID+RemoteID，均为空时不误去重。
		dedupKey := msg.ID
		if dedupKey == "" && (msg.AccountID != "" || msg.RemoteID != "") {
			dedupKey = msg.AccountID + "\x00" + msg.RemoteID
		}
		if dedupKey != "" {
			if _, exists := seen[dedupKey]; exists {
				continue
			}
			seen[dedupKey] = struct{}{}
		}

		// 账号范围过滤。
		if accountFilter != "" && msg.AccountID != accountFilter {
			continue
		}

		// 红旗/星标重要邮件保护。
		if f.SkipStarred && msg.Starred {
			continue
		}

		// 时间阈值过滤：仅保留早于 cutoff 且日期有效的邮件。
		if hasAgeLimit {
			if msg.Date.IsZero() || !msg.Date.Before(cutoff) {
				continue
			}
		}

		totalBytes, attachBytes := EstimateMessageBytes(msg)

		// 本地草稿仅存于本机，严禁纳入空间清理候选项以防未发草稿被误删
		if msg.IsLocalDraft() {
			continue
		}

		// 按清理模式筛选。
		switch f.Mode {
		case CleanupModeLarge:
			if msg.Deleted || totalBytes < minSize {
				continue
			}
		case CleanupModeAttachments:
			if msg.Deleted || (!msg.HasAttach && len(msg.Attachments) == 0) {
				continue
			}
		case CleanupModeAll:
			if msg.Deleted {
				continue
			}
		case CleanupModeTrashSpam:
			if !msg.Deleted && msg.FolderRole != RoleTrash && msg.FolderRole != RoleSpam {
				continue
			}
		default:
			continue
		}

		candidates = append(candidates, CleanupCandidate{
			Message:        msg,
			EstimatedBytes: totalBytes,
			AttachBytes:    attachBytes,
			AttachCount:    len(msg.Attachments),
		})
	}

	// 按估算体积降序排列；同体积按邮件日期从旧到新排列，最后按 ID 保底确保顺序确定。
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].EstimatedBytes != candidates[j].EstimatedBytes {
			return candidates[i].EstimatedBytes > candidates[j].EstimatedBytes
		}
		ti, tj := candidates[i].Message.Date, candidates[j].Message.Date
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return candidates[i].Message.ID < candidates[j].Message.ID
	})

	summary := CleanupSummary{
		Candidates: candidates,
		TotalCount: len(candidates),
	}
	for _, c := range candidates {
		summary.TotalBytes += c.EstimatedBytes
		summary.TotalAttaches += c.AttachCount
	}
	return summary
}

// PermanentDeleter 由支持从服务器彻底永久删除邮件（跳过废纸篓直接销毁）的 Provider 实现。
type PermanentDeleter interface {
	PermanentDelete(ctx context.Context, remoteID string) error
}
