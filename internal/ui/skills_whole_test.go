package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// TestASkillThatCannotBeDeletedStays where it is when what was decided of skills cannot be read.
func TestASkillThatCannotBeDeletedStays(t *testing.T) {
	for name, broken := range map[string]func(a *App) (path, text string){
		"the project has a conflict": func(a *App) (string, string) {
			return filepath.Join(a.Directory, ".wraith", "skills", "skills.json"), "<<<<<<< HEAD\n{}"
		},
		"a list": func(a *App) (string, string) {
			return filepath.Join(a.Paths.Data, "skills", "skills.json"), "[1]"
		},
		"a list of skills": func(a *App) (string, string) {
			return filepath.Join(a.Paths.Data, "skills", "skills.json"), `{"skills":[1]}`
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := skillsApp(t, "{}")
			folder := filepath.Join(a.Directory, ".wraith", "skills", "deploy")
			skill(t, folder, described("words of deploy"))
			path, text := broken(a)
			skill(t, path, text)
			pressed(t, a, func(p pressing) {
				p.list("deploy")
				p.on("deploy  ")
				p.picks("d", 1)
				p.wait("that it stays", func() bool {
					return strings.HasPrefix(a.notice, "the skill deploy was not deleted: ") && strings.Contains(a.notice, " cannot be read")
				})
				p.shows("deploy  ")
			})
			if contents(filepath.Join(folder, "SKILL.md")) == "" || contents(path) != text {
				t.Error("the skill is gone, or its file was written over")
			}
		})
	}
}

// TestASkillIsBackWhenItsDecisionsStay because a folder can no longer be written.
func TestASkillIsBackWhenItsDecisionsStay(t *testing.T) {
	a, _ := skillsApp(t, "{}")
	place, locked := filepath.Join(a.Paths.Config, "skills"), t.TempDir()
	skill(t, filepath.Join(place, "pdf"), described("words of pdf"))
	linked := filepath.Join(locked, "skills.json")
	skill(t, linked, `{"states":{"pdf":"name"}}`)
	if err := os.Symlink(linked, filepath.Join(place, "skills.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	if os.WriteFile(filepath.Join(locked, "x"), nil, 0o600) == nil {
		t.Skip("this user can write anywhere")
	}
	pressed(t, a, func(p pressing) {
		p.list("● pdf  name only")
		if strings.Contains(p.text(), "skills.json") {
			t.Errorf("the linked file of states is listed as a skill:\n%s", p.text())
		}
		p.on("● pdf")
		p.picks("d", 1)
		p.wait("that it stays", func() bool { return strings.HasPrefix(a.notice, "the skill pdf was not deleted: ") })
		p.shows("● pdf  name only")
	})
	if contents(filepath.Join(place, "pdf", "SKILL.md")) == "" {
		t.Error("the skill is gone")
	}
}

// TestHowAnInstallationEndedIsSaidLast when the page was closed meanwhile, and not that skills of the project wait.
func TestHowAnInstallationEndedIsSaidLast(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	r.gives("/api/search", offers(2, offer("some/good", nil), offer("some/bad", nil)))
	r.stores("some/good", map[string]string{"SKILL.md": described("words of good")}, nil)
	r.stores("some/bad", map[string]string{"SKILL.md": described("words of bad")}, fields{"raw_md": ""})
	r.gives("/api/skills/some/bad/files/SKILL.md", "something else")
	pressed(t, a, func(p pressing) {
		p.discovers("good ")
		p.keys(" ", "j", " ")
		p.selected(2)
		p.picks("i", 1)
		p.keys("q")
		p.wait("how it ended", func() bool { return strings.Contains(a.notice, "bad") && strings.Contains(a.notice, "good") })
		p.keys()
		if !strings.Contains(a.notice, "not installed") {
			t.Errorf("it ends with %q", a.notice)
		}
	})
}

// TestANewSkillHasNothingOfAnOldOne whose folder was taken away by hand.
func TestANewSkillHasNothingOfAnOldOne(t *testing.T) {
	a, _ := skillsApp(t, "{}")
	place := filepath.Join(a.Paths.Config, "skills")
	had(t, place, map[string]fields{"forms": {"from": "skillmd:some/forms", "waits": true}}, nil)
	skill(t, filepath.Join(a.Paths.Data, "skills", "skills.json"), fmt.Sprintf(`{"skills":{%q:{"off":"held"}}}`, filepath.Join(place, "forms")))
	skill(t, filepath.Join(place, "other"), described("words of other"))
	pressed(t, a, func(p pressing) {
		p.list("● other")
		p.loop(func() tea.Cmd {
			a.Config.Editor = []string{"sh", "-c", `printf -- '---\ndescription: made here\n---\nsay it\n' > "$0"`}
			return nil
		})
		p.keys("i")
		p.answers("forms")
		p.wait("for whom", func() bool { return a.pluginDialog != nil && a.pluginDialog.spec.Kind == "select" })
		p.keys("enter")
		p.noticed("the skill forms is made")
		p.shows("● forms  made here")
	})
	if kept := contents(filepath.Join(place, "skills.json")); strings.Contains(kept, "some/forms") {
		t.Errorf("it still comes from elsewhere: %s", kept)
	}
}

// TestWhatTheRowsOfSkillsSay of names that start alike, of what a skill that is always there does, and of keys.
func TestWhatTheRowsOfSkillsSay(t *testing.T) {
	a, _ := skillsApp(t, "{}")
	a.width, a.height = 62, 50
	place := filepath.Join(a.Paths.Config, "skills")
	long := strings.Repeat("release-notes-", 4)
	skill(t, filepath.Join(place, long+"one"), described("words"))
	skill(t, filepath.Join(place, long+"two"), described("words"))
	skill(t, filepath.Join(place, "style"), "---\ndescription: how to write\neffort: high\npaths: '*.md'\n---\nshort")
	skill(t, filepath.Join(place, "skills.json"), `{"states":{"style":"always"}}`)
	pressed(t, a, func(p pressing) {
		p.list("…notes-one")
		p.shows("…notes-two")
		p.on("…notes-two")
		p.keys("d")
		p.wait("which one", func() bool {
			return a.pluginDialog != nil && strings.HasSuffix(a.pluginDialog.spec.Title, "-notes-two")
		})
		p.keys("enter")
		p.on("● style")
		p.keys("enter")
		p.wait("its page", func() bool { return strings.Contains(readerText(a), "only when you start it by name") })
		if text := p.text(); strings.Contains(text, "told to the assistant once") || !strings.Contains(text, "thinks at high") {
			t.Errorf("the page promises what does not hold:\n%s", text)
		}
		p.keys("?")
		p.wait("the keys", func() bool { return strings.Contains(readerText(a), "all motions of vim") })
		if strings.Contains(p.text(), "…") {
			t.Errorf("a key is not explained whole:\n%s", p.text())
		}
		p.keys("q", "q", "q")
		p.run("set packages.skills.edit_key z")
		p.noticed("/skills has the new key from the next start")
	})
}

// TestASkillOfTheProjectIsMarkedInDiscover as one that is there, and pictures do not push the last column out.
func TestASkillOfTheProjectIsMarkedInDiscover(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	a.width = 98
	r.gives("/api/search", offers(2, offer("some/pdf", fields{"description": strings.Repeat("✅ ⚡ ⭐ ", 30)}), offer("some/other", nil)))
	had(t, filepath.Join(a.Directory, ".wraith", "skills"), map[string]fields{"pdf": {"from": "skillmd:some/pdf"}}, map[string]map[string]string{"pdf": {"SKILL.md": described("words of pdf")}})
	pressed(t, a, func(p pressing) {
		p.discovers("  other ")
		p.shows("◆ pdf ")
		var ends []int
		for _, line := range strings.Split(p.text(), "\n") {
			if strings.Contains(line, "✓ some") {
				ends = append(ends, ansi.StringWidth(line))
			}
		}
		if len(ends) != 2 || ends[0] != ends[1] {
			t.Errorf("the rows end at %v:\n%s", ends, p.text())
		}
	})
}
