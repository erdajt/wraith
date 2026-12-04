package plugin

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/erdajt/wraith/internal/config"
)

// NativeProjection supplies the desired text of one native workspace buffer.
type NativeProjection struct {
	Slot      string
	Lines     []string
	Truncated bool
}

// SubmitCommandPrepared commits native projections only when the command can enter the queue.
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
	// all producers hold r.mu; the consumer can only free capacity before this send.
	if len(r.queue) >= cap(r.queue) {
		return nil, nil, ErrQueueFull
	}

	store := r.surfaces
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed || store.owners[call.Binding.Owner] != call.Binding.Lease {
		return nil, nil, errors.New("command definition is stale or unavailable")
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
