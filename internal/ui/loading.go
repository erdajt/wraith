package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/provider"
)

// probe cancels the previous probe and prepares server startup, model discovery and loading.
func (a *App) probe() tea.Cmd {
	if a.demo {
		return nil
	}
	if err := a.openVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	if a.loadCancel != nil {
		a.loadCancel()
	}

	timeout, _ := time.ParseDuration(a.Config.Timeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	a.loadCancel = cancel
	a.loadSerial++
	a.catalogSerial++
	a.loading, a.connected = true, false
	serial, model, client, cfg := a.loadSerial, a.Session.Model, a.Client, a.Config
	logPath, fitted := filepath.Join(a.Paths.Cache, "ollama.log"), filepath.Join(a.Paths.Cache, "contexts.json")
	return func() tea.Msg {
		defer cancel()

		result := infoMsg{Serial: serial, Model: model}
		if err := client.EnsureServer(ctx, cfg.AutoStart, logPath); err != nil {
			result.Err = fmt.Errorf("%s startup: %w · log: %s", client.Name, err, logPath)
			return result
		}

		result.Info, result.Err = client.Show(ctx, model)
		if result.Err != nil {
			return result
		}
		if result.Info.ContextWindow == 0 {
			result.Info.ContextWindow = rememberedContexts(fitted)[contextKey(cfg, model)]
		}
		options := ollama.Options{Context: cfg.ContextFor(model, result.Info.ContextWindow), Threads: cfg.Threads, Predict: cfg.ReplyLimit, Temperature: cfg.Temperature}
		if cfg.Providers[cfg.Provider].Kind != "ollama" || cfg.ContextSet(model) {
			result.Err = client.Load(ctx, model, cfg.KeepAlive, options)
			return result
		}
		result.Info.ContextWindow, result.Err = fitContext(ctx, client, cfg, model, result.Info, options, fitted)
		return result
	}
}

// fitContext loads a local model with its own context, or with the smaller one found for it before when the
// server would not load that much, and keeps the size it settles on in a file for the next start.
// the key is not the one sizes were kept under while a model had to sit whole on the graphics card.
func fitContext(ctx context.Context, client *provider.Client, cfg config.Config, model string, info ollama.Info, options ollama.Options, path string) (int, error) {
	key := contextKey(cfg, model) + " loads"
	capacity, err := client.Fit(ctx, model, cfg.KeepAlive, info, options, rememberedContexts(path)[key])
	if err == nil {
		rememberContext(path, key, capacity)
	}
	return capacity, err
}

// contextKey names a model of a provider in the file of remembered contexts.
func contextKey(cfg config.Config, model string) string {
	return cfg.Provider + " " + cfg.Host + " " + model
}

// rememberedContexts reads the contexts found for models before: fitted for a local one, reported with a reply for
// others.
func rememberedContexts(path string) map[string]int {
	remembered := map[string]int{}
	if data, err := fsutil.ReadLimit(path, 1<<20); err == nil {
		_ = json.Unmarshal(data, &remembered)
	}
	return remembered
}

// rememberContext keeps a model's context for the next start, when it is not the one already kept.
func rememberContext(path, key string, capacity int) {
	remembered := rememberedContexts(path)
	if capacity <= 0 || remembered[key] == capacity {
		return
	}
	remembered[key] = capacity
	if data, err := json.Marshal(remembered); err == nil {
		_ = fsutil.Bytes(path, data)
	}
}

// learnWindow takes the context a provider reported with a reply as the model's own, for a model no context is named
// for.
func (a *App) learnWindow(window int) {
	if window <= 0 || window == a.Info.ContextWindow || a.Config.Providers[a.Config.Provider].Kind == "ollama" {
		return
	}
	a.Info.ContextWindow = window
	rememberContext(filepath.Join(a.Paths.Cache, "contexts.json"), contextKey(a.Config, a.Session.Model), window)
}
