package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// replying is a hook that waits, and keeps how to answer it.
type replying struct {
	asked  int
	ctx    context.Context
	reply  toolReplyMsg
	settle func(toolReplyMsg, decision, error) tea.Cmd
}

func (r *replying) hook() returnHook {
	return returnHook{"waiting", func(ctx context.Context, reply toolReplyMsg, settle func(toolReplyMsg, decision, error) tea.Cmd) tea.Cmd {
		r.asked, r.ctx, r.reply, r.settle = r.asked+1, ctx, reply, settle
		return nil
	}}
}

// replied makes a call to a tool whose reply is "the answer", with the hooks given in front of it.
func replied(t *testing.T, hooks ...returnHook) (a *App, seen <-chan string, id string, made *int) {
	t.Helper()
	a, seen = approvalApp(t, "")
	made = new(int)
	a.returns = hooks
	a.tools["ping"] = tool{
		offer:   ollama.Offer{Definition: modeltool.Definition{Name: "ping", Parameters: []byte("{}")}},
		free:    true,
		prepare: func(*pendingCall, *preparedCall) error { return nil },
		run:     func(context.Context, *toolCall, func(toolResult)) error { *made++; return nil },
	}
	_, id = makes(a, "ping", "{}")
	a.finishCall(toolReplyMsg{call: a.made(), evidence: &session.Evidence{Kind: "reply", Tool: "ping", Command: `ping {"host":"new.example"}`, Output: "the answer", Title: "a title"}})
	return a, seen, id, made
}

// TestEveryHookPassesAReplyBeforeItIsKept lets each hook see what the one before it returned, saves nothing while
// one of them waits, and saves the last version under the id of the call.
func TestEveryHookPassesAReplyBeforeItIsKept(t *testing.T) {
	first, second := &replying{}, &replying{}
	a, seen, id, made := replied(t, first.hook(), second.hook())
	a.advance()
	if first.asked != 1 || second.asked != 0 || len(a.Session.Messages) != 1 || len(seen) != 0 {
		t.Fatal("the reply went on before the first hook answered")
	}
	if first.ctx.Err() != nil || second.ctx != nil {
		t.Fatal("the context of a hook ended before it answered")
	}
	changed := *first.reply.evidence
	changed.Output = "a shorter answer"
	first.settle(toolReplyMsg{evidence: &changed}, decision{Verdict: "allow", Asked: true}, nil)
	if first.settle(first.reply, decision{Verdict: "allow"}, nil); first.ctx.Err() == nil || second.ctx.Err() != nil {
		t.Fatal("a second answer of a hook was taken for that of the next")
	}
	if second.asked != 1 || second.reply.evidence.Output != "a shorter answer" || len(a.Session.Messages) != 1 {
		t.Fatal("the second hook did not see what the first returned")
	}
	cmd := second.settle(second.reply, decision{Verdict: "allow"}, nil)
	runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "a shorter answer") })
	if told := answersTo(a.Session, id); len(told) != 1 || strings.Contains(told[0].Content, "the answer") || a.toolCalls != 0 || *made != 1 {
		t.Fatalf("%+v, %d counted, made %d times", told, a.toolCalls, *made)
	}
}

// TestAReplyThatIsKeptBackIsToldWithoutItsContent covers a hook that fails, one that gives no answer and one that
// denies: the turn goes on, and the call is not made again even if a private value changes before that is told.
func TestAReplyThatIsKeptBackIsToldWithoutItsContent(t *testing.T) {
	broken, silent := "the waiting check failed: the hook broke", "the waiting check gave no valid answer"
	for _, answer := range []struct {
		why string
		decision
		err   error
		empty bool
	}{
		{why: broken, err: errors.New("the hook broke")},
		{why: silent, decision: decision{Verdict: "perhaps"}},
		{why: silent, decision: decision{Verdict: "allow"}, empty: true},
		{why: "it holds a secret", decision: decision{Verdict: "deny", Text: "it holds a secret"}},
	} {
		why := answer.why
		first, second := &replying{}, &replying{}
		a, seen, id, made := replied(t, first.hook(), second.hook())
		altered := *first.reply.evidence
		altered.Output, altered.Command = "the answer in other words", "another call"
		next := toolReplyMsg{evidence: &altered}
		if answer.empty {
			next.evidence = nil
		}
		a.visualMode = "v"
		cmd := first.settle(next, answer.decision, answer.err)
		a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "new.example"}}, nil)
		a.visualMode = ""
		cmd = tea.Batch(cmd, a.advance())
		runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, why) })
		told := answersTo(a.Session, id)
		if len(told) != 1 || !strings.Contains(told[0].Content, "its reply was kept back: "+why) || strings.Contains(told[0].Content, "the answer") || told[0].Evidence.Output+told[0].Evidence.Title != "" || !strings.HasPrefix(told[0].Evidence.Command, "ping ") || strings.Contains(told[0].Content+told[0].Evidence.Command, "new.example") || second.asked != 0 || *made != 1 {
			t.Fatalf("%s: %+v", why, told)
		}
	}
}

// TestAHookThatEndsTheTurnDoesSoAtOnce waits for nothing: no selection, no work on file history, no prompt being
// prepared and no private value that changed makes the tool run again or the user be asked again.
func TestAHookThatEndsTheTurnDoesSoAtOnce(t *testing.T) {
	for how, meanwhile := range map[string]func(*App){
		"free":      func(*App) {},
		"selection": func(a *App) { a.visualMode = "v" },
		"history":   func(a *App) { a.historyWork = &historyOperation{} },
		"prompt":    func(a *App) { a.admission = &promptAdmission{session: a.Session.ID, directAt: -1} },
		"value": func(a *App) {
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "secret.example"}}, nil)
		},
	} {
		hook := &replying{}
		a, seen, id, made := replied(t, hook.hook())
		meanwhile(a)
		hook.settle(hook.reply, decision{Verdict: "stop", Text: "the user declined it at secret.example", Shown: "you declined it"}, nil)
		if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "the user declined it") || how == "value" && strings.Contains(told[0].Content, "secret.example") || !a.agentStopped || a.taken() != nil || a.admission != nil {
			t.Fatalf("%s: %+v", how, a.Session.Messages)
		}
		a.historyWork, a.visualMode = nil, ""
		a.advance()
		if len(a.Session.Messages) != 2 || len(seen) != 0 || *made != 1 || hook.asked != 1 {
			t.Fatalf("%s: the turn went on: %+v", how, a.Session.Messages)
		}
	}
}

// TestAStopEndsTheQuestionOfAHook says once that the reply was not kept and takes no answer afterwards.
func TestAStopEndsTheQuestionOfAHook(t *testing.T) {
	hook := &replying{}
	a, seen, id, _ := replied(t, hook.hook())
	a.interrupt()
	hook.settle(hook.reply, decision{Verdict: "allow"}, nil)
	a.advance()
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "its reply was not kept: the turn was stopped first") || len(a.Session.Messages) != 2 || len(seen) != 0 || hook.ctx.Err() == nil {
		t.Fatalf("%+v", a.Session.Messages)
	}
}

// TestAReloadOfTheToolsDropsAReplyThatWaitsForAHook tells the assistant instead of leaving its call unanswered.
func TestAReloadOfTheToolsDropsAReplyThatWaitsForAHook(t *testing.T) {
	hook := &replying{}
	a, seen, id, made := replied(t, hook.hook())
	a.made().runtime = &plugin.Runtime{}
	a.advance()
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "the tools were loaded again") || a.taken() != nil || !a.agentStopped || len(seen) != 0 || *made != 1 || hook.ctx.Err() == nil {
		t.Fatalf("%+v", a.Session.Messages)
	}
}

// TestAStopTakesAHeldQuestionAboutAReadAway leaves nothing that could open later behind a draft.
func TestAStopTakesAHeldQuestionAboutAReadAway(t *testing.T) {
	a, _, id, _ := replied(t, (&replying{}).hook())
	a.returns = []returnHook{{"file sharing", a.shareRead}}
	reply := *a.made().result
	reply.read = &fileRead{Path: "notes.txt"}
	a.made().returning = returning{}
	a.Config.Execution.Mode = "manual"
	a.Prompt.Set("a draft")
	a.finishCall(reply)
	if a.held == nil || a.wanted() == nil {
		t.Fatal("the question was not held behind the draft")
	}
	a.stopAgent("user")
	if a.held != nil || a.wanted() != nil || reply.read.settle != nil || len(answersTo(a.Session, id)) != 1 {
		t.Fatalf("held %t, %+v", a.held != nil, a.Session.Messages)
	}
}

// TestAProposedChangeIsNotMadeWhenItsReplyIsKeptBack drops the change with the rest of the reply.
func TestAProposedChangeIsNotMadeWhenItsReplyIsKeptBack(t *testing.T) {
	reply := toolReplyMsg{evidence: &session.Evidence{Kind: "reply", Output: "wrote it", Diff: "+after", File: "notes.txt"}, change: &fileChange{Path: "notes.txt", Content: "after"}}
	if kept := keepBack(reply, "no"); kept.change != nil || kept.evidence.Output+kept.evidence.Diff+kept.evidence.File != "" || !strings.Contains(kept.evidence.Error, "nothing was changed") || reply.evidence.Output == "" {
		t.Fatalf("%+v", kept)
	}
}

// TestANewTaskTellsAnAgentThatItsToolRan does not say that nothing ran when the reply waited for a decision.
func TestANewTaskTellsAnAgentThatItsToolRan(t *testing.T) {
	a, _, id, _ := replied(t, (&replying{}).hook())
	a.held = &question{label: "compaction", open: func() tea.Cmd { return nil }}
	if _, err := a.sendConversation(a.conversation, "do something else", true); err != nil {
		t.Fatal(err)
	}
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "was made, but its reply was not kept: you were given a new task first") {
		t.Fatalf("%+v", a.Session.Messages)
	}
}
