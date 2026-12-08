package runner

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

type Job struct {
	Record Record
	Err    error
}

type jobState struct {
	Job
	cancel  context.CancelCauseFunc
	capture capture
}

// stopCause names who ended a job; it travels as the cancellation cause so the saved record can state it.
type stopCause string

func (c stopCause) Error() string { return "stopped by " + string(c) }

type Manager struct {
	mu      sync.Mutex
	jobs    map[string]*jobState
	history History
	maxJobs int
	closed  bool
	workers sync.WaitGroup
	Updates chan struct{}
}

// NewManager creates a background job manager with a bounded active-job count.
func NewManager(history History, maxJobs int) *Manager {
	return &Manager{history: history, maxJobs: max(1, maxJobs), jobs: map[string]*jobState{}, Updates: make(chan struct{}, 1)}
}

// Start persists a starting record and launches a background command with a timeout.
func (m *Manager) Start(ctx context.Context, record Record, timeout time.Duration) error {
	return m.start(ctx, record, timeout, m.history.execute)
}

// StartTask tracks a cooperative extension operation with the same output and cancellation lifecycle as shell jobs.
func (m *Manager) StartTask(ctx context.Context, record Record, timeout time.Duration, task func(context.Context, io.Writer) error) error {
	if task == nil {
		return errors.New("job task is required")
	}
	return m.start(ctx, record, timeout, func(ctx context.Context, record Record, live *liveRun, emit func(string), started func()) (Record, error) {
		return m.history.executeTask(ctx, record, live, emit, started, task)
	})
}

// start reserves durable job identity before dispatching either shell or extension work.
func (m *Manager) start(ctx context.Context, record Record, timeout time.Duration, execute func(context.Context, Record, *liveRun, func(string), func()) (Record, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return errors.New("command manager is closed")
	}

	active := 0
	for _, job := range m.jobs {
		if job.cancel != nil && !job.Record.Delegated {
			active++
		}
	}
	if !record.Delegated && active >= m.maxJobs || len(m.jobs) >= 128 {
		return errors.New("command job limit reached")
	}
	if _, exists := m.jobs[record.ID]; exists {
		return errors.New("command id already exists")
	}

	if strings.TrimSpace(record.Command) == "" || strings.ContainsRune(record.Command, 0) {
		return errors.New("command is empty or contains a null byte")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if timeout <= 0 {
		return errors.New("command timeout must be positive")
	}

	record.Environment = slices.Clone(record.Environment)
	record, live, err := m.history.prepare(record)
	if err != nil {
		return err
	}

	timed, expire := context.WithTimeout(ctx, timeout)
	child, cancel := context.WithCancelCause(timed)
	job := &jobState{Job: Job{Record: record}, cancel: cancel, capture: capture{limit: record.CaptureLimit, tailLimit: record.TailLimit}}
	m.jobs[record.ID] = job
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer expire()
		defer cancel(nil)

		result, err := execute(child, record, live, func(output string) {
			m.mu.Lock()
			_, _ = job.capture.Write([]byte(output))
			job.Record.Output = job.capture.text.String()
			job.Record.Tail = job.capture.tail
			job.Record.Observed = job.capture.observed
			job.Record.TailOffset = job.capture.observed - int64(len(job.capture.tail))
			job.Record.TailLine = job.capture.tailLine + 1
			job.Record.Truncated = job.capture.truncated
			m.mu.Unlock()
			m.notify()
		}, func() {
			m.mu.Lock()
			job.Record.Status = "running"
			m.mu.Unlock()
			m.notify()
		})
		m.mu.Lock()
		job.Record, job.Err, job.cancel = result, err, nil
		m.mu.Unlock()
		m.notify()
	}()
	return nil
}

// Snapshot copies current job records without exposing their environment assignments.
func (m *Manager) Snapshot() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Job, 0, len(m.jobs))
	for _, job := range m.jobs {
		copy := job.Job
		copy.Record.Environment = nil
		out = append(out, copy)
	}
	return out
}

// Stop requests cancellation on behalf of cause (user or model) and reports whether the job was still active.
// the saved record names the cause only when the stop is what ended the job.
func (m *Manager) Stop(id, cause string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	job := m.jobs[id]
	if job == nil || job.cancel == nil {
		return false
	}
	job.cancel(stopCause(cause))
	return true
}

// CancelTurn stops, on behalf of cause, the agent requests a turn is still waiting on.
// a job the turn no longer waits on runs in the background until it is stopped by name, and a delegated task outlives its turn.
func (m *Manager) CancelTurn(session, generation, cause string, waited func(id string) bool) {
	if generation == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, job := range m.jobs {
		if job.Record.AgentRequested && !job.Record.Delegated && job.Record.Session == session && job.Record.Generation == generation && job.cancel != nil && waited(job.Record.ID) {
			job.cancel(stopCause(cause))
		}
	}
}

// CancelSession stops every job a conversation's assistant started, whichever turn asked for it.
func (m *Manager) CancelSession(session, cause string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, job := range m.jobs {
		if job.Record.AgentRequested && job.Record.Session == session && job.cancel != nil {
			job.cancel(stopCause(cause))
		}
	}
}

// Forget removes a finished job from memory only when persistence succeeded.
func (m *Manager) Forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job := m.jobs[id]; job != nil && job.cancel == nil && job.Err == nil {
		delete(m.jobs, id)
	}
}

// Close rejects new jobs, cancels active jobs and waits for their workers.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, job := range m.jobs {
		if job.cancel != nil {
			job.cancel(stopCause("quit"))
		}
	}
	m.mu.Unlock()
	m.workers.Wait()
}

// notify queues an update signal without blocking when one is already pending.
func (m *Manager) notify() {
	select {
	case m.Updates <- struct{}{}:
	default:
	}
}

// SetLimit updates the active-job limit without cancelling existing jobs.
func (m *Manager) SetLimit(limit int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxJobs = max(1, limit)
}
