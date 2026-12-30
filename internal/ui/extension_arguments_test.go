package ui

import (
	"encoding/json"
	"testing"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
)

func TestExtensionArgumentsPreserveJSONStructureAcrossPrivateExpansion(t *testing.T) {
	schema, err := modeltool.Compile([]byte(`{"type":"object"}`))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "quote\"\nline"}}, nil)
	data, err := resolveToolArguments([]byte(`{"items":["wraith::TARGET",null,{},[]],"number":9007199254740991}`), snapshot, schema, plugin.ToolDefinition{})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Items  []json.RawMessage `json:"items"`
		Number json.Number       `json:"number"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	var value string
	if err = json.Unmarshal(result.Items[0], &value); err != nil || value != "quote\"\nline" || string(result.Items[1]) != "null" || string(result.Items[2]) != "{}" || string(result.Items[3]) != "[]" || result.Number.String() != "9007199254740991" {
		t.Fatalf("argument structure changed: %s, %v", data, err)
	}
	for _, invalid := range []string{`{"wraith::TARGET":"value"}`, `{"value":"wraith::UNKNOWN"}`, `{"value":1,"value":2}`} {
		if _, err = resolveToolArguments([]byte(invalid), snapshot, schema, plugin.ToolDefinition{}); err == nil {
			t.Fatalf("invalid argument accepted: %s", invalid)
		}
	}
	// a tool that takes free text keeps a reference nobody set as it is written, and still resolves the ones set.
	data, err = resolveToolArguments([]byte(`{"value":"wraith::UNKNOWN at wraith::TARGET"}`), snapshot, schema, plugin.ToolDefinition{FreeText: true})
	if err != nil || string(data) != `{"value":"wraith::UNKNOWN at quote\"\nline"}` {
		t.Fatalf("free text: %s, %v", data, err)
	}
}
