package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// bottom is the row that says what the assistant does.
func bottom(a *App) string {
	text, _, _ := a.workspaceNotice(a.Config.Palette(), false)
	return ansi.Strip(text)
}

// TestThinkingIsShownAsTheProviderReportsIt draws thinking only where the provider marked it: text it shared folds
// under a row with the time it took, thinking it kept to itself is one row that says so, and while a reply
// is written only the bottom row says that the model thinks.
func TestThinkingIsShownAsTheProviderReportsIt(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "what listens?"},
		{Role: "assistant", Content: "ssh and http.", Thinking: "two ports answered", Thought: 2400},
		{Role: "user", Content: "and the versions?"},
		{Role: "assistant", Content: "openssh 9.6.", Thought: 7300},
		{Role: "user", Content: "thanks"},
		{Role: "assistant", Content: "any time."},
	}
	text := shown(a)
	for _, want := range []string{"▸ thought for 2s · ", "◦ thought for 7s\nopenssh 9.6."} {
		if !strings.Contains(text, want) {
			t.Fatalf("thinking is not drawn with what the provider reported (%q):\n%s", want, text)
		}
	}
	if strings.Count(text, "thought for")+strings.Count(text, "thinking") != 2 {
		t.Fatalf("a reply the provider reported no thinking for is drawn with some:\n%s", text)
	}

	a.Session.Messages = a.Session.Messages[:1]
	a.busy, a.agentStopped, a.streamSerial = true, false, 3
	a.partial = session.Message{Role: "assistant"}
	a.receive(streamMsg{Serial: 3, Chunk: ollama.Response{Thinks: true}})
	a.thinkingSince = time.Now().Add(-4 * time.Second)
	if text = shown(a); strings.Contains(text, "think") || a.phase != "thinking" || !strings.Contains(bottom(a), " thinking · 4s") {
		t.Fatalf("a reply that thinks says so elsewhere than at the bottom: %q\n%s", bottom(a), text)
	}
	a.receive(streamMsg{Serial: 3, Chunk: ollama.Response{Message: session.Message{Content: "ssh "}}})
	if text = shown(a); strings.Contains(bottom(a), "think") || !strings.Contains(text, "◦ thought for 4s\nssh") || a.phase != "responding" {
		t.Fatalf("a reply that has begun to answer still reads as thinking:\n%s", text)
	}
}

// TestThinkingTextIsTimedAndABlankThoughtDrawsNoRow times a provider that only sends its thinking as text, keeps
// that time on the reply once it has ended, and draws no thinking row for a thought that holds nothing to read.
func TestThinkingTextIsTimedAndABlankThoughtDrawsNoRow(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{{Role: "user", Content: "what listens?"}}
	a.busy, a.agentStopped, a.streamSerial = true, false, 3
	a.partial = session.Message{Role: "assistant"}
	a.receive(streamMsg{Serial: 3, Chunk: ollama.Response{Message: session.Message{Thinking: "two ports answered"}}})
	a.thinkingSince = time.Now().Add(-3 * time.Second)
	a.receive(streamMsg{Serial: 3, Chunk: ollama.Response{Message: session.Message{Thinking: " on the host"}}})
	if text := shown(a); !strings.Contains(text, "▸ thought · ") || strings.Contains(text, "3s") || !strings.Contains(bottom(a), " thinking · 3s") {
		t.Fatalf("thinking sent as text is not timed at the bottom while it goes on:\n%s", text)
	}
	a.receive(streamMsg{Serial: 3, Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "ssh and http.", Thinking: "two ports answered on the host"}}})
	if text := shown(a); !strings.Contains(text, "▸ thought for 3s") || strings.Contains(text, "thinking") || !a.thinkingSince.IsZero() {
		t.Fatalf("the reply did not keep the time it thought for:\n%s", text)
	}

	a.Session.Messages = []session.Message{{Role: "user", Content: "and now?"}, {Role: "assistant", Content: "nothing new.", Thinking: "\n \n"}}
	if text := shown(a); strings.Contains(text, "thought") || strings.Contains(text, "thinking") {
		t.Fatalf("a thought with nothing in it has a row:\n%s", text)
	}
}
