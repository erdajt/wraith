package ollama

import "testing"

// TestReserveIsTheLimitOrAShareOfTheContext keeps a named limit whole and bounds the room an open reply must find.
func TestReserveIsTheLimitOrAShareOfTheContext(t *testing.T) {
	for options, want := range map[Options]int{
		{Context: 8192, Predict: 512}: 512,
		{Context: 8192}:               2048,
		{Context: 262144}:             8192,
		{}:                            1,
	} {
		if got := options.Reserve(); got != want {
			t.Errorf("%+v reserves %d tokens, not %d", options, got, want)
		}
	}
}
