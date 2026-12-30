package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// replies answers every request with what reply returns for the conversation it was sent.
func replies(a *App, reply func(all string) string) *[]string {
	var seen []string
	var mu sync.Mutex
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		all := ""
		for _, m := range body.Messages {
			all += m.Content + "\n"
		}
		mu.Lock()
		seen = append(seen, all)
		mu.Unlock()
		content, _ := json.Marshal(reply(all))
		return response(`{"done":true,"message":{"role":"assistant","content":` + string(content) + `}}`), nil
	})
	return &seen
}

var reports = map[*conversation]*conversationReport{}

// begin starts a background conversation and keeps its report.
func begin(t *testing.T, a *App, spec conversationSpec) *conversation {
	t.Helper()
	var c *conversation
	c, _, err := a.startConversation(spec, func(r conversationReport) { reports[c] = &r })
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ended pumps the workspace until the conversation reports.
func ended(t *testing.T, a *App, c *conversation) conversationReport {
	t.Helper()
	pump(t, a, "the report", func() bool { return reports[c] != nil })
	return *reports[c]
}

// TestConversationStartedBesideTheScreenReportsItsReply runs an empty conversation to its first rest.
func TestConversationStartedBesideTheScreenReportsItsReply(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done looking" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "question on screen"}}
	a.Prompt.Set("draft on screen")

	c := begin(t, a, conversationSpec{Prompt: "look around", Label: "scout"})
	report := ended(t, a, c)
	if report.Reply != "done looking" || report.Reason != "replied" || report.Session != c.Session.ID || len(a.background) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(*seen) != 1 || strings.Contains((*seen)[0], "question on screen") {
		t.Fatalf("an empty conversation saw the one on screen: %q", *seen)
	}
	if len(a.Session.Messages) != 1 || a.Prompt.String() != "draft on screen" || a.popup != nil || a.busy {
		t.Fatal("starting a conversation changed the one on screen")
	}
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || saved.Parent != a.Session.ID || saved.Label != "scout" || saved.Title != "scout" || len(saved.Messages) != 2 {
		t.Fatalf("the conversation was not saved as its parent's: %+v %v", saved, err)
	}
}

// TestForkedConversationStartsFromWhatTheParentSaved copies history and leaves jobs and results with the parent.
func TestForkedConversationStartsFromWhatTheParentSaved(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "forked reply" })
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "earlier question"}, {Role: "assistant", Content: "earlier answer"},
		{Role: "assistant", Content: "half a rep", Interrupted: true},
	}
	a.Session.DeliveredRuns, a.Session.SharedRuns, a.Session.Draft = []string{session.ID()}, []string{session.ID()}, "draft"
	a.Prompt.Set("draft")
	parent := a.Session.Clone()

	c := begin(t, a, conversationSpec{Prompt: "carry on from here", Notice: "you are a fork", Fork: true})
	var steps []string
	c.progress = func(lines string) { steps = append(steps, lines) }
	ended(t, a, c)
	sent := (*seen)[0]
	if !strings.Contains(sent, "earlier answer") || strings.Contains(sent, "half a rep") || !strings.Contains(sent, "you are a fork") {
		t.Fatalf("the fork did not start from the parent's complete history: %q", sent)
	}
	if strings.Index(sent, "you are a fork") > strings.Index(sent, "carry on from here") {
		t.Fatal("the notice did not come before the prompt")
	}
	if len(steps) != 0 {
		t.Fatalf("the copied history was told as its steps: %q", steps)
	}
	if c.Session.ID == parent.ID || len(c.Session.DeliveredRuns) != 0 || len(c.Session.SharedRuns) != 0 || c.Session.Draft != "" {
		t.Fatalf("the fork inherited what belongs to the parent: %+v", c.Session.DeliveredRuns)
	}
	if len(a.Session.Messages) != len(parent.Messages) || a.Session.Draft != "draft" || len(a.Session.DeliveredRuns) != 1 {
		t.Fatal("forking changed the parent")
	}
}

// TestPromptSentToABusyConversationJoinsItsNextCall queues behind the reply in flight.
func TestPromptSentToABusyConversationJoinsItsNextCall(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(all string) string {
		if strings.Contains(all, "and another thing") {
			return "second reply"
		}
		return "first reply"
	})
	c := begin(t, a, conversationSpec{Prompt: "first"})
	admitted(t, a, c)
	if !c.busy {
		t.Fatal("the first prompt did not start a request")
	}
	if _, err := a.sendConversation(c, "and another thing", false); err != nil || len(c.queued) != 1 {
		t.Fatalf("a prompt for a busy conversation was not queued: %v", err)
	}
	if _, err := a.sendConversation(c, "  ", false); err == nil {
		t.Fatal("an empty prompt was accepted")
	}
	if report := ended(t, a, c); report.Reply != "second reply" {
		t.Fatalf("the conversation reported before its queue was sent: %+v", report)
	}
	if len(*seen) != 2 || len(c.Session.Messages) != 4 || len(c.queued) != 0 {
		t.Fatalf("the queued prompt was not sent once after the first reply: %d calls", len(*seen))
	}
}

// TestStoppedConversationReportsAfterItsWorkHasEnded keeps what it wrote and reports only then.
func TestStoppedConversationReportsAfterItsWorkHasEnded(t *testing.T) {
	a := fixture(t)
	release := make(chan struct{})
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
			return response(`{"done":true,"message":{"role":"assistant","content":"too late"}}`), nil
		}
	})
	defer close(release)
	c := begin(t, a, conversationSpec{Prompt: "work for a long time"})
	admitted(t, a, c)
	c.partial = session.Message{Role: "assistant", Content: "so far"}

	a.stopConversation(c, "no longer needed")
	if a.Update(tick(time.Now())); reports[c] != nil || len(a.background) != 1 {
		t.Fatal("the stop was reported while the request was still running")
	}
	if _, err := a.sendConversation(c, "more", false); err == nil {
		t.Fatal("a stopping conversation accepted a prompt")
	}
	stopped := ended(t, a, c)
	if stopped.Reason != "stopped" || stopped.Notice != "no longer needed" || stopped.Reply != "so far" || c.busy || len(a.background) != 0 {
		t.Fatalf("unexpected stop: %+v", stopped)
	}
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || len(saved.Messages) != 2 || saved.Messages[1].Content != "so far" || !saved.Messages[1].Interrupted {
		t.Fatalf("the stopped conversation lost what it had written: %+v %v", saved.Messages, err)
	}
	a.stopConversation(c, "again")
}

// TestBackgroundConversationsAreBounded refuses one more than the workspace runs at once.
func TestBackgroundConversationsAreBounded(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "ok" })
	for range maxBackground {
		begin(t, a, conversationSpec{Prompt: "go"})
	}
	if _, _, err := a.startConversation(conversationSpec{Prompt: "one too many"}, nil); err == nil || len(a.background) != maxBackground {
		t.Fatalf("the bound did not hold: %v", err)
	}
	for _, c := range a.background {
		a.stopConversation(c, "")
		ended(t, a, c)
	}
	for what, spec := range map[string]conversationSpec{
		"no prompt": {Prompt: " "}, "a long label": {Prompt: "go", Label: strings.Repeat("x", maxLabel+1)}, "a label of two lines": {Prompt: "go", Label: "a\nb"},
	} {
		if _, _, err := a.startConversation(spec, nil); err == nil {
			t.Fatalf("a conversation with %s was started", what)
		}
	}
	a.Session.Parent = session.ID()
	if _, _, err := a.startConversation(conversationSpec{Prompt: "go"}, nil); err == nil {
		t.Fatal("a conversation another one started started one of its own")
	}
	a.Session.Parent = ""
	stranger := session.New(a.Session.Model)
	stranger.Directory = a.Directory
	if err := a.Store.Save(stranger); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.startConversation(conversationSpec{Prompt: "go", Resume: stranger.ID}, nil); err == nil {
		t.Fatal("a conversation this one did not start was resumed beside it")
	}
	c := begin(t, a, conversationSpec{Prompt: "go"})
	a.within(c, func() tea.Cmd {
		if _, _, err := a.startConversation(conversationSpec{Prompt: "go deeper"}, nil); err == nil {
			t.Error("a background conversation started one of its own")
		}
		return nil
	})
}

// TestBackgroundQuestionWaitsAndItsDeclineEndsOnlyThatConversation holds the request and reports what became of it.
func TestBackgroundQuestionWaitsAndItsDeclineEndsOnlyThatConversation(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
	a.generation, a.agentStopped = session.ID(), false
	generation := a.generation
	a.Prompt.Set("draft on screen")

	c := begin(t, a, conversationSpec{Prompt: "check who we are", Label: "scout"})
	pump(t, a, "the request", func() bool { return c.held != nil })
	if c.held.label != "command approval" || a.popup != nil || a.held != nil || reports[c] != nil {
		t.Fatal("the request did not wait beside the screen")
	}

	a.within(c, func() tea.Cmd {
		a.declineCommand()
		return nil
	})
	report := ended(t, a, c)
	if report.Reason != "ended" || !strings.Contains(report.Notice, "declined") || c.held != nil {
		t.Fatalf("a declined request did not end the conversation: %+v", report)
	}
	if a.generation != generation || a.agentStopped {
		t.Fatal("declining a background request touched the conversation on screen")
	}
}

// TestQuittingKeepsWhatBackgroundConversationsWereWriting saves their unfinished replies as interrupted.
func TestQuittingKeepsWhatBackgroundConversationsWereWriting(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	c := begin(t, a, conversationSpec{Prompt: "work for a long time"})
	admitted(t, a, c)
	c.partial = session.Message{Role: "assistant", Content: "so far"}

	if a.quit() == nil {
		t.Fatalf("the workspace did not quit: %q", a.notice)
	}
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || len(saved.Messages) != 2 || saved.Messages[1].Content != "so far" || !saved.Messages[1].Interrupted {
		t.Fatalf("quitting lost a background reply: %+v %v", saved.Messages, err)
	}
}

// TestBackgroundApprovalNamesItsConversation labels a dialog with the conversation that asks.
func TestBackgroundApprovalNamesItsConversation(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
	a.Prompt.Set("draft on screen")
	c := begin(t, a, conversationSpec{Prompt: "check who we are", Label: "scout"})
	pump(t, a, "the request", func() bool { return c.held != nil })
	a.within(c, func() tea.Cmd {
		open := a.held.open
		a.held = nil
		return open()
	})
	if c.popup == nil || !strings.HasPrefix(c.popup.Title, "scout · approve ") {
		t.Fatalf("the approval does not say who asks: %+v", c.popup)
	}
	a.proposal = &proposal{Command: "id", Source: "block"}
	if a.approve(*a.proposal); a.popup == nil || !strings.HasPrefix(a.popup.Title, "approve ") {
		t.Fatal("an approval on screen gained a label")
	}
}

// secret saves one private value in the conversation scope of the current conversation.
func secret(t *testing.T, a *App, line string) {
	t.Helper()
	state, err := a.variableStore().Edit(a.Directory, variables.Conversation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.variableStore().Save(a.Directory, variables.Conversation, state.Revision, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

// TestConversationBesideAnotherSharesItsPrivateValues resolves and redacts the parent's values in a conversation
// started beside it, and keeps the snapshot on screen untouched by that conversation's reloads.
// a reload that fails keeps what was known, so nothing stored meanwhile goes unredacted.
func TestConversationBesideAnotherSharesItsPrivateValues(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "the token is hunter2-value" })
	secret(t, a, "TOKEN=hunter2-value")
	if err := a.refreshVariables(); err != nil {
		t.Fatal(err)
	}
	screen := a.Variables

	c := begin(t, a, conversationSpec{Prompt: "say it"})
	report := ended(t, a, c)
	if strings.Contains(report.Reply, "hunter2-value") || strings.Contains(c.Session.Messages[1].Content, "hunter2-value") {
		t.Fatalf("a private value of the parent was stored unredacted: %q", report.Reply)
	}
	if a.Variables.Redact("hunter2-value") == "hunter2-value" || a.Variables.Redact("x") != screen.Redact("x") {
		t.Fatal("the snapshot on screen changed under a background conversation")
	}
	a.within(c, func() tea.Cmd {
		if resolved, err := a.Variables.Shell("echo wraith::TOKEN"); err != nil || !strings.Contains(resolved, "hunter2-value") {
			t.Errorf("the parent's value does not resolve beside it: %q %v", resolved, err)
		}
		return nil
	})

	if err := os.WriteFile(a.variableStore().Path(a.Directory, variables.Conversation), []byte("not a binding"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.refreshVariables(); err == nil {
		t.Skip("the store accepted the damaged file")
	}
	if a.Variables.Redact("hunter2-value") == "hunter2-value" {
		t.Fatal("a failed reload dropped the values used for redaction")
	}
}

// TestBackgroundConversationHasItsOwnClient shows request hooks its session and follows a runtime change.
func TestBackgroundConversationHasItsOwnClient(t *testing.T) {
	a := pluginFixture(t, `
wraith.hooks.add("before_request", function(ctx)
  ctx.request.messages[#ctx.request.messages].content = "from " .. ctx.session_id
  return {request=ctx.request}
end)`)
	a.Client = a.providerClient(a.Config)
	sent := replies(a, func(string) string { return "ok" })
	a.Config.Thinking = "high"
	c := begin(t, a, conversationSpec{Prompt: "go"})
	before := c.Client
	a.rebind()
	if c.Client == before || c.Client.Client != before.Client || c.Client.Transform == nil {
		t.Fatal("a runtime change left the conversation on its old client")
	}
	ended(t, a, c)
	if last := (*sent)[len(*sent)-1]; !strings.Contains(last, "from "+c.Session.ID) {
		t.Fatalf("the request hook saw another session: %q", last)
	}
}

// TestBackgroundConversationEndsWhenAStepFailsUnseen reports the failure instead of retrying where nobody looks.
func TestBackgroundConversationEndsWhenAStepFailsUnseen(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "never asked" })
	secret(t, a, "TOKEN=hunter2-value")
	if err := os.WriteFile(a.variableStore().Path(a.Directory, variables.Conversation), []byte("not a binding"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.refreshVariables() == nil {
		t.Skip("the store accepted the damaged file")
	}
	c := begin(t, a, conversationSpec{Prompt: "go"})
	if report := ended(t, a, c); report.Reason != "failed" || report.Notice == "" || len(c.Session.Messages) != 0 || c.Session.Draft != "go" {
		t.Fatalf("a step that failed unseen was not reported, or its words are lost: %+v %q", report, c.Session.Draft)
	}
}

// TestAStepThatFailsOnScreenKeepsTheAgentsWords tries again there, as in the user's own conversation.
func TestAStepThatFailsOnScreenKeepsTheAgentsWords(t *testing.T) {
	a := fixture(t)
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	a.watch(c.Session.ID)
	a.cancelAdmission()
	a.pause()
	for range 3 {
		a.Update(tick(time.Now()))
	}
	if c.ended || c.ending != "" || !slices.Equal(c.queued, []string{"look"}) {
		t.Fatalf("the agent ended under the user: %q %q", c.ending, c.queued)
	}
	c.owedAfter = time.Time{}
	a.Update(tick(time.Now()))
	if h.times != 2 {
		t.Fatalf("asked %d times", h.times)
	}

	a.cancelAdmission()
	a.notice = "the values cannot be read"
	a.pause()
	a.runCommand("compact")
	a.watch("")
	if report := ended(t, a, c); report.Reason != "failed" || report.Notice != "the values cannot be read" {
		t.Fatalf("%+v", report)
	}
}

// TestBackgroundConversationCompactsWithoutAsking never raises a question about context where nobody answers.
func TestBackgroundConversationCompactsWithoutAsking(t *testing.T) {
	a := fixture(t)
	a.Config.Compact.Mode = "ask"
	a.Info.Capabilities = []string{"tools"}
	a.Session.Messages = []session.Message{{Role: "user", Content: "remember the scope"}, {Role: "assistant", Content: "scope retained"}}
	candidate := a.Session.Clone()
	candidate.Messages = append(candidate.Messages, session.Message{Role: "user", Content: "continue"})
	used, err := a.chatBudget(candidate)
	if err != nil {
		t.Fatal(err)
	}
	a.Config.Context = used + a.Config.ReplyLimit + 127
	var overflow *provider.ContextError
	if _, err := a.chatBudget(candidate); !errors.As(err, &overflow) {
		t.Fatalf("fixture did not overflow native budget: %v", err)
	}
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("compaction fixture stopped")
	})

	c := begin(t, a, conversationSpec{Prompt: "continue", Fork: true})
	if c.held != nil || c.popup != nil || !c.compacting {
		t.Fatalf("a background conversation asked about its context: %q", c.notice)
	}
	if report := ended(t, a, c); report.Reason != "failed" || !strings.Contains(report.Notice, "compaction stopped") {
		t.Fatalf("a failed compaction was not the end of it: %+v", report)
	}
}

// TestResumedConversationThatFailsBeforeItsPromptReportsNoOldReply keeps an earlier run's reply out of a later report.
func TestResumedConversationThatFailsBeforeItsPromptReportsNoOldReply(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "first answer" })
	first := ended(t, a, begin(t, a, conversationSpec{Prompt: "go"}))
	secret(t, a, "TOKEN=hunter2-value")
	if err := os.WriteFile(a.variableStore().Path(a.Directory, variables.Conversation), []byte("not a binding"), 0600); err != nil {
		t.Fatal(err)
	}
	again := begin(t, a, conversationSpec{Prompt: "more", Resume: first.Session})
	if report := ended(t, a, again); first.Reply != "first answer" || report.Reason != "failed" || report.Reply != "" {
		t.Fatalf("a failed run reported an earlier reply: %+v after %+v", report, first)
	}
}

// TestAnAgentIsSpokenOfByAUniqueName names each started conversation on its parent, numbers a name that is taken,
// and finds an agent by its name, its id, the job it works under or the start of either id.
func TestAnAgentIsSpokenOfByAUniqueName(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "look around"}}
	replies(a, func(string) string { return "done looking" })
	first := begin(t, a, conversationSpec{Prompt: "map the lab", Label: "map the lab"})
	second := begin(t, a, conversationSpec{Prompt: "map it again", Label: "Map The Lab"})
	third := begin(t, a, conversationSpec{Prompt: "no name given"})
	first.job = "5cb0f92d0ef3f8d8b1cab09d"

	names := []string{}
	for _, agent := range a.Session.Agents {
		names = append(names, agent.Name)
	}
	if !slices.Equal(names, []string{"map the lab", "Map The Lab 2", "agent"}) || second.Session.Label != "Map The Lab 2" || third.Session.Title != "agent" {
		t.Fatalf("started conversations are not named apart: %q", names)
	}
	if saved, err := a.Store.Load(a.Session.ID); err != nil || len(saved.Agents) != 3 {
		t.Fatalf("the names were not saved with the conversation that started them: %+v %v", saved.Agents, err)
	}
	for name, want := range map[string]string{
		"map the lab": first.Session.ID, " MAP THE LAB 2 ": second.Session.ID, "agent": third.Session.ID,
		second.Session.ID: second.Session.ID, third.Session.ID[:8]: third.Session.ID, "5cb0f92d": first.Session.ID, first.job: first.Session.ID,
	} {
		if got, err := a.agentNamed(name); got != want || err != nil {
			t.Errorf("agentNamed(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := a.agentNamed("scout"); err == nil || !strings.Contains(err.Error(), `no agent "scout"; its agents are "map the lab", "Map The Lab 2", "agent"`) {
		t.Fatalf("an unknown name does not say which agents there are: %v", err)
	}
	if _, err := a.agentNamed("abc"); err == nil {
		t.Fatal("three characters of an id found an agent")
	}

	long := strings.Repeat("x", maxLabel)
	if got := distinct(long, []session.Agent{{Name: long}}); len([]rune(got)) != maxLabel || !strings.HasSuffix(got, " 2") {
		t.Fatalf("a numbered name outgrew a label: %q", got)
	}
	fork := begin(t, a, conversationSpec{Prompt: "carry on", Label: "fork", Fork: true})
	if len(fork.Session.Agents) != 0 {
		t.Fatal("a fork inherited the agents of the conversation it was copied from")
	}
}

// failing is a begin hook that cannot prepare a prompt.
func failing(_ context.Context, settle func(beginning, error) tea.Cmd) tea.Cmd {
	return settle(nil, errors.New("the history cannot be read"))
}

// TestAnAgentWhosePromptCannotBeSentReportsIt keeps the words as its draft, so that it can be resumed.
func TestAnAgentWhosePromptCannotBeSentReportsIt(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	a.begin = failing
	c := begin(t, a, conversationSpec{Prompt: "look"})
	report := ended(t, a, c)
	if text := report.text(); report.Reason != "failed" || !strings.Contains(text, "prompt preparation failed: the history cannot be read") || strings.Contains(text, "/retry") {
		t.Fatalf("the report says %q", text)
	}
	if saved, err := a.Store.Load(c.Session.ID); err != nil || saved.Draft != "look" || len(*seen) != 0 {
		t.Fatalf("the words are lost: %v %+v", err, saved)
	}
	a.begin = nil
	c = begin(t, a, conversationSpec{Resume: c.Session.ID, Prompt: "go on"})
	if report = ended(t, a, c); report.Reason != "replied" || !slices.Equal(users(c.Session), []string{"go on"}) {
		t.Fatalf("resumed: %+v", report)
	}
}

// TestAnAgentWhoseTaskEndedSaysSo although its prompt could not be sent either.
func TestAnAgentWhoseTaskEndedSaysSo(t *testing.T) {
	a := fixture(t)
	a.begin = failing
	c := begin(t, a, conversationSpec{Prompt: "look", Job: "gone"})
	if c.admission == nil || !c.admission.failed {
		t.Fatal("the prompt did not fail first")
	}
	if report := ended(t, a, c); report.Reason != "stopped" || report.Notice != "its task ended" {
		t.Fatalf("it reports %+v", report)
	}
}

// TestAnAgentOnScreenWaitsForAnotherTryOfItsPrompt leaves it to the user, who can try again from there.
func TestAnAgentOnScreenWaitsForAnotherTryOfItsPrompt(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	a.watch(c.Session.ID)
	if a.runCommand("retry"); !strings.Contains(c.notice, "belongs to your own conversation") {
		t.Fatalf("retry is taken with nothing to try again: %q", c.notice)
	}
	h.settle(nil, errors.New("the history cannot be read"))
	a.Update(tick(time.Now()))
	if c.ended || c.ending != "" || !strings.Contains(c.notice, "/retry") {
		t.Fatalf("the agent ended under the user: %q %q", c.ending, c.notice)
	}
	a.begin = nil
	a.runCommand("retry")
	pump(t, a, "the reply", func() bool { return len(c.Session.Messages) == 2 && !c.busy })
	if !slices.Equal(users(c.Session), []string{"look"}) || len(*seen) != 1 {
		t.Fatalf("sent %q", users(c.Session))
	}
}

// TestAFailedPromptLeavesTheCommandsOfItsAgentRunning ends the agent only once they are over.
func TestAFailedPromptLeavesTheCommandsOfItsAgentRunning(t *testing.T) {
	a := fixture(t)
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	released, done := filepath.Join(t.TempDir(), "released"), filepath.Join(t.TempDir(), "done")
	launched(t, a, runner.Record{Session: c.Session.ID, Command: "while [ ! -e " + released + " ]; do sleep 0.02; done; echo > " + done})
	h.settle(nil, errors.New("the history cannot be read"))
	for range 3 {
		a.Update(tick(time.Now()))
	}
	if c.ended || c.ending != "" {
		t.Fatalf("the agent ended with a command running: %q", c.ending)
	}
	if err := os.WriteFile(released, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if report := ended(t, a, c); report.Reason != "failed" || c.Session.Draft != "look" {
		t.Fatalf("%+v, draft %q", report, c.Session.Draft)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatalf("the command was stopped: %v", err)
	}
}

// TestTheUserHearsOfAFailureNobodyElseHearsOf names an agent they woke themselves.
func TestTheUserHearsOfAFailureNobodyElseHearsOf(t *testing.T) {
	a := fixture(t)
	a.begin = failing
	c, _, err := a.startConversation(conversationSpec{Prompt: "look", Label: "scout"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pump(t, a, "the end", func() bool { return c.ended })
	if a.notice != "scout failed: prompt preparation failed: the history cannot be read" {
		t.Fatalf("the screen says %q", a.notice)
	}
}

// TestAnAgentThatAsksKeepsItsQuestionWhilePromptsWait ends for a failure only when nothing else holds its words.
func TestAnAgentThatAsksKeepsItsQuestionWhilePromptsWait(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"true\",\"reason\":\"look\"}\n```" })
	c := asking(t, a, "scout")
	if _, err := a.sendConversation(c, "and this", false); err != nil {
		t.Fatal(err)
	}
	a.within(c, func() tea.Cmd { a.pause(); return nil })
	for range 3 {
		a.Update(tick(time.Now()))
	}
	if c.ended || c.ending != "" || c.proposal == nil || !slices.Equal(c.queued, []string{"and this"}) {
		t.Fatalf("the question is gone: %q %q", c.ending, c.queued)
	}
	a.stopConversation(c, "done")
}

// TestLeavingAnAgentWhosePromptFailedEndsIt reports why it failed, whatever the user was told since.
func TestLeavingAnAgentWhosePromptFailedEndsIt(t *testing.T) {
	a := fixture(t)
	root := a.conversation
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	a.watch(c.Session.ID)
	h.settle(nil, errors.New("the history cannot be read"))
	a.runCommand("compact")
	a.watch(root.Session.ID)
	if report := ended(t, a, c); report.Reason != "failed" || !strings.HasSuffix(report.Notice, "the history cannot be read") || c.Session.Draft != "look" {
		t.Fatalf("%+v, draft %q", report, c.Session.Draft)
	}
}

// TestAnAgentEndsOnceItsWordsCouldBeSaved does not stay for ever when saving failed at the moment it was stopped.
func TestAnAgentEndsOnceItsWordsCouldBeSaved(t *testing.T) {
	a := fixture(t)
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	if err := a.Store.Save(c.Session); err != nil {
		t.Fatal(err)
	}
	restore := blockDraftSave(t, a, c.Session.ID)
	h.settle(nil, errors.New("the history cannot be read"))
	for range 3 {
		a.Update(tick(time.Now()))
	}
	if c.ended || !slices.Equal(c.queued, []string{"look"}) || !c.queuedDraft {
		t.Fatalf("the words are lost: ended %t, %q", c.ended, c.queued)
	}
	restore()
	a.Update(tick(time.Now()))
	if c.ended {
		t.Fatal("saving is tried on every tick")
	}
	c.owedAfter = time.Time{}
	if report := ended(t, a, c); report.Reason != "failed" || c.Session.Draft != "look" {
		t.Fatalf("%+v, draft %q", report, c.Session.Draft)
	}
}

// TestAResumedAgentFollowsTheModelOfItsParent unless it was given its own.
func TestAResumedAgentFollowsTheModelOfItsParent(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "done" })
	for own, model := range map[bool]string{false: "newer", true: "its-own"} {
		a.Session.Model = "test-model"
		c := begin(t, a, conversationSpec{Prompt: "look"})
		ended(t, a, c)
		s := c.Session
		if s.OwnModel = own; own {
			s.Model = model
		}
		if err := a.Store.Save(s); err != nil {
			t.Fatal(err)
		}
		a.Session.Model = "newer"
		c = begin(t, a, conversationSpec{Prompt: "go on", Resume: s.ID})
		if ended(t, a, c); c.Session.Model != model || c.Session.OwnModel != own {
			t.Errorf("own %t: it went on with %q", own, c.Session.Model)
		}
	}
}

// TestAnAgentThatCannotBeSavedIsNotListed under the conversation that asked for it.
func TestAnAgentThatCannotBeSavedIsNotListed(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	blockDraftSave(t, a, a.Session.ID)
	if _, _, err := a.startConversation(conversationSpec{Prompt: "look"}, nil); err == nil || len(a.Session.Agents) != 0 || len(a.background) != 0 || len(*seen) != 0 {
		t.Fatalf("it is listed: %v %+v", err, a.Session.Agents)
	}
}
