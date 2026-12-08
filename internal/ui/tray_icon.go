package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"sync"
)

const (
	macTrayIconSize = 36 // 2x Retina 对应 macOS 菜单栏 18pt 标准高度
	winTrayIconSize = 64 // Windows 通知区域高清基准尺寸（适配 100%~400% DPI）
)

var (
	macTrayIconOnce sync.Once
	macTrayIconPNG  []byte

	winTrayBaseOnce  sync.Once
	winTrayBaseLight *image.NRGBA
	winTrayBaseDark  *image.NRGBA

	winTrayCacheMu sync.RWMutex
	winTrayCache   = map[winTrayIconKey][]byte{}
)

type winTrayIconKey struct {
	dark  bool
	badge string
}

// formatMacTrayTitle 格式化 macOS 菜单栏图标右侧显示的未读数（0 未读时不显示文字）。
func formatMacTrayTitle(unread int) string {
	if unread <= 0 {
		return ""
	}
	if unread > 99 {
		return "99+"
	}
	return strconv.Itoa(unread)
}

// formatTrayBadge 格式化托盘角标与菜单项徽章文字。
func formatTrayBadge(unread int) string {
	if unread <= 0 {
		return ""
	}
	if unread > 99 {
		return "99+"
	}
	return strconv.Itoa(unread)
}

// formatTrayToolTip 生成托盘悬停提示文案，始终显示真实精确的未读数量。
func formatTrayToolTip(unread int) string {
	if unread <= 0 {
		return "Plume 邮件客户端"
	}
	return "Plume · " + strconv.Itoa(unread) + " 封未读邮件"
}

// macTrayTemplateIcon 返回 macOS 菜单栏专用的单色透明模板图标 PNG（信封 + Plume 羽毛笔锋）。
// 配合 IconIsTemplate=true 使用，macOS 会按浅/深色、液态玻璃菜单栏与选中态自动着墨。
func macTrayTemplateIcon() []byte {
	macTrayIconOnce.Do(func() {
		macTrayIconPNG = buildMacTrayTemplateIcon()
	})
	return macTrayIconPNG
}

func buildMacTrayTemplateIcon() []byte {
	const (
		size = macTrayIconSize
		ss   = 4 // 4x 超采样消除曲线与斜线锯齿
	)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	// 信封几何（36x36 坐标系）
	const (
		envMinX = 3.5
		envMaxX = 30.5
		envMinY = 9.5
		envMaxY = 28.5
		envR    = 3.4
		strokeW = 2.5
	)

	// 羽毛笔锋几何：从右上角轻盈斜落指向信封折心偏右
	const (
		qTipX, qTipY  = 19.6, 18.2
		qTopX, qTopY  = 32.8, 5.0
		qHalfWidthMax = 3.45
		qClearPad     = 1.35
	)

	// 羽轴单位向量与法向量
	dx := qTopX - qTipX
	dy := qTopY - qTipY
	axisLen := math.Hypot(dx, dy)
	ux, uy := dx/axisLen, dy/axisLen
	nx, ny := -uy, ux

	// 羽毛轮廓有向距离近似（<0 表示在羽毛内部）
	quillSDF := func(x, y float64) float64 {
		rx, ry := x-qTipX, y-qTipY
		t := (rx*ux + ry*uy) / axisLen
		perp := rx*nx + ry*ny
		if t < -0.05 || t > 1.05 {
			d1 := math.Hypot(x-qTipX, y-qTipY)
			d2 := math.Hypot(x-qTopX, y-qTopY)
			return math.Min(d1, d2)
		}
		// 羽叶宽度曲线：笔尖纤细，中后段舒展，顶部收锋
		tc := math.Max(0, math.Min(1, t))
		halfW := qHalfWidthMax * math.Sin(math.Pow(tc, 0.78)*math.Pi)
		if tc < 0.14 {
			halfW = math.Max(halfW, 0.95) // 保留纤细笔尖，避免缩略时断裂
		}
		// 羽毛轴线微微上拱，呈现轻盈书写姿态
		arch := -0.65 * math.Sin(tc*math.Pi)
		dPerp := math.Abs(perp-arch) - halfW
		dEnd := math.Max(-t*axisLen, (t-1)*axisLen)
		if dEnd > 0 {
			return math.Hypot(math.Max(dPerp, 0), dEnd)
		}
		return dPerp
	}

	// 圆角矩形轮廓 SDF
	envCenterX := (envMinX + envMaxX) * 0.5
	envCenterY := (envMinY + envMaxY) * 0.5
	envHalfW := (envMaxX - envMinX) * 0.5
	envHalfH := (envMaxY - envMinY) * 0.5

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			hits := 0
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(ss)
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(ss)

					qd := quillSDF(px, py)
					if qd <= 0 {
						// 羽毛中央刻出极细微高光羽裂线，增强 2x Retina 辨识度
						rx, ry := px-qTipX, py-qTipY
						t := (rx*ux + ry*uy) / axisLen
						perp := rx*nx + ry*ny
						// 只保留实心流畅羽形，在 18pt 下更稳健锐利
						_ = t
						_ = perp
						hits++
						continue
					}

					// 羽毛周围留出微妙负空间隔离信封线条，形成清晰前后层叠
					if qd < qClearPad {
						continue
					}

					// 1) 信封外框圆角矩形描边
					boxD := sdRoundedBox(px-envCenterX, py-envCenterY, envHalfW, envHalfH, envR)
					onFrame := math.Abs(boxD) <= strokeW*0.5

					// 2) 信封 V 形折痕（两侧向中心自然汇合，限制在信封内部）
					onFlap := false
					if boxD <= 0.4 {
						dLeft := distPointToSegment(px, py, envMinX+1.4, envMinY+1.8, envCenterX, envCenterY+1.4)
						dRight := distPointToSegment(px, py, envCenterX, envCenterY+1.4, envMaxX-1.4, envMinY+1.8)
						onFlap = math.Min(dLeft, dRight) <= (strokeW-0.25)*0.5
					}

					if onFrame || onFlap {
						hits++
					}
				}
			}
			if hits > 0 {
				alpha := uint8(math.Round(float64(hits) / float64(ss*ss) * 255.0))
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: alpha})
			}
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// windowsTrayIconPNG 生成 Windows 系统托盘图标 PNG（支持任务栏深浅色适配与右上角未读数红标）。
func windowsTrayIconPNG(dark bool, unread int) []byte {
	badge := formatTrayBadge(unread)
	key := winTrayIconKey{dark: dark, badge: badge}

	winTrayCacheMu.RLock()
	if cached, ok := winTrayCache[key]; ok {
		winTrayCacheMu.RUnlock()
		return cached
	}
	winTrayCacheMu.RUnlock()

	base := loadWindowsTrayBase(dark)
	dst := image.NewNRGBA(image.Rect(0, 0, winTrayIconSize, winTrayIconSize))
	if base != nil {
		copy(dst.Pix, base.Pix)
	}
	if badge != "" {
		drawUnreadBadgeOverlay(dst, badge, dark)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		if dark {
			return embeddedIconDark
		}
		return embeddedIconLight
	}
	out := buf.Bytes()

	winTrayCacheMu.Lock()
	winTrayCache[key] = out
	winTrayCacheMu.Unlock()
	return out
}

func loadWindowsTrayBase(dark bool) *image.NRGBA {
	winTrayBaseOnce.Do(func() {
		winTrayBaseLight = decodeAndFitTrayBase(embeddedIconLight, winTrayIconSize)
		winTrayBaseDark = decodeAndFitTrayBase(embeddedIconDark, winTrayIconSize)
	})
	if dark && winTrayBaseDark != nil {
		return winTrayBaseDark
	}
	if winTrayBaseLight != nil {
		return winTrayBaseLight
	}
	return winTrayBaseDark
}

// decodeAndFitTrayBase 解码内置应用图标，裁去外围 10% 透明留白并双线性缩放到托盘基准尺寸，
// 让图标在 Windows 16x16~32x32 通知区域内视觉饱满不显小。
func decodeAndFitTrayBase(raw []byte, target int) *image.NRGBA {
	if len(raw) == 0 {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	// 内置 SVG 图标主体 Squircle 位于 [100..924]/1024，按 8.8% 裁剪边距兼顾圆角阴影完整与饱满度
	cropX := int(math.Round(float64(w) * 0.088))
	cropY := int(math.Round(float64(h) * 0.088))
	cropW := w - cropX*2
	cropH := h - cropY*2
	if cropW <= 0 || cropH <= 0 {
		cropX, cropY, cropW, cropH = 0, 0, w, h
	}

	const pad = 2
	inner := target - pad*2
	dst := image.NewNRGBA(image.Rect(0, 0, target, target))
	for dy := 0; dy < inner; dy++ {
		sy := float64(b.Min.Y+cropY) + (float64(dy)+0.5)*float64(cropH)/float64(inner) - 0.5
		for dx := 0; dx < inner; dx++ {
			sx := float64(b.Min.X+cropX) + (float64(dx)+0.5)*float64(cropW)/float64(inner) - 0.5
			dst.SetNRGBA(dx+pad, dy+pad, sampleBilinearNRGBA(src, sx, sy))
		}
	}
	return dst
}

func sampleBilinearNRGBA(src image.Image, x, y float64) color.NRGBA {
	b := src.Bounds()
	x = math.Max(float64(b.Min.X), math.Min(float64(b.Max.X-1), x))
	y = math.Max(float64(b.Min.Y), math.Min(float64(b.Max.Y-1), y))
	x0 := int(math.Floor(x))
	y0 := int(math.Floor(y))
	x1 := min(x0+1, b.Max.X-1)
	y1 := min(y0+1, b.Max.Y-1)
	fx := x - float64(x0)
	fy := y - float64(y0)

	c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
	c10 := color.NRGBAModel.Convert(src.At(x1, y0)).(color.NRGBA)
	c01 := color.NRGBAModel.Convert(src.At(x0, y1)).(color.NRGBA)
	c11 := color.NRGBAModel.Convert(src.At(x1, y1)).(color.NRGBA)

	// 预乘 alpha 插值避免边缘泛黑
	blend := func(w00, w10, w01, w11 float64) color.NRGBA {
		a := w00*float64(c00.A) + w10*float64(c10.A) + w01*float64(c01.A) + w11*float64(c11.A)
		if a <= 0.5 {
			return color.NRGBA{}
		}
		pr := w00*float64(c00.R)*float64(c00.A) + w10*float64(c10.R)*float64(c10.A) +
			w01*float64(c01.R)*float64(c01.A) + w11*float64(c11.R)*float64(c11.A)
		pg := w00*float64(c00.G)*float64(c00.A) + w10*float64(c10.G)*float64(c10.A) +
			w01*float64(c01.G)*float64(c01.A) + w11*float64(c11.G)*float64(c11.A)
		pb := w00*float64(c00.B)*float64(c00.A) + w10*float64(c10.B)*float64(c10.A) +
			w01*float64(c01.B)*float64(c01.A) + w11*float64(c11.B)*float64(c11.A)
		return color.NRGBA{
			R: clampByte(pr / a),
			G: clampByte(pg / a),
			B: clampByte(pb / a),
			A: clampByte(a),
		}
	}
	return blend((1-fx)*(1-fy), fx*(1-fy), (1-fx)*fy, fx*fy)
}

// drawUnreadBadgeOverlay 在 64x64 托盘图标右上角绘制高对比度红底白字未读角标。
func drawUnreadBadgeOverlay(dst *image.NRGBA, text string, darkTaskbar bool) {
	if dst == nil || text == "" {
		return
	}
	const (
		badgeH   = 32.0
		radius   = badgeH * 0.5
		ringW    = 2.0
		marginR  = 1.0
		marginT  = 1.0
		subSteps = 4
	)

	var badgeW float64
	switch len(text) {
	case 1:
		badgeW = 32.0
	case 2:
		badgeW = 44.0
	default:
		badgeW = 54.0
	}

	cx := float64(dst.Bounds().Dx()) - marginR - badgeW*0.5
	cy := marginT + badgeH*0.5
	halfW := badgeW * 0.5
	halfH := badgeH * 0.5

	// 描边色随任务栏深浅色自适应，在深/浅背景与底层图标间均保持清晰轮廓
	ringCol := color.NRGBA{R: 255, G: 255, B: 255, A: 242}
	if darkTaskbar {
		ringCol = color.NRGBA{R: 15, G: 23, B: 42, A: 235}
	}

	minX := max(0, int(math.Floor(cx-halfW-ringW-2)))
	maxX := min(dst.Bounds().Dx()-1, int(math.Ceil(cx+halfW+ringW+2)))
	minY := max(0, int(math.Floor(cy-halfH-ringW-2)))
	maxY := min(dst.Bounds().Dy()-1, int(math.Ceil(cy+halfH+ringW+2)))

	for y := minY; y <= maxY; y++ {
		tGrad := math.Max(0, math.Min(1, (float64(y)-(cy-halfH))/badgeH))
		fillCol := color.NRGBA{
			R: clampByte(242 - tGrad*22), // #F23838 -> #DC2626 柔和立体通知红
			G: clampByte(58 - tGrad*20),
			B: clampByte(58 - tGrad*20),
			A: 255,
		}
		for x := minX; x <= maxX; x++ {
			var fillCov, ringCov float64
			for sy := 0; sy < subSteps; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(subSteps)
				for sx := 0; sx < subSteps; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(subSteps)
					d := sdRoundedBox(px-cx, py-cy, halfW, halfH, radius)
					if d <= 0 {
						fillCov++
					} else if d <= ringW {
						ringCov++
					}
				}
			}
			inv := 1.0 / float64(subSteps*subSteps)
			if ringCov > 0 {
				rc := ringCol
				rc.A = clampByte(float64(rc.A) * ringCov * inv)
				blendOver(dst, x, y, rc)
			}
			if fillCov > 0 {
				fc := fillCol
				fc.A = clampByte(255.0 * fillCov * inv)
				blendOver(dst, x, y, fc)
			}
		}
	}

	// 绘制居中粗体白色数字
	drawBadgeGlyphString(dst, text, cx, cy)
}

// 5x7 粗体数字与加号字模，保证在 Windows 16x16~32x32 托盘缩放下依然清晰锐利。
var badgeGlyph5x7 = map[rune][7]string{
	'0': {
		".###.",
		"##.##",
		"##.##",
		"##.##",
		"##.##",
		"##.##",
		".###.",
	},
	'1': {
		"..##.",
		".###.",
		"####.",
		"..##.",
		"..##.",
		"..##.",
		"#####",
	},
	'2': {
		".###.",
		"##.##",
		"...##",
		"..##.",
		".##..",
		"##...",
		"#####",
	},
	'3': {
		".###.",
		"##.##",
		"...##",
		"..##.",
		"...##",
		"##.##",
		".###.",
	},
	'4': {
		"...##",
		"..###",
		".####",
		"##.##",
		"#####",
		"...##",
		"...##",
	},
	'5': {
		"#####",
		"##...",
		"####.",
		"...##",
		"...##",
		"##.##",
		".###.",
	},
	'6': {
		".###.",
		"##...",
		"####.",
		"##.##",
		"##.##",
		"##.##",
		".###.",
	},
	'7': {
		"#####",
		"...##",
		"..##.",
		"..##.",
		".##..",
		".##..",
		".##..",
	},
	'8': {
		".###.",
		"##.##",
		"##.##",
		".###.",
		"##.##",
		"##.##",
		".###.",
	},
	'9': {
		".###.",
		"##.##",
		"##.##",
		".####",
		"...##",
		"##.##",
		".###.",
	},
	'+': {
		".....",
		"..#..",
		"..#..",
		"#####",
		"..#..",
		"..#..",
		".....",
	},
}

func drawBadgeGlyphString(dst *image.NRGBA, text string, cx, cy float64) {
	runes := []rune(text)
	if len(runes) == 0 {
		return
	}
	var scale float64
	var gap float64
	switch len(runes) {
	case 1:
		scale = 2.85
		gap = 0
	case 2:
		scale = 2.6
		gap = 2.4
	default:
		scale = 2.15
		gap = 1.9
	}

	const cols, rows = 5.0, 7.0
	glyphW := cols * scale
	glyphH := rows * scale
	totalW := float64(len(runes))*glyphW + float64(len(runes)-1)*gap
	startX := cx - totalW*0.5
	startY := cy - glyphH*0.5

	for idx, ch := range runes {
		grid, ok := badgeGlyph5x7[ch]
		if !ok {
			continue
		}
		gx := startX + float64(idx)*(glyphW+gap)
		for row := 0; row < 7; row++ {
			for col := 0; col < 5; col++ {
				if grid[row][col] != '#' {
					continue
				}
				x0 := gx + float64(col)*scale
				y0 := startY + float64(row)*scale
				// 略微外扩 0.14px 并在角点柔和融合，让缩放后的白色数字笔画更连贯圆润
				fillSoftRect(dst, x0-0.14, y0-0.14, x0+scale+0.14, y0+scale+0.14, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
}

// fillSoftRect 带亚像素覆盖率抗锯齿地绘制矩形像素块。
func fillSoftRect(dst *image.NRGBA, x0, y0, x1, y1 float64, c color.NRGBA) {
	ix0 := max(0, int(math.Floor(x0)))
	iy0 := max(0, int(math.Floor(y0)))
	ix1 := min(dst.Bounds().Dx()-1, int(math.Floor(x1)))
	iy1 := min(dst.Bounds().Dy()-1, int(math.Floor(y1)))
	for y := iy0; y <= iy1; y++ {
		oy := math.Max(0, math.Min(y1, float64(y+1))-math.Max(y0, float64(y)))
		if oy <= 0 {
			continue
		}
		for x := ix0; x <= ix1; x++ {
			ox := math.Max(0, math.Min(x1, float64(x+1))-math.Max(x0, float64(x)))
			if ox <= 0 {
				continue
			}
			sc := c
			sc.A = clampByte(float64(c.A) * ox * oy)
			blendOver(dst, x, y, sc)
		}
	}
}

func blendOver(dst *image.NRGBA, x, y int, src color.NRGBA) {
	if src.A == 0 {
		return
	}
	if src.A == 255 {
		dst.SetNRGBA(x, y, src)
		return
	}
	bg := dst.NRGBAAt(x, y)
	sa := float64(src.A) / 255.0
	ba := float64(bg.A) / 255.0
	oa := sa + ba*(1-sa)
	if oa <= 0 {
		dst.SetNRGBA(x, y, color.NRGBA{})
		return
	}
	r := (float64(src.R)*sa + float64(bg.R)*ba*(1-sa)) / oa
	g := (float64(src.G)*sa + float64(bg.G)*ba*(1-sa)) / oa
	b := (float64(src.B)*sa + float64(bg.B)*ba*(1-sa)) / oa
	dst.SetNRGBA(x, y, color.NRGBA{
		R: clampByte(r),
		G: clampByte(g),
		B: clampByte(b),
		A: clampByte(oa * 255.0),
	})
}

func sdRoundedBox(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	inside := math.Min(math.Max(qx, qy), 0)
	return outside + inside - r
}

func distPointToSegment(px, py, ax, ay, bx, by float64) float64 {
	abx, aby := bx-ax, by-ay
	l2 := abx*abx + aby*aby
	if l2 == 0 {
		return math.Hypot(px-ax, py-ay)
	}
	t := ((px-ax)*abx + (py-ay)*aby) / l2
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(px-(ax+t*abx), py-(ay+t*aby))
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
