package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// starter is a package that starts what its command is given and says when it was refused, and a tool that does the same.
const starter = `
package.preload.starter = function() return { setup = function()
 wraith.events.on("jobs_changed", function(ctx)
  for _, job in ipairs(ctx.data.items) do
   if job.owner and not job.running then wraith.notify("ended " .. job.owner .. " " .. job.exit_code .. " " .. tostring(job.data and job.data.n)) end
  end
 end)
 wraith.commands.create("forget", function(ctx)
  wraith.jobs.forget({ id = ctx.argument }, function(ctx)
   wraith.notify(ctx.data.ok and "forgotten" or "refused: " .. ctx.data.error.message)
  end)
 end, "forget a job", { arguments = true })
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

// TestAnEndedJobIsKeptForItsPackage tells the package and nobody else, also after a reload and when the conversation
// is opened again, until the package settles it.
func TestAnEndedJobIsKeptForItsPackage(t *testing.T) {
	a := pluginFixture(t, starter)
	sent := modelCalls(a, func(string) string { return "noted" })
	var record runner.Record
	runWorkspace(t, a, a.runCommand(`begin { command = "exit 3", share_output = true, data = { n = 7 } }`), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		told := func() bool { return strings.Contains(a.notice, "ended starter 3 7") }
		if err := settled(ctx, loop, told); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			record = a.unsettled()[0]
			a.notice = ""
			a.pendingRuns = map[string]runner.Record{}
			a.reconcileJobs()
			return a.runCommand("reload")
		})
		if err := settled(ctx, loop, told); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("forget " + record.ID) })
		return settled(ctx, loop, func() bool { return a.notice == "forgotten" && len(a.pendingRuns) == 0 })
	})
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || !slices.Equal(saved.DeliveredRuns, []string{record.ID}) || len(saved.Messages) != 0 || len(sent) != 0 {
		t.Fatalf("%+v %d %v", saved, len(sent), err)
	}
	a.reconcileJobs()
	if len(a.unsettled()) != 0 {
		t.Fatal("a settled job came back")
	}
}

// TestOnlyItsPackageSettlesAnEndedJob refuses a stranger, a running job and one more job than may wait.
func TestOnlyItsPackageSettlesAnEndedJob(t *testing.T) {
	a := pluginFixture(t, starter)
	keep := func(owner, conversation string) string {
		id := session.ID()
		a.pendingRuns[id] = runner.Record{ID: id, Owner: owner, Session: conversation, Finished: time.Now()}
		return id
	}
	own, foreign, away := keep("starter", a.Session.ID), keep("other", a.Session.ID), keep("starter", session.ID())
	for _, id := range []string{foreign, away, session.ID()} {
		if a.forgetJob("starter", id) == nil {
			t.Fatalf("%s was settled", id)
		}
	}
	if ids := a.unsettled(); len(ids) != 2 {
		t.Fatalf("%+v", ids)
	}
	for range maxUnsettled - 1 {
		keep("starter", a.Session.ID)
	}
	query := plugin.WorkspaceQuery{Kind: "jobs.start", Owner: "plugin:starter:1", Options: plugin.WorkspaceOptions{Command: "true"}}
	if _, err := a.startJob(query); err == nil || !strings.Contains(err.Error(), "wait to be settled") {
		t.Fatal(err)
	}
	if err := a.forgetJob("starter", own); err != nil {
		t.Fatal(err)
	}
	if _, err := a.startJob(query); err != nil {
		t.Fatal(err)
	}
	finishJobs(t, a)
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

// TestNoEventNamesAJobBeforeItsPackageKnowsTheID holds a job back while the answer to its start is still on its way.
func TestNoEventNamesAJobBeforeItsPackageKnowsTheID(t *testing.T) {
	a := pluginFixture(t, starter)
	id := session.ID()
	a.pendingRuns[id] = runner.Record{ID: id, Owner: "starter", Session: a.Session.ID, Finished: time.Now()}
	named := func() bool {
		a.observeWorkspaceServices()
		return slices.Contains(a.workspaceEvents.jobIDs, id)
	}
	a.pluginQueries = map[string]*workspaceQueryState{"start": {job: id}}
	if named() {
		t.Fatal("the job was named too early")
	}
	delete(a.pluginQueries, "start")
	if !named() {
		t.Fatal("the job was never named")
	}
}
