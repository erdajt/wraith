package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
)

// card answers loads and placement like a server whose graphics card holds the model up to a context of room.
func card(t *testing.T, room int, loads *[]int) *Client {
	c := New("http://localhost:11434")
	c.HTTP.Transport = loadTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/ps" {
			on := 100
			if len(*loads) > 0 && (*loads)[len(*loads)-1] > room {
				on = 60
			}
			return loadResponse(fmt.Sprintf(`{"models":[{"name":"chosen:latest","size":100,"size_vram":%d}]}`, on)), nil
		}
		var payload struct {
			Options Options `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		*loads = append(*loads, payload.Options.Context)
		return loadResponse(`{"done":true,"done_reason":"load"}`), nil
	})
	return c
}

// TestFitGrowsAContextToWhatTheCardHolds doubles from the floor, steps back from the size that spills, keeps a
// remembered size that still fits, and gives a model's own file its say.
func TestFitGrowsAContextToWhatTheCardHolds(t *testing.T) {
	for _, tt := range []struct {
		name       string
		room       int
		info       Info
		remembered int
		want       int
		loads      []int
	}{
		{"grown until it spills", 40000, Info{ContextLimit: 262144}, 0, 32768, []int{8192, 16384, 32768, 65536, 32768}},
		{"up to the model's own limit", 1 << 30, Info{ContextLimit: 20000}, 0, 20000, []int{8192, 16384, 20000}},
		{"not on the card at the floor", 100, Info{ContextLimit: 262144}, 0, 8192, []int{8192}},
		{"remembered and still fitting", 40000, Info{ContextLimit: 262144}, 32768, 32768, []int{32768}},
		{"remembered and too large now", 20000, Info{ContextLimit: 262144}, 32768, 16384, []int{32768, 8192, 16384, 32768, 16384}},
		{"named by the model's file", 100, Info{ContextLimit: 262144, Configured: 4096}, 0, 4096, []int{4096}},
		{"a limit below the floor", 1 << 30, Info{ContextLimit: 2048}, 0, 2048, []int{2048}},
	} {
		var loads []int
		got, err := card(t, tt.room, &loads).Fit(context.Background(), "chosen", "2m", tt.info, Options{}, tt.remembered)
		if err != nil || got != tt.want || !slices.Equal(loads, tt.loads) {
			t.Errorf("%s: context %d after loads %v: %v", tt.name, got, loads, err)
		}
	}
}
