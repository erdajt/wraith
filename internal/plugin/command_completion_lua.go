package plugin

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// completionItems reads a completer's result table and encodes it against the frozen query.
// only the table shape is checked here; text, range and size rules stay in EncodeCompletionItems.
func completionItems(query CompletionQuery, value lua.LValue) (json.RawMessage, error) {
	list, ok := value.(*lua.LTable)
	if !ok || list.Metatable != lua.LNil {
		return nil, errors.New("completion result requires a plain array of items")
	}

	count, highest := 0, 0.0
	list.ForEach(func(key, _ lua.LValue) {
		index, numeric := key.(lua.LNumber)
		if !numeric || index < 1 || float64(index) != math.Trunc(float64(index)) {
			highest = math.Inf(1)
		}
		count, highest = count+1, max(highest, float64(index))
	})
	if highest != float64(count) {
		return nil, errors.New("completion result requires consecutive indexes from 1")
	}
	if count > 128 {
		return nil, errors.New("completion item limit exceeded")
	}

	items := make([]CompletionItem, 0, count)
	for index := 1; index <= count; index++ {
		entry, ok := list.RawGet(lua.LNumber(index)).(*lua.LTable)
		if !ok || entry.Metatable != lua.LNil {
			return nil, errors.New("completion items require plain tables")
		}
		item, err := completionItem(entry)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return EncodeCompletionItems(query, items)
}

// completionItem accepts exactly the item fields, without coercing numbers to text or rounding offsets.
func completionItem(entry *lua.LTable) (item CompletionItem, err error) {
	required := 0
	entry.ForEach(func(key, field lua.LValue) {
		name, _ := key.(lua.LString)
		text, textual := field.(lua.LString)
		number, numeric := field.(lua.LNumber)
		offset := float64(number)
		integral := numeric && offset == math.Trunc(offset) && math.Abs(offset) < 1<<31

		switch {
		case name == "text" && textual:
			item.Text = string(text)
			required++
		case name == "from" && integral:
			item.From = int(offset)
			required++
		case name == "to" && integral:
			item.To = int(offset)
			required++
		case name == "label" && textual:
			label := string(text)
			item.Label = &label
		case name == "detail" && textual:
			detail := string(text)
			item.Detail = &detail
		default:
			err = errors.New("completion items take text, from and to, with optional label and detail")
		}
	})
	if err == nil && required != 3 {
		err = errors.New("completion items require text, from and to")
	}
	return item, err
}

// settleCompletion calls a completer or its resumed continuation and requires exactly one outcome:
// returned items, one explicit terminal reply, or a live hold on the request.
func (e *engine) settleCompletion(fn *lua.LFunction, argument lua.LValue, id string) error {
	if e.completion == nil {
		return errors.New("command completion lost its request")
	}
	top := e.L.GetTop()
	defer e.L.SetTop(top)
	if err := e.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, argument); err != nil {
		return err
	}
	value := e.L.Get(-1)

	// the outcome is checked in a protected call while the callback's owner is still current,
	// so a refusal fails the callback like any error it raised itself.
	outcome := e.L.NewFunction(func(L *lua.LState) int {
		replied := false
		for _, effect := range e.effects {
			reply, ok := effect.Data.(InvocationEffect)
			replied = replied || effect.Name == "invocation.reply" && ok && reply.ID == id
		}
		held := false
		for _, call := range e.scheduled {
			phase := call.deferred.phase
			held = held || call.deferred.start.ID == id && (phase == deferredHeld || phase == deferredQueued)
		}

		switch {
		case value != lua.LNil && !replied && !held:
			data, err := completionItems(*e.completion, value)
			if err != nil {
				L.RaiseError("command completion: %v", err)
			}
			e.emit(L, Effect{Name: "invocation.reply", Argument: id, Data: InvocationEffect{ID: id, Kind: "finish", Data: data}})
		case value == lua.LNil && replied != held:
		default:
			L.RaiseError("command completion must return items, reply once or hold its request")
		}
		return 0
	})
	return e.L.CallByParam(lua.P{Fn: outcome, NRet: 0, Protect: true})
}

// completionForbids names the effects that would run an action or change the input a query was frozen with.
// the literal names keep the rule independent of the host's action list.
func completionForbids(name string, actions map[string]bool) bool {
	return slices.Contains([]string{"command.execute", "keymap.replay", "prompt.set", "input.feed", "input.set_mode"}, name) ||
		strings.HasPrefix(name, "window.") || actions[name]
}
