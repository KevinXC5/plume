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
	// macOS 菜单栏采用 4x 超清基准（72px 对应 18pt 标准高度），
	// 经 CoreGraphics 高阶降采样后在 2x/3x Retina 屏幕上曲线与小字号角标均锐利顺滑。
	macTrayIconHeight = 72
	macTrayBaseWidth  = 88 // 0 未读：22pt 紧凑图标
	winTrayIconSize   = 64 // Windows 通知区域高清基准尺寸（适配 100%~400% DPI）
)

var (
	macTrayCacheMu sync.RWMutex
	macTrayCache   = map[trayIconKey][]byte{}

	winTrayBaseOnce  sync.Once
	winTrayBaseLight *image.NRGBA
	winTrayBaseDark  *image.NRGBA

	winTrayCacheMu sync.RWMutex
	winTrayCache   = map[trayIconKey][]byte{}
)

type trayIconKey struct {
	dark  bool
	badge string
}

// formatTrayBadge 格式化托盘右上角未读角标文字（0 未读为空，超过 99 折叠为 99+）。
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

// macTrayIconWidthForBadge 按角标字符数返回画布宽度，保持信封+羽毛左侧锚点恒定不抖动。
func macTrayIconWidthForBadge(badge string) int {
	switch len(badge) {
	case 0:
		return macTrayBaseWidth // 22pt
	case 1:
		return 92 // 23pt
	case 2:
		return 98 // 24.5pt
	default:
		return 108 // 27pt (99+)
	}
}

// macTrayIconPNG 返回 macOS 菜单栏图标 PNG 与模板标记：
//   - 无未读：返回单色纯黑透明模板图标（isTemplate=true），原生适配浅/深色、液态玻璃与点击高亮；
//   - 有未读：返回随菜单栏明暗着色的信封+左上羽毛图标与右上角透明镂空红底白字未读角标（isTemplate=false）。
func macTrayIconPNG(dark bool, unread int) (pngBytes []byte, isTemplate bool) {
	badge := formatTrayBadge(unread)
	isTemplate = badge == ""
	// 模板图标与菜单栏明暗无关，统一复用 dark=false 键缓存
	key := trayIconKey{dark: dark && !isTemplate, badge: badge}

	macTrayCacheMu.RLock()
	if cached, ok := macTrayCache[key]; ok {
		macTrayCacheMu.RUnlock()
		return cached, isTemplate
	}
	macTrayCacheMu.RUnlock()

	out := buildMacTrayIcon(key.dark, badge, isTemplate)

	macTrayCacheMu.Lock()
	macTrayCache[key] = out
	macTrayCacheMu.Unlock()
	return out, isTemplate
}

// macTrayTemplateIcon 返回 0 未读时的纯模板图标 PNG。
func macTrayTemplateIcon() []byte {
	raw, _ := macTrayIconPNG(false, 0)
	return raw
}

func buildMacTrayIcon(darkBar bool, badge string, isTemplate bool) []byte {
	width := macTrayIconWidthForBadge(badge)
	const (
		height = macTrayIconHeight
		ss     = 3 // 配合 4x 画布相当于 12x 等效超采样，兼顾极致平滑与生成速度
	)
	img := image.NewNRGBA(image.Rect(0, 0, width, height))

	// 图标主体墨色：模板图标必须为纯黑通道；有红标时按菜单栏深浅外观自动取白/炭黑
	ink := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	if !isTemplate {
		if darkBar {
			ink = color.NRGBA{R: 255, G: 255, B: 255, A: 245}
		} else {
			ink = color.NRGBA{R: 24, G: 24, B: 27, A: 238}
		}
	}

	// 信封几何（固定锚定在左侧，保证 0 -> 1 -> 99+ 切换时信封与羽毛位置稳如泰山）
	const (
		envMinX = 12.0
		envMaxX = 74.0
		envMinY = 18.0
		envMaxY = 62.0
		envR    = 8.4
		strokeW = 6.2
	)

	// 羽毛笔锋几何：移至左上角舒展斜落指向信封折心，完整释放右上角留给未读数量角标
	const (
		qTipX, qTipY  = 40.5, 41.2
		qTopX, qTopY  = 3.4, 4.4
		qHalfWidthMax = 8.6
		qClearPad     = 3.4
	)

	dx := qTopX - qTipX
	dy := qTopY - qTipY
	axisLen := math.Hypot(dx, dy)
	ux, uy := dx/axisLen, dy/axisLen
	// 取向右上微拱的法向量，让羽叶舒展贴合信封左上方
	nx, ny := uy, -ux

	quillSDF := func(x, y float64) float64 {
		rx, ry := x-qTipX, y-qTipY
		t := (rx*ux + ry*uy) / axisLen
		perp := rx*nx + ry*ny
		if t < -0.05 || t > 1.05 {
			d1 := math.Hypot(x-qTipX, y-qTipY)
			d2 := math.Hypot(x-qTopX, y-qTopY)
			return math.Min(d1, d2)
		}
		tc := math.Max(0, math.Min(1, t))
		halfW := qHalfWidthMax * math.Sin(math.Pow(tc, 0.78)*math.Pi)
		if tc < 0.14 {
			halfW = math.Max(halfW, 2.2) // 保留清晰笔尖，避免降采样断裂
		}
		arch := 1.6 * math.Sin(tc*math.Pi)
		dPerp := math.Abs(perp-arch) - halfW
		dEnd := math.Max(-t*axisLen, (t-1)*axisLen)
		if dEnd > 0 {
			return math.Hypot(math.Max(dPerp, 0), dEnd)
		}
		return dPerp
	}

	envCenterX := (envMinX + envMaxX) * 0.5
	envCenterY := (envMinY + envMaxY) * 0.5
	envHalfW := (envMaxX - envMinX) * 0.5
	envHalfH := (envMaxY - envMinY) * 0.5

	// 仅遍历主体包围盒，减少无谓像素计算
	bodyMaxX := min(width, int(math.Ceil(envMaxX+strokeW+2)))
	invSamples := 1.0 / float64(ss*ss)
	for y := 0; y < height; y++ {
		for x := 0; x < bodyMaxX; x++ {
			hits := 0
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(ss)
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(ss)

					qd := quillSDF(px, py)
					if qd <= 0 {
						hits++
						continue
					}
					// 羽毛四周留出负空间切开信封线条，形成干脆利落的前后层叠
					if qd < qClearPad {
						continue
					}

					boxD := sdRoundedBox(px-envCenterX, py-envCenterY, envHalfW, envHalfH, envR)
					onFrame := math.Abs(boxD) <= strokeW*0.5

					onFlap := false
					if boxD <= 0.8 {
						dLeft := distPointToSegment(px, py, envMinX+3.8, envMinY+4.4, envCenterX, envCenterY+3.2)
						dRight := distPointToSegment(px, py, envCenterX, envCenterY+3.2, envMaxX-3.8, envMinY+4.4)
						onFlap = math.Min(dLeft, dRight) <= (strokeW-0.5)*0.5
					}
					if onFrame || onFlap {
						hits++
					}
				}
			}
			if hits > 0 {
				a := clampByte(float64(ink.A) * float64(hits) * invSamples)
				img.SetNRGBA(x, y, color.NRGBA{R: ink.R, G: ink.G, B: ink.B, A: a})
			}
		}
	}

	if badge != "" {
		drawMacUnreadBadgeOverlay(img, badge)
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// drawMacUnreadBadgeOverlay 在 72px 高 macOS 菜单栏图标右上角绘制带透明镂空隔断的红底白字角标。
func drawMacUnreadBadgeOverlay(dst *image.NRGBA, text string) {
	if dst == nil || text == "" {
		return
	}
	const (
		badgeH    = 38.0
		radius    = badgeH * 0.5
		knockoutW = 3.4 // 透明镂空描边，在浅/深/半透明毛玻璃菜单栏下边缘都通透干净
		marginR   = 2.0
		marginT   = 2.0
		subSteps  = 4
	)

	var badgeW float64
	switch len(text) {
	case 1:
		badgeW = 38.0
	case 2:
		badgeW = 50.0
	default:
		badgeW = 62.0
	}

	cx := float64(dst.Bounds().Dx()) - marginR - badgeW*0.5
	cy := marginT + badgeH*0.5
	halfW := badgeW * 0.5
	halfH := badgeH * 0.5

	minX := max(0, int(math.Floor(cx-halfW-knockoutW-2)))
	maxX := min(dst.Bounds().Dx()-1, int(math.Ceil(cx+halfW+knockoutW+2)))
	minY := max(0, int(math.Floor(cy-halfH-knockoutW-2)))
	maxY := min(dst.Bounds().Dy()-1, int(math.Ceil(cy+halfH+knockoutW+2)))

	inv := 1.0 / float64(subSteps*subSteps)
	for y := minY; y <= maxY; y++ {
		tGrad := math.Max(0, math.Min(1, (float64(y)-(cy-halfH))/badgeH))
		fillCol := color.NRGBA{
			R: clampByte(255 - tGrad*24), // #FF3B30 -> #E72323 Apple 原生通知红渐变
			G: clampByte(59 - tGrad*24),
			B: clampByte(48 - tGrad*16),
			A: 255,
		}
		for x := minX; x <= maxX; x++ {
			var fillCov, knockCov float64
			for sy := 0; sy < subSteps; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(subSteps)
				for sx := 0; sx < subSteps; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(subSteps)
					d := sdRoundedBox(px-cx, py-cy, halfW, halfH, radius)
					if d <= 0 {
						fillCov++
						knockCov++
					} else if d <= knockoutW {
						knockCov++
					}
				}
			}
			if knockCov > 0 {
				// 擦除底层信封线条的透明隔离环，避免红标边缘与线条糊在一起
				bg := dst.NRGBAAt(x, y)
				if bg.A > 0 {
					keep := 1.0 - knockCov*inv
					if keep <= 0.001 {
						dst.SetNRGBA(x, y, color.NRGBA{})
					} else {
						bg.A = clampByte(float64(bg.A) * keep)
						dst.SetNRGBA(x, y, bg)
					}
				}
			}
			if fillCov > 0 {
				fc := fillCol
				fc.A = clampByte(255.0 * fillCov * inv)
				blendOver(dst, x, y, fc)
			}
		}
	}

	// 按字符数量精调高清圆润矢量数字尺寸，确保 18pt 下清晰利落
	var glyphH, glyphW, gap, strokeR float64
	switch len(text) {
	case 1:
		glyphH = 22.0
		glyphW = 13.5
		gap = 0
		strokeR = 2.45
	case 2:
		glyphH = 20.5
		glyphW = 12.2
		gap = 3.2
		strokeR = 2.2
	default:
		glyphH = 18.0
		glyphW = 10.6
		gap = 2.4
		strokeR = 1.95
	}
	drawVectorBadgeString(dst, text, cx, cy, glyphW, glyphH, gap, strokeR)
}

// windowsTrayIconPNG 生成 Windows 系统托盘图标 PNG（支持任务栏深浅色适配与右上角未读数红标）。
func windowsTrayIconPNG(dark bool, unread int) []byte {
	badge := formatTrayBadge(unread)
	key := trayIconKey{dark: dark, badge: badge}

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

// decodeAndFitTrayBase 解码内置应用图标，裁去外围透明留白并双线性缩放到托盘基准尺寸，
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

// drawUnreadBadgeOverlay 在 64x64 Windows 托盘图标右上角绘制高对比度红底白字未读角标。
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
			R: clampByte(242 - tGrad*22),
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

	var glyphH, glyphW, gap, strokeR float64
	switch len(text) {
	case 1:
		glyphH = 18.5
		glyphW = 11.4
		gap = 0
		strokeR = 2.05
	case 2:
		glyphH = 17.5
		glyphW = 10.6
		gap = 2.8
		strokeR = 1.9
	default:
		glyphH = 15.2
		glyphW = 9.0
		gap = 2.0
		strokeR = 1.65
	}
	drawVectorBadgeString(dst, text, cx, cy, glyphW, glyphH, gap, strokeR)
}

// drawVectorBadgeString 使用平滑圆角 SDF 矢量笔画绘制居中纯白数字与加号，
// 媲美 SF Pro Rounded Bold 视觉观感，且在任意高分屏缩放下保持零锯齿。
func drawVectorBadgeString(dst *image.NRGBA, text string, cx, cy, glyphW, glyphH, gap, strokeR float64) {
	runes := []rune(text)
	if len(runes) == 0 {
		return
	}
	// 为 '1' 与 '+' 分配更符合光学比例的字宽，避免留白过大
	widths := make([]float64, len(runes))
	totalW := 0.0
	for i, ch := range runes {
		w := glyphW
		switch ch {
		case '1':
			w = glyphW * 0.72
		case '+':
			w = glyphW * 0.86
		}
		widths[i] = w
		totalW += w
	}
	totalW += float64(len(runes)-1) * gap

	curX := cx - totalW*0.5
	for i, ch := range runes {
		w := widths[i]
		gx := curX + w*0.5
		// 单个 '1' 视觉上微偏左一点点，抵消左上斜钩造成的右倾错觉
		if len(runes) == 1 && ch == '1' {
			gx -= strokeR * 0.12
		}
		drawVectorGlyph(dst, ch, gx, cy, glyphW, glyphH, strokeR)
		curX += w + gap
	}
}

func drawVectorGlyph(dst *image.NRGBA, ch rune, cx, cy, boxW, boxH, strokeR float64) {
	const ss = 4
	halfW := boxW*0.5 - strokeR
	halfH := boxH*0.5 - strokeR
	if halfW < 1 {
		halfW = 1
	}
	if halfH < 1 {
		halfH = 1
	}

	minX := max(0, int(math.Floor(cx-boxW*0.5-strokeR-2)))
	maxX := min(dst.Bounds().Dx()-1, int(math.Ceil(cx+boxW*0.5+strokeR+2)))
	minY := max(0, int(math.Floor(cy-boxH*0.5-strokeR-2)))
	maxY := min(dst.Bounds().Dy()-1, int(math.Ceil(cy+boxH*0.5+strokeR+2)))

	inv := 1.0 / float64(ss*ss)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			hits := 0
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(ss) - cy
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(ss) - cx
					if vectorGlyphDist(ch, px, py, halfW, halfH) <= strokeR {
						hits++
					}
				}
			}
			if hits > 0 {
				blendOver(dst, x, y, color.NRGBA{
					R: 255,
					G: 255,
					B: 255,
					A: clampByte(255.0 * float64(hits) * inv),
				})
			}
		}
	}
}

// vectorGlyphDist 返回点 (x,y) 到字符骨架中心的欧氏距离（坐标系以字框中心为原点，x∈[-hw,hw], y∈[-hh,hh]）。
func vectorGlyphDist(ch rune, x, y, hw, hh float64) float64 {
	const inf = 1e9
	switch ch {
	case '0':
		return math.Abs(sdRoundedBox(x, y, hw, hh, hw*0.92))
	case '1':
		// 居中竖干 + 左上短斜笔，简洁现代且在 18pt 缩小时辨识度极佳
		stemX := hw * 0.16
		dStem := distPointToSegment(x, y, stemX, -hh, stemX, hh)
		dHook := distPointToSegment(x, y, stemX, -hh, -hw*0.66, -hh*0.46)
		return math.Min(dStem, dHook)
	case '2':
		r := hw * 0.94
		cyTop := -hh + r
		// 上半弓弧（从左上方绕过顶部到右侧）
		dArc := inf
		if y <= cyTop+r*0.28 {
			if !(x < 0 && y > cyTop-r*0.18) {
				dArc = math.Abs(math.Hypot(x, y-cyTop) - r)
			}
		}
		dDiag := distPointToSegment(x, y, r*0.86, cyTop+r*0.42, -hw, hh)
		dBase := distPointToSegment(x, y, -hw, hh, hw, hh)
		return math.Min(dArc, math.Min(dDiag, dBase))
	case '3':
		rTop := hh * 0.48
		rBot := hh * 0.52
		cyTop := -hh + rTop
		cyBot := hh - rBot
		dTop := inf
		if x >= -rTop*0.58 || y <= cyTop {
			dTop = math.Abs(math.Hypot(x-hw*0.04, y-cyTop) - rTop)
		}
		dBot := inf
		if x >= -rBot*0.62 || y >= cyBot {
			dBot = math.Abs(math.Hypot(x-hw*0.02, y-cyBot) - rBot)
		}
		dMid := distPointToSegment(x, y, -hw*0.18, -hh*0.04, hw*0.18, -hh*0.04)
		return math.Min(dMid, math.Min(dTop, dBot))
	case '4':
		barY := hh * 0.28
		stemX := hw * 0.42
		dDiag := distPointToSegment(x, y, stemX*0.85, -hh, -hw, barY)
		dBar := distPointToSegment(x, y, -hw, barY, hw, barY)
		dStem := distPointToSegment(x, y, stemX, -hh, stemX, hh)
		return math.Min(dDiag, math.Min(dBar, dStem))
	case '5':
		// 顶横 + 左竖 + 顺滑过渡到饱满下圆弧
		rBot := hh * 0.56
		cyBot := hh - rBot
		midY := cyBot - rBot
		dTop := distPointToSegment(x, y, -hw*0.82, -hh, hw*0.86, -hh)
		dLeft := distPointToSegment(x, y, -hw*0.82, -hh, -hw*0.86, midY)
		dJoin := distPointToSegment(x, y, -hw*0.86, midY, hw*0.04, midY)
		dBot := inf
		if x >= -rBot*0.68 || y >= cyBot+rBot*0.12 {
			dBot = math.Abs(math.Hypot(x-hw*0.04, y-cyBot) - rBot)
		}
		return math.Min(math.Min(dTop, dLeft), math.Min(dBot, dJoin))
	case '6':
		rBot := hh * 0.52
		cyBot := hh - rBot
		dRing := math.Abs(math.Hypot(x, y-cyBot) - rBot)
		// 左上弧顺滑接到左下圆环
		dTopArc := distPointToSegment(x, y, hw*0.46, -hh, -hw*0.62, -hh*0.35)
		dSpine := distPointToSegment(x, y, -hw*0.62, -hh*0.35, -rBot, cyBot)
		return math.Min(dRing, math.Min(dTopArc, dSpine))
	case '7':
		dTop := distPointToSegment(x, y, -hw, -hh, hw, -hh)
		dDiag := distPointToSegment(x, y, hw, -hh, -hw*0.28, hh)
		return math.Min(dTop, dDiag)
	case '8':
		rTop := hh * 0.47
		rBot := hh * 0.53
		cyTop := -hh + rTop
		cyBot := hh - rBot
		dTop := math.Abs(math.Hypot(x, y-cyTop) - rTop)
		dBot := math.Abs(math.Hypot(x, y-cyBot) - rBot)
		return math.Min(dTop, dBot)
	case '9':
		rTop := hh * 0.52
		cyTop := -hh + rTop
		dRing := math.Abs(math.Hypot(x, y-cyTop) - rTop)
		dSpine := distPointToSegment(x, y, rTop, cyTop, hw*0.62, hh*0.35)
		dTail := distPointToSegment(x, y, hw*0.62, hh*0.35, -hw*0.46, hh)
		return math.Min(dRing, math.Min(dSpine, dTail))
	case '+':
		arm := math.Min(hw*0.95, hh*0.58)
		dH := distPointToSegment(x, y, -arm, 0, arm, 0)
		dV := distPointToSegment(x, y, 0, -arm, 0, arm)
		return math.Min(dH, dV)
	default:
		return inf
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
