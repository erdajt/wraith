package contextual

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

// CommandTool is the name of the call that asks for a shell command.
const CommandTool = "request_command"

// Take separates an answer into its text and the one call written in it as a request block. an answer without a
// call, or whose command still has a value to fill in, is returned as it stands.
func Take(content string) (string, *session.Call, error) {
	command, err := RequestedCommand(content)
	if err != nil {
		return content, nil, err
	}
	tool, err := RequestedTool(content)
	if err != nil {
		return content, nil, err
	}

	marker, call := "wraith-run", &session.Call{Name: CommandTool}
	switch {
	case command != nil && tool != nil:
		return content, nil, errors.New("request one command or tool per response")
	case command != nil:
		call.Arguments, _ = json.Marshal(command)
	case tool != nil:
		marker, call.Name = "wraith-tool", tool.Name
		call.Arguments, _ = json.Marshal(tool.Arguments)
	default:
		return content, nil, nil
	}

	for _, section := range commandSections(content, marker) {
		if section.complete && !section.suggestion {
			content = strings.TrimSpace(content[:section.start] + content[section.end:])
			break
		}
	}
	return content, call, nil
}

// Lift takes the call out of an answer saved as text, older ways to write one included. an answer that wrote more
// than one request, or one that cannot be read, has no call and stays as it is.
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
	return text, call
}

// Put writes an answer for a model without native calls: its text, then its call as the request block Take reads.
// the block comes first where the text ends inside a fence or a request of its own, which would swallow it.
func Put(m session.Message) string {
	if m.Call == nil || m.Role != "assistant" {
		return m.Content
	}
	marker, body := "wraith-run", any(m.Call.Arguments)
	if m.Call.Name != CommandTool {
		marker, body = "wraith-tool", ToolRequest{Tool: "extension", Name: m.Call.Name, Arguments: m.Call.Arguments}
	}
	data, _ := json.Marshal(body)
	block := "```" + marker + "\n" + string(data) + "\n```\n"
	if m.Content == "" {
		return block
	}
	written := m.Content + "\n\n" + block
	if _, call, err := Take(written); err != nil || call == nil {
		return block + "\n" + m.Content
	}
	return written
}
