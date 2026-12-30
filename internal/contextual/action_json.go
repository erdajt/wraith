package contextual

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
)

// ActionProtocolError is a request a model wrote where none is taken: as an object in its text, which names a tool or
// holds the arguments of Tool, or as a block whose object does not say which tool it asks for.
type ActionProtocolError struct {
	Tool  string
	Block bool
}

// Error describes a request that was written where none is taken.
func (e *ActionProtocolError) Error() string {
	switch {
	case e.Block:
		return "tool request without its tool and name"
	case e.Tool != "":
		return "arguments of " + e.Tool + " in the text of the answer"
	default:
		return "tool object in the text of the answer"
	}
}

// Correction tells a model how to make the call, which one that calls functions does by calling one.
func (e *ActionProtocolError) Correction(native bool) string {
	object, tool, name := "A tool object", "the tool it names", "<advertised name>"
	if e.Tool != "" {
		object, tool, name = "An object with the arguments of "+e.Tool, e.Tool, e.Tool
	}
	form := `{"tool":"extension","name":"` + name + `","arguments":{}}`
	example := " If you meant only to show an example, say so in words, or show a command alone in an ordinary sh fence."
	if e.Tool != "" {
		example = " If you meant only to show an example, write the same answer again."
	}
	switch {
	case native:
		return object + " in your text requests nothing, and nothing from the rejected answer was run. To make the call, call " + tool + " as a function, with your actual arguments." + example
	case e.Block:
		return "A tool is requested with this object in a fenced wraith-tool block, with the advertised name and your actual arguments: " + form + ". Nothing from the rejected answer was run."
	default:
		return object + " outside a request block requests nothing, and nothing from the rejected answer was run. To request the tool, answer with the object alone in a fenced wraith-tool block, in this exact structure with your actual name and arguments:\n```wraith-tool\n" + form + "\n```\nDo not wrap the block in a text or json fence." + example
	}
}

var errUnclosed = errors.New("unterminated action request: the object is not closed")

// decodeObject decodes a bounded action object, rejecting duplicate, unknown and mistyped fields.
func decodeObject(text string, out any) error {
	if len(text) > modeltool.MaxArguments {
		return fmt.Errorf("action request exceeds %d kib", modeltool.MaxArguments>>10)
	}

	d := json.NewDecoder(strings.NewReader(text))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return errors.New("action request must be an object")
	}

	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil && strings.TrimSpace(text[d.InputOffset():]) == "" {
			return errUnclosed
		}
		if err != nil {
			return errors.New("invalid action field")
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return errors.New("duplicate action field")
		}
		seen[name] = true
		var value json.RawMessage
		if err = d.Decode(&value); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return errUnclosed
		}
		if err != nil {
			return errors.New("invalid action value")
		}
		if string(value) == "null" {
			return errors.New("action fields cannot be null")
		}
	}

	if _, err = d.Token(); err != nil {
		return errUnclosed
	}
	rest := strings.TrimSpace(text[d.InputOffset():])
	text = text[:d.InputOffset()]
	switch braces := strings.Count(rest, "}"); {
	case rest == "" || rest == "}":
	case strings.Trim(rest, "} \t\r\n") == "":
		return fmt.Errorf("action request has trailing data: the object is complete, and %d closing braces follow it; remove them", braces)
	default:
		return errors.New("action request has trailing data: the block holds the one object and nothing after its closing brace")
	}

	if _, request := out.(*ToolRequest); request && !seen["tool"] {
		return &ActionProtocolError{Block: true}
	}

	d = json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err = d.Decode(out); err != nil {
		return errors.New("invalid action fields or value types" + misfit(text, out))
	}
	return nil
}

// misfit names the fields that keep a request object from its kind, and the fields the kind takes.
func misfit(text string, out any) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &fields) != nil {
		return ""
	}
	var wrong []string
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		var fresh any = &CommandRequest{}
		if _, tool := out.(*ToolRequest); tool {
			fresh = &ToolRequest{}
		}
		one, _ := json.Marshal(map[string]json.RawMessage{name: fields[name]})
		d := json.NewDecoder(bytes.NewReader(one))
		d.DisallowUnknownFields()
		if d.Decode(fresh) != nil {
			wrong = append(wrong, strconv.Quote(name))
		}
	}
	if len(wrong) == 0 {
		return ""
	}
	takes := "title, command, reason, background and notify"
	if _, tool := out.(*ToolRequest); tool {
		takes = "tool, name and arguments"
	}
	return ": " + strings.Join(wrong, ", ") + " is not a field of the request or has a value of the wrong type. the request takes " + takes
}
