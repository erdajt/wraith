package provider

import (
	"strings"

	"github.com/erdajt/wraith/internal/ollama"
)

const thinkOpen, thinkClose = "<think>", "</think>"

// splitThoughts separates what a reply wraps in <think> at its start from the answer after it.
// a reply that only mentions the tag further in is left as it is.
func splitThoughts(content string) (thinking, answer string) {
	rest := strings.TrimLeft(content, " \t\r\n")
	if !strings.HasPrefix(rest, thinkOpen) {
		return "", content
	}
	thinking, answer, _ = strings.Cut(rest[len(thinkOpen):], thinkClose)
	return strings.TrimSpace(thinking), strings.TrimLeft(answer, "\r\n")
}

// thoughtSplit does the same to a reply as it is written, for a service that sends a model's thinking as text.
type thoughtSplit struct {
	emit   func(ollama.Response)
	held   string
	inside bool
	passed bool
}

// take passes a piece on with the thinking in it moved to where thinking goes.
func (s *thoughtSplit) take(chunk ollama.Response) {
	if chunk.Message.Thinking != "" && !s.inside && !s.passed {
		s.passed = true
		chunk.Message.Content, s.held = s.held+chunk.Message.Content, ""
	} else {
		thinking, content := s.feed(chunk.Message.Content)
		chunk.Message.Thinking += thinking
		chunk.Message.Content = content
	}
	if s.emit != nil {
		s.emit(chunk)
	}
}

// feed sorts a piece of text; text that may be the start of a tag is held until the next piece settles it.
func (s *thoughtSplit) feed(text string) (thinking, content string) {
	if s.passed {
		return "", text
	}
	s.held += text
	if !s.inside {
		rest := strings.TrimLeft(s.held, " \t\r\n")
		switch {
		case strings.HasPrefix(rest, thinkOpen):
			s.inside, s.held = true, rest[len(thinkOpen):]
		case strings.HasPrefix(thinkOpen, rest):
			return "", ""
		default:
			s.passed = true
			content, s.held = s.held, ""
			return "", content
		}
	}
	if before, after, found := strings.Cut(s.held, thinkClose); found {
		s.passed, s.held = true, ""
		return before, strings.TrimLeft(after, "\r\n")
	}
	keep := 0
	for n := min(len(thinkClose)-1, len(s.held)); n > 0 && keep == 0; n-- {
		if strings.HasSuffix(s.held, thinkClose[:n]) {
			keep = n
		}
	}
	thinking, s.held = s.held[:len(s.held)-keep], s.held[len(s.held)-keep:]
	return thinking, ""
}

// settle sends what is still held when the reply ends and sorts the whole reply the same way.
func (s *thoughtSplit) settle(result *ollama.Response) {
	if s.held != "" && s.emit != nil {
		piece := ollama.Response{}
		if s.inside {
			piece.Message.Thinking = s.held
		} else {
			piece.Message.Content = s.held
		}
		s.emit(piece)
	}
	if result.Message.Thinking != "" {
		return
	}
	result.Message.Thinking, result.Message.Content = splitThoughts(result.Message.Content)
}
