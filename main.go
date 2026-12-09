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

var mainWindow *mygo.Window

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

		dispatch.Start(ctx)
		go sched.Run(ctx)
		go sampler.Run(ctx)
		core.Start(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
