package service

import "github.com/egoist/mygo"

// ChangeReason 是任务列表变化的原因。
type ChangeReason string

const (
	ReasonScan     ChangeReason = "scan"
	ReasonRegistry ChangeReason = "registry"
	ReasonRun      ChangeReason = "run"
	ReasonServe    ChangeReason = "serve"
	ReasonSettings ChangeReason = "settings"
)

// RunState 是一次运行记录的变化状态。
type RunState string

const (
	RunStarted  RunState = "started"
	RunFinished RunState = "finished"
)

type TasksChangedEvent struct {
	At           int64        `json:"at"`
	Reason       ChangeReason `json:"reason"`
	RunningCount int          `json:"runningCount"`
}

type RunsChangedEvent struct {
	At     int64    `json:"at"`
	TaskID string   `json:"taskId"`
	RunID  string   `json:"runId"`
	State  RunState `json:"state"`
}

type ClockChangedEvent struct {
	At       int64   `json:"at"`
	Busy     bool    `json:"busy"`
	OffsetMs float64 `json:"offsetMs"`
	RTTMs    float64 `json:"rttMs"`
}

type SettingsChangedEvent struct {
	At int64 `json:"at"`
}

// TasksChanged 在任务注册表、调度状态或运行状态变化时推给页面。
var TasksChanged = mygo.NewEvent[TasksChangedEvent]("tasks-changed")

// RunsChanged 在一次运行开始或结束时推给页面。
var RunsChanged = mygo.NewEvent[RunsChangedEvent]("runs-changed")

// ClockChanged 在采样开始、采样结束（时钟偏差更新）时推给页面。
var ClockChanged = mygo.NewEvent[ClockChangedEvent]("clock-changed")

// SettingsChanged 在设置写盘后推给页面。
var SettingsChanged = mygo.NewEvent[SettingsChangedEvent]("settings-changed")
