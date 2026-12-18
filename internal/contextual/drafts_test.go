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
			drafts := RequestDrafts(content)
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
	drafts := RequestDrafts(source.String())
	if len(drafts) != ollama.MaxCalls {
		t.Fatalf("draft cap: %d", len(drafts))
	}
	for i, draft := range drafts {
		if draft.Start != starts[i] || draft.End != starts[i+1] || draft.Command != (i%2 == 0) || draft.Command && draft.Arguments != draft.Raw || !draft.Command && (draft.Name != "write" || draft.Arguments != "{}") {
			t.Fatalf("out of order or wrong source: %+v", draft)
		}
	}
	for _, pair := range [][2]string{{"wraith-run", "wraith-tool"}, {"wraith-tool", "wraith-run"}} {
		source := pair[0] + " {broken\n" + pair[1] + " {}"
		drafts := RequestDrafts(source)
		if len(drafts) != 1 || drafts[0].Start != 0 || drafts[0].End != len(source) || drafts[0].Command != (pair[0] == "wraith-run") {
			t.Fatalf("overlapping drafts: %+v", drafts)
		}
	}
}

func TestRequestDraftStructureIsOnlyPresentation(t *testing.T) {
	valid := `{"arguments":{"x":"ready"},"name":"write","tool":"extension"}`
	for _, suffix := range []string{"", "\n", "\n`", "\n``", "\n```"} {
		draft := RequestDrafts("```wraith-tool\n" + valid + suffix)[0]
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
		draft := RequestDrafts("```wraith-tool\n" + body)[0]
		if draft.Name != "" || draft.Arguments != "" || draft.Raw != body {
			t.Fatal("unrecognized draft did not retain raw fallback")
		}
	}
	deep := `{"x":` + strings.Repeat("[", 14) + `"ready"` + strings.Repeat("]", 14) + `}`
	for _, arguments := range []string{deep, `{"x":[` + strings.Repeat("0,", 4092) + `0]}`} {
		content := "```wraith-tool\n" + `{"tool":"extension","name":"write","arguments":` + arguments + "}\n```"
		draft := RequestDrafts(content)[0]
		if request, err := RequestedTool(content); err != nil || request == nil || draft.Name != "write" || draft.Arguments != arguments {
			t.Fatalf("native argument boundary lost: %v", err)
		}
	}
	content := "```wraith-tool\n" + strings.TrimSuffix(valid, "}") + ",\"unknown\":true}\n```"
	if draft := RequestDrafts(content)[0]; draft.Name != "write" {
		t.Fatal("display unexpectedly applied final schema validation")
	}
	if request, err := RequestedTool(content); err == nil || request != nil {
		t.Fatal("preview structure bypassed final validation")
	}
}
