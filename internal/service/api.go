package service

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"pulse/internal/runner"
	"pulse/internal/task"
)

// Pulse 是暴露给前端的服务：只有四个页面要用的方法，Core 的内部方法
// （Fire、Start、SetScheduler、SyncError 等）留在 Core 上，不跨进程暴露。
type Pulse struct {
	core *Core
}

// NewPulse 把数据层包装成前端可调用的服务。
func NewPulse(c *Core) *Pulse { return &Pulse{core: c} }

// ListTasks 返回任务页的整表数据：每个任务的调度、状态与运行概览。
func (p *Pulse) ListTasks() (TaskList, error) {
	c := p.core
	list := TaskList{
		RunningCount: c.RunningCount(),
		Syncing:      c.Syncing(),
		Paused:       c.Paused(),
		ScanError:    c.SyncError(),
	}
	rows, err := c.taskRows()
	if err != nil {
		list.HistoryError = err.Error()
		return list, nil
	}
	list.Tasks = rows
	return list, nil
}

// GetTask 返回任务详情面板的数据：任务本身与最近 runLimit 条运行记录。
func (p *Pulse) GetTask(id string, runLimit int) (TaskDetail, error) {
	c := p.core
	tk, ok := c.Task(id)
	if !ok {
		return TaskDetail{}, fmt.Errorf("任务 %s 不存在", id)
	}
	last, err := c.LastRecords()
	if err != nil {
		return TaskDetail{}, err
	}
	row := c.taskRow(tk, last, c.RunningIDs(), c.clk.Now())
	runs, err := c.runRows(id, runLimit)
	if err != nil {
		return TaskDetail{}, err
	}
	return TaskDetail{Task: row, Runs: runs}, nil
}

// RunNow 手动触发一次运行。
func (p *Pulse) RunNow(id string) error { return p.core.RunNow(id) }

// Stop 停止任务正在进行的运行。
func (p *Pulse) Stop(id string) { p.core.Stop(id) }

// DeleteTask 彻底删除任务：先停掉运行与 serve 进程，再依次清掉注册表条目、
// 运行历史、日志目录与磁盘上的任务文件，最后通知界面刷新。
// 清理过程中的问题（关 serve、清历史、清日志、删文件）不阻断删除，汇总后返回。
func (p *Pulse) DeleteTask(id string) error { return p.core.DeleteTask(id) }

// SetEnabled 启用或停用任务。
func (p *Pulse) SetEnabled(id string, enabled bool) error { return p.core.SetEnabled(id, enabled) }

// ResumeServe 让被标记异常的 serve 任务重新开始监督。
func (p *Pulse) ResumeServe(id string) error { return p.core.ResumeServe(id) }

// SaveTask 把任务详情里的改动写回注册表。
func (p *Pulse) SaveTask(edit TaskEdit) error { return p.core.SaveTask(edit) }

// ProbeTask 探测一个外部任务文件，供添加任务对话框预览元数据。
func (p *Pulse) ProbeTask(ctx context.Context, path string) (ProbeInfo, error) {
	path = strings.TrimSpace(path)
	res, err := probePath(ctx, path)
	if err != nil {
		return ProbeInfo{}, err
	}
	d := res.Describe
	return ProbeInfo{
		Path:       path,
		Kind:       kindOfPath(path),
		Name:       d.Name,
		Cron:       d.Cron,
		Desc:       d.Desc,
		Mode:       d.Mode,
		TimeoutSec: d.TimeoutSec,
		Protocol:   d.Protocol,
		Params:     paramRows(task.Task{Describe: d}),
	}, nil
}

// AddTask 把外部任务文件注册进任务表，name 非空时作为显示名。
func (p *Pulse) AddTask(ctx context.Context, path, name string) error {
	_, err := p.core.AddTask(ctx, strings.TrimSpace(path), name)
	return err
}

// ListRuns 返回运行记录，最新优先；taskID 为空时返回全部任务的记录。
func (p *Pulse) ListRuns(taskID string, limit int) ([]RunRow, error) {
	return p.core.runRows(taskID, limit)
}

// RunOutput 返回一次运行的输出尾部（默认最多 runner.DefaultLogTailLines 行）；
// 运行进行中时返回内存里的实时输出。被省略的行数见 dropped。
func (p *Pulse) RunOutput(taskID, runID string) (RunOutput, error) {
	return p.RunOutputWindow(taskID, runID, 0)
}

// RunOutputWindow 返回一次运行最近 maxLines 行的输出；maxLines<=0 时用默认窗口。
// 只按窗口读取日志尾部，不再把整个日志文件组装成全部行。
// 进行中的运行在内存里只保留 activeRunMaxLines 行，请求更大的窗口时改从完整的日志文件读尾部。
func (p *Pulse) RunOutputWindow(taskID, runID string, maxLines int) (RunOutput, error) {
	if maxLines <= 0 {
		maxLines = runner.DefaultLogTailLines
	}
	if run, ok := p.core.LiveRun(runID); ok {
		if maxLines > activeRunMaxLines {
			tail, err := p.core.ReadLogTail(run.TaskID, runID, maxLines)
			if err != nil {
				return RunOutput{}, err
			}
			return RunOutput{
				RunID:   runID,
				TaskID:  run.TaskID,
				Active:  true,
				Lines:   logLineViews(tail.Lines),
				Total:   tail.Total,
				Dropped: tail.Dropped,
				Limit:   maxLines,
			}, nil
		}
		lines, dropped := run.Snapshot()
		return RunOutput{
			RunID:   runID,
			TaskID:  run.TaskID,
			Active:  true,
			Lines:   logLineViews(lines),
			Total:   len(lines) + dropped,
			Dropped: dropped,
			Limit:   activeRunMaxLines,
		}, nil
	}
	tail, err := p.core.ReadLogTail(taskID, runID, maxLines)
	if err != nil {
		return RunOutput{}, err
	}
	return RunOutput{
		RunID:   runID,
		TaskID:  taskID,
		Lines:   logLineViews(tail.Lines),
		Total:   tail.Total,
		Dropped: tail.Dropped,
		Limit:   maxLines,
	}, nil
}

// ClearLog 清空一次运行的输出，运行历史保留。
func (p *Pulse) ClearLog(taskID, runID string) error { return p.core.ClearLog(taskID, runID) }

// ClockState 返回授时页的全部数据。
func (p *Pulse) ClockState() (ClockState, error) { return p.clockState() }

// SampleNow 立即采样一次；采样结果通过 clock-changed 事件推送，错误直接返回。
func (p *Pulse) SampleNow(ctx context.Context) (ClockState, error) {
	if _, err := p.core.sampler.Sample(ctx); err != nil {
		return ClockState{}, err
	}
	return p.clockState()
}

// GetSettings 返回设置页的当前配置、可选项与默认值。
func (p *Pulse) GetSettings() SettingsView {
	cfg := p.core.Settings()
	defaults := DefaultSettings(p.core.store.Dir())
	return SettingsView{
		ScanDir:          cfg.ScanDir,
		RetentionDays:    cfg.LogRetentionDays,
		CalibrateMinutes: cfg.CalibrateMinutes,
		Servers:          append([]string(nil), cfg.NTPServers...),
		IntervalChoices:  append([]int(nil), CalibrateChoices...),
		RetentionChoices: append([]int(nil), RetentionChoices...),
		ConfigError:      p.core.ConfigError(),
		Defaults: SettingsInput{
			ScanDir:          defaults.ScanDir,
			RetentionDays:    defaults.LogRetentionDays,
			CalibrateMinutes: defaults.CalibrateMinutes,
			Servers:          append([]string(nil), defaults.NTPServers...),
		},
	}
}

// SaveSettings 校验并写盘设置，扫描目录变化由目录监听自动触发重扫。
func (p *Pulse) SaveSettings(in SettingsInput) error {
	dir := strings.TrimSpace(in.ScanDir)
	if dir == "" {
		return fmt.Errorf("任务扫描目录不能为空")
	}
	servers, err := ValidateServers(in.Servers)
	if err != nil {
		return err
	}
	if err := EnsureScanDir(dir); err != nil {
		return err
	}
	return p.core.ApplySettings(func(cfg *Settings) {
		cfg.ScanDir = dir
		cfg.LogRetentionDays = in.RetentionDays
		cfg.CalibrateMinutes = in.CalibrateMinutes
		cfg.NTPServers = servers
	})
}

// ServerState 是授时页服务器行的状态。
type ServerState string

const (
	ServerBase    ServerState = "base"
	ServerOK      ServerState = "ok"
	ServerErr     ServerState = "err"
	ServerPending ServerState = "pending"
)

type ServerRow struct {
	Addr     string      `json:"addr"`
	State    ServerState `json:"state"`
	Stratum  uint8       `json:"stratum"`
	OffsetMs float64     `json:"offsetMs"`
	RTTMs    float64     `json:"rttMs"`
	JitterMs float64     `json:"jitterMs"`
	Err      string      `json:"err,omitempty"`
}

type SampleRow struct {
	Idx      int     `json:"idx"`
	OffsetMs float64 `json:"offsetMs"`
	RTTMs    float64 `json:"rttMs"`
}

type ClockState struct {
	OffsetMs        float64     `json:"offsetMs"`
	RTTMs           float64     `json:"rttMs"`
	Busy            bool        `json:"busy"`
	BeijingTime     string      `json:"beijingTime"`
	LastCalibration string      `json:"lastCalibration"`
	Interval        string      `json:"interval"`
	DriftPPM        *float64    `json:"driftPpm,omitempty"`
	SkewCount       int         `json:"skewCount"`
	P50Ms           *float64    `json:"p50Ms,omitempty"`
	P95Ms           *float64    `json:"p95Ms,omitempty"`
	P99Ms           *float64    `json:"p99Ms,omitempty"`
	Servers         []ServerRow `json:"servers"`
	Samples         []SampleRow `json:"samples"`
	Error           string      `json:"error,omitempty"`
}

type SettingsView struct {
	ScanDir          string        `json:"scanDir"`
	RetentionDays    int           `json:"retentionDays"`
	CalibrateMinutes int           `json:"calibrateMinutes"`
	Servers          []string      `json:"servers"`
	IntervalChoices  []int         `json:"intervalChoices"`
	RetentionChoices []int         `json:"retentionChoices"`
	ConfigError      string        `json:"configError,omitempty"`
	Defaults         SettingsInput `json:"defaults"`
}

type SettingsInput struct {
	ScanDir          string   `json:"scanDir"`
	RetentionDays    int      `json:"retentionDays"`
	CalibrateMinutes int      `json:"calibrateMinutes"`
	Servers          []string `json:"servers"`
}

// clockState 把采样结果与时钟状态整理成授时页的数据。
func (p *Pulse) clockState() (ClockState, error) {
	c := p.core
	cal := c.sampler.Last()
	now := c.clk.Now()
	state := ClockState{
		OffsetMs:        millis(c.clk.Offset()),
		RTTMs:           millis(c.clk.RTT()),
		Busy:            c.sampler.Busy(),
		BeijingTime:     formatBeijing(now, "15:04:05.000"),
		LastCalibration: formatSince(c.clk.LastCalibration(), now),
		Interval:        formatInterval(c.Settings().CalibrateMinutes),
		Servers:         serverRows(c, cal),
		Samples:         sampleRows(cal),
	}
	if cal.Err != nil {
		state.Error = cal.Err.Error()
	}
	if drift, ok := c.clk.Drift(); ok {
		state.DriftPPM = floatPtr(drift.RatePPM)
	}

	records, err := c.AllRecords()
	if err != nil {
		return ClockState{}, err
	}
	skews := skewSamples(records)
	if len(skews) > 0 {
		state.SkewCount = len(skews)
		state.P50Ms = floatPtr(percentile(skews, 0.5))
		state.P95Ms = floatPtr(percentile(skews, 0.95))
		state.P99Ms = floatPtr(percentile(skews, 0.99))
	}
	return state, nil
}

// skewSamples 只取真正发出去的定时触发记录：手动触发的 skew 没有精度含义，
// 跳过、协议违规与被取消的记录没有真正发出，都不计入偏差分位数。
func skewSamples(records []runner.RunRecord) []float64 {
	out := make([]float64, 0, len(records))
	for _, rec := range records {
		if rec.Manual || rec.Status == runner.StatusSkipped || rec.Status == runner.StatusProtocol || rec.Status == runner.StatusCanceled {
			continue
		}
		out = append(out, math.Abs(rec.SkewMs))
	}
	return out
}

// serverRows 按当前生效的服务器列表出表：上一轮没采到的服务器也占一行。
func serverRows(c *Core, cal Calibration) []ServerRow {
	configured := c.sampler.Servers()
	lastRound := make(map[string]ServerSample, len(cal.Servers))
	for _, server := range cal.Servers {
		lastRound[server.Addr] = server
	}
	base, hasBase := cal.Base()
	rows := make([]ServerRow, 0, len(configured))
	for _, addr := range configured {
		row := ServerRow{Addr: addr, State: ServerPending}
		server, ok := lastRound[addr]
		if !ok {
			rows = append(rows, row)
			continue
		}
		if server.Err != nil {
			row.State = ServerErr
			row.Err = server.Err.Error()
			rows = append(rows, row)
			continue
		}
		row.State = ServerOK
		if hasBase && base.Addr == addr {
			row.State = ServerBase
		}
		row.Stratum = server.Result.Stratum
		row.OffsetMs = millis(server.Result.Offset)
		row.RTTMs = millis(server.Result.RTT)
		row.JitterMs = millis(server.Result.Jitter)
		rows = append(rows, row)
	}
	return rows
}

// sampleRows 返回基准源本轮的各次采样。
func sampleRows(cal Calibration) []SampleRow {
	base, ok := cal.Base()
	if !ok {
		return nil
	}
	rows := make([]SampleRow, 0, len(base.Samples))
	for i, sample := range base.Samples {
		rows = append(rows, SampleRow{Idx: i + 1, OffsetMs: millis(sample.Offset), RTTMs: millis(sample.RTT)})
	}
	return rows
}

// probePath 按任务类型探测元数据：.lua 解析头部注释，其余跑 describe 子命令。
func probePath(ctx context.Context, path string) (task.ProbeResult, error) {
	if kindOfPath(path) == task.KindLua {
		return task.ProbeLua(path)
	}
	return task.Probe(ctx, path)
}

func kindOfPath(path string) task.Kind {
	if strings.EqualFold(filepath.Ext(path), ".lua") {
		return task.KindLua
	}
	return task.KindExe
}
