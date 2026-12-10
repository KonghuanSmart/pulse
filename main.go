package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/egoist/mygo"

	"pulse/internal/clock"
	"pulse/internal/runner"
	"pulse/internal/scheduler"
	"pulse/internal/service"
	"pulse/internal/task"
)

// shutdownGrace 是退出时等待 serve 子进程的总预算。
const shutdownGrace = 10 * time.Second

var (
	mainWindow *mygo.Window
	// quitting 标记退出流程已经开始：只有托盘菜单的「退出」或系统结束会话才真正结束进程，
	// 用户点关闭按钮只把窗口收进托盘。主线程访问。
	quitting bool
	// hideHintShown 记录「已最小化到托盘」提示已经弹过。主线程访问。
	hideHintShown bool
)

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	mygo.App.OnSecondInstance(func([]string, string) {
		if mainWindow == nil {
			return
		}
		if mainWindow.IsMinimized() {
			mainWindow.Restore()
		}
		mainWindow.Show()
		mainWindow.Focus()
	})

	store, err := task.Open("")
	if err != nil {
		log.Fatal(err)
	}
	dir := store.Dir()

	settings, settingsErr := service.LoadSettings(dir)
	if settingsErr != nil {
		log.Printf("读取设置失败，使用默认设置: %v", settingsErr)
	}
	if err := os.MkdirAll(settings.ScanDir, 0o755); err != nil {
		log.Printf("创建任务扫描目录 %s 失败: %v", settings.ScanDir, err)
	}

	clk := clock.New()
	run, err := runner.New(dir, settings.LogRetentionDays)
	if err != nil {
		log.Fatal(err)
	}
	run.SetClock(clk)

	dispatch := runner.NewDispatcher(run)
	sampler := service.NewNTPSampler(clk, settings.NTPServers, settings.Interval())

	core, err := service.New(service.Options{
		Store:       store,
		Runner:      run,
		Dispatch:    dispatch,
		Clock:       clk,
		Sampler:     sampler,
		Settings:    settings,
		SettingsErr: settingsErr,
	})
	if err != nil {
		log.Fatal(err)
	}

	sched := scheduler.New(clk, sampler, core)
	core.SetScheduler(sched)

	// 只把页面要用的方法暴露给前端，Core 的内部方法不跨进程。
	mygo.Bind(service.NewPulse(core))

	ctx, cancel := context.WithCancel(context.Background())
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		// 先标记退出，主窗口的关闭拦截就不会把窗口收进托盘。
		quitting = true
		// 先停调度、采样与目录监听，再同步关掉所有 serve 子进程。
		// quit 监听器返回后进程可能立即结束，清理必须在监听器里做完。
		cancel()
		shutdownCtx, done := context.WithTimeout(context.Background(), shutdownGrace)
		defer done()
		if err := dispatch.Shutdown(shutdownCtx); err != nil {
			log.Printf("关闭 serve 进程失败: %v", err)
		}
	})

	mygo.App.WhenReady(func() {
		mainWindow = mygo.NewWindow(mygo.WindowOptions{
			Title:     "pulse",
			Width:     1280,
			Height:    800,
			MinWidth:  1280,
			MinHeight: 640,
			StateKey:  "main",
			URL:       "/",
		})
		if startTray(ctx, core) != nil {
			// 有托盘才拦截关闭：点关闭按钮只把窗口收进托盘，退出走托盘菜单。
			mainWindow.OnClose(func(e *mygo.CloseEvent) {
				if quitting {
					return
				}
				e.PreventDefault()
				mainWindow.Hide()
				if hideHintShown {
					return
				}
				hideHintShown = true
				go showTrayHint()
			})
		}

		dispatch.Start(ctx)
		go sched.Run(ctx)
		go sampler.Run(ctx)
		core.Start(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
