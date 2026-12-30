package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/modeltool"
)

func TestExtensionReplacementRestoresCoveredOwnerOnUnload(t *testing.T) {
	r := openTestRuntime(t, `package.preload.first = function()
	return {
		setup = function()
			wraith.providers.register(
				"custom",
				{ description = "first", models = function() end, show = function() end, chat = function() end }
			)
			wraith.tools.register(
				"previewed",
				{ parameters = { type = "object" }, preview = { text = "/first" }, run = function() end }
			)
		end,
	}
end
package.preload.second = function()
	return {
		setup = function()
			wraith.providers.register(
				"custom",
				{ description = "second", replace = true, models = function() end, show = function() end, chat = function() end }
			)
			wraith.tools.register(
				"previewed",
				{ replace = true, parameters = { type = "object" }, preview = { text = "/second" }, run = function() end }
			)
		end,
	}
end
wraith.plugins.load("first")
wraith.plugins.load("second")
wraith.commands.create("remove", function()
	wraith.plugins.unload("second")
end)`)
	original := r.Manifest()
	if len(original.Providers) != 1 || original.Providers[0].Description != "second" || len(original.Tools) != 1 || original.Tools[0].Preview.Text != "/second" || len(original.Callbacks) != 9 {
		t.Fatalf("covered callbacks lost: %+v", original)
	}
	pending, err := r.Submit(original.Commands[0].Callback, "", nil, original.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil || result.Manifest.Providers[0].Description != "first" || result.Manifest.Tools[0].Preview.Text != "/first" {
		t.Fatalf("owner restoration failed: %+v", result)
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	if len(r.Manifest().Callbacks) != 5 || r.Manifest().Tools[0].Preview.Text != "/first" || original.Tools[0].Preview.Text != "/second" {
		t.Fatal("unloaded provider retained its callbacks")
	}
}

func TestToolRegistrationValidatesSchemasBeforeRetainingCallbacks(t *testing.T) {
	r := openTestRuntime(t, `for i = 1, 600 do
	assert(
		not pcall(
			wraith.tools.register,
			"invalid",
			{ parameters = { type = "object", ["$ref"] = "#" }, run = function() end }
		)
	)
end
assert(
	not pcall(
		wraith.tools.register,
		"bad",
		{ parameters = { type = "object" }, approval = "never", run = function() end }
	)
)
wraith.tools.register(
	"local_status",
	{
		description = "local status",
		preview = { subject = "/limit" },
		parameters = { type = "object", properties = { limit = { type = "integer", minimum = 1 } } },
		run = function() end,
	}
)
assert(wraith.capabilities.tool_previews)
for _, preview in ipairs({
	false,
	{ text = false },
	{ unknown = "/x" },
	{ text = wraith.json.null },
	wraith.json.null,
	{ before = "/x" },
	{ text = "/~2" },
	{ text = string.char(255) },
	{ text = string.rep("/a", 16) },
}) do
	assert(
		not pcall(
			wraith.tools.register,
			"local_status",
			{ replace = true, parameters = { type = "object" }, preview = preview, run = function() end }
		)
	)
end
assert(
	not pcall(
		wraith.providers.register,
		"invalid",
		{ preview = {}, models = function() end, show = function() end, chat = function() end }
	)
)
local subject = "/" .. string.rep("é", 1023)
local text = "/" .. string.rep("x", 2048)
assert(#subject + #text == 4096)
wraith.tools.register(
	"boundary",
	{ parameters = { type = "object" }, preview = { subject = subject, text = text }, run = function() end }
)
assert(
	not pcall(
		wraith.tools.register,
		"boundary",
		{ replace = true, parameters = { type = "object" }, preview = { subject = subject, text = text .. "x" }, run = function() end }
	)
)
wraith.commands.create("failed", function()
	wraith.tools.unregister("local_status")
	error("rollback")
end)`)
	manifest := r.Manifest()
	if len(manifest.Tools) != 2 || manifest.Tools[1].Approval != "required" || manifest.Tools[1].Preview != (ToolPreview{Subject: "/limit"}) || len(manifest.Callbacks) != 3 || len(manifest.Tools[0].Preview.Subject)+len(manifest.Tools[0].Preview.Text) != maxToolPreview {
		t.Fatalf("invalid tools retained registrations: %+v", manifest)
	}
	pending, err := r.Submit(manifest.Commands[0].Callback, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	if result := receiveResult(t, pending); result.Err == nil {
		t.Fatal("failed tool removal succeeded")
	}
	if len(r.Manifest().Tools) != 2 || r.Manifest().Tools[1].Callback != manifest.Tools[1].Callback {
		t.Fatal("tool removal escaped rollback")
	}
	manifest.Tools[0].Parameters[0] = 'x'
	if r.Manifest().Tools[0].Parameters[0] != '{' {
		t.Fatal("manifest retained mutable tool schema")
	}
}

func TestToolSchemasPreserveExplicitJSONContainersAndNull(t *testing.T) {
	r := openTestRuntime(t, `
wraith.json.encode=function() error("must not invoke mutable public codec") end
wraith.tools.register("containers",{
 parameters={type="object",required=wraith.json.array({}),properties={
  empty_array={const=wraith.json.array({})},empty_object={const=wraith.json.object({})},nullable={enum={wraith.json.null,"value"}}
 }},run=function() end
})
`)
	schema, err := modeltool.Compile(r.Manifest().Tools[0].Parameters)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate([]byte(`{"empty_array":[],"empty_object":{},"nullable":null}`)); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate([]byte(`{"empty_array":{},"empty_object":[],"nullable":false}`)); err == nil {
		t.Fatal("schema lost explicit container types")
	}
}

func TestToolCatalogChangesOnlyWithAcceptedDefinitions(t *testing.T) {
	r := openTestRuntime(t, `local preview = { subject = "/preview_only_sentinel", text = "/a~1b/~0", before = "/previous" }
wraith.tools.register("metadata", { parameters = { type = "object" }, preview = preview, run = function() end })
preview.subject = "/mutated"
wraith.commands.create("replace", function()
	assert(
		not pcall(
			wraith.tools.register,
			"metadata",
			{ replace = true, parameters = { type = "object" }, preview = { before = "/bad" }, run = function() end }
		)
	)
	wraith.tools.register(
		"metadata",
		{ replace = true, parameters = { type = "object", required = { "path" } }, preview = { subject = "/path" }, run = function() end }
	)
end)`)
	original := r.Manifest()
	if original.ToolCatalog == nil || original.ToolCatalog.Validate("metadata", []byte(`{}`)) != nil || original.Tools[0].Preview.Subject != "/preview_only_sentinel" {
		t.Fatal("startup registry did not compile its tool catalog")
	}
	if original.ToolCatalog != r.Manifest().ToolCatalog {
		t.Fatal("manifest reads recompiled immutable schemas")
	}
	wire, err := json.Marshal(original.ToolCatalog.Definitions())
	if err != nil || strings.Contains(string(wire), "preview_only_sentinel") || strings.Contains(string(wire), "preview") {
		t.Fatalf("preview entered model-facing metadata: %s, %v", wire, err)
	}
	for _, accept := range []bool{false, true} {
		pending, err := r.Submit(original.Commands[0].Callback, "", nil, original.Config)
		if err != nil {
			t.Fatal(err)
		}
		candidate := receiveResult(t, pending)
		if candidate.Err != nil || candidate.Manifest == nil || candidate.Manifest.ToolCatalog.Validate("metadata", []byte(`{}`)) == nil || candidate.Manifest.Tools[0].Preview.Subject != "/path" {
			t.Fatalf("candidate schema was not compiled: %+v", candidate)
		}
		if r.Manifest().ToolCatalog != original.ToolCatalog || r.Manifest().Tools[0].Preview != original.Tools[0].Preview {
			t.Fatal("unaccepted catalog became visible")
		}
		if err := r.Acknowledge(candidate.Revision, accept); err != nil {
			t.Fatal(err)
		}
		if (r.Manifest().ToolCatalog == original.ToolCatalog) == accept {
			t.Fatal("catalog ignored publication decision")
		}
		want := original.Tools[0].Preview
		if accept {
			want = ToolPreview{Subject: "/path"}
		}
		if r.Manifest().Tools[0].Preview != want {
			t.Fatal("preview ignored publication decision")
		}
	}
	copy := r.Manifest()
	copy.Tools[0].Preview.Subject = "/changed_copy"
	if r.Manifest().Tools[0].Preview.Subject != "/path" || original.Tools[0].Preview.Subject != "/preview_only_sentinel" {
		t.Fatal("preview escaped its snapshot")
	}
	if err := original.ToolCatalog.Validate("metadata", []byte(`{}`)); err != nil {
		t.Fatal("replacement mutated the previously frozen catalog")
	}
}

// TestAPackageCannotTakeTheNameOfAToolTheWorkspaceHas and may where the workspace has none of that name.
func TestAPackageCannotTakeTheNameOfAToolTheWorkspaceHas(t *testing.T) {
	directory := t.TempDir()
	source := `wraith.tools.register("request_command", { parameters = { type = "object" }, run = function() end })`
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, reserved := range [][]string{nil, {"request_command"}} {
		r, err := OpenWithOptions(t.Context(), directory, config.Default(), nil, Options{Reserved: reserved})
		if (err == nil) != (reserved == nil) {
			t.Fatalf("reserved %v: %v", reserved, err)
		}
		if err == nil {
			r.Close()
		}
	}
}
