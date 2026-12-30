//go:build windows

package cliinstall

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	winEnvRegPath      = `Environment`
	winCmdShimFileName = "plume.cmd"
	winCmdShimMarker   = "rem plume-cli-shim"
	hwndBroadcast      = 0xffff
	wmSettingChange    = 0x001a
	smtoAbortIfHung    = 0x0002
)

var (
	user32DLL             = windows.NewLazySystemDLL("user32.dll")
	procSendMessageTimout = user32DLL.NewProc("SendMessageTimeoutW")
)

func installPlatform(opts Options) (Status, error) {
	exe := filepath.Clean(opts.ExecutablePath)
	dir := strings.TrimSpace(opts.TargetDir)
	if dir == "" {
		dir = filepath.Dir(exe)
	} else {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Status{}, fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}

	shimPath := filepath.Join(dir, winCmdShimFileName)
	changed := false

	var oldShim []byte
	prevPathOwned := false
	if fi, lerr := os.Lstat(shimPath); lerr == nil {
		if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
			return Status{}, fmt.Errorf("%s 为符号链接或目录，已跳过覆盖", shimPath)
		}
		raw, rerr := os.ReadFile(shimPath)
		if rerr != nil {
			return Status{}, fmt.Errorf("读取已有 %s 失败: %w", shimPath, rerr)
		}
		if !isOwnWindowsShim(string(raw), exe) {
			return Status{}, fmt.Errorf("%s 已存在且不是 Plume 命令行脚本，已跳过覆盖", shimPath)
		}
		oldShim = raw
		prevPathOwned = windowsShimOwnsPATH(string(raw))
	} else if !os.IsNotExist(lerr) {
		return Status{}, fmt.Errorf("检查 %s 失败: %w", shimPath, lerr)
	}

	pathAdded, err := ensureWindowsUserPATH(dir)
	if err != nil {
		wantShim := buildWindowsCmdShim(dir, exe, prevPathOwned)
		if len(oldShim) == 0 || string(oldShim) != wantShim {
			_ = os.WriteFile(shimPath, []byte(wantShim), 0o644)
			changed = true
		}
		return Status{
			Installed:  true,
			LinkPath:   shimPath,
			TargetPath: exe,
			InPATH:     false,
			Changed:    changed,
			Detail:     fmt.Sprintf("%s（更新用户 PATH 失败: %v）", shimPath, err),
		}, err
	}
	pathOwned := prevPathOwned || pathAdded
	wantShim := buildWindowsCmdShim(dir, exe, pathOwned)
	if len(oldShim) == 0 || string(oldShim) != wantShim {
		if werr := os.WriteFile(shimPath, []byte(wantShim), 0o644); werr != nil {
			return Status{}, fmt.Errorf("写入 %s 失败: %w", shimPath, werr)
		}
		changed = true
	}
	if pathAdded {
		changed = true
		broadcastEnvironmentChange()
	}

	return Status{
		Installed:  true,
		LinkPath:   shimPath,
		TargetPath: exe,
		InPATH:     true,
		Changed:    changed,
		Detail:     shimPath,
	}, nil
}

func uninstallPlatform(opts Options) (Status, error) {
	exe := strings.TrimSpace(opts.ExecutablePath)
	if exe != "" {
		exe = filepath.Clean(exe)
	}
	var candidates []string
	seen := map[string]struct{}{}
	addShim := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		candidates = append(candidates, clean)
	}

	if rec := strings.TrimSpace(opts.RecordedLinkPath); rec != "" {
		addShim(rec)
	}
	if dir := strings.TrimSpace(opts.TargetDir); dir != "" {
		addShim(filepath.Join(dir, winCmdShimFileName))
	}
	if exe != "" {
		addShim(filepath.Join(filepath.Dir(exe), winCmdShimFileName))
	}

	removed := false
	var removedPath string
	for _, shimPath := range candidates {
		fi, lerr := os.Lstat(shimPath)
		if lerr != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
			continue
		}
		raw, err := os.ReadFile(shimPath)
		if err != nil {
			continue
		}
		content := string(raw)
		if !isOwnWindowsShim(content, exe) {
			continue
		}
		ownsPath := windowsShimOwnsPATH(content)
		if err := os.Remove(shimPath); err != nil && !os.IsNotExist(err) {
			return Status{}, fmt.Errorf("移除 %s 失败: %w", shimPath, err)
		}
		removed = true
		if removedPath == "" {
			removedPath = shimPath
		}
		// 仅移除明确由 Plume 添加的用户 PATH 项，避免误删用户原本的共享工具目录
		if ownsPath {
			if pathRemoved, rerr := removeWindowsUserPATH(filepath.Dir(shimPath)); rerr == nil && pathRemoved {
				broadcastEnvironmentChange()
			}
		}
	}

	if !removed {
		return Status{
			Installed: false,
			Removed:   false,
			Changed:   false,
			Detail:    "未检测到需要移除的 plume.cmd",
		}, nil
	}
	return Status{
		Installed: false,
		LinkPath:  removedPath,
		Removed:   true,
		Changed:   true,
		Detail:    "已移除命令行入口：" + removedPath,
	}, nil
}

func detectPlatform(opts Options) Status {
	exe := strings.TrimSpace(opts.ExecutablePath)
	if exe != "" {
		exe = filepath.Clean(exe)
	}
	shimPath := strings.TrimSpace(opts.RecordedLinkPath)
	if shimPath == "" {
		dir := strings.TrimSpace(opts.TargetDir)
		if dir == "" && exe != "" {
			dir = filepath.Dir(exe)
		}
		if dir != "" {
			shimPath = filepath.Join(dir, winCmdShimFileName)
		}
	}
	if shimPath == "" {
		return Status{Installed: false, Detail: "未安装 plume 命令行入口"}
	}
	if fi, lerr := os.Lstat(shimPath); lerr != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
		return Status{
			Installed: false,
			Detail:    "未安装 plume 命令行入口",
		}
	}
	raw, err := os.ReadFile(shimPath)
	if err != nil || !isOwnWindowsShim(string(raw), exe) {
		return Status{
			Installed: false,
			Detail:    "未安装 plume 命令行入口",
		}
	}
	dir := filepath.Dir(shimPath)
	userPath := readWindowsUserPATH()
	inPath := pathListContainsDir(userPath, dir) || pathListContainsDir(os.Getenv("PATH"), dir)
	detail := shimPath
	if !inPath {
		detail = fmt.Sprintf("%s（尚未加入用户 PATH）", shimPath)
	}
	return Status{
		Installed:  true,
		LinkPath:   shimPath,
		TargetPath: exe,
		InPATH:     inPath,
		Detail:     detail,
	}
}

const winCmdShimPathOwnedMarker = "REM plume-path-added=1"

func escapeCmdPercent(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

func buildWindowsCmdShim(shimDir, exePath string, pathOwned bool) string {
	var b strings.Builder
	b.WriteString("@echo off\r\n")
	b.WriteString(winCmdShimMarker + "\r\n")
	if pathOwned {
		b.WriteString(winCmdShimPathOwnedMarker + "\r\n")
	}
	if strings.EqualFold(filepath.Clean(shimDir), filepath.Clean(filepath.Dir(exePath))) {
		fmt.Fprintf(&b, "\"%%~dp0%s\" %%*\r\n", escapeCmdPercent(filepath.Base(exePath)))
	} else {
		fmt.Fprintf(&b, "\"%s\" %%*\r\n", escapeCmdPercent(exePath))
	}
	return b.String()
}

func windowsShimOwnsPATH(content string) bool {
	return strings.Contains(strings.ToLower(content), strings.ToLower(winCmdShimPathOwnedMarker))
}

func isOwnWindowsShim(content, exePath string) bool {
	low := strings.ToLower(content)
	if strings.Contains(low, strings.ToLower(winCmdShimMarker)) {
		return true
	}
	lines := 0
	for _, line := range strings.Split(strings.ReplaceAll(low, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines++
		}
	}
	if lines <= 4 && strings.HasPrefix(strings.TrimSpace(low), "@echo off") && strings.Contains(low, "%*") {
		if strings.Contains(low, "plume.exe") {
			return true
		}
		if exePath != "" && strings.Contains(low, strings.ToLower(filepath.Base(exePath))) && strings.Contains(low, "plume") {
			return true
		}
	}
	return false
}

func readWindowsUserPATH() string {
	key, err := registry.OpenKey(registry.CURRENT_USER, winEnvRegPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	val, _, err := key.GetStringValue("Path")
	if err != nil {
		return ""
	}
	return val
}

func ensureWindowsUserPATH(dir string) (bool, error) {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, winEnvRegPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()

	cur, valType, err := key.GetStringValue("Path")
	if err != nil && err != registry.ErrNotExist {
		return false, err
	}
	if pathListContainsDir(cur, dir) {
		return false, nil
	}

	trimmed := strings.TrimRight(cur, "; ")
	next := dir
	if trimmed != "" {
		next = trimmed + ";" + dir
	}

	if valType == registry.SZ && !strings.Contains(next, "%") {
		if err := key.SetStringValue("Path", next); err != nil {
			return false, err
		}
	} else {
		if err := key.SetExpandStringValue("Path", next); err != nil {
			return false, err
		}
	}
	return true, nil
}

func removeWindowsUserPATH(dir string) (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, winEnvRegPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()

	cur, valType, err := key.GetStringValue("Path")
	if err != nil {
		return false, err
	}
	want := normalizePathEntry(dir)
	var kept []string
	removed := false
	for _, entry := range filepath.SplitList(cur) {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		if normalizePathEntry(entry) == want {
			removed = true
			continue
		}
		kept = append(kept, entry)
	}
	if !removed {
		return false, nil
	}
	next := strings.Join(kept, ";")
	if valType == registry.SZ && !strings.Contains(next, "%") {
		if err := key.SetStringValue("Path", next); err != nil {
			return false, err
		}
	} else {
		if err := key.SetExpandStringValue("Path", next); err != nil {
			return false, err
		}
	}
	return true, nil
}

func broadcastEnvironmentChange() {
	envPtr, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	var result uintptr
	_, _, _ = procSendMessageTimout.Call(
		uintptr(hwndBroadcast),
		uintptr(wmSettingChange),
		0,
		uintptr(unsafe.Pointer(envPtr)),
		uintptr(smtoAbortIfHung),
		500,
		uintptr(unsafe.Pointer(&result)),
	)
}
