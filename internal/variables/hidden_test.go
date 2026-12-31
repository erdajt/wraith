package variables

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// TestWhatIsHiddenIsHiddenEverywhere hides the value of one conversation in another, and in a copy taken before.
func TestWhatIsHiddenIsHiddenEverywhere(t *testing.T) {
	hidden := &Hidden{}
	first := NewSnapshot([]Entry{{Name: "HOST", Value: "one.example"}}, nil).Within(hidden)
	before := first
	if got := first.Redact("one.example two.example"); got != "wraith::HOST two.example" {
		t.Fatal(got)
	}

	second := NewSnapshot([]Entry{{Name: "HOST", Value: "two.example"}, {Name: "SAME", Value: "one.example"}}, nil).Within(hidden)
	if got := before.Redact("one.example two.example"); got != "wraith::HOST wraith::HOST" || !before.Contains("two.example") {
		t.Fatalf("a copy taken before does not hide a later value: %q", got)
	}
	if got := second.Redact("one.example"); got != "wraith::SAME" {
		t.Fatalf("a value stands under a name that cannot be filled in here: %q", got)
	}
	if text, _ := first.Expand("wraith::HOST"); text != "one.example" {
		t.Fatalf("a conversation was given the value of another: %q", text)
	}

	NewSnapshot(nil, nil).Within(hidden)
	if second = NewSnapshot(nil, nil).Within(hidden); second.Redact("one.example") != "wraith::HOST" {
		t.Fatal("a value that is not used any more was shown")
	}
}

// TestValuesAreHiddenWhileTextsAre hides from several goroutines what others look for.
func TestValuesAreHiddenWhileTextsAre(t *testing.T) {
	hidden := &Hidden{}
	reader := NewSnapshot([]Entry{{Name: "OWN", Value: "own.example"}}, nil).Within(hidden)
	var work sync.WaitGroup
	for i := range 8 {
		work.Add(1)
		go func() {
			defer work.Done()
			for j := range 50 {
				value := fmt.Sprintf("value-%d-%d.example", i, j)
				NewSnapshot([]Entry{{Name: "VALUE", Value: value}}, nil).Within(hidden)
				if got := reader.Redact(value + " own.example"); strings.Contains(got, ".example") {
					t.Errorf("shown: %q", got)
				}
			}
		}()
	}
	work.Wait()
}

// TestAnAnswerOfAPackageIsCheckedWhole hides nothing of one that is not valid, and never shows a value in the reason.
func TestAnAnswerOfAPackageIsCheckedWhole(t *testing.T) {
	hidden := &Hidden{}
	good := Entry{Name: "GOOD", Value: "good secret"}
	for name, tc := range map[string]struct {
		entries []Entry
		told    string
	}{
		"twice":        {[]Entry{good, {Name: "GOOD", Value: "other secret"}}, ""},
		"line break":   {[]Entry{good, {Name: "LINES", Value: "one secret\ntwo"}}, ""},
		"name":         {[]Entry{good, {Name: "bad", Value: "a secret"}}, ""},
		"value first":  {[]Entry{good, {Name: "a secret", Value: "x"}, {Name: "a secret", Value: "y\n"}}, ""},
		"empty":        {[]Entry{good, {Name: "EMPTY"}}, ""},
		"instructions": {[]Entry{good}, strings.Repeat("x", 32<<10+1)},
	} {
		s, err := Provided(tc.entries, tc.told, hidden)
		if err == nil || strings.Contains(err.Error(), "secret") || s.Known() || len(hidden.all()) != 0 {
			t.Errorf("%s: %v, known %t, %d hidden", name, err, s.Known(), len(hidden.all()))
		}
	}

	s, err := Provided([]Entry{good}, "ask for good secret by name", hidden)
	if err != nil || !s.Known() || s.Redact("good secret") != "wraith::GOOD" {
		t.Fatalf("%v, known %t", err, s.Known())
	}
	if told := s.Instructions(); told != "\n\nask for wraith::GOOD by name" {
		t.Fatalf("told %q", told)
	}
	if none, err := Provided(nil, "", hidden); err != nil || !none.Known() || Unknown(hidden).Known() || Unknown(hidden).Redact("good secret") != "wraith::GOOD" {
		t.Fatalf("unknown and none are not told apart: %v", err)
	}
}

// TestTextsHiddenAgainTakeNoRoom so that a configuration can be loaded again and again.
func TestTextsHiddenAgainTakeNoRoom(t *testing.T) {
	hidden, entries := &Hidden{}, make([]Entry, maxHidden-1)
	for i := range entries {
		entries[i] = Entry{Name: "ONE", Value: fmt.Sprintf("text %d", i)}
	}
	last := []Entry{{Name: "ONE", Value: "last"}, {Name: "ONE", Value: "last", Description: "again"}}
	for range 2 {
		if err := errors.Join(hidden.Add(entries), hidden.Add(last)); err != nil {
			t.Fatal(err)
		}
	}
	if hidden.Add([]Entry{{Name: "ONE", Value: "one too many"}}) == nil {
		t.Fatal("there is no limit")
	}
}

// TestHiddenLinesWithOtherEnds hides a value of several lines however the text around it ends its lines.
func TestHiddenLinesWithOtherEnds(t *testing.T) {
	for _, value := range []string{"one\ntwo\n", "one\r\ntwo\r\n"} {
		s := NewSnapshot([]Entry{{Name: "KEY", Value: value}}, nil)
		for _, text := range []string{"one\ntwo\n", "one\r\ntwo\r\n"} {
			if got := s.Redact("a " + text + "b"); got != "a wraith::KEYb" {
				t.Errorf("%q in %q becomes %q", value, text, got)
			}
		}
	}
}
