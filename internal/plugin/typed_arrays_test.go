package plugin

import (
	"encoding/json"
	"testing"
)

// TestAnEmptyTableIsAnEmptyList in every place of an answer where a list belongs, and nowhere else.
func TestAnEmptyTableIsAnEmptyList(t *testing.T) {
	var answer struct {
		Names []string `json:"names"`
		Items []struct {
			Facts []string `json:"facts"`
		} `json:"items"`
		Options map[string]int `json:"options"`
		Row
	}
	if err := ReadAnswer(json.RawMessage(`{"names":{},"items":[{"facts":{}}],"options":{},"facts":{}}`), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Names == nil || len(answer.Items) != 1 || answer.Options == nil || answer.Facts == nil {
		t.Fatalf("%+v", answer)
	}
	if err := ReadAnswer(json.RawMessage(`{"names":{"a":1}}`), &answer); err == nil {
		t.Fatal("a table with keys was taken for a list")
	}
}
