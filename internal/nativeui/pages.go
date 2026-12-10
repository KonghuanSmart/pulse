package nativeui

import (
	"context"
	"time"

	"github.com/egoist/mygo"

	"pulse/internal/nativeui/settings"
	"pulse/internal/service"
)

func (a *App) Tasks() (service.TaskList, error) {
	var list service.TaskList
	mygo.RunOnMain(func() {
		list = a.tasks
		list.Tasks = append([]service.TaskRow(nil), a.tasks.Tasks...)
	})
	return list, nil
}

func (a *App) Runs(taskID string, limit int) ([]service.RunRow, error) {
	return a.pulse.ListRuns(taskID, limit)
}

func (a *App) OutputWindow(taskID, runID string, maxLines int) (service.RunOutput, error) {
	return a.pulse.RunOutputWindow(taskID, runID, maxLines)
}

func (a *App) ClearLog(taskID, runID string) error {
	return a.pulse.ClearLog(taskID, runID)
}

func (a *App) ToastError(title string, err error) {
	a.toastError(title, err)
}

func (a *App) Invalidate() {
	mygo.RunOnMain(a.invalidate)
}

func (a *App) Visible() bool {
	return a.page == pageLogs
}

func (a *App) ClockState() (service.ClockState, error) {
	return a.clock, nil
}

func (a *App) Calibrate(ctx context.Context) (service.ClockState, error) {
	return a.pulse.SampleNow(ctx)
}

func (a *App) TaskName(id string) string {
	for _, t := range a.tasks.Tasks {
		if t.ID == id {
			return t.Name
		}
	}
	return ""
}

func (a *App) Now() time.Time {
	return time.Now()
}

func (a *App) EditServers() {
	a.openServers()
}

func (a *App) Settings() service.SettingsView {
	return a.pulse.GetSettings()
}

func (a *App) SaveSettings(in service.SettingsInput) error {
	return a.pulse.SaveSettings(in)
}

func (a *App) ShowError(title string, err error) {
	a.toastError(title, err)
}

func (a *App) Confirm(req settings.ConfirmRequest) {
	a.askConfirm(&confirmSpec{
		title:   req.Title,
		message: req.Message,
		okText:  req.OKText,
		run: func() error {
			mygo.RunOnMain(req.OnOK)
			return nil
		},
	})
}
