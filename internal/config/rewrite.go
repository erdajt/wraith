package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// change is one value a file is to have at a path, or to have no longer.
type change struct {
	path  []string
	value any
	gone  bool
}

var (
	errByHand = errors.New("config.yaml cannot take this change and keep what you wrote; edit it by hand")
	errFlow   = errors.New("config.yaml is not written in blocks")
)

// revise returns the text of a file with the settings of whole, and everything that stays the same as it was written.
// settings an older build wrote are moved in the text as they are when it is read.
func revise(text, whole []byte, path string) ([]byte, error) {
	fields, err := plainFields(text)
	if err != nil {
		return nil, err
	}
	if _, err := withoutRetired(text, fields, true); err != nil {
		return nil, err
	}
	if text, err = rewrite(text, fields, plainFields); err != nil {
		return nil, err
	}

	wanted, err := Parse(whole, path)
	if err != nil {
		return nil, err
	}
	wants, err := settings(wanted)
	if err != nil {
		return nil, err
	}
	text, err = rewrite(text, wants, func(text []byte) (map[string]any, error) {
		c, err := parse(text, path, false)
		if err != nil {
			return nil, err
		}
		return settings(c)
	})
	if err != nil {
		return nil, err
	}

	saved, err := Parse(text, path)
	if err != nil {
		return nil, err
	}
	if has, err := settings(saved); err != nil || !reflect.DeepEqual(has, wants) {
		return nil, errors.Join(errByHand, err)
	}
	return text, nil
}

func plainFields(text []byte) (map[string]any, error) {
	var fields map[string]any
	return fields, yaml.Unmarshal(text, &fields)
}

// settings returns a configuration as the fields of its file.
func settings(c Config) (map[string]any, error) {
	b, err := Encode(c, "config.yaml")
	if err != nil {
		return nil, err
	}
	return plainFields(b)
}

// rewrite changes a text until read finds in it what it is to say. it is read again after every change, as one can bring
// another: what repeats an entry changes with it, and a profile that was not in the file has only what is written there.
func rewrite(text []byte, wants map[string]any, read func([]byte) (map[string]any, error)) ([]byte, error) {
	for range 500 {
		has, err := read(text)
		if err != nil {
			return nil, err
		}
		changes := differences(nil, has, wants)
		if len(changes) == 0 {
			return text, nil
		}
		// a setting of the file itself, such as default_bindings, can decide about one inside a group.
		slices.SortStableFunc(changes, func(a, b change) int { return len(a.path) - len(b.path) })

		before := text
		for _, c := range changes {
			if text, err = edit(text, c); err != nil {
				return nil, err
			}
			if !bytes.Equal(text, before) {
				break
			}
		}
		if bytes.Equal(text, before) {
			break
		}
	}
	return nil, errByHand
}

// differences lists what has to change for has to become wants, each as deep as it goes.
func differences(path []string, has, wants map[string]any) []change {
	var changes []change
	for _, key := range slices.Sorted(maps.Keys(has)) {
		if _, stays := wants[key]; !stays {
			changes = append(changes, change{path: append(slices.Clone(path), key), gone: true})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(wants)) {
		value, there := has[key]
		if there && reflect.DeepEqual(value, wants[key]) {
			continue
		}
		at := append(slices.Clone(path), key)
		old, _ := value.(map[string]any)
		next, _ := wants[key].(map[string]any)
		if len(old) > 0 && len(next) > 0 {
			changes = append(changes, differences(at, old, next)...)
			continue
		}
		changes = append(changes, change{path: at, value: wants[key]})
	}
	return changes
}

// edit makes one change and writes only the lines of the entry it is in anew.
func edit(text []byte, c change) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil {
		return nil, err
	}
	ending := "\n"
	if bytes.Contains(text, []byte("\r\n")) {
		ending = "\r\n"
	}
	lines := strings.SplitAfter(string(text), "\n")
	if last := len(lines) - 1; lines[last] == "" {
		lines = lines[:last]
	} else {
		lines[last] += ending
	}

	step := indentation(&doc)
	// replaced puts an entry in place of the lines from one up to another.
	replaced := func(from, to, indent int, entry *yaml.Node) ([]byte, error) {
		written := ""
		if entry != nil {
			var b bytes.Buffer
			encoder := yaml.NewEncoder(&b)
			encoder.SetIndent(step)
			if err := encoder.Encode(entry); err != nil {
				return nil, err
			}
			for line := range strings.Lines(b.String()) {
				if line = strings.TrimRight(line, "\r\n"); line != "" {
					line = strings.Repeat(" ", indent) + line
				}
				written += line + ending
			}
		}
		return []byte(strings.Join(lines[:from-1], "") + written + strings.Join(lines[to-1:], "")), nil
	}

	end := len(lines) + 1
	if len(doc.Content) == 0 || doc.Content[0].Tag == "!!null" {
		entry, err := asNode(nested(c.path, c.value))
		if err != nil || c.gone {
			return text, err
		}
		return replaced(end, end, 0, entry)
	}
	group, path := doc.Content[0], c.path
	if !blocks(group) {
		return nil, errFlow
	}
	for {
		at := position(group, path[0])
		if at < 0 {
			if c.gone {
				return text, nil
			}
			entry, err := asNode(nested(path, c.value))
			if err != nil {
				return nil, err
			}
			last := group.Content[len(group.Content)-2]
			to := until(lines, last, end)
			return replaced(to, to, last.Column-1, entry)
		}

		key, value := group.Content[at], group.Content[at+1]
		if at+2 < len(group.Content) {
			end = group.Content[at+2].Line
		}
		if len(path) > 1 && blocks(value) {
			group, path = value, path[1:]
			continue
		}

		to := until(lines, key, end)
		if len(path) == 1 && c.gone {
			return replaced(key.Line, to, 0, nil)
		}
		// read alone, the entry has no comment of the lines around it. one that repeats another cannot be.
		var alone yaml.Node
		entry := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: key.Tag, Style: key.Style, Value: key.Value}, value}}
		if yaml.Unmarshal([]byte(strings.Join(lines[key.Line-1:to-1], "")), &alone) == nil {
			entry = alone.Content[0]
		}
		if err := assign(entry.Content[1], path[1:], c); err != nil {
			return nil, err
		}
		return replaced(key.Line, to, key.Column-1, entry)
	}
}

// blocks reports whether a node is a map with its entries on lines of their own.
func blocks(node *yaml.Node) bool {
	return node.Kind == yaml.MappingNode && node.Style&yaml.FlowStyle == 0 && len(node.Content) > 0
}

// indentation is how far the first map inside another is set in, or as far as wraith does it.
func indentation(node *yaml.Node) int {
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 1 && blocks(child) {
			return max(child.Content[0].Column-node.Content[i-1].Column, 2)
		}
		if node.Kind == yaml.DocumentNode {
			return indentation(child)
		}
	}
	return 4
}

func position(group *yaml.Node, name string) int {
	for i := 0; i < len(group.Content); i += 2 {
		if group.Content[i].Value == name {
			return i
		}
	}
	return -1
}

// until is the line after an entry. blank lines and comments ahead of the next one are not of it.
func until(lines []string, key *yaml.Node, end int) int {
	for ; end-1 > key.Line; end-- {
		line := lines[end-2]
		text := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if text != "" && (text[0] != '#' || indent >= key.Column) {
			break
		}
	}
	return end
}

// assign makes a change inside a value.
func assign(value *yaml.Node, path []string, c change) error {
	at := -1
	if value.Kind == yaml.MappingNode && len(path) > 0 {
		at = position(value, path[0])
	}
	if at >= 0 && (len(path) > 1 || !c.gone) {
		return assign(value.Content[at+1], path[1:], c)
	}
	if c.gone {
		if at >= 0 {
			value.Content = slices.Delete(value.Content, at, at+2)
		}
		return nil
	}

	next, err := asNode(nested(path, c.value))
	if err != nil {
		return err
	}
	if value.Kind == yaml.MappingNode && len(path) > 0 {
		value.Content = append(value.Content, next.Content...)
		return nil
	}
	switch {
	case value.Kind == yaml.SequenceNode && next.Kind == yaml.SequenceNode:
		next.Style = value.Style
		for i, item := range next.Content {
			if at := slices.IndexFunc(value.Content, func(old *yaml.Node) bool { return same(old, item) }); at >= 0 {
				next.Content[i] = value.Content[at]
			}
		}
	case value.Tag == "!!str" && next.Tag == "!!str" && next.Style == 0:
		next.Style = value.Style & (yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle)
	}
	next.Anchor, next.HeadComment, next.LineComment, next.FootComment = value.Anchor, value.HeadComment, value.LineComment, value.FootComment
	*value = *next
	return nil
}

func same(left, right *yaml.Node) bool {
	var a, b any
	return left.Decode(&a) == nil && right.Decode(&b) == nil && reflect.DeepEqual(a, b)
}

func nested(path []string, value any) any {
	for _, name := range slices.Backward(path) {
		value = map[string]any{name: value}
	}
	return value
}

// asNode returns a value as wraith writes it: in blocks, and a text of several lines in double quotes.
func asNode(value any) (*yaml.Node, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(encoded, &doc); err != nil {
		return nil, err
	}
	pending := []*yaml.Node{&doc}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		current.Style = 0
		if current.Tag == "!!str" && strings.ContainsAny(current.Value, "\r\n") {
			current.Style = yaml.DoubleQuotedStyle
		}
		pending = append(pending, current.Content...)
	}
	return doc.Content[0], nil
}
