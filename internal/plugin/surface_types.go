package plugin

import (
	"encoding/json"

	"github.com/erdajt/wraith/internal/keymap"
)

// SurfacePosition uses zero-based line and rune columns.
type SurfacePosition struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// SurfaceStyle selects theme colors or explicit colors without terminal escape sequences.
type SurfaceStyle struct {
	Foreground string `json:"foreground,omitempty"`
	Background string `json:"background,omitempty"`
	Bold       bool   `json:"bold,omitempty"`
	Italic     bool   `json:"italic,omitempty"`
	Underline  bool   `json:"underline,omitempty"`
}

// SurfaceSpan styles a half-open range of rune positions.
type SurfaceSpan struct {
	Start SurfacePosition `json:"start"`
	End   SurfacePosition `json:"end"`
	Style SurfaceStyle    `json:"style"`
}

// SurfaceTerminal makes a buffer a shell the host runs: its views show the shell's screen and it takes no text.
type SurfaceTerminal struct {
	Command    []string `json:"command,omitempty"`
	Directory  string   `json:"directory,omitempty"`
	Scrollback int      `json:"scrollback,omitempty"`
}

// SurfaceBuffer contains detached canonical text shared by independent views.
type SurfaceBuffer struct {
	Terminal     *SurfaceTerminal `json:"terminal,omitempty"`
	Job          string           `json:"job,omitempty"`
	Projection   string           `json:"projection,omitempty"`
	Truncated    bool             `json:"truncated,omitempty"`
	ID           string           `json:"id"`
	Owner        string           `json:"owner"`
	Name         string           `json:"name"`
	Revision     uint64           `json:"revision"`
	Editable     bool             `json:"editable"`
	Lines        []string         `json:"lines"`
	Spans        []SurfaceSpan    `json:"spans"`
	Keymaps      []keymap.Binding `json:"keymaps"`
	TextRevision uint64           `json:"text_revision"`
}

// SurfaceWindow describes an owned view; cursor coordinates remain independent of other views.
type SurfaceWindow struct {
	Mode        string          `json:"mode"`
	ID          string          `json:"id"`
	Owner       string          `json:"owner"`
	BufferID    string          `json:"buffer_id"`
	Revision    uint64          `json:"revision"`
	Kind        string          `json:"kind"`
	Position    string          `json:"position,omitempty"`
	RelativeTo  string          `json:"relative_to,omitempty"`
	Title       string          `json:"title,omitempty"`
	Width       int             `json:"width,omitempty"`
	Height      int             `json:"height,omitempty"`
	Row         int             `json:"row,omitempty"`
	Column      int             `json:"column,omitempty"`
	WidthRatio  float64         `json:"width_ratio,omitempty"`
	HeightRatio float64         `json:"height_ratio,omitempty"`
	Area        string          `json:"area,omitempty"`
	Focus       bool            `json:"focus,omitempty"`
	Follow      bool            `json:"follow,omitempty"`
	Cursor      SurfacePosition `json:"cursor"`
}

type SurfaceLink struct {
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Action   string `json:"action"`
	Argument string `json:"argument,omitempty"`
}

// SurfaceRegion places a bounded text frame beneath interactive dialogs.
type SurfaceRegion struct {
	ID       string        `json:"id"`
	Owner    string        `json:"owner"`
	Slot     string        `json:"slot"`
	Revision uint64        `json:"revision"`
	Order    uint64        `json:"order"`
	Width    int           `json:"width,omitempty"`
	Height   int           `json:"height,omitempty"`
	Row      int           `json:"row,omitempty"`
	Column   int           `json:"column,omitempty"`
	Lines    []string      `json:"lines"`
	Spans    []SurfaceSpan `json:"spans"`
	Links    []SurfaceLink `json:"links"`
}

// SurfaceMutation carries an edit and the lease of its caller. Latest applies it to the current revision, for a caller
// that may have seen an older one; of a window it changes only the Options named. Turn is its place among the changes
// callbacks sent.
type SurfaceMutation struct {
	TargetOwner string          `json:"target_owner,omitempty"`
	Operation   string          `json:"operation"`
	ID          string          `json:"id"`
	Owner       string          `json:"owner"`
	Lease       string          `json:"lease"`
	Expected    uint64          `json:"expected"`
	Latest      bool            `json:"latest,omitempty"`
	Buffer      *SurfaceBuffer  `json:"buffer,omitempty"`
	Window      *SurfaceWindow  `json:"window,omitempty"`
	Options     json.RawMessage `json:"options,omitempty"`
	Region      *SurfaceRegion  `json:"region,omitempty"`
	Start       int             `json:"start,omitempty"`
	End         int             `json:"end,omitempty"`
	Lines       []string        `json:"lines,omitempty"`
	Spans       []SurfaceSpan   `json:"spans"`
	Binding     *keymap.Binding `json:"binding,omitempty"`
	Turn        uint64          `json:"-"`
}

// SurfaceDelta reports committed changes for the UI cache without executing renderer callbacks.
type SurfaceDelta struct {
	ChangedBuffers []SurfaceBuffer
	ChangedWindows []SurfaceWindow
	Operation      string
	Buffer         *SurfaceBuffer
	Window         *SurfaceWindow
	Region         *SurfaceRegion
	RemovedBuffers []string
	RemovedWindows []string
	RemovedRegions []string
}

type SurfaceBufferInfo struct {
	Terminal     bool   `json:"terminal,omitempty"`
	Job          string `json:"job,omitempty"`
	Projection   string `json:"projection,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
	ID           string `json:"id"`
	Owner        string `json:"owner"`
	Name         string `json:"name"`
	Revision     uint64 `json:"revision"`
	Editable     bool   `json:"editable"`
	LineCount    int    `json:"line_count"`
	ByteCount    int    `json:"byte_count"`
	TextRevision uint64 `json:"text_revision"`
}

// SurfaceIndex lists bounded live resources without serializing full buffer contents.
type SurfaceIndex struct {
	Buffers []SurfaceBufferInfo `json:"buffers"`
	Windows []SurfaceWindow     `json:"windows"`
	Regions []SurfaceRegionInfo `json:"regions"`
}

// SurfaceBufferPage carries a detached bounded line window and its observed revision.
type SurfaceBufferPage struct {
	SurfaceBufferInfo
	Start int      `json:"start"`
	Lines []string `json:"lines"`
	Next  int      `json:"next"`
}

type SurfaceRegionInfo struct {
	ID        string `json:"id"`
	Owner     string `json:"owner"`
	Slot      string `json:"slot"`
	Revision  uint64 `json:"revision"`
	Order     uint64 `json:"order"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Row       int    `json:"row"`
	Column    int    `json:"column"`
	LineCount int    `json:"line_count"`
}
