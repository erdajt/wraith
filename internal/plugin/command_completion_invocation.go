package plugin

import (
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

// CompletionInput freezes native input ownership without exposing authority tokens to Lua.
type CompletionInput struct {
	Generation                                 uint64
	Target, Digest, Keys, Session, Focus, Mode string
}

// CommandCompletion keeps execution identity separate from its completion callback.
type CommandCompletion struct {
	Binding  CommandBinding
	Callback string
	Query    CompletionQuery
	Input    CompletionInput
}

// Validate checks the original query and the supported host input vocabulary.
func (c CommandCompletion) Validate() error {
	if err := c.Query.Validate(c.Binding); err != nil {
		return err
	}
	if c.Callback == "" || c.Input.Generation == 0 {
		return errors.New("incomplete command completion identity")
	}
	for _, value := range []string{c.Input.Target, c.Input.Digest, c.Input.Keys} {
		if len(value) != 64 || value != strings.ToLower(value) {
			return errors.New("invalid completion input digest")
		}
		if _, err := hex.DecodeString(value); err != nil {
			return errors.New("invalid completion input digest")
		}
	}
	input := c.Input
	if input.Session == "" || len(input.Session) > 256 || !utf8.ValidString(input.Session) || strings.ContainsRune(input.Session, 0) {
		return errors.New("invalid completion session")
	}
	switch c.Query.Origin {
	case "slash":
		if input.Focus != "prompt" || input.Mode != "prompt.insert" {
			return errors.New("invalid slash completion input")
		}
	case "colon":
		if input.Focus != "prompt" && input.Focus != "chat" || input.Mode != "command" || c.Query.Cursor != len(c.Query.Line) {
			return errors.New("invalid colon completion input")
		}
	}
	return nil
}

// matchesCommand checks the exact accepted claim and both callback identities.
func (c CommandCompletion) matchesCommand(manifest Manifest) bool {
	entry, bang, err := manifest.ResolveCommand(c.Query.TypedName)
	return err == nil && c.Binding == entry.Binding && c.Callback != "" && c.Callback == entry.Complete && c.Query.Bang == bang
}
