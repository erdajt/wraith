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
)

// slowly has a command that makes the next use of one of the named functions take longer than an observer may, as on a
// busy machine: what an observer does itself is lost then, and what it leaves to a callback of its own is not.
func slowly(functions ...string) string {
	return `
local slow = false
wraith.commands.create("slowly", function() slow = true wraith.notify("slowly") end, "be slow once")
for _, name in ipairs({ "` + strings.Join(functions, `", "`) + `" }) do
	local group, call = name:match("^(.+)%.(.+)$")
	local works = wraith[group][call]
	wraith[group][call] = function(...)
		if slow then
			slow = false
			local over = os.clock() + 0.07
			while os.clock() < over do end
		end
		return works(...)
	end
end
`
}

// TestAChangedModeHoldsOnASlowMachine: what the header says is what decides.
func TestAChangedModeHoldsOnASlowMachine(t *testing.T) {
	a, _ := approving(t, "manual", "", slowly("gates.add"))
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.workspaceEvents.config != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			return tea.Sequence(a.runCommand("slowly"), a.runCommand("set packages.approval.mode auto"))
		})
		return settled(ctx, loop, func() bool {
			mode := a.statusValues["approval"]["mode"]
			return mode.Text == "AUTO"
		})
	})
}

// TestATaskListThatCannotBeReadStays as it is, for the user and for the assistant, until it is repaired.
func TestATaskListThatCannotBeReadStays(t *testing.T) {
	a := jobsPageApp(t, `{ page = false }`)
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	path := filepath.Join(a.Paths.Data, "todo", a.Session.ID+".json")
	saves := func(text string) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Error(err)
		}
	}
	saves(`{"items":[{"text":"step one","state":"pending"},]}`)

	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offered(a, "todo_write") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("todo add another") })
		if err := settled(ctx, loop, func() bool {
			return a.notice == "the task list cannot be read and stays as it is: repair or remove "+path
		}); err != nil {
			return err
		}
		text, _, err := asked(ctx, loop, a, "todo_write", `{"items":[{"text":"other","state":"active"}]}`)
		if err != nil || !strings.Contains(text, "cannot be read and stays as it is") {
			return errors.Join(err, errors.New(text))
		}
		if kept, _ := os.ReadFile(path); !strings.Contains(string(kept), "step one") {
			t.Errorf("the list is lost: %s", kept)
		}
		saves(`{"items":[{"text":"step one","state":"pending"}]}`)
		loop(func() tea.Cmd { return a.runCommand("todo add another") })
		if err := settled(ctx, loop, func() bool {
			kept, _ := os.ReadFile(path)
			return strings.Contains(string(kept), "step one") && strings.Contains(string(kept), "another")
		}); err != nil {
			return err
		}
		for range 28 {
			loop(func() tea.Cmd { return a.runCommand("todo add more") })
		}
		loop(func() tea.Cmd { return a.runCommand("todo add too much") })
		return settled(ctx, loop, func() bool { return a.notice == "the task list holds at most 30 items" })
	})
}

// TestTheEndOfAStoppedAgentsCommandIsTold in the agent's conversation, however late its package gets to it.
func TestTheEndOfAStoppedAgentsCommandIsTold(t *testing.T) {
	a := agentsApp(t, "{}", slowly("jobs.get")+`wraith.plugins.load("wraith.command", {}, { name = "command" })`, commandRoots(t)...)
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"run it"}`)
		scout := c.agent("scout").ID
		running := func() bool {
			return slices.ContainsFunc(a.jobs.Snapshot(), func(j runner.Job) bool { return j.Record.Session == scout && j.Record.Finished.IsZero() })
		}
		c.until("its command", running)
		c.loop(func() tea.Cmd { return a.runCommand("slowly") })
		c.loop(func() tea.Cmd { a.stopConversation(a.background[scout], byUser); return nil })
		c.until("the agent rests", func() bool { return a.background[scout] == nil })
		if told := holding(c.agent("scout"), "status: cancelled (stopped by the user)"); len(told) != 1 {
			t.Errorf("the end is told %d times: %s", len(told), spokenIn(c.agent("scout")))
		}
	})
}
