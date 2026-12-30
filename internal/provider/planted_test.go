package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// planted is a private value whose every encoding still holds its first letters.
const planted = `pl4nted "v@lue'`

// plant puts the private value into everything a value can hold but the role of a message, which is always a word of
// wraith's own. it reports whether there was room for it.
func plant(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		v.SetString(planted)
	case reflect.Interface:
		v.Set(reflect.ValueOf(planted))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		return plant(v.Elem())
	case reflect.Map:
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		if !plant(key) {
			return false
		}
		plant(value)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, value)
	case reflect.Slice:
		if v.Type() == reflect.TypeOf(json.RawMessage{}) {
			raw, _ := json.Marshal(map[string]any{"type": "object", "title": planted})
			v.SetBytes(raw)
			return true
		}
		entry := reflect.New(v.Type().Elem()).Elem()
		if !plant(entry) {
			return false
		}
		v.Set(reflect.Append(reflect.MakeSlice(v.Type(), 0, 1), entry))
	case reflect.Struct:
		any := false
		for i := range v.NumField() {
			if field := v.Type().Field(i); field.IsExported() && field.Name != "Role" && plant(v.Field(i)) {
				any = true
			}
		}
		return any
	default:
		return false
	}
	return true
}

// TestAPlantedValueReachesNoProvider puts a private value into each field of a request and of a profile in turn, beside
// a message that holds it too, and looks through all that a provider of each kind is given. the fields left out hold a
// word of wraith's own or a setting of the user, never a text: the format, how long a model stays loaded, and the kind
// and the name of the key of a profile.
func TestAPlantedValueReachesNoProvider(t *testing.T) {
	request := func() ollama.Request {
		return ollama.Request{Model: "model", Messages: []session.Message{{Role: "system", Content: "help"}, {Role: "user", Content: "about " + planted}}}
	}
	type place struct {
		name string
		put  func(*Client, *ollama.Request) bool
	}
	places := []place{
		{"nothing else", func(*Client, *ollama.Request) bool { return true }},
		{"a call in the text", func(_ *Client, r *ollama.Request) bool {
			written, _ := json.Marshal(map[string]any{"tool": "extension", "name": planted, "arguments": map[string]any{"key": planted}})
			r.Messages = append(r.Messages, session.Message{Role: "assistant", Content: "```wraith-tool\n" + string(written) + "\n```\n"})
			return true
		}},
		{"an unknown request in the text", func(_ *Client, r *ollama.Request) bool {
			written, _ := json.Marshal(map[string]any{"tool": planted, "arguments": map[string]any{}})
			r.Messages = append(r.Messages, session.Message{Role: "assistant", Content: "```wraith-tool\n" + string(written) + "\n```\n"})
			return true
		}},
		{"an option", func(c *Client, _ *ollama.Request) bool {
			c.Profile.Extra = map[string]any{"label": map[string]any{"deep": []any{planted}}}
			return true
		}},
		{"the inventory", func(_ *Client, r *ollama.Request) bool { r.PrivateInventory = true; return true }},
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(modeltool.Definition{})) {
		places = append(places, place{"offer." + field.Name, func(_ *Client, r *ollama.Request) bool {
			offer := ollama.Offer{Definition: modeltool.Definition{Name: "lookup", Description: "find", Parameters: json.RawMessage(`{"type":"object"}`)}}
			r.Offers = []ollama.Offer{offer}
			return plant(reflect.ValueOf(&r.Offers[0].Definition).Elem().FieldByIndex(field.Index))
		}})
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(ollama.Request{})) {
		if field.Name == "Format" || field.Name == "KeepAlive" {
			continue
		}
		places = append(places, place{"request." + field.Name, func(_ *Client, r *ollama.Request) bool {
			return plant(reflect.ValueOf(r).Elem().FieldByIndex(field.Index))
		}})
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(session.Message{})) {
		if field.Name == "Role" {
			continue
		}
		for _, role := range []string{"assistant", "user", "notice"} {
			places = append(places, place{role + "." + field.Name, func(_ *Client, r *ollama.Request) bool {
				m := session.Message{Role: role, Content: "before"}
				ok := plant(reflect.ValueOf(&m).Elem().FieldByIndex(field.Index))
				r.Messages = append(r.Messages, m, session.Message{Role: "user", Content: "go on"})
				return ok
			}})
		}
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(config.Provider{})) {
		if field.Name == "Kind" || field.Name == "KeyEnv" {
			continue
		}
		places = append(places, place{"profile." + field.Name, func(c *Client, _ *ollama.Request) bool {
			return plant(reflect.ValueOf(&c.Profile).Elem().FieldByIndex(field.Index))
		}})
	}

	for _, kind := range []string{"ollama", "openai", "anthropic", "chatgpt", "claude", "plugin"} {
		t.Run(kind, func(t *testing.T) {
			sent := 0
			for _, place := range places {
				client := signedIn(t)
				if kind != "chatgpt" {
					c := config.Default()
					if c.Provider = kind; kind == "plugin" {
						c.Provider = "ollama"
					}
					if client = New(c); kind == "plugin" {
						client.Profile.Kind = "plugin"
					}
					client.Profile.APIKey = "key"
				}
				client.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: planted, Description: "for " + planted}}, nil)
				directory := t.TempDir()
				script := `printf '%s\n' "$@" > "$0/args"; env > "$0/env"; cat > "$0/input"; while [ $# -gt 0 ]; do [ "$1" != --system-prompt-file ] || cat "$2" > "$0/system"; shift; done`
				if kind == "claude" {
					client.Profile.Command = []string{"sh", "-c", script, directory}
				}
				var wire strings.Builder
				client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
					body, _ := io.ReadAll(r.Body)
					headers, _ := json.Marshal(r.Header)
					wire.WriteString(r.URL.String() + "\n" + string(headers) + "\n" + string(body))
					return response(""), nil
				})
				client.Adapter = adapterFixture{chat: func(_ context.Context, r ollama.Request, _ func(ollama.Response)) (ollama.Response, error) {
					for i, offer := range r.Offers {
						r.Offers[i].Check = nil
						wire.WriteString(offer.Name)
					}
					body, _ := json.Marshal(r)
					wire.WriteString(r.Directory + string(body))
					return ollama.Response{}, nil
				}}

				asked := request()
				if !place.put(client, &asked) {
					continue
				}
				_, err := client.Chat(t.Context(), asked, nil)
				if err != nil && strings.Contains(err.Error(), "pl4nted") {
					t.Errorf("%s: the error shows it: %v", place.name, err)
				}
				for _, name := range []string{"args", "env", "input", "system"} {
					data, _ := os.ReadFile(filepath.Join(directory, name))
					wire.Write(data)
				}
				if wire.Len() > 0 {
					sent++
				}
				if at := strings.Index(wire.String(), "pl4nted"); at >= 0 {
					t.Errorf("%s: the provider was given %q", place.name, wire.String()[max(0, at-80):min(wire.Len(), at+60)])
				}
			}
			if sent < len(places)/2 {
				t.Errorf("only %d of %d requests were sent", sent, len(places))
			}
		})
	}
}
