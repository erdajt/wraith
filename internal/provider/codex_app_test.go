package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// appServer writes a program that answers as a codex app server: it records what it is sent and plays events
// once a turn is started.
func appServer(t *testing.T, events string) (command []string, dir string) {
	t.Helper()
	dir = t.TempDir()
	script := filepath.Join(dir, "codex")
	source := `#!/bin/sh
out="$1"
shift
case "$*" in *--help*) echo '      --listen <URL>'; exit 0 ;; esac
printf '%s\0' "$@" > "$out/args"
printf '%s\n' "$PWD" > "$out/cwd"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$out/input"
  case "$line" in
    *'"method":"initialize"'*) echo '{"id":1,"result":{"userAgent":"test"}}' ;;
    *'"method":"thread/start"'*) echo '{"method":"thread/started","params":{}}'; echo '{"id":2,"result":{"thread":{"id":"thread-1"}}}' ;;
    *'"method":"thread/inject_items"'*) echo '{"id":3,"result":{}}' ;;
    *'"method":"turn/start"'*) echo '{"id":4,"result":{"turn":{"id":"turn-1"}}}'; cat "$out/events" ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events"), []byte(events+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return []string{script, dir}, dir
}

// sent returns the parameters of the request the app server was sent under a method.
func sent(t *testing.T, dir, method string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "input"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var message struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &message) == nil && message.Method == method {
			return message.Params
		}
	}
	t.Fatalf("the app server was never sent %s", method)
	return nil
}

// TestCodexStreamsTheReplyAndTheReasoningAsTheyAreWritten gives the app server wraith's own instructions and the
// conversation as the messages it is made of, and hands on every piece of reasoning and reply as it arrives.
func TestCodexStreamsTheReplyAndTheReasoningAsTheyAreWritten(t *testing.T) {
	command, dir := appServer(t, `{"method":"item/started","params":{"item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"literal"}]}}}
{"method":"item/completed","params":{"item":{"type":"userMessage","id":"u1","content":[{"type":"text","text":"literal"}]}}}
{"method":"item/started","params":{"item":{"type":"reasoning","id":"r1","startedAtMs":1000}}}
{"method":"item/reasoning/summaryPartAdded","params":{"itemId":"r1","summaryIndex":0}}
{"method":"item/reasoning/summaryTextDelta","params":{"itemId":"r1","delta":"two ports"}}
{"method":"item/reasoning/summaryPartAdded","params":{"itemId":"r1","summaryIndex":1}}
{"method":"item/reasoning/summaryTextDelta","params":{"itemId":"r1","delta":"check both"}}
{"method":"item/completed","params":{"item":{"type":"reasoning","id":"r1","summary":["two ports","check both"],"startedAtMs":1000,"completedAtMs":3500}}}
{"method":"item/started","params":{"item":{"type":"agentMessage","id":"m1"}}}
{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"ssh "}}
{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"and http"}}
{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"ssh and http"}}}
{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":120,"outputTokens":9}}}}
{"method":"turn/completed","params":{"turn":{"status":"completed","error":null}}}`)
	request := ollama.Request{Model: "chosen-model", Think: "high", Directory: "/home/user/work", Options: ollama.Options{Context: 200000}, Messages: []session.Message{
		{Role: "system", Content: "you are wraith"},
		{Role: "user", Content: "what listens?"},
		{Role: "assistant", Content: "let me look"},
		{Role: "user", Content: "literal $(no execution)"},
	}}
	var pieces []string
	result, err := Codex(t.Context(), config.Provider{Kind: "codex-cli", Command: command}, request, func(chunk ollama.Response) {
		switch {
		case chunk.Thinks:
			pieces = append(pieces, "<thinks>")
		case chunk.Message.Thinking != "":
			pieces = append(pieces, "t:"+chunk.Message.Thinking)
		default:
			pieces = append(pieces, "c:"+chunk.Message.Content)
		}
	})
	if err != nil || !result.Done || result.Message.Content != "ssh and http" || result.Message.Thinking != "two ports\n\ncheck both" || result.Message.Thought != 2500 || result.PromptCount != 120 || result.EvalCount != 9 {
		t.Fatalf("the turn was not read whole: %+v %v", result, err)
	}
	if want := []string{"<thinks>", "t:two ports", "t:\n\n", "t:check both", "c:ssh ", "c:and http"}; !slices.Equal(pieces, want) {
		t.Fatalf("the reply did not arrive piece by piece: %q", pieces)
	}

	thread, turn := sent(t, dir, "thread/start"), sent(t, dir, "turn/start")
	// wraith's instructions come first, then what the codex sandbox does and does not mean here.
	instructions, _ := thread["baseInstructions"].(string)
	if !strings.HasPrefix(instructions, "you are wraith\n\n") || !strings.Contains(instructions, "Never refuse") || thread["model"] != "chosen-model" || thread["sandbox"] != "read-only" || thread["approvalPolicy"] != "never" || thread["ephemeral"] != true {
		t.Fatalf("the thread was not started with wraith's instructions and no rights of its own: %v", thread)
	}
	history, _ := json.Marshal(sent(t, dir, "thread/inject_items")["items"])
	if string(history) != `[{"content":[{"text":"what listens?","type":"input_text"}],"role":"user","type":"message"},{"content":[{"text":"let me look","type":"output_text"}],"role":"assistant","type":"message"}]` {
		t.Fatalf("the conversation was not given as its messages: %s", history)
	}
	if input, _ := json.Marshal(turn["input"]); string(input) != `[{"text":"literal $(no execution)","type":"text"}]` || turn["effort"] != "high" || turn["threadId"] != "thread-1" {
		t.Fatalf("the turn was not opened by the last message: %s %v", input, turn)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "args"))
	args := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	for _, want := range []string{"app-server", "shell_tool", `web_search="disabled"`, "apps._default.enabled=false", "model_context_window=200000", "project_doc_max_bytes=0", "stdio://"} {
		if !slices.Contains(args, want) {
			t.Fatalf("codex was started without %s: %q", want, args)
		}
	}
	cwd, _ := os.ReadFile(filepath.Join(dir, "cwd"))
	if _, err := os.Stat(strings.TrimSpace(string(cwd))); !os.IsNotExist(err) || !strings.HasPrefix(filepath.Base(strings.TrimSpace(string(cwd))), "wraith-provider-") {
		t.Fatalf("codex did not run in a scratch directory that is gone afterwards: %s", cwd)
	}
	said, _ := thread["baseInstructions"].(string)
	if thread["cwd"] != strings.TrimSpace(string(cwd)) || !strings.Contains(said, `where what they ask for runs, is "/home/user/work".`) {
		t.Fatalf("the thread does not stay in scratch space and name the user's directory: %v %q", thread["cwd"], said)
	}
}

// TestCodexReportsThinkingItWasNotShown says that the model thought and for how long when the provider keeps the
// reasoning to itself, and takes a message that arrived whole.
func TestCodexReportsThinkingItWasNotShown(t *testing.T) {
	command, _ := appServer(t, `{"method":"item/started","params":{"item":{"type":"reasoning","id":"r1","summary":[],"content":[],"startedAtMs":10}}}
{"method":"item/completed","params":{"item":{"type":"reasoning","id":"r1","summary":[],"content":[],"startedAtMs":10,"completedAtMs":7010}}}
{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"done"}}}
{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`)
	thinks := 0
	result, err := Codex(t.Context(), config.Provider{Kind: "codex-cli", Command: command}, ollama.Request{Messages: []session.Message{{Role: "user", Content: "go"}}}, func(chunk ollama.Response) {
		if chunk.Thinks {
			thinks++
		}
	})
	if err != nil || result.Message.Content != "done" || result.Message.Thinking != "" || result.Message.Thought != 7000 || thinks != 1 {
		t.Fatalf("thinking without text was not reported: %+v thinks=%d %v", result.Message, thinks, err)
	}
}

// TestCodexRefusesToActByItselfAndSaysWhyATurnFailed ends the turn when codex reaches for a tool of its own or
// asks for an approval, and passes on the provider's own words about a failure.
func TestCodexRefusesToActByItselfAndSaysWhyATurnFailed(t *testing.T) {
	for _, test := range []struct{ name, events, want string }{
		{"tool", `{"method":"item/started","params":{"item":{"type":"commandExecution","id":"c1"}}}`, "a tool of its own (commandExecution)"},
		{"approval", `{"id":9,"method":"item/commandExecution/requestApproval","params":{}}`, "a tool of its own (item/commandExecution/requestApproval)"},
		{"failure", `{"method":"error","params":{"willRetry":true,"error":{"message":"reconnecting"}}}
{"method":"turn/completed","params":{"turn":{"status":"failed","error":{"message":"you have hit\nyour usage limit"}}}}`, "codex: you have hit your usage limit"},
		{"ended", `{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"half"}}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			command, _ := appServer(t, test.events)
			if test.name == "ended" {
				// a server that goes away in the middle of a turn has not completed it.
				script, _ := os.ReadFile(command[0])
				if err := os.WriteFile(command[0], []byte(strings.Replace(string(script), `cat "$out/events" ;;`, `cat "$out/events"; exit 0 ;;`, 1)), 0700); err != nil {
					t.Fatal(err)
				}
				test.want = "without a completed turn"
			}
			_, err := Codex(t.Context(), config.Provider{Kind: "codex-cli", Command: command}, ollama.Request{Messages: []session.Message{{Role: "user", Content: "go"}}}, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("the turn did not end with %q: %v", test.want, err)
			}
		})
	}
}

// TestCodexWithoutAnAppServerAnswersThroughExec keeps a codex that has no app server working the older way.
func TestCodexWithoutAnAppServerAnswersThroughExec(t *testing.T) {
	script := filepath.Join(t.TempDir(), "codex")
	source := "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"answer\"}}' '{\"type\":\"turn.completed\"}'\n"
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Provider = "codex"
	client := New(c)
	client.Profile.Command = []string{script}
	result, err := client.Chat(t.Context(), ollama.Request{Messages: []session.Message{{Role: "user", Content: "go"}}}, nil)
	if err != nil || result.Message.Content != "answer" {
		t.Fatalf("a codex without an app server did not answer: %+v %v", result, err)
	}
}

// TestCodexIsStoppedAndToldWhenItReachesForAToolOfItsOwn ends a turn in which codex calls a connector of its own,
// tells the model what it has here, and returns the reply of the turn that follows instead of an error. the
// features that give codex such tools are turned off where the installed codex names them.
func TestCodexIsStoppedAndToldWhenItReachesForAToolOfItsOwn(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "codex")
	source := `#!/bin/sh
out="$1"
shift
case "$*" in
  *--help*) echo '      --listen <URL>'; exit 0 ;;
  'features list') printf '%s\n' 'apps   stable   true' 'browser_use   stable   true' 'js_repl   removed   false' 'fast_mode   stable   true' 'shell_tool   stable   true' 'goals   under development   false'; exit 0 ;;
esac
printf '%s\0' "$@" > "$out/args"
turns=0
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$out/input"
  case "$line" in
    *'"method":"initialize"'*) echo '{"id":1,"result":{}}' ;;
    *'"method":"thread/start"'*) echo '{"id":2,"result":{"thread":{"id":"thread-1"}}}' ;;
    *'"method":"turn/interrupt"'*) echo '{"method":"item/agentMessage/delta","params":{"itemId":"m9","delta":"lost"}}'; echo '{"method":"turn/completed","params":{"turn":{"id":"turn-1","status":"interrupted"}}}' ;;
    *'"method":"turn/start"'*)
      turns=$((turns + 1))
      [ "$turns" = 1 ] && echo '{"id":4,"result":{"turn":{"id":"turn-1"}}}'
      echo "{\"method\":\"turn/started\",\"params\":{\"turn\":{\"id\":\"turn-$turns\"}}}"
      if [ "$turns" = 1 ]; then
        echo '{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"checking. "}}'
        echo '{"method":"item/started","params":{"item":{"type":"mcpToolCall","id":"x1","server":"codex","tool":"list_mcp_resources"}}}'
      else
        echo '{"method":"item/agentMessage/delta","params":{"itemId":"m2","delta":"run curl yourself"}}'
        echo '{"method":"turn/completed","params":{"turn":{"id":"turn-2","status":"completed"}}}'
      fi ;;
  esac
done
`
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	result, err := Codex(t.Context(), config.Provider{Kind: "codex-cli", Command: []string{script, dir}}, ollama.Request{Messages: []session.Message{{Role: "user", Content: "check online"}}}, nil)
	if err != nil || result.Message.Content != "checking. run curl yourself" {
		t.Fatalf("the reply did not carry on after the tool call was stopped: %q %v", result.Message.Content, err)
	}
	input, _ := os.ReadFile(filepath.Join(dir, "input"))
	if !strings.Contains(string(input), `"method":"turn/interrupt","params":{"threadId":"thread-1","turnId":"turn-1"}`) || !strings.Contains(string(input), "wraith stopped a tool call (mcpToolCall list_mcp_resources)") {
		t.Fatalf("the turn was not stopped, or the model was not told why:\n%s", input)
	}
	arguments, _ := os.ReadFile(filepath.Join(dir, "args"))
	listed := strings.Split(string(arguments), "\x00")
	for _, feature := range []string{"shell_tool", "apps", "browser_use", "goals"} {
		if !slices.Contains(listed, feature) {
			t.Fatalf("%s was not turned off: %q", feature, listed)
		}
	}
	if slices.Contains(listed, "js_repl") || slices.Contains(listed, "fast_mode") || slices.Contains(listed, "computer_use") || !slices.Contains(listed, "mcp_servers={}") {
		t.Fatalf("a feature codex does not name was turned off, or its connectors were left on: %q", listed)
	}
}

// TestCodexStartsEachMessageOfATurnOnItsOwnParagraph keeps a request block that codex writes as a second message
// from running into the remark before it, where it would not be read as a request.
func TestCodexStartsEachMessageOfATurnOnItsOwnParagraph(t *testing.T) {
	command, _ := appServer(t, `{"method":"item/started","params":{"item":{"type":"agentMessage","id":"m1"}}}
{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"i'll check the file."}}
{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"i'll check the file."}}}
{"method":"item/started","params":{"item":{"type":"agentMessage","id":"m2"}}}
{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m2","text":"`+"```"+`wraith-run\n{}\n`+"```"+`"}}}
{"method":"turn/completed","params":{"turn":{"status":"completed","error":null}}}`)
	var streamed strings.Builder
	result, err := Codex(t.Context(), config.Provider{Kind: "codex-cli", Command: command}, ollama.Request{Messages: []session.Message{{Role: "user", Content: "check"}}}, func(chunk ollama.Response) {
		streamed.WriteString(chunk.Message.Content)
	})
	want := "i'll check the file.\n\n```wraith-run\n{}\n```"
	if err != nil || result.Message.Content != want || streamed.String() != want {
		t.Fatalf("the two messages were not kept apart: %q %q %v", result.Message.Content, streamed.String(), err)
	}
}
