package ui

import (
	"hash/fnv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

// Arc UI 浅/深色自适应语义调色板（包级一次性注册 s.LightDark，零视图树重建毫秒级换肤）
var (
	colSidebarBg    = s.LightDark(s.Hex("#F4F4F5"), s.Hex("#121316"))
	colMainBg       = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1A1B1E"))
	colCardBg       = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#202226"))
	colSubtleBg     = s.LightDark(s.Hex("#F4F4F5"), s.Hex("#25272C"))
	colMetaCardBg   = s.LightDark(s.Hex("#FAFAFA"), s.Hex("#1F2024"))
	colRowSelected  = s.LightDark(s.Hex("#F2F3F7"), s.Hex("#262932"))
	colRowHover     = s.LightDark(s.Hex("#F7F7F9"), s.Hex("#212329"))
	colNavSelected  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#26282E"))
	colNavHover     = s.LightDark(s.Hex("#EAEAEF"), s.Hex("#1E2025"))
	colSegTrack     = s.LightDark(s.Hex("#F1F2F4"), s.Hex("#23252A"))
	colSegThumb     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#32353D"))
	colBannerBg     = s.LightDark(s.Hex("#F8F9FB"), s.Hex("#212329"))
	colAIBannerBg   = s.LightDark(s.Hex("#F9F9FB"), s.Hex("#1E2025"))
	colAIBannerEdge = s.LightDark(s.Hex("#E7E8EC"), s.Hex("#2E313A"))
	colSuccessSoft  = s.LightDark(s.Hex("#ECFDF5"), s.Hex("#132A1F"))
	colDangerSoft   = s.LightDark(s.Hex("#FEF2F2"), s.Hex("#2E171A"))
	// Arc UI 单色主调选中微透底色（告别蓝色选中底色，严格对齐 uiarc.dev foundation --accent-subtle）
	colAccentSoft   = s.LightDark(s.RGBA(23, 23, 23, 0.07), s.RGBA(255, 255, 255, 0.10))
	colArcSelBorder = s.LightDark(s.Hex("#262626"), s.Hex("#D4D6DC"))
	colArcSelFg     = s.LightDark(s.Hex("#171717"), s.Hex("#F5F6F8"))

	// Arc UI Switch / Checkbox / Radio 单色控件令牌（严格对齐 uiarc.dev/r/switch.json）
	colArcControlOn      = s.LightDark(s.Hex("#1F1F1F"), s.Hex("#F2F2F4"))
	colArcControlGlyph   = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#141517"))
	colArcSwitchTrackOff = s.LightDark(s.Hex("#DCDDE2"), s.Hex("#32353D"))
	colArcSwitchTrackHov = s.LightDark(s.Hex("#CECFD6"), s.Hex("#3D404A"))
	colArcSwitchThumbOff = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#F2F2F4"))
	colArcSwitchThumbOn  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#141517"))

	colBorder       = s.LightDark(s.Hex("#EAEAEA"), s.Hex("#2A2C32"))
	colBorderSubtle = s.LightDark(s.Hex("#F0F0F2"), s.Hex("#24262B"))
	colBorderStrong = s.LightDark(s.Hex("#E0E1E5"), s.Hex("#363942"))
	colSelBorder    = s.LightDark(s.Hex("#E2E4EC"), s.Hex("#3A3F4E"))

	// 主工作区悬浮圆角卡片细边框与极轻阴影
	colPaneCardBorder = s.LightDark(s.RGBA(15, 23, 42, 0.08), s.RGBA(255, 255, 255, 0.07))
	colPaneCardShadow = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(0, 0, 0, 0.30))

	colTextPrimary   = s.LightDark(s.Hex("#171717"), s.Hex("#F3F4F6"))
	colTextSecondary = s.LightDark(s.Hex("#595959"), s.Hex("#A1A6B3"))
	colTextMuted     = s.LightDark(s.Hex("#8A8D96"), s.Hex("#747986"))
	colTextSubtle    = s.LightDark(s.Hex("#A1A4AD"), s.Hex("#5F6470"))

	colPrimaryBtnBg     = s.LightDark(s.Hex("#5462EA"), s.Hex("#6372F6"))
	colPrimaryBtnHover  = s.LightDark(s.Hex("#4653DC"), s.Hex("#5564EA"))
	colPrimaryBtnFg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#FFFFFF"))
	colPrimaryBtnSplit  = s.LightDark(s.RGBA(255, 255, 255, 0.22), s.RGBA(255, 255, 255, 0.20))
	colPrimaryBtnInner  = s.LightDark(s.RGBA(255, 255, 255, 0.20), s.RGBA(255, 255, 255, 0.14))
	colPrimaryBtnShadow = s.LightDark(s.RGBA(79, 70, 229, 0.18), s.RGBA(0, 0, 0, 0.34))

	// Arc UI 单色高对比胶囊按钮与多状态过渡调色板（Idle / Pending / Success / Error）
	colArcPrimaryBg      = s.LightDark(s.Hex("#171717"), s.Hex("#F4F4F6"))
	colArcPrimaryHover   = s.LightDark(s.Hex("#27272A"), s.Hex("#FFFFFF"))
	colArcPrimaryFg      = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#141517"))
	colArcPrimaryBorder  = s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(255, 255, 255, 0.20))
	colArcSecondaryBg    = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1E2025"))
	colArcSecondaryHover = s.LightDark(s.Hex("#F4F4F6"), s.Hex("#282B32"))
	colArcSecondaryFg    = s.LightDark(s.Hex("#171717"), s.Hex("#F3F4F6"))
	colArcPendingBg      = s.LightDark(s.Hex("#52525B"), s.Hex("#C5C7CE"))
	colArcPendingFg      = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#16171A"))
	colArcSuccessBg      = s.LightDark(s.Hex("#ECFDF3"), s.Hex("#162820"))
	colArcSuccessBorder  = s.LightDark(s.Hex("#A7F3D0"), s.Hex("#2A5741"))
	colArcSuccessFg      = s.LightDark(s.Hex("#065F46"), s.Hex("#ECFDF5"))
	colArcSuccessIcon    = s.LightDark(s.Hex("#059669"), s.Hex("#34D399"))
	colArcErrorBg        = s.LightDark(s.Hex("#FEF2F2"), s.Hex("#2C171B"))
	colArcErrorBorder    = s.LightDark(s.Hex("#FECACA"), s.Hex("#642A32"))
	colArcErrorFg        = s.LightDark(s.Hex("#991B1B"), s.Hex("#FEF2F2"))
	colArcErrorIcon      = s.LightDark(s.Hex("#DC2626"), s.Hex("#F87171"))

	// Arc Expanding Button Group 胶囊轨道与展开高亮色
	colExpandTrackBg    = s.LightDark(s.Hex("#F3F4F6"), s.Hex("#1A1C20"))
	colExpandPillBg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#282B33"))
	colExpandPillBorder = s.LightDark(s.Hex("#E4E6EC"), s.Hex("#353944"))

	// Plume 品牌徽标与进度条羽色渐变
	colComposeBgStart     = s.LightDark(s.Hex("#6062EC"), s.Hex("#6871EA"))
	colComposeBgEnd       = s.LightDark(s.Hex("#3E9DF5"), s.Hex("#459CEB"))
	colComposeHoverStart  = s.LightDark(s.Hex("#5456E3"), s.Hex("#747DF0"))
	colComposeHoverEnd    = s.LightDark(s.Hex("#318EE8"), s.Hex("#55A8F2"))
	colComposeBorder      = s.LightDark(s.RGBA(255, 255, 255, 0.22), s.RGBA(255, 255, 255, 0.14))
	colComposeBorderHover = s.LightDark(s.RGBA(255, 255, 255, 0.28), s.RGBA(255, 255, 255, 0.22))
	colComposeInnerHi     = s.LightDark(s.RGBA(255, 255, 255, 0.24), s.RGBA(255, 255, 255, 0.18))
	colComposeShadow      = s.LightDark(s.RGBA(30, 36, 54, 0.12), s.RGBA(0, 0, 0, 0.34))
	colComposeFg          = s.Hex("#FFFFFF")

	colSecBtnBg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#23252B"))
	colSecBtnHover  = s.LightDark(s.Hex("#F7F7F8"), s.Hex("#2B2E36"))
	colSecBtnShadow = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(0, 0, 0, 0.30))

	// 品牌服务商选择卡片与 Logo 瓷片底座语义令牌
	colProviderCardBg        = s.LightDark(s.Hex("#FAFAFB"), s.Hex("#1C1D22"))
	colProviderCardHoverBg   = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#23252C"))
	colProviderCardSelBg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#252831"))
	colProviderCardSelBorder = s.LightDark(s.Hex("#1F1F1F"), s.RGBA(255, 255, 255, 0.52))
	colProviderCardHoverShd  = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(0, 0, 0, 0.24))
	colProviderCardSelShd    = s.LightDark(s.RGBA(15, 23, 42, 0.09), s.RGBA(0, 0, 0, 0.38))
	colProviderTileBg        = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#2A2D36"))
	colProviderTileBorder    = s.LightDark(s.Hex("#EBECEF"), s.RGBA(255, 255, 255, 0.08))
	colProviderTileShadow    = s.LightDark(s.RGBA(15, 23, 42, 0.06), s.RGBA(0, 0, 0, 0.28))

	colBadgeDarkBg  = s.LightDark(s.Hex("#E5E7EB"), s.Hex("#2C2F37"))
	colBadgeDarkFg  = s.LightDark(s.Hex("#171717"), s.Hex("#F3F4F6"))
	colBadgeLightBg = s.LightDark(s.Hex("#E6E8EC"), s.Hex("#2B2E36"))
	colBadgeLightFg = s.LightDark(s.Hex("#595959"), s.Hex("#A1A6B3"))

	colAccentBlue   = s.LightDark(s.Hex("#2563EB"), s.Hex("#60A5FA"))
	colAccentIndigo = s.LightDark(s.Hex("#4F46E5"), s.Hex("#818CF8"))
	colAccentAmber  = s.LightDark(s.Hex("#D97706"), s.Hex("#FBBF24"))
	colAccentRed    = s.LightDark(s.Hex("#DC2626"), s.Hex("#F87171"))
	colAccentGreen  = s.LightDark(s.Hex("#16A34A"), s.Hex("#4ADE80"))

	// 精工折角文档风附件图标包语义令牌（浅/深色自适应，告别刺眼纯色塑料块）
	colAttachPaperBg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#262932"))
	colAttachPaperFold   = s.LightDark(s.Hex("#ECEDF0"), s.Hex("#333744"))
	colAttachPaperEdge   = s.LightDark(s.Hex("#DCDDE3"), s.Hex("#3E4352"))
	colAttachPaperShadow = s.LightDark(s.RGBA(15, 23, 42, 0.08), s.RGBA(0, 0, 0, 0.34))

	colAttachGreenInk  = s.LightDark(s.Hex("#15803D"), s.Hex("#4ADE80"))
	colAttachGreenPill = s.LightDark(s.Hex("#16A34A"), s.Hex("#15803D"))
	colAttachBlueInk   = s.LightDark(s.Hex("#1D4ED8"), s.Hex("#60A5FA"))
	colAttachBluePill  = s.LightDark(s.Hex("#2563EB"), s.Hex("#1D4ED8"))
	colAttachOrangeInk = s.LightDark(s.Hex("#C2410C"), s.Hex("#FB923C"))
	colAttachOrangePil = s.LightDark(s.Hex("#EA580C"), s.Hex("#C2410C"))
	colAttachRedInk    = s.LightDark(s.Hex("#DC2626"), s.Hex("#F87171"))
	colAttachRedPill   = s.LightDark(s.Hex("#E11D48"), s.Hex("#BE123C"))
	colAttachCyanInk   = s.LightDark(s.Hex("#0E7490"), s.Hex("#22D3EE"))
	colAttachPurpleInk = s.LightDark(s.Hex("#6D28D9"), s.Hex("#A78BFA"))
	colAttachPurplePil = s.LightDark(s.Hex("#7C3AED"), s.Hex("#6D28D9"))
	colAttachIndigoInk = s.LightDark(s.Hex("#4338CA"), s.Hex("#818CF8"))
	colAttachPinkInk   = s.LightDark(s.Hex("#BE185D"), s.Hex("#F472B6"))
	colAttachSlateInk  = s.LightDark(s.Hex("#475569"), s.Hex("#94A3B8"))

	colToastBg     = s.LightDark(s.Hex("#171717"), s.Hex("#262932"))
	colToastBorder = s.LightDark(s.RGBA(255, 255, 255, 0.10), s.RGBA(255, 255, 255, 0.12))
	colToastShadow = s.LightDark(s.RGBA(0, 0, 0, 0.22), s.RGBA(0, 0, 0, 0.50))
	colModalShadow = s.LightDark(s.RGBA(15, 23, 42, 0.18), s.RGBA(0, 0, 0, 0.56))
	colPopShadow   = s.LightDark(s.RGBA(15, 23, 42, 0.10), s.RGBA(0, 0, 0, 0.44))
)

// Magic Move 匹配键：仅在交互状态改变时触发一次物理弹簧滑移，静止后完全休眠（0% CPU）
type segThumbMatchKey struct{}
type navPillMatchKey struct{}
type addTabMatchKey struct{}
type listHoverMatchKey struct{}

// 全部动效均采用有限时长或自动收敛的阻尼弹簧，严禁任何无限循环动画以保证静置零 CPU 占用。
var (
	trTactile = &myui.Transition{
		Animation: myui.Animation{Duration: 140 * time.Millisecond, Ease: myui.EaseOut},
		Colors:    true,
		Shadow:    true,
		Pose:      true,
	}

	trRow = &myui.Transition{
		Animation: myui.Animation{Duration: 145 * time.Millisecond, Ease: myui.EaseOut},
		Colors:    true,
		Shadow:    true,
		Opacity:   true,
	}

	trSegThumb = &myui.Transition{
		Animation: myui.Snappy,
		Match:     segThumbMatchKey{},
		Colors:    true,
		Shadow:    true,
		Radius:    true,
	}

	trNavPill = &myui.Transition{
		Animation: myui.Snappy,
		Match:     navPillMatchKey{},
		Colors:    true,
		Shadow:    true,
		Radius:    true,
	}

	trAddTab = &myui.Transition{
		Animation: myui.Snappy,
		Match:     addTabMatchKey{},
		Colors:    true,
		Shadow:    true,
		Radius:    true,
	}

	trReaderEnter = &myui.Transition{
		Animation: myui.Snappy,
		Opacity:   true,
		Pose:      true,
	}

	trExpandPanel = &myui.Transition{
		Animation:    myui.Smooth,
		Opacity:      true,
		Pose:         true,
		Height:       true,
		ExitDuration: 150 * time.Millisecond,
		ExitEase:     myui.EaseIn,
	}

	trPopup = &myui.Transition{
		Animation:    myui.Snappy,
		Opacity:      true,
		Pose:         true,
		Flip:         true,
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     myui.EaseIn,
	}

	// 邮件列表悬停滑动高亮块：Magic Move 物理弹簧跟随鼠标丝滑上下移动，离开后柔和淡出（静置 0% CPU）
	trListHover = &myui.Transition{
		Animation:    myui.Snappy,
		Match:        listHoverMatchKey{},
		Colors:       true,
		Radius:       true,
		Opacity:      true,
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     myui.EaseOut,
	}

	// Arc Switch 临界阻尼平滑滑移与按压微拉伸过渡（静置 0% CPU）
	trSwitch = &myui.Transition{
		Animation: myui.Smooth,
		Width:     true,
		Colors:    true,
		Pose:      true,
	}

	// Expanding Button Group 展宽与相邻图标右移过渡（干脆的 185ms 缓出，避免阻尼弹簧尾段 1px 拖尾截断最后一个字）
	trExpandBtn = &myui.Transition{
		Animation: myui.Animation{Duration: 185 * time.Millisecond, Ease: myui.EaseOut},
		Width:     true,
		Colors:    true,
		Shadow:    true,
		Opacity:   true,
		Pose:      true,
	}

	// 动态状态胶囊按钮（Idle -> Pending -> Success / Error）色彩、阴影与图标平滑过渡（不裁切文本宽度，切换瞬间全字完整显示）
	trMorphBtn = &myui.Transition{
		Animation: myui.Animation{Duration: 170 * time.Millisecond, Ease: myui.EaseOut},
		Colors:    true,
		Shadow:    true,
		Opacity:   true,
		Pose:      true,
	}

	trDialog = &myui.Transition{
		Animation:    myui.Snappy,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     myui.EaseIn,
	}

	trSpin = &myui.Transition{
		Animation: myui.Animation{Duration: 520 * time.Millisecond, Ease: myui.EaseInOut},
		Pose:      true,
	}

	// trProgress 驱动在线增量更新羽色进度条的平滑阻尼宽度过渡（仅在进度变动时绘制，静止 0% CPU）
	trProgress = &myui.Transition{
		Animation: myui.Animation{Duration: 260 * time.Millisecond, Ease: myui.EaseOut},
		Width:     true,
		Colors:    true,
		Opacity:   true,
	}
)

var (
	centerBoth = s.Of(s.Align(s.Center), s.Justify(s.Center))

	styleSecondaryBtn = s.Of(
		s.Background(colSecBtnBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Radius(8),
		s.Cursor(s.CursorPointer),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
		s.Hover(
			s.Background(colSecBtnHover),
			s.BorderColor(colBorderStrong),
			s.Y(-0.5),
			s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 6, Color: colSecBtnShadow}),
		),
		s.Pressed(s.Scale(0.95), s.Y(0.5)),
		myui.Animate(trTactile),
	)

	styleToolbarIconBtn = s.Of(
		s.Width(30),
		s.Height(30),
		s.Radius(999),
		centerBoth,
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.BorderWidth(1),
		s.BorderColor(s.Transparent),
		s.Hover(
			s.Background(colExpandPillBg),
			s.BorderColor(colExpandPillBorder),
			s.Scale(1.05),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colSecBtnShadow}),
		),
		s.Pressed(s.Scale(0.92)),
		myui.Animate(trTactile),
	)

	// 主工作区圆角卡片外衬与卡片本体：外衬留出 2~3px 防止 Split 面板裁切四周微阴影
	stylePaneCardShell = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(2, 2, 3, 2),
	)

	stylePaneCard = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(colMainBg),
		s.Radius(12),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.BorderColor(colPaneCardBorder),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colPaneCardShadow}),
	)
)

// avatarPalette 定义联系人磨砂头像的浅/深色自适应色组（包级一次性注册）。
type avatarPalette struct {
	bg     s.Color
	fg     s.Color
	border s.Color
}

// 6 组低饱和莫兰迪磨砂色板，包级一次性注册 s.LightDark，避免渲染期重复注册。
var avatarPalettes = [6]avatarPalette{
	// 靛蓝
	{
		bg:     s.LightDark(s.Hex("#EEF2FF"), s.RGBA(129, 140, 248, 0.16)),
		fg:     s.LightDark(s.Hex("#4338CA"), s.Hex("#C7D2FE")),
		border: s.LightDark(s.Hex("#E0E7FF"), s.RGBA(129, 140, 248, 0.28)),
	},
	// 蔚蓝
	{
		bg:     s.LightDark(s.Hex("#EFF6FF"), s.RGBA(96, 165, 250, 0.16)),
		fg:     s.LightDark(s.Hex("#1D4ED8"), s.Hex("#BFDBFE")),
		border: s.LightDark(s.Hex("#DBEAFE"), s.RGBA(96, 165, 250, 0.28)),
	},
	// 青翠
	{
		bg:     s.LightDark(s.Hex("#ECFDF5"), s.RGBA(52, 211, 153, 0.15)),
		fg:     s.LightDark(s.Hex("#047857"), s.Hex("#A7F3D0")),
		border: s.LightDark(s.Hex("#D1FAE5"), s.RGBA(52, 211, 153, 0.26)),
	},
	// 暖琥珀
	{
		bg:     s.LightDark(s.Hex("#FEF3C7"), s.RGBA(251, 191, 36, 0.15)),
		fg:     s.LightDark(s.Hex("#B45309"), s.Hex("#FDE68A")),
		border: s.LightDark(s.Hex("#FDE68A"), s.RGBA(251, 191, 36, 0.26)),
	},
	// 柔粉
	{
		bg:     s.LightDark(s.Hex("#FDF2F8"), s.RGBA(244, 114, 182, 0.15)),
		fg:     s.LightDark(s.Hex("#BE185D"), s.Hex("#FBCFE8")),
		border: s.LightDark(s.Hex("#FCE7F3"), s.RGBA(244, 114, 182, 0.26)),
	},
	// 岩灰
	{
		bg:     s.LightDark(s.Hex("#F1F5F9"), s.RGBA(148, 163, 184, 0.18)),
		fg:     s.LightDark(s.Hex("#334155"), s.Hex("#CBD5E1")),
		border: s.LightDark(s.Hex("#E2E8F0"), s.RGBA(148, 163, 184, 0.28)),
	},
}

// avatarColorsFor 按 FNV-1a 哈希将发件人标识稳定映射到 6 组莫兰迪磨砂头像色板之一。
func avatarColorsFor(seed string) (bg, fg, border s.Color) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(seed))))
	p := avatarPalettes[int(h.Sum32())%len(avatarPalettes)]
	return p.bg, p.fg, p.border
}

func arcTheme(dark bool) *myui.Theme {
	if dark {
		t := myui.DarkTheme()
		t.Background = s.Hex("#1A1B1E")
		t.Surface = s.Hex("#23252B")
		t.SurfaceHover = s.Hex("#2B2E36")
		t.Border = s.Hex("#2A2C32")
		t.Text = s.Hex("#F3F4F6")
		t.TextMuted = s.Hex("#8A8F9D")
		t.Accent = s.Hex("#818CF8")
		t.AccentText = s.Hex("#141517")
		t.Inverse = s.Hex("#2B2D33")
		t.InverseText = s.Hex("#F2F3F6")
		t.TooltipDelay = 300 * time.Millisecond
		t.ScrollbarWidth = 4
		t.Scrollbar = s.RGBA(148, 163, 184, 0.22)
		t.ScrollbarStyle = myui.ScrollbarStyle{
			TrackWidth: 8,
			ThumbWidth: 4,
			Radius:     2,
			MinLength:  28,
			Thumb:      s.RGBA(148, 163, 184, 0.22),
			Hover:      s.RGBA(148, 163, 184, 0.44),
			Active:     s.RGBA(129, 140, 248, 0.62),
		}
		return t
	}
	t := myui.LightTheme()
	t.Background = s.Hex("#FFFFFF")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#F7F7F8")
	t.Border = s.Hex("#EAEAEA")
	t.Text = s.Hex("#171717")
	t.TextMuted = s.Hex("#8A8D96")
	t.Accent = s.Hex("#5462EA")
	t.AccentText = s.Hex("#FFFFFF")
	t.Inverse = s.Hex("#FFFFFF")
	t.InverseText = s.Hex("#1F2329")
	t.TooltipDelay = 300 * time.Millisecond
	t.ScrollbarWidth = 4
	t.Scrollbar = s.RGBA(100, 116, 139, 0.20)
	t.ScrollbarStyle = myui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 4,
		Radius:     2,
		MinLength:  28,
		Thumb:      s.RGBA(100, 116, 139, 0.20),
		Hover:      s.RGBA(100, 116, 139, 0.42),
		Active:     s.RGBA(84, 98, 234, 0.56),
	}
	return t
}

// providerTintPalette 为各主流邮箱品牌提供包级一次性注册的微光底色与柔和边框。
type providerTintPalette struct {
	bg     s.Color
	border s.Color
}

var (
	providerTintGmail = providerTintPalette{
		bg:     s.LightDark(s.RGBA(234, 67, 53, 0.08), s.RGBA(234, 67, 53, 0.16)),
		border: s.LightDark(s.RGBA(234, 67, 53, 0.24), s.RGBA(248, 113, 113, 0.34)),
	}
	providerTintQQ = providerTintPalette{
		bg:     s.LightDark(s.RGBA(37, 99, 235, 0.08), s.RGBA(59, 130, 246, 0.16)),
		border: s.LightDark(s.RGBA(37, 99, 235, 0.24), s.RGBA(96, 165, 250, 0.34)),
	}
	providerTint163 = providerTintPalette{
		bg:     s.LightDark(s.RGBA(220, 38, 38, 0.08), s.RGBA(220, 38, 38, 0.16)),
		border: s.LightDark(s.RGBA(220, 38, 38, 0.24), s.RGBA(248, 113, 113, 0.34)),
	}
	providerTintOutlook = providerTintPalette{
		bg:     s.LightDark(s.RGBA(0, 120, 212, 0.08), s.RGBA(40, 168, 234, 0.16)),
		border: s.LightDark(s.RGBA(0, 120, 212, 0.24), s.RGBA(40, 168, 234, 0.34)),
	}
	providerTintICloud = providerTintPalette{
		bg:     s.LightDark(s.RGBA(2, 132, 199, 0.08), s.RGBA(14, 165, 233, 0.16)),
		border: s.LightDark(s.RGBA(2, 132, 199, 0.24), s.RGBA(56, 189, 248, 0.34)),
	}
	providerTintCustom = providerTintPalette{
		bg:     s.LightDark(s.RGBA(99, 102, 241, 0.09), s.RGBA(129, 140, 248, 0.16)),
		border: s.LightDark(s.RGBA(99, 102, 241, 0.25), s.RGBA(129, 140, 248, 0.34)),
	}
)

func providerTintFor(pt mail.ProviderType) providerTintPalette {
	switch pt {
	case mail.ProviderGmail:
		return providerTintGmail
	case mail.ProviderOutlook:
		return providerTintOutlook
	case mail.ProviderQQ:
		return providerTintQQ
	case mail.Provider163:
		return providerTint163
	case mail.ProviderICloud:
		return providerTintICloud
	default:
		return providerTintCustom
	}
}

var (
	tagRedBg    = s.LightDark(s.RGBA(220, 38, 38, 0.10), s.RGBA(248, 113, 113, 0.16))
	tagRedFg    = s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))
	tagPurpleBg = s.LightDark(s.RGBA(124, 58, 237, 0.10), s.RGBA(167, 139, 250, 0.16))
	tagPurpleFg = s.LightDark(s.Hex("#7C3AED"), s.Hex("#C4B5FD"))
	tagSkyBg    = s.LightDark(s.RGBA(14, 165, 233, 0.10), s.RGBA(56, 189, 248, 0.16))
	tagSkyFg    = s.LightDark(s.Hex("#0284C7"), s.Hex("#7DD3FC"))
	tagIndigoBg = s.LightDark(s.RGBA(79, 70, 229, 0.10), s.RGBA(129, 140, 248, 0.16))
	tagIndigoFg = s.LightDark(s.Hex("#4F46E5"), s.Hex("#A5B4FC"))
	tagBlueBg   = s.LightDark(s.RGBA(37, 99, 235, 0.10), s.RGBA(96, 165, 250, 0.16))
	tagBlueFg   = s.LightDark(s.Hex("#2563EB"), s.Hex("#93C5FD"))
)

func tagColorsForHex(hex string) (bg, fg s.Color) {
	switch hex {
	case "#EA4335", "#DC2626":
		return tagRedBg, tagRedFg
	case "#7C3AED":
		return tagPurpleBg, tagPurpleFg
	case "#0284C7":
		return tagSkyBg, tagSkyFg
	case "#6366F1", "#4F46E5":
		return tagIndigoBg, tagIndigoFg
	default:
		return tagBlueBg, tagBlueFg
	}
}
