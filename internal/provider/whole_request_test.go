package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// unreplaying is a package provider that is given earlier calls as text.
type unreplaying struct{ Adapter }

func (unreplaying) Replays() bool { return false }

// keeping is a package provider that keeps the request it is given, as a package reads it.
type keeping struct {
	Adapter
	sent *[]byte
}

func (keeping) Replays() bool { return true }

func (k keeping) Chat(_ context.Context, request ollama.Request, _ func(ollama.Response)) (ollama.Response, error) {
	*k.sent, _ = json.Marshal(request)
	return ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "ready"}}, nil
}

// told is a private value as a package gives it, with what the assistant is told of it.
func told(name, value, instructions string) variables.Snapshot {
	values, err := variables.Provided([]variables.Entry{{Name: name, Value: value}}, instructions, &variables.Hidden{})
	if err != nil {
		panic(err)
	}
	return values
}

// recordedRequest is one request with everything set that can stand in a system message.
func recordedRequest() (config.Config, variables.Snapshot, ollama.Request) {
	c := config.Default()
	s := session.New("recorded-model")
	s.Pins, s.Facts = []string{"the port is 8080"}, []string{"the user corrected the path"}
	s.Summary = `{"goal":"list the files of private.example"}`
	s.Messages = []session.Message{{Role: "user", Content: "look at private.example"}}
	return c, told("HOST", "private.example", "the only private value is wraith::HOST, for private.example"), ollama.Request{
		Model: s.Model, Offers: offers(nil), PrivateInventory: true, Directory: "/work",
		Messages: contextual.Messages(s, contextual.Prompt{Sections: []string{"what private.example is for"}, Provider: "answer in short sentences", User: "prefer make over scripts"}), Options: ollama.Options{Predict: 2048, Context: 32768},
	}
}

// recordedTools is what packages offer in the recorded requests.
func recordedTools(t *testing.T) *modeltool.Catalog {
	t.Helper()
	catalog, err := modeltool.NewCatalog([]modeltool.Definition{{Name: "lookup", Description: "find a value", Parameters: json.RawMessage(`{"type":"object","properties":{"key":{"type":"string"}},"required":["key"]}`)}})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

// recorded compares what is sent with its file in testdata/requests/whole.
func recorded(t *testing.T, name, got string) {
	t.Helper()
	if strings.Contains(got, "private.example") {
		t.Fatal("the request holds a private value")
	}

	path := filepath.Join("testdata", "requests", "whole", name)
	if *record {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want, err := os.ReadFile(path); err != nil || got != string(want) {
		t.Fatalf("the request changed (%v); it is now\n%s", err, got)
	}
}

// readable lays a prepared request out as its messages followed by its tools.
func readable(t *testing.T, request ollama.Request) string {
	t.Helper()
	var out strings.Builder
	for _, m := range request.Messages {
		out.WriteString("== " + m.Role + "\n" + strings.Replace(m.Content, contextual.System, "the text of the core", 1) + "\n")
	}
	for _, tool := range request.Tools {
		data, err := json.MarshalIndent(tool, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString("== tool\n" + string(data) + "\n")
	}
	return out.String()
}

// TestTheInstructionsOfEveryKindOfRequestAreRecorded keeps what the provider adds to a request for each way to make
// calls.
func TestTheInstructionsOfEveryKindOfRequestAreRecorded(t *testing.T) {
	for _, name := range []string{"native", "unreplayed", "text", "text-none"} {
		t.Run(name, func(t *testing.T) {
			form, rest, _ := strings.Cut(name, "-")
			c, private, request := recordedRequest()
			client := New(c)
			client.Variables = private
			request.Offers = offers(recordedTools(t))
			if rest == "none" {
				request.Offers = nil
			}
			if form != "text" {
				request.Capabilities = []string{"tools"}
			}
			if form == "unreplayed" {
				client.Profile.Kind, client.Adapter = "plugin", unreplaying{}
			}
			_, prepared, err := client.privateRequest(request)
			if err != nil {
				t.Fatal(err)
			}
			recorded(t, name+".txt", readable(t, prepared))
		})
	}

	for task, system := range map[string]string{"extract": contextual.CompactPrompt, "audit": contextual.AuditPrompt} {
		t.Run(task, func(t *testing.T) {
			c, private, _ := recordedRequest()
			client := New(c)
			client.Variables = private
			_, prepared, err := client.privateRequest(ollama.Request{Capabilities: []string{"tools"}, CompactionTask: task, Messages: []session.Message{{Role: "system", Content: system}, {Role: "user", Content: "about private.example"}}})
			if err != nil {
				t.Fatal(err)
			}
			recorded(t, task+".txt", readable(t, prepared))
		})
	}
}

// TestWhatAModelIsToldAfterAWrongCallIsRecorded keeps the message that asks for an answer again.
func TestWhatAModelIsToldAfterAWrongCallIsRecorded(t *testing.T) {
	for name, answer := range map[string]string{
		"text-wrong-intent":   `{"command":"ls private.example","reason":"look"}`,
		"text-wrong-tool":     `{"tool":"extension","name":"lookup","arguments":{"key":"a"}}`,
		"text-wrong-values":   "```wraith-tool\n" + `{"tool":"extension","name":"lookup","arguments":{"key":1}}` + "\n```",
		"native-wrong-intent": `{"command":"ls private.example","reason":"look"}`,
		"native-wrong-tool":   `{"tool":"extension","name":"lookup","arguments":{"key":"a"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			c, private, request := recordedRequest()
			client := New(c)
			client.Variables, request.Offers = private, offers(recordedTools(t))
			if strings.HasPrefix(name, "native") {
				request.Capabilities = []string{"tools"}
			}
			last := ""
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				var body ollama.Request
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					return nil, err
				}
				content := "ready"
				if last == "" {
					content = answer
				}
				last = body.Messages[len(body.Messages)-1].Content
				data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
				return response(string(data)), nil
			})
			if _, err := client.ChatWithRepair(t.Context(), request, nil); err != nil {
				t.Fatal(err)
			}
			recorded(t, name+".txt", last+"\n")
		})
	}
}

// TestTheWholeRequestOfEveryProviderIsRecorded keeps the bytes each kind of provider is sent, and what an
// openai-compatible server is sent after it refused tools. the system text is recorded once, by its form.
func TestTheWholeRequestOfEveryProviderIsRecorded(t *testing.T) {
	for _, name := range []string{"ollama", "openai", "openai-refused", "anthropic", "chatgpt", "claude", "plugin"} {
		t.Run(name, func(t *testing.T) {
			c, private, request := recordedRequest()
			kind, _, refuses := strings.Cut(name, "-")
			client := signedIn(t)
			if c.Provider = kind; kind == "plugin" {
				c.Provider = "ollama"
			}
			if kind != "chatgpt" {
				client = New(c)
				client.Profile.APIKey = "recorded-key"
			}
			client.Variables, request.Offers = private, offers(recordedTools(t))
			request.Capabilities = []string{"tools"}

			var sent []byte
			client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				sent, _ = io.ReadAll(r.Body)
				answer := response("")
				if refuses && bytes.Contains(sent, []byte(`"tools"`)) {
					answer = response(`{"error":{"message":"this model does not support tools"}}`)
					answer.StatusCode = http.StatusBadRequest
				}
				return answer, nil
			})
			dir := t.TempDir()
			client.Profile.Command = []string{"sh", "-c", `cat > "$0/input"; while [ "$#" -gt 0 ]; do [ "$1" = --system-prompt-file ] && cat "$2" > "$0/system"; shift; done`, dir}
			if refuses {
				client.Profile.BaseURL = "http://refuses.invalid"
				t.Cleanup(func() { withoutTools.Delete(client.toolless(request.Model)) })
			}
			if kind == "plugin" {
				client.Profile.Kind, client.Adapter = "plugin", keeping{sent: &sent}
			}
			_, _ = client.ChatWithRepair(t.Context(), request, nil)

			_, prepared, err := client.privateRequest(request)
			if err != nil {
				t.Fatal(err)
			}
			system := prepared.Messages[0].Content
			if kind == "claude" {
				written, _ := os.ReadFile(filepath.Join(dir, "system"))
				input, _ := os.ReadFile(filepath.Join(dir, "input"))
				if string(written) != system {
					t.Fatalf("claude is told something else:\n%s", written)
				}
				recorded(t, name+".txt", string(input)+"\n")
				return
			}
			var encoded bytes.Buffer
			encoder := json.NewEncoder(&encoded)
			encoder.SetEscapeHTML(kind != "chatgpt")
			_ = encoder.Encode(system)
			text := bytes.TrimSpace(encoded.Bytes())
			if bytes.Count(sent, text) != 1 {
				t.Fatalf("the system text is not sent once:\n%s", sent)
			}
			var body bytes.Buffer
			if err := json.Indent(&body, bytes.Replace(sent, text, []byte(`"the system text"`), 1), "", "  "); err != nil {
				t.Fatal(err)
			}
			recorded(t, name+".json", body.String()+"\n")
		})
	}
}
