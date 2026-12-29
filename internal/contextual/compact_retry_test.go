package contextual

import (
	"context"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

type retryChat struct {
	calls    int
	repair   bool
	feedback bool
}

func (f *retryChat) Chat(_ context.Context, r ollama.Request, _ func(ollama.Response)) (ollama.Response, error) {
	f.calls++
	text := "broken json"
	if f.calls > 1 {
		f.feedback = strings.Contains(r.Messages[0].Content, "invalid compaction json") && strings.Contains(r.Messages[0].Content, "broken json")

		if f.repair {
			text = `{"summary":"lab review","facts":["scope is the isolated lab"]}`

			if strings.HasPrefix(r.Messages[0].Content, AuditPrompt) {
				text = `{"missing":[]}`
			}
		}
	}

	return ollama.Response{Done: true, Message: session.Message{Content: text}}, nil
}

func TestCompactionRetriesWithFailureFeedback(t *testing.T) {
	f := &retryChat{repair: true}
	s := longSession()
	result, err := Compact(context.Background(), f, s, settled(), Prompt{}, "", strings.Clone, nil, nil)
	if err != nil || !f.feedback || len(result.Messages) >= len(s.Messages) {
		t.Fatalf("retry: %v, feedback %v", err, f.feedback)
	}
}

func TestCompactionStopsAfterThreeRetriesWithoutMutation(t *testing.T) {
	f := &retryChat{}
	s := longSession()
	result, err := Compact(context.Background(), f, s, settled(), Prompt{}, "", strings.Clone, nil, nil)
	if err == nil || f.calls != 4 || result.Summary != s.Summary || len(result.Messages) != len(s.Messages) {
		t.Fatalf("calls %d error %v", f.calls, err)
	}
}

// noted records the instructions of each compaction request and answers as an archivist and an auditor would.
type noted struct{ systems []string }

func (n *noted) Chat(_ context.Context, r ollama.Request, _ func(ollama.Response)) (ollama.Response, error) {
	n.systems = append(n.systems, r.Messages[0].Content)
	text := `{"summary":"lab assessment in progress","facts":["service listens on 10.0.0.7:8443"]}`
	if r.CompactionTask == "audit" {
		text = `{"missing":[]}`
	}
	return ollama.Response{Done: true, Reason: "stop", Message: session.Message{Content: text}}, nil
}

// TestCompactionGivesTheUsersNotesToBothTasks tells the archivist and the auditor what the user asked to keep,
// and keeps the audit recognised as one.
func TestCompactionGivesTheUsersNotesToBothTasks(t *testing.T) {
	s := session.New("m")
	for range 6 {
		s.Messages = append(s.Messages, session.Message{Role: "user", Content: strings.Repeat("scan the lab ", 40)}, session.Message{Role: "assistant", Content: strings.Repeat("ports found ", 40)})
	}
	chat := &noted{}
	if _, err := Compact(context.Background(), chat, s, settled(), Prompt{}, "keep every open port", strings.Clone, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(chat.systems) != 2 || !strings.HasPrefix(chat.systems[0], CompactPrompt) || !strings.HasPrefix(chat.systems[1], AuditPrompt) {
		t.Fatalf("the two tasks were not asked in turn: %d requests", len(chat.systems))
	}
	for _, system := range chat.systems {
		if !strings.Contains(system, "keep every open port") {
			t.Fatalf("a task was not given the user's notes:\n%s", system)
		}
	}
}
