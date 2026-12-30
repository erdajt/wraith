package plugin

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/shell"
)

type WorkspaceQuery struct {
	Invocation             string
	ID, Owner, Lease, Kind string
	Options                WorkspaceOptions
}

type WorkspaceOptions struct {
	ID         string `json:"id"`
	Session    string `json:"session"`
	Buffer     string `json:"buffer"`
	Directory  string `json:"directory"`
	All        bool   `json:"all"`
	Cursor     string `json:"cursor"`
	Revision   string `json:"revision"`
	Field      string `json:"field"`
	Pattern    string `json:"pattern"`
	From       int64  `json:"from"`
	Limit      int    `json:"limit"`
	Index      int    `json:"index"`
	Before     int    `json:"before"`
	After      int    `json:"after"`
	Regex      bool   `json:"regex"`
	IgnoreCase bool   `json:"ignore_case"`
	Shared     bool   `json:"shared"`

	Command     string            `json:"command"`
	Shell       string            `json:"shell"`
	Environment map[string]string `json:"environment"`
	Title       string            `json:"title"`
	TimeoutMS   int64             `json:"timeout_ms"`
	ShareOutput bool              `json:"share_output"`
	Own         bool              `json:"own"`
	Data        json.RawMessage   `json:"data"`
	Writes      []string          `json:"writes"`

	Messages  []AskMessage `json:"messages"`
	Format    string       `json:"format"`
	MaxTokens int          `json:"max_tokens"`

	EditText
	Direct bool `json:"direct"`

	Shown string `json:"shown"`
	Wake  bool   `json:"wake"`
	Asked bool   `json:"asked"`
	Row
	Key string `json:"key"`
	Job string `json:"job"`

	Parent    string `json:"parent"`
	Copy      bool   `json:"copy"`
	Label     string `json:"label"`
	Notice    Notice `json:"notice"`
	Interrupt bool   `json:"interrupt"`
}

// Notice is a row wraith's own voice writes before the first prompt of a conversation: what the assistant reads, and
// what the user sees instead.
type Notice struct {
	Text  string `json:"text"`
	Shown string `json:"shown"`
}

// AskMessage is one message of what a package asks the model.
type AskMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// maxJobData bounds what a package writes down about a job: an event carries it for every job there is.
const maxJobData = 2 << 10

// maxJobWrites bounds the files of a job that can be put back.
const maxJobWrites = 16

// jobPrefix is the start of a job id, long enough to name one job of a conversation.
var (
	jobPrefix = regexp.MustCompile(`^[a-f0-9]{6,24}$`)
	jobID     = regexp.MustCompile(`^[a-f0-9]{24}$`)
	blockID   = regexp.MustCompile(`^\d{1,7}:\d{1,4}:[0-9a-f]{8}$`)
)

var workspaceFields = map[string]string{
	"sessions.list":     "session cursor limit directory",
	"sessions.get":      "id directory",
	"sessions.messages": "id revision from limit",
	"sessions.message":  "id revision index field from limit",
	"sessions.words":    "",
	"jobs.list":         "session directory all cursor limit",
	"jobs.get":          "id session all",
	"jobs.output":       "id session revision from pattern regex ignore_case before after limit shared",
	"jobs.stop":         "id session",
	"jobs.forget":       "id",
	"jobs.share":        "id",
	"jobs.start":        "command shell directory environment title timeout_ms share_output own data writes",
	"environment.list":  "",
	"terminals.list":    "",
	"terminals.text":    "buffer shared",
	"blocks.list":       "",
	"blocks.get":        "id",
	"model.ask":         "messages format max_tokens timeout_ms",
	"editor.open":       "text language buffer",
	"standins.fill":     "text language",
	"terminals.paste":   "buffer text direct",
	"files.restore":     "",

	"conversations.tell":   "session text shown detail facts wake asked key job",
	"conversations.create": "parent copy label notice text",
	"conversations.send":   "session text interrupt",
	"conversations.stop":   "session",
}

// Validate checks query bounds independently of the Lua caller before host work starts.
// a job named for a conversation may be given by the start of its id, which the host completes.
func (q WorkspaceQuery) Validate() error {
	if _, ok := workspaceFields[q.Kind]; !ok {
		return errors.New("unknown workspace query")
	}
	o := q.Options
	job := q.Kind == "jobs.get" || q.Kind == "jobs.output" || q.Kind == "jobs.stop" || q.Kind == "jobs.forget" || q.Kind == "jobs.share"
	if q.Kind == "blocks.get" {
		if !blockID.MatchString(o.ID) {
			return errors.New("a block is named by its id from blocks.list")
		}
		return nil
	}
	for _, id := range []string{o.ID, o.Session, o.Job, o.Parent} {
		if id != "" {
			if _, err := hex.DecodeString(id); err != nil || len(id) != 24 || strings.ToLower(id) != id {
				if job && o.Session != "" && id == o.ID && jobPrefix.MatchString(id) {
					continue
				}
				return errors.New("invalid session or command id")
			}
		}
	}
	if job && o.ID == "" {
		return errors.New("command id is required")
	}
	if o.Shared && o.Session == "" && q.Kind != "terminals.text" {
		return errors.New("shared output is read for a session")
	}
	if (q.Kind == "terminals.text" || q.Kind == "terminals.paste") && o.Buffer == "" || len(o.Buffer) > 256 {
		return errors.New("a terminal is named by its buffer id")
	}
	if q.Kind == "editor.open" && o.Buffer != "" && o.Text != "" {
		return errors.New("the editor opens a text or a buffer")
	}
	if q.Kind == "terminals.paste" && strings.TrimSpace(o.Text) == "" {
		return errors.New("there is no text to paste")
	}
	if q.Kind == "standins.fill" && o.Text == "" {
		return errors.New("there is no text to fill in")
	}
	if o.Session != "" && o.Directory != "" || o.All && (o.Session != "" || o.Directory != "") {
		return errors.New("choose a session, a directory or all")
	}
	if len(o.Directory) > 4096 || strings.ContainsRune(o.Directory, 0) || len(o.Cursor) > 256 || len(o.Revision) > 128 || len(o.Pattern) > 4096 {
		return errors.New("workspace query field exceeds its limit")
	}
	if o.From < 0 || o.From > 1<<53 || o.Index < 0 || o.Index > 1<<20 || o.Before < 0 || o.Before > 10 || o.After < 0 || o.After > 10 {
		return errors.New("invalid workspace query range")
	}
	if q.Kind == "jobs.start" {
		if err := o.startable(); err != nil {
			return err
		}
	}
	if q.Kind == "conversations.tell" {
		if err := o.tellable(); err != nil {
			return err
		}
	}
	if q.Kind == "conversations.create" || q.Kind == "conversations.send" || q.Kind == "conversations.stop" {
		if err := o.conversation(q.Kind); err != nil {
			return err
		}
	}
	if q.Kind == "model.ask" {
		if err := o.askable(); err != nil {
			return err
		}
	}
	if err := o.EditText.Validate(); err != nil {
		return err
	}
	maximum := 100
	if q.Kind == "jobs.output" {
		maximum = 200
	} else if q.Kind == "sessions.message" {
		maximum = 64 << 10
		if o.Revision == "" || o.Field != "" && o.Field != "content" && o.Field != "thinking" {
			return errors.New("message reads require a revision and content or thinking field")
		}
	}
	if o.Limit < 0 || o.Limit > maximum {
		return fmt.Errorf("query limit must be between 0 and %d", maximum)
	}
	return nil
}

// startable checks what a job is started with.
func (o WorkspaceOptions) startable() error {
	switch limit := (24 * time.Hour).Milliseconds(); {
	case strings.TrimSpace(o.Command) == "" || len(o.Command) > shell.MaxSource || strings.ContainsRune(o.Command, 0):
		return errors.New("a job needs a command below 128 kib without null bytes")
	case o.TimeoutMS < 0 || o.TimeoutMS > limit:
		return fmt.Errorf("timeout_ms must be between 0 and %d", limit)
	case len(o.Data) > maxJobData:
		return fmt.Errorf("the data of a job exceeds %d bytes", maxJobData)
	case len(o.Shell) > 4096 || len(o.Title) > 1024 || len(o.Environment) > 128:
		return errors.New("the shell, title or environment of a job exceeds its limit")
	case o.Own && (o.ShareOutput || len(o.Data) > 0 || len(o.Writes) > 0):
		return errors.New("a command of the user's own takes no share_output, data or writes")
	case len(o.Writes) > maxJobWrites:
		return fmt.Errorf("a job names at most %d files it writes", maxJobWrites)
	}
	for _, path := range o.Writes {
		if path == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
			return errors.New("invalid path of a file a job writes")
		}
	}
	for name, value := range o.Environment {
		if name == "" || strings.ContainsAny(name, "=\x00") || strings.ContainsRune(value, 0) || len(name)+len(value) > 32<<10 {
			return errors.New("invalid environment variable of a job: " + name)
		}
	}
	return nil
}

// ValidKey reports whether a package may name a message so, that is told once.
func ValidKey(key string) bool {
	return len(key) <= 128 && !strings.ContainsFunc(key, unicode.IsControl)
}

// tellable checks what a conversation is told.
func (o WorkspaceOptions) tellable() error {
	switch {
	case o.Session == "":
		return errors.New("name the session of the conversation")
	case strings.TrimSpace(o.Text) == "" || len(o.Text) > 256<<10 || len(o.Shown) > 4<<10:
		return errors.New("a conversation is told a text of at most 256 kib, and the user is shown at most 4 kib")
	case o.Asked && !o.Wake:
		return errors.New("a message the user asked for wakes the assistant: set wake as well")
	case (o.Key == "") == (o.Job == ""):
		return errors.New("give either a key of the package or the id of its job, so that nothing is told twice")
	case !ValidKey(o.Key):
		return errors.New("a key is one printable line of at most 128 bytes")
	}
	return o.Row.Validate()
}

// maxLabel is how long the name of a conversation may be.
const maxLabel = 40

// conversation checks what a conversation is started, prompted or stopped with.
func (o WorkspaceOptions) conversation(kind string) error {
	creates := kind == "conversations.create"
	switch {
	case !creates && o.Session == "":
		return errors.New("name the session of the conversation")
	case kind == "conversations.stop":
		return nil
	case strings.TrimSpace(o.Text) == "" || len(o.Text) > 256<<10:
		return errors.New("a prompt has text of at most 256 kib")
	case creates && (strings.TrimSpace(o.Label) == "" || utf8.RuneCountInString(o.Label) > maxLabel || strings.ContainsFunc(o.Label, unicode.IsControl)):
		return fmt.Errorf("a label is one printable line of at most %d characters", maxLabel)
	case len(o.Notice.Text) > 64<<10 || len(o.Notice.Shown) > 4<<10 || o.Notice.Text == "" && o.Notice.Shown != "":
		return errors.New("a notice has a text of at most 64 kib, and the user is shown at most 4 kib")
	}
	return nil
}

// askable checks what a package asks the model.
func (o WorkspaceOptions) askable() error {
	switch limit := (2 * time.Minute).Milliseconds(); {
	case len(o.Messages) == 0 || len(o.Messages) > 64:
		return errors.New("ask the model with 1 to 64 messages")
	case o.Messages[len(o.Messages)-1].Role != "user":
		return errors.New("the last message must be from the user")
	case o.Format != "" && o.Format != "json":
		return errors.New("the format is json or left out")
	case o.MaxTokens < 1 || o.MaxTokens > 4096:
		return errors.New("max_tokens must be between 1 and 4096")
	case o.TimeoutMS < 0 || o.TimeoutMS > limit:
		return fmt.Errorf("timeout_ms must be between 0 and %d", limit)
	}
	size := 0
	for i, m := range o.Messages {
		if m.Role != "user" && m.Role != "assistant" && (m.Role != "system" || i > 0) {
			return errors.New("a message is from the user or the assistant, and only the first one can be from the system")
		}
		if strings.TrimSpace(m.Content) == "" {
			return errors.New("a message needs text")
		}
		size += len(m.Content)
	}
	if size > 256<<10 {
		return errors.New("the messages exceed 256 kib")
	}
	return nil
}

// PackageOf is the name of the package behind an owner, its module when it was given none, and init.lua for the
// configuration.
func PackageOf(owner string) string {
	name, loaded := strings.CutPrefix(owner, "plugin:")
	if !loaded {
		return "init.lua"
	}
	return name[:strings.LastIndexByte(name, ':')]
}
