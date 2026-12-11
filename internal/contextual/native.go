package contextual

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// NativePolicy describes execution behavior without asking for text action markers; replayed says earlier calls are shown as calls.
func NativePolicy(mode string, replayed bool) string {
	stored := storedAsText
	if replayed {
		stored = storedAsCalls
	}
	several := "One call per answer."
	if mode == "agent" {
		several = "Several calls in one answer are asked and run one after another, in your order; if one is declined, those after it are dropped and you are told."
	}
	policy := `call request_command with the exact command and its reason; say first what it does. ` + runs + ` ` + several + ` Never write the same request as JSON or a block in prose. ` + asking + ` To show a command without running it, use an ordinary sh fence and no call.
` + stored
	if mode == "agent" {
		return "Execution mode: agent.\n" + acting + "To run a shell command, " + policy + "\n" + waited + "For long work set background to true: " + background + "\n" + closing
	}
	return "Execution mode: blocks.\nPresent suggested commands in ordinary shell code blocks for the user to inspect, edit or run. To ask for one to be run, " + policy + `
Output stays private unless the user shares it. Do not assume a command succeeded or infer hidden output, and do not continue on your own: wait for the user or shared results.
A request waits in the conversation until the user opens it; a file you ask a tool to read reaches you, and a change you ask a tool to make is written, only once they allow it.`
}

const (
	storedAsText  = "The application stores calls as ordinary assistant text and returns results as wraith notifications with durable job ids. Later requests contain this normalized transcript, not native tool-result messages. Provider call ids are not job ids."
	storedAsCalls = "Your earlier function calls stand in this conversation as the calls they were, each followed by its result. A result is a wraith notification and names a durable job id; a call id is not a job id. What a job does later arrives as a further wraith notification. A request block written into an answer is how an older part of the conversation may show a call; never write one yourself: call the function."
)

// NativeHistory shows each earlier request that wraith answered as the native call and tool result it was.
func NativeHistory(messages []session.Message, tools []ollama.Tool) []session.Message {
	out := append([]session.Message(nil), messages...)
	for i := 0; i+1 < len(out); i++ {
		if out[i].Role != "assistant" || !out[i+1].Automated {
			continue
		}
		content := out[i].Content
		sections := append(commandSections(content, "wraith-run"), commandSections(content, "wraith-tool")...)
		if len(sections) != 1 || !sections[0].complete || sections[0].suggestion {
			continue
		}
		call := &session.Call{ID: "call_" + strconv.Itoa(i)}
		if command, err := RequestedCommand(content); err == nil && command != nil {
			call.Name = "request_command"
			call.Arguments, _ = json.Marshal(command)
		} else if tool, err := RequestedTool(content); err == nil && tool != nil && tool.Tool == "extension" {
			call.Name, call.Arguments = tool.Name, tool.Arguments
		}
		if !slices.ContainsFunc(tools, func(tool ollama.Tool) bool { return tool.Function.Name == call.Name }) {
			continue
		}
		out[i].Content = strings.TrimSpace(content[:sections[0].start] + content[sections[0].end:])
		out[i].Call = call
		out[i+1].Role, out[i+1].Call = "tool", &session.Call{ID: call.ID, Name: call.Name}
	}
	return out
}

// ActionTools returns the native request schemas available in the selected execution mode.
func ActionTools(mode string) []ollama.Tool {
	if mode != "agent" && mode != "blocks" {
		return nil
	}
	return []ollama.Tool{{Type: "function", Function: ollama.Function{
		Name: "request_command", Description: "request user approval for one concrete shell command; this does not execute it",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command","reason"],"properties":{"title":{"type":"string","maxLength":60,"description":"three to six words naming the step; the user sees it while the command runs"},"command":{"type":"string"},"reason":{"type":"string"},"background":{"type":"boolean","description":"true for long-running work: return a receipt at once and notify on completion instead of waiting"}}}`),
	}}}
}

// NormalizeAction converts one complete native request into the validated conversation format.
func NormalizeAction(mode, content string, calls []ollama.Call, catalogs ...*modeltool.Catalog) (string, error) {
	if len(calls) != 1 {
		return "", errors.New("request exactly one native action per response")
	}
	if len(commandSections(content, "wraith-run"))+len(commandSections(content, "wraith-tool")) > 0 || UnclearCommandIntent(content) != nil {
		return "", errors.New("do not mix native actions with text action requests")
	}

	call := calls[0]
	marker := ""
	var value any
	switch call.Name {
	case "request_command":
		if mode != "agent" && mode != "blocks" {
			return "", errors.New("command requests are unavailable in this request")
		}
		request, err := decodeRequest(string(call.Arguments))
		if err != nil {
			return "", err
		}
		if unfilled(request.Command) {
			return "", errors.New("native command contains unresolved placeholders; ask for missing values instead")
		}
		marker, value = "wraith-run", request
	default:
		var catalog *modeltool.Catalog
		if len(catalogs) > 0 {
			catalog = catalogs[0]
		}
		request := &ToolRequest{Tool: "extension", Name: call.Name, Arguments: call.Arguments}
		if err := ValidateTool(request, mode, catalog); err != nil {
			return "", err
		}
		marker, value = "wraith-tool", request
	}

	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	canonical := content + "\n\n```" + marker + "\n" + string(data) + "\n```\n"
	if marker == "wraith-run" {
		request, err := RequestedCommand(canonical)
		if err != nil || request == nil {
			return "", errors.New("close prose code fences before requesting a native action")
		}
	} else {
		request, err := RequestedTool(canonical)
		if err != nil || request == nil {
			return "", errors.New("close prose code fences before requesting a native action")
		}
	}
	return canonical, nil
}
