package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestProviderSelectionPersistsBackendWithTheSession(t *testing.T) {
	a := fixture(t)
	a.Config.Providers["remote"] = config.Provider{Kind: "openai", BaseURL: "https://provider.invalid/v1", Models: []string{"remote-model"}, Model: "remote-model"}
	cmd := a.selectProvider("remote")
	if cmd == nil || a.Session.Provider != "remote" || a.Session.Model != "remote-model" || a.Client.Profile.Kind != "openai" {
		t.Fatal("provider switch did not prepare the selected model")
	}

	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || saved.Provider != "remote" {
		t.Fatal("session lost provider")
	}

	loaded, err := config.LoadDirectory(a.Paths.Config)
	if err != nil || loaded.Provider != "remote" || loaded.Providers["remote"].Model != "remote-model" {
		t.Fatal("default provider not saved")
	}
}

func TestProviderSecretsStayOutOfSettingsAndInputHistory(t *testing.T) {
	a := fixture(t)
	p := a.Config.Providers["openai"]
	p.APIKey = "secret-profile-key"
	a.Config.Providers["openai"] = p
	a.settingsCategory("model")

	if strings.Contains(a.View(), p.APIKey) {
		t.Fatal("settings exposed api key")
	}

	a.rememberInput("/set providers.openai.api_key secret-profile-key")

	if len(a.inputHistory) != 0 {
		t.Fatal("credential command entered history")
	}
}

func TestModelCatalogIgnoresStaleAndDismissedRequests(t *testing.T) {
	a := fixture(t)
	a.modelCommand("model", "")
	old := modelsMsg{Serial: a.catalogSerial, Models: []ollama.Model{{Name: "old-model"}}}
	a.Config.Providers["remote"] = config.Provider{Kind: "openai", BaseURL: "https://provider.invalid", Model: "new-model"}
	a.activateProvider("remote", "new-model", "auto")
	a.popup = &menu{Kind: "settings", Title: "settings"}
	a.Update(old)

	if a.popup.Kind != "settings" || a.Session.Model != "new-model" {
		t.Fatal("old catalog replaced provider state")
	}

	a.modelCommand("model", "")
	dismissed := modelsMsg{Serial: a.catalogSerial, Models: old.Models}
	a.popup = nil
	a.Update(dismissed)

	if a.popup != nil {
		t.Fatal("dismissed catalog reopened")
	}

	a.modelCommand("model", "")
	a.Update(modelsMsg{Serial: a.catalogSerial, Models: []ollama.Model{{Name: "valid-model"}}})

	if a.popup == nil || a.popup.Kind != "models" || a.popup.Items[0].Value != "valid-model" {
		t.Fatal("current catalog was lost")
	}
}

func TestProviderCatalogCannotReplaceNewerPicker(t *testing.T) {
	a := fixture(t)
	a.selectProvider("openai")
	old := providerModelsMsg{Serial: a.catalogSerial, Name: "openai", Models: []ollama.Model{{Name: "old"}}}
	a.selectProvider("anthropic")
	a.providerModels(old)

	if a.popup.Kind != "provider-loading" || !strings.Contains(a.popup.Title, "anthropic") {
		t.Fatal("stale provider catalog replaced pending selection")
	}
}

func TestModelPickerSwitchesAndPersistsModelCapabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"alpha","context_window":500000},{"id":"beta","context_window":272000}]}`)
	}))
	t.Cleanup(server.Close)

	for _, navigation := range []tea.KeyMsg{key("j"), {Type: tea.KeyDown}} {
		a := fixture(t)
		a.Config.Providers["remote"] = config.Provider{Kind: "openai", BaseURL: server.URL, Thinking: []string{"ultra"}}
		a.activateProvider("remote", "alpha", "auto")
		a.Update(a.modelCommand("model", "")())
		if a.popup == nil || len(a.popup.Items) != 2 || a.popup.Items[0].Value != "alpha" {
			t.Fatalf("picker has no provider models: %s", a.notice)
		}

		a.key(navigation)
		load := a.key(tea.KeyMsg{Type: tea.KeyEnter})
		if load == nil || a.Session.Model != "beta" {
			t.Fatal("navigation did not select beta")
		}
		a.Update(load())
		if !a.connected || a.contextLimit() != 272000 {
			t.Fatal("selection did not load the model's metadata")
		}

		a.Update(a.modelCommand("model", "alpha")())
		if a.contextLimit() != 500000 {
			t.Fatal("switching model kept the previous capacity")
		}

		a.set("thinking", "ultra")
		if a.Config.Thinking != "ultra" {
			t.Fatalf("advertised reasoning could not be selected: %s", a.notice)
		}
		a.set("thinking", "unsupported")
		if a.Config.Thinking != "ultra" {
			t.Fatal("unadvertised reasoning was accepted")
		}

		c, err := config.LoadDirectory(a.Paths.Config)
		if err != nil || c.Providers["remote"].Model != "alpha" || c.Thinking != "ultra" {
			t.Fatalf("selection was not persisted: %v", err)
		}
		s, err := a.Store.Load(a.Session.ID)
		if err != nil || s.Model != "alpha" || s.Provider != "remote" {
			t.Fatalf("session lost the selection: %v", err)
		}
	}
}

// TestAConversationWhoseProviderIsGoneOpensAndSendsNothing covers one saved with a provider this build dropped.
func TestAConversationWhoseProviderIsGoneOpensAndSendsNothing(t *testing.T) {
	saved := session.New("default")
	saved.Provider = "codex"
	saved.Messages = []session.Message{{Role: "user", Content: "earlier question"}, {Role: "assistant", Content: "earlier answer"}}

	for _, opened := range []string{"at the start", "by resume"} {
		t.Run(opened, func(t *testing.T) {
			a := fixture(t)
			if err := a.Store.Save(saved); err != nil {
				t.Fatal(err)
			}
			probe := a.probe
			if opened == "at the start" {
				started, err := New(a.Config, a.Paths, saved, false)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(started.Close)
				a, probe = started, started.probe
			} else {
				loading := a.runCommand("resume " + saved.ID)
				probe = func() tea.Cmd { return loading }
			}
			a.Update(probe()())
			if a.Session.ID != saved.ID || !strings.Contains(a.View(), "earlier answer") {
				t.Fatalf("the conversation did not open: %s", a.notice)
			}
			if !strings.Contains(a.notice, "provider codex is not configured · choose another with /provider") {
				t.Fatalf("the user is not told what to do: %s", a.notice)
			}

			a.Prompt.Set("next question")
			a.submit()
			if len(a.Session.Messages) != 2 || a.busy || a.Prompt.String() != "next question" {
				t.Fatalf("a request started, or the draft is lost: %q %s", a.Prompt.String(), a.notice)
			}
			a.compactWith("")
			if archives, _ := filepath.Glob(filepath.Join(a.Paths.Data, "archives", "*")); len(archives) > 0 || a.busy {
				t.Fatal("compaction started without a provider")
			}
			a.set("model", "other")
			if !strings.Contains(a.notice, "choose another with /provider") {
				t.Fatalf("a setting was refused without the way out: %s", a.notice)
			}

			a.Config.Providers["remote"] = config.Provider{Kind: "openai", BaseURL: "https://provider.invalid", Model: "remote-model"}
			a.selectProvider("remote")
			if a.Session.Provider != "remote" || a.Session.Model != "remote-model" {
				t.Fatalf("another provider could not be chosen: %s", a.notice)
			}
		})
	}
}
