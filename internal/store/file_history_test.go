package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
)

func capturedImage(data []byte) session.FileImage {
	digest := sha256.Sum256(data)
	return session.FileImage{Data: data, State: session.FileState{Exists: true, Mode: 0o640, Size: int64(len(data)), Hash: hex.EncodeToString(digest[:]), Device: 1, Inode: 2, Modified: 3, Changed: 4}}
}

func storedFileHistory() session.FileHistory {
	root, writer, generation, action := session.ID(), session.ID(), session.ID(), session.ID()
	intended := capturedImage([]byte("new text")).State
	intended.Device, intended.Inode, intended.Modified, intended.Changed = 0, 0, 0, 0
	empty := capturedImage(nil)
	return session.FileHistory{Version: 1, Root: root, Low: 5, Next: 8, Records: []session.FileCapture{
		{Sequence: 5, Group: 1, Writer: writer, Generation: generation, Action: action, Kind: "host", Path: "/project/a", Before: capturedImage([]byte{0xff, 0, '\n', 'x'}), Intended: &intended, Status: "pending"},
		{Sequence: 6, Group: 6, Writer: writer, Generation: generation, Action: action, Kind: "command", Path: "/project/b", Before: empty, After: &session.FileState{}, Status: "settled"},
		{Sequence: 7, Group: 1, Writer: writer, Generation: generation, Action: action, Kind: "command", Path: "/project/c", After: &empty.State, Status: "settled"},
	}}
}

func TestPrivateFileHistoryRoundTrip(t *testing.T) {
	s := Store{Root: t.TempDir()}
	history := storedFileHistory()
	if _, err := s.FileHistory(history.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing history: %v", err)
	}
	if err := s.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.FileHistoryContext(t.Context(), history.Root)
	if err != nil || !reflect.DeepEqual(loaded, history) {
		t.Fatalf("private history round trip: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.FileHistoryContext(ctx, history.Root); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled private history read: %v", err)
	}

	loaded.Records[0].Before.Data[0] = 'x'
	loaded.Records[0].Intended.Hash = "changed"
	loaded.Records[1].After.Exists = true
	loaded.Records[2].Status = "uncertain"
	again, err := s.FileHistory(history.Root)
	if err != nil || !reflect.DeepEqual(again, history) {
		t.Fatalf("loaded history retained mutable aliases: %v", err)
	}

	empty := session.FileHistory{Version: 1, Root: session.ID(), Low: 5, Next: 5}
	if err := s.SaveFileHistory(empty); err != nil {
		t.Fatal(err)
	}
	loaded, err = s.FileHistory(empty.Root)
	if err != nil || !reflect.DeepEqual(loaded, empty) {
		t.Fatalf("empty pruned history round trip: %v", err)
	}

	directory := filepath.Join(s.Root, "file-history")
	path := filepath.Join(directory, history.Root+".json.gz")
	for _, item := range []struct {
		path string
		mode os.FileMode
	}{{directory, 0o700}, {path, 0o600}} {
		info, err := os.Stat(item.path)
		if err != nil || info.Mode().Perm() != item.mode {
			t.Fatalf("private history mode: %v, %v", info, err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileHistory(history.Root); !errors.Is(err, gzip.ErrChecksum) {
		t.Fatalf("corrupt history: %v", err)
	}
}

func TestFileHistoryValidation(t *testing.T) {
	s := Store{Root: t.TempDir()}
	original := storedFileHistory()
	if err := s.SaveFileHistory(original); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, problem string
		change        func(*session.FileHistory)
	}{
		{"version", "format", func(h *session.FileHistory) { h.Version++ }},
		{"owner", "format", func(h *session.FileHistory) { h.Root = "../outside" }},
		{"sequence", "identity", func(h *session.FileHistory) { h.Records[1].Sequence++ }},
		{"group", "identity", func(h *session.FileHistory) { h.Records[0].Group = h.Next }},
		{"writer", "identity", func(h *session.FileHistory) { h.Records[0].Writer = "invalid" }},
		{"path", "path", func(h *session.FileHistory) { h.Records[0].Path = "/project/../a" }},
		{"path limit", "path", func(h *session.FileHistory) {
			h.Records[0].Path = "/" + strings.Repeat("x", session.MaxHistoryPathBytes)
		}},
		{"path encoding", "path", func(h *session.FileHistory) { h.Records[0].Path = "/\xff" }},
		{"mode", "before image", func(h *session.FileHistory) { h.Records[0].Before.State.Mode |= 0o1000 }},
		{"missing image", "before image", func(h *session.FileHistory) { h.Records[0].Before.State.Exists = false }},
		{"image digest", "digest", func(h *session.FileHistory) { h.Records[0].Before.Data[0] ^= 1 }},
		{"empty digest", "observed state", func(h *session.FileHistory) { h.Records[2].After.Hash = strings.Repeat("0", 64) }},
		{"kind", "kind", func(h *session.FileHistory) { h.Records[0].Kind = "unknown" }},
		{"status", "status", func(h *session.FileHistory) { h.Records[0].Status = "unknown" }},
		{"missing result", "no observed state", func(h *session.FileHistory) { h.Records[1].After = nil }},
		{"pending result", "unfinished", func(h *session.FileHistory) { h.Records[0].After = &session.FileState{} }},
		{"host result", "differs", func(h *session.FileHistory) {
			h.Records[0].Status, h.Records[0].After = "settled", &session.FileState{}
		}},
		{"file limit", "before image", func(h *session.FileHistory) {
			h.Records[0].Before = capturedImage(bytes.Repeat([]byte{'x'}, session.MaxHistoryFileBytes+1))
		}},
		{"record limit", "record count", func(h *session.FileHistory) {
			record := h.Records[2]
			h.Records = make([]session.FileCapture, session.MaxHistoryRecords+1)
			for i := range h.Records {
				record.Sequence, record.Group = h.Low+uint64(i), 1
				h.Records[i] = record
			}
			h.Next = h.Low + uint64(len(h.Records))
		}},
		{"image budget", "image budget", func(h *session.FileHistory) {
			record := h.Records[2]
			record.Before = capturedImage(bytes.Repeat([]byte{'x'}, session.MaxHistoryFileBytes))
			h.Records = nil
			for i := 0; i < session.MaxHistoryBytes/session.MaxHistoryFileBytes; i++ {
				record.Sequence, record.Group = h.Low+uint64(i), 1
				h.Records = append(h.Records, record)
			}
			record.Before = capturedImage([]byte{'x'})
			record.Sequence++
			h.Records = append(h.Records, record)
			h.Next = h.Low + uint64(len(h.Records))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := storedFileHistory()
			history.Root = original.Root
			tc.change(&history)
			if err := s.SaveFileHistory(history); err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("invalid history accepted or wrong rejection: %v", err)
			}
		})
	}
	loaded, err := s.FileHistory(original.Root)
	if err != nil || !reflect.DeepEqual(loaded, original) {
		t.Fatalf("invalid replacement changed stored history: %v", err)
	}

	path := filepath.Join(s.Root, "file-history", original.Root+".json.gz")
	original.Records[0].Status = "unknown"
	if err := compressed(path, original); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileHistory(original.Root); err == nil || !strings.Contains(err.Error(), "status") {
		t.Fatalf("invalid disk history accepted: %v", err)
	}
	original.Records[0].Status = "pending"
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	fields["restore_intent"] = true
	if err := compressed(path, fields); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileHistory(original.Root); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown history authority ignored: %v", err)
	}

	other := session.ID()
	if err := compressed(filepath.Join(s.Root, "file-history", other+".json.gz"), original); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileHistory(other); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong history owner accepted: %v", err)
	}
	for _, tc := range []struct {
		data    []byte
		problem string
	}{
		{append(encoded, []byte("\n{}")...), "trailing data"},
		{bytes.Replace(encoded, []byte("/project/a"), []byte("/project/\xff"), 1), "invalid utf-8"},
		{bytes.Replace(encoded, []byte("/project/a"), []byte(`/project/\ud800`), 1), "unpaired unicode surrogate"},
	} {
		if err := fsutil.Atomic(path, func(w io.Writer) error {
			z := gzip.NewWriter(w)
			if _, err := z.Write(tc.data); err != nil {
				_ = z.Close()
				return err
			}
			return z.Close()
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FileHistory(original.Root); err == nil || !strings.Contains(err.Error(), tc.problem) {
			t.Fatalf("malformed stored history: want %q, got %v", tc.problem, err)
		}
	}
}
