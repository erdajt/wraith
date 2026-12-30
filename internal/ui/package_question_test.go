package ui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
)

// askingGate is an approval written as a package: it asks about every call, can change it and says what was decided.
const askingGate = `
wraith.gates.add("approval", function(ctx)
 local id, arguments = ctx.invocation.id, ctx.data.arguments
 local on = arguments.key or arguments.command
 local ask
 ask = function()
  wraith.ui.select({ { id = "allow", label = "run" }, { id = "change", label = "change" }, { id = "look", label = "look" }, { id = "reject", label = "reject" } },
   { title = "approve " .. on, label = "approval", safe = "look", row = on:find("row") and "wants " .. on or nil }, function(answer)
   local said = answer.data
   if said.reason then return wraith.invocation.finish(id, { decision = "deny", text = said.reason }) end
   if said.item_id == "look" then error("nothing to look at") end
   if on == "later" then return wraith.timer.start(150, function() wraith.invocation.finish(id, { decision = "allow", asked = true }) end) end
   if on == "words" then wraith.prompt.set("from the answer") wraith.config.setup({ leader = "," }) end
   if said.item_id == "allow" then return wraith.invocation.finish(id, { decision = "allow", asked = true }) end
   if said.item_id ~= "change" then return wraith.invocation.finish(id, { decision = "stop", asked = true, text = "rejected" }) end
   wraith.ui.input({ title = "another key", initial = on }, function(typed)
    if typed.data.cancelled then return ask() end
    wraith.invocation.finish(id, { decision = "replace", arguments = { key = typed.data.value } })
   end)
  end)
  if on == "twice" then wraith.ui.select({ "one" }, {}, function(second) wraith.notify("second: " .. second.data.reason) end) end
 end
 ask()
end)
wraith.events.on("approval.gone", function() wraith.gates.remove("approval") end)
wraith.commands.create("ask", function(ctx)
 wraith.ui.select({ "one" }, { title = "plain", row = ctx.argument ~= "" and ctx.argument or nil }, function(answer) wraith.notify("plain: " .. (answer.data.reason or answer.data.value)) end)
end, "ask", { arguments = true })
`

// packaged is a conversation in dangerous mode whose calls a package asks the user about.
func packaged(t *testing.T) *App {
	t.Helper()
	a, _ := gatedApp(t)
	loadPlugins(t, a, gatedTools+askingGate)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.dangerous, a.width, a.height = true, 100, 30
	quiet(a)
	return a
}

// presses hands keys to the workspace as a terminal does, one directly after the other.
func presses(a *App, keys ...string) tea.Cmd {
	cmds := []tea.Cmd{}
	for _, name := range keys {
		k := key(name)
		switch name {
		case "enter":
			k = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			k = tea.KeyMsg{Type: tea.KeyEsc}
		case "ctrl+c":
			k = tea.KeyMsg{Type: tea.KeyCtrlC}
		}
		_, cmd := a.Update(k)
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// opened reports whether the dialog titled title is on top of the conversation and takes keys.
func (c *conversation) opened(title string) bool {
	return c.asking() != nil && !c.asking().answered && strings.HasSuffix(c.popup.Title, title)
}

// TestAPackageAsksTheUserAboutACall opens its dialog over an empty screen, does what the user chose, and lets one
// dialog follow another without a key getting through in between.
func TestAPackageAsksTheUserAboutACall(t *testing.T) {
	for how, c := range map[string]struct {
		keys [][]string
		told string
		ran  bool
	}{
		"allow":                 {[][]string{{"enter", "enter", "j"}}, "value of alpha", true},
		"later":                 {[][]string{{"enter"}}, "value of later", true},
		"reject":                {[][]string{{"G", "enter"}}, "rejected", false},
		"left":                  {[][]string{{"esc"}}, "rejected", false},
		"searched":              {[][]string{{"/", "r", "e", "j", "enter"}}, "rejected", false},
		"broken":                {[][]string{{"j", "j", "enter"}}, "nothing to look at", false},
		"interrupted":           {[][]string{{"ctrl+c"}}, "", false},
		"changed":               {[][]string{{"j", "enter", "j"}, {"x", "enter", "enter"}, {"enter"}}, "value of alphax", true},
		"changed after another": {[][]string{{"j", "enter"}, {"esc", "esc"}, {"enter"}}, "value of alpha", true},
	} {
		t.Run(how, func(t *testing.T) {
			a := packaged(t)
			titles := []string{"approve alpha", "another key", "approve alpha"}
			if how == "changed" {
				titles[2] = "approve alphax"
			}
			on := "alpha"
			if how == "later" {
				on, titles[0] = how, "approve later"
			}
			cmd, id := makes(a, "lookup", `{"key":"`+on+`"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for i, keys := range c.keys {
					if err := settled(ctx, loop, func() bool { return a.opened(titles[i]) }); err != nil {
						return fmt.Errorf("%s: %w", titles[i], err)
					}
					loop(func() tea.Cmd {
						if view := a.View(); !strings.Contains(view, titles[i]) || strings.Contains(view, "looking") {
							t.Errorf("the dialog is not alone on the screen:\n%s", view)
						}
						if said := a.activity(a.conversation).text(a.conversation); i == 0 && said != "approval · waiting for approval" {
							t.Errorf("the status line says %q", said)
						}
						cmd := presses(a, keys...)
						if how == "allow" && a.popup.Index != 0 {
							t.Error("an answered dialog takes keys")
						}
						quiet(a)
						return cmd
					})
				}
				if how == "later" {
					if err := settled(ctx, loop, func() bool {
						return a.popup == nil && a.activity(a.conversation).text(a.conversation) == "waiting for the approval check"
					}); err != nil {
						return fmt.Errorf("the dialog stays although it is answered: %w", err)
					}
				}
				return settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
			})
			told := answersTo(a.Session, id)[0]
			if !strings.Contains(told.Content, c.told) || (told.Evidence != nil && told.Evidence.Error == "") != c.ran || a.popup != nil || a.held != nil || a.Prompt.String() != "" {
				t.Fatalf("%+v · popup %v · prompt %q", told, a.popup, a.Prompt.String())
			}
		})
	}
}

// TestADialogOfACallWaitsForTheUser holds it while the user types, starts it where nothing runs, keeps one with a row
// in the conversation, and refuses a second one.
func TestADialogOfACallWaitsForTheUser(t *testing.T) {
	for how, c := range map[string]struct {
		key, open string
		index     int
	}{"a draft": {"alpha", "", 2}, "asked for": {"alpha", "pending", 0}, "a row": {"row", "pending", 0}, "twice": {"twice", "", 0}} {
		t.Run(how, func(t *testing.T) {
			a := packaged(t)
			if how == "a draft" || how == "asked for" {
				a.Prompt.Set("half a thought")
			}
			cmd, _ := makes(a, "lookup", `{"key":"`+c.key+`"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if how == "twice" {
					return settled(ctx, loop, func() bool { return a.opened("approve twice") && a.notice == "second: busy" })
				}
				if err := settled(ctx, loop, func() bool { return a.held != nil && a.waiting() == "approval" }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					lines := a.transcript(a.chatWidth())
					if row := lines[len(lines)-1]; (row.Section == "waiting") != (how == "a row") || how == "a row" && !strings.Contains(row.Text, "wants row") {
						t.Errorf("the last row is %+v", row)
					}
					a.openHeld(false)
					if a.popup != nil {
						t.Error("the dialog opened over what the user does")
					}
					if c.open != "" {
						return a.runCommand(c.open)
					}
					a.Prompt.Set("")
					quiet(a)
					return a.openHeld(false)
				})
				return settled(ctx, loop, func() bool { return a.opened("approve " + c.key) })
			})
			if a.popup.Index != c.index {
				t.Fatalf("it starts on item %d", a.popup.Index)
			}
		})
	}
}

// TestADialogGoesWithItsCall takes it away, held or open, however the call ended, and runs its callback never.
func TestADialogGoesWithItsCall(t *testing.T) {
	for how, told := range map[string]string{"stopped": "", "a new prompt": "", "the gate removed": "the approval check is gone", "loaded again": ""} {
		for _, held := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s held %t", how, held), func(t *testing.T) {
				a := packaged(t)
				key := map[bool]string{true: "row", false: "alpha"}[held]
				cmd, id := makes(a, "lookup", `{"key":"`+key+`"}`)
				var before *packageDialog
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := settled(ctx, loop, func() bool { return a.held != nil || a.opened("approve alpha") }); err != nil {
						return err
					}
					loop(func() tea.Cmd {
						before = a.asking()
						if held {
							before = a.held.dialog
						}
						switch how {
						case "stopped":
							a.interrupt()
						case "a new prompt":
							a.Prompt.Set("something else")
							return a.submit()
						case "the gate removed":
							return a.callPlugin("", "approval.gone", "")
						default:
							old := a.plugins
							loadPlugins(t, a, gatedTools+askingGate)
							old.Close()
							return a.watchPluginInvocations(a.plugins)
						}
						return nil
					})
					if how == "loaded again" {
						return settled(ctx, loop, func() bool {
							return a.asking() != nil && a.asking().runtime == a.plugins || a.held != nil && a.held.dialog.runtime == a.plugins
						})
					}
					return settled(ctx, loop, func() bool {
						return !a.busy && a.taken() == nil && len(answersTo(a.Session, id)) == 1 && a.popup == nil && a.held == nil
					})
				})
				if before.answered {
					t.Fatal("the package was given an answer nobody gave")
				}
				if how != "loaded again" && !strings.Contains(answersTo(a.Session, id)[0].Content, told) {
					t.Fatalf("%+v", answersTo(a.Session, id)[0])
				}
			})
		}
	}
}

// TestTwoAgentsAskOneAfterTheOther lends the screen to one until it is answered to the end, second dialog and all, and
// only then to the other.
func TestTwoAgentsAskOneAfterTheOther(t *testing.T) {
	a := packaged(t)
	modelCalls(a, func(all string) string {
		if strings.Contains(all, "value of") {
			return "found it"
		}
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"alpha\"}}\n```"
	})
	reported := map[string]conversationReport{}
	agents := []*conversation{}
	start := func(label string) tea.Cmd {
		c, cmd, err := a.startConversation(conversationSpec{Prompt: "go", Label: label}, func(r conversationReport) { reported[label] = r })
		if err != nil {
			t.Fatal(err)
		}
		c.Session.Created = time.Unix(int64(len(agents)), 0)
		agents = append(agents, c)
		return cmd
	}
	a.Prompt.Set("a draft")
	runWorkspace(t, a, tea.Batch(start("scout"), start("smith")), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return agents[0].held != nil && agents[1].held != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("pending") })
		for _, step := range []struct {
			who   int
			title string
			keys  []string
		}{{0, "scout · approve alpha", []string{"j", "enter"}}, {0, "scout · another key", []string{"esc", "esc"}}, {0, "scout · approve alpha", []string{"enter"}}, {1, "smith · approve alpha", []string{"g", "enter"}}} {
			if err := settled(ctx, loop, func() bool {
				if step.who == 0 && a.lent != nil && a.lent != agents[0] {
					t.Error("the other agent got in between")
				}
				if a.lent == nil {
					quiet(a)
				} else if a.lent.popup == nil {
					t.Error("an agent keeps the screen without a dialog")
				}
				return a.lent == agents[step.who] && a.lent.opened(step.title)
			}); err != nil {
				return fmt.Errorf("%s: %w", step.title, err)
			}
			loop(func() tea.Cmd {
				a.Prompt.Set("")
				return presses(a, step.keys...)
			})
		}
		return settled(ctx, loop, func() bool { return len(reported) == 2 && a.lent == nil })
	})
	for label, r := range reported {
		if !strings.Contains(r.Reply, "found it") {
			t.Errorf("%s reports %+v", label, r)
		}
	}
}

// TestADialogOutsideACallCannotWait opens as it always did, and is refused when it asks to wait.
func TestADialogOutsideACallCannotWait(t *testing.T) {
	for argument, want := range map[string]string{"": "plain: one", " here": "plain: label, row, safe, hint, body, view and edit are for a dialog of a call"} {
		a := packaged(t)
		runWorkspace(t, a, a.runCommand("ask"+argument), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if argument == "" {
				if err := settled(ctx, loop, func() bool { return a.pluginDialog != nil }); err != nil {
					return err
				}
				loop(func() tea.Cmd { return presses(a, "enter") })
			}
			return settled(ctx, loop, func() bool { return a.notice == want })
		})
	}
}

// TestAToolAsksBeforeAndWhileItAnswers makes both dialogs questions of the call and gives the tool what was typed.
func TestAToolAsksBeforeAndWhileItAnswers(t *testing.T) {
	a := packaged(t)
	loadPlugins(t, a, `
wraith.tools.register("choose", {
 description = "ask the user", inline = true, long = true, parameters = { type = "object" },
 prepare = function(ctx)
  local id = ctx.invocation.id
  wraith.ui.select({ "left", "right" }, { title = "which side" }, function(answer) wraith.invocation.finish(id, { state = answer.data.index }) end)
 end,
 run = function(ctx)
  local id, side = ctx.invocation.id, ctx.data.state
  wraith.ui.input({ title = "how far" }, function(typed) wraith.invocation.finish(id, "side " .. side .. ", " .. typed.data.value) end)
 end,
})`)
	a.Client, a.gates = a.providerClient(a.Config), nil
	modelCalls(a, func(string) string { return "noted" })
	cmd, id := makes(a, "choose", `{}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for _, step := range []struct {
			title string
			keys  []string
		}{{"which side", []string{"j", "enter"}}, {"how far", []string{"9", "j", "enter"}}} {
			if err := settled(ctx, loop, func() bool { return a.opened(step.title) }); err != nil {
				return fmt.Errorf("%s: %w", step.title, err)
			}
			loop(func() tea.Cmd {
				if a.workingStatus(false) {
					t.Error("the status line says that something works while the user is asked")
				}
				if mode := a.inputMode(); (mode == "buffer.insert") != (step.title == "how far") {
					t.Errorf("mappings of %s apply", mode)
				}
				cmd := presses(a, step.keys...)
				quiet(a)
				return cmd
			})
		}
		return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
	})
	if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "side 2, 9j") {
		t.Fatalf("the tool answered %s", told)
	}
}

// showing is a gate that shows what it asks about, longer than any screen, and lets the user read it in full.
const showing = `
wraith.gates.add("approval", function(ctx)
 local lines = { "the command", "  " .. ctx.data.arguments.key .. ("  word"):rep(60) }
 for i = 1, 60 do lines[#lines + 1] = "line " .. i end
 local id = ctx.invocation.id
 wraith.ui.select({ { id = "allow", label = "run" }, { id = "view", label = "view it all", view = { title = "in full", text = table.concat(lines, "\n") } }, { id = "reject", label = "reject" } },
  { title = "approve it", hint = "esc rejects", body = { lines = lines, spans = { { start = { line = 0, column = 4 }, ["end"] = { line = 1, column = 4 }, style = { foreground = "warn" } } } } },
  function(answer) wraith.invocation.finish(id, { decision = answer.data.item_id == "allow" and "allow" or "stop", asked = true }) end)
end)
wraith.events.on("approval.gone", function() wraith.gates.remove("approval") end)
`

// TestAChoiceShowsWhatItIsAbout keeps every choice in view on small screens, says how much is not shown, and returns
// from the full text to the item it was opened from, unless the call has gone on meanwhile.
func TestAChoiceShowsWhatItIsAbout(t *testing.T) {
	a := packaged(t)
	loadPlugins(t, a, gatedTools+showing)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.opened("approve it") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			for _, size := range [][2]int{{100, 30}, {80, 24}, {50, 18}, {200, 80}} {
				a.width, a.height = size[0], size[1]
				view := ansi.Strip(a.View())
				shown := strings.Count(view, "line ")
				var more int
				if at := strings.Index(view, "… "); at >= 0 {
					fmt.Sscanf(view[at:], "… %d more lines", &more)
				}
				rows := len(a.asking().rows)
				if above := rows - 60; shown > 0 && shown+above+more != rows || shown == 0 && more < 60 || more == 0 {
					t.Errorf("at %v %d of %d rows and %d lines are told of", size, more, rows, shown)
				}
				if slices.ContainsFunc(a.asking().rows, func(row string) bool { return ansi.StringWidth(row) > min(size[0]-6, 110)-4 }) {
					t.Errorf("at %v a row is wider than the dialog", size)
				}
				for _, part := range []string{"the command", "› run", "view it all", "reject", "esc rejects"} {
					if !strings.Contains(view, part) {
						t.Errorf("at %v there is no %q:\n%s", size, part, view)
					}
				}
			}
			presses(a, "j", "enter")
			if a.popup.Preview == nil || !strings.Contains(a.View(), "line 9") || a.asking().answered {
				t.Errorf("the full text is not shown:\n%s", a.View())
			}
			presses(a, "q")
			if !a.opened("approve it") || a.popup.Index != 1 {
				t.Errorf("it does not return to the choice it came from")
			}
			presses(a, "enter")
			return a.callPlugin("", "approval.gone", "")
		})
		return settled(ctx, loop, func() bool { return !a.busy && a.popup == nil && len(answersTo(a.Session, id)) == 1 })
	})
}

// TestABodyKeepsEveryCharacter wraps after a space where it can and loses neither indentation, spaces nor styles.
func TestABodyKeepsEveryCharacter(t *testing.T) {
	p := palettes["rose-pine"]
	for _, c := range []struct {
		line string
		rows []string
	}{
		{"", []string{""}},
		{"rm -rf  \"a    b\" c", []string{"rm -rf  ", "\"a    b\" c"}},
		{"  one two three", []string{"  one two ", "three"}},
		{"averyveryverylongword x", []string{"averyveryv", "erylongwor", "d x"}},
		{"世界世界世界", []string{"世界世界世", "界"}},
	} {
		styled := plugin.SurfaceSpan{End: plugin.SurfacePosition{Column: len([]rune(c.line))}, Style: plugin.SurfaceStyle{Bold: true}}
		rows := bodyRows(plugin.DialogBody{Lines: []string{c.line}, Spans: []plugin.SurfaceSpan{styled}}, 10, p)
		plain := make([]string, len(rows))
		for i, row := range rows {
			plain[i] = ansi.Strip(row)
			if ansi.StringWidth(row) > 10 || c.line != "" && !strings.Contains(row, ";1m") {
				t.Errorf("%q", row)
			}
		}
		if !slices.Equal(plain, c.rows) {
			t.Errorf("%q is shown as %q", c.line, plain)
		}
	}
}

// TestAnAnswerThePackageCannotBeGivenRefusesTheCall ends the question instead of leaving a call that nothing decides.
func TestAnAnswerThePackageCannotBeGivenRefusesTheCall(t *testing.T) {
	a := packaged(t)
	cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.opened("approve alpha") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			d := a.asking()
			d.answered = true
			return a.submitPluginDecision(pluginDecisionMsg{runtime: d.runtime, dialog: d.spec, data: map[string]any{"value": strings.Repeat("x", 2<<20)}, answers: d})
		})
		return settled(ctx, loop, func() bool { return a.popup == nil && len(answersTo(a.Session, id)) == 1 })
	})
	if told := answersTo(a.Session, id)[0]; told.Evidence != nil || !strings.Contains(told.Content, "the approval check failed") {
		t.Fatalf("%+v", told)
	}
}

// TestAnAnswerCanActOnTheWorkspace lets its callback change the draft and the settings as one of any other dialog can,
// before it decides or asks again, on screen and for an agent.
func TestAnAnswerCanActOnTheWorkspace(t *testing.T) {
	for _, agent := range []bool{false, true} {
		t.Run(fmt.Sprintf("agent %t", agent), func(t *testing.T) {
			a := packaged(t)
			reply := func(all string) string {
				if strings.Contains(all, "value of") {
					return "found it"
				}
				return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"words\"}}\n```"
			}
			modelCalls(a, reply)
			asks, id, change := a.conversation, "", "j"
			var first tea.Cmd
			if agent {
				var err error
				if asks, first, err = a.startConversation(conversationSpec{Prompt: "go"}, func(conversationReport) {}); err != nil {
					t.Fatal(err)
				}
				change = "k"
			} else {
				first, id = makes(a, "lookup", `{"key":"words"}`)
			}
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for _, step := range []struct {
					title string
					keys  []string
				}{{"approve words", []string{change, "enter"}}, {"another key", []string{"esc", "esc"}}, {"approve words", []string{"enter"}}} {
					if err := settled(ctx, loop, func() bool { return asks.opened(step.title) && (!agent || a.lent == asks) }); err != nil {
						return fmt.Errorf("%s: %w", step.title, err)
					}
					loop(func() tea.Cmd {
						if step.title == "another key" && (a.Prompt.String() != "from the answer" || a.Config.Leader != ",") {
							t.Errorf("the callback changed nothing: %q %q", a.Prompt.String(), a.Config.Leader)
						}
						a.Prompt.Set("")
						a.within(asks, func() tea.Cmd { modelCalls(a, reply); return nil })
						return presses(a, step.keys...)
					})
				}
				return settled(ctx, loop, func() bool { return asks.popup == nil && a.lent == nil && asks.taken() == nil && !asks.busy })
			})
			if !agent {
				if told := answersTo(a.Session, id)[0]; !strings.Contains(told.Content, "value of words") {
					t.Fatalf("%+v", told)
				}
			}
			if a.Prompt.String() != "from the answer" {
				t.Fatalf("the last answer changed nothing: %q", a.Prompt.String())
			}
		})
	}
}

// TestMappedKeysReachADialogOfACall moves and edits with the user's own mappings, and still takes nothing from a package.
func TestMappedKeysReachADialogOfACall(t *testing.T) {
	a := packaged(t)
	loadPlugins(t, a, gatedTools+askingGate+`
wraith.keymap.set("picker", "x", { keys = "j" }, "down")
wraith.keymap.set("buffer.insert", "jk", { keys = "<Esc>" }, "leave")
`)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.opened("approve alpha") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if a.feedInput("<CR>"); a.asking().answered {
				t.Error("a package answered for the user")
			}
			return presses(a, "x", "enter")
		})
		if err := settled(ctx, loop, func() bool { return a.opened("another key") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			presses(a, "b", "j", "k")
			if a.popup.Input.Mode != "normal" || a.popup.Input.String() != "alphab" {
				t.Errorf("mode %s, text %q", a.popup.Input.Mode, a.popup.Input.String())
			}
			return presses(a, "enter")
		})
		if err := settled(ctx, loop, func() bool { return a.opened("approve alphab") || a.held != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.popup = nil; a.interrupt(); return nil })
		return settled(ctx, loop, func() bool { return a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
	})
}

// TestAKeyOfAPackageChoosesNothingAboutACall keeps a package from putting another choice on a key the user presses. what
// the user mapped still counts, and so does the key under a mapping that is left out.
func TestAKeyOfAPackageChoosesNothingAboutACall(t *testing.T) {
	a := packaged(t)
	loadPlugins(t, a, gatedTools+askingGate+`
wraith.keymap.set("picker", "z", { keys = "j" }, "down")
package.preload.keys = function() return { setup = function()
 wraith.keymap.set("picker", "x", { keys = "<CR>" }, "choose")
 wraith.keymap.set("picker", "j", { keys = "jj" }, "two down")
 wraith.keymap.set("*", "n", { keys = "<CR>" }, "choose")
end } end
wraith.plugins.load("keys")
`)
	quiet(a)
	a.popup = &menu{Items: []item{{Label: "one"}}}
	if match := a.lookupSurfaceKeys([]string{"j"}); match.Input != "jj" {
		t.Fatalf("another list does not know the mapping of the package: %+v", match)
	}
	a.popup = nil
	cmd, _ := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.opened("approve alpha") }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			for i, key := range []string{"x", "n", "j", "z"} {
				if presses(a, key); a.asking().answered || a.popup.Index != max(0, i-1) {
					t.Errorf("%s: answered %t at %d", key, a.asking().answered, a.popup.Index)
				}
			}
			a.interrupt()
			return nil
		})
		return settled(ctx, loop, func() bool { return a.taken() == nil })
	})
}

// TestAQuestionColoursPrivateValues wherever they stand in its body, over the colours the package gave.
func TestAQuestionColoursPrivateValues(t *testing.T) {
	a := packaged(t)
	a.environmentCommand("set TARGET=private.example", false)
	spec := plugin.Dialog{Items: []plugin.DialogItem{{ID: "run", Label: "run"}}, Body: plugin.DialogBody{Lines: []string{"", "é at private.example,", "", "private.example"}, Spans: []plugin.SurfaceSpan{{End: plugin.SurfacePosition{Line: 3, Column: 15}}}}}
	body := a.withValues(spec)
	want := [][2]plugin.SurfacePosition{{{Line: 1, Column: 5}, {Line: 1, Column: 20}}, {{Line: 3}, {Line: 3, Column: 15}}}
	if len(body.Spans) != 3 || len(spec.Body.Spans) != 1 {
		t.Fatalf("%+v", body.Spans)
	}
	for i, span := range body.Spans[1:] {
		if span.Start != want[i][0] || span.End != want[i][1] || span.Style.Foreground != "variable" {
			t.Errorf("%+v", span)
		}
	}
	a.packageQuestion(&packageDialog{spec: spec}).open()
	a.questionFrame()
	if coloured := surfaceStyle("private.example", plugin.SurfaceStyle{Foreground: "variable"}, a.Config.Palette()); strings.Count(strings.Join(a.asking().rows, "\n"), coloured) != 2 {
		t.Fatalf("%q", a.asking().rows)
	}
}

// TestNoMappingDecidesAnApproval keeps a mapping, which a package can make too, from answering what wraith itself asks.
func TestNoMappingDecidesAnApproval(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, gatedTools+`wraith.keymap.set("picker", "<Esc>", { keys = "g<CR>" }, "approve") wraith.keymap.set("picker", "n", { keys = "g<CR>" }, "approve")`)
	quiet(a)
	makes(a, "request_command", gatedCalls["request_command"])
	for _, key := range []string{"n", "esc"} {
		if presses(a, key); a.popup == nil || a.popup.Kind != "approval" || len(a.jobs.Snapshot()) != 0 {
			t.Fatalf("%s decided the approval: %s", key, a.notice)
		}
	}
}

// TestADialogThatFollowsWaitsWhenTheUserTypes keeps the enter that ends a prompt from answering a question that comes up
// while the answer before it still changes something.
func TestADialogThatFollowsWaitsWhenTheUserTypes(t *testing.T) {
	probed, release := make(chan bool, 8), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probed <- true
		select {
		case <-release:
		case <-r.Context().Done():
		}
		http.Error(w, "{}", http.StatusNotFound)
	}))
	defer server.Close()
	a := packaged(t)
	loadPlugins(t, a, gatedTools+fmt.Sprintf(`
wraith.gates.add("approval", function(ctx)
 wraith.ui.select({ "first" }, { title = "first" }, function()
  wraith.config.setup({ host = %q })
  wraith.ui.select({ "second" }, { title = "second" }, function() wraith.notify("answered") end)
 end)
end)`, server.URL))
	a.Client = a.providerClient(a.Config)
	cmd, _ := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.opened("first") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return presses(a, "enter") })
		select {
		case <-probed:
		case <-ctx.Done():
			return ctx.Err()
		}
		loop(func() tea.Cmd { return presses(a, "h", "i") })
		close(release)
		if err := settled(ctx, loop, func() bool { return a.held != nil || a.popup != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if a.popup != nil || a.Prompt.String() != "hi" {
				t.Errorf("popup %v, prompt %q", a.popup != nil, a.Prompt.String())
			}
			a.interrupt()
			return nil
		})
		return settled(ctx, loop, func() bool { return a.taken() == nil })
	})
}
