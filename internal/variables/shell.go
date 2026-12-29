package variables

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/shell"
)

// Shell puts private values into a command as quoted words. a reference is taken only where a value cannot become
// syntax: in an argument, the value of an assignment or the target of a redirect, in a word without expansions that
// does not itself stand inside another word.
func (s Snapshot) Shell(command string) (string, error) {
	if !strings.Contains(command, "wraith::") {
		return command, nil
	}

	if _, err := s.Validate(command, true); err != nil {
		return "", err
	}
	source, err := shell.Parse(command)
	if err != nil {
		return "", fmt.Errorf("private command requires supported shell syntax: %w", err)
	}

	type edit struct {
		first, last int
		text        string
	}
	var edits []edit
	for _, c := range source.Commands {
		for _, word := range taking(c) {
			if !strings.Contains(command[word.First-1:word.Last], "wraith::") {
				continue
			}
			if c.Inner || word.Text == nil {
				return "", errors.New("private references cannot share a word with shell expansions or stand inside one")
			}
			if _, err := s.Validate(*word.Text, true); err != nil {
				return "", err
			}

			value, _ := s.Expand(*word.Text)
			quoted, err := shell.Quote(value)
			if err != nil {
				return "", err
			}
			edits = append(edits, edit{word.First, word.Last, quoted})
		}
	}
	slices.SortFunc(edits, func(a, b edit) int { return b.first - a.first })
	for _, e := range edits {
		command = command[:e.first-1] + e.text + command[e.last:]
	}

	if strings.Contains(command, "wraith::") {
		return "", errors.New("private references are allowed only in argument, assignment and redirect values")
	}
	return command, nil
}

// taking lists the words of a command that may hold a reference. after >& a value can close the output and leave the rest
// of it as a word of its own.
func taking(c shell.Command) []shell.Word {
	words := slices.Clone(c.Words[min(1, len(c.Words)):])
	for _, assignment := range c.Assignments {
		if assignment.Value != nil {
			words = append(words, *assignment.Value)
		}
	}
	for _, redirect := range c.Redirects {
		if redirect.Op == "<<<" || !strings.HasPrefix(redirect.Op, "<<") && !strings.HasSuffix(redirect.Op, "&") {
			words = append(words, redirect.Target)
		}
	}
	return words
}
