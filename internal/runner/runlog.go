package runner

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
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

// serveLogName 是 serve 进程运行时诊断的日志文件名。
const serveLogName = "serve.log"

// maxServeLogBytes 是单个 serve.log 的大小上限，超出时只保留尾部。
const maxServeLogBytes = 1 << 20

// logTailMaxBytes 是一次尾部读取在内存里最多保留的字节数。
const logTailMaxBytes = 4 << 20

// logTailFirstWindow 是回读日志尾部时的初始字节窗口，行数与字节上限都未饱和时成倍扩大。
const logTailFirstWindow = 256 << 10

// logScanChunk 是增量统计行数时每次读取的字节数。
const logScanChunk = 256 << 10

// logCountMaxEntries 是行数缓存最多保留的日志路径数，超出时淘汰最久未用的条目。
const logCountMaxEntries = 64

// DefaultLogTailLines 是读取运行日志时默认保留的尾部行数。
const DefaultLogTailLines = 2000

// truncatedMark 追加在被截断的超长行末尾，说明这一行并没有完整写进日志。
const truncatedMark = " …（超长部分已截断）"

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

// LogTail 是一次运行日志的尾部窗口：只保留最近若干行，并报告总行数与被省略的行数。
type LogTail struct {
	Lines   []LogLine
	Total   int
	Dropped int
}

// ReadLogTail 读取任务某次运行的日志尾部，最多保留 maxLines 行与 logTailMaxBytes 字节；
// maxLines<=0 时用 DefaultLogTailLines。文件不存在（例如已被裁剪掉）时返回空结果。
// 总行数只统计上次扫描之后的新增字节，行内容则始终从文件当前内容里回读。
func (r *Runner) ReadLogTail(taskID, runID string, maxLines int) (LogTail, error) {
	if maxLines <= 0 {
		maxLines = DefaultLogTailLines
	}
	path := r.LogPath(taskID, runID)
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LogTail{}, nil
		}
		return LogTail{}, fmt.Errorf("读取运行日志 %s 失败: %w", path, err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return LogTail{}, fmt.Errorf("读取运行日志 %s 失败: %w", path, err)
	}
	total, err := r.counts.count(file, path, info)
	if err != nil {
		return LogTail{}, fmt.Errorf("读取运行日志 %s 失败: %w", path, err)
	}
	lines, err := readLogTailLines(file, info.Size(), maxLines)
	if err != nil {
		return LogTail{}, fmt.Errorf("读取运行日志 %s 失败: %w", path, err)
	}
	return LogTail{Lines: lines, Total: total, Dropped: total - len(lines)}, nil
}

// readLogTailLines 从文件尾部回读最后若干行：先读一个字节窗口，行数与字节上限
// 任一未饱和就向前扩大窗口，直到饱和或回到文件开头，结果与顺序扫描整份文件一致。
func readLogTailLines(file *os.File, size int64, maxLines int) ([]LogLine, error) {
	window := int64(logTailFirstWindow)
	for {
		start := size - window
		if start < 0 {
			start = 0
		}
		lines, saturated, err := readLogTailWindow(file, start, size, maxLines)
		if err != nil {
			return nil, err
		}
		if start == 0 || saturated {
			return lines, nil
		}
		window *= 4
	}
}

// readLogTailWindow 读取 [start,size) 里从 start 之后第一个换行开始的行，并按
// maxLines 与 logTailMaxBytes 裁剪出窗口。saturated 表示裁剪已丢弃过行，说明
// 窗口上限已经生效，再往前读不会改变结果。
func readLogTailWindow(file *os.File, start, size int64, maxLines int) ([]LogLine, bool, error) {
	reader := bufio.NewReaderSize(io.NewSectionReader(file, start, size-start), 64*1024)
	if start > 0 {
		if _, _, err := readBoundedLine(reader, maxLineBytes); err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
	}
	lines := make([]LogLine, 0, min(maxLines, 512))
	kept := 0
	saturated := false
	for {
		line, _, readErr := readBoundedLine(reader, maxLineBytes)
		if len(line) > 0 {
			parsed := parseLogLine(string(line))
			lines = append(lines, parsed)
			kept += len(parsed.Text)
			for len(lines) > maxLines || (kept > logTailMaxBytes && len(lines) > 1) {
				kept -= len(lines[0].Text)
				lines = lines[1:]
				saturated = true
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return nil, false, readErr
			}
			return lines, saturated, nil
		}
	}
}

// logLineCounter 按日志路径缓存已扫描的进度，使总行数只需读取上次扫描之后的新增字节。
// 缓存里只有偏移与行数，不含行内容：文件始终是唯一真相，文件变短或被改写时丢弃
// 进度从头上重算。条目数有上限，超限时淘汰最久未用的路径，所以已结束、已清理的
// 运行会自动被淘汰；日志被删除后又重建的路径也会因大小回退重新统计。
type logLineCounter struct {
	mu      sync.Mutex
	entries map[string]logLineCount
}

// logLineCount 是一条日志路径的扫描进度：size 为进度对应的文件大小，offset 为最后一个
// 换行之后的位置，lines 为 offset 之前非空行的行数。
type logLineCount struct {
	size    int64
	offset  int64
	lines   int
	modTime time.Time
	used    time.Time
}

// count 返回文件当前的总行数，包含末尾尚未换行的半行。
func (c *logLineCounter) count(file *os.File, path string, info os.FileInfo) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	size := info.Size()
	entry, ok := c.entries[path]
	if ok && (size < entry.size || (size == entry.size && !entry.modTime.Equal(info.ModTime()))) {
		ok = false
	}
	if !ok {
		entry = logLineCount{}
	}
	lines, offset, err := scanLogLines(file, entry.offset, size, entry.lines)
	if err != nil {
		return 0, err
	}
	half, err := trailingLogLine(file, offset, size)
	if err != nil {
		return 0, err
	}
	c.save(path, logLineCount{size: size, offset: offset, lines: lines, modTime: info.ModTime(), used: time.Now()})
	return lines + half, nil
}

// save 写入一条进度，条目数达到上限时先淘汰最久未用的一条。
func (c *logLineCounter) save(path string, entry logLineCount) {
	if c.entries == nil {
		c.entries = make(map[string]logLineCount)
	}
	if _, ok := c.entries[path]; !ok && len(c.entries) >= logCountMaxEntries {
		oldest := ""
		var oldestUsed time.Time
		for key, e := range c.entries {
			if oldest == "" || e.used.Before(oldestUsed) {
				oldest, oldestUsed = key, e.used
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[path] = entry
}

// forget 丢弃一条日志路径的进度，日志被清空后不必再沿用旧偏移。
func (c *logLineCounter) forget(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, path)
}

// scanLogLines 从 offset 扫描到 size，返回累计的非空行数与最后一个换行之后的位置。
// 与顺序读全文一致：空行、以及只含 \r 的行都不算一行。
func scanLogLines(file *os.File, offset, size int64, lines int) (int, int64, error) {
	buf := make([]byte, logScanChunk)
	segStart := offset
	for pos := offset; pos < size; {
		n, err := file.ReadAt(buf, pos)
		if n > 0 {
			data := buf[:n]
			start := 0
			for {
				idx := bytes.IndexByte(data[start:], '\n')
				if idx < 0 {
					break
				}
				end := start + idx
				if end > start && !(end-start == 1 && data[start] == '\r') {
					lines++
				}
				start = end + 1
			}
			if start > 0 {
				segStart = pos + int64(start)
			}
			pos += int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, 0, err
		}
	}
	return lines, segStart, nil
}

// trailingLogLine 报告最后一个换行之后的半行是否算作一行：内容为空或只有 \r 时不算。
func trailingLogLine(file *os.File, offset, size int64) (int, error) {
	if size <= offset {
		return 0, nil
	}
	if size > offset+1 {
		return 1, nil
	}
	var b [1]byte
	if _, err := file.ReadAt(b[:], offset); err != nil {
		return 0, err
	}
	if b[0] == '\r' {
		return 0, nil
	}
	return 1, nil
}

// ClearLog 删除任务某次运行的日志文件；文件已不在时视为已清空。
// 运行历史记录不受影响，界面仍能看到这次运行的状态与偏差。
func (r *Runner) ClearLog(taskID, runID string) error {
	path := r.LogPath(taskID, runID)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除运行日志 %s 失败: %w", path, err)
	}
	r.counts.forget(path)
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

// sweepLogFiles 删除 logs/<task-id>/ 下修改时间早于 cutoff 的运行日志。
// serve.log 不按时间删，改由 trimServeLogs 截断尾部。
func sweepLogFiles(root string, cutoff time.Time) {
	logsDir := filepath.Join(root, "logs")
	taskDirs, err := os.ReadDir(logsDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("清理过期运行日志时读取 %s 失败: %v", logsDir, err)
		}
		return
	}
	for _, taskDir := range taskDirs {
		if !taskDir.IsDir() {
			continue
		}
		dir := filepath.Join(logsDir, taskDir.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			log.Printf("清理过期运行日志时读取 %s 失败: %v", dir, err)
			continue
		}
		for _, file := range files {
			if file.IsDir() || file.Name() == serveLogName {
				continue
			}
			info, err := file.Info()
			if err != nil {
				continue
			}
			if !info.ModTime().Before(cutoff) {
				continue
			}
			if err := os.Remove(filepath.Join(dir, file.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("删除过期运行日志 %s 失败: %v", filepath.Join(dir, file.Name()), err)
			}
		}
	}
}

// trimServeLogs 把所有超限的 serve.log 截断到只保留尾部 maxBytes 字节。
func trimServeLogs(root string, maxBytes int64) {
	matches, err := filepath.Glob(filepath.Join(root, "logs", "*", serveLogName))
	if err != nil {
		log.Printf("清理 serve 日志时匹配 %s 失败: %v", filepath.Join(root, "logs"), err)
		return
	}
	for _, path := range matches {
		trimFileTail(path, maxBytes)
	}
}

// trimFileTail 把超限文件截断成只保留尾部 maxBytes 字节，并从第一个换行之后开始。
func trimFileTail(path string, maxBytes int64) {
	info, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("截断日志 %s 失败: %v", path, err)
		}
		return
	}
	if info.Size() <= maxBytes {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		log.Printf("截断日志 %s 失败: %v", path, err)
		return
	}
	tail := make([]byte, maxBytes)
	_, readErr := file.ReadAt(tail, info.Size()-maxBytes)
	file.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		log.Printf("截断日志 %s 失败: %v", path, readErr)
		return
	}
	if idx := bytes.IndexByte(tail, '\n'); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		log.Printf("截断日志 %s 失败: %v", path, err)
		return
	}
	defer out.Close()
	if _, err := out.Write(tail); err != nil {
		log.Printf("截断日志 %s 失败: %v", path, err)
	}
}

// readBoundedLine 读取一行，超过 max 字节的部分读完丢弃并标记 truncated：
// 管道必须一直被排空，否则子进程会因写满缓冲区而阻塞。
// 返回的内容不含行尾换行符；err 为 io.EOF 表示已读到文件结束。
func readBoundedLine(r *bufio.Reader, max int) (line []byte, truncated bool, err error) {
	for {
		frag, fragErr := r.ReadSlice('\n')
		if len(frag) > 0 {
			if len(line)+len(frag) > max {
				if room := max - len(line); room > 0 {
					line = append(line, frag[:room]...)
				}
				truncated = true
			} else {
				line = append(line, frag...)
			}
		}
		if fragErr == bufio.ErrBufferFull {
			continue
		}
		return trimLineEnd(line), truncated, fragErr
	}
}

// trimLineEnd 去掉行尾的换行符（兼容 CRLF）。
func trimLineEnd(line []byte) []byte {
	line = bytes.TrimSuffix(line, []byte("\n"))
	return bytes.TrimSuffix(line, []byte("\r"))
}

// truncateLine 把超过 maxLineBytes 的单行截断并标记。
// exec 与 serve 侧由 readBoundedLine 完成，Lua 在面板进程内直接产生行，要按同一上限截断。
func truncateLine(line string) string {
	if len(line) <= maxLineBytes {
		return line
	}
	cut := maxLineBytes
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut] + truncatedMark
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
