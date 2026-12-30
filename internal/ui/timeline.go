package ui

import (
	"fmt"
	"strings"

	"onedrop/internal/runner"
)

type compactedStep struct {
	StartAt  string
	EndAt    string
	Label    string
	GroupKey string
	Count    int
	Details  []string
}

func (s compactedStep) timeBadge() string {
	if s.Count <= 1 || s.EndAt == "" || s.EndAt == s.StartAt {
		return s.StartAt
	}
	if s.StartAt == "" {
		return s.EndAt
	}
	return s.StartAt + "–" + s.EndAt
}

func (s compactedStep) detailHint() string {
	if len(s.Details) == 0 {
		return ""
	}
	const maxShow = 2
	if len(s.Details) <= maxShow {
		return strings.Join(s.Details, " · ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(s.Details[:maxShow], " · "), len(s.Details)-maxShow)
}

func parseTimelineLine(raw string) (at string, body string) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") {
		if idx := strings.IndexByte(trimmed, ']'); idx > 1 && idx < 16 {
			at = strings.TrimSpace(trimmed[1:idx])
			body = strings.TrimSpace(trimmed[idx+1:])
			return at, body
		}
	}
	return "", trimmed
}

func stepGroupKey(body string) (groupKey, displayTitle, detail string) {
	trimmed := strings.TrimSpace(body)
	for _, prefix := range []string{"调用工具 ", "调用 "} {
		if strings.HasPrefix(trimmed, prefix) {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
			if rest == "" {
				break
			}
			toolName := rest
			if idx := strings.Index(rest, " · "); idx > 0 {
				toolName = strings.TrimSpace(rest[:idx])
				detail = strings.TrimSpace(rest[idx+len(" · "):])
			}
			return "tool:" + toolName, "调用 " + toolName, detail
		}
	}
	return trimmed, trimmed, ""
}

func compactTimelineEntries(entries []struct{ at, body string }) []compactedStep {
	out := make([]compactedStep, 0, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.body) == "" {
			continue
		}
		key, title, detail := stepGroupKey(entry.body)
		if n := len(out); n > 0 && out[n-1].GroupKey == key {
			last := &out[n-1]
			last.Count++
			if entry.at != "" {
				last.EndAt = entry.at
			}
			appendUniqueDetail(&last.Details, detail)
			continue
		}
		item := compactedStep{
			StartAt:  entry.at,
			EndAt:    entry.at,
			Label:    title,
			GroupKey: key,
			Count:    1,
		}
		appendUniqueDetail(&item.Details, detail)
		out = append(out, item)
	}
	return out
}

func appendUniqueDetail(dst *[]string, detail string) {
	if detail == "" {
		return
	}
	for _, existing := range *dst {
		if existing == detail {
			return
		}
	}
	*dst = append(*dst, detail)
}

func compactTimelineStrings(steps []string) []compactedStep {
	entries := make([]struct{ at, body string }, 0, len(steps))
	for _, raw := range steps {
		at, body := parseTimelineLine(raw)
		if body == "" {
			continue
		}
		entries = append(entries, struct{ at, body string }{at: at, body: body})
	}
	return compactTimelineEntries(entries)
}

func compactStepEvents(steps []runner.StepEvent) []compactedStep {
	entries := make([]struct{ at, body string }, 0, len(steps))
	for _, s := range steps {
		body := strings.TrimSpace(s.Text)
		if body == "" {
			continue
		}
		entries = append(entries, struct{ at, body string }{at: formatElapsed(s.At), body: body})
	}
	return compactTimelineEntries(entries)
}

// isRawStreamJSON reports whether text looks like raw headless CLI stream-json NDJSON
// rather than human-readable Markdown or command stdout.
func isRawStreamJSON(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, `{"type":`) || strings.HasPrefix(trimmed, `{"type" :`) {
		return true
	}
	if strings.Contains(trimmed, `"type":"result"`) ||
		strings.Contains(trimmed, `"type":"assistant"`) ||
		strings.Contains(trimmed, `"type":"tool_call"`) ||
		strings.Contains(trimmed, `"structured_output":`) {
		return true
	}
	return false
}
