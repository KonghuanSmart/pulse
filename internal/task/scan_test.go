package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleScript = `-- @name 每日签到
-- @desc 请求示例站点领取奖励
-- @cron 0 1 0 * * *
-- @timeout 300
-- @param token label="Cookie" type=text required=true secret=true
-- @param retry label="重试次数" type=number default=3

pulse.log("hello")
`

func newStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开数据目录失败: %v", err)
	}
	return store
}

func writeTask(t *testing.T, dir, script string, spec *File) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建任务目录失败: %v", err)
	}
	if script != "" {
		if err := os.WriteFile(filepath.Join(dir, EntryFileName), []byte(script), 0o644); err != nil {
			t.Fatalf("写入入口脚本失败: %v", err)
		}
	}
	if spec != nil {
		if err := WriteTaskFile(SpecPath(dir), *spec); err != nil {
			t.Fatalf("写入 task.json 失败: %v", err)
		}
	}
}

func scan(t *testing.T, store *Store, scanDir string) []Task {
	t.Helper()
	tasks, err := store.Scan(scanDir)
	if err != nil {
		t.Fatalf("扫描 %s 失败: %v", scanDir, err)
	}
	return tasks
}

func find(t *testing.T, tasks []Task, dirName string) Task {
	t.Helper()
	for _, tk := range tasks {
		if tk.DirName == dirName {
			return tk
		}
	}
	t.Fatalf("没有扫到任务目录 %q，实际 %+v", dirName, tasks)
	return Task{}
}

func TestScanImportsHeaderCommentIntoTaskFile(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	dir := filepath.Join(scanDir, "每日签到")
	writeTask(t, dir, sampleScript, nil)

	tasks := scan(t, store, scanDir)
	if len(tasks) != 1 {
		t.Fatalf("应扫到 1 个任务，实际 %d", len(tasks))
	}
	tk := tasks[0]
	if tk.Unavailable != "" {
		t.Fatalf("任务不该不可用: %s", tk.Unavailable)
	}
	if err := ValidateID(tk.ID); err != nil {
		t.Fatalf("导入的 id 不合规: %v", err)
	}
	if filepath.Base(tk.Dir) != tk.ID || tk.DirName != tk.ID {
		t.Fatalf("导入后目录应改名为 id，实际目录 %s、DirName %s、ID %s", tk.Dir, tk.DirName, tk.ID)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("被改名前的旧目录应已不存在，实际 err=%v", err)
	}
	if tk.Spec.Name != "每日签到" || tk.Spec.Cron != "0 1 0 * * *" || tk.Spec.TimeoutSec != 300 {
		t.Fatalf("头部注释没导进来: %+v", tk.Spec)
	}
	if len(tk.Spec.Params) != 2 || tk.Spec.Params[0].Key != "token" || !tk.Spec.Params[0].Secret {
		t.Fatalf("参数声明没导进来: %+v", tk.Spec.Params)
	}
	if !tk.Enabled {
		t.Errorf("导入的任务默认应启用")
	}

	file, err := ReadTaskFile(SpecPath(tk.Dir))
	if err != nil {
		t.Fatalf("导入后应在改名后的目录里写回 task.json: %v", err)
	}
	if file.ID != tk.ID || file.Spec.Name != tk.Spec.Name {
		t.Fatalf("写回的 task.json 内容不一致: %+v", file)
	}
}

func TestScanKeepsIDAndPrefersTaskFile(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	const id = "t-1a2b3c"
	dir := filepath.Join(scanDir, id)
	spec := File{ID: id, Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, dir, sampleScript, &spec)

	first := scan(t, store, scanDir)
	if first[0].ID != id || first[0].Unavailable != "" {
		t.Fatalf("目录名等于 id 的任务应可用，实际 %+v", first[0])
	}
	if first[0].Script != id || first[0].Path != store.ScriptPath(id) {
		t.Fatalf("入口脚本应迁进脚本库 scripts/%s，实际 Script %q、Path %q", id, first[0].Script, first[0].Path)
	}

	// 改 task.json 才是改任务；改头部注释不再生效。
	file, err := ReadTaskFile(SpecPath(dir))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	file.Spec.Name = "改名后的签到"
	file.Spec.Cron = "0 0 9 * * *"
	if err := WriteTaskFile(SpecPath(dir), file); err != nil {
		t.Fatalf("写回 task.json 失败: %v", err)
	}
	// 脚本库里的入口脚本是共用实体，改它的头部注释同样不该改到任务。
	if err := os.WriteFile(store.ScriptPath(id),
		[]byte("-- @name 注释里的名字\n-- @cron 0 2 0 * * *\n"), 0o644); err != nil {
		t.Fatalf("改写脚本库里的入口脚本失败: %v", err)
	}

	second := scan(t, store, scanDir)
	if second[0].Unavailable != "" {
		t.Fatalf("改脚本头部注释不该让任务不可用: %s", second[0].Unavailable)
	}
	if second[0].ID != id || second[0].DirName != id {
		t.Fatalf("ID 与目录名不该变化: %+v", second[0])
	}
	if second[0].Spec.Name != "改名后的签到" || second[0].Spec.Cron != "0 0 9 * * *" {
		t.Fatalf("应以 task.json 为准，实际 %+v", second[0].Spec)
	}
}

func TestScanFillsMissingID(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	raw := File{Spec: Spec{Name: "无 id", Cron: "0 1 0 * * *"}}
	old := filepath.Join(scanDir, "无 id")
	writeTask(t, old, sampleScript, &raw)

	tasks := scan(t, store, scanDir)
	if tasks[0].Unavailable != "" {
		t.Fatalf("缺 id 应补一个并把目录改名为它，而不是不可用: %s", tasks[0].Unavailable)
	}
	if err := ValidateID(tasks[0].ID); err != nil {
		t.Fatalf("补的 id 不合规: %v", err)
	}
	if tasks[0].DirName != tasks[0].ID || filepath.Base(tasks[0].Dir) != tasks[0].ID {
		t.Fatalf("补 id 后目录名应等于 id，实际 %+v", tasks[0])
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("旧目录应已改名，实际 err=%v", err)
	}
	file, err := ReadTaskFile(SpecPath(tasks[0].Dir))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.ID != tasks[0].ID {
		t.Fatalf("补的 id 应写回磁盘: %+v", file)
	}
}

func TestScanMissingEntry(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	writeTask(t, filepath.Join(scanDir, "缺入口"), "", nil)

	tasks := scan(t, store, scanDir)
	tk := find(t, tasks, "缺入口")
	if tk.Unavailable == "" || !strings.Contains(tk.Unavailable, EntryFileName) {
		t.Fatalf("缺入口应标为不可用并提示入口名，实际 %q", tk.Unavailable)
	}
	if tk.Enabled {
		t.Errorf("不可用的任务不应启用")
	}
}

func TestScanMultipleScripts(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	dir := filepath.Join(scanDir, "多入口")
	writeTask(t, dir, sampleScript, nil)
	if err := os.WriteFile(filepath.Join(dir, "helper.lua"), []byte("pulse.log('x')"), 0o644); err != nil {
		t.Fatalf("写入多余脚本失败: %v", err)
	}

	tasks := scan(t, store, scanDir)
	tk := tasks[0]
	if tk.Unavailable == "" || !strings.Contains(tk.Unavailable, "helper.lua") {
		t.Fatalf("多入口应标为不可用并点名多余的脚本，实际 %q", tk.Unavailable)
	}
	// 迁移已经完成、任务只是被判不可用：script 关联必须留着，否则删任务会留下孤儿脚本。
	if tk.Script != tk.ID {
		t.Errorf("不可用任务的 Script 应等于迁移后的 script-id %s，实际 %q", tk.ID, tk.Script)
	}
	file, err := ReadTaskFile(SpecPath(tk.Dir))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.Script != tk.ID {
		t.Errorf("task.json 里的 script 应为 %s，实际 %q", tk.ID, file.Script)
	}
}

func TestScanAdoptsScriptAlreadyInLibrary(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	const id = "t-1a2b3c"
	// 迁移搬到一半的状态：脚本已在脚本库，task.json 还没 script，任务目录里没有 app.lua。
	spec := File{ID: id, Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, id), "", &spec)
	if err := os.MkdirAll(store.ScriptDir(id), 0o755); err != nil {
		t.Fatalf("创建脚本目录失败: %v", err)
	}
	if err := os.WriteFile(store.ScriptPath(id), []byte(sampleScript), 0o644); err != nil {
		t.Fatalf("写入库里的脚本失败: %v", err)
	}

	tk := find(t, scan(t, store, scanDir), id)
	if tk.Unavailable != "" {
		t.Fatalf("库里已有脚本时应自愈，实际不可用: %s", tk.Unavailable)
	}
	if tk.Script != id || tk.Path != store.ScriptPath(id) {
		t.Fatalf("应补上 script 并指向脚本库，实际 Script %q、Path %q", tk.Script, tk.Path)
	}
	file, err := ReadTaskFile(SpecPath(tk.Dir))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if file.Script != id {
		t.Fatalf("自愈后应把 script 写回 task.json，实际 %q", file.Script)
	}
}

func TestScanLegacyLooseScript(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(scanDir, "daily-report.lua"), []byte(sampleScript), 0o644); err != nil {
		t.Fatalf("写入旧布局脚本失败: %v", err)
	}

	tasks := scan(t, store, scanDir)
	if len(tasks) != 1 {
		t.Fatalf("旧布局文件应作为不可用条目列出，实际 %+v", tasks)
	}
	tk := tasks[0]
	if tk.Unavailable == "" {
		t.Fatalf("旧布局文件应标为不可用")
	}
	for _, want := range []string{"目录式布局", "daily-report.lua", filepath.Join("daily-report", EntryFileName), SpecFileName} {
		if !strings.Contains(tk.Unavailable, want) {
			t.Errorf("提示里缺少 %q: %s", want, tk.Unavailable)
		}
	}
	if tk.Enabled {
		t.Errorf("不可用条目不应启用")
	}
}

func TestScanInvalidTaskFileNotRewritten(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	dir := filepath.Join(scanDir, "t-1a2b3c")
	writeTask(t, dir, sampleScript, nil)
	const broken = `{
  "id": "t-1a2b3c",
  "name": "坏配置",
  "cron": "不是 cron",
  "timeout_sec": 0
}
`
	if err := os.WriteFile(SpecPath(dir), []byte(broken), 0o644); err != nil {
		t.Fatalf("写入非法 task.json 失败: %v", err)
	}

	tasks := scan(t, store, scanDir)
	tk := tasks[0]
	if tk.Unavailable == "" || !strings.Contains(tk.Unavailable, SpecFileName) {
		t.Fatalf("非法 task.json 应标为不可用并指出文件，实际 %q", tk.Unavailable)
	}
	raw, err := os.ReadFile(SpecPath(dir))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	if string(raw) != broken {
		t.Fatalf("非法内容不该被改写，实际:\n%s", raw)
	}
}

func TestScanDirNameMustMatchID(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	const id = "t-1a2b3c"
	valid := File{ID: id, Spec: Spec{Name: "合法任务", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, id), sampleScript, &valid)
	stray := File{ID: id, Spec: Spec{Name: "旧目录", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, "旧目录"), sampleScript, &stray)

	tasks := scan(t, store, scanDir)
	if len(tasks) != 2 {
		t.Fatalf("两个目录都应列出，实际 %d", len(tasks))
	}
	good := find(t, tasks, id)
	if good.Unavailable != "" || good.ID != id {
		t.Fatalf("目录名等于 id 的任务应可用，实际 %+v", good)
	}
	bad := find(t, tasks, "旧目录")
	if bad.Unavailable == "" || !strings.Contains(bad.Unavailable, "不一致") {
		t.Fatalf("目录名与 id 不一致应标为不可用，实际 %q", bad.Unavailable)
	}
	for _, want := range []string{"旧目录", id, SpecFileName} {
		if !strings.Contains(bad.Unavailable, want) {
			t.Errorf("提示里缺少 %q: %s", want, bad.Unavailable)
		}
	}
	if bad.Enabled {
		t.Errorf("目录名与 id 不一致的任务不应启用")
	}
}

func TestScanIgnoresNonTaskFiles(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(scanDir, "task.exe"), []byte("MZ"), 0o644); err != nil {
		t.Fatalf("写入 exe 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(scanDir, "readme.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("写入说明文件失败: %v", err)
	}

	if tasks := scan(t, store, scanDir); len(tasks) != 0 {
		t.Fatalf("非任务文件不该出现在任务表里，实际 %+v", tasks)
	}
}

func TestScanMissingScanDir(t *testing.T) {
	store := newStore(t)
	tasks, err := store.Scan(filepath.Join(t.TempDir(), "不存在"))
	if err != nil {
		t.Fatalf("扫描目录不存在时不应报错: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("应为空任务表，实际 %+v", tasks)
	}
}

func TestSignatureTracksTaskFiles(t *testing.T) {
	scanDir := t.TempDir()
	const id = "t-1a2b3c"
	dir := filepath.Join(scanDir, id)
	spec := File{ID: id, Spec: Spec{Name: "签到", Cron: "0 1 0 * * *"}}
	writeTask(t, dir, sampleScript, &spec)

	before := Signature(scanDir)
	if len(before) != 1 {
		t.Fatalf("签名应只含任务目录一项，实际 %+v", before)
	}
	after := Signature(scanDir)
	if after[id] != before[id] {
		t.Fatalf("未改动时签名应保持一致")
	}

	file, err := ReadTaskFile(SpecPath(dir))
	if err != nil {
		t.Fatalf("读取 task.json 失败: %v", err)
	}
	file.Spec.Desc = "改了说明"
	if err := WriteTaskFile(SpecPath(dir), file); err != nil {
		t.Fatalf("写回 task.json 失败: %v", err)
	}
	if Signature(scanDir)[id] == before[id] {
		t.Fatalf("task.json 变化后签名应变化")
	}
}

func TestScanDetectsSetupScript(t *testing.T) {
	store := newStore(t)
	scanDir := t.TempDir()
	const setupID = "t-1a2b3c"
	const plainID = "t-1a2b3d"
	setupSpec := File{ID: setupID, Spec: Spec{Name: "配置任务", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, setupID), "-- @setup\npulse.run(function() end)\n", &setupSpec)
	plainSpec := File{ID: plainID, Spec: Spec{Name: "普通任务", Cron: "0 1 0 * * *"}}
	writeTask(t, filepath.Join(scanDir, plainID), "pulse.log(\"plain\")\n", &plainSpec)

	tasks := scan(t, store, scanDir)
	if len(tasks) != 2 {
		t.Fatalf("应扫到 2 个任务，实际 %d", len(tasks))
	}
	setupTask := tasks[0]
	if setupTask.ID != setupID {
		setupTask = tasks[1]
	}
	if !setupTask.HasSetup {
		t.Errorf("声明了 @setup 的脚本应标记 HasSetup，实际 %+v", setupTask)
	}
	plainTask := tasks[0]
	if plainTask.ID != plainID {
		plainTask = tasks[1]
	}
	if plainTask.HasSetup {
		t.Errorf("未声明 @setup 的脚本不应标记 HasSetup，实际 %+v", plainTask)
	}
}
