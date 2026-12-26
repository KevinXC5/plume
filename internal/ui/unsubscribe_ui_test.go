package ui

import (
	"context"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestReaderUnsubscribePendingDoneAndNeedsBrowserFlow(t *testing.T) {
	m := NewMailModel(nil, true)

	subMsg := mail.Message{
		ID:                  "unsub-1",
		AccountID:           "acct-demo",
		FromName:            "Tech Weekly",
		FromEmail:           "digest@techweekly.example.com",
		Subject:             "本周技术周刊 #128",
		Snippet:             "AI 与系统工程精选内容",
		BodyText:            "本周精选内容...",
		ListUnsubscribe:     "<https://techweekly.example.com/unsub/oneclick>",
		ListUnsubscribePost: "List-Unsubscribe=One-Click",
		Date:                time.Now(),
	}
	fallbackMsg := mail.Message{
		ID:        "unsub-2",
		AccountID: "acct-demo",
		FromName:  "优惠资讯",
		FromEmail: "promo@shop.example.com",
		Subject:   "会员周末特惠活动",
		Snippet:   "全场限时 8 折",
		BodyHTML:  `<html><body><p>会员专享优惠</p><footer><a href="https://shop.example.com/mail/unsubscribe?id=88">点此退订</a></footer></body></html>`,
		Date:      time.Now().Add(-time.Minute),
	}
	normalMsg := mail.Message{
		ID:        "normal-3",
		AccountID: "acct-demo",
		FromName:  "林致远",
		FromEmail: "lin@studio.example.com",
		Subject:   "明早评审会议纪要",
		Snippet:   "请查收评审纪要。",
		BodyText:  "请查收评审纪要。",
		Date:      time.Now().Add(-2 * time.Minute),
	}

	m.messages.Set([]mail.Message{subMsg, fallbackMsg, normalMsg})
	m.SelectMessage(subMsg.ID)

	// 模拟真机 win.Update(fn)：将后台 goroutine 的信号写回全部收归主测试线程执行
	dispatchCh := make(chan func(), 16)
	m.dispatchFn = func(fn func()) {
		dispatchCh <- fn
	}
	drainOneDispatch := func() {
		select {
		case fn := <-dispatchCh:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("等待后台退订回调超时")
		}
	}

	proceedCh := make(chan struct{})
	var openedURL string
	m.onOpenExternalURL = func(rawURL string) {
		openedURL = rawURL
	}
	m.onUnsubscribeExec = func(_ context.Context, msg mail.Message, info mail.UnsubscribeInfo) mail.UnsubscribeResult {
		if msg.ID == subMsg.ID {
			<-proceedCh
			return mail.UnsubscribeResult{
				Status:  mail.UnsubscribeStatusDone,
				Method:  info.Method,
				Message: "已完成后台一键退订",
			}
		}
		return mail.UnsubscribeResult{
			Status:     mail.UnsubscribeStatusNeedsBrowser,
			Method:     info.Method,
			Message:    "该页面需手动点击确认退订，可在浏览器中打开",
			BrowserURL: info.URL,
		}
	}

	tt := myui.NewTester(BuildAppView(m), 1360, 860)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)

	// 1. 订阅邮件应显示「一键退订」按钮
	if _, ok := tt.Find("一键退订"); !ok {
		t.Fatal("订阅邮件正文顶部应显示「一键退订」按钮")
	}

	// 2. 点击「一键退订」立即进入退订中等待态
	if err := tt.Click("一键退订"); err != nil {
		t.Fatalf("点击「一键退订」失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if !tt.HasText("退订中…") {
		t.Fatal("点击退订后应显示「退订中…」等待态")
	}

	// 放行后台退订并在主测试线程收口写回，验证切换为「已退订」
	close(proceedCh)
	drainOneDispatch()
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("已退订") {
		t.Fatal("后台退订完成后应切换为「已退订」")
	}

	// 切到普通邮件时退订条应完全消失
	m.SelectMessage(normalMsg.ID)
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("一键退订"); ok {
		t.Fatal("普通邮件不应显示「一键退订」按钮")
	}

	// 切回已退订邮件仍保持已退订态
	m.SelectMessage(subMsg.ID)
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("已退订") {
		t.Fatal("重新打开已退订邮件应保持「已退订」状态")
	}

	// 3. 测试正文退订链接遇到需网页确认时的兜底按钮
	m.SelectMessage(fallbackMsg.ID)
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("一键退订"); err != nil {
		t.Fatalf("点击正文退订链接邮件的「一键退订」失败: %v", err)
	}
	drainOneDispatch()
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("在浏览器打开退订"); err != nil {
		t.Fatalf("点击「在浏览器打开退订」失败: %v", err)
	}
	if openedURL != "https://shop.example.com/mail/unsubscribe?id=88" {
		t.Fatalf("打开浏览器退订链接异常: got=%q", openedURL)
	}

	// 4. 切换 Smartisan 风格确认双主题零信号违规
	m.SetUIStyle(store.UIStyleSmartisan)
	m.SelectMessage(subMsg.ID)
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}
