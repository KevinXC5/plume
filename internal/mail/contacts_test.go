package mail

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/KevinXC5/plume/internal/store"
)

func TestContactsDBSchemaMigrationFromV3(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mail.db")

	// 先模拟一个旧版 v3 SQLite 数据库，仅包含 folders 和 messages 表
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("打开原始 SQLite 失败: %v", err)
	}
	_, err = rawDB.Exec(`
		CREATE TABLE folders (
			account_id TEXT NOT NULL,
			id TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL DEFAULT '',
			unread INTEGER NOT NULL DEFAULT 0,
			total INTEGER NOT NULL DEFAULT 0,
			color_hex TEXT NOT NULL DEFAULT '',
			sort_order INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL DEFAULT 0,
			uid_validity INTEGER NOT NULL DEFAULT 0,
			last_synced_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, id)
		);
		INSERT INTO folders (account_id, id, name, role) VALUES ('acct-1', 'INBOX', '收件箱', 'inbox');
		PRAGMA user_version = 3;
	`)
	if err != nil {
		_ = rawDB.Close()
		t.Fatalf("初始化旧版 v3 表失败: %v", err)
	}
	_ = rawDB.Close()

	// 使用 OpenMailDB 无损升级到 v4
	mdb, err := OpenMailDB(dbPath)
	if err != nil {
		t.Fatalf("OpenMailDB 升级 v3->v4 失败: %v", err)
	}
	defer mdb.Close()

	// 验证旧 folders 数据毫发无损
	folders, _, err := mdb.LoadAccountCache("acct-1")
	if err != nil || len(folders) != 1 || folders[0].ID != "INBOX" {
		t.Fatalf("升级后原有 folders 数据受损: folders=%+v err=%v", folders, err)
	}

	// 验证 contacts 表可正常写入与查询
	saved, err := mdb.UpsertManualContact(Contact{
		Email:       "Alice@Example.COM",
		DisplayName: "爱丽丝",
		GroupName:   "同事, 项目组",
		Notes:       "测试迁移后写入",
		Starred:     true,
	}, "")
	if err != nil {
		t.Fatalf("写入联系人失败: %v", err)
	}
	if saved.Email != "alice@example.com" || saved.Source != ContactSourceManual || !saved.Starred {
		t.Fatalf("返回联系人字段异常: %+v", saved)
	}
}

func TestContactsValidationCRUDAndFilters(t *testing.T) {
	mdb, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB 失败: %v", err)
	}
	defer mdb.Close()

	// 非法邮箱校验
	for _, bad := range []string{"", "not-an-email", "a@b", "a b@example.com", "@example.com", "a@example..com"} {
		if _, err := mdb.UpsertManualContact(Contact{Email: bad, DisplayName: "无效"}, ""); err == nil {
			t.Fatalf("非法邮箱 %q 应返回错误", bad)
		}
	}

	// 新建两条手动联系人
	c1, err := mdb.UpsertManualContact(Contact{
		Email:       "ZhangSan@Corp.Example",
		DisplayName: "张三",
		GroupName:   "同事，核心研发, 同事",
		Notes:       "负责客户端架构",
		Starred:     true,
	}, "")
	if err != nil {
		t.Fatalf("新建张三失败: %v", err)
	}
	if c1.GroupName != "同事, 核心研发" {
		t.Fatalf("分组应规范化去重，实际 %q", c1.GroupName)
	}

	_, err = mdb.UpsertManualContact(Contact{
		Email:       "lisi@client.example",
		DisplayName: "李四",
		GroupName:   "客户",
		Notes:       "大客户对接",
		Starred:     false,
	}, "")
	if err != nil {
		t.Fatalf("新建李四失败: %v", err)
	}

	// 自动收录一条联系人
	t1 := time.Now().Add(-time.Hour)
	err = mdb.RecordContactsFromMessages([]Message{
		{
			ID:        "m1",
			FromName:  "王五",
			FromEmail: "wangwu@partner.example",
			To:        []string{"self@me.example", "noreply@system.example"},
			Cc:        []string{"赵六 <zhaoliu@partner.example>", "mailer-daemon@mail.example"},
			Date:      t1,
		},
	}, map[string]bool{"self@me.example": true}, true)
	if err != nil {
		t.Fatalf("自动收录失败: %v", err)
	}

	all, err := mdb.ListContacts(ContactFilter{})
	if err != nil {
		t.Fatalf("ListContacts 失败: %v", err)
	}
	// 应有 张三、李四、王五、赵六 共 4 位，self/noreply/mailer-daemon 均已过滤
	if len(all) != 4 {
		t.Fatalf("期望 4 位联系人，实际 %d: %+v", len(all), all)
	}
	if all[0].Email != "zhangsan@corp.example" {
		t.Fatalf("星标+手动联系人应排在第一位，实际第一位: %+v", all[0])
	}

	// 范围筛选：starred / manual / auto
	starred, _ := mdb.ListContacts(ContactFilter{Scope: "starred"})
	if len(starred) != 1 || starred[0].Email != "zhangsan@corp.example" {
		t.Fatalf("星标筛选结果异常: %+v", starred)
	}
	manualList, _ := mdb.ListContacts(ContactFilter{Scope: ContactSourceManual})
	if len(manualList) != 2 {
		t.Fatalf("手动筛选应返回 2 位，实际 %d", len(manualList))
	}
	autoList, _ := mdb.ListContacts(ContactFilter{Scope: ContactSourceAuto})
	if len(autoList) != 2 {
		t.Fatalf("自动筛选应返回 2 位，实际 %d", len(autoList))
	}

	// 分组筛选与分组统计
	groups, err := mdb.ContactGroups()
	if err != nil || len(groups) != 3 {
		t.Fatalf("分组统计异常: groups=%+v err=%v", groups, err)
	}
	byGroup, _ := mdb.ListContacts(ContactFilter{Group: "核心研发"})
	if len(byGroup) != 1 || byGroup[0].Email != "zhangsan@corp.example" {
		t.Fatalf("按分组筛选失败: %+v", byGroup)
	}

	// 关键词搜索（支持备注与邮箱）
	byNote, _ := mdb.ListContacts(ContactFilter{Query: "大客户"})
	if len(byNote) != 1 || byNote[0].Email != "lisi@client.example" {
		t.Fatalf("按备注搜索失败: %+v", byNote)
	}

	// 星标切换
	updated, err := mdb.SetContactStarred("wangwu@partner.example", true)
	if err != nil || !updated.Starred {
		t.Fatalf("切换星标失败: updated=%+v err=%v", updated, err)
	}

	// 编辑时修改邮箱：冲突应拒绝，不冲突则安全迁移并软删旧邮箱
	if _, err := mdb.UpsertManualContact(Contact{
		Email:       "zhangsan@corp.example",
		DisplayName: "冲突测试",
	}, "lisi@client.example"); err == nil {
		t.Fatalf("修改邮箱为已存在联系人时应返回冲突错误")
	}
	moved, err := mdb.UpsertManualContact(Contact{
		Email:       "lisi.new@client.example",
		DisplayName: "李四（新）",
		GroupName:   "客户",
	}, "lisi@client.example")
	if err != nil || moved.Email != "lisi.new@client.example" {
		t.Fatalf("修改邮箱迁移失败: moved=%+v err=%v", moved, err)
	}
	oldRec, _ := mdb.GetContact("lisi@client.example")
	if oldRec == nil || !oldRec.Deleted {
		t.Fatalf("原邮箱迁移后应被软删防复活: %+v", oldRec)
	}
}

func TestAutoCollectProtectsManualAndSoftDelete(t *testing.T) {
	mdb, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB 失败: %v", err)
	}
	defer mdb.Close()

	// 1. 手动创建一个联系人
	_, err = mdb.UpsertManualContact(Contact{
		Email:       "lin@company.example",
		DisplayName: "林致远（产品设计）",
		GroupName:   "同事",
		Notes:       "核心设计师",
		Starred:     true,
	}, "")
	if err != nil {
		t.Fatalf("创建手动联系人失败: %v", err)
	}

	// 2. 自动收录一批邮件（包含手动联系人和自动联系人）
	tOld := time.Now().Add(-48 * time.Hour)
	tNew := time.Now().Add(-2 * time.Hour)
	err = mdb.RecordContactsFromMessages([]Message{
		{ID: "m1", FromName: "Lin Auto", FromEmail: "lin@company.example", Date: tOld},
		{ID: "m2", FromName: "Auto User", FromEmail: "auto@vendor.example", Date: tOld},
	}, nil, true)
	if err != nil {
		t.Fatalf("首次自动收录失败: %v", err)
	}

	// 验证手动联系人未被覆盖姓名/分组/备注/星标，但往来频次与最近时间已安全更新
	lin, _ := mdb.GetContact("lin@company.example")
	if lin == nil {
		t.Fatalf("手动联系人丢失")
	}
	if lin.DisplayName != "林致远（产品设计）" || lin.GroupName != "同事" || lin.Notes != "核心设计师" || !lin.Starred || lin.Source != ContactSourceManual {
		t.Fatalf("自动收录破坏了手动编辑字段: %+v", lin)
	}
	if lin.InteractionCount != 1 || lin.LastContactedAt.IsZero() {
		t.Fatalf("手动联系人往来频次/时间未更新: %+v", lin)
	}

	// 再次非增量回填（模拟重启 loadCaches）不应重复膨胀 interaction_count
	if err := mdb.RecordContactsFromMessages([]Message{
		{ID: "m1", FromName: "Lin Auto", FromEmail: "lin@company.example", Date: tOld},
	}, nil, false); err != nil {
		t.Fatalf("回填失败: %v", err)
	}
	lin, _ = mdb.GetContact("lin@company.example")
	if lin.InteractionCount != 1 {
		t.Fatalf("重启缓存回填不应重复膨胀计数，期望 1 实际 %d", lin.InteractionCount)
	}

	// 新邮件同步（incrementExisting=true）应累加计数并更新最近时间
	if err := mdb.RecordContactsFromMessages([]Message{
		{ID: "m3", FromName: "lin", FromEmail: "lin@company.example", Date: tNew},
	}, nil, true); err != nil {
		t.Fatalf("增量同步收录失败: %v", err)
	}
	lin, _ = mdb.GetContact("lin@company.example")
	if lin.InteractionCount != 2 || lin.DisplayName != "林致远（产品设计）" {
		t.Fatalf("增量同步后计数或姓名保护异常: %+v", lin)
	}

	// 3. 软删除自动收录的联系人，确认同步邮件不会使其复活
	if err := mdb.DeleteContact("auto@vendor.example"); err != nil {
		t.Fatalf("软删除失败: %v", err)
	}
	delSet, err := mdb.DeletedContactEmails()
	if err != nil || !delSet["auto@vendor.example"] {
		t.Fatalf("DeletedContactEmails 未包含已删联系人: %+v err=%v", delSet, err)
	}
	if err := mdb.RecordContactsFromMessages([]Message{
		{ID: "m4", FromName: "Auto Resurrect", FromEmail: "auto@vendor.example", Date: tNew},
	}, nil, true); err != nil {
		t.Fatalf("二次自动收录失败: %v", err)
	}
	autoRec, _ := mdb.GetContact("auto@vendor.example")
	if autoRec == nil || !autoRec.Deleted {
		t.Fatalf("软删除的自动联系人不应被同步复活: %+v", autoRec)
	}
	visible, _ := mdb.ListContacts(ContactFilter{})
	for _, c := range visible {
		if c.Email == "auto@vendor.example" {
			t.Fatalf("已软删除联系人不应出现在有效列表中")
		}
	}

	// 4. 用户手动重新新建同一邮箱，应恢复有效并设为 manual，保留历史往来统计
	revived, err := mdb.UpsertManualContact(Contact{
		Email:       "auto@vendor.example",
		DisplayName: "重新添加的供应商",
		GroupName:   "供应商",
	}, "")
	if err != nil {
		t.Fatalf("重新新建已软删联系人失败: %v", err)
	}
	if revived.Deleted || revived.Source != ContactSourceManual || revived.DisplayName != "重新添加的供应商" || revived.InteractionCount < 1 {
		t.Fatalf("重新新建后状态异常: %+v", revived)
	}
}

func TestEngineContactsLifecycleAndDemoContacts(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New 失败: %v", err)
	}
	eng, err := NewEngine(st)
	if err != nil {
		t.Fatalf("NewEngine 失败: %v", err)
	}
	defer eng.Close()

	// 先往底层 DB 放入一条缓存邮件与账号，再重启 Engine 验证初始化自动收录
	acct := AccountConfig{ID: "a1", Provider: ProviderIMAP, Email: "me@work.example", Label: "工作"}
	if err := st.SaveJSON("accounts.json", []AccountConfig{acct}); err != nil {
		t.Fatalf("保存账号失败: %v", err)
	}
	if err := eng.MailDB().UpsertMessages([]Message{
		{
			ID:        "a1:INBOX:1",
			RemoteID:  "INBOX 1",
			AccountID: "a1",
			FromName:  "周晓明",
			FromEmail: "xiaoming@team.example",
			To:        []string{"me@work.example"},
			Cc:        []string{"chen@team.example"},
			Date:      time.Now().Add(-time.Hour),
		},
	}); err != nil {
		t.Fatalf("写入缓存邮件失败: %v", err)
	}
	eng.Close()

	eng2, err := NewEngine(st)
	if err != nil {
		t.Fatalf("重启 NewEngine 失败: %v", err)
	}
	defer eng2.Close()

	list, err := eng2.ListContacts(ContactFilter{})
	if err != nil {
		t.Fatalf("Engine.ListContacts 失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("启动回填缓存应自动收录 2 位联系人（排除自己邮箱），实际 %d: %+v", len(list), list)
	}

	// 验证 DemoContacts 输出脱敏且包含预设和演示邮件联系人
	demo := DemoContacts()
	if len(demo) < 4 {
		t.Fatalf("DemoContacts 数量过少: %d", len(demo))
	}
	for _, c := range demo {
		if IsAutoIgnoredContactEmail(c.Email) {
			t.Fatalf("DemoContacts 不应包含 noreply 等系统地址: %+v", c)
		}
	}
}

func TestAutoCollectSharedSenderEmailFallsBackAndSelfHeals(t *testing.T) {
	mdb, err := OpenMailDB(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatalf("OpenMailDB 失败: %v", err)
	}
	defer mdb.Close()

	now := time.Now()
	// 1. 首批仅来了一封带单人显示名的 JIRA 系统邮件，暂记录为该显示名
	if err := mdb.RecordContactsFromMessages([]Message{
		{ID: "j1", FromName: "雷 鑫 (JIRA)", FromEmail: "devops@corp.example", Date: now.Add(-3 * time.Hour)},
		{ID: "p1", FromName: "Alice", FromEmail: "alice@corp.example", Date: now.Add(-3 * time.Hour)},
	}, nil, true); err != nil {
		t.Fatalf("首批收录失败: %v", err)
	}
	c1, _ := mdb.GetContact("devops@corp.example")
	if c1 == nil || c1.DisplayName != "雷 鑫 (JIRA)" {
		t.Fatalf("首批单人名称记录异常: %+v", c1)
	}

	// 2. 后续批次同一系统邮箱出现另一位同事的显示名（以及正常同事新增中文名），
	//    共用邮箱应自动自愈回退为中性邮箱前缀 "devops"，而正常同事应升级为中文名 "张爱丽"。
	if err := mdb.RecordContactsFromMessages([]Message{
		{ID: "j2", FromName: "程 金 (JIRA)", FromEmail: "devops@corp.example", Date: now.Add(-2 * time.Hour)},
		{ID: "j3", FromName: "devops", FromEmail: "devops@corp.example", Date: now.Add(-time.Hour)},
		{ID: "p2", FromName: "张爱丽", FromEmail: "alice@corp.example", Date: now.Add(-time.Hour)},
	}, nil, true); err != nil {
		t.Fatalf("第二批收录失败: %v", err)
	}
	devops, _ := mdb.GetContact("devops@corp.example")
	if devops == nil || devops.DisplayName != "devops" {
		t.Fatalf("共用系统邮箱应自动自愈为中性前缀 devops，实际: %+v", devops)
	}
	alice, _ := mdb.GetContact("alice@corp.example")
	if alice == nil || alice.DisplayName != "张爱丽" {
		t.Fatalf("单人同事从英文名升级中文名不应受共用邮箱逻辑误伤，实际: %+v", alice)
	}

	// 3. 同一批次直接出现多名不同发件人显示名的共用邮箱，同样应直接落为中性前缀
	if err := mdb.RecordContactsFromMessages([]Message{
		{ID: "g1", FromName: "Alice (Bot)", FromEmail: "ci@corp.example", Date: now},
		{ID: "g2", FromName: "Bob (Bot)", FromEmail: "ci@corp.example", Date: now},
	}, nil, true); err != nil {
		t.Fatalf("同批共用邮箱收录失败: %v", err)
	}
	ci, _ := mdb.GetContact("ci@corp.example")
	if ci == nil || ci.DisplayName != "ci" {
		t.Fatalf("同批出现多名英文显示名的共用邮箱应落为前缀 ci，实际: %+v", ci)
	}
}
