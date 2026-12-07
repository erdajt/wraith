package plugin

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

var errCompletionStale = errors.New("command completion is stale or unavailable")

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

// commitCompletionLocked validates and settles a completion under one manager lock.
func (m *invocationManager) commitCompletionLocked(effect InvocationEffect, record *invocationRecord) ([]string, bool, error) {
	if m.closed || record.terminal != nil {
		return nil, false, errors.New("invocation is already completed or released")
	}
	var data json.RawMessage
	var cause, rejection error
	if record.completionInvalidated {
		rejection = errCompletionStale
	} else {
		switch effect.Kind {
		case "finish":
			var items []CompletionItem
			items, rejection = DecodeCompletionItems(record.completion.Query, effect.Data)
			if rejection == nil {
				data, rejection = EncodeCompletionItems(record.completion.Query, items)
			}
		case "fail":
			_, rejection = invocationPayload(effect.Data)
			if rejection == nil {
				if effect.Error == "" || len(effect.Error) > 4096 {
					rejection = errors.New("invocation failure requires a message within 4096 bytes")
				} else {
					cause = errors.New(effect.Error)
				}
			}
		case "emit":
			rejection = errors.New("command completion cannot emit streaming replies")
		default:
			rejection = errors.New("unknown invocation reply kind")
		}
	}
	if rejection != nil {
		data, cause = nil, rejection
	}

	children, changed, err := m.finishLocked(effect.ID, record, data, cause)
	if err == nil && rejection != nil {
		err = rejection
	}
	return children, changed, err
}

// completionQuery reports a request's frozen query and whether an accepted publication invalidated it.
// ok stays true for terminal records, so a caller can tell a settled completion from another kind of request.
func (m *invocationManager) completionQuery(id string) (query CompletionQuery, invalidated, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record := m.records[id]
	if record == nil || record.completion == nil {
		return CompletionQuery{}, false, false
	}
	return record.completion.Query, record.completionInvalidated, true
}

// invalidateCompletions marks accepted mismatches without canceling children under registry locks.
func (m *invocationManager) invalidateCompletions(manifest Manifest, held map[string]bool) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var stale []string
	for id, record := range m.records {
		if record.completion == nil {
			continue
		}
		if !record.completion.matchesCommand(manifest) {
			record.completionInvalidated = true
		}
		if record.completionInvalidated && record.terminal == nil && !held[id] {
			stale = append(stale, id)
		}
	}
	return stale
}
