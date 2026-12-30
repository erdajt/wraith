package plugin

import "slices"

// sentMutation is a change on its way to the host. it is held when it got there ahead of one it follows.
type sentMutation struct {
	SurfaceMutation
	held bool
}

// creates says whether a change makes a buffer, a window or a region.
func (m SurfaceMutation) creates() bool {
	return m.Operation == "buffer.create" || m.Operation == "window.create" || m.Operation == "region.create"
}

// touches says whether a change is about an object, or about a window that shows it or stands beside it.
func (m SurfaceMutation) touches(id string) bool {
	return m.ID == id || m.Window != nil && (m.Window.BufferID == id || m.Window.RelativeTo == id)
}

// send notes the changes among the effects of a finished callback, in order.
func (s *SurfaceStore) send(effects []Effect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, effect := range effects {
		if mutation, ok := effect.Data.(SurfaceMutation); ok {
			s.serial++
			mutation.Turn = s.serial
			effects[i].Data = mutation
			s.sent = append(s.sent, sentMutation{SurfaceMutation: mutation})
		}
	}
}

// expected is the store as it will be once the host has taken in all that was sent, which is what the next callback
// goes by.
func (s *SurfaceStore) expected() *SurfaceStore {
	s.mu.RLock()
	copy, pending := s.snapshotLocked(), slices.Clone(s.sent)
	s.mu.RUnlock()

	for _, sent := range pending {
		if copy.owners[sent.Owner] == sent.Lease {
			_, _ = copy.apply(sent.SurfaceMutation)
		}
	}
	return copy
}

// settle takes a change out of what is on its way.
func (s *SurfaceStore) settle(turn uint64) {
	s.sent = slices.DeleteFunc(s.sent, func(sent sentMutation) bool { return turn != 0 && sent.Turn == turn })
}

// abandon gives up a creation with all that was to follow it, as the window of a page.
func (s *SurfaceStore) abandon(id string) {
	if _, pending := s.reserved[id]; !pending {
		return
	}
	delete(s.reserved, id)

	var lost []string
	s.sent = slices.DeleteFunc(s.sent, func(sent sentMutation) bool {
		if sent.touches(id) && sent.creates() {
			lost = append(lost, sent.ID)
		}
		return sent.touches(id)
	})
	for _, id := range lost {
		s.abandon(id)
	}
}

// outrun moves a buffer the user wrote in past the revisions that changes on their way count on, so that none of them
// takes the text of the user for the one it was made from.
func (s *SurfaceStore) outrun(buffer *surfaceBufferRecord) {
	for _, sent := range s.sent {
		if sent.ID == buffer.ID {
			buffer.Revision++
		}
	}
}

// Discard gives up changes the host does not take in.
func (s *SurfaceStore) Discard(mutations []SurfaceMutation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, mutation := range mutations {
		s.settle(mutation.Turn)
		if mutation.creates() {
			s.abandon(mutation.ID)
		}
	}
}

// Hold keeps a change that got to the host ahead of an earlier one about the same object, and says whether it did. the
// workspace takes other callbacks in while one waits for something it asked for. a change given up with the creation it
// follows is held for good.
func (s *SurfaceStore) Hold(mutation SurfaceMutation) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.sent, func(sent sentMutation) bool { return sent.Turn == mutation.Turn })
	if mutation.Turn == 0 || at < 0 {
		return mutation.Turn != 0 && s.owners[mutation.Owner] == mutation.Lease
	}
	s.sent[at].held = s.follows(at)
	return s.sent[at].held
}

// follows says whether a change has to wait for an earlier one.
func (s *SurfaceStore) follows(at int) bool {
	next := s.sent[at]
	return slices.ContainsFunc(s.sent[:at], func(earlier sentMutation) bool {
		return next.touches(earlier.ID) || earlier.touches(next.ID)
	})
}

// Due takes the next held change that waits for nothing anymore.
func (s *SurfaceStore) Due() (SurfaceMutation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for at, sent := range s.sent {
		if sent.held && !s.follows(at) {
			s.sent = slices.Delete(s.sent, at, at+1)
			return sent.SurfaceMutation, true
		}
	}
	return SurfaceMutation{}, false
}
