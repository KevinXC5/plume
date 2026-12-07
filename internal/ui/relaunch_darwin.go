//go:build darwin

package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const darwinRelaunchWatchdogScript = `pid=$1
bundle=$2
shift 2
trap '' HUP TERM INT

i=0
while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 300 ]; do
	sleep 0.05
	i=$((i + 1))
done

parent=$(dirname "$bundle")
base=$(basename "$bundle")
i=0
while [ "$i" -lt 100 ]; do
	found=0
	for d in "$parent/.$base.update-"*; do
		if [ -e "$d" ]; then
			found=1
			break
		fi
	done
	[ "$found" -eq 0 ] && break
	sleep 0.05
	i=$((i + 1))
done

sleep 0.6
exe_prefix="$bundle/Contents/MacOS/"
if pgrep -f "$exe_prefix" >/dev/null 2>&1; then
	exit 0
fi

for try in 1 2 3; do
	if [ "$#" -gt 0 ]; then
		/usr/bin/open -n "$bundle" --args "$@" >/dev/null 2>&1 || true
	else
		/usr/bin/open -n "$bundle" >/dev/null 2>&1 || true
	fi
	sleep 0.8
	if pgrep -f "$exe_prefix" >/dev/null 2>&1; then
		exit 0
	fi
done
`

func appBundlePathFromExe(exe string) string {
	clean := filepath.Clean(strings.TrimSpace(exe))
	if clean == "" || clean == "." {
		return ""
	}
	macosDir := filepath.Dir(clean)
	contentsDir := filepath.Dir(macosDir)
	bundleDir := filepath.Dir(contentsDir)
	if filepath.Base(macosDir) != "MacOS" || filepath.Base(contentsDir) != "Contents" {
		return ""
	}
	if !strings.HasSuffix(bundleDir, ".app") {
		return ""
	}
	return bundleDir
}

func armRelaunchWatchdog(args ...string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	bundle := appBundlePathFromExe(exe)
	if bundle == "" {
		return
	}
	argv := make([]string, 0, 5+len(args))
	argv = append(argv, "-c", darwinRelaunchWatchdogScript, "plume-relaunch", strconv.Itoa(os.Getpid()), bundle)
	argv = append(argv, args...)

	cmd := exec.Command("/bin/sh", argv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err == nil && cmd.Process != nil {
		_ = cmd.Process.Release()
	}
}
