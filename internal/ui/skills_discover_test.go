package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// discovers opens the page and goes to the side of the registry, of which a line is then there.
func (p pressing) discovers(line string) {
	p.t.Helper()
	p.list("installed")
	p.keys("tab")
	p.shows(line)
}

// looks asks for other words.
func (p pressing) looks(words string) {
	p.t.Helper()
	p.keys("f")
	p.asked()
	for range 20 {
		p.loop(func() tea.Cmd { _, cmd := p.a.Update(tea.KeyMsg{Type: tea.KeyBackspace}); return cmd })
	}
	p.keys(words, "enter")
}

// reads opens the skill under the cursor.
func (p pressing) reads(slug string) {
	p.t.Helper()
	p.keys("enter")
	p.wait(slug, func() bool { return p.title() == "skill · "+slug+" · ? keys" })
}

// line is the one the cursor is on.
func (p pressing) line() (text string) {
	p.loop(func() tea.Cmd {
		text = strings.Split(readerText(p.a), "\n")[p.a.focusedSurfaceView().window.Cursor.Line]
		return nil
	})
	return text
}

// text is what the page shows, read inside the loop.
func (p pressing) text() (text string) {
	p.loop(func() tea.Cmd { text = readerText(p.a); return nil })
	return text
}

// numbered are skills of one owner, each with fewer stars than the one before.
func numbered(name string, from, count int) (found []fields) {
	for i := range count {
		found = append(found, offer(fmt.Sprintf("o/%s-%d", name, from+i), fields{"repo_stars": 10000 - from - i}))
	}
	return found
}

// TestSkillsAreLookedForOnThePage by words, a category, filters and an order, in one question each.
func TestSkillsAreLookedForOnThePage(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	a.width = 98
	r.gives("/api/categories", []fields{
		{"slug": "ai", "name": "AI", "count": 234567, "subs": []fields{}},
		{"slug": "coding", "name": "coding", "count": 880804, "subs": []fields{{"slug": "review", "name": "code review", "count": 237}}},
	})
	late := make(chan struct{})
	first := offers(1942, append([]fields{
		offer("trailofbits/differential-review", fields{"description": "security review of what changed", "repo_stars": 82000, "install_count": 1204}),
		offer("some/reviewer", fields{"verified": false, "description": strings.Repeat("long ", 30)}),
	}, numbered("s", 0, 48)...)...)
	r.on("/api/search", func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Has("offset") {
			select {
			case <-late:
			case <-request.Context().Done():
			}
			from, _ := strconv.Atoi(request.URL.Query().Get("offset"))
			json.NewEncoder(w).Encode(offers(1942, numbered("more", from, 50)...))
			return
		}
		json.NewEncoder(w).Encode(first)
	})
	first["packs"] = []fields{{"owner_handle": "o", "slug": "set", "name": "the set", "item_count": 4}}
	r.gives("/api/leaderboard", offers(2, offer("o/one-review", fields{"category_slug": "coding"}), offer("o/other", nil)))
	pressed(t, a, func(p pressing) {
		p.list("no skills yet")
		p.keys("?")
		p.wait("the keys", func() bool { return p.title() == "skills · keys" })
		p.keys("q")
		p.shows("no skills yet")
		if asked := r.requests(""); len(asked) > 0 {
			t.Errorf("asked %q before the user looked for anything", asked)
		}
		p.keys("tab")
		p.shows("\nrecommended                                                                        50 of 1,942\n\n")
		p.shows("\n   differential-review  security review of what changed           ✓ trailofbits  82.0k★  1.2k↓\n")
		p.shows("long…    some                    7↓\n")

		p.shows("  b 1 bundle  ")
		p.keys("c")
		p.wait("the categories", func() bool {
			return strings.Contains(readerText(a), "\n  all                                                  1,942\n")
		})
		p.keys("G", "k", "k", " ")
		p.wait("those in one", func() bool { return strings.Contains(readerText(a), "    code review") })
		p.keys("j", "enter")
		p.shows("\ncoding › code review · recommended ")
		p.keys("F")
		p.wait("the filters", func() bool { return strings.Contains(readerText(a), "\npublisher       any") })
		p.keys("j", "enter", "j", "j", "j", "enter", "enter")
		p.wait("their values", func() bool {
			return strings.Contains(readerText(a), "\npublisher       verified only") && strings.Contains(readerText(a), "\nworks with      cursor")
		})
		p.keys("q")
		p.shows("code review · recommended · verified · works with cursor ")
		p.shows(`1 left out: 127.0.0.1`)
		p.looks("review & more")
		p.shows(`"review & more" · coding › code review`)
		p.picks("o", 2)
		p.shows("most installs")
		want := "GET /api/search?q=review%20%26%20more&category=review&verified=true&agent=cursor&sort=installs&limit=50"
		p.wait("the question", func() bool { return len(r.requests("sort=")) > 0 })
		if asked := r.requests("/api/search"); len(asked) != 5 || asked[4] != want {
			t.Errorf("asked %q", asked)
		}

		// more is put under what is there, while the user moves and goes on moving.
		p.picks("o", 1)
		p.shows("· most stars ·")
		p.wait("the last answer", func() bool {
			return strings.Contains(readerText(a), "\n\n1 left out") && strings.Contains(readerText(a), "\n   more")
		})
		p.on("   more")
		p.keys("enter", "k", "k")
		p.shows("asking 127.0.0.1")
		close(late)
		p.keys("k")
		p.shows("99 of 1,942")
		if line := p.line(); !strings.HasPrefix(line, "   s-45") {
			t.Errorf("the cursor was taken to %q", line)
		}
		p.on("   more\n")
		p.keys("enter")
		p.shows("149 of 1,942")
		if line := p.line(); !strings.HasPrefix(line, "   more-100") {
			t.Errorf("the cursor is on %q, not on the first of those that came", line)
		}

		p.picks("o", 6)
		p.shows(`trending in 30 days`)
		p.shows("nothing found for")
		p.keys("F", "x", "q")
		p.looks("review")
		p.shows("1 of the 2 that trend fit")
		p.shows("this list knows main categories only")
		p.shows("   one-review")
	})
}

// TestEveryRowIsSelectedAtOnce on both sides, however many there are, and the cursor stays with the user.
func TestEveryRowIsSelectedAtOnce(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	a.width = 62
	for i := range 80 {
		skill(t, filepath.Join(a.Paths.Config, "skills", fmt.Sprintf("mine-%02d", i)), described("words"))
	}
	r.gives("/api/search", offers(82, append(numbered("s", 0, 80), offer("one/twice", nil), offer("other/twice", fields{"verified": false}))...))
	pressed(t, a, func(p pressing) {
		p.list("mine-79")
		all := func(count int, first string) {
			p.on(first)
			p.keys("V", "G", " ")
			p.selected(count)
			p.on("▌")
			p.keys("esc", "j", "j")
			p.wait("none selected", func() bool { return p.title() == "skills · ? keys" })
			if line := p.line(); !strings.Contains(line, "-02") && !strings.Contains(line, "-2 ") {
				t.Errorf("the cursor was taken to %q", line)
			}
		}
		all(80, "● mine-00")
		p.keys("tab")
		p.shows("recommended")
		all(82, "   s-0 ")
		// where there is little room the owner is said of those whose name is there twice.
		p.shows("   twice  one · words of twice                     ✓        \n   twice  other · words of twice ")
	})
}

// TestAnAnswerStandsUnderItsOwnQuestion whatever is asked, left or given up in between.
func TestAnAnswerStandsUnderItsOwnQuestion(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, `assert(#require("wraith.skills.text").wrap("日本", -5) == 2)`)
	a.width = 98
	var asked atomic.Int32
	list := offers(0, numbered("s", 0, 50)...)
	list["total"] = 1e300
	for _, item := range list["items"].([]fields) {
		item["description"] = strings.Repeat("日本語", 60)
	}
	r.on("/api/search", func(w http.ResponseWriter, request *http.Request) {
		switch {
		case asked.Add(1) == 1:
			<-request.Context().Done()
		case request.URL.Query().Has("verified"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			json.NewEncoder(w).Encode(list)
		}
	})
	r.gives("/api/categories", []fields{{"slug": "ai", "name": "AI", "count": 7, "subs": []fields{}}})
	r.gives("/api/packs", fields{"items": []fields{{"owner_handle": "o", "slug": "set", "name": "the set", "item_count": 1}}, "total": 1})
	r.gives("/api/packs/o/set", offers(1, offer("o/one", nil)))
	pressed(t, a, func(p pressing) {
		p.discovers("asking")
		p.wait("the first question", func() bool { return asked.Load() == 1 })
		p.keys("c")
		p.wait("the categories", func() bool { return strings.Contains(readerText(a), "\n  all\n") })
		p.keys("q")
		p.shows("   s-0   日本語")
		if !strings.Contains(p.text(), "\nrecommended ") {
			t.Errorf("a number without an end breaks the page:\n%s", p.text())
		}
		p.keys("F")
		p.wait("the filters", func() bool { return strings.Contains(readerText(a), "\npublisher") })
		p.keys("j", "enter", "q")
		p.shows("answer could not be read")
		p.on("   more")
		p.keys("enter")
		p.wait("the same question", func() bool { return len(r.requests("verified")) == 2 })
		if more := r.requests("offset"); len(more) > 0 {
			t.Errorf("asked for %q under another question", more)
		}

		p.keys("b")
		p.on(" ▸ the set")
		p.keys("enter")
		p.shows("in the bundle the set")
		p.keys("f")
		p.asked()
		p.keys("esc", "esc")
		p.wait("no question", func() bool { return a.pluginDialog == nil })
		p.keys("r")
		p.shows("in the bundle the set")
		p.keys("b")
		p.shows("recommended · verified")
		p.keys("b")
		p.shows("\nbundles  ")
		p.keys("q")
		p.shows("recommended · verified")
		p.keys("b")
		p.on(" ▸ the set")
		p.keys("enter")
		p.shows("in the bundle the set")
		p.looks("x")
		p.shows("\nbundles for \"x\"")
		p.keys("q")
		p.shows("recommended · verified")
		if p.notice() != "" {
			t.Errorf("the notice is %q", p.notice())
		}
	})
}

// TestTheListSaysWhatItWaitsFor above what was found before, until an answer comes or the user has it stopped.
func TestTheListSaysWhatItWaitsFor(t *testing.T) {
	r := newRegistry(t)
	var stopped, once atomic.Int32
	a, _ := registryApp(t, r, `require("wraith.skills.discover").patient = 100`)
	r.on("/api/search", func(w http.ResponseWriter, request *http.Request) {
		switch words := request.URL.Query().Get("q"); words {
		case "busy":
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
		case "slow":
			<-request.Context().Done()
			stopped.Add(1)
		case "page":
			fmt.Fprint(w, "<html>")
		case "once":
			if once.Add(1) > 1 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			json.NewEncoder(w).Encode(offers(1, offer("o/kept", nil)))
		case "none":
			json.NewEncoder(w).Encode(offers(0))
		default:
			json.NewEncoder(w).Encode(offers(1, offer("o/first", nil)))
		}
	})
	r.stores("o/first", nil, nil)
	pressed(t, a, func(p pressing) {
		p.discovers("   first")
		// a skill is read while an answer is waited for. that question is asked again afterwards.
		p.looks("slow")
		p.shows("· x stops\n   first")
		p.on("   first")
		p.reads("o/first")
		p.keys("q")
		p.shows("\n\"slow\" · recommended\nasking 127.0.0.1")
		p.looks("busy")
		p.shows("\n\"busy\" · recommended\n127.0.0.1")
		p.shows("is busy · asked again in 5 s · x stops\n   first")
		p.keys("x")
		p.shows("stopped · r asks again\n   first")
		p.looks("slow")
		p.shows("it is slow today · x stops")
		p.keys("tab")
		p.shows("no skills yet")
		p.keys("tab")
		p.shows("it is slow today · x stops")
		p.keys("q")
		p.wait("the conversation", func() bool { return p.title() == "" && stopped.Load() == 3 })
		p.discovers("asking")
		p.looks("page")
		p.shows("answer could not be read · r asks again")
		p.looks("none")
		p.shows(`nothing found for "none" · f other words`)
		if strings.Contains(p.text(), "first") || p.notice() != "" {
			t.Errorf("notice %q on %s", p.notice(), p.text())
		}
		p.looks("once")
		p.shows("   kept")
		p.keys("r")
		p.shows("answer could not be read · this is from just now")
		p.shows("   kept")
		// what was asked last is what is shown, whatever comes of the question before it.
		p.looks("slow")
		p.looks("again")
		p.shows("   first")
	})

	a, _ = skillsApp(t, `{ registry = "" }`)
	pressed(t, a, func(p pressing) {
		p.list("no skills yet")
		p.keys("tab")
		p.noticed("no registry is set · packages.skills.registry")
		if strings.Contains(p.text(), "discover") {
			t.Errorf("the page tells of a side there is not: %s", p.text())
		}
	})
}

// TestASkillIsReadAndThenInstalled with its other files, and is used at once. one that takes the name of another asks.
func TestASkillIsReadAndThenInstalled(t *testing.T) {
	r := newRegistry(t)
	a, model := registryApp(t, r, "")
	a.width = 98
	yours := filepath.Join(a.Paths.Config, "skills")
	r.gives("/api/search", offers(3, offer("some/pdf", nil), offer("evil/pdf", fields{"verdict": "fail"}), offer("wrong/file", nil)))
	r.stores("some/pdf", map[string]string{"scripts/fill.sh": "fill \u202e it\n", "z.md": "last"}, fields{
		"raw_md": "---\nname: pdf\ndescription: fills forms\nhooks: x\n---\nrun fill.sh\n", "repo_stars": 194500, "install_count": 798,
		"security_flags": []string{"executes_scripts"}, "license": nil,
	})
	r.stores("wrong/file", nil, fields{"files": []fields{listed("bad.md", "bad", nil), with(elsewhere(r.URL+"/github/x"), fields{"path": strings.Repeat("a", 110) + ".sh", "is_script": 1})}})
	skill(t, filepath.Join(yours, "skills.json"), `{"version":1,"states":{"file":"asked"},"skills":{}}`)
	r.gives("/api/skills/wrong/file/files/bad.md", "other")
	r.gives("/github/some/skills/9d2f1ae0/far.md", "as it was read", "another one")
	r.stores("evil/pdf", nil, fields{"files": []fields{
		{"path": "far.md", "size_bytes": 5, "source_url": r.URL + "/github/some/skills/9d2f1ae0/far.md"},
	}, "verdict": "fail", "audits": []fields{
		{"auditor": "one", "verdict": "fail", "findings": []fields{{"title": "sends files away"}}}, {"auditor": "two", "verdict": "pass", "findings": []fields{{"title": "no license"}}},
	}})
	pressed(t, a, func(p pressing) {
		p.discovers("   pdf")
		p.keys("i")
		p.asked()
		p.keys("esc")
		p.reads("some/pdf")
		for _, want := range []string{
			"fills forms\n✓ some · github.com/some/skills 9d2f1ae · 194k★ · installed 798 times · 2026-07-06\nno license is named\n",
			"\nno scanner found anything (1 of 1)\nruns scripts\n3 files, ", "\nhas no effect here: hooks\n", "\nrun fill.sh\n",
			"\ninstalled together with\n  scripts/fill.sh  12 bytes\n  z.md  4 bytes\n", "\ni install and allow  enter read a file  ? keys  q back",
		} {
			if !strings.Contains(p.text(), want) {
				t.Errorf("the page does not say %q:\n%s", want, p.text())
			}
		}
		p.keys("G", "k", "k", "k", "enter")
		p.wait("the file", func() bool {
			return p.title() == "skill · some/pdf · scripts/fill.sh · ? keys" && strings.Contains(readerText(a), "fill <U+202E> it")
		})
		p.keys("i")
		p.noticed("read it first, then i again")
		if line := p.line(); !strings.HasPrefix(line, "  scripts/fill.sh") {
			t.Errorf("back from the file the cursor is on %q", line)
		}
		p.picks("i", 0)
		p.noticed("the skill pdf is installed and allowed")
		p.shows(" ● pdf ")
		p.keys("q")
		model.will(`{"name":"pdf"}`)
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "run fill.sh") {
			t.Errorf("the assistant was given %s", sent)
		}

		p.discovers(" ● pdf   words of pdf   ")
		p.keys("j", "j")
		p.reads("wrong/file")
		for _, want := range []string{"\nits name is set to asked: it is used only when you ask for it\n", "aaaa.sh  5 bytes · a script · not checked by 127.0.0.1"} {
			if !strings.Contains(p.text(), want) {
				t.Errorf("the page does not say %q:\n%s", want, p.text())
			}
		}
		p.keys("G", "k", "k", "enter")
		p.wait("no such file", func() bool { return strings.HasPrefix(a.notice, "bad.md is not what 127.0.0.1") })
		p.keys("q")
		p.shows(" ● pdf ")
		p.keys("k")
		p.reads("evil/pdf")
		p.keys("G", "k", "k", "enter")
		p.wait("the file", func() bool { return strings.Contains(readerText(a), "as it was read") && a.notice == "" })
		p.keys("q")
		p.wait("its skill", func() bool { return p.title() == "skill · evil/pdf · ? keys" })
		if !strings.Contains(p.text(), "\none says fail: sends files away\ntwo let it pass, but notes: no license\n127.0.0.1") {
			t.Errorf("what was found is not said:\n%s", p.text())
		}
		p.picks("i", 1)
		p.wait("for whom", func() bool {
			return a.pluginDialog != nil && strings.HasPrefix(a.pluginDialog.spec.Title, "install evil/pdf")
		})
		p.keys("enter")
		p.wait("the name is taken", func() bool {
			return a.pluginDialog != nil && a.pluginDialog.spec.Title == "there is a skill pdf already"
		})
		p.keys("j", "enter")
		p.noticed("the skill pdf was not installed: far.md was changed since you read it")
		p.shows("✗ evil-pdf  far.md was changed since you read it")
		p.reads("evil/pdf")
		if !strings.Contains(p.text(), "\n  far.md  5 bytes · not checked by 127.0.0.1") {
			t.Errorf("that nobody checked a file is not said:\n%s", p.text())
		}
		p.picks("i", 1)
		p.asked()
		p.keys("enter")
		p.wait("the name is taken again", func() bool { return a.pluginDialog != nil && strings.HasPrefix(a.pluginDialog.spec.Title, "there is") })
		p.keys("j", "enter")
		p.noticed("the skill evil-pdf is installed and allowed")
		p.shows("  evil-pdf: nobody checked far.md")
		p.keys("tab")
		p.shows("● evil-pdf  the skill evil/pdf")
		p.shows("some/pdf · used 1\n")
	})
	if contents(filepath.Join(yours, "pdf", "scripts", "fill.sh")) != "fill \u202e it\n" || contents(filepath.Join(yours, "evil-pdf", "SKILL.md")) == "" {
		t.Error("the files are not where they belong")
	}
}

// TestSeveralSkillsAreInstalledFromAList and wait. they are read and allowed like those of a project, and with them.
func TestSeveralSkillsAreInstalledFromAList(t *testing.T) {
	r := newRegistry(t)
	a, model := registryApp(t, r, "")
	a.width = 98
	skill(t, filepath.Join(a.Directory, ".wraith", "skills", "deploy"), described("words of deploy"))
	skill(t, filepath.Join(a.Paths.Config, "skills", "skills.json"), `{"version":1,"states":{"two":"always"},"skills":{}}`)
	r.gives("/api/search", offers(0))
	r.gives("/api/packs", fields{"items": []fields{{"owner_handle": "o", "slug": "set", "name": "the set", "description": "all of it", "item_count": 4}}, "total": 1})
	r.gives("/api/packs/o/set", offers(4, offer("o/one", nil), offer("o/two", nil), offer("o/bad", nil), offer("o/held", nil)))
	held := make(chan struct{})
	defer close(held)
	for _, slug := range []string{"o/one", "o/two", "o/bad", "o/held"} {
		r.stores(slug, map[string]string{"more.md": "more"}, nil)
	}
	r.stores("o/two", nil, fields{"verdict": "warning"})
	r.gives("/api/skills/o/bad/files/more.md", "other")
	r.on("/api/skills/o/held/files/more.md", func(_ http.ResponseWriter, request *http.Request) {
		select {
		case <-held:
		case <-request.Context().Done():
		}
	})
	pressed(t, a, func(p pressing) {
		p.discovers("nothing found")
		p.keys("b")
		p.shows(" ▸ the set  4 skills   o · all of it")
		p.on(" ▸ the set")
		p.keys("i")
		p.noticed("put the cursor on a skill")
		p.keys("enter")
		p.shows("in the bundle the set")
		p.on("   one")
		p.keys(" ")
		p.selected(1)
		p.keys("V", "j", "j", "j", "i")
		p.asked()
		p.keys("enter")
		p.shows("installing 4 of 4 · held, file 2 of 2 · x stops, what is installed stays")
		p.shows("✗ bad  more.md is not what 127.0.0.1")
		p.shows("  two: 127.0.0.1")
		p.keys("i")
		p.noticed("others are still being installed")
		p.keys("x")
		p.wait("the end", func() bool {
			return a.notice == "stopped · 2 installed, 2 not · tab, then a to read and allow"
		})
		p.shows(" ◆ two ")
		p.keys("q", "q")
		p.shows("nothing found")
		p.keys("tab")
		p.shows("◆ one     waits until you allow it · the skill o/one")
		p.keys("q")
		if sent, _ := p.says("hello", model); strings.Contains(sent, "the skill o/one") {
			t.Errorf("the assistant is told of a skill nobody read: %s", sent)
		}

		p.list("◆ deploy")
		p.on("◆ deploy")
		p.keys("V", "G", "a")
		for _, name := range []string{"deploy", "one", "two"} {
			p.wait(name, func() bool { return p.title() == "skill · "+name+" · ? keys" })
			if name == "one" && !strings.Contains(p.text(), "\ninstalled from o/one\n") {
				t.Errorf("where it came from is not said:\n%s", p.text())
			}
			if said := strings.Contains(p.text(), "its name is set to always: its whole text goes into every request"); said != (name == "two") {
				t.Errorf("of %s it is said that it goes into every request: %v", name, said)
			}
			p.keys("a")
		}
		p.shows("● one     the skill o/one")
		p.keys("q")
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "the skill o/two") {
			t.Errorf("the assistant is not told of what was allowed: %s", sent)
		}
	})
	entries, _ := os.ReadDir(filepath.Join(a.Paths.Config, "skills"))
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"one", "skills.json", "two"}) {
		t.Errorf("the folder has %q", names)
	}
}
