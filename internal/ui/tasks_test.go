package ui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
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
				return settled(ctx, loop, func() bool { return a.activityHeight() == 0 && a.bodyHeight() == body })
			})
			if !regexp.MustCompile(`^● scan the lab · \d+s · ctrl\+b to run in background\n└ \$ sleep 30$`).MatchString(waited) {
				t.Fatalf("the waited command is not drawn with its title, command and key:\n%s", waited)
			}
			if rows := strings.Split(screen, "\n"); a.promptTop() != a.height-4 || !strings.HasPrefix(rows[activityRow+1], " └ $ sleep 30") || !strings.HasPrefix(rows[activityRow], " ● scan the lab · ") {
				t.Fatalf("the strip is not on screen above the prompt:\n%s", screen)
			}
			if !regexp.MustCompile(shape.backgrounded).MatchString(backgrounded) || shape.backgrounded == "" && backgrounded != "" {
				t.Fatalf("a command in the background is drawn as %q", backgrounded)
			}
		})
	}
}

// TestShippedTasksLeaveNothingOfACommandThatEndsAtOnce runs commands that end before the strip that announces
// them is on screen, and names no key when it follows the user's tips and they are off.
func TestShippedTasksLeaveNothingOfACommandThatEndsAtOnce(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 110, 40, "chat"
	a.Config.Tips = false
	ready := shipped(t, a, `require("shroud").setup({ { "erdajt/tasks.wraith", opts = { strip = { hints = "tips" } } } })`)
	requests(a)
	strip := func() string {
		region, _ := a.surfaceRegion("activity")
		return strings.Join(region.Lines, "\n")
	}
	var waited string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if err = settled(ctx, loop, func() bool { return offered(a, "request_command") && offered(a, "task_output") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			return requestsTool(a, "request_command", requesting("sleep 30", `,"title":"scan the lab"`))
		})
		if err = choosing(ctx, loop, a, []string{"run"}); err != nil {
			return err
		}
		if err = settled(ctx, loop, func() bool { return strings.Contains(strip(), "scan the lab") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			waited = strip()
			a.cancelJob(a.jobs.Snapshot()[0].Record.ID)
			return nil
		})
		if err = settled(ctx, loop, func() bool { return a.activityHeight() == 0 }); err != nil {
			return err
		}
		for range 6 {
			if err = settled(ctx, loop, func() bool { return rested(a) }); err != nil {
				return fmt.Errorf("the turn before did not come to rest: %w", err)
			}
			loop(func() tea.Cmd {
				quiet(a)
				return requestsTool(a, "request_command", requesting("true", `,"title":"delete hi file"`))
			})
			if err = choosing(ctx, loop, a, []string{"run"}); err != nil {
				return err
			}
			if err = settled(ctx, loop, func() bool { return rested(a) }); err != nil {
				return err
			}
			if err = settled(ctx, loop, func() bool { return a.activityHeight() == 0 }); err != nil {
				return fmt.Errorf("a command that ended is still drawn: %q: %w", strip(), err)
			}
		}
		return nil
	})
	if !regexp.MustCompile(`^● scan the lab · \d+s\n└ \$ sleep 30$`).MatchString(waited) {
		t.Fatalf("the strip names a key though it follows tips that are off, or lost the command:\n%s", waited)
	}
}
