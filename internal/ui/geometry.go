package ui

// bodyHeight reserves vertical space for the header, prompt and footer.
func (a *App) bodyHeight() int { return max(5, a.height-12-a.activityHeight()) }

// activityHeight is the height of the strip an extension draws between the conversation and the prompt:
// its lines, as many as the conversation can spare.
func (a *App) activityHeight() int {
	region, ok := a.surfaceRegion("activity")
	if !ok {
		return 0
	}
	return max(0, min(len(region.Lines), 6, a.height-12-5))
}

// promptTop is the row of the prompt's upper border.
func (a *App) promptTop() int { return 3 + a.bodyHeight() + a.activityHeight() }

// mainWidth returns conversation width after reserving space for a visible side shell.
func (a *App) mainWidth() int {
	if p := a.panes[1]; p != nil && p.Visible {
		return max(30, a.width-int(float64(a.width)*a.Config.Terminal.SplitWidth)-1)
	}
	return a.width
}

// paneSize computes configured pane dimensions while retaining minimum usable sizes.
func (a *App) paneSize(index int) (int, int) {
	if index == 0 {
		return max(20, int(float64(a.width)*a.Config.Terminal.OverlayWidth)), max(6, int(float64(a.height)*a.Config.Terminal.OverlayHeight))
	}
	return max(20, min(a.width-31, int(float64(a.width)*a.Config.Terminal.SplitWidth))), max(6, a.height-6)
}
