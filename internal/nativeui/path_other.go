//go:build !windows

package nativeui

import (
	"os"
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

func openDir(path string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	target := filepath.Dir(path)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		target = path
	}
	return exec.Command(opener, target).Start()
}
