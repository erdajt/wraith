package ollama

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// server answers loads like one that has memory for the model up to a context of room and refuses more.
func server(t *testing.T, room int, loads *[]int) *Client {
	c := New("http://localhost:11434")
	c.HTTP.Transport = loadTransport(func(r *http.Request) (*http.Response, error) {
		var payload struct {
			Options Options `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		*loads = append(*loads, payload.Options.Context)
		if payload.Options.Context > room {
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader(`{"error":"model requires more system memory than is available"}`))}, nil
		}
		return loadResponse(`{"done":true,"done_reason":"load"}`), nil
	})
	return c
}

// TestFitLoadsAModelWithItsOwnContext gives a model the most it takes, halves that while the server refuses it,
// starts from a smaller size found before, and gives a model's own file its say.
func TestFitLoadsAModelWithItsOwnContext(t *testing.T) {
	for _, tt := range []struct {
		name       string
		room       int
		info       Info
		remembered int
		want       int
		loads      []int
	}{
		{"the model's own", 1 << 30, Info{ContextLimit: 262144}, 0, 262144, []int{262144}},
		{"halved until it loads", 40000, Info{ContextLimit: 262144}, 0, 32768, []int{262144, 131072, 65536, 32768}},
		{"a smaller size found before", 40000, Info{ContextLimit: 262144}, 32768, 32768, []int{32768}},
		{"found before and too large now", 20000, Info{ContextLimit: 262144}, 32768, 16384, []int{32768, 16384}},
		{"named by the model's file", 1 << 30, Info{ContextLimit: 262144, Configured: 4096}, 0, 4096, []int{4096}},
		{"a limit below the floor", 1 << 30, Info{ContextLimit: 2048}, 0, 2048, []int{2048}},
		{"a model that names no limit", 1 << 30, Info{}, 0, 8192, []int{8192}},
	} {
		var loads []int
		got, err := server(t, tt.room, &loads).Fit(context.Background(), "chosen", "2m", tt.info, Options{}, tt.remembered)
		if err != nil || got != tt.want || !slices.Equal(loads, tt.loads) {
			t.Errorf("%s: context %d after loads %v: %v", tt.name, got, loads, err)
		}
	}
	var loads []int
	if _, err := server(t, 100, &loads).Fit(context.Background(), "chosen", "2m", Info{ContextLimit: 32768}, Options{}, 0); err == nil || !slices.Equal(loads, []int{32768, 16384, 8192}) {
		t.Errorf("a model the server never loads did not stop at the floor with its error: %v %v", loads, err)
	}
}
