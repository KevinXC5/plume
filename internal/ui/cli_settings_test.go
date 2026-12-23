package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	myui "github.com/egoist/mygo/ui"

	"github.com/KevinXC5/plume/internal/cliinstall"
	"github.com/KevinXC5/plume/internal/control"
	"github.com/KevinXC5/plume/internal/mail"
	"github.com/KevinXC5/plume/internal/store"
)

func TestCLIAccessDefaultOffLifecycleAndSymlinkCleanup(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.New(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	model := NewMailModel(eng, false)
	defer model.StopCLIControl()

	fakeBinDir := filepath.Join(tmp, "bin")
	fakeExe := filepath.Join(tmp, "Plume.app", "Contents", "MacOS", "Plume")
	if err := os.MkdirAll(filepath.Dir(fakeExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fakeBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	model.cliHooks = &cliRuntimeHooks{
		exePath: func() string { return fakeExe },
		install: func(opts cliinstall.Options) (cliinstall.Status, error) {
			opts.CandidateDirs = []string{fakeBinDir}
			opts.EnvPATH = fakeBinDir
			opts.HomeDir = tmp
			return cliinstall.Install(opts)
		},
		uninstall: func(opts cliinstall.Options) (cliinstall.Status, error) {
			opts.CandidateDirs = []string{fakeBinDir}
			opts.EnvPATH = fakeBinDir
			opts.HomeDir = tmp
			return cliinstall.Uninstall(opts)
		},
		detect: func(opts cliinstall.Options) cliinstall.Status {
			opts.CandidateDirs = []string{fakeBinDir}
			opts.EnvPATH = fakeBinDir
			opts.HomeDir = tmp
			return cliinstall.Detect(opts)
		},
	}

	// 1. 默认必须关闭：不监听端口、不写 plume.run.json、不建软链
	if got := model.cliAccessMode.Peek(); got != store.CLIAccessOff {
		t.Fatalf("default cliAccessMode = %q, want off", got)
	}
	model.StartCLIIfEnabled()
	if _, err := os.Stat(st.ControlRuntimePath()); !os.IsNotExist(err) {
		t.Fatalf("plume.run.json must not exist when cli is off, err=%v", err)
	}
	linkPath := filepath.Join(fakeBinDir, cliinstall.CommandName)
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("symlink must not exist when cli is off, err=%v", err)
	}

	// 2. 开启仅读取与同步：启动服务、写入 plume.run.json、创建软链
	model.SetCLIAccessMode(store.CLIAccessReadOnly)
	if got := model.cliAccessMode.Peek(); got != store.CLIAccessReadOnly {
		t.Fatalf("cliAccessMode = %q, want readonly", got)
	}
	if _, err := os.Stat(st.ControlRuntimePath()); err != nil {
		t.Fatalf("expected plume.run.json created: %v", err)
	}
	if _, err := os.Lstat(linkPath); err != nil {
		t.Fatalf("expected symlink created at %s: %v", linkPath, err)
	}
	cli, err := control.Discover(st.ControlRuntimePath(), "")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	status, err := cli.Status(context.Background())
	if err != nil || status.Mode != store.CLIAccessReadOnly {
		t.Fatalf("unexpected status: %+v err=%v", status, err)
	}

	// 3. 热切换为允许整理与建规则
	model.SetCLIAccessMode(store.CLIAccessOrganize)
	status, err = cli.Status(context.Background())
	if err != nil || status.Mode != store.CLIAccessOrganize {
		t.Fatalf("expected organize mode after hot switch, got %+v err=%v", status, err)
	}

	// 4. 切回关闭：立即停服、删 plume.run.json、移除软链
	model.SetCLIAccessMode(store.CLIAccessOff)
	if _, err := os.Stat(st.ControlRuntimePath()); !os.IsNotExist(err) {
		t.Fatalf("expected plume.run.json removed on off, err=%v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected symlink removed on off, err=%v", err)
	}
	if prefs := st.LoadPrefs(); prefs.CLIAccessMode != store.CLIAccessOff || prefs.CLILinkPath != "" {
		t.Fatalf("expected persisted prefs cleared, got mode=%q link=%q", prefs.CLIAccessMode, prefs.CLILinkPath)
	}
}

func TestSettingsAICLIPaneSignalCompliance(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng, err := mail.NewEngine(st)
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	model := NewMailModel(eng, false)
	defer model.StopCLIControl()
	model.OpenSettingsTab("ai")
	model.aiSettingsSubTab.Set("cli")

	tester := myui.NewTester(BuildAppView(model), 1200, 820)
	defer tester.Close()
	tester.Advance(400 * time.Millisecond)

	if len(tester.Untracked()) > 0 {
		t.Fatalf("Untracked signals: %v", tester.Untracked())
	}
	if len(tester.StaticEffects()) > 0 {
		t.Fatalf("StaticEffects: %v", tester.StaticEffects())
	}
	if len(tester.OwnedWrites()) > 0 {
		t.Fatalf("OwnedWrites: %v", tester.OwnedWrites())
	}
	if len(tester.StoreWrites()) > 0 {
		t.Fatalf("StoreWrites: %v", tester.StoreWrites())
	}
}
