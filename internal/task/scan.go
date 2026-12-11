package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pulse/internal/luaexec"
)

// Scan 扫描任务目录，返回按目录名排序的任务表。
//
// 只读扫描目录的第一层：每个子目录是一个任务，入口固定为 app.lua，元数据来自
// 同目录的 task.json。task.json 缺失时从脚本头部注释导入并立即写回；头部注释
// 从此只是导入来源，改 task.json 才是改任务。
//
// 缺入口、task.json 非法、目录名与 id 不一致都会产出不可用的任务条目并给出原因，
// 而不丢弃这一项：界面要能看到它、看到该怎么修。扫描目录根下散放的 .lua 文件
// 属于旧布局，同样以不可用条目呈现，不自动迁移。
func (s *Store) Scan(scanDir string) ([]Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scan(scanDir)
}

func (s *Store) scan(scanDir string) ([]Task, error) {
	entries, err := os.ReadDir(scanDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("扫描任务目录 %s 失败: %w", scanDir, err)
	}

	ids := make(map[string]bool, len(entries))
	taken := func(id string) bool { return ids[id] }
	tasks := make([]Task, 0, len(entries))
	for _, entry := range entries {
		full := filepath.Join(scanDir, entry.Name())
		if entry.IsDir() {
			t := scanTaskDir(full, entry.Name(), taken)
			ids[t.ID] = true
			tasks = append(tasks, t)
			continue
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".lua") {
			t := legacyScript(full, entry.Name(), taken)
			ids[t.ID] = true
			tasks = append(tasks, t)
		}
	}
	markDuplicateIDs(tasks)
	return tasks, nil
}

// scanTaskDir 读出一个任务目录。返回的 Task 一定带 ID（不可用时是合成的稳定 ID）。
// 目录名就是任务 ID：只有入口脚本而没有 task.json 的老目录会在导入时被改名为生成的 id。
func scanTaskDir(dir, dirName string, taken func(string) bool) Task {
	t := Task{
		ID:      syntheticID(dirName, taken),
		DirName: dirName,
		Dir:     dir,
		Path:    EntryPath(dir),
		Spec:    Spec{Name: dirName},
		Values:  map[string]string{},
	}
	// 目录名本身就是合法 id 时，它就是这一项的身份，不需要再合成。
	if ValidateID(dirName) == nil {
		t.ID = dirName
	}
	if !PathExists(t.Path) {
		t.Unavailable = fmt.Sprintf("任务目录缺少入口文件 %s：脚本要放在 %s，元数据写在同目录的 %s",
			EntryFileName, t.Path, SpecFileName)
		return t
	}
	extras, err := extraScripts(dir)
	if err != nil {
		t.Unavailable = fmt.Sprintf("读取任务目录 %s 失败: %v", dir, err)
		return t
	}
	if len(extras) > 0 {
		t.Unavailable = fmt.Sprintf("任务目录里只能有入口脚本 %s，多出的脚本会让入口不明确：%s",
			EntryFileName, strings.Join(extras, "、"))
		return t
	}

	file, specDir, err := loadTaskFile(dir, taken)
	if specDir != dir {
		// 导入流程把目录改名成了生成的 id，后续提示与路径都以新目录为准。
		dirName = filepath.Base(specDir)
		t.DirName, t.Dir, t.Path = dirName, specDir, EntryPath(specDir)
	}
	if err != nil {
		t.Unavailable = err.Error()
		return t
	}
	if err := file.Validate(); err != nil {
		t.Unavailable = fmt.Sprintf("%s 非法: %v", SpecPath(specDir), err)
		return t
	}
	if dirName != file.ID {
		t.Unavailable = fmt.Sprintf("目录名 %s 与 %s 里的 id %s 不一致，请把目录改名为 %s",
			dirName, SpecFileName, file.ID, file.ID)
		return t
	}

	t.ID = file.ID
	t.Spec = file.Spec
	t.Enabled = file.EnabledValue()
	t.Values = file.Values
	if t.Values == nil {
		t.Values = map[string]string{}
	}
	return t
}

// extraScripts 返回任务目录里除入口之外的 .lua 文件：入口不唯一时目录不可用。
func extraScripts(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var extras []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".lua") {
			continue
		}
		if strings.EqualFold(entry.Name(), EntryFileName) {
			continue
		}
		extras = append(extras, entry.Name())
	}
	return extras, nil
}

// loadTaskFile 读取任务目录的 task.json，返回文件与任务目录路径（导入时目录会被
// 改名为生成的 id，路径随之变化）。缺少 task.json 或缺少 id 时会补上 id 并把目录改名。
func loadTaskFile(dir string, taken func(string) bool) (File, string, error) {
	path := SpecPath(dir)
	file, err := ReadTaskFile(path)
	if errors.Is(err, os.ErrNotExist) {
		imported, importErr := importTaskFile(EntryPath(dir))
		if importErr != nil {
			return File{}, dir, importErr
		}
		return adoptIdentity(dir, imported, taken)
	}
	if err != nil {
		return File{}, dir, err
	}
	if file.ID == "" {
		return adoptIdentity(dir, file, taken)
	}
	return file, dir, nil
}

// adoptIdentity 给还没有 id 的任务定下 id，把任务目录改名为这个 id，再把带 id 的
// task.json 写进新目录。目录名本身已经是合法 id 时直接采用，不白做一次改名。
func adoptIdentity(dir string, file File, taken func(string) bool) (File, string, error) {
	target := dir
	if id := filepath.Base(dir); ValidateID(id) == nil {
		file.ID = id
	} else {
		id, err := NewID(taken)
		if err != nil {
			return File{}, dir, err
		}
		file.ID = id
		target = filepath.Join(filepath.Dir(dir), id)
		if _, err := os.Lstat(target); err == nil {
			return File{}, dir, fmt.Errorf("导入任务时要把目录 %s 改名为 %s，但目标目录已存在", dir, target)
		} else if !errors.Is(err, os.ErrNotExist) {
			return File{}, dir, fmt.Errorf("检查目录 %s 失败: %w", target, err)
		}
		if err := os.Rename(dir, target); err != nil {
			return File{}, dir, fmt.Errorf("导入任务时把目录 %s 改名为 %s 失败: %w", dir, target, err)
		}
	}
	if err := WriteTaskFile(SpecPath(target), file); err != nil {
		return File{}, target, err
	}
	return file, target, nil
}

// importTaskFile 从脚本头部注释导入一份任务声明。头部注释只在这一步被读取。
// id 由 adoptIdentity 分配：目录名就是 id，需要改名时也由它完成。
func importTaskFile(script string) (File, error) {
	meta, err := luaexec.ParseMetaFile(script)
	if err != nil {
		return File{}, err
	}
	spec, err := specFromMeta(script, meta)
	if err != nil {
		return File{}, err
	}
	enabled := true
	return File{Spec: spec, Enabled: &enabled}, nil
}

// specFromMeta 把 Lua 头部元数据转成 task.json 的任务声明。
func specFromMeta(path string, meta luaexec.Meta) (Spec, error) {
	spec := Spec{
		Name:       meta.Name,
		Desc:       meta.Desc,
		Cron:       meta.Cron,
		TimeoutSec: meta.TimeoutSec,
		Params:     make([]Param, 0, len(meta.Params)),
	}
	for _, param := range meta.Params {
		spec.Params = append(spec.Params, Param{
			Key:      param.Key,
			Label:    param.Label,
			Type:     param.Type,
			Required: param.Required,
			Default:  param.Default,
			Secret:   param.Secret,
			Options:  param.Options,
		})
	}
	if err := spec.Validate(); err != nil {
		return Spec{}, fmt.Errorf("Lua 任务 %s 的头部注释元数据不合规: %w", path, err)
	}
	return spec, nil
}

// legacyScript 把扫描目录根下散放的 .lua 文件标成不可用条目，并提示怎么搬到目录式布局。
func legacyScript(path, name string, taken func(string) bool) Task {
	return Task{
		ID:      syntheticID(name, taken),
		DirName: name,
		Dir:     filepath.Dir(path),
		Path:    path,
		Spec:    Spec{Name: name},
		Values:  map[string]string{},
		Unavailable: fmt.Sprintf("任务已改为目录式布局，请把 %s 移到 %s 并生成 %s：首次扫描会补 id，并把目录改名为该 id",
			name, filepath.Join(filepath.Dir(path), strings.TrimSuffix(name, filepath.Ext(name)), EntryFileName), SpecFileName),
	}
}

// syntheticID 为没有可用 task.json 的条目生成稳定 ID：同名条目每次扫描都得到同一个值，
// 与已有 ID 冲突时加上盐重算。
func syntheticID(name string, taken func(string) bool) string {
	for salt := 0; salt < 32; salt++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", name, salt)))
		id := "t-" + hex.EncodeToString(sum[:3])
		if taken == nil || !taken(id) {
			return id
		}
	}
	return "t-000000"
}

// markDuplicateIDs 把声明了同一个 ID 的任务标成不可用：日志与数据文件会互相覆盖。
// 目录名等于 ID 的那一项是契约内的合法任务，优先保留它。
func markDuplicateIDs(tasks []Task) {
	keep := make(map[string]int, len(tasks))
	for i := range tasks {
		owner, ok := keep[tasks[i].ID]
		switch {
		case !ok:
			keep[tasks[i].ID] = i
		case tasks[i].DirName == tasks[i].ID && tasks[owner].DirName != tasks[owner].ID:
			keep[tasks[i].ID] = i
		}
	}
	for i := range tasks {
		if owner := keep[tasks[i].ID]; owner != i {
			tasks[i].Enabled = false
			tasks[i].Unavailable = fmt.Sprintf("任务 ID %s 与 %s 重复，请改掉其中一个 %s 的 id 并同步改名目录",
				tasks[i].ID, tasks[owner].DirName, SpecFileName)
		}
	}
}

// Signature 返回扫描目录的内容签名：路径 → 大小与修改时间，供目录监听判断是否需要重扫。
func Signature(dir string) map[string]string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	sig := make(map[string]string, len(entries))
	for _, entry := range entries {
		full := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			sig[entry.Name()] = fileStamp(EntryPath(full)) + "|" + fileStamp(SpecPath(full))
			continue
		}
		sig[entry.Name()] = fileStamp(full)
	}
	return sig
}

func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
}
