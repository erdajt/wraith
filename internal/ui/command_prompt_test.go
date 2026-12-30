package ui

import (
	"strings"
	"testing"
)

// noting keeps what matches in a note and lets the assistant answer the rest.
const noting = `
assert(wraith.capabilities.command_prompt)
wraith.commands.create("note", function(ctx)
	wraith.notify(("%s %s %d %s"):format(ctx.command.origin, tostring(ctx.argument_truncated), #ctx.argument, ctx.argument:sub(1, 20)))
end, "keep a note", { arguments = true, prompt = [[^note:\s]] })
`

// TestAPromptThatIsACommandIsNeverSent hands it over whole whatever the assistant is doing, and keeps it when it
// cannot.
func TestAPromptThatIsACommandIsNeverSent(t *testing.T) {
	long := "note: " + strings.Repeat("x", 60<<10)
	for name, test := range map[string]struct {
		text, notice string
		before       func(a *App)
		kept         bool
	}{
		"at rest":             {text: "  note: milk\nand bread ", notice: "prompt false 20 note: milk and bread"},
		"while it answers":    {text: "note: milk", notice: "prompt false 10 note: milk", before: func(a *App) { a.busy = true }},
		"when all is held":    {text: "note: milk", notice: "prompt false 10 note: milk", before: func(a *App) { a.withhold("a package is missing") }},
		"while a model loads": {text: "note: milk", notice: "prompt false 10 note: milk", before: func(a *App) { a.loading = true }},
		"a long one":          {text: long, notice: "prompt false 61446 note: xxxxxxxxxxxxxx"},
		"one too long":        {text: long + strings.Repeat("x", 8<<10), notice: "command argument exceeds 65536 bytes", kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, noting)
			if test.before != nil {
				test.before(a)
			}
			a.Prompt.Set(test.text)

			if cmd := a.submit(); cmd != nil {
				a.Update(cmd())
			}
			if a.notice != test.notice || (a.Prompt.String() == test.text) != test.kept || !test.kept && a.Prompt.String() != "" {
				t.Fatalf("notice %q, prompt %.40q", a.notice, a.Prompt.String())
			}
			if len(a.inputHistory) != 0 || len(a.queued) != 0 || len(a.Session.Messages) != 0 {
				t.Fatalf("it was kept or sent: %.40q %.40q %d", a.inputHistory, a.queued, len(a.Session.Messages))
			}
		})
	}
}

// TestOnlyAValidPatternTakesPrompts refuses what is no regular expression when the command is registered.
func TestOnlyAValidPatternTakesPrompts(t *testing.T) {
	a := pluginFixture(t, `
for _, pattern in ipairs({ "", "(", ("x"):rep(257), 3, true }) do
	assert(not pcall(wraith.commands.create, "bad", function() end, "", { prompt = pattern }), tostring(pattern))
end`+noting)
	if name, taken := a.pluginManifest.PromptCommand("a note: milk"); taken {
		t.Fatalf("%s took it", name)
	}
}
