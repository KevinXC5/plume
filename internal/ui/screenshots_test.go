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
		}
		m.messages.Set(msgs)
		m.expandedAcct.Set(map[string]bool{"demo-work": true})
		m.selectedID.Set("demo:craft")
		m.metaExpanded.Set(true)
		m.aiSummaries.Set(map[string]ai.SummaryResult{
			"demo:craft": {
				Points: []string{
					"Craft 3.0 正式面向 macOS 与移动端推送，核心推出「合集视图」用于结构化组织文档与项目资料。",
					"重构跨区块实时协作引擎，并新增收藏页面与一键样式主题，提升长周期知识沉淀效率。",
				},
				Replies: []string{
					"合集视图很实用，已经升级体验！",
					"请问什么时候支持本地 Markdown 双向同步？",
				},
			},
		})

		tt := myui.NewTester(BuildAppView(m), 1320, 880)
		tt.SetScale(2)
		tt.SetDark(dark)
		tt.Advance(500 * time.Millisecond)
		return m, tt
	}

	// 1. 浅色主界面（带 macOS 红绿灯、原生窗口圆角与柔和悬浮阴影）
	_, ttLight := newShowcaseModel(false)
	saveShot(ttLight, "plume-light-home.png", false)

	// 2. 深色外观与 AI 智能摘要
	mDark, ttDark := newShowcaseModel(true)
	mDark.aiKeyConfigured.Set(true)
	mDark.aiSummaryOpen.Set(true)
	saveShot(ttDark, "plume-dark-home.png", true)

	// 3. 浅色 AI 智能摘要要点与快捷回复建议
	mAI, ttAI := newShowcaseModel(false)
	mAI.aiKeyConfigured.Set(true)
	mAI.aiSummaryOpen.Set(true)
	saveShot(ttAI, "plume-light-ai-reply.png", false)

	// 4. 五合一邮箱账号管理大弹窗
	mAcct, ttAcct := newShowcaseModel(true)
	mAcct.StartAddAccount(mail.ProviderGmail)
	mAcct.manageAccountsOpen.Set(true)
	saveShot(ttAcct, "plume-accounts-dialog.png", true)
}

// frameAsMacOSWindow 为离屏窗口内容套上 macOS 原生窗口大圆角、左上角红绿灯按钮、玻璃细描边与柔和透明投影。
func frameAsMacOSWindow(src *image.RGBA, dark bool, scale float64) *image.RGBA {
	sw := src.Bounds().Dx()
	sh := src.Bounds().Dy()

	padX := int(math.Round(36 * scale))
	padTop := int(math.Round(24 * scale))
	padBottom := int(math.Round(48 * scale))
	radius := 13.0 * scale

	dw := sw + padX*2
	dh := sh + padTop + padBottom
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	// 圆角矩形有符号距离函数（负值在内部，正值在外部）
	sdfRoundRect := func(px, py, rx, ry, rw, rh, r float64) float64 {
		cx := rx + rw*0.5
		cy := ry + rh*0.5
		qx := math.Abs(px-cx) - (rw*0.5 - r)
		qy := math.Abs(py-cy) - (rh*0.5 - r)
		outX := math.Max(qx, 0)
		outY := math.Max(qy, 0)
		return math.Hypot(outX, outY) + math.Min(math.Max(qx, qy), 0) - r
	}

	// 1. 绘制两层 macOS 风格柔和窗口阴影（远景漫射 + 近景接触）
	shadowOpacityFar := 0.24
	shadowOpacityNear := 0.14
	if dark {
		shadowOpacityFar = 0.44
		shadowOpacityNear = 0.28
	}
	farBlur := 22.0 * scale
	farOffY := 14.0 * scale
	nearBlur := 6.0 * scale
	nearOffY := 3.0 * scale

	rx := float64(padX)
	ry := float64(padTop)
	rw := float64(sw)
	rh := float64(sh)

	for y := 0; y < dh; y++ {
		py := float64(y) + 0.5
		for x := 0; x < dw; x++ {
			px := float64(x) + 0.5
			dFar := sdfRoundRect(px, py-farOffY, rx, ry, rw, rh, radius)
			aFar := 0.0
			if dFar <= farBlur*2.2 {
				t := math.Max(dFar, 0) / farBlur
				aFar = shadowOpacityFar * math.Exp(-t*t*1.85)
			}
			dNear := sdfRoundRect(px, py-nearOffY, rx, ry, rw, rh, radius)
			aNear := 0.0
			if dNear <= nearBlur*2.5 {
				t := math.Max(dNear, 0) / nearBlur
				aNear = shadowOpacityNear * math.Exp(-t*t*2.1)
			}
			a := aFar + aNear*(1-aFar)
			if a > 0.001 {
				aa := uint8(math.Min(255, math.Round(a*255)))
				// 非预乘转预乘写入 image.RGBA（黑阴影 RGB=0）
				dst.SetRGBA(x, y, color.RGBA{0, 0, 0, aa})
			}
		}
	}

	// 2. 将窗口内容做平滑抗锯齿圆角裁剪并叠合到阴影上方，同时描 1px 玻璃细边
	borderR, borderG, borderB, borderA := 15.0, 23.0, 42.0, 0.11
	if dark {
		borderR, borderG, borderB, borderA = 255.0, 255.0, 255.0, 0.14
	}
	borderThick := 1.0 * scale

	for sy := 0; sy < sh; sy++ {
		dy := padTop + sy
		py := float64(dy) + 0.5
		for sx := 0; sx < sw; sx++ {
			dx := padX + sx
			px := float64(dx) + 0.5
			d := sdfRoundRect(px, py, rx, ry, rw, rh, radius)
			if d >= 1.0 {
				continue
			}
			// 抗锯齿覆盖率
			cov := math.Max(0, math.Min(1, 0.5-d))
			if cov <= 0 {
				continue
			}
			sc := src.RGBAAt(sx, sy)
			sr, sg, sb := float64(sc.R), float64(sc.G), float64(sc.B)

			// 靠近圆角内边缘 1pt 叠合平滑玻璃描边（平滑过渡，无锯齿）
			if d > -borderThick-1.0 && d < 0.0 {
				inner := math.Max(0, math.Min(1, (d+borderThick+1.0)/1.0))
				outer := math.Max(0, math.Min(1, -d/0.8))
				ba := borderA * inner * outer
				sr = sr*(1-ba) + borderR*ba
				sg = sg*(1-ba) + borderG*ba
				sb = sb*(1-ba) + borderB*ba
			}

			// 将窗口像素与底层阴影按 Porter-Duff Over 合成（premultiplied）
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

	// 3. 在左上角安全区绘制 macOS 原生红绿灯（与顶部 40pt 标题安全区垂直居中）
	lights := []struct {
		cxPt   float64
		fill   color.RGBA
		stroke color.RGBA
	}{
		{cxPt: 20, fill: color.RGBA{0xFF, 0x5F, 0x57, 0xFF}, stroke: color.RGBA{0xE0, 0x44, 0x3E, 0xFF}},
		{cxPt: 40, fill: color.RGBA{0xFE, 0xBC, 0x2E, 0xFF}, stroke: color.RGBA{0xD8, 0x9E, 0x24, 0xFF}},
		{cxPt: 60, fill: color.RGBA{0x28, 0xC8, 0x40, 0xFF}, stroke: color.RGBA{0x1A, 0xAB, 0x29, 0xFF}},
	}
	cy := ry + 24.0*scale
	btnR := 6.0 * scale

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
