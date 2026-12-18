package modeltool

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxDraftSelectors = 8

type ArgumentDraft struct {
	Strings  map[string]DraftString
	Complete bool
}

type argumentReader struct {
	raw       string
	position  int
	nodes     int
	selectors []string
	paths     [][]string
	strings   map[string]DraftString
	objectKey *string
	objectRaw string
}

// ParseDraftPointer bounds selectors before allocating their decoded path segments.
func ParseDraftPointer(pointer string) ([]string, error) {
	if len(pointer) > MaxArguments || !utf8.ValidString(pointer) || strings.Count(pointer, "/") >= maxDepth {
		return nil, errors.New("draft pointer exceeds bounds")
	}
	if pointer == "" {
		return nil, nil
	}
	if pointer[0] != '/' {
		return nil, errors.New("draft pointer must start with a slash")
	}
	for i := 0; i < len(pointer); i++ {
		if pointer[i] == '~' {
			i++
			if i == len(pointer) || pointer[i] != '0' && pointer[i] != '1' {
				return nil, errors.New("invalid draft pointer escape")
			}
		}
	}
	parts := strings.Split(pointer[1:], "/")
	for i, part := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

// ReadArgumentDraft extracts selected strings for display; it never authorizes unfinished arguments.
func ReadArgumentDraft(raw string, selectors ...string) (ArgumentDraft, error) {
	draft, _, err := readArgumentDraft(raw, nil, selectors)
	return draft, err
}

// ReadArgumentEnvelope isolates one direct object member with its own argument limits.
func ReadArgumentEnvelope(raw, objectKey string, selectors ...string) (ArgumentDraft, string, error) {
	if len(objectKey) > MaxArguments || !utf8.ValidString(objectKey) {
		return ArgumentDraft{}, "", errors.New("draft object key exceeds bounds")
	}
	return readArgumentDraft(raw, &objectKey, selectors)
}

func readArgumentDraft(raw string, objectKey *string, selectors []string) (ArgumentDraft, string, error) {
	if len(raw) > MaxArguments || len(selectors) > maxDraftSelectors {
		return ArgumentDraft{}, "", errors.New("argument draft exceeds bounds")
	}
	p := argumentReader{raw: raw, selectors: selectors, strings: make(map[string]DraftString), objectKey: objectKey}
	bytes := 0
	for _, selector := range selectors {
		bytes += len(selector)
		if bytes > MaxArguments {
			return ArgumentDraft{}, "", errors.New("draft selectors exceed bounds")
		}
		path, err := ParseDraftPointer(selector)
		if err != nil {
			return ArgumentDraft{}, "", err
		}
		p.paths = append(p.paths, path)
	}
	p.space()
	if p.position < len(raw) && raw[p.position] != '{' {
		return ArgumentDraft{}, "", errors.New("argument draft must be an object")
	}
	complete, err := p.value(1, uint8(1<<len(selectors)-1))
	p.space()
	if err != nil {
		return ArgumentDraft{}, "", err
	}
	if complete && p.position != len(raw) {
		return ArgumentDraft{}, "", errors.New("argument draft contains trailing data")
	}
	return ArgumentDraft{Strings: p.strings, Complete: complete}, p.objectRaw, nil
}

func (p *argumentReader) space() {
	for p.position < len(p.raw) && strings.ContainsRune(" \t\r\n", rune(p.raw[p.position])) {
		p.position++
	}
}

func (p *argumentReader) value(depth int, candidates uint8) (bool, error) {
	p.space()
	if p.position == len(p.raw) {
		return false, nil
	}
	p.nodes++
	if depth > maxDepth || p.nodes > maxArgumentNodes {
		return false, errors.New("argument draft exceeds depth or node limit")
	}
	switch p.raw[p.position] {
	case '"':
		value, used, err := decodeDraftString(p.raw[p.position:])
		if err != nil {
			return false, err
		}
		p.position += used
		for i, path := range p.paths {
			if candidates&(1<<i) != 0 && len(path) == depth-1 {
				p.strings[p.selectors[i]] = value
			}
		}
		return value.Complete, nil
	case '{', '[':
		return p.container(depth, candidates)
	default:
		decoder := json.NewDecoder(strings.NewReader(p.raw[p.position:]))
		var scalar json.RawMessage
		if err := decoder.Decode(&scalar); err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return false, nil
			}
			return false, errors.New("invalid argument draft scalar")
		}
		p.position += int(decoder.InputOffset())
		if p.position == len(p.raw) {
			return false, nil
		}
		_, _, err := decode(scalar, maxArgumentNodes, MaxArguments)
		return err == nil, err
	}
}

func (p *argumentReader) container(depth int, candidates uint8) (bool, error) {
	object := p.raw[p.position] == '{'
	closing := byte(']')
	if object {
		closing = '}'
	}
	p.position++
	p.space()
	if p.position < len(p.raw) && p.raw[p.position] == closing {
		p.position++
		return true, nil
	}
	seen := make(map[string]bool)
	for index := 0; ; index++ {
		p.space()
		if p.position == len(p.raw) {
			return false, nil
		}
		key := strconv.Itoa(index)
		if object {
			p.nodes++
			if p.nodes > maxArgumentNodes {
				return false, errors.New("argument draft exceeds node limit")
			}
			value, used, err := decodeDraftString(p.raw[p.position:])
			if err != nil || !value.Complete {
				return false, err
			}
			p.position += used
			key = value.Text
			if seen[key] {
				return false, errors.New("argument draft contains a duplicate key")
			}
			seen[key] = true
			p.space()
			if p.position == len(p.raw) {
				return false, nil
			}
			if p.raw[p.position] != ':' {
				return false, errors.New("argument draft is missing a colon")
			}
			p.position++
		}
		next := candidates
		for i, path := range p.paths {
			if next&(1<<i) != 0 && (len(path) < depth || path[depth-1] != key) {
				next &^= 1 << i
			}
		}
		var complete bool
		var err error
		if depth == 1 && object && p.objectKey != nil && key == *p.objectKey {
			complete, err = p.isolatedObject()
		} else {
			complete, err = p.value(depth+1, next)
		}
		if err != nil || !complete {
			return false, err
		}
		p.space()
		if p.position == len(p.raw) {
			return false, nil
		}
		if p.raw[p.position] == closing {
			p.position++
			return true, nil
		}
		if p.raw[p.position] != ',' {
			return false, errors.New("argument draft is missing a comma")
		}
		p.position++
	}
}

// isolatedObject retains the full unfinished suffix even before its last token can be consumed.
func (p *argumentReader) isolatedObject() (bool, error) {
	p.space()
	if p.position == len(p.raw) {
		return false, nil
	}
	p.nodes++
	if p.nodes > maxArgumentNodes || p.raw[p.position] != '{' {
		return false, errors.New("draft object member is invalid or exceeds bounds")
	}
	child := argumentReader{raw: p.raw[p.position:]}
	complete, err := child.value(1, 0)
	if err != nil {
		return false, err
	}
	if !complete {
		child.position = len(child.raw)
	}
	p.objectRaw = child.raw[:child.position]
	p.position += child.position
	return complete, nil
}
