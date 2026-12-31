package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// TestTheShownCountFollowsTheConversation counts again at once when the conversation changes, and in time when only
// what surrounds it does.
func TestTheShownCountFollowsTheConversation(t *testing.T) {
	a := fixture(t)
	empty := a.chatShown()
	a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("rain ", 300)}}
	if got := a.chatShown(); got <= empty || got != a.chatUsed() {
		t.Fatalf("a new message is not counted: %d, before %d, really %d", got, empty, a.chatUsed())
	}

	a.Session.Messages[0].Content += strings.Repeat("and wind ", 300)
	if got := a.chatShown(); got != a.chatUsed() {
		t.Fatalf("a message that grew is not counted: %d, really %d", got, a.chatUsed())
	}

	a.pluginManifest.Instructions = append(a.pluginManifest.Instructions, plugin.Instruction{ID: "more", Text: strings.Repeat("measure twice ", 200)})
	a.countedAt = a.countedAt.Add(-countPause)
	if got := a.chatShown(); got != a.chatUsed() {
		t.Fatalf("new instructions are not counted in time: %d, really %d", got, a.chatUsed())
	}
}
