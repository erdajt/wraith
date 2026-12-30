package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// shellTool says which command it would run, and runs nothing.
const shellTool = `wraith.tools.register("shell", {
 description = "run a command", inline = true, approval = "required",
 parameters = { type = "object", properties = { command = { type = "string" }, background = { type = "boolean" }, timeout_ms = { type = "integer" } } },
 prepare = function(ctx)
  local wanted = ctx.data.arguments
  wraith.invocation.finish(ctx.invocation.id, { details = { kind = "command", text = wanted.command, background = wanted.background, timeout_ms = wanted.timeout_ms } })
 end,
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "ran") end,
})
`

// TestTheScopeExampleHoldsCommandsToItsPolicy whatever the gates behind it say, also when the policy changes while one
// of them still thinks, and leaves other calls alone.
func TestTheScopeExampleHoldsCommandsToItsPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scope.json")
	a := exampleFixture(t, "scope", `{path=`+strconv.Quote(path)+`}`, shellTool+gatedTools+`
wraith.events.on("scope.loaded",function(ctx) assert(ctx.data.ready); wraith.notify("complete") end)`)
	write := func(allowed string) {
		data, err := json.Marshal(map[string]any{"directory": a.Directory, "commands": []string{allowed}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("printf allowed")
	plays(t, a, tea.Batch(a.callPlugin("", "ready", ""), a.startPluginResources()), "the policy", func() bool { return a.notice == "complete" })
	applyPluginEvents(t, a, a.runCommand("scope"))
	for range 3 {
		applyPluginEvents(t, a, a.runAction("window.close", ""))
		applyPluginEvents(t, a, a.runCommand("scope"))
	}
	count := 0
	for _, buffer := range a.plugins.Surfaces().Index().Buffers {
		if buffer.Name == "scope" {
			count++
		}
	}
	if count != 1 || a.focusedSurfaceView() == nil {
		t.Fatal("scope did not reuse its closed view")
	}

	modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	told := func(tool, arguments string) string {
		a.Session.Messages = nil
		cmd, id := makes(a, tool, arguments)
		plays(t, a, cmd, "the answer to "+arguments, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
		return answersTo(a.Session, id)[0].Content
	}
	for arguments, want := range map[string]string{
		`{"command":"printf allowed"}`: "\nran", `{"command":"printf denied"}`: "command is not in the exact allowlist",
	} {
		if got := told("shell", arguments); !strings.Contains(got, want) {
			t.Fatalf("%s: %s", arguments, got)
		}
	}
	if got := told("lookup", `{"key":"alpha"}`); !strings.Contains(got, "value of alpha") {
		t.Fatal(got)
	}

	var w waits
	a.gates, a.Session.Messages = []gate{w.gate()}, nil
	cmd, id := makes(a, "shell", `{"command":"printf allowed"}`)
	plays(t, a, cmd, "the gate behind it", func() bool { return w.asked == 1 })
	write("printf other")
	applyPluginEvents(t, a, a.runCommand("scope-reload"))
	if _, next := a.Update(tick(time.Now())); w.ctx.Err() == nil {
		t.Fatal("a command the old policy allowed goes on while the new one is read")
	} else {
		perform(a, next)
	}
	plays(t, a, nil, "the refusal", func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
	if got := answersTo(a.Session, id)[0].Content; !strings.Contains(got, "exact allowlist") {
		t.Fatalf("a changed policy let the command through: %s", got)
	}

	a.gates = nil
	applyPluginEvents(t, a, a.runCommand("unloadproof"))
	if got := told("shell", `{"command":"printf denied"}`); !strings.Contains(got, "\nran") {
		t.Fatalf("unloaded scope retained its policy: %s", got)
	}
}

// TestTheScopeExampleRejectsATruncatedPolicy refuses valid JSON prefixes beyond the source budget.
func TestTheScopeExampleRejectsATruncatedPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scope.json")
	a := exampleFixture(t, "scope", `{path=`+strconv.Quote(path)+`}`, shellTool+`
wraith.events.on("scope.loaded",function(ctx) assert(not ctx.data.ready); wraith.notify("complete") end)`)
	data := `{"directory":"/tmp","commands":["printf allowed"]}` + strings.Repeat(" ", 65536)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	plays(t, a, tea.Batch(a.callPlugin("", "ready", ""), a.startPluginResources()), "the policy", func() bool { return a.notice == "complete" })
	modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	cmd, id := makes(a, "shell", `{"command":"printf allowed"}`)
	plays(t, a, cmd, "the refusal", func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
	if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "65536") {
		t.Fatalf("a truncated policy let the command through: %s", told)
	}
}
