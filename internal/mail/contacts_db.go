package mail

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	netmail "net/mail"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	// ContactSourceManual 表示由用户主动新建或编辑维护的联系人。
	ContactSourceManual = "manual"
	// ContactSourceAuto 表示在收发邮件过程中自动提取收录的联系人。
	ContactSourceAuto = "auto"
)

// Contact 表示持久化存储在 SQLite 通讯录中的邮件联系人记录。
type Contact struct {
	Email            string    `json:"email"`
	DisplayName      string    `json:"displayName"`
	GroupName        string    `json:"groupName,omitempty"`
	Notes            string    `json:"notes,omitempty"`
	Starred          bool      `json:"starred"`
	Source           string    `json:"source"`
	InteractionCount int       `json:"interactionCount"`
	LastContactedAt  time.Time `json:"lastContactedAt,omitempty"`
	CreatedAt        time.Time `json:"createdAt,omitempty"`
	UpdatedAt        time.Time `json:"updatedAt,omitempty"`
	Deleted          bool      `json:"deleted,omitempty"`
}

// ContactFilter 描述联系人列表的关键词与多维筛选条件。
type ContactFilter struct {
	Query string // 匹配姓名、邮箱、分组或备注（大小写不敏感）
	Scope string // "" / "all" | "starred" | "manual" | "auto"
	Group string // 指定精确匹配的分组标签名称
}

// ContactGroupCount 表示某个联系人分组及其包含的未删除联系人数。
type ContactGroupCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// AddressPair 表示从邮件头或原始地址字符串中解析出的一组姓名与邮箱。
type AddressPair struct {
	Name  string
	Email string
}

// NormalizeContactEmail 从原始邮箱或 "姓名 <a@b.com>" 中提取并规范化为小写邮箱地址。
func NormalizeContactEmail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if addr, err := netmail.ParseAddress(s); err == nil && strings.TrimSpace(addr.Address) != "" {
		return strings.ToLower(strings.TrimSpace(addr.Address))
	}
	if lt := strings.LastIndexByte(s, '<'); lt >= 0 {
		if gt := strings.IndexByte(s[lt+1:], '>'); gt > 0 {
			s = s[lt+1 : lt+1+gt]
		}
	}
	s = strings.Trim(strings.TrimSpace(s), `"',;<> `)
	return strings.ToLower(s)
}

// ValidateContactEmail 校验联系人邮箱格式合法性并返回规范化的小写地址。
func ValidateContactEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("请填写邮箱地址")
	}
	email := NormalizeContactEmail(trimmed)
	if email == "" || len(email) > 254 {
		return "", errors.New("邮箱地址格式无效")
	}
	if strings.ContainsAny(email, " \t\r\n,;<>()[]\\\"") {
		return "", errors.New("邮箱地址不能包含空格或非法字符")
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at != strings.LastIndexByte(email, '@') || at >= len(email)-1 {
		return "", errors.New("邮箱地址格式无效")
	}
	localPart := email[:at]
	domainPart := email[at+1:]
	if len(localPart) > 64 || strings.HasPrefix(localPart, ".") || strings.HasSuffix(localPart, ".") || strings.Contains(localPart, "..") {
		return "", errors.New("邮箱地址格式无效")
	}
	if !strings.Contains(domainPart, ".") || strings.HasPrefix(domainPart, ".") || strings.HasSuffix(domainPart, ".") || strings.Contains(domainPart, "..") {
		return "", errors.New("邮箱域名格式无效")
	}
	labels := strings.Split(domainPart, ".")
	if len(labels) < 2 || len(labels[len(labels)-1]) < 2 {
		return "", errors.New("邮箱域名格式无效")
	}
	for _, lbl := range labels {
		if lbl == "" || strings.HasPrefix(lbl, "-") || strings.HasSuffix(lbl, "-") {
			return "", errors.New("邮箱域名格式无效")
		}
		for _, r := range lbl {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return "", errors.New("邮箱域名包含非法字符")
			}
		}
	}
	if _, err := netmail.ParseAddress(email); err != nil {
		return "", errors.New("邮箱地址格式无效")
	}
	return email, nil
}

// ParseContactGroups 将逗号、中文逗号或分号分隔的分组字符串拆分为去重后的分组切片。
func ParseContactGroups(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；'
	})
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, clean)
	}
	return out
}

// NormalizeContactGroups 规范化保存分组标签字符串（统一使用 ", " 分隔并去重）。
func NormalizeContactGroups(raw string) string {
	groups := ParseContactGroups(raw)
	if len(groups) == 0 {
		return ""
	}
	return strings.Join(groups, ", ")
}

// IsAutoIgnoredContactEmail 过滤明显的无回复/退信/守护进程系统地址，避免污染自动收录通讯录。
func IsAutoIgnoredContactEmail(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(e, '@')
	if at <= 0 {
		return true
	}
	local := e[:at]
	baseLocal := local
	if plus := strings.IndexByte(baseLocal, '+'); plus > 0 {
		baseLocal = baseLocal[:plus]
	}
	switch baseLocal {
	case "noreply", "no-reply", "no_reply", "donotreply", "do-not-reply", "do_not_reply",
		"mailer-daemon", "mailer_daemon", "postmaster", "auto-reply", "autoreply",
		"bounce", "bounces", "daemon":
		return true
	}
	for _, prefix := range []string{"noreply-", "no-reply-", "no_reply_", "donotreply-", "do-not-reply-", "bounce-", "bounces-", "prvs=", "srs0=", "srs1="} {
		if strings.HasPrefix(local, prefix) {
			return true
		}
	}
	return false
}

// ExtractAddressPairs 从一组邮件地址字符串中解析出全部合法的姓名与邮箱对。
func ExtractAddressPairs(rawList []string) []AddressPair {
	if len(rawList) == 0 {
		return nil
	}
	var out []AddressPair
	for _, raw := range rawList {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if list, err := netmail.ParseAddressList(trimmed); err == nil && len(list) > 0 {
			for _, a := range list {
				if email, verr := ValidateContactEmail(a.Address); verr == nil {
					out = append(out, AddressPair{
						Name:  cleanContactName(a.Name),
						Email: email,
					})
				}
			}
			continue
		}
		// 兼容中文逗号、分号或非严格 RFC 格式的地址片段
		tokens := strings.FieldsFunc(trimmed, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；'
		})
		for _, tok := range tokens {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			name := ""
			if lt := strings.LastIndexByte(tok, '<'); lt > 0 {
				name = cleanContactName(tok[:lt])
			}
			if email, verr := ValidateContactEmail(tok); verr == nil {
				out = append(out, AddressPair{Name: name, Email: email})
			}
		}
	}
	return out
}

func cleanContactName(raw string) string {
	return strings.Trim(strings.TrimSpace(raw), `"' `)
}

// contactNameQuality 评估联系人姓名质量：中文名(3) > 英文/组织名(2) > 邮箱前缀(1) > 空或纯邮箱(0)。
func contactNameQuality(name, emailLower string) int {
	n := cleanContactName(name)
	if n == "" {
		return 0
	}
	nl := strings.ToLower(n)
	if emailLower != "" && nl == emailLower {
		return 0
	}
	for _, r := range n {
		if unicode.Is(unicode.Han, r) {
			return 3
		}
	}
	if emailLower != "" {
		if at := strings.IndexByte(emailLower, '@'); at > 0 && nl == emailLower[:at] {
			return 1
		}
	}
	return 2
}

func fallbackContactDisplayName(name, email string) string {
	clean := cleanContactName(name)
	if clean != "" {
		return clean
	}
	if at := strings.IndexByte(email, '@'); at > 0 {
		return email[:at]
	}
	return email
}

// normalizeContactNameKey 生成忽略大小写与空白的姓名比较键，避免空格差异把同一发件人误判为多人。
func normalizeContactNameKey(name string) string {
	clean := cleanContactName(name)
	if clean == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(clean))
	for _, r := range clean {
		if unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// initContactsSchema 在同一 SQLite 缓存数据库中平滑初始化 contacts 表及索引，不破坏任何已有表。
func (m *MailDB) initContactsSchema() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS contacts (
			email             TEXT PRIMARY KEY,
			display_name      TEXT NOT NULL DEFAULT '',
			group_name        TEXT NOT NULL DEFAULT '',
			notes             TEXT NOT NULL DEFAULT '',
			starred           INTEGER NOT NULL DEFAULT 0,
			source            TEXT NOT NULL DEFAULT 'auto',
			interaction_count INTEGER NOT NULL DEFAULT 0,
			last_contacted_at INTEGER NOT NULL DEFAULT 0,
			created_at        INTEGER NOT NULL DEFAULT 0,
			updated_at        INTEGER NOT NULL DEFAULT 0,
			deleted           INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_contacts_deleted_order
			ON contacts (deleted, starred DESC, interaction_count DESC, last_contacted_at DESC, email ASC);`,
	}
	for _, stmt := range stmts {
		if _, err := m.db.Exec(stmt); err != nil {
			return fmt.Errorf("初始化 contacts 表结构失败: %w", err)
		}
	}
	return nil
}

func scanContactRow(scanner interface{ Scan(dest ...any) error }) (Contact, error) {
	var (
		c               Contact
		starred         int
		deleted         int
		lastContactedNs int64
		createdNs       int64
		updatedNs       int64
	)
	if err := scanner.Scan(
		&c.Email,
		&c.DisplayName,
		&c.GroupName,
		&c.Notes,
		&starred,
		&c.Source,
		&c.InteractionCount,
		&lastContactedNs,
		&createdNs,
		&updatedNs,
		&deleted,
	); err != nil {
		return Contact{}, err
	}
	c.Starred = starred != 0
	c.Deleted = deleted != 0
	if c.Source == "" {
		c.Source = ContactSourceAuto
	}
	if lastContactedNs > 0 {
		c.LastContactedAt = time.Unix(0, lastContactedNs)
	}
	if createdNs > 0 {
		c.CreatedAt = time.Unix(0, createdNs)
	}
	if updatedNs > 0 {
		c.UpdatedAt = time.Unix(0, updatedNs)
	}
	return c, nil
}

// SortContacts 按统一优先级排序：星标优先 -> 手动维护优先 -> 往来频次降序 -> 最近联系时间降序 -> 邮箱升序。
func SortContacts(list []Contact) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Starred != b.Starred {
			return a.Starred
		}
		aManual := a.Source == ContactSourceManual
		bManual := b.Source == ContactSourceManual
		if aManual != bManual {
			return aManual
		}
		if a.InteractionCount != b.InteractionCount {
			return a.InteractionCount > b.InteractionCount
		}
		if !a.LastContactedAt.Equal(b.LastContactedAt) {
			return a.LastContactedAt.After(b.LastContactedAt)
		}
		return a.Email < b.Email
	})
}

// MatchContactFilter 判断单条联系人是否满足搜索词、范围与分组过滤条件。
func MatchContactFilter(c Contact, filter ContactFilter) bool {
	if c.Deleted {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(filter.Scope)) {
	case "", "all":
	case "starred":
		if !c.Starred {
			return false
		}
	case ContactSourceManual:
		if c.Source != ContactSourceManual {
			return false
		}
	case ContactSourceAuto:
		if c.Source != ContactSourceAuto {
			return false
		}
	}
	if targetGroup := strings.TrimSpace(filter.Group); targetGroup != "" {
		matchedGroup := false
		for _, g := range ParseContactGroups(c.GroupName) {
			if strings.EqualFold(g, targetGroup) {
				matchedGroup = true
				break
			}
		}
		if !matchedGroup {
			return false
		}
	}
	if q := strings.ToLower(strings.TrimSpace(filter.Query)); q != "" {
		terms := strings.Fields(q)
		hay := strings.ToLower(c.DisplayName + " " + c.Email + " " + c.GroupName + " " + c.Notes)
		for _, term := range terms {
			if !strings.Contains(hay, term) {
				return false
			}
		}
	}
	return true
}

// ComputeContactGroups 汇总给定联系人列表中所有未删除联系人的分组标签及计数。
func ComputeContactGroups(list []Contact) []ContactGroupCount {
	counts := map[string]int{}
	canonical := map[string]string{}
	for _, c := range list {
		if c.Deleted {
			continue
		}
		for _, g := range ParseContactGroups(c.GroupName) {
			key := strings.ToLower(g)
			if _, ok := canonical[key]; !ok {
				canonical[key] = g
			}
			counts[key]++
		}
	}
	out := make([]ContactGroupCount, 0, len(counts))
	for key, cnt := range counts {
		out = append(out, ContactGroupCount{
			Name:  canonical[key],
			Count: cnt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ListContacts 查询所有未删除联系人，并按过滤条件筛选与优先级排序返回。
func (m *MailDB) ListContacts(filter ContactFilter) ([]Contact, error) {
	if m == nil {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return nil, sql.ErrConnDone
	}

	rows, err := m.db.Query(`
		SELECT email, display_name, group_name, notes, starred, source,
		       interaction_count, last_contacted_at, created_at, updated_at, deleted
		FROM contacts
		WHERE deleted = 0
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Contact
	for rows.Next() {
		c, err := scanContactRow(rows)
		if err != nil {
			return nil, err
		}
		if MatchContactFilter(c, filter) {
			out = append(out, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	SortContacts(out)
	return out, nil
}

// GetContact 按邮箱读取单条联系人记录（含软删记录，供单测与内部判断使用）。
func (m *MailDB) GetContact(email string) (*Contact, error) {
	if m == nil {
		return nil, nil
	}
	norm := NormalizeContactEmail(email)
	if norm == "" {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return nil, sql.ErrConnDone
	}
	row := m.db.QueryRow(`
		SELECT email, display_name, group_name, notes, starred, source,
		       interaction_count, last_contacted_at, created_at, updated_at, deleted
		FROM contacts
		WHERE email = ?
	`, norm)
	c, err := scanContactRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// DeletedContactEmails 返回所有已软删除联系人的小写邮箱集合，供写信补全排除。
func (m *MailDB) DeletedContactEmails() (map[string]bool, error) {
	if m == nil {
		return nil, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.db == nil {
		return nil, sql.ErrConnDone
	}
	rows, err := m.db.Query(`SELECT email FROM contacts WHERE deleted = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, err
		}
		if e := strings.ToLower(strings.TrimSpace(email)); e != "" {
			out[e] = true
		}
	}
	return out, rows.Err()
}

// ContactGroups 返回通讯录中所有已有分组名称及对应联系人数。
func (m *MailDB) ContactGroups() ([]ContactGroupCount, error) {
	list, err := m.ListContacts(ContactFilter{})
	if err != nil {
		return nil, err
	}
	return ComputeContactGroups(list), nil
}

// UpsertManualContact 新增或更新手动维护联系人；若原为软删记录则恢复为有效并标记为 manual。
// 当 originalEmail 非空且与新邮箱不同时，执行安全迁移（拒绝覆盖另一条已存在的未删除联系人）。
func (m *MailDB) UpsertManualContact(c Contact, originalEmail string) (Contact, error) {
	email, err := ValidateContactEmail(c.Email)
	if err != nil {
		return Contact{}, err
	}
	if m == nil {
		return Contact{}, errors.New("通讯录数据库未初始化")
	}
	origNorm := NormalizeContactEmail(originalEmail)
	displayName := fallbackContactDisplayName(c.DisplayName, email)
	groupName := NormalizeContactGroups(c.GroupName)
	notes := strings.TrimSpace(c.Notes)
	now := time.Now()
	nowNs := now.UnixNano()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return Contact{}, sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return Contact{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// 读取目标邮箱已有记录（用于保留往来频次与最近联系时间，或在改邮箱时防止冲突）
	var (
		targetExists bool
		target       Contact
	)
	if existing, qerr := scanContactRow(tx.QueryRow(`
		SELECT email, display_name, group_name, notes, starred, source,
		       interaction_count, last_contacted_at, created_at, updated_at, deleted
		FROM contacts WHERE email = ?
	`, email)); qerr == nil {
		targetExists = true
		target = existing
	} else if !errors.Is(qerr, sql.ErrNoRows) {
		return Contact{}, qerr
	}

	interactionCount := c.InteractionCount
	lastContactedAt := c.LastContactedAt
	createdAt := now

	if origNorm != "" && origNorm != email {
		if targetExists && !target.Deleted {
			return Contact{}, errors.New("该邮箱联系人已存在")
		}
		if origRec, qerr := scanContactRow(tx.QueryRow(`
			SELECT email, display_name, group_name, notes, starred, source,
			       interaction_count, last_contacted_at, created_at, updated_at, deleted
			FROM contacts WHERE email = ?
		`, origNorm)); qerr == nil {
			if origRec.InteractionCount > interactionCount {
				interactionCount = origRec.InteractionCount
			}
			if origRec.LastContactedAt.After(lastContactedAt) {
				lastContactedAt = origRec.LastContactedAt
			}
			if !origRec.CreatedAt.IsZero() {
				createdAt = origRec.CreatedAt
			}
			if _, err := tx.Exec(`UPDATE contacts SET deleted = 1, updated_at = ? WHERE email = ?`, nowNs, origNorm); err != nil {
				return Contact{}, err
			}
		} else if !errors.Is(qerr, sql.ErrNoRows) {
			return Contact{}, qerr
		}
	}

	if targetExists {
		if target.InteractionCount > interactionCount {
			interactionCount = target.InteractionCount
		}
		if target.LastContactedAt.After(lastContactedAt) {
			lastContactedAt = target.LastContactedAt
		}
		if !target.CreatedAt.IsZero() && createdAt.Equal(now) {
			createdAt = target.CreatedAt
		}
	}

	var lastNs int64
	if !lastContactedAt.IsZero() {
		lastNs = lastContactedAt.UnixNano()
	}
	starredInt := 0
	if c.Starred {
		starredInt = 1
	}

	_, err = tx.Exec(`
		INSERT INTO contacts (
			email, display_name, group_name, notes, starred, source,
			interaction_count, last_contacted_at, created_at, updated_at, deleted
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(email) DO UPDATE SET
			display_name      = excluded.display_name,
			group_name        = excluded.group_name,
			notes             = excluded.notes,
			starred           = excluded.starred,
			source            = excluded.source,
			interaction_count = excluded.interaction_count,
			last_contacted_at = excluded.last_contacted_at,
			updated_at        = excluded.updated_at,
			deleted           = 0
	`, email, displayName, groupName, notes, starredInt, ContactSourceManual,
		interactionCount, lastNs, createdAt.UnixNano(), nowNs)
	if err != nil {
		return Contact{}, err
	}
	if err := tx.Commit(); err != nil {
		return Contact{}, err
	}

	return Contact{
		Email:            email,
		DisplayName:      displayName,
		GroupName:        groupName,
		Notes:            notes,
		Starred:          c.Starred,
		Source:           ContactSourceManual,
		InteractionCount: interactionCount,
		LastContactedAt:  lastContactedAt,
		CreatedAt:        createdAt,
		UpdatedAt:        now,
		Deleted:          false,
	}, nil
}

// SetContactStarred 切换指定联系人的星标状态。
func (m *MailDB) SetContactStarred(email string, starred bool) (Contact, error) {
	norm := NormalizeContactEmail(email)
	if norm == "" {
		return Contact{}, errors.New("无效的联系人邮箱")
	}
	if m == nil {
		return Contact{}, errors.New("通讯录数据库未初始化")
	}
	nowNs := time.Now().UnixNano()
	starInt := 0
	if starred {
		starInt = 1
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return Contact{}, sql.ErrConnDone
	}
	res, err := m.db.Exec(`
		UPDATE contacts
		SET starred = ?, updated_at = ?
		WHERE email = ? AND deleted = 0
	`, starInt, nowNs, norm)
	if err != nil {
		return Contact{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Contact{}, errors.New("联系人不存在")
	}
	c, err := scanContactRow(m.db.QueryRow(`
		SELECT email, display_name, group_name, notes, starred, source,
		       interaction_count, last_contacted_at, created_at, updated_at, deleted
		FROM contacts WHERE email = ?
	`, norm))
	if err != nil {
		return Contact{}, err
	}
	return c, nil
}

// DeleteContact 软删除联系人（deleted = 1），避免后续同步同一旧邮件再次自动复活该记录。
func (m *MailDB) DeleteContact(email string) error {
	norm := NormalizeContactEmail(email)
	if norm == "" {
		return errors.New("无效的联系人邮箱")
	}
	if m == nil {
		return errors.New("通讯录数据库未初始化")
	}
	nowNs := time.Now().UnixNano()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}
	_, err := m.db.Exec(`
		INSERT INTO contacts (email, display_name, source, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, 1)
		ON CONFLICT(email) DO UPDATE SET
			deleted    = 1,
			updated_at = excluded.updated_at
	`, norm, fallbackContactDisplayName("", norm), ContactSourceAuto, nowNs, nowNs)
	return err
}

type aggregatedAutoContact struct {
	email         string
	bestName      string
	topRank       int
	topNorm       string
	ambiguous     bool
	count         int
	lastContacted time.Time
}

// aggregateContactsFromMessages 从一批邮件的发件人、收件人、抄送人中提取并按邮箱聚合统计。
func aggregateContactsFromMessages(msgs []Message, selfEmails map[string]bool) map[string]*aggregatedAutoContact {
	agg := map[string]*aggregatedAutoContact{}
	for _, msg := range msgs {
		if msg.Deleted || msg.FolderRole == RoleSpam {
			continue
		}
		// 单封邮件对同一邮箱只计 1 次往来，避免 To/From 重复放大计数
		seenInMsg := map[string]bool{}
		record := func(name, rawAddr string) {
			email, err := ValidateContactEmail(rawAddr)
			if err != nil {
				return
			}
			if selfEmails != nil && selfEmails[email] {
				return
			}
			if IsAutoIgnoredContactEmail(email) {
				return
			}
			cleanName := cleanContactName(name)
			if cleanName == "" {
				if lt := strings.LastIndexByte(rawAddr, '<'); lt > 0 {
					cleanName = cleanContactName(rawAddr[:lt])
				}
			}
			q := contactNameQuality(cleanName, email)
			norm := normalizeContactNameKey(cleanName)
			entry, ok := agg[email]
			if !ok {
				entry = &aggregatedAutoContact{
					email:         email,
					bestName:      cleanName,
					topRank:       q,
					topNorm:       norm,
					lastContacted: msg.Date,
				}
				agg[email] = entry
			} else {
				switch {
				case q > entry.topRank:
					entry.bestName = cleanName
					entry.topRank = q
					entry.topNorm = norm
					entry.ambiguous = false
				case q == entry.topRank && q >= 2 && norm != "" && entry.topNorm != "" && norm != entry.topNorm:
					// 同一邮箱在最高命名质量级别出现多名不同发件人显示名（如 JIRA/系统共用邮箱），标记为共用地址
					entry.ambiguous = true
				}
				if msg.Date.After(entry.lastContacted) {
					entry.lastContacted = msg.Date
				}
			}
			if !seenInMsg[email] {
				seenInMsg[email] = true
				entry.count++
			}
		}

		if strings.TrimSpace(msg.FromEmail) != "" {
			record(msg.FromName, msg.FromEmail)
		}
		for _, pair := range ExtractAddressPairs(msg.To) {
			record(pair.Name, pair.Email)
		}
		for _, pair := range ExtractAddressPairs(msg.Cc) {
			record(pair.Name, pair.Email)
		}
	}
	return agg
}

// RecordContactsFromMessages 从一批邮件增量自动收录联系人：
// - 严禁复活 deleted = 1 的已删除记录；
// - 严禁覆盖 source = 'manual' 的姓名、分组、备注与星标；
// - incrementExisting=true 用于新同步/新发送邮件，累加往来频次；false 用于重启缓存回填，取较大值防重复叠加。
func (m *MailDB) RecordContactsFromMessages(msgs []Message, selfEmails map[string]bool, incrementExisting bool) error {
	if m == nil || len(msgs) == 0 {
		return nil
	}
	agg := aggregateContactsFromMessages(msgs, selfEmails)
	if len(agg) == 0 {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.db == nil {
		return sql.ErrConnDone
	}

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	selStmt, err := tx.Prepare(`
		SELECT display_name, source, interaction_count, last_contacted_at, deleted
		FROM contacts WHERE email = ?
	`)
	if err != nil {
		return err
	}
	defer selStmt.Close()

	insStmt, err := tx.Prepare(`
		INSERT INTO contacts (
			email, display_name, group_name, notes, starred, source,
			interaction_count, last_contacted_at, created_at, updated_at, deleted
		) VALUES (?, ?, '', '', 0, ?, ?, ?, ?, ?, 0)
	`)
	if err != nil {
		return err
	}
	defer insStmt.Close()

	updManualStmt, err := tx.Prepare(`
		UPDATE contacts
		SET interaction_count = ?, last_contacted_at = ?, updated_at = ?
		WHERE email = ?
	`)
	if err != nil {
		return err
	}
	defer updManualStmt.Close()

	updAutoStmt, err := tx.Prepare(`
		UPDATE contacts
		SET display_name = ?, interaction_count = ?, last_contacted_at = ?, updated_at = ?
		WHERE email = ?
	`)
	if err != nil {
		return err
	}
	defer updAutoStmt.Close()

	nowNs := time.Now().UnixNano()
	for email, item := range agg {
		var lastNs int64
		if !item.lastContacted.IsZero() {
			lastNs = item.lastContacted.UnixNano()
		}
		var (
			oldName    string
			oldSource  string
			oldCount   int
			oldLastNs  int64
			oldDeleted int
		)
		err := selStmt.QueryRow(email).Scan(&oldName, &oldSource, &oldCount, &oldLastNs, &oldDeleted)
		if errors.Is(err, sql.ErrNoRows) {
			disp := fallbackContactDisplayName(item.bestName, email)
			if item.ambiguous {
				disp = fallbackContactDisplayName("", email)
			}
			if _, ierr := insStmt.Exec(email, disp, ContactSourceAuto, item.count, lastNs, nowNs, nowNs); ierr != nil {
				return ierr
			}
			continue
		}
		if err != nil {
			return err
		}
		// 已软删联系人绝不自动复活
		if oldDeleted != 0 {
			continue
		}
		nextCount := oldCount
		if incrementExisting {
			nextCount = oldCount + item.count
		} else if item.count > nextCount {
			nextCount = item.count
		}
		nextLastNs := oldLastNs
		if lastNs > nextLastNs {
			nextLastNs = lastNs
		}
		if oldSource == ContactSourceManual {
			// 手动维护记录仅安全刷新往来频次与最近联系时间，绝不覆盖姓名、分组、备注与星标
			if nextCount != oldCount || nextLastNs != oldLastNs {
				if _, uerr := updManualStmt.Exec(nextCount, nextLastNs, nowNs, email); uerr != nil {
					return uerr
				}
			}
			continue
		}
		oldQ := contactNameQuality(oldName, email)
		oldNorm := normalizeContactNameKey(oldName)
		crossBatchAmbiguous := !item.ambiguous && oldQ >= 2 && oldQ == item.topRank &&
			oldNorm != "" && item.topNorm != "" && oldNorm != item.topNorm

		nextName := oldName
		switch {
		case item.ambiguous || crossBatchAmbiguous:
			// 多发件人共用地址回退为中性邮箱前缀，并自动修复旧缓存中已绑定的单个操作人姓名
			nextName = fallbackContactDisplayName("", email)
		case item.topRank > oldQ:
			nextName = item.bestName
		}
		if nextName == "" {
			nextName = fallbackContactDisplayName(item.bestName, email)
		}
		if nextName != oldName || nextCount != oldCount || nextLastNs != oldLastNs {
			if _, uerr := updAutoStmt.Exec(nextName, nextCount, nextLastNs, nowNs, email); uerr != nil {
				return uerr
			}
		}
	}
	return tx.Commit()
}

// DemoContacts 基于演示邮件并补充少量脱敏示例联系人，供 Demo 模式完整体验联系人增删改查。
func DemoContacts() []Contact {
	now := time.Now()
	selfEmails := map[string]bool{}
	for _, a := range DemoAccounts() {
		if e := NormalizeContactEmail(a.Email); e != "" {
			selfEmails[e] = true
		}
	}
	agg := aggregateContactsFromMessages(DemoMessages(), selfEmails)

	preset := map[string]Contact{
		"zhiyuan.lin@company.example": {
			Email:            "zhiyuan.lin@company.example",
			DisplayName:      "林致远",
			GroupName:        "同事, 设计系统",
			Notes:            "负责设计规范与桌面端组件库评审",
			Starred:          true,
			Source:           ContactSourceManual,
			InteractionCount: 6,
			LastContactedAt:  now.AddDate(0, 0, -1),
			CreatedAt:        now.AddDate(0, -2, 0),
			UpdatedAt:        now.AddDate(0, 0, -1),
		},
		"team@craft.studio": {
			Email:            "team@craft.studio",
			DisplayName:      "Craft Studio",
			GroupName:        "合作伙伴",
			Notes:            "文档协作与产品发布对接",
			Starred:          false,
			Source:           ContactSourceManual,
			InteractionCount: 3,
			LastContactedAt:  now.Add(-2 * time.Hour),
			CreatedAt:        now.AddDate(0, -1, -5),
			UpdatedAt:        now.Add(-2 * time.Hour),
		},
		"siqi.chen@studio.example": {
			Email:            "siqi.chen@studio.example",
			DisplayName:      "陈思琪",
			GroupName:        "同事",
			Notes:            "客户端产品经理，每周三同步版本排期",
			Starred:          true,
			Source:           ContactSourceManual,
			InteractionCount: 8,
			LastContactedAt:  now.Add(-5 * time.Hour),
			CreatedAt:        now.AddDate(0, -3, 0),
			UpdatedAt:        now.Add(-5 * time.Hour),
		},
		"mingxuan.zhou@client.example": {
			Email:            "mingxuan.zhou@client.example",
			DisplayName:      "周明轩",
			GroupName:        "客户",
			Notes:            "企业版试点客户技术负责人",
			Starred:          false,
			Source:           ContactSourceManual,
			InteractionCount: 4,
			LastContactedAt:  now.AddDate(0, 0, -4),
			CreatedAt:        now.AddDate(0, -1, 0),
			UpdatedAt:        now.AddDate(0, 0, -4),
		},
	}

	byEmail := make(map[string]Contact, len(preset)+len(agg))
	for k, v := range preset {
		byEmail[k] = v
	}
	for email, item := range agg {
		if existing, ok := byEmail[email]; ok {
			if item.count > existing.InteractionCount {
				existing.InteractionCount = item.count
			}
			if item.lastContacted.After(existing.LastContactedAt) {
				existing.LastContactedAt = item.lastContacted
			}
			byEmail[email] = existing
			continue
		}
		disp := fallbackContactDisplayName(item.bestName, email)
		if item.ambiguous {
			disp = fallbackContactDisplayName("", email)
		}
		byEmail[email] = Contact{
			Email:            email,
			DisplayName:      disp,
			Source:           ContactSourceAuto,
			InteractionCount: item.count,
			LastContactedAt:  item.lastContacted,
			CreatedAt:        item.lastContacted,
			UpdatedAt:        item.lastContacted,
		}
	}

	out := make([]Contact, 0, len(byEmail))
	for _, c := range byEmail {
		out = append(out, c)
	}
	SortContacts(out)
	return out
}

// selfEmailSetLocked 返回当前全部已连接账号的小写邮箱集合，用于自动收录时排除本人邮箱。
func (e *Engine) selfEmailSet() map[string]bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]bool, len(e.accounts))
	for _, a := range e.accounts {
		if addr := NormalizeContactEmail(a.Email); addr != "" {
			out[addr] = true
		}
	}
	return out
}

// recordContactsFromMessages 在邮件同步落盘、发信成功或初始化读取缓存邮件后自动增量收录联系人。
func (e *Engine) recordContactsFromMessages(msgs []Message, incrementExisting bool) {
	if e == nil || e.db == nil || len(msgs) == 0 {
		return
	}
	if err := e.db.RecordContactsFromMessages(msgs, e.selfEmailSet(), incrementExisting); err != nil {
		log.Printf("[mail] 自动收录联系人失败: %v", err)
	}
}

// filterNewMessagesLocked 返回 incoming 中尚未存在于指定账号内存缓存中的新邮件，用于准确递增往来频次。
func (e *Engine) filterNewMessagesLocked(accountID string, incoming []Message) []Message {
	if len(incoming) == 0 {
		return nil
	}
	existing := e.messages[accountID]
	if len(existing) == 0 {
		return append([]Message(nil), incoming...)
	}
	seen := make(map[string]struct{}, len(existing))
	for _, m := range existing {
		if m.ID != "" {
			seen[m.ID] = struct{}{}
		}
	}
	var out []Message
	for _, m := range incoming {
		if m.ID == "" {
			continue
		}
		if _, ok := seen[m.ID]; !ok {
			out = append(out, m)
		}
	}
	return out
}

// ListContacts 返回满足筛选条件的通讯录联系人列表。
func (e *Engine) ListContacts(filter ContactFilter) ([]Contact, error) {
	if e == nil || e.db == nil {
		return nil, nil
	}
	return e.db.ListContacts(filter)
}

// SaveContact 新增或更新手动维护联系人并持久化到 SQLite。
func (e *Engine) SaveContact(c Contact, originalEmail string) (Contact, error) {
	if e == nil || e.db == nil {
		return Contact{}, errors.New("通讯录数据库未初始化")
	}
	saved, err := e.db.UpsertManualContact(c, originalEmail)
	if err == nil {
		e.bumpDataVersion()
	}
	return saved, err
}

// SetContactStarred 切换指定联系人的星标状态。
func (e *Engine) SetContactStarred(email string, starred bool) (Contact, error) {
	if e == nil || e.db == nil {
		return Contact{}, errors.New("通讯录数据库未初始化")
	}
	updated, err := e.db.SetContactStarred(email, starred)
	if err == nil {
		e.bumpDataVersion()
	}
	return updated, err
}

// DeleteContact 软删除指定联系人，避免下次同步同一旧邮件自动复活。
func (e *Engine) DeleteContact(email string) error {
	if e == nil || e.db == nil {
		return errors.New("通讯录数据库未初始化")
	}
	if err := e.db.DeleteContact(email); err != nil {
		return err
	}
	e.bumpDataVersion()
	return nil
}

// ContactGroups 返回所有未删除联系人的分组标签及计数。
func (e *Engine) ContactGroups() ([]ContactGroupCount, error) {
	if e == nil || e.db == nil {
		return nil, nil
	}
	return e.db.ContactGroups()
}

// DeletedContactEmails 返回所有已软删除联系人的小写邮箱集合。
func (e *Engine) DeletedContactEmails() (map[string]bool, error) {
	if e == nil || e.db == nil {
		return nil, nil
	}
	return e.db.DeletedContactEmails()
}
