package ui

import (
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// TestAClosedWindowGivesTheKeysBack opens windows over a split conversation, from the prompt, from a reply and from
// each other, and looks where the keys go when they close.
func TestAClosedWindowGivesTheKeysBack(t *testing.T) {
	open := func(a *App, kind string) string {
		t.Helper()
		store := a.plugins.Surfaces()
		buffer, err := store.Reserve("core", "buffer")
		if err != nil {
			t.Fatal(err)
		}
		window, err := store.Reserve("core", "window")
		if err != nil {
			t.Fatal(err)
		}
		for _, mutation := range []plugin.SurfaceMutation{
			{Operation: "buffer.create", ID: buffer, Buffer: &plugin.SurfaceBuffer{Name: "page", Lines: []string{"one"}}},
			{Operation: "window.create", ID: window, Window: &plugin.SurfaceWindow{BufferID: buffer, Kind: kind, Position: map[string]string{"float": "center", "split": "right"}[kind], Width: 20, Height: 5, Focus: true}},
		} {
			delta, err := store.HostApply(mutation)
			if err != nil {
				t.Fatal(err)
			}
			a.applySurfaceDelta(delta, true)
		}
		if view := a.focusedSurfaceView(); view == nil || view.window.ID != window {
			t.Fatal("the window did not take the keys")
		}
		return window
	}

	for _, focus := range []string{"prompt", "chat"} {
		for _, kind := range []string{"float", "split"} {
			t.Run(focus+" "+kind, func(t *testing.T) {
				a := pluginFixture(t, "")
				a.windowAction("v")
				if len(a.windows) != 2 {
					t.Fatalf("no second window: %q", a.notice)
				}
				a.focus = focus
				at := a.windowID
				back := func(when string) {
					t.Helper()
					if a.windowID != at || a.focus != focus {
						t.Fatalf("%s: window %d and %q, not %d and %q", when, a.windowID, a.focus, at, focus)
					}
				}

				a.removeSurfaceWindow(open(a, kind))
				back("after one window")

				first := open(a, kind)
				below := a.windowID
				second := open(a, "float")
				a.removeSurfaceWindow(second)
				if a.windowID != below || a.focus != "chat" {
					t.Fatal("the window below did not get the keys back")
				}
				second = open(a, "float")
				a.removeSurfaceWindow(first)
				a.removeSurfaceWindow(second)
				back("after the lower one went first")
			})
		}
	}
}
