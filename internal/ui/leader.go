package ui

import (
	"maps"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// leaderKeys are the user's sequences and those packages ask for with a command, where the user's leave room for them.
func (a *App) leaderKeys() map[string]string {
	bound := map[string]string{}
	maps.Copy(bound, a.Config.Bindings)
	for _, entry := range a.pluginManifest.CommandCatalog {
		if entry.Leader == "" || entry.Binding.LookupName != entry.Binding.Name {
			continue
		}
		taken := false
		for sequence := range bound {
			taken = taken || strings.HasPrefix(sequence+" ", entry.Leader+" ") || strings.HasPrefix(entry.Leader+" ", sequence+" ")
		}
		if !taken {
			bound[entry.Leader] = entry.Binding.Name
		}
	}
	return bound
}

// openLeader opens the configured key sequences matching a leader prefix.
func (a *App) openLeader(prefix string) {
	items := []item{}
	for sequence, command := range a.leaderKeys() {
		if prefix != "" && !strings.HasPrefix(sequence, prefix+" ") {
			continue
		}
		items = append(items, item{Label: sequence, Value: command, Detail: "/" + command})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	a.popup = &menu{Kind: "leader", Title: "leader · " + a.Config.Leader + " " + prefix, Prefix: prefix, Items: items}
}

// leaderKey runs a complete binding or narrows the leader menu to a longer sequence.
func (a *App) leaderKey(k tea.KeyMsg) (tea.Cmd, bool) {
	if k.Type != tea.KeyRunes {
		return nil, false
	}

	prefix := strings.TrimSpace(a.popup.Prefix + " " + k.String())
	bound := a.leaderKeys()
	if command, ok := bound[prefix]; ok {
		a.popup = nil
		return a.runCommand(command), true
	}

	for sequence := range bound {
		if strings.HasPrefix(sequence, prefix+" ") {
			a.openLeader(prefix)
			return nil, true
		}
	}
	return nil, false
}

// menuSearch filters menu entries and lets selection keys continue after search ends.
func (a *App) menuSearch(k tea.KeyMsg) bool {
	m := a.popup
	key := k.String()
	if !m.Searching {
		if key == "/" {
			if m.All == nil {
				m.All = append([]item{}, m.Items...)
			}
			m.Searching = true
			return true
		}
		if key == "esc" && m.Query != "" {
			m.Items = m.All
			m.Query = ""
			m.Index = 0
			return true
		}
		return false
	}

	switch key {
	case "enter", "down", "up":
		m.Searching = false
		if key == "enter" {
			switch m.Kind {
			case "pins", "help", "run-output", "command-preview", "change-preview", "read-preview", "block-preview", "setting-help":
				return true
			}
		}
		return false
	case "esc":
		m.Searching = false
		m.Query = ""
		m.Items = m.All
		m.Index = 0
		return true
	case "backspace":
		query := []rune(m.Query)
		if len(query) > 0 {
			m.Query = string(query[:len(query)-1])
		}
	default:
		if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
			m.Query += string(k.Runes)
		}
	}

	m.Items = nil
	for _, it := range m.All {
		if strings.Contains(strings.ToLower(it.Label+" "+it.Detail), strings.ToLower(m.Query)) {
			m.Items = append(m.Items, it)
		}
	}
	m.Index = 0
	return true
}
