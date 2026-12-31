package distribution

import (
	"embed"
	"errors"
	"os"
	"path/filepath"
)

//go:embed assets/config
var configuration embed.FS

// configurationFiles are written in this order: init.lua is what makes the others count.
var configurationFiles = []string{"lua/plugins/colorschemes.lua", "lua/plugins/init.lua", "init.lua"}

// WriteConfiguration gives a folder without an init.lua the one a first start begins with. it belongs to the user from
// then on. where there is an init.lua, or a lua/plugins that would answer it, everything stays as it is.
func WriteConfiguration(directory string) (err error) {
	for _, name := range []string{"init.lua", "lua/plugins", "lua/plugins.lua"} {
		if _, err := os.Lstat(filepath.Join(directory, name)); !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	folder := filepath.Join(directory, "lua", "plugins")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(folder))
		}
	}()
	for _, name := range configurationFiles {
		data, err := configuration.ReadFile("assets/config/" + name)
		if err != nil {
			return err
		}
		if err := writeNew(filepath.Join(directory, name), data); err != nil {
			return err
		}
	}
	return nil
}

// writeNew writes a file that must not be there yet.
func writeNew(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
