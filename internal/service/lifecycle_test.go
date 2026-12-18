package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pulse/internal/luaexec"
	"pulse/internal/runner"
	"pulse/internal/task"
)

const lifecycleScript = `-- @name 配置任务
-- @cron 0 1 0 * * *
-- @setup
pulse.setup(function()
  pulse.log("setup-ran", pulse.phase())
end)
pulse.run(function()
  pulse.log("run-ran", pulse.phase())
end)
`

func addTaskScript(t *testing.T, scanDir, dirName, script string) {
	t.Helper()
	dir := filepath.Join(scanDir, dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建任务目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, task.EntryFileName), []byte(script), 0o644); err != nil {
		t.Fatalf("写入入口脚本失败: %v", err)
	}
}

func drainRuns(t *testing.T, core *Core) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !core.WaitRuns(ctx) {
		t.Fatalf("等待运行结束超时")
	}
}

func TestSetupTaskAndRunRowPhase(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTaskScript(t, scanDir, "配置任务", lifecycleScript)
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	if !tk.HasSetup {
		t.Fatalf("脚本声明了 @setup，任务应标记 HasSetup")
	}
	if core.RunningCount() != 0 {
		t.Fatalf("扫描任务不应自动触发运行")
	}
	if records, err := core.AllRecords(); err != nil || len(records) != 0 {
		t.Fatalf("扫描任务不应产生运行记录，实际 %v（err=%v）", records, err)
	}

	pulse := NewPulse(core)
	list, err := pulse.ListTasks()
	if err != nil {
		t.Fatalf("读取任务列表失败: %v", err)
	}
	if len(list.Tasks) != 1 || !list.Tasks[0].HasSetup {
		t.Fatalf("TaskRow 应带 HasSetup 标记: %+v", list.Tasks)
	}

	// 不要求任务启用。
	if err := core.SetEnabled(tk.ID, false); err != nil {
		t.Fatalf("停用任务失败: %v", err)
	}
	if err := pulse.SetupTask(tk.ID); err != nil {
		t.Fatalf("SetupTask 失败: %v", err)
	}
	drainRuns(t, core)

	records, err := core.AllRecords()
	if err != nil {
		t.Fatalf("读取运行历史失败: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("配置阶段应产生 1 条记录，实际 %d", len(records))
	}
	setupRec := records[0]
	if setupRec.Phase != luaexec.PhaseSetup || setupRec.Status != runner.StatusOK || !setupRec.Manual {
		t.Fatalf("配置阶段记录不对: %+v", setupRec)
	}
	tail, err := core.ReadLogTail(tk.ID, setupRec.RunID, 10)
	if err != nil {
		t.Fatalf("读取配置阶段日志失败: %v", err)
	}
	if len(tail.Lines) == 0 || !strings.Contains(tail.Lines[0].Text, "setup-ran setup") {
		t.Fatalf("配置阶段日志应包含配置回调输出: %+v", tail.Lines)
	}
	rows, err := core.runRows(tk.ID, 5)
	if err != nil {
		t.Fatalf("读取运行行失败: %v", err)
	}
	if len(rows) != 1 || rows[0].Phase != luaexec.PhaseSetup {
		t.Fatalf("RunRow 应带 phase=setup: %+v", rows)
	}

	if err := pulse.RunNow(tk.ID); err != nil {
		t.Fatalf("RunNow 失败: %v", err)
	}
	drainRuns(t, core)
	records, err = core.AllRecords()
	if err != nil {
		t.Fatalf("读取运行历史失败: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("应有 2 条记录，实际 %d", len(records))
	}
	runRec := records[1]
	if runRec.Phase != "" || runRec.Status != runner.StatusOK {
		t.Fatalf("普通运行记录不应带 phase: %+v", runRec)
	}
	tail, err = core.ReadLogTail(tk.ID, runRec.RunID, 10)
	if err != nil {
		t.Fatalf("读取运行阶段日志失败: %v", err)
	}
	if len(tail.Lines) == 0 || !strings.Contains(tail.Lines[0].Text, "run-ran run") {
		t.Fatalf("运行阶段日志应包含运行回调输出: %+v", tail.Lines)
	}
	rows, err = core.runRows(tk.ID, 5)
	if err != nil {
		t.Fatalf("读取运行行失败: %v", err)
	}
	if len(rows) != 2 || rows[0].Phase != "" || rows[1].Phase != luaexec.PhaseSetup {
		t.Fatalf("普通运行的 RunRow phase 应留空: %+v", rows)
	}
}

func TestSetupTaskErrors(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	if err := core.SetupTask("t-missing"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("任务不存在时应拒绝，得到 %v", err)
	}

	const slowScript = `-- @name 慢任务
-- @cron 0 1 0 * * *
-- @setup
pulse.setup(function() pulse.log("setup") end)
pulse.run(function() pulse.sleep(5000) end)
`
	addTaskScript(t, scanDir, "慢任务", slowScript)
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	if err := core.RunNow(tk.ID); err != nil {
		t.Fatalf("RunNow 失败: %v", err)
	}
	if err := core.SetupTask(tk.ID); err == nil || !strings.Contains(err.Error(), "上一次运行还没结束") {
		t.Fatalf("已有活动运行时应拒绝配置阶段，得到 %v", err)
	}
	core.Stop(tk.ID)
	drainRuns(t, core)
}

func TestCreateTaskStartsSetupRun(t *testing.T) {
	core, _, _ := newTestCore(t)
	tk, err := core.CreateTask("新建任务", "0 1 0 * * *")
	if err != nil {
		t.Fatalf("新建任务失败: %v", err)
	}
	if !tk.HasSetup {
		t.Fatalf("入口脚本模板应声明 @setup")
	}
	drainRuns(t, core)
	records, err := core.AllRecords()
	if err != nil {
		t.Fatalf("读取运行历史失败: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("新建任务应自动产生 1 条配置阶段记录，实际 %d", len(records))
	}
	rec := records[0]
	if rec.TaskID != tk.ID || rec.Phase != luaexec.PhaseSetup || rec.Status != runner.StatusOK || !rec.Manual {
		t.Fatalf("新建任务的配置阶段记录不对: %+v", rec)
	}
}

func TestCloneTaskStartsSetupRun(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTaskScript(t, scanDir, "配置任务", lifecycleScript)
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	src := onlyTask(t, core)
	if !src.HasSetup {
		t.Fatalf("源任务应标记 HasSetup")
	}
	if core.RunningCount() != 0 {
		t.Fatalf("扫描源任务不应触发运行")
	}

	clone, err := core.CloneTask(src.ID, "", nil)
	if err != nil {
		t.Fatalf("克隆任务失败: %v", err)
	}
	if !clone.HasSetup {
		t.Fatalf("克隆体应共享带 @setup 的脚本")
	}
	drainRuns(t, core)
	records, err := core.AllRecords()
	if err != nil {
		t.Fatalf("读取运行历史失败: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("克隆任务应只产生 1 条配置阶段记录，实际 %d", len(records))
	}
	rec := records[0]
	if rec.TaskID != clone.ID || rec.Phase != luaexec.PhaseSetup || rec.Status != runner.StatusOK {
		t.Fatalf("克隆任务的配置阶段记录不对: %+v", rec)
	}
}
