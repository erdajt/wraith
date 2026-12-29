package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestFileChangeEditor(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
		pending, retained  bool
	}{
		{"unchanged", `test "$(cat "$1")" = draft`, "original", true, false},
		{"newline save", `printf 'draft\n' > "$1"`, "original", true, false},
		{"edited", `printf 'final\n' > "$1"`, "final\n", false, false},
		{"reverted", `printf original > "$1"`, "original", false, false},
		{"failed", `printf recovery > "$1"; exit 1`, "original", true, true},
		{"oversize", `head -c 1048577 /dev/zero > "$1"`, "original", true, true},
		{"stale", `printf external > "$2"; printf recovery > "$1"`, "external", false, true},
		{"replaced target", `rm "$2"; mkdir "$2"; printf recovery > "$1"`, "", false, true},
		{"write denied", `chmod u-w "$(dirname "$2")"; printf recovery > "$1"`, "original", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "write denied" && os.Geteuid() == 0 {
				t.Skip("root bypasses directory write permissions")
			}
			a, _ := changing(t, "manual")
			t.Cleanup(func() { os.Chmod(a.Directory, 0700) })
			file := filepath.Join(a.Directory, "notes.py")
			if err := os.WriteFile(file, []byte("original"), 0640); err != nil {
				t.Fatal(err)
			}
			script := `target=$1; shift; case "$1" in *.py) ;; *) exit 2;; esac; ` + strings.ReplaceAll(tc.script, `"$2"`, `"$target"`)
			a.Config.Editor = []string{"sh", "-c", script, "editor", file}
			var parent *menu
			var temp string
			runWorkspace(t, a, put(a, "notes.py", "draft"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := offeredChange(ctx, loop, a); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					parent = a.popup
					choose(t, parent, "edit")
					parent.Query = "edit"
					_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
					if a.editorFile != nil {
						temp = a.editorFile.Path
					}
					return cmd
				})
				if err := settled(ctx, loop, func() bool { return !a.editing && !a.busy && a.pendingFileEdit == nil && a.historyWork == nil }); err != nil {
					return err
				}
				if tc.name == "edited" {
					data, err := os.ReadFile(file)
					if err != nil || string(data) != tc.want {
						return errors.New("editor did not publish the approved replacement before undo")
					}
					loop(func() tea.Cmd { return a.runCommand("undo") })
					return settled(ctx, loop, func() bool { return a.historyWork == nil })
				}
				return nil
			}, strings.NewReader(""))
			if temp == "" {
				t.Fatal("the selected menu item did not launch the editor")
			}
			if tc.pending && (a.popup != parent || parent.Query != "edit" || parent.Items[parent.Index].Value != "edit" || a.offered() == nil) {
				t.Fatalf("original permission was lost: %s", a.notice)
			}
			if !tc.pending && (a.popup != nil || a.offered() != nil || len(answers(a)) != 1) {
				t.Fatalf("change was not settled once: %s", a.notice)
			}
			want := tc.want
			if tc.name == "edited" {
				want = "original"
			}
			if data, _ := os.ReadFile(file); string(data) != want {
				t.Fatalf("file holds %q, want %q", data, want)
			}
			_, err := os.Stat(temp)
			if (err == nil) != tc.retained || tc.retained && tc.pending && !strings.Contains(a.notice, "edit retained at ") {
				t.Fatalf("recovery retained=%t: %s (%v)", tc.retained, a.notice, err)
			}
			if tc.retained {
				want := "recovery"
				if tc.name == "oversize" {
					want = strings.Repeat("\x00", changeLimit+1)
				}
				if data, err := os.ReadFile(temp); err != nil || string(data) != want {
					t.Fatalf("recovery text changed: %d bytes, %v", len(data), err)
				}
			}
			if tc.name == "edited" {
				info, _ := os.Stat(file)
				if info.Mode().Perm() != 0640 || !strings.Contains(answers(a)[0].Content, "the user changed your text") {
					t.Fatal("edited write lost permissions or assistant feedback")
				}
			}
		})
	}
}

func TestWaitingFileEnterAndStaleEditor(t *testing.T) {
	a, _ := changing(t, "blocks")
	a.Config.Editor = []string{"sh", "-c", "exit 0"}
	runWorkspace(t, a, put(a, "new.py", "draft"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.quiet() }); err != nil {
			return err
		}
		var old editedMsg
		loop(func() tea.Cmd {
			a.focus, a.chatCursor, a.follow = "chat", -1, true
			a.chatKey(tea.KeyMsg{Type: tea.KeyEnter})
			if !a.editing || a.editorFile == nil {
				t.Fatal("Enter did not prepare the waiting file editor")
			}
			old = editedMsg{owner: a.conversation, Kind: "change", File: a.editorFile, Call: a.made(), Change: a.offered()}
			if err := os.WriteFile(old.File.Path, []byte("saved text"), 0600); err != nil {
				t.Fatal(err)
			}
			a.stopAgent("cancel")
			_, cmd := a.Update(old)
			return cmd
		})
		loop(func() tea.Cmd { return put(a, "other.py", "another") })
		if err := settled(ctx, loop, func() bool { return a.quiet() }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.openRow()
			parent := a.popup
			a.Update(old)
			if a.popup != parent || a.offered() == nil || a.offered().Content != "another" {
				t.Fatal("old callback affected replacement request")
			}
			a.Config.Editor = nil
			choose(t, parent, "edit")
			a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
			if a.popup != parent || a.editing || !strings.Contains(a.notice, "editor is empty") {
				t.Fatal("startup failure lost original question")
			}
			return nil
		})
		if data, err := os.ReadFile(old.File.Path); err != nil || string(data) != "saved text" {
			return errors.New("canceled editor lost saved text")
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(a.Directory, "new.py")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("canceled editor wrote its file")
	}
}

func TestDeferredFileEditorKeepsItsOwnerAndPermission(t *testing.T) {
	for _, state := range []string{"unchanged", "changed owner", "left permission"} {
		t.Run(state, func(t *testing.T) {
			a, _ := changing(t, "manual")
			a.Config.Editor = []string{"sh", "-c", "exit 0"}
			replies(a, func(string) string {
				return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"put\",\"arguments\":{\"path\":\"new.py\",\"content\":\"draft\"}}\n```"
			})
			a.Prompt.Set("draft on screen")
			c, first, err := a.startConversation(conversationSpec{Prompt: "write", Label: "scout"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return c.held != nil }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					a.runCommand("pending")
					parent := c.popup
					choose(t, parent, "edit")
					a.busy = true
					a.Update(tea.KeyMsg{Type: tea.KeyEnter})
					if a.editing || c.popup != parent || len(a.deferred) != 1 {
						t.Error("deferred edit lost its pending permission")
					}
					var preview *menu
					switch state {
					case "left permission":
						a.within(c, func() tea.Cmd { return a.changeAction("view") })
						preview = c.popup
					case "changed owner":
						c.generation = "replacement turn"
					}
					a.busy = false
					a.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
					if len(a.deferred) != 0 {
						t.Error("deferred edit was not settled")
					}
					if state == "unchanged" {
						if !a.editing || a.editorFile == nil {
							t.Error("valid deferred edit did not launch")
							return nil
						}
						a.Update(editedMsg{owner: c, Kind: "change", File: a.editorFile, Call: c.made(), Change: c.made().result.change, Parent: parent})
						if c.popup != parent || a.popup != nil {
							t.Error("editor returned to the wrong owner or permission")
						}
					} else if a.editing || a.editorFile != nil {
						t.Error("stale deferred editor launched")
					}
					if state == "left permission" && (c.popup != preview || c.made() == nil) {
						t.Error("deferred edit replaced the current viewer")
					}
					if state == "changed owner" && (c.made() != nil || c.popup != nil) {
						t.Error("stale owning call was not reconciled")
					}
					return nil
				})
				return nil
			})
		})
	}
}

func TestInvalidatedChangeEditorRetainsItsQuestionOrRecovery(t *testing.T) {
	for _, state := range []string{"draft", "closed"} {
		t.Run(state, func(t *testing.T) {
			a, seen := changing(t, "manual")
			a.Config.Editor = []string{"sh", "-c", "exit 0"}
			runWorkspace(t, a, put(a, "notes.py", "proposed"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return offeredChange(ctx, loop, a)
			})
			parent, call, change := a.popup, a.made(), a.offered()
			a.changeAction("edit")
			file := a.editorFile
			if file == nil {
				t.Fatal("file permission did not open the editor")
			}
			if err := os.WriteFile(file.Path, []byte("saved edit"), 0600); err != nil {
				t.Fatal(err)
			}
			if state == "closed" {
				a.Close()
			} else {
				a.Prompt.Set("newer input")
			}
			a.Update(editedMsg{owner: a.conversation, Kind: "change", File: file, Call: call, Change: change, Parent: parent})
			if a.editing || a.editorFile != nil || len(seen) != 0 || len(answers(a)) != 0 {
				t.Fatal("invalid editor applied a change or retained terminal ownership")
			}
			if _, err := os.Stat(filepath.Join(a.Directory, "notes.py")); !os.IsNotExist(err) {
				t.Fatal("invalid editor wrote its proposed file")
			}
			if data, err := os.ReadFile(file.Path); err != nil || string(data) != "saved edit" {
				t.Fatal("invalid editor lost its saved recovery text")
			}
			if state == "draft" && (a.popup != parent || a.made() != call || a.offered() != change || a.Prompt.String() != "newer input") {
				t.Fatal("invalid editor orphaned its unchanged permission")
			}
			if state == "closed" && a.popup != nil {
				t.Fatal("closed workspace reopened a permission")
			}
		})
	}
}
