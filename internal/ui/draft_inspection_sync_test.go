package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestDraftInspectionWaitsForInput(t *testing.T) {
	for _, input := range []string{"v", "/", "g", "f", "y", "2", "2y", ":", "z"} {
		t.Run(input, func(t *testing.T) {
			a := pluginFixture(t, `wraith.keymap.set("output.normal", "zz", { keys = "gg" })`)
			a.busy = true
			draftsCommands(a).startDrafts(nil)
			a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"first`}}}})
			a.Update(draftRefresh{a.drafts})
			a.inspectDraft(draftRef{attempt: a.drafts.attempt})
			m, r := a.inspection, a.inputReader()
			for _, ch := range input {
				a.Update(key(string(ch)))
			}
			a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: `\nnext`}}}})
			a.Update(draftRefresh{a.drafts})
			if r.Buffer.String() != "first" || !m.Preview.pending {
				t.Fatal("unfinished input did not retain its source snapshot")
			}
			a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: ` revision`}}}})
			a.Update(draftRefresh{a.drafts})
			if r.Buffer.String() != "first" || m.Preview.latest.body != "first\nnext revision" || !strings.Contains(strings.Join(a.previewFrame(m), "\n"), "updates waiting") {
				t.Fatal("held input lost the latest revision or its visible waiting hint")
			}
			a.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if a.inspection != m || r.Buffer.String() != "first\nnext revision" || m.Preview.pending {
				t.Fatal("cancelling input closed the inspector or failed to apply received text")
			}
			a.Update(key("j"))
			a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: `\nlast`}}}})
			a.Update(draftRefresh{a.drafts})
			if r.Buffer.String() != "first\nnext revision\nlast" {
				t.Fatal("reader navigation permanently froze generation")
			}
		})
	}
}

func TestDraftInspectionDefersHiddenReaderRefresh(t *testing.T) {
	a := fixture(t)
	a.busy = true
	draftsCommands(a).startDrafts(nil)
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"first`}}}})
	a.Update(draftRefresh{a.drafts})
	a.inspectDraft(draftRef{attempt: a.drafts.attempt})
	owner, d, r := a.shown, a.drafts, a.inputReader()
	a.show(&conversation{Session: session.New("other"), Client: a.Client})
	a.within(owner, func() tea.Cmd {
		return a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: ` latest`}}}})
	})
	a.Update(draftRefresh{d})
	if r.Buffer.String() != "first" || !owner.inspection.Preview.pending || a.shown.inspection != nil {
		t.Fatal("background refresh touched a dormant reader or the shown conversation")
	}
	a.show(owner)
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if a.inputReader() != r || r.Buffer.String() != "first latest" || owner.inspection.Preview.pending {
		t.Fatal("showing the owner failed to apply its latest received text")
	}
}

func TestDraftInspectionChangesDocumentsAfterInput(t *testing.T) {
	a := pluginFixture(t, `for name, before in pairs({ edit = "/old", edit2 = "/older" }) do
	wraith.tools.register(name, {
		description = "edit text",
		parameters = { type = "object" },
		preview = { text = "/new", before = before },
		run = function() end,
	})
end`)
	a.Client = a.providerClient(a.Config)
	a.busy, a.width, a.height = true, 100, 8
	draftsCommands(a).startDrafts(nil)
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "edit", Arguments: `{"old":"before","older":"other","new":`}}}})
	a.Update(draftRefresh{a.drafts})
	a.inspectDraft(draftRef{attempt: a.drafts.attempt})
	p, raw := a.inspection.Preview, a.inputReader()
	a.Update(key("v"))
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: `"α\nβ`}}}})
	a.Update(draftRefresh{a.drafts})
	if p.draft.field != "arguments" || p.readers[1] != nil {
		t.Fatal("projection transition reinterpreted an active raw selection")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if p.draft.field != "/new" || p.beforeField != "/old" || a.inputReader() == raw || p.active != 1 || p.readers[1].Buffer.String() != "α\nβ" || p.readers[1].Buffer.Pos != 0 {
		t.Fatal("decoded pair did not start with fresh source coordinates")
	}
	a.Update(key("V"))
	a.Update(key("y"))
	if string(a.Prompt.Register) != "α\n" {
		t.Fatalf("paired yank changed Unicode source: %q", a.Prompt.Register)
	}
	pair := p.readers
	a.Update(key("v"))
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "2"}}}})
	a.Update(draftRefresh{a.drafts})
	if p.beforeField != "/old" || p.readers != pair {
		t.Fatal("before-selector transition changed the selected document")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if p.beforeField != "/older" || p.readers == pair || p.readers[0].Buffer.String() != "other" {
		t.Fatal("same body selector concealed a changed before document")
	}
	a.Update(key("j"))
	a.previewFrame(a.inspection)
	position, offset := p.readers[1].Buffer.Pos, p.offset
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: strings.Repeat(`\nline`, 20)}}}})
	a.Update(draftRefresh{a.drafts})
	if p.readers[1].Buffer.Pos != position || p.offset != offset || p.follow {
		t.Fatal("paused follow lost the inspected source position")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	a.Update(tea.KeyMsg{Type: tea.KeyTab})
	a.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	a.previewFrame(a.inspection)
	if !p.follow || p.keepOffset || p.offset == 0 || p.cursorRow() < p.offset || p.cursorRow() >= p.offset+a.height-3 {
		t.Fatal("follow after switching panes failed to reveal the latest source tail")
	}
	a.Update(key("v"))
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: `\nretained`}}}})
	a.endDrafts("rejected", "")
	old := a.drafts
	draftsCommands(a).startDrafts(old)
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"new attempt`}}}})
	a.Update(draftRefresh{a.drafts})
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if p.status != "rejected" || p.draft.attempt != old.attempt || !strings.HasSuffix(p.readers[1].Buffer.String(), "\nretained") {
		t.Fatal("retry replaced the old inspector's pending final source")
	}
	a.closePreview(a.inspection)
	draftsCommands(a).startDrafts(nil)
	a.height = 5
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "edit", Arguments: `{"new":"a\nb\nc","old":"a`}}}})
	a.Update(draftRefresh{a.drafts})
	a.inspectDraft(draftRef{attempt: a.drafts.attempt})
	p = a.inspection.Preview
	a.Update(key("G"))
	a.previewFrame(a.inspection)
	position, relative := p.readers[1].Buffer.Pos, p.cursorRow()-p.offset
	a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: `\nx\nb\nc`}}}})
	a.Update(draftRefresh{a.drafts})
	a.previewFrame(a.inspection)
	if p.active != 1 || p.readers[1].Buffer.Pos != position || p.cursorRow() != 3 || p.cursorRow()-p.offset != relative || p.readers[1].Buffer.Text[position] != 'c' {
		t.Fatal("changed before alignment moved the inspected source within its viewport")
	}
}
