// Package official carries the extensions wraith sets up by default.
package official

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/erdajt/wraith/internal/fsutil"
)

//go:embed lua
var sources embed.FS

// Modules are set up after init.lua unless it loaded them itself.
var Modules = []string{"wraith.agents"}

// Prepare writes the bundled sources below root, once per content, and returns the package directory.
func Prepare(root string) (string, error) {
	digest := sha256.New()
	files := map[string][]byte{}
	err := fs.WalkDir(sources, "lua", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := sources.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(digest, "%s\x00%d\x00", path, len(data))
		digest.Write(data)
		files[path] = data
		return nil
	})
	if err != nil {
		return "", err
	}

	directory := filepath.Join(root, "official", hex.EncodeToString(digest.Sum(nil))[:24])
	for path, data := range files {
		target := filepath.Join(directory, filepath.FromSlash(path))
		if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, data) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return "", err
		}
		if err := fsutil.Bytes(target, data); err != nil {
			return "", err
		}
	}
	return directory, nil
}
