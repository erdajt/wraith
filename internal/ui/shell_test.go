package ui

import (
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/terminal"
)

// shellFixture gives a test a terminal buffer in a floating window that has the keys, as an extension opens one.
func shellFixture(a *App, name string, screen *terminal.Screen) (string, *pane) {
	id, handle := "buffer:test:"+name, "window:test:"+name
	if a.surfaceBuffers == nil {
		a.surfaceBuffers, a.surfaceWindows, a.surfaceRegions = map[string]plugin.SurfaceBuffer{}, map[string]uint64{}, map[string]plugin.SurfaceRegion{}
	}
	if a.shells == nil {
		a.shells = map[string]*pane{}
	}
	a.surfaceBuffers[id] = plugin.SurfaceBuffer{ID: id, Name: name, Owner: "test", Lines: []string{""}, Terminal: &plugin.SurfaceTerminal{}}
	p := &pane{Name: name, Owner: "test", Screen: screen}
	a.shells[id] = p
	a.nextWindowID++
	window := plugin.SurfaceWindow{ID: handle, BufferID: id, Kind: "float", Position: "center", WidthRatio: 0.7, HeightRatio: 0.6, Mode: "normal"}
	a.windows[a.nextWindowID] = &conversationView{surface: &surfaceView{window: window, reader: newReader("")}, chatCursor: -1}
	a.surfaceWindows[handle] = a.nextWindowID
	a.focusWindow(a.nextWindowID)
	return id, p
}

// storeShell opens a terminal buffer and a focused window on it in the runtime's own store, and runs its shell.
func storeShell(t *testing.T, a *App, name string) (string, *pane) {
	t.Helper()
	a.Config.Shell = []string{"/bin/sh"}
	store := a.plugins.Surfaces()
	id, err := store.Reserve("core", "buffer")
	if err != nil {
		t.Fatal(err)
	}
	window, err := store.Reserve("core", "window")
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []plugin.SurfaceMutation{
		{Operation: "buffer.create", ID: id, Buffer: &plugin.SurfaceBuffer{Name: name, Terminal: &plugin.SurfaceTerminal{}}},
		{Operation: "window.create", ID: window, Window: &plugin.SurfaceWindow{BufferID: id, Kind: "float", Position: "center", WidthRatio: 0.7, HeightRatio: 0.6, Focus: true}},
	} {
		delta, err := store.HostApply(mutation)
		if err != nil {
			t.Fatal(err)
		}
		a.applySurfaceDelta(delta, true)
	}
	a.settleShells()
	p := a.shells[id]
	if p == nil || p.PTY == nil {
		t.Fatalf("the shell did not start: %q", a.notice)
	}
	t.Cleanup(p.PTY.Close)
	return id, p
}

// dropShells closes every window a shellFixture opened and forgets its shells.
func dropShells(a *App) {
	for handle := range a.surfaceWindows {
		a.removeSurfaceWindow(handle)
	}
	a.shells, a.surfaceBuffers = nil, nil
}

// liveShell is a shellFixture whose shell runs.
func liveShell(t *testing.T, a *App, name string) (string, *pane) {
	t.Helper()
	id, p := shellFixture(a, name, terminal.NewScreen(80, 24, 100))
	a.launch(id, p)
	if p.PTY == nil {
		t.Fatalf("the shell did not start: %s", p.Err)
	}
	t.Cleanup(p.PTY.Close)
	return id, p
}
