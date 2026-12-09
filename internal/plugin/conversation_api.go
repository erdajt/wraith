package plugin

import (
	"strings"
	"unicode"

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
			// the host resolves it: an agent's name, its conversation id, the id of the job it works under, or the start of an id.
			if name := strings.TrimSpace(request.Resume); name == "" || len(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
				L.RaiseError("conversations.run: resume names an agent in one printable line of at most 64 bytes")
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
	table.RawSetString("stop", L.NewFunction(func(L *lua.LState) int {
		// the host resolves the name as it does for resume, and only for the user's own conversation.
		name := strings.TrimSpace(L.CheckString(1))
		if name == "" || len(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
			L.RaiseError("conversations.stop names an agent in one printable line of at most 64 bytes")
		}
		e.emit(L, Effect{Name: "conversation.stop", Argument: name})
		return 0
	}))
	api.RawSetString("conversations", table)
}

// InvocationStart returns the original request of an invocation that is still open.
func (r *Runtime) InvocationStart(id string) (InvocationStart, error) {
	return r.invocations.capture(id)
}
