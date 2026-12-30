package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// ProviderDefinition declares callbacks selected by an explicit plugin provider profile.
// Calls says the provider takes a conversation's earlier calls as calls, each followed by its tool result.
type ProviderDefinition struct {
	Name, Description, Owner, Lease string
	Models, Show, Chat              string
	Revision                        uint64
	Calls                           bool
}

// ToolDefinition binds a model-visible schema to one approved asynchronous handler.
// an Inline tool is answered in place: no approval, no job, and its result is the reply the model reads.
// a FreeText tool takes text that is not the model's own to vouch for, such as a file's: a reference to a
// variable nobody set stays as it is written there, where any other tool's call is refused for it.
// a tool that takes References gets them as they are written, not the private values, and a Long one may keep its
// call open for a day. one that Hides keeps its answer to what the assistant may know when a gate hides the output. all
// three are for tools answered in place. a tool of the user's Own conversation is not there in one
// that another conversation started.
type ToolDefinition struct {
	Name, Description, Owner, Lease, Callback, Approval string
	Prepare                                             string
	Parameters                                          json.RawMessage
	Revision                                            uint64
	Background                                          bool
	Inline                                              bool
	FreeText, References, Long, Hides, Own              bool
	Preview                                             ToolPreview
}

// Binding is what a call to the tool is bound to: "run", or "prepare" for what it does before its gates are asked.
func (d ToolDefinition) Binding(method string) InvocationBinding {
	callback := map[string]string{"run": d.Callback, "prepare": d.Prepare}[method]
	return InvocationBinding{"tool", d.Name, method, d.Owner, d.Lease, callback, d.Revision}
}

// Meanwhile is what a call is answered with when its turn goes on before the job it started has ended.
type Meanwhile struct {
	Text    string `json:"text"`
	Summary string `json:"summary"`
	AfterMS int64  `json:"after_ms"`
	Row
}

// Row is what the user sees when they open a row, in place of what the assistant reads.
type Row struct {
	Detail string   `json:"detail"`
	Facts  []string `json:"facts"`
}

// MaxFacts bounds the facts under the detail of a row.
const MaxFacts = 16

// Validate checks what a package shows on a row before its host waits with it.
func (r Row) Validate() error {
	if len(r.Detail) > 64<<10 || len(r.Facts) > MaxFacts {
		return fmt.Errorf("a row shows a detail of at most 64 kib and %d facts", MaxFacts)
	}
	for _, fact := range r.Facts {
		if len(fact) > 1024 {
			return errors.New("a fact of a row exceeds 1024 bytes")
		}
	}
	return nil
}

type ToolPreview struct {
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text,omitempty"`
	Before  string `json:"before,omitempty"`
}

type extensionState struct {
	catalogDirty   bool
	providerLayers map[string][]ProviderDefinition
	toolLayers     map[string][]ToolDefinition
}

// cloneExtensions preserves covered definitions while a callback awaits host publication.
func (e *engine) cloneExtensions() extensionState {
	result := extensionState{catalogDirty: e.catalogDirty, providerLayers: maps.Clone(e.providerLayers), toolLayers: maps.Clone(e.toolLayers)}
	for name, layers := range result.providerLayers {
		result.providerLayers[name] = slices.Clone(layers)
	}
	for name, layers := range result.toolLayers {
		result.toolLayers[name] = slices.Clone(layers)
	}
	return result
}

// refreshExtensions publishes visible definitions and restores covered owners after removal.
func (e *engine) refreshExtensions() {
	e.catalogDirty = true
	e.manifest.Providers = nil
	e.manifest.Tools = nil
	for _, name := range slices.Sorted(maps.Keys(e.providerLayers)) {
		layers := e.providerLayers[name]
		if len(layers) > 0 {
			e.manifest.Providers = append(e.manifest.Providers, layers[len(layers)-1])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(e.toolLayers)) {
		layers := e.toolLayers[name]
		if len(layers) > 0 {
			e.manifest.Tools = append(e.manifest.Tools, layers[len(layers)-1])
		}
	}
}

// removeOwnerExtensions removes only the retiring owner's layers before publication.
func (e *engine) removeOwnerExtensions(owner string) {
	for name, layers := range e.providerLayers {
		e.providerLayers[name] = slices.DeleteFunc(layers, func(definition ProviderDefinition) bool { return definition.Owner == owner })
		if len(e.providerLayers[name]) == 0 {
			delete(e.providerLayers, name)
		}
	}
	for name, layers := range e.toolLayers {
		e.toolLayers[name] = slices.DeleteFunc(layers, func(definition ToolDefinition) bool { return definition.Owner == owner })
		if len(e.toolLayers[name]) == 0 {
			delete(e.toolLayers, name)
		}
	}
	e.refreshExtensions()
}

// retainExtensionCallbacks keeps hidden implementations available until their owner leaves.
func (e *engine) retainExtensionCallbacks(retained map[string]bool) {
	for _, layers := range e.providerLayers {
		for _, definition := range layers {
			retained[definition.Models], retained[definition.Show], retained[definition.Chat] = true, true, true
		}
	}
	for _, layers := range e.toolLayers {
		for _, definition := range layers {
			retained[definition.Callback] = true
			if definition.Prepare != "" {
				retained[definition.Prepare] = true
			}
		}
	}
}
