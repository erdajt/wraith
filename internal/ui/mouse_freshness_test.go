package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func mouseGuardFixture(t *testing.T, a *App) (*mouseSnapshot, *mouseGuard) {
	t.Helper()
	rows := a.transcript(75)
	snapshot, err := captureMouseRows(rows[:min(30, len(rows))], 78)
	if err != nil {
		t.Fatal(err)
	}
	guard := a.captureMouseGuard(snapshot)
	if guard == nil || len(guard.sources) == 0 {
		t.Fatal("source receipt was not admitted")
	}
	return snapshot, guard
}

func TestMouseGuardKeepsSourceMutationsInvalid(t *testing.T) {
	for _, change := range []string{"shown", "output", "page", "reason", "fold", "summary", "queued", "superseded"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 80, 40
			a.Session.Messages = []session.Message{saved(`wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"echo x","reason":"first"}}`),
				session.Evidence{ID: "deadbeef", Kind: "waiting", Command: "echo x", Output: "one", Page: &session.OutputPage{Lines: []session.OutputLine{{Number: 1, Text: "one"}}}}.Message()}
			a.toggleThinking(1)
			a.Session.Summary, a.queued = "summary", []string{"queued"}
			_, guard := mouseGuardFixture(t, a)
			before := a.Session.Clone()
			source := mouseSource{message: 1, section: "activity-detail"}
			if change == "summary" || change == "queued" {
				source = mouseSource{message: -1, section: change}
			}
			if !guard.allows(source) {
				t.Fatal("target source was not admitted before mutation")
			}
			switch change {
			case "shown":
				a.Session.Messages[1].Shown = "changed"
			case "output":
				a.Session.Messages[1].Evidence.Output = "other"
			case "page":
				a.Session.Messages[1].Evidence.Page.Lines[0].Text = "other"
			case "reason":
				a.Session.Messages[0] = saved(`wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"echo x","reason":"other"}}`)
			case "fold":
				a.toggleThinking(1)
			case "summary":
				a.Session.Summary, source = "other", mouseSource{message: -1, section: "summary"}
			case "queued":
				a.queued, source = []string{"other"}, mouseSource{message: -1, section: "queued"}
			case "superseded":
				a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: "deadbeef", Kind: "finished"}.Message())
			}
			guard.update(a)
			a.Session, a.queued = before, []string{"queued"}
			if change == "fold" {
				a.toggleThinking(1)
			}
			guard.update(a)
			if guard.allows(source) {
				t.Fatal("restoring source revived its old copy receipt")
			}
		})
	}
}

func TestMouseGuardAdvancesLivePrefixesAndKeepsOrigin(t *testing.T) {
	for _, change := range []string{"suffix edit", "final", "retry", "native before refresh"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.busy = 80, 40, true
			a.partial = session.Message{Role: "assistant", Content: "first"}
			draftsCommands(a).startDrafts(nil)
			if change == "native before refresh" {
				a.partial.Content = ""
				a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: `{"command":"first`}}}})
				a.refreshDrafts(a.drafts)
			}
			snapshot, guard := mouseGuardFixture(t, a)
			var source mouseSource
			for _, row := range snapshot.rows {
				if len(row.spans) > 0 {
					source = row.source
				}
			}

			if change == "native before refresh" {
				a.takeDrafts(streamMsg{Chunk: ollama.Response{Drafts: []ollama.CallDelta{{Arguments: " more"}}}})
			} else {
				a.partial.Content += " more"
			}
			grown, ok := guard.update(a)
			if !ok || len(grown) != 1 || !guard.allows(source) || !snapshot.sourceMatches(a.transcript(75), grown[0], guard.messages) {
				t.Fatal("stable received append lost original visible source")
			}

			switch change {
			case "suffix edit":
				a.partial.Content = "first lost"
				guard.update(a)
				a.partial.Content = "first more"
			case "final":
				a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: a.partial}})
			case "retry":
				a.receive(streamMsg{Retry: 1, Problem: "test"})
				a.partial.Content = "first more"
			case "native before refresh":
				call := &a.drafts.calls[0]
				call.arguments.Reset()
				call.arguments.WriteString(`{"command":"first lost`)
				guard.update(a)
				call.arguments.Reset()
				call.arguments.WriteString(`{"command":"first more`)
			}
			guard.update(a)
			if guard.allows(source) {
				t.Fatal("mutated suffix or ended origin retained copy authority")
			}
		})
	}
}

func TestMouseGuardNamesIgnoreUnrelatedAndNonwinningEvidence(t *testing.T) {
	for _, change := range []string{"unrelated", "duplicate", "initial duplicate", "message append", "same label", "earlier winner", "new name", "fenced"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.Session.Messages = []session.Message{{Role: "assistant", Content: "job deadbeef"}, {Evidence: &session.Evidence{ID: "deadbeef"}}, {Evidence: &session.Evidence{ID: "deadbeef", Title: "first"}}}
			if change == "new name" {
				a.Session.Messages[2].Evidence.Title = ""
			}
			if change == "fenced" {
				a.Session.Messages[0].Content = "```text\ndeadbeef\n```"
			}
			snapshot, guard := mouseGuardFixture(t, a)
			if change == "initial duplicate" {
				a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: "deadbeef", Title: strings.Repeat("x", mouseCopyBytes+1)}.Message())
				guard = a.captureMouseGuard(snapshot)
			}
			source := mouseSource{message: 0, section: "body"}
			if guard == nil || !guard.allows(source) {
				t.Fatal("named source was not admitted before mutation")
			}
			switch change {
			case "unrelated":
				a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: "01234567", Title: strings.Repeat("x", mouseCopyBytes+1)}.Message())
			case "duplicate":
				a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: "deadbeef", Title: strings.Repeat("x", mouseCopyBytes+1)}.Message())
			case "initial duplicate":
			case "message append":
				a.Session.Messages = append(a.Session.Messages, session.Message{Role: "assistant", Content: "later"})
			case "same label":
				a.Session.Messages[2].Evidence.Title = " first "
			default:
				a.Session.Messages[1].Evidence.Title = "earlier"
			}
			_, ok := guard.update(a)
			want := change != "earlier winner" && change != "new name"
			if !ok || guard.allows(source) != want {
				t.Fatalf("name dependency: valid=%t, want=%t, budget=%t", guard.allows(source), want, ok)
			}
			a.Session.Messages[1].Evidence.Title = ""
			guard.update(a)
			if guard.allows(source) != want {
				t.Fatal("restored label revived invalid source")
			}
		})
	}
}

func TestMouseGuardRefusesOversizedRawSourceBehindShortPaint(t *testing.T) {
	for _, change := range []string{"bytes", "entries", "aggregate"} {
		a := fixture(t)
		a.Session.Messages = []session.Message{{Role: "user", Content: "small visible source"}}
		if change == "aggregate" {
			a.Session.Messages = append(a.Session.Messages, session.Message{Role: "assistant", Content: "second source"})
		}
		snapshot, guard := mouseGuardFixture(t, a)
		before := a.Session.Clone()
		if change == "bytes" {
			a.Session.Messages[0].Content = strings.Repeat("x", mouseCopyBytes+1)
		} else if change == "aggregate" {
			for i := range a.Session.Messages {
				a.Session.Messages[i].Content = strings.Repeat("x", mouseCopyBytes/2)
			}
		} else {
			a.Session.Messages[0].Evidence = &session.Evidence{Page: &session.OutputPage{Lines: make([]session.OutputLine, mouseCopySpans+1)}}
		}
		_, ok := guard.update(a)
		if ok || a.captureMouseGuard(snapshot) != nil {
			t.Fatal("small visible slice admitted an oversized raw dependency")
		}
		a.Session = before
		guard.update(a)
		if guard.allows(mouseSource{message: 0, section: "body"}) {
			t.Fatal("restoring size revived an overflowed receipt")
		}
	}
}

func TestMouseProjectionKeepsOnlyOriginalSourceExtents(t *testing.T) {
	for _, test := range []struct {
		name, before, append string
		stable               bool
	}{
		{"prose", "stable", " tail", true},
		{"blank source", "first\n\nnext", "\nlast", true},
		{"table width", "| a | b |\n| --- | --- |\n| x | y |", "\n| much longer | z |", false},
		{"markdown reinterpretation", "*stable", "*", false},
		{"draft suffix", `wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"` + strings.Repeat("x", draftPreviewBytes), "x", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.busy = 80, 40, true
			a.partial = session.Message{Role: "assistant", Content: test.before}
			draftsCommands(a).startDrafts(nil)
			show(a, a.partial.Content)
			snapshot, guard := mouseGuardFixture(t, a)
			show(a, test.before+test.append)
			grown, ok := guard.update(a)
			if !ok || len(grown) == 0 {
				t.Fatal("received append was not reported for projection validation")
			}
			rows := a.transcript(75)
			stable := true
			draftChanged := false
			for _, source := range grown {
				matches := snapshot.sourceMatches(rows, source, guard.messages)
				stable = matches && stable
				if test.name == "draft suffix" && source.draft.attempt != nil {
					for i, old := range snapshot.rows {
						if old.source.draft == source.draft && len(old.spans) > 0 && i < len(rows) && rows[i].Draft == source.draft && rows[i].Part != old.source.part {
							draftChanged = true
						}
					}
					if matches {
						t.Fatal("clipped draft part shift retained original fragments")
					}
				}
			}
			if test.name == "draft suffix" && !draftChanged {
				t.Fatal("fixture did not move the same draft's clipped part")
			}
			if got := stable; got != test.stable {
				t.Fatalf("original source fragments stable=%t, want=%t", got, test.stable)
			}
			if test.stable && !snapshot.matches(rows, mousePoint{1, 0}, mousePoint{1, 1}) {
				t.Fatal("unchanged selected cells lost canonical identity")
			}
		})
	}
}

func TestMouseGuardBoundsMentionReferencesBeforeRetention(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "small source"}}
	snapshot, _ := mouseGuardFixture(t, a)
	var content strings.Builder
	for i := 0; i < mouseCopySpans; i++ {
		fmt.Fprintf(&content, "%08x ", i)
	}
	a.Session.Messages[0].Content = content.String()
	guard := &mouseGuard{messages: 1, config: a.mouseCopyConfig(), sources: make(map[mouseSource]*mouseDependency), names: make(map[string]mouseName)}
	key := mouseDependencyKey(snapshot.rows[0].source, 1)
	guard.sources[key] = &mouseDependency{}
	if _, ok := guard.update(a); ok {
		t.Fatal("source and mention entries exceeded their shared budget")
	}
	if got := len(guard.sources[key].mentions); got >= mouseCopySpans {
		t.Fatalf("retained %d mention references before enforcing aggregate bound", got)
	}
}

func TestMouseProjectionRejectsEqualPaintWithChangedCopy(t *testing.T) {
	a := fixture(t)
	a.busy = true
	a.partial = session.Message{Role: "assistant", Content: `wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"\tword"}}`}
	draftsCommands(a).startDrafts(nil)
	show(a, a.partial.Content)
	var before, after rendered
	for _, row := range a.transcript(75) {
		if row.Section == "draft-body" {
			before = row
		}
	}
	show(a, `wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"    word"}}`)
	for _, row := range a.transcript(75) {
		if row.Section == "draft-body" {
			after = row
		}
	}
	if before.Draft.attempt == nil || ansi.Strip(before.Text) != ansi.Strip(after.Text) || mouseCopySource(before) != mouseCopySource(after) {
		t.Fatal("fixture must preserve painted text and canonical row identity")
	}
	for _, change := range []string{"raw bytes", "before", "field", "column"} {
		t.Run(change, func(t *testing.T) {
			row := after
			if change != "raw bytes" {
				row = before
				row.Copy = slices.Clone(before.Copy)
				switch change {
				case "before":
					row.Copy[0].Before = "different separator"
				case "field":
					row.Copy[0].Field++
				case "column":
					row.Copy[0].Column++
				}
			}
			snapshot, err := captureMouseRows([]rendered{before}, 75)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.matches([]rendered{row}, mousePoint{}, mousePoint{0, 74}) || snapshot.sourceMatches([]rendered{row}, mouseDependencyKey(mouseCopySource(before), 0), 0) {
				t.Fatal("equal painted text hid a canonical copy change")
			}
		})
	}
}
