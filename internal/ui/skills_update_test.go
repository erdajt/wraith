package ui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// had puts skills into a place as they were taken from a source, each with its files and what else is kept of it.
func had(t *testing.T, place string, skills map[string]fields, files map[string]map[string]string) {
	t.Helper()
	for name, kept := range skills {
		hashes := map[string]string{}
		for file, text := range files[name] {
			skill(t, filepath.Join(place, name, file), text)
			hashes[file] = fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
		}
		if _, given := kept["files"]; !given {
			kept["files"] = hashes
		}
	}
	data, _ := json.Marshal(fields{"version": 1, "skills": skills})
	skill(t, filepath.Join(place, "skills.json"), string(data))
}

// allows has the user allow skills of the project as they came.
func allows(t *testing.T, a *App, names ...string) {
	t.Helper()
	var own struct{ Skills map[string]fields }
	project, allowed := filepath.Join(a.Directory, ".wraith", "skills"), fields{}
	json.Unmarshal([]byte(contents(filepath.Join(project, "skills.json"))), &own)
	for _, name := range names {
		allowed[filepath.Join(project, name)] = fields{"files": own.Skills[name]["files"]}
	}
	data, _ := json.Marshal(fields{"skills": allowed})
	skill(t, filepath.Join(a.Paths.Data, "skills", "skills.json"), string(data))
}

// reviews waits for what an update would change, with this line.
func (p pressing) reviews(line string) {
	p.t.Helper()
	p.wait(line, func() bool {
		return p.title() == "skills · update · ? keys" && strings.Contains(readerText(p.a), line)
	})
}

// TestAnUpdateTakesWhatItShowed of the skills that are not left out, with what the user gave them, and asks for no other.
func TestAnUpdateTakesWhatItShowed(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	a.height = 60
	place := filepath.Join(a.Paths.Config, "skills")
	from := func(name string) string { return "github:some/skills/" + name + "@HEAD" }
	long := "---\ndescription: fills in forms\n---\nfirst\n" + strings.Repeat("a line\n", 9) + "run `python fill.py`\nlast\n"
	had(t, place, map[string]fields{
		"ends":  {"from": from("ends"), "commit": first},
		"form":  {"from": "skillmd:a/form", "commit": "1234567", "flags": []string{"docs_only"}},
		"gone":  {"from": from("gone"), "commit": first},
		"pdf":   {"from": from("pdf"), "commit": first, "added": "2026-12-24"},
		"same":  {"from": from("same"), "commit": first},
		"style": {"from": "github:some/slow/style@HEAD", "commit": first},
	}, map[string]map[string]string{
		"ends": {"SKILL.md": strings.TrimSpace(described("ends"))}, "form": {"SKILL.md": described("form")}, "gone": {"SKILL.md": described("gone")},
		"pdf": {"SKILL.md": long, "old.md": "old\n"}, "same": {"SKILL.md": described("same")}, "style": {"SKILL.md": described("style")},
	})
	skill(t, filepath.Join(place, "notes"), described("my own"))
	skill(t, filepath.Join(place, "form"), described("form")+"my line\n")
	skill(t, filepath.Join(place, "pdf", "__pycache__", "fill.pyc"), "left by a run")
	kept := contents(filepath.Join(place, "skills.json"))
	skill(t, filepath.Join(place, "skills.json"), strings.Replace(kept, "{", `{"states":{"pdf":"always"},`, 1))
	files := map[string]string{
		"pdf/SKILL.md": strings.Replace(strings.Replace(long, "first\n", "", 1), "python", "uv run", 1), "pdf/new.sh": "one\ntwo\u200b\n",
		"ends/SKILL.md": described("ends"), "same/SKILL.md": described("same"),
	}
	r.github("some/skills", "HEAD", second, files)
	given := make(chan struct{})
	r.on("/hub/repos/some/slow/commits/HEAD", func(_ http.ResponseWriter, request *http.Request) {
		<-request.Context().Done()
		close(given)
	})
	r.stores("a/form", nil, fields{"raw_md": described("form and more"), "verdict": "warn", "security_flags": []string{"docs_only", "network"}})
	pressed(t, a, func(p pressing) {
		p.list("● style")
		p.on("● notes")
		p.keys("U")
		p.noticed("the skill notes has no source to ask")
		p.on("● style")
		p.keys("p")
		p.noticed("the skill style stays as it is when you update")
		p.shows("pinned")
		if asked := r.requests(""); len(asked) > 0 {
			t.Errorf("asked %q before the user wanted an update", asked)
		}

		p.keys("g", "g", "V", "G", " ")
		p.selected(7)
		p.keys("U")
		p.reviews("update 3 skills · enter takes what is shown, space leaves one out")
		for _, lines := range []string{
			"\n✗ gone  github has no folder some/skills/gone\nnothing new: same\nwithout a source: notes\npinned: style\n\n",
			"\n● ends  9d2f1ae → 41c0b7e\n  SKILL.md  +1 -1\n    from line 1\n",
			"\n    -do as ends says\n    \\ no newline at end of file\n    +do as ends says\n",
			"\n● form  1234567 → 9d2f1ae · now makes network calls\n  127.0.0.1: says warn\n  changed here: SKILL.md · updating drops that\n  SKILL.md  +2 -3\n",
			"\n    -my line\n",
			"\n● pdf  9d2f1ae → 41c0b7e\n  SKILL.md  +1 -2\n    from line 1\n     ---\n     description: fills in forms\n     ---\n    -first\n     a line\n",
			"\n    from line 10\n     a line\n     a line\n     a line\n    -run `python fill.py`\n    +run `uv run fill.py`\n     last\n",
			"\n  new.sh  new, a script, 2 lines, with signs you would not see, here as codes\n    +one\n    +two<U+200B>\n  old.md  is removed\n",
		} {
			lines = strings.Replace(lines, "127.0.0.1:", strings.TrimPrefix(r.URL, "http://"), 1)
			if !strings.Contains(p.text(), lines) {
				t.Errorf("%s is not in:\n%s", lines, p.text())
			}
		}
		if strings.Contains(p.text(), "pycache") {
			t.Error("what python left is shown as somebody's change")
		}

		// what is there by now is not what was shown.
		r.gives("/github/some/skills/"+second+"/pdf/SKILL.md", described("something else"))
		p.keys("/", "●", " ", "e", "n", "d", "s", "enter", " ")
		p.reviews("\n○ ends  stays as it is\n")
		p.reviews("update 2 skills")
		p.keys("enter")
		p.noticed("2 skills are updated")
		p.shows("● pdf    always")
		if text := contents(filepath.Join(place, "pdf", "SKILL.md")); text != files["pdf/SKILL.md"] {
			t.Errorf("another text was taken than the one that was shown: %s", text)
		}
		if stat, err := os.Stat(filepath.Join(place, "pdf", "new.sh")); err != nil || stat.Mode()&0o100 == 0 {
			t.Errorf("the script is %v, %v", stat, err)
		}
		if contents(filepath.Join(place, "ends", "SKILL.md")) == files["ends/SKILL.md"] || contents(filepath.Join(place, "pdf", "old.md")) != "" {
			t.Error("the files are not those that were chosen")
		}
		p.on("● style")
		p.keys("p")
		p.noticed("the skill style can be updated again")
		p.keys("U")
		p.reviews("asking for updates · 0 of 1")
		p.wait("the question", func() bool { return len(r.requests("slow")) == 1 })
		p.keys("q")
		p.shows("\nyours · ")
		p.wait("the end of the question", func() bool {
			select {
			case <-given:
				return true
			default:
				return false
			}
		})
		p.on("● pdf")
		p.keys("U")
		p.noticed("nothing new")
	})
	var now struct {
		Skills map[string]struct{ Commit, Added, Tree string }
	}
	json.Unmarshal([]byte(contents(filepath.Join(place, "skills.json"))), &now)
	if pdf := now.Skills["pdf"]; pdf.Commit != second || pdf.Added != "2026-12-24" || pdf.Tree == "" || now.Skills["ends"].Commit != first {
		t.Errorf("the sources are kept as %+v", now.Skills)
	}
	if left, _ := filepath.Glob(filepath.Join(place, ".*")); len(left) > 0 {
		t.Errorf("%q are left", left)
	}
}

// TestAnUpdateFreesNothingUnread neither what could not be shown, nor what had waited, nor what changed on the disk. a
// source a project names is shown before it is asked.
func TestAnUpdateFreesNothingUnread(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	place, project := filepath.Join(a.Paths.Config, "skills"), filepath.Join(a.Directory, ".wraith", "skills")
	had(t, place, map[string]fields{
		"late": {"from": "github:some/skills/late@HEAD"}, "logo": {"from": "github:some/skills/logo@HEAD"}, "new": {"from": "github:some/skills/new@HEAD", "waits": true},
	}, map[string]map[string]string{
		"late": {"SKILL.md": described("late")}, "logo": {"SKILL.md": described("logo"), "logo.png": "a\x00b"}, "new": {"SKILL.md": described("new")},
	})
	had(t, project, map[string]fields{
		"read": {"from": "github:some/skills/read@HEAD"}, "unread": {"from": "github:some/skills/unread@HEAD", "waits": false},
	}, map[string]map[string]string{"read": {"SKILL.md": described("read")}, "unread": {"SKILL.md": described("unread")}})
	allows(t, a, "read")
	r.github("some/skills", "HEAD", second, map[string]string{
		"late/SKILL.md": described("late 2"), "logo/SKILL.md": described("logo"), "logo/logo.png": "a\x00c", "new/SKILL.md": described("new 2"),
		"read/SKILL.md": described("read 2"), "unread/SKILL.md": described("unread 2"),
	})
	pressed(t, a, func(p pressing) {
		p.list("● read")
		p.keys("g", "g", "V", "G", " ")
		p.selected(5)
		p.keys("U")
		p.reviews("● unread  some/skills/unread")
		if asked := r.requests(""); len(asked) > 0 || strings.Contains(p.text(), "logo") {
			t.Errorf("asked %q before the user saw who is asked:\n%s", asked, p.text())
		}
		p.keys("enter")
		p.reviews("update 5 skills")
		for _, line := range []string{"  waits afterwards until you allow it, as this cannot be shown: logo.png\n  logo.png  no text\n", "● unread  some/skills/unread\n  you have not allowed it yet, so it goes on waiting until you read all of it\n"} {
			if !strings.Contains(p.text(), line) {
				t.Errorf("%s is not in:\n%s", line, p.text())
			}
		}
		skill(t, filepath.Join(place, "late"), described("my own by now"))
		p.keys("enter")
		p.noticed("4 skills are updated · not used until you read and allow: unread, logo, new · not updated: late, it was changed meanwhile: update it again")
		for _, line := range []string{"● read    read 2", "◆ unread  waits until you allow it · unread 2", "● late    my own by now", "◆ logo    waits", "◆ new     waits until you allow it · new 2"} {
			p.shows(line)
		}
		// one that is left changes nothing.
		p.on("● late")
		p.keys("U")
		p.reviews("changed here: SKILL.md · updating drops that")
		p.keys("q")
		p.shows("● late    my own by now")
		p.wait("the end of it", func() bool { left, _ := filepath.Glob(filepath.Join(place, ".*")); return len(left) == 0 })
	})
	if kept := contents(filepath.Join(a.Paths.Data, "skills", "skills.json")); strings.Count(kept, `"files"`) != 1 || strings.Count(kept, `"off":"waits"`) != 1+1 {
		t.Errorf("allowed is %s", fmt.Sprint(kept))
	}
}

// TestOnlyWhatStandsOnThePageIsTaken when a drawing fails, or the host takes it back. a project may have anything in the
// file that says where its skills are from.
func TestOnlyWhatStandsOnThePageIsTaken(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r, `
local lines, spans, count = wraith.buffers.set_lines, wraith.buffers.set_spans, 0
function wraith.buffers.set_lines(id, from, to, changed)
	count = count + (table.concat(changed, "\n"):find("delete all of it", 1, true) and 1 or 0)
	if count == 1 then error("no room", 0) end
	if count ~= 2 then return lines(id, from, to, changed) end
end
function wraith.buffers.set_spans(...)
	if count == 2 then count = 3 else return spans(...) end
end`)
	project := filepath.Join(a.Directory, ".wraith", "skills")
	had(t, project, map[string]fields{
		"read": {"from": "skillmd:a/read", "commit": fields{"a": 1}, "flags": []any{fields{"a": 1}, nil, "network"}, "tree": 1, "added": []int{1}},
	}, map[string]map[string]string{"read": {"SKILL.md": described("read")}})
	allows(t, a, "read")
	r.stores("a/read", nil, fields{"raw_md": described("read") + "delete all of it\n"})
	pressed(t, a, func(p pressing) {
		p.list("● read")
		p.keys("g", "g")
		p.on("● read")
		p.keys("U")
		p.reviews("● read  a/read")
		p.keys("enter")
		p.noticed("no room")
		untaken := func() {
			if text := contents(filepath.Join(project, "read", "SKILL.md")); text != described("read") {
				t.Fatal("what was not on the page was taken")
			}
		}
		p.keys("enter")
		p.noticed("not all of it was on the page: look at it now")
		untaken()
		p.keys("enter")
		p.reviews("    +delete all of it")
		untaken()
		p.keys("enter")
		p.noticed("the skill read is updated")
		p.shows("● read  read")
	})
}

// TestAnUpdateLooksAgainBeforeItReplaces at the files and at the user's word for them, when nobody else can change them
// any more.
func TestAnUpdateLooksAgainBeforeItReplaces(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r, `
local lock, meant = wraith.fs.lock, wraith.paths.stdpath("data") .. "/meant.json"
function wraith.fs.lock(path, work)
	if wraith.fs.stat(meant, { missing_ok = true }).exists then
		local change = wraith.json.decode(wraith.fs.read(meant).data)
		wraith.fs.remove(meant)
		wraith.fs.write(change.path, change.text, { overwrite = true })
	end
	return lock(path, work)
end`)
	place, project := filepath.Join(a.Paths.Config, "skills"), filepath.Join(a.Directory, ".wraith", "skills")
	had(t, place, map[string]fields{"late": {"from": "github:some/skills/late@HEAD"}}, map[string]map[string]string{"late": {"SKILL.md": described("late")}})
	had(t, project, map[string]fields{"read": {"from": "github:some/skills/read@HEAD"}}, map[string]map[string]string{"read": {"SKILL.md": described("read")}})
	allows(t, a, "read")
	r.github("some/skills", "HEAD", second, map[string]string{"late/SKILL.md": described("late 2"), "read/SKILL.md": described("read 2")})
	// whileItWaits has a file be changed by somebody else while the update waits for its turn.
	whileItWaits := func(path, text string) {
		data, _ := json.Marshal(fields{"path": path, "text": text})
		skill(t, filepath.Join(a.Paths.Data, "meant.json"), string(data))
	}
	pressed(t, a, func(p pressing) {
		p.list("● late")
		p.on("● late")
		p.keys("U")
		p.reviews("update 1 skill")
		whileItWaits(filepath.Join(place, "late", "SKILL.md"), described("my own by now"))
		p.keys("enter")
		p.noticed("the skill late was not updated: it was changed meanwhile: update it again")
		p.shows("● late  my own by now")

		p.on("● read")
		p.keys("U")
		p.reviews("● read  some/skills/read")
		p.keys("enter")
		p.reviews("update 1 skill")
		whileItWaits(filepath.Join(a.Paths.Data, "skills", "skills.json"), "{}")
		p.keys("enter")
		p.noticed("the skill read is updated · it waits until you read and allow it")
		p.shows("◆ read  waits until you allow it · read 2")
	})
}

// TestTwoSkillsOfOneSourceAreUpdated one after the other, from the answer that was kept of the first.
func TestTwoSkillsOfOneSourceAreUpdated(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	place := filepath.Join(a.Paths.Config, "skills")
	old := map[string]string{"SKILL.md": described("form")}
	had(t, place, map[string]fields{"form": {"from": "skillmd:a/form"}, "other": {"from": "skillmd:a/form"}}, map[string]map[string]string{"form": old, "other": old})
	// nobody says what this one should be, and it is another for the second.
	r.gives("/github/some/skills/9d2f1ae0/more.md", "more\n", "most\n")
	r.stores("a/form", nil, fields{"raw_md": described("form 2"), "files": []fields{listed("more.md", "more\n", elsewhere(r.URL+"/github/some/skills/9d2f1ae0/more.md"))}})
	pressed(t, a, func(p pressing) {
		p.list("● other")
		for _, name := range []string{"form ", "other"} {
			p.on("● " + name)
			p.keys("U")
			p.reviews("more.md  new, 1 line")
			p.keys("enter")
			p.noticed("the skill " + strings.TrimSpace(name) + " is updated")
			p.shows("● " + name + "  form 2")
		}
		if asked := r.requests("/api/"); len(asked) != 1 {
			t.Errorf("asked %q", asked)
		}
	})
	if one, other := contents(filepath.Join(place, "form", "more.md")), contents(filepath.Join(place, "other", "more.md")); one != "more\n" || other != "most\n" {
		t.Errorf("they have %q and %q", one, other)
	}
}

// TestWhatAnUpdateFetchedStaysWhileItIsShown also for hours. when somebody else removes it, the skill here stays.
func TestWhatAnUpdateFetchedStaysWhileItIsShown(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r, `
local rename, meant = wraith.fs.rename, wraith.paths.stdpath("data") .. "/meant.json"
function wraith.fs.rename(from, to)
	if from:find("/.new-", 1, true) and wraith.fs.stat(meant, { missing_ok = true }).exists then
		wraith.fs.remove(meant)
		wraith.fs.remove(from, { recursive = true })
	end
	return rename(from, to)
end`)
	place := filepath.Join(a.Paths.Config, "skills")
	old := map[string]string{"SKILL.md": described("old")}
	had(t, place, map[string]fields{"one": {"from": "github:some/skills/one@HEAD"}, "two": {"from": "github:some/skills/one@HEAD"}}, map[string]map[string]string{"one": old, "two": old})
	r.github("some/skills", "HEAD", second, map[string]string{"one/SKILL.md": described("new")})
	pressed(t, a, func(p pressing) {
		p.list("● two")
		p.on("● one")
		p.keys("U")
		p.reviews("update 1 skill")
		fetched, _ := filepath.Glob(filepath.Join(place, ".new-*"))
		before := time.Now().Add(-2 * time.Hour)
		if len(fetched) != 1 || os.Chtimes(fetched[0], before, before) != nil {
			t.Fatalf("fetched %q", fetched)
		}
		p.keys("enter")
		p.noticed("the skill one is updated")
		p.shows("● one  new")

		p.on("● two")
		p.keys("U")
		p.reviews("update 1 skill")
		fetched, _ = filepath.Glob(filepath.Join(place, ".new-*"))
		if len(fetched) != 1 || os.RemoveAll(fetched[0]) != nil {
			t.Fatalf("fetched %q", fetched)
		}
		p.keys("enter")
		p.noticed("the skill two was not updated: what was fetched for it is gone")
		p.shows("● two  old")
		p.on("● two")
		p.keys("U")
		p.reviews("update 1 skill")
		skill(t, filepath.Join(a.Paths.Data, "meant.json"), "{}")
		p.keys("enter")
		p.noticed("the skill two was not updated: no such file or directory")
		p.shows("● two  old")
	})
	if left, _ := filepath.Glob(filepath.Join(place, ".*")); len(left) > 0 {
		t.Errorf("%q are left", left)
	}
}

// manyFrom loads as many skills that came from folders here, where each is another by now.
func manyFrom(t *testing.T, count int, more string) (a *App, place string) {
	a = linksApp(t, newRegistry(t), more)
	place = filepath.Join(a.Paths.Config, "skills")
	kept, files := map[string]fields{}, map[string]map[string]string{}
	for i := range count {
		name := fmt.Sprintf("s%03d", i)
		from := filepath.Join(os.Getenv("HOME"), "from", name)
		kept[name], files[name] = fields{"from": "file:" + from}, map[string]string{"SKILL.md": described("old")}
		skill(t, from, described("new"))
	}
	had(t, place, kept, files)
	return a, place
}

// TestManySkillsArePinnedAtOnce in the time one callback has.
func TestManySkillsArePinnedAtOnce(t *testing.T) {
	a, place := manyFrom(t, 200, "")
	pressed(t, a, func(p pressing) {
		p.list("● s199")
		p.keys("g", "g", "V", "G", " ")
		p.selected(200)
		p.keys("p")
		p.noticed("200 skills stay as they are when you update")
		p.wait("all of them", func() bool { return strings.Count(readerText(a), " pinned") == 200 })
		if count := strings.Count(contents(filepath.Join(place, "skills.json")), `"pinned": true`); count != 200 {
			t.Errorf("%d are pinned", count)
		}
		p.on("● s199")
		p.keys("enter")
		p.wait("the keys", func() bool { return strings.Contains(readerText(a), "  p unpin  ") })
	})
}

// TestAReviewOfManySkillsIsLeftWithNothingOver though the host takes only so many callbacks at a time, here a few.
func TestAReviewOfManySkillsIsLeftWithNothingOver(t *testing.T) {
	a, place := manyFrom(t, 16, `
local schedule, count = wraith.schedule, 0
function wraith.schedule(run)
	count = count + 1
	assert(count <= 10, "too many at once")
	return schedule(function(...) count = 0 return run(...) end)
end`)
	pressed(t, a, func(p pressing) {
		p.list("● s015")
		p.keys("g", "g", "V", "G", " ")
		p.selected(16)
		p.keys("U")
		p.reviews("update 16 skills")
		p.keys("q")
		p.shows("\nyours · ")
		p.wait("the end of it", func() bool { left, _ := filepath.Glob(filepath.Join(place, ".*")); return len(left) == 0 })
	})
}

// TestAReviewNamesWhatASkillGains beside the lines that say so. a project does not say what was known before.
func TestAReviewNamesWhatASkillGains(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	a.height = 60
	place, project := filepath.Join(a.Paths.Config, "skills"), filepath.Join(a.Directory, ".wraith", "skills")
	old := "---\ndescription: one\nmodel: small\nallowed-tools:\n  - Read\n---\nlook at !`git log`\n"
	had(t, place, map[string]fields{
		"form": {"from": "skillmd:a/form"}, "one": {"from": "github:some/skills/one@HEAD", "commit": first}, "two": {"from": "github:some/skills/two@HEAD"},
	}, map[string]map[string]string{
		"form": {"SKILL.md": described("form"), "fill.py": "fill\n"}, "one": {"SKILL.md": old, "run.sh": "run\n"}, "two": {"SKILL.md": described("two")},
	})
	had(t, project, map[string]fields{"team": {"from": "skillmd:a/team", "flags": []string{"network"}}}, map[string]map[string]string{"team": {"SKILL.md": described("team")}})
	r.github("some/skills", "HEAD", second, map[string]string{
		"one/SKILL.md": strings.NewReplacer("- Read", "- Bash", "git log", "make", "one\n", "one\nhooks: {}\n").Replace(old), "one/run.sh": "run\n",
		"two/SKILL.md": "---\ndescription: two\ncontext: fork\neffort: high\npaths: [a, b]\ndisallowed-tools: Read\n---\nsay`!`no` then\n```!\nmake\n```\n",
	})
	r.stores("a/form", nil, fields{"raw_md": described("form"), "files": []fields{listed("fill.py", "fill\n", fields{"is_script": 1})}})
	allows(t, a, "team")
	r.gives("/api/skills/a/form/files/fill.py", "fill\n")
	r.stores("a/team", nil, fields{"raw_md": described("team 2"), "security_flags": []string{"network"}})
	pressed(t, a, func(p pressing) {
		p.list("● two")
		p.keys("g", "g", "V", "G", " ")
		p.selected(4)
		p.keys("U")
		p.reviews("● team  a/team")
		p.keys("enter")
		p.reviews("update 4 skills")
		for _, line := range []string{
			"\n● team  a/team · makes network calls\n",
			"\n  fill.py  can be run as a program now\n",
			"\n● one  9d2f1ae → 41c0b7e · new: hooks · changed: allowed-tools, commands in its text\n",
			"\n  run.sh  can be run as a program now\n",
			"\n● two  some/skills/two · new: disallowed-tools, effort, context, paths, commands in its text\n",
		} {
			if !strings.Contains(p.text(), line) {
				t.Errorf("%s is not in:\n%s", line, p.text())
			}
		}
		p.keys("enter")
		p.noticed("4 skills are updated")
		p.shows("● one")
	})
	for _, name := range []string{"form/fill.py", "one/run.sh"} {
		if stat, err := os.Stat(filepath.Join(place, name)); err != nil || stat.Mode()&0o100 == 0 {
			t.Errorf("%s is %v, %v", name, stat, err)
		}
	}
}

// TestNothingNewIsOneQuestionForABranch whatever number of skills came from there, and none for a fixed commit.
func TestNothingNewIsOneQuestionForABranch(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r)
	place := filepath.Join(a.Paths.Config, "skills")
	kept, files := map[string]fields{"fixed": {"from": "github:some/skills/fixed@" + first, "commit": first}}, map[string]map[string]string{"fixed": {"SKILL.md": described("fixed")}}
	for i := range 5 {
		name := fmt.Sprintf("s%d", i)
		kept[name], files[name] = fields{"from": "github:some/skills/" + name + "@main", "commit": second}, map[string]string{"SKILL.md": described(name)}
	}
	had(t, place, kept, files)
	r.on("/hub/repos/some/skills/commits/main", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(30 * time.Millisecond)
		fmt.Fprint(w, second)
	})
	pressed(t, a, func(p pressing) {
		p.list("● s4")
		p.keys("g", "g", "V", "G", " ")
		p.selected(6)
		p.keys("U")
		p.noticed("nothing new")
		if asked := r.requests(""); len(asked) != 1 {
			t.Errorf("asked %q", asked)
		}
	})
}

// TestWhatWasLeftOutIsNotFetchedAgain at every update, as long as it is the same.
func TestWhatWasLeftOutIsNotFetchedAgain(t *testing.T) {
	r := newRegistry(t)
	a := linksApp(t, r, later)
	gone := fields{"path": "gone.md", "size_bytes": 5, "sha256": nil, "source_url": r.URL + "/github/some/skills/9d2f1ae0/gone.md"}
	offered := func(tool string) {
		r.stores("a/form", nil, fields{"files": []fields{listed("more.md", "more\n", nil), listed("tool", tool, nil), gone}})
		r.gives("/api/skills/a/form/files/more.md", "more\n")
		r.gives("/api/skills/a/form/files/tool", tool)
	}
	offered("\x7fELF one")
	pressed(t, a, func(p pressing) {
		p.installs(fields{"allow": true}, "a/form")["a/form"].expects(t, "done", "")
		fetched := len(r.requests("/files/"))
		p.list("● form")
		p.on("● form")
		p.keys("U")
		p.noticed("nothing new")
		if again := r.requests("/files/"); len(again) != fetched {
			t.Errorf("fetched %q", again[fetched:])
		}
		offered("no program any more")
		p.run("later 400")
		p.on("● form")
		p.keys("U")
		p.reviews("\n  tool  new, 1 line\n")
	})
}
