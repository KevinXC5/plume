//go:build !windows

package cliinstall

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func installPlatform(opts Options) (Status, error) {
	exe := filepath.Clean(opts.ExecutablePath)
	home := resolveHomeDir(opts.HomeDir)
	envPATH := resolveEffectivePATH(opts.EnvPATH, home)

	// 显式指定目录时直接在该目录安装
	if dir := expandHome(strings.TrimSpace(opts.TargetDir), home); dir != "" {
		linkPath, changed, err := ensureSymlinkInDir(dir, exe, true)
		if err != nil {
			return Status{}, err
		}
		inPath := pathListContainsDir(envPATH, dir)
		return Status{
			Installed:  true,
			LinkPath:   linkPath,
			TargetPath: exe,
			InPATH:     inPath,
			Changed:    changed,
			Detail:     formatUnixDetail(linkPath, inPath),
		}, nil
	}

	candidates := opts.CandidateDirs
	if len(candidates) == 0 {
		candidates = defaultUnixCandidateDirs(home, envPATH)
	}

	// 第一轮：若已有指向 Plume 的旧软链（含断链），优先原地更新，避免多处残留重复链接
	for _, dir := range candidates {
		linkPath := filepath.Join(dir, CommandName)
		if !isExistingOwnSymlink(linkPath, exe) || !isDirWritable(dir) {
			continue
		}
		updatedPath, changed, err := ensureSymlinkInDir(dir, exe, false)
		if err == nil {
			inPath := pathListContainsDir(envPATH, dir)
			return Status{
				Installed:  true,
				LinkPath:   updatedPath,
				TargetPath: exe,
				InPATH:     inPath,
				Changed:    changed,
				Detail:     formatUnixDetail(updatedPath, inPath),
			}, nil
		}
	}

	// 第二轮：选择第一个已存在且当前用户可写、且不存在非己方冲突文件的标准 PATH 目录
	for _, dir := range candidates {
		if !isExistingDir(dir) || !isDirWritable(dir) {
			continue
		}
		linkPath, changed, err := ensureSymlinkInDir(dir, exe, false)
		if err == nil {
			inPath := pathListContainsDir(envPATH, dir)
			return Status{
				Installed:  true,
				LinkPath:   linkPath,
				TargetPath: exe,
				InPATH:     inPath,
				Changed:    changed,
				Detail:     formatUnixDetail(linkPath, inPath),
			}, nil
		}
	}

	// 第三轮兜底：若系统标准目录均不可写，自动创建用户级 ~/.local/bin 并建立软链
	fallbackDir := ""
	if len(opts.CandidateDirs) > 0 {
		fallbackDir = opts.CandidateDirs[len(opts.CandidateDirs)-1]
	} else if home != "" {
		fallbackDir = filepath.Join(home, ".local", "bin")
	}
	if fallbackDir == "" {
		return Status{}, errors.New("未找到可写的 PATH 目录以安装 plume 命令行软链")
	}
	linkPath, changed, err := ensureSymlinkInDir(fallbackDir, exe, true)
	if err != nil {
		return Status{}, err
	}
	inPath := pathListContainsDir(envPATH, fallbackDir)
	return Status{
		Installed:  true,
		LinkPath:   linkPath,
		TargetPath: exe,
		InPATH:     inPath,
		Changed:    changed,
		Detail:     formatUnixDetail(linkPath, inPath),
	}, nil
}

func uninstallPlatform(opts Options) (Status, error) {
	exe := strings.TrimSpace(opts.ExecutablePath)
	if exe != "" {
		exe = filepath.Clean(exe)
	}
	home := resolveHomeDir(opts.HomeDir)
	envPATH := resolveEffectivePATH(opts.EnvPATH, home)

	var paths []string
	seen := map[string]struct{}{}
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		clean := filepath.Clean(expandHome(p, home))
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		paths = append(paths, clean)
	}

	if rec := strings.TrimSpace(opts.RecordedLinkPath); rec != "" {
		addPath(rec)
	}
	if dir := strings.TrimSpace(opts.TargetDir); dir != "" {
		addPath(filepath.Join(expandHome(dir, home), CommandName))
	}
	candidates := opts.CandidateDirs
	if len(candidates) == 0 {
		candidates = defaultUnixCandidateDirs(home, envPATH)
	}
	for _, dir := range candidates {
		addPath(filepath.Join(dir, CommandName))
	}

	var removedPaths []string
	var firstErr error
	for _, linkPath := range paths {
		if !isExistingOwnSymlink(linkPath, exe) {
			continue
		}
		if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
			if firstErr == nil {
				firstErr = fmt.Errorf("移除软链 %s 失败: %w", linkPath, err)
			}
			continue
		}
		removedPaths = append(removedPaths, linkPath)
	}

	if firstErr != nil {
		return Status{
			Installed: len(removedPaths) == 0,
			Removed:   len(removedPaths) > 0,
			Changed:   len(removedPaths) > 0,
			Detail:    firstErr.Error(),
		}, firstErr
	}
	if len(removedPaths) == 0 {
		return Status{
			Installed: false,
			Removed:   false,
			Changed:   false,
			Detail:    "未检测到需要移除的 plume 软链",
		}, nil
	}
	return Status{
		Installed: false,
		LinkPath:  removedPaths[0],
		Removed:   true,
		Changed:   true,
		Detail:    "已移除软链：" + strings.Join(removedPaths, ", "),
	}, nil
}

func detectPlatform(opts Options) Status {
	exe := strings.TrimSpace(opts.ExecutablePath)
	if exe != "" {
		exe = filepath.Clean(exe)
	}
	home := resolveHomeDir(opts.HomeDir)
	envPATH := resolveEffectivePATH(opts.EnvPATH, home)
	candidates := opts.CandidateDirs
	if len(candidates) == 0 {
		candidates = defaultUnixCandidateDirs(home, envPATH)
	}

	checkLink := func(linkPath, dir string) (Status, bool) {
		target, err := os.Readlink(linkPath)
		if err != nil {
			return Status{}, false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Clean(filepath.Join(filepath.Dir(linkPath), target))
		}
		if (exe != "" && filepath.Clean(target) == exe) || isOwnTargetPath(target) {
			inPath := pathListContainsDir(envPATH, dir)
			return Status{
				Installed:  true,
				LinkPath:   linkPath,
				TargetPath: target,
				InPATH:     inPath,
				Detail:     formatUnixDetail(linkPath, inPath),
			}, true
		}
		return Status{}, false
	}

	if rec := strings.TrimSpace(opts.RecordedLinkPath); rec != "" {
		clean := filepath.Clean(expandHome(rec, home))
		if st, ok := checkLink(clean, filepath.Dir(clean)); ok {
			return st
		}
	}
	for _, dir := range candidates {
		linkPath := filepath.Join(dir, CommandName)
		if st, ok := checkLink(linkPath, dir); ok {
			return st
		}
	}
	return Status{
		Installed: false,
		Detail:    "未安装 plume 命令行软链",
	}
}

func defaultUnixCandidateDirs(home, envPATH string) []string {
	var raw []string
	if runtime.GOOS == "darwin" {
		raw = append(raw, "/usr/local/bin", "/opt/homebrew/bin")
	}
	if home != "" {
		raw = append(raw, filepath.Join(home, ".local", "bin"), filepath.Join(home, "bin"))
	}
	if runtime.GOOS != "darwin" {
		raw = append(raw, "/usr/local/bin")
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, d := range raw {
		clean := filepath.Clean(d)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}

	if home != "" && envPATH != "" {
		homePrefix := filepath.Clean(home) + string(os.PathSeparator)
		for _, entry := range filepath.SplitList(envPATH) {
			clean := filepath.Clean(strings.TrimSpace(entry))
			if !strings.HasPrefix(clean, homePrefix) {
				continue
			}
			if _, ok := seen[clean]; ok {
				continue
			}
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

func resolveEffectivePATH(override, home string) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	parts := filepath.SplitList(os.Getenv("PATH"))
	if runtime.GOOS == "darwin" {
		if data, err := os.ReadFile("/etc/paths"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
		}
		if entries, err := os.ReadDir("/etc/paths.d"); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					continue
				}
				if data, err := os.ReadFile(filepath.Join("/etc/paths.d", ent.Name())); err == nil {
					for _, line := range strings.Split(string(data), "\n") {
						if trimmed := strings.TrimSpace(line); trimmed != "" {
							parts = append(parts, trimmed)
						}
					}
				}
			}
		}
		if isExistingDir("/opt/homebrew/bin") {
			parts = append(parts, "/opt/homebrew/bin")
		}
	}
	if home != "" {
		localBin := filepath.Join(home, ".local", "bin")
		if shellConfigMentions(home, ".local/bin") {
			parts = append(parts, localBin)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

func shellConfigMentions(home, needle string) bool {
	for _, name := range []string{".zshrc", ".zprofile", ".bashrc", ".bash_profile", ".profile"} {
		data, err := os.ReadFile(filepath.Join(home, name))
		if err == nil && strings.Contains(string(data), needle) {
			return true
		}
	}
	return false
}

func resolveHomeDir(override string) string {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override)
	}
	home, _ := os.UserHomeDir()
	return home
}

func expandHome(p, home string) string {
	if p == "" || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

func isExistingDir(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".plume-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func isExistingOwnSymlink(linkPath, currentExe string) bool {
	info, err := os.Lstat(linkPath)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := os.Readlink(linkPath)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Clean(filepath.Join(filepath.Dir(linkPath), target))
	}
	if currentExe != "" && filepath.Clean(target) == filepath.Clean(currentExe) {
		return true
	}
	return isOwnTargetPath(target)
}

// ensureSymlinkInDir 在 dir 下原子创建或更新 plume 软链，绝不覆盖非 Plume 的已有文件。
func ensureSymlinkInDir(dir, targetExe string, createDir bool) (string, bool, error) {
	if createDir {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}
	linkPath := filepath.Join(dir, CommandName)

	if info, err := os.Lstat(linkPath); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return "", false, fmt.Errorf("%s 已存在且不是软链，已跳过以防覆盖其他工具", linkPath)
		}
		existing, rerr := os.Readlink(linkPath)
		if rerr != nil {
			return "", false, fmt.Errorf("无法读取已有软链 %s 的目标，已跳过覆盖: %w", linkPath, rerr)
		}
		resolved := existing
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Clean(filepath.Join(dir, resolved))
		}
		if filepath.Clean(resolved) == filepath.Clean(targetExe) {
			return linkPath, false, nil
		}
		if !isOwnTargetPath(resolved) {
			return "", false, fmt.Errorf("%s 当前指向其他程序 (%s)，已跳过覆盖", linkPath, resolved)
		}
	} else if !os.IsNotExist(err) {
		return "", false, err
	}

	// 同目录创建临时软链后原子 rename，避免 Remove + Symlink 之间的竞态与中间断裂
	tmpLink := filepath.Join(dir, fmt.Sprintf(".%s.tmp-%d", CommandName, os.Getpid()))
	_ = os.Remove(tmpLink)
	if err := os.Symlink(targetExe, tmpLink); err != nil {
		return "", false, fmt.Errorf("创建临时软链 %s -> %s 失败: %w", tmpLink, targetExe, err)
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		_ = os.Remove(tmpLink)
		return "", false, fmt.Errorf("原子更新软链 %s -> %s 失败: %w", linkPath, targetExe, err)
	}
	return linkPath, true, nil
}

func formatUnixDetail(linkPath string, inPATH bool) string {
	if inPATH {
		return linkPath
	}
	return fmt.Sprintf("%s（请将 %s 加入 PATH）", linkPath, filepath.Dir(linkPath))
}
