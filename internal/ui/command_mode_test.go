package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/vim"
)

// TestColonAndSlashAreOneCommandMode in the prompt, the conversation, a page and a page over the whole screen: the mode
// is COMMAND, what is typed stands in the command row or in the frame that covers it, and the same keys edit and leave.
func TestColonAndSlashAreOneCommandMode(t *testing.T) {
	for _, place := range []string{"prompt", "conversation", "page", "whole screen"} {
		for _, lead := range []string{":", "/"} {
			t.Run(place+" "+lead, func(t *testing.T) {
				a := pluginFixture(t, "")
				a.width, a.height, a.Config.Tips = 100, 30, false
				a.Session.Messages = []session.Message{{Role: "user", Content: "find the needle here"}}
				a.Prompt.Mode = "normal"
				switch place {
				case "conversation":
					a.focus = "chat"
				case "page", "whole screen":
					surfaceWindowFixture(t, a, surfaceFixture(t, a, false).ID, true)
					if place == "whole screen" {
						view := a.focusedSurfaceView()
						window := view.window
						window.Kind, window.Area, window.Position, window.Width, window.Height = "float", "screen", "", 60, 29
						if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: "config", Lease: a.plugins.Surfaces().OwnerLease("config"), Expected: window.Revision, Window: &window}); err != nil {
							t.Fatal(err)
						}
					}
				}
				mode := a.modeName()
				typed := func(want string) {
					t.Helper()
					text, typing := a.typing()
					if !typing || text != want || a.modeName() != "COMMAND" || a.statusSnapshot()["mode"] != "COMMAND" {
						t.Fatalf("typed %q (%t) in mode %s, want %q", text, typing, a.modeName(), want)
					}
					if view := ansi.Strip(a.View()); !strings.Contains(view, " "+want+"▏") {
						t.Fatalf("%q is not on screen:\n%s", want, view)
					}
				}

				presses(a, lead, "o", "n", "e")
				a.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
				presses(a, "t", "w", "o")
				typed(lead + "one two")
				a.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
				typed(lead + "one ")
				a.command = strings.Repeat("界", 60) + "end"
				if a.commandMode || a.searchMode {
					if view := ansi.Strip(a.View()); !strings.Contains(view, "界end▏") {
						t.Fatalf("the end of a long line is not on screen:\n%s", view)
					}
				}
				a.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
				typed(lead)
				if place == "whole screen" {
					a.focus = "prompt"
					if _, typing := a.typing(); typing && !strings.Contains(ansi.Strip(a.View()), "│ "+lead+"▏") {
						t.Fatalf("a page without the focus hides what is typed:\n%s", ansi.Strip(a.View()))
					}
					a.focus = "chat"
				}
				a.Update(tea.KeyMsg{Type: tea.KeyBackspace})
				if _, typing := a.typing(); typing || a.modeName() != mode {
					t.Fatalf("backspace on nothing stayed in mode %s", a.modeName())
				}
				presses(a, lead, "x", "esc")
				if _, typing := a.typing(); typing || a.modeName() != mode {
					t.Fatalf("escape stayed in mode %s", a.modeName())
				}
			})
		}
	}
}

// TestAPreviewNamesCommandModeInItsLastRow for a command and for a search.
func TestAPreviewNamesCommandModeInItsLastRow(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 20
	a.showPreview("question-preview", "the command", "printf preview")
	for _, lead := range []string{":", "/"} {
		presses(a, lead, "p", "r")
		if view := ansi.Strip(a.View()); !strings.Contains(view, "COMMAND · "+lead+"pr▏") {
			t.Fatalf("%spr is not named:\n%s", lead, view)
		}
		if a.modeName() != "COMMAND" {
			t.Fatalf("the workspace says %s over a preview in command mode", a.modeName())
		}
		if presses(a, "esc"); !strings.Contains(ansi.Strip(a.View()), "NORMAL") {
			t.Fatal("escape did not return to normal mode")
		}
	}
}

// TestSubstitutionRunsWhereTheFocusIs on the draft, a selection of it and a buffer, says what it did and is undone at
// once. text that cannot be changed stays.
func TestSubstitutionRunsWhereTheFocusIs(t *testing.T) {
	a := pluginFixture(t, "")
	a.focus = "prompt"
	a.Prompt.Set("a b a\na b\na")
	line := func(keys string) {
		presses(a, strings.Split(keys, "")...)
		presses(a, "enter")
	}

	presses(a, "esc")
	line(":%s/a b/x y/")
	if a.Prompt.String() != "x y a\nx y\na" || a.notice != "2 changes on 2 lines" || a.commandMode {
		t.Fatalf("left %q: %s", a.Prompt.String(), a.notice)
	}
	if presses(a, "u"); a.Prompt.String() != "a b a\na b\na" {
		t.Fatalf("undo left %q", a.Prompt.String())
	}
	line("ggVj:s/a/c/g")
	if a.Prompt.String() != "c b c\nc b\na" || a.notice != "3 changes on 2 lines" || a.Prompt.Mode != "normal" {
		t.Fatalf("the selection became %q in %s: %s", a.Prompt.String(), a.Prompt.Mode, a.notice)
	}
	line(":s/z//")
	if a.notice != "not found: z" {
		t.Fatalf("a pattern that is not there said %q", a.notice)
	}

	for _, editable := range []bool{true, false} {
		buffer := surfaceFixture(t, a, editable)
		surfaceWindowFixture(t, a, buffer.ID, true)
		line(":%s/st$/ST/")
		want := "first"
		if editable {
			want = "firST"
		}
		if got := a.surfaceBuffers[buffer.ID].Lines[0]; got != want || !editable && !strings.Contains(a.notice, "cannot be changed") {
			t.Fatalf("a buffer that is editable: %t has %q: %s", editable, got, a.notice)
		}
	}
	if a.Prompt.String() != "c b c\nc b\na" {
		t.Fatalf("the draft changed with a buffer: %q", a.Prompt.String())
	}
}

// TestMacrosAreRecordedAndTypedAgain across the draft, a sent draft and a buffer. q ends the recording and closes the
// window at other times.
func TestMacrosAreRecordedAndTypedAgain(t *testing.T) {
	a := pluginFixture(t, "")
	a.focus = "prompt"
	a.Prompt.Set("a b\nc d\ne f\ng h")
	press := func(keys string) {
		t.Helper()
		for _, k := range strings.Split(keys, " ") {
			presses(a, k)
		}
	}

	press("esc g g Q a")
	if a.modeName() != "NORMAL · recording a" || a.statusSnapshot()["mode"] != a.modeName() {
		t.Fatalf("recording is %q", a.modeName())
	}
	press("A ; esc : s / ; / ! / enter j 0")
	if press("q"); a.modeName() != "NORMAL " {
		t.Fatalf("q left %q", a.modeName())
	}
	if press("9 @ a"); a.Prompt.String() != "a b!\nc d!\ne f!\ng h!" {
		t.Fatalf("the macro left %q", a.Prompt.String())
	}
	if press("u"); a.Prompt.String() != "a b!\nc d\ne f\ng h" {
		t.Fatalf("one undo left %q", a.Prompt.String())
	}

	a.Prompt = vim.New()
	buffer := surfaceFixture(t, a, true)
	window := surfaceWindowFixture(t, a, buffer.ID, true)
	press("@ @ 2 @ @")
	if got := strings.Join(a.surfaceBuffers[buffer.ID].Lines, " "); got != "first! 界needle! last!" {
		t.Fatalf("in a buffer the macro left %q", got)
	}
	if press("Q b q"); a.windows[window] == nil {
		t.Fatal("ending the recording closed the window")
	}
	if press("q"); a.windows[window] != nil {
		t.Fatal("q no longer closes the window")
	}
}

// TestQCanRecordAsInNvim when a mapping makes it Q, and beginning to record copies nothing again.
func TestQCanRecordAsInNvim(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("prompt.normal", "q", { keys = "Q" })`)
	a.focus = "prompt"
	a.Prompt.Set("one\ntwo\nthree")
	presses(a, "esc", "g", "g", "y", "y")
	a.notice = ""
	presses(a, "q", "q", "x")
	if a.notice != "" || a.macros.Recording() != "q" {
		t.Fatalf("recording %q: %s", a.macros.Recording(), a.notice)
	}
	if presses(a, "j", "q", "@", "q"); a.Prompt.String() != "ne\nwo\nthree" || a.macros.Recording() != "" {
		t.Fatalf("the macro left %q", a.Prompt.String())
	}
}

// TestAPackageIsToldEachPartOfABlock and nothing beside it, also where it reads the start and the end only.
func TestAPackageIsToldEachPartOfABlock(t *testing.T) {
	a := pluginFixture(t, `
		local function tell(ctx)
			local parts = {}
			for i, part in ipairs(ctx.input.selections) do
				parts[i] = part[1] .. "-" .. part[2]
			end
			wraith.notify(("%s of %d-%d"):format(table.concat(parts, " "), ctx.input.selection_start, ctx.input.selection_end))
		end
		wraith.keymap.set("prompt.normal", "<F2>", tell)
		wraith.keymap.set("prompt.visual", "<F2>", tell)`)
	a.focus = "prompt"
	a.Prompt.Set("one\n\u754cwo\n\nfour")
	for _, tt := range []struct{ keys, want string }{
		{"g g", " of -1--1"},
		{"v l", "0-2 of 0-2"},
		{"esc 0 l ctrl+v l j j j", "1-3 5-7 8-8 10-12 of 1-3"},
		{"esc V", "9-13 of 9-13"},
	} {
		presses(a, strings.Split("esc "+tt.keys, " ")...)
		applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyF2}))
		if a.notice != tt.want {
			t.Fatalf("%s: %q, not %q", tt.keys, a.notice, tt.want)
		}
	}
}

// TestAMacroForgetsAPrivateCommand that was typed while it was recorded, or before its recording ended.
func TestAMacroForgetsAPrivateCommand(t *testing.T) {
	for _, keys := range []string{
		"esc Q a i LINE enter esc q @ a",
		"esc Q a i LINE esc q A enter esc @ a",
	} {
		a := fixture(t)
		a.focus = "prompt"
		press := func(keys string) {
			for _, k := range strings.Split(keys, " ") {
				if k == "LINE" {
					k = "/set providers.openai.api_key hunter2"
				}
				presses(a, k)
			}
		}
		press("esc Q b i x esc q d d")
		a.Prompt = vim.New()
		press(keys)
		if a.Config.Providers["openai"].APIKey != "hunter2" || a.Prompt.String() != "" || a.macros.Recording() != "" {
			t.Fatalf("%s left %q while recording %q: %s", keys, a.Prompt.String(), a.macros.Recording(), a.notice)
		}
		if press("@ b"); a.Prompt.String() != "x" {
			t.Fatalf("%s: another macro left %q", keys, a.Prompt.String())
		}
	}
}

// TestALongMacroGivesTheKeysBack after a second, says so, and is taken back with one undo.
func TestALongMacroGivesTheKeysBack(t *testing.T) {
	a := fixture(t)
	a.focus = "prompt"
	text := strings.Repeat("a line of a text\n", 6000)
	a.Prompt.Set(text)
	presses(a, strings.Split("esc g g Q a : % s / a / a b / enter q 9 9 9 9 @", " ")...)

	began := time.Now()
	presses(a, "a")
	if took := time.Since(began); took > 4*time.Second || !strings.Contains(a.notice, "stopped before its end") {
		t.Fatalf("after %s: %s", took, a.notice)
	}
	if presses(a, "u", "u"); a.Prompt.String() != text {
		t.Fatal("undo did not take the macro back at once")
	}
}

// TestACommandFromASelectionLeavesItsLinesOut unless it is a substitution, and a count is not kept for the next key.
func TestACommandFromASelectionLeavesItsLinesOut(t *testing.T) {
	a := fixture(t)
	a.focus = "prompt"
	a.Prompt.Set("abcdef\nabcdef")
	presses(a, strings.Split("esc g g V : s e t t i n g s", " ")...)
	if choices, _, visible := a.completions(); !visible || len(choices) == 0 {
		t.Fatal("no command is suggested in a selection")
	}
	if presses(a, "enter"); a.popup == nil || a.commandMode {
		t.Fatalf("the settings did not open: %s", a.notice)
	}

	a.popup = nil
	presses(a, strings.Split("esc 3 : s / a / x / enter x Q a 3 q x", " ")...)
	if a.Prompt.String() != "cdef\nabcdef" || a.macros.Recording() != "" {
		t.Fatalf("the count was kept: %q", a.Prompt.String())
	}
}
