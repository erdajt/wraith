package ui

import (
	"context"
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
	a.generation, a.agentStopped, a.streamStopped, a.toolCalls = session.ID(), false, false, 0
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
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	a.Config.Terminal.Directory, err = filepath.Rel(cwd, a.Directory)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0640); err != nil {
		t.Fatal(err)
	}
	var asked, held, written string
	var writtenMode os.FileMode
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
		if err := settled(ctx, loop, func() bool { return !a.busy }); err != nil {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		written, writtenMode = string(data), info.Mode().Perm()
		loop(func() tea.Cmd { return a.runCommand("undo") })
		if err := settled(ctx, loop, func() bool { return a.historyWork == nil }); err != nil {
			return err
		}
		data, err = os.ReadFile(file)
		if err != nil || string(data) != "one\ntwo\n" {
			return errors.New("undo did not restore the original bytes")
		}
		var undoErr error
		loop(func() tea.Cmd {
			last := a.Session.Messages[len(a.Session.Messages)-1]
			if last.Role != "notice" || !strings.Contains(last.Content, "the user undid the file changes of the last turn: notes.txt") {
				undoErr = errors.New("undo lost its notice")
			}
			return a.runCommand("undo")
		})
		if undoErr != nil {
			return undoErr
		}
		return settled(ctx, loop, func() bool { return a.historyWork == nil })
	})

	for _, want := range []string{"FILE CHANGE", "not written · changes notes.txt · +1 −1", "-two", "+three", "reject"} {
		if !strings.Contains(asked, want) {
			t.Fatalf("the question does not show %q:\n%s", want, asked)
		}
	}
	if held != "one\ntwo\n" || written != "one\nthree\n" || writtenMode != 0640 {
		t.Fatalf("held %q before the answer and %q after it, mode %v", held, written, writtenMode)
	}
	if a.toolCalls != 0 {
		t.Fatalf("a change the user applied counts toward the calls a turn makes unasked: %d", a.toolCalls)
	}
	found := answers(a)
	if len(found) != 1 || found[0].Evidence.Diff != "@@ -1,2 +1,2 @@\n one\n-two\n+three" || found[0].Activity().Headline != "put notes.txt · +1 −1" {
		t.Fatalf("the row of the change: %+v", found)
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	var target string
	for _, message := range saved.Messages {
		if e := message.Evidence; e != nil && e.Tool == "put" {
			target = e.Target
		}
	}
	if found[0].Evidence.Target != file || target != file {
		t.Fatal("the change did not retain its absolute local target")
	}

	if !strings.Contains(a.notice, "no remaining captured file changes") {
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
	if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); err == nil || !a.agentStopped || a.made() != nil || a.popup != nil || last.Content != "the user declined the change to new.txt; the file was not changed." {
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
	if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); err == nil || !a.agentStopped || a.made() != nil || a.popup != nil || a.focus != "prompt" || a.Prompt.Mode != "insert" || !strings.Contains(last.Content, "asks for a different one in their next message; the file was not changed.") {
		t.Fatalf("stopped %t, focus %s %s, %q", a.agentStopped, a.focus, a.Prompt.Mode, last.Content)
	}
}

// TestAutoModeMakesAChangeInsideTheDirectoryAndAsksOutsideIt writes a file of the working directory without a
// question, a text that names no variable as it is written, and asks for a file elsewhere and for git's own.
func TestAutoModeMakesAChangeInsideTheDirectoryAndAsksOutsideIt(t *testing.T) {
	a, seen := changing(t, "auto")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	a.Config.Terminal.Directory, err = filepath.Rel(cwd, a.Directory)
	if err != nil {
		t.Fatal(err)
	}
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
			if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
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
	for _, kind := range []string{"contents", "identity", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			a, seen := changing(t, "manual")
			file := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(file, []byte("one\n"), 0600); err != nil {
				t.Fatal(err)
			}
			want, mode := "one\n", os.FileMode(0600)
			setup := make(chan error, 1)
			runWorkspace(t, a, put(a, "notes.txt", "two"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := offeredChange(ctx, loop, a); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					var setupErr error
					defer func() { setup <- setupErr }()
					switch kind {
					case "contents":
						want = "someone else\n"
						if err := os.WriteFile(file, []byte(want), mode); err != nil {
							setupErr = err
							return nil
						}
					case "identity":
						if err := os.Rename(file, file+".old"); err != nil {
							setupErr = err
							return nil
						}
						if err := os.WriteFile(file, []byte(want), mode); err != nil {
							setupErr = err
							return nil
						}
					case "permissions":
						mode = 0640
						if err := os.Chmod(file, mode); err != nil {
							setupErr = err
							return nil
						}
					}

					now, err := session.ObserveFile(file)
					if err != nil {
						setupErr = err
						return nil
					}
					before := a.offered().before.State
					if kind == "identity" && now.State.Inode == before.Inode || kind == "permissions" && now.State.Mode == before.Mode {
						setupErr = errors.New("fixture did not change the approved file identity or permissions")
						return nil
					}
					return a.changeAction("apply")
				})
				select {
				case err := <-setup:
					if err != nil {
						return err
					}
				case <-ctx.Done():
					return ctx.Err()
				}
				return sent(ctx, seen, "the call failed: notes.txt changed while the change waited: read it again before you change it")
			})

			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if now, err := os.ReadFile(file); err != nil || string(now) != want || info.Mode().Perm() != mode {
				t.Fatalf("stale apply left %q, mode %v: %v", now, info.Mode().Perm(), err)
			}
			history, err := a.Store.FileHistory(a.Session.ID)
			if err != nil || len(history.Records) != 1 || history.Records[0].Status != "cancelled" || history.Records[0].After != nil {
				t.Fatalf("stale apply did not cancel its reservation: %+v, %v", history, err)
			}
		})
	}
}

// TestAToolDoesNotOverwriteWhatWasSavedWhileItWorked has a tool work out a change from a file that is saved, replaced,
// removed or made before the tool answers: the file stays as it is then, whoever decides on changes.
func TestAToolDoesNotOverwriteWhatWasSavedWhileItWorked(t *testing.T) {
	const tool = `wraith.tools.register("rework",{
 description="rework a file",inline=true,
 parameters={type="object",additionalProperties=false,required={"path","meanwhile"},properties={path={type="string"},meanwhile={type="string"}}},
 run=function(ctx)
  local fs,args=wraith.fs,ctx.data.arguments
  local path=ctx.data.directory.."/"..args.path
  local token="missing"
  if fs.stat(path,{missing_ok=true}).exists then token=fs.read(path,{token=true}).token end
  if args.meanwhile=="save" then fs.write(path,"the user's",{overwrite=true})
  elseif args.meanwhile=="replace" then fs.write(path,"one",{overwrite=true})
  elseif args.meanwhile=="remove" then fs.remove(path) end
  wraith.invocation.finish(ctx.invocation.id,{text="reworked "..args.path,summary="rework",change={path=args.path,content="reworked",expect=token}})
 end
})`
	for _, c := range []struct{ mode, before, meanwhile, after string }{
		{"auto", "one", "nothing", "reworked"},
		{"auto", "", "nothing", "reworked"},
		{"auto", "one", "save", "the user's"},
		{"manual", "one", "save", "the user's"},
		{"auto", "one", "replace", "one"},
		{"auto", "one", "remove", ""},
		{"auto", "", "save", "the user's"},
	} {
		t.Run(c.mode+" "+c.before+" "+c.meanwhile, func(t *testing.T) {
			a, seen := changing(t, c.mode)
			loadPlugins(t, a, tool)
			a.Config.Execution.Mode, a.Config.Terminal.Directory = c.mode, a.Directory
			file := filepath.Join(a.Directory, "notes.txt")
			if c.before != "" {
				if err := os.WriteFile(file, []byte(c.before), 0600); err != nil {
					t.Fatal(err)
				}
			}

			told := "the call failed: notes.txt changed since it was read: read it again before you change it"
			if c.after == "reworked" {
				told = "reworked notes.txt"
			}
			a.generation, a.agentStopped, a.streamStopped = session.ID(), false, false
			start := calls(a, "rework", `{"path":"notes.txt","meanwhile":"`+c.meanwhile+`"}`)
			runWorkspace(t, a, start, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, told) })
			if now, _ := os.ReadFile(file); string(now) != c.after {
				t.Fatalf("the file holds %q", now)
			}
		})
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
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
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
	a, seen := changing(t, "auto")
	file := filepath.Join(a.runDirectory(), "notes.txt")
	if err := os.WriteFile(file, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, put(a, "notes.txt", "second"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "wrote notes.txt"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		if err := os.WriteFile(file, []byte("the user's own"), 0600); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			return calls(a, "put", `{"path":"notes.txt","content":"third"}`)
		})
		if err := sent(ctx, seen, "wrote notes.txt"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return !a.busy && a.made() == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("undo") })
		return settled(ctx, loop, func() bool { return a.historyWork == nil })
	})
	history, err := a.Store.FileHistory(a.Session.ID)
	if err != nil || len(history.Records) != 3 || history.Records[0].Generation != history.Records[1].Generation || history.Records[2].Kind != "restore" || history.Records[2].Status != "settled" {
		t.Fatalf("changes did not share their actual turn: %+v, %v", history, err)
	}

	if now, _ := os.ReadFile(file); string(now) != "the user's own" {
		t.Fatalf("the undo wrote %q over what the user left: %s", now, a.notice)
	}
}

// TestSettledChangeSurvivesReplyHoldAndItsEnd tells the assistant that a file was changed when its reply waits for
// a selection and a reload or a stop ends the wait.
func TestSettledChangeSurvivesReplyHoldAndItsEnd(t *testing.T) {
	for _, end := range []string{"reload", "stop"} {
		t.Run(end, func(t *testing.T) { settledChangeEnds(t, end) })
	}
}

func settledChangeEnds(t *testing.T, end string) {
	a, _ := changing(t, "manual")
	path := filepath.Join(a.Directory, "notes.txt")
	runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.visualMode = "v"
			return a.changeAction("apply")
		})
		if err := settled(ctx, loop, func() bool {
			return a.historyWork == nil && a.made() != nil && a.made().result != nil && a.made().result.change.settled
		}); err != nil {
			return err
		}
		checked := make(chan error, 1)
		loop(func() tea.Cmd {
			var checkErr error
			defer func() { checked <- checkErr }()
			if a.made() == nil || a.made().result == nil || !a.made().result.change.settled {
				checkErr = errors.New("written change did not retain its reply during selection")
				return nil
			}
			result := a.made().result
			before, err := session.ObserveFile(path)
			if err != nil {
				checkErr = err
				return nil
			}
			a.startCapturedChange(*result, 16<<20, 128)
			after, err := session.ObserveFile(path)
			if err != nil || after.State != before.State || a.made().result != result {
				checkErr = errors.New("repeated apply changed the settled result or file")
			}
			return nil
		})
		select {
		case err := <-checked:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	previous, messages, asked := a.plugins, len(a.Session.Messages), a.taken().Call
	if end == "stop" {
		a.interrupt()
	} else {
		load := a.reloadPlugins()
		if load == nil {
			t.Fatalf("reload was refused: %s", a.notice)
		}
		a.Update(load())
	}
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if len(a.Session.Messages) != messages+1 || last.Call == nil || last.Call.ID != asked.ID {
		t.Fatalf("the call has no answer of its own: %+v", a.Session.Messages[messages:])
	}
	if end == "reload" && a.plugins == previous || a.made() != nil || a.taken() != nil || !a.agentStopped || !strings.Contains(last.Content, "file change was applied") || strings.Contains(last.Content, "nothing was shared or changed") {
		t.Fatalf("the write outcome is lost: %s", last.Content)
	}
	history, historyErr := a.Store.FileHistory(a.Session.ID)
	if data, err := os.ReadFile(path); err != nil || string(data) != "after" || historyErr != nil || len(history.Records) != 1 || history.Records[0].Kind != "host" || history.Records[0].Status != "settled" {
		t.Fatalf("the end lost the successful write or undo: %q, %v, history=%+v, %v", data, err, history, historyErr)
	}
}

// TestAReloadAnswersTheCallThatIsOut ends the turn when the tools are loaded again, and tells the assistant whether its
// tool was still at work.
func TestAReloadAnswersTheCallThatIsOut(t *testing.T) {
	for _, answered := range []bool{false, true} {
		reloadsWithACallOut(t, answered)
	}
}

func reloadsWithACallOut(t *testing.T, answered bool) {
	t.Helper()
	a := pluginFixture(t, `wraith.tools.register("wait",{description="wait",inline=true,parameters={type="object",properties={}},run=function() end})`)
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	a.generation, a.agentStopped, a.streamStopped = session.ID(), false, false
	calls(a, "wait", `{}`)
	if a.made() == nil {
		t.Fatalf("the call is not out: %s", a.notice)
	}
	asked, want := a.taken().Call, "it was not finished"
	if answered {
		a.made().result, want = &toolReplyMsg{call: a.made(), evidence: &session.Evidence{Kind: "tool", Output: "kept back"}}, "its answer was not kept"
	}

	a.Update(a.reloadPlugins()())
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if a.taken() != nil || !a.agentStopped || last.Call == nil || last.Call.ID != asked.ID || !strings.Contains(last.Content, want) {
		t.Fatalf("the call was dropped without a word: %+v", last)
	}
}
