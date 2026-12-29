package ui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
)

type pluginReloadMsg struct {
	Runtime      *plugin.Runtime
	Serial       uint64
	Owner, Draft string
	Digest       [32]byte
	Err          error
}

// LoadPlugin prepares and validates a candidate without replacing an active runtime.
// the manager is bound from its pin and set up by default; the other pinned packages are reported to it as shipped,
// and one that cannot be prepared is left out with a startup notice.
func LoadPlugin(ctx context.Context, directory string, c config.Config, locations ...config.Paths) (*plugin.Runtime, error) {
	if len(locations) > 1 {
		return nil, errors.New("plugin runtime accepts one location override")
	}
	paths, err := config.Locations()
	if err != nil {
		return nil, err
	}
	if len(locations) == 1 {
		if locations[0].Data != "" {
			paths.Data = locations[0].Data
		}
		if locations[0].Cache != "" {
			paths.Cache = locations[0].Cache
		}
	}
	manifest, err := distribution.Defaults(2)
	if err != nil {
		return nil, err
	}
	options := plugin.Options{Paths: paths, Defaults: []string{"wraith.manager"}, Manager: "wraith.manager.runtime"}
	for _, entry := range manifest.Packages {
		selected, err := distribution.Prepare(ctx, entry.Name, filepath.Join(paths.Data, "bootstrap"), 2)
		if entry.Name == "shroud" {
			if err != nil {
				return nil, err
			}
			options.Packages = []plugin.PackageRoot{{Directory: selected.Path, Namespaces: []string{"shroud", "wraith.manager"}}}
			continue
		}
		if err != nil {
			options.Diagnostics = append(options.Diagnostics, "shipped package left out: "+err.Error())
			continue
		}
		shipped := plugin.OfficialPackage{Name: entry.Name, Source: entry.Source, Directory: selected.Path, Module: entry.Module}
		options.Official = append(options.Official, shipped)
	}
	if len(options.Packages) == 0 {
		return nil, errors.New("this build pins no package manager")
	}
	r, err := plugin.OpenWithOptions(ctx, directory, c, PluginActions(), options)
	if err != nil {
		return nil, err
	}
	if err := ValidatePlugin(r.Manifest()); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// reloadPlugins loads yaml and lua on a worker while the active workspace remains usable.
func (a *App) reloadPlugins() tea.Cmd {
	if a.working() || a.loading || a.editing || !a.actionAllowed("command.reload") {
		a.notice = "finish the current operation before reloading init.lua"
		return nil
	}
	if a.pluginLoadCancel != nil {
		a.pluginLoadCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.pluginLoadCancel = cancel
	a.pluginSerial++
	m := pluginReloadMsg{Serial: a.pluginSerial, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config)}
	paths := a.Paths
	a.notice = "loading init.lua"
	return func() tea.Msg {
		c, err := config.LoadDirectory(paths.Config)
		if err == nil {
			m.Runtime, err = LoadPlugin(ctx, paths.Config, c, paths)
		}
		m.Err = err
		select {
		case <-a.done:
			if m.Runtime != nil {
				m.Runtime.Close()
			}
			cancel()
			return nil
		default:
			return m
		}
	}
}

// finishPluginReload atomically installs validated configuration and rejects stale candidates, and one without its
// packages where the running one has them.
func (a *App) finishPluginReload(m pluginReloadMsg) tea.Cmd {
	installed := false
	defer func() {
		if !installed && m.Runtime != nil {
			m.Runtime.Close()
		}
	}()
	if m.Serial != a.pluginSerial {
		return nil
	}
	cancel := a.pluginLoadCancel
	a.pluginLoadCancel = nil
	defer func() {
		if !installed && cancel != nil {
			cancel()
		}
	}()
	if m.Err != nil {
		a.PluginError(m.Err)
		return nil
	}
	if m.Owner != a.keyOwner() || m.Draft != a.Prompt.String() || m.Digest != configDigest(a.Config) {
		a.notice = "lua reload discarded after workspace changed"
		return nil
	}
	manifest := m.Runtime.Manifest()
	if a.plugins != nil && a.pluginManifest.Unready == "" && manifest.Unready != "" {
		a.PluginError(errors.New(manifest.Unready))
		return nil
	}
	nativeWindows := 0
	for _, view := range a.windows {
		if view.surface == nil {
			nativeWindows++
		}
	}
	surfaces, err := preparePluginSurfaces(m.Runtime, max(1, nativeWindows))
	if err != nil {
		a.PluginError(err)
		return nil
	}
	oldActions := a.actions
	a.actions = a.pluginActions(manifest)
	cmd, err := a.applyPluginConfig(manifest.Config, m.Runtime)
	if err != nil {
		a.actions = oldActions
		a.PluginError(err)
		return nil
	}
	old := a.plugins
	a.plugins, a.pluginManifest = m.Runtime, manifest
	installed = true
	if old != nil {
		old.Close()
	}
	a.installPluginSurfaces(surfaces)
	a.notice = "init.lua reloaded · pending key sequences cleared"
	if len(manifest.Diagnostics) > 0 {
		a.notice += " · lua: " + strings.ReplaceAll(clean(strings.Join(manifest.Diagnostics, " · ")), "\n", " ")
	}
	return tea.Batch(cmd, a.announceReady(), a.watchPluginNotices(a.plugins), a.startPluginResources(), a.watchPluginInvocations(a.plugins))
}
