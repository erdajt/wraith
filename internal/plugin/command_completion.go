package plugin

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/commandline"
)

// completerID reports whether a callback id belongs to a command completer.
// the role lives in the id so it survives every path that retains the callback.
func completerID(id string) bool { return strings.HasPrefix(id, "lua.complete.") }

// CompletionQuery preserves a command's original argument and byte positions.
type CompletionQuery struct {
	Name          string `json:"name"`
	TypedName     string `json:"typed_name"`
	Origin        string `json:"origin"`
	Line          string `json:"line"`
	Argument      string `json:"argument"`
	Bang          bool   `json:"bang"`
	Cursor        int    `json:"cursor"`
	ArgumentStart int    `json:"argument_start"`
}

// CompletionItem replaces a byte range within the original command argument.
type CompletionItem struct {
	Text   string  `json:"text"`
	From   int     `json:"from"`
	To     int     `json:"to"`
	Label  *string `json:"label,omitempty"`
	Detail *string `json:"detail,omitempty"`
}

// NewCompletionQuery derives argument metadata without interpreting its contents.
func NewCompletionQuery(binding CommandBinding, line string, cursor int, origin string, bang bool) (CompletionQuery, error) {
	if len(line) > 16384 || !utf8.ValidString(line) {
		return CompletionQuery{}, errors.New("invalid completion line")
	}
	parsed := commandline.Parse(line)
	query := CompletionQuery{
		Name: binding.Name, TypedName: parsed.Name, Origin: origin, Line: line,
		Argument: parsed.Argument, Bang: bang, Cursor: cursor, ArgumentStart: len(line) - len(parsed.Argument),
	}
	if err := query.Validate(binding); err != nil {
		return CompletionQuery{}, err
	}
	return query, nil
}

// Validate checks query identity without claiming that its binding is still visible.
func (q CompletionQuery) Validate(binding CommandBinding) error {
	if err := q.validateShape(); err != nil {
		return err
	}
	if binding.Kind != "plugin" || q.Name != binding.Name {
		return errors.New("invalid completion command binding")
	}
	call := CommandCall{
		Binding: binding, Argument: q.Argument, TypedName: q.TypedName,
		Origin: q.Origin, SourceOrigin: q.Origin, Bang: q.Bang,
	}
	return call.Validate()
}

// validateShape also protects item codecs that do not have a current command binding.
func (q CompletionQuery) validateShape() error {
	if len(q.Line) > 16384 || !utf8.ValidString(q.Line) || len(q.Name) > 80 || !commandName.MatchString(q.Name) {
		return errors.New("invalid completion query")
	}
	line := strings.TrimLeft(q.Line, " \t")
	if len(line) == 0 || !(q.Origin == "colon" && line[0] == ':' || q.Origin == "slash" && line[0] == '/') {
		return errors.New("invalid completion origin")
	}
	body := strings.TrimLeft(line[1:], " \t")
	parsed := commandline.Parse(q.Line)
	headEnd := len(q.Line) - len(body) + len(parsed.Name)
	lookup := parsed.Name
	if q.Bang {
		if !strings.HasSuffix(lookup, "!") || strings.HasSuffix(q.Name, "!") {
			return errors.New("invalid completion bang")
		}
		lookup = strings.TrimSuffix(lookup, "!")
		if strings.HasSuffix(lookup, "!") {
			return errors.New("invalid completion bang")
		}
	}
	if len(lookup) > 80 || !commandAlias.MatchString(lookup) || q.TypedName != parsed.Name || headEnd >= len(q.Line) {
		return errors.New("completion requires a command argument separator")
	}
	if q.Line[headEnd] != ' ' && q.Line[headEnd] != '\t' {
		return errors.New("completion requires a command argument separator")
	}
	if err := commandline.ValidateArgument(q.Argument); err != nil {
		return err
	}
	if q.Argument != parsed.Argument || q.ArgumentStart != len(q.Line)-len(parsed.Argument) || q.Cursor < q.ArgumentStart || q.Cursor > len(q.Line) {
		return errors.New("invalid completion argument positions")
	}
	if q.Cursor < len(q.Line) && !utf8.RuneStart(q.Line[q.Cursor]) {
		return errors.New("completion cursor is not a utf-8 boundary")
	}
	return nil
}

// EncodeCompletionItems validates the entire result before encoding its canonical array.
func EncodeCompletionItems(query CompletionQuery, items []CompletionItem) (json.RawMessage, error) {
	if err := query.validateShape(); err != nil {
		return nil, err
	}
	if len(items) > 128 {
		return nil, errors.New("completion item limit exceeded")
	}
	for _, item := range items {
		if item.From < query.ArgumentStart || item.To < item.From || item.To > len(query.Line) {
			return nil, errors.New("invalid completion replacement range")
		}
		if item.From < len(query.Line) && !utf8.RuneStart(query.Line[item.From]) || item.To < len(query.Line) && !utf8.RuneStart(query.Line[item.To]) {
			return nil, errors.New("completion range is not a utf-8 boundary")
		}
		for index, value := range []*string{&item.Text, item.Label, item.Detail} {
			if value == nil {
				continue
			}
			limit := 512
			if index == 0 {
				limit = 1024
			}
			if len(*value) > limit || !utf8.ValidString(*value) || strings.ContainsFunc(*value, unicode.IsControl) {
				return nil, errors.New("invalid completion presentation text")
			}
		}
	}
	if items == nil {
		items = []CompletionItem{}
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	if len(encoded) > 65536 {
		return nil, errors.New("completion result exceeds 65536 bytes")
	}
	return encoded, nil
}
