package drop

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDispatchFeedbackRecordDedupeAndPromptFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dispatch_feedback.yaml")
	in := ClassifyInput([]string{"/tmp/order-api.log"}, "", "drop")
	now := time.Now()

	e1 := BuildFeedbackEntry(in, []string{"log-extract"}, []string{"log-stats"}, "只统计报错频次", now)
	if err := RecordDispatchFeedback(path, e1); err != nil {
		t.Fatalf("record e1 failed: %v", err)
	}
	// Duplicate input key overwrites cleanly with latest preference at top.
	e2 := BuildFeedbackEntry(in, []string{"log-extract"}, []string{"multi-log-workflow"}, "改用多日志排查", now.Add(time.Minute))
	if err := RecordDispatchFeedback(path, e2); err != nil {
		t.Fatalf("record e2 failed: %v", err)
	}
	entries := LoadDispatchFeedback(path)
	if len(entries) != 1 || entries[0].PreferredNodes[0] != "multi-log-workflow" {
		t.Fatalf("expected 1 deduped feedback entry with latest preferred node, got %+v", entries)
	}

	promptText := FormatFeedbackForPrompt(entries, 10)
	if !strings.Contains(promptText, "multi-log-workflow") || !strings.Contains(promptText, "avoid [log-extract]") {
		t.Fatalf("expected prompt text to include preferred & avoided nodes, got %q", promptText)
	}

	if err := ClearDispatchFeedback(path); err != nil {
		t.Fatalf("clear failed: %v", err)
	}
	if got := LoadDispatchFeedback(path); len(got) != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", len(got))
	}
}
