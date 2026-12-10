//go:build !windows

package runner

import (
	"os"
	"syscall"
)

// terminateProcess 先请进程优雅退出（SIGTERM）。
// 子孙进程不在信号覆盖范围内，它们继承的输出管道由 drainReaders 的宽限关闭兜底。
func terminateProcess(p *os.Process) error {
	return p.Signal(syscall.SIGTERM)
}

// forceKillProcess 在优雅退出超时后强杀。
func forceKillProcess(p *os.Process) error {
	return p.Kill()
}
