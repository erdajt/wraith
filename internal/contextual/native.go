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
		return "Execution mode: agent.\n" + acting + "To run a shell command, " + policy + "\n" + waited + "For long work set background to true: " + background + "\n" + notification + "\n" + closing
	}
	return "Execution mode: blocks.\nPresent suggested commands in ordinary shell code blocks for the user to inspect, edit or run. To ask for one to be run, " + policy + `
Output stays private unless the user shares it. Do not assume a command succeeded or infer hidden output, and do not continue on your own: wait for the user, shared results or a requested completion notice.
A request waits in the conversation until the user opens it; a file you ask a tool to read reaches you, and a change you ask a tool to make is written, only once they allow it.
` + notification
}

const (
	storedAsText  = "The application stores calls as ordinary assistant text and returns results as wraith notifications with durable job ids. Later requests contain this normalized transcript, not native tool-result messages. Provider call ids are not job ids."
	storedAsCalls = "Function calls are replayed with their results. Results are wraith notifications with durable job ids; call ids are not job ids. Later job updates arrive as further notifications. Older calls may appear as request blocks; make new requests with functions, never blocks."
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
		text, call, err := Take(content)
		if err != nil || call == nil {
			continue
		}
		if !slices.ContainsFunc(tools, func(tool ollama.Tool) bool { return tool.Function.Name == call.Name }) {
			continue
		}
		call.ID = "call_" + strconv.Itoa(i)
		out[i].Content, out[i].Call = text, call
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
		Name: CommandTool, Description: "request user approval for one concrete shell command; this does not execute it",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command","reason"],"properties":{"title":{"type":"string","maxLength":60,"description":"three to six words naming the step; the user sees it while the command runs"},"command":{"type":"string"},"reason":{"type":"string"},"background":{"type":"boolean","description":"run in the background; agent mode sends a launch receipt and completion notice, blocks mode follows output sharing"},"notify":{"type":"boolean","description":"run in background and resume on completion without a launch receipt; overrides background, preserves output sharing"}}}`),
	}}}
}

// CheckCall holds a native call to the rules of its kind and returns it as it is kept.
func CheckCall(mode string, call session.Call, catalog *modeltool.Catalog) (session.Call, error) {
	if call.Name != CommandTool {
		return call, ValidateTool(&ToolRequest{Tool: "extension", Name: call.Name, Arguments: call.Arguments}, mode, catalog)
	}
	if mode != "agent" && mode != "blocks" {
		return call, errors.New("command requests are unavailable in this request")
	}
	request, err := decodeRequest(string(call.Arguments))
	if err != nil {
		return call, err
	}
	if unfilled(request.Command) {
		return call, errors.New("native command contains unresolved placeholders; ask for missing values instead")
	}
	call.Arguments, err = json.Marshal(request)
	return call, err
}

// NormalizeAction converts one complete native request into the validated conversation format.
func NormalizeAction(mode, content string, calls []session.Call, catalogs ...*modeltool.Catalog) (string, error) {
	if len(calls) != 1 {
		return "", errors.New("request exactly one native action per response")
	}
	if len(commandSections(content, "wraith-run"))+len(commandSections(content, "wraith-tool")) > 0 || UnclearCommandIntent(content) != nil {
		return "", errors.New("do not mix native actions with text action requests")
	}

	var catalog *modeltool.Catalog
	if len(catalogs) > 0 {
		catalog = catalogs[0]
	}
	call, err := CheckCall(mode, calls[0], catalog)
	if err != nil {
		return "", err
	}
	canonical := Put(session.Message{Role: "assistant", Content: content, Call: &call})
	if _, taken, err := Take(canonical); err != nil || taken == nil || !strings.HasPrefix(canonical, content) {
		return "", errors.New("close prose code fences before requesting a native action")
	}
	return canonical, nil
}
