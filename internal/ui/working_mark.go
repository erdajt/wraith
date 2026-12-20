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

//go:embed mantle_working.png
var workingPNG []byte

var workingSheet = markSheet(workingPNG)
var workingFrames = [...]int{0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 0, 0, 0, 0}
var workingText = [...]string{"⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣭⠦", "⠴⣭⠦", "⠴⣭⠦", "⠴⣭⠦", "⠴⣭⠦", "⠴⣭⠦", "⠴⢭⠦", "⠴⢭⠦", "⠴⢭⠦", "⠴⠭⠦", "⠴⡭⠦", "⠴⡭⠦", "⠴⡭⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦", "⠴⣯⠦"}

const workingImageBase = 0x570b00

func (a *App) workingFrame() int {
	if !a.Config.Animations {
		return 0
	}
	return workingFrames[a.frame%len(workingFrames)]
}

func (a *App) workingMark(p palette) string {
	frame := a.workingFrame()
	pic := plugin.SurfaceImage{ID: workingImageBase + frame, Columns: 3, Rows: 1}
	if a.picturesSent[pic.ID] && a.workingColors == [3]string{p.FG, p.Muted, p.Accent} && plugin.PicturesShown() {
		return ink(pic.Foreground(), pic.Lines()[0])
	}
	cells := []rune(workingText[frame])
	return ink(p.FG, string(cells[0])) + ink(p.Accent, string(cells[1])) + ink(p.Muted, string(cells[2]))
}

// reuse a bounded set of image ids across themes, separate from extension placements.
func (a *App) sendWorkingMark(p palette) {
	colors := [3]string{p.FG, p.Muted, p.Accent}
	if a.workingColors != colors {
		for i := range workingText {
			delete(a.picturesSent, workingImageBase+i)
		}
		a.workingColors = colors
	}
	frame := a.workingFrame()
	id := workingImageBase + frame
	if a.picturesSent[id] {
		return
	}

	const width, height = 30, 20
	part := workingSheet.SubImage(image.Rect(frame*width, 0, (frame+1)*width, height)).(*image.Paletted)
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
