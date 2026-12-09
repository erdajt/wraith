package ui

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// terminalOutput is where pictures are sent: the terminal wraith draws on, or nothing when its output is not one.
func terminalOutput() io.Writer {
	if _, err := unix.IoctlGetTermios(int(os.Stdout.Fd()), unix.TCGETS); err != nil {
		return nil
	}
	return os.Stdout
}

// sendPictures hands the terminal every picture an extension placed in its text that it does not hold yet. a
// picture goes out in one write, so it never lands inside a frame being drawn.
// a reload numbers its pictures anew, so the record of what was sent starts over.
func (a *App) sendPictures() {
	if a.pictures == nil || a.plugins == nil {
		return
	}
	if a.picturesOf != a.plugins {
		a.picturesOf, a.picturesSent = a.plugins, nil
	}
	for _, picture := range a.plugins.Surfaces().Images() {
		if a.picturesSent[picture.ID] {
			continue
		}
		if a.picturesSent == nil {
			a.picturesSent = map[int]bool{}
		}
		a.picturesSent[picture.ID] = true
		_, _ = io.WriteString(a.pictures, picture.Transmission())
	}
}
