package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// jobsPageApp attaches the distributed tasks package, page and strip, to an isolated ui fixture.
func jobsPageApp(t *testing.T, options string, lua ...string) *App {
	t.Helper()
	directory := os.Getenv("WRAITH_TASKS_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "tasks", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	a := pluginFixture(t, `wraith.plugins.load("wraith.tasks", `+options+`, { name = "tasks" })`+strings.Join(lua, ""), plugin.PackageRoot{Directory: directory, Namespaces: []string{"wraith.tasks"}})
	a.width, a.height = 120, 40
	return a
}

// pressing drives a package that is loaded: it types keys, runs commands and waits for what comes of them.
type pressing struct {
	t    *testing.T
	a    *App
	ctx  context.Context
	loop func(func() tea.Cmd)
}

func (p pressing) wait(what string, done func() bool) {
	p.t.Helper()
	if err := settled(p.ctx, p.loop, done); err != nil {
		p.t.Fatalf("%s: %v · notice %q · mode %s · text:\n%s", what, err, p.a.notice, p.a.inputMode(), readerText(p.a))
	}
}

// notice reads the notice inside the loop, which may write it at any time.
func (p pressing) notice() (text string) {
	p.loop(func() tea.Cmd { text = p.a.notice; return nil })
	return text
}

func (p pressing) keys(keys ...string) {
	for _, k := range keys {
		message := key(k)
		if letter, held := strings.CutPrefix(k, "ctrl+"); held {
			message = tea.KeyMsg{Type: tea.KeyType(letter[0] - 'a' + 1)}
		} else if letter, held := strings.CutPrefix(k, "alt+"); held {
			message = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(letter), Alt: true}
		} else if k == "enter" {
			message = tea.KeyMsg{Type: tea.KeyEnter}
		} else if k == "tab" {
			message = tea.KeyMsg{Type: tea.KeyTab}
		} else if k == "esc" {
			message = tea.KeyMsg{Type: tea.KeyEsc}
		}
		p.loop(func() tea.Cmd { _, cmd := p.a.Update(message); return cmd })
	}
}

func (p pressing) run(command string) { p.loop(func() tea.Cmd { return p.a.runCommand(command) }) }

// title is what stands on the frame of the page that has the keys.
func (p pressing) title() string {
	if view := p.a.focusedSurfaceView(); view != nil {
		return view.window.Title
	}
	return ""
}

// pressed runs steps in a real program around a workspace that has loaded its packages.
func pressed(t *testing.T, a *App, steps func(p pressing)) {
	t.Helper()
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		steps(pressing{t, a, ctx, loop})
		return nil
	}, strings.NewReader(""))
}

// TestThePageOfJobsListsFollowsAndStopsThem opens the jobs in one floating window, opens an output to follow it as it
// is written, in which every key of vim stays a motion, and stops the job under the cursor without leaving the page.
func TestThePageOfJobsListsFollowsAndStopsThem(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "printf 'first word'; sleep 30", Title: "scan the lab"})
	opened := filepath.Join(t.TempDir(), "opened")
	a.Config.Editor = []string{"sh", "-c", `cp "$1" "$0"`, opened}
	view := func() *surfaceView { return a.focusedSurfaceView() }
	pressed(t, a, func(p pressing) {
		p.run("jobs")
		p.wait("the page of jobs", func() bool { return strings.HasPrefix(readerText(a), "○ scan the lab  running ") })
		if index := a.plugins.Surfaces().Index(); len(index.Windows) != 1 || index.Windows[0].Kind != "float" || index.Windows[0].Position != "center" {
			t.Errorf("the page is not one window in the middle: %+v", index.Windows)
		}
		p.keys("f")
		p.wait("the output, followed", func() bool {
			return strings.HasSuffix(readerText(a), "\nstatus: running\n\nfirst word") && view().window.Follow && len(a.plugins.Surfaces().Index().Windows) == 1
		})
		if !strings.Contains(p.title(), "ctrl+x stop") || strings.Contains(p.title(), "share") {
			t.Errorf("a running job has the title %q", p.title())
		}
		p.keys("0")
		p.wait("a motion ends the following", func() bool { return !view().window.Follow })
		p.keys("f", "w")
		p.wait("f finds a letter", func() bool { b := view().reader.Buffer; return b.Text[b.Pos] == 'w' })
		p.keys("e")
		p.wait("e goes to the end of a word", func() bool { b := view().reader.Buffer; return b.Text[b.Pos] == 'd' && !a.editing })
		p.keys("ctrl+t")
		p.wait("ctrl+t follows again", func() bool { return view().window.Follow && a.notice == "following the output" })
		p.keys("q")
		p.wait("q closes", func() bool { return view() == nil })

		p.keys("alt+j")
		p.wait("the page of jobs again", func() bool { return strings.Contains(readerText(a), "scan the lab") })
		p.keys("x")
		p.wait("x stops the job and leaves the page open", func() bool { return strings.Contains(readerText(a), "✗ scan the lab  cancelled") })
		p.keys("j", "j", "e")
		p.wait("e opens the output in the editor", func() bool { _, err := os.Stat(opened); return err == nil && !a.editing })
		p.wait("the text of the editor is gone", func() bool {
			return !slices.ContainsFunc(a.plugins.Surfaces().Index().Buffers, func(b plugin.SurfaceBufferInfo) bool { return b.Name == "output" })
		})
	})
	if record, err := a.jobRecord(id); err != nil || record.Status != "cancelled" || record.StopCause != "user" {
		t.Fatalf("x did not stop the job for the user: %s by %q, %v", record.Status, record.StopCause, err)
	}
}

// TestTheUserSendsOnlyTheirOwnJobToTheBackground, not one an agent waits for.
func TestTheUserSendsOnlyTheirOwnJobToTheBackground(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	agent := &conversation{Session: session.New(a.Session.Model), Client: a.Client, generation: session.ID()}
	agent.Session.Parent = a.Session.ID
	a.background = map[string]*conversation{agent.Session.ID: agent}
	id := launched(t, a, runner.Record{Session: agent.Session.ID, Command: "sleep 30", Title: "scan the lab"})
	a.awaited[id] = time.Now().Add(time.Hour)
	pressed(t, a, func(p pressing) {
		p.run("jobs")
		p.wait("the agent's job", func() bool { return strings.Contains(readerText(a), "the assistant waits for it") })
		p.keys("b")
		p.wait("it stays", func() bool { return a.notice == "another conversation waits for that job: open it first" })
		p.keys("esc")
		p.wait("esc closes", func() bool { return a.focusedSurfaceView() == nil })
	})
	if _, waiting := a.awaited[id]; !waiting {
		t.Fatal("the agent's job went to the background")
	}
}

// TestThePageOfJobsStaysCurrent for a command that is over before anybody is told of it, and for another conversation.
func TestThePageOfJobsStaysCurrent(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`, `wraith.commands.create("leave", function() wraith.commands.run("clear") end, "leave")`)
	if err := a.history().Save(runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Command: "echo", Status: "completed", Finished: time.Now()}); err != nil {
		t.Fatal(err)
	}
	pressed(t, a, func(p pressing) {
		p.run("jobs")
		p.wait("the command of long ago", func() bool { return strings.Contains(readerText(a), "✓ echo  completed · exit 0") })
		p.run("leave")
		p.wait("the jobs of the new conversation", func() bool {
			return strings.HasPrefix(readerText(a), "nothing runs") && !strings.Contains(readerText(a), "echo")
		})
		p.loop(func() tea.Cmd {
			launched(t, a, runner.Record{Session: a.Session.ID, Command: "true", Title: "say nothing"})
			return nil
		})
		p.wait("the command that ended", func() bool { return strings.Contains(readerText(a), "✓ say nothing  completed · exit 0") })
	})
}

// TestAnOutputSaysHowItsJobEnded while it is on screen, stops it there, and hands it to the assistant once.
func TestAnOutputSaysHowItsJobEnded(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	modelCalls(a, func(string) string { return "noted" })
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "printf evidence; sleep 30"})
	pressed(t, a, func(p pressing) {
		p.run("history " + id[:8])
		p.wait("the output by the start of its id", func() bool { return strings.HasSuffix(readerText(a), "evidence") })
		p.keys("ctrl+g")
		p.wait("a running job is not shared", func() bool { return a.notice == "wait for the command to finish before sharing" })
		p.keys("ctrl+x")
		p.wait("the end is shown", func() bool {
			return strings.Contains(readerText(a), "\nstatus: cancelled · exit: ") && strings.HasSuffix(readerText(a), "evidence") && strings.Contains(p.title(), "ctrl+g share")
		})
		p.keys("ctrl+x")
		p.wait("an ended job is not stopped", func() bool { return a.notice == "that job has ended" })
		p.keys("ctrl+g")
		p.wait("the output is shared", func() bool { return len(a.Session.SharedRuns) == 1 && turnOver(a)() })
		p.keys("ctrl+g")
		p.wait("sharing it again says so", func() bool {
			return a.notice == "the assistant has this output already" && !strings.Contains(p.title(), "share")
		})
		p.keys("tab", "/clear", "ctrl+s")
		p.wait("another conversation closes the output", func() bool { return len(a.Session.SharedRuns) == 0 && len(a.plugins.Surfaces().Index().Windows) == 0 })
	})
}

// TestTheHistoryListsEveryCommand the newest first, of every conversation and directory, opens one from its row or by
// its id, and gives one to the editor.
func TestTheHistoryListsEveryCommand(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	opened := filepath.Join(t.TempDir(), "opened")
	a.Config.Editor = []string{"sh", "-c", `cp "$1" "$0"`, opened}
	ids := []string{}
	for i, command := range []string{"echo old\necho second", "echo elsewhere", "echo new"} {
		record := runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Command: command, Output: "output " + command[5:8], Status: "completed", Started: time.Date(2026, 3, 4, 5, 6+i, 0, 0, time.Local).UTC(), Finished: time.Now()}
		if i == 1 {
			record.Session, record.Directory = session.ID(), t.TempDir()
		}
		if err := a.history().Save(record); err != nil {
			t.Fatal(err)
		}
		written := time.Now().Add(time.Duration(i-10) * time.Minute)
		if err := os.Chtimes(filepath.Join(a.history().Root, record.ID+".json.gz"), written, written); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, record.ID)
	}
	pressed(t, a, func(p pressing) {
		p.run("history")
		p.wait("the list", func() bool {
			return readerText(a) == "echo new  mar 04 05:08 · completed · exit 0\necho elsewhere  mar 04 05:07 · completed · exit 0\necho old  mar 04 05:06 · completed · exit 0"
		})
		p.keys("j", "enter")
		p.wait("the second row", func() bool { return strings.HasSuffix(readerText(a), "\n\noutput els") })
		for _, step := range []struct{ command, notice string }{
			{"history 000000", "no job 000000"}, {"history abc", "no job abc"}, {"history " + ids[0] + " watch", "/history lists the commands · /history <id> opens one, add follow or edit"},
		} {
			p.run(step.command)
			p.wait(step.command, func() bool { return a.notice == step.notice })
		}
		p.run("history " + ids[0][:8])
		p.wait("a command of several lines", func() bool { return strings.HasPrefix(readerText(a), "$ echo old\necho second\n\ndirectory: ") })
		p.run("history " + ids[1][:10] + " edit")
		p.wait("the editor", func() bool { _, err := os.Stat(opened); return err == nil && !a.editing })
	})
	if text, err := os.ReadFile(opened); err != nil || !strings.HasPrefix(string(text), "$ echo elsewhere\n") || !strings.HasSuffix(string(text), "\n\noutput els") {
		t.Errorf("the editor was given %q, %v", text, err)
	}
}

// TestTheHistoryShowsTheTimeOfTheUser lists it again in a process of another time zone.
func TestTheHistoryShowsTheTimeOfTheUser(t *testing.T) {
	again := exec.Command(os.Args[0], "-test.run", "^TestTheHistoryListsEveryCommand$")
	again.Env = append(os.Environ(), "TZ=Asia/Kolkata")
	if output, err := again.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

// TestALongHistoryIsListed to its end with long commands, of which a row shows the start without control characters.
func TestALongHistoryIsListed(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	command := "\x1b[31mecho\a " + strings.Repeat("é long ", 190)
	for range 1002 {
		if err := a.history().Save(runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Command: command, Status: "completed", Started: time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local).UTC(), Finished: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	pressed(t, a, func(p pressing) {
		p.run("history")
		p.wait("a thousand rows", func() bool {
			return strings.Count(readerText(a), "\n") == 1000 && strings.HasSuffix(readerText(a), "\nolder commands open with /history <id>")
		})
		if row, _, _ := strings.Cut(readerText(a), "\n"); !strings.HasPrefix(row, "[31mecho é long é") || !strings.HasSuffix(row, "…  jan 01 00:00 · completed · exit 0") {
			t.Errorf("a row reads %q", row)
		}
	})
}

// TestAnIdThatFitsSeveralOpensNone and says so, and an output is offered for sharing unless this conversation has it.
func TestAnIdThatFitsSeveralOpensNone(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false }`)
	start := session.ID()[:8]
	ids := map[string]string{}
	for name, owner := range map[string]string{"elsewhere": session.ID(), "here": a.Session.ID} {
		ids[name] = start + session.ID()[8:]
		if err := a.history().Save(runner.Record{ID: ids[name], Session: owner, Directory: a.Directory, Command: "echo", Status: "completed", ShareOutput: true, Finished: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	pressed(t, a, func(p pressing) {
		p.run("history " + start)
		p.wait("two that fit", func() bool { return a.notice == "several jobs match "+start })
		p.run("history " + ids["elsewhere"])
		p.wait("shared with another conversation", func() bool { return strings.Contains(p.title(), "ctrl+g share") })
		p.run("history " + ids["here"])
		p.wait("shared with this one", func() bool { return p.title() == "output · ctrl+t follow · ctrl+o editor · q close" })
	})
}

// TestThePagesLeaveNothingBehind while a command prints: neither listing keeps its place, and the row of a command that
// is stopped says so. nothing asks about the commands of another wraith.
func TestThePagesLeaveNothingBehind(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false, output = { hints = false } }`)
	for range 60 {
		if err := a.history().Save(runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Command: "echo", Status: "completed", Finished: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.history().Save(runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Command: "\n\nof another wraith", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "while :; do echo more; sleep 0.02; done"})
	open := func() int {
		a.workspaceScans.mu.Lock()
		defer a.workspaceScans.mu.Unlock()
		return len(a.workspaceScans.entries)
	}
	pressed(t, a, func(p pressing) {
		p.run("jobs")
		p.wait("the page of jobs", func() bool { return strings.Contains(readerText(a), "✓ echo") })
		time.Sleep(500 * time.Millisecond)
		p.wait("no listing left", func() bool { return open() == 0 })
		p.keys("alt+j")
		p.run("history")
		p.wait("the history", func() bool {
			return strings.Count(readerText(a), "\n") == 61 && strings.Count(readerText(a), " · running\n") == 2 && strings.Contains(readerText(a), "\nof another wraith  ")
		})
		var drawn uint64
		p.loop(func() tea.Cmd { drawn = a.focusedSurfaceView().revision; return nil })
		time.Sleep(300 * time.Millisecond)
		p.wait("no row was drawn again", func() bool { return a.focusedSurfaceView().revision == drawn })
		p.keys("x")
		p.wait("the row says it ended", func() bool { return strings.Contains(readerText(a), " · cancelled · exit ") })
		p.keys("x")
		p.wait("it is not stopped twice", func() bool { return a.notice == "that job has ended" })
		p.run("history " + id)
		p.wait("no keys are named", func() bool { return p.title() == "output" })
	})
}

// TestKeysThatCannotBeUsedAreNamed in one notice: one that is no key, one that is taken, and one the output uses itself.
func TestKeysThatCannotBeUsedAreNamed(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false, list_key = "<a-J>", key = "alt+J", output = { follow = "ctrl+o", stop = "q", share = "ctrl+nothing" } }`)
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "printf evidence; sleep 30"})
	pressed(t, a, func(p pressing) {
		p.wait("the notice", func() bool {
			return a.notice == "packages.tasks.list_key is alt+J, the key of jobs_key: tasks uses alt+t"+
				" · packages.tasks.editor_key is ctrl+o, the key of follow_key: tasks uses none"+
				" · packages.tasks.stop_key is q, the key of the output itself: tasks uses ctrl+x"+
				" · packages.tasks.share_key is a key such as alt+j, and not ctrl+nothing: tasks uses ctrl+g"
		})
		p.run("history " + id)
		p.wait("the keys that are used", func() bool { return p.title() == "output · ctrl+o follow · ctrl+x stop · q close" })
		p.keys("ctrl+x")
		p.wait("the usual key to share", func() bool { return strings.Contains(p.title(), "ctrl+g share") })
	})
}

// TestAPageThatIsOffTakesNoKey from the one that is there.
func TestAPageThatIsOffTakesNoKey(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false, page = false, list_key = "alt+j" }`)
	pressed(t, a, func(p pressing) {
		p.keys("alt+j")
		p.wait("the task list", func() bool { return p.title() != "" && a.plugins.Surfaces().Index().Windows[0].Title == "tasks" })
	})
}

// TestTheKeysOfTheTasksPackageAreSettings takes them from the configuration, applies a change at once, and shows an
// output another package asks for.
func TestTheKeysOfTheTasksPackageAreSettings(t *testing.T) {
	a := jobsPageApp(t, `{ tools = false, strip = false, output = { stop = false } }`, `
wraith.commands.create("ask", function(ctx) wraith.events.emit("tasks.output", { id = ctx.argument }) end, "ask", { arguments = true })`, slowly("keymap.release"))
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "printf evidence; sleep 30"})
	pressed(t, a, func(p pressing) {
		p.wait("the first look at the settings", func() bool { return a.workspaceEvents.config != nil })
		p.run("slowly")
		p.wait("a slow machine", func() bool { return a.notice == "slowly" })
		p.run("set packages.tasks.jobs_key alt+u")
		p.run("set packages.tasks.follow_key ctrl+o")
		p.run("set packages.tasks.editor_key alt+o")
		p.wait("the settings", func() bool {
			return !a.keymaps.Lookup("prompt.insert", []string{"alt+j"}).Exact && a.keymaps.Lookup("prompt.insert", []string{"alt+u"}).Exact
		})
		p.keys("alt+u")
		p.wait("the page by its new key", func() bool { return strings.Contains(readerText(a), "printf evidence") })
		p.keys("alt+u")
		p.wait("the page closed", func() bool { return a.focusedSurfaceView() == nil })
		p.run("ask " + id)
		p.wait("the output another package asked for", func() bool { return strings.HasSuffix(readerText(a), "evidence") })
		if title := p.title(); title != "output · ctrl+o follow · alt+o editor · q close" {
			t.Errorf("the keys are named %q", title)
		}
		p.keys("ctrl+o")
		p.wait("the new key that follows", func() bool { return a.focusedSurfaceView().window.Follow })
		p.loop(func() tea.Cmd { a.cancelJob(id); return nil })
	})
}

func readerText(a *App) string {
	if reader := a.inputReader(); reader != nil {
		return reader.Buffer.String()
	}
	return ""
}

// TestARunningCommandIsNamedByItsShortId says the eight characters a job is known by, not the key it has on disk.
func TestARunningCommandIsNamedByItsShortId(t *testing.T) {
	a := fixture(t)
	runOwn(t, a, "sleep 30")
	id := a.activeRun.ID
	drain(t, a)
	if a.notice != "command running · "+id[:8] {
		t.Fatalf("the notice names the job as %q", a.notice)
	}
	a.cancelJob(id)
	finishJobs(t, a)
}
