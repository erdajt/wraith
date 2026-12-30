package contextual

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
)

// ToolRequest is one call to an extension tool.
type ToolRequest struct {
	Tool      string          `json:"tool"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// requestedTool finds the one complete tool request of an answer and the block it was found in. a command in the block
// older builds had for one is no request, and is not passed over either.
func requestedTool(content string) (request *ToolRequest, found commandSection, err error) {
	if asksEarlier(content) {
		return nil, found, &ActionProtocolError{Block: true}
	}
	for _, section := range commandSections(content, "wraith-tool") {
		if !section.complete || section.suggestion {
			continue
		}

		var decoded ToolRequest
		if err := decodeObject(section.text, &decoded); err != nil {
			return nil, found, err
		}
		if decoded.Tool != "extension" {
			return nil, found, errors.New("unknown tool; request an advertised tool as {\"tool\":\"extension\",\"name\":\"...\",\"arguments\":{}}")
		}
		if !modeltool.ValidName(decoded.Name) {
			return nil, found, errors.New("invalid extension tool name")
		}
		if err := modeltool.ValidateArguments(decoded.Arguments); err != nil {
			return nil, found, err
		}

		if request != nil {
			return nil, found, errors.New("request one tool at a time")
		}
		request, found = &decoded, section
	}

	return request, found, nil
}

// displayTools replaces tool requests with readable status labels.
// an answered request gets no label: the row below says it again, with what came of it.
func displayTools(content string, answered bool) string {
	var out strings.Builder
	position := 0

	for _, section := range commandSections(content, "wraith-tool") {
		out.WriteString(content[position:section.start])

		if section.complete {
			if request, err := readRequest(section.text); err == nil {
				if request.Name == CommandTool {
					out.WriteString(displayCommand(string(request.Arguments), answered))
				} else if !answered {
					out.WriteString("[tool · " + request.Name + "]\n")
				}
			} else {
				out.WriteString(unrun(section.text, err.Error(), "[invalid tool request]"))
			}
		} else if strings.Contains(section.text, `"`+CommandTool+`"`) {
			out.WriteString("[command request is incomplete]\n")
		} else {
			out.WriteString("[tool request is incomplete]\n")
		}
		position = section.end
	}

	out.WriteString(content[position:])
	return out.String()
}
