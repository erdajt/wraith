package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// putTool registers a tool that leaves the change of one file to the workspace.
const putTool = `wraith.tools.register("put",{
 description="write a file",inline=true,free_text=true,
 parameters={type="object",additionalProperties=false,required={"path","content"},properties={path={type="string"},content={type="string"}}},
 run=function(ctx)
  local args=ctx.data.arguments
  wraith.invocation.finish(ctx.invocation.id,{text="wrote "..args.path,summary="put "..args.path,change={path=args.path,content=args.content}})
 end
})`

// changing loads the put tool into a conversation that works in a directory of its own, in a mode.
func changing(t *testing.T, mode string) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, putTool)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.width, a.height = 120, 40
	a.Config.Execution.Mode = mode
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	return a, modelCalls(a, func(string) string { return "noted" })
}

// put has the assistant call the put tool in a fresh turn.
func put(a *App, path, content string) tea.Cmd {
	a.generation, a.agentStopped, a.streamStopped, a.agentReads = session.ID(), false, false, 0
	return calls(a, "put", `{"path":"`+path+`","content":"`+content+`"}`)
}

// offeredChange waits until the conversation shows the question about a change.
func offeredChange(ctx context.Context, loop func(func() tea.Cmd), a *App) error {
	return settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "change" })
}

// TestAChangeToAFileAsksWithItsDiffInManualModeAndIsUndone offers the change with its diff and writes nothing
// until the user applies it. the row keeps the diff, the assistant reads the tool's own words, and /undo gives
// the file back what it held and tells the assistant.
func TestAChangeToAFileAsksWithItsDiffInManualModeAndIsUndone(t *testing.T) {
	a, seen := changing(t, "manual")
	file := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0640); err != nil {
		t.Fatal(err)
	}
	var asked, held string
	runWorkspace(t, a, put(a, "notes.txt", `one\nthree\n`), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			now, _ := os.ReadFile(file)
			asked, held = ansi.Strip(a.View()), string(now)
			return a.changeAction("apply")
		})
		if err := sent(ctx, seen, "wrote notes.txt"); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return !a.busy })
	})

	for _, want := range []string{"FILE CHANGE", "not written · changes notes.txt · +1 −1", "-two", "+three", "reject"} {
		if !strings.Contains(asked, want) {
			t.Fatalf("the question does not show %q:\n%s", want, asked)
		}
	}
	now, _ := os.ReadFile(file)
	info, _ := os.Stat(file)
	if held != "one\ntwo\n" || string(now) != "one\nthree\n" || info.Mode().Perm() != 0640 {
		t.Fatalf("held %q before the answer and %q after it, mode %v", held, now, info.Mode().Perm())
	}
	if a.agentReads != 0 {
		t.Fatalf("a change the user applied counts toward the calls a turn makes unasked: %d", a.agentReads)
	}
	found := answers(a)
	if len(found) != 1 || found[0].Evidence.Diff != "@@ -1,2 +1,2 @@\n one\n-two\n+three" || found[0].Activity().Headline != "put notes.txt · +1 −1" {
		t.Fatalf("the row of the change: %+v", found)
	}

	a.runCommand("undo")
	now, _ = os.ReadFile(file)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if string(now) != "one\ntwo\n" || last.Role != "notice" || !strings.Contains(last.Content, "the user undid the file changes of the last turn: notes.txt") {
		t.Fatalf("after the undo the file holds %q and the conversation ends with %q", now, last.Content)
	}
	if a.runCommand("undo"); !strings.Contains(a.notice, "changed no file") {
		t.Fatalf("a second undo: %q", a.notice)
	}
}

// TestADeclinedChangeLeavesTheFileAndEndsTheTurn writes nothing for a change the user rejects, and says so.
func TestADeclinedChangeLeavesTheFileAndEndsTheTurn(t *testing.T) {
	a, _ := changing(t, "manual")
	runWorkspace(t, a, put(a, "new.txt", "text"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.menuKey(tea.KeyMsg{Type: tea.KeyEsc}) })
		return nil
	})
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); err == nil || !a.agentStopped || a.call != nil || a.popup != nil || last.Content != "the user declined the change to new.txt; the file was not changed." {
		t.Fatalf("declined: stopped %t, %q, %q", a.agentStopped, last.Content, a.notice)
	}
}

// TestAskingForADifferentChangeWritesNothingAndTakesTheUserToThePrompt ends the turn with the assistant told
// that another change is coming, and leaves the user in the prompt to say which.
func TestAskingForADifferentChangeWritesNothingAndTakesTheUserToThePrompt(t *testing.T) {
	a, _ := changing(t, "manual")
	runWorkspace(t, a, put(a, "new.txt", "text"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.changeAction("modify") })
		return nil
	})
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); err == nil || !a.agentStopped || a.call != nil || a.popup != nil || a.focus != "prompt" || a.Prompt.Mode != "insert" || !strings.Contains(last.Content, "asks for a different one in their next message; the file was not changed.") {
		t.Fatalf("stopped %t, focus %s %s, %q", a.agentStopped, a.focus, a.Prompt.Mode, last.Content)
	}
}

// TestAChangeTheUserEditsIsAppliedAsTheyLeftIt takes the text back from the editor: one they changed is written
// at once and the assistant is told it is not what it wrote, one they left alone brings the question back, also
// when the editor ended its last line as vim does.
func TestAChangeTheUserEditsIsAppliedAsTheyLeftIt(t *testing.T) {
	a, seen := changing(t, "manual")
	file := filepath.Join(a.Directory, "new.txt")
	again := false
	runWorkspace(t, a, put(a, "new.txt", "draft"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		back := true
		loop(func() tea.Cmd {
			a.changeAction("view")
			a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
			back = a.popup != nil && a.popup.Kind == "change"
			a.popup = nil
			cmd := a.changeEdited("draft\n")
			back = back && a.popup != nil && a.popup.Kind == "change" && a.popup.Index == 0
			return cmd
		})
		if !back {
			return errors.New("the question did not come back at once from the diff and from an editor that changed nothing")
		}
		loop(func() tea.Cmd {
			_, err := os.Stat(file)
			again = err != nil
			a.popup = nil
			return a.changeEdited("final\n")
		})
		return sent(ctx, seen, "the user changed your text before saving it")
	})
	now, _ := os.ReadFile(file)
	if !again || string(now) != "final\n" || a.popup != nil {
		t.Fatalf("asked again %t, the file holds %q", again, now)
	}
}

// TestAutoModeMakesAChangeInsideTheDirectoryAndAsksOutsideIt writes a file of the working directory without a
// question, a text that names no variable as it is written, and asks for a file elsewhere and for git's own.
func TestAutoModeMakesAChangeInsideTheDirectoryAndAsksOutsideIt(t *testing.T) {
	a, seen := changing(t, "auto")
	concerns := map[string]string{
		filepath.Join(t.TempDir(), "outside.txt"): "the file is outside the working directory",
		".git/config": "the file is one of git's own",
	}
	asked := map[string]string{}
	runWorkspace(t, a, put(a, "deep/inside.txt", "use wraith::NOBODY here"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "wrote deep/inside.txt"); err != nil {
			return err
		}
		for path := range concerns {
			if err := settled(ctx, loop, func() bool { return !a.busy && a.call == nil }); err != nil {
				return err
			}
			loop(func() tea.Cmd { return put(a, path, "text") })
			if err := offeredChange(ctx, loop, a); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				asked[path] = ansi.Strip(a.View())
				return a.changeAction("cancel")
			})
		}
		return nil
	})

	now, _ := os.ReadFile(filepath.Join(a.Directory, "deep", "inside.txt"))
	if string(now) != "use wraith::NOBODY here" {
		t.Fatalf("inside the directory: %q, %q", now, a.notice)
	}
	for path, concern := range concerns {
		if !strings.Contains(asked[path], "auto mode asks you: "+concern) {
			t.Fatalf("%s: auto mode did not say why it asks:\n%s", path, asked[path])
		}
	}
}

// TestAChangeIsNotWrittenOverAFileThatChangedMeanwhile leaves a file alone that no longer holds what the change
// was made from, and tells the assistant to read it again.
func TestAChangeIsNotWrittenOverAFileThatChangedMeanwhile(t *testing.T) {
	a, seen := changing(t, "manual")
	file := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(file, []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, put(a, "notes.txt", "two"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if err := os.WriteFile(file, []byte("someone else\n"), 0600); err != nil {
				t.Error(err)
			}
			return a.changeAction("apply")
		})
		return sent(ctx, seen, "the call failed: notes.txt changed while the change waited: read it again before you change it")
	})
	if now, _ := os.ReadFile(file); string(now) != "someone else\n" || len(a.changed) != 0 {
		t.Fatalf("the file holds %q", now)
	}
}

// TestAutoModeAsksForTheHiddenFilesOfAHomeItWorksIn does not take a home directory for a boundary: a plain
// file in it is written, a shell's or ssh's own settings are the user's to decide.
func TestAutoModeAsksForTheHiddenFilesOfAHomeItWorksIn(t *testing.T) {
	a, seen := changing(t, "auto")
	t.Setenv("HOME", a.Directory)
	var asked string
	runWorkspace(t, a, put(a, "todo.txt", "plain"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "wrote todo.txt"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.call == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return put(a, ".ssh/authorized_keys", "ssh-ed25519 key") })
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			asked = ansi.Strip(a.View())
			return a.changeAction("cancel")
		})
		return nil
	})
	if _, err := os.Stat(filepath.Join(a.Directory, ".ssh")); err == nil || !strings.Contains(asked, "auto mode asks you: the file is one of the hidden files of your home directory") {
		t.Fatalf("a hidden file of the home was not the user's to decide:\n%s", asked)
	}
}

// TestUndoGoesBackToWhatTheUserLeftBetweenTwoChanges keeps a change the user made to a file between two changes
// of one turn: the undo of the turn restores their text, not what the file held before the first change.
func TestUndoGoesBackToWhatTheUserLeftBetweenTwoChanges(t *testing.T) {
	a := fixture(t)
	a.Config.Terminal.Directory = t.TempDir()
	file := filepath.Join(a.runDirectory(), "notes.txt")
	a.generation = session.ID()
	write := func(before, after string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(after), 0600); err != nil {
			t.Fatal(err)
		}
		a.keepChange(kept{path: file, before: []byte(before), existed: true, mode: 0600, after: sha256.Sum256([]byte(after))})
	}
	write("first", "second")
	write("the user's own", "third")
	a.undoChanges()
	if now, _ := os.ReadFile(file); string(now) != "the user's own" {
		t.Fatalf("the undo wrote %q over what the user left: %s", now, a.notice)
	}
}
