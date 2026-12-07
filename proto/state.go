package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// toastEvent 用于通过 ui.Watch 在视图层安全触发 Toast，避免跨生命周期持有 ui.Context
type toastEvent struct {
	seq   int
	toast *ui.Toast
}

// MailModel 邮件客户端完整响应式状态模型
type MailModel struct {
	emails        *ui.Signal[[]EmailItem]
	activeFolder  *ui.Signal[FolderID]
	activeAccount *ui.Signal[AccountID]
	searchQuery   *ui.Signal[string]
	selectedID    *ui.Signal[string]

	// 过滤与排序
	filterOnlyUnread *ui.Signal[bool]
	filterOnlyAttach *ui.Signal[bool]
	filterOnlyStar   *ui.Signal[bool]
	sortMode         *ui.Signal[string] // "newest" | "oldest" | "unread"

	// 三栏宽度（支持拖拽调宽与双击复位）
	sidebarWidth *ui.Signal[float32]
	listWidth    *ui.Signal[float32]

	// 左侧账号折叠状态
	workExpanded     *ui.Signal[bool]
	personalExpanded *ui.Signal[bool]
	icloudExpanded   *ui.Signal[bool]
	studioExpanded   *ui.Signal[bool]

	// 顶栏与阅读区互动状态
	darkMode          *ui.Signal[bool]
	refreshAngle      *ui.Signal[float32]
	aiSummaryOpen     *ui.Signal[bool]
	metaExpanded      *ui.Signal[bool]
	aggregatedSenders *ui.Signal[map[string]bool]

	// 弹出菜单（Popover）开关
	composeMenuOpen *ui.Signal[bool]
	sortMenuOpen    *ui.Signal[bool]
	filterMenuOpen  *ui.Signal[bool]
	snoozeMenuOpen  *ui.Signal[bool]
	moreMenuOpen    *ui.Signal[bool]

	// 快捷回复抽屉
	quickReplyOpen *ui.Signal[bool]
	quickReplyMode *ui.Signal[string]
	quickReplyText *ui.Signal[string]

	// 弹窗（Dialog）
	composeOpen        *ui.Signal[bool]
	composeTo          *ui.Signal[string]
	composeSubject     *ui.Signal[string]
	composeBody        *ui.Signal[string]
	manageAccountsOpen *ui.Signal[bool]
	changelogOpen      *ui.Signal[bool]

	// ⌘K 命令面板
	palette *command.State

	// 通知事件流
	toastSig *ui.Signal[toastEvent]

	// 可选：真机运行时同步系统窗口深浅色外观
	onThemeChange func(dark bool)

	// 派生 Memo
	filteredEmails *ui.Memo[[]EmailItem]
	inboxCount     *ui.Memo[int]
	unreadCount    *ui.Memo[int]
	flaggedCount   *ui.Memo[int]
	draftsCount    *ui.Memo[int]
	personalCount  *ui.Memo[int]
	selectedEmail  *ui.Memo[*EmailItem]
	activeFilterN  *ui.Memo[int]
}

func NewMailModel() *MailModel {
	m := &MailModel{
		emails:             ui.NewSignalFunc(initialEmails(), nil),
		activeFolder:       ui.NewSignal(FolderAllInbox),
		activeAccount:      ui.NewSignal(AccountAll),
		searchQuery:        ui.NewSignal(""),
		selectedID:         ui.NewSignal("mail-craft"),
		filterOnlyUnread:   ui.NewSignal(false),
		filterOnlyAttach:   ui.NewSignal(false),
		filterOnlyStar:     ui.NewSignal(false),
		sortMode:           ui.NewSignal("newest"),
		sidebarWidth:       ui.NewSignal[float32](236),
		listWidth:          ui.NewSignal[float32](364),
		workExpanded:       ui.NewSignal(true),
		personalExpanded:   ui.NewSignal(false),
		icloudExpanded:     ui.NewSignal(false),
		studioExpanded:     ui.NewSignal(false),
		darkMode:           ui.NewSignal(false),
		refreshAngle:       ui.NewSignal[float32](0),
		aiSummaryOpen:      ui.NewSignal(false),
		metaExpanded:       ui.NewSignal(true),
		aggregatedSenders:  ui.NewSignalFunc(map[string]bool{}, nil),
		composeMenuOpen:    ui.NewSignal(false),
		sortMenuOpen:       ui.NewSignal(false),
		filterMenuOpen:     ui.NewSignal(false),
		snoozeMenuOpen:     ui.NewSignal(false),
		moreMenuOpen:       ui.NewSignal(false),
		quickReplyOpen:     ui.NewSignal(false),
		quickReplyMode:     ui.NewSignal("回复"),
		quickReplyText:     ui.NewSignal(""),
		composeOpen:        ui.NewSignal(false),
		composeTo:          ui.NewSignal(""),
		composeSubject:     ui.NewSignal(""),
		composeBody:        ui.NewSignal(""),
		manageAccountsOpen: ui.NewSignal(false),
		changelogOpen:      ui.NewSignal(false),
		palette:            command.NewState(),
		toastSig:           ui.NewSignal(toastEvent{}),
	}

	m.inboxCount = ui.NewMemo(func() int {
		n := 0
		for _, e := range m.emails.Get() {
			if !e.Archived && !e.Deleted && e.Folder != FolderDrafts && e.Folder != FolderSent {
				n++
			}
		}
		return n
	})

	m.unreadCount = ui.NewMemo(func() int {
		n := 0
		for _, e := range m.emails.Get() {
			if !e.Archived && !e.Deleted && e.Unread {
				n++
			}
		}
		return n
	})

	m.flaggedCount = ui.NewMemo(func() int {
		n := 0
		for _, e := range m.emails.Get() {
			if !e.Archived && !e.Deleted && e.Starred {
				n++
			}
		}
		return n
	})

	m.draftsCount = ui.NewMemo(func() int {
		n := 0
		for _, e := range m.emails.Get() {
			if !e.Deleted && e.Folder == FolderDrafts {
				n++
			}
		}
		return n
	})

	m.personalCount = ui.NewMemo(func() int {
		n := 0
		for _, e := range m.emails.Get() {
			if !e.Archived && !e.Deleted && e.Account == AccountPers {
				n++
			}
		}
		return n
	})

	m.activeFilterN = ui.NewMemo(func() int {
		n := 0
		if m.filterOnlyUnread.Get() {
			n++
		}
		if m.filterOnlyAttach.Get() {
			n++
		}
		if m.filterOnlyStar.Get() {
			n++
		}
		return n
	})

	m.filteredEmails = ui.NewMemoFunc(func() []EmailItem {
		folder := m.activeFolder.Get()
		acct := m.activeAccount.Get()
		q := strings.ToLower(strings.TrimSpace(m.searchQuery.Get()))
		onlyUnread := m.filterOnlyUnread.Get()
		onlyAttach := m.filterOnlyAttach.Get()
		onlyStar := m.filterOnlyStar.Get()
		sortMode := m.sortMode.Get()

		list := m.emails.Get()
		out := make([]EmailItem, 0, len(list))
		for _, e := range list {
			if !matchFolder(e, folder) {
				continue
			}
			if acct != AccountAll && e.Account != acct {
				continue
			}
			if onlyUnread && !e.Unread {
				continue
			}
			if onlyAttach && !e.HasAttachment {
				continue
			}
			if onlyStar && !e.Starred {
				continue
			}
			if q != "" {
				hay := strings.ToLower(e.Sender + " " + e.Subject + " " + e.Preview + " " + e.AccountLabel)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			out = append(out, e)
		}

		switch sortMode {
		case "oldest":
			for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
				out[i], out[j] = out[j], out[i]
			}
		case "unread":
			// 未读置顶并保持原有相对顺序
			ordered := make([]EmailItem, 0, len(out))
			for _, e := range out {
				if e.Unread {
					ordered = append(ordered, e)
				}
			}
			for _, e := range out {
				if !e.Unread {
					ordered = append(ordered, e)
				}
			}
			out = ordered
		}
		return out
	}, nil)

	m.selectedEmail = ui.NewMemo(func() *EmailItem {
		id := m.selectedID.Get()
		for _, e := range m.emails.Get() {
			if e.ID == id {
				cp := e
				return &cp
			}
		}
		filtered := m.filteredEmails.Get()
		if len(filtered) > 0 {
			cp := filtered[0]
			return &cp
		}
		return nil
	})

	return m
}

func matchFolder(e EmailItem, folder FolderID) bool {
	switch folder {
	case FolderArchive:
		return e.Archived && !e.Deleted
	case FolderTrash:
		return e.Deleted
	case FolderDrafts:
		return !e.Deleted && e.Folder == FolderDrafts
	case FolderSent:
		return !e.Deleted && e.Folder == FolderSent
	case FolderAllUnread:
		return !e.Archived && !e.Deleted && e.Unread
	case FolderFlagged:
		return !e.Archived && !e.Deleted && e.Starred
	case FolderProduct, FolderDesign, FolderWeekly:
		return !e.Archived && !e.Deleted && e.Folder == folder
	default: // FolderAllInbox
		return !e.Archived && !e.Deleted && e.Folder != FolderDrafts && e.Folder != FolderSent
	}
}

func folderTitle(f FolderID) string {
	switch f {
	case FolderAllUnread:
		return "所有未读"
	case FolderFlagged:
		return "红旗邮件"
	case FolderDrafts:
		return "草稿箱"
	case FolderSent:
		return "已发送"
	case FolderProduct:
		return "产品研发"
	case FolderDesign:
		return "设计评审"
	case FolderWeekly:
		return "项目周报"
	case FolderArchive:
		return "归档"
	case FolderTrash:
		return "已删除"
	default:
		return "所有收件箱"
	}
}

func (m *MailModel) Notify(title string) {
	m.NotifyWithAction(title, "", nil)
}

func (m *MailModel) NotifyWithAction(title, action string, onAction func()) {
	prev := m.toastSig.Peek()
	m.toastSig.Set(toastEvent{
		seq: prev.seq + 1,
		toast: &ui.Toast{
			Title:    title,
			Action:   action,
			OnAction: onAction,
			Timeout:  3200 * time.Millisecond,
		},
	})
}

func (m *MailModel) SelectEmail(id string) {
	m.selectedID.Set(id)
	m.quickReplyOpen.Set(false)
	m.mutateEmail(id, func(e *EmailItem) {
		e.Unread = false
	})
}

func (m *MailModel) SelectFolder(f FolderID) {
	m.activeFolder.Set(f)
	if f == FolderProduct || f == FolderDesign || f == FolderWeekly {
		m.activeAccount.Set(AccountWork)
	}
	m.ensureSelectionVisible()
}

func (m *MailModel) SelectAccount(a AccountID) {
	m.activeAccount.Set(a)
	m.ensureSelectionVisible()
}

func (m *MailModel) ensureSelectionVisible() {
	list := m.filteredEmails.Peek()
	if len(list) == 0 {
		return
	}
	cur := m.selectedID.Peek()
	for _, e := range list {
		if e.ID == cur {
			return
		}
	}
	m.selectedID.Set(list[0].ID)
}

func (m *MailModel) mutateEmail(id string, fn func(e *EmailItem)) bool {
	cur := m.emails.Peek()
	next := make([]EmailItem, len(cur))
	copy(next, cur)
	changed := false
	for i := range next {
		if next[i].ID == id {
			fn(&next[i])
			changed = true
			break
		}
	}
	if changed {
		m.emails.Set(next)
	}
	return changed
}

func (m *MailModel) ToggleStar(id string) {
	var nowStarred bool
	if m.mutateEmail(id, func(e *EmailItem) {
		e.Starred = !e.Starred
		nowStarred = e.Starred
	}) {
		if nowStarred {
			m.Notify("已标星并加入红旗邮件")
		} else {
			m.Notify("已取消标星")
		}
	}
}

func (m *MailModel) MarkUnread(id string) {
	if m.mutateEmail(id, func(e *EmailItem) { e.Unread = true }) {
		m.Notify("已标记为未读")
	}
}

func (m *MailModel) ArchiveEmail(id string) {
	if !m.mutateEmail(id, func(e *EmailItem) { e.Archived = true }) {
		return
	}
	m.ensureSelectionVisible()
	m.NotifyWithAction("邮件已归档", "撤销", func() {
		m.mutateEmail(id, func(e *EmailItem) { e.Archived = false })
		m.selectedID.Set(id)
	})
}

func (m *MailModel) DeleteEmail(id string) {
	if !m.mutateEmail(id, func(e *EmailItem) { e.Deleted = true }) {
		return
	}
	m.ensureSelectionVisible()
	m.NotifyWithAction("已移至已删除", "撤销", func() {
		m.mutateEmail(id, func(e *EmailItem) { e.Deleted = false })
		m.selectedID.Set(id)
	})
}

func (m *MailModel) AggregateSender(sender string) {
	old := m.aggregatedSenders.Peek()
	next := make(map[string]bool, len(old)+1)
	for k, v := range old {
		next[k] = v
	}
	next[sender] = true
	m.aggregatedSenders.Set(next)
	m.NotifyWithAction(fmt.Sprintf("已为「%s」开启自动聚合", sender), "撤销", func() {
		cur := m.aggregatedSenders.Peek()
		cp := make(map[string]bool, len(cur))
		for k, v := range cur {
			if k != sender {
				cp[k] = v
			}
		}
		m.aggregatedSenders.Set(cp)
	})
}

func (m *MailModel) RefreshInbox() {
	m.refreshAngle.Set(m.refreshAngle.Peek() + 360)
	m.Notify("所有邮箱已是最新状态")
}

func (m *MailModel) OpenQuickReply(mode, preset string) {
	m.quickReplyMode.Set(mode)
	if preset != "" {
		m.quickReplyText.Set(preset)
	}
	m.quickReplyOpen.Set(true)
}

func (m *MailModel) SendQuickReply() {
	body := strings.TrimSpace(m.quickReplyText.Peek())
	if body == "" {
		m.Notify("请先输入回复内容")
		return
	}
	cur := m.selectedEmail.Peek()
	subject := "Re: 邮件回复"
	recipient := "team@studio.dev"
	if cur != nil {
		subject = "Re: " + cur.Subject
		recipient = cur.SenderEmail
	}
	m.appendSentEmail(recipient, subject, body)
	m.quickReplyText.Set("")
	m.quickReplyOpen.Set(false)
	m.Notify("回复已发送")
}

func (m *MailModel) OpenCompose(to, subject, body string) {
	m.composeTo.Set(to)
	m.composeSubject.Set(subject)
	m.composeBody.Set(body)
	m.composeOpen.Set(true)
}

func (m *MailModel) SendComposedEmail() {
	to := strings.TrimSpace(m.composeTo.Peek())
	sub := strings.TrimSpace(m.composeSubject.Peek())
	body := strings.TrimSpace(m.composeBody.Peek())
	if to == "" {
		to = "team@studio.dev"
	}
	if sub == "" {
		sub = "（无主题）"
	}
	if body == "" {
		body = "已通过 Plume 原型发送测试邮件。"
	}
	m.appendSentEmail(to, sub, body)
	m.composeOpen.Set(false)
	m.composeTo.Set("")
	m.composeSubject.Set("")
	m.composeBody.Set("")
	m.Notify("邮件已发送至 " + to)
}

func (m *MailModel) appendSentEmail(to, subject, body string) {
	now := time.Now()
	newItem := EmailItem{
		ID:           fmt.Sprintf("mail-sent-%d", now.UnixNano()),
		Sender:       "我 → " + to,
		SenderEmail:  "alex@studio.dev",
		Recipient:    to,
		AvatarText:   "A",
		AvatarColor:  colAccentBlue,
		Subject:      subject,
		Preview:      body,
		Account:      AccountWork,
		AccountLabel: "工作",
		Folder:       FolderSent,
		TimeShort:    now.Format("15:04"),
		TimeFull:     now.Format("2006/01/02 15:04"),
		TimeCN:       now.Format("2006年1月2日 15:04"),
		Paragraphs:   strings.Split(body, "\n"),
		AISummaryPoints: []string{
			"你刚刚发出的邮件，已自动归档至「已发送」。",
		},
	}
	cur := m.emails.Peek()
	next := make([]EmailItem, 0, len(cur)+1)
	next = append(next, newItem)
	next = append(next, cur...)
	m.emails.Set(next)
}

func (m *MailModel) ResetFilters() {
	m.searchQuery.Set("")
	m.activeAccount.Set(AccountAll)
	m.filterOnlyUnread.Set(false)
	m.filterOnlyAttach.Set(false)
	m.filterOnlyStar.Set(false)
	m.activeFolder.Set(FolderAllInbox)
	m.ensureSelectionVisible()
}
