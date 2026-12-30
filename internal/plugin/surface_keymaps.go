package plugin

import (
	"errors"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/keymap"
)

// setBufferKeymap layers caller-owned mappings without changing the buffer creator's lifetime.
func setBufferKeymap(buffer *surfaceBufferRecord, mutation SurfaceMutation) error {
	if mutation.Binding == nil {
		return errors.New("buffer keymap requires a binding")
	}
	binding := *mutation.Binding
	binding.Buffer = buffer.ID
	identity, err := bindingIdentity(binding)
	if err != nil {
		return err
	}
	deleted := mutation.Operation == "buffer.del_keymap"
	if !deleted {
		if _, err := keymap.New([]keymap.Binding{binding}); err != nil {
			return err
		}
	}
	if buffer.bindings == nil {
		buffer.bindings = map[string][]surfaceBinding{}
	}
	layers := slices.DeleteFunc(slices.Clone(buffer.bindings[identity]), func(layer surfaceBinding) bool { return layer.owner == mutation.Owner })
	layers = append(layers, surfaceBinding{ownedBinding: ownedBinding{owner: mutation.Owner, binding: binding, deleted: deleted}, targetOwner: mutation.TargetOwner})
	if len(buffer.bindings) >= 512 && len(buffer.bindings[identity]) == 0 {
		return errors.New("buffer keymap limit reached")
	}
	count := len(layers)
	for id, existing := range buffer.bindings {
		if id != identity {
			count += len(existing)
		}
	}
	if count > 1024 {
		return errors.New("buffer keymap layer limit reached")
	}
	if slices.Equal(layers, buffer.bindings[identity]) {
		return nil
	}
	buffer.bindings[identity] = layers
	buffer.refreshKeymaps()
	buffer.Revision++
	return nil
}

// refreshKeymaps exposes only the highest live definition for each buffer-local sequence.
func (buffer *surfaceBufferRecord) refreshKeymaps() {
	buffer.Keymaps = nil
	var keys []string
	for key := range buffer.bindings {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		layers := buffer.bindings[key]
		if len(layers) > 0 && !layers[len(layers)-1].deleted {
			buffer.Keymaps = append(buffer.Keymaps, layers[len(layers)-1].binding)
		}
	}
}

// sentMappings keeps the callbacks of the key mappings among effects until the host has taken them in: another callback
// may run and drop what nothing uses before that.
func (s *SurfaceStore) sentMappings(effects []Effect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, effect := range effects {
		if mutation, ok := effect.Data.(SurfaceMutation); ok && mutation.Binding != nil && strings.HasPrefix(mutation.Binding.Action, "lua.callback.") {
			s.mapped[mutation.Binding.Action] = mutation.Owner
		}
	}
}

// callbackReferences retains hidden mappings so unloading an override can restore its callback.
func (s *SurfaceStore) callbackReferences() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	retained := map[string]bool{}
	for id := range s.mapped {
		retained[id] = true
	}
	for _, buffer := range s.buffers {
		for _, layers := range buffer.bindings {
			for _, layer := range layers {
				if !layer.deleted {
					retained[layer.binding.Action] = true
				}
			}
		}
	}
	return retained
}
