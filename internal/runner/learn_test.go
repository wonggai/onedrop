package runner

import (
	"context"
	"strings"
	"testing"

	"onedrop/internal/drop"
)

func TestLearnDecisions(t *testing.T) {
	for _, tc := range []struct {
		answer, current string
		valid           bool
	}{
		{`{"action":"reuse","existing_id":"node"}`, "", true},
		{`{"action":"reuse","existing_id":"missing"}`, "", false},
		{`{"action":"skip","reason":"one-off"}`, "", true},
		{`{"action":"create","drop_md":"draft"}`, "", true},
		{`{"action":"update","drop_md":"draft"}`, "", false},
		{`{"action":"update","drop_md":"draft"}`, "old", true},
		{`{"action":"create","drop_md":"draft"}`, "old", false},
		{`{"action":"create"}`, "", false},
		{`invalid`, "", false},
	} {
		o := NewOrchestrator("", "", &mockAdapter{name: "codex", fn: func(ctx context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			prompt := BuildPrompt(req)
			if req.Model != "test-model" || req.SchemaOverride != lessonSchema || req.KeepSession || req.Drop.Permission != "readonly" || !strings.Contains(prompt, "selected excerpt") || !strings.Contains(prompt, "lesson focus") || !strings.Contains(prompt, "id: node") {
				t.Fatalf("unexpected learn request: %+v", req)
			}
			return []byte(tc.answer), "", nil
		}})
		o.SetOptions(RunOptions{DecisionAgent: "codex", DecisionModel: "test-model"})
		_, err := o.Learn(context.Background(), []*drop.Drop{{ID: "node"}}, tc.current, "selected excerpt", "lesson focus")
		if (err == nil) != tc.valid {
			t.Errorf("answer %s, current %q: %v", tc.answer, tc.current, err)
		}
	}
}
