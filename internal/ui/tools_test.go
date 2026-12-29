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

// TestAToolMayTakeReferencesAsWritten hands them to its preparation and its run, and refuses one to nothing.
func TestAToolMayTakeReferencesAsWritten(t *testing.T) {
	for asks, want := range map[string]string{"to wraith::TARGET": "handed on: 17", "to wraith::NOBODY": "NOBODY"} {
		a, _ := gatedApp(t)
		loadPlugins(t, a, `wraith.tools.register("hand_on",{
 description="hand a text on",inline=true,references=true,long=true,
 parameters={type="object",additionalProperties=false,required={"text"},properties={text={type="string"}}},
 prepare=function(ctx) wraith.invocation.finish(ctx.invocation.id,{state=#ctx.data.arguments.text}) end,
 run=function(ctx)
  assert(#ctx.data.arguments.text==ctx.data.state)
  wraith.invocation.finish(ctx.invocation.id,"handed on: "..ctx.data.state)
 end})`)
		a.Client = a.providerClient(a.Config)
		modelCalls(a, func(string) string { return "noted" })
		a.environmentCommand("set TARGET=private.example", false)
		a.popup = nil
		cmd, id := makes(a, "hand_on", `{"text":"`+asks+`"}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 })
		})
		if told := answersTo(a.Session, id)[0]; !strings.Contains(told.Content, want) {
			t.Fatalf("%s: %+v", asks, told)
		}
	}
}
