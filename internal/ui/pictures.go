package ui

import (
	"io"
	"os"

	"github.com/erdajt/wraith/internal/plugin"

	"golang.org/x/sys/unix"
)

// terminalOutput is where pictures are sent: the terminal wraith draws on, or nothing when its output is not one.
func terminalOutput() io.Writer {
	if _, err := unix.IoctlGetTermios(int(os.Stdout.Fd()), unix.TCGETS); err != nil {
		return nil
	}
	return os.Stdout
}

// a plugin reload can reuse picture ids; the next frame must transmit them again.
func (a *App) sendPictures() {
	if a.pictures == nil {
		return
	}
	if a.picturesOf != a.plugins {
		a.picturesOf, a.picturesSent = a.plugins, nil
	}
	working := a.activity(a.shown).active
	if plugin.PicturesShown() && (working || len(a.shown.Session.Messages) > 0) {
		p := a.Config.Palette()
		a.sendWorkingMark(0, p)
		if working {
			a.sendWorkingMark(a.workingFrame(true), p)
		}
	}
	if a.plugins != nil {
		for _, picture := range a.plugins.Surfaces().Images() {
			a.sendPicture(picture)
		}
	}
}

func (a *App) sendPicture(pic plugin.SurfaceImage) {
	if a.picturesSent[pic.ID] {
		return
	}
	transmission := pic.Transmission()
	if n, err := io.WriteString(a.pictures, transmission); err != nil || n != len(transmission) {
		return
	}
	if a.picturesSent == nil {
		a.picturesSent = make(map[int]bool)
	}
	a.picturesSent[pic.ID] = true
}
