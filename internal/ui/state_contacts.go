package ui

import (
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

type contactsScopeCounts struct {
	All     int
	Starred int
	Manual  int
	Auto    int
}

// contactsState 封装独立「联系人管理」弹窗、通讯录数据快照与表单状态，减少对 MailModel 核心字段的侵入。
type contactsState struct {
	open               *myui.Signal[bool]
	search             *myui.Signal[string]
	scope              *myui.Signal[string] // "all" | "starred" | "manual" | "auto"
	group              *myui.Signal[string] // 指定分组筛选（空表示不限）
	confirmDeleteEmail *myui.Signal[string]

	// 右侧新建 / 编辑表单状态
	formOpen      *myui.Signal[bool]
	formMode      *myui.Signal[string] // "create" | "edit"
	formOrigEmail *myui.Signal[string]
	formName      *myui.Signal[string]
	formEmail     *myui.Signal[string]
	formGroup     *myui.Signal[string]
	formNotes     *myui.Signal[string]
	formStarred   *myui.Signal[bool]
	formErr       *myui.Signal[string]

	// 通讯录持久化快照与软删排除集
	book          *myui.Signal[[]mail.Contact]
	deletedEmails *myui.Signal[map[string]bool]

	// 派生 Memo
	byEmail  *myui.Memo[map[string]mail.Contact]
	filtered *myui.Memo[[]mail.Contact]
	groups   *myui.Memo[[]mail.ContactGroupCount]
	counts   *myui.Memo[contactsScopeCounts]
}

func (m *MailModel) initContactsState(engine *mail.Engine, demo bool) {
	var initBook []mail.Contact
	initDeleted := map[string]bool{}
	if demo {
		initBook = mail.DemoContacts()
	} else if engine != nil {
		if list, err := engine.ListContacts(mail.ContactFilter{}); err == nil {
			initBook = list
		}
		if del, err := engine.DeletedContactEmails(); err == nil && del != nil {
			initDeleted = del
		}
	}
	m.contacts = &contactsState{
		open:               myui.NewSignal(false),
		search:             myui.NewSignal(""),
		scope:              myui.NewSignal("all"),
		group:              myui.NewSignal(""),
		confirmDeleteEmail: myui.NewSignal(""),
		formOpen:           myui.NewSignal(false),
		formMode:           myui.NewSignal("create"),
		formOrigEmail:      myui.NewSignal(""),
		formName:           myui.NewSignal(""),
		formEmail:          myui.NewSignal(""),
		formGroup:          myui.NewSignal(""),
		formNotes:          myui.NewSignal(""),
		formStarred:        myui.NewSignal(false),
		formErr:            myui.NewSignal(""),
		book:               myui.NewSignalFunc(initBook, nil),
		deletedEmails:      myui.NewSignalFunc(initDeleted, nil),
	}
}

func (m *MailModel) initContactMemos() {
	cs := m.contacts
	if cs == nil {
		return
	}
	cs.byEmail = myui.NewMemoFunc(func() map[string]mail.Contact {
		list := cs.book.Get()
		idx := make(map[string]mail.Contact, len(list))
		for _, c := range list {
			idx[strings.ToLower(c.Email)] = c
		}
		return idx
	}, nil)

	cs.filtered = myui.NewMemoFunc(func() []mail.Contact {
		list := cs.book.Get()
		filter := mail.ContactFilter{
			Query: cs.search.Get(),
			Scope: cs.scope.Get(),
			Group: cs.group.Get(),
		}
		out := make([]mail.Contact, 0, len(list))
		for _, c := range list {
			if mail.MatchContactFilter(c, filter) {
				out = append(out, c)
			}
		}
		mail.SortContacts(out)
		return out
	}, nil)

	cs.groups = myui.NewMemoFunc(func() []mail.ContactGroupCount {
		return mail.ComputeContactGroups(cs.book.Get())
	}, nil)

	cs.counts = myui.NewMemo(func() contactsScopeCounts {
		list := cs.book.Get()
		var cnt contactsScopeCounts
		cnt.All = len(list)
		for _, c := range list {
			if c.Starred {
				cnt.Starred++
			}
			if c.Source == mail.ContactSourceManual {
				cnt.Manual++
			} else {
				cnt.Auto++
			}
		}
		return cnt
	})
}

// buildKnownContacts 融合 SQLite 通讯录与历史邮件联系人，排除已软删联系人，
// 优先展示星标与手动维护联系人，并完整保留手动修改后的姓名与分组标签提示。
func (m *MailModel) buildKnownContacts() []ContactEntry {
	var (
		book       []mail.Contact
		deletedSet map[string]bool
	)
	if m.contacts != nil {
		book = m.contacts.book.Get()
		deletedSet = m.contacts.deletedEmails.Get()
	}

	byEmail := make(map[string]*ContactEntry, len(book)+16)
	manualEmails := make(map[string]bool, len(book))
	type contactNameTrack struct {
		topRank   int
		topNorm   string
		ambiguous bool
	}
	nameTracks := make(map[string]*contactNameTrack, len(book)+16)
	normalizeNameKey := func(name string) string {
		var b strings.Builder
		for _, r := range strings.Trim(strings.TrimSpace(name), `"' `) {
			if unicode.IsSpace(r) {
				continue
			}
			b.WriteRune(unicode.ToLower(r))
		}
		return b.String()
	}
	observeAutoName := func(email, candidate string) *contactNameTrack {
		tr := nameTracks[email]
		if tr == nil {
			tr = &contactNameTrack{}
			nameTracks[email] = tr
		}
		q := contactNameRank(candidate, email)
		norm := normalizeNameKey(candidate)
		switch {
		case q > tr.topRank:
			tr.topRank = q
			tr.topNorm = norm
			tr.ambiguous = false
		case q == tr.topRank && q >= 2 && norm != "" && tr.topNorm != "" && norm != tr.topNorm:
			tr.ambiguous = true
		}
		return tr
	}

	// 1. 先载入通讯录中的持久化联系人，确保手动姓名、分组与星标拥有最高权威
	for _, c := range book {
		if c.Deleted {
			continue
		}
		email := strings.ToLower(strings.TrimSpace(c.Email))
		if email == "" || !strings.Contains(email, "@") {
			continue
		}
		isManual := c.Source == mail.ContactSourceManual
		if isManual {
			manualEmails[email] = true
		}
		disp := strings.TrimSpace(c.DisplayName)
		if !isManual && disp != "" {
			observeAutoName(email, disp)
		}
		if disp == "" {
			if at := strings.IndexByte(email, '@'); at > 0 {
				disp = email[:at]
			} else {
				disp = email
			}
		}
		cnt := c.InteractionCount
		if cnt < 1 {
			cnt = 1
		}
		byEmail[email] = &ContactEntry{
			Name:     disp,
			Email:    email,
			Count:    cnt,
			ColorHex: mail.AvatarColorFor(email),
			Group:    c.GroupName,
			Starred:  c.Starred,
			Manual:   isManual,
		}
	}

	// 2. 合并历史邮件与已连接账号联系人（排除已删除联系人，绝不覆盖手动编辑姓名）
	addHistory := func(name, rawAddr string) {
		email := strings.ToLower(strings.TrimSpace(extractEmailAddr(rawAddr)))
		if email == "" || !strings.Contains(email, "@") {
			return
		}
		if deletedSet != nil && deletedSet[email] {
			return
		}
		cleanName := strings.Trim(strings.TrimSpace(name), `"' `)
		if cleanName == "" {
			cleanName = extractDisplayName(rawAddr)
		}
		if !manualEmails[email] && cleanName != "" {
			observeAutoName(email, cleanName)
		}
		if existing, ok := byEmail[email]; ok {
			existing.Count++
			if !manualEmails[email] && contactNameRank(cleanName, email) > contactNameRank(existing.Name, email) {
				existing.Name = cleanName
			}
			return
		}
		if cleanName == "" {
			if at := strings.IndexByte(email, '@'); at > 0 {
				cleanName = email[:at]
			}
		}
		byEmail[email] = &ContactEntry{
			Name:     cleanName,
			Email:    email,
			Count:    1,
			ColorHex: mail.AvatarColorFor(email),
		}
	}

	for _, a := range m.accounts.Get() {
		addHistory(a.DisplayName, a.Email)
	}
	for _, msg := range m.messages.Get() {
		addHistory(msg.FromName, msg.FromEmail)
		for _, to := range msg.To {
			addHistory("", to)
		}
		for _, cc := range msg.Cc {
			addHistory("", cc)
		}
	}

	// 对非手动且在最高命名质量级别出现多名不同发件人显示名的共用地址，回退中性邮箱前缀并禁止覆盖单封邮件发件人名
	for email, entry := range byEmail {
		if manualEmails[email] {
			continue
		}
		if tr := nameTracks[email]; tr != nil && tr.ambiguous {
			entry.Ambiguous = true
			if at := strings.IndexByte(email, '@'); at > 0 {
				entry.Name = email[:at]
			} else {
				entry.Name = email
			}
		}
	}

	out := make([]ContactEntry, 0, len(byEmail))
	for _, c := range byEmail {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b ContactEntry) int {
		if a.Starred != b.Starred {
			if a.Starred {
				return -1
			}
			return 1
		}
		if a.Manual != b.Manual {
			if a.Manual {
				return -1
			}
			return 1
		}
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Email, b.Email)
	})
	return out
}

func (m *MailModel) contactsUseEngine() bool {
	if m == nil || m.engine == nil || m.demoLocked {
		return false
	}
	// 通过原子不可变快照读取演示模式标记，确保后台 reloadFromEngine 调用时不与主线程 Signal.Set 发生竞争
	return !m.BackgroundSnapshot().IsDemoMode
}

func (m *MailModel) loadContactsSnapshotFromEngine() ([]mail.Contact, map[string]bool) {
	if !m.contactsUseEngine() {
		return nil, nil
	}
	list, err := m.engine.ListContacts(mail.ContactFilter{})
	if err != nil {
		return nil, nil
	}
	del, err := m.engine.DeletedContactEmails()
	if err != nil || del == nil {
		del = map[string]bool{}
	}
	return list, del
}

func contactsSliceEqual(a, b []mail.Contact) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Email != b[i].Email ||
			a[i].DisplayName != b[i].DisplayName ||
			a[i].GroupName != b[i].GroupName ||
			a[i].Notes != b[i].Notes ||
			a[i].Starred != b[i].Starred ||
			a[i].Source != b[i].Source ||
			a[i].InteractionCount != b[i].InteractionCount ||
			!a[i].LastContactedAt.Equal(b[i].LastContactedAt) ||
			a[i].Deleted != b[i].Deleted {
			return false
		}
	}
	return true
}

func (m *MailModel) applyContactsSnapshot(list []mail.Contact, deleted map[string]bool) {
	if m.contacts == nil {
		return
	}
	if !contactsSliceEqual(m.contacts.book.Peek(), list) {
		m.contacts.book.Set(list)
	}
	if deleted != nil && !maps.Equal(m.contacts.deletedEmails.Peek(), deleted) {
		m.contacts.deletedEmails.Set(deleted)
	}
}

func (m *MailModel) refreshContactsFromEngine() {
	if !m.contactsUseEngine() {
		return
	}
	list, del := m.loadContactsSnapshotFromEngine()
	m.applyContactsSnapshot(list, del)
}

// OpenContactsDialog 打开独立「联系人」管理弹窗。
func (m *MailModel) OpenContactsDialog() {
	if m.contacts == nil {
		return
	}
	m.CloseSettings()
	m.CloseManageAccounts()
	m.CloseContactHistoryDialog()
	m.contacts.confirmDeleteEmail.Set("")
	m.contacts.formErr.Set("")
	if m.contactsUseEngine() {
		m.refreshContactsFromEngine()
	}
	m.contacts.open.Set(true)
}

// CloseContactsDialog 关闭独立「联系人」管理弹窗并复位临时确认状态。
func (m *MailModel) CloseContactsDialog() {
	if m.contacts == nil {
		return
	}
	m.contacts.confirmDeleteEmail.Set("")
	m.contacts.formErr.Set("")
	m.contacts.open.Set(false)
}

// SetContactsScope 切换顶部筛选范围（all / starred / manual / auto）。
func (m *MailModel) SetContactsScope(scope string) {
	if m.contacts == nil {
		return
	}
	m.contacts.confirmDeleteEmail.Set("")
	m.contacts.scope.Set(scope)
}

// ToggleContactsGroup 点击分组 Chip 切换按该分组筛选，再次点击取消分组筛选。
func (m *MailModel) ToggleContactsGroup(group string) {
	if m.contacts == nil {
		return
	}
	m.contacts.confirmDeleteEmail.Set("")
	if strings.EqualFold(m.contacts.group.Peek(), group) {
		m.contacts.group.Set("")
		return
	}
	m.contacts.group.Set(group)
}

// StartCreateContact 打开右侧新建联系人表单。
func (m *MailModel) StartCreateContact() {
	if m.contacts == nil {
		return
	}
	m.contacts.confirmDeleteEmail.Set("")
	m.contacts.formMode.Set("create")
	m.contacts.formOrigEmail.Set("")
	m.contacts.formName.Set("")
	m.contacts.formEmail.Set("")
	m.contacts.formGroup.Set("")
	m.contacts.formNotes.Set("")
	m.contacts.formStarred.Set(false)
	m.contacts.formErr.Set("")
	m.contacts.formOpen.Set(true)
}

// StartEditContact 打开右侧编辑联系人表单并填充已有数据。
func (m *MailModel) StartEditContact(email string) {
	if m.contacts == nil {
		return
	}
	norm := mail.NormalizeContactEmail(email)
	c, ok := m.contacts.byEmail.Peek()[norm]
	if !ok {
		return
	}
	m.contacts.confirmDeleteEmail.Set("")
	m.contacts.formMode.Set("edit")
	m.contacts.formOrigEmail.Set(c.Email)
	m.contacts.formName.Set(c.DisplayName)
	m.contacts.formEmail.Set(c.Email)
	m.contacts.formGroup.Set(c.GroupName)
	m.contacts.formNotes.Set(c.Notes)
	m.contacts.formStarred.Set(c.Starred)
	m.contacts.formErr.Set("")
	m.contacts.formOpen.Set(true)
}

// CloseContactForm 收起右侧联系人编辑/新建面板。
func (m *MailModel) CloseContactForm() {
	if m.contacts == nil {
		return
	}
	m.contacts.formErr.Set("")
	m.contacts.formOpen.Set(false)
}

// AppendContactFormGroup 快捷在表单分组输入框中追加或移除建议分组标签。
func (m *MailModel) AppendContactFormGroup(tag string) {
	if m.contacts == nil {
		return
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return
	}
	groups := mail.ParseContactGroups(m.contacts.formGroup.Peek())
	next := make([]string, 0, len(groups)+1)
	found := false
	for _, g := range groups {
		if strings.EqualFold(g, tag) {
			found = true
			continue
		}
		next = append(next, g)
	}
	if !found {
		next = append(next, tag)
	}
	m.contacts.formGroup.Set(strings.Join(next, ", "))
}

// SaveContactForm 校验并保存当前新建或编辑中的联系人，同步持久化与 UI 补全索引。
func (m *MailModel) SaveContactForm() bool {
	if m.contacts == nil {
		return false
	}
	isEdit := m.contacts.formMode.Peek() == "edit"
	origEmail := strings.TrimSpace(m.contacts.formOrigEmail.Peek())
	draft := mail.Contact{
		Email:       m.contacts.formEmail.Peek(),
		DisplayName: m.contacts.formName.Peek(),
		GroupName:   m.contacts.formGroup.Peek(),
		Notes:       m.contacts.formNotes.Peek(),
		Starred:     m.contacts.formStarred.Peek(),
	}

	if m.contactsUseEngine() {
		saved, err := m.engine.SaveContact(draft, origEmail)
		if err != nil {
			m.contacts.formErr.Set(err.Error())
			return false
		}
		m.refreshContactsFromEngine()
		m.contacts.formErr.Set("")
		m.contacts.formOpen.Set(false)
		if isEdit {
			m.Notify("已更新联系人「" + saved.DisplayName + "」")
		} else {
			m.Notify("已添加联系人「" + saved.DisplayName + "」")
		}
		return true
	}

	// Demo / 无引擎内存模式：完整校验并支持改邮箱迁移与软删恢复
	email, err := mail.ValidateContactEmail(draft.Email)
	if err != nil {
		m.contacts.formErr.Set(err.Error())
		return false
	}
	origNorm := mail.NormalizeContactEmail(origEmail)
	cur := append([]mail.Contact(nil), m.contacts.book.Peek()...)
	delSet := maps.Clone(m.contacts.deletedEmails.Peek())
	if delSet == nil {
		delSet = map[string]bool{}
	}

	if origNorm != "" && origNorm != email {
		for _, item := range cur {
			if strings.EqualFold(item.Email, email) {
				m.contacts.formErr.Set("该邮箱联系人已存在")
				return false
			}
		}
	}

	now := time.Now()
	disp := strings.TrimSpace(draft.DisplayName)
	if disp == "" {
		if at := strings.IndexByte(email, '@'); at > 0 {
			disp = email[:at]
		} else {
			disp = email
		}
	}
	saved := mail.Contact{
		Email:       email,
		DisplayName: disp,
		GroupName:   mail.NormalizeContactGroups(draft.GroupName),
		Notes:       strings.TrimSpace(draft.Notes),
		Starred:     draft.Starred,
		Source:      mail.ContactSourceManual,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	next := make([]mail.Contact, 0, len(cur)+1)
	replaced := false
	for _, item := range cur {
		if origNorm != "" && origNorm != email && strings.EqualFold(item.Email, origNorm) {
			if item.InteractionCount > saved.InteractionCount {
				saved.InteractionCount = item.InteractionCount
			}
			if item.LastContactedAt.After(saved.LastContactedAt) {
				saved.LastContactedAt = item.LastContactedAt
			}
			if !item.CreatedAt.IsZero() {
				saved.CreatedAt = item.CreatedAt
			}
			delSet[origNorm] = true
			continue
		}
		if strings.EqualFold(item.Email, email) {
			if item.InteractionCount > saved.InteractionCount {
				saved.InteractionCount = item.InteractionCount
			}
			if item.LastContactedAt.After(saved.LastContactedAt) {
				saved.LastContactedAt = item.LastContactedAt
			}
			if !item.CreatedAt.IsZero() {
				saved.CreatedAt = item.CreatedAt
			}
			next = append(next, saved)
			replaced = true
			continue
		}
		next = append(next, item)
	}
	if !replaced {
		next = append(next, saved)
	}
	delete(delSet, email)
	mail.SortContacts(next)
	m.contacts.book.Set(next)
	m.contacts.deletedEmails.Set(delSet)
	m.contacts.formErr.Set("")
	m.contacts.formOpen.Set(false)
	if isEdit {
		m.Notify("已更新联系人「" + saved.DisplayName + "」")
	} else {
		m.Notify("已添加联系人「" + saved.DisplayName + "」")
	}
	return true
}

// ToggleContactStar 一键切换指定联系人的星标状态。
func (m *MailModel) ToggleContactStar(email string) {
	if m.contacts == nil {
		return
	}
	norm := mail.NormalizeContactEmail(email)
	c, ok := m.contacts.byEmail.Peek()[norm]
	if !ok {
		return
	}
	nextStar := !c.Starred

	if m.contactsUseEngine() {
		if _, err := m.engine.SetContactStarred(norm, nextStar); err != nil {
			m.Notify("更新星标失败：" + err.Error())
			return
		}
		m.refreshContactsFromEngine()
		return
	}

	cur := append([]mail.Contact(nil), m.contacts.book.Peek()...)
	for i := range cur {
		if strings.EqualFold(cur[i].Email, norm) {
			cur[i].Starred = nextStar
			cur[i].UpdatedAt = time.Now()
			break
		}
	}
	mail.SortContacts(cur)
	m.contacts.book.Set(cur)
}

// RequestDeleteContact 触发单条联系人的防误删二次确认状态。
func (m *MailModel) RequestDeleteContact(email string) {
	if m.contacts == nil {
		return
	}
	m.contacts.confirmDeleteEmail.Set(mail.NormalizeContactEmail(email))
}

// CancelDeleteContact 取消当前删除确认状态。
func (m *MailModel) CancelDeleteContact() {
	if m.contacts == nil {
		return
	}
	m.contacts.confirmDeleteEmail.Set("")
}

// ConfirmDeleteContact 执行软删除联系人，并更新筛选与写信补全排除集。
func (m *MailModel) ConfirmDeleteContact(email string) {
	if m.contacts == nil {
		return
	}
	norm := mail.NormalizeContactEmail(email)
	if norm == "" {
		return
	}
	displayName := norm
	if existing, ok := m.contacts.byEmail.Peek()[norm]; ok && existing.DisplayName != "" {
		displayName = existing.DisplayName
	}

	if m.contactsUseEngine() {
		if err := m.engine.DeleteContact(norm); err != nil {
			m.Notify("删除联系人失败：" + err.Error())
			return
		}
		m.refreshContactsFromEngine()
	} else {
		cur := m.contacts.book.Peek()
		next := make([]mail.Contact, 0, len(cur))
		for _, item := range cur {
			if !strings.EqualFold(item.Email, norm) {
				next = append(next, item)
			}
		}
		delSet := maps.Clone(m.contacts.deletedEmails.Peek())
		if delSet == nil {
			delSet = map[string]bool{}
		}
		delSet[norm] = true
		m.contacts.book.Set(next)
		m.contacts.deletedEmails.Set(delSet)
	}

	m.contacts.confirmDeleteEmail.Set("")
	if m.contacts.formOpen.Peek() && strings.EqualFold(m.contacts.formOrigEmail.Peek(), norm) {
		m.contacts.formOpen.Set(false)
	}
	// 若当前选中的分组已无联系人，自动回到不限分组视图避免停在空筛选页
	if curGroup := m.contacts.group.Peek(); curGroup != "" {
		stillExists := false
		for _, g := range m.contacts.groups.Peek() {
			if strings.EqualFold(g.Name, curGroup) {
				stillExists = true
				break
			}
		}
		if !stillExists {
			m.contacts.group.Set("")
		}
	}
	m.Notify("已删除联系人「" + displayName + "」")
}

// ComposeToContact 关闭联系人管理弹窗并打开撰写窗口，自动填入收件人。
func (m *MailModel) ComposeToContact(email string) {
	norm := mail.NormalizeContactEmail(email)
	if norm == "" {
		return
	}
	m.CloseContactsDialog()
	m.OpenCompose(norm, "", "")
}

// OpenHistoryForContact 从通讯录一键打开与该联系人的双向往来邮件窗口。
func (m *MailModel) OpenHistoryForContact(email string) {
	norm := mail.NormalizeContactEmail(email)
	if norm == "" {
		return
	}
	name := ""
	if m.contacts != nil {
		if c, ok := m.contacts.byEmail.Peek()[norm]; ok {
			name = c.DisplayName
		}
	}
	m.CloseContactsDialog()
	m.OpenContactHistory(name, norm)
}

// recordDemoSentContacts 在演示模式发信成功后增量收录收件人与抄送人到内存通讯录。
func (m *MailModel) recordDemoSentContacts(toList, ccList []string) {
	if m.contacts == nil || (len(toList) == 0 && len(ccList) == 0) {
		return
	}
	selfEmails := map[string]bool{}
	for _, a := range m.accounts.Peek() {
		if e := mail.NormalizeContactEmail(a.Email); e != "" {
			selfEmails[e] = true
		}
	}
	delSet := m.contacts.deletedEmails.Peek()
	cur := append([]mail.Contact(nil), m.contacts.book.Peek()...)
	idxByEmail := make(map[string]int, len(cur))
	for i, c := range cur {
		idxByEmail[strings.ToLower(c.Email)] = i
	}
	now := time.Now()
	changed := false
	allPairs := append(mail.ExtractAddressPairs(toList), mail.ExtractAddressPairs(ccList)...)
	for _, pair := range allPairs {
		if selfEmails[pair.Email] || mail.IsAutoIgnoredContactEmail(pair.Email) {
			continue
		}
		if delSet != nil && delSet[pair.Email] {
			continue
		}
		if idx, ok := idxByEmail[pair.Email]; ok {
			cur[idx].InteractionCount++
			cur[idx].LastContactedAt = now
			cur[idx].UpdatedAt = now
			changed = true
			continue
		}
		disp := pair.Name
		if disp == "" {
			if at := strings.IndexByte(pair.Email, '@'); at > 0 {
				disp = pair.Email[:at]
			} else {
				disp = pair.Email
			}
		}
		idxByEmail[pair.Email] = len(cur)
		cur = append(cur, mail.Contact{
			Email:            pair.Email,
			DisplayName:      disp,
			Source:           mail.ContactSourceAuto,
			InteractionCount: 1,
			LastContactedAt:  now,
			CreatedAt:        now,
			UpdatedAt:        now,
		})
		changed = true
	}
	if changed {
		mail.SortContacts(cur)
		m.contacts.book.Set(cur)
	}
}

// manualContactNameFor 返回手动维护联系人的展示姓名，用于在显示与往来邮件标题中尊重用户自定义命名。
func (m *MailModel) manualContactNameFor(emailLower string, reactive bool) string {
	if m.contacts == nil || emailLower == "" {
		return ""
	}
	var idx map[string]mail.Contact
	if reactive {
		idx = m.contacts.byEmail.Get()
	} else {
		idx = m.contacts.byEmail.Peek()
	}
	if c, ok := idx[emailLower]; ok && c.Source == mail.ContactSourceManual && strings.TrimSpace(c.DisplayName) != "" {
		return strings.TrimSpace(c.DisplayName)
	}
	return ""
}
