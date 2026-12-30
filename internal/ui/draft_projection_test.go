package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func TestDraftProjectionSelectsReceivedFields(t *testing.T) {
	d := &draftStream{recipes: map[string]plugin.ToolPreview{"revise": {Subject: "/path", Text: "/new", Before: "/old"}}}
	for _, tc := range []struct {
		name, raw, body, before, field string
		limited                        bool
	}{
		{"partial unicode", `{"path":"main.py","old":"before","new":"α\nβ`, "α\nβ", "before", "/new", false},
		{"empty pair", `{"old":"","new":""}`, "", "", "/new", false},
		{"missing before", `{"new":""}`, `{"new":""}`, "", "arguments", false},
		{"missing after", `{"old":"before"}`, `{"old":"before"}`, "", "arguments", false},
		{"nonstring", `{"old":3,"new":"after"}`, `{"old":3,"new":"after"}`, "", "arguments", false},
		{"malformed", `{"old":"before","new":"after",]`, `{"old":"before","new":"after",]`, "", "arguments", false},
		{"limited", `{"old":"before","new":"after"}`, `{"old":"before","new":"after"}`, "", "arguments", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := d.project(draftSource{name: "revise", arguments: tc.raw, limited: tc.limited}, nil).projection
			beforeField, subject := "", ""
			if tc.field == "/new" {
				beforeField = "/old"
			}
			if tc.name == "partial unicode" {
				subject = "main.py"
			}
			if got.body != tc.body || got.before != tc.before || got.field != tc.field || got.beforeField != beforeField || got.subject != subject {
				t.Fatalf("projection lost field identity: %+v", got)
			}
		})
	}
	old := d.project(draftSource{name: "revise", arguments: `{"old":"x","new":"y"}`}, nil)
	got := d.project(draftSource{name: "unknown", arguments: old.arguments}, []draftSource{old})
	if got.projection.field != "arguments" || got.projection.beforeField != "" || got.projection.body != old.arguments || old.projection.body != "y" {
		t.Fatal("fallback retained decoded identity or altered the previous snapshot")
	}
}

func TestDraftProjectionCommandSubject(t *testing.T) {
	d := &draftStream{recipes: map[string]plugin.ToolPreview{"request_command": {Subject: "/title", Text: "/command"}}}
	for _, title := range []string{"step", ""} {
		raw := `{"title":"` + title + `","reason":"reason","command":"printf\twraith::TARGET"}`
		got := d.project(draftSource{name: "request_command", arguments: raw}, nil).projection
		if got.subject != title || got.body != "printf\twraith::TARGET" || got.field != "/command" || got.beforeField != "" {
			t.Fatalf("command projection changed received values: %+v", got)
		}
	}
}

func TestDraftProjectionBoundsArguments(t *testing.T) {
	d := &draftStream{}
	raw := strings.Repeat("x", modeltool.MaxArguments-1) + "界tail"
	got := d.project(draftSource{name: "write", arguments: raw}, nil)
	if !got.limited || got.projection.field != "arguments" || got.projection.body != strings.Repeat("x", modeltool.MaxArguments-1) {
		t.Fatal("oversized arguments split a rune or became structured")
	}
	bad := strings.Repeat("x", modeltool.MaxArguments-1) + "\xfftail"
	got = d.project(draftSource{arguments: bad}, nil)
	if got.projection.body != bad[:modeltool.MaxArguments] {
		t.Fatal("clipping rewrote malformed received bytes")
	}
	unfinished := strings.Repeat("x", modeltool.MaxArguments-1) + "\xf0\x9f"
	got = d.project(draftSource{arguments: unfinished}, nil)
	if got.projection.body != strings.Repeat("x", modeltool.MaxArguments-1) {
		t.Fatal("clipping retained an unfinished rune")
	}
}

func TestDraftProjectionRetainsSourceWhenTheAnswerEnds(t *testing.T) {
	a := fixture(t)
	draftsCommands(a).startDrafts(nil)
	arguments := `{"command":"printf ready","reason":"inspect"}`
	a.receive(streamMsg{Chunk: ollama.Response{Message: session.Message{Role: "assistant", Content: "before\n\n"}, Drafts: []ollama.CallDelta{{Name: "request_command", Arguments: arguments}}}})
	a.refreshDrafts(a.drafts)
	old := a.drafts.sources[0]
	a.receive(streamMsg{Final: true, Chunk: said("before\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + arguments + "}\n```")})
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if a.drafts.text != "before\n\n" || a.drafts.sources[0] != old || last.Content != "before" || last.Call == nil || string(last.Call.Arguments) != arguments {
		t.Fatalf("the end of the answer retargeted the received source or changed what is saved: %+v", last)
	}
}
