//go:build windows

package nativeui

import (
	"os"
	"os/exec"
	"path/filepath"
)

const explorerCommand = "explorer"

func openTaskPath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(abs); statErr != nil || info.IsDir() {
		return exec.Command(explorerCommand, filepath.Dir(abs)).Start()
	}
	return exec.Command(explorerCommand, "/select,"+abs).Start()
}

func openDir(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
		return exec.Command(explorerCommand, abs).Start()
	}
	return exec.Command(explorerCommand, filepath.Dir(abs)).Start()
}
