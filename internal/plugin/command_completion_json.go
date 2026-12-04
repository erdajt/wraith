package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// DecodeCompletionItems rejects ambiguous JSON before applying the shared result rules.
func DecodeCompletionItems(query CompletionQuery, raw json.RawMessage) ([]CompletionItem, error) {
	if len(raw) > 65536 || !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, errors.New("invalid completion result json")
	}
	if err := validateJSONEscapes(string(raw)); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('[') {
		return nil, errors.New("completion result requires an array")
	}
	items := make([]CompletionItem, 0)
	for decoder.More() {
		if len(items) == 128 {
			return nil, errors.New("completion item limit exceeded")
		}
		item, err := decodeCompletionItem(decoder)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, errors.New("invalid completion array")
	}
	if _, err := EncodeCompletionItems(query, items); err != nil {
		return nil, err
	}
	return items, nil
}

// decodeCompletionItem checks field identity and types before constructing a candidate.
func decodeCompletionItem(decoder *json.Decoder) (CompletionItem, error) {
	var item CompletionItem
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return item, errors.New("completion item requires an object")
	}
	seen := make(map[string]bool, 5)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return item, errors.New("invalid completion item field")
		}
		name, ok := token.(string)
		if !ok || seen[name] {
			return item, errors.New("duplicate or invalid completion item field")
		}
		seen[name] = true
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return item, errors.New("invalid completion item value")
		}
		switch name {
		case "text":
			err = json.Unmarshal(raw, &item.Text)
		case "from":
			err = json.Unmarshal(raw, &item.From)
		case "to":
			err = json.Unmarshal(raw, &item.To)
		case "label":
			err = json.Unmarshal(raw, &item.Label)
		case "detail":
			err = json.Unmarshal(raw, &item.Detail)
		default:
			return item, errors.New("unknown completion item field")
		}
		if err != nil {
			return item, errors.New("invalid completion item value type")
		}
	}
	if _, err := decoder.Token(); err != nil || !seen["text"] || !seen["from"] || !seen["to"] {
		return item, errors.New("completion item requires text, from and to")
	}
	return item, nil
}
