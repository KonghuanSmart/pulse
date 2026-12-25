package service

import (
	"context"
	"fmt"
	"math"
	"strings"

	"pulse/internal/luaexec"
	"pulse/internal/runner"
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

// SetupTask 手动触发一次配置阶段运行；与立即运行走同一串行锁与等待输入展示。
func (p *Pulse) SetupTask(id string) error { return p.core.SetupTask(id) }

// Stop 停止任务正在进行的运行。
func (p *Pulse) Stop(id string) { p.core.Stop(id) }

// SubmitInput 提交运行中表单的用户输入：runID 与 requestID 必须对应当前待提交表单，
// 提交值按表单 spec 校验，校验失败时不关闭表单并返回错误。
func (p *Pulse) SubmitInput(taskID, runID, requestID string, values map[string]string) error {
	return p.core.SubmitInput(taskID, runID, requestID, values)
}

// ClickInputButton 点击运行中表单字段的内嵌按钮：回调在等待输入的 Lua 状态上执行，
// 返回提示文案；回调失败时返回错误且不进入冷却。
func (p *Pulse) ClickInputButton(taskID, runID, requestID, fieldKey string, values map[string]string) (InputButtonResult, error) {
	return p.core.ClickInputButton(taskID, runID, requestID, fieldKey, values)
}

// DeleteTask 彻底删除任务：先停掉运行，再依次清掉运行历史、日志目录、
// 任务目录与任务数据，最后通知界面刷新。脚本库里已经没有别的任务引用的脚本
// 一并删掉，还有任务在用时脚本留着。
// 清理过程中的问题不阻断删除，汇总后返回。
func (p *Pulse) DeleteTask(id string) error { return p.core.DeleteTask(id) }

// SetEnabled 启用或停用任务。
func (p *Pulse) SetEnabled(id string, enabled bool) error { return p.core.SetEnabled(id, enabled) }

// SaveTask 把任务详情里的改动写回 task.json。
func (p *Pulse) SaveTask(edit TaskEdit) error { return p.core.SaveTask(edit) }

// CreateTask 新建一个任务目录并返回它的详情：入口脚本写入可直接运行的模板，
// task.json 写入新 id、名称与本次填写的 cron。
func (p *Pulse) CreateTask(name, cron string) (TaskDetail, error) {
	tk, err := p.core.CreateTask(name, cron)
	if err != nil {
		return TaskDetail{}, err
	}
	return p.GetTask(tk.ID, 0)
}

// CloneTask 用源任务的脚本与声明克隆出一个新任务并返回它的详情：脚本库里只有
// 一份脚本，克隆体只复制参数声明、说明、cron、超时与本次填写的参数值，默认启用。
// name 留空时按「源名称 2」「源名称 3」……自动命名。
func (p *Pulse) CloneTask(sourceID, name string, values map[string]string) (TaskDetail, error) {
	tk, err := p.core.CloneTask(sourceID, name, values)
	if err != nil {
		return TaskDetail{}, err
	}
	return p.GetTask(tk.ID, 0)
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
				QR:      run.QR(),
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
			QR:      run.QR(),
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
		ScanDir:           cfg.ScanDir,
		RetentionDays:     cfg.LogRetentionDays,
		CalibrateMinutes:  cfg.CalibrateMinutes,
		Servers:           append([]string(nil), cfg.NTPServers...),
		IntervalChoices:   append([]int(nil), CalibrateChoices...),
		RetentionChoices:  append([]int(nil), RetentionChoices...),
		ConfigError:       p.core.ConfigError(),
		NotifyEnabled:     cfg.NotifyEnabled,
		NotifyIntervalSec: cfg.notifyIntervalSec(),
		NotifyOneBotURL:   cfg.notifyURL(),
		NotifyTokenSet:    cfg.NotifyTokenEnc != "",
		NotifyTokenErr:    cfg.NotifyTokenErr,
		NotifyTargets:     append([]NotifyTarget(nil), cfg.NotifyTargets...),
		NotifyLast:        p.core.notifyResult(),
		Defaults: SettingsInput{
			ScanDir:           defaults.ScanDir,
			RetentionDays:     defaults.LogRetentionDays,
			CalibrateMinutes:  defaults.CalibrateMinutes,
			Servers:           append([]string(nil), defaults.NTPServers...),
			NotifyIntervalSec: defaults.NotifyIntervalSec,
			NotifyOneBotURL:   defaults.NotifyOneBotURL,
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
	if err := ValidateNotifyIntervalSec(in.NotifyIntervalSec); err != nil {
		return err
	}
	oneBotURL, err := ValidateNotifyURL(in.NotifyOneBotURL)
	if err != nil {
		return err
	}
	targets, err := ValidateNotifyTargets(in.NotifyTargets)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(in.NotifyToken)
	if err := ValidateNotifyToken(token); err != nil {
		return err
	}
	sealedToken := ""
	if !in.NotifyTokenClear && token != "" {
		sealedToken, err = luaexec.SealWithMasterKey(p.core.store.Dir(), []byte(token))
		if err != nil {
			return fmt.Errorf("保存 QQ 通知访问令牌失败: %w", err)
		}
	}
	return p.core.ApplySettings(func(cfg *Settings) {
		cfg.ScanDir = dir
		cfg.LogRetentionDays = in.RetentionDays
		cfg.CalibrateMinutes = in.CalibrateMinutes
		cfg.NTPServers = servers
		cfg.NotifyEnabled = in.NotifyEnabled
		cfg.NotifyIntervalSec = in.NotifyIntervalSec
		cfg.NotifyOneBotURL = oneBotURL
		cfg.NotifyTargets = targets
		switch {
		case in.NotifyTokenClear:
			cfg.NotifyTokenEnc = ""
			cfg.NotifyToken = ""
			cfg.NotifyTokenErr = ""
		case token != "":
			cfg.NotifyTokenEnc = sealedToken
			cfg.NotifyToken = token
			cfg.NotifyTokenErr = ""
		}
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
	ScanDir           string         `json:"scanDir"`
	RetentionDays     int            `json:"retentionDays"`
	CalibrateMinutes  int            `json:"calibrateMinutes"`
	Servers           []string       `json:"servers"`
	IntervalChoices   []int          `json:"intervalChoices"`
	RetentionChoices  []int          `json:"retentionChoices"`
	ConfigError       string         `json:"configError,omitempty"`
	NotifyEnabled     bool           `json:"notifyEnabled"`
	NotifyIntervalSec int            `json:"notifyIntervalSec"`
	NotifyOneBotURL   string         `json:"notifyOneBotUrl"`
	NotifyTokenSet    bool           `json:"notifyTokenSet"`
	NotifyTokenErr    string         `json:"notifyTokenError,omitempty"`
	NotifyTargets     []NotifyTarget `json:"notifyTargets"`
	NotifyLast        *NotifyResult  `json:"notifyLast,omitempty"`
	Defaults          SettingsInput  `json:"defaults"`
}

type SettingsInput struct {
	ScanDir           string         `json:"scanDir"`
	RetentionDays     int            `json:"retentionDays"`
	CalibrateMinutes  int            `json:"calibrateMinutes"`
	Servers           []string       `json:"servers"`
	NotifyEnabled     bool           `json:"notifyEnabled"`
	NotifyIntervalSec int            `json:"notifyIntervalSec"`
	NotifyOneBotURL   string         `json:"notifyOneBotUrl"`
	NotifyToken       string         `json:"notifyToken"`
	NotifyTokenClear  bool           `json:"notifyTokenClear"`
	NotifyTargets     []NotifyTarget `json:"notifyTargets"`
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
// 被取消的记录没有真正发出，都不计入偏差分位数。
func skewSamples(records []runner.RunRecord) []float64 {
	out := make([]float64, 0, len(records))
	for _, rec := range records {
		if rec.Manual || rec.Status == runner.StatusCanceled {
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
