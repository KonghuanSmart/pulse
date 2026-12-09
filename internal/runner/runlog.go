package runner

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// LogLine 是运行日志里的一行：写入时间、流与内容。
type LogLine struct {
	At     time.Time
	Stream string
	Text   string
}

// RunLog 是一次运行的日志文件，按行追加，行格式为「时间戳 流 内容」。
type RunLog struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	firstErr error
}

// openRunLog 创建（或追加）logs/<task-id>/<run-id>.log。
func openRunLog(root, taskID, runID string) (*RunLog, error) {
	dir := filepath.Join(root, "logs", safeSegment(taskID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建任务 %s 的日志目录 %s 失败: %w", taskID, dir, err)
	}
	path := filepath.Join(dir, safeSegment(runID)+".log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("打开运行 %s 的日志文件 %s 失败: %w", runID, path, err)
	}
	return &RunLog{file: file, path: path}, nil
}

// WriteLine 写入一行日志。
func (l *RunLog) WriteLine(stream, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return
	}
	ts := time.Now().UTC().Format(logTimeLayout)
	if _, err := fmt.Fprintf(l.file, "%s %s %s\n", ts, stream, line); err != nil && l.firstErr == nil {
		l.firstErr = fmt.Errorf("写入日志 %s 失败: %w", l.path, err)
	}
}

// Path 返回日志文件路径。
func (l *RunLog) Path() string { return l.path }

// Close 关闭日志文件，返回首次写失败的错误。
func (l *RunLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var err error
	if l.file != nil {
		err = l.file.Close()
		l.file = nil
	}
	if l.firstErr != nil {
		return l.firstErr
	}
	return err
}

// safeSegment 把 ID 转成安全的文件/目录名片段。
func safeSegment(s string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	s = strings.TrimSpace(replacer.Replace(s))
	if s == "" || s == "." || s == ".." {
		return "unnamed"
	}
	return s
}

// logTimeLayout 是日志行时间戳的格式。
const logTimeLayout = "2006-01-02T15:04:05.000Z"

// LogPath 返回任务某次运行的日志文件路径。
func (r *Runner) LogPath(taskID, runID string) string {
	return filepath.Join(r.dir, "logs", safeSegment(taskID), safeSegment(runID)+".log")
}

// ReadLog 读取任务某次运行的日志文件；文件不存在时返回空结果。
func (r *Runner) ReadLog(taskID, runID string) ([]LogLine, error) {
	path := r.LogPath(taskID, runID)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取运行日志 %s 失败: %w", path, err)
	}
	lines := make([]LogLine, 0, 64)
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		lines = append(lines, parseLogLine(line))
	}
	return lines, nil
}

// ClearLog 删除任务某次运行的日志文件；文件已不在时视为已清空。
// 运行历史记录不受影响，界面仍能看到这次运行的状态与偏差。
func (r *Runner) ClearLog(taskID, runID string) error {
	path := r.LogPath(taskID, runID)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除运行日志 %s 失败: %w", path, err)
	}
	return nil
}

// RemoveLogs 删除任务的全部运行日志目录 logs/<task-id>；目录不存在时视为已删完。
func (r *Runner) RemoveLogs(taskID string) error {
	dir := filepath.Join(r.dir, "logs", safeSegment(taskID))
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("删除任务 %s 的日志目录 %s 失败: %w", taskID, dir, err)
	}
	return nil
}

// parseLogLine 拆分「时间戳 流 内容」格式的一行；不合格式时整行当作内容。
func parseLogLine(line string) LogLine {
	fields := strings.SplitN(line, " ", 3)
	if len(fields) < 3 {
		return LogLine{Stream: "out", Text: line}
	}
	at, err := time.Parse(logTimeLayout, fields[0])
	if err != nil {
		return LogLine{Stream: "out", Text: line}
	}
	return LogLine{At: at, Stream: fields[1], Text: fields[2]}
}
