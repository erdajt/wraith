package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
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
		free:    true,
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

// TestAToolOfTheUsersOwnConversationIsNotThereInAnother which is not offered it, and is refused when it asks all the same.
func TestAToolOfTheUsersOwnConversationIsNotThereInAnother(t *testing.T) {
	a := pluginFixture(t, `
for _, scope in ipairs({ "own", "any" }) do
 wraith.tools.register("for_" .. scope, { description = scope, inline = true, scope = scope, parameters = { type = "object" }, run = function() end })
end`)
	a.dangerous = true
	agent := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, Variables: a.Variables, told: -1}
	agent.Session.Parent, agent.Session.Directory = a.Session.ID, a.Session.Directory
	a.background = map[string]*conversation{agent.Session.ID: agent}

	offers := func(name string) bool {
		return slices.ContainsFunc(a.offers(), func(o ollama.Offer) bool { return o.Name == name })
	}
	if !offers("for_own") || !offers("for_any") {
		t.Fatal("the user's own conversation misses one")
	}
	a.within(agent, func() tea.Cmd {
		if offers("for_own") || !offers("for_any") {
			t.Error("an agent is offered the wrong ones")
		}
		makes(a, "for_own", `{}`)
		return nil
	})
	if answer := agent.Session.Messages[len(agent.Session.Messages)-1]; !strings.Contains(answer.Content, "no tool named for_own") {
		t.Fatalf("the call ended with %+v", answer)
	}
}
