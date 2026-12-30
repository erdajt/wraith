package contextual

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// what older builds wrote into the text of an answer is read here: a command in a block of its own, and a tool with its
// fields beside its name.

// CommandTool is the name of the call that asks for a shell command.
const CommandTool = "request_command"

type CommandRequest struct {
	Background bool   `json:"background,omitempty"`
	Notify     bool   `json:"notify,omitempty"`
	Command    string `json:"command"`
	Reason     string `json:"reason"`
	Title      string `json:"title,omitempty"`
}

// earlierRequest is a request of a tool with its fields beside its name.
type earlierRequest struct {
	ToolRequest
	ID     string `json:"id,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	runner.Query
}

// earlier names the tool that took over each name the request format once had for reading and stopping a job.
var earlier = map[string]string{"poll": "task_output", "output": "task_output", "read_output": "task_output", "task_output": "task_output", "task_search": "task_search", "task_stop": "task_stop"}

// modernize rewrites a request in the shape older builds used, the tool's own name with its fields beside it,
// as the call to the extension tool of that name, and says whether it was one.
// every field given travels: one the tool does not have is refused by its schema with a correction, not dropped.
func (r earlierRequest) modernize() (ToolRequest, bool) {
	name, legacy := earlier[r.Tool]
	if !legacy || r.Name != "" || r.Arguments != nil {
		return r.ToolRequest, false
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
	return ToolRequest{Tool: "extension", Name: name, Arguments: data}, true
}

// asksEarlier reports whether a text asks for a command in the block older builds had for one.
func asksEarlier(content string) bool {
	return slices.ContainsFunc(commandSections(content, "wraith-run"), func(section commandSection) bool {
		return section.complete && !placeholder.MatchString(section.text)
	})
}

// readRequest reads a request as it is written today, or as older builds wrote it.
func readRequest(text string) (ToolRequest, error) {
	var stored earlierRequest
	if decodeObject(text, &stored) == nil {
		if today, old := stored.modernize(); old {
			return today, nil
		}
	}
	var request ToolRequest
	err := decodeObject(text, &request)
	if err == nil && request.Tool != "extension" {
		err = errors.New("unknown tool")
	}
	return request, err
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
		var stored earlierRequest
		request, old := ToolRequest{Tool: "extension", Name: CommandTool}, true
		if command, err := decodeRequest(section.text); err == nil {
			request.Arguments, _ = json.Marshal(command)
		} else if old = decodeObject(section.text, &stored) == nil; old {
			request, old = stored.modernize()
		}
		if !old {
			continue
		}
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

// Lift takes the call out of an answer saved as text, older ways to write one included. an answer that wrote more
// than one request, or one that cannot be read, has no call and stays as it is, and so does a command with a value to
// fill in, which was an example.
func Lift(content string) (string, *session.Call) {
	content = ModernizeTools(content)
	sections := append(commandSections(content, "wraith-run"), commandSections(content, "wraith-tool")...)
	if len(sections) != 1 || !sections[0].complete || sections[0].suggestion {
		return content, nil
	}
	text, call, err := Take(content)
	if err != nil {
		return content, nil
	}
	if call != nil && call.Name == CommandTool {
		if command, err := Command(*call); err != nil || unfilled(command.Command) {
			return content, nil
		}
	}
	return text, call
}

// unfilled reports whether a command still holds a template slot such as <target> or {{host}}.
// quoted text and here-document bodies are the command's own data, where a tag or a payload is literal.
func unfilled(command string) bool {
	if stub.MatchString(command) {
		return true
	}
	if strings.Contains(command, "<<") {
		return false
	}
	var bare strings.Builder
	quote := rune(0)
	escaped := false
	for _, char := range command {
		switch {
		case escaped:
			escaped = false
		case char == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if char == quote {
				quote = 0
			}
		case char == '\'' || char == '"':
			quote = char
			bare.WriteRune(' ')
		default:
			bare.WriteRune(char)
		}
	}
	return slot.MatchString(bare.String())
}

// Command reads the command a call asks for.
func Command(call session.Call) (*CommandRequest, error) {
	return decodeRequest(string(call.Arguments))
}

// decodeRequest validates command text and its required reason.
func decodeRequest(text string) (*CommandRequest, error) {
	var r CommandRequest
	if err := decodeObject(text, &r); err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.Command) == "" || strings.TrimSpace(r.Reason) == "" {
		return nil, errors.New("command request is empty or contains terminal controls")
	}
	for _, char := range r.Command + r.Reason {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return nil, errors.New("command request is empty or contains terminal controls")
		}
	}
	return &r, nil
}
