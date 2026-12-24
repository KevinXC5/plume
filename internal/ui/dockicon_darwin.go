//go:build darwin

package ui

import (
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

var (
	dockIconOnce        sync.Once
	dockIconHidden      atomic.Bool
	selSharedApp        objc.SEL
	selDataBytes        objc.SEL
	selAlloc            objc.SEL
	selInitData         objc.SEL
	selSetIcon          objc.SEL
	selRelease          objc.SEL
	selIsHidden         objc.SEL
	selActivateIgnoring objc.SEL
	clsNSApp            objc.Class
	clsNSData           objc.Class
	clsNSImage          objc.Class

	appVisOnce      sync.Once
	appVisMu        sync.Mutex
	appVisObserver  objc.ID
	appVisOnHide    func()
	appVisOnUnhide  func()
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
		selIsHidden = objc.RegisterName("isHidden")
		selActivateIgnoring = objc.RegisterName("activateIgnoringOtherApps:")
	})
}

func makeNSString(s string) objc.ID {
	cls := objc.GetClass("NSString")
	if cls == 0 {
		return 0
	}
	b := append([]byte(s), 0)
	return objc.ID(cls).Send(objc.RegisterName("stringWithUTF8String:"), unsafe.Pointer(&b[0]))
}

// watchPlatformAppVisibility 监听 macOS 原生 NSApplicationDidHideNotification / NSApplicationDidUnhideNotification，
// 零轮询精准感知 Cmd+H、Dock 隐藏与应用恢复事件（纯 Go 零 CGO，需在主线程调用）。
func watchPlatformAppVisibility(onHide, onUnhide func()) {
	appVisMu.Lock()
	appVisOnHide = onHide
	appVisOnUnhide = onUnhide
	appVisMu.Unlock()

	appVisOnce.Do(func() {
		selOnHide := objc.RegisterName("onAppDidHide:")
		selOnUnhide := objc.RegisterName("onAppDidUnhide:")
		cls, err := objc.RegisterClass(
			"PlumeAppVisibilityObserver",
			objc.GetClass("NSObject"),
			nil,
			nil,
			[]objc.MethodDef{
				{
					Cmd: selOnHide,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
						appVisMu.Lock()
						fn := appVisOnHide
						appVisMu.Unlock()
						if fn != nil {
							fn()
						}
					},
				},
				{
					Cmd: selOnUnhide,
					Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
						appVisMu.Lock()
						fn := appVisOnUnhide
						appVisMu.Unlock()
						if fn != nil {
							fn()
						}
					},
				},
			},
		)
		if err != nil || cls == 0 {
			return
		}
		obs := objc.ID(cls).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
		if obs == 0 {
			return
		}
		appVisObserver = obs
		clsCenter := objc.GetClass("NSNotificationCenter")
		if clsCenter == 0 {
			return
		}
		center := objc.ID(clsCenter).Send(objc.RegisterName("defaultCenter"))
		if center == 0 {
			return
		}
		selAdd := objc.RegisterName("addObserver:selector:name:object:")
		if nHide := makeNSString("NSApplicationDidHideNotification"); nHide != 0 {
			center.Send(selAdd, obs, selOnHide, nHide, objc.ID(0))
		}
		if nUnhide := makeNSString("NSApplicationDidUnhideNotification"); nUnhide != 0 {
			center.Send(selAdd, obs, selOnUnhide, nUnhide, objc.ID(0))
		}
	})
}

// isPlatformAppHidden 返回 macOS 当前应用是否处于 Cmd+H / 系统级隐藏状态（纯 Go 零 CGO，需在主线程调用）。
func isPlatformAppHidden() bool {
	initDockIconSelectors()
	if clsNSApp == 0 || selSharedApp == 0 || selIsHidden == 0 {
		return false
	}
	nsApp := objc.ID(clsNSApp).Send(selSharedApp)
	if nsApp == 0 {
		return false
	}
	return byte(nsApp.Send(selIsHidden)) != 0
}

// activatePlatformApp 在 macOS 上强制将当前应用激活到前台（含无 Dock 图标的 Accessory 激活策略）。
func activatePlatformApp() {
	initDockIconSelectors()
	if clsNSApp == 0 || selSharedApp == 0 || selActivateIgnoring == 0 {
		return
	}
	nsApp := objc.ID(clsNSApp).Send(selSharedApp)
	if nsApp == 0 {
		return
	}
	nsApp.Send(selActivateIgnoring, uintptr(1))
}

// applyPlatformDockHidden 在 macOS 上动态切换隐藏/显示程序坞（Dock）图标（纯 Go 零 CGO，需在主线程调用）。
func applyPlatformDockHidden(hidden, dark bool) {
	dockIconHidden.Store(hidden)
	if hidden {
		mygo.App.Dock.Hide()
		return
	}
	mygo.App.Dock.Show()
	applyPlatformAppIcon(dark)
}

// applyPlatformAppIcon 在 macOS 运行时根据当前深浅色动态切换 Dock 应用图标（纯 Go 零 CGO）。
func applyPlatformAppIcon(dark bool) {
	if dockIconHidden.Load() {
		return
	}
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
