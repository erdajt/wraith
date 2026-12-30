package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// savedEdit is a call as the user saved it at the gate of a package, with the tool and the settings they were shown.
type savedEdit struct {
	arguments  json.RawMessage
	definition plugin.ToolDefinition
	settings   runSettings
}

// savedText is what the user made of the text a call would write, and the file and the arguments they saw it with.
type savedText struct {
	target    string
	before    session.FileState
	arguments json.RawMessage
	content   string
}

// takingText takes over the text the user saved for the change of a call. one that is what the file already holds
// leaves nothing to write.
func (a *App) takingText(call *pendingCall, d decision) (decision, error) {
	text, c := call.gating.text, call.prepared.change
	if text == nil || c == nil || !d.Asked || len(d.Arguments) != 0 {
		return decision{}, nil
	}
	if call.gating.edits++; call.gating.edits > gateEdits {
		return d, errors.New("its text was changed too often")
	}
	if c.before.State.Exists && text.content == string(c.before.Data) {
		return decision{Verdict: "deny", Asked: true, failed: errors.New("the user set the text back to what the file already held: nothing was changed")}, nil
	}
	call.gating.saved = &savedEdit{call.Arguments, call.prepared.definition, call.prepared.runSettings}
	d.Arguments, d.edited = call.Arguments, true
	return d, nil
}

// layText puts the text the user saved in place of the one a tool would write, as long as it is for the same request
// and the file is as they saw it. otherwise it stays in a file of its own.
func (a *App) layText(call *pendingCall) error {
	text, c := call.gating.text, call.prepared.change
	if text == nil {
		return nil
	}
	same := sameArguments(text.arguments, call.Arguments)
	if c != nil && same && text.target == c.target && text.before == c.before.State {
		c.Content, c.edited = text.content, true
		return nil
	}

	call.gating.text = nil
	why := "the request was changed after your edit"
	var err error
	if same {
		err = fmt.Errorf("%s changed while the change waited: read it again before you change it", a.pathShown(text.target))
		why = err.Error()
	}
	if file, failed := editor.Prepare(filepath.Join(a.Paths.Cache, "edits"), filepath.Ext(text.target), text.content); failed == nil {
		a.keepEdit(file, why)
	}
	return err
}

// unfitEdit is what the user made of a call that cannot run like that. a gate gets it back to let them go on with it.
type unfitEdit struct {
	Reason    string          `json:"reason"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// saving checks what the user made of a call the way it would run.
func (a *App) saving(call *pendingCall, changed session.Call) (*savedEdit, error) {
	next, p := &pendingCall{Call: changed}, &preparedCall{runtime: call.prepared.runtime, runSettings: call.prepared.runSettings}
	if err := a.preparePackageCall(next, p); err != nil {
		return nil, err
	}
	return &savedEdit{changed.Arguments, p.definition, p.runSettings}, nil
}

// asSaved reports whether a call is still exactly what the user saved: nobody changed it since, and it would run with
// the tool, the settings and the private values it had for them.
func (call *pendingCall) asSaved() bool {
	s, p := call.gating.saved, call.prepared
	return s != nil && p != nil && sameArguments(s.arguments, call.Arguments) && reflect.DeepEqual(s.definition, p.definition) &&
		s.settings.directory == p.directory && s.settings.shell == p.shell &&
		s.settings.timeout == p.timeout && slices.Equal(s.settings.environment, p.environment)
}
