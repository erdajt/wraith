package store

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
)

// upgrade brings a conversation of the first format to the current one: the call an answer wrote into its text
// moves beside it, and the notice after it names the call it answers. anything unclear stays text.
func upgrade(v *session.Session) {
	for i := range v.Messages {
		m := &v.Messages[i]
		if m.Role != "assistant" || !strings.Contains(m.Content, "wraith-") {
			continue
		}
		text, call := contextual.Lift(m.Content)
		if call == nil {
			continue
		}
		call.ID = "call_v1_" + strconv.Itoa(i)
		m.Content, m.Call = text, call
		if i+1 < len(v.Messages) && v.Messages[i+1].Notice() {
			v.Messages[i+1].Call = &session.Call{ID: call.ID, Name: call.Name}
		}
	}
	v.Version = session.Format
}

// keepOriginal copies a saved conversation of another format aside before it is replaced. a copy is never written
// over with other bytes: a second one gets a number.
func (s Store) keepOriginal(id string) error {
	f, err := openStored(filepath.Join(s.Root, "sessions", id+".json.gz"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	if version, err := formatOf(f); err == nil && version == session.Format {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	for n := 1; ; n++ {
		name := id + ".json.gz"
		if n > 1 {
			name = fmt.Sprintf("%s-%d.json.gz", id, n)
		}
		target := filepath.Join(s.Root, "sessions", "v1", name)
		saved, err := os.ReadFile(target)
		if errors.Is(err, os.ErrNotExist) {
			return fsutil.Bytes(target, data)
		}
		if err != nil || bytes.Equal(saved, data) {
			return err
		}
	}
}

// formatOf reads the version of a saved conversation, which stands before its messages, without reading those.
func formatOf(f io.Reader) (int, error) {
	z, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer z.Close()

	decoder := json.NewDecoder(z)
	if _, err := decoder.Token(); err != nil {
		return 0, err
	}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return 0, err
		}
		if name == "version" {
			var version int
			err := decoder.Decode(&version)
			return version, err
		}
		var skipped json.RawMessage
		if err := decoder.Decode(&skipped); err != nil {
			return 0, err
		}
	}
	return 0, errors.New("invalid session format")
}
