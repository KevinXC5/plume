package ui

import (
	"embed"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/mail"
)

func lucideSVG(inner string) *myui.SVG {
	return myui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + inner + `</svg>`))
}

//go:embed assets/providers/gmail.png assets/providers/outlook.png assets/providers/qq.png assets/providers/163.png assets/providers/icloud.png assets/providers/custom.png
var providerLogoFS embed.FS

// 官方邮箱品牌与自定义邮局高清 64×64 PNG 图标源（init 阶段一次性解码复用）。
var (
	imgLogoGmail    myui.ImageSource
	imgLogoOutlook  myui.ImageSource
	imgLogoQQ       myui.ImageSource
	imgLogo163      myui.ImageSource
	imgLogoICloud   myui.ImageSource
	imgLogoCustom   myui.ImageSource
	imgAppIconLight myui.ImageSource
	imgAppIconDark  myui.ImageSource
)

func init() {
	decode := func(name string) myui.ImageSource {
		data, err := providerLogoFS.ReadFile(name)
		if err != nil {
			return nil
		}
		src, err := myui.DecodeImage(data)
		if err != nil {
			return nil
		}
		return src
	}
	imgLogoGmail = decode("assets/providers/gmail.png")
	imgLogoOutlook = decode("assets/providers/outlook.png")
	imgLogoQQ = decode("assets/providers/qq.png")
	imgLogo163 = decode("assets/providers/163.png")
	imgLogoICloud = decode("assets/providers/icloud.png")
	imgLogoCustom = decode("assets/providers/custom.png")
	if len(embeddedIconLight) > 0 {
		imgAppIconLight, _ = myui.DecodeImage(embeddedIconLight)
	}
	if len(embeddedIconDark) > 0 {
		imgAppIconDark, _ = myui.DecodeImage(embeddedIconDark)
	}
}

// renderPlumeAppLogo 渲染 Plume 真实官方应用图标（随深/浅色主题实时切换，与 macOS Dock 图标 100% 一致）。
func renderPlumeAppLogo(darkMode *myui.Signal[bool], size float32) {
	renderPlumeAppLogoFunc(func() bool {
		return darkMode != nil && darkMode.Get()
	}, size)
}

// renderPlumeAppLogoFunc 渲染 Plume 官方应用图标（接受响应式深色判定函数，供主界面与托盘弹窗复用）。
func renderPlumeAppLogoFunc(isDark func() bool, size float32) {
	if imgAppIconLight != nil || imgAppIconDark != nil {
		myui.Image(func() myui.ImageSource {
			if isDark != nil && isDark() && imgAppIconDark != nil {
				return imgAppIconDark
			}
			if imgAppIconLight != nil {
				return imgAppIconLight
			}
			return imgAppIconDark
		}).Style(
			s.Width(size),
			s.Height(size),
			s.Radius(size*0.24),
			s.NoShrink(true),
		)
		return
	}
	myui.Row().Style(
		s.Width(size), s.Height(size), s.Radius(size*0.24), centerBoth, s.NoShrink(true),
		s.Background(colArcPrimaryBg),
	).Children(func() {
		myui.Icon(icoFeather).Style(s.Width(size*0.48), s.Height(size*0.48), s.TextColor(colArcPrimaryFg))
	})
}

// providerLogoSource 返回指定邮箱服务商对应的 64×64 PNG 品牌图标源。
func providerLogoSource(pt mail.ProviderType) myui.ImageSource {
	switch pt {
	case mail.ProviderGmail:
		return imgLogoGmail
	case mail.ProviderOutlook:
		return imgLogoOutlook
	case mail.ProviderQQ:
		return imgLogoQQ
	case mail.Provider163:
		return imgLogo163
	case mail.ProviderICloud:
		return imgLogoICloud
	default:
		return imgLogoCustom
	}
}

// renderProviderBadge 渲染官方高清邮箱品牌 Logo（Gmail / QQ / 163 / iCloud）或同体量立体自定义邮局图标。
func renderProviderBadge(pt mail.ProviderType, size float32) {
	src := providerLogoSource(pt)
	if src != nil {
		img := src
		myui.Image(func() myui.ImageSource { return img }).Style(s.Width(size), s.Height(size), s.NoShrink(true))
		return
	}

	radius := size * 0.26
	icoSize := size * 0.62
	myui.Row().Style(
		s.Width(size),
		s.Height(size),
		s.Radius(radius),
		s.NoShrink(true),
		centerBoth,
		s.Background(colSubtleBg),
		s.BorderWidth(1),
		s.BorderColor(colBorder),
	).Children(func() {
		myui.Icon(icoMail).Style(s.Width(icoSize), s.Height(icoSize), s.TextColor(colTextSecondary))
	})
}

func renderProviderLogoImg(pt mail.ProviderType, logoSize float32) {
	src := providerLogoSource(pt)
	if src != nil {
		img := src
		myui.Image(func() myui.ImageSource { return img }).Style(
			s.Width(logoSize),
			s.Height(logoSize),
			s.NoShrink(true),
		)
		return
	}
	myui.Icon(icoMail).Style(s.Width(logoSize), s.Height(logoSize), s.TextColor(colTextSecondary))
}

func providerTileLogoSize(tileSize float32) float32 {
	return tileSize * 0.60
}

// renderProviderTileStatic 渲染静态样式的品牌 Logo 圆角瓷片底座（无信号依赖，避免 StaticEffects）。
func renderProviderTileStatic(pt mail.ProviderType, tileSize float32, accented bool) {
	tint := providerTintFor(pt)
	bg := colProviderTileBg
	border := colProviderTileBorder
	if accented {
		bg = tint.bg
		border = tint.border
	}
	myui.Row().Style(
		s.Width(tileSize),
		s.Height(tileSize),
		s.Radius(tileSize*0.27),
		s.NoShrink(true),
		centerBoth,
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(border),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colProviderTileShadow}),
	).Children(func() {
		renderProviderLogoImg(pt, providerTileLogoSize(tileSize))
	})
}

// renderProviderTile 渲染响应选中信号的品牌 Logo 圆角瓷片底座，选中时浮现品牌柔和微光。
func renderProviderTile(pt mail.ProviderType, tileSize float32, accented *myui.Memo[bool]) {
	tint := providerTintFor(pt)
	myui.Row().Style(
		s.Width(tileSize),
		s.Height(tileSize),
		s.Radius(tileSize*0.27),
		s.NoShrink(true),
		centerBoth,
		s.Background(func() s.Color {
			if accented.Get() {
				return tint.bg
			}
			return colProviderTileBg
		}),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color {
			if accented.Get() {
				return tint.border
			}
			return colProviderTileBorder
		}),
		s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Color: colProviderTileShadow}),
		myui.Animate(trTactile),
	).Children(func() {
		renderProviderLogoImg(pt, providerTileLogoSize(tileSize))
	})
}

var (
	icoCompose     = lucideSVG(`<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>`)
	icoChevronDown = lucideSVG(`<path d="m6 9 6 6 6-6"/>`)
	icoChevronRt   = lucideSVG(`<path d="m9 18 6-6-6-6"/>`)
	icoSidebar     = lucideSVG(`<rect x="3" y="4" width="18" height="16" rx="3"/><path d="M9 4v16"/>`)
	icoRefresh     = lucideSVG(`<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>`)
	icoInbox       = lucideSVG(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)
	icoMail        = lucideSVG(`<rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>`)
	icoMailUnread  = lucideSVG(`<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="2.2" fill="currentColor" stroke="none"/>`)
	icoFlag        = lucideSVG(`<path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z"/><line x1="4" x2="4" y1="22" y2="15"/>`)
	icoDraft       = lucideSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>`)
	icoSend        = lucideSVG(`<path d="M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z"/><path d="m21.854 2.147-10.94 10.939"/>`)
	icoFolder      = lucideSVG(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
	icoArchive     = lucideSVG(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)
	icoTrash       = lucideSVG(`<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/>`)
	icoSearch      = lucideSVG(`<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>`)
	icoSparkles    = lucideSVG(`<path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z"/><path d="M20 3v4"/><path d="M22 5h-4"/>`)
	icoSliders     = lucideSVG(`<line x1="21" x2="14" y1="4" y2="4"/><line x1="10" x2="3" y1="4" y2="4"/><line x1="21" x2="12" y1="12" y2="12"/><line x1="8" x2="3" y1="12" y2="12"/><line x1="21" x2="16" y1="20" y2="20"/><line x1="12" x2="3" y1="20" y2="20"/><line x1="14" x2="14" y1="2" y2="6"/><line x1="8" x2="8" y1="10" y2="14"/><line x1="16" x2="16" y1="18" y2="22"/>`)
	icoReply       = lucideSVG(`<polyline points="9 17 4 12 9 7"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/>`)
	icoReplyAll    = lucideSVG(`<polyline points="7 17 2 12 7 7"/><polyline points="12 17 7 12 12 7"/><path d="M22 18v-2a4 4 0 0 0-4-4H7"/>`)
	icoForward     = lucideSVG(`<polyline points="15 17 20 12 15 7"/><path d="M4 18v-2a4 4 0 0 1 4-4h12"/>`)
	icoStar        = lucideSVG(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/>`)
	icoStarFilled  = lucideSVG(`<polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2" fill="currentColor"/>`)
	icoClock       = lucideSVG(`<circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 12"/>`)
	icoMore        = lucideSVG(`<circle cx="12" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="19" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="5" cy="12" r="1.2" fill="currentColor" stroke="none"/>`)
	icoLayers      = lucideSVG(`<path d="m12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83Z"/><path d="m22 17.65-9.17 4.16a2 2 0 0 1-1.66 0L2 17.65"/><path d="m22 12.65-9.17 4.16a2 2 0 0 1-1.66 0L2 12.65"/>`)
	icoPaperclip   = lucideSVG(`<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>`)
	icoArrowLeft   = lucideSVG(`<path d="m12 19-7-7 7-7"/><path d="M19 12H5"/>`)
	icoArrowRight  = lucideSVG(`<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>`)
	icoClose       = lucideSVG(`<path d="M18 6 6 18"/><path d="m6 6 12 12"/>`)
	icoCheck       = lucideSVG(`<path d="M20 6 9 17l-5-5"/>`)
	icoCheckDouble = lucideSVG(`<path d="M18 6 7 17l-5-5"/><path d="m22 10-7.5 7.5L13 16"/>`)
	icoListChecks  = lucideSVG(`<path d="m3 17 2 2 4-4"/><path d="m3 7 2 2 4-4"/><path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/>`)
	icoSun         = lucideSVG(`<circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/>`)
	icoMoon        = lucideSVG(`<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>`)
	icoCommand     = lucideSVG(`<path d="M15 6v12a3 3 0 1 0 3-3H6a3 3 0 1 0 3 3V6a3 3 0 1 0-3 3h12a3 3 0 1 0-3-3"/>`)
	icoSettings    = lucideSVG(`<path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>`)
	icoPlus        = lucideSVG(`<path d="M5 12h14"/><path d="M12 5v14"/>`)
	icoMinus       = lucideSVG(`<path d="M5 12h14"/>`)
	icoDownload    = lucideSVG(`<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" x2="12" y1="15" y2="3"/>`)
	icoGlobe       = lucideSVG(`<circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/>`)
	icoCode        = lucideSVG(`<polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/>`)
	icoShield      = lucideSVG(`<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/>`)
	icoServer      = lucideSVG(`<rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><rect width="20" height="8" x="2" y="14" rx="2" ry="2"/><line x1="6" x2="6.01" y1="6" y2="6"/><line x1="6" x2="6.01" y1="18" y2="18"/>`)
	icoCloud         = lucideSVG(`<path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z"/>`)
	icoCloudDownload = lucideSVG(`<path d="M12 13v8l-4-4"/><path d="m12 21 4-4"/><path d="M4.393 15.269A7 7 0 1 1 15.71 8h1.79a4.5 4.5 0 0 1 2.436 8.284"/>`)
	icoFeather      = lucideSVG(`<path d="M12.67 19a2 2 0 0 0 1.416-.588l6.154-6.172a6 6 0 0 0-8.49-8.49L5.586 9.914A2 2 0 0 0 5 11.328V18a1 1 0 0 0 1 1z"/><path d="M16 8 2 22"/><path d="M17.5 15H9"/>`)
	icoInfo         = lucideSVG(`<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>`)
	icoExternalLink = lucideSVG(`<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>`)
	icoBellOff      = lucideSVG(`<path d="M8.7 3A6 6 0 0 1 18 8a21.3 21.3 0 0 0 .6 5"/><path d="M17 17H3s3-2 3-9a4.67 4.67 0 0 1 .3-1.7"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/><path d="m2 2 20 20"/>`)
	icoCopy         = lucideSVG(`<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>`)
	icoTag          = lucideSVG(`<path d="M12.586 2.586A2 2 0 0 0 11.172 2H4a2 2 0 0 0-2 2v7.172a2 2 0 0 0 .586 1.414l8.704 8.704a2.426 2.426 0 0 0 3.42 0l6.58-6.58a2.426 2.426 0 0 0 0-3.42z"/><circle cx="7.5" cy="7.5" r=".5" fill="currentColor"/>`)
	icoBug          = lucideSVG(`<path d="m8 2 1.88 1.88"/><path d="M14.12 3.88 16 2"/><path d="M9 7.13v-1a3.003 3.003 0 1 1 6 0v1"/><path d="M12 20c-3.3 0-6-2.7-6-6v-3a4 4 0 0 1 4-4h4a4 4 0 0 1 4 4v3c0 3.3-2.7 6-6 6"/><path d="M12 20v-9"/><path d="M6.53 9C4.6 8.8 3 7.1 3 5"/><path d="M6 13H2"/><path d="M3 21c0-2.1 1.7-3.9 3.8-4"/><path d="M20.97 5c0 2.1-1.6 3.8-3.5 4"/><path d="M22 13h-4"/><path d="M17.2 17c2.1.1 3.8 1.9 3.8 4"/>`)
	icoFolderOpen   = lucideSVG(`<path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2"/>`)
	icoBell         = lucideSVG(`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>`)
	icoFileSheet    = lucideSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M8 13h2"/><path d="M14 13h2"/><path d="M8 17h2"/><path d="M14 17h2"/>`)

	// 分层动态图标部件（底座固定 + 可动零件独立过渡，严格遵循有界阻尼与静置零 CPU 红线）
	icoComposeBox       = lucideSVG(`<path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/>`)
	icoComposePen       = lucideSVG(`<path d="M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"/>`)
	icoInboxTray        = lucideSVG(`<path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)
	icoInboxSlot        = lucideSVG(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/>`)
	icoInboxDrop        = lucideSVG(`<path d="M12 2v7"/><path d="m9.5 6.5 2.5 2.5 2.5-2.5"/>`)
	icoMailBody         = lucideSVG(`<rect width="20" height="16" x="2" y="4" rx="2"/>`)
	icoMailFlap         = lucideSVG(`<path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>`)
	icoFlagPole         = lucideSVG(`<line x1="4" x2="4" y1="22" y2="15"/>`)
	icoFlagCloth        = lucideSVG(`<path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z"/>`)
	icoClockRing        = lucideSVG(`<circle cx="12" cy="12" r="10"/>`)
	icoClockHands       = lucideSVG(`<polyline points="12 6 12 12 16 12"/>`)
	icoSendTrail        = lucideSVG(`<path d="M2.5 20.5 6 17"/><path d="M6.5 21.5 9 19"/>`)
	icoDraftSheet       = lucideSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>`)
	icoDraftLines       = lucideSVG(`<path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>`)
	icoArchiveBody      = lucideSVG(`<path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)
	icoArchiveLid       = lucideSVG(`<rect width="20" height="5" x="2" y="3" rx="1"/>`)
	icoTrashBody        = lucideSVG(`<path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/>`)
	icoTrashLid         = lucideSVG(`<path d="M3 6h18"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>`)
	icoContactsPrimary  = lucideSVG(`<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/>`)
	icoContactsSecond   = lucideSVG(`<path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>`)
	icoFileDoc      = lucideSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>`)
	icoFileImage    = lucideSVG(`<rect width="18" height="18" x="3" y="3" rx="2" ry="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/>`)
	icoFileArchive  = lucideSVG(`<path d="M16 22h2a2 2 0 0 0 2-2V7l-5-5H6a2 2 0 0 0-2 2v18"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><circle cx="10" cy="20" r="2"/><path d="M10 7V6"/><path d="M10 12v-1"/><path d="M10 18v-2"/>`)
	icoFileVideo    = lucideSVG(`<path d="m16 13 5.223 3.482a.5.5 0 0 0 .777-.416V7.87a.5.5 0 0 0-.752-.432L16 10.5"/><rect x="2" y="6" width="14" height="12" rx="2"/>`)
	icoFileAudio    = lucideSVG(`<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/>`)

	// Markdown 撰写工具栏专业矢量图标（标准 Lucide 24×24）
	icoMdHeading       = lucideSVG(`<path d="M6 12h12"/><path d="M6 20V4"/><path d="M18 20V4"/>`)
	icoMdBold          = lucideSVG(`<path d="M6 12h9a4 4 0 0 1 0 8H7a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h7a4 4 0 0 1 0 8"/>`)
	icoMdItalic        = lucideSVG(`<line x1="19" x2="10" y1="4" y2="4"/><line x1="14" x2="5" y1="20" y2="20"/><line x1="15" x2="9" y1="4" y2="20"/>`)
	icoMdStrikethrough = lucideSVG(`<path d="M16 4H9a3 3 0 0 0-2.83 4"/><path d="M14 12a4 4 0 0 1 0 8H6"/><line x1="4" x2="20" y1="12" y2="12"/>`)
	icoMdList          = lucideSVG(`<path d="M3 12h.01"/><path d="M3 18h.01"/><path d="M3 6h.01"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M8 6h13"/>`)
	icoMdListOrdered   = lucideSVG(`<path d="M10 12h11"/><path d="M10 18h11"/><path d="M10 6h11"/><path d="M4 10h2"/><path d="M4 6h1v4"/><path d="M6 18H4c0-1 2-2 2-3s-1-1.5-2-1"/>`)
	icoMdListTodo      = lucideSVG(`<rect x="3" y="5" width="6" height="6" rx="1"/><path d="m3 17 2 2 4-4"/><path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/>`)
	icoMdQuote         = lucideSVG(`<path d="M17 6H3"/><path d="M21 12H8"/><path d="M21 18H8"/><path d="M3 12v6"/>`)
	icoMdCodeBlock     = lucideSVG(`<path d="M10 9.5 8 12l2 2.5"/><path d="m14 9.5 2 2.5-2 2.5"/><rect width="18" height="18" x="3" y="3" rx="2"/>`)
	icoMdLink          = lucideSVG(`<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>`)
	icoMdTable         = lucideSVG(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M3 9h18"/><path d="M3 15h18"/><path d="M9 3v18"/><path d="M15 3v18"/>`)
	icoMdDivider       = lucideSVG(`<path d="M4 12h16"/>`)
	icoMdClearFormat   = lucideSVG(`<path d="m7 21-4.3-4.3c-1-1-1-2.5 0-3.4l9.6-9.6c1-1 2.5-1 3.4 0l5.6 5.6c1 1 1 2.5 0 3.4L13 21"/><path d="M22 21H7"/><path d="m5 11 9 9"/>`)
	icoEye             = lucideSVG(`<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>`)
	icoEyeOff          = lucideSVG(`<path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49"/><path d="M14.084 14.158a3 3 0 0 1-4.242-4.242"/><path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143"/><path d="m2 2 20 20"/>`)
)

// 精工折角文档风附件图标包（36×36 矢量纸张 + 右上折页 + 专属内容微插画，浅/深色自适应）
func attachSheetSVG(inner string) *myui.SVG {
	return myui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="36" height="36" viewBox="0 0 36 36">` + inner + `</svg>`))
}

var (
	icoAttachPaperFill   = attachSheetSVG(`<path d="M8.5 2.5H22.5L31 11V30A3.5 3.5 0 0 1 27.5 33.5H8.5A3.5 3.5 0 0 1 5 30V6A3.5 3.5 0 0 1 8.5 2.5Z" fill="currentColor"/>`)
	icoAttachPaperFold   = attachSheetSVG(`<path d="M22.5 2.5V8.5A2.5 2.5 0 0 0 25 11H31L22.5 2.5Z" fill="currentColor"/>`)
	icoAttachPaperStroke = attachSheetSVG(`<path d="M8.5 2.5H22.5L31 11V30A3.5 3.5 0 0 1 27.5 33.5H8.5A3.5 3.5 0 0 1 5 30V6A3.5 3.5 0 0 1 8.5 2.5Z" fill="none" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/><path d="M22.5 2.5V8.5A2.5 2.5 0 0 0 25 11H31" fill="none" stroke="currentColor" stroke-width="1.15" stroke-linecap="round" stroke-linejoin="round"/>`)

	icoGlyphSheet   = attachSheetSVG(`<rect x="10.2" y="9.8" width="11.6" height="8.4" rx="1.6" fill="none" stroke="currentColor" stroke-width="1.35"/><path d="M10.2 13H21.8M15 9.8V18.2" stroke="currentColor" stroke-width="1.25"/>`)
	icoGlyphDoc     = attachSheetSVG(`<path d="M10.2 10.6H19.4M10.2 13.9H22.4M10.2 17.2H17.2" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>`)
	icoGlyphSlide   = attachSheetSVG(`<path d="M11.4 17.6V14.8M15 17.6V12M18.6 17.6V10.2M9.6 18.1H20.8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>`)
	icoGlyphPDF     = attachSheetSVG(`<path d="M10.6 17.2C12.6 13.8 14.6 10.2 16.2 10.2C17.8 10.2 18 14.2 21.4 15.8M10.6 16C13.8 15.2 18 14.8 21.4 15.8" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/>`)
	icoGlyphZip     = attachSheetSVG(`<path d="M17 8.8V16.8" stroke="currentColor" stroke-width="1.4" stroke-dasharray="1.7 1.7" stroke-linecap="round"/><rect x="15" y="13.8" width="4" height="4.2" rx="1.1" fill="none" stroke="currentColor" stroke-width="1.3"/>`)
	icoGlyphImage   = attachSheetSVG(`<rect x="10" y="13.6" width="16" height="13.2" rx="2.4" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="14.5" cy="17.8" r="1.45" fill="currentColor"/><path d="M10.8 24.8L15.4 20.5L18.4 23.3L21.4 20.7L25.2 24.8" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/>`)
	icoGlyphVideo   = attachSheetSVG(`<circle cx="18" cy="20.2" r="6.4" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M16.4 17.4L21.2 20.2L16.4 23Z" fill="currentColor" stroke="currentColor" stroke-width="0.7" stroke-linejoin="round"/>`)
	icoGlyphAudio   = attachSheetSVG(`<path d="M11.6 20.4V18.4M14.8 23.4V15.4M18 25.4V13.4M21.2 22.8V16M24.4 20.8V18" stroke="currentColor" stroke-width="1.65" stroke-linecap="round"/>`)
	icoGlyphCode    = attachSheetSVG(`<path d="M14.2 17.2L10.8 20.2L14.2 23.2M21.8 17.2L25.2 20.2L21.8 23.2M19.2 16L16.8 24.4" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>`)
	icoGlyphGeneric = attachSheetSVG(`<path d="M21.6 18.6L16.7 23.5A3 3 0 0 1 12.5 19.3L17.9 13.9A2 2 0 1 1 20.7 16.7L15.3 22.1A1 1 0 0 1 13.9 20.7L18.6 16" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round"/>`)
)

// attachmentBadgeSpec 描述不同常见附件格式的精工折角文档图标、主题语义色与微色签。
type attachmentBadgeSpec struct {
	bgHex     string
	icon      *myui.SVG
	tag       string // 兼容识别标签（如 PDF / PPT / XLS / DOC）
	glyph     *myui.SVG
	inkColor  s.Color
	pillBg    s.Color
	pillLabel string // 底部精致微色签（如 PDF / XLS / DOC / PPT / ZIP），空则居中展示纸面微插画
}

func attachmentBadgeFor(filename, contentType string) attachmentBadgeSpec {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(filename)), "."))
	ct := strings.ToLower(strings.TrimSpace(contentType))

	switch {
	case ext == "xls" || ext == "xlsx" || ext == "xlsm" || ext == "csv" || strings.Contains(ct, "spreadsheet") || strings.Contains(ct, "excel"):
		pill := "XLS"
		if ext == "csv" {
			pill = "CSV"
		}
		return attachmentBadgeSpec{
			bgHex: "#16A34A", icon: icoFileSheet, tag: "XLS",
			glyph: icoGlyphSheet, inkColor: colAttachGreenInk, pillBg: colAttachGreenPill, pillLabel: pill,
		}
	case ext == "doc" || ext == "docx" || ext == "rtf" || strings.Contains(ct, "wordprocessing") || strings.Contains(ct, "msword"):
		return attachmentBadgeSpec{
			bgHex: "#2563EB", icon: icoFileDoc, tag: "DOC",
			glyph: icoGlyphDoc, inkColor: colAttachBlueInk, pillBg: colAttachBluePill, pillLabel: "DOC",
		}
	case ext == "ppt" || ext == "pptx" || ext == "key" || strings.Contains(ct, "presentation") || strings.Contains(ct, "powerpoint"):
		return attachmentBadgeSpec{
			bgHex: "#EA580C", icon: icoLayers, tag: "PPT",
			glyph: icoGlyphSlide, inkColor: colAttachOrangeInk, pillBg: colAttachOrangePil, pillLabel: "PPT",
		}
	case ext == "pdf" || ct == "application/pdf":
		return attachmentBadgeSpec{
			bgHex: "#DC2626", icon: icoFileDoc, tag: "PDF",
			glyph: icoGlyphPDF, inkColor: colAttachRedInk, pillBg: colAttachRedPill, pillLabel: "PDF",
		}
	case ext == "png" || ext == "jpg" || ext == "jpeg" || ext == "gif" || ext == "webp" || ext == "svg" || ext == "bmp" || ext == "heic" || strings.HasPrefix(ct, "image/"):
		return attachmentBadgeSpec{
			bgHex: "#0891B2", icon: icoFileImage,
			glyph: icoGlyphImage, inkColor: colAttachCyanInk,
		}
	case ext == "zip" || ext == "rar" || ext == "7z" || ext == "tar" || ext == "gz" || ext == "tgz" || ext == "bz2" || ext == "xz" || strings.Contains(ct, "zip") || strings.Contains(ct, "compressed"):
		return attachmentBadgeSpec{
			bgHex: "#7C3AED", icon: icoFileArchive,
			glyph: icoGlyphZip, inkColor: colAttachPurpleInk, pillBg: colAttachPurplePil, pillLabel: "ZIP",
		}
	case ext == "mp4" || ext == "mov" || ext == "mkv" || ext == "avi" || ext == "webm" || strings.HasPrefix(ct, "video/"):
		return attachmentBadgeSpec{
			bgHex: "#4F46E5", icon: icoFileVideo,
			glyph: icoGlyphVideo, inkColor: colAttachIndigoInk,
		}
	case ext == "mp3" || ext == "wav" || ext == "m4a" || ext == "flac" || ext == "aac" || strings.HasPrefix(ct, "audio/"):
		return attachmentBadgeSpec{
			bgHex: "#DB2777", icon: icoFileAudio,
			glyph: icoGlyphAudio, inkColor: colAttachPinkInk,
		}
	case ext == "go" || ext == "py" || ext == "js" || ext == "ts" || ext == "json" || ext == "yaml" || ext == "yml" || ext == "xml" || ext == "html" || ext == "css" || ext == "md" || ext == "txt" || ext == "log" || strings.HasPrefix(ct, "text/"):
		return attachmentBadgeSpec{
			bgHex: "#475569", icon: icoFileDoc,
			glyph: icoGlyphCode, inkColor: colAttachSlateInk,
		}
	default:
		return attachmentBadgeSpec{
			bgHex: "#64748B", icon: icoPaperclip,
			glyph: icoGlyphGeneric, inkColor: colAttachSlateInk,
		}
	}
}

// renderAttachmentTypeIcon 渲染贴合 Plume 浅/深主题的 macOS 折角文档风附件图标（矢量纸张 + 右上折页 + 专属内容微插画 + 精致底部色签）。
func renderAttachmentTypeIcon(filename, contentType string) {
	spec := attachmentBadgeFor(filename, contentType)
	myui.Box().Style(
		s.Width(36),
		s.Height(36),
		s.NoShrink(true),
	).Children(func() {
		// 1. 折角文档纸张底面（带柔和浅/深色自适应质感）
		myui.Icon(icoAttachPaperFill).Style(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0),
			s.Width(36), s.Height(36),
			s.TextColor(colAttachPaperBg),
		)
		// 2. 右上角折页阴影三角
		myui.Icon(icoAttachPaperFold).Style(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0),
			s.Width(36), s.Height(36),
			s.TextColor(colAttachPaperFold),
		)
		// 3. 细腻 1.2px 纸张外轮廓与折痕线
		myui.Icon(icoAttachPaperStroke).Style(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0),
			s.Width(36), s.Height(36),
			s.TextColor(colAttachPaperEdge),
		)
		// 4. 纸面专属语义微插画（表格格线 / 文档行纹 / 演示柱图 / PDF 笔锋 / 山峦 / 拉链 / 播放 / 声波 / 代码）
		if spec.glyph != nil {
			myui.Icon(spec.glyph).Style(
				s.Position(s.Absolute),
				s.Top(0), s.Left(0),
				s.Width(36), s.Height(36),
				s.TextColor(spec.inkColor),
			)
		}
		// 5. 常见文档格式在纸张下沿叠加精致小巧语义微色签（克制不刺眼、2x 锐利清晰）
		if spec.pillLabel != "" {
			myui.Row().Style(
				s.Position(s.Absolute),
				s.Bottom(3),
				s.Left(5.5),
				s.Width(25),
				s.Height(12.5),
				s.Radius(3.5),
				centerBoth,
				s.Background(spec.pillBg),
			).Children(func() {
				myui.Text(spec.pillLabel).Style(
					s.FontSize(7.8),
					s.FontWeight(s.Bold),
					s.TextColor(s.Hex("#FFFFFF")),
					s.SingleLine(true),
				)
			})
		}
	})
}
