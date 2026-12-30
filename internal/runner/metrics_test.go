package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"onedrop/internal/drop"
)

func TestExtractUsageFromRawLogAllEngines(t *testing.T) {
	claudeLog := stringsJoinLines(
		`{"type":"system","subtype":"init","session_id":"s1"}`,
		`{"type":"result","subtype":"success","duration_ms":7638,"total_cost_usd":0.1104,"usage":{"input_tokens":25017,"cache_creation_input_tokens":1200,"cache_read_input_tokens":512,"output_tokens":515,"output_tokens_details":{"thinking_tokens":80}}}`,
	)
	cu := ExtractUsageFromRawLog(claudeLog)
	if cu.Input != 25017 || cu.Output != 515 || cu.CacheWrite != 1200 || cu.CacheRead != 512 || cu.Thinking != 80 || cu.CostUSD != 0.1104 {
		t.Fatalf("unexpected claude usage: %+v", cu)
	}
	if cu.Net() != 26732 {
		t.Fatalf("expected claude net=26732, got %d", cu.Net())
	}
	if d := ExtractDurationFromRunLog(claudeLog); d != 7638*time.Millisecond {
		t.Fatalf("expected claude duration 7638ms, got %v", d)
	}

	grokLog := `{"type":"result","subtype":"success","duration_ms":50113,"usage":{"inputTokens":45496,"outputTokens":4559,"cacheReadTokens":838016,"cacheWriteTokens":200,"reasoningTokens":1247}}`
	gu := ExtractUsageFromRawLog(grokLog)
	if gu.Input != 45496 || gu.Output != 4559 || gu.CacheRead != 838016 || gu.CacheWrite != 200 || gu.Thinking != 1247 {
		t.Fatalf("unexpected grok usage: %+v", gu)
	}
	if gu.Net() != 50255 {
		t.Fatalf("expected grok net=50255, got %d", gu.Net())
	}

	agyLog := `{"event":"result","result":{"status":"SUCCESS","duration_seconds":76.218,"usage":{"input_tokens":53473,"output_tokens":6255,"thinking_tokens":4768,"cache_read_tokens":210522}}}`
	au := ExtractUsageFromRawLog(agyLog)
	if au.Input != 53473 || au.Output != 6255 || au.CacheRead != 210522 || au.Thinking != 4768 {
		t.Fatalf("unexpected agy usage: %+v", au)
	}
	if d := ExtractDurationFromRunLog(agyLog); d < 76*time.Second || d > 77*time.Second {
		t.Fatalf("expected agy duration ~76.2s, got %v", d)
	}

	codexLog := stringsJoinLines(
		`{"type":"turn.completed","usage":{"input_tokens":12000,"cached_input_tokens":8000,"output_tokens":300}}`,
		`{"type":"turn.completed","usage":{"input_tokens":5000,"cached_input_tokens":3000,"output_tokens":200}}`,
		`not json garbage line`,
	)
	xu := ExtractUsageFromRawLog(codexLog)
	if xu.Input != 6000 || xu.CacheRead != 11000 || xu.Output != 500 || xu.Net() != 6500 {
		t.Fatalf("unexpected codex usage (uncached input subtraction): %+v", xu)
	}
}

func TestJSONLMetricsStoreMonthlyShardAndQuery(t *testing.T) {
	dir := t.TempDir()
	store := NewJSONLMetricsStore(dir)

	nov := time.Date(2026, 11, 20, 10, 0, 0, 0, time.Local)
	dec1 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)
	dec2 := time.Date(2026, 12, 14, 15, 0, 0, 0, time.Local)

	if err := store.Append(RunMetric{TS: nov, DropID: "old-node", Engine: "claude", Status: "pass", DurationMs: 1200, Usage: TokenUsage{Input: 100, Output: 50}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(RunMetric{TS: dec1, DropID: "mid-node", Engine: "grok", Status: "warn", DurationMs: 3400, Usage: TokenUsage{Input: 500, Output: 100}}); err != nil {
		t.Fatal(err)
	}
	// Inject a corrupt line into 2026-12.jsonl to verify resilient parsing.
	decFile := filepath.Join(dir, "2026-12.jsonl")
	f, err := os.OpenFile(decFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{corrupt truncated json\n")
	_ = f.Close()

	// Fresh store instance reloads from disk cleanly.
	reloaded := NewJSONLMetricsStore(dir)
	decOnly, err := reloaded.Query(time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if len(decOnly) != 1 || decOnly[0].DropID != "mid-node" {
		t.Fatalf("expected 1 dec record after skipping corrupt line, got %+v", decOnly)
	}

	// Appending after partial month load must neither lose nor duplicate records when querying All.
	if err := reloaded.Append(RunMetric{TS: dec2, DropID: "new-node", Engine: "shell", Status: "pass", DurationMs: 400}); err != nil {
		t.Fatal(err)
	}
	all, err := reloaded.Query(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 total records across Nov+Dec, got %d: %+v", len(all), all)
	}
}

func TestJSONLMetricsStoreConcurrentRace(t *testing.T) {
	store := NewJSONLMetricsStore(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = store.Append(RunMetric{
				TS:         time.Now(),
				DropID:     "concurrent-node",
				Engine:     "shell",
				Status:     "pass",
				DurationMs: int64(100 + idx),
			})
			_, _ = store.Query(time.Time{})
		}(i)
	}
	wg.Wait()
	all, err := store.Query(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 16 {
		t.Fatalf("expected 16 records, got %d", len(all))
	}
}

func TestBackfillFromLogsIfEmptyAndIdempotent(t *testing.T) {
	logsDir := t.TempDir()
	metricsDir := t.TempDir()

	rawLog := `{"type":"result","duration_ms":12500,"total_cost_usd":0.05,"usage":{"input_tokens":1000,"output_tokens":200,"cache_read_input_tokens":4000,"cache_creation_input_tokens":100}}`
	req := RunRequest{
		PlanID: "p1",
		RunID:  "r1",
		Drop: &drop.Drop{
			ID:    "doc-summary",
			Title: "文档速览",
		},
	}
	if _, err := WriteRunLogWithMetrics(logsDir, req, "claude", "sonnet", false, DropResult{
		Passed:   true,
		Status:   "pass",
		Headline: "ok",
	}, []StepEvent{{At: 12500 * time.Millisecond, Text: "完成"}}, rawLog, 12500*time.Millisecond, ExtractUsageFromRawLog(rawLog)); err != nil {
		t.Fatal(err)
	}

	store := NewJSONLMetricsStore(metricsDir)
	n, err := store.BackfillFromLogsIfEmpty(logsDir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected 1 backfilled record, got %d", n)
	}
	// Second run must be a no-op since *.jsonl already exists.
	n2, err := store.BackfillFromLogsIfEmpty(logsDir)
	if err != nil || n2 != 0 {
		t.Fatalf("expected idempotent backfill=0, got %d err=%v", n2, err)
	}
	recs, err := store.Query(time.Time{})
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 queried record, got %+v err=%v", recs, err)
	}
	if !recs[0].Backfilled || recs[0].Usage.Net() != 1300 || recs[0].Usage.CacheRead != 4000 || recs[0].DurationMs != 12500 {
		t.Fatalf("unexpected backfilled metric: %+v", recs[0])
	}
}

func TestAggregateStatsAndSorting(t *testing.T) {
	now := time.Date(2026, 12, 14, 17, 0, 0, 0, time.Local)
	installed := []*drop.Drop{
		{ID: "node-a", Title: "日志巡检", Engine: "grok", Model: "grok-4.5"},
		{ID: "node-b", Title: "冲突检查", Engine: "shell"},
	}
	records := []RunMetric{
		{TS: now.Add(-2 * time.Hour), DropID: "node-a", DropTitle: "日志巡检", Kind: "node", Engine: "grok", Model: "grok-4.5", Status: "pass", DurationMs: 10000, Usage: TokenUsage{Input: 1000, Output: 500, CacheRead: 9000}},
		{TS: now.Add(-3 * time.Hour), DropID: "node-a", DropTitle: "日志巡检", Kind: "node", Engine: "grok", Model: "grok-4.5", Status: "warn", DurationMs: 50000, Usage: TokenUsage{Input: 2000, Output: 500, CacheRead: 3000}},
		{TS: now.Add(-4 * time.Hour), DropID: "node-a", DropTitle: "日志巡检", Kind: "node", Engine: "grok", Model: "grok-4.5", Status: "canceled", DurationMs: 5000}, // excluded from denominator & totals
		{TS: now.Add(-1 * time.Hour), DropID: "node-b", DropTitle: "冲突检查", Kind: "node", Engine: "shell", Status: "pass", DurationMs: 1500},
		{TS: now.Add(-1 * time.Hour), DropID: "node-b", DropTitle: "冲突检查", Kind: "node", Engine: "shell", Status: "blocked", DurationMs: 0}, // excluded from denominator & totals
		{TS: now.Add(-26 * time.Hour), DropID: "old-removed", DropTitle: "旧节点", Kind: "node", Engine: "claude", Model: "sonnet", Status: "fail", DurationMs: 20000, Usage: TokenUsage{Input: 800, Output: 200, CostUSD: 0.05}},
		{TS: now.Add(-30 * time.Minute), DropID: "platform-decision", DropTitle: "智能调度", Kind: "decision", Engine: "claude", Model: "haiku", Status: "pass", DurationMs: 3000, Usage: TokenUsage{Input: 300, Output: 100, CostUSD: 0.01}},
		{TS: now.Add(-20 * 24 * time.Hour), DropID: "node-a", Kind: "node", Engine: "grok", Status: "pass", DurationMs: 8000, Usage: TokenUsage{Input: 9999}}, // outside 7d
	}

	sum7d := AggregateStats(records, installed, StatsRange7D, now)
	if sum7d.TotalRuns != 5 || sum7d.CanceledCount != 2 || sum7d.ShellRuns != 1 || sum7d.SystemRuns != 1 {
		t.Fatalf("unexpected 7d counts: %+v", sum7d)
	}
	// (3 pass + 1 warn) / (3 pass + 1 warn + 1 fail) = 80.0%
	if sum7d.SuccessRate < 79.9 || sum7d.SuccessRate > 80.1 {
		t.Fatalf("expected 80.0%% success rate, got %.2f", sum7d.SuccessRate)
	}
	if sum7d.NetTokens != 5400 || sum7d.CacheReadTokens != 12000 {
		t.Fatalf("expected net=5400 cache=12000, got net=%d cache=%d", sum7d.NetTokens, sum7d.CacheReadTokens)
	}
	if sum7d.SystemRow == nil || sum7d.SystemRow.Runs != 1 || sum7d.SystemRow.NetTokens != 400 {
		t.Fatalf("unexpected system row: %+v", sum7d.SystemRow)
	}
	if len(sum7d.Nodes) != 3 {
		t.Fatalf("expected 3 business node rows, got %d", len(sum7d.Nodes))
	}
	SortNodeStatsRows(sum7d.Nodes, "tokens", false)
	if sum7d.Nodes[0].DropID != "node-a" || sum7d.Nodes[1].DropID != "old-removed" || !sum7d.Nodes[1].Removed {
		t.Fatalf("unexpected sorted rows: %+v", sum7d.Nodes)
	}

	sumToday := AggregateStats(records, installed, StatsRangeToday, now)
	if sumToday.TotalRuns != 4 {
		t.Fatalf("expected today runs=4, got %d", sumToday.TotalRuns)
	}
}

func TestOrchestratorRecordsMetricsForNodeWorkflowAndDecision(t *testing.T) {
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	dropsDir := t.TempDir()

	// Create a simple workflow drop that invokes two sub-agents via RPC and finishes.
	wfDir := filepath.Join(dropsDir, "wf-metrics")
	scriptsDir := filepath.Join(wfDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wfDropMD := "---\nname: wf-metrics\ntitle: 指标编排\nengine: workflow\nrun_script: ./scripts/workflow.py\n---\n## Process\ntest\n"
	if err := os.WriteFile(filepath.Join(wfDir, "DROP.md"), []byte(wfDropMD), 0o644); err != nil {
		t.Fatal(err)
	}
	wfPy := `a = await agent("sub-1", role="analyst")
b = await agent("sub-2", role="reviewer")
finish(status="pass", headline="wf ok", summary=[str(a), str(b)], content="done")
`
	if err := os.WriteFile(filepath.Join(scriptsDir, "workflow.py"), []byte(wfPy), 0o644); err != nil {
		t.Fatal(err)
	}

	claudeMock := &mockAdapter{
		name: "claude",
		fn: func(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
			if req.Drop != nil && req.Drop.ID == "platform-decision" {
				raw := `{"type":"result","duration_ms":850,"usage":{"input_tokens":120,"output_tokens":30}}`
				return []byte(`{"action":"run","node_ids":["wf-metrics"],"stages":[["wf-metrics"]],"reason":"ok"}`), raw, nil
			}
			raw := `{"type":"result","duration_ms":420,"total_cost_usd":0.02,"usage":{"input_tokens":400,"output_tokens":50,"cache_read_input_tokens":100}}`
			return []byte(`{"result":"ok"}`), raw, nil
		},
	}

	orch := NewOrchestrator(logsDir, runtimeDir, claudeMock)
	drops, errs := drop.LoadAll(dropsDir)
	if len(errs) != 0 || len(drops) != 1 {
		t.Fatalf("load drops failed: errs=%v len=%d", errs, len(drops))
	}

	// 1. Trigger Smart Dispatch decision metric
	dec, err := orch.DecideNodes(context.Background(), dropsDir, drops, drop.ClassifyInput(nil, "hello", "drop"))
	if err != nil || dec == nil || dec.Action != "run" {
		t.Fatalf("DecideNodes failed: dec=%+v err=%v", dec, err)
	}

	// 2. Execute workflow plan (2 sub-agents x 450 net tokens = 900 net tokens)
	plan, err := drop.BuildPlan(drops, []string{"wf-metrics"}, drop.ClassifyInput(nil, "hello", "drop"))
	if err != nil {
		t.Fatal(err)
	}
	orch.RunPlanSync(context.Background(), plan, nil)

	recs, err := orch.MetricsStore().Query(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		b, _ := json.Marshal(recs)
		t.Fatalf("expected 2 metric records (decision + workflow), got %d: %s", len(recs), string(b))
	}
	var gotDec, gotWF bool
	for _, r := range recs {
		if r.Kind == "decision" && r.Usage.Net() == 150 {
			gotDec = true
		}
		if r.DropID == "wf-metrics" && r.Usage.Net() == 900 && r.Usage.CacheRead == 200 {
			gotWF = true
		}
	}
	if !gotDec || !gotWF {
		t.Fatalf("missing expected metrics: dec=%v wf=%v recs=%+v", gotDec, gotWF, recs)
	}
}

func stringsJoinLines(lines ...string) string {
	out := ""
	for i, l := range lines {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}
