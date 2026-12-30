package plugin

import (
	"fmt"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/modeltool"
)

// validateRegistry rejects conflicting callback effects and invalid registrations before publication.
func (e *engine) validateRegistry() error {
	if err := e.validateDeferredEffects(); err != nil {
		return err
	}
	if err := e.manifest.Config.Validate(); err != nil {
		return err
	}
	for _, binding := range e.manifest.Config.Keymaps {
		if binding.Input == "" && !e.actions[binding.Action] && e.functions[binding.Action] == nil && !NamesCommand(binding.Action) {
			return fmt.Errorf("keymap %q: %w", binding.Keys, config.UnknownAction(binding.Action))
		}
	}
	for _, layers := range e.bindingLayers {
		for _, layer := range layers {
			if !layer.deleted && completerID(layer.binding.Action) {
				return fmt.Errorf("keymap %q: unknown action %s", layer.binding.Keys, layer.binding.Action)
			}
		}
	}
	if e.catalogDirty {
		definitions := make([]modeltool.Definition, 0, len(e.manifest.Tools))
		for _, tool := range e.manifest.Tools {
			definitions = append(definitions, modeltool.Definition{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters})
		}
		catalog, err := modeltool.NewCatalog(definitions)
		if err != nil {
			return err
		}
		e.manifest.ToolCatalog = catalog
		e.catalogDirty = false
	}
	return nil
}
