package pulsetask

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strings"
	"sync"
)

// signalContext 让任务能被 Ctrl+C 打断。
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

// incomingMsg 是面板 → 任务的一行 JSON。
type incomingMsg struct {
	Type     string            `json:"type"`
	RunID    string            `json:"run_id"`
	TargetMs int64             `json:"target_ms"`
	Params   map[string]string `json:"params"`
}

// writer 串行地向协议通道写一行 JSON。
type writer struct {
	mu  sync.Mutex
	dst io.Writer
}

func (w *writer) send(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("序列化消息失败: %w", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.dst.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("写入协议通道失败: %w", err)
	}
	return nil
}

func runServe(t Task, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	ipc := fs.String("ipc", "stdio", "IPC 方式，只支持 stdio")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: serve 参数解析失败: %v", errUsage, err)
	}
	if *ipc != "stdio" {
		return fmt.Errorf("%w: serve 只支持 --ipc stdio", errUsage)
	}

	out := &writer{dst: os.Stdout}
	// 任务自己的 stdout 输出转成 log 消息，避免污染协议通道。
	pipe, restore, err := redirectStdout()
	if err != nil {
		return err
	}
	defer restore()
	go pumpStdout(pipe, out)

	ctx, stop := signalContext()
	defer stop()

	if err := out.send(map[string]bool{"ready": true}); err != nil {
		return err
	}

	loop := &serveLoop{task: t, out: out, ctx: ctx}
	return loop.run()
}

// redirectStdout 把 os.Stdout 换成管道，返回读取端与恢复函数。
func redirectStdout() (io.Reader, func(), error) {
	original := os.Stdout
	reader, writerEnd, err := os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("创建标准输出管道失败: %w", err)
	}
	os.Stdout = writerEnd
	return reader, func() {
		os.Stdout = original
		_ = writerEnd.Close()
	}, nil
}

func pumpStdout(src io.Reader, out *writer) {
	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		_ = out.send(map[string]string{"type": "log", "line": scanner.Text(), "stream": "out"})
	}
}

// serveLoop 处理面板消息。
type serveLoop struct {
	task Task
	out  *writer
	ctx  context.Context

	mu      sync.Mutex
	running bool
	runID   string
	cancel  context.CancelFunc
}

func (s *serveLoop) run() error {
	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	for {
		line, err := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if stop := s.handle(trimmed); stop {
				return nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("读取 stdin 失败: %w", err)
		}
	}
}

// handle 处理一条消息，返回 true 表示应当退出进程。
func (s *serveLoop) handle(line string) bool {
	var msg incomingMsg
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		fmt.Fprintf(os.Stderr, "pulsetask: 忽略无法解析的面板消息: %s\n", line)
		return false
	}
	switch msg.Type {
	case "trigger":
		s.trigger(msg)
	case "cancel":
		s.cancelRun(msg.RunID)
	case "ping":
		_ = s.out.send(map[string]string{"type": "pong"})
	case "shutdown":
		s.cancelCurrent()
		return true
	default:
		fmt.Fprintf(os.Stderr, "pulsetask: 忽略未知消息类型 %q\n", msg.Type)
	}
	return false
}

func (s *serveLoop) trigger(msg incomingMsg) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		// 一次只能处理一个 trigger，多出来的直接以失败回应，避免面板一直等 done。
		_ = s.out.send(map[string]string{"type": "log", "line": "上一次运行尚未结束，忽略本次 trigger", "stream": "err"})
		_ = s.out.send(map[string]any{"type": "done", "run_id": msg.RunID, "code": 1, "skew_ms": 0})
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.running = true
	s.runID = msg.RunID
	s.cancel = cancel
	s.mu.Unlock()

	go s.execute(ctx, cancel, msg)
}

func (s *serveLoop) execute(ctx context.Context, cancel context.CancelFunc, msg incomingMsg) {
	defer func() {
		cancel()
		s.mu.Lock()
		s.running = false
		s.runID = ""
		s.cancel = nil
		s.mu.Unlock()
	}()

	params := msg.Params
	if params == nil {
		params = map[string]string{}
	}
	timing := newTiming(msg.TargetMs)
	r := Run{RunID: msg.RunID, TargetMs: msg.TargetMs, Params: params, timing: timing}

	code := 0
	var runErr error
	if s.task.Serve == nil {
		runErr = fmt.Errorf("任务没有实现 Serve")
	} else {
		runErr = s.task.Serve(ctx, r)
	}
	if runErr != nil {
		code = 1
		_ = s.out.send(map[string]string{"type": "log", "line": runErr.Error(), "stream": "err"})
	}

	skew := timing.get()
	_ = s.out.send(map[string]any{
		"type":    "done",
		"run_id":  msg.RunID,
		"code":    code,
		"skew_ms": math.Round(skew*1000) / 1000,
	})
}

func (s *serveLoop) cancelRun(runID string) {
	s.mu.Lock()
	cancel := s.cancel
	match := s.running && (runID == "" || runID == s.runID)
	s.mu.Unlock()
	if match && cancel != nil {
		cancel()
	}
}

func (s *serveLoop) cancelCurrent() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
