package control

import (
	"time"

	"github.com/KevinXC5/plume/internal/mail"
)

const runtimeFileName = "plume.run.json"

// RuntimeInfo 写入数据目录下的 plume.run.json（权限 0600），供 CLI 定位并鉴权运行中的 Plume 实例。
type RuntimeInfo struct {
	PID       int    `json:"pid"`
	Addr      string `json:"addr"`
	Token     string `json:"token"`
	Mode      string `json:"mode"`
	Version   string `json:"version"`
	StartedAt int64  `json:"startedAt"`
}

// StatusResponse 描述运行中 Plume 本地控制服务的状态概况。
type StatusResponse struct {
	Running        bool   `json:"running"`
	PID            int    `json:"pid"`
	Version        string `json:"version"`
	Mode           string `json:"mode"`
	Addr           string `json:"addr"`
	AccountCount   int    `json:"accountCount"`
	CachedMessages int    `json:"cachedMessages"`
	RuleCount      int    `json:"ruleCount"`
}

// AccountItem 对外暴露的脱敏账号信息（严禁包含任何密码、授权码或 OAuth 令牌）。
type AccountItem struct {
	ID          string    `json:"id"`
	Provider    string    `json:"provider"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName,omitempty"`
	Label       string    `json:"label,omitempty"`
	IsDefault   bool      `json:"isDefault,omitempty"`
	LastSyncAt  time.Time `json:"lastSyncAt,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
}

// FolderItem 描述单个邮箱账号的文件夹及分页缓存进度，便于 AI 判断是否需要先执行全量同步。
type FolderItem struct {
	ID           string    `json:"id"`
	AccountID    string    `json:"accountId"`
	AccountEmail string    `json:"accountEmail"`
	Name         string    `json:"name"`
	Role         string    `json:"role"`
	Unread       int       `json:"unread"`
	Total        int       `json:"total"`
	RemoteTotal  uint32    `json:"remoteTotal,omitempty"`
	LoadedCount  int       `json:"loadedCount"`
	HasMore      bool      `json:"hasMore"`
	LastSyncedAt time.Time `json:"lastSyncedAt,omitempty"`
}

// MessageSummary 面向 AI 批处理设计的精简邮件元数据（不含 HTML/大段正文，降低上下文消耗）。
type MessageSummary struct {
	ID          string    `json:"id"`
	RemoteID    string    `json:"remoteId"`
	ThreadID    string    `json:"threadId,omitempty"`
	AccountID   string    `json:"accountId"`
	Account     string    `json:"account"`
	FolderRole  string    `json:"folderRole"`
	FolderIDs   []string  `json:"folderIds,omitempty"`
	FromName    string    `json:"fromName,omitempty"`
	FromEmail   string    `json:"fromEmail"`
	To          []string  `json:"to,omitempty"`
	Subject     string    `json:"subject"`
	Snippet     string    `json:"snippet,omitempty"`
	Date        time.Time `json:"date"`
	Unread      bool      `json:"unread"`
	Starred     bool      `json:"starred"`
	Archived    bool      `json:"archived"`
	Deleted     bool      `json:"deleted"`
	HasAttach   bool      `json:"hasAttach"`
	Attachments []string  `json:"attachments,omitempty"`
}

// MessageListResponse 表示邮件列表或搜索结果分页响应。
type MessageListResponse struct {
	Total    int              `json:"total"`
	Offset   int              `json:"offset"`
	Limit    int              `json:"limit"`
	Messages []MessageSummary `json:"messages"`
}

// MessageDetail 表示单封邮件按需读取的纯文本正文详情。
type MessageDetail struct {
	MessageSummary
	Cc           []string `json:"cc,omitempty"`
	BodyText     string   `json:"bodyText"`
	BodyChars    int      `json:"bodyChars"`
	Truncated    bool     `json:"truncated"`
	FetchedNow   bool     `json:"fetchedNow,omitempty"`
	BodyMissing  bool     `json:"bodyMissing,omitempty"`
	HasHTML      bool     `json:"hasHtml,omitempty"`
}

// SyncRequest 控制邮件同步范围与模式（支持增量刷新与全量拉齐历史邮件）。
type SyncRequest struct {
	Account    string `json:"account,omitempty"`
	Folder     string `json:"folder,omitempty"`
	All        bool   `json:"all,omitempty"`
	AllFolders bool   `json:"allFolders,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

// SyncResponse 返回同步结果统计。
type SyncResponse struct {
	Mode          string   `json:"mode"` // "incremental" | "full"
	Synced        int      `json:"synced"`
	Total         int      `json:"total,omitempty"`
	Fetched       int      `json:"fetched,omitempty"`
	Reused        int      `json:"reused,omitempty"`
	FoldersSynced int      `json:"foldersSynced"`
	Errors        []string `json:"errors,omitempty"`
}

// ListMessagesQuery 描述邮件列表过滤条件。
type ListMessagesQuery struct {
	Account string
	Folder  string
	Unread  *bool
	Starred *bool
	From    string
	Since   string // YYYY-MM-DD 或 RFC3339
	Before  string // YYYY-MM-DD 或 RFC3339
	Offset  int
	Limit   int
}

// SearchMessagesQuery 描述邮件检索条件。
type SearchMessagesQuery struct {
	Query   string
	Account string
	Folder  string
	Field   string // all | from | to | subject | body | attachment
	Remote  bool
	Limit   int
}

// CreateFolderRequest 创建云端自定义文件夹参数。
type CreateFolderRequest struct {
	Account string `json:"account"`
	Name    string `json:"name"`
}

// RenameFolderRequest 重命名云端自定义文件夹参数。
type RenameFolderRequest struct {
	Account string `json:"account"`
	Folder  string `json:"folder"`
	NewName string `json:"newName"`
}

// MoveMessagesRequest 批量移动邮件参数。
type MoveMessagesRequest struct {
	Account  string   `json:"account,omitempty"`
	ToFolder string   `json:"toFolder"`
	IDs      []string `json:"ids"`
	DryRun   bool     `json:"dryRun,omitempty"`
}

// ArchiveMessagesRequest 批量归档或取消归档参数。
type ArchiveMessagesRequest struct {
	IDs    []string `json:"ids"`
	Undo   bool     `json:"undo,omitempty"`
	DryRun bool     `json:"dryRun,omitempty"`
}

// MarkMessagesRequest 批量标记已读/未读或红旗状态参数。
type MarkMessagesRequest struct {
	IDs     []string `json:"ids"`
	Read    *bool    `json:"read,omitempty"`
	Starred *bool    `json:"starred,omitempty"`
}

// TrashMessagesRequest 批量移至废纸篓参数（仅软删，可原目录还原）。
type TrashMessagesRequest struct {
	IDs    []string `json:"ids"`
	DryRun bool     `json:"dryRun,omitempty"`
}

// RestoreMessagesRequest 从废纸篓还原邮件参数。
type RestoreMessagesRequest struct {
	IDs []string `json:"ids"`
}

// ActionPreviewItem 描述 --dry-run 预演时受影响的邮件摘要。
type ActionPreviewItem struct {
	ID         string `json:"id"`
	Account    string `json:"account"`
	FromEmail  string `json:"fromEmail"`
	Subject    string `json:"subject"`
	TargetInfo string `json:"targetInfo,omitempty"`
}

// ActionResult 描述批量整理动作的执行或预演结果。
type ActionResult struct {
	Action    string              `json:"action"`
	DryRun    bool                `json:"dryRun,omitempty"`
	Matched   int                 `json:"matched"`
	Succeeded int                 `json:"succeeded"`
	Failed    int                 `json:"failed,omitempty"`
	NotFound  []string            `json:"notFound,omitempty"`
	Errors    []string            `json:"errors,omitempty"`
	Preview   []ActionPreviewItem `json:"preview,omitempty"`
}

// AddRuleRequest 新增自动移动分类规则参数。
type AddRuleRequest struct {
	Account          string `json:"account"`
	MatchType        string `json:"matchType"` // "sender" | "subject"
	MatchValue       string `json:"matchValue"`
	MatchDisplayName string `json:"matchDisplayName,omitempty"`
	TargetFolder     string `json:"targetFolder"`
	Name             string `json:"name,omitempty"`
	Apply            bool   `json:"apply,omitempty"`
}

// AddRuleResponse 返回新增规则与可选存量应用统计。
type AddRuleResponse struct {
	Rule         mail.AutoMoveRule `json:"rule"`
	AppliedCount int               `json:"appliedCount,omitempty"`
}

// ToggleRuleRequest 启停规则参数。
type ToggleRuleRequest struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

// RuleIDRequest 单规则操作参数（应用或删除）。
type RuleIDRequest struct {
	ID string `json:"id"`
}

// ApplyRuleResponse 返回规则应用移动的邮件封数。
type ApplyRuleResponse struct {
	RuleID     string `json:"ruleId"`
	MovedCount int    `json:"movedCount"`
}
