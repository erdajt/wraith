package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func inspectRequest(t *testing.T, a *App) *menu {
	t.Helper()
	a.busy, a.streamStopped = true, false
	a.partial.Role = "assistant"
	draftsCommands(a).startDrafts(nil)
	a.takeDrafts(streamMsg{Serial: a.streamSerial, Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Index: 0, Name: "request_command", Arguments: `{"command":"first\nsecond\nthird","reason":"inspect"}`}}}})
	a.refreshDrafts(a.drafts)
	a.inspectDraft(draftRef{attempt: a.drafts.attempt})
	if a.inspection == nil {
		t.Fatal("received request has no inspector")
	}
	a.feedInput("gg")
	return a.inspection
}

// TestDraftInspectionHoldsAQuestionBack until the inspector is closed, and nothing that asks nobody.
func TestDraftInspectionHoldsAQuestionBack(t *testing.T) {
	for _, asks := range []bool{false, true} {
		gate := ""
		if asks {
			gate = putToTheUser
		}
		a, _ := changing(t, gate)
		a.visualMode = "visual"
		m := inspectRequest(t, a)
		runWorkspace(t, a, put(a, "new.txt", "content"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool {
				return asks && a.held != nil || !asks && !a.busy && a.taken() == nil && a.historyWork == nil
			})
		})
		if a.inspection != m || m.Preview.status != "generated" || a.popup != nil || a.visualMode != "" {
			t.Fatal("completion replaced inspection or kept a hidden selection")
		}
		if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); os.IsNotExist(err) != asks {
			t.Fatalf("asked %t: %v", asks, err)
		} else if !asks {
			continue
		}
		if a.openHeld(true); a.popup != nil {
			t.Fatal("explicit pending stole inspector input")
		}
		quiet(a)
		a.closePreview(m)
		if a.asking() == nil || a.popup.Items[a.popup.Index].Value != "view" {
			t.Fatalf("closing the inspector lost the held question, or it starts on a choice that runs something: %+v", a.popup)
		}
	}
}

func TestDraftInspectionOwnsMappedInput(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("output.normal", "x", { keys = "j" })
wraith.keymap.set("output.normal", "<F1>", function()
	wraith.input.feed("j")
end)
wraith.keymap.set("output.normal", "<Tab>", "focus.next")
wraith.keymap.set("output.normal", "<Tab>x", "noop")`)
	buffer := surfaceFixture(t, a, true)
	window := surfaceWindowFixture(t, a, buffer.ID, true)
	binding := keymap.Binding{Mode: "*", Keys: "x", Action: "noop"}
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "buffer.set_keymap", ID: buffer.ID, Owner: "config", Lease: a.plugins.Surfaces().OwnerLease("config"), Expected: buffer.Revision, Binding: &binding}); err != nil {
		t.Fatal(err)
	}
	m := inspectRequest(t, a)
	r := a.inputReader()
	a.key(key("x"))
	a.setInputMode("insert")
	if r.Buffer.Pos != 6 || r.Buffer.Mode != "normal" || a.windows[window].surface.reader.Buffer.Pos != 0 {
		t.Fatal("covered surface captured mapping or allowed editing")
	}
	a.setInputMode("visual")
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.Config.Appearance.Mouse = true
	a.mouse(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	if a.inspection != m || r.Buffer.Pos != 13 {
		t.Fatal("selection escape or mouse lost the inspector")
	}
	a.feedInput("gg")
	callback := a.key(tea.KeyMsg{Type: tea.KeyF1})
	finish(a, "new hidden transcript", nil)
	applyPluginEvents(t, a, callback)
	if r.Buffer.Pos != 6 {
		t.Fatalf("underlying final invalidated visible callback: %s", a.notice)
	}
	a.focus, a.Prompt.Mode = "prompt", "insert"
	a.Prompt.Set("/he")
	a.key(tea.KeyMsg{Type: tea.KeyTab})
	a.keymapTimeout(a.keySerial)
	if a.Prompt.String() != "/he" || a.inspection != m {
		t.Fatal("mapping timeout completed the covered prompt")
	}
	a.mapKey(tea.KeyMsg{Type: tea.KeyTab}, false, true)
	if a.Prompt.String() != "/he" {
		t.Fatal("exact mapping completed the covered prompt")
	}
	stale := queuedKeysMsg{Keys: []tea.KeyMsg{key("j")}, Owner: a.keyOwner()}
	a.closePreview(m)
	next := inspectRequest(t, a)
	a.dispatchKeys(stale)
	if a.inputReader().Buffer.Pos != 0 || next == m {
		t.Fatal("queued input crossed inspector identity")
	}
}

func TestDraftInspectionRejectsCoveredOperations(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("ask", function()
	wraith.ui.input({}, function(ctx)
		wraith.notify(ctx.data.reason)
	end)
end)`)
	buffer := surfaceFixture(t, a, false)
	window := surfaceWindowFixture(t, a, buffer.ID, false)
	m := inspectRequest(t, a)
	finish(a, "done", nil)
	result := a.callPlugin(a.pluginManifest.Callbacks[0], "", "")().(pluginResultMsg)
	applyPluginEvents(t, a, a.openPluginDialog(a.plugins, result.Result.Effects[0].Data.(plugin.Dialog)))
	if a.pluginDialog != nil || a.notice != "busy" {
		t.Fatalf("plugin dialog captured inspected input: %s", a.notice)
	}
	err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.focus", ID: a.windows[window].surface.window.ID, Owner: "config", Lease: a.plugins.Surfaces().OwnerLease("config")})
	if err == nil {
		t.Fatal("plugin focused a covered window")
	}
	if _, err := a.applyPluginConfig(a.Config); err == nil || a.reloadPlugins() != nil {
		t.Fatal("ended inspector allowed config or runtime replacement")
	}
	m.Title = strings.Repeat("long subject ", 100)
	if !strings.Contains(ansi.Strip(a.previewFrame(m)[0]), "generated") {
		t.Fatal("long subject hid the generation status")
	}
}

func TestDraftInspectionCancellationAndReplacement(t *testing.T) {
	a := pluginFixture(t, "")
	storeShell(t, a, "covered")
	m := inspectRequest(t, a)
	stopped := false
	a.cancel = func() {
		if !a.streamStopped || m.Preview.status != "cancelled" {
			t.Error("backend cancelled before the stop barrier")
		}
		stopped = true
	}
	a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
	finish(a, "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"touch late\"}}\n```", nil)
	if !stopped || a.inspection != m || a.held != nil {
		t.Fatal("covered shell swallowed cancellation or late success executed")
	}
	draftsCommands(a).startDrafts(nil)
	a.busy, a.streamStopped, stopped = true, false, false
	a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
	if a.inspection != nil || stopped || a.streamStopped {
		t.Fatal("old inspector cancelled a newer attempt")
	}
	m = inspectRequest(t, a)
	a.busy = false
	a.queued = []string{"keep"}
	a.resume(a.Session.ID)
	if a.inspection != m {
		t.Fatal("refused replacement discarded inspection")
	}
	a.queued = nil
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	a.resume(a.Session.ID)
	if a.inspection != nil || a.drafts != nil {
		t.Fatal("accepted same-id replacement retained inspection")
	}
}

func TestDormantInspectionDoesNotCaptureLentApproval(t *testing.T) {
	a := askingApp(t)
	replies(a, func(string) string { return worksOn })
	c := asking(t, a, "scout")
	root := a.shown
	a.show(c)
	m := inspectRequest(t, a)
	a.busy = false
	a.lend(true)
	if a.lent != nil {
		t.Fatal("explicit lend covered the inspector")
	}
	a.show(root)
	a.show(c)
	if a.inspection != m {
		t.Fatal("watch roundtrip lost inspection")
	}
	a.show(root)
	a.lend(true)
	if a.lent != c || c.popup == nil {
		t.Fatal("background question was not lent")
	}
	if frame := ansi.Strip(a.View()); !strings.Contains(frame, "scout · approve work") || strings.Contains(frame, "first") {
		t.Fatal("dormant inspector covered the lent approval frame")
	}
	choose(t, c.popup, "view")
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if c.popup.Preview == nil || c.popup == m || strings.Contains(ansi.Strip(a.View()), "first") {
		t.Fatal("dormant inspector captured lent approval input")
	}
	for _, k := range []tea.KeyMsg{key(":"), key("q"), {Type: tea.KeyEnter}} {
		a.Update(k)
	}
	if c.asking() == nil || c.inspection != m {
		t.Fatal("lent preview return closed the dormant inspector")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
}

func TestDraftInspectionDefersBackgroundEditor(t *testing.T) {
	a, _ := answering(t)
	a.Config.Editor = []string{"sh", "-c", "exit 0"}
	a.edit("environment", "saved output", -1)
	owner := a.shown
	other := &conversation{Session: session.New("other"), Client: a.Client}
	a.show(other)
	inspectRequest(t, a)
	a.within(owner, func() tea.Cmd { finish(a, "done", nil); return nil })
	if a.editing || len(owner.deferred) != 1 {
		t.Fatal("background editor took the inspected terminal")
	}
	a.edit("environment", "new output", -1)
	if a.editing || len(other.deferred) != 0 {
		t.Fatal("direct editor bypassed inspection")
	}
	finish(a, "inspected response done", nil)
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !a.editing || len(owner.deferred) != 0 {
		t.Fatal("closing inspection did not release queued editor")
	}
}
