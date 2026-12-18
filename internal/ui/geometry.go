package ui

type workspaceGeometry struct {
	input                            promptViewport
	body, prompt                     windowRect
	promptRow, promptRows            int
	activityRow, activityRows        int
	noticeRow, commandRow, footerRow int
}

func (a *App) geometry() workspaceGeometry {
	g := workspaceGeometry{
		body: windowRect{0, 3, a.width, 0},
	}
	const chrome = 3
	cap := a.Config.Appearance.PromptMaxLines
	if cap == 0 {
		cap = a.height / 3
	}
	cap = max(1, min(cap, a.height-g.body.y-chrome-5))
	if region, ok := a.surfaceRegion("prompt"); ok {
		a.reconcilePromptScroll()
		g.promptRows = max(1, min(len(region.Lines), cap))
	} else {
		g.input = a.promptViewport(a.width, cap)
		g.promptRows = g.input.height
	}
	g.prompt = windowRect{0, a.height - g.promptRows, a.width, g.promptRows}
	g.promptRow = g.prompt.y
	g.footerRow, g.commandRow, g.noticeRow = g.prompt.y-1, g.prompt.y-2, g.prompt.y-3
	available := g.noticeRow - g.body.y
	if region, ok := a.surfaceRegion("activity"); ok {
		g.activityRows = max(0, min(len(region.Lines), 6, available-5))
	}
	g.body.height = max(5, available-g.activityRows)
	g.activityRow = g.body.y + g.body.height
	return g
}

func (a *App) bodyHeight() int { return a.geometry().body.height }

func (a *App) activityHeight() int { return a.geometry().activityRows }

func (a *App) promptTop() int { return a.geometry().prompt.y }

// mainWidth is the width the conversation and the prompt are drawn in.
func (a *App) mainWidth() int { return a.width }
