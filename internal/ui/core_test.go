package ui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// coreApp has no feature registered: no tool, no gate, nothing the assistant is told of and nothing asked before a turn.
// it answers every request with what reply says, and keeps what was sent.
// an empty reply is a server that cannot be reached.
func coreApp(t *testing.T, reply func(asked string) string) (*App, *[]string) {
	t.Helper()
	a := fixture(t)
	a.tools, a.gates, a.returns, a.sections, a.begin, a.unattended = nil, nil, nil, nil, nil, nil
	sent := &[]string{}
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		*sent = append(*sent, string(body))
		text := reply(string(body))
		if text == "" {
			return nil, errors.New("no route")
		}
		content, _ := json.Marshal(text)
		return response(`{"done":true,"done_reason":"stop","message":{"role":"assistant","content":` + string(content) + `}}`), nil
	})
	return a, sent
}

// TestTheCoreTalksWithoutAnyFeature sends the words of the user with general instructions alone, and keeps the answer.
func TestTheCoreTalksWithoutAnyFeature(t *testing.T) {
	a, sent := coreApp(t, func(string) string { return "hello yourself" })
	a.Prompt.Set("hello")
	a.submit()
	drain(t, a)

	if len(*sent) != 1 || !strings.Contains((*sent)[0], "hello") {
		t.Fatalf("%d requests · %q", len(*sent), a.notice)
	}
	for _, feature := range []string{`"tools"`, "wraith-tool", "wraith-run", "request_command", "approv", "execution"} {
		if strings.Contains((*sent)[0], feature) {
			t.Fatalf("the core speaks of %s: %s", feature, (*sent)[0])
		}
	}
	saved, err := a.Store.LoadDirectory(a.Session.ID, a.Directory)
	if err != nil || len(saved.Messages) != 2 || saved.Messages[1].Content != "hello yourself" {
		t.Fatalf("saved %+v, %v", saved.Messages, err)
	}
}

// TestTheCoreRunsAConversationBesideTheScreen ends it by itself, and tells the user of one that got no answer.
func TestTheCoreRunsAConversationBesideTheScreen(t *testing.T) {
	a, _ := coreApp(t, func(asked string) string {
		if strings.Contains(asked, "lose the way") {
			return ""
		}
		return "found it"
	})
	for _, prompt := range []string{"look for it", "lose the way"} {
		c, _, err := a.startConversation(conversationSpec{Prompt: prompt}, nil)
		if err != nil {
			t.Fatal(err)
		}
		pump(t, a, "the conversation to end", func() bool { return len(a.background) == 0 })
		saved, err := a.Store.LoadDirectory(c.Session.ID, a.Directory)
		if err != nil || len(saved.Messages) == 0 || saved.Messages[0].Content != prompt {
			t.Fatalf("saved %+v, %v", saved.Messages, err)
		}
		if last := saved.Messages[len(saved.Messages)-1]; prompt == "look for it" && last.Content != "found it" {
			t.Fatalf("the answer is not kept: %+v", last)
		}
		if prompt == "lose the way" && !strings.Contains(a.notice, "ended: ollama") {
			t.Fatalf("the user was not told: %q", a.notice)
		}
	}
}

// TestTheCoreCompacts replaces the older turns with a memory.
func TestTheCoreCompacts(t *testing.T) {
	a, _ := coreApp(t, func(string) string { return `{"summary":"on it","facts":["the port is 8080"],"missing":[]}` })
	for range 4 {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "look"}, session.Message{Role: "assistant", Content: "it is the same"})
	}
	a.runCommand("compact")
	drain(t, a)
	if a.Session.Summary != "on it" || len(a.Session.Messages) != 4 || len(a.Session.Archives) != 1 {
		t.Fatalf("%q, %d messages, %d archives · %q", a.Session.Summary, len(a.Session.Messages), len(a.Session.Archives), a.notice)
	}
}

// TestTheCoreLeavesABlockAsText runs nothing and corrects nothing where no tool is offered.
func TestTheCoreLeavesABlockAsText(t *testing.T) {
	block := "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"true\",\"reason\":\"r\"}}\n```"
	a, sent := coreApp(t, func(string) string { return block })
	a.Prompt.Set("run it")
	a.submit()
	drain(t, a)
	if m := a.Session.Messages; len(*sent) != 1 || len(m) != 2 || strings.TrimSpace(m[1].Content) != block || m[1].Call != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("%d requests, %+v · %q", len(*sent), m, a.notice)
	}
}

// TestAnEndOnScreenIsNotToldTwice leaves what went wrong as the conversation itself says it.
func TestAnEndOnScreenIsNotToldTwice(t *testing.T) {
	a, _ := coreApp(t, func(string) string { return "" })
	c, _, err := a.startConversation(conversationSpec{Prompt: "lose the way", Label: "scout"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.watch(c.Session.ID)
	pump(t, a, "the conversation to end", func() bool { return c.ended })
	if a.conversation != c || !strings.Contains(a.notice, "no route") || strings.Contains(a.notice, "scout") {
		t.Fatalf("got %q", a.notice)
	}
}
