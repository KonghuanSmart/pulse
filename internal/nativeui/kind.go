package nativeui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/task"
)

func kindIcon(kind task.Kind) *ui.SVG {
	if kind == task.KindExe {
		return lucide.Package()
	}
	return lucide.FileCode()
}

func kindFill(tk *theme.Tokens, kind task.Kind) ui.Color {
	if kind == task.KindExe {
		return tk.PurpleFillTertiary
	}
	return tk.OrangeFillTertiary
}

func kindColor(tk *theme.Tokens, kind task.Kind) ui.Color {
	if kind == task.KindExe {
		return tk.Purple
	}
	return tk.Orange
}

func kindTagColor(kind task.Kind) display.TagColor {
	if kind == task.KindExe {
		return display.TagPurple
	}
	return display.TagOrange
}

func toggleLabel(enabled bool) string {
	if enabled {
		return "停用任务"
	}
	return "启用任务"
}
