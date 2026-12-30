package contextual

import (
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestWhatEachFeatureSaysComesBeforeTheUser writes the sections, then the instructions of the provider and of the user,
// and counts them with what the request adds.
func TestWhatEachFeatureSaysComesBeforeTheUser(t *testing.T) {
	s := session.New("test")
	s.Pins = []string{"a pin"}
	p := Prompt{Sections: []string{"one", "", "two"}, Provider: "three", User: "four", Added: 1000}
	want := System + "\n\none\n\ntwo\n\nProvider instructions:\nthree\n\nPersistent user instructions:\nfour\n\nExact user-pinned context:\n- a pin"
	if got := Messages(s, p)[0].Content; got != want {
		t.Fatalf("got\n%s", got)
	}
	if used := Used(s, p); used != Estimate(Messages(s, p))+1000 {
		t.Fatalf("%d tokens", used)
	}
}

func TestContextBudgetCannotOverflowWithLargeCapacities(t *testing.T) {
	c := settled()
	c.Context = int(^uint(0) >> 1)
	c.ReplyLimit = c.Context

	if Fits(session.Session{}, c, Prompt{}) == nil {
		t.Fatal("overflow allowed an impossible output reservation")
	}

	c.ReplyLimit = 2048

	if err := Fits(session.Session{}, c, Prompt{}); err != nil {
		t.Fatal(err)
	}
}
