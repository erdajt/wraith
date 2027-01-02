package ui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// registry answers as the one of SkillMD does, and keeps what it was asked.
type registry struct {
	*httptest.Server
	mu      sync.Mutex
	asked   []string
	answers map[string]func(http.ResponseWriter, *http.Request)
}

func newRegistry(t *testing.T) *registry {
	t.Helper()
	r := &registry{answers: map[string]func(http.ResponseWriter, *http.Request){}}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		r.mu.Lock()
		r.asked = append(r.asked, request.Method+" "+request.URL.RequestURI())
		answer := r.answers[request.URL.Path]
		r.mu.Unlock()
		if answer == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		answer(w, request)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *registry) on(path string, answer func(http.ResponseWriter, *http.Request)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answers[path] = answer
}

// gives has a path answer with values, one a request and the last one from then on. a number is a refusal to be asked
// again in a second.
func (r *registry) gives(path string, values ...any) {
	var mu sync.Mutex
	r.on(path, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		value := values[0]
		if len(values) > 1 {
			values = values[1:]
		}
		mu.Unlock()
		switch value := value.(type) {
		case int:
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(value)
			fmt.Fprint(w, `{"error":"temporarily_unavailable","retry_after":1}`)
		case string:
			fmt.Fprint(w, value)
		default:
			json.NewEncoder(w).Encode(value)
		}
	})
}

// requests are those whose address has these words.
func (r *registry) requests(words string) (found []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, each := range r.asked {
		if strings.Contains(each, words) {
			found = append(found, each)
		}
	}
	return found
}

type fields = map[string]any

func with(base, changes fields) fields {
	all := maps.Clone(base)
	maps.Copy(all, changes)
	return all
}

// offer is a skill as it stands in a list.
func offer(slug string, changes fields) fields {
	_, name, _ := strings.Cut(slug, "/")
	return with(fields{
		"slug": slug, "title": name, "description": "words of " + name, "type": "single", "verified": true, "avg_rating": 0, "rating_count": 0,
		"install_count": 7, "save_count": 0, "category": "Docs & Writing", "category_slug": "docs", "agents": nil, "verdict": "pass",
		"updated_at": "2026-07-06 16:31:50", "repo_stars": nil, "install_snippet": "npx get-skill add " + slug, "audits_passed": 3,
	}, changes)
}

func offers(total int, items ...fields) fields {
	return fields{"q": "", "items": append([]fields{}, items...), "packs": []fields{}, "limit": 50, "offset": 0, "total": total, "total_capped": false, "semantic": false}
}

// stores puts a skill with files into the registry. each file is stored there with its hash.
func (r *registry) stores(slug string, files map[string]string, changes fields) {
	listed := []fields{}
	for path, text := range files {
		listed = append(listed, fields{"path": path, "size_bytes": len(text), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(text))), "is_script": 0, "storage": "r2", "source_url": nil})
		r.gives("/api/skills/"+slug+"/files/"+path, text)
	}
	r.gives("/api/skills/"+slug, with(offer(slug, nil), with(fields{
		"raw_md": described("the skill " + slug), "license": "MIT", "source_repo": "https://github.com/some/skills", "commit_sha": "9d2f1ae0",
		"security_flags": []string{"network"}, "audits": []fields{{"auditor": "one", "verdict": "pass", "findings": []fields{}}}, "tags": []string{"pdf"}, "files": listed,
	}, changes)))
}

// heard is what came back from the package.
type heard struct {
	Waits   []string
	Answers []struct {
		Problem string
		Total   int
		More    int
		Notes   []string
		Items   []struct {
			Slug, Name string
			Subs       []struct{ Slug string }
		}
		Bundles []struct{ Slug string }
		Skill   struct {
			Source, Commit, License, Verdict string
			Flags, Needs                     []string
			Files                            []struct{ Name string }
		}
		Skills []outcome
	}
}

// outcome is what became of a skill that was to be installed.
type outcome struct {
	Slug, Name, State, Problem string
	Got, Files                 int
	Unchecked, Left            []string
}

func (h heard) slugs() string {
	found := []string{}
	for _, item := range h.Answers[len(h.Answers)-1].Items {
		found = append(found, item.Slug)
	}
	return strings.Join(found, " ")
}

func (h heard) problem() string { return h.Answers[len(h.Answers)-1].Problem }

func (h heard) notes() string { return strings.Join(h.Answers[len(h.Answers)-1].Notes, "\n") }

// trying is a command that calls what the page of the registry will call, and writes down what it hears.
const trying = `
local web, skillmd = require("wraith.skills.web"), require("wraith.skills.skillmd")
LIMITS
local find = require("wraith.skills.find")
local heard, job, last, looked = { waits = {}, answers = {} }, nil, nil, nil
local function keep()
	wraith.fs.write(wraith.paths.stdpath("data") .. "/heard.json", wraith.json.encode(heard), { overwrite = true })
end
wraith.commands.create("try", function(ctx)
	local wanted = wraith.json.decode(ctx.argument)
	local on = {}
	function on.waits(words) table.insert(heard.waits, words) keep() end
	function on.done(answer)
		last = answer
		local short = {}
		for key, value in pairs(answer) do short[key] = key ~= "loaded" and value or nil end
		table.insert(heard.answers, short)
		keep()
	end
	local call = wanted.call
	if call == "stop" then
		return skillmd.stop()
	elseif call == "close" then
		skillmd.search(wanted.with, on)
		return wraith.schedule(function()
			skillmd.stop()
			wraith.timer.start(50, function() on.waits("closed") end)
		end)
	elseif call == "halt" then
		return job.stop()
	elseif call == "spin" then
		return web.apart(function() while true do end end, function(_, problem) on.done({ problem = problem }) end)
	elseif call == "more" then
		return skillmd.more(last, on)
	elseif call == "look" then
		local places = find.places(ctx.session.directory)
		looked = find.look(places[2], wanted.name, (require("wraith.skills.state").known(ctx.session.directory)))
		return on.done({ problem = looked.state })
	elseif call == "allow" then
		return on.done({ problem = select(2, find.allow(looked, true)) or "" })
	elseif call ~= "install" then
		job = wanted.with and skillmd[call](wanted.with, on) or skillmd[call](on)
		return
	end

	local places = find.places(ctx.session.directory)
	local target = { place = places[wanted.project and 1 or 2], allow = wanted.allow, replace = wanted.replace, names = wanted.names }
	local function install(skills)
		job = require("wraith.skills.fetch").install(skills, target, {
			done = on.done,
			step = function(report)
				if report.waiting then on.waits(report.waiting) end
				if wanted.stop and report.skills[1].got >= wanted.stop then job.stop() end
			end,
		})
	end
	if wanted.read then
		return skillmd.skill(wanted.slugs[1], { done = function(answer) install({ answer.skill }) end })
	end
	local skills = {}
	for _, slug in ipairs(wanted.slugs) do skills[#skills + 1] = { slug = slug, name = slug:match("/(.*)") } end
	install(skills)
end)
`

// registryApp loads the package with the registry as the one it searches. limits is lua that runs before.
func registryApp(t *testing.T, r *registry, limits string) (*App, *skillModel) {
	t.Helper()
	limits = fmt.Sprintf("web.raw = %q\n", r.URL+"/github/") + limits
	t.Setenv("HOME", t.TempDir())
	return skillsBeside(t, nil, fmt.Sprintf(`{ registry = %q }`, r.URL), strings.Replace(trying, "LIMITS", limits, 1))
}

func (p pressing) heard() (h heard) {
	data, _ := os.ReadFile(filepath.Join(p.a.Paths.Data, "heard.json"))
	json.Unmarshal(data, &h)
	return h
}

func (p pressing) sends(call fields) {
	p.t.Helper()
	data, _ := json.Marshal(call)
	p.run("try " + string(data))
}

// tries calls the package and waits for its answer.
func (p pressing) tries(call fields) heard {
	p.t.Helper()
	before := len(p.heard().Answers)
	p.sends(call)
	p.wait(fmt.Sprint("the answer to ", call), func() bool { return len(p.heard().Answers) > before })
	return p.heard()
}

func (p pressing) searches(query fields) heard {
	p.t.Helper()
	return p.tries(fields{"call": "search", "with": query})
}

// TestASearchAsksForAllThatWasChosen and says of the answer what was not so: a skill that does not fit is left out, and
// an order is put right.
func TestASearchAsksForAllThatWasChosen(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	pressed(t, a, func(p pressing) {
		p.list("no skills yet")
		if asked := r.requests(""); len(asked) > 0 {
			t.Errorf("the page asked %q before anything was looked for", asked)
		}

		r.gives("/api/search", offers(120,
			offer("one/few", fields{"repo_stars": 3, "agents": "codex,cursor", "avg_rating": 4}),
			offer("two/wrong", fields{"verified": false}),
			offer("three/many", fields{"repo_stars": 900, "avg_rating": 5}),
			offer("four/claude", fields{"agents": "claude-code", "avg_rating": 5}),
			offer("../five", nil),
		))
		h := p.searches(fields{"words": "pdf & more", "category": "docs", "kind": "single", "verified": true, "reviewed": true, "offline": true, "agent": "codex", "rating": 4, "order": "stars"})
		if h.slugs() != "three/many one/few" || h.Answers[0].Total != 120 {
			t.Errorf("found %s of %d", h.slugs(), h.Answers[0].Total)
		}
		for _, words := range []string{`1 left out: 127.0.0.1`, `did not hold to "verified"`, `did not hold to "works with codex"`, "sorts only roughly"} {
			if !strings.Contains(h.notes(), words) {
				t.Errorf("%q is not in the notes:\n%s", words, h.notes())
			}
		}
		want := "GET /api/search?q=pdf%20%26%20more&category=docs&type=single&verified=true&audited=true&no_net=true&agent=codex&min_rating=4&sort=stars&limit=50"
		if asked := r.requests("/api/search"); !slices.Equal(asked, []string{want}) {
			t.Errorf("asked %q", asked)
		}

		// a filter no skill shows is judged by the total of the same search without it.
		p.searches(fields{"words": "a"})
		if h = p.searches(fields{"words": "a", "offline": true}); !strings.Contains(h.notes(), `"no network calls" seems to have had no effect`) {
			t.Errorf("the notes are %q", h.notes())
		}
		for _, order := range []string{"installs", "updated", "new", "rating"} {
			p.searches(fields{"order": order})
			if len(r.requests("sort="+order)) != 1 {
				t.Errorf("the order %s was not asked for", order)
			}
		}
		asked := len(r.requests(""))
		if p.searches(fields{"order": "new"}); len(r.requests("")) != asked {
			t.Error("the same search was asked twice within a minute")
		}
		// an answer that is on its way when the page closes is not heard.
		heard := len(p.heard().Answers)
		p.sends(fields{"call": "close", "with": fields{"order": "new"}})
		p.wait("the closed page", func() bool { return slices.Contains(p.heard().Waits, "closed") })
		if came := len(p.heard().Answers) - heard; came != 0 {
			t.Errorf("%d answers came after the page was closed", came)
		}

		many := make([]fields, 50)
		for i := range many {
			many[i] = offer(fmt.Sprintf("o/skill-%d", i), nil)
		}
		r.gives("/api/search", offers(51, many...), offers(51, offer("o/last", nil)))
		if h = p.searches(fields{"words": "b"}); h.Answers[len(h.Answers)-1].More != 50 {
			t.Errorf("the next page begins at %d", h.Answers[len(h.Answers)-1].More)
		}
		if h = p.tries(fields{"call": "more"}); !strings.HasSuffix(h.slugs(), "o/skill-49 o/last") || h.Answers[len(h.Answers)-1].More != 0 || len(r.requests("offset=50")) != 1 {
			t.Errorf("the next page has %s", h.slugs())
		}
	})
}

// TestTheOtherListsOfTheRegistry are what trends, which is filtered here, bundles and categories.
func TestTheOtherListsOfTheRegistry(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	bundle := fields{"slug": "papers", "name": "Papers", "description": "for papers", "owner_handle": "some", "owner_name": "Some", "curated": true, "item_count": 2}
	r.gives("/api/leaderboard", fields{"range": "30d", "items": []fields{offer("a/pdf", nil), offer("b/ci", fields{"category_slug": "ci-cd"}), offer("c/pdf", fields{"verified": false})}})
	r.gives("/api/categories", []fields{{"slug": "devops", "name": "DevOps & Infra", "blurb": "", "count": 9, "subs": []fields{{"slug": "ci-cd", "name": "CI/CD", "count": 4}}}})
	r.gives("/api/packs", fields{"items": []fields{bundle}, "total": 1, "limit": 50, "offset": 0})
	r.gives("/api/packs/some/papers", with(bundle, fields{"items": []fields{offer("a/pdf", nil), offer("a/docx", nil)}}))
	found := offers(1, offer("a/pdf", nil))
	found["packs"] = []fields{bundle}
	r.gives("/api/search", found)
	pressed(t, a, func(p pressing) {
		if h := p.tries(fields{"call": "categories"}); h.Answers[0].Items[0].Slug != "devops" || h.Answers[0].Items[0].Subs[0].Slug != "ci-cd" {
			t.Errorf("the categories are %+v", h.Answers[0].Items)
		}
		if h := p.searches(fields{"order": "30d", "category": "devops", "offline": true}); h.slugs() != "b/ci" || !strings.Contains(h.notes(), "1 of the 3 that trend fit") || !strings.Contains(h.notes(), "does not say which make network calls") {
			t.Errorf("of devops trend %s\n%s", h.slugs(), h.notes())
		}
		if h := p.searches(fields{"order": "30d", "words": "PDF", "verified": true}); h.slugs() != "a/pdf" || len(r.requests("leaderboard?range=30d")) != 1 {
			t.Errorf("for pdf trend %s", h.slugs())
		}
		for _, words := range []string{"", "papers"} {
			if h := p.tries(fields{"call": "bundles", "with": fields{"words": words}}); h.slugs() != "some/papers" {
				t.Errorf("the bundles for %q are %s", words, h.slugs())
			}
		}
		if h := p.tries(fields{"call": "bundle", "with": "some/papers"}); h.slugs() != "a/pdf a/docx" {
			t.Errorf("the bundle has %s", h.slugs())
		}
	})
}

// TestARegistryThatIsBusySlowOrWrong is asked once more, and what it said before stands in for what does not come.
func TestARegistryThatIsBusySlowOrWrong(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, `web.patience.list = 300`)
	pressed(t, a, func(p pressing) {
		r.gives("/api/search", 503, offers(1, offer("a/pdf", nil)))
		if h := p.searches(fields{"words": "once"}); h.slugs() != "a/pdf" || !slices.ContainsFunc(h.Waits, func(words string) bool { return strings.HasSuffix(words, "is busy · asked again in 1 s") }) {
			t.Errorf("found %s after %q", h.slugs(), h.Waits)
		}
		r.gives("/api/search", 503)
		if h := p.searches(fields{"words": "twice"}); !strings.HasSuffix(h.Answers[1].Problem, "is busy") || len(r.requests("q=twice")) != 2 {
			t.Errorf("%q after %q", h.Answers[1].Problem, r.requests("q=twice"))
		}
		r.gives("/api/search", `{"items": [`)
		if h := p.searches(fields{"words": "broken"}); !strings.HasSuffix(h.Answers[2].Problem, "answer could not be read") {
			t.Errorf("a broken answer gives %q", h.Answers[2].Problem)
		}

		// an order that fails gives way to a search without it. a question that was overtaken is never answered.
		r.on("/api/search", func(w http.ResponseWriter, request *http.Request) {
			if request.URL.Query().Has("sort") || request.URL.Query().Get("q") == "slow" {
				select {
				case <-request.Context().Done():
				case <-time.After(2 * time.Second):
				}
				return
			}
			json.NewEncoder(w).Encode(offers(2, offer("a/few", fields{"repo_stars": 1}), offer("a/many", fields{"repo_stars": 2})))
		})
		if h := p.searches(fields{"order": "stars"}); h.slugs() != "a/many a/few" || !strings.Contains(h.notes(), "most stars among these 2") || !strings.Contains(h.notes(), "could not sort") {
			t.Errorf("without the order came %s\n%s", h.slugs(), h.notes())
		}
		p.sends(fields{"call": "search", "with": fields{"words": "slow"}})
		p.wait("the slow question", func() bool { return len(r.requests("q=slow")) == 1 })
		if h := p.searches(fields{"words": "newer"}); len(h.Answers) != 5 || h.slugs() != "a/few a/many" {
			t.Errorf("after a newer question there are %d answers, the last with %s", len(h.Answers), h.slugs())
		}
		if h := p.searches(fields{"words": "slow"}); len(h.Answers) != 6 || !strings.HasSuffix(h.Answers[5].Problem, "does not answer") {
			t.Errorf("there are %d answers, the last %q", len(h.Answers), h.Answers[len(h.Answers)-1].Problem)
		}
	})
}

// TestTheBudgetOfTheRegistryIsKept though many skills are installed at once, and a file that is refused comes later.
func TestTheBudgetOfTheRegistryIsKept(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, `web.limits.detail = { { 15, 2 } }`)
	slugs := []string{}
	for i := range 20 {
		slugs = append(slugs, fmt.Sprintf("o/skill-%d", i))
		r.stores(slugs[i], map[string]string{"more.md": "more\n"}, nil)
	}
	r.gives("/api/skills/o/skill-3/files/more.md", 429, "more\n")
	pressed(t, a, func(p pressing) {
		p.sends(fields{"call": "install", "slugs": slugs})
		p.wait("the limit", func() bool {
			return slices.ContainsFunc(p.heard().Waits, func(words string) bool { return strings.Contains(words, "lets no more through for") })
		})
		if asked := len(r.requests("/api/skills/")) - len(r.requests("/files/")); asked != 15 {
			t.Errorf("%d skills were asked for at once", asked)
		}
		p.wait("the skills", func() bool { return len(p.heard().Answers) == 1 })
		for _, each := range p.heard().Answers[0].Skills {
			if each.State != "done" {
				t.Errorf("%s is %s: %s", each.Slug, each.State, each.Problem)
			}
		}
		if len(r.requests("skill-3/files")) != 2 || len(r.requests("POST")) != 0 || len(r.requests("install")) != 0 {
			t.Errorf("asked %q", r.requests(""))
		}
	})
}

// TestASkillOfTheRegistryWaitsUntilItIsAllowed unless it was read before, and its files are what the registry says.
func TestASkillOfTheRegistryWaitsUntilItIsAllowed(t *testing.T) {
	r := newRegistry(t)
	a, model := registryApp(t, r, "")
	place := filepath.Join(a.Paths.Config, "skills")
	r.stores("a/pdf", map[string]string{"scripts/fill.py": "print('fill')\n", "tool": "\x7fELF and more"}, nil)
	r.gives("/github/some/skills/9d2f1ae0/notes.md", "from elsewhere\n")
	r.stores("a/docx", nil, fields{"files": []fields{
		{"path": "notes.md", "size_bytes": 15, "sha256": nil, "is_script": 0, "storage": "github", "source_url": r.URL + "/github/some/skills/9d2f1ae0/notes.md"},
		{"path": "gone.md", "size_bytes": 15, "sha256": nil, "is_script": 0, "storage": "github", "source_url": r.URL + "/github/some/skills/9d2f1ae0/gone.md"},
	}})
	pressed(t, a, func(p pressing) {
		h := p.tries(fields{"call": "install", "slugs": []string{"a/pdf"}})
		if done := h.Answers[0].Skills[0]; done.State != "done" || !slices.Equal(done.Left, []string{"tool is a program"}) || contents(filepath.Join(place, "pdf", "scripts", "fill.py")) != "print('fill')\n" {
			t.Errorf("installed %+v", done)
		}
		p.list("waits until you allow it")
		p.keys("q")
		if sent, _ := p.says("hello", model); strings.Contains(sent, "the skill a/pdf") {
			t.Error("the assistant knows of a skill nobody allowed")
		}
		// a wraith that knows nothing of waiting takes the skill for one that is off.
		if kept := contents(filepath.Join(a.Paths.Data, "skills", "skills.json")); !strings.Contains(kept, `"off":"waits"`) {
			t.Errorf("an older wraith would use the skill: %s", kept)
		}
		// what is allowed is what was read, and not what it became since.
		more := filepath.Join(place, "pdf", "more.md")
		p.tries(fields{"call": "look", "name": "pdf"})
		skill(t, more, "later")
		if h = p.tries(fields{"call": "allow"}); h.problem() != "the skill pdf was changed since you read it" || !strings.Contains(contents(filepath.Join(place, "skills.json")), "waits") {
			t.Errorf("a changed skill was allowed: %q", h.problem())
		}
		p.tries(fields{"call": "look", "name": "pdf"})
		if h = p.tries(fields{"call": "allow"}); h.problem() != "" || strings.Contains(contents(filepath.Join(place, "skills.json")), "waits") {
			t.Errorf("the skill still waits: %q", h.problem())
		}
		if sent, _ := p.says("hello again", model); !strings.Contains(sent, "the skill a/pdf") {
			t.Error("the assistant does not know of the skill that was allowed")
		}

		h = p.tries(fields{"call": "install", "slugs": []string{"a/docx"}, "read": true, "allow": true})
		if done := h.Answers[len(h.Answers)-1].Skills[0]; !slices.Equal(done.Unchecked, []string{"notes.md"}) || !slices.Equal(done.Left, []string{"gone.md is gone"}) {
			t.Errorf("installed %+v", done)
		}
		if sent, _ := p.says("and now", model); !strings.Contains(sent, "the skill a/docx") || len(r.requests("/api/skills/a/docx")) != 1 {
			t.Errorf("what was read was not installed as it was: %q", r.requests("docx"))
		}
		var kept struct {
			Skills map[string]struct{ From, Commit string }
		}
		json.Unmarshal([]byte(contents(filepath.Join(place, "skills.json"))), &kept)
		if from := kept.Skills["docx"]; from.From != "skillmd:a/docx" || from.Commit != "9d2f1ae0" {
			t.Errorf("the source is kept as %+v", kept.Skills)
		}
	})
}

// TestASkillThatIsNotRightIsNotInstalled and nothing of it stays, not in its place nor in what is kept.
func TestASkillThatIsNotRightIsNotInstalled(t *testing.T) {
	r := newRegistry(t)
	a, _ := registryApp(t, r, "")
	place := filepath.Join(a.Paths.Config, "skills")
	r.stores("a/changed", map[string]string{"more.md": "more\n"}, nil)
	r.gives("/api/skills/a/changed/files/more.md", "other\n")
	r.stores("a/climbs", map[string]string{"../../more.md": "more\n"}, nil)
	r.stores("a/headless", nil, fields{"raw_md": "---\nname: [\n"})
	r.stores("a/elsewhere", nil, fields{"files": []fields{{"path": "more.md", "size_bytes": 5, "sha256": nil, "is_script": 0, "storage": "github", "source_url": r.URL + "@127.0.0.1/github/more.md"}}})
	many := []fields{}
	for i := range 200 {
		many = append(many, fields{"path": fmt.Sprintf("%d.md", i), "size_bytes": 1, "sha256": strings.Repeat("0", 64), "is_script": 0, "storage": "r2", "source_url": nil})
	}
	r.stores("a/many", nil, fields{"files": many})
	r.stores("a/pdf", nil, nil)
	r.stores("b/pdf", map[string]string{"1.md": "1", "2.md": "2"}, nil)
	pressed(t, a, func(p pressing) {
		h := p.tries(fields{"call": "install", "slugs": []string{"a/changed", "a/climbs", "a/headless", "a/elsewhere", "a/many", "a/pdf", "b/pdf"}})
		for index, words := range []string{"is not what", "a name that is not safe", "", "an address that is not known", "more than 200 files", "", "another of these is the skill pdf"} {
			each := h.Answers[0].Skills[index]
			if !strings.Contains(each.Problem, words) || (each.State == "done") != (each.Slug == "a/pdf") || (each.State == "taken") != (each.Slug == "b/pdf") {
				t.Errorf("%s is %s: %s", each.Slug, each.State, each.Problem)
			}
		}

		// one that takes the place of another, stopped on the way, leaves the other as it was.
		replaces := fields{"call": "install", "slugs": []string{"b/pdf"}, "replace": true, "stop": 1}
		if h = p.tries(replaces); h.Answers[1].Skills[0].State != "stopped" {
			t.Errorf("the stopped one is %+v", h.Answers[1].Skills[0])
		}
		// so does one of which nothing can be kept.
		decisions := filepath.Join(a.Paths.Data, "skills", "skills.json")
		before := contents(decisions)
		skill(t, decisions, "{")
		delete(replaces, "stop")
		if h = p.tries(replaces); h.Answers[2].Skills[0].State != "failed" {
			t.Errorf("without a word kept the new one is %+v", h.Answers[2].Skills[0])
		}
		skill(t, decisions, before)
		if entries, _ := filepath.Glob(filepath.Join(place, "*")); len(entries) != 2 || contents(filepath.Join(place, "pdf", "SKILL.md")) != described("the skill a/pdf") || !strings.Contains(contents(filepath.Join(place, "skills.json")), "skillmd:a/pdf") {
			t.Errorf("there are %q, and the sources\n%s", entries, contents(filepath.Join(place, "skills.json")))
		}
		// what an installation that was stopped left days ago goes with the next one.
		stale := filepath.Join(place, ".new-pdf-0000abcd")
		skill(t, filepath.Join(stale, "SKILL.md"), "half")
		if err := os.Chtimes(stale, time.Time{}, time.Now().Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if h = p.tries(replaces); h.Answers[3].Skills[0].State != "done" || contents(filepath.Join(place, "pdf", "2.md")) != "2" {
			t.Errorf("the one that takes its place is %+v", h.Answers[3].Skills[0])
		}

		// a wraith that stopped between the two moves left the skill aside.
		if err := os.Rename(filepath.Join(place, "pdf"), filepath.Join(place, ".old-pdf-0000abcd")); err != nil {
			t.Fatal(err)
		}
		p.list("pdf")
		if entries, _ := filepath.Glob(filepath.Join(place, ".*")); len(entries) != 0 || contents(filepath.Join(place, "pdf", "2.md")) != "2" {
			t.Errorf("beside the skills are %q", entries)
		}
	})
}

// TestASkillForAProjectIsAllowedByItsFiles and not through a link that leads out of the project.
func TestASkillForAProjectIsAllowedByItsFiles(t *testing.T) {
	r := newRegistry(t)
	a, model := registryApp(t, r, "")
	r.stores("a/pdf", map[string]string{"more.md": "more\n"}, nil)
	pressed(t, a, func(p pressing) {
		h := p.tries(fields{"call": "install", "slugs": []string{"a/pdf"}, "project": true, "allow": true})
		if h.Answers[0].Skills[0].State != "done" {
			t.Fatalf("installed %+v", h.Answers[0].Skills[0])
		}
		if sent, _ := p.says("hello", model); !strings.Contains(sent, "the skill a/pdf") {
			t.Error("the assistant does not know of it")
		}
		skill(t, filepath.Join(a.Directory, ".wraith", "skills", "pdf", "more.md"), "changed")
		if sent, _ := p.says("hello again", model); strings.Contains(sent, "the skill a/pdf") {
			t.Error("the assistant knows of it though a file changed")
		}

		outside := t.TempDir()
		if err := os.Rename(filepath.Join(a.Directory, ".wraith", "skills"), filepath.Join(outside, "skills")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "skills"), filepath.Join(a.Directory, ".wraith", "skills")); err != nil {
			t.Fatal(err)
		}
		h = p.tries(fields{"call": "install", "slugs": []string{"a/pdf"}, "project": true, "replace": true})
		if each := h.Answers[1].Skills[0]; each.State != "failed" || !strings.Contains(each.Problem, "leads out of the project") {
			t.Errorf("through the link it is %+v", each)
		}
	})
}
