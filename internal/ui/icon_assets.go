package ui

import _ "embed"

// 跨平台共享内置浅/深色应用图标 PNG，供 macOS Dock 动态图标与 Windows 系统托盘复用。
//
//go:embed assets/icon-light.png
var embeddedIconLight []byte

//go:embed assets/icon-dark.png
var embeddedIconDark []byte
