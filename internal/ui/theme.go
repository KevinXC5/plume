package ui

import (
	"hash/fnv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"
)

// Arc UI 浅/深色自适应语义调色板（包级一次性注册 s.LightDark，零视图树重建毫秒级换肤）
var (
	colSidebarBg    = s.LightDark(s.Hex("#F8F8F8"), s.Hex("#141517"))
	colMainBg       = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#1A1B1E"))
	colCardBg       = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#202226"))
	colSubtleBg     = s.LightDark(s.Hex("#F4F4F5"), s.Hex("#25272C"))
	colMetaCardBg   = s.LightDark(s.Hex("#FAFAFA"), s.Hex("#1F2024"))
	colRowSelected  = s.LightDark(s.Hex("#F2F3F7"), s.Hex("#262932"))
	colRowHover     = s.LightDark(s.Hex("#F7F7F9"), s.Hex("#212329"))
	colNavSelected  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#26282E"))
	colNavHover     = s.LightDark(s.Hex("#EFEFF1"), s.Hex("#202227"))
	colSegTrack     = s.LightDark(s.Hex("#F1F2F4"), s.Hex("#23252A"))
	colSegThumb     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#32353D"))
	colBannerBg     = s.LightDark(s.Hex("#F8F9FB"), s.Hex("#212329"))
	colAIBannerBg   = s.LightDark(s.Hex("#F6F7FF"), s.Hex("#1E2030"))
	colAIBannerEdge = s.LightDark(s.Hex("#E0E4FF"), s.Hex("#32385C"))
	colSuccessSoft  = s.LightDark(s.Hex("#ECFDF5"), s.Hex("#132A1F"))
	colDangerSoft   = s.LightDark(s.Hex("#FEF2F2"), s.Hex("#2E171A"))
	colAccentSoft   = s.LightDark(s.Hex("#EFF6FF"), s.Hex("#1B2438"))

	colBorder       = s.LightDark(s.Hex("#EAEAEA"), s.Hex("#2A2C32"))
	colBorderSubtle = s.LightDark(s.Hex("#F0F0F2"), s.Hex("#24262B"))
	colBorderStrong = s.LightDark(s.Hex("#E0E1E5"), s.Hex("#363942"))
	colSelBorder    = s.LightDark(s.Hex("#E2E4EC"), s.Hex("#3A3F4E"))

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

	// Plume 图标羽毛同源配色（Arc UI 极光羽染雾面「写邮件」按钮，克制融于侧栏）
	colComposeBgStart      = s.LightDark(s.Hex("#F1F2FF"), s.Hex("#282B42"))
	colComposeBgEnd        = s.LightDark(s.Hex("#EBF5FE"), s.Hex("#1E2C3D"))
	colComposeHoverStart   = s.LightDark(s.Hex("#E8EBFF"), s.Hex("#303452"))
	colComposeHoverEnd     = s.LightDark(s.Hex("#E0F1FE"), s.Hex("#24364B"))
	colComposeBorder       = s.LightDark(s.RGBA(129, 140, 248, 0.26), s.RGBA(165, 180, 252, 0.22))
	colComposeBorderHover  = s.LightDark(s.RGBA(99, 102, 241, 0.40), s.RGBA(147, 197, 253, 0.36))
	colComposeInnerHi      = s.LightDark(s.RGBA(255, 255, 255, 0.90), s.RGBA(224, 242, 254, 0.11))
	colComposeShadow       = s.LightDark(s.RGBA(30, 36, 54, 0.06), s.RGBA(0, 0, 0, 0.32))
	colComposeFg           = s.LightDark(s.Hex("#1E2436"), s.Hex("#EEF2FF"))
	colComposeBadgeStart   = s.LightDark(s.Hex("#5B54E8"), s.Hex("#818CF8"))
	colComposeBadgeEnd     = s.LightDark(s.Hex("#4CA9F8"), s.Hex("#38BDF8"))
	colComposeBadgeShadow  = s.LightDark(s.RGBA(91, 84, 232, 0.24), s.RGBA(56, 189, 248, 0.22))

	colSecBtnBg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#23252B"))
	colSecBtnHover  = s.LightDark(s.Hex("#F7F7F8"), s.Hex("#2B2E36"))
	colSecBtnShadow = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(0, 0, 0, 0.30))

	colBadgeDarkBg  = s.LightDark(s.Hex("#ECEEFF"), s.Hex("#262B45"))
	colBadgeDarkFg  = s.LightDark(s.Hex("#4F56E5"), s.Hex("#A5B4FC"))
	colBadgeLightBg = s.LightDark(s.Hex("#EAECEF"), s.Hex("#2B2E36"))
	colBadgeLightFg = s.LightDark(s.Hex("#595959"), s.Hex("#A1A6B3"))

	colAccentBlue   = s.LightDark(s.Hex("#2563EB"), s.Hex("#60A5FA"))
	colAccentIndigo = s.LightDark(s.Hex("#4F46E5"), s.Hex("#818CF8"))
	colAccentAmber  = s.LightDark(s.Hex("#D97706"), s.Hex("#FBBF24"))
	colAccentRed    = s.LightDark(s.Hex("#DC2626"), s.Hex("#F87171"))
	colAccentGreen  = s.LightDark(s.Hex("#16A34A"), s.Hex("#4ADE80"))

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
		s.Hover(s.Background(colSecBtnHover), s.BorderColor(colBorderStrong)),
		s.Pressed(s.Scale(0.96)),
		myui.Animate(trTactile),
	)

	styleToolbarIconBtn = s.Of(
		s.Width(30),
		s.Height(30),
		s.Radius(7),
		centerBoth,
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(colSubtleBg)),
		s.Pressed(s.Scale(0.92)),
		myui.Animate(trTactile),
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

func tagColorsForHex(hex string) (bg, fg s.Color) {
	switch hex {
	case "#EA4335", "#DC2626":
		return s.LightDark(s.RGBA(220, 38, 38, 0.10), s.RGBA(248, 113, 113, 0.16)),
			s.LightDark(s.Hex("#DC2626"), s.Hex("#FCA5A5"))
	case "#7C3AED":
		return s.LightDark(s.RGBA(124, 58, 237, 0.10), s.RGBA(167, 139, 250, 0.16)),
			s.LightDark(s.Hex("#7C3AED"), s.Hex("#C4B5FD"))
	case "#0284C7":
		return s.LightDark(s.RGBA(14, 165, 233, 0.10), s.RGBA(56, 189, 248, 0.16)),
			s.LightDark(s.Hex("#0284C7"), s.Hex("#7DD3FC"))
	case "#6366F1", "#4F46E5":
		return s.LightDark(s.RGBA(79, 70, 229, 0.10), s.RGBA(129, 140, 248, 0.16)),
			s.LightDark(s.Hex("#4F46E5"), s.Hex("#A5B4FC"))
	default:
		return s.LightDark(s.RGBA(37, 99, 235, 0.10), s.RGBA(96, 165, 250, 0.16)),
			s.LightDark(s.Hex("#2563EB"), s.Hex("#93C5FD"))
	}
}
