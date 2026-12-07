package main

import s "github.com/egoist/mygo/style"

// AccountID 账号分组标识
type AccountID string

const (
	AccountAll    AccountID = "all"
	AccountWork   AccountID = "work"
	AccountPers   AccountID = "personal"
	AccountICloud AccountID = "icloud"
	AccountStudio AccountID = "studio"
)

// FolderID 左侧快捷视图或文件夹标识
type FolderID string

const (
	FolderAllInbox  FolderID = "all-inbox"
	FolderAllUnread FolderID = "all-unread"
	FolderFlagged   FolderID = "flagged"
	FolderDrafts    FolderID = "drafts"
	FolderSent      FolderID = "sent"
	FolderProduct   FolderID = "product"
	FolderDesign    FolderID = "design"
	FolderWeekly    FolderID = "weekly"
	FolderArchive   FolderID = "archive"
	FolderTrash     FolderID = "trash"
)

// Attachment 邮件附件
type Attachment struct {
	Name string
	Size string
	Kind string
}

// HeroCard 富文本邮件内嵌视觉头图卡片
type HeroCard struct {
	Badge    string
	Title    string
	Subtitle string
	From     s.Color
	Mid      s.Color
	To       s.Color
	Glow     s.Color
}

// EmailItem 单封邮件完整模型
type EmailItem struct {
	ID              string
	Sender          string
	SenderEmail     string
	Recipient       string
	AvatarText      string
	AvatarColor     s.Color
	Subject         string
	Preview         string
	Account         AccountID
	AccountLabel    string
	Folder          FolderID
	TimeShort       string
	TimeFull        string
	TimeCN          string
	Unread          bool
	Starred         bool
	Archived        bool
	Deleted         bool
	HasAttachment   bool
	AggregateHint   string
	Hero            *HeroCard
	Paragraphs      []string
	CTALabel        string
	Attachments     []Attachment
	AISummaryPoints []string
	QuickReplies    []string
}

// SidebarFolderDef 左侧「工作邮箱」子文件夹定义
type SidebarFolderDef struct {
	ID        FolderID
	Label     string
	Icon      *uiSVGWrap
	IconColor s.Color
}

type uiSVGWrap struct {
	Ref any
}

func initialEmails() []EmailItem {
	return []EmailItem{
		{
			ID:           "mail-linear",
			Sender:       "Linear",
			SenderEmail:  "updates@linear.app",
			Recipient:    "alex@studio.dev",
			AvatarText:   "L",
			AvatarColor:  s.Hex("#5E6AD2"),
			Subject:      "每周迭代同步：移动端性能提升 40%",
			Preview:      "核心同步引擎与列表渲染已全面升级…",
			Account:      AccountWork,
			AccountLabel: "工作",
			Folder:       FolderProduct,
			TimeShort:    "15:20",
			TimeFull:     "2026/12/07 15:20",
			TimeCN:       "2026年12月7日 15:20",
			Unread:       true,
			Starred:      true,
			Hero: &HeroCard{
				Badge:    "CYCLE 48",
				Title:    "同步引擎与列表渲染提速 40%",
				Subtitle: "冷启动缩短至 180ms，离线增量合并零阻塞",
				From:     s.Hex("#1A1F4A"),
				Mid:      s.Hex("#3642A8"),
				To:       s.Hex("#5B6AE6"),
				Glow:     s.RGBA(129, 140, 248, 0.35),
			},
			Paragraphs: []string{
				"本周团队完成了移动端与桌面端共享同步引擎的增量索引重构。实测在 10,000+ Issue 工作区下，首屏冷启动耗时下降 42%，列表滚动帧率稳定保持在 120fps。",
				"此外，项目路线图视图新增了依赖关系高亮和一键折叠已归档里程碑，方便每周评审会直接聚焦当前阻塞项。",
			},
			CTALabel: "打开本周迭代看板",
			AISummaryPoints: []string{
				"同步引擎重构完成，10k+ Issue 冷启动缩短 42%、列表稳 120fps。",
				"路线图视图上线依赖关系高亮与归档里程碑折叠功能。",
				"无需额外操作，桌面端重启后将自动静默升级至最新版本。",
			},
			QuickReplies: []string{"收到，本周评审会我直接用新视图演示", "太赞了，冷启动提升很明显！"},
		},
		{
			ID:            "mail-craft",
			Sender:        "Craft Studio",
			SenderEmail:   "team@craft.studio",
			Recipient:     "alex@studio.dev",
			AvatarText:    "C",
			AvatarColor:   s.Hex("#4F46E5"),
			Subject:       "Craft 3.0 正式发布：全新合集与跨区块协作",
			Preview:       "支持收藏页面、合集视图与更流畅的文档整理…",
			Account:       AccountPers,
			AccountLabel:  "个人",
			Folder:        FolderAllInbox,
			TimeShort:     "14:05",
			TimeFull:      "2026/12/07 14:05",
			TimeCN:        "2026年12月7日 14:05",
			Unread:        false,
			Starred:       true,
			AggregateHint: "聚合来自「Craft Studio」的邮件，让收件箱更整洁",
			Hero: &HeroCard{
				Badge:    "CRAFT 3.0",
				Title:    "全新合集与跨区块协作",
				Subtitle: "支持收藏页面、合集视图与更流畅的文档整理",
				From:     s.Hex("#14103B"),
				Mid:      s.Hex("#372F9B"),
				To:       s.Hex("#4E44C8"),
				Glow:     s.RGBA(129, 120, 255, 0.42),
			},
			Paragraphs: []string{
				"Craft 3.0 现已面向 macOS 与移动端全面推送。全新推出的「合集视图」可将散落在不同文档中的项目资料、设计评审纪要与灵感卡片自动组织为结构化表格或画廊，让长周期的知识沉淀与检索更清晰高效。",
				"同时，我们重构了跨区块实时协作引擎，并带来收藏页面、一键样式主题与更细腻的排版微调。无论是个人复盘还是团队同步文档，都能以毫秒级响应完成编辑、引用与批注。",
			},
			CTALabel: "查看完整更新日志",
			AISummaryPoints: []string{
				"Craft 3.0 正式推送：核心新增「合集视图」，支持表格与画廊双向整理。",
				"跨区块实时协作引擎重写，新增页面收藏与一键样式主题切换。",
				"属于产品发布订阅邮件，建议可点击上方「立即聚合」自动归类。",
			},
			QuickReplies: []string{"合集视图很实用，已升级体验！", "请问什么时候支持本地 Markdown 双向同步？"},
		},
		{
			ID:           "mail-cmb",
			Sender:       "招行信用卡",
			SenderEmail:  "bill@cmb-service.example",
			Recipient:    "alex@studio.dev",
			AvatarText:   "招",
			AvatarColor:  s.Hex("#DC2626"),
			Subject:      "本月电子账单与消费汇总提醒",
			Preview:      "尊敬的客户，截至昨日最后一笔交易…",
			Account:      AccountPers,
			AccountLabel: "个人",
			Folder:       FolderAllInbox,
			TimeShort:    "11:30",
			TimeFull:     "2026/12/07 11:30",
			TimeCN:       "2026年12月7日 11:30",
			Unread:       true,
			Starred:      false,
			Paragraphs: []string{
				"尊敬的客户，您 2026 年 12 月电子账单已生成。截至昨日最后一笔入账交易，本期账单应还金额为 ¥ 4,286.50，最后还款日为 2026 年 12 月 25 日。",
				"本月消费主要集中在云服务订阅、餐饮出行与日常采买。您已开通自动关联还款，请提前确认绑定借记卡余额充足，避免产生逾期费用。",
			},
			CTALabel: "查看明细账单",
			AISummaryPoints: []string{
				"12 月账单金额 ¥ 4,286.50，最后还款日 12 月 25 日。",
				"已开通自动关联还款，仅需确认绑定储蓄卡余额充足即可。",
			},
			QuickReplies: []string{"已核对无误"},
		},
		{
			ID:            "mail-lin",
			Sender:        "林致远",
			SenderEmail:   "zhiyuan.lin@company.example",
			Recipient:     "alex@studio.dev",
			AvatarText:    "林",
			AvatarColor:   s.Hex("#0D9488"),
			Subject:       "Q4 设计系统规范评审纪要",
			Preview:       "已整理组件圆角、间距与深浅色规范…",
			Account:       AccountWork,
			AccountLabel:  "工作",
			Folder:        FolderDesign,
			TimeShort:     "昨天",
			TimeFull:      "2026/12/06 17:45",
			TimeCN:        "2026年12月6日 17:45",
			Unread:        false,
			Starred:       true,
			HasAttachment: true,
			Paragraphs: []string{
				"Hi Alex，昨天下午的 Q4 设计系统评审纪要和最终冻结的 Token 规范表已经整理在附件里了，重点确认了三项调整：",
				"第一，所有桌面端容器采用同心圆角公式（外层 R = 内层 R + Padding），杜绝双层圆角挤压感；第二，按钮按压反馈统一 140ms EaseOut + 0.96 轻缩放；第三，浅深色切换全部走语义色板映射，不再写死十六进制值。",
				"请帮忙在周三前确认一下前端和原生端的对齐进度，没问题的话我们就直接发版 v2.4。",
			},
			Attachments: []Attachment{
				{Name: "Q4-Design-System-Tokens-v2.4.pdf", Size: "2.4 MB", Kind: "PDF 文档"},
				{Name: "Arc-Components-Spec.pen", Size: "486 KB", Kind: "Pen 矢量稿"},
			},
			AISummaryPoints: []string{
				"冻结 3 项设计规范：同心圆角公式、140ms 触感按压回弹、全语义深浅色 Token。",
				"包含 2 份附件（规范 PDF 与 Pen 矢量稿）。",
				"待办事项：需要在本周三前确认原生端对齐进度后发布 v2.4。",
			},
			QuickReplies: []string{"附件已看，原生端周三前可以完成对齐，准时发 v2.4！", "同心圆角那条很赞，我把组件常量同步一下。"},
		},
		{
			ID:            "mail-raycast",
			Sender:        "Raycast",
			SenderEmail:   "hello@raycast.com",
			Recipient:     "alex@studio.dev",
			AvatarText:    "R",
			AvatarColor:   s.Hex("#EF4444"),
			Subject:       "探索全新快捷指令扩展商店",
			Preview:       "超过 1,500 款由社区打造的效率插件…",
			Account:       AccountPers,
			AccountLabel:  "个人",
			Folder:        FolderAllInbox,
			TimeShort:     "11/28",
			TimeFull:      "2026/11/28 10:15",
			TimeCN:        "2026年11月28日 10:15",
			Unread:        true,
			Starred:       false,
			AggregateHint: "聚合来自「Raycast」的邮件，让收件箱更整洁",
			Paragraphs: []string{
				"Raycast 扩展商店刚刚突破 1,500 款社区精品插件！现在可以直接通过全局快捷键一键检索 GitHub PR、管理本地端口、快速翻译与生成配色 Token。",
				"本月精选榜单重点推荐了 6 款开发者高频效率插件，支持一键零配置安装，欢迎点击下方按钮直接浏览。",
			},
			CTALabel: "浏览本月精选插件",
			AISummaryPoints: []string{
				"Raycast 商店突破 1,500 款社区扩展，附本月 6 款开发者推荐榜单。",
				"非紧急资讯类邮件，适合空余时浏览或一键归档。",
			},
			QuickReplies: []string{"感谢分享，周末体验一下新榜单插件"},
		},
		{
			ID:           "mail-github",
			Sender:       "GitHub",
			SenderEmail:  "notifications@github.com",
			Recipient:    "alex@studio.dev",
			AvatarText:   "G",
			AvatarColor:  s.Hex("#1F2328"),
			Subject:      "[PR #248] 优化同步引擎内存占用",
			Preview:      "CI 全部通过，静态内存下降 32%…",
			Account:      AccountWork,
			AccountLabel: "工作",
			Folder:       FolderProduct,
			TimeShort:    "11/27",
			TimeFull:     "2026/11/27 19:22",
			TimeCN:       "2026年11月27日 19:22",
			Unread:       true,
			Starred:      false,
			Paragraphs: []string{
				"@kevin-dev 在仓库 core/sync-engine 中更新了 Pull Request #248，并请求你的 Review。三平台（darwin/arm64、darwin/amd64、windows/amd64）单元测试与竞态检查已全部通过。",
				"核心改动：将邮件索引列表的快照缓冲改用复用池与增量 Diff 写入，连续运行 24 小时后常驻内存从 84 MB 降至 57 MB（下降 32%），GC 停顿缩短至 0.4ms 以内。",
			},
			CTALabel: "查看 Pull Request #248",
			AISummaryPoints: []string{
				"PR #248 三平台 CI 与 -race 全部全绿，请求你的代码评审。",
				"通过缓冲复用与增量 Diff，24h 内存占用下降 32%（84 MB → 57 MB）。",
			},
			QuickReplies: []string{"LGTM！内存曲线很干净，直接合入 main 吧。", "我今晚看下 Diff，明天上午前给出评审意见。"},
		},
		{
			ID:           "mail-chen",
			Sender:       "陈思琪",
			SenderEmail:  "siqi.chen@company.example",
			Recipient:    "alex@studio.dev",
			AvatarText:   "陈",
			AvatarColor:  s.Hex("#D97706"),
			Subject:      "下周二下午产品路线图对齐会议",
			Preview:      "请各位提前审阅 Q1 里程碑文档…",
			Account:      AccountWork,
			AccountLabel: "工作",
			Folder:       FolderWeekly,
			TimeShort:    "11/26",
			TimeFull:     "2026/11/26 16:08",
			TimeCN:       "2026年11月26日 16:08",
			Unread:       false,
			Starred:      false,
			Paragraphs: []string{
				"各位好，下周二（12 月 15 日）下午 14:30 - 16:00 我们在 3 楼玻璃会议室召开 Q1 产品路线图对齐会，线上同学可同步接入视频会议。",
				"本次会议主要确认三个核心议题：1. 桌面端 1.0 正式版发布节奏；2. 多账号离线全文检索（SQLite FTS5）验收标准；3. AI 摘要与智能聚合的隐私脱敏边界。请大家提前审阅共享文档并标注问题。",
			},
			CTALabel: "打开 Q1 路线图文档",
			AISummaryPoints: []string{
				"会议时间：下周二（12 月 15 日）14:30 - 16:00，地点 3 楼玻璃会议室。",
				"三大议题：1.0 发版节奏、FTS5 离线全文检索、AI 隐私边界。",
				"会前准备：提前审阅 Q1 里程碑文档并标注待讨论项。",
			},
			QuickReplies: []string{"收到，准时参加，周一前我会把技术评估写进文档。", "议题 2 和 3 我这边准备了原型 Demo，会上一起过一下。"},
		},
		{
			ID:           "mail-icloud",
			Sender:       "iCloud 团队",
			SenderEmail:  "noreply@icloud.example",
			Recipient:    "alex@icloud.example",
			AvatarText:   "iC",
			AvatarColor:  s.Hex("#0284C7"),
			Subject:      "您的 iCloud+ 自定义邮件域名已通过验证",
			Preview:      "SPF、DKIM 与 DMARC 记录均已生效…",
			Account:      AccountICloud,
			AccountLabel: "iCloud",
			Folder:       FolderAllInbox,
			TimeShort:    "11/25",
			TimeFull:     "2026/11/25 09:40",
			TimeCN:       "2026年11月25日 09:40",
			Unread:       true,
			Starred:      false,
			Paragraphs: []string{
				"恭喜！您的自定义域名 studio.dev 的全部 DNS 验证记录（MX、SPF、DKIM 与 DMARC）已生效，现在可以直接使用 alex@studio.dev 收发邮件并享受高送达率保护。",
			},
			AISummaryPoints: []string{
				"自定义域名 studio.dev 的邮件 DNS 记录全部校验通过并正式生效。",
			},
			QuickReplies: []string{"太好了，已确认生效"},
		},
		{
			ID:           "mail-draft-1",
			Sender:       "草稿 · 团队周报",
			SenderEmail:  "alex@studio.dev",
			Recipient:    "team@company.example",
			AvatarText:   "草",
			AvatarColor:  s.Hex("#64748B"),
			Subject:      "[草稿] MyGo 1.0 桌面端原生渲染调研结论",
			Preview:      "本周完成了 MyGo 1.0 与传统框架的实测对比…",
			Account:      AccountWork,
			AccountLabel: "工作",
			Folder:       FolderDrafts,
			TimeShort:    "11/24",
			TimeFull:     "2026/11/24 21:10",
			TimeCN:       "2026年11月24日 21:10",
			Unread:       false,
			Starred:      false,
			Paragraphs: []string{
				"本周完成了基于 MyGo 1.0 的原生桌面邮件客户端原型评估：在 CGO_ENABLED=0 全程零 CGO 约束下，三栏布局、列表细粒度刷新与弹簧动效均可稳定满帧运行，静态常驻内存约 35 MB。",
			},
			AISummaryPoints: []string{
				"待发送草稿：记录了 MyGo 1.0 桌面端实测内存与帧率结论。",
			},
			QuickReplies: []string{"补充完整性能数据后发出"},
		},
	}
}
