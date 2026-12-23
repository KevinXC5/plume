package cliinstall

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestShouldAutoInstall(t *testing.T) {
	cases := []struct {
		name string
		path string
		goos string
		want bool
	}{
		{"macOS Applications bundle", "/Applications/Plume.app/Contents/MacOS/Plume", "darwin", true},
		{"macOS user Applications bundle", "/Users/alice/Applications/Plume.app/Contents/MacOS/Plume", "darwin", true},
		{"macOS mounted DMG skipped", "/Volumes/Plume/Plume.app/Contents/MacOS/Plume", "darwin", false},
		{"macOS go run temp skipped", "/var/folders/xx/go-build123/b001/exe/plume", "darwin", false},
		{"macOS plain binary skipped", "/Users/alice/src/plume/bin/plume", "darwin", false},
		{"macOS tmp skipped", "/tmp/plume-test/Plume.app/Contents/MacOS/Plume", "darwin", false},
		{"windows installed exe", `C:\Users\alice\AppData\Local\Programs\Plume\Plume.exe`, "windows", true},
		{"windows go-build skipped", `C:\Users\alice\AppData\Local\Temp\go-build123\b001\exe\plume.exe`, "windows", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldAutoInstallForOS(tc.path, tc.goos); got != tc.want {
				t.Fatalf("shouldAutoInstallForOS(%q, %q) = %v, want %v", tc.path, tc.goos, got, tc.want)
			}
		})
	}
}

func TestUnixInstallDetectUninstallAndConflictProtection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix symlink test")
	}

	tmp := t.TempDir()
	appExe := filepath.Join(tmp, "Plume.app", "Contents", "MacOS", "Plume")
	if err := os.MkdirAll(filepath.Dir(appExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		ExecutablePath: appExe,
		CandidateDirs:  []string{binDir},
		EnvPATH:        binDir,
		HomeDir:        tmp,
	}

	// 初始未安装
	if st := Detect(opts); st.Installed {
		t.Fatalf("expected not installed initially, got %+v", st)
	}

	// 显式安装
	st, err := Install(opts)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !st.Installed || !st.InPATH || !st.Changed {
		t.Fatalf("unexpected install status: %+v", st)
	}
	wantLink := filepath.Join(binDir, CommandName)
	if st.LinkPath != wantLink {
		t.Fatalf("LinkPath = %q, want %q", st.LinkPath, wantLink)
	}

	// 再次检测应命中
	det := Detect(opts)
	if !det.Installed || det.LinkPath != wantLink {
		t.Fatalf("unexpected detect status: %+v", det)
	}

	// 关闭时安全移除
	unSt, err := Uninstall(Options{
		ExecutablePath:   appExe,
		RecordedLinkPath: st.LinkPath,
		CandidateDirs:    []string{binDir},
		EnvPATH:          binDir,
		HomeDir:          tmp,
	})
	if err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if unSt.Installed || !unSt.Removed {
		t.Fatalf("unexpected uninstall status: %+v", unSt)
	}
	if _, err := os.Lstat(wantLink); !os.IsNotExist(err) {
		t.Fatalf("expected symlink removed, lstat err=%v", err)
	}

	// 冲突保护：若存在指向第三方工具的软链，Install 不可覆盖且 Uninstall 不可误删
	otherExe := filepath.Join(tmp, "other-tool")
	if err := os.WriteFile(otherExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherExe, wantLink); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(Options{
		ExecutablePath: appExe,
		TargetDir:      binDir,
		EnvPATH:        binDir,
		HomeDir:        tmp,
	}); err == nil {
		t.Fatalf("expected Install to refuse overwriting third-party symlink")
	}

	unOther, err := Uninstall(opts)
	if err != nil {
		t.Fatalf("Uninstall on third-party symlink failed: %v", err)
	}
	if unOther.Removed {
		t.Fatalf("Uninstall must not remove third-party symlink")
	}
	if _, err := os.Lstat(wantLink); err != nil {
		t.Fatalf("third-party symlink should remain intact: %v", err)
	}
}
