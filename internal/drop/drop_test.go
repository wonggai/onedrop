package drop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSeedBuiltinsRouteAndBuildParallelSerialPlan(t *testing.T) {
	dir := t.TempDir()
	n, err := SeedBuiltins(dir)
	if err != nil {
		t.Fatalf("SeedBuiltins failed: %v", err)
	}
	if n != len(builtinDrops) {
		t.Fatalf("created %d builtins, want %d", n, len(builtinDrops))
	}

	drops, errs := LoadAll(dir)
	if len(errs) != 0 {
		t.Fatalf("unexpected load errors: %v", errs)
	}
	if err := ValidateDAG(drops); err != nil {
		t.Fatalf("ValidateDAG failed: %v", err)
	}

	// Dropping a .log file should match both log-extract and log-stats (parallel),
	// and BuildPlan must expand serial downstream log-triage into Layer 1!
	logFile := filepath.Join(t.TempDir(), "server-error.log")
	if err := os.WriteFile(logFile, []byte("INFO boot\nERROR db timeout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := ClassifyInput([]string{logFile}, "", "drop")
	if in.Kind != KindFile {
		t.Fatalf("expected KindFile, got %s", in.Kind)
	}
	matches := Route(drops, in)
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches for .log (log-extract + log-stats), got %d: %+v", len(matches), matches)
	}
	entryIDs := []string{matches[0].Drop.ID, matches[1].Drop.ID}
	plan, err := BuildPlan(drops, entryIDs, in)
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if !plan.HasParallel() || !plan.HasSerial() {
		t.Fatalf("expected both parallel & serial topology, got layers=%v", plan.Layers)
	}
	if len(plan.Layers) != 2 || len(plan.Layers[0]) != 2 || len(plan.Layers[1]) != 1 || plan.Layers[1][0] != "log-triage" {
		t.Fatalf("unexpected DAG layers: %v", plan.Layers)
	}

	// Dropping an image matches ui-unslop-critic directly (1 match).
	imgIn := ClassifyInput([]string{"/tmp/shot.png"}, "", "snip")
	if imgIn.Kind != KindImage {
		t.Fatalf("expected KindImage, got %s", imgIn.Kind)
	}
	imgMatches := Route(drops, imgIn)
	if len(imgMatches) != 1 || imgMatches[0].Drop.ID != "ui-unslop-critic" {
		t.Fatalf("expected 1 image match ui-unslop-critic, got %+v", imgMatches)
	}

	// Dropping a Notion doc URL matches plan-doc-review directly via url_regex.
	urlIn := ClassifyInput(nil, "https://www.notion.so/team/Architecture-RFC-abc123", "clipboard")
	if urlIn.Kind != KindURL {
		t.Fatalf("expected KindURL, got %s", urlIn.Kind)
	}
	urlMatches := Route(drops, urlIn)
	if len(urlMatches) != 1 || urlMatches[0].Drop.ID != "plan-doc-review" {
		t.Fatalf("expected doc URL to match plan-doc-review, got %+v", urlMatches)
	}

	// Dropping a session-debug-*.json expands serial session-debug-triage downstream!
	lcMatches := Route(drops, ClassifyInput([]string{"/tmp/session-debug-trace-abc.json"}, "", "drop"))
	if len(lcMatches) != 1 || lcMatches[0].Drop.ID != "session-debug-extract" {
		t.Fatalf("expected session-debug json to match session-debug-extract, got %+v", lcMatches)
	}
	lcPlan, err := BuildPlan(drops, []string{"session-debug-extract"}, ClassifyInput([]string{"/tmp/session-debug-trace-abc.json"}, "", "drop"))
	if err != nil || !lcPlan.HasSerial() || len(lcPlan.Layers) != 2 || lcPlan.Layers[1][0] != "session-debug-triage" {
		t.Fatalf("expected serial session-debug plan, got %+v err=%v", lcPlan, err)
	}
}

func TestValidateDAGDetectsCycles(t *testing.T) {
	a, err := ParseBytes("a", "/tmp/a", "/tmp/a/DROP.md", []byte("---\nname: a\nafter: [b]\n---\n## Process\nrun a\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseBytes("b", "/tmp/b", "/tmp/b/DROP.md", []byte("---\nname: b\nafter: [a]\n---\n## Process\nrun b\n"))
	if err != nil {
		t.Fatal(err)
	}
	err = ValidateDAG([]*Drop{a, b})
	if !errors.Is(err, ErrCycleDetected) {
		t.Fatalf("expected ErrCycleDetected, got %v", err)
	}
}

func TestPerDropEngineModelKeepSessionAndTogglePersistence(t *testing.T) {
	dir := t.TempDir()
	raw := `---
name: custom-codex
title: 深度代码审计
mode: verified
engine: codex
model: gpt-5.3-codex
keep_session: true
---

## Process
1. 审查变更。

## Verification
- [V1] 检查全部改动无安全漏洞
`
	pDir := filepath.Join(dir, "custom-codex")
	if err := os.MkdirAll(pDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fp := filepath.Join(pDir, "DROP.md")
	if err := os.WriteFile(fp, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ParseFile(fp)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if d.Engine != "codex" || d.Model != "gpt-5.3-codex" || d.KeepSession == nil || !*d.KeepSession {
		t.Fatalf("unexpected engine/model/keep_session: %+v", d)
	}
	if badge := d.EngineBadge("claude"); badge != "codex·gpt-5.3-code" {
		t.Fatalf("unexpected EngineBadge: %q", badge)
	}
	if err := SetEnabled(d, false); err != nil {
		t.Fatalf("SetEnabled(false) failed: %v", err)
	}
	reloaded, err := ParseFile(fp)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.IsEnabled() {
		t.Fatal("expected enabled=false persisted to DROP.md")
	}
}

func TestExportAndImportDropRoundTrip(t *testing.T) {
	srcDir := t.TempDir()
	if _, err := SeedBuiltins(srcDir); err != nil {
		t.Fatal(err)
	}
	drops, _ := LoadAll(srcDir)
	var logExtract *Drop
	for _, d := range drops {
		if d.ID == "log-extract" {
			logExtract = d
			break
		}
	}
	if logExtract == nil {
		t.Fatal("log-extract builtin missing")
	}
	bundle, err := ExportDrop(logExtract)
	if err != nil {
		t.Fatalf("ExportDrop failed: %v", err)
	}

	dstDir := t.TempDir()
	imported, err := ImportDrop(dstDir, bundle)
	if err != nil {
		t.Fatalf("ImportDrop failed: %v", err)
	}
	if imported.ID != "log-extract" || imported.ResolvedRunScript() == "" {
		t.Fatalf("unexpected imported drop: %+v", imported)
	}
	if _, err := os.Stat(imported.ResolvedRunScript()); err != nil {
		t.Fatalf("imported script missing: %v", err)
	}
}

func TestWorkflowSkillStructureAgentsReferencesAndBatchRouting(t *testing.T) {
	// 1. Auto-detect scripts/workflow.py even when engine is omitted, scan agents + script literals + references/.
	dir := t.TempDir()
	wfDir := filepath.Join(dir, "audit-wf")
	if err := os.MkdirAll(filepath.Join(wfDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(wfDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	dropMD := `---
name: audit-wf
title: 跨 Agent 编排审计
max_sub_agents: 5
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
调用 scanner 与 reviewer 协作。
`
	wfPy := `phase("扫描")
a = await agent("scan", role="scanner")
b = await agent("direct", engine="codex", model="gpt-5.3-codex")
finish(headline="ok", summary=[a, b])
`
	if err := os.WriteFile(filepath.Join(wfDir, "DROP.md"), []byte(dropMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "scripts", "workflow.py"), []byte(wfPy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "references", "checklist.md"), []byte("# Checklist\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d, err := ParseFile(filepath.Join(wfDir, "DROP.md"))
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if !d.IsWorkflow() || d.Engine != "workflow" {
		t.Fatalf("expected auto-detected workflow engine, got engine=%q isWorkflow=%v", d.Engine, d.IsWorkflow())
	}
	if d.MaxSubAgents != 5 {
		t.Fatalf("expected max_sub_agents=5, got %d", d.MaxSubAgents)
	}
	if len(d.Agents) != 2 || d.Agents["scanner"].Engine != "grok" || d.Agents["reviewer"].KeepSession == nil || !*d.Agents["reviewer"].KeepSession {
		t.Fatalf("unexpected agents bindings: %+v", d.Agents)
	}
	if len(d.References) != 1 || d.References[0].Name != "checklist.md" {
		t.Fatalf("expected 1 reference file, got %+v", d.References)
	}
	// Static engine scan merges DROP.md agents (claude, grok) + workflow.py literal (codex), sorted deterministically.
	if len(d.WorkflowEngines) != 3 || d.WorkflowEngines[0] != "claude" || d.WorkflowEngines[1] != "codex" || d.WorkflowEngines[2] != "grok" {
		t.Fatalf("unexpected WorkflowEngines: %v", d.WorkflowEngines)
	}
	if badge := d.EngineBadge("agy"); badge != "WF·claude+codex…" {
		t.Fatalf("unexpected workflow EngineBadge: %q", badge)
	}

	// 2. Export/Import preserves scripts/workflow.py and references/checklist.md.
	bundle, err := ExportDrop(d)
	if err != nil {
		t.Fatalf("ExportDrop failed: %v", err)
	}
	dstDir := t.TempDir()
	imported, err := ImportDrop(dstDir, bundle)
	if err != nil {
		t.Fatalf("ImportDrop failed: %v", err)
	}
	if !imported.IsWorkflow() || len(imported.References) != 1 || imported.References[0].Name != "checklist.md" {
		t.Fatalf("imported workflow missing script or references: %+v", imported)
	}

	// 3. Batch routing: 2+ .log files match multi-log-workflow (min_files: 2), while 1 .log file does not.
	seedDir := t.TempDir()
	if _, err := SeedBuiltins(seedDir); err != nil {
		t.Fatal(err)
	}
	drops, errs := LoadAll(seedDir)
	if len(errs) != 0 {
		t.Fatalf("LoadAll errors: %v", errs)
	}
	f1 := filepath.Join(t.TempDir(), "a.log")
	f2 := filepath.Join(t.TempDir(), "b.log")
	_ = os.WriteFile(f1, []byte("ERROR a\n"), 0o644)
	_ = os.WriteFile(f2, []byte("ERROR b\n"), 0o644)
	batchMatches := Route(drops, ClassifyInput([]string{f1, f2}, "", "drop"))
	foundWF := false
	for _, m := range batchMatches {
		if m.Drop.ID == "multi-log-workflow" {
			foundWF = true
		}
	}
	if !foundWF {
		t.Fatalf("expected 2 .log files to match multi-log-workflow, got %+v", batchMatches)
	}
}

func TestScheduleAtCronSessionAndStickyParsing(t *testing.T) {
	raw := `---
name: daily-briefing
title: 每日早报
output: sticky
engine: grok
model: grok-4.5
session: continue
session_reset: weekly
watch:
  at: "weekdays 09:00; fri 17:30"
  cron: "30 18 * * 1-5"
  missed: run_once
sticky:
  size: wide
  position: bottom-right
  default_tab: detail
  replace: true
  pin_on_fail: true
---

## Process
整理今日重点并延续上次上下文。
`
	d, err := ParseBytes("daily-briefing", t.TempDir(), "/tmp/DROP.md", []byte(raw))
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}
	if d.Session != SessionContinue || d.SessionReset != "weekly" {
		t.Fatalf("unexpected session policy: %q / %q", d.Session, d.SessionReset)
	}
	if d.Sticky.EffectiveSize() != "wide" || d.Sticky.EffectivePosition() != "bottom-right" || d.Sticky.EffectiveDefaultTab() != "detail" {
		t.Fatalf("unexpected sticky spec: %+v", d.Sticky)
	}
	if d.Watch.Missed != "run_once" || !d.Watch.HasWallClock() {
		t.Fatalf("unexpected watch spec: %+v", d.Watch)
	}

	// Friday 2026-12-11 08:30 -> next should be Friday 09:00 ("今天 09:00").
	friMorning := time.Date(2026, 12, 11, 8, 30, 0, 0, time.Local)
	next, ok := d.Watch.NextSchedule(friMorning)
	if !ok || next.Hour() != 9 || next.Minute() != 0 || next.Day() != 11 {
		t.Fatalf("expected Fri 09:00, got %v (ok=%v)", next, ok)
	}
	if lbl := d.Watch.ScheduleSummary(friMorning); lbl != "今天 09:00" {
		t.Fatalf("expected 今天 09:00, got %q", lbl)
	}

	// Friday 17:00 -> next should be Friday 17:30.
	friAfternoon := time.Date(2026, 12, 11, 17, 0, 0, 0, time.Local)
	next2, ok := d.Watch.NextSchedule(friAfternoon)
	if !ok || next2.Hour() != 17 || next2.Minute() != 30 {
		t.Fatalf("expected Fri 17:30, got %v", next2)
	}

	// Friday 19:00 -> skips weekend, next is Monday 2026-12-14 09:00.
	friNight := time.Date(2026, 12, 11, 19, 0, 0, 0, time.Local)
	next3, ok := d.Watch.NextSchedule(friNight)
	if !ok || next3.Weekday() != time.Monday || next3.Hour() != 9 {
		t.Fatalf("expected Mon 09:00, got %v", next3)
	}

	// PrevSchedule at Friday 10:15 -> Friday 09:00 (for missed: run_once catch-up).
	prev, ok := d.Watch.PrevSchedule(time.Date(2026, 12, 11, 10, 15, 0, 0, time.Local))
	if !ok || prev.Day() != 11 || prev.Hour() != 9 || prev.Minute() != 0 {
		t.Fatalf("expected prev Fri 09:00, got %v", prev)
	}
}

func TestUpdateConfigPreservesBodyAndNestedFields(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sample-node")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dropPath := filepath.Join(dir, "DROP.md")
	initial := `---
name: sample-node
title: 示例节点
description: 测试原子更新配置
output: card
engine: claude
match:
  kinds: [file]
  extensions: [.log]
---

## Process
保留这段自定义中文流程说明。
`
	if err := os.WriteFile(dropPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ParseFile(dropPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := UpdateConfig(d, ConfigPatch{
		Engine:  "codex",
		Model:   "gpt-5.3-codex",
		Output:  OutputSticky,
		Session: SessionContinue,
		CWD:     "~/Documents/demo-repo",
	}); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	reloaded, err := ParseFile(dropPath)
	if err != nil {
		t.Fatalf("ParseFile after UpdateConfig failed: %v", err)
	}
	if reloaded.Engine != "codex" || reloaded.Model != "gpt-5.3-codex" || reloaded.Output != OutputSticky || reloaded.Session != SessionContinue || reloaded.CWD != "~/Documents/demo-repo" {
		t.Fatalf("unexpected updated fields: %+v", reloaded)
	}
	if len(reloaded.Match.Extensions) != 1 || reloaded.Match.Extensions[0] != ".log" {
		t.Fatalf("nested match fields were damaged: %+v", reloaded.Match)
	}
	if reloaded.Process != "保留这段自定义中文流程说明。" {
		t.Fatalf("markdown body was damaged: %q", reloaded.Process)
	}
	// Clearing CWD removes the cwd line cleanly.
	if err := UpdateConfig(reloaded, ConfigPatch{
		Engine:  reloaded.Engine,
		Model:   reloaded.Model,
		Output:  reloaded.Output,
		Session: reloaded.Session,
		CWD:     "",
	}); err != nil {
		t.Fatalf("UpdateConfig clear cwd failed: %v", err)
	}
	cleared, err := ParseFile(dropPath)
	if err != nil {
		t.Fatalf("ParseFile after clearing cwd failed: %v", err)
	}
	if cleared.CWD != "" {
		t.Fatalf("expected cleared CWD, got %q", cleared.CWD)
	}
}

func TestRegistrySyncDuplicateGuardAndUninstall(t *testing.T) {
	root := t.TempDir()
	dropsDir := filepath.Join(root, "drops")
	regPath := filepath.Join(root, "registry.yaml")

	if _, err := SeedBuiltins(dropsDir); err != nil {
		t.Fatal(err)
	}
	drops, errs := LoadAll(dropsDir)
	if len(errs) != 0 || len(drops) == 0 {
		t.Fatalf("LoadAll failed: drops=%d errs=%v", len(drops), errs)
	}

	// 1. SyncRegistry writes clean YAML readable by external Agents.
	if err := SyncRegistry(regPath, dropsDir, drops); err != nil {
		t.Fatalf("SyncRegistry failed: %v", err)
	}
	reg, err := LoadRegistry(regPath)
	if err != nil {
		t.Fatalf("LoadRegistry failed: %v", err)
	}
	if reg.SchemaVersion != 1 || len(reg.Nodes) != len(drops) {
		t.Fatalf("unexpected registry: version=%d nodes=%d want=%d", reg.SchemaVersion, len(reg.Nodes), len(drops))
	}

	// 2. Duplicate guard catches both exact ID and normalized title collisions.
	if dup, reason := FindDuplicateOrSimilar(drops, "log-extract", "任意新标题"); dup == nil || dup.ID != "log-extract" || reason == "" {
		t.Fatalf("expected ID collision caught, got dup=%v reason=%q", dup, reason)
	}
	if dup, reason := FindDuplicateOrSimilar(drops, "brand-new-id", "日志 异常抽取"); dup == nil || dup.ID != "log-extract" || reason == "" {
		t.Fatalf("expected title collision caught, got dup=%v reason=%q", dup, reason)
	}

	// 3. UninstallDrop refuses paths outside dropsDir.
	outside := &Drop{ID: "escape", Dir: root}
	if err := UninstallDrop(dropsDir, regPath, outside); err == nil {
		t.Fatal("expected UninstallDrop to refuse deleting outside dropsDir")
	}

	// 4. UninstallDrop deletes target node directory and removes it from registry.yaml immediately.
	var target *Drop
	for _, d := range drops {
		if d.ID == "log-extract" {
			target = d
			break
		}
	}
	if target == nil {
		t.Fatal("missing log-extract in seeded drops")
	}
	if err := UninstallDrop(dropsDir, regPath, target); err != nil {
		t.Fatalf("UninstallDrop failed: %v", err)
	}
	if _, err := os.Stat(target.Dir); !os.IsNotExist(err) {
		t.Fatalf("expected uninstalled dir removed, err=%v", err)
	}
	regAfter, err := LoadRegistry(regPath)
	if err != nil {
		t.Fatalf("LoadRegistry after uninstall failed: %v", err)
	}
	if len(regAfter.Nodes) != len(drops)-1 {
		t.Fatalf("expected %d nodes after uninstall, got %d", len(drops)-1, len(regAfter.Nodes))
	}
	for _, n := range regAfter.Nodes {
		if n.ID == "log-extract" {
			t.Fatal("uninstalled node log-extract still present in registry.yaml")
		}
	}
}

func TestParseCardBlocksStickyMiniAndActionsWhitelist(t *testing.T) {
	raw := `---
name: v22-card-demo
title: V22 卡片测试
card: mini
card_blocks:
  - Metrics
  - Checklist
  - Actions
sticky:
  size: mini
  result_display: medium
actions:
  run_clean:
    title: 清理旧文件
    kind: shell
    command: rm -f {{checked_items}}
    tone: danger
    confirm: true
  trigger_fix:
    title: 一键修复
    kind: run_drop
    drop: fix-ci
---

## Process
分析并输出结构化卡片。
`
	d, err := ParseBytes("v22-card-demo", "", "", []byte(raw))
	if err != nil {
		t.Fatalf("ParseBytes failed: %v", err)
	}
	if d.EffectiveCard() != "mini" || d.EffectiveStickySize() != "mini" {
		t.Fatalf("expected mini card/sticky, got card=%q sticky=%q", d.EffectiveCard(), d.EffectiveStickySize())
	}
	if len(d.CardBlocks) != 3 || d.CardBlocks[0] != "metrics" || d.CardBlocks[2] != "actions" {
		t.Fatalf("unexpected normalized CardBlocks: %+v", d.CardBlocks)
	}
	if act, ok := d.Actions["run_clean"]; !ok || act.Kind != "shell" || act.Tone != "danger" || !act.Confirm {
		t.Fatalf("unexpected action run_clean: %+v ok=%v", act, ok)
	}
	if _, err := ParseBytes("bad-card", "", "", []byte("---\nname: bad-card\ntitle: bad\ncard: nope\n---\n## Process\nx\n")); err == nil {
		t.Fatal("expected invalid card preset to fail")
	}
	if _, err := ParseBytes("bad-action", "", "", []byte("---\nname: bad-action\ntitle: bad\nactions:\n  s:\n    kind: shell\n---\n## Process\nx\n")); err == nil {
		t.Fatal("expected shell action without command to fail")
	}
	quoteRaw := "---\nname: a-stock-quote\ntitle: A股实时行情\ncard: quote\ncard_blocks: [quote, kv]\n---\n## Process\n查询实时行情。\n"
	qd, err := ParseBytes("a-stock-quote", "", "", []byte(quoteRaw))
	if err != nil {
		t.Fatalf("ParseBytes quote preset failed: %v", err)
	}
	if qd.EffectiveCard() != "quote" || len(qd.CardBlocks) != 2 || qd.CardBlocks[0] != "quote" {
		t.Fatalf("unexpected quote card parse: card=%q blocks=%+v", qd.EffectiveCard(), qd.CardBlocks)
	}
}

func TestStickyDisplayTierConfigDefaultsAndValidation(t *testing.T) {
	// Zero-config defaults: Peek landing + full 3-tier flow + standard board view.
	zeroRaw := "---\nname: zero-cfg\ntitle: 零配置\n---\n## Process\nok\n"
	zd, err := ParseBytes("zero-cfg", "", "", []byte(zeroRaw))
	if err != nil {
		t.Fatalf("ParseBytes zero-cfg failed: %v", err)
	}
	if got := zd.Sticky.EffectiveDefaultTier(zd.EffectiveCard()); got != "peek" {
		t.Fatalf("expected default_tier=peek, got %q", got)
	}
	if tiers := zd.Sticky.EffectiveTiers(zd.EffectiveCard()); len(tiers) != 3 || tiers[0] != "peek" || tiers[1] != "standard" || tiers[2] != "wide" {
		t.Fatalf("expected default tiers [peek standard wide], got %v", tiers)
	}
	if zd.Sticky.EffectiveBoardDefaultTier() != "standard" {
		t.Fatalf("expected board_default_tier=standard, got %q", zd.Sticky.EffectiveBoardDefaultTier())
	}

	// Explicit reply 2-tier + peek_blocks + board_default_tier=wide.
	cfgRaw := `---
name: cfg-tiers
title: 显式形态配置
card: reply
sticky:
  default_tier: standard
  tiers: [peek, standard]
  board_default_tier: wide
  peek_blocks: [snippet, kv]
  position: bottom-right
  replace: true
---
## Process
run
`
	cd, err := ParseBytes("cfg-tiers", "", "", []byte(cfgRaw))
	if err != nil {
		t.Fatalf("ParseBytes cfg-tiers failed: %v", err)
	}
	if cd.Sticky.EffectiveDefaultTier(cd.EffectiveCard()) != "standard" {
		t.Fatalf("expected standard default tier, got %q", cd.Sticky.EffectiveDefaultTier(cd.EffectiveCard()))
	}
	if tiers := cd.Sticky.EffectiveTiers(cd.EffectiveCard()); len(tiers) != 2 || tiers[0] != "peek" || tiers[1] != "standard" {
		t.Fatalf("expected [peek standard], got %v", tiers)
	}
	if cd.Sticky.EffectiveBoardDefaultTier() != "wide" {
		t.Fatalf("expected board_default_tier=wide, got %q", cd.Sticky.EffectiveBoardDefaultTier())
	}
	if pb := cd.Sticky.EffectivePeekBlocks(); len(pb) != 2 || pb[0] != "snippet" || pb[1] != "kv" {
		t.Fatalf("expected peek_blocks [snippet kv], got %v", pb)
	}

	// Legacy result_display mapping compatibility.
	leg := StickySpec{ResultDisplay: "expanded"}
	if leg.EffectiveDefaultTier("dashboard") != "standard" || leg.EffectiveDisplay() != "expanded" {
		t.Fatalf("unexpected legacy expanded mapping: tier=%q display=%q", leg.EffectiveDefaultTier("dashboard"), leg.EffectiveDisplay())
	}
	legBoard := StickySpec{Size: "board", ResultDisplay: "expanded"}
	if legBoard.EffectiveDefaultTier("diff") != "wide" {
		t.Fatalf("expected legacy board+expanded -> wide, got %q", legBoard.EffectiveDefaultTier("diff"))
	}

	// Reject invalid tier/default_tier/peek_blocks.
	for _, bad := range []string{
		"---\nname: b1\ntitle: b1\nsticky:\n  default_tier: huge\n---\n## Process\nx\n",
		"---\nname: b2\ntitle: b2\nsticky:\n  tiers: [peek, bogus]\n---\n## Process\nx\n",
		"---\nname: b3\ntitle: b3\nsticky:\n  board_default_tier: peek\n---\n## Process\nx\n",
		"---\nname: b4\ntitle: b4\nsticky:\n  peek_blocks: [unknown_blk]\n---\n## Process\nx\n",
	} {
		if _, err := ParseBytes("bad", "", "", []byte(bad)); err == nil {
			t.Fatalf("expected validation error for:\n%s", bad)
		}
	}
}

func TestUpdateConfigPersistsStickyTiers(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "DROP.md")
	initial := `---
name: sticky-upd
title: 形态保存测试
output: sticky
sticky:
  position: bottom-right
  replace: true
---

## Process
保留正文
`
	if err := os.WriteFile(fp, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ParseBytes("sticky-upd", dir, fp, []byte(initial))
	if err != nil {
		t.Fatal(err)
	}
	if err := UpdateConfig(d, ConfigPatch{
		Engine:            "grok",
		Output:            OutputSticky,
		HasStickyConfig:   true,
		StickyDefaultTier: "standard",
		StickyTiers:       []string{"peek", "standard"},
	}); err != nil {
		t.Fatalf("UpdateConfig set tiers failed: %v", err)
	}
	if d.Sticky.Position != "bottom-right" || d.Sticky.DefaultTier != "standard" || len(d.Sticky.Tiers) != 2 {
		t.Fatalf("unexpected sticky after update: %+v", d.Sticky)
	}
	if !strings.Contains(d.Process, "保留正文") {
		t.Fatalf("expected body preserved, got %q", d.Process)
	}

	// Reset back to zero-config defaults -> default_tier & tiers omitted cleanly while keeping position/replace.
	if err := UpdateConfig(d, ConfigPatch{
		Engine:            "grok",
		Output:            OutputSticky,
		HasStickyConfig:   true,
		StickyDefaultTier: "peek",
		StickyTiers:       nil,
	}); err != nil {
		t.Fatalf("UpdateConfig reset failed: %v", err)
	}
	if d.Sticky.DefaultTier != "" || len(d.Sticky.Tiers) != 0 || d.Sticky.Position != "bottom-right" {
		t.Fatalf("expected reset sticky tiers while keeping position, got %+v", d.Sticky)
	}
}

func TestDefaultMCPInheritAndPermissionExplicitFlag(t *testing.T) {
	omitted, err := ParseBytes("mcp-default", "", "", []byte("---\nname: mcp-default\ntitle: 默认继承\n---\n## Process\nok\n"))
	if err != nil {
		t.Fatalf("ParseBytes omitted failed: %v", err)
	}
	if omitted.MCP != "inherit" {
		t.Fatalf("expected default mcp=inherit, got %q", omitted.MCP)
	}
	if omitted.Permission != "readonly" || omitted.PermissionExplicit {
		t.Fatalf("expected default permission=readonly with PermissionExplicit=false, got perm=%q explicit=%v", omitted.Permission, omitted.PermissionExplicit)
	}

	explicitRO, err := ParseBytes("perm-ro", "", "", []byte("---\nname: perm-ro\ntitle: 显式只读\nmcp: none\npermission: readonly\n---\n## Process\nok\n"))
	if err != nil {
		t.Fatalf("ParseBytes explicit failed: %v", err)
	}
	if explicitRO.MCP != "none" || explicitRO.Permission != "readonly" || !explicitRO.PermissionExplicit {
		t.Fatalf("unexpected explicit fields: mcp=%q perm=%q explicit=%v", explicitRO.MCP, explicitRO.Permission, explicitRO.PermissionExplicit)
	}
}

func TestDispatchSpecFallbackPureMarkdownFlowsAndBuildStagedPlan(t *testing.T) {
	dir := t.TempDir()
	missingPath := filepath.Join(dir, "DISPATCH.md")

	// 1. Missing file silently falls back to DefaultDispatchSpec.
	defSpec := LoadDispatchFile(missingPath)
	if defSpec == nil || defSpec.IsCustom || defSpec.ParseError != "" || !strings.Contains(defSpec.DefaultMD, "Dispatch Rules") {
		t.Fatalf("expected clean built-in default dispatch spec, got %+v", defSpec)
	}

	// 2. Pure Markdown without YAML frontmatter is valid custom policy.
	mdOnlyPath := filepath.Join(dir, "PURE.md")
	if err := os.WriteFile(mdOnlyPath, []byte("## 我的调度偏好\n- 遇到日志同时跑两个节点\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mdSpec := LoadDispatchFile(mdOnlyPath)
	if !mdSpec.IsCustom || mdSpec.ParseError != "" || !strings.Contains(mdSpec.RulesBody, "我的调度偏好") {
		t.Fatalf("expected valid pure-markdown custom spec, got %+v", mdSpec)
	}

	// 3. Invalid YAML frontmatter degrades gracefully to DefaultDispatchSpec with ParseError populated.
	badPath := filepath.Join(dir, "BAD.md")
	if err := os.WriteFile(badPath, []byte("---\nflows: [unterminated\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	badSpec := LoadDispatchFile(badPath)
	if badSpec.IsCustom || badSpec.ParseError == "" {
		t.Fatalf("expected fallback default with ParseError on malformed YAML, got %+v", badSpec)
	}

	// 4. Full YAML + Markdown DISPATCH.md with manual_only, confirm_only, flows, and BuildStagedPlan.
	a, _ := ParseBytes("node-a", "/tmp/a", "/tmp/a/DROP.md", []byte("---\nname: node-a\ntitle: 文档提炼\nmatch:\n  kinds: [text]\n  text_regex: \"doc\"\n---\n## Process\na\n"))
	b, _ := ParseBytes("node-b", "/tmp/b", "/tmp/b/DROP.md", []byte("---\nname: node-b\ntitle: 埋点查询\nmatch:\n  kinds: [text]\n  text_regex: \"omega\"\n---\n## Process\nb\n"))
	c, _ := ParseBytes("node-c", "/tmp/c", "/tmp/c/DROP.md", []byte("---\nname: node-c\ntitle: 汇总输出\nmatch:\n  kinds: [text]\n  text_regex: \"release\"\n---\n## Process\nc\n"))
	drops := []*Drop{a, b, c}

	customRaw := `---
manual_only: [node-c]
confirm_only: [node-b]
flows:
  doc-then-omega:
    title: 先读文档再查埋点
    match: "先.*doc.*再.*omega"
    stages:
      - [node-a]
      - [node-b]
    hints:
      node-b: "提取上游文档里的事件名查询 UV"
---

## Dispatch Rules
优先按组合流串联。
`
	spec, err := ParseDispatchBytes([]byte(customRaw))
	if err != nil {
		t.Fatalf("ParseDispatchBytes failed: %v", err)
	}
	if !spec.IsManualOnly("node-c") || !spec.IsConfirmOnly("node-b") || !spec.RequiresConfirm([]string{"node-a", "node-b"}) {
		t.Fatalf("unexpected guardrails: %+v", spec)
	}

	// manual_only excluded from RouteWithDispatch
	if hits := RouteWithDispatch(drops, ClassifyInput(nil, "release now", "clipboard"), spec); len(hits) != 0 {
		t.Fatalf("expected manual_only node-c excluded from fast route, got %+v", hits)
	}

	// <1ms deterministic flow match + multi-stage DAG plan
	in := ClassifyInput(nil, "请先看 doc 再查 omega 数据", "clipboard")
	fl := spec.MatchFlow(drops, in)
	if fl == nil || fl.ID != "doc-then-omega" {
		t.Fatalf("expected flow doc-then-omega matched, got %+v", fl)
	}
	plan, err := BuildStagedPlan(drops, fl.Stages, fl.Hints, in)
	if err != nil {
		t.Fatalf("BuildStagedPlan failed: %v", err)
	}
	if len(plan.Layers) != 2 || plan.Layers[0][0] != "node-a" || plan.Layers[1][0] != "node-b" {
		t.Fatalf("expected 2 serial layers [[node-a],[node-b]], got %+v", plan.Layers)
	}
	if len(plan.Nodes["node-b"].UpstreamIDs) != 1 || plan.Nodes["node-b"].UpstreamIDs[0] != "node-a" {
		t.Fatalf("expected node-b upstream=[node-a], got %+v", plan.Nodes["node-b"].UpstreamIDs)
	}
	if plan.NodeHints["node-b"] != "提取上游文档里的事件名查询 UV" {
		t.Fatalf("expected NodeHints preserved, got %+v", plan.NodeHints)
	}
}

func TestNeighborCatalogAndSuggestNextOptOut(t *testing.T) {
	mustParse := func(id, raw string) *Drop {
		t.Helper()
		d, err := ParseBytes(id, "", "", []byte(raw))
		if err != nil {
			t.Fatalf("parse %s: %v", id, err)
		}
		return d
	}
	docSum := mustParse("doc-brief-summary", "---\nname: doc-brief-summary\ntitle: 在线文档速览\ndescription: 总结在线文档\n---\n## Process\n总结。\n")
	omega := mustParse("event-metric-analysis", "---\nname: event-metric-analysis\ntitle: 事件指标分析\ndescription: 分析 evt_xxx_click 埋点\nmatch:\n  kinds: [text]\n---\n## Process\n查数。\n")
	autoChild := mustParse("auto-post-step", "---\nname: auto-post-step\ntitle: 自动后置节点\nafter: [doc-brief-summary]\n---\n## Process\n自动串行。\n")
	disabled := mustParse("disabled-node", "---\nname: disabled-node\ntitle: 已禁用\nenabled: false\n---\n## Process\n无。\n")
	writeFix := mustParse("qa-conflict-resolver", "---\nname: qa-conflict-resolver\ntitle: QA 冲突解决\ndescription: 隔离 worktree 解冲突\ntask: true\npermission: full\n---\n## Process\n解冲突。\n")
	optedOut := mustParse("plain-fmt", "---\nname: plain-fmt\ntitle: 纯文本格式化\nsuggest_next: false\n---\n## Process\n格式化。\n")

	if !docSum.AllowsSuggestNext() {
		t.Fatal("expected SuggestNext to default to true when omitted")
	}
	if optedOut.AllowsSuggestNext() {
		t.Fatal("expected suggest_next: false to disable AllowsSuggestNext")
	}

	all := []*Drop{docSum, omega, autoChild, disabled, writeFix}
	entries := NeighborEntries(all, "doc-brief-summary")
	if len(entries) != 2 || entries[0].ID != "event-metric-analysis" || entries[1].ID != "qa-conflict-resolver" {
		t.Fatalf("expected self, disabled, and static after: child excluded, got %+v", entries)
	}
	cat := FormatNeighborCatalog(all, "doc-brief-summary")
	if !strings.Contains(cat, "event-metric-analysis") || !strings.Contains(cat, "write:full") {
		t.Fatalf("unexpected formatted neighbor catalog:\n%s", cat)
	}
	if strings.Contains(cat, "doc-brief-summary") || strings.Contains(cat, "auto-post-step") || strings.Contains(cat, "disabled-node") {
		t.Fatalf("neighbor catalog leaked excluded nodes:\n%s", cat)
	}
}

func TestCreateAndValidateDropNativeAuthoring(t *testing.T) {
	tmp := t.TempDir()
	dropsDir := filepath.Join(tmp, "drops")
	regPath := filepath.Join(tmp, "registry.yaml")

	created, err := CreateDrop(dropsDir, regPath, CreateDropSpec{
		ID:           "local-health",
		Title:        "本地健康探针",
		Description:  "检查本地服务健康度",
		Output:       OutputSticky,
		StickyTier:   "standard",
		RunScriptSH:  `echo '{"headline":"服务健康","metric":"0ms"}'`,
		Verification: []string{"返回 JSON 包含 headline 字段"},
	})
	if err != nil {
		t.Fatalf("CreateDrop failed: %v", err)
	}
	if created.Engine != "shell" || created.Mode != ModeVerified || len(created.Verifications) != 1 {
		t.Fatalf("unexpected created drop: %+v", created)
	}
	if _, err := os.Stat(regPath); err != nil {
		t.Fatalf("expected registry.yaml synced on CreateDrop: %v", err)
	}

	// Duplicate ID or normalized title must be rejected without --force.
	if _, dupErr := CreateDrop(dropsDir, regPath, CreateDropSpec{
		ID:    "local-health-copy",
		Title: "本地健康探针",
	}); dupErr == nil {
		t.Fatal("expected duplicate title guard to reject similar node without Overwrite")
	}

	// Hardcoded /Users/... path must fail native validation.
	badDir := filepath.Join(dropsDir, "bad-path-node")
	_ = os.MkdirAll(badDir, 0o755)
	_ = os.WriteFile(filepath.Join(badDir, "DROP.md"), []byte("---\nname: bad-path-node\ntitle: 坏路径\ncwd: /Users/alice/secret\n---\n## Process\n测试。\n"), 0o644)
	if _, _, errs := ValidateDropDir(badDir); len(errs) == 0 {
		t.Fatal("expected hardcoded /Users/alice path to fail ValidateDropDir")
	}
	_ = os.RemoveAll(badDir)

	// DISPATCH.md referencing an unknown node must fail ValidateDispatchFile.
	dispatchPath := filepath.Join(tmp, "DISPATCH.md")
	_ = os.WriteFile(dispatchPath, []byte("---\nconfirm_only: [non-existent-node]\n---\n"), 0o644)
	if dErrs := ValidateDispatchFile(dispatchPath, dropsDir); len(dErrs) == 0 {
		t.Fatal("expected unknown node in DISPATCH.md confirm_only to fail validation")
	}
	_ = os.WriteFile(dispatchPath, []byte("---\nconfirm_only: [local-health]\n---\n"), 0o644)

	validCount, _, wsErrs := ValidateWorkspace(dropsDir, dispatchPath)
	if len(wsErrs) > 0 || validCount != 1 {
		t.Fatalf("expected clean workspace validation (validCount=1), got count=%d errs=%v", validCount, wsErrs)
	}
}

func TestDropHistoryPolicyParseAndUpdateConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "DROP.md")
	raw := "---\nname: quote-hist\ntitle: 行情历史策略\nhistory: latest\n---\n## Process\n查询行情。\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ParseBytes("quote-hist", dir, path, []byte(raw))
	if err != nil {
		t.Fatalf("ParseBytes history:latest failed: %v", err)
	}
	if d.EffectiveHistory() != HistoryLatest || !d.KeepLatestHistoryOnly() {
		t.Fatalf("expected HistoryLatest, got %q", d.EffectiveHistory())
	}
	if _, err := ParseBytes("bad-hist", dir, path, []byte("---\nname: bad-hist\ntitle: bad\nhistory: none\n---\n## Process\nx\n")); err == nil {
		t.Fatal("expected unsupported history value to fail validation")
	}

	// UpdateConfig toggling latest -> all removes explicit history key cleanly.
	if err := UpdateConfig(d, ConfigPatch{
		Engine:  d.Engine,
		Output:  d.Output,
		Session: d.Session,
		History: HistoryAll,
	}); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	if d.EffectiveHistory() != HistoryAll || d.KeepLatestHistoryOnly() {
		t.Fatalf("expected HistoryAll after UpdateConfig, got %q", d.EffectiveHistory())
	}
	// Toggle back to latest persists history: latest.
	if err := UpdateConfig(d, ConfigPatch{
		Engine:  d.Engine,
		Output:  d.Output,
		Session: d.Session,
		History: HistoryLatest,
	}); err != nil {
		t.Fatalf("UpdateConfig back to latest failed: %v", err)
	}
	if !d.KeepLatestHistoryOnly() {
		t.Fatal("expected KeepLatestHistoryOnly=true after UpdateConfig")
	}
}

func TestLiveBlocksParseAndValidate(t *testing.T) {
	dir := t.TempDir()
	scriptsDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shPath := filepath.Join(scriptsDir, "live.sh")
	if err := os.WriteFile(shPath, []byte("#!/bin/bash\necho '{\"noop\": true}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dropPath := filepath.Join(dir, "DROP.md")
	validMD := `---
name: stock-live-test
title: 实时测试
description: 测试动态块解析
live_blocks:
  - id: quote-slot
    blocks: [QUOTE, kv, quote]
    source: ./scripts/live.sh
    trigger: [open, interval, manual]
    interval: 15s
    cooldown: 3s
    timeout_sec: 10
    update_header: true
    place: replace
---
## Process
测试。
`
	if err := os.WriteFile(dropPath, []byte(validMD), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ParseFile(dropPath)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if !d.HasLiveBlocks() || len(d.LiveBlocks) != 1 {
		t.Fatalf("expected 1 live block, got %+v", d.LiveBlocks)
	}
	lb := d.LiveBlockByID("quote-slot")
	if lb == nil {
		t.Fatal("LiveBlockByID returned nil")
	}
	if len(lb.Blocks) != 2 || lb.Blocks[0] != "quote" || lb.Blocks[1] != "kv" {
		t.Fatalf("expected deduplicated lowercased [quote kv], got %v", lb.Blocks)
	}
	if lb.ParsedInterval() != 15*time.Second || lb.ParsedCooldown() != 3*time.Second || lb.EffectiveTimeout() != 10*time.Second || lb.EffectivePlace() != "replace" {
		t.Fatalf("unexpected parsed timing/place: %+v", lb)
	}
	resolved, err := d.ResolvedLiveSource(*lb)
	if err != nil || resolved != shPath {
		t.Fatalf("ResolvedLiveSource mismatch: resolved=%q err=%v want=%q", resolved, err, shPath)
	}

	if _, _, errs := ValidateDropDir(dir); len(errs) > 0 {
		t.Fatalf("expected ValidateDropDir pass, got %v", errs)
	}

	// Non-executable script fails ValidateDropDir.
	_ = os.Chmod(shPath, 0o644)
	if _, _, errs := ValidateDropDir(dir); len(errs) == 0 {
		t.Fatal("expected ValidateDropDir to reject non-executable live script")
	}
	_ = os.Chmod(shPath, 0o755)

	invalidCases := []struct {
		name string
		yaml string
	}{
		{
			name: "duplicate id",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: ./scripts/live.sh\n  - id: a\n    blocks: [metrics]\n    source: ./scripts/live.sh\n",
		},
		{
			name: "invalid block type",
			yaml: "live_blocks:\n  - id: a\n    blocks: [unknown_widget]\n    source: ./scripts/live.sh\n",
		},
		{
			name: "path traversal",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: ../../etc/passwd\n",
		},
		{
			name: "absolute path",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: /bin/ls\n",
		},
		{
			name: "forbidden llm binary",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: claude\n",
		},
		{
			name: "interval below 5s",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: ./scripts/live.sh\n    trigger: [interval]\n    interval: 2s\n",
		},
		{
			name: "interval trigger missing interval",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: ./scripts/live.sh\n    trigger: [open, interval]\n",
		},
		{
			name: "timeout above 30s",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: ./scripts/live.sh\n    timeout_sec: 45\n",
		},
		{
			name: "invalid place",
			yaml: "live_blocks:\n  - id: a\n    blocks: [kv]\n    source: ./scripts/live.sh\n    place: sidebar\n",
		},
	}
	for _, tc := range invalidCases {
		raw := "---\nname: bad-live\ntitle: bad\n" + tc.yaml + "---\n## Process\nx\n"
		if _, err := ParseBytes("bad-live", dir, dropPath, []byte(raw)); err == nil {
			t.Fatalf("%s: expected ParseBytes error, got nil", tc.name)
		}
	}
}

func TestParseEffortField(t *testing.T) {
	dir := t.TempDir()
	dropPath := filepath.Join(dir, "DROP.md")
	d, err := ParseBytes("effort-ok", dir, dropPath, []byte("---\nname: effort-ok\ntitle: Effort\neffort: LOW\n---\n## Process\nhi\n"))
	if err != nil {
		t.Fatalf("expected valid effort, got %v", err)
	}
	if d.Effort != "low" {
		t.Fatalf("expected normalized effort=low, got %q", d.Effort)
	}
	if _, err := ParseBytes("effort-bad", dir, dropPath, []byte("---\nname: effort-bad\ntitle: Effort\neffort: turbo\n---\n## Process\nhi\n")); err == nil {
		t.Fatal("expected unsupported effort to fail")
	}
}
