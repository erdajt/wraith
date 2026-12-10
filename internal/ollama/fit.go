package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// FitFloor is the context a model is first loaded with, and the least Fit settles on.
const FitFloor = 8192

// whole reports whether the loaded model sits entirely on the graphics card.
func (c *Client) whole(ctx context.Context, model string) bool {
	size, card, loaded := c.running(ctx, model)
	return loaded && size > 0 && card >= size
}

// Loaded reports whether the server holds the model in memory, which says what a request that has no answer
// yet is waiting for: the model to load, or the model to read the prompt.
func (c *Client) Loaded(ctx context.Context, model string) bool {
	_, _, loaded := c.running(ctx, model)
	return loaded
}

// running reads how large a loaded model is and how much of it is on the graphics card.
func (c *Client) running(ctx context.Context, model string) (size, card int64, loaded bool) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/ps", nil)
	if err != nil {
		return 0, 0, false
	}
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return 0, 0, false
	}
	defer resp.Body.Close()

	var data struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
			Size  int64  `json:"size"`
			Card  int64  `json:"size_vram"`
		} `json:"models"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) != nil {
		return 0, 0, false
	}
	for _, held := range data.Models {
		for _, name := range []string{held.Name, held.Model} {
			if name == model || name == model+":latest" {
				return held.Size, held.Card, true
			}
		}
	}
	return 0, 0, false
}

// Fit loads a model with the largest context it can be given and returns that context. a model whose file names
// a context gets it; any other doubles from FitFloor towards its own limit while it still sits entirely on the
// graphics card, or stays at the floor. a context remembered from an earlier fit is tried first and kept when it fits.
func (c *Client) Fit(ctx context.Context, model, keepAlive string, info Info, options Options, remembered int) (int, error) {
	load := func(capacity int) error {
		options.Context = capacity
		return c.Load(ctx, model, keepAlive, options)
	}
	if info.Configured > 0 {
		return info.Configured, load(info.Configured)
	}
	limit := info.ContextLimit
	floor := FitFloor
	if limit > 0 && limit < floor {
		floor = limit
	}
	if remembered >= floor && remembered <= limit && load(remembered) == nil && c.whole(ctx, model) {
		return remembered, nil
	}
	if err := load(floor); err != nil {
		return 0, err
	}
	best := floor
	if best >= limit || !c.whole(ctx, model) {
		return best, nil
	}
	for best < limit {
		next := min(best*2, limit)
		if load(next) != nil || !c.whole(ctx, model) {
			if err := load(best); err != nil {
				return 0, fmt.Errorf("a context of %d did not fit and %d no longer loads: %w", next, best, err)
			}
			break
		}
		best = next
	}
	return best, nil
}
