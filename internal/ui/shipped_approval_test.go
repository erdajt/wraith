package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// TestTheShippedPackagesAskAboutEveryCall in the modes where the user decides, and nothing happens before an answer.
// the status line says what waits.
func TestTheShippedPackagesAskAboutEveryCall(t *testing.T) {
	for _, mode := range []string{"manual", "blocks"} {
		for tool, c := range map[string]struct{ arguments, says string }{
			"request_command": {`{"command":"touch made","reason":"make a file","title":"make it"}`, "request_command · make it"},
			"read":            {`{"path":"notes.txt"}`, "read · notes.txt"},
			"write":           {`{"path":"DIR/made","content":"new"}`, "write · made"},
			"edit":            {`{"path":"notes.txt","edits":[{"old_string":"one","new_string":"two"}]}`, "edit · notes.txt"},
			"work":            {`{}`, "work"},
		} {
			t.Run(mode+"/"+tool, func(t *testing.T) {
				a, ready := deciding(t, mode, `require("shroud").setup({})
wraith.tools.register("work", {
 description = "work", parameters = { type = "object" }, background = true, approval = "required",
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "worked") end,
})`)
				kept, made := filepath.Join(a.Directory, "notes.txt"), filepath.Join(a.Directory, "made")
				if err := os.WriteFile(kept, []byte("one\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				modelCalls(a, func(string) string { return "noted" })
				runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					id, err := waitsWith(ctx, loop, a, tool, strings.Replace(c.arguments, "DIR", a.Directory, 1))
					if err != nil {
						return err
					}
					loop(func() tea.Cmd {
						_, err := os.Stat(made)
						if data, _ := os.ReadFile(kept); string(data) != "one\n" || err == nil || len(a.jobs.Snapshot()) != 0 || len(answersTo(a.Session, id)) != 0 {
							t.Error("something happened before the user answered")
						}
						if said := a.activity(a.conversation).text(a.conversation); said != c.says+" · waiting for approval" {
							t.Errorf("the status line says %q", said)
						}
						return nil
					})
					return choosing(ctx, loop, a, []string{"reject"})
				})
			})
		}
	}
}

// deciding is a conversation in a directory of its own with the shipped packages, whose approval has a mode.
func deciding(t *testing.T, mode, lua string) (*App, tea.Cmd) {
	t.Helper()
	a := fixture(t)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory, a.Session.Directory, a.width, a.height = a.Directory, a.Directory, 120, 40
	a.Config.Packages = map[string]map[string]any{"approval": {"mode": mode}}
	return a, shipped(t, a, lua)
}

// waitsWith has the assistant call a tool once every package is there, and waits until the user is asked.
func waitsWith(ctx context.Context, loop func(func() tea.Cmd), a *App, tool, arguments string) (id string, err error) {
	if err := settled(ctx, loop, func() bool { return offered(a, "task_output") && a.withheld() == "" }); err != nil {
		return "", err
	}
	loop(func() (cmd tea.Cmd) {
		a.generation, a.agentStopped = session.ID(), false
		quiet(a)
		cmd, id = makes(a, tool, arguments)
		return cmd
	})
	return id, settled(ctx, loop, func() bool { return a.popup.asks("package") || a.held != nil })
}

// TestNothingIsSentWithoutTheShippedApproval when it could not start or its gate is not there, from the first moment
// on.
func TestNothingIsSentWithoutTheShippedApproval(t *testing.T) {
	with := func(spec string) string {
		return `require("shroud").setup({ { "erdajt/approval.wraith", ` + spec + ` } })`
	}
	for name, c := range map[string]struct {
		lua string
		set map[string]any
	}{
		"an unknown mode":       {set: map[string]any{"mode": "sometimes"}},
		"dangerous saved":       {set: map[string]any{"mode": "dangerous"}},
		"an unknown option":     {lua: with(`opts = { color = "red" }`)},
		"nothing is set up":     {lua: with(`config = function() end`)},
		"its gate is removed":   {lua: with(`config = function() require("wraith.approval").setup({}) wraith.gates.remove("approval") end`)},
		"its gate is not there": {lua: "wraith.gates.add(\"approval\", function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = \"allow\" }) end)\nrequire(\"shroud\").setup({})"},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.Config.Packages = map[string]map[string]any{"approval": c.set}
			ready := shipped(t, a, c.lua)
			seen := modelCalls(a, func(string) string { return "noted" })
			runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				loop(prompt(a, "hello"))
				if err := settled(ctx, loop, func() bool { return offered(a, "task_output") && !a.pluginManifest.Installing }); err != nil {
					return err
				}
				loop(prompt(a, "hello"))
				time.Sleep(50 * time.Millisecond)
				loop(func() tea.Cmd {
					if a.withheld() == "" || a.Prompt.String() != "hello" || len(a.Session.Messages) != 0 || len(seen) != 0 {
						t.Errorf("withheld %q, %d requests, %d messages", a.withheld(), len(seen), len(a.Session.Messages))
					}
					return nil
				})
				return nil
			})
		})
	}
}

// TestACallOutlivesTheApprovalThatAskedAboutIt and does nothing: without it nobody can allow the call.
func TestACallOutlivesTheApprovalThatAskedAboutIt(t *testing.T) {
	a, ready := deciding(t, "blocks", `local shroud = require("shroud")
shroud.setup({})
wraith.commands.create("drop", function() shroud.unload("approval.wraith") end)`)
	seen := modelCalls(a, func(string) string { return "noted" })
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if _, err := waitsWith(ctx, loop, a, "request_command", `{"command":"touch made","reason":"make a file"}`); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("drop") })
		if err := settled(ctx, loop, func() bool { return a.withheld() != "" }); err != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
		loop(func() tea.Cmd {
			if a.taken() == nil || a.made() != nil || a.held != nil || len(a.jobs.Snapshot()) != 0 || len(seen) != 0 {
				t.Errorf("made %v, held %v, %d jobs, %d requests", a.made(), a.held, len(a.jobs.Snapshot()), len(seen))
			}
			return nil
		})
		return nil
	})
}
