package plugin

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// EditText is a text a package gives the user to edit. the language chooses the extension of its file.
type EditText struct {
	Text     string `json:"text"`
	Language string `json:"language"`
}

// ErrEditTooLarge is returned for a text that has no room in a callback.
var ErrEditTooLarge = errors.New("a text to edit takes at most 512 kib and its language 64 bytes")

// maxEditText leaves room for the text, escaped, beside the workspace in the callback that gets it back.
const maxEditText = 512 << 10

// Validate checks a text before a file is made of it, and one that comes back.
func (t EditText) Validate() error {
	if len(t.Text) > maxEditText || len(t.Language) > 64 {
		return ErrEditTooLarge
	}
	if !utf8.ValidString(t.Text) || strings.ContainsRune(t.Text, 0) {
		return errors.New("a text to edit is utf-8 without null bytes")
	}
	return nil
}
