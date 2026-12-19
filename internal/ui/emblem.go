package ui

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"strings"
)

const (
	hoodWidth     = 40
	hoodHeight    = 32
	openingFrames = 10
	idleFrames    = 32
)

const (
	hoodOpening = iota
	hoodIdle
)

//go:embed slipstream.png
var slipstreamPNG []byte

var slipstream = markSheet(slipstreamPNG)

func markSheet(data []byte) *image.Paletted {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	return img.(*image.Paletted)
}

func hoodColumns(width, height int) int {
	switch {
	case width >= 40 && height >= 22:
		return 40
	case width >= 30 && height >= 18:
		return 30
	case width >= 20 && height >= 12:
		return 20
	case width >= 15 && height >= 10:
		return 15
	}
	return 0
}

func hoodLines(sequence, frame, columns int, p palette) []string {
	rows := columns * hoodHeight / hoodWidth / 2
	lines := make([]string, rows)
	inks := [...]string{"", p.FG, p.Muted, p.Accent}
	var foreground, background [4]string
	for i := 1; i < len(inks); i++ {
		foreground[i], background[i] = color(inks[i], false), color(inks[i], true)
	}

	for y := range lines {
		var line strings.Builder
		pixel := func(x, dy int) uint8 {
			sx := (2*x + 1) * hoodWidth / (2 * columns)
			sy := (2*(2*y+dy) + 1) * hoodHeight / (4 * rows)
			return slipstream.ColorIndexAt(frame*hoodWidth+sx, sequence*hoodHeight+sy)
		}
		for x := 0; x < columns; {
			top, bottom := pixel(x, 0), pixel(x, 1)
			end := x + 1
			for end < columns && pixel(end, 0) == top && pixel(end, 1) == bottom {
				end++
			}

			glyph, style := " ", ""
			switch {
			case top == 0 && bottom == 0:
			case top == bottom:
				glyph, style = "█", foreground[top]
			case top == 0:
				glyph, style = "▄", foreground[bottom]
			case bottom == 0:
				glyph, style = "▀", foreground[top]
			default:
				glyph, style = "▀", foreground[top]+";"+background[bottom]
			}
			if style != "" {
				line.WriteString("\x1b[" + style + "m")
			}
			line.WriteString(strings.Repeat(glyph, end-x))
			if style != "" {
				line.WriteString(reset)
			}
			x = end
		}
		lines[y] = line.String()
	}
	return lines
}
