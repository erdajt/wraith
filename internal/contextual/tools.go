package contextual

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/runner"
)

// ToolRequest is one tool call from the model: an extension tool, or a task tool that reads or stops a tracked job.
// offset is the task tools' one-based line cursor; the embedded query keeps the from field of blocks stored by older builds.
type ToolRequest struct {
	Tool      string          `json:"tool"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Offset    int64           `json:"offset,omitempty"`
	runner.Query
}

// a job id may be given in part, from six characters on; the workspace completes it when it names one job.
var commandID = regexp.MustCompile(`^[a-f0-9]{6,24}$`)

// Lines returns the output query a task_output or task_search request describes.
func (r ToolRequest) Lines() runner.Query {
	query := r.Query
	query.From = r.Offset
	return query
}

// validateTask checks the name, id, fields and bounds of a task tool request.
// names removed with polling are refused with the replacement, because the model reads that message as its correction.
func validateTask(r *ToolRequest) error {
	search, tail := r.Pattern != "" || r.Regex || r.IgnoreCase || r.Before != 0 || r.After != 0, false
	switch r.Tool {
	case "poll", "output", "read_output":
		return errors.New(r.Tool + " was removed: a notification arrives when a job finishes, so never poll; read lines with task_output, search with task_search and stop a job with task_stop")
	case "task_stop":
		if search || r.Offset != 0 || r.Limit != 0 {
			return errors.New("task_stop takes only an id")
		}
	case "task_output":
		if search {
			return errors.New("task_output takes id, offset and limit; search with task_search")
		}
		if r.Offset < -200 {
			return errors.New("a negative offset counts back from the last line, at most 200 lines")
		}
		tail = r.Offset < 0
	case "task_search":
		if r.Pattern == "" {
			return errors.New("task_search requires a pattern")
		}
	default:
		return errors.New("unknown tool; use task_output, task_search, task_stop or an extension tool")
	}

	if !commandID.MatchString(r.ID) {
		return errors.New("invalid command id")
	}
	if r.From != 0 {
		return errors.New("task tools take offset, a one-based line number, instead of from")
	}
	if len(r.Pattern) > 4096 || r.Offset < 0 && !tail || r.Before < 0 || r.Before > 10 || r.After < 0 || r.After > 10 || r.Limit < 0 || r.Limit > 200 {
		return errors.New("invalid output query bounds")
	}
	return nil
}

// ModernizeTools rewrites the tool requests an older build stored in an assistant message in the current vocabulary.
// it is for the history sent to the model, which then never sees, and so never copies, the removed tool names.
// stored text, suggestions, incomplete blocks and anything the user wrote are left as they are.
func ModernizeTools(content string) string {
	var out strings.Builder
	position := 0
	for _, section := range commandSections(content, "wraith-tool") {
		var request ToolRequest
		if !section.complete || section.suggestion || decodeObject(section.text, &request) != nil || request.Tool != "poll" && request.Tool != "output" {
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

// modernize renames a legacy poll or output request and moves its line cursor to offset.
func (r *ToolRequest) modernize() {
	if r.Tool != "poll" && r.Tool != "output" {
		return
	}
	r.Offset, r.From = r.From, 0
	if r.Tool == "output" && r.Pattern != "" {
		r.Tool = "task_search"
		return
	}
	r.Tool = "task_output"
	r.Pattern, r.Regex, r.IgnoreCase, r.Before, r.After = "", false, false, 0, 0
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
		if decoded.Tool == "extension" {
			if !modeltool.ValidName(decoded.Name) {
				return nil, errors.New("invalid extension tool name")
			}
			if err := modeltool.ValidateArguments(decoded.Arguments); err != nil {
				return nil, err
			}
		} else if err := validateTask(&decoded); err != nil {
			return nil, err
		}
		request = &decoded
	}

	return request, nil
}

// displayTools replaces internal output requests with readable status labels.
func displayTools(content string, answered bool) string {
	var out strings.Builder
	position := 0

	for _, section := range commandSections(content, "wraith-tool") {
		out.WriteString(content[position:section.start])

		if section.complete {
			var request ToolRequest
			if err := decodeObject(section.text, &request); err == nil {
				if answered {
					// said again, with the result, by the row below.
				} else if request.Tool == "extension" {
					out.WriteString("[tool · " + request.Name + "]\n")
				} else {
					out.WriteString("[" + request.Tool + " · command " + request.ID + "]\n")
				}
			} else {
				out.WriteString("[invalid output request]\n")
			}
		} else {
			out.WriteString("[output request is incomplete]\n")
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
	if request.Tool == "extension" {
		return catalog.Validate(request.Name, request.Arguments)
	}
	return validateTask(request)
}
