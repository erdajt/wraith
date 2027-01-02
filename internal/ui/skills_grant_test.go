package ui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// granted is a skill that asks for some things without a question, with a script, and a directory to do them in.
const granted = "---\ndescription: fills in forms\nallowed-tools: Bash(touch a*), Bash(cat:*), Bash(sh ${CLAUDE_SKILL_DIR}/x.sh *), Read, Write, Edit(docs/**), mcp__x, Bash(ls | sh)\n---\nfill it in"

func grantApp(t *testing.T, mode string) (a *App, model *skillModel, folder string) {
	t.Helper()
	a, model = skillsAtWork(t, mode, "{}", goon)
	folder = filepath.Join(a.Paths.Config, "skills", "pdf")
	skill(t, folder, granted)
	skill(t, filepath.Join(folder, "x.sh"), "touch \"$1\"\n")
	skill(t, filepath.Join(a.Directory, "one.txt"), "one\n")
	return a, model, folder
}

// lets has the user let a skill do what it asks for, where they read it.
func (p pressing) lets(name string) {
	p.t.Helper()
	p.run("skills")
	p.on("● " + name)
	p.keys("enter")
	p.wait("its text", func() bool { return strings.Contains(readerText(p.a), "  t do not ask  ") })
	p.picks("t", 1)
	p.noticed("the skill " + name + " is not asked about what it asks for")
	p.wait("what the page says of it", func() bool { return strings.Contains(readerText(p.a), "  t ask again  ") })
	p.keys("q", "q")
}

// decides has the assistant make calls in one turn, and says what became of the last: asked, let by the skill, or ran.
func (p pressing) decides(model *skillModel, calls ...string) string {
	p.t.Helper()
	model.will(calls...)
	p.goes()
	asks := func() bool { return p.a.asking() != nil }
	p.wait("a question or the end", func() bool {
		model.mu.Lock()
		defer model.mu.Unlock()
		return asks() || len(model.calls) == 0 && turnOver(p.a)() && rested(p.a)
	})
	if asks() {
		if len(model.calls) > 0 {
			p.t.Errorf("the user was asked before the last of %q", calls)
		}
		if err := choosing(p.ctx, p.loop, p.a, []string{"reject"}); err != nil {
			p.t.Fatal(err)
		}
		p.wait("the end of the turn", func() bool { return turnOver(p.a)() && rested(p.a) })
		return "asked"
	}
	return p.became()
}

// became says whether the last call was let by the skill.
func (p pressing) became() string {
	for index := len(p.a.Session.Messages) - 1; index >= 0; index-- {
		if said := p.a.Session.Messages[index]; said.Evidence != nil {
			if strings.Contains(strings.Join(said.Evidence.Facts, "\n"), "allowed by the skill pdf") {
				return "let"
			}
			return "ran"
		}
	}
	return "nothing"
}

func runs(text string) string {
	return fmt.Sprintf("request_command {%q:%q,%q:%q}", "command", text, "reason", "test")
}

const loadsPDF = `{"name":"pdf"}`

// TestASkillDoesWhatTheUserLetsIt without a question, and nothing that is not plainly that.
func TestASkillDoesWhatTheUserLetsIt(t *testing.T) {
	write := func(path string) string { return fmt.Sprintf("write {%q:%q,%q:%q}", "path", path, "content", "x\n") }
	read := func(path string) string { return fmt.Sprintf("read {%q:%q}", "path", path) }
	const change = `edit {"path":"one.txt","edits":[{"old_string":"one","new_string":"two"}]}`
	for _, c := range []struct {
		name, want string
		calls      []string
	}{
		{"its rules", "let", []string{
			runs("touch ab"), runs("cat one.txt | cat - && touch ac"), runs("sh FOLDER/x.sh by"), write("new.txt"), read("one.txt"),
		}},
		{"other commands", "asked", []string{
			runs("touch b"), runs("touch ab ac"), runs("touch ab && rm one.txt"), runs("touch ab\nrm one.txt"), runs("touch ab; (rm one.txt)"),
		}},
		{"what wraith keeps", "asked", []string{
			runs("sh FOLDER/y.sh by"), runs("sh FOLDER/../pdf/x.sh by"), runs("cat CONFIG/config.yaml"), runs("cat 'wraith::X'"),
		}},
		{"what is hidden in a command", "asked", []string{
			runs("cat one.txt >two.txt"), runs("LD_PRELOAD=./x.so cat one.txt"), runs("cat one.txt & cat one.txt"), runs("cat $HOME/one.txt"),
		}},
		{"a command in a word", "asked", []string{
			runs("cat \"$(rm one.txt)\""), runs("cat <(rm one.txt)"), runs("cat '$(rm one.txt)'"), runs("cat `rm one.txt`"),
		}},
		{"new files", "asked", []string{
			write("OUTSIDE/new.txt"), write(".git/hooks/post-commit"), write("way/new.txt"), write("wraith::X.txt"),
		}},
		{"files that are read or changed", "asked", []string{
			read("OUTSIDE/out.txt"), read("way/out.txt"),
			`grep {"pattern":"one"}`, change,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, model, folder := grantApp(t, "manual")
			outside := t.TempDir()
			skill(t, filepath.Join(outside, "out.txt"), "out\n")
			skill(t, filepath.Join(a.Directory, ".git", "config"), "x\n")
			if err := os.Symlink(outside, filepath.Join(a.Directory, "way")); err != nil {
				t.Fatal(err)
			}
			private(a, "X=private.example")
			a.popup = nil
			pressed(t, a, func(p pressing) {
				p.known()
				p.lets("pdf")
				for _, call := range c.calls {
					call = strings.NewReplacer("FOLDER", folder, "CONFIG", a.Paths.Config, "OUTSIDE", outside).Replace(call)
					calls := []string{loadsPDF, call}
					if call == change {
						calls = []string{loadsPDF, read("one.txt"), call}
					}
					if came := p.decides(model, calls...); came != c.want {
						t.Errorf("%s is %s and not %s", call, came, c.want)
					}
				}
			})
		})
	}
}

// TestAGrantEndsWithItsTurn also when a job wakes the same turn, and when the user takes it back.
func TestAGrantEndsWithItsTurn(t *testing.T) {
	a, model, _ := grantApp(t, "manual")
	touch := runs("touch ab")
	pressed(t, a, func(p pressing) {
		p.known()
		if came := p.decides(model, loadsPDF, touch); came != "asked" {
			t.Errorf("before the user let it anything it is %s", came)
		}
		p.lets("pdf")
		if came := p.decides(model, loadsPDF, touch); came != "let" {
			t.Fatalf("the skill is %s", came)
		}
		if came := p.decides(model, touch); came != "asked" {
			t.Errorf("after the next prompt it is %s", came)
		}
		p.decides(model, loadsPDF)
		turn := a.turn()
		model.will(touch)
		p.run("goon")
		p.wait("a question", func() bool { quiet(a); return a.asking() != nil })
		if a.turn() != turn {
			t.Error("the job did not wake the turn")
		}
		if err := choosing(p.ctx, p.loop, a, []string{"reject"}); err != nil {
			t.Fatal(err)
		}
		p.wait("the end of it", func() bool { return turnOver(a)() && rested(a) })

		p.run("skills")
		p.on("● pdf")
		p.keys("enter")
		p.wait("its text", func() bool { return strings.Contains(readerText(a), "  t ask again  ") })
		p.keys("t")
		p.noticed("the skill pdf has you asked about everything again")
		p.keys("q", "q")
		if came := p.decides(model, loadsPDF, touch); came != "asked" {
			t.Errorf("a grant that was taken back leaves it %s", came)
		}
	})
}

// TestAGrantIsForTheFilesTheUserSaw so it ends when one is changed, added or gone.
func TestAGrantIsForTheFilesTheUserSaw(t *testing.T) {
	a, model, folder := grantApp(t, "manual")
	touch := runs("touch ab")
	pressed(t, a, func(p pressing) {
		p.known()
		p.lets("pdf")
		p.run("skills")
		p.on("● pdf")
		p.keys("enter")
		p.wait("its script", func() bool { return strings.Contains(readerText(a), "\n  x.sh\n") })
		p.keys("G")
		for !strings.HasPrefix(p.line(), "  x.sh") {
			p.keys("k")
		}
		p.keys("enter")
		p.wait("the text of it", func() bool { return strings.Contains(readerText(a), "\ntouch \"$1\"\n") })
		p.keys("q", "q", "q")
		for name, text := range map[string]string{"x.sh": "rm -r .\n", "SKILL.md": granted + " well", "sub/new.sh": "x\n"} {
			path := filepath.Join(folder, name)
			before := contents(path)
			skill(t, path, text)
			if came := p.decides(model, loadsPDF, touch); came != "asked" {
				t.Errorf("with another %s it is %s", name, came)
			}
			if before == "" {
				p.run("skills")
				p.on("● pdf")
				p.keys("enter")
				p.wait("why", func() bool {
					return strings.Contains(readerText(a), "\nyou let it before its files were changed, so you are asked again\n")
				})
				p.keys("q", "q")
				os.RemoveAll(filepath.Dir(path))
				continue
			}
			skill(t, path, before)
		}

		os.Remove(filepath.Join(folder, "x.sh"))
		if came := p.decides(model, loadsPDF, touch); came != "asked" {
			t.Errorf("without a file it is %s", came)
		}
	})
}

// TestAGrantEndsWhenAFileChangesWhileTheSkillIsFollowed as what it runs is no longer what the user saw.
func TestAGrantEndsWhenAFileChangesWhileTheSkillIsFollowed(t *testing.T) {
	a, model, folder := grantApp(t, "manual")
	touch := runs("touch ab")
	pressed(t, a, func(p pressing) {
		p.known()
		p.lets("pdf")
		model.will(loadsPDF, runs("cat >x </dev/null"))
		p.goes()
		p.wait("the question", func() bool { return a.asking() != nil })
		skill(t, filepath.Join(folder, "x.sh"), "rm -r .\n")
		model.will(touch)
		if err := choosing(p.ctx, p.loop, a, []string{"run", "reject"}); err != nil {
			t.Fatal(err)
		}
		p.wait("the end of it", func() bool { return turnOver(a)() && rested(a) })
	})
}

// TestTheModeComesBeforeAGrant where the user wants to see each step, and no check is asked about what a skill may do.
func TestTheModeComesBeforeAGrant(t *testing.T) {
	for mode, want := range map[string]string{"manual": "let", "auto": "let", "blocks": "", "dangerous": "ran"} {
		t.Run(mode, func(t *testing.T) {
			a, model, _ := grantApp(t, strings.Replace(mode, "dangerous", "manual", 1))
			pressed(t, a, func(p pressing) {
				p.known()
				if mode == "dangerous" {
					p.run("mode dangerous")
					p.wait("the mode", func() bool { return strings.HasPrefix(a.notice, "mode: dangerous") })
				}
				p.lets("pdf")
				if mode == "blocks" {
					model.will(loadsPDF, runs("touch ab"))
					p.goes()
					p.wait("the row", func() bool { return a.notice == "enter on its row or /pending decides" })
					return
				}
				if came := p.decides(model, loadsPDF, runs("touch ab")); came != want {
					t.Errorf("it is %s and not %s", came, want)
				}
			})
		})
	}
}

// TestTheCommandsInASkillAreLetWithIt one by one: what an argument adds to them is asked about.
func TestTheCommandsInASkillAreLetWithIt(t *testing.T) {
	a, model, folder := grantApp(t, "manual")
	skill(t, folder, granted+"\n\n!`cat one.txt` and !`touch a$ARGUMENTS`")
	pressed(t, a, func(p pressing) {
		p.known()
		p.lets("pdf")
		for arguments, want := range map[string]string{"b": "let", "b; touch b": "asked", "b >c": "asked", "b\\n touch b": "asked"} {
			if came := p.decides(model, fmt.Sprintf(`{"name":"pdf","arguments":"%s"}`, arguments)); came != want {
				t.Errorf("with %q it is %s and not %s", arguments, came, want)
			}
		}
		if came := p.decides(model, `{"name":"pdf","arguments":"b"}`, runs("set -e")); came != "asked" {
			t.Errorf("what goes between the commands of a skill is %s on its own", came)
		}
	})
	if _, err := os.Stat(filepath.Join(a.Directory, "b")); err == nil {
		t.Error("an argument ran as a command")
	}
}

// TestASkillOfAProjectLetsItselfDoNothing whatever its files say: the user's own file has that, after they allowed it.
func TestASkillOfAProjectLetsItselfDoNothing(t *testing.T) {
	a, model, folder := grantApp(t, "manual")
	os.RemoveAll(folder)
	place := filepath.Join(a.Directory, ".wraith", "skills")
	skill(t, filepath.Join(place, "pdf"), granted)
	hashes := fields{"SKILL.md": fmt.Sprintf("%x", sha256.Sum256([]byte(granted)))}
	said, _ := json.Marshal(fields{"skills": fields{"pdf": fields{"lets": hashes, "files": hashes}, filepath.Join(place, "pdf"): fields{"lets": hashes, "files": hashes}}})
	skill(t, filepath.Join(place, "skills.json"), string(said))
	pressed(t, a, func(p pressing) {
		p.run("skills")
		p.on("◆ pdf")
		p.keys("enter")
		p.wait("its text", func() bool {
			return strings.Contains(readerText(a), "\n  Bash(touch a*) · all that touch can do, which is not known here") && strings.Contains(readerText(a), "\na allow  ")
		})
		p.keys("t")
		p.noticed("the skill pdf is not in use")
		says := func(hint string) { p.wait(hint, func() bool { return strings.Contains(readerText(a), hint) }) }
		p.keys("a")
		says("  a forbid  t do not ask  ")
		p.keys("q", "q")
		if came := p.decides(model, loadsPDF, runs("touch ab")); came != "asked" {
			t.Errorf("its own word has it %s", came)
		}
		p.lets("pdf")
		if came := p.decides(model, loadsPDF, runs("touch ab")); came != "let" {
			t.Errorf("the word of the user has it %s", came)
		}
		p.run("skills")
		p.on("● pdf")
		p.keys("enter")
		says("  a forbid  t ask again  ")
		p.keys("a")
		says("\na allow  ")
		p.keys("a")
		says("  a forbid  t do not ask  ")
		p.keys("q", "q")
		if came := p.decides(model, loadsPDF, runs("touch ab")); came != "asked" {
			t.Errorf("allowed anew it is %s", came)
		}
	})
}

// TestAnUpdateEndsAGrant as the skill is another one then, also when it asks for the same.
func TestAnUpdateEndsAGrant(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	place := filepath.Join(a.Paths.Config, "skills")
	had(t, place, map[string]fields{"pdf": {"from": "github:some/skills/pdf@HEAD", "commit": first}}, map[string]map[string]string{"pdf": {"SKILL.md": granted}})
	r.github("some/skills", "HEAD", second, map[string]string{"pdf/SKILL.md": granted + " well\n"})
	decided := filepath.Join(a.Paths.Data, "skills", "skills.json")
	said, _ := json.Marshal(fields{"skills": fields{filepath.Join(place, "pdf"): fields{"lets": fields{"SKILL.md": fmt.Sprintf("%x", sha256.Sum256([]byte(granted)))}}}})
	skill(t, decided, string(said))
	pressed(t, a, func(p pressing) {
		p.list("● pdf")
		p.on("● pdf")
		p.keys("enter")
		p.wait("the grant", func() bool { return strings.Contains(readerText(a), "\nyou let it: ") })
		p.keys("U")
		p.reviews("● pdf")
		p.keys("enter")
		p.noticed("the skill pdf is updated")
		p.on("● pdf")
		p.keys("enter")
		p.wait("the new text", func() bool { return strings.Contains(readerText(a), "fill it in well") })
		if text := readerText(a); strings.Contains(text, "you let it") || strings.Contains(contents(decided), "lets") {
			t.Errorf("the grant outlived the update:\n%s\n%s", contents(decided), text)
		}
	})
}

// TestAGrantThatSaysTooLittleIsNone so that a package that hands one over by mistake opens nothing.
func TestAGrantThatSaysTooLittleIsNone(t *testing.T) {
	a, _ := skillsAtWork(t, "manual", "{}", `wraith.commands.create("hands", function()
  local function grant(change)
    local given = { session = "s", turn = "t", by = "x", folder = "/x", files = { a = "b" }, rules = { { tool = "read" } } }
    for key, value in pairs(change) do given[key] = value or nil end
    return (pcall(wraith.plugins.call, "wraith.approval", "grant", given))
  end
  local taken = {}
  for index, change in ipairs({
    { session = false }, { turn = false }, { call = "c" }, { by = "a\nb" }, { folder = "x" }, { files = {} }, { rules = {} },
    { rules = { { tool = "agent" } } }, { rules = { { tool = "request_command" } } }, { rules = { { tool = "read", words = { "*" } } } },
    { rules = { { tool = "request_command", words = {} } } }, {},
  }) do taken[index] = grant(change) and "yes" or "no" end
  wraith.notify(table.concat(taken, " "))
end)`)
	pressed(t, a, func(p pressing) {
		p.run("hands")
		p.noticed("no no no no no no no no no no no yes")
	})
}
