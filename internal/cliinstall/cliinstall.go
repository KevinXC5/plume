package cliinstall

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// CommandName 是对外暴露的命令行入口名称。
const CommandName = "plume"

// Status 描述当前系统上 plume 命令行入口的安装与 PATH 可达状态。
type Status struct {
	Installed  bool   `json:"installed"`
	LinkPath   string `json:"linkPath,omitempty"`
	TargetPath string `json:"targetPath,omitempty"`
	InPATH     bool   `json:"inPath"`
	Changed    bool   `json:"changed"`
	Removed    bool   `json:"removed,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// Options 控制命令行入口的安装、检测与卸载行为。
type Options struct {
	// ExecutablePath 允许测试或调用方覆盖目标可执行文件路径；留空时使用 os.Executable()。
	ExecutablePath string
	// TargetDir 显式指定安装目录；留空时按平台策略自动选择可写的 PATH 目录。
	TargetDir string
	// RecordedLinkPath 记录上次由 Plume 创建的软链/包装器路径，卸载时优先精确校验并清理。
	RecordedLinkPath string
	// CandidateDirs 供单元测试覆盖默认候选目录列表。
	CandidateDirs []string
	// EnvPATH 供单元测试覆盖 PATH 环境变量。
	EnvPATH string
	// HomeDir 供单元测试覆盖用户主目录。
	HomeDir string
}

// ShouldAutoInstall 判断当前进程可执行路径是否属于正式安装形态，
// 避免在 go run 临时构建目录、/tmp 调试目录或未拖出 macOS DMG 挂载卷（/Volumes/）时误写宿主机 PATH。
func ShouldAutoInstall(exePath string) bool {
	return shouldAutoInstallForOS(exePath, runtime.GOOS)
}

func shouldAutoInstallForOS(exePath, goos string) bool {
	p := strings.TrimSpace(exePath)
	if p == "" {
		return false
	}
	clean := filepath.Clean(p)
	lower := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(clean), `\`, `/`))

	// 排除 Go 临时构建与测试二进制
	if strings.Contains(lower, "/go-build") || strings.Contains(lower, ".test") {
		return false
	}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" {
		tmpSlash := strings.ToLower(strings.TrimRight(strings.ReplaceAll(filepath.ToSlash(filepath.Clean(tmp)), `\`, `/`), "/"))
		if tmpSlash != "" && strings.HasPrefix(lower, tmpSlash+"/") {
			return false
		}
	}
	if strings.HasPrefix(lower, "/tmp/") || strings.HasPrefix(lower, "/private/tmp/") || strings.Contains(lower, "/appdata/local/temp/") {
		return false
	}

	switch goos {
	case "darwin":
		// 仅对拖入本地的 .app 包自动建链，避免在未安装的 DMG 只读挂载卷（/Volumes/...）里创建失效软链
		if strings.HasPrefix(lower, "/volumes/") {
			return false
		}
		return strings.Contains(lower, ".app/contents/macos/")
	case "windows":
		return strings.HasSuffix(lower, ".exe")
	default:
		return true
	}
}

// Install 显式创建或更新 plume 命令行入口，仅在用户开启 CLI 访问或手动执行 install-cli 时调用。
func Install(opts Options) (Status, error) {
	resolved, err := resolveOptions(opts)
	if err != nil {
		return Status{}, err
	}
	return installPlatform(resolved)
}

// Uninstall 安全移除所有由 Plume 创建的命令行软链或 Windows 包装脚本；
// 严格校验目标归属后才删除，绝不误删同名第三方工具。
func Uninstall(opts Options) (Status, error) {
	resolved, err := resolveOptions(opts)
	if err != nil {
		// 卸载阶段即便获取当前可执行路径失败，仍允许按己方路径规则清理
		resolved = opts
	}
	return uninstallPlatform(resolved)
}

// Detect 检测当前系统上是否已存在指向 Plume 的命令行入口。
func Detect(opts Options) Status {
	resolved, err := resolveOptions(opts)
	if err != nil {
		resolved = opts
	}
	return detectPlatform(resolved)
}

func resolveOptions(opts Options) (Options, error) {
	out := opts
	if strings.TrimSpace(out.ExecutablePath) == "" {
		exe, err := os.Executable()
		if err != nil {
			return out, err
		}
		if eval, err := filepath.EvalSymlinks(exe); err == nil && strings.TrimSpace(eval) != "" {
			exe = eval
		}
		out.ExecutablePath = exe
	}
	return out, nil
}

// isOwnTargetPath 判断给定路径是否属于 Plume 自身可执行文件，用于识别可安全更新或移除的软链。
func isOwnTargetPath(target string) bool {
	clean := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(filepath.Clean(target)), `\`, `/`))
	if clean == "" || clean == "." {
		return false
	}
	if strings.Contains(clean, "/plume.app/contents/macos/plume") {
		return true
	}
	base := filepath.Base(clean)
	if base == "plume.exe" && strings.Contains(clean, "/plume/") {
		return true
	}
	return false
}

func pathListContainsDir(pathEnv, dir string) bool {
	if strings.TrimSpace(pathEnv) == "" || strings.TrimSpace(dir) == "" {
		return false
	}
	want := normalizePathEntry(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if normalizePathEntry(entry) == want {
			return true
		}
	}
	return false
}

func normalizePathEntry(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}
