package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

var record = flag.Bool("record", false, "write the requests in testdata/requests anew")

// recordedConversation holds every way a call and its answer are found in saved conversations.
func recordedConversation() session.Session {
	id := func(digit string) string { return strings.Repeat(digit, 24) }
	block := func(marker, body string) string { return "```" + marker + "\n" + body + "\n```" }
	say := func(role, content string) session.Message { return session.Message{Role: role, Content: content} }

	s := session.New("recorded-model")
	s.Messages = []session.Message{
		say("user", "look at host private.example"),
		say("assistant", "I will list the files.\n\n"+block("wraith-run", `{"title":"list files","command":"ls -la","reason":"see what is there"}`)),
		session.Evidence{ID: id("a"), Kind: "result", Command: "ls -la", Status: "completed", Output: "one\ntwo\n"}.Message(),
		say("assistant", block("wraith-run", `{"command":"ping -c1 private.example","reason":"see whether it answers","background":true}`)),
		session.Evidence{ID: id("b"), Kind: "started", Command: "ping -c1 private.example", Status: "running"}.Message(),
		session.Evidence{ID: id("b"), Kind: "finished", Command: "ping -c1 private.example", Status: "failed", ExitCode: 1}.Message(),
		say("assistant", "Now the tool.\n"+block("wraith-tool", `{"tool":"extension","name":"lookup","arguments":{"key":"private.example","count":2}}`)),
		session.Evidence{ID: id("c"), Kind: "reply", Tool: "lookup", Command: `lookup {"key":"private.example","count":2}`, Status: "completed", Output: "found private.example"}.Message(),
		say("assistant", block("wraith-tool", `{"tool":"extension","name":"removed_tool","arguments":{}}`)),
		session.Evidence{ID: id("d"), Kind: "reply", Tool: "removed_tool", Command: `removed_tool {}`, Error: "no such tool"}.Message(),
		say("assistant", block("wraith-tool", `{"tool":"poll","id":"`+id("b")+`","offset":4}`)),
		session.Evidence{ID: id("b"), Kind: "result", Command: "ping -c1 private.example", Hidden: true, Status: "failed", ExitCode: 1}.Message(),
		say("assistant", block("wraith-tool", `{"tool":"output","id":"`+id("b")+`","pattern":"bytes from"}`)),
		{Role: "user", Content: "command result\nno line matches", Evidence: &session.Evidence{ID: id("b"), Kind: "result", Command: "ping -c1 private.example", Status: "failed", ExitCode: 1, Output: "no line matches"}},
		say("assistant", "Building.\n\n"+block("wraith-run", `{"command":"make","reason":"build it","notify":true}`)+"\n\nI will wait for the build."),
		session.Evidence{ID: id("e"), Kind: "started", Command: "make", Status: "running"}.Message(),
		say("assistant", "This is only an example:\n\n"+block("sh", "echo hello")),
		say("user", "do it"),
		say("assistant", "Asking.\n\n"+block("wraith-run", `{"command":"rm old.txt","reason":"tidy up"}`)),
		{Role: "notice", Content: "the user declined this request; it was not run"},
		say("assistant", "This one was never answered.\n\n"+block("wraith-run", `{"command":"true","reason":"check"}`)),
		say("user", "go on"),
		say("assistant", "Two at once:\n"+block("wraith-run", `{"command":"true","reason":"a"}`)+"\n"+block("wraith-run", `{"command":"false","reason":"b"}`)),
		{Role: "notice", Content: "request one command at a time"},
		say("assistant", block("wraith-run", `{"command":"ssh <host>","reason":"sign in"}`)),
		{Role: "notice", Content: "the request did not run"},
		{Role: "assistant", Content: "Writing it.\n\n```wraith-run\n{\"command\":\"touch new", Interrupted: true},
		say("user", "try again"),
		{Role: "assistant", Content: "Done.", Thinking: "kept private"},
		say("user", "thanks"),
	}
	return s
}

// moved is what differs for a model without native calls when a call is kept beside its text: the block stands
// last, after an empty line.
var moved = strings.NewReplacer(
	`Now the tool.\n`, `Now the tool.\n\n`,
	`Building.\n\n`+"```"+`wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"make\",\"notify\":true,\"reason\":\"build it\"}}\n`+"```"+`\n\nI will wait for the build.`,
	`Building.\n\n\nI will wait for the build.\n\n`+"```"+`wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"make\",\"notify\":true,\"reason\":\"build it\"}}\n`+"```"+`\n`,
)

// TestEveryProviderIsSentTheRecordedConversation keeps what each provider is sent for one conversation. only the
// conversation is recorded: the system message and the tools change with the packages that write them. the ids of
// native calls are positions in the conversation, so a build that names calls otherwise records them anew.
func TestEveryProviderIsSentTheRecordedConversation(t *testing.T) {
	parameters := json.RawMessage(`{"type":"object","properties":{"key":{"type":"string"},"count":{"type":"integer"},"id":{"type":"string"},"offset":{"type":"integer"},"pattern":{"type":"string"}}}`)
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{
		{Name: "lookup", Description: "find a value", Parameters: parameters},
		{Name: "task_output", Description: "read the output of a job", Parameters: parameters},
		{Name: "task_search", Description: "search the output of a job", Parameters: parameters},
	})
	if err != nil {
		t.Fatal(err)
	}
	written, saved := recordedConversation(), recordedConversation()
	for i := range saved.Messages {
		if m := &saved.Messages[i]; m.Role == "assistant" {
			if m.Content, m.Call = contextual.Lift(m.Content); m.Call != nil {
				m.Call.ID = "call_" + strconv.Itoa(i+1)
				if saved.Messages[i+1].Notice() {
					saved.Messages[i+1].Call = &session.Call{ID: m.Call.ID, Name: m.Call.Name}
				}
			}
		}
	}
	for _, name := range []string{"ollama", "openai", "anthropic", "chatgpt", "claude"} {
		for _, protocol := range []string{"native", "text"} {
			if name == "claude" && protocol == "native" || (name == "anthropic" || name == "chatgpt") && protocol == "text" {
				continue
			}
			t.Run(name+"/"+protocol, func(t *testing.T) {
				client := signedIn(t)
				c := config.Default()
				if c.Provider = name; name != "chatgpt" {
					client = New(c)
					client.Profile.APIKey = "recorded-key"
				}
				var capabilities []string
				if protocol == "native" {
					capabilities = []string{"tools"}
				} else if name == "openai" {
					client.Profile.BaseURL = "http://recorded.invalid"
					withoutTools.Store(client.Profile.BaseURL+"\x00recorded-model", true)
				}
				client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "HOST", Value: "private.example"}}, nil)

				sentFor := func(s session.Session) []byte {
					var sent []byte
					client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
						sent, _ = io.ReadAll(r.Body)
						return response(""), nil
					})
					input := filepath.Join(t.TempDir(), "input")
					client.Profile.Command = []string{"sh", "-c", `cat > "$0"`, input}
					_, _ = client.Chat(t.Context(), ollama.Request{Model: s.Model, Capabilities: capabilities, Offers: offers(catalog), RunIDs: s.RunIDs(), Messages: contextual.Messages(s, contextual.Prompt{})}, nil)
					if name == "claude" {
						sent, _ = os.ReadFile(input)
					}

					got := conversationOf(t, name, sent)
					if bytes.Contains(got, []byte("private.example")) || bytes.Contains(got, []byte("kept private")) {
						t.Fatal("the request holds a private value or earlier thinking")
					}
					return got
				}

				got := sentFor(written)
				path := filepath.Join("testdata", "requests", name+"-"+protocol+".json")
				if *record {
					if err := os.WriteFile(path, got, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("the request changed; it is now\n%s", got)
				}

				if protocol == "text" || name == "claude" {
					want = []byte(moved.Replace(string(want)))
				}
				if got := sentFor(saved); !bytes.Equal(got, want) {
					t.Fatalf("a call kept beside its text is sent otherwise; the request is now\n%s", got)
				}
			})
		}
	}
}

// TestNewsBesideACallComesAfterItsAnswer because a provider takes nothing between a native call and what answers it.
func TestNewsBesideACallComesAfterItsAnswer(t *testing.T) {
	call := &session.Call{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{}`)}
	s := session.New("recorded-model")
	s.Messages = []session.Message{
		{Role: "user", Content: "look"},
		{Role: "assistant", Content: "looking", Call: call},
		{Role: "notice", Content: "the build ended"},
		{Role: "notice", Content: "found it", Call: &session.Call{ID: call.ID, Name: call.Name}},
	}
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{{Name: "lookup", Description: "find a value", Parameters: json.RawMessage(`{"type":"object"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ollama", "openai", "anthropic", "chatgpt"} {
		client := signedIn(t)
		if c := config.Default(); name != "chatgpt" {
			c.Provider = name
			client = New(c)
			client.Profile.APIKey = "recorded-key"
		}
		var sent []byte
		client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			sent, _ = io.ReadAll(r.Body)
			return response(""), nil
		})
		_, _ = client.Chat(t.Context(), ollama.Request{Model: s.Model, Capabilities: []string{"tools"}, Offers: offers(catalog), Messages: contextual.Messages(s, contextual.Prompt{})}, nil)
		got := string(conversationOf(t, name, sent))
		answer, news := strings.Index(got, "found it"), strings.Index(got, "the build ended")
		if answer < 0 || news < answer || strings.Contains(got, "wraith-tool") || !strings.Contains(got, `"name": "lookup"`) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// conversationOf returns the conversation of a request, laid out to be read, without the system message.
func conversationOf(t *testing.T, provider string, sent []byte) []byte {
	t.Helper()
	conversation := json.RawMessage(sent)
	if provider == "claude" {
		_, after, _ := strings.Cut(string(sent), "Conversation JSON:\n")
		conversation = json.RawMessage(after)
	} else {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(sent, &body); err != nil {
			t.Fatalf("no request was sent: %v", err)
		}
		conversation = body["messages"]
		if provider == "chatgpt" {
			conversation = body["input"]
		}
	}

	var messages []json.RawMessage
	if err := json.Unmarshal(conversation, &messages); err != nil || len(messages) == 0 {
		t.Fatalf("no conversation was sent: %v", err)
	}
	var first struct {
		Role string `json:"role"`
	}
	if json.Unmarshal(messages[0], &first); first.Role == "system" {
		messages = messages[1:]
	}
	out, err := json.MarshalIndent(messages, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(out, '\n')
}

// asked returns the command an answer asks for, which its text does not hold.
func asked(result ollama.Response) (*contextual.CommandRequest, error) {
	if strings.Contains(result.Message.Content, "wraith-tool") && len(result.Calls) > 0 {
		return nil, errors.New("the text still holds the request")
	}
	if len(result.Calls) == 0 {
		return nil, nil
	}
	return contextual.Command(result.Calls[0])
}

// kept is an answer as a conversation keeps it: its text and its first call.
func kept(result ollama.Response) session.Message {
	call := result.Calls[0]
	call.ID, result.Message.Call = "call_kept", &call
	return result.Message
}
