package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// putTool registers a tool that says which file it changes, and leaves the writing to the workspace.
const putTool = `wraith.tools.register("put",{
 description="write a file",inline=true,free_text=true,
 parameters={type="object",additionalProperties=false,required={"path","content"},properties={path={type="string"},content={type="string"}}},
 prepare=function(ctx) wraith.invocation.finish(ctx.invocation.id,{change=ctx.data.arguments}) end,
 run=function(ctx)
  local path=ctx.data.arguments.path
  local change=ctx.data.change
  wraith.invocation.finish(ctx.invocation.id,{text="wrote "..path,summary="put "..path.." · +"..change.added.." −"..change.removed})
 end
})`

// changing loads the put tool into a conversation that works in a directory of its own, and gates if there are any.
func changing(t *testing.T, gates ...string) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, putTool+strings.Join(gates, "\n"))
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.width, a.height = 120, 40
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	quiet(a)
	return a, modelCalls(a, func(string) string { return "noted" })
}

// put has the assistant call the put tool in a fresh turn.
func put(a *App, path, content string) tea.Cmd {
	a.generation, a.agentStopped, a.streamStopped, a.toolCalls = session.ID(), false, false, 0
	return calls(a, "put", `{"path":"`+path+`","content":"`+content+`"}`)
}

// TestAChangeToAFileKeepsItsModeAndIsUndone and the row keeps the diff. the assistant reads the tool's own words, and
// a restore gives the file back what it held and tells the assistant.
func TestAChangeToAFileKeepsItsModeAndIsUndone(t *testing.T) {
	a, seen := changing(t)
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
	var written string
	var writtenMode os.FileMode
	runWorkspace(t, a, put(a, "notes.txt", `one\nthree\n`), func(ctx context.Context, loop func(func() tea.Cmd)) error {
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
		loop(func() tea.Cmd { return takeBack(a) })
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
			if last.Role != "notice" || !strings.Contains(last.Content, "files restored: notes.txt") {
				undoErr = errors.New("undo lost its notice")
			}
			return takeBack(a)
		})
		if undoErr != nil {
			return undoErr
		}
		return settled(ctx, loop, func() bool { return a.historyWork == nil })
	})

	if written != "one\nthree\n" || writtenMode != 0640 {
		t.Fatalf("the file holds %q, mode %v", written, writtenMode)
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

// TestAChangeIsNotWrittenOverAFileThatChangedMeanwhile leaves a file alone that no longer holds what the change
// was made from, and tells the assistant to read it again.
func TestAChangeIsNotWrittenOverAFileThatChangedMeanwhile(t *testing.T) {
	for _, kind := range []string{"contents", "identity", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			a, seen := changing(t, putToTheUser)
			file := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(file, []byte("one\n"), 0600); err != nil {
				t.Fatal(err)
			}
			want, mode := "one\n", os.FileMode(0600)
			setup := make(chan error, 1)
			runWorkspace(t, a, put(a, "notes.txt", "two"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return a.asking() != nil }); err != nil {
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
					before := a.taken().prepared.change.before.State
					if kind == "identity" && now.State.Inode == before.Inode || kind == "permissions" && now.State.Mode == before.Mode {
						setupErr = errors.New("fixture did not change the approved file identity or permissions")
						return nil
					}
					return presses(a, "enter")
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
			if err != nil || a.toolCalls != 0 || len(history.Records) != 1 || history.Records[0].Status != "cancelled" || history.Records[0].After != nil {
				t.Fatalf("stale apply did not cancel its reservation, or %d calls are counted: %+v, %v", a.toolCalls, history, err)
			}
		})
	}
}

// TestAToolDoesNotOverwriteWhatWasSavedWhileItWorked has a tool work out a change from a file that is saved, replaced,
// removed or made before the tool answers: the file stays as it is then.
func TestAToolDoesNotOverwriteWhatWasSavedWhileItWorked(t *testing.T) {
	const tool = `wraith.tools.register("rework",{
 description="rework a file",inline=true,
 parameters={type="object",additionalProperties=false,required={"path","meanwhile"},properties={path={type="string"},meanwhile={type="string"}}},
 run=function(ctx) wraith.invocation.finish(ctx.invocation.id,"reworked notes.txt") end,
 prepare=function(ctx)
  local fs,args=wraith.fs,ctx.data.arguments
  local path=ctx.data.directory.."/"..args.path
  local token="missing"
  if fs.stat(path,{missing_ok=true}).exists then token=fs.read(path,{token=true}).token end
  if args.meanwhile=="save" then fs.write(path,"the user's",{overwrite=true})
  elseif args.meanwhile=="replace" then fs.write(path,"one",{overwrite=true})
  elseif args.meanwhile=="remove" then fs.remove(path) end
  wraith.invocation.finish(ctx.invocation.id,{change={path=args.path,content="reworked",expect=token}})
 end
})`
	for _, c := range []struct{ before, meanwhile, after string }{
		{"one", "nothing", "reworked"},
		{"", "nothing", "reworked"},
		{"one", "save", "the user's"},
		{"one", "replace", "one"},
		{"one", "remove", ""},
		{"", "save", "the user's"},
	} {
		t.Run(c.before+" "+c.meanwhile, func(t *testing.T) {
			a, seen := changing(t)
			loadPlugins(t, a, tool)
			a.Config.Terminal.Directory = a.Directory
			file := filepath.Join(a.Directory, "notes.txt")
			if c.before != "" {
				if err := os.WriteFile(file, []byte(c.before), 0600); err != nil {
					t.Fatal(err)
				}
			}

			told := "notes.txt changed since it was read: read it again before you change it"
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

// TestUndoGoesBackToWhatTheUserLeftBetweenTwoChanges keeps a change the user made to a file between two changes
// of one turn: the undo of the turn restores their text, not what the file held before the first change.
func TestUndoGoesBackToWhatTheUserLeftBetweenTwoChanges(t *testing.T) {
	a, seen := changing(t)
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
		loop(func() tea.Cmd { return takeBack(a) })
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
	a, _ := changing(t)
	path := filepath.Join(a.Directory, "notes.txt")
	start := put(a, "notes.txt", "after")
	a.visualMode = "v"
	runWorkspace(t, a, start, func(ctx context.Context, loop func(func() tea.Cmd)) error {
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
