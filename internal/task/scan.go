package task

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SyncReport 汇总一次目录扫描对注册表的改动。
type SyncReport struct {
	Added       []string
	Updated     []string
	Unavailable []string
	Missing     []string
}

// ScanDir 返回目录下的任务文件：.lua 脚本，以及任务二进制
// （Windows 取 *.exe，其他平台取带执行位的文件）。
func ScanDir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("扫描任务目录 %s 失败: %w", dir, err)
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || !isTaskFile(entry.Name(), info.Mode()) {
			continue
		}
		abs, err := filepath.Abs(full)
		if err != nil {
			abs = full
		}
		paths = append(paths, abs)
	}
	return paths, nil
}

func isTaskFile(name string, mode os.FileMode) bool {
	switch ext := filepath.Ext(name); {
	case strings.EqualFold(ext, ".lua"), strings.EqualFold(ext, ".exe"):
		return true
	default:
		return runtime.GOOS != "windows" && mode&0o111 != 0
	}
}

// probeTask 按任务类型探测元数据：.lua 解析头部注释，其余跑 describe 子命令。
func probeTask(ctx context.Context, path string) (ProbeResult, error) {
	if kindForPath(path) == KindLua {
		return ProbeLua(path)
	}
	return Probe(ctx, path)
}

// Sync 扫描目录并对账注册表：新任务加入、元数据变化时更新、探测失败或文件缺失时标记不可用。
// 用户填写的参数、启停状态与 both 模式下的模式选择都会保留。
func (s *Store) Sync(ctx context.Context, dir string) (*Registry, SyncReport, error) {
	paths, err := ScanDir(dir)
	if err != nil {
		return nil, SyncReport{}, err
	}

	probes := make([]ProbeResult, len(paths))
	probeErrs := make([]error, len(paths))
	for i, p := range paths {
		probes[i], probeErrs[i] = probeTask(ctx, p)
	}

	report := SyncReport{}
	reg, err := s.Update(func(reg *Registry) error {
		for i, path := range paths {
			res, probeErr := probes[i], probeErrs[i]
			existing, exists := reg.ByPath(path)

			if probeErr != nil {
				if exists {
					if existing.Unavailable != probeErr.Error() {
						existing.Unavailable = probeErr.Error()
						existing.UpdatedAt = nowMs()
						report.Unavailable = append(report.Unavailable, existing.ID)
					}
					continue
				}
				t := Task{
					ID:           makeID(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), path, idTaken(reg)),
					Path:         path,
					Kind:         kindForPath(path),
					Source:       SourceScan,
					Mode:         ModeExec,
					Enabled:      false,
					Unavailable:  probeErr.Error(),
					Values:       map[string]string{},
					DiscoveredAt: nowMs(),
					UpdatedAt:    nowMs(),
				}
				reg.Upsert(t)
				report.Unavailable = append(report.Unavailable, t.ID)
				continue
			}

			if exists {
				if existing.DescribeHash == res.Hash && existing.Unavailable == "" && existing.Source == SourceScan {
					continue
				}
				existing.Describe = res.Describe
				existing.DescribeHash = res.Hash
				existing.Kind = kindForPath(path)
				existing.Unavailable = ""
				existing.Source = SourceScan
				existing.UpdatedAt = nowMs()
				existing.Mode = resolvedMode(res.Describe.Mode, existing.Mode)
				report.Updated = append(report.Updated, existing.ID)
				continue
			}
			t := NewTaskFromDescribe(path, SourceScan, res.Describe, res.Hash, idTaken(reg))
			reg.Upsert(t)
			report.Added = append(report.Added, t.ID)
		}

		for i := range reg.Tasks {
			t := &reg.Tasks[i]
			if t.Source != SourceScan || t.Unavailable == unavailableMissing {
				continue
			}
			found := false
			for _, path := range paths {
				if samePath(path, t.Path) {
					found = true
					break
				}
			}
			if found {
				continue
			}
			t.Unavailable = unavailableMissing
			t.UpdatedAt = nowMs()
			report.Missing = append(report.Missing, t.ID)
		}
		return nil
	})
	if err != nil {
		return nil, SyncReport{}, err
	}
	return reg, report, nil
}

// AddExternal 探测并注册一个外部任务文件（.lua 或 exe，不复制进 tasks/）。
func (s *Store) AddExternal(ctx context.Context, exePath string) (Task, error) {
	abs, err := filepath.Abs(exePath)
	if err != nil {
		return Task{}, fmt.Errorf("解析路径 %s 失败: %w", exePath, err)
	}
	if !PathExists(abs) {
		return Task{}, fmt.Errorf("任务 %s 不存在或不是文件", abs)
	}

	existing, err := s.Load()
	if err != nil {
		return Task{}, err
	}
	if t, ok := existing.ByPath(abs); ok {
		return Task{}, fmt.Errorf("任务 %s 已在注册表中（ID %s）", abs, t.ID)
	}

	res, err := probeTask(ctx, abs)
	if err != nil {
		return Task{}, err
	}

	var created Task
	if _, err := s.Update(func(reg *Registry) error {
		if _, ok := reg.ByPath(abs); ok {
			return fmt.Errorf("任务 %s 已被其他操作注册", abs)
		}
		created = NewTaskFromDescribe(abs, SourceManual, res.Describe, res.Hash, idTaken(reg))
		reg.Upsert(created)
		return nil
	}); err != nil {
		return Task{}, err
	}
	return created, nil
}

// unavailableMissing 是任务二进制从 tasks/ 目录消失时的不可用原因。
const unavailableMissing = "任务文件不存在"

// resolvedMode 决定任务实际生效的模式：describe 声明 both 时沿用用户已选模式。
func resolvedMode(declared, current Mode) Mode {
	if declared != ModeBoth {
		return declared
	}
	if current == ModeExec || current == ModeServe {
		return current
	}
	return ModeServe
}

func idTaken(reg *Registry) func(string) bool {
	return func(id string) bool {
		_, ok := reg.Find(id)
		return ok
	}
}
