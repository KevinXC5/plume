package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"strings"

	"github.com/KevinXC5/plume/internal/ui"
)

func main() {
	// 过滤 macOS Finder/LaunchServices 注入的 -psn_* 参数，避免影响 GUI/CLI 分流判断。
	args := filterLaunchArgs(os.Args[1:])

	// 无参数、显式 gui 标志或仅携带 GUI 启动选项时，进入桌面图形界面。
	if isGUILaunch(args) {
		// 桌面端极致轻量化内存水位控制：配合列表虚拟滚动与按需 WebView，收紧 GC 触发阈值并设 96MB 软上限，
		// 防止同步大邮件产生堆膨胀滞留，同时保持静置零 CPU 与交互丝滑流畅。
		debug.SetGCPercent(40)
		debug.SetMemoryLimit(96 << 20)

		guiArgs := args
		if len(guiArgs) > 0 && (guiArgs[0] == "gui" || guiArgs[0] == "--gui") {
			guiArgs = guiArgs[1:]
		}
		if err := runGUI(guiArgs); err != nil {
			log.Fatal(err)
		}
		return
	}

	// CLI 模式：Windows GUI 子系统先附着父进程控制台，不初始化任何图形框架。
	attachParentConsole()
	if err := runCLI(args); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}
}

func filterLaunchArgs(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, a := range raw {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// isGUILaunch 判断本次调用应启动桌面 GUI 还是执行 CLI 子命令：
// - 无参数或显式传入 gui/--gui/--dark/--demo 走 GUI；
// - 仅携带 --data-dir（没有后续 CLI 子命令）走 GUI；
// - 携带 --data-dir /path status 等子命令则走 CLI。
func isGUILaunch(args []string) bool {
	if len(args) == 0 {
		return true
	}
	if args[0] == "gui" || args[0] == "--gui" {
		return true
	}

	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case a == "--dark" || a == "-dark" || a == "--demo" || a == "-demo":
			i++
		case a == "--data-dir" || a == "-data-dir":
			if i+1 < len(args) {
				i += 2
			} else {
				i++
			}
		case strings.HasPrefix(a, "--data-dir=") || strings.HasPrefix(a, "-data-dir="):
			i++
		default:
			return false
		}
	}
	return true
}

func runGUI(args []string) error {
	fs := flag.NewFlagSet("plume", flag.ContinueOnError)
	darkFlag := fs.Bool("dark", false, "以深色模式启动")
	demoFlag := fs.Bool("demo", false, "强制以脱敏演示模式启动")
	dataDirFlag := fs.String("data-dir", "", "自定义数据目录（默认使用平台标准配置与缓存目录）")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}

	return ui.Run(ui.RunOptions{
		DataDir:   *dataDirFlag,
		ForceDark: *darkFlag,
		ForceDemo: *demoFlag,
	})
}
