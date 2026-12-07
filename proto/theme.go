package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Arc UI 浅/深色自适应调色板（包级一次性注册 s.LightDark，实现零重建丝滑换肤）
var (
	// 表面层级：严格对齐 final-arc-ui.png 的克制中性灰阶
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

	// 边框层级
	colBorder       = s.LightDark(s.Hex("#EAEAEA"), s.Hex("#2A2C32"))
	colBorderSubtle = s.LightDark(s.Hex("#F0F0F2"), s.Hex("#24262B"))
	colBorderStrong = s.LightDark(s.Hex("#E0E1E5"), s.Hex("#363942"))
	colSelBorder    = s.LightDark(s.Hex("#E2E4EC"), s.Hex("#3A3F4E"))

	// 文本层级
	colTextPrimary   = s.LightDark(s.Hex("#171717"), s.Hex("#F3F4F6"))
	colTextSecondary = s.LightDark(s.Hex("#595959"), s.Hex("#A1A6B3"))
	colTextMuted     = s.LightDark(s.Hex("#8A8D96"), s.Hex("#747986"))
	colTextSubtle    = s.LightDark(s.Hex("#A1A4AD"), s.Hex("#5F6470"))

	// 主按钮（Arc UI 标志性纯墨黑 Split Button / 深色态高反差亮白）
	colPrimaryBtnBg     = s.LightDark(s.Hex("#171717"), s.Hex("#F4F4F6"))
	colPrimaryBtnHover  = s.LightDark(s.Hex("#262626"), s.Hex("#FFFFFF"))
	colPrimaryBtnFg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#141517"))
	colPrimaryBtnSplit  = s.LightDark(s.RGBA(255, 255, 255, 0.16), s.RGBA(20, 21, 23, 0.18))
	colPrimaryBtnInner  = s.LightDark(s.RGBA(255, 255, 255, 0.15), s.RGBA(255, 255, 255, 0.65))
	colPrimaryBtnShadow = s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(0, 0, 0, 0.45))

	// 次级白底微浮影按钮
	colSecBtnBg     = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#23252B"))
	colSecBtnHover  = s.LightDark(s.Hex("#F7F7F8"), s.Hex("#2B2E36"))
	colSecBtnShadow = s.LightDark(s.RGBA(15, 23, 42, 0.05), s.RGBA(0, 0, 0, 0.30))

	// 计数角标
	colBadgeDarkBg  = s.LightDark(s.Hex("#171717"), s.Hex("#E5E7EB"))
	colBadgeDarkFg  = s.LightDark(s.Hex("#FFFFFF"), s.Hex("#141517"))
	colBadgeLightBg = s.LightDark(s.Hex("#EAECEF"), s.Hex("#2B2E36"))
	colBadgeLightFg = s.LightDark(s.Hex("#595959"), s.Hex("#A1A6B3"))

	// 语义与账号 10% tint 标签色
	colAccentBlue   = s.LightDark(s.Hex("#2563EB"), s.Hex("#60A5FA"))
	colAccentIndigo = s.LightDark(s.Hex("#4F46E5"), s.Hex("#818CF8"))
	colAccentAmber  = s.LightDark(s.Hex("#D97706"), s.Hex("#FBBF24"))
	colAccentRed    = s.LightDark(s.Hex("#DC2626"), s.Hex("#F87171"))
	colAccentGreen  = s.LightDark(s.Hex("#16A34A"), s.Hex("#4ADE80"))

	colTagWorkBg   = s.LightDark(s.RGBA(37, 99, 235, 0.10), s.RGBA(96, 165, 250, 0.16))
	colTagWorkFg   = s.LightDark(s.Hex("#2563EB"), s.Hex("#93C5FD"))
	colTagPersBg   = s.LightDark(s.RGBA(124, 58, 237, 0.10), s.RGBA(167, 139, 250, 0.16))
	colTagPersFg   = s.LightDark(s.Hex("#7C3AED"), s.Hex("#C4B5FD"))
	colTagCloudBg  = s.LightDark(s.RGBA(14, 165, 233, 0.10), s.RGBA(56, 189, 248, 0.16))
	colTagCloudFg  = s.LightDark(s.Hex("#0284C7"), s.Hex("#7DD3FC"))
	colToastBg     = s.LightDark(s.Hex("#171717"), s.Hex("#262932"))
	colToastBorder = s.LightDark(s.RGBA(255, 255, 255, 0.10), s.RGBA(255, 255, 255, 0.12))
	colToastShadow = s.LightDark(s.RGBA(0, 0, 0, 0.22), s.RGBA(0, 0, 0, 0.50))
	colModalShadow = s.LightDark(s.RGBA(15, 23, 42, 0.18), s.RGBA(0, 0, 0, 0.56))
	colPopShadow   = s.LightDark(s.RGBA(15, 23, 42, 0.10), s.RGBA(0, 0, 0, 0.44))
)

// Magic Move 标识符类型：用于驱动分段滑块与左侧导航选中态的物理弹簧滑移
type segThumbMatchKey struct{}
type navPillMatchKey struct{}

// 共享动效预设（GPU 合成层，零布局抖动）
var (
	// Arc UI 招牌触感按钮过渡：短促干脆，按压微缩回弹
	trTactile = &ui.Transition{
		Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Shadow:    true,
		Pose:      true,
	}

	// 列表行悬停与选中过渡
	trRow = &ui.Transition{
		Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Shadow:    true,
		Opacity:   true,
	}

	// 同心圆角分段滑块 Magic Move 弹簧
	trSegThumb = &ui.Transition{
		Animation: ui.Snappy,
		Match:     segThumbMatchKey{},
		Colors:    true,
		Shadow:    true,
		Radius:    true,
	}

	// 左侧导航选中白卡 Magic Move 弹簧
	trNavPill = &ui.Transition{
		Animation: ui.Snappy,
		Match:     navPillMatchKey{},
		Colors:    true,
		Shadow:    true,
		Radius:    true,
	}

	// 阅读区切换邮件入场过渡
	trReaderEnter = &ui.Transition{
		Animation: ui.Snappy,
		Opacity:   true,
		Pose:      true,
	}

	// AI 摘要与快捷回复面板弹簧展开/收起
	trExpandPanel = &ui.Transition{
		Animation:    ui.Smooth,
		Opacity:      true,
		Pose:         true,
		Height:       true,
		ExitDuration: 160 * time.Millisecond,
		ExitEase:     ui.EaseIn,
	}

	// Popover 与 Dialog 弹簧弹出
	trPopup = &ui.Transition{
		Animation:    ui.Snappy,
		Opacity:      true,
		Pose:         true,
		Flip:         true,
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     ui.EaseIn,
	}

	trDialog = &ui.Transition{
		Animation:    ui.Snappy,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseIn,
	}

	// 刷新图标旋转与未读红点过渡
	trSpin = &ui.Transition{
		Animation: ui.Animation{Duration: 520 * time.Millisecond, Ease: ui.EaseInOut},
		Pose:      true,
	}
)

// 共享 Arc 样式片段
var (
	centerBoth = s.Of(s.Align(s.Center), s.Justify(s.Center))

	styleSecondaryBtn = s.Of(
		s.Background(colSecBtnBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
		s.Radius(8),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: colSecBtnShadow}),
		s.Hover(s.Background(colSecBtnHover), s.BorderColor(colBorderStrong)),
		s.Pressed(s.Scale(0.96)),
		ui.Animate(trTactile),
	)

	styleToolbarIconBtn = s.Of(
		s.Width(30),
		s.Height(30),
		s.Radius(7),
		centerBoth,
		s.Background(s.Transparent),
		s.Hover(s.Background(colSubtleBg)),
		s.Pressed(s.Scale(0.92)),
		ui.Animate(trTactile),
	)
)
