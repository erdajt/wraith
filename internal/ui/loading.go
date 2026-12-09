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
	if err := a.refreshVariables(); err != nil {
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
		options := ollama.Options{Context: cfg.ContextFor(model, result.Info.ContextWindow), Threads: cfg.Threads, Predict: cfg.Predict, Temperature: cfg.Temperature}
		if cfg.Providers[cfg.Provider].Kind != "ollama" || cfg.ContextSet(model) {
			result.Err = client.Load(ctx, model, cfg.KeepAlive, options)
			return result
		}
		result.Info.ContextWindow, result.Err = fitContext(ctx, client, cfg, model, result.Info, options, fitted)
		return result
	}
}

// fitContext loads a local model with the largest context its graphics card holds, starting from the size
// found for it before, and keeps the size it settles on in a file for the next start.
func fitContext(ctx context.Context, client *provider.Client, cfg config.Config, model string, info ollama.Info, options ollama.Options, path string) (int, error) {
	key := cfg.Provider + " " + cfg.Host + " " + model
	remembered := map[string]int{}
	if data, err := fsutil.ReadLimit(path, 1<<20); err == nil {
		_ = json.Unmarshal(data, &remembered)
	}
	capacity, err := client.Fit(ctx, model, cfg.KeepAlive, info, options, remembered[key])
	if err != nil || capacity == remembered[key] {
		return capacity, err
	}
	remembered[key] = capacity
	if data, err := json.Marshal(remembered); err == nil {
		_ = fsutil.Bytes(path, data)
	}
	return capacity, nil
}
