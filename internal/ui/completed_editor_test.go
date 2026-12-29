package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestCompletedFileRowEditsOriginalCurrentFile(t *testing.T) {
	a, seen := changing(t, "auto")
	original := filepath.Join(a.Directory, "unregistered-private-directory")
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	a.Config.Terminal.Directory = original
	file := filepath.Join(original, "notes.py")
	if err := os.WriteFile(file, []byte("before"), 0640); err != nil {
		t.Fatal(err)
	}
	var count int
	runWorkspace(t, a, put(a, "notes.py", "assistant text"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "wrote notes.py"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil {
				t.Fatal(err)
			}
			a.Session = saved
			a.Config.Terminal.Directory = t.TempDir()
			if err := os.WriteFile(filepath.Join(a.runDirectory(), "notes.py"), []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("current text"), 0640); err != nil {
				t.Fatal(err)
			}
			a.Config.Editor = []string{"sh", "-c", `case "$1" in *.py) ;; *) exit 2;; esac; test "$(cat "$1")" = 'current text' || exit 3; printf 'private edited contents\n' > "$1"`, "editor"}
			count = len(a.Session.Messages)
			for row, line := range a.transcript(a.chatWidth()) {
				if line.Message >= 0 && line.Message < count {
					if e := a.Session.Messages[line.Message].Evidence; e != nil && e.Target == file {
						a.focus, a.follow, a.chatCursor = "chat", false, row
						_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyEnter})
						if !a.editing {
							t.Fatalf("completed row did not open editor: %s", a.notice)
						}
						return cmd
					}
				}
			}
			t.Fatal("no completed file row")
			return nil
		})
		if err := settled(ctx, loop, func() bool { return !a.editing && a.historyWork == nil && a.pendingFileEdit == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if a.busy || len(a.Session.Messages) != count+1 || !strings.Contains(a.Session.Messages[count].Content, "read the files") {
				t.Fatal("historical edit did not produce exactly one notice without a model call")
			}
			select {
			case <-seen:
				t.Fatal("historical edit called the model")
			default:
			}
			return a.startChat()
		})
		select {
		case request := <-seen:
			if strings.Contains(request, "unregistered-private-directory") || strings.Contains(request, "private edited contents") || !strings.Contains(request, "read the files") {
				t.Fatalf("next request lost notice or shared private editing data: %s", request)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := settled(ctx, loop, func() bool { return !a.busy }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("undo") })
		return settled(ctx, loop, func() bool { return a.historyWork == nil })
	}, strings.NewReader(""))
	if data, err := os.ReadFile(file); err != nil || string(data) != "private edited contents\n" {
		t.Fatalf("original target: %q, %v", data, err)
	}
	if data, _ := os.ReadFile(filepath.Join(a.runDirectory(), "notes.py")); string(data) != "unrelated" {
		t.Fatal("editor wrote the current directory instead of original target")
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatal("historical edit lost file mode")
	}
	history, historyErr := a.Store.FileHistory(a.Session.ID)
	if historyErr != nil || len(history.Records) != 2 || history.Records[1].Kind != "editor" || history.Records[1].Status != "invalidated" {
		t.Fatalf("historical edit lost its durable barrier: %+v, %v", history, historyErr)
	}
	if data, _ := os.ReadFile(file); string(data) != "private edited contents\n" {
		t.Fatal("assistant undo overwrote the user's edit")
	}
}

func TestCompletedFileEditorFailureAndOwnership(t *testing.T) {
	for _, state := range []string{"unchanged", "newline", "stale", "redirected", "redirected during edit", "missing", "legacy", "replaced session"} {
		t.Run(state, func(t *testing.T) {
			var a *App
			var seen <-chan string
			if state == "newline" {
				a, seen = changing(t, "auto")
			} else {
				a = fixture(t)
			}
			a.Config.Editor = []string{"sh", "-c", "exit 0"}
			dir := filepath.Join(t.TempDir(), "location")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "notes.txt")
			if err := os.WriteFile(file, []byte("current"), 0640); err != nil {
				t.Fatal(err)
			}
			e := &session.Evidence{Target: file, Diff: "-old\n+current", Title: "changed notes.txt"}
			a.Session.Messages = []session.Message{e.Message()}
			a.focus, a.follow, a.chatCursor = "chat", false, 0
			if state == "missing" || state == "redirected" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				if state == "redirected" {
					if err := os.Symlink(t.TempDir(), file); err != nil {
						t.Fatal(err)
					}
				}
			}
			if state == "legacy" {
				e.Target = ""
				a.Session.Messages[0] = e.Message()
			}
			if state != "unchanged" {
				script := `target=$1; shift; printf 'current\n' > "$1"`
				if state == "stale" {
					script += `; printf external > "$target"`
				}
				if state == "redirected during edit" {
					script += `; dir=$(dirname "$target"); mv "$dir" "$dir-moved"; mkdir "$dir-other"; cp "$dir-moved/notes.txt" "$dir-other/notes.txt"; ln -s "$dir-other" "$dir"`
				}
				a.Config.Editor = []string{"sh", "-c", script, "editor", file}
			}
			var cmd tea.Cmd
			if state == "newline" {
				a.Config.Terminal.Directory = dir
				cmd = put(a, "notes.txt", `current\n`)
			} else {
				cmd = a.chatKey(tea.KeyMsg{Type: tea.KeyEnter})
			}
			if state == "missing" || state == "redirected" || state == "legacy" {
				if a.editing || a.editorFile != nil || a.notice == "" {
					t.Fatalf("unavailable original file launched editor: %s", a.notice)
				}
				return
			}
			if a.editorFile == nil && state != "newline" {
				t.Fatalf("editor did not prepare: %s", a.notice)
			}
			f := a.editorFile
			want := "current"
			if state == "newline" {
				want = "current\n"
			}
			if state == "stale" {
				want = "external"
			}
			if state == "replaced session" {
				a.Session.ID = session.ID()
			}
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if state == "newline" {
					if err := sent(ctx, seen, "wrote notes.txt"); err != nil {
						return err
					}
					if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
						return err
					}
					if err := os.WriteFile(file, []byte("current"), 0640); err != nil {
						return err
					}
					loop(func() tea.Cmd {
						a.Session.Messages = []session.Message{e.Message()}
						a.focus, a.follow, a.chatCursor = "chat", false, 0
						cmd := a.chatKey(tea.KeyMsg{Type: tea.KeyEnter})
						f = a.editorFile
						return cmd
					})
				}
				if err := settled(ctx, loop, func() bool { return !a.editing && a.historyWork == nil && a.pendingFileEdit == nil }); err != nil {
					return err
				}
				if state == "newline" {
					loop(func() tea.Cmd { return a.runCommand("undo") })
					return settled(ctx, loop, func() bool { return a.historyWork == nil })
				}
				return nil
			}, strings.NewReader(""))
			if f == nil {
				t.Fatal("completed row did not prepare its editor")
			}
			notice := a.notice
			a.Update(editedMsg{owner: a.conversation, Kind: "file", File: f})
			if a.notice != notice {
				t.Fatal("duplicate callback changed the editor result")
			}
			retained := state == "stale" || state == "redirected during edit" || state == "replaced session"
			_, err := os.Stat(f.Path)
			if (err == nil) != retained || retained && !strings.Contains(a.notice, "edit retained at") {
				t.Fatalf("saved text recovery: %s (%v)", a.notice, err)
			}
			if data, _ := os.ReadFile(file); string(data) != want {
				t.Fatalf("file holds %q, want %q", data, want)
			}
			if state == "redirected during edit" {
				if data, _ := os.ReadFile(filepath.Join(dir+"-moved", "notes.txt")); string(data) != "current" {
					t.Fatal("editor wrote the moved original")
				}
			}
			count := 1
			if state == "newline" {
				count = 2
				history, err := a.Store.FileHistory(a.Session.ID)
				if err != nil || len(history.Records) != 2 || history.Records[1].Kind != "editor" || history.Records[1].Status != "invalidated" {
					t.Fatalf("newline edit lost its durable barrier: %+v, %v", history, err)
				}
				if data, _ := os.ReadFile(file); string(data) != want {
					t.Fatal("undo overwrote user's explicit restoration of assistant bytes")
				}
			}
			if len(a.Session.Messages) != count {
				t.Fatal("unchanged/stale/duplicate result added a notice")
			}
		})
	}
}
