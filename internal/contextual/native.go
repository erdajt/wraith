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

// Policy is what the assistant is told of running commands under a protocol.
func Policy(mode string) func(native, replayed bool) string {
	return func(native, replayed bool) string {
		switch {
		case native:
			return NativePolicy(mode, replayed)
		case mode == "agent":
			return AgentPrompt
		}
		return BlocksPrompt
	}
}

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

// NativeHistory shows each earlier call that wraith answered as the native call and tool result it was. every other
// call is written into the text of its answer.
func NativeHistory(messages []session.Message, tools []ollama.Tool) []session.Message {
	out := append([]session.Message(nil), messages...)
	for i := range out {
		if out[i].Role != "assistant" {
			if out[i].Role != "tool" {
				out[i].Call = nil
			}
			continue
		}

		text, call := out[i].Content, out[i].Call
		answered := i+1 < len(out) && out[i+1].Automated
		if call != nil {
			answered = answered && out[i+1].Call != nil && out[i+1].Call.ID == call.ID
		} else if text, call = Lift(text); call != nil {
			call.ID = "call_" + strconv.Itoa(i)
		}
		if call == nil || !answered || !slices.ContainsFunc(tools, func(tool ollama.Tool) bool { return tool.Function.Name == call.Name }) {
			out[i].Content, out[i].Call = Put(out[i]), nil
			continue
		}
		out[i].Content, out[i].Call = text, call
		out[i+1].Role, out[i+1].Call = "tool", &session.Call{ID: call.ID, Name: call.Name}
	}
	return out
}

// CommandOffer is the tool that asks for a shell command.
func CommandOffer() ollama.Offer {
	return ollama.Offer{Check: checkCommand, Definition: modeltool.Definition{
		Name: CommandTool, Description: "request user approval for one concrete shell command; this does not execute it",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command","reason"],"properties":{"title":{"type":"string","maxLength":60,"description":"three to six words naming the step; the user sees it while the command runs"},"command":{"type":"string"},"reason":{"type":"string"},"background":{"type":"boolean","description":"run in the background; agent mode sends a launch receipt and completion notice, blocks mode follows output sharing"},"notify":{"type":"boolean","description":"run in background and resume on completion without a launch receipt; overrides background, preserves output sharing"}}}`),
	}}
}

// checkCommand holds the arguments of a command to its rules. a title too long is shortened, which a schema cannot say.
func checkCommand(arguments json.RawMessage) (json.RawMessage, error) {
	request, err := decodeRequest(string(arguments))
	if err != nil {
		return arguments, err
	}
	if unfilled(request.Command) {
		return arguments, errors.New("native command contains unresolved placeholders; ask for missing values instead")
	}
	return json.Marshal(request)
}

// CheckCalls holds the native calls of an answer to the rules of the request and of their tools, and keeps each as it
// is stored. an answer does not also ask in its text.
func CheckCalls(request ollama.Request, content string, calls []session.Call) error {
	if len(calls) > 1 && request.OneCall {
		return errors.New("request exactly one native action per response")
	}
	if len(commandSections(content, "wraith-run"))+len(commandSections(content, "wraith-tool")) > 0 || UnclearCommandIntent(content) != nil {
		return errors.New("do not mix native actions with text action requests")
	}
	for i := range calls {
		offer, found := request.Offered(calls[i].Name)
		if !found {
			return errors.New("unknown extension tool; use an advertised function")
		}
		var err error
		if calls[i].Arguments, err = offer.Check(calls[i].Arguments); err != nil {
			return err
		}
		if !strings.HasPrefix(Put(session.Message{Role: "assistant", Content: content, Call: &calls[i]}), content) {
			return errors.New("close prose code fences before requesting a native action")
		}
	}
	return nil
}
