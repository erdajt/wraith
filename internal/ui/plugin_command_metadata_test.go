package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestCommandInputMetadata binds raw input and origins across the real submission paths.
func TestCommandInputMetadata(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon", "action"} {
		for _, bang := range []bool{false, true} {
			if surface == "action" && bang {
				continue
			}
			t.Run(fmt.Sprintf("%s/bang=%t", surface, bang), func(t *testing.T) {
				origin, typed := "slash", "probe"
				if surface == "colon" || surface == "action" {
					origin = surface
				}
				if bang {
					typed += "!"
				}
				a := pluginFixture(t, fmt.Sprintf(`
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.name == "probe")
	assert(ctx.command.typed_name == %q)
	assert(ctx.command.origin == %q)
	assert(ctx.command.source_origin == %q)
	assert(ctx.command.bang == %t)
	wraith.prompt.set(ctx.argument)
	wraith.notify("complete")
end, "probe", { bang = true })
`, typed, origin, origin, bang))
				argument := "first  'unfinished\t雪  "
				var cmd tea.Cmd
				if surface == "action" {
					cmd = a.runAction("command.probe", argument)
				} else {
					cmd = submitArgumentInput(a, surface, typed+"\t"+argument)
				}
				if cmd == nil {
					t.Fatalf("command was not queued: %s", a.notice)
				}
				runScheduledProgram(t, a, cmd)
				if a.notice != "complete" || a.Prompt.String() != argument {
					t.Fatalf("metadata or argument changed: %s", a.notice)
				}
				wantHistory := 1
				if surface == "action" {
					wantHistory = 0
				}
				if len(a.inputHistory) != wantHistory {
					t.Fatalf("command history contains %d entries, want %d", len(a.inputHistory), wantHistory)
				}
			})
		}
	}
}

// TestCommandBangCompletionExecutesOnlyOnEnter keeps optional punctuation out of action names.
func TestCommandBangCompletionExecutesOnlyOnEnter(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.bang and ctx.command.typed_name == "probe!")
	wraith.notify("complete")
end, "probe", { bang = true })
`)
	a.Prompt.Set("/probe!")
	if cmd := a.key(tea.KeyMsg{Type: tea.KeyTab}); cmd != nil || a.Prompt.String() != "/probe! " {
		t.Fatal("tab executed a command or lost the suffix")
	}
	if _, exists := a.actions["command.probe!"]; exists {
		t.Fatal("bang completion registered a synthetic action")
	}
	a.Prompt.Set("/probe!")
	cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("exact bang completion was rejected: %s", a.notice)
	}
	runScheduledProgram(t, a, cmd)
	if a.notice != "complete" {
		t.Fatalf("bang completion did not reach its command: %s", a.notice)
	}
	if cmd := a.runAction("command.probe!", ""); cmd != nil || !strings.HasPrefix(a.notice, "unknown command /probe!") {
		t.Fatal("direct action silently resolved optional bang")
	}
}

// TestRejectedBangPreservesDraft keeps unsupported and doubled suffixes out of history.
func TestRejectedBangPreservesDraft(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon"} {
		for _, line := range []string{"probe!", "probe! private", "enabled!!", "enabled!! private", "literal!! private", "set! theme nord", "q!!"} {
			t.Run(surface+"/"+line, func(t *testing.T) {
				a := pluginFixture(t, `
wraith.commands.create("probe", function()
	error("must not execute")
end)
wraith.commands.create("literal!", function()
	error("must not execute")
end)
wraith.commands.create("enabled", function()
	error("must not execute")
end, "enabled", { bang = true })
`)
				if cmd := submitArgumentInput(a, surface, line); cmd != nil {
					t.Fatal("unsupported bang reached dispatch")
				}
				if a.notice != "command does not accept bang" || len(a.inputHistory) != 0 {
					t.Fatalf("invalid bang was not rejected privately: %s", a.notice)
				}
				if surface == "colon" {
					if !a.commandMode || a.command != line {
						t.Fatal("rejected colon input was cleared")
					}
				} else if a.Prompt.String() != "/"+line {
					t.Fatal("rejected prompt input was cleared")
				}
			})
		}
	}
}

// TestCommandLiteralAndNativeBangPrecedence keeps exact definitions ahead of fallback.
func TestCommandLiteralAndNativeBangPrecedence(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("probe", function()
	error("must not execute")
end, "probe", { bang = true })
wraith.commands.create("probe!", function(ctx)
	assert(ctx.command.name == "probe!" and not ctx.command.bang)
	wraith.notify("complete")
end)
wraith.commands.create("q", function()
	error("must not override native q!")
end, "q", { replace = true, bang = true })
`)
	runScheduledProgram(t, a, submitArgumentInput(a, "enter", "probe!"))
	if a.notice != "complete" {
		t.Fatalf("literal definition lost precedence: %s", a.notice)
	}
	cmd := submitArgumentInput(a, "colon", "q!")
	if cmd == nil {
		t.Fatalf("native force quit was not dispatched: %s", a.notice)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("native force quit reached a plugin instead")
	}
}

// TestANameTypedInFullRunsOnEnter runs a command that takes an argument as soon as its whole name is typed and
// enter is pressed, completes a name that is only begun, and runs one whose argument is optional from a part of it.
func TestANameTypedInFullRunsOnEnter(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("packages", function(ctx)
	wraith.notify("opened with [" .. ctx.argument .. "]")
end, "manage packages", { arguments = true })
wraith.commands.create("workshop", function(ctx)
	wraith.notify("workshop with [" .. ctx.argument .. "]")
end, "open the workshop", { arguments = "optional" })
`)
	for _, colon := range []bool{true, false} {
		begin := func(text string) {
			a.notice = ""
			if colon {
				a.commandMode, a.command, a.completionQuery = true, text, text
				return
			}
			a.Prompt.Set("/" + text)
		}
		begin("packages")
		cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd == nil {
			t.Fatalf("a name typed in full waited for an argument (colon %v): %q %q", colon, a.command, a.Prompt.String())
		}
		applyPluginEvents(t, a, cmd)
		if a.notice != "opened with []" {
			t.Fatalf("the command did not run without an argument (colon %v): %q", colon, a.notice)
		}
		begin("packa")
		if cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || colon && a.command != "packages " || !colon && a.Prompt.String() != "/packages " {
			t.Fatalf("a name only begun was not completed (colon %v): %q %q", colon, a.command, a.Prompt.String())
		}
		begin("worksh")
		applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
		if a.notice != "workshop with []" {
			t.Fatalf("a command whose argument is optional did not run from a part of its name (colon %v): %q %q", colon, a.notice, a.command)
		}
		begin("worksh")
		if cmd := a.key(tea.KeyMsg{Type: tea.KeyTab}); cmd != nil || colon && a.command != "workshop " || !colon && a.Prompt.String() != "/workshop " {
			t.Fatalf("tab did not complete the name for an argument (colon %v): %q %q", colon, a.command, a.Prompt.String())
		}
		begin("pin")
		if cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || colon && a.command != "pin " || !colon && a.Prompt.String() != "/pin " {
			t.Fatalf("a command of wraith's that needs an argument ran without one (colon %v): %q %q", colon, a.command, a.Prompt.String())
		}
		a.commandMode, a.command = false, ""
		a.Prompt.Set("")
	}
}

// TestACommandOffersWordsForItsArgument shows the words a command declares once its name is typed, narrows them by
// what follows, writes one with tab, runs one with enter, and leaves an argument of the user's own alone.
func TestACommandOffersWordsForItsArgument(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("workshop", function(ctx)
	wraith.notify("workshop with [" .. ctx.argument .. "]")
end, "open the workshop", { arguments = "optional", complete = { { "sync", "fetch what is pinned" }, "sweep", "clean" } })
assert(not pcall(wraith.commands.create, "broken", function() end, "", { complete = { "two words" } }))
`)
	for _, colon := range []bool{true, false} {
		begin := func(text string) {
			a.notice, a.completionIndex = "", 0
			if colon {
				a.commandMode, a.command, a.completionQuery = true, text, text
				return
			}
			a.Prompt.Set("/" + text)
		}
		draft := func() string {
			if colon {
				return a.command
			}
			return strings.TrimPrefix(a.Prompt.String(), "/")
		}
		begin("workshop s")
		choices, _, visible := a.completions()
		if !visible || len(choices) != 2 || choices[0] != (commandSpec{Name: "workshop sync", Description: "fetch what is pinned"}) || choices[1].Name != "workshop sweep" {
			t.Fatalf("the words that begin with what is typed are not offered (colon %v): %+v", colon, choices)
		}
		if strip := strings.Join(a.completionFrame(), "\n"); !strings.Contains(strip, "workshop sync") || !strings.Contains(strip, "fetch what is pinned") {
			t.Fatalf("the strip does not show the words (colon %v): %q", colon, strip)
		}
		a.key(tea.KeyMsg{Type: tea.KeyDown})
		if cmd := a.key(tea.KeyMsg{Type: tea.KeyTab}); cmd != nil || draft() != "workshop sweep" {
			t.Fatalf("tab did not write the chosen word (colon %v): %q", colon, draft())
		}
		begin("workshop sy")
		applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
		if a.notice != "workshop with [sync]" {
			t.Fatalf("enter did not run the word (colon %v): %q", colon, a.notice)
		}
		begin("workshop ")
		if choices, _, _ = a.completions(); len(choices) != 3 {
			t.Fatalf("a bare argument does not offer every word (colon %v): %+v", colon, choices)
		}
		applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
		if a.notice != "workshop with []" {
			t.Fatalf("a bare argument did not run as it is (colon %v): %q", colon, a.notice)
		}
		begin("workshop my own")
		if _, _, visible = a.completions(); visible {
			t.Fatalf("words are offered past the first of the argument (colon %v)", colon)
		}
		applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
		if a.notice != "workshop with [my own]" {
			t.Fatalf("the user's own argument did not run as typed (colon %v): %q", colon, a.notice)
		}
		a.commandMode, a.command = false, ""
		a.Prompt.Set("")
	}
}
