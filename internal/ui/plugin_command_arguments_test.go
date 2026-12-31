package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// submitArgumentInput uses the actual slash and ex input handlers.
func submitArgumentInput(a *App, surface, line string) tea.Cmd {
	if surface == "colon" {
		a.Prompt.Mode = "normal"
		a.key(key(":"))
		a.command = line
		return a.key(tea.KeyMsg{Type: tea.KeyEnter})
	}
	a.Prompt.Set("/" + line)
	if surface == "submit" {
		return a.key(tea.KeyMsg{Type: tea.KeyCtrlS})
	}
	return a.key(tea.KeyMsg{Type: tea.KeyEnter})
}

// TestLuaCommandArgumentsSurviveInputPaths checks byte preservation after editor submission.
func TestLuaCommandArgumentsSurviveInputPaths(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon"} {
		for _, test := range []struct {
			name, argument string
		}{
			{"literal whitespace", "first  'unfinished\t雪  "},
			{"multiline controls", "first\nsecond\x00\x1b\x7f\u0085"},
			{"unicode boundary", strings.Repeat("雪", 2730) + "ab"},
		} {
			if surface == "enter" && strings.Contains(test.argument, "\n") {
				continue
			}
			t.Run(surface+"/"+test.name, func(t *testing.T) {
				a := pluginFixture(t, `
wraith.commands.create("capture", function(ctx)
	wraith.prompt.set(ctx.argument)
	wraith.notify("complete")
end)
`)
				cmd := submitArgumentInput(a, surface, "capture\t \t"+test.argument)
				if cmd == nil {
					t.Fatalf("command was not submitted: %s", a.notice)
				}
				runScheduledProgram(t, a, cmd)
				if a.Prompt.String() != test.argument {
					t.Fatalf("argument changed: got %q, want %q", a.Prompt.String(), test.argument)
				}
			})
		}
	}
}

// TestMultilineSlashEnterEditsDraft leaves multiline submission to the send binding.
func TestMultilineSlashEnterEditsDraft(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("capture", function()
	error("must not execute")
end)
`)
	draft := "/capture first\nsecond"
	a.Prompt.Set(draft)
	if cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Fatal("multiline enter dispatched a command")
	}
	if a.Prompt.String() != draft+"\n" || a.Prompt.Mode != "insert" {
		t.Fatal("multiline enter did not insert a newline")
	}
	if len(a.inputHistory) != 0 || a.busy {
		t.Fatal("editing a multiline draft submitted or recorded it")
	}
}

// TestLuaCommandRejectsOversizedDraftBeforeClearing preserves rejected input for editing.
func TestLuaCommandRejectsOversizedDraftBeforeClearing(t *testing.T) {
	for _, surface := range []string{"enter", "submit", "colon"} {
		t.Run(surface, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("capture", function()
	wraith.prompt.set("must not execute")
end)
`)
			line := "capture\t" + strings.Repeat("雪", 2731)
			if cmd := submitArgumentInput(a, surface, line); cmd != nil {
				t.Fatal("oversized command reached callback dispatch")
			}
			if surface == "colon" {
				if !a.commandMode || a.command != line {
					t.Fatal("rejected ex command was cleared or closed")
				}
			} else if a.Prompt.String() != "/"+line {
				t.Fatal("rejected slash command was cleared")
			}
			if a.notice == "" || strings.Contains(a.notice, "雪") {
				t.Fatalf("missing or unsafe argument diagnostic: %q", a.notice)
			}
			if len(a.inputHistory) != 0 {
				t.Fatal("rejected command entered input history")
			}
		})
	}
}

// TestLuaDirectCommandActionsUseOriginalArgument validates effects before snapshot truncation.
func TestLuaDirectCommandActionsUseOriginalArgument(t *testing.T) {
	for _, test := range []struct {
		name, expression, want string
	}{
		{"opaque", `"  first\n\t" .. string.char(0, 27, 127) .. "  "`, "  first\n\t\x00\x1b\x7f  "},
		{"boundary", `string.rep("x", 8192)`, strings.Repeat("x", 8192)},
		{"overflow", `string.rep("x", 8193)`, "original"},
		{"invalid utf8", `string.char(255)`, "original"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("capture", function(ctx)
	wraith.prompt.set(ctx.argument)
end)

wraith.commands.create("start", function()
	wraith.action("command.capture", `+test.expression+`)
	wraith.notify("complete")
end)
`)
			a.Prompt.Set("original")
			if test.want == "original" {
				_, next := a.Update(a.runCommand("start")())
				if next != nil || !strings.HasPrefix(a.notice, "command argument") {
					t.Fatalf("invalid direct action was not rejected: %s", a.notice)
				}
			} else {
				runScheduledProgram(t, a, a.runCommand("start"))
			}
			if a.Prompt.String() != test.want {
				t.Fatalf("direct action argument changed or bypassed admission: got %d bytes, want %d", len(a.Prompt.String()), len(test.want))
			}
		})
	}
}

// TestCommandParsingPreservesNativeAndLiteralOverrides keeps exact names ahead of bang handling.
func TestCommandParsingPreservesNativeAndLiteralOverrides(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("q!", function(ctx)
	wraith.prompt.set(ctx.argument)
	wraith.notify("complete")
end, "literal override", { replace = true })
`)
	runScheduledProgram(t, a, submitArgumentInput(a, "colon", "q!\t  keep  spaces \t"))
	if a.Prompt.String() != "keep  spaces \t" {
		t.Fatal("literal override lost its raw suffix")
	}

	b := fixture(t)
	b.runCommand("/set\t  theme nord \t")
	if b.Config.Theme != "nord" {
		t.Fatalf("native argument trimming changed: %s", b.notice)
	}
}

// TestSlashSubmissionLeadingWhitespacePreservesAdmission keeps detection and dispatch consistent.
func TestSlashSubmissionLeadingWhitespacePreservesAdmission(t *testing.T) {
	for _, prefix := range []string{"\n", "\u00a0"} {
		for _, oversized := range []bool{false, true} {
			a := pluginFixture(t, `
wraith.commands.create("capture", function(ctx)
	wraith.prompt.set(ctx.argument)
	wraith.notify("complete")
end)
`)
			argument := "first\nsecond \t"
			if oversized {
				argument = strings.Repeat("x", 8193)
			}
			draft := prefix + "/capture\t" + argument
			a.Prompt.Set(draft)
			cmd := a.key(tea.KeyMsg{Type: tea.KeyCtrlS})
			if oversized {
				if cmd != nil || a.Prompt.String() != draft || len(a.inputHistory) != 0 {
					t.Fatalf("oversized draft with prefix %q was not retained privately", prefix)
				}
				continue
			}
			if cmd == nil {
				t.Fatalf("command with prefix %q was not submitted: %s", prefix, a.notice)
			}
			runScheduledProgram(t, a, cmd)
			if a.Prompt.String() != argument {
				t.Fatalf("leading prefix %q changed the raw argument", prefix)
			}
		}
	}
}

// TestExInvalidUTF8RetainsCommand prevents raw command-line bytes from reaching a truncated snapshot.
func TestExInvalidUTF8RetainsCommand(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("capture", function()
	error("must not execute")
end)
`)
	line := "capture private-value\xff"
	if cmd := submitArgumentInput(a, "colon", line); cmd != nil {
		t.Fatal("invalid argument reached callback dispatch")
	}
	if !a.commandMode || a.command != line || len(a.inputHistory) != 0 {
		t.Fatal("invalid ex command was cleared or retained in history")
	}
	if !strings.Contains(a.notice, "utf-8") || strings.Contains(a.notice, "private-value") {
		t.Fatalf("invalid argument diagnostic: %q", a.notice)
	}
}
