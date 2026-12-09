package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pulse/internal/task"
)

// ServeState 是 serve 进程的监督状态。
type ServeState string

const (
	ServeStopped  ServeState = "stopped"
	ServeStarting ServeState = "starting"
	ServeReady    ServeState = "ready"
	ServeBackoff  ServeState = "backoff"
	ServeAbnormal ServeState = "abnormal"
)

const (
	// maxServeFailures 是连续失败多少次后暂停任务并标记异常。
	maxServeFailures = 5
	// healthyUptime 是「跑够这么久就算健康」的门槛，用于重置连续失败计数。
	healthyUptime = 30 * time.Second
	// readyTimeout 是等待 {"ready":true} 的时间预算，与 describe 一致。
	readyTimeout = task.DescribeTimeout
	// shutdownGrace 是收到 shutdown 后等待退出的时间。
	shutdownGrace = 3 * time.Second
	// serveMsgBuffer 是待处理消息的缓冲行数。
	serveMsgBuffer = 1024
)

// serveBackoff 是意外退出后的重启退避序列。
var serveBackoff = []time.Duration{
	1 * time.Second,
	2 * time.Second,
	4 * time.Second,
	8 * time.Second,
	16 * time.Second,
}

// serveMsg 是任务 → 面板的一行 JSON。
type serveMsg struct {
	Type   string  `json:"type"`
	RunID  string  `json:"run_id"`
	Line   string  `json:"line"`
	Stream string  `json:"stream"`
	Pct    float64 `json:"pct"`
	Code   int     `json:"code"`
	SkewMs float64 `json:"skew_ms"`
	Ready  bool    `json:"ready"`
}

// ServeRequest 是一次 serve 触发的输入。
type ServeRequest struct {
	Task   task.Task
	Meta   Meta
	Params map[string]string
	OnLine LineHook
}

// ServeManager 监督一个任务的 serve 进程：启动、ready 握手、触发、退避重启与异常标记。
type ServeManager struct {
	runner *Runner
	task   task.Task

	mu     sync.Mutex
	sess   *serveSession
	state  ServeState
	resume chan struct{}

	triggerMu sync.Mutex
	stopping  atomic.Bool
}

// Serve 为一个任务创建 serve 管理器。
func (r *Runner) Serve(t task.Task) *ServeManager {
	return &ServeManager{
		runner: r,
		task:   t,
		state:  ServeStopped,
		resume: make(chan struct{}, 1),
	}
}

// State 返回当前监督状态。
func (m *ServeManager) State() ServeState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *ServeManager) setState(s ServeState) {
	m.mu.Lock()
	m.state = s
	m.mu.Unlock()
}

func (m *ServeManager) session() *serveSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sess
}

func (m *ServeManager) setSession(s *serveSession) {
	m.mu.Lock()
	m.sess = s
	m.mu.Unlock()
}

// Resume 让被标记异常的任务重新开始监督（由用户在界面点击触发）。
func (m *ServeManager) Resume() {
	select {
	case m.resume <- struct{}{}:
	default:
	}
}

// Run 阻塞监督 serve 进程，直到 ctx 被取消；取消时会先尝试优雅关闭。
func (m *ServeManager) Run(ctx context.Context) {
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace+graceKillTimeout)
		defer cancel()
		if err := m.Shutdown(shutdownCtx); err != nil {
			log.Printf("任务 %s（%s）的 serve 进程关闭失败: %v", m.task.Describe.Name, m.task.ID, err)
		}
	}()

	failures := 0
	for {
		if ctx.Err() != nil || m.stopping.Load() {
			m.setState(ServeStopped)
			return
		}

		m.setState(ServeStarting)
		sess, err := m.startSession(ctx)
		if err != nil {
			if ctx.Err() != nil || m.stopping.Load() {
				m.setState(ServeStopped)
				return
			}
			failures++
			log.Printf("任务 %s（%s）的 serve 进程启动失败（连续第 %d 次）: %v", m.task.Describe.Name, m.task.ID, failures, err)
			if !m.afterFailure(ctx, &failures) {
				return
			}
			continue
		}

		m.setSession(sess)
		if m.stopping.Load() {
			// 监督已被叫停（例如任务正在删除），刚起来的进程要就地关掉，不能留成孤儿。
			m.setState(ServeStopped)
			if err := m.Shutdown(ctx); err != nil {
				log.Printf("任务 %s（%s）的 serve 进程关闭失败: %v", m.task.Describe.Name, m.task.ID, err)
			}
			return
		}
		m.setState(ServeReady)
		started := time.Now()
		<-sess.exited
		m.setSession(nil)

		if m.stopping.Load() || ctx.Err() != nil {
			m.setState(ServeStopped)
			return
		}

		reason := "正常退出"
		if sess.exitErr != nil {
			reason = sess.exitErr.Error()
		}
		if time.Since(started) >= healthyUptime {
			failures = 0
		}
		failures++
		log.Printf("任务 %s（%s）的 serve 进程意外退出（连续第 %d 次）: %s", m.task.Describe.Name, m.task.ID, failures, reason)
		if !m.afterFailure(ctx, &failures) {
			return
		}
	}
}

// afterFailure 处理失败后的退避或异常标记；返回 false 表示监督循环应退出。
func (m *ServeManager) afterFailure(ctx context.Context, failures *int) bool {
	if *failures >= maxServeFailures {
		m.setState(ServeAbnormal)
		log.Printf("任务 %s（%s）连续 %d 次失败，已暂停并标记异常，等待手动恢复", m.task.Describe.Name, m.task.ID, *failures)
		select {
		case <-m.resume:
			*failures = 0
			return true
		case <-ctx.Done():
			m.setState(ServeStopped)
			return false
		}
	}

	m.setState(ServeBackoff)
	delay := serveBackoff[min(*failures-1, len(serveBackoff)-1)]
	log.Printf("任务 %s（%s）将在 %s 后重启 serve 进程", m.task.Describe.Name, m.task.ID, delay)
	select {
	case <-time.After(delay):
		return true
	case <-ctx.Done():
		m.setState(ServeStopped)
		return false
	}
}

// Trigger 发送一次 trigger 并等待对应 run 的 done。
// 每次调用都会落一条运行记录：重叠触发记 protocol，日志文件打不开记 failed。
func (m *ServeManager) Trigger(ctx context.Context, req ServeRequest) (RunRecord, error) {
	meta := req.Meta
	if meta.Mode == "" {
		meta.Mode = string(task.ModeServe)
	}

	if !m.triggerMu.TryLock() {
		rec := meta.record(StatusProtocol)
		rec.Error = "上一次 serve 触发尚未结束，本次触发被跳过"
		return m.recordRun(rec)
	}
	defer m.triggerMu.Unlock()

	sess := m.session()
	if sess == nil {
		rec := meta.record(StatusSkipped)
		rec.Error = fmt.Sprintf("serve 进程未就绪（状态 %s）", m.State())
		return m.recordRun(rec)
	}

	logFile, err := openRunLog(m.runner.dir, meta.TaskID, meta.RunID)
	if err != nil {
		rec := meta.record(StatusFailed)
		rec.Error = err.Error()
		return m.recordRun(rec)
	}
	defer func() {
		if closeErr := logFile.Close(); closeErr != nil {
			log.Printf("任务 %s 的运行 %s 关闭日志失败: %v", meta.TaskID, meta.RunID, closeErr)
		}
	}()

	trigger := map[string]any{
		"type":      "trigger",
		"run_id":    meta.RunID,
		"target_ms": meta.ScheduledMs,
		"params":    req.Params,
	}
	if err := sess.send(trigger); err != nil {
		rec := meta.record(StatusFailed)
		rec.LogPath = logFile.Path()
		rec.Error = err.Error()
		return m.recordRun(rec)
	}

	var timeoutC <-chan time.Time
	if sec := req.Task.Describe.TimeoutSec; sec > 0 {
		timer := time.NewTimer(time.Duration(sec) * time.Second)
		defer timer.Stop()
		timeoutC = timer.C
	}

	for {
		select {
		case msg, ok := <-sess.msgs:
			if !ok {
				rec := meta.record(StatusFailed)
				rec.LogPath = logFile.Path()
				rec.Error = fmt.Sprintf("serve 进程在运行中退出: %v", sess.exitErr)
				return m.recordRun(rec)
			}
			switch msg.Type {
			case "log":
				stream := msg.Stream
				if stream == "" {
					stream = "out"
				}
				logFile.WriteLine(stream, msg.Line)
				if req.OnLine != nil {
					req.OnLine(stream, msg.Line)
				}
			case "done":
				if msg.RunID != "" && msg.RunID != meta.RunID {
					logFile.WriteLine("err", "忽略了其他运行的 done: "+msg.RunID)
					continue
				}
				rec := meta.record(StatusOK)
				rec.LogPath = logFile.Path()
				rec.Code = msg.Code
				rec.TaskSkewMs = msg.SkewMs
				rec.HasTaskSkew = true
				if msg.Code != 0 {
					rec.Status = StatusFailed
					rec.Error = fmt.Sprintf("任务自报退出码 %d", msg.Code)
				}
				return m.recordRun(rec)
			case "progress", "pong":
				// 进度与心跳不影响运行结果。
			default:
				logFile.WriteLine("err", fmt.Sprintf("未知消息类型 %q，已忽略", msg.Type))
			}
		case <-timeoutC:
			_ = sess.send(map[string]any{"type": "cancel", "run_id": meta.RunID})
			rec := meta.record(StatusTimeout)
			rec.LogPath = logFile.Path()
			rec.Error = fmt.Sprintf("超过 %d 秒未返回 done，已请求取消", req.Task.Describe.TimeoutSec)
			return m.recordRun(rec)
		case <-ctx.Done():
			_ = sess.send(map[string]any{"type": "cancel", "run_id": meta.RunID})
			rec := meta.record(StatusFailed)
			rec.LogPath = logFile.Path()
			rec.Error = "运行被取消: " + ctx.Err().Error()
			return m.recordRun(rec)
		}
	}
}

// Cancel 请求取消一次正在进行的运行。
func (m *ServeManager) Cancel(runID string) error {
	sess := m.session()
	if sess == nil {
		return fmt.Errorf("任务 %s 的 serve 进程未就绪", m.task.ID)
	}
	return sess.send(map[string]any{"type": "cancel", "run_id": runID})
}

// Shutdown 请求 serve 进程退出：先把 stopping 置位阻止重启，再等 3 秒，超时则强杀。
func (m *ServeManager) Shutdown(ctx context.Context) error {
	m.stopping.Store(true)
	sess := m.session()
	if sess == nil {
		return nil
	}

	if err := sess.send(map[string]any{"type": "shutdown"}); err != nil {
		// stdin 已断，进程可能已经退出，下面仍按退出等待处理。
		_ = terminateProcess(sess.cmd.Process)
	}

	select {
	case <-sess.exited:
		return nil
	case <-ctx.Done():
		_ = forceKillProcess(sess.cmd.Process)
		return ctx.Err()
	case <-time.After(shutdownGrace):
	}

	_ = terminateProcess(sess.cmd.Process)
	select {
	case <-sess.exited:
		return nil
	case <-time.After(graceKillTimeout):
		_ = forceKillProcess(sess.cmd.Process)
		return fmt.Errorf("任务 %s 的 serve 进程 %s 内未退出，已强杀", m.task.ID, shutdownGrace)
	}
}

// Stop 关闭 serve 进程并结束监督循环，之后这个管理器不再拉起新进程。
// 与 Shutdown 的区别是：它同时把停在异常/退避里的监督循环叫醒，让它看到 stopping 后退出。
func (m *ServeManager) Stop(ctx context.Context) error {
	err := m.Shutdown(ctx)
	m.Resume()
	return err
}

// recordRun 补上结束时刻并写入运行历史。
func (m *ServeManager) recordRun(rec RunRecord) (RunRecord, error) {
	rec.FinishedMs = time.Now().UTC().UnixMilli()
	if err := m.runner.history.Record(rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func (m *ServeManager) startSession(ctx context.Context) (*serveSession, error) {
	cmd := exec.Command(m.task.Path, "serve", "--ipc", "stdio")
	cmd.Dir = filepath.Dir(m.task.Path)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("任务 %s 的 serve 进程无法接 stdin: %w", m.task.ID, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("任务 %s 的 serve 进程无法接 stdout: %w", m.task.ID, err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("任务 %s 的 serve 进程无法接 stderr: %w", m.task.ID, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("任务 %s 的 serve 进程启动失败: %w", m.task.ID, err)
	}

	sess := &serveSession{
		cmd:    cmd,
		stdin:  stdin,
		msgs:   make(chan serveMsg, serveMsgBuffer),
		stop:   make(chan struct{}),
		exited: make(chan struct{}),
	}
	sess.readers.Add(2)
	go func() {
		defer sess.readers.Done()
		m.pumpStdout(sess, stdout)
	}()
	go func() {
		defer sess.readers.Done()
		m.pumpStderr(stderr)
	}()
	go func() {
		sess.readers.Wait()
		sess.exitErr = cmd.Wait()
		close(sess.exited)
		close(sess.msgs)
	}()

	timer := time.NewTimer(readyTimeout)
	defer timer.Stop()
	for {
		select {
		case msg, ok := <-sess.msgs:
			if !ok {
				return nil, fmt.Errorf("任务 %s 的 serve 进程在 ready 之前退出: %v", m.task.ID, sess.exitErr)
			}
			if msg.Ready {
				return sess, nil
			}
			m.appendServeLog("err", fmt.Sprintf("ready 之前的非握手消息: %+v", msg))
		case <-timer.C:
			sess.abandon()
			return nil, fmt.Errorf("任务 %s 的 serve 进程 %s 内未输出 ready", m.task.ID, readyTimeout)
		case <-ctx.Done():
			sess.abandon()
			return nil, fmt.Errorf("任务 %s 的 serve 启动被取消: %w", m.task.ID, ctx.Err())
		}
	}
}

func (m *ServeManager) pumpStdout(sess *serveSession, r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		var msg serveMsg
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			m.appendServeLog("out", "非协议输出: "+line)
			continue
		}
		select {
		case sess.msgs <- msg:
		case <-sess.stop:
			return
		}
	}
}

func (m *ServeManager) pumpStderr(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	for scanner.Scan() {
		m.appendServeLog("err", scanner.Text())
	}
}

// appendServeLog 把 serve 进程的运行时诊断写进 logs/<task-id>/serve.log。
func (m *ServeManager) appendServeLog(stream, line string) {
	dir := filepath.Join(m.runner.dir, "logs", safeSegment(m.task.ID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("任务 %s 创建 serve 日志目录失败: %v", m.task.ID, err)
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, "serve.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Printf("任务 %s 打开 serve 日志失败: %v", m.task.ID, err)
		return
	}
	defer file.Close()
	ts := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if _, err := fmt.Fprintf(file, "%s %s %s\n", ts, stream, line); err != nil {
		log.Printf("任务 %s 写 serve 日志失败: %v", m.task.ID, err)
	}
}

// serveSession 是一个正在运行的 serve 进程。
type serveSession struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	msgs  chan serveMsg
	stop  chan struct{}
	// exited 在进程退出且输出读完后关闭，exitErr 在此之前写入。
	exited  chan struct{}
	exitErr error

	writeMu  sync.Mutex
	readers  sync.WaitGroup
	stopOnce sync.Once
}

func (s *serveSession) send(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("序列化消息失败: %w", err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.stdin.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("写入 serve 进程 stdin 失败: %w", err)
	}
	return nil
}

// abandon 放弃一个启动失败的会话：杀掉进程并停止投递消息。
func (s *serveSession) abandon() {
	s.stopOnce.Do(func() { close(s.stop) })
	_ = terminateProcess(s.cmd.Process)
	select {
	case <-s.exited:
	case <-time.After(graceKillTimeout):
		_ = forceKillProcess(s.cmd.Process)
	}
}
