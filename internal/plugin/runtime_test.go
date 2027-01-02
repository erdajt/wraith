package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/config"
)

func TestRuntimeLoadsLocalModulesAndCloses(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{"init.lua": `assert(require("plugins.answer") == 42); assert(io and os and debug and dofile and loadfile and print)`, "plugins/answer.lua": `return 42`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := openAt(t.Context(), dir, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	select {
	case <-r.Done():
	case <-time.After(time.Second):
		t.Fatal("runtime did not shut down")
	}
}

func TestRuntimeRejectsSyntax(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(`function broken(`), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := openAt(t.Context(), dir, config.Default(), nil); err == nil {
		r.Close()
		t.Fatal("invalid candidate accepted")
	}
}

func TestManagedCapabilitiesExposeCallableServices(t *testing.T) {
	openTestRuntime(t, `local services = {
 json={"json", "encode", "decode", "array", "object"}, json_indent={"json", "encode"},
 filesystem={"fs", "read", "read_async", "write", "write_async", "stat", "list", "mkdir", "remove", "rename"}, files_search={"fs", "search_async"}, standins_redact={"standins", "redact"},
 http={"http", "request"}, timers={"timer", "start"}, text_hash={"text","hash"}, text_diff={"text","diff"},
 managed_resources={"resource", "status", "cancel", "release"},
 process={"process", "start", "write", "close_stdin", "output"},
 buffers={"buffers","create","get","get_lines","set_lines","set_spans","native","delete"},
 windows={"windows","open","get","configure","list","focus","close","split"},
 regions={"regions","create","get","list","set","delete"},
 dialogs={"ui","select","input","decode"},
 buffer_keymaps={"buffers","set_keymap","del_keymap"},
 keymap_replay={"keymap","replay"},
 hooks={"hooks","add","remove"}, gates={"gates","add","remove"}, gate_hidden={"gates","add"}, gate_edits={"gates","add"}, gate_shown={"gates","add"}, sessions_words={"sessions","words"}, requests_before={"requests","before","remove"}, shell_outline={"shell","outline"}, shell_writes={"shell","writes"}, package_settings={"settings","define"}, plugins_named={"plugins","load"}, keymap_default={"keymap","set"}, providers={"providers","register","unregister"},
 model_tools={"tools","register","unregister"}, tool_prepare={"tools","register"}, tool_commands={"tools","register"}, tool_change={"tools","register"}, gate_attended={"gates","add"}, status_header={"status","set"}, standins_bare={"standins","fill"}, tool_hides={"tools","register"}, tool_instructs={"tools","register"}, tool_rest={"tools","register"}, tool_changed={"tools","register"}, jobs_shared={"jobs","output"}, jobs_file={"jobs","get"}, invocations={"invocation","emit","finish","fail","cancelled"},
 deferred_invocations={"invocation","defer","resume","cancel_deferred"},
 workspace_queries={"workspace","cancel"},
 conversations_tell={"conversations","tell"}, conversations_create={"conversations","create","send","stop"},
}
for capability, methods in pairs(services) do
 assert(wraith.capabilities[capability], "missing capability: " .. capability)
 local service = wraith[methods[1]]
 for index = 2, #methods do
  assert(type(service[methods[index]]) == "function", "missing method: " .. methods[index])
 end
end
for namespace,methods in pairs({sessions={"list","get","messages","message"},jobs={"list","get","output"},terminals={"list"}}) do
 for _,method in ipairs(methods) do assert(type(wraith[namespace][method])=="function") end
end
assert(wraith.json.decode(wraith.json.encode(wraith.json.array({1, wraith.json.null})))[2] == wraith.json.null)`)
}

func TestTrustedRuntimeReadsExternalFilesAndModules(t *testing.T) {
	dir, external := t.TempDir(), t.TempDir()
	module := filepath.Join(external, "answer.lua")
	if err := os.WriteFile(module, []byte(`return 42`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(module, filepath.Join(dir, "linked.lua")); err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf(`
assert(wraith.api_version == 2 and wraith.capabilities.trusted_lua)
assert(require("linked") == 42)
assert(dofile(%q) == 42)
assert(assert(loadfile(%q))() == 42)
local f = assert(io.open(%q, "r"))
assert(f:read("*a") == "return 42")
f:close()
assert(type(os.execute) == "function" and type(debug.traceback) == "function")
package.preload.answer = function() return 7 end
assert(require("answer") == 7)
print("loaded", 42)
wraith.commands.create("print", function() print("callback", true) end)
`, module, module, module)
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := openAt(t.Context(), dir, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	manifest := r.Manifest()
	if len(manifest.Diagnostics) != 1 || manifest.Diagnostics[0] != "loaded\t42" {
		t.Fatalf("startup print: %v", manifest.Diagnostics)
	}
	result, err := r.Submit(manifest.Commands[0].Callback, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	got := <-result
	if got.Err != nil || len(got.Effects) != 1 || got.Effects[0].Name != "notify" || got.Effects[0].Argument != "callback\ttrue" {
		t.Fatalf("callback print: %+v", got)
	}
}

func TestModuleRootsIgnoreWorkingDirectoryAndEnvironment(t *testing.T) {
	dir, external := t.TempDir(), t.TempDir()
	t.Chdir(external)
	t.Setenv("LUA_PATH", filepath.Join(external, "?.lua"))
	if err := os.Mkdir(filepath.Join(dir, "lua"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(external, "untrusted.lua"): `return "working directory module executed"`,
		filepath.Join(dir, "answer.lua"):         `return "legacy"`,
		filepath.Join(dir, "lua", "answer.lua"):  `return "lua"`,
		filepath.Join(dir, "init.lua"):           `assert(require("answer") == "lua"); assert(not pcall(require, "untrusted"))`,
	}
	for name, source := range files {
		if err := os.WriteFile(name, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := openAt(t.Context(), dir, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}

// openAt loads a runtime without packages. locations overrides the data and cache paths.
func openAt(parent context.Context, directory string, c config.Config, actions []string, locations ...config.Paths) (*Runtime, error) {
	if len(locations) > 1 {
		return nil, errors.New("plugin runtime accepts one location override")
	}
	var paths config.Paths
	if len(locations) == 1 {
		paths = locations[0]
	}
	return OpenWithOptions(parent, directory, c, actions, Options{Paths: paths})
}
