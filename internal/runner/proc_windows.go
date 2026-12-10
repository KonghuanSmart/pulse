//go:build windows

package runner

import (
	"log"
	"os"
	"os/exec"
	"strconv"
)

// terminateProcess 请求进程退出。Windows 没有 SIGTERM，必须直接结束整个进程树：
// 任务 exe 拉起的孙进程会继承输出管道，只杀父进程会让管道一直不关。
func terminateProcess(p *os.Process) error {
	return killProcessTree(p)
}

// forceKillProcess 在优雅退出超时后强杀整个进程树。
func forceKillProcess(p *os.Process) error {
	return killProcessTree(p)
}

// killProcessTree 用 taskkill /T /F 结束进程及其全部子进程；
// taskkill 不可用时退回只结束父进程，避免完全杀不掉。
func killProcessTree(p *os.Process) error {
	if p == nil {
		return nil
	}
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run(); err != nil {
		log.Printf("结束进程树 %d 失败，改为只结束父进程: %v", p.Pid, err)
		return p.Kill()
	}
	return nil
}
