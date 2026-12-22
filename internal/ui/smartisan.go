package ui

import (
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/store"
)

// 窗口级界面风格注册表：将当前窗口 *myui.Context 映射到是否启用锤子 OS 轻拟物风格。
// 借助最外层 myui.DynamicOn(m.IsSmartisan, ...) 切换时整树重建，子组件（含 DialogBase / Popover / Overlay 等顶层自由层）
// 均可无副作用、零 Untracked() 告警地实时感知所属窗口风格，且天然多窗口/并行测试安全。
var (
	uiStyleCtxMu  sync.RWMutex
	uiStyleCtxMap = map[*myui.Context]bool{}
)

func bindContextUIStyle(c *myui.Context, smartisan bool) {
	if c == nil {
		return
	}
	uiStyleCtxMu.Lock()
	uiStyleCtxMap[c] = smartisan
	uiStyleCtxMu.Unlock()
}

func unbindContextUIStyle(c *myui.Context) {
	if c == nil {
		return
	}
	uiStyleCtxMu.Lock()
	delete(uiStyleCtxMap, c)
	uiStyleCtxMu.Unlock()
}

// isSmartisanUI 返回当前渲染上下文所属窗口是否处于锤子 OS 轻拟物风格。
func isSmartisanUI() bool {
	c := myui.Current()
	if c == nil {
		return false
	}
	uiStyleCtxMu.RLock()
	v, ok := uiStyleCtxMap[c]
	uiStyleCtxMu.RUnlock()
	return ok && v
}

// 锤子 OS（Smartisan OS 轻拟物工业设计）自适应浅/深双色材质调色板。
// 严格精简去重并全部在包级一次性注册 s.LightDark（总配额远低于 MyGo 224 对上限），
// 浅色为暖象牙纸白压纹 + 纯白实体卡片，深色为纯正中性炭黑拉丝 + 阳极氧化倒角描边。
var (
	// 画布底板与竖向压纹
	smCanvas = s.LightDark(s.Hex("#F1F0EC"), s.Hex("#1A1B1D"))
	smStripe = s.LightDark(s.RGBA(116, 108, 94, 0.048), s.RGBA(0, 0, 0, 0.24))

	// 实体卡片与表面层次
	smCard         = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#25262A"))
	smCardElevated = s.LightDark(s.Hex("#F4F3EF"), s.Hex("#1E1F23"))
	smCardHover    = s.LightDark(s.Hex("#ECEBE5"), s.Hex("#2D2F34"))
	smCardSelected = s.LightDark(s.RGBA(59, 130, 246, 0.085), s.RGBA(92, 158, 255, 0.14))
	smBorder       = s.LightDark(s.RGBA(42, 38, 32, 0.11), s.RGBA(255, 255, 255, 0.09))
	smBorderSubtle = s.LightDark(s.RGBA(42, 38, 32, 0.075), s.RGBA(255, 255, 255, 0.065))
	smBorderStrong = s.LightDark(s.RGBA(59, 130, 246, 0.44), s.RGBA(92, 158, 255, 0.48))
	smCardShadow   = s.LightDark(s.RGBA(32, 28, 20, 0.075), s.RGBA(0, 0, 0, 0.38))
	smCardHi       = s.LightDark(s.RGBA(255, 255, 255, 0.95), s.RGBA(255, 255, 255, 0.065))

	// 顶栏与底栏物理面板渐变
	smChromeTopFrom = s.LightDark(s.Hex("#FBFBF9"), s.Hex("#27282D"))
	smChromeTopTo   = s.LightDark(s.Hex("#F2F1EC"), s.Hex("#1F2024"))
	smChromeBotTo   = s.LightDark(s.Hex("#EEEDE7"), s.Hex("#1B1C1F"))

	// 凹陷仪表槽 / 分段器底座 / 键槽轨道
	smWellBg    = s.LightDark(s.Hex("#EAE8E1"), s.Hex("#16171A"))
	smWellInset = s.LightDark(s.RGBA(32, 28, 20, 0.09), s.RGBA(0, 0, 0, 0.50))

	// 文本框与搜索输入框微凹输入槽
	smInputBg     = s.LightDark(s.Hex("#FAF9F5"), s.Hex("#17181C"))
	smInputBorder = s.LightDark(s.RGBA(42, 38, 32, 0.15), s.RGBA(255, 255, 255, 0.11))
	smInputInset  = s.LightDark(s.RGBA(32, 28, 20, 0.07), s.RGBA(0, 0, 0, 0.44))

	// 实体微凸物理键帽（上亮下暗线性渐变 + 倒角描边 + 顶部 1px 玻璃高光）
	smBtnFrom      = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#33353B"))
	smBtnTo        = s.LightDark(s.Hex("#F2F1EC"), s.Hex("#28292E"))
	smBtnHoverFrom = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#3B3D44"))
	smBtnHoverTo   = s.LightDark(s.Hex("#EAE8E0"), s.Hex("#2E3036"))
	smBtnHi        = s.LightDark(s.RGBA(255, 255, 255, 0.98), s.RGBA(255, 255, 255, 0.10))

	// 真实机械按下凹陷锁定态（三层内阴影：顶深压暗 + 内边暗环 + 底部玻璃反光）
	smPressBg       = s.LightDark(s.Hex("#E7E5DE"), s.Hex("#151619"))
	smPressHoverBg  = s.LightDark(s.Hex("#E2E0D8"), s.Hex("#181A1E"))
	smPressTopShd   = s.LightDark(s.RGBA(30, 26, 18, 0.16), s.RGBA(0, 0, 0, 0.68))
	smPressBotHi    = s.LightDark(s.RGBA(255, 255, 255, 0.78), s.RGBA(255, 255, 255, 0.06))

	// 锤子标志性工业蓝 / 翡翠绿 / 朱砂红立体主按键与语义色
	smAccent     = s.LightDark(s.Hex("#3B82F6"), s.Hex("#5C9EFF"))
	smAccentBot  = s.LightDark(s.Hex("#2563EB"), s.Hex("#2B6CD4"))
	smAccentSoft = s.LightDark(s.RGBA(59, 130, 246, 0.11), s.RGBA(92, 158, 255, 0.17))
	smSuccessTop = s.LightDark(s.Hex("#26BC70"), s.Hex("#2EC97A"))
	smSuccessBot = s.LightDark(s.Hex("#189655"), s.Hex("#1C9859"))
	smDangerTop  = s.LightDark(s.Hex("#E05050"), s.Hex("#EA6060"))
	smDangerBot  = s.LightDark(s.Hex("#B83030"), s.Hex("#BE3434"))

	// 锤子标志性 44x24 经典发光蓝灯拨动开关材质
	smSwTrackOff   = s.LightDark(s.Hex("#DEDCD4"), s.Hex("#131416"))
	smSwTrackOn    = s.LightDark(s.Hex("#E3E6ED"), s.Hex("#15171B"))
	smSwTrackInset = s.LightDark(s.RGBA(32, 28, 20, 0.16), s.RGBA(0, 0, 0, 0.72))
	smSwKnobFrom   = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#52545D"))
	smSwKnobTo     = s.LightDark(s.Hex("#EFEEEA"), s.Hex("#383A41"))
	smSwKnobHi     = s.LightDark(s.RGBA(255, 255, 255, 1.0), s.RGBA(255, 255, 255, 0.22))
	smSwKnobShd    = s.LightDark(s.RGBA(32, 28, 20, 0.26), s.RGBA(0, 0, 0, 0.62))
	smSwLedGlow    = s.LightDark(s.RGBA(59, 130, 246, 0.72), s.RGBA(92, 158, 255, 0.88))

	// 精工文本层次与标签/Toast 高光投影
	smText       = s.LightDark(s.Hex("#1E1D1B"), s.Hex("#F0F0EE"))
	smTextSec    = s.LightDark(s.Hex("#54524D"), s.Hex("#B8B9BE"))
	smTextMuted  = s.LightDark(s.Hex("#8A8780"), s.Hex("#7D7F86"))
	smTagHi      = s.LightDark(s.RGBA(255, 255, 255, 0.68), s.RGBA(255, 255, 255, 0.08))
	smToastShd   = s.LightDark(s.RGBA(32, 28, 20, 0.16), s.RGBA(0, 0, 0, 0.54))
)

// buildAppTheme 根据浅/深色与界面风格构建 MyGo 窗口级 Theme（影响原生滚动条、选区、焦点环与基础控件）。
func buildAppTheme(dark, smartisan bool) *myui.Theme {
	if !smartisan {
		return arcTheme(dark)
	}
	if dark {
		t := myui.DarkTheme()
		t.Background = s.Hex("#1A1B1D")
		t.Surface = s.Hex("#25262A")
		t.SurfaceHover = s.Hex("#2D2F34")
		t.SurfacePressed = s.Hex("#1E1F23")
		t.Border = s.RGBA(255, 255, 255, 0.09)
		t.Text = s.Hex("#F0F0EE")
		t.TextMuted = s.Hex("#7D7F86")
		t.Accent = s.Hex("#5C9EFF")
		t.AccentText = s.Hex("#FFFFFF")
		t.Inverse = s.Hex("#2B2D33")
		t.InverseText = s.Hex("#F2F3F6")
		t.TooltipDelay = 300 * time.Millisecond
		t.Radius = 8
		t.ScrollbarWidth = 4
		t.Scrollbar = s.RGBA(255, 255, 255, 0.18)
		t.ScrollbarStyle = myui.ScrollbarStyle{
			TrackWidth: 8,
			ThumbWidth: 3.5,
			Radius:     2,
			MinLength:  26,
			Thumb:      s.RGBA(255, 255, 255, 0.18),
			Hover:      s.RGBA(255, 255, 255, 0.36),
			Active:     s.RGBA(92, 158, 255, 0.60),
		}
		return t
	}
	t := myui.LightTheme()
	t.Background = s.Hex("#F1F0EC")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#ECEBE5")
	t.SurfacePressed = s.Hex("#F4F3EF")
	t.Border = s.RGBA(42, 38, 32, 0.11)
	t.Text = s.Hex("#1E1D1B")
	t.TextMuted = s.Hex("#8A8780")
	t.Accent = s.Hex("#3B82F6")
	t.AccentText = s.Hex("#FFFFFF")
	t.Inverse = s.Hex("#FFFFFF")
	t.InverseText = s.Hex("#1F2329")
	t.TooltipDelay = 300 * time.Millisecond
	t.Radius = 8
	t.ScrollbarWidth = 4
	t.Scrollbar = s.RGBA(42, 38, 32, 0.22)
	t.ScrollbarStyle = myui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 3.5,
		Radius:     2,
		MinLength:  26,
		Thumb:      s.RGBA(42, 38, 32, 0.22),
		Hover:      s.RGBA(42, 38, 32, 0.42),
		Active:     s.RGBA(59, 130, 246, 0.56),
	}
	return t
}

// ---------- 自适应语义颜色访问器（自动匹配当前窗口风格） ----------

func uiCanvasBg() s.Color {
	if isSmartisanUI() {
		return smCanvas
	}
	return colSidebarBg
}

func uiCardBg() s.Color {
	if isSmartisanUI() {
		return smCard
	}
	return colCardBg
}

func uiMetaBg() s.Color {
	if isSmartisanUI() {
		return smCardElevated
	}
	return colMetaCardBg
}

func uiSubtleBg() s.Color {
	if isSmartisanUI() {
		return smWellBg
	}
	return colSubtleBg
}

func uiBorderCol() s.Color {
	if isSmartisanUI() {
		return smBorder
	}
	return colBorder
}

func uiBorderSubtleCol() s.Color {
	if isSmartisanUI() {
		return smBorderSubtle
	}
	return colBorderSubtle
}

func uiTextPrimaryCol() s.Color {
	if isSmartisanUI() {
		return smText
	}
	return colTextPrimary
}

func uiTextSecondaryCol() s.Color {
	if isSmartisanUI() {
		return smTextSec
	}
	return colTextSecondary
}

func uiTextMutedCol() s.Color {
	if isSmartisanUI() {
		return smTextMuted
	}
	return colTextMuted
}

func uiRowSelectedBg() s.Color {
	if isSmartisanUI() {
		return smCardSelected
	}
	return colRowSelected
}

func uiRowHoverBg() s.Color {
	if isSmartisanUI() {
		return smCardHover
	}
	return colRowHover
}

func uiAccentCol() s.Color {
	if isSmartisanUI() {
		return smAccent
	}
	return colAccentBlue
}

func uiAccentSoftBg() s.Color {
	if isSmartisanUI() {
		return smAccentSoft
	}
	return colAccentSoft
}

// ---------- 锤子 OS 轻拟物核心材质样式原语 ----------

// smCanvasAttr 拟物风铺设暖象牙/炭黑竖向细压纹底板；简约风保持清爽纯色侧栏底。
func smCanvasAttr(smartisan bool) s.Attr {
	if !smartisan {
		return s.Background(colSidebarBg)
	}
	return s.Of(
		s.Background(smCanvas),
		myui.GradientFill(myui.Stripes{Color: smStripe, Width: 1, Gap: 2.5, Angle: 0}),
	)
}

// paneCardAttr 主工作区独立悬浮圆角大卡材质（拟物：纯白/炭黑实体卡 + 顶部玻璃内高光 + 双层外投影）。
func paneCardAttr(smartisan bool) s.Attr {
	if !smartisan {
		return stylePaneCard
	}
	return s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(smCard),
		s.Radius(11.5),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.BorderColor(smBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
			s.BoxShadow{X: 0, Y: 1.5, Blur: 4, Color: smCardShadow},
		),
	)
}

// smCardAttr 通用实体卡片材质（设置组卡片、阅读详情卡片、邮件头信息卡等）。
func smCardAttr(smartisan bool, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
		)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(smCard),
		s.BorderWidth(1),
		s.BorderColor(smBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
			s.BoxShadow{X: 0, Y: 1.5, Blur: 4, Color: smCardShadow},
		),
	)
}

// smChromeTopAttr 顶栏独立物理面板材质（微渐变 + 顶部 1px 玻璃高光 + 底部 1px 极细分割线）。
func smChromeTopAttr(smartisan bool) s.Attr {
	if !smartisan {
		return s.Of(
			s.Background(colMetaCardBg),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(colBorderSubtle),
		)
	}
	return s.Of(
		myui.GradientFill(myui.LinearGradient{From: smChromeTopFrom, To: smChromeTopTo, Angle: 180}),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(smBorder),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true}),
	)
}

// smChromeBottomAttr 底栏独立物理面板材质（微渐变 + 顶部 1px 分割线 + 顶部极细反光）。
func smChromeBottomAttr(smartisan bool) s.Attr {
	if !smartisan {
		return s.Of(
			s.Background(colMetaCardBg),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(colBorderSubtle),
		)
	}
	return s.Of(
		myui.GradientFill(myui.LinearGradient{From: smChromeTopTo, To: smChromeBotTo, Angle: 180}),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(smBorder),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true}),
	)
}

// smWellAttr 凹陷仪表槽 / 分段器轨道 / 工具按键槽材质（微凹底色 + 细边 + 顶部内阴影 + 底部微反光）。
func smWellAttr(smartisan bool, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(colSegTrack),
		)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(smWellBg),
		s.BorderWidth(1),
		s.BorderColor(smBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 2.5, Color: smWellInset, Inset: true},
			s.BoxShadow{X: 0, Y: -1, Blur: 0, Color: smPressBotHi, Inset: true},
		),
	)
}

// smInputAttr 单行文本框 / 搜索框微凹输入槽材质（顶部内阴影压凹 + 底部极细槽口反光 + 精工边框）。
func smInputAttr(smartisan bool, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(colMetaCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
		)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(smInputBg),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 2.2, Color: smInputInset, Inset: true},
			s.BoxShadow{X: 0, Y: -0.75, Blur: 0, Color: smPressBotHi, Inset: true},
		),
	)
}

// smTextAreaAttr 多行文本域微凹槽材质（用于签名编辑框、AI 自定义指令等表单多行文本框）。
func smTextAreaAttr(smartisan bool, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
		)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(smInputBg),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smInputInset, Inset: true},
			s.BoxShadow{X: 0, Y: -0.75, Blur: 0, Color: smPressBotHi, Inset: true},
		),
	)
}

// smButtonAttr 实体微凸物理键帽材质（上亮下暗线性渐变 + 1px 倒角边 + 顶部玻璃内高光 + 外投影 + 按压下沉）。
func smButtonAttr(smartisan bool, radius float32, hoverable bool) s.Attr {
	if !smartisan {
		base := s.Of(
			s.Radius(radius),
			s.Background(colSecBtnBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
		)
		if hoverable {
			return s.Of(
				base,
				s.Hover(
					s.Background(colSecBtnHover),
					s.BorderColor(colBorderStrong),
					s.Y(-0.5),
					s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}),
				),
				s.Pressed(s.Scale(0.95), s.Y(0.5)),
				myui.Animate(trTactile),
			)
		}
		return base
	}
	base := s.Of(
		s.Radius(radius),
		myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: smCardShadow},
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
		),
	)
	if hoverable {
		return s.Of(
			base,
			s.Hover(
				myui.GradientFill(myui.LinearGradient{From: smBtnHoverFrom, To: smBtnHoverTo, Angle: 180}),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: smCardShadow},
					s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
				),
			),
			s.Pressed(
				s.Background(smPressBg),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smPressTopShd, Inset: true},
					s.BoxShadow{X: 0, Y: -1, Blur: 0, Color: smPressBotHi, Inset: true},
				),
				s.Y(0.5),
			),
			myui.Animate(trTactile),
		)
	}
	return base
}

// smPrimaryButtonAttr 温润立体彩色主按键材质（默认工业蓝，支持成功绿 / 危险红）。
func smPrimaryButtonAttr(smartisan bool, tone string, radius float32, hoverable bool) s.Attr {
	if !smartisan {
		bg := colArcPrimaryBg
		hov := colArcPrimaryHover
		bdr := colArcPrimaryBorder
		switch tone {
		case "danger":
			bg = colAccentRed
			hov = colAccentRed
			bdr = colArcErrorBorder
		case "success":
			bg = colAccentGreen
			hov = colAccentGreen
			bdr = colArcSuccessBorder
		}
		st := s.Of(
			s.Radius(radius),
			s.Background(bg),
			s.BorderWidth(1),
			s.BorderColor(bdr),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
		)
		if hoverable {
			return s.Of(st, s.Hover(s.Background(hov), s.Y(-0.5)), s.Pressed(s.Scale(0.95), s.Y(0.5)), myui.Animate(trTactile))
		}
		return st
	}

	top, bot, glow := smAccent, smAccentBot, s.RGBA(59, 130, 246, 0.28)
	switch tone {
	case "danger":
		top, bot, glow = smDangerTop, smDangerBot, s.RGBA(220, 50, 50, 0.30)
	case "success":
		top, bot, glow = smSuccessTop, smSuccessBot, s.RGBA(34, 181, 103, 0.28)
	}
	st := s.Of(
		s.Radius(radius),
		myui.GradientFill(myui.LinearGradient{From: top, To: bot, Angle: 180}),
		s.BorderWidth(1),
		s.BorderColor(s.RGBA(0, 0, 0, 0.16)),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: glow},
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: s.RGBA(255, 255, 255, 0.32), Inset: true},
		),
	)
	if hoverable {
		return s.Of(
			st,
			s.Hover(s.Opacity(0.94), s.Y(-0.5)),
			s.Pressed(
				s.Y(0.5),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: s.RGBA(0, 0, 0, 0.28), Inset: true},
					s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: glow},
				),
			),
			myui.Animate(trTactile),
		)
	}
	return st
}

// smPressedAttr 真实机械按键按下凹陷锁定态（用于选中 Chip、激活工具键、展开下拉触发器等）。
func smPressedAttr(smartisan bool, radius float32, accentBorder s.Color, hoverable bool) s.Attr {
	if !smartisan {
		bdr := accentBorder
		if !bdr.IsSet() {
			bdr = colArcSelBorder
		}
		return s.Of(
			s.Radius(radius),
			s.Background(colAccentSoft),
			s.BorderWidth(1),
			s.BorderColor(bdr),
			s.Shadow(s.BoxShadow{}),
		)
	}
	bdr := accentBorder
	if !bdr.IsSet() {
		bdr = smBorderStrong
	}
	st := s.Of(
		s.Radius(radius),
		s.Background(smPressBg),
		s.BorderWidth(1),
		s.BorderColor(bdr),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 2, Blur: 4.5, Color: smPressTopShd, Inset: true},
			s.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Color: smWellInset, Inset: true},
			s.BoxShadow{X: 0, Y: -1, Blur: 0, Color: smPressBotHi, Inset: true},
		),
	)
	if hoverable {
		return s.Of(st, s.Hover(s.Background(smPressHoverBg)))
	}
	return st
}

// secondaryBtnAttr 返回自适应当前风格的次级按钮样式，可无痛替换静态 styleSecondaryBtn。
func secondaryBtnAttr() s.Attr {
	if !isSmartisanUI() {
		return styleSecondaryBtn
	}
	return s.Of(
		s.Cursor(s.CursorPointer),
		smButtonAttr(true, 7.5, true),
	)
}

// primaryBtnTextColor 返回主按钮在当前风格下的前景色（拟物彩键恒纯白，简约按浅/深反转）。
func primaryBtnTextColor(smartisan bool) s.Color {
	if smartisan {
		return s.Hex("#FFFFFF")
	}
	return colArcPrimaryFg
}

// smMiniTagAttr 精工金属/树脂浮雕铭牌标签（账号标签、附件标签、状态徽章、分组标签等）。
func smMiniTagAttr(smartisan bool, fg, bg s.Color, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(bg),
		)
	}
	bdr := smBorder
	if fg.IsSet() {
		bdr = fg.Alpha(0.28)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(bg),
		s.BorderWidth(0.75),
		s.BorderColor(bdr),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
			s.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Color: smCardShadow},
		),
	)
}

// smCounterBadgeAttr 侧边栏与列表计数徽标（拟物：精致微凸小铭牌 + 顶高光 + 等宽数字）。
func smCounterBadgeAttr(smartisan, emphasized bool) (s.Attr, s.Color) {
	if !smartisan {
		if emphasized {
			return s.Of(s.Radius(9), s.Background(colBadgeDarkBg)), colBadgeDarkFg
		}
		return s.Of(s.Radius(9), s.Background(colBadgeLightBg)), colBadgeLightFg
	}
	if emphasized {
		return s.Of(
			s.Radius(6),
			s.Background(smAccentSoft),
			s.BorderWidth(0.75),
			s.BorderColor(smBorderStrong),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smTagHi, Inset: true},
				s.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Color: smCardShadow},
			),
		), smAccent
	}
	return s.Of(
		s.Radius(6),
		s.Background(smCardElevated),
		s.BorderWidth(0.75),
		s.BorderColor(smBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
			s.BoxShadow{X: 0, Y: 0.5, Blur: 1, Color: smCardShadow},
		),
	), smTextSec
}

// smKeycapAttr 命令面板与快捷键实体机械键帽材质。
func smKeycapAttr(smartisan bool) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(6),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorderStrong),
		)
	}
	return s.Of(
		s.Radius(5.5),
		myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
			s.BoxShadow{X: 0, Y: 1.2, Blur: 1.5, Color: smCardShadow},
		),
	)
}

// smModalPanelAttr 模态弹窗实体浮雕容器材质（顶 1px 玻璃高光 + 深邃外投影）。
func smModalPanelAttr(smartisan bool, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(s.BoxShadow{X: 0, Y: 22, Blur: 58, Color: colModalShadow}),
		)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(smCard),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
			s.BoxShadow{X: 0, Y: 18, Blur: 48, Color: colModalShadow},
		),
	)
}

// smPopoverPanelAttr Popover 与右键菜单浮层容器材质。
func smPopoverPanelAttr(smartisan bool, radius float32) s.Attr {
	if !smartisan {
		return s.Of(
			s.Radius(radius),
			s.Background(colCardBg),
			s.BorderWidth(1),
			s.BorderColor(colBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 12, Blur: 32, Color: colPopShadow},
				s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow},
			),
		)
	}
	return s.Of(
		s.Radius(radius),
		s.Background(smCard),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smCardHi, Inset: true},
			s.BoxShadow{X: 0, Y: 12, Blur: 32, Color: colPopShadow},
			s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: smCardShadow},
		),
	)
}

// renderStatusLed 绘制锤子 OS 精密微光 LED 状态灯珠（静置零动画，保持 0% CPU）。
func renderStatusLed(col s.Color, size float32, glow bool) {
	if glow {
		myui.Box().Style(
			s.Width(size), s.Height(size), s.NoShrink(true),
			s.Radius(99), s.Background(col),
			s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 4.5, Spread: 0.4, Color: col.Alpha(0.75)}),
		)
		return
	}
	myui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(99), s.Background(col))
}

// renderSmartisanSwitch 1:1 复刻锤子 OS 标志性 44x24 经典发光蓝灯立体拨动开关：
// 深凹槽轨道 + 左侧发光蓝 LED 灯珠 + 金属/瓷釉渐变立体圆钮，使用 myui.Spring 零空转自动收敛滑移。
func renderSmartisanSwitch(checked *myui.Signal[bool], onChange func(bool), label ...string) {
	const (
		trackW  float32 = 44
		trackH  float32 = 24
		borderW float32 = 1
		knobD   float32 = 18
		ledD    float32 = 5.5
	)
	innerW := trackW - borderW*2
	innerH := trackH - borderW*2
	pad := (innerH - knobD) / 2
	travel := innerW - knobD - pad*2
	knobY := (innerH - knobD) / 2
	ledX := (innerW - knobD - pad - ledD) / 2
	ledY := (innerH - ledD) / 2

	pos := myui.Spring(func() float32 {
		if checked.Get() {
			return 1
		}
		return 0
	})

	ledOnShadow := []s.BoxShadow{{X: 0, Y: 0, Blur: 5.5, Spread: 0.7, Color: smSwLedGlow}}
	ledOffShadow := []s.BoxShadow{}

	el := myui.Box().Style(
		s.Width(trackW),
		s.Height(trackH),
		s.NoShrink(true),
		s.Radius(99),
		s.BorderWidth(borderW),
		s.BorderColor(smInputBorder),
		s.Background(func() s.Color {
			if checked.Get() {
				return smSwTrackOn
			}
			return smSwTrackOff
		}),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smSwTrackInset, Inset: true},
			s.BoxShadow{X: 0, Y: -1, Blur: 1, Color: smPressBotHi, Inset: true},
		),
		s.Cursor(s.CursorPointer),
	)
	if len(label) > 0 && label[0] != "" {
		el.Label(label[0])
	}
	el.OnClick(func() {
		if onChange != nil {
			onChange(!checked.Peek())
		}
	}).Children(func() {
		// 左侧精密发光蓝 LED 指示灯珠
		myui.Box().Style(
			s.Position(s.Absolute),
			s.Left(ledX),
			s.Top(ledY),
			s.Width(ledD),
			s.Height(ledD),
			s.Radius(99),
			s.Background(func() s.Color {
				if checked.Get() {
					return smAccent
				}
				return smBorder
			}),
			s.Shadow(func() []s.BoxShadow {
				if checked.Get() {
					return ledOnShadow
				}
				return ledOffShadow
			}),
			myui.LiveOpacity(func() float32 {
				if !checked.Get() {
					return 0.55
				}
				v := pos.Get()
				if v < 0 {
					v = 0
				} else if v > 1 {
					v = 1
				}
				return 0.25 + 0.75*v
			}),
		)

		// 立体渐变圆钮（上亮下暗渐变 + 顶边反光 + 柔和下投影），LivePose 零重排平滑滑动
		myui.Box().Style(
			s.Position(s.Absolute),
			s.Left(pad),
			s.Top(knobY),
			s.Width(knobD),
			s.Height(knobD),
			s.Radius(99),
			myui.GradientFill(myui.LinearGradient{
				From:  smSwKnobFrom,
				To:    smSwKnobTo,
				Angle: 180,
			}),
			s.BorderWidth(0.75),
			s.BorderColor(smInputBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smSwKnobHi, Inset: true},
				s.BoxShadow{X: 0, Y: 1.5, Blur: 3, Color: smSwKnobShd},
			),
			myui.LivePose(func() s.Transform {
				v := pos.Get()
				if v < 0 {
					v = 0
				} else if v > 1 {
					v = 1
				}
				return s.Transform{X: v * travel}
			}),
		)
	})
}

// classifySmartisanToastTone 根据提示文案自动推导语义色调，用于拟物 Toast 发光 LED 灯珠。
func classifySmartisanToastTone(title string) s.Color {
	for _, kw := range []string{"失败", "错误", "异常", "无法", "超时"} {
		if strings.Contains(title, kw) {
			return colAccentRed
		}
	}
	for _, kw := range []string{"不支持", "未完成", "已取消", "请先", "请确认", "跳过"} {
		if strings.Contains(title, kw) {
			return colAccentAmber
		}
	}
	for _, kw := range []string{"成功", "完成", "已同步", "已开启", "已复制", "已添加", "已更新", "已切换", "已保存", "已发送", "已归档", "已删除", "已清空", "已清理", "已聚合", "已标", "已还原"} {
		if strings.Contains(title, kw) {
			return colAccentGreen
		}
	}
	return smAccent
}

// renderSmartisanToastItem 渲染锤子 OS 精工浮雕铭牌 Toast（暖象牙/炭黑渐变 + 顶部 1px 玻璃高光 + 发光 LED 灯珠 + 实体小按钮）。
func renderSmartisanToastItem(t myui.ToastParts) {
	ledCol := classifySmartisanToastTone(t.Title)
	t.Root.Style(
		s.Padding(8.5, 13),
		s.Radius(10),
		myui.GradientFill(myui.LinearGradient{From: smBtnFrom, To: smBtnTo, Angle: 180}),
		s.BorderWidth(1),
		s.BorderColor(smInputBorder),
		s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 0, Color: smBtnHi, Inset: true},
			s.BoxShadow{X: 0, Y: 8, Blur: 22, Color: smToastShd},
			s.BoxShadow{X: 0, Y: 1.5, Blur: 4, Color: smCardShadow},
		),
		s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.96)),
		myui.Animate(trPopup),
	)
	myui.Row().Style(s.Align(s.Center), s.Gap(9)).Children(func() {
		renderStatusLed(ledCol, 6.5, true)
		myui.Text(t.Title).Style(
			s.FontSize(12.5),
			s.FontWeight(s.Medium),
			s.TextColor(smText),
			s.NoWrap(true),
		)
		if t.Action != "" {
			t.ActionButton().Style(
				s.Padding(3, 9),
				s.Cursor(s.CursorPointer),
				smButtonAttr(true, 6, true),
			).Children(func() {
				myui.Text(t.Action).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(smAccent), s.NoWrap(true))
			})
		}
	})
}

// ---------- 设置页「界面风格」可视化双卡片微缩预览选择器 ----------

// renderPlumeUIStylePicker 在「设置 → 通用与外观」中渲染 Plume 专属双风格微缩预览双卡片选择器：
// 左卡实时渲染锤子 OS 轻拟物三栏邮箱视窗，右卡实时渲染经典简约三栏邮箱视窗，均自动联动浅/深色主题。
func renderPlumeUIStylePicker(m *MailModel) {
	smartisan := isSmartisanUI()
	cur := store.NormalizeUIStyle(m.uiStyle.Peek())

	myui.Column().Style(s.Width(s.Fill), s.Padding(13, 0), s.Gap(10)).Children(func() {
		myui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			myui.Column().Style(s.Gap(2)).Children(func() {
				myui.Text("界面风格").Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(uiTextPrimaryCol()))
				myui.Text("切换锤子 OS 轻拟物工业质感或经典简约现代风格").Style(s.FontSize(12), s.TextColor(uiTextMutedCol()))
			})
		})

		myui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			renderPlumeStyleCard(
				smartisan,
				store.UIStyleSmartisan,
				"拟物",
				"锤子 OS 轻拟物",
				cur == store.UIStyleSmartisan,
				func() {
					myui.DynamicOn(m.darkMode.Get, func(dark bool) {
						renderPlumeStylePreviewSmartisan(dark)
					})
				},
				func() { m.SetUIStyle(store.UIStyleSmartisan) },
			)
			renderPlumeStyleCard(
				smartisan,
				store.UIStyleClassic,
				"简约",
				"经典现代扁平",
				cur == store.UIStyleClassic,
				func() {
					myui.DynamicOn(m.darkMode.Get, func(dark bool) {
						renderPlumeStylePreviewClassic(dark)
					})
				},
				func() { m.SetUIStyle(store.UIStyleClassic) },
			)
		})
	})
}

func renderPlumeStyleCard(
	curSmartisan bool,
	styleVal, title, subtitle string,
	selected bool,
	renderPreview func(),
	onSelect func(),
) {
	var cardSt s.Attr
	if curSmartisan {
		if selected {
			cardSt = s.Of(
				smPressedAttr(true, 11, smAccent, true),
				s.BorderWidth(1.5),
				s.BorderColor(smAccent),
				s.Shadow(s.BoxShadow{X: 0, Y: 1.5, Blur: 7, Color: smAccentSoft}),
			)
		} else {
			cardSt = smButtonAttr(true, 11, true)
		}
	} else {
		if selected {
			cardSt = s.Of(
				s.Radius(11),
				s.Background(colAccentSoft),
				s.BorderWidth(1.5),
				s.BorderColor(colArcSelBorder),
			)
		} else {
			cardSt = s.Of(
				s.Radius(11),
				s.Background(colCardBg),
				s.BorderWidth(1),
				s.BorderColor(colBorder),
				s.Hover(s.Background(colRowHover), s.BorderColor(colBorderStrong)),
				myui.Animate(trTactile),
			)
		}
	}

	myui.Column().Label("界面风格："+title).Style(
		s.Grow(1),
		s.MinWidth(0),
		s.Padding(8),
		s.Gap(8),
		s.Cursor(s.CursorPointer),
		cardSt,
	).OnClick(func() {
		if !selected && onSelect != nil {
			onSelect()
		}
	}).Children(func() {
		renderPreview()

		myui.Row().Style(s.Width(s.Fill), s.Padding(0, 3), s.Align(s.Center), s.Gap(6)).Children(func() {
			titleCol := uiTextPrimaryCol()
			if selected && curSmartisan {
				titleCol = smAccent
			}
			myui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(titleCol), s.NoWrap(true))
			myui.Text(subtitle).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(uiTextMutedCol()), s.SingleLine(true))

			if selected {
				accentBg := colArcControlOn
				checkFg := colArcControlGlyph
				if curSmartisan {
					accentBg = smAccent
					checkFg = s.Hex("#FFFFFF")
				}
				badgeSt := s.Of(
					s.Width(17), s.Height(17), s.NoShrink(true), s.Radius(99), centerBoth,
					s.Background(accentBg),
				)
				if curSmartisan {
					badgeSt = s.Of(badgeSt, s.Shadow(
						s.BoxShadow{X: 0, Y: 0.8, Blur: 0, Color: s.RGBA(255, 255, 255, 0.35), Inset: true},
						s.BoxShadow{X: 0, Y: 1, Blur: 4, Color: smSwLedGlow},
					))
				}
				myui.Box().Style(badgeSt).Children(func() {
					myui.Icon(icoCheck).Style(s.Width(10), s.Height(10), s.TextColor(checkFg))
				})
			} else {
				myui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Radius(99), s.BorderWidth(1.2), s.BorderColor(uiBorderCol()))
			}
		})
	})
}

// renderPlumeStylePreviewSmartisan 绘制 Plume 锤子 OS 轻拟物三栏微缩预览窗（实时匹配浅/深色）。
func renderPlumeStylePreviewSmartisan(dark bool) {
	canvas := s.Hex("#F1F0EC")
	stripe := s.RGBA(116, 108, 94, 0.055)
	card := s.Hex("#FFFFFF")
	chromeTop := s.Hex("#FBFBF9")
	chromeBot := s.Hex("#F2F1EC")
	well := s.Hex("#EAE8E1")
	inputBg := s.Hex("#FAF9F5")
	border := s.RGBA(42, 38, 32, 0.12)
	accent := s.Hex("#3B82F6")
	accentBot := s.Hex("#2563EB")
	accentSoft := s.RGBA(59, 130, 246, 0.11)
	skelStrong := s.RGBA(30, 29, 27, 0.72)
	skelMuted := s.RGBA(30, 29, 27, 0.20)
	hi := s.RGBA(255, 255, 255, 0.92)
	shd := s.RGBA(32, 28, 20, 0.08)
	inset := s.RGBA(32, 28, 20, 0.10)
	if dark {
		canvas = s.Hex("#1A1B1D")
		stripe = s.RGBA(0, 0, 0, 0.28)
		card = s.Hex("#25262A")
		chromeTop = s.Hex("#292B30")
		chromeBot = s.Hex("#1F2024")
		well = s.Hex("#16171A")
		inputBg = s.Hex("#17181C")
		border = s.RGBA(255, 255, 255, 0.10)
		accent = s.Hex("#5C9EFF")
		accentBot = s.Hex("#2B6CD4")
		accentSoft = s.RGBA(92, 158, 255, 0.16)
		skelStrong = s.RGBA(240, 240, 238, 0.78)
		skelMuted = s.RGBA(240, 240, 238, 0.22)
		hi = s.RGBA(255, 255, 255, 0.07)
		shd = s.RGBA(0, 0, 0, 0.36)
		inset = s.RGBA(0, 0, 0, 0.48)
	}

	myui.Row().Style(
		s.Width(s.Fill), s.Height(118), s.Radius(8), s.Overflow(s.Clip),
		s.Padding(5), s.Gap(4),
		s.Background(canvas), s.BorderWidth(1), s.BorderColor(border),
		myui.GradientFill(myui.Stripes{Color: stripe, Width: 1, Gap: 2.5, Angle: 0}),
	).Children(func() {
		// 1. 左侧压纹导航栏（红绿灯 + 工业蓝立体写信键 + 实体导航卡）
		myui.Column().Style(s.Width(54), s.Height(s.Fill), s.NoShrink(true), s.Gap(4), s.Padding(2, 2)).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Row().Style(s.Gap(2)).Children(func() {
					myui.Box().Style(s.Width(4), s.Height(4), s.Radius(99), s.Background(s.Hex("#FF5F57")))
					myui.Box().Style(s.Width(4), s.Height(4), s.Radius(99), s.Background(s.Hex("#FEBC2E")))
					myui.Box().Style(s.Width(4), s.Height(4), s.Radius(99), s.Background(s.Hex("#28C840")))
				})
				myui.Box().Style(
					s.Width(22), s.Height(9), s.Radius(3),
					myui.GradientFill(myui.LinearGradient{From: accent, To: accentBot, Angle: 180}),
					s.Shadow(s.BoxShadow{X: 0, Y: 0.6, Blur: 0, Color: s.RGBA(255, 255, 255, 0.32), Inset: true}),
				)
			})
			// 选中态实体导航键帽
			myui.Row().Style(
				s.Width(s.Fill), s.Height(12), s.Radius(3.5), s.Padding(0, 4), s.Align(s.Center), s.Justify(s.SpaceBetween),
				myui.GradientFill(myui.LinearGradient{From: chromeTop, To: chromeBot, Angle: 180}),
				s.BorderWidth(0.6), s.BorderColor(border),
				s.Shadow(s.BoxShadow{X: 0, Y: 0.8, Blur: 2, Color: shd}),
			).Children(func() {
				myui.Box().Style(s.Width(22), s.Height(3), s.Radius(99), s.Background(skelStrong))
				myui.Box().Style(s.Width(8), s.Height(5.5), s.Radius(2), s.Background(accentSoft))
			})
			for i := 0; i < 3; i++ {
				myui.Row().Style(s.Width(s.Fill), s.Height(9), s.Padding(0, 4), s.Align(s.Center)).Children(func() {
					myui.Box().Style(s.Width(26-float32(i*4)), s.Height(2.5), s.Radius(99), s.Background(skelMuted))
				})
			}
			myui.Spacer()
			// 底部迷你蓝灯拨动开关点缀
			myui.Box().Style(
				s.Width(20), s.Height(10.5), s.Radius(99),
				s.Background(well), s.BorderWidth(0.6), s.BorderColor(border),
				s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: inset, Inset: true}),
			).Children(func() {
				myui.Box().Style(s.Position(s.Absolute), s.Left(3.5), s.Top(3.3), s.Width(2.8), s.Height(2.8), s.Radius(99), s.Background(accent))
				myui.Box().Style(s.Position(s.Absolute), s.Right(1.2), s.Top(1.2), s.Width(7), s.Height(7), s.Radius(99), s.Background(card), s.BorderWidth(0.5), s.BorderColor(border))
			})
		})

		// 2. 中栏实体邮件列表卡（微凹搜索槽 + 物理分段器 + 蓝条选中邮件行）
		myui.Column().Style(
			s.Width(76), s.Height(s.Fill), s.NoShrink(true), s.Radius(5.5), s.Overflow(s.Clip),
			s.Background(card), s.BorderWidth(0.75), s.BorderColor(border),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 0.8, Blur: 0, Color: hi, Inset: true},
				s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: shd},
			),
		).Children(func() {
			// 渐变顶栏
			myui.Row().Style(
				s.Width(s.Fill), s.Height(14), s.Padding(0, 5), s.Align(s.Center), s.Justify(s.SpaceBetween),
				myui.GradientFill(myui.LinearGradient{From: chromeTop, To: chromeBot, Angle: 180}),
				s.BorderWidth(0, 0, 0.6, 0), s.BorderColor(border),
			).Children(func() {
				myui.Box().Style(s.Width(22), s.Height(3.2), s.Radius(99), s.Background(skelStrong))
				myui.Box().Style(s.Width(14), s.Height(7), s.Radius(2.5), s.Background(well), s.BorderWidth(0.5), s.BorderColor(border))
			})
			myui.Column().Style(s.Grow(1), s.Padding(4), s.Gap(3.5)).Children(func() {
				// 微凹搜索槽
				myui.Box().Style(
					s.Width(s.Fill), s.Height(10), s.Radius(3),
					s.Background(inputBg), s.BorderWidth(0.6), s.BorderColor(border),
					s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 1.8, Color: inset, Inset: true}),
				)
				// 微凹分段器 + 实体滑块
				myui.Row().Style(
					s.Width(s.Fill), s.Height(10), s.Padding(1.2), s.Radius(3), s.Gap(1.5),
					s.Background(well), s.BorderWidth(0.5), s.BorderColor(border),
				).Children(func() {
					myui.Box().Style(s.Grow(1), s.Height(s.Fill), s.Radius(2), s.Background(card), s.BorderWidth(0.5), s.BorderColor(border))
					myui.Box().Style(s.Grow(1), s.Height(s.Fill))
					myui.Box().Style(s.Grow(1), s.Height(s.Fill))
				})
				// 选中邮件行（左蓝指示竖条 + 柔蓝底）
				myui.Row().Style(
					s.Width(s.Fill), s.Height(22), s.Radius(3.5), s.Padding(3, 4), s.Gap(3.5), s.Align(s.Center),
					s.Background(accentSoft), s.BorderWidth(0.6), s.BorderColor(accent.Alpha(0.45)),
				).Children(func() {
					myui.Box().Style(s.Width(2), s.Height(14), s.Radius(99), s.Background(accent))
					myui.Column().Style(s.Grow(1), s.Gap(2.5)).Children(func() {
						myui.Box().Style(s.Width(32), s.Height(2.8), s.Radius(99), s.Background(skelStrong))
						myui.Box().Style(s.Width(44), s.Height(2.2), s.Radius(99), s.Background(skelMuted))
					})
				})
				// 普通邮件行
				myui.Column().Style(s.Width(s.Fill), s.Padding(2, 4), s.Gap(2.5)).Children(func() {
					myui.Box().Style(s.Width(28), s.Height(2.8), s.Radius(99), s.Background(skelStrong.Alpha(0.65)))
					myui.Box().Style(s.Width(48), s.Height(2.2), s.Radius(99), s.Background(skelMuted))
				})
			})
		})

		// 3. 右栏实体阅读卡（金属渐变工具栏 + 实体正文卡 + 铭牌标签）
		myui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Radius(5.5), s.Overflow(s.Clip),
			s.Background(card), s.BorderWidth(0.75), s.BorderColor(border),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 0.8, Blur: 0, Color: hi, Inset: true},
				s.BoxShadow{X: 0, Y: 1.5, Blur: 3.5, Color: shd},
			),
		).Children(func() {
			myui.Row().Style(
				s.Width(s.Fill), s.Height(14), s.Padding(0, 5), s.Align(s.Center), s.Justify(s.SpaceBetween),
				myui.GradientFill(myui.LinearGradient{From: chromeTop, To: chromeBot, Angle: 180}),
				s.BorderWidth(0, 0, 0.6, 0), s.BorderColor(border),
			).Children(func() {
				myui.Row().Style(s.Height(8), s.Padding(1), s.Radius(2.5), s.Background(well), s.BorderWidth(0.5), s.BorderColor(border), s.Gap(1.5)).Children(func() {
					myui.Box().Style(s.Width(7), s.Height(s.Fill), s.Radius(1.5), s.Background(card))
					myui.Box().Style(s.Width(7), s.Height(s.Fill), s.Radius(1.5), s.Background(card))
					myui.Box().Style(s.Width(7), s.Height(s.Fill), s.Radius(1.5), s.Background(card))
				})
				myui.Box().Style(s.Width(8), s.Height(8), s.Radius(2.5), s.Background(card), s.BorderWidth(0.5), s.BorderColor(border))
			})
			myui.Column().Style(s.Grow(1), s.Padding(6), s.Gap(4.5)).Children(func() {
				myui.Box().Style(s.Width(68), s.Height(4), s.Radius(99), s.Background(skelStrong))
				// 微凹收件人铭牌卡
				myui.Row().Style(
					s.Width(s.Fill), s.Height(16), s.Radius(3.5), s.Padding(0, 5), s.Align(s.Center), s.Gap(4),
					s.Background(inputBg), s.BorderWidth(0.6), s.BorderColor(border),
				).Children(func() {
					myui.Box().Style(s.Width(8), s.Height(8), s.Radius(99), s.Background(accentSoft), s.BorderWidth(0.6), s.BorderColor(accent.Alpha(0.5)))
					myui.Box().Style(s.Width(34), s.Height(2.6), s.Radius(99), s.Background(skelStrong.Alpha(0.6)))
					myui.Spacer()
					myui.Box().Style(s.Width(14), s.Height(6), s.Radius(2), s.Background(accentSoft), s.BorderWidth(0.5), s.BorderColor(accent.Alpha(0.45)))
				})
				myui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					myui.Box().Style(s.Width(s.Fill), s.Height(2.6), s.Radius(99), s.Background(skelMuted))
					myui.Box().Style(s.Width(s.Percent(86)), s.Height(2.6), s.Radius(99), s.Background(skelMuted))
					myui.Box().Style(s.Width(s.Percent(68)), s.Height(2.6), s.Radius(99), s.Background(skelMuted))
				})
			})
		})
	})
}

// renderPlumeStylePreviewClassic 绘制 Plume 原版经典简约三栏微缩预览窗（实时匹配浅/深色）。
func renderPlumeStylePreviewClassic(dark bool) {
	canvas := s.Hex("#F4F4F5")
	card := s.Hex("#FFFFFF")
	subtle := s.Hex("#F1F2F4")
	border := s.Hex("#E5E7EB")
	primary := s.Hex("#171717")
	skelStrong := s.RGBA(23, 23, 23, 0.72)
	skelMuted := s.RGBA(23, 23, 23, 0.18)
	rowSel := s.Hex("#F2F3F7")
	if dark {
		canvas = s.Hex("#121316")
		card = s.Hex("#1A1B1E")
		subtle = s.Hex("#23252A")
		border = s.Hex("#2A2C32")
		primary = s.Hex("#F4F4F6")
		skelStrong = s.RGBA(243, 244, 246, 0.78)
		skelMuted = s.RGBA(243, 244, 246, 0.20)
		rowSel = s.Hex("#262932")
	}

	myui.Row().Style(
		s.Width(s.Fill), s.Height(118), s.Radius(8), s.Overflow(s.Clip),
		s.Padding(5), s.Gap(4),
		s.Background(canvas), s.BorderWidth(1), s.BorderColor(border),
	).Children(func() {
		// 1. 左侧冷灰简约栏（红绿灯 + 黑白单色胶囊）
		myui.Column().Style(s.Width(54), s.Height(s.Fill), s.NoShrink(true), s.Gap(4), s.Padding(2, 2)).Children(func() {
			myui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Row().Style(s.Gap(2)).Children(func() {
					myui.Box().Style(s.Width(4), s.Height(4), s.Radius(99), s.Background(s.Hex("#FF5F57")))
					myui.Box().Style(s.Width(4), s.Height(4), s.Radius(99), s.Background(s.Hex("#FEBC2E")))
					myui.Box().Style(s.Width(4), s.Height(4), s.Radius(99), s.Background(s.Hex("#28C840")))
				})
				myui.Box().Style(s.Width(22), s.Height(9), s.Radius(99), s.Background(primary))
			})
			myui.Row().Style(
				s.Width(s.Fill), s.Height(12), s.Radius(4), s.Padding(0, 4), s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.Background(card), s.BorderWidth(0.6), s.BorderColor(border),
			).Children(func() {
				myui.Box().Style(s.Width(22), s.Height(3), s.Radius(99), s.Background(skelStrong))
				myui.Box().Style(s.Width(8), s.Height(5.5), s.Radius(99), s.Background(subtle))
			})
			for i := 0; i < 3; i++ {
				myui.Row().Style(s.Width(s.Fill), s.Height(9), s.Padding(0, 4), s.Align(s.Center)).Children(func() {
					myui.Box().Style(s.Width(26-float32(i*4)), s.Height(2.5), s.Radius(99), s.Background(skelMuted))
				})
			}
			myui.Spacer()
			myui.Box().Style(s.Width(18), s.Height(9.5), s.Radius(99), s.Background(primary), s.Padding(1.5), s.Align(s.End), s.Justify(s.Center)).Children(func() {
				myui.Box().Style(s.Width(6.5), s.Height(6.5), s.Radius(99), s.Background(card))
			})
		})

		// 2. 中栏扁平卡片
		myui.Column().Style(
			s.Width(76), s.Height(s.Fill), s.NoShrink(true), s.Radius(6), s.Overflow(s.Clip),
			s.Background(card), s.BorderWidth(0.75), s.BorderColor(border),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Height(14), s.Padding(0, 5), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				myui.Box().Style(s.Width(22), s.Height(3.2), s.Radius(99), s.Background(skelStrong))
				myui.Box().Style(s.Width(14), s.Height(7), s.Radius(99), s.Background(subtle))
			})
			myui.Column().Style(s.Grow(1), s.Padding(4), s.Gap(3.5)).Children(func() {
				myui.Box().Style(s.Width(s.Fill), s.Height(10), s.Radius(3.5), s.Background(subtle))
				myui.Row().Style(s.Width(s.Fill), s.Height(10), s.Padding(1.2), s.Radius(3.5), s.Background(subtle), s.Gap(1.5)).Children(func() {
					myui.Box().Style(s.Grow(1), s.Height(s.Fill), s.Radius(2.5), s.Background(card))
					myui.Box().Style(s.Grow(1), s.Height(s.Fill))
					myui.Box().Style(s.Grow(1), s.Height(s.Fill))
				})
				myui.Column().Style(s.Width(s.Fill), s.Height(22), s.Radius(4), s.Padding(4, 5), s.Justify(s.Center), s.Gap(2.5), s.Background(rowSel)).Children(func() {
					myui.Box().Style(s.Width(32), s.Height(2.8), s.Radius(99), s.Background(skelStrong))
					myui.Box().Style(s.Width(44), s.Height(2.2), s.Radius(99), s.Background(skelMuted))
				})
				myui.Column().Style(s.Width(s.Fill), s.Padding(2, 5), s.Gap(2.5)).Children(func() {
					myui.Box().Style(s.Width(28), s.Height(2.8), s.Radius(99), s.Background(skelStrong.Alpha(0.65)))
					myui.Box().Style(s.Width(48), s.Height(2.2), s.Radius(99), s.Background(skelMuted))
				})
			})
		})

		// 3. 右栏扁平阅读卡
		myui.Column().Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Radius(6), s.Overflow(s.Clip),
			s.Background(card), s.BorderWidth(0.75), s.BorderColor(border),
		).Children(func() {
			myui.Row().Style(s.Width(s.Fill), s.Height(14), s.Padding(0, 5), s.Align(s.Center), s.Justify(s.SpaceBetween), s.BorderWidth(0, 0, 0.6, 0), s.BorderColor(border)).Children(func() {
				myui.Box().Style(s.Width(28), s.Height(7.5), s.Radius(99), s.Background(subtle))
				myui.Box().Style(s.Width(8), s.Height(8), s.Radius(99), s.Background(subtle))
			})
			myui.Column().Style(s.Grow(1), s.Padding(6), s.Gap(4.5)).Children(func() {
				myui.Box().Style(s.Width(68), s.Height(4), s.Radius(99), s.Background(skelStrong))
				myui.Row().Style(s.Width(s.Fill), s.Height(16), s.Radius(4), s.Padding(0, 5), s.Align(s.Center), s.Gap(4), s.Background(subtle)).Children(func() {
					myui.Box().Style(s.Width(8), s.Height(8), s.Radius(99), s.Background(border))
					myui.Box().Style(s.Width(34), s.Height(2.6), s.Radius(99), s.Background(skelStrong.Alpha(0.6)))
				})
				myui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
					myui.Box().Style(s.Width(s.Fill), s.Height(2.6), s.Radius(99), s.Background(skelMuted))
					myui.Box().Style(s.Width(s.Percent(86)), s.Height(2.6), s.Radius(99), s.Background(skelMuted))
					myui.Box().Style(s.Width(s.Percent(68)), s.Height(2.6), s.Radius(99), s.Background(skelMuted))
				})
			})
		})
	})
}
