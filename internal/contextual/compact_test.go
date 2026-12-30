package contextual

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

type fakeChat struct {
	calls     int
	fail      bool
	truncated bool
	audit     bool
}

func (f *fakeChat) Chat(_ context.Context, r ollama.Request, _ func(ollama.Response)) (ollama.Response, error) {
	f.calls++

	if f.fail {
		return ollama.Response{}, errors.New("offline")
	}

	text := `{"summary":"lab assessment in progress","facts":["user owns the isolated lab","service listens on 10.0.0.7:8443"]}`
	if r.Messages[0].Content == AuditPrompt {
		f.audit = true
		text = `{"missing":["the first connection attempt failed with timeout"]}`
	}

	reason := "stop"
	if f.truncated {
		reason = "length"
	}
	return ollama.Response{Done: true, Reason: reason, Message: session.Message{Content: text}}, nil
}

// heard keeps what the archivist and the auditor were given.
type heard struct {
	fakeChat
	said string
}

func (h *heard) Chat(ctx context.Context, r ollama.Request, said func(ollama.Response)) (ollama.Response, error) {
	h.said += r.Messages[1].Content
	return h.fakeChat.Chat(ctx, r, said)
}

func longSession() session.Session {
	s := session.New("local")
	s.Facts = []string{"do not modify /srv/production"}
	s.Pins = []string{"scope is 10.0.0.7 only"}

	for i := 0; i < 12; i++ {
		s.Messages = append(s.Messages, session.Message{Role: "user", Content: strings.Repeat("lab evidence for 10.0.0.7:8443 and `curl --head` remains unchanged. ", 10)}, session.Message{Role: "assistant", Content: strings.Repeat("check the response and preserve the exact service configuration. ", 10)})
	}
	return s
}

func TestCompactionPreservesLedgerPinsRecentTurnsAndAudit(t *testing.T) {
	s := longSession()
	c := settled()
	f := &fakeChat{}
	got, err := Compact(context.Background(), f, s, c, Prompt{}, "", strings.Clone, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if !f.audit || f.calls < 2 {
		t.Fatal("audit was not performed")
	}

	if len(got.Messages) != 4 || got.Messages[0] != s.Messages[len(s.Messages)-4] {
		t.Fatal("recent turns changed")
	}

	if got.Pins[0] != s.Pins[0] || got.Facts[0] != s.Facts[0] {
		t.Fatal("protected context changed")
	}

	facts := strings.Join(got.Facts, "\n")
	for _, want := range []string{"10.0.0.7:8443", "`curl --head`", "timeout"} {
		if !strings.Contains(facts, want) {
			t.Fatalf("lost %q", want)
		}
	}

	if len(s.Messages) != 24 {
		t.Fatal("input was mutated")
	}
}

func TestFailedCompactionLeavesOriginal(t *testing.T) {
	for _, f := range []*fakeChat{{fail: true}, {truncated: true}} {
		s := longSession()
		got, err := Compact(context.Background(), f, s, settled(), Prompt{}, "", strings.Clone, nil, nil)
		if err == nil || len(got.Messages) != len(s.Messages) || got.Summary != "" {
			t.Fatal("failed compaction replaced context")
		}
	}
}

func TestFragmentsBoundedAndUnicodeSafe(t *testing.T) {
	text := strings.Repeat("🜏界 evidence\n", 200)
	chunks := Fragments([]session.Message{{Role: "user", Content: text}}, 200)
	if len(chunks) < 2 {
		t.Fatal("expected chunks")
	}

	var recovered strings.Builder
	for _, chunk := range chunks {
		if len(chunk) > 200 || !utf8.ValidString(chunk) {
			t.Fatal("invalid fragment")
		}
		_, content, _ := strings.Cut(strings.TrimPrefix(chunk, "\n"), "\n")
		recovered.WriteString(content)
	}

	if recovered.String() != text {
		t.Fatal("fragmentation lost source bytes")
	}
}

func TestCompactionPolicy(t *testing.T) {
	for n := 0; n < 3; n++ {
		if Decision("ask", n, true) != "ask" {
			t.Fatal("asked policy skipped confirmation")
		}
	}

	if Decision("ask", 3, true) != "compact" || Decision("auto", 0, true) != "compact" || Decision("manual", 3, true) != "none" || Decision("ask", 3, false) != "none" {
		t.Fatal("wrong compaction policy")
	}
}

func TestContextReservesOutputAndKeepsInstructions(t *testing.T) {
	s := session.New("local")
	s.Pins = []string{"retain this exact pin"}
	m := Messages(s, Prompt{User: "always use metric units"})
	if !strings.Contains(m[0].Content, "always use metric units") || !strings.Contains(m[0].Content, s.Pins[0]) {
		t.Fatal("instructions missing")
	}

	s.Messages = []session.Message{{Role: "user", Content: strings.Repeat("a", 30000)}}

	if Fits(s, settled(), Prompt{}) == nil {
		t.Fatal("overflow was accepted")
	}
}

// TestCompactionKeepsANoticeANotice tells the archivist a notice is the application's and never starts the kept turns
// at one.
func TestCompactionKeepsANoticeANotice(t *testing.T) {
	notice := session.Message{Role: "notice", Content: "command finished: exit 0"}
	if got := Fragments([]session.Message{notice, {Role: "user", Content: "go on"}}, 4096); len(got) != 1 || !strings.Contains(got[0], "message 1, role=wraith") || !strings.Contains(got[0], "message 2, role=user") {
		t.Fatalf("the fragment names a notice as %q", got)
	}

	s := longSession()
	s.Messages[len(s.Messages)-4] = notice
	c := settled()
	c.Compact.KeepTurns = 2
	got, err := Compact(context.Background(), &fakeChat{}, s, c, Prompt{}, "", strings.Clone, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first := got.Messages[0]; first.Notice() || first.Role != "user" || len(got.Messages) != 6 {
		t.Fatalf("the kept turns start at %q of %d", first.Role, len(got.Messages))
	}
}

// TestCompactionKeepsTheOpeningRequestAndNoLiteralOfANotice keeps what the user first asked for word for word through
// one compaction and the next, and takes no path or address from a sentence wraith wrote itself.
func TestCompactionKeepsTheOpeningRequestAndNoLiteralOfANotice(t *testing.T) {
	s := longSession()
	s.Messages[0] = session.Message{Role: "user", Content: "map the lab at 10.0.0.7 and keep notes"}
	s.Messages[1] = session.Message{Role: "notice", Content: "output saved to /tmp/wraith-output/abc.log"}
	c := settled()
	got, err := Compact(context.Background(), &fakeChat{}, s, c, Prompt{}, "", strings.Clone, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	goal := openingFact + "map the lab at 10.0.0.7 and keep notes"
	if !slices.Contains(got.Facts, goal) {
		t.Fatalf("the opening request was not kept: %q", got.Facts)
	}
	for _, fact := range got.Facts {
		if strings.Contains(fact, "/tmp/wraith-output") {
			t.Fatalf("a literal was taken from a notice: %q", fact)
		}
	}
	if !slices.ContainsFunc(got.Facts, func(f string) bool { return strings.HasSuffix(f, ": 10.0.0.7") }) {
		t.Fatalf("a literal of the user's was lost: %q", got.Facts)
	}

	got.Messages = append(longSession().Messages, got.Messages...)
	again, err := Compact(context.Background(), &fakeChat{}, got, c, Prompt{}, "", strings.Clone, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, fact := range again.Facts {
		if strings.HasPrefix(fact, openingFact) {
			kept++
		}
	}
	if kept != 1 || !slices.Contains(again.Facts, goal) {
		t.Fatalf("a second compaction kept %d opening requests: %q", kept, again.Facts)
	}
}

// TestCompactionKeepsWhatIsHiddenUsable keeps references whole, takes no output of an old session for the words of the
// user, and leaves the ids and arguments of a call as every other request does.
func TestCompactionKeepsWhatIsHiddenUsable(t *testing.T) {
	id := strings.Repeat("ab", 12)
	hide := strings.NewReplacer("/srv/private", "wraith::ROOT", "10.9.8.7", "wraith::HOST", "https://intern.example/base", "wraith::SITE", "tea", "wraith::DRINK_NAME", "ab", "wraith::TWO").Replace
	request := "read /srv/private/app/main.go on 10.9.8.7:8080, see https://intern.example/base/wiki?x=1&y=2#top "
	s := session.New("local")
	s.Messages = []session.Message{
		{Role: "user", Content: "output", Evidence: &session.Evidence{ID: id, Kind: "result", Command: "ls", Output: "found /opt/listed"}},
		{Role: "user", Content: request + strings.Repeat("x", goalBytes-len(hide(request))-10) + " tea"},
		{Role: "assistant", Content: "looking", Call: &session.Call{Name: "look", Arguments: []byte(`{"id":"` + id + `","at":"tea"}`)}},
	}
	for range 12 {
		s.Messages = append(s.Messages, session.Message{Role: "user", Content: strings.Repeat("look again ", 60)}, session.Message{Role: "assistant", Content: strings.Repeat("it is the same ", 60)})
	}
	chat := &heard{}
	got, err := Compact(context.Background(), chat, s, settled(), Prompt{}, "", hide, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	facts := strings.Join(got.Facts, "\n") + "\n"
	for _, want := range []string{": wraith::ROOT/app/main.go\n", ": wraith::HOST:8080", ": wraith::SITE/wiki?x=1&y=2#top\n", ": /opt/listed\n", "x …\n", openingFact + "read wraith::ROOT"} {
		if !strings.Contains(facts, want) {
			t.Errorf("no %q in %s", want, facts)
		}
	}
	for _, want := range []string{"role=wraith, part=1:\ncommand result", `"id":"` + id + `"`, `"at":"wraith::DRINK_NAME"`} {
		if !strings.Contains(chat.said, want) {
			t.Errorf("no %q in %s", want, chat.said)
		}
	}
}

// TestNoCutIsInsideAReference cuts before a reference, and goes on where nothing else is left.
func TestNoCutIsInsideAReference(t *testing.T) {
	text := strings.Repeat("é", 50) + "wraith::DB_PASS and more"
	for limit := 100; limit < 100+len("wraith::DB_PASS"); limit++ {
		if got := whole(text, limit); got != 100 {
			t.Fatalf("at %d: %q", limit, text[:got])
		}
	}
	if got := whole(text, 115); got != 115 {
		t.Fatalf("after it: %d", got)
	}
	if got := whole(text, 51); got != 50 {
		t.Fatalf("inside a character: %d", got)
	}
	if got := whole(text[100:], 9); got != 9 {
		t.Fatalf("at the start: %d", got)
	}
}
