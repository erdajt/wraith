package ui

import "github.com/erdajt/wraith/internal/keymap"

type surfaceKeymapCache struct {
	base     *keymap.Registry
	revision uint64
	registry *keymap.Registry
}

// lookupSurfaceKeys overlays cached local mappings for native and plugin-owned buffers. what is asked about a call is
// answered with the keys the user knows: no package can put another choice on one of them.
func (a *App) lookupSurfaceKeys(keys []string) keymap.Match {
	if a.asking() != nil && a.inputMode() == "picker" {
		return a.keymaps.Without(a.pluginManifest.PackageKeys).Lookup("picker", keys)
	}

	id := ""
	if a.pluginDialog != nil {
		id = a.pluginDialog.buffer.ID
	} else if view := a.focusedSurfaceView(); a.popup == nil && a.shown.inspection == nil && view != nil {
		id = view.window.BufferID
	} else if a.popup == nil && a.shown.inspection == nil && !a.commandMode && (a.focus == "prompt" || a.focus == "chat") {
		projection := "prompt"
		if a.focus == "chat" {
			projection = "conversation"
		}
		for _, buffer := range a.surfaceBuffers {
			if buffer.Projection == projection {
				id = buffer.ID
				break
			}
		}
	}
	buffer, ok := a.surfaceBuffers[id]
	if !ok || len(buffer.Keymaps) == 0 {
		return a.keymaps.Lookup(a.inputMode(), keys)
	}
	cached := a.surfaceKeymaps[id]
	if cached.base != a.keymaps || cached.revision != buffer.Revision {
		bindings := append(a.keymaps.Bindings(), buffer.Keymaps...)
		registry, err := keymap.New(bindings)
		if err != nil {
			a.notice = "buffer keymap: " + err.Error()
			return a.keymaps.Lookup(a.inputMode(), keys)
		}
		cached = surfaceKeymapCache{a.keymaps, buffer.Revision, registry}
		if a.surfaceKeymaps == nil {
			a.surfaceKeymaps = map[string]surfaceKeymapCache{}
		}
		a.surfaceKeymaps[id] = cached
	}
	return cached.registry.LookupBuffer(id, a.inputMode(), keys)
}

// windowMaps reports whether the focused window of a package has a mapping of its own for a key. a shell has none for
// the key that interrupts its program.
func (a *App) windowMaps(key string) bool {
	view := a.focusedSurfaceView()
	if view == nil || a.popup != nil || a.shown.inspection != nil || a.pluginDialog != nil || a.commandMode || a.shellFocused() {
		return false
	}
	id := view.window.BufferID
	own, err := keymap.New(a.surfaceBuffers[id].Keymaps)
	return err == nil && own.LookupBuffer(id, a.inputMode(), []string{key}).Exact
}
