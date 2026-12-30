package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// invocationPayload validates detached wire values before they enter a retained queue or Lua. the limit is on the text
// they hold: escaped for the wire, the same text can be six times as long.
func invocationPayload(data json.RawMessage) (json.RawMessage, error) {
	if len(data) == 0 {
		return json.RawMessage("null"), nil
	}
	if len(data) > 8<<20 || !utf8.Valid(data) {
		return nil, errors.New("invocation payload exceeds 8 mib or contains invalid utf8")
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, errors.New("invalid invocation json payload")
	}
	if err := validateJSONEscapes(string(data)); err != nil {
		return nil, err
	}
	nodes, size := 0, 0
	var visit func(any, int) bool
	visit = func(value any, depth int) bool {
		nodes++
		if nodes > 16384 || depth > 32 {
			return false
		}
		switch value := value.(type) {
		case string:
			size += len(value)
			return size <= 1<<20
		case []any:
			for _, child := range value {
				if !visit(child, depth+1) {
					return false
				}
			}
		case map[string]any:
			for key, child := range value {
				size += len(key)
				if !visit(child, depth+1) {
					return false
				}
			}
		}
		return size <= 1<<20
	}
	if !visit(value, 0) {
		return nil, errors.New("invocation payload exceeds 1 mib of text, or its depth or item limits")
	}
	return bytes.Clone(data), nil
}
