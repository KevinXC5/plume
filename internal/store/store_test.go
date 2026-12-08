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
