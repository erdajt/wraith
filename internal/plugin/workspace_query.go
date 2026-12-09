package plugin

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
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
}

// jobPrefix is the start of a job id, long enough to name one job of a conversation.
var jobPrefix = regexp.MustCompile(`^[a-f0-9]{6,24}$`)

var workspaceFields = map[string]string{
	"sessions.list":     "session cursor limit directory",
	"sessions.get":      "id directory",
	"sessions.messages": "id revision from limit",
	"sessions.message":  "id revision index field from limit",
	"jobs.list":         "session directory cursor limit",
	"jobs.get":          "id session",
	"jobs.output":       "id session revision from pattern regex ignore_case before after limit",
	"jobs.stop":         "id session",
	"environment.list":  "",
	"terminals.list":    "",
	"terminals.text":    "buffer",
	"blocks.list":       "",
}

// Validate checks query bounds independently of the Lua caller before host work starts.
func (q WorkspaceQuery) Validate() error {
	if _, ok := workspaceFields[q.Kind]; !ok {
		return errors.New("unknown workspace query")
	}
	o := q.Options
	job := q.Kind == "jobs.get" || q.Kind == "jobs.output" || q.Kind == "jobs.stop"
	for _, id := range []string{o.ID, o.Session} {
		if id != "" {
			if _, err := hex.DecodeString(id); err != nil || len(id) != 24 || strings.ToLower(id) != id {
				// a job named for a conversation may be given by the start of its id, which the host completes.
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
	if (q.Kind == "terminals.text") != (o.Buffer != "") || len(o.Buffer) > 256 {
		return errors.New("a terminal's text is read by its buffer id")
	}
	if o.Session != "" && o.Directory != "" {
		return errors.New("choose session or directory scope")
	}
	if len(o.Directory) > 4096 || strings.ContainsRune(o.Directory, 0) || len(o.Cursor) > 256 || len(o.Revision) > 128 || len(o.Pattern) > 4096 {
		return errors.New("workspace query field exceeds its limit")
	}
	if o.From < 0 || o.From > 1<<53 || o.Index < 0 || o.Index > 1<<20 || o.Before < 0 || o.Before > 10 || o.After < 0 || o.After > 10 {
		return errors.New("invalid workspace query range")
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
