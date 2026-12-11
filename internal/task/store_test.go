package task

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveDeletesTaskDirAndTaskData(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	spec := File{ID: "t-1a2b3c", Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, "t-1a2b3c"), sampleScript, &spec)
	keep := File{ID: "t-4d5e6f", Spec: Spec{Name: "保留", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, "t-4d5e6f"), sampleScript, &keep)

	sidecars := []string{
		filepath.Join(store.LogsDir(), spec.ID),
		filepath.Join(store.Dir(), "lua-store", spec.ID+".json"),
		filepath.Join(store.Dir(), "secrets", spec.ID+".json"),
	}
	if err := os.MkdirAll(sidecars[0], 0o755); err != nil {
		t.Fatalf("创建日志目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sidecars[0], "r-1.log"), []byte("out hello\n"), 0o644); err != nil {
		t.Fatalf("写入运行日志失败: %v", err)
	}
	for _, path := range sidecars[1:] {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("创建数据目录失败: %v", err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatalf("写入任务数据失败: %v", err)
		}
	}

	tasks := scan(t, store, scanDir)
	target := find(t, tasks, "t-1a2b3c")
	if err := store.Remove(target, scanDir); err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}

	if _, err := os.Stat(target.Dir); !os.IsNotExist(err) {
		t.Errorf("任务目录应已删除，实际 err=%v", err)
	}
	for _, path := range sidecars {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s 应已删除，实际 err=%v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(scanDir, "t-4d5e6f")); err != nil {
		t.Errorf("其他任务不该被删: %v", err)
	}
}

func TestRemoveCleansScriptOfUnavailableTask(t *testing.T) {
	store := newStore(t)
	scanDir := store.TasksDir()
	if err := os.MkdirAll(scanDir, 0o755); err != nil {
		t.Fatalf("创建扫描目录失败: %v", err)
	}
	const id = "t-1a2b3c"
	spec := File{ID: id, Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, id), sampleScript, &spec)
	if err := os.WriteFile(filepath.Join(scanDir, id, "helper.lua"), []byte("pulse.log('x')"), 0o644); err != nil {
		t.Fatalf("写入多余脚本失败: %v", err)
	}

	target := find(t, scan(t, store, scanDir), id)
	if target.Unavailable == "" || target.Script != id {
		t.Fatalf("应标为不可用但保留 script 关联，实际 %+v", target)
	}
	if err := store.Remove(target, scanDir); err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}
	if _, err := os.Stat(store.ScriptDir(id)); !os.IsNotExist(err) {
		t.Fatalf("迁出库的脚本已无任务引用，应随任务删除，实际 err=%v", err)
	}
}

func TestRemoveKeepsScriptUsedByOtherScanDir(t *testing.T) {
	store := newStore(t)
	custom := t.TempDir()
	const id = "t-1a2b3c"
	// 默认任务目录里还有一个任务引用这个脚本，当前扫描目录已换成 custom。
	inDefault := File{ID: id, Script: id, Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(store.TasksDir(), id), "", &inDefault)
	inCustom := File{ID: "t-4d5e6f", Script: id, Spec: Spec{Name: "克隆体", Cron: "0 2 0 * * *"}}
	writeTask(t, filepath.Join(custom, "t-4d5e6f"), "", &inCustom)
	if err := os.MkdirAll(store.ScriptDir(id), 0o755); err != nil {
		t.Fatalf("创建脚本目录失败: %v", err)
	}
	if err := os.WriteFile(store.ScriptPath(id), []byte(sampleScript), 0o644); err != nil {
		t.Fatalf("写入库里的脚本失败: %v", err)
	}

	target := find(t, scan(t, store, custom), "t-4d5e6f")
	if err := store.Remove(target, custom); err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}
	if _, err := os.Stat(store.ScriptPath(id)); err != nil {
		t.Fatalf("其他扫描目录里的任务仍引用这个脚本，不该删: %v", err)
	}
}

func TestRemoveRefusesPathOutsideScanDir(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	spec := File{ID: "t-1a2b3c", Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, "t-1a2b3c"), sampleScript, &spec)
	target := find(t, scan(t, store, scanDir), "t-1a2b3c")

	root := target
	root.Dir = scanDir
	if err := store.Remove(root, scanDir); err == nil {
		t.Fatalf("删除扫描目录根应被拒绝")
	}
	if _, err := os.Stat(scanDir); err != nil {
		t.Fatalf("扫描目录不该被删掉: %v", err)
	}

	parent := target
	parent.Dir = filepath.Dir(scanDir)
	if err := store.Remove(parent, scanDir); err == nil {
		t.Fatalf("删除上级目录应被拒绝")
	}
	if _, err := os.Stat(scanDir); err != nil {
		t.Fatalf("扫描目录不该被删掉: %v", err)
	}
}
