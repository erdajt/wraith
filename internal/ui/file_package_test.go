package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// filing is a conversation in the middle of a turn, in a mode and a directory of its own, whose assistant has the shipped
// file tools and whose calls the shipped approval decides on.
func filing(t *testing.T, mode string) *App {
	t.Helper()
	if os.Getenv("WRAITH_QUILL_SOURCE") == "" || os.Getenv("WRAITH_APPROVAL_SOURCE") == "" {
		t.Skip("WRAITH_QUILL_SOURCE and WRAITH_APPROVAL_SOURCE name no packages")
	}
	a := pluginFixture(t, fmt.Sprintf(`
wraith.plugins.load("quill", {}, { name = "quill" })
wraith.plugins.load("wraith.approval", { mode = %q }, { name = "approval" })`, mode),
		plugin.PackageRoot{Directory: os.Getenv("WRAITH_QUILL_SOURCE"), Namespaces: []string{"quill"}},
		plugin.PackageRoot{Directory: os.Getenv("WRAITH_APPROVAL_SOURCE"), Namespaces: []string{"wraith.approval"}})
	a.gates, a.returns = nil, nil
	a.Config.Context, a.Info.ContextWindow = 1<<20, 1<<20
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory, a.Session.Directory = a.Directory, a.Directory
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.environmentCommand("set TARGET=private.example", false)
	a.popup, a.width, a.height = nil, 120, 40
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	return a
}

// TestWhatTheUserDecidesOnIsWhatHappensToAFile asks about readings and changes before the assistant is told anything and
// before anything is written, and keeps to what the question showed.
func TestWhatTheUserDecidesOnIsWhatHappensToAFile(t *testing.T) {
	const before = "one\ntwo private.example\n"
	edit := `{"path":"notes.txt","old_string":"one","new_string":"1"}`
	long := strings.Repeat("a line of the new file\n", 9000)
	for name, c := range map[string]struct {
		mode, tool, arguments string
		steps                 []string
		during                string
		told, holds           string
	}{
		"a reading":               {tool: "read", arguments: `{"path":"notes.txt"}`, steps: []string{"allow"}, told: "1\tone\n2\ttwo wraith::TARGET"},
		"a reading rejected":      {tool: "read", arguments: `{"path":"notes.txt"}`, steps: []string{"reject"}, told: "the user declined the read of notes.txt"},
		"changed while it waits":  {tool: "read", arguments: `{"path":"notes.txt"}`, steps: []string{"allow"}, during: "another\n", told: "1\tone", holds: "another\n"},
		"a reading of nothing":    {tool: "read", arguments: `{"path":"gone.txt"}`, steps: []string{"allow"}, told: "there is no gone.txt"},
		"a reading in auto":       {mode: "auto", tool: "read", arguments: `{"path":"notes.txt"}`, told: "1\tone"},
		"a change":                {tool: "edit", arguments: edit, steps: []string{"apply ? +1"}, told: "replaced 1 place", holds: "1\ntwo private.example\n"},
		"a change rejected":       {tool: "edit", arguments: edit, steps: []string{"reject"}, told: "the user declined the change to notes.txt"},
		"a change edited":         {tool: "edit", arguments: edit, steps: []string{"edit = mine"}, told: "the user", holds: "mine\n"},
		"a change to another":     {tool: "edit", arguments: edit, steps: []string{"apply"}, during: "another\n", told: "changed while the change waited: read it again", holds: "another\n"},
		"a change with a value":   {tool: "edit", arguments: `{"path":"notes.txt","old_string":"two wraith::TARGET","new_string":"wraith::TARGET"}`, steps: []string{"apply ? private.example"}, told: "wraith::TARGET", holds: "one\nprivate.example\n"},
		"a change that is none":   {tool: "edit", arguments: `{"path":"notes.txt","old_string":"three","new_string":"3"}`, told: "old_string is not in notes.txt"},
		"a change in auto":        {mode: "auto", tool: "edit", arguments: edit, told: "replaced 1 place", holds: "1\ntwo private.example\n"},
		"a change outside":        {mode: "auto", tool: "write", arguments: `{"path":"../new.txt","content":"x"}`, steps: []string{"reject ? outside the working directory"}, told: "declined"},
		"a long file":             {tool: "write", arguments: `{"path":"new.txt","content":"` + strings.ReplaceAll(long, "\n", `\n`) + `"}`, steps: []string{"apply ? only the start of the change"}, told: "created new.txt with 9000 lines"},
		"a file not read":         {tool: "write", arguments: `{"path":"notes.txt","content":"x"}`, told: "read it first"},
		"a private place of ours": {tool: "read", arguments: `{"path":"CONFIG/config.yaml"}`, told: "not read"},
	} {
		t.Run(name, func(t *testing.T) {
			a := filing(t, map[bool]string{true: "manual", false: c.mode}[c.mode == ""])
			path := keep(t, a, "notes.txt", before)
			id := ""
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				loop(func() (cmd tea.Cmd) {
					cmd, id = makes(a, c.tool, strings.ReplaceAll(c.arguments, "CONFIG", a.Paths.Config))
					return cmd
				})
				if len(c.steps) > 0 {
					if err := settled(ctx, loop, func() bool { return a.asking() != nil }); err != nil {
						return err
					}
					if len(answersTo(a.Session, id)) != 0 || c.holds != "" && read(t, path) != before {
						return fmt.Errorf("something happened before the user decided")
					}
				}
				if c.during != "" {
					keep(t, a, "notes.txt", c.during)
				}
				if err := choosing(ctx, loop, a, c.steps); err != nil {
					return err
				}
				return settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
			}, strings.NewReader(""))

			if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, c.told) || strings.Contains(told, "private.example") {
				t.Errorf("the assistant is told %q", told)
			}
			want := before
			if c.holds != "" {
				want = c.holds
			}
			if held := read(t, path); held != want {
				t.Errorf("the file holds %q", held)
			}
			if c.tool == "write" && strings.HasPrefix(c.told, "created") {
				if read(t, filepath.Join(a.Directory, "new.txt")) != long {
					t.Error("the new file is not what the assistant wrote")
				}
			}
		})
	}
}

// TestTheRowOfAChangeOpensTheEditor in blocks mode, and what the user saves there is written. /pending asks instead.
func TestTheRowOfAChangeOpensTheEditor(t *testing.T) {
	for _, asks := range []bool{false, true} {
		a := filing(t, "blocks")
		path := keep(t, a, "notes.txt", "one\ntwo\n")
		a.Config.Editor = writes("mine")
		cmd, id := makes(a, "edit", `{"path":"notes.txt","old_string":"one","new_string":"1"}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return a.held != nil }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				a.focus, a.chatCursor = "chat", 0
				lines := a.transcript(a.chatWidth())
				for lines[a.chatCursor].Section != "waiting" {
					a.chatCursor++
				}
				if row := ansi.Strip(lines[a.chatCursor].Text); !strings.Contains(row, "edit notes.txt · +1 −1") {
					t.Errorf("the row says %q", row)
				}
				if asks {
					return a.runCommand("pending")
				}
				return presses(a, "enter")
			})
			if asks {
				return settled(ctx, loop, func() bool { return a.opened("file change · notes.txt") })
			}
			return settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
		}, strings.NewReader(""))
		if want := map[bool]string{false: "mine\n", true: "one\ntwo\n"}[asks]; read(t, path) != want {
			t.Errorf("asks %t: the file holds %q", asks, read(t, path))
		}
	}
}

// read is what a file holds.
func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
