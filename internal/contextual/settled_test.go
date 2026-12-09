package contextual

import "github.com/erdajt/wraith/internal/config"

// settled is the default configuration with a context named, as a caller that knows its model passes it.
func settled() config.Config {
	c := config.Default()
	c.Context = 8192
	return c
}
