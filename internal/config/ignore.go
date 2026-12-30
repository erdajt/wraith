package config

import (
	"errors"
	"os"
	"path/filepath"
)

const ignored = `# written by wraith once and yours from then on. these files hold secrets, or may.
# take config.yaml out when yours has no api_key and no headers and you want it in git.
config.yaml
config.yaml.v*
config.json
variables/
`

// Ignore keeps what may hold a secret in the configuration folder out of a git repository around it. a file that is
// there is the user's and stays as it is.
func Ignore(directory string) error {
	f, err := os.OpenFile(filepath.Join(directory, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(ignored)
	return errors.Join(err, f.Close())
}
