package ui

import "github.com/erdajt/wraith/internal/plugin"

// discardPluginSurfaces gives up what a dropped chain of callbacks was still to change.
func discardPluginSurfaces(m pluginResultMsg) {
	for current := &m; current != nil; current = current.Parent {
		var dropped []plugin.SurfaceMutation
		for _, effect := range current.Result.Effects {
			if mutation, ok := effect.Data.(plugin.SurfaceMutation); ok && effect.Name == "surface.apply" {
				dropped = append(dropped, mutation)
			}
		}
		if current.Runtime != nil {
			current.Runtime.Surfaces().Discard(dropped)
		}
	}
}
