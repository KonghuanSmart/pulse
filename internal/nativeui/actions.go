package nativeui

import "pulse/locales"

func (a *App) setEnabled(id string, enabled bool) {
	for i := range a.tasks.Tasks {
		if a.tasks.Tasks[i].ID == id {
			a.tasks.Tasks[i].Enabled = enabled
			a.dataGen++
			break
		}
	}
	a.background("切换启用状态失败", func() error { return a.pulse.SetEnabled(id, enabled) })
}

func (a *App) runTask(id string) {
	a.background("运行任务失败", func() error { return a.pulse.RunNow(id) })
}

func (a *App) setupTask(id string) {
	a.background(locales.TaskSetupFailed(), func() error { return a.pulse.SetupTask(id) })
}

func (a *App) stopTask(id string) {
	a.background("停止任务失败", func() error {
		a.pulse.Stop(id)
		return nil
	})
}

func (a *App) openLogs(taskID string) {
	a.page = pageLogs
	a.logsPage.Select(taskID, "")
}
