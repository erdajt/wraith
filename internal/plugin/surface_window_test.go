package plugin

import "testing"

func TestSurfaceWindowsShareTextButKeepIndependentCursors(t *testing.T) {
	store := newSurfaceStore("fixture")
	buffer, err := store.Reserve("config", "buffer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.HostApply(SurfaceMutation{Operation: "buffer.create", ID: buffer, Buffer: &SurfaceBuffer{Lines: []string{"界 hello"}}}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, column := range []int{0, 2} {
		id, err := store.Reserve("config", "window")
		if err != nil {
			t.Fatal(err)
		}
		delta, err := store.HostApply(SurfaceMutation{Operation: "window.create", ID: id, Window: &SurfaceWindow{BufferID: buffer, Cursor: SurfacePosition{0, column}, Focus: true}})
		if err != nil || delta.Window.Revision != 1 || !delta.Window.Focus {
			t.Fatalf("create: %+v %v", delta, err)
		}
		stored, err := store.Window(id)
		if err != nil || stored.Focus || stored.Cursor.Column != column {
			t.Fatalf("stored view: %+v %v", stored, err)
		}
		ids = append(ids, id)
	}
	first, _ := store.Window(ids[0])
	first.Cursor.Column = 1
	changed, err := store.HostApply(SurfaceMutation{Operation: "window.configure", ID: first.ID, Expected: 1, Window: &first})
	if err != nil || changed.Window.Revision != 2 {
		t.Fatalf("cursor update: %+v %v", changed, err)
	}
	if _, err := store.HostApply(SurfaceMutation{Operation: "window.configure", ID: first.ID, Expected: 1, Window: &first}); err == nil {
		t.Fatal("stale layout update accepted")
	}
	second, _ := store.Window(ids[1])
	if second.Cursor.Column != 2 {
		t.Fatal("view cursors were shared")
	}
	if _, err := store.HostApply(SurfaceMutation{Operation: "window.delete", ID: first.ID, Expected: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Buffer(buffer); err != nil {
		t.Fatal("closing a view deleted shared text")
	}
	second.Kind = "float"
	if _, err := store.HostApply(SurfaceMutation{Operation: "window.configure", ID: second.ID, Expected: 1, Window: &second}); err == nil {
		t.Fatal("zero-size floating window accepted")
	}
	second.Width, second.Height = 40, 12
	if _, err := store.HostApply(SurfaceMutation{Operation: "window.configure", ID: second.ID, Expected: 1, Window: &second}); err != nil {
		t.Fatal(err)
	}
}

func TestSurfaceTextEditsClampIndependentWindowMetadata(t *testing.T) {
	store := newSurfaceStore("clamp")
	bufferID, _ := store.Reserve("config", "buffer")
	lease := store.OwnerLease("config")
	_, _ = store.Apply(SurfaceMutation{Operation: "buffer.create", ID: bufferID, Owner: "config", Lease: lease, Buffer: &SurfaceBuffer{Lines: []string{"line", "écho"}}})
	windowID, _ := store.Reserve("config", "window")
	_, err := store.Apply(SurfaceMutation{Operation: "window.create", ID: windowID, Owner: "config", Lease: lease, Window: &SurfaceWindow{BufferID: bufferID, Cursor: SurfacePosition{1, 4}}})
	if err != nil {
		t.Fatal(err)
	}
	delta, err := store.HostApply(SurfaceMutation{Operation: "buffer.set_lines", ID: bufferID, Expected: 1, Start: 0, End: 2, Lines: []string{"é"}})
	if err != nil || len(delta.ChangedWindows) != 1 {
		t.Fatalf("clamp: %+v, %v", delta, err)
	}
	window, _ := store.Window(windowID)
	if window.Cursor != (SurfacePosition{0, 0}) || window.Revision != 2 {
		t.Fatalf("invalid cursor metadata after text update: %+v", window)
	}
}

// the host never leaves a cursor behind the end of a line, so the revision it has then must be the one a plugin expects.
func TestSurfaceCursorStaysOnALetterWhenItsLineEndsEarlier(t *testing.T) {
	store := newSurfaceStore("shorter")
	lease := store.OwnerLease("config")
	bufferID, _ := store.Reserve("config", "buffer")
	_, _ = store.Apply(SurfaceMutation{Operation: "buffer.create", ID: bufferID, Owner: "config", Lease: lease, Buffer: &SurfaceBuffer{Lines: []string{"two  costs", "on"}}})
	windowID, _ := store.Reserve("config", "window")
	_, _ = store.Apply(SurfaceMutation{Operation: "window.create", ID: windowID, Owner: "config", Lease: lease, Window: &SurfaceWindow{BufferID: bufferID, Cursor: SurfacePosition{1, 0}}})
	if _, err := store.Apply(SurfaceMutation{Operation: "buffer.set_lines", ID: bufferID, Owner: "config", Lease: lease, Latest: true, Lines: []string{"two", "off"}}); err != nil {
		t.Fatal(err)
	}
	if window, _ := store.Window(windowID); window.Cursor != (SurfacePosition{0, 2}) {
		t.Errorf("the cursor is not on the last letter: %+v", window)
	}
}

func TestSurfacePreviewAndCommitRebaseCursorBeforeLaterWindowEdit(t *testing.T) {
	for _, mode := range []string{"normal", "insert"} {
		t.Run(mode, func(t *testing.T) {
			store := newSurfaceStore("rebase")
			lease := store.OwnerLease("config")
			bufferID, _ := store.Reserve("config", "buffer")
			_, _ = store.Apply(SurfaceMutation{Operation: "buffer.create", ID: bufferID, Owner: "config", Lease: lease, Buffer: &SurfaceBuffer{Editable: true, Lines: []string{"one", "écho"}}})
			windowID, _ := store.Reserve("config", "window")
			_, _ = store.Apply(SurfaceMutation{Operation: "window.create", ID: windowID, Owner: "config", Lease: lease, Window: &SurfaceWindow{BufferID: bufferID, Mode: mode, Cursor: SurfacePosition{1, 2}}})
			preview := store.snapshot()
			edit := SurfaceMutation{Operation: "buffer.set_lines", ID: bufferID, Owner: "config", Lease: lease, Expected: 1, Start: 0, End: 0, Lines: []string{"prefix"}}
			for _, target := range []*SurfaceStore{preview, store} {
				if _, err := target.Apply(edit); err != nil {
					t.Fatal(err)
				}
			}
			window, _ := preview.Window(windowID)
			if window.Cursor != (SurfacePosition{2, 2}) || window.Revision != 2 {
				t.Fatalf("preview cursor not rebased: %+v", window)
			}
			window.Title = "updated"
			next := SurfaceMutation{Operation: "window.configure", ID: windowID, Owner: "config", Lease: lease, Expected: window.Revision, Window: &window}
			for _, target := range []*SurfaceStore{preview, store} {
				if _, err := target.Apply(next); err != nil {
					t.Fatal(err)
				}
			}
			actual, _ := store.Window(windowID)
			if actual.Title != "updated" || actual.Revision != 3 {
				t.Fatalf("ordered window edit diverged: %+v", actual)
			}
		})
	}
}
