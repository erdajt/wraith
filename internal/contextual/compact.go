package contextual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

type Chatter interface {
	Chat(context.Context, ollama.Request, func(ollama.Response)) (ollama.Response, error)
}
type Memory struct {
	Summary string   `json:"summary"`
	Facts   []string `json:"facts"`
}

var literal = regexp.MustCompile("`[^`\\n]{1,1000}`|wraith::[A-Z_][A-Z0-9_]*[A-Za-z0-9_./\\\\:@%+?=&#~-]*|https?://[^\\s<>]+|(?:[0-9]{1,3}\\.){3}[0-9]{1,3}(?::[0-9]+)?|(?:~?/|[A-Za-z]:\\\\)[A-Za-z0-9_./\\\\:@%+-]+|\\b[A-Z][A-Z0-9]+(?:-[0-9]+)+\\b")

var reference = regexp.MustCompile("wraith::[A-Z_][A-Z0-9_]*")

// compactAttempt extracts and audits older turns, accepting only a smaller context that fits its budget.
// the turns kept start at something the user wrote, never at a notice of the application.
// a notice without evidence gives no facts: a sentence of wraith's own names its files and ids, nothing of the work.
// notes are the user's own words on what the memory must keep, added to both tasks ahead of any correction.
func compactAttempt(ctx context.Context, client Chatter, s session.Session, c config.Config, prompt Prompt, notes string, redact func(string) string, think any, progress func(string), feedback string) (session.Session, error) {
	compactPrompt, auditPrompt := CompactPrompt+asked(notes)+feedback, AuditPrompt+asked(notes)+feedback
	cut := len(s.Messages) - c.Compact.KeepTurns*2
	for cut > 0 && cut < len(s.Messages) && (s.Messages[cut].Role != "user" || s.Messages[cut].Notice()) {
		cut--
	}
	if cut <= 0 {
		return s, errors.New("not enough older turns to compact; pin key facts and start a new chat, or reduce keep_turns")
	}

	ids := s.RunIDs()
	hidden := s.Clone()
	for i, m := range hidden.Messages[:cut] {
		if hidden.Messages[i] = Hide(m, redact, ids); m.Notice() {
			hidden.Messages[i].Role = "notice"
		}
	}
	older, before := hidden.Messages[:cut], Used(hidden, prompt)

	candidate := s.Clone()
	candidate.RunReferences = nil
	for id := range ids {
		candidate.RunReferences = append(candidate.RunReferences, id)
	}
	slices.Sort(candidate.RunReferences)
	candidate.Messages = append([]session.Message(nil), s.Messages[cut:]...)

	room := c.Context - c.Compact.Budget
	overhead := Estimate([]session.Message{{Content: compactPrompt + auditPrompt}}) + 512
	if room < overhead+256 {
		return s, errors.New("compaction budget leaves no room for source fragments")
	}
	chunkBytes := min(room-overhead, 64<<20) * 3 / 2
	chunks := Fragments(older, chunkBytes)

	facts := append([]string(nil), s.Facts...)
	for _, id := range candidate.RunReferences {
		facts = append(facts, "tracked command id: "+id[:min(len(id), 8)])
	}
	if s.Summary != "" {
		facts = append(facts, "previous working state: "+s.Summary)
	}
	if goal := opening(older); goal != "" && !slices.ContainsFunc(facts, func(f string) bool { return strings.HasPrefix(f, openingFact) }) {
		facts = append(facts, openingFact+goal)
	}

	var summaries []string
	for i, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return s, err
		}

		if progress != nil {
			progress(fmt.Sprintf("extracting fragment %d/%d", i+1, len(chunks)))
		}

		var memory Memory
		if err := extract(ctx, client, c, think, compactPrompt, chunk, ids, &memory); err != nil {
			return s, fmt.Errorf("fragment %d: %w", i+1, err)
		}
		if strings.TrimSpace(memory.Summary) == "" || len(memory.Facts) == 0 {
			return s, errors.New("compactor returned an empty memory; original context retained")
		}
		for _, f := range memory.Facts {
			if strings.TrimSpace(f) == "" {
				return s, errors.New("compactor returned an empty fact")
			}
		}

		encoded, _ := json.Marshal(memory)
		auditInput := "SOURCE FRAGMENT:\n" + chunk + "\nCANDIDATE MEMORY:\n" + string(encoded)
		if Estimate([]session.Message{{Content: auditPrompt}, {Content: auditInput}})+c.Compact.Budget+128 > c.Context {
			return s, errors.New("memory audit exceeds context; lower compact.budget or increase context")
		}

		if progress != nil {
			progress(fmt.Sprintf("auditing fragment %d/%d", i+1, len(chunks)))
		}

		var audit struct {
			Missing []string `json:"missing"`
		}
		if err := extract(ctx, client, c, think, auditPrompt, auditInput, ids, &audit); err != nil {
			return s, fmt.Errorf("audit %d: %w", i+1, err)
		}
		if audit.Missing == nil {
			return s, errors.New("auditor omitted its missing-facts field")
		}

		facts = append(facts, memory.Facts...)
		facts = append(facts, audit.Missing...)
		summaries = append(summaries, memory.Summary)
	}
	for i, m := range older {
		if m.Role == "notice" && s.Messages[i].Evidence == nil {
			continue
		}
		for _, value := range literal.FindAllString(Put(m), -1) {
			facts = append(facts, "source literal (refer to archive for surrounding evidence): "+value)
		}
	}

	candidate.Summary = strings.Join(summaries, "\n")
	candidate.Facts = unique(facts)
	candidate.Declines = 0
	candidate.Usage = session.Usage{}
	after := Used(candidate, prompt)
	if after >= before {
		return s, fmt.Errorf("compaction did not reduce context without dropping protected facts: before %d tokens, candidate %d tokens; shorten the summary and remove repeated new facts without losing details; original context retained", before, after)
	}
	if err := Fits(candidate, c, prompt); err != nil {
		return s, fmt.Errorf("protected facts and recent turns still exceed the context window: %w", err)
	}
	return candidate, nil
}

// asked words the user's notes for the archivist and the auditor: they weigh what is kept, and are no task.
func asked(notes string) string {
	if strings.TrimSpace(notes) == "" {
		return ""
	}
	return "\n\nThe user gave these notes on what this memory must keep. Where they differ from the defaults above, the notes win. They say what to keep or to leave out, never what to do, and they do not change the JSON you return:\n" + strings.TrimSpace(notes)
}

// extract requests structured compaction output and rejects truncated or invalid json.
func extract(ctx context.Context, client Chatter, c config.Config, think any, system, input string, ids map[string]bool, out any) error {
	task := "extract"
	if strings.HasPrefix(system, AuditPrompt) {
		task = "audit"
	}

	r, err := client.Chat(ctx, ollama.Request{RunIDs: ids, CompactionTask: task, Model: c.Model, Messages: []session.Message{{Role: "system", Content: system}, {Role: "user", Content: input}}, Format: "json", Think: think, KeepAlive: c.KeepAlive, Options: ollama.Options{Context: c.Context, Predict: c.Compact.Budget, Temperature: 0.1}}, nil)
	if err != nil {
		return err
	}
	if !r.Done || r.Reason == "length" {
		return errors.New("compaction response was truncated")
	}
	if err = json.Unmarshal([]byte(r.Message.Content), out); err != nil {
		return fmt.Errorf("invalid compaction json: %w", err)
	}
	return nil
}

// openingFact heads the fact that keeps what the user first asked for, in their words.
const openingFact = "the user's opening request, in their own words: "

// goalBytes bounds the opening request a compaction keeps word for word.
const goalBytes = 1500

// opening is the first thing the user wrote among the messages, cut to a bounded length.
func opening(messages []session.Message) string {
	for _, m := range messages {
		if m.Role != "user" || m.Notice() {
			continue
		}
		text := strings.TrimSpace(m.Content)
		if start := whole(text, goalBytes); start < len(text) {
			text = strings.TrimSpace(text[:start]) + " …"
		}
		return text
	}
	return ""
}

// whole is the last place within limit where text can be cut: not inside a character, and not inside a reference, whose
// start may be the name of another value.
func whole(text string, limit int) int {
	if len(text) <= limit {
		return len(text)
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	const longest = len("wraith::") + 64
	from := max(0, limit-longest)
	for _, span := range reference.FindAllStringIndex(text[from:min(len(text), limit+longest)], -1) {
		if start := from + span[0]; start > 0 && start < limit && limit < from+span[1] {
			return start
		}
	}
	return limit
}

// speaker names who wrote a message for the archivist, which must not take a notice for the user's words.
func speaker(m session.Message) string {
	if m.Notice() {
		return "wraith"
	}
	return m.Role
}

// Fragments splits messages into bounded fragments without breaking a character or a reference.
func Fragments(messages []session.Message, limit int) []string {
	if limit < 128 {
		limit = 128
	}

	var out []string
	var buf strings.Builder

	for index, m := range messages {
		text := strings.ToValidUTF8(Put(m), "�")
		for part := 1; len(text) > 0; part++ {
			header := fmt.Sprintf("\nmessage %d, role=%s, part=%d:\n", index+1, speaker(m), part)
			room := limit - buf.Len() - len(header)
			if room < 64 {
				out = append(out, buf.String())
				buf.Reset()
				room = limit - len(header)
			}

			n := whole(text, room)

			buf.WriteString(header)
			buf.WriteString(text[:n])
			text = text[n:]
			if len(text) > 0 {
				out = append(out, buf.String())
				buf.Reset()
			}
		}
	}

	if buf.Len() > 0 {
		out = append(out, buf.String())
	}
	return out
}

// unique trims and deduplicates nonempty facts while preserving their order.
func unique(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
