package runner

import (
	"errors"
	"testing"
)

func TestDowngradeTransientAgentError(t *testing.T) {
	base := DropResult{Status: "fail", FailureReason: "execution error: agent returned error; empty output"}

	// bare error + empty output + tool activity → warn
	res, ok := DowngradeTransientAgentError(base, errors.New("agent returned error"), 0, 16, false)
	if !ok || res.Status != "warn" || !res.Passed {
		t.Fatalf("expected warn downgrade, got ok=%v status=%q passed=%v", ok, res.Status, res.Passed)
	}
	if res.Headline == "" || res.Metric == "" || res.FailureReason != "agent returned error" {
		t.Fatalf("expected headline/metric/failure_reason preserved, got %q / %q / %q", res.Headline, res.Metric, res.FailureReason)
	}

	// no tool activity (CLI died before doing anything) → keep fail
	if _, ok := DowngradeTransientAgentError(base, errors.New("agent returned error"), 0, 0, false); ok {
		t.Fatal("expected no downgrade without tool activity")
	}

	// detailed agent error (real task/permission failure) → keep fail
	if _, ok := DowngradeTransientAgentError(base, errors.New("agy 无头模式权限被拒 (shell)"), 0, 16, false); ok {
		t.Fatal("expected no downgrade for detailed agent error")
	}

	// salvageable output exists → keep fail (empty-output rule does not apply)
	if _, ok := DowngradeTransientAgentError(base, errors.New("agent returned error"), 128, 16, false); ok {
		t.Fatal("expected no downgrade when output exists")
	}

	// verified mode keeps strict fail semantics
	if _, ok := DowngradeTransientAgentError(base, errors.New("agent returned error"), 0, 16, true); ok {
		t.Fatal("expected no downgrade in verified mode")
	}

	// execErr nil → keep fail
	if _, ok := DowngradeTransientAgentError(base, nil, 0, 16, false); ok {
		t.Fatal("expected no downgrade without execErr")
	}
}

func TestIsTransientAgentError(t *testing.T) {
	if !IsTransientAgentError(errors.New("agent returned error")) {
		t.Fatal("bare error should match")
	}
	if IsTransientAgentError(nil) {
		t.Fatal("nil error should not match")
	}
	if IsTransientAgentError(errors.New("execution error: something else")) {
		t.Fatal("non-bare errors should not match")
	}
}
