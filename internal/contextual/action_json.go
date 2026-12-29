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

type ActionProtocolError struct{ Target string }

// Error describes a request sent through the wrong action channel.
func (e *ActionProtocolError) Error() string {
	switch e.Target {
	case "output":
		return "tool request sent as a command request"
	case "command":
		return "command object without its tool and name"
	case "intent":
		return "command object needs an explicit execution or example format"
	case "tool":
		return "tool object in the text of the answer"
	default:
		return "action request used the wrong channel"
	}
}

// Correction returns model feedback for correcting the action channel, which a model that calls functions corrects by
// calling one.
func (e *ActionProtocolError) Correction(native bool) string {
	switch {
	case native && e.Target == "tool":
		return "A tool object in your text requests nothing, and nothing from the rejected answer was run. To make the call, call the tool it names as a function, with your actual arguments. If you meant only to show an example, say so in words instead."
	case native && e.Target != "":
		return "Clarify whether you intend to run a command or only to show one. Nothing from the rejected answer was run. To run it, call request_command as a function with the command and its reason. For an example, use an ordinary sh fence."
	}
	switch e.Target {
	case "output":
		return "This is a tool request. Keep the object and place it in a fenced wraith-tool block. Do not wrap it in a command or request shell execution."
	case "command":
		return "A shell command is requested with this object in a fenced wraith-tool block, with your actual values: " + commandForm + ". Nothing from the rejected answer was executed."
	case "intent":
		return "Clarify whether you intend to request execution or only illustrate a command. Nothing from the rejected answer was executed. For an example, use an ordinary sh fence with shell text only. Only when requesting execution, use this exact block structure with your actual command and reason:\n```wraith-tool\n" + commandForm + "\n```\nDo not wrap the request marker in a text, json or shell fence. Do not request execution for hypothetical or incomplete examples. To show the format itself, say it in words."
	case "tool":
		return "A tool object outside a request block requests nothing, and nothing from the rejected answer was run. To request the tool, answer with the object alone in a fenced wraith-tool block, in this exact structure with the advertised name and your actual arguments:\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"<advertised name>\",\"arguments\":{}}\n```\nDo not wrap the block in a text or json fence. If you meant only to show an example, say so in words instead."
	default:
		return ""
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

	switch out.(type) {
	case *CommandRequest:
		if seen["tool"] && !seen["command"] {
			return &ActionProtocolError{Target: "output"}
		}
	case *ToolRequest:
		if seen["command"] && !seen["tool"] {
			return &ActionProtocolError{Target: "command"}
		}
	}

	d = json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err = d.Decode(out); err != nil {
		return errors.New("invalid action fields or value types" + misfit(text, out))
	}
	if request, ok := out.(*ToolRequest); ok {
		for field := range seen {
			extensionField := field == "name" || field == "arguments"
			if field != "tool" && ((request.Tool == "extension" && !extensionField) || (request.Tool != "extension" && extensionField)) {
				return errors.New("a tool request holds these three fields and nothing else: {\"tool\":\"extension\",\"name\":\"...\",\"arguments\":{}}")
			}
		}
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
