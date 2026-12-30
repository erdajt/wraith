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

// CallForm says how a call is written: by a model that calls functions, or by one that ends its answer with a block.
// replayed says that earlier calls are shown as calls.
func CallForm(native, replayed, one bool) string {
	private := " Write a private value as its wraith:: reference inside argument strings, never as a key."
	if !native {
		return `How to call: end the answer with one fenced wraith-tool block holding one JSON object: {"tool":"extension","name":"the name of the tool","arguments":{}}, with arguments that match the schema of the tool. One call per answer, and nothing after the block. Its result comes back as a wraith notification.` + private
	}

	several := " Several calls of one answer run one after another, in your order; if one is declined, those after it are dropped and you are told."
	if one {
		several = " One call per answer."
	}
	stored := " Earlier calls are stored as ordinary text and their results as wraith notifications, so later requests show no function calls or results. The id of a call is not a job id."
	if replayed {
		stored = " Earlier calls are shown with their results, which are wraith notifications; later news of a job arrives as a further notification. The id of a call is not a job id. An older call may appear as a block; make new ones as functions."
	}
	return "How to call: as a function call, never as JSON or a block in your text." + several + private + stored
}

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
		if call != nil {
			bringAnswer(out[i+1:], call.ID)
		}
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

// bringAnswer puts the answer of a call before the news that came while it was out: providers take nothing in between.
func bringAnswer(after []session.Message, id string) {
	for i, m := range after {
		if !m.Automated {
			return
		}
		if m.Call == nil {
			continue
		}
		if m.Call.ID == id {
			copy(after[1:i+1], after[:i])
			after[0] = m
		}
		return
	}
}

// CommandOffer is the tool that asks for a shell command.
func CommandOffer() ollama.Offer {
	return ollama.Offer{Check: checkCommand, Definition: modeltool.Definition{
		Name: CommandTool, Description: "request one concrete shell command",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["command","reason"],"properties":{"title":{"type":"string","maxLength":60,"description":"three to six words naming the step; the user sees it while the command runs"},"command":{"type":"string"},"reason":{"type":"string"},"background":{"type":"boolean","description":"run it in the background"},"notify":{"type":"boolean","description":"run it in the background and be told only when it ends; overrides background"}}}`),
	}}
}

// checkCommand holds the arguments of a command to its rules, in which a title too long is no fault.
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
	_, commands := request.Offered(CommandTool)
	if len(commandSections(content, "wraith-run"))+len(commandSections(content, "wraith-tool")) > 0 || UnclearIntent(content, commands) != nil {
		return errors.New("do not mix native actions with text action requests")
	}
	for i := range calls {
		offer, found := request.Offered(calls[i].Name)
		if !found {
			return errors.New("this request offers no tool of that name")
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
