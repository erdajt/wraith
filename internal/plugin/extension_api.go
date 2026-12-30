package plugin

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/modeltool"
	lua "github.com/yuin/gopher-lua"
)

var extensionName = config.KeyName

const maxToolPreview = 4 << 10

// installMeanwhile lets a tool that is answered in place leave the answer its call gets if the turn goes on first.
func (e *engine) installMeanwhile(tools *lua.LTable) {
	tools.RawSetString("meanwhile", e.L.NewFunction(func(L *lua.LState) int {
		id := L.CheckString(1)
		if id != e.invocationID || !e.invocations.valid(id) {
			L.RaiseError("invocation is canceled or does not belong to this callback")
		}
		var answer Meanwhile
		decodeTypedValue(L, L.CheckTable(2), &answer)
		if strings.TrimSpace(answer.Text) == "" || len(answer.Text) > 64<<10 || len(answer.Summary) > 1024 || answer.AfterMS < 0 || answer.AfterMS > (24*time.Hour).Milliseconds() {
			L.RaiseError("tools.meanwhile requires a text of at most 64 kib, a short summary and after_ms within 24 hours")
		}
		if err := answer.Row.Validate(); err != nil {
			L.RaiseError("tools.meanwhile: %v", err)
		}
		e.emit(L, Effect{Name: "tool.meanwhile", Argument: id, Data: answer})
		return 0
	}))
}

// installExtensions registers transport and model tool handlers through owned definition layers.
func (e *engine) installExtensions(api *lua.LTable) {
	e.providerLayers = map[string][]ProviderDefinition{}
	e.toolLayers = map[string][]ToolDefinition{}
	for _, kind := range []string{"providers", "tools"} {
		api.RawSetString(kind, e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
			"register": func(L *lua.LState) int {
				e.registration(L)
				name, options := L.CheckString(1), L.CheckTable(2)
				if !extensionName.MatchString(name) {
					L.RaiseError("invalid extension name")
				}
				var description string
				var replace, background, inline, freeText, references, long, own, calls bool
				approval, decided := "required", false
				var parameters json.RawMessage
				var preview ToolPreview
				callbacks := map[string]*lua.LFunction{}
				options.ForEach(func(key, value lua.LValue) {
					switch key.String() {
					case "description":
						decodeTypedValue(L, value, &description)
					case "replace":
						decodeTypedValue(L, value, &replace)
					case "approval":
						if kind != "tools" {
							L.RaiseError("provider does not accept approval")
						}
						decodeTypedValue(L, value, &approval)
						decided = true
					case "background":
						if kind != "tools" {
							L.RaiseError("provider does not accept background")
						}
						decodeTypedValue(L, value, &background)
					case "calls":
						if kind != "providers" {
							L.RaiseError("tool does not accept calls")
						}
						decodeTypedValue(L, value, &calls)
					case "inline":
						if kind != "tools" {
							L.RaiseError("provider does not accept inline")
						}
						decodeTypedValue(L, value, &inline)
					case "free_text":
						if kind != "tools" {
							L.RaiseError("provider does not accept free_text")
						}
						decodeTypedValue(L, value, &freeText)
					case "references":
						if kind != "tools" {
							L.RaiseError("provider does not accept references")
						}
						decodeTypedValue(L, value, &references)
					case "long":
						if kind != "tools" {
							L.RaiseError("provider does not accept long")
						}
						decodeTypedValue(L, value, &long)
					case "scope":
						if kind != "tools" {
							L.RaiseError("provider does not accept scope")
						}
						if value != lua.LString("own") && value != lua.LString("any") {
							L.RaiseError("the scope of a tool is own or any")
						}
						own = value == lua.LString("own")
					case "parameters":
						if kind != "tools" {
							L.RaiseError("provider does not accept parameters")
						}
						decoded, err := e.jsonCodec.toGo(value, 0, &jsonBudget{active: map[*lua.LTable]bool{}})
						if err != nil {
							L.RaiseError("tool parameters: %v", err)
						}
						parameters, err = json.Marshal(decoded)
						if err != nil {
							L.RaiseError("tool parameters: %v", err)
						}
					case "preview":
						if kind != "tools" {
							L.RaiseError("provider does not accept preview")
						}
						decodeTypedValue(L, value, &preview)
						if len(preview.Subject)+len(preview.Text)+len(preview.Before) > maxToolPreview {
							L.RaiseError("tool preview selectors exceed 4 kib")
						}
						if preview.Before != "" && preview.Text == "" {
							L.RaiseError("tool preview before requires text")
						}
						for _, selector := range []string{preview.Subject, preview.Text, preview.Before} {
							if _, err := modeltool.ParseDraftPointer(selector); err != nil {
								L.RaiseError("tool preview: %v", err)
							}
						}
					case "models", "show", "chat", "run", "prepare":
						fn, ok := value.(*lua.LFunction)
						if !ok || (kind == "tools") != (key.String() == "run" || key.String() == "prepare") {
							L.RaiseError("invalid extension callback")
						}
						callbacks[key.String()] = fn
					default:
						L.RaiseError("unknown extension option: %s", key)
					}
				})
				if len(description) > 4096 {
					L.RaiseError("extension description exceeds 4096 bytes")
				}
				owner, lease := e.owner, e.surfaceLease()
				if kind == "providers" {
					layers := e.providerLayers[name]
					if len(layers) > 0 && !replace || len(layers) >= 32 || len(layers) == 0 && len(e.providerLayers) >= 32 {
						L.RaiseError("provider exists or registration limit reached")
					}
					if callbacks["models"] == nil || callbacks["show"] == nil || callbacks["chat"] == nil {
						L.RaiseError("provider requires models show and chat callbacks")
					}
					e.pruneCallbacks()
					if len(e.functions)+3 > 512 {
						L.RaiseError("provider callbacks exceed runtime limit")
					}
					definition := ProviderDefinition{Name: name, Description: description, Owner: owner, Lease: lease, Calls: calls}
					definition.Models = e.callback(L, callbacks["models"])
					definition.Show = e.callback(L, callbacks["show"])
					definition.Chat = e.callback(L, callbacks["chat"])
					definition.Revision = e.serial
					layers = slices.DeleteFunc(layers, func(old ProviderDefinition) bool { return old.Owner == owner })
					e.providerLayers[name] = append(layers, definition)
				} else {
					layers := e.toolLayers[name]
					if slices.Contains([]string{"run", "command", "output", "poll", "request_command", "read_output", "extension", "wraith-run", "wraith-tool"}, name) || len(layers) > 0 && !replace || len(layers) >= 32 || len(layers) == 0 && len(e.toolLayers) >= 64 {
						L.RaiseError("tool is reserved or registration limit reached")
					}
					if callbacks["run"] == nil || !slices.Contains([]string{"required", "read_only", "none"}, approval) {
						L.RaiseError("tool requires a callback and valid approval policy")
					}
					if inline && (background || decided) {
						L.RaiseError("an inline tool is answered in place: it takes neither background nor an approval policy")
					}
					if !inline && (references || long) {
						L.RaiseError("references and long are for an inline tool")
					}
					if inline {
						approval = "none"
					}
					if _, err := modeltool.Compile(parameters); err != nil {
						L.RaiseError("%v", err)
					}
					prepare := ""
					if callbacks["prepare"] != nil {
						prepare = e.callback(L, callbacks["prepare"])
					}
					callback := e.callback(L, callbacks["run"])
					definition := ToolDefinition{Prepare: prepare, Name: name, Description: description, Owner: owner, Lease: lease, Callback: callback, Approval: approval, Parameters: parameters, Revision: e.serial, Background: background, Inline: inline, FreeText: freeText, References: references, Long: long, Own: own, Preview: preview}
					layers = slices.DeleteFunc(layers, func(old ToolDefinition) bool { return old.Owner == owner })
					e.toolLayers[name] = append(layers, definition)
				}
				e.refreshExtensions()
				return 0
			},
			"unregister": func(L *lua.LState) int {
				e.registration(L)
				name := L.CheckString(1)
				if kind == "providers" {
					e.providerLayers[name] = slices.DeleteFunc(e.providerLayers[name], func(definition ProviderDefinition) bool { return definition.Owner == e.owner })
					if len(e.providerLayers[name]) == 0 {
						delete(e.providerLayers, name)
					}
				} else {
					e.toolLayers[name] = slices.DeleteFunc(e.toolLayers[name], func(definition ToolDefinition) bool { return definition.Owner == e.owner })
					if len(e.toolLayers[name]) == 0 {
						delete(e.toolLayers, name)
					}
				}
				e.refreshExtensions()
				return 0
			},
		}))
	}
}
