package ui

import (
	"cmp"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// Update records lifecycle transitions and queues plugin events after normal state handling.
// extensions observe the conversation on screen, so only its replies are announced.
// who listens is part of the status that is compared, so a status line that loads later draws at once.
// results of model work, ticks and model details that arrive after quitting are dropped, because they save or send;
// other messages still release what they own.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case workMsg, tick, infoMsg:
		select {
		case <-a.done:
			return a, nil
		default:
		}
	}

	if work, ok := msg.(workMsg); ok {
		model, cmd := a.Update(work.Msg)
		return model, tea.Batch(cmd, a.listen())
	}
	a.reconcileEditor()
	defer a.reconcileEditor()
	a.reconcileEmblem()
	defer a.reconcileEmblem()
	a.reconcileMouseRows()
	defer a.reconcileMouseRows()
	a.reconcileClipboard()
	defer a.reconcileClipboard()
	a.reconcileRegionPress()
	defer a.reconcileRegionPress()
	defer a.flushInspection()
	defer a.reconcileShellKeys()
	a.reconcileCall()
	defer a.reconcileCall()
	a.reconcileWorkspaceQueries(false)
	depth := a.pluginDepth
	if result, ok := msg.(pluginResultMsg); ok {
		a.pluginDepth = result.Depth
	}
	defer func() { a.pluginDepth = depth }()
	if a.plugins == nil {
		model, cmd := a.update(msg)
		return model, tea.Batch(cmd, a.within(a.shown, a.settleDeferred), a.within(a.root(), a.settleDeferred), a.within(a.shown, a.openPackageEdit))
	}
	before := a.plugins.Surfaces().Index()
	a.observeWorkspaceServices()
	a.reconcileSurfaces()
	dialogCommand := a.reconcilePluginDialog()
	session, window, places := a.Session.ID, a.windowID, a.windowPlaces()
	stream, streaming := msg.(streamMsg)
	finished := streaming && (stream.owner == nil || stream.owner == a.shown) && stream.Final && stream.Retry == 0 && stream.Serial == a.streamSerial && a.busy && !a.compacting
	model, cmd := a.update(msg)
	cmd = tea.Batch(cmd, a.within(a.shown, a.settleDeferred), a.within(a.root(), a.settleDeferred), a.within(a.shown, a.openPackageEdit))
	a.observeWorkspaceServices()
	a.reconcileWorkspaceQueries(false)
	select {
	case <-a.done:
		return model, cmd
	default:
	}
	a.applyDueSurfaces()
	a.reconcileSurfaces()
	a.syncNativeSurfaces()
	cmds := []tea.Cmd{cmd, dialogCommand, a.reconcilePluginDialog(), a.settleShells(), a.answerNews()}
	cmds = append(cmds, a.flushWorkspaceEvents())
	overtaken := a.eventsOvertaken
	a.eventsOvertaken = nil
	if session != a.Session.ID || slices.Contains(overtaken, "session_changed") {
		cmds = append(cmds, a.announce("session_changed"))
	}
	after := a.plugins.Surfaces().Index()
	if slices.Contains(overtaken, "window_changed") || window != a.windowID || !reflect.DeepEqual(places, a.windowPlaces()) || !reflect.DeepEqual(before.Windows, after.Windows) {
		cmds = append(cmds, a.announce("window_changed"))
	}
	if surfaceTextChanged(before.Buffers, after.Buffers) {
		a.bufferEventPending = true
		a.bufferEventRuntime = a.plugins
	}
	cmds = append(cmds, a.flushBufferEvent())
	if finished {
		cmds = append(cmds, a.callPlugin("", "response_finished", ""))
	}
	if listeners := a.pluginManifest.Listeners["status_changed"]; len(listeners) > 0 {
		if mark := a.statusMark() + strings.Join(listeners, ","); mark != a.statusSeen {
			a.statusSeen = mark
			cmds = append(cmds, a.announce("status_changed"))
		}
	}
	if a.chainWakes {
		a.chainWakes = false
		cmds = append(cmds, tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return chainMsg{} }))
	}
	return model, tea.Batch(cmds...)
}

// chainMsg brings the update that announces what a chain of callbacks had no room for.
type chainMsg struct{}

// announce tells listeners of a state, now or with a later update.
func (a *App) announce(event string) tea.Cmd {
	cmd, err := a.queuePluginData("", event, "", nil, nil)
	if a.waits(err) {
		a.announceAgain(event)
	} else if err != nil {
		a.notice = err.Error()
	}
	return cmd
}

// waits says whether an event that found no room is announced later. any change an update finds counts to the chain of
// the callback the update is for, so a long chain may only be a busy workspace. one that is as long a fourth time, each
// within a second of the last, is taken for a listener that announces itself, and ends.
func (a *App) waits(err error) bool {
	if !errors.Is(err, errPluginChain) {
		return errors.Is(err, plugin.ErrQueueFull)
	}
	if a.chainWakes {
		return true
	}
	if time.Since(a.chainEnded) >= time.Second {
		a.chainEnds = 0
	}
	a.chainEnded = time.Now()
	a.chainEnds++
	a.chainWakes = a.chainEnds < 4
	return a.chainWakes
}

// noteEventOrder announces a state again when what listeners drew for an older one is done after a newer one, in the
// observer or in a callback it left the work to.
func (a *App) noteEventOrder(m pluginResultMsg) {
	if m.Runtime != a.plugins {
		return
	}
	event := cmp.Or(m.Event, m.Follows)
	drawn := event
	switch event {
	case "ready", "session_changed", "status_changed":
		drawn = "status_changed"
	case "window_changed", "buffer_changed", "jobs_changed", "terminals_changed", "conversations_changed":
	default:
		return
	}

	if m.Order >= a.eventDone[drawn] {
		if a.eventDone == nil {
			a.eventDone = map[string]uint64{}
		}
		a.eventDone[drawn] = m.Order
		return
	}
	if m.Drew {
		a.announceAgain(event)
	}
}

// announceAgain tells listeners of a state again with the next update.
func (a *App) announceAgain(event string) {
	switch event {
	case "ready", "status_changed":
		a.statusSeen = ""
	case "session_changed", "window_changed":
		a.eventsOvertaken = append(a.eventsOvertaken, event)
	case "buffer_changed":
		a.bufferEventPending, a.bufferEventRuntime = true, a.plugins
	default:
		delete(a.workspaceEvents.fingerprints, event)
	}
}

// surfaceTextChanged ignores styling updates so decoration observers do not trigger themselves.
func surfaceTextChanged(before, after []plugin.SurfaceBufferInfo) bool {
	if len(before) != len(after) {
		return true
	}
	for i, buffer := range before {
		if buffer.ID != after[i].ID || buffer.TextRevision != after[i].TextRevision {
			return true
		}
	}
	return false
}

// flushBufferEvent retries the latest full index after queue pressure without retaining every edit.
func (a *App) flushBufferEvent() tea.Cmd {
	if !a.bufferEventPending {
		return nil
	}
	if a.bufferEventRuntime != a.plugins {
		a.bufferEventPending = false
		return nil
	}
	data := map[string]any{"buffers": a.plugins.Surfaces().Index().Buffers}
	cmd, err := a.queuePluginData("", "buffer_changed", "", data, nil)
	if a.waits(err) {
		return nil
	}
	a.bufferEventPending = false
	if err != nil {
		a.notice = "lua buffer event: " + err.Error()
	}
	return cmd
}
