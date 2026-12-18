package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
)

type draftAttempt byte

type draftRef struct {
	attempt *draftAttempt
	index   int
	native  bool
	field   string
}

type draftSource struct {
	index, start, end, line  int
	name, arguments, raw     string
	limited, command, native bool
	projection               draftProjection
	tail                     draftTail
}

type draftProjection struct {
	subject, body, before string
	field, beforeField    string
}

func (s draftSource) title() string {
	title := s.name
	if title == "" {
		title = "request"
	}
	if s.projection.subject != "" {
		return title + " · " + s.projection.subject
	}
	return strings.Clone(title)
}

// project selects received strings without interpreting a subject as a filesystem target.
func (d *draftStream) project(source draftSource, previous []draftSource) draftSource {
	source.limited = source.limited || len(source.raw) > modeltool.MaxArguments || len(source.arguments) > modeltool.MaxArguments
	for _, old := range previous {
		if old.index == source.index && old.native == source.native && old.name == source.name && old.arguments == source.arguments && old.raw == source.raw && old.limited == source.limited && old.command == source.command {
			source.projection = old.projection
			return source
		}
	}
	p := &source.projection
	p.body, p.field = source.arguments, "arguments"
	if !source.native && source.arguments == "" {
		p.body, p.field = source.raw, "request"
	}
	if len(p.body) > modeltool.MaxArguments {
		end := modeltool.MaxArguments
		for n := 1; n < utf8.UTFMax; n++ {
			_, size := utf8.DecodeRuneInString(p.body[end-n:])
			if size > n || !utf8.FullRuneInString(p.body[end-n:]) {
				end -= n
				break
			}
		}
		p.body = p.body[:end]
	}
	if source.limited {
		return source
	}
	recipe := d.recipes[source.name]
	if source.command {
		recipe = plugin.ToolPreview{Subject: "/title", Text: "/command"}
	}
	var selectors []string
	for _, pointer := range []string{recipe.Subject, recipe.Text, recipe.Before} {
		if pointer != "" {
			selectors = append(selectors, pointer)
		}
	}
	if source.command {
		selectors = append(selectors, "/reason")
	}
	if len(selectors) == 0 {
		return source
	}
	parsed, err := modeltool.ReadArgumentDraft(source.arguments, selectors...)
	if err != nil {
		return source
	}
	p.subject = parsed.Strings[recipe.Subject].Text
	if source.command && p.subject == "" {
		p.subject = parsed.Strings["/reason"].Text
	}
	text, present := parsed.Strings[recipe.Text]
	if !present {
		return source
	}
	if recipe.Before != "" {
		before, present := parsed.Strings[recipe.Before]
		if !present {
			return source
		}
		p.before, p.beforeField = before.Text, recipe.Before
	}
	p.body, p.field = text.Text, recipe.Text
	return source
}
