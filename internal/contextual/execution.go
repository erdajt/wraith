package contextual

import (
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/erdajt/wraith/internal/session"
)

const commandForm = `{"tool":"extension","name":"request_command","arguments":{"title":"three to six words naming the step","command":"the exact shell command","reason":"why this step is needed"}}`

type CommandRequest struct {
	Background bool   `json:"background,omitempty"`
	Notify     bool   `json:"notify,omitempty"`
	Command    string `json:"command"`
	Reason     string `json:"reason"`
	Title      string `json:"title,omitempty"`
}

// maxTitle bounds a title to what fits beside a command on one row.
const maxTitle = 60

var (
	slot        = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9_-]*>|\{\{\s*[A-Za-z_][A-Za-z0-9_-]*\s*\}\}`)
	stub        = regexp.MustCompile(`\b(?:YOUR_[A-Z_]+|REPLACE_ME|TARGET_IP_OR_HOST)\b`)
	placeholder = regexp.MustCompile(slot.String() + "|" + stub.String())
)

// unfilled reports whether a command still holds a template slot such as <target> or {{host}}.
// quoted text and here-document bodies are the command's own data, where a tag or a payload is literal.
func unfilled(command string) bool {
	if stub.MatchString(command) {
		return true
	}
	if strings.Contains(command, "<<") {
		return false
	}
	var bare strings.Builder
	quote := rune(0)
	escaped := false
	for _, char := range command {
		switch {
		case escaped:
			escaped = false
		case char == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if char == quote {
				quote = 0
			}
		case char == '\'' || char == '"':
			quote = char
			bare.WriteRune(' ')
		default:
			bare.WriteRune(char)
		}
	}
	return slot.MatchString(bare.String())
}

// RequestedCommand extracts one execution request, ignoring examples, incomplete sections and placeholders.
func RequestedCommand(content string) (*CommandRequest, error) {
	var request *CommandRequest
	for _, section := range commandSections(content, "wraith-run") {
		if !section.complete || section.suggestion {
			continue
		}

		if request != nil {
			return nil, errors.New("model requested multiple commands; ask for one step")
		}

		r, err := decodeRequest(section.text)
		if err != nil {
			return nil, err
		}
		request = r
	}

	if request != nil && unfilled(request.Command) {
		return nil, nil
	}
	return request, nil
}

// Command reads the command a call asks for.
func Command(call session.Call) (*CommandRequest, error) {
	request, err := decodeRequest(string(call.Arguments))
	if err == nil {
		request.Title = short(request.Title)
	}
	return request, err
}

// cutReference is a reference to a private value at the end of a text, where a cut may have shortened its name.
var cutReference = regexp.MustCompile(`wraith::[A-Z0-9_]*$`)

// short makes a title one line that fits on a row. it comes after private values are hidden, which it could cut in two,
// and leaves a reference out that it would cut: a shorter name is one nobody set.
func short(title string) string {
	line := []rune(strings.Join(strings.FieldsFunc(title, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }), " "))
	if len(line) > maxTitle {
		return cutReference.ReplaceAllString(string(line[:maxTitle-1]), "") + "…"
	}
	return string(line)
}

// decodeRequest validates command text and its required reason. a title is never a reason to refuse the command.
func decodeRequest(text string) (*CommandRequest, error) {
	var r CommandRequest
	if err := decodeObject(text, &r); err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.Command) == "" || strings.TrimSpace(r.Reason) == "" {
		return nil, errors.New("command request is empty or contains terminal controls")
	}
	for _, char := range r.Command + r.Reason {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return nil, errors.New("command request is empty or contains terminal controls")
		}
	}
	return &r, nil
}
