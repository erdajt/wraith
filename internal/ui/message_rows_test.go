package ui

import (
	"reflect"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// TestKeptRowsAreWhatWouldBeDrawnNow changes everything the rows of a conversation depend on, one after the other, and
// compares what a window kept with a drawing from nothing. each change has to be seen, or it proves nothing.
func TestKeptRowsAreWhatWouldBeDrawnNow(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 120, 40, "chat"
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "10.0.0.5"}}, nil)
	build := session.Evidence{ID: "3f2a1c9e77aa", Kind: "result", Status: "completed", Title: "build it", Command: "make", Directory: "/srv", Output: "one\ntwo\nthree\n"}
	started := session.Evidence{ID: "deadbeef77aa", Kind: "started", Status: "running", Title: "scan it", Command: "nmap"}
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "build on wraith::HOST"},
		{Role: "assistant", Content: "first\n```sh\nmake\n```\n", Thinking: "a thought", Thought: 3000},
		build.Message(),
		{Role: "assistant", Content: "job 3f2a1c9e ended, deadbeef goes on\n```sh\nmake test\n```\n"},
		started.Message(),
		{Role: "user", Content: "good"},
		{Role: "assistant", Content: "then\n```sh\nls\n```\n"},
		{Role: "user", Content: "more"},
		{Role: "assistant", Content: "a look", Call: &session.Call{ID: "2", Name: contextual.CommandTool, Arguments: []byte(`{"command":"ls","reason":"to look"}`)}},
	}
	messages := func(change func(m []session.Message)) func() {
		return func() {
			a.Session = a.Session.Clone()
			change(a.Session.Messages)
		}
	}

	width := 90
	before := slices.Clone(a.transcript(width))
	for _, step := range []struct {
		name   string
		change func()
	}{
		{"width", func() { width = 60 }},
		{"theme", func() { a.Config.Theme = "rose-pine" }},
		{"tips", func() { a.Config.Tips = !a.Config.Tips }},
		{"key", func() { a.Config.Tips = true; a.Config.Keys["thinking_toggle"] = "f9" }},
		{"identity", func() { a.Session.Parent, a.label = session.ID(), "scout" }},
		{"private value", func() {
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "10.0.0.77"}}, nil)
		}},
		{"unfolded row", func() { a.thinkingExpanded = map[string]bool{"row:" + a.thinkingKey(2): true} }},
		{"directory", func() { a.Config.Terminal.Directory = "/srv" }},
		{"unfolded thinking", func() { a.thinkingExpanded[a.thinkingKey(1)] = true }},
		{"thinking shown", func() { delete(a.thinkingExpanded, a.thinkingKey(1)); a.showThinking = false }},
		{"selected message", func() { a.selected = 1 }},
		{"selected row", func() { a.selected = 2 }},
		{"focus", func() { a.focus = "prompt" }},
		{"text", messages(func(m []session.Message) { m[0].Content = "build again" })},
		{"code block before others", messages(func(m []session.Message) { m[1].Content += "```sh\nmake all\n```\n" })},
		{"mark", messages(func(m []session.Message) { m[6].Interrupted = true })},
		{"name of a job", messages(func(m []session.Message) { m[2].Evidence.Title = "build all" })},
		{"asked call", messages(func(m []session.Message) {
			m[1].Call = &session.Call{ID: "1", Name: contextual.CommandTool, Arguments: []byte(`{"command":"make","reason":"to see"}`)}
		})},
		{"one answer", messages(func(m []session.Message) { m[5].Role = "assistant" })},
		{"answered call", func() { a.Session.Messages = append(a.Session.Messages, build.Message()) }},
		{"ended job", func() {
			ended := started
			ended.Kind, ended.Status = "finished", "completed"
			a.Session.Messages = append(a.Session.Messages, ended.Message())
		}},
		{"answer above gone", func() { a.Session.Messages = slices.Delete(a.Session.Messages, 1, 3) }},
		{"compaction", func() { a.Session.Summary, a.Session.Messages = "what was said", a.Session.Messages[2:] }},
		{"reply", func() {
			a.busy, a.agentStopped, a.partial = true, false, session.Message{Role: "assistant", Content: "so\n```sh\nid\n```"}
		}},
		{"more of it", func() { a.partial.Content += "\nmore" }},
		{"end of it", func() {
			a.busy, a.Session.Messages = false, append(a.Session.Messages, a.partial, session.Message{Role: "user", Content: "thanks"})
		}},
	} {
		step.change()
		cursor := *a.conversationView
		cursor.kept, cursor.rows = nil, nil
		fresh := a.windowTranscript(&cursor, width, a.focus == "chat")
		kept := a.transcript(width)
		if len(kept) != len(fresh) {
			t.Fatalf("%s: %d rows are kept, %d would be drawn", step.name, len(kept), len(fresh))
		}
		for i, row := range kept {
			if !reflect.DeepEqual(row, fresh[i]) {
				t.Fatalf("%s: row %d is kept as\n%+v\nand would be drawn as\n%+v", step.name, i, row, fresh[i])
			}
		}
		if reflect.DeepEqual(kept, before) {
			t.Fatalf("%s changed nothing", step.name)
		}
		before = slices.Clone(kept)
	}

	kept := slices.Clone(a.kept.messages)
	a.Session = a.Session.Clone()
	a.transcript(width)
	for i, message := range a.kept.messages {
		if len(message.rows) > 0 && &message.rows[0] != &kept[i].rows[0] {
			t.Fatalf("saving a conversation drew message %d anew", i)
		}
	}
}
