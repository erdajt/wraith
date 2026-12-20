package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/jsontext"
	"github.com/erdajt/wraith/internal/session"
)

var validFileHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

// FileHistory loads private captures independently of conversation snapshots.
func (s Store) FileHistory(root string) (session.FileHistory, error) {
	return s.FileHistoryContext(context.Background(), root)
}

// FileHistoryContext cancels private reads without admitting partially validated captures.
func (s Store) FileHistoryContext(ctx context.Context, root string) (session.FileHistory, error) {
	var history session.FileHistory
	if err := ctx.Err(); err != nil {
		return history, err
	}
	if !validID.MatchString(root) {
		return history, errors.New("invalid file history root")
	}
	data, err := readCompressed(ctx, filepath.Join(s.Root, "file-history", root+".json.gz"), maxSession)
	if err != nil {
		return history, err
	}
	if err := jsontext.CheckStrings(data); err != nil {
		return history, err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&history); err != nil {
		return history, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return history, errors.New("file history has trailing data")
	}
	if history.Root != root {
		return history, errors.New("file history root does not match file")
	}
	if err := validateFileHistory(history); err != nil {
		return history, err
	}
	return history, ctx.Err()
}

// SaveFileHistory validates and atomically replaces one fixed root's captures.
func (s Store) SaveFileHistory(history session.FileHistory) error {
	if err := validateFileHistory(history); err != nil {
		return err
	}
	return compressed(filepath.Join(s.Root, "file-history", history.Root+".json.gz"), history)
}

// validateFileHistory keeps persisted captures bounded and their sequence complete.
func validateFileHistory(history session.FileHistory) error {
	if history.Version != 1 || !validID.MatchString(history.Root) || history.Low == 0 || history.Next < history.Low || history.Next == math.MaxUint64 {
		return errors.New("invalid file history format")
	}
	if len(history.Records) > session.MaxHistoryRecords || history.Next-history.Low != uint64(len(history.Records)) {
		return errors.New("invalid file history record count")
	}

	var total int
	for i, record := range history.Records {
		if record.Sequence != history.Low+uint64(i) || record.Group == 0 || record.Group > record.Sequence || !validID.MatchString(record.Writer) || !validID.MatchString(record.Generation) || !validID.MatchString(record.Action) {
			return errors.New("invalid file history record identity")
		}
		if len(record.Path) > session.MaxHistoryPathBytes || !utf8.ValidString(record.Path) || strings.ContainsRune(record.Path, 0) || !filepath.IsAbs(record.Path) || filepath.Clean(record.Path) != record.Path {
			return errors.New("invalid file history path")
		}
		if !validFileState(record.Before.State) || int64(len(record.Before.Data)) != record.Before.State.Size {
			return errors.New("invalid file history before image")
		}
		if record.Before.State.Exists {
			digest := sha256.Sum256(record.Before.Data)
			if hex.EncodeToString(digest[:]) != record.Before.State.Hash {
				return errors.New("file history before image does not match its digest")
			}
		}
		total += len(record.Before.Data)
		if total > session.MaxHistoryBytes {
			return errors.New("file history exceeds image budget")
		}

		switch record.Kind {
		case "host":
			intended := record.Intended
			if intended == nil || !intended.Exists || !validFileState(*intended) || intended.Device != 0 || intended.Inode != 0 || intended.Modified != 0 || intended.Changed != 0 {
				return errors.New("invalid file history intended state")
			}
		case "command":
			if record.Intended != nil {
				return errors.New("command file history has an intended state")
			}
		default:
			return errors.New("invalid file history capture kind")
		}
		if record.After != nil && !validFileState(*record.After) {
			return errors.New("invalid file history observed state")
		}

		switch record.Status {
		case "pending", "cancelled":
			if record.After != nil {
				return errors.New("unfinished file history has an observed state")
			}
		case "settled":
			if record.After == nil {
				return errors.New("settled file history has no observed state")
			}
			if intended := record.Intended; intended != nil && (intended.Exists != record.After.Exists || intended.Hash != record.After.Hash || intended.Size != record.After.Size || intended.Mode != record.After.Mode) {
				return errors.New("settled file history differs from its intended state")
			}
		case "uncertain", "invalidated":
		default:
			return errors.New("invalid file history capture status")
		}
	}
	return nil
}

// validFileState distinguishes a known absent file from a bounded regular file observation.
func validFileState(state session.FileState) bool {
	if !state.Exists {
		return state == (session.FileState{})
	}
	if state.Mode&^0o777 != 0 || state.Size < 0 || state.Size > session.MaxHistoryFileBytes || !validFileHash.MatchString(state.Hash) {
		return false
	}
	if state.Size == 0 {
		empty := sha256.Sum256(nil)
		return state.Hash == hex.EncodeToString(empty[:])
	}
	return true
}
