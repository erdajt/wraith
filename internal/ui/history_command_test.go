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
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// writing starts a command as a job of a package that names the file it writes. captureReady delivers how far it comes.
func writing(t *testing.T, a *App, command, file string, shared bool) runner.Record {
	t.Helper()
	work, err := a.jobWork(plugin.WorkspaceQuery{Options: plugin.WorkspaceOptions{Command: command, Writes: []string{file}, ShareOutput: shared}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	work.wanted = func() bool { return true }
	work.started = func() tea.Cmd { return nil }
	work.unstarted = func(bool, error) tea.Cmd { return nil }
	a.reading = true
	a.captureCommand(work)
	return work.record
}

// writer is a conversation in a directory of its own, in which nothing goes on by itself.
func writer(t *testing.T) *App {
	t.Helper()
	a := fixture(t)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.reading, a.loading = true, true
	return a
}

// TestErrorsAboutACommandKeepPrivateValuesOut covers the status line after a result that could not be read, and the
// report of a conversation that ended with one.
func TestErrorsAboutACommandKeepPrivateValuesOut(t *testing.T) {
	private := func(value string) variables.Snapshot {
		return variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: value}}, nil)
	}

	a := writer(t)
	a.environmentCommand("set TARGET=new.example", false)
	a.popup = nil
	writing(t, a, "printf x > new.example.txt; rm new.example.txt; mkdir new.example.txt", "new.example.txt", true)
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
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
			ready, err := captureReady(ctx, a, loop)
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

	a = fixture(t)
	replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "look"})
	a.within(c, func() tea.Cmd {
		a.Variables = private("new.example")
		a.finish("failed", "no answer from new.example")
		return nil
	})
	if text := reported(c).Notice; !strings.Contains(text, "no answer from wraith::TARGET") {
		t.Errorf("the report: %q", text)
	}
}

func TestCapturedCommandKeepsOriginalPrivacyAndSession(t *testing.T) {
	for _, scenario := range []string{"shared", "hidden", "unreadable", "replaced session"} {
		t.Run(scenario, func(t *testing.T) {
			const secret = "original-private-sentinel"
			a := writer(t)
			a.generation = session.ID()
			a.environmentCommand("set TOKEN="+secret, false)
			original := a.Session.ID
			generation := a.generation
			writing(t, a, "printf wraith::TOKEN > wraith::TOKEN.txt", "wraith::TOKEN.txt", scenario != "hidden")
			var id string
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for range 2 {
					ready, err := captureReady(ctx, a, loop)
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
				ready, err := captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					cmd := a.finishHistory(ready)
					if scenario == "unreadable" {
						a.reconcileJobs()
						a.reconcileJobs()
						if a.recoveredRuns[id] || !slices.ContainsFunc(a.unsettled(), func(r runner.Record) bool { return r.ID == id }) {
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
		})
	}
}
