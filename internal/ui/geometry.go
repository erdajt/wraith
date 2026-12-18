package ui

type workspaceGeometry struct {
	body, prompt                     windowRect
	promptRow, promptRows            int
	activityRow, activityRows        int
	noticeRow, commandRow, footerRow int
}

func (a *App) geometry() workspaceGeometry {
	g := workspaceGeometry{
		body:   windowRect{0, 3, a.width, 0},
		prompt: windowRect{0, 0, a.width, 6}, promptRows: 4,
		noticeRow: a.height - 3, commandRow: a.height - 2, footerRow: a.height - 1,
	}
	available := a.height - g.body.y - g.prompt.height - 3
	if region, ok := a.surfaceRegion("activity"); ok {
		g.activityRows = max(0, min(len(region.Lines), 6, available-5))
	}
	g.body.height = max(5, available-g.activityRows)
	g.activityRow = g.body.y + g.body.height
	g.prompt.y = g.activityRow + g.activityRows
	g.promptRow = g.prompt.y + 1
	return g
}

func (a *App) bodyHeight() int { return a.geometry().body.height }

func (a *App) activityHeight() int { return a.geometry().activityRows }

func (a *App) promptTop() int { return a.geometry().prompt.y }

// mainWidth is the width the conversation and the prompt are drawn in.
func (a *App) mainWidth() int { return a.width }
