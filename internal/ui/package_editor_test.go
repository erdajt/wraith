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
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/plugin"
)

// editingGate offers the key of a call for editing before it decides.
const editingGate = `
wraith.gates.add("approval", function(ctx)
 local id, key = ctx.invocation.id, ctx.data.arguments.key
 wraith.ui.select({ { id = "edit", label = "edit", edit = { text = key, language = "sh" } }, { id = "allow", label = "run" } }, { title = "approve " .. key }, function(answer)
  if answer.data.text == "oops" then error("no room") end
  if answer.data.item_id == "edit" then
   wraith.invocation.finish(id, { decision = "replace", arguments = { key = answer.data.text } })
   return wraith.notify("asked again")
  end
  wraith.invocation.finish(id, { decision = "allow", asked = true })
 end)
end)
local answers = 0
wraith.commands.create("open", function(ctx)
 local surface = wraith.buffers.create({ name = "note", lines = { "note" } })
 local float = wraith.windows.open(surface, { kind = "float", width = 40, height = 5, focus = true })
 wraith.editor.open({ text = ctx.argument, language = "lua" }, function(answer)
  answers = answers + 1
  local data = answer.data
  if data.ok and data.result.text == "oops" then error("no room") end
  wraith.prompt.set(answers .. " " .. (data.ok and data.result.text .. " " .. tostring(data.result.changed or data.result.saved and "saved") or data.error.code))
 end)
 wraith.windows.close(float)
end, "open", { arguments = true })
`

// writes is an editor that puts text in place of the file's, and nothing leaves the file alone.
func writes(text string) []string {
	return []string{"sh", "-c", `[ -z "$0" ] || printf '%s\n' "$0" > "$1"`, text}
}

func editingApp(t *testing.T) *App {
	t.Helper()
	a, _ := gatedApp(t)
	loadPlugins(t, a, gatedTools+editingGate)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.width, a.height = 100, 30
	quiet(a)
	return a
}

// edits lists what is left of the files the editor was opened with.
func edits(t *testing.T, a *App) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(a.Paths.Cache, "edits", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestAnItemOfADialogOpensTheEditor answers with what the user made of the text. an edit is asked about like the
// request before it, without a change the dialog stays for another choice, and an edit nobody can take any more stays
// in its file.
func TestAnItemOfADialogOpensTheEditor(t *testing.T) {
	for how, c := range map[string]struct {
		editor        []string
		asked, notice string
		kept          int
	}{
		"changed":   {writes("beta"), "beta", "", 0},
		"unchanged": {writes(""), "alpha", "nothing was changed", 0},
		"failed":    {[]string{"sh", "-c", "exit 3"}, "alpha", "edit retained at", 1},
		"no editor": {nil, "alpha", "editor is empty", 0},
	} {
		t.Run(how, func(t *testing.T) {
			a := editingApp(t)
			a.Config.Editor = c.editor
			cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return a.opened("approve alpha") }); err != nil {
					return err
				}
				loop(func() tea.Cmd { return presses(a, "enter") })
				if err := settled(ctx, loop, func() bool {
					return !a.editing && a.opened("approve "+c.asked) && strings.Contains(a.retained+a.notice, c.notice)
				}); err != nil {
					return err
				}
				loop(func() tea.Cmd { return presses(a, "j", "enter") })
				return settled(ctx, loop, func() bool { return a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
			}, strings.NewReader(""))
			if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "value of "+c.asked) || len(edits(t, a)) != c.kept {
				t.Fatalf("told %q, files %v", told, edits(t, a))
			}
		})
	}
}

// TestAnEditOutlivesItsCall keeps the text in its file when the call ends while the user still writes.
func TestAnEditOutlivesItsCall(t *testing.T) {
	a := editingApp(t)
	opened, over := filepath.Join(t.TempDir(), "opened"), filepath.Join(t.TempDir(), "over")
	a.Config.Editor = []string{"sh", "-c", `: > "$0"; while [ ! -e "$1" ]; do sleep 0.01; done; echo beta > "$2"`, opened, over}
	cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
	invocation := ""
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.opened("approve alpha") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			invocation = a.asking().spec.Invocation
			return presses(a, "enter")
		})
		for _, err := os.Stat(opened); err != nil; _, err = os.Stat(opened) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		a.plugins.AbortInvocation(invocation, errors.New("over"))
		if err := os.WriteFile(over, nil, 0o600); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return !a.editing && len(answersTo(a.Session, id)) == 1 })
	}, strings.NewReader(""))
	files := edits(t, a)
	if len(files) != 1 || !strings.Contains(a.retained, files[0]) || strings.Contains(answersTo(a.Session, id)[0].Content, "value of") {
		t.Fatalf("files %v, told %q", files, answersTo(a.Session, id)[0].Content)
	}
	if text, err := os.ReadFile(files[0]); err != nil || string(text) != "beta\n" {
		t.Fatalf("%q %v", text, err)
	}
}

// TestAnEditOutlivesItsCallback names the file of an edit when the callback that got it fails, or when what it asked
// for is dropped.
func TestAnEditOutlivesItsCallback(t *testing.T) {
	for how, dialog := range map[string]bool{"editor": false, "dialog": true} {
		t.Run(how, func(t *testing.T) {
			a := editingApp(t)
			a.Config.Editor = writes("oops")
			start := a.runCommand("open alpha")
			if dialog {
				start, _ = makes(a, "lookup", `{"key":"alpha"}`)
			}
			runWorkspace(t, a, start, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if dialog {
					if err := settled(ctx, loop, func() bool { return a.opened("approve alpha") }); err != nil {
						return err
					}
					loop(func() tea.Cmd { return presses(a, "enter") })
				}
				return settled(ctx, loop, func() bool { return a.retained != "" && !a.shown.busy && a.taken() == nil })
			}, strings.NewReader(""))
			files := edits(t, a)
			if len(files) != 1 || !strings.Contains(a.retained, files[0]) || !strings.Contains(ansi.Strip(a.View()), "edit retained at") {
				t.Fatalf("%s, files %v", a.retained, files)
			}
			if !dialog && !strings.Contains(a.notice, "no room") {
				t.Fatalf("the reason is not told: %s", a.notice)
			}
			if text, err := os.ReadFile(files[0]); err != nil || string(text) != "oops\n" {
				t.Fatalf("%q %v", text, err)
			}
			if a.Update(key("x")); a.retained != "" {
				t.Fatal("the file is still named after a key")
			}
		})
	}

	prompt := plugin.Effect{Name: "prompt.set", Argument: "beta"}
	for how, c := range map[string]struct {
		effect plugin.Effect
		apply  func(a *App, m pluginResultMsg)
		kept   bool
	}{
		"applied":     {prompt, func(a *App, m pluginResultMsg) { a.applyPluginResult(owned(a, m)) }, false},
		"with work":   {plugin.Effect{Name: "window.close"}, func(a *App, m pluginResultMsg) { a.applyPluginResult(owned(a, m)) }, false},
		"dropped":     {prompt, func(a *App, m pluginResultMsg) { a.applyPluginResult(m) }, true},
		"answered":    {plugin.Effect{Name: "notify", Argument: "done"}, func(a *App, m pluginResultMsg) { m.answeredWithEdit(m.Result.Effects) }, false},
		"no terminal": {plugin.Effect{Name: "terminal.send", Argument: "gone", Data: "beta"}, func(a *App, m pluginResultMsg) { a.applyPluginResult(owned(a, m)) }, true},
		"passed on": {prompt, func(a *App, m pluginResultMsg) {
			parent := owned(a, m)
			parent.Result.Effects, m.Edit, m.Parent = nil, nil, &parent
			a.Update(a.applyPluginResult(m)())
		}, true},
		"passed on and applied": {prompt, func(a *App, m pluginResultMsg) {
			parent := owned(a, m)
			parent.Result.Effects, m.Edit, m.Parent, m.ResumeOwned = nil, nil, &parent, true
			for cmd := a.applyPluginResult(owned(a, m)); cmd != nil; {
				_, cmd = a.Update(cmd())
			}
		}, false},
		"answered with more left": {prompt, func(a *App, m pluginResultMsg) {
			m.answeredWithEdit(m.Result.Effects)
			a.missedEdit(&m, a.notice)
		}, true},
		"chain ended": {prompt, func(a *App, m pluginResultMsg) { a.Update(pluginChainEndedMsg{m}) }, true},
		"tail": {prompt, func(a *App, m pluginResultMsg) {
			a.notice = "a draft is retained too"
			if a.discardEditorTail(m); !strings.Contains(a.notice, "a draft") {
				a.retained = ""
			}
		}, true},
	} {
		t.Run(how, func(t *testing.T) {
			a := editingApp(t)
			file, err := editor.Prepare(filepath.Join(a.Paths.Cache, "edits"), ".txt", "beta")
			if err != nil {
				t.Fatal(err)
			}
			c.apply(a, pluginResultMsg{Runtime: a.plugins, Explicit: true, Edit: file, Result: plugin.Result{Effects: []plugin.Effect{c.effect}}})
			if kept := len(edits(t, a)) == 1; kept != c.kept || strings.Contains(a.retained, file.Path) != c.kept {
				t.Fatalf("the file is kept: %v, named: %q", kept, a.retained)
			}
		})
	}
}

// owned gives a callback's result the workspace as it is now.
func owned(a *App, m pluginResultMsg) pluginResultMsg {
	m.Owner, m.Draft, m.Digest, m.Target, m.Keys = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget(), keymapDigest(a.Config)
	return m
}

// TestAPackageOpensTheEditor gives the text back once, also to a callback whose own window closed meanwhile.
func TestAPackageOpensTheEditor(t *testing.T) {
	for how, c := range map[string]struct {
		editor []string
		prompt string
	}{
		"changed":   {writes("beta"), "1 beta true"},
		"unchanged": {writes(""), "1 alpha false"},
		"saved":     {[]string{"touch"}, "1 alpha saved"},
		"failed":    {[]string{"false"}, "1 failed"},
		"no editor": {nil, "1 failed"},
		"too large": {[]string{"sh", "-c", `head -c 400000 /dev/zero | tr '\0' '"' > "$1"`, "editor"}, "1 too_large"},
		"huge":      {[]string{"sh", "-c", `head -c 5000000 /dev/zero | tr '\0' 'a' > "$1"`, "editor"}, "1 too_large"},
		"not text":  {[]string{"sh", "-c", `printf '\377' > "$1"`, "editor"}, "1 failed"},
	} {
		t.Run(how, func(t *testing.T) {
			a := editingApp(t)
			a.Config.Editor = c.editor
			runWorkspace(t, a, a.runCommand("open alpha"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return a.Prompt.String() == c.prompt })
			}, strings.NewReader(""))
			if kept := len(edits(t, a)); (kept == 1) != (how != "changed" && how != "saved" && how != "unchanged" && how != "no editor") {
				t.Fatalf("%d files are left: %s", kept, a.notice)
			}
			if len(a.pluginQueries) != 0 || len(a.plugins.Surfaces().Index().Windows) != 0 {
				t.Fatalf("left behind: %v", a.pluginQueries)
			}
		})
	}
}

// TestTheEditorOfAPackageWaitsForTheReply opens the text asked for last when the reply is written, and tells the one
// before that it was dropped. so is one when another conversation is on screen by then. a reload drops one without a
// word.
func TestTheEditorOfAPackageWaitsForTheReply(t *testing.T) {
	a := editingApp(t)
	a.Config.Editor = writes("beta")
	a.busy = true
	runWorkspace(t, a, a.runCommand("open first"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		waits := func(text string) func() bool {
			return func() bool { return a.packageEdit != nil && a.packageEdit.text.Text == text }
		}
		if err := settled(ctx, loop, waits("first")); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("open second") })
		if err := settled(ctx, loop, func() bool { return waits("second")() && a.Prompt.String() == "1 cancelled" }); err != nil {
			return err
		}
		if a.editing || len(edits(t, a)) != 0 {
			t.Error("the editor opened during a reply")
		}
		loop(func() tea.Cmd { a.busy = false; return nil })
		if err := settled(ctx, loop, func() bool { return a.Prompt.String() == "2 beta true" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.busy = true; return a.runCommand("open elsewhere") })
		if err := settled(ctx, loop, waits("elsewhere")); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.Session.ID, a.busy = "another", false; return nil })
		if err := settled(ctx, loop, func() bool { return a.Prompt.String() == "3 cancelled" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.busy = true; return a.runCommand("open third") })
		if err := settled(ctx, loop, waits("third")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.reconcileWorkspaceQueries(true)
			a.busy = false
			return nil
		})
		return settled(ctx, loop, func() bool { return a.packageEdit == nil })
	}, strings.NewReader(""))
	if a.Prompt.String() != "3 cancelled" || len(edits(t, a)) != 0 {
		t.Fatalf("a dropped text was still opened: %q", a.Prompt.String())
	}
}

// TestAnEditorInsideACallNeedsADialog says so instead of opening one a decision would not wait for.
func TestAnEditorInsideACallNeedsADialog(t *testing.T) {
	a := editingApp(t)
	state := &workspaceQueryState{runtime: a.plugins, context: t.Context(), query: plugin.WorkspaceQuery{Kind: editKind, Invocation: "call"}, delivered: true}
	if a.startEdit(state); a.packageEdit != nil || a.editing {
		t.Fatal("the editor opened inside a call")
	}
}

// TestAnAgentsTextWaitsForTheUsersReply opens the editor from an agent's dialog only when the user's own reply is
// written. until then the dialog stays, and choosing something else there takes the wish back.
func TestAnAgentsTextWaitsForTheUsersReply(t *testing.T) {
	for _, instead := range []bool{false, true} {
		a := editingApp(t)
		a.Config.Editor = writes("beta")
		modelCalls(a, func(all string) string {
			if strings.Contains(all, "value of") {
				return "found it"
			}
			return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"alpha\"}}\n```"
		})
		agent, start, err := a.startConversation(conversationSpec{Prompt: "go", Label: "scout"}, func(conversationReport) {})
		if err != nil {
			t.Fatal(err)
		}
		runWorkspace(t, a, start, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return agent.held != nil }); err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.runCommand("pending") })
			if err := settled(ctx, loop, func() bool { return a.lent == agent && agent.opened("approve alpha") }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				a.shown.busy = true
				return presses(a, "g", "enter")
			})
			if err := settled(ctx, loop, func() bool { return a.packageEdit != nil && !a.editing && agent.opened("approve alpha") }); err != nil {
				return err
			}
			if instead {
				loop(func() tea.Cmd { return presses(a, "j", "enter") })
				if err := settled(ctx, loop, func() bool { return a.packageEdit == nil && a.lent == nil }); err != nil {
					return err
				}
			}
			loop(func() tea.Cmd { a.shown.busy = false; quiet(a); return nil })
			if instead {
				return settled(ctx, loop, func() bool { return agent.ended })
			}
			return settled(ctx, loop, func() bool { return agent.held != nil || agent.opened("approve beta") })
		}, strings.NewReader(""))
		if files := edits(t, a); len(files) != 0 {
			t.Fatalf("files are left: %v", files)
		}
	}
}
