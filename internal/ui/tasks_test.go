package ui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// TestShippedTasksDrawWhatRunsAboveThePrompt drives the tasks package as it loads with no init.lua: the command
// a turn waits on is drawn with its title, its command and the key that hands it to the background; in the
// background it is no longer the user's to wait for, so the conversation gets its rows back while it still runs.
func TestShippedTasksDrawWhatRunsAboveThePrompt(t *testing.T) {
	for _, shape := range []struct{ name, configuration, backgrounded string }{
		{"as shipped", "", ""},
		{"a row for each in the background", `require("shroud").setup({ { "erdajt/tasks.wraith", opts = { strip = { background = "rows" } } } })`, `^○ scan the lab · \d+s$`},
		{"a count of those in the background", `require("shroud").setup({ { "erdajt/tasks.wraith", opts = { strip = { background = "count" } } } })`, `^○ 1 command in background · /jobs$`},
	} {
		t.Run(shape.name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 110, 40, "chat"
			a.Config.Tips = false
			ready := shipped(t, a, shape.configuration)
			requests(a)
			body := 0
			strip := func() string {
				region, _ := a.surfaceRegion("activity")
				return strings.Join(region.Lines, "\n")
			}
			var waited, backgrounded, screen string
			var activityRow int
			runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
				var id string
				if err = settled(ctx, loop, func() bool { _, ready := a.surfaceRegion("footer"); return ready }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					body = a.bodyHeight()
					return requestsTool(a, "request_command", requesting("sleep 30", `,"title":"scan the lab"`))
				})
				if err = choosing(ctx, loop, a, []string{"run"}); err != nil {
					return err
				}
				if err = settled(ctx, loop, func() bool { return strings.Contains(strip(), "scan the lab") }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					waited, screen, id = strip(), ansi.Strip(a.View()), a.jobs.Snapshot()[0].Record.ID
					activityRow = a.geometry().activityRow
					return a.key(tea.KeyMsg{Type: tea.KeyCtrlB})
				})
				if err = settled(ctx, loop, func() bool { return !strings.HasPrefix(strip(), "● ") }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					backgrounded = strip()
					if record, err := a.jobRecord(id); err != nil || !record.Finished.IsZero() {
						t.Errorf("the command did not carry on in the background: %+v %v", record.Status, err)
					}
					a.cancelJob(id)
					return nil
				})
				return settled(ctx, loop, func() bool { return a.geometry().activityRows == 0 && a.bodyHeight() == body })
			})
			if !regexp.MustCompile(`^● scan the lab · \d+s · ctrl\+b to run in background\n└ \$ sleep 30$`).MatchString(waited) {
				t.Fatalf("the waited command is not drawn with its title, command and key:\n%s", waited)
			}
			if rows := strings.Split(screen, "\n"); a.geometry().prompt.y != a.height-4 || !strings.HasPrefix(rows[activityRow+1], " └ $ sleep 30") || !strings.HasPrefix(rows[activityRow], " ● scan the lab · ") {
				t.Fatalf("the strip is not on screen above the prompt:\n%s", screen)
			}
			if !regexp.MustCompile(shape.backgrounded).MatchString(backgrounded) || shape.backgrounded == "" && backgrounded != "" {
				t.Fatalf("a command in the background is drawn as %q", backgrounded)
			}
		})
	}
}

// TestShippedTasksNameNoKeyWithTipsOff when the strip follows them, nor what runs for another conversation.
func TestShippedTasksNameNoKeyWithTipsOff(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 110, 40, "chat"
	a.Config.Tips = false
	ready := tasksReady(t, a, `{ strip = { hints = "tips", background = "rows" } }`, commandsBeside+`
wraith.events.on("jobs_changed", function(ctx) if #ctx.data.items == 2 then wraith.schedule(function() wraith.notify("2 jobs") end) end end)`, commandRoots(t)...)
	requests(a)
	waited, other := "", ""
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := stripRuns(ctx, loop, a, "sleep 30", "scan the lab"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return strings.Contains(stripText(a), "scan the lab") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			other = launched(t, a, runner.Record{Session: session.ID(), Command: "sleep 30", Title: "of another"})
			return nil
		})
		if err := settled(ctx, loop, func() bool { waited = stripText(a); return a.notice == "2 jobs" }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			for _, job := range a.jobs.Snapshot() {
				if job.Record.ID != other {
					a.cancelJob(job.Record.ID)
				}
			}
			return nil
		})
		return settled(ctx, loop, func() bool { return a.geometry().activityRows == 0 })
	})
	if !regexp.MustCompile(`^● scan the lab · \d+s\n└ \$ sleep 30$`).MatchString(waited) {
		t.Fatalf("the strip names a key though it follows tips that are off, or lost the command:\n%s", waited)
	}
}

// stripText is what the tasks package draws above the prompt.
func stripText(a *App) string {
	region, _ := a.surfaceRegion("activity")
	return strings.Join(region.Lines, "\n")
}

// stripRuns has the assistant request a command and the user run it.
func stripRuns(ctx context.Context, loop func(func() tea.Cmd), a *App, command, title string) error {
	if err := settled(ctx, loop, func() bool { return offered(a, "request_command") && offered(a, "task_output") && rested(a) }); err != nil {
		return fmt.Errorf("the turn before did not come to rest: %w", err)
	}
	loop(func() tea.Cmd {
		quiet(a)
		return requestsTool(a, "request_command", requesting(command, `,"title":"`+title+`"`))
	})
	return choosing(ctx, loop, a, []string{"run"})
}

// TestShippedTasksLeaveNothingOfACommandThatEndsAtOnce runs commands that end before the strip that announces them is on
// screen.
func TestShippedTasksLeaveNothingOfACommandThatEndsAtOnce(t *testing.T) {
	for _, part := range []string{"first", "second"} {
		t.Run(part, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 110, 40, "chat"
			ready := tasksReady(t, a, "{}", commandsBeside, commandRoots(t)...)
			requests(a)
			runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for range 3 {
					if err := stripRuns(ctx, loop, a, "true", "delete hi file"); err != nil {
						return err
					}
					if err := settled(ctx, loop, func() bool { return rested(a) && a.geometry().activityRows == 0 }); err != nil {
						return fmt.Errorf("a command that ended is still drawn: %q: %w", stripText(a), err)
					}
				}
				return nil
			})
		})
	}
}

// TestTheStripNamesWorkingAgents of the conversation on screen, until they rest.
func TestTheStripNamesWorkingAgents(t *testing.T) {
	a := agentsApp(t, "{}", `wraith.plugins.load("wraith.tasks", { tools = false }, { name = "tasks" })`, shippedRoot(t, "tasks", "WRAITH_TASKS_SOURCE", "wraith.tasks"))
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"check other ports","prompt":"take your time"}`)
		c.until("the agent is drawn", func() bool {
			return regexp.MustCompile(`^○ agent · check other ports · \d+s$`).MatchString(stripText(a))
		})
		scout := c.agent("check other ports").ID
		c.loop(func() tea.Cmd { return a.watch(scout) })
		c.until("the agent's own view has none", func() bool { return stripText(a) == "" })
		c.loop(func() tea.Cmd { return a.watch("") })
		c.until("the agent is drawn again", func() bool { return strings.Contains(stripText(a), "check other ports") })
		c.calls("agent_stop", `{"to":"check other ports"}`)
		c.until("the rows are given back", func() bool { return stripText(a) == "" })
	})
}
