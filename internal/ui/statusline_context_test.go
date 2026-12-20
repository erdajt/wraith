package ui

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
	"github.com/erdajt/wraith/internal/variables"
)

func TestStatuslineLatestPromptFollowsShownWork(t *testing.T) {
	a := statuslineApp(t, `{ logos = false }`)
	a.width, a.height = 100, 30
	a.Session.Messages = []session.Message{{Role: "user", Content: "inspect\nwraith::TARGET"}, {Role: "assistant", Content: strings.Repeat("answer\n", 50)}}
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	a.Prompt.Set("keep draft")
	told(t, a)
	idle, ok := a.surfaceRegion("context")
	if !ok || len(idle.Lines) != 0 || a.geometry().contextRow != -1 {
		t.Fatal("idle statusline did not retain an empty context owner")
	}
	a.busy, a.agentStopped = true, false
	told(t, a)
	active, _ := a.surfaceRegion("context")
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if active.ID != idle.ID || active.Lines[0] != " › inspect wraith::TARGET" || strings.Contains(rows[1], "private.example") || active.Links[0].Argument != workspaceMessageID(a.Session, 0) || !strings.HasPrefix(rows[26], "┌") || !strings.HasPrefix(rows[27], "│keep draft") || !strings.Contains(rows[29], "INSERT") {
		t.Fatal("working statusline lost source, ownership, privacy or prompt placement")
	}
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 4, 1)
	regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 4, 1)
	a.View()
	if a.follow || !a.jumpHold || a.selected != 0 || a.chatCursor != 0 || a.offset != 0 || a.rows[0].Message != 0 || a.rows[0].Section != "header" || a.Prompt.String() != "keep draft" {
		t.Fatal("statusline click did not reach exact source with draft retained")
	}
	for _, state := range []string{"approval", "stopped", "idle"} {
		a.busy, a.agentStopped, a.held = true, false, nil
		switch state {
		case "approval":
			a.held = &question{}
		case "stopped":
			a.agentStopped = true
		case "idle":
			a.busy = false
		}
		told(t, a)
		current, _ := a.surfaceRegion("context")
		if current.ID != idle.ID || len(current.Lines) != 0 || len(current.Links) != 0 || a.geometry().contextRow != -1 {
			t.Fatalf("context persisted or changed owner during %s", state)
		}
	}

	replies(a, func(string) string { return "finished" })
	root := a.shown
	child := begin(t, a, conversationSpec{Prompt: "child task", Label: "scout"})
	admitted(t, a, child)
	a.watch(child.Session.ID)
	told(t, a)
	current, _ := a.surfaceRegion("context")
	if len(current.Links) != 1 || current.Links[0].Argument != workspaceMessageID(child.Session, 0) || current.Lines[0] != " › child task" {
		t.Fatal("statusline context did not follow watched child")
	}
	ended(t, a, child)
	a.watch(root.Session.ID)
	told(t, a)
	if a.geometry().contextRow != -1 {
		t.Fatal("returning to idle root retained child context")
	}
}

func TestStatuslineLatestPromptOptionsValidateBeforeReplacingLayout(t *testing.T) {
	a := statuslineFixture(t, `local setup = require("wraith.statusline").setup
local options =
	{ logos = false, latest_prompt = { label = "task: ", width = 4, style = { foreground = "#010203", bold = true } } }
setup(options)
options.latest_prompt.label = "mutated"
options.latest_prompt.style.foreground = "unknown"
wraith.commands.create("bad-context", function()
	for _, invalid in ipairs({
		{ label = string.rep("x", 65) },
		{ label = string.rep("\255", 22) },
		{ label = 3 },
		{ style = { foreground = "unknown" } },
		{ width = 0 },
		{ width = 1.5 },
		{ width = 1025 },
		{ style = { bold = 1 } },
		{ unknown = true },
	}) do
		assert(not pcall(setup, { latest_prompt = invalid }))
	end
end)
wraith.commands.create("context-off", function()
	setup({ logos = false, latest_prompt = false })
end)
wraith.commands.create("context-normalize", function()
	setup({ logos = false, latest_prompt = { label = "\255\n\0" } })
end)
wraith.commands.create("context-empty", function()
	setup({ logos = false, latest_prompt = { label = "", width = 1 } })
end)`)
	a.busy, a.agentStopped = true, false
	a.Session.Messages = []session.Message{{Role: "user", Content: "界éxyz"}}
	told(t, a)
	context, _ := a.surfaceRegion("context")
	header, _ := a.surfaceRegion("header")
	foot, _ := a.surfaceRegion("footer")
	if context.Lines[0] != "task: 界é…" || context.Spans[0].Style.Foreground != "#010203" || !context.Spans[0].Style.Bold {
		t.Fatalf("custom options lost Unicode width, style or detached ownership: %+v", context)
	}
	screen := terminal.NewScreen(a.width, 1, 0)
	screen.Feed([]byte(strings.Split(a.View(), "\n")[1]))
	cell := screen.Cells[0][6]
	if context.Spans[0].Start.Column != 0 || context.Spans[0].End.Column != 10 || context.Links[0].Start != 0 || context.Links[0].End != 10 || cell.Text != "界" || cell.Style.FG != "38;2;1;2;3" || !cell.Style.Bold {
		t.Fatal("custom context lost exact rune endpoints or rendered Unicode style")
	}

	applyPluginEvents(t, a, a.runCommand("bad-context"))
	a.Session.Messages[0].Content = "new value"
	told(t, a)
	current, _ := a.surfaceRegion("context")
	currentHeader, _ := a.surfaceRegion("header")
	currentFooter, _ := a.surfaceRegion("footer")
	if current.ID != context.ID || currentHeader.ID != header.ID || currentFooter.ID != foot.ID || current.Lines[0] != "task: new…" {
		t.Fatal("rejected setup damaged previous handles or later redraw options")
	}
	a.Session.Messages[0].Content = strings.Repeat("x", 1100) + "a"
	told(t, a)
	before, _ := a.surfaceRegion("context")
	a.Session.Messages[0].Content = strings.Repeat("x", 1100) + "b"
	told(t, a)
	after, _ := a.surfaceRegion("context")
	if before.Lines[0] != after.Lines[0] || before.Revision == after.Revision || before.Links[0].Argument == after.Links[0].Argument || after.Links[0].Argument != workspaceMessageID(a.Session, 0) {
		t.Fatal("unchanged preview retained a stale exact source link")
	}
	a.Session.Messages[0].Content = "new value"
	told(t, a)

	listeners := len(a.plugins.Manifest().Listeners["status_changed"])
	applyPluginEvents(t, a, a.runCommand("context-off"))
	if current, _ := a.surfaceRegion("context"); len(current.Lines) != 0 || a.geometry().contextRow != -1 || !a.Config.Appearance.LatestUser {
		t.Fatal("disabled plugin context did not suppress native fallback independently")
	}
	applyPluginEvents(t, a, a.runCommand("context-normalize"))
	current, _ = a.surfaceRegion("context")
	if !utf8.ValidString(current.Lines[0]) || current.Lines[0] != "� new value" {
		t.Fatalf("label was not normalized before publication: %q", current.Lines)
	}
	a.Session.Messages[0].Content = ""
	told(t, a)
	applyPluginEvents(t, a, a.runCommand("context-empty"))
	current, _ = a.surfaceRegion("context")
	if current.Lines[0] != "…" || len(current.Links) != 1 || current.Links[0].End != 1 || len(a.plugins.Manifest().Listeners["status_changed"]) != listeners {
		t.Fatal("empty source, width one or repeated setup lost the clickable row")
	}
}

func TestStatuslineLatestPromptRequiresHostCapabilities(t *testing.T) {
	for _, capability := range []string{"latest_user", "context_region", "region_links", "decoder"} {
		t.Run(capability, func(t *testing.T) {
			setup := fmt.Sprintf("wraith.capabilities.%s = false", capability)
			if capability == "decoder" {
				setup = "wraith.ui.decode = nil"
			}
			a := statuslineApp(t, `{ logos = false }`, setup)
			told(t, a)
			if _, ok := a.surfaceRegion("context"); ok {
				t.Fatal("old host received an unsupported context region")
			}
			if _, ok := a.surfaceRegion("footer"); !ok {
				t.Fatal("old host lost its existing footer")
			}
		})
	}
}
