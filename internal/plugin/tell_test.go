package plugin

import (
	"strings"
	"testing"
)

// TestWhatAConversationIsToldIsChecked refuses a message that could be told twice, or that nobody could be told.
func TestWhatAConversationIsToldIsChecked(t *testing.T) {
	id := strings.Repeat("a", 24)
	said := func(text string) EditText { return EditText{Text: text} }
	for name, c := range map[string]struct {
		options WorkspaceOptions
		refused string
	}{
		"a key":            {options: WorkspaceOptions{Session: id, EditText: said(strings.Repeat("x", 256<<10)), Shown: "x", Key: strings.Repeat("k", 128), Wake: true}},
		"a job":            {options: WorkspaceOptions{Session: id, EditText: said("x"), Job: id}},
		"no conversation":  {options: WorkspaceOptions{EditText: said("x"), Key: "k"}, refused: "session"},
		"no text":          {options: WorkspaceOptions{Session: id, EditText: said(" "), Key: "k"}, refused: "256 kib"},
		"too much text":    {options: WorkspaceOptions{Session: id, EditText: said(strings.Repeat("x", 256<<10+1)), Key: "k"}, refused: "256 kib"},
		"too much shown":   {options: WorkspaceOptions{Session: id, EditText: said("x"), Shown: strings.Repeat("x", 4<<10+1), Key: "k"}, refused: "4 kib"},
		"asked, not woken": {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: "k", Asked: true}, refused: "wake"},
		"neither":          {options: WorkspaceOptions{Session: id, EditText: said("x")}, refused: "either"},
		"both":             {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: "k", Job: id}, refused: "either"},
		"a long key":       {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: strings.Repeat("k", 129)}, refused: "128 bytes"},
		"a key of two":     {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: "a\nb"}, refused: "one printable line"},
		"a long detail":    {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: "k", Row: Row{Detail: strings.Repeat("x", 64<<10+1)}}, refused: "64 kib"},
		"many facts":       {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: "k", Row: Row{Facts: make([]string, MaxFacts+1)}}, refused: "16 facts"},
		"a long fact":      {options: WorkspaceOptions{Session: id, EditText: said("x"), Key: "k", Row: Row{Facts: []string{strings.Repeat("x", 1025)}}}, refused: "1024 bytes"},
		"a job by a start": {options: WorkspaceOptions{Session: id, EditText: said("x"), Job: "aaaaaa"}, refused: "invalid session or command id"},
	} {
		err := WorkspaceQuery{Kind: "conversations.tell", Options: c.options}.Validate()
		if (err == nil) != (c.refused == "") || err != nil && !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
