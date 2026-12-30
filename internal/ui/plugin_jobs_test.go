package ui

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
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

// starter is a package that starts what its command is given and says when it was refused, and a tool that does the
// same.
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
    wraith.jobs.list({ all = true }, function(listed)
     wraith.invocation.finish(ctx.invocation.id, wraith.json.encode({ started.data, listed.data }))
    end)
   end)
  end,
 })
end } end
wraith.plugins.load("starter")`

// worker is a package whose tool answers with how its command ended. it counts what it hears of beside a call.
const worker = `
package.preload.worker = function() return { setup = function()
 local waits, meanwhile = {}, nil
 wraith.tools.register("work", {
  description = "run a command", inline = true, references = true, long = true, hides = true,
  parameters = { type = "object", additionalProperties = false, required = { "command" }, properties = { command = { type = "string" }, writes = { type = "array" } } },
  run = function(ctx)
   local id = ctx.invocation.id
   wraith.jobs.start({ command = ctx.data.arguments.command, writes = ctx.data.arguments.writes, share_output = true }, function(started)
    if meanwhile then wraith.tools.meanwhile(id, meanwhile) end
    if not started.data.ok then wraith.invocation.fail(id, started.data.error.message) return end
    local job = started.data.result.id
    waits[job] = wraith.invocation.defer(id, function()
     wraith.jobs.output({ id = job }, function(read)
      if ctx.data.hidden then
       wraith.invocation.finish(id, { text = read.data.ok and "it leaked" or "ended unseen", job = job })
       return
      end
      local lines = {}
      for _, line in ipairs(read.data.result.page.lines) do lines[#lines + 1] = line.text end
      wraith.invocation.finish(id, { text = "ended: " .. table.concat(lines, "|"), summary = "worked", job = job })
     end)
    end)
   end)
  end,
 })
 wraith.events.on("jobs_changed", function(ctx)
  for _, job in ipairs(ctx.data.items) do
   if job.owner == "worker" and not job.running then
    if job.waiting and waits[job.id] then
     wraith.invocation.resume(waits[job.id])
     waits[job.id] = nil
    elseif not job.waiting then
     wraith.notify("beside " .. job.status)
    end
   end
  end
 end)
end } end
wraith.plugins.load("worker")`

// working is a conversation whose assistant may call the worker, and what the model is sent.
func working(t *testing.T) (*App, <-chan string) {
	t.Helper()
	a, _ := gatedApp(t)
	loadPlugins(t, a, worker)
	a.Client = a.providerClient(a.Config)
	return a, modelCalls(a, func(string) string { return "noted" })
}

// printing waits until the one job of the workspace has printed its first output.
func printing(ctx context.Context, a *App, loop func(func() tea.Cmd)) error {
	return settled(ctx, loop, func() bool {
		jobs := a.jobs.Snapshot()
		return len(jobs) == 1 && jobs[0].Record.Observed > 0
	})
}

// latch is a piece of a command that waits until the test opens it.
func latch(t *testing.T) (command string, open func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "open")
	return "until [ -e " + path + " ]; do sleep 0.01; done", func() {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Error(err)
		}
	}
}

// TestAToolKeepsHiddenOutputToTheUser when a gate hides it: its job is hidden though it asked to share, the tool cannot
// read what it printed, and nothing of it is written to a file for the assistant.
func TestAToolKeepsHiddenOutputToTheUser(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, worker+`
wraith.gates.add("private", function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = "allow", hidden = ctx.data.hides }) end)`)
	a.Client = a.providerClient(a.Config)
	seen := modelCalls(a, func(string) string { return "noted" })
	cmd, id := makes(a, "work", `{"command":"printf 'secret%s' -output"}`)
	job := ""
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			for _, running := range a.jobs.Snapshot() {
				job = running.Record.ID
			}
			return !a.busy && len(answersTo(a.Session, id)) == 1 && len(seen) == 1
		})
	})
	if told := answersTo(a.Session, id)[0]; !strings.Contains(told.Content, "ended unseen") || strings.Contains(<-seen, "secret-output") {
		t.Fatalf("%+v", told)
	}
	r, err := a.history().Load(job)
	if err != nil || !r.OutputHidden || r.ShareOutput || !strings.Contains(r.Output, "secret-output") {
		t.Fatalf("%+v, %v", r, err)
	}
	if _, err := os.Stat(a.history().OutputPath(job)); !os.IsNotExist(err) {
		t.Fatalf("the output is in a file: %v", err)
	}
}

// TestACallAnswersWithHowItsJobEnded stores the reply and settles the job in one save, and runs the command once.
func TestACallAnswersWithHowItsJobEnded(t *testing.T) {
	a, sent := working(t)
	cmd, id := makes(a, "work", `{"command":"echo one; echo two"}`)
	torn := false
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			saved, err := a.Store.Load(a.Session.ID)
			torn = torn || err == nil && len(answersTo(saved, id)) != len(saved.DeliveredRuns)
			return len(sent) == 1 && !a.busy && len(a.pendingRuns) == 0
		})
	})
	records, err := a.history().List()
	if err != nil || len(records) != 1 || !slices.Equal(a.Session.DeliveredRuns, []string{records[0].ID}) {
		t.Fatalf("%+v %v %v", records, a.Session.DeliveredRuns, err)
	}
	if r := records[0]; r.CallID != id || r.CallName != "work" || r.Owner != "worker" {
		t.Fatalf("%+v", r)
	}
	if torn {
		t.Error("the reply and the job were settled in two saves")
	}
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "ended: one|two") || strings.HasPrefix(a.notice, "beside") {
		t.Fatalf("%+v %s", told, a.notice)
	}
}

// TestStoppingATurnStopsTheJobOfItsCall ends the command as the user's doing and asks the model nothing. the answer of
// the call is a row of that job, so what a package says of its end stands for both.
func TestStoppingATurnStopsTheJobOfItsCall(t *testing.T) {
	a, sent := working(t)
	cmd, id := makes(a, "work", `{"command":"echo on; exec sleep 30"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := printing(ctx, a, loop); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.stopAgent("user"); return nil })
		return settled(ctx, loop, func() bool { return a.notice == "beside cancelled" })
	})
	records, err := a.history().List()
	if err != nil || len(records) != 1 || records[0].StopCause != "user" || len(sent) != 0 {
		t.Fatalf("%+v %d %v", records, len(sent), err)
	}
	told := answersTo(a.Session, id)
	if len(told) != 1 || told[0].Evidence == nil || told[0].Evidence.ID != records[0].ID || !strings.Contains(told[0].Content, "the turn was stopped before its job ended") {
		t.Fatalf("%+v", told)
	}
	a.Session.Add(session.Evidence{ID: records[0].ID, Kind: "told", Output: "it was cancelled"}.Message())
	if rows := openedRows(a); strings.Contains(rows, "before its job ended") {
		t.Fatalf("two rows tell of one job:\n%s", rows)
	}
}

// TestAChangedValueDoesNotRunAJobTwice keeps the call whose job runs and hides the old and the new value.
func TestAChangedValueDoesNotRunAJobTwice(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, strings.Replace(worker, `"ended: "`, `"old.example ended: "`, 1))
	a.Client = a.providerClient(a.Config)
	sent := modelCalls(a, func(string) string { return "noted" })
	a.environmentCommand("set TARGET=old.example", false)
	a.popup = nil
	signal, open := latch(t)
	cmd, id := makes(a, "work", `{"command":"echo wraith::TARGET; `+signal+`; echo new.example"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := printing(ctx, a, loop); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			cmd := a.environmentCommand("set TARGET=new.example", false)
			a.popup = nil
			return cmd
		})
		open()
		return settled(ctx, loop, func() bool { return len(sent) == 1 && !a.busy })
	})
	records, err := a.history().List()
	told := answersTo(a.Session, id)
	if err != nil || len(records) != 1 || len(told) != 1 {
		t.Fatalf("%+v %+v %v", records, told, err)
	}
	if !strings.Contains(told[0].Content, "wraith::TARGET ended: wraith::TARGET|wraith::TARGET") {
		t.Fatalf("%s", told[0].Content)
	}
}

// startedJob waits until the one job of a conversation has ended and everything else it is asked for came true.
func startedJob(t *testing.T, a *App, first tea.Cmd, until ...func() bool) runner.Record {
	t.Helper()
	var record runner.Record
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			records, err := a.history().List()
			records = slices.DeleteFunc(records, func(r runner.Record) bool { return r.Session != a.Session.ID })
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

// TestAJobOfACallIsTheConversations starts it with what the call was prepared with and shows the assistant's side of
// it, which has neither the package's data nor the output nor the jobs of another conversation.
func TestAJobOfACallIsTheConversations(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, starter)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	foreign := runner.Record{ID: "2123456789abcdef01234567", Session: "3123456789abcdef01234567", Directory: a.Directory, Command: "true", Finished: time.Now()}
	if err := a.history().Save(foreign); err != nil {
		t.Fatal(err)
	}
	cmd, id := makes(a, "start", `{"command":"echo wraith::TARGET"}`)
	record := startedJob(t, a, cmd, func() bool { return len(answersTo(a.Session, id)) == 1 })
	if record.Output != "private.example\n" || record.Session != a.Session.ID || !strings.Contains(string(record.Data), "kept") {
		t.Fatalf("%+v", record)
	}
	told := answersTo(a.Session, id)[0].Content
	if !strings.Contains(told, record.ID) || !strings.Contains(told, "wraith::TARGET") || strings.Contains(told, "kept") || strings.Contains(told, foreign.ID) || strings.Contains(told, `"ok":false`) {
		t.Fatalf("%s", told)
	}
}

// TestAJobThatCannotStartIsRefused tells the package why and leaves nothing behind.
func TestAJobThatCannotStartIsRefused(t *testing.T) {
	for options, want := range map[string]string{
		`{ command = "echo wraith:" .. ":NOBODY" }`:           "refused: ",
		`{ command = " " }`:                                   "a job needs a command",
		`{ command = "true", timeout_ms = 86400001 }`:         "timeout_ms must be",
		`{ command = "true", data = ("x"):rep(2048) }`:        "the data of a job exceeds",
		`{ command = "true", environment = { ["A="]="" }}`:    "invalid environment variable",
		`{ command = "true", id = "x" }`:                      "unknown jobs.start option",
		`{ command = "true", own = true, data = { a = 1 } }`:  "takes no share_output, data or writes",
		`{ command = "true", own = true, writes = { "/x" } }`: "takes no share_output, data or writes",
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
	if _, err := a.jobWork(query, nil); err == nil || !strings.Contains(err.Error(), "wait to be settled") {
		t.Fatal(err)
	}
	if err := a.forgetJob("starter", own); err != nil {
		t.Fatal(err)
	}
	if _, err := a.jobWork(query, nil); err != nil {
		t.Fatal(err)
	}
}

// TestATurnGoesOnBeforeItsJobHasEnded answers the call once with what the tool left for that, whatever makes the turn
// go on. the job runs on, and its package hears of the end beside the turn.
func TestATurnGoesOnBeforeItsJobHasEnded(t *testing.T) {
	const left = "started, more later"
	for name, c := range map[string]struct {
		meanwhile, want string
		act             func(*App) tea.Cmd
	}{
		"time":          {`{ text = "` + left + `", summary = "goes on", after_ms = 50 }`, left, nil},
		"/background":   {`{ text = "` + left + `" }`, left, func(a *App) tea.Cmd { return a.runCommand("background") }},
		"no words":      {"", "the call goes on as job", func(a *App) tea.Cmd { return a.runCommand("background") }},
		"shared output": {`{ text = "` + left + `" }`, left, func(a *App) tea.Cmd { return a.continueShared() }},
		"a prompt": {`{ text = "` + left + `" }`, left, func(a *App) tea.Cmd {
			a.Prompt.Set("and this")
			return a.submit()
		}},
		"/reload": {`{ text = "` + left + `" }`, left, func(a *App) tea.Cmd { return a.runCommand("reload") }},
	} {
		t.Run(name, func(t *testing.T) {
			sent := make(chan string, 32)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/chat") {
					sent <- r.URL.Path
					_, _ = io.WriteString(w, `{"done":true,"message":{"role":"assistant","content":"noted"}}`)
					return
				}
				_, _ = io.WriteString(w, `{"done":true,"capabilities":["completion","tools"],"model_info":{"family.context_length":32768}}`)
			}))
			t.Cleanup(server.Close)
			a, _ := gatedApp(t)
			loadPlugins(t, a, `wraith.config.setup({ host = "`+server.URL+`", auto_start = false })`+strings.Replace(worker, "{}, nil", "{}, "+cmp.Or(c.meanwhile, "nil"), 1))
			a.Client = a.providerClient(a.Config)
			signal, open := latch(t)
			cmd, id := makes(a, "work", `{"command":"echo on; `+signal+`; echo done"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := printing(ctx, a, loop); err != nil {
					return err
				}
				if err := settled(ctx, loop, func() bool {
					return c.meanwhile == "" || a.made() == nil || a.made().meanwhile.Text != ""
				}); err != nil {
					return err
				}
				if c.act != nil {
					loop(func() tea.Cmd { return c.act(a) })
				}
				if err := settled(ctx, loop, func() bool { return len(sent) == 1 && !a.busy }); err != nil {
					return err
				}
				if len(a.jobs.Snapshot()) != 1 {
					t.Error("the job did not go on")
				}
				open()
				return settled(ctx, loop, func() bool { return a.notice == "beside completed" })
			})
			if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, c.want) {
				t.Fatalf("%+v", told)
			}
			if records, err := a.history().List(); err != nil || len(records) != 1 || len(a.unsettled()) != 1 || len(sent) != 1 {
				t.Fatalf("%+v %d %v", records, len(sent), err)
			}
		})
	}
}

// TestADroppedCallStartsNoJob refuses what its tool still asks for, instead of running it for the conversation on
// screen.
func TestADroppedCallStartsNoJob(t *testing.T) {
	a, _ := working(t)
	makes(a, "work", `{"command":"true"}`)
	call := a.made()
	definition := call.prepared.definition
	query := plugin.WorkspaceQuery{ID: "lua.schedule.900", Kind: "jobs.start", Invocation: call.invocation, Owner: definition.Owner, Lease: definition.Lease, Options: plugin.WorkspaceOptions{Command: "true"}}
	if !workspaceQueryLive(a.plugins, query) {
		t.Fatal("the call was not out")
	}
	a.stopAgent("user")
	if a.startWorkspaceQuery(a.plugins, query) != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("a dropped call started a job")
	}
}

// TestAStopLeavesAJobTheTurnWentOnWithout ends only what the turn still waits for, also before the early answer is
// stored.
func TestAStopLeavesAJobTheTurnWentOnWithout(t *testing.T) {
	a, _ := working(t)
	signal, open := latch(t)
	cmd, _ := makes(a, "work", `{"command":"echo on; `+signal+`"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := printing(ctx, a, loop); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			job := a.jobs.Snapshot()[0].Record.ID
			if !a.waitsOn(job) || !a.goOn(a.made()) || a.waitsOn(job) {
				t.Error("the turn did not go on without the job")
			}
			a.stopAgent("user")
			return nil
		})
		open()
		return settled(ctx, loop, func() bool { return a.notice == "beside completed" })
	})
}

// TestAJobOfAnAgentsCallBelongsToTheAgent starts it in the conversation that made the call, not in the one on screen.
func TestAJobOfAnAgentsCallBelongsToTheAgent(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, worker)
	modelCalls(a, func(all string) string {
		if strings.Contains(all, "ended: one") {
			return "all done"
		}
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"work\",\"arguments\":{\"command\":\"echo one\"}}\n```"
	})
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		var report *conversationReport
		loop(func() tea.Cmd {
			_, cmd, err := a.startConversation(conversationSpec{Prompt: "go"}, func(r conversationReport) { report = &r })
			if err != nil {
				t.Error(err)
			}
			return cmd
		})
		if err := settled(ctx, loop, func() bool { return report != nil }); err != nil {
			return err
		}
		records, err := a.history().List()
		if err != nil || len(records) != 1 || records[0].Session != report.Session || report.Reply != "all done" {
			t.Errorf("%+v %+v %v", records, report, err)
		}
		return nil
	})
}

// TestACommandThatEndsAtOnceStillAnswersItsCall tells the tool the id of its job before any event names the job.
func TestACommandThatEndsAtOnceStillAnswersItsCall(t *testing.T) {
	for range 20 {
		a, sent := working(t)
		cmd, id := makes(a, "work", `{"command":"true"}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return len(sent) == 1 && !a.busy })
		})
		if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "ended:") {
			t.Fatalf("%+v", told)
		}
	}
}

// TestAPromptToAnAgentFollowsTheAnswerOfItsCall lets the agent go on without its job and drops no call.
func TestAPromptToAnAgentFollowsTheAnswerOfItsCall(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, worker)
	signal, open := latch(t)
	asks := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"work\",\"arguments\":{\"command\":\"echo on; " + signal + "\"}}\n```"
	modelCalls(a, func(all string) string {
		if strings.Contains(all, "and this") {
			return "all done"
		}
		return asks
	})
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		var c *conversation
		loop(func() (cmd tea.Cmd) {
			c, cmd, _ = a.startConversation(conversationSpec{Prompt: "go"}, func(conversationReport) {})
			return cmd
		})
		if err := printing(ctx, a, loop); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			cmd, err := a.sendConversation(c, "and this", false)
			if err != nil {
				t.Error(err)
			}
			return cmd
		})
		err := settled(ctx, loop, func() bool { return c.Session.Messages[len(c.Session.Messages)-1].Content == "all done" })
		open()
		roles := []string{}
		for _, m := range c.Session.Messages {
			roles = append(roles, m.Role)
		}
		if !slices.Equal(roles, []string{"user", "assistant", "notice", "user", "assistant"}) || !strings.Contains(c.Session.Messages[2].Content, "the call goes on as job") {
			t.Errorf("%v %+v", roles, c.Session.Messages)
		}
		return err
	})
}

// TestAJobACrashInterruptedReachesItsPackage brings it back when its conversation is opened again.
func TestAJobACrashInterruptedReachesItsPackage(t *testing.T) {
	a := pluginFixture(t, starter)
	record := runner.Record{ID: session.ID(), Owner: "starter", Session: a.Session.ID, Command: "true", Directory: "/", Shell: "/bin/sh", Status: "interrupted", ExitCode: -1, Started: time.Now(), Finished: time.Now()}
	if err := a.history().Save(record); err != nil {
		t.Fatal(err)
	}
	a.reconcileJobs()
	if kept := a.unsettled(); len(kept) != 1 || kept[0].Status != "interrupted" || len(a.due()) != 0 {
		t.Fatalf("%+v", kept)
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

// TestAPackageReadsOutputAsTheAssistantMay outside of any call: private values are references, what the user withheld
// and what belongs to another conversation stay unread, and only a shared job names the file with its output.
func TestAPackageReadsOutputAsTheAssistantMay(t *testing.T) {
	a := fixture(t)
	loadPlugins(t, a, `
wraith.commands.create("peek", function(ctx)
 local id, session = ctx.argument:match("^(%S+) (%S+)$")
 wraith.jobs.output({ id = id, session = session, shared = true }, function(read)
  wraith.jobs.get({ id = id }, function(job)
   local seen = read.data.ok and read.data.result.page.lines[1].text .. "|" .. read.data.result.record.command or read.data.error.code
   wraith.notify("seen " .. seen .. "|" .. (job.data.ok and tostring(job.data.result.output_file) or "none"))
  end)
 end)
end)
wraith.commands.create("alone", function() wraith.jobs.output({ id = string.rep("a", 24), shared = true }, function() end) end)`)
	a.environmentCommand("set TARGET=first.example", false)
	a.popup = nil
	shared, withheld, gone := ran(t, a, a.Session.ID, "echo at first.example", false), ran(t, a, a.Session.ID, "echo secret words", true), session.ID()
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		running := func(j runner.Job) bool { return j.Record.Finished.IsZero() }
		if err := settled(ctx, loop, func() bool { return !slices.ContainsFunc(a.jobs.Snapshot(), running) }); err != nil {
			return err
		}
		for _, c := range []struct{ id, session, want string }{
			{shared, a.Session.ID, "seen at wraith::TARGET|echo at wraith::TARGET|" + a.history().OutputPath(shared)},
			{withheld, a.Session.ID, "seen withheld|nil"},
			{shared, gone, "seen not_found|"},
		} {
			loop(func() tea.Cmd { return a.runCommand("peek " + c.id + " " + c.session) })
			if err := settled(ctx, loop, func() bool { return strings.HasPrefix(a.notice, c.want) }); err != nil {
				t.Errorf("%q is not %q", a.notice, c.want)
				return err
			}
		}
		loop(func() tea.Cmd { return a.runCommand("alone") })
		return settled(ctx, loop, func() bool { return strings.Contains(a.notice, "shared output is read for a session") })
	})
}

// TestAnEventAnswersACallWhileTheUserTypes: neither the answer nor the draft is lost.
func TestAnEventAnswersACallWhileTheUserTypes(t *testing.T) {
	a := askingApp(t, `
local waiting
wraith.tools.register("work", {
  description = "wait", inline = true, parameters = { type = "object" },
  run = function(ctx)
    waiting = wraith.invocation.defer(ctx.invocation.id, function() wraith.invocation.finish(ctx.invocation.id, "the answer") end)
    wraith.notify("it waits")
  end,
})
wraith.events.on("config_changed", function()
  wraith.invocation.resume(waiting)
  wraith.prompt.set("taken over")
end)`)
	call := asksAbout(t, a, "alpha")
	picks(t, a, a.conversation, "run")
	pump(t, a, "the call", func() bool { return a.notice == "it waits" })
	seen := modelCalls(a, func(string) string { return "noted" })

	reply, err := a.queuePluginData("", "config_changed", "", map[string]any{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Prompt.Set("typed meanwhile")
	plays(t, a, reply, "the answer", func() bool { return len(seen) == 1 && !a.busy })
	if answers := answersTo(a.Session, call); len(answers) != 1 || !strings.Contains(answers[0].Content, "the answer") || a.Prompt.String() != "typed meanwhile" {
		t.Fatalf("the call was told %+v and the draft is %q", answers, a.Prompt.String())
	}
}
