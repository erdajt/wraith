package ui

import (
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
)

// managerViewApp attaches the distributed manager to an isolated ui fixture.
func managerViewApp(t *testing.T, source string) *App {
	t.Helper()
	selected, err := distribution.Prepare(t.Context(), "shroud", t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	return pluginFixture(t, source, plugin.PackageRoot{Directory: selected.Path, Namespaces: []string{"shroud", "wraith.manager"}})
}

const managerViewFixture = `local manager={}
local ran={}
local package={name="example",source={kind="git",url="https://example.com/plugin"},installed=true,loaded=false,state="installed",pin=true,commit=string.rep("a",40)}
manager.status=function() return {packages={package},operation={state="idle"}} end
for _, action in ipairs({"install","update","restore"}) do
 manager[action]=function(names) ran[#ran+1]=action..":"..(names and table.concat(names,",") or "all") end
end
manager.retry=function() error("no pending package startup or actions") end
manager.cancel=function() wraith.notify("cancel requested") end
manager.load=function(name) assert(name=="example"); package.loaded=true; package.loaded_commit=string.rep("b",40) end
manager.unload=function(name) assert(name=="example"); package.loaded=false end
local view=require("wraith.manager.view").new(manager,{keys={refresh="R"}})
wraith.commands.create("packages",view.open)
wraith.commands.create("refresh-packages",view.refresh)
wraith.commands.create("close-packages",view.close)
wraith.commands.create("ran",function() wraith.notify(table.concat(ran," ")) end)
`

// TestManagerViewActsAtOnceFromItsRows runs each action from the one window, with no plan and no dialog between.
func TestManagerViewActsAtOnceFromItsRows(t *testing.T) {
	a := managerViewApp(t, managerViewFixture)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, a.runCommand("packages"))
	reader := a.inputReader()
	if reader == nil || !strings.Contains(reader.Buffer.String(), "○ example  installed · pinned · aaaaaaaa") {
		t.Fatalf("package window missing: %s", a.notice)
	}
	applyPluginEvents(t, a, a.key(key("i")))
	if !strings.Contains(a.notice, "put the cursor on a package") {
		t.Fatalf("an action above the rows was not refused: %s", a.notice)
	}
	a.key(key("G"))
	before := a.plugins.Surfaces().Index()
	for _, press := range []string{"i", "u", "s", "S"} {
		applyPluginEvents(t, a, a.key(key(press)))
		if index := a.plugins.Surfaces().Index(); a.pluginDialog != nil || a.popup != nil || len(index.Windows) != 1 || len(index.Buffers) != len(before.Buffers) {
			t.Fatalf("%s opened something besides the package window: %+v", press, index.Windows)
		}
	}
	applyPluginEvents(t, a, a.key(key("t")))
	if !strings.Contains(a.notice, "shroud: ") || !strings.Contains(a.notice, "no pending package startup or actions") {
		t.Fatalf("a refused action was not reported: %s", a.notice)
	}
	applyPluginEvents(t, a, a.runCommand("ran"))
	if a.notice != "install:example update:example restore:example update:all" {
		t.Fatalf("the keys did not run their actions once each: %s", a.notice)
	}
}

func TestManagerViewRefreshKeepsFocusAndReopensClosedWindow(t *testing.T) {
	a := managerViewApp(t, managerViewFixture)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, a.runCommand("packages"))
	a.key(key("G"))
	applyPluginEvents(t, a, a.key(key("l")))
	if reader := a.inputReader(); reader == nil || !strings.Contains(reader.Buffer.String(), "● example  loaded") {
		t.Fatalf("load status missing: %s", a.notice)
	}
	applyPluginEvents(t, a, a.runCommand("close-packages"))
	focus := a.focus
	applyPluginEvents(t, a, a.runCommand("refresh-packages"))
	if a.focus != focus {
		t.Fatal("background refresh stole focus")
	}
	applyPluginEvents(t, a, a.runCommand("packages"))
	if reader := a.inputReader(); reader == nil || !strings.Contains(reader.Buffer.String(), "● example  loaded") {
		t.Fatalf("closed view did not reopen: %s", a.notice)
	}
}

// TestManagerDetailsUnfoldInPlace shows a package's details below its row and folds them again, in the same buffer.
func TestManagerDetailsUnfoldInPlace(t *testing.T) {
	a := managerViewApp(t, managerViewFixture)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, a.runCommand("packages"))
	a.key(key("G"))
	before := a.plugins.Surfaces().Index()
	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	text := a.inputReader().Buffer.String()
	if !strings.Contains(text, "    source: https://example.com/plugin") || !strings.Contains(text, "    installed commit: "+strings.Repeat("a", 40)) {
		t.Fatalf("details did not unfold below the row: %s", text)
	}
	after := a.plugins.Surfaces().Index()
	if len(after.Buffers) != len(before.Buffers) || len(after.Windows) != 1 || after.Windows[0].BufferID != before.Windows[0].BufferID {
		t.Fatalf("details opened another pane: before=%+v after=%+v", before, after)
	}
	a.key(key("G"))
	applyPluginEvents(t, a, a.key(key("u")))
	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	if text = a.inputReader().Buffer.String(); strings.Contains(text, "source:") {
		t.Fatalf("details did not fold from one of their own lines: %s", text)
	}
	applyPluginEvents(t, a, a.runCommand("ran"))
	if a.notice != "update:example" {
		t.Fatalf("a detail line did not stand for its package: %s", a.notice)
	}
}

// TestManagerViewClosesAWindowThatChangedMeanwhile and opens one new window the next time.
func TestManagerViewClosesAWindowThatChangedMeanwhile(t *testing.T) {
	a := managerViewApp(t, managerViewFixture)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, a.runCommand("packages"))
	id := a.plugins.Surfaces().Index().Windows[0].ID
	pending := a.runCommand("close-packages")().(pluginResultMsg)
	window, err := a.plugins.Surfaces().Window(id)
	if err != nil {
		t.Fatal(err)
	}
	window.Title = "newer title"
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: id, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
		t.Fatal(err)
	}
	a.Update(pending)
	if left := a.plugins.Surfaces().Index().Windows; len(left) != 0 || strings.Contains(a.notice, "revision") {
		t.Fatalf("the window stayed open: %+v, %s", left, a.notice)
	}
	applyPluginEvents(t, a, a.runCommand("packages"))
	windows := a.plugins.Surfaces().Index().Windows
	if len(windows) != 1 || windows[0].ID == id {
		t.Fatalf("the page did not open again as one new window: %+v", windows)
	}
}

// TestManagerViewDistinguishesRetainedPinsFromInstalledCode checks excluded rows and their details.
func TestManagerViewDistinguishesRetainedPinsFromInstalledCode(t *testing.T) {
	a := managerViewApp(t, `local view=require("wraith.manager.view").new({status=function()
 return {packages={{name="disabled",state="excluded",exclusion="disabled",loaded=false,managed=false,
 retained_commit=string.rep("a",40)}}}
end})
wraith.commands.create("packages",view.open)`)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, a.runCommand("packages"))
	reader := a.inputReader()
	if reader == nil {
		t.Fatalf("package view missing: %s", a.notice)
	}
	text := reader.Buffer.String()
	if !strings.Contains(text, "○ disabled  excluded · disabled · retained pin aaaaaaaa") || strings.Contains(text, "installed") || strings.HasSuffix(strings.TrimSpace(text), "·") {
		t.Fatalf("excluded row claims installation or has an empty source: %s", text)
	}

	a.key(key("G"))
	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	reader = a.inputReader()
	if reader == nil {
		t.Fatalf("package details missing: %s", a.notice)
	}
	text = reader.Buffer.String()
	if !strings.Contains(text, "excluded: disabled") || !strings.Contains(text, "retained pin: "+strings.Repeat("a", 40)) || strings.Contains(text, "installed commit") || strings.Contains(text, "source:") {
		t.Fatalf("excluded details claim unverified source state: %s", text)
	}
}

// TestShippedShroudOpensFromAPartOfItsName opens the page of packages with the first letters of its command and enter.
func TestShippedShroudOpensFromAPartOfItsName(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, shipped(t, a, ""))
	a.commandMode, a.command, a.completionQuery = true, "shr", "shr"
	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	if reader := a.inputReader(); reader == nil || !strings.Contains(reader.Buffer.String(), "S sync") || a.commandMode || strings.Contains(a.notice, "conversation window") {
		t.Fatalf("shroud did not open from a part of its name, or is called a conversation: %q %q\n%s", a.command, a.notice, ansi.Strip(a.View()))
	}
}
