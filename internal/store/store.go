package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const (
	secretServiceName = "com.kevinxc.plume"
	vaultFileName     = "vault.enc"
	vaultKeySalt      = "com.kevinxc.plume.vault.v1"
)

// AccountSignature 保存单个邮箱账号的独立邮件签名配置。
type AccountSignature struct {
	Enabled bool   `json:"enabled"`
	Text    string `json:"text,omitempty"`
}

// Prefs 保存用户外观、布局、阅读/撰写、同步与 AI 配置。
type Prefs struct {
	ThemeMode           string                      `json:"themeMode"` // "light" | "dark" | "system"
	SidebarWidth        float32                     `json:"sidebarWidth,omitempty"`
	ListWidth           float32                     `json:"listWidth,omitempty"`
	AggregatedSenders   map[string]bool             `json:"aggregatedSenders,omitempty"`
	AutoSyncMinutes     int                         `json:"autoSyncMinutes"` // 0 表示手动同步，默认 3
	PreferPlainText     bool                        `json:"preferPlainText,omitempty"`
	DemoDismissed       bool                        `json:"demoDismissed,omitempty"`
	ListDensity         string                      `json:"listDensity,omitempty"` // "comfortable" | "compact"
	GroupByThread       bool                        `json:"groupByThread"`
	MarkReadOnOpen      bool                        `json:"markReadOnOpen"`
	BlockRemoteImages   bool                        `json:"blockRemoteImages"`
	IncludeQuoteOnReply bool                        `json:"includeQuoteOnReply"`
	ConfirmBeforeSend   bool                        `json:"confirmBeforeSend"`
	SignatureEnabled    bool                        `json:"signatureEnabled"` // 旧版全局字段，保留用于兼容迁移
	SignatureText       string                      `json:"signatureText,omitempty"`
	AccountSignatures   map[string]AccountSignature `json:"accountSignatures,omitempty"`
	AIProvider          string                      `json:"aiProvider,omitempty"`
	AIBaseURL           string          `json:"aiBaseUrl,omitempty"`
	AIModel             string          `json:"aiModel,omitempty"`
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
	UpdatePolicy        string          `json:"updatePolicy,omitempty"` // "auto_download" | "check_only" | "manual"
	NotifyEnabled       bool            `json:"notifyEnabled"`
	NotifySystem        bool            `json:"notifySystem"`
	NotifyInAppPopup    bool            `json:"notifyInAppPopup"`
	NotifyPreview       bool            `json:"notifyPreview"`
	NotifySound         bool            `json:"notifySound"`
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

// Store 负责管理 ~/.plume 下的数据目录、配置原子写入、缓存和本地加密凭据保险箱。
type Store struct {
	mu              sync.Mutex
	rootDir         string
	memSecrets      map[string][]byte
	keychainChecked map[string]bool
}

// DefaultDir 返回默认主数据目录（优先 PLUME_DATA_DIR，其次 ~/.plume）。
func DefaultDir() string {
	if custom := strings.TrimSpace(os.Getenv("PLUME_DATA_DIR")); custom != "" {
		return custom
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ".plume"
	}
	return filepath.Join(home, ".plume")
}

// New 创建并初始化 Store 目录结构。
func New(rootDir string) (*Store, error) {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = DefaultDir()
	}
	for _, sub := range []string{"", "cache", "logs"} {
		dir := filepath.Join(rootDir, sub)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("创建数据目录失败 (%s): %w", dir, err)
		}
	}
	return &Store{
		rootDir:         rootDir,
		memSecrets:      map[string][]byte{},
		keychainChecked: map[string]bool{},
	}, nil
}

// RootDir 返回当前数据根目录。
func (s *Store) RootDir() string { return s.rootDir }

// LogPath 返回默认程序日志文件路径。
func (s *Store) LogPath() string { return filepath.Join(s.rootDir, "logs", "plume.log") }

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

// SaveJSONCompact 以紧凑 JSON（无缩进换行）落盘，用于大体积邮件缓存以降低序列化内存峰值与磁盘占用。
func (s *Store) SaveJSONCompact(relPath string, src any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return s.writeFileAtomicLocked(relPath, data)
}

// SaveBodyHTML 将大体积邮件 HTML 正文落盘至 cache/bodies/<hash>.html，避免常驻内存列表与主缓存 JSON 膨胀。
func (s *Store) SaveBodyHTML(msgID, html string) (string, error) {
	sum := sha256.Sum256([]byte(msgID))
	rel := filepath.Join("cache", "bodies", hex.EncodeToString(sum[:12])+".html")
	full := filepath.Join(s.rootDir, rel)
	s.mu.Lock()
	defer s.mu.Unlock()
	if fi, err := os.Stat(full); err == nil && fi.Size() == int64(len(html)) {
		return rel, nil
	}
	if err := s.writeFileAtomicLocked(rel, []byte(html)); err != nil {
		return "", err
	}
	return rel, nil
}

// LoadBodyHTML 按需从本地外置正文缓存读取大体积 HTML。
func (s *Store) LoadBodyHTML(relRef string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(relRef))
	if clean == "" || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(s.rootDir, clean))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ClearBodiesDir 删除全部外置大邮件 HTML 正文缓存。
func (s *Store) ClearBodiesDir() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return os.RemoveAll(filepath.Join(s.rootDir, "cache", "bodies"))
}

func (s *Store) saveJSONLocked(relPath string, src any) error {
	data, err := json.MarshalIndent(src, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFileAtomicLocked(relPath, data)
}

// writeFileAtomicLocked 通过临时文件 + 0600 权限 + 原子重命名落盘，避免写入中断破坏数据。
func (s *Store) writeFileAtomicLocked(relPath string, data []byte) error {
	full := filepath.Join(s.rootDir, relPath)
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
		SidebarWidth:        236,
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
		AIModel:             "deepseek-chat",
		SyncLimit:           50,
		AILanguage:          "auto",
		AIStyle:             "concise",
		AIAutoSummary:       false,
		NotifyEnabled:       true,
		NotifySystem:        true,
		NotifyInAppPopup:    true,
		NotifyPreview:       true,
		NotifySound:         true,
	}
	_ = s.LoadJSON("prefs.json", &p)
	if p.ThemeMode != "light" && p.ThemeMode != "dark" && p.ThemeMode != "system" {
		p.ThemeMode = "system"
	}
	if p.AggregatedSenders == nil {
		p.AggregatedSenders = map[string]bool{}
	}
	if p.SidebarWidth < 196 || p.SidebarWidth > 320 {
		p.SidebarWidth = 236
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
			p.AIModel = "deepseek-chat"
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
	return p
}

// SavePrefs 保存用户偏好设置。
func (s *Store) SavePrefs(p Prefs) error {
	return s.SaveJSON("prefs.json", p)
}

// deriveVaultKey 结合用户主目录、主机名、数据目录与固定应用盐派生 32 字节 AES-256 密钥。
func (s *Store) deriveVaultKey() []byte {
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	sum := sha256.Sum256([]byte(vaultKeySalt + "\x00" + home + "\x00" + host + "\x00" + s.rootDir))
	return sum[:]
}

// SetSecret 保存敏感凭据至内存缓存与本地 AES-256-GCM 加密保险箱（vault.enc，0600 权限）。
// 不再写入系统钥匙串，彻底避免 macOS ad-hoc 重编译后反复弹出钥匙串授权框。
func (s *Store) SetSecret(key string, val []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memSecrets == nil {
		s.memSecrets = map[string][]byte{}
	}
	cp := append([]byte(nil), val...)
	m, err := s.loadVaultMapLocked()
	if err != nil {
		m = map[string][]byte{}
	}
	m[key] = cp
	if err := s.saveVaultMapLocked(m); err != nil {
		return err
	}
	s.memSecrets[key] = cp
	return nil
}

// GetSecret 读取敏感凭据，依次检查：
// 1. 内存缓存 memSecrets；
// 2. 本地 AES-256-GCM 加密保险箱 vault.enc；
// 3. 旧版明文回退文件 secrets.json（命中后自动迁移至 vault.enc）；
// 4. 系统钥匙串一次性兼容迁移（成功后立刻写入 vault.enc，之后不再访问钥匙串）。
func (s *Store) GetSecret(key string) ([]byte, error) {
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

	// 兼容旧版明文 secrets.json，命中后迁移写入加密保险箱
	fallback := s.loadFallbackMapLocked()
	if raw, ok := fallback[key]; ok {
		cp := []byte(raw)
		m, err := s.loadVaultMapLocked()
		if err != nil {
			m = map[string][]byte{}
		}
		m[key] = cp
		if err := s.saveVaultMapLocked(m); err == nil {
			delete(fallback, key)
			if len(fallback) == 0 {
				_ = os.Remove(filepath.Join(s.rootDir, "secrets.json"))
			} else {
				_ = s.saveJSONLocked("secrets.json", fallback)
			}
		}
		s.memSecrets[key] = cp
		s.mu.Unlock()
		return append([]byte(nil), cp...), nil
	}

	if s.keychainChecked == nil {
		s.keychainChecked = map[string]bool{}
	}
	if s.keychainChecked[key] {
		s.mu.Unlock()
		return nil, os.ErrNotExist
	}
	s.keychainChecked[key] = true
	s.mu.Unlock()

	// 仅在本地均无该条目时尝试从系统钥匙串读取一次，用于平滑迁移历史账号
	if v, err := mygo.Secrets.Service(secretServiceName).Get(key); err == nil && len(v) > 0 {
		cp := append([]byte(nil), v...)
		s.mu.Lock()
		if s.memSecrets == nil {
			s.memSecrets = map[string][]byte{}
		}
		m, loadErr := s.loadVaultMapLocked()
		if loadErr != nil {
			m = map[string][]byte{}
		}
		m[key] = cp
		_ = s.saveVaultMapLocked(m)
		s.memSecrets[key] = cp
		s.mu.Unlock()
		return append([]byte(nil), cp...), nil
	}

	return nil, os.ErrNotExist
}

// DeleteSecret 从内存缓存、加密保险箱 vault.enc 与旧 secrets.json 中删除指定凭据（不主动触发钥匙串弹窗）。
func (s *Store) DeleteSecret(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.memSecrets != nil {
		delete(s.memSecrets, key)
	}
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

// loadVaultMapLocked 解密读取 vault.enc；文件不存在时返回空映射。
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
	block, err := aes.NewCipher(s.deriveVaultKey())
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

// saveVaultMapLocked 使用 AES-256-GCM 加密并原子写入 vault.enc（权限 0600）。
func (s *Store) saveVaultMapLocked(m map[string][]byte) error {
	plaintext, err := json.Marshal(m)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(s.deriveVaultKey())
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

func extractOAuthClient(f OAuthClientFile) (string, string) {
	if strings.TrimSpace(f.ClientID) != "" {
		return strings.TrimSpace(f.ClientID), strings.TrimSpace(f.ClientSecret)
	}
	if f.Installed != nil && strings.TrimSpace(f.Installed.ClientID) != "" {
		return strings.TrimSpace(f.Installed.ClientID), strings.TrimSpace(f.Installed.ClientSecret)
	}
	return "", ""
}
