package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewSessionRecordsCanonicalDirectoryAndDistinctIdentity(t *testing.T) {
	directory := t.TempDir()
	alias := filepath.Join(t.TempDir(), "project")
	if err := os.Symlink(directory, alias); err != nil {
		t.Fatal(err)
	}
	t.Chdir(alias)
	before := time.Now()
	first, second := New("local-model"), New("local-model")
	if first.Directory != directory || first.Model != "local-model" || first.ID == second.ID || !evidenceID.MatchString(first.ID) || !evidenceID.MatchString(second.ID) {
		t.Fatalf("invalid new session identity: %+v", first)
	}
	if first.Created.Before(before) || !first.Created.Equal(first.Updated) || first.Draft != "" || len(first.Messages) != 0 {
		t.Fatal("new session inherited prior state")
	}
}

func TestRetainedRunReferencesRemainIsolatedAcrossClones(t *testing.T) {
	ids := []string{strings.Repeat("a", 24), strings.Repeat("b", 24), strings.Repeat("c", 24), strings.Repeat("d", 24)}
	s := Session{
		Draft: "unsent", Pins: []string{"scope"}, Facts: []string{"fact"}, Archives: []string{"original"},
		RunReferences: []string{ids[0], ids[0], "invalid"}, DeliveredRuns: []string{ids[1]}, SharedRuns: []string{ids[2]},
		Messages: []Message{{Content: "plain"}, {Evidence: &Evidence{ID: ids[3], Stats: &OutputStats{ObservedBytes: 10}}}, {Evidence: &Evidence{ID: "invalid"}}},
	}
	s.Messages[0].Checkpoint = &FileCheckpoint{ID: ids[0], Root: ids[1], Boundary: 5}
	got := s.RunIDs()
	if len(got) != len(ids) {
		t.Fatalf("retained ids lost or invalid ids accepted: %v", got)
	}
	for _, id := range ids {
		if !got[id] {
			t.Fatalf("missing retained id: %s", id)
		}
	}

	clone := s.Clone()
	clone.RunReferences[0], clone.DeliveredRuns[0], clone.SharedRuns[0] = "changed", "changed", "changed"
	clone.Pins[0], clone.Facts[0], clone.Archives[0], clone.Draft = "changed", "changed", "changed", "changed"
	clone.Messages[1].Evidence.Stats.ObservedBytes = 99
	clone.Messages[0].Checkpoint.Boundary = 99
	if s.Draft != "unsent" || s.Pins[0] != "scope" || s.Facts[0] != "fact" || s.Archives[0] != "original" || len(s.RunIDs()) != 4 || s.Messages[1].Evidence.Stats.ObservedBytes != 10 {
		t.Fatal("branch mutation changed original session")
	}
	if s.Messages[0].Checkpoint.Boundary != 5 {
		t.Fatal("branch mutation changed the original checkpoint")
	}
}

// TestACallIsSavedWithItsMessage keeps a call and the id its result answers through a save, and shares neither
// with a clone.
func TestACallIsSavedWithItsMessage(t *testing.T) {
	s := Session{Messages: []Message{
		{Role: "assistant", Content: "look", Call: &Call{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{"key":"alpha"}`)}},
		{Role: "notice", Content: "found", Call: &Call{ID: "call_1", Name: "lookup"}},
		{Role: "assistant", Content: "done"},
	}}
	data, err := json.Marshal(s)
	if err != nil || strings.Count(string(data), `"call"`) != 2 || strings.Count(string(data), `"arguments"`) != 1 {
		t.Fatalf("saved as %s: %v", data, err)
	}
	var loaded Session
	if err := json.Unmarshal(data, &loaded); err != nil || !reflect.DeepEqual(loaded.Messages, s.Messages) {
		t.Fatalf("loaded as %+v: %v", loaded.Messages, err)
	}

	clone := s.Clone()
	clone.Messages[0].Call.Name, clone.Messages[0].Call.Arguments[2] = "other", 'x'
	if call := s.Messages[0].Call; call.Name != "lookup" || string(call.Arguments) != `{"key":"alpha"}` {
		t.Fatalf("a change to the clone reached the original: %+v", call)
	}
}

// TestAnswerGoesToAnOpenCallOnly gives an id to the first answer of a call that is part of the conversation.
func TestAnswerGoesToAnOpenCallOnly(t *testing.T) {
	call := Call{ID: "one", Name: "look"}
	s := Session{Messages: []Message{{Role: "assistant", Call: &call}, {Role: "notice", Content: "other news"}}}
	for _, asked := range []Call{{}, {ID: "gone"}, call, call} {
		s.Answer(asked, Message{Role: "notice", Content: "told"})
	}
	for i, m := range s.Messages[2:] {
		if answers := m.Call != nil; answers != (i == 2) || answers && m.Call.ID != "one" {
			t.Fatalf("answer %d: %+v", i, m.Call)
		}
	}
}

// TestANoticeAnswersTheLastCallWhileItIsOpen skips news in between, and stops at an answer, a prompt or an answer
// without a call.
func TestANoticeAnswersTheLastCallWhileItIsOpen(t *testing.T) {
	asked, news := Message{Role: "assistant", Call: &Call{ID: "one"}}, Message{Role: "notice", Content: "news"}
	for name, test := range map[string]struct {
		before []Message
		open   bool
	}{
		"directly":        {[]Message{asked}, true},
		"after news":      {[]Message{asked, news, news}, true},
		"answered":        {[]Message{asked, {Role: "notice", Call: &Call{ID: "one"}}, news}, false},
		"after a prompt":  {[]Message{asked, {Role: "user", Content: "next"}}, false},
		"after an answer": {[]Message{asked, news, {Role: "assistant", Content: "done"}}, false},
	} {
		s := Session{Messages: test.before}
		s.Add(Message{Role: "notice", Content: "told"})
		if last := s.Messages[len(s.Messages)-1]; (last.Call != nil) != test.open {
			t.Errorf("%s: %+v", name, last.Call)
		}
	}
}
