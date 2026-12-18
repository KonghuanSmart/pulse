package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"pulse/internal/luaexec"
	"pulse/internal/task"
)

// 运行状态。
const (
	StatusOK       = "ok"
	StatusFailed   = "failed"
	StatusTimeout  = "timeout"
	StatusCanceled = "canceled"
)

// DefaultRetentionDays 是运行历史的默认保留天数。
const DefaultRetentionDays = 7

const (
	// historyFileName 是运行历史文件：一行一条记录，追加写入。
	historyFileName = "runs.jsonl"
	// historyLegacyFileName 是旧版整份 JSON 运行历史，启动时一次性迁移到 JSONL。
	historyLegacyFileName = "runs.json"
	// historyCompactThreshold 是累计裁剪多少条记录后重写一次文件，
	// 避免 JSONL 只增不减；重写后的文件只含仍在保留期内的记录。
	historyCompactThreshold = 256
	// logSweepInterval 是清理过期日志的最小间隔，避免每次运行都扫一遍日志目录。
	logSweepInterval = 10 * time.Minute
)

// RunRecord 是一次运行的观测记录。
// 时间统一为 UTC 毫秒，偏差与耗时用毫秒浮点。
type RunRecord struct {
	RunID  string `json:"run_id"`
	TaskID string `json:"task_id"`
	Mode   string `json:"mode"`
	Status string `json:"status"`
	Code   int    `json:"code"`

	ScheduledMs int64 `json:"scheduled_ms"`
	// Phase 只在配置阶段运行时写 "setup"，普通运行留空。
	Phase string `json:"phase,omitempty"`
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
	RunID       string
	ScheduledMs int64
	FiredMs     int64
	OffsetMs    float64
	RTTMs       float64
	// Manual 标记这是界面手动触发的一次运行。
	Manual bool
	// Phase 是运行阶段：空或 "run" 为普通运行，"setup" 为配置阶段。
	Phase string
}

func (m Meta) record(status string) RunRecord {
	rec := RunRecord{
		RunID:       m.RunID,
		TaskID:      m.TaskID,
		Mode:        ModeLua,
		Status:      status,
		ScheduledMs: m.ScheduledMs,
		FiredMs:     m.FiredMs,
		SkewMs:      float64(m.FiredMs - m.ScheduledMs),
		Manual:      m.Manual,
		OffsetMs:    m.OffsetMs,
		RTTMs:       m.RTTMs,
	}
	if m.Phase == luaexec.PhaseSetup {
		rec.Phase = luaexec.PhaseSetup
	}
	return rec
}

// historyRetryInterval 是运行历史读取失败后的重试间隔：
// 避免调用方每帧重读坏文件，同时保留用户修好文件后的自愈能力。
const historyRetryInterval = 5 * time.Second

// History 是运行历史（JSONL）的读写入口，写入时按保留天数裁剪。
type History struct {
	mu        sync.Mutex
	dir       string
	path      string
	legacy    string
	retention time.Duration
	loaded    bool
	records   []RunRecord
	loadErr   error
	loadErrAt time.Time
	pruned    int
	lastSweep time.Time
}

// historyFile 是旧版 runs.json 的整份结构，只在启动迁移时读取。
type historyFile struct {
	Runs []RunRecord `json:"runs"`
}

// OpenHistory 打开数据目录下的运行历史。
func OpenHistory(dir string, retentionDays int) *History {
	if retentionDays <= 0 {
		retentionDays = DefaultRetentionDays
	}
	return &History{
		dir:       dir,
		path:      filepath.Join(dir, historyFileName),
		legacy:    filepath.Join(dir, historyLegacyFileName),
		retention: time.Duration(retentionDays) * 24 * time.Hour,
	}
}

// nowMs 返回 UTC 毫秒，跨模块统一的运行记录时间口径。
func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// Record 追加一条运行记录：默认只往 JSONL 追加一行，不再整份重写；
// 累计裁剪到一定条数时才重写一次文件，把过期记录真正从磁盘上抹掉。
// 写路径不使用读取失败的退避缓存：用户修好运行历史后要能立即恢复落盘。
func (h *History) Record(rec RunRecord) error {
	h.mu.Lock()
	if err := h.loadLockedForce(); err != nil {
		h.mu.Unlock()
		return err
	}
	h.records = append(h.records, rec)
	now := time.Now()
	h.pruned += len(h.pruneLocked(now))
	var err error
	if h.pruned >= historyCompactThreshold {
		h.pruned = 0
		err = h.rewriteLocked()
	} else {
		err = appendHistoryLine(h.path, rec)
	}
	h.mu.Unlock()
	if err != nil {
		return err
	}
	h.sweepLogs(now)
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

// RemoveTask 删除某个任务的全部运行记录（重写文件）。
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
	h.pruned = 0
	return h.rewriteLocked()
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
	records, err := h.readLocked()
	if err != nil {
		h.loadErr, h.loadErrAt = err, time.Now()
		return h.loadErr
	}
	h.records = records
	h.pruned += len(h.pruneLocked(time.Now()))
	h.loaded = true
	h.loadErr = nil
	return nil
}

// readLocked 读取 JSONL 运行历史，并把损坏与未落盘的迁移就地修好：
// 不可解析的行跳过之后立刻重写回干净文件，JSONL 里没有记录时按迁移流程重来一次。
func (h *History) readLocked() ([]RunRecord, error) {
	records, bad, err := readHistoryFile(h.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("读取运行历史 %s 失败: %w", h.path, err)
		}
		return h.migrateLocked(true)
	}
	if bad > 0 {
		log.Printf("运行历史 %s 有 %d 行不可解析，已跳过这些行并重写干净的文件", h.path, bad)
		if err := writeHistoryLines(h.path, records); err != nil {
			return nil, fmt.Errorf("修复运行历史 %s 失败: %w", h.path, err)
		}
	}
	if len(records) > 0 {
		return records, nil
	}
	// 文件存在但一条记录也没有：这是历史被正常清空（删除任务、记录全部过期被裁剪）的结果，
	// 不算丢失，不能从 .bak 恢复，否则已删除任务的记录会被重新写回来。
	return h.migrateLocked(false)
}

// migrateLocked 把旧版 runs.json 的整份记录写成 JSONL，再把旧文件改名保留。
// 产物落盘并读回确认之后才动旧文件；产物不可用时保留旧文件，记录仍从迁移前的内容恢复。
// missingJSONL 表示 runs.jsonl 文件本身不存在，也就是历史真的丢了；
// 只有这种场景才允许读回 runs.json.bak。
func (h *History) migrateLocked(missingJSONL bool) ([]RunRecord, error) {
	var legacy historyFile
	ok, err := task.ReadJSONFile(h.legacy, &legacy)
	if err != nil {
		return nil, fmt.Errorf("读取运行历史 %s 失败: %w", h.legacy, err)
	}
	if !ok {
		if !missingJSONL {
			return nil, nil
		}
		return h.restoreBackupLocked()
	}
	if err := writeHistoryLines(h.path, legacy.Runs); err != nil {
		return nil, fmt.Errorf("迁移运行历史到 %s 失败: %w", h.path, err)
	}
	records, bad, readErr := readHistoryFile(h.path)
	if readErr != nil || bad > 0 || (len(legacy.Runs) > 0 && len(records) == 0) {
		log.Printf("迁移产物 %s 不可用（读到 %d 条、%d 行不可解析，期望 %d 条，读回错误 %v），保留 %s 并沿用迁移前的记录",
			h.path, len(records), bad, len(legacy.Runs), readErr, h.legacy)
		return legacy.Runs, nil
	}
	if err := os.Rename(h.legacy, h.legacy+".bak"); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("旧运行历史 %s 重命名为 .bak 失败（记录已迁移到 %s）: %v", h.legacy, h.path, err)
	}
	return records, nil
}

// restoreBackupLocked 在旧版 runs.json 已经不在了、runs.jsonl 文件本身也不存在时读回 runs.json.bak：
// 迁移产物真的丢失时记录只剩备份里，不能让历史静默消失。恢复出来的记录立即写回 runs.jsonl，
// 之后启动走正常读取，不必每次再读一遍备份。
// 空但存在的 runs.jsonl 是正常清空历史的结果（rewriteLocked 写出空文件），不走这里。
func (h *History) restoreBackupLocked() ([]RunRecord, error) {
	backupPath := h.legacy + ".bak"
	var backup historyFile
	ok, err := task.ReadJSONFile(backupPath, &backup)
	if err != nil {
		log.Printf("读取运行历史备份 %s 失败，保持空历史: %v", backupPath, err)
		return nil, nil
	}
	if !ok || len(backup.Runs) == 0 {
		return nil, nil
	}
	if err := writeHistoryLines(h.path, backup.Runs); err != nil {
		return nil, fmt.Errorf("从备份 %s 恢复运行历史失败: %w", backupPath, err)
	}
	log.Printf("运行历史 %s 不存在，已从备份 %s 恢复 %d 条", h.path, backupPath, len(backup.Runs))
	return backup.Runs, nil
}

// rewriteLocked 用内存里的记录重写整个 JSONL 文件。
func (h *History) rewriteLocked() error {
	return writeHistoryLines(h.path, h.records)
}

// pruneLocked 按保留天数裁掉过期记录，返回被裁掉的记录。
func (h *History) pruneLocked(now time.Time) []RunRecord {
	cutoff := now.Add(-h.retention).UnixMilli()
	kept := h.records[:0]
	var removed []RunRecord
	for _, rec := range h.records {
		if rec.FiredMs >= cutoff {
			kept = append(kept, rec)
			continue
		}
		removed = append(removed, rec)
	}
	h.records = kept
	return removed
}

// sweepLogs 清理超出保留期的运行日志，按 logSweepInterval 节流。
func (h *History) sweepLogs(now time.Time) {
	h.mu.Lock()
	if !h.lastSweep.IsZero() && now.Sub(h.lastSweep) < logSweepInterval {
		h.mu.Unlock()
		return
	}
	h.lastSweep = now
	cutoff := now.Add(-h.retention)
	h.mu.Unlock()

	sweepLogFiles(h.dir, cutoff)
}

// appendHistoryLine 往 JSONL 追加一行运行记录。
func appendHistoryLine(path string, rec RunRecord) error {
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("序列化运行记录失败: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开运行历史 %s 失败: %w", path, err)
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("写入运行历史 %s 失败: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("同步运行历史 %s 失败: %w", path, err)
	}
	return nil
}

// marshalHistoryLines 把记录序列化成 JSONL 内容。
func marshalHistoryLines(records []RunRecord) ([]byte, error) {
	var buf bytes.Buffer
	for _, rec := range records {
		line, err := json.Marshal(rec)
		if err != nil {
			return nil, fmt.Errorf("序列化运行记录失败: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// writeHistoryLines 整份重写 JSONL 运行历史，并确认产物已落盘：
// 迁移与裁剪后的文件要能挺掉电，否则可能留下空或截断的 runs.jsonl。
func writeHistoryLines(path string, records []RunRecord) error {
	data, err := marshalHistoryLines(records)
	if err != nil {
		return err
	}
	if err := task.WriteFileAtomic(path, data); err != nil {
		return fmt.Errorf("写入运行历史 %s 失败: %w", path, err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("打开运行历史 %s 失败: %w", path, err)
	}
	defer file.Close()
	if err := file.Sync(); err != nil {
		return fmt.Errorf("同步运行历史 %s 失败: %w", path, err)
	}
	return nil
}

// readHistoryFile 读取并解析 JSONL 运行历史，同时报告不可解析的行数。
func readHistoryFile(path string) ([]RunRecord, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	records, bad := parseHistoryLines(raw)
	return records, bad, nil
}

// parseHistoryLines 解析 JSONL 运行历史，返回记录与不可解析的行数。
// 写记录时被中断会留下半截行，之后的追加又会把它夹到中间，
// 因此任何不可解析的行都只跳过并计数，由调用方重写干净文件，一次半截写不会永久破坏历史。
func parseHistoryLines(raw []byte) ([]RunRecord, int) {
	lines := strings.Split(string(raw), "\n")
	records := make([]RunRecord, 0, len(lines))
	bad := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec RunRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			bad++
			continue
		}
		records = append(records, rec)
	}
	return records, bad
}
