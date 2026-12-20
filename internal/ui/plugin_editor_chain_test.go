package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erdajt/wraith/internal/editor"
)

func TestNestedEditorCompletionOwnsItsCaller(t *testing.T) {
	for _, name := range []string{"saved", "cancelled", "failed", "stale", "reload", "unrelated", "restored input", "restored focus", "resize"} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, `
				wraith.commands.create("inner", function() wraith.action("editor.open") end)
				wraith.commands.create("outer", function() wraith.action("command.inner"); wraith.prompt.set("after") end)
			`)
			a.Prompt.Set("before")
			_, child := a.Update(a.runCommand("outer")())
			_, handoff := a.Update(child())
			if handoff == nil || !a.editing || a.editorFile == nil || len(a.editorDeferred) != 1 {
				t.Fatal("last child effect did not hold its caller for the editor")
			}
			f := a.editorFile
			if name != "cancelled" {
				if err := os.WriteFile(f.Path, []byte("saved"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result := editedMsg{Kind: "prompt", File: f}
			switch name {
			case "failed":
				result.Err = errors.New("editor failed")
			case "stale":
				a.Prompt.Set("new input")
			case "reload":
				a.plugins = nil
			case "restored input":
				a.Prompt.Set("temporary input")
				a.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
				a.Prompt.Set("before")
			case "restored focus":
				focus := a.focus
				a.focus = "chat"
				a.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
				a.focus = focus
			case "resize":
				a.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
			case "unrelated":
				other, err := editor.Prepare(a.Paths.Cache, ".md", "unrelated")
				if err != nil {
					t.Fatal(err)
				}
				_, next := a.Update(editedMsg{Kind: "prompt", File: other})
				if next != nil || !a.editing || a.editorFile != f || len(a.editorDeferred) != 1 || a.Prompt.String() != "before" {
					t.Fatal("unrelated editor completion consumed the active handoff")
				}
			}

			_, next := a.Update(result)
			for i := 0; next != nil && i < 4; i++ {
				_, next = a.Update(next())
			}
			want := "before"
			if name == "saved" || name == "unrelated" || name == "resize" {
				want = "after"
			} else if name == "stale" {
				want = "new input"
			}
			if next != nil || a.editing || a.Prompt.String() != want || len(a.editorDeferred) != 0 {
				t.Fatalf("draft=%q want=%q notice=%q", a.Prompt.String(), want, a.notice)
			}
			if name == "stale" || name == "reload" || name == "failed" || name == "restored input" || name == "restored focus" {
				if _, err := os.Stat(f.Path); err != nil {
					t.Fatalf("failed edit was not retained: %v", err)
				}
			}
			a.Prompt.Set("later input")
			a.Update(result)
			if a.Prompt.String() != "later input" {
				t.Fatal("duplicate editor completion reapplied an old edit")
			}
		})
	}
}

func TestNestedEditorStartupFailureStopsCaller(t *testing.T) {
	for _, name := range []string{"busy", "prepare"} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, `
				wraith.commands.create("inner", function() wraith.action("editor.open") end)
				wraith.commands.create("outer", function() wraith.action("command.inner"); wraith.prompt.set("after") end)
			`)
			a.Prompt.Set("before")
			_, child := a.Update(a.runCommand("outer")())
			if name == "busy" {
				a.busy = true
			} else {
				if err := os.MkdirAll(a.Paths.Cache, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(a.Paths.Cache, "edits"), []byte("occupied"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, next := a.Update(child())
			if next != nil || a.editing || a.Prompt.String() != "before" || len(a.editorDeferred) != 0 {
				t.Fatalf("failed startup resumed caller: %s", a.notice)
			}
			if name == "busy" && !strings.Contains(a.notice, "the editor · opens when this response is finished") {
				t.Fatalf("an editor that waits for the reply does not say so: %s", a.notice)
			}
		})
	}
}

func TestEditorTailCannotOutliveCloseOrReplacement(t *testing.T) {
	for _, state := range []string{"closed", "replacement"} {
		t.Run(state, func(t *testing.T) {
			a := pluginFixture(t, `wraith.commands.create("edit-tail", function() wraith.action("editor.open"); wraith.prompt.set("stale tail") end)`)
			a.Prompt.Set("before")
			a.Update(a.runCommand("edit-tail")())
			file := a.editorFile
			if file == nil {
				t.Fatal("plugin did not open its editor")
			}
			if err := os.WriteFile(file.Path, []byte("saved edit"), 0600); err != nil {
				t.Fatal(err)
			}
			_, next := a.Update(editedMsg{owner: a.conversation, Kind: "prompt", File: file})
			if next == nil || a.Prompt.String() != "saved edit" {
				t.Fatal("successful editor did not retain its continuation")
			}
			message := next()
			if state == "closed" {
				a.Close()
			} else {
				if a.edit("draft", "", "", -1) == nil {
					t.Fatal("replacement editor did not open")
				}
			}
			replacement, origin := a.editorFile, a.editorOrigin
			a.Update(message)
			a.Update(message)
			if a.Prompt.String() != "saved edit" || a.editorFile != replacement || state == "replacement" && (a.editorOrigin != origin || !a.editing) {
				t.Fatal("old tail changed input or consumed the replacement editor")
			}
			if state == "replacement" {
				if err := os.WriteFile(replacement.Path, []byte("replacement edit"), 0600); err != nil {
					t.Fatal(err)
				}
				a.Update(editedMsg{owner: a.conversation, Kind: "draft", File: replacement, SessionID: a.Session.ID, Input: a.Prompt, Draft: "saved edit"})
				if a.editing || a.Prompt.String() != "replacement edit" {
					t.Fatal("replacement editor could not complete after stale tail disposal")
				}
			}
		})
	}
}

func TestEditorTailReturnsToItsOriginalChild(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("edit-child", function() wraith.action("editor.open"); wraith.notify("child continuation") end)`)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
	child := asking(t, a, "scout")
	root := a.conversation
	a.Prompt.Set("root draft")
	cmd := a.within(child, func() tea.Cmd { return a.runCommand("edit-child") })
	message := cmd()
	a.within(child, func() tea.Cmd { _, next := a.Update(message); return next })
	file := a.editorFile
	if file == nil || a.editorOrigin.owner != child || a.shown != root {
		t.Fatal("child callback did not retain its editor ownership")
	}
	if err := os.WriteFile(file.Path, []byte("saved edit"), 0600); err != nil {
		t.Fatal(err)
	}
	rootNotice := root.notice
	_, next := a.Update(editedMsg{owner: child, Kind: "prompt", File: file})
	if next == nil {
		t.Fatalf("child editor lost its deferred callback: %s; root: %s", child.notice, root.notice)
	}
	a.Update(next())
	if child.notice != "child continuation" || root.notice != rootNotice || a.conversation != root || a.shown != root || a.Prompt.String() != "saved edit" {
		t.Fatal("child editor callback ran in the shown root instead")
	}
}
