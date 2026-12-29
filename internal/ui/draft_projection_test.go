package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/contextual"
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
			got := d.project(draftSource{native: true, name: "revise", arguments: tc.raw, limited: tc.limited}, nil).projection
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
	old := d.project(draftSource{native: true, name: "revise", arguments: `{"old":"x","new":"y"}`}, nil)
	got := d.project(draftSource{native: true, name: "unknown", arguments: old.arguments}, []draftSource{old})
	if got.projection.field != "arguments" || got.projection.beforeField != "" || got.projection.body != old.arguments || old.projection.body != "y" {
		t.Fatal("fallback retained decoded identity or altered the previous snapshot")
	}
}

func TestDraftProjectionCommandSubject(t *testing.T) {
	d := &draftStream{}
	for _, title := range []string{"step", ""} {
		raw := `{"title":"` + title + `","reason":"reason","command":"printf\twraith::TARGET"}`
		got := d.project(draftSource{native: true, command: true, name: "request_command", arguments: raw}, nil).projection
		subject := title
		if subject == "" {
			subject = "reason"
		}
		if got.subject != subject || got.body != "printf\twraith::TARGET" || got.field != "/command" || got.beforeField != "" {
			t.Fatalf("command projection changed received values: %+v", got)
		}
	}
}

func TestDraftProjectionPreservesTextSpansAndNativeParity(t *testing.T) {
	d := &draftStream{recipes: map[string]plugin.ToolPreview{"write_alias": {Text: "/body"}}}
	raw := `{"body":"first"}`
	request := "```wraith-tool\n" + `{"tool":"extension","name":"write_alias","arguments":` + raw + "}\n```\n"
	example := "````text\n" + request + "````\n"
	content := "before\n" + request + "between\n" + request + example
	d.refresh(content)
	old := d.sources
	if len(old) != 2 || old[0].index == old[1].index || content[:old[0].start] != "before\n" || content[old[0].end:old[1].start] != "between\n" || content[old[1].end:] != example {
		t.Fatalf("text request spans changed: %+v", old)
	}
	native := d.project(draftSource{native: true, name: "write_alias", arguments: raw}, nil)
	if old[0].projection != native.projection || old[1].projection.body != "first" {
		t.Fatal("text and native requests project different content")
	}
	open := strings.TrimSuffix(request, "```\n")
	d.refresh(open)
	unfinished := d.sources[0]
	d.refresh(request)
	if d.sources[0].start != unfinished.start || d.sources[0].end <= unfinished.end || d.sources[0].projection != unfinished.projection || old[0].projection.body != "first" {
		t.Fatal("closing fence reused stale spans or changed old snapshot")
	}
}

func TestDraftProjectionBoundsRawFallback(t *testing.T) {
	d := &draftStream{}
	raw := strings.Repeat("x", modeltool.MaxArguments-1) + "界tail"
	d.refresh("```wraith-tool\n" + raw)
	if len(d.sources) != 1 || !d.sources[0].limited || d.sources[0].projection.field != "request" || d.sources[0].projection.body != strings.Repeat("x", modeltool.MaxArguments-1) {
		t.Fatal("oversized raw fallback split a rune or became structured")
	}
	bad := strings.Repeat("x", modeltool.MaxArguments-1) + "\xfftail"
	got := d.project(draftSource{raw: bad}, nil)
	if got.projection.body != bad[:modeltool.MaxArguments] {
		t.Fatal("clipping rewrote malformed received bytes")
	}
	unfinished := strings.Repeat("x", modeltool.MaxArguments-1) + "\xf0\x9f"
	got = d.project(draftSource{raw: unfinished}, nil)
	if got.projection.body != strings.Repeat("x", modeltool.MaxArguments-1) {
		t.Fatal("clipping retained an unfinished rune")
	}
}

func TestDraftProjectionRetainsSourceWhenFinalTextIsNormalized(t *testing.T) {
	a := fixture(t)
	a.startDrafts(nil)
	original := "before\n```wraith-tool\n" + `{"command":"printf ready","reason":"inspect"}` + "\n```\nafter"
	a.receive(streamMsg{Chunk: ollama.Response{Message: session.Message{Role: "assistant", Content: original}}})
	a.refreshDrafts(a.drafts)
	old := a.drafts.sources[0]
	final := contextual.OneFence(original)
	if final == original {
		t.Fatal("fixture did not normalize")
	}
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Message: session.Message{Role: "assistant", Content: final}}})
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if a.drafts.text != original || a.drafts.prose != "before\n\nafter" || a.drafts.sources[0] != old || last.Content != "before\nafter" || last.Call == nil || string(last.Call.Arguments) != `{"command":"printf ready","reason":"inspect"}` {
		t.Fatal("final normalization retargeted the received source or changed authoritative history")
	}
}

func TestDraftProjectionCountsOverflowOnce(t *testing.T) {
	d := &draftStream{}
	base := strings.Repeat("wraith-run {}\n", ollama.MaxCalls)
	d.refresh(base)
	revision, first := d.revision, d.sources[0]
	d.refresh(base + "wraith-tool {")
	if d.omitted != 1 || d.revision != revision+1 || d.sources[0] != first || d.prose != strings.Repeat("\n", ollama.MaxCalls) {
		t.Fatal("overflow did not revise the existing presentation without altering retained sources")
	}
	d.refresh(base + "wraith-tool {}\nordinary prose")
	if d.omitted != 1 || d.revision != revision+1 || d.prose != strings.Repeat("\n", ollama.MaxCalls)+"ordinary prose" {
		t.Fatal("ordinary prose or omitted argument growth revised retained request sources")
	}
}
