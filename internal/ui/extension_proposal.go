package ui

import (
	"encoding/json"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
)

// resolveToolArguments expands string values without turning private data into JSON syntax or field names.
// a reference to a variable nobody set refuses the call, unless the tool takes free text: there it is text like
// any other and stays as written. a tool that asked for the references gets the arguments as they are.
func resolveToolArguments(arguments json.RawMessage, snapshot variables.Snapshot, schema *modeltool.Schema, definition plugin.ToolDefinition) (json.RawMessage, error) {
	if err := schema.Validate(arguments); err != nil {
		return nil, err
	}
	encoded, err := modeltool.TransformArguments(arguments, func(value string) (string, error) {
		if _, err := snapshot.Validate(value, true); err != nil && !definition.FreeText {
			return "", err
		}
		if definition.References {
			return value, nil
		}
		resolved, _ := snapshot.Expand(value)
		return resolved, nil
	})
	if err == nil {
		err = schema.Validate(encoded)
	}
	return encoded, err
}
