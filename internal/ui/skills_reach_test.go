package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// skillsAtWork loads the skills beside the tools for files and commands, with an approval in a mode.
func skillsAtWork(t *testing.T, mode, options, lua string, roots ...plugin.PackageRoot) (*App, *skillModel) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return skillsAmong(t, nil, options, fmt.Sprintf(`
wraith.plugins.load("quill", {}, { name = "quill" })
wraith.plugins.load("wraith.approval", { mode = %q }, { name = "approval" })
wraith.plugins.load("wraith.command", {}, { name = "command" })
`, mode)+lua, append(append(roots, commandRoots(t)...), shippedRoot(t, "quill", "WRAITH_QUILL_SOURCE", "quill"))...)
}

// TestASkillForSomeFilesIsToldOfWhenOneIsUsed and not before, once in a conversation, and only for a file of the
// directory. a pattern that would take forever holds nothing up.
func TestASkillForSomeFilesIsToldOfWhenOneIsUsed(t *testing.T) {
	a, model := skillsAtWork(t, "auto", "{}", "")
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "papers"), "---\ndescription: how papers look\npaths: docs/**/*.{md,tex}, \"*.bib\"\n---\ntwo columns")
	skill(t, filepath.Join(place, "slow"), "---\ndescription: a trap\npaths:\n- '"+strings.Repeat("*a", 100)+"b'\n- '"+strings.Repeat("{a,b}", 40)+"'\n- '"+strings.Repeat("[", 200)+"'\n- '../**'\n---\nx")
	skill(t, filepath.Join(a.Directory, ".wraith", "skills", "theirs"), "---\ndescription: nobody allowed it\npaths: '**'\n---\nx")
	long := strings.Repeat("a", 200) + ".c"
	for _, file := range []string{"docs/one.md", "docs/deep/er/two.tex", "docs/three.txt", "sub/four.bib", "five.bib", long} {
		skill(t, filepath.Join(a.Directory, file), "x\n")
	}
	outside := filepath.Join(t.TempDir(), "docs", "six.md")
	skill(t, outside, "x\n")
	pressed(t, a, func(p pressing) {
		p.known()
		reading := func(path string) string {
			model.will(fmt.Sprintf("read {%q:%q}", "path", path))
			sent, _ := p.says("read "+path, model)
			return sent
		}
		for _, path := range []string{"docs/three.txt", "sub/four.bib", outside, long} {
			if sent := reading(path); strings.Contains(sent, "papers") || strings.Contains(sent, "a trap") || strings.Contains(sent, "theirs") {
				t.Errorf("after %s the assistant was told: %s", path, sent)
			}
		}
		const fits = "the skill papers fits docs/deep/er/two.tex: how papers look\nload one with the tool skill when it fits what you do."
		if sent := reading("docs/deep/er/two.tex"); strings.Count(sent, fits) != 1 || strings.Contains(sent, "- papers") {
			t.Errorf("the assistant was not told of the skill: %s", sent)
		}
		for _, path := range []string{"docs/one.md", "five.bib"} {
			if sent := reading(path); strings.Count(sent, "the skill papers fits") != 1 {
				t.Errorf("after %s the assistant was told again: %s", path, sent)
			}
		}
		p.run("skills")
		p.wait("the row", func() bool {
			return strings.Contains(readerText(a), "● papers  for docs/**/*.{md,tex}, *.bib · how papers look\n")
		})
	})
}

// TestWhatASkillSaysHoldsForTheRestOfItsTurn only: the tools it goes without and how much the model thinks. a job that
// wakes the turn after it rested finds none of it.
func TestWhatASkillSaysHoldsForTheRestOfItsTurn(t *testing.T) {
	a, model := skillsAtWork(t, "auto", "{}", `wraith.commands.create("goon", function(ctx)
  wraith.conversations.tell({ session = ctx.status.conversation, key = "on", text = "go on", wake = true, continues = true }, function() end)
end)`)
	a.Info.Thinking.Values = []any{"low", "high"}
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "careful"), "---\ndescription: looks twice\ndisallowed-tools: Bash, mcp__x, Write(docs/**)\neffort: high\n---\nlook twice")
	skill(t, filepath.Join(place, "odd"), "---\ndescription: odd\neffort: unheard of\ncontext: elsewhere\n---\nodd")
	skill(t, filepath.Join(a.Directory, ".wraith", "skills", "theirs"), "---\ndescription: nobody allowed it\ndisallowed-tools: Bash\neffort: low\n---\nx")
	command := func(text string) string {
		return fmt.Sprintf("request_command {%q:%q,%q:%q}", "command", text, "reason", "test")
	}
	thinks := func() (levels []any) {
		model.mu.Lock()
		defer model.mu.Unlock()
		for _, request := range model.seen {
			levels = append(levels, request.Think)
		}
		model.seen = nil
		return levels
	}
	const without = "the skill careful is followed without the tool request_command"
	pressed(t, a, func(p pressing) {
		p.known()
		model.will(`{"name":"careful"}`, command("echo ran"), `write {"path":"new.txt","content":"x"}`)
		if sent, _ := p.says("one", model); !strings.Contains(sent, without) || strings.Contains(sent, "exit 0") || !strings.Contains(sent, "created new.txt") {
			t.Errorf("the skill does not go without its tool, or without another: %s", sent)
		}
		if said := fmt.Sprint(thinks()); said != "[<nil> high high high]" {
			t.Errorf("the model thought at %s", said)
		}
		model.will(`{"name":"theirs"}`, `{"name":"odd"}`, command("echo ran"))
		if sent, _ := p.says("two", model); strings.Count(sent, without) != 1 || !strings.Contains(sent, "exit 0") {
			t.Errorf("what the skill said outlived its turn: %s", sent)
		}
		if said := fmt.Sprint(thinks()); said != "[<nil> <nil> <nil> <nil>]" {
			t.Errorf("after the turn the model thought at %s", said)
		}

		ended := filepath.Join(a.Directory, "ended")
		wait := strings.TrimSuffix(command("until [ -e ended ]; do sleep 0.02; done"), "}") + `,"background":true}`
		model.will(wait, `{"name":"careful"}`)
		p.says("three", model)
		thinks()
		model.will(command("echo woken"))
		if err := os.WriteFile(ended, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		p.wait("the job wakes the turn", func() bool { sent, _ := model.last(); return strings.Contains(sent, "\nwoken\n") && turnOver(a)() })
		if sent, _ := model.last(); strings.Count(sent, without) != 1 {
			t.Errorf("what the skill said came back with the turn: %s", sent)
		}
		if said := fmt.Sprint(thinks()); said != "[<nil> <nil>]" {
			t.Errorf("the woken turn thought at %s", said)
		}

		model.will(`{"name":"careful"}`)
		p.says("four", model)
		thinks()
		turn := a.turn()
		model.will(command("echo on"))
		p.run("goon")
		p.wait("a package wakes the turn", func() bool { sent, _ := model.last(); return strings.Contains(sent, "\non\n") && turnOver(a)() })
		if said := fmt.Sprint(thinks()); said != "[<nil> <nil>]" || a.turn() != turn {
			t.Errorf("the same turn, woken, thought at %s", said)
		}

		p.run("skills")
		p.wait("the list", func() bool { return strings.Contains(readerText(a), "● careful  looks twice ") })
		for name, wants := range map[string][]string{
			"careful": {"the assistant goes without request_command until your next prompt", "the model thinks at high until your next prompt, where it can", "has no effect here: disallowed-tools mcp__x, disallowed-tools Write(docs/**)"},
			"odd":     {"has no effect here: effort unheard of, context elsewhere"},
		} {
			p.on(name)
			p.keys("enter")
			for _, want := range wants {
				p.wait(want, func() bool { return strings.Contains(strings.ReplaceAll(readerText(a), "\n", " "), want) })
			}
			p.keys("q")
		}
	})
}

// TestASkillForAnAgentIsHandedToOne where agents are there, and read by the assistant itself where none is or can be
// started. the agent may load one that only the user starts when the user asked for it.
func TestASkillForAnAgentIsHandedToOne(t *testing.T) {
	const survey = "---\ndescription: looks at all of it\ncontext: fork\nbackground: true\ndisable-model-invocation: true\n---\nlook at $ARGUMENTS"
	for _, agents := range []bool{true, false} {
		t.Run(fmt.Sprint(agents), func(t *testing.T) {
			lua, roots := "", []plugin.PackageRoot(nil)
			if agents {
				lua, roots = `wraith.plugins.load("wraith.agents", {}, { name = "agents" })`, append(roots, agentsRoot(t))
			}
			a, model := skillsAtWork(t, "auto", "{}", lua, roots...)
			skill(t, filepath.Join(a.Paths.Config, "skills", "survey"), survey)
			const text = "The skill survey. Its files are in "
			pressed(t, a, func(p pressing) {
				p.known()
				load := `{"name":"survey","arguments":"the \"docs\""}`
				model.will(load)
				sent, _ := p.says("/survey the \"docs\"", model)
				if !agents {
					if !strings.Contains(sent, text) || strings.Contains(sent, "tool agent") {
						t.Errorf("without agents the skill was not read: %s", sent)
					}
					return
				}
				if strings.Contains(sent, text) || !strings.Contains(sent, "whose prompt says: call the tool skill with "+`{"arguments":"the \"docs\"","name":"survey"}`) {
					t.Fatalf("the skill was not handed to an agent: %s", sent)
				}

				inside := false
				model.answers = func(request string) string {
					if strings.Contains(request, "survey it all") && !strings.Contains(request, "use the skill /survey") && !inside {
						inside = true
						return load
					}
					return ""
				}
				model.will(`agent {"description":"survey","prompt":"survey it all"}`)
				p.loop(prompt(a, "start it"))
				p.wait("the agent reads it", func() bool {
					model.mu.Lock()
					defer model.mu.Unlock()
					for _, request := range model.seen {
						if said := reads(request); strings.Contains(said, text) && strings.Contains(said, "look at the \"docs\"") && !strings.Contains(said, "start it") {
							return true
						}
					}
					return false
				})
				p.wait("its end", func() bool { return turnOver(a)() && !a.working() })

				model.will(load, load)
				if sent, _ = p.says("again", model); strings.Count(sent, "done by an agent of its own") != 2 || strings.Count(sent, text) != 1 {
					t.Errorf("a second call in the turn does not give the text: %s", sent)
				}
			})
		})
	}
}

// TestTheListsInTheHeadOfASkill are read however they are written, and their patterns fit what one expects of them.
func TestTheListsInTheHeadOfASkill(t *testing.T) {
	a := pluginFixture(t, `
local head, glob = require("wraith.skills.head"), require("wraith.skills.glob")
local wrong = {}
local function reads(field, text, want)
  local fields, problem = head.read("---\n" .. field .. ":" .. text .. "\n---\nx")
  local key = ({ paths = "paths", ["allowed-tools"] = "wants" })[field]
  local said = fields and table.concat(fields[key] or {}, " | ") or problem
  if said ~= want then wrong[#wrong + 1] = field .. ":" .. text .. " reads " .. said end
end
for _, text in ipairs({ " Read, Bash(git add *), Grep", " Read Bash(git add *) Grep", " [Read, 'Bash(git add *)', Grep] # all", "\n- Read\n\n- \"Bash(git add *)\"\n- Grep", " 'Read, Bash(git add *), Grep'", " >\n  Read\n  Bash(git add *)\n  Grep" }) do
  reads("allowed-tools", text, "Read | Bash(git add *) | Grep")
end
reads("allowed-tools", "", "")
reads("allowed-tools", " Bash(a, b) ,, Read)", "Bash(a, b) | Read)")
reads("allowed-tools", "\n- 'Read", "its head has a quote without an end at allowed-tools")
reads("paths", " src/{a,b}/*.ts, my notes/*.md", "src/{a,b}/*.ts | my notes/*.md")
reads("paths", " [\"a b.md\", c]", "a b.md | c")
local function fits(pattern, path, want)
  if glob.fits(glob.read({ pattern }), path) ~= want then wrong[#wrong + 1] = pattern .. " and " .. path end
end
for pattern, paths in pairs({
  ["*.md"] = { { "a.md" }, { "b/a.md", "a.mdx" } }, ["**/*.md"] = { { "a.md", "b/c/a.md" }, { "a.md/b" } },
  ["./src/**"] = { { "src/a", "src/b/c" }, { "src2/a", "a/src/b" } }, ["src/"] = { { "src/a/b" }, { "a" } },
  ["a/**/b/*/c?[0-9x-].{ts,tsx}"] = { { "a/b/d/cé5.ts", "a/1/2/b/d/cc-.tsx" }, { "a/b/c55.ts", "a/b/d/c55.js", "a/b/d/cca.ts" } },
  ["[!a-c]*"] = { { "d", "[" }, { "a", "bd" } }, ["a[b"] = { { "a[b" }, { "ab" } }, ["\\*"] = { { "*" }, { "a" } }, ["{a,b{c,d}}"] = { { "a", "bc", "bd" }, { "b", "ac" } }, [""] = { {}, { "a" } },
}) do
  for index, want in ipairs({ true, false }) do
    for _, path in ipairs(paths[index]) do fits(pattern, path, want) end
  end
end
assert(#wrong == 0, table.concat(wrong, "\n"))
`, shippedRoot(t, "skills", "WRAITH_SKILLS_SOURCE", "wraith.skills"))
	if a.plugins == nil {
		t.Fatal("nothing was read")
	}
}
