package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

func TestBoardAndStickySuggestionsClickTabRelayBatchMergeAndConfirmGuard(t *testing.T) {
	now := time.Date(2026, 12, 14, 4, 15, 0, 0, time.Local)

	mustDrop := func(id, raw string) *drop.Drop {
		t.Helper()
		d, err := drop.ParseBytes(id, "", "", []byte(raw))
		if err != nil {
			t.Fatalf("parse %s: %v", id, err)
		}
		return d
	}

	docSum := mustDrop("doc-brief-summary", "---\nname: doc-brief-summary\ntitle: 在线文档速览\ndescription: 提炼在线文档结论\noutput: sticky\n---\n## Process\n总结。\n")
	omega := mustDrop("event-metric-analysis", "---\nname: event-metric-analysis\ntitle: 事件指标分析\ndescription: 分析 evt_xxx_click 埋点数据\noutput: sticky\n---\n## Process\n查埋点。\n")
	logCheck := mustDrop("gateway-log-triage", "---\nname: gateway-log-triage\ntitle: 日志巡检\ndescription: 排查后端异常日志\noutput: sticky\n---\n## Process\n查日志。\n")
	qaResolve := mustDrop("qa-conflict-resolver", "---\nname: qa-conflict-resolver\ntitle: QA 冲突解决\ndescription: 解 qa 分支冲突\ntask: true\noutput: sticky\n---\n## Process\n解冲突。\n")

	var launched []*drop.Plan
	var feedbackRecorded int
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) {
			launched = append(launched, p)
		},
		OnRecordFeedback: func(_ drop.DispatchFeedbackEntry) {
			feedbackRecorded++
		},
	})
	ctrl.Drops = []*drop.Drop{docSum, omega, logCheck, qaResolve}
	spec, err := drop.ParseDispatchBytes([]byte("---\nconfirm_only: [qa-conflict-resolver]\n---\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctrl.DispatchSpec = spec

	// Complete doc-brief-summary with 2 read-only suggestions + 1 confirm_only suggestion + 1 hallucinated ID.
	ctrl.BoardOpen = true
	ctrl.BoardViewMode = "focus"
	ctrl.SelectedID = "doc-brief-summary"
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  "plan-doc",
		RunID:   "r1",
		DropID:  "doc-brief-summary",
		Status:  runner.StatusPass,
		Elapsed: 1400 * time.Millisecond,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "新版助手入口 PRD 提炼完成",
			Metric:   "3 要点",
			Summary:  []string{"灰度比例：20%", "验收埋点：evt_assistant_open_click"},
			Content:  "完整 PRD 总结：第 3 节定义了 evt_assistant_open_click 埋点，且提及灰度期间需观察 trace-7788 超时。",
			Suggestions: []runner.NextSuggestion{
				{
					Drop:  "event-metric-analysis",
					Title: "分析埋点 evt_assistant_open_click",
					Input: "evt_assistant_open_click",
					Hint:  "核对 20% 灰度流量近 7 日 UV",
					Why:   "文档第 3 节定义了该核心验收埋点",
				},
				{
					Drop:  "gateway-log-triage",
					Title: "排查灰度 trace-7788 日志",
					Input: "trace-7788",
					Hint:  "检查是否有 KMS 或网关超时",
					Why:   "文档提及灰度偶发超时",
				},
				{
					Drop:  "qa-conflict-resolver",
					Title: "检查并解决 api-gateway QA 冲突",
					Input: "api-gateway",
					Hint:  "按 6 条原则解决冲突",
				},
				{
					Drop:  "hallucinated-nonexistent-drop",
					Title: "不该出现的幻觉节点",
				},
			},
		},
	}, now)

	// 1. Board Focus Card renders the 3 valid suggestions (stripping the 4th hallucinated ID) and supports Tab -> Shift+Tab -> Enter relay!
	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	boardTT.Frame()

	if !boardTT.HasText("建议继续排查") || !boardTT.HasText("全部运行 (3)") {
		t.Fatalf("expected suggestion bar with 3 valid suggestions on Board Focus Card, texts=%v", boardTT.Texts())
	}
	for _, txt := range boardTT.Texts() {
		if strings.Contains(txt, "幻觉节点") {
			t.Fatalf("expected hallucinated suggestion filtered out, saw %q", txt)
		}
	}

	// Press Tab -> focuses suggestion 0 and reveals micro-preview ("文档第 3 节定义了该核心验收埋点")
	boardTT.Key(0, ui.KeyTab)
	boardTT.Frame()
	if got := ctrl.SuggestionFocusIndex("focus:doc-brief-summary", 3); got != 0 {
		t.Fatalf("expected Tab to focus suggestion 0, got %d", got)
	}
	foundPreview := false
	for _, txt := range boardTT.Texts() {
		if strings.Contains(txt, "文档第 3 节") {
			foundPreview = true
			break
		}
	}
	if !foundPreview {
		t.Fatalf("expected Tab focus to reveal suggestion Why/Input preview, texts=%v", boardTT.Texts())
	}

	// Press Tab -> 1, then Shift+Tab -> back to 0, then Enter -> launches event-metric-analysis with 3-layer context!
	boardTT.Key(0, ui.KeyTab)
	boardTT.Frame()
	if got := ctrl.SuggestionFocusIndex("focus:doc-brief-summary", 3); got != 1 {
		t.Fatalf("expected second Tab to focus suggestion 1, got %d", got)
	}
	boardTT.Key(ui.Shift, ui.KeyTab)
	boardTT.Frame()
	if got := ctrl.SuggestionFocusIndex("focus:doc-brief-summary", 3); got != 0 {
		t.Fatalf("expected Shift+Tab to rewind to suggestion 0, got %d", got)
	}
	boardTT.Key(0, ui.KeyEnter)
	boardTT.Frame()

	if len(launched) != 1 {
		t.Fatalf("expected Enter on focused suggestion 0 to launch 1 plan, got %d", len(launched))
	}
	p1 := launched[0]
	if len(p1.EntryIDs) != 1 || p1.EntryIDs[0] != "event-metric-analysis" {
		t.Fatalf("expected event-metric-analysis launched, got %+v", p1.EntryIDs)
	}
	if p1.NodeInputs["event-metric-analysis"] != "evt_assistant_open_click" {
		t.Fatalf("expected targeted NodeInputs passed, got %+v", p1.NodeInputs)
	}
	if p1.NodeHints["event-metric-analysis"] != "核对 20% 灰度流量近 7 日 UV" {
		t.Fatalf("expected NodeHints passed, got %+v", p1.NodeHints)
	}
	if !strings.Contains(p1.InitialPrevOutput, "完整 PRD 总结") {
		t.Fatalf("expected upstream online doc summary passed in InitialPrevOutput, got %q", p1.InitialPrevOutput)
	}

	// 2. Desktop Glass Sticky Note: Peek shows "2 建议" badge; expanding to Standard & pressing Cmd+Enter on 2 read-only suggestions launches parallel plan without popping BoardOpen!
	delete(ctrl.NodeStates, "event-metric-analysis") // settle Step 1's run before parallel sticky test
	if len(ctrl.Stickies) != 1 {
		t.Fatalf("expected output: sticky to create 1 StickyNote, got %d", len(ctrl.Stickies))
	}
	note := ctrl.Stickies[0]
	// Replace note's suggestions with 2 read-only ones to test zero-modal Cmd+Enter parallel launch from desktop sticky
	note.Suggestions = note.Suggestions[:2]
	ctrl.BoardOpen = false
	launched = nil

	pw, ph := StickyDimensionsForNote(note)
	stickyPeekTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, pw, ph, ui.TesterOptions{Dark: true, Now: now})
	stickyPeekTT.Frame()
	if !stickyPeekTT.HasText("2 建议") {
		t.Fatalf("expected Peek sticky to display '2 建议' badge, texts=%v", stickyPeekTT.Texts())
	}

	_ = ctrl.StepStickyTier(note.ID, 1) // Peek -> Standard
	sw, sh := StickyDimensionsForNote(note)
	stickyStdTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	stickyStdTT.Frame()

	stickyStdTT.Key(ui.Cmd, ui.KeyEnter)
	stickyStdTT.Frame()
	if ctrl.BoardOpen {
		t.Fatal("launching read-only suggestions from Desktop Sticky should NOT pop open the 900px Logic Board")
	}
	if len(launched) != 1 || len(launched[0].Layers) != 1 || len(launched[0].Layers[0]) != 2 {
		t.Fatalf("expected Cmd+Enter on sticky to launch 2 nodes in parallel Layer 0, got %+v", launched)
	}
	if launched[0].NodeInputs["event-metric-analysis"] != "evt_assistant_open_click" || launched[0].NodeInputs["gateway-log-triage"] != "trace-7788" {
		t.Fatalf("expected isolated per-node NodeInputs on concurrent launch, got %+v", launched[0].NodeInputs)
	}

	// 3. Duplicate target drop merging: once prior runs settle, 2 suggestions pointing to event-metric-analysis
	// merge cleanly into 1 run with combined input & hints.
	delete(ctrl.NodeStates, "event-metric-analysis")
	delete(ctrl.NodeStates, "gateway-log-triage")
	launched = nil
	ctrl.TriggerSuggestions(note.ID, "doc-brief-summary", "sticky:"+note.ID, []runner.NextSuggestion{
		{Drop: "event-metric-analysis", Title: "查入口点击", Input: "evt_entry_click", Hint: "看点击 UV"},
		{Drop: "event-metric-analysis", Title: "查采纳转化", Input: "evt_apply_click", Hint: "看采纳率"},
	}, now)
	if len(launched) != 1 || len(launched[0].EntryIDs) != 1 {
		t.Fatalf("expected 2 suggestions for same node merged into 1 entry node, got %+v", launched)
	}
	if launched[0].NodeInputs["event-metric-analysis"] != "evt_entry_click\nevt_apply_click" {
		t.Fatalf("expected merged NodeInputs, got %q", launched[0].NodeInputs["event-metric-analysis"])
	}
	if launched[0].NodeHints["event-metric-analysis"] != "看点击 UV；看采纳率" {
		t.Fatalf("expected merged NodeHints, got %q", launched[0].NodeHints["event-metric-analysis"])
	}

	// 4. confirm_only / write guardrail: triggering qa-conflict-resolver pauses on PendingDispatch and preserves context on ConfirmPendingDispatch!
	launched = nil
	ctrl.TriggerSuggestion(note.ID, "doc-brief-summary", "sticky:"+note.ID, runner.NextSuggestion{
		Drop:  "qa-conflict-resolver",
		Title: "解决 api-gateway QA 冲突",
		Input: "api-gateway",
		Hint:  "按 6 条原则合并",
	}, now)
	if len(launched) != 0 || ctrl.PendingDispatch == nil || !ctrl.BoardOpen {
		t.Fatalf("expected confirm_only suggestion to pause on PendingDispatch with BoardOpen=true, launched=%d pending=%+v", len(launched), ctrl.PendingDispatch)
	}
	ctrl.ConfirmPendingDispatch(now)
	if len(launched) != 1 || launched[0].EntryIDs[0] != "qa-conflict-resolver" {
		t.Fatalf("expected ConfirmPendingDispatch to launch qa-conflict-resolver, got %+v", launched)
	}
	if launched[0].NodeInputs["qa-conflict-resolver"] != "api-gateway" || !strings.Contains(launched[0].InitialPrevOutput, "完整 PRD 总结") {
		t.Fatalf("expected ConfirmPendingDispatch to preserve NodeInputs & InitialPrevOutput, got inputs=%+v prev=%q", launched[0].NodeInputs, launched[0].InitialPrevOutput)
	}
	if feedbackRecorded != 0 {
		t.Fatalf("confirming a suggestion should not record false-positive routing correction feedback, got %d", feedbackRecorded)
	}

	// 5. Historical Read-Only Guard (histIdx > 0): suggestions render muted and ignore clicks.
	launched = nil
	ctrl.SetRunHistory([]runner.RunHistoryRecord{
		{
			Key:         "latest.md",
			DropID:      "doc-brief-summary",
			Title:       "在线文档速览",
			Status:      "pass",
			Passed:      true,
			Headline:    "最新记录",
			Suggestions: []runner.NextSuggestion{{Drop: "event-metric-analysis", Title: "最新建议", Input: "evt_new_click"}},
		},
		{
			Key:         "older.md",
			DropID:      "doc-brief-summary",
			Title:       "在线文档速览",
			Status:      "pass",
			Passed:      true,
			Headline:    "历史快照",
			Suggestions: []runner.NextSuggestion{{Drop: "event-metric-analysis", Title: "历史建议", Input: "evt_old_click"}},
		},
	})
	ctrl.BoardOpen = true
	ctrl.PendingDispatch = nil
	ctrl.BoardViewMode = "focus"
	ctrl.SelectedID = "doc-brief-summary"
	ctrl.SetNodeHistoryIndex("doc-brief-summary", 1)

	histTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	histTT.Frame()
	if !histTT.HasText("历史建议") {
		t.Fatalf("expected historical suggestion visible in read-only mode, texts=%v", histTT.Texts())
	}
	_ = histTT.Click("建议执行:event-metric-analysis")
	if len(launched) != 0 {
		t.Fatalf("expected read-only historical snapshot NOT to launch suggestion on click, got %d plans", len(launched))
	}
}

func TestSuggestions4StateAntiDuplicateLockAndV22VisualProof(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 25, 0, 0, time.Local)
	triageDrop, err := drop.ParseBytes("ci-pipeline-triage", "", "", []byte(`---
name: ci-pipeline-triage
title: 流水线问题排查
description: 排查在途 CI 流水线报错原因与 qa 分支冲突
engine: shell
run_script: ./scripts/run.sh
output: sticky
---
## Process
1. run
`))
	if err != nil {
		t.Fatal(err)
	}
	resolverDrop, err := drop.ParseBytes("qa-conflict-resolver", "", "", []byte(`---
name: qa-conflict-resolver
title: QA 冲突解决
description: 隔离 worktree 按 6 条原则解决 qa 冲突
task: true
output: sticky
engine: claude
permission: full
confirm_policy: agent
---
## Process
1. 解冲突
`))
	if err != nil {
		t.Fatal(err)
	}

	var launched []*drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) {
			launched = append(launched, plan)
		},
	})
	ctrl.Theme = ThemeModePlasma
	ctrl.StageBackdrop = true
	ctrl.Drops = []*drop.Drop{triageDrop, resolverDrop}

	sugs := []runner.NextSuggestion{
		{
			Drop:  "qa-conflict-resolver",
			Title: "解冲突 · web-editor (feat-diagram-block)",
			Input: "解决 web-editor feat-diagram-block qa 冲突",
			Why:   "diagram 与最新 origin/qa 存在 2 个文件冲突",
		},
		{
			Drop:  "qa-conflict-resolver",
			Title: "解冲突 · web-portal (feat/sdk-error-report)",
			Input: "解决 web-portal feat/sdk-error-report qa 冲突",
			Why:   "sdk-error 与最新 origin/qa 存在 1 个文件冲突",
		},
		{
			Drop:  "qa-conflict-resolver",
			Title: "解冲突 · web-portal (release/ssr-header-261110)",
			Input: "解决 web-portal release/ssr-header-261110 qa 冲突",
			Why:   "ssr-header-261110-qa 与最新 origin/qa 存在 4 个文件冲突",
		},
	}

	note := &StickyNote{
		ID:        "st-pipeline-wide",
		DropID:    triageDrop.ID,
		Title:     "流水线问题排查",
		Status:    "warn",
		Passed:    true,
		Metric:    "4 异常",
		Headline:  "我的 OE 流水线发现 3 条 QA 冲突、4 条节点报错",
		Size:      "wide",
		Tier:      TierWide,
		ActiveTab: "summary",
		Blocks: []runner.CardBlock{
			{
				Type: "metrics",
				Items: []runner.KVItem{
					{Key: "QA 冲突", Value: "3", Tone: "red"},
					{Key: "流水线报错", Value: "4", Tone: "red"},
					{Key: "我的在途流水线", Value: "5"},
					{Key: "正常流水线", Value: "1", Tone: "green"},
				},
			},
			{
				Type:  "callout",
				Tone:  "red",
				Title: "异常流水线速览",
				Text:  "web-editor:feat-diagram-block (失败 · 合并分支到qa); web-portal:feat/sdk-error-report (失败 · 合并分支qa)",
			},
		},
		Content:     "巡检 alice 在途 CI 流水线共 5 条（耗时 29.1s）：3 条与最新 `origin/qa` 冲突，4 条存在流水线节点报错。\n\n- `web-editor feat-diagram-block`: `src/packages/i18n/locales/en.ts`, `src/packages/i18n/locales/zh.ts`\n- `web-portal feat/sdk-error-report`: `app/components/docs/sdk.js`",
		Suggestions: sugs,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	ctrl.Stickies = []*StickyNote{note}

	sw, sh := StickyDimensionsForNote(note)
	if sh <= 440 {
		t.Fatalf("expected TierWide sticky height with 3 vertical suggestions to expand beyond 440, got %d", sh)
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		tt.SetScale(2)
	}
	tt.Frame()

	// All 3 full branch names must be cleanly visible without kn... truncation, and header shows 全部运行 (3).
	for _, want := range []string{
		"解冲突 · web-editor (feat-diagram-block)",
		"解冲突 · web-portal (feat/sdk-error-report)",
		"解冲突 · web-portal (release/ssr-header-261110)",
		"全部运行 (3)",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected wide sticky card to render full text %q, texts=%v", want, tt.Texts())
		}
	}

	// 1. Click row 1 -> launches 1 plan, flips row 1 to 运行中 & updates header CTA to 运行剩余 (2)!
	if err := tt.Click("建议执行:qa-conflict-resolver"); err != nil {
		t.Fatalf("Click row 1 failed: %v", err)
	}
	if len(launched) != 1 || launched[0].NodeInputs["qa-conflict-resolver"] != sugs[0].Input {
		t.Fatalf("expected single launch for row 1, got %+v", launched)
	}
	tt.Advance(12 * time.Second)
	tt.Frame()

	if !tt.HasText("运行中 12.0s") || !tt.HasText("运行剩余 (2)") {
		t.Fatalf("expected running capsule '运行中 12.0s' and dynamic header '运行剩余 (2)', texts=%v", tt.Texts())
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_suggestions_4state_wide_sticky_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// 2. Repeated click on running row 1 must NOT launch a duplicate run!
	if err := tt.Click("建议执行:qa-conflict-resolver"); err != nil {
		t.Fatalf("repeat click row 1 failed: %v", err)
	}
	if len(launched) != 1 {
		t.Fatalf("expected in-flight lock to block duplicate click on row 1, launched=%d", len(launched))
	}

	// 3. Same-drop concurrent collision guard: clicking row 2 (also qa-conflict-resolver) while row 1 is running
	// must NOT launch a colliding concurrent qa-conflict-resolver run!
	if err := tt.Click("建议执行:qa-conflict-resolver:2"); err != nil {
		t.Fatalf("click row 2 failed: %v", err)
	}
	if len(launched) != 1 {
		t.Fatalf("expected same-drop guard to prevent colliding qa-conflict-resolver launch while running, launched=%d", len(launched))
	}

	// 4. Complete run 1 -> row 1 shows 查看, clicking row 1 opens Focus View without launching a duplicate run!
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  launched[0].ID,
		DropID:  resolverDrop.ID,
		Status:  runner.StatusPass,
		Elapsed: 14 * time.Second,
		Result:  &runner.DropResult{Status: "pass", Passed: true, Headline: "第 1 条冲突已解决"},
	}, now.Add(14*time.Second))
	tt.Frame()
	if !tt.HasText("查看") || !tt.HasText("运行剩余 (2)") {
		t.Fatalf("expected completed row 1 to display 查看 while remaining=2, texts=%v", tt.Texts())
	}
	if err := tt.Click("建议执行:qa-conflict-resolver"); err != nil {
		t.Fatalf("click completed row 1 failed: %v", err)
	}
	if len(launched) != 1 || !ctrl.BoardOpen || ctrl.BoardViewMode != "focus" || ctrl.SelectedID != "qa-conflict-resolver" {
		t.Fatalf("expected clicking completed row 1 to open Focus View without re-running, launched=%d board=%v mode=%q sel=%q", len(launched), ctrl.BoardOpen, ctrl.BoardViewMode, ctrl.SelectedID)
	}

	// 5. Clicking header "并发执行全部建议" (运行剩余 (2)) launches ONLY the 2 remaining branches!
	ctrl.BoardOpen = false
	if err := tt.Click("并发执行全部建议"); err != nil {
		t.Fatalf("click 运行剩余 (2) failed: %v", err)
	}
	if len(launched) != 2 {
		t.Fatalf("expected 运行剩余 (2) to launch remaining suggestions, launched=%d", len(launched))
	}
	gotInput := launched[1].NodeInputs["qa-conflict-resolver"]
	if strings.Contains(gotInput, "web-editor") || !strings.Contains(gotInput, "feat/sdk-error-report") || !strings.Contains(gotInput, "release/ssr-header-261110") {
		t.Fatalf("expected 运行剩余 (2) to skip completed item 1 and run items 2+3 only, got %q", gotInput)
	}
	tt.Frame()
	if !tt.HasText("全部运行中") {
		t.Fatalf("expected header button to become quiet status '全部运行中' when 0 remain, texts=%v", tt.Texts())
	}
}
