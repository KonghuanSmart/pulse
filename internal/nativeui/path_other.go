//go:build !windows

package nativeui

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

func openTaskPath(path string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.Command(opener, filepath.Dir(path)).Start()
}
