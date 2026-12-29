package contextual

import (
	"encoding/json"
	"errors"
	"slices"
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
// every field given travels: one the tool does not have is refused by its schema with a correction, not dropped.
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

// command reads the command a request asks for, or nothing when it is one for another tool.
func (r *ToolRequest) command() (*CommandRequest, error) {
	if r.Name != CommandTool {
		return nil, nil
	}
	return decodeRequest(string(r.Arguments))
}

// ModernizeTools rewrites the requests an older build stored in an assistant message in today's shape: a command in
// a block of its own, and a tool with its fields beside its name.
// it is for the history sent to the model, which then finds no shape there to copy that is gone.
// suggestions, incomplete blocks and anything the user wrote are left as they are.
func ModernizeTools(content string) string {
	sections := append(commandSections(content, "wraith-run"), commandSections(content, "wraith-tool")...)
	slices.SortFunc(sections, func(a, b commandSection) int { return a.start - b.start })
	var out strings.Builder
	position := 0
	for _, section := range sections {
		if !section.complete || section.suggestion {
			continue
		}
		var request ToolRequest
		if command, err := decodeRequest(section.text); err == nil {
			request = ToolRequest{Tool: "extension", Name: CommandTool}
			request.Arguments, _ = json.Marshal(command)
		} else if decodeObject(section.text, &request) != nil || earlier[request.Tool] == "" {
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

// RequestedTool extracts one complete tool request without granting execution authority. a command with a value to
// fill in is an example.
func RequestedTool(content string) (*ToolRequest, error) {
	request, _, err := requestedTool(content)
	return request, err
}

// requestedTool is RequestedTool with the block it was found in.
func requestedTool(content string) (request *ToolRequest, found commandSection, err error) {
	for _, section := range commandSections(content, "wraith-tool") {
		if !section.complete || section.suggestion {
			continue
		}

		var decoded ToolRequest
		if err := decodeObject(section.text, &decoded); err != nil {
			return nil, found, err
		}
		decoded.modernize()
		if decoded.Tool != "extension" {
			return nil, found, errors.New("unknown tool; request an advertised tool as {\"tool\":\"extension\",\"name\":\"...\",\"arguments\":{}}")
		}
		if decoded.Name != CommandTool && !modeltool.ValidName(decoded.Name) {
			return nil, found, errors.New("invalid extension tool name")
		}
		if err := modeltool.ValidateArguments(decoded.Arguments); err != nil {
			return nil, found, err
		}
		command, err := decoded.command()
		if err != nil {
			return nil, found, err
		}
		if command != nil && unfilled(command.Command) {
			continue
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
			var request ToolRequest
			err := decodeObject(section.text, &request)
			if err == nil {
				request.modernize()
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
