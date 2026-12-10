package clockpage

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"pulse/internal/service"
)

const (
	feedGap        = float32(12)
	feedModeWidth  = float32(92)
	feedGradeWidth = float32(112)
)

func (p *Page) feedCard(c *ui.Context, tk *theme.Tokens) {
	card := sectionCard(c, tk)
	card.Children(func() {
		cardHead(c, tk, lucide.Clock(), "近期定时触发实测偏差", func() {
			ui.Text(c, "对齐效果实测明细").FontSize(12).TextColor(tk.TextDescription).SingleLine()
		})
		ui.Column(c).Padding(0, 20, 16, 20).Children(func() {
			rows := p.feedRows()
			if len(rows) == 0 {
				ui.Row(c).Padding(24, 0).Center().Children(func() {
					ui.Text(c, "还没有定时触发的偏差样本").FontSize(13).TextColor(tk.TextDescription)
				})
				return
			}
			feedHeaderRow(c, tk)
			for i, run := range rows {
				p.feedRow(c, tk, run, i < len(rows)-1)
			}
		})
	})
}

func (p *Page) feedRows() []service.RunRow {
	rows := make([]service.RunRow, 0, len(p.runs))
	for _, run := range p.runs {
		if run.SkewMs == nil {
			continue
		}
		rows = append(rows, run)
	}
	return rows
}

func (p *Page) taskName(id string) string {
	if name := p.deps.TaskName(id); name != "" {
		return name
	}
	return id
}

func feedHeaderRow(c *ui.Context, tk *theme.Tokens) {
	row := ui.Row(c).Gap(feedGap).AlignItems(ui.Center).Padding(10, 0).
		InsetShadow(0, -1, 0, 0, tk.Border)
	head := func(cell ui.Element, label string) {
		cell.Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(tk.TextDescription).SingleLine()
		})
	}
	row.Children(func() {
		head(feedGrowCell(c, 2), "任务名称")
		head(feedFixedCell(c, feedModeWidth), "运行模式")
		head(feedGrowCell(c, 1.4), "目标时刻")
		head(feedGrowCell(c, 1.15), "面板触发偏差")
		head(feedGrowCell(c, 1.15), "任务自报偏差")
		head(feedFixedCell(c, feedGradeWidth), "对齐评价")
	})
}

func (p *Page) feedRow(c *ui.Context, tk *theme.Tokens, run service.RunRow, separator bool) {
	row := ui.Row(c).Gap(feedGap).AlignItems(ui.Center).Padding(10, 0)
	if separator {
		row.InsetShadow(0, -1, 0, 0, tk.BorderSecondary)
	}
	row.Children(func() {
		skew := *run.SkewMs
		g := gradeOf(skew)
		name := p.taskName(run.TaskID)

		nameCell := feedGrowCell(c, 2)
		nameCell.Children(func() {
			text := ui.Text(c, name).FontSize(13).FontWeight(600).TextColor(tk.Text).SingleLine()
			overlay.Tooltip(c, text, name, overlay.TooltipProps{})
		})

		modeCell := feedFixedCell(c, feedModeWidth)
		modeCell.Children(func() { modeTag(c, tk, run.Mode) })

		targetCell := feedGrowCell(c, 1.4)
		targetCell.Children(func() {
			ui.Text(c, targetStamp(run.ScheduledMs)).Font("monospace").FontFeatures("tnum").
				FontSize(12).TextColor(tk.TextDescription).SingleLine()
		})

		skewCell := feedGrowCell(c, 1.15)
		skewCell.Children(func() {
			color := tk.Warning
			if g == gradeMicro {
				color = tk.Success
			}
			ui.Text(c, signed(skew)+" ms").Font("monospace").FontFeatures("tnum").
				FontSize(13).FontWeight(600).TextColor(color).SingleLine()
		})

		reportedCell := feedGrowCell(c, 1.15)
		reportedCell.Children(func() {
			text := "—"
			if run.TaskSkewMs != nil {
				text = signed(*run.TaskSkewMs) + " ms"
			}
			ui.Text(c, text).Font("monospace").FontFeatures("tnum").FontSize(12).
				TextColor(tk.TextDescription).SingleLine()
		})

		gradeCell := feedFixedCell(c, feedGradeWidth)
		gradeCell.Children(func() { gradePill(c, tk, g) })
	})
}

func feedGrowCell(c *ui.Context, weight float32) ui.Element {
	return ui.Box(c).Grow(weight).Basis(0).MinWidth(0)
}

func feedFixedCell(c *ui.Context, width float32) ui.Element {
	return ui.Box(c).Width(width).Shrink(0)
}
