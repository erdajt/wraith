package plugin

import (
	"fmt"
	"reflect"
	"testing"
)

// TestCommandBangRegistration preserves literal names and independent option flags.
func TestCommandBangRegistration(t *testing.T) {
	for _, test := range []struct {
		name, options string
		bang          bool
	}{
		{"plain", "", false},
		{"disabled", ", { bang = false }", false},
		{"enabled", ", { bang = true }", true},
		{"literal!", "", false},
		{"disabled!", ", { bang = false }", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`
wraith.commands.create(%q, function()
	wraith.notify("called")
end, "description"%s)
`, test.name, test.options))
			m := r.Manifest()
			if len(m.Commands) != 1 || m.Commands[0].Name != test.name || m.Commands[0].Bang != test.bang || m.Commands[0].NeedsArgument {
				t.Fatalf("command options changed: %+v", m.Commands)
			}
			pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "called" {
				t.Fatalf("registered callback failed: %+v", result)
			}
		})
	}
}

// TestInvalidBangOptionsKeepExistingRegistration rejects options before retaining callbacks.
func TestInvalidBangOptionsKeepExistingRegistration(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	wraith.notify("original")
end, "original", { bang = true, arguments = true })
local invalid = {
	{ bang = 1 },
	{ bang = "true" },
	{ bang = {} },
	{ bang = true, typo = false },
	{ bang = true, arguments = 1 },
	{ [1] = true },
}
for _, options in ipairs(invalid) do
	options.replace = true
	for _ = 1, 20 do
		assert(not pcall(wraith.commands.create, "probe", function() end, "invalid", options))
	end
end
assert(not pcall(wraith.commands.create, "literal!", function() end, "invalid", { bang = true }))
`)
	m := r.Manifest()
	if len(m.Commands) != 1 || len(m.Callbacks) != 1 || !m.Commands[0].Bang || !m.Commands[0].NeedsArgument || m.Commands[0].Description != "original" {
		t.Fatalf("invalid options retained callbacks or changed metadata: %+v", m.Commands)
	}
	pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "original" {
		t.Fatalf("invalid replacement changed behavior: %+v", result)
	}
}

// TestCommandBangPublicationRestoresOwnedDefinitions keeps callback and metadata changes atomic.
func TestCommandBangPublicationRestoresOwnedDefinitions(t *testing.T) {
	for _, operation := range []string{"replace", "release", "unload"} {
		for _, outcome := range []string{"accept", "reject", "error"} {
			t.Run(operation+"/"+outcome, func(t *testing.T) {
				r := openTestRuntime(t, fmt.Sprintf(`
local operation = %q
wraith.commands.create("probe", function()
	wraith.notify("base")
end, "base", { bang = true, arguments = true })
package.preload.overlay = function()
	return {
		setup = function()
			wraith.commands.create("probe", function()
				wraith.notify("overlay")
			end, "overlay", { replace = true, bang = false })
		end,
		release = function()
			assert(wraith.commands.release("probe"))
		end,
	}
end
if operation ~= "replace" then
	wraith.plugins.load("overlay")
end
wraith.commands.create("change", function(ctx)
	if operation == "replace" then
		wraith.commands.create("probe", function()
			wraith.notify("changed")
		end, "changed", { replace = true, bang = false })
	elseif operation == "release" then
		wraith.plugins.call("overlay", "release")
	else
		wraith.plugins.unload("overlay")
	end
	if ctx.fail then
		error("rollback")
	end
end)
`, operation))
				m := r.Manifest()
				before := m.Commands[0]
				pending, err := r.Submit(m.Commands[1].Callback, "", map[string]any{"fail": outcome == "error"}, m.Config)
				if err != nil {
					t.Fatal(err)
				}
				change := receiveResult(t, pending)
				if outcome == "error" {
					if change.Err == nil || change.Manifest != nil {
						t.Fatalf("failed callback kept its registration: %+v", change)
					}
				} else {
					if change.Err != nil || change.Manifest == nil || !reflect.DeepEqual(r.Manifest().Commands[0], before) {
						t.Fatalf("registration changed before acceptance: %+v", change)
					}
					if err := r.Acknowledge(change.Revision, outcome == "accept"); err != nil {
						t.Fatal(err)
					}
				}

				current := r.Manifest().Commands[0]
				want := before.Description
				if outcome == "accept" {
					want = "base"
					if operation == "replace" {
						want = "changed"
					}
					if current.Callback == before.Callback {
						t.Fatal("accepted change retained the previous callback")
					}
				} else if !reflect.DeepEqual(current, before) {
					t.Fatal("rollback did not restore the original definition")
				}
				if current.Name != "probe" || current.Description != want || current.Bang != (want == "base") || current.NeedsArgument != (want == "base") {
					t.Fatalf("ownership lost command metadata: %+v", current)
				}
				pending, err = r.Submit(current.Callback, "", nil, m.Config)
				if err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, pending)
				if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != want {
					t.Fatalf("ownership restored the wrong behavior: %+v", result)
				}
				if outcome == "accept" || operation == "replace" {
					return
				}

				pending, err = r.Submit(m.Commands[1].Callback, "", map[string]any{"fail": false}, m.Config)
				if err != nil {
					t.Fatal(err)
				}
				retry := receiveResult(t, pending)
				if retry.Err != nil || retry.Manifest == nil {
					t.Fatalf("rolled-back removal could not retry: %+v", retry)
				}
				if err := r.Acknowledge(retry.Revision, true); err != nil {
					t.Fatal(err)
				}
				base := r.Manifest().Commands[0]
				if !base.Bang || !base.NeedsArgument || base.Description != "base" {
					t.Fatalf("retry lost hidden metadata: %+v", base)
				}
				pending, err = r.Submit(base.Callback, "", nil, m.Config)
				if err != nil {
					t.Fatal(err)
				}
				result = receiveResult(t, pending)
				if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "base" {
					t.Fatalf("rollback discarded the hidden callback: %+v", result)
				}
			})
		}
	}
}
