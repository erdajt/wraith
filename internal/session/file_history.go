package session

import (
	"crypto/sha256"
	"fmt"
)

const (
	MaxHistoryBytes     = 32 << 20
	MaxHistoryRecords   = 512
	MaxHistoryFileBytes = 1 << 20
	MaxHistoryPathBytes = 4096
)

type FileCheckpoint struct {
	ID          string `json:"id"`
	Root        string `json:"root"`
	Boundary    uint64 `json:"boundary"`
	Unavailable string `json:"unavailable,omitempty"`
}

type FileHistory struct {
	Version int           `json:"version"`
	Root    string        `json:"root"`
	Next    uint64        `json:"next"`
	Low     uint64        `json:"low"`
	Records []FileCapture `json:"records"`
	Restore *FileRestore  `json:"restore,omitempty"`
}

type FileRestore struct {
	Action   string `json:"action"`
	First    uint64 `json:"first"`
	Count    int    `json:"count"`
	Applying uint64 `json:"applying,omitempty"`
}

type FileCapture struct {
	Sequence       uint64     `json:"sequence"`
	Group          uint64     `json:"group"`
	Writer         string     `json:"writer"`
	Generation     string     `json:"generation"`
	Action         string     `json:"action"`
	Kind           string     `json:"kind"`
	Path           string     `json:"path"`
	Before         FileImage  `json:"before"`
	Intended       *FileState `json:"intended,omitempty"`
	After          *FileState `json:"after,omitempty"`
	Status         string     `json:"status"`
	RestoreFrom    uint64     `json:"restore_from,omitempty"`
	RestoreThrough uint64     `json:"restore_through,omitempty"`
}

type FileImage struct {
	State FileState `json:"state"`
	Data  []byte    `json:"data,omitempty"`
}

type FileState struct {
	Exists   bool   `json:"exists"`
	Mode     uint32 `json:"mode,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Hash     string `json:"hash,omitempty"`
	Device   uint64 `json:"device,omitempty"`
	Inode    uint64 `json:"inode,omitempty"`
	Modified int64  `json:"modified,omitempty"`
	Changed  int64  `json:"changed,omitempty"`
}

// Token stands for one state of a file, so that a later one can be told from it.
func (s FileState) Token() string {
	if !s.Exists {
		return "missing"
	}
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%+v", s)))
}
