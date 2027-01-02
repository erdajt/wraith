package ui

import (
	"crypto/sha1"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// github has the registry stand in for github as well: a repository with files at a commit, which a branch leads to. a
// file whose text begins with "-> " is a link.
func (r *registry) github(repository, branch, commit string, files map[string]string) {
	r.gives("/hub/repos/"+repository+"/commits/"+branch, commit)
	folders := map[string]bool{"": true}
	for name, text := range files {
		r.gives("/github/"+repository+"/"+commit+"/"+name, text)
		for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
			folders[folder] = true
		}
	}
	for folder := range folders {
		entries, all := []fields{}, sha1.New()
		for _, name := range slices.Sorted(func(yield func(string) bool) {
			for name := range files {
				if folder == "" || strings.HasPrefix(name, folder+"/") {
					if !yield(strings.TrimPrefix(strings.TrimPrefix(name, folder), "/")) {
						return
					}
				}
			}
			for other := range folders {
				if other != "" && (folder == "" || strings.HasPrefix(other, folder+"/")) {
					if !yield(strings.TrimPrefix(strings.TrimPrefix(other, folder), "/")) {
						return
					}
				}
			}
		}) {
			full := path.Join(folder, name)
			if folders[full] {
				entries = append(entries, fields{"path": name, "mode": "040000", "type": "tree", "sha": treeOf(files, full)})
				continue
			}
			mode := "100644"
			if strings.HasSuffix(name, ".sh") {
				mode = "100755"
			}
			if strings.HasPrefix(files[full], "-> ") {
				mode = "120000"
			}
			fmt.Fprintln(all, name, files[full])
			entries = append(entries, fields{"path": name, "mode": mode, "type": "blob", "sha": "0", "size": len(files[full])})
		}
		at := commit
		if folder != "" {
			at += ":" + folder
		}
		r.gives("/hub/repos/"+repository+"/git/trees/"+at, fields{"sha": treeOf(files, folder), "tree": entries, "truncated": false})
	}
}

// treeOf is another for a folder whenever something in it is.
func treeOf(files map[string]string, folder string) string {
	all := sha1.New()
	names := []string{}
	for name := range files {
		if folder == "" || strings.HasPrefix(name, folder+"/") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintln(all, name, files[name])
	}
	return fmt.Sprintf("%x", all.Sum(nil))
}

const first, second = "9d2f1ae000000000000000000000000000000000", "41c0b7e000000000000000000000000000000000"

// linksApp loads the package with the registry as github too. more is lua that runs before.
func linksApp(t *testing.T, r *registry, more ...string) *App {
	a, _ := registryApp(t, r, fmt.Sprintf("web.api = %q\n", r.URL+"/hub/")+strings.Join(more, "\n"))
	a.width, a.height = 98, 30
	return a
}

// TestALinkLeadsToTheSkillsOfARepository which are listed, or read when it is one. github's api is asked no more than
// it has to be.
func TestALinkLeadsToTheSkillsOfARepository(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	place := filepath.Join(a.Paths.Config, "skills")
	files := map[string]string{
		"README.md": "x", "skills/docx/SKILL.md": described("writes letters"), "skills/docx/inner/SKILL.md": described("a part of it"),
		"skills/pdf/SKILL.md": described("fills in forms"), "skills/pdf/run.sh": "true\n", "skills/pdf/other.md": "-> ../README.md", "skills/pdf/gone.md": "gone\n",
		"more/pdf/SKILL.md": described("another"), "more/b\u202ead/SKILL.md": described("bad"), "skills/pdf/b\nad.md": "bad\n",
	}
	r.github("some/skills", "HEAD", first, files)
	r.gives("/github/some/skills/"+first+"/skills/pdf/gone.md", 404)
	r.gives("/hub/repos/some/skills/commits/feature", 422)
	files["skills/pdf/SKILL.md"] = described("fills in all forms")
	r.github("some/skills", "feature/forms", second, files)
	pressed(t, a, func(p pressing) {
		p.list("no skills yet")
		p.keys("i")
		p.answers("https://github.com/some/skills")
		p.shows("\nin github.com/some/skills 9d2f1ae ")
		p.shows("\n1 skill is left out, with a name that cannot be shown\n")
		p.shows("\n   docx  writes letters")
		p.shows("\n   pdf   some/skills/more/pdf · another")
		if text := p.text(); strings.Contains(text, "inner") || strings.Contains(text, "a part of it") {
			t.Errorf("a file of a skill is listed as one:\n%s", text)
		}
		p.on("docx  writes")
		p.keys("V", "j", " ")
		p.selected(2)
		p.picks("i", 0)
		p.shows("◆ docx  writes letters")
		p.shows("◆ pdf   some/skills/more/pdf")
		p.keys("q")
		p.shows("◆ docx  waits until you allow it")
		if contents(filepath.Join(place, "docx", "inner", "SKILL.md")) == "" {
			t.Error("a part of a skill is missing")
		}

		// one skill is read at once. its name is taken, and where it came from tells it apart.
		p.keys("q")
		p.run("skills github.com/some/skills/tree/feature/forms/skills/pdf")
		p.wait("the text", func() bool { return p.title() == "skill · some/skills/skills/pdf · ? keys" })
		for _, line := range []string{"\ngithub.com/some/skills/tree/feature/forms/skills/pdf 41c0b7e\n", "\nnobody checked it\n", "fills in all forms", "  other.md  15 bytes · is a link, so it is left out", "  run.sh  5 bytes · a script", "\n1 file is left out, with a name that cannot be shown\n"} {
			if !strings.Contains(p.text(), line) {
				t.Errorf("%q is not in:\n%s", line, p.text())
			}
		}
		r.gives("/github/some/skills/"+second+"/skills/pdf/gone.md", 404)
		p.picks("i", 0)
		p.wait("the taken name", func() bool {
			return a.pluginDialog != nil && strings.HasPrefix(a.pluginDialog.spec.Title, "there is a skill pdf")
		})
		p.keys("j", "enter")
		p.shows("some-pdf without what was left out: other.md is a link, a file with a name that cannot be\n  shown, gone.md is gone\n")
		p.keys("q")
		p.shows("● some-pdf  fills in all forms")

		asked := r.requests("/hub/")
		if len(asked) != 5 || len(r.requests("/commits/feature")) != 2 || len(r.requests("recursive")) != 2 {
			t.Errorf("the api was asked %q", asked)
		}
		// a commit is no branch to ask for, and a raw link leads to the same.
		for _, link := range []string{"blob/" + second + "/skills/pdf/SKILL.md", "blob/feature/forms/skills/pdf/SKILL.md?plain=1#L3"} {
			p.keys("i")
			p.answers("https://github.com/some/skills/" + link)
			p.wait("the text", func() bool { return p.title() == "skill · some/skills/skills/pdf · ? keys" })
			p.keys("q")
			p.shows("● some-pdf")
		}
		if again := r.requests("/hub/"); len(again) != 6 {
			t.Errorf("the api was asked %q", again[len(asked):])
		}
	})
	if kept := contents(filepath.Join(place, "skills.json")); !strings.Contains(kept, `"github:some/skills/skills/pdf@feature/forms"`) || !strings.Contains(kept, `"github:some/skills/more/pdf@HEAD"`) {
		t.Errorf("the sources are not kept: %s", kept)
	}
}

// TestAFolderHereIsALinkToo and what is no link is said in words that help.
func TestAFolderHereIsALinkToo(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r, `require("wraith.skills.link").searched = 4`)
	home, _ := os.UserHomeDir()
	for i := range 5 {
		skill(t, filepath.Join(home, "many", fmt.Sprint(i)), described("one of many"))
	}
	skill(t, filepath.Join(home, "copy", "skills", "one", "inner"), described("a part of one"))
	skill(t, filepath.Join(home, "copy", "b\u202ead"), described("bad"))
	for _, name := range []string{"one", "two"} {
		skill(t, filepath.Join(home, "copy", "skills", name), described("words of "+name))
		skill(t, filepath.Join(home, "copy", "skills", name, ".git", "config.md"), "git's")
	}
	skill(t, filepath.Join(a.Directory, "mine", "pdf"), described("words of pdf"))
	r.stores("anna/pdf", nil, nil)
	free := time.Now().Add(time.Hour)
	limited := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprint(free.Unix()))
		w.WriteHeader(http.StatusForbidden)
	}
	r.on("/hub/repos/some/limited/commits/HEAD", limited)
	r.gives("/hub/repos/some/moved/commits/HEAD", 301)
	r.gives("/hub/repos/some/large/commits/HEAD", first)
	r.gives("/hub/repos/some/large/git/trees/"+first, fields{"sha": "1", "tree": []fields{}, "truncated": true})
	pressed(t, a, func(p pressing) {
		p.run("skills ~/copy")
		p.shows("\n   one  words of one")
		p.shows("\n1 skill is left out, with a name that cannot be shown\n")
		if strings.Contains(p.text(), "inner") {
			t.Errorf("a part of a skill is listed as one:\n%s", p.text())
		}
		p.on("two  words")
		p.keys("enter")
		p.wait("the text", func() bool { return p.title() == "skill · ~/copy/skills/two · ? keys" })
		p.picks("i", 0)
		p.shows("● two  words of two")
		p.keys("q")
		p.shows("\nyours · ")
		if kept := contents(filepath.Join(a.Paths.Config, "skills", "skills.json")); !strings.Contains(kept, `"file:~/copy/skills/two"`) || strings.Contains(kept, ".git") {
			t.Errorf("the source is kept as %s", kept)
		}
		p.on("● two")
		p.keys("U")
		p.noticed("nothing new")
		for link, title := range map[string]string{"./mine/../mine/pdf/SKILL.md": "pdf", strings.TrimPrefix(r.URL, "http://") + "/skills/anna/pdf": "anna/pdf"} {
			p.keys("i")
			p.answers(link)
			p.wait(title, func() bool { return strings.HasSuffix(p.title(), title+" · ? keys") })
			p.keys("q")
			p.shows("\nyours · ")
		}

		for link, words := range map[string]string{
			"~/nothing":                       "there is no folder ~/nothing",
			"https://github.com/some/limited": "github answers no more until " + free.Format("15:04"),
			"https://github.com/some/moved":   "github has it at another address now",
			"some/none":                       "github has no repository some/none, or it is private",
			"~/many":                          "not all of ~/many was looked through: give the path of a folder in it",
			"https://github.com/some/large":   "some/large has more files than github lists: give the link of the folder of a skill",
		} {
			p.keys("i")
			p.answers(link)
			p.shows(words)
			p.keys("q")
			p.shows("\nyours · ")
		}
		for link, words := range map[string]string{
			"https://example.com/some/skills":                   "only links to github.com and skillmd.com are known",
			"https://github.com/some/skills/issues/3":           "give the link of a repository",
			"https://github.com/some/skills/blob/main/other.md": "that file is no SKILL.md",
			"https://skillmd.com/skills/anna/pdf":               "the registry that is set is 127.0.0.1",
			"https://github.com/some/skills/tree/main/../../x":  "that is no path in a repository",
			"what is this": "a name is up to 64 letters, digits, - and _",
		} {
			p.keys("i")
			p.answers(link)
			p.wait(words, func() bool { return strings.HasPrefix(a.notice, words) })
			p.keys("esc", "esc")
			p.wait("the list", func() bool { return a.pluginDialog == nil })
		}
	})
	if strings.Contains(strings.Join(r.requests(""), ""), "%2E") || len(r.requests("limited")) != 1 {
		t.Errorf("asked %q", r.requests(""))
	}
}
