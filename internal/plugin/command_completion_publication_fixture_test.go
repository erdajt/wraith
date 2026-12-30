package plugin

import (
	"errors"
	"testing"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/commandline"
	lua "github.com/yuin/gopher-lua"
)

// completionPublicationFixture prepares actual owned overlays and deferred transitions on the private native boundary.
func completionPublicationFixture(t *testing.T, operation string) (*engine, *Runtime, InvocationRequest) {
	t.Helper()
	e, _, request := nativeCompletionFixture(t)
	installDeferredTestAdapters(e)
	e.L.SetGlobal("overlay_operation", lua.LString(operation))
	if err := e.L.DoString(`
package.preload.completion_overlay = function()
	return {
		setup = function()
			if overlay_operation == "replace" then
				register_pair("probe", function() end, function()
					return {}
				end, true)
			elseif overlay_operation == "delete" then
				wraith.commands.delete("probe")
			elseif overlay_operation == "alias" then
				wraith.commands.create("claimant", function() end, "claim alias", {
					aliases = { "Short" },
					replace = true,
				})
			elseif overlay_operation == "literal" then
				wraith.commands.create("literal", function() end, "literal bang", {
					aliases = { "Short!" },
				})
			else
				wraith.commands.create("unrelated", function() end)
			end
		end,
	}
end
wraith.commands.create("change", function()
	wraith.plugins.load("completion_overlay")
end)
wraith.commands.create("restore", function()
	wraith.plugins.unload("completion_overlay")
end)
wraith.commands.create("noop", function()
	wraith.notify("no publication")
end)
wraith.commands.create("hold", function()
	target_handle = hold_private(function() end)
end)
wraith.commands.create("hold.change", function()
	target_handle = hold_private(function() end)
	wraith.plugins.load("completion_overlay")
end)
wraith.commands.create("queue", function()
	assert(resume_private(target_handle))
end)
wraith.commands.create("cancel", function()
	assert(cancel_private(target_handle))
end)
`); err != nil {
		t.Fatal(err)
	}
	if operation == "alias" || operation == "literal" {
		request.Completion.Binding.LookupName = "Short"
		line := "/Short café tail"
		if operation == "literal" {
			line = "/Short! café tail"
		}
		query, err := completionQuery(request.Completion.Binding, line, len(line), "slash", operation == "literal")
		if err != nil {
			t.Fatal(err)
		}
		request.Completion.Query = query
	}
	e.acceptExtensions()
	return e, deferredActor(t, e), request
}

// stageCompletionPublication invokes a real registered command and requires its proposed registry transaction.
func stageCompletionPublication(t *testing.T, e *engine, r *Runtime, name, invocation string) Result {
	t.Helper()
	entry, ok := r.Manifest().LookupCommand(name)
	if !ok {
		t.Fatalf("fixture command %q is absent", name)
	}
	result := invokeDeferredRequest(t, e, r, entry.Binding.Callback, invocation, nil)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("command %q did not stage publication: %+v", name, result)
	}
	return result
}

// completionQuery is the query of a typed line.
func completionQuery(binding CommandBinding, line string, cursor int, origin string, bang bool) (CompletionQuery, error) {
	if len(line) > 16384 || !utf8.ValidString(line) {
		return CompletionQuery{}, errors.New("invalid completion line")
	}
	parsed := commandline.Parse(line)
	query := CompletionQuery{
		Name: binding.Name, TypedName: parsed.Name, Origin: origin, Line: line,
		Argument: parsed.Argument, Bang: bang, Cursor: cursor, ArgumentStart: len(line) - len(parsed.Argument),
	}
	if err := query.Validate(binding); err != nil {
		return CompletionQuery{}, err
	}
	return query, nil
}
