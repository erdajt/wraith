package plugin

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestCompletionJSONRejectsMalformedReplies rejects schema ambiguity before suggestions reach the UI.
func TestCompletionJSONRejectsMalformedReplies(t *testing.T) {
	query, _ := completionQueryFixture(t)
	for _, raw := range []string{
		`null`, `{}`, `1`, `"value"`, `[null]`, `[[]]`, `[{}]`,
		`[{"text":"x","from":7}]`, `[{"text":"x","to":7}]`, `[{"from":7,"to":7}]`,
		`[{"text":null,"from":7,"to":7}]`, `[{"text":1,"from":7,"to":7}]`,
		`[{"text":"x","from":null,"to":7}]`, `[{"text":"x","from":"7","to":7}]`,
		`[{"text":"x","from":7.0,"to":7}]`, `[{"text":"x","from":7e0,"to":7}]`,
		`[{"text":"x","from":7.5,"to":7}]`, `[{"text":"x","from":9223372036854775808,"to":7}]`,
		`[{"text":"x","from":7,"to":7,"label":null}]`, `[{"text":"x","from":7,"to":7,"detail":null}]`,
		`[{"text":"x","from":7,"to":7,"label":{}}]`, `[{"text":"x","from":7,"to":7,"extra":true}]`,
		`[{"text":"x","text":"y","from":7,"to":7}]`,
		`[{"text":"x","\u0074ext":"y","from":7,"to":7}]`,
		`[{"text":"x","from":7,"from":7,"to":7}]`,
		`[{"text":"x","from":7,"to":7,"detail":"a","detail":"b"}]`,
		`[{"text":"\ud800","from":7,"to":7}]`, `[{"text":"\udfff","from":7,"to":7}]`,
		`[{"text":"\ud800x","from":7,"to":7}]`, `[{"text":"\ud800\u0041","from":7,"to":7}]`,
		`[{"text":"\udc00\ud800","from":7,"to":7}]`,
		`[{"text":"\n","from":7,"to":7}]`, `[{"text":"\u0085","from":7,"to":7}]`,
		"[{\"text\":\"\xff\",\"from\":7,\"to\":7}]",
		`[] []`, `[]null`, `[{"text":"`, `[{"text":"\`, `[{"text":"\u`, `[{"text":"\u1`,
		`[{"text":"\u123`, `[{"text":"\uZZZZ","from":7,"to":7}]`,
	} {
		t.Run(raw, func(t *testing.T) {
			items, err := DecodeCompletionItems(query, json.RawMessage(raw))
			if err == nil || len(items) != 0 {
				t.Fatalf("malformed reply produced items: %+v, %v", items, err)
			}
		})
	}

	for _, test := range []struct{ text, want string }{
		{`\ud83d\ude00`, "😀"}, {`�`, "�"}, {`\ufffd`, "�"}, {`\u200d`, "\u200d"}, {``, ""},
	} {
		raw := json.RawMessage(`[{"text":"` + test.text + `","from":7,"to":7,"label":"","detail":""}]`)
		items, err := DecodeCompletionItems(query, raw)
		if err != nil || len(items) != 1 || items[0].Text != test.want || items[0].Label == nil || *items[0].Label != "" {
			t.Fatalf("valid Unicode or empty presentation rejected: %q, %+v, %v", test.text, items, err)
		}
	}
}

// TestCompletionJSONBoundsCanonicalEncoding limits escaped output as well as incoming bytes.
func TestCompletionJSONBoundsCanonicalEncoding(t *testing.T) {
	query, _ := completionQueryFixture(t)
	item := `{"text":"` + strings.Repeat("<", 1000) + `","from":7,"to":7}`
	raw := json.RawMessage("[" + strings.TrimSuffix(strings.Repeat(item+",", 12), ",") + "]")
	if len(raw) >= 65536 {
		t.Fatal("raw escaping fixture already exceeds input limit")
	}
	if _, err := DecodeCompletionItems(query, raw); err == nil {
		t.Fatal("canonical HTML escaping bypassed the encoded limit")
	}

	raw = append([]byte("[]"), bytes.Repeat([]byte(" "), 65535)...)
	if _, err := DecodeCompletionItems(query, raw); err == nil {
		t.Fatal("oversized raw input accepted despite small decoded value")
	}
}

// TestCompletionCodecsRejectMalformedQuery defends exported codecs before using caller offsets.
func TestCompletionCodecsRejectMalformedQuery(t *testing.T) {
	query, _ := completionQueryFixture(t)
	for _, test := range []struct {
		name   string
		change func(*CompletionQuery)
	}{
		{"negative start", func(q *CompletionQuery) { q.ArgumentStart = -1 }},
		{"overflow start", func(q *CompletionQuery) { q.ArgumentStart = int(^uint(0) >> 1) }},
		{"rune start", func(q *CompletionQuery) { q.ArgumentStart = 11 }},
		{"raw mismatch", func(q *CompletionQuery) { q.Argument = "other" }},
		{"cursor", func(q *CompletionQuery) { q.Cursor = -1 }},
		{"prefix", func(q *CompletionQuery) { q.Line = ":" + q.Line[1:] }},
		{"typed head", func(q *CompletionQuery) { q.TypedName = "Other" }},
		{"utf8", func(q *CompletionQuery) { q.Line += "\xff" }},
		{"no separator", func(q *CompletionQuery) { q.Line, q.Argument = "/Probe", "" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := query
			test.change(&changed)
			if _, err := EncodeCompletionItems(changed, nil); err == nil {
				t.Fatal("encoder accepted malformed query")
			}
			if _, err := DecodeCompletionItems(changed, json.RawMessage("[]")); err == nil {
				t.Fatal("decoder accepted malformed query")
			}
		})
	}
}
