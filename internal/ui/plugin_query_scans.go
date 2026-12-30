package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// workspaceScan is the records a listing has not looked at yet, the last written first.
type workspaceScan struct {
	ids        []string
	runtime    *plugin.Runtime
	owner      string
	lease      string
	invocation string
	queryID    string
	filter     string
	expires    time.Time
	busy       bool
}

// a page of a listing is what can be read in scanTime, at most scanBytes of it once encoded.
const (
	scanTime  = 500 * time.Millisecond
	scanBytes = 160 << 10
)

type workspaceScanStore struct {
	mu      sync.Mutex
	entries map[string]*workspaceScan
	closed  bool
	reads   chan struct{}
}

type workspaceScanPage struct {
	Items    []any            `json:"items"`
	Errors   []map[string]any `json:"errors"`
	Next     string           `json:"next"`
	Complete bool             `json:"complete"`
	Examined int              `json:"examined"`
}

// page examines the records of a directory from the last written on, until it has as many items as were asked for or
// its time is over. which records there are is settled by the first page: one written later is not seen, one that is
// gone is passed over.
func (s *workspaceScanStore) page(ctx context.Context, runtime *plugin.Runtime, query plugin.WorkspaceQuery, directory, filter string, examine func(string) (any, error)) (workspaceScanPage, error) {
	page := workspaceScanPage{Items: []any{}, Errors: []map[string]any{}}
	ends := time.Now().Add(scanTime)
	var ids []string
	if query.Options.Cursor == "" {
		var err error
		if ids, err = recordsIn(directory); err != nil {
			return page, err
		}
	}

	s.mu.Lock()
	if s.entries == nil {
		s.entries = map[string]*workspaceScan{}
	}
	maps.DeleteFunc(s.entries, func(_ string, scan *workspaceScan) bool { return !scan.busy && time.Now().After(scan.expires) })
	token := query.Options.Cursor
	scan := s.entries[token]
	switch {
	case s.closed:
		s.mu.Unlock()
		return page, errors.New("workspace scans are closed")
	case token != "" && (scan == nil || scan.runtime != runtime || scan.owner != query.Owner || scan.lease != query.Lease || scan.invocation != query.Invocation || scan.filter != filter || scan.busy):
		s.mu.Unlock()
		return page, errors.New("stale, busy or expired workspace scan cursor")
	case token == "":
		if len(s.entries) >= 16 && !s.forgetIdle() {
			s.mu.Unlock()
			return page, errors.New("workspace scan capacity reached")
		}
		scan = &workspaceScan{ids: ids, runtime: runtime, owner: query.Owner, lease: query.Lease, invocation: query.Invocation, filter: filter}
		token = session.ID()
		s.entries[token] = scan
	}
	scan.queryID = query.ID
	scan.busy = true
	s.mu.Unlock()

	keep := false
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		live := s.entries[token] == scan
		delete(s.entries, token)
		if keep && live && !s.closed {
			scan.busy = false
			scan.expires = time.Now().Add(2 * time.Minute)
			s.entries[page.Next] = scan
		}
	}()

	limit, size := cmp.Or(query.Options.Limit, 40), 0
	for len(scan.ids) > 0 && len(page.Items) < limit && (page.Examined == 0 || time.Now().Before(ends)) {
		id := scan.ids[0]
		item, err := examine(id)
		if ctx.Err() != nil {
			return workspaceScanPage{}, ctx.Err()
		}
		if item != nil {
			encoded, _ := json.Marshal(item)
			if size += len(encoded); size > scanBytes && len(page.Items) > 0 {
				break
			}
			page.Items = append(page.Items, item)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			page.Errors = append(page.Errors, map[string]any{"id": id, "message": err.Error()})
		}
		scan.ids = scan.ids[1:]
		page.Examined++
	}
	if page.Complete = len(scan.ids) == 0; !page.Complete {
		page.Next = session.ID()
		keep = true
	}
	return page, nil
}

// forgetIdle gives up the listing nobody has gone on with for the longest time.
func (s *workspaceScanStore) forgetIdle() bool {
	idle := ""
	for token, scan := range s.entries {
		if !scan.busy && (idle == "" || scan.expires.Before(s.entries[idle].expires)) {
			idle = token
		}
	}
	delete(s.entries, idle)
	return idle != ""
}

// recordsIn names the records of a directory, the last written first.
func recordsIn(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	written := map[string]time.Time{}
	for _, entry := range entries {
		id, record := strings.CutSuffix(entry.Name(), ".json.gz")
		if info, err := entry.Info(); record && err == nil && info.Mode().IsRegular() {
			written[id] = info.ModTime()
		}
	}
	return slices.SortedFunc(maps.Keys(written), func(left, right string) int {
		return cmp.Or(written[right].Compare(written[left]), strings.Compare(left, right))
	}), nil
}

// reconcile forgets expired cursors and those of an owner that is gone, also while a page is read.
func (s *workspaceScanStore) reconcile(runtime *plugin.Runtime, closeAll bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if closeAll {
		s.closed = true
	}
	for token, scan := range s.entries {
		if closeAll || scan.runtime != runtime || !runtime.Surfaces().OwnerValid(scan.owner, scan.lease) || scan.invocation != "" && !runtime.InvocationValid(scan.invocation) || !scan.busy && time.Now().After(scan.expires) {
			delete(s.entries, token)
		}
	}
}

// readSource bounds source lifetimes through projection and supports cancellation while waiting.
func (s *workspaceScanStore) readSource(ctx context.Context, read func() error) error {
	s.mu.Lock()
	if s.reads == nil {
		s.reads = make(chan struct{}, 2)
	}
	slots := s.reads
	s.mu.Unlock()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
		if err := ctx.Err(); err != nil {
			return err
		}
		return read()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// cancel closes the continuation owned by the latest query without affecting a later consumer.
func (s *workspaceScanStore) cancel(runtime *plugin.Runtime, owner, lease, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, scan := range s.entries {
		if scan.runtime == runtime && scan.owner == owner && scan.lease == lease && scan.queryID == id {
			delete(s.entries, token)
		}
	}
}
