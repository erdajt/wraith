package plugin

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// FuzzCompletionQuery checks byte ownership without duplicating the execution parser.
func FuzzCompletionQuery(f *testing.F) {
	for _, seed := range []struct {
		line   string
		cursor int
		bang   bool
	}{
		{"/Probe café", 12, false}, {"/Probe ", 7, false}, {"/Probe! value", 13, true},
		{"\t/ Probe\tProbe Probe", 19, false}, {"/Probe \xff", 8, false},
		{"/Probe \n\x00", 9, false}, {"/Probe é", 8, false}, {"//Probe value", -1, false},
		{"/Probe " + strings.Repeat("x", 8192), 8199, false},
	} {
		f.Add(seed.line, seed.cursor, seed.bang)
	}
	f.Fuzz(func(t *testing.T, line string, cursor int, bang bool) {
		if len(line) > 32768 {
			t.Skip()
		}
		binding := CommandBinding{Kind: "plugin", Name: "probe", LookupName: "Probe", Callback: "execute", Owner: "config", Lease: "lease"}
		query, err := NewCompletionQuery(binding, line, cursor, "slash", bang)
		if err != nil {
			return
		}
		if query.Line != line || query.Cursor != cursor || query.Bang != bang || query.Name != "probe" || query.Validate(binding) != nil {
			t.Fatalf("accepted query lost identity: %+v", query)
		}
		if !utf8.ValidString(line) || len(line) > 16384 || len(query.Argument) > 8192 || query.ArgumentStart < 0 || query.ArgumentStart > cursor || cursor > len(line) {
			t.Fatal("accepted query violates byte bounds")
		}
		if line[query.ArgumentStart:] != query.Argument || !utf8.ValidString(line[:cursor]) || !utf8.ValidString(line[:query.ArgumentStart]) {
			t.Fatal("accepted query changed suffix or split a rune")
		}
		if raw, err := EncodeCompletionItems(query, nil); err != nil || string(raw) != "[]" {
			t.Fatalf("valid query cannot encode an empty result: %s, %v", raw, err)
		}
	})
}

// FuzzCompletionJSON keeps malformed wire input bounded and validates successful decoder invariants.
func FuzzCompletionJSON(f *testing.F) {
	for _, raw := range []string{
		`[]`, `[{"text":"","from":7,"to":12}]`, `[{"text":"é","from":7,"to":7}]`,
		`[{"text":"\ud83d\ude00","from":7,"to":7}]`, `[{"text":"\ud800","from":7,"to":7}]`,
		`[{"text":"x","\u0074ext":"y","from":7,"to":7}]`,
		`null`, `[{}]`, `[] []`, `[{"text":"`, `[{"text":"\`, `[{"text":"\u`,
		`[{"text":"\u1`, `[{"text":"\u123`, "[\"\xff\"]",
	} {
		f.Add([]byte(raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 131072 {
			t.Skip()
		}
		query, _ := completionQueryFixture(t)
		before := bytes.Clone(raw)
		items, err := DecodeCompletionItems(query, raw)
		if !bytes.Equal(raw, before) {
			t.Fatal("decoder changed caller bytes")
		}
		if err != nil {
			if len(items) != 0 {
				t.Fatal("invalid whole reply returned partial candidates")
			}
			return
		}
		encoded, err := EncodeCompletionItems(query, items)
		if err != nil || len(encoded) > 65536 || !json.Valid(encoded) || len(items) > 128 || !utf8.Valid(raw) {
			t.Fatalf("successful decoding violates wire limits: %v", err)
		}
		for _, item := range items {
			if item.From < query.ArgumentStart || item.To < item.From || item.To > len(query.Line) || !utf8.ValidString(query.Line[:item.From]) || !utf8.ValidString(query.Line[:item.To]) {
				t.Fatal("decoded replacement splits its argument or a rune")
			}
			fields := []string{item.Text}
			if item.Label != nil {
				fields = append(fields, *item.Label)
			}
			if item.Detail != nil {
				fields = append(fields, *item.Detail)
			}
			for _, field := range fields {
				if !utf8.ValidString(field) || strings.ContainsFunc(field, unicode.IsControl) {
					t.Fatal("decoded presentation contains invalid UTF-8 or a control")
				}
			}
		}
	})
}
