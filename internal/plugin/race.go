//go:build race

package plugin

import "time"

// the race detector makes the same callback take several times as long, and a loaded runner more than that.
// the budget grows with it in every binary built with the detector, the tests of the packages that load
// extensions among them, so a callback is stopped for what it does, not for the build.
func init() { callbackBudget, observerBudget = 2*time.Second, 350*time.Millisecond }
