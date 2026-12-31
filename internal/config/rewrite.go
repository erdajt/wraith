package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"regexp"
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

	// lineEnd is what ends a line for yaml.
	lineEnd = regexp.MustCompile("\r\n|[\n\r\u0085\u2028\u2029]")
	comment = regexp.MustCompile("(?m)(^|\\s)#")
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
		if old != nil && next != nil {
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
	var lines []string
	from := 0
	for _, at := range lineEnd.FindAllIndex(text, -1) {
		lines, from = append(lines, string(text[from:at[1]])), at[1]
	}
	if from < len(text) {
		lines = append(lines, string(text[from:])+ending)
	}

	step := indentation(&doc)
	// replaced puts an entry in place of the lines from one up to another.
	replaced := func(from, to, indent int, entry *yaml.Node) ([]byte, error) {
		var b bytes.Buffer
		encoder := yaml.NewEncoder(&b)
		encoder.SetIndent(step)
		if err := encoder.Encode(entry); err != nil {
			return nil, err
		}
		written := ""
		for line := range strings.Lines(b.String()) {
			if line = strings.TrimRight(line, "\r\n"); line != "" {
				line = strings.Repeat(" ", indent) + line
			}
			written += line + ending
		}
		return []byte(strings.Join(lines[:from-1], "") + written + strings.Join(lines[to-1:], "")), nil
	}

	end := len(lines) + 1
	if len(doc.Content) > 0 && doc.Content[0].Kind == yaml.MappingNode && len(doc.Content[0].Content) == 0 {
		at := doc.Content[0].Line - 1
		lines[at] = strings.Replace(lines[at], "{}", "", 1)
	} else if len(doc.Content) > 0 && doc.Content[0].Tag != "!!null" && !blocks(doc.Content[0]) {
		if comment.Match(text) {
			return nil, errByHand
		}
		return nil, errFlow
	}
	if len(doc.Content) == 0 || !blocks(doc.Content[0]) {
		entry, err := asNode(nested(c.path, c.value))
		if err != nil || c.gone {
			return text, err
		}
		return replaced(end, end, 0, entry)
	}

	group, path, parent := doc.Content[0], c.path, (*yaml.Node)(nil)
	for i := group.Line; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "...") {
			end = i + 1
			break
		}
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
			indent := indented(lines[last.Line-1])
			to := until(lines, last.Line, indent, end)
			return replaced(to, to, indent, entry)
		}

		key, value := group.Content[at], group.Content[at+1]
		if at+2 < len(group.Content) {
			end = group.Content[at+2].Line
		}
		if len(path) > 1 && blocks(value) {
			group, path, parent = value, path[1:], key
			continue
		}

		indent := indented(lines[key.Line-1])
		to := until(lines, key.Line, indent, end)
		if len(path) == 1 && c.gone {
			// a group without entries is written as such, as a name alone would stand for nothing.
			if parent != nil && len(group.Content) == 2 {
				line := lines[parent.Line-1]
				at := len(line) - len(strings.TrimLeft(line, " ")) + len(parent.Value)
				colon := strings.Index(line[min(at, len(line)):], ":")
				if colon < 0 {
					return nil, errByHand
				}
				at += colon + 1
				lines[parent.Line-1] = line[:at] + " {}" + line[at:]
			}
			return []byte(strings.Join(lines[:key.Line-1], "") + strings.Join(lines[to-1:], "")), nil
		}

		// read alone, the entry has no comment of the lines around it. one that repeats another cannot be.
		var alone yaml.Node
		entry := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: key.Tag, Style: key.Style, Value: key.Value, LineComment: key.LineComment}, value}}
		if yaml.Unmarshal([]byte(strings.Join(lines[key.Line-1:to-1], "")), &alone) == nil && len(alone.Content) > 0 && blocks(alone.Content[0]) {
			entry = alone.Content[0]
		}
		if err := assign(entry, path, c); err != nil {
			return nil, err
		}
		return replaced(key.Line, to, indent, entry)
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

func indented(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// until is the line after an entry. blank lines and comments ahead of the next one are not of it.
func until(lines []string, from, indent, end int) int {
	for ; end-1 > from; end-- {
		line := lines[end-2]
		text := strings.TrimSpace(line)
		if text != "" && (text[0] != '#' || indented(line) > indent) {
			break
		}
	}
	return end
}

// assign makes a change inside a group.
func assign(group *yaml.Node, path []string, c change) error {
	at := position(group, path[0])
	if c.gone && len(path) == 1 {
		if at >= 0 {
			group.Content = slices.Delete(group.Content, at, at+2)
		}
		return nil
	}
	if at < 0 {
		next, err := asNode(nested(path, c.value))
		if err != nil || c.gone {
			return err
		}
		if len(group.Content) == 0 {
			group.Style = 0
		}
		group.Content = append(group.Content, next.Content...)
		return nil
	}

	key, value := group.Content[at], group.Content[at+1]
	defer placeComment(key, value)
	if len(path) > 1 && value.Kind == yaml.MappingNode {
		return assign(value, path[1:], c)
	}
	next, err := asNode(nested(path[1:], c.value))
	if err != nil || c.gone {
		return err
	}
	refit(value, next)
	return nil
}

// refit makes a value say what another does, and leaves the parts that say it already as they are written.
func refit(value, next *yaml.Node) {
	switch {
	case same(value, next):
		return
	case value.Kind == yaml.MappingNode && next.Kind == yaml.MappingNode && len(value.Content) > 0:
		for at := 0; at < len(value.Content); {
			if position(next, value.Content[at].Value) >= 0 {
				at += 2
				continue
			}
			value.Content = slices.Delete(value.Content, at, at+2)
		}
		for i := 0; i < len(next.Content); i += 2 {
			at := position(value, next.Content[i].Value)
			if at < 0 {
				value.Content = append(value.Content, next.Content[i:i+2]...)
				continue
			}
			refit(value.Content[at+1], next.Content[i+1])
			placeComment(value.Content[at], value.Content[at+1])
		}
		return
	case value.Kind == yaml.SequenceNode && next.Kind == yaml.SequenceNode && len(value.Content) == len(next.Content):
		for i, item := range next.Content {
			refit(value.Content[i], item)
		}
		return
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
}

// placeComment keeps the comment behind an entry on its first line, and an entry with nothing in it on one line.
func placeComment(key, value *yaml.Node) {
	said := key.LineComment
	if said == "" {
		said = value.LineComment
	}
	key.LineComment, value.LineComment = "", ""
	group := value.Kind == yaml.MappingNode || value.Kind == yaml.SequenceNode
	if group && len(value.Content) == 0 {
		value.Style = yaml.FlowStyle
	}
	if group && value.Style&yaml.FlowStyle == 0 {
		key.LineComment = said
		return
	}
	value.LineComment = said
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
