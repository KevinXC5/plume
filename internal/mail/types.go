package mail

import (
	"context"
	"strings"
	"time"
)

// ProviderType 表示支持的邮箱服务商/协议类型。
type ProviderType string

const (
	ProviderGmail   ProviderType = "gmail"
	ProviderOutlook ProviderType = "outlook"
	ProviderQQ      ProviderType = "qq"
	Provider163     ProviderType = "163"
	ProviderICloud  ProviderType = "icloud"
	ProviderIMAP    ProviderType = "imap"
	ProviderDemo    ProviderType = "demo"
)

// FolderRole 表示系统标准文件夹角色。
type FolderRole string

const (
	RoleInbox   FolderRole = "inbox"
	RoleStarred FolderRole = "starred"
	RoleSent    FolderRole = "sent"
	RoleDrafts  FolderRole = "drafts"
	RoleArchive FolderRole = "archive"
	RoleTrash   FolderRole = "trash"
	RoleSpam    FolderRole = "spam"
	RoleCustom  FolderRole = "custom"
)

// AccountConfig 描述一个已连接邮箱账号的持久化元数据（不含敏感密码/Token）。
type AccountConfig struct {
	ID            string       `json:"id"`
	Provider      ProviderType `json:"provider"`
	Email         string       `json:"email"`
	DisplayName   string       `json:"displayName"`
	Label         string       `json:"label"`     // 简短分组标签，如 "Gmail" / "QQ" / "163" / "iCloud" / "工作"
	ColorHex      string       `json:"colorHex"`  // 账号标识色，如 "#2563EB"
	IsDefault     bool         `json:"isDefault"` // 是否默认发件账号
	IMAPHost      string       `json:"imapHost,omitempty"`
	IMAPPort      int          `json:"imapPort,omitempty"`
	IMAPTLS       string       `json:"imapTls,omitempty"` // "tls" | "starttls" | "none"
	SMTPHost      string       `json:"smtpHost,omitempty"`
	SMTPPort      int          `json:"smtpPort,omitempty"`
	SMTPTLS       string       `json:"smtpTls,omitempty"`          // "tls" | "starttls" | "none"
	SMTPModeSet   bool         `json:"smtpModeExplicit,omitempty"` // 区分旧版按 587 端口推断的模式
	Username      string       `json:"username,omitempty"`
	RequireIMAPID bool         `json:"requireImapId,omitempty"` // 163 等邮箱需发送 RFC 2971 ID
	CreatedAt     time.Time    `json:"createdAt"`
	LastSyncAt    time.Time    `json:"lastSyncAt,omitempty"`
	LastError     string       `json:"lastError,omitempty"`
}

// AccountSecrets 保存账号对应的敏感凭据（存于本地加密保险箱 vault.enc）。
type AccountSecrets struct {
	// 授权码或 IMAP/SMTP 密码
	Password string `json:"password,omitempty"`

	// OAuth 2.0 令牌（Outlook / Microsoft 365 等）
	AccessToken  string    `json:"accessToken,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	TokenExpiry  time.Time `json:"tokenExpiry,omitempty"`
	ClientID     string    `json:"clientId,omitempty"`
	ClientSecret string    `json:"clientSecret,omitempty"`
	TenantID     string    `json:"tenantId,omitempty"`
}

// IsOAuthAccount 判断该账号是否使用 OAuth2（XOAUTH2）认证。
func IsOAuthAccount(cfg AccountConfig, sec AccountSecrets) bool {
	if cfg.Provider == ProviderOutlook {
		return true
	}
	return strings.TrimSpace(sec.AccessToken) != "" || strings.TrimSpace(sec.RefreshToken) != ""
}

// Folder 表示单个邮箱账号下的文件夹或 Gmail 标签。
type Folder struct {
	ID           string     `json:"id"` // 远端唯一标识（Gmail LabelID 或 IMAP 路径）
	AccountID    string     `json:"accountId"`
	Name         string     `json:"name"` // 展示名称
	Role         FolderRole `json:"role"`
	Unread       int        `json:"unread"`
	Total        int        `json:"total"`
	ColorHex     string     `json:"colorHex,omitempty"`
	UIDValidity  uint32     `json:"uidValidity,omitempty"`  // IMAP UIDVALIDITY，用于校验 UID 增量同步有效性
	LastSyncedAt time.Time  `json:"lastSyncedAt,omitempty"` // 最近一次成功同步该文件夹的时间（跨重启持久化）
}

// Attachment 描述一封邮件中的附件。
type Attachment struct {
	ID          string `json:"id"` // Gmail attachmentId 或 IMAP part 索引
	Section     string `json:"section,omitempty"`   // IMAP BODYSTRUCTURE MIME section 路径（如 "2"、"2.1"），用于按需单 part 拉取
	LocalPath   string `json:"localPath,omitempty"` // 本地草稿保存的原始附件文件路径，供「继续编辑草稿」无损恢复
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	ContentID   string `json:"contentId,omitempty"`
	Inline      bool   `json:"inline,omitempty"`
}

// HeroCard 可选的富视觉头图（主要用于演示模式或特殊欢迎邮件）。
type HeroCard struct {
	Badge    string `json:"badge"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	FromHex  string `json:"fromHex"`
	MidHex   string `json:"midHex"`
	ToHex    string `json:"toHex"`
	GlowHex  string `json:"glowHex"`
}

// Message 表示单封邮件完整数据模型。
type Message struct {
	ID              string       `json:"id"`        // 全局唯一键：<accountID>:<remoteID>
	RemoteID        string       `json:"remoteId"`  // Gmail Message ID 或 IMAP UID 字符串
	ThreadID        string       `json:"threadId"`  // 会话 ID
	MessageID       string       `json:"messageId"` // RFC 2822 Message-ID
	InReplyTo           string       `json:"inReplyTo,omitempty"`           // RFC 5322 In-Reply-To 父邮件标识
	References          []string     `json:"references,omitempty"`          // RFC 5322 References 祖先引用链
	SnoozedUntil        time.Time    `json:"snoozedUntil,omitempty"`        // 本地「稍后提醒」到期时间（未到期时暂隐于收件箱）
	ListUnsubscribe     string       `json:"listUnsubscribe,omitempty"`     // RFC 2369 List-Unsubscribe 退订头
	ListUnsubscribePost string       `json:"listUnsubscribePost,omitempty"` // RFC 8058 List-Unsubscribe-Post 一键退订声明
	Unsubscribed        bool         `json:"unsubscribed,omitempty"`        // 本地记录该邮件是否已完成一键退订
	AccountID       string       `json:"accountId"`
	AccountLabel    string       `json:"accountLabel"`
	AccountColorHex string       `json:"accountColorHex"`
	Provider        ProviderType `json:"provider"`

	FromName    string       `json:"fromName"`
	FromEmail   string       `json:"fromEmail"`
	To          []string     `json:"to"`
	Cc          []string     `json:"cc,omitempty"`
	Subject        string       `json:"subject"`
	Snippet        string       `json:"snippet"`
	BodyText       string       `json:"bodyText,omitempty"`
	BodyTextRef    string       `json:"bodyTextRef,omitempty"`    // SQLite message_bodies 外置纯文本引用标识（sqlite-txt:<id>#<bytes>），阅读时按需懒加载
	BodyTextBytes  int          `json:"bodyTextBytes,omitempty"`  // 外置纯文本的原始字节数，供存储统计精确估算
	BodyHTML       string       `json:"bodyHtml,omitempty"`
	BodyHTMLRef    string       `json:"bodyHtmlRef,omitempty"`    // SQLite message_bodies 外置引用标识（sqlite:<id>#<bytes>），阅读时按需懒加载
	BodyHTMLBytes  int          `json:"bodyHtmlBytes,omitempty"`  // 外置 HTML 的原始字节数，供存储统计精确估算
	BodyTruncated  bool         `json:"bodyTruncated,omitempty"`  // 列表同步时被 512 KiB 部分抓取截断，阅读时需按需补拉完整正文
	BodyFullLoaded bool         `json:"bodyFullLoaded,omitempty"` // 已完整拉取过远端正文，后续同步保留完整正文不回退截断
	Date           time.Time    `json:"date"`
	Unread      bool         `json:"unread"`
	Starred     bool         `json:"starred"`
	Archived    bool         `json:"archived"`
	Deleted     bool         `json:"deleted"`
	FolderRole  FolderRole   `json:"folderRole"`
	FolderIDs   []string     `json:"folderIds,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	HasAttach   bool         `json:"hasAttach"`

	AvatarText      string    `json:"avatarText"`
	AvatarColorHex  string    `json:"avatarColorHex"`
	AggregateHint   string    `json:"aggregateHint,omitempty"`
	Hero            *HeroCard `json:"hero,omitempty"`
	AISummaryPoints []string  `json:"aiSummaryPoints,omitempty"`
	QuickReplies    []string  `json:"quickReplies,omitempty"`
}

// IsSnoozedAt 返回该邮件在给定时刻是否正处于「稍后提醒」暂隐等待态。
func (m Message) IsSnoozedAt(now time.Time) bool {
	return !m.SnoozedUntil.IsZero() && m.SnoozedUntil.After(now)
}

// HasText 返回该邮件是否包含可读取的纯文本正文（含内联或外置按需加载正文）。
func (m Message) HasText() bool {
	return m.BodyText != "" || m.BodyTextRef != ""
}

// HasHTML 返回该邮件是否包含可渲染的 HTML 正文（含内联或外置按需加载正文）。
func (m Message) HasHTML() bool {
	return m.BodyHTML != "" || m.BodyHTMLRef != ""
}

// HasEmbeddedImageAttachment 检测旧版缓存中是否残留被误归类为普通附件的 cid 内嵌图片。
func (m Message) HasEmbeddedImageAttachment() bool {
	for _, att := range m.Attachments {
		if att.ContentID != "" && !att.Inline && strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.ContentType)), "image/") {
			return true
		}
	}
	return false
}

// NeedsFullBody 判断该邮件在打开阅读时是否需要按 UID 补拉完整远端正文（用于修复 512 KiB 截断或旧版内嵌图误归类）。
func (m Message) NeedsFullBody() bool {
	if m.Provider == ProviderDemo || m.RemoteID == "" {
		return false
	}
	// 旧版缓存可能将带 Content-ID 的内嵌图片误归类为普通附件，触发一次补拉重解析即可自动修复为正文直显
	if m.HasEmbeddedImageAttachment() {
		return true
	}
	// 旧版缓存若因不规范 ENVELOPE 导致发件人为空，打开时自动补拉原始头还原真实发件人
	if strings.TrimSpace(m.FromName) == "" && strings.TrimSpace(m.FromEmail) == "" {
		return true
	}
	if m.BodyFullLoaded {
		return false
	}
	if m.BodyTruncated {
		return true
	}
	// 兼容旧版缓存：旧版 512 KiB 截断未记录标记，接近 512 KiB 门槛的大正文打开时自动补拉一次
	return m.BodyHTMLBytes >= 420*1024 || len(m.BodyHTML) >= 420*1024 ||
		m.BodyTextBytes >= 420*1024 || len(m.BodyText) >= 420*1024
}

// SearchField 限定本地与云端邮件搜索匹配的字段范围。
type SearchField string

const (
	SearchFieldAll        SearchField = ""           // 全部字段（发件人、收件人、抄送、主题、正文、附件名等）
	SearchFieldFrom       SearchField = "from"       // 仅发件人（姓名与邮箱地址）
	SearchFieldTo         SearchField = "to"         // 仅收件人（To 与 Cc）
	SearchFieldSubject    SearchField = "subject"    // 仅邮件主题
	SearchFieldBody       SearchField = "body"       // 仅正文与摘要
	SearchFieldAttachment SearchField = "attachment" // 仅附件文件名
)

// NormalizeSearchField 归一化非法搜索字段为 SearchFieldAll。
func NormalizeSearchField(f SearchField) SearchField {
	switch SearchField(strings.ToLower(strings.TrimSpace(string(f)))) {
	case SearchFieldFrom:
		return SearchFieldFrom
	case SearchFieldTo:
		return SearchFieldTo
	case SearchFieldSubject:
		return SearchFieldSubject
	case SearchFieldBody:
		return SearchFieldBody
	case SearchFieldAttachment:
		return SearchFieldAttachment
	default:
		return SearchFieldAll
	}
}

// splitSearchTokens 将用户输入按空白拆分为小写检索词（与 SQLite FTS5 及高亮规则保持一致）。
func splitSearchTokens(query string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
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

// textMatchesSearchTokens 判断文本是否包含全部搜索词（AND 语义，大小写不敏感）。
func textMatchesSearchTokens(text string, tokens []string) bool {
	if len(tokens) == 0 {
		return true
	}
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, tok := range tokens {
		if !strings.Contains(lower, tok) {
			return false
		}
	}
	return true
}

// ExtractSearchExcerpt 从正文中围绕最早命中的搜索词截取单行上下文片段（前约 12 字 + 后约 72 字），
// 用于本地 SQLite 外置压缩正文与远端检索结果在列表第 3 行精准定位高亮关键词。
func ExtractSearchExcerpt(bodyText, query string) (string, bool) {
	if bodyText == "" {
		return "", false
	}
	tokens := splitSearchTokens(query)
	if len(tokens) == 0 {
		return "", false
	}

	// 将正文中的换行与连续空白压缩为单空格，避免多行空隙占满预览窗口
	var sb strings.Builder
	sb.Grow(min(len(bodyText), 1024))
	lastSpace := false
	for _, r := range bodyText {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' || r == '\u00a0' || r == '\u3000' {
			if sb.Len() > 0 && !lastSpace {
				sb.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		sb.WriteRune(r)
		lastSpace = false
	}
	clean := strings.TrimSpace(sb.String())
	if clean == "" {
		return "", false
	}

	src := []rune(clean)
	lower := []rune(strings.ToLower(clean))
	// 极端 Unicode 大小写映射导致 rune 长度不一致时，按逐 rune 转小写保证下标一一对齐
	if len(lower) != len(src) {
		lower = make([]rune, len(src))
		for i, r := range src {
			lr := []rune(strings.ToLower(string(r)))
			if len(lr) > 0 {
				lower[i] = lr[0]
			} else {
				lower[i] = r
			}
		}
	}

	bestStart, bestEnd := -1, -1
	for _, tok := range tokens {
		tr := []rune(tok)
		tlen := len(tr)
		if tlen == 0 || tlen > len(lower) {
			continue
		}
		for i := 0; i <= len(lower)-tlen; i++ {
			matched := true
			for j := 0; j < tlen; j++ {
				if lower[i+j] != tr[j] {
					matched = false
					break
				}
			}
			if matched {
				if bestStart < 0 || i < bestStart {
					bestStart = i
					bestEnd = i + tlen
				}
				break
			}
		}
	}
	if bestStart < 0 {
		return "", false
	}

	const (
		beforeCtx = 12
		afterCtx  = 72
	)
	start := bestStart - beforeCtx
	prefix := ""
	if start > 0 {
		prefix = "…"
	} else {
		start = 0
	}
	end := bestEnd + afterCtx
	if end > len(src) {
		end = len(src)
	}
	return prefix + string(src[start:end]), true
}

// MessageMatchesSearchField 按指定字段判断邮件是否匹配关键词（可选附带联系人邮箱反查出的补充检索词）。
func MessageMatchesSearchField(e Message, query string, field SearchField, altQueries ...string) bool {
	tokens := splitSearchTokens(query)
	if len(tokens) == 0 {
		return true
	}
	q := strings.ToLower(strings.TrimSpace(query))
	f := NormalizeSearchField(field)

	alts := make([]string, 0, len(altQueries))
	for _, a := range altQueries {
		if al := strings.ToLower(strings.TrimSpace(a)); al != "" && al != q {
			alts = append(alts, al)
		}
	}
	matchAltAddr := func(s string) bool {
		if len(alts) == 0 || s == "" {
			return false
		}
		sl := strings.ToLower(s)
		for _, al := range alts {
			if strings.Contains(sl, al) {
				return true
			}
		}
		return false
	}

	switch f {
	case SearchFieldFrom:
		if matchAltAddr(e.FromEmail) {
			return true
		}
		fromCombined := strings.ToLower(e.FromName + " " + e.FromEmail)
		for _, tok := range tokens {
			if !strings.Contains(fromCombined, tok) {
				return false
			}
		}
		return true
	case SearchFieldTo:
		for _, addr := range e.To {
			if matchAltAddr(addr) {
				return true
			}
		}
		for _, addr := range e.Cc {
			if matchAltAddr(addr) {
				return true
			}
		}
		var b strings.Builder
		for _, addr := range e.To {
			b.WriteString(addr)
			b.WriteByte(' ')
		}
		for _, addr := range e.Cc {
			b.WriteString(addr)
			b.WriteByte(' ')
		}
		return textMatchesSearchTokens(b.String(), tokens)
	case SearchFieldSubject:
		return textMatchesSearchTokens(e.Subject, tokens)
	case SearchFieldBody:
		if textMatchesSearchTokens(e.Snippet+" "+e.BodyText, tokens) {
			return true
		}
		if e.BodyHTML != "" {
			return textMatchesSearchTokens(e.Snippet+" "+e.BodyText+" "+HTMLToPlainText(e.BodyHTML), tokens)
		}
		return false
	case SearchFieldAttachment:
		if len(e.Attachments) == 0 {
			return false
		}
		for _, att := range e.Attachments {
			if textMatchesSearchTokens(att.Filename, tokens) {
				return true
			}
		}
		return false
	default:
		if matchAltAddr(e.FromEmail) {
			return true
		}
		for _, addr := range e.To {
			if matchAltAddr(addr) {
				return true
			}
		}
		for _, addr := range e.Cc {
			if matchAltAddr(addr) {
				return true
			}
		}
		var b strings.Builder
		b.WriteString(e.FromName)
		b.WriteByte(' ')
		b.WriteString(e.FromEmail)
		b.WriteByte(' ')
		b.WriteString(e.Subject)
		b.WriteByte(' ')
		b.WriteString(e.Snippet)
		b.WriteByte(' ')
		b.WriteString(e.AccountLabel)
		b.WriteByte(' ')
		b.WriteString(e.BodyText)
		for _, addr := range e.To {
			b.WriteByte(' ')
			b.WriteString(addr)
		}
		for _, addr := range e.Cc {
			b.WriteByte(' ')
			b.WriteString(addr)
		}
		for _, att := range e.Attachments {
			b.WriteByte(' ')
			b.WriteString(att.Filename)
		}
		if textMatchesSearchTokens(b.String(), tokens) {
			return true
		}
		if e.BodyHTML != "" {
			b.WriteByte(' ')
			b.WriteString(HTMLToPlainText(e.BodyHTML))
			return textMatchesSearchTokens(b.String(), tokens)
		}
		return false
	}
}

// SyncOptions 控制同步范围与分页。
type SyncOptions struct {
	FolderID             string                // 为空则默认同步主视图（INBOX + 最近重要邮件）
	Query                string                // 可选远端搜索关键字
	SearchField          SearchField           // 远端搜索限定字段（空表示全部）
	AltQueries           []string              // 可选补充 ASCII 检索词（如由中文联系人姓名反查出的邮箱地址）
	MaxResults           int                   // 单次最大拉取封数（默认 50）
	PageToken            string                // 分页游标
	BeforeSeq            uint32                // 兼容字段：按序号翻页上界（优先使用 BeforeUID 避免 EXPUNGE 漂移）
	BeforeUID            uint32                // 稳定 UID 历史分页游标：>1 时仅拉取 UID < BeforeUID 的更早历史邮件
	OnBatch              func(batch []Message) // 流式批次回调：每从 IMAP 拉回一小批并解析完成即刻触发
	OnUIDValidityChanged func(newVal uint32)   // 远端 UIDVALIDITY 变更回调，在首个 OnBatch 前通知上层失效旧代际正文缓存
	CachedUIDs           map[uint32]Message    // 目标文件夹本地已缓存邮件（按 IMAP UID 索引），用于轻量 UID+FLAGS 增量同步
	CachedUIDValidity    uint32                // 本地记录的目标文件夹 IMAP UIDVALIDITY（0 表示尚无记录）
	Priority             bool                  // 为 true 时表示前台交互优先拉取：主连接繁忙时自动走独立优先短连接，不被后台预同步阻塞
}

// SyncResult 返回同步后的文件夹、邮件列表、分页信息与下一页游标。
type SyncResult struct {
	Folders       []Folder  `json:"folders"`
	Messages      []Message `json:"messages"`
	UpdatedOlder  []Message `json:"updatedOlder,omitempty"`  // 本次同步顺带校验更新状态的窗口外历史未读邮件（不改动分页游标）
	NextPageToken string    `json:"nextPageToken,omitempty"`
	SyncedAt      time.Time `json:"syncedAt"`
	TotalMessages uint32    `json:"totalMessages,omitempty"` // 远端文件夹总邮件数
	OldestSeq     uint32    `json:"oldestSeq,omitempty"`     // 本次拉取到达的最小序号
	OldestUID     uint32    `json:"oldestUid,omitempty"`     // 本次拉取到达的最小稳定 UID，供下次无漂移翻页
	HasMore       bool      `json:"hasMore,omitempty"`       // 是否还有更早的历史邮件
	UIDValidity   uint32    `json:"uidValidity,omitempty"`   // 本次 SELECT 返回的 IMAP UIDVALIDITY
	ReusedCount   int       `json:"reusedCount,omitempty"`   // 本次增量同步直接复用的本地缓存邮件数
	FetchedCount  int       `json:"fetchedCount,omitempty"`  // 本次从远端实际新拉取正文的邮件数
}

// OutgoingAttachment 表示发信时附带的本地文件。
type OutgoingAttachment struct {
	Path     string
	Filename string
	MIMEType string
	Size     int64
}

// SendRequest 表示发信、回复或存草稿的参数。
type SendRequest struct {
	AccountID   string
	MessageID   string // 可选预设 RFC 5322 Message-ID（为空时发信自动生成标准唯一 Message-ID）
	To          []string
	Cc          []string
	Subject     string
	BodyText    string
	BodyHTML    string // 可选富文本 HTML 正文（回复/转发含表格或富文本原文时自动封装 multipart/alternative）
	InReplyTo   string
	References  string
	ThreadID    string
	Attachments []OutgoingAttachment
}

// Provider 定义任意邮箱协议（Gmail REST / IMAP+SMTP）需实现的统一能力接口。
type Provider interface {
	TestConnection(ctx context.Context) error
	Sync(ctx context.Context, opts SyncOptions) (*SyncResult, error)
	SetRead(ctx context.Context, remoteID string, read bool) error
	SetStarred(ctx context.Context, remoteID string, starred bool) error
	Archive(ctx context.Context, remoteID string) error
	Unarchive(ctx context.Context, remoteID string) error
	Trash(ctx context.Context, remoteID string) error
	Untrash(ctx context.Context, remoteID string) error
	Send(ctx context.Context, req SendRequest) (*Message, error)
	SaveDraft(ctx context.Context, req SendRequest) (*Message, error)
	DownloadAttachment(ctx context.Context, remoteID, attachmentID string) ([]byte, error)
}
