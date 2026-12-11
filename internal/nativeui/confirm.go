package nativeui

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

type confirmSpec struct {
	title     string
	message   string
	okText    string
	busyText  string
	failTitle string
	run       func() error
}

func (a *App) askConfirm(spec *confirmSpec) {
	a.confirm = spec
	a.confirmBusy = false
	a.confirmOpen = true
}

func (a *App) askDelete(t service.TaskRow) {
	scriptNote := ""
	if t.Script != "" {
		shared := 0
		for _, item := range a.tasks.Tasks {
			if item.Script == t.Script {
				shared++
			}
		}
		cfg := a.pulse.GetSettings()
		defaultScan := sameCleanPath(cfg.ScanDir, cfg.Defaults.ScanDir)
		switch {
		case shared > 1:
			scriptNote = "脚本位于脚本库且仍被其它任务共用，不会被删除，同脚本的其它任务不受影响。"
		case defaultScan:
			scriptNote = "脚本位于脚本库而非任务目录；已无其它任务引用，该脚本也会一并清理。"
		default:
			scriptNote = "当前扫描目录非默认目录，脚本库中的对应脚本不会自动清理，仍保留在脚本库中。"
		}
	}
	a.askConfirm(&confirmSpec{
		title: "删除任务「" + t.Name + "」？",
		message: "将删除该任务目录（含 task.json 与目录内其它文件）：" + t.Path +
			"，并清除它的运行历史与运行日志、pulse.store 持久化数据、pulse.secret 凭据。" +
			scriptNote + "此操作不可恢复。",
		okText:    "删除任务",
		busyText:  "删除中…",
		failTitle: "删除任务失败",
		run:       func() error { return a.pulse.DeleteTask(t.ID) },
	})
}

func sameCleanPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if absA, err := filepath.Abs(a); err == nil {
		a = absA
	}
	if absB, err := filepath.Abs(b); err == nil {
		b = absB
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (a *App) modalConfirm(c *ui.Context, tk *theme.Tokens) {
	spec := a.confirm
	if spec == nil {
		return
	}
	feedback.Modal(c, &a.confirmOpen, feedback.ModalProps{
		Title:    spec.title,
		Width:    460,
		NoFooter: true,
	}, func() {
		ui.Column(c).Gap(16).Children(func() {
			ui.Text(c, spec.message).FontSize(14).TextColor(tk.Text).LineHeight(1.55)
			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				cancel := action.Button(c, "取消操作", action.ButtonProps{Size: theme.Small})
				cancel.Disabled(a.confirmBusy)
				if cancel.Clicked() {
					a.confirmOpen = false
				}
				label := spec.okText
				if a.confirmBusy && spec.busyText != "" {
					label = spec.busyText
				}
				ok := action.Button(c, label, action.ButtonProps{Size: theme.Small})
				ok.Background(tk.Error).Border(1, tk.Error).TextColor(tk.PrimaryForeground)
				ok.Disabled(a.confirmBusy)
				if ok.Clicked() {
					a.runConfirm()
				}
			})
		})
	})
}

func (a *App) runConfirm() {
	spec := a.confirm
	if spec == nil || a.confirmBusy {
		return
	}
	a.confirmBusy = true
	go func() {
		err := spec.run()
		mygo.RunOnMain(func() {
			a.confirmBusy = false
			if err != nil {
				a.toastError(spec.failTitle, err)
			} else {
				a.confirmOpen = false
				a.refreshTasks()
				a.refreshClock()
			}
			a.invalidate()
		})
	}()
}
