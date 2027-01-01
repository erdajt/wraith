package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Message is one turn of a conversation. Thought is set as the provider reports it, with or without Thinking:
// a provider may report that the model thought and keep the text to itself.
// Message is one message of a conversation. Shown is what the row of a notice says to the user where its
// content is worded for the model; the model is never sent it.
type Message struct {
	Checkpoint  *FileCheckpoint `json:"checkpoint,omitempty"`
	Evidence    *Evidence       `json:"evidence,omitempty"`
	Role        string          `json:"role"`
	Content     string          `json:"content"`
	Shown       string          `json:"shown,omitempty"`
	Thinking    string          `json:"thinking,omitempty"`
	Thought     int64           `json:"thought_ms,omitempty"`
	Edited      bool            `json:"edited,omitempty"`
	Interrupted bool            `json:"interrupted,omitempty"`
	Automated   bool            `json:"-"`
	Call        *Call           `json:"call,omitempty"`
}

// Call is one tool call: the one an answer made, or on the message after it the one it answers, which then has
// no arguments.
type Call struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Clone copies a call, or nothing.
func (c *Call) Clone() *Call {
	if c == nil {
		return nil
	}
	return &Call{ID: c.ID, Name: c.Name, Arguments: append(json.RawMessage(nil), c.Arguments...)}
}

// Notice reports whether the application wrote this message: a job receipt, result, decline or snapshot.
// sessions saved before the notice role stored such rows as user messages with evidence attached.
func (m Message) Notice() bool {
	return m.Role == "notice" || m.Role == "user" && m.Evidence != nil
}

// Frame wraps notice text for a model request, so it cannot be read as something the user typed.
// the text itself may not open or close the frame.
func Frame(text string) string {
	text = strings.NewReplacer("<wraith-notification", "&lt;wraith-notification", "</wraith-notification", "&lt;/wraith-notification").Replace(text)
	return "<wraith-notification>\nautomated event from wraith; the user did not write this.\n" + text + "\n</wraith-notification>"
}

// Speaker returns the role a message has in a model request, where a notice travels as user content.
func (m Message) Speaker() string {
	if m.Notice() {
		return "user"
	}
	return m.Role
}

type Usage struct {
	Prompt          int     `json:"prompt"`
	Output          int     `json:"output"`
	InputEstimate   int     `json:"input_estimate"`
	TokensPerSecond float64 `json:"tokens_per_second"`
}

// Format is the version a conversation is saved with: from 2 on a call is kept beside the text of its answer.
const Format = 2

// Session is a stored conversation. one with a Parent was started beside that session and belongs to an
// extension, not to the session list.
type Session struct {
	FileHistory   string    `json:"file_history,omitempty"`
	RunReferences []string  `json:"run_references,omitempty"`
	DeliveredRuns []string  `json:"delivered_runs,omitempty"`
	Provider      string    `json:"provider,omitempty"`
	Directory     string    `json:"directory,omitempty"`
	SharedRuns    []string  `json:"shared_runs,omitempty"`
	Version       int       `json:"version"`
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Named         bool      `json:"named,omitempty"`
	Model         string    `json:"model"`
	OwnModel      bool      `json:"own_model,omitempty"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	Messages      []Message `json:"messages"`
	Draft         string    `json:"draft,omitempty"`
	Summary       string    `json:"summary,omitempty"`
	Facts         []string  `json:"facts,omitempty"`
	Pins          []string  `json:"pins,omitempty"`
	Archives      []string  `json:"archives,omitempty"`
	Compactions   int       `json:"compactions,omitempty"`
	Declines      int       `json:"declines"`
	Usage         Usage     `json:"usage"`
	Parent        string    `json:"parent,omitempty"`
	Label         string    `json:"label,omitempty"`
	Children      []Child   `json:"agents,omitempty"`
	Run           *Run      `json:"run,omitempty"`
}

// Run is the last work a package gave a conversation. Reason is replied, ended, failed or stopped once it is over.
type Run struct {
	By     string `json:"by"`
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Child names a conversation another one started, so the assistant and the user can speak of it without an id.
type Child struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ID returns a random 24-character hexadecimal identifier.
func ID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// New creates an empty session for model with a new id and timestamps.
func New(model string) Session {
	now := time.Now().UTC()
	dir, _ := os.Getwd()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}

	return Session{Directory: dir, Version: Format, ID: ID(), Title: "untitled", Model: model, Created: now, Updated: now}
}

// Empty reports whether nothing was said or kept in a conversation, so there is nothing to come back to.
func (s Session) Empty() bool {
	return len(s.Messages) == 0 && s.Summary == "" && s.Draft == "" && len(s.Pins) == 0 && len(s.Children) == 0 && s.Parent == ""
}

// Add appends messages to the conversation. a notice of the application answers the call of the last answer, if that
// has no answer yet: news that arrived in between does not take its place.
func (s *Session) Add(messages ...Message) {
	for _, m := range messages {
		if m.Notice() && m.Call == nil {
			m.Call = s.open()
		}
		s.Messages = append(s.Messages, m)
	}
}

// open is the call of the last answer while it has none itself.
func (s *Session) open() *Call {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m.Notice() && m.Call == nil {
			continue
		}
		if m.Role == "assistant" && m.Call != nil {
			return &Call{ID: m.Call.ID, Name: m.Call.Name}
		}
		break
	}
	return nil
}

// Share appends news that answers no call, wherever it lands: what the user gave the model of their own accord, or
// the end of a job while a call is out.
func (s *Session) Share(m Message) {
	s.Messages = append(s.Messages, m)
}

// Answer appends what a call came to, under its id. a call that has its answer, or is not part of the conversation
// any more, takes no other: what is appended then is news.
func (s *Session) Answer(call Call, m Message) {
	for i := len(s.Messages) - 1; i >= 0 && call.ID != ""; i-- {
		if told := s.Messages[i]; told.Call != nil && told.Call.ID == call.ID {
			if told.Role == "assistant" {
				m.Call = &Call{ID: call.ID, Name: call.Name}
			}
			break
		}
	}
	s.Share(m)
}

// Clone copies the session and its mutable conversation state.
func (s Session) Clone() Session {
	s.RunReferences = append([]string(nil), s.RunReferences...)
	s.DeliveredRuns = append([]string(nil), s.DeliveredRuns...)
	s.SharedRuns = append([]string(nil), s.SharedRuns...)
	if s.Run != nil {
		run := *s.Run
		s.Run = &run
	}
	s.Messages = append([]Message(nil), s.Messages...)
	for i := range s.Messages {
		s.Messages[i].Evidence = s.Messages[i].Evidence.Clone()
		s.Messages[i].Call = s.Messages[i].Call.Clone()
		if checkpoint := s.Messages[i].Checkpoint; checkpoint != nil {
			copy := *checkpoint
			s.Messages[i].Checkpoint = &copy
		}
	}

	s.Facts = append([]string(nil), s.Facts...)
	s.Pins = append([]string(nil), s.Pins...)
	s.Archives = append([]string(nil), s.Archives...)
	s.Children = append([]Child(nil), s.Children...)
	return s
}
