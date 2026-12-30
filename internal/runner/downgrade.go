package runner

import "fmt"

// bareAgentResultError is the exact message emitted when a stream-JSON CLI ends with a
// result event carrying is_error but no message text (see parseCommonStreamLine in
// adapters.go). It signals a transport/model-layer failure mid-turn (e.g. transient
// model API error), not an agent-judged task failure: those always carry detail text
// or structured output.
const bareAgentResultError = "agent returned error"

// IsTransientAgentError reports whether execErr is the bare "result is_error without
// text" failure mode: the CLI itself declared an error but produced no message and no
// output, typically a transient model/API hiccup after real work already happened.
func IsTransientAgentError(execErr error) bool {
	return execErr != nil && execErr.Error() == bareAgentResultError
}

// DowngradeTransientAgentError turns a hard FAIL into a recoverable WARN when the run
// died mid-turn on a bare agent error AFTER real tool activity: the timeline, raw log,
// worktrees and registration files written along the way are preserved, so the work
// state stays visible and resumable instead of being discarded as a dead FAIL.
//
// Guards (all must hold):
//   - execErr is the bare "agent returned error" (no detail text, no salvageable output)
//   - rawOutputLen == 0 (the agent produced no result payload at all)
//   - toolSteps > 0 (real tool activity happened; a bare error with zero steps means the
//     CLI never started working — e.g. bad config — and must keep failing loudly)
//   - not verified mode: anti-hallucination verification gates must not be softened
//
// Returns the (possibly downgraded) result and whether the downgrade was applied.
func DowngradeTransientAgentError(res DropResult, execErr error, rawOutputLen, toolSteps int, verifiedMode bool) (DropResult, bool) {
	if verifiedMode || rawOutputLen != 0 || toolSteps <= 0 || !IsTransientAgentError(execErr) {
		return res, false
	}
	res.Passed = true
	res.Status = "warn"
	res.Headline = fmt.Sprintf("执行中途报错（疑似模型/CLI 瞬时故障），已完成 %d 步工具操作，现场已保留", toolSteps)
	res.Metric = fmt.Sprintf("%d 工具步已保留", toolSteps)
	// Keep the original bare error as FailureReason so the run log still documents it.
	res.FailureReason = execErr.Error()
	return res, true
}
