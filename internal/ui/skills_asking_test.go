package ui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const onlyAsked = "---\ndisable-model-invocation: true\n---\n"

// submits sends a line as it is typed at the prompt.
func (p pressing) submits(line string) {
	p.t.Helper()
	p.loop(func() tea.Cmd { p.a.notice = ""; p.a.Prompt.Set(line); return p.a.submit() })
}

// TestASkillIsStartedByItsName behind a slash, several at once as well. a command has its name before it, and what
// cannot be sent comes back into the prompt.
func TestASkillIsStartedByItsName(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "release"), "---\ndescription: ships it\nargument-hint: '[version]'\n---\nship $ARGUMENTS now")
	skill(t, filepath.Join(place, "style"), "---\ndescription: how to write\nuser-invocable: false\n---\nshort words")
	skill(t, filepath.Join(place, "model"), "---\ndescription: how we model\n---\nin clay")
	skill(t, filepath.Join(place, "context"), onlyAsked+"what it took")
	skill(t, filepath.Join(place, "umi"), "---\nargument-hint: "+strings.Repeat("海", 40)+"\ndescription: "+strings.Repeat("波", 200)+"\n---\nsea")
	skill(t, filepath.Join(a.Directory, ".wraith", "skills", "deploy"), "---\ndescription: puts it online\n---\nrun it")
	for _, name := range []string{"3d_print", "b", "c", "d", "e", "f", "g"} {
		skill(t, filepath.Join(place, name), "text of "+name)
	}
	pressed(t, a, func(p pressing) {
		p.known()
		p.loop(func() tea.Cmd { a.Prompt.Set("/rel"); return nil })
		choices, _, _ := a.completions()
		if said := fmt.Sprint(choices); !strings.Contains(said, "release") || !strings.Contains(said, "[version] · ships it") {
			t.Errorf("/rel offers %s", said)
		}

		p.loop(func() tea.Cmd { a.Prompt.Set("/um"); return nil })
		if choices, _, _ := a.completions(); !strings.Contains(fmt.Sprint(choices), "海 · 波") {
			t.Errorf("/um offers %v", choices)
		}

		model.will(`{"name":"release","arguments":"2.0"}`)
		if sent, _ := p.says("/release 2.0", model); !strings.Contains(sent, "\nuse the skill /release: 2.0\n") || !strings.Contains(sent, "ship 2.0 now") {
			t.Errorf("the skill was not used: %s", sent)
		}
		for line, want := range map[string]string{
			"/3d_print":                          "use the skill /3d_print",
			"/release /b /release /style a b":    "use the skills /release and /b: /style a b",
			"/release /tmp/x and /b":             "use the skill /release: /tmp/x and /b",
			"/skills model /b  two\nlines":       "use the skills /model and /b: two\nlines",
			"/release /b /c /d /e /f /g the end": "use the skills /release, /b, /c, /d, /e and /f: /g the end",
		} {
			if sent, _ := p.says(line, model); !strings.Contains(sent, "\n"+want+"\n") {
				t.Errorf("%s sent %s", line, sent)
			}
		}

		model.will(`{"name":"context"}`)
		if sent, _ := p.says("what did it take?", model); !strings.Contains(sent, "only the user starts the skill context, with /skills context\n") {
			t.Errorf("the way to start it is not said: %s", sent)
		}

		for line, notice := range map[string]string{
			"/relese 2 --key x":                     "no command or skill /relese · /help",
			"/style a":                              "the skill style is only for the assistant to choose",
			"/deploy now":                           "the skill deploy waits until you allow it · /skills",
			"/skills relese 2":                      "there is no skill relese",
			"/home/me/skills is where they are":     "no command or skill /home/me/skills · /help",
			"/skills https://example.com/some/x":    "only links to github.com and skillmd.com are known · get a copy of others and give the path of its folder",
			"/release " + strings.Repeat("x", 8192): "command argument exceeds 8192 bytes",
		} {
			p.submits(line)
			p.wait("the line back", func() bool { return a.notice == notice && a.Prompt.String() == line })
		}
		p.loop(func() tea.Cmd { a.Prompt.Set(""); return a.submitCommand(":release 2", commandInputColon) })
		p.wait("no skill behind a colon", func() bool { return a.notice == "unknown command · /help" })

		p.list("● model     /model is a command · /skills model · how we model\n")
		p.on("● model")
		p.keys("u")
		p.wait("the way that works", func() bool { return a.Prompt.String() == "/skills model " })
	})
}

// eraser is a skill that is only loaded when the user asks for it. tried has the assistant load it and says whether it
// could.
func eraser(t *testing.T, a *App) (tried func(p pressing, model *skillModel, text string) bool) {
	skill(t, filepath.Join(a.Paths.Config, "skills", "erase"), onlyAsked+"wipe the board")
	return func(p pressing, model *skillModel, text string) bool {
		model.will(`{"name":"erase"}`)
		p.says(text, model)
		return strings.Contains(p.a.Session.Messages[len(p.a.Session.Messages)-2].Content, "wipe the board")
	}
}

// TestTheUserNamesASkillInTheirWords for that prompt, but not in a path, in code or in what they quote, and an agent's
// prompt is not theirs.
func TestTheUserNamesASkillInTheirWords(t *testing.T) {
	a, model := skillsApp(t, "{}")
	tried := eraser(t, a)
	skill(t, filepath.Join(a.Paths.Config, "skills", "nobody"), "---\ndisable-model-invocation: true\nuser-invocable: false\n---\nfor nobody")
	unnamed := strings.Join([]string{
		"rm /erase/x", "see /erase.txt", "see a/erase", "see //erase", "the /eraser", "run `do /erase` or `` x` /erase ``", "a `b`/erase",
		"> then /erase", "```sh\n/erase\n``\n/erase\n```", "    /erase", "\tx /erase", "~~~\n/erase",
	}, "\n\n")
	pressed(t, a, func(p pressing) {
		p.known()
		for text, named := range map[string]bool{
			unnamed:                                  false,
			"do not /erase it yet, a ` here\n\n":     true,
			"a ` here\n\nthen /erase\n\nand ` there": true,
			"```sh x``` and then /erase":             true,
			"```\n/x\n```\n" + strings.Repeat("a long text. ", 900) + "(/erase).": true,
		} {
			if tried(p, model, text) != named {
				t.Errorf("%.40q named the skill: %v", text, !named)
			}
		}
		if tried(p, model, "go on then") {
			t.Error("a name in a prompt holds longer than that")
		}
		model.will(`{"name":"nobody"}`)
		if sent, _ := p.says("do it, then /nobody", model); strings.Contains(sent, "for nobody") || !strings.Contains(sent, "nobody cannot be started: its file forbids it to the user and to you") {
			t.Errorf("a skill for nobody was loaded: %s", sent)
		}

		for _, direct := range []bool{false, true} {
			model.will(`{"name":"erase"}`)
			var agent *conversation
			p.loop(func() (start tea.Cmd) {
				agent, start, _ = a.startConversation(conversationSpec{Prompt: "use /erase on it", Label: "scout", run: handed(), direct: direct})
				return start
			})
			p.wait("the agent", func() bool { return agent.ended })
			if loaded := strings.Contains(agent.Session.Messages[len(agent.Session.Messages)-2].Content, "wipe the board"); loaded != direct {
				t.Errorf("written by the user: %v, loaded: %v", direct, loaded)
			}
		}
	})
}

// TestWhatTheUserStartedHoldsOverARestart for the last 200 conversations, also when it could not be saved at once.
func TestWhatTheUserStartedHoldsOverARestart(t *testing.T) {
	a, model := skillsApp(t, "{}")
	tried := eraser(t, a)
	var before []string
	for i := range 210 {
		before = append(before, fmt.Sprintf(`"old-%03d":{"at":%d}`, i, i+1))
	}
	uses := filepath.Join(a.Paths.Data, "skills", "use.json")
	pressed(t, a, func(p pressing) {
		p.known()
		skill(t, uses, "broken")
		p.says("/erase", model)
		skill(t, uses, `{"conversations":{`+strings.Join(before, ",")+`}}`)
		p.says("hello", model)
		if kept := contents(uses); strings.Contains(kept, "old-010") || !strings.Contains(kept, "old-011") || !strings.Contains(kept, `"`+a.Session.ID+`":{"asked":{"erase":true}`) {
			t.Errorf("what was started is not kept, or not for the last 200 conversations: %s", kept)
		}
	})

	again, model := skillsBeside(t, a, "{}")
	again.Session.ID = a.Session.ID
	pressed(t, again, func(p pressing) {
		p.known()
		if !tried(p, model, "once more") {
			t.Error("what the user started is gone after a restart")
		}
	})
}

// TestACompactionIsToldWithTheSkillsBeforeIt once, and without their text.
func TestACompactionIsToldWithTheSkillsBeforeIt(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "release"), "---\ndescription: d\n---\nship it")
	skill(t, filepath.Join(place, "style"), "---\ndescription: d\n---\nshort words")
	skill(t, filepath.Join(place, "gone"), "soon off")
	said := "the skills release and style were followed before the conversation was compacted."
	pressed(t, a, func(p pressing) {
		p.known()
		for _, name := range []string{"release", "gone", "style"} {
			model.will(`{"name":"` + name + `"}`)
			p.says("use "+name, model)
		}
		p.list("● gone")
		p.on("● gone")
		p.keys("x")
		p.shows("○ gone")
		p.keys("q")
		if sent, _ := p.says("go on", model); strings.Contains(sent, "followed before") {
			t.Errorf("told without a compaction: %s", sent)
		}

		compacted := func(kept int) {
			p.loop(func() tea.Cmd {
				a.Session.Compactions++
				a.Session.Messages = slices.Clone(a.Session.Messages[len(a.Session.Messages)-kept:])
				if err := a.Store.Save(a.Session); err != nil {
					t.Error(err)
				}
				return nil
			})
		}
		compacted(0)
		if sent, _ := p.says("and now", model); strings.Count(sent, said) != 1 || strings.Contains(sent, "\nship it") {
			t.Errorf("after the compaction: %s", sent)
		}
		if sent, _ := p.says("more", model); strings.Count(sent, said) != 1 {
			t.Errorf("told again: %s", sent)
		}
		compacted(0)
		if sent, _ := p.says("the second", model); strings.Contains(sent, "followed before") {
			t.Errorf("none was loaded since the first one: %s", sent)
		}

		model.will(`{"name":"release"}`)
		p.says("ship", model)
		model.will(`{"name":"style"}`)
		p.says("write", model)
		compacted(3)
		if sent, _ := p.says("the third", model); strings.Count(sent, "the skill release was followed before") != 1 {
			t.Errorf("the text of style is still there: %s", sent)
		}
		compacted(0)
		if sent, _ := p.says("the fourth", model); strings.Count(sent, "the skill style was followed before") != 1 {
			t.Errorf("the text of style is gone now: %s", sent)
		}
	})
}

// TestArgumentsAreFilledInAsClaudeCodeDoes, each once, and what is filled in is not read again.
func TestArgumentsAreFilledInAsClaudeCodeDoes(t *testing.T) {
	a, model := skillsApp(t, "{}")
	folder := filepath.Join(a.Paths.Config, "skills", "fill")
	where := func(text string) string {
		return strings.NewReplacer("PROJECT", a.Directory, "DIR", folder, "SESSION", a.Session.ID).Replace(text)
	}
	pressed(t, a, func(p pressing) {
		for _, c := range []struct{ head, text, arguments, want string }{
			{"", "all: $ARGUMENTS", `"a b" c`, `all: "a b" c`},
			{"", "$0|$1|$2|$ARGUMENTS[1]|$ARGUMENTS[2]", `"a b" c`, "a b|c|$2|c|$ARGUMENTS[2]"},
			{"", `\$1.00 \\$0 \$x $1.00 $0x`, "a b", `$1.00 \\a \$x b.00 $0x`},
			{"arguments: [issue, to-branch]", "$issue on $to-branch, $issue-x, $issues", "12", "12 on , 12-x, $issues"},
			{"arguments:\n  - issue\n  - branch", "$branch", `1 'it is' 3`, "it is"},
			{"arguments: issue", "no place", "", "no place"},
			{"arguments: [one, two]", "second is $two", "x", "second is"},
			{"", "$0 and $1", `"$ARGUMENTS $1" don't`, "$ARGUMENTS $1 and don't"},
			{"", "only $3", "a b", "only $3\n\nARGUMENTS: a b"},
			{"", `$0 $ARGUMENTSX`, `a\ b"c \"d"`, `a bc "d $ARGUMENTSX`},
			{"", "${CLAUDE_SKILL_DIR} ${CLAUDE_PROJECT_DIR} ${CLAUDE_SESSION_ID} ${CLAUDE_EFFORT} ${CLAUDE_OTHER}", "", "DIR PROJECT SESSION off ${CLAUDE_OTHER}"},
			{"", "$ARGUMENTS", "${CLAUDE_SKILL_DIR}/x", "DIR/x"},
		} {
			skill(t, folder, "---\ndescription: d\n"+c.head+"\n---\n"+c.text+"\n")
			p.loop(func() tea.Cmd { a.Config.Thinking = "off"; return nil })
			model.will(fmt.Sprintf(`{"name":"fill","arguments":%q}`, c.arguments))
			sent, _ := p.says("fill it", model)
			_, sent, _ = strings.Cut(sent[strings.LastIndex(sent, "The skill fill."):], "\n\n")
			sent, _, _ = strings.Cut(sent, "\n</wraith-notification>")
			if want := where(c.want); strings.TrimSpace(sent) != want {
				t.Errorf("%q with %q is %.120q, not %q", c.text, c.arguments, sent, want)
			}
		}

		for name, text := range map[string]string{"dashes": "---\narguments: a\n---\n$a" + strings.Repeat("-", 15<<10), "dollars": strings.Repeat("$", 250<<10)} {
			skill(t, filepath.Join(a.Paths.Config, "skills", name), text)
			model.will(`{"name":"` + name + `","arguments":"x"}`)
			if sent, _ := p.says("fill a long one", model); !strings.Contains(sent, "The skill "+name+".") {
				t.Errorf("%s takes too long: %s", name, a.notice)
			}
		}
	})
}

// TestTheLeastUsedSkillsLoseTheirDescriptionFirst while all names stay, and a use does not change the list again.
func TestTheLeastUsedSkillsLoseTheirDescriptionFirst(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place, words := filepath.Join(a.Paths.Config, "skills"), strings.Repeat("w", 1000)
	var used []string
	for i := range 60 {
		folder := filepath.Join(place, fmt.Sprintf("s-%02d", i))
		skill(t, folder, "---\ndescription: "+words+"\n---\nx")
		if i >= 54 {
			used = append(used, fmt.Sprintf(`%q:{"count":%d}`, folder, i))
		}
	}
	skill(t, filepath.Join(a.Paths.Data, "skills", "use.json"), `{"used":{`+strings.Join(used, ",")+`}}`)
	pressed(t, a, func(p pressing) {
		p.known()
		list := func() string { return a.pluginManifest.Instructions[0].Text }
		before := list()
		for i := range 60 {
			name := fmt.Sprintf("\n- s-%02d", i)
			if whole := strings.Contains(before, name+": "+words+"\n") || strings.HasSuffix(before, name+": "+words); whole != (i >= 56) || !strings.Contains(before, name) {
				t.Errorf("%s is told whole: %v", name, whole)
			}
		}
		model.will(`{"name":"s-55"}`)
		p.says("use it", model)
		p.says("go on", model)
		if list() != before {
			t.Error("a use changed what every request begins with")
		}
	})
}

// TestAnotherPackageMayTakeTheWordsAfterASlash and the skills are there all the same.
func TestAnotherPackageMayTakeTheWordsAfterASlash(t *testing.T) {
	a, model := skillsApp(t, `(function()
		wraith.commands.create("template", function(ctx) wraith.notify("template " .. ctx.argument) end, "", { arguments = true, direct = true })
		return { registry = "http://127.0.0.1:1" }
	end)()`)
	skill(t, filepath.Join(a.Paths.Config, "skills", "release"), "ship it")
	pressed(t, a, func(p pressing) {
		p.known()
		p.submits("/release 2")
		p.wait("the other one", func() bool { return a.notice == "template release 2" })
		if sent, _ := p.says("/skills release 2", model); !strings.Contains(sent, "\nuse the skill /release: 2\n") {
			t.Errorf("the skill was not asked for: %s", sent)
		}
		p.list("● release")
		p.on("● release")
		p.keys("u")
		p.wait("the way that works", func() bool { return a.Prompt.String() == "/skills release " })
	})
}

// TestAPromptIsSentWhateverTheListOfSkillsDoes and the user is told that the list may be old.
func TestAPromptIsSentWhateverTheListOfSkillsDoes(t *testing.T) {
	a, model := skillsApp(t, `(function()
		local tell = require("wraith.skills.tell")
		local publish = tell.publish
		function tell.publish(skills, ...)
			for _, skill in ipairs(skills) do assert(skill.name ~= "bad", "it is too bad") end
			return publish(skills, ...)
		end
		return { registry = "http://127.0.0.1:1" }
	end)()`)
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "release"), "ship it")
	pressed(t, a, func(p pressing) {
		p.known()
		skill(t, filepath.Join(place, "bad"), "x")
		start := time.Now()
		if sent, _ := p.says("hello", model); time.Since(start) > time.Second || !strings.Contains(sent, "- release: ship it") {
			t.Errorf("the prompt waited %v: %s", time.Since(start), sent)
		}
		p.run(`set packages.skills.directories ["~/none"]`)
		p.wait("the notice", func() bool { return a.notice == "the list of skills may be old: it is too bad" })
	})
}
