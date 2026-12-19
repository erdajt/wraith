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
	blinkAt       = 22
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

var clothLight = [blinkAt]uint8{15, 15, 14, 13, 12, 10, 8, 6, 4, 3, 2, 1}

// each atlas row holds one sequence. the three inks each have fifteen levels for the dissolve.
func hoodLines(sequence, frame, columns, dissolve int, p palette) []string {
	rows := columns * hoodHeight / hoodWidth / 2
	lines := make([]string, rows)
	var foreground [46]string

	back, _ := strconv.ParseUint(strings.TrimPrefix(p.Ink, "#"), 16, 24)
	for i, hex := range [...]string{p.FG, p.Muted, p.Accent} {
		full, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 24)
		first := 15
		if dissolve >= 0 {
			first = 1
		}
		for level := first; level <= 15; level++ {
			var rgb [3]uint64
			for j, shift := range [...]uint{16, 8, 0} {
				rgb[j] = ((full>>shift&255)*uint64(level) + (back>>shift&255)*uint64(15-level) + 7) / 15
			}
			code := fmt.Sprintf(";2;%d;%d;%d", rgb[0], rgb[1], rgb[2])
			foreground[15*i+level] = "38" + code
		}
	}

	for y := range lines {
		var line strings.Builder
		pixel := func(x, dy int) uint8 {
			sx := (2*x + 1) * hoodWidth / (2 * columns)
			sy := (2*(2*y+dy) + 1) * hoodHeight / (4 * rows)
			source := slipstream.ColorIndexAt(frame*hoodWidth+sx, sequence*hoodHeight+sy)
			if dissolve < 0 {
				return source
			}
			level := clothLight[dissolve]
			if eye := slipstream.ColorIndexAt(dissolve*hoodWidth+sx, hoodDissolve*hoodHeight+sy); eye != 0 {
				if eye > 30 && source > 30 {
					return max(eye, 30+level)
				}
				return eye
			}
			if source == 0 || level == 0 {
				return 0
			}
			return source - 15 + level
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
				glyph, style = "█", foreground[top]
				if bottom > 30 {
					style = foreground[bottom]
				}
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
