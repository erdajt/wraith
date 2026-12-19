package ui

type workspaceGeometry struct {
	input                                       promptViewport
	body, prompt                                windowRect
	promptRow, promptRows                       int
	activityRow, activityRows                   int
	chromeTop, noticeRow, commandRow, footerRow int
}

func (a *App) geometry() workspaceGeometry {
	g := workspaceGeometry{
		body:      windowRect{0, 1, a.width, 0},
		noticeRow: -1, commandRow: -1, footerRow: -1,
	}
	_, footer := a.surfaceRegion("footer")
	command := a.commandMode || a.searchMode || a.Config.Tips
	notice := a.shown.notice != "" || a.shown.busy || a.loading || a.waiting() != ""
	chrome := 0
	for _, visible := range []bool{footer, command, notice} {
		if visible {
			chrome++
		}
	}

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

	g.chromeTop = g.prompt.y
	if footer {
		g.chromeTop--
		g.footerRow = g.chromeTop
	}
	if command {
		g.chromeTop--
		g.commandRow = g.chromeTop
	}
	if notice {
		g.chromeTop--
		g.noticeRow = g.chromeTop
	}

	available := g.chromeTop - g.body.y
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
