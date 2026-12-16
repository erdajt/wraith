package modeltool

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"unicode/utf8"
)

var draftPaths = map[string][]string{"/x": {"x"}, "/a/0": {"a", "0"}, "/a/01": {"a", "01"}, "/~01": {"~1"}, "/~1": {"/"}, "/": {""}, "/a~1b/~0": {"a/b", "~"}}

func TestArgumentDraftFieldsAndPrefixes(t *testing.T) {
	for _, test := range []struct {
		raw      string
		text     string
		present  bool
		complete bool
	}{
		{raw: " \n\t\r"}, {raw: "{"}, {raw: `{"x"`}, {raw: `{"x":`},
		{raw: `{"x":"`, present: true}, {raw: `{"x":"hello`, text: "hello", present: true},
		{raw: `{"x":"hello",`, text: "hello", present: true, complete: true},
		{raw: `{"x":"hello","a":[`, text: "hello", present: true, complete: true},
		{raw: `{"x":tru`}, {raw: `{"x":nul`}, {raw: `{"x":-`}, {raw: `{"x":1.`}, {raw: `{"x":1e+`},
		{raw: `{"x":9007199254740992`},
	} {
		got, err := ReadArgumentDraft(test.raw, "/x")
		field, present := got.Strings["/x"]
		if err != nil || got.Complete || present != test.present || field != (DraftString{Text: test.text, Complete: test.complete}) {
			t.Fatalf("prefix %q: %+v, %v", test.raw, got, err)
		}
	}
	for _, raw := range []string{`{}`, `{"x":"é\n\ud83d\udc7b","a":["first",false,null,1e-20]}`, `{"~1":"tilde","/":"slash","":"empty","a/b":{"~":"nested"},"a":{"01":"object index","0":"zero"}}`, `{"x":9007199254740992e-20}`} {
		previous := make(map[string]DraftString)
		for i := 0; i <= len(raw); i++ {
			got, err := ReadArgumentDraft(raw[:i], "/x", "/a/0", "/a/01", "/~01", "/~1", "/", "/a~1b/~0")
			if err != nil || got.Complete != (i == len(raw)) {
				t.Fatalf("valid prefix %q: %+v, %v", raw[:i], got, err)
			}
			for path, before := range previous {
				after, present := got.Strings[path]
				if !present || !strings.HasPrefix(after.Text, before.Text) || before.Complete && after != before {
					t.Fatalf("prefix lost selected text at %s: %+v => %+v", path, before, after)
				}
			}
			previous = got.Strings
		}
		checkArgumentDraft(t, raw)
	}
	for _, raw := range []string{`[]`, `null`, `{"x":"old","x":"new"}`, `{"x":"old","\u0078":0}`, `{"x":"old","a":{"n":0,"n":1}}`, `{"x":"old",}`, `{"a":[0,]}`, `{"x" 0}`, `{"x":true false}`, `{"x":01}`, `{"x":1e999}`, `{"x":9007199254740992 }`, `{"x":trX}`, `{"x":"old"} {}`, "{\v", "{\"x\":\"old\",\"a\":\"\xff", `{"x":"old","a":"\uDC00`} {
		got, err := ReadArgumentDraft(raw, "/x")
		if err == nil || got.Strings != nil || got.Complete {
			t.Errorf("malformed %q retained %+v, %v", raw, got, err)
		}
	}
}

func TestArgumentDraftBoundsAndSelectors(t *testing.T) {
	for _, test := range []struct {
		raw   string
		valid bool
	}{
		{`{"x":"` + strings.Repeat("a", MaxArguments-8) + `"}`, true},
		{`{"x":"` + strings.Repeat("a", MaxArguments-7) + `"}`, false},
		{`{"x":` + strings.Repeat("[", maxDepth-2) + `""` + strings.Repeat("]", maxDepth-2) + `}`, true},
		{`{"x":` + strings.Repeat("[", maxDepth-1) + `""` + strings.Repeat("]", maxDepth-1) + `}`, false},
		{`{"x":[` + strings.Repeat("0,", maxArgumentNodes-4) + `0]}`, true},
		{`{"x":[` + strings.Repeat("0,", maxArgumentNodes-3) + `0]}`, false},
	} {
		got, err := ReadArgumentDraft(test.raw, "/x")
		if test.valid && (err != nil || !got.Complete) || !test.valid && (err == nil || got.Strings != nil || got.Complete) || (ValidateArguments([]byte(test.raw)) == nil) != test.valid {
			t.Fatalf("boundary length %d: complete=%v, err=%v, want valid=%v", len(test.raw), got.Complete, err, test.valid)
		}
	}
	for _, selectors := range [][]string{{"not/a/pointer"}, {"/~"}, {"/~2"}, {"/\xff"}, {strings.Repeat("/a", maxDepth)}, {"/" + strings.Repeat("a", MaxArguments)}, {"/" + strings.Repeat("a", MaxArguments/2-1), "/" + strings.Repeat("b", MaxArguments/2)}, make([]string, maxDraftSelectors+1)} {
		if _, err := ReadArgumentDraft(`{}`, selectors...); err == nil {
			t.Errorf("accepted invalid selectors of length %d", len(selectors))
		}
	}
	if _, err := ParseDraftPointer("/" + strings.Repeat("a", MaxArguments)); err == nil {
		t.Fatal("standalone pointer did not enforce byte bound")
	}
	for _, selectors := range [][]string{make([]string, maxDraftSelectors), {strings.Repeat("/a", maxDepth-1)}, {"/" + strings.Repeat("a", MaxArguments-1)}} {
		if _, err := ReadArgumentDraft(`{}`, selectors...); err != nil {
			t.Fatalf("valid selector boundary: %v", err)
		}
	}
	ancestor := strings.Repeat("a", 220<<10)
	raw := `{"` + ancestor + `":[` + strings.Repeat(`"",`, 3000) + `"last"]}`
	pointer := "/" + ancestor + "/3000"
	got, err := ReadArgumentDraft(raw, pointer)
	if err != nil || !got.Complete || len(got.Strings) != 1 || got.Strings[pointer] != (DraftString{Text: "last", Complete: true}) {
		t.Fatalf("long ancestor selection: fields=%d, complete=%v, %v", len(got.Strings), got.Complete, err)
	}
}

func checkArgumentDraft(t *testing.T, raw string) {
	t.Helper()
	selectors := []string{"/x", "/a/0", "/a/01", "/~01", "/~1", "/", "/a~1b/~0"}
	got, err := ReadArgumentDraft(raw, selectors...)
	valid := ValidateArguments([]byte(raw)) == nil
	if valid != (err == nil && got.Complete) {
		t.Fatalf("complete validity differs for %q: %+v, %v", raw, got, err)
	}
	if err != nil && (got.Strings != nil || got.Complete) {
		t.Fatal("error retained structured fields")
	}
	for _, field := range got.Strings {
		if !utf8.ValidString(field.Text) {
			t.Fatal("invalid decoded utf8")
		}
	}
	if !valid {
		return
	}
	var root any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		t.Fatal(err)
	}
	want := make(map[string]DraftString)
	for pointer, path := range draftPaths {
		value := root
		for _, part := range path {
			switch node := value.(type) {
			case map[string]any:
				value = node[part]
			case []any:
				value = nil
				if part == "0" && len(node) > 0 {
					value = node[0]
				}
			default:
				value = nil
			}
		}
		if text, ok := value.(string); ok {
			want[pointer] = DraftString{Text: text, Complete: true}
		}
	}
	if !maps.Equal(got.Strings, want) {
		t.Fatalf("selected strings differ: got %+v want %+v", got.Strings, want)
	}
}

func FuzzArgumentDraft(f *testing.F) {
	for _, seed := range []string{`{}`, `{"x":"é\ud83d\udc7b"}`, `{"a":["x"],"~1":"value"}`, `{"x":9007199254740992e-20}`, `{"x":"old","x":1}`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) <= MaxArguments+1 {
			checkArgumentDraft(t, raw)
		}
	})
}
