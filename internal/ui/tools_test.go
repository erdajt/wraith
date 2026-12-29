package ui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

// TestTheLoopKnowsNoToolByName answers a request for a command when there is no command tool, and runs a tool that
// has nothing but its place in the table.
func TestTheLoopKnowsNoToolByName(t *testing.T) {
	a, seen := approvalApp(t, "")
	delete(a.tools, contextual.CommandTool)
	cmd, id := makes(a, "request_command", askedCalls["request_command"])
	runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "") })
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "no tool named request_command is available now") || a.proposal != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("%+v", told)
	}

	a, seen = approvalApp(t, "")
	a.tools["ping"] = tool{
		offer:   ollama.Offer{Definition: modeltool.Definition{Name: "ping", Parameters: []byte("{}")}},
		prepare: func(*pendingCall, *preparedCall) error { return nil },
		run: func(_ context.Context, call *toolCall, answer func(toolResult)) error {
			go answer(toolResult{text: "pong to " + string(call.request.Arguments)})
			return nil
		},
	}
	cmd, id = makes(a, "ping", `{"n":1}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, `pong to {"n":1}`) })
	if told := answersTo(a.Session, id); len(told) != 1 || a.popup != nil {
		t.Fatalf("%+v", told)
	}
}
