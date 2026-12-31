package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/config"
	lua "github.com/yuin/gopher-lua"
)

const (
	maxThemeFiles = 1024
	themeSteps    = 1 << 15
	themeBudget   = 50 * time.Millisecond
)

// themeLimit ends a file after so many steps, which are the same on a busy machine, and one whose steps are long by time.
type themeLimit struct {
	context.Context
	left int
}

var themeOver = func() chan struct{} {
	over := make(chan struct{})
	close(over)
	return over
}()

// Done is asked for before every step.
func (l *themeLimit) Done() <-chan struct{} {
	if l.left--; l.left < 0 {
		return themeOver
	}
	return l.Context.Done()
}

func (l *themeLimit) Err() error {
	if l.left < 0 {
		return errors.New("it does not come to an end")
	}
	return l.Context.Err()
}

// ThemeFile is a theme that is a lua file returning its palette. it is read when the theme is needed. from is who
// brings it, empty for the user.
type ThemeFile struct{ Name, From, Path string }

// ThemeFile finds the file of a theme. the first folder that has the name wins.
func (m Manifest) ThemeFile(name string) (ThemeFile, bool) {
	for _, file := range m.Themes {
		if file.Name == name {
			return file, true
		}
	}
	return ThemeFile{}, false
}

// Read runs the file by itself, without libraries or the api: it can only say its colors.
func (f ThemeFile) Read() (p config.Palette, err error) {
	L := lua.NewState(lua.Options{SkipOpenLibs: true, CallStackSize: 32, RegistrySize: 1024})
	defer L.Close()
	ctx, cancel := context.WithTimeout(context.Background(), themeBudget)
	defer cancel()
	L.SetContext(&themeLimit{Context: ctx, left: themeSteps})

	fn, err := loadFile(L, f.Path)
	if err == nil {
		err = L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true})
	}
	if err == nil {
		palette, ok := L.Get(-1).(*lua.LTable)
		if !ok {
			return p, fmt.Errorf("%s returns no palette", f.Path)
		}
		err = L.CallByParam(lua.P{Protect: true, Fn: L.NewFunction(func(L *lua.LState) int {
			decodeTypedValue(L, palette, &p)
			return 0
		})})
	}
	if err != nil {
		reason, _, _ := strings.Cut(err.Error(), "\n")
		return config.Palette{}, errors.New(reason)
	}
	if err := p.Validate(f.Name); err != nil {
		return config.Palette{}, err
	}
	return p, nil
}

// themeRead is what a file said, and the state of the file it said it in.
type themeRead struct {
	changed time.Time
	size    int64
	palette config.Palette
	err     error
}

// readTheme reads a file once for as long as it stays the same, also one that cannot be read.
func (e *engine) readTheme(file ThemeFile) (config.Palette, error) {
	info, err := os.Stat(file.Path)
	if err != nil {
		return config.Palette{}, err
	}
	read, there := e.themesRead[file.Path]
	if !there || !read.changed.Equal(info.ModTime()) || read.size != info.Size() {
		read = themeRead{changed: info.ModTime(), size: info.Size()}
		read.palette, read.err = file.Read()
		if e.themesRead == nil {
			e.themesRead = map[string]themeRead{}
		}
		e.themesRead[file.Path] = read
	}
	return read.palette, read.err
}

// themeName reports whether a theme can be called so.
func themeName(name string) bool {
	return len(name) > 0 && len(name) <= 80 && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// addThemes takes the themes of a folder by their names. it may be missing. a folder that is given again is the same one,
// and one with too many files brings none.
func (e *engine) addThemes(directory, from string) error {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	known := map[string]bool{}
	for _, file := range e.manifest.Themes {
		known[file.Path] = true
	}
	slices.SortFunc(entries, func(x, y os.DirEntry) int {
		return strings.Compare(strings.TrimSuffix(x.Name(), ".lua"), strings.TrimSuffix(y.Name(), ".lua"))
	})
	var found []ThemeFile
	for _, entry := range entries {
		file := ThemeFile{From: from, Path: filepath.Join(directory, entry.Name())}
		name, isLua := strings.CutSuffix(entry.Name(), ".lua")
		if file.Name = name; !isLua || known[file.Path] || !themeName(name) || name[0] == '.' {
			continue
		}
		found = append(found, file)
	}
	if len(e.manifest.Themes)+len(found) > maxThemeFiles {
		return fmt.Errorf("there are more than %d theme files", maxThemeFiles)
	}
	e.manifest.Themes = append(e.manifest.Themes, found...)
	e.dirty = e.dirty || len(found) > 0
	return nil
}
