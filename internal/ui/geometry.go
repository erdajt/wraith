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

// mainWidth is the width the conversation and the prompt are drawn in.
func (a *App) mainWidth() int { return a.width }
