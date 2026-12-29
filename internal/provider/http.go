package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
)

type API struct {
	Config config.Provider
	HTTP   *http.Client
	Name   string
	// Data is where a sign-in is kept; empty means the user's own data directory.
	Data string
}

// refusal is an answer that is no success. what the server said stays out of the message, as it may repeat the request.
type refusal struct {
	status int
	said   string
}

// Error names the status and where to look.
func (r *refusal) Error() string {
	return fmt.Sprintf("provider returned http %d; check credentials, model and request settings", r.status)
}

// ofTools reports whether the server turned a request down because it offered tools, or because with tools it wants
// the thinking of earlier answers back, which wraith does not send.
func (r *refusal) ofTools() bool {
	switch r.status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return false
	}
	says := func(words ...string) bool {
		return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(r.said, word) })
	}
	return says("reasoning_content", "thought_signature") ||
		says("tool", "function call", "functions are") && says("support", "requires", "not permitted", "not enabled", "not available", "unrecognized", "unknown", "unexpected")
}

// request sends an authenticated json request without following redirects.
func (a *API) request(ctx context.Context, method, path string, payload any) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}

	r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.Config.BaseURL, "/")+path, body)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	key := a.Config.APIKey
	if a.Config.KeyEnv != "" {
		if value := os.Getenv(a.Config.KeyEnv); value != "" {
			key = value
		}
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}

	for name, value := range a.Config.Headers {
		r.Header.Set(name, value)
	}

	client := *a.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		said, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		return nil, &refusal{response.StatusCode, strings.ToLower(string(said))}
	}
	return response, nil
}

// Models returns configured model names or retrieves the provider's catalog.
func (a *API) Models(ctx context.Context) ([]ollama.Model, error) {
	if len(a.Config.Models) > 0 {
		var models []ollama.Model
		for _, name := range a.Config.Models {
			models = append(models, ollama.Model{Name: name})
		}
		return models, nil
	}

	if a.Config.Kind == "anthropic" {
		return a.anthropicModels(ctx)
	}
	if a.Config.Kind == "chatgpt" {
		return a.responsesModels(ctx)
	}
	response, err := a.request(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	var result struct {
		Data []listedModel `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&result); err != nil {
		return nil, err
	}

	var models []ollama.Model
	for _, entry := range result.Data {
		if entry.ID != "" {
			models = append(models, entry.model(a.Config))
		}
	}
	if len(models) == 0 {
		return nil, errors.New("provider returned no models; configure providers.<name>.models or select a model id directly")
	}
	return models, nil
}

// listedModel is one entry of a provider's model list, with the fields the services in use name a capacity by.
type listedModel struct {
	ID      string `json:"id"`
	Name    string `json:"display_name"`
	Window  int    `json:"context_window"`
	Length  int    `json:"context_length"`
	Longest int    `json:"max_model_len"`
	Limit   int    `json:"inputTokenLimit"`
}

// model keeps the capacity the list reports and the thinking levels the profile names.
func (m listedModel) model(profile config.Provider) ollama.Model {
	entry := ollama.Model{Name: m.ID, Label: m.Name}
	for _, capacity := range []int{m.Window, m.Length, m.Longest, m.Limit} {
		if entry.Context == 0 && capacity > 0 {
			entry.Context = capacity
		}
	}
	entry.Thinking.Values = thinkingLevels(profile.Thinking)
	return entry
}
