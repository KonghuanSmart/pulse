package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"

	"pulse/internal/clock"
	"pulse/internal/nativeui"
	"pulse/internal/runner"
	"pulse/internal/scheduler"
	"pulse/internal/service"
	"pulse/internal/task"
)

const (
	// shutdownGrace 是退出时清理工作的总预算：等进行中的 Lua 运行收尾并落盘。
	shutdownGrace = 10 * time.Second
	// runDrainGrace 是总预算里留给进行中运行的上限。Lua 运行在收到取消后会很快
	// 结束并写下运行记录；没等到就记日志退出，不阻塞进程退出。
	runDrainGrace = 8 * time.Second
)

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

	// 更新窗口用原生 UI 绘制：面板本身没有 WebView，不能装 web 版的 updater.Plugin。
	mygo.Use(native.Plugin)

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

	// 界面直接调用服务层，native UI 不再经过 WebView 的 RPC 桥。
	pulse := service.NewPulse(core)
	native := nativeui.New(pulse)

	ctx, cancel := context.WithCancel(context.Background())
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		// 先标记退出，主窗口的关闭拦截就不会把窗口收进托盘。
		quitting = true
		// 先停调度、采样与目录监听，等进行中的运行收尾。
		// quit 监听器返回后进程可能立即结束，清理必须在监听器里做完。
		cancel()
		shutdownCtx, done := context.WithTimeout(context.Background(), shutdownGrace)
		defer done()
		// 被取消的 Lua 运行还要走完收尾并把运行记录写进 runs.jsonl；
		// 进程先退出的话这次运行会从历史里消失。等不到就按超时强退。
		drainCtx, cancelDrain := context.WithTimeout(shutdownCtx, runDrainGrace)
		if !core.WaitRuns(drainCtx) {
			log.Printf("仍有 %d 个运行未在 %s 内结束，不再等待", core.RunningCount(), runDrainGrace)
		}
		cancelDrain()
	})

	mygo.App.WhenReady(func() {
		mainWindow = mygo.NewWindow(mygo.WindowOptions{
			Title:     "pulse",
			Width:     1280,
			Height:    800,
			MinWidth:  1280,
			MinHeight: 640,
			StateKey:  "main",
			Content:   ui.View(native.View),
		})
		if startTray(ctx, core, native.ShowPage) != nil {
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

		go sched.Run(ctx)
		go sampler.Run(ctx)
		core.Start(ctx)
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
