package ui

import (
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestContactsDialogFullFlowAndZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(300 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 点击侧边栏「联系人」入口打开独立联系人管理弹窗
	if err := tt.Click("联系人"); err != nil {
		t.Fatalf("点击侧边栏「联系人」入口失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !m.contacts.open.Peek() {
		t.Fatalf("点击侧栏联系人后应打开联系人管理弹窗")
	}
	if !m.hasBlockingModalOpen() {
		t.Fatalf("打开联系人弹窗时 hasBlockingModalOpen 应为 true")
	}
	initCount := len(m.contacts.book.Peek())
	if initCount < 4 {
		t.Fatalf("Demo 模式下应预置至少 4 位联系人，实际 %d", initCount)
	}

	// 2. 搜索过滤、范围筛选与分组筛选
	m.contacts.search.Set("林致远")
	tt.Advance(100 * time.Millisecond)
	if got := m.contacts.filtered.Peek(); len(got) != 1 || got[0].Email != "zhiyuan.lin@company.example" {
		t.Fatalf("搜索「林致远」结果异常: %+v", got)
	}
	m.contacts.search.Set("")
	m.SetContactsScope("starred")
	tt.Advance(100 * time.Millisecond)
	for _, c := range m.contacts.filtered.Peek() {
		if !c.Starred {
			t.Fatalf("星标筛选中出现了非星标联系人: %+v", c)
		}
	}
	m.SetContactsScope("all")
	m.ToggleContactsGroup("同事")
	tt.Advance(100 * time.Millisecond)
	if len(m.contacts.filtered.Peek()) == 0 {
		t.Fatalf("按「同事」分组筛选不应为空")
	}
	m.ToggleContactsGroup("同事") // 再次点击取消分组筛选
	tt.Advance(100 * time.Millisecond)

	// 3. 新建联系人（先测非法邮箱校验，再保存合法联系人）
	if err := tt.Click("新建联系人"); err != nil {
		t.Fatalf("点击「新建联系人」按钮失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if !m.contacts.formOpen.Peek() || m.contacts.formMode.Peek() != "create" {
		t.Fatalf("应打开新建联系人表单面板")
	}
	m.contacts.formName.Set("测试新朋友")
	m.contacts.formEmail.Set("bad-email")
	if m.SaveContactForm() {
		t.Fatalf("非法邮箱不应保存成功")
	}
	if m.contacts.formErr.Peek() == "" {
		t.Fatalf("非法邮箱保存失败时应显示错误提示")
	}
	tt.Advance(100 * time.Millisecond)

	m.contacts.formEmail.Set("NewFriend@Example.com")
	m.AppendContactFormGroup("客户")
	m.contacts.formNotes.Set("新增客户联系人")
	m.contacts.formStarred.Set(true)
	if err := tt.Click("保存联系人"); err != nil {
		t.Fatalf("点击「保存联系人」按钮失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	if m.contacts.formOpen.Peek() {
		t.Fatalf("保存成功后应关闭右侧表单面板")
	}
	created, ok := m.contacts.byEmail.Peek()["newfriend@example.com"]
	if !ok || created.DisplayName != "测试新朋友" || !created.Starred || created.GroupName != "客户" {
		t.Fatalf("新建联系人未正确入库: ok=%v contact=%+v", ok, created)
	}

	// 4. 编辑联系人与星标切换
	m.StartEditContact("newfriend@example.com")
	tt.Advance(150 * time.Millisecond)
	m.contacts.formName.Set("测试新朋友（已改名）")
	m.AppendContactFormGroup("同事")
	if !m.SaveContactForm() {
		t.Fatalf("编辑联系人保存失败: %q", m.contacts.formErr.Peek())
	}
	tt.Advance(150 * time.Millisecond)
	edited := m.contacts.byEmail.Peek()["newfriend@example.com"]
	if edited.DisplayName != "测试新朋友（已改名）" || edited.GroupName != "客户, 同事" {
		t.Fatalf("编辑联系人未生效: %+v", edited)
	}
	m.ToggleContactStar("newfriend@example.com")
	tt.Advance(100 * time.Millisecond)
	if m.contacts.byEmail.Peek()["newfriend@example.com"].Starred {
		t.Fatalf("切换星标后应取消星标")
	}

	// 5. 防误删两步确认与软删除
	m.RequestDeleteContact("newfriend@example.com")
	tt.Advance(100 * time.Millisecond)
	if m.contacts.confirmDeleteEmail.Peek() != "newfriend@example.com" {
		t.Fatalf("请求删除后应进入二次确认状态")
	}
	m.CancelDeleteContact()
	tt.Advance(80 * time.Millisecond)
	if m.contacts.confirmDeleteEmail.Peek() != "" {
		t.Fatalf("取消删除应退出确认状态")
	}
	m.RequestDeleteContact("newfriend@example.com")
	tt.Advance(80 * time.Millisecond)
	m.ConfirmDeleteContact("newfriend@example.com")
	tt.Advance(150 * time.Millisecond)
	if _, exists := m.contacts.byEmail.Peek()["newfriend@example.com"]; exists {
		t.Fatalf("确认删除后联系人应从列表移除")
	}
	if !m.contacts.deletedEmails.Peek()["newfriend@example.com"] {
		t.Fatalf("确认删除后应加入软删排除集")
	}

	// 6. 一键写信流转（关闭联系人弹窗并自动填入收件人）
	m.ComposeToContact("zhiyuan.lin@company.example")
	tt.Advance(200 * time.Millisecond)
	if m.contacts.open.Peek() {
		t.Fatalf("点击写信后应关闭联系人管理弹窗")
	}
	if !m.composeOpen.Peek() || m.composeTo.Peek() != "zhiyuan.lin@company.example" {
		t.Fatalf("一键写信未正确打开撰写窗口或填入收件人: open=%v to=%q", m.composeOpen.Peek(), m.composeTo.Peek())
	}
	m.composeOpen.Set(false)
	tt.Advance(150 * time.Millisecond)

	// 7. 一键查看往来邮件流转
	m.OpenContactsDialog()
	tt.Advance(150 * time.Millisecond)
	m.OpenHistoryForContact("zhiyuan.lin@company.example")
	tt.Advance(200 * time.Millisecond)
	if m.contacts.open.Peek() {
		t.Fatalf("点击往来邮件后应关闭联系人管理弹窗")
	}
	if !m.contactDialogOpen.Peek() || m.contactDialogEmail.Peek() != "zhiyuan.lin@company.example" {
		t.Fatalf("未能正确打开往来邮件弹窗: open=%v email=%q", m.contactDialogOpen.Peek(), m.contactDialogEmail.Peek())
	}
	m.contactDialogOpen.Set(false)
	tt.Advance(150 * time.Millisecond)

	// 8. 验证命令面板中「打开联系人管理」与双风格/深色主题渲染零信号违规
	m.palette.Open.Set(true)
	m.palette.Query.Set("联系人")
	tt.Advance(200 * time.Millisecond)
	m.palette.Open.Set(false)
	tt.Advance(120 * time.Millisecond)

	m.SetUIStyle(store.UIStyleSmartisan)
	m.darkMode.Set(true)
	m.OpenContactsDialog()
	m.StartCreateContact()
	tt.Advance(300 * time.Millisecond)
	m.CloseContactsDialog()
	tt.Advance(200 * time.Millisecond)

	assertZeroSignalViolations(t, tt)
}

func TestComposeAutocompleteMergedPriorityAndDeletedExclusion(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New 失败: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine 失败: %v", err)
	}
	defer eng.Close()

	// 写入高频历史邮件联系人（未加星标、非手动）与待软删联系人
	now := time.Now()
	histMsgs := []mail.Message{
		{ID: "h1", AccountID: "a1", FromName: "高频同事", FromEmail: "freq@corp.example", Date: now.Add(-time.Hour)},
		{ID: "h2", AccountID: "a1", FromName: "高频同事", FromEmail: "freq@corp.example", Date: now.Add(-2 * time.Hour)},
		{ID: "h3", AccountID: "a1", FromName: "高频同事", FromEmail: "freq@corp.example", Date: now.Add(-3 * time.Hour)},
		{ID: "h4", AccountID: "a1", FromName: "已删用户", FromEmail: "removed@corp.example", Date: now.Add(-time.Hour)},
		{ID: "h5", AccountID: "a1", FromName: "原自动名", FromEmail: "manual@corp.example", Date: now.Add(-time.Hour)},
	}
	if err := eng.MailDB().RecordContactsFromMessages(histMsgs, nil, true); err != nil {
		t.Fatalf("收录历史邮件联系人失败: %v", err)
	}
	// 手动编辑 manual@corp.example 并添加分组，且创建一个星标手动联系人
	if _, err := eng.SaveContact(mail.Contact{
		Email:       "manual@corp.example",
		DisplayName: "手动改名张三",
		GroupName:   "研发团队",
		Starred:     false,
	}, ""); err != nil {
		t.Fatalf("保存手动联系人失败: %v", err)
	}
	if _, err := eng.SaveContact(mail.Contact{
		Email:       "vip@corp.example",
		DisplayName: "星标李四",
		GroupName:   "研发团队",
		Starred:     true,
	}, ""); err != nil {
		t.Fatalf("保存星标联系人失败: %v", err)
	}
	// 软删除 removed@corp.example
	if err := eng.DeleteContact("removed@corp.example"); err != nil {
		t.Fatalf("软删除联系人失败: %v", err)
	}

	m := NewMailModel(eng, false)
	m.messages.Set(histMsgs)

	// 验证收件人自动补全：星标 > 手动 > 高频自动，排除已删除，保留手动改名与分组
	sugs := m.SuggestRecipientContacts("corp.example")
	if len(sugs) != 3 {
		t.Fatalf("期望返回 3 位未删除联系人，实际 %d: %+v", len(sugs), sugs)
	}
	if sugs[0].Email != "vip@corp.example" || !sugs[0].Starred {
		t.Fatalf("第一位应为星标联系人 vip@corp.example，实际: %+v", sugs[0])
	}
	if sugs[1].Email != "manual@corp.example" || sugs[1].Name != "手动改名张三" || sugs[1].Group != "研发团队" {
		t.Fatalf("第二位应为手动维护联系人并保留改名与分组，实际: %+v", sugs[1])
	}
	if sugs[2].Email != "freq@corp.example" {
		t.Fatalf("第三位应为自动收录高频联系人 freq@corp.example，实际: %+v", sugs[2])
	}

	// 验证按分组关键词也能检索补全
	byGroup := m.SuggestRecipientContacts("研发团队")
	if len(byGroup) != 2 {
		t.Fatalf("按分组「研发团队」检索应返回 2 位联系人，实际 %d: %+v", len(byGroup), byGroup)
	}

	// 验证正文 @ 提及补全同样排除已删除并按优先级排序
	mentions := m.SuggestBodyMentionContacts("请帮忙确认 @corp")
	if len(mentions) != 3 {
		t.Fatalf("正文 @ 提及补全应返回 3 位联系人（排除已删除），实际 %d: %+v", len(mentions), mentions)
	}
	if mentions[0].Email != "vip@corp.example" || mentions[1].Name != "手动改名张三" {
		t.Fatalf("正文 @ 提及补全排序或手动名称保留异常: %+v", mentions)
	}
}

func TestSharedSystemSenderEmailDoesNotOverwriteMessageFromName(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New 失败: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine 失败: %v", err)
	}
	defer eng.Close()

	now := time.Now()
	msgs := []mail.Message{
		{ID: "d1", AccountID: "a1", FromName: "devops", FromEmail: "devops@corp.example", Date: now},
		{ID: "d2", AccountID: "a1", FromName: "雷 鑫 (JIRA)", FromEmail: "devops@corp.example", Date: now.Add(-time.Hour)},
		{ID: "d3", AccountID: "a1", FromName: "程 金 (JIRA)", FromEmail: "devops@corp.example", Date: now.Add(-2 * time.Hour)},
		{ID: "s1", AccountID: "a1", FromName: "zhangsan", FromEmail: "zhangsan@corp.example", Date: now},
		{ID: "s2", AccountID: "a1", FromName: "张三", FromEmail: "zhangsan@corp.example", Date: now.Add(-time.Hour)},
	}
	// 故意先往 SQLite 写入历史遗留的单人 auto 名称，验证 UI 层即便碰到旧缓存记录也能识别共用地址并自愈
	if err := eng.MailDB().RecordContactsFromMessages([]mail.Message{msgs[1]}, nil, true); err != nil {
		t.Fatalf("写入历史 auto 联系人失败: %v", err)
	}

	m := NewMailModel(eng, false)
	m.messages.Set(msgs)

	// 共用系统邮箱：原始名为 devops 的邮件不应被覆写为“雷 鑫 (JIRA)”，带具体操作人的邮件各自保留原名
	if name, _ := m.ResolveContactDisplayPeek("devops", "devops@corp.example"); name != "devops" {
		t.Fatalf("共用邮箱原始 devops 邮件不应串名，期望 devops，实际=%q", name)
	}
	if name, _ := m.ResolveContactDisplayPeek("雷 鑫 (JIRA)", "devops@corp.example"); name != "雷 鑫 (JIRA)" {
		t.Fatalf("带操作人显示名的邮件应保留原名，实际=%q", name)
	}
	if name, _ := m.ResolveContactDisplayPeek("程 金 (JIRA)", "devops@corp.example"); name != "程 金 (JIRA)" {
		t.Fatalf("带另一操作人显示名的邮件应保留原名，实际=%q", name)
	}

	// 普通单人邮箱：邮箱前缀仍应自动提升为中文姓名
	if name, _ := m.ResolveContactDisplayPeek("zhangsan", "zhangsan@corp.example"); name != "张三" {
		t.Fatalf("普通单人同事邮箱应自动提升为中文名，期望 张三，实际=%q", name)
	}

	// 用户手动为共用邮箱设置了备注名后，应以手动备注为最高优先
	if _, err := eng.SaveContact(mail.Contact{
		Email:       "devops@corp.example",
		DisplayName: "效能平台",
	}, ""); err != nil {
		t.Fatalf("保存手动备注失败: %v", err)
	}
	m.refreshContactsFromEngine()
	if name, _ := m.ResolveContactDisplayPeek("devops", "devops@corp.example"); name != "效能平台" {
		t.Fatalf("手动备注联系人应拥有最高优先，期望 效能平台，实际=%q", name)
	}
}

func TestContactHistoryDialogMultiSelectTrashAndPermanentDeleteZeroViolations(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.Advance(200 * time.Millisecond)

	now := time.Now()
	msgs := []mail.Message{
		{
			ID: "c1", AccountID: "demo-work", Provider: mail.ProviderDemo,
			FromName: "戴德凤", FromEmail: "daidefeng@corp.example",
			Subject: "党员信息收集", Snippet: "请于本周五前反馈", Date: now,
			FolderRole: mail.RoleInbox,
		},
		{
			ID: "c2", AccountID: "demo-work", Provider: mail.ProviderDemo,
			FromName: "戴德凤", FromEmail: "daidefeng@corp.example",
			Subject: "主题党日活动通知", Snippet: "本周五开展主题党日", Date: now.Add(-time.Hour),
			FolderRole: mail.RoleInbox,
		},
		{
			ID: "c3", AccountID: "demo-work", Provider: mail.ProviderDemo,
			FromName: "戴德凤", FromEmail: "daidefeng@corp.example",
			Subject: "党员大会通知", Snippet: "请佩戴徽章准时参会", Date: now.Add(-2 * time.Hour),
			FolderRole: mail.RoleInbox,
		},
		{
			ID: "c4", AccountID: "demo-work", Provider: mail.ProviderDemo,
			FromName: "戴德凤", FromEmail: "daidefeng@corp.example",
			Subject: "意识形态问题收集", Snippet: "请每月按时反馈", Date: now.Add(-3 * time.Hour),
			FolderRole: mail.RoleInbox,
		},
		{
			ID: "c5", AccountID: "demo-work", Provider: mail.ProviderDemo,
			FromName: "戴德凤", FromEmail: "daidefeng@corp.example",
			Subject: "廉洁提醒及警示教育", Snippet: "请严格遵守纪律", Date: now.Add(-4 * time.Hour),
			FolderRole: mail.RoleInbox,
		},
		{
			ID: "other-1", AccountID: "demo-work", Provider: mail.ProviderDemo,
			FromName: "其他同事", FromEmail: "other@corp.example",
			Subject: "其他无关邮件", Snippet: "保持原状", Date: now.Add(-5 * time.Hour),
			FolderRole: mail.RoleInbox,
		},
	}
	m.messages.Set(msgs)
	// 主列表先保留一条独立多选态，验证往来邮件弹窗删除不会误清主列表选择
	m.selectedIDs.Set(map[string]bool{"other-1": true})
	tt.Advance(100 * time.Millisecond)

	// 1. 打开「查看往来邮件」弹窗并进入多选态
	m.OpenContactHistory("戴德凤", "daidefeng@corp.example")
	tt.Advance(150 * time.Millisecond)
	if !m.contactDialogOpen.Peek() {
		t.Fatal("往来邮件弹窗应已打开")
	}
	if _, ok := tt.Find("多选"); !ok {
		t.Fatal("往来邮件弹窗顶栏应展示「多选」入口")
	}

	m.ToggleContactDialogMultiSelect()
	tt.Advance(100 * time.Millisecond)
	if !m.contactDialogMultiSelect.Peek() {
		t.Fatal("点击多选后应进入往来邮件多选模式")
	}
	if _, ok := tt.Find("移至废纸篓"); !ok {
		t.Fatal("往来邮件多选条应展示「移至废纸篓」按钮")
	}
	if _, ok := tt.Find("彻底删除"); !ok {
		t.Fatal("往来邮件多选条应展示「彻底删除」按钮")
	}

	// 2. 全选与取消全选
	visible := m.MessagesWithContact("daidefeng@corp.example")
	m.ToggleContactDialogSelectAll(visible)
	tt.Advance(80 * time.Millisecond)
	if got := len(m.contactDialogSelectedIDs.Peek()); got != 5 {
		t.Fatalf("全选应勾选 5 封往来邮件，实际=%d", got)
	}
	m.ToggleContactDialogSelectAll(visible)
	tt.Advance(80 * time.Millisecond)
	if got := len(m.contactDialogSelectedIDs.Peek()); got != 0 {
		t.Fatalf("再次点击应取消全选，实际=%d", got)
	}

	// 3. 单选 + Shift 区间连选 c1..c2，并执行「移至废纸篓」
	m.ToggleContactDialogMessage("c1")
	m.SelectContactDialogRange(visible, "c2", true)
	tt.Advance(80 * time.Millisecond)
	if got := len(m.contactDialogSelectedIDs.Peek()); got != 2 {
		t.Fatalf("区间连选 c1..c2 应勾选 2 封，实际=%d", got)
	}
	m.TrashSelectedContactDialogMessages(visible)
	tt.Advance(120 * time.Millisecond)

	remVisible := m.MessagesWithContact("daidefeng@corp.example")
	if len(remVisible) != 3 {
		t.Fatalf("移至废纸篓 2 封后，往来邮件列表应剩余 3 封，实际=%d", len(remVisible))
	}
	trashed := 0
	for _, msg := range m.messages.Peek() {
		if msg.ID == "c1" || msg.ID == "c2" {
			if !msg.Deleted || msg.FolderRole != mail.RoleTrash {
				t.Fatalf("邮件 %s 应已移至废纸篓，实际 Deleted=%v Role=%s", msg.ID, msg.Deleted, msg.FolderRole)
			}
			trashed++
		}
	}
	if trashed != 2 {
		t.Fatalf("应有 2 封邮件处于废纸篓中，实际=%d", trashed)
	}
	if !m.selectedIDs.Peek()["other-1"] {
		t.Fatal("往来邮件弹窗删除操作不应误清主列表的独立选择态")
	}

	// 4. 勾选 c3、c4，进入彻底删除二次确认态，随后确认彻底删除
	m.ToggleContactDialogMessage("c3")
	m.ToggleContactDialogMessage("c4")
	m.contactDialogConfirmPerm.Set(true)
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("确认彻底删除"); !ok {
		t.Fatal("点击彻底删除后应展示「确认彻底删除」二次确认按钮")
	}
	m.PermanentDeleteSelectedContactDialogMessages(remVisible)
	tt.Advance(120 * time.Millisecond)

	finalVisible := m.MessagesWithContact("daidefeng@corp.example")
	if len(finalVisible) != 1 || finalVisible[0].ID != "c5" {
		t.Fatalf("彻底删除 2 封后，往来邮件列表应仅剩 c5，实际=%+v", finalVisible)
	}
	for _, msg := range m.messages.Peek() {
		if msg.ID == "c3" || msg.ID == "c4" {
			t.Fatalf("彻底删除后邮件 %s 不应仍存在于消息列表中", msg.ID)
		}
	}

	// 5. 切换 Smartisan 拟物风 + 深色主题并关闭弹窗，验证复位与零信号违规
	m.SetUIStyle(store.UIStyleSmartisan)
	m.darkMode.Set(true)
	m.ToggleContactDialogMessage("c5")
	tt.Advance(150 * time.Millisecond)
	m.CloseContactHistoryDialog()
	tt.Advance(120 * time.Millisecond)
	if m.contactDialogOpen.Peek() || m.contactDialogMultiSelect.Peek() || len(m.contactDialogSelectedIDs.Peek()) != 0 {
		t.Fatal("关闭往来邮件弹窗后应完整重置多选状态与已选集合")
	}

	assertZeroSignalViolations(t, tt)
}

func TestComposeContactPickerAndCollapsibleCc(t *testing.T) {
	m := NewMailModel(nil, true)
	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	// 1. 新建写信时，抄送栏默认隐藏
	m.OpenCompose("", "测试联系人点选", "")
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if m.composeCcExpanded.Peek() {
		t.Fatalf("新建空白写信时抄送栏应默认隐藏")
	}

	// 2. 点击收件人栏右侧「抄送」展开，抄送为空再点可收起
	if err := tt.Click("抄送"); err != nil {
		t.Fatalf("点击「抄送」展开按钮失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if !m.composeCcExpanded.Peek() {
		t.Fatalf("点击「抄送」按钮后应展开抄送栏")
	}
	if err := tt.Click("抄送"); err != nil {
		t.Fatalf("再次点击「抄送」收起按钮失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	if m.composeCcExpanded.Peek() {
		t.Fatalf("抄送为空时再次点击「抄送」按钮应重新收起")
	}

	// 3. 从收件人「+」打开联系人多选弹窗，搜索、多选并确认去重加入
	m.composeTo.Set("zhiyuan.lin@company.example")
	m.OpenComposeContactPicker("to")
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if !m.composeContactPickerOpen.Peek() || m.composeContactPickerTarget.Peek() != "to" {
		t.Fatalf("应打开收件人联系人多选弹窗")
	}
	existing := m.ComposeContactPickerExistingSet()
	if !existing["zhiyuan.lin@company.example"] {
		t.Fatalf("已有收件人应在选择器中标记为已存在: %+v", existing)
	}
	allCands := m.ComposeContactPickerCandidates()
	if len(allCands) < 3 {
		t.Fatalf("Demo 模式下可选联系人数量不足: %d", len(allCands))
	}
	// 搜索过滤验证
	m.composeContactPickerQuery.Set("林致远")
	tt.Advance(100 * time.Millisecond)
	if got := m.ComposeContactPickerCandidates(); len(got) != 1 || got[0].Email != "zhiyuan.lin@company.example" {
		t.Fatalf("弹窗搜索「林致远」过滤结果异常: %+v", got)
	}
	m.composeContactPickerQuery.Set("")
	tt.Advance(100 * time.Millisecond)

	// 勾选两位新联系人 + 故意勾选一位已有联系人验证自动去重
	var picked []string
	for _, c := range allCands {
		if c.Email == "zhiyuan.lin@company.example" {
			continue
		}
		m.ToggleComposeContactPickerEmail(c.Email)
		picked = append(picked, c.Email)
		if len(picked) == 2 {
			break
		}
	}
	m.ToggleComposeContactPickerEmail("zhiyuan.lin@company.example")
	tt.Advance(120 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if err := tt.Click("确认添加 (3)"); err != nil {
		t.Fatalf("点击「确认添加 (3)」失败: %v", err)
	}
	tt.Advance(180 * time.Millisecond)
	if m.composeContactPickerOpen.Peek() {
		t.Fatalf("确认添加后应关闭联系人选择弹窗")
	}
	gotTo := splitRecipients(m.composeTo.Peek())
	if len(gotTo) != 3 {
		t.Fatalf("合并去重后应有 3 位收件人，实际=%v", gotTo)
	}

	// 4. 从抄送「+」打开弹窗选择抄送人，应自动展开抄送栏并写入抄送
	m.OpenComposeContactPicker("cc")
	tt.Advance(150 * time.Millisecond)
	if !m.composeCcExpanded.Peek() {
		t.Fatalf("打开抄送联系人选择弹窗应自动展开抄送栏")
	}
	m.ToggleComposeContactPickerEmail(picked[0])
	m.ConfirmComposeContactPicker()
	tt.Advance(150 * time.Millisecond)
	if m.composeCc.Peek() != picked[0] {
		t.Fatalf("抄送栏应写入选中联系人 %q，实际=%q", picked[0], m.composeCc.Peek())
	}
	// 抄送非空时点击收起应保持展开
	m.ToggleComposeCcExpanded()
	if !m.composeCcExpanded.Peek() {
		t.Fatalf("抄送栏已有内容时不应被隐藏")
	}

	// 5. 切 Smartisan + 深色主题校验选择器与写信栏零信号违规
	m.SetUIStyle(store.UIStyleSmartisan)
	m.SetThemeMode("dark")
	m.OpenComposeContactPicker("cc")
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	m.CloseComposeContactPicker()
	m.composeOpen.Set(false)
	tt.Advance(150 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
}

func TestHideDockIconSettingPersistenceAndZeroViolations(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatalf("初始化临时 Store 失败: %v", err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatalf("初始化临时 Engine 失败: %v", err)
	}
	defer eng.Close()

	m := NewMailModel(eng, false)
	var callbackLog []bool
	m.onHideDockIconChanged = func(v bool) {
		callbackLog = append(callbackLog, v)
	}

	tt := myui.NewTester(BuildAppView(m), 1440, 900)
	tt.SetScale(2)
	tt.Advance(250 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	if m.hideDockIcon.Peek() {
		t.Fatalf("默认不应隐藏程序坞图标")
	}
	m.OpenSettingsTab("general")
	tt.Advance(200 * time.Millisecond)
	assertZeroSignalViolations(t, tt)

	m.SetHideDockIcon(true)
	tt.Advance(120 * time.Millisecond)
	assertZeroSignalViolations(t, tt)
	if !m.hideDockIcon.Peek() {
		t.Fatalf("开启隐藏程序坞图标后信号应为 true")
	}
	if len(callbackLog) != 1 || !callbackLog[0] {
		t.Fatalf("切换开关应触发一次回调(true)，实际=%v", callbackLog)
	}
	if !st.LoadPrefs().HideDockIcon {
		t.Fatalf("HideDockIcon 应已持久化到 prefs")
	}

	// 模拟重启恢复偏好
	m2 := NewMailModel(eng, false)
	if !m2.hideDockIcon.Peek() {
		t.Fatalf("重启后应从持久化 prefs 恢复 HideDockIcon=true")
	}

	m.SetHideDockIcon(false)
	tt.Advance(120 * time.Millisecond)
	if m.hideDockIcon.Peek() || st.LoadPrefs().HideDockIcon {
		t.Fatalf("关闭隐藏程序坞图标后应复位并持久化为 false")
	}
	if len(callbackLog) != 2 || callbackLog[1] {
		t.Fatalf("关闭开关应触发回调(false)，实际=%v", callbackLog)
	}
}
