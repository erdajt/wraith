package plugin

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/commandline"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/keymap"
	lua "github.com/yuin/gopher-lua"
)

// CommandBinding identifies one visible native or plugin command definition.
type CommandBinding struct {
	Kind, Name, LookupName, Callback, Owner, Lease string
}

// CommandInput retains the original workspace constraints for command replay.
type CommandInput struct {
	Target, Session, Mode string
}

// CommandCall carries admitted arguments separately from definition and input identity.
type CommandCall struct {
	Binding                                   CommandBinding
	Argument, TypedName, Origin, SourceOrigin string
	Bang, Direct                              bool
	Input                                     *CommandInput
}

// Binding captures this plugin command's generation-local destination.
func (c Command) Binding() CommandBinding {
	return CommandBinding{Kind: "plugin", Name: c.Name, LookupName: c.Name, Callback: c.Callback, Owner: c.Owner, Lease: c.Lease}
}

// Validate rejects malformed command metadata without exposing argument contents.
func (c CommandCall) Validate() error {
	if len(c.Binding.Name) > 80 || !commandName.MatchString(c.Binding.Name) && !(c.Binding.Kind == "native" && c.Binding.Name == "?") {
		return errors.New("invalid command name")
	}
	if c.Binding.Kind == "plugin" && c.Origin == "prompt" {
		if err := commandline.ValidatePrompt(c.Argument); err != nil {
			return err
		}
	} else if c.Binding.Kind == "plugin" || c.Origin == "replay" {
		if err := commandline.ValidateArgument(c.Argument); err != nil {
			return err
		}
	} else if c.Binding.Kind == "native" && len(c.Argument) > 64<<10 {
		return errors.New("native command argument exceeds 65536 bytes")
	}
	switch c.Binding.Kind {
	case "plugin":
		if len(c.Binding.LookupName) > 80 || !commandAlias.MatchString(c.Binding.LookupName) {
			return errors.New("invalid command lookup name")
		}
		if c.Binding.Callback == "" || c.Binding.Owner == "" || c.Binding.Lease == "" {
			return errors.New("incomplete command binding")
		}
	case "native":
		if c.Binding.LookupName != c.Binding.Name || c.Binding.Callback != "" || c.Binding.Owner != "" || c.Binding.Lease != "" || c.Bang {
			return errors.New("invalid native command binding")
		}
	default:
		return errors.New("invalid command binding kind")
	}
	if c.Bang && (strings.HasSuffix(c.Binding.Name, "!") || strings.HasSuffix(c.Binding.LookupName, "!")) {
		return errors.New("literal bang commands cannot also enable bang")
	}
	if !slices.Contains([]string{"colon", "slash", "action", "prompt"}, c.SourceOrigin) {
		return errors.New("invalid command source origin")
	}
	if c.Direct && (c.SourceOrigin != "slash" || c.Binding.Kind != "plugin") {
		return errors.New("only a slash gives a command a word that is none")
	}
	if c.Origin != "replay" && (c.Origin != c.SourceOrigin || c.Input != nil) {
		return errors.New("invalid command origin or input constraints")
	}
	if c.TypedName != c.Binding.LookupName && !(c.Bang && (c.SourceOrigin == "colon" || c.SourceOrigin == "slash") && c.TypedName == c.Binding.LookupName+"!") {
		return errors.New("invalid typed command name")
	}
	if c.Origin != "replay" {
		return nil
	}
	if c.Input == nil || len(c.Input.Target) != 64 || c.Input.Target != strings.ToLower(c.Input.Target) {
		return errors.New("invalid command replay target")
	}
	if _, err := hex.DecodeString(c.Input.Target); err != nil {
		return errors.New("invalid command replay target")
	}
	if c.Input.Session == "" || len(c.Input.Session) > 256 || !utf8.ValidString(c.Input.Session) || strings.ContainsRune(c.Input.Session, 0) {
		return errors.New("invalid command replay session")
	}
	if c.Input.Mode == "*" {
		return errors.New("invalid command replay mode")
	}
	if _, err := keymap.New([]keymap.Binding{{Mode: c.Input.Mode, Keys: "<Esc>", Action: "validate"}}); err != nil {
		return errors.New("invalid command replay mode")
	}
	return nil
}

// SubmitCommand queues a plugin command without resolving a replacement by name.
func (r *Runtime) SubmitCommand(call CommandCall, snapshot any, c config.Config, invocationID string) (<-chan Result, error) {
	call, err := r.prepareCommandCall(call, invocationID)
	if err != nil {
		return nil, err
	}
	return r.submit(call.Binding.Callback, "", snapshot, c, dispatchOptions{command: &call, invocationID: invocationID})
}

// prepareCommandCall validates and detaches command metadata before queue admission.
func (r *Runtime) prepareCommandCall(call CommandCall, invocationID string) (CommandCall, error) {
	if err := call.Validate(); err != nil {
		return CommandCall{}, err
	}
	if call.Binding.Kind != "plugin" {
		return CommandCall{}, errors.New("native commands must run on the ui")
	}
	if invocationID != "" && !r.InvocationValid(invocationID) {
		return CommandCall{}, errors.New("invocation is no longer active")
	}
	if call.Input != nil {
		input := *call.Input
		call.Input = &input
	}
	return call, nil
}

// matchesCommand checks visibility as well as the destination's supported bang behavior.
func (c CommandCall) matchesCommand(manifest Manifest) bool {
	entry, found := manifest.LookupCommand(c.Binding.LookupName)
	return found && c.Binding == entry.Binding && (!c.Bang || entry.Bang)
}

// matchesInput compares replay constraints with detached host workspace state.
func (c CommandCall) matchesInput(snapshot any) bool {
	if c.Input == nil {
		return true
	}
	state, _ := snapshot.(map[string]any)
	session, _ := state["session"].(map[string]any)
	input, _ := state["input"].(map[string]any)
	return state["target"] == c.Input.Target && session["id"] == c.Input.Session && input["mode"] == c.Input.Mode
}

// commandContext adds typed metadata without trusting fields from a workspace snapshot.
func (e *engine) commandContext(value lua.LValue, call *CommandCall) lua.LValue {
	if call == nil {
		return value
	}
	ctx, ok := value.(*lua.LTable)
	if !ok {
		ctx = e.L.NewTable()
	}
	metadata := e.L.NewTable()
	metadata.RawSetString("name", lua.LString(call.Binding.Name))
	metadata.RawSetString("typed_name", lua.LString(call.TypedName))
	metadata.RawSetString("bang", lua.LBool(call.Bang))
	metadata.RawSetString("direct", lua.LBool(call.Direct))
	metadata.RawSetString("origin", lua.LString(call.Origin))
	metadata.RawSetString("source_origin", lua.LString(call.SourceOrigin))
	ctx.RawSetString("command", metadata)
	ctx.RawSetString("argument", lua.LString(call.Argument))
	ctx.RawSetString("argument_truncated", lua.LFalse)
	return ctx
}
