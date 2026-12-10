//go:build windows

package runner

import (
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// createNoWindow 对应 Win32 的 CREATE_NO_WINDOW，让控制台程序不分配控制台窗口。
const createNoWindow = 0x08000000

// hideConsoleWindow 让 cmd 在 Windows 上静默启动：
// HideWindow 用 STARTUPINFO 的 SW_HIDE 隐藏窗口，CreationFlags 让子进程干脆不分配控制台。
// stdout/stderr 由调用方的管道接管，失去控制台不影响输出捕获。
func hideConsoleWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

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
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	hideConsoleWindow(cmd)
	if err := cmd.Run(); err != nil {
		log.Printf("结束进程树 %d 失败，改为只结束父进程: %v", p.Pid, err)
		return p.Kill()
	}
	return nil
}
