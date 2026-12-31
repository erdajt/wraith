package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/variables"
)

// pluginReloadMsg holds packages to install. overLoad installs them while a model loads, which may never end.
type pluginReloadMsg struct {
	Runtime      *plugin.Runtime
	Serial       uint64
	Owner, Draft string
	Digest       [32]byte
	Packages     map[string]map[string]any
	Theme        string
	Err          error
	said         string
	overLoad     bool
}

// LoadPlugin prepares and validates a candidate without replacing an active runtime.
// the manager is bound from its pin and set up by default; the other pinned packages are reported to it as shipped,
// and one that cannot be prepared is left out with a startup notice. a folder without an init.lua gets the one a first
// start begins with, which a reload leaves alone.
func LoadPlugin(ctx context.Context, directory string, c config.Config, locations ...config.Paths) (*plugin.Runtime, error) {
	if len(locations) > 1 {
		return nil, errors.New("plugin runtime accepts one location override")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	var said []string
	if err := distribution.WriteConfiguration(directory); err != nil {
		said = append(said, "the first init.lua could not be written: "+err.Error())
	}
	return loadPlugin(ctx, directory, c, &variables.Hidden{}, said, locations...)
}

// loadPlugin opens the packages with what earlier ones of this run have hidden, and with what is to be said first.
func loadPlugin(ctx context.Context, directory string, c config.Config, hidden *variables.Hidden, said []string, locations ...config.Paths) (*plugin.Runtime, error) {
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
	options := plugin.Options{Paths: paths, Hidden: hidden, Defaults: []string{"wraith.manager"}, Diagnostics: said}
	for _, entry := range manifest.Packages {
		selected, err := distribution.Prepare(ctx, entry.Name, filepath.Join(paths.Data, "bootstrap"), 2)
		if entry.Name == "shroud" {
			if err != nil {
				return nil, err
			}
			options.Packages = []plugin.PackageRoot{{Directory: selected.Path, Namespaces: []string{"shroud", "wraith.manager"}}}
			continue
		}
		if entry.Required {
			needed := plugin.Requirement{Name: entry.Name, Gates: entry.Gates, Standins: entry.Standins}
			if err != nil {
				needed.Problem, _, _ = strings.Cut(err.Error(), "\n")
			}
			options.Required = append(options.Required, needed)
		}
		if err != nil {
			options.Diagnostics = append(options.Diagnostics, "shipped package left out: "+err.Error())
			continue
		}
		shipped := plugin.OfficialPackage{Name: entry.Name, Source: entry.Source, Directory: selected.Path, Module: entry.Module, Required: entry.Required, Priority: entry.Priority}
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
	paths, hidden := a.Paths, a.hidden
	return a.replacePlugins(pluginReloadMsg{said: "init.lua reloaded · pending key sequences cleared"}, "loading init.lua", func(ctx context.Context, c config.Config) (*plugin.Runtime, error) {
		return loadPlugin(ctx, paths.Config, c, hidden, nil, paths)
	})
}

// askBare says what goes away with the packages before it takes them away, and where the conversation goes on when
// yaml does not know its provider.
func (a *App) askBare() tea.Cmd {
	if !a.actionAllowed("command.bare") || !a.replaceable("/bare", a.shown) {
		return nil
	}
	c, err := config.LoadDirectory(a.Paths.Config)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	m := &menu{Kind: "bare", Title: "go on without packages?", Items: []item{
		{"cancel", "cancel", "keep everything as it is"},
		{"continue", "continue", "what packages and init.lua add is gone until /reload or the next start"},
	}, About: "without packages private values are neither hidden nor filled in: what this conversation holds is sent as it is, and open shells end"}
	switch p, known := c.Providers[a.Config.Provider]; {
	case !known:
		m.About += " · config.yaml does not know " + a.Config.Provider + ": this conversation goes on with " + c.Provider + " · " + c.Model
	case p.Kind == "plugin":
		m.About += " · " + a.Config.Provider + " is a provider of init.lua: it is unavailable until /reload"
	}
	a.popup = m
	return nil
}

// dropPackages replaces the running configuration with yaml alone. it prepares no package, which may be what failed,
// and does not wait for a model that is loading. the conversation keeps its model where yaml knows the provider.
func (a *App) dropPackages() tea.Cmd {
	paths, hidden, chosen, model := a.Paths, a.hidden, a.Config.Provider, a.Session.Model
	return a.replacePlugins(pluginReloadMsg{said: "running without packages · /reload brings them back", overLoad: true}, "leaving the packages out", func(ctx context.Context, c config.Config) (*plugin.Runtime, error) {
		if _, known := c.Providers[chosen]; known {
			c.Provider, c.Model = chosen, model
		}
		return plugin.OpenWithOptions(ctx, paths.Config, c, PluginActions(), plugin.Options{Paths: paths, Hidden: hidden, Bare: true})
	})
}

// replaceable reports whether nothing works that needs the packages there are, and otherwise says who does and how to
// end it before the command is given again. waited is a conversation the command waits for by itself.
func (a *App) replaceable(command string, waited *conversation) bool {
	var working []string
	for _, c := range a.conversations() {
		if c != waited && c.works() {
			working = append(working, a.named(c))
		}
	}
	if len(working) == 0 {
		return true
	}
	who := strings.Join(working[:min(len(working), 3)], ", ")
	if more := len(working) - 3; more > 0 {
		who += fmt.Sprintf(" and %d more", more)
	}
	verb := " is working"
	if len(working) > 1 {
		verb = " are working"
	}
	a.notice = "the packages stay while " + who + verb + " · /cancel ends that, then " + command
	return false
}

// replacePlugins opens a runtime on yaml read again and hands it to finishPluginReload in m. doing is what the status
// line says meanwhile.
func (a *App) replacePlugins(m pluginReloadMsg, doing string, open func(context.Context, config.Config) (*plugin.Runtime, error)) tea.Cmd {
	command := "/reload"
	if m.overLoad {
		command = "/bare"
	}
	if !a.replaceable(command, nil) {
		return nil
	}
	if a.loading && !m.overLoad || a.editing || !a.actionAllowed("command.reload") {
		a.notice = "finish the current operation before replacing the packages"
		return nil
	}
	if a.pluginLoadCancel != nil {
		a.pluginLoadCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.pluginLoadCancel = cancel
	a.pluginSerial++
	m.Serial, m.Owner, m.Draft, m.Digest = a.pluginSerial, a.keyOwner(), a.Prompt.String(), configDigest(a.Config)
	m.Packages, m.Theme = a.Config.Packages, a.Config.Theme
	directory := a.Paths.Config
	a.notice = doing
	return func() tea.Msg {
		c, err := config.LoadDirectory(directory)
		if err == nil {
			m.Runtime, err = open(ctx, c)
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
	manifest.Config = a.keepSettings(manifest, m.Packages, m.Theme)
	if a.plugins != nil && a.pluginManifest.Unready == "" && manifest.Unready != "" && !manifest.Installing {
		a.keepsConfiguration(errors.New(manifest.Unready))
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
		a.keepsConfiguration(err)
		return nil
	}
	oldActions := a.actions
	a.actions = a.pluginActions(manifest)
	loading := a.loading && m.overLoad
	a.loading = a.loading && !loading
	cmd, err := a.applyPluginConfig(manifest.Config, m.Runtime)
	if err != nil {
		a.actions, a.loading = oldActions, a.loading || loading
		a.keepsConfiguration(err)
		return nil
	}
	old := a.plugins
	a.plugins, a.pluginManifest, a.themeRead = m.Runtime, manifest, themeRead{}
	a.withhold(manifest.Unready)
	installed = true
	if old != nil {
		old.Close()
	}
	a.installPluginSurfaces(surfaces)
	a.notice = m.said
	if len(manifest.Diagnostics) > 0 {
		a.notice += " · lua: " + strings.ReplaceAll(clean(strings.Join(manifest.Diagnostics, " · ")), "\n", " ")
	}
	a.refusesToSend()
	if loading && !a.loading {
		cmd = tea.Batch(cmd, a.probe())
	}
	return tea.Batch(cmd, a.announceReady(), a.watchPluginNotices(a.plugins), a.startPluginResources(), a.watchPluginInvocations(a.plugins))
}
