package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestDraftTailBoundsAndSourceCoordinates(t *testing.T) {
	for _, tc := range []struct {
		body, text  string
		line, start int
	}{
		{"", "", 0, 0}, {"one\n", "one\n", 0, 0},
		{strings.Repeat("x", 4096), strings.Repeat("x", 4096), 0, 0},
		{strings.Repeat("x", 4097), strings.Repeat("x", 4096), 0, 1},
		{strings.Repeat("x\n", 19) + "end", strings.Repeat("x\n", 19) + "end", 0, 0},
		{strings.Repeat("x\n", 20) + "end", strings.Repeat("x\n", 19) + "end", 1, 0},
		{strings.Repeat("x\n", 20), strings.Repeat("x\n", 19), 1, 0},
	} {
		got := previewTail(tc.body)
		if got.text != tc.text || got.line != tc.line || got.start != tc.start {
			t.Fatalf("wrong tail: %+v", got)
		}
	}
	for _, body := range []string{"", "one\n", strings.Repeat("line\n", 10000), strings.Repeat("界", 4000), "before\n" + strings.Repeat("é", 4000) + "\nend"} {
		tail := previewTail(body)
		if len(tail.text) > draftPreviewBytes || strings.Count(tail.text, "\n") >= config.MaxPreviewLines || !utf8.ValidString(tail.text) || !strings.HasSuffix(body, tail.text) {
			t.Fatalf("unbounded or damaged tail: %+v", tail)
		}
		lines := strings.Split(body, "\n")
		if strings.Join(lines[tail.line:], "\n")[tail.start:] != tail.text {
			t.Fatal("tail no longer maps to canonical source")
		}
	}
}

func TestDraftRowsPreserveProseBlocksAndRequests(t *testing.T) {
	a := fixture(t)
	a.busy, a.focus = true, "chat"
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "```sh\nprintf earlier\n```", Evidence: &session.Evidence{ID: "1234abcd", Title: "prior job"}}}
	a.partial = session.Message{Role: "assistant", Content: "before 1234abcd\n```sh\nprintf first\n```\nwraith-run {\"command\":\"one\"}\n```python\nprint(2)\n```\nwraith-run {\"command\":\"two wraith::TARGET\"}\n```sh\nprintf third\n```\nafter 1234abcd"}
	a.startDrafts(nil)
	a.drafts.refresh(a.partial.Content)
	blocks := editor.Blocks(a.messageAt(1))
	rows := a.transcript(a.chatWidth())
	var order []string
	for _, row := range rows {
		if row.Message != 1 {
			continue
		}
		if row.Section == "draft-body" {
			source := a.drafts.source(row.Draft)
			order = append(order, source.projection.body)
			if row.Block != -1 {
				t.Fatal("request acquired code block authority")
			}
		} else if row.Block >= 0 && strings.Contains(row.Text, []string{"printf first", "print(2)", "printf third"}[row.Block]) {
			order = append(order, strings.TrimSpace(blocks[row.Block].Text))
		}
	}
	if fmt.Sprint(order) != "[printf first one print(2) two wraith::TARGET printf third]" {
		t.Fatalf("prose block or request order changed: %v", order)
	}
	var visible strings.Builder
	first, second, later := -1, -1, -1
	for i, row := range rows {
		visible.WriteString(ansi.Strip(row.Text) + "\n")
		if row.Section == "draft-body" {
			if first < 0 {
				first = i
			} else {
				second = i
			}
		}
		if row.Message == 1 && row.Block == 2 {
			later = i
		}
	}
	if !strings.Contains(visible.String(), "sh · block 3") || strings.Count(a.messageAt(1), "**prior job**") != 1 {
		t.Fatal("global block numbering or job mention changed")
	}
	a.Config.Clipboard = nil
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "expanded sentinel"}}, nil)
	a.chatCursor, a.visualRow, a.visualMode = second, first, "visual-line"
	a.Update(key("y"))
	copied := string(a.Prompt.Register)
	if copied != "one\nprint(2)\ntwo wraith::TARGET" {
		t.Fatalf("request group copy: %q", copied)
	}
	a.chatCursor = second
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.inputReader() == nil || a.inputReader().Buffer.String() != "two wraith::TARGET" {
		t.Fatal("second same-name row opened another source")
	}
	a.closePreview(a.inspection)
	a.chatCursor = later
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(a.deferred) != 1 || a.editing {
		t.Fatal("prose block did not wait for terminal ownership")
	}
	a.busy = false
	a.settleDeferred()
	if a.editorFile == nil {
		t.Fatalf("prose editor not prepared: %s", a.notice)
	}
	prepared, err := os.ReadFile(a.editorFile.Path)
	if err != nil || string(prepared) != "printf third" {
		t.Fatalf("wrong prose block: %q, %v", prepared, err)
	}
	a.editorFile.Remove()
	a.editorFile, a.editing, a.busy = nil, false, true
	a.partial.Content = ""
	a.startDrafts(nil)
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"α\nβ\nγ\nδ\u001b[31m\u202e"}`}}}})
	a.refreshDrafts(a.drafts)
	for _, count := range []int{0, 3, 20} {
		a.Config.Appearance.PreviewLines = count
		headers, bodies := 0, 0
		for _, row := range a.transcript(14) {
			if row.Draft.attempt == nil {
				continue
			}
			if row.Section == "draft-header" {
				headers++
			} else {
				bodies++
			}
			if ansi.StringWidth(row.Text) > 14 || strings.ContainsAny(ansi.Strip(row.Text), "\x1b\u202e") {
				t.Fatal("preview escaped its terminal bounds")
			}
		}
		if headers != 1 || bodies != min(count, 4) {
			t.Fatalf("empty continuation or line configuration lost: %d/%d", headers, bodies)
		}
	}
}

func TestDraftRowInputAndStaleSelection(t *testing.T) {
	for _, action := range []string{"enter", "mouse", "y", "Y"} {
		for _, change := range []string{"none", "retry", "field", "clip", "interior", "insert"} {
			if change == "insert" && action != "y" && action != "Y" {
				continue
			}
			t.Run(action+"/"+change, func(t *testing.T) {
				a := fixture(t)
				a.Config.Clipboard = nil
				a.Config.Appearance.Mouse = true
				a.busy, a.focus, a.follow = true, "chat", false
				body := "old"
				if change == "clip" {
					body = strings.Repeat("é", 3000)
				}
				a.partial = session.Message{Role: "assistant", Content: "before\nwraith-run {\"command\":\"" + body + "\"}\nafter"}
				if change == "insert" {
					a.partial.Content = "before\n\nafter"
				}
				a.startDrafts(nil)
				a.drafts.refresh(a.partial.Content)
				a.View()
				row, before, after := -1, -1, -1
				for i, line := range a.rows {
					if line.Section == "draft-body" {
						row = i
					}
					if ansi.Strip(line.Text) == "before" {
						before = i
					}
					if ansi.Strip(line.Text) == "after" {
						after = i
					}
				}
				if (row < 0 && change != "insert") || before < 0 || after < 0 {
					t.Fatal("request and prose rows missing")
				}
				a.chatCursor, a.visualRow = row, row
				if action == "y" || action == "Y" {
					a.visualMode = "visual"
					if change != "insert" && !visualBlockRow(a.rows, row-1, row, row) {
						t.Fatal("request header did not highlight with its source")
					}
					if change == "interior" || change == "insert" {
						a.visualRow, a.chatCursor = before, after
					}
				}
				switch change {
				case "retry", "interior":
					a.startDrafts(nil)
					a.drafts.refresh(a.partial.Content)
				case "insert":
					a.partial.Content = "before\nwraith-run {\"command\":\"new\"}\nafter"
					a.drafts.refresh(a.partial.Content)
				case "field":
					a.partial.Content = "before\nwraith-run {}\nafter"
					a.drafts.refresh(a.partial.Content)
				case "clip":
					a.partial.Content = strings.Replace(a.partial.Content, body, body+"more", 1)
					a.drafts.refresh(a.partial.Content)
				}
				a.Prompt.Register = []rune("untouched")
				if action == "mouse" {
					place := a.windowPlaces()[0]
					a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + row - a.offset, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
					if a.inspection != nil {
						t.Fatal("press opened preview before release")
					}
					a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + row - a.offset, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
				} else if action == "enter" {
					a.Update(tea.KeyMsg{Type: tea.KeyEnter})
				} else {
					a.Update(key(action))
				}
				if action == "y" || action == "Y" {
					want := "untouched"
					if change == "none" {
						want = body
					}
					if string(a.Prompt.Register) != want || a.chatMotionPending != "" {
						t.Fatalf("copied replacement or started operator: %q, %q", a.Prompt.Register, a.chatMotionPending)
					}
				} else if (a.inspection != nil) != (change == "none" || change == "clip") {
					t.Fatalf("opened wrong request: %s", a.notice)
				}
				if a.editing || a.popup != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 0 {
					t.Fatal("preview input created executable authority")
				}
			})
		}
	}
}

func TestDraftRowClickKeepsPluginSourceAndWindow(t *testing.T) {
	a := pluginFixture(t, `wraith.tools.register("revise", {
	description = "revise text",
	parameters = { type = "object" },
	preview = { subject = "/path", text = "/new", before = "/old" },
	run = function()
		error("preview must not execute")
	end,
})`)
	a.Client = a.providerClient(a.Config)
	a.Config.Appearance.PreviewLines = 0
	a.Config.Appearance.Mouse = false
	a.busy, a.partial.Role = true, "assistant"
	a.startDrafts(nil)
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "revise", Arguments: `{"path":"` + strings.Repeat("long", 100) + `","old":"before","new":"after"}`}}}})
	a.refreshDrafts(a.drafts)
	a.windowAction("v")
	clicked := a.windowID
	a.focusWindow(1)
	a.View()
	for _, place := range a.windowPlaces() {
		if place.id != clicked {
			continue
		}
		view := a.windows[clicked]
		for row, line := range view.rows {
			if line.Section != "draft-header" {
				continue
			}
			if !strings.Contains(line.Text, "generating") {
				t.Fatal("long subject hid generation status")
			}
			click := tea.MouseMsg{X: place.x + 3, Y: place.y + row - view.offset, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
			a.Update(click)
			if a.inspection != nil || a.windowID == clicked {
				t.Fatal("disabled mouse opened a preview")
			}
			a.Config.Appearance.Mouse = true
			a.Update(click)
			click.Action = tea.MouseActionRelease
			a.Update(click)
			if a.inspection == nil || a.windowID != clicked || a.inspection.Preview.readers[0].Buffer.String() != "before" || a.inspection.Preview.readers[1].Buffer.String() != "after" {
				t.Fatal("click lost plugin recipe or window focus")
			}
			a.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
			a.feedInput(":q")
			a.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if a.inspection != nil || a.windowID != clicked {
				t.Fatal("resized inspection returned to another window")
			}
			return
		}
	}
	t.Fatal("plugin request was not visible in the other split")
}
