package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"onedrop/internal/drop"
)

// TestLiveGrokEndToEndScenarios exercises real `grok` CLI + `shell` chips across 5 isolated
// sandbox scenarios (zero real user data touched). Opt-in via ONEDROP_LIVE_GROK=1.
func TestLiveGrokEndToEndScenarios(t *testing.T) {
	if os.Getenv("ONEDROP_LIVE_GROK") != "1" {
		t.Skip("set ONEDROP_LIVE_GROK=1 to run live grok end-to-end verification")
	}
	HydrateLoginPATH()
	if !ProbeAgent("grok").Installed {
		t.Fatal("grok CLI not found in PATH")
	}

	dropsDir := t.TempDir()
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	if _, err := drop.SeedBuiltins(dropsDir); err != nil {
		t.Fatal(err)
	}
	drops, errs := drop.LoadAll(dropsDir)
	if len(errs) != 0 {
		t.Fatalf("seed load errors: %v", errs)
	}

	orch := NewOrchestrator(logsDir, runtimeDir)
	orch.SetOptions(RunOptions{
		DefaultAgent: "grok",
		KeepSession:  false, // zero-trace external memory; logs stored locally in logsDir
	})

	runPlanSync := func(t *testing.T, plan *drop.Plan, timeout time.Duration) map[string]NodeUpdate {
		t.Helper()
		var mu sync.Mutex
		doneMap := make(map[string]NodeUpdate)
		doneCh := make(chan struct{})
		orch.RunPlan(plan, func(u NodeUpdate) {
			if u.Status == StatusPass || u.Status == StatusFail || u.Status == StatusBlocked || u.Status == StatusCanceled {
				mu.Lock()
				doneMap[u.DropID] = u
				if len(doneMap) == plan.NodeCount() {
					select {
					case <-doneCh:
					default:
						close(doneCh)
					}
				}
				mu.Unlock()
			}
		})
		select {
		case <-doneCh:
		case <-time.After(timeout):
			orch.CancelPlan(plan.ID)
			t.Fatalf("plan %s timed out after %v; partial=%+v", plan.ID, timeout, doneMap)
		}
		return doneMap
	}

	// Scenario 1: .log Parallel + Serial DAG (log-extract [shell] -> log-triage [grok] || log-stats [shell])
	t.Run("Scenario1_LogParallelAndSerialDAG", func(t *testing.T) {
		logFile := filepath.Join(t.TempDir(), "api-gateway-prod.log")
		sampleLog := strings.Join([]string{
			"2026-12-10T14:20:01Z INFO server started port=8080",
			"2026-12-10T14:21:12Z WARN redis pool utilization 88%",
			"2026-12-10T14:22:03Z ERROR redis connection pool exhausted (active=64/64) route=/v2/chat",
			"2026-12-10T14:22:04Z ERROR HTTP 503 upstream timeout gateway-api stream aborted conv=c-9981",
			"2026-12-10T14:22:05Z FATAL circuit breaker tripped for upstream api-gateway-stream",
		}, "\n") + "\n"
		if err := os.WriteFile(logFile, []byte(sampleLog), 0o644); err != nil {
			t.Fatal(err)
		}
		in := drop.ClassifyInput([]string{logFile}, "", "drop")
		matches := drop.Route(drops, in)
		if len(matches) != 2 {
			t.Fatalf("expected 2 .log matches, got %d", len(matches))
		}
		plan, err := drop.BuildPlan(drops, []string{matches[0].Drop.ID, matches[1].Drop.ID}, in)
		if err != nil {
			t.Fatal(err)
		}
		res := runPlanSync(t, plan, 90*time.Second)
		for _, id := range []string{"log-extract", "log-stats", "log-triage"} {
			u := res[id]
			if u.Status != StatusPass || u.Result == nil {
				t.Fatalf("%s failed: status=%s err=%q tail=%q", id, u.Status, u.Error, u.RawTail)
			}
			t.Logf("[Scenario1] %s (%s) PASS in %v | metric=%q | headline=%q | log=%s",
				id, u.AgentUsed, u.Elapsed.Round(time.Millisecond), u.Result.Metric, u.Result.Headline, filepath.Base(u.LogPath))
		}
	})

	// Scenario 2: session-debug-*.json Serial Pipeline (shell parse -> real grok triage)
	t.Run("Scenario2_SessionDebugJSONPipeline", func(t *testing.T) {
		dbgFile := filepath.Join(t.TempDir(), "session-debug-trace-demo99.json")
		sampleJSON := `{
  "conversationId": "conv-demo99",
  "route": "/v2/chat/stream",
  "events": [
    {"ts": "10:01:01", "type": "sse_open", "status": 200},
    {"ts": "10:01:19", "type": "upstream_error", "statusCode": 503, "error": "gateway-api upstream timeout after 18s"},
    {"ts": "10:01:20", "type": "reconnect_failed", "errmsg": "resume token expired while switching doc tab"}
  ]
}`
		if err := os.WriteFile(dbgFile, []byte(sampleJSON), 0o644); err != nil {
			t.Fatal(err)
		}
		in := drop.ClassifyInput([]string{dbgFile}, "", "drop")
		matches := drop.Route(drops, in)
		if len(matches) != 1 || matches[0].Drop.ID != "session-debug-extract" {
			t.Fatalf("expected session-debug-extract match, got %+v", matches)
		}
		plan, err := drop.BuildPlan(drops, []string{"session-debug-extract"}, in)
		if err != nil {
			t.Fatal(err)
		}
		res := runPlanSync(t, plan, 90*time.Second)
		for _, id := range []string{"session-debug-extract", "session-debug-triage"} {
			u := res[id]
			if u.Status != StatusPass || u.Result == nil {
				t.Fatalf("%s failed: status=%s err=%q", id, u.Status, u.Error)
			}
			t.Logf("[Scenario2] %s (%s) PASS in %v | metric=%q | headline=%q",
				id, u.AgentUsed, u.Elapsed.Round(time.Millisecond), u.Result.Metric, u.Result.Headline)
		}
	})

	// Scenario 3: One-click mode:verified Direct Task on an isolated disposable git repo
	t.Run("Scenario3_VerifiedDirectTaskOnSandboxGitRepo", func(t *testing.T) {
		repo := t.TempDir()
		runGit := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		runGit("init")
		runGit("config", "user.email", "test@example.com")
		runGit("config", "user.name", "Tester")
		_ = os.WriteFile(filepath.Join(repo, "app.go"), []byte("package demo\nfunc Div(a, b int) int { return a / b }\n"), 0o644)
		runGit("add", "app.go")
		runGit("commit", "-m", "init")
		// Introduce an uncommitted bug for read-only review
		_ = os.WriteFile(filepath.Join(repo, "app.go"), []byte("package demo\nfunc Div(a, b int) int { return a / b } // BUG: unchecked b == 0\n"), 0o644)

		verifyDir := filepath.Join(t.TempDir(), "sandbox-review")
		_ = os.MkdirAll(filepath.Join(verifyDir, "scripts"), 0o755)
		_ = os.WriteFile(filepath.Join(verifyDir, "scripts", "verify.sh"), []byte("#!/bin/sh\nset -e\ngit rev-parse --is-inside-work-tree >/dev/null\ngrep -q 'unchecked b == 0' app.go\n"), 0o755)

		d, err := drop.ParseBytes("sandbox-review", verifyDir, filepath.Join(verifyDir, "DROP.md"), []byte(`---
name: sandbox-review
title: 沙盒代码只读审查
task: true
mode: verified
output: card
cwd: `+repo+`
permission: readonly
verify_script: ./scripts/verify.sh
timeout_sec: 90
---

## Process
1. 只读检查 app.go 的未提交 diff，指出潜在运行时风险。
2. 严禁修改任何文件。

## Verification
- [V1] 识别 app.go 中的除零风险并给出具体行依据
- [V2] 全程未改动仓库中 app.go 文件
`))
		if err != nil {
			t.Fatal(err)
		}
		plan, err := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.DropInput{Kind: drop.KindText, Source: "manual", Summary: "沙盒只读审查"})
		if err != nil {
			t.Fatal(err)
		}
		res := runPlanSync(t, plan, 90*time.Second)
		u := res[d.ID]
		if u.Status != StatusPass || u.Result == nil || len(u.Result.Checks) != 2 {
			t.Fatalf("verified direct task failed: status=%s err=%q checks=%+v tail=%q", u.Status, u.Error, u.Result, u.RawTail)
		}
		t.Logf("[Scenario3] verified task PASS in %v | checks=2/2 | headline=%q | verify_script_exit=%d",
			u.Elapsed.Round(time.Millisecond), u.Result.Headline, *u.Result.ScriptExitCode)
	})

	// Scenario 4: 0-Token Direct Task (mac-hog-check) real local execution
	t.Run("Scenario4_ZeroTokenMacHogCheck", func(t *testing.T) {
		plan, err := drop.BuildPlan(drops, []string{"mac-hog-check"}, drop.DropInput{Kind: drop.KindText, Source: "manual", Summary: "本机速查"})
		if err != nil {
			t.Fatal(err)
		}
		res := runPlanSync(t, plan, 15*time.Second)
		u := res["mac-hog-check"]
		if u.Status != StatusPass || u.Result == nil {
			t.Fatalf("mac-hog-check failed: %+v", u)
		}
		t.Logf("[Scenario4] mac-hog-check (shell 0T) PASS in %v | metric=%q | summary=%v",
			u.Elapsed.Round(time.Millisecond), u.Result.Metric, u.Result.Summary)
	})

	// Scenario 5: Natural Language ForgeDrop via real grok + immediately execute the forged chip!
	t.Run("Scenario5_ForgeDropWithGrokAndExecute", func(t *testing.T) {
		forgeDir := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		created, err := orch.ForgeDrop(ctx, forgeDir, "做一个叫 json-fmt 的 0 Token shell 芯片：用 python3 -m json.tool 校验并格式化输入的 JSON 文本（ONEDROP_INPUT_FILE），输出符合 OneDrop 的 JSON 结果（headline/metric/summary/content）", "")
		if err != nil {
			t.Fatalf("ForgeDrop failed: %v", err)
		}
		t.Logf("[Scenario5] Forged drop %q (engine=%s, script=%s)", created.ID, created.Engine, created.RunScript)

		jsonFile := filepath.Join(t.TempDir(), "sample.json")
		_ = os.WriteFile(jsonFile, []byte(`{"service":"onedrop","ok":true,"count":3}`), 0o644)
		plan, err := drop.BuildPlan([]*drop.Drop{created}, []string{created.ID}, drop.ClassifyInput([]string{jsonFile}, "", "drop"))
		if err != nil {
			t.Fatal(err)
		}
		res := runPlanSync(t, plan, 20*time.Second)
		u := res[created.ID]
		if u.Status != StatusPass || u.Result == nil {
			t.Fatalf("forged chip execution failed: status=%s err=%q tail=%q", u.Status, u.Error, u.RawTail)
		}
		t.Logf("[Scenario5] Forged chip %q executed PASS in %v | headline=%q", created.ID, u.Elapsed.Round(time.Millisecond), u.Result.Headline)
	})

	// Confirm all local OneDrop logs were captured cleanly inside logsDir.
	allLogs := ListRunLogs(logsDir, 50)
	t.Logf("Total OneDrop local run logs recorded in sandbox logsDir: %d", len(allLogs))
	if len(allLogs) == 0 {
		t.Fatal("expected at least 1 local run log recorded in sandbox logsDir")
	}
}

// TestLiveGrokPythonWorkflow exercises the built-in Skill-style `multi-log-workflow`
// (`DROP.md` + `scripts/workflow.py` + `references/triage-guide.md`) against real `grok` CLI
// in an isolated sandbox (0 real user data touched, 0 agy calls).
func TestLiveGrokPythonWorkflow(t *testing.T) {
	if os.Getenv("ONEDROP_LIVE_GROK") != "1" {
		t.Skip("set ONEDROP_LIVE_GROK=1 to run live grok python workflow E2E")
	}
	HydrateLoginPATH()
	if !ProbeAgent("grok").Installed {
		t.Fatal("grok CLI not found in PATH")
	}

	dropsDir := t.TempDir()
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	if _, err := drop.SeedBuiltins(dropsDir); err != nil {
		t.Fatal(err)
	}
	drops, errs := drop.LoadAll(dropsDir)
	if len(errs) != 0 {
		t.Fatalf("seed load errors: %v", errs)
	}

	orch := NewOrchestrator(logsDir, runtimeDir)
	// Intentionally set global DefaultAgent to "agy" to prove DROP.md `agents:` strictly overrides
	// global settings and NEVER touches agy!
	orch.SetOptions(RunOptions{
		DefaultAgent: "agy",
		KeepSession:  true,
	})

	sandbox := t.TempDir()
	healthyLog := filepath.Join(sandbox, "healthy-worker.log")
	redisLog := filepath.Join(sandbox, "redis-node.log")
	orderLog := filepath.Join(sandbox, "order-api.log")
	_ = os.WriteFile(healthyLog, []byte("2026-12-11 09:00:01 INFO worker started\n2026-12-11 09:00:05 INFO heartbeat ok latency=3ms\n"), 0o644)
	_ = os.WriteFile(redisLog, []byte("2026-12-11 09:10:02 INFO cache hit ratio 0.94\n2026-12-11 09:10:15 ERROR OOM command not allowed when used memory > 'maxmemory' (4GB)\n2026-12-11 09:10:16 ERROR 503 Service Unavailable upstream=redis-shard-02\n"), 0o644)
	_ = os.WriteFile(orderLog, []byte("2026-12-11 09:10:17 ERROR redis read failed: OOM\n2026-12-11 09:10:19 FATAL pq: remaining connection slots are reserved for non-replication superuser connections\n2026-12-11 09:10:20 TIMEOUT context deadline exceeded handler=POST /v2/orders\n"), 0o644)

	in := drop.ClassifyInput([]string{healthyLog, redisLog, orderLog}, "", "drop")
	matches := drop.Route(drops, in)
	foundWF := false
	for _, m := range matches {
		if m.Drop.ID == "multi-log-workflow" {
			foundWF = true
		}
	}
	if !foundWF {
		t.Fatalf("expected 3 .log files to route to multi-log-workflow, got %+v", matches)
	}

	plan, err := drop.BuildPlan(drops, []string{"multi-log-workflow"}, in)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var subEvents []SubAgentEvent
	var finalUpdate NodeUpdate
	doneCh := make(chan struct{})
	orch.RunPlan(plan, func(u NodeUpdate) {
		mu.Lock()
		if u.SubAgent != nil {
			subEvents = append(subEvents, *u.SubAgent)
		}
		if u.Status == StatusPass || u.Status == StatusFail || u.Status == StatusCanceled {
			finalUpdate = u
			select {
			case <-doneCh:
			default:
				close(doneCh)
			}
		}
		mu.Unlock()
	})

	select {
	case <-doneCh:
	case <-time.After(150 * time.Second):
		t.Fatal("timed out waiting for live grok python workflow")
	}

	mu.Lock()
	defer mu.Unlock()
	if finalUpdate.Status != StatusPass || finalUpdate.Result == nil {
		t.Fatalf("multi-log-workflow failed: status=%s err=%q tail=%q", finalUpdate.Status, finalUpdate.Error, finalUpdate.RawTail)
	}
	if strings.TrimSpace(finalUpdate.Result.Headline) == "" || len(finalUpdate.Result.Summary) == 0 {
		t.Fatalf("expected non-empty headline and summary, got %+v", finalUpdate.Result)
	}

	passedSubs := make(map[string]SubAgentEvent)
	for _, ev := range subEvents {
		if ev.Engine == "agy" {
			t.Fatalf("FORBIDDEN: sub-agent invoked agy despite DROP.md specifying grok: %+v", ev)
		}
		if ev.Status == StatusPass {
			passedSubs[ev.ID] = ev
		}
	}
	// 1 healthy log skipped at 0 tokens; 2 bad logs scanned in parallel + 1 synthesizer = exactly 3 sub-agent calls.
	if len(passedSubs) != 3 {
		t.Fatalf("expected exactly 3 completed sub-agents (2 parallel scanners + 1 synthesizer), got %d: %+v", len(passedSubs), passedSubs)
	}

	allLogs := ListRunLogs(logsDir, 10)
	if len(allLogs) == 0 {
		t.Fatal("expected local OneDrop run log in sandbox logsDir")
	}
	t.Logf("[Scenario6] multi-log-workflow PASS in %v | sub_agents=%d (healthy log 0T skipped) | headline=%q | summary=%v",
		finalUpdate.Elapsed.Round(time.Millisecond), len(passedSubs), finalUpdate.Result.Headline, finalUpdate.Result.Summary)
}

// TestLiveGrokSessionContinue verifies real 2-turn `session: continue` memory across two
// separate OneDrop runs using real `grok-4.5` (isolated sandbox, 0 agy calls, cleans up temp grok session).
func TestLiveGrokSessionContinue(t *testing.T) {
	if os.Getenv("ONEDROP_LIVE_GROK") != "1" {
		t.Skip("set ONEDROP_LIVE_GROK=1 to run live grok session: continue E2E")
	}
	HydrateLoginPATH()
	if !ProbeAgent("grok").Installed {
		t.Fatal("grok CLI not found in PATH")
	}

	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	orch := NewOrchestrator(logsDir, runtimeDir)
	orch.SetOptions(RunOptions{DefaultAgent: "agy", KeepSession: false})

	d, err := drop.ParseBytes("live-continue-demo", t.TempDir(), "/tmp/DROP.md", []byte(`---
name: live-continue-demo
title: 续聊验证
engine: grok
model: grok-4.5
session: continue
session_reset: never
---
## Process
严格按用户输入要求作答，把答案写在 headline 和 content 中。
`))
	if err != nil {
		t.Fatal(err)
	}

	runTurn := func(text string) NodeUpdate {
		plan, err := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.ClassifyInput(nil, text, "manual"))
		if err != nil {
			t.Fatal(err)
		}
		ch := make(chan NodeUpdate, 1)
		orch.RunPlan(plan, func(u NodeUpdate) {
			if u.Status == StatusPass || u.Status == StatusFail || u.Status == StatusCanceled {
				ch <- u
			}
		})
		select {
		case u := <-ch:
			return u
		case <-time.After(90 * time.Second):
			t.Fatal("timed out waiting for grok turn")
			return NodeUpdate{}
		}
	}

	// Turn 1: plant a unique codeword in the session.
	codeword := "ONEDROP-ALPHA-7429"
	u1 := runTurn("记住这个代号：" + codeword + "。只回复“已记住”，不要做其他操作。")
	if u1.Status != StatusPass || u1.SessionID == "" {
		t.Fatalf("turn 1 failed: status=%s sid=%q err=%q tail=%q", u1.Status, u1.SessionID, u1.Error, u1.RawTail)
	}
	// Clean up the temporary grok session when the test finishes so we leave 0 clutter.
	defer func() {
		if u1.SessionID != "" {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = exec.CommandContext(cctx, "grok", "sessions", "delete", u1.SessionID).Run()
		}
	}()

	// Turn 2: ask for the codeword WITHOUT mentioning it in the prompt — must recall from the SAME session!
	u2 := runTurn("我上一轮让你记住的代号是什么？请原样输出那个代号。")
	if u2.Status != StatusPass || u2.SessionTurn != 2 || u2.SessionID != u1.SessionID {
		t.Fatalf("turn 2 failed or did not reuse session: turn=%d sid1=%q sid2=%q status=%s err=%q",
			u2.SessionTurn, u1.SessionID, u2.SessionID, u2.Status, u2.Error)
	}
	combined := u2.Result.Headline + " " + u2.Result.Content + " " + strings.Join(u2.Result.Summary, " ")
	if !strings.Contains(combined, codeword) {
		t.Fatalf("turn 2 did NOT recall codeword %q from continued session! got: %q", codeword, combined)
	}
	t.Logf("[Scenario7] live grok session: continue PASS | sid=%s | turn1=%v turn2=%v | recalled=%q",
		u2.SessionID, u1.Elapsed.Round(time.Millisecond), u2.Elapsed.Round(time.Millisecond), u2.Result.Headline)
}
