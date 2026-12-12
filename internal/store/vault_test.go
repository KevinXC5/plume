package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVaultSetGetAndLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}

	// 1. 构造旧版主机名派生密钥加密的 vault.enc
	legacyData, _ := json.Marshal(map[string][]byte{"legacy-key": []byte("legacy-secret-123")})
	block, err := aes.NewCipher(st.deriveLegacyVaultKey())
	if err != nil {
		t.Fatalf("aes.NewCipher failed: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("cipher.NewGCM failed: %v", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatalf("rand.Read failed: %v", err)
	}
	sealed := gcm.Seal(nonce, nonce, legacyData, nil)
	if err := os.WriteFile(filepath.Join(dir, vaultFileName), sealed, 0o600); err != nil {
		t.Fatalf("write legacy vault failed: %v", err)
	}

	// 2. 读取旧密钥应成功，并自动平滑升级生成独立随机主密钥 vault.key
	got, err := st.GetSecret("legacy-key")
	if err != nil || string(got) != "legacy-secret-123" {
		t.Fatalf("读取旧版保险箱凭据失败: got=%q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(dir, vaultKeyFileName)); err != nil {
		t.Fatalf("平滑迁移后应生成独立随机主密钥文件 %s: %v", vaultKeyFileName, err)
	}

	// 3. 重新实例化 Store 写入新凭据并验证原有旧凭据均完整可读
	st2, err := New(dir)
	if err != nil {
		t.Fatalf("store.New reload failed: %v", err)
	}
	if err := st2.SetSecret("new-key", []byte("new-secret-456")); err != nil {
		t.Fatalf("SetSecret failed: %v", err)
	}
	st3, err := New(dir)
	if err != nil {
		t.Fatalf("store.New reload2 failed: %v", err)
	}
	v1, err1 := st3.GetSecret("legacy-key")
	v2, err2 := st3.GetSecret("new-key")
	if err1 != nil || string(v1) != "legacy-secret-123" || err2 != nil || string(v2) != "new-secret-456" {
		t.Fatalf("重启后凭据读写不一致: v1=%q(%v) v2=%q(%v)", string(v1), err1, string(v2), err2)
	}
}

func TestVaultCorruptedNeverOverwritten(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir)
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	corruptBytes := []byte("corrupted-ciphertext-must-not-be-wiped")
	vaultPath := filepath.Join(dir, vaultFileName)
	if err := os.WriteFile(vaultPath, corruptBytes, 0o600); err != nil {
		t.Fatalf("write corrupt vault failed: %v", err)
	}

	err = st.SetSecret("another-key", []byte("secret"))
	if !errors.Is(err, ErrVaultCorrupted) {
		t.Fatalf("损坏保险箱调用 SetSecret 必须返回 ErrVaultCorrupted，实际 err=%v", err)
	}

	// 原 vault.enc 必须保持未被覆写清空
	after, err := os.ReadFile(vaultPath)
	if err != nil || string(after) != string(corruptBytes) {
		t.Fatalf("损坏保险箱原文件被意外覆写: after=%q err=%v", string(after), err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, vaultFileName+".corrupt.*.bak"))
	if len(matches) == 0 {
		t.Fatal("损坏保险箱应生成 .corrupt.*.bak 备份文件")
	}
}

func TestWriteFileAtomicRejectsPathTraversal(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("store.New failed: %v", err)
	}
	if err := st.SaveJSON("../escape.json", map[string]string{"a": "b"}); err == nil || !strings.Contains(err.Error(), "非法存储路径") {
		t.Fatalf("应拒绝路径穿越写入，实际 err=%v", err)
	}
}
