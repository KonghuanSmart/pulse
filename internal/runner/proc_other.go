//go:build !windows

package runner

import (
	"os"
	"syscall"
)

// terminateProcess 先请进程优雅退出（SIGTERM）。
func terminateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

// forceKillProcess 在优雅退出超时后强杀。
func forceKillProcess(p *os.Process) error {
	return p.Kill()
}
