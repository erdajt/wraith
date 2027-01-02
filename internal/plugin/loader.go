package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// installLoader preserves preload while bounding source reads from explicit package paths.
func (e *engine) installLoader(directory string) error {
	if strings.ContainsAny(directory, ";?\x00") {
		return errors.New("lua configuration path cannot contain semicolon, question mark or nul")
	}
	L := e.L
	pkg := L.GetGlobal("package")
	loaders := L.GetField(pkg, "loaders").(*lua.LTable)
	loaders.RawSetInt(2, L.NewFunction(func(L *lua.LState) int {
		name := strings.ReplaceAll(L.CheckString(1), ".", string(filepath.Separator))
		path, ok := L.GetField(pkg, "path").(lua.LString)
		if !ok {
			L.RaiseError("package.path must be a string")
		}
		var missing []string
		for _, pattern := range strings.Split(string(path), ";") {
			if pattern == "" {
				continue
			}
			filename := strings.ReplaceAll(pattern, "?", name)
			fn, err := loadFile(L, filename)
			if errors.Is(err, os.ErrNotExist) {
				missing = append(missing, fmt.Sprintf("no file %q", filename))
				continue
			}
			if err != nil {
				L.RaiseError("module %s: %v", L.CheckString(1), err)
			}
			L.Push(fn)
			return 1
		}
		L.Push(lua.LString(strings.Join(missing, "\n\t")))
		return 1
	}))
	return nil
}

// installDiagnostics routes print through notices instead of writing into the terminal frame.
func (e *engine) installDiagnostics(api *lua.LTable) {
	L := e.L
	capabilities := L.NewTable()
	for _, name := range []string{"trusted_lua", "runtimepath", "stdpath"} {
		capabilities.RawSetString(name, lua.LBool(name == "trusted_lua"))
	}
	for _, name := range []string{
		"live_registration", "custom_events", "plugin_lifecycle", "plugins_unload_many", "plugins_state", "plugins_identity", "plugins_official", "plugins_required", "plugins_starting", "window_center", "tool_approval_none", "tool_inline", "file_tokens", "tool_previews", "tool_free_text", "tool_references", "tool_long", "tool_prepare", "tool_change", "tool_change_counts", "gate_attended", "status_header", "standins_bare", "tool_commands", "tool_hides", "tool_instructs", "tool_rest", "tool_changed", "jobs_shared", "jobs_file", "job_stop", "stop_asked", "jobs_start", "jobs_writes", "jobs_own", "tools_meanwhile", "assistant_queries", "ready_replay", "scheduling", "detached_scheduling",
		"metadata_event_listeners", "owned_registration_release", "owned_event_listeners", "event_match_metadata", "event_pattern_matching", "event_pattern_matching_async", "keymap_replay",
		"command_metadata", "command_leader", "command_prompt", "command_execution", "command_replay", "command_aliases", "command_optional_arguments", "command_scope", "command_completions", "command_direct",
		"json", "json_encode_limits", "json_large", "json_indent", "filesystem", "http", "timers", "managed_resources", "process",
		"buffers", "windows", "window_ratios", "window_area", "terminals", "blocks", "blocks_get", "row_opened", "regions", "compact_header", "context_region", "region_links", "activity_region", "jobs_all", "job_buffers", "jobs_share", "editor_buffer", "job_event_labels", "dialogs", "dialog_questions", "model_ask", "editor_open", "editor_saved", "terminals_paste", "text_hash", "text_diff", "file_locks", "files_restore", "files_search", "shell_source", "shell_outline", "shell_writes", "buffer_keymaps",
		"hooks", "gates", "instructions", "standins", "standins_redact", "providers", "provider_drafts", "model_tools", "invocations", "deferred_invocations", "workspace_queries", "conversations_tell", "tell_asked", "conversations_own_rest", "terminals_shared", "conversations_create", "tool_scope", "row_details", "requests_before", "requests_think", "package_settings", "settings_sections", "themes", "theme_paths", "plugins_named", "gate_hidden", "gate_edits", "gate_shown", "sessions_words", "keymap_default", "status", "status_values", "status_label", "activity_status", "latest_user", "images",
	} {
		capabilities.RawSetString(name, lua.LTrue)
	}
	capabilities.RawSetString("luajit", lua.LFalse)
	capabilities.RawSetString("native_modules", lua.LFalse)
	api.RawSetString("capabilities", capabilities)
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		e.guardModuleMetadata(L, "print")
		parts := make([]string, L.GetTop())
		for i := range parts {
			if err := L.CallByParam(lua.P{Fn: L.GetGlobal("tostring"), NRet: 1, Protect: true}, L.Get(i+1)); err != nil {
				L.RaiseError("print: %v", err)
			}
			parts[i] = L.CheckString(-1)
			L.Pop(1)
		}
		message := strings.Join(parts, "\t")
		if len(message) > 64<<10 {
			L.RaiseError("print exceeds 64 kib")
		}
		if e.setup {
			if len(e.manifest.Diagnostics) >= 64 {
				L.RaiseError("startup diagnostic limit reached")
			}
			e.manifest.Diagnostics = append(e.manifest.Diagnostics, message)
		} else if !e.closing {
			e.emit(L, Effect{Name: "notify", Argument: message})
		}
		return 0
	}))
}
