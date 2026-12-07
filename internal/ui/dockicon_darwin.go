//go:build darwin

package ui

import (
	_ "embed"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

//go:embed assets/icon-light.png
var embeddedIconLight []byte

//go:embed assets/icon-dark.png
var embeddedIconDark []byte

var (
	dockIconOnce sync.Once
	selSharedApp objc.SEL
	selDataBytes objc.SEL
	selAlloc     objc.SEL
	selInitData  objc.SEL
	selSetIcon   objc.SEL
	selRelease   objc.SEL
	clsNSApp     objc.Class
	clsNSData    objc.Class
	clsNSImage   objc.Class
)

func initDockIconSelectors() {
	dockIconOnce.Do(func() {
		clsNSApp = objc.GetClass("NSApplication")
		clsNSData = objc.GetClass("NSData")
		clsNSImage = objc.GetClass("NSImage")
		selSharedApp = objc.RegisterName("sharedApplication")
		selDataBytes = objc.RegisterName("dataWithBytes:length:")
		selAlloc = objc.RegisterName("alloc")
		selInitData = objc.RegisterName("initWithData:")
		selSetIcon = objc.RegisterName("setApplicationIconImage:")
		selRelease = objc.RegisterName("release")
	})
}

// applyPlatformAppIcon 在 macOS 运行时根据当前深浅色动态切换 Dock 应用图标（纯 Go 零 CGO）。
func applyPlatformAppIcon(dark bool) {
	data := embeddedIconLight
	if dark {
		data = embeddedIconDark
	}
	if len(data) == 0 {
		return
	}
	initDockIconSelectors()
	if clsNSApp == 0 || clsNSData == 0 || clsNSImage == 0 {
		return
	}
	nsApp := objc.ID(clsNSApp).Send(selSharedApp)
	if nsApp == 0 {
		return
	}
	nsData := objc.ID(clsNSData).Send(selDataBytes, unsafe.Pointer(&data[0]), uintptr(len(data)))
	if nsData == 0 {
		return
	}
	nsImage := objc.ID(clsNSImage).Send(selAlloc).Send(selInitData, nsData)
	if nsImage == 0 {
		return
	}
	nsApp.Send(selSetIcon, nsImage)
	nsImage.Send(selRelease)
}
