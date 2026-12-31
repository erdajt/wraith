package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/erdajt/wraith/internal/variables"
)

// InvocationBinding freezes one registered callback within its creator's lifetime.
type InvocationBinding struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Method   string `json:"method"`
	Owner    string `json:"owner"`
	Lease    string `json:"lease"`
	Callback string `json:"callback"`
	Revision uint64 `json:"revision"`
}

// InvocationRequest starts bound work with original data or a native completion query.
type InvocationRequest struct {
	Binding    InvocationBinding
	Data       json.RawMessage
	Timeout    time.Duration
	Completion *CommandCompletion
	// Values are the private values of the conversation the work is for, when it is for one.
	Values *variables.Snapshot
}

// InvocationDelivery distinguishes original requests from owner-only cleanup notices.
type InvocationDelivery uint8

const (
	InvocationCallback InvocationDelivery = iota
	InvocationCleanup
)

// InvocationStart asks the host to dispatch owned work with a fresh workspace snapshot.
type InvocationStart struct {
	ID         string
	Binding    InvocationBinding
	Data       json.RawMessage
	Delivery   InvocationDelivery
	Completion *CommandCompletion
}

// cloneInvocationStart detaches retained input from notices, captures and rollback snapshots.
func cloneInvocationStart(start InvocationStart) InvocationStart {
	start.Data = bytes.Clone(start.Data)
	if start.Completion != nil {
		completion := *start.Completion
		start.Completion = &completion
	}
	return start
}

// InvocationEvent contains one ordered stream delta or the final result.
type InvocationEvent struct {
	Sequence uint64
	Data     json.RawMessage
	Final    bool
	Error    string
	Unloaded bool // the package it was asked of is gone
}

// InvocationEffect publishes a reply only after the host accepts preceding operations.
type InvocationEffect struct {
	ID    string
	Kind  string
	Data  json.RawMessage
	Error string
}

// Invocation is a single-consumer handle; close releases queued and terminal payloads.
type Invocation struct {
	ID      string
	manager *invocationManager
}

type invocationRecord struct {
	context    context.Context
	binding    InvocationBinding
	data       json.RawMessage
	completion *CommandCompletion
	values     *variables.Snapshot
	cancel     context.CancelFunc
	stop       func() bool
	wake       chan struct{}
	queue      []InvocationEvent
	bytes      int
	sequence   uint64
	terminal   *InvocationEvent
	reason     string
	consumed   bool
	started    bool
	children   map[string]bool

	completionInvalidated bool
}

type invocationManager struct {
	mu             sync.Mutex
	dispatchOnce   sync.Once
	prefix         string
	serial         uint64
	closed         bool
	records        map[string]*invocationRecord
	starts         chan InvocationStart
	startQueue     []InvocationStart
	startWake      chan struct{}
	settled        chan struct{}
	stopped        chan struct{}
	cancelChildren func([]string)
}
