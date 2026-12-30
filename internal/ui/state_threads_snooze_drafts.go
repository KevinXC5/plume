package ui

import (
	"context"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/KevinXC5/plume/internal/mail"
)

// SnoozePresetOption 描述「稍后提醒」菜单中的预设时间项。
type SnoozePresetOption struct {
	Label     string
	TimeHint  string
	Target    time.Time
	ToastDesc string
}

// hasReplyOrForwardPrefix 判断邮件标题是否显式带有回复或转发前缀（如 Re: / 回复: / Fwd: / 转发:）。
func hasReplyOrForwardPrefix(sub string) bool {
	txt := strings.TrimSpace(sub)
	if txt == "" {
		return false
	}
	lower := strings.ToLower(txt)
	prefixes := []string{"re:", "re：", "fwd:", "fwd：", "fw:", "fw：", "回复:", "回复：", "转发:", "转发：", "答复:", "答复："}
	for _, p := range prefixes {
		if strings.HasPrefix(lower, p) {
			return strings.TrimSpace(txt[len(p):]) != ""
		}
	}
	return false
}

// extractParticipantEmails 提取一封邮件中出现的所有规范化小写邮箱地址，供无引用头时的保守回复关联校验。
func extractParticipantEmails(m mail.Message) []string {
	var out []string
	add := func(raw string) {
		em := strings.ToLower(strings.TrimSpace(extractEmailAddr(raw)))
		if em != "" && strings.Contains(em, "@") && !slices.Contains(out, em) {
			out = append(out, em)
		}
	}
	add(m.FromEmail)
	for _, r := range m.To {
		add(r)
	}
	for _, r := range m.Cc {
		add(r)
	}
	return out
}

func participantsCompatibleForSubjectFallback(a, b mail.Message) bool {
	// 若任一方未记录收件人列表（如简化测试样本），允许同标题回复归并；真实邮件均含 From+To 时须存在共同往来参与者。
	if len(a.To) == 0 && len(a.Cc) == 0 || len(b.To) == 0 && len(b.Cc) == 0 {
		return true
	}
	pa := extractParticipantEmails(a)
	pb := extractParticipantEmails(b)
	if len(pa) == 0 || len(pb) == 0 {
		return true
	}
	for _, ea := range pa {
		if slices.Contains(pb, ea) {
			return true
		}
	}
	return false
}

// computeThreadGroupKeys 基于 RFC 5322 引用链（Message-ID / In-Reply-To / References 及显式共享 ThreadID）
// 使用并查集（Union-Find）计算每封邮件所属的真实会话键：
//   - 优先按引用头跨标题变更精准串联同一场邮件对话；
//   - 无引用头时，仅当存在显式 Re:/回复:/Fwd: 前缀邮件且往来参与者兼容时才按规范化标题兜底归并；
//   - 两封既无引用关系、也无回复前缀的同名独立首发邮件（如不同来源的《电子发票》《工作周报》）保持独立不误合。
//
// 返回切片与 msgs 一一对应：属于多封会话组的元素返回 "thread\x00<acctID>\x00<root>"，单封独立邮件返回 ""。
func computeThreadGroupKeys(msgs []mail.Message) []string {
	n := len(msgs)
	out := make([]string, n)
	if n <= 1 {
		return out
	}

	byAcct := make(map[string][]int)
	for i := range msgs {
		byAcct[msgs[i].AccountID] = append(byAcct[msgs[i].AccountID], i)
	}

	for acctID, idxs := range byAcct {
		k := len(idxs)
		if k <= 1 {
			continue
		}
		parent := make([]int, k)
		for i := 0; i < k; i++ {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			for parent[x] != x {
				parent[x] = parent[parent[x]]
				x = parent[x]
			}
			return x
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra == rb {
				return
			}
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}

		// 1. 按 RFC 5322 Message-ID / In-Reply-To / References 及显式共享 ThreadID 精确连通
		tokenOwner := make(map[string]int, k*2)
		linkToken := func(localIdx int, tok string) {
			if tok == "" {
				return
			}
			if owner, exists := tokenOwner[tok]; exists {
				union(localIdx, owner)
			} else {
				tokenOwner[tok] = localIdx
			}
		}

		for li, gi := range idxs {
			m := msgs[gi]
			selfMid := mail.NormalizeMessageIDToken(m.MessageID)
			if selfMid != "" {
				linkToken(li, "mid:"+selfMid)
			}
			if irt := mail.NormalizeMessageIDToken(m.InReplyTo); irt != "" {
				linkToken(li, "mid:"+irt)
			}
			for _, r := range m.References {
				if ref := mail.NormalizeMessageIDToken(r); ref != "" {
					linkToken(li, "mid:"+ref)
				}
			}
			if rawTid := strings.TrimSpace(m.ThreadID); rawTid != "" {
				normTid := mail.NormalizeMessageIDToken(rawTid)
				if normTid != "" && normTid != selfMid {
					// 既兼容 ThreadID 指向根 Message-ID 的场景，也兼容显式共享会话号（如 "th-del"）
					linkToken(li, "mid:"+normTid)
					linkToken(li, "tid:"+normTid)
				}
			}
		}

		// 2. 保守回复标题兜底：仅当同规范化标题桶内确实存在带 Re:/回复:/Fwd: 前缀的回复/转发邮件时，才关联往来参与者兼容的同标题邮件
		type subBucket struct {
			members  []int
			hasReply bool
		}
		subBuckets := make(map[string]*subBucket)
		for li, gi := range idxs {
			sub := msgs[gi].Subject
			norm := normalizeThreadSubject(sub)
			if norm == "" {
				continue
			}
			b := subBuckets[norm]
			if b == nil {
				b = &subBucket{}
				subBuckets[norm] = b
			}
			b.members = append(b.members, li)
			if hasReplyOrForwardPrefix(sub) {
				b.hasReply = true
			}
		}
		for _, b := range subBuckets {
			if !b.hasReply || len(b.members) <= 1 {
				continue
			}
			anchor := b.members[0]
			for _, li := range b.members[1:] {
				if participantsCompatibleForSubjectFallback(msgs[idxs[anchor]], msgs[idxs[li]]) {
					union(anchor, li)
				}
			}
		}

		// 统计连通分量大小，仅成员数 >= 2 的真实往来才生成会话聚合键
		compSize := make(map[int]int, k)
		for li := 0; li < k; li++ {
			compSize[find(li)]++
		}
		for li, gi := range idxs {
			root := find(li)
			if compSize[root] >= 2 {
				out[gi] = "thread\x00" + acctID + "\x00" + msgs[idxs[root]].ID
			}
		}
	}
	return out
}

// sameThreadPeerIDs 找出列表中与 targetID 处于同一真实会话的所有邮件 ID 集合。
func sameThreadPeerIDs(msgs []mail.Message, targetID string) map[string]bool {
	keys := computeThreadGroupKeys(msgs)
	targetKey := ""
	for i := range msgs {
		if msgs[i].ID == targetID {
			targetKey = keys[i]
			break
		}
	}
	if targetKey == "" {
		return nil
	}
	peers := make(map[string]bool, 4)
	for i := range msgs {
		if keys[i] == targetKey {
			peers[msgs[i].ID] = true
		}
	}
	return peers
}

// BuildSnoozeMenuOptions 根据当前本地时间生成符合直觉的「稍后提醒」时间预设。
func BuildSnoozeMenuOptions(now time.Time) []SnoozePresetOption {
	local := now.Local()
	y, mo, d := local.Date()
	loc := local.Location()
	atClock := func(addDays, hour, minute int) time.Time {
		return time.Date(y, mo, d, hour, minute, 0, 0, loc).AddDate(0, 0, addDays)
	}

	var firstOpt SnoozePresetOption
	today18 := atClock(0, 18, 0)
	today21 := atClock(0, 21, 0)
	switch {
	case local.Add(30 * time.Minute).Before(today18):
		firstOpt = SnoozePresetOption{
			Label:     "今天晚些",
			TimeHint:  "18:00",
			Target:    today18,
			ToastDesc: "今天 18:00",
		}
	case local.Add(30 * time.Minute).Before(today21):
		firstOpt = SnoozePresetOption{
			Label:     "今晚晚些",
			TimeHint:  "21:00",
			Target:    today21,
			ToastDesc: "今晚 21:00",
		}
	default:
		later := local.Add(3 * time.Hour).Truncate(time.Minute)
		hint := later.Format("15:04")
		firstOpt = SnoozePresetOption{
			Label:     "3 小时后",
			TimeHint:  hint,
			Target:    later,
			ToastDesc: "3 小时后（" + hint + "）",
		}
	}

	tomorrow9 := atClock(1, 9, 0)
	tomorrow14 := atClock(1, 14, 0)

	daysUntilMon := (int(time.Monday) - int(local.Weekday()) + 7) % 7
	if daysUntilMon == 0 {
		daysUntilMon = 7
	}
	nextMon9 := atClock(daysUntilMon, 9, 0)

	return []SnoozePresetOption{
		firstOpt,
		{
			Label:     "明天上午",
			TimeHint:  "09:00",
			Target:    tomorrow9,
			ToastDesc: "明天 09:00",
		},
		{
			Label:     "明天下午",
			TimeHint:  "14:00",
			Target:    tomorrow14,
			ToastDesc: "明天 14:00",
		},
		{
			Label:     "下周一上午",
			TimeHint:  nextMon9.Format("01/02 09:00"),
			Target:    nextMon9,
			ToastDesc: "下周一 09:00",
		},
	}
}

// FormatSnoozeBadge 返回邮件列表与阅读区展示的紧凑提醒时间文案（如 "18:00"、"明天 09:00"、"01/05 09:00"）。
func FormatSnoozeBadge(until time.Time) string {
	if until.IsZero() {
		return ""
	}
	u := until.Local()
	now := time.Now().Local()
	uy, um, ud := u.Date()
	ny, nm, nd := now.Date()
	if uy == ny && um == nm && ud == nd {
		return "今天 " + u.Format("15:04")
	}
	tmY, tmM, tmD := now.AddDate(0, 0, 1).Date()
	if uy == tmY && um == tmM && ud == tmD {
		return "明天 " + u.Format("15:04")
	}
	return u.Format("01/02 15:04")
}

// SnoozeMessage 将指定邮件（及同聚合组/多选目标）设为在 until 时刻再次提醒：
// 立即持久化至本地 SQLite、在常规收件箱暂隐并顺延选中下一封，同时预约零轮询单次到期唤醒定时器。
func (m *MailModel) SnoozeMessage(id string, until time.Time, toastDesc string) {
	if m == nil || id == "" || until.IsZero() {
		return
	}
	cur := m.messages.Peek()
	var primary *mail.Message
	for i := range cur {
		if cur[i].ID == id {
			cp := cur[i]
			primary = &cp
			break
		}
	}
	if primary == nil {
		return
	}

	targets := m.TargetMessagesFor(*primary)
	if len(targets) == 0 {
		targets = []mail.Message{*primary}
	}
	targetSet := make(map[string]bool, len(targets))
	targetIDs := make([]string, 0, len(targets))
	for _, t := range targets {
		if !targetSet[t.ID] {
			targetSet[t.ID] = true
			targetIDs = append(targetIDs, t.ID)
		}
	}

	snap := m.captureSelectionSnapshot()
	prevUntilByID := make(map[string]time.Time, len(targetIDs))
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	changed := false
	for i := range next {
		if targetSet[next[i].ID] {
			prevUntilByID[next[i].ID] = next[i].SnoozedUntil
			next[i].SnoozedUntil = until
			changed = true
		}
	}
	if !changed {
		return
	}

	m.messages.Set(next)
	if m.engine != nil {
		_ = m.engine.SetMessagesSnooze(targetIDs, until)
	}
	m.ClearMultiSelection()
	if !(m.activeScope.Peek() == ScopeQuick && m.activeView.Peek() == ViewSnoozed) {
		m.selectNextAfterRemoval(snap, targetSet)
	}
	m.rescheduleSnoozeTimer()

	if strings.TrimSpace(toastDesc) == "" {
		toastDesc = FormatSnoozeBadge(until)
	}
	m.NotifyWithAction("已设为"+toastDesc+"再次提醒", "撤销", func() {
		m.restoreSnoozeSnapshot(prevUntilByID, id)
	})
}

func (m *MailModel) restoreSnoozeSnapshot(prevUntilByID map[string]time.Time, focusID string) {
	if m == nil || len(prevUntilByID) == 0 {
		return
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	byTime := make(map[int64][]string)
	timeVal := make(map[int64]time.Time)
	changed := false
	for i := range next {
		if prev, ok := prevUntilByID[next[i].ID]; ok {
			next[i].SnoozedUntil = prev
			key := int64(0)
			if !prev.IsZero() {
				key = prev.UnixNano()
			}
			byTime[key] = append(byTime[key], next[i].ID)
			timeVal[key] = prev
			changed = true
		}
	}
	if !changed {
		return
	}
	m.messages.Set(next)
	if m.engine != nil {
		for k, ids := range byTime {
			_ = m.engine.SetMessagesSnooze(ids, timeVal[k])
		}
	}
	if focusID != "" {
		m.selectionAnchorID = focusID
		m.selectedID.Set(focusID)
		m.activeReaderID.Set(focusID)
	}
	m.rescheduleSnoozeTimer()
}

// UnsnoozeMessage 立即取消指定邮件（或多选目标）的稍后提醒，将其恢复显示在收件箱中。
func (m *MailModel) UnsnoozeMessage(id string) {
	if m == nil || id == "" {
		return
	}
	cur := m.messages.Peek()
	var primary *mail.Message
	for i := range cur {
		if cur[i].ID == id {
			cp := cur[i]
			primary = &cp
			break
		}
	}
	if primary == nil {
		return
	}
	targets := m.TargetMessagesFor(*primary)
	if len(targets) == 0 {
		targets = []mail.Message{*primary}
	}
	targetSet := make(map[string]bool, len(targets))
	var targetIDs []string
	for _, t := range targets {
		if !targetSet[t.ID] {
			targetSet[t.ID] = true
			targetIDs = append(targetIDs, t.ID)
		}
	}

	snap := m.captureSelectionSnapshot()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	changed := false
	for i := range next {
		if targetSet[next[i].ID] && !next[i].SnoozedUntil.IsZero() {
			next[i].SnoozedUntil = time.Time{}
			changed = true
		}
	}
	if !changed {
		return
	}
	m.messages.Set(next)
	if m.engine != nil {
		_ = m.engine.SetMessagesSnooze(targetIDs, time.Time{})
	}
	m.ClearMultiSelection()
	if m.activeScope.Peek() == ScopeQuick && m.activeView.Peek() == ViewSnoozed {
		m.selectNextAfterRemoval(snap, targetSet)
	}
	m.rescheduleSnoozeTimer()
	m.Notify("已取消稍后提醒，邮件已恢复至收件箱")
}

// ProcessDueSnoozes 检查并唤醒截至 now 所有已到期的「稍后提醒」邮件：
// 清除 SnoozedUntil、标记未读回浮至收件箱、持久化写入 SQLite，并触发应用内横幅与系统桌面提醒。
func (m *MailModel) ProcessDueSnoozes(now time.Time) []mail.Message {
	if m == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	cur := m.messages.Peek()
	var dueIDs []string
	for i := range cur {
		if !cur[i].Deleted && !cur[i].SnoozedUntil.IsZero() && !cur[i].SnoozedUntil.After(now) {
			dueIDs = append(dueIDs, cur[i].ID)
		}
	}
	if len(dueIDs) == 0 {
		return nil
	}

	dueSet := make(map[string]bool, len(dueIDs))
	for _, id := range dueIDs {
		dueSet[id] = true
	}
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	woken := make([]mail.Message, 0, len(dueIDs))
	for i := range next {
		if dueSet[next[i].ID] {
			next[i].SnoozedUntil = time.Time{}
			next[i].Unread = true
			woken = append(woken, next[i])
		}
	}
	m.messages.Set(next)
	if m.engine != nil {
		_ = m.engine.WakeSnoozedMessages(dueIDs)
	}
	m.emitSnoozeWakeNotification(woken)
	return woken
}

func (m *MailModel) emitSnoozeWakeNotification(woken []mail.Message) {
	if len(woken) == 0 {
		return
	}
	first := woken[0]
	var acct mail.AccountConfig
	for _, a := range m.accounts.Peek() {
		if a.ID == first.AccountID {
			acct = a
			break
		}
	}
	if acct.ID == "" {
		acct = mail.AccountConfig{
			ID:       first.AccountID,
			Provider: first.Provider,
			Label:    first.AccountLabel,
			ColorHex: first.AccountColorHex,
		}
	}

	if m.onSnoozeWakeNotify != nil {
		m.onSnoozeWakeNotify(mail.NewMailEvent{
			Account:  acct,
			Messages: woken,
		})
		return
	}

	snap := m.BackgroundSnapshot()
	if !snap.NotifyEnabled || !snap.NotifyInAppPopup {
		return
	}
	msgsCopy := make([]mail.Message, len(woken))
	copy(msgsCopy, woken)
	if !snap.NotifyPreview {
		for i := range msgsCopy {
			msgsCopy[i].Snippet = "已隐藏正文预览"
		}
	}
	m.showMailPopupWithKind(mail.NewMailEvent{
		Account:  acct,
		Messages: msgsCopy,
	}, true)
}

func (m *MailModel) showMailPopupWithKind(ev mail.NewMailEvent, isSnoozeWake bool) {
	if len(ev.Messages) == 0 {
		return
	}
	m.dispatch(func() {
		m.newMailSeq++
		seq := m.newMailSeq
		first := ev.Messages[0]
		otpCode := ""
		if m.notifyPreview.Peek() {
			for i := range ev.Messages {
				if c := m.ExtractVerificationCodeFor(ev.Messages[i]); c != "" {
					first = ev.Messages[i]
					otpCode = c
					break
				}
			}
		}
		m.newMailPopup.Set(&NewMailPopupItem{
			Seq:              seq,
			Message:          first,
			Account:          ev.Account,
			ExtraCount:       len(ev.Messages) - 1,
			IsSnoozeWake:     isSnoozeWake,
			VerificationCode: otpCode,
		})
		if m.win == nil {
			return
		}
		time.AfterFunc(8*time.Second, func() {
			select {
			case <-m.stopCh:
				return
			default:
			}
			m.DismissNewMailPopup(seq)
		})
	})
}

// rescheduleSnoozeTimer 维护全局唯一指向最早到期邮件的单次定时器（无待提醒邮件或无窗口测试态零定时器运行，静置 0.0% CPU）。
func (m *MailModel) rescheduleSnoozeTimer() {
	if m == nil {
		return
	}
	now := time.Now()
	// 先立即处理任何已跨过当前时间点的提醒
	_ = m.ProcessDueSnoozes(now)

	var earliest time.Time
	for _, msg := range m.messages.Peek() {
		if msg.Deleted || msg.SnoozedUntil.IsZero() {
			continue
		}
		if earliest.IsZero() || msg.SnoozedUntil.Before(earliest) {
			earliest = msg.SnoozedUntil
		}
	}

	m.snoozeMu.Lock()
	if m.snoozeTimer != nil {
		m.snoozeTimer.Stop()
		m.snoozeTimer = nil
	}
	m.snoozeSeq++
	seq := m.snoozeSeq
	if earliest.IsZero() || m.win == nil {
		m.snoozeMu.Unlock()
		return
	}
	delay := time.Until(earliest)
	if delay < 50*time.Millisecond {
		delay = 50 * time.Millisecond
	}
	m.snoozeTimer = time.AfterFunc(delay, func() {
		select {
		case <-m.stopCh:
			return
		default:
		}
		m.dispatch(func() {
			m.snoozeMu.Lock()
			stale := m.snoozeSeq != seq
			if !stale {
				m.snoozeTimer = nil
			}
			m.snoozeMu.Unlock()
			if stale {
				return
			}
			m.ProcessDueSnoozes(time.Now())
			m.rescheduleSnoozeTimer()
		})
	})
	m.snoozeMu.Unlock()
}

// IsDraftMessage 判断指定邮件是否属于可继续编辑的草稿邮件。
func IsDraftMessage(msg mail.Message) bool {
	return !msg.Deleted && msg.FolderRole == mail.RoleDrafts
}

func cleanDraftSubjectForEdit(sub string) string {
	s := strings.TrimSpace(sub)
	for strings.HasPrefix(s, "[草稿]") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "[草稿]"))
	}
	if s == "（无主题）" || s == "(无主题)" {
		return ""
	}
	return s
}

// OpenDraftCompose 从草稿箱打开指定草稿继续编辑，完整恢复收件人、抄送、主题、正文、引用链与附件，
// 另存到本机时保留云端原稿。
func (m *MailModel) OpenDraftCompose(draft mail.Message) {
	if m == nil {
		return
	}
	// 部分正文可能缺少后续 MIME 分段，不能用不完整的附件清单开启编辑。
	if draft.BodyTruncated && !draft.BodyFullLoaded && !draft.IsLocalDraft() {
		m.ensureFullBodyForID(draft.ID)
		m.Notify("正在加载完整草稿，请稍后再编辑")
		return
	}
	draftCopy := draft
	fromID := m.resolveComposeFromID(draft.AccountID)
	subject := cleanDraftSubjectForEdit(draft.Subject)
	rawHTML := strings.TrimSpace(m.ResolveMessageHTML(draft))
	rawText := strings.TrimSpace(m.ResolveMessageText(draft))
	if rawText == "" && rawHTML != "" {
		rawText = strings.TrimSpace(mail.HTMLToPlainText(rawHTML))
	}

	var (
		localAtts []mail.OutgoingAttachment
		missing   []draftAttachment
	)
	for i, att := range draft.Attachments {
		if att.Inline {
			continue
		}
		lp := strings.TrimSpace(att.LocalPath)
		if lp != "" {
			if fi, err := os.Stat(lp); err == nil && fi.Mode().IsRegular() {
				mt := strings.TrimSpace(att.ContentType)
				if mt == "" {
					mt = mime.TypeByExtension(filepath.Ext(att.Filename))
				}
				localAtts = append(localAtts, mail.OutgoingAttachment{
					Path:     lp,
					Filename: att.Filename,
					MIMEType: mt,
					Size:     fi.Size(),
				})
				continue
			}
		}
		if draft.Provider != mail.ProviderDemo || lp != "" {
			missing = append(missing, draftAttachment{index: i, att: att})
		}
	}

	refsHeader := ""
	if len(draft.References) > 0 {
		wrapped := make([]string, 0, len(draft.References))
		for _, r := range draft.References {
			tok := mail.NormalizeMessageIDToken(r)
			if tok != "" {
				wrapped = append(wrapped, "<"+tok+">")
			}
		}
		refsHeader = strings.Join(wrapped, " ")
	}
	inReplyToHeader := strings.TrimSpace(draft.InReplyTo)
	if inReplyToHeader != "" && !strings.HasPrefix(inReplyToHeader, "<") {
		inReplyToHeader = "<" + inReplyToHeader + ">"
	}

	m.beginComposeSession()
	m.composeDraftSource = &draftCopy
	m.confirmSendPending.Set(false)
	m.composeTitle.Set("编辑草稿")
	m.composeFromID.Set(fromID)
	m.composeTo.Set(strings.Join(draft.To, ", "))
	m.composeCc.Set(strings.Join(draft.Cc, ", "))
	m.composeCcExpanded.Set(len(draft.Cc) > 0)
	m.CloseComposeContactPicker()
	m.composeSubject.Set(subject)
	// 草稿正文中已包含上次保存时的内容与签名，默认不再重复叠加第二道签名（用户可随时手动开启）
	sigText, _ := m.resolveDefaultAccountSignature(fromID)
	m.composeSigEnabled.Set(false)
	m.composeSigText.Set(sigText)
	m.composeBody.Set(rawText)
	m.composeBodyHTML.Set(rawHTML)
	m.composeMentionContext.Set("")
	m.composeEditorSeq.Set(m.composeEditorSeq.Peek() + 1)
	m.composeQuotedHeader.Set("")
	m.composeQuotedMeta.Set("")
	m.composeQuotedBody.Set("")
	m.composeQuotedHTML.Set("")
	m.composeIncludeQuote.Set(false)
	m.composeInReplyTo.Set(inReplyToHeader)
	m.composeReferences.Set(refsHeader)
	m.composeThreadID.Set(draft.ThreadID)
	m.composeAttachments.Set(localAtts)
	m.composeDraftState.Set(ActionIdle)
	m.composeSendState.Set(ActionIdle)
	m.composeFromMenuOpen.Set(false)
	m.composeOpen.Set(true)

	m.draftMissing.Set(missing)
	m.retryDraftAttachments()
}

// 每次打开新撰写窗口都使旧的编辑器快照和附件回调失效。
func (m *MailModel) beginComposeSession() {
	m.composeSessionID++
	m.composeClosing = false
	m.cancelDraftAttachmentRetry()
	m.composeDraftSource = nil
	m.composeSending.Set(false)
	m.draftAttachmentStatus.Set("")
	m.draftMissing.Set(nil)
}

func (m *MailModel) cancelDraftAttachmentRetry() {
	m.draftRetryMu.Lock()
	cancel := m.draftRetryCancel
	m.draftRetryCancel = nil
	m.draftRetryMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// 以原始位置区分同名、缺少 ID 的附件。重试与移除都只影响当前编辑副本。
type draftAttachment struct {
	index int
	att   mail.Attachment
}

func (m *MailModel) setFailedDraftAttachments(failed []draftAttachment) {
	m.draftMissing.Set(failed)
	if len(failed) > 0 {
		m.draftAttachmentStatus.Set(fmt.Sprintf("%d 个附件未就绪，点击重试", len(failed)))
		return
	}
	m.draftAttachmentStatus.Set("")
}

func (m *MailModel) removeFailedDraftAttachment(item draftAttachment) {
	if m.draftAttachmentStatus.Peek() == draftLoading {
		return
	}
	missing := m.draftMissing.Peek()
	if i := slices.Index(missing, item); i >= 0 {
		m.setFailedDraftAttachments(slices.Delete(slices.Clone(missing), i, i+1))
		m.confirmSendPending.Set(false)
	}
}

const draftLoading = "正在加载草稿附件…"

func (m *MailModel) draftAttachmentsBlocked() bool {
	if status := m.draftAttachmentStatus.Peek(); status != "" {
		m.confirmSendPending.Set(false)
		m.Notify(status)
		return true
	}
	return false
}

// 仅重试缺少的文件，保留用户已编辑的正文及本次新增或删除的附件。
func (m *MailModel) retryDraftAttachments() {
	if m.composeDraftSource == nil || len(m.draftMissing.Peek()) == 0 || m.draftAttachmentStatus.Peek() == draftLoading {
		return
	}
	draft := *m.composeDraftSource
	missing := slices.Clone(m.draftMissing.Peek())
	session := m.composeSessionID
	m.draftAttachmentStatus.Set(draftLoading)

	opCtx, opCancel := context.WithCancel(context.Background())
	m.draftRetryMu.Lock()
	if m.draftRetryCancel != nil {
		m.draftRetryCancel()
	}
	m.draftRetryCancel = opCancel
	m.draftRetryMu.Unlock()

	go func() {
		defer opCancel()
		go func() {
			select {
			case <-m.stopCh:
				opCancel()
			case <-opCtx.Done():
			}
		}()

		var failed []draftAttachment
		var fetched []mail.OutgoingAttachment
		var tempFiles []string
		cleanupTempFiles := func() {
			for _, p := range tempFiles {
				_ = os.Remove(p)
			}
		}
		for _, att := range missing {
			if opCtx.Err() != nil {
				cleanupTempFiles()
				return
			}
			file, isTemp, err := m.loadDraftAttachmentWithContext(opCtx, draft, att.att)
			if err != nil {
				if opCtx.Err() != nil {
					cleanupTempFiles()
					return
				}
				failed = append(failed, att)
				continue
			}
			fetched = append(fetched, file)
			if isTemp {
				tempFiles = append(tempFiles, file.Path)
			}
		}
		if opCtx.Err() != nil {
			cleanupTempFiles()
			return
		}
		m.dispatch(func() {
			if session != m.composeSessionID || !m.composeOpen.Peek() {
				cleanupTempFiles()
				return
			}
			if len(fetched) > 0 {
				cur := slices.Clone(m.composeAttachments.Peek())
				m.composeAttachments.Set(append(cur, fetched...))
			}
			m.setFailedDraftAttachments(failed)
		})
	}()
}

func (m *MailModel) loadDraftAttachment(draft mail.Message, att mail.Attachment) (mail.OutgoingAttachment, error) {
	file, _, err := m.loadDraftAttachmentWithContext(context.Background(), draft, att)
	return file, err
}

func (m *MailModel) loadDraftAttachmentWithContext(parentCtx context.Context, draft mail.Message, att mail.Attachment) (mail.OutgoingAttachment, bool, error) {
	var empty mail.OutgoingAttachment
	if draft.IsLocalDraft() || draft.Provider == mail.ProviderDemo {
		fi, err := os.Stat(att.LocalPath)
		if err != nil || !fi.Mode().IsRegular() {
			return empty, false, os.ErrNotExist
		}
		return mail.OutgoingAttachment{Path: att.LocalPath, Filename: att.Filename, MIMEType: att.ContentType, Size: fi.Size()}, false, nil
	}
	if m.engine == nil || m.engine.Store() == nil || draft.RemoteID == "" {
		return empty, false, os.ErrNotExist
	}
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
	defer cancel()
	data, err := m.engine.DownloadAttachment(ctx, draft.AccountID, draft.RemoteID, att.ID)
	if err != nil {
		return empty, false, err
	}
	// 服务器允许合法的空文件。仅在已知附件非空却没有收到数据时阻止提交。
	if len(data) == 0 && att.Size > 0 {
		return empty, false, fmt.Errorf("未收到草稿附件内容")
	}
	dir := filepath.Join(m.engine.Store().AttachmentsDir(), "drafts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return empty, false, err
	}
	f, err := os.CreateTemp(dir, "draft-*")
	if err != nil {
		return empty, false, err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return empty, false, err
	}
	name := sanitizeAttachmentFilename(att.Filename)
	if name == "plume-attachment" && strings.TrimSpace(att.Filename) == "" {
		name = "附件"
	}
	return mail.OutgoingAttachment{Path: f.Name(), Filename: name, MIMEType: att.ContentType, Size: int64(len(data))}, true, nil
}

// removeReplacedDraft 在草稿成功发送或另存为新版草稿后自动清理原草稿记录。
func (m *MailModel) removeReplacedDraft(prevDraft *mail.Message, newSavedID string) {
	if m == nil || prevDraft == nil || prevDraft.ID == "" || prevDraft.ID == newSavedID {
		return
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, 0, len(cur))
	removed := false
	for _, item := range cur {
		if item.ID == prevDraft.ID {
			removed = true
			continue
		}
		next = append(next, item)
	}
	if removed {
		m.messages.Set(next)
		m.ensureSelectionVisible()
	}
	if m.engine != nil && prevDraft.Provider != mail.ProviderDemo {
		draftCopy := *prevDraft
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = m.engine.DeleteDraftMessage(ctx, draftCopy)
		}()
	}
}
