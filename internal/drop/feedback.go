package drop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const maxDispatchFeedbackEntries = 30

// DispatchFeedbackEntry records one user routing correction so future Smart Dispatch
// automatically respects the user's preference without manual prompt tuning.
type DispatchFeedbackEntry struct {
	InputKind       string     `yaml:"input_kind"`
	FileExts        []string   `yaml:"file_exts,omitempty"`
	InputHint       string     `yaml:"input_hint"`
	WrongNodes      []string   `yaml:"wrong_nodes,omitempty"`
	PreferredNodes  []string   `yaml:"preferred_nodes"`
	PreferredStages [][]string `yaml:"preferred_stages,omitempty"`
	Note            string     `yaml:"note,omitempty"`
	UpdatedAt       string     `yaml:"updated_at"`
}

type dispatchFeedbackDoc struct {
	Version int                     `yaml:"version"`
	Entries []DispatchFeedbackEntry `yaml:"entries"`
}

// LoadDispatchFeedback loads persisted routing corrections from ~/.onedrop/dispatch_feedback.yaml.
func LoadDispatchFeedback(path string) []DispatchFeedbackEntry {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc dispatchFeedbackDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	return doc.Entries
}

// BuildFeedbackEntry constructs a normalized correction record from a DropInput and node choice.
func BuildFeedbackEntry(in DropInput, wrongIDs, preferredIDs []string, note string, now time.Time) DispatchFeedbackEntry {
	if now.IsZero() {
		now = time.Now()
	}
	extSeen := make(map[string]bool)
	var exts []string
	for _, f := range in.Files {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(f)))
		if ext != "" && !extSeen[ext] {
			extSeen[ext] = true
			exts = append(exts, ext)
		}
	}
	hint := strings.TrimSpace(in.Summary)
	if hint == "" && strings.TrimSpace(in.Text) != "" {
		hint = strings.TrimSpace(strings.ReplaceAll(in.Text, "\n", " "))
	}
	runes := []rune(hint)
	if len(runes) > 48 {
		hint = string(runes[:48])
	}
	return DispatchFeedbackEntry{
		InputKind:      string(in.Kind),
		FileExts:       exts,
		InputHint:      hint,
		WrongNodes:     dedupStrings(wrongIDs),
		PreferredNodes: dedupStrings(preferredIDs),
		Note:           strings.TrimSpace(note),
		UpdatedAt:      now.Format(time.RFC3339),
	}
}

// RecordDispatchFeedback persists a correction entry, deduplicating matching input patterns
// and keeping the most recent entries at the top.
func RecordDispatchFeedback(path string, entry DispatchFeedbackEntry) error {
	if strings.TrimSpace(path) == "" || len(entry.PreferredNodes) == 0 {
		return nil
	}
	existing := LoadDispatchFeedback(path)
	key := feedbackKey(entry)
	out := make([]DispatchFeedbackEntry, 0, min(len(existing)+1, maxDispatchFeedbackEntries))
	out = append(out, entry)
	for _, item := range existing {
		if feedbackKey(item) == key {
			continue
		}
		out = append(out, item)
		if len(out) >= maxDispatchFeedbackEntries {
			break
		}
	}
	return saveDispatchFeedback(path, out)
}

// ClearDispatchFeedback resets ~/.onedrop/dispatch_feedback.yaml cleanly.
func ClearDispatchFeedback(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	return saveDispatchFeedback(path, nil)
}

func saveDispatchFeedback(path string, entries []DispatchFeedbackEntry) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	doc := dispatchFeedbackDoc{
		Version: 1,
		Entries: entries,
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	header := "# OneDrop Smart Dispatch correction memory (auto-learned when you reassign or correct routing)\n"
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append([]byte(header), data...), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// FormatFeedbackForPrompt formats recent user corrections concisely for injection into Smart Dispatch prompts.
func FormatFeedbackForPrompt(entries []DispatchFeedbackEntry, limit int) string {
	if len(entries) == 0 || limit <= 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(entries) && i < limit; i++ {
		e := entries[i]
		if len(e.PreferredNodes) == 0 {
			continue
		}
		fmt.Fprintf(&b, "- input(kind=%s", e.InputKind)
		if len(e.FileExts) > 0 {
			fmt.Fprintf(&b, ", exts=%s", strings.Join(e.FileExts, "/"))
		}
		if e.InputHint != "" {
			fmt.Fprintf(&b, ", sample=%q", e.InputHint)
		}
		if len(e.PreferredStages) > 1 {
			var sp []string
			for _, st := range e.PreferredStages {
				sp = append(sp, "["+strings.Join(st, ", ")+"]")
			}
			fmt.Fprintf(&b, ") => prefer stages [%s]", strings.Join(sp, " -> "))
		} else {
			fmt.Fprintf(&b, ") => prefer [%s]", strings.Join(e.PreferredNodes, ", "))
		}
		if len(e.WrongNodes) > 0 {
			fmt.Fprintf(&b, " (avoid [%s])", strings.Join(e.WrongNodes, ", "))
		}
		if e.Note != "" {
			fmt.Fprintf(&b, " | user_note: %q", e.Note)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func feedbackKey(e DispatchFeedbackEntry) string {
	return strings.ToLower(strings.TrimSpace(e.InputKind)) + "|" +
		strings.ToLower(strings.Join(e.FileExts, ",")) + "|" +
		strings.ToLower(strings.TrimSpace(e.InputHint))
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, s := range in {
		c := strings.TrimSpace(s)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}
