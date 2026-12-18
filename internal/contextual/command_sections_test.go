package contextual

import (
	"reflect"
	"strings"
	"testing"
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
		{"bare prefix", "wraith-runner {}", "ner {}", "ner {}", false, false},
		{"bare string spaces", "wraith-run \"open  ", "\"open", " \"open  ", false, false},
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
	} {
		if got := commandSections(source, "wraith-run"); len(got) != 0 {
			t.Fatalf("ordinary fence exposed a request: %+v", got)
		}
	}
}

func TestBareSectionsStopAtTheFirstValueLine(t *testing.T) {
	for _, marker := range []string{"wraith-run", "wraith-tool"} {
		for _, value := range []string{"1", "true", "null", `"x"`, "{}", "{} garbage", "{} {}"} {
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

	for _, broken := range []string{"tru\ne", "1e\n2", "\"open\nclose\"", "{broken"} {
		source := "wraith-run " + broken + "\nwraith-run {}\n"
		got := commandSections(source, "wraith-run")
		if len(got) != 1 || got[0].start != 0 || got[0].end != len(source) || got[0].complete {
			t.Fatalf("malformed section did not consume to eof: %+v", got)
		}
	}
}
