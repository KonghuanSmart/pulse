package luaexec

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeScript 把 Lua 源码写进临时目录，返回脚本路径。
func writeScript(t *testing.T, dir, name, source string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("写入脚本 %s 失败: %v", path, err)
	}
	return path
}

// runLua 跑一次脚本并收集日志行，行格式为「流 内容」。
func runLua(t *testing.T, m *Manager, path, taskID string, targetMs int64) (Result, []string) {
	t.Helper()
	lines := make([]string, 0, 8)
	res := m.Run(context.Background(), Request{
		TaskID:     taskID,
		ScriptPath: path,
		RunID:      "r-test-" + taskID,
		TargetMs:   targetMs,
		Params:     map[string]string{"who": "world"},
		OnLine: func(stream, line string) {
			lines = append(lines, stream+" "+line)
		},
	})
	return res, lines
}

func TestWaitUntilPrecision(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(dir, nil)
	source := `
local skew = pulse.wait_until(pulse.target_ms + 50)
pulse.log(string.format("%.3f", skew))
pulse.log(pulse.run_id, pulse.args.who, tostring(pulse.target_ms))
`
	path := writeScript(t, dir, "precise.lua", source)
	targetMs := time.Now().UTC().UnixMilli()

	res, lines := runLua(t, manager, path, "precise", targetMs)
	if res.Status != StatusOK {
		t.Fatalf("状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 2 {
		t.Fatalf("日志行 = %v，期望 2 行", lines)
	}

	skew, err := strconv.ParseFloat(strings.TrimPrefix(lines[0], "out "), 64)
	if err != nil {
		t.Fatalf("解析偏差 %q 失败: %v", lines[0], err)
	}
	if skew > 5 || skew < -5 {
		t.Errorf("wait_until 偏差 %.3fms，要求 |偏差| <= 5ms", skew)
	}

	if want := fmt.Sprintf("out r-test-precise world %d", targetMs); lines[1] != want {
		t.Errorf("运行上下文日志 = %q，期望 %q", lines[1], want)
	}
}

func TestScriptErrorBecomesFailure(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(dir, nil)
	path := writeScript(t, dir, "boom.lua", `
pulse.log("before")
error("boom")
`)

	res, lines := runLua(t, manager, path, "boom", 0)
	if res.Status != StatusFailed {
		t.Fatalf("状态 = %s，期望 %s", res.Status, StatusFailed)
	}
	if !strings.Contains(res.Error, "boom") {
		t.Errorf("错误信息 %q 未包含 Lua 报错内容", res.Error)
	}
	if res.Code == 0 {
		t.Errorf("失败运行的退出码应为非 0")
	}
	if len(lines) != 1 || lines[0] != "out before" {
		t.Errorf("日志行 = %v，期望只保留报错前的一行", lines)
	}
}

func TestScriptTimeout(t *testing.T) {
	dir := t.TempDir()
	manager := NewManager(dir, nil)
	path := writeScript(t, dir, "spin.lua", "while true do end\n")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	res := manager.Run(ctx, Request{TaskID: "spin", ScriptPath: path, RunID: "r-spin"})
	if res.Status != StatusTimeout {
		t.Fatalf("状态 = %s，期望 %s（错误 %s）", res.Status, StatusTimeout, res.Error)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("死循环脚本耗时 %s，超时没有被及时打断", elapsed)
	}
}

func TestStorePersists(t *testing.T) {
	dir := t.TempDir()
	setPath := writeScript(t, dir, "store_set.lua", `
pulse.store.set("token", "v1")
pulse.log(pulse.store.get("token"))
`)

	first := NewManager(dir, nil)
	res, lines := runLua(t, first, setPath, "store-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("写入状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 || lines[0] != "out v1" {
		t.Fatalf("日志行 = %v，期望读取到 v1", lines)
	}
	if _, err := os.Stat(filepath.Join(dir, "lua-store", "store-task.json")); err != nil {
		t.Fatalf("持久化文件未生成: %v", err)
	}

	getPath := writeScript(t, dir, "store_get.lua", `
pulse.log(tostring(pulse.store.get("token")))
pulse.store.del("token")
pulse.log(tostring(pulse.store.get("token")))
`)

	// 新的 Manager 等价于面板重启后重新加载。
	second := NewManager(dir, nil)
	res, lines = runLua(t, second, getPath, "store-task", 0)
	if res.Status != StatusOK {
		t.Fatalf("读取状态 %s，错误 %s", res.Status, res.Error)
	}
	want := []string{"out v1", "out nil"}
	if len(lines) != len(want) {
		t.Fatalf("日志行 = %v，期望 %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("第 %d 行 = %q，期望 %q", i+1, lines[i], want[i])
		}
	}
}

func TestExecRunTimeout(t *testing.T) {
	dir := t.TempDir()
	name, args := blockingCommand()
	source := fmt.Sprintf(`
local r = pulse.exec.run(%q, %s, 1)
pulse.log(tostring(r.code), tostring(r.timed_out))
`, name, luaStringList(args))

	path := writeScript(t, dir, "exec.lua", source)
	manager := NewManager(dir, nil)

	start := time.Now()
	res, lines := runLua(t, manager, path, "exec", 0)
	if res.Status != StatusOK {
		t.Fatalf("脚本本身应正常结束，状态 %s，错误 %s", res.Status, res.Error)
	}
	if len(lines) != 1 || lines[0] != "out -1 true" {
		t.Fatalf("日志行 = %v，期望超时并返回 -1", lines)
	}
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Errorf("exec.run 超时后耗时 %s，超时没有被及时打断", elapsed)
	}
}

// blockingCommand 返回一个会阻塞很久的命令，用于验证 exec.run 的超时。
// 选用只有一个进程的写法，被强杀时不会留下孙进程占住测试目录。
func blockingCommand() (string, []string) {
	if runtime.GOOS == "windows" {
		return "powershell", []string{"-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 30"}
	}
	return "sleep", []string{"30"}
}

// luaStringList 把字符串切片写成 Lua 数组字面量。
func luaStringList(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		quoted[i] = strconv.Quote(item)
	}
	return "{" + strings.Join(quoted, ", ") + "}"
}
