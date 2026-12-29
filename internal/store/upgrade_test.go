package store

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// saveFirst writes a conversation the way the first format did and returns the bytes of its file.
func saveFirst(t *testing.T, s Store, v session.Session) []byte {
	t.Helper()
	v.Version = 1
	path := filepath.Join(s.Root, "sessions", v.ID+".json.gz")
	if err := compressed(path, v); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// earlier is a conversation of the first format, with clear requests and ones that have to stay text.
func earlier() session.Session {
	block := func(marker, body string) string { return "```" + marker + "\n" + body + "\n```" }
	say := func(content string) session.Message { return session.Message{Role: "assistant", Content: content} }
	result := session.Evidence{ID: strings.Repeat("a", 24), Kind: "result", Command: "ls", Status: "completed", Output: "one"}.Message()

	v := session.New("local")
	v.SharedRuns = []string{strings.Repeat("a", 24)}
	v.Messages = []session.Message{
		{Role: "user", Content: "a user may write " + block("wraith-run", `{"command":"no","reason":"no"}`)},
		say("listing.\n\n" + block("wraith-run", `{"command":"ls","reason":"look"}`)), result,
		say(block("wraith-tool", `{"tool":"poll","id":"`+strings.Repeat("a", 24)+`","offset":4}`)), result,
		say("never answered\n\n" + block("wraith-run", `{"command":"true","reason":"check"}`) + "\nafter"),
		{Role: "user", Content: "go on"},
		say(block("wraith-run", `{"command":"a","reason":"a"}`) + "\n" + block("wraith-run", `{"command":"b","reason":"b"}`)), result,
		say(block("wraith-run", `{"command":`)), result,
		say("an example:\n\n````text\n" + block("wraith-run", `{"command":"id","reason":"look"}`) + "\n````"), result,
		say("plain words about wraith-run"),
	}
	return v
}

// TestEarlierConversationsGetTheirCallsOutOfTheText converts what is clear, leaves the rest, and loses nothing.
func TestEarlierConversationsGetTheirCallsOutOfTheText(t *testing.T) {
	s := Store{Root: t.TempDir()}
	written := earlier()
	saveFirst(t, s, written)
	got, err := s.Load(written.ID)
	if err != nil || got.Version != session.Format || len(got.Messages) != len(written.Messages) {
		t.Fatalf("version %d, %d messages: %v", got.Version, len(got.Messages), err)
	}

	calls := map[int]string{1: `request_command {"command":"ls","reason":"look"} listing.`, 3: `task_output {"id":"aaaaaaaaaaaaaaaaaaaaaaaa","offset":4} `, 5: "request_command {\"command\":\"true\",\"reason\":\"check\"} "}
	for i, m := range got.Messages {
		want, clear := calls[i]
		if m.Role == "assistant" && !clear && (m.Call != nil || m.Content != written.Messages[i].Content) {
			t.Fatalf("message %d is unclear and was changed: %+v", i, m)
		}
		if !clear {
			continue
		}
		if m.Call == nil || strings.Contains(m.Content, "wraith-") || !strings.HasPrefix(m.Call.Name+" "+string(m.Call.Arguments)+" "+m.Content, want) {
			t.Fatalf("message %d: %+v", i, m)
		}
		answer := got.Messages[i+1]
		if answered := answer.Notice(); answered != (answer.Call != nil) || answered && answer.Call.ID != m.Call.ID {
			t.Fatalf("the message after %d names %+v", i, answer.Call)
		}
		if !reflect.DeepEqual(answer.Evidence, written.Messages[i+1].Evidence) || answer.Content != written.Messages[i+1].Content {
			t.Fatalf("the result after %d changed", i)
		}
	}

	again, err := s.Load(written.ID)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("a second load differs: %v", err)
	}
}

// TestTheEarlierFileIsKeptUntilTheConversationIsForgotten copies the file before its first save in today's format,
// never writes over a copy, and removes the copies with the conversation.
func TestTheEarlierFileIsKeptUntilTheConversationIsForgotten(t *testing.T) {
	s := Store{Root: t.TempDir()}
	v := earlier()
	kept := func(name string) []byte {
		data, _ := os.ReadFile(filepath.Join(s.Root, "sessions", "v1", name))
		return data
	}
	resave := func() {
		t.Helper()
		loaded, err := s.Load(v.ID)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := s.Save(loaded); err != nil {
				t.Fatal(err)
			}
		}
	}

	first := saveFirst(t, s, v)
	resave()
	if !bytes.Equal(kept(v.ID+".json.gz"), first) {
		t.Fatal("the first file was not kept as it was")
	}
	v.Title = "saved by an older build again"
	second := saveFirst(t, s, v)
	resave()
	if !bytes.Equal(kept(v.ID+".json.gz"), first) || !bytes.Equal(kept(v.ID+"-2.json.gz"), second) {
		t.Fatal("a second file took the place of the first, or was not kept")
	}
	if listed, err := s.List(); err != nil || len(listed) != 1 {
		t.Fatalf("copies are listed as conversations: %d, %v", len(listed), err)
	}

	if err := s.Forget(v.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Root, "sessions", "*", "*.json.gz")); len(left) != 0 {
		t.Fatalf("a forgotten conversation is still on disk: %v", left)
	}
}

// TestASaveFailsWhenTheEarlierFileCannotBeKept leaves the earlier file in place rather than losing it.
func TestASaveFailsWhenTheEarlierFileCannotBeKept(t *testing.T) {
	s := Store{Root: t.TempDir()}
	v := earlier()
	first := saveFirst(t, s, v)
	loaded, err := s.Load(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Root, "sessions", "v1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(loaded); err == nil || !strings.Contains(err.Error(), "keep the original") {
		t.Fatalf("the save went on without a copy: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(s.Root, "sessions", v.ID+".json.gz")); !bytes.Equal(data, first) {
		t.Fatal("the earlier file was replaced")
	}
}

// TestAnEarlierArchiveIsReadWithoutBeingRewritten converts an archive in memory only.
func TestAnEarlierArchiveIsReadWithoutBeingRewritten(t *testing.T) {
	s := Store{Root: t.TempDir()}
	v := earlier()
	v.Version = 1
	name := v.ID + "-" + session.ID() + ".json.gz"
	path := filepath.Join(s.Root, "archives", name)
	if err := compressed(path, v); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	read, err := s.ReadArchive(name)
	if err != nil || read.Messages[1].Call == nil {
		t.Fatalf("the archive was not converted: %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("reading an archive rewrote it")
	}
}
