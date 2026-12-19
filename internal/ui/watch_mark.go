package ui

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"image"
	stdcolor "image/color"
	"image/png"
	"strconv"
	"strings"

	"github.com/erdajt/wraith/internal/plugin"
)

//go:embed watch.png
var watchPNG []byte

var watch = markSheet(watchPNG)
var watchFrames = [...]int{0, 0, 0, 0, 0, 0, 1, 2, 3, 3, 3, 3, 3, 4, 0, 0, 0, 0, 0, 5, 6, 7, 7, 8, 9, 10, 11, 7, 12, 13, 0, 0}
var watchText = [...]string{"⢔▮⢢", "⢔▮⢢", "⢔⡇⢢", "⢔⡇⢢", "⢔⡇⢢", "⢔▮⢢", "⢔⢸⢢", "⢔⢸⢢", "⢀⠶⡀", "╶─╴", "╶─╴", "⢀⠴⡀", "⢔⢸⢢", "⢔▮⢢", "╶─╴", "⢀⠶⡀", "⢔▰⢢"}

const watchImageBase = 0x570b00

func (a *App) watchFrame() int {
	if !a.Config.Animations {
		return 0
	}
	if a.showHandoff() {
		step := a.handoff.step - blinkAt
		if step < 0 {
			return 0
		}
		return watchLanding[step]
	}
	return watchFrames[(a.frame-a.shown.watchSince)%len(watchFrames)]
}

func (a *App) watchMark(p palette) string {
	frame := a.watchFrame()
	pic := plugin.SurfaceImage{ID: watchImageBase + frame, Columns: 3, Rows: 1}
	if a.picturesSent[pic.ID] && a.watchColors == [3]string{p.FG, p.Muted, p.Accent} {
		return ink(pic.Foreground(), pic.Lines()[0])
	}
	cells := []rune(watchText[frame])
	return ink(p.FG, string(cells[0])) + ink(p.Accent, string(cells[1])) + ink(p.Muted, string(cells[2]))
}

// reuse a bounded set of image ids across themes, separate from extension placements.
func (a *App) sendWatch(p palette) {
	colors := [3]string{p.FG, p.Muted, p.Accent}
	if a.watchColors != colors {
		for i := range watchText {
			delete(a.picturesSent, watchImageBase+i)
		}
		a.watchColors = colors
	}
	frame := a.watchFrame()
	id := watchImageBase + frame
	if a.picturesSent[id] {
		return
	}

	const width, height = 30, 20
	part := watch.SubImage(image.Rect(frame*width, 0, (frame+1)*width, height)).(*image.Paletted)
	sprite := *part
	sprite.Palette = stdcolor.Palette{stdcolor.Transparent}
	for _, hex := range colors {
		rgb, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 24)
		if err != nil {
			return
		}
		sprite.Palette = append(sprite.Palette, stdcolor.RGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, &sprite); err != nil {
		return
	}
	a.sendPicture(plugin.SurfaceImage{ID: id, Columns: 3, Rows: 1, Data: base64.StdEncoding.EncodeToString(out.Bytes())})
}
