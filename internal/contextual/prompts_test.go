package contextual

import (
	"regexp"
	"testing"
)

// TestPromptsNameNoFieldOfWork keeps a speciality out of what every conversation is told.
func TestPromptsNameNoFieldOfWork(t *testing.T) {
	field := regexp.MustCompile(`(?i)security|vulnerab|\bcves?\b|pentest|exploit|malware|reverse engineering|incident|\bscans?\b|\blab\b`)
	for name, prompt := range map[string]string{
		"system": System, "compaction": CompactPrompt, "audit": AuditPrompt, "agent": AgentPrompt, "blocks": BlocksPrompt,
		"native agent": NativePolicy("agent", true), "native blocks": NativePolicy("blocks", false),
	} {
		if found := field.FindString(prompt); found != "" {
			t.Errorf("the %s prompt names a field of work: %q", name, found)
		}
	}
}
