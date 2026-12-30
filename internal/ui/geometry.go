package ui

type workspaceGeometry struct {
	input                                       promptViewport
	body, prompt, promptText                    windowRect
	activityRow, activityRows                   int
	contextRow                                  int
	chromeTop, noticeRow, commandRow, footerRow int
}

func (a *App) geometry() workspaceGeometry {
	g := workspaceGeometry{
		body:       windowRect{0, 1, a.width, 0},
		contextRow: -1, noticeRow: -1, commandRow: -1, footerRow: -1,
	}
	if region, _ := a.surfaceRegion("context"); len(region.Lines) > 0 {
		g.contextRow = 1
		g.body.y++
	}

	_, footer := a.surfaceRegion("footer")
	bottom, border := a.height, 0
	if footer {
		bottom--
		g.footerRow = bottom
	}
	if a.Config.Appearance.PromptBorder {
		border = 1
	}

	command := a.commandMode || a.searchMode || a.Config.Tips
	notice := a.shown.notice != "" || a.shown.busy && len(a.shown.queued) > 0 || a.activity(a.shown).fallback != "" || a.loading || a.waiting() != ""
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
	cap = max(1, min(cap, a.height-g.body.y-chrome-2*border-5))
	g.promptText = windowRect{border, 0, max(1, a.width-2*border), 1}
	if region, ok := a.surfaceRegion("prompt"); ok {
		a.reconcilePromptScroll()
		g.promptText.height = max(1, min(len(region.Lines), cap))
	} else {
		g.input = a.promptViewport(g.promptText.width, cap)
		g.promptText.height = g.input.height
	}
	g.prompt = windowRect{0, bottom - g.promptText.height - 2*border, a.width, g.promptText.height + 2*border}
	g.promptText.y = g.prompt.y + border

	g.chromeTop = g.prompt.y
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
