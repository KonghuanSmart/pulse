package luaexec

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// execWaitDelay 是进程被杀后等待输出管道关闭的上限，防止孙进程占着管道导致永久阻塞。
const execWaitDelay = 2 * time.Second

// luaExecRun 实现 pulse.exec.run(cmd [, args_table [, timeout_sec]])，
// 返回 {code, stdout, stderr, timed_out}。超时后进程被强杀，code 记为 -1。
func (rt *taskRuntime) luaExecRun(l *lua.LState) int {
	name := l.CheckString(1)

	var args []string
	if l.GetTop() >= 2 && l.Get(2) != lua.LNil {
		table := l.CheckTable(2)
		length := table.Len()
		args = make([]string, length)
		for i := 1; i <= length; i++ {
			args[i-1] = table.RawGetInt(i).String()
		}
	}

	var timeoutSec float64
	if l.GetTop() >= 3 && l.Get(3) != lua.LNil {
		timeoutSec = float64(l.CheckNumber(3))
		if timeoutSec < 0 {
			l.RaiseError("exec.run 的 timeout_sec 不能为负数")
			return 0
		}
	}

	ctx := stateContext(l)
	if timeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSec*float64(time.Second)))
		defer cancel()
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = rt.scriptDir()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = execWaitDelay

	runErr := cmd.Run()

	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	code := 0
	switch {
	case timedOut:
		code = -1
	case runErr != nil:
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
			stderr.WriteString(runErr.Error() + "\n")
		}
	}

	result := l.NewTable()
	result.RawSetString("code", lua.LNumber(code))
	result.RawSetString("stdout", lua.LString(stdout.String()))
	result.RawSetString("stderr", lua.LString(stderr.String()))
	result.RawSetString("timed_out", lua.LBool(timedOut))
	l.Push(result)
	return 1
}
