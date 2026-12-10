// Package runner 负责真正跑任务：exec 模式一次性拉起进程、serve 模式常驻交互，
// 以及把输出写进 logs/<task-id>/<run-id>.log、把观测记入 runs.jsonl。
package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"pulse/internal/luaexec"
	"pulse/internal/task"
)

// graceKillTimeout 是请求退出后等待强杀的宽限时间。
const graceKillTimeout = 5 * time.Second

// pipeDrainGrace 是进程退出后等待输出管道到达 EOF 的宽限时间。
// 任务的孙进程可能继承管道写端且长期不退出，超过这个时间就主动关闭读端，
// 不能无限期等 EOF，否则整个运行记录与调度状态永远收不了尾。
const pipeDrainGrace = time.Second

// maxLineBytes 是单行输出的最大长度，超过的部分读完丢弃并在行尾标记截断。
const maxLineBytes = 1 << 20

// LineHook 接收任务输出的每一行。
type LineHook func(stream, line string)

// Runner 执行任务并记录运行结果。一个进程内复用一个实例即可。
type Runner struct {
	dir     string
	history *History
	lua     *luaexec.Manager
	counts  logLineCounter
}

// New 创建 Runner，dir 是数据目录（与 task.Store 的目录一致）。
func New(dir string, retentionDays int) (*Runner, error) {
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		return nil, fmt.Errorf("创建日志目录失败: %w", err)
	}
	return &Runner{
		dir:     dir,
		history: OpenHistory(dir, retentionDays),
		lua:     luaexec.NewManager(dir, nil),
	}, nil
}

// Dir 返回数据目录。
func (r *Runner) Dir() string { return r.dir }

// History 返回运行历史。
func (r *Runner) History() *History { return r.history }

// ExecRequest 是一次 exec 运行的输入。
type ExecRequest struct {
	Task   task.Task
	Meta   Meta
	Params map[string]string
	OnLine LineHook
}

// RunExec 以 exec 模式跑一次任务并返回运行记录。
// 任务自身失败（非 0 退出码、超时）不算错误，结果体现在 RunRecord.Status；
// 只有无法启动、无法写日志等基础设施问题才返回 error。
func (r *Runner) RunExec(ctx context.Context, req ExecRequest) (rec RunRecord, err error) {
	meta := req.Meta
	if meta.Mode == "" {
		meta.Mode = string(task.ModeExec)
	}
	log, err := openRunLog(r.dir, meta.TaskID, meta.RunID)
	if err != nil {
		return RunRecord{}, err
	}
	defer func() {
		if closeErr := log.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	args := []string{
		"exec",
		"--run-id", meta.RunID,
		"--target-ms", strconv.FormatInt(meta.ScheduledMs, 10),
	}
	for _, key := range sortedKeys(req.Params) {
		args = append(args, "--param", key+"="+req.Params[key])
	}

	cmd := exec.Command(req.Task.Path, args...)
	cmd.Dir = filepath.Dir(req.Task.Path)
	hideConsoleWindow(cmd)

	// 输出管道由我们自己持有读端：cmd.Wait 不会替我们关闭它们，
	// 这样进程退出后可以先排空缓冲，再主动收尾，不必等孙进程关掉继承的写端。
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return RunRecord{}, fmt.Errorf("任务 %s 的运行 %s 无法接管道: %w", meta.TaskID, meta.RunID, err)
	}
	stderr, stderrW, err := os.Pipe()
	if err != nil {
		stdout.Close()
		stdoutW.Close()
		return RunRecord{}, fmt.Errorf("任务 %s 的运行 %s 无法接管道: %w", meta.TaskID, meta.RunID, err)
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	collector := &lineCollector{}
	started := time.Now()
	if err := cmd.Start(); err != nil {
		stdout.Close()
		stdoutW.Close()
		stderr.Close()
		stderrW.Close()
		return RunRecord{}, fmt.Errorf("任务 %s 的运行 %s 启动失败: %w", meta.TaskID, meta.RunID, err)
	}
	stdoutW.Close()
	stderrW.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		streamLines(stdout, "out", collector, log, req.OnLine, started)
	}()
	go func() {
		defer wg.Done()
		streamLines(stderr, "err", collector, log, req.OnLine, started)
	}()

	finished := make(chan struct{})
	var timedOut, canceled atomic.Bool
	go watchExecAbort(ctx, cmd.Process, req.Task.Describe.TimeoutSec, finished, &timedOut, &canceled)

	waitErr := waitProcess(cmd, finished)
	drainReaders(&wg, stdout, stderr)

	rec = meta.record(StatusOK)
	rec.LogPath = log.Path()
	rec.StartupMs = collector.startupMs()
	rec.FinishedMs = time.Now().UTC().UnixMilli()
	rec.Code = 0

	switch {
	case timedOut.Load():
		rec.Status = StatusTimeout
		rec.Code = -1
		rec.Error = fmt.Sprintf("超过 %d 秒被终止", req.Task.Describe.TimeoutSec)
	case canceled.Load():
		rec.Status = StatusCanceled
		rec.Code = -1
		rec.Error = "运行被取消"
	case waitErr != nil:
		rec.Status = StatusFailed
		rec.Code = exitCode(waitErr)
		rec.Error = failureReason(rec.Code, collector.lastErrLine(), waitErr)
	default:
		rec.Code = 0
	}

	return rec, r.history.Record(rec)
}

// waitProcess 等进程退出并关闭 finished；超时或取消时由 watchExecAbort 结束整个进程树。
func waitProcess(cmd *exec.Cmd, finished chan<- struct{}) error {
	waitErr := cmd.Wait()
	close(finished)
	return waitErr
}

// drainReaders 排空输出管道：读协程等不到 EOF（孙进程仍持有写端）时，
// 宽限一段时间后关闭读端，让读协程退出，不阻塞运行收尾。
func drainReaders(wg *sync.WaitGroup, readers ...io.Closer) {
	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()
	select {
	case <-drained:
	case <-time.After(pipeDrainGrace):
		for _, reader := range readers {
			_ = reader.Close()
		}
		<-drained
	}
	for _, reader := range readers {
		_ = reader.Close()
	}
}

// watchExecAbort 在超时或 ctx 取消时先请整个进程树退出，宽限期后强杀。
func watchExecAbort(ctx context.Context, proc *os.Process, timeoutSec int, finished <-chan struct{}, timedOut, canceled *atomic.Bool) {
	var timeoutC <-chan time.Time
	if timeoutSec > 0 {
		timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
		defer timer.Stop()
		timeoutC = timer.C
	}

	select {
	case <-finished:
		return
	case <-timeoutC:
		timedOut.Store(true)
	case <-ctx.Done():
		canceled.Store(true)
	}

	_ = terminateProcess(proc)
	select {
	case <-finished:
	case <-time.After(graceKillTimeout):
		_ = forceKillProcess(proc)
	}
}

// streamLines 逐行读取输出并写日志。超长行只截断该行，循环继续把管道排空，
// 保证子进程不会因为管道写满而阻塞。
func streamLines(src io.Reader, stream string, collector *lineCollector, log *RunLog, hook LineHook, started time.Time) {
	reader := bufio.NewReaderSize(src, 64*1024)
	for {
		line, truncated, readErr := readBoundedLine(reader, maxLineBytes)
		if len(line) > 0 || readErr == nil {
			text := string(line)
			if truncated {
				text += truncatedMark
			}
			collector.markFirst(time.Since(started))
			if stream == "err" {
				collector.setLastErrLine(text)
			}
			log.WriteLine(stream, text)
			if hook != nil {
				hook(stream, text)
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, os.ErrClosed) {
				log.WriteLine("err", "读取输出失败: "+readErr.Error())
			}
			return
		}
	}
}

// lineCollector 汇总首行输出时间与最后一行 stderr。
type lineCollector struct {
	mu         sync.Mutex
	firstMs    float64
	firstTaken bool
	lastErr    string
}

func (c *lineCollector) markFirst(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.firstTaken {
		c.firstTaken = true
		c.firstMs = float64(d) / float64(time.Millisecond)
	}
}

func (c *lineCollector) startupMs() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.firstMs
}

func (c *lineCollector) setLastErrLine(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastErr = line
}

func (c *lineCollector) lastErrLine() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

func exitCode(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func failureReason(code int, lastErrLine string, waitErr error) string {
	if lastErrLine != "" {
		return fmt.Sprintf("退出码 %d: %s", code, lastErrLine)
	}
	return fmt.Sprintf("退出码 %d: %s", code, waitErr.Error())
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
