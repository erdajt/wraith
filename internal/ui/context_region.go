package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/plugin"
)

// contextRegion gives an extension ownership even when its publication is empty.
func (a *App) contextRegion() (plugin.SurfaceRegion, bool) {
	if region, ok := a.surfaceRegion("context"); ok {
		return region, false
	}
	if !a.Config.Appearance.LatestUser || !a.shownWorking() {
		return plugin.SurfaceRegion{}, false
	}
	latest := a.latestUserStatus()
	if latest == nil {
		return plugin.SurfaceRegion{}, false
	}

	id := latest["id"].(string)
	if len(a.latestUserRegion.Links) == 0 || a.latestUserRegion.Links[0].Argument != id {
		text := strings.Join(strings.Fields(clean(latest["text"].(string))), " ")
		if text == "" {
			text = "(empty prompt)"
		}
		if latest["truncated"].(bool) {
			text += "…"
		}
		text = " › " + text
		end := utf8.RuneCountInString(text)
		a.latestUserRegion = plugin.SurfaceRegion{
			ID: "native.latest_user", Slot: "context", Revision: a.latestUserRegion.Revision + 1,
			Lines: []string{text},
			Spans: []plugin.SurfaceSpan{{End: plugin.SurfacePosition{Column: end}, Style: plugin.SurfaceStyle{Foreground: "muted"}}},
			Links: []plugin.SurfaceLink{{End: end, Action: "message.jump", Argument: id}},
		}
	}
	return a.latestUserRegion, true
}

func (a *App) shownWorking() bool {
	if a.shown.workingStatus(false) {
		return true
	}
	if len(a.awaited) == 0 || !a.shown.workingStatus(true) {
		return false
	}
	_, _, waited := a.commandStatus()
	return waited
}
