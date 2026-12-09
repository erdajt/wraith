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

type Message struct {
	Evidence *Evidence `json:"evidence,omitempty"`
	Role     string    `json:"role"`
	Content  string    `json:"content"`
	Thinking string    `json:"thinking,omitempty"`
	// Thought is how long the model thought before or between its words, in milliseconds, as the provider
	// reports it. a provider may report that the model thought and keep the text to itself.
	Thought     int64 `json:"thought_ms,omitempty"`
	Edited      bool  `json:"edited,omitempty"`
	Interrupted bool  `json:"interrupted,omitempty"`
	Automated   bool  `json:"-"`
	Call        *Call `json:"-"`
}

// Call is a native function call in a model request: the one an assistant message made or a tool message answers.
type Call struct {
	ID, Name  string
	Arguments json.RawMessage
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

type Session struct {
	RunReferences []string `json:"run_references,omitempty"`
	DeliveredRuns []string `json:"delivered_runs,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Directory     string   `json:"directory,omitempty"`
	SharedRuns    []string `json:"shared_runs,omitempty"`
	Version       int      `json:"version"`
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Named         bool     `json:"named,omitempty"`
	Model         string   `json:"model"`
	// OwnModel marks an agent whose model the user chose for it, so it keeps that model when it is woken.
	OwnModel bool      `json:"own_model,omitempty"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	Messages []Message `json:"messages"`
	Draft    string    `json:"draft,omitempty"`
	Summary  string    `json:"summary,omitempty"`
	Facts    []string  `json:"facts,omitempty"`
	Pins     []string  `json:"pins,omitempty"`
	Archives []string  `json:"archives,omitempty"`
	Declines int       `json:"declines"`
	Usage    Usage     `json:"usage"`
	// Parent names the session a conversation was started beside; such a conversation belongs to an extension, not to the session list.
	Parent string `json:"parent,omitempty"`
	// Label is the short name its owner gave it.
	Label string `json:"label,omitempty"`
	// Agents lists the conversations this one started, by the name each is spoken of.
	Agents []Agent `json:"agents,omitempty"`
}

// Agent names a conversation another one started. the name is unique among its siblings, so the assistant
// and the user can speak of an agent without an id.
type Agent struct {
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

	return Session{Directory: dir, Version: 1, ID: ID(), Title: "untitled", Model: model, Created: now, Updated: now}
}

// Clone copies the session and its mutable conversation state.
func (s Session) Clone() Session {
	s.RunReferences = append([]string(nil), s.RunReferences...)
	s.DeliveredRuns = append([]string(nil), s.DeliveredRuns...)
	s.SharedRuns = append([]string(nil), s.SharedRuns...)
	s.Messages = append([]Message(nil), s.Messages...)
	for i := range s.Messages {
		s.Messages[i].Evidence = s.Messages[i].Evidence.Clone()
	}

	s.Facts = append([]string(nil), s.Facts...)
	s.Pins = append([]string(nil), s.Pins...)
	s.Archives = append([]string(nil), s.Archives...)
	s.Agents = append([]Agent(nil), s.Agents...)
	return s
}
