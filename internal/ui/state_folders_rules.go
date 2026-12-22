package ui

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/KevinXC5/plume/internal/applog"
	"github.com/KevinXC5/plume/internal/mail"
)

func initAutoRules(engine *mail.Engine) []mail.AutoMoveRule {
	if engine == nil {
		return nil
	}
	return engine.Rules("")
}

func cloneFolderOrders(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return map[string][]string{}
	}
	out := make(map[string][]string, len(src))
	for k, v := range src {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// applyFolderOrder 按用户自定义文件夹顺序重排目录列表，未出现在自定义顺序中的新目录按原顺序追加在后。
func applyFolderOrder(folders []mail.Folder, order []string) []mail.Folder {
	if len(folders) <= 1 || len(order) == 0 {
		return folders
	}
	byID := make(map[string]mail.Folder, len(folders))
	for _, f := range folders {
		byID[f.ID] = f
	}
	used := make(map[string]bool, len(folders))
	out := make([]mail.Folder, 0, len(folders))
	for _, id := range order {
		if f, ok := byID[id]; ok && !used[id] {
			out = append(out, f)
			used[id] = true
		}
	}
	for _, f := range folders {
		if !used[f.ID] {
			out = append(out, f)
		}
	}
	return out
}

// OrderedFoldersForAccount 返回按用户自定义排序后的账号文件夹列表（订阅信号，供侧栏与菜单共享）。
func (m *MailModel) OrderedFoldersForAccount(acctID string) []mail.Folder {
	list := m.foldersByAcct.Get()[acctID]
	if len(list) == 0 {
		return nil
	}
	return applyFolderOrder(list, m.folderOrders.Get()[acctID])
}

// ReorderFolder 将指定账号内的文件夹 fromID 拖动排列至 toID 的位置，并持久化到用户偏好。
func (m *MailModel) ReorderFolder(acctID, fromID, toID string) {
	if acctID == "" || fromID == "" || toID == "" || fromID == toID {
		return
	}
	curFolders := applyFolderOrder(m.foldersByAcct.Peek()[acctID], m.folderOrders.Peek()[acctID])
	if len(curFolders) <= 1 {
		return
	}
	ids := make([]string, len(curFolders))
	fromIdx, toIdx := -1, -1
	for i, f := range curFolders {
		ids[i] = f.ID
		if f.ID == fromID {
			fromIdx = i
		}
		if f.ID == toID {
			toIdx = i
		}
	}
	if fromIdx < 0 || toIdx < 0 || fromIdx == toIdx {
		return
	}
	without := make([]string, 0, len(ids)-1)
	for i, id := range ids {
		if i != fromIdx {
			without = append(without, id)
		}
	}
	if toIdx > len(without) {
		toIdx = len(without)
	}
	nextOrder := make([]string, 0, len(ids))
	nextOrder = append(nextOrder, without[:toIdx]...)
	nextOrder = append(nextOrder, fromID)
	nextOrder = append(nextOrder, without[toIdx:]...)

	orders := cloneFolderOrders(m.folderOrders.Peek())
	orders[acctID] = nextOrder
	m.folderOrders.Set(orders)
	m.SavePrefs()
}

// MovableFoldersForAccount 返回指定账号下可用于移动邮件的目标文件夹列表（遵循侧栏自定义排序，过滤红旗与草稿）。
func (m *MailModel) MovableFoldersForAccount(acctID string) []mail.Folder {
	list := m.OrderedFoldersForAccount(acctID)
	if len(list) == 0 {
		return nil
	}
	out := make([]mail.Folder, 0, len(list))
	for _, f := range list {
		if f.Role == mail.RoleStarred || f.Role == mail.RoleDrafts {
			continue
		}
		out = append(out, f)
	}
	return out
}

// RuleTargetFoldersForAccount 返回自动移动规则可选的目标文件夹列表（遵循侧栏自定义排序，排除收件箱、红旗、草稿、已发送）。
func (m *MailModel) RuleTargetFoldersForAccount(acctID string) []mail.Folder {
	list := m.OrderedFoldersForAccount(acctID)
	if len(list) == 0 {
		return nil
	}
	out := make([]mail.Folder, 0, len(list))
	for _, f := range list {
		if f.Role == mail.RoleInbox || f.Role == mail.RoleStarred || f.Role == mail.RoleDrafts || f.Role == mail.RoleSent {
			continue
		}
		if strings.EqualFold(f.ID, "INBOX") {
			continue
		}
		out = append(out, f)
	}
	return out
}

// AccountLabelByID 返回账号的简短展示名称（优先 Label，其次邮箱地址）。
func (m *MailModel) AccountLabelByID(acctID string) string {
	for _, a := range m.accounts.Peek() {
		if a.ID == acctID {
			if strings.TrimSpace(a.Label) != "" {
				return a.Label
			}
			return a.Email
		}
	}
	return ""
}

// AccountEmailByID 返回账号邮箱地址。
func (m *MailModel) AccountEmailByID(acctID string) string {
	for _, a := range m.accounts.Peek() {
		if a.ID == acctID {
			return a.Email
		}
	}
	return ""
}

// IsMessageInFolder 判断邮件当前是否位于指定文件夹内。
func IsMessageInFolder(msg mail.Message, folderID string) bool {
	folderID = strings.TrimSpace(folderID)
	if folderID == "" {
		return false
	}
	for _, fid := range msg.FolderIDs {
		if strings.EqualFold(strings.TrimSpace(fid), folderID) {
			return true
		}
	}
	if strings.EqualFold(folderID, "INBOX") && msg.FolderRole == mail.RoleInbox && len(msg.FolderIDs) == 0 {
		return true
	}
	return false
}

// MoveMessagesToFolder 将单封或当前多选邮件云端移动至目标文件夹（0ms 乐观更新 + 单次批量 IMAP UID MOVE）。
func (m *MailModel) MoveMessagesToFolder(primary mail.Message, destFolder mail.Folder) {
	if strings.TrimSpace(destFolder.ID) == "" {
		return
	}
	allTargets := m.TargetMessagesFor(primary)
	if len(allTargets) == 0 {
		return
	}
	// 过滤同账号且尚未位于目标目录的邮件
	targets := make([]mail.Message, 0, len(allTargets))
	for _, t := range allTargets {
		if t.AccountID != primary.AccountID {
			continue
		}
		if IsMessageInFolder(t, destFolder.ID) {
			continue
		}
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		m.Notify("邮件已在「" + destFolder.Name + "」中")
		return
	}

	// 1. 乐观更新本地视图（零延迟响应）
	idSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		idSet[t.ID] = true
	}
	cur := m.messages.Peek()
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	var delta folderCountDeltaTracker
	for i := range next {
		if idSet[next[i].ID] {
			before := next[i]
			next[i].Deleted = destFolder.Role == mail.RoleTrash
			next[i].Archived = destFolder.Role == mail.RoleArchive
			next[i].FolderRole = destFolder.Role
			next[i].FolderIDs = []string{destFolder.ID}
			after := next[i]
			delta.recordTransition(&before, &after)
		}
	}
	m.messages.Set(next)
	m.applyFolderCountDeltas(&delta)
	m.ClearMultiSelection()
	m.ensureSelectionVisible()

	// 2. 后台执行单次云端批量 UID MOVE
	if m.engine != nil && primary.Provider != mail.ProviderDemo {
		acctID := primary.AccountID
		cpTargets := append([]mail.Message(nil), targets...)
		destID := destFolder.ID
		destName := destFolder.Name
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, err := m.engine.MoveMessages(ctx, acctID, cpTargets, destID)
			cancel()
			if err != nil {
				log.Printf("[mail] 云端移动邮件失败 (account=%s dest=%q): %s", acctID, destID, applog.Sanitize(err.Error()))
				m.reloadFromEngine()
				m.dispatch(func() {
					m.Notify("移至「" + destName + "」失败：" + err.Error())
				})
				return
			}
			m.reloadFromEngine()
		}()
	}

	if len(targets) > 1 {
		m.Notify(fmt.Sprintf("已将 %d 封邮件移至「%s」", len(targets), destFolder.Name))
	} else {
		m.Notify("已移至「" + destFolder.Name + "」")
	}
}

// SyncSingleAccount 立即同步指定账号的收件箱并刷新文件夹列表。
func (m *MailModel) SyncSingleAccount(acctID string) {
	if m.engine == nil || acctID == "" {
		return
	}
	m.beginFolderSyncOp(acctID, "INBOX")
	go func() {
		ok := false
		defer func() { m.endFolderSyncOp(acctID, "INBOX", ok) }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := m.engine.SyncAccount(ctx, acctID, mail.SyncOptions{
			FolderID: "INBOX",
			Priority: true,
		})
		cancel()
		if err != nil {
			log.Printf("[mail] 手动同步账号失败 (%s): %s", acctID, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				m.Notify("同步失败：" + err.Error())
			})
			return
		}
		ok = true
		m.reloadFromEngine()
		m.dispatch(func() {
			m.Notify("已刷新最新邮件")
		})
	}()
}

// SyncSingleFolder 立即同步指定账号的某个文件夹。
func (m *MailModel) SyncSingleFolder(acctID, folderID, folderName string) {
	if m.engine == nil || acctID == "" || folderID == "" {
		return
	}
	m.beginFolderSyncOp(acctID, folderID)
	go func() {
		ok := false
		defer func() { m.endFolderSyncOp(acctID, folderID, ok) }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := m.engine.SyncAccount(ctx, acctID, mail.SyncOptions{
			FolderID: folderID,
			Priority: true,
		})
		cancel()
		if err != nil {
			log.Printf("[mail] 同步文件夹失败 (%s/%s): %s", acctID, folderID, applog.Sanitize(err.Error()))
			m.dispatch(func() {
				m.Notify("同步「" + folderName + "」失败：" + err.Error())
			})
			return
		}
		ok = true
		m.reloadFromEngine()
		m.dispatch(func() {
			m.Notify("已同步「" + folderName + "」")
		})
	}()
}

// CopyAccountEmail 复制指定账号的邮箱地址到剪贴板。
func (m *MailModel) CopyAccountEmail(acctID string) {
	email := m.AccountEmailByID(acctID)
	if email == "" {
		return
	}
	m.CopyToClipboard(email, "邮箱地址")
}

// OpenAccountSettings 打开设置弹窗并定位到指定邮箱账号。
func (m *MailModel) OpenAccountSettings(acctID string) {
	m.settingsTab.Set("accounts")
	if acctID != "" {
		m.SelectManageAccount(acctID)
		m.settingsAccountsMode.Set("edit")
	} else {
		m.settingsAccountsMode.Set("")
	}
	m.settingsOpen.Set(true)
}

// OpenAutoRulesSettings 打开设置弹窗并直达「自动规则」标签页。
func (m *MailModel) OpenAutoRulesSettings(acctID string) {
	m.rulesFilterAcctID.Set(acctID)
	m.settingsTab.Set("rules")
	m.settingsOpen.Set(true)
}

// OpenCreateFolderDialog 打开「新建文件夹」弹窗。
func (m *MailModel) OpenCreateFolderDialog(acctID string, onCreated func(mail.Folder)) {
	if acctID == "" {
		accts := m.accounts.Peek()
		if len(accts) > 0 {
			acctID = accts[0].ID
		}
	}
	if acctID == "" || m.isDemoMode.Peek() {
		m.Notify("请先添加真实邮箱账号后再管理云端文件夹")
		return
	}
	m.folderDialogMode.Set("create")
	m.folderDialogAcctID.Set(acctID)
	m.folderDialogFolderID.Set("")
	m.folderDialogOldName.Set("")
	m.folderDialogName.Set("")
	m.folderDialogErr.Set("")
	m.folderDialogBusy.Set(false)
	m.folderDialogCallback = onCreated
	m.folderDialogOpen.Set(true)
}

// OpenRenameFolderDialog 打开「重命名文件夹」弹窗。
func (m *MailModel) OpenRenameFolderDialog(acctID, folderID, oldName string) {
	if acctID == "" || folderID == "" || m.isDemoMode.Peek() {
		return
	}
	m.folderDialogMode.Set("rename")
	m.folderDialogAcctID.Set(acctID)
	m.folderDialogFolderID.Set(folderID)
	m.folderDialogOldName.Set(oldName)
	m.folderDialogName.Set(oldName)
	m.folderDialogErr.Set("")
	m.folderDialogBusy.Set(false)
	m.folderDialogCallback = nil
	m.folderDialogOpen.Set(true)
}

// OpenDeleteFolderDialog 打开「删除文件夹」二次确认弹窗。
func (m *MailModel) OpenDeleteFolderDialog(acctID, folderID, folderName string) {
	if acctID == "" || folderID == "" || m.isDemoMode.Peek() {
		return
	}
	m.folderDialogMode.Set("delete")
	m.folderDialogAcctID.Set(acctID)
	m.folderDialogFolderID.Set(folderID)
	m.folderDialogOldName.Set(folderName)
	m.folderDialogName.Set("")
	m.folderDialogErr.Set("")
	m.folderDialogBusy.Set(false)
	m.folderDialogCallback = nil
	m.folderDialogOpen.Set(true)
}

// CloseFolderDialog 关闭文件夹管理弹窗。
func (m *MailModel) CloseFolderDialog() {
	if m.folderDialogBusy.Peek() {
		return
	}
	m.folderDialogOpen.Set(false)
	m.folderDialogErr.Set("")
	m.folderDialogCallback = nil
}

// SubmitFolderDialog 执行云端新建、重命名或删除文件夹。
func (m *MailModel) SubmitFolderDialog() {
	if m.folderDialogBusy.Peek() || m.engine == nil {
		return
	}
	mode := m.folderDialogMode.Peek()
	acctID := m.folderDialogAcctID.Peek()
	folderID := m.folderDialogFolderID.Peek()
	oldName := m.folderDialogOldName.Peek()
	newName := strings.TrimSpace(m.folderDialogName.Peek())
	cb := m.folderDialogCallback

	if mode == "create" || mode == "rename" {
		if newName == "" {
			m.folderDialogErr.Set("请输入文件夹名称")
			return
		}
		if mode == "rename" && newName == oldName {
			m.folderDialogOpen.Set(false)
			return
		}
	}

	m.folderDialogErr.Set("")
	m.folderDialogBusy.Set(true)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		switch mode {
		case "create":
			created, err := m.engine.CreateFolder(ctx, acctID, newName)
			if err != nil {
				m.dispatch(func() {
					m.folderDialogBusy.Set(false)
					m.folderDialogErr.Set(err.Error())
				})
				return
			}
			m.reloadFromEngine()
			m.dispatch(func() {
				m.folderDialogBusy.Set(false)
				m.folderDialogOpen.Set(false)
				m.folderDialogCallback = nil
				// 自动展开所属账号，方便立刻看到新建目录
				exp := copyBoolMap(m.expandedAcct.Peek())
				exp[acctID] = true
				m.expandedAcct.Set(exp)
				if cb != nil {
					cb(created)
				}
				m.Notify("已新建文件夹「" + created.Name + "」")
			})

		case "rename":
			renamed, err := m.engine.RenameFolder(ctx, acctID, folderID, newName)
			if err != nil {
				m.dispatch(func() {
					m.folderDialogBusy.Set(false)
					m.folderDialogErr.Set(err.Error())
				})
				return
			}
			m.reloadFromEngine()
			m.dispatch(func() {
				m.folderDialogBusy.Set(false)
				m.folderDialogOpen.Set(false)
				// 同步更新自定义文件夹排序中的旧 ID，保持排序位置不变
				orders := cloneFolderOrders(m.folderOrders.Peek())
				if ord := orders[acctID]; len(ord) > 0 {
					changed := false
					for i, id := range ord {
						if id == folderID {
							ord[i] = renamed.ID
							changed = true
						}
					}
					if changed {
						orders[acctID] = ord
						m.folderOrders.Set(orders)
						m.SavePrefs()
					}
				}
				if m.activeScope.Peek() == ScopeAccountFolder &&
					m.activeAccountID.Peek() == acctID &&
					m.activeFolderID.Peek() == folderID {
					m.activeFolderID.Set(renamed.ID)
					m.activeFolderTxt.Set(renamed.Name)
				}
				m.Notify("已重命名为「" + renamed.Name + "」")
			})

		case "delete":
			err := m.engine.DeleteFolder(ctx, acctID, folderID)
			if err != nil {
				m.dispatch(func() {
					m.folderDialogBusy.Set(false)
					m.folderDialogErr.Set(err.Error())
				})
				return
			}
			m.reloadFromEngine()
			m.dispatch(func() {
				m.folderDialogBusy.Set(false)
				m.folderDialogOpen.Set(false)
				if m.activeScope.Peek() == ScopeAccountFolder &&
					m.activeAccountID.Peek() == acctID &&
					m.activeFolderID.Peek() == folderID {
					m.SelectAccountFolder(acctID, "INBOX", "收件箱", mail.RoleInbox)
				}
				m.Notify("已删除文件夹「" + oldName + "」")
			})
		}
	}()
}

// suggestSubjectKeyword 从邮件主题中智能提取适合自动分类的关键词（如优先提取【标签】或[标签]内容）。
func suggestSubjectKeyword(subject string) string {
	s := strings.TrimSpace(subject)
	for _, pair := range [][2]string{{"【", "】"}, {"[", "]"}, {"「", "」"}} {
		if i := strings.Index(s, pair[0]); i >= 0 {
			rest := s[i+len(pair[0]):]
			if j := strings.Index(rest, pair[1]); j > 0 {
				if kw := strings.TrimSpace(rest[:j]); kw != "" {
					return kw
				}
			}
		}
	}
	runes := []rune(s)
	if len(runes) > 16 {
		return strings.TrimSpace(string(runes[:16]))
	}
	return s
}

// OpenCreateAutoRuleFromMessage 从右键邮件一键打开「自动移动规则」配置弹窗，自动预填发件人或主题关键词与推荐目标文件夹。
func (m *MailModel) OpenCreateAutoRuleFromMessage(msg mail.Message, matchType mail.AutoMoveRuleType) {
	if msg.AccountID == "" || m.isDemoMode.Peek() || msg.Provider == mail.ProviderDemo {
		m.Notify("请先添加真实邮箱账号后再配置自动移动规则")
		return
	}
	val := strings.TrimSpace(msg.FromEmail)
	display := strings.TrimSpace(msg.FromName)
	if matchType == mail.RuleMatchSubject {
		val = suggestSubjectKeyword(msg.Subject)
		display = ""
	}
	targetID := m.suggestTargetFolderID(msg.AccountID, msg.FromName, val)

	m.ruleDialogAcctID.Set(msg.AccountID)
	m.ruleDialogMatchType.Set(matchType)
	m.ruleDialogValue.Set(val)
	m.ruleDialogDisplay.Set(display)
	m.ruleDialogTargetID.Set(targetID)
	m.ruleDialogApplyNow.Set(true)
	m.ruleDialogErr.Set("")
	m.ruleDialogBusy.Set(false)
	m.ruleDialogOpen.Set(true)
}

// OpenCreateAutoRuleBlank 从设置页打开空白的「新建自动移动规则」弹窗。
func (m *MailModel) OpenCreateAutoRuleBlank(acctID string) {
	accts := m.accounts.Peek()
	if len(accts) == 0 || m.isDemoMode.Peek() {
		m.Notify("请先添加真实邮箱账号后再配置自动移动规则")
		return
	}
	if acctID == "" || !hasAccountID(accts, acctID) {
		acctID = accts[0].ID
	}
	targetID := m.suggestTargetFolderID(acctID, "", "")
	m.ruleDialogAcctID.Set(acctID)
	m.ruleDialogMatchType.Set(mail.RuleMatchSender)
	m.ruleDialogValue.Set("")
	m.ruleDialogDisplay.Set("")
	m.ruleDialogTargetID.Set(targetID)
	m.ruleDialogApplyNow.Set(true)
	m.ruleDialogErr.Set("")
	m.ruleDialogBusy.Set(false)
	m.ruleDialogOpen.Set(true)
}

func (m *MailModel) suggestTargetFolderID(acctID, fromName, keyword string) string {
	targets := m.RuleTargetFoldersForAccount(acctID)
	if len(targets) == 0 {
		return ""
	}
	// 若存在与发件人名称或关键词同名的自定义文件夹，优先自动选中
	hints := []string{strings.ToLower(strings.TrimSpace(fromName)), strings.ToLower(strings.TrimSpace(keyword))}
	for _, h := range hints {
		if h == "" {
			continue
		}
		for _, f := range targets {
			if f.Role == mail.RoleCustom && (strings.EqualFold(f.Name, h) || strings.Contains(strings.ToLower(f.Name), h)) {
				return f.ID
			}
		}
	}
	for _, f := range targets {
		if f.Role == mail.RoleCustom {
			return f.ID
		}
	}
	return targets[0].ID
}

// CloseRuleDialog 关闭自动移动规则创建弹窗。
func (m *MailModel) CloseRuleDialog() {
	if m.ruleDialogBusy.Peek() {
		return
	}
	m.ruleDialogOpen.Set(false)
	m.ruleDialogErr.Set("")
}

// SubmitRuleDialog 保存自动移动规则；若勾选「同时移动收件箱已有匹配邮件」，立即执行云端搜索并批量移动。
func (m *MailModel) SubmitRuleDialog() {
	if m.ruleDialogBusy.Peek() || m.engine == nil {
		return
	}
	acctID := strings.TrimSpace(m.ruleDialogAcctID.Peek())
	matchType := m.ruleDialogMatchType.Peek()
	val := strings.TrimSpace(m.ruleDialogValue.Peek())
	display := strings.TrimSpace(m.ruleDialogDisplay.Peek())
	targetID := strings.TrimSpace(m.ruleDialogTargetID.Peek())
	applyNow := m.ruleDialogApplyNow.Peek()

	targetName := targetID
	for _, f := range m.foldersByAcct.Peek()[acctID] {
		if f.ID == targetID {
			targetName = f.Name
			break
		}
	}

	rule := mail.AutoMoveRule{
		AccountID:        acctID,
		Enabled:          true,
		MatchType:        matchType,
		MatchValue:       val,
		MatchDisplayName: display,
		TargetFolderID:   targetID,
		TargetFolderName: targetName,
	}
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		m.ruleDialogErr.Set(err.Error())
		return
	}

	saved, err := m.engine.AddRule(rule)
	if err != nil {
		m.ruleDialogErr.Set(err.Error())
		return
	}
	m.autoRules.Set(m.engine.Rules(""))

	if !applyNow {
		m.ruleDialogOpen.Set(false)
		m.Notify("已创建自动移动规则，新邮件将自动移至「" + saved.TargetFolderName + "」")
		return
	}

	m.ruleDialogErr.Set("")
	m.ruleDialogBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		moved, applyErr := m.engine.ApplyAutoMoveRule(ctx, saved)
		cancel()
		m.reloadFromEngine()
		m.dispatch(func() {
			m.ruleDialogBusy.Set(false)
			m.ruleDialogOpen.Set(false)
			if applyErr != nil {
				m.Notify("规则已保存，但移动历史邮件失败：" + applyErr.Error())
				return
			}
			if moved > 0 {
				m.Notify(fmt.Sprintf("规则已生效，已将 %d 封历史邮件移至「%s」", moved, saved.TargetFolderName))
			} else {
				m.Notify("规则已生效，收件箱暂无匹配的存量邮件")
			}
		})
	}()
}

// ToggleAutoRule 启停自动移动规则。
func (m *MailModel) ToggleAutoRule(ruleID string, enabled bool) {
	if m.engine == nil || ruleID == "" {
		return
	}
	if err := m.engine.ToggleRule(ruleID, enabled); err != nil {
		m.Notify("更新规则失败：" + err.Error())
		return
	}
	m.autoRules.Set(m.engine.Rules(""))
}

// DeleteAutoRule 删除指定自动移动规则。
func (m *MailModel) DeleteAutoRule(ruleID string) {
	if m.engine == nil || ruleID == "" {
		return
	}
	if err := m.engine.DeleteRule(ruleID); err != nil {
		m.Notify("删除规则失败：" + err.Error())
		return
	}
	m.autoRules.Set(m.engine.Rules(""))
	m.Notify("已删除自动移动规则")
}

// RunAutoRuleNow 手动对收件箱存量邮件执行一次指定规则的云端归类。
func (m *MailModel) RunAutoRuleNow(rule mail.AutoMoveRule) {
	if m.engine == nil || rule.ID == "" || m.ruleRunningID.Peek() != "" {
		return
	}
	m.ruleRunningID.Set(rule.ID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		moved, err := m.engine.ApplyAutoMoveRule(ctx, rule)
		cancel()
		m.reloadFromEngine()
		m.dispatch(func() {
			m.ruleRunningID.Set("")
			if err != nil {
				m.Notify("执行规则失败：" + err.Error())
				return
			}
			if moved > 0 {
				m.Notify(fmt.Sprintf("已将 %d 封邮件移至「%s」", moved, rule.TargetFolderName))
			} else {
				m.Notify("收件箱暂无匹配的邮件")
			}
		})
	}()
}

func copyBoolMap(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src)+1)
	for k, v := range src {
		out[k] = v
	}
	return out
}

// folderShowsUnreadBadge 定义侧边栏子文件夹是否展示未读角标，同时作为账号未读汇总的统一口径，
// 确保账号行未读数与展开后各子文件夹角标严格一致：收件箱、自定义目录与垃圾邮件均展示未读角标，
// 已发送、草稿箱、已删除与归档不计入未读角标。
func folderShowsUnreadBadge(role mail.FolderRole) bool {
	switch role {
	case mail.RoleSent, mail.RoleDrafts, mail.RoleTrash, mail.RoleArchive:
		return false
	default:
		return true
	}
}

// folderCountDeltaTracker 追踪一组邮件乐观变更前后对各文件夹 Unread 与 Total 的净差值，
// 防止删空、移空或归档清空某文件夹后，侧边栏误回退读取过期的远端 Folder.Unread。
type folderCountDeltaTracker struct {
	unread map[acctFolderKey]int
	total  map[acctFolderKey]int
}

func msgCountsForFolderUnreadBadge(msg mail.Message) bool {
	isSnoozed := !msg.SnoozedUntil.IsZero()
	return msg.Unread && !msg.Deleted && !msg.Archived &&
		!(isSnoozed && msg.FolderRole == mail.RoleInbox) &&
		folderShowsUnreadBadge(msg.FolderRole)
}

func msgFolderIDsForBadge(msg mail.Message) []string {
	if len(msg.FolderIDs) > 0 {
		out := make([]string, 0, len(msg.FolderIDs))
		seen := make(map[string]struct{}, len(msg.FolderIDs))
		for _, fid := range msg.FolderIDs {
			fid = strings.TrimSpace(fid)
			if fid == "" {
				continue
			}
			low := strings.ToLower(fid)
			if _, ok := seen[low]; ok {
				continue
			}
			seen[low] = struct{}{}
			out = append(out, fid)
		}
		if len(out) > 0 {
			return out
		}
	}
	if idx := strings.IndexByte(msg.RemoteID, 0); idx > 0 {
		if box := strings.TrimSpace(msg.RemoteID[:idx]); box != "" {
			return []string{box}
		}
	}
	return nil
}

func (t *folderCountDeltaTracker) recordTransition(before, after *mail.Message) {
	if t == nil {
		return
	}
	if before != nil && before.AccountID != "" {
		beforeUnread := msgCountsForFolderUnreadBadge(*before)
		for _, fid := range msgFolderIDsForBadge(*before) {
			fk := acctFolderKey{acctID: before.AccountID, folderID: fid}
			if t.total == nil {
				t.total = make(map[acctFolderKey]int, 4)
			}
			t.total[fk]--
			if beforeUnread {
				if t.unread == nil {
					t.unread = make(map[acctFolderKey]int, 4)
				}
				t.unread[fk]--
			}
		}
	}
	if after != nil && after.AccountID != "" {
		afterUnread := msgCountsForFolderUnreadBadge(*after)
		for _, fid := range msgFolderIDsForBadge(*after) {
			fk := acctFolderKey{acctID: after.AccountID, folderID: fid}
			if t.total == nil {
				t.total = make(map[acctFolderKey]int, 4)
			}
			t.total[fk]++
			if afterUnread {
				if t.unread == nil {
					t.unread = make(map[acctFolderKey]int, 4)
				}
				t.unread[fk]++
			}
		}
	}
}

// applyFolderCountDeltas 将乐观邮件变更产生的文件夹未读/总数差值即时应用到 foldersByAcct。
func (m *MailModel) applyFolderCountDeltas(tracker *folderCountDeltaTracker) {
	if m == nil || tracker == nil || (len(tracker.unread) == 0 && len(tracker.total) == 0) {
		return
	}
	curMap := m.foldersByAcct.Peek()
	if len(curMap) == 0 {
		return
	}
	touchedAccts := make(map[string]struct{}, 2)
	for fk, d := range tracker.unread {
		if d != 0 {
			touchedAccts[fk.acctID] = struct{}{}
		}
	}
	for fk, d := range tracker.total {
		if d != 0 {
			touchedAccts[fk.acctID] = struct{}{}
		}
	}
	if len(touchedAccts) == 0 {
		return
	}
	resolveDelta := func(deltas map[acctFolderKey]int, acctID, folderID string) int {
		if len(deltas) == 0 {
			return 0
		}
		if d, ok := deltas[acctFolderKey{acctID: acctID, folderID: folderID}]; ok {
			return d
		}
		sum := 0
		for fk, v := range deltas {
			if v != 0 && fk.acctID == acctID && strings.EqualFold(fk.folderID, folderID) {
				sum += v
			}
		}
		return sum
	}

	var nextMap map[string][]mail.Folder
	for acctID := range touchedAccts {
		folders := curMap[acctID]
		if len(folders) == 0 {
			continue
		}
		var nextFolders []mail.Folder
		for i := range folders {
			ud := resolveDelta(tracker.unread, acctID, folders[i].ID)
			td := resolveDelta(tracker.total, acctID, folders[i].ID)
			if ud == 0 && td == 0 {
				continue
			}
			nextUnread := folders[i].Unread + ud
			if nextUnread < 0 {
				nextUnread = 0
			}
			nextTotal := folders[i].Total + td
			if nextTotal < 0 {
				nextTotal = 0
			}
			if nextUnread == folders[i].Unread && nextTotal == folders[i].Total {
				continue
			}
			if nextFolders == nil {
				nextFolders = append([]mail.Folder(nil), folders...)
			}
			nextFolders[i].Unread = nextUnread
			nextFolders[i].Total = nextTotal
		}
		if nextFolders != nil {
			if nextMap == nil {
				nextMap = make(map[string][]mail.Folder, len(curMap))
				for k, v := range curMap {
					nextMap[k] = v
				}
			}
			nextMap[acctID] = nextFolders
		}
	}
	if nextMap != nil {
		m.foldersByAcct.Set(nextMap)
	}
}

// computeSidebarBadgeIndex 单趟线性扫描汇总全部快捷视图、账号及文件夹的未读与徽章计数，
// 使用零分配结构体复合键消除热循环内的字符串拼接与重复扫描，将时间复杂度从 O((A+F+4)*N) 降至 O(N)。
func computeSidebarBadgeIndex(msgs []mail.Message, foldersByAcct map[string][]mail.Folder) sidebarBadgeIndex {
	res := sidebarBadgeIndex{
		acctUnread:   make(map[string]int, len(foldersByAcct)+2),
		folderUnread: make(map[acctFolderKey]int, 32),
	}

	type msgDedupKey struct {
		acctID string
		key    string
	}
	var (
		seenInbox   map[msgDedupKey]struct{}
		seenUnread  map[msgDedupKey]struct{}
		seenFlagged map[msgDedupKey]struct{}
		seenSnoozed map[msgDedupKey]struct{}
		seenDrafts  map[msgDedupKey]struct{}
	)
	dedupHit := func(m *map[msgDedupKey]struct{}, msg *mail.Message) bool {
		// 非 Gmail 单目录单份邮件无需重复哈希去重；若带 MessageID 仍对 Gmail/多目录副本严格去重
		if msg.MessageID == "" && len(msg.FolderIDs) <= 1 && msg.Provider != mail.ProviderGmail {
			return true
		}
		k := msgDedupKey{acctID: msg.AccountID, key: msg.MessageID}
		if k.key == "" {
			k.key = msg.ID
		}
		if *m == nil {
			*m = make(map[msgDedupKey]struct{}, 64)
		}
		if _, exists := (*m)[k]; exists {
			return false
		}
		(*m)[k] = struct{}{}
		return true
	}

	folderHasLocal := make(map[acctFolderKey]bool, 32)
	folderLocalUnread := make(map[acctFolderKey]int, 32)
	acctFallbackUnread := make(map[string]int, len(foldersByAcct)+2)
	acctInboxSynced := make(map[string]bool, len(foldersByAcct)+2)

	for i := range msgs {
		msg := &msgs[i]

		// 1. 顶部全局快捷视图统计
		isSnoozed := !msg.SnoozedUntil.IsZero()
		if !msg.Deleted {
			if isSnoozed && dedupHit(&seenSnoozed, msg) {
				res.snoozedCount++
			}
			if msg.Unread && !msg.Archived && !isSnoozed &&
				msg.FolderRole != mail.RoleSpam &&
				msg.FolderRole != mail.RoleTrash &&
				msg.FolderRole != mail.RoleSent &&
				msg.FolderRole != mail.RoleDrafts {
				if dedupHit(&seenUnread, msg) {
					res.allUnread++
				}
				if msg.FolderRole == mail.RoleInbox && dedupHit(&seenInbox, msg) {
					res.inboxUnread++
				}
			}
			if msg.Starred && dedupHit(&seenFlagged, msg) {
				res.flaggedCount++
			}
			if msg.FolderRole == mail.RoleDrafts && dedupHit(&seenDrafts, msg) {
				res.draftsCount++
			}
		}

		// 2. 文件夹级本地未读统计（统一按 folderShowsUnreadBadge 口径对齐，暂隐中的稍后提醒邮件到点前不计入收件箱未读）
		acctID := msg.AccountID
		countForFolderBadge := msg.Unread && !msg.Deleted && !msg.Archived &&
			!(isSnoozed && msg.FolderRole == mail.RoleInbox) &&
			folderShowsUnreadBadge(msg.FolderRole)
		if countForFolderBadge {
			acctFallbackUnread[acctID]++
		}
		if msg.FolderRole == mail.RoleInbox {
			acctInboxSynced[acctID] = true
		}
		for _, fid := range msg.FolderIDs {
			fk := acctFolderKey{acctID: acctID, folderID: fid}
			folderHasLocal[fk] = true
			if countForFolderBadge {
				folderLocalUnread[fk]++
			}
		}
		if msg.Provider == mail.ProviderDemo {
			if matchQuickView(*msg, ViewAllInbox) {
				fk := acctFolderKey{acctID: acctID, folderID: "INBOX"}
				folderHasLocal[fk] = true
				if msg.Unread && !msg.Deleted {
					folderLocalUnread[fk]++
				}
			}
			if matchQuickView(*msg, ViewFlagged) {
				fk := acctFolderKey{acctID: acctID, folderID: "STARRED"}
				folderHasLocal[fk] = true
				if msg.Unread && !msg.Deleted {
					folderLocalUnread[fk]++
				}
			}
		}
	}

	// 3. 结合尚未同步的远端文件夹 UNSEEN 计数计算每个子文件夹最终角标，
	// 并直接按可见子文件夹角标求和得到账号行角标，确保「账号行角标 == 下方所有子文件夹角标总和」。
	syncedLower := make(map[acctFolderKey]bool, len(folderHasLocal))
	for fk := range folderHasLocal {
		syncedLower[acctFolderKey{acctID: fk.acctID, folderID: strings.ToLower(strings.TrimSpace(fk.folderID))}] = true
	}
	localUnreadLower := make(map[acctFolderKey]int, len(folderLocalUnread))
	for fk, n := range folderLocalUnread {
		localUnreadLower[acctFolderKey{acctID: fk.acctID, folderID: strings.ToLower(strings.TrimSpace(fk.folderID))}] += n
	}

	for acctID, folders := range foldersByAcct {
		acctTotal := 0
		for _, f := range folders {
			if !folderShowsUnreadBadge(f.Role) {
				continue
			}
			fk := acctFolderKey{acctID: acctID, folderID: f.ID}
			low := strings.ToLower(strings.TrimSpace(f.ID))
			lowKey := acctFolderKey{acctID: acctID, folderID: low}
			var unread int
			switch {
			case folderHasLocal[fk]:
				unread = folderLocalUnread[fk]
			case (low == "inbox" && acctInboxSynced[acctID]) || syncedLower[lowKey]:
				// 大小写不一致但本地已同步该目录时以本地精确计数为准，避免叠加过期远端 UNSEEN
				unread = localUnreadLower[lowKey]
			case !f.LastSyncedAt.IsZero() && f.Total == 0:
				// 已同步且明确为空的文件夹不得回退读取过期的远端 UNSEEN 计数
				unread = 0
			case f.Unread > 0:
				unread = f.Unread
			}
			if unread > 0 {
				res.folderUnread[fk] = unread
				acctTotal += unread
			}
		}
		if acctTotal > 0 {
			res.acctUnread[acctID] = acctTotal
		}
	}
	// 尚未加载出文件夹列表的账号兜底使用本地统计
	for acctID, n := range acctFallbackUnread {
		if n > 0 && len(foldersByAcct[acctID]) == 0 {
			res.acctUnread[acctID] = n
		}
	}
	for fk, n := range folderLocalUnread {
		if n > 0 && len(foldersByAcct[fk.acctID]) == 0 {
			if _, exists := res.folderUnread[fk]; !exists {
				res.folderUnread[fk] = n
			}
		}
	}

	return res
}
