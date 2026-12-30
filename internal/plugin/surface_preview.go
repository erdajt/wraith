package plugin

import (
	"maps"
	"slices"
)

// snapshot copies mutable store metadata while sharing immutable text between callback revisions.
func (s *SurfaceStore) snapshot() *SurfaceStore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked()
}

// snapshotLocked copies metadata while the caller holds the store lock.
func (s *SurfaceStore) snapshotLocked() *SurfaceStore {
	copy := &SurfaceStore{
		prefix: s.prefix, serial: s.serial, closed: s.closed,
		owners: maps.Clone(s.owners), reserved: maps.Clone(s.reserved),
		buffers: make(map[string]*surfaceBufferRecord, len(s.buffers)),
		windows: maps.Clone(s.windows), regions: maps.Clone(s.regions),
	}
	for id, buffer := range s.buffers {
		copy.buffers[id] = buffer.detached()
	}
	return copy
}

// detached is a record whose layers nobody else changes.
func (r surfaceBufferRecord) detached() *surfaceBufferRecord {
	r.decorations = slices.Clone(r.decorations)
	bindings := make(map[string][]surfaceBinding, len(r.bindings))
	for key, layers := range r.bindings {
		bindings[key] = slices.Clone(layers)
	}
	r.bindings = bindings
	return &r
}

// arrive puts the buffers and windows that are still being created where a callback looks for them.
func (s *SurfaceStore) arrive() {
	for id, reservation := range s.reserved {
		if reservation.buffer != nil {
			s.buffers[id] = reservation.buffer.detached()
			delete(s.reserved, id)
		} else if reservation.window != nil {
			s.windows[id] = *reservation.window
			delete(s.reserved, id)
		}
	}
}

// sentSurfaces keeps the buffers and windows that are still being created as a finished callback saw them last.
func (s *SurfaceStore) sentSurfaces(seen *SurfaceStore) {
	if seen == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, reservation := range s.reserved {
		reservation.buffer, reservation.window = seen.buffers[id], nil
		if window, ok := seen.windows[id]; ok {
			reservation.window = &window
		}
		s.reserved[id] = reservation
	}
}

// pendingReservations keeps only ids whose creation has not been committed or abandoned.
func (s *SurfaceStore) pendingReservations(ids []string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var pending []string
	for _, id := range ids {
		if _, exists := s.reserved[id]; exists {
			pending = append(pending, id)
		}
	}
	return pending
}
