package plugin

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// installAsyncEventMatcher reserves detached batches without compiling inside the Lua actor.
func (e *engine) installAsyncEventMatcher(api *lua.LTable) {
	events := api.RawGetString("events").(*lua.LTable)
	events.RawSetString("match_async", e.L.NewFunction(func(L *lua.LState) int {
		if L.GetTop() != 3 {
			L.RaiseError("events.match_async requires patterns, subject and callback")
		}
		input := L.CheckTable(1)
		length := input.Len()
		if length > 512 {
			L.RaiseError("events.match_async accepts at most 512 patterns")
		}
		patterns := make([]string, length)
		count, size := 0, 0
		input.ForEach(func(key, value lua.LValue) {
			index, ok := key.(lua.LNumber)
			if !ok || index < 1 || index > lua.LNumber(length) || math.Trunc(float64(index)) != float64(index) {
				L.RaiseError("events.match_async patterns must be a consecutive array")
			}
			pattern, ok := value.(lua.LString)
			if !ok {
				L.RaiseError("events.match_async pattern %d requires a string", int(index))
			}
			if err := validateEventPattern(string(pattern)); err != nil {
				L.RaiseError("events.match_async pattern %d: %v", int(index), err)
			}
			count++
			size += len(pattern)
			if size > 64<<10 {
				L.RaiseError("events.match_async patterns exceed 64 kib")
			}
			patterns[int(index)-1] = string(pattern)
		})
		if count != length {
			L.RaiseError("events.match_async patterns must be a consecutive array")
		}

		subject := eventMatch(L, L.Get(2))
		callback := L.CheckFunction(3)
		id := e.reserveResource(L, "events.match", callback, func(ctx context.Context, _ *resourceSink) resourceResult {
			return matchEventPatterns(ctx, patterns, subject)
		})
		L.Push(lua.LString(id))
		return 1
	}))
}

// matchEventPatterns validates the whole batch before matching and never publishes partial results.
func matchEventPatterns(parent context.Context, patterns []string, subject *string) resourceResult {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()

	compiled := make(map[string]*regexp.Regexp, len(patterns))
	for index, pattern := range patterns {
		if err := ctx.Err(); err != nil {
			return resourceResult{Err: err}
		}
		if compiled[pattern] != nil {
			continue
		}
		matcher, err := compileEventGlob(pattern)
		if failure := ctx.Err(); failure != nil {
			return resourceResult{Err: failure}
		}
		if err != nil {
			return resourceResult{Err: fmt.Errorf("event pattern %d: %w", index+1, err)}
		}
		compiled[pattern] = matcher
	}

	results := make([]any, len(patterns))
	matched := make(map[string]bool, len(compiled))
	for index, pattern := range patterns {
		if err := ctx.Err(); err != nil {
			return resourceResult{Err: err}
		}
		value, exists := matched[pattern]
		if !exists {
			value = subject != nil && compiled[pattern].MatchString(*subject)
			if err := ctx.Err(); err != nil {
				return resourceResult{Err: err}
			}
			matched[pattern] = value
		}
		results[index] = value
	}
	if err := ctx.Err(); err != nil {
		return resourceResult{Err: err}
	}
	return resourceResult{Data: map[string]any{"matches": results}}
}
