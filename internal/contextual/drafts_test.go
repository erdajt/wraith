package contextual

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

// streamed feeds an answer to a splitter in pieces of size bytes and joins what comes out.
func streamed(content string, size int) (text string, calls []ollama.CallDelta) {
	var w Writing
	take := func(n int, done bool) {
		added, deltas := w.Take(content[:n], done)
		text += added
		for _, delta := range deltas {
			for len(calls) <= delta.Index {
				calls = append(calls, ollama.CallDelta{Index: len(calls)})
			}
			calls[delta.Index].Name += delta.Name
			calls[delta.Index].Arguments += delta.Arguments
		}
	}
	for n := size; n < len(content); n += size {
		take(n, false)
	}
	take(len(content), true)
	return text, calls
}

// TestWritingSeparatesTextFromCallsHoweverItArrives gives the same text and calls for every way to cut a stream.
func TestWritingSeparatesTextFromCallsHoweverItArrives(t *testing.T) {
	run, tool := `{"command":"printf 'é'","reason":"look"}`, `{"path":"main.py","content":"é\n  "}`
	example := "```sh\nwraith-run {}\n```\n````example\n```wraith-tool\n{}\n```\n````\n"
	envelope := `{"tool":"extension","name":"write","arguments":` + tool + `}`
	for _, tc := range []struct {
		name, content, text string
		calls               []ollama.CallDelta
	}{
		{"no request", "évidence `code`\n\n" + example + "wraiths are ``quoted``", "évidence `code`\n\n" + example + "wraiths are ``quoted``", nil},
		{"command", "before\n```wraith-run\n" + run + "\n```\nafter", "before\nafter", []ollama.CallDelta{{Name: "request_command", Arguments: run + "\n"}}},
		{"command as a tool", "before\n```wraith-tool\n" + `{"tool":"extension","name":"request_command","arguments":` + run + "}\n```\nafter", "before\nafter", []ollama.CallDelta{{Name: "request_command", Arguments: run}}},
		{"crlf tildes", "before\r\n~~~wraith-run\r\n" + run + "\r\n~~~\r\nafter\r\n", "before\r\nafter\r\n", []ollama.CallDelta{{Name: "request_command", Arguments: run + "\r\n"}}},
		{"tool", example + "```wraith-tool\n" + envelope + "\n```", example, []ollama.CallDelta{{Name: "write", Arguments: tool}}},
		{"name last", `wraith-tool {"arguments":` + tool + `,"name":"write","tool":"extension"}` + "\ntext", "text", []ollama.CallDelta{{Name: "write", Arguments: tool}}},
		{"two", "```wraith-run\n" + run + "\n```\nbetween\n```wraith-tool\n" + envelope + "\n```\n", "between\n", []ollama.CallDelta{{Name: "request_command", Arguments: run + "\n"}, {Index: 1, Name: "write", Arguments: tool}}},
		{"about the marker", "about it\nwraith-run is the marker of a request.\nit has two fields.", "about it\nwraith-run is the marker of a request.\nit has two fields.", nil},
		{"unfinished", "before\n```wraith-tool\n" + envelope[:len(envelope)-6], "before\n", []ollama.CallDelta{{Name: "write", Arguments: tool[:len(tool)-5]}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{1, 2, 3, 7, 64, len(tc.content)} {
				text, calls := streamed(tc.content, size)
				if text != tc.text || len(calls) != len(tc.calls) {
					t.Fatalf("in pieces of %d: %q, %+v", size, text, calls)
				}
				for i, call := range calls {
					if call != tc.calls[i] {
						t.Fatalf("call %d in pieces of %d: %+v", i, size, call)
					}
				}
			}
		})
	}
}

// TestWritingShowsNoRequestAsText never lets a piece of a request through as text, not even for a moment.
func TestWritingShowsNoRequestAsText(t *testing.T) {
	var w Writing
	content := "looking.\n\n```wraith-run\n{\"command\":\"ls\",\"reason\":\"look\"}\n```\n"
	for n := range len(content) {
		if text, _ := w.Take(content[:n], false); strings.ContainsAny(text, "`w{") {
			t.Fatalf("a piece of the request was shown: %q", text)
		}
	}
}

// TestWritingReadsALongRequestInSteps reads an answer that writes a large file a bounded number of times.
func TestWritingReadsALongRequestInSteps(t *testing.T) {
	var w Writing
	content := "```wraith-tool\n" + `{"tool":"extension","name":"write","arguments":{"content":"` + strings.Repeat("x", modeltool.MaxArguments/2)
	reads := 0
	for n := 0; n < len(content); n += 4 {
		before := w.read
		if w.Take(content[:n], false); w.read != before {
			reads++
		}
	}
	if reads > 1000 {
		t.Fatalf("the answer was read %d times", reads)
	}
}

// TestWritingBoundsTheCallsItShows drops the requests past the most an answer may make, from the text too.
func TestWritingBoundsTheCallsItShows(t *testing.T) {
	text, calls := streamed(strings.Repeat("wraith-run {}\n", ollama.MaxCalls+2)+"text", 5)
	if len(calls) != ollama.MaxCalls || text != "text" {
		t.Fatalf("%d calls, %q", len(calls), text)
	}
}

// TestUnclearToolRequestsAreNotNamed shows no name or arguments for a request that is not one tool with one name.
func TestUnclearToolRequestsAreNotNamed(t *testing.T) {
	for _, body := range []string{
		`{"tool":"extension","name":"wri`, `{"tool":"unknown","name":"write","arguments":{}}`,
		`{"name":"write","arguments":{},"tool":"extension`,
		`{"tool":"extension","name":"wraith-run","arguments":{}}`,
		`{"tool":"extension","name":"write","arguments":{},"name":"other"}`,
		`{"tool":"extension","name":"write","arguments":{"x":"` + strings.Repeat("x", modeltool.MaxArguments) + `"}}`,
	} {
		if calls, _ := requestDrafts("```wraith-tool\n" + body); len(calls) != 1 || calls[0].Name != "" || calls[0].Arguments != "" {
			t.Fatalf("an unclear request was named: %.80s", body)
		}
	}
}

// TestAnAnswerThatEndsEarlyKeepsAllButItsRequests leaves examples and talk about requests in the text.
func TestAnAnswerThatEndsEarlyKeepsAllButItsRequests(t *testing.T) {
	example := "scan it:\n```wraith-run\n{\"command\":\"nmap <TARGET>\",\"reason\":\"look\"}\n```\nthen"
	asTool := "scan it:\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"nmap <TARGET>\",\"reason\":\"look\"}}\n```\nthen"
	for content, want := range map[string]string{
		example: example,
		asTool:  asTool,
		"wraith-run is the marker.\nit has two fields.":                            "wraith-run is the marker.\nit has two fields.",
		"hello\n\n```wraith-run\n{\"command\":\"rm -r build":                       "hello",
		"hello\n\nwraith-tool {\"tool\":\"extension\",\"name\":\"wri":              "hello",
		"hello\n\n```sh\nls\n```\n\n```wraith-tool\n{\"tool\":\"extension\"}\n```": "hello\n\n```sh\nls\n```",
	} {
		if got := WithoutRequests(content); got != want {
			t.Errorf("%q kept %q", content, got)
		}
	}
}

// TestWritingPassesPlainTextOnAtOnce never waits with text of an answer that asks for nothing, however long it is.
func TestWritingPassesPlainTextOnAtOnce(t *testing.T) {
	var w Writing
	content := strings.Repeat("word ", 20000)
	for n := 5; n < len(content); n += 5 {
		if added, _ := w.Take(content[:n], false); added != "word " {
			t.Fatalf("at %d bytes %q was passed on", n, added)
		}
	}
}
