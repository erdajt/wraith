package ollama

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// FitFloor is the least context Fit settles on, and the one for a model that does not say what it takes.
const FitFloor = 8192

// Loaded reports whether the server holds the model in memory, which says what a request that has no answer
// yet is waiting for: the model to load, or the model to read the prompt.
func (c *Client) Loaded(ctx context.Context, model string) bool {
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
		} `json:"models"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) != nil {
		return false
	}
	for _, held := range data.Models {
		for _, name := range []string{held.Name, held.Model} {
			if name == model || name == model+":latest" {
				return true
			}
		}
	}
	return false
}

// Fit loads a model with its own context and returns the context it runs with. a model whose file names a
// context gets that one; any other gets the most the model takes, and half of that again and again, down to
// FitFloor, when the server will not load so much. a smaller size found that way before is tried first.
func (c *Client) Fit(ctx context.Context, model, keepAlive string, info Info, options Options, remembered int) (int, error) {
	load := func(capacity int) error {
		options.Context = capacity
		return c.Load(ctx, model, keepAlive, options)
	}
	if info.Configured > 0 {
		return info.Configured, load(info.Configured)
	}
	limit := info.ContextLimit
	if limit <= 0 {
		return FitFloor, load(FitFloor)
	}
	floor, size := min(FitFloor, limit), limit
	if remembered >= floor && remembered < limit {
		size = remembered
	}
	for {
		err := load(size)
		if err == nil {
			return size, nil
		}
		if size <= floor || ctx.Err() != nil {
			return 0, err
		}
		size = max(floor, size/2)
	}
}
