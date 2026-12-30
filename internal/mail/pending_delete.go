package mail

import (
	"strings"
	"time"
)

const pendingDeleteDoneTTL = 30 * time.Second

type pendingDeleteKind uint8

const (
	pendingDeleteTrash     pendingDeleteKind = 1
	pendingDeletePermanent pendingDeleteKind = 2
)

// pendingDeleteOp 记录本地已乐观提交但远端尚未完成（或刚完成）的移至废纸篓/彻底删除操作：
// 1. inFlight=true 期间，AllMessages/FoldersFor 对外隐藏或投影为废纸篓状态，避免 IMAP IDLE 或并发同步把待删邮件刷回 UI；
// 2. 远端确认后转为 inFlight=false 并保留短暂 doneAt 窗口，拦截在删除完成前已发起的滞后 SyncAccount 将旧快照写回缓存。
type pendingDeleteOp struct {
	accountID     string
	remoteID      string
	trashFolderID string
	kind          pendingDeleteKind
	fromTrash     bool
	inFlight      bool
	doneAt        time.Time
	seq           uint64
}

// BeginPendingTrash 登记一批正在移至废纸篓的邮件，返回本次操作的撤销清理序号。
func (e *Engine) BeginPendingTrash(msgs []Message) uint64 {
	if e == nil {
		return 0
	}
	return e.beginPendingDeletes(msgs, pendingDeleteTrash)
}

// BeginPendingPermanentDelete 登记一批正在彻底删除的邮件，返回本次操作的撤销清理序号。
func (e *Engine) BeginPendingPermanentDelete(msgs []Message) uint64 {
	if e == nil {
		return 0
	}
	return e.beginPendingDeletes(msgs, pendingDeletePermanent)
}

func (e *Engine) beginPendingDeletes(msgs []Message, kind pendingDeleteKind) uint64 {
	if len(msgs) == 0 {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pendingDeleteSeq++
	seq := e.pendingDeleteSeq
	trashByAcct := make(map[string]string)
	for _, m := range msgs {
		if m.Provider == ProviderDemo || m.AccountID == "" || m.RemoteID == "" {
			continue
		}
		trashID := ""
		if kind == pendingDeleteTrash {
			var ok bool
			trashID, ok = trashByAcct[m.AccountID]
			if !ok {
				trashID = e.folderIDByRoleLocked(m.AccountID, RoleTrash)
				trashByAcct[m.AccountID] = trashID
			}
		}
		key := pendingReadKey(m.AccountID, m.RemoteID)
		fromTrash := m.Deleted || m.FolderRole == RoleTrash
		if !fromTrash && trashID != "" {
			if box, _, err := splitRemoteID(m.RemoteID); err == nil && strings.EqualFold(box, trashID) {
				fromTrash = true
			}
		}
		e.pendingDeletes[key] = pendingDeleteOp{
			accountID:     m.AccountID,
			remoteID:      m.RemoteID,
			trashFolderID: trashID,
			kind:          kind,
			fromTrash:     fromTrash,
			inFlight:      true,
			seq:           seq,
		}
	}
	return seq
}

// EndPendingDeletes 仅清理仍属于本次 seq 且尚未完成的在途删除保护（用于失败/取消回滚）；
// 已成功转为 done 保护态或被更新一次操作覆盖的条目不受影响。
func (e *Engine) EndPendingDeletes(msgs []Message, seq uint64) {
	if e == nil || seq == 0 || len(msgs) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, m := range msgs {
		if m.AccountID == "" || m.RemoteID == "" {
			continue
		}
		key := pendingReadKey(m.AccountID, m.RemoteID)
		if cur, ok := e.pendingDeletes[key]; ok && cur.inFlight && cur.seq == seq {
			delete(e.pendingDeletes, key)
		}
	}
}

// ClearPendingDelete 主动解除单封邮件的删除保护（用于撤销移至废纸篓或从废纸篓还原）。
func (e *Engine) ClearPendingDelete(accountID, remoteID string) {
	if e == nil || accountID == "" || remoteID == "" {
		return
	}
	e.mu.Lock()
	delete(e.pendingDeletes, pendingReadKey(accountID, remoteID))
	e.mu.Unlock()
}

func (e *Engine) markPendingDeleteDone(accountID string, remoteIDs []string, kind pendingDeleteKind) {
	if e == nil || accountID == "" || len(remoteIDs) == 0 {
		return
	}
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	trashID := ""
	if kind == pendingDeleteTrash {
		trashID = e.folderIDByRoleLocked(accountID, RoleTrash)
	}
	for _, rid := range remoteIDs {
		if rid == "" {
			continue
		}
		key := pendingReadKey(accountID, rid)
		cur := e.pendingDeletes[key]
		cur.accountID = accountID
		cur.remoteID = rid
		cur.kind = kind
		if trashID != "" {
			cur.trashFolderID = trashID
		}
		cur.inFlight = false
		cur.doneAt = now
		e.pendingDeletes[key] = cur
	}
}

func (e *Engine) folderIDByRoleLocked(accountID string, role FolderRole) string {
	for _, f := range e.folders[accountID] {
		if f.Role == role {
			return f.ID
		}
	}
	return ""
}

// projectMessageForPendingDeleteLocked 在读取对外快照时应用仍在途的删除/移入废纸篓保护。
// 返回 (投影后邮件, 是否保留)；返回 false 表示该邮件应从对外快照中隐藏。
func (e *Engine) projectMessageForPendingDeleteLocked(m Message) (Message, bool) {
	if len(e.pendingDeletes) == 0 || m.AccountID == "" || m.RemoteID == "" {
		return m, true
	}
	op, ok := e.pendingDeletes[pendingReadKey(m.AccountID, m.RemoteID)]
	if !ok || !op.inFlight {
		return m, true
	}
	if op.kind == pendingDeletePermanent {
		return m, false
	}
	// 移至废纸篓：已在废纸篓的再次删除即彻底移除；否则投影到废纸篓目录
	if m.Deleted || m.FolderRole == RoleTrash {
		return m, false
	}
	m.Deleted = true
	m.Archived = false
	m.FolderRole = RoleTrash
	if op.trashFolderID != "" {
		m.FolderIDs = []string{op.trashFolderID}
	} else {
		m.FolderIDs = nil
	}
	return m, true
}

// filterPendingDeletesLocked 过滤掉并发或滞后同步拉回的待删除/刚删除邮件，防止重新写回本地缓存与界面。
func (e *Engine) filterPendingDeletesLocked(accountID string, syncStartedAt time.Time, msgs []Message) []Message {
	if len(e.pendingDeletes) == 0 || len(msgs) == 0 {
		return msgs
	}
	now := time.Now()
	var filtered []Message
	for i, m := range msgs {
		key := pendingReadKey(accountID, m.RemoteID)
		op, ok := e.pendingDeletes[key]
		drop := false
		if ok {
			if op.inFlight {
				if op.kind == pendingDeletePermanent || op.fromTrash {
					drop = true
				} else if !m.Deleted && m.FolderRole != RoleTrash {
					drop = true
				}
			} else if now.Sub(op.doneAt) > pendingDeleteDoneTTL {
				delete(e.pendingDeletes, key)
			} else if syncStartedAt.Before(op.doneAt) {
				if op.kind == pendingDeletePermanent || op.fromTrash {
					drop = true
				} else if !m.Deleted && m.FolderRole != RoleTrash {
					drop = true
				}
			}
		}
		if drop {
			if filtered == nil {
				filtered = make([]Message, 0, len(msgs)-1)
				filtered = append(filtered, msgs[:i]...)
			}
			continue
		}
		if filtered != nil {
			filtered = append(filtered, m)
		}
	}
	if filtered != nil {
		return filtered
	}
	return msgs
}

// preserveInFlightDeletedLocked 在常规同步替换最新窗口时保留仍在途删除的原缓存条目，
// 确保对外仍由 AllMessages 隐藏，同时万一远端删除失败时能完整恢复原正文与附件元数据。
func (e *Engine) preserveInFlightDeletedLocked(accountID string, prevMsgs, nextMsgs []Message) []Message {
	if len(e.pendingDeletes) == 0 || len(prevMsgs) == 0 {
		return nextMsgs
	}
	present := make(map[string]bool, len(nextMsgs))
	for _, m := range nextMsgs {
		present[m.ID] = true
	}
	var restore []Message
	for _, m := range prevMsgs {
		if present[m.ID] || m.RemoteID == "" {
			continue
		}
		if op, ok := e.pendingDeletes[pendingReadKey(accountID, m.RemoteID)]; ok && op.inFlight {
			restore = append(restore, m)
		}
	}
	if len(restore) == 0 {
		return nextMsgs
	}
	return append(nextMsgs, restore...)
}

func (e *Engine) pruneExpiredPendingDeletesLocked(now time.Time) {
	if len(e.pendingDeletes) == 0 {
		return
	}
	for k, op := range e.pendingDeletes {
		if !op.inFlight && now.Sub(op.doneAt) > pendingDeleteDoneTTL {
			delete(e.pendingDeletes, k)
		}
	}
}

// applyPendingDeleteFolderDeltasLocked 为 FoldersFor 快照扣除仍在途删除带来的未读/总数变化，避免侧栏角标闪回。
func (e *Engine) applyPendingDeleteFolderDeltasLocked(accountID string, out []Folder) {
	if len(e.pendingDeletes) == 0 || len(out) == 0 {
		return
	}
	prefix := accountID + "\x00"
	hasAccountPending := false
	for k, op := range e.pendingDeletes {
		if op.inFlight && strings.HasPrefix(k, prefix) {
			hasAccountPending = true
			break
		}
	}
	if !hasAccountPending {
		return
	}
	unreadDeltas := make(map[string]int)
	totalDeltas := make(map[string]int)
	for _, m := range e.messages[accountID] {
		if m.RemoteID == "" {
			continue
		}
		op, ok := e.pendingDeletes[pendingReadKey(accountID, m.RemoteID)]
		if !ok || !op.inFlight {
			continue
		}
		before := m
		after, keep := e.projectMessageForPendingDeleteLocked(m)
		if !keep {
			recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, nil)
		} else {
			recordFolderDeltaTransition(unreadDeltas, totalDeltas, &before, &after)
		}
	}
	if len(unreadDeltas) == 0 && len(totalDeltas) == 0 {
		return
	}
	for i := range out {
		if d := unreadDeltas[out[i].ID]; d != 0 {
			out[i].Unread = max(0, out[i].Unread+d)
		}
		if d := totalDeltas[out[i].ID]; d != 0 {
			out[i].Total = max(0, out[i].Total+d)
		}
	}
}
