package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/KevinXC5/plume/internal/netcfg"
)

const (
	appDirName             = "Plume"
	secretServiceName      = "com.kevinxc.plume"
	vaultFileName          = "vault.enc"
	vaultKeyFileName       = "vault.key"
	vaultKeySalt           = "com.kevinxc.plume.vault.v1"
	proxyPasswordSecretKey = "network-proxy-password"
)

// ErrVaultCorrupted 表示本地加密保险箱无法解密或数据已损坏，禁止自动清空覆写已有凭据。
var ErrVaultCorrupted = errors.New("本地凭据保险箱无法解密或已损坏，已保留原文件未覆写")

// AccountSignature 保存单个邮箱账号的独立邮件签名配置。
type AccountSignature struct {
	Enabled bool   `json:"enabled"`
	Text    string `json:"text,omitempty"`
}

const (
	// UIStyleClassic 原版经典 Arc 现代简约界面风格（默认）。
	UIStyleClassic = "classic"
	// UIStyleSmartisan 锤子 OS 轻拟物工业设计界面风格。
	UIStyleSmartisan = "smartisan"
)

const (
	// CLIAccessOff 默认彻底关闭本地 CLI 控制接口与命令行软链。
	CLIAccessOff = "off"
	// CLIAccessReadOnly 仅允许读取、检索与同步邮件（禁止任何移动、删除或改规则操作）。
	CLIAccessReadOnly = "readonly"
	// CLIAccessOrganize 允许读取、同步以及邮件整理与自动规则管理（不含发信、草稿与永久删除）。
	CLIAccessOrganize = "organize"
)

// NormalizeCLIAccessMode 规范化本地 CLI 权限档位，未知或空值一律安全回退为关闭。
func NormalizeCLIAccessMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case CLIAccessReadOnly:
		return CLIAccessReadOnly
	case CLIAccessOrganize:
		return CLIAccessOrganize
	default:
		return CLIAccessOff
	}
}

// NormalizeUIStyle 规范化界面风格配置值，未配置或无效值均默认回退为原版经典简约风格。
func NormalizeUIStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case UIStyleSmartisan:
		return UIStyleSmartisan
	default:
		return UIStyleClassic
	}
}

// AIProviderConfig 按 AI 模型供应商独立持久化的接口地址与模型名称。
type AIProviderConfig struct {
	BaseURL string `json:"baseUrl,omitempty"`
	Model   string `json:"model,omitempty"`
}

// Prefs 保存用户外观、布局、阅读/撰写、同步与 AI 配置。
type Prefs struct {
	ThemeMode           string                      `json:"themeMode"`         // "light" | "dark" | "system"
	UIStyle             string                      `json:"uiStyle,omitempty"` // "smartisan" | "classic"
	SidebarCollapsed    bool                        `json:"sidebarCollapsed,omitempty"`
	SidebarWidth        float32                     `json:"sidebarWidth,omitempty"`
	ListWidth           float32                     `json:"listWidth,omitempty"`
	AggregatedSenders   map[string]bool             `json:"aggregatedSenders,omitempty"`
	FolderOrders        map[string][]string         `json:"folderOrders,omitempty"`
	AutoSyncMinutes     int                         `json:"autoSyncMinutes"` // 0 表示手动同步，默认 3
	PreferPlainText     bool                        `json:"preferPlainText,omitempty"`
	DemoDismissed       bool                        `json:"demoDismissed,omitempty"`
	ListDensity         string                      `json:"listDensity,omitempty"` // "comfortable" | "compact"
	HideListAvatars     bool                        `json:"hideListAvatars,omitempty"`
	ListServiceIcons    bool                        `json:"listServiceIcons,omitempty"`
	HideDockIcon        bool                        `json:"hideDockIcon,omitempty"` // 仅 macOS：隐藏程序坞（Dock）图标，仅保留顶部菜单栏图标
	GroupByThread       bool                        `json:"groupByThread"`
	MarkReadOnOpen      bool                        `json:"markReadOnOpen"`
	BlockRemoteImages   bool                        `json:"blockRemoteImages"`
	IncludeQuoteOnReply bool                        `json:"includeQuoteOnReply"`
	ConfirmBeforeSend   bool                        `json:"confirmBeforeSend"`
	SignatureEnabled    bool                        `json:"signatureEnabled"` // 旧版全局字段，保留用于兼容迁移
	SignatureText       string                      `json:"signatureText,omitempty"`
	AccountSignatures   map[string]AccountSignature `json:"accountSignatures,omitempty"`
	AIProvider          string                      `json:"aiProvider,omitempty"`
	AIBaseURL           string                      `json:"aiBaseUrl,omitempty"`
	AIModel             string                      `json:"aiModel,omitempty"`
	AIProviderConfigs   map[string]AIProviderConfig `json:"aiProviderConfigs,omitempty"`
	SyncLimit           int             `json:"syncLimit,omitempty"`      // 单次默认同步封数（0/默认视为 50）
	AILanguage          string          `json:"aiLanguage,omitempty"`     // "auto" | "zh" | "en"
	AIStyle             string          `json:"aiStyle,omitempty"`        // "concise" | "detailed" | "action"
	AIAutoSummary       bool            `json:"aiAutoSummary,omitempty"`  // 打开邮件时自动生成 AI 摘要
	AICustomPrompt      string          `json:"aiCustomPrompt,omitempty"` // 用户自定义 AI 附加提示词
	WindowWidth         int             `json:"windowWidth,omitempty"`
	WindowHeight        int             `json:"windowHeight,omitempty"`
	WindowX             int             `json:"windowX,omitempty"`
	WindowY             int             `json:"windowY,omitempty"`
	WindowHasPos        bool            `json:"windowHasPos,omitempty"`
	WindowMaximized     bool            `json:"windowMaximized,omitempty"`
	UpdatePolicy        string          `json:"updatePolicy,omitempty"` // "auto_restart" | "auto_download" | "check_only" | "manual"
	NotifyEnabled       bool            `json:"notifyEnabled"`
	NotifySystem        bool            `json:"notifySystem"`
	NotifyInAppPopup    bool            `json:"notifyInAppPopup"`
	NotifyPreview       bool            `json:"notifyPreview"`
	NotifySound         bool            `json:"notifySound"`
	ProxyMode           string          `json:"proxyMode,omitempty"`           // "system" | "custom" | "direct"
	ProxyAddress        string          `json:"proxyAddress,omitempty"`        // 规范化后的代理地址（不含密码）
	ProxyUsername       string          `json:"proxyUsername,omitempty"`       // 可选代理用户名
	ProxyBypassDomestic *bool           `json:"proxyBypassDomestic,omitempty"` // nil 时默认 true，保持旧配置兼容
	CLIAccessMode       string          `json:"cliAccessMode,omitempty"`       // "off"（默认）| "readonly" | "organize"
	CLILinkPath         string          `json:"cliLinkPath,omitempty"`         // 记录 Plume 自动创建的命令行软链/包装脚本路径，关闭时精确移除
}

// BoolPtr 返回布尔值指针，便于可选布尔配置项的向后兼容持久化。
func BoolPtr(v bool) *bool { return &v }

// EffectiveProxyBypassDomestic 返回生效的“国内邮箱直连优先”开关（未配置时默认开启）。
func (p Prefs) EffectiveProxyBypassDomestic() bool {
	if p.ProxyBypassDomestic == nil {
		return true
	}
	return *p.ProxyBypassDomestic
}

// OAuthClientFile 兼容 Plume 扁平格式与 Google Cloud Console 导出的 installed JSON。
type OAuthClientFile struct {
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	Installed    *struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	} `json:"installed,omitempty"`
}

// MicrosoftOAuthClientFile 保存本地复用的 Microsoft Entra ID 公开客户端配置（走 PKCE，不含 Client Secret）。
type MicrosoftOAuthClientFile struct {
	ClientID string `json:"client_id,omitempty"`
	TenantID string `json:"tenant_id,omitempty"`
}

// Store 负责管理应用配置目录、独立缓存目录、日志目录、配置原子写入和本地加密凭据保险箱。
// 默认采用平台标准路径（配置与缓存/日志分离）：
//   - macOS: 配置 ~/Library/Application Support/Plume，缓存 ~/Library/Caches/Plume，日志 ~/Library/Logs/Plume
//   - Windows: 配置 %AppData%\Plume，缓存 %LocalAppData%\Plume，日志 %LocalAppData%\Plume\logs
//   - Linux: 配置 ~/.config/Plume，缓存 ~/.cache/Plume，日志 ~/.cache/Plume/logs
//
// 若显式指定 rootDir 或环境变量 PLUME_DATA_DIR，则统一收口至该目录下（含 cache/ 与 logs/）。
type Store struct {
	mu              sync.Mutex
	rootDir         string
	cacheDir        string
	logsDir         string
	memSecrets      map[string][]byte
	secretRev       map[string]uint64
	keychainChecked map[string]bool
	keychainFlight  map[string]chan struct{}
}

// DefaultDir 返回默认配置与凭据目录（优先 PLUME_DATA_DIR，其次平台标准配置目录）。
func DefaultDir() string {
	if custom := strings.TrimSpace(os.Getenv("PLUME_DATA_DIR")); custom != "" {
		return custom
	}
	if cfgBase, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgBase) != "" {
		return filepath.Join(cfgBase, appDirName)
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ".plume"
	}
	return filepath.Join(home, ".plume")
}

// DefaultCacheDir 返回默认缓存目录（优先 PLUME_DATA_DIR/cache，其次平台标准缓存目录）。
func DefaultCacheDir() string {
	if custom := strings.TrimSpace(os.Getenv("PLUME_DATA_DIR")); custom != "" {
		return filepath.Join(custom, "cache")
	}
	if cacheBase, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cacheBase) != "" {
		return filepath.Join(cacheBase, appDirName)
	}
	return filepath.Join(DefaultDir(), "cache")
}

// DefaultLogsDir 返回默认日志目录（macOS 为 ~/Library/Logs/Plume，其余平台为 <CacheDir>/logs）。
func DefaultLogsDir() string {
	if custom := strings.TrimSpace(os.Getenv("PLUME_DATA_DIR")); custom != "" {
		return filepath.Join(custom, "logs")
	}
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			return filepath.Join(home, "Library", "Logs", appDirName)
		}
	}
	return filepath.Join(DefaultCacheDir(), "logs")
}

// New 创建并初始化 Store 目录结构。
func New(rootDir string) (*Store, error) {
	var cfgDir, cacheDir, logsDir string
	if custom := strings.TrimSpace(rootDir); custom != "" {
		cfgDir = custom
		cacheDir = filepath.Join(custom, "cache")
		logsDir = filepath.Join(custom, "logs")
	} else if envDir := strings.TrimSpace(os.Getenv("PLUME_DATA_DIR")); envDir != "" {
		cfgDir = envDir
		cacheDir = filepath.Join(envDir, "cache")
		logsDir = filepath.Join(envDir, "logs")
	} else {
		cfgDir = DefaultDir()
		cacheDir = DefaultCacheDir()
		logsDir = DefaultLogsDir()
	}

	for _, dir := range []string{cfgDir, cacheDir, logsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("创建数据目录失败 (%s): %w", dir, err)
		}
	}
	return &Store{
		rootDir:         cfgDir,
		cacheDir:        cacheDir,
		logsDir:         logsDir,
		memSecrets:      map[string][]byte{},
		keychainChecked: map[string]bool{},
	}, nil
}

// RootDir 返回当前配置与凭据根目录。
func (s *Store) RootDir() string { return s.rootDir }

// CacheDir 返回当前离线缓存根目录（存放 mail.db、内嵌图分桶 parts/ 与附件预览缓存）。
func (s *Store) CacheDir() string { return s.cacheDir }

// LogsDir 返回当前运行日志目录。
func (s *Store) LogsDir() string { return s.logsDir }

// LogPath 返回默认程序日志文件路径。
func (s *Store) LogPath() string { return filepath.Join(s.logsDir, "plume.log") }

// MailDBPath 返回本地 SQLite 邮件缓存数据库文件路径。
func (s *Store) MailDBPath() string { return filepath.Join(s.cacheDir, "mail.db") }

// ControlRuntimePath 返回本地 CLI 控制服务运行时发现文件路径（plume.run.json，0600 权限）。
func (s *Store) ControlRuntimePath() string { return filepath.Join(s.rootDir, "plume.run.json") }

// PartsDir 返回内嵌图片 256 桶原始二进制缓存目录。
func (s *Store) PartsDir() string { return filepath.Join(s.cacheDir, "parts") }

// AttachmentsDir 返回本地附件预览/打开缓存目录。
func (s *Store) AttachmentsDir() string { return filepath.Join(s.cacheDir, "attachments") }

// ClearAttachmentsDir 删除本地附件预览下载缓存目录。
func (s *Store) ClearAttachmentsDir() error { return s.ClearAttachmentsExcept(nil) }

// ClearAttachmentsExcept 仅删除未被草稿引用的缓存文件，不跟随符号链接。
func (s *Store) ClearAttachmentsExcept(keep map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(keep) == 0 {
		return os.RemoveAll(s.AttachmentsDir())
	}
	normKeep := make(map[string]bool, len(keep)*2)
	addNorm := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if runtime.GOOS == "windows" {
			clean = strings.ToLower(clean)
		}
		normKeep[clean] = true
		if resolved, err := filepath.EvalSymlinks(p); err == nil && resolved != "" {
			rc := filepath.Clean(resolved)
			if runtime.GOOS == "windows" {
				rc = strings.ToLower(rc)
			}
			normKeep[rc] = true
		}
	}
	for p, ok := range keep {
		if ok {
			addNorm(p)
		}
	}
	return filepath.WalkDir(s.AttachmentsDir(), func(path string, d os.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		key := filepath.Clean(path)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if normKeep[key] {
			return nil
		}
		if resolved, rerr := filepath.EvalSymlinks(path); rerr == nil && resolved != "" {
			rk := filepath.Clean(resolved)
			if runtime.GOOS == "windows" {
				rk = strings.ToLower(rk)
			}
			if normKeep[rk] {
				return nil
			}
		}
		return os.Remove(path)
	})
}

// LoadJSON 从数据目录相对路径读取 JSON；文件不存在返回 os.ErrNotExist。
func (s *Store) LoadJSON(relPath string, dst any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(s.rootDir, relPath))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// SaveJSON 以临时文件 + 原子重命名方式安全落盘（权限 0600）。
func (s *Store) SaveJSON(relPath string, src any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveJSONLocked(relPath, src)
}

func (s *Store) saveJSONLocked(relPath string, src any) error {
	data, err := json.MarshalIndent(src, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFileAtomicLocked(relPath, data)
}

// writeFileAtomicLocked 通过临时文件 + 0600 权限 + fsync + 原子重命名落盘，避免写入中断破坏数据。
func (s *Store) writeFileAtomicLocked(relPath string, data []byte) error {
	cleanRoot := filepath.Clean(s.rootDir)
	full := filepath.Clean(filepath.Join(cleanRoot, relPath))
	if full != cleanRoot && !strings.HasPrefix(full, cleanRoot+string(filepath.Separator)) {
		return fmt.Errorf("非法存储路径: %q", relPath)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".plume-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// DeleteFile 删除数据目录内指定文件（不存在视为成功）。
func (s *Store) DeleteFile(relPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(filepath.Join(s.rootDir, relPath))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// LoadPrefs 加载用户偏好设置，兼容旧 prefs.json 并为缺失字段填充合理默认值。
func (s *Store) LoadPrefs() Prefs {
	// 先填入默认值（含默认 true 的开关），旧 JSON 缺失对应键时 Unmarshal 不会覆盖
	p := Prefs{
		ThemeMode:           "system",
		UIStyle:             UIStyleClassic,
		SidebarWidth:        252,
		ListWidth:           364,
		AggregatedSenders:   map[string]bool{},
		AutoSyncMinutes:     3,
		PreferPlainText:     false,
		ListDensity:         "comfortable",
		GroupByThread:       true,
		MarkReadOnOpen:      true,
		BlockRemoteImages:   false,
		IncludeQuoteOnReply: true,
		ConfirmBeforeSend:   false,
		SignatureEnabled:    false,
		AIProvider:          "deepseek",
		AIBaseURL:           "https://api.deepseek.com/v1",
		AIModel:             "deepseek-flash",
		SyncLimit:           50,
		AILanguage:          "auto",
		AIStyle:             "concise",
		AIAutoSummary:       false,
		NotifyEnabled:       true,
		NotifySystem:        true,
		NotifyInAppPopup:    true,
		NotifyPreview:       true,
		NotifySound:         true,
		ProxyMode:           netcfg.ModeSystem,
		ProxyBypassDomestic: BoolPtr(true),
		CLIAccessMode:       CLIAccessOff,
	}
	_ = s.LoadJSON("prefs.json", &p)
	if p.ThemeMode != "light" && p.ThemeMode != "dark" && p.ThemeMode != "system" {
		p.ThemeMode = "system"
	}
	p.UIStyle = NormalizeUIStyle(p.UIStyle)
	if p.AggregatedSenders == nil {
		p.AggregatedSenders = map[string]bool{}
	}
	// 兼容早期版本自动持久化的旧默认值（236px），平滑升级至新的默认宽度避免顶栏按钮局促
	if p.SidebarWidth == 236 || p.SidebarWidth < 196 || p.SidebarWidth > 320 {
		p.SidebarWidth = 252
	}
	if p.ListWidth < 300 || p.ListWidth > 500 {
		p.ListWidth = 364
	}
	// 0 表示显式选择的手动同步，仅负值回退默认 3 分钟
	if p.AutoSyncMinutes < 0 {
		p.AutoSyncMinutes = 3
	}
	if p.ListDensity != "comfortable" && p.ListDensity != "compact" {
		p.ListDensity = "comfortable"
	}
	if strings.TrimSpace(p.AIProvider) == "" {
		p.AIProvider = "deepseek"
	}
	if p.AIProvider == "deepseek" {
		if strings.TrimSpace(p.AIBaseURL) == "" {
			p.AIBaseURL = "https://api.deepseek.com/v1"
		}
		if strings.TrimSpace(p.AIModel) == "" {
			p.AIModel = "deepseek-flash"
		}
	}
	if p.SyncLimit <= 0 {
		p.SyncLimit = 50
	}
	if p.AILanguage != "auto" && p.AILanguage != "zh" && p.AILanguage != "en" {
		p.AILanguage = "auto"
	}
	if p.AIStyle != "concise" && p.AIStyle != "detailed" && p.AIStyle != "action" {
		p.AIStyle = "concise"
	}
	p.ProxyMode = netcfg.NormalizeMode(p.ProxyMode)
	p.ProxyAddress = netcfg.StripAddressCredentials(p.ProxyAddress)
	p.ProxyUsername = strings.TrimSpace(p.ProxyUsername)
	if p.ProxyBypassDomestic == nil {
		p.ProxyBypassDomestic = BoolPtr(true)
	}
	p.CLIAccessMode = NormalizeCLIAccessMode(p.CLIAccessMode)
	p.CLILinkPath = strings.TrimSpace(p.CLILinkPath)
	return p
}

// SavePrefs 保存用户偏好设置（防御性剥离代理地址中的账密，确保明文密码绝不落盘 prefs.json）。
func (s *Store) SavePrefs(p Prefs) error {
	p.ProxyMode = netcfg.NormalizeMode(p.ProxyMode)
	p.ProxyAddress = netcfg.StripAddressCredentials(p.ProxyAddress)
	p.ProxyUsername = strings.TrimSpace(p.ProxyUsername)
	p.CLIAccessMode = NormalizeCLIAccessMode(p.CLIAccessMode)
	p.CLILinkPath = strings.TrimSpace(p.CLILinkPath)
	if p.ProxyBypassDomestic == nil {
		p.ProxyBypassDomestic = BoolPtr(true)
	}
	return s.SaveJSON("prefs.json", p)
}

// SaveProxyPassword 将网络代理密码加密存入本地保险箱 vault.enc；传入空字符串时自动清除已保存密码。
func (s *Store) SaveProxyPassword(password string) error {
	if password == "" {
		return s.ClearProxyPassword()
	}
	return s.SetSecret(proxyPasswordSecretKey, []byte(password))
}

// LoadProxyPassword 从本地加密保险箱加载网络代理密码；未配置时返回空字符串。
func (s *Store) LoadProxyPassword() string {
	raw, err := s.GetSecret(proxyPasswordSecretKey)
	if err != nil || len(raw) == 0 {
		return ""
	}
	return string(raw)
}

// ClearProxyPassword 清除本地加密保险箱中的网络代理密码。
func (s *Store) ClearProxyPassword() error {
	return s.DeleteSecret(proxyPasswordSecretKey)
}

// deriveLegacyVaultKey 仅用于向后兼容读取旧版基于主机名派生的 vault.enc，读取成功后立即迁移到独立随机主密钥。
func (s *Store) deriveLegacyVaultKey() []byte {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	sum := sha256.Sum256([]byte(vaultKeySalt + "\x00" + home + "\x00" + host + "\x00" + s.rootDir))
	return sum[:]
}

// deriveMasterVaultKey 结合 32 字节真随机主密钥与应用盐派生 AES-256 密钥，不再依赖易变的 os.Hostname()。
func (s *Store) deriveMasterVaultKey(master []byte) []byte {
	h := sha256.New()
	h.Write([]byte(vaultKeySalt + ".v2\x00"))
	h.Write(master)
	return h.Sum(nil)
}

func (s *Store) readMasterKeyLocked() ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(s.rootDir, vaultKeyFileName))
	if err != nil {
		return nil, err
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("保险箱主密钥长度非法")
	}
	return raw, nil
}

func (s *Store) loadOrCreateMasterKeyLocked() ([]byte, error) {
	if raw, err := s.readMasterKeyLocked(); err == nil {
		return raw, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	master := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, master); err != nil {
		return nil, err
	}
	if err := s.writeFileAtomicLocked(vaultKeyFileName, master); err != nil {
		return nil, err
	}
	return master, nil
}

// backupCorruptVaultLocked 在保险箱无法解密时留存一份 0600 备份，避免现场丢失。
func (s *Store) backupCorruptVaultLocked() {
	src := filepath.Join(s.rootDir, vaultFileName)
	raw, err := os.ReadFile(src)
	if err != nil || len(raw) == 0 {
		return
	}
	bakName := fmt.Sprintf("%s.corrupt.%d.bak", vaultFileName, time.Now().Unix())
	_ = s.writeFileAtomicLocked(bakName, raw)
}

// SetSecret 保存敏感凭据至内存缓存与本地 AES-256-GCM 加密保险箱（vault.enc，0600 权限）。
// 若现有保险箱损坏或解密失败，严禁静默清空覆写，而是保留原文件并显式返回错误。
func (s *Store) SetSecret(key string, val []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memSecrets == nil {
		s.memSecrets = map[string][]byte{}
	}
	cp := append([]byte(nil), val...)
	m, err := s.loadVaultMapLocked()
	if err != nil {
		s.backupCorruptVaultLocked()
		return fmt.Errorf("%w: %v", ErrVaultCorrupted, err)
	}
	m[key] = cp
	if err := s.saveVaultMapLocked(m); err != nil {
		return err
	}
	s.memSecrets[key] = cp
	if s.secretRev == nil {
		s.secretRev = map[string]uint64{}
	}
	s.secretRev[key]++
	if s.keychainChecked == nil {
		s.keychainChecked = map[string]bool{}
	}
	s.keychainChecked[key] = true
	return nil
}

// GetSecret 读取敏感凭据，依次检查：
// 1. 内存缓存 memSecrets；
// 2. 本地 AES-256-GCM 加密保险箱 vault.enc（支持旧主机名派生密钥平滑迁移）；
// 3. 旧版明文回退文件 secrets.json（命中后自动迁移至 vault.enc）；
// 4. 系统钥匙串一次性兼容迁移（成功后立刻写入 vault.enc，之后不再访问钥匙串）。
func (s *Store) GetSecret(key string) ([]byte, error) {
	for {
		s.mu.Lock()
		if s.memSecrets == nil {
			s.memSecrets = map[string][]byte{}
		}
		if v, ok := s.memSecrets[key]; ok {
			out := append([]byte(nil), v...)
			s.mu.Unlock()
			return out, nil
		}

		if m, err := s.loadVaultMapLocked(); err == nil {
			for k, v := range m {
				if _, exists := s.memSecrets[k]; !exists {
					s.memSecrets[k] = append([]byte(nil), v...)
				}
			}
			if v, ok := m[key]; ok {
				s.mu.Unlock()
				return append([]byte(nil), v...), nil
			}
		}

		// 兼容旧版明文 secrets.json，命中后迁移写入加密保险箱（若保险箱损坏绝不覆写原文件）
		fallback := s.loadFallbackMapLocked()
		if raw, ok := fallback[key]; ok {
			cp := []byte(raw)
			if m, err := s.loadVaultMapLocked(); err == nil {
				m[key] = cp
				if err := s.saveVaultMapLocked(m); err == nil {
					delete(fallback, key)
					if len(fallback) == 0 {
						_ = os.Remove(filepath.Join(s.rootDir, "secrets.json"))
					} else {
						_ = s.saveJSONLocked("secrets.json", fallback)
					}
				}
			}
			s.memSecrets[key] = cp
			s.mu.Unlock()
			return append([]byte(nil), cp...), nil
		}

		// 若另一协程正在执行同一 key 的系统钥匙串首次迁移，等待其完成后重新查本地缓存，避免误报 ErrNotExist
		if s.keychainFlight != nil {
			if waitCh, inflight := s.keychainFlight[key]; inflight {
				s.mu.Unlock()
				<-waitCh
				continue
			}
		}
		if s.keychainChecked == nil {
			s.keychainChecked = map[string]bool{}
		}
		if s.keychainChecked[key] {
			s.mu.Unlock()
			return nil, os.ErrNotExist
		}
		if s.keychainFlight == nil {
			s.keychainFlight = map[string]chan struct{}{}
		}
		flightCh := make(chan struct{})
		s.keychainFlight[key] = flightCh
		startRev := uint64(0)
		if s.secretRev != nil {
			startRev = s.secretRev[key]
		}
		s.mu.Unlock()

		// 仅在本地均无该条目时尝试从系统钥匙串读取一次，用于平滑迁移历史账号
		v, kerr := mygo.Secrets.Service(secretServiceName).Get(key)

		s.mu.Lock()
		delete(s.keychainFlight, key)
		s.keychainChecked[key] = true
		close(flightCh)

		curRev := uint64(0)
		if s.secretRev != nil {
			curRev = s.secretRev[key]
		}
		// 迁移期间若发生过并发 SetSecret / DeleteSecret，严禁用钥匙串旧值覆写，改为按最新状态返回
		if curRev != startRev {
			if cur, ok := s.memSecrets[key]; ok {
				out := append([]byte(nil), cur...)
				s.mu.Unlock()
				return out, nil
			}
			s.mu.Unlock()
			return nil, os.ErrNotExist
		}
		if kerr == nil && len(v) > 0 {
			cp := append([]byte(nil), v...)
			if s.memSecrets == nil {
				s.memSecrets = map[string][]byte{}
			}
			if m, loadErr := s.loadVaultMapLocked(); loadErr == nil {
				m[key] = cp
				_ = s.saveVaultMapLocked(m)
			}
			s.memSecrets[key] = cp
			s.mu.Unlock()
			return append([]byte(nil), cp...), nil
		}
		s.mu.Unlock()
		return nil, os.ErrNotExist
	}
}

// DeleteSecret 从内存缓存、加密保险箱 vault.enc 与旧 secrets.json 中删除指定凭据（不主动触发钥匙串弹窗）。
func (s *Store) DeleteSecret(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.memSecrets != nil {
		delete(s.memSecrets, key)
	}
	if s.secretRev == nil {
		s.secretRev = map[string]uint64{}
	}
	s.secretRev[key]++
	if s.keychainChecked == nil {
		s.keychainChecked = map[string]bool{}
	}
	s.keychainChecked[key] = true

	var firstErr error
	if m, err := s.loadVaultMapLocked(); err == nil {
		if _, ok := m[key]; ok {
			delete(m, key)
			if saveErr := s.saveVaultMapLocked(m); saveErr != nil {
				firstErr = saveErr
			}
		}
	}

	fallback := s.loadFallbackMapLocked()
	if _, ok := fallback[key]; ok {
		delete(fallback, key)
		if len(fallback) == 0 {
			if rmErr := os.Remove(filepath.Join(s.rootDir, "secrets.json")); rmErr != nil && !os.IsNotExist(rmErr) && firstErr == nil {
				firstErr = rmErr
			}
		} else if saveErr := s.saveJSONLocked("secrets.json", fallback); saveErr != nil && firstErr == nil {
			firstErr = saveErr
		}
	}

	return firstErr
}

func decryptVaultBytes(raw, key []byte) (map[string][]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return nil, fmt.Errorf("加密保险箱数据损坏")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("解密保险箱失败: %w", err)
	}
	m := map[string][]byte{}
	if err := json.Unmarshal(plaintext, &m); err != nil {
		return nil, fmt.Errorf("解析保险箱数据失败: %w", err)
	}
	return m, nil
}

// loadVaultMapLocked 解密读取 vault.enc；文件不存在时返回空映射；兼容旧版主机名派生密钥并平滑升级到独立随机主密钥。
func (s *Store) loadVaultMapLocked() (map[string][]byte, error) {
	raw, err := os.ReadFile(filepath.Join(s.rootDir, vaultFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string][]byte{}, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return map[string][]byte{}, nil
	}
	var primaryErr error
	if master, merr := s.readMasterKeyLocked(); merr == nil {
		m, derr := decryptVaultBytes(raw, s.deriveMasterVaultKey(master))
		if derr == nil {
			return m, nil
		}
		primaryErr = derr
	}
	// 兼容旧版基于主机名派生的 vault.enc，解密成功后自动无缝迁移至独立随机主密钥
	if m, lerr := decryptVaultBytes(raw, s.deriveLegacyVaultKey()); lerr == nil {
		_ = s.saveVaultMapLocked(m)
		return m, nil
	} else if primaryErr != nil {
		return nil, primaryErr
	} else {
		return nil, lerr
	}
}

// saveVaultMapLocked 使用独立随机主密钥（AES-256-GCM）加密并原子写入 vault.enc（权限 0600）。
func (s *Store) saveVaultMapLocked(m map[string][]byte) error {
	master, err := s.loadOrCreateMasterKeyLocked()
	if err != nil {
		return err
	}
	plaintext, err := json.Marshal(m)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(s.deriveMasterVaultKey(master))
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil)
	return s.writeFileAtomicLocked(vaultFileName, sealed)
}

func (s *Store) loadFallbackMapLocked() map[string]string {
	m := map[string]string{}
	data, err := os.ReadFile(filepath.Join(s.rootDir, "secrets.json"))
	if err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

// LoadGoogleOAuthClient 按优先级加载 Google OAuth Desktop Client 凭据：
// 1. 环境变量 PLUME_GMAIL_CLIENT_ID / PLUME_GMAIL_CLIENT_SECRET
// 2. 本地加密保存的设置项（含一次性钥匙串兼容迁移）
// 3. 数据目录 ~/.plume/oauth-google.json（兼容 GCP 导出的 installed 格式）
func (s *Store) LoadGoogleOAuthClient() (clientID, clientSecret string) {
	if id := strings.TrimSpace(os.Getenv("PLUME_GMAIL_CLIENT_ID")); id != "" {
		return id, strings.TrimSpace(os.Getenv("PLUME_GMAIL_CLIENT_SECRET"))
	}
	if raw, err := s.GetSecret("google-oauth-client"); err == nil && len(raw) > 0 {
		var f OAuthClientFile
		if json.Unmarshal(raw, &f) == nil {
			if id, sec := extractOAuthClient(f); id != "" {
				return id, sec
			}
		}
	}
	var f OAuthClientFile
	if err := s.LoadJSON("oauth-google.json", &f); err == nil {
		if id, sec := extractOAuthClient(f); id != "" {
			return id, sec
		}
	}
	return "", ""
}

// SaveGoogleOAuthClient 安全保存用户的 Google OAuth Client 配置。
func (s *Store) SaveGoogleOAuthClient(clientID, clientSecret string) error {
	payload, err := json.Marshal(OAuthClientFile{
		ClientID:     strings.TrimSpace(clientID),
		ClientSecret: strings.TrimSpace(clientSecret),
	})
	if err != nil {
		return err
	}
	return s.SetSecret("google-oauth-client", payload)
}

// LoadMicrosoftOAuthClient 按优先级加载 Microsoft Entra ID 公开客户端配置：
// 1. 环境变量 PLUME_OUTLOOK_CLIENT_ID / PLUME_OUTLOOK_TENANT
// 2. 本地加密保险箱保存的配置（microsoft-oauth-client）
// 3. 数据目录 oauth-microsoft.json
func (s *Store) LoadMicrosoftOAuthClient() (clientID, tenantID string) {
	envID := strings.TrimSpace(os.Getenv("PLUME_OUTLOOK_CLIENT_ID"))
	envTenant := strings.TrimSpace(os.Getenv("PLUME_OUTLOOK_TENANT"))
	if envID != "" {
		return envID, envTenant
	}
	if raw, err := s.GetSecret("microsoft-oauth-client"); err == nil && len(raw) > 0 {
		var f MicrosoftOAuthClientFile
		if json.Unmarshal(raw, &f) == nil {
			cid := strings.TrimSpace(f.ClientID)
			tid := strings.TrimSpace(f.TenantID)
			if envTenant != "" {
				tid = envTenant
			}
			if cid != "" || tid != "" {
				return cid, tid
			}
		}
	}
	var f MicrosoftOAuthClientFile
	if err := s.LoadJSON("oauth-microsoft.json", &f); err == nil {
		cid := strings.TrimSpace(f.ClientID)
		tid := strings.TrimSpace(f.TenantID)
		if envTenant != "" {
			tid = envTenant
		}
		if cid != "" || tid != "" {
			return cid, tid
		}
	}
	return "", envTenant
}

// SaveMicrosoftOAuthClient 将用户填写的 Microsoft Client ID 与可选租户安全加密保存到 vault.enc 供后续复用。
func (s *Store) SaveMicrosoftOAuthClient(clientID, tenantID string) error {
	cid := strings.TrimSpace(clientID)
	tid := strings.TrimSpace(tenantID)
	if cid == "" && tid == "" {
		return s.DeleteSecret("microsoft-oauth-client")
	}
	payload, err := json.Marshal(MicrosoftOAuthClientFile{
		ClientID: cid,
		TenantID: tid,
	})
	if err != nil {
		return err
	}
	return s.SetSecret("microsoft-oauth-client", payload)
}

func extractOAuthClient(f OAuthClientFile) (string, string) {
	if strings.TrimSpace(f.ClientID) != "" {
		return strings.TrimSpace(f.ClientID), strings.TrimSpace(f.ClientSecret)
	}
	if f.Installed != nil && strings.TrimSpace(f.Installed.ClientID) != "" {
		return strings.TrimSpace(f.Installed.ClientID), strings.TrimSpace(f.Installed.ClientSecret)
	}
	return "", ""
}
