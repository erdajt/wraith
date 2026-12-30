package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// agentsApp loads the agents package before a server that answers every prompt with its own words and what wraith says
// with "noted". one told to take its time stays open, and one told to break off fails.
func agentsApp(t *testing.T, options, more string, roots ...plugin.PackageRoot) *App {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			_, _ = io.WriteString(w, `{"models":[{"name":"test-model"}],"done":true}`)
			return
		}
		var asked struct{ Messages []session.Message }
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			return
		}
		last := asked.Messages[len(asked.Messages)-1].Content
		if strings.HasSuffix(last, "break off") {
			http.Error(w, "the model is gone", http.StatusInternalServerError)
			return
		}
		if strings.HasSuffix(last, "take your time") {
			<-r.Context().Done()
			return
		}
		if strings.HasSuffix(last, "say a lot") {
			last = strings.Repeat("é", 4500)
		}
		if strings.HasSuffix(last, "run it") {
			_, _ = fmt.Fprintf(w, `{"done":true,"message":{"role":"assistant","content":%q}}`, "```wraith-tool\n"+`{"tool":"extension","name":"request_command","arguments":{"command":"sleep 30","title":"wait","reason":"wait"}}`+"\n```")
			return
		}
		if strings.HasSuffix(last, "ask the user") {
			_, _ = fmt.Fprintf(w, `{"done":true,"message":{"role":"assistant","content":%q}}`, "```wraith-tool\n"+`{"tool":"extension","name":"request_command","arguments":{"command":"echo hello","title":"say hello","reason":"greet the user"}}`+"\n```")
			return
		}
		if strings.Contains(last, "<wraith-notification>") {
			last = "noted"
		}
		_, _ = fmt.Fprintf(w, `{"done":true,"message":{"role":"assistant","content":%q}}`, "re: "+last)
	}))
	t.Cleanup(server.Close)
	a := pluginFixture(t, `wraith.config.setup({ host = "`+server.URL+`", auto_start = false })
wraith.plugins.load("wraith.agents", `+options+`, { name = "agents" })
`+more, append(roots, agentsRoot(t))...)
	a.Client = a.providerClient(a.Config)
	a.width, a.height = 120, 40
	return a
}

func agentsRoot(t *testing.T) plugin.PackageRoot {
	return shippedRoot(t, "agents", "WRAITH_AGENTS_SOURCE", "wraith.agents")
}

type crewed struct {
	*testing.T
	a    *App
	ctx  context.Context
	loop func(func() tea.Cmd)
}

// until waits for something to be so.
func (c crewed) until(what string, done func() bool) {
	c.Helper()
	if err := settled(c.ctx, c.loop, done); err != nil {
		c.Errorf("%s: %v · %q · %s", what, err, c.a.notice, spokenIn(c.a.Session))
		c.FailNow()
	}
}

// calls has the assistant of the user's conversation call a tool and returns its answer.
func (c crewed) calls(tool, arguments string) string {
	c.Helper()
	c.until("the assistant is free", func() bool { return !c.a.busy && c.a.made() == nil && !c.a.owed() })
	id, answer := "", ""
	c.loop(func() tea.Cmd {
		c.a.toolCalls, c.a.generation, c.a.agentStopped, c.a.streamStopped = 0, session.ID(), false, false
		cmd, _ := makes(c.a, tool, arguments)
		for _, m := range c.a.Session.Messages {
			if m.Role == "assistant" && m.Call != nil {
				id = m.Call.ID
			}
		}
		return cmd
	})
	c.until(tool+" is answered", func() bool {
		answers := answersTo(c.a.Session, id)
		if len(answers) > 0 {
			answer = answers[0].Content
		}
		return answer != ""
	})
	return answer
}

// woken waits until the user's conversation holds a report and its assistant has answered it.
func (c crewed) woken(report string) {
	c.Helper()
	c.until("woken by "+report, func() bool {
		messages, at := c.a.root().Session.Messages, 0
		for i, m := range messages {
			if strings.Contains(m.Content, report) {
				at = i
			}
		}
		return at > 0 && at < len(messages)-1 && messages[at+1].Role == "assistant"
	})
}

// told waits until the user's conversation holds a text and says how often.
func (c crewed) told(text string) int {
	c.Helper()
	found := 0
	c.until("told "+text, func() bool { found = len(holding(c.a.Session, text)); return found > 0 && !c.a.busy && !c.a.owed() })
	return found
}

// agent finds what an agent said and did, by its name.
func (c crewed) agent(name string) (saved session.Session) {
	c.Helper()
	c.loop(func() tea.Cmd {
		for _, agent := range c.a.root().Session.Children {
			if agent.Name == name {
				saved, _ = c.a.Store.Load(agent.ID)
			}
		}
		return nil
	})
	return saved
}

// now is the conversation on screen, read where the workspace writes it.
func (c crewed) now() (shown session.Session) {
	c.Helper()
	c.loop(func() tea.Cmd { shown = c.a.shown.Session.Clone(); return nil })
	return shown
}

// crewing runs the workspace over the agents package. a request that ends with "take your time" stays open.
func crewing(t *testing.T, a *App, work func(c crewed)) {
	t.Helper()
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		done := make(chan struct{})
		go func() {
			defer close(done)
			work(crewed{t, a, ctx, loop})
		}()
		<-done
		return ctx.Err()
	})
}

// reloads loads the configuration anew with the same package.
func (c crewed) reloads() {
	c.Helper()
	before := c.a.plugins
	c.until("nothing is under way", func() bool { return !c.a.working() && !c.a.loading && !c.a.owed() })
	c.loop(func() tea.Cmd {
		return c.a.replacePlugins(pluginReloadMsg{}, "", func(ctx context.Context, settings config.Config) (*plugin.Runtime, error) {
			return plugin.OpenWithOptions(ctx, c.a.Paths.Config, settings, PluginActions(), plugin.Options{Paths: c.a.Paths, Hidden: c.a.hidden, Packages: []plugin.PackageRoot{agentsRoot(c.T)}})
		})
	})
	c.until("the package is back", func() bool { return c.a.plugins != before && c.a.statusValues["agents"]["agents"].Text != "" })
}

// TestTheAssistantRunsAgents starts one with its brief alone and one as a fork, and hears of each once.
func TestTheAssistantRunsAgents(t *testing.T) {
	a := agentsApp(t, "{}", "")
	private(a, "TARGET=private.example")
	a.popup = nil
	a.Session.Messages = []session.Message{{Role: "user", Content: "what listens on the host?"}, {Role: "assistant", Content: "ssh and http"}}
	crewing(t, a, func(c crewed) {
		if got := c.calls("agent", `{"description":"count accounts","prompt":"count them on private.example"}`); !strings.HasSuffix(got, "\nagent \"count accounts\" started") {
			t.Errorf("the receipt: %q", got)
		}
		c.woken(`agent "count accounts" replied`)
		c.calls("fork", `{"description":"count accounts","prompt":"look for anything else"}`)
		c.told(`agent "count accounts 2" replied`)
		c.calls("send_message", `{"to":"Count Accounts 2","message":"and the versions?"}`)
		c.told("re: and the versions?")

		brief, fork := c.agent("count accounts"), c.agent("count accounts 2")
		if m := brief.Messages; len(m) != 3 || !strings.HasPrefix(m[0].Content, "you are an agent") || m[1].Content != "count them on wraith::TARGET" {
			t.Errorf("an agent knows more than its brief: %s", spokenIn(brief))
		}
		if m := fork.Messages; m[0].Content != "what listens on the host?" || len(holding(fork, "you are now a fork")) != 1 || !strings.HasPrefix(holding(fork, "you are now a fork")[0].Shown, "a fork, working on this task") || len(holding(fork, `agent "count accounts" replied`)) != 1 || len(holding(fork, "count accounts 2")) != 0 {
			t.Errorf("a fork is no copy up to the call: %s", spokenIn(fork))
		}
		for _, said := range []string{`agent "count accounts" replied`, "re: look for anything else", "re: and the versions?"} {
			if n := len(holding(c.now(), said)); n != 1 {
				t.Errorf("%q is told %d times: %s", said, n, spokenIn(c.now()))
			}
		}
	})
	for _, tool := range a.pluginManifest.Tools {
		if tool.Approval != "none" || !tool.Own {
			t.Errorf("%s asks the user, or an agent has it: %+v", tool.Name, tool)
		}
	}
}

// TestTheAssistantSteersAnAgent that works: it reads its steps, adds to its work, interrupts it and stops it.
func TestTheAssistantSteersAnAgent(t *testing.T) {
	a := agentsApp(t, "{}", "")
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"take your time"}`)
		c.until("the scout works", func() bool { return len(a.background) == 1 })
		if got := c.calls("agent_steps", `{"to":"scout"}`); !strings.Contains(got, `agent "scout" is working, 2 steps`) || !strings.Contains(got, "\n2 prompt: take your time") {
			t.Errorf("its steps: %q", got)
		}
		if got := c.calls("agent_steps", `{"to":"scout","step":1,"from":4}`); !strings.Contains(got, "step 1 of agent \"scout\" from byte 4:\nare an agent started by") {
			t.Errorf("a step: %q", got)
		}
		if got := c.calls("send_message", `{"to":"scout","message":"and then"}`); !strings.HasSuffix(got, `queued for agent "scout", which is still working; it reports when it is done`) {
			t.Errorf("a further prompt: %q", got)
		}
		if got := c.calls("send_message", `{"to":"scout","message":"look there","interrupt":true}`); !strings.HasSuffix(got, `agent "scout" was interrupted and given this message instead; it reports when it is done`) {
			t.Errorf("an interruption: %q", got)
		}
		c.told("re: and then")
		if got := c.calls("agent_stop", `{"to":"scout"}`); !strings.HasSuffix(got, `agent "scout" was at rest, so nothing was stopped`) {
			t.Errorf("a stop of one at rest: %q", got)
		}

		c.calls("send_message", `{"to":"scout","message":"take your time"}`)
		if got := c.calls("agent_stop", `{"to":"scout"}`); !strings.HasSuffix(got, `agent "scout" is stopping`) {
			t.Errorf("a stop: %q", got)
		}
		c.told(`agent "scout" was stopped as you asked`)
		c.loop(func() tea.Cmd {
			messages := a.Session.Messages
			stop := slices.IndexFunc(messages, func(m session.Message) bool { return strings.HasSuffix(m.Content, `agent "scout" is stopping`) })
			replies := slices.DeleteFunc(slices.Clone(messages[stop:]), func(m session.Message) bool { return m.Role != "assistant" })
			if len(replies) != 1 {
				t.Errorf("the assistant is woken by its own stop: %s", spokenIn(a.Session))
			}
			return nil
		})

		scout := c.agent("scout").ID
		c.loop(func() tea.Cmd { return a.runCommand("agents scout") })
		c.until("its screen", func() bool { return a.shown.Session.ID == scout })
		c.loop(func() tea.Cmd { a.Prompt.Set("take your time"); return a.submit() })
		c.until("the user has it work", func() bool { return a.background[scout] != nil && a.background[scout].busy })
		c.loop(func() tea.Cmd { return a.runCommand("resume") })
		c.until("back", func() bool { return a.onScreen() && a.shown.Session.ID != scout })
		c.calls("agent_stop", `{"to":"scout"}`)
		c.until("it rests", func() bool { return a.background[scout] == nil })
		c.calls("send_message", `{"to":"`+scout[:8]+`","message":"once more"}`)
		c.woken("re: once more")

		if got := c.calls("agent_stop", `{"to":"ghost"}`); !strings.Contains(got, `no agent "ghost"; its agents are "scout"`) {
			t.Errorf("an unknown agent: %q", got)
		}
	})
}

// TestAReportFindsItsConversation although the user left it with /clear meanwhile, and says once which work was cut off
// when wraith closed.
func TestAReportFindsItsConversation(t *testing.T) {
	a := agentsApp(t, "{}", "")
	own := a.Session.ID
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"take your time"}`)
		scout := c.agent("scout").ID
		c.loop(func() tea.Cmd { return a.runCommand("clear") })
		c.until("another conversation", func() bool { return a.Session.ID != own })
		c.loop(func() tea.Cmd { a.stopConversation(a.background[scout], "the network is gone"); return nil })
		c.until("the scout rests", func() bool { return a.background[scout] == nil })
		c.loop(func() tea.Cmd { return a.runCommand("resume " + own) })
		if n := c.told(`agent "scout" was stopped: the network is gone`); n != 1 || c.now().ID != own {
			t.Errorf("told %d times", n)
		}

		c.calls("agent", `{"description":"mapper","prompt":"look"}`)
		c.told("re: look")
		mapper, job := c.agent("mapper").ID, ""
		c.loop(func() tea.Cmd {
			job = launched(t, a, runner.Record{Session: mapper, Command: "sleep 30"})
			return nil
		})
		c.calls("send_message", `{"to":"mapper","message":"map it"}`)
		c.until("the mapper waits for its command", func() bool {
			return a.background[mapper] != nil && !a.background[mapper].busy && len(a.background[mapper].Session.Messages) == 5
		})
		c.reloads()
		c.loop(func() tea.Cmd { a.cancelJob(job); return nil })
		c.told(`agent "mapper" ended without an answer: sleep 30 was stopped`)
		if said := spokenIn(c.now()); strings.Contains(said, "cut off") || len(holding(c.now(), `agent "scout" was`)) != 1 {
			t.Errorf("after a reload: %s", said)
		}

		lost := session.New("test-model")
		lost.Parent, lost.Label, lost.Run = own, "lost", &session.Run{By: "agents", ID: "0123456789abcdef01234567"}
		lost.Messages = []session.Message{{Role: "user", Content: "look"}}
		c.loop(func() tea.Cmd {
			if err := a.adopt(lost); err != nil {
				t.Error(err)
			}
			if err := a.Store.Save(lost); err != nil {
				t.Error(err)
			}
			return nil
		})
		c.reloads()
		c.told(`agent "lost" was cut off when wraith closed`)
		c.reloads()
		if got := c.calls("send_message", `{"to":"lost","message":"go on"}`); !strings.HasSuffix(got, `agent "lost" goes on with this message and reports when it is done`) {
			t.Errorf("%q", got)
		}
		c.told("re: go on")
		if n := len(holding(c.now(), "was cut off")); n != 1 {
			t.Errorf("cut off is told %d times", n)
		}
	})
}

// TestTheUserGoesThroughTheirAgents by keys, by name and on the page, writes to them and stops one.
func TestTheUserGoesThroughTheirAgents(t *testing.T) {
	a := agentsApp(t, `{ key = "<A-p>" }`, "")
	a.focus = "chat"
	own := a.Session.ID
	alt := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true} }
	crewing(t, a, func(c crewed) {
		presses := func(keys ...tea.KeyMsg) {
			for _, k := range keys {
				c.loop(func() tea.Cmd { return a.key(k) })
			}
		}
		at := func(id string) {
			c.Helper()
			c.until("on screen: "+id, func() bool { return a.shown.Session.ID == id })
		}
		page := func(want string) {
			c.Helper()
			text := ""
			defer func() {
				if c.Failed() {
					c.Logf("the page: %s", text)
				}
			}()
			c.until("the page reads "+want, func() bool {
				if reader := a.inputReader(); reader != nil {
					text = reader.Buffer.String()
				}
				return strings.Contains(text, want)
			})
		}

		presses(alt('l'))
		c.until("no agents", func() bool { return a.notice == "this conversation has started no agents" })
		c.calls("agent", `{"description":"scout","prompt":"look"}`)
		c.told("re: look")
		c.calls("agent", `{"description":"mapper","prompt":"take your time"}`)
		scout, mapper := c.agent("scout").ID, c.agent("mapper").ID
		c.until("the counts", func() bool { return a.statusValues["agents"]["agents"].Text == "agents 1/2" })

		for _, step := range []struct {
			keys []tea.KeyMsg
			id   string
		}{{[]tea.KeyMsg{alt('l')}, scout}, {[]tea.KeyMsg{alt('l')}, mapper}, {[]tea.KeyMsg{alt('l')}, own}, {[]tea.KeyMsg{alt('h')}, mapper}, {[]tea.KeyMsg{key("g"), key("T")}, scout}, {[]tea.KeyMsg{key("g"), key("t")}, mapper}} {
			presses(step.keys...)
			at(step.id)
		}
		c.until("its place", func() bool { return a.statusValues["agents"]["place"].Text == "agent 2/2" })
		header := ""
		c.loop(func() tea.Cmd { header, _, _ = strings.Cut(ansi.Strip(a.View()), "\n"); return nil })
		if !strings.Contains(header, "mapper · working") || !strings.Contains(header, "agent 2/2") {
			t.Errorf("the header does not say where the user is: %q", header)
		}

		presses(alt('p'))
		page("● mapper  working · reading the prompt · on screen\n○ scout   at rest\n⌂ your conversation\n\n2 agents · 1 working")
		presses(key("g"), key("t"), key("x"))
		c.until("the mapper rests", func() bool { return a.background[mapper] == nil })
		page("○ mapper  at rest · on screen")
		presses(key("j"), tea.KeyMsg{Type: tea.KeyEnter})
		at(scout)
		if windows := a.plugins.Surfaces().Index().Windows; len(windows) != 0 {
			t.Errorf("the page stays open: %+v", windows)
		}

		for _, words := range []string{"and here?", "and there?"} {
			c.loop(func() tea.Cmd { a.Prompt.Set(words); return a.submit() })
			c.until("the scout answers", func() bool { return a.background[scout] == nil && len(holding(a.shown.Session, "re: "+words)) == 1 })
		}
		if notices := holding(c.now(), "the user has opened this conversation"); len(notices) != 1 || c.now().Messages[3].Content != notices[0].Content {
			t.Errorf("the scout is told %d times that the user speaks: %s", len(notices), spokenIn(c.now()))
		}
		c.loop(func() tea.Cmd { return a.runCommand("agents MAPPER") })
		at(mapper)
		c.loop(func() tea.Cmd { return a.runCommand("resume") })
		at(own)
		c.told(`agent "mapper" was stopped by the user`)
		if len(holding(c.now(), `agent "scout"`)) != 2 {
			t.Errorf("what the user asked an agent is reported: %s", spokenIn(c.now()))
		}
	})
}

// TestTheKeysOfTheAgentsPackageAreSettings names the ones that cannot be used in one notice and applies a change at
// once.
func TestTheKeysOfTheAgentsPackageAreSettings(t *testing.T) {
	a := agentsApp(t, `{ next_key = "alt+nothing", previous_key = "alt+a" }`, slowly("keymap.release"))
	held := func(key string) bool { return a.keymaps.Lookup("chat.normal", []string{key}).Exact }
	crewing(t, a, func(c crewed) {
		c.until("the notice", func() bool {
			return a.notice == "packages.agents.next_key is a key such as alt+a, and not alt+nothing: agents uses alt+l"+
				" · packages.agents.previous_key is alt+a, the key of key: agents uses alt+h"
		})
		if !held("alt+a") || !held("alt+l") || !held("alt+h") {
			t.Error("a usual key is missing")
		}
		c.until("the first look at the settings", func() bool { return a.workspaceEvents.config != nil })
		c.loop(func() tea.Cmd { return a.runCommand("slowly") })
		c.loop(func() tea.Cmd { return a.runCommand("set packages.agents.key alt+u") })
		c.until("the new key, and the old one for who asked for it", func() bool { return held("alt+u") && held("alt+a") && !held("alt+h") })
	})
}

// TestAgentsOfOneNameAreToldApart within the forty characters a name has, also where it holds a private value.
func TestAgentsOfOneNameAreToldApart(t *testing.T) {
	a := agentsApp(t, "{}", "")
	private(a, "TARGET=private.example")
	a.popup = nil
	a.Session.Children = []session.Child{{ID: strings.Repeat("a", 23) + "1", Name: strings.Repeat("é", 40)}, {ID: strings.Repeat("a", 23) + "2", Name: "scan wraith::TARGET"}}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	crewing(t, a, func(c crewed) {
		for _, name := range []string{strings.Repeat("é", 40), "scan wraith::TARGET"} {
			c.calls("agent", `{"description":"`+name+`","prompt":"look"}`)
		}
		names := []string{}
		c.loop(func() tea.Cmd {
			for _, agent := range a.Session.Children {
				names = append(names, agent.Name)
			}
			return nil
		})
		if want := []string{strings.Repeat("é", 38) + " 2", "scan wraith::TARGET 2"}; !slices.Equal(names[2:], want) {
			t.Errorf("named %q", names)
		}
		for _, name := range names[2:] {
			c.told(`agent "` + name + `" replied`)
		}
		if got := c.calls("agent_steps", `{"to":"aaaaaaaa"}`); !strings.Contains(got, "the ids of 2 agents begin with") {
			t.Errorf("an id that stands for two: %q", got)
		}
		c.reloads()
		if got := c.calls("agent_steps", `{"to":"scan wraith::TARGET 2"}`); !strings.Contains(got, `agent "scan wraith::TARGET 2" is at rest`) {
			t.Errorf("not found again: %q", got)
		}
	})
}

// TestAnAgentThatAsksComesFirst on the page, and is counted beside the ones at work.
func TestAnAgentThatAsksComesFirst(t *testing.T) {
	a := agentsApp(t, "{}", `wraith.plugins.load("wraith.approval", { mode = "blocks" }, { name = "approval" })
wraith.plugins.load("wraith.command", {}, { name = "command" })`, commandRoots(t)...)
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"ask the user"}`)
		c.calls("agent", `{"description":"mapper","prompt":"take your time"}`)
		c.until("the counts", func() bool { return a.statusValues["agents"]["agents"].Text == "agents 1/2 ◆1" })
		c.loop(func() tea.Cmd { return a.runCommand("agents") })
		c.until("the page", func() bool {
			return regexp.MustCompile(`^◆ scout   asks you.*\n● mapper  working.*\n⌂ your conversation`).MatchString(readerText(a))
		})
	})
}

// TestTheUserStopsAnAgentOnItsScreen and the assistant is told who did. a name is no id of a saved chat.
func TestTheUserStopsAnAgentOnItsScreen(t *testing.T) {
	a := agentsApp(t, "{}", "")
	own := a.Session.ID
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"take your time"}`)
		scout := c.agent("scout").ID
		c.until("the scout works", func() bool {
			return a.background[scout] != nil && a.background[scout].busy && !a.busy && a.made() == nil && !a.owed()
		})
		c.loop(func() tea.Cmd { return a.runCommand("agents scout") })
		c.until("its screen", func() bool { return a.shown.Session.ID == scout })
		c.loop(func() tea.Cmd {
			a.shown.started = time.Now().Add(-65 * time.Second)
			return a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
		})
		c.woken(`agent "scout" was stopped by the user`)
		row := ""
		c.loop(func() tea.Cmd {
			row = holding(a.root().Session, `agent "scout" was stopped by the user`)[0].Shown
			return nil
		})
		if !strings.HasSuffix(row, " · 1m05s") {
			t.Errorf("the row does not say how long it worked: %q", row)
		}
		c.loop(func() tea.Cmd { return a.watch("") })
		c.until("the user's conversation", func() bool { return a.shown.Session.ID == own })
		c.calls("send_message", `{"to":"scout","message":"break off"}`)
		c.told(`agent "scout" ended without an answer`)

		c.loop(prompt(a, "take your time"))
		c.until("the assistant answers", func() bool { return a.busy })
		c.loop(func() tea.Cmd { return a.runCommand("resume scout") })
		c.until("the user's answer goes on", func() bool {
			return a.notice == "no saved chat has the id scout · /resume lists them" && a.Session.ID == own && a.busy
		})
	})
}

// TestAnAgentsConversationShowsPrivateValues as soon as it is on screen, also when it was at rest since the start.
func TestAnAgentsConversationShowsPrivateValues(t *testing.T) {
	a := agentsApp(t, "{}", `wraith.plugins.load("veil", {}, { name = "veil" })`, shippedRoot(t, "veil", "WRAITH_VEIL_SOURCE", "veil"))
	a.width, a.height = 120, 40
	crewing(t, a, func(c crewed) {
		c.until("the package of the values", func() bool { return a.Variables.Known() })
		c.loop(prompt(a, "TOKEN=made-up-42"))
		c.until("the value", func() bool { return len(a.Variables.Environment()) == 1 })
		c.calls("agent", `{"description":"scout","prompt":"use wraith::TOKEN there"}`)
		c.told("re: use")
		c.loop(func() tea.Cmd { return a.runCommand("agents scout") })
		c.until("its screen", func() bool { return a.shown.label == "scout" })
		c.loop(func() tea.Cmd { a.refreshValues(); return a.advance() })
		c.until("the value in what the agent was told", func() bool {
			return a.shown.label == "scout" && strings.Contains(ansi.Strip(a.View()), "use made-up-42 there")
		})
	})
}

// TestTheAssistantIsToldOfAStopItDidNotMake after one it made itself, which ended work the user had given.
func TestTheAssistantIsToldOfAStopItDidNotMake(t *testing.T) {
	a := agentsApp(t, "{}", "")
	own := a.Session.ID
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"look"}`)
		c.told("re: look")
		scout := c.agent("scout").ID
		works := func() bool { return a.background[scout] != nil && a.background[scout].busy }
		opens := func() {
			c.loop(func() tea.Cmd { return a.runCommand("agents scout") })
			c.until("its screen", func() bool { return a.shown.Session.ID == scout })
		}
		opens()
		c.loop(prompt(a, "take your time"))
		c.until("the user's work", works)
		c.loop(func() tea.Cmd { return a.watch("") })
		c.until("the user's conversation", func() bool { return a.shown.Session.ID == own })

		c.calls("agent_stop", `{"to":"scout"}`)
		c.until("the scout rests", func() bool { return a.background[scout] == nil })
		c.calls("send_message", `{"to":"scout","message":"take your time"}`)
		c.until("the assistant's work", works)
		opens()
		c.loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyCtrlC}) })
		c.woken(`agent "scout" was stopped by the user`)
	})
}

// TestTheAssistantReadsALongStep in parts that end between two characters.
func TestTheAssistantReadsALongStep(t *testing.T) {
	a := agentsApp(t, "{}", `wraith.config.setup({ context = 65536 })`)
	crewing(t, a, func(c crewed) {
		c.calls("agent", `{"description":"scout","prompt":"say a lot"}`)
		c.told("agent_steps reads all of it where it is cut here")
		first := c.calls("agent_steps", `{"to":"scout","step":3}`)
		next := regexp.MustCompile(`more follows: repeat the call with from (\d+)`).FindStringSubmatch(first)
		if next == nil {
			t.Fatalf("a long step: %q", first[:min(300, len(first))])
		}
		if got := c.calls("agent_steps", `{"to":"scout","step":3,"from":`+next[1]+`}`); !strings.Contains(got, "from byte "+next[1]) || strings.Contains(got, "\ufffd") {
			t.Errorf("the rest: %q", got[:min(300, len(got))])
		}
	})
}
