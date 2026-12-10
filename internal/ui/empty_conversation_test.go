package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/session"
)

// TestAConversationInWhichNothingWasSaidIsNotKept leaves an empty conversation out of the list to resume,
// takes its file away when wraith quits, and keeps one that has a message.
func TestAConversationInWhichNothingWasSaidIsNotKept(t *testing.T) {
	a := fixture(t)
	said := session.New("test-model")
	said.Directory, said.Title = a.Directory, "something said"
	said.Messages = []session.Message{{Role: "user", Content: "hello"}}
	for _, s := range []session.Session{a.Session, said} {
		if err := a.Store.Save(s); err != nil {
			t.Fatal(err)
		}
	}

	a.runCommand("resume")
	month := strings.ToLower(time.Now().Format("Jan"))
	if a.popup == nil || len(a.popup.Items) != 1 || a.popup.Items[0].Value != said.ID || !strings.HasPrefix(a.popup.Items[0].Detail, month+" ") {
		t.Fatalf("the list to resume holds more than what was said: %+v", a.popup.Items)
	}

	a.popup = nil
	if a.quit() == nil {
		t.Fatalf("an empty conversation did not quit: %q", a.notice)
	}
	if _, err := a.Store.Load(a.Session.ID); err == nil {
		t.Fatal("the empty conversation is still on disk")
	}
	if _, err := a.Store.Load(said.ID); err != nil {
		t.Fatalf("the conversation with a message was lost: %v", err)
	}
}
