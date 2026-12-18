package modeltool

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestArgumentEnvelopePrefixes(t *testing.T) {
	object := `{ "x":"é\n\ud83d\udc7b", "arguments":{"x":"nested"}, "number":9007199254740992e-20 }`
	for _, raw := range []string{
		`{"tool":"extension","name":"write","arguments": ` + object + " \n}",
		`{"arguments": ` + object + `,"name":"write","tool":"extension"}`,
	} {
		start := strings.Index(raw, object)
		for i := 0; i <= len(raw); i++ {
			draft, captured, err := ReadArgumentEnvelope(raw[:i], "arguments", "/name", "/arguments/x")
			want := object[:max(0, min(i-start, len(object)))]
			if err != nil || captured != want || draft.Complete != (i == len(raw)) {
				t.Fatalf("prefix %q: %+v, %q, %v; want %q", raw[:i], draft, captured, err, want)
			}
			if _, leaked := draft.Strings["/arguments/x"]; leaked {
				t.Fatal("outer selection traversed the isolated object")
			}
			if i == len(raw) && draft.Strings["/name"] != (DraftString{Text: "write", Complete: true}) {
				t.Fatal("name lost after isolated object")
			}
			if captured == object {
				inner, err := ReadArgumentDraft(captured, "/x", "/arguments/x")
				if err != nil || !inner.Complete || inner.Strings["/x"].Text != "é\n👻" || inner.Strings["/arguments/x"].Text != "nested" {
					t.Fatalf("inner selection: %+v, %v", inner, err)
				}
			}
		}
	}
	for _, test := range []struct{ raw, key, want string }{
		{`{"name":"write"}`, "arguments", ""},
		{`{"arguments": {}}`, "arguments", "{}"},
		{`{"": {"x":"empty key"}}`, "", `{"x":"empty key"}`},
		{`{"other":{"arguments":[]}}`, "arguments", ""},
		{`{"arguments":{"arguments":[]}}`, "arguments", `{"arguments":[]}`},
	} {
		draft, got, err := ReadArgumentEnvelope(test.raw, test.key)
		if err != nil || !draft.Complete || got != test.want {
			t.Fatalf("%q: %+v, %q, %v", test.raw, draft, got, err)
		}
	}
}

func TestArgumentEnvelopeRejectsLateErrors(t *testing.T) {
	for _, suffix := range []string{`,"arguments":{}}`, `,"\u0061rguments":{}}`, `,"name":"again"}`, `,}`, `,"x":truX}`, `} trailing`, `}}`} {
		raw := `{"name":"write","arguments":{"x":"preview"}` + suffix
		draft, captured, err := ReadArgumentEnvelope(raw, "arguments", "/name")
		if err == nil || draft.Strings != nil || draft.Complete || captured != "" {
			t.Fatalf("late error retained output: %q: %+v, %q, %v", raw, draft, captured, err)
		}
	}
	for _, object := range []string{`[]`, `null`, `"x"`, `1`, `{"x":0,"x":1}`, "{\"x\":\"\xff"} {
		draft, captured, err := ReadArgumentEnvelope(`{"name":"write","arguments":`+object, "arguments", "/name")
		if err == nil || draft.Strings != nil || draft.Complete || captured != "" {
			t.Fatalf("invalid object retained output: %q", object)
		}
	}
}

func TestArgumentEnvelopeIndependentBounds(t *testing.T) {
	for _, extra := range []int{0, 1} {
		for _, object := range []string{
			`{"x":` + strings.Repeat("[", maxDepth-2+extra) + `"deep"` + strings.Repeat("]", maxDepth-2+extra) + `}`,
			`{"x":[` + strings.Repeat("0,", maxArgumentNodes-4+extra) + `0]}`,
		} {
			raw := `{"tool":"extension","name":"write","arguments":` + object + `}`
			draft, captured, err := ReadArgumentEnvelope(raw, "arguments")
			if extra == 0 {
				if err != nil || !draft.Complete || captured != object || ValidateArguments([]byte(object)) != nil {
					t.Fatalf("legal native boundary lost: %+v, %v", draft, err)
				}
				inner, err := ReadArgumentDraft(captured, "/x"+strings.Repeat("/0", maxDepth-2))
				if err != nil || !inner.Complete || strings.Contains(object, `"deep"`) && inner.Strings["/x"+strings.Repeat("/0", maxDepth-2)].Text != "deep" {
					t.Fatalf("native selector lost: %+v, %v", inner, err)
				}
			} else if err == nil || draft.Strings != nil || draft.Complete || captured != "" {
				t.Fatal("excessive native depth/nodes accepted")
			}
		}
		for _, raw := range []string{
			`{"arguments":{},"x":[` + strings.Repeat("0,", maxArgumentNodes-6+extra) + `0]}`,
			`{"arguments":{"x":"` + strings.Repeat("a", MaxArguments-len(`{"arguments":{"x":""}}`)+extra) + `"}}`,
			`{"other":{"arguments":` + strings.Repeat("[", maxDepth-3+extra) + `0` + strings.Repeat("]", maxDepth-3+extra) + `}}`,
		} {
			draft, captured, err := ReadArgumentEnvelope(raw, "arguments")
			if extra == 0 && (err != nil || !draft.Complete) || extra == 1 && (err == nil || draft.Strings != nil || draft.Complete || captured != "") {
				t.Fatalf("outer boundary length %d: complete=%v, %v", len(raw), draft.Complete, err)
			}
		}
	}
	for _, key := range []string{"\xff", strings.Repeat("a", MaxArguments+1)} {
		if _, _, err := ReadArgumentEnvelope(`{}`, key); err == nil {
			t.Fatal("invalid object key accepted")
		}
	}
}

func FuzzArgumentEnvelope(f *testing.F) {
	for _, raw := range []string{`{}`, ` {"x":"é\ud83d\udc7b"} `, `{"arguments":{"x":"partial`, `{"name":"write","arguments":{},"arguments":{}}`, `{"arguments":{"x":9007199254740992e-20},"name":"write"}`} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 4096 {
			return
		}
		draft, captured, err := ReadArgumentEnvelope(raw, "arguments", "/name", "/arguments/x")
		if err != nil && (draft.Strings != nil || draft.Complete || captured != "") {
			t.Fatal("error retained structured output")
		}
		for path, field := range draft.Strings {
			if !utf8.ValidString(field.Text) || path == "/arguments/x" {
				t.Fatal("invalid outer field")
			}
		}
		if captured != "" {
			inner, err := ReadArgumentDraft(captured)
			if err != nil || draft.Complete && !inner.Complete {
				t.Fatalf("captured invalid object %q: %v", captured, err)
			}
		}
		if ValidateArguments([]byte(raw)) == nil {
			for _, envelope := range []string{`{"name":"write","arguments":` + raw + `}`, `{"arguments":` + raw + `,"name":"write"}`} {
				draft, captured, err := ReadArgumentEnvelope(envelope, "arguments", "/name")
				if err != nil || !draft.Complete || captured != strings.Trim(raw, " \t\r\n") || draft.Strings["/name"] != (DraftString{Text: "write", Complete: true}) {
					t.Fatalf("native object changed: %q: %+v, %q, %v", raw, draft, captured, err)
				}
			}
		}
	})
}
