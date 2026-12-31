package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// changer is a tool that says before the gates which file it changes.
const changer = `
wraith.tools.register("put", {
 description = "write a file", inline = true, free_text = true,
 parameters = { type = "object", properties = { path = { type = "string" }, content = { type = "string" }, expect = { type = "string" }, run = { type = "string" } } },
 prepare = function(ctx)
  assert(ctx.data.budget > 255)
  wraith.invocation.finish(ctx.invocation.id, { change = ctx.data.arguments, state = { said = "wrote it" } })
 end,
 run = function(ctx)
  if ctx.data.arguments.run == "fail" then return wraith.invocation.fail(ctx.invocation.id, "no luck") end
  if ctx.data.arguments.run == "watched" then watch() end
  wraith.invocation.finish(ctx.invocation.id, ctx.data.state.said)
 end,
})`

// watcher is a gate that notes what it is shown, and is another one when a call asks for it.
const watcher = `
SHOWN = {}
function watch()
 wraith.gates.remove("watch")
 wraith.gates.add("watch", function(ctx)
  local details = ctx.data.details
  if #details.text > 10000 then details.text = #details.text .. details.text:sub(-7) end
  SHOWN[#SHOWN + 1] = details
  wraith.invocation.finish(ctx.invocation.id, { decision = ctx.data.arguments.run == "deny" and "deny" or "allow" })
 end)
end
wraith.gates.add("watch", function() end)
watch()
wraith.commands.create("shown", function() wraith.prompt.set(wraith.json.encode(SHOWN)) end)`

// asker is a gate that shows the change of a call, takes the user's text for it and asks nothing about a saved one.
const asker = `
wraith.gates.add("ask", function(ctx)
 local id = ctx.invocation.id
 if ctx.data.edited then return wraith.invocation.finish(id, { decision = "allow", asked = true }) end
 wraith.ui.select({
  { id = "allow", label = "write" }, { id = "view", label = "view", view = { title = "the change", change = true } }, { id = "edit", label = "edit", edit = { change = true } },
 }, { title = "write " .. ctx.data.details.path:match("[^/]*$") .. "?", row = ctx.data.arguments.run == "row" and "a change waits" or nil, enter = "edit" }, function(answer)
  if answer.data.cancelled then return wraith.invocation.finish(id, { decision = "deny", text = answer.data.reason or "left" }) end
  if answer.data.edited then return wraith.invocation.finish(id, { decision = "replace", asked = true, change = true }) end
  wraith.invocation.finish(id, { decision = "allow", asked = true })
 end)
end)`

// changes is a conversation whose assistant may call the put tool, in a folder of its own.
func changes(t *testing.T, gates string) *App {
	t.Helper()
	a := pluginFixture(t, changer+gates)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory, a.Session.Directory = a.Directory, a.Directory
	a.Config.Context, a.Info.ContextWindow = 1<<20, 1<<20
	a.width, a.height = 120, 40
	quiet(a)
	modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	return a
}

// TestTheUserEditsAChangeBeforeItIsWritten in their editor, from the question or with one key from its row. what they
// saved is written without another question, unless the file is another by then: the text is kept in a file.
func TestTheUserEditsAChangeBeforeItIsWritten(t *testing.T) {
	long := strings.Repeat("0123456789abcde\n", 40000)
	for how, c := range map[string]struct {
		run, saves, before string
		holds, told        string
		kept               int
	}{
		"saved":           {"", "mine", "", "mine\n", "the user changed your text", 0},
		"from the row":    {"row", "mine", "", "mine\n", "the user changed your text", 0},
		"large":           {"", long, "", long, "the user changed your text", 0},
		"left as it was":  {"", "", "", "from the tool", "wrote it", 0},
		"set back":        {"", "as before", "as before\n", "as before\n", "the user set the text back", 0},
		"changed by then": {"", "mine", "older\n", "somebody's", "notes.ini changed while the change waited", 1},
	} {
		t.Run(how, func(t *testing.T) {
			a := changes(t, asker)
			file, saved := filepath.Join(a.Directory, "notes.ini"), filepath.Join(t.TempDir(), "saved")
			if c.before != "" {
				if err := os.WriteFile(file, []byte(c.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(saved, []byte(strings.TrimSuffix(c.saves, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			script := `case "$1" in *.ini) ;; *) exit 1 ;; esac; [ "$WRAITH_FILE" = ` + file + ` ] || exit 1; cp "$0" "$1"`
			if c.saves == "" {
				script = `echo >> "$1"`
			}
			if how == "changed by then" {
				script += `; printf "somebody's" > ` + file
			}
			a.Config.Editor = []string{"sh", "-c", script, saved}
			cmd, id := makes(a, "put", `{"path":"notes.ini","content":"from the tool","run":"`+c.run+`"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				asked := func() bool { return a.opened("write notes.ini?") }
				if c.run == "row" {
					if err := settled(ctx, loop, func() bool { return a.held != nil }); err != nil {
						return err
					}
					loop(func() tea.Cmd {
						a.focus, a.chatCursor = "chat", 0
						lines := a.transcript(a.chatWidth())
						for lines[a.chatCursor].Section != "waiting" {
							a.chatCursor++
						}
						return presses(a, "enter")
					})
				} else {
					if err := settled(ctx, loop, asked); err != nil {
						return err
					}
					loop(func() tea.Cmd { return presses(a, "j", "enter") })
					if err := settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "change-preview" }); err != nil {
						return err
					}
					loop(func() tea.Cmd {
						if screen := ansi.Strip(a.View()); !strings.Contains(screen, "from the tool") || !strings.Contains(screen, strings.TrimSpace(c.before)) {
							t.Errorf("the change is shown as\n%s", screen)
						}
						return presses(a, ":", "q", "enter")
					})
					if err := settled(ctx, loop, asked); err != nil {
						return err
					}
					loop(func() tea.Cmd { return presses(a, "j", "enter") })
				}
				if c.saves == "" {
					if err := settled(ctx, loop, func() bool { return !a.editing && strings.Contains(a.notice, "nothing was changed") && asked() }); err != nil {
						return err
					}
					loop(func() tea.Cmd { return presses(a, "k", "k", "enter") })
				}
				return settled(ctx, loop, func() bool {
					return !a.busy && a.taken() == nil && a.historyWork == nil && len(answersTo(a.Session, id)) == 1
				})
			}, strings.NewReader(""))
			if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, c.told) || len(edits(t, a)) != c.kept {
				t.Errorf("told %.300q, files %v", told, edits(t, a))
			}
			if data, _ := os.ReadFile(file); string(data) != c.holds {
				t.Errorf("the file holds %.80q", data)
			}
			for _, m := range a.Session.Messages {
				if m.Evidence != nil && c.told == "the user changed your text" && !strings.Contains(m.Evidence.Diff, "+"+c.holds[:4]) {
					t.Errorf("the row shows %.200q", m.Evidence.Diff)
				}
			}
			if c.kept == 1 {
				if text, _ := os.ReadFile(edits(t, a)[0]); string(text) != "mine\n" || !strings.Contains(a.retained, edits(t, a)[0]) {
					t.Errorf("%q is kept, the user is told %q", text, a.retained)
				}
			}
		})
	}
}

// TestALateLookLeavesTheUsersTextAlone when the call was looked at anew before its answer came.
func TestALateLookLeavesTheUsersTextAlone(t *testing.T) {
	a := changes(t, asker)
	cmd, _ := makes(a, "put", `{"path":"notes.ini","content":"from the tool"}`)
	perform(a, tea.Batch(a.watchPluginInvocations(a.plugins), cmd))
	call := a.taken()
	var late tea.Msg
	for late == nil {
		var msg tea.Msg
		select {
		case msg = <-a.events:
		case <-time.After(5 * time.Second):
			t.Fatal("the call was not looked at")
		}
		said := msg
		if work, wrapped := msg.(workMsg); wrapped {
			said = work.Msg
		}
		if _, answers := said.(packageReplyMsg); answers {
			late = msg
			break
		}
		_, next := a.Update(msg)
		perform(a, next)
	}
	target := filepath.Join(a.Directory, "notes.ini")
	call.gating.text = &savedText{target: target, arguments: call.Arguments, content: "mine\n"}
	private(a, "OTHER=value")
	a.popup = nil
	_, next := a.Update(tick(time.Now()))
	plays(t, a, tea.Batch(next, func() tea.Msg { return late }), "the question", func() bool { return a.asking() != nil })
	if call.gating.text == nil || call.prepared.change.Content != "mine\n" || a.retained != "" {
		t.Fatalf("the text is gone: %+v %q", call.prepared.change, a.retained)
	}
}

// TestAQuestionAboutNoChangeIsNotAsked when an item would show one, or edit one that is already allowed.
func TestAQuestionAboutNoChangeIsNotAsked(t *testing.T) {
	for tool, c := range map[string]struct{ source, told string }{
		"look": {`
 prepare = function(ctx) wraith.invocation.finish(ctx.invocation.id, { details = { kind = "read", text = "x", path = "/notes" } }) end,
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "looked") end,
})` + asker, "the call changes no file"},
		"late": {`
 prepare = function(ctx) wraith.invocation.finish(ctx.invocation.id, { change = { path = "late", content = "from the tool" } }) end,
 run = function(ctx)
  wraith.ui.select({ { id = "edit", label = "edit", edit = { change = true } } }, { title = "edit it?" }, function(answer)
   wraith.invocation.finish(ctx.invocation.id, answer.data.reason or "edited")
  end)
 end,
})`, "the change is already allowed as it is"},
	} {
		a := changes(t, `
wraith.tools.register("`+tool+`", { description = "look", inline = true, long = true, parameters = { type = "object" },`+c.source)
		a.gates = nil
		cmd, id := makes(a, tool, `{}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
		})
		if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, c.told) {
			t.Errorf("%s: %s", tool, told)
		}
	}
}

// TestACallWithoutRoomForItsReplyIsNotAskedAbout before a compaction made some.
func TestACallWithoutRoomForItsReplyIsNotAskedAbout(t *testing.T) {
	a := changes(t, asker)
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: strings.Repeat("long context ", 1<<18)})
	makes(a, "put", `{"path":"notes","content":"x"}`)
	call := a.taken()
	if call == nil || call.gating.began != nil || a.asking() != nil {
		t.Fatalf("%s %q", a.popup.Asks.label, a.notice)
	}
}

// TestAChangeIsKnownBeforeTheGates and is written exactly as they were shown it once all allowed it, and not at all
// when one refuses, the tool fails or the gates are not the ones that allowed it any more.
func TestAChangeIsKnownBeforeTheGates(t *testing.T) {
	a := changes(t, watcher)
	private(a, "TARGET=private.example")
	a.popup = nil
	file := func(name string) string { return filepath.Join(a.Directory, name) }
	if err := os.WriteFile(file("same"), []byte("as it is\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file("notes"), file("link")); err != nil {
		t.Fatal(err)
	}

	answer := said("looking")
	for _, arguments := range []map[string]string{
		{"path": "notes", "content": "one wraith::TARGET\n"},
		{"path": "link", "content": "one\ntwo\n"},
		{"path": "refused", "content": "x", "run": "deny"},
		{"path": "failed", "content": "x", "run": "fail"},
		{"path": "same", "content": "as it is\n"},
		{"path": "same", "content": "other\n", "expect": "older"},
		{"path": "long", "content": strings.Repeat("a line\n", 20000)},
		{"path": "unwatched", "content": "x", "run": "watched"},
	} {
		written, _ := json.Marshal(arguments)
		answer.Calls = append(answer.Calls, session.Call{Name: "put", Arguments: written})
	}
	cmd := a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})
	var told []string
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool {
			told = nil
			for _, m := range a.Session.Messages {
				if m.Role == "notice" {
					told = append(told, m.Content)
				}
			}
			return !a.busy && a.historyWork == nil && len(told) == 8
		}); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("shown") })
		return settled(ctx, loop, func() bool { return a.Prompt.String() != "" })
	})

	for i, want := range []string{"wrote it", "wrote it", "it is not allowed", "no luck", "already holds exactly this text", "changed since it was read", "wrote it", "something changed in the workspace"} {
		if !strings.Contains(told[i], want) {
			t.Errorf("call %d is told %q", i, told[i])
		}
	}
	for name, want := range map[string]string{"notes": "one\ntwo\n", "same": "as it is\n", "long": strings.Repeat("a line\n", 20000), "refused": "", "failed": "", "unwatched": ""} {
		if data, _ := os.ReadFile(file(name)); string(data) != want {
			t.Errorf("%s holds %.80q", name, data)
		}
	}
	var shown []callDetails
	if err := json.Unmarshal([]byte(a.Prompt.String()), &shown); err != nil || len(shown) != 6 {
		t.Fatalf("%d shown: %v", len(shown), err)
	}
	if one := shown[0]; one.Kind != "diff" || one.Path != file("notes") || *one.Added != 1 || *one.Removed != 0 || one.Cut || !strings.Contains(one.Text, "+one wraith::TARGET") {
		t.Errorf("the first change is shown as %+v", one)
	}
	if two := shown[1]; two.Path != file("notes") || *two.Added != 2 || *two.Removed != 1 || !strings.Contains(two.Text, "-one wraith::TARGET") {
		t.Errorf("the change after it is shown as %+v", two)
	}
	if long := shown[4]; !long.Cut || *long.Added != 20000 || !strings.HasPrefix(long.Text, "655") || !strings.HasSuffix(long.Text, "a line\n") {
		t.Errorf("a long change is shown as %+v", long)
	}
}
