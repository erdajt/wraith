package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// changer is a tool that says before the gates which file it changes, and a gate that notes what it is shown.
const changer = `
wraith.tools.register("put", {
 description = "write a file", inline = true, free_text = true,
 parameters = { type = "object", properties = { path = { type = "string" }, content = { type = "string" }, expect = { type = "string" }, run = { type = "string" } } },
 prepare = function(ctx) wraith.invocation.finish(ctx.invocation.id, { change = ctx.data.arguments, state = { said = "wrote it" } }) end,
 run = function(ctx)
  if ctx.data.arguments.run == "fail" then return wraith.invocation.fail(ctx.invocation.id, "no luck") end
  if ctx.data.arguments.run == "watched" then watch() end
  wraith.invocation.finish(ctx.invocation.id, ctx.data.state.said)
 end,
})
SHOWN = {}
function watch()
 wraith.gates.remove("watch")
 wraith.gates.add("watch", function(ctx)
  local details = ctx.data.details
  if #details.text > 10000 then details.text = #details.text .. details.text:sub(-7) end
  SHOWN[#SHOWN + 1] = details
  wraith.invocation.finish(ctx.invocation.id, { decision = ctx.data.arguments.run == "deny" and "deny" or "allow" })
 end)
end
wraith.gates.add("watch", function() end)
watch()
wraith.commands.create("shown", function() wraith.prompt.set(wraith.json.encode(SHOWN)) end)`

// TestAChangeIsKnownBeforeTheGates and is written exactly as they were shown it once all allowed it, and not at all when
// one refuses, the tool fails or the gates are not the ones that allowed it any more.
func TestAChangeIsKnownBeforeTheGates(t *testing.T) {
	a := pluginFixture(t, changer)
	a.returns = nil
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory, a.Session.Directory = a.Directory, a.Directory
	a.Config.Context, a.Info.ContextWindow = 1<<20, 1<<20
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	quiet(a)
	modelCalls(a, func(string) string { return "noted" })
	file := func(name string) string { return filepath.Join(a.Directory, name) }
	if err := os.WriteFile(file("same"), []byte("as it is\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file("notes"), file("link")); err != nil {
		t.Fatal(err)
	}

	answer := said("looking")
	for _, arguments := range []map[string]string{
		{"path": "notes", "content": "one wraith::TARGET\n"},
		{"path": "link", "content": "one\ntwo\n"},
		{"path": "refused", "content": "x", "run": "deny"},
		{"path": "failed", "content": "x", "run": "fail"},
		{"path": "same", "content": "as it is\n"},
		{"path": "same", "content": "other\n", "expect": "older"},
		{"path": "long", "content": strings.Repeat("a line\n", 20000)},
		{"path": "unwatched", "content": "x", "run": "watched"},
	} {
		written, _ := json.Marshal(arguments)
		answer.Calls = append(answer.Calls, session.Call{Name: "put", Arguments: written})
	}
	a.generation, a.agentStopped = session.ID(), false
	cmd := a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})
	var told []string
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool {
			told = nil
			for _, m := range a.Session.Messages {
				if m.Role == "notice" {
					told = append(told, m.Content)
				}
			}
			return !a.busy && a.historyWork == nil && len(told) == 8
		}); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("shown") })
		return settled(ctx, loop, func() bool { return a.Prompt.String() != "" })
	})

	for i, want := range []string{"wrote it", "wrote it", "it is not allowed", "no luck", "already holds exactly this text", "changed since it was read", "wrote it", "something changed in the workspace"} {
		if !strings.Contains(told[i], want) {
			t.Errorf("call %d is told %q", i, told[i])
		}
	}
	for name, want := range map[string]string{"notes": "one\ntwo\n", "same": "as it is\n", "long": strings.Repeat("a line\n", 20000), "refused": "", "failed": "", "unwatched": ""} {
		if data, _ := os.ReadFile(file(name)); string(data) != want {
			t.Errorf("%s holds %.80q", name, data)
		}
	}
	var shown []callDetails
	if err := json.Unmarshal([]byte(a.Prompt.String()), &shown); err != nil || len(shown) != 6 {
		t.Fatalf("%d shown: %v", len(shown), err)
	}
	if one := shown[0]; one.Kind != "diff" || one.Path != file("notes") || one.Added != 1 || one.Removed != 0 || one.Cut || !strings.Contains(one.Text, "+one wraith::TARGET") {
		t.Errorf("the first change is shown as %+v", one)
	}
	if two := shown[1]; two.Path != file("notes") || two.Added != 2 || two.Removed != 1 || !strings.Contains(two.Text, "-one wraith::TARGET") {
		t.Errorf("the change after it is shown as %+v", two)
	}
	if long := shown[4]; !long.Cut || long.Added != 20000 || !strings.HasPrefix(long.Text, "655") || !strings.HasSuffix(long.Text, "a line\n") {
		t.Errorf("a long change is shown as %+v", long)
	}
}
