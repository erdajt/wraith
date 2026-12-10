package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
)

// TestARequestSaysWhatItWaitsFor names the wait for a local model that has not answered yet, first for the
// model to load and then for it to read the prompt, and says no more of it once the reply has begun.
func TestARequestSaysWhatItWaitsFor(t *testing.T) {
	var held sync.Mutex
	loaded := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ps" {
			held.Lock()
			defer held.Unlock()
			if loaded {
				fmt.Fprint(w, `{"models":[{"name":"local:latest","model":"local:latest"}]}`)
			} else {
				loaded = true
				fmt.Fprint(w, `{"models":[]}`)
			}
			return
		}
		time.Sleep(1500 * time.Millisecond)
		fmt.Fprintln(w, `{"message":{"role":"assistant","content":"done"}}`)
		fmt.Fprintln(w, `{"done":true,"done_reason":"stop","message":{"role":"assistant"}}`)
	}))
	defer server.Close()

	settings := config.Default()
	settings.Host = server.URL
	client := New(settings)
	var seen []string
	result, err := client.Chat(t.Context(), ollama.Request{Model: "local"}, func(chunk ollama.Response) {
		switch {
		case chunk.Stage != "":
			seen = append(seen, chunk.Stage)
		case chunk.Message.Content != "":
			seen = append(seen, "reply")
		}
	})
	if err != nil || result.Message.Content != "done" {
		t.Fatalf("the reply did not arrive: %q %v", result.Message.Content, err)
	}
	if !slices.Equal(seen, []string{"loading the model", "reading the prompt", "reply"}) {
		t.Fatalf("the wait was not named, or was named after the reply began: %v", seen)
	}
}
