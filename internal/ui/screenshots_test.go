package ui

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/ai"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

// TestGenerateDemoScreenshots 仅在设置 PLUME_GEN_SHOTS=1 时执行，使用纯脱敏演示数据离屏渲染带 macOS 原生窗口圆角、红绿灯与阴影的 README 预览图。
func TestGenerateDemoScreenshots(t *testing.T) {
	if os.Getenv("PLUME_GEN_SHOTS") != "1" {
		t.Skip("设置 PLUME_GEN_SHOTS=1 以重新生成脱敏界面预览截图")
	}

	outDir := filepath.Join("..", "..", "docs", "screenshots")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}

	saveShot := func(tt *myui.Tester, filename string, dark bool) {
		t.Helper()
		tt.Advance(500 * time.Millisecond)
		raw := tt.Image()
		if raw == nil {
			t.Fatalf("渲染 %s 失败：Image() 为空", filename)
		}
		framed := frameAsMacOSWindow(raw, dark, 2.0)
		f, err := os.Create(filepath.Join(outDir, filename))
		if err != nil {
			t.Fatalf("创建文件 %s 失败: %v", filename, err)
		}
		defer f.Close()
		if err := png.Encode(f, framed); err != nil {
			t.Fatalf("编码 PNG %s 失败: %v", filename, err)
		}
	}

	// 使用纯虚构演示账号与演示邮件（绝不含任何真实邮箱、真实姓名或私人内容）
	newShowcaseModel := func(dark bool) (*MailModel, *myui.Tester) {
		m := NewMailModel(nil, true)
		m.darkMode.Set(dark)
		m.themeMode.Set("light")
		if dark {
			m.themeMode.Set("dark")
		}
		m.isDemoMode.Set(false)
		m.accounts.Set([]mail.AccountConfig{
			{
				ID:          "demo-work",
				Provider:    mail.ProviderGmail,
				Email:       "alex@studio.dev",
				DisplayName: "Alex Chen",
				Label:       "Gmail",
				ColorHex:    "#EA4335",
				IsDefault:   true,
			},
			{
				ID:          "demo-personal",
				Provider:    mail.Provider163,
				Email:       "alex_mail@163.example",
				DisplayName: "Alex",
				Label:       "163",
				ColorHex:    "#DC2626",
			},
			{
				ID:          "demo-icloud",
				Provider:    mail.ProviderICloud,
				Email:       "alex@icloud.example",
				DisplayName: "Alex",
				Label:       "iCloud",
				ColorHex:    "#0284C7",
			},
		})
		msgs := mail.DemoMessages()
		now := time.Now()
		todayAt := func(h, min int) time.Time {
			return time.Date(now.Year(), now.Month(), now.Day(), h, min, 0, 0, now.Location())
		}
		// 丰富林致远邮件的多格式附件，完整展示折角文档风附件图标（PDF / XLS / PPT / ZIP）
		for i := range msgs {
			switch msgs[i].AccountID {
			case "demo-work":
				msgs[i].AccountLabel = "Gmail"
				msgs[i].AccountColorHex = "#EA4335"
			case "demo-personal":
				msgs[i].AccountLabel = "163"
				msgs[i].AccountColorHex = "#DC2626"
			case "demo-icloud":
				msgs[i].AccountLabel = "iCloud"
				msgs[i].AccountColorHex = "#0284C7"
			}
			if msgs[i].ID == "demo:lin" {
				msgs[i].Date = time.Date(now.Year(), now.Month(), now.Day()-1, 17, 40, 0, 0, now.Location())
				msgs[i].HasAttach = true
				msgs[i].Attachments = []mail.Attachment{
					{ID: "att-1", Filename: "Q4-Design-System-Tokens-v2.4.pdf", ContentType: "application/pdf", Size: 2516582},
					{ID: "att-2", Filename: "Q4-Component-Audit-Metrics.xlsx", ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Size: 700416},
					{ID: "att-3", Filename: "Plume-Keynote-Review-Deck.pptx", ContentType: "application/vnd.openxmlformats-officedocument.presentationml.presentation", Size: 5033164},
					{ID: "att-4", Filename: "Design-Assets-Bundle-v2.4.zip", ContentType: "application/zip", Size: 13212057},
				}
			}
			if msgs[i].ID == "demo:linear" {
				msgs[i].HasAttach = true
				msgs[i].Attachments = []mail.Attachment{
					{ID: "att-lin-1", Filename: "Cycle-48-Benchmark.xlsx", ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", Size: 428032},
					{ID: "att-lin-2", Filename: "Sync-Engine-Architecture.docx", ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Size: 1187840},
				}
			}
		}

		// 补充纯脱敏往来邮件，用于真实展示「按主题会话聚合」与「按发件人聚合」的手风琴交互
		extraMsgs := []mail.Message{
			{
				ID:              "demo:lin-reply2",
				RemoteID:        "lin-reply2",
				AccountID:       "demo-work",
				AccountLabel:    "Gmail",
				AccountColorHex: "#EA4335",
				Provider:        mail.ProviderDemo,
				FromName:        "陈安宁",
				FromEmail:       "anning.chen@company.example",
				To:              []string{"alex@studio.dev", "zhiyuan.lin@company.example"},
				Subject:         "Re: Q4 设计系统规范评审纪要",
				Snippet:         "原生端已按 Token 表完成同心圆角与浅深色映射，附最新走查记录…",
				BodyText:        "Hi 两位，原生端已经对照 v2.4 Token 规范完成了全部容器的同心圆角与浅深色映射，浅/深主题零闪烁切换已通过验收。\n\n明天上午评审会前我会把最终安装包发到群里，大家可以直接回归。",
				Date:            todayAt(16, 10),
				Unread:          false,
				Starred:         true,
				FolderRole:      mail.RoleInbox,
				AvatarText:      "陈",
				AvatarColorHex:  "#2563EB",
			},
			{
				ID:              "demo:lin-init",
				RemoteID:        "lin-init",
				AccountID:       "demo-work",
				AccountLabel:    "Gmail",
				AccountColorHex: "#EA4335",
				Provider:        mail.ProviderDemo,
				FromName:        "林致远",
				FromEmail:       "zhiyuan.lin@company.example",
				To:              []string{"alex@studio.dev"},
				Subject:         "Q4 设计系统规范评审纪要",
				Snippet:         "先同步一版初稿文档，欢迎在周二评审会前补充意见…",
				BodyText:        "Hi Alex，先同步一版 Q4 设计系统规范评审初稿，包含桌面端间距体系与图标比例建议，欢迎周二评审会前补充意见。",
				Date:            now.AddDate(0, 0, -2),
				Unread:          false,
				FolderRole:      mail.RoleInbox,
				HasAttach:       true,
				Attachments: []mail.Attachment{
					{ID: "att-init-1", Filename: "Design-Spec-Draft.docx", ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Size: 892928},
				},
				AvatarText:     "林",
				AvatarColorHex: "#0D9488",
			},
			{
				ID:              "demo:linear-prev",
				RemoteID:        "linear-prev",
				AccountID:       "demo-work",
				AccountLabel:    "Gmail",
				AccountColorHex: "#EA4335",
				Provider:        mail.ProviderDemo,
				FromName:        "Linear",
				FromEmail:       "updates@linear.app",
				To:              []string{"alex@studio.dev"},
				Subject:         "Cycle 47 回顾：离线缓存与键盘快捷键升级",
				Snippet:         "全新命令面板检索提速 3 倍，离线队列自动合并冲突…",
				BodyText:        "Cycle 47 已顺利收官。本次重点升级了本地 SQLite 增量缓存与全局命令面板模糊检索，并补充了自定义视图快捷键支持。",
				Date:            now.AddDate(0, 0, -4),
				Unread:          false,
				FolderRole:      mail.RoleInbox,
				AvatarText:      "L",
				AvatarColorHex:  "#5E6AD2",
			},
		}
		msgs = append(msgs, extraMsgs...)
		m.messages.Set(msgs)
		m.groupByThread.Set(true)
		m.aggregatedSenders.Set(map[string]bool{
			"updates@linear.app": true,
		})
		m.expandedAcct.Set(map[string]bool{"demo-work": true})
		m.selectedID.Set("demo:craft")
		m.metaExpanded.Set(true)
		m.aiSummaries.Set(map[string]ai.SummaryResult{
			"demo:craft": {
				Summary: "Craft 3.0 现已面向 macOS 与移动端正式推送，核心推出 **合集视图**，可将分散的文档与项目资料自动组织为结构化表格或画廊。\n\n同时重构了跨区块实时协作引擎，并新增收藏页面与一键样式主题，提升团队日常记录与知识沉淀效率。",
				Replies: []string{
					"合集视图很实用，已经升级体验！",
					"请问什么时候支持本地 Markdown 双向同步？",
				},
			},
			"demo:linear": {
				Summary: "Cycle 48 完成移动端与桌面端共享同步引擎的增量索引重构，10k+ Issue 工作区冷启动耗时下降 **42%**，滚动稳定 **120fps**。\n\n路线图视图新增依赖关系高亮与归档里程碑一键折叠，随附性能基准表与架构说明文档。",
				Replies: []string{
					"收到，本周评审会我直接用新视图演示",
					"冷启动提升很明显，架构文档已存！",
				},
			},
		})

		tt := myui.NewTester(BuildAppView(m), 1320, 880)
		// 与下文手绘的 macOS 26 红绿灯右缘（72 + 6.75 ≈ 79pt）保持同源，走真实 c.TitleBar() 布局路径
		tt.SetTitleBar(myui.TitleBar{Height: 51, Left: 79, Bottom: 32, ControlsLeft: 18})
		tt.SetScale(2)
		tt.SetDark(dark)
		tt.Advance(500 * time.Millisecond)
		return m, tt
	}

	// 1. 浅色主界面（带聚合胶囊角标、附件回形针、单封「立即聚合」提示条与 Hero 头图）
	_, ttLight := newShowcaseModel(false)
	saveShot(ttLight, "plume-light-home.png", false)

	// 2. 会话聚合手风琴交互与多格式折角文档风附件图标（浅色）
	mAgg, ttAgg := newShowcaseModel(false)
	mAgg.metaExpanded.Set(false)
	mAgg.selectedID.Set("demo:lin-reply2")
	mAgg.activeReaderID.Set("demo:lin")
	saveShot(ttAgg, "plume-light-aggregate-attachments.png", false)

	// 3. 深色外观：按发件人聚合（「取消聚合」+ 完整折叠行）+ 深色折角附件图标 + Hero 头图
	mDark, ttDark := newShowcaseModel(true)
	mDark.metaExpanded.Set(false)
	mDark.selectedID.Set("demo:linear")
	mDark.activeReaderID.Set("demo:linear")
	saveShot(ttDark, "plume-dark-home.png", true)

	// 4. 浅色 AI 智能摘要要点与快捷回复建议
	mAI, ttAI := newShowcaseModel(false)
	mAI.aiKeyConfigured.Set(true)
	mAI.aiSummaryOpen.Set(true)
	saveShot(ttAI, "plume-light-ai-reply.png", false)

	// 5. 五合一邮箱账号管理大弹窗（品牌 Logo 卡片网格）
	mAcct, ttAcct := newShowcaseModel(true)
	mAcct.StartAddAccount(mail.ProviderGmail)
	mAcct.manageAccountsOpen.Set(true)
	saveShot(ttAcct, "plume-accounts-dialog.png", true)

	// 6. AI 助手设置页（9 大供应商预设、内嵌眼睛密钥框与可搜索单选模型列表）
	mAISet, ttAISet := newShowcaseModel(false)
	mAISet.aiProvider.Set("deepseek")
	mAISet.aiBaseURL.Set("https://api.deepseek.com/v1")
	mAISet.aiModel.Set("deepseek-chat")
	mAISet.aiKeyConfigured.Set(true)
	mAISet.aiAvailableModels.Set([]string{
		"deepseek-chat",
		"deepseek-reasoner",
		"deepseek-v3.2",
		"deepseek-r1-0528",
	})
	mAISet.settingsTab.Set("ai")
	mAISet.settingsOpen.Set(true)
	saveShot(ttAISet, "plume-ai-settings.png", false)

	// 7. 锤子 OS 轻拟物浅色主界面（暖象牙压纹、工业蓝立体按键、微凹搜索槽、左蓝指示条、精工铭牌）
	mSmLight, ttSmLight := newShowcaseModel(false)
	mSmLight.uiStyle.Set(store.UIStyleSmartisan)
	saveShot(ttSmLight, "plume-smartisan-light-home.png", false)

	// 8. 锤子 OS 轻拟物深色主界面（纯正炭黑拉丝压纹、阳极氧化倒角描边、发件人聚合与折角附件）
	mSmDark, ttSmDark := newShowcaseModel(true)
	mSmDark.uiStyle.Set(store.UIStyleSmartisan)
	mSmDark.metaExpanded.Set(false)
	mSmDark.selectedID.Set("demo:linear")
	mSmDark.activeReaderID.Set("demo:linear")
	saveShot(ttSmDark, "plume-smartisan-dark-home.png", true)

	// 9. 锤子 OS 设置中心（通用与外观双风格实时预览选择器 + 物理微凹分段器）
	mSmSet, ttSmSet := newShowcaseModel(false)
	mSmSet.uiStyle.Set(store.UIStyleSmartisan)
	mSmSet.settingsTab.Set("general")
	mSmSet.settingsOpen.Set(true)
	saveShot(ttSmSet, "plume-smartisan-settings.png", false)

	// 10. 本地 CLI（AI 自动化整理邮件）分级权限设置页（脱敏演示状态，不启动真实监听端口）
	mCLI, ttCLI := newShowcaseModel(false)
	mCLI.cliAccessMode.Set(store.CLIAccessOrganize)
	mCLI.cliStatusText.Set("已开启（允许整理与建规则）· 监听 127.0.0.1:54321 · 命令入口：/usr/local/bin/plume")
	mCLI.settingsTab.Set("ai")
	mCLI.aiSettingsSubTab.Set("cli")
	mCLI.settingsOpen.Set(true)
	saveShot(ttCLI, "plume-cli-settings.png", false)
}

// frameAsMacOSWindow 为离屏窗口内容套上 macOS 原生连续曲率（Squircle）大圆角、
// 左上角红绿灯按钮、极细玻璃描边与真实 2D 可分离高斯柔和漫射投影（零裁切边缘）。
func frameAsMacOSWindow(src *image.RGBA, dark bool, scale float64) *image.RGBA {
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()

	// 宽裕留白保证大半径高斯阴影自然衰减至完全透明，在白底/暗底 README 中绝无边界截断感
	padX := int(math.Round(60 * scale))
	padTop := int(math.Round(36 * scale))
	padBottom := int(math.Round(84 * scale))

	// 对齐现代 macOS（Sequoia / Tahoe）无标题栏统一工具栏窗口的连续曲率大圆角
	cornerR := 18.0 * scale
	// 连续曲率超椭圆系数：p=4.5 与 Apple kCACornerCurveContinuous 的柔和渐进曲率高度一致，
	// 外角圆润区间略扩大 1.24 倍以匹配等视觉半径的 Squircle 过渡
	const squircleP = 4.5
	const squircleExpand = 1.24

	dw := sw + padX*2
	dh := sh + padTop + padBottom
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	rx := float64(padX)
	ry := float64(padTop)
	rw := float64(sw)
	rh := float64(sh)

	// sdfContinuousRoundRect 计算 macOS 连续曲率圆角矩形的近似有符号像素距离（负值在内部，正值在外部）。
	sdfContinuousRoundRect := func(px, py, x, y, w, h, r float64) float64 {
		cx := x + w*0.5
		cy := y + h*0.5
		hw := w * 0.5
		hh := h * 0.5
		ax := math.Abs(px - cx)
		ay := math.Abs(py - cy)

		// 四个角过渡区半径（连续曲率需比纯圆弧更早平缓切入直边）
		cr := math.Min(r*squircleExpand, math.Min(hw, hh))
		ix := hw - cr
		iy := hh - cr

		dx := ax - ix
		dy := ay - iy
		if dx <= 0 && dy <= 0 {
			return math.Max(ax-hw, ay-hh)
		}
		if dx <= 0 {
			return ay - hh
		}
		if dy <= 0 {
			return ax - hw
		}
		// 角部采用 Lp 范数（超椭圆）并按梯度模长归一化，获得均匀精确的 1px 抗锯齿距离
		nx := dx / cr
		ny := dy / cr
		lp := math.Pow(math.Pow(nx, squircleP)+math.Pow(ny, squircleP), 1.0/squircleP)
		// 对 f(nx,ny) = (nx^p + ny^p)^(1/p) - 1 用 ||grad f|| 做一阶距离校正，保持角部与直边描边等宽
		gx := math.Pow(nx, squircleP-1)
		gy := math.Pow(ny, squircleP-1)
		gradNorm := math.Hypot(gx, gy) / math.Pow(lp, squircleP-1)
		if gradNorm < 1e-6 {
			gradNorm = 1
		}
		return (lp - 1.0) * cr / gradNorm
	}

	// 1. 生成窗口形状的浮点覆盖率掩膜，用于后续真实 2D 高斯模糊投影
	mask := make([]float32, dw*dh)
	for sy := 0; sy < sh; sy++ {
		dy := padTop + sy
		py := float64(dy) + 0.5
		rowOff := dy * dw
		for sx := 0; sx < sw; sx++ {
			dx := padX + sx
			px := float64(dx) + 0.5
			d := sdfContinuousRoundRect(px, py, rx, ry, rw, rh, cornerR)
			if d < 1.0 {
				cov := math.Max(0, math.Min(1, 0.5-d))
				if cov > 0 {
					mask[rowOff+dx] = float32(cov)
				}
			}
		}
	}

	// 2. 构建两层真实 2D 可分离高斯投影（模拟 macOS WindowServer 的丝绒漫射阴影，彻底告别生硬黑圈）：
	//    - 远景大漫射（Ambient）：略微内缩后做大半径高斯模糊并向下偏移，顶部极轻盈、底部温润承托；
	//    - 近景微锚定（Contact）：极轻小半径柔和接触影，增强悬浮立体感。
	farAlpha := 0.20
	nearAlpha := 0.08
	if dark {
		farAlpha = 0.42
		nearAlpha = 0.18
	}
	farMask := make([]float32, dw*dh)
	farOffY := int(math.Round(18 * scale))
	farInset := 2.0 * scale
	for sy := 0; sy < sh; sy++ {
		dy := padTop + sy + farOffY
		if dy < 0 || dy >= dh {
			continue
		}
		py := float64(padTop+sy) + 0.5
		rowOff := dy * dw
		for sx := 0; sx < sw; sx++ {
			dx := padX + sx
			px := float64(dx) + 0.5
			d := sdfContinuousRoundRect(px, py, rx+farInset, ry+farInset, rw-farInset*2, rh-farInset*2, math.Max(2, cornerR-farInset))
			if d < 1.0 {
				cov := math.Max(0, math.Min(1, 0.5-d))
				if cov > 0 {
					farMask[rowOff+dx] = float32(cov)
				}
			}
		}
	}
	gaussianBlurAlpha(farMask, dw, dh, 22.0*scale)

	nearMask := make([]float32, dw*dh)
	nearOffY := int(math.Round(3 * scale))
	for y := 0; y < dh; y++ {
		ny := y + nearOffY
		if ny < 0 || ny >= dh {
			continue
		}
		copy(nearMask[ny*dw:(ny+1)*dw], mask[y*dw:(y+1)*dw])
	}
	gaussianBlurAlpha(nearMask, dw, dh, 4.5*scale)

	// 将两层高斯投影以 Porter-Duff Over 合成到底层透明画布（纯黑 RGB=0，非预乘 Alpha）
	for i := 0; i < dw*dh; i++ {
		af := float64(farMask[i]) * farAlpha
		an := float64(nearMask[i]) * nearAlpha
		a := af + an*(1.0-af)
		if a > 0.001 {
			aa := uint8(math.Min(255, math.Round(a*255.0)))
			p := i * 4
			dst.Pix[p+3] = aa
		}
	}

	// 3. 将窗口内容按连续曲率圆角抗锯齿裁剪并叠合到投影上方，同时加 1px macOS 风格玻璃微描边
	outerBorderR, outerBorderG, outerBorderB, outerBorderA := 0.0, 0.0, 0.0, 0.09
	innerHiA := 0.0
	if dark {
		outerBorderR, outerBorderG, outerBorderB, outerBorderA = 0.0, 0.0, 0.0, 0.45
		innerHiA = 0.14
	}
	borderThick := 0.75 * scale
	innerThick := 1.0 * scale

	for sy := 0; sy < sh; sy++ {
		dy := padTop + sy
		py := float64(dy) + 0.5
		for sx := 0; sx < sw; sx++ {
			dx := padX + sx
			px := float64(dx) + 0.5
			d := sdfContinuousRoundRect(px, py, rx, ry, rw, rh, cornerR)
			if d >= 1.0 {
				continue
			}
			cov := math.Max(0, math.Min(1, 0.5-d))
			if cov <= 0 {
				continue
			}
			sc := src.RGBAAt(sx, sy)
			sr, sg, sb := float64(sc.R), float64(sc.G), float64(sc.B)

			// 极细外边缘描边（浅色淡灰边 / 深色暗边 + 内侧 1pt 玻璃高光线）
			if d > -borderThick-0.8 && d < 0.0 {
				inner := math.Max(0, math.Min(1, (d+borderThick+0.8)/0.8))
				outer := math.Max(0, math.Min(1, -d/0.6))
				ba := outerBorderA * inner * outer
				sr = sr*(1-ba) + outerBorderR*ba
				sg = sg*(1-ba) + outerBorderG*ba
				sb = sb*(1-ba) + outerBorderB*ba
			} else if innerHiA > 0 && d > -borderThick-innerThick-0.8 && d <= -borderThick {
				t1 := math.Max(0, math.Min(1, (d+borderThick+innerThick+0.8)/0.8))
				t2 := math.Max(0, math.Min(1, (-borderThick-d)/0.6))
				ba := innerHiA * t1 * t2
				sr = sr*(1-ba) + 255.0*ba
				sg = sg*(1-ba) + 255.0*ba
				sb = sb*(1-ba) + 255.0*ba
			}

			bg := dst.RGBAAt(dx, dy)
			invA := 1.0 - cov
			outA := cov + (float64(bg.A)/255.0)*invA
			outR := sr*cov + float64(bg.R)*invA
			outG := sg*cov + float64(bg.G)*invA
			outB := sb*cov + float64(bg.B)*invA
			dst.SetRGBA(dx, dy, color.RGBA{
				R: uint8(math.Min(255, math.Round(outR))),
				G: uint8(math.Min(255, math.Round(outG))),
				B: uint8(math.Min(255, math.Round(outB))),
				A: uint8(math.Min(255, math.Round(outA*255))),
			})
		}
	}

	// 4. 在左上角安全区绘制 macOS 原生红绿灯（按 macOS 26 TitleBarHiddenInset 实测尺寸与间距对齐）
	lights := []struct {
		cxPt   float64
		fill   color.RGBA
		stroke color.RGBA
	}{
		{cxPt: 25.0, fill: color.RGBA{0xFF, 0x5F, 0x57, 0xFF}, stroke: color.RGBA{0xE0, 0x44, 0x3E, 0xFF}},
		{cxPt: 48.5, fill: color.RGBA{0xFE, 0xBC, 0x2E, 0xFF}, stroke: color.RGBA{0xD8, 0x9E, 0x24, 0xFF}},
		{cxPt: 72.0, fill: color.RGBA{0x28, 0xC8, 0x40, 0xFF}, stroke: color.RGBA{0x1A, 0xAB, 0x29, 0xFF}},
	}
	// 垂直中心 25.5pt 与真实 macOS TitleBarHiddenInset 红绿灯及三栏顶栏中线保持一致
	cy := ry + 25.5*scale
	btnR := 6.75 * scale

	for _, l := range lights {
		cx := rx + l.cxPt*scale
		minX := int(math.Floor(cx - btnR - 2))
		maxX := int(math.Ceil(cx + btnR + 2))
		minY := int(math.Floor(cy - btnR - 2))
		maxY := int(math.Ceil(cy + btnR + 2))
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				if x < 0 || x >= dw || y < 0 || y >= dh {
					continue
				}
				dist := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy) - btnR
				if dist >= 1.0 {
					continue
				}
				cov := math.Max(0, math.Min(1, 0.5-dist))
				if cov <= 0 {
					continue
				}
				fr, fg, fb := float64(l.fill.R), float64(l.fill.G), float64(l.fill.B)
				// 顶部极细微高光 + 外缘 0.75pt 深一阶描边，还原 macOS 交通灯质感
				if dist > -0.75*scale {
					t := math.Max(0, math.Min(1, (dist+0.75*scale)/(0.75*scale)))
					fr = fr*(1-t) + float64(l.stroke.R)*t
					fg = fg*(1-t) + float64(l.stroke.G)*t
					fb = fb*(1-t) + float64(l.stroke.B)*t
				} else if float64(y)+0.5 < cy {
					hi := 0.12 * math.Max(0, 1.0-(cy-(float64(y)+0.5))/btnR)
					fr = fr*(1-hi) + 255*hi
					fg = fg*(1-hi) + 255*hi
					fb = fb*(1-hi) + 255*hi
				}
				bg := dst.RGBAAt(x, y)
				inv := 1.0 - cov
				dst.SetRGBA(x, y, color.RGBA{
					R: uint8(math.Min(255, math.Round(fr*cov+float64(bg.R)*inv))),
					G: uint8(math.Min(255, math.Round(fg*cov+float64(bg.G)*inv))),
					B: uint8(math.Min(255, math.Round(fb*cov+float64(bg.B)*inv))),
					A: uint8(math.Min(255, math.Round((cov+float64(bg.A)/255.0*inv)*255))),
				})
			}
		}
	}

	return dst
}

// gaussianBlurAlpha 使用 3 次可分离盒式卷积（中央极限定理高精度逼近 2D 高斯模糊，O(W*H) 零内存分配热点）
// 对单通道浮点阴影掩膜进行真 2D 高斯模糊。
func gaussianBlurAlpha(buf []float32, w, h int, sigma float64) {
	if sigma <= 0.4 || w <= 0 || h <= 0 {
		return
	}
	// 由 sigma 推导 3 趟盒式滤波的最优奇数窗口半径（Kovesi 近似公式）
	wIdeal := math.Sqrt(12.0*sigma*sigma/3.0 + 1.0)
	wl := int(math.Floor(wIdeal))
	if wl%2 == 0 {
		wl--
	}
	wu := wl + 2
	mIdeal := (12.0*sigma*sigma - float64(3*wl*wl) - float64(12*wl) - 9.0) / float64(-4*wl-4)
	m := int(math.Round(mIdeal))
	radii := [3]int{}
	for i := 0; i < 3; i++ {
		if i < m {
			radii[i] = (wl - 1) / 2
		} else {
			radii[i] = (wu - 1) / 2
		}
		if radii[i] < 1 {
			radii[i] = 1
		}
	}

	tmp := make([]float32, len(buf))
	for _, r := range radii {
		boxBlurH(buf, tmp, w, h, r)
		boxBlurV(tmp, buf, w, h, r)
	}
}

func boxBlurH(src, dst []float32, w, h, r int) {
	inv := float32(1.0 / float64(2*r+1))
	for y := 0; y < h; y++ {
		row := y * w
		var acc float32
		// 边界外视为透明 0（保证向画布边缘自然衰减）
		for dx := -r; dx <= r; dx++ {
			if dx >= 0 && dx < w {
				acc += src[row+dx]
			}
		}
		for x := 0; x < w; x++ {
			dst[row+x] = acc * inv
			left := x - r
			if left >= 0 && left < w {
				acc -= src[row+left]
			}
			right := x + r + 1
			if right >= 0 && right < w {
				acc += src[row+right]
			}
		}
	}
}

func boxBlurV(src, dst []float32, w, h, r int) {
	inv := float32(1.0 / float64(2*r+1))
	for x := 0; x < w; x++ {
		var acc float32
		for dy := -r; dy <= r; dy++ {
			if dy >= 0 && dy < h {
				acc += src[dy*w+x]
			}
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = acc * inv
			top := y - r
			if top >= 0 && top < h {
				acc -= src[top*w+x]
			}
			bottom := y + r + 1
			if bottom >= 0 && bottom < h {
				acc += src[bottom*w+x]
			}
		}
	}
}
