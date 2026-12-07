package main

import (
	"flag"
	"log"
	"os"
	"strings"

	"github.com/KevinXC5/plume/internal/ui"
)

func main() {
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
	dataDirFlag := flag.String("data-dir", "", "自定义数据目录（默认 ~/.plume）")
	flag.Parse()

	if err := ui.Run(ui.RunOptions{
		DataDir:   *dataDirFlag,
		ForceDark: *darkFlag,
		ForceDemo: *demoFlag,
	}); err != nil {
		log.Fatal(err)
	}
}
