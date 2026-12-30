package plugin

import (
	"errors"
	"fmt"
	"slices"
)

// applyRegion validates cached frames without invoking Lua during rendering.
// a latest edit to a region already removed does nothing. ahead of its creation, a removal keeps it from being drawn
// and a frame is the one it is drawn with.
func (s *SurfaceStore) applyRegion(m SurfaceMutation) (SurfaceDelta, error) {
	delta := SurfaceDelta{Operation: m.Operation}
	current, exists := s.regions[m.ID]
	if m.Operation != "region.create" {
		if !exists && m.Latest {
			reservation, pending := s.reserved[m.ID]
			if !pending || reservation.kind != "region" || reservation.owner != m.Owner {
				return delta, nil
			}
			if m.Operation == "region.set" {
				reservation.ahead = m.Region
				s.reserved[m.ID] = reservation
			} else {
				s.bury(m)
			}
			return delta, nil
		}
		if !exists {
			return delta, fmt.Errorf("region is no longer available: %s", m.ID)
		}
		if !m.Latest && m.Expected != current.Revision {
			return delta, fmt.Errorf("region %s changed: expected revision %d, current %d", m.ID, m.Expected, current.Revision)
		}
	}
	if m.Operation == "region.delete" {
		delete(s.regions, m.ID)
		delta.RemovedRegions = []string{m.ID}
		return delta, nil
	}
	if m.Region == nil || m.Operation != "region.create" && m.Operation != "region.set" {
		return delta, errors.New("region mutation requires a frame")
	}
	region := *m.Region
	if _, gone := s.buried[m.ID]; gone && m.Operation == "region.create" {
		delete(s.buried, m.ID)
		return delta, nil
	}
	if m.Operation == "region.create" {
		reservation, ok := s.reserved[m.ID]
		if !ok || reservation.kind != "region" || m.Expected != 0 || exists {
			return delta, errors.New("region creation requires a live reservation and revision zero")
		}
		if reservation.ahead != nil {
			region = *reservation.ahead
		}
		region.ID, region.Owner, region.Revision = m.ID, reservation.owner, 1
	} else {
		region.ID, region.Owner, region.Revision, region.Order = current.ID, current.Owner, current.Revision, current.Order
	}
	if !slices.Contains([]string{"header", "footer", "context", "status", "sidebar", "body", "welcome", "prompt", "activity"}, region.Slot) {
		return delta, errors.New("region slot must be header, footer, context, status, sidebar, body, welcome, prompt or activity")
	}
	if region.Slot == "prompt" && len(region.Lines) > 4 || region.Slot == "activity" && len(region.Lines) > 6 || len(region.Lines) > 200 || (region.Slot == "header" || region.Slot == "footer" || region.Slot == "context") && len(region.Lines) > 1 || region.Slot == "status" && len(region.Lines) > 2 {
		return delta, errors.New("region exceeds its slot line limit")
	}
	if _, err := validateSurfaceLines(region.Lines, 256<<10); err != nil {
		return delta, err
	}
	if err := validateSurfaceSpans(region.Lines, region.Spans); err != nil {
		return delta, err
	}
	if err := validateRegionLinks(region); err != nil {
		return delta, err
	}
	for _, dimension := range []int{region.Width, region.Height, region.Row, region.Column} {
		if dimension < 0 || dimension > 10000 {
			return delta, errors.New("region dimensions must be between zero and 10000")
		}
	}
	if region.Slot == "sidebar" && (region.Width == 0 || region.Width > 120) {
		return delta, errors.New("sidebar region width must be between 1 and 120")
	}
	if region.Slot == "body" && (region.Width == 0 || region.Height == 0) {
		return delta, errors.New("body region requires positive width and height")
	}
	if exists {
		unchanged := region.Slot == current.Slot && region.Width == current.Width && region.Height == current.Height && region.Row == current.Row && region.Column == current.Column && slices.Equal(region.Lines, current.Lines) && slices.Equal(region.Spans, current.Spans) && slices.Equal(region.Links, current.Links)
		if !unchanged {
			region.Revision++
		}
	} else {
		s.serial++
		region.Order = s.serial
	}
	s.regions[m.ID] = region.detached()
	delete(s.reserved, m.ID)
	region = region.detached()
	delta.Region = &region
	return delta, nil
}

// bury keeps what is removed ahead of its creation from being created when that arrives. a creation that never arrives
// leaves its mark behind, so the marks are dropped at 256, not kept without bound.
func (s *SurfaceStore) bury(m SurfaceMutation) {
	if _, pending := s.reserved[m.ID]; !pending {
		return
	}
	delete(s.reserved, m.ID)
	if s.buried == nil || len(s.buried) >= 256 {
		s.buried = map[string]struct{}{}
	}
	s.buried[m.ID] = struct{}{}
}
