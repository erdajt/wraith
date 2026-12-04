package plugin

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestCompletionItemsRoundTrip preserves replacements, optional presentation and an explicit empty array.
func TestCompletionItemsRoundTrip(t *testing.T) {
	query, _ := completionQueryFixture(t)
	label, detail := "café", "a\u200db"
	items := []CompletionItem{
		{Text: "", From: 7, To: 12},
		{Text: "<&>", From: 12, To: 12, Label: &label, Detail: &detail},
	}
	raw, err := EncodeCompletionItems(query, items)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeCompletionItems(query, raw)
	if err != nil || !reflect.DeepEqual(decoded, items) {
		t.Fatalf("replacement roundtrip changed values: %+v, %v", decoded, err)
	}
	if !bytes.Contains(raw, []byte(`\u003c`)) {
		t.Fatal("canonical encoding did not include HTML escaping")
	}
	*decoded[1].Label = "changed"
	if label != "café" {
		t.Fatal("decoded presentation retained caller pointers")
	}

	for _, empty := range [][]CompletionItem{nil, {}} {
		raw, err := EncodeCompletionItems(query, empty)
		if err != nil || string(raw) != "[]" {
			t.Fatalf("empty candidates were not an array: %s, %v", raw, err)
		}
	}
}

// TestCompletionItemsRejectInvalidFields applies byte, control and rune-boundary rules to every item.
func TestCompletionItemsRejectInvalidFields(t *testing.T) {
	query, _ := completionQueryFixture(t)
	for _, test := range []struct {
		name string
		item CompletionItem
	}{
		{"before argument", CompletionItem{Text: "x", From: 6, To: 7}},
		{"reversed", CompletionItem{Text: "x", From: 12, To: 7}},
		{"past end", CompletionItem{Text: "x", From: 7, To: len(query.Line) + 1}},
		{"rune start", CompletionItem{Text: "x", From: 11, To: 12}},
		{"rune end", CompletionItem{Text: "x", From: 7, To: 11}},
		{"negative", CompletionItem{Text: "x", From: -1, To: 7}},
		{"text bytes", CompletionItem{Text: strings.Repeat("é", 512) + "x", From: 7, To: 7}},
		{"invalid utf8", CompletionItem{Text: "\xff", From: 7, To: 7}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := EncodeCompletionItems(query, []CompletionItem{test.item}); err == nil {
				t.Fatal("invalid replacement accepted")
			}
		})
	}

	for _, field := range []string{"text", "label", "detail"} {
		for _, value := range []string{"\x00", "\t", "\n", "\x1b", "\x7f", "\u0085", "\xff"} {
			item := CompletionItem{Text: "valid", From: 7, To: 7}
			switch field {
			case "text":
				item.Text = value
			case "label":
				item.Label = &value
			case "detail":
				item.Detail = &value
			}
			if _, err := EncodeCompletionItems(query, []CompletionItem{item}); err == nil {
				t.Errorf("%s accepted invalid presentation %q", field, value)
			}
		}
	}

	label, detail := strings.Repeat("é", 256), strings.Repeat("x", 512)
	item := CompletionItem{Text: strings.Repeat("é", 512), From: 7, To: 12, Label: &label, Detail: &detail}
	if _, err := EncodeCompletionItems(query, []CompletionItem{item}); err != nil {
		t.Fatalf("exact presentation byte limits rejected: %v", err)
	}
	label += "x"
	if _, err := EncodeCompletionItems(query, []CompletionItem{item}); err == nil {
		t.Fatal("513-byte label accepted")
	}
	label, detail = "valid", detail+"x"
	if _, err := EncodeCompletionItems(query, []CompletionItem{item}); err == nil {
		t.Fatal("513-byte detail accepted")
	}
}

// TestCompletionItemsEncodedLimits measures the actual wire bytes independently of the codec.
func TestCompletionItemsEncodedLimits(t *testing.T) {
	query, _ := completionQueryFixture(t)
	items := make([]CompletionItem, 128)
	for index := range items {
		items[index] = CompletionItem{Text: "x", From: 7, To: 7}
	}
	if _, err := EncodeCompletionItems(query, items); err != nil {
		t.Fatalf("128 items rejected: %v", err)
	}
	if _, err := EncodeCompletionItems(query, append(items, items[0])); err == nil {
		t.Fatal("129 items accepted")
	}
	for _, count := range []int{128, 129} {
		wireItems := append([]CompletionItem{}, items...)
		if count == 129 {
			wireItems = append(wireItems, items[0])
		}
		raw, err := json.Marshal(wireItems)
		if err != nil || len(raw) >= 65536 {
			t.Fatal("item-count fixture exceeded its independent byte budget")
		}
		decoded, err := DecodeCompletionItems(query, raw)
		if count == 128 && (err != nil || len(decoded) != count) || count == 129 && (err == nil || len(decoded) != 0) {
			t.Fatalf("native item count %d: decoded=%d err=%v", count, len(decoded), err)
		}
	}

	items = make([]CompletionItem, 64)
	for index := range items {
		items[index] = CompletionItem{Text: strings.Repeat("x", 990), From: 7, To: 7}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	remaining := 65536 - len(raw)
	for index := range items {
		count := min(1024-len(items[index].Text), remaining)
		items[index].Text += strings.Repeat("x", count)
		remaining -= count
	}
	raw, err = json.Marshal(items)
	if err != nil || remaining != 0 || len(raw) != 65536 {
		t.Fatalf("invalid independent byte-limit fixture: bytes=%d remaining=%d err=%v", len(raw), remaining, err)
	}
	encoded, err := EncodeCompletionItems(query, items)
	if err != nil || !bytes.Equal(encoded, raw) {
		t.Fatalf("exact encoded limit rejected: %v", err)
	}
	if _, err := DecodeCompletionItems(query, raw); err != nil {
		t.Fatalf("exact raw limit rejected: %v", err)
	}
	items[len(items)-1].Text += "x"
	if len(items[len(items)-1].Text) > 1024 {
		t.Fatal("aggregate overflow fixture also overflowed its individual field")
	}
	if _, err := EncodeCompletionItems(query, items); err == nil {
		t.Fatal("65537 encoded bytes accepted")
	}
}
