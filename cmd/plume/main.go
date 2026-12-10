package main

import (
	"flag"
	"log"
	"os"
	"runtime/debug"
	"strings"

	"github.com/KevinXC5/plume/internal/ui"
)

func main() {
	// 桌面端极致轻量化内存水位控制：配合列表虚拟滚动与按需 WebView，收紧 GC 触发阈值并设 96MB 软上限，
	// 防止同步大邮件产生堆膨胀滞留，同时保持静置零 CPU 与交互丝滑流畅。
	debug.SetGCPercent(40)
	debug.SetMemoryLimit(96 << 20)

	// 过滤 macOS Finder/LaunchServices 注入的 -psn_* 参数避免 flag.Parse 报错。
	args := make([]string, 0, len(os.Args))
	for i, a := range os.Args {
		if i > 0 && strings.HasPrefix(a, "-psn_") {
			continue
		}
		args = append(args, a)
	}
	os.Args = args

	darkFlag := flag.Bool("dark", false, "以深色模式启动")
	demoFlag := flag.Bool("demo", false, "强制以脱敏演示模式启动")
	dataDirFlag := flag.String("data-dir", "", "自定义数据目录（默认使用平台标准配置与缓存目录）")
	flag.Parse()

	if err := ui.Run(ui.RunOptions{
		DataDir:   *dataDirFlag,
		ForceDark: *darkFlag,
		ForceDemo: *demoFlag,
	}); err != nil {
		log.Fatal(err)
	}
}
