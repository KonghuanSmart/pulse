package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pulse/internal/luaexec"
	"pulse/internal/task"
)

func TestRunLuaPhaseRecorded(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "lifecycle.lua")
	source := `-- @setup
pulse.setup(function()
  pulse.log("setup-ran", pulse.phase())
end)
pulse.run(function()
  pulse.log("run-ran", pulse.phase())
end)
`
	if err := os.WriteFile(script, []byte(source), 0o644); err != nil {
		t.Fatalf("写入脚本失败: %v", err)
	}
	r, err := New(dir, 30)
	if err != nil {
		t.Fatalf("创建 Runner 失败: %v", err)
	}
	tk := task.Task{Path: script, Spec: task.Spec{Name: "配置任务", Cron: "0 1 0 * * *", TimeoutSec: 30}}
	now := time.Now().UTC().UnixMilli()

	setupRec, err := r.RunLua(context.Background(), LuaRequest{
		Task: tk,
		Meta: Meta{TaskID: "t-life", RunID: "r-setup", ScheduledMs: now, Phase: luaexec.PhaseSetup},
	})
	if err != nil {
		t.Fatalf("运行配置阶段失败: %v", err)
	}
	if setupRec.Status != StatusOK {
		t.Fatalf("配置阶段状态 = %s，错误 %s", setupRec.Status, setupRec.Error)
	}
	if setupRec.Phase != luaexec.PhaseSetup {
		t.Errorf("配置阶段记录 Phase = %q，期望 setup", setupRec.Phase)
	}
	raw, err := os.ReadFile(r.LogPath("t-life", "r-setup"))
	if err != nil {
		t.Fatalf("读取配置阶段日志失败: %v", err)
	}
	if !strings.Contains(string(raw), "out setup-ran setup") {
		t.Errorf("配置阶段日志缺少回调输出: %s", raw)
	}
	if strings.Contains(string(raw), "run-ran") {
		t.Errorf("配置阶段不应执行运行回调: %s", raw)
	}

	runRec, err := r.RunLua(context.Background(), LuaRequest{
		Task: tk,
		Meta: Meta{TaskID: "t-life", RunID: "r-run", ScheduledMs: now},
	})
	if err != nil {
		t.Fatalf("运行普通阶段失败: %v", err)
	}
	if runRec.Status != StatusOK {
		t.Fatalf("普通运行状态 = %s，错误 %s", runRec.Status, runRec.Error)
	}
	if runRec.Phase != "" {
		t.Errorf("普通运行记录 Phase = %q，期望留空", runRec.Phase)
	}
	raw, err = os.ReadFile(r.LogPath("t-life", "r-run"))
	if err != nil {
		t.Fatalf("读取普通运行日志失败: %v", err)
	}
	if !strings.Contains(string(raw), "out run-ran run") {
		t.Errorf("普通运行日志缺少运行回调输出: %s", raw)
	}
}

func TestRunLuaFailureWrittenToLog(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fail.lua")
	const message = "缺少登录凭据，请到任务详情点重新配置"
	if err := os.WriteFile(script, []byte("error("+`"`+message+`"`+")\n"), 0o644); err != nil {
		t.Fatalf("写入脚本失败: %v", err)
	}
	r, err := New(dir, 30)
	if err != nil {
		t.Fatalf("创建 Runner 失败: %v", err)
	}
	rec, err := r.RunLua(context.Background(), LuaRequest{
		Task: task.Task{Path: script, Spec: task.Spec{Name: "失败任务", Cron: "0 1 0 * * *", TimeoutSec: 30}},
		Meta: Meta{TaskID: "t-fail", RunID: "r-fail", ScheduledMs: time.Now().UTC().UnixMilli()},
	})
	if err != nil {
		t.Fatalf("运行脚本失败: %v", err)
	}
	if rec.Status != StatusFailed {
		t.Fatalf("状态 = %s，期望 failed", rec.Status)
	}
	if !strings.Contains(rec.Error, message) {
		t.Errorf("运行记录错误 = %q，期望包含 %q", rec.Error, message)
	}
	raw, err := os.ReadFile(r.LogPath("t-fail", "r-fail"))
	if err != nil {
		t.Fatalf("读取运行日志失败: %v", err)
	}
	if !strings.Contains(string(raw), "err ") || !strings.Contains(string(raw), message) {
		t.Errorf("运行日志应写入失败原因，实际: %s", raw)
	}
}
