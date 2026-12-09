package plugin

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/erdajt/wraith/internal/config"
)

// NativeProjection supplies the desired text of one native workspace buffer.
type NativeProjection struct {
	Slot      string
	Lines     []string
	Truncated bool
	Baseline  *NativeProjectionBaseline
}

// NativeProjectionBaseline records the native buffer and every window observed before admission.
type NativeProjectionBaseline struct {
	BufferID string
	Revision uint64
	Windows  map[string]uint64
}

// SubmitCommandPrepared commits native projections only when the command can enter the queue.
// the capacity check holds until the send: all producers hold r.mu, and the consumer can only free capacity.
func (r *Runtime) SubmitCommandPrepared(call CommandCall, snapshot any, c config.Config, invocationID string, projections []NativeProjection) (<-chan Result, []SurfaceDelta, error) {
	call, err := r.prepareCommandCall(call, invocationID)
	if err != nil {
		return nil, nil, err
	}
	if len(projections) > 2 {
		return nil, nil, errors.New("command supports at most two native projections")
	}
	projections = slices.Clone(projections)
	seen := map[string]bool{}
	for index, projection := range projections {
		if projection.Slot != "prompt" && projection.Slot != "conversation" || seen[projection.Slot] {
			return nil, nil, errors.New("command projections require unique prompt or conversation slots")
		}
		if _, err := validateSurfaceLines(projection.Lines, 4<<20); err != nil {
			return nil, nil, err
		}
		if baseline := projection.Baseline; baseline != nil {
			if len(baseline.BufferID) > 256 || len(baseline.Windows) > 64 ||
				baseline.BufferID == "" && (baseline.Revision != 0 || len(baseline.Windows) != 0) ||
				baseline.BufferID != "" && baseline.Revision == 0 {
				return nil, nil, errors.New("invalid native projection baseline")
			}
			for id, revision := range baseline.Windows {
				if id == "" || len(id) > 256 || revision == 0 {
					return nil, nil, errors.New("invalid native projection window baseline")
				}
			}
			copy := *baseline
			copy.Windows = maps.Clone(baseline.Windows)
			projections[index].Baseline = &copy
		}
		seen[projection.Slot] = true
		projections[index].Lines = slices.Clone(projection.Lines)
	}

	data, copiedConfig, err := encodeRequest(snapshot, c)
	if err != nil {
		return nil, nil, err
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil || state == nil {
		return nil, nil, errors.New("prepared command snapshot must be an object")
	}
	if call.Input != nil {
		var detached any
		if err := json.Unmarshal(data, &detached); err != nil || !call.matchesInput(detached) {
			return nil, nil, errors.New("command replay input changed")
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !call.matchesCommand(r.manifest) {
		return nil, nil, errors.New("command definition is stale or unavailable")
	}
	if len(r.queue) >= cap(r.queue) {
		return nil, nil, ErrQueueFull
	}

	store := r.surfaces
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed || store.owners[call.Binding.Owner] != call.Binding.Lease {
		return nil, nil, errors.New("command definition is stale or unavailable")
	}
	for _, projection := range projections {
		if !store.matchesNativeBaselineLocked(projection.Slot, projection.Baseline) {
			return nil, nil, errors.New("native projection changed before command admission")
		}
	}

	staged := store.snapshotLocked()
	deltas := make([]SurfaceDelta, 0, len(projections))
	for _, projection := range projections {
		delta, err := staged.HostUpsert(projection.Slot, projection.Lines, projection.Truncated)
		if err != nil {
			return nil, nil, err
		}
		deltas = append(deltas, delta)
	}
	state["surfaces"], err = json.Marshal(staged.Index())
	if err != nil {
		return nil, nil, err
	}
	data, err = json.Marshal(state)
	if err != nil || len(data) > 1<<20 {
		return nil, nil, errors.New("plugin snapshot exceeds value limits")
	}

	if err := r.ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !call.matchesCommand(r.manifest) || store.closed || store.owners[call.Binding.Owner] != call.Binding.Lease {
		return nil, nil, errors.New("command definition is stale or unavailable")
	}
	if invocationID != "" && !r.InvocationValid(invocationID) {
		return nil, nil, errors.New("invocation is no longer active")
	}
	reply := &completion{channel: make(chan Result, 1)}
	req := request{
		callback: call.Binding.Callback, data: data, config: copiedConfig, reply: reply,
		revision: r.revision, invocationID: invocationID, command: &call,
	}
	store.serial, store.buffers, store.windows = staged.serial, staged.buffers, staged.windows
	r.waiting[reply] = struct{}{}
	r.queue <- req
	return reply.channel, deltas, nil
}

// matchesNativeBaselineLocked checks a validated projection baseline while s.mu is held.
func (s *SurfaceStore) matchesNativeBaselineLocked(slot string, baseline *NativeProjectionBaseline) bool {
	if baseline == nil {
		return true
	}
	var current *surfaceBufferRecord
	for _, buffer := range s.buffers {
		if buffer.Projection == slot {
			current = buffer
			break
		}
	}
	if current == nil {
		return baseline.BufferID == ""
	}
	if current.ID != baseline.BufferID || current.Revision != baseline.Revision {
		return false
	}

	windows := 0
	for id, window := range s.windows {
		if window.BufferID != current.ID {
			continue
		}
		if baseline.Windows[id] != window.Revision {
			return false
		}
		windows++
	}
	return windows == len(baseline.Windows)
}
