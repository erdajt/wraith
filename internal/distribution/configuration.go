package distribution

import (
	"embed"
	"errors"
	"os"
	"path/filepath"
)

//go:embed assets/config
var configuration embed.FS

// configurationFiles are those of the folder lua/plugins.
var configurationFiles = []string{"init.lua", "colorschemes.lua"}

// WriteConfiguration gives a folder without an init.lua the one a first start begins with. it belongs to the user from
// then on. where there is an init.lua, or a lua/plugins that would answer it, everything stays as it is. each part
// comes into place whole, init.lua last, so several first starts at once and one that was killed end the same way.
func WriteConfiguration(directory string) (err error) {
	first, plugins := filepath.Join(directory, "init.lua"), filepath.Join(directory, "lua", "plugins")
	for _, path := range []string{first, plugins + ".lua"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, err = os.Lstat(plugins)
	there := err == nil
	if there && !writtenHere(plugins) {
		return nil
	}
	if !there && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	private, err := os.MkdirTemp(directory, ".wraith-first.")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(private)) }()
	if !there {
		if err := writeFolder(filepath.Join(private, "plugins")); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(plugins), 0o700); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(private, "plugins"), plugins); err != nil && !writtenHere(plugins) {
			return err
		}
	}

	source := filepath.Join(private, "init.lua")
	if err := writeText(source, "init.lua"); err != nil {
		return err
	}
	if err := os.Link(source, first); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// writeFolder writes the files of lua/plugins into a new folder.
func writeFolder(folder string) error {
	if err := os.Mkdir(folder, 0o700); err != nil {
		return err
	}
	for _, name := range configurationFiles {
		if err := writeText(filepath.Join(folder, name), "lua/plugins/"+name); err != nil {
			return err
		}
	}
	return nil
}

func writeText(path, name string) error {
	data, err := configuration.ReadFile("assets/config/" + name)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// writtenHere reports whether a folder is the lua/plugins of a first start, with nothing changed or added.
func writtenHere(folder string) bool {
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != len(configurationFiles) {
		return false
	}
	for _, name := range configurationFiles {
		want, _ := configuration.ReadFile("assets/config/lua/plugins/" + name)
		if got, err := os.ReadFile(filepath.Join(folder, name)); err != nil || string(got) != string(want) {
			return false
		}
	}
	return true
}
