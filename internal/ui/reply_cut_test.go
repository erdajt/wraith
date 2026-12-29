package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// endedForLength is a reply the provider ended for length, as the stream delivers its end.
func endedForLength(a *App, content string) streamMsg {
	return streamMsg{Serial: a.streamSerial, Final: true, Chunk: ollama.Response{Done: true, Reason: "length", Message: session.Message{Role: "assistant", Content: content}}}
}

// instructed records the instructions each request starts with and answers every one of them.
func instructed(a *App) *[]string {
	var seen []string
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		seen = append(seen, body.Messages[0].Content)
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	return &seen
}

// TestAReplyCutForRoomIsTakenUpAgain gives a reply with no limit all the context has left, tells the model
// where a cut reply stopped and calls it again, and acts on nothing a cut reply was still writing.
func TestAReplyCutForRoomIsTakenUpAgain(t *testing.T) {
	a := fixture(t)
	a.Config.ReplyLimit = 0
	var asked []ollama.Request
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var request ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		asked = append(asked, request)
		if len(asked) == 1 {
			return response(`{"done":true,"done_reason":"length","message":{"role":"assistant","content":"the first half\n` + "```wraith-run\\n{\\\"command\\\":\\\"printf" + `"}}` + "\n"), nil
		}
		return response(`{"done":true,"done_reason":"stop","message":{"role":"assistant","content":"and the second half."}}` + "\n"), nil
	})
	a.Prompt.Set("write it all out")
	a.submit()
	drain(t, a)

	if len(asked) != 2 || a.proposal != nil || a.cuts != 0 {
		t.Fatalf("a cut reply was not taken up once, or its half request was acted on: %d calls, proposal %+v · %q", len(asked), a.proposal, a.notice)
	}
	if room := asked[0].Options.Predict; room <= a.reserve() || room >= a.contextLimit() {
		t.Fatalf("a reply with no limit was given %d tokens of a context of %d", room, a.contextLimit())
	}
	messages := a.Session.Messages
	if len(messages) != 4 || !messages[2].Notice() || !strings.Contains(messages[2].Content, "continue from exactly where it stopped") || messages[3].Content != "and the second half." {
		t.Fatalf("the conversation does not hold both halves around the word that it was cut: %+v", messages)
	}
	if told := asked[1].Messages[len(asked[1].Messages)-1].Content; !strings.Contains(told, "your reply above was cut off") {
		t.Fatalf("the model was not told its reply was cut: %q", told)
	}
}

// TestAReplyCutAtTheUsersLimitEndsThere leaves a reply that reached the limit the user set as it is.
func TestAReplyCutAtTheUsersLimitEndsThere(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.Session.Messages = []session.Message{{Role: "user", Content: "write it all out"}}
	a.generation, a.agentStopped, a.busy = session.ID(), false, true
	a.Update(endedForLength(a, "half of it"))

	if len(*seen) != 0 || a.busy || !strings.Contains(a.notice, "reply limit of 2048 tokens") || len(a.Session.Messages) != 2 {
		t.Fatalf("a reply that reached the user's limit did not end there: %q · %+v", a.notice, a.Session.Messages)
	}
}

// TestAModelThatFillsEveryContextIsNotCalledForEver ends the turn once a reply was cut too many times in a row.
func TestAModelThatFillsEveryContextIsNotCalledForEver(t *testing.T) {
	a := fixture(t)
	a.Config.ReplyLimit = 0
	calls := 0
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		calls++
		return response(`{"done":true,"done_reason":"length","message":{"role":"assistant","content":"more and more"}}` + "\n"), nil
	})
	a.Prompt.Set("write it all out")
	a.submit()
	drain(t, a)

	last := a.Session.Messages[len(a.Session.Messages)-1]
	if calls != cutResumes+1 || !a.agentStopped || !last.Notice() || !strings.Contains(last.Content, "was not taken up again") {
		t.Fatalf("the turn did not end after %d cut replies: %d calls · %+v", cutResumes+1, calls, last)
	}
}

// TestAFullContextIsCompactedBeforeACutReplyGoesOn asks the user in manual mode, with a way to say what must
// be kept that reaches the archivist, and compacts unasked in auto mode.
func TestAFullContextIsCompactedBeforeACutReplyGoesOn(t *testing.T) {
	full := func(t *testing.T, mode string, changes ...func(*App)) (*App, *[]string) {
		a := fixture(t)
		seen := instructed(a)
		a.Config.ReplyLimit, a.Config.Execution.Mode = 0, mode
		for range 4 {
			a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: strings.Repeat("evidence ", 120)}, session.Message{Role: "assistant", Content: strings.Repeat("finding ", 120)})
		}
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "write it all out"})
		a.Config.Context = a.chatUsed() + 400
		a.generation, a.agentStopped, a.busy = session.ID(), false, true
		for _, change := range changes {
			change(a)
		}
		a.Update(endedForLength(a, "half of it"))
		return a, seen
	}

	t.Run("manual", func(t *testing.T) {
		a, seen := full(t, "manual")
		if a.popup == nil || a.popup.Kind != "overflow" || a.compacting || len(a.popup.Items) != 3 || a.popup.Items[1].Value != "notes" {
			t.Fatalf("manual mode did not ask before compacting, or offers no notes: %+v · %q", a.popup, a.notice)
		}
		a.popup.Index = 1
		a.key(tea.KeyMsg{Type: tea.KeyEnter})
		if a.popup == nil || a.popup.Kind != "compact-notes" {
			t.Fatalf("choosing notes did not open a field for them: %+v", a.popup)
		}
		a.popup.Input.Set("keep every port that answered")
		a.key(tea.KeyMsg{Type: tea.KeyEnter})
		if !a.compacting || !a.pendingAgent {
			t.Fatalf("the notes did not start a compaction that the reply goes on after: %q", a.notice)
		}
		drain(t, a)
		if len(*seen) == 0 || !strings.Contains((*seen)[0], "keep every port that answered") {
			t.Fatalf("the archivist was not given the user's notes: %d requests", len(*seen))
		}
	})

	for _, mode := range []string{"auto", "dangerous"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := full(t, "manual", func(a *App) {
				if a.dangerous = mode == "dangerous"; !a.dangerous {
					a.Config.Execution.Mode = mode
				}
			})
			if a.popup != nil || !a.compacting || !a.pendingAgent {
				t.Fatalf("the user was asked, or nothing was compacted for the reply to go on: popup %+v · %q", a.popup, a.notice)
			}
			a.cancel()
			drain(t, a)
		})
	}

	t.Run("nothing leaves the turn to itself", func(t *testing.T) {
		a, _ := full(t, "auto", func(a *App) { a.unattended = nil })
		if a.popup == nil || a.popup.Kind != "overflow" || a.compacting {
			t.Fatalf("the user was not asked: %+v · %q", a.popup, a.notice)
		}
	})
}

// TestTheThresholdAsksInEveryMode leaves a compaction there is still room without to the setting for compaction.
func TestTheThresholdAsksInEveryMode(t *testing.T) {
	for _, mode := range []string{"manual", "auto", "dangerous"} {
		a := fixture(t)
		a.Config.Compact.Threshold = 0
		if a.dangerous = mode == "dangerous"; !a.dangerous {
			a.Config.Execution.Mode = mode
		}
		a.settleContext()
		if a.popup == nil || a.popup.Kind != "compact" || a.compacting {
			t.Fatalf("%s: the user was not asked: %+v · %q", mode, a.popup, a.notice)
		}
	}
}

// TestTheCompactCommandTakesNotes gives the words after /compact to the archivist, and refuses more than it takes.
func TestTheCompactCommandTakesNotes(t *testing.T) {
	a := fixture(t)
	seen := instructed(a)
	for range 4 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "evidence"}, session.Message{Role: "assistant", Content: "finding"})
	}
	a.runCommand("compact " + strings.Repeat("x", compactNotesLimit+1))
	if a.compacting || !strings.Contains(a.notice, "at most 2000 characters") {
		t.Fatalf("notes past the limit were taken: %q", a.notice)
	}
	a.runCommand("compact keep the credentials table")
	drain(t, a)
	if len(*seen) == 0 || !strings.Contains((*seen)[0], "keep the credentials table") {
		t.Fatalf("the words after the command did not reach the archivist: %d requests · %q", len(*seen), a.notice)
	}
}
