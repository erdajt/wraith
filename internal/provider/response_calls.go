package provider

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/openai/openai-go/v3/packages/respjson"
	"github.com/openai/openai-go/v3/responses"
)

type responseCall struct {
	call       session.Call
	index      int64
	indexed    bool
	id, callID string
	argsDone   bool
	closed     bool
}

type responseCalls []responseCall

// responseString excludes scalars the sdk coerces into strings.
func responseString(field respjson.Field) bool {
	return field.Valid() && strings.HasPrefix(field.Raw(), `"`)
}

// take reconciles indexed fragments and final snapshots without repeating preview bytes.
func (calls *responseCalls) take(event responses.ResponseStreamEventUnion) ([]ollama.CallDelta, error) {
	added, done := event.Type == "response.output_item.added", event.Type == "response.output_item.done"
	item := added || done
	indexed := event.JSON.OutputIndex.Valid()
	wireIndex, indexErr := strconv.ParseInt(event.JSON.OutputIndex.Raw(), 10, 64)
	if event.JSON.OutputIndex.Raw() != "" && (!indexed || indexErr != nil || wireIndex != event.OutputIndex) || indexed && event.OutputIndex < 0 || !done && !indexed {
		return nil, &ollama.ActionError{Problem: "native request has an invalid output index"}
	}
	id, callID, name, arguments := event.ItemID, "", "", event.Delta
	if item {
		id, callID, name, arguments = event.Item.ID, event.Item.CallID, event.Item.Name, event.Item.Arguments.OfString
		if event.Item.JSON.ID.Raw() != "" && !responseString(event.Item.JSON.ID) || !responseString(event.Item.JSON.CallID) || callID == "" || len(callID) > 256 || !responseString(event.Item.JSON.Name) || len(name) > 128 {
			return nil, &ollama.ActionError{Problem: "native request has an invalid call identity"}
		}
		if !responseString(event.Item.Arguments.JSON.OfString) && (done || event.Item.JSON.Arguments.Raw() != "") {
			return nil, &ollama.ActionError{Problem: "native request arguments must be a string"}
		}
	} else {
		if !responseString(event.JSON.ItemID) {
			return nil, &ollama.ActionError{Problem: "native arguments have an invalid item id"}
		}
		if event.Type == "response.function_call_arguments.done" {
			arguments = event.Arguments
			if !responseString(event.JSON.Arguments) {
				return nil, &ollama.ActionError{Problem: "native request arguments must be a string"}
			}
		} else if !responseString(event.JSON.Delta) {
			return nil, &ollama.ActionError{Problem: "native argument fragment must be a string"}
		}
	}
	if len(id) > 256 || !done && id == "" || len(arguments) > modeltool.MaxArguments {
		return nil, &ollama.ActionError{Problem: "native request is missing its item id or exceeds its size limit"}
	}

	index := -1
	for i, call := range *calls {
		if id != "" && id == call.id || indexed && call.indexed && event.OutputIndex == call.index || callID != "" && callID == call.callID {
			if !indexed || !call.indexed || event.OutputIndex != call.index || id == "" || id != call.id || item && (callID != call.callID || name != call.call.Name) {
				return nil, &ollama.ActionError{Problem: "native request changed its call identity"}
			}
			index = i
		}
	}
	if index < 0 {
		if !item || len(*calls) >= ollama.MaxCalls {
			return nil, &ollama.ActionError{Problem: "native request is unknown or one too many"}
		}
		index = len(*calls)
		*calls = append(*calls, responseCall{call: session.Call{Name: name, Arguments: json.RawMessage(arguments)}, index: event.OutputIndex, indexed: indexed, id: id, callID: callID, argsDone: done, closed: done})
		return []ollama.CallDelta{{Index: index, Name: name, Arguments: arguments}}, nil
	}

	call := &(*calls)[index]
	if added || call.closed || call.argsDone && !done {
		return nil, &ollama.ActionError{Problem: "native request continued after its arguments or item closed"}
	}
	fragment := arguments
	if event.Type == "response.function_call_arguments.delta" {
		if len(call.call.Arguments)+len(fragment) > modeltool.MaxArguments {
			return nil, &ollama.ActionError{Problem: "native arguments exceed their size limit"}
		}
		call.call.Arguments = append(call.call.Arguments, fragment...)
	} else {
		if !strings.HasPrefix(arguments, string(call.call.Arguments)) || call.argsDone && len(arguments) != len(call.call.Arguments) {
			return nil, &ollama.ActionError{Problem: "native final arguments differ from their streamed fragments"}
		}
		fragment = arguments[len(call.call.Arguments):]
		call.call.Arguments, call.argsDone, call.closed = json.RawMessage(arguments), true, done
	}
	if fragment == "" {
		return nil, nil
	}
	return []ollama.CallDelta{{Index: index, Arguments: fragment}}, nil
}
