package ui

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

func TestWelcomeFitsAtEverySizeAndRespectsReducedMotion(t *testing.T) {
	a := fixture(t)
	p := a.Config.Palette()
	for _, size := range [][2]int{{1, 1}, {12, 4}, {30, 10}, {40, 14}, {50, 18}, {80, 22}} {
		view := func(frame int) string {
			a.frame = frame
			rows := a.welcome(size[0], size[1], p)
			if len(rows) > size[1] {
				t.Fatal("welcome exceeds viewport height", size)
			}
			for _, row := range rows {
				if ansi.StringWidth(row) > size[0] {
					t.Fatal("welcome exceeds viewport width", size)
				}
			}
			return strings.Join(rows, "\n")
		}
		a.Config.Animations = true
		first, open := view(0), view(openingFrames)
		if emblemColumns(size[0], size[1]) > 0 && first == open {
			t.Fatal("emblem did not open", size)
		}
		for frame := range idleFrames {
			view(openingFrames + frame)
		}
		if view(openingFrames+idleFrames) != open {
			t.Fatal("idle loop shifted", size)
		}

		a.Config.Animations = false
		if view(0) != open || view(19) != open {
			t.Fatal("reduced motion should keep the open emblem", size)
		}
	}
}

type shortPictureWriter struct{}

func (shortPictureWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestIdleWorkingMarkRetriesFailedTransmissions(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "done"}}
	a.frame = 7
	p := a.Config.Palette()
	closed, err := os.CreateTemp(t.TempDir(), "closed-picture")
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}

	for _, writer := range []io.Writer{closed, shortPictureWriter{}} {
		a.pictures = writer
		a.sendPictures()
		if len(a.picturesSent) != 0 || strings.Contains(a.workingMark(0, p), "\U0010eeee") {
			t.Fatal("failed transmission replaced the text fallback")
		}
	}

	var output bytes.Buffer
	a.pictures = &output
	a.sendPictures()
	if output.Len() == 0 || len(a.picturesSent) != 1 || !a.picturesSent[workingImageBase] || !strings.Contains(a.workingMark(0, p), "\U0010eeee") {
		t.Fatal("idle conversation did not retry its stationary picture")
	}
	a.frame++
	if a.workingFrame(false) != 0 {
		t.Fatal("idle picture followed the visual clock")
	}
	output.Reset()
	a.sendPictures()
	if output.Len() != 0 {
		t.Fatal("idle picture was retransmitted without invalidation")
	}
}

func TestWorkingMarkKeepsThreeCellsWithAndWithoutPictures(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := fixture(t)
	var output bytes.Buffer
	a.pictures = &output
	a.busy, a.agentStopped = true, false
	p := a.Config.Palette()
	for i := range workingFrames {
		a.frame = i
		text := a.workingMark(a.workingFrame(a.shown.busy), p)
		if ansi.StringWidth(text) != 3 {
			t.Fatal("mark displaced the activity label", i)
		}
		a.sendPictures()
		img := a.workingMark(a.workingFrame(a.shown.busy), p)
		if ansi.StringWidth(img) != 3 || !strings.Contains(img, "\U0010eeee") {
			t.Fatal("missing image placement", i)
		}
	}
	first := strings.SplitN(output.String(), ";", 2)[1]
	encoded, _, _ := strings.Cut(first, "\x1b\\")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 30 || cfg.Height != 20 {
		t.Fatalf("working image: %+v, %v", cfg, err)
	}
	output.Reset()
	a.sendPictures()
	if output.Len() != 0 {
		t.Fatal("unchanged picture was retransmitted")
	}

	a.Config.Theme = "ember"
	a.Config.Animations = false
	p = a.Config.Palette()
	text := a.workingMark(a.workingFrame(a.shown.busy), p)
	a.frame++
	if strings.Contains(text, "\U0010eeee") || text != a.workingMark(a.workingFrame(a.shown.busy), p) {
		t.Fatal("new palette should use a static text mark until the picture is sent")
	}
	a.sendPictures()
	if output.Len() == 0 || !strings.Contains(a.workingMark(a.workingFrame(a.shown.busy), p), "\U0010eeee") {
		t.Fatal("new palette was not transmitted")
	}

	t.Setenv("WRAITH_IMAGES", "0")
	a.Config.Animations = true
	output.Reset()
	poses := map[string]bool{}
	for i := range workingFrames {
		a.frame = i
		a.sendPictures()
		text := ansi.Strip(a.workingMark(a.workingFrame(a.shown.busy), p))
		if ansi.StringWidth(text) != 3 || strings.Contains(text, "\U0010eeee") {
			t.Fatal("invalid text fallback", i, text)
		}
		poses[text] = true
	}
	if len(poses) < 2 || output.Len() != 0 {
		t.Fatal("text-only activity should animate without transmitting pictures")
	}
}
