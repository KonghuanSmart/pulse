//go:build windows

package runner

import (
	"os"
)

// terminateProcess 请求进程退出。Windows 没有 SIGTERM，这一步就是 TerminateProcess。
func terminateProcess(p *os.Process) error {
	return p.Kill()
}

// forceKillProcess 在优雅退出超时后强杀。
func forceKillProcess(p *os.Process) error {
	return p.Kill()
}
