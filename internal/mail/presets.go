package mail

import (
	"fmt"
	"hash/fnv"
	"strings"
)

// ProviderPreset 描述各大主流邮箱的开箱即用连接预设。
type ProviderPreset struct {
	Type          ProviderType
	Title         string
	Subtitle      string
	AuthHint      string
	HelpURL       string
	HelpLabel     string
	ColorHex      string
	ShortLabel    string
	IMAPHost      string
	IMAPPort      int
	IMAPTLS       string
	SMTPHost      string
	SMTPPort      int
	SMTPTLS       string
	RequireIMAPID bool
	IsOAuth       bool
}

// AllPresets 返回 Plume 支持的全部 5 种邮箱接入方式（统一授权码/IMAP 零门槛体系）。
var AllPresets = []ProviderPreset{
	{
		Type:       ProviderGmail,
		Title:      "Gmail",
		Subtitle:   "imap.gmail.com",
		AuthHint:   "开启 Google 两步验证后，生成 16 位应用专用密码填入即可。",
		HelpURL:    "https://myaccount.google.com/apppasswords",
		HelpLabel:  "获取应用专用密码",
		ColorHex:   "#EA4335",
		ShortLabel: "Gmail",
		IMAPHost:   "imap.gmail.com",
		IMAPPort:   993,
		IMAPTLS:    "tls",
		SMTPHost:   "smtp.gmail.com",
		SMTPPort:   465,
		SMTPTLS:    "tls",
	},
	{
		Type:       ProviderQQ,
		Title:      "QQ 邮箱",
		Subtitle:   "imap.qq.com",
		AuthHint:   "在 QQ 邮箱网页版「设置 → 账户」中开启 IMAP 并生成 16 位授权码。",
		HelpURL:    "https://mail.qq.com/",
		HelpLabel:  "打开 QQ 邮箱",
		ColorHex:   "#2563EB",
		ShortLabel: "QQ",
		IMAPHost:   "imap.qq.com",
		IMAPPort:   993,
		IMAPTLS:    "tls",
		SMTPHost:   "smtp.qq.com",
		SMTPPort:   465,
		SMTPTLS:    "tls",
	},
	{
		Type:          Provider163,
		Title:         "网易 163 邮箱",
		Subtitle:      "imap.163.com",
		AuthHint:      "在 163 邮箱网页版「设置 → POP3/SMTP/IMAP」中开启服务并获取授权密码。",
		HelpURL:       "https://mail.163.com/",
		HelpLabel:     "打开 163 邮箱",
		ColorHex:      "#DC2626",
		ShortLabel:    "163",
		IMAPHost:      "imap.163.com",
		IMAPPort:      993,
		IMAPTLS:       "tls",
		SMTPHost:      "smtp.163.com",
		SMTPPort:      465,
		SMTPTLS:       "tls",
		RequireIMAPID: true,
	},
	{
		Type:       ProviderICloud,
		Title:      "iCloud 邮箱",
		Subtitle:   "imap.mail.me.com",
		AuthHint:   "在 appleid.apple.com「登录与安全性 → App 专用密码」中生成密码。",
		HelpURL:    "https://account.apple.com/account/manage",
		HelpLabel:  "打开 Apple 账号",
		ColorHex:   "#0284C7",
		ShortLabel: "iCloud",
		IMAPHost:   "imap.mail.me.com",
		IMAPPort:   993,
		IMAPTLS:    "tls",
		SMTPHost:   "smtp.mail.me.com",
		SMTPPort:   587,
		SMTPTLS:    "starttls",
	},
	{
		Type:       ProviderIMAP,
		Title:      "自定义 IMAP / SMTP",
		Subtitle:   "企业邮箱或自建邮局",
		AuthHint:   "填写邮局提供的 IMAP 与 SMTP 服务器地址及账号密码。",
		ColorHex:   "#6366F1",
		ShortLabel: "自定义",
		IMAPPort:   993,
		IMAPTLS:    "tls",
		SMTPPort:   465,
		SMTPTLS:    "tls",
	},
}

// PresetByType 返回指定类型的预设，未找到返回自定义 IMAP 预设。
func PresetByType(t ProviderType) ProviderPreset {
	for _, p := range AllPresets {
		if p.Type == t {
			return p
		}
	}
	return AllPresets[len(AllPresets)-1]
}

const (
	EncryptionTLS      = "tls"
	EncryptionStartTLS = "starttls"
	EncryptionNone     = "none"
)

// 只有自定义账号明确选择不加密时才允许明文，未知值按 TLS 处理。
func connectionMode(provider ProviderType, mode string) string {
	switch strings.ToLower(mode) {
	case EncryptionStartTLS:
		return EncryptionStartTLS
	case EncryptionNone:
		if provider == ProviderIMAP {
			return EncryptionNone
		}
	}
	return EncryptionTLS
}

func DefaultIMAPPort(mode string) int {
	if mode == EncryptionStartTLS || mode == EncryptionNone {
		return 143
	}
	return 993
}

func DefaultSMTPPort(mode string) int {
	switch mode {
	case EncryptionStartTLS:
		return 587
	case EncryptionNone:
		return 25
	}
	return 465
}

// ApplyPreset 根据预设补全账号中未填写的默认服务器参数与配色。
func ApplyPreset(cfg *AccountConfig) {
	p := PresetByType(cfg.Provider)
	if cfg.ColorHex == "" {
		cfg.ColorHex = p.ColorHex
	}
	if cfg.Label == "" {
		cfg.Label = p.ShortLabel
	}
	if cfg.IMAPHost == "" {
		cfg.IMAPHost = p.IMAPHost
	}
	if cfg.IMAPTLS == "" {
		cfg.IMAPTLS = p.IMAPTLS
	}
	cfg.IMAPTLS = connectionMode(cfg.Provider, cfg.IMAPTLS)
	if cfg.IMAPPort == 0 {
		cfg.IMAPPort = DefaultIMAPPort(cfg.IMAPTLS)
	}
	if cfg.SMTPHost == "" {
		cfg.SMTPHost = p.SMTPHost
	}
	if cfg.SMTPTLS == "" {
		cfg.SMTPTLS = p.SMTPTLS
	}
	cfg.SMTPTLS = connectionMode(cfg.Provider, cfg.SMTPTLS)
	// 旧版在 587 端口始终使用 STARTTLS，配置却可能保存的是预设的 tls。
	if cfg.SMTPPort == 587 && !cfg.SMTPModeSet && cfg.SMTPTLS == EncryptionTLS {
		cfg.SMTPTLS = EncryptionStartTLS
	}
	if cfg.SMTPPort == 0 {
		cfg.SMTPPort = DefaultSMTPPort(cfg.SMTPTLS)
	}
	if p.RequireIMAPID {
		cfg.RequireIMAPID = true
	}
	if cfg.Username == "" {
		cfg.Username = cfg.Email
	}
	if cfg.DisplayName == "" {
		if at := strings.IndexByte(cfg.Email, '@'); at > 0 {
			cfg.DisplayName = cfg.Email[:at]
		} else {
			cfg.DisplayName = p.Title
		}
	}
}

var avatarPalette = []string{
	"#4F46E5", "#2563EB", "#0D9488", "#D97706", "#DC2626",
	"#7C3AED", "#0284C7", "#16A34A", "#DB2777", "#334155",
}

func AvatarColorFor(seed string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(seed))))
	return avatarPalette[int(h.Sum32())%len(avatarPalette)]
}

func AvatarInitials(name, email string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		s = strings.TrimSpace(email)
	}
	s = strings.Trim(s, `"'<> `)
	if s == "" {
		return "?"
	}
	runes := []rune(s)
	first := runes[0]
	if first >= 'a' && first <= 'z' {
		first = first - 'a' + 'A'
	}
	return string(first)
}

func FormatByteSize(n int64) string {
	switch {
	case n < 0:
		return "未知大小"
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	}
}
