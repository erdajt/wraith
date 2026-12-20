package ui

import (
	"testing"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestAWaitingReplySaysWhatItWaitsFor shows the stage a provider names until the reply begins, thinking as
// soon as the provider says the model reasons without sending the text, and keeps a retry's notice in view.
func TestAWaitingReplySaysWhatItWaitsFor(t *testing.T) {
	a := fixture(t)
	a.streamSerial, a.busy, a.phase, a.agentStopped = 1, true, "connecting", false
	a.partial = session.Message{Role: "assistant"}
	for _, step := range []struct {
		chunk ollama.Response
		phase string
	}{
		{ollama.Response{Stage: "loading the model"}, "loading the model"},
		{ollama.Response{Stage: "reading the prompt"}, "reading the prompt"},
		{ollama.Response{Thinks: true}, "thinking"},
		{ollama.Response{Message: session.Message{Content: "done"}}, "responding"},
	} {
		if a.receive(streamMsg{Serial: 1, Chunk: step.chunk}); a.phase != step.phase || a.statusSnapshot()["activity"] != step.phase {
			t.Fatalf("the phase is %q, not %q", a.phase, step.phase)
		}
	}
	a.receive(streamMsg{Serial: 1, Retry: 1, Problem: "the request was malformed"})
	retrying := a.phase
	if a.receive(streamMsg{Serial: 1, Chunk: ollama.Response{Stage: "reading the prompt"}}); a.phase != retrying || a.statusSnapshot()["activity"] != retrying {
		t.Fatalf("a stage replaced the notice of a retry: %q", a.phase)
	}
}
