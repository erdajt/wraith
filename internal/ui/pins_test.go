package ui

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestFilteredPinRemovalUsesOriginalIndex(t *testing.T) {
	a := fixture(t)
	a.Session.Pins = []string{"first", "needle", "last"}
	a.memoryCommand("pins", "")
	a.key(key("/"))
	a.key(key("needle"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	a.key(key("d"))

	if len(a.Session.Pins) != 2 || a.Session.Pins[1] != "last" {
		t.Fatal("wrong pin removed")
	}

	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || len(saved.Pins) != 2 {
		t.Fatal("pin removal not saved")
	}
}

func TestSavedPinEditPreservesOtherPins(t *testing.T) {
	a := fixture(t)
	a.Session.Pins = []string{"first", "old"}
	f, err := editor.Prepare(a.Paths.Cache, ".md", "old")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.Path, []byte("exact revised fact\n"), 0600); err != nil {
		t.Fatal(err)
	}

	saves(t, a, editedMsg{Kind: "pin", Index: 1, File: f})

	if a.Session.Pins[0] != "first" || a.Session.Pins[1] != "exact revised fact" || a.popup.Kind != "pins" {
		t.Fatal("pin edit failed")
	}
}

// TestAKeyPinsTheSelection of the conversation, the mouse or the draft, with private values left as references.
func TestAKeyPinsTheSelection(t *testing.T) {
	message := []session.Message{{Role: "assistant", Content: "alpha beta\n```sh\nping wraith::TARGET\n```"}}
	row := func(a *App, text string) int {
		return slices.IndexFunc(a.transcript(a.chatWidth()), func(line rendered) bool {
			return strings.Contains(ansi.Strip(line.Text), text)
		})
	}
	for name, test := range map[string]struct {
		selects func(a *App)
		pin     string
	}{
		"words": {func(a *App) { a.chatCursor, a.chatColumn = row(a, "alpha"), 0; a.key(key("v4l")) }, "alpha"},
		"block": {func(a *App) { a.chatCursor, a.chatColumn = row(a, "ping"), 4; a.key(key("vl")) }, "ping wraith::TARGET"},
		"mouse": {func(a *App) {
			a.Config.Appearance.MouseAutoCopy = false
			a.Update(mouseDrag(t, a, nativeRowPointer(t, a, "body", 0), 4))
		}, "lpha"},
		"draft": {func(a *App) {
			a.focus = "prompt"
			a.Prompt.Set("one\ntwo\nthree")
			a.key(tea.KeyMsg{Type: tea.KeyEsc})
			a.key(key("kVk"))
		}, "one\ntwo"},
		"columns of the draft": {func(a *App) {
			a.focus = "prompt"
			a.Prompt.Set("one\ntwo\nthree")
			a.key(tea.KeyMsg{Type: tea.KeyEsc})
			a.key(key("0"))
			a.key(tea.KeyMsg{Type: tea.KeyCtrlV})
			a.key(key("kkl"))
		}, "on\ntw\nth"},
		"nothing": {func(a *App) { a.chatCursor = row(a, "alpha") }, ""},
		"too much": {func(a *App) {
			a.focus = "prompt"
			a.Prompt.Set(strings.Repeat("x", 64<<10+1))
			a.key(tea.KeyMsg{Type: tea.KeyEsc})
			a.key(key("V"))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 90, 30, "chat"
			private(a, "TARGET=lab.example")
			a.popup = nil
			for _, mode := range []string{"chat.normal", "chat.visual", "prompt.visual"} {
				a.Config.Keymaps = append(a.Config.Keymaps, keymap.Binding{Mode: mode, Keys: "<F1>", Action: "selection.pin"})
			}
			var err error
			if a.keymaps, err = a.buildKeymaps(a.Config); err != nil {
				t.Fatal(err)
			}
			a.Session.Messages = message

			test.selects(a)
			register := string(a.Prompt.Register)
			a.Update(tea.KeyMsg{Type: tea.KeyF1})
			if test.pin == "" {
				if len(a.Session.Pins) != 0 || a.notice != "nothing selected" && a.notice != "pin exceeds 64 kib" {
					t.Fatalf("pinned %q: %s", a.Session.Pins, a.notice)
				}
				return
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.Pins) != 1 || saved.Pins[0] != test.pin {
				t.Fatalf("pinned %q, %v: %s", saved.Pins, err, a.notice)
			}
			if a.visualMode != "" || a.Prompt.Mode != "insert" && a.Prompt.Mode != "normal" || a.mouseSelection != nil {
				t.Fatal("the selection is still there")
			}
			if string(a.Prompt.Register) != register {
				t.Fatal("the selection was copied")
			}
		})
	}
}

// secret is a private value, of which no four letters in a row stand anywhere else in these tests.
const secret = "qzxw jvkp.brgh/ytmd-wlfc"

func leaks(text string) bool {
	for i := range len(secret) - 3 {
		if strings.Contains(text, secret[i:i+4]) {
			return true
		}
	}
	return false
}

// TestNoSelectionPinsAPrivateValue or a part of one, whatever is selected of whatever is on screen.
func TestNoSelectionPinsAPrivateValue(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 70, 40, "chat"
	private(a, `TARGET="`+secret+`"`)
	a.popup = nil
	reference := "wraith::TARGET"
	a.Session.Summary = "the host is " + reference + "\nand it answers"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "I typed " + secret + " myself\nnot here"},
		{Role: "assistant", Thinking: "the host may be " + reference + " or not\nsecond thought", Content: strings.Join([]string{
			"# about " + reference, "go to **" + reference + "** and `" + reference + "` now, then do some more of it, and " + reference + " again",
			"plain words", "- item " + reference, "> quoted " + reference,
			"", "| host " + reference + " | port and the like |", "| --- | --- |", "| one of the hosts | " + reference + " with more words than fit |", "| a plain host | nothing in it |",
			"", "```sh", "ping " + reference, "```", "```text", "log " + reference, "other", "```",
		}, "\n")},
		{Role: "notice", Evidence: &session.Evidence{ID: "0123456789abcdef", Kind: "result", Status: "completed", Command: "ping -c 1 " + reference, Output: "PING " + reference + " (one) with a long row that is wrapped\nanswered"}},
		{Role: "notice", Evidence: &session.Evidence{ID: "1123456789abcdef", Kind: "finished", Status: "completed", Command: "run before it was private, with words up to the limit " + secret, Output: "x"}},
	}
	a.queued = []string{"first " + secret + "\nsecond"}
	a.showThinking = true
	a.thinkingExpanded = map[string]bool{}
	for i := range a.Session.Messages {
		a.thinkingExpanded[a.thinkingKey(i)], a.thinkingExpanded["row:"+a.thinkingKey(i)] = true, true
	}

	a.busy, a.partial.Role = true, "assistant"
	draftsCommands(a).startDrafts(nil)
	a.takeDrafts(streamMsg{Serial: a.streamSerial, Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"drafted ` + secret + `\nmore of it"`}}}})
	a.refreshDrafts(a.drafts)

	for _, width := range []int{70, 30} {
		a.width = width
		rows := a.transcript(a.chatWidth())
		drawn := ""
		for _, row := range rows {
			drawn += ansi.Strip(row.Text) + "\n"
		}
		for _, part := range []string{secret[:8], "compacted", "thought", "item", "PING", "drafted", "second"} {
			if !strings.Contains(drawn, part) {
				t.Fatalf("%q is not on screen:\n%s", part, drawn)
			}
		}
		snapshot, err := captureMouseRows(rows, a.chatWidth())
		if err != nil {
			t.Fatal(err)
		}

		for row := range rows {
			for left := 0; left < width; left += 7 {
				for right := left; right < width; right += 9 {
					for _, last := range []int{row, min(row+1, len(rows)-1)} {
						pin := a.newSelectionPin()
						a.visualMode, a.visualRow, a.visualColumn, a.chatCursor, a.chatColumn = "visual", row, left, last, right
						if text := a.Variables.Redact(a.selectedText(pin)); leaks(text) {
							t.Fatalf("width %d, %d:%d to %d:%d pins %q", width, row, left, last, right, text)
						}
						pin = a.newSelectionPin()
						text, _ := snapshot.selectLines(mousePoint{row, left}, mousePoint{last, right}, pin.line)
						if text = a.Variables.Redact(text); leaks(text) {
							t.Fatalf("width %d, the mouse from %d:%d to %d:%d pins %q", width, row, left, last, right, text)
						}
					}
				}
			}
		}
	}

	a.focus = "prompt"
	a.Prompt.Set("to " + secret + "\nand " + reference + " too")
	for left := range a.Prompt.Text {
		for right := left + 1; right <= len(a.Prompt.Text); right++ {
			if text := a.Variables.Redact(a.newSelectionPin().draft([][2]int{{left, right}})); leaks(text) {
				t.Fatalf("the draft from %d to %d pins %q", left, right, text)
			}
		}
	}
}

// TestALineWithAPrivateValueIsPinnedAsItWasWritten and every other text as it was selected.
func TestALineWithAPrivateValueIsPinnedAsItWasWritten(t *testing.T) {
	const line = "go to **wraith::TARGET** and further on, where the words need more than one row of the screen"
	for name, test := range map[string]struct {
		from, to string // where the selection starts and what it ends on
		mouse    bool
		content  string
		hide     string
		pin      string
	}{
		"keyboard":         {from: "go to", to: "and", content: line, pin: line},
		"a cut":            {from: "jvkp", to: "brgh", content: line, pin: line},
		"mouse":            {from: "go to", to: "and", mouse: true, content: line, pin: line},
		"mouse cut":        {from: "zxw", to: "jvk", mouse: true, content: line, pin: line},
		"shell block":      {from: "zxw", to: "jvk", mouse: true, content: "```sh\nping wraith::TARGET\nls\n```", pin: "ping wraith::TARGET"},
		"beside it":        {from: "other", to: "words", content: line + "\nsome other words here", pin: "other words"},
		"beside, by mouse": {from: "other", to: "words", mouse: true, content: line + "\nsome other words here", pin: "other words"},
		"a whole block":    {from: "first", to: "first", content: "```sh\nfirst half\r\nand second\n```", hide: "half\r\nand", pin: "first wraith::KEY second"},
		"over lines":       {from: "first", to: "half", content: "a first half\nand second half", hide: "first half\nand second"},
		"a line and more":  {from: "first", to: "half", mouse: true, content: "a first half\nand second half", hide: "first half\n"},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 60, 30, "chat"
			a.Config.Appearance.MouseAutoCopy = false
			private(a, `TARGET="`+secret+`"`)
			if test.hide != "" {
				if err := a.hidden.Add([]variables.Entry{{Name: "KEY", Value: test.hide}}); err != nil {
					t.Fatal(err)
				}
			}
			a.popup = nil
			for _, mode := range []string{"chat.normal", "chat.visual"} {
				a.Config.Keymaps = append(a.Config.Keymaps, keymap.Binding{Mode: mode, Keys: "<F1>", Action: "selection.pin"})
			}
			var err error
			if a.keymaps, err = a.buildKeymaps(a.Config); err != nil {
				t.Fatal(err)
			}
			a.Session.Messages = []session.Message{{Role: "assistant", Content: test.content}}

			pointer := nativeRowPointer(t, a, "body", 0)
			first := slices.IndexFunc(a.rows, func(row rendered) bool { return row.Section == "body" })
			row := slices.IndexFunc(a.rows, func(row rendered) bool {
				return strings.Contains(ansi.Strip(row.Text), test.from)
			})
			text := ansi.Strip(a.rows[row].Text)
			left, right := strings.Index(text, test.from), strings.Index(text, test.to)+len(test.to)-1
			if strings.HasPrefix(text, "│") {
				left, right = left-2, right-2
			}
			if test.mouse {
				pointer.X, pointer.Y = pointer.X-1+left, pointer.Y+row-first
				a.Update(mouseDrag(t, a, pointer, right-left))
			} else {
				a.chatCursor, a.chatColumn = row, left
				a.key(key("v" + strconv.Itoa(right-left) + "l"))
			}
			a.Update(tea.KeyMsg{Type: tea.KeyF1})
			if test.pin == "" {
				if len(a.Session.Pins) != 0 || !strings.Contains(a.notice, "nothing pinned") {
					t.Fatalf("pinned %q: %s", a.Session.Pins, a.notice)
				}
				return
			}
			if len(a.Session.Pins) != 1 || a.Session.Pins[0] != test.pin {
				t.Fatalf("pinned %q: %s", a.Session.Pins, a.notice)
			}
		})
	}
}
