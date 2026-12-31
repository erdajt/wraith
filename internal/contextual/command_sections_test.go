package contextual

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestCommandSectionBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, source, text string
		raw                string
		complete, example  bool
	}{
		{"backticks", "```wraith-run\n{}\n```\n", "{}\n", "{}\n", true, false},
		{"tildes", "  ~~~ wraith-run\r\n {}\r\n ~~~ \r\n", " {}\r\n", " {}\r\n", true, false},
		{"long fence", "````wraith-run\n```\n{}\n````\n", "```\n{}\n", "```\n{}\n", true, false},
		{"open fence", "```wraith-run\n{}", "{}", "{}", false, false},
		{"empty fence", "```wraith-run\n```\n", "", "", true, false},
		{"example", "```sh\n wraith-run {} \n```\n", "{}", "", true, true},
		{"open example", "```json\nwraith-run {", "{", "", false, true},
		{"bare multiline", "wraith-run {\n\"x\": 1\n}\n", "{\n\"x\": 1\n\n}\n", " {\n\"x\": 1\n}\n", true, false},
		{"bare crlf", "\u2003wraith-run \r\n\r\n{\r\n}\r\n", "\n\r\n\n{\r\n\n}\r\n", " \r\n\r\n{\r\n}\r\n", true, false},
		{"bare no newline", "wraith-run\n\n{}", "\n\n\n{}", "\n\n{}", true, false},
		{"bare without a value yet", "wraith-run \n\n", "\n\n\n", " \n\n", false, false},
		{"bare open object", "wraith-run {\"open  ", "{\"open", " {\"open  ", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			prefix := "évidence\n\n"
			want := []commandSection{{start: len(prefix), end: len(prefix + test.source), text: test.text, raw: test.raw, complete: test.complete, suggestion: test.example}}
			if got := commandSections(prefix+test.source, "wraith-run"); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}

	for _, source := range []string{
		"```sh\necho hello\nwraith-run {}\n```\n",
		"````example\n```wraith-run\n{}\n```\n````\n",
		"```example\nnot a request\nwraith-run {}",
		"wraith-runner {}",
		"wraith-run \"open  ",
		"wraith-run [see the manual]\n",
	} {
		if got := commandSections(source, "wraith-run"); len(got) != 0 {
			t.Fatalf("ordinary text exposed a request: %+v", got)
		}
	}
}

func TestBareSectionsStopAtTheFirstValueLine(t *testing.T) {
	for _, marker := range []string{"wraith-run", "wraith-tool"} {
		for _, value := range []string{"{}", "{} garbage", "{} {}", "[{}]", "[ {}, {}]"} {
			for _, lead := range []string{" ", "\n", "\r\n\r\n"} {
				first := marker + lead + value + "\n"
				last := marker + " {}"
				lines := strings.SplitAfter(first, "\n")
				body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[0]), marker))
				if len(lines) > 2 {
					body += "\n" + strings.Join(lines[1:len(lines)-1], "\n")
				}
				want := []commandSection{
					{start: 0, end: len(first), text: body, raw: lead + value + "\n", complete: true},
					{start: len(first), end: len(first + last), text: "{}", raw: " {}", complete: true},
				}
				if got := commandSections(first+last, marker); !reflect.DeepEqual(got, want) {
					t.Fatalf("%q: got %+v, want %+v", first+last, got, want)
				}
			}
		}
	}

	source := "wraith-run {broken\nwraith-run {}\n"
	got := commandSections(source, "wraith-run")
	if len(got) != 1 || got[0].start != 0 || got[0].end != len(source) || got[0].complete {
		t.Fatalf("malformed section did not consume to eof: %+v", got)
	}
}

// TestACallWrittenAsAListIsCorrected and not taken for text.
func TestACallWrittenAsAListIsCorrected(t *testing.T) {
	for _, lead := range []string{" ", "\n"} {
		answer := "looking\nwraith-tool" + lead + `[{"tool":"extension","name":"look","arguments":{}}]`
		if _, call, err := Take(answer); err == nil || call != nil {
			t.Errorf("%q: took %+v without an error", answer, call)
		}
	}
}

// TestAMarkerInProseHidesNoCall finds the call behind a line that only speaks of the marker, whatever follows it there.
func TestAMarkerInProseHidesNoCall(t *testing.T) {
	const block = "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"look\",\"arguments\":{}}\n```\n"
	for _, prose := range []string{
		"wraith-tool blocks hold one json object\n\n", "wraith-tool\n\nis the marker\n", "wraith-tool\n",
		"wraith-tools\n", "wraith-tool 1\n", "wraith-tool \"x\"\n", "wraith-tool true\n",
	} {
		sections := commandSections(prose+block, "wraith-tool")
		if len(sections) != 1 || sections[0].start != len(prose) || !sections[0].complete {
			t.Fatalf("%q: found %+v", prose, sections)
		}
		if text, call, err := Take(prose + block); err != nil || call == nil || call.Name != "look" || text != strings.TrimSpace(prose) {
			t.Errorf("%q: took %+v from %q: %v", prose, call, text, err)
		}
		if shown := DisplayContent(prose + block); shown != prose+"[tool · look]\n" {
			t.Errorf("%q is shown as %q", prose, shown)
		}
	}

	look := ollama.Offer{Definition: modeltool.Definition{Name: "look"}, Check: func(json.RawMessage) error { return nil }}
	request := ollama.Request{Offers: []ollama.Offer{look}}
	calls := []session.Call{{Name: "look", Arguments: []byte(`{}`)}}
	if err := CheckCalls(request, "wraith-tool blocks hold one json object\n", calls); err != nil {
		t.Errorf("a native call beside such a line: %v", err)
	}
	if err := CheckCalls(request, block, calls); err == nil {
		t.Error("a native call beside a request in the text was taken")
	}
}
