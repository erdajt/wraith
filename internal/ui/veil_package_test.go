package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
)

func veilRoot(t *testing.T) plugin.PackageRoot {
	return shippedRoot(t, "veil", "WRAITH_VEIL_SOURCE", "veil")
}

// veilApp loads the package of private variables before a model that answers "noted", and returns what it is sent.
func veilApp(t *testing.T, options string) (*App, <-chan string) {
	t.Helper()
	a := fixture(t)
	return a, veiled(t, a, options)
}

func veiled(t *testing.T, a *App, options string) <-chan string {
	t.Helper()
	loadPlugins(t, a, `wraith.plugins.load("veil", `+options+`, { name = "veil" })`, veilRoot(t))
	a.Client = a.providerClient(a.Config)
	a.width, a.height = 120, 40
	quiet(a)
	return modelCalls(a, func(string) string { return "noted" })
}

// stored is the variables of a conversation as the store of earlier builds, which exports still use, reads them.
func stored(a *App, conversation string) variables.Store {
	return variables.Store{Root: filepath.Join(a.Paths.Config, "variables"), Conversation: conversation}
}

// types sends a prompt and waits for what wraith says to it.
func (p pressing) types(text, notice string) {
	p.t.Helper()
	p.loop(prompt(p.a, text))
	p.wait(notice, func() bool { return strings.Contains(p.a.notice, notice) })
}

// TestAnAssignmentIsKeptAndNeverSent as a prompt, nor any value it had before, and it is listed with what is said of
// it. the assistant is told when nothing is.
func TestAnAssignmentIsKeptAndNeverSent(t *testing.T) {
	a, seen := veilApp(t, "{}")
	pressed(t, a, func(p pressing) {
		p.types("TARGET=private.example // the lab", "saved private variable TARGET")
		p.run("env")
		p.wait("the page", func() bool { return strings.HasPrefix(readerText(a), "TARGET  private.example\n") })
		if p.title() != "private variables · directory" {
			t.Errorf("the page is called %q", p.title())
		}
		p.keys("enter")
		p.wait("what is said of it", func() bool { return strings.Contains(readerText(a), "\n  the lab\n") })
		p.keys("q")
		p.types("  TARGET = 'other example' ", "saved private variable TARGET")
		for _, blank := range []string{"\u00a0", " \u00a0", " \v", " \u200b"} {
			answer := "saved private variable TARGET"
			if strings.ContainsAny(blank, "\v\u200b") {
				answer = "use /env set NAME=value with one valid assignment"
			}
			p.loop(func() tea.Cmd { a.notice = ""; return nil })
			p.types("TARGET"+blank+"= 'other example'", answer)
			p.loop(func() tea.Cmd { a.Prompt.Set(""); return nil })
		}
		p.types("PLAIN=third example", "saved private variable PLAIN")
		p.loop(prompt(a, "look at private.example and other example"))
		p.wait("the answer", func() bool { return len(seen) == 1 && turnOver(a)() })
		p.run("env unset TARGET")
		p.wait("removed", func() bool { return a.notice == "removed private variable TARGET" })
		p.run("env unset PLAIN")
		p.wait("removed too", func() bool { return a.notice == "removed private variable PLAIN" })
		p.loop(prompt(a, "again other example"))
		p.wait("the second answer", func() bool { return len(seen) == 2 && turnOver(a)() })
	})

	first, second := <-seen, <-seen
	if strings.Contains(first+second, "private.example") || strings.Contains(first+second, "other example") || strings.Contains(first+second, "TARGET =") {
		t.Fatalf("a value was sent: %s %s", first, second)
	}
	if !strings.Contains(first, "look at wraith::TARGET and wraith::TARGET") || !strings.Contains(first, `{"description":"the lab","name":"TARGET"}`) || strings.Contains(second, "Private local variables") {
		t.Fatalf("told: %s\n%s", first, second)
	}
	if !strings.Contains(first, `{"description":"the user gave no description","name":"PLAIN"}`) {
		t.Fatalf("told nothing of a missing description: %s", first)
	}
	for _, input := range a.inputHistory {
		if strings.Contains(input, "TARGET") {
			t.Fatalf("the history of inputs holds %q", input)
		}
	}
}

// TestTheVariablesStayOutOfARepository and a .gitignore of the user's own stays as it is.
func TestTheVariablesStayOutOfARepository(t *testing.T) {
	for _, own := range []string{"", "mine\n"} {
		a := fixture(t)
		path := filepath.Join(a.Paths.Config, "variables", ".gitignore")
		if own != "" {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(own), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		veiled(t, a, "{}")
		pressed(t, a, func(p pressing) { p.types("TARGET=private.example", "saved private variable TARGET") })
		if text, err := os.ReadFile(path); err != nil || string(text) != cmp.Or(own, "*\n") {
			t.Fatalf("the file of git is %q: %v", text, err)
		}
	}
}

// TestAnAssignmentDuringAReplyIsKept at once and holds for the next request.
func TestAnAssignmentDuringAReplyIsKept(t *testing.T) {
	a, _ := veilApp(t, "{}")
	release := make(chan struct{})
	seen := modelCalls(a, func(all string) string {
		if !strings.Contains(all, "and then?") {
			<-release
		}
		return "it is on private.example"
	})
	pressed(t, a, func(p pressing) {
		p.loop(prompt(a, "where is it?"))
		p.wait("the request", func() bool { return len(seen) == 1 && a.busy })
		p.types("TARGET=private.example", "saved private variable TARGET")
		if !a.busy || len(seen) != 1 {
			t.Error("the reply was ended")
		}
		close(release)
		p.wait("the reply", turnOver(a))
		p.loop(prompt(a, "and then?"))
		p.wait("the next reply", func() bool { return len(seen) == 2 && turnOver(a)() })
	})
	<-seen
	if next := <-seen; !strings.Contains(next, "it is on wraith::TARGET") || strings.Contains(next, "private.example") {
		t.Fatalf("sent %s", next)
	}
}

// TestAnAssignmentThatIsNoneGoesNowhere and comes back into the prompt, without its value in what is said.
func TestAnAssignmentThatIsNoneGoesNowhere(t *testing.T) {
	a, seen := veilApp(t, "{}")
	pressed(t, a, func(p pressing) {
		p.types("bad-name=private.example", "one valid assignment")
		p.wait("the draft is back", func() bool { return a.Prompt.String() == "bad-name=private.example" })
	})
	if len(seen) != 0 || len(a.Session.Messages) != 0 || strings.Contains(a.notice, "private.example") {
		t.Fatalf("sent %d, %d messages, %q", len(seen), len(a.Session.Messages), a.notice)
	}
}

// TestTheScopesOfPrivateVariables hold in their order, follow the conversation, and ask before they reach everyone.
func TestTheScopesOfPrivateVariables(t *testing.T) {
	a, _ := veilApp(t, "{}")
	own := a.Session.ID
	value := func(want string) func() bool {
		return func() bool { got, _ := a.Variables.Expand("wraith::TARGET"); return got == want }
	}
	pressed(t, a, func(p pressing) {
		p.run("env global set TARGET=global.example")
		p.wait("the question", func() bool { return a.pluginDialog != nil })
		if _, err := os.Stat(filepath.Join(a.Paths.Config, "variables", "global.env")); !os.IsNotExist(err) {
			t.Error("a global variable was set unasked")
		}
		p.keys("j", "enter")
		p.wait("global", value("global.example"))
		p.types("TARGET=directory.example", "saved")
		p.wait("directory", value("directory.example"))
		p.run("env conversation set TARGET=conversation.example")
		p.wait("conversation", value("conversation.example"))
		p.run("env unset TARGET")
		p.wait("another remains", func() bool { return strings.HasSuffix(a.notice, "another scoped binding remains active") })
		p.wait("still the conversation's", value("conversation.example"))

		p.loop(prompt(a, "remember this"))
		p.wait("an answer", func() bool { return len(a.Session.Messages) == 2 && turnOver(a)() })
		p.run("clear")
		p.wait("the next conversation", func() bool { return a.Session.ID != own && value("global.example")() })
		if got := a.Variables.Redact("conversation.example"); got != "wraith::TARGET" {
			t.Errorf("the next conversation shows %q", got)
		}
		p.run("resume " + own)
		p.wait("back", value("conversation.example"))
	})
}

// TestBothStoresReadTheSameFiles whoever wrote them, with what each value replaced.
func TestBothStoresReadTheSameFiles(t *testing.T) {
	a := fixture(t)
	a.Directory = t.TempDir()
	a.Session.Directory = a.Directory
	store := stored(a, a.Session.ID)
	revision := ""
	for _, text := range []string{"HOST=first.example\n", "# the lab\nHOST=second.example\n"} {
		state, err := store.Load(a.Directory, variables.Directory)
		if err != nil {
			t.Fatal(err)
		}
		revision = state.Revision
		if _, err := store.Save(a.Directory, variables.Directory, revision, text); err != nil {
			t.Fatal(err)
		}
	}
	veiled(t, a, "{}")
	pressed(t, a, func(p pressing) {
		p.wait("the values", func() bool { got, _ := a.Variables.Expand("wraith::HOST"); return got == "second.example" })
		if got := a.Variables.Redact("first.example second.example"); got != "wraith::HOST wraith::HOST" {
			t.Errorf("shown: %q", got)
		}
		p.types("HOST=third.example", "saved")
		p.run("env conversation set PORT=8443 # the api")
		p.wait("saved", func() bool { return a.notice == "saved private variable PORT" })
	})

	state, err := store.Load(a.Directory, variables.Directory)
	if err != nil {
		t.Fatal(err)
	}
	if state.Text != "# the lab\nHOST=\"third.example\"\n" || state.Snapshot.Redact("first.example second.example third.example 8443") != "wraith::HOST wraith::HOST wraith::HOST wraith::PORT" {
		t.Fatalf("read back %q: %q", state.Text, state.Snapshot.Redact("first.example second.example third.example 8443"))
	}
	for path, mode := range map[string]os.FileMode{"": 0700, "conversations": 0700, "state.json": 0600, "conversations/" + a.Session.ID + ".env": 0600} {
		if info, err := os.Stat(filepath.Join(store.Root, path)); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", path, info, err)
		}
	}
}

// TestAStoreThatCannotBeReadSendsNothing keeps the draft, says why, and goes on once it can be read again.
func TestAStoreThatCannotBeReadSendsNothing(t *testing.T) {
	for problem, breaks := range map[string]func(root string) error{
		"journal is missing": func(root string) error { return os.Remove(filepath.Join(root, "state.json")) },
		"journal is corrupt": func(root string) error {
			return os.WriteFile(filepath.Join(root, "state.json"), []byte(`{"accepted":`), 0600)
		},
		"journal of private variables exceeds 8192 kib": func(root string) error {
			return os.WriteFile(filepath.Join(root, "state.json"), []byte(strings.Repeat(" ", 8<<20+1)), 0600)
		},
		"invalid or duplicate assignment": func(root string) error {
			return os.WriteFile(filepath.Join(root, "global.env"), []byte("secret.example\n"), 0600)
		},
	} {
		t.Run(problem, func(t *testing.T) {
			a := fixture(t)
			store := stored(a, a.Session.ID)
			if _, err := store.Load(a.Directory, variables.Directory); err != nil {
				t.Fatal(err)
			}
			journal, err := os.ReadFile(filepath.Join(store.Root, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := breaks(store.Root); err != nil {
				t.Fatal(err)
			}
			seen := veiled(t, a, "{}")
			pressed(t, a, func(p pressing) {
				p.loop(prompt(a, "look around"))
				p.wait("it says why", func() bool { return strings.Contains(a.notice, problem) })
				if said := p.notice(); len(seen) != 0 || strings.Contains(said, "secret.example") {
					t.Errorf("sent %d, said %q", len(seen), said)
				}
				p.wait("nobody reads", func() bool { return a.provided.asking == nil })
				_ = os.Remove(filepath.Join(store.Root, "global.env"))
				if err := os.WriteFile(filepath.Join(store.Root, "state.json"), journal, 0600); err != nil {
					t.Error(err)
				}
				p.run("retry")
				p.wait("it is sent", func() bool { return len(seen) == 1 && turnOver(a)() })
			})
		})
	}
}

// TestTheVariablesAreEditedAsAText in the user's editor. one that cannot be saved is opened again as it was left.
func TestTheVariablesAreEditedAsAText(t *testing.T) {
	a, seen := veilApp(t, `{ scope_key = "s", remove_key = "x" }`)
	opened := filepath.Join(t.TempDir(), "opened")
	edits := func(text string) {
		a.Config.Editor = []string{"sh", "-c", `cp "$2" "$0" && printf '%s' "$1" > "$2"`, opened, text}
	}
	found := func() string { data, _ := os.ReadFile(opened); return string(data) }
	pressed(t, a, func(p pressing) {
		p.run("env")
		p.wait("the empty page", func() bool { return strings.HasPrefix(readerText(a), "no variables here") })
		p.loop(func() tea.Cmd { edits("HOST=lab.example\nHOST=twice\n"); return nil })
		p.keys("n")
		p.wait("refused", func() bool { return strings.HasPrefix(a.notice, "not saved: ") })
		if entries, err := variables.Parse(found()); err != nil || len(entries) != 0 || !strings.Contains(found(), "NAME=value") {
			t.Errorf("an empty scope opens with %q", found())
		}
		p.loop(func() tea.Cmd { edits("HOST=lab.example\nPORT=8443\n"); return nil })
		p.keys("e")
		p.wait("saved", func() bool { return a.notice == "saved the private variables · directory" })
		if found() != "HOST=lab.example\nHOST=twice\n" {
			t.Errorf("the refused text is %q", found())
		}
		p.wait("the page shows them", func() bool { return strings.HasPrefix(readerText(a), "HOST  lab.example\nPORT  8443\n") })
		file := stored(a, a.Session.ID).Path(a.Directory, variables.Directory)
		p.loop(func() tea.Cmd {
			a.Config.Editor = []string{"sh", "-c", `printf 'HOST=meanwhile.example\nPORT=8443\n' > "$0" && echo HOST=lost > "$1"`, file}
			return nil
		})
		p.keys("e")
		p.wait("not over what was written meanwhile", func() bool { return strings.HasPrefix(a.notice, "not saved: the variables were changed meanwhile") })
		p.loop(func() tea.Cmd { edits("HOST=lab.example\nPORT=8443\n"); return nil })
		p.keys("e")
		p.wait("saved again", func() bool { return a.notice == "saved the private variables · directory" })
		p.loop(prompt(a, "it was meanwhile.example"))
		p.wait("the answer", func() bool { return len(seen) == 1 && turnOver(a)() })
		if sent := <-seen; !strings.Contains(sent, "it was wraith::HOST") {
			t.Errorf("a value only the replaced file held was sent: %s", sent)
		}
		p.run("env")
		p.wait("the page again", func() bool { return strings.HasPrefix(readerText(a), "HOST  lab.example\nPORT  8443\n") })
		p.keys("j", "x")
		p.wait("one is removed", func() bool { return strings.HasPrefix(readerText(a), "HOST  lab.example\n\n") })
		p.keys("s")
		p.wait("the scopes", func() bool { return a.pluginDialog != nil })
		p.keys("enter")
		p.wait("the conversation's", func() bool { return p.title() == "private variables · conversation" })
		p.keys("esc")
		p.wait("closed", func() bool { return a.inputReader() == nil })
	})
}

// TestBothReadersAgreeOnAFileOfVariables and on which are refused, without its text in the reason.
func TestBothReadersAgreeOnAFileOfVariables(t *testing.T) {
	texts := []string{
		"", "# target domain\nTARGET=example.test", "TARGET=host /* first\nsecond */\nNEXT=other", "TARGET=mail.example.test // mail host",
		"URL=https://example.test/a#fragment", "/* first\nsecond */\nTARGET=host /* inline */", "TEXT=\"a # b // c /* d */\"", "// detached\n\nTARGET=host",
		"TEXT='$(touch /tmp/never) $HOME'", `TEXT="a\\b\"c"`, "TARGET=caf\u00e9\u00a0", "A=1\r\nB=2\r\n", "  A \t= 'x y' \nB=2#3",
		"TARGET=private\nTARGET=private", "bad-name=private", "TARGET=\"private", "TARGET=\"private\" garbage", "TARGET=", "/* private", "TARGET=\"private\\n\"",
		"TARGET=wraith::OTHER", "TARGET=private\x1b", "TARGET=host /* outer /* nested */ */", "TARGET=host /* note */ garbage", "TARGET=host /* note\n*/ NEXT=other",
		"# note\rbroken\nTARGET=host", "TARGET=host /* note\n\x7f */", strings.Repeat("#", variables.FileLimit+1), "A=" + strings.Repeat("x", 16<<10), "A=" + strings.Repeat("x", 16<<10+1),
		strings.Repeat("#", 5000) + "\nA=1", "# detached\n\n// description\nTARGET=old.test /* inline\ncontinued */\nNEXT=value # next\n",
	}
	many := &strings.Builder{}
	for i := range 129 {
		fmt.Fprintf(many, "A%d=%d\n", i, i)
	}
	texts = append(texts, many.String())

	folder := t.TempDir()
	data, err := json.Marshal(texts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "texts"), data, 0600); err != nil {
		t.Fatal(err)
	}
	pluginFixture(t, fmt.Sprintf(`
local parse, fs, folder = require("veil.parse"), wraith.fs, %q
local read = {}
for index, text in ipairs(wraith.json.decode(fs.read(folder .. "/texts").data, { max_bytes = 8388608 })) do
  local entries, problem = parse.read(text)
  read[index] = { entries = wraith.json.array(entries or {}), problem = problem or "" }
end
local text = "# detached\n\n// description\nTARGET=old.test /* inline\ncontinued */\nNEXT=value # next\n"
local changed = parse.write(text, "TARGET", 'a "new" \\ one')
local removed = parse.write(changed, "TARGET", nil)
fs.write(folder .. "/read", wraith.json.encode({ read = read, changed = changed, removed = removed, refused = parse.write(text, "A\nB", "1") == nil }))
`, folder), veilRoot(t))

	var said struct {
		Read []struct {
			Entries []variables.Entry
			Problem string
		}
		Changed, Removed string
		Refused          bool
	}
	if data, err = os.ReadFile(filepath.Join(folder, "read")); err == nil {
		err = json.Unmarshal(data, &said)
	}
	if err != nil || len(said.Read) != len(texts) {
		t.Fatalf("%d of %d read: %v", len(said.Read), len(texts), err)
	}
	for i, text := range texts {
		want, err := variables.Parse(text)
		got := said.Read[i]
		if (err != nil) != (got.Problem != "") || err == nil && !slices.Equal(got.Entries, want) || strings.Contains(got.Problem, "private") {
			t.Errorf("%q: %+v, wraith reads %+v %v", text[:min(len(text), 60)], got, want, err)
		}
	}
	entries, err := variables.Parse(said.Changed)
	if err != nil || entries[0].Value != `a "new" \ one` || entries[0].Description != "description\ninline\ncontinued" || !said.Refused {
		t.Errorf("changed to %q: %+v %v", said.Changed, entries, err)
	}
	if entries, err = variables.Parse(said.Removed); err != nil || len(entries) != 1 || entries[0].Description != "next" || !strings.HasPrefix(said.Removed, "# detached\n\n") {
		t.Errorf("removed: %q %+v %v", said.Removed, entries, err)
	}
}

// TestAnAgentHasTheVariablesOfItsConversation and what cannot be read ends it with its words kept.
func TestAnAgentHasTheVariablesOfItsConversation(t *testing.T) {
	a, seen := veilApp(t, "{}")
	pressed(t, a, func(p pressing) {
		p.run("env conversation set TARGET=private.example")
		p.wait("saved", func() bool { return a.notice == "saved private variable TARGET" })
		var agent *conversation
		starts := func(words string) {
			p.loop(func() (first tea.Cmd) {
				agent, first, _ = a.startConversation(conversationSpec{Prompt: words, run: handed()})
				return first
			})
		}
		starts("scan private.example")
		p.wait("the agent is done", func() bool { return agent.ended && len(seen) == 1 })
		if got, _ := agent.Variables.Expand("wraith::TARGET"); got != "private.example" {
			t.Errorf("filled in as %q", got)
		}

		if err := os.WriteFile(filepath.Join(a.Paths.Config, "variables", "global.env"), []byte("nonsense\n"), 0600); err != nil {
			t.Error(err)
		}
		starts("scan again")
		p.wait("the next one fails", func() bool { return agent.ended })
		if agent.Session.Draft != "scan again" || len(seen) != 1 {
			t.Errorf("draft %q, sent %d", agent.Session.Draft, len(seen))
		}
	})
	if sent := <-seen; !strings.Contains(sent, "scan wraith::TARGET") || strings.Contains(sent, "private.example") {
		t.Errorf("sent: %s", sent)
	}
}

// TestAGlobalAssignmentIsAskedAboutFirst and goes back into the prompt when the user does not want it.
func TestAGlobalAssignmentIsAskedAboutFirst(t *testing.T) {
	a, _ := veilApp(t, `{ scope = "global", new_key = "g" }`)
	pressed(t, a, func(p pressing) {
		p.wait("two actions on one key", func() bool {
			return a.notice == "packages.veil.scope_key is g, the key of new_key: veil uses none"
		})
		p.loop(prompt(a, "TARGET=private.example"))
		p.wait("the question", func() bool { return a.pluginDialog != nil })
		p.keys("enter")
		p.wait("the draft is back", func() bool {
			return a.Prompt.String() == "TARGET=private.example" && a.notice == "the variable was not saved"
		})
		if _, err := os.Stat(filepath.Join(a.Paths.Config, "variables", "global.env")); !os.IsNotExist(err) {
			t.Error("it was saved all the same")
		}
	})
}
