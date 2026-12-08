package plugin

import (
	"encoding/hex"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// ConversationRequest asks the host to run a prompt beside the conversation whose tool call this is.
type ConversationRequest struct {
	Prompt string `json:"prompt"`
	Label  string `json:"label"`
	Notice string `json:"notice"`
	Resume string `json:"resume"`
	Fork   bool   `json:"fork"`
	// Interrupt ends what a working conversation is doing and puts the prompt in its place, instead of queueing behind it.
	Interrupt bool `json:"interrupt"`
}

// installConversations stages one run per invocation; the conversation's report settles that invocation.
func (e *engine) installConversations(api *lua.LTable) {
	L := e.L
	table := L.NewTable()
	table.RawSetString("run", L.NewFunction(func(L *lua.LState) int {
		id := L.CheckString(1)
		if id != e.invocationID || !e.invocations.valid(id) || e.completion != nil {
			L.RaiseError("invocation is canceled or does not belong to this callback")
		}
		var request ConversationRequest
		decodeTypedValue(L, L.CheckTable(2), &request)
		if strings.TrimSpace(request.Prompt) == "" {
			L.RaiseError("conversations.run requires a prompt")
		}
		if request.Resume != "" {
			if raw, err := hex.DecodeString(request.Resume); err != nil || len(raw) != 12 || strings.ToLower(request.Resume) != request.Resume {
				L.RaiseError("conversations.run: invalid session id")
			}
			if request.Fork || request.Label != "" || request.Notice != "" {
				L.RaiseError("conversations.run: a resumed conversation keeps its label and history")
			}
		} else if request.Interrupt {
			L.RaiseError("conversations.run: only a resumed conversation can be interrupted")
		}
		for _, staged := range e.effects {
			if staged.Name == "conversation.run" && staged.Argument == id {
				L.RaiseError("conversations.run: this invocation already runs a conversation")
			}
		}
		e.emit(L, Effect{Name: "conversation.run", Argument: id, Data: request})
		return 0
	}))
	api.RawSetString("conversations", table)
}

// InvocationStart returns the original request of an invocation that is still open.
func (r *Runtime) InvocationStart(id string) (InvocationStart, error) {
	return r.invocations.capture(id)
}
