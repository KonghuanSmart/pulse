package runner

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"pulse/internal/luaexec"
	"pulse/internal/task"
)

// TestRunLuaRedactsQRInLog 验证 ctl 事件仍写进运行日志、但二维码内容已脱敏，
// 普通输出行不受影响；界面回调拿到的仍是原值。
func TestRunLuaRedactsQRInLog(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "qr.lua")
	const value = "https://example.com/device?code=secret-token"
	source := strings.Join([]string{
		`pulse.log("before")`,
		`pulse.emit("qr", { value = "` + value + `", title = "扫码登录", hint = "用手机扫一扫", expires_in = 300 })`,
		`pulse.emit("qr", { close = true })`,
		`pulse.warn("after")`,
	}, "\n")
	if err := os.WriteFile(script, []byte(source), 0o644); err != nil {
		t.Fatalf("写入脚本 %s 失败: %v", script, err)
	}

	r, err := New(dir, 30)
	if err != nil {
		t.Fatalf("创建 Runner 失败: %v", err)
	}
	meta := Meta{TaskID: "qr-task", RunID: "r-qr", ScheduledMs: time.Now().UTC().UnixMilli()}

	events := make([]string, 0, 2)
	rec, err := r.RunLua(context.Background(), LuaRequest{
		Task: task.Task{Path: script, Spec: task.Spec{Name: "qr", Cron: "0 1 0 * * *", TimeoutSec: 30}},
		Meta: meta,
		OnLine: func(stream, line string) {
			if stream == luaexec.EventStream {
				events = append(events, line)
			}
		},
	})
	if err != nil {
		t.Fatalf("运行 Lua 任务失败: %v", err)
	}
	if rec.Status != StatusOK {
		t.Fatalf("状态 = %s，期望 %s（错误 %s）", rec.Status, StatusOK, rec.Error)
	}

	if len(events) != 2 {
		t.Fatalf("界面应收到 2 条事件，实际 %v", events)
	}
	if !strings.Contains(events[0], "secret-token") {
		t.Errorf("界面拿到的应是原值，实际 %q", events[0])
	}

	raw, err := os.ReadFile(r.LogPath(meta.TaskID, meta.RunID))
	if err != nil {
		t.Fatalf("读取运行日志失败: %v", err)
	}
	logged := string(raw)
	if strings.Contains(logged, "secret-token") {
		t.Errorf("运行日志里不应出现二维码内容: %s", logged)
	}
	if !strings.Contains(logged, "<已隐藏 "+strconv.Itoa(len(value))+" 字节>") {
		t.Errorf("运行日志里应留下带字节数的占位文本: %s", logged)
	}
	for _, want := range []string{"out before", "err after", "ctl ", "扫码登录", `"close":true`} {
		if !strings.Contains(logged, want) {
			t.Errorf("运行日志缺少 %q: %s", want, logged)
		}
	}
	if lines := strings.Count(logged, "\n"); lines != 4 {
		t.Errorf("运行日志应有 4 行（2 条普通行 + 2 条事件行），实际 %d 行: %s", lines, logged)
	}
}

// TestRunLuaInputValuesNotInLog 验证 pulse.input 提交的值只作为返回值交给脚本，
// 不写进运行日志；运行成功且脚本能拿到值。
func TestRunLuaInputValuesNotInLog(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "input.lua")
	const value = "secret-code-123"
	source := `
local form = pulse.input({ title = "登录", hint = "输入密码", fields = { { key = "password", label = "密码", type = "password" } } })
pulse.log("after", form.password == "secret-code-123" and "ok" or "bad")
`
	if err := os.WriteFile(script, []byte(source), 0o644); err != nil {
		t.Fatalf("写入脚本 %s 失败: %v", script, err)
	}

	r, err := New(dir, 30)
	if err != nil {
		t.Fatalf("创建 Runner 失败: %v", err)
	}
	meta := Meta{TaskID: "input-task", RunID: "r-input", ScheduledMs: time.Now().UTC().UnixMilli()}
	rec, err := r.RunLua(context.Background(), LuaRequest{
		Task: task.Task{Path: script, Spec: task.Spec{Name: "input", Cron: "0 1 0 * * *", TimeoutSec: 30}},
		Meta: meta,
		OnInput: func(req luaexec.InputRequest) (<-chan map[string]string, error) {
			reply := make(chan map[string]string, 1)
			reply <- map[string]string{"password": value}
			return reply, nil
		},
	})
	if err != nil {
		t.Fatalf("运行 Lua 任务失败: %v", err)
	}
	if rec.Status != StatusOK {
		t.Fatalf("状态 = %s，期望 %s（错误 %s）", rec.Status, StatusOK, rec.Error)
	}

	raw, err := os.ReadFile(r.LogPath(meta.TaskID, meta.RunID))
	if err != nil {
		t.Fatalf("读取运行日志失败: %v", err)
	}
	logged := string(raw)
	if strings.Contains(logged, value) {
		t.Errorf("运行日志里不应出现输入值: %s", logged)
	}
	if !strings.Contains(logged, "out after ok") {
		t.Errorf("脚本没有拿到提交值: %s", logged)
	}
}
