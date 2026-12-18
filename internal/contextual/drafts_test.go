package contextual

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
)

func TestRequestDraftPrefixesPreserveSource(t *testing.T) {
	object := `{"path":"main.py","content":"é\n  `
	envelope := `{"tool":"extension","name":"write","arguments":` + object
	for _, header := range []string{"\u2003wraith-tool ", "```wraith-tool\n", "~~~wraith-tool\r\n"} {
		prefix := "évidence\n"
		for i := 0; i <= len(envelope); i++ {
			content := prefix + header + envelope[:i]
			drafts, _, _ := RequestDrafts(content)
			if len(drafts) != 1 || drafts[0].Start != len(prefix) || drafts[0].End != len(content) || drafts[0].Command || !strings.HasSuffix(drafts[0].Raw, envelope[:i]) {
				t.Fatalf("lost raw section %q: %+v", content, drafts)
			}
			if request, err := RequestedTool(content); err != nil || request != nil {
				t.Fatal("unfinished draft became a tool request")
			}
			if i == len(envelope) {
				draft := drafts[0]
				fields, err := modeltool.ReadArgumentDraft(draft.Arguments, "/content")
				if err != nil || draft.Name != "write" || draft.Arguments != object || fields.Strings["/content"].Text != "é\n  " {
					t.Fatalf("lost generated spaces or unicode: %+v, %v", draft, err)
				}
			}
		}
	}
}

func TestRequestDraftOrderAndExamples(t *testing.T) {
	example := "```sh\nwraith-run {}\n```\n````example\n```wraith-tool\n{}\n```\n````\n"
	var source strings.Builder
	source.WriteString(example)
	var starts []int
	for i := 0; i < ollama.MaxCalls+2; i++ {
		starts = append(starts, source.Len())
		if i%2 == 0 {
			source.WriteString("~~~wraith-run\n{\"command\":\"true\"}\n~~~\n")
		} else {
			source.WriteString("wraith-tool {\"arguments\":{},\"name\":\"write\",\"tool\":\"extension\"}\r\n")
		}
	}
	source.WriteString("trailing prose\n")
	drafts, prose, omitted := RequestDrafts(source.String())
	if len(drafts) != ollama.MaxCalls || omitted != 2 || prose != example+strings.Repeat("\n", ollama.MaxCalls)+"trailing prose\n" {
		t.Fatalf("draft cap or overflow prose: %d, %d, %q", len(drafts), omitted, prose)
	}
	for i, draft := range drafts {
		if draft.Start != starts[i] || draft.End != starts[i+1] || draft.Line != strings.Count(example, "\n")+i || draft.Command != (i%2 == 0) || draft.Command && draft.Arguments != draft.Raw || !draft.Command && (draft.Name != "write" || draft.Arguments != "{}") {
			t.Fatalf("out of order or wrong source: %+v", draft)
		}
	}
	for _, pair := range [][2]string{{"wraith-run", "wraith-tool"}, {"wraith-tool", "wraith-run"}} {
		source := pair[0] + " {broken\n" + pair[1] + " {}"
		drafts, _, _ := RequestDrafts(source)
		if len(drafts) != 1 || drafts[0].Start != 0 || drafts[0].End != len(source) || drafts[0].Command != (pair[0] == "wraith-run") {
			t.Fatalf("overlapping drafts: %+v", drafts)
		}
	}
}

func TestRequestDraftCompactsOnlyRequestLines(t *testing.T) {
	for _, tc := range []struct {
		name, source, prose string
		lines               []int
	}{
		{"no request", "évidence\r\n```sh\nwraith-run {}\n```\n", "évidence\r\n```sh\nwraith-run {}\n```\n", nil},
		{"bare eof", "before\nwraith-tool {", "before\n\n", []int{1}},
		{"bare newline", "before\nwraith-tool {\n", "before\n\n", []int{1}},
		{"fenced eof", "```wraith-tool\n{}\n```", "\n", []int{0}},
		{"unclosed fence", "```wraith-tool\n{", "\n", []int{0}},
		{"adjacent", "wraith-run {}\nwraith-tool {}\n", "\n\n", []int{0, 1}},
		{"crlf", "before\r\n~~~wraith-run\r\n{}\r\n~~~\r\nafter\r\n", "before\r\n\nafter\r\n", []int{1}},
		{"large body", "before\n```wraith-tool\n" + strings.Repeat("\n", 10000) + "```\nafter", "before\n\nafter", []int{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drafts, prose, omitted := RequestDrafts(tc.source)
			if prose != tc.prose || omitted != 0 || len(drafts) != len(tc.lines) {
				t.Fatalf("changed prose or request count: %q, %d, %d", prose, omitted, len(drafts))
			}
			for i, draft := range drafts {
				if draft.Line != tc.lines[i] {
					t.Fatalf("request row: %d, want %d", draft.Line, tc.lines[i])
				}
			}
		})
	}
	base := strings.Repeat("wraith-run {}\n", ollama.MaxCalls)
	for _, ending := range []string{"", "\n", "\r\n"} {
		drafts, prose, omitted := RequestDrafts(base + "wraith-run {broken\nwraith-tool {}" + ending)
		if len(drafts) != ollama.MaxCalls || omitted != 1 || prose != strings.Repeat("\n", ollama.MaxCalls) {
			t.Fatal("overlapping omitted request was counted or rendered twice")
		}
	}
	for _, newline := range []string{"\n", "\r\n"} {
		before, after := "name | value"+newline, "--- | ---"+newline
		for _, gap := range []string{"", newline, " \t" + newline} {
			source := base + before + gap + strings.Repeat("wraith-run {}"+newline, 3) + after
			_, prose, omitted := RequestDrafts(source)
			separator := gap
			if separator == "" {
				separator = "\n"
			}
			if omitted != 3 || prose != strings.Repeat("\n", ollama.MaxCalls)+before+separator+after {
				t.Fatalf("overflow lost Markdown separation or added blank rows: %q", prose)
			}
		}
	}
	gap := strings.Repeat(" ", 1<<16) + "\n"
	_, prose, omitted := RequestDrafts(base + gap + strings.Repeat("wraith-run {}\n", 256))
	if omitted != 256 || prose != strings.Repeat("\n", ollama.MaxCalls)+gap {
		t.Fatal("adjacent overflow changed the already blank prose boundary")
	}
}

func TestRequestDraftStructureIsOnlyPresentation(t *testing.T) {
	valid := `{"arguments":{"x":"ready"},"name":"write","tool":"extension"}`
	for _, suffix := range []string{"", "\n", "\n`", "\n``", "\n```"} {
		drafts, _, _ := RequestDrafts("```wraith-tool\n" + valid + suffix)
		draft := drafts[0]
		structured := suffix != "\n`" && suffix != "\n``"
		if draft.Start != 0 || (draft.Name == "write" && draft.Arguments == `{"x":"ready"}`) != structured {
			t.Fatalf("closing fence transition %q: %+v", suffix, draft)
		}
	}
	for _, body := range []string{
		`{"tool":"extension","name":"wri`, `{"tool":"unknown","name":"write","arguments":{}}`,
		`{"name":"write","arguments":{},"tool":"extension`,
		`{"tool":"extension","name":"request_command","arguments":{}}`,
		`{"tool":"extension","name":"write","arguments":{},"name":"other"}`,
		`{"tool":"extension","name":"write","arguments":{"x":"` + strings.Repeat("x", modeltool.MaxArguments) + `"}}`,
	} {
		drafts, _, _ := RequestDrafts("```wraith-tool\n" + body)
		draft := drafts[0]
		if draft.Name != "" || draft.Arguments != "" || draft.Raw != body {
			t.Fatal("unrecognized draft did not retain raw fallback")
		}
	}
	deep := `{"x":` + strings.Repeat("[", 14) + `"ready"` + strings.Repeat("]", 14) + `}`
	for _, arguments := range []string{deep, `{"x":[` + strings.Repeat("0,", 4092) + `0]}`} {
		content := "```wraith-tool\n" + `{"tool":"extension","name":"write","arguments":` + arguments + "}\n```"
		drafts, _, _ := RequestDrafts(content)
		draft := drafts[0]
		if request, err := RequestedTool(content); err != nil || request == nil || draft.Name != "write" || draft.Arguments != arguments {
			t.Fatalf("native argument boundary lost: %v", err)
		}
	}
	content := "```wraith-tool\n" + strings.TrimSuffix(valid, "}") + ",\"unknown\":true}\n```"
	drafts, _, _ := RequestDrafts(content)
	if drafts[0].Name != "write" {
		t.Fatal("display unexpectedly applied final schema validation")
	}
	if request, err := RequestedTool(content); err == nil || request != nil {
		t.Fatal("preview structure bypassed final validation")
	}
}
