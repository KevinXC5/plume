package mail

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"time"
)

const rulesStoreFile = "rules.json"

// folderManagerProvider 由支持云端目录增删改的 Provider（如 IMAPProvider）实现。
type folderManagerProvider interface {
	CreateFolder(ctx context.Context, name string) (Folder, []Folder, error)
	RenameFolder(ctx context.Context, oldID, newName string) (Folder, []Folder, error)
	DeleteFolder(ctx context.Context, folderID string) ([]Folder, error)
}

// moveBatchProvider 由支持云端批量移动邮件的 Provider（如 IMAPProvider）实现。
type moveBatchProvider interface {
	MoveBatch(ctx context.Context, remoteIDs []string, destBox string) ([]string, error)
}

// searchAndMoveProvider 由支持免正文下载云端检索并批量移动的 Provider（如 IMAPProvider）实现。
type searchAndMoveProvider interface {
	SearchAndMove(ctx context.Context, srcBox, destBox string, rule AutoMoveRule) ([]string, error)
}

func (e *Engine) loadRules() {
	if e.store == nil {
		return
	}
	var list []AutoMoveRule
	if err := e.store.LoadJSON(rulesStoreFile, &list); err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[mail] 加载自动移动规则失败: %v", err)
		}
		return
	}
	for i := range list {
		list[i].Normalize()
	}
	e.mu.Lock()
	e.rules = list
	e.mu.Unlock()
}

func (e *Engine) saveRulesLocked() error {
	if e.store == nil {
		return nil
	}
	return e.store.SaveJSON(rulesStoreFile, e.rules)
}

// Rules 返回已配置的自动移动规则副本；accountID 为空时返回全部账号规则。
func (e *Engine) Rules(accountID string) []AutoMoveRule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.rules) == 0 {
		return nil
	}
	out := make([]AutoMoveRule, 0, len(e.rules))
	for _, r := range e.rules {
		if accountID == "" || r.AccountID == accountID {
			out = append(out, r)
		}
	}
	return out
}

// AddRule 新增一条自动移动规则并持久化到 rules.json；若存在同账号同条件同目标的重复规则则自动更新启用并返回。
func (e *Engine) AddRule(rule AutoMoveRule) (AutoMoveRule, error) {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return AutoMoveRule{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	for i := range e.rules {
		if e.rules[i].IsDuplicate(rule) {
			e.rules[i].Enabled = true
			if rule.Name != "" {
				e.rules[i].Name = rule.Name
			}
			if rule.MatchDisplayName != "" {
				e.rules[i].MatchDisplayName = rule.MatchDisplayName
			}
			if rule.TargetFolderName != "" {
				e.rules[i].TargetFolderName = rule.TargetFolderName
			}
			_ = e.saveRulesLocked()
			return e.rules[i], nil
		}
	}
	if rule.ID == "" {
		rule.ID = fmt.Sprintf("rule-%d", time.Now().UnixNano())
	}
	e.rules = append([]AutoMoveRule{rule}, e.rules...)
	if err := e.saveRulesLocked(); err != nil {
		return AutoMoveRule{}, err
	}
	return rule, nil
}

// UpdateRule 更新已有规则的匹配条件、目标目录或名称。
func (e *Engine) UpdateRule(rule AutoMoveRule) error {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.rules {
		if e.rules[i].ID == rule.ID {
			rule.MatchedCount = e.rules[i].MatchedCount
			if rule.CreatedAt.IsZero() {
				rule.CreatedAt = e.rules[i].CreatedAt
			}
			e.rules[i] = rule
			return e.saveRulesLocked()
		}
	}
	return errors.New("未找到对应规则")
}

// ToggleRule 启用或停用指定自动移动规则。
func (e *Engine) ToggleRule(ruleID string, enabled bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.rules {
		if e.rules[i].ID == ruleID {
			e.rules[i].Enabled = enabled
			return e.saveRulesLocked()
		}
	}
	return errors.New("未找到对应规则")
}

// DeleteRule 删除指定自动移动规则。
func (e *Engine) DeleteRule(ruleID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := make([]AutoMoveRule, 0, len(e.rules))
	found := false
	for _, r := range e.rules {
		if r.ID == ruleID {
			found = true
			continue
		}
		next = append(next, r)
	}
	if !found {
		return nil
	}
	e.rules = next
	return e.saveRulesLocked()
}

func (e *Engine) incrementRuleMatches(deltas map[string]int) {
	if len(deltas) == 0 {
		return
	}
	e.mu.Lock()
	changed := false
	for i := range e.rules {
		if d := deltas[e.rules[i].ID]; d > 0 {
			e.rules[i].MatchedCount += d
			changed = true
		}
	}
	if changed {
		_ = e.saveRulesLocked()
	}
	e.mu.Unlock()
}

// preserveFolderMeta 将本地记录的同步时间、UIDVALIDITY 与总数无损合并到远端最新目录列表中。
func preserveFolderMeta(existing, refreshed []Folder) []Folder {
	if len(refreshed) == 0 {
		return existing
	}
	byID := make(map[string]Folder, len(existing))
	for _, f := range existing {
		byID[f.ID] = f
	}
	out := make([]Folder, len(refreshed))
	for i, f := range refreshed {
		if prev, ok := byID[f.ID]; ok {
			if f.Total == 0 {
				f.Total = prev.Total
			}
			if f.UIDValidity == 0 {
				f.UIDValidity = prev.UIDValidity
			}
			if f.LastSyncedAt.IsZero() {
				f.LastSyncedAt = prev.LastSyncedAt
			}
		}
		out[i] = f
	}
	return out
}

// CreateFolder 在远端邮件服务器创建新文件夹，并同步更新内存与本地 SQLite 目录表。
func (e *Engine) CreateFolder(ctx context.Context, accountID, name string) (Folder, error) {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return Folder{}, err
	}
	fm, ok := prov.(folderManagerProvider)
	if !ok {
		return Folder{}, errors.New("当前邮箱类型暂不支持云端新建文件夹")
	}
	created, refreshed, err := fm.CreateFolder(ctx, name)
	if err != nil {
		return Folder{}, err
	}

	var foldersToSave []Folder
	e.mu.Lock()
	if len(refreshed) > 0 {
		merged := preserveFolderMeta(e.folders[accountID], refreshed)
		e.folders[accountID] = merged
		foldersToSave = append([]Folder(nil), merged...)
	} else {
		cur := append([]Folder(nil), e.folders[accountID]...)
		exists := false
		for _, f := range cur {
			if f.ID == created.ID {
				exists = true
				break
			}
		}
		if !exists {
			cur = append(cur, created)
			sortFolders(cur)
		}
		e.folders[accountID] = cur
		foldersToSave = append([]Folder(nil), cur...)
	}
	e.mu.Unlock()

	if e.db != nil && len(foldersToSave) > 0 {
		_ = e.db.ReplaceAccountFolders(accountID, foldersToSave)
	}
	return created, nil
}

// RenameFolder 在远端邮件服务器重命名自定义文件夹，并同步迁移本地缓存邮件、同步状态及自动移动规则目标。
func (e *Engine) RenameFolder(ctx context.Context, accountID, oldFolderID, newName string) (Folder, error) {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return Folder{}, err
	}
	fm, ok := prov.(folderManagerProvider)
	if !ok {
		return Folder{}, errors.New("当前邮箱类型暂不支持云端重命名文件夹")
	}
	renamed, refreshed, err := fm.RenameFolder(ctx, oldFolderID, newName)
	if err != nil {
		return Folder{}, err
	}

	var (
		foldersToSave []Folder
		updatedMsgs   []Message
	)
	oldKey := accountID + "\x00" + oldFolderID
	newKey := accountID + "\x00" + renamed.ID

	e.mu.Lock()
	// 1. 保留旧目录同步元数据到新目录，并刷新文件夹列表
	var oldMeta Folder
	for _, f := range e.folders[accountID] {
		if f.ID == oldFolderID {
			oldMeta = f
			break
		}
	}
	if len(refreshed) > 0 {
		merged := preserveFolderMeta(e.folders[accountID], refreshed)
		for i := range merged {
			if merged[i].ID == renamed.ID {
				if merged[i].Total == 0 {
					merged[i].Total = oldMeta.Total
				}
				if merged[i].UIDValidity == 0 {
					merged[i].UIDValidity = oldMeta.UIDValidity
				}
				if merged[i].LastSyncedAt.IsZero() {
					merged[i].LastSyncedAt = oldMeta.LastSyncedAt
				}
				break
			}
		}
		e.folders[accountID] = merged
		foldersToSave = append([]Folder(nil), merged...)
	} else {
		cur := append([]Folder(nil), e.folders[accountID]...)
		for i := range cur {
			if cur[i].ID == oldFolderID {
				cur[i].ID = renamed.ID
				cur[i].Name = renamed.Name
				break
			}
		}
		sortFolders(cur)
		e.folders[accountID] = cur
		foldersToSave = append([]Folder(nil), cur...)
	}

	// 2. 迁移同步冷却、UIDVALIDITY 与分页游标键
	if ts, ok := e.lastFolderSync[oldKey]; ok {
		delete(e.lastFolderSync, oldKey)
		e.lastFolderSync[newKey] = ts
	}
	if uv, ok := e.folderUIDValidity[oldKey]; ok {
		delete(e.folderUIDValidity, oldKey)
		e.folderUIDValidity[newKey] = uv
	}
	if pg, ok := e.folderPages[oldKey]; ok {
		delete(e.folderPages, oldKey)
		e.folderPages[newKey] = pg
	}

	// 3. 同步更新内存中属于旧文件夹的邮件（FolderIDs、RemoteID 与主键 ID 前缀，避免后续同步产生重复条目）
	msgs := e.messages[accountID]
	oldRemotePrefix := oldFolderID + "\x00"
	newRemotePrefix := renamed.ID + "\x00"
	oldIDPrefix := accountID + ":" + oldFolderID + ":"
	newIDPrefix := accountID + ":" + renamed.ID + ":"
	var idRenames []messageIDRename
	for i := range msgs {
		touched := false
		for j, fid := range msgs[i].FolderIDs {
			if fid == oldFolderID {
				if !touched {
					msgs[i].FolderIDs = append([]string(nil), msgs[i].FolderIDs...)
				}
				msgs[i].FolderIDs[j] = renamed.ID
				touched = true
			}
		}
		if strings.HasPrefix(msgs[i].RemoteID, oldRemotePrefix) {
			msgs[i].RemoteID = newRemotePrefix + strings.TrimPrefix(msgs[i].RemoteID, oldRemotePrefix)
			touched = true
		}
		if strings.HasPrefix(msgs[i].ID, oldIDPrefix) {
			oldID := msgs[i].ID
			newID := newIDPrefix + strings.TrimPrefix(oldID, oldIDPrefix)
			msgs[i].ID = newID
			if msgs[i].BodyHTMLRef != "" {
				msgs[i].BodyHTMLRef = formatSQLiteBodyRef(newID, msgs[i].BodyHTMLBytes)
			}
			if msgs[i].BodyTextRef != "" {
				msgs[i].BodyTextRef = formatSQLiteTextRef(newID, msgs[i].BodyTextBytes)
			}
			idRenames = append(idRenames, messageIDRename{
				OldID:     oldID,
				NewID:     newID,
				RemoteID:  msgs[i].RemoteID,
				FolderIDs: append([]string(nil), msgs[i].FolderIDs...),
			})
			touched = true
		} else if touched {
			updatedMsgs = append(updatedMsgs, msgs[i])
		}
	}
	e.messages[accountID] = msgs

	// 4. 联动更新指向旧文件夹的自动移动规则
	rulesChanged := false
	for i := range e.rules {
		if e.rules[i].AccountID == accountID && e.rules[i].TargetFolderID == oldFolderID {
			e.rules[i].TargetFolderID = renamed.ID
			e.rules[i].TargetFolderName = renamed.Name
			rulesChanged = true
		}
	}
	if rulesChanged {
		_ = e.saveRulesLocked()
	}
	e.mu.Unlock()

	if e.db != nil {
		if len(foldersToSave) > 0 {
			_ = e.db.ReplaceAccountFolders(accountID, foldersToSave)
		}
		if len(idRenames) > 0 {
			_ = e.db.RenameMessageIDs(idRenames)
		}
		if len(updatedMsgs) > 0 {
			_ = e.db.UpsertMessages(updatedMsgs)
		}
	}
	return renamed, nil
}

// DeleteFolder 在远端邮件服务器删除自定义文件夹，并清理本地缓存目录、对应邮件及停用关联规则。
func (e *Engine) DeleteFolder(ctx context.Context, accountID, folderID string) error {
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return err
	}
	fm, ok := prov.(folderManagerProvider)
	if !ok {
		return errors.New("当前邮箱类型暂不支持云端删除文件夹")
	}
	refreshed, err := fm.DeleteFolder(ctx, folderID)
	if err != nil {
		return err
	}

	var (
		foldersToSave []Folder
		removedIDs    []string
	)
	flightKey := accountID + "\x00" + folderID

	e.mu.Lock()
	if len(refreshed) > 0 {
		merged := preserveFolderMeta(e.folders[accountID], refreshed)
		e.folders[accountID] = merged
		foldersToSave = append([]Folder(nil), merged...)
	} else {
		cur := make([]Folder, 0, len(e.folders[accountID]))
		for _, f := range e.folders[accountID] {
			if f.ID != folderID {
				cur = append(cur, f)
			}
		}
		e.folders[accountID] = cur
		foldersToSave = append([]Folder(nil), cur...)
	}
	delete(e.lastFolderSync, flightKey)
	delete(e.folderUIDValidity, flightKey)
	delete(e.folderPages, flightKey)

	// 清理仅位于该已删目录中的本地缓存邮件
	curMsgs := e.messages[accountID]
	kept := make([]Message, 0, len(curMsgs))
	for _, m := range curMsgs {
		if slices.Contains(m.FolderIDs, folderID) {
			rest := make([]string, 0, len(m.FolderIDs))
			for _, fid := range m.FolderIDs {
				if fid != folderID {
					rest = append(rest, fid)
				}
			}
			if len(rest) == 0 {
				removedIDs = append(removedIDs, m.ID)
				continue
			}
			m.FolderIDs = rest
		}
		kept = append(kept, m)
	}
	e.messages[accountID] = kept

	// 自动停用指向已删除目录的规则，避免后续同步持续报错
	rulesChanged := false
	for i := range e.rules {
		if e.rules[i].AccountID == accountID && e.rules[i].TargetFolderID == folderID && e.rules[i].Enabled {
			e.rules[i].Enabled = false
			rulesChanged = true
		}
	}
	if rulesChanged {
		_ = e.saveRulesLocked()
	}
	e.mu.Unlock()

	if e.db != nil {
		if len(foldersToSave) > 0 {
			_ = e.db.ReplaceAccountFolders(accountID, foldersToSave)
		}
		if len(removedIDs) > 0 {
			_ = e.db.DeleteMessagesByIDs(removedIDs)
		}
	}
	return nil
}

// MoveMessages 将同账号下的一封或多封邮件在云端批量移动到指定目标文件夹，并单事务同步本地缓存。
func (e *Engine) MoveMessages(ctx context.Context, accountID string, msgs []Message, destFolderID string) (int, error) {
	destFolderID = strings.TrimSpace(destFolderID)
	if destFolderID == "" {
		return 0, errors.New("目标文件夹不能为空")
	}
	if len(msgs) == 0 {
		return 0, nil
	}
	prov, _, err := e.providerFor(accountID)
	if err != nil {
		return 0, err
	}

	remoteIDs := make([]string, 0, len(msgs))
	srcBoxes := make(map[string]struct{})
	seen := make(map[string]struct{}, len(msgs))
	for _, m := range msgs {
		if m.AccountID != accountID || strings.TrimSpace(m.RemoteID) == "" {
			continue
		}
		if _, dup := seen[m.RemoteID]; dup {
			continue
		}
		seen[m.RemoteID] = struct{}{}
		if box, _, perr := splitRemoteID(m.RemoteID); perr == nil && box != "" {
			if strings.EqualFold(box, destFolderID) {
				continue
			}
			srcBoxes[box] = struct{}{}
		}
		remoteIDs = append(remoteIDs, m.RemoteID)
	}
	if len(remoteIDs) == 0 {
		return 0, nil
	}

	var movedRemoteIDs []string
	if mp, ok := prov.(moveBatchProvider); ok {
		movedRemoteIDs, err = mp.MoveBatch(ctx, remoteIDs, destFolderID)
	} else {
		return 0, errors.New("当前邮箱类型暂不支持云端移动邮件")
	}
	// 即使分批移动中途报错，也必须同步已成功移走的邮件状态，避免本地缓存与云端失步
	if len(movedRemoteIDs) > 0 {
		e.applyMovedMessagesLocally(accountID, movedRemoteIDs, destFolderID, srcBoxes)
	}
	if err != nil {
		return len(movedRemoteIDs), err
	}
	return len(movedRemoteIDs), nil
}

// applyMovedMessagesLocally 在云端批量移动成功后，一次性更新内存缓存、pendingMoves 保护与 SQLite（单事务批提交）。
func (e *Engine) applyMovedMessagesLocally(accountID string, movedRemoteIDs []string, destFolderID string, srcBoxes map[string]struct{}) {
	if len(movedRemoteIDs) == 0 {
		return
	}
	movedSet := make(map[string]struct{}, len(movedRemoteIDs))
	for _, rid := range movedRemoteIDs {
		movedSet[rid] = struct{}{}
	}
	targetRole := e.folderRoleByID(accountID, destFolderID)

	var (
		updated        []Message
		updatedFolders []Folder
	)
	e.mu.Lock()
	list := e.messages[accountID]
	unreadDeltas := make(map[string]int)
	totalDeltas := make(map[string]int)
	for i := range list {
		if _, ok := movedSet[list[i].RemoteID]; !ok {
			continue
		}
		before := list[i]
		list[i].Deleted = targetRole == RoleTrash
		list[i].Archived = targetRole == RoleArchive
		list[i].FolderRole = targetRole
		list[i].FolderIDs = []string{destFolderID}
		after := list[i]
		recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, &after)
		updated = append(updated, after)
	}
	e.messages[accountID] = list
	if len(updated) > 0 {
		updatedFolders = e.applyFolderCountDeltasLocked(accountID, unreadDeltas, totalDeltas)
		e.bumpDataVersion()
	}
	e.mu.Unlock()

	for _, m := range updated {
		e.registerPendingMove(accountID, destFolderID, m)
	}
	if e.db != nil && len(updated) > 0 {
		_ = e.db.UpdateMessagesFlagsBatch(updated)
	}
	e.persistFolderCounts(accountID, updatedFolders)
	e.invalidateFolderSyncCooldown(accountID, destFolderID)
	for box := range srcBoxes {
		e.invalidateFolderSyncCooldown(accountID, box)
	}
}

// ApplyAutoMoveRule 对指定规则的收件箱全部历史存量邮件执行免正文云端检索与批量移动，
// 同时精准同步本地缓存并累加规则命中计数。
func (e *Engine) ApplyAutoMoveRule(ctx context.Context, rule AutoMoveRule) (int, error) {
	rule.Normalize()
	if err := rule.Validate(); err != nil {
		return 0, err
	}
	prov, _, err := e.providerFor(rule.AccountID)
	if err != nil {
		return 0, err
	}
	sp, ok := prov.(searchAndMoveProvider)
	if !ok {
		return 0, errors.New("当前邮箱类型暂不支持云端历史邮件自动移动")
	}

	movedRemoteIDs, err := sp.SearchAndMove(ctx, "INBOX", rule.TargetFolderID, rule)
	if len(movedRemoteIDs) > 0 {
		e.applyMovedMessagesLocally(rule.AccountID, movedRemoteIDs, rule.TargetFolderID, map[string]struct{}{"INBOX": {}})
		if rule.ID != "" {
			e.incrementRuleMatches(map[string]int{rule.ID: len(movedRemoteIDs)})
		}
	}
	if err != nil {
		return len(movedRemoteIDs), err
	}
	return len(movedRemoteIDs), nil
}

// applyInboxAutoMoveRules 在收件箱常规同步完成后自动匹配启用规则并执行云端批量移动。
// 无启用规则时为 O(1) 零分配快路径；返回未移走的邮件切片供通知系统使用，避免先弹窗再被规则移走的打扰。
func (e *Engine) applyInboxAutoMoveRules(ctx context.Context, accountID string, synced []Message) ([]Message, int) {
	if len(synced) == 0 {
		return synced, 0
	}

	e.mu.RLock()
	var activeRules []AutoMoveRule
	for _, r := range e.rules {
		if r.AccountID == accountID && r.Enabled && strings.TrimSpace(r.TargetFolderID) != "" && !strings.EqualFold(r.TargetFolderID, "INBOX") {
			activeRules = append(activeRules, r)
		}
	}
	var validFolders map[string]bool
	if len(activeRules) > 0 {
		validFolders = make(map[string]bool, len(e.folders[accountID]))
		for _, f := range e.folders[accountID] {
			validFolders[f.ID] = true
		}
	}
	e.mu.RUnlock()

	if len(activeRules) == 0 {
		return synced, 0
	}

	// 按目标文件夹聚合命中邮件，确保每个目标目录最多发起 1 次云端批量 UID MOVE
	type destBatch struct {
		msgs       []Message
		ruleCounts map[string]int
	}
	byDest := make(map[string]*destBatch)
	destOrder := make([]string, 0, len(activeRules))
	matchedMsgIDs := make(map[string]bool)

	for _, msg := range synced {
		if msg.Deleted || msg.Archived || !messageInInbox(msg) {
			continue
		}
		for _, rule := range activeRules {
			if len(validFolders) > 0 && !validFolders[rule.TargetFolderID] {
				continue
			}
			if rule.Matches(msg) {
				b, ok := byDest[rule.TargetFolderID]
				if !ok {
					b = &destBatch{ruleCounts: map[string]int{}}
					byDest[rule.TargetFolderID] = b
					destOrder = append(destOrder, rule.TargetFolderID)
				}
				b.msgs = append(b.msgs, msg)
				b.ruleCounts[rule.ID]++
				matchedMsgIDs[msg.ID] = true
				break
			}
		}
	}
	if len(destOrder) == 0 {
		return synced, 0
	}

	movedTotal := 0
	actuallyMovedIDs := make(map[string]bool, len(matchedMsgIDs))
	ruleDeltas := make(map[string]int)

	for _, destID := range destOrder {
		batch := byDest[destID]
		moveCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		n, err := e.MoveMessages(moveCtx, accountID, batch.msgs, destID)
		cancel()
		if err != nil {
			log.Printf("[mail] 自动规则云端移动失败 (account=%s dest=%q): %v", accountID, destID, err)
			continue
		}
		if n > 0 {
			movedTotal += n
			for _, m := range batch.msgs {
				actuallyMovedIDs[m.ID] = true
			}
			for rid, c := range batch.ruleCounts {
				ruleDeltas[rid] += c
			}
		}
	}
	if len(ruleDeltas) > 0 {
		e.incrementRuleMatches(ruleDeltas)
	}
	if len(actuallyMovedIDs) == 0 {
		return synced, 0
	}
	remaining := make([]Message, 0, len(synced)-len(actuallyMovedIDs))
	for _, m := range synced {
		if !actuallyMovedIDs[m.ID] {
			remaining = append(remaining, m)
		}
	}
	log.Printf("[mail] 自动规则归类完成 (account=%s): 自动云端移动 %d 封邮件", accountID, movedTotal)
	return remaining, movedTotal
}
