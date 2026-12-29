package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
)

// starter is a package that starts what its command is given and says when it was refused, and a tool that does the same.
const starter = `
package.preload.starter = function() return { setup = function()
 wraith.commands.create("begin", function(ctx)
  local options = assert(loadstring("return " .. ctx.argument))()
  wraith.jobs.start(options, function(ctx)
   if not ctx.data.ok then wraith.notify("refused: " .. ctx.data.error.message) end
  end)
 end, "begin a job", { arguments = true })
 wraith.tools.register("start", {
  description = "start a job", inline = true, references = true,
  parameters = { type = "object", additionalProperties = false, required = { "command" }, properties = { command = { type = "string" } } },
  run = function(ctx)
   wraith.jobs.start({ command = ctx.data.arguments.command, data = { secret = "kept" } }, function(started)
    wraith.jobs.list({}, function(listed)
     wraith.invocation.finish(ctx.invocation.id, wraith.json.encode({ started.data, listed.data }))
    end)
   end)
  end,
 })
end } end
wraith.plugins.load("starter")`

// startedJob waits until the one job of a conversation has ended and everything else it is asked for came true.
func startedJob(t *testing.T, a *App, first tea.Cmd, until ...func() bool) runner.Record {
	t.Helper()
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			records, err := a.history().List()
			if err != nil || len(records) != 1 || records[0].Finished.IsZero() {
				return false
			}
			record, err = a.history().Load(records[0].ID)
			return err == nil && !slices.ContainsFunc(until, func(done func() bool) bool { return !done() })
		})
	})
	return record
}

// TestAPackageStartsAJob runs the command with the settings of the workspace and what the package gave, keeps the
// private value out of the package's hands and quoted, and saves whose job it is.
func TestAPackageStartsAJob(t *testing.T) {
	a := pluginFixture(t, starter)
	a.environmentCommand(`set TARGET='a "quote" $(echo broken)'`, false)
	a.popup = nil
	record := startedJob(t, a, a.runCommand(`begin { command = "printf '%s|' wraith:" .. ":TARGET \"$MARK\"; pwd", title = "say  it", environment = { MARK = "here" }, directory = "/", timeout_ms = 60000, data = { n = 1 } }`))
	if record.Output != "a \"quote\" $(echo broken)|here|/\n" || record.Status != "completed" {
		t.Fatalf("%q %s %s", record.Output, record.Status, record.Error)
	}
	if record.Owner != "starter" || string(record.Data) != `{"n":1}` || record.Title != "say it" || record.Session != a.Session.ID || record.ShareOutput || !record.Detached {
		t.Fatalf("%+v", record)
	}
}

// TestAJobOfACallIsTheConversations starts it with what the call was prepared with and shows the assistant's side of
// it, which has neither the package's data nor the output.
func TestAJobOfACallIsTheConversations(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, starter)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	cmd, id := makes(a, "start", `{"command":"echo wraith::TARGET"}`)
	record := startedJob(t, a, cmd, func() bool { return len(answersTo(a.Session, id)) == 1 })
	if record.Output != "private.example\n" || record.Session != a.Session.ID || !strings.Contains(string(record.Data), "kept") {
		t.Fatalf("%+v", record)
	}
	told := answersTo(a.Session, id)[0].Content
	if !strings.Contains(told, record.ID) || !strings.Contains(told, "wraith::TARGET") || strings.Contains(told, "kept") {
		t.Fatalf("%s", told)
	}
}

// TestAJobThatCannotStartIsRefused tells the package why and leaves nothing behind.
func TestAJobThatCannotStartIsRefused(t *testing.T) {
	for options, want := range map[string]string{
		`{ command = "echo wraith:" .. ":NOBODY" }`:        "refused: ",
		`{ command = " " }`:                                "a job needs a command",
		`{ command = "true", timeout_ms = 86400001 }`:      "timeout_ms must be",
		`{ command = "true", data = ("x"):rep(2048) }`:     "the data of a job exceeds",
		`{ command = "true", environment = { ["A="]="" }}`: "invalid environment variable",
		`{ command = "true", id = "x" }`:                   "unknown jobs.start option",
	} {
		a := pluginFixture(t, starter)
		a.notice = ""
		runWorkspace(t, a, a.runCommand("begin "+options), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return strings.Contains(a.notice, want) })
		})
		if records, err := a.history().List(); err != nil || len(records) != 0 || len(a.jobs.Snapshot()) != 0 {
			t.Fatalf("%s: %v %v", options, records, err)
		}
	}
}

// TestAJobRunsBesideTheCommandsOfTheConversation takes a relative directory from where commands run.
func TestAJobRunsBesideTheCommandsOfTheConversation(t *testing.T) {
	a := pluginFixture(t, starter)
	root := resolved(t.TempDir())
	a.Config.Terminal.Directory = root
	if err := os.Mkdir(filepath.Join(root, "below"), 0o700); err != nil {
		t.Fatal(err)
	}
	if record := startedJob(t, a, a.runCommand(`begin { command = "pwd", directory = "below" }`)); record.Output != filepath.Join(root, "below")+"\n" {
		t.Fatalf("%q", record.Output)
	}
}
