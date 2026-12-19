package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

type regionHit struct {
	native               bool
	runtime              *plugin.Runtime
	conversation         *conversation
	region, owner, lease string
	slot, session        string
	revision             uint64
	link                 plugin.SurfaceLink
	binding              plugin.CommandBinding
	rect                 windowRect
	width, height        int
}

type regionPress struct {
	hit      regionHit
	x, y     int
	canceled bool
}

// recordRegionLinks binds visible source cells to their immutable publication.
func (a *App) recordRegionLinks(region plugin.SurfaceRegion, row int, native bool) {
	if len(region.Links) == 0 || !native && (a.plugins == nil || a.surfaceRuntime != a.plugins) {
		return
	}

	_, ends, cells := surfaceLineCoordinates(region.Lines[0])
	visible := 0
	for visible+1 < len(ends) && cells[ends[visible+1]] <= a.width {
		visible = ends[visible+1]
	}
	for _, link := range region.Links {
		end := min(link.End, visible)
		if link.Start >= end || cells[link.Start] == cells[end] {
			continue
		}

		hit := regionHit{
			native: native, runtime: a.plugins, conversation: a.shown, session: a.shown.Session.ID,
			region: region.ID, owner: region.Owner,
			slot: region.Slot, revision: region.Revision, link: link,
			rect: windowRect{cells[link.Start], row, cells[end] - cells[link.Start], 1}, width: a.width, height: a.height,
		}
		if !native {
			hit.lease = a.plugins.Surfaces().OwnerLease(region.Owner)
		}
		if strings.HasPrefix(link.Action, "command.") {
			entry, _ := a.pluginManifest.LookupCommand(strings.TrimPrefix(link.Action, "command."))
			hit.binding = entry.Binding
		}
		a.regionFrame = append(a.regionFrame, hit)
	}
}

func (a *App) regionInputAvailable() bool {
	return a.Config.Appearance.Mouse && a.pointerInputAvailable()
}

func (a *App) pointerInputAvailable() bool {
	if a.width < 50 || a.height < 18 || !a.onScreen() || a.shown.inspection != nil || a.editing || a.popup != nil || a.lent != nil || a.pluginDialog != nil || a.deciding() {
		return false
	}
	_, _, completing := a.completions()
	return !completing
}

// validRegionHit rejects a superseded publication even when no new frame has been drawn.
func (a *App) validRegionHit(hit regionHit) bool {
	if !a.regionInputAvailable() || hit.conversation != a.shown || hit.session != a.shown.Session.ID || hit.width != a.width || hit.height != a.height || a.screenRectCovered(hit.rect) {
		return false
	}
	if hit.native {
		region, native := a.contextRegion()
		if !native || region.Revision != hit.revision || len(region.Links) != 1 || region.Links[0] != hit.link {
			return false
		}
	} else {
		if a.plugins == nil || hit.runtime != a.plugins || a.surfaceRuntime != hit.runtime {
			return false
		}
		region, ok := a.surfaceRegion(hit.slot)
		if !ok || region.ID != hit.region || region.Revision != hit.revision || !a.plugins.Surfaces().OwnerValid(hit.owner, hit.lease) {
			return false
		}
	}
	g := a.geometry()
	row := 0
	switch hit.slot {
	case "footer":
		row = g.footerRow
	case "context":
		row = g.contextRow
	}
	if row != hit.rect.y {
		return false
	}
	if strings.HasPrefix(hit.link.Action, "command.") {
		entry, found := a.pluginManifest.LookupCommand(strings.TrimPrefix(hit.link.Action, "command."))
		if !found || entry.Binding != hit.binding {
			return false
		}
	}
	_, ok := a.actions[hit.link.Action]
	return ok
}

func (a *App) reconcileRegionPress() {
	if press := a.regionPress; press != nil && !press.canceled && !a.validRegionHit(press.hit) {
		press.canceled = true
	}
}

func (a *App) beginRegionPress(m tea.MouseMsg) bool {
	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft || !a.regionInputAvailable() || a.screenRectCovered(windowRect{m.X, m.Y, 1, 1}) {
		return false
	}
	for _, hit := range a.regionFrame {
		if m.Y == hit.rect.y && m.X >= hit.rect.x && m.X < hit.rect.x+hit.rect.width {
			a.regionPress = &regionPress{hit: hit, x: m.X, y: m.Y, canceled: !a.validRegionHit(hit)}
			return true
		}
	}
	return false
}

// finishRegionPress consumes canceled gestures through release without clicking newly exposed content.
func (a *App) finishRegionPress(m tea.MouseMsg) tea.Cmd {
	press := a.regionPress
	if m.X != press.x || m.Y != press.y || m.Action == tea.MouseActionPress || m.Action == tea.MouseActionRelease && m.Button != tea.MouseButtonLeft && m.Button != tea.MouseButtonNone {
		press.canceled = true
	}
	a.reconcileRegionPress()
	if m.Action != tea.MouseActionRelease {
		return nil
	}

	a.regionPress = nil
	if press.canceled {
		return nil
	}
	return a.runAction(press.hit.link.Action, press.hit.link.Argument)
}
