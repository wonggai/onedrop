package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"onedrop/internal/drop"
)

type mockAdapter struct {
	name string
	fn   func(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error)
}

func (m *mockAdapter) Name() string { return m.name }
func (m *mockAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	return m.fn(ctx, req, onStep)
}

func TestParallelAndSerialDAGExecutionWithLocalRunLogs(t *testing.T) {
	dropsDir := t.TempDir()
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()

	if _, err := drop.SeedBuiltins(dropsDir); err != nil {
		t.Fatal(err)
	}
	drops, errs := drop.LoadAll(dropsDir)
	if len(errs) != 0 {
		t.Fatalf("load errors: %v", errs)
	}

	logFile := filepath.Join(t.TempDir(), "prod-error.log")
	if err := os.WriteFile(logFile, []byte("2026-12-11 INFO boot\n2026-12-11 ERROR redis pool exhausted\n2026-12-11 WARN retry 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := drop.ClassifyInput([]string{logFile}, "", "drop")
	matches := drop.Route(drops, in)
	plan, err := drop.BuildPlan(drops, []string{matches[0].Drop.ID, matches[1].Drop.ID}, in)
	if err != nil {
		t.Fatal(err)
	}

	var seenPrevOut, seenPrevFile string
	var seenKeepSession bool
	claudeMock := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			seenPrevOut = req.PrevOutput
			seenPrevFile = req.PrevFile
			seenKeepSession = req.KeepSession
			return []byte("```json\n{\"headline\":\"Redis 连接池耗尽\",\"metric\":\"P1\",\"summary\":[\"连接池上限过低\",\"检查慢查询\"],\"content\":\"建议扩容连接池\"}\n```"), "raw claude stream", nil
		},
	}

	orch := NewOrchestrator(logsDir, runtimeDir, claudeMock)
	var (
		mu       sync.Mutex
		finished = make(map[string]NodeUpdate)
	)
	doneCh := make(chan struct{})
	orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail || u.Status == StatusBlocked {
			mu.Lock()
			finished[u.DropID] = u
			if len(finished) == plan.NodeCount() {
				close(doneCh)
			}
			mu.Unlock()
		}
	})

	select {
	case <-doneCh:
	case <-time.After(8 * time.Second):
		t.Fatal("DAG plan timed out")
	}

	mu.Lock()
	defer mu.Unlock()
	for _, id := range []string{"log-extract", "log-stats", "log-triage"} {
		u, ok := finished[id]
		if !ok || u.Status != StatusPass || u.Result == nil {
			t.Fatalf("expected %s PASS, got %+v", id, u)
		}
		if u.LogPath == "" {
			t.Fatalf("expected OneDrop local log written for %s", id)
		}
		if _, err := os.Stat(u.LogPath); err != nil {
			t.Fatalf("missing local log file %s: %v", u.LogPath, err)
		}
	}
	if !strings.Contains(seenPrevOut, "extracted-errors.log") || !strings.HasSuffix(seenPrevFile, "extracted-errors.log") {
		t.Fatalf("serial downstream log-triage did not receive upstream output/file: out=%q file=%q", seenPrevOut, seenPrevFile)
	}
	if seenKeepSession {
		t.Fatal("expected external CLI session keep_session=false (zero-trace) by default")
	}

	logs := ListRunLogs(logsDir, 10)
	if len(logs) != 3 {
		t.Fatalf("expected 3 local OneDrop run logs, got %d", len(logs))
	}
}

func TestSerialFailureBlocksDownstreamButKeepsParallelSiblingPassing(t *testing.T) {
	a, _ := drop.ParseBytes("a", "/tmp/a", "/tmp/a/DROP.md", []byte("---\nname: a\nengine: claude\n---\n## Process\nrun a\n"))
	b, _ := drop.ParseBytes("b", "/tmp/b", "/tmp/b/DROP.md", []byte("---\nname: b\nengine: claude\n---\n## Process\nrun b\n"))
	c, _ := drop.ParseBytes("c", "/tmp/c", "/tmp/c/DROP.md", []byte("---\nname: c\nengine: claude\nafter: [a]\n---\n## Process\nrun c\n"))

	plan, err := drop.BuildPlan([]*drop.Drop{a, b, c}, []string{"a", "b"}, drop.DropInput{Kind: drop.KindText, Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}

	mock := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			if req.Drop.ID == "a" {
				return nil, "boom", os.ErrPermission
			}
			return []byte(`{"headline":"b ok","summary":["sibling ok"]}`), "", nil
		},
	}

	orch := NewOrchestrator(t.TempDir(), t.TempDir(), mock)
	var mu sync.Mutex
	got := make(map[string]Status)
	done := make(chan struct{})
	orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail || u.Status == StatusBlocked {
			mu.Lock()
			got[u.DropID] = u.Status
			if len(got) == 3 {
				close(done)
			}
			mu.Unlock()
		}
	})
	<-done

	if got["a"] != StatusFail || got["c"] != StatusBlocked || got["b"] != StatusPass {
		t.Fatalf("expected a=fail, c=blocked, b=pass, got %+v", got)
	}
}

func TestPerDropEngineAndModelOverride(t *testing.T) {
	keep := true
	dCodex := &drop.Drop{ID: "audit", Engine: "codex", Model: "gpt-5.3-codex", KeepSession: &keep}
	dDefault := &drop.Drop{ID: "polish", Model: "haiku"}
	dGrokOnly := &drop.Drop{ID: "fast", Engine: "grok"}
	opts := RunOptions{DefaultAgent: "claude", Model: "sonnet", KeepSession: false}

	if ResolveEngine(dCodex, opts) != "codex" || ResolveModel(dCodex, opts) != "gpt-5.3-codex" || !ResolveKeepSession(dCodex, opts) {
		t.Fatal("per-drop codex/model/keep_session override failed")
	}
	if ResolveEngine(dDefault, opts) != "claude" || ResolveModel(dDefault, opts) != "haiku" || ResolveKeepSession(dDefault, opts) {
		t.Fatal("default agent + per-drop model override failed")
	}
	// Pinning a different engine without an explicit model must NOT leak global Claude model ("sonnet") into Grok.
	if ResolveEngine(dGrokOnly, opts) != "grok" || ResolveModel(dGrokOnly, opts) != "" {
		t.Fatalf("unexpected grok resolution: engine=%q model=%q", ResolveEngine(dGrokOnly, opts), ResolveModel(dGrokOnly, opts))
	}
}

func TestVerifiedModeAntiHallucinationGate(t *testing.T) {
	d, err := drop.ParseBytes("v", "/tmp/v", "/tmp/v/DROP.md", []byte("---\nname: v\nmode: verified\n---\n## Process\ncheck\n## Verification\n- [V1] check passes\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Optimistic headline with empty evidence MUST be forced FAIL.
	res := EvaluateResult(context.Background(), d, t.TempDir(), []byte(`{"headline":"all good!","checks":[{"id":"V1","passed":true,"evidence":""}]}`), nil, nil)
	if res.Passed || res.Status != "fail" {
		t.Fatalf("expected forced FAIL on empty evidence, got %+v", res)
	}
}

func TestGrokReadonlyFlagsAndPermissionErrorSurfacing(t *testing.T) {
	flags := strings.Join(grokPermFlags["readonly"], " ")
	if strings.Contains(flags, "plan") {
		t.Fatalf("grok readonly must not use headless-aborting plan mode: %q", flags)
	}
	if !strings.Contains(flags, "--always-approve") || !strings.Contains(flags, "--disallowed-tools Write,Edit") || !strings.Contains(flags, "--deny Write") || !strings.Contains(flags, "--deny Edit") {
		t.Fatalf("grok readonly must use always-approve + disallowed-tools/deny Write,Edit, got %q", flags)
	}

	// Simulate a headless CLI that exits 0 after a permission block with no result event.
	fakeCLI := filepath.Join(t.TempDir(), "fake-grok.sh")
	script := `#!/bin/sh
echo '{"type":"tool_call","subtype":"started","tool_call":{"shellToolCall":{"args":{"command":"now_ms=$(( $(date +%s) * 1000 ))","description":"Compute time window"}}}}'
echo 'permission required: Execute now_ms=... was not run, as a headless run cannot ask for approval'
echo '{"type":"tool_call","subtype":"completed","tool_call":{"shellToolCall":{"result":{"spawnError":{"error":"User cancelled the execution for tool run_terminal_command"}}}}}'
exit 0
`
	if err := os.WriteFile(fakeCLI, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	d := &drop.Drop{ID: "triage", Title: "Triage", Mode: drop.ModeQuick, Permission: "readonly", Process: "check logs"}
	var steps []StepEvent
	out, _, err := runStreamJSONCLI(context.Background(), fakeCLI, nil, RunRequest{Drop: d}, func(s StepEvent) {
		steps = append(steps, s)
	}, nil)
	if len(out) != 0 {
		t.Fatalf("expected empty final JSON, got %q", string(out))
	}
	if err == nil || !strings.Contains(err.Error(), "permission required:") {
		t.Fatalf("expected surfaced permission error instead of nil/empty output, got %v", err)
	}
	if len(steps) == 0 || !strings.Contains(steps[0].Text, "Compute time window") {
		t.Fatalf("expected grok tool_call started step in timeline, got %+v", steps)
	}

	// Verify Grok use_tool/search_tool and Claude tool_use unwrapping.
	step, _, _, _ := parseCommonStreamLine([]byte(`{"type":"tool_call","subtype":"started","tool_call":{"function":{"name":"use_tool","arguments":"{\"tool_name\":\"mcp__observability__log_query_search\",\"arguments\":{\"cluster\":\"us-prod\",\"tag\":\"auth_kms\"}}"}}}`))
	if step != "调用 log_query_search · us-prod · auth_kms" {
		t.Fatalf("unexpected unwrapped use_tool step: %q", step)
	}
	searchStep, _, _, _ := parseCommonStreamLine([]byte(`{"type":"tool_call","subtype":"started","tool_call":{"function":{"name":"search_tool","arguments":{"query":"telemetry log search"}}}}`))
	if searchStep != "检索工具 telemetry log search" {
		t.Fatalf("unexpected search_tool step: %q", searchStep)
	}
	claudeStep, _, _, _ := parseCommonStreamLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/tmp/logs/app.log"}}]}}`))
	if claudeStep != "调用 Read · app.log" {
		t.Fatalf("unexpected claude tool_use step: %q", claudeStep)
	}
}

func TestResolveWorkDirPriorityAndEffectiveAddDirs(t *testing.T) {
	root := t.TempDir()
	runtimeDir := filepath.Join(root, "runtime")
	orch := NewOrchestrator(filepath.Join(root, "logs"), runtimeDir)

	nodeCWD := filepath.Join(root, "node-repo")
	globalCWD := filepath.Join(root, "global-work")
	extDir := filepath.Join(root, "downloads")
	extFile := filepath.Join(extDir, "trace.log")

	// 1. Node CWD takes top priority over global default.
	dWithCWD := &drop.Drop{ID: "n1", CWD: nodeCWD}
	if got := orch.resolveWorkDir(dWithCWD, nil, RunOptions{DefaultWorkDir: globalCWD}, extFile); got != nodeCWD {
		t.Fatalf("expected node CWD %q, got %q", nodeCWD, got)
	}
	// 2. Global DefaultWorkDir applies when node CWD is empty.
	dNoCWD := &drop.Drop{ID: "n2"}
	if got := orch.resolveWorkDir(dNoCWD, nil, RunOptions{DefaultWorkDir: globalCWD}, extFile); got != globalCWD {
		t.Fatalf("expected global CWD %q, got %q", globalCWD, got)
	}
	// 3. Fallback creates and uses <root>/workspace instead of inheriting process cwd or runtimeDir.
	wantWS := filepath.Join(root, "workspace")
	if got := orch.resolveWorkDir(dNoCWD, nil, RunOptions{}, extFile); got != wantWS {
		t.Fatalf("expected workspace fallback %q, got %q", wantWS, got)
	}
	if info, err := os.Stat(wantWS); err != nil || !info.IsDir() {
		t.Fatalf("expected fallback workspace dir to be created: %v", err)
	}

	// 4. effectiveAddDirs appends dropped file directories outside WorkDir without duplicates.
	dirs := effectiveAddDirs(RunRequest{
		Drop:      &drop.Drop{AddDirs: []string{extDir, filepath.Join(nodeCWD, "sub")}},
		WorkDir:   nodeCWD,
		Input:     drop.DropInput{Files: []string{extFile}},
		InputFile: filepath.Join(runtimeDir, "input-1.txt"),
	})
	if len(dirs) != 2 || dirs[0] != extDir || dirs[1] != runtimeDir {
		t.Fatalf("unexpected effectiveAddDirs: %+v", dirs)
	}
}

func TestDecideNodesAlwaysZeroTraceAndSkipsBinaryImageSample(t *testing.T) {
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	dropsDir := t.TempDir()

	imgDrop, err := drop.ParseBytes("img-ocr", filepath.Join(dropsDir, "img-ocr"), filepath.Join(dropsDir, "img-ocr", "DROP.md"),
		[]byte("---\nname: img-ocr\ntitle: 截图识别\ndescription: 识别截图文字与报错\n---\n## Process\nread\n"))
	if err != nil {
		t.Fatal(err)
	}

	pngPath := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(pngPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d}, 0o644); err != nil {
		t.Fatal(err)
	}

	var seenKeep []bool
	var seenPrompt string
	mock := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			seenKeep = append(seenKeep, req.KeepSession)
			seenPrompt = req.Drop.Process
			return []byte(`{"action":"run","node_ids":["img-ocr"],"reason":"图片匹配截图识别"}`), "raw dispatch trace", nil
		},
	}

	orch := NewOrchestrator(logsDir, runtimeDir, mock)
	// 1. Default KeepSession=false: external session is zero-trace, local OneDrop log is still persisted.
	orch.SetOptions(RunOptions{DefaultAgent: "claude", DecisionAgent: "claude", KeepSession: false})
	res, err := orch.DecideNodes(context.Background(), dropsDir, []*drop.Drop{imgDrop}, drop.ClassifyInput([]string{pngPath}, "", "clipboard"))
	if err != nil || res.Action != "run" || len(res.NodeIDs) != 1 || res.NodeIDs[0] != "img-ocr" {
		t.Fatalf("unexpected decision result: res=%+v err=%v", res, err)
	}
	if strings.Contains(seenPrompt, "file_sample:") {
		t.Fatalf("binary PNG image must not be inlined as file_sample in prompt")
	}

	// 2. Even when user enables global KeepSession=true, Smart Dispatch strictly enforces KeepSession=false.
	orch.SetOptions(RunOptions{DefaultAgent: "claude", DecisionAgent: "claude", KeepSession: true})
	if _, err := orch.DecideNodes(context.Background(), dropsDir, []*drop.Drop{imgDrop}, drop.ClassifyInput(nil, "查下报错", "clipboard")); err != nil {
		t.Fatalf("second DecideNodes failed: %v", err)
	}

	if len(seenKeep) != 2 || seenKeep[0] || seenKeep[1] {
		t.Fatalf("expected Smart Dispatch KeepSession always [false, false], got %v", seenKeep)
	}
	logs := ListRunLogs(logsDir, 10)
	if len(logs) != 2 {
		t.Fatalf("expected 2 local Smart Dispatch logs in logsDir, got %d", len(logs))
	}
	for _, entry := range logs {
		raw, err := os.ReadFile(entry.Path)
		if err != nil {
			t.Fatal(err)
		}
		txt := string(raw)
		if !strings.Contains(txt, "zero-trace") {
			t.Fatalf("expected Smart Dispatch log to be zero-trace, got:\n%s", txt)
		}
		if strings.Contains(txt, "retained in external CLI") {
			t.Fatalf("Smart Dispatch log must never retain external CLI session:\n%s", txt)
		}
	}
}

func TestThreeStateEvaluationOneWayDowngradeAndUTF8Tail(t *testing.T) {
	d := &drop.Drop{ID: "triage", Name: "triage", Title: "巡检", Mode: drop.ModeQuick, Process: "check"}

	// 1. Model explicitly reports status="fail" (e.g. MCP unavailable) with exit 0 -> forced FAIL.
	failRes := EvaluateResult(context.Background(), d, "", []byte(`{"status":"fail","failure_reason":"observability MCP unavailable","headline":"observability MCP 不可用","metric":"MCP缺失","summary":["handshake failed"]}`), nil, nil)
	if failRes.Passed || failRes.Status != "fail" || failRes.FailureReason != "observability MCP unavailable" {
		t.Fatalf("expected status=fail downgrade, got %+v", failRes)
	}

	// 2. Model reports status="warn" (business alerts found) -> Passed=true, Status="warn".
	warnRes := EvaluateResult(context.Background(), d, "", []byte(`{"status":"warn","headline":"发现 3 条 503 异常","metric":"3 异常","summary":["us-prod 503"]}`), nil, nil)
	if !warnRes.Passed || warnRes.Status != "warn" {
		t.Fatalf("expected status=warn, got %+v", warnRes)
	}

	// 3. One-way invariant: model claiming status="pass" cannot override execErr.
	forcedFail := EvaluateResult(context.Background(), d, "", []byte(`{"status":"pass","headline":"all good","summary":["ok"]}`), os.ErrPermission, nil)
	if forcedFail.Passed || forcedFail.Status != "fail" {
		t.Fatalf("model must never upgrade execErr to pass: %+v", forcedFail)
	}

	// 4. tailString never splits multi-byte UTF-8 Chinese runes.
	zh := strings.Repeat("智能助手日志巡检示例", 40)
	tailed := tailString(zh, 35)
	if !utf8.ValidString(tailed) {
		t.Fatalf("tailString produced invalid UTF-8: %q", tailed)
	}

	// 5. HandoffCommandFor must expand "~/" before double-quoting `cd` so zsh/bash never fails with no such file.
	dHome := &drop.Drop{ID: "triage", Engine: "grok", Model: "grok-4.5", CWD: "~/Documents/workspace/demo"}
	cmd := HandoffCommandFor("/tmp/run.md", dHome, RunOptions{DefaultAgent: "claude"})
	if strings.Contains(cmd, `cd "~/`) {
		t.Fatalf("HandoffCommandFor must not emit quoted tilde path: %s", cmd)
	}
	home, _ := os.UserHomeDir()
	wantPrefix := `cd "` + filepath.Join(home, "Documents/workspace/demo") + `"`
	if !strings.HasPrefix(cmd, wantPrefix) {
		t.Fatalf("expected expanded home path prefix %q, got %q", wantPrefix, cmd)
	}
}

func TestWriteAndParseRunHistoryRoundTrip(t *testing.T) {
	logsDir := t.TempDir()
	d := &drop.Drop{ID: "gateway-triage", Name: "gateway-triage", Title: "api-gateway 日志巡检"}
	req := RunRequest{
		PlanID:    "plan-1",
		RunID:     "run-42",
		Drop:      d,
		Input:     drop.DropInput{Kind: drop.KindFile, Summary: "超时.json"},
		InputFile: "/tmp/超时.json",
	}
	res := DropResult{
		Passed:   true,
		Status:   "warn",
		Metric:   "1h OK",
		Headline: "最近1小时正常，历史导出日志存在等待超时",
		Summary:  []string{"近1小时生产无 error/503", "导入的 超时.json 含 3 次超时"},
		Checks: []CheckResult{
			{ID: "V1", Label: "线上指标", Passed: true, Evidence: "error_count=0"},
			{ID: "V2", Label: "离线样本", Passed: false, Evidence: "3 timeouts in 超时.json"},
		},
		Content: "Line 1\nLine 2",
	}
	logPath, err := WriteRunLog(logsDir, req, "grok", "grok-4.5", false, res, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	// Drop a malformed markdown file to verify graceful skipping.
	if err := os.WriteFile(filepath.Join(logsDir, "broken.md"), []byte("not a valid log"), 0o644); err != nil {
		t.Fatal(err)
	}

	hist := ListRunHistory(logsDir, 10)
	if len(hist) != 1 {
		t.Fatalf("expected 1 valid parsed history record, got %d (%+v)", len(hist), hist)
	}
	got := hist[0]
	if got.DropID != "gateway-triage" || got.Title != "api-gateway 日志巡检" {
		t.Fatalf("unexpected id/title: %+v", got)
	}
	if got.Status != "warn" || !got.Passed || got.Metric != "1h OK" {
		t.Fatalf("unexpected verdict/metric: %+v", got)
	}
	if got.InputFile != "/tmp/超时.json" || got.InputSummary != "超时.json" {
		t.Fatalf("unexpected input fields: %+v", got)
	}
	if got.Headline != res.Headline || len(got.Summary) != 2 || len(got.Checks) != 2 || got.Checks[1].Passed {
		t.Fatalf("unexpected parsed body: %+v", got)
	}
	if got.Content != "Line 1\nLine 2" || got.LogPath != logPath {
		t.Fatalf("unexpected content/logPath: %+v", got)
	}
}

func TestEvaluateBlocksSanitizationActionWhitelistAndRun(t *testing.T) {
	d := &drop.Drop{
		ID:         "v22-blocks-test",
		Card:       "dashboard",
		CardBlocks: []string{"metrics", "bars", "diff", "actions"},
		Actions: map[string]drop.ActionSpec{
			"safe_echo": {
				Title:   "输出勾选项",
				Kind:    "shell",
				Command: "echo SELECTED:{{checked_items}}",
				Tone:    "primary",
			},
		},
	}
	rawJSON := `{
		"status": "warn",
		"headline": "命中 2 个异常",
		"summary": ["摘要 1"],
		"blocks": [
			{"type": "actions", "actions": [
				{"id": "evil", "title": "删库", "kind": "shell"},
				{"id": "safe_echo"},
				{"id": "cp", "title": "复制选中", "kind": "copy_checked"}
			]},
			{"type": "diff", "diff_title": "a.go", "patch": "@@ -1,2 +1,2 @@\n-old\n+new\n ctx"},
			{"type": "bars", "bars": [{"label": "OOM", "value": 80, "display": "80"}, {"label": "Timeout", "value": 20, "display": "20"}]},
			{"type": "table", "columns": ["Service", "Count"], "rows": [["api-gw", {"text": "18", "tone": "red"}]]},
			{"type": "metrics", "metrics": [{"label": "错误", "value": "18", "tone": "red"}]},
			{"type": "unknown_block", "text": "drop me"}
		]
	}`

	res := EvaluateResult(context.Background(), d, "", []byte(rawJSON), nil, nil)
	if res.Status != "warn" || len(res.Blocks) != 5 {
		t.Fatalf("expected 5 sanitized blocks in warn result, got status=%q blocks=%d", res.Status, len(res.Blocks))
	}
	// CardBlocks order: metrics -> bars -> diff -> actions -> remaining(table)
	if res.Blocks[0].Type != "metrics" || res.Blocks[1].Type != "bars" || res.Blocks[2].Type != "diff" || res.Blocks[3].Type != "actions" || res.Blocks[4].Type != "table" {
		t.Fatalf("unexpected block ordering: %s, %s, %s, %s, %s", res.Blocks[0].Type, res.Blocks[1].Type, res.Blocks[2].Type, res.Blocks[3].Type, res.Blocks[4].Type)
	}
	// Bars normalized to [0..1]
	if res.Blocks[1].Bars[0].Value != 1.0 || res.Blocks[1].Bars[1].Value != 0.25 {
		t.Fatalf("expected normalized bars [1.0, 0.25], got %+v", res.Blocks[1].Bars)
	}
	// Diff patch parsed cleanly
	if len(res.Blocks[2].DiffLines) != 4 || res.Blocks[2].DiffLines[1].Kind != "del" || res.Blocks[2].DiffLines[2].Kind != "add" {
		t.Fatalf("unexpected parsed diff lines: %+v", res.Blocks[2].DiffLines)
	}
	// Undeclared shell action stripped; whitelisted action hydrated from Drop.Actions
	acts := res.Blocks[3].Actions
	if len(acts) != 2 || acts[0].ID != "safe_echo" || acts[0].Kind != "shell" || acts[0].Title != "输出勾选项" || acts[1].Kind != "copy_checked" {
		t.Fatalf("unexpected sanitized actions: %+v", acts)
	}
	// TableCell unmarshals both plain strings and {text,tone}
	if len(res.Blocks[4].Rows) != 1 || res.Blocks[4].Rows[0][0].Text != "api-gw" || res.Blocks[4].Rows[0][1].Tone != "red" {
		t.Fatalf("unexpected table rows: %+v", res.Blocks[4].Rows)
	}

	// Whitelist enforcement on RunWhitelistedAction
	if _, _, err := RunWhitelistedAction(context.Background(), d, t.TempDir(), "evil", []string{"foo"}, nil); err == nil {
		t.Fatal("expected undeclared action to fail closed")
	}
	if _, _, err := RunWhitelistedAction(context.Background(), d, t.TempDir(), "safe_echo", nil, nil); err == nil {
		t.Fatal("expected empty checkedItems to fail safely when {{checked_items}} is required")
	}
	code, out, err := RunWhitelistedAction(context.Background(), d, t.TempDir(), "safe_echo", []string{"a.log", "b c.log"}, nil)
	if err != nil || code != 0 || out != "SELECTED:a.log b c.log" {
		t.Fatalf("unexpected RunWhitelistedAction result: code=%d out=%q err=%v", code, out, err)
	}
}

func TestRunLogPersistsBlocksLinksAndOutputFiles(t *testing.T) {
	logsDir := t.TempDir()
	req := RunRequest{
		Drop:      &drop.Drop{ID: "gateway-triage", Title: "api-gateway 日志巡检"},
		RunID:     "run-blocks-1",
		PlanID:    "plan-1",
		Input:     drop.DropInput{Kind: "text", Summary: "巡检请求"},
		InputFile: "/tmp/req.json",
	}
	res := DropResult{
		Passed:   true,
		Status:   "warn",
		Metric:   "1 TIMEOUT",
		Headline: "api-gateway 最近1小时巡检正常",
		Summary:  []string{"结论：正常", "KMS：无事件"},
		Checks: []CheckResult{
			{ID: "V1", Label: "误差检查", Passed: true, Evidence: "0 503"},
		},
		OutputFiles: []string{"/tmp/report.md"},
		Links: []ArtifactLink{
			{Label: "Grafana", Value: "https://example.com/grafana"},
		},
		Blocks: []CardBlock{
			{
				Type:  "metrics",
				Title: "核心指标",
				Metrics: []MetricItem{
					{Label: "503", Value: "0", Tone: "green"},
					{Label: "Timeout", Value: "1", Tone: "amber"},
				},
			},
			{
				Type: "kv",
				Items: []KVItem{
					{Key: "结论", Value: "正常", Tone: "green"},
					{Key: "KMS", Value: "无重启", Tone: "neutral"},
				},
			},
		},
		Content: "## 详细说明\n- completed=29",
	}
	logPath, err := WriteRunLog(logsDir, req, "grok", "grok-4.5", false, res, nil, "")
	if err != nil {
		t.Fatalf("WriteRunLog failed: %v", err)
	}
	rec, err := ParseRunLog(logPath)
	if err != nil {
		t.Fatalf("ParseRunLog failed: %v", err)
	}
	if len(rec.OutputFiles) != 1 || rec.OutputFiles[0] != "/tmp/report.md" {
		t.Fatalf("expected persisted OutputFiles, got %+v", rec.OutputFiles)
	}
	if len(rec.Links) != 1 || rec.Links[0].Label != "Grafana" || rec.Links[0].Value != "https://example.com/grafana" {
		t.Fatalf("expected persisted Links, got %+v", rec.Links)
	}
	if len(rec.Blocks) != 2 || rec.Blocks[0].Type != "metrics" || rec.Blocks[1].Type != "kv" {
		t.Fatalf("expected 2 persisted Blocks, got %+v", rec.Blocks)
	}
	if len(rec.Blocks[0].Metrics) != 2 || rec.Blocks[0].Metrics[1].Tone != "amber" {
		t.Fatalf("unexpected persisted metrics: %+v", rec.Blocks[0].Metrics)
	}
	if rec.Content != "## 详细说明\n- completed=29" {
		t.Fatalf("unexpected Content after card JSON section: %q", rec.Content)
	}
}

func TestOrchestratorPingModelSuccessAndFailure(t *testing.T) {
	var lastReq RunRequest
	var nextOut []byte
	var nextLog string
	var nextErr error

	orch := NewOrchestrator(t.TempDir(), t.TempDir(), &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			lastReq = req
			return nextOut, nextLog, nextErr
		},
	})

	// 1. JSON reply path with explicit model & zero-footprint flags verified.
	nextOut = []byte(`{"reply":"我是 Claude Sonnet 4"}`)
	res := orch.PingModel(context.Background(), "claude", "claude-sonnet-4")
	if !res.OK || res.Reply != "我是 Claude Sonnet 4" || res.Model != "claude-sonnet-4" {
		t.Fatalf("expected OK ping with JSON reply, got %+v", res)
	}
	if lastReq.KeepSession || lastReq.Drop == nil || lastReq.Drop.Permission != "readonly" || lastReq.Drop.MCP != "none" {
		t.Fatalf("expected zero-footprint readonly mcp:none ping request, got %+v", lastReq)
	}
	if !strings.Contains(lastReq.Drop.Process, "快速回答你是什么模型") || lastReq.Model != "claude-sonnet-4" {
		t.Fatalf("unexpected ping prompt/model: %+v", lastReq)
	}

	// 2. Plain text fallback reply path.
	nextOut = []byte("  我是 Grok 4.5 \n")
	res = orch.PingModel(context.Background(), "claude", "")
	if !res.OK || res.Reply != "我是 Grok 4.5" {
		t.Fatalf("expected OK ping with plain-text fallback, got %+v", res)
	}

	// 3. Error path prefers concrete stderr detail over generic exit status.
	nextOut = nil
	nextLog = "stderr: error: model not found: bad-model"
	nextErr = os.ErrInvalid
	res = orch.PingModel(context.Background(), "claude", "bad-model")
	if res.OK || res.ErrText == "" {
		t.Fatalf("expected failed ping with non-empty ErrText, got %+v", res)
	}

	nextErr = os.ErrNotExist
	nextLog = ""
	res = orch.PingModel(context.Background(), "claude", "bad-model")
	if res.OK || !strings.Contains(res.ErrText, "not exist") && !strings.Contains(res.ErrText, os.ErrNotExist.Error()) {
		t.Fatalf("expected failed ping with error text, got %+v", res)
	}

	// 4. Empty reply when error is nil still fails cleanly.
	nextOut = []byte(`{"reply":"  "}`)
	nextErr = nil
	res = orch.PingModel(context.Background(), "claude", "")
	if res.OK || res.ErrText != "模型返回空回复" {
		t.Fatalf("expected empty reply error, got %+v", res)
	}
}

func TestEngineDefaultsVarsShellSDKAndWhitelistedActionContext(t *testing.T) {
	// 1. Per-engine defaults (model + permission) with explicit DROP.md override support.
	opts := RunOptions{
		DefaultAgent: "claude",
		Engines: map[string]EngineDefaults{
			"claude": {Model: "glm-5.3-flash-nexus", Permission: "full"},
			"grok":   {Model: "grok-4.5"},
		},
		Vars: map[string]string{
			"ldap":      "alice",
			"workspace": "/tmp/ws-demo",
		},
	}
	dImplicit := &drop.Drop{ID: "c1", Engine: "claude", Permission: "readonly", PermissionExplicit: false, Process: "user={{vars.ldap}}"}
	if m := ResolveModel(dImplicit, opts); m != "glm-5.3-flash-nexus" {
		t.Fatalf("expected claude engine default model, got %q", m)
	}
	if p := ResolvePermission(dImplicit, opts); p != "full" {
		t.Fatalf("expected claude engine default permission=full, got %q", p)
	}
	dExplicitRO := &drop.Drop{ID: "c2", Engine: "claude", Permission: "readonly", PermissionExplicit: true, Process: "read only"}
	if p := ResolvePermission(dExplicitRO, opts); p != "readonly" {
		t.Fatalf("expected explicit readonly to win over engine default, got %q", p)
	}

	// Verify Claude readonly flags use --disallowedTools so MCP & Skills remain unlocked.
	roFlags := claudePermFlags["readonly"]
	joinedFlags := strings.Join(roFlags, " ")
	if strings.Contains(joinedFlags, "--allowedTools") || !strings.Contains(joinedFlags, "--disallowedTools") {
		t.Fatalf("expected claude readonly flags to use --disallowedTools instead of --allowedTools, got %v", roFlags)
	}

	// 2. ShellAdapter exposes `onedrop_sdk` card builders, `ONEDROP_VAR_*`, and `<drop_dir>/scripts` in PATH.
	dropDir := t.TempDir()
	scriptsDir := filepath.Join(dropDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	helperPath := filepath.Join(scriptsDir, "my_helper.sh")
	if err := os.WriteFile(helperPath, []byte("#!/usr/bin/env bash\necho -n \"helper-ok\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runPy := filepath.Join(scriptsDir, "run.sh")
	scriptSrc := `#!/usr/bin/env bash
set -euo pipefail
H=$(my_helper.sh)
python3 - "$H" <<'PY'
import sys
from onedrop_sdk import emit, get_var, metrics_block, metric, table, action, actions_block
u = get_var("ldap")
h = sys.argv[1]
emit(
    f"hello {u} ({h})",
    metric="0 异常",
    summary=[f"user={u}"],
    content=f"card body for {u}",
    blocks=[
        metrics_block(metric("User", u, "ok")),
        table(["Col"], [[(u, "ok")]]),
        actions_block(action("act_echo", "Echo")),
    ],
)
PY
`
	if err := os.WriteFile(runPy, []byte(scriptSrc), 0o755); err != nil {
		t.Fatal(err)
	}

	workCWD := t.TempDir()
	shellDrop := &drop.Drop{
		ID:        "sdk-shell",
		Name:      "sdk-shell",
		Title:     "SDK Shell",
		Dir:       dropDir,
		Engine:    "shell",
		RunScript: "./scripts/run.sh",
		CWD:       "{{vars.workspace}}",
		Actions: map[string]drop.ActionSpec{
			"act_echo": {
				Title:   "Echo",
				Kind:    "shell",
				Command: "printf '%s|%s|%s|%s' \"$(my_helper.sh)\" {{vars.ldap}} {{content}} \"$(pwd)\"",
			},
		},
	}

	orch := NewOrchestrator(t.TempDir(), t.TempDir())
	opts.Vars["workspace"] = workCWD
	orch.SetOptions(opts)

	plan := &drop.Plan{
		ID:                "p-sdk",
		Input:             drop.DropInput{Kind: drop.KindText, Source: "action"},
		InitialPrevOutput: "upstream-ctx",
		EntryIDs:          []string{shellDrop.ID},
		Nodes:             map[string]*drop.PlanNode{shellDrop.ID: {Drop: shellDrop, Layer: 0}},
		Layers:            [][]string{{shellDrop.ID}},
	}
	var finalRes *DropResult
	done := make(chan struct{})
	orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail || u.Status == StatusWarn {
			finalRes = u.Result
			close(done)
		}
	})
	<-done
	if finalRes == nil || !finalRes.Passed || finalRes.Headline != "hello alice (helper-ok)" {
		t.Fatalf("unexpected shell SDK result: %+v", finalRes)
	}

	// 3. Whitelisted action executes inside resolved CWD, finds `my_helper.sh` in <drop_dir>/scripts, and expands {{content}} & {{vars.ldap}}.
	code, actOut, err := RunWhitelistedActionWithContext(
		context.Background(),
		shellDrop,
		"",
		"act_echo",
		nil,
		nil,
		"draft-msg",
		opts.Vars,
	)
	if err != nil || code != 0 {
		t.Fatalf("RunWhitelistedActionWithContext failed: code=%d err=%v out=%q", code, err, actOut)
	}
	resolvedWorkCWD, _ := filepath.EvalSymlinks(workCWD)
	if !strings.HasPrefix(actOut, "helper-ok|alice|draft-msg|") || (!strings.HasSuffix(actOut, workCWD) && !strings.HasSuffix(actOut, resolvedWorkCWD)) {
		t.Fatalf("unexpected action output: %q (want cwd=%q)", actOut, workCWD)
	}
}

func TestSanitizeBlocksRepairsLeakedSingleQuotedCallout(t *testing.T) {
	raw := []byte(`{"status":"fail","metric":"MCP down","headline":"evt_assistant_open_click 取数失败：MetricsDB MCP 不可用","blocks":[{"type":"callout","title":"阻塞：MetricsDB MCP 不可用','tone':'danger',"}]}`)
	d := &drop.Drop{ID: "event-metric-analysis", Title: "事件指标分析", Mode: drop.ModeQuick}
	res := EvaluateResult(context.Background(), d, "", raw, nil, nil)
	if len(res.Blocks) != 1 {
		t.Fatalf("expected 1 sanitized block, got %+v", res.Blocks)
	}
	b := res.Blocks[0]
	if b.Title != "阻塞：MetricsDB MCP 不可用" || b.Tone != "danger" {
		t.Fatalf("expected repaired callout Title='阻塞：MetricsDB MCP 不可用' Tone='danger', got %+v", b)
	}
}

func TestAgyStreamParsingAndDefaultAutoMode(t *testing.T) {
	if flags := agyPermFlags["readonly"]; len(flags) != 2 || flags[0] != "--mode" || flags[1] != "auto" {
		t.Fatalf("expected agy readonly permission to pass [--mode auto], got %v", flags)
	}
	if flags := agyPermFlags["controlled"]; len(flags) != 2 || flags[0] != "--mode" || flags[1] != "auto" {
		t.Fatalf("expected agy controlled permission to pass [--mode auto], got %v", flags)
	}
	if flags := agyPermFlags["full"]; len(flags) != 1 || flags[0] != "--dangerously-skip-permissions" {
		t.Fatalf("expected agy full permission to pass [--dangerously-skip-permissions], got %v", flags)
	}

	stepLine := []byte(`{"event":"step_update","step_update":{"conversation_id":"14793de1-b9f8-4359-ad22-8e158c18844d","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"/Users/tester/Downloads/chat-debug-conv.json"}}}}`)
	if sid := extractSessionID(stepLine); sid != "14793de1-b9f8-4359-ad22-8e158c18844d" {
		t.Fatalf("expected conversation_id from agy step_update, got %q", sid)
	}
	step, _, isRes, errMsg := parseCommonStreamLine(stepLine)
	if isRes || errMsg != "" || !strings.Contains(step, "read_file") || !strings.Contains(step, "chat-debug-conv") {
		t.Fatalf("unexpected agy step parse: step=%q isRes=%v errMsg=%q", step, isRes, errMsg)
	}

	mcpStepLine := []byte(`{"event":"step_update","step_update":{"conversation_id":"99f27e2b-2ea1-4a60-ab9b-827f3499d07b","step_index":27,"state":"ACTIVE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"Arguments":{},"ServerName":"ops-owner","ToolName":"agents_overview"}}}}`)
	mcpStep, _, _, _ := parseCommonStreamLine(mcpStepLine)
	if mcpStep != "调用 agents_overview" {
		t.Fatalf("expected unwrapped AGY MCP step '调用 agents_overview', got %q", mcpStep)
	}

	okResLine := []byte(`{"event":"result","result":{"conversation_id":"09181371-5914-44a0-9bf5-6362125f3bfc","status":"SUCCESS","response":"{\"headline\":\"根因在前端鉴权\"}"}}`)
	if sid := extractSessionID(okResLine); sid != "09181371-5914-44a0-9bf5-6362125f3bfc" {
		t.Fatalf("expected conversation_id from agy result, got %q", sid)
	}
	_, resJSON, isRes, errMsg := parseCommonStreamLine(okResLine)
	if !isRes || errMsg != "" || string(resJSON) != `{"headline":"根因在前端鉴权"}` {
		t.Fatalf("unexpected agy result parse: json=%q isRes=%v err=%q", resJSON, isRes, errMsg)
	}

	deniedLine := []byte(`{"event":"result","result":{"conversation_id":"14793de1-b9f8-4359-ad22-8e158c18844d","status":"SUCCESS","response":"","denied_actions":[{"action":"command","display_name":"Bash"}]}}`)
	_, resJSON, isRes, errMsg = parseCommonStreamLine(deniedLine)
	if !isRes || len(resJSON) != 0 || !strings.Contains(errMsg, "Bash") {
		t.Fatalf("expected clear denied_actions error for agy, got json=%q isRes=%v err=%q", resJSON, isRes, errMsg)
	}

	claudeRes := []byte(`{"type":"result","session_id":"sess-1","result":"{\"headline\":\"ok\"}"}`)
	if sid := extractSessionID(claudeRes); sid != "sess-1" {
		t.Fatalf("expected claude session_id, got %q", sid)
	}
	_, cJSON, cIsRes, cErr := parseCommonStreamLine(claudeRes)
	if !cIsRes || cErr != "" || string(cJSON) != `{"headline":"ok"}` {
		t.Fatalf("expected intact claude result parsing, got json=%q isRes=%v err=%q", cJSON, cIsRes, cErr)
	}
}

func TestCardBlockSchemaCoversAllStructFields(t *testing.T) {
	for name, rawSchema := range map[string]string{
		"QuickSchemaJSON":    QuickSchemaJSON,
		"VerifiedSchemaJSON": VerifiedSchemaJSON,
	} {
		var root map[string]any
		if err := json.Unmarshal([]byte(rawSchema), &root); err != nil {
			t.Fatalf("%s is not valid JSON: %v", name, err)
		}
		rootProps, _ := root["properties"].(map[string]any)
		blocksNode, _ := rootProps["blocks"].(map[string]any)
		blockItemSchema, _ := blocksNode["items"].(map[string]any)
		if blockItemSchema == nil {
			t.Fatalf("%s missing properties.blocks.items", name)
		}
		assertStructMatchesSchema(t, name+".CardBlock", reflect.TypeOf(CardBlock{}), blockItemSchema)

		sugNode, _ := rootProps["suggestions"].(map[string]any)
		sugItemSchema, _ := sugNode["items"].(map[string]any)
		if sugItemSchema == nil {
			t.Fatalf("%s missing properties.suggestions.items", name)
		}
		assertStructMatchesSchema(t, name+".NextSuggestion", reflect.TypeOf(NextSuggestion{}), sugItemSchema)
	}
}

func assertStructMatchesSchema(t *testing.T, label string, typ reflect.Type, schema map[string]any) {
	t.Helper()
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		t.Fatalf("%s schema missing properties map: %+v", label, schema)
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		propSchema, ok := props[tag].(map[string]any)
		if !ok {
			t.Fatalf("%s Go field %s (json:%q) missing from JSON Schema!", label, f.Name, tag)
		}
		gotType, _ := propSchema["type"].(string)
		switch f.Type.Kind() {
		case reflect.String:
			if gotType != "string" {
				t.Fatalf("%s.%s expected schema type=string, got %q", label, tag, gotType)
			}
		case reflect.Bool:
			if gotType != "boolean" {
				t.Fatalf("%s.%s expected schema type=boolean, got %q", label, tag, gotType)
			}
		case reflect.Float64, reflect.Float32, reflect.Int:
			if gotType != "number" && gotType != "integer" {
				t.Fatalf("%s.%s expected schema type=number, got %q", label, tag, gotType)
			}
		case reflect.Slice:
			if gotType != "array" {
				t.Fatalf("%s.%s expected schema type=array, got %q", label, tag, gotType)
			}
			elemType := f.Type.Elem()
			itemSchema, _ := propSchema["items"].(map[string]any)
			if elemType.Kind() == reflect.Slice {
				elemType = elemType.Elem()
				itemSchema, _ = itemSchema["items"].(map[string]any)
			}
			if elemType.Kind() == reflect.Struct {
				assertStructMatchesSchema(t, label+"."+tag, elemType, itemSchema)
			}
		case reflect.Struct, reflect.Ptr:
			structType := f.Type
			if structType.Kind() == reflect.Ptr {
				structType = structType.Elem()
			}
			if structType.Kind() == reflect.Struct {
				if gotType != "object" {
					t.Fatalf("%s.%s expected schema type=object, got %q", label, tag, gotType)
				}
				assertStructMatchesSchema(t, label+"."+tag, structType, propSchema)
			}
		}
	}
}

func TestQuoteBlockUnmarshalAndRoundTrip(t *testing.T) {
	raw := `{
		"status": "pass",
		"headline": "贵州茅台 (600519.SH) 现价 13.82 (-2.81%)",
		"metric": "13.82 (-2.81%)",
		"summary": ["昨收 14.22", "今开 15.10"],
		"blocks": [{
			"type": "quote",
			"quote": {
				"symbol": "600519.SH",
				"name": "贵州茅台",
				"market": "A股 · 深证主板",
				"market_color": "cn",
				"status": "已收盘",
				"quote_time": "2026-12-14 15:00:03",
				"price": "13.82",
				"prev_close": 14.22,
				"change": -0.40,
				"change_pct": "-2.81%",
				"open": 15.10,
				"high": 15.11,
				"low": 12.80,
				"turnover": "38.62亿",
				"turnover_rate": "41.98%",
				"amplitude": "16.24%",
				"pe": "亏损",
				"market_cap": "91.43亿",
				"intraday": [
					{"time": "09:30", "price": 15.10, "avg": 15.10, "volume": 113430},
					{"time": "15:00", "price": 13.82, "avg": 13.90, "volume": 48200}
				],
				"candles": [
					{"date": "2026-12-14", "open": 15.10, "high": 15.11, "low": 12.80, "close": 13.82, "volume": 2777058}
				]
			}
		}]
	}`
	var res DropResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("unmarshal quote DropResult: %v", err)
	}
	if len(res.Blocks) != 1 || res.Blocks[0].Quote == nil {
		t.Fatalf("expected 1 quote block, got %+v", res.Blocks)
	}
	q := res.Blocks[0].Quote
	if q.Symbol != "600519.SH" || q.Name != "贵州茅台" || q.Price != 13.82 || q.ChangePct != -2.81 {
		t.Fatalf("unexpected decoded QuoteBlock: %+v", q)
	}
	if len(q.Intraday) != 2 || len(q.Candles) != 1 {
		t.Fatalf("unexpected series lengths: intraday=%d candles=%d", len(q.Intraday), len(q.Candles))
	}
}

func TestDecoupledFaultTolerantCardEvaluation(t *testing.T) {
	d := &drop.Drop{
		ID:         "doc-brief-summary",
		Title:      "在线文档速览",
		Mode:       drop.ModeQuick,
		Engine:     "claude",
		Card:       "briefing",
		CardBlocks: []string{"callout", "kv", "checklist", "links"},
	}

	// 1. Exact real-world payload where LLM wrote string `"copy":"文档收藏"` instead of boolean,
	// numeric metric value `1`, and string bar percentage `"75%"`.
	realPayload := []byte(`{
		"blocks": [
			{"type": "callout", "title": "轻提示", "tone": "warn", "text": "该页为收藏夹性质，无实质方案。"},
			{"type": "kv", "items": [
				{"key": "页面名", "value": "文档收藏", "copy": "文档收藏"},
				{"key": "链接数", "value": 1, "copy": false}
			]},
			"malformed_non_object_block_that_must_be_skipped",
			{"type": "links", "links": [
				{"label": "原链接", "value": "https://docs.example.com/knowledge/1/2", "kind": "input"}
			]}
		],
		"headline": "《文档收藏》仅收录一条 Git openAPI 链接",
		"metric": "正文仅 1 条链接",
		"status": "warn",
		"summary": ["知识库页面《文档收藏》本质是个人链接收藏页。"]
	}`)

	res := EvaluateResult(context.Background(), d, "", realPayload, nil, nil)
	if !res.Passed || res.Status != "warn" {
		t.Fatalf("expected Passed=true Status=warn, got %+v", res)
	}
	if res.Headline != "《文档收藏》仅收录一条 Git openAPI 链接" || strings.HasPrefix(res.Headline, "{") {
		t.Fatalf("unexpected headline: %q", res.Headline)
	}
	if len(res.Blocks) != 3 {
		t.Fatalf("expected 3 valid blocks (malformed middle block skipped), got %d: %+v", len(res.Blocks), res.Blocks)
	}
	if res.Blocks[1].Type != "kv" || len(res.Blocks[1].Items) != 2 || !res.Blocks[1].Items[0].Copy || res.Blocks[1].Items[1].Value != "1" || res.Blocks[1].Items[1].Copy {
		t.Fatalf("expected tolerant KVItem coercion, got %+v", res.Blocks[1].Items)
	}

	// 2. Truncated JSON from an Agent must salvage readable headline (if present) or fail cleanly — NEVER plaster raw `{...}` JSON as Headline.
	salvaged := EvaluateResult(context.Background(), d, "", []byte(`{"headline":"阶段结论已出","metric":"部分完成","blocks":[{"type":"kv","items":[{"key":"k"`), nil, nil)
	if salvaged.Headline != "阶段结论已出" || strings.HasPrefix(salvaged.Headline, "{") {
		t.Fatalf("expected salvaged headline, got %+v", salvaged)
	}

	broken := EvaluateResult(context.Background(), d, "", []byte(`{"blocks":[{"type":"kv","items":[`), nil, nil)
	if broken.Passed || strings.HasPrefix(broken.Headline, "{") {
		t.Fatalf("broken JSON without headline must fail cleanly without raw JSON headline: %+v", broken)
	}
}

func TestSmartDispatchStagedOrchestrationHintsConfirmAndRefineDispatch(t *testing.T) {
	root := t.TempDir()
	dropsDir := filepath.Join(root, "drops")
	if err := os.MkdirAll(dropsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	n1, _ := drop.ParseBytes("doc-sum", filepath.Join(dropsDir, "doc-sum"), filepath.Join(dropsDir, "doc-sum", "DROP.md"),
		[]byte("---\nname: doc-sum\ntitle: 文档速览\nengine: claude\n---\n## Process\nsum\n"))
	n2, _ := drop.ParseBytes("omega-check", filepath.Join(dropsDir, "omega-check"), filepath.Join(dropsDir, "omega-check", "DROP.md"),
		[]byte("---\nname: omega-check\ntitle: 埋点分析\nengine: claude\n---\n## Process\nomega\n"))
	n3, _ := drop.ParseBytes("prod-release", filepath.Join(dropsDir, "prod-release"), filepath.Join(dropsDir, "prod-release", "DROP.md"),
		[]byte("---\nname: prod-release\ntitle: 生产发版\nengine: claude\n---\n## Process\nrel\n"))
	for _, d := range []*drop.Drop{n1, n2, n3} {
		_ = os.MkdirAll(d.Dir, 0o755)
		_ = os.WriteFile(d.FilePath, []byte("---\nname: "+d.ID+"\ntitle: "+d.Title+"\n---\n## Process\nok\n"), 0o644)
	}

	dispatchPath := drop.DispatchFilePath(dropsDir)
	customDispatch := `---
manual_only: [prod-release]
confirm_only: [omega-check]
---

## Dispatch Rules
当用户同时提到文档和埋点时，先跑 doc-sum 再串行跑 omega-check。
`
	if err := os.WriteFile(dispatchPath, []byte(customDispatch), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		mu              sync.Mutex
		seenRouterPrmpt string
		seenHints       = make(map[string]string)
		seenPrev        = make(map[string]string)
	)
	mock := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			if req.Drop.ID == "platform-decision" {
				mu.Lock()
				seenRouterPrmpt = req.Drop.Process
				mu.Unlock()
				return []byte(`{"action":"run","stages":[["doc-sum"],["omega-check","prod-release"]],"hints":{"omega-check":"聚焦查 evt_page_open"},"confirm":false,"reason":"先读文档再查埋点"}`), "", nil
			}
			if req.Drop.ID == "refine-dispatch" {
				return []byte(`{"dispatch_md":"---\nconfirm_only: [prod-release]\n---\n\n## Dispatch Rules\n更新后的自定义调度策略。\n","summary":"已将生产发版设为必弹确认"}`), "", nil
			}
			mu.Lock()
			seenHints[req.Drop.ID] = BuildPrompt(req)
			seenPrev[req.Drop.ID] = req.PrevOutput
			mu.Unlock()
			return []byte(`{"headline":"` + req.Drop.ID + ` done","summary":["ok"],"content":"out-from-` + req.Drop.ID + `"}`), "", nil
		},
	}

	orch := NewOrchestrator(filepath.Join(root, "logs"), filepath.Join(root, "runtime"), mock)
	in := drop.ClassifyInput(nil, "先读文档再查埋点", "clipboard")
	dec, err := orch.DecideNodes(context.Background(), dropsDir, []*drop.Drop{n1, n2, n3}, in)
	if err != nil {
		t.Fatalf("DecideNodes failed: %v", err)
	}
	// prod-release is manual_only -> excluded from prompt & stripped from stages; omega-check is confirm_only -> Confirm=true!
	if strings.Contains(seenRouterPrmpt, "id: prod-release") || !strings.Contains(seenRouterPrmpt, "先跑 doc-sum 再串行跑 omega-check") {
		t.Fatalf("expected manual_only excluded and custom DISPATCH.md injected in prompt:\n%s", seenRouterPrmpt)
	}
	if !dec.Confirm || len(dec.Stages) != 2 || dec.Stages[0][0] != "doc-sum" || len(dec.Stages[1]) != 1 || dec.Stages[1][0] != "omega-check" {
		t.Fatalf("unexpected staged DecisionResult: %+v", dec)
	}

	// Execute dynamic staged plan and verify Layer 0 output + DispatchHint flow into Layer 1!
	plan, err := drop.BuildStagedPlan([]*drop.Drop{n1, n2, n3}, dec.Stages, dec.Hints, in)
	if err != nil {
		t.Fatalf("BuildStagedPlan failed: %v", err)
	}
	done := make(chan struct{})
	var finishedCnt int
	orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail {
			mu.Lock()
			finishedCnt++
			if finishedCnt == 2 {
				close(done)
			}
			mu.Unlock()
		}
	})
	<-done

	if !strings.Contains(seenPrev["omega-check"], "out-from-doc-sum") {
		t.Fatalf("expected Layer 1 omega-check to receive Layer 0 PrevOutput, got %q", seenPrev["omega-check"])
	}
	if !strings.Contains(seenHints["omega-check"], "聚焦查 evt_page_open") {
		t.Fatalf("expected DispatchHint injected into omega-check prompt, got:\n%s", seenHints["omega-check"])
	}

	// Verify RefineDispatchMD updates DISPATCH.md and creates DISPATCH.md.bak.
	updatedSpec, summary, err := orch.RefineDispatchMD(context.Background(), dropsDir, "把生产发版改为必弹确认")
	if err != nil {
		t.Fatalf("RefineDispatchMD failed: %v", err)
	}
	if !updatedSpec.IsConfirmOnly("prod-release") || summary != "已将生产发版设为必弹确认" {
		t.Fatalf("unexpected refined spec=%+v summary=%q", updatedSpec, summary)
	}
	if _, err := os.Stat(dispatchPath + ".bak"); err != nil {
		t.Fatalf("expected DISPATCH.md.bak backup created: %v", err)
	}
}

func TestNeighborCatalogPromptInjectionGuardrailsAndPerNodeInputs(t *testing.T) {
	tmp := t.TempDir()
	logsDir := filepath.Join(tmp, "logs")
	rtDir := filepath.Join(tmp, "runtime")

	mustDrop := func(id, raw string) *drop.Drop {
		t.Helper()
		d, err := drop.ParseBytes(id, "", "", []byte(raw))
		if err != nil {
			t.Fatalf("parse %s: %v", id, err)
		}
		return d
	}

	docSum := mustDrop("doc-brief-summary", "---\nname: doc-brief-summary\ntitle: 在线文档速览\ndescription: 总结在线文档\nengine: claude\n---\n## Process\n总结文档。\n")
	omega := mustDrop("event-metric-analysis", "---\nname: event-metric-analysis\ntitle: 事件指标分析\ndescription: 分析 evt_xxx_click 埋点趋势\nengine: claude\n---\n## Process\n查埋点。\n")
	logTriage := mustDrop("gateway-log-triage", "---\nname: gateway-log-triage\ntitle: 日志巡检\ndescription: 查 traceId 异常日志\nengine: claude\n---\n## Process\n查日志。\n")
	qaResolve := mustDrop("qa-conflict-resolver", "---\nname: qa-conflict-resolver\ntitle: QA 冲突解决\ndescription: 解决 qa 分支冲突\nengine: claude\n---\n## Process\n解冲突。\n")

	dispatchSpec, err := drop.ParseDispatchBytes([]byte("---\nconfirm_only: [qa-conflict-resolver]\n---\n"))
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu          sync.Mutex
		seenPrompts = make(map[string]string)
		seenInText  = make(map[string]string)
		seenInFiles = make(map[string]string)
		seenPrev    = make(map[string]string)
	)

	mockClaude := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			p := BuildPrompt(req)
			fileBody := ""
			if req.InputFile != "" {
				if raw, err := os.ReadFile(req.InputFile); err == nil {
					fileBody = string(raw)
				}
			}
			mu.Lock()
			seenPrompts[req.Drop.ID] = p
			seenInText[req.Drop.ID] = req.InputText
			seenInFiles[req.Drop.ID] = fileBody
			seenPrev[req.Drop.ID] = req.PrevOutput
			mu.Unlock()

			if req.Drop.ID == "doc-brief-summary" {
				out := `{"status":"pass","headline":"已完成 PRD 摘要","summary":["定义 2 个核心验收埋点"],"content":"文档全文重点与埋点口径","suggestions":[` +
					`{"drop":"event-metric-analysis","title":"分析埋点 evt_doc_open","input":"evt_doc_open","hint":"对比近7日UV","why":"文档第3节提及"},` +
					`{"drop":"qa-conflict-resolver","title":"检查并解决 QA 冲突","input":"api-gateway","confirm":false},` +
					`{"drop":"ghost-hallucinated-node","title":"幻觉节点","input":"foo"},` +
					`{"drop":"doc-brief-summary","title":"无意义自循环"}` +
					`]}`
				return []byte(out), out, nil
			}
			out := `{"status":"pass","headline":"done-` + req.Drop.ID + `","summary":["ok"]}`
			return []byte(out), out, nil
		},
	}

	orch := NewOrchestrator(logsDir, rtDir, mockClaude)
	catalog := []*drop.Drop{docSum, omega, logTriage, qaResolve}
	orch.SetCatalog(catalog, dispatchSpec)

	// 1. Run doc-brief-summary: verify neighbor catalog injected, hallucinated/self-loop stripped, confirm_only enforced, & RunLog round-trips suggestions.
	plan1, err := drop.BuildPlan(catalog, []string{"doc-brief-summary"}, drop.ClassifyInput(nil, "https://docs.example.com/doc/123", "clipboard"))
	if err != nil {
		t.Fatal(err)
	}
	var gotRes *DropResult
	var gotLogPath string
	done1 := make(chan struct{})
	orch.RunPlan(plan1, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail {
			gotRes = u.Result
			gotLogPath = u.LogPath
			close(done1)
		}
	})
	<-done1

	if !strings.Contains(seenPrompts["doc-brief-summary"], "event-metric-analysis") || strings.Contains(seenPrompts["doc-brief-summary"], "- doc-brief-summary (") {
		t.Fatalf("expected sibling catalog (excluding self) injected into prompt:\n%s", seenPrompts["doc-brief-summary"])
	}
	if gotRes == nil || len(gotRes.Suggestions) != 2 {
		t.Fatalf("expected exactly 2 validated suggestions (ghost & self-loop stripped), got %+v", gotRes)
	}
	if gotRes.Suggestions[0].Drop != "event-metric-analysis" || gotRes.Suggestions[0].Confirm {
		t.Fatalf("expected event-metric-analysis Confirm=false, got %+v", gotRes.Suggestions[0])
	}
	if gotRes.Suggestions[1].Drop != "qa-conflict-resolver" || !gotRes.Suggestions[1].Confirm {
		t.Fatalf("expected confirm_only qa-conflict-resolver forced to Confirm=true, got %+v", gotRes.Suggestions[1])
	}
	parsedLog, err := ParseRunLog(gotLogPath)
	if err != nil || len(parsedLog.Suggestions) != 2 || parsedLog.Suggestions[0].Input != "evt_doc_open" {
		t.Fatalf("expected RunLog to persist & restore Suggestions, err=%v got=%+v", err, parsedLog.Suggestions)
	}

	// 2. Concurrent multi-suggestion run with distinct per-node NodeInputs & NodeHints + shared InitialPrevOutput.
	plan2, err := drop.BuildStagedPlan(
		catalog,
		[][]string{{"event-metric-analysis", "gateway-log-triage"}},
		map[string]string{
			"event-metric-analysis": "核查灰度转化",
			"gateway-log-triage":    "核查 Agent 超时",
		},
		drop.DropInput{Kind: drop.KindText, Source: "suggestion", Summary: "承接继续排查"},
	)
	if err != nil {
		t.Fatal(err)
	}
	plan2.NodeInputs = map[string]string{
		"event-metric-analysis": "evt_assistant_click",
		"gateway-log-triage":    "trace_id=998877",
	}
	plan2.InitialPrevOutput = "[上游「在线文档速览」结论]\n文档全文重点与埋点口径"

	done2 := make(chan struct{})
	var doneCnt int
	orch.RunPlan(plan2, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail {
			mu.Lock()
			doneCnt++
			if doneCnt == 2 {
				close(done2)
			}
			mu.Unlock()
		}
	})
	<-done2

	if seenInText["event-metric-analysis"] != "evt_assistant_click" || seenInFiles["event-metric-analysis"] != "evt_assistant_click" {
		t.Fatalf("expected event-metric-analysis isolated NodeInputs, text=%q file=%q", seenInText["event-metric-analysis"], seenInFiles["event-metric-analysis"])
	}
	if seenInText["gateway-log-triage"] != "trace_id=998877" || seenInFiles["gateway-log-triage"] != "trace_id=998877" {
		t.Fatalf("expected gateway-log-triage isolated NodeInputs, text=%q file=%q", seenInText["gateway-log-triage"], seenInFiles["gateway-log-triage"])
	}
	if !strings.Contains(seenPrev["event-metric-analysis"], "文档全文重点与埋点口径") || !strings.Contains(seenPrompts["gateway-log-triage"], "核查 Agent 超时") {
		t.Fatalf("expected shared InitialPrevOutput & per-node DispatchHint injected")
	}

	// 3. Python onedrop_sdk.py shell script get_registry() + suggest() integration test.
	shellDir := filepath.Join(tmp, "drops", "shell-sug")
	_ = os.MkdirAll(filepath.Join(shellDir, "scripts"), 0o755)
	scriptFile := filepath.Join(shellDir, "scripts", "run.py")
	scriptBody := "#!/usr/bin/env python3\n" +
		"from onedrop_sdk import emit, get_registry, suggest\n" +
		"reg = get_registry()\n" +
		"ids = [r.get('id') for r in reg]\n" +
		"sugs = []\n" +
		"if 'event-metric-analysis' in ids:\n" +
		"    sugs.append(suggest('event-metric-analysis', '查脚本发现的埋点', input='tech_boot_ms', why='脚本检测到指标波动'))\n" +
		"emit('脚本巡检完成', summary=[f'发现邻居 {len(ids)} 个'], suggestions=sugs)\n"
	if err := os.WriteFile(scriptFile, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	shellDrop, err := drop.ParseBytes("shell-sug", shellDir, filepath.Join(shellDir, "DROP.md"), []byte("---\nname: shell-sug\ntitle: 脚本巡检\nengine: shell\nrun_script: ./scripts/run.py\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	catalogWithShell := append(catalog, shellDrop)
	orch.SetCatalog(catalogWithShell, dispatchSpec)
	plan3, err := drop.BuildPlan(catalogWithShell, []string{"shell-sug"}, drop.DropInput{Kind: drop.KindText, Source: "manual", Summary: "巡检"})
	if err != nil {
		t.Fatal(err)
	}
	var shellRes *DropResult
	done3 := make(chan struct{})
	orch.RunPlan(plan3, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail {
			shellRes = u.Result
			close(done3)
		}
	})
	<-done3
	if shellRes == nil || !shellRes.Passed || len(shellRes.Suggestions) != 1 || shellRes.Suggestions[0].Input != "tech_boot_ms" {
		t.Fatalf("expected shell onedrop_sdk suggest() + get_registry() to emit validated suggestion, got %+v", shellRes)
	}
}

func TestHandoffCommandExpandsVarsAndResumesRetainedSession(t *testing.T) {
	home, _ := os.UserHomeDir()
	logsDir := t.TempDir()

	// 1. {{vars.agent_workspace}} + tilde expansion in CWD and retained AGY session via WriteRunLog header.
	dAgy := &drop.Drop{
		ID:     "chat-issue-triage",
		Title:  "智能助手问题排查",
		Engine: "agy",
		Model:  "gemini-4-neon-high",
		CWD:    "{{vars.agent_workspace}}",
	}
	opts := RunOptions{
		DefaultAgent: "claude",
		Vars: map[string]string{
			"agent_workspace": "~/Documents/workspace/demo-agent-workspace",
		},
	}
	agyConvID := "99f27e2b-2ea1-4a60-ab9b-827f3499d07b"
	rawAgyLog := `{"event":"step_update","conversation_id":"` + agyConvID + `","step":{"type":"assistant"}}`
	logAgy, err := WriteRunLog(logsDir, RunRequest{
		PlanID: "p1",
		RunID:  "r1",
		Drop:   dAgy,
	}, "agy", "gemini-4-neon-high", true, DropResult{Status: "fail", Headline: "boom"}, nil, rawAgyLog)
	if err != nil {
		t.Fatal(err)
	}
	writtenAgy, err := os.ReadFile(logAgy)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(writtenAgy), "- External Session ID: `"+agyConvID+"`") {
		t.Fatalf("expected WriteRunLog header to persist External Session ID, got:\n%s", string(writtenAgy))
	}
	cmdAgy := HandoffCommandFor(logAgy, dAgy, opts)
	wantDir := filepath.Join(home, "Documents/workspace/demo-agent-workspace")
	wantAgy := fmt.Sprintf(`cd %q && agy --model "gemini-4-neon-high" -r %q`, wantDir, agyConvID)
	if cmdAgy != wantAgy {
		t.Fatalf("unexpected AGY handoff command:\n got: %s\nwant: %s", cmdAgy, wantAgy)
	}

	// 2. Unresolved template falls back cleanly to expanded DefaultWorkDir or omits cd.
	dMissing := &drop.Drop{ID: "triage", Engine: "agy", CWD: "{{vars.missing}}"}
	cmdFallback := HandoffCommandFor("", dMissing, RunOptions{DefaultWorkDir: "~/Documents/workspace/fallback"})
	if strings.Contains(cmdFallback, "{{") {
		t.Fatalf("unresolved template must never appear in handoff cd: %s", cmdFallback)
	}
	if !strings.HasPrefix(cmdFallback, fmt.Sprintf(`cd %q && agy -i `, filepath.Join(home, "Documents/workspace/fallback"))) {
		t.Fatalf("expected fallback DefaultWorkDir + fresh -i command, got %s", cmdFallback)
	}
	cmdNoCWD := HandoffCommandFor("", dMissing, RunOptions{})
	if strings.HasPrefix(cmdNoCWD, "cd ") {
		t.Fatalf("expected cd omitted when both CWD and DefaultWorkDir are empty/unresolved, got %s", cmdNoCWD)
	}

	// 3. Legacy retained log without header External Session ID still extracts conversation_id from Raw Tail.
	legacyLog := filepath.Join(logsDir, "legacy-agy.md")
	legacyBody := "# OneDrop Run Log\n\n- External Session: retained in external CLI\n\n## Raw Tail\n```\ntruncated...\n{\"event\":\"step_update\",\"conversation_id\":\"" + agyConvID + "\"}\n```\n"
	if err := os.WriteFile(legacyLog, []byte(legacyBody), 0o600); err != nil {
		t.Fatal(err)
	}
	cmdLegacy := HandoffCommandFor(legacyLog, dAgy, opts)
	if cmdLegacy != wantAgy {
		t.Fatalf("expected legacy Raw Tail extraction to emit %q, got %q", wantAgy, cmdLegacy)
	}

	// 4. Zero-trace log must NEVER pass -r even if conversation_id appears in Raw Tail.
	zeroLog := filepath.Join(logsDir, "zero-agy.md")
	zeroBody := "# OneDrop Run Log\n\n- External Session: zero-trace (external CLI session discarded)\n\n## Raw Tail\n```\n{\"conversation_id\":\"" + agyConvID + "\"}\n```\n"
	if err := os.WriteFile(zeroLog, []byte(zeroBody), 0o600); err != nil {
		t.Fatal(err)
	}
	cmdZero := HandoffCommandFor(zeroLog, dAgy, opts)
	if strings.Contains(cmdZero, " -r ") {
		t.Fatalf("zero-trace log must never resume deleted session: %s", cmdZero)
	}
	if !strings.Contains(cmdZero, `agy --model "gemini-4-neon-high" -i `) {
		t.Fatalf("expected fresh -i handoff for zero-trace log, got %s", cmdZero)
	}

	// 5. Retained Claude and Grok logs emit `--resume` / `-r`.
	dClaude := &drop.Drop{ID: "cl", Engine: "claude", Model: "sonnet"}
	logClaude, err := WriteRunLog(logsDir, RunRequest{
		PlanID:    "p2",
		RunID:     "r2",
		Drop:      dClaude,
		SessionID: "claude-sid-123",
	}, "claude", "sonnet", true, DropResult{Status: "pass", Headline: "ok"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	cmdClaude := HandoffCommandFor(logClaude, dClaude, RunOptions{})
	if cmdClaude != `claude --model "sonnet" --resume "claude-sid-123"` {
		t.Fatalf("unexpected claude resume command: %s", cmdClaude)
	}

	dGrok := &drop.Drop{ID: "gk", Engine: "grok", Model: "grok-4.5"}
	logGrok, err := WriteRunLog(logsDir, RunRequest{
		PlanID:    "p3",
		RunID:     "r3",
		Drop:      dGrok,
		SessionID: "grok-sid-456",
	}, "grok", "grok-4.5", true, DropResult{Status: "pass", Headline: "ok"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	cmdGrok := HandoffCommandFor(logGrok, dGrok, RunOptions{})
	if cmdGrok != `grok --model "grok-4.5" -r "grok-sid-456"` {
		t.Fatalf("unexpected grok resume command: %s", cmdGrok)
	}
}

func TestEvaluateResultPreservesQuoteBlock(t *testing.T) {
	d := &drop.Drop{
		ID:         "a-stock-quote",
		Title:      "A股实时行情",
		Mode:       drop.ModeQuick,
		Engine:     "shell",
		Card:       "quote",
		CardBlocks: []string{"quote", "kv"},
	}
	payload := []byte(`{
		"status": "pass",
		"headline": "贵州茅台 现价 13.03 (-5.72%) · 成交 5.23亿",
		"metric": "-5.72%",
		"summary": ["昨收 13.82", "今开 13.41"],
		"blocks": [
			{
				"type": "quote",
				"quote": {
					"symbol": "600519.SH",
					"name": "贵州茅台",
					"market": "A股 · 深证主板",
					"market_color": "cn",
					"status": "交易中",
					"quote_time": "12-15 09:35",
					"price": 13.03,
					"prev_close": 13.82,
					"change": -0.79,
					"change_pct": -5.72,
					"open": 13.41,
					"high": 13.80,
					"low": 13.01,
					"turnover": "5.23亿",
					"turnover_rate": "5.89%",
					"intraday": [
						{"time": "09:30", "price": 13.41, "avg": 13.41, "volume": 48611},
						{"time": "09:35", "price": 13.03, "avg": 13.43, "volume": 27644}
					],
					"candles": [
						{"date": "2026-12-14", "open": 15.10, "high": 15.11, "low": 12.80, "close": 13.82, "volume": 2777058},
						{"date": "2026-12-15", "open": 13.41, "high": 13.80, "low": 13.01, "close": 13.03, "volume": 389347}
					]
				}
			},
			{"type": "kv", "title": "盘口", "items": [{"key": "买一", "value": "13.01"}]}
		]
	}`)

	res := EvaluateResult(context.Background(), d, "", payload, nil, nil)
	if !res.Passed || len(res.Blocks) != 2 || res.Blocks[0].Type != "quote" || res.Blocks[0].Quote == nil {
		t.Fatalf("expected quote + kv blocks preserved, got %+v", res.Blocks)
	}
	q := res.Blocks[0].Quote
	if q.Symbol != "600519.SH" || len(q.Intraday) != 2 || len(q.Candles) != 2 {
		t.Fatalf("unexpected sanitized QuoteBlock: %+v", q)
	}
}

func TestWriteRunLogHistoryLatestPrunesOnlyTargetDrop(t *testing.T) {
	logsDir := t.TempDir()
	stockDrop := &drop.Drop{ID: "stock", Title: "股票行情", History: drop.HistoryLatest}
	alertDrop := &drop.Drop{ID: "stock-alert", Title: "股票预警", History: drop.HistoryAll}

	if _, err := WriteRunLog(logsDir, RunRequest{PlanID: "p1", RunID: "r1", Drop: alertDrop}, "shell", "", false, DropResult{Status: "pass", Headline: "alert-1"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteRunLog(logsDir, RunRequest{PlanID: "p2", RunID: "r2", Drop: stockDrop}, "shell", "", false, DropResult{Status: "pass", Headline: "stock-1"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteRunLog(logsDir, RunRequest{PlanID: "p3", RunID: "r3", Drop: alertDrop}, "shell", "", false, DropResult{Status: "pass", Headline: "alert-2"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteRunLog(logsDir, RunRequest{PlanID: "p4", RunID: "r4", Drop: stockDrop}, "shell", "", false, DropResult{Status: "fail", FailureReason: "timeout", Headline: "stock-2-latest"}, nil, ""); err != nil {
		t.Fatal(err)
	}

	hist := ListRunHistory(logsDir, 20)
	stockCount := 0
	alertCount := 0
	stockHeadline := ""
	for _, rec := range hist {
		switch rec.DropID {
		case "stock":
			stockCount++
			stockHeadline = rec.Headline
		case "stock-alert":
			alertCount++
		}
	}
	if stockCount != 1 || stockHeadline != "stock-2-latest" {
		t.Fatalf("expected strictly 1 newest log (stock-2-latest) for history:latest drop stock, got count=%d headline=%q", stockCount, stockHeadline)
	}
	if alertCount != 2 {
		t.Fatalf("expected prefix-similar drop stock-alert logs untouched (2), got %d", alertCount)
	}
}

func TestRunLiveBlockScenarios(t *testing.T) {
	dropDir := t.TempDir()
	scriptsDir := filepath.Join(dropDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Multi-block script + env injection + block filtering + noop on interval.
	multiSH := filepath.Join(scriptsDir, "live.sh")
	multiSrc := `#!/bin/bash
if [ "$ONEDROP_LIVE_REASON" = "interval" ] && [ "$ONEDROP_PARAM_STOCK" = "noop" ]; then
  echo '{"noop": true}'
  exit 0
fi
printf '{"status":"pass","metric":"+3.21%%","headline":"%s %s","blocks":[{"type":"kv","items":[{"key":"参数","value":"%s"}]},{"type":"snippet","code":"filtered-out"}]}\n' \
  "$ONEDROP_PARAM_STOCK" "$ONEDROP_INPUT_TEXT" "$ONEDROP_PARAM_STOCK"
`
	if err := os.WriteFile(multiSH, []byte(multiSrc), 0o755); err != nil {
		t.Fatal(err)
	}

	// 2. Single-block shorthand script.
	singleSH := filepath.Join(scriptsDir, "single.sh")
	if err := os.WriteFile(singleSH, []byte("#!/bin/bash\necho '{\"type\":\"metrics\",\"metrics\":[{\"label\":\"CPU\",\"value\":\"12%\"}]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 3. Slow script with child subprocess to verify < 200ms PGID timeout kill.
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	slowSH := filepath.Join(scriptsDir, "slow.sh")
	slowSrc := fmt.Sprintf("#!/bin/bash\nsleep 30 &\necho $! > %q\nwait\n", pidFile)
	if err := os.WriteFile(slowSH, []byte(slowSrc), 0o755); err != nil {
		t.Fatal(err)
	}

	d := &drop.Drop{
		ID:   "live-demo",
		Name: "live-demo",
		Dir:  dropDir,
	}
	spec := drop.LiveBlockSpec{
		ID:         "slot-a",
		Blocks:     []string{"kv"},
		Source:     "./scripts/live.sh",
		TimeoutSec: 5,
	}

	// Normal open fetch filters out unrequested snippet block and passes params + input text.
	res, err := RunLiveBlock(context.Background(), LiveBlockRequest{
		Drop:      d,
		Spec:      spec,
		Reason:    "open",
		Params:    map[string]string{"stock": "上证指数"},
		InputText: "实时",
	})
	if err != nil {
		t.Fatalf("RunLiveBlock open failed: %v", err)
	}
	if res.Noop || res.Metric != "+3.21%" || res.Headline != "上证指数 实时" {
		t.Fatalf("unexpected LiveBlockResult header/noop: %+v", res)
	}
	if len(res.Blocks) != 1 || res.Blocks[0].Type != "kv" || len(res.Blocks[0].Items) != 1 || res.Blocks[0].Items[0].Value != "上证指数" {
		t.Fatalf("expected filtered single kv block with param value, got %+v", res.Blocks)
	}

	// Noop response skips update cleanly.
	noopRes, err := RunLiveBlock(context.Background(), LiveBlockRequest{
		Drop:   d,
		Spec:   spec,
		Reason: "interval",
		Params: map[string]string{"stock": "noop"},
	})
	if err != nil || !noopRes.Noop {
		t.Fatalf("expected noop=true without error, got res=%+v err=%v", noopRes, err)
	}

	// Single-block JSON shorthand.
	singleRes, err := RunLiveBlock(context.Background(), LiveBlockRequest{
		Drop: d,
		Spec: drop.LiveBlockSpec{ID: "slot-b", Blocks: []string{"metrics"}, Source: "./scripts/single.sh", TimeoutSec: 5},
	})
	if err != nil || len(singleRes.Blocks) != 1 || singleRes.Blocks[0].Type != "metrics" {
		t.Fatalf("expected single metrics block, got res=%+v err=%v", singleRes, err)
	}

	// Timeout PGID kill < 250ms and no surviving orphan child.
	start := time.Now()
	_, timeoutErr := RunLiveBlock(context.Background(), LiveBlockRequest{
		Drop: d,
		Spec: drop.LiveBlockSpec{ID: "slot-slow", Blocks: []string{"kv"}, Source: "./scripts/slow.sh", TimeoutSec: 1},
	})
	elapsed := time.Since(start)
	if timeoutErr == nil {
		t.Fatal("expected timeout error on slow script")
	}
	if elapsed > 1400*time.Millisecond {
		t.Fatalf("timeout took too long (%s), PGID kill may be slow", elapsed)
	}
	if rawPID, rErr := os.ReadFile(pidFile); rErr == nil {
		if childPID, cErr := strconv.Atoi(strings.TrimSpace(string(rawPID))); cErr == nil && childPID > 0 {
			time.Sleep(40 * time.Millisecond)
			if err := syscall.Kill(childPID, 0); err == nil {
				_ = syscall.Kill(childPID, syscall.SIGKILL)
				t.Fatalf("orphan child process %d survived PGID kill", childPID)
			}
		}
	}

	// Path traversal rejection.
	if _, err := RunLiveBlock(context.Background(), LiveBlockRequest{
		Drop: d,
		Spec: drop.LiveBlockSpec{ID: "evil", Blocks: []string{"kv"}, Source: "../outside.sh"},
	}); err == nil {
		t.Fatal("expected path traversal rejection")
	}
}

func TestForgeAndRefineWriteDiagnosticLogsOnFailure(t *testing.T) {
	dropsDir := t.TempDir()
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	orch := NewOrchestrator(logsDir, runtimeDir, &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			if req.Drop != nil && req.Drop.ID == "refine-dispatch" {
				return []byte(`{"dispatch_md":"---\nmanual_only: [missing-node]\n---\n","summary":"bad"}`), "raw-dispatch-log", nil
			}
			return []byte(`not-valid-json`), "raw-agent-stderr: permission denied", nil
		},
	})
	orch.SetOptions(RunOptions{DefaultAgent: "claude", DecisionAgent: "claude"})

	// 1. ForgeDrop failure persists a full markdown run log and returns AuthoringError.
	_, err := orch.ForgeDrop(context.Background(), dropsDir, "做一个测试节点", "")
	if err == nil {
		t.Fatal("expected ForgeDrop error")
	}
	var authErr *AuthoringError
	if !errors.As(err, &authErr) || authErr.LogPath == "" {
		t.Fatalf("expected AuthoringError with LogPath, got %T (%v)", err, err)
	}
	if raw, rErr := os.ReadFile(authErr.LogPath); rErr != nil || !strings.Contains(string(raw), "raw-agent-stderr") {
		t.Fatalf("expected forge diagnostic log to contain rawLog, err=%v content=%q", rErr, string(raw))
	}

	// 2. RefineDrop failure persists diagnostic log too.
	sampleDir := filepath.Join(dropsDir, "sample-node")
	if err := os.MkdirAll(sampleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dropPath := filepath.Join(sampleDir, "DROP.md")
	if err := os.WriteFile(dropPath, []byte("---\nname: sample-node\ntitle: 样例\ndescription: d\n---\n## Process\nok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := drop.ParseFile(dropPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = orch.RefineDrop(context.Background(), d, "改成 sticky")
	if err == nil || !errors.As(err, &authErr) || authErr.LogPath == "" {
		t.Fatalf("expected RefineDrop AuthoringError with LogPath, got %v", err)
	}

	// 3. RefineDispatchMD validation error persists diagnostic log too.
	_, _, err = orch.RefineDispatchMD(context.Background(), dropsDir, "禁用 missing-node")
	if err == nil || !errors.As(err, &authErr) || authErr.LogPath == "" {
		t.Fatalf("expected RefineDispatchMD AuthoringError with LogPath, got %v", err)
	}
	if hist := ListRunHistory(logsDir, 10); len(hist) != 3 {
		t.Fatalf("expected 3 authoring failure records in ListRunHistory, got %d", len(hist))
	}
}

func TestRunLogSummaryAndClearScopes(t *testing.T) {
	logsDir := t.TempDir()
	now := time.Now()

	logDrop := &drop.Drop{ID: "log", Title: "日志抽取"}
	logStatsDrop := &drop.Drop{ID: "log-stats", Title: "日志统计"}
	stockDrop := &drop.Drop{ID: "stock-quote", Title: "A股实时行情"}

	// Non-.md file must never be counted or deleted by log cleaners.
	readmePath := filepath.Join(logsDir, "README.txt")
	if err := os.WriteFile(readmePath, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	pLog1, err := WriteRunLog(logsDir, RunRequest{PlanID: "p1", RunID: "r1", Drop: logDrop}, "shell", "", false, DropResult{Passed: true, Status: "pass", Headline: "log-1"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pLog2, err := WriteRunLog(logsDir, RunRequest{PlanID: "p2", RunID: "r2", Drop: logDrop}, "shell", "", false, DropResult{Passed: true, Status: "pass", Headline: "log-2"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pStats, err := WriteRunLog(logsDir, RunRequest{PlanID: "p3", RunID: "r3", Drop: logStatsDrop}, "shell", "", false, DropResult{Passed: true, Status: "pass", Headline: "stats-1"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pStockOld, err := WriteRunLog(logsDir, RunRequest{PlanID: "p4", RunID: "r4", Drop: stockDrop}, "shell", "", false, DropResult{Passed: true, Status: "pass", Headline: "stock-old"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pStockNew, err := WriteRunLog(logsDir, RunRequest{PlanID: "p5", RunID: "r5", Drop: stockDrop}, "shell", "", false, DropResult{Passed: true, Status: "pass", Headline: "stock-new"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	oldTime := now.Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(pStockOld, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	sum := SummarizeRunLogs(logsDir, now)
	if sum.TotalCount != 5 || sum.TotalBytes <= 0 {
		t.Fatalf("expected 5 logs with positive bytes, got %+v", sum)
	}
	if sum.Older7Count != 1 {
		t.Fatalf("expected 1 log older than 7 days, got %d", sum.Older7Count)
	}
	if sum.ByDropCount["log"] != 2 || sum.ByDropCount["log-stats"] != 1 || sum.ByDropCount["stock-quote"] != 2 {
		t.Fatalf("unexpected per-drop counts: %+v", sum.ByDropCount)
	}

	// 1. ClearDropRunLogs("log") removes ONLY "log" logs, leaving prefix-sharing "log-stats" intact.
	removed, freed, err := ClearDropRunLogs(logsDir, "log")
	if err != nil || removed != 2 || freed <= 0 {
		t.Fatalf("ClearDropRunLogs(log) failed: removed=%d freed=%d err=%v", removed, freed, err)
	}
	for _, gone := range []string{pLog1, pLog2} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s deleted", gone)
		}
	}
	for _, kept := range []string{pStats, pStockOld, pStockNew, readmePath} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s preserved, err=%v", kept, err)
		}
	}

	// 2. ClearRunLogsBefore removes ONLY the 10-day-old stock log.
	removedOld, freedOld, err := ClearRunLogsBefore(logsDir, now.Add(-7*24*time.Hour))
	if err != nil || removedOld != 1 || freedOld <= 0 {
		t.Fatalf("ClearRunLogsBefore failed: removed=%d freed=%d err=%v", removedOld, freedOld, err)
	}
	if _, err := os.Stat(pStockOld); !os.IsNotExist(err) {
		t.Fatalf("expected 10-day-old log %s deleted", pStockOld)
	}
	if _, err := os.Stat(pStockNew); err != nil {
		t.Fatalf("expected recent stock log preserved, err=%v", err)
	}

	// 3. ClearAllRunLogs removes remaining .md logs while keeping README.txt.
	removedAll, freedAll, err := ClearAllRunLogs(logsDir)
	if err != nil || removedAll != 2 || freedAll <= 0 {
		t.Fatalf("ClearAllRunLogs failed: removed=%d freed=%d err=%v", removedAll, freedAll, err)
	}
	if left := ListRunLogs(logsDir, 0); len(left) != 0 {
		t.Fatalf("expected 0 .md logs after ClearAllRunLogs, got %d", len(left))
	}
	if _, err := os.Stat(readmePath); err != nil {
		t.Fatalf("expected non-.md file %s preserved, err=%v", readmePath, err)
	}
}

func TestSchemaPruningAndEffortArg(t *testing.T) {
	no := false
	d := &drop.Drop{
		ID:          "doc-summary",
		Title:       "文档速览",
		Mode:        drop.ModeQuick,
		Card:        "briefing",
		CardBlocks:  []string{"callout", "kv", "checklist", "links"},
		SuggestNext: &no,
		Effort:      "low",
		Process:     "总结文档",
	}

	pruned := SchemaForDrop(d)
	if len(pruned) >= len(QuickSchemaJSON) {
		t.Fatalf("expected pruned schema (%d bytes) to be smaller than full QuickSchemaJSON (%d bytes)", len(pruned), len(QuickSchemaJSON))
	}
	for _, unexpected := range []string{`"suggestions"`, `"quote"`, `"intraday"`, `"candles"`, `"diff_lines"`} {
		if strings.Contains(pruned, unexpected) {
			t.Fatalf("pruned schema leaked unexpected key %s: %s", unexpected, pruned)
		}
	}
	for _, expected := range []string{`"items"`, `"checklist"`, `"links"`, `"text"`} {
		if !strings.Contains(pruned, expected) {
			t.Fatalf("pruned schema missing expected key %s", expected)
		}
	}

	// Standard quick drop uses Markdown-first mode (no --json-schema, no JSON/block wrapper).
	if NeedsStructuredSchema(RunRequest{Drop: d}) {
		t.Fatal("expected standard mode:quick drop to skip --json-schema")
	}
	mdPrompt := BuildPrompt(RunRequest{Drop: d, NeighborCatalog: "- other: other"})
	if strings.Contains(mdPrompt, "Node Registry") || strings.Contains(mdPrompt, "Return ONLY valid JSON") || strings.Contains(mdPrompt, "Native Card Layout") {
		t.Fatalf("markdown-first prompt leaked JSON/card boilerplate or opted-out registry:\n%s", mdPrompt)
	}
	if !strings.Contains(mdPrompt, "well-structured Markdown") {
		t.Fatalf("expected markdown-first prompt instruction, got:\n%s", mdPrompt)
	}

	// Structured drop (e.g. auto_relay / verified / actions) keeps pruned schema & block hints.
	dStructured := *d
	dStructured.AutoRelay = true
	if !NeedsStructuredSchema(RunRequest{Drop: &dStructured}) {
		t.Fatal("expected auto_relay drop to require structured schema")
	}
	structPrompt := BuildPrompt(RunRequest{Drop: &dStructured, NeighborCatalog: "- other: other"})
	if strings.Contains(structPrompt, "bars (") || strings.Contains(structPrompt, "diff_title") {
		t.Fatalf("pruned structured prompt leaked unused blocks:\n%s", structPrompt)
	}
	if !strings.Contains(structPrompt, "callout (") || !strings.Contains(structPrompt, "kv (") {
		t.Fatalf("pruned structured prompt missing expected block hints:\n%s", structPrompt)
	}

	// ClaudeCodeAdapter must pass --effort low and omit --json-schema for quick Markdown-first drop.
	tmp := t.TempDir()
	argsOut := filepath.Join(tmp, "args.txt")
	fakeClaude := filepath.Join(tmp, "claude")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsOut + "\nprintf '%s\\n' '{\"type\":\"result\",\"result\":\"# 协作文档摘要\\n\\n- 要点一\\n- 要点二\\n\\n[原文](https://docs.example.com/knowledge/1/2)\"}'\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	adapter := &ClaudeCodeAdapter{Binary: fakeClaude, ProjectsDir: filepath.Join(tmp, "projects")}
	out, _, err := adapter.Run(context.Background(), RunRequest{Drop: d}, nil)
	if err != nil {
		t.Fatalf("adapter.Run failed: %v", err)
	}
	rawArgs, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawArgs), "--effort\nlow\n") {
		t.Fatalf("expected --effort low in claude args, got:\n%s", string(rawArgs))
	}
	if strings.Contains(string(rawArgs), "--json-schema") {
		t.Fatalf("expected quick Markdown-first drop to omit --json-schema, got:\n%s", string(rawArgs))
	}

	// EvaluateResult natively turns plain Markdown + optional onedrop-suggestions into structured DropResult.
	mdWithSug := string(out) + "\n\n```onedrop-suggestions\n[{\"drop\":\"qa-conflict-resolver\",\"title\":\"解冲突\",\"input\":\"fix\"}]\n```"
	dAllowSug := *d
	dAllowSug.SuggestNext = nil
	res := EvaluateResult(context.Background(), &dAllowSug, "", []byte(mdWithSug), nil, nil)
	if !res.Passed || res.Status != "pass" {
		t.Fatalf("expected Markdown result to pass, got %+v", res)
	}
	if res.Headline != "协作文档摘要" {
		t.Fatalf("expected clean headline without #, got %q", res.Headline)
	}
	if len(res.Summary) != 2 || res.Summary[0] != "要点一" {
		t.Fatalf("unexpected extracted summary bullets: %+v", res.Summary)
	}
	if len(res.Links) != 1 || res.Links[0].Value != "https://docs.example.com/knowledge/1/2" {
		t.Fatalf("unexpected extracted links: %+v", res.Links)
	}
	if len(res.Blocks) != 1 || res.Blocks[0].Type != "markdown" || strings.Contains(res.Blocks[0].Markdown, "onedrop-suggestions") {
		t.Fatalf("expected single clean markdown block with suggestions fence stripped, got %+v", res.Blocks)
	}
	if len(res.Suggestions) != 1 || res.Suggestions[0].Drop != "qa-conflict-resolver" {
		t.Fatalf("expected parsed trailing suggestions, got %+v", res.Suggestions)
	}
}

func TestClaudeToolSearchLoopBreakerRetriesDirectTools(t *testing.T) {
	tmp := t.TempDir()
	retryArgsPath := filepath.Join(tmp, "retry-args.txt")
	fakeClaude := filepath.Join(tmp, "claude")
	script := `#!/bin/sh
case "$*" in
  *ENABLE_TOOL_SEARCH*)
    printf '%s\n' "$@" > ` + retryArgsPath + `
    printf '%s\n' '{"type":"result","result":"# 成功直连\n\n- 已绕过 ToolSearch 循环"}'
    exit 0
    ;;
esac
i=0
while [ "$i" -lt 10 ]; do
  printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"ToolSearch","input":{"query":"select:mcp__Docs__readContent"}}]}}'
  i=$((i + 1))
done
sleep 5
`
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	adapter := &ClaudeCodeAdapter{Binary: fakeClaude, ProjectsDir: filepath.Join(tmp, "projects")}
	d := &drop.Drop{ID: "doc-summary", Title: "文档速览", Mode: drop.ModeQuick, MCP: "inherit", Process: "read"}
	start := time.Now()
	out, _, err := adapter.Run(context.Background(), RunRequest{Drop: d, SessionID: "sid-loop-1"}, nil)
	if err != nil {
		t.Fatalf("expected loop breaker auto-retry to succeed, got err=%v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("expected loop breaker to cancel within < 3s, took %v", elapsed)
	}
	if !strings.Contains(string(out), "成功直连") {
		t.Fatalf("unexpected retry output: %q", string(out))
	}
	rawRetryArgs, err := os.ReadFile(retryArgsPath)
	if err != nil {
		t.Fatalf("expected retry args written: %v", err)
	}
	if !strings.Contains(string(rawRetryArgs), `{"env":{"ENABLE_TOOL_SEARCH":"false"}}`) {
		t.Fatalf("expected retry to pass ENABLE_TOOL_SEARCH=false settings, got:\n%s", string(rawRetryArgs))
	}
	if strings.Contains(string(rawRetryArgs), "--session-id") {
		t.Fatalf("expected retry to omit stale --session-id, got:\n%s", string(rawRetryArgs))
	}
}
