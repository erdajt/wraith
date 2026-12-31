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
	themeBudget   = 250 * time.Millisecond
)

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
	L.SetContext(ctx)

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

// themeName reports whether a theme can be called so.
func themeName(name string) bool {
	return len(name) > 0 && len(name) <= 80 && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// addThemes takes the themes of a folder by their names. it may be missing. a folder that is given again is the same one.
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
	for _, entry := range entries {
		file := ThemeFile{From: from, Path: filepath.Join(directory, entry.Name())}
		name, isLua := strings.CutSuffix(entry.Name(), ".lua")
		if file.Name = name; !isLua || known[file.Path] || !themeName(name) || name[0] == '.' {
			continue
		}
		if len(e.manifest.Themes) == maxThemeFiles {
			return fmt.Errorf("there are more than %d theme files", maxThemeFiles)
		}
		e.manifest.Themes = append(e.manifest.Themes, file)
		e.dirty = true
	}
	return nil
}
