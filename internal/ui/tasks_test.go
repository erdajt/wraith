package ui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// TestShippedTasksDrawWhatRunsAboveThePrompt drives the tasks package as it loads with no init.lua: the command
// a turn waits on is drawn with its title, its command and the key that hands it to the background; in the
// background it keeps one row; and the conversation gets its rows back when the command ends.
func TestShippedTasksDrawWhatRunsAboveThePrompt(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 110, 40, "chat"
	ready := shipped(t, a, "")
	requests(a)
	body := a.bodyHeight()
	strip := func() string {
		region, _ := a.surfaceRegion("activity")
		return strings.Join(region.Lines, "\n")
	}
	var waited, backgrounded, screen string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		var id string
		loop(func() tea.Cmd {
			a.approve(proposal{Command: "sleep 30", Title: "scan the lab", Continue: true})
			id = a.proposal.launch.ID
			return a.runApproved()
		})
		if err = settled(ctx, loop, func() bool { return strings.Contains(strip(), "scan the lab") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			waited, screen = strip(), ansi.Strip(a.View())
			return a.key(tea.KeyMsg{Type: tea.KeyCtrlB})
		})
		if err = settled(ctx, loop, func() bool { return strings.HasPrefix(strip(), "○ ") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			backgrounded = strip()
			a.cancelJob(id)
			return nil
		})
		return settled(ctx, loop, func() bool { return a.activityHeight() == 0 && a.bodyHeight() == body })
	})
	if !regexp.MustCompile(`^● scan the lab · \d+s · ctrl\+b to run in background\n└ \$ sleep 30$`).MatchString(waited) {
		t.Fatalf("the waited command is not drawn with its title, command and key:\n%s", waited)
	}
	if rows := strings.Split(screen, "\n"); !strings.HasPrefix(rows[a.promptTop()], "╭─ prompt") || !strings.HasPrefix(rows[a.promptTop()-1], " └ $ sleep 30") || !strings.HasPrefix(rows[a.promptTop()-2], " ● scan the lab · ") {
		t.Fatalf("the strip is not on screen above the prompt:\n%s", screen)
	}
	if !regexp.MustCompile(`^○ scan the lab · \d+s$`).MatchString(backgrounded) {
		t.Fatalf("the background command does not keep one row:\n%s", backgrounded)
	}
}
