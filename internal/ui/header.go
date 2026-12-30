package ui

import (
	"maps"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// headerValues are the status values that packages want in the header, warnings first, then by package and key.
func (a *App) headerValues(p palette) string {
	var warnings, others []string
	values := a.publishedValues()
	for _, name := range slices.Sorted(maps.Keys(values)) {
		for _, key := range slices.Sorted(maps.Keys(values[name])) {
			if value := values[name][key]; value.Header == "warn" {
				warnings = append(warnings, bold(p.Warn, value.Text))
			} else if value.Header != "" {
				others = append(others, bold(p.Second, value.Text))
			}
		}
	}
	return strings.Join(slices.Concat(warnings, others), " ")
}

// headerLine fits the native header around the execution mode; a full header region owns the row instead.
func (a *App) headerLine(p palette, width int) string {
	plain := func(text string) string { return strings.ReplaceAll(clean(text), "\n", " ") }
	execution, tone := strings.ToUpper(a.Config.Execution.Mode), p.Second
	if a.dangerous {
		execution, tone = "DANGEROUS", p.Warn
	}
	status := ink(p.Second, plain(a.modeName()))
	if region, owned := a.surfaceRegion("status"); owned {
		status = ""
		if len(region.Lines) > 0 {
			status = strings.ReplaceAll(styledSurfaceLine(region.Lines[0], 0, region.Spans, p), "\n", " ")
		}
	}
	status = ansi.Truncate(status, width/4, "…")
	shown := bold(tone, execution)
	if values := a.headerValues(p); values != "" {
		shown += " " + values
	}
	right := status + "  " + ansi.Truncate(shown, width/4, "…") + " "
	room := max(0, width-ansi.StringWidth(right)-1)

	state := "offline"
	if a.connected {
		state = a.Config.Provider
	}
	if a.demo {
		state = "demo"
	}
	left := bold(p.Accent, " ◈ W R A I T H") + ink(p.Muted, " / "+ansi.Truncate(plain(state), 12, "…"))
	if place := a.place(); place != "" {
		left += ink(p.Second, " / "+ansi.Truncate(plain(place), 32, "…"))
	}

	modelRoom := room - ansi.StringWidth(left) - 3
	switch a.Config.Appearance.HeaderModel {
	case "show":
		modelRoom = min(24, width/3, max(0, room-3))
		left = ansi.Truncate(left, max(0, room-modelRoom-3), "…")
	case "hide":
		modelRoom = 0
	default:
		if modelRoom < 8 {
			modelRoom = 0
		}
	}
	if modelRoom > 0 {
		left += ink(p.Muted, " / ") + ink(p.FG, ansi.Truncate(plain(a.Session.Model), modelRoom, "…"))
	}
	return base(p, fit(left, room)+" "+right, width)
}
