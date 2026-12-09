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
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/ps", nil)
	if err != nil {
		return false
	}
	resp, err := c.HTTP.Do(r)
	if err != nil {
		return false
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
		return false
	}
	for _, loaded := range data.Models {
		for _, name := range []string{loaded.Name, loaded.Model} {
			if name == model || name == model+":latest" {
				return loaded.Size > 0 && loaded.Card >= loaded.Size
			}
		}
	}
	return false
}

// Fit loads a model with the largest context it can be given and returns that context. A model whose file names
// a context gets it. Any other grows from FitFloor towards its own limit by doubling, for as long as it still
// sits entirely on the graphics card; one that does not sit there at the floor stays at the floor. A context
// remembered from an earlier fit is tried first and kept when it still fits.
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
