package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"os"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// SurfaceImage is a small picture an extension places in its text. the terminal holds the picture; the text holds
// cells that stand for it.
type SurfaceImage struct {
	ID      int    `json:"id"`
	Data    string `json:"data"`
	Columns int    `json:"columns"`
	Rows    int    `json:"rows"`
}

// placeholder is the character a terminal replaces with a cell of a picture, and marks are the diacritics that
// say which row and column of the picture the cell is, as the kitty graphics protocol numbers them.
const placeholder = '\U0010EEEE'

var marks = []rune{0x0305, 0x030D, 0x030E, 0x0310, 0x0312, 0x033D, 0x033E, 0x033F}

// PicturesShown reports whether the terminal draws pictures placed by unicode placeholders. WRAITH_IMAGES says so
// for a terminal wraith does not know, or keeps pictures off in one it does.
func PicturesShown() bool {
	switch os.Getenv("WRAITH_IMAGES") {
	case "1", "true":
		return true
	case "0", "false":
		return false
	}
	if os.Getenv("TMUX") != "" {
		return false
	}
	return os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("TERM") == "xterm-kitty" || os.Getenv("TERM") == "xterm-ghostty" || os.Getenv("TERM_PROGRAM") == "ghostty"
}

// Foreground is the colour a picture's cells are drawn in: the terminal reads the picture's id from it.
func (i SurfaceImage) Foreground() string { return fmt.Sprintf("#%06x", i.ID) }

// Lines are the rows of cells that stand for the picture in text.
func (i SurfaceImage) Lines() []string {
	lines := make([]string, i.Rows)
	for row := range lines {
		var line strings.Builder
		for column := range i.Columns {
			line.WriteRune(placeholder)
			line.WriteRune(marks[row])
			line.WriteRune(marks[column])
		}
		lines[row] = line.String()
	}
	return lines
}

// Transmission is what the terminal is sent to hold the picture: the png in chunks, a virtual placement of the
// given cells, and no reply asked for.
func (i SurfaceImage) Transmission() string {
	var out strings.Builder
	data := i.Data
	for first := true; first || data != ""; first = false {
		chunk := data[:min(len(data), 4096)]
		data = data[len(chunk):]
		more := 0
		if data != "" {
			more = 1
		}
		if first {
			fmt.Fprintf(&out, "\x1b_Gq=2,f=100,a=T,U=1,i=%d,c=%d,r=%d,m=%d;%s\x1b\\", i.ID, i.Columns, i.Rows, more, chunk)
		} else {
			fmt.Fprintf(&out, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	return out.String()
}

// image keeps one picture and gives it an id. the same picture at the same size is kept once.
// ids start away from zero, which the protocol keeps for itself, and from the colours a theme is likely to use.
func (s *SurfaceStore) image(data string, columns, rows int) (SurfaceImage, error) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) > 64<<10 {
		return SurfaceImage{}, errors.New("an image is base64 of a png of at most 64 kib")
	}
	if configuration, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil || configuration.Width > 1024 || configuration.Height > 1024 {
		return SurfaceImage{}, errors.New("an image is a png of at most 1024 by 1024")
	}
	if columns < 1 || columns > len(marks) || rows < 1 || rows > len(marks) {
		return SurfaceImage{}, fmt.Errorf("an image takes 1 to %d columns and rows", len(marks))
	}
	key := fmt.Sprintf("%x:%d:%d", sha256.Sum256(raw), columns, rows)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.images == nil {
		s.images = map[string]SurfaceImage{}
	}
	if kept, ok := s.images[key]; ok {
		return kept, nil
	}
	if len(s.images) >= 32 {
		return SurfaceImage{}, errors.New("image limit reached")
	}
	kept := SurfaceImage{ID: 0x570a00 + len(s.images) + 1, Data: base64.StdEncoding.EncodeToString(raw), Columns: columns, Rows: rows}
	s.images[key] = kept
	return kept, nil
}

// Images lists the pictures extensions have placed, for the host to hand to the terminal.
func (s *SurfaceStore) Images() []SurfaceImage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	images := make([]SurfaceImage, 0, len(s.images))
	for _, kept := range s.images {
		images = append(images, kept)
	}
	return images
}

// installImages lets an extension place a small picture in its text where the terminal draws pictures.
// where it draws none, create returns nil and the caller draws a glyph in its place.
func (e *engine) installImages(api *lua.LTable) {
	L := e.L
	table := L.NewTable()
	table.RawSetString("create", L.NewFunction(func(L *lua.LState) int {
		options := L.CheckTable(1)
		data, _ := options.RawGetString("data").(lua.LString)
		columns, _ := options.RawGetString("columns").(lua.LNumber)
		rows, _ := options.RawGetString("rows").(lua.LNumber)
		if rows == 0 {
			rows = 1
		}
		if !PicturesShown() {
			L.Push(lua.LNil)
			return 1
		}
		kept, err := e.surfaces.image(string(data), int(columns), int(rows))
		if err != nil {
			L.RaiseError("images.create: %v", err)
		}
		lines := L.NewTable()
		for _, line := range kept.Lines() {
			lines.Append(lua.LString(line))
		}
		result := L.NewTable()
		result.RawSetString("id", lua.LNumber(kept.ID))
		result.RawSetString("text", lines.RawGetInt(1))
		result.RawSetString("lines", lines)
		result.RawSetString("foreground", lua.LString(kept.Foreground()))
		L.Push(result)
		return 1
	}))
	api.RawSetString("images", table)
}
