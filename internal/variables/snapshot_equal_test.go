package variables

import "testing"

// TestSnapshotEqualComparesWhatCanBeFilledIn leaves out what is only hidden: it changes no command.
func TestSnapshotEqualComparesWhatCanBeFilledIn(t *testing.T) {
	entry := Entry{Name: "TARGET", Value: "private.example"}
	first, second := NewSnapshot([]Entry{entry}, nil), NewSnapshot([]Entry{entry}, nil)
	if !first.Equal(second) || !first.Equal(first) {
		t.Fatal("identical immutable snapshots differ")
	}
	first.Redact(entry.Value)
	if !first.Equal(second) {
		t.Fatal("lazy matcher initialization changed privacy equality")
	}
	if !first.Equal(NewSnapshot([]Entry{entry}, []Entry{{Name: "OLD", Value: "old.example"}})) {
		t.Fatal("a value that is only hidden made two snapshots differ")
	}
	entry.Description = "changed metadata"
	if first.Equal(NewSnapshot([]Entry{entry}, nil)) {
		t.Fatal("binding metadata was ignored")
	}
}
