package runner

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"pulse/internal/task"
)

// 运行状态。
const (
	StatusOK       = "ok"
	StatusFailed   = "failed"
	StatusTimeout  = "timeout"
	StatusProtocol = "protocol"
	StatusSkipped  = "skipped"
	StatusAbnormal = "abnormal"
)

// DefaultRetentionDays 是运行历史的默认保留天数。
const DefaultRetentionDays = 7

// RunRecord 是一次运行的观测记录，对应 docs/protocol.md 第 5 节。
// 时间统一为 UTC 毫秒，偏差与耗时用毫秒浮点。
type RunRecord struct {
	RunID  string `json:"run_id"`
	TaskID string `json:"task_id"`
	Mode   string `json:"mode"`
	Status string `json:"status"`
	Code   int    `json:"code"`

	ScheduledMs int64 `json:"scheduled_ms"`
	// FiredMs 是面板实际发出触发的时刻，按触发那一刻的 NTP 偏移换算。
	FiredMs    int64 `json:"fired_ms"`
	FinishedMs int64 `json:"finished_ms"`
	// SkewMs 是面板视角的发射误差：fired_ms - scheduled_ms。
	// 因为 fired_ms 用的是触发那一刻的偏移，它反映的就是真实发射时刻相对目标时刻的偏差；
	// 若触发前的补校没能在 settle 窗口内完成，这份偏差里会包含残留的偏移差。
	SkewMs float64 `json:"skew_ms"`
	// Manual 表示这次运行由用户在界面上手动触发，不是 cron 触发，
	// 它的 skew_ms 没有精度含义，不计入触发偏差分位数。
	Manual      bool    `json:"manual,omitempty"`
	TaskSkewMs  float64 `json:"task_skew_ms,omitempty"`
	HasTaskSkew bool    `json:"has_task_skew,omitempty"`
	StartupMs   float64 `json:"startup_ms"`

	OffsetMs float64 `json:"offset_ms"`
	RTTMs    float64 `json:"rtt_ms"`

	LogPath string `json:"log_path"`
	Error   string `json:"error,omitempty"`
}

// Meta 是调度侧提供的运行元数据。
type Meta struct {
	TaskID      string
	Mode        string
	RunID       string
	ScheduledMs int64
	FiredMs     int64
	OffsetMs    float64
	RTTMs       float64
	// Manual 标记这是界面手动触发的一次运行。
	Manual bool
}

func (m Meta) record(status string) RunRecord {
	return RunRecord{
		RunID:       m.RunID,
		TaskID:      m.TaskID,
		Mode:        m.Mode,
		Status:      status,
		ScheduledMs: m.ScheduledMs,
		FiredMs:     m.FiredMs,
		SkewMs:      float64(m.FiredMs - m.ScheduledMs),
		Manual:      m.Manual,
		OffsetMs:    m.OffsetMs,
		RTTMs:       m.RTTMs,
	}
}

// historyRetryInterval 是运行历史读取失败后的重试间隔：
// 避免调用方每帧重读坏文件，同时保留用户修好文件后的自愈能力。
const historyRetryInterval = 5 * time.Second

// History 是 runs.json 的读写入口，写入时按保留天数裁剪。
type History struct {
	mu        sync.Mutex
	path      string
	retention time.Duration
	loaded    bool
	records   []RunRecord
	loadErr   error
	loadErrAt time.Time
}

type historyFile struct {
	Runs []RunRecord `json:"runs"`
}

// OpenHistory 打开数据目录下的运行历史。
func OpenHistory(dir string, retentionDays int) *History {
	if retentionDays <= 0 {
		retentionDays = DefaultRetentionDays
	}
	return &History{
		path:      filepath.Join(dir, "runs.json"),
		retention: time.Duration(retentionDays) * 24 * time.Hour,
	}
}

// nowMs 返回 UTC 毫秒，跨模块统一的运行记录时间口径。
func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// Record 追加一条运行记录并落盘（原子写入）。
// 写路径不使用读取失败的退避缓存：用户修好 runs.json 后要能立即恢复落盘。
func (h *History) Record(rec RunRecord) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.loadLockedForce(); err != nil {
		return err
	}
	h.records = append(h.records, rec)
	h.pruneLocked(time.Now())
	out := historyFile{Runs: h.records}
	if err := task.WriteJSONAtomic(h.path, out); err != nil {
		return fmt.Errorf("写入运行历史 %s 失败: %w", h.path, err)
	}
	return nil
}

// List 返回全部运行记录（按写入顺序）。
func (h *History) List() ([]RunRecord, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.loadLocked(); err != nil {
		return nil, err
	}
	return append([]RunRecord(nil), h.records...), nil
}

// RemoveTask 删除某个任务的全部运行记录并落盘。
func (h *History) RemoveTask(taskID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.loadLockedForce(); err != nil {
		return err
	}
	kept := make([]RunRecord, 0, len(h.records))
	for _, rec := range h.records {
		if rec.TaskID != taskID {
			kept = append(kept, rec)
		}
	}
	if len(kept) == len(h.records) {
		return nil
	}
	h.records = kept
	if err := task.WriteJSONAtomic(h.path, historyFile{Runs: h.records}); err != nil {
		return fmt.Errorf("写入运行历史 %s 失败: %w", h.path, err)
	}
	return nil
}

// SetRetentionDays 更新运行历史的保留天数；下一次写入时按新值裁剪。
func (h *History) SetRetentionDays(days int) {
	if days <= 0 {
		days = DefaultRetentionDays
	}
	h.mu.Lock()
	h.retention = time.Duration(days) * 24 * time.Hour
	h.mu.Unlock()
}

// loadLocked 读取运行历史；读失败后按 historyRetryInterval 退避，避免调用方每帧重读坏文件。
func (h *History) loadLocked() error {
	return h.loadLockedWith(false)
}

// loadLockedForce 忽略退避缓存强制重读，供写路径使用。
func (h *History) loadLockedForce() error {
	return h.loadLockedWith(true)
}

func (h *History) loadLockedWith(force bool) error {
	if h.loaded {
		return nil
	}
	if !force && h.loadErr != nil && time.Since(h.loadErrAt) < historyRetryInterval {
		return h.loadErr
	}
	var file historyFile
	if _, err := task.ReadJSONFile(h.path, &file); err != nil {
		h.loadErr, h.loadErrAt = fmt.Errorf("读取运行历史 %s 失败: %w", h.path, err), time.Now()
		return h.loadErr
	}
	h.records = file.Runs
	h.loaded = true
	h.loadErr = nil
	return nil
}

func (h *History) pruneLocked(now time.Time) {
	cutoff := now.Add(-h.retention).UnixMilli()
	kept := h.records[:0]
	for _, rec := range h.records {
		if rec.FiredMs >= cutoff {
			kept = append(kept, rec)
		}
	}
	h.records = kept
}
