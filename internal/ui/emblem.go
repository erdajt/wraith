package ui

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"strings"
)

const (
	hoodWidth     = 40
	hoodHeight    = 32
	openingFrames = 10
	idleFrames    = 32
	fadeFrames    = 21
)

const (
	hoodOpening = iota
	hoodIdle
	hoodDissolve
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

// each atlas row holds one sequence. the three inks each have fifteen levels for the dissolve.
func hoodLines(sequence, frame, columns int, p palette) []string {
	rows := columns * hoodHeight / hoodWidth / 2
	lines := make([]string, rows)
	var foreground, background [46]string

	back, _ := strconv.ParseUint(strings.TrimPrefix(p.Ink, "#"), 16, 24)
	for i, hex := range [...]string{p.FG, p.Muted, p.Accent} {
		full, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 24)
		first := 15
		if sequence == hoodDissolve {
			first = 1
		}
		for level := first; level <= 15; level++ {
			var rgb [3]uint64
			for j, shift := range [...]uint{16, 8, 0} {
				rgb[j] = ((full>>shift&255)*uint64(level) + (back>>shift&255)*uint64(15-level) + 7) / 15
			}
			code := fmt.Sprintf(";2;%d;%d;%d", rgb[0], rgb[1], rgb[2])
			foreground[15*i+level], background[15*i+level] = "38"+code, "48"+code
		}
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
