package ui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/KevinXC5/plume/internal/mail"
)

type unsubscribeUIStatus int

const (
	unsubUIIdle unsubscribeUIStatus = iota
	unsubUIConfirmMailto
	unsubUIPending
	unsubUIDone
	unsubUINeedsBrowser
	unsubUIError
)

type unsubscribeUIState struct {
	Status     unsubscribeUIStatus
	Message    string
	BrowserURL string
}

// DetectUnsubscribeFor 自动检测单封邮件是否包含可用退订入口（优先邮件头，其次按需解析外置正文页脚链接）。
func (m *MailModel) DetectUnsubscribeFor(msg mail.Message) mail.UnsubscribeInfo {
	if info := mail.DetectMessageUnsubscribe(msg); info.Available() {
		return info
	}
	if m == nil {
		return mail.UnsubscribeInfo{}
	}
	bodyHTML := msg.BodyHTML
	if bodyHTML == "" && msg.HasHTML() {
		bodyHTML = m.ResolveMessageHTMLForRender(msg)
	}
	bodyText := msg.BodyText
	if bodyHTML == "" && bodyText == "" && msg.HasText() {
		bodyText = m.ResolveMessageText(msg)
	}
	if bodyHTML == msg.BodyHTML && bodyText == msg.BodyText {
		return mail.UnsubscribeInfo{}
	}
	return mail.DetectUnsubscribeFromContent(msg.ListUnsubscribe, msg.ListUnsubscribePost, bodyHTML, bodyText)
}

// UnsubscribeStateFor 返回指定邮件的响应式退订状态（读取信号建立依赖，并合并持久化已退订标记）。
func (m *MailModel) UnsubscribeStateFor(msg mail.Message) unsubscribeUIState {
	if m != nil && m.unsubscribeStates != nil {
		if st, ok := m.unsubscribeStates.Get()[msg.ID]; ok {
			return st
		}
	}
	if msg.Unsubscribed {
		return unsubscribeUIState{
			Status:  unsubUIDone,
			Message: "已完成退订",
		}
	}
	return unsubscribeUIState{Status: unsubUIIdle}
}

func (m *MailModel) setUnsubscribeUIState(msgID string, next unsubscribeUIState) {
	if m == nil || m.unsubscribeStates == nil || strings.TrimSpace(msgID) == "" {
		return
	}
	prev := m.unsubscribeStates.Peek()
	cp := make(map[string]unsubscribeUIState, len(prev)+1)
	for k, v := range prev {
		cp[k] = v
	}
	cp[msgID] = next
	m.unsubscribeStates.Set(cp)
}

func (m *MailModel) markMessageUnsubscribedInUI(msgID string) {
	if m == nil || strings.TrimSpace(msgID) == "" {
		return
	}
	cur := m.messages.Peek()
	changed := false
	next := make([]mail.Message, len(cur))
	copy(next, cur)
	for i := range next {
		if next[i].ID == msgID && !next[i].Unsubscribed {
			next[i].Unsubscribed = true
			changed = true
		}
	}
	if changed {
		m.messages.Set(next)
	}
	if sel := m.selectedMessage.Peek(); sel != nil && sel.ID == msgID && !sel.Unsubscribed {
		cp := *sel
		cp.Unsubscribed = true
		m.selectedMessage.Set(&cp)
	}
}

// TriggerUnsubscribe 在后台异步执行一键退订，期间展示等待旋转动效，完成后自动收敛状态。
func (m *MailModel) TriggerUnsubscribe(msg mail.Message, info mail.UnsubscribeInfo) {
	if m == nil || msg.ID == "" || !info.Available() {
		return
	}
	if m.unsubscribeStates != nil {
		if cur, ok := m.unsubscribeStates.Peek()[msg.ID]; ok && (cur.Status == unsubUIPending || cur.Status == unsubUIDone) {
			return
		}
	}
	if msg.Unsubscribed {
		return
	}
	// mailto: 退订需要真实发信，首次点击先明示目标邮箱与主题并等待用户二次确认，防误点静默发信
	if info.Method == mail.UnsubscribeMailto {
		confirmed := false
		if m.unsubscribeStates != nil {
			if cur, ok := m.unsubscribeStates.Peek()[msg.ID]; ok && cur.Status == unsubUIConfirmMailto {
				confirmed = true
			}
		}
		if !confirmed {
			m.setUnsubscribeUIState(msg.ID, unsubscribeUIState{
				Status:     unsubUIConfirmMailto,
				Message:    "将发送退订邮件至 " + info.Mailto + "（再次点击确认）",
				BrowserURL: info.FallbackURL,
			})
			return
		}
	}

	m.setUnsubscribeUIState(msg.ID, unsubscribeUIState{
		Status:     unsubUIPending,
		Message:    "正在后台提交退订请求…",
		BrowserURL: info.FallbackURL,
	})

	execFn := m.onUnsubscribeExec
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		go func() {
			select {
			case <-m.stopCh:
				cancel()
			case <-ctx.Done():
			}
		}()

		var res mail.UnsubscribeResult
		if execFn != nil {
			res = execFn(ctx, msg, info)
		} else {
			res = m.engine.UnsubscribeMessage(ctx, msg, info)
		}

		select {
		case <-m.stopCh:
			return
		default:
		}

		m.dispatch(func() {
			switch res.Status {
			case mail.UnsubscribeStatusDone:
				m.markMessageUnsubscribedInUI(msg.ID)
				m.setUnsubscribeUIState(msg.ID, unsubscribeUIState{
					Status:  unsubUIDone,
					Message: res.Message,
				})
			case mail.UnsubscribeStatusNeedsBrowser:
				browserURL := res.BrowserURL
				if browserURL == "" {
					browserURL = info.FallbackURL
				}
				m.setUnsubscribeUIState(msg.ID, unsubscribeUIState{
					Status:     unsubUINeedsBrowser,
					Message:    res.Message,
					BrowserURL: browserURL,
				})
			default:
				browserURL := res.BrowserURL
				if browserURL == "" {
					browserURL = info.FallbackURL
				}
				errMsg := strings.TrimSpace(res.Message)
				if errMsg == "" {
					errMsg = "后台退订失败，可重试"
				}
				m.setUnsubscribeUIState(msg.ID, unsubscribeUIState{
					Status:     unsubUIError,
					Message:    errMsg,
					BrowserURL: browserURL,
				})
			}
		})
	}()
}

// OpenUnsubscribeInBrowser 校验退订链接安全性后在系统默认浏览器打开（用于需网页确认或登录的退订页兜底）。
func (m *MailModel) OpenUnsubscribeInBrowser(rawURL string) {
	clean, err := mail.ValidateUnsubscribeURL(rawURL)
	if err != nil {
		if m != nil {
			m.Notify("无法打开不安全的退订链接")
		}
		return
	}
	if m != nil && m.onOpenExternalURL != nil {
		m.onOpenExternalURL(clean)
		return
	}
	go func() { _ = mygo.Shell.OpenExternal(clean) }()
}
