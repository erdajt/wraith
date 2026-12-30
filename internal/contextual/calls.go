package contextual

import (
	"encoding/json"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

// Take separates an answer into its text and the one call written in it as a request block. an answer without a call is
// returned as it stands.
func Take(content string) (string, *session.Call, error) {
	tool, found, err := requestedTool(content)
	if err != nil || tool == nil {
		return content, nil, err
	}

	call := &session.Call{Name: tool.Name}
	call.Arguments, _ = json.Marshal(tool.Arguments)
	return strings.TrimSpace(content[:found.start] + content[found.end:]), call, nil
}

// Put writes an answer for a model without native calls: its text, then its call as the request block Take reads.
// the block comes first where the text ends inside a fence or a request of its own, which would swallow it.
func Put(m session.Message) string {
	if m.Call == nil || m.Role != "assistant" {
		return m.Content
	}
	data, _ := json.Marshal(ToolRequest{Tool: "extension", Name: m.Call.Name, Arguments: m.Call.Arguments})
	block := "```wraith-tool\n" + string(data) + "\n```\n"
	if m.Content == "" {
		return block
	}
	written := m.Content + "\n\n" + block
	if _, call, err := Take(written); err != nil || call == nil {
		return block + "\n" + m.Content
	}
	return written
}
