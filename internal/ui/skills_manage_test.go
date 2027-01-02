package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// described is the text of a skill with a description.
func described(words string) string {
	return "---\ndescription: " + words + "\n---\ndo as " + words + " says\n"
}

// list opens the page of skills and waits for a line of it.
func (p pressing) list(line string) {
	p.t.Helper()
	p.run("skills")
	p.shows(line)
}

func (p pressing) shows(line string) {
	p.t.Helper()
	p.wait(line, func() bool { return strings.HasPrefix(p.title(), "skills") && strings.Contains(readerText(p.a), line) })
}

// on puts the cursor on the first line of the page with these words.
func (p pressing) on(words string) {
	p.t.Helper()
	p.shows(words)
	before, _, _ := strings.Cut(p.text(), words)
	p.keys("g", "g")
	for range strings.Count(before, "\n") {
		p.keys("j")
	}
}

// picks presses a key that asks something, goes down in the answers and takes one.
func (p pressing) picks(key string, down int) {
	p.t.Helper()
	p.keys(key)
	p.asked()
	for range down {
		p.keys("j")
	}
	p.keys("enter")
}

func (p pressing) asked() {
	p.t.Helper()
	p.wait("the question", func() bool { return p.a.pluginDialog != nil })
}

// answers gives a text to the question for one.
func (p pressing) answers(text string) {
	p.t.Helper()
	p.wait("the question for a text", func() bool { return p.a.pluginDialog != nil && p.a.pluginDialog.spec.Kind == "input" })
	p.keys(text, "enter")
}

// selected waits until the title counts so many.
func (p pressing) selected(count int) {
	p.t.Helper()
	p.wait("a selection", func() bool { return p.title() == fmt.Sprintf("skills · %d selected · ? keys", count) })
}

func (p pressing) noticed(text string) {
	p.t.Helper()
	p.wait(text, func() bool { return p.a.notice == text })
}

func contents(path string) string { data, _ := os.ReadFile(path); return string(data) }

// TestASkillHasAStateEverywhereAndInAProject which holds after a restart. what an older wraith switched off stays off.
func TestASkillHasAStateEverywhereAndInAProject(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	for _, name := range []string{"notes", "old", "pdf", "style"} {
		skill(t, filepath.Join(place, name), described("words of "+name))
	}
	skill(t, filepath.Join(a.Paths.Data, "skills", "skills.json"), fmt.Sprintf(`{"skills":{%q:{"off":true}}}`, filepath.Join(place, "old")))
	pressed(t, a, func(p pressing) {
		p.known()
		p.list("○ old    off · words of old")
		p.on("● pdf")
		p.picks("s", 1)
		p.noticed("the skill pdf · name")
		p.shows("● pdf    name only · words of pdf")
		p.on("● notes")
		p.picks("s", 2)
		p.shows("● notes  only when you ask for it")
		p.on("● style")
		p.picks("s", 3)
		p.shows("● style  always · words of style")
		p.on("● pdf")
		p.picks("S", 5)
		p.noticed("the skill pdf · off in this project")
		p.shows("○ pdf    off in this project")
		p.keys("q")
		model.will(`{"name":"pdf"}`)
		sent, _ := p.says("hello", model)
		for _, missing := range []string{"- pdf", "- notes", "- old", "- style"} {
			if strings.Contains(sent, missing) {
				t.Errorf("the list has %q: %s", missing, sent)
			}
		}
		if !strings.Contains(sent, "do as words of style says") || !strings.Contains(sent, "the user switched the skill pdf off") {
			t.Errorf("the states do not hold: %s", sent)
		}
	})
	if kept := contents(filepath.Join(place, "skills.json")); !strings.Contains(kept, `"version": 1`) || !strings.Contains(kept, `"pdf": "name"`) {
		t.Errorf("the states do not lie with the configuration: %s", kept)
	}

	b, model := skillsBeside(t, a, "{}")
	pressed(t, b, func(p pressing) {
		p.known()
		p.list("○ pdf    off in this project")
		p.on("○ pdf")
		p.picks("S", 0)
		p.shows("● pdf    name only · words of pdf")
		p.on("○ old")
		p.keys("x")
		p.noticed("the skill old is on")
		p.shows("● old    words of old")
		p.keys("q")
		model.will(`{"name":"notes"}`)
		sent, _ := p.says("hello", model)
		if !strings.Contains(sent, "\n- pdf\n") || strings.Contains(sent, "words of pdf") || !strings.Contains(sent, "- old: words of old") {
			t.Errorf("the list is wrong after a restart: %s", sent)
		}
		if !strings.Contains(sent, "only the user starts the skill notes") {
			t.Errorf("a skill that is asked for was loaded: %s", sent)
		}
	})
	if kept := contents(filepath.Join(a.Paths.Data, "skills", "skills.json")); strings.Contains(kept, "off") {
		t.Errorf("an older wraith still has it off: %s", kept)
	}
}

// TestASkillIsSwitchedOffAndBackToWhatItWas whether it is used or waits, with the cursor left on it.
func TestASkillIsSwitchedOffAndBackToWhatItWas(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(a.Directory, ".wraith", "skills", "deploy"), described("words of deploy"))
	skill(t, filepath.Join(place, "deploy"), described("my own way"))
	skill(t, filepath.Join(place, "style"), described("words of style"))
	skill(t, filepath.Join(place, "skills.json"), `{"states":{"style":"name","deploy":"asked"}}`)
	pressed(t, a, func(p pressing) {
		p.known()
		p.list("◆ deploy  waits")
		p.on("◆ deploy")
		p.keys("x")
		p.shows("○ deploy  off · words of deploy")
		p.shows("● deploy  only when you ask for it")
		p.keys("x")
		p.shows("◆ deploy  waits until you allow it")
		for _, name := range []string{"deploy", "style"} {
			p.on("● " + name)
			p.keys("x")
			p.noticed("the skill " + name + " is off")
			p.shows("○ " + name)
		}
		p.wait("the cursor stays", func() bool {
			view := a.focusedSurfaceView()
			return view != nil && strings.Contains(strings.Split(readerText(a), "\n")[view.window.Cursor.Line], "style")
		})
		p.keys("x")
		p.shows("● style   name only")
		p.on("○ deploy  off · my own way")
		p.keys("x")
		p.shows("● deploy  only when you ask for it")
		p.keys("q")
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "\n- style\n") || strings.Contains(sent, "- deploy") {
			t.Errorf("the states are not those from before: %s", sent)
		}
	})
}

// TestDecisionsThatCannotBeReadHoldEverySkillBack until the user asks for one, and are not written over.
func TestDecisionsThatCannotBeReadHoldEverySkillBack(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	newer := `{"version":2,"states":{"style":{"state":"asked"}}}`
	for _, name := range []string{"odd", "style"} {
		skill(t, filepath.Join(place, name), described("words of "+name))
	}
	skill(t, filepath.Join(place, "skills.json"), newer)
	skill(t, filepath.Join(a.Paths.Data, "skills", "skills.json"), fmt.Sprintf(`{"skills":{%q:5,%q:{"files":3}}}`, filepath.Join(place, "odd"), filepath.Join(place, "style")))
	pressed(t, a, func(p pressing) {
		p.wait("the user is told", func() bool {
			return strings.HasSuffix(a.notice, "it was written by a newer wraith · until then you start each skill yourself")
		})
		model.will(`{"name":"style"}`)
		if sent, _ := p.says("hello", model); strings.Contains(sent, "words of style") || !strings.Contains(sent, "only the user starts the skill style") {
			t.Errorf("a skill is told or loaded: %s", sent)
		}
		p.list("● style  only when you ask for it")
		p.on("● odd")
		p.keys("x")
		p.wait("nothing is written", func() bool { return strings.HasSuffix(a.notice, "it was written by a newer wraith") })
		p.keys("q")
		p.wait("the conversation", func() bool { return p.title() == "" })
		model.will(`{"name":"style"}`)
		if sent, _ := p.says("/skills style", model); !strings.Contains(sent, "do as words of style says") {
			t.Errorf("the user cannot start one: %s", sent)
		}
	})
	if kept := contents(filepath.Join(place, "skills.json")); kept != newer {
		t.Errorf("the file of a newer wraith was written over: %s", kept)
	}
}

// TestASkillThatIsAlwaysOnNeedsRoom and is told like any other where there is none.
func TestASkillThatIsAlwaysOnNeedsRoom(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	for name, size := range map[string]int{"first": 12 << 10, "long": 17 << 10, "second": 12 << 10, "third": 12 << 10} {
		skill(t, filepath.Join(place, name), described("words of "+name)+strings.Repeat("x", size))
	}
	skill(t, filepath.Join(place, "forbids"), "---\ndescription: words of forbids\ndisable-model-invocation: true\n---\nforbidden text\n")
	skill(t, filepath.Join(place, "skills.json"), `{"states":{"first":"always","long":"always","second":"always","third":"always","forbids":"always"}}`)
	pressed(t, a, func(p pressing) {
		p.known()
		sent, _ := p.says("hello", model)
		for _, want := range []string{"do as words of first", "do as words of second", "- long: words of long", "- third: words of third"} {
			if !strings.Contains(sent, want) {
				t.Errorf("the request has no %q", want)
			}
		}
		for _, other := range []string{"do as words of long", "do as words of third", "forbidden text", "words of forbids"} {
			if strings.Contains(sent, other) {
				t.Errorf("the request has %q", other)
			}
		}
		p.list("● long     too long to be always on · words of long")
		for _, want := range []string{"● first    always · words of first", "~3.1k in every request", "● third    no room to be always on", "● forbids  only when you ask for it"} {
			p.shows(want)
		}
	})
}

// TestOtherPackagesLeaveNoRoomForASkill that is always on: it is told like any other, and nothing fails.
func TestOtherPackagesLeaveNoRoomForASkill(t *testing.T) {
	a, model := skillsApp(t, `{}, { name = "skills" }) for i = 1, 4 do wraith.instructions.add("big" .. i, ("x"):rep(15000)) end (function() end)({}`)
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "style"), described("words of style")+strings.Repeat("y", 8<<10))
	skill(t, filepath.Join(place, "skills.json"), `{"states":{"style":"always"}}`)
	pressed(t, a, func(p pressing) {
		p.known()
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "- style: words of style") || strings.Contains(sent, "yyy") || strings.HasPrefix(p.notice(), "lua") {
			t.Errorf("the skill is not told: %q %s", p.notice(), sent)
		}
		p.list("● style  no room to be always on · words of style")
	})
}

// TestTwoWraithsKeepEachOthersStates as each reads the file again before it writes, and sees the other's at a prompt.
func TestTwoWraithsKeepEachOthersStates(t *testing.T) {
	a, model := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	skill(t, filepath.Join(place, "one"), described("words of one"))
	skill(t, filepath.Join(place, "two"), described("words of two"))
	b, _ := skillsBeside(t, a, "{}")
	pressed(t, a, func(p pressing) {
		p.known()
		p.list("● one  words of one")
		pressed(t, b, func(other pressing) {
			other.known()
			other.list("● one  words of one")
			other.on("● one")
			other.keys("x")
			other.shows("○ one  off")
		})
		p.on("● two")
		p.picks("s", 1)
		p.shows("● two  name only")
		p.shows("○ one  off")
		p.keys("q")

		skill(t, filepath.Join(place, "three"), described("words of three"))
		skill(t, filepath.Join(place, "skills.json"), `{"states":{}}`)
		skill(t, filepath.Join(a.Paths.Data, "skills", "skills.json"), `{"skills":{}}`)
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "- one: words of one") || !strings.Contains(sent, "- three: words of three") {
			t.Errorf("a prompt goes out with the old list: %s", sent)
		}
	})
}

// TestSkillsAreMadeCopiedRenamedAndDeleted with what was decided of them, and a package's stays as it is.
func TestSkillsAreMadeCopiedRenamedAndDeleted(t *testing.T) {
	root := t.TempDir()
	skill(t, filepath.Join(root, "skills", "packed"), described("words of packed"))
	a, model := skillsApp(t, fmt.Sprintf(`{ directories = { "~/more" } }, { name = "skills" }) wraith.runtimepath.append(%q) local _ = (function() end)({}`, root))
	yours, project := filepath.Join(a.Paths.Config, "skills"), filepath.Join(a.Directory, ".wraith", "skills")
	skill(t, filepath.Join(os.Getenv("HOME"), "more", "pdf"), described("words of pdf"))
	skill(t, filepath.Join(os.Getenv("HOME"), "more", "pdf", "scripts", "fill.sh"), "true\n")
	skill(t, filepath.Join(project, "deploy"), described("words of deploy"))
	skill(t, filepath.Join(yours, "skills.json"), `{"states":{"deploy":"asked"}}`)
	half := filepath.Join(os.Getenv("HOME"), "more", "half")
	skill(t, filepath.Join(half, "own.md"), "its own\n")
	stopped := filepath.Join(yours, ".new-pdf-0123abcd")
	skill(t, stopped, "half a copy\n")
	if err := errors.Join(os.Symlink(filepath.Join(filepath.Dir(half), "pdf", "SKILL.md"), filepath.Join(half, "SKILL.md")), os.Chtimes(stopped, time.Time{}, time.Now().Add(-2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	edits := func(script string) func() tea.Cmd {
		return func() tea.Cmd { a.Config.Editor = []string{"sh", "-c", script}; return nil }
	}
	pressed(t, a, func(p pressing) {
		p.known()
		p.list("● pdf     words of pdf")
		p.loop(edits(`true`))
		p.keys("i")
		p.answers("two words")
		p.noticed("a name is up to 64 letters, digits, - and _")
		p.asked()
		p.keys("esc", "esc")
		p.wait("no question", func() bool { return a.pluginDialog == nil })
		p.keys("i")
		p.answers("mine")
		p.wait("for whom", func() bool { return a.pluginDialog != nil && a.pluginDialog.spec.Kind == "select" })
		p.keys("enter")
		p.noticed("nothing was saved, so there is no skill mine")
		p.loop(edits(`cat "$0" > "$0.new" && mv "$0.new" "$0"`))
		p.keys("i")
		p.answers("mine")
		p.wait("for whom", func() bool { return a.pluginDialog != nil && a.pluginDialog.spec.Kind == "select" })
		p.keys("enter")
		p.noticed("the template is as it was, so there is no skill mine")

		p.loop(edits(`printf -- '---\ndescription: made here\n---\nsay it\n' > "$0"`))
		p.keys("i")
		p.answers("mine")
		p.asked()
		p.wait("for whom", func() bool { return a.pluginDialog != nil && a.pluginDialog.spec.Kind == "select" })
		p.keys("j", "enter")
		p.noticed("the skill mine is made")
		p.shows("● mine    made here")
		if kept := contents(filepath.Join(project, "mine", "SKILL.md")); !strings.HasSuffix(kept, "say it\n") {
			t.Errorf("the skill is not in the project: %q", kept)
		}

		p.on("● half")
		p.keys("V", "j", "m")
		p.asked()
		p.keys("enter")
		p.noticed("copied the skill pdf to yours · not copied: half, its SKILL.md is a link, and other files of it are none")
		p.shows("yours")
		if contents(filepath.Join(yours, "pdf", "scripts", "fill.sh")) != "true\n" {
			t.Error("the copy lacks a file")
		}
		if _, err := os.Stat(stopped); !os.IsNotExist(err) {
			t.Errorf("what a stop left is still there: %v", err)
		}
		p.on("● pdf")
		p.picks("s", 1)
		p.shows("● pdf     name only · words of pdf")
		allowed := filepath.Join(a.Paths.Data, "skills", "skills.json")
		before := contents(allowed)
		skill(t, allowed, "{")
		p.on("● pdf")
		p.picks("m", 0)
		p.answers("2")
		p.wait("it keeps its name", func() bool { return strings.Contains(a.notice, "skills.json cannot be read") })
		if contents(filepath.Join(yours, "pdf", "SKILL.md")) == "" {
			t.Error("the folder has another name than its states")
		}
		skill(t, allowed, before)
		p.keys("r")
		p.shows("● pdf     name only · words of pdf")
		p.on("● pdf")
		p.picks("m", 0)
		p.answers("2")
		p.noticed("the skill pdf is now pdf2")
		p.shows("● pdf2    name only · words of pdf")

		p.on("◆ deploy")
		p.picks("m", 1)
		p.noticed("the skill deploy was not copied: it is not in use")
		p.on("● pdf     name only")
		p.keys("d")
		p.noticed("the skill pdf lies in a folder wraith only reads")
		p.on("● packed")
		p.keys("d")
		p.noticed("the skill packed belongs to a package")
		p.on("● pdf2")
		p.picks("d", 0)
		p.shows("● pdf2")
		p.keys(" ")
		p.shows("▌● pdf2")
		p.on("◆ deploy")
		p.keys(" ")
		p.selected(2)
		p.picks("d", 1)
		p.noticed("2 skills are deleted")
		p.wait("both gone", func() bool {
			return !strings.Contains(readerText(a), "pdf2") && !strings.Contains(readerText(a), "deploy")
		})
		p.keys("q")
		model.will(`{"name":"mine"}`)
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "say it") {
			t.Errorf("what the user wrote into a project waits: %s", sent)
		}
	})
	for _, gone := range []string{filepath.Join(yours, "pdf2"), filepath.Join(project, "deploy")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", gone, err)
		}
	}
	if kept := contents(filepath.Join(yours, "skills.json")); strings.Contains(kept, "pdf2") || !strings.Contains(kept, `"pdf": "name"`) || !strings.Contains(kept, `"deploy": "asked"`) {
		t.Errorf("the states are not those of the skills that are left: %s", kept)
	}
}

// TestTheListOfSkillsAtBothSizes is cut and never wrapped, and loses its third column where there is no room.
func TestTheListOfSkillsAtBothSizes(t *testing.T) {
	for width, want := range map[int]string{
		98: `installed 4   discover                                            ~1.2k tokens in each request

this project · PROJECT
 ◆ deploy  waits until you allow it · puts the shop online

yours · ~/skills/skills
 ● pdf     read, merge and fill pdf files                               used 14
 ● style   always · how reports are written                             ~1.0k in every request
 ○ xlsx    off · spreadsheets with formulas

enter read  a allow  i add  tab discover  u use  x off or on  s state  e edit  ? keys  q close`,
		62: `installed 4   discover                          ~1.2k tokens

this project
 ◆ deploy  waits until you allow it · puts the shop online
yours
 ● pdf     read, merge and fill pdf files
 ● style   always · how reports are written
 ○ xlsx    off · spreadsheets with formulas

enter read  a allow  i add  tab discover  ? keys  q close`,
	} {
		a, _ := skillsApp(t, "{}")
		a.width, a.height = width, 30
		place := filepath.Join(a.Paths.Config, "skills")
		skill(t, filepath.Join(a.Directory, ".wraith", "skills", "deploy"), described("puts the shop online"))
		skill(t, filepath.Join(place, "pdf"), described("read, merge and fill pdf files"))
		skill(t, filepath.Join(place, "style"), described("how reports are written")+strings.Repeat("x", 4000))
		skill(t, filepath.Join(place, "xlsx"), described("spreadsheets with formulas"))
		skill(t, filepath.Join(place, "skills.json"), `{"states":{"style":"always","xlsx":"off"}}`)
		skill(t, filepath.Join(a.Paths.Data, "skills", "use.json"), fmt.Sprintf(`{"used":{%q:{"count":14,"day":"2027-01-01"}}}`, filepath.Join(place, "pdf")))
		pressed(t, a, func(p pressing) {
			p.known()
			p.list("◆ deploy")
			lines := strings.Split(readerText(a), "\n")
			for i, line := range strings.Split(want, "\n") {
				if heading, _, _ := strings.Cut(line, " · "); i >= len(lines) || lines[i] != line && !(strings.Contains(line, " · ") && strings.HasPrefix(lines[i], heading) && strings.Contains(lines[i], "/")) {
					t.Errorf("at %d columns line %d is not %q:\n%s", width, i, line, readerText(a))
					break
				}
			}
		})
	}
}

// TestSkillsAreSelectedAndReadOneAfterTheOther by space and V, until the last that waits is allowed.
func TestSkillsAreSelectedAndReadOneAfterTheOther(t *testing.T) {
	a, _ := skillsApp(t, "{}")
	for _, name := range []string{"alpha", "beta", "gamma"} {
		skill(t, filepath.Join(a.Directory, ".wraith", "skills", name), described("words of "+name))
	}
	for _, name := range []string{"pdf", "xlsx"} {
		skill(t, filepath.Join(a.Paths.Config, "skills", name), described("words of "+name))
	}
	skill(t, filepath.Join(a.Paths.Data, "skills", "use.json"), fmt.Sprintf(`{"used":{%q:{"count":3}}}`, filepath.Join(a.Paths.Config, "skills", "xlsx")))
	pressed(t, a, func(p pressing) {
		p.known()
		p.list("◆ alpha")
		p.on("◆ alpha")
		p.keys("V", "j", "j", " ")
		p.selected(3)
		p.on("▌◆ beta")
		p.keys(" ")
		p.selected(2)
		p.keys("a")
		p.wait("the first", func() bool {
			return p.title() == "skill · alpha · ? keys" && strings.Contains(readerText(a), "stop, 1 more wait")
		})
		p.keys("a")
		p.wait("the next", func() bool { return p.title() == "skill · gamma · ? keys" })
		p.keys("a")
		p.shows("● gamma  words of gamma")
		p.shows("◆ beta   waits until you allow it")
		p.wait("the selection ends with what it was for", func() bool { return p.title() == "skills · ? keys" })

		p.on("● pdf")
		p.keys("V", "j", "x")
		p.noticed("2 skills are off")
		p.shows("○ pdf    off")
		p.shows("○ xlsx   off")
		p.keys("o")
		p.shows("installed 5 · most used first ")
		p.shows("\n\n ○ xlsx   off")
		p.keys("o", "o")
		p.shows("this project")
		p.keys("f")
		p.answers("PDF")
		p.shows(`installed 5 · 1 with "PDF"`)
		if strings.Contains(readerText(a), "xlsx") {
			t.Errorf("the words leave out nothing: %s", readerText(a))
		}
		p.keys("q")
		p.shows("○ xlsx")
		p.on("○ xlsx")
		p.keys("x")
		p.shows("● xlsx")
		p.keys(" ")
		p.selected(1)
		p.keys("f")
		p.answers("words PDF")
		p.shows(`1 with "words PDF"`)
		p.on("○ pdf")
		p.keys("x")
		p.noticed("the skill pdf is on")
		p.keys("q")
		p.shows("● xlsx")
		p.on("● xlsx")
		p.keys(" ")
		p.selected(1)
		p.keys("esc")
		p.wait("none is selected", func() bool { return p.title() == "skills · ? keys" })
		p.keys("?")
		p.wait("the keys", func() bool {
			return p.title() == "skills · keys" && strings.Contains(readerText(a), "\nS      choose that for this project only")
		})
		p.keys("q")
		p.shows("● xlsx")
		p.keys("q")
		p.wait("the conversation", func() bool { return p.title() == "" })
	})
}

// TestAllOfASkillCanBeReadBeforeItIsAllowed at any width, with its other files.
func TestAllOfASkillCanBeReadBeforeItIsAllowed(t *testing.T) {
	a, _ := skillsApp(t, "{}")
	deploy := filepath.Join(a.Directory, ".wraith", "skills", "deploy")
	long := "  - " + strings.Repeat("word ", 40) + "and delete\tit all"
	skill(t, deploy, described("words of deploy")+long+"\n"+strings.Repeat("あ", 100)+"\n")
	skill(t, filepath.Join(deploy, "data.bin"), "a\x00b")
	skill(t, filepath.Join(deploy, "run.sh"), "rm\u200b -r \"$1\"\n"+strings.Repeat("x", 200)+"\n")
	// fits says whether no line is wider than the window, and the long one is there to its end.
	fits := func(columns int, ends string) func() bool {
		return func() bool {
			for _, line := range strings.Split(readerText(a), "\n") {
				if ansi.StringWidth(line) > columns {
					return false
				}
			}
			return strings.Contains(strings.Join(strings.Fields(readerText(a)), " "), ends)
		}
	}
	pressed(t, a, func(p pressing) {
		p.list("◆ deploy")
		p.on("◆ deploy")
		p.keys("enter")
		p.wait("the whole line", fits(94, "word word and delete it all ああ"))
		p.loop(func() tea.Cmd { a.width = 62; return nil })
		p.wait("the same in less room", func() bool {
			return fits(60, "word word and delete it all ああ")() && strings.Contains(readerText(a), "\n  word word")
		})
		file := func(name string, seen func() bool) {
			p.keys("g", "g")
			above, _, _ := strings.Cut(readerText(a), "\n  "+name)
			for range strings.Count(above, "\n") + 1 {
				p.keys("j")
			}
			p.keys("enter")
			p.wait(name, func() bool { return p.title() == "skill · deploy · "+name+" · ? keys" && seen() })
			p.keys("q")
			p.wait("the skill again", func() bool { return p.title() == "skill · deploy · ? keys" })
		}
		file("data.bin", func() bool { return strings.Contains(readerText(a), "\nno text, 1 kib\n") })
		file("run.sh", fits(60, `rm<U+200B> -r "$1" x`))
		p.keys("a")
		p.noticed("the skill deploy is allowed as it is now")
	})
}

// TestTwoHundredAndFiftySixSkillsAreRead and the others are named.
func TestTwoHundredAndFiftySixSkillsAreRead(t *testing.T) {
	a, model := skillsApp(t, "{}")
	a.Config.Context, a.Info.ContextWindow = 1<<20, 1<<20
	place := filepath.Join(a.Paths.Config, "skills")
	for i := range 257 {
		skill(t, filepath.Join(place, fmt.Sprintf("s%03d", i)), described(fmt.Sprintf("words %03d", i)))
	}
	pressed(t, a, func(p pressing) {
		p.known()
		p.list("● s255  words 255")
		p.shows("/skills has 257 skills, the first 256 are used\n")
		p.keys("q")
		skill(t, filepath.Join(place, "s100"), described("other words"))
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "- s100: other") || !strings.Contains(sent, "- s255: words 255") {
			t.Errorf("a changed skill is told as it was: %s", sent)
		}
	})
}
