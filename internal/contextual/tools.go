package contextual

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/runner"
)

// ToolRequest is one call to an extension tool.
// the fields after Arguments are read only from blocks an older build stored, when the tools that read and stop
// a job were part of the request format; modernize turns such a block into the call it means today.
type ToolRequest struct {
	Tool      string          `json:"tool"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	ID        string          `json:"id,omitempty"`
	Offset    int64           `json:"offset,omitempty"`
	runner.Query
}

// earlier names the tool that took over each name the request format once had for reading and stopping a job.
var earlier = map[string]string{"poll": "task_output", "output": "task_output", "read_output": "task_output", "task_output": "task_output", "task_search": "task_search", "task_stop": "task_stop"}

// modernize rewrites a request in the shape older builds used, the tool's own name with its fields beside it,
// as the call to the extension tool of that name. a request already in today's shape is left alone.
func (r *ToolRequest) modernize() {
	name, legacy := earlier[r.Tool]
	if !legacy {
		return
	}
	if r.Tool == "output" && r.Pattern != "" {
		name = "task_search"
	}
	offset := r.Offset
	if offset == 0 {
		offset = r.From
	}
	// every field that was given travels, whatever the tool: one that does not belong to it is then refused
	// by the tool's schema with a correction, not dropped without a word.
	arguments := map[string]any{"id": r.ID}
	set := func(key string, value any, given bool) {
		if given {
			arguments[key] = value
		}
	}
	set("offset", offset, offset != 0)
	set("limit", r.Limit, r.Limit != 0)
	set("pattern", r.Pattern, r.Pattern != "")
	set("regex", true, r.Regex)
	set("ignore_case", true, r.IgnoreCase)
	set("before", r.Before, r.Before != 0)
	set("after", r.After, r.After != 0)
	data, _ := json.Marshal(arguments)
	*r = ToolRequest{Tool: "extension", Name: name, Arguments: data}
}

// ModernizeTools rewrites the tool requests an older build stored in an assistant message in today's shape.
// it is for the history sent to the model, which then never sees, and so never copies, a shape that is gone.
// suggestions, incomplete blocks and anything the user wrote are left as they are.
func ModernizeTools(content string) string {
	var out strings.Builder
	position := 0
	for _, section := range commandSections(content, "wraith-tool") {
		var request ToolRequest
		if !section.complete || section.suggestion || decodeObject(section.text, &request) != nil || earlier[request.Tool] == "" {
			continue
		}
		request.modernize()
		data, _ := json.Marshal(request)
		out.WriteString(content[position:section.start] + "```wraith-tool\n" + string(data) + "\n```\n")
		position = section.end
	}
	if position == 0 {
		return content
	}
	out.WriteString(content[position:])
	return out.String()
}

// RequestedTool extracts one complete tool request without granting execution authority.
func RequestedTool(content string) (*ToolRequest, error) {
	var request *ToolRequest
	for _, section := range commandSections(content, "wraith-tool") {
		if !section.complete || section.suggestion {
			continue
		}

		if request != nil {
			return nil, errors.New("request one tool at a time")
		}

		var decoded ToolRequest
		if err := decodeObject(section.text, &decoded); err != nil {
			return nil, err
		}
		decoded.modernize()
		if decoded.Tool != "extension" {
			return nil, errors.New("unknown tool; request an advertised tool as {\"tool\":\"extension\",\"name\":\"...\",\"arguments\":{}}")
		}
		if !modeltool.ValidName(decoded.Name) {
			return nil, errors.New("invalid extension tool name")
		}
		if err := modeltool.ValidateArguments(decoded.Arguments); err != nil {
			return nil, err
		}
		request = &decoded
	}

	return request, nil
}

// displayTools replaces tool requests with readable status labels.
func displayTools(content string, answered bool) string {
	var out strings.Builder
	position := 0

	for _, section := range commandSections(content, "wraith-tool") {
		out.WriteString(content[position:section.start])

		if section.complete {
			var request ToolRequest
			err := decodeObject(section.text, &request)
			if err == nil {
				request.modernize()
				if !answered {
					// an answered request is said again, with what came of it, by the row below.
					out.WriteString("[tool · " + request.Name + "]\n")
				}
			} else {
				out.WriteString(unrun(section.text, err.Error(), "[invalid tool request]"))
			}
		} else {
			out.WriteString("[tool request is incomplete]\n")
		}
		position = section.end
	}

	out.WriteString(content[position:])
	return out.String()
}

// ValidateTool checks mode and catalog membership before a model request reaches approval.
func ValidateTool(request *ToolRequest, mode string, catalog *modeltool.Catalog) error {
	if request == nil {
		return nil
	}
	if mode != "agent" {
		return errors.New("tool requests require agent execution mode")
	}
	if request.Tool != "extension" {
		return errors.New("unknown tool; request an advertised extension tool")
	}
	return catalog.Validate(request.Name, request.Arguments)
}
