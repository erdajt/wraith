package ui

import (
	"cmp"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// putToTheUser is a gate that asks about every call: run it, look at it or refuse it, which ends the turn.
const putToTheUser = `
wraith.gates.add("ask", function(ctx)
 local id = ctx.invocation.id
 wraith.ui.select({
  { id = "run", label = "run" }, { id = "view", label = "view", view = { title = "the call", text = ctx.data.tool .. "\n" .. wraith.json.encode(ctx.data.arguments) } }, { id = "reject", label = "reject" },
 }, { title = "approve " .. ctx.data.tool, label = "the call", safe = "view" }, function(answer)
  if answer.data.item_id == "run" then return wraith.invocation.finish(id, { decision = "allow", asked = true }) end
  wraith.invocation.finish(id, { decision = "stop", asked = true, text = "the user declined the call" })
 end)
end, { attended = true, shares = true })`

// worksOn is an answer that makes one call.
const worksOn = "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"work\",\"arguments\":{\"key\":\"alpha\"}}\n```"

// slowWork is a tool that may take long to answer.
const slowWork = `wraith.tools.register("work",{
 description="work for long",inline=true,long=true,
 parameters={type="object",additionalProperties=false,required={"key"},properties={key={type="string"}}},
 run=function(ctx) wraith.invocation.finish(ctx.invocation.id,"worked on "..ctx.data.arguments.key) end
})`

// askingApp is a conversation in the middle of a turn whose calls a package puts to the user, and nothing else does.
func askingApp(t *testing.T, tools ...string) *App {
	t.Helper()
	a := pluginFixture(t, cmp.Or(strings.Join(tools, "\n"), gatedTools)+putToTheUser)
	a.gates, a.returns = nil, nil
	delete(a.tools, "request_command")
	a.width, a.height = 120, 40
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	return a
}

// asksAbout makes the assistant call a tool and waits until the user is asked, or until the question waits for them.
func asksAbout(t *testing.T, a *App, key string) string {
	t.Helper()
	cmd, id := makes(a, "work", `{"key":"`+key+`"}`)
	plays(t, a, cmd, "the question", func() bool { return a.historyWork == nil && (a.held != nil || a.asking() != nil) })
	return id
}

// plays runs a command and all that follows from it until done, as the program does. it can be used again on one app.
func plays(t *testing.T, a *App, cmd tea.Cmd, what string, done func() bool) {
	t.Helper()
	perform(a, tea.Batch(a.watchPluginInvocations(a.plugins), cmd))
	deadline := time.After(5 * time.Second)
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()
	for !done() {
		var next tea.Cmd
		select {
		case now := <-polling.C:
			_, next = a.Update(tick(now))
		case msg := <-a.events:
			_, next = a.Update(msg)
		case <-deadline:
			t.Fatalf("timed out waiting for %s: %q", what, a.notice)
		}
		perform(a, next)
	}
}

// perform runs a command beside the workspace and hands it what comes of it, as the program does. the ticks are plays'.
func perform(a *App, cmd tea.Cmd) {
	var run func(tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		msg := cmd()
		if list := reflect.ValueOf(msg); msg != nil && list.Type().ConvertibleTo(reflect.TypeFor[[]tea.Cmd]()) {
			_, together := msg.(tea.BatchMsg)
			for _, next := range list.Convert(reflect.TypeFor[[]tea.Cmd]()).Interface().([]tea.Cmd) {
				if together {
					go run(next)
				} else {
					run(next)
				}
			}
			return
		}
		if _, ticks := msg.(tick); ticks || msg == nil {
			return
		}
		select {
		case a.events <- msg:
		case <-a.done:
		}
	}
	go run(cmd)
}

// picks chooses in a question of a conversation, types nothing after it and carries on with what follows.
func picks(t *testing.T, a *App, c *conversation, value string) {
	t.Helper()
	choose(t, c.popup, value)
	perform(a, presses(a, "enter"))
	quiet(a)
}
