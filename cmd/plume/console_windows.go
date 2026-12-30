//go:build windows

package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const attachParentProcess = ^uint32(0)

// attachParentConsole 使以 -H=windowsgui 编译的单二进制在 Windows 终端执行 CLI 子命令时，
// 能附着到父进程控制台并正常输出 stdout / stderr；若输出或输入已被重定向到管道或文件，则保留原句柄。
func attachParentConsole() {
	// 必须在调用 AttachConsole 之前检测句柄状态：AttachConsole 成功时会立即更新 PEB 标准句柄，
	// 而 Go os 包已在 init() 阶段缓存了进程启动时的无效句柄 0，若在附着后检测会误判为已有效而跳过重绑。
	hadStdout := hasValidStdHandle(windows.STD_OUTPUT_HANDLE)
	hadStderr := hasValidStdHandle(windows.STD_ERROR_HANDLE)
	hadStdin := hasValidStdHandle(windows.STD_INPUT_HANDLE)

	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	procAttach := kernel32.NewProc("AttachConsole")
	r, _, _ := procAttach.Call(uintptr(attachParentProcess))
	if r == 0 {
		return
	}

	if !hadStdout {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout = f
			syscall.Stdout = syscall.Handle(f.Fd())
		}
	}
	if !hadStderr {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stderr = f
			syscall.Stderr = syscall.Handle(f.Fd())
		}
	}
	if !hadStdin {
		if f, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
			os.Stdin = f
			syscall.Stdin = syscall.Handle(f.Fd())
		}
	}
}

func hasValidStdHandle(which uint32) bool {
	h, err := windows.GetStdHandle(which)
	if err != nil || h == 0 || h == windows.InvalidHandle {
		return false
	}
	t, err := windows.GetFileType(h)
	return err == nil && t != windows.FILE_TYPE_UNKNOWN
}
