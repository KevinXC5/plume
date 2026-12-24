package ui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestSearchFieldSelectorAndContactSuggestionZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	msgs := []mail.Message{
		{
			ID:        "m-from",
			AccountID: "demo-work",
			FromName:  "林晨",
			FromEmail: "linchen@example.org",
			To:        []string{"周明 <zhouming@example.org>"},
			Subject:   "周例会纪要",
			Snippet:   "本周进展正常",
			BodyText:  "请同步下周计划",
			Attachments: []mail.Attachment{
				{ID: "a1", Filename: "迭代排期.pdf", Size: 2048},
			},
			HasAttach:  true,
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-to",
			AccountID:  "demo-work",
			FromName:   "周明",
			FromEmail:  "zhouming@example.org",
			To:         []string{"林晨 <linchen@example.org>"},
			Subject:    "需求评审邀请",
			Snippet:    "请准时参会",
			BodyText:   "会议室 302",
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-subj",
			AccountID:  "demo-work",
			FromName:   "韩雪",
			FromEmail:  "hanxue@example.org",
			To:         []string{"团队 <team@example.org>"},
			Subject:    "关于林晨负责模块的发布说明",
			Snippet:    "发布窗口确认",
			BodyText:   "灰度比例 10%",
			FolderRole: mail.RoleInbox,
		},
		{
			ID:         "m-unrelated",
			AccountID:  "demo-work",
			FromName:   "系统通知",
			FromEmail:  "noreply@example.org",
			To:         []string{"我 <me@example.org>"},
			Subject:    "无关日志告警",
			Snippet:    "磁盘使用率正常",
			BodyText:   "无需处理",
			FolderRole: mail.RoleInbox,
		},
	}
	m.messages.Set(msgs)
	tt.Advance(100 * time.Millisecond)

	// 1. 搜索框为空时不显示搜索范围选项
	if _, ok := tt.Find("搜索范围：发件人"); ok {
		t.Fatal("搜索框为空时不应展开搜索范围筛选条")
	}

	// 2. 输入关键词「林晨」默认搜全部，并展开搜索范围条与联系人快捷项
	m.searchQuery.Set("林晨")
	tt.Advance(150 * time.Millisecond)
	if got := len(m.filteredMessages.Peek()); got != 3 {
		t.Fatalf("默认全部模式搜索「林晨」应命中 3 封，实际=%d", got)
	}
	for _, lbl := range []string{"搜索范围：全部", "搜索范围：发件人", "搜索范围：收件人", "搜索范围：主题", "搜索范围：正文", "搜索范围：附件"} {
		if _, ok := tt.Find(lbl); !ok {
			t.Fatalf("输入搜索词后应显示 %s 范围选项", lbl)
		}
	}
	if _, ok := tt.Find("按联系人检索：林晨"); !ok {
		t.Fatal("输入已知联系人姓名时应显示匹配联系人快捷项")
	}

	// 3. 切到「发件人」：仅命中 m-from；即使异常远端命中包含无关邮件也不应误显
	m.remoteSearchQuery.Set("林晨")
	m.remoteSearchField.Set(mail.SearchFieldFrom)
	m.remoteSearchHits.Set(map[string]bool{"m-unrelated": true})
	m.SetSearchField(mail.SearchFieldFrom)
	tt.Advance(100 * time.Millisecond)
	gotFrom := m.filteredMessages.Peek()
	if len(gotFrom) != 1 || gotFrom[0].ID != "m-from" {
		t.Fatalf("按发件人搜索「林晨」应仅命中 m-from 且过滤无关远端脏数据，实际=%+v", gotFrom)
	}

	// 3b. 切到「正文」和「全部」：正文已完整加载且不含关键词的无关邮件，同样不得被远端脏命中放行
	m.remoteSearchQuery.Set("林晨")
	m.remoteSearchField.Set(mail.SearchFieldBody)
	m.remoteSearchHits.Set(map[string]bool{"m-unrelated": true})
	m.SetSearchField(mail.SearchFieldBody)
	tt.Advance(100 * time.Millisecond)
	if gotBody := m.filteredMessages.Peek(); len(gotBody) != 0 {
		t.Fatalf("正文模式下正文已完整且不含关键词的无关邮件不得被远端脏命中放行，实际=%+v", gotBody)
	}

	m.remoteSearchQuery.Set("林晨")
	m.remoteSearchField.Set(mail.SearchFieldAll)
	m.remoteSearchHits.Set(map[string]bool{"m-unrelated": true})
	m.SetSearchField(mail.SearchFieldAll)
	tt.Advance(100 * time.Millisecond)
	for _, item := range m.filteredMessages.Peek() {
		if item.ID == "m-unrelated" {
			t.Fatal("全部模式下正文已完整且不含关键词的无关邮件不得被远端脏命中放行")
		}
	}

	// 4. 切到「收件人」与「主题」
	m.SetSearchField(mail.SearchFieldTo)
	tt.Advance(100 * time.Millisecond)
	gotTo := m.filteredMessages.Peek()
	if len(gotTo) != 1 || gotTo[0].ID != "m-to" {
		t.Fatalf("按收件人搜索「林晨」应仅命中 m-to，实际=%+v", gotTo)
	}

	m.SetSearchField(mail.SearchFieldSubject)
	tt.Advance(100 * time.Millisecond)
	gotSubj := m.filteredMessages.Peek()
	if len(gotSubj) != 1 || gotSubj[0].ID != "m-subj" {
		t.Fatalf("按主题搜索「林晨」应仅命中 m-subj，实际=%+v", gotSubj)
	}

	// 5. 按附件文件名搜索「排期」
	m.searchQuery.Set("排期")
	m.SetSearchField(mail.SearchFieldAttachment)
	tt.Advance(100 * time.Millisecond)
	gotAtt := m.filteredMessages.Peek()
	if len(gotAtt) != 1 || gotAtt[0].ID != "m-from" {
		t.Fatalf("按附件搜索「排期」应仅命中 m-from，实际=%+v", gotAtt)
	}

	// 6. 点击联系人快捷项：填入其邮箱并切回全往来检索
	m.ApplySearchContactSuggestion("linchen@example.org")
	tt.Advance(100 * time.Millisecond)
	if m.searchQuery.Peek() != "linchen@example.org" || m.searchField.Peek() != mail.SearchFieldAll {
		t.Fatalf("点击联系人快捷项应填入邮箱并复位到全部往来检索，query=%q field=%q", m.searchQuery.Peek(), m.searchField.Peek())
	}
	if got := len(m.filteredMessages.Peek()); got != 2 {
		t.Fatalf("按 linchen@example.org 检索应命中发件与收件共 2 封，实际=%d", got)
	}

	// 7. 清空搜索框后自动复位范围到全部
	m.SetSearchField(mail.SearchFieldFrom)
	m.searchQuery.Set("")
	tt.Advance(150 * time.Millisecond)
	if m.searchField.Peek() != mail.SearchFieldAll {
		t.Fatalf("清空搜索框后搜索范围应复位为全部，实际=%q", m.searchField.Peek())
	}

	assertZeroSignalViolations(t, tt)
}

func TestSearchHighlightSpansAndPreviewExcerpt(t *testing.T) {
	// 1. 中英文大小写不敏感切分与保留原文大小写
	spans := buildSearchHighlightSpans("Hello Plume 世界，plume 很好用", "plume 世界")
	var rebuilt string
	var hitTexts []string
	for _, sp := range spans {
		rebuilt += sp.Text
		if !reflect.ValueOf(sp.Style).IsZero() {
			hitTexts = append(hitTexts, sp.Text)
		}
	}
	if rebuilt != "Hello Plume 世界，plume 很好用" {
		t.Fatalf("高亮切片拼接应与原文完全一致，实际=%q", rebuilt)
	}
	if len(hitTexts) != 3 || hitTexts[0] != "Plume" || hitTexts[1] != "世界" || hitTexts[2] != "plume" {
		t.Fatalf("高亮命中词不符合预期，实际=%v", hitTexts)
	}

	// 2. 发件人邮箱命中但姓名不含词时自动附带邮箱供高亮
	disp := formatSearchSenderDisplay("林晨", "linchen@example.org", "linchen", mail.SearchFieldFrom)
	if disp != "林晨 (linchen@example.org)" {
		t.Fatalf("发件人邮箱命中应附带邮箱地址，实际=%q", disp)
	}
	if dispSame := formatSearchSenderDisplay("林晨", "linchen@example.org", "林晨", mail.SearchFieldFrom); dispSame != "林晨" {
		t.Fatalf("发件人姓名已命中时不应重复附带邮箱，实际=%q", dispSame)
	}

	// 3. 正文深处命中时应截取命中上下文窗口；按收件人/附件搜时应展示对应命中字段
	msg := mail.Message{
		FromName:  "周明",
		FromEmail: "zhouming@example.org",
		To:        []string{"林晨 <linchen@example.org>"},
		Subject:   "季度同步",
		Snippet:   "各位同事大家好，这是常规开场摘要内容。",
		BodyText:  "各位同事大家好，这是常规开场摘要内容。\n\n经过多轮评估与测试验证，最终联系人：林晨，联系电话：13800138000，请周五前反馈确认。",
		Attachments: []mail.Attachment{
			{ID: "att1", Filename: "季度压测报告.xlsx", Size: 4096},
		},
	}

	bodyPreview := buildSearchPreviewText(msg, "林晨", mail.SearchFieldBody)
	if bodyPreview == msg.Snippet || bodyPreview[0:3] != "…" {
		t.Fatalf("正文深处命中应截取带省略号的上下文片段，实际=%q", bodyPreview)
	}
	if len(buildSearchHighlightSpans(bodyPreview, "林晨")) < 2 {
		t.Fatalf("截取的正文片段应包含可高亮的关键词，实际=%q", bodyPreview)
	}

	toPreview := buildSearchPreviewText(msg, "linchen", mail.SearchFieldTo)
	if toPreview != "收件人：林晨 <linchen@example.org>" {
		t.Fatalf("按收件人搜索应展示命中的收件人行，实际=%q", toPreview)
	}

	attPreview := buildSearchPreviewText(msg, "压测报告", mail.SearchFieldAttachment)
	if attPreview != "附件：季度压测报告.xlsx" {
		t.Fatalf("按附件搜索应展示命中的附件名，实际=%q", attPreview)
	}
}

func TestExternalBodyFTSSearchExcerptHighlightZeroViolations(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New 失败: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine 失败: %v", err)
	}
	defer eng.Close()

	longBody := "各位领导、同事：\n根据集团公司关于2027年度工程硕博士招生工作的通知要求，现开展本年度人员遴选。" +
		strings.Repeat("请各部门按时汇总并核对申报材料与英语成绩要求，逾期不再受理。", 8) +
		"\n经部门审核后形成推荐名单并报送至公司人力资源部，随后进入高校面试考核环节。\n补充说明：请提前做好准备。"

	msg := mail.Message{
		ID:         "acct-work:INBOX:101",
		AccountID:  "acct-work",
		RemoteID:   "INBOX\x00101",
		FromName:   "杨硕",
		FromEmail:  "yangshuo@example.org",
		Subject:    "【重要紧急通知】关于开展2027年度人员遴选",
		Snippet:    mail.BuildSnippet("", longBody, ""),
		BodyText:   longBody,
		Date:       time.Now(),
		FolderRole: mail.RoleInbox,
		FolderIDs:  []string{"INBOX"},
	}
	if err := eng.MailDB().UpsertMessages([]mail.Message{msg}); err != nil {
		t.Fatalf("写入 SQLite 失败: %v", err)
	}
	_, loaded, err := eng.MailDB().LoadAccountCache("acct-work")
	if err != nil || len(loaded) != 1 {
		t.Fatalf("从 SQLite 读取外置正文邮件失败: len=%d err=%v", len(loaded), err)
	}
	if loaded[0].BodyText != "" || loaded[0].BodyTextRef == "" {
		t.Fatalf("落库后内存 BodyText 应清空并转为外置引用，BodyText=%q Ref=%q", loaded[0].BodyText, loaded[0].BodyTextRef)
	}

	m := NewMailModel(eng, false)
	m.messages.Set(loaded)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(150 * time.Millisecond)

	// 1. 正文模式搜「面试」：应命中外置正文并提取出带「面试」的上下文高亮摘要
	m.SetSearchField(mail.SearchFieldBody)
	m.searchQuery.Set("面试")
	tt.Advance(150 * time.Millisecond)

	if got := m.filteredMessages.Peek(); len(got) != 1 || got[0].ID != msg.ID {
		t.Fatalf("正文模式搜索外置压缩正文「面试」应命中 1 封，实际=%+v", got)
	}
	ex := m.localSearchExcerpts.Peek()[msg.ID]
	if !strings.Contains(ex, "面试") || !strings.HasPrefix(ex, "…") {
		t.Fatalf("外置正文深处命中应生成带省略号且包含「面试」的上下文摘要，实际=%q", ex)
	}
	preview := buildSearchPreviewTextWithExcerpt(loaded[0], "面试", mail.SearchFieldBody, ex)
	if !strings.Contains(preview, "面试") {
		t.Fatalf("列表第 3 行预览应包含命中关键词「面试」，实际=%q", preview)
	}
	hasHitStyle := false
	for _, sp := range buildSearchHighlightSpans(preview, "面试") {
		if sp.Text == "面试" && !reflect.ValueOf(sp.Style).IsZero() {
			hasHitStyle = true
			break
		}
	}
	if !hasHitStyle {
		t.Fatalf("列表第 3 行预览应为「面试」生成高亮样式 Span，preview=%q", preview)
	}

	// 2. 切到「全部」模式同样保持外置正文高亮，清空搜索框后释放 excerpt 缓存
	m.SetSearchField(mail.SearchFieldAll)
	tt.Advance(120 * time.Millisecond)
	if !strings.Contains(m.localSearchExcerpts.Peek()[msg.ID], "面试") {
		t.Fatalf("全部模式搜索外置压缩正文同样应保留命中上下文摘要，实际=%q", m.localSearchExcerpts.Peek()[msg.ID])
	}
	m.searchQuery.Set("")
	tt.Advance(120 * time.Millisecond)
	if len(m.localSearchExcerpts.Peek()) != 0 {
		t.Fatalf("清空搜索框后应释放本地搜索上下文缓存，实际=%+v", m.localSearchExcerpts.Peek())
	}

	assertZeroSignalViolations(t, tt)
}

