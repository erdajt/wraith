package ui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

const templates = `
assert(wraith.capabilities.command_direct)
local words = { { "letter", "a formal letter" }, { "mode", "never offered" } }
for i = 1, 254 do words[#words + 1] = "t" .. i end
wraith.commands.create("template", function(ctx)
	if ctx.argument == "letter again" and ctx.command.origin ~= "replay" then return wraith.commands.replay("template", ctx) end
	wraith.notify(("%s %s [%s]"):format(ctx.command.direct and "direct" or ctx.command.typed_name, ctx.command.origin, (ctx.argument:gsub("\n", "|"))))
end, "start from a template", { arguments = true, direct = true, complete = words })
wraith.commands.create("mode", function(ctx) wraith.notify("mode [" .. ctx.argument .. "]") end, "", { arguments = true })
wraith.commands.create("letterhead", function() wraith.notify("letterhead") end, "")
wraith.commands.create("fill", function(ctx) wraith.prompt.set("filled " .. ctx.argument) end, "", { arguments = true })
words[#words + 1] = "more"
for why, options in pairs({ ["already takes"] = { direct = true }, ["at most 256"] = { complete = words }, ["boolean"] = { direct = 1 } }) do
	local good, said = pcall(wraith.commands.create, "second", function() end, "", options)
	assert(not good and said:find(why), tostring(said))
end
`

// TestAWordThatIsNoCommandRunsTheOneThatTakesIt from the prompt only, whole, also while a reply runs. a
// command has its own name, what cannot be taken stays in the prompt, and only a word that is offered is kept.
func TestAWordThatIsNoCommandRunsTheOneThatTakesIt(t *testing.T) {
	a := pluginFixture(t, templates)
	send := func(line string, run func() tea.Cmd) string {
		a.notice = ""
		a.Prompt.Set(line)
		if cmd := run(); cmd != nil {
			a.Update(cmd())
		}
		return a.notice
	}

	a.busy = true
	for line, notice := range map[string]string{
		"/letter to the bank":    "direct slash [letter to the bank]",
		"/other":                 "direct slash [other]",
		"/other!":                "direct slash [other!]",
		"/other\nsecond line":    "direct slash [other|second line]",
		"/template letter":       "template slash [letter]",
		"/mode letter":           "mode [letter]",
		"/sett providers.x sk-1": "direct slash [sett providers.x sk-1]",
		"/home/me/notes.md see":  "direct slash [home/me/notes.md see]",
	} {
		if got := send(line, a.submit); got != notice || a.Prompt.String() != "" {
			t.Errorf("%q: notice %q, prompt %q", line, got, a.Prompt.String())
		}
	}
	kept := []string{"/letter to the bank", "/mode letter", "/template letter"}
	for line, notice := range map[string]string{
		"/":                                    "unknown command · /help",
		"//letter":                             "unknown command · /help",
		"/mode\nletter":                        "unknown command · /help",
		"/letter!!":                            "command does not accept bang",
		"/letter " + strings.Repeat("x", 8192): "command argument exceeds 8192 bytes",
	} {
		if got := send(line, a.submit); got != notice || a.Prompt.String() != line {
			t.Errorf("%.20q: notice %q, prompt %.20q", line, got, a.Prompt.String())
		}
	}
	for how, run := range map[string]func() tea.Cmd{
		"colon":   func() tea.Cmd { return a.submitCommand(":letter x", commandInputColon) },
		"action":  func() tea.Cmd { return a.runAction("command.letter", "x") },
		"package": func() tea.Cmd { return a.runCommand("letter x") },
	} {
		if got := send("draft", run); strings.Contains(got, "template") || a.Prompt.String() != "draft" {
			t.Errorf("%s: %q", how, got)
		}
	}
	saved, err := a.Store.Inputs(a.Directory)
	slices.Sort(saved)
	if err != nil || !slices.Equal(saved, kept) || len(a.queued) != 0 {
		t.Fatalf("saved %q, queued %q, %v", saved, a.queued, err)
	}

	a.Prompt.Set("/letter again")
	applyPluginEvents(t, a, a.submit())
	if a.notice != "direct replay [letter again]" {
		t.Fatalf("a replay told %q", a.notice)
	}
}

// TestTheWordsOfADirectCommandAreOffered behind a slash and not on the colon line, next to the commands, and what is
// typed whole is what enter runs.
func TestTheWordsOfADirectCommandAreOffered(t *testing.T) {
	a := pluginFixture(t, templates)
	offered := func() string {
		choices, _, _ := a.completions()
		var names []string
		for _, choice := range choices {
			names = append(names, choice.Name+":"+choice.Description)
		}
		return strings.Join(names, " ")
	}
	for typed, want := range map[string]string{
		"/lett":   "letterhead: letter:a formal letter",
		"/letter": "letter:a formal letter letterhead:",
		"/mode":   "mode: model:choose a model for the active provider",
		"/t254":   "t254:",
		"/t255":   "",
	} {
		if a.Prompt.Set(typed); offered() != want {
			t.Errorf("%s offers %q", typed, offered())
		}
	}

	a.Prompt.Set("/letter")
	a.key(tea.KeyMsg{Type: tea.KeyTab})
	if a.Prompt.String() != "/letter " {
		t.Fatalf("tab wrote %q", a.Prompt.String())
	}
	a.Prompt.Set("/letter")
	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	if a.notice != "direct slash [letter]" {
		t.Fatalf("enter ran %q", a.notice)
	}
	a.commandMode, a.command, a.completionQuery = true, "lett", "lett"
	if offered() != "letterhead:" {
		t.Fatalf("the colon line offers %q", offered())
	}
}

// TestADirectCommandLeavesWithItsPackage and keeps to its scope and its privacy meanwhile.
func TestADirectCommandLeavesWithItsPackage(t *testing.T) {
	a := pluginFixture(t, `
package.preload.words = function() return { setup = function()
 wraith.commands.create("template", function(ctx) wraith.notify("took " .. ctx.argument) end, "", { arguments = true, direct = true, scope = "own", private = true, complete = { "letter" } })
end } end
wraith.plugins.load("words")
wraith.commands.create("leave", function() wraith.plugins.unload("words") end, "")`)
	typed := func(line string) string {
		a.notice = ""
		a.Prompt.Set(line)
		if cmd := a.submit(); cmd != nil {
			applyPluginEvents(t, a, cmd)
		}
		return a.notice
	}
	if got := typed("/letter secret"); got != "took letter secret" || len(a.inputHistory) != 0 {
		t.Fatalf("%q, kept %q", got, a.inputHistory)
	}

	replies(a, func(string) string { return "found" })
	agent := begin(t, a, conversationSpec{Prompt: "look", Label: "scout"})
	ended(t, a, agent)
	a.runCommand("resume " + agent.Session.ID)
	if got := typed("/letter secret"); got != "/letter belongs to your own conversation · /resume returns to it" || a.Prompt.String() != "/letter secret" {
		t.Fatalf("beside an agent: %q, prompt %q", got, a.Prompt.String())
	}
	if got := typed("/other secret"); got != "unknown command · /help" {
		t.Fatalf("a word that is not offered, beside an agent: %q", got)
	}

	if len(a.directChoices("lett", nil)) != 0 {
		t.Fatal("its words are offered beside an agent")
	}

	typed("/leave")
	if got := typed("/letter secret"); got != "unknown command · /help" {
		t.Fatalf("after it left: %q", got)
	}
}

// TestALineThatWasNotRunComesBack before what was typed while it waited. it is run when nothing was.
func TestALineThatWasNotRunComesBack(t *testing.T) {
	for name, c := range map[string]struct {
		meanwhile func(a *App)
		prompt    string
		at        int
	}{
		"typing":     {func(a *App) { a.Prompt.Set("new"); a.Prompt.Pos = 1 }, "/fill a\nlong line\nnew", 19},
		"a question": {func(a *App) { a.popup = &menu{Kind: "models"} }, "/fill a\nlong line", 17},
		"scrolling":  {func(a *App) { a.follow, a.chatCursor = false, 1 }, "filled a\nlong line", 18},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, templates)
			a.Session.Messages = []session.Message{{Role: "user", Content: "one"}, {Role: "assistant", Content: "two"}}
			a.follow = true
			a.Prompt.Set("/fill a\nlong line")
			cmd := a.submit()
			c.meanwhile(a)
			a.Update(cmd())
			if got := a.Prompt.String(); got != c.prompt || a.Prompt.Pos != c.at {
				t.Errorf("prompt %q at %d, notice %q", got, a.Prompt.Pos, a.notice)
			}
		})
	}
}
