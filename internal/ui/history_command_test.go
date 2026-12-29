package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func capturedCommandFixture(t *testing.T, command string, source ...string) *App {
	t.Helper()
	var a *App
	if len(source) > 0 {
		a = pluginFixture(t, source[0])
	} else {
		a = fixture(t)
	}
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.Config.Execution.Mode, a.Config.Execution.AutoShare = "blocks", "on"
	a.reading, a.loading = true, true
	if cmd := a.approve(proposal{Command: command, Background: true, Notify: true}); cmd != nil {
		a.Update(cmd())
	}
	if a.proposal == nil || a.popup == nil || a.popup.Kind != "approval" {
		t.Fatal("command did not reach its actual approval")
	}
	return a
}

func TestCapturedCommandHoldsLaunchAndDelivery(t *testing.T) {
	a := capturedCommandFixture(t, "printf changed > notes.txt; exit 3")
	original := a.proposal.launch.ID
	first, handled := a.startCapturedCommand(*a.proposal, 16<<20, 128)
	if !handled {
		t.Fatal("named output bypassed capture")
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for range 2 {
			ready, err := captureReady(ctx, a)
			if err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(a.Directory, "notes.txt")); !errors.Is(err, os.ErrNotExist) {
				return errors.New("command ran before guard authorization")
			}
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		if err := settled(ctx, loop, func() bool {
			jobs := a.jobs.Snapshot()
			return len(jobs) == 1 && !jobs[0].Record.Finished.IsZero()
		}); err != nil {
			return err
		}
		var problem error
		loop(func() tea.Cmd {
			a.drainJobs()
			if len(a.pendingRuns) != 0 || len(a.wrote) != 0 || len(a.jobs.Snapshot()) != 1 || a.historyWork != nil {
				problem = errors.New("finished job escaped before capture settlement")
			}
			return a.startCapturedJob()
		})
		if problem != nil {
			return problem
		}
		ready, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			cmd := a.finishHistory(ready)
			a.finishHistory(ready)
			a.startCapturedJob()
			if len(a.pendingRuns) != 1 || len(a.wrote[original]) != 1 || len(a.jobs.Snapshot()) != 0 || len(a.capturedJobs) != 0 || a.historyWork != nil {
				problem = errors.New("durable terminal result was not staged exactly once")
			}
			return cmd
		})
		return problem
	})

	history, err := a.Store.FileHistory(a.Session.ID)
	saved, saveErr := a.Store.Load(a.Session.ID)
	if err != nil || saveErr != nil || len(history.Records) != 1 || history.Records[0].Action != original || history.Records[0].Status != "settled" || saved.FileHistory != a.Session.ID || a.pendingRuns[original].ExitCode != 3 {
		t.Fatalf("command lost durable identity or nonzero-exit effects: %+v %v/%v", history, err, saveErr)
	}
}

// TestErrorsAboutACommandKeepPrivateValuesOut covers the status line after a start that failed and after a result that
// could not be read, and the report of a conversation that ended with one.
func TestErrorsAboutACommandKeepPrivateValuesOut(t *testing.T) {
	private := func(value string) variables.Snapshot {
		return variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: value}}, nil)
	}

	a := capturedCommandFixture(t, "printf x > new.example.txt; rm new.example.txt; mkdir new.example.txt")
	a.Variables = private("new.example")
	a.proposal.Variables = a.Variables
	first, _ := a.startCapturedCommand(*a.proposal, 16<<20, 128)
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for step := range 3 {
			if step == 2 {
				if err := settled(ctx, loop, func() bool {
					jobs := a.jobs.Snapshot()
					return len(jobs) == 1 && !jobs[0].Record.Finished.IsZero()
				}); err != nil {
					return err
				}
				loop(a.startCapturedJob)
			}
			ready, err := captureReady(ctx, a)
			if err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return nil
	})
	if !strings.Contains(a.notice, "wraith::TARGET.txt is not a regular file") || strings.Contains(a.notice, "new.example") {
		t.Errorf("the result could not be read: %q", a.notice)
	}

	for launch, start := range map[string]func(*App){
		"command launch: ": func(a *App) { a.launchApproved(*a.proposal) },
		"tool launch: ":    func(a *App) { a.runExtension(*a.proposal) },
	} {
		a, _ := approvalApp(t, "")
		name := map[string]string{"command launch: ": "request_command", "tool launch: ": "inspect"}[launch]
		makes(a, name, askedCalls[name])
		a.proposal.settle = nil
		a.jobs.Close()
		a.Variables = private("manager is closed")
		start(a)
		if !strings.HasPrefix(a.notice, launch) || !strings.Contains(a.notice, "wraith::TARGET") {
			t.Errorf("%s: %q", launch, a.notice)
		}
	}

	a = fixture(t)
	replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "look"})
	a.within(c, func() tea.Cmd {
		a.Variables = private("new.example")
		a.finish("failed", "no answer from new.example")
		return nil
	})
	if text := reports[c].text(); !strings.Contains(text, "no answer from wraith::TARGET") {
		t.Errorf("the report: %q", text)
	}
}

func TestCapturedCommandCancelsUnstartedAttempt(t *testing.T) {
	for _, cause := range []string{"baseline", "proposal", "privacy", "policy", "closed manager", "stopped"} {
		t.Run(cause, func(t *testing.T) {
			a := capturedCommandFixture(t, "printf changed > notes.txt", `
local hook = wraith.hooks.add("before_command", function(ctx) return {command=ctx.command} end)
wraith.commands.create("removehook", function() wraith.hooks.remove(hook) end)`)
			path := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
				t.Fatal(err)
			}
			original := a.proposal.launch.ID
			a.proposal.Continue, a.agentStopped = cause == "stopped", false
			asked := session.Call{ID: "one", Name: "request_command"}
			if cause == "stopped" {
				a.proposal.answers, a.calls = asked, []*pendingCall{{Call: session.Call{ID: "two", Name: "request_command"}}}
				a.Session.Add(session.Message{Role: "assistant", Call: &asked})
			}
			if cause == "closed manager" {
				a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "STATE", Value: "manager is closed"}}, nil)
				a.proposal.Variables = a.Variables
			}
			first, _ := a.startCapturedCommand(*a.proposal, 16<<20, 128)
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					switch cause {
					case "stopped":
						a.interrupt()
					case "baseline":
						err = os.WriteFile(path, []byte("external"), 0600)
					case "proposal":
						a.declineCommand()
					case "privacy":
						a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: "new binding"}}, nil)
					case "policy":
						applyPluginEvents(t, a, a.callPlugin(a.pluginManifest.Commands[0].Callback, "", ""))
						if len(a.pluginManifest.Hooks) != 0 {
							err = errors.New("actual hook removal did not reach the workspace")
						}
					case "closed manager":
						a.jobs.Close()
					}
					return a.finishHistory(ready)
				})
				if err != nil {
					return err
				}
				for {
					ready, err = captureReady(ctx, a)
					if err != nil {
						return err
					}
					done := false
					loop(func() tea.Cmd {
						cmd := a.finishHistory(ready)
						done = a.historyWork == nil
						return cmd
					})
					if done {
						return nil
					}
				}
			})
			history, err := a.Store.FileHistory(a.Session.ID)
			data, readErr := os.ReadFile(path)
			want := "before"
			if cause == "baseline" {
				want = "external"
			}
			if cause == "closed manager" && a.notice != "command did not start: command wraith::STATE" {
				t.Fatalf("the status line shows a private value: %q", a.notice)
			}
			if err != nil || readErr != nil || string(data) != want || len(history.Records) != 1 || history.Records[0].Status != "cancelled" || history.Records[0].Action != original || len(a.jobs.Snapshot()) != 0 || len(a.capturedJobs) != 0 {
				t.Fatalf("unstarted command changed files or lost cancellation: %+v %q %v/%v", history, data, err, readErr)
			}
			told := 0
			for _, m := range a.Session.Messages {
				if strings.Contains(m.Content, "the turn was stopped first") {
					told++
				}
				if m.Role == "notice" && (m.Call != nil) != strings.Contains(m.Content, "the turn was stopped first") {
					t.Fatalf("the wrong notice answers the command: %+v", m)
				}
			}
			if told != map[bool]int{true: 1}[cause == "stopped"] {
				t.Fatalf("a command stopped before it started is told about %d times", told)
			}
			if cause != "closed manager" {
				return
			}

			if a.proposal == nil || a.proposal.launch.ID == original || a.proposal.Resolved != "printf changed > notes.txt" {
				t.Fatal("explicit reapproval did not get a new attempt")
			}
			newID := a.proposal.launch.ID
			a.jobs = runner.NewManager(a.history(), a.Config.Execution.MaxJobs)
			first, _ = a.startCapturedCommand(*a.proposal, 16<<20, 128)
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for range 2 {
					ready, err := captureReady(ctx, a)
					if err != nil {
						return err
					}
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				if err := settled(ctx, loop, func() bool {
					jobs := a.jobs.Snapshot()
					return len(jobs) == 1 && !jobs[0].Record.Finished.IsZero()
				}); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.startCapturedJob() })
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.finishHistory(ready) })
				return nil
			})
			history, err = a.Store.FileHistory(a.Session.ID)
			if err != nil || len(history.Records) != 2 || history.Records[0].Action != original || history.Records[0].Status != "cancelled" || history.Records[1].Action != newID || history.Records[1].Status != "settled" {
				t.Fatal("new explicit attempt reused its cancelled predecessor")
			}
		})
	}
}

func TestCapturedCommandZeroAndUnsupportedOutputs(t *testing.T) {
	for _, command := range []string{"printf ordinary", "printf blocked > ../outside.txt"} {
		t.Run(command, func(t *testing.T) {
			a := capturedCommandFixture(t, command)
			first, handled := a.startCapturedCommand(*a.proposal, 16<<20, 128)
			if !strings.Contains(command, ">") {
				if handled || first != nil || a.historyWork != nil {
					t.Fatal("zero-output command consumed file history")
				}
				a.launchApproved(*a.proposal)
				a.jobs.Close()
				if jobs := a.jobs.Snapshot(); len(jobs) != 1 || jobs[0].Record.Command != command {
					t.Fatal("ordinary command could not fall through to its existing launch")
				}
				return
			}
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.finishHistory(ready) })
				return nil
			})
			if !handled || a.historyWork != nil || len(a.jobs.Snapshot()) != 0 || !strings.Contains(a.notice, "parent traversal") {
				t.Fatal("unsupported named output escaped capture refusal")
			}
		})
	}
}

func TestCapturedCommandKeepsOriginalPrivacyAndSession(t *testing.T) {
	for _, scenario := range []string{"shared", "hidden", "unreadable", "replaced session"} {
		t.Run(scenario, func(t *testing.T) {
			const secret = "original-private-sentinel"
			a := capturedCommandFixture(t, "printf placeholder")
			a.environmentCommand("set TOKEN="+secret, false)
			a.approve(proposal{Command: "printf wraith::TOKEN > wraith::TOKEN.txt", Background: true, Notify: true, HideOutput: scenario == "hidden"})
			original := a.Session.ID
			generation := a.generation
			first, _ := a.startCapturedCommand(*a.proposal, 16<<20, 128)
			var id string
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for range 2 {
					ready, err := captureReady(ctx, a)
					if err != nil {
						return err
					}
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				if err := settled(ctx, loop, func() bool {
					jobs := a.jobs.Snapshot()
					if len(jobs) == 1 && !jobs[0].Record.Finished.IsZero() {
						id = jobs[0].Record.ID
						return true
					}
					return false
				}); err != nil {
					return err
				}

				var problem error
				loop(func() tea.Cmd {
					if scenario == "replaced session" {
						replacement := session.New(a.Session.Model)
						replacement.Directory = a.Directory
						if problem = a.Store.Save(replacement); problem != nil {
							return nil
						}
						a.resume(replacement.ID)
						if a.Session.ID != replacement.ID {
							problem = errors.New("actual resume did not replace the root session")
							return nil
						}
					}
					if scenario == "replaced session" || scenario == "unreadable" {
						path := filepath.Join(a.Directory, secret+".txt")
						if problem = os.Remove(path); problem == nil {
							problem = os.Mkdir(path, 0700)
						}
					}
					a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: "new-private-value"}}, nil)
					a.generation = session.ID()
					a.notice = "new context notice"
					return a.startCapturedJob()
				})
				if problem != nil {
					return problem
				}
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					cmd := a.finishHistory(ready)
					if scenario == "unreadable" {
						a.reconcileJobs()
						a.reconcileJobs()
						candidate, _, _ := a.undelivered()
						if a.recoveredRuns[id] || !slices.Contains(candidate.DeliveredRuns, id) {
							problem = errors.New("reconciliation reclassified a settled live command as restarted ambiguity")
						}
					}
					rows := a.writeRows(id)
					if scenario == "shared" {
						if len(rows) != 1 || rows[0].Evidence.Target != filepath.Join(a.Directory, secret+".txt") {
							problem = errors.New("shared row lost original local editing target")
						} else if e := rows[0].Evidence; strings.Contains(e.Title+e.Output+e.Diff, secret) || !strings.Contains(e.Title+e.Diff, "wraith::TOKEN") {
							problem = errors.New("captured path or diff lost original privacy")
						}
					} else if len(rows) != 0 {
						problem = errors.New("hidden or unobservable output produced file rows")
					}
					if scenario == "replaced session" && (a.notice != "new context notice" || a.pendingRuns[id].Session != original || a.Session.FileHistory != "") {
						problem = errors.New("old terminal result was redirected to replacement session")
					}
					return cmd
				})
				return problem
			})
			history, err := a.Store.FileHistory(original)
			want := "settled"
			if scenario == "replaced session" || scenario == "unreadable" {
				want = "uncertain"
			}
			if err != nil || len(history.Records) != 1 || history.Records[0].Writer != original || history.Records[0].Generation != generation || history.Records[0].Status != want || a.historyWork != nil {
				t.Fatalf("original command authority lost: %+v %v", history, err)
			}
			if scenario == "unreadable" {
				a.loading = false
				if !a.storeDeliveries() {
					t.Fatal("live command evidence did not save")
				}
				saved, err := a.Store.Load(original)
				if err != nil || !slices.Equal(saved.DeliveredRuns, []string{id}) {
					t.Fatalf("live uncertain observation withheld the actual command result: %v", err)
				}
			}
		})
	}
}
