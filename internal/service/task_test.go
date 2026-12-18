package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pulse/internal/clock"
	"pulse/internal/runner"
	"pulse/internal/scheduler"
	"pulse/internal/task"
)

const sampleScript = `-- @name 每日签到
-- @desc 示例任务
-- @cron 0 1 0 * * *
-- @timeout 300
`

func newTestCore(t *testing.T) (*Core, *task.Store, string) {
	t.Helper()
	dataDir := t.TempDir()
	scanDir := filepath.Join(dataDir, "tasks")
	if err := os.MkdirAll(scanDir, 0o755); err != nil {
		t.Fatalf("创建扫描目录失败: %v", err)
	}
	store, err := task.Open(dataDir)
	if err != nil {
		t.Fatalf("打开数据目录失败: %v", err)
	}
	run, err := runner.New(store.Dir(), 30)
	if err != nil {
		t.Fatalf("创建运行器失败: %v", err)
	}
	clk := clock.New()
	sampler := NewNTPSampler(clk, nil, 30*time.Minute)
	core, err := New(Options{
		Store:    store,
		Runner:   run,
		Dispatch: runner.NewDispatcher(run),
		Clock:    clk,
		Sampler:  sampler,
		Settings: Settings{ScanDir: scanDir, LogRetentionDays: 30, CalibrateMinutes: 30},
	})
	if err != nil {
		t.Fatalf("创建数据层失败: %v", err)
	}
	core.SetScheduler(scheduler.New(clk, sampler, core))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	core.Start(ctx)
	return core, store, scanDir
}

func addTask(t *testing.T, scanDir, dirName string) {
	t.Helper()
	dir := filepath.Join(scanDir, dirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建任务目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, task.EntryFileName), []byte(sampleScript), 0o644); err != nil {
		t.Fatalf("写入入口脚本失败: %v", err)
	}
}

func onlyTask(t *testing.T, core *Core) task.Task {
	t.Helper()
	tasks := core.Tasks()
	if len(tasks) != 1 {
		t.Fatalf("应只有 1 个任务，实际 %+v", tasks)
	}
	return tasks[0]
}

func TestDeleteTaskRemovesDirAndTaskData(t *testing.T) {
	core, store, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)

	logs := filepath.Join(store.LogsDir(), tk.ID)
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatalf("创建日志目录失败: %v", err)
	}
	sidecars := []string{
		filepath.Join(store.Dir(), "lua-store", tk.ID+".json"),
		filepath.Join(store.Dir(), "secrets", tk.ID+".json"),
	}
	for _, path := range sidecars {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("创建数据目录失败: %v", err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatalf("写入任务数据失败: %v", err)
		}
	}

	if err := core.DeleteTask(tk.ID); err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}
	if _, ok := core.Task(tk.ID); ok {
		t.Errorf("删除后任务不该还在任务表里")
	}
	for _, path := range append([]string{tk.Dir, logs}, sidecars...) {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s 应已删除，实际 err=%v", path, err)
		}
	}
	if _, err := os.Stat(scanDir); err != nil {
		t.Errorf("扫描目录不该被删掉: %v", err)
	}
}

func TestSaveTaskRenamesOnlyDisplayName(t *testing.T) {
	core, store, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	logs := filepath.Join(store.LogsDir(), tk.ID)
	if err := os.MkdirAll(logs, 0o755); err != nil {
		t.Fatalf("创建日志目录失败: %v", err)
	}

	if err := core.SaveTask(TaskEdit{ID: tk.ID, Name: "每日签到"}); err != nil {
		t.Fatalf("保存任务失败: %v", err)
	}

	saved, ok := core.Task(tk.ID)
	if !ok {
		t.Fatalf("改名后任务不该消失")
	}
	if saved.Spec.Name != "每日签到" {
		t.Fatalf("显示名应已更新，实际 %+v", saved.Spec)
	}
	if saved.Dir != tk.Dir || saved.DirName != tk.ID {
		t.Fatalf("改名不该动任务目录，实际 %s（期望 %s）", saved.Dir, tk.Dir)
	}
	if _, err := os.Stat(tk.Dir); err != nil {
		t.Errorf("任务目录应还在原处: %v", err)
	}
	if _, err := os.Stat(logs); err != nil {
		t.Errorf("改名不该动日志目录: %v", err)
	}

	file, err := task.ReadTaskFile(filepath.Join(saved.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取改后的 task.json 失败: %v", err)
	}
	if file.ID != tk.ID || file.Spec.Name != "每日签到" {
		t.Fatalf("task.json 内容不对: %+v", file)
	}
}

func TestSaveTaskRejectsInvalidCron(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)

	if err := core.SaveTask(TaskEdit{ID: tk.ID, Cron: "不是 cron"}); err == nil {
		t.Fatalf("非法 cron 应被拒绝")
	}

	// 显示名允许重名：任务名不是目录名，撞名字不再报错。
	if err := core.SaveTask(TaskEdit{ID: tk.ID, Name: "每日签到"}); err != nil {
		t.Fatalf("改显示名不该失败: %v", err)
	}
	if err := core.SaveTask(TaskEdit{ID: tk.ID, Name: "每日签到"}); err != nil {
		t.Fatalf("重复的显示名不该失败: %v", err)
	}
	saved, _ := core.Task(tk.ID)
	if saved.Spec.Name != "每日签到" {
		t.Fatalf("显示名应已写入，实际 %+v", saved.Spec)
	}
}

func TestSetEnabledWritesTaskFile(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)

	if err := core.SetEnabled(tk.ID, false); err != nil {
		t.Fatalf("停用任务失败: %v", err)
	}
	disabled, _ := core.Task(tk.ID)
	if disabled.Enabled {
		t.Fatalf("停用后任务仍在启用状态")
	}
	file, err := task.ReadTaskFile(filepath.Join(disabled.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.EnabledValue() {
		t.Fatalf("停用状态应写回 task.json")
	}

	if err := core.SetEnabled(tk.ID, true); err != nil {
		t.Fatalf("启用任务失败: %v", err)
	}
	enabled, _ := core.Task(tk.ID)
	if !enabled.Enabled {
		t.Fatalf("启用后任务应是启用状态")
	}
}

func TestSaveTaskWritesEnabledWithOtherFields(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	if _, ok := core.NextFire(tk.ID); !ok {
		t.Fatalf("启用任务应有下一次触发时刻")
	}

	disabled := false
	if err := core.SaveTask(TaskEdit{ID: tk.ID, Name: "每日签到", Cron: "0 2 3 * * *", Enabled: &disabled}); err != nil {
		t.Fatalf("保存任务失败: %v", err)
	}
	saved, ok := core.Task(tk.ID)
	if !ok {
		t.Fatalf("保存后任务不该消失")
	}
	if saved.Spec.Name != "每日签到" || saved.Spec.Cron != "0 2 3 * * *" || saved.Enabled {
		t.Fatalf("任务状态不对: %+v", saved)
	}
	if _, ok := core.NextFire(tk.ID); ok {
		t.Fatalf("停用任务不该出现在调度表里")
	}
	file, err := task.ReadTaskFile(filepath.Join(saved.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.Enabled == nil || *file.Enabled || file.EnabledValue() {
		t.Fatalf("task.json 应写入 enabled=false，实际 %+v", file)
	}
	if file.Spec.Name != "每日签到" || file.Spec.Cron != "0 2 3 * * *" {
		t.Fatalf("task.json 应同时写入名称与调度: %+v", file)
	}

	enabled := true
	if err := core.SaveTask(TaskEdit{ID: tk.ID, Enabled: &enabled}); err != nil {
		t.Fatalf("启用任务失败: %v", err)
	}
	saved, _ = core.Task(tk.ID)
	if !saved.Enabled {
		t.Fatalf("保存后任务应重新启用")
	}
	if _, ok := core.NextFire(tk.ID); !ok {
		t.Fatalf("重新启用后任务应回到调度表")
	}
	file, err = task.ReadTaskFile(filepath.Join(saved.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.Enabled == nil || !*file.Enabled || !file.EnabledValue() {
		t.Fatalf("task.json 应写入 enabled=true，实际 %+v", file)
	}
}

func TestSaveTaskNilEnabledKeepsCurrentEnabled(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	if err := core.SetEnabled(tk.ID, false); err != nil {
		t.Fatalf("停用任务失败: %v", err)
	}

	if err := core.SaveTask(TaskEdit{ID: tk.ID, Name: "改名"}); err != nil {
		t.Fatalf("不带启停保存任务失败: %v", err)
	}
	saved, _ := core.Task(tk.ID)
	if saved.Enabled || saved.Spec.Name != "改名" {
		t.Fatalf("未传启用状态时应保留原启停，实际 %+v", saved)
	}
	file, err := task.ReadTaskFile(filepath.Join(saved.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.Enabled == nil || *file.Enabled {
		t.Fatalf("task.json 的 enabled 应保持 false，实际 %+v", file)
	}
}

func TestSaveTaskRejectsEnabledChangeOnUnavailableTask(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	if err := os.Remove(tk.Path); err != nil {
		t.Fatalf("删除入口脚本失败: %v", err)
	}
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	broken, ok := core.Task(tk.ID)
	if !ok || broken.Unavailable == "" {
		t.Fatalf("缺少脚本的任务应标为不可用: %+v", broken)
	}
	before, err := task.ReadTaskFile(filepath.Join(broken.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}

	disabled := false
	err = core.SaveTask(TaskEdit{ID: tk.ID, Enabled: &disabled})
	want := fmt.Sprintf("任务 %s 当前不可用，不能改启停: %s", tk.ID, broken.Unavailable)
	if err == nil || err.Error() != want {
		t.Fatalf("不可用任务改启停应报 %q，实际 %v", want, err)
	}
	after, err := task.ReadTaskFile(filepath.Join(broken.Dir, task.SpecFileName))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if after.EnabledValue() != before.EnabledValue() {
		t.Fatalf("被拒绝的保存不应改写 task.json: before=%+v after=%+v", before, after)
	}
}

func TestSaveTaskOnUnavailableTaskKeepsEnabledAndValues(t *testing.T) {
	core, _, scanDir := newTestCore(t)
	addTask(t, scanDir, "签到")
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	tk := onlyTask(t, core)
	path := filepath.Join(tk.Dir, task.SpecFileName)
	file, err := task.ReadTaskFile(path)
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	disabled := false
	file.Enabled = &disabled
	file.Values = map[string]string{"keep": "me"}
	if err := task.WriteTaskFile(path, file); err != nil {
		t.Fatalf("写入 task.json 失败: %v", err)
	}
	if err := os.Remove(tk.Path); err != nil {
		t.Fatalf("删除入口脚本失败: %v", err)
	}
	if err := core.Reload(); err != nil {
		t.Fatalf("重扫失败: %v", err)
	}
	broken, ok := core.Task(tk.ID)
	if !ok || broken.Unavailable == "" {
		t.Fatalf("缺少脚本的任务应标为不可用: %+v", broken)
	}

	if err := core.SaveTask(TaskEdit{ID: tk.ID, Name: "改名"}); err != nil {
		t.Fatalf("不可用任务不带启停保存名称应成功: %v", err)
	}
	after, err := task.ReadTaskFile(path)
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if after.Spec.Name != "改名" {
		t.Fatalf("名称应已写入 task.json: %+v", after)
	}
	if after.Enabled == nil || *after.Enabled {
		t.Fatalf("未传启停时 task.json 的 enabled 应保持 false: %+v", after)
	}
	if len(after.Values) != 1 || after.Values["keep"] != "me" {
		t.Fatalf("未传参数时 task.json 的 values 应保持不变: %+v", after)
	}
}
