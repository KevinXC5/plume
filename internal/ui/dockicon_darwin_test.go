//go:build darwin

package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHasBundleIconForExecutable(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()

	// 1. 包含 Assets.car 的正式 .app 包
	carApp := filepath.Join(tmp, "Car.app", "Contents")
	if err := os.MkdirAll(filepath.Join(carApp, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(carApp, "Resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(carApp, "Resources", "Assets.car"), []byte("car"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasBundleIconForExecutable(filepath.Join(carApp, "MacOS", "Plume")) {
		t.Fatalf("带 Assets.car 的 .app 应识别为具备原生包图标")
	}

	// 2. 仅包含 AppIcon.icns 的 .app 包
	icnsApp := filepath.Join(tmp, "Icns.app", "Contents")
	if err := os.MkdirAll(filepath.Join(icnsApp, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(icnsApp, "Resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(icnsApp, "Resources", "AppIcon.icns"), []byte("icns"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasBundleIconForExecutable(filepath.Join(icnsApp, "MacOS", "Plume")) {
		t.Fatalf("带 AppIcon.icns 的 .app 应识别为具备原生包图标")
	}

	// 3. 缺少图标资源的 .app 包
	emptyApp := filepath.Join(tmp, "Empty.app", "Contents")
	if err := os.MkdirAll(filepath.Join(emptyApp, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(emptyApp, "Resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if hasBundleIconForExecutable(filepath.Join(emptyApp, "MacOS", "Plume")) {
		t.Fatalf("无图标资源的 .app 不应识别为具备原生包图标")
	}

	// 4. 开发态裸二进制路径
	if hasBundleIconForExecutable(filepath.Join(tmp, "bin", "plume")) {
		t.Fatalf("裸二进制不应识别为具备原生包图标")
	}
}
