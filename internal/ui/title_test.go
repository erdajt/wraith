package ui

import (
	"strings"
	"sync/atomic"
	"testing"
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
		pump(t, a, "the reply", func() bool { return len(a.Session.Messages) == replied && !a.busy && !a.titling })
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
