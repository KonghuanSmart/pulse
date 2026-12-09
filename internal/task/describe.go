package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// DescribeTimeout 是 describe 子命令的预算，超过即视为任务不可用。
const DescribeTimeout = 5 * time.Second

// ProbeResult 是一次 describe 探测的结果。
type ProbeResult struct {
	Describe Describe
	Hash     string
	// Raw 是 describe 输出的原始一行 JSON。
	Raw      string
	Duration time.Duration
}

// Probe 运行 <exe> describe，解析并校验元数据。
func Probe(ctx context.Context, exePath string) (ProbeResult, error) {
	if !PathExists(exePath) {
		return ProbeResult{}, fmt.Errorf("任务 %s 不存在或不是文件", exePath)
	}

	ctx, cancel := context.WithTimeout(ctx, DescribeTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, exePath, "describe")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	runErr := cmd.Run()
	duration := time.Since(start)

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ProbeResult{}, fmt.Errorf("任务 %s 的 describe 超过 %s 未返回", exePath, DescribeTimeout)
	}
	if ctx.Err() != nil {
		return ProbeResult{}, fmt.Errorf("任务 %s 的 describe 被取消: %w", exePath, ctx.Err())
	}
	if runErr != nil {
		return ProbeResult{}, fmt.Errorf("任务 %s 的 describe 执行失败: %w（stderr: %s）", exePath, runErr, tailText(stderr.String()))
	}

	line, err := singleJSONLine(stdout.String())
	if err != nil {
		return ProbeResult{}, fmt.Errorf("任务 %s 的 describe 输出不合规: %w", exePath, err)
	}
	var d Describe
	if err := json.Unmarshal([]byte(line), &d); err != nil {
		return ProbeResult{}, fmt.Errorf("任务 %s 的 describe 输出不是合法 JSON: %w（内容: %s）", exePath, err, truncate(line, 200))
	}
	if err := d.Validate(); err != nil {
		return ProbeResult{}, fmt.Errorf("任务 %s 的 describe 元数据不合规: %w", exePath, err)
	}
	return ProbeResult{Describe: d, Hash: d.Hash(), Raw: line, Duration: duration}, nil
}

// singleJSONLine 要求 stdout 恰好是一行非空内容，其余诊断信息应写 stderr。
func singleJSONLine(out string) (string, error) {
	lines := make([]string, 0, 2)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	switch len(lines) {
	case 0:
		return "", fmt.Errorf("stdout 没有任何内容")
	case 1:
		return lines[0], nil
	default:
		return "", fmt.Errorf("stdout 有 %d 行非空内容，describe 只能输出一行 JSON", len(lines))
	}
}

func tailText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "无"
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return truncate(strings.Join(lines, " | "), 300)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
