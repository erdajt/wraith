package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// later has the package believe that seconds have passed.
const later = `
local passed, clock = 0, os.time
os.time = function(at) return at and clock(at) or clock() + passed end
wraith.commands.create("later", function(ctx) passed = passed + tonumber(ctx.argument) end)
web.limits.list, web.limits.detail = { { 1000, 1 } }, { { 1000, 1 } }
`

// listed is a file the registry says it keeps, and elsewhere one it only knows of.
func listed(path, text string, changes fields) fields {
	return with(fields{"path": path, "size_bytes": len(text), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(text))), "is_script": 0, "storage": "r2", "source_url": nil}, changes)
}

func elsewhere(url string) fields {
	return fields{"path": "more.md", "size_bytes": 5, "sha256": nil, "is_script": 0, "storage": "github", "source_url": url}
}

// installs has skills installed for the user and returns what became of each, by its slug.
func (p pressing) installs(changes fields, slugs ...string) map[string]outcome {
	p.t.Helper()
	h := p.tries(with(fields{"call": "install", "slugs": slugs}, changes))
	found := map[string]outcome{}
	for _, each := range h.Answers[len(h.Answers)-1].Skills {
		found[each.Slug] = each
	}
	return found
}

// expects looks at what became of one skill.
func (o outcome) expects(t *testing.T, state, words string) {
	t.Helper()
	if o.State != state || !strings.Contains(o.Problem, words) || words == "" && o.Problem != "" {
		t.Errorf("%s is %s: %q, not %s: %q", o.Slug, o.State, o.Problem, state, words)
	}
}

// TestAHostileSkillIsRefusedAlone for each thing it may try. none of them stands in the way of the next one.
func TestAHostileSkillIsRefusedAlone(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later+`web.patience.file = 2000`)
	named := func(path string) fields { return fields{"files": []fields{listed(path, "more\n", nil)}} }
	from := func(url string) fields { return fields{"files": []fields{elsewhere(url)}} }
	many := []fields{listed("SKILL.md", "", nil)}
	for i := range 200 {
		many = append(many, listed(fmt.Sprintf("%d.md", i), "", nil))
	}
	cases := []struct {
		slug    string
		changes fields
		words   string
	}{
		{"a/climbs", named("../../more.md"), "a name that is not safe"},
		{"a/rooted", named("/more.md"), "a name that is not safe"},
		{"a/hidden", named("mo\u200bre.md"), "a name that is not safe"},
		{"a/dotted", named("a/./more.md"), "a name that is not safe"},
		{"a/deep", named("1/2/3/4/5/6/7/8/more.md"), "a name that is not safe"},
		{"a/git", named(".git/config"), "a name that is not safe"},
		{"a/git-file", named("sub/.git"), "a name that is not safe"},
		{"a/git-case", named("sub/.GiT/hooks/more"), "a name that is not safe"},
		{"a/many", fields{"files": many}, "more than 200 files"},
		{"a/claims", fields{"files": []fields{listed("more.md", "more\n", fields{"size_bytes": 21 << 20})}}, "larger than 20 mib together"},
		{"a/other-host", from(r.URL + "@127.0.0.1/github/o/r/9d2f1ae0/more.md"), "an address that is not known"},
		{"a/other-path", from(r.URL + "/github/o/r/9d2f1ae0/../main/more.md"), "an address that is not known"},
		{"a/other-commit", from(r.URL + "/github/o/r/main/more.md"), "not come from the commit"},
		{"a/broken-url", from(r.URL + "/github/o/r/9d2f1ae0/%zz"), "more.md: the address of it cannot be asked"},
		{"a/no-end", fields{"raw_md": "---\nname: a\n"}, "no closing ---"},
		{"a/no-text", fields{"raw_md": "a\u0000b"}, "a file of it is no text"},
		{"a/lines", fields{"raw_md": strings.Repeat("a\n", 4001)}, "more than 4000 lines"},
		{"a/long", fields{"raw_md": strings.Repeat("a", 256<<10+1)}, "larger than 256 kib"},
		{"a/_", nil, ""},
		{"_/odd", nil, ""},
	}
	slugs := []string{}
	for _, each := range cases {
		r.stores(each.slug, nil, each.changes)
		slugs = append(slugs, each.slug)
	}
	for i := range 6 {
		slugs = append(slugs, fmt.Sprintf("b/broken-url-%d", i))
		r.stores(slugs[len(slugs)-1], nil, from(r.URL+"/github/o/r/9d2f1ae0/%zz"))
	}
	r.stores("a/wrong-hash", map[string]string{"more.md": "more\n"}, nil)
	r.gives("/api/skills/a/wrong-hash/files/more.md", "other\n")
	r.stores("a/moved", map[string]string{"more.md": "more\n"}, nil)
	r.gives("/aside", "more\n")
	r.on("/api/skills/a/moved/files/more.md", func(w http.ResponseWriter, request *http.Request) {
		http.Redirect(w, request, "/aside", http.StatusFound)
	})
	r.stores("z/good", map[string]string{"fill.sh": "true\n", "more.md": "more\n"}, nil)
	r.stores("z/script", nil, fields{"files": []fields{listed("fill.sh", "true\n", fields{"is_script": 1}), listed("more.md", "more\n", nil)}})
	r.gives("/api/skills/z/script/files/fill.sh", "true\n")
	r.gives("/api/skills/z/script/files/more.md", "more\n")
	slugs = append(slugs, "a/wrong-hash", "a/moved", "z/good")

	pressed(t, a, func(p pressing) {
		found := p.installs(nil, slugs...)
		for _, each := range cases {
			if each.words != "" {
				found[each.slug].expects(t, "failed", each.words)
			}
		}
		found["a/_"].expects(t, "failed", "its name cannot be one here")
		found["_/odd"].expects(t, "failed", "there is no such skill")
		found["a/wrong-hash"].expects(t, "failed", "more.md is not what")
		found["a/moved"].expects(t, "failed", "has it at another address now")
		found["z/good"].expects(t, "done", "")
		if asked := r.requests("/aside"); len(asked) > 0 || len(r.requests("_/odd")) > 0 {
			t.Errorf("asked %q and %q", asked, r.requests("_/odd"))
		}
		place := filepath.Join(a.Paths.Config, "skills")
		if entries, _ := filepath.Glob(filepath.Join(place, "*")); len(entries) != 2 {
			t.Errorf("there are %q", entries)
		}

		p.installs(fields{"names": fields{"z/good": "../../out"}}, "z/good")["z/good"].expects(t, "failed", "its name cannot be one here")
		p.installs(fields{"names": fields{"z/good": "better"}}, "z/good")["z/good"].expects(t, "done", "")
		p.installs(nil, "z/script")["z/script"].expects(t, "done", "")
		// one that is there is not fetched to be thrown away.
		asked := len(r.requests(""))
		if p.installs(nil, "z/script")["z/script"].expects(t, "taken", "there is a skill script already"); len(r.requests("")) != asked {
			t.Errorf("asked %q", r.requests("")[asked:])
		}
		for name, want := range map[string]os.FileMode{"fill.sh": 0o755, "more.md": 0o644} {
			if info, err := os.Stat(filepath.Join(place, "script", name)); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s has the mode %v: %v", name, info.Mode(), err)
			}
		}
	})
}

// TestTheBytesThatComeAreCounted and not those the registry speaks of.
func TestTheBytesThatComeAreCounted(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later)
	part := string(bytes.Repeat([]byte("a"), 3<<20+1<<19))
	tells := func(slug string, count int, text string) {
		files := []fields{}
		for i := range count {
			name := fmt.Sprintf("%d.md", i)
			files = append(files, listed(name, text, fields{"size_bytes": 1}))
			r.gives("/api/skills/"+slug+"/files/"+name, text)
		}
		r.stores(slug, nil, fields{"files": files})
	}
	tells("a/together", 6, part)
	tells("a/file", 1, part+part[:1<<20])
	tells("a/two", 2, part)
	pressed(t, a, func(p pressing) {
		found := p.installs(nil, "a/together", "a/file", "a/two")
		found["a/together"].expects(t, "failed", "larger than 20 mib together")
		found["a/file"].expects(t, "failed", "sent more than it may")
		found["a/two"].expects(t, "done", "")
		p.installs(fields{"project": true}, "a/two")["a/two"].expects(t, "failed", "larger than 4 mib together")
	})
}

// TestNothingAnAnswerHoldsKeepsTheNextFromComing be it long texts, odd names or work without an end.
func TestNothingAnAnswerHoldsKeepsTheNextFromComing(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later)
	r.gives("/api/skills/a/fails", with(offer("a/fails", nil), fields{"raw_md": "x", "verdict": nil, "ai_audit_verdict": "fail", "deps": []fields{{"slug": nil, "name": "python"}}}))
	r.gives("/api/search", offers(6, offer("../up", nil), offer("a/b/c", nil), offer("a/..", nil), offer("a b/c", nil), offer("a/"+strings.Repeat("b", 200), nil),
		offer("a/long", fields{"description": strings.Repeat("\u200b", 600_000), "category_slug": strings.Repeat("\u3042\u200b", 10_000)})))
	pressed(t, a, func(p pressing) {
		if h := p.searches(fields{"words": strings.Repeat("é", 3000)}); h.slugs() != "a/long" || !strings.Contains(h.notes(), "only the beginning of your words") {
			t.Errorf("found %q, %q\n%s", h.slugs(), h.problem(), h.notes())
		}
		if h := p.tries(fields{"call": "skill", "with": "a/fails"}); h.Answers[1].Skill.Verdict != "fail" || !slices.Equal(h.Answers[1].Skill.Needs, []string{"python"}) {
			t.Errorf("what is null hides the rest: %+v", h.Answers[1].Skill)
		}
		if h := p.tries(fields{"call": "spin"}); h.problem() != "it took too long" {
			t.Errorf("work without an end gives %q", h.problem())
		}
	})
}

// TestManyFilesAtOnceAllCome though wraith takes only so many callbacks at a time.
func TestManyFilesAtOnceAllCome(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later)
	files := map[string]string{}
	for i := range 25 {
		files[fmt.Sprintf("%d.md", i)] = fmt.Sprint(i)
	}
	for _, slug := range []string{"a/one", "a/two", "a/three"} {
		r.stores(slug, files, nil)
	}
	pressed(t, a, func(p pressing) {
		for slug, each := range p.installs(nil, "a/one", "a/two", "a/three") {
			if each.expects(t, "done", ""); each.Got != 26 {
				t.Errorf("%s has %d files", slug, each.Got)
			}
		}
	})
}

// TestEveryHandleIsGivenBack by questions that were answered and by those a newer one took the place of.
func TestEveryHandleIsGivenBack(t *testing.T) {
	for _, slow := range []bool{false, true} {
		r := newRegistry(t)
		a, _ := registryApp(t, r, later)
		gone := make(chan struct{}, 200)
		r.on("/api/search", func(w http.ResponseWriter, request *http.Request) {
			if slow && request.URL.Query().Get("q") != "last" {
				<-request.Context().Done()
				gone <- struct{}{}
				return
			}
			json.NewEncoder(w).Encode(offers(1, offer("a/pdf", nil)))
		})
		pressed(t, a, func(p pressing) {
			for i := range 135 {
				words := fmt.Sprint("w", i, "w")
				p.sends(fields{"call": "search", "with": fields{"words": words}})
				p.wait("a question", func() bool { return len(r.requests(words)) == 1 })
			}
			p.sends(fields{"call": "search", "with": fields{"words": "last"}})
			p.wait("the last answer", func() bool {
				h := p.heard()
				return len(h.Answers) > 0 && h.slugs() == "a/pdf" && len(r.requests("q=last")) == 1
			})
			if slow {
				p.wait("the end of the others", func() bool { return len(gone) == 135 })
			}
		})
	}
}

// TestAStoppedInstallationMakesRoomForTheNext and leaves nothing behind.
func TestAStoppedInstallationMakesRoomForTheNext(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later)
	files := map[string]string{}
	for i := range 12 {
		files[fmt.Sprintf("%d.md", i)] = "more"
	}
	r.stores("a/slow", files, nil)
	for name := range files {
		r.on("/api/skills/a/slow/files/"+name, func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() })
	}
	r.stores("a/quick", map[string]string{"more.md": "more"}, nil)
	r.stores("a/early", files, nil)
	pressed(t, a, func(p pressing) {
		for _, got := range []int{1, 2, 6, 7, 12} {
			if each := p.installs(fields{"stop": got}, "a/early")["a/early"]; each.State != "stopped" {
				t.Errorf("after %d files it is %+v", got, each)
			}
		}
		p.sends(fields{"call": "install", "slugs": []string{"a/slow"}})
		p.wait("six files", func() bool { return len(r.requests("slow/files")) == 6 })
		p.sends(fields{"call": "halt"})
		p.wait("the end", func() bool { return len(p.heard().Answers) == 6 })
		if each := p.heard().Answers[5].Skills[0]; each.State != "stopped" {
			t.Errorf("the slow one is %+v", each)
		}
		p.installs(nil, "a/quick")["a/quick"].expects(t, "done", "")
		if entries, _ := os.ReadDir(filepath.Join(a.Paths.Config, "skills")); len(entries) != 2 || len(r.requests("slow/files")) != 6 {
			t.Errorf("there are %v, and %d files were asked for", entries, len(r.requests("slow/files")))
		}
	})
}

// TestWhatWasAnsweredBeforeIsNotInstalled as if it were new, be it all of a skill or only its text.
func TestWhatWasAnsweredBeforeIsNotInstalled(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later)
	text := described("the text by itself")
	r.stores("a/pdf", nil, fields{"raw_md": nil})
	r.gives("/api/skills/a/pdf/raw", text)
	r.gives("/api/search", offers(1, offer("a/pdf", nil)))
	pressed(t, a, func(p pressing) {
		if h := p.tries(fields{"call": "skill", "with": "a/pdf"}); h.Answers[0].Skill.Source != text {
			t.Errorf("the text is %q, %q", h.Answers[0].Skill.Source, h.problem())
		}
		p.searches(fields{"words": "pdf"})

		// the detail comes anew with another commit, but its text does not.
		p.run("later 290")
		r.stores("a/pdf", nil, fields{"raw_md": nil, "commit_sha": "41c0b7e0"})
		p.run("later 20")
		r.gives("/api/skills/a/pdf/raw", 500)
		if h := p.tries(fields{"call": "skill", "with": "a/pdf"}); !strings.Contains(h.problem(), "answer could not be read") || h.Answers[2].Skill.Source != "" {
			t.Errorf("an old text came with a new commit: %+v", h.Answers[2])
		}
		p.installs(nil, "a/pdf")["a/pdf"].expects(t, "failed", "answer could not be read")

		r.stores("a/pdf", nil, nil)
		p.run("later 400")
		p.tries(fields{"call": "skill", "with": "a/pdf"})
		p.run("later 400")
		r.gives("/api/skills/a/pdf", 500)
		r.gives("/api/search", 500)
		if h := p.tries(fields{"call": "skill", "with": "a/pdf"}); !strings.Contains(h.notes(), "answer could not be read · this is from 6 minutes ago") {
			t.Errorf("an older answer is not named: %q", h.notes())
		}
		p.installs(nil, "a/pdf")["a/pdf"].expects(t, "failed", "answer could not be read")
		if h := p.searches(fields{"words": "pdf"}); h.slugs() != "a/pdf" || !strings.Contains(h.notes(), "this is from") {
			t.Errorf("the older list is %q, %q", h.slugs(), h.notes())
		}
	})
}

// TestAListThatCouldNotBeSortedGoesOnUnsorted and one that was sorted never goes on with another.
func TestAListThatCouldNotBeSortedGoesOnUnsorted(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later+`web.patience.list = 400`)
	fails := "sort"
	r.on("/api/search", func(w http.ResponseWriter, request *http.Request) {
		query := request.URL.Query()
		if fails != "" && query.Has(fails) {
			<-request.Context().Done()
			return
		}
		items, from := []fields{}, 0
		fmt.Sscan(query.Get("offset"), &from)
		for i := range 50 {
			items = append(items, offer(fmt.Sprintf("o/skill-%d", from+i), fields{"repo_stars": from + i}))
		}
		json.NewEncoder(w).Encode(offers(150, items...))
	})
	pressed(t, a, func(p pressing) {
		if h := p.searches(fields{"order": "stars"}); !strings.HasPrefix(h.slugs(), "o/skill-49 ") || !strings.Contains(h.notes(), "most stars among these 50") {
			t.Errorf("the first are %s\n%s", h.slugs(), h.notes())
		}
		sorted := len(r.requests("sort="))
		h := p.tries(fields{"call": "more"})
		if !strings.HasPrefix(h.slugs(), "o/skill-99 ") || !strings.HasSuffix(h.slugs(), " o/skill-0") || !strings.Contains(h.notes(), "most stars among these 100 · ") || len(r.requests("sort=")) != sorted {
			t.Errorf("then come %s\n%s", h.slugs(), h.notes())
		}

		fails = ""
		p.searches(fields{"order": "stars", "words": "b"})
		fails = "offset"
		if h = p.tries(fields{"call": "more"}); !strings.Contains(h.problem(), "does not answer") || len(r.requests("q=b&limit=50&offset=50")) != 0 {
			t.Errorf("a sorted list goes on with %q after %q", h.slugs(), r.requests("q=b"))
		}
	})
}

// TestWhatIsSaidOfARegistryIsTrue of one that is not set, not allowed, closed or not trusted, and of a category.
func TestWhatIsSaidOfARegistryIsTrue(t *testing.T) {
	r := newRegistry(t)
	closed := httptest.NewServer(nil)
	closed.Close()
	untrusted := httptest.NewUnstartedServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = log.New(io.Discard, "", 0)
	untrusted.StartTLS()
	t.Cleanup(untrusted.Close)
	a, _ := registryApp(t, r, later)
	r.gives("/api/categories", []fields{{"slug": "docs", "name": "Docs", "count": 9, "subs": []fields{{"slug": "pdfs", "name": "PDF", "count": 4}}}, {"slug": "devops", "name": "DevOps", "count": 9, "subs": []fields{}}})
	pressed(t, a, func(p pressing) {
		p.tries(fields{"call": "categories"})
		for _, each := range []struct {
			words, category, effect string
		}{{"a", "docs", ""}, {"b", "devops", `"devops" seems to have had no effect`}} {
			r.gives("/api/search", offers(2, offer("a/one", nil), offer("a/two", fields{"category_slug": "pdfs"})))
			p.searches(fields{"words": each.words})
			if h := p.searches(fields{"words": each.words, "category": each.category}); h.notes() != each.effect {
				t.Errorf("of %s it says %q", each.category, h.notes())
			}
		}

		// none of these leaves this computer, whatever is done with it.
		asked, port := len(r.requests("")), r.URL[strings.LastIndex(r.URL, ":")+1:]
		for address, words := range map[string]string{
			"http://localhost:" + port:            "is no address of a registry",
			"http://someone@127.0.0.1:" + port:    "is no address of a registry",
			"https://someone@127.0.0.1:" + port:   "is no address of a registry",
			"http://127.0.0.1:" + port + "/other": "is no address of a registry",
			"file:///etc":                         "is no address of a registry",
			closed.URL:                            "cannot be reached",
			untrusted.URL:                         "cannot be reached",
		} {
			p.run("set packages.skills.registry " + address)
			if h := p.searches(fields{"words": "c"}); !strings.Contains(h.problem(), words) {
				t.Errorf("with %s it says %q", address, h.problem())
			}
		}
		if len(r.requests("")) != asked {
			t.Error("the registry was asked though another one is set")
		}
	})

	a, _ = registryApp(t, &registry{Server: &httptest.Server{}}, later)
	pressed(t, a, func(p pressing) {
		if h := p.searches(fields{"words": "c"}); !strings.Contains(h.problem(), "no registry is set") {
			t.Errorf("without a registry it says %q", h.problem())
		}
	})
}

// TestNothingIsWrittenThroughALinkOfAProject whatever is there at its end.
func TestNothingIsWrittenThroughALinkOfAProject(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later)
	r.stores("a/pdf", nil, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(a.Directory, ".wraith")); err != nil {
		t.Fatal(err)
	}
	pressed(t, a, func(p pressing) {
		p.installs(fields{"project": true}, "a/pdf")["a/pdf"].expects(t, "failed", "leads out of the project")
		if entries, _ := os.ReadDir(outside); len(entries) > 0 {
			t.Errorf("outside the project there are %v", entries)
		}
	})
}

// TestASkillThatTakesThePlaceOfAnotherStartsAnew with no more than each has, and waits. what narrowed the other stays.
func TestASkillThatTakesThePlaceOfAnotherStartsAnew(t *testing.T) {
	r := newRegistry(t)
	a, model := registryApp(t, r, later)
	place := filepath.Join(a.Paths.Config, "skills")
	use := filepath.Join(a.Paths.Data, "skills", "use.json")
	for _, name := range []string{"always", "asked", "here"} {
		skill(t, filepath.Join(place, name), described("the old "+name))
		r.stores("a/"+name, nil, nil)
		r.stores("b/"+name, nil, nil)
	}
	skill(t, filepath.Join(place, "skills.json"), `{"version":1,"states":{"always":"always","asked":"asked"},"skills":{}}`)
	skill(t, use, fmt.Sprintf(`{"projects":{%q:{"here":"always"}}}`, a.Directory))
	pressed(t, a, func(p pressing) {
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "do as the old always says") || !strings.Contains(sent, "do as the old here says") {
			t.Errorf("the old ones are not in use: %s", sent)
		}
		found := p.installs(fields{"replace": true}, "a/always", "b/always", "a/asked", "a/here")
		found["a/always"].expects(t, "done", "")
		found["b/always"].expects(t, "taken", "another of these is the skill always")
		if sent, _ := p.says("and now", model); strings.Contains(sent, "the skill a/") {
			t.Errorf("a new one is in use: %s", sent)
		}
		for _, name := range []string{"always", "asked", "here"} {
			p.tries(fields{"call": "look", "name": name})
			if h := p.tries(fields{"call": "allow"}); h.problem() != "" {
				t.Errorf("%s was not allowed: %s", name, h.problem())
			}
		}
		sent, _ := p.says("and when allowed", model)
		for words, want := range map[string]bool{"the skill a/always": true, "do as the skill a/always says": false, "the skill a/here": true, "do as the skill a/here says": false, "the skill a/asked": false} {
			if strings.Contains(sent, words) != want {
				t.Errorf("that %q is sent is not %v:\n%s", words, want, sent)
			}
		}
	})
}

// TestASkillThatWasSetAsideIsNotUsedUnread when it comes back, and does not come back at all once the user removed it.
func TestASkillThatWasSetAsideIsNotUsedUnread(t *testing.T) {
	r := newRegistry(t)
	a, model := registryApp(t, r, later)
	place := filepath.Join(a.Paths.Config, "skills")
	for _, name := range []string{"kept", "other", "gone", "moved"} {
		r.stores("a/"+name, nil, nil)
	}
	aside := func(name, words string) string {
		path := filepath.Join(place, ".old-"+name+"-0000abcd")
		skill(t, path+"/SKILL.md", described(words))
		return path
	}
	pressed(t, a, func(p pressing) {
		p.installs(fields{"allow": true}, "a/kept", "a/other", "a/gone", "a/moved")
		for _, name := range []string{"kept", "other"} {
			if err := os.RemoveAll(filepath.Join(place, name)); err != nil {
				t.Fatal(err)
			}
		}
		aside("kept", "the skill a/kept")
		aside("other", "what was there before")
		aside("gone", "what was gone")
		aside("moved", "what was moved")
		for range 2 {
			if sent, _ := p.says("hello", model); !strings.Contains(sent, "the skill a/kept") || strings.Contains(sent, "what was there before") {
				t.Errorf("after they came back the assistant hears %s", sent)
			}
		}

		p.list("◆ other")
		p.on("● gone")
		p.picks("d", 1)
		p.noticed("the skill gone is deleted")
		p.on("● moved")
		p.picks("m", 0)
		p.answers("2")
		p.noticed("the skill moved is now moved2")
		p.keys("q")
		if sent, _ := p.says("and then", model); strings.Contains(sent, "what was gone") || strings.Contains(sent, "what was moved") {
			t.Errorf("a skill came back that was removed: %s", sent)
		}
		for _, name := range []string{".old-*", "gone", "moved"} {
			if entries, _ := filepath.Glob(filepath.Join(place, name)); len(entries) > 0 {
				t.Errorf("there are %q", entries)
			}
		}
	})
}

// TestALockAnotherWraithHoldsIsTriedAgain before a skill that was fetched is given up.
func TestALockAnotherWraithHoldsIsTriedAgain(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, later+`require("wraith.skills.fetch").pause = 150`)
	for _, name := range []string{"one", "two"} {
		r.stores("a/"+name, nil, nil)
	}
	path := filepath.Join(a.Paths.Data, "skills", "skills.json.lock")
	skill(t, path, "")
	lock, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	holds := func(how int) {
		if err := unix.Flock(int(lock.Fd()), how); err != nil {
			t.Error(err)
		}
	}
	pressed(t, a, func(p pressing) {
		holds(unix.LOCK_EX)
		free := time.AfterFunc(350*time.Millisecond, func() { holds(unix.LOCK_UN) })
		defer free.Stop()
		p.installs(nil, "a/one")["a/one"].expects(t, "done", "")
		holds(unix.LOCK_EX)
		p.installs(nil, "a/two")["a/two"].expects(t, "failed", "another wraith is changing a skill")
		holds(unix.LOCK_UN)
		if entries, _ := os.ReadDir(filepath.Join(a.Paths.Config, "skills")); slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() != "one" && e.Name() != "skills.json" }) {
			t.Errorf("there are %v", entries)
		}
	})
}
