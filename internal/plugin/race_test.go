//go:build race

package plugin

import "time"

// the race detector makes the same callback take several times as long, and a loaded runner more than that.
// the budget grows with it, so a callback at the capacity bound is stopped for what it does, not for the build.
func init() { callbackBudget = 2 * time.Second }
