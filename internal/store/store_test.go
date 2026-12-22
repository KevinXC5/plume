package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStoreCustomAndEnvDirectories(t *testing.T) {
	tmp := t.TempDir()
	st, err := New(tmp)
	if err != nil {
		t.Fatalf("New(tmp) failed: %v", err)
	}
	if st.RootDir() != tmp {
		t.Fatalf("RootDir=%q want %q", st.RootDir(), tmp)
	}
	if st.CacheDir() != filepath.Join(tmp, "cache") {
		t.Fatalf("CacheDir=%q want %q", st.CacheDir(), filepath.Join(tmp, "cache"))
	}
	if st.LogsDir() != filepath.Join(tmp, "logs") {
		t.Fatalf("LogsDir=%q want %q", st.LogsDir(), filepath.Join(tmp, "logs"))
	}
	if st.MailDBPath() != filepath.Join(tmp, "cache", "mail.db") {
		t.Fatalf("MailDBPath=%q", st.MailDBPath())
	}
	if st.PartsDir() != filepath.Join(tmp, "cache", "parts") {
		t.Fatalf("PartsDir=%q", st.PartsDir())
	}
	if st.AttachmentsDir() != filepath.Join(tmp, "cache", "attachments") {
		t.Fatalf("AttachmentsDir=%q", st.AttachmentsDir())
	}

	// 验证附件预览缓存目录清理
	attFile := filepath.Join(st.AttachmentsDir(), "abc", "demo.pdf")
	if err := os.MkdirAll(filepath.Dir(attFile), 0o700); err != nil {
		t.Fatalf("mkdir att failed: %v", err)
	}
	if err := os.WriteFile(attFile, []byte("pdf"), 0o600); err != nil {
		t.Fatalf("write att failed: %v", err)
	}
	if err := st.ClearAttachmentsDir(); err != nil {
		t.Fatalf("ClearAttachmentsDir failed: %v", err)
	}
	if _, err := os.Stat(st.AttachmentsDir()); !os.IsNotExist(err) {
		t.Fatalf("expected attachments dir removed, err=%v", err)
	}

	// 验证环境变量 PLUME_DATA_DIR 收口
	envTmp := t.TempDir()
	t.Setenv("PLUME_DATA_DIR", envTmp)
	stEnv, err := New("")
	if err != nil {
		t.Fatalf("New('') with PLUME_DATA_DIR failed: %v", err)
	}
	if stEnv.RootDir() != envTmp || stEnv.CacheDir() != filepath.Join(envTmp, "cache") || stEnv.LogsDir() != filepath.Join(envTmp, "logs") {
		t.Fatalf("unexpected env paths: root=%q cache=%q logs=%q", stEnv.RootDir(), stEnv.CacheDir(), stEnv.LogsDir())
	}
}

func TestStorePlatformStandardDirectories(t *testing.T) {
	t.Setenv("PLUME_DATA_DIR", "")
	cfg := DefaultDir()
	cache := DefaultCacheDir()
	logs := DefaultLogsDir()

	if filepath.Base(cfg) != appDirName || filepath.Base(cache) != appDirName {
		t.Fatalf("expected app dir name %q: cfg=%q cache=%q", appDirName, cfg, cache)
	}
	if runtime.GOOS == "darwin" {
		if !strings.Contains(cfg, filepath.Join("Library", "Application Support", appDirName)) {
			t.Fatalf("macOS config dir should be under Application Support, got %q", cfg)
		}
		if !strings.Contains(cache, filepath.Join("Library", "Caches", appDirName)) {
			t.Fatalf("macOS cache dir should be under Library/Caches, got %q", cache)
		}
		if !strings.Contains(logs, filepath.Join("Library", "Logs", appDirName)) {
			t.Fatalf("macOS logs dir should be under Library/Logs, got %q", logs)
		}
	}
}

func TestStoreProxyPrefsAndEncryptedPassword(t *testing.T) {
	tmp := t.TempDir()
	st, err := New(tmp)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// 1. 兼容旧版 prefs.json（不含任何 proxy 字段）：默认 system + BypassDomestic=true
	legacyJSON := `{"themeMode":"light","autoSyncMinutes":5}`
	if err := os.WriteFile(filepath.Join(tmp, "prefs.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := st.LoadPrefs()
	if loaded.ProxyMode != "system" {
		t.Fatalf("旧配置默认代理模式应为 system，实际=%q", loaded.ProxyMode)
	}
	if !loaded.EffectiveProxyBypassDomestic() {
		t.Fatal("旧配置默认应开启国内邮箱直连优先")
	}

	// 2. 保存自定义代理 + 加密密码（即使地址意外带账密也不得落明文到 prefs.json）
	loaded.ProxyMode = "custom"
	loaded.ProxyAddress = "socks5://alice:InlineSecret999@127.0.0.1:7891"
	loaded.ProxyUsername = "alice"
	loaded.ProxyBypassDomestic = BoolPtr(false)
	if err := st.SavePrefs(loaded); err != nil {
		t.Fatalf("SavePrefs failed: %v", err)
	}
	if err := st.SaveProxyPassword("VaultSecretPass!@#"); err != nil {
		t.Fatalf("SaveProxyPassword failed: %v", err)
	}

	rawPrefs, err := os.ReadFile(filepath.Join(tmp, "prefs.json"))
	if err != nil {
		t.Fatalf("读取 prefs.json 失败: %v", err)
	}
	prefsStr := string(rawPrefs)
	if strings.Contains(prefsStr, "InlineSecret999") || strings.Contains(prefsStr, "VaultSecretPass!@#") {
		t.Fatalf("prefs.json 严禁出现明文代理密码: %s", prefsStr)
	}

	// 3. 模拟重启重新加载 Store，验证加密保险箱与偏好设置正确还原
	st2, err := New(tmp)
	if err != nil {
		t.Fatalf("reopen store failed: %v", err)
	}
	reloaded := st2.LoadPrefs()
	if reloaded.ProxyMode != "custom" || reloaded.ProxyAddress != "socks5://127.0.0.1:7891" || reloaded.ProxyUsername != "alice" {
		t.Fatalf("重启后代理配置还原异常: %+v", reloaded)
	}
	if reloaded.EffectiveProxyBypassDomestic() {
		t.Fatal("显式关闭国内直连优先后应保持 false")
	}
	if gotPwd := st2.LoadProxyPassword(); gotPwd != "VaultSecretPass!@#" {
		t.Fatalf("重启后保险箱代理密码还原失败: got=%q", gotPwd)
	}

	// 4. 清除代理密码
	if err := st2.ClearProxyPassword(); err != nil {
		t.Fatalf("ClearProxyPassword failed: %v", err)
	}
	if gotPwd := st2.LoadProxyPassword(); gotPwd != "" {
		t.Fatalf("清除后密码应为空，实际=%q", gotPwd)
	}
}

func TestStoreMicrosoftOAuthClientEncryptedReuseAndEnvOverride(t *testing.T) {
	t.Setenv("PLUME_OUTLOOK_CLIENT_ID", "")
	t.Setenv("PLUME_OUTLOOK_TENANT", "")

	tmp := t.TempDir()
	st, err := New(tmp)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	const sampleID = "12345678-aaaa-bbbb-cccc-1234567890ab"
	if err := st.SaveMicrosoftOAuthClient(sampleID, "organizations"); err != nil {
		t.Fatalf("SaveMicrosoftOAuthClient failed: %v", err)
	}
	rawVault, err := os.ReadFile(filepath.Join(tmp, vaultFileName))
	if err != nil {
		t.Fatalf("读取 vault.enc 失败: %v", err)
	}
	if strings.Contains(string(rawVault), sampleID) {
		t.Fatal("vault.enc 不应包含明文 Client ID")
	}

	// 模拟重启重新加载
	st2, err := New(tmp)
	if err != nil {
		t.Fatalf("reopen store failed: %v", err)
	}
	gotID, gotTenant := st2.LoadMicrosoftOAuthClient()
	if gotID != sampleID || gotTenant != "organizations" {
		t.Fatalf("重启后读取微软 OAuth 配置失败: id=%q tenant=%q", gotID, gotTenant)
	}

	// 环境变量优先级高于本地保存配置
	t.Setenv("PLUME_OUTLOOK_CLIENT_ID", "env-override-client-id")
	t.Setenv("PLUME_OUTLOOK_TENANT", "consumers")
	gotID, gotTenant = st2.LoadMicrosoftOAuthClient()
	if gotID != "env-override-client-id" || gotTenant != "consumers" {
		t.Fatalf("环境变量覆盖未生效: id=%q tenant=%q", gotID, gotTenant)
	}
}
