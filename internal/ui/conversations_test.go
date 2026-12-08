package ui

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// replies answers every request with what reply returns for the conversation it was sent.
func replies(a *App, reply func(all string) string) *[]string {
	// several conversations may ask at once, so what they sent is collected under a lock.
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

// begin starts a background conversation.
func begin(t *testing.T, a *App, spec conversationSpec) *conversation {
	t.Helper()
	c, _, err := a.startConversation(spec)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// event pumps the workspace until the conversation reports an event of the given kind.
func event(t *testing.T, a *App, c *conversation, kind string) conversationEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()
	for {
		select {
		case e, open := <-c.events:
			if !open {
				t.Fatalf("the conversation closed before reporting %s", kind)
			}
			if e.Kind == kind {
				return e
			}
		case now := <-polling.C:
			a.Update(tick(now))
		case msg := <-a.events:
			a.Update(msg)
		case <-deadline:
			t.Fatalf("timed out waiting for %s", kind)
		}
	}
}

// TestConversationStartedBesideTheScreenReportsItsReply runs an empty conversation to its first rest.
func TestConversationStartedBesideTheScreenReportsItsReply(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done looking" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "question on screen"}}
	a.Prompt.Set("draft on screen")

	c := begin(t, a, conversationSpec{Prompt: "look around", Label: "scout"})
	turn := event(t, a, c, "turn")
	if turn.Reply != "done looking" || !turn.Complete || turn.Session != c.Session.ID || turn.Running != 0 {
		t.Fatalf("unexpected turn: %+v", turn)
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

	// resting again without anything new is not another turn.
	for range 3 {
		a.Update(tick(time.Now()))
	}
	select {
	case again := <-c.events:
		t.Fatalf("a rest was reported twice: %+v", again)
	default:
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
	parent := a.Session.Clone()

	c := begin(t, a, conversationSpec{Prompt: "carry on from here", Notice: "you are a fork", Fork: true})
	event(t, a, c, "turn")
	sent := (*seen)[0]
	if !strings.Contains(sent, "earlier answer") || strings.Contains(sent, "half a rep") || !strings.Contains(sent, "you are a fork") {
		t.Fatalf("the fork did not start from the parent's complete history: %q", sent)
	}
	if strings.Index(sent, "you are a fork") > strings.Index(sent, "carry on from here") {
		t.Fatal("the notice did not come before the prompt")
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
	if !c.busy {
		t.Fatal("the first prompt did not start a request")
	}
	if _, err := a.sendConversation(c, "and another thing"); err != nil || len(c.queued) != 1 {
		t.Fatalf("a prompt for a busy conversation was not queued: %v", err)
	}
	for {
		if turn := event(t, a, c, "turn"); turn.Reply == "second reply" {
			break
		}
	}
	if len(*seen) != 2 || len(c.Session.Messages) != 4 || len(c.queued) != 0 {
		t.Fatalf("the queued prompt was not sent once after the first reply: %d calls", len(*seen))
	}
	if _, err := a.sendConversation(c, "  "); err == nil {
		t.Fatal("an empty prompt was accepted")
	}
}

// TestStoppedConversationReportsOnceAndKeepsWhatItWrote ends the request and closes the event stream.
func TestStoppedConversationReportsOnceAndKeepsWhatItWrote(t *testing.T) {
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
	c.partial = session.Message{Role: "assistant", Content: "so far"}

	a.stopConversation(c, "no longer needed")
	stopped := event(t, a, c, "stopped")
	if stopped.Notice != "no longer needed" || len(a.background) != 0 {
		t.Fatalf("unexpected stop: %+v", stopped)
	}
	if _, open := <-c.events; open {
		t.Fatal("the event stream stayed open after the stop")
	}
	pump(t, a, "the cancelled request", func() bool { return !c.busy })
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || len(saved.Messages) != 2 || saved.Messages[1].Content != "so far" || !saved.Messages[1].Interrupted {
		t.Fatalf("the stopped conversation lost what it had written: %+v %v", saved.Messages, err)
	}
	if _, err := a.sendConversation(c, "more"); err == nil {
		t.Fatal("a stopped conversation accepted a prompt")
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
	if _, _, err := a.startConversation(conversationSpec{Prompt: "one too many"}); err == nil || len(a.background) != maxBackground {
		t.Fatalf("the bound did not hold: %v", err)
	}
	if _, _, err := a.startConversation(conversationSpec{Prompt: " "}); err == nil {
		t.Fatal("a conversation without a prompt was started")
	}
}

// TestBackgroundQuestionIsReportedAndItsDeclineEndsOnlyThatTurn tells the owner a request waits, then what became of it.
func TestBackgroundQuestionIsReportedAndItsDeclineEndsOnlyThatTurn(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "```wraith-run\n{\"command\":\"id\",\"reason\":\"look\"}\n```" })
	a.generation, a.agentStopped = session.ID(), false
	generation := a.generation
	a.Prompt.Set("draft on screen")

	c := begin(t, a, conversationSpec{Prompt: "check who we are", Label: "scout"})
	waiting := event(t, a, c, "waiting")
	if waiting.Label != "command approval" || c.held == nil || a.popup != nil || a.held != nil {
		t.Fatalf("the request was not reported as waiting: %+v", waiting)
	}
	select {
	case early := <-c.events:
		t.Fatalf("a conversation with a waiting question reported %s", early.Kind)
	default:
	}

	a.within(c, func() tea.Cmd {
		a.declineCommand()
		return nil
	})
	turn := event(t, a, c, "turn")
	if turn.Complete || !strings.Contains(turn.Notice, "declined") || c.held != nil {
		t.Fatalf("a declined request did not end the turn as incomplete: %+v", turn)
	}
	if a.generation != generation || a.agentStopped || len(a.background) != 1 {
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
	event(t, a, c, "waiting")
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
func TestConversationBesideAnotherSharesItsPrivateValues(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "the token is hunter2-value" })
	secret(t, a, "TOKEN=hunter2-value")
	if err := a.refreshVariables(); err != nil {
		t.Fatal(err)
	}
	screen := a.Variables

	c := begin(t, a, conversationSpec{Prompt: "say it"})
	turn := event(t, a, c, "turn")
	if strings.Contains(turn.Reply, "hunter2-value") || strings.Contains(c.Session.Messages[1].Content, "hunter2-value") {
		t.Fatalf("a private value of the parent was stored unredacted: %q", turn.Reply)
	}
	if a.Variables.Redact("hunter2-value") == "hunter2-value" || a.Variables.Redact("x") != screen.Redact("x") {
		t.Fatal("the snapshot on screen changed under a background conversation")
	}
	// a request copied from the parent names its values, so the conversation must be able to resolve them.
	a.within(c, func() tea.Cmd {
		if resolved, err := a.Variables.Shell("echo wraith::TOKEN"); err != nil || !strings.Contains(resolved, "hunter2-value") {
			t.Errorf("the parent's value does not resolve beside it: %q %v", resolved, err)
		}
		return nil
	})

	// a reload that fails keeps what was known, so nothing stored meanwhile goes unredacted.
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

// TestRunningConversationCannotAlsoBeResumed keeps one session from getting two conversations.
func TestRunningConversationCannotAlsoBeResumed(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "ok" })
	c := begin(t, a, conversationSpec{Prompt: "go"})
	event(t, a, c, "turn")
	mine := a.Session.ID
	a.resume(c.Session.ID)
	if a.Session.ID != mine || !strings.Contains(a.notice, "running beside") {
		t.Fatalf("a running conversation was opened a second time: %q", a.notice)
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
	event(t, a, c, "turn")
	if last := (*sent)[len(*sent)-1]; !strings.Contains(last, "from "+c.Session.ID) {
		t.Fatalf("the request hook saw another session: %q", last)
	}

	before := c.Client
	a.rebind()
	if c.Client == before || c.Client.Client != before.Client || c.Client.Transform == nil {
		t.Fatal("a runtime change left the conversation on its old client")
	}
}
