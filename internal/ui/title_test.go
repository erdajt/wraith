package ui

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestAConversationIsNamedByTheModel keeps the user's first words as the title until the model names the
// conversation, asks again while there is nothing to name, and leaves a title that was written alone.
func TestAConversationIsNamedByTheModel(t *testing.T) {
	a := fixture(t)
	a.Session.Named = false
	var asked atomic.Int32
	seen := replies(a, func(all string) string {
		if !strings.Contains(all, titleTask) {
			return "an answer"
		}
		if asked.Add(1) == 1 {
			return "none"
		}
		return "\"TLS scan of the lab hosts.\"\nsecond line"
	})
	say := func(text string) {
		t.Helper()
		replied := len(a.Session.Messages) + 2
		a.Prompt.Set(text)
		a.submit()
		pump(t, a, "the reply", func() bool { return len(a.Session.Messages) == replied && !a.busy && a.titling == "" })
	}
	say("hi")
	if a.Session.Title != "hi" || a.Session.Named {
		t.Fatalf("a greeting was given a title of its own: %q", a.Session.Title)
	}
	say("scan the lab hosts for weak tls")
	if a.Session.Title != "TLS scan of the lab hosts" || !a.Session.Named {
		t.Fatalf("the model's title was not taken: %q", a.Session.Title)
	}
	if saved, err := a.Store.Load(a.Session.ID); err != nil || saved.Title != a.Session.Title || !saved.Named {
		t.Fatalf("the title was not saved: %+v %v", saved.Title, err)
	}
	if last := (*seen)[len(*seen)-1]; !strings.Contains(last, "user: hi") || !strings.Contains(last, "assistant: an answer") || !strings.Contains(last, "user: scan the lab hosts") {
		t.Fatalf("the model was not shown what was said: %q", last)
	}
	say("and the mail hosts")
	if asked.Load() != 2 {
		t.Fatalf("a conversation that has its title was named again: %d", asked.Load())
	}
}

// TestTitleAttemptsAreCountedForEachConversation asks about a new conversation after another used its attempts.
func TestTitleAttemptsAreCountedForEachConversation(t *testing.T) {
	a := fixture(t)
	a.Session.Named = false
	var asked atomic.Int32
	replies(a, func(all string) string {
		if strings.Contains(all, titleTask) {
			asked.Add(1)
			return "none"
		}
		return "an answer"
	})
	say := func() {
		t.Helper()
		replied := len(a.Session.Messages) + 2
		a.Prompt.Set("hi")
		a.submit()
		pump(t, a, "the reply", func() bool { return len(a.Session.Messages) == replied && !a.busy && a.titling == "" })
	}
	for range titleAttempts + 1 {
		say()
	}
	if asked.Load() != titleAttempts {
		t.Fatalf("one conversation was asked about %d times", asked.Load())
	}
	a.Session = session.New("test-model")
	say()
	if asked.Load() != titleAttempts+1 {
		t.Fatalf("the next conversation was not asked about: %d", asked.Load())
	}
	a.Config.Titles = false
	a.Session = session.New("test-model")
	say()
	if asked.Load() != titleAttempts+1 {
		t.Fatal("a title was asked for with titles off")
	}
}

func TestTitleFrom(t *testing.T) {
	for reply, want := range map[string]string{
		"":                                 "",
		"none":                             "",
		" None. ":                          "",
		"**weak tls on lab hosts**":        "weak tls on lab hosts",
		"`reverse the firmware loader`\nx": "reverse the firmware loader",
		strings.Repeat("long ", 30):        strings.TrimSpace(strings.Repeat("long ", 12)),
	} {
		if got := titleFrom(reply); got != want {
			t.Errorf("%q: %q", reply, got)
		}
	}
}

// TestATitleIsOneLine keeps a prompt of several lines from giving the conversation a title with a line break,
// which a region that shows the title cannot hold, and hides a private value before it is cut.
func TestATitleIsOneLine(t *testing.T) {
	a := fixture(t)
	secret := strings.Repeat("private", 20)
	private(a, "TARGET="+secret)
	a.queued = []string{"look at " + secret}
	waiting := session.New(a.Session.Model)
	a.takeQueued(&waiting)
	if a.queued = nil; waiting.Title != "look at wraith::TARGET" {
		t.Fatalf("a title holds a part of a private value: %q", waiting.Title)
	}
	if first, _, _ := a.promptCandidate(-1, "look at "+secret); first.Title != "look at wraith::TARGET" {
		t.Fatalf("the title of a first prompt holds a part of a private value: %q", first.Title)
	}
	a.Session.Named = false
	if a.finishTitle(titleMsg{owner: a.conversation, id: a.Session.ID, reply: "Look at " + secret}); a.Session.Title != "Look at wraith::TARGET" {
		t.Fatalf("a title of the model holds a part of a private value: %q", a.Session.Title)
	}
	a.Session.Title = "fix this:\n\tpanic: nil map"
	if got := firstWords("fix this:\n\tpanic: nil map"); got != "fix this: panic: nil map" {
		t.Fatalf("the first words kept their break: %q", got)
	}
	if got := a.statusSnapshot()["title"]; got != "fix this: panic: nil map" {
		t.Fatalf("an extension is told a title with a break: %q", got)
	}
}
