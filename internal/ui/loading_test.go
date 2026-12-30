package ui

import (
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
)

func TestStartupLoadsChosenModelBeforeAnyChat(t *testing.T) {
	a := fixture(t)
	var paths []string
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)

		switch r.URL.Path {
		case "/api/tags":
			return response(`{"models":[]}`), nil
		case "/api/show":
			return response(`{"capabilities":["thinking"]}`), nil
		case "/api/generate":
			return response(`{"done":true}`), nil
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
			return nil, nil
		}
	})
	cmd := a.probe()
	a.Prompt.Set("keep this draft")

	if a.submit() != nil || len(a.Session.Messages) != 0 {
		t.Fatal("submitted while loading")
	}

	a.Update(cmd())

	if a.loading || !a.connected || a.Prompt.String() != "keep this draft" {
		t.Fatal("load state or draft wrong")
	}

	if !reflect.DeepEqual(paths, []string{"/api/tags", "/api/show", "/api/generate"}) {
		t.Fatal(paths)
	}
}

func TestStaleLoadCannotReplaceNewModelState(t *testing.T) {
	a := fixture(t)
	a.probe()
	serial := a.loadSerial
	a.Session.Model = "second"
	a.probe()
	a.Session.Model = "test-model"
	a.probe()
	a.Update(infoMsg{Serial: serial, Model: "test-model"})

	if !a.loading || a.connected {
		t.Fatal("stale load accepted after switching back")
	}
}

// TestAMissingModelNamesTheWayOut in the words of the server, also to a user without tips.
func TestAMissingModelNamesTheWayOut(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/tags" {
			return response(`{"models":[]}`), nil
		}
		missing := response(`{"error":"model 'test-model' not found"}`)
		missing.StatusCode = http.StatusNotFound
		return missing, nil
	})
	a.Update(a.probe()())
	a.width, a.height, a.Config.Tips = 100, 24, false
	if want := "ollama 404: model 'test-model' not found · choose another with /model"; !strings.Contains(ansi.Strip(a.View()), want) {
		t.Fatalf("a missing model is told as %q", a.notice)
	}

	a.Update(infoMsg{Model: a.Session.Model, Serial: a.loadSerial, Err: &exec.Error{Name: "claude", Err: exec.ErrNotFound}})
	if !strings.HasSuffix(a.notice, "choose another with /provider") {
		t.Fatalf("a missing program is told as %q", a.notice)
	}
}

func TestPreloadUsesModelCapacity(t *testing.T) {
	for _, override := range []int{0, 1000000} {
		a := fixture(t)
		a.Config = a.Config.WithModelContext(a.Session.Model, override)
		var loaded int
		a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/tags":
				return response(`{"models":[]}`), nil
			case "/api/show":
				return response(`{"model_info":{"test.context_length":4096}}`), nil
			case "/api/generate":
				var req struct {
					Options ollama.Options `json:"options"`
				}

				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}
				loaded = req.Options.Context
				return response(`{"done":true}`), nil
			default:
				t.Fatalf("unexpected request %s", r.URL.Path)
				return nil, nil
			}
		})
		a.Update(a.probe()())
		want := 4096
		if override > 0 {
			want = override
		}

		if loaded != want || a.contextLimit() != want {
			t.Fatalf("loaded %d, displayed %d, want %d", loaded, a.contextLimit(), want)
		}
	}
}

// TestALocalModelIsLoadedWithItsOwnContext gives a model with no context named the most it takes, steps down
// only while the server refuses to load it, and starts from the size that loaded the next time.
func TestALocalModelIsLoadedWithItsOwnContext(t *testing.T) {
	a := fixture(t)
	var loads []int
	room := 1 << 30
	served := transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/tags":
			return response(`{"models":[]}`), nil
		case "/api/show":
			return response(`{"model_info":{"test.context_length":262144}}`), nil
		}
		var req struct {
			Options ollama.Options `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		loads = append(loads, req.Options.Context)
		if req.Options.Context > room {
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader(`{"error":"model requires more system memory than is available"}`))}, nil
		}
		return response(`{"done":true}`), nil
	})
	a.Client.HTTP.Transport = served
	a.Update(a.probe()())
	if a.contextLimit() != 262144 || !slices.Equal(loads, []int{262144}) {
		t.Fatalf("the model was not loaded with its own context: %d after loads %v: %q", a.contextLimit(), loads, a.notice)
	}

	a = fixture(t)
	a.Client.HTTP.Transport, loads, room = served, nil, 40000
	a.Update(a.probe()())
	if a.contextLimit() != 32768 || a.Info.ContextLimit != 262144 || !slices.Equal(loads, []int{262144, 131072, 65536, 32768}) {
		t.Fatalf("context %d of %d after loads %v: %q", a.contextLimit(), a.Info.ContextLimit, loads, a.notice)
	}
	a.runCommand("context")
	if !strings.Contains(a.notice, "the model takes up to 262144") {
		t.Fatalf("the model's own limit is not said: %q", a.notice)
	}

	loads = nil
	a.Update(a.probe()())
	if a.contextLimit() != 32768 || !slices.Equal(loads, []int{32768}) {
		t.Fatalf("the size that loaded was not tried first: %v", loads)
	}
}

// TestAContextReportedWithAReplyIsTheModelsFromThenOn takes the window a cli names for its model and has it at the next
// start.
func TestAContextReportedWithAReplyIsTheModelsFromThenOn(t *testing.T) {
	a := fixture(t)
	a.Config.Provider = "claude"
	a.Client = a.providerClient(a.Config)
	if a.contextLimit() != 200000 {
		t.Fatalf("a model that has said nothing is given %d", a.contextLimit())
	}
	a.learnWindow(1000000)
	if a.contextLimit() != 1000000 {
		t.Fatalf("the reported context is not used: %d", a.contextLimit())
	}
	a.Info = ollama.Info{}
	if remembered := rememberedContexts(filepath.Join(a.Paths.Cache, "contexts.json"))[contextKey(a.Config, a.Session.Model)]; remembered != 1000000 {
		t.Fatalf("the reported context is not kept for the next start: %d", remembered)
	}
}
