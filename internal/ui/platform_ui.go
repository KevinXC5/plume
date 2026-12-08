package ui

import "runtime"

const (
	// winTitleBarHeight 与右侧圆角卡片顶栏对齐（4px 外边距 + 2px 壳边距 + 44px 顶栏），
	// 让 MyGo 在 Windows 11 上绘制的原生最小化/最大化/关闭三键与工具栏按钮垂直协调且不侵入正文。
	winTitleBarHeight = 50
	// winReaderToolbarRightInset 在阅读栏顶栏右侧预留原生三键（46×3=138 DIP）及呼吸间距，避免遮挡 AI 摘要按钮。
	winReaderToolbarRightInset float32 = 148
)

// platformOverride 仅供单测与离屏预览临时切换目标平台，生产构建始终为空并读取 runtime.GOOS。
var platformOverride string

func uiPlatform() string {
	if platformOverride != "" {
		return platformOverride
	}
	return runtime.GOOS
}

func isDarwinUI() bool {
	return uiPlatform() == "darwin"
}

func isWindowsUI() bool {
	return uiPlatform() == "windows"
}

// primaryModifierTokens 返回命令面板按键帽使用的主修饰键（macOS 为 ⌘，其余平台为 Ctrl）。
func primaryModifierTokens(key string) []string {
	if isDarwinUI() {
		return []string{"⌘", key}
	}
	return []string{"Ctrl", key}
}

// primaryShortcutLabel 返回菜单项右侧展示的组合键文本（macOS 为 ⌘K，其余平台为 Ctrl+K）。
func primaryShortcutLabel(key string) string {
	if isDarwinUI() {
		return "⌘" + key
	}
	return "Ctrl+" + key
}
