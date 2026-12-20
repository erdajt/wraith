package ui

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

type mousePrefix struct {
	length int
	sum    [32]byte
}

type mouseDependency struct {
	stamp    [32]byte
	prefixes []mousePrefix
	mentions map[string]bool
	invalid  bool
	ready    bool
}

type mouseName struct {
	winner          int
	candidates, sum [32]byte
}

type mouseGuard struct {
	invalid  bool
	messages int
	config   [32]byte
	sources  map[mouseSource]*mouseDependency
	names    map[string]mouseName
}

type mouseMaterial struct {
	message session.Message
	fixed   []string
	growing []string
	mention string
	context [4]bool
	serial  uint64
	attempt *draftAttempt
}

func mouseDependencyKey(source mouseSource, messages int) mouseSource {
	key := mouseSource{message: source.message, draft: source.draft}
	switch {
	case source.draft.attempt != nil:
		key.section = "draft"
	case source.message >= 0 && source.message < messages:
		key.section = "message"
	case source.message == messages:
		key.section = "partial"
	case strings.HasPrefix(source.section, "summary"):
		key.section = "summary"
	case source.section == "queued":
		key.section = "queued"
	}
	return key
}

func (a *App) mouseCopyConfig() [32]byte {
	if len(a.Directory) > mouseCopyBytes || len(a.Config.Terminal.Directory) > mouseCopyBytes-len(a.Directory) {
		return [32]byte{}
	}
	h := sha256.New()
	mouseHashText(h, a.Directory, a.Config.Terminal.Directory)
	fmt.Fprintf(h, "/%t/%d/", a.showThinking, a.Config.Appearance.PreviewLines)
	return [32]byte(h.Sum(nil))
}

func (a *App) captureMouseGuard(snapshot *mouseSnapshot) *mouseGuard {
	guard := &mouseGuard{messages: len(a.Session.Messages), config: a.mouseCopyConfig(), sources: make(map[mouseSource]*mouseDependency), names: make(map[string]mouseName)}
	for _, row := range snapshot.rows {
		if len(row.spans) != 0 {
			guard.sources[mouseDependencyKey(row.source, guard.messages)] = &mouseDependency{}
		}
	}
	if len(guard.sources) > mouseCopySpans {
		return nil
	}
	if _, ok := guard.update(a); !ok {
		return nil
	}
	for _, source := range guard.sources {
		if source.invalid {
			return nil
		}
	}
	return guard
}

// update advances received prefixes; callers must check every returned source with sourceMatches before using allows.
func (g *mouseGuard) update(a *App) (changed []mouseSource, valid bool) {
	if g.invalid {
		return nil, false
	}
	defer func() {
		if !valid {
			g.invalid = true
		}
	}()

	budget := mentionBudget{bytes: mouseCopyBytes, entries: mouseCopySpans}
	if !mouseBudgetText(&budget, a.Directory, a.Config.Terminal.Directory) || g.config != a.mouseCopyConfig() {
		return nil, false
	}
	refs := 0
	for _, dependency := range g.sources {
		refs += len(dependency.mentions)
	}
	if refs > budget.entries || refs > budget.bytes/8 {
		return nil, false
	}
	budget.entries -= refs
	budget.bytes -= refs * 8

	materials := make(map[mouseSource]mouseMaterial)
	for source, dependency := range g.sources {
		if dependency.invalid {
			continue
		}
		material, ok := a.mouseMaterial(source)
		if !ok {
			dependency.invalid = true
			continue
		}
		if !mouseMaterialBudget(material, &budget) {
			return nil, false
		}
		materials[source] = material
	}

	completed := make(map[string]bool)
	for source, material := range materials {
		if source.section == "message" {
			if e := material.message.Evidence; e != nil && (e.Kind == "started" || e.Kind == "waiting") {
				completed[e.ID] = false
			}
		}
	}
	later := make(map[int]bool)
	for i := len(a.Session.Messages) - 1; i >= 0; i-- {
		if e := a.Session.Messages[i].Evidence; e != nil {
			if done, wanted := completed[e.ID]; wanted {
				if _, selected := materials[mouseSource{message: i, section: "message"}]; selected {
					later[i] = done
				}
				if e.Kind == "finished" || e.Kind == "result" {
					completed[e.ID] = true
				}
			}
		}
	}

	wanted := make(map[string]bool)
	for source, material := range materials {
		dependency := g.sources[source]
		material.context[3] = later[source.message]
		h := sha256.New()
		mouseHashMessage(h, material.message)
		mouseHashText(h, material.fixed...)
		fmt.Fprintf(h, "/%v/%d/%p/%d/", material.context, material.serial, material.attempt, len(material.growing))
		stamp := [32]byte(h.Sum(nil))
		if dependency.ready && stamp != dependency.stamp {
			dependency.invalid = true
			continue
		}

		grew := false
		for i, text := range material.growing {
			if dependency.ready {
				old := dependency.prefixes[i]
				if len(text) < old.length || sha256.Sum256([]byte(text[:old.length])) != old.sum {
					dependency.invalid = true
					break
				}
				grew = grew || len(text) != old.length
			}
		}
		if dependency.invalid {
			continue
		}
		if !dependency.ready || grew {
			if !visitMentions(material.mention, func(_, _ int, id string) bool {
				id = id[:8]
				if !dependency.mentions[id] {
					if refs == mouseCopySpans || budget.entries <= 0 || budget.bytes < 8 {
						return false
					}
					budget.entries--
					budget.bytes -= 8
					refs++
					if dependency.mentions == nil {
						dependency.mentions = make(map[string]bool)
					}
					dependency.mentions[strings.Clone(id)] = true
				}
				return true
			}) {
				return nil, false
			}
			dependency.prefixes = make([]mousePrefix, len(material.growing))
			for i, text := range material.growing {
				dependency.prefixes[i] = mousePrefix{length: len(text), sum: sha256.Sum256([]byte(text))}
			}
		}
		if grew {
			changed = append(changed, source)
		}
		dependency.stamp, dependency.ready = stamp, true
		for id := range dependency.mentions {
			wanted[id] = true
		}
	}
	if !g.updateNames(a.Session.Messages, wanted, budget) {
		return nil, false
	}
	return changed, true
}

func (g *mouseGuard) updateNames(messages []session.Message, wanted map[string]bool, budget mentionBudget) bool {
	changed := false
	for id := range wanted {
		if _, found := g.names[id]; !found {
			changed = true
			break
		}
	}
	remaining := budget
	if !changed {
		stamps, ok := mouseNameStamps(messages, wanted, g.names, &remaining)
		if !ok {
			return false
		}
		for id := range wanted {
			changed = changed || g.names[id].candidates != stamps[id]
		}
		if !changed {
			return true
		}
	}

	remaining = budget
	names, ok := mentionNames(messages, wanted, &remaining)
	if !ok {
		return false
	}
	next := make(map[string]mouseName, len(wanted))
	for id := range wanted {
		name, found := names[id]
		if !found {
			name.index = -1
		}
		next[id] = mouseName{winner: name.index, sum: sha256.Sum256([]byte(mentionLabel(name.text)))}
	}
	remaining = budget
	stamps, ok := mouseNameStamps(messages, wanted, next, &remaining)
	if !ok {
		return false
	}
	for id, name := range next {
		if old, found := g.names[id]; found && old.sum != name.sum {
			for _, source := range g.sources {
				if source.mentions[id] {
					source.invalid = true
				}
			}
		}
		name.candidates = stamps[id]
		g.names[id] = name
	}
	return true
}

func mouseNameStamps(messages []session.Message, wanted map[string]bool, names map[string]mouseName, budget *mentionBudget) (map[string][32]byte, bool) {
	hashes := make(map[string]hash.Hash, len(wanted))
	for id := range wanted {
		hashes[id] = sha256.New()
	}
	for i, message := range messages {
		e := message.Evidence
		if e == nil || len(e.ID) < 8 || !wanted[e.ID[:8]] {
			continue
		}
		id := e.ID[:8]
		if name, found := names[id]; found && name.winner >= 0 && i > name.winner {
			continue
		}
		if budget.entries <= 0 || !mouseBudgetText(budget, e.ID, e.Title, e.Tool, e.Command) {
			return nil, false
		}
		budget.entries--
		h := hashes[id]
		fmt.Fprintf(h, "%d/", i)
		mouseHashText(h, e.ID, e.Title, e.Tool, e.Command)
	}
	stamps := make(map[string][32]byte, len(hashes))
	for id, h := range hashes {
		stamps[id] = [32]byte(h.Sum(nil))
	}
	return stamps, true
}
