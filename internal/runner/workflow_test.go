package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"onedrop/internal/drop"
)

func TestWorkflowZeroTokenShortCircuitSkipsAllAgents(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	wf := `phase("预筛")
if "ERROR" not in open(INPUT.file).read():
    finish(headline="0 异常跳过", metric="0T", summary=["纯 Python 短路，零 Agent 消耗"])
await agent("should never run", engine="grok")
`
	_ = os.WriteFile(filepath.Join(dir, "scripts", "workflow.py"), []byte(wf), 0o644)
	d, err := drop.ParseBytes("wf-zero", dir, filepath.Join(dir, "DROP.md"), []byte("---\nname: wf-zero\ntitle: 零成本预筛\n---\n## Process\n预筛\n"))
	if err != nil {
		t.Fatalf("ParseBytes auto-detect workflow.py failed: %v", err)
	}
	if !d.IsWorkflow() {
		t.Fatalf("expected auto-detected engine=workflow, got %q", d.Engine)
	}

	var calls atomic.Int32
	grokMock := &mockAdapter{
		name: "grok",
		fn: func(_ context.Context, _ RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			calls.Add(1)
			return []byte(`{"result":"unexpected"}`), "", nil
		},
	}

	cleanLog := filepath.Join(t.TempDir(), "clean.log")
	_ = os.WriteFile(cleanLog, []byte("INFO everything healthy\n"), 0o644)

	orch := NewOrchestrator(t.TempDir(), t.TempDir(), grokMock)
	plan, err := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.ClassifyInput([]string{cleanLog}, "", "drop"))
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan NodeUpdate, 1)
	orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail {
			done <- u
		}
	})
	u := <-done
	if u.Status != StatusPass || u.Result == nil || u.Result.Metric != "0T" {
		t.Fatalf("expected 0T pass, got %+v", u)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 agent calls on short-circuit, got %d", calls.Load())
	}
}

func TestWorkflowCrossVendorMultiAgentDrivenByDropMDIndependentOfGlobalSettings(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "references"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "references", "checklist.md"), []byte("# Checklist\nCheck 503\n"), 0o644)

	wf := `phase("并发扫描")
assert len(INPUT.references) == 1 and INPUT.references[0].name == "checklist.md"
items = ["svc-a", "svc-b"]
scans = await parallel(items, lambda s: agent(f"scan {s}", role="scanner", schema={"type": "string"}))
phase("跨引擎终审")
final = await agent(f"merge: {scans}", role="reviewer", schema=RESULT_SCHEMA)
finish(**final)
`
	_ = os.WriteFile(filepath.Join(dir, "scripts", "workflow.py"), []byte(wf), 0o644)

	dropMD := `---
name: multi-vendor-wf
title: 跨厂商混编测试
engine: workflow
run_script: ./scripts/workflow.py
keep_session: false
agents:
  scanner:
    engine: grok
    model: grok-4.5
    keep_session: false
  reviewer:
    engine: claude
    model: sonnet
    keep_session: true
---
## Process
并行用 grok-4.5 扫描，再由 claude sonnet 汇总。
`
	d, err := drop.ParseBytes("multi-vendor-wf", dir, filepath.Join(dir, "DROP.md"), []byte(dropMD))
	if err != nil {
		t.Fatal(err)
	}
	if badge := d.EngineBadge("agy"); badge != "WF·claude+grok" {
		t.Fatalf("expected static workflow engine badge WF·claude+grok, got %q", badge)
	}

	type seenCall struct {
		engine      string
		model       string
		keepSession bool
		hasRef      bool
	}
	var (
		mu       sync.Mutex
		calls    []seenCall
		subEvs   []SubAgentEvent
		stepTxts []string
	)
	record := func(eng string, req RunRequest) {
		mu.Lock()
		calls = append(calls, seenCall{
			engine:      eng,
			model:       req.Model,
			keepSession: req.KeepSession,
			hasRef:      strings.Contains(req.Drop.Process, "checklist.md"),
		})
		mu.Unlock()
	}

	grokMock := &mockAdapter{
		name: "grok",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			record("grok", req)
			return []byte(`{"result":"found 503"}`), "", nil
		},
	}
	claudeMock := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			record("claude", req)
			out, _ := json.Marshal(map[string]any{
				"headline": "双引擎汇总完成",
				"metric":   "2 节点",
				"summary":  []string{"grok 并发扫描 2 服务", "claude sonnet 终审完成"},
				"content":  "merged ok",
			})
			return out, "", nil
		},
	}

	orch := NewOrchestrator(t.TempDir(), t.TempDir(), grokMock, claudeMock)
	// Deliberately set global defaults to completely different values (agy / opus / keep_session=true)
	// to prove DROP.md agents: & keep_session override global Settings 100%!
	orch.SetOptions(RunOptions{DefaultAgent: "agy", Model: "opus", KeepSession: true})

	plan, err := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.DropInput{Kind: drop.KindText, Text: "run"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan NodeUpdate, 1)
	orch.RunPlan(plan, func(u NodeUpdate) {
		mu.Lock()
		if u.Step != nil {
			stepTxts = append(stepTxts, u.Step.Text)
		}
		if u.SubAgent != nil {
			subEvs = append(subEvs, *u.SubAgent)
		}
		mu.Unlock()
		if u.Status == StatusPass || u.Status == StatusFail {
			done <- u
		}
	})

	u := <-done
	if u.Status != StatusPass || u.Result == nil || u.Result.Headline != "双引擎汇总完成" {
		t.Fatalf("expected PASS with merged headline, got %+v", u)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 {
		t.Fatalf("expected 3 sub-agent calls (2 grok + 1 claude), got %d: %+v", len(calls), calls)
	}
	grokCount, claudeCount := 0, 0
	for _, c := range calls {
		if !c.hasRef {
			t.Fatalf("expected on-demand reference path injected into sub-agent prompt: %+v", c)
		}
		switch c.engine {
		case "grok":
			grokCount++
			if c.model != "grok-4.5" || c.keepSession {
				t.Fatalf("expected grok-4.5 with keep_session=false from DROP.md, got %+v", c)
			}
		case "claude":
			claudeCount++
			if c.model != "sonnet" || !c.keepSession {
				t.Fatalf("expected claude sonnet with keep_session=true from DROP.md, got %+v", c)
			}
		}
	}
	if grokCount != 2 || claudeCount != 1 {
		t.Fatalf("expected 2 grok + 1 claude calls, got grok=%d claude=%d", grokCount, claudeCount)
	}
	if len(subEvs) < 6 {
		t.Fatalf("expected running+pass SubAgentEvents for 3 sub-agents, got %d", len(subEvs))
	}
}

func TestWorkflowEnforcesMaxSubAgentsQuotaGuardrail(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	wf := `for i in range(5):
    await agent(f"step {i}", engine="grok")
finish(headline="should not reach")
`
	_ = os.WriteFile(filepath.Join(dir, "scripts", "workflow.py"), []byte(wf), 0o644)
	d, err := drop.ParseBytes("wf-cap", dir, filepath.Join(dir, "DROP.md"), []byte("---\nname: wf-cap\nmax_sub_agents: 2\n---\n## Process\ncap\n"))
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	grokMock := &mockAdapter{
		name: "grok",
		fn: func(_ context.Context, _ RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			calls.Add(1)
			return []byte(`{"result":"ok"}`), "", nil
		},
	}

	orch := NewOrchestrator(t.TempDir(), t.TempDir(), grokMock)
	plan, _ := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.DropInput{Kind: drop.KindText})
	done := make(chan NodeUpdate, 1)
	orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusPass || u.Status == StatusFail {
			done <- u
		}
	})
	u := <-done
	if u.Status != StatusFail {
		t.Fatalf("expected FAIL when exceeding max_sub_agents=2, got %+v", u)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected exactly 2 calls before guardrail triggered, got %d", calls.Load())
	}
}

func TestWorkflowCancelTerminatesFast(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	wf := `await asyncio.sleep(30)
finish(headline="never")
`
	_ = os.WriteFile(filepath.Join(dir, "scripts", "workflow.py"), []byte(wf), 0o644)
	d, err := drop.ParseBytes("wf-cancel", dir, filepath.Join(dir, "DROP.md"), []byte("---\nname: wf-cancel\n---\n## Process\nsleep\n"))
	if err != nil {
		t.Fatal(err)
	}
	orch := NewOrchestrator(t.TempDir(), t.TempDir())
	plan, _ := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.DropInput{Kind: drop.KindText})
	done := make(chan NodeUpdate, 1)
	planID := orch.RunPlan(plan, func(u NodeUpdate) {
		if u.Status == StatusCanceled || u.Status == StatusFail || u.Status == StatusPass {
			done <- u
		}
	})
	time.Sleep(150 * time.Millisecond)
	start := time.Now()
	orch.CancelPlan(planID)
	u := <-done
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("workflow cancel too slow: %v", elapsed)
	}
	if u.Status != StatusCanceled {
		t.Fatalf("expected StatusCanceled, got %+v", u)
	}
}
