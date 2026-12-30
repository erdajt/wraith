package provider

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestCLIReadsNativeEventsWithoutDuplicateText(t *testing.T) {
	events := `{"type":"stream_event","event":{"delta":{"thinking":"check"}}}
{"type":"stream_event","event":{"delta":{"text":"answer"}}}
{"type":"result","result":"answer","usage":{"input_tokens":10,"output_tokens":2},"modelUsage":{"claude-opus-5-5":{"contextWindow":1000000}}}`
	script := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\ncat <<'EVENTS'\n"+events+"\nEVENTS\n"), 0700); err != nil {
		t.Fatal(err)
	}

	result, err := cli(context.Background(), config.Provider{Kind: "claude-cli", Command: []string{script}}, ollama.Request{Model: "default", Messages: []session.Message{{Role: "user", Content: "literal $(not executed)"}}}, nil)
	if err != nil || !result.Done || result.Message.Content != "answer" || result.Message.Thinking != "check" || result.PromptCount != 10 {
		t.Fatalf("result %+v %v", result, err)
	}
	if result.Window != 1000000 {
		t.Fatalf("the context the cli reported for its model is lost: %d", result.Window)
	}
}

func TestCLICancellationStopsTheProcessGroup(t *testing.T) {
	script := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\nsleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err := cli(ctx, config.Provider{Kind: "claude-cli", Command: []string{script}}, ollama.Request{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestCLIRejectsNativeToolsAndReportedFailures(t *testing.T) {
	if err := cliEvent([]byte(`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use"}}}`), &ollama.Response{}, nil); err == nil {
		t.Fatal("native tool event ignored")
	}

	err := cliEvent([]byte(`{"type":"result","is_error":true,"result":"secret"}`), &ollama.Response{}, nil)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("cli failure exposed private output")
	}
}

func TestCLIInvocationUsesIsolatedConversationAndRestrictedTools(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "record")
	source := `#!/bin/sh
out="$1"
shift
printf '%s\n' "$PWD" > "$out/cwd"
printf '%s\0' "$@" > "$out/args"
cat > "$out/input"
previous=''
for arg do
  if [ "$previous" = '--system-prompt-file' ]; then
    cat "$arg" > "$out/system"
    stat -c '%a' "$arg" > "$out/mode"
  fi
  previous="$arg"
done
printf '%s\n' '{"type":"result","result":"ok"}'
`

	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}

	req := ollama.Request{Model: "chosen-model", Think: "high", Directory: "/home/user/work", Options: ollama.Options{Context: 1000000}, Messages: []session.Message{{Role: "system", Content: "custom instructions"}, {Role: "user", Content: "literal $(no execution)"}}}
	if _, err := cli(context.Background(), config.Provider{Kind: "claude-cli", Command: []string{script, dir}}, req, nil); err != nil {
		t.Fatal(err)
	}

	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	cwd := strings.TrimSpace(read("cwd"))
	if cwd == dir || !strings.HasPrefix(filepath.Base(cwd), "wraith-provider-") {
		t.Fatal("cli did not use isolated cwd")
	}

	if _, err := os.Stat(cwd); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary context remained on disk")
	}
	if input := read("input"); !strings.Contains(input, "not the user's working directory") || strings.Contains(input, cwd) || !strings.Contains(input, `where what they ask for runs, is "/home/user/work".`) {
		t.Fatal("the model was not told its process directory is scratch space and where the user works")
	}

	args := strings.Split(strings.TrimSuffix(read("args"), "\x00"), "\x00")
	pair := func(flag, value string) {
		t.Helper()
		index := slices.Index(args, flag)
		if index < 0 || index+1 >= len(args) || args[index+1] != value {
			t.Fatalf("missing %s %q", flag, value)
		}
	}
	pair("--model", "chosen-model")

	pair("--tools", "")
	pair("--disallowedTools", "mcp__*")
	pair("--effort", "high")
	pair("--output-format", "stream-json")
	pair("--settings", `{"showThinkingSummaries":true}`)

	if !slices.Contains(args, "--safe-mode") || read("system") != "custom instructions" || strings.TrimSpace(read("mode")) != "600" {
		t.Fatal("system context or restrictions missing")
	}

	_, payload, ok := strings.Cut(read("input"), "Conversation JSON:\n")
	var messages []session.Message
	if !ok || json.Unmarshal([]byte(payload), &messages) != nil || len(messages) != 1 || messages[0].Content != req.Messages[1].Content {
		t.Fatal("conversation input was altered")
	}
}

// TestClaudeStreamSaysWhenTheModelThinksAndForHowLong hands on the opening of a thinking block before any of its
// text, and counts the time the block took whether or not the provider shared what was thought.
func TestClaudeStreamSaysWhenTheModelThinksAndForHowLong(t *testing.T) {
	script := filepath.Join(t.TempDir(), "claude")
	events := `{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}
{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":""}}}
{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"abc"}}}
{"type":"stream_event","event":{"type":"content_block_stop","index":0}}
{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}
{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"391"}}}
{"type":"stream_event","event":{"type":"content_block_stop","index":1}}
{"type":"result","result":"391","usage":{"input_tokens":4,"output_tokens":2}}`
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\ncat <<'EVENTS'\n"+events+"\nEVENTS\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var pieces []string
	result, err := cli(context.Background(), config.Provider{Kind: "claude-cli", Command: []string{script}}, ollama.Request{Messages: []session.Message{{Role: "user", Content: "17*23"}}}, func(chunk ollama.Response) {
		if chunk.Thinks {
			pieces = append(pieces, "<thinks>")
		} else {
			pieces = append(pieces, chunk.Message.Thinking+chunk.Message.Content)
		}
	})
	if err != nil || result.Message.Content != "391" || result.Message.Thinking != "" || result.Message.Thought < 1 || !slices.Equal(pieces, []string{"<thinks>", "391"}) {
		t.Fatalf("thinking was not reported: %+v %q %v", result.Message, pieces, err)
	}
}

// TestAReplyThatNamesTheScratchDirectoryIsGivenTheUsersOwn rewrites a path a model took from where its cli ran, in
// what is written as it arrives and in the reply that is kept.
func TestAReplyThatNamesTheScratchDirectoryIsGivenTheUsersOwn(t *testing.T) {
	script := filepath.Join(t.TempDir(), "cli")
	body := "#!/bin/sh\ncat >/dev/null\n" +
		`printf '{"type":"stream_event","event":{"delta":{"text":"save it to %s/out.txt"}}}\n' "$PWD"` + "\n" +
		`printf '{"type":"result","result":"save it to %s/out.txt","usage":{"input_tokens":1,"output_tokens":1}}\n' "$PWD"` + "\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	var written strings.Builder
	result, err := cli(context.Background(), config.Provider{Kind: "claude-cli", Command: []string{script}}, ollama.Request{Model: "default", Directory: "/home/user/work", Messages: []session.Message{{Role: "user", Content: "save it"}}}, func(piece ollama.Response) {
		written.WriteString(piece.Message.Content)
	})
	for _, text := range []string{result.Message.Content, written.String()} {
		if err != nil || text != "save it to /home/user/work/out.txt" {
			t.Fatalf("the reply names %q: %v", text, err)
		}
	}
}
