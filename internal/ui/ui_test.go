package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

func init() {
	audioMutedForTest = true
}

func seedTestDrops(t *testing.T) []*drop.Drop {
	t.Helper()
	dir := t.TempDir()
	if _, err := drop.SeedBuiltins(dir); err != nil {
		t.Fatal(err)
	}
	drops, errs := drop.LoadAll(dir)
	if len(errs) != 0 {
		t.Fatalf("load errors: %v", errs)
	}
	return drops
}

func TestLogicBoardTieredDropTriggerAndLiveDAGRendering(t *testing.T) {
	var ranPlan *drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) { ranPlan = p },
	})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = true
	ctrl.StageBackdrop = true

	// 1. Multi-match .log drop -> lights up preview circuit (2 parallel + 1 serial downstream) without firing yet.
	logFile := filepath.Join(t.TempDir(), "app-error.log")
	_ = os.WriteFile(logFile, []byte("ERROR db conn timeout\n"), 0o644)
	ctrl.HandleDropOnBlackhole([]string{logFile}, "", "drop", time.Now())
	if ranPlan != nil {
		t.Fatal("multi-match drop should preview circuit first before firing")
	}
	if len(ctrl.MatchedList) != 2 || !ctrl.MatchedIDs["log-extract"] || !ctrl.MatchedIDs["log-stats"] || !ctrl.MatchedIDs["log-triage"] {
		t.Fatalf("expected parallel+serial preview highlighted, got matched=%+v ids=%+v", ctrl.MatchedList, ctrl.MatchedIDs)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: time.Now()})
	tt.Frame()

	// 2. Clicking "全部并行运行" fires the full parallel + serial DAG!
	if err := tt.Click("全部并行运行"); err != nil {
		t.Fatalf("click 全部并行运行 failed: %v", err)
	}
	if ranPlan == nil || !ranPlan.HasParallel() || !ranPlan.HasSerial() {
		t.Fatalf("expected parallel+serial DAG plan launched, got %+v", ranPlan)
	}

	// 3. Dropping an image matches exactly 1 node -> auto-runs immediately!
	ranPlan = nil
	ctrl.HandleDropOnBlackhole([]string{"/tmp/chart.png"}, "", "snip", time.Now())
	if ranPlan == nil || len(ranPlan.EntryIDs) != 1 || ranPlan.EntryIDs[0] != "ui-unslop-critic" {
		t.Fatalf("expected single-match image to auto-run ui-unslop-critic, got %+v", ranPlan)
	}

	// 4. Return to Zoomable Overview, zoom out to reveal all 13 nodes (no pagination!), select workspace-review -> Focus View -> parameter chip + 试跑一次!
	ranPlan = nil
	ctrl.ReturnToOverview()
	ctrl.ZoomScale = 0.65
	tt.Frame()
	if err := tt.Click("节点:workspace-review"); err != nil {
		t.Fatalf("select workspace-review failed: %v", err)
	}
	if err := tt.Click("参数:repo:api-gateway"); err != nil {
		t.Fatalf("click repo param chip failed: %v", err)
	}
	if err := tt.Click("启动"); err != nil {
		t.Fatalf("click 启动 failed: %v", err)
	}
	if ranPlan == nil || ranPlan.EntryIDs[0] != "workspace-review" || ranPlan.Params["repo"] != "api-gateway" {
		t.Fatalf("expected workspace-review launched with repo=api-gateway, got %+v", ranPlan)
	}
}

func TestPinResultToDesktopStickyNoteAndSettings(t *testing.T) {
	var copied string
	var savedCfg UserConfig
	var savedStickies []*StickyNote
	ctrl := NewController(Callbacks{
		OnCopy:           func(s string) { copied = s },
		OnConfigChange:   func(cfg UserConfig) { savedCfg = cfg },
		OnStickiesChange: func(notes []*StickyNote) { savedStickies = notes },
	})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = true
	ctrl.SelectedID = "log-triage"
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  "p1",
		DropID:  "log-triage",
		Status:  runner.StatusPass,
		Elapsed: 1800 * time.Millisecond,
		LogPath: "/tmp/onedrop/logs/20261211-log-triage.md",
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "Redis 连接池打满导致超时",
			Metric:   "14 异常",
			Summary:  []string{"最大连接数 64 已打满", "建议扩容至 256 并检查慢命令"},
			Content:  "完整排查报告内容",
		},
	}, time.Now())

	// OutputSticky on log-triage automatically pinned a sticky note!
	if len(ctrl.Stickies) != 1 || len(savedStickies) != 1 {
		t.Fatalf("expected auto-pinned sticky note for output:sticky drop, got %d", len(ctrl.Stickies))
	}
	note := ctrl.Stickies[0]
	if note.Expanded {
		t.Fatal("expected freshly pinned sticky note to land at Medium compact state (Expanded=false)")
	}
	mw, mh := StickyDimensionsFor(note.Size, note.Expanded)
	if mw != 328 || mh != 178 {
		t.Fatalf("expected Medium landing dimensions 328x178, got %dx%d", mw, mh)
	}

	medTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, mw, mh, ui.TesterOptions{Dark: true, Now: time.Now()})
	medTT.Frame()
	if err := medTT.Click("展开便签"); err != nil {
		t.Fatalf("click 展开便签 on medium sticky failed: %v", err)
	}
	if !note.Expanded {
		t.Fatal("expected note.Expanded=true after clicking 展开便签")
	}

	stTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, StickyWidth, StickyHeight, ui.TesterOptions{Dark: true, Now: time.Now()})
	stTT.Frame()

	if err := stTT.Click("复制要点:0"); err != nil {
		t.Fatalf("click sticky line failed: %v", err)
	}
	if note.Lines[0].Checked || copied != "最大连接数 64 已打满" {
		t.Fatalf("expected sticky bullet copied without mutating checked state, checked=%v copied=%q", note.Lines[0].Checked, copied)
	}
	if err := stTT.Click("关闭便签"); err != nil {
		t.Fatalf("click 关闭便签 failed: %v", err)
	}
	if len(ctrl.Stickies) != 0 {
		t.Fatalf("expected sticky dismissed, got %d", len(ctrl.Stickies))
	}

	// Verify Unified Settings Scheme B: fallback default agent & external session retention live in Tab 0 (引擎与调度).
	ctrl.ToggleSettings()
	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: time.Now()})
	boardTT.Frame()

	if err := boardTT.Click("Agent:codex"); err != nil {
		t.Fatalf("click Agent:codex failed: %v", err)
	}
	if err := boardTT.Click("保留外部会话"); err != nil {
		t.Fatalf("click 保留外部会话 failed: %v", err)
	}
	if savedCfg.DefaultAgent != "codex" || !savedCfg.KeepSession {
		t.Fatalf("expected codex + KeepSession=true saved, got %+v", savedCfg)
	}
}

func TestBackgroundScheduledTriggerStickyTabsReplaceAndSessionReset(t *testing.T) {
	resetCalled := ""
	ctrl := NewController(Callbacks{
		OnResetSession: func(dropID string) { resetCalled = dropID },
	})
	d, err := drop.ParseBytes("daily-brief", t.TempDir(), "/tmp/DROP.md", []byte(`---
name: daily-brief
title: 每日早报
output: sticky
engine: grok
model: grok-4.5
session: continue
watch:
  at: "09:00"
  missed: run_once
sticky:
  size: wide
  position: top-right
  default_tab: summary
  replace: true
---
## Process
整理今日重点
`))
	if err != nil {
		t.Fatal(err)
	}
	ctrl.Drops = []*drop.Drop{d}
	ctrl.BoardOpen = false

	now := time.Now()
	ctrl.HandleBackgroundTrigger(d.ID, nil, "", "sentinel", now)
	if ctrl.BoardOpen {
		t.Fatal("background scheduled trigger must NOT pop open the Logic Board")
	}
	planID := ctrl.ActivePlan.ID
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:      planID,
		DropID:      d.ID,
		Status:      runner.StatusPass,
		SessionMode: drop.SessionContinue,
		SessionID:   "sid-001",
		SessionTurn: 1,
		RawTail:     "第一轮完整会话内容",
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "今日 3 项优先事项已整理",
			Metric:   "3 项",
			Summary:  []string{"完成接口联调", "检查 Redis 内存水位"},
			Content:  "今日汇总正文：整体平稳，重点关注下午联调与缓存内存。",
		},
	}, now)

	if len(ctrl.Stickies) != 1 || ctrl.Stickies[0].Size != "wide" || ctrl.Stickies[0].SessionTurn != 1 {
		t.Fatalf("expected 1 wide sticky on turn 1, got %+v", ctrl.Stickies)
	}
	firstID := ctrl.Stickies[0].ID

	// Second run must replace in-place (still 1 sticky with same ID, updated to turn 2).
	ctrl.HandleBackgroundTrigger(d.ID, nil, "", "sentinel", now.Add(time.Hour))
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:      ctrl.ActivePlan.ID,
		DropID:      d.ID,
		Status:      runner.StatusPass,
		SessionMode: drop.SessionContinue,
		SessionID:   "sid-001",
		SessionTurn: 2,
		RawTail:     "第二轮续聊内容：承接上午接口联调进度",
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "下午更新：接口联调已通过",
			Metric:   "第 2 轮",
			Summary:  []string{"联调完成，无报错", "Redis 内存已回落"},
			Content:  "承接早报上下文：上午标注的 2 项重点均已收口。",
		},
	}, now.Add(time.Hour))
	if len(ctrl.Stickies) != 1 || ctrl.Stickies[0].ID != firstID || ctrl.Stickies[0].SessionTurn != 2 {
		t.Fatalf("expected in-place replace on same sticky ID, got %+v", ctrl.Stickies)
	}

	ctrl.Stickies[0].Expanded = true
	w, h := StickyDimensions(ctrl.Stickies[0].Size)
	stTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, ctrl.Stickies[0])
	}, w, h, ui.TesterOptions{Dark: true, Now: now})
	stTT.Frame()

	if err := stTT.Click("贴板切换:详情"); err != nil {
		t.Fatalf("click detail tab failed: %v", err)
	}
	if ctrl.Stickies[0].ActiveTab != "detail" {
		t.Fatalf("expected active tab detail, got %q", ctrl.Stickies[0].ActiveTab)
	}
	stTT.Frame()
	if err := stTT.Click("新开会话"); err != nil {
		t.Fatalf("click reset session failed: %v", err)
	}
	if resetCalled != d.ID {
		t.Fatalf("expected OnResetSession(%q), got %q", d.ID, resetCalled)
	}

	// Verify collapsed Concept D Adaptive Status Bar renders running traffic badge and clicking opens Board on that node.
	ctrl.BoardOpen = false
	ctrl.NodeStates[d.ID].Status = runner.StatusRunning
	ctrl.NodeStates[d.ID].StartedAt = now.Add(-3200 * time.Millisecond)
	ctrl.NodeStates[d.ID].Elapsed = 3200 * time.Millisecond
	ew, eh := EdgeDockDimensionsFor(ctrl.DockTrafficCounts())
	if ew != EdgeRunningWidth || eh != EdgeRunningHeight {
		t.Fatalf("expected expanded Concept D running bar dimensions %dx%d, got %dx%d", EdgeRunningWidth, EdgeRunningHeight, ew, eh)
	}
	edgeTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, ew, eh, ui.TesterOptions{Dark: true, Now: now})
	edgeTT.Frame()
	if err := edgeTT.Click("运行中节点"); err != nil {
		t.Fatalf("click running traffic badge failed: %v", err)
	}
	if !ctrl.BoardOpen || ctrl.SelectedID != d.ID {
		t.Fatalf("expected BoardOpen=true SelectedID=%q, got open=%v sel=%q", d.ID, ctrl.BoardOpen, ctrl.SelectedID)
	}
}

func TestTooltipThemeContrastAndHoverRender(t *testing.T) {
	// Permanent regression guard: MyGo's Tooltip falls back to (Text, Background) when
	// Inverse/InverseText are unset. With transparent windows (Background.A == 0), unset
	// InverseText caused a blank white box with completely invisible alpha=0 text.
	th := transparentDarkTheme()
	if th.Inverse.A < 220 {
		t.Fatalf("expected opaque dark tooltip background Inverse.A>=220, got %+v", th.Inverse)
	}
	if th.InverseText.A < 220 {
		t.Fatalf("expected opaque high-contrast tooltip text InverseText.A>=220, got %+v", th.InverseText)
	}
	bgLum := (int(th.Inverse.R)*299 + int(th.Inverse.G)*587 + int(th.Inverse.B)*114) / 1000
	fgLum := (int(th.InverseText.R)*299 + int(th.InverseText.G)*587 + int(th.InverseText.B)*114) / 1000
	if fgLum-bgLum < 140 {
		t.Fatalf("expected dark tooltip surface with bright text (contrast >= 140), got bgLum=%d fgLum=%d", bgLum, fgLum)
	}

	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = true
	now := time.Now()
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	chipRect, ok := tt.Find("节点:log-extract")
	if !ok {
		t.Fatal("could not find 节点:log-extract on main board")
	}
	// Hover over the node and advance past TooltipDelay so the DROP.md tooltip overlay opens.
	tt.Move(chipRect.X+24, chipRect.Y+chipRect.H/2)
	tt.Advance(500 * time.Millisecond)

	targetDrop := ctrl.DropByID("log-extract")
	if targetDrop == nil || targetDrop.Description == "" {
		t.Fatal("expected log-extract drop with non-empty description")
	}
	if !tt.HasText(compactPreview(targetDrop.Description, 44)) {
		t.Fatalf("expected compact 1-line tooltip description %q to be rendered, texts=%v", compactPreview(targetDrop.Description, 44), tt.Texts())
	}
	if tt.HasText("执行流程 · log-extract/DROP.md") {
		t.Fatalf("did not expect legacy truncated DROP.md block in V22 inspector tooltip, texts=%v", tt.Texts())
	}
	for _, want := range []string{"执行时机", "匹配输入后手动触发", "触发条件", "文件 · .log .out", "输出形态", "主面板结果卡"} {
		if !tt.HasText(want) {
			t.Fatalf("expected V22 inspector text %q in hover tooltip, texts=%v", want, tt.Texts())
		}
	}
}

func TestNewNodeAndAtomicEditNodeViews(t *testing.T) {
	var forgedInstruction string
	var updatedDropID string
	var updatedPatch drop.ConfigPatch
	var refinedDropID, refinedPrompt string

	ctrl := NewController(Callbacks{
		OnForgeDrop: func(instruction, _ string) {
			forgedInstruction = instruction
		},
		OnUpdateDropConfig: func(d *drop.Drop, patch drop.ConfigPatch) error {
			updatedDropID = d.ID
			updatedPatch = patch
			return nil
		},
		OnRefineDrop: func(d *drop.Drop, instruction string) {
			refinedDropID = d.ID
			refinedPrompt = instruction
		},
	})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = true

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: time.Now()})
	tt.Frame()

	// 1. Dedicated "+ 新建节点" view is completely separate from main board.
	if err := tt.Click("新建节点"); err != nil {
		t.Fatalf("click 新建节点 failed: %v", err)
	}
	if !ctrl.ForgeOpen {
		t.Fatal("expected ForgeOpen=true")
	}
	if err := tt.Click("新建引擎:ChatGPT"); err != nil {
		t.Fatalf("click 新建引擎:ChatGPT failed: %v", err)
	}
	if err := tt.Click("示例:SQL 慢查询分析"); err != nil {
		t.Fatalf("click starter example failed: %v", err)
	}
	if err := tt.Click("创建节点"); err != nil {
		t.Fatalf("click 创建节点 failed: %v", err)
	}
	if forgedInstruction == "" || ctrl.ForgeEngine != "codex" {
		t.Fatalf("expected OnForgeDrop called with codex hint, got engine=%q instr=%q", ctrl.ForgeEngine, forgedInstruction)
	}

	// Return to Overview, drill into Focus View for log-triage, and open atomic "调整节点" view.
	if err := tt.Click("返回面板"); err != nil {
		t.Fatalf("click 返回面板 failed: %v", err)
	}
	if err := tt.Click("节点:log-triage"); err != nil {
		t.Fatalf("click 节点:log-triage failed: %v", err)
	}
	if err := tt.Click("调整节点"); err != nil {
		t.Fatalf("click 调整节点 failed: %v", err)
	}
	if ctrl.EditNodeID != "log-triage" {
		t.Fatalf("expected EditNodeID=log-triage, got %q", ctrl.EditNodeID)
	}
	if err := tt.Click("节点引擎:Grok"); err != nil {
		t.Fatalf("click 节点引擎:Grok failed: %v", err)
	}
	if err := tt.Click("节点会话:持久会话"); err != nil {
		t.Fatalf("click 节点会话:持久会话 failed: %v", err)
	}
	if err := tt.Click("保存节点配置"); err != nil {
		t.Fatalf("click 保存节点配置 failed: %v", err)
	}
	if updatedDropID != "log-triage" || updatedPatch.Engine != "grok" || updatedPatch.Session != drop.SessionContinue {
		t.Fatalf("expected atomic DROP.md patch (grok + continue), got id=%q patch=%+v", updatedDropID, updatedPatch)
	}

	// Channel 2: AI rewrite of THIS specific DROP.md
	ctrl.RefinePrompt = "增加统计慢查询 Top 5"
	tt.Frame()
	if err := tt.Click("AI改写提交"); err != nil {
		t.Fatalf("click AI改写提交 failed: %v", err)
	}
	if refinedDropID != "log-triage" || refinedPrompt != "增加统计慢查询 Top 5" {
		t.Fatalf("expected OnRefineDrop for log-triage, got id=%q prompt=%q", refinedDropID, refinedPrompt)
	}

	// Safe 2-step inline Uninstall from Edit Node view: first click arms confirmation, second click deletes.
	ctrl.Stickies = []*StickyNote{{ID: "s1", DropID: "log-triage", Title: "日志根因排查"}}
	tt.Frame()
	if err := tt.Click("一键卸载节点"); err != nil {
		t.Fatalf("first click 一键卸载节点 failed: %v", err)
	}
	if ctrl.DropByID("log-triage") == nil || !tt.HasText("确认卸载？") {
		t.Fatalf("expected first click to arm inline confirmation without deleting yet, texts=%v", tt.Texts())
	}
	if err := tt.Click("一键卸载节点"); err != nil {
		t.Fatalf("second click 一键卸载节点 failed: %v", err)
	}
	if ctrl.DropByID("log-triage") != nil || len(ctrl.Stickies) != 0 || ctrl.EditNodeID != "" {
		t.Fatalf("expected log-triage uninstalled and sticky dismissed, drop=%v stickies=%d editID=%q",
			ctrl.DropByID("log-triage"), len(ctrl.Stickies), ctrl.EditNodeID)
	}
}

func TestCollapsedBarNeverRendersInWindowTooltips(t *testing.T) {
	now := time.Now()
	// 1. Idle pill: hovering clipboard button and standby expand button must NEVER spawn clipped tooltip overlays.
	idleCtrl := NewController(Callbacks{})
	idleCtrl.Drops = seedTestDrops(t)
	iw, ih := EdgeDockDimensionsFor(idleCtrl.DockTrafficCounts())
	idleTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, idleCtrl)
	}, iw, ih, ui.TesterOptions{Dark: true, Now: now})
	idleTT.Frame()
	baselineTexts := append([]string(nil), idleTT.Texts()...)

	for _, target := range []string{"收起态一键剪贴板", "展开面板"} {
		r, ok := idleTT.Find(target)
		if !ok {
			t.Fatalf("expected target %q in idle collapsed pill", target)
		}
		idleTT.Move(r.X+r.W/2, r.Y+r.H/2)
		idleTT.Advance(500 * time.Millisecond)
		if got := idleTT.Texts(); len(got) != len(baselineTexts) {
			t.Fatalf("hovering %q inside 36px collapsed pill must NOT render in-window tooltip; baseline=%v got=%v", target, baselineTexts, got)
		}
	}

	// 2. Active pill with deciding + running/passed/failed badges: hovering any badge must NOT spawn tooltips.
	actCtrl := NewController(Callbacks{})
	actCtrl.Drops = seedTestDrops(t)
	actCtrl.Deciding = true
	actCtrl.NodeStates["log-extract"] = &NodeLiveState{DropID: "log-extract", Status: runner.StatusRunning, StartedAt: now}
	actCtrl.NodeStates["log-stats"] = &NodeLiveState{DropID: "log-stats", Status: runner.StatusPass, StartedAt: now}
	actCtrl.NodeStates["log-triage"] = &NodeLiveState{DropID: "log-triage", Status: runner.StatusFail, StartedAt: now}
	aw, ah := EdgeDockDimensionsForState(1, 1, 1, true)
	actTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, actCtrl)
	}, aw, ah, ui.TesterOptions{Dark: true, Now: now})
	actTT.Frame()
	actBaseline := append([]string(nil), actTT.Texts()...)
	for _, target := range []string{"收起态一键剪贴板", "决策匹配中", "运行中节点", "已完成节点", "异常节点"} {
		r, ok := actTT.Find(target)
		if !ok {
			t.Fatalf("expected target %q in active collapsed pill", target)
		}
		actTT.Move(r.X+r.W/2, r.Y+r.H/2)
		actTT.Advance(500 * time.Millisecond)
		if got := actTT.Texts(); len(got) != len(actBaseline) {
			t.Fatalf("hovering %q inside active collapsed pill must NOT render in-window tooltip; baseline=%v got=%v", target, actBaseline, got)
		}
	}
}

func TestEscapeKeyAndAnchoredRightResizeAndEmptyGuard(t *testing.T) {
	now := time.Now()
	decided := false
	ctrl := NewController(Callbacks{
		OnDecideRoute: func(_ drop.DropInput, _ bool) { decided = true },
	})
	ctrl.Drops = seedTestDrops(t)

	// 1. Empty clipboard guard on main board must NOT stage blank input or trigger Decision Agent.
	ctrl.HandleDropOnBlackhole(nil, "   ", "clipboard", now)
	if ctrl.StagedInput != nil || decided {
		t.Fatalf("empty clipboard must not stage input or call decision agent; staged=%v decided=%v", ctrl.StagedInput, decided)
	}

	// 2. Escape closes sub-views first, then collapses main board.
	ctrl.OpenForge()
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if ctrl.ForgeOpen || !ctrl.BoardOpen {
		t.Fatalf("first Escape should return from + 新建节点 to main board; forge=%v board=%v", ctrl.ForgeOpen, ctrl.BoardOpen)
	}
	tt.Key(0, ui.KeyEscape)
	if ctrl.BoardOpen {
		t.Fatal("second Escape on main board should collapse back to floating status bar")
	}

	// 3. Right-edge anchored resize keeps right edge rock-steady when pill widens/shrinks on right half of display.
	wa := mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}
	rightStart := 1440 - 168 - 18 // right edge = 1422
	widenedX := anchoredResizeX(rightStart, 168, 254, wa)
	if widenedX+254 != rightStart+168 {
		t.Fatalf("expected right edge preserved when widening on right half: got %d+254=%d want %d", widenedX, widenedX+254, rightStart+168)
	}
	shrunkX := anchoredResizeX(widenedX, 254, 168, wa)
	if shrunkX != rightStart {
		t.Fatalf("expected pill to return to exact rightStart=%d when shrinking back, got %d", rightStart, shrunkX)
	}
	// On left half of display, left edge stays anchored.
	if leftX := anchoredResizeX(24, 168, 254, wa); leftX != 24 {
		t.Fatalf("expected left edge anchored on left half, got %d", leftX)
	}
}

func TestCollapsedDockConceptDAndPositionPersistence(t *testing.T) {
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = false

	now := time.Now()
	// 1. Idle state: whisper-thin 118x34 pill with zero task-list clutter; click standby dot expands board.
	iw, ih := EdgeDockDimensionsFor(ctrl.DockTrafficCounts())
	if iw != EdgeStripWidth || ih != EdgeStripHeight {
		t.Fatalf("expected Concept D idle dimensions %dx%d, got %dx%d", EdgeStripWidth, EdgeStripHeight, iw, ih)
	}
	idleTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, iw, ih, ui.TesterOptions{Dark: true, Now: now})
	idleTT.Frame()
	if !idleTT.HasText("OneDrop") {
		t.Fatalf("expected OneDrop wordmark on Concept D idle pill, texts=%v", idleTT.Texts())
	}
	if err := idleTT.Click("展开面板"); err != nil {
		t.Fatalf("click 展开面板 on idle pill failed: %v", err)
	}
	if !ctrl.BoardOpen {
		t.Fatal("expected clicking idle standby dot to open board")
	}

	// 2. Mixed traffic-light state: 2 running (amber) + 1 passed (green) + 1 failed (red)
	ctrl.BoardOpen = false
	ctrl.NodeStates["multi-log-workflow"] = &NodeLiveState{DropID: "multi-log-workflow", Status: runner.StatusRunning, StartedAt: now.Add(-3 * time.Second)}
	ctrl.NodeStates["workspace-review"] = &NodeLiveState{DropID: "workspace-review", Status: runner.StatusRunning, StartedAt: now.Add(-1 * time.Second)}
	ctrl.NodeStates["log-extract"] = &NodeLiveState{DropID: "log-extract", Status: runner.StatusPass, StartedAt: now.Add(-5 * time.Second)}
	ctrl.NodeStates["log-triage"] = &NodeLiveState{DropID: "log-triage", Status: runner.StatusFail, StartedAt: now.Add(-2 * time.Second)}

	r, p, f := ctrl.DockTrafficCounts()
	if r != 2 || p != 1 || f != 1 {
		t.Fatalf("expected traffic counts (2,1,1), got (%d,%d,%d)", r, p, f)
	}
	mw, mh := EdgeDockDimensionsFor(r, p, f)
	mixTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, mw, mh, ui.TesterOptions{Dark: true, Now: now})
	mixTT.Frame()
	if err := mixTT.Click("异常节点"); err != nil {
		t.Fatalf("click red fail badge failed: %v", err)
	}
	if !ctrl.BoardOpen || ctrl.SelectedID != "log-triage" {
		t.Fatalf("expected clicking fail badge to open log-triage, open=%v sel=%q", ctrl.BoardOpen, ctrl.SelectedID)
	}

	// 3. DockPos & BoardPos persist across config save/load and preserve free-dragged coordinates.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	ctrl.SetDockPos(140, 220)
	ctrl.SetBoardPos(320, 180)
	if err := SaveUserConfig(cfgPath, ctrl.UserConfig()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	reloaded := LoadUserConfig(cfgPath)
	if reloaded.DockPos == nil || reloaded.DockPos.X != 140 || reloaded.DockPos.Y != 220 {
		t.Fatalf("expected persisted DockPos (140,220), got %+v", reloaded.DockPos)
	}
	if reloaded.BoardPos == nil || reloaded.BoardPos.X != 320 || reloaded.BoardPos.Y != 180 {
		t.Fatalf("expected persisted BoardPos (320,180), got %+v", reloaded.BoardPos)
	}

	wa := mygo.Rectangle{X: 0, Y: 28, Width: 1728, Height: 1050}
	cx, cy := clampRectToWorkArea(140, 220, mw, mh, wa)
	if cx != 140 || cy != 220 {
		t.Fatalf("expected dragged position (140,220) preserved verbatim, got (%d,%d)", cx, cy)
	}
	cx, cy = clampRectToWorkArea(1680, 1060, mw, mh, wa)
	if cx != 1728-mw || cy != 28+1050-mh {
		t.Fatalf("expected soft clamp inside work area, got (%d,%d)", cx, cy)
	}
}

func TestCollapsedClipboardAndDecisionAgentConfig(t *testing.T) {
	var decidedInput drop.DropInput
	var decidedFromCollapsed bool
	var launchedPlan *drop.Plan
	var savedCfg UserConfig

	ctrl := NewController(Callbacks{
		OnDecideRoute: func(in drop.DropInput, fromCollapsed bool) {
			decidedInput = in
			decidedFromCollapsed = fromCollapsed
		},
		OnRunPlan: func(p *drop.Plan) {
			launchedPlan = p
		},
		OnConfigChange: func(cfg UserConfig) {
			savedCfg = cfg
		},
	})
	// Keep only file/task nodes (no catch-all text rule) so arbitrary clipboard text exercises
	// the Platform Decision Agent smart-routing path.
	for _, d := range seedTestDrops(t) {
		if d.ID != "text-polish" {
			ctrl.Drops = append(ctrl.Drops, d)
		}
	}
	ctrl.BoardOpen = false
	ctrl.Clipboard = "帮我查一下这段报错日志为什么超时: redis pool timeout"

	now := time.Now()
	iw, ih := EdgeDockDimensionsForState(0, 0, 0, false)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, iw, ih, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	// 1. Clicking 1-click clipboard button on collapsed pill triggers Decision Agent routing seamlessly.
	if err := tt.Click("收起态一键剪贴板"); err != nil {
		t.Fatalf("click 收起态一键剪贴板 failed: %v", err)
	}
	if !ctrl.Deciding || !decidedFromCollapsed || decidedInput.Source != "clipboard" {
		t.Fatalf("expected Decision Agent triggered from collapsed pill, deciding=%v fromCollapsed=%v in=%+v",
			ctrl.Deciding, decidedFromCollapsed, decidedInput)
	}

	// 2. When Decision Agent picks a node, it launches while keeping the collapsed pill quiet (not popping big board).
	ctrl.ApplyDecisionResult(decidedInput, &runner.DecisionResult{
		Action:  "run",
		NodeIDs: []string{"log-extract"},
		Reason:  "日志报错交给日志异常抽取",
	}, nil, true, now)
	if ctrl.Deciding || ctrl.BoardOpen || launchedPlan == nil || launchedPlan.EntryIDs[0] != "log-extract" {
		t.Fatalf("expected silent launch on collapsed pill, deciding=%v boardOpen=%v plan=%+v",
			ctrl.Deciding, ctrl.BoardOpen, launchedPlan)
	}

	// 3. Smart Dispatch settings view ("智能调度") lives on Unified Settings Tab 0.
	ctrl.OpenBoard()
	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	boardTT.Frame()
	if err := boardTT.Click("打开设置"); err != nil {
		t.Fatalf("click 打开设置 failed: %v", err)
	}
	if !ctrl.SettingsOpen || ctrl.SettingsTab != 0 {
		t.Fatalf("expected Unified Settings Tab 0 open, got open=%v tab=%d", ctrl.SettingsOpen, ctrl.SettingsTab)
	}
	if err := boardTT.Click("调度Agent:grok"); err != nil {
		t.Fatalf("click 调度Agent:grok failed: %v", err)
	}
	if err := boardTT.Click("执行方式:分析后确认再执行"); err != nil {
		t.Fatalf("click 执行方式:分析后确认再执行 failed: %v", err)
	}
	if savedCfg.DecisionAgent != "grok" || savedCfg.EffectiveDispatchMode() != DispatchModeConfirm {
		t.Fatalf("expected DecisionAgent=grok DispatchMode=confirm persisted, got %+v", savedCfg)
	}
	if err := boardTT.Click("执行方式:仅规则精确匹配"); err != nil {
		t.Fatalf("click 执行方式:仅规则精确匹配 failed: %v", err)
	}
	if savedCfg.EffectiveDispatchMode() != DispatchModeOff || savedCfg.EffectiveDecisionAuto() {
		t.Fatalf("expected DispatchMode=off DecisionAuto=false persisted, got %+v", savedCfg)
	}
	opts := savedCfg.RunOptions()
	if opts.DecisionAgent != "grok" {
		t.Fatalf("expected RunOptions.DecisionAgent=grok, got %+v", opts)
	}
}

func TestSmartDispatchExpandedNonNodeConfirmAndErrorCorrection(t *testing.T) {
	now := time.Now()
	var (
		launchedPlan  *drop.Plan
		canceledPlan  string
		recordedFB    []drop.DispatchFeedbackEntry
		lastHint      string
		lastPrevNodes []string
		decideCalls   int
	)
	ctrl := NewController(Callbacks{
		OnRunPlan:    func(p *drop.Plan) { launchedPlan = p },
		OnCancelPlan: func(id string) { canceledPlan = id },
		OnDecideRouteWithCorrection: func(_ drop.DropInput, prev []string, hint string, _ bool) {
			decideCalls++
			lastPrevNodes = append([]string(nil), prev...)
			lastHint = hint
		},
		OnRecordFeedback: func(e drop.DispatchFeedbackEntry) {
			recordedFB = append(recordedFB, e)
		},
	})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = true

	// 1. Expanded non-node drop with 2+ matching rules invokes Smart Dispatch when enabled!
	logFile := filepath.Join(t.TempDir(), "api-error.log")
	_ = os.WriteFile(logFile, []byte("ERROR timeout\n"), 0o644)
	ctrl.SetDispatchMode(DispatchModeConfirm)
	ctrl.HandleDropOnBlackhole([]string{logFile}, "", "drop", now)
	if decideCalls != 1 || !ctrl.Deciding {
		t.Fatalf("expected expanded non-node ambiguous drop to invoke Smart Dispatch, calls=%d deciding=%v", decideCalls, ctrl.Deciding)
	}

	// 2. Confirm mode: AI proposes log-extract -> must NOT auto-run; shows confirmation card!
	in := drop.ClassifyInput([]string{logFile}, "", "drop")
	ctrl.ApplyDecisionResult(in, &runner.DecisionResult{
		Action:  "run",
		NodeIDs: []string{"log-extract"},
		Reason:  "判断为线上报错日志，推荐日志异常抽取",
	}, nil, false, now)
	if launchedPlan != nil || ctrl.PendingDispatch == nil {
		t.Fatalf("confirm mode must pause for user confirmation; launched=%v pending=%v", launchedPlan, ctrl.PendingDispatch)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()
	if !tt.HasText("智能调度 · 待确认") {
		t.Fatalf("expected pending dispatch confirmation card rendered, texts=%v", tt.Texts())
	}

	// 3. Error Correction Path A: 1-sentence correction triggers re-analysis with prevNodeIDs + hint!
	ctrl.PendingDispatch.CorrectionText = "不要抽片段，直接统计各类报错频次"
	tt.Frame()
	if err := tt.Click("按纠错重新分析"); err != nil {
		t.Fatalf("click 按纠错重新分析 failed: %v", err)
	}
	if decideCalls != 2 || lastHint != "不要抽片段，直接统计各类报错频次" || len(lastPrevNodes) != 1 || lastPrevNodes[0] != "log-extract" {
		t.Fatalf("expected re-analysis with correction context, calls=%d prev=%v hint=%q", decideCalls, lastPrevNodes, lastHint)
	}

	// AI returns revised suggestion log-stats -> user clicks 确认执行调度 -> runs AND records learned feedback!
	ctrl.ApplyDecisionResult(in, &runner.DecisionResult{
		Action:  "run",
		NodeIDs: []string{"log-stats"},
		Reason:  "按纠错改为统计报错频次",
	}, nil, false, now)
	tt.Frame()
	if err := tt.Click("确认执行调度"); err != nil {
		t.Fatalf("click 确认执行调度 failed: %v", err)
	}
	if launchedPlan == nil || launchedPlan.EntryIDs[0] != "log-stats" {
		t.Fatalf("expected log-stats launched after confirmation, got %+v", launchedPlan)
	}
	if len(recordedFB) != 1 || recordedFB[0].PreferredNodes[0] != "log-stats" || recordedFB[0].WrongNodes[0] != "log-extract" {
		t.Fatalf("expected correction feedback recorded (log-extract -> log-stats), got %+v", recordedFB)
	}

	// 4. Auto mode + Post-Auto "选错了？改派" (后悔药) cancels mistaken run, reassigns to right node, and records feedback!
	ctrl.SetDispatchMode(DispatchModeAuto)
	launchedPlan = nil
	ctrl.ApplyDecisionResult(in, &runner.DecisionResult{
		Action:  "run",
		NodeIDs: []string{"log-extract"},
		Reason:  "自动匹配日志异常抽取",
	}, nil, false, now)
	if launchedPlan == nil || launchedPlan.EntryIDs[0] != "log-extract" || ctrl.LastDispatch == nil {
		t.Fatalf("auto mode should launch immediately and track LastDispatch, plan=%+v last=%+v", launchedPlan, ctrl.LastDispatch)
	}
	mistakenPlanID := launchedPlan.ID
	tt.Frame()
	if err := tt.Click("选错了改派节点"); err != nil {
		t.Fatalf("click 选错了改派节点 failed: %v", err)
	}
	if canceledPlan != mistakenPlanID || ctrl.PendingDispatch == nil {
		t.Fatalf("expected mistaken plan canceled (%q vs %q) and pending card restored", canceledPlan, mistakenPlanID)
	}
	// Error Correction Path B: Click the right node directly on the canvas to reassign & learn!
	launchedPlan = nil
	if err := tt.Click("节点:log-stats"); err != nil {
		t.Fatalf("click 节点:log-stats to reassign failed: %v", err)
	}
	if launchedPlan == nil || launchedPlan.EntryIDs[0] != "log-stats" {
		t.Fatalf("expected 1-click reassignment to launch log-stats, got %+v", launchedPlan)
	}
	if len(recordedFB) != 2 || recordedFB[1].PreferredNodes[0] != "log-stats" {
		t.Fatalf("expected reassignment feedback recorded, got %+v", recordedFB)
	}
}

func TestVisualDumpShowcasePNGs(t *testing.T) {
	outDir := os.Getenv("ONEDROP_DUMP_DIR")
	if outDir == "" {
		return
	}
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.BoardOpen = true
	ctrl.StageBackdrop = true
	ctrl.SelectedID = "log-extract"

	now := time.Now()
	// Showcase active parallel+serial DAG state: log-extract (PASS) -> log-triage (RUNNING) || log-stats (PASS)
	plan, err := drop.BuildPlan(ctrl.Drops, []string{"log-extract", "log-stats"}, drop.ClassifyInput([]string{"/var/log/api-error.log"}, "", "drop"))
	if err != nil {
		t.Fatal(err)
	}
	ctrl.ActivePlan = plan
	ctrl.NodeStates["log-extract"] = &NodeLiveState{
		PlanID:  plan.ID,
		DropID:  "log-extract",
		Layer:   0,
		Status:  runner.StatusPass,
		Elapsed: 42 * time.Millisecond,
		LogPath: "/tmp/onedrop/logs/20261211-log-extract.md",
		Result: &runner.DropResult{
			Passed:      true,
			Status:      "pass",
			Headline:    "抽取完成 · 共 4,820 行，命中 14 条异常",
			Metric:      "14 异常",
			Summary:     []string{"文件: api-error.log (4,820 行)", "高频错误: Redis connection pool exhausted", "已自动喂给下游「日志根因排查」"},
			Content:     "已将 14 条关键错误栈写入 extracted-errors.log",
			OutputFiles: []string{"/tmp/extracted-errors.log"},
		},
	}
	ctrl.NodeStates["log-stats"] = &NodeLiveState{
		PlanID:  plan.ID,
		DropID:  "log-stats",
		Layer:   0,
		Status:  runner.StatusPass,
		Elapsed: 18 * time.Millisecond,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "日志分级统计完成",
			Metric:   "E:14 W:38",
		},
	}
	ctrl.NodeStates["log-triage"] = &NodeLiveState{
		PlanID:    plan.ID,
		DropID:    "log-triage",
		Layer:     1,
		Status:    runner.StatusRunning,
		StartedAt: now.Add(-2400 * time.Millisecond),
		Elapsed:   2400 * time.Millisecond,
	}

	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	ctrl.OpenBoard()
	boardTT.SetScale(2)
	boardTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_board_2x.png")); err == nil {
		_ = png.Encode(f, boardTT.Image())
		_ = f.Close()
	}

	// Render 2: Verified PASS 2/2 Child Focus View with V1/V2 evidence cards & parameter chips
	taskCtrl := NewController(Callbacks{})
	taskCtrl.Drops = seedTestDrops(t)
	taskCtrl.OpenNodeFocus("workspace-review")
	taskCtrl.StageBackdrop = true
	taskCtrl.SetParamValue("workspace-review", "repo", "api-gateway")
	exitZero := 0
	taskCtrl.NodeStates["workspace-review"] = &NodeLiveState{
		PlanID:     "demo-task",
		DropID:     "workspace-review",
		Status:     runner.StatusPass,
		Elapsed:    11200 * time.Millisecond,
		FinishedAt: now.Add(-12 * time.Minute),
		LogPath:    "/tmp/onedrop/logs/20261211-workspace-review.md",
		Result: &runner.DropResult{
			Passed:         true,
			Status:         "pass",
			Headline:       "发现 1 处空指针隐患 · 工作区零改动",
			Metric:         "PASS 2/2",
			ScriptExitCode: &exitZero,
			Checks: []runner.CheckResult{
				{ID: "V1", Label: "审查未提交改动与风险", Passed: true, Evidence: "定位 src/chat/stream.ts:84 未判空"},
				{ID: "V2", Label: "全程只读零改动", Passed: true, Evidence: "verify_ro.sh exit 0"},
			},
			Summary: []string{"stream.ts:84 reconnect token 缺少空值保护"},
		},
	}
	taskTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, taskCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	taskTT.SetScale(2)
	taskTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_tasks_verified_2x.png")); err == nil {
		_ = png.Encode(f, taskTT.Image())
		_ = f.Close()
	}

	// Render 2b: Focus View live parallel+serial DAG running + Plasma theme Overview + Black-Hole renders
	focusLiveCtrl := NewController(Callbacks{})
	focusLiveCtrl.Drops = seedTestDrops(t)
	focusLiveCtrl.Drops = focusLiveCtrl.Drops[:8]
	focusLiveCtrl.ActivePlan = plan
	focusLiveCtrl.NodeStates["log-extract"] = ctrl.NodeStates["log-extract"]
	focusLiveCtrl.NodeStates["log-stats"] = ctrl.NodeStates["log-stats"]
	focusLiveCtrl.NodeStates["log-triage"] = ctrl.NodeStates["log-triage"]
	focusLiveCtrl.OpenNodeFocus("log-triage")
	focusLiveTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, focusLiveCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	focusLiveTT.SetScale(2)
	focusLiveTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_focus_live_2x.png")); err == nil {
		_ = png.Encode(f, focusLiveTT.Image())
		_ = f.Close()
	}

	plasmaCtrl := NewController(Callbacks{})
	plasmaCtrl.Drops = seedTestDrops(t)[:8]
	plasmaCtrl.BoardOpen = true
	plasmaCtrl.Theme = ThemeModePlasma
	plasmaCtrl.ActivePlan = plan
	plasmaCtrl.NodeStates["log-extract"] = ctrl.NodeStates["log-extract"]
	plasmaCtrl.NodeStates["log-stats"] = ctrl.NodeStates["log-stats"]
	plasmaCtrl.NodeStates["log-triage"] = ctrl.NodeStates["log-triage"]
	plasmaTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, plasmaCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	plasmaTT.SetScale(2)
	plasmaTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_overview_plasma_2x.png")); err == nil {
		_ = png.Encode(f, plasmaTT.Image())
		_ = f.Close()
	}

	bhMidCtrl := NewController(Callbacks{})
	bhMidCtrl.Drops = seedTestDrops(t)[:8]
	bhMidCtrl.BoardOpen = true
	bhMidCtrl.ToggleBlackHole(now)
	bhMidCtrl.StepBlackHole(now.Add(1250 * time.Millisecond))
	bhMidTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, bhMidCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(1250 * time.Millisecond)})
	bhMidTT.SetScale(2)
	bhMidTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_blackhole_mid_2x.png")); err == nil {
		_ = png.Encode(f, bhMidTT.Image())
		_ = f.Close()
	}

	bhSettleCtrl := NewController(Callbacks{})
	bhSettleCtrl.Drops = seedTestDrops(t)[:8]
	bhSettleCtrl.BoardOpen = true
	bhSettleCtrl.ToggleBlackHole(now)
	for step := 1; step <= 80; step++ {
		bhSettleCtrl.StepBlackHole(now.Add(time.Duration(step*32) * time.Millisecond))
	}
	bhSettleTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, bhSettleCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(2560 * time.Millisecond)})
	bhSettleTT.SetScale(2)
	bhSettleTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_blackhole_settled_2x.png")); err == nil {
		_ = png.Encode(f, bhSettleTT.Image())
		_ = f.Close()
	}

	note := &StickyNote{
		ID:          "demo-sticky",
		DropID:      "log-triage",
		Title:       "日志根因排查",
		Metric:      "14 异常",
		Headline:    "Redis 连接池上限 64 打满导致网关超时",
		Lines:       []StickyLine{{Text: "将 pool_size 从 64 提升至 256", Checked: true}, {Text: "排查 14:22 突发慢命令 KEYS *", Checked: false}, {Text: "开启客户端连接超时告警阈值 80%", Checked: false}},
		OutputFiles: []string{"/tmp/extracted-errors.log"},
		LogPath:     "/tmp/onedrop/logs/20261211-log-triage.md",
		EngineBadge: "claude·sonnet",
		CreatedAt:   now,
	}
	stickyTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, StickyWidth, StickyHeight, ui.TesterOptions{Dark: true, Now: now})
	stickyTT.SetScale(2)
	stickyTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_sticky_2x.png")); err == nil {
		_ = png.Encode(f, stickyTT.Image())
		_ = f.Close()
	}

	// Render 4: Skill-style Python multi-agent Workflow actively executing with live SubAgent cards
	wfCtrl := NewController(Callbacks{})
	wfCtrl.Drops = seedTestDrops(t)
	wfCtrl.BoardOpen = true
	wfCtrl.StageBackdrop = true
	wfCtrl.OpenNodeFocus("multi-log-workflow")
	wfPlan, err := drop.BuildPlan(wfCtrl.Drops, []string{"multi-log-workflow"}, drop.ClassifyInput([]string{"/tmp/healthy-worker.log", "/tmp/redis-node.log", "/tmp/order-api.log"}, "", "drop"))
	if err != nil {
		t.Fatal(err)
	}
	wfCtrl.ActivePlan = wfPlan
	wfCtrl.NodeStates["multi-log-workflow"] = &NodeLiveState{
		PlanID:    wfPlan.ID,
		DropID:    "multi-log-workflow",
		Layer:     0,
		Status:    runner.StatusRunning,
		StartedAt: now.Add(-4600 * time.Millisecond),
		Elapsed:   4600 * time.Millisecond,
		RawTail:   "命中 2/3 份异常日志，启动并行细查\n[phase] 汇总定因",
		SubAgents: []runner.SubAgentEvent{
			{ID: "sa-1", Role: "scanner", Engine: "grok", Model: "grok-4.5", Phase: "并行细查", Status: runner.StatusPass, Elapsed: 1820 * time.Millisecond, Summary: "redis-node.log: maxmemory 4GB 打满触发 503"},
			{ID: "sa-2", Role: "scanner", Engine: "grok", Model: "grok-4.5", Phase: "并行细查", Status: runner.StatusPass, Elapsed: 2140 * time.Millisecond, Summary: "order-api.log: Redis OOM 级联导致 PG 连接槽耗尽"},
			{ID: "sa-3", Role: "synthesizer", Engine: "grok", Model: "grok-4.5", Phase: "汇总定因", Status: runner.StatusRunning, Elapsed: 680 * time.Millisecond, Summary: "正在汇总跨日志共同根因与行动建议..."},
		},
	}
	wfTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, wfCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	wfTT.SetScale(2)
	wfTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_workflow_running_2x.png")); err == nil {
		_ = png.Encode(f, wfTT.Image())
		_ = f.Close()
	}

	// Render 5 & 6: Wide desktop result sticky panel (Summary tab & Detail session tab)
	wideNote := &StickyNote{
		ID:          "demo-wide",
		DropID:      "daily-brief",
		Title:       "每日工作早报",
		Metric:      "3 项重点",
		Headline:    "承接昨日会话：Redis 内存已回落至 62%，今日重点推进接口联调",
		Lines:       []StickyLine{{Text: "跟进 order-api 连接池配置上线（已对齐）", Checked: true}, {Text: "14:00 完成 流式会话异常重放验证", Checked: false}, {Text: "复核昨日遗留的 2 条慢查询索引", Checked: false}},
		Content:     "整体摘要：\n与昨天早报对比，线上 503 告警已清零；目前仅剩 1 处测试环境回归待确认，预计下午 3 点前可收口。",
		LogPath:     "/tmp/onedrop/logs/20261211-daily-brief.md",
		EngineBadge: "grok·grok-4.5",
		Size:        "wide",
		Position:    "top-right",
		ActiveTab:   "summary",
		Passed:      true,
		SessionMode: "continue",
		SessionTurn: 3,
		Steps: []string{
			"[0.0s] 续聊第 3 轮 · grok · grok-4.5",
			"[1.4s] 调用工具 read_file (昨日早报上下文)",
			"[3.2s] 完成增量对比与汇总",
		},
		Transcript: "已延续上次会话（第 3 轮）：\n- 对比昨日 09:00 记录：redis-shard-02 内存从 94% 降至 62%，503 已消失。\n- 今日新增关注点：order-api 慢查询 p99 约 180ms，建议午后加联合索引。",
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	ww, wh := StickyDimensions("wide")
	wideTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, wideNote)
	}, ww, wh, ui.TesterOptions{Dark: true, Now: now})
	wideTT.SetScale(2)
	wideTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_sticky_wide_2x.png")); err == nil {
		_ = png.Encode(f, wideTT.Image())
		_ = f.Close()
	}

	wideNote.ActiveTab = "detail"
	detailTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, wideNote)
	}, ww, wh, ui.TesterOptions{Dark: true, Now: now})
	detailTT.SetScale(2)
	detailTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_sticky_detail_2x.png")); err == nil {
		_ = png.Encode(f, detailTT.Image())
		_ = f.Close()
	}

	// Render 7: Logic Board composited directly over a PURE WHITE light-mode background + LIVE HOVER TOOLTIP proof!
	whiteBoardCtrl := NewController(Callbacks{})
	whiteBoardCtrl.Drops = seedTestDrops(t)
	whiteBoardCtrl.BoardOpen = true
	whiteBoardCtrl.StageBackdrop = false
	whiteBoardCtrl.SelectedID = "log-extract"
	whiteBoardCtrl.OpenBoard()
	whiteTT := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(BoardWidth+24, BoardHeight+24).Padding(12).Background(ui.Hex("#ffffff")).Children(func() {
			RenderLogicBoard(c, whiteBoardCtrl)
		})
	}, BoardWidth+24, BoardHeight+24, ui.TesterOptions{Dark: false, Now: now})
	whiteTT.SetScale(2)
	whiteTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_board_on_white_2x.png")); err == nil {
		_ = png.Encode(f, whiteTT.Image())
		_ = f.Close()
	}

	// Render 7b: Live hover tooltip over log-extract node (brand icon + DROP.md info)
	if chipR, ok := whiteTT.Find("节点:log-extract"); ok {
		whiteTT.Move(chipR.X+28, chipR.Y+chipR.H/2)
		whiteTT.Advance(500 * time.Millisecond)
		if f, err := os.Create(filepath.Join(outDir, "onedrop_board_hover_tooltip_2x.png")); err == nil {
			_ = png.Encode(f, whiteTT.Image())
			_ = f.Close()
		}
	}

	// Render 7c & 7d: Dedicated "+ 新建节点" (with Grok selected) and "调整节点" (with Grok selected + dirty indicator)
	newNodeCtrl := NewController(Callbacks{})
	newNodeCtrl.Drops = seedTestDrops(t)
	newNodeCtrl.OpenForge()
	newNodeCtrl.ForgeEngine = "grok"
	newNodeTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, newNodeCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	newNodeTT.SetScale(2)
	newNodeTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_new_node_2x.png")); err == nil {
		_ = png.Encode(f, newNodeTT.Image())
		_ = f.Close()
	}

	editNodeCtrl := NewController(Callbacks{})
	editNodeCtrl.Drops = seedTestDrops(t)
	editNodeCtrl.OpenEditNode("log-triage")
	editNodeCtrl.EditEngine = "grok"
	editNodeTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, editNodeCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	editNodeTT.SetScale(2)
	editNodeTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_edit_node_2x.png")); err == nil {
		_ = png.Encode(f, editNodeTT.Image())
		_ = f.Close()
	}

	// Render 7e: 0-node empty state board (verifying clean single empty hero, no dangling "后续节点", floating toast)
	emptyBoardCtrl := NewController(Callbacks{})
	emptyBoardCtrl.BoardOpen = true
	emptyBoardCtrl.ShowToast("✓ 已清空所有节点 · 可点击「+ 新建节点」从零体验", now)
	emptyBoardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, emptyBoardCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	emptyBoardTT.SetScale(2)
	emptyBoardTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_board_empty_2x.png")); err == nil {
		_ = png.Encode(f, emptyBoardTT.Image())
		_ = f.Close()
	}

	// Render 8, 8a (hovered clipboard), 8b & 9: Concept D Adaptive Status Bar on light backdrop
	idleEdgeCtrl := NewController(Callbacks{})
	idleEdgeCtrl.Drops = seedTestDrops(t)
	iw, ih := EdgeDockDimensionsFor(idleEdgeCtrl.DockTrafficCounts())
	idleEdgeTT := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(float32(iw+24), float32(ih+24)).Padding(12).Background(ui.Hex("#f1f5f9")).Children(func() {
			RenderEdgeStrip(c, idleEdgeCtrl)
		})
	}, iw+24, ih+24, ui.TesterOptions{Dark: false, Now: now})
	idleEdgeTT.SetScale(2)
	idleEdgeTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_dock_d_idle_2x.png")); err == nil {
		_ = png.Encode(f, idleEdgeTT.Image())
		_ = f.Close()
	}
	if clipR, ok := idleEdgeTT.Find("收起态一键剪贴板"); ok {
		idleEdgeTT.Move(clipR.X+clipR.W/2, clipR.Y+clipR.H/2)
		idleEdgeTT.Advance(500 * time.Millisecond)
		if f, err := os.Create(filepath.Join(outDir, "onedrop_dock_d_hovered_2x.png")); err == nil {
			_ = png.Encode(f, idleEdgeTT.Image())
			_ = f.Close()
		}
	}

	runEdgeCtrl := NewController(Callbacks{})
	runEdgeCtrl.Drops = seedTestDrops(t)
	runEdgeCtrl.NodeStates["multi-log-workflow"] = &NodeLiveState{DropID: "multi-log-workflow", Status: runner.StatusRunning, StartedAt: now.Add(-4 * time.Second)}
	runEdgeCtrl.NodeStates["workspace-review"] = &NodeLiveState{DropID: "workspace-review", Status: runner.StatusRunning, StartedAt: now.Add(-2 * time.Second)}
	rw, rh := EdgeDockDimensionsFor(runEdgeCtrl.DockTrafficCounts())
	runEdgeTT := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(float32(rw+24), float32(rh+24)).Padding(12).Background(ui.Hex("#f1f5f9")).Children(func() {
			RenderEdgeStrip(c, runEdgeCtrl)
		})
	}, rw+24, rh+24, ui.TesterOptions{Dark: false, Now: now})
	runEdgeTT.SetScale(2)
	runEdgeTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_dock_d_running_2x.png")); err == nil {
		_ = png.Encode(f, runEdgeTT.Image())
		_ = f.Close()
	}

	mixEdgeCtrl := NewController(Callbacks{})
	mixEdgeCtrl.Drops = seedTestDrops(t)
	mixEdgeCtrl.NodeStates["multi-log-workflow"] = &NodeLiveState{DropID: "multi-log-workflow", Status: runner.StatusRunning, StartedAt: now.Add(-4 * time.Second)}
	mixEdgeCtrl.NodeStates["workspace-review"] = &NodeLiveState{DropID: "workspace-review", Status: runner.StatusRunning, StartedAt: now.Add(-2 * time.Second)}
	mixEdgeCtrl.NodeStates["log-extract"] = &NodeLiveState{DropID: "log-extract", Status: runner.StatusPass, StartedAt: now.Add(-6 * time.Second)}
	mixEdgeCtrl.NodeStates["log-triage"] = &NodeLiveState{DropID: "log-triage", Status: runner.StatusFail, StartedAt: now.Add(-3 * time.Second)}
	mw, mh := EdgeDockDimensionsFor(mixEdgeCtrl.DockTrafficCounts())
	mixEdgeTT := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(float32(mw+24), float32(mh+24)).Padding(12).Background(ui.Hex("#f1f5f9")).Children(func() {
			RenderEdgeStrip(c, mixEdgeCtrl)
		})
	}, mw+24, mh+24, ui.TesterOptions{Dark: false, Now: now})
	mixEdgeTT.SetScale(2)
	mixEdgeTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_dock_d_traffic_2x.png")); err == nil {
		_ = png.Encode(f, mixEdgeTT.Image())
		_ = f.Close()
	}

	// Render 9b: Concept D Deciding state (cyan AI indicator while Decision Agent routes clipboard)
	decEdgeCtrl := NewController(Callbacks{})
	decEdgeCtrl.Drops = seedTestDrops(t)
	decEdgeCtrl.Deciding = true
	dw, dh := EdgeDockDimensionsForState(0, 0, 0, true)
	decEdgeTT := ui.NewTesterWith(func(c *ui.Context) {
		ui.Box(c).Size(float32(dw+24), float32(dh+24)).Padding(12).Background(ui.Hex("#f1f5f9")).Children(func() {
			RenderEdgeStrip(c, decEdgeCtrl)
		})
	}, dw+24, dh+24, ui.TesterOptions{Dark: false, Now: now})
	decEdgeTT.SetScale(2)
	decEdgeTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_dock_d_deciding_2x.png")); err == nil {
		_ = png.Encode(f, decEdgeTT.Image())
		_ = f.Close()
	}

	// Render 10: Unified "智能调度" settings view
	decCfgCtrl := NewController(Callbacks{})
	decCfgCtrl.Drops = seedTestDrops(t)
	decCfgCtrl.DecisionAgent = "claude"
	decCfgCtrl.DecisionModel = "glm-5.3-flash"
	decCfgCtrl.DispatchMode = DispatchModeConfirm
	decCfgCtrl.FeedbackCount = 3
	decCfgCtrl.OpenDecisionConfig()
	decCfgTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, decCfgCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	decCfgTT.SetScale(2)
	decCfgTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_decision_config_2x.png")); err == nil {
		_ = png.Encode(f, decCfgTT.Image())
		_ = f.Close()
	}

	// Render 11: Smart Dispatch Confirmation & Error-Correction Card on Main Board
	confCtrl := NewController(Callbacks{})
	confCtrl.Drops = seedTestDrops(t)
	confCtrl.BoardOpen = true
	confCtrl.DispatchMode = DispatchModeConfirm
	confCtrl.ApplyDecisionResult(drop.ClassifyInput([]string{"/var/log/order-api.log"}, "", "drop"), &runner.DecisionResult{
		Action:  "run",
		NodeIDs: []string{"log-extract"},
		Reason:  "识别到线上服务报错日志，建议先抽取异常片段并串行排查根因",
	}, nil, false, now)
	confTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, confCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	confTT.SetScale(2)
	confTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_dispatch_confirm_2x.png")); err == nil {
		_ = png.Encode(f, confTT.Image())
		_ = f.Close()
	}

	// Render 12: Unified Settings Tab 1 (默认运行与外观) & Tab 2 (目录与扩展)
	setCtrl := NewController(Callbacks{})
	setCtrl.Drops = seedTestDrops(t)
	setCtrl.DefaultAgent = "grok"
	setCtrl.Model = "grok-4.5"
	setCtrl.DefaultCWD = "~/Documents/workspace"
	setCtrl.OpenBoard()
	setCtrl.OpenUnifiedSettings(1)
	setTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, setCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	setTT.SetScale(2)
	setTT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_right_settings_2x.png")); err == nil {
		_ = png.Encode(f, setTT.Image())
		_ = f.Close()
	}

	setCtrl.OpenUnifiedSettings(2)
	set2TT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, setCtrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	set2TT.SetScale(2)
	set2TT.Frame()
	if f, err := os.Create(filepath.Join(outDir, "onedrop_settings_tab2_2x.png")); err == nil {
		_ = png.Encode(f, set2TT.Image())
		_ = f.Close()
	}
}

func TestClipboardImageAndFilesSnapshotRouting(t *testing.T) {
	runtimeDir := t.TempDir()
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02, 0x03}

	// 1. Clipboard PNG image materializes to a deterministic content-addressed .png file.
	files1, text1 := readClipboardSnapshot(runtimeDir, nil, func() []byte { return pngHeader }, func() string { return "ignored" })
	if len(files1) != 1 || text1 != "" || !strings.HasSuffix(files1[0], ".png") {
		t.Fatalf("expected single materialized .png file, got files=%v text=%q", files1, text1)
	}
	if _, err := os.Stat(files1[0]); err != nil {
		t.Fatalf("expected clipboard image file on disk: %v", err)
	}
	// Calling again with identical image bytes reuses the exact same path (no runtime spam).
	files2, _ := readClipboardSnapshot(runtimeDir, nil, func() []byte { return pngHeader }, nil)
	if len(files2) != 1 || files2[0] != files1[0] {
		t.Fatalf("expected content-addressed dedup path %q, got %v", files1[0], files2)
	}

	// 2. Existing Finder-copied files take priority over image/text.
	copiedLog := filepath.Join(t.TempDir(), "copied.log")
	if err := os.WriteFile(copiedLog, []byte("err"), 0o644); err != nil {
		t.Fatal(err)
	}
	fFiles, fText := readClipboardSnapshot(runtimeDir, func() ([]string, error) { return []string{copiedLog}, nil }, func() []byte { return pngHeader }, func() string { return "txt" })
	if len(fFiles) != 1 || fFiles[0] != copiedLog || fText != "" {
		t.Fatalf("expected copied file priority, got files=%v text=%q", fFiles, fText)
	}

	// 3. Controller matches image rules and launches with the clipboard image file.
	imgDrop, err := drop.ParseBytes("img-ocr", "/tmp/img-ocr", "/tmp/img-ocr/DROP.md", []byte("---\nname: img-ocr\ntitle: 图片识别\nmatch:\n  kinds: [image]\n---\n## Process\nread image\n"))
	if err != nil {
		t.Fatal(err)
	}
	var launched *drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) { launched = plan },
	})
	ctrl.Drops = []*drop.Drop{imgDrop}
	ctrl.SetClipboardSnapshot(files1, "")
	if !ctrl.HasClipboard() || !strings.Contains(ctrl.ClipboardPreview(), "图片") {
		t.Fatalf("unexpected clipboard preview: has=%v preview=%q", ctrl.HasClipboard(), ctrl.ClipboardPreview())
	}
	matches := ctrl.ClipboardMatches()
	if len(matches) != 1 || matches[0].Drop.ID != "img-ocr" {
		t.Fatalf("expected clipboard image to match img-ocr, got %+v", matches)
	}
	ctrl.HandleCollapsedInput(ctrl.ClipboardFiles, ctrl.Clipboard, "clipboard", time.Now())
	if launched == nil || launched.Input.Kind != drop.KindImage || len(launched.Input.Files) != 1 || launched.Input.Files[0] != files1[0] {
		t.Fatalf("expected collapsed clipboard image launch, got %+v", launched)
	}
}

func TestDefaultCWDAndPerNodeCWDConfig(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	inCfg := UserConfig{
		DefaultAgent:  "grok",
		DecisionAgent: "claude",
		DefaultCWD:    "~/Documents/my-workspace",
	}
	if err := SaveUserConfig(cfgPath, inCfg); err != nil {
		t.Fatal(err)
	}
	loaded := LoadUserConfig(cfgPath)
	if loaded.DefaultCWD != "~/Documents/my-workspace" {
		t.Fatalf("expected persisted DefaultCWD, got %q", loaded.DefaultCWD)
	}
	if loaded.RunOptions().DefaultWorkDir != "~/Documents/my-workspace" {
		t.Fatalf("expected RunOptions.DefaultWorkDir propagated, got %q", loaded.RunOptions().DefaultWorkDir)
	}

	// Verify Controller default_cwd + per-node EditCWD flow + headless views render cleanly.
	var savedPatch drop.ConfigPatch
	d := &drop.Drop{ID: "triage", Name: "triage", Title: "巡检", Output: drop.OutputSticky, CWD: "~/old-dir"}
	ctrl := NewController(Callbacks{
		OnUpdateDropConfig: func(target *drop.Drop, patch drop.ConfigPatch) error {
			savedPatch = patch
			target.CWD = patch.CWD
			return nil
		},
	})
	ctrl.Drops = []*drop.Drop{d}
	ctrl.SetDefaultCWD("~/Documents/onedrop-work")
	if ctrl.UserConfig().DefaultCWD != "~/Documents/onedrop-work" {
		t.Fatalf("SetDefaultCWD not reflected in UserConfig: %+v", ctrl.UserConfig())
	}

	ctrl.OpenEditNode("triage")
	if ctrl.EditCWD != "~/old-dir" || ctrl.IsEditNodeDirty() {
		t.Fatalf("unexpected initial EditCWD=%q dirty=%v", ctrl.EditCWD, ctrl.IsEditNodeDirty())
	}
	ctrl.EditCWD = "~/Documents/new-repo"
	if !ctrl.IsEditNodeDirty() {
		t.Fatal("expected EditCWD change to mark edit form dirty")
	}
	ctrl.SaveEditNode(time.Now())
	if savedPatch.CWD != "~/Documents/new-repo" || d.CWD != "~/Documents/new-repo" {
		t.Fatalf("expected saved CWD patch, got patch=%+v drop.CWD=%q", savedPatch, d.CWD)
	}

	// Headless render + folder picker + session toggle verification across all 3 config views.
	var pickedCalls int
	ctrl.Callbacks.OnPickDirectory = func(_ string, onPicked func(string)) {
		pickedCalls++
		onPicked("~/Documents/picked-dir")
	}

	ctrl.OpenEditNode("triage")
	editTT := ui.NewTester(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight)
	editTT.Frame()
	if err := editTT.Click("选择节点启动目录"); err != nil {
		t.Fatalf("expected folder picker button in Edit Node view: %v", err)
	}
	editTT.Frame()
	if ctrl.EditCWD != "~/Documents/picked-dir" {
		t.Fatalf("expected EditCWD updated by folder picker, got %q", ctrl.EditCWD)
	}

	ctrl.OpenDecisionConfig()
	decTT := ui.NewTester(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight)
	decTT.Frame()
	if err := decTT.Click("保留外部会话"); err != nil {
		t.Fatalf("expected KeepSession toggle in Unified Settings Tab 0: %v", err)
	}
	decTT.Frame()
	if !ctrl.KeepSession {
		t.Fatal("expected KeepSession=true after clicking toggle in Unified Settings Tab 0")
	}
	if err := decTT.Click("设置页签:目录与扩展"); err != nil {
		t.Fatalf("expected Directory tab in Unified Settings view: %v", err)
	}
	if err := decTT.Click("选择默认目录"); err != nil {
		t.Fatalf("expected folder picker button in Unified Settings Directory tab: %v", err)
	}
	decTT.Frame()
	if ctrl.DefaultCWD != "~/Documents/picked-dir" {
		t.Fatalf("expected DefaultCWD updated by folder picker, got %q", ctrl.DefaultCWD)
	}

	ctrl.OpenBoard()
	ctrl.ToggleSettings()
	setTT := ui.NewTester(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight)
	setTT.Frame()
	if err := setTT.Click("设置页签:目录与扩展"); err != nil {
		t.Fatalf("expected Directory tab via ToggleSettings: %v", err)
	}
	if err := setTT.Click("选择默认目录"); err != nil {
		t.Fatalf("expected folder picker button in Unified Settings view: %v", err)
	}
	setTT.Frame()
	if pickedCalls != 3 {
		t.Fatalf("expected 3 folder picker invocations, got %d", pickedCalls)
	}
}

func TestThreeStateStickyNoteAndReadOnlyChecksSync(t *testing.T) {
	now := time.Now()
	d, err := drop.ParseBytes("log-triage", "/tmp/log-triage", "/tmp/log-triage/DROP.md",
		[]byte("---\nname: log-triage\ntitle: api-gateway 日志巡检\noutput: sticky\n---\n## Process\ncheck logs\n"))
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(Callbacks{})
	ctrl.Drops = []*drop.Drop{d}

	// 1. Model-reported fail (e.g., MCP missing) pins a fail sticky (Status="fail", Passed=false) and carries Checks.
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: "log-triage",
		Status: runner.StatusFail,
		Result: &runner.DropResult{
			Passed:   false,
			Status:   "fail",
			Metric:   "MCP缺失",
			Headline: "observability MCP 不可用，未能完成线上巡检",
			Summary:  []string{"observability 握手失败"},
			Checks: []runner.CheckResult{
				{ID: "V1", Label: "observability 连通性", Passed: false, Evidence: "Couldn't resolve host name"},
			},
		},
	}, now)
	if len(ctrl.Stickies) != 1 {
		t.Fatalf("expected failed sticky pinned, got %d", len(ctrl.Stickies))
	}
	failNote := ctrl.Stickies[0]
	if failNote.EffectiveStatus() != "fail" || len(failNote.Checks) != 1 || failNote.Checks[0].Passed {
		t.Fatalf("unexpected fail sticky state: status=%q checks=%+v", failNote.EffectiveStatus(), failNote.Checks)
	}
	failTT := ui.NewTester(func(c *ui.Context) { RenderStickyNote(c, ctrl, failNote) }, StickyWidth, StickyHeight)
	failTT.Frame()

	// 2. Warn state refreshes the sticky in place as "warn" and counts under DockTrafficCounts alerts.
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: "log-triage",
		Status: runner.StatusWarn,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "warn",
			Metric:   "3 异常",
			Headline: "生产 us-prod 发现 3 条 503",
			Summary:  []string{"503 集中在 23:30"},
		},
	}, now.Add(time.Minute))
	if ctrl.Stickies[0].EffectiveStatus() != "warn" {
		t.Fatalf("expected warn sticky status, got %q", ctrl.Stickies[0].EffectiveStatus())
	}
	_, passedCnt, alertCnt := ctrl.DockTrafficCounts()
	if passedCnt != 0 || alertCnt != 1 {
		t.Fatalf("expected warn counted under alerts (not green passed), got passed=%d alert=%d", passedCnt, alertCnt)
	}
	warnTT := ui.NewTester(func(c *ui.Context) { RenderStickyNote(c, ctrl, ctrl.Stickies[0]) }, StickyWidth, StickyHeight)
	warnTT.Frame()

	// 3. Single-running collapsed dock bar must have sufficient width for `● 1 · 1m23s` without truncation.
	dockCtrl := NewController(Callbacks{})
	dockCtrl.NodeStates["log-triage"] = &NodeLiveState{
		DropID:    "log-triage",
		Status:    runner.StatusRunning,
		StartedAt: now.Add(-83 * time.Second),
		Elapsed:   83 * time.Second,
	}
	dw, dh := EdgeDockDimensionsFor(dockCtrl.DockTrafficCounts())
	if dw < 240 || dh != EdgeRunningHeight {
		t.Fatalf("expected wide single-running dock (>=240x%d), got %dx%d", EdgeRunningHeight, dw, dh)
	}
	dockTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, dockCtrl)
	}, dw, dh, ui.TesterOptions{Dark: true, Now: now})
	dockTT.SetScale(2)
	dockTT.Frame()
	if outDir := os.Getenv("ONEDROP_DUMP_DIR"); outDir != "" {
		if f, err := os.Create(filepath.Join(outDir, "onedrop_dock_single_run_2x.png")); err == nil {
			_ = png.Encode(f, dockTT.Image())
			_ = f.Close()
		}
	}
}

func TestCustomTerminalAppConfigAndLaunchPlan(t *testing.T) {
	// 1. Config persistence round-trip.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := SaveUserConfig(cfgPath, UserConfig{DefaultAgent: "grok", TerminalApp: "/Applications/Ghostty.app"}); err != nil {
		t.Fatal(err)
	}
	loaded := LoadUserConfig(cfgPath)
	if loaded.TerminalApp != "/Applications/Ghostty.app" {
		t.Fatalf("expected persisted TerminalApp, got %q", loaded.TerminalApp)
	}

	// 2. Launch plan routing for default Terminal, iTerm, Ghostty, WezTerm, Warp/custom .app.
	p := buildTerminalLaunchPlan("", "echo hi", "/tmp/h.command")
	if p.Bin != "osascript" || p.NeedsScript || len(p.Args) < 2 || !strings.Contains(p.Args[1], `application "Terminal"`) {
		t.Fatalf("unexpected default Terminal plan: %+v", p)
	}
	p = buildTerminalLaunchPlan("/Applications/iTerm.app", "echo hi", "/tmp/h.command")
	if p.Bin != "osascript" || p.NeedsScript || len(p.Args) < 2 || !strings.Contains(p.Args[1], `application "iTerm"`) {
		t.Fatalf("unexpected iTerm plan: %+v", p)
	}
	p = buildTerminalLaunchPlan("/Applications/Ghostty.app", "echo hi", "/tmp/h.command")
	if p.Bin != "osascript" || !p.NeedsScript || len(p.Args) < 2 ||
		!strings.Contains(p.Args[1], `new surface configuration`) ||
		!strings.Contains(p.Args[1], `set command of cfg to "/tmp/h.command"`) ||
		p.FallbackBin != "open" || len(p.FallbackArgs) < 4 || p.FallbackArgs[3] != "--initial-command=/tmp/h.command" {
		t.Fatalf("unexpected Ghostty plan: %+v", p)
	}
	p = buildTerminalLaunchPlan("/Applications/Warp.app", "echo hi", "/tmp/h.command")
	if p.Bin != "open" || !p.NeedsScript || len(p.Args) != 3 || p.Args[2] != "/tmp/h.command" {
		t.Fatalf("unexpected Warp/.command plan: %+v", p)
	}

	// 3. Settings UI picker callback wires cleanly into Controller.TerminalApp.
	ctrl := NewController(Callbacks{
		OnPickTerminal: func(_ string, onPicked func(string)) {
			onPicked("/Applications/Ghostty.app")
		},
	})
	ctrl.OpenUnifiedSettings(2)
	tt := ui.NewTester(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight)
	tt.Frame()
	if err := tt.Click("选择接管终端"); err != nil {
		t.Fatalf("expected terminal picker button in Settings tab 2: %v", err)
	}
	tt.Frame()
	if ctrl.TerminalApp != "/Applications/Ghostty.app" {
		t.Fatalf("expected TerminalApp updated via picker, got %q", ctrl.TerminalApp)
	}
}

func TestStandardAgentSVGsValidAndRenderPreview(t *testing.T) {
	for name, svg := range map[string]*ui.SVG{
		"claude_dark":  svgClaudeDark,
		"claude_light": svgClaudeLight,
		"codex":        svgCodex,
		"grok":         svgGrok,
		"agy":          svgAgy,
		"shell":        svgShell,
		"workflow":     svgWorkflow,
	} {
		if svg == nil {
			t.Fatalf("svg %s is nil", name)
		}
		if unsup := svg.Unsupported(); len(unsup) > 0 {
			t.Fatalf("svg %s has unsupported features: %v", name, unsup)
		}
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		img := ui.Render(func(c *ui.Context) {
			ui.Column(c).Size(360, 120).Padding(16, 20).Gap(16).Background(ui.Hex("#111827")).Children(func() {
				// Row 1: dark surface
				ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
					for _, id := range []string{"claude", "grok", "agy", "codex", "shell", "workflow"} {
						eng := id
						ui.Box(c).Size(38, 32).Radius(9).Background(ui.RGBA(255, 255, 255, 0.08)).Border(0.8, ui.RGBA(255, 255, 255, 0.16)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							ui.Box(c).Size(20, 20).Draw(func(p *ui.Painter, r ui.Rect) {
								paintAgentIconOnSurface(p, r, eng, false)
							})
						})
					}
				})
				// Row 2: light/selected pearl pills
				ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
					for _, id := range []string{"claude", "grok", "agy", "codex", "shell", "workflow"} {
						eng := id
						ui.Box(c).Size(38, 32).Radius(9).Background(ui.Hex("#f8fafc")).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							ui.Box(c).Size(20, 20).Draw(func(p *ui.Painter, r ui.Rect) {
								paintAgentIconOnSurface(p, r, eng, true)
							})
						})
					}
				})
			})
		}, 360, 120, 2)
		if f, err := os.Create(filepath.Join(outDir, "agent_icons_2x.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
}

func TestV21BlackHoleRandomOrderTimeReversalAndZoomLock(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	var savedCfg UserConfig
	var ranPlan *drop.Plan
	ctrl := NewController(Callbacks{
		OnConfigChange: func(uc UserConfig) { savedCfg = uc },
		OnRunPlan:      func(p *drop.Plan) { ranPlan = p },
	})
	ctrl.Drops = seedTestDrops(t)[:8]
	ctrl.OpenBoard()

	// 1. Dual Theme (default = ThemeModePlasma / 等离子星环) + SoundEnabled persistence
	if ctrl.ActiveTheme().Name != ThemeModePlasma || (UserConfig{}).EffectiveTheme() != ThemeModePlasma || LoadUserConfig("").EffectiveTheme() != ThemeModePlasma || !ctrl.SoundEnabled {
		t.Fatalf("expected default plasma theme and SoundEnabled=true, got theme=%s sound=%v", ctrl.Theme, ctrl.SoundEnabled)
	}
	ctrl.SetTheme(ThemeModeMono)
	ctrl.ToggleSound()
	if err := SaveUserConfig(cfgPath, savedCfg); err != nil {
		t.Fatalf("SaveUserConfig: %v", err)
	}
	reloaded := LoadUserConfig(cfgPath)
	if reloaded.EffectiveTheme() != ThemeModeMono || reloaded.EffectiveSoundEnabled() {
		t.Fatalf("expected mono + muted sound persisted, got theme=%s sound=%v", reloaded.EffectiveTheme(), reloaded.EffectiveSoundEnabled())
	}
	ctrl.SetTheme(ThemeModePlasma)
	if err := SaveUserConfig(cfgPath, savedCfg); err != nil {
		t.Fatalf("SaveUserConfig plasma: %v", err)
	}
	if LoadUserConfig(cfgPath).EffectiveTheme() != ThemeModePlasma {
		t.Fatal("expected plasma theme persisted")
	}

	// 2. Random One-by-One Black-Hole Devour locks Zoom/Pan and preserves shuffled BHOrder
	now := time.Now()
	ctrl.ApplyZoomDelta(0.25, 463, 234)
	if ctrl.ZoomScale <= 1.0 {
		t.Fatalf("expected zoom in overview before collapse, got %v", ctrl.ZoomScale)
	}
	ctrl.ToggleBlackHole(now)
	if !ctrl.IsBlackHoleActive() || ctrl.ZoomScale != 1.0 {
		t.Fatalf("expected black hole engaged & zoom reset to 1.0, active=%v zoom=%v", ctrl.IsBlackHoleActive(), ctrl.ZoomScale)
	}
	ctrl.ApplyZoomDelta(0.25, 463, 234)
	ctrl.ApplyPanDelta(30, -20)
	if ctrl.ZoomScale != 1.0 || ctrl.PanX != 0 || ctrl.PanY != 0 {
		t.Fatalf("expected Zoom/Pan strictly locked during black hole, got zoom=%v pan=(%v,%v)", ctrl.ZoomScale, ctrl.PanX, ctrl.PanY)
	}

	cycle1Order := append([]string(nil), ctrl.BHOrder...)
	if len(cycle1Order) != 8 {
		t.Fatalf("expected 8 nodes in BHOrder, got %d", len(cycle1Order))
	}

	// Mid-devour check: step ~576ms (past 14% wire-disconnect lead-in) so first node moves while last node still rests at u==0!
	cur := now
	var midFrames map[string]BHNodeFrame
	for i := 0; i < 18; i++ {
		cur = cur.Add(32 * time.Millisecond)
		midFrames = ctrl.StepBlackHole(cur)
	}
	if midFrames[cycle1Order[0]].Phase == "rest" {
		t.Fatalf("expected first random node to already be moving/captured (BHT=%v)", ctrl.BHT)
	}
	if midFrames[cycle1Order[7]].Phase != "rest" {
		t.Fatalf("expected last random node to still be resting in early capture phase, got %s", midFrames[cycle1Order[7]].Phase)
	}

	// Step to settled singularity (8/8 swallowed -> 222px diameter)
	for i := 0; i < 85; i++ {
		cur = cur.Add(32 * time.Millisecond)
		ctrl.StepBlackHole(cur)
	}
	if !ctrl.IsBlackHoleCollapsed() || ctrl.BHSwallowedFloat < 7.99 {
		t.Fatalf("expected settled singularity with 8 swallowed nodes, collapsed=%v swallowed=%v", ctrl.IsBlackHoleCollapsed(), ctrl.BHSwallowedFloat)
	}

	// Dropping a PNG onto the collapsed Black Hole resets collapse and routes straight to node execution!
	ctrl.HandleDropOnBlackhole([]string{"/tmp/screen.png"}, "", "drop", cur)
	if ctrl.IsBlackHoleActive() || ctrl.BHT != 0 || ranPlan == nil || ctrl.BoardViewMode != "focus" {
		t.Fatalf("expected drop on singularity to uncollapse & focus node run, active=%v BHT=%v mode=%s plan=%v",
			ctrl.IsBlackHoleActive(), ctrl.BHT, ctrl.BoardViewMode, ranPlan)
	}

	// Return to Overview, run full devour -> exact LIFO time-reversal rewind
	ctrl.ReturnToOverview()
	ctrl.ToggleBlackHole(cur)
	orderA := append([]string(nil), ctrl.BHOrder...)
	for i := 0; i < 85; i++ {
		cur = cur.Add(32 * time.Millisecond)
		ctrl.StepBlackHole(cur)
	}
	ctrl.ToggleBlackHole(cur) // Trigger rewind!
	for i, id := range orderA {
		if ctrl.BHOrder[i] != id {
			t.Fatalf("BHOrder mutated on rewind; time reversal must preserve exact shuffled order")
		}
	}
	cur = cur.Add(600 * time.Millisecond)
	revMid := ctrl.StepBlackHole(cur)
	if revMid[orderA[7]].U >= revMid[orderA[0]].U && revMid[orderA[7]].Phase == "inside" {
		t.Fatalf("expected LIFO time-reversal: last swallowed (%s) emerges first, first (%s) emerges last", orderA[7], orderA[0])
	}
	for i := 0; i < 85; i++ {
		cur = cur.Add(32 * time.Millisecond)
		ctrl.StepBlackHole(cur)
	}
	if ctrl.BHT != 0 || ctrl.IsBlackHoleCollapsed() || ctrl.IsBlackHoleActive() {
		t.Fatalf("expected clean restoration to BHT=0 after rewind, got BHT=%v", ctrl.BHT)
	}
	// Verify second devour avoids repeating the same first node!
	ctrl.ToggleBlackHole(cur)
	if len(ctrl.BHOrder) > 1 && ctrl.BHOrder[0] == orderA[0] {
		t.Fatalf("expected fresh random cycle not to repeat previous first node %s", orderA[0])
	}
}

func TestV21AdaptiveDualRingLayoutLastRunAndUnifiedSettings(t *testing.T) {
	allDrops := seedTestDrops(t)
	now := time.Now()
	completedAt := time.Date(2026, 12, 11, 22, 41, 0, 0, time.Local)

	for _, count := range []int{1, 8, 12} {
		ctrl := NewController(Callbacks{})
		ctrl.Drops = allDrops[:count]
		ctrl.OpenBoard()
		layouts := ctrl.OverviewNodeLayout()
		if len(layouts) != count {
			t.Fatalf("count=%d: expected %d layout rects, got %d", count, count, len(layouts))
		}
		rects := make([]ui.Rect, 0, count)
		for _, r := range layouts {
			if r.W != bhCardW || r.H != bhCardH {
				t.Fatalf("count=%d: unexpected card size %+v", count, r)
			}
			for _, prev := range rects {
				overlapX := r.X+4 < prev.X+prev.W && prev.X+4 < r.X+r.W
				overlapY := r.Y+4 < prev.Y+prev.H && prev.Y+4 < r.Y+r.H
				if overlapX && overlapY {
					t.Fatalf("count=%d: overlapping node cards %+v vs %+v", count, r, prev)
				}
			}
			rects = append(rects, r)
		}
	}

	// Verify LastCompletedHHMM + LastRunSnapshot auto-load in Focus View
	ctrl := NewController(Callbacks{})
	ctrl.Drops = allDrops[:8]
	ctrl.NodeStates["log-extract"] = &NodeLiveState{
		DropID:     "log-extract",
		Status:     runner.StatusPass,
		FinishedAt: completedAt,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "上次已成功提取 14 条错误",
			Metric:   "14 条",
		},
	}
	if got := ctrl.LastCompletedHHMM("log-extract"); got != "22:41" {
		t.Fatalf("expected HH:MM 22:41, got %q", got)
	}
	ctrl.OpenNodeFocus("log-extract")
	if snap := ctrl.LastRunSnapshot("log-extract"); snap == nil || snap.Result == nil || snap.Result.Headline != "上次已成功提取 14 条错误" {
		t.Fatalf("expected idle Focus View snapshot loaded cleanly, got %+v", snap)
	}

	// Verify Unified 3-Tab Settings Scheme B switches all 3 tabs cleanly without pagination
	ctrl.OpenUnifiedSettings(0)
	tt := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()
	if err := tt.Click("设置页签:外观与交互"); err != nil || ctrl.SettingsTab != 1 {
		t.Fatalf("switch to Tab 1 failed: tab=%d err=%v", ctrl.SettingsTab, err)
	}
	if err := tt.Click("设置页签:目录与扩展"); err != nil || ctrl.SettingsTab != 2 {
		t.Fatalf("switch to Tab 2 failed: tab=%d err=%v", ctrl.SettingsTab, err)
	}
}

func TestAnimSecondsSubMillisecondPrecisionAndFocusMotion(t *testing.T) {
	// 2026 epoch timestamp (~1.797e9s): direct float32(UnixNano())/1e9 quantizes to 128s steps!
	t0 := time.Unix(1797010100, 974000000)
	s0 := animSeconds(t0)
	for _, step := range []time.Duration{16 * time.Millisecond, 32 * time.Millisecond, 450 * time.Millisecond} {
		s1 := animSeconds(t0.Add(step))
		gotDelta := float64(s1 - s0)
		wantDelta := step.Seconds()
		diff := gotDelta - wantDelta
		if diff < 0 {
			diff = -diff
		}
		if diff > 0.001 {
			t.Fatalf("animSeconds(%v) drift too large: s0=%v s1=%v gotDelta=%v wantDelta=%v", step, s0, s1, gotDelta, wantDelta)
		}
	}

	// Render live Focus View at t0 and t0 + 450ms (same StartedAt -> elapsed changes minimally,
	// while tSec advances 0.45s: optical wire pulses, 3D orb, 10-segment bar, and glow rim all animate).
	drops := seedTestDrops(t)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = drops[:1]
	d := ctrl.Drops[0]
	ctrl.OpenNodeFocus(d.ID)
	ctrl.NodeStates[d.ID] = &NodeLiveState{
		DropID:    d.ID,
		Status:    runner.StatusRunning,
		StartedAt: t0.Add(-18600 * time.Millisecond),
		Elapsed:   18600 * time.Millisecond,
		Steps: []runner.StepEvent{
			{At: 0, Text: "启动 grok · grok-4.5"},
			{At: 8500 * time.Millisecond, Text: "调用工具 search_tool"},
			{At: 16500 * time.Millisecond, Text: "调用工具 use_tool"},
		},
	}

	renderFrame := func(at time.Time) *ui.Tester {
		ctrl.NodeStates[d.ID].StartedAt = at.Add(-18600 * time.Millisecond)
		ctrl.NodeStates[d.ID].Elapsed = 18600 * time.Millisecond
		tt := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{
			Dark: true,
			Now:  at,
		})
		tt.Frame()
		return tt
	}

	tt0 := renderFrame(t0)
	tt1 := renderFrame(t0.Add(450 * time.Millisecond))
	img0 := tt0.Image()
	img1 := tt1.Image()
	if len(img0.Pix) != len(img1.Pix) {
		t.Fatalf("frame sizes differ: %d vs %d", len(img0.Pix), len(img1.Pix))
	}
	diffPixels := 0
	for i := 0; i < len(img0.Pix); i += 4 {
		dr := int(img0.Pix[i]) - int(img1.Pix[i])
		dg := int(img0.Pix[i+1]) - int(img1.Pix[i+1])
		db := int(img0.Pix[i+2]) - int(img1.Pix[i+2])
		if dr < 0 {
			dr = -dr
		}
		if dg < 0 {
			dg = -dg
		}
		if db < 0 {
			db = -db
		}
		if dr+dg+db >= 12 {
			diffPixels++
		}
	}
	if diffPixels < 1500 {
		t.Fatalf("expected visible Focus View animation between t0 and t0+450ms, got only %d changed pixels", diffPixels)
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		for name, img := range map[string]*ui.Tester{"focus_live_t0_2x.png": tt0, "focus_live_t1_2x.png": tt1} {
			f, err := os.Create(filepath.Join(outDir, name))
			if err == nil {
				_ = png.Encode(f, img.Image())
				_ = f.Close()
			}
		}
	}
}

func TestMarkdownNormalizationAndNativeRendering(t *testing.T) {
	// 1. Verify squished LLM table header normalization outside fenced code blocks.
	raw := "**结论**：未能完成线上巡检——本会话 `observability` MCP 不可用。\n\n**对照表**（生产 vs 预发）| 项 | 生产 `us-prod` | 预发 `us-staging` |\n|---|---|---|\n| KMS (`tag=auth_kms`) | 未查 | 未查 |\n| error (`logLevel=error`) | 未查 | 未查 |\n| 503 (`errNo=503`) | 未查 | 未查 |\n\n```bash\n# keep fenced pipes untouched\necho \"foo|bar\"\n|---|---|---|\n```"
	norm := normalizeMarkdownForRender(raw)
	if !strings.Contains(norm, "**对照表**（生产 vs 预发）\n\n| 项 | 生产 `us-prod` | 预发 `us-staging` |\n|---|---|---|") {
		t.Fatalf("expected squished table header split cleanly into paragraph + table, got:\n%s", norm)
	}
	if !strings.Contains(norm, "echo \"foo|bar\"\n|---|---|---|") {
		t.Fatalf("expected fenced code block pipes to remain untouched, got:\n%s", norm)
	}

	// 2. Verify inline Markdown span parser for clickable summary bullets.
	spans := parseInlineMarkdownSpans("已补充 **对照表** 与 `log_query_search` 条件", 11.8, ui.Hex("#c8cad4"), ui.Hex("#f4f4f5"))
	if len(spans) != 5 || spans[1].Text != "对照表" || spans[1].Weight != 650 || spans[3].Text != "log_query_search" || spans[3].Font != fontCodeMono {
		t.Fatalf("unexpected inline spans: %+v", spans)
	}

	// 3. Render both StickyNote and Focus View with rich Markdown + table + code block,
	// and verify clickable bullet row (`复制要点:0`) still copies cleanly.
	now := time.Now()
	var copied string
	drops := seedTestDrops(t)
	ctrl := NewController(Callbacks{
		OnCopy: func(txt string) { copied = txt },
	})
	ctrl.Drops = drops[:1]
	d := ctrl.Drops[0]
	mdSample := "**结论**：未能完成线上巡检——本会话 `observability` MCP 不可用（handshake: `Couldn't resolve host name`），无 `log_query_search` 可调用。\n\n**对照表**（生产 vs 预发）| 项 | 生产 `us-prod` | 预发 `us-staging` |\n|---|---|---|\n| KMS (`tag=auth_kms`) | 未查 | 未查 |\n| error (`logLevel=error`) | 未查 | 未查 |\n| 503 (`errNo=503`) | 未查 | 未查 |\n| agent (`agent_run`) | 未查 | 未查 |\n\n```sql\nSELECT tag, count(*) FROM logs WHERE errNo = 503 GROUP BY tag;\n```"

	note := &StickyNote{
		ID:          "md-sticky-1",
		DropID:      d.ID,
		Title:       d.Title,
		EngineBadge: "grok · grok-4.5",
		Status:      "warn",
		Passed:      true,
		Headline:    "observability MCP 不可用，未能完成线上巡检",
		Metric:      "MCP缺失",
		Lines: []StickyLine{
			{Text: "`observability` 握手失败，点击复制 **等价过滤条件**"},
		},
		Content:     mdSample,
		Transcript:  mdSample,
		CreatedAt:   now,
		SessionMode: "ephemeral",
		Expanded:    true,
	}
	ctrl.Stickies = []*StickyNote{note}
	sw, sh := StickyDimensions(note.Size)
	stTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	stTT.Frame()
	if err := stTT.Click("复制要点:0"); err != nil {
		t.Fatalf("clickable inline-markdown summary bullet failed: %v", err)
	}
	if !strings.Contains(copied, "等价过滤条件") {
		t.Fatalf("expected bullet click to copy line text, got %q", copied)
	}

	ctrl.OpenNodeFocus(d.ID)
	ctrl.NodeStates[d.ID] = &NodeLiveState{
		DropID:     d.ID,
		Status:     runner.StatusWarn,
		FinishedAt: now,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "warn",
			Headline: "observability MCP 不可用，未能完成线上巡检",
			Metric:   "MCP缺失",
			Summary: []string{
				"`observability` 握手失败，建议排查 **DNS / VPN**",
			},
			Content: mdSample,
		},
	}
	focusTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	focusTT.Frame()

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		for name, tt := range map[string]*ui.Tester{
			"sticky_markdown_2x.png": stTT,
			"focus_markdown_2x.png":  focusTT,
		} {
			if f, err := os.Create(filepath.Join(outDir, name)); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
	}
}

func TestStickyDetailTimelineCompactionAndCleanTranscript(t *testing.T) {
	// 1. Verify 20-step timeline with 16 consecutive use_tool calls collapses to 5 rows.
	steps20 := []string{
		"[0.0s] 启动 grok · grok-4.5",
		"[10.3s] 调用工具 search_tool",
		"[10.4s] 执行 Get current time for query windows",
		"[13.5s] 执行 Compute two 30-min ms windows",
		"[18.1s] 调用工具 use_tool",
		"[20.8s] 调用工具 use_tool",
		"[22.8s] 调用工具 use_tool",
		"[24.8s] 调用工具 use_tool",
		"[27.6s] 调用工具 use_tool",
		"[29.9s] 调用工具 use_tool",
		"[31.8s] 调用工具 use_tool",
		"[34.7s] 调用工具 use_tool",
		"[37.5s] 调用工具 use_tool",
		"[40.3s] 调用工具 use_tool",
		"[42.3s] 调用工具 use_tool",
		"[44.4s] 调用工具 use_tool",
		"[46.4s] 调用工具 use_tool",
		"[48.5s] 调用工具 use_tool",
		"[51.0s] 调用工具 use_tool",
		"[53.6s] 调用工具 use_tool",
	}
	grouped := compactTimelineStrings(steps20)
	if len(grouped) != 5 {
		t.Fatalf("expected 5 compacted timeline groups, got %d: %+v", len(grouped), grouped)
	}
	last := grouped[4]
	if last.Count != 16 || last.StartAt != "18.1s" || last.EndAt != "53.6s" || last.timeBadge() != "18.1s–53.6s" {
		t.Fatalf("unexpected last compacted group: %+v", last)
	}

	// 2. Verify consecutive unwrapped calls to same tool merge while preserving distinct target hints.
	enriched := compactTimelineStrings([]string{
		"[18.1s] 调用 log_query_search · us-prod · auth_kms",
		"[20.8s] 调用 log_query_search · us-prod · error",
		"[22.8s] 调用 log_query_search · us-prod · 503",
	})
	if len(enriched) != 1 || enriched[0].Count != 3 || enriched[0].Label != "调用 log_query_search" {
		t.Fatalf("unexpected enriched merge: %+v", enriched)
	}
	if !strings.Contains(enriched[0].detailHint(), "+1") {
		t.Fatalf("expected truncated detailHint with +1, got %q", enriched[0].detailHint())
	}

	// 3. Verify raw stream-json detector catches NDJSON garbage without false positives on Markdown.
	if !isRawStreamJSON(`{"type":"result","subtype":"success","structured_output":{"status":"pass"}}`) {
		t.Fatalf("expected isRawStreamJSON true on stream-json result event")
	}
	if !isRawStreamJSON(`...\n"type":"assistant","message":{"content":[]}`) {
		t.Fatalf("expected isRawStreamJSON true on truncated tail containing type:assistant")
	}
	if isRawStreamJSON("## 结论\n正常，无异常。") {
		t.Fatalf("expected isRawStreamJSON false on Markdown text")
	}

	// 4. Render StickyNote Detail view with 16 repeated steps + legacy raw stream-json in Transcript
	//    + Markdown in Content, verify toggle expands/collapses cleanly, and export 2x PNG.
	now := time.Now()
	drops := seedTestDrops(t)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = drops[:1]
	d := ctrl.Drops[0]
	note := &StickyNote{
		ID:          "detail-compact-1",
		DropID:      d.ID,
		Title:       d.Title,
		EngineBadge: "grok · grok-4.5",
		Status:      "pass",
		Passed:      true,
		Metric:      "prod OK · pre OK",
		Headline:    "api-gateway 最近1小时日志巡检正常",
		Steps:       steps20,
		Transcript:  `{"type":"result","subtype":"success","structured_output":{"status":"pass"}}`,
		Content:     "## 结论\n生产与预发最近 1 小时日志巡检正常。\n\n| 项 | 生产 (`us-prod`) | 预发 (`us-staging`) |\n|---|---|---|\n| KMS | 0 条 | 0 条 |\n| error | 0 | 0 |",
		ActiveTab:   "detail",
		Size:        "wide",
		Expanded:    true,
		CreatedAt:   now,
		SessionMode: "ephemeral",
	}
	ctrl.Stickies = []*StickyNote{note}
	sw, sh := StickyDimensions(note.Size)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		if f, err := os.Create(filepath.Join(outDir, "sticky_detail_compact_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	if err := tt.Click("切换执行过程明细"); err != nil {
		t.Fatalf("expected timeline expand toggle click to succeed: %v", err)
	}
	if !ctrl.ExpandedStepNotes[note.ID] {
		t.Fatalf("expected ExpandedStepNotes[%s] true after toggle click", note.ID)
	}
	if err := tt.Click("切换执行过程明细"); err != nil {
		t.Fatalf("expected timeline collapse toggle click to succeed: %v", err)
	}
	if ctrl.ExpandedStepNotes[note.ID] {
		t.Fatalf("expected ExpandedStepNotes[%s] false after second toggle click", note.ID)
	}
}

func TestTerminalPickerDialogOptionsAllowsAppBundles(t *testing.T) {
	opts := terminalPickerDialogOptions(nil, "")
	if len(opts.Filters) != 0 {
		t.Fatalf("expected nil/empty Filters so macOS does not resolve .app to a greyed-out dynamic UTType, got %+v", opts.Filters)
	}
	if opts.Directory {
		t.Fatalf("expected Directory=false so both .app bundles and raw binaries can be picked")
	}
	if opts.TreatPackagesAsDirectories {
		t.Fatalf("expected TreatPackagesAsDirectories=false so .app bundles act as selectable items")
	}
	if opts.DefaultPath != "/Applications" {
		t.Fatalf("expected DefaultPath=/Applications, got %q", opts.DefaultPath)
	}
}

func TestBoardWindowIsNormalNonFloatingWindow(t *testing.T) {
	opts := boardWindowOptions(100, 200, nil)
	if opts.AlwaysOnTop {
		t.Fatalf("expected boardWin AlwaysOnTop=false so other windows can come in front of expanded board")
	}
	if opts.Panel {
		t.Fatalf("expected boardWin Panel=false so expanded board is a standard activating window")
	}
	if !opts.Frameless || !opts.Transparent || !opts.Hidden {
		t.Fatalf("expected frameless transparent hidden-on-boot options, got %+v", opts)
	}
	if got := activationPolicyForBoard(true); got != mygo.ActivationPolicyRegular {
		t.Fatalf("expected ActivationPolicyRegular when board is expanded (Stage Manager / Cmd+Tab), got %q", got)
	}
	if got := activationPolicyForBoard(false); got != mygo.ActivationPolicyAccessory {
		t.Fatalf("expected ActivationPolicyAccessory when collapsed to floating edge strip, got %q", got)
	}
}

func TestV22HeaderHistoryPopover5sDwellAndInNodeStepper(t *testing.T) {
	now := time.Now()
	logsDir := t.TempDir()
	drops := seedTestDrops(t)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = drops

	target := ctrl.DropByID("log-extract")
	if target == nil {
		t.Fatal("missing log-extract drop")
	}

	lp1, err := runner.WriteRunLog(logsDir, runner.RunRequest{
		PlanID: "p-old", RunID: "r-old", Drop: target,
		Input: drop.DropInput{Kind: drop.KindFile, Summary: "old-app.log"}, InputFile: "/tmp/old-app.log",
	}, "grok", "grok-4.5", false, runner.DropResult{
		Passed: false, Status: "fail", Metric: "2 ERR", Headline: "历史记录：旧日志发现 2 处崩溃",
		Summary: []string{"旧记录第一行"},
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	oldTS := now.Add(-20 * time.Minute)
	if raw, rerr := os.ReadFile(lp1); rerr == nil {
		patched := strings.Replace(string(raw), "- Time: ", "- Time: "+oldTS.Format(time.RFC3339)+"\n- IgnoredOld: ", 1)
		_ = os.WriteFile(lp1, []byte(patched), 0o600)
	}
	_ = os.Chtimes(lp1, oldTS, oldTS)

	lp2, err := runner.WriteRunLog(logsDir, runner.RunRequest{
		PlanID: "p-new", RunID: "r-new", Drop: target,
		Input: drop.DropInput{Kind: drop.KindFile, Summary: "latest-api.log"}, InputFile: "/tmp/latest-api.log",
	}, "grok", "grok-4.5", false, runner.DropResult{
		Passed: true, Status: "pass", Metric: "0 ERR", Headline: "最新记录：接口全部正常",
		Summary: []string{"最新记录第一行"},
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ctrl.SetRunHistory(runner.ListRunHistory(logsDir, 20))

	// Unseen background completion arms unread indicator.
	ctrl.BoardOpen = false
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-new", DropID: "log-extract", Status: runner.StatusPass, LogPath: lp2,
		Result: &runner.DropResult{Passed: true, Status: "pass", Metric: "0 ERR", Headline: "最新记录：接口全部正常"},
	}, now)
	if !ctrl.HasUnreadHistory() {
		t.Fatal("expected unread history indicator armed after background completion")
	}

	ctrl.OpenBoard()
	dynTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	dynTT.Frame()

	// 1. Decluttered top bar check: NO 星环全览, NO 子节点视角, NO hdr-sfx, NO hdr-theme.
	if dynTT.HasText("星环全览") || dynTT.HasText("子节点视角") || dynTT.HasText("星环连击") || dynTT.HasText("静谧黑曜") {
		t.Fatalf("expected V22 decluttered top bar without redundant labels/toggles, got texts=%v", dynTT.Texts())
	}

	// 2. Open History Popover, dwell 4.9s and close -> unread MUST remain.
	if err := dynTT.Click("执行历史"); err != nil {
		t.Fatalf("click history button failed: %v", err)
	}
	if !ctrl.HistoryPopoverOpen {
		t.Fatal("expected HistoryPopoverOpen=true")
	}
	dynTT.Advance(4900 * time.Millisecond)
	dynTT.Frame()
	if !ctrl.HasUnreadHistory() {
		t.Fatal("expected unread preserved before 5.0s dwell threshold")
	}
	ctrl.CloseHistoryPopover()
	dynTT.Frame()
	if !ctrl.HasUnreadHistory() {
		t.Fatal("closing popover before 5s must preserve unread state")
	}

	// 3. Re-open History Popover and dwell >= 5.0s -> auto-read clears unread!
	if err := dynTT.Click("执行历史"); err != nil {
		t.Fatalf("re-open history button failed: %v", err)
	}
	dynTT.Advance(5100 * time.Millisecond)
	dynTT.Frame()
	if ctrl.HasUnreadHistory() {
		t.Fatal("expected 5-second dwell auto-read to clear all unread history keys")
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		ctrl.StageBackdrop = true
		popTT := ui.NewTesterWith(func(c *ui.Context) {
			RenderLogicBoard(c, ctrl)
		}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(10 * time.Second)})
		popTT.SetScale(2)
		popTT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "v22_board_history_popover_2x.png")); err == nil {
			_ = png.Encode(f, popTT.Image())
			_ = f.Close()
		}
		ctrl.StageBackdrop = false
	}

	// 4. Filter "仅异常" and jump to old record -> Focus view with historical headline & synced left input chip.
	if err := dynTT.Click("筛选历史:仅异常"); err != nil {
		t.Fatalf("click fail filter failed: %v", err)
	}
	dynTT.Frame()
	if err := dynTT.Click("历史记录:log-extract"); err != nil {
		t.Fatalf("click historical record failed: %v", err)
	}
	dynTT.Frame()
	if ctrl.BoardViewMode != "focus" || ctrl.SelectedID != "log-extract" {
		t.Fatalf("expected jump to focus view for log-extract, got mode=%q sel=%q", ctrl.BoardViewMode, ctrl.SelectedID)
	}
	if !dynTT.HasText("正在查看历史记录") || !dynTT.HasText("历史记录：旧日志发现 2 处崩溃") || !dynTT.HasText("old-app.log") {
		t.Fatalf("expected historical banner, headline, and synced left input chip, texts=%v", dynTT.Texts())
	}
	if err := dynTT.Click("回最新记录"); err != nil {
		t.Fatalf("click 回最新 failed: %v", err)
	}
	dynTT.Frame()
	if !dynTT.HasText("最新记录：接口全部正常") || dynTT.HasText("正在查看历史记录") {
		t.Fatalf("expected return to latest run output, texts=%v", dynTT.Texts())
	}
}

func TestV22SettingsSchemeBAnimationEdgeRadarAndMediumSticky(t *testing.T) {
	now := time.Unix(1797020000, 0)
	var cancelledPlan string
	ctrl := NewController(Callbacks{
		OnCancelPlan: func(planID string) {
			cancelledPlan = planID
		},
	})
	ctrl.Drops = seedTestDrops(t)

	// 1. Settings Liquid Glass Prism 360x34 tabs + animated 520ms C2 quintic 2-slot slide + 40x22 appearance switches.
	ctrl.OpenUnifiedSettings(0)
	ctrl.SetSettingsTab(2, now)
	if !ctrl.NeedsAnimationFrame(now.Add(260 * time.Millisecond)) {
		t.Fatal("expected SettingsTab animation active at 260ms")
	}
	midPos := ctrl.EffectiveSettingsTabPos(now.Add(260 * time.Millisecond))
	if midPos <= 0.9 || midPos >= 1.1 {
		t.Fatalf("expected smooth midpoint near 1.0, got %v", midPos)
	}
	ctrl.Tick(now.Add(540 * time.Millisecond))
	if ctrl.EffectiveSettingsTabPos(now.Add(540*time.Millisecond)) != 2 {
		t.Fatal("expected SettingsTab settled cleanly at 2 after 540ms")
	}

	setTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(540 * time.Millisecond)})
	setTT.Frame()
	if err := setTT.Click("设置页签:外观与交互"); err != nil {
		t.Fatalf("click 外观与交互 tab failed: %v", err)
	}
	setTT.Frame()
	beforeSound := ctrl.SoundEnabled
	if err := setTT.Click("黑洞空间音效开关"); err != nil {
		t.Fatalf("click 40x22 sound switch failed: %v", err)
	}
	if ctrl.SoundEnabled == beforeSound {
		t.Fatal("expected SoundEnabled toggled by Scheme B Appearance switch")
	}

	// 2. Concurrent Edge Radar 1-to-1 task mapping + single-task stop.
	ctrl.BoardOpen = false
	ctrl.NodeStates["log-extract"] = &NodeLiveState{
		PlanID: "plan-alpha", DropID: "log-extract", Status: runner.StatusRunning, StartedAt: now.Add(-3 * time.Second), Elapsed: 3 * time.Second,
	}
	ctrl.NodeStates["log-stats"] = &NodeLiveState{
		PlanID: "plan-beta", DropID: "log-stats", Status: runner.StatusRunning, StartedAt: now.Add(-1 * time.Second), Elapsed: 1 * time.Second,
	}
	rw, rh := EdgeDockDimensionsForState(2, 0, 0, false)
	edgeTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, rw, rh, ui.TesterOptions{Dark: true, Now: now})
	edgeTT.Frame()
	if err := edgeTT.Click("运行中节点"); err != nil {
		t.Fatalf("click multi-concurrent badge to open radar failed: %v", err)
	}
	if !ctrl.EdgeRadarOpen {
		t.Fatal("expected clicking concurrent running badge to open 1-to-1 Edge Radar")
	}

	radW, radH := EdgeRadarDimensions(len(ctrl.EdgeTaskEntries(now)))
	radTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeRadar(c, ctrl)
	}, radW, radH, ui.TesterOptions{Dark: true, Now: now})
	radTT.Frame()
	if err := radTT.Click("停止任务:log-extract"); err != nil {
		t.Fatalf("click stop on single task in radar failed: %v", err)
	}
	if cancelledPlan != "plan-alpha" {
		t.Fatalf("expected plan-alpha cancelled cleanly, got %q", cancelledPlan)
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		// Render V22 Settings Tab 0 (Scheme B: 引擎与调度) & Tab 1 (外观与交互 40x22 switches)
		ctrl.StageBackdrop = true
		ctrl.OpenUnifiedSettings(0)
		s0TT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(400 * time.Millisecond)})
		s0TT.SetScale(2)
		s0TT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "v22_settings_tab0_2x.png")); err == nil {
			_ = png.Encode(f, s0TT.Image())
			_ = f.Close()
		}
		ctrl.SetSettingsTab(1, now.Add(400*time.Millisecond))
		ctrl.Tick(now.Add(800 * time.Millisecond))
		s1TT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(800 * time.Millisecond)})
		s1TT.SetScale(2)
		s1TT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "v22_settings_tab1_2x.png")); err == nil {
			_ = png.Encode(f, s1TT.Image())
			_ = f.Close()
		}

		// Render Edge Radar 2x PNG
		ctrl.BoardOpen = false
		r2TT := ui.NewTesterWith(func(c *ui.Context) { RenderEdgeRadar(c, ctrl) }, radW, radH, ui.TesterOptions{Dark: true, Now: now})
		r2TT.SetScale(2)
		r2TT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "v22_edge_radar_2x.png")); err == nil {
			_ = png.Encode(f, r2TT.Image())
			_ = f.Close()
		}

		// Render Medium Sticky (328x178) 2x PNG
		medNote := &StickyNote{
			ID: "v22-med", DropID: "log-extract", Title: "日志巡检",
			Metric: "2 异常", Headline: "Redis maxmemory 达到阈值，触发降级",
			Lines:       []StickyLine{{Text: "us-prod 节点 2 次 connection reset"}, {Text: "建议检查慢查询与连接池上限"}},
			EngineBadge: "grok · grok-4.5", Status: "warn", Passed: true, Expanded: false, CreatedAt: now,
		}
		mw, mh := StickyDimensionsFor(medNote.Size, medNote.Expanded)
		mTT := ui.NewTesterWith(func(c *ui.Context) { RenderStickyNote(c, ctrl, medNote) }, mw, mh, ui.TesterOptions{Dark: true, Now: now})
		mTT.SetScale(2)
		mTT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "v22_sticky_medium_2x.png")); err == nil {
			_ = png.Encode(f, mTT.Image())
			_ = f.Close()
		}
		ctrl.StageBackdrop = false
	}
}

func TestNotifyDedupOnSticky(t *testing.T) {
	drops := []*drop.Drop{
		{ID: "sticky-pass", Name: "sticky-pass", Title: "贴板正常", Output: drop.OutputSticky},
		{ID: "sticky-fail", Name: "sticky-fail", Title: "贴板失败", Output: drop.OutputSticky},
		{ID: "sticky-silent", Name: "sticky-silent", Title: "静默贴板", Output: drop.OutputSticky, Sticky: drop.StickySpec{ResultDisplay: "silent"}},
		{ID: "card-normal", Name: "card-normal", Title: "普通卡片", Output: drop.OutputCard},
	}
	var notified []string
	ctrl := NewController(Callbacks{
		OnNotify: func(d *drop.Drop, _ *NodeLiveState) {
			notified = append(notified, d.ID)
		},
	})
	ctrl.Drops = drops
	now := time.Now()
	// 1. OutputSticky PASS -> pins sticky, suppresses OS notification
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: "sticky-pass",
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "ok"},
	}, now)
	// 2. OutputSticky FAIL (pin_on_fail=true by default) -> pins sticky, suppresses OS notification
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: "sticky-fail",
		Status: runner.StatusFail,
		Result: &runner.DropResult{Passed: false, Status: "fail", Headline: "boom"},
	}, now)
	// 3. OutputSticky + result_display: silent -> does not pin sticky, fires OS notification
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: "sticky-silent",
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "bg"},
	}, now)
	// 4. OutputCard -> no sticky, fires OS notification
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: "card-normal",
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "card"},
	}, now)

	if len(ctrl.Stickies) != 2 {
		t.Fatalf("expected 2 pinned stickies, got %d", len(ctrl.Stickies))
	}
	if len(notified) != 2 || notified[0] != "sticky-silent" || notified[1] != "card-normal" {
		t.Fatalf("expected OS notify only for sticky-silent & card-normal, got %v", notified)
	}
}

func TestStickyAutoTilingNoOverlap(t *testing.T) {
	wa := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 900}
	sizes := [][2]int{
		{260, 136}, // mini
		{328, 178}, // compact
		{344, 188}, // wide
		{348, 296}, // compact expanded
		{480, 420}, // wide expanded
	}
	var occupied []mygo.Rectangle
	for i, sz := range sizes {
		x, y := computeStickyTilePosition(wa, sz[0], sz[1], "top-right", 0, 0, false, occupied)
		cand := mygo.Rectangle{X: x, Y: y, Width: sz[0], Height: sz[1]}
		if cand.X < wa.X || cand.Y < wa.Y || cand.X+cand.Width > wa.X+wa.Width || cand.Y+cand.Height > wa.Y+wa.Height {
			t.Fatalf("sticky %d out of workArea: %+v", i, cand)
		}
		for j, prev := range occupied {
			if cand.X < prev.X+prev.Width && cand.X+cand.Width > prev.X &&
				cand.Y < prev.Y+prev.Height && cand.Y+cand.Height > prev.Y {
				t.Fatalf("sticky %d (%+v) overlaps sticky %d (%+v)", i, cand, j, prev)
			}
		}
		occupied = append(occupied, cand)
	}

	// User-dragged coordinates are preserved verbatim (clamped within work area).
	ux, uy := computeStickyTilePosition(wa, 328, 178, "top-right", 180, 220, true, occupied)
	if ux != 180 || uy != 220 {
		t.Fatalf("expected UserMoved coords (180,220), got (%d,%d)", ux, uy)
	}
}

func TestRenderAll12BlocksStickyAndFocus(t *testing.T) {
	d := &drop.Drop{
		ID:          "all-12-blocks",
		Name:        "all-12-blocks",
		Title:       "全组件测试",
		Description: "12 blocks",
		Output:      drop.OutputSticky,
		Card:        "dashboard",
		Sticky:      drop.StickySpec{Size: "board", ResultDisplay: "expanded"},
	}
	blocks := []runner.CardBlock{
		{Type: "metrics", Title: "指标", Metrics: []runner.MetricItem{{Label: "QPS", Value: "1.2k", Tone: "green"}, {Label: "5xx", Value: "3", Tone: "red"}}},
		{Type: "bars", Title: "错误占比", Bars: []runner.BarItem{{Label: "timeout", Value: 0.75, Display: "75%", Tone: "amber"}}},
		{Type: "table", Title: "节点", Columns: []string{"Pod", "State"}, Rows: [][]runner.TableCell{{{Text: "pod-1"}, {Text: "ERR", Tone: "red"}}}},
		{Type: "kv", Items: []runner.KVItem{{Key: "TraceID", Value: "abc123", Copy: true}}},
		{Type: "snippet", Language: "bash", Code: "kubectl logs pod/a"},
		{Type: "links", Links: []runner.LinkItem{{Label: "日志", Value: "https://example.com/1", Kind: "url"}}},
		{Type: "callout", Tone: "amber", Title: "提示", Text: "连接池接近上限"},
		{Type: "timeline", Steps: []runner.TimelineItem{{Time: "10:01", Title: "触发告警", Tone: "red"}}},
		{Type: "checklist", Title: "清理清单", Checklist: []runner.ChecklistItem{{ID: "c1", Text: "old-a.log", Checked: false}, {ID: "c2", Text: "old-b.log", Checked: true}}},
		{Type: "diff", DiffTitle: "cfg.yaml", DiffLines: []runner.DiffLine{{Kind: "hunk", Text: "@@ -1 +1 @@"}, {Kind: "del", Text: "-timeout: 1s"}, {Kind: "add", Text: "+timeout: 5s"}}},
		{Type: "image", ImagePath: "/tmp/nonexistent-test.png", Caption: "缺失图回退路径卡片"},
		{Type: "actions", Actions: []runner.BlockAction{{ID: "cp", Title: "复制已选", Kind: "copy_checked", Tone: "primary"}}},
	}

	var copied string
	ctrl := NewController(Callbacks{
		OnCopy: func(s string) { copied = s },
	})
	ctrl.Drops = []*drop.Drop{d}
	now := time.Now()
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		DropID: d.ID,
		Status: runner.StatusWarn,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "warn",
			Headline: "12 个积木联合验证",
			Blocks:   blocks,
		},
	}, now)
	if len(ctrl.Stickies) != 1 {
		t.Fatalf("expected 1 pinned sticky, got %d", len(ctrl.Stickies))
	}
	note := ctrl.Stickies[0]

	// 1. Expanded Sticky renders cleanly without "点击展开详情" and supports interactive checklist + copy_checked.
	sw, sh := StickyDimensionsForNote(note)
	tt := ui.NewTesterWith(func(c *ui.Context) { RenderStickyNote(c, ctrl, note) }, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()
	if tt.HasText("点击展开详情") {
		t.Fatal("did not expect redundant '点击展开详情' label in sticky")
	}
	tt.Scroll(float32(sw)/2, float32(sh)/2, 0, 420)
	tt.Frame()
	if err := tt.Click("勾选:old-a.log"); err != nil {
		t.Fatalf("expected checklist item old-a.log clickable: %v", err)
	}
	tt.Frame()
	if !note.Blocks[8].Checklist[0].Checked {
		t.Fatal("expected clicking checklist item to toggle Checked=true on note")
	}
	tt.Scroll(float32(sw)/2, float32(sh)/2, 0, 260)
	tt.Frame()
	if err := tt.Click("复制已选"); err != nil {
		t.Fatalf("expected copy_checked action button clickable: %v", err)
	}
	if copied != "old-a.log\nold-b.log" {
		t.Fatalf("expected copied checked items, got %q", copied)
	}

	// 2. Medium sticky renders compact block preview without redundant footer text.
	ctrl.ToggleStickyExpanded(note.ID)
	mw, mh := StickyDimensionsForNote(note)
	medTT := ui.NewTesterWith(func(c *ui.Context) { RenderStickyNote(c, ctrl, note) }, mw, mh, ui.TesterOptions{Dark: true, Now: now})
	medTT.Frame()
	if medTT.HasText("点击展开详情") {
		t.Fatal("did not expect '点击展开详情' in medium sticky footer")
	}

	// 3. Focus Output Panel (narrow 294px column inside Board) renders all 12 blocks cleanly.
	ctrl.BoardOpen = true
	ctrl.BoardViewMode = "focus"
	ctrl.SelectedID = d.ID
	boardTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	boardTT.Frame()
}

func TestEditHeaderOmitsPathAndBlackHoleWireChoreography(t *testing.T) {
	drops := seedTestDrops(t)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = drops
	ctrl.BoardOpen = true
	now := time.Now()

	// 1. Edit Node header shows title but omits redundant "<id>/DROP.md" path label.
	ctrl.EditNodeID = drops[0].ID
	editTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	editTT.Frame()
	if !editTT.HasText(drops[0].Title) {
		t.Fatalf("expected Edit header to show drop title %q", drops[0].Title)
	}
	if editTT.HasText(drops[0].ID + "/DROP.md") {
		t.Fatalf("did not expect redundant path %q in Edit header", drops[0].ID+"/DROP.md")
	}

	// 2. Black-hole wire disconnect -> devour -> restore reconnect choreography.
	ctrl.EditNodeID = ""
	ctrl.BoardViewMode = "overview"
	a0, df0, g0 := blackHoleWireState(ctrl.BHT, ctrl.BHTarget, ctrl.BHReconnectStart, now)
	if a0 != 1 || df0 != 1 || g0 != 0 {
		t.Fatalf("expected idle wire state (1,1,0), got (%v,%v,%v)", a0, df0, g0)
	}

	// Forward lead-in [0, bhWireLead): step 4 frames (128ms, BHT~0.057) -> wires fade while cards still rest.
	ctrl.ToggleBlackHole(now)
	cur := now
	var framesLead map[string]BHNodeFrame
	for i := 0; i < 4; i++ {
		cur = cur.Add(32 * time.Millisecond)
		framesLead = ctrl.StepBlackHole(cur)
	}
	if ctrl.BHT <= 0 || ctrl.BHT >= 0.12 {
		t.Fatalf("expected BHT in (0, 0.12) during 128ms lead-in, got %v", ctrl.BHT)
	}
	for id, f := range framesLead {
		if f.Phase != "rest" || f.U != 0 {
			t.Fatalf("expected node %s still at rest during wire lead-in, got phase=%s u=%v", id, f.Phase, f.U)
		}
	}
	aLead, _, _ := blackHoleWireState(ctrl.BHT, ctrl.BHTarget, ctrl.BHReconnectStart, cur)
	if aLead >= 1 || aLead <= 0 {
		t.Fatalf("expected fading wire alpha in (0,1) during lead-in, got %v", aLead)
	}

	// Complete engulfing -> no wires during engulfing.
	for i := 0; i < 85; i++ {
		cur = cur.Add(32 * time.Millisecond)
		ctrl.StepBlackHole(cur)
	}
	if !ctrl.IsBlackHoleCollapsed() {
		t.Fatalf("expected black hole collapsed after 85 frames, got BHT=%v", ctrl.BHT)
	}
	aMid, dfMid, _ := blackHoleWireState(ctrl.BHT, ctrl.BHTarget, ctrl.BHReconnectStart, cur)
	if aMid != 0 || dfMid != 0 {
		t.Fatalf("expected wires hidden during black hole, got alpha=%v df=%v", aMid, dfMid)
	}

	// Rewind: wires stay hidden until BHT reaches 0, then BHReconnectStart fires.
	cur = cur.Add(50 * time.Millisecond)
	ctrl.ToggleBlackHole(cur)
	for i := 0; i < 15; i++ {
		cur = cur.Add(32 * time.Millisecond)
		ctrl.StepBlackHole(cur)
	}
	aRev, _, _ := blackHoleWireState(ctrl.BHT, ctrl.BHTarget, ctrl.BHReconnectStart, cur)
	if aRev != 0 {
		t.Fatalf("expected wires hidden mid-rewind, got alpha=%v", aRev)
	}

	var restoredAt time.Time
	for i := 0; i < 85; i++ {
		cur = cur.Add(32 * time.Millisecond)
		ctrl.StepBlackHole(cur)
		if !ctrl.BHReconnectStart.IsZero() && restoredAt.IsZero() {
			restoredAt = cur
		}
	}
	if ctrl.IsBlackHoleActive() || ctrl.BHT != 0 {
		t.Fatalf("expected IsBlackHoleActive false and BHT==0 after restore, active=%v BHT=%v", ctrl.IsBlackHoleActive(), ctrl.BHT)
	}
	if ctrl.BHReconnectStart.IsZero() || !ctrl.NeedsAnimationFrame(restoredAt.Add(200*time.Millisecond)) {
		t.Fatalf("expected BHReconnectStart set and NeedsAnimationFrame true after restore, start=%v", ctrl.BHReconnectStart)
	}
	aRec, dfRec, gRec := blackHoleWireState(ctrl.BHT, ctrl.BHTarget, ctrl.BHReconnectStart, restoredAt.Add(360*time.Millisecond))
	if aRec <= 0.9 || dfRec <= 0.5 || gRec <= 0 {
		t.Fatalf("expected reconnecting wire grow + subtle glow at +360ms, got alpha=%v df=%v glow=%v", aRec, dfRec, gRec)
	}

	// Settled after 540ms reconnect window.
	ctrl.Tick(restoredAt.Add(600 * time.Millisecond))
	if !ctrl.BHReconnectStart.IsZero() || ctrl.NeedsAnimationFrame(restoredAt.Add(600*time.Millisecond)) {
		t.Fatalf("expected reconnect animation settled after 540ms")
	}
}

func TestOverviewCenterHoverIllumination(t *testing.T) {
	drops := seedTestDrops(t)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = drops
	ctrl.BoardOpen = true
	ctrl.BoardViewMode = "overview"

	if m := overviewCoreHoverMag(ctrl); m != 0 {
		t.Fatalf("expected 0 hover mag when not hovering, got %v", m)
	}

	ctrl.OverviewHovering = true
	ctrl.OverviewPtrX = bhCenterX + 40
	ctrl.OverviewPtrY = bhCenterY - 20
	if m := overviewCoreHoverMag(ctrl); m < 0.55 {
		t.Fatalf("expected center hover illumination mag >= 0.55, got %v", m)
	}

	// Far away from center core -> no core spotlight lens
	ctrl.OverviewPtrX = 20
	ctrl.OverviewPtrY = 20
	if m := overviewCoreHoverMag(ctrl); m != 0 {
		t.Fatalf("expected 0 hover mag far from core, got %v", m)
	}

	// Render overview in Mono & Plasma while hovering center core
	ctrl.OverviewPtrX = bhCenterX + 12
	ctrl.OverviewPtrY = bhCenterY + 8
	for _, thName := range []string{ThemeModeMono, ThemeModePlasma} {
		ctrl.Theme = thName
		tt := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: time.Now()})
		tt.Frame()
	}

	// Suppressed during black-hole engulfing
	ctrl.BHT = 0.25
	if m := overviewCoreHoverMag(ctrl); m != 0 {
		t.Fatalf("expected 0 center hover mag during black-hole devour, got %v", m)
	}
}

func TestEdgeStripDragWindowAndHoverPearlRimCoexist(t *testing.T) {
	now := time.Now()
	ctrl := NewController(Callbacks{})
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, EdgeStripWidth, EdgeStripHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	tt.Move(60, 19)
	tt.Frame()
	if !ctrl.EdgeHovering || ctrl.EdgePtrX <= 0 {
		t.Fatalf("expected outer PointerPosition hover tracking for pearl rim, got hovering=%v ptr=(%v,%v)", ctrl.EdgeHovering, ctrl.EdgePtrX, ctrl.EdgePtrY)
	}

	// WindowDoubleClicked shares the exact interactive &^ flagDragWindow == 0 guard with startDrag().
	tt.Press(60, 19)
	tt.Release(60, 19)
	tt.Advance(50 * time.Millisecond)
	tt.Press(60, 19)
	tt.Release(60, 19)
	tt.Frame()
	if !ctrl.BoardOpen {
		t.Fatalf("expected edge strip DragWindow handle to allow dragging and double-click to open board")
	}
}

func TestFocusCardStepper9of9AutoKVExpandAndPinHistory(t *testing.T) {
	now := time.Date(2026, 12, 12, 3, 2, 0, 0, time.Local)
	logsDir := t.TempDir()
	d := &drop.Drop{
		ID:     "gateway-triage",
		Name:   "gateway-triage",
		Title:  "api-gateway 日志巡检",
		Engine: "grok",
		Model:  "grok-4.5",
		Match:  drop.MatchRule{Extensions: []string{".json"}},
	}

	var histLogs []runner.RunHistoryRecord
	for i := 0; i < 9; i++ {
		ts := now.Add(-time.Duration(i*15) * time.Minute)
		rec := runner.RunHistoryRecord{
			Key:          fmt.Sprintf("k-%d", i),
			DropID:       d.ID,
			Title:        d.Title,
			Time:         ts,
			Status:       "pass",
			Passed:       true,
			EngineModel:  "grok / grok-4.5",
			InputSummary: "req.json",
			InputFile:    "/tmp/req.json",
			Metric:       "正常",
			Headline:     fmt.Sprintf("api-gateway 巡检 #%d", 9-i),
			Summary: []string{
				"结论：正常，生产无 error/503，预发无流量无告警",
				"KMS：生产/预发均无 auth_kms 事件（无重启加载）",
				"Agent：completed=29 / failed=1(AGENT_IDLE_TIMEOUT) / interrupted=1",
			},
			Content: "### 巡检全量报告\n- 窗口：`2026-12-12 02:01–03:01 CST`\n- 生产：无 503/超时阻塞\n- 建议：维持观察，无需干预",
			LogPath: filepath.Join(logsDir, fmt.Sprintf("run-%d.md", i)),
		}
		if i == 0 {
			rec.Headline = "api-gateway 最近1小时巡检正常（生产1条 IDLE_TIMEOUT）"
		}
		if i == 1 {
			rec.Status = "warn"
			rec.Metric = "2 TIMEOUT"
			rec.Headline = "发现 2 次历史 TIMEOUT（已自动恢复）"
			rec.Blocks = []runner.CardBlock{
				{
					Type:  "metrics",
					Title: "历史结构化指标",
					Metrics: []runner.MetricItem{
						{Label: "503", Value: "0", Tone: "green"},
						{Label: "Timeout", Value: "2", Tone: "amber"},
					},
				},
			}
		}
		histLogs = append(histLogs, rec)
	}

	ctrl := NewController(Callbacks{})
	ctrl.Drops = []*drop.Drop{d}
	// Notice NodeStates is intentionally empty to prove disk-restored history + pin works cleanly.
	ctrl.SetRunHistory(histLogs)
	ctrl.OpenNodeFocus(d.ID)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.SetScale(2)
	tt.Frame()

	// 1. Chronological 9/9 default (latest = 9/9).
	if !tt.HasText("03:02 · 9/9 ▾") {
		t.Fatalf("expected latest history stepper '03:02 · 9/9 ▾', got texts=%v", tt.Texts())
	}

	// Render default 408x436 Focus View 2x PNG before interaction.
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		ctrl.StageBackdrop = true
		defTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
		defTT.SetScale(2)
		defTT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "focus_card_default_2x.png")); err == nil {
			_ = png.Encode(f, defTT.Image())
			_ = f.Close()
		}
		ctrl.StageBackdrop = false
	}

	// 2. Left chev (‹) goes earlier -> 8/9; Right chev (›) goes newer -> 9/9.
	if err := tt.Click("更早一条历史"); err != nil {
		t.Fatalf("click older chevron failed: %v", err)
	}
	if !tt.HasText("8/9 ▾") || !tt.HasText("历史结构化指标") {
		t.Fatalf("expected 8/9 with persisted 12-block metric card, got texts=%v", tt.Texts())
	}

	// Pinning historical record (8/9) must pin THAT record and preserve its Blocks!
	histNote := ctrl.PinResult(d.ID, now)
	if histNote == nil || histNote.Metric != "2 TIMEOUT" || len(histNote.Blocks) != 1 || histNote.Blocks[0].Title != "历史结构化指标" {
		t.Fatalf("expected historical PinResult with persisted Blocks, got %+v", histNote)
	}

	if err := tt.Click("更新一条历史"); err != nil {
		t.Fatalf("click newer chevron failed: %v", err)
	}
	if !tt.HasText("03:02 · 9/9 ▾") {
		t.Fatalf("expected returning to 9/9 via newer chevron, got texts=%v", tt.Texts())
	}

	// Pinning disk-restored latest (NodeStates empty) must succeed!
	latestNote := ctrl.PinResult(d.ID, now)
	if latestNote == nil || latestNote.Headline != "api-gateway 最近1小时巡检正常（生产1条 IDLE_TIMEOUT）" {
		t.Fatalf("expected disk-restored latest PinResult to succeed, got %+v", latestNote)
	}

	// 3. Summary | Detail segmented toggle switches content cleanly.
	if err := tt.Click("结果视图:详情"); err != nil {
		t.Fatalf("click detail tab failed: %v", err)
	}
	if ctrl.FocusCardTabFor(d.ID) != "detail" || !tt.HasText("巡检全量报告") {
		t.Fatalf("expected detail tab markdown shown, tab=%q texts=%v", ctrl.FocusCardTabFor(d.ID), tt.Texts())
	}
	if err := tt.Click("结果视图:汇总"); err != nil {
		t.Fatalf("click summary tab failed: %v", err)
	}
	if ctrl.FocusCardTabFor(d.ID) != "summary" {
		t.Fatalf("expected summary tab restored, got %q", ctrl.FocusCardTabFor(d.ID))
	}

	// 4. Full-width unpinned expand (⤢) shows 2-column reading split, disables board orb timer, and Esc restores 3-col first!
	if err := tt.Click("全宽展开查看"); err != nil {
		t.Fatalf("click expand toggle failed: %v", err)
	}
	if !ctrl.FocusCardExpanded || ctrl.NeedsBoardOrbFrame() {
		t.Fatalf("expected FocusCardExpanded=true and NeedsBoardOrbFrame=false, expanded=%v orb=%v", ctrl.FocusCardExpanded, ctrl.NeedsBoardOrbFrame())
	}
	if !tt.HasText("巡检全量报告") || !tt.HasText("结论") {
		t.Fatalf("expected side-by-side summary + full markdown in expanded view, texts=%v", tt.Texts())
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		ctrl.StageBackdrop = true
		expTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
		expTT.SetScale(2)
		expTT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "focus_card_expanded_2x.png")); err == nil {
			_ = png.Encode(f, expTT.Image())
			_ = f.Close()
		}
		ctrl.StageBackdrop = false
	}

	// First Esc returns from expanded mode to 3-column Focus view; second Esc returns to Overview.
	tt.Key(0, ui.KeyEscape)
	if ctrl.FocusCardExpanded || ctrl.BoardViewMode != "focus" {
		t.Fatalf("expected first Esc to collapse expanded card back to 3-col focus, expanded=%v mode=%q", ctrl.FocusCardExpanded, ctrl.BoardViewMode)
	}
	tt.Key(0, ui.KeyEscape)
	if ctrl.BoardViewMode != "overview" {
		t.Fatalf("expected second Esc to return to overview, mode=%q", ctrl.BoardViewMode)
	}
}

func TestOrbPhaseContinuousWithoutJumpAndIdleZeroCPU(t *testing.T) {
	now := time.Date(2026, 12, 12, 4, 0, 0, 0, time.Local)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)

	// Collapsed & idle: both NeedsAnimationFrame and NeedsBoardOrbFrame stay false (0% idle CPU).
	if ctrl.NeedsAnimationFrame(now) || ctrl.NeedsBoardOrbFrame() {
		t.Fatalf("expected zero idle timers when collapsed, anim=%v orb=%v", ctrl.NeedsAnimationFrame(now), ctrl.NeedsBoardOrbFrame())
	}

	ctrl.OpenBoard()
	// Idle expanded Logic Board keeps solved dot-sphere 100% still (0 background redraws during window drag).
	if ctrl.NeedsBoardOrbFrame() || ctrl.NeedsAnimationFrame(now) {
		t.Fatalf("expected zero continuous redraw timers when Logic Board is idle, anim=%v orb=%v", ctrl.NeedsAnimationFrame(now), ctrl.NeedsBoardOrbFrame())
	}
	ctrl.Deciding = true
	if !ctrl.NeedsBoardOrbFrame() || !ctrl.NeedsAnimationFrame(now) {
		t.Fatal("expected NeedsBoardOrbFrame=true while thinking/acting (Deciding=true)")
	}
	ctrl.Deciding = false

	// Step smoothly through speed switch false -> true -> false (16ms frames): phase must NEVER jump!
	ctrl.StepOrb(now)
	prevPhase := ctrl.OrbPhase
	for step := 1; step <= 60; step++ {
		if step == 20 {
			ctrl.OverviewHovering = true
		}
		if step == 40 {
			ctrl.OverviewHovering = false
		}
		tCur := now.Add(time.Duration(step*16) * time.Millisecond)
		ctrl.StepOrb(tCur)
		delta := ctrl.OrbPhase - prevPhase
		if delta <= 0 || delta > 0.03 {
			t.Fatalf("step %d: expected smooth small positive OrbPhase delta (0 < d <= 0.03), got %v (prev=%v cur=%v)", step, delta, prevPhase, ctrl.OrbPhase)
		}
		prevPhase = ctrl.OrbPhase
	}

	ctrl.CloseBoard()
	if ctrl.NeedsBoardOrbFrame() || ctrl.NeedsAnimationFrame(now.Add(time.Second)) {
		t.Fatal("expected orb and animation frames cleanly disabled after CloseBoard")
	}
}

func TestUnifiedResultCardSharedAcrossBoardAndSticky(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 30, 0, 0, time.Local)
	tmpDir := t.TempDir()
	dropDir := filepath.Join(tmpDir, "sla-guard")
	if err := os.MkdirAll(dropDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dropFile := filepath.Join(dropDir, "DROP.md")
	rawDrop := `---
id: sla-guard
title: "SLA 服务巡检"
engine: claude
model: claude-4-sonnet
card: dashboard
output: card
sticky:
  default_tier: peek
  tiers: [peek, standard, wide]
  board_default_tier: wide
  peek_blocks: [metrics, kv]
---

## Process
1. 采集集群指标并校验 SLA
`
	if err := os.WriteFile(dropFile, []byte(rawDrop), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := drop.ParseFile(dropFile)
	if err != nil {
		t.Fatalf("parse test DROP.md: %v", err)
	}

	copied := ""
	rerunCount := 0
	ctrl := NewController(Callbacks{
		OnCopy: func(txt string) { copied = txt },
		OnRunPlan: func(_ *drop.Plan) {
			rerunCount++
		},
		OnUpdateDropConfig: func(target *drop.Drop, patch drop.ConfigPatch) error {
			return drop.UpdateConfig(target, patch)
		},
	})
	ctrl.Drops = []*drop.Drop{d}

	latestRes := &runner.DropResult{
		Passed:   true,
		Status:   "pass",
		Metric:   "99.9% SLA",
		Headline: "核心集群 99.9% SLA 达标，无超时积压",
		Blocks: []runner.CardBlock{
			{
				Type:  "metrics",
				Title: "核心指标",
				Metrics: []runner.MetricItem{
					{Label: "P99", Value: "42ms", Tone: "green"},
					{Label: "503", Value: "0", Tone: "green"},
				},
			},
			{
				Type: "kv",
				Items: []runner.KVItem{
					{Key: "结论", Value: "正常：生产集群运行稳定", Tone: "green"},
					{Key: "队列", Value: "积压 0 条"},
				},
			},
			{
				Type:  "checklist",
				Title: "核查项",
				Checklist: []runner.ChecklistItem{
					{Text: "复核日志", Checked: false},
					{Text: "重启服务", Checked: true},
				},
			},
			{
				Type: "actions",
				Actions: []runner.BlockAction{
					{ID: "copy-chk", Title: "复制已选", Kind: "copy_checked", Tone: "primary"},
					{ID: "rerun-btn", Title: "再次执行", Kind: "rerun"},
				},
			},
		},
		Content: "### 全量报告\n- 节点 A/B 均健康\n- 建议：维持观察",
	}

	histLogs := []runner.RunHistoryRecord{
		{
			Key:          "run-latest",
			DropID:       d.ID,
			Title:        d.Title,
			Time:         now,
			Status:       "pass",
			Passed:       true,
			Metric:       latestRes.Metric,
			Headline:     latestRes.Headline,
			Blocks:       cloneCardBlocks(latestRes.Blocks),
			Content:      latestRes.Content,
			LogPath:      filepath.Join(tmpDir, "latest.log"),
			InputSummary: "metrics.json",
		},
		{
			Key:      "run-older",
			DropID:   d.ID,
			Title:    d.Title,
			Time:     now.Add(-time.Hour),
			Status:   "warn",
			Passed:   true,
			Metric:   "WARN",
			Headline: "历史波动已恢复",
			Blocks: []runner.CardBlock{
				{
					Type:  "checklist",
					Title: "历史核查",
					Checklist: []runner.ChecklistItem{
						{Text: "历史复核", Checked: false},
					},
				},
				{
					Type: "actions",
					Actions: []runner.BlockAction{
						{ID: "copy-hist", Title: "复制摘要", Kind: "copy", Target: "history-snapshot"},
						{ID: "hist-rerun", Title: "历史重跑", Kind: "rerun"},
					},
				},
			},
			Content:      "### 历史详情\n仅用于只读回溯。",
			InputSummary: "old.json",
		},
	}
	ctrl.SetRunHistory(histLogs)
	ctrl.NodeStates[d.ID] = &NodeLiveState{
		DropID:      d.ID,
		Status:      runner.StatusPass,
		FinishedAt:  now,
		SessionMode: drop.SessionContinue,
		SessionTurn: 3,
		Steps: []runner.StepEvent{
			{At: 1 * time.Second, Text: "加载配置"},
			{At: 2 * time.Second, Text: "拉取指标"},
			{At: 3 * time.Second, Text: "验收通过"},
		},
		RawTail: "已完成全部检查项。",
		LogPath: filepath.Join(tmpDir, "latest.log"),
		Result:  latestRes,
	}

	// 1. DROP.md board_default_tier: wide opens Board Focus directly in Wide Split mode.
	ctrl.OpenNodeFocus(d.ID)
	if !ctrl.FocusCardExpanded {
		t.Fatal("expected FocusCardExpanded=true when board_default_tier=wide")
	}

	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	boardTT.SetScale(2)
	boardTT.Frame()
	if !boardTT.HasText("结论") || !boardTT.HasText("全量报告") {
		t.Fatalf("expected Wide split board focus to render both summary KV and detail markdown, texts=%v", boardTT.Texts())
	}

	if err := boardTT.Click("切换执行过程明细"); err != nil {
		t.Fatalf("expected collapsible trace drawer on board detail: %v", err)
	}
	if !ctrl.CardTraceExpanded["focus:"+d.ID] {
		t.Fatal("expected CardTraceExpanded[focus:dropID]=true after clicking trace toggle")
	}

	savePNG := func(name string, tt *ui.Tester) {
		outDir := os.Getenv("ONEDROP_RENDER_DIR")
		if outDir == "" {
			return
		}
		_ = os.MkdirAll(outDir, 0o755)
		ctrl.StageBackdrop = true
		tt.Frame()
		if f, err := os.Create(filepath.Join(outDir, name)); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
		ctrl.StageBackdrop = false
		tt.Frame()
	}
	boardTT.Frame()
	savePNG("board_focus_wide_v22_2x.png", boardTT)

	// Collapse Wide -> Standard 3-col Focus Chamber.
	if err := boardTT.Click("收起回三栏 (Esc)"); err != nil {
		t.Fatalf("collapse wide board focus failed: %v", err)
	}
	if ctrl.FocusCardExpanded {
		t.Fatal("expected FocusCardExpanded=false after collapsing to 3-col")
	}
	boardTT.Frame()
	savePNG("board_focus_standard_v22_2x.png", boardTT)

	// Switch 汇总 | 详情 tabs in Standard Focus.
	if err := boardTT.Click("结果视图:详情"); err != nil {
		t.Fatalf("board detail tab click failed: %v", err)
	}
	if ctrl.FocusCardTabFor(d.ID) != "detail" || !boardTT.HasText("全量报告") {
		t.Fatalf("expected board detail tab active with markdown, tab=%q", ctrl.FocusCardTabFor(d.ID))
	}
	if err := boardTT.Click("结果视图:汇总"); err != nil {
		t.Fatalf("board summary tab click failed: %v", err)
	}

	// 2. Read-only historical snapshot (histIdx > 0) locks checklist & mutating actions while allowing copy.
	if err := boardTT.Click("更早一条历史"); err != nil {
		t.Fatalf("step to older history failed: %v", err)
	}
	boardTT.Frame()
	if !boardTT.HasText("只读") {
		t.Fatalf("expected 只读 badge on historical snapshot checklist, texts=%v", boardTT.Texts())
	}
	_ = boardTT.Click("勾选:历史复核")
	if histLogs[1].Blocks[0].Checklist[0].Checked {
		t.Fatal("expected read-only historical checklist NOT to mutate when clicked")
	}
	_ = boardTT.Click("历史重跑")
	if rerunCount != 0 {
		t.Fatalf("expected mutating rerun action disabled in read-only history mode, got rerunCount=%d", rerunCount)
	}
	if err := boardTT.Click("复制摘要"); err != nil {
		t.Fatalf("expected safe copy action still enabled in read-only history mode: %v", err)
	}
	if copied != "history-snapshot" {
		t.Fatalf("expected safe copy action payload 'history-snapshot', got %q", copied)
	}
	if err := boardTT.Click("更新一条历史"); err != nil {
		t.Fatalf("return to latest history failed: %v", err)
	}

	// 3. Pin sticky: honors sticky.default_tier (peek), sticky.peek_blocks (metrics, kv), and 3-tier transitions.
	note := ctrl.PinResult(d.ID, now)
	if note == nil || note.EffectiveTier() != TierPeek || len(note.AllowedTiers) != 3 {
		t.Fatalf("expected sticky to land in peek with 3 allowed tiers, got %+v", note)
	}
	pw, ph := StickyDimensionsForNote(note)
	if pw != 328 || ph != 178 {
		t.Fatalf("expected Peek dimensions 328x178, got %dx%d", pw, ph)
	}
	peekTT := ui.NewTesterWith(func(c *ui.Context) { RenderStickyNote(c, ctrl, note) }, pw, ph, ui.TesterOptions{Dark: true, Now: now})
	peekTT.SetScale(2)
	peekTT.Frame()
	if !peekTT.HasText("42ms") {
		t.Fatalf("expected sticky peek_blocks [metrics] visible in Peek tier, texts=%v", peekTT.Texts())
	}
	savePNG("sticky_peek_v22_2x.png", peekTT)

	// Step up Peek -> Standard.
	if err := peekTT.Click("展开便签"); err != nil {
		t.Fatalf("click 展开便签 (Peek -> Standard) failed: %v", err)
	}
	if note.EffectiveTier() != TierStandard || !note.Expanded {
		t.Fatalf("expected Standard tier after 展开便签, got tier=%q expanded=%v", note.EffectiveTier(), note.Expanded)
	}
	sw, sh := StickyDimensionsForNote(note)
	stdTT := ui.NewTesterWith(func(c *ui.Context) { RenderStickyNote(c, ctrl, note) }, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	stdTT.SetScale(2)
	stdTT.Frame()
	savePNG("sticky_standard_v22_2x.png", stdTT)

	// Unified 汇总 | 详情 + trace drawer in Sticky Standard.
	if err := stdTT.Click("贴板切换:详情"); err != nil {
		t.Fatalf("sticky detail tab failed: %v", err)
	}
	if err := stdTT.Click("切换执行过程明细"); err != nil {
		t.Fatalf("sticky trace drawer toggle failed: %v", err)
	}
	if !ctrl.ExpandedStepNotes[note.ID] || !ctrl.CardTraceExpanded["sticky:"+note.ID] {
		t.Fatalf("expected synced trace expansion on sticky, expanded=%v cardTrace=%v", ctrl.ExpandedStepNotes[note.ID], ctrl.CardTraceExpanded["sticky:"+note.ID])
	}
	if err := stdTT.Click("贴板切换:汇总"); err != nil {
		t.Fatalf("sticky summary tab failed: %v", err)
	}

	// Bidirectional checklist sync: toggle on Sticky -> updates Board; toggle back on Board -> updates Sticky!
	stdTT.Scroll(float32(sw)/2, float32(sh)/2, 0, 200)
	stdTT.Frame()
	if err := stdTT.Click("勾选:复核日志"); err != nil {
		t.Fatalf("sticky checklist toggle failed: %v", err)
	}
	if !note.Blocks[2].Checklist[0].Checked || !latestRes.Blocks[2].Checklist[0].Checked {
		t.Fatalf("expected sticky checklist toggle to sync both sticky (%v) and board (%v)",
			note.Blocks[2].Checklist[0].Checked, latestRes.Blocks[2].Checklist[0].Checked)
	}
	boardTT.Frame()
	boardTT.Scroll(700, 260, 0, 200)
	boardTT.Frame()
	if err := boardTT.Click("勾选:复核日志"); err != nil {
		t.Fatalf("board checklist toggle failed: %v", err)
	}
	if latestRes.Blocks[2].Checklist[0].Checked || note.Blocks[2].Checklist[0].Checked {
		t.Fatalf("expected board checklist toggle to sync back to sticky (%v) and board (%v)",
			note.Blocks[2].Checklist[0].Checked, latestRes.Blocks[2].Checklist[0].Checked)
	}

	// Step up Standard -> Wide (600x440 split view).
	if err := stdTT.Click("升档双栏"); err != nil {
		t.Fatalf("click 升档双栏 (Standard -> Wide) failed: %v", err)
	}
	if note.EffectiveTier() != TierWide {
		t.Fatalf("expected Wide tier after 升档双栏, got %q", note.EffectiveTier())
	}
	ww, wh := StickyDimensionsForNote(note)
	if ww != 600 || wh != 440 {
		t.Fatalf("expected Wide dimensions 600x440, got %dx%d", ww, wh)
	}
	wideTT := ui.NewTesterWith(func(c *ui.Context) { RenderStickyNote(c, ctrl, note) }, ww, wh, ui.TesterOptions{Dark: true, Now: now})
	wideTT.SetScale(2)
	wideTT.Frame()
	if !wideTT.HasText("全量报告") || !wideTT.HasText("核心指标") {
		t.Fatalf("expected Sticky Wide split view to show both summary and detail, texts=%v", wideTT.Texts())
	}
	savePNG("sticky_wide_v22_2x.png", wideTT)

	// Step down Wide -> Standard -> Peek via 收起便签.
	if err := wideTT.Click("收起便签"); err != nil {
		t.Fatalf("step down Wide -> Standard failed: %v", err)
	}
	if note.EffectiveTier() != TierStandard {
		t.Fatalf("expected Standard after first 收起便签, got %q", note.EffectiveTier())
	}
	stdTT.Frame()
	if err := stdTT.Click("收起便签"); err != nil {
		t.Fatalf("step down Standard -> Peek failed: %v", err)
	}
	if note.EffectiveTier() != TierPeek || note.Expanded {
		t.Fatalf("expected Peek after second 收起便签, got tier=%q expanded=%v", note.EffectiveTier(), note.Expanded)
	}

	// 4. Edit Node (#s4) 卡片形态 row edits and persists sticky.default_tier & sticky.tiers to DROP.md.
	ctrl.OpenEditNode(d.ID)
	editTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	editTT.Frame()
	if err := editTT.Click("默认着陆:双栏"); err != nil {
		t.Fatalf("click 默认着陆:双栏 failed: %v", err)
	}
	if err := editTT.Click("流转档位:两档"); err != nil {
		t.Fatalf("click 流转档位:两档 failed: %v", err)
	}
	if !ctrl.IsEditNodeDirty() {
		t.Fatal("expected IsEditNodeDirty=true after changing sticky tier config")
	}
	if err := editTT.Click("保存节点配置"); err != nil {
		t.Fatalf("click 保存节点配置 failed: %v", err)
	}
	reloaded, err := drop.ParseFile(dropFile)
	if err != nil {
		t.Fatalf("reload edited DROP.md failed: %v", err)
	}
	if reloaded.Sticky.DefaultTier != TierWide {
		t.Fatalf("expected persisted sticky.default_tier='wide', got %q", reloaded.Sticky.DefaultTier)
	}
	if len(reloaded.Sticky.Tiers) != 2 || reloaded.Sticky.Tiers[0] != TierPeek || reloaded.Sticky.Tiers[1] != TierStandard {
		t.Fatalf("expected persisted sticky.tiers=[peek standard], got %v", reloaded.Sticky.Tiers)
	}
}

func TestTrayMenuMatchesV22Spec(t *testing.T) {
	enabledTrue := true
	enabledFalse := false
	ctrl := NewController(Callbacks{})
	ctrl.Theme = ThemeModeMono
	ctrl.Drops = []*drop.Drop{
		{ID: "watch-on", Enabled: &enabledTrue, Watch: drop.WatchSpec{Every: "5m"}},
		{ID: "watch-off", Enabled: &enabledFalse, Watch: drop.WatchSpec{Every: "5m"}},
		{ID: "plain-node", Enabled: &enabledTrue},
	}
	if got := ctrl.ActiveSentinelCount(); got != 1 {
		t.Fatalf("expected ActiveSentinelCount=1, got %d", got)
	}

	app := &App{
		cfg: Config{
			DropsDir: "/tmp/drops",
			LogsDir:  "/tmp/logs",
		},
		ctrl: ctrl,
	}
	items := app.buildTrayMenu()
	if len(items) != 15 {
		t.Fatalf("expected 15 tray menu entries (12 items + 3 separators), got %d", len(items))
	}

	sepType := mygo.Separator().Type
	type wantItem struct {
		sep   bool
		label string
		accel string
		badge string
		icon  bool
	}
	wants := []wantItem{
		{label: "展开主面板", accel: "Alt+D"},
		{label: "一键执行当前剪贴板", accel: "Shift+Alt+V"},
		{label: "新建节点…", accel: "Cmd+N"},
		{label: "框选截屏", accel: "Alt+S"},
		{sep: true},
		{label: "外观主题 · 静谧黑曜"},
		{label: "设置与智能调度…", accel: "Cmd+,"},
		{label: "暂停定时任务", badge: "1 个运行"},
		{sep: true},
		{label: "打开节点目录", icon: true},
		{label: "打开注册表 registry.yaml", icon: true},
		{label: "打开本地日志目录", icon: true},
		{label: "重新加载节点", accel: "Cmd+R"},
		{sep: true},
		{label: "退出 OneDrop", accel: "Cmd+Q"},
	}

	for i, w := range wants {
		it := items[i]
		if w.sep {
			if it.Type != sepType {
				t.Fatalf("entry %d expected separator, got label=%q type=%q", i, it.Label, it.Type)
			}
			continue
		}
		if it.Label != w.label {
			t.Fatalf("entry %d label=%q, want %q", i, it.Label, w.label)
		}
		if strings.Contains(it.Label, "(⌥") || strings.Contains(it.Label, "(⌘") || strings.Contains(it.Label, "(~") {
			t.Fatalf("entry %d label %q should not hardcode parenthesized shortcut/path", i, it.Label)
		}
		if it.Accelerator != w.accel {
			t.Fatalf("entry %d accelerator=%q, want %q", i, it.Accelerator, w.accel)
		}
		if it.Badge != w.badge {
			t.Fatalf("entry %d badge=%q, want %q", i, it.Badge, w.badge)
		}
		if w.icon && it.Icon == nil {
			t.Fatalf("entry %d (%q) expected template Wonder icon", i, it.Label)
		}
	}

	if lbl := trayThemeMenuLabel(ThemeModePlasma); lbl != "外观主题 · 等离子星环" {
		t.Fatalf("unexpected plasma theme label: %q", lbl)
	}
	if lbl, badge := traySentinelsState(false, 0); lbl != "暂停定时任务" || badge != "" {
		t.Fatalf("unexpected idle sentinels state: %q / %q", lbl, badge)
	}
	if lbl, badge := traySentinelsState(true, 2); lbl != "恢复定时任务" || badge != "已暂停" {
		t.Fatalf("unexpected paused sentinels state: %q / %q", lbl, badge)
	}
}

func TestSettingsModelPingPassFailAndStaleGuard(t *testing.T) {
	now := time.Date(2026, 12, 13, 20, 45, 0, 0, time.Local)
	type pingCall struct {
		slot, agent, model string
		reqID              uint64
	}
	var calls []pingCall
	ctrl := NewController(Callbacks{
		OnTestModel: func(slot, agentID, model string, reqID uint64) {
			calls = append(calls, pingCall{slot: slot, agent: agentID, model: model, reqID: reqID})
		},
	})
	ctrl.DecisionAgent = "claude"
	ctrl.DecisionModel = "glm-5.3-flash"
	ctrl.DefaultAgent = "grok"
	ctrl.Model = "bad-model"
	ctrl.OpenUnifiedSettings(0)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.SetScale(2)
	tt.Frame()

	// 1. Trigger Dispatch model connectivity check -> Testing state shown.
	if err := tt.Click("测试调度模型"); err != nil {
		t.Fatalf("click 测试调度模型 failed: %v", err)
	}
	if len(calls) != 1 || calls[0].slot != ModelPingSlotDispatch || calls[0].agent != "claude" || calls[0].model != "glm-5.3-flash" {
		t.Fatalf("unexpected OnTestModel call: %+v", calls)
	}
	tt.Frame()
	if !tt.HasText("测试中…") {
		t.Fatalf("expected 测试中… state while probe in flight, texts=%v", tt.Texts())
	}

	// Apply PASS verdict -> shows ✓ 通路 + model identity answer.
	ctrl.ApplyModelPingResult(ModelPingSlotDispatch, calls[0].reqID, runner.ModelPingResult{
		Agent:   "claude",
		Model:   "glm-5.3-flash",
		Reply:   "我是 Claude Haiku 4.5",
		Elapsed: 1200 * time.Millisecond,
		OK:      true,
	}, now.Add(time.Second))
	tt.Frame()
	if !tt.HasText("✓ 通路 · 1.2s") || !tt.HasText("我是 Claude Haiku 4.5") {
		t.Fatalf("expected pass verdict & reply, texts=%v", tt.Texts())
	}

	// 2. Trigger Default model connectivity check and apply FAIL verdict -> shows ✗ 不通 + error.
	if err := tt.Click("测试默认模型"); err != nil {
		t.Fatalf("click 测试默认模型 failed: %v", err)
	}
	if len(calls) != 2 || calls[1].slot != ModelPingSlotDefault || calls[1].agent != "grok" || calls[1].model != "bad-model" {
		t.Fatalf("unexpected second OnTestModel call: %+v", calls)
	}
	ctrl.ApplyModelPingResult(ModelPingSlotDefault, calls[1].reqID, runner.ModelPingResult{
		Agent:   "grok",
		Model:   "bad-model",
		Elapsed: 800 * time.Millisecond,
		OK:      false,
		ErrText: "model not found: bad-model",
	}, now.Add(2*time.Second))
	tt.Frame()
	if !tt.HasText("✗ 不通 · 800ms") || !tt.HasText("model not found: bad-model") {
		t.Fatalf("expected fail verdict & error reason, texts=%v", tt.Texts())
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		ctrl.StageBackdrop = true
		tt.Frame()
		if f, err := os.Create(filepath.Join(outDir, "settings_model_ping_v22_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
		ctrl.StageBackdrop = false
		tt.Frame()
	}

	// 3. Stale guard: editing DecisionModel clears dispatch status and ignores late reply for previous reqID.
	if err := tt.Click("测试调度模型"); err != nil {
		t.Fatalf("second click 测试调度模型 failed: %v", err)
	}
	staleReqID := calls[2].reqID
	ctrl.SetDecisionModel("claude-haiku-4-5")
	if ctrl.ModelPings[ModelPingSlotDispatch] != nil {
		t.Fatal("expected editing DecisionModel to clear dispatch ping state")
	}
	ctrl.ApplyModelPingResult(ModelPingSlotDispatch, staleReqID, runner.ModelPingResult{
		Agent: "claude",
		Model: "glm-5.3-flash",
		Reply: "stale answer",
		OK:    true,
	}, now.Add(3*time.Second))
	if ctrl.ModelPings[ModelPingSlotDispatch] != nil {
		t.Fatal("expected stale ping result with old reqID to be ignored")
	}
}

func TestEdgeStripAckAndVectorCompletedBadge(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 10, 0, 0, time.Local)
	bTrue := true
	d := &drop.Drop{
		ID:      "doc-brief-summary",
		Title:   "在线文档速览",
		Engine:  "claude",
		Match:   drop.MatchRule{Kinds: []string{"url"}},
		Output:  drop.OutputSticky,
		Enabled: &bTrue,
	}
	ctrl := NewController(Callbacks{})
	ctrl.Drops = []*drop.Drop{d}

	saveStripPNG := func(name string, w, h int, at time.Time) {
		outDir := os.Getenv("ONEDROP_RENDER_DIR")
		if outDir == "" {
			return
		}
		_ = os.MkdirAll(outDir, 0o755)
		tt := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(float32(w+24), float32(h+24)).Padding(12).Background(ui.Hex("#08090c")).Children(func() {
				RenderEdgeStrip(c, ctrl)
			})
		}, w+24, h+24, ui.TesterOptions{Dark: true, Now: at})
		tt.SetScale(2)
		tt.Frame()
		if f, err := os.Create(filepath.Join(outDir, name)); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// 1. Running state -> Node card shows "执行中" + elapsed; Dock shows running count (1, 0, 0).
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  "p1",
		DropID:  d.ID,
		Status:  runner.StatusRunning,
		Elapsed: 4200 * time.Millisecond,
	}, now)
	ctrl.NodeStates[d.ID].StartedAt = now.Add(-4200 * time.Millisecond)
	if r, p, f := ctrl.DockTrafficCounts(); r != 1 || p != 0 || f != 0 {
		t.Fatalf("expected running dock count (1,0,0), got (%d,%d,%d)", r, p, f)
	}
	ctrl.OpenBoard()
	runBoardTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	runBoardTT.Frame()
	if !runBoardTT.HasText("执行中") || !runBoardTT.HasText("4.2s") {
		t.Fatalf("expected running node card to display '执行中' and elapsed '4.2s', texts=%v", runBoardTT.Texts())
	}

	// 2. Completion while board collapsed -> Dock displays optical emerald `已完成` capsule (0, 1, 0) + 900ms rim sweep.
	ctrl.CloseBoard()
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p1",
		DropID: d.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Metric:   "2 条待办",
			Headline: "《TODO List》页面仅两条待办",
		},
	}, now.Add(5*time.Second))
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 1 || f != 0 {
		t.Fatalf("expected unacked completed dock count (0,1,0), got (%d,%d,%d)", r, p, f)
	}
	if !ctrl.NeedsAnimationFrame(now.Add(5*time.Second + 300*time.Millisecond)) {
		t.Fatal("expected completion rim sweep animation active during 900ms window")
	}
	if ctrl.NeedsAnimationFrame(now.Add(6 * time.Second)) {
		t.Fatal("expected zero idle animation after 900ms completion sweep")
	}
	cw, ch := EdgeDockDimensionsForState(0, 1, 0, false)
	if cw != 232 || ch != EdgeRunningHeight {
		t.Fatalf("expected optical completed capsule width 232x%d, got %dx%d", EdgeRunningHeight, cw, ch)
	}
	saveStripPNG("edge_strip_completed_v22_2x.png", cw, ch, now.Add(5*time.Second+350*time.Millisecond))

	// Overview node card shows "已完成" (last run state), never misleading raw metric "2 条待办".
	ctrl.OpenBoard()
	idleBoardTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now.Add(6 * time.Second)})
	idleBoardTT.Frame()
	if !idleBoardTT.HasText("已完成") || idleBoardTT.HasText("2 条待办") {
		t.Fatalf("expected overview node card to show '已完成' instead of raw metric '2 条待办', texts=%v", idleBoardTT.Texts())
	}

	// 3. Viewing node in Focus acknowledges it -> DockTrafficCounts drops to (0, 0, 0) & returns to calm idle strip.
	ctrl.OpenNodeFocus(d.ID)
	ctrl.CloseBoard()
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 0 || f != 0 {
		t.Fatalf("expected acknowledged node to clear dock count to (0,0,0), got (%d,%d,%d)", r, p, f)
	}
	iw, ih := EdgeDockDimensionsFor(ctrl.DockTrafficCounts())
	if iw != EdgeStripWidth {
		t.Fatalf("expected calm idle strip width %d after ack, got %d", EdgeStripWidth, iw)
	}
	saveStripPNG("edge_strip_idle_after_ack_2x.png", iw, ih, now.Add(7*time.Second))

	// 4. Re-run completion pinned to sticky -> DismissSticky or SetStickyTab also clears DockAck.
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p2",
		DropID: d.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "新结果"},
	}, now.Add(10*time.Second))
	if _, p, _ := ctrl.DockTrafficCounts(); p != 1 || len(ctrl.Stickies) == 0 {
		t.Fatalf("expected unacked pass (1) & pinned sticky, p=%d stickies=%d", p, len(ctrl.Stickies))
	}
	ctrl.DismissSticky(ctrl.Stickies[0].ID)
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 0 || f != 0 {
		t.Fatalf("expected DismissSticky to clear dock count to (0,0,0), got (%d,%d,%d)", r, p, f)
	}

	// 5. Concurrent multi-badge render with vector icons.
	ctrl.NodeStates["r1"] = &NodeLiveState{DropID: "r1", Status: runner.StatusRunning, StartedAt: now}
	ctrl.NodeStates["p1"] = &NodeLiveState{DropID: "p1", Status: runner.StatusPass, DockAck: false}
	ctrl.NodeStates["f1"] = &NodeLiveState{DropID: "f1", Status: runner.StatusFail, DockAck: false}
	mw, mh := EdgeDockDimensionsForState(1, 1, 1, false)
	saveStripPNG("edge_strip_concurrent_v22_2x.png", mw, mh, now.Add(12*time.Second))
}

func TestHumanizeRegexHint(t *testing.T) {
	docsHint := humanizeRegexHint(`docs(-staging)?\.example\.com/(specs|guides|notes2?|note)`, true)
	if docsHint == "" || strings.Contains(docsHint, `\.`) || strings.Contains(docsHint, `\b`) || !strings.Contains(docsHint, "docs.example.com") {
		t.Fatalf("unexpected docs url hint: %q", docsHint)
	}

	omegaHint := humanizeRegexHint(`(\b(evt|perf)_[a-z0-9_]+\b|events_daily|metrics.*指标|埋点.*(pv|uv|取数|上报))`, false)
	if omegaHint == "" || strings.Contains(omegaHint, `\b`) || strings.Contains(omegaHint, `[a-z0-9_]+`) || !strings.Contains(omegaHint, "events_daily") {
		t.Fatalf("unexpected omega text hint: %q", omegaHint)
	}

	globHint := humanizeRegexHint(`https?://issues\.example\.com/browse/[A-Z]+-\d+`, true)
	if globHint == "" || strings.Contains(globHint, "https?") || strings.Contains(globHint, `\d`) || !strings.Contains(globHint, "issues.example.com/browse/") {
		t.Fatalf("unexpected jira hint: %q", globHint)
	}
}

func TestDropTooltipInspectorRowsAndHover(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)
	bTrue := true
	bFalse := false

	docsNode := &drop.Drop{
		ID:          "doc-brief-summary",
		Title:       "在线文档速览",
		Description: "粘贴或拖入 在线文档与知识库链接，用 Docs MCP 快速提炼核心摘要",
		Engine:      "claude",
		Model:       "glm-5.3-flash-nexus",
		MCP:         "inherit",
		Permission:  "full",
		Output:      drop.OutputSticky,
		Sticky:      drop.StickySpec{Size: "compact", Replace: &bFalse},
		Match: drop.MatchRule{
			Kinds:     []string{"url", "text"},
			URLRegex:  `docs(-staging)?\.example\.com/(specs|guides|notes2?|note)`,
			TextRegex: `https?://docs(-staging)?\.example\.com/(specs|guides|notes2?|note)/[^\s]+`,
			AutoRun:   true,
		},
		Enabled: &bTrue,
	}
	watchDrop := &drop.Drop{
		ID:          "daily-watch",
		Title:       "日报定时巡检",
		Description: "按工作日早上定时拉取站点异常并核验关键指标",
		Engine:      "shell",
		Output:      drop.OutputSticky,
		Sticky:      drop.StickySpec{DefaultTier: "wide", Replace: &bTrue},
		Watch:       drop.WatchSpec{Every: "15m", At: "09:30", Dir: "~/Downloads/logs"},
		Enabled:     &bTrue,
	}
	if err := watchDrop.Watch.CompileSchedules(); err != nil {
		t.Fatalf("compile schedules failed: %v", err)
	}
	taskDrop := &drop.Drop{
		ID:          "ci-branch-conflict-check",
		Title:       "CI 流水线分支冲突检查",
		Description: "0 Token 扫描多仓在途分支与 CI 流水线，检测合入最新 origin/qa 冲突",
		Engine:      "shell",
		Task:        true,
		Output:      drop.OutputSticky,
		Sticky:      drop.StickySpec{DefaultTier: "peek", Replace: &bTrue},
		Match:       drop.MatchRule{Kinds: []string{"text", "url"}, Extensions: []string{".log", ".txt"}},
		Enabled:     &bTrue,
	}
	downstream := &drop.Drop{
		ID:      "post-triage",
		Title:   "下游总结汇报",
		Engine:  "grok",
		After:   []string{docsNode.ID, taskDrop.ID},
		Output:  drop.OutputCopy,
		Enabled: &bTrue,
	}

	ctrl := NewController(Callbacks{})
	ctrl.Drops = []*drop.Drop{docsNode, watchDrop, taskDrop, downstream}
	ctrl.NodeStates[taskDrop.ID] = &NodeLiveState{
		DropID:    taskDrop.ID,
		Status:    runner.StatusRunning,
		Elapsed:   21900 * time.Millisecond,
		StartedAt: now.Add(-21900 * time.Millisecond),
	}

	// (a) auto_run + url_regex
	docsRows := buildDropTooltipRows(ctrl, docsNode, now, false)
	if docsRows[0].Label != "执行时机" || !strings.Contains(docsRows[0].Value, "命中即自动执行") || docsRows[0].Tag != "自动直跑" || !docsRows[0].AccentTag {
		t.Fatalf("unexpected docs timing row: %+v", docsRows[0])
	}
	if docsRows[1].Label != "触发条件" || !strings.Contains(docsRows[1].Value, "docs.example.com") {
		t.Fatalf("unexpected docs condition row: %+v", docsRows[1])
	}
	if docsRows[2].Label != "输出形态" || !strings.Contains(docsRows[2].Value, "桌面便签") || !strings.Contains(docsRows[2].Value, "独立贴板") {
		t.Fatalf("unexpected docs output row: %+v", docsRows[2])
	}

	// (b) watch schedule (every + at + dir)
	watchRows := buildDropTooltipRows(ctrl, watchDrop, now, false)
	if !strings.Contains(watchRows[0].Value, "每 15m") || !strings.Contains(watchRows[0].Value, "下次 09:30") || !strings.Contains(watchRows[0].Value, "监听 ~/Downloads/logs") || watchRows[0].Tag != "定时巡检" || !watchRows[0].AccentTag {
		t.Fatalf("unexpected watch timing row: %+v", watchRows[0])
	}

	// (c) task: true + extensions
	taskRows := buildDropTooltipRows(ctrl, taskDrop, now, false)
	if !strings.Contains(taskRows[0].Value, "支持无输入一键运行") {
		t.Fatalf("expected task timing row, got %+v", taskRows[0])
	}
	if !strings.Contains(taskRows[1].Value, ".log .txt") {
		t.Fatalf("expected extensions in task condition row, got %+v", taskRows[1])
	}

	// (d) after upstream chaining
	downRows := buildDropTooltipRows(ctrl, downstream, now, false)
	if len(downRows) < 3 || downRows[2].Label != "上游串联" || downRows[2].Value != "在线文档速览、CI 流水线分支冲突检查" {
		t.Fatalf("unexpected downstream rows: %+v", downRows)
	}

	// Hover checks on Overview + Focus
	ctrl.OpenBoard()
	ovTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		ovTT.SetScale(2)
	}
	ovTT.Frame()
	if docsRect, ok := ovTT.Find("节点:" + docsNode.ID); !ok {
		t.Fatalf("could not find node:%s in overview", docsNode.ID)
	} else {
		ovTT.Move(docsRect.X+24, docsRect.Y+docsRect.H/2)
		ovTT.Advance(700 * time.Millisecond)
		for _, want := range []string{"执行时机", "命中即自动执行", "自动直跑", "触发条件", "输出形态", "桌面便签 · 精简 · 独立贴板"} {
			if !ovTT.HasText(want) {
				t.Fatalf("overview hover missing %q, texts=%v", want, ovTT.Texts())
			}
		}
		for _, forbidden := range []string{"执行流程 ·", "DROP.md"} {
			if ovTT.HasText(forbidden) {
				t.Fatalf("overview hover should not contain %q, texts=%v", forbidden, ovTT.Texts())
			}
		}
		if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
			_ = os.MkdirAll(outDir, 0o755)
			if f, err := os.Create(filepath.Join(outDir, "hover_inspector_overview_autorun_2x.png")); err == nil {
				_ = png.Encode(f, ovTT.Image())
				_ = f.Close()
			}
		}
	}

	if watchRect, ok := ovTT.Find("节点:" + watchDrop.ID); ok {
		ovTT.Move(watchRect.X+24, watchRect.Y+watchRect.H/2)
		ovTT.Advance(700 * time.Millisecond)
		if !ovTT.HasText("定时巡检") || !ovTT.HasText("下次 09:30") {
			t.Fatalf("overview watch hover missing schedule metadata, texts=%v", ovTT.Texts())
		}
		if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
			if f, err := os.Create(filepath.Join(outDir, "hover_inspector_overview_watch_2x.png")); err == nil {
				_ = png.Encode(f, ovTT.Image())
				_ = f.Close()
			}
		}
	}

	// Focus view hover
	ctrl.OpenNodeFocus(taskDrop.ID)
	focusTT := ui.NewTesterWith(func(c *ui.Context) { RenderLogicBoard(c, ctrl) }, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		focusTT.SetScale(2)
	}
	focusTT.Frame()
	if focusRect, ok := focusTT.Find("聚焦节点:" + taskDrop.ID); !ok {
		t.Fatalf("could not find focus node %s", taskDrop.ID)
	} else {
		focusTT.Move(focusRect.X+24, focusRect.Y+focusRect.H/2)
		focusTT.Advance(700 * time.Millisecond)
		for _, want := range []string{"执行时机", "支持无输入一键运行", "触发条件", "输出形态"} {
			if !focusTT.HasText(want) {
				t.Fatalf("focus hover missing %q, texts=%v", want, focusTT.Texts())
			}
		}
		for _, forbidden := range []string{"执行流程 ·", "DROP.md"} {
			if focusTT.HasText(forbidden) {
				t.Fatalf("focus hover should not contain %q, texts=%v", forbidden, focusTT.Texts())
			}
		}
		if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
			if f, err := os.Create(filepath.Join(outDir, "hover_inspector_focus_2x.png")); err == nil {
				_ = png.Encode(f, focusTT.Image())
				_ = f.Close()
			}
		}
	}

	// Render idle strip at 2x if ONEDROP_RENDER_DIR set
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		idleCtrl := NewController(Callbacks{})
		idleCtrl.Drops = []*drop.Drop{docsNode, watchDrop}
		iw, ih := EdgeDockDimensionsFor(idleCtrl.DockTrafficCounts())
		stripTT := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(float32(iw+24), float32(ih+24)).Padding(12).Background(ui.Hex("#08090c")).Children(func() {
				RenderEdgeStrip(c, idleCtrl)
			})
		}, iw+24, ih+24, ui.TesterOptions{Dark: true, Now: now})
		stripTT.SetScale(2)
		stripTT.Frame()
		if f, err := os.Create(filepath.Join(outDir, "edge_strip_idle_no_dot_2x.png")); err == nil {
			_ = png.Encode(f, stripTT.Image())
			_ = f.Close()
		}
	}
}

func TestRunDropActionPassesUpstreamContextAndIgnoresSystemClipboard(t *testing.T) {
	now := time.Now()
	upstream, err := drop.ParseBytes("up-check", "", "", []byte("---\nname: up-check\ntitle: 上游排查\n---\n## Process\nscan\n"))
	if err != nil {
		t.Fatal(err)
	}
	downstream, err := drop.ParseBytes("down-fix", "", "", []byte("---\nname: down-fix\ntitle: 下游修复\n---\n## Process\nfix\n"))
	if err != nil {
		t.Fatal(err)
	}

	var capturedPlan *drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) {
			capturedPlan = p
		},
	})
	ctrl.Drops = []*drop.Drop{upstream, downstream}
	// Put noisy unrelated text in the system clipboard snapshot.
	ctrl.SetClipboardSnapshot(nil, "UNRELATED_CLIPBOARD_NOISE")

	sticky := &StickyNote{
		ID:       "st-1",
		DropID:   upstream.ID,
		Title:    upstream.Title,
		Headline: "发现 2 处冲突",
		Content:  "repoA:feat-1\nrepoB:feat-2",
	}
	ctrl.Stickies = []*StickyNote{sticky}

	blocks := []runner.CardBlock{
		{
			Type: "checklist",
			Checklist: []runner.ChecklistItem{
				{ID: "1", Text: "repoA:feat-1", Checked: true},
				{ID: "2", Text: "repoB:feat-2", Checked: false},
			},
		},
	}
	ctrl.TriggerBlockAction(sticky.ID, upstream.ID, blocks, runner.BlockAction{
		ID:   "go_fix",
		Kind: "run_drop",
		Drop: downstream.ID,
	}, now)

	if capturedPlan == nil {
		t.Fatal("expected downstream plan to launch")
	}
	if capturedPlan.Input.Text != "repoA:feat-1" {
		t.Fatalf("expected checked checklist item as Input.Text (not clipboard noise), got %q", capturedPlan.Input.Text)
	}
	if capturedPlan.InitialPrevOutput != "repoA:feat-1\nrepoB:feat-2" {
		t.Fatalf("expected upstream sticky content in InitialPrevOutput, got %q", capturedPlan.InitialPrevOutput)
	}

	// Verify UserConfig round-trip preserves Engines & Vars across SaveUserConfig / LoadUserConfig / Controller.
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	uc := UserConfig{
		DefaultAgent: "claude",
		Engines: map[string]runner.EngineDefaults{
			"claude": {Model: "glm-5.3-flash-nexus", Permission: "full"},
		},
		Vars: map[string]string{"ldap": "alexchen"},
	}
	if err := SaveUserConfig(cfgPath, uc); err != nil {
		t.Fatal(err)
	}
	loaded := LoadUserConfig(cfgPath)
	ctrl.ApplyUserConfig(loaded)
	snap := ctrl.UserConfig()
	if snap.Engines["claude"].Model != "glm-5.3-flash-nexus" || snap.Engines["claude"].Permission != "full" {
		t.Fatalf("expected Engines round-trip preserved, got %+v", snap.Engines)
	}
	if snap.Vars["ldap"] != "alexchen" {
		t.Fatalf("expected Vars round-trip preserved, got %+v", snap.Vars)
	}
}

func TestSplitStickyEngineBadgeStripsStar(t *testing.T) {
	if eng, model := splitStickyEngineBadge("grok★"); eng != "grok" || model != "" {
		t.Fatalf("expected ('grok', ''), got (%q, %q)", eng, model)
	}
	if eng, model := splitStickyEngineBadge("claude·sonnet"); eng != "claude" || model != "sonnet" {
		t.Fatalf("expected ('claude', 'sonnet'), got (%q, %q)", eng, model)
	}
}

func TestEdgeRunningMarqueeAndStickyFailLayout(t *testing.T) {
	if _, _, scroll := edgeMarqueeOffset(70, 86, 1.5, false); scroll {
		t.Fatal("expected scroll=false when textW <= viewW")
	}
	off0, cyc, scroll := edgeMarqueeOffset(120, 86, 0, false)
	off1, _, _ := edgeMarqueeOffset(120, 86, 1.0, false)
	off2, _, _ := edgeMarqueeOffset(120, 86, 2.0, false)
	if !scroll || cyc != 148 {
		t.Fatalf("unexpected marquee params scroll=%v cycle=%v", scroll, cyc)
	}
	if !(off0 < off1 && off1 < off2) {
		t.Fatalf("expected monotonic marquee offset advance, got (%v, %v, %v)", off0, off1, off2)
	}
	offLoop, _, _ := edgeMarqueeOffset(120, 86, cyc/24.0+0.01, false)
	if offLoop >= 1.0 {
		t.Fatalf("expected smooth wrap back near 0 after 1 cycle, got %v", offLoop)
	}

	now := time.Date(2026, 12, 14, 1, 22, 0, 0, time.Local)
	d := &drop.Drop{
		ID:     "event-metric-analysis",
		Title:  "事件指标分析",
		Engine: "grok",
		Model:  "grok-4.5",
		Output: drop.OutputSticky,
		Sticky: drop.StickySpec{Size: "wide", DefaultTier: "standard"},
	}
	note := &StickyNote{
		ID:          "s-omega",
		DropID:      d.ID,
		Title:       d.Title,
		EngineBadge: "grok★",
		Metric:      "MCP down",
		Status:      "fail",
		Passed:      false,
		Headline:    "evt_assistant_open_click 取数失败：MetricsDB MCP 不可用",
		Content:     "## 失败原因\nMetricsDB MCP 握手失败",
		Size:        "wide",
		Tier:        TierStandard,
		ActiveTab:   "summary",
		Blocks: []runner.CardBlock{
			{Type: "callout", Title: "阻塞：MetricsDB MCP 不可用','tone':'danger',"},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	var handoffCalled bool
	ctrl := NewController(Callbacks{
		OnHandoff: func(*drop.Drop, string) { handoffCalled = true },
	})
	ctrl.Drops = []*drop.Drop{d}
	ctrl.Stickies = []*StickyNote{note}
	ctrl.NodeStates[d.ID] = &NodeLiveState{
		DropID:    d.ID,
		Status:    runner.StatusRunning,
		StartedAt: now.Add(-10600 * time.Millisecond),
		Elapsed:   10600 * time.Millisecond,
	}

	// Verify sticky note renders clean repaired callout, grok-4.5 without ★, and unclipped footer CTA.
	sw, sh := StickyDimensionsForNote(note)
	stTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		stTT.SetScale(2)
	}
	stTT.Frame()
	if !stTT.HasText("阻塞：MetricsDB MCP 不可用") || stTT.HasText("','tone':'danger'") {
		t.Fatalf("expected repaired callout text without leaked single quotes, texts=%v", stTT.Texts())
	}
	if !stTT.HasText("grok-4.5") || stTT.HasText("grok★") {
		t.Fatalf("expected clean 'grok-4.5' footer without 'grok★', texts=%v", stTT.Texts())
	}
	ctaRect, ok := stTT.Find("终端接管")
	if !ok {
		t.Fatalf("expected '终端接管' CTA in failing sticky card, texts=%v", stTT.Texts())
	}
	if ctaRect.Y+ctaRect.H > float32(sh) {
		t.Fatalf("expected sticky footer CTA unclipped inside height %d, got rect=%+v", sh, ctaRect)
	}
	if err := stTT.Click("终端接管"); err != nil || !handoffCalled {
		t.Fatalf("expected clickable unclipped 终端接管 button, err=%v called=%v", err, handoffCalled)
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		if f, err := os.Create(filepath.Join(outDir, "sticky_metric_fail_fixed_2x.png")); err == nil {
			_ = png.Encode(f, stTT.Image())
			_ = f.Close()
		}

		// Render Edge Strip running marquee at t=0s and t=2s to verify smooth carousel scroll.
		ew, eh := EdgeDockDimensionsFor(ctrl.DockTrafficCounts())
		for _, sample := range []struct {
			name string
			at   time.Time
		}{
			{"edge_running_marquee_t0_2x.png", now},
			{"edge_running_marquee_t2_2x.png", now.Add(2 * time.Second)},
		} {
			stripTT := ui.NewTesterWith(func(c *ui.Context) {
				ui.Box(c).Size(float32(ew+24), float32(eh+24)).Padding(12).Background(ui.Hex("#08090c")).Children(func() {
					RenderEdgeStrip(c, ctrl)
				})
			}, ew+24, eh+24, ui.TesterOptions{Dark: true, Now: sample.at})
			stripTT.SetScale(2)
			stripTT.Frame()
			if f, err := os.Create(filepath.Join(outDir, sample.name)); err == nil {
				_ = png.Encode(f, stripTT.Image())
				_ = f.Close()
			}
		}
	}
}

func TestEdgeDockDecidingWidthNoTrailingGap(t *testing.T) {
	now := time.Date(2026, 12, 14, 1, 33, 0, 0, time.Local)
	if w, h := EdgeDockDimensionsForState(0, 0, 0, true); w != 225 || h != EdgeRunningHeight {
		t.Fatalf("expected deciding-only width 225x%d, got %dx%d", EdgeRunningHeight, w, h)
	}
	w, h := EdgeDockDimensionsForState(1, 0, 0, true)
	if w != 266 || h != EdgeRunningHeight {
		t.Fatalf("expected deciding+1 running width 266x%d, got %dx%d", EdgeRunningHeight, w, h)
	}

	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.Deciding = true
	ctrl.NodeStates["log-extract"] = &NodeLiveState{
		DropID:    "log-extract",
		Status:    runner.StatusRunning,
		StartedAt: now.Add(-2 * time.Second),
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, w, h, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()
	rBadge, ok := tt.Find("运行中节点")
	if !ok {
		t.Fatalf("expected 运行中节点 badge, texts=%v", tt.Texts())
	}
	trailing := float32(w) - (rBadge.X + rBadge.W)
	if trailing < 6 || trailing > 16 {
		t.Fatalf("expected flush right trailing margin [6..16]px inside %dpx capsule, got %.1fpx (rect=%+v)", w, trailing, rBadge)
	}

	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		renderState := func(name string, runCnt int, dec bool) {
			c2 := NewController(Callbacks{})
			c2.Drops = ctrl.Drops
			c2.Deciding = dec
			if runCnt > 0 {
				c2.NodeStates["log-extract"] = ctrl.NodeStates["log-extract"]
			}
			rw, rh := EdgeDockDimensionsForState(runCnt, 0, 0, dec)
			st := ui.NewTesterWith(func(c *ui.Context) {
				ui.Box(c).Size(float32(rw+24), float32(rh+24)).Padding(12).Background(ui.Hex("#08090c")).Children(func() {
					RenderEdgeStrip(c, c2)
				})
			}, rw+24, rh+24, ui.TesterOptions{Dark: true, Now: now})
			st.SetScale(2)
			st.Frame()
			if f, err := os.Create(filepath.Join(outDir, name)); err == nil {
				_ = png.Encode(f, st.Image())
				_ = f.Close()
			}
		}
		renderState("edge_deciding_only_2x.png", 0, true)
		renderState("edge_deciding_plus_run_2x.png", 1, true)
	}
}

func TestControllerDispatchMDGuardrailsFlowsStagedConfirmAndSettingsUI(t *testing.T) {
	now := time.Date(2026, 12, 14, 2, 10, 0, 0, time.UTC)
	d1, _ := drop.ParseBytes("doc-sum", "/tmp/doc-sum", "/tmp/doc-sum/DROP.md",
		[]byte("---\nname: doc-sum\ntitle: 文档速览\nmatch:\n  kinds: [url]\n  url_regex: \"docs\\\\.example\\\\.com\"\n---\n## Process\nsum\n"))
	d2, _ := drop.ParseBytes("omega-check", "/tmp/omega-check", "/tmp/omega-check/DROP.md",
		[]byte("---\nname: omega-check\ntitle: 埋点分析\nmatch:\n  kinds: [text]\n  text_regex: \"evt_test_click\"\n---\n## Process\nomega\n"))
	d3, _ := drop.ParseBytes("qa-release", "/tmp/qa-release", "/tmp/qa-release/DROP.md",
		[]byte("---\nname: qa-release\ntitle: 固定发版\nmatch:\n  kinds: [text]\n  text_regex: \"发版cdn\"\n---\n## Process\nrel\n"))

	var launched []*drop.Plan
	var refinedInstr string
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) {
			launched = append(launched, p)
		},
		OnRefineDispatch: func(instr string) {
			refinedInstr = instr
		},
	})
	ctrl.Drops = []*drop.Drop{d1, d2, d3}

	spec, err := drop.ParseDispatchBytes([]byte(`---
manual_only: [qa-release]
confirm_only: [omega-check]
flows:
  doc-and-omega:
    title: 文档与埋点串联
    match: "串联文档与埋点"
    stages:
      - [doc-sum]
      - [omega-check]
---
## Dispatch Rules
自定义规则。
`))
	if err != nil {
		t.Fatal(err)
	}
	ctrl.DispatchSpec = spec

	// 1. Existing <1ms fast-route on non-guarded single match stays 0-Token instant!
	ctrl.HandleDropOnBlackhole(nil, "https://docs.example.com/doc/1", "clipboard", now)
	if len(launched) != 1 || len(launched[0].Layers) != 1 || launched[0].Layers[0][0] != "doc-sum" {
		t.Fatalf("expected <1ms instant launch of doc-sum, got %+v", launched)
	}

	// 2. confirm_only node pauses on PendingDispatch instead of blind auto-run.
	ctrl.HandleDropOnBlackhole(nil, "查一下 evt_test_click", "clipboard", now)
	if len(launched) != 1 || ctrl.PendingDispatch == nil || ctrl.PendingDispatch.NodeIDs[0] != "omega-check" {
		t.Fatalf("expected confirm_only omega-check to open PendingDispatch, got pending=%+v", ctrl.PendingDispatch)
	}
	ctrl.ConfirmPendingDispatch(now)
	if len(launched) != 2 || launched[1].Layers[0][0] != "omega-check" {
		t.Fatalf("expected ConfirmPendingDispatch to launch omega-check, got %d plans", len(launched))
	}

	// 3. Deterministic <1ms multi-stage flow (including confirm_only node) builds 2-layer staged preview & executes 2-layer DAG on confirm.
	ctrl.HandleDropOnBlackhole(nil, "请串联文档与埋点", "clipboard", now)
	if ctrl.PendingDispatch == nil || ctrl.PreviewPlan == nil || len(ctrl.PreviewPlan.Layers) != 2 {
		t.Fatalf("expected 2-stage flow preview in PendingDispatch, got pending=%+v plan=%+v", ctrl.PendingDispatch, ctrl.PreviewPlan)
	}
	ctrl.ConfirmPendingDispatch(now)
	if len(launched) != 3 || len(launched[2].Layers) != 2 || launched[2].Layers[0][0] != "doc-sum" || launched[2].Layers[1][0] != "omega-check" {
		t.Fatalf("expected 2-layer staged plan launched, got %+v", launched[2].Layers)
	}

	// 4. Settings -> 智能调度 renders DISPATCH.md status, edit/reset buttons, and 1-sentence AI rule input.
	ctrl.BoardOpen = true
	ctrl.SettingsOpen = true
	ctrl.SettingsTab = 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()
	if !tt.HasText("编辑 DISPATCH.md") || !tt.HasText("恢复默认") || !tt.HasText("AI 更新规则") {
		t.Fatalf("expected DISPATCH.md controls in Settings Dispatch tab, texts=%v", tt.Texts())
	}
	ctrl.DispatchRefinePrompt = "把发版节点设为必弹确认"
	ctrl.TriggerRefineDispatch(now)
	if !ctrl.RefiningDispatch || refinedInstr != "把发版节点设为必弹确认" {
		t.Fatalf("expected TriggerRefineDispatch to invoke callback, refining=%v instr=%q", ctrl.RefiningDispatch, refinedInstr)
	}
}

func TestFormASphereToCapsuleQuickArcAndRubikOrbLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 14, 3, 45, 0, 0, time.Local)
	var launched []*drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) {
			launched = append(launched, p)
		},
	})
	ctrl.Drops = seedTestDrops(t)

	// 1. Form A Idle Dimensions: 66x66 Smoked-Obsidian Brand Sphere + 0.80x OrbSpeedMul.
	if math.Abs(OrbSpeedMul-0.80) > 1e-6 {
		t.Fatalf("expected OrbSpeedMul == 0.80, got %v", OrbSpeedMul)
	}
	iw, ih := EdgeDockDimensionsForState(0, 0, 0, false)
	if iw != 66 || ih != 66 {
		t.Fatalf("expected Form A idle sphere dimensions 66x66, got %dx%d", iw, ih)
	}

	// Verify idle sphere orb stays 100% pixel-identical even if OrbPhase advances (zero self-spin at rest!),
	// and changes visually on pointer hover (3D mouse gaze + radial white-dot parting + 3D drum roll to 粘贴).
	sphereTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, iw, ih, ui.TesterOptions{Dark: true, Now: now})
	sphereTT.SetScale(2)
	sphereTT.Frame()
	if !sphereTT.HasText("OneDrop") {
		t.Fatalf("expected OneDrop wordmark on idle Form A sphere, texts=%v", sphereTT.Texts())
	}
	imgRestA := sphereTT.Image()
	ctrl.OrbPhase = 1.45
	sphereTT.Frame()
	imgRestB := sphereTT.Image()
	if !rgbaEqual(imgRestA, imgRestB) {
		t.Fatal("expected idle Form A dot-sphere (active=false) to stay 100% still without Rubik rotation")
	}

	// Fast fly-by (<170ms dwell) must NOT pop open the Quick-Launch Star Arc.
	sphereTT.Move(33, 22)
	sphereTT.Advance(80 * time.Millisecond)
	sphereTT.Move(-20, -20)
	sphereTT.Frame()
	if ctrl.EdgeArcOpen {
		t.Fatal("expected fast fly-by (<170ms) NOT to wake Quick-Launch Star Arc")
	}

	// Deliberate hover (>=170ms) rolls OneDrop -> 粘贴 and wakes EdgeArcOpen.
	sphereTT.Move(33, 24)
	sphereTT.Advance(200 * time.Millisecond)
	sphereTT.Frame()
	if !sphereTT.HasText("粘贴") {
		t.Fatalf("expected hovered Form A lower drum to roll to '粘贴', texts=%v", sphereTT.Texts())
	}
	if !ctrl.EdgeArcOpen {
		t.Fatal("expected >=170ms dwell hover on Form A sphere to wake EdgeArcOpen")
	}
	imgHovered := sphereTT.Image()
	if rgbaEqual(imgRestA, imgHovered) {
		t.Fatal("expected pointer hover on Form A sphere to update interactive 3D gaze & drum roll")
	}

	// 2. Harmonious Quick-Launch Star Arc: settled shows 1 title; fast scroll hides text; stop reveals new title.
	wa := mygo.Rectangle{X: 0, Y: 28, Width: 1440, Height: 872}
	aimDown := EdgeArcAimAngle(720, 120, wa)
	if math.Abs(float64(aimDown-float32(math.Pi*0.5))) > 0.05 {
		t.Fatalf("expected center/top sphere to aim downward (+π/2), got %v", aimDown)
	}
	aimLeft := EdgeArcAimAngle(1440-40, 320, wa)
	if math.Abs(math.Abs(float64(aimLeft))-math.Pi) > 0.12 {
		t.Fatalf("expected right-docked sphere to aim leftward (π), got %v", aimLeft)
	}

	ctrl.EdgeArcAim = float32(math.Pi * 0.5)
	ctrl.EdgeArcAimInit = true
	ctrl.EdgeArcBloom = 1.0
	ctrl.EdgeArcLocalX = float32(EdgeArcOverlayWidth) * 0.5
	ctrl.EdgeArcLocalY = 58

	visibleTitles := func(all []string) []string {
		var out []string
		for _, s := range all {
			if !strings.HasPrefix(s, "快捷星珠:") {
				out = append(out, s)
			}
		}
		return out
	}

	arcTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeQuickArc(c, ctrl)
	}, EdgeArcOverlayWidth, EdgeArcOverlayHeight, ui.TesterOptions{Dark: true, Now: now})
	arcTT.SetScale(2)
	arcTT.Frame()
	if got := visibleTitles(arcTT.Texts()); len(got) != 1 {
		t.Fatalf("expected settled Quick-Launch Star Arc to display exactly 1 C-slot node title, got %v", got)
	}
	initialTitle := visibleTitles(arcTT.Texts())[0]

	// Fast wheel scroll: text must immediately hide while sliding!
	arcTT.Wheel(ctrl.EdgeArcLocalX, ctrl.EdgeArcLocalY+70, 0, 120)
	arcTT.Frame()
	if !ctrl.EdgeArcIsSliding(arcTT.Now()) {
		t.Fatal("expected EdgeArcIsSliding=true immediately during fast wheel scroll")
	}
	if got := visibleTitles(arcTT.Texts()); len(got) != 0 {
		t.Fatalf("expected 0 visible node labels during fast wheel scroll ('滑动时隐藏文字'), got %v", got)
	}

	// Let magnetic C-slot detent settle (~352ms): text must smoothly reappear on the newly snapped slot!
	for step := 0; step < 22; step++ {
		arcTT.Advance(16 * time.Millisecond)
		arcTT.Frame()
	}
	if ctrl.EdgeArcIsSliding(arcTT.Now()) {
		t.Fatalf("expected magnetic C-slot detent settled after 352ms, vel=%v idx=%v", ctrl.EdgeArcWheelVel, ctrl.EdgeArcWheelIdx)
	}
	if got := visibleTitles(arcTT.Texts()); len(got) != 1 || got[0] == initialTitle {
		t.Fatalf("expected new settled C-slot title revealed after scroll stop (was %q), got %v", initialTitle, got)
	}

	// 3. Clicking a Star Arc pearl launches directly in collapsed mode (BoardOpen=false) and morphs to 38px capsule!
	settledTitle := visibleTitles(arcTT.Texts())[0]
	if err := arcTT.Click("快捷星珠:" + settledTitle); err != nil {
		t.Fatalf("click settled Star Arc pearl %q failed: %v", settledTitle, err)
	}
	if len(launched) != 1 || ctrl.BoardOpen || ctrl.EdgeArcOpen {
		t.Fatalf("expected collapsed pearl click to launch plan while staying collapsed, plans=%d boardOpen=%v arcOpen=%v",
			len(launched), ctrl.BoardOpen, ctrl.EdgeArcOpen)
	}
	rw, rh := EdgeDockDimensionsFor(ctrl.DockTrafficCounts())
	if rw != EdgeRunningWidth || rh != EdgeRunningHeight {
		t.Fatalf("expected running capsule dimensions %dx%d, got %dx%d", EdgeRunningWidth, EdgeRunningHeight, rw, rh)
	}
	// Right-edge locked leftward stretch + vertical center lock check.
	rx := anchoredResizeX(1440-66-18, 66, rw, wa)
	ry := anchoredResizeY(220, 66, rh)
	if rx+rw != 1440-18 || ry != 220+(66-38)/2 {
		t.Fatalf("expected right-edge locked X (%d+%d=%d) and center-locked Y (%d), got (%d,%d)", rx, rw, rx+rw, 220+(66-38)/2, rx, ry)
	}

	// Running capsule orb (active=true) performs 0.80x Rubik 90° slice rotation across frames.
	runTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, rw, rh, ui.TesterOptions{Dark: true, Now: now})
	runTT.SetScale(2)
	ctrl.OrbPhase = 0.25
	runTT.Frame()
	runImgA := runTT.Image()
	ctrl.OrbPhase = 0.85
	runTT.Frame()
	runImgB := runTT.Image()
	if rgbaEqual(runImgA, runImgB) {
		t.Fatal("expected running capsule Rubik dot-sphere (active=true) to twist slices across OrbPhase")
	}

	// Optional 2x Retina composite visual proof renders when ONEDROP_RENDER_DIR is set.
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		saveImg := func(name string, img *image.RGBA) {
			if f, err := os.Create(filepath.Join(outDir, name)); err == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
			}
		}
		renderComposite := func(name string, c2 *Controller, sphereX, sphereY float32, at time.Time) {
			st := ui.NewTesterWith(func(c *ui.Context) {
				ui.Box(c).Size(EdgeArcOverlayWidth, EdgeArcOverlayHeight).Background(ui.Hex("#090a0e")).Children(func() {
					RenderEdgeQuickArc(c, c2)
					ui.Box(c).Absolute().Left(sphereX-33).Top(sphereY-33).Size(66, 66).Children(func() {
						RenderEdgeStrip(c, c2)
					})
				})
			}, EdgeArcOverlayWidth, EdgeArcOverlayHeight, ui.TesterOptions{Dark: true, Now: at})
			st.SetScale(2)
			if c2.EdgeHovering {
				st.Move(sphereX, sphereY+12)
				st.Advance(220 * time.Millisecond)
			}
			st.Frame()
			saveImg(name, st.Image())
		}

		cIdle := NewController(Callbacks{})
		cIdle.Drops = ctrl.Drops
		tIdle := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(110, 110).Padding(22).Background(ui.Hex("#090a0e")).Children(func() {
				RenderEdgeStrip(c, cIdle)
			})
		}, 110, 110, ui.TesterOptions{Dark: true, Now: now})
		tIdle.SetScale(2)
		tIdle.Frame()
		saveImg("form_a_native_idle_sphere_2x.png", tIdle.Image())

		cSettled := NewController(Callbacks{})
		cSettled.Drops = ctrl.Drops
		cSettled.EdgeHovering = true
		cSettled.EdgeArcOpen = true
		cSettled.EdgeArcHold = true
		cSettled.EdgeArcBloom = 1.0
		cSettled.EdgeArcAim = float32(math.Pi * 0.5)
		cSettled.EdgeArcAimInit = true
		cSettled.EdgeArcLocalX = float32(EdgeArcOverlayWidth) * 0.5
		cSettled.EdgeArcLocalY = 62
		renderComposite("form_a_native_hover_arc_settled_2x.png", cSettled, cSettled.EdgeArcLocalX, cSettled.EdgeArcLocalY, now)

		cSliding := NewController(Callbacks{})
		cSliding.Drops = ctrl.Drops
		cSliding.EdgeHovering = true
		cSliding.EdgeArcOpen = true
		cSliding.EdgeArcHold = true
		cSliding.EdgeArcBloom = 1.0
		cSliding.EdgeArcSlideGlow = 1.0
		cSliding.EdgeArcAim = float32(math.Pi * 0.5)
		cSliding.EdgeArcAimInit = true
		cSliding.EdgeArcWheelIdx = 1.42
		cSliding.EdgeArcWheelVel = 0.14
		cSliding.EdgeArcLastWheelAt = now.Add(time.Second)
		cSliding.EdgeArcLastSlideAt = now.Add(time.Second)
		cSliding.EdgeArcLocalX = float32(EdgeArcOverlayWidth) * 0.5
		cSliding.EdgeArcLocalY = 62
		renderComposite("form_a_native_hover_arc_sliding_2x.png", cSliding, cSliding.EdgeArcLocalX, cSliding.EdgeArcLocalY, now)

		cRight := NewController(Callbacks{})
		cRight.Drops = ctrl.Drops
		cRight.EdgeHovering = true
		cRight.EdgeArcOpen = true
		cRight.EdgeArcHold = true
		cRight.EdgeArcBloom = 1.0
		cRight.EdgeArcAim = float32(math.Pi)
		cRight.EdgeArcAimInit = true
		cRight.EdgeArcLocalX = float32(EdgeArcOverlayWidth) - 46
		cRight.EdgeArcLocalY = float32(EdgeArcOverlayHeight) * 0.5
		renderComposite("form_a_native_right_docked_arc_2x.png", cRight, cRight.EdgeArcLocalX, cRight.EdgeArcLocalY, now)

		tRun := ui.NewTesterWith(func(c *ui.Context) {
			ui.Box(c).Size(float32(rw+28), float32(rh+28)).Padding(14).Background(ui.Hex("#090a0e")).Children(func() {
				RenderEdgeStrip(c, ctrl)
			})
		}, rw+28, rh+28, ui.TesterOptions{Dark: true, Now: now.Add(1400 * time.Millisecond)})
		tRun.SetScale(2)
		ctrl.OrbPhase = 0.62
		tRun.Frame()
		saveImg("form_a_native_running_capsule_2x.png", tRun.Image())
	}
}

func rgbaEqual(a, b *image.RGBA) bool {
	if a == nil || b == nil || a.Rect != b.Rect || len(a.Pix) != len(b.Pix) {
		return false
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return false
		}
	}
	return true
}

func TestEdgeSphereDragFromParticleOrbAndZeroIdleBoardFrames(t *testing.T) {
	now := time.Date(2026, 12, 14, 8, 10, 0, 0, time.Local)
	clipboardTriggered := 0
	posSaves := 0
	cfgRebuilds := 0
	ctrl := NewController(Callbacks{
		OnCollapsedClipboard: func() { clipboardTriggered++ },
		OnWindowPosChange:    func(UserConfig) { posSaves++ },
		OnConfigChange:       func(UserConfig) { cfgRebuilds++ },
	})
	ctrl.Drops = seedTestDrops(t)
	ctrl.DockPos = &WindowPos{X: 1000, Y: 200}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, EdgeSphereSize, EdgeSphereSize, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	// 1. Pressing directly on the 28x28 particle dot-sphere (33, 22) and dragging moves DockPos without opening Board!
	tt.Press(33, 22)
	tt.Move(65, 48)
	tt.Frame()
	if !ctrl.EdgeDragging {
		t.Fatal("expected EdgeDragging=true while dragging from particle dot-sphere")
	}
	tt.Release(65, 48)
	tt.Frame()
	if ctrl.BoardOpen {
		t.Fatal("dragging from particle dot-sphere must not accidentally trigger OpenBoard")
	}
	if ctrl.DockPos.X != 1032 || ctrl.DockPos.Y != 226 {
		t.Fatalf("expected DockPos moved to (1032, 226), got (%d, %d)", ctrl.DockPos.X, ctrl.DockPos.Y)
	}
	if posSaves == 0 || cfgRebuilds != 0 {
		t.Fatalf("expected lightweight OnWindowPosChange (%d) without OnConfigChange runner rebuilds (%d)", posSaves, cfgRebuilds)
	}

	// 2. Pressing directly on the lower [粘贴] drum (33, 47) and dragging moves DockPos without firing clipboard!
	tt.Press(33, 47)
	tt.Move(13, 37)
	tt.Frame()
	tt.Release(13, 37)
	tt.Frame()
	if clipboardTriggered != 0 {
		t.Fatalf("dragging from lower drum must not fire clipboard action, got %d", clipboardTriggered)
	}
	if ctrl.DockPos.X != 1012 || ctrl.DockPos.Y != 216 {
		t.Fatalf("expected DockPos moved to (1012, 216), got (%d, %d)", ctrl.DockPos.X, ctrl.DockPos.Y)
	}

	// 3. Pressing on the bare obsidian rim (6, 33) drags immediately at >= 1px slop, and double-click opens Board!
	tt.Press(6, 33)
	tt.Move(26, 43)
	tt.Frame()
	tt.Release(26, 43)
	tt.Frame()
	if ctrl.DockPos.X != 1032 || ctrl.DockPos.Y != 226 || ctrl.BoardOpen {
		t.Fatalf("expected bare rim drag to move DockPos to (1032, 226) without opening Board, got (%d, %d) open=%v", ctrl.DockPos.X, ctrl.DockPos.Y, ctrl.BoardOpen)
	}

	// 4. Clean single-clicks (< 2.5px movement) still fire clipboard and expand Board as expected!
	if err := tt.Click("收起态一键剪贴板"); err != nil {
		t.Fatalf("click clipboard drum failed: %v", err)
	}
	if clipboardTriggered != 1 {
		t.Fatalf("expected clean click on drum to trigger clipboard once, got %d", clipboardTriggered)
	}
	if err := tt.Click("展开面板"); err != nil {
		t.Fatalf("click particle orb to expand board failed: %v", err)
	}
	if !ctrl.BoardOpen {
		t.Fatal("expected clean click on particle orb to open Logic Board")
	}

	// 5. Bare rim double-click also expands Logic Board!
	ctrl.CloseBoard()
	tt.Frame()
	tt.ClickAt(6, 33)
	tt.ClickAt(6, 33)
	tt.Frame()
	if !ctrl.BoardOpen {
		t.Fatal("expected double-click on bare obsidian rim to open Logic Board")
	}

	// 4. Expanded Logic Board when idle schedules ZERO continuous 16ms frames (so window drag stays 120Hz smooth).
	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	boardTT.Frame()
	if boardTT.FramePending() {
		t.Fatal("expected FramePending()=false on idle expanded Logic Board so dragging window never drops frames")
	}
}

func BenchmarkRenderLogicBoardOverviewWithLogs(b *testing.B) {
	dir := b.TempDir()
	if _, err := drop.SeedBuiltins(dir); err != nil {
		b.Fatal(err)
	}
	drops, _ := drop.LoadAll(dir)
	logsDir := b.TempDir()
	now := time.Now()
	for i, d := range drops {
		logPath := filepath.Join(logsDir, fmt.Sprintf("20261214-0413%02d-%s-a1b2c3d4.md", i, d.ID))
		body := fmt.Sprintf("# OneDrop Run Log: %s (%s)\n\n- Time: 2026-12-14T04:13:03+08:00\n- Status: **PASS**\n- Headline: %s ok\n\n## Summary\n- item 1\n- item 2\n\n## Output Content\n```\n%s\n```\n",
			d.Title, d.ID, d.Title, strings.Repeat("log line payload\n", 200))
		if err := os.WriteFile(logPath, []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}

	ctrl := NewController(Callbacks{})
	ctrl.Drops = drops
	ctrl.RecentLogs = runner.ListRunLogs(logsDir, 40)
	ctrl.SetRunHistory(runner.ListRunHistory(logsDir, 40))
	ctrl.BoardOpen = true

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.SetScale(2)
	tt.Frame()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctrl.PanX = float32(i % 24)
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
}

func alphaOverComposite(dst *image.RGBA, src *image.RGBA, dstOffX, dstOffY int) {
	if dst == nil || src == nil {
		return
	}
	sb := src.Bounds()
	db := dst.Bounds()
	for sy := sb.Min.Y; sy < sb.Max.Y; sy++ {
		dy := dstOffY + (sy - sb.Min.Y)
		if dy < db.Min.Y || dy >= db.Max.Y {
			continue
		}
		for sx := sb.Min.X; sx < sb.Max.X; sx++ {
			dx := dstOffX + (sx - sb.Min.X)
			if dx < db.Min.X || dx >= db.Max.X {
				continue
			}
			si := src.PixOffset(sx, sy)
			sa := uint32(src.Pix[si+3])
			if sa == 0 {
				continue
			}
			sr, sg, sbCol := uint32(src.Pix[si]), uint32(src.Pix[si+1]), uint32(src.Pix[si+2])
			di := dst.PixOffset(dx, dy)
			inv := 255 - sa
			dr, dg, dbC, da := uint32(dst.Pix[di]), uint32(dst.Pix[di+1]), uint32(dst.Pix[di+2]), uint32(dst.Pix[di+3])
			// Premultiplied alpha-over compositing (MyGo Tester.Image returns premultiplied RGBA).
			outR := sr + (dr*inv+127)/255
			outG := sg + (dg*inv+127)/255
			outB := sbCol + (dbC*inv+127)/255
			outA := sa + (da*inv+127)/255
			if outR > 255 {
				outR = 255
			}
			if outG > 255 {
				outG = 255
			}
			if outB > 255 {
				outB = 255
			}
			if outA > 255 {
				outA = 255
			}
			dst.Pix[di] = uint8(outR)
			dst.Pix[di+1] = uint8(outG)
			dst.Pix[di+2] = uint8(outB)
			dst.Pix[di+3] = uint8(outA)
		}
	}
}

func fillSolidBand(img *image.RGBA, y0, y1 int, r, g, b uint8) {
	bnds := img.Bounds()
	if y0 < bnds.Min.Y {
		y0 = bnds.Min.Y
	}
	if y1 > bnds.Max.Y {
		y1 = bnds.Max.Y
	}
	for y := y0; y < y1; y++ {
		for x := bnds.Min.X; x < bnds.Max.X; x++ {
			i := img.PixOffset(x, y)
			img.Pix[i] = r
			img.Pix[i+1] = g
			img.Pix[i+2] = b
			img.Pix[i+3] = 255
		}
	}
}

func TestFormA1To1SpecUnclippedShadowAndUnstuckHoverAfterDrag(t *testing.T) {
	now := time.Date(2026, 12, 14, 8, 35, 0, 0, time.Local)
	liveCurOK := false
	var liveCurX, liveCurY float32

	ctrl := NewController(Callbacks{
		LiveEdgeCursor: func() (float32, float32, bool) {
			if !liveCurOK {
				return 0, 0, false
			}
			return liveCurX, liveCurY, true
		},
	})
	ctrl.Drops = seedTestDrops(t)
	ctrl.DockPos = &WindowPos{X: 600, Y: 180}

	winW, winH := EdgeWindowDimensionsForState(0, 0, 0, false)
	if winW != EdgeSphereSize+EdgeShadowPad*2 || winH != EdgeSphereSize+EdgeShadowPad*2 {
		t.Fatalf("unexpected padded edge window size %dx%d", winW, winH)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, winW, winH, ui.TesterOptions{Dark: true, Now: now})
	tt.SetScale(2)
	tt.Frame()

	// 1. ZERO CLIPPED SHADOW BOX PROOF:
	// Every pixel along the 4 outer edges of the transparent NSPanel MUST have alpha == 0,
	// while soft circular shadow pixels immediately below the 66x66 sphere MUST have alpha > 0.
	idleImg := tt.Image()
	ib := idleImg.Bounds()
	for x := ib.Min.X; x < ib.Max.X; x++ {
		for _, y := range []int{ib.Min.Y, ib.Min.Y + 1, ib.Max.Y - 2, ib.Max.Y - 1} {
			if a := idleImg.Pix[idleImg.PixOffset(x, y)+3]; a != 0 {
				t.Fatalf("shadow clipped at horizontal window edge (%d,%d): alpha=%d (want 0)", x, y, a)
			}
		}
	}
	for y := ib.Min.Y; y < ib.Max.Y; y++ {
		for _, x := range []int{ib.Min.X, ib.Min.X + 1, ib.Max.X - 2, ib.Max.X - 1} {
			if a := idleImg.Pix[idleImg.PixOffset(x, y)+3]; a != 0 {
				t.Fatalf("shadow clipped at vertical window edge (%d,%d): alpha=%d (want 0)", x, y, a)
			}
		}
	}
	// Just below the bottom rim of the 66x66 sphere: soft circular shadow present while outer window edges have alpha == 0!
	shadowSampleA := idleImg.Pix[idleImg.PixOffset(winW, (EdgeShadowPad+EdgeSphereSize+2)*2)+3]
	if shadowSampleA == 0 || shadowSampleA > 140 {
		t.Fatalf("expected soft unclipped circular drop shadow below sphere rim, got alpha=%d", shadowSampleA)
	}

	// 2. IDLE DEFAULT IS `OneDrop` (not `[📋 粘贴]`, not Star Arc open):
	if ctrl.EdgeHovering || ctrl.EdgeArcOpen || ctrl.EdgeArcBloom != 0 {
		t.Fatalf("expected calm idle state, got hover=%v arcOpen=%v bloom=%v", ctrl.EdgeHovering, ctrl.EdgeArcOpen, ctrl.EdgeArcBloom)
	}
	if regs := EdgeArcInputRegions(ctrl, now); regs != nil {
		t.Fatalf("expected strictly nil EdgeArcInputRegions when closed so global mouse monitor unregisters, got %#v", regs)
	}

	// 3. HOVER INSIDE 66x66 SPHERE -> flips to `[📋 粘贴]` and wakes Star Arc after 170ms dwell:
	liveCurOK = true
	liveCurX, liveCurY = 33, 33
	tt.Move(float32(EdgeShadowPad+33), float32(EdgeShadowPad+33))
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !ctrl.EdgeHovering || !ctrl.EdgeArcOpen {
		t.Fatalf("expected sphere hover + Star Arc open after 200ms dwell, hover=%v arcOpen=%v", ctrl.EdgeHovering, ctrl.EdgeArcOpen)
	}
	for step := 0; step < 18; step++ {
		tt.Advance(16 * time.Millisecond)
		ctrl.StepEdgeArc(now.Add(time.Duration(200+step*16)*time.Millisecond), float32(math.Pi*0.5))
	}
	tt.Frame()
	hoverSphereImg := tt.Image()
	if rgbaEqual(idleImg, hoverSphereImg) {
		t.Fatal("expected hovered sphere (`[📋 粘贴]`) to differ visually from idle `OneDrop` sphere")
	}

	// 4. POINTER MOVES DOWN ONTO STAR ARC (OUTSIDE 66x66 SPHERE):
	// Mother sphere MUST immediately roll `[📋 粘贴]` back to `OneDrop` (1:1 V22 spec), while Star Arc stays open!
	liveCurX, liveCurY = 33, 102 // 70px below sphere center = on C-slot pearl!
	ctrl.UpdateEdgeArcHover(true, 0, now.Add(520*time.Millisecond))
	for step := 0; step < 16; step++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if ctrl.EdgeHovering {
		t.Fatal("expected EdgeHovering=false when pointer moves outside 66x66 sphere onto Star Arc")
	}
	if !ctrl.EdgeArcOpen {
		t.Fatal("expected Star Arc to remain open while pointer hovers arc pearl")
	}
	arcBrowseSphereImg := tt.Image()
	if rgbaEqual(hoverSphereImg, arcBrowseSphereImg) {
		t.Fatal("expected mother sphere to roll `[📋 粘贴]` back to `OneDrop` when browsing Star Arc")
	}

	// 5. DRAG WHILE HOVER-EXPANDED, THEN POINTER LEAVES ("拖动之后，鼠标都不在上面了，还一直是hover展开态"):
	liveCurX, liveCurY = 33, 33
	ctrl.UpdateEdgeArcHover(false, -1, now.Add(800*time.Millisecond))
	tt.Move(float32(EdgeShadowPad+33), float32(EdgeShadowPad+33))
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if !ctrl.EdgeHovering || !ctrl.EdgeArcOpen {
		t.Fatalf("precondition: expected hover-expanded state before drag, hover=%v arcOpen=%v", ctrl.EdgeHovering, ctrl.EdgeArcOpen)
	}

	tt.Press(float32(EdgeShadowPad+33), float32(EdgeShadowPad+22))
	tt.Move(float32(EdgeShadowPad+75), float32(EdgeShadowPad+60))
	tt.Frame()
	if !ctrl.EdgeDragging || ctrl.EdgeHovering || ctrl.EdgeArcOpen || ctrl.EdgeArcBloom != 0 {
		t.Fatalf("expected Star Arc & hover immediately collapsed on drag start, dragging=%v hover=%v arcOpen=%v bloom=%v",
			ctrl.EdgeDragging, ctrl.EdgeHovering, ctrl.EdgeArcOpen, ctrl.EdgeArcBloom)
	}

	// User releases drag and cursor is NO LONGER over the sphere (even if AppKit didn't send PointerLeave!):
	liveCurX, liveCurY = -48, -36
	tt.Release(float32(EdgeShadowPad+75), float32(EdgeShadowPad+60))
	for step := 0; step < 16; step++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if ctrl.EdgeHovering || ctrl.EdgeArcOpen || ctrl.EdgeArcBloom != 0 {
		t.Fatalf("post-drag cursor outside sphere MUST NOT stay in hover-expanded state: hover=%v arcOpen=%v bloom=%v",
			ctrl.EdgeHovering, ctrl.EdgeArcOpen, ctrl.EdgeArcBloom)
	}
	postDragImg := tt.Image()
	if !rgbaEqual(idleImg, postDragImg) {
		t.Fatal("expected post-drag unhovered sphere pixels to match calm idle `OneDrop` sphere 1:1 (zero stuck `[📋 粘贴]`)")
	}

	// 6. Optional 2x Retina Dual-Backdrop (Light Webpage #EEF3FA/#FFFFFF & Dark #090A0E) Composite Visual Proofs:
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if err := os.MkdirAll(proofDir, 0o755); err != nil {
			t.Fatal(err)
		}
		ctrl.EdgeArcAim = float32(math.Pi * 0.5)
		ctrl.EdgeArcAimInit = true
		ctrl.EdgeArcOpen = true
		ctrl.EdgeArcHold = true
		ctrl.EdgeArcBloom = 1.0
		ctrl.EdgeArcLocalX = float32(EdgeArcOverlayWidth) * 0.5
		ctrl.EdgeArcLocalY = float32(EdgeArcOverlayHeight)*0.5 - 42

		arcTT := ui.NewTesterWith(func(c *ui.Context) {
			RenderEdgeQuickArc(c, ctrl)
		}, EdgeArcOverlayWidth, EdgeArcOverlayHeight, ui.TesterOptions{Dark: true, Now: now.Add(2 * time.Second)})
		arcTT.SetScale(2)
		arcTT.Frame()
		arcTT.Advance(200 * time.Millisecond)
		arcTT.Frame()
		arcImg := arcTT.Image()

		saveComposite := func(name string, light bool, sphereSrc *image.RGBA, withArc bool) {
			const cw, ch = 360 * 2, 260 * 2
			canvas := image.NewRGBA(image.Rect(0, 0, cw, ch))
			if light {
				// Exact light webpage banded backdrop matching user's screenshot (#EEF3FA + #FFFFFF band)!
				fillSolidBand(canvas, 0, 118, 234, 240, 249)
				fillSolidBand(canvas, 118, 396, 255, 255, 255)
				fillSolidBand(canvas, 396, ch, 234, 240, 249)
			} else {
				fillSolidBand(canvas, 0, ch, 9, 10, 14)
			}
			sphereCenterX, sphereCenterY := cw/2, 156
			if withArc {
				arcOffX := sphereCenterX - int(ctrl.EdgeArcLocalX*2)
				arcOffY := sphereCenterY - int(ctrl.EdgeArcLocalY*2)
				alphaOverComposite(canvas, arcImg, arcOffX, arcOffY)
			}
			sphOffX := sphereCenterX - winW
			sphOffY := sphereCenterY - winH
			alphaOverComposite(canvas, sphereSrc, sphOffX, sphOffY)

			f, err := os.Create(filepath.Join(proofDir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, canvas); err != nil {
				t.Fatal(err)
			}
		}

		saveComposite("proof_light_01_idle_onedrop_2x.png", true, idleImg, false)
		saveComposite("proof_light_02_hover_sphere_paste_2x.png", true, hoverSphereImg, true)
		saveComposite("proof_light_03_hover_arc_onedrop_2x.png", true, arcBrowseSphereImg, true)
		saveComposite("proof_dark_01_idle_onedrop_2x.png", false, idleImg, false)
		saveComposite("proof_dark_02_hover_sphere_paste_2x.png", false, hoverSphereImg, true)
		saveComposite("proof_dark_03_hover_arc_onedrop_2x.png", false, arcBrowseSphereImg, true)
	}
}

func TestEdgeArcAimCenteredAfterDraggingFromRightEdge(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 5, 0, 0, time.Local)
	wa := mygo.Rectangle{X: 0, Y: 28, Width: 1440, Height: 872}

	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)

	// 1. Parked at right edge (distRight = 51px): Star Arc aims cleanly leftward (~π).
	rightEdgeSX, rightEdgeSY := 1440-51, 320
	aimRight := EdgeArcAimAngle(float32(rightEdgeSX), float32(rightEdgeSY), wa)
	if math.Abs(float64(normArcAngle(aimRight-float32(math.Pi)))) > 0.02 {
		t.Fatalf("expected right-docked aim ~π (3.1416), got %.4f", aimRight)
	}
	ctrl.EdgeHovering = true
	ctrl.EdgeArcOpen = true
	ctrl.StepEdgeArc(now, aimRight)
	for i := 1; i <= 20; i++ {
		ctrl.StepEdgeArc(now.Add(time.Duration(i*16)*time.Millisecond), aimRight)
	}
	if ctrl.EdgeArcBloom < 0.98 {
		t.Fatalf("expected bloom ~1 at right edge, got %.3f", ctrl.EdgeArcBloom)
	}

	// 2. User drags sphere from right edge into the first open expandable zone (distRight = 96px >= 92px):
	// CloseEdgeArc runs on drag start, then user stops and hovers at (1344, 320).
	ctrl.EdgeHovering = false
	ctrl.CloseEdgeArc()
	openSX, openSY := 1440-96, 320
	aimOpen := EdgeArcAimAngle(float32(openSX), float32(openSY), wa)
	wantDown := float32(math.Pi * 0.5)
	if math.Abs(float64(normArcAngle(aimOpen-wantDown))) > 0.0005 {
		t.Fatalf("expected exact straight-down +π/2 (%.4f) as soon as dragged >=92px from right edge, got %.4f", wantDown, aimOpen)
	}

	// Simulate app opening Star Arc at the new position: first frame must snap 1:1 to +π/2 with zero residual leftward tilt!
	tOpen := now.Add(500 * time.Millisecond)
	ctrl.EdgeHovering = true
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcAimTarget = aimOpen
	ctrl.StepEdgeArc(tOpen, aimOpen)
	if math.Abs(float64(normArcAngle(ctrl.EdgeArcAim-wantDown))) > 0.0005 {
		t.Fatalf("expected zero residual tilt from previous right-edge aim, got EdgeArcAim=%.4f (want %.4f)", ctrl.EdgeArcAim, wantDown)
	}
	for i := 1; i <= 24; i++ {
		tTick := tOpen.Add(time.Duration(i*16) * time.Millisecond)
		ctrl.stepEdgeArcLifecycle(tTick)
		ctrl.StepEdgeArc(tTick, aimOpen)
	}

	// 3. Even near right-clamped overlay window (wx clamped to 1440-304 = 1136 -> lx = 1344 - 1136 = 208),
	// the C-slot zenith pearl MUST sit on the exact vertical centerline X == lx of the mother sphere!
	wx, wy, lx, ly := EdgeArcOverlayPlacement(openSX, openSY, ctrl.EdgeArcAim, wa)
	if wx+EdgeArcOverlayWidth > wa.X+wa.Width || wy+EdgeArcOverlayHeight > wa.Y+wa.Height {
		t.Fatalf("overlay (%d,%d)+(%d,%d) exceeded work area %+v", wx, wy, EdgeArcOverlayWidth, EdgeArcOverlayHeight, wa)
	}
	ctrl.EdgeArcLocalX, ctrl.EdgeArcLocalY = lx, ly
	_, _, _, _, zenithIdx, _, slots := computeEdgeArcSlots(ctrl, lx, ly, ctrl.EdgeArcBloom, false)
	foundZenith := false
	for _, sl := range slots {
		if sl.Idx == zenithIdx {
			foundZenith = true
			if math.Abs(float64(sl.X-lx)) > 0.02 {
				t.Fatalf("C-slot pearl X=%.2f misaligned with mother sphere centerline lx=%.2f", sl.X, lx)
			}
			if math.Abs(float64(sl.Y-(ly+EdgeArcZenithDist))) > 0.5 {
				t.Fatalf("C-slot pearl Y=%.2f misaligned with expected ly+70=%.2f", sl.Y, ly+EdgeArcZenithDist)
			}
		}
		if sl.X-sl.Diam*0.5 < 0 || sl.X+sl.Diam*0.5 > float32(EdgeArcOverlayWidth) {
			t.Fatalf("pearl %d X=%.1f clipped by overlay width %d", sl.Idx, sl.X, EdgeArcOverlayWidth)
		}
	}
	if !foundZenith {
		t.Fatal("expected zenith pearl in computed Star Arc slots")
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		ctrl.EdgeArcHold = true
		winW, winH := EdgeWindowDimensionsForState(0, 0, 0, false)
		sphTT := ui.NewTesterWith(func(c *ui.Context) {
			RenderEdgeStrip(c, ctrl)
		}, winW, winH, ui.TesterOptions{Dark: true, Now: tOpen.Add(time.Second)})
		sphTT.SetScale(2)
		sphTT.Move(float32(EdgeShadowPad+33), float32(EdgeShadowPad+33))
		sphTT.Advance(220 * time.Millisecond)
		sphTT.Frame()

		arcTT := ui.NewTesterWith(func(c *ui.Context) {
			RenderEdgeQuickArc(c, ctrl)
		}, EdgeArcOverlayWidth, EdgeArcOverlayHeight, ui.TesterOptions{Dark: true, Now: tOpen.Add(time.Second)})
		arcTT.SetScale(2)
		arcTT.Frame()
		arcTT.Advance(200 * time.Millisecond)
		arcTT.Frame()

		const cw, ch = 360 * 2, 260 * 2
		canvas := image.NewRGBA(image.Rect(0, 0, cw, ch))
		fillSolidBand(canvas, 0, ch, 9, 10, 14)
		// Place sphere at 96px from right edge of canvas (`cw - 96*2 = 528`) to prove exact centerline alignment near edge!
		scx, scy := cw-96*2, 148
		alphaOverComposite(canvas, arcTT.Image(), scx-int(lx*2), scy-int(ly*2))
		alphaOverComposite(canvas, sphTT.Image(), scx-winW, scy-winH)
		f, err := os.Create(filepath.Join(proofDir, "proof_dragged_from_right_edge_96px_2x.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, canvas); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPendingDispatchReturnsToHomeOverviewAllPaths(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 30, 0, 0, time.Local)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	if len(ctrl.Drops) == 0 {
		t.Fatal("expected seeded drops")
	}
	targetID := ctrl.Drops[0].ID

	enterDispatchFromFocus := func() {
		ctrl.OpenNodeFocus(targetID)
		ctrl.FocusCardExpanded = true
		in := drop.ClassifyInput(nil, "解决 web-chat feat/conflict", "suggestion")
		ctrl.openPendingConfirmation(in, []string{targetID}, [][]string{{targetID}}, nil, "建议继续排查：解决 web-chat qa 冲突", false, now)
		if ctrl.PendingDispatch == nil || !ctrl.BoardOpen {
			t.Fatal("expected PendingDispatch active with BoardOpen=true")
		}
	}

	assertReturnedToHomeOverview := func(label string) {
		t.Helper()
		if ctrl.PendingDispatch != nil {
			t.Fatalf("%s: expected PendingDispatch == nil, got %+v", label, ctrl.PendingDispatch)
		}
		if ctrl.StagedInput != nil {
			t.Fatalf("%s: expected StagedInput == nil, got %+v", label, ctrl.StagedInput)
		}
		if !ctrl.BoardOpen {
			t.Fatalf("%s: expected BoardOpen == true on Home Overview", label)
		}
		if ctrl.BoardViewMode != "overview" {
			t.Fatalf("%s: expected BoardViewMode == \"overview\", got %q", label, ctrl.BoardViewMode)
		}
		if ctrl.FocusCardExpanded {
			t.Fatalf("%s: expected FocusCardExpanded == false", label)
		}
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})

	// Path 1: Top-left header "< 返回全览" button returns straight to Overview Home Page.
	enterDispatchFromFocus()
	tt.Frame()
	if !tt.HasText("待确认调度方案") || !tt.HasText("返回全览") {
		t.Fatalf("expected header to render 返回全览 next to 待确认调度方案, texts=%v", tt.Texts())
	}
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		proofTT := ui.NewTesterWith(func(c *ui.Context) {
			RenderLogicBoard(c, ctrl)
		}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
		proofTT.SetScale(2)
		proofTT.Frame()
		f, err := os.Create(filepath.Join(proofDir, "proof_dispatch_confirm_back_to_home_2x.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, proofTT.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}
	if err := tt.Click("返回全览"); err != nil {
		t.Fatalf("click 返回全览 failed: %v", err)
	}
	assertReturnedToHomeOverview("header 返回全览")

	// Path 2: Clicking top-left "OneDrop" brand wordmark returns straight to Overview Home Page.
	enterDispatchFromFocus()
	tt.Frame()
	if err := tt.Click("返回首页"); err != nil {
		t.Fatalf("click OneDrop wordmark (返回首页) failed: %v", err)
	}
	assertReturnedToHomeOverview("header OneDrop wordmark")

	// Path 3: Right panel "取消" button returns straight to Overview Home Page (not stranded in Focus).
	enterDispatchFromFocus()
	tt.Frame()
	if err := tt.Click("取消本次调度"); err != nil {
		t.Fatalf("click 取消本次调度 failed: %v", err)
	}
	assertReturnedToHomeOverview("right panel 取消")

	// Path 4: Left column "清除暂存" button returns straight to Overview Home Page.
	enterDispatchFromFocus()
	tt.Frame()
	if err := tt.Click("清除暂存输入"); err != nil {
		t.Fatalf("click 清除暂存输入 failed: %v", err)
	}
	assertReturnedToHomeOverview("left column 清除暂存")

	// Path 5: Pressing Escape key cancels PendingDispatch and returns to Overview Home Page without closing boardWin.
	enterDispatchFromFocus()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	assertReturnedToHomeOverview("Escape key")

	// Path 6: Closing board via traffic light ("收起面板") while in PendingDispatch and reopening via OpenBoard()
	// lands cleanly on Overview Home Page instead of re-trapping user in stale PendingDispatch.
	enterDispatchFromFocus()
	tt.Frame()
	if err := tt.Click("收起面板"); err != nil {
		t.Fatalf("click 收起面板 failed: %v", err)
	}
	if ctrl.BoardOpen {
		t.Fatal("expected BoardOpen == false after clicking traffic light close")
	}
	ctrl.OpenBoard()
	tt.Frame()
	assertReturnedToHomeOverview("CloseBoard -> OpenBoard")
	if tt.HasText("待确认调度方案") {
		t.Fatal("reopened board must show Home Overview, not stale 待确认调度方案")
	}
}

func TestV22FocusResultCardTypographyAndSurfaceParity(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 8, 0, 0, time.Local)

	// 1. Smart mono selector: pure tokens get SF Mono; Chinese, mixed prose, or multi-word titles keep SF Pro + PingFang SC.
	if !isPureMonoToken("10:08 · 6/6 ▾") || !isPureMonoToken("2207620952121") || !isPureMonoToken("2026-08-04") || !isPureMonoToken("v5") || !isPureMonoToken("PASS 2/2") || !isPureMonoToken("PASS") {
		t.Fatal("expected pure numeric/timestamp/version/status tokens to qualify for SF Mono")
	}
	if isPureMonoToken("v5 · 2 条未完成") || isPureMonoToken("Alice Chen") || isPureMonoToken("知识库页面 (Doc, PAGE)") || isPureMonoToken("2026-12-13 (张三)") || isPureMonoToken("TODO List") || isPureMonoToken("Claude") {
		t.Fatal("expected Chinese, mixed CJK+Latin, or proportional brand/title text to remain in SF Pro + PingFang SC")
	}

	var copied string
	var rerunID string
	ctrl := NewController(Callbacks{
		OnCopy: func(s string) { copied = s },
		OnRunPlan: func(plan *drop.Plan) {
			if len(plan.EntryIDs) > 0 {
				rerunID = plan.EntryIDs[0]
			}
		},
	})

	docDrop := &drop.Drop{
		ID:          "doc-glance",
		Title:       "文档速览",
		Description: "读取 知识库文档链接并输出结构化速览卡片",
		Engine:      "claude",
		Match:       drop.MatchRule{Kinds: []string{"url"}, URLRegex: `https://docs\.`},
		Sticky:      drop.StickySpec{DefaultTier: TierStandard},
	}
	ctrl.Drops = append([]*drop.Drop{docDrop}, seedTestDrops(t)...)

	res := &runner.DropResult{
		Passed:   true,
		Status:   "pass",
		Metric:   "v5 · 2 条未完成",
		Headline: "待办页：仅两条未完成项——开始总结、同步消息",
		Content:  "### 《TODO List》全文摘录\n- [ ] 开始总结\n- [ ] 同步消息\n- [x] 已完成归档",
		Blocks: []runner.CardBlock{
			{
				Type:  "callout",
				Tone:  "blue",
				Title: "《TODO List》速览",
				Text:  "该页为知识库中的 待办清单页，正文仅两条未勾选待办：开始总结、同步消息。",
			},
			{
				Type: "kv",
				Items: []runner.KVItem{
					{Key: "标题", Value: "TODO List", Copy: true},
					{Key: "类型", Value: "知识库页面 (Doc, PAGE)"},
					{Key: "所属知识库", Value: "2207620952121", Copy: true},
					{Key: "创建人", Value: "Alice Chen"},
					{Key: "创建时间", Value: "2026-08-04"},
					{Key: "最后编辑/发布", Value: "2026-12-13 (Alice)"},
					{Key: "当前版本", Value: "v5"},
				},
			},
		},
	}
	ctrl.NodeStates[docDrop.ID] = &NodeLiveState{
		DropID:    docDrop.ID,
		Status:    runner.StatusPass,
		StartedAt: now.Add(-4 * time.Second),
		Elapsed:   4 * time.Second,
		Result:    res,
		LogPath:   "/tmp/doc.log",
	}
	var histLogs []runner.RunHistoryRecord
	for i := 0; i < 6; i++ {
		histLogs = append(histLogs, runner.RunHistoryRecord{
			DropID:   docDrop.ID,
			Title:    docDrop.Title,
			Time:     now.Add(-time.Duration(i*15) * time.Minute),
			Passed:   true,
			Status:   "pass",
			Metric:   res.Metric,
			Headline: res.Headline,
			Content:  res.Content,
			Blocks:   res.Blocks,
			LogPath:  "/tmp/doc.log",
		})
	}
	ctrl.SetRunHistory(histLogs)

	ctrl.OpenNodeFocus(docDrop.ID)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	// Verify noisy "N 组视图" debug label is gone while all card data & controls remain intact.
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "组视图") {
			t.Fatalf("unexpected internal block-count debug text %q on ResultCard", txt)
		}
	}
	if !tt.HasText("待办页：仅两条未完成项——开始总结、同步消息") || !tt.HasText("《TODO List》速览") || !tt.HasText("Alice Chen") {
		t.Fatalf("expected full doc focus card content intact, got %v", tt.Texts())
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		focusProof := ui.NewTesterWith(func(c *ui.Context) {
			RenderLogicBoard(c, ctrl)
		}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
		focusProof.SetScale(2)
		focusProof.Frame()
		f, err := os.Create(filepath.Join(proofDir, "proof_v22_focus_doc_2x.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, focusProof.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()

		homeCtrl := NewController(Callbacks{})
		homeCtrl.Drops = ctrl.Drops
		homeCtrl.NodeStates = ctrl.NodeStates
		homeCtrl.SetRunHistory(histLogs)
		homeCtrl.OpenBoard()
		homeProof := ui.NewTesterWith(func(c *ui.Context) {
			RenderLogicBoard(c, homeCtrl)
		}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
		homeProof.SetScale(2)
		homeProof.Frame()
		hf, err := os.Create(filepath.Join(proofDir, "proof_v22_home_overview_2x.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(hf, homeProof.Image()); err != nil {
			_ = hf.Close()
			t.Fatal(err)
		}
		_ = hf.Close()
	}

	// Verify all existing interactive capabilities still work without regression:
	// KV field copy, 汇总 | 详情 tab switch, footer copy, pin to desktop, expand/collapse, and manual rerun.
	if err := tt.Click("复制字段:所属知识库"); err != nil {
		t.Fatalf("click KV copy failed: %v", err)
	}
	if copied != "2207620952121" {
		t.Fatalf("expected KV copy 2207620952121, got %q", copied)
	}
	if err := tt.Click("结果视图:详情"); err != nil {
		t.Fatalf("switch to 详情 failed: %v", err)
	}
	if !tt.HasText("《TODO List》全文摘录") {
		t.Fatalf("expected markdown detail content after switching tab, got %v", tt.Texts())
	}
	if err := tt.Click("结果视图:汇总"); err != nil {
		t.Fatalf("switch back to 汇总 failed: %v", err)
	}
	if err := tt.Click("复制完整结果"); err != nil {
		t.Fatalf("click footer copy failed: %v", err)
	}
	if !strings.Contains(copied, "全文摘录") {
		t.Fatalf("expected full content copied, got %q", copied)
	}
	if err := tt.Click("钉到桌面"); err != nil {
		t.Fatalf("click 钉到桌面 failed: %v", err)
	}
	if len(ctrl.Stickies) != 1 {
		t.Fatalf("expected 1 pinned sticky note, got %d", len(ctrl.Stickies))
	}
	if err := tt.Click("全宽展开查看"); err != nil {
		t.Fatalf("click 全宽展开查看 failed: %v", err)
	}
	if !ctrl.FocusCardExpanded {
		t.Fatal("expected FocusCardExpanded == true")
	}
	tt.Key(0, ui.KeyEscape)
	if ctrl.FocusCardExpanded {
		t.Fatal("expected Escape to collapse expanded Focus card")
	}
	if err := tt.Click("重新运行"); err != nil {
		t.Fatalf("click 启动 (重新运行) failed: %v", err)
	}
	if rerunID != docDrop.ID {
		t.Fatalf("expected manual rerun of %q, got %q", docDrop.ID, rerunID)
	}
}

func TestEditNodeModelPingPassFailVendorFallbackAndStaleGuard(t *testing.T) {
	now := time.Date(2026, 12, 14, 11, 5, 0, 0, time.Local)
	type pingCall struct {
		slot, agent, model string
		reqID              uint64
	}
	var calls []pingCall
	ctrl := NewController(Callbacks{
		OnTestModel: func(slot, agentID, model string, reqID uint64) {
			calls = append(calls, pingCall{slot: slot, agent: agentID, model: model, reqID: reqID})
		},
	})
	ctrl.DefaultAgent = "claude"
	ctrl.Model = "claude-sonnet-4"

	docDrop := &drop.Drop{
		ID:     "doc-glance",
		Title:  "文档速览",
		Engine: "claude",
		Model:  "",
	}
	ctrl.Drops = append([]*drop.Drop{docDrop}, seedTestDrops(t)...)
	ctrl.OpenEditNode(docDrop.ID)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	if !tt.HasText("测试连通") {
		t.Fatalf("expected 测试连通 button in Edit Node view, texts=%v", tt.Texts())
	}

	// 1. Trigger connectivity probe on node (same vendor as DefaultAgent -> inherits global Model when node Model is empty).
	if err := tt.Click("测试节点模型"); err != nil {
		t.Fatalf("click 测试节点模型 failed: %v", err)
	}
	if len(calls) != 1 || calls[0].slot != ModelPingSlotEditNode || calls[0].agent != "claude" || calls[0].model != "claude-sonnet-4" {
		t.Fatalf("unexpected edit-node ping call: %+v", calls)
	}
	tt.Frame()
	if !tt.HasText("测试中…") {
		t.Fatalf("expected 测试中… while node model ping in flight, texts=%v", tt.Texts())
	}

	ctrl.ApplyModelPingResult(ModelPingSlotEditNode, calls[0].reqID, runner.ModelPingResult{
		Agent:   "claude",
		Model:   "claude-sonnet-4",
		Reply:   "我是 Claude Sonnet 4.5（节点连通正常）",
		Elapsed: 860 * time.Millisecond,
		OK:      true,
	}, now.Add(time.Second))
	tt.Frame()
	if !tt.HasText("✓ 通路 · 860ms") || !tt.HasText("我是 Claude Sonnet 4.5（节点连通正常）") || !tt.HasText("改写此节点") {
		t.Fatalf("expected pass verdict strip without clipping bottom card, texts=%v", tt.Texts())
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		proofTT := ui.NewTesterWith(func(c *ui.Context) {
			RenderLogicBoard(c, ctrl)
		}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
		proofTT.SetScale(2)
		proofTT.Frame()
		f, err := os.Create(filepath.Join(proofDir, "proof_edit_node_model_ping_2x.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, proofTT.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}

	// 2. Switching engine clears stale ping badge and avoids leaking Claude's global model into ChatGPT/Codex.
	if err := tt.Click("节点引擎:" + AgentDisplayName("codex")); err != nil {
		t.Fatalf("click codex engine pill failed: %v", err)
	}
	if ctrl.ModelPings[ModelPingSlotEditNode] != nil {
		t.Fatal("expected switching node engine to clear stale edit-node ping badge")
	}
	tt.Frame()
	if err := tt.Click("测试节点模型"); err != nil {
		t.Fatalf("click 测试节点模型 for codex failed: %v", err)
	}
	if len(calls) != 2 || calls[1].agent != "codex" || calls[1].model != "" {
		t.Fatalf("expected codex with empty CLI default model (not claude-sonnet-4), got %+v", calls)
	}
	ctrl.ApplyModelPingResult(ModelPingSlotEditNode, calls[1].reqID, runner.ModelPingResult{
		Agent:   "codex",
		Elapsed: 420 * time.Millisecond,
		OK:      false,
		ErrText: "codex CLI not signed in",
	}, now.Add(2*time.Second))
	tt.Frame()
	if !tt.HasText("✗ 不通 · 420ms") || !tt.HasText("codex CLI not signed in") {
		t.Fatalf("expected fail verdict & error reason, texts=%v", tt.Texts())
	}

	// 3. Selecting local 0-Token shell engine reports instant local readiness without spawning an LLM CLI.
	if err := tt.Click("节点引擎:" + AgentDisplayName("shell")); err != nil {
		t.Fatalf("click shell engine pill failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("测试节点模型"); err != nil {
		t.Fatalf("click 测试节点模型 for shell failed: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected 0 external CLI ping calls for shell engine, got %d", len(calls))
	}
	tt.Frame()
	if !tt.HasText("本地 Shell 脚本引擎就绪（无需远程模型）") {
		t.Fatalf("expected instant shell readiness status, texts=%v", tt.Texts())
	}
}

func TestWideSplitStickyNoOverlapAndWarnHandoff(t *testing.T) {
	now := time.Date(2026, 12, 14, 11, 13, 0, 0, time.Local)

	// 1. Wide 2-column doc sticky note: verify header/headline do not collide with left scroll,
	// right panel stays inside card bounds, and quiet 终端查看 icon triggers handoff.
	docDrop := &drop.Drop{
		ID:     "doc-summary",
		Title:  "文档速览",
		Engine: "claude",
	}
	wideNote := &StickyNote{
		ID:       "st-doc-wide",
		DropID:   docDrop.ID,
		Title:    "文档速览",
		Status:   "pass",
		Passed:   true,
		Metric:   "v5 · 2 条未完成",
		Headline: "待办页：仅两条未完成项——开始总结、同步消息",
		Content: "## TODO List — 文档速览\n\n" +
			"**一句话**：知识库待办页《TODO List》，仅两条未完成项：开始总结、同步消息。\n\n" +
			"### 基础信息\n" +
			"- 标题：TODO List\n" +
			"- 类型：知识库页面 (Doc / PAGE)\n" +
			"- 所属知识库：2207620952121\n" +
			"- 创建人：Alice Chen (2026-08-04)\n" +
			"- 最后编辑/发布：2026-12-13 (Alice)，当前版本 v5\n\n" +
			"### 正文要点\n" +
			"- 待办 1（未完成）：开始总结\n" +
			"- 待办 2（未完成）：同步消息\n" +
			"- 无其他正文内容。\n",
		Tier:      TierWide,
		ActiveTab: "summary",
		LogPath:   "/tmp/doc.md",
		Blocks: []runner.CardBlock{
			{
				Type:  "callout",
				Tone:  "blue",
				Title: "《TODO List》速览",
				Text:  "该页为知识库中的 待办清单页，正文仅两条未勾选待办：开始总结、同步消息。",
			},
			{
				Type: "kv",
				Items: []runner.KVItem{
					{Key: "标题", Value: "TODO List"},
					{Key: "类型", Value: "知识库页面 (Doc, PAGE)"},
					{Key: "所属知识库", Value: "2207620952121"},
					{Key: "创建人", Value: "Alice Chen"},
					{Key: "创建时间", Value: "2026-08-04"},
					{Key: "最后编辑/发布", Value: "2026-12-13 (Alice)"},
					{Key: "当前版本", Value: "v5"},
				},
			},
			{
				Type:  "checklist",
				Title: "核验清单",
				Checklist: []runner.ChecklistItem{
					{ID: "todo-1", Text: "开始总结", Checked: false},
					{ID: "todo-2", Text: "同步消息", Checked: false},
				},
			},
			{
				Type: "links",
				Links: []runner.LinkItem{
					{Label: "原链接", Value: "https://docs.example.com/knowledge/100020003", Kind: "url"},
				},
			},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	var handoffLog string
	ctrl := NewController(Callbacks{
		OnHandoff: func(_ *drop.Drop, lp string) { handoffLog = lp },
	})
	ctrl.Drops = []*drop.Drop{docDrop}
	ctrl.Stickies = []*StickyNote{wideNote}

	ww, wh := StickyDimensionsForNote(wideNote)
	wideTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, wideNote)
	}, ww, wh, ui.TesterOptions{Dark: true, Now: now})
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		wideTT.SetScale(2)
	}
	wideTT.Frame()

	hdrR, okHdr := wideTT.Find("文档速览")
	hlR, okHl := wideTT.Find("待办页：仅两条未完成项——开始总结、同步消息")
	calloutR, okCallout := wideTT.Find("《TODO List》速览")
	footerR, okFooter := wideTT.Find("Claude")
	termR, okTerm := wideTT.Find("终端查看")
	if !okHdr || !okHl || !okCallout || !okFooter || !okTerm {
		t.Fatalf("missing expected wide card elements hdr=%v hl=%v callout=%v footer=%v term=%v texts=%v", okHdr, okHl, okCallout, okFooter, okTerm, wideTT.Texts())
	}
	if calloutR.Y <= hdrR.Y+hdrR.H+4 {
		t.Fatalf("left scroll callout (%+v) bled upward over card header (%+v)", calloutR, hdrR)
	}
	if calloutR.Y <= hlR.Y+hlR.H+2 {
		t.Fatalf("left scroll callout (%+v) collided with headline (%+v)", calloutR, hlR)
	}
	if footerR.Y+footerR.H > float32(wh) || termR.Y+termR.H > float32(wh) {
		t.Fatalf("footer (%+v) / 终端查看 (%+v) clipped outside height %d", footerR, termR, wh)
	}
	if err := wideTT.Click("终端查看"); err != nil || handoffLog != "/tmp/doc.md" {
		t.Fatalf("expected 终端查看 click to trigger handoff, err=%v log=%q", err, handoffLog)
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "sticky_wide_fixed_2x.png")); err == nil {
			_ = png.Encode(f, wideTT.Image())
			_ = f.Close()
		}
	}

	// 2. Warn sticky note: verify full "conversation_id" key, copy icon within bounds, hover spacing, and warn "终端接管" CTA.
	agyDrop := &drop.Drop{
		ID:     "chat-issue-triage",
		Title:  "智能助手问题排查",
		Engine: "agy",
	}
	triageNeighbor := &drop.Drop{
		ID:     "api-log-triage",
		Title:  "反查 api-service 线上日志",
		Engine: "grok",
	}
	warnNote := &StickyNote{
		ID:        "st-agy-warn",
		DropID:    agyDrop.ID,
		Title:     "智能助手问题排查",
		Status:    "warn",
		Passed:    true,
		Metric:    "证据缺失",
		Headline:  "排查受阻：导出日志已缺失 session/entries，需补原始日志或反查 api-service 线上日志",
		Size:      "wide",
		Tier:      TierStandard,
		ActiveTab: "summary",
		LogPath:   "/tmp/agy-warn.md",
		Blocks: []runner.CardBlock{
			{
				Type:  "callout",
				Tone:  "amber",
				Title: "证据不足，无法定界（日志已缺省 session / entries）",
				Text:  "当前无法完成根因定界：输入文件仅 387 字节，已被移除核心字段 session 与 entries，不含对话消息、请求入参、工具调用、SSE 事件流或错误码。",
			},
			{
				Type: "kv",
				Items: []runner.KVItem{
					{Key: "conversation_id", Value: "conv-ff16074b147b4b05a7c5860913eb2f6f", Copy: true},
					{Key: "exportedAt", Value: "2026-12-09T09:41:47.666Z（北京时间 2026-12-09 17:41:47）"},
				},
			},
		},
		Suggestions: []runner.NextSuggestion{
			{Drop: "api-log-triage", Title: "反查 api-service 线上日志", Input: "conv-ff16074b147b4b05a7c5860913eb2f6f", Why: "生产环境 api-service.ex..."},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	ctrl.Drops = []*drop.Drop{docDrop, agyDrop, triageNeighbor}
	ctrl.Stickies = []*StickyNote{wideNote, warnNote}

	sw, sh := StickyDimensionsForNote(warnNote)
	warnTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, warnNote)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		warnTT.SetScale(2)
	}
	warnTT.Frame()

	if !warnTT.HasText("conversation_id") || warnTT.HasText("conversation_...") || warnTT.HasText("conversatio...") {
		t.Fatalf("expected full conversation_id key without truncation, texts=%v", warnTT.Texts())
	}
	if kvR, okKV := warnTT.Find("复制字段:conversation_id"); okKV {
		if kvR.X+kvR.W > float32(sw)-16 {
			t.Fatalf("KV row overflows sticky bounds: row=%+v w=%d", kvR, sw)
		}
		warnTT.Move(kvR.X+kvR.W/2, kvR.Y+kvR.H/2)
		warnTT.Frame()
	} else {
		t.Fatalf("expected hoverable 复制字段:conversation_id row, texts=%v", warnTT.Texts())
	}
	handoffLog = ""
	ctaR, okCTA := warnTT.Find("终端接管")
	if !okCTA || ctaR.Y+ctaR.H > float32(sh) {
		t.Fatalf("expected unclipped 终端接管 button on warn sticky card, ok=%v rect=%+v h=%d", okCTA, ctaR, sh)
	}
	if err := warnTT.Click("终端接管"); err != nil || handoffLog != "/tmp/agy-warn.md" {
		t.Fatalf("expected warn 终端接管 click to trigger handoff, err=%v log=%q", err, handoffLog)
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "sticky_warn_kv_fixed_2x.png")); err == nil {
			_ = png.Encode(f, warnTT.Image())
			_ = f.Close()
		}
	}
}

func TestBuildHandoffScriptPreservesHydratedPATH(t *testing.T) {
	cmd := `claude --model "sonnet" "hi"`
	s1 := buildHandoffScript(cmd, "/Users/demo/.nvm/versions/node/v24.22.1/bin:/opt/homebrew/bin")
	if !strings.Contains(s1, "export PATH='/Users/demo/.nvm/versions/node/v24.22.1/bin:/opt/homebrew/bin':\"$HOME/.grok/bin:") {
		t.Fatalf("expected hydrated nvm bin PATH exported before cmd, got:\n%s", s1)
	}
	if !strings.Contains(s1, "\n"+cmd+"\n") {
		t.Fatalf("expected cmd preserved cleanly in script, got:\n%s", s1)
	}

	sQuote := buildHandoffScript(cmd, "/Users/o'malley/bin")
	if !strings.Contains(sQuote, `export PATH='/Users/o'\''malley/bin':`) {
		t.Fatalf("expected single quotes in PATH to be safely escaped, got:\n%s", sQuote)
	}

	sEmpty := buildHandoffScript(cmd, "   ")
	if !strings.Contains(sEmpty, `export PATH="$HOME/.grok/bin:$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:$PATH"`) {
		t.Fatalf("expected clean fallback PATH when hydrated PATH is empty, got:\n%s", sEmpty)
	}
}

func TestUnixSocketIPCExternalLifecycleAndWaitCallback(t *testing.T) {
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	var mu sync.Mutex
	var srv *IPCServer
	ctrl := NewController(Callbacks{
		OnStickyInteraction: func(stickyID, actionID string, checkedItems, uncheckedItems []string, dismissed bool) {
			if srv != nil {
				srv.ResolveStickyInteraction(stickyID, actionID, checkedItems, uncheckedItems, dismissed)
			}
		},
	})
	var err error
	srv, err = NewIPCServer(runtimeDir, ctrl, func(fn func()) {
		mu.Lock()
		defer mu.Unlock()
		fn()
	}, nil, nil)
	if err != nil {
		t.Fatalf("NewIPCServer: %v", err)
	}
	defer srv.Stop()

	ctx := context.Background()

	// 1. External task start -> step -> done drives 38px running capsule & completion sweep.
	r1, err := SendIPCRequest(ctx, runtimeDir, IPCRequest{
		Op:     "task_start",
		Key:    "ci-build",
		Title:  "生产镜像构建",
		Step:   "正在编译 Go 二进制",
		Source: "CI",
	})
	if err != nil || !r1.OK || r1.RunningCount != 1 {
		t.Fatalf("expected task_start running=1, got resp=%+v err=%v", r1, err)
	}
	mu.Lock()
	runTitle, _ := ctrl.edgeSingleRunInfo(time.Now())
	entries := ctrl.EdgeTaskEntries(time.Now())
	mu.Unlock()
	if runTitle != "生产镜像构建" {
		t.Fatalf("expected edgeSingleRunInfo title '生产镜像构建', got %q", runTitle)
	}
	if len(entries) != 1 || entries[0].InputSummary != "正在编译 Go 二进制" {
		t.Fatalf("expected EdgeTaskEntries to surface live external step, got %+v", entries)
	}

	if _, err := SendIPCRequest(ctx, runtimeDir, IPCRequest{
		Op:   "task_step",
		Key:  "ci-build",
		Step: "推送镜像层 4/4",
	}); err != nil {
		t.Fatalf("task_step failed: %v", err)
	}

	rDone, err := SendIPCRequest(ctx, runtimeDir, IPCRequest{
		Op:  "task_done",
		Key: "ci-build",
		Notify: ExternalNotifyReq{
			Key:        "ci-build",
			Status:     "pass",
			Headline:   "镜像构建并推送成功",
			TTLSeconds: 1,
		},
	})
	if err != nil || !rDone.OK || rDone.StickyID == "" {
		t.Fatalf("task_done failed: resp=%+v err=%v", rDone, err)
	}
	mu.Lock()
	if ctrl.RunningCount() != 0 {
		mu.Unlock()
		t.Fatalf("expected RunningCount() == 0 after task_done")
	}
	if ctrl.EdgeSweepAt.IsZero() {
		mu.Unlock()
		t.Fatal("expected completion sweep EdgeSweepAt triggered when external task finishes")
	}
	if len(ctrl.Stickies) != 1 || ctrl.Stickies[0].EffectiveTier() != TierPeek {
		tier := ""
		if len(ctrl.Stickies) > 0 {
			tier = ctrl.Stickies[0].EffectiveTier()
		}
		mu.Unlock()
		t.Fatalf("expected pass sticky to default to Peek tier, count=%d tier=%q", len(ctrl.Stickies), tier)
	}
	// Upsert with same --key updates in-place instead of stacking duplicate cards; fail auto-promotes to Standard tier.
	mu.Unlock()

	_, err = SendIPCRequest(ctx, runtimeDir, IPCRequest{
		Op: "notify",
		Notify: ExternalNotifyReq{
			Key:      "ci-build",
			Title:    "生产镜像构建",
			Status:   "fail",
			Headline: "镜像签名校验失败",
		},
	})
	if err != nil {
		t.Fatalf("notify fail upsert: %v", err)
	}
	mu.Lock()
	if len(ctrl.Stickies) != 1 || ctrl.Stickies[0].EffectiveTier() != TierStandard || ctrl.Stickies[0].EffectiveStatus() != "fail" {
		mu.Unlock()
		t.Fatalf("expected in-place Standard fail card upsert, got count=%d note=%+v", len(ctrl.Stickies), ctrl.Stickies[0])
	}
	mu.Unlock()

	// --only-fail with status=pass self-heals and removes the stale fail sticky for the same key!
	rSup, err := SendIPCRequest(ctx, runtimeDir, IPCRequest{
		Op: "notify",
		Notify: ExternalNotifyReq{
			Key:      "ci-build",
			Status:   "pass",
			OnlyFail: true,
		},
	})
	if err != nil || !rSup.Suppressed {
		t.Fatalf("expected --only-fail pass to suppress and self-heal, resp=%+v err=%v", rSup, err)
	}
	mu.Lock()
	if len(ctrl.Stickies) != 0 {
		mu.Unlock()
		t.Fatalf("expected stale fail sticky cleared on passing --only-fail, remaining=%d", len(ctrl.Stickies))
	}
	mu.Unlock()

	// 2. Blocking --wait human-in-the-loop approval flow (checklist toggle + primary callback action).
	waitDone := make(chan IPCResponse, 1)
	go func() {
		resp, wErr := SendIPCRequest(ctx, runtimeDir, IPCRequest{
			Op: "notify",
			Notify: ExternalNotifyReq{
				Key:             "prod-gate",
				Title:           "生产放量确认",
				Status:          "warn",
				Headline:        "灰度 5 分钟无异常",
				Wait:            true,
				DismissOnAction: true,
				Blocks: []runner.CardBlock{
					{
						Type: "checklist",
						Checklist: []runner.ChecklistItem{
							{ID: "1", Text: "错误率 < 0.01%", Checked: true},
							{ID: "2", Text: "回滚脚本已就绪", Checked: false},
						},
					},
					{
						Type: "actions",
						Actions: []runner.BlockAction{
							{ID: "approve", Title: "确认全量", Kind: "callback", Tone: "primary"},
							{ID: "abort", Title: "中止", Kind: "callback", Tone: "danger"},
						},
					},
				},
			},
		})
		if wErr != nil {
			t.Errorf("wait IPC error: %v", wErr)
		}
		waitDone <- resp
	}()

	// Wait until sticky lands, toggle second checklist item, and click "approve".
	deadline := time.Now().Add(2 * time.Second)
	var gateNote *StickyNote
	for time.Now().Before(deadline) {
		mu.Lock()
		if len(ctrl.Stickies) == 1 && ctrl.Stickies[0].ExternalKey == "prod-gate" {
			gateNote = ctrl.Stickies[0]
		}
		mu.Unlock()
		if gateNote != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if gateNote == nil {
		t.Fatal("timed out waiting for prod-gate sticky to appear")
	}

	mu.Lock()
	ctrl.ToggleStickyChecklist(gateNote.ID, gateNote.DropID, 0, 1)
	ctrl.TriggerBlockAction(gateNote.ID, gateNote.DropID, gateNote.Blocks, runner.BlockAction{
		ID:    "approve",
		Title: "确认全量",
		Kind:  "callback",
	}, time.Now())
	mu.Unlock()

	select {
	case got := <-waitDone:
		if got.WaitResult == nil || got.WaitResult.Action != "approve" || got.WaitResult.Dismissed {
			t.Fatalf("unexpected --wait callback result: %+v", got.WaitResult)
		}
		if len(got.WaitResult.Checked) != 2 {
			t.Fatalf("expected both checklist items returned in Checked, got %+v", got.WaitResult)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for --wait response after action click")
	}

	mu.Lock()
	if len(ctrl.Stickies) != 0 {
		mu.Unlock()
		t.Fatalf("expected DismissOnAction prompt sticky to auto-close after approval, got %d", len(ctrl.Stickies))
	}
	mu.Unlock()
}

func TestSettingsDirectoryTabCLIOneClickInstallAndRender(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	installedClicks := 0
	ctrl := NewController(Callbacks{
		OnInstallCLI: func() (string, bool, error) {
			installedClicks++
			return "/opt/homebrew/bin/onedrop", true, nil
		},
	})
	ctrl.BoardOpen = true
	ctrl.SettingsOpen = true
	ctrl.SettingsTab = 2
	ctrl.SettingsTabPos = 2
	ctrl.SettingsTabTarget = 2
	ctrl.CLIStatus = CLIInstallStatus{Installed: false}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		tt.SetScale(2)
	}
	tt.Frame()

	if !tt.HasText("命令行工具") || !tt.HasText("安装到 PATH") {
		t.Fatalf("expected 命令行工具 row with 安装到 PATH CTA, texts=%v", tt.Texts())
	}
	if err := tt.Click("安装CLI到PATH"); err != nil {
		t.Fatalf("click 安装CLI到PATH failed: %v", err)
	}
	tt.Frame()

	if installedClicks != 1 || !ctrl.CLIStatus.Installed || !tt.HasText("重新链接") {
		t.Fatalf("expected CLI status to switch to installed with 重新链接 button, clicks=%d status=%+v", installedClicks, ctrl.CLIStatus)
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "proof_settings_cli_row_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
}

func TestManualDirectLaunchNeverReadsClipboard(t *testing.T) {
	// Regression test for web-qa-release: a node with BOTH `task: true` and `match:` rules
	// (or any node launched manually via RunChipManual / TriggerCollapsedArcDrop without clicking Paste)
	// must NEVER implicitly inject cached clipboard screenshots or text!
	releaseDrop, err := drop.ParseBytes("web-qa-release", "/tmp/web-qa-release", "/tmp/web-qa-release/DROP.md", []byte(`---
name: web-qa-release
title: Web 固定发版
task: true
match:
  kinds: [text]
  text_regex: "web.*发版"
---
## Process
1. 固定分支构建并上传 CDN。
`))
	if err != nil {
		t.Fatalf("parse releaseDrop: %v", err)
	}

	var plans []*drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) {
			plans = append(plans, plan)
		},
	})
	ctrl.Drops = []*drop.Drop{releaseDrop}
	// Seed cached clipboard with a screenshot file + unrelated text to simulate leftover pasteboard state.
	ctrl.SetClipboardSnapshot([]string{"/tmp/clip-cd04381e2f65.png"}, "unrelated clipboard text")

	now := time.Now()

	// 1. Manual run from Logic Board (`▶ 启动` / `立即运行` -> RunChipManual)
	ctrl.RunChipManual("web-qa-release", now)
	if len(plans) != 1 {
		t.Fatalf("expected 1 plan after RunChipManual, got %d", len(plans))
	}
	if plans[0].Input.Source != "manual" || len(plans[0].Input.Files) != 0 || plans[0].Input.Text != "" {
		t.Fatalf("RunChipManual leaked clipboard into manual launch: %+v", plans[0].Input)
	}

	// 2. Direct click from Edge Star Arc pearl (`TriggerCollapsedArcDrop` with nil files)
	ctrl.BoardOpen = false
	ctrl.TriggerCollapsedArcDrop("web-qa-release", nil, now)
	if len(plans) != 2 {
		t.Fatalf("expected 2 plans after TriggerCollapsedArcDrop, got %d", len(plans))
	}
	if plans[1].Input.Source != "manual" || len(plans[1].Input.Files) != 0 || plans[1].Input.Text != "" {
		t.Fatalf("TriggerCollapsedArcDrop leaked clipboard into direct arc click: %+v", plans[1].Input)
	}
}

func TestUniversalConfirmPolicyAutoRelayAndPinnedDiffActions(t *testing.T) {
	now := time.Date(2026, 12, 14, 14, 25, 0, 0, time.Local)

	releaseDrop, err := drop.ParseBytes("web-qa-release", "/tmp/web-qa-release", "/tmp/web-qa-release/DROP.md", []byte(`---
name: web-qa-release
title: Web 固定发版
task: true
output: sticky
permission: full
confirm_policy: agent
auto_relay: true
---
## Process
1. 固定分支发版。
`))
	if err != nil {
		t.Fatalf("parse releaseDrop: %v", err)
	}

	resolverDrop, err := drop.ParseBytes("qa-conflict-resolver", "/tmp/qa-conflict-resolver", "/tmp/qa-conflict-resolver/DROP.md", []byte(`---
name: qa-conflict-resolver
title: QA 冲突解决
task: true
output: sticky
permission: full
confirm_policy: agent
auto_relay: true
card: diff
card_blocks: [diff, callout, checklist, kv, actions]
sticky:
  size: wide
  default_tier: wide
actions:
  push_checked_qa:
    title: 确认 Push 到 origin/qa
    kind: shell
    command: push_qa.sh {{checked_items}}
    tone: primary
    resume_caller: true
  cleanup_temp_wt:
    title: 放弃并清理临时目录
    kind: shell
    command: cleanup.sh
    tone: ghost
---
## Process
1. 隔离 worktree 解冲突。
`))
	if err != nil {
		t.Fatalf("parse resolverDrop: %v", err)
	}

	var launchedPlans []*drop.Plan
	var shellTriggeredID string
	ctrl := NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) {
			launchedPlans = append(launchedPlans, plan)
		},
		OnRunAction: func(dropID, stickyID, actionID string, checked, unchecked []string) {
			shellTriggeredID = actionID
		},
	})
	ctrl.StageBackdrop = true
	ctrl.Drops = []*drop.Drop{releaseDrop, resolverDrop}

	// --- PATH A: Low-Risk Conflict -> 0-Click Auto-Delegate -> Direct Push -> Auto-Resume Caller ---
	ctrl.TriggerCollapsedArcDrop("web-qa-release", nil, now)
	if len(launchedPlans) != 1 || launchedPlans[0].EntryIDs[0] != "web-qa-release" {
		t.Fatalf("expected initial release plan, got %d", len(launchedPlans))
	}
	// Release hits conflict and delegates automatically (`auto: true, confirm: false`).
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: launchedPlans[0].ID,
		DropID: "web-qa-release",
		Status: runner.StatusWarn,
		Result: &runner.DropResult{
			Status:   "warn",
			Headline: "检测到 qa 合并冲突，自动转交隔离 worktree 处理",
			Suggestions: []runner.NextSuggestion{
				{Drop: "qa-conflict-resolver", Title: "自动解 qa 冲突", Input: "解决 web-chat feat/web-agent-chat qa 冲突", Auto: true, Confirm: false},
			},
		},
	}, now.Add(5*time.Second))

	if len(launchedPlans) != 2 || launchedPlans[1].EntryIDs[0] != "qa-conflict-resolver" || launchedPlans[1].CallerDropID != "web-qa-release" {
		t.Fatalf("expected automatic delegation to qa-conflict-resolver with CallerDropID=web-qa-release, got plans=%d last=%+v", len(launchedPlans), launchedPlans[len(launchedPlans)-1])
	}
	if len(ctrl.Stickies) != 0 {
		t.Fatalf("expected intermediate auto-delegated step not to clutter desktop with sticky, got %d", len(ctrl.Stickies))
	}

	// Resolver judges LOW-RISK, pushes directly inside node (no pending actions block), returns StatusPass -> auto-resumes caller!
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: launchedPlans[1].ID,
		DropID: "qa-conflict-resolver",
		Status: runner.StatusPass,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "pass",
			Headline: "低危哈希与正交枚举冲突已自动推送 origin/qa",
		},
	}, now.Add(15*time.Second))

	if len(launchedPlans) != 3 || launchedPlans[2].EntryIDs[0] != "web-qa-release" || launchedPlans[2].CallerDropID != "" {
		t.Fatalf("expected low-risk pass to automatically resume web-qa-release and clear CallerDropID, got plans=%d last=%+v", len(launchedPlans), launchedPlans[len(launchedPlans)-1])
	}

	// --- PATH B: High-Risk Conflict -> Diff-First Wide Card + Pinned Action Dock -> 1-Click Push & Auto-Resume ---
	launchedPlans = nil
	ctrl.Stickies = nil
	ctrl.TriggerCollapsedArcDrop("web-qa-release", nil, now.Add(30*time.Second))
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: launchedPlans[0].ID,
		DropID: "web-qa-release",
		Status: runner.StatusWarn,
		Result: &runner.DropResult{
			Status:   "warn",
			Headline: "检测到业务源码冲突",
			Suggestions: []runner.NextSuggestion{
				{Drop: "qa-conflict-resolver", Title: "自动解 qa 冲突", Input: "解决 web-chat feat/web-agent-chat qa 冲突", Auto: true, Confirm: false},
			},
		},
	}, now.Add(35*time.Second))

	// Build a 26-line unified diff (exceeding viewport scroll height) + actions block + duplicate caller suggestion.
	var diffLines []runner.DiffLine
	diffLines = append(diffLines, runner.DiffLine{Kind: "hunk", Text: "@@ -48,9 +48,14 @@ export function parseVisualBlocks(src: string)"})
	diffLines = append(diffLines, runner.DiffLine{Kind: "del", Text: "-  const FENCE_LANGS = ['mermaid', 'plantuml'];"})
	diffLines = append(diffLines, runner.DiffLine{Kind: "add", Text: "+  const FENCE_LANGS = ['mermaid', 'plantuml', 'html', 'html-edit', 'infographic'];"})
	for i := 0; i < 23; i++ {
		diffLines = append(diffLines, runner.DiffLine{Kind: "ctx", Text: fmt.Sprintf("   const ctxLine%02d = preserveBothBranchesSemantics(%d);", i+1, i+1)})
	}

	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: launchedPlans[1].ID,
		DropID: "qa-conflict-resolver",
		Status: runner.StatusWarn,
		Result: &runner.DropResult{
			Passed:   true,
			Status:   "warn",
			Metric:   "3 冲突文件已解 · 待确认 Push",
			Headline: "web-chat feat/web-agent-chat → qa 涉及同函数逻辑并集，请核对下方代码 Diff 后确认推送",
			Content:  "补充长文说明（收纳在详情标签页，不再挤占左栏一半宽度）。",
			Blocks: []runner.CardBlock{
				{
					Type:      "diff",
					DiffTitle: "web-chat 冲突合并 Diff (src/browser/utils.ts, Textarea.tsx)",
					DiffLines: diffLines,
				},
				{
					Type:  "callout",
					Tone:  "warn",
					Title: "高危并集点（需人工扫一眼 Diff）",
					Text:  "utils.ts 同一围栏白名单同时合入了 qa 的 html-edit 与 feature 的 infographic 分支，tsc 与 45 项单测已通过。",
				},
				{
					Type: "checklist",
					Checklist: []runner.ChecklistItem{
						{ID: "1", Text: "web-chat:feat/web-agent-chat", Checked: true, Hint: "commit 6dd50c8 · 3个冲突文件已解"},
					},
				},
				{
					Type: "actions",
					Actions: []runner.BlockAction{
						{ID: "push_checked_qa", Title: "确认 Push 到 origin/qa", Kind: "shell", Tone: "primary", Confirm: true},
						{ID: "cleanup_temp_wt", Title: "放弃并清理临时目录", Kind: "shell", Tone: "ghost"},
					},
				},
			},
			Suggestions: []runner.NextSuggestion{
				{Drop: "web-qa-release", Title: "重跑 Web 固定发版", Confirm: true},
			},
		},
	}, now.Add(50*time.Second))

	// High-risk card with pending actions MUST pin a sticky and NOT auto-relay past confirmation!
	if len(launchedPlans) != 2 || len(ctrl.Stickies) != 1 {
		t.Fatalf("expected high-risk result to stop and pin 1 sticky card, plans=%d stickies=%d", len(launchedPlans), len(ctrl.Stickies))
	}
	note := ctrl.Stickies[0]
	sw, sh := StickyDimensionsForNote(note)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now.Add(51 * time.Second)})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		tt.SetScale(2)
	}
	tt.Frame()

	wantCTA := "确认 Push 到 origin/qa · 并继续 Web 固定发版"
	ctaRect, okCTA := tt.Find(wantCTA)
	if !okCTA {
		t.Fatalf("expected full untruncated pinned CTA %q visible at scroll=0, texts=%v", wantCTA, tt.Texts())
	}
	if ctaRect.Y+ctaRect.H > float32(sh) || ctaRect.W < 260 {
		t.Fatalf("expected pinned CTA inside card bounds with generous width, rect=%+v card=%dx%d", ctaRect, sw, sh)
	}
	if tt.HasText("重跑 Web 固定发版") {
		t.Fatal("expected redundant caller suggestion bar suppressed while combined ResumeCaller action button is pinned")
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "proof_conflict_diff_pinned_actions_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Click the pinned primary CTA -> triggers push_checked_qa -> upon exit 0 auto-dismisses sticky and resumes web-qa-release!
	if err := tt.Click(wantCTA); err != nil {
		t.Fatalf("click pinned CTA failed: %v", err)
	}
	if shellTriggeredID != "push_checked_qa" {
		t.Fatalf("expected push_checked_qa triggered, got %q", shellTriggeredID)
	}
	ctrl.CompleteStickyShellAction(note.ID, note.DropID, note.ID, "push_checked_qa", "✓ web-chat:feat/web-agent-chat 已成功推送到 origin/qa (6dd50c8)", nil, now.Add(55*time.Second))

	if len(ctrl.Stickies) != 0 {
		t.Fatalf("expected conflict sticky auto-dismissed after successful push_checked_qa, remaining=%d", len(ctrl.Stickies))
	}
	if len(launchedPlans) != 3 || launchedPlans[2].EntryIDs[0] != "web-qa-release" {
		t.Fatalf("expected web-qa-release automatically resumed after push_checked_qa exit 0, plans=%d", len(launchedPlans))
	}
}

func TestSettingsPrismCapsule1to1Spec(t *testing.T) {
	now := time.Unix(1797221000, 0)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.DecisionAgent = "claude"
	ctrl.Theme = ThemeModePlasma
	ctrl.SoundEnabled = true
	ctrl.OpenUnifiedSettings(1) // "外观与交互" matching spec screenshot #6

	// 1. Verify exact 360x34 outer track & 120px equal segment geometry in Plasma theme.
	plasmaTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		plasmaTT.SetScale(2)
	}
	plasmaTT.Frame()

	r0, ok0 := plasmaTT.Find("设置页签:引擎与调度")
	r1, ok1 := plasmaTT.Find("设置页签:外观与交互")
	r2, ok2 := plasmaTT.Find("设置页签:目录与扩展")
	if !ok0 || !ok1 || !ok2 {
		t.Fatalf("missing settings prism tab slots ok0=%v ok1=%v ok2=%v texts=%v", ok0, ok1, ok2, plasmaTT.Texts())
	}
	totalW := (r2.X + r2.W) - r0.X
	if math.Abs(float64(totalW-360)) > 1.5 || math.Abs(float64(r0.H-34)) > 1.5 {
		t.Fatalf("expected 360x34 outer prism capsule, got W=%.1f H=%.1f", totalW, r0.H)
	}
	if math.Abs(float64(r0.W-120)) > 1 || math.Abs(float64(r1.W-120)) > 1 || math.Abs(float64(r2.W-120)) > 1 {
		t.Fatalf("expected equal 120px segments, got %.1f / %.1f / %.1f", r0.W, r1.W, r2.W)
	}
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "settings_prism_plasma_rest_2x.png")); err == nil {
			_ = png.Encode(f, plasmaTT.Image())
			_ = f.Close()
		}
	}

	// Hover off-center inside capsule (exact repro of user's screenshot hover state) to verify smooth feathered glint without a rim notch.
	plasmaTT.Move(r1.X+r1.W*0.35, r1.Y+r1.H*0.5)
	plasmaTT.Frame()
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "settings_prism_plasma_hover_2x.png")); err == nil {
			_ = png.Encode(f, plasmaTT.Image())
			_ = f.Close()
		}
	}

	// 2. Verify Quiet Obsidian theme at rest.
	ctrl.Theme = ThemeModeMono
	obsTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		obsTT.SetScale(2)
	}
	obsTT.Frame()
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "settings_prism_obsidian_rest_2x.png")); err == nil {
			_ = png.Encode(f, obsTT.Image())
			_ = f.Close()
		}
	}

	// 3. Verify 420ms 1-slot & 520ms 2-slot C2 quintic physics + non-zero signed velocity at midpoint.
	ctrl.Theme = ThemeModePlasma
	ctrl.SetSettingsTab(2, now)
	if !ctrl.NeedsAnimationFrame(now.Add(210 * time.Millisecond)) {
		t.Fatal("expected 420ms 1-slot animation active at 210ms")
	}
	if ctrl.NeedsAnimationFrame(now.Add(430 * time.Millisecond)) {
		t.Fatal("expected 420ms 1-slot animation settled by 430ms")
	}
	midPos1 := ctrl.EffectiveSettingsTabPos(now.Add(210 * time.Millisecond))
	midVel1 := ctrl.SettingsTabSignedVelocity(now.Add(210 * time.Millisecond))
	if math.Abs(float64(midPos1-1.5)) > 0.05 || midVel1 <= 0.5 {
		t.Fatalf("expected 1->2 midpoint near 1.5 with positive velocity, got pos=%.3f vel=%.3f", midPos1, midVel1)
	}

	// Switch 0 -> 2 (2 slots = 520ms) and render mid-glide frame at +260ms showing speed stretch & RGB edge tint.
	ctrl.OpenUnifiedSettings(0)
	ctrl.SetSettingsTab(2, now)
	if !ctrl.NeedsAnimationFrame(now.Add(480 * time.Millisecond)) {
		t.Fatal("expected 520ms 2-slot animation still active at 480ms")
	}
	midT := now.Add(260 * time.Millisecond)
	midPos2 := ctrl.EffectiveSettingsTabPos(midT)
	midVel2 := ctrl.SettingsTabSignedVelocity(midT)
	if math.Abs(float64(midPos2-1.0)) > 0.05 || midVel2 <= 1.0 {
		t.Fatalf("expected 0->2 midpoint near 1.0 with high positive velocity, got pos=%.3f vel=%.3f", midPos2, midVel2)
	}
	glideTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: midT})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		glideTT.SetScale(2)
	}
	glideTT.Frame()
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "settings_prism_mid_glide_2x.png")); err == nil {
			_ = png.Encode(f, glideTT.Image())
			_ = f.Close()
		}
	}

	// 4. Verify continuous pointer drag-to-scrub & snap-on-release.
	ctrl.OpenUnifiedSettings(0)
	ctrl.BeginSettingsTabDrag(60, now)
	ctrl.MoveSettingsTabPointer(185, 360, now.Add(30*time.Millisecond))
	if !ctrl.SettingsTabDragging || math.Abs(float64(ctrl.EffectiveSettingsTabPos(now.Add(30*time.Millisecond))-1.04)) > 0.1 {
		t.Fatalf("expected live drag scrubbing around tab 1, dragging=%v pos=%.3f", ctrl.SettingsTabDragging, ctrl.SettingsTabPos)
	}
	ctrl.EndSettingsTabDrag(185, 360, false, now.Add(50*time.Millisecond))
	if ctrl.SettingsTabDragging || ctrl.SettingsTab != 1 {
		t.Fatalf("expected drag release to commit tab 1, dragging=%v tab=%d", ctrl.SettingsTabDragging, ctrl.SettingsTab)
	}

	// 5. Verify tap on slot clicks switch tab cleanly through RenderLogicBoard HandleInput.
	if err := plasmaTT.Click("设置页签:目录与扩展"); err != nil || ctrl.SettingsTab != 2 {
		t.Fatalf("expected clicking 目录与扩展 slot to select tab 2, err=%v tab=%d", err, ctrl.SettingsTab)
	}
}

func TestFormAPlasmaThemeSphereAndStarArcProof(t *testing.T) {
	now := time.Unix(1797225100, 0)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.Theme = ThemeModePlasma
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcBloom = 1.0
	ctrl.EdgeArcHotIdx = -1
	ctrl.StageBackdrop = true

	// 1. Render hovered 66x66 Form A sphere in Plasma theme showing amber [粘贴] drum pill + gold-violet hover rim.
	ew, eh := EdgeDockDimensionsForState(0, 0, 0, false)
	sphTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, ew, eh, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		sphTT.SetScale(2)
	}
	sphTT.Frame()
	sphTT.Move(float32(ew)*0.5, float32(eh)*0.32)
	sphTT.Advance(220 * time.Millisecond)
	sphTT.Frame()
	if !sphTT.HasText("粘贴") {
		t.Fatalf("expected hovered Plasma Form A sphere to reveal 粘贴 pill, texts=%v", sphTT.Texts())
	}
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "form_a_plasma_sphere_2x.png")); err == nil {
			_ = png.Encode(f, sphTT.Image())
			_ = f.Close()
		}
	}

	// 2. Render concentric 5-pearl Star-Arc in Plasma theme.
	ctrl.EdgeArcAim = float32(math.Pi * 0.5)
	ctrl.EdgeArcAimInit = true
	ctrl.EdgeArcBloom = 1.0
	ctrl.EdgeArcLocalX = float32(EdgeArcOverlayWidth) * 0.5
	ctrl.EdgeArcLocalY = 58
	arcTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeQuickArc(c, ctrl)
	}, EdgeArcOverlayWidth, EdgeArcOverlayHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		arcTT.SetScale(2)
	}
	arcTT.Frame()
	arcTT.Advance(220 * time.Millisecond)
	arcTT.Frame()
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "form_a_plasma_arc_2x.png")); err == nil {
			_ = png.Encode(f, arcTT.Image())
			_ = f.Close()
		}
	}
}

func TestV22ThreeStartEntriesAndConditionalRelayTopology(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 20, 0, 0, time.Local)

	releaseMD := []byte(`---
name: web-qa-release
title: Web 固定发版
description: web-chat 合入 qa 构建传 CDN，并更新 web-portal 5 页面新版 hash
task: true
output: sticky
engine: claude
permission: full
confirm_policy: agent
relays:
  - drop: qa-conflict-resolver
    when: 合并冲突
    return: true
card: briefing
card_blocks: [callout, kv]
match:
  kinds: [text]
  text_regex: "web.*发版"
---

## Process
1. 合入 qa 构建并上传 CDN；遇冲突转交 qa-conflict-resolver。
`)
	releaseDrop, err := drop.ParseBytes("web-qa-release", "", "DROP.md", releaseMD)
	if err != nil {
		t.Fatalf("ParseBytes(relays) failed: %v", err)
	}
	if !releaseDrop.EffectiveAutoRelay() {
		t.Fatal("expected declaring relays: to enable EffectiveAutoRelay()")
	}
	rSpec, ok := releaseDrop.FindRelay("qa-conflict-resolver")
	if !ok || rSpec.When != "合并冲突" || !rSpec.ShouldReturn() {
		t.Fatalf("unexpected FindRelay result: ok=%v spec=%+v", ok, rSpec)
	}

	resolverDrop := &drop.Drop{
		ID:            "qa-conflict-resolver",
		Name:          "qa-conflict-resolver",
		Title:         "QA 冲突解决",
		Description:   "隔离 worktree 解决合入 qa 冲突并优先展示 Diff",
		Engine:        "claude",
		Permission:    "full",
		ConfirmPolicy: "agent",
		Card:          "diff",
		Match:         drop.MatchRule{Kinds: []string{"text"}, TextRegex: "冲突"},
		Process:       "1. 在临时 worktree 解决冲突并输出 diff。",
	}
	docDrop := &drop.Drop{
		ID:          "doc-summary",
		Name:        "doc-summary",
		Title:       "文档速览",
		Description: "速览文档",
		Engine:      "claude",
		Match:       drop.MatchRule{Kinds: []string{"url"}},
		Process:     "1. 速览文档。",
	}
	rogueDrop := &drop.Drop{
		ID:            "rogue-helper",
		Name:          "rogue-helper",
		Title:         "未授权节点",
		Description:   "不在 relays 白名单中的其他节点",
		Engine:        "claude",
		ConfirmPolicy: "never",
		Process:       "1. noop",
	}

	var launchedPlans []*drop.Plan
	var handoffCalled string
	ctrl := NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) {
			launchedPlans = append(launchedPlans, plan)
		},
		OnHandoff: func(d *drop.Drop, lp string) {
			handoffCalled = d.ID + ":" + lp
		},
	})
	ctrl.Theme = ThemeModePlasma
	ctrl.StageBackdrop = true
	ctrl.BoardOpen = true
	ctrl.Drops = []*drop.Drop{docDrop, resolverDrop, releaseDrop, rogueDrop}

	// Seed a realistic WARN history record on web-qa-release (previously hid the ▶ 启动 button!).
	warnRes := &runner.DropResult{
		Status:   "warn",
		Passed:   true,
		Metric:   "冲突待解",
		Headline: "web-chat 合入 origin/qa 发现 2 个源码文件冲突，已恢复干净现场",
		Blocks: []runner.CardBlock{
			{
				Type:  "callout",
				Tone:  "amber",
				Title: "触发条件接力：合并冲突",
				Text:  "src/browser/utils.ts 与 src/chat/panel.tsx 存在双侧改动，已自动转交「QA 冲突解决」在隔离 worktree 处理。",
			},
			{
				Type: "kv",
				Items: []runner.KVItem{
					{Key: "功能分支", Value: "feat/web-agent-chat (be1fde6)"},
					{Key: "目标分支", Value: "origin/qa (6a8e030)"},
					{Key: "接力策略", Value: "QA 冲突解决 → 自动回流续跑发版"},
				},
			},
		},
		Suggestions: []runner.NextSuggestion{
			{Drop: "qa-conflict-resolver", Title: "自动解 qa 冲突", Input: "解决 web-chat feat/web-agent-chat qa 冲突", Auto: true},
		},
	}
	ctrl.NodeStates[releaseDrop.ID] = &NodeLiveState{
		DropID:     releaseDrop.ID,
		Status:     runner.StatusWarn,
		Result:     warnRes,
		LogPath:    "/tmp/web-warn.md",
		StartedAt:  now.Add(-12 * time.Second),
		FinishedAt: now.Add(-2 * time.Second),
	}
	ctrl.RunHistory = []runner.RunHistoryRecord{
		{
			Key:          "rec-web-warn",
			DropID:       releaseDrop.ID,
			Title:        releaseDrop.Title,
			Time:         now.Add(-2 * time.Second),
			Status:       "warn",
			Passed:       true,
			Metric:       warnRes.Metric,
			Headline:     warnRes.Headline,
			LogPath:      "/tmp/web-warn.md",
			InputSummary: "手动触发",
			Blocks:       warnRes.Blocks,
			Suggestions:  warnRes.Suggestions,
		},
	}

	// 1. Overview Hover Quick-Start ▶ & Conditional Relay Dashed Chord Proof.
	overTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		overTT.SetScale(2)
	}
	overTT.Frame()

	if _, okPlayAtRest := overTT.Find("快捷启动:web-qa-release"); okPlayAtRest {
		t.Fatal("expected Overview quick-play button to remain hidden at rest before hover")
	}
	chipRect, okChip := overTT.Find("节点:web-qa-release")
	if !okChip {
		t.Fatalf("expected 节点:web-qa-release in Overview, texts=%v", overTT.Texts())
	}
	overTT.Move(chipRect.X+chipRect.W*0.5, chipRect.Y+chipRect.H*0.5)
	overTT.Frame()

	if _, okPlayHover := overTT.Find("快捷启动:web-qa-release"); !okPlayHover {
		t.Fatalf("expected hovering Overview node card to reveal 快捷启动:web-qa-release")
	}
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_overview_hover_play_relay_2x.png")); err == nil {
			_ = png.Encode(f, overTT.Image())
			_ = f.Close()
		}
	}
	if err := overTT.Click("快捷启动:web-qa-release"); err != nil {
		t.Fatalf("Click(快捷启动:web-qa-release) failed: %v", err)
	}
	if len(launchedPlans) != 1 || launchedPlans[0].EntryIDs[0] != "web-qa-release" {
		t.Fatalf("expected Overview hover ▶ click to launch web-qa-release, got %d plans", len(launchedPlans))
	}

	// Reset live state back to WARN idle to verify Focus View topology + both Focus start entry points!
	ctrl.ActivePlan = nil
	ctrl.NodeStates[releaseDrop.ID] = &NodeLiveState{
		DropID:     releaseDrop.ID,
		Status:     runner.StatusWarn,
		Result:     warnRes,
		LogPath:    "/tmp/web-warn.md",
		StartedAt:  now.Add(-12 * time.Second),
		FinishedAt: now.Add(-2 * time.Second),
	}
	ctrl.OpenNodeFocus("web-qa-release")
	launchedPlans = nil

	focusTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		focusTT.SetScale(2)
	}
	focusTT.Frame()

	rRoot, okRoot := focusTT.Find("聚焦节点:web-qa-release")
	rRelay, okRelay := focusTT.Find("聚焦节点:qa-conflict-resolver")
	rCond, okCond := focusTT.Find("合并冲突")
	if !okRoot || !okRelay || !okCond {
		t.Fatalf("expected 2-node conditional relay topology + 合并冲突 capsule in Focus View: root=%v relay=%v cond=%v texts=%v", okRoot, okRelay, okCond, focusTT.Texts())
	}
	if rCond.Y+rCond.H > rRoot.Y || rCond.Y+rCond.H > rRelay.Y {
		t.Fatalf("expected 合并冲突 return capsule (%+v) cleanly above node cards (%+v, %+v) with zero overlap", rCond, rRoot, rRelay)
	}

	// Verify WARN output footer keeps BOTH quiet ghost 终端接管 AND right-side [ ▶ 启动 ] + [ 钉到桌面 ]!
	if _, okRerun := focusTT.Find("重新运行"); !okRerun {
		t.Fatalf("expected WARN Focus output card footer to always show [ ▶ 启动 ] (重新运行), texts=%v", focusTT.Texts())
	}
	if _, okPin := focusTT.Find("钉到桌面"); !okPin {
		t.Fatal("expected [ 钉到桌面 ] in Focus output card footer")
	}
	if err := focusTT.Click("终端接管"); err != nil || handoffCalled != "web-qa-release:/tmp/web-warn.md" {
		t.Fatalf("expected quiet ghost 终端接管 button to work on WARN card, err=%v handoff=%q", err, handoffCalled)
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_focus_relay_topology_2x.png")); err == nil {
			_ = png.Encode(f, focusTT.Image())
			_ = f.Close()
		}
	}

	// Verify clicking [ ▶ 启动 ] in Right Output Card footer launches web-qa-release.
	if err := focusTT.Click("重新运行"); err != nil || len(launchedPlans) != 1 || launchedPlans[0].EntryIDs[0] != "web-qa-release" {
		t.Fatalf("expected right output card [ ▶ 启动 ] to run web-qa-release, err=%v plans=%d", err, len(launchedPlans))
	}

	// Reset and click companion card [ QA 冲突解决 ]: topology MUST stay anchored on web-qa-release!
	ctrl.ActivePlan = nil
	delete(ctrl.NodeStates, releaseDrop.ID)
	launchedPlans = nil
	focusTT.Frame()
	if err := focusTT.Click("聚焦节点:qa-conflict-resolver"); err != nil {
		t.Fatalf("Click(聚焦节点:qa-conflict-resolver) failed: %v", err)
	}
	focusTT.Frame()
	if ctrl.FocusRootID != "web-qa-release" || ctrl.SelectedID != "qa-conflict-resolver" {
		t.Fatalf("expected FocusRootID=web-qa-release & SelectedID=qa-conflict-resolver, got root=%q sel=%q", ctrl.FocusRootID, ctrl.SelectedID)
	}
	if _, stillHasRoot := focusTT.Find("聚焦节点:web-qa-release"); !stillHasRoot {
		t.Fatal("expected clicking companion relay node NOT to collapse root node from middle topology")
	}
	if err := focusTT.Click("节点启动:qa-conflict-resolver"); err != nil || len(launchedPlans) != 1 || launchedPlans[0].EntryIDs[0] != "qa-conflict-resolver" {
		t.Fatalf("expected middle node card ▶ button to launch qa-conflict-resolver, err=%v plans=%d", err, len(launchedPlans))
	}
	if ctrl.FocusRootID != "web-qa-release" {
		t.Fatalf("expected launching companion relay node from middle card ▶ to preserve FocusRootID, got %q", ctrl.FocusRootID)
	}

	// 4. Adversarial `relays:` whitelist enforcement + caller-authorized return test.
	ctrl.ActivePlan = nil
	launchedPlans = nil
	rogueState := &NodeLiveState{
		DropID: releaseDrop.ID,
		Status: runner.StatusWarn,
		Result: &runner.DropResult{
			Status:   "warn",
			Passed:   true,
			Headline: "尝试越权自动跳到未声明节点",
			Suggestions: []runner.NextSuggestion{
				{Drop: "rogue-helper", Title: "越权节点", Auto: true, Confirm: false},
			},
		},
	}
	if ctrl.tryAutoRelayOnCompletion(releaseDrop, rogueState, now) || len(launchedPlans) != 0 {
		t.Fatalf("expected relays: whitelist to block undeclared auto-relay target rogue-helper, plans=%d", len(launchedPlans))
	}

	validRelayState := &NodeLiveState{
		DropID: releaseDrop.ID,
		Status: runner.StatusWarn,
		Result: warnRes,
	}
	if !ctrl.tryAutoRelayOnCompletion(releaseDrop, validRelayState, now) || len(launchedPlans) != 1 {
		t.Fatalf("expected declared relays: target qa-conflict-resolver to auto-relay, plans=%d", len(launchedPlans))
	}
	if launchedPlans[0].EntryIDs[0] != "qa-conflict-resolver" || launchedPlans[0].CallerDropID != "web-qa-release" {
		t.Fatalf("expected auto-relay to qa-conflict-resolver with CallerDropID=web-qa-release, got entry=%v caller=%q", launchedPlans[0].EntryIDs, launchedPlans[0].CallerDropID)
	}

	// Even without AutoRelay:true on resolverDrop itself, caller's relays:[{return:true}] authorizes low-risk auto-return!
	launchedPlans = nil
	helperDoneState := &NodeLiveState{
		DropID:       resolverDrop.ID,
		Status:       runner.StatusPass,
		CallerDropID: releaseDrop.ID,
		RelayDepth:   1,
		Result: &runner.DropResult{
			Status:   "pass",
			Passed:   true,
			Headline: "低危单侧冲突已合并并推送",
		},
	}
	if !ctrl.tryAutoRelayOnCompletion(resolverDrop, helperDoneState, now) || len(launchedPlans) != 1 || launchedPlans[0].EntryIDs[0] != "web-qa-release" {
		t.Fatalf("expected caller relays.return=true to auto-resume web-qa-release on low-risk helper completion, plans=%d", len(launchedPlans))
	}
}

func TestCmdWAndBoardOnCloseCollapseToFloatingSphere(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 35, 0, 0, time.Local)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)

	// 1. View-layer Cmd+W shortcut closes BoardOpen across Overview, Focus View, Settings, and PendingDispatch.
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})

	// 1a. Overview
	ctrl.OpenBoard()
	tt.Frame()
	if !ctrl.BoardOpen {
		t.Fatal("expected BoardOpen=true after OpenBoard")
	}
	tt.Key(ui.Cmd, ui.KeyW)
	tt.Frame()
	if ctrl.BoardOpen {
		t.Fatal("expected Cmd+W in Overview to collapse board back to floating sphere")
	}

	// 1b. Focus View
	ctrl.OpenNodeFocus(ctrl.Drops[0].ID)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyW)
	tt.Frame()
	if ctrl.BoardOpen {
		t.Fatal("expected Cmd+W in Focus View to collapse board back to floating sphere")
	}

	// 1c. Unified Settings
	ctrl.OpenUnifiedSettings(0)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyW)
	tt.Frame()
	if ctrl.BoardOpen {
		t.Fatal("expected Cmd+W in Settings to collapse board back to floating sphere")
	}

	// 1d. PendingDispatch
	ctrl.OpenBoard()
	ctrl.PendingDispatch = &PendingDispatch{
		NodeIDs: []string{ctrl.Drops[0].ID},
		Input:   drop.DropInput{Kind: drop.KindText, Text: "test"},
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyW)
	tt.Frame()
	if ctrl.BoardOpen {
		t.Fatal("expected Cmd+W in PendingDispatch to collapse board back to floating sphere")
	}

	// 2. OS-level Window.OnClose interception (!a.quitting) prevents window destruction & restores floating sphere state.
	ctrl.OpenBoard()
	app := &App{
		ctrl:            ctrl,
		lastBoardOpen:   true,
		lastEdgeVisible: false,
		lastPolicy:      mygo.ActivationPolicyRegular,
	}
	prevented := false
	app.handleBoardCloseRequest(func() {
		prevented = true
	})
	if !prevented {
		t.Fatal("expected OS-level boardWin OnClose (!quitting) to call e.PreventDefault() so boardWin is hidden, not destroyed")
	}
	if ctrl.BoardOpen {
		t.Fatal("expected handleBoardCloseRequest to call ctrl.CloseBoard() so edgeWin floating sphere reappears")
	}

	// 3. App-wide quit (a.quitting == true) must NOT call e.PreventDefault() so Cmd+Q / Tray Quit exits cleanly.
	ctrl.OpenBoard()
	app.quitting = true
	prevented = false
	app.handleBoardCloseRequest(func() {
		prevented = true
	})
	if prevented {
		t.Fatal("expected quit-time OnClose (a.quitting == true) NOT to prevent closing")
	}
	if !ctrl.BoardOpen {
		t.Fatal("expected quit-time handleBoardCloseRequest not to mutate BoardOpen")
	}
}

func TestStickyDismissAndCloseNeverRecurse(t *testing.T) {
	onStickiesCalls := 0
	var app *App
	ctrl := NewController(Callbacks{
		OnStickiesChange: func(_ []*StickyNote) {
			onStickiesCalls++
			if app != nil {
				app.syncStickyWindows()
			}
		},
	})
	app = &App{
		ctrl:           ctrl,
		stickyWins:     map[string]*mygo.Window{"st-1": nil},
		stickyLastSize: map[string][2]int{"st-1": {400, 300}},
	}

	// 1. Clicking red close button calls ctrl.DismissSticky -> OnStickiesChange -> syncStickyWindows().
	// Must remove from both ctrl.Stickies and app.stickyWins with exactly 1 callback and zero recursion.
	ctrl.Stickies = []*StickyNote{{ID: "st-1", Title: "便签 1"}}
	ctrl.DismissSticky("st-1")
	if onStickiesCalls != 1 {
		t.Fatalf("expected exactly 1 OnStickiesChange call, got %d", onStickiesCalls)
	}
	if len(ctrl.Stickies) != 0 {
		t.Fatalf("expected st-1 removed from ctrl.Stickies, got %d", len(ctrl.Stickies))
	}
	if len(app.stickyWins) != 0 || len(app.stickyLastSize) != 0 {
		t.Fatalf("expected st-1 deleted from stickyWins & stickyLastSize before destroy, got wins=%v sizes=%v", app.stickyWins, app.stickyLastSize)
	}

	// 2. Dismissing the same ID again must be an idempotent no-op without re-firing callbacks.
	ctrl.DismissSticky("st-1")
	if onStickiesCalls != 1 {
		t.Fatalf("expected idempotent DismissSticky not to fire OnStickiesChange again, got %d", onStickiesCalls)
	}

	// 3. OS-initiated close (e.g. Cmd+W on sticky) cleans stickyWins/stickyLastSize and dismisses cleanly.
	ctrl.Stickies = []*StickyNote{{ID: "st-2", Title: "便签 2"}}
	app.stickyWins["st-2"] = nil
	app.stickyLastSize["st-2"] = [2]int{420, 320}
	app.handleStickyWindowClose("st-2")
	if onStickiesCalls != 2 {
		t.Fatalf("expected OS close to fire OnStickiesChange once (total 2), got %d", onStickiesCalls)
	}
	if len(ctrl.Stickies) != 0 || len(app.stickyWins) != 0 {
		t.Fatalf("expected st-2 dismissed & removed, stickies=%d wins=%d", len(ctrl.Stickies), len(app.stickyWins))
	}

	// 4. App quit (a.quitting == true) must leave persisted Stickies intact.
	ctrl.Stickies = []*StickyNote{{ID: "st-3", Title: "保留便签"}}
	app.stickyWins["st-3"] = nil
	app.quitting = true
	app.handleStickyWindowClose("st-3")
	if onStickiesCalls != 2 || len(ctrl.Stickies) != 1 || ctrl.Stickies[0].ID != "st-3" {
		t.Fatalf("expected quitting close to preserve persisted stickies, calls=%d stickies=%v", onStickiesCalls, ctrl.Stickies)
	}
}

func TestV22FocusNeverRunCardUnifiedStyle(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.Local)
	shellDrop := &drop.Drop{
		ID:          "pipeline-triage",
		Name:        "pipeline-triage",
		Title:       "流水线问题排查",
		Description: "排查本人在途 OE 流水线报错原因与 qa 分支冲突，支持复制结果或一键解决 qa 冲突",
		Engine:      "shell",
		RunScript:   "./scripts/run.sh",
		Output:      drop.OutputSticky,
		Match:       drop.MatchRule{Kinds: []string{"text", "url"}},
		FilePath:    "/tmp/pipeline-triage/DROP.md",
	}
	var launched []string
	ctrl := NewController(Callbacks{
		OnRunPlan: func(plan *drop.Plan) {
			if len(plan.EntryIDs) > 0 {
				launched = append(launched, plan.EntryIDs[0])
			}
		},
	})
	ctrl.Theme = ThemeModePlasma
	ctrl.StageBackdrop = true
	ctrl.Drops = []*drop.Drop{shellDrop}
	ctrl.OpenNodeFocus(shellDrop.ID)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		tt.SetScale(2)
	}
	tt.Frame()

	for _, want := range []string{"节点配置", "未运行", "Shell · 0 Token 脚本", "./scripts/run.sh", "打开 DROP.md", "调整节点", "启动"} {
		if !tt.HasText(want) {
			t.Fatalf("expected unified never-run Focus card to contain %q, texts=%v", want, tt.Texts())
		}
	}
	for _, banned := range []string{"默认模型", "试跑一次"} {
		if tt.HasText(banned) {
			t.Fatalf("expected unified never-run Focus card NOT to contain legacy %q, texts=%v", banned, tt.Texts())
		}
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_focus_never_run_unified_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	if err := tt.Click("启动"); err != nil {
		t.Fatalf("Click(启动) on unified never-run card failed: %v", err)
	}
	if len(launched) != 1 || launched[0] != "pipeline-triage" {
		t.Fatalf("expected clicking 启动 to launch pipeline-triage, got %v", launched)
	}
}

func TestStatsViewEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 14, 17, 0, 0, 0, time.Local)
	d1 := &drop.Drop{
		ID:     "log-triage",
		Name:   "log-triage",
		Title:  "日志巡检",
		Engine: "grok",
		Model:  "grok-4.5",
	}
	d2 := &drop.Drop{
		ID:        "qa-check",
		Name:      "qa-check",
		Title:     "QA 冲突巡检",
		Engine:    "shell",
		RunScript: "./scripts/check.sh",
	}

	records := []runner.RunMetric{
		{TS: now.Add(-2 * time.Hour), DropID: "log-triage", DropTitle: "日志巡检", Kind: "node", Engine: "grok", Model: "grok-4.5", Status: "pass", DurationMs: 22400, Usage: runner.TokenUsage{Input: 12000, Output: 2400, CacheRead: 64000}},
		{TS: now.Add(-3 * time.Hour), DropID: "log-triage", DropTitle: "日志巡检", Kind: "node", Engine: "grok", Model: "grok-4.5", Status: "warn", DurationMs: 41200, Usage: runner.TokenUsage{Input: 10000, Output: 1800, CacheRead: 52000}},
		{TS: now.Add(-1 * time.Hour), DropID: "qa-check", DropTitle: "QA 冲突巡检", Kind: "node", Engine: "shell", Status: "pass", DurationMs: 1800},
		{TS: now.Add(-20 * time.Minute), DropID: "platform-decision", DropTitle: "智能调度", Kind: "decision", Engine: "claude", Model: "haiku", Status: "pass", DurationMs: 1200, Usage: runner.TokenUsage{Input: 500, Output: 120, CostUSD: 0.01}},
		{TS: now.Add(-45 * 24 * time.Hour), DropID: "log-triage", DropTitle: "日志巡检", Kind: "node", Engine: "grok", Model: "grok-4.5", Status: "pass", DurationMs: 15000, Usage: runner.TokenUsage{Input: 8000, Output: 1000}},
	}

	ctrl := NewController(Callbacks{
		OnLoadMetrics: func() []runner.RunMetric { return records },
	})
	ctrl.Theme = ThemeModeMono
	ctrl.Drops = []*drop.Drop{d1, d2}
	ctrl.OpenBoard()

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	// 1. Header Stats icon button opens Stats subview.
	if err := tt.Click("执行统计"); err != nil {
		t.Fatalf("Click(执行统计) failed: %v", err)
	}
	tt.Frame()
	if !ctrl.StatsOpen {
		t.Fatalf("expected StatsOpen=true after clicking header button")
	}
	for _, want := range []string{"统计", "执行次数", "净 Token", "完成率", "平均耗时", "日志巡检", "QA 冲突巡检", "系统调度与节点创建"} {
		if !tt.HasText(want) {
			t.Fatalf("expected stats view to render %q, texts=%v", want, tt.Texts())
		}
	}

	// 2. Toggle formula tooltip and dismiss via Escape before closing Stats view.
	if err := tt.Click("净 Token口径说明"); err != nil {
		t.Fatalf("Click(净 Token口径说明) failed: %v", err)
	}
	tt.Frame()
	if ctrl.StatsTipOpen != "tok" || !tt.HasText("净消耗 = 输入 + 输出 + 缓存写入") {
		t.Fatalf("expected tok formula tooltip open, tip=%q", ctrl.StatsTipOpen)
	}
	ctrl.HandleBoardEscape()
	tt.Frame()
	if ctrl.StatsTipOpen != "" || !ctrl.StatsOpen {
		t.Fatalf("expected first Escape to close tooltip only, tip=%q statsOpen=%v", ctrl.StatsTipOpen, ctrl.StatsOpen)
	}

	// 3. Switch range to "全部" and verify earlier 45d record is included (5 total runs).
	if err := tt.Click("时间窗:全部"); err != nil {
		t.Fatalf("Click(时间窗:全部) failed: %v", err)
	}
	tt.Frame()
	sumAll := ctrl.StatsSnapshot(now)
	if sumAll.TotalRuns != 5 {
		t.Fatalf("expected all-range TotalRuns=5, got %d", sumAll.TotalRuns)
	}

	// 4. Sort by "次数" and verify QA 冲突巡检 / 日志巡检 ordering updates cleanly.
	if err := tt.Click("按次数排序"); err != nil {
		t.Fatalf("Click(按次数排序) failed: %v", err)
	}
	tt.Frame()
	if ctrl.StatsSortKey != "runs" || ctrl.StatsSortAsc {
		t.Fatalf("expected sort by runs desc, got key=%q asc=%v", ctrl.StatsSortKey, ctrl.StatsSortAsc)
	}

	// 5. Clicking a business node row navigates to that node's Focus View.
	if err := tt.Click("日志巡检"); err != nil {
		t.Fatalf("Click(日志巡检) row failed: %v", err)
	}
	tt.Frame()
	if ctrl.StatsOpen || ctrl.BoardViewMode != "focus" || ctrl.SelectedID != "log-triage" {
		t.Fatalf("expected row click to enter Focus View for log-triage, statsOpen=%v mode=%q selected=%q", ctrl.StatsOpen, ctrl.BoardViewMode, ctrl.SelectedID)
	}

	// 6. Second Escape from Stats subview returns to board overview.
	ctrl.OpenStats(now)
	ctrl.HandleBoardEscape()
	if ctrl.StatsOpen {
		t.Fatalf("expected HandleBoardEscape to close StatsOpen")
	}
}

func TestV22StockQuoteBlockRenderAndToggle(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 5, 0, 0, time.Local)
	d := &drop.Drop{
		ID:         "a-stock-quote",
		Name:       "a-stock-quote",
		Title:      "A股实时行情",
		Engine:     "shell",
		RunScript:  "./scripts/run.sh",
		Output:     "sticky",
		Card:       "quote",
		CardBlocks: []string{"quote", "kv"},
	}

	intraday := []runner.QuotePoint{
		{Time: "09:30", Price: 15.10, Avg: 15.10, Volume: 113430},
		{Time: "09:45", Price: 14.88, Avg: 14.98, Volume: 185000},
		{Time: "10:00", Price: 14.62, Avg: 14.84, Volume: 162000},
		{Time: "10:15", Price: 14.45, Avg: 14.70, Volume: 138000},
		{Time: "10:30", Price: 14.18, Avg: 14.56, Volume: 194000},
		{Time: "10:45", Price: 13.55, Avg: 14.38, Volume: 210000},
		{Time: "11:00", Price: 13.12, Avg: 14.21, Volume: 245000},
		{Time: "11:15", Price: 12.95, Avg: 14.05, Volume: 188000},
		{Time: "11:30", Price: 13.24, Avg: 13.98, Volume: 132000},
		{Time: "13:15", Price: 13.48, Avg: 13.94, Volume: 141000},
		{Time: "13:30", Price: 13.66, Avg: 13.92, Volume: 155000},
		{Time: "13:45", Price: 13.52, Avg: 13.90, Volume: 128000},
		{Time: "14:00", Price: 13.71, Avg: 13.89, Volume: 149000},
		{Time: "14:15", Price: 13.95, Avg: 13.91, Volume: 173000},
		{Time: "14:30", Price: 13.88, Avg: 13.92, Volume: 162000},
		{Time: "14:45", Price: 13.79, Avg: 13.90, Volume: 158000},
		{Time: "15:00", Price: 13.82, Avg: 13.90, Volume: 192000},
	}
	candles := []runner.QuoteCandle{
		{Date: "2026-11-24", Open: 11.12, High: 11.48, Low: 10.95, Close: 11.35, Volume: 610000},
		{Date: "2026-11-25", Open: 11.36, High: 11.82, Low: 11.22, Close: 11.74, Volume: 740000},
		{Date: "2026-11-26", Open: 11.70, High: 11.95, Low: 11.40, Close: 11.52, Volume: 690000},
		{Date: "2026-11-27", Open: 11.50, High: 12.18, Low: 11.45, Close: 12.04, Volume: 890000},
		{Date: "2026-11-30", Open: 12.08, High: 12.66, Low: 11.92, Close: 12.48, Volume: 1120000},
		{Date: "2026-12-01", Open: 12.45, High: 12.90, Low: 12.18, Close: 12.31, Volume: 980000},
		{Date: "2026-12-02", Open: 12.30, High: 13.10, Low: 12.22, Close: 12.95, Volume: 1260000},
		{Date: "2026-12-03", Open: 12.98, High: 13.58, Low: 12.74, Close: 13.42, Volume: 1450000},
		{Date: "2026-12-04", Open: 13.40, High: 13.96, Low: 13.12, Close: 13.28, Volume: 1310000},
		{Date: "2026-12-07", Open: 13.25, High: 14.12, Low: 13.08, Close: 13.86, Volume: 1680000},
		{Date: "2026-12-08", Open: 13.90, High: 14.55, Low: 13.65, Close: 14.32, Volume: 1940000},
		{Date: "2026-12-09", Open: 14.35, High: 14.88, Low: 13.95, Close: 14.10, Volume: 1810000},
		{Date: "2026-12-10", Open: 14.12, High: 14.68, Low: 13.84, Close: 14.48, Volume: 1750000},
		{Date: "2026-12-11", Open: 14.50, High: 14.92, Low: 14.02, Close: 14.22, Volume: 1890000},
		{Date: "2026-12-14", Open: 15.10, High: 15.11, Low: 12.80, Close: 13.82, Volume: 2777058},
	}

	blocks := []runner.CardBlock{
		{
			Type: "quote",
			Quote: &runner.QuoteBlock{
				Symbol:       "600519.SH",
				Name:         "贵州茅台",
				Market:       "A股 · 深证主板",
				MarketColor:  "cn",
				Status:       "已收盘",
				QuoteTime:    "12-14 15:00",
				Price:        13.82,
				PrevClose:    14.22,
				Change:       -0.40,
				ChangePct:    -2.81,
				Open:         15.10,
				High:         15.11,
				Low:          12.80,
				Turnover:     "37.27亿",
				TurnoverRate: "41.98%",
				Amplitude:    "16.24%",
				PE:           "亏损(-89.7)",
				MarketCap:    "91.43亿",
				Intraday:     intraday,
				Candles:      candles,
			},
		},
		{
			Type:  "kv",
			Title: "盘口与估值快照",
			Items: []runner.KVItem{
				{Key: "买一 / 卖一", Value: "13.82 (412手) / 13.83 (188手)"},
				{Key: "外盘 / 内盘", Value: "136.4万手 / 141.3万手"},
				{Key: "涨停 / 跌停", Value: "15.64 / 12.80"},
				{Key: "流通 / 总市值", Value: "87.84亿 / 91.43亿"},
			},
		},
	}
	contentMD := "### 贵州茅台 (600519.SH) · 五档盘口\n- **时间**：`12-14 15:00` · **昨收**：`14.22` · **今开**：`15.10`\n\n| 买盘 | 价/手 | 卖盘 | 价/手 |\n| :--- | :--- | :--- | :--- |\n| 买1 | `13.82` / 412 | 卖1 | `13.83` / 188 |\n| 买2 | `13.81` / 265 | 卖2 | `13.84` / 310 |\n| 买3 | `13.80` / 580 | 卖3 | `13.85` / 425 |\n| 买4 | `13.79` / 190 | 卖4 | `13.86` / 240 |\n| 买5 | `13.78` / 320 | 卖5 | `13.87` / 510 |\n"

	ctrl := NewController(Callbacks{})
	ctrl.Drops = []*drop.Drop{d}
	ctrl.Theme = ThemeModePlasma

	makeNote := func(id, tier string) *StickyNote {
		return &StickyNote{
			ID:        id,
			DropID:    d.ID,
			Title:     d.Title,
			Tier:      tier,
			Expanded:  tier != TierPeek,
			Status:    "pass",
			Passed:    true,
			Headline:  "贵州茅台 现价 13.82 (-2.81%) · 成交 37.27亿",
			Metric:    "-2.81%",
			Blocks:    cloneCardBlocks(blocks),
			Content:   contentMD,
			UpdatedAt: now,
		}
	}

	peekNote := makeNote("q-peek", TierPeek)
	pw, ph := StickyDimensionsForNote(peekNote)
	peekTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, peekNote)
	}, pw, ph, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		peekTT.SetScale(2)
	}
	peekTT.Frame()
	for _, want := range []string{"贵州茅台", "600519.SH", "13.82", "-2.81%"} {
		if !peekTT.HasText(want) {
			t.Fatalf("expected Peek quote card to render %q, texts=%v", want, peekTT.Texts())
		}
	}

	stdNote := makeNote("q-std", TierStandard)
	sw, sh := StickyDimensionsForNote(stdNote)
	stdTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, stdNote)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		stdTT.SetScale(2)
	}
	stdTT.Frame()
	for _, want := range []string{"贵州茅台", "600519.SH", "13.82", "-2.81%", "分时", "日K", "37.27亿", "41.98%"} {
		if !stdTT.HasText(want) {
			t.Fatalf("expected Standard quote card to render %q, texts=%v", want, stdTT.Texts())
		}
	}

	// Render side-by-side Peek + Standard 2x PNG proof.
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		pImg := peekTT.Image()
		sImg := stdTT.Image()
		gapPx := 36
		padPx := 28
		compW := pImg.Bounds().Dx() + sImg.Bounds().Dx() + gapPx + padPx*2
		compH := sImg.Bounds().Dy() + padPx*2
		if pImg.Bounds().Dy()+padPx*2 > compH {
			compH = pImg.Bounds().Dy() + padPx*2
		}
		comp := image.NewRGBA(image.Rect(0, 0, compW, compH))
		for y := 0; y < compH; y++ {
			for x := 0; x < compW; x++ {
				comp.Set(x, y, color.RGBA{R: 9, G: 10, B: 13, A: 255})
			}
		}
		pRect := image.Rect(padPx, padPx, padPx+pImg.Bounds().Dx(), padPx+pImg.Bounds().Dy())
		draw.Draw(comp, pRect, pImg, pImg.Bounds().Min, draw.Over)
		sx := padPx + pImg.Bounds().Dx() + gapPx
		sRect := image.Rect(sx, padPx, sx+sImg.Bounds().Dx(), padPx+sImg.Bounds().Dy())
		draw.Draw(comp, sRect, sImg, sImg.Bounds().Min, draw.Over)
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_stock_quote_peek_std_2x.png")); err == nil {
			_ = png.Encode(f, comp)
			_ = f.Close()
		}
	}

	// Toggle Standard quote card to 日K mode and verify state + visual proof.
	if err := stdTT.Click("日K"); err != nil {
		t.Fatalf("Click(日K) failed: %v", err)
	}
	stdTT.Frame()
	if gotMode := ctrl.QuoteMode("sticky:q-std"); gotMode != "kline" {
		t.Fatalf("expected QuoteMode(sticky:q-std)=kline after clicking 日K, got %q", gotMode)
	}
	if !stdTT.HasText("近15日K线 · 黄线MA5") {
		t.Fatalf("expected kline legend after toggle, texts=%v", stdTT.Texts())
	}
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_stock_quote_kline_2x.png")); err == nil {
			_ = png.Encode(f, stdTT.Image())
			_ = f.Close()
		}
	}

	// Also render early-session 09:35 7-point data on Wide tier to prove non-chunky bars and crisp % change badge.
	morningBlocks := cloneCardBlocks(blocks)
	morningBlocks[0].Quote.Status = "交易中"
	morningBlocks[0].Quote.QuoteTime = "12-15 09:35"
	morningBlocks[0].Quote.Price = 13.03
	morningBlocks[0].Quote.PrevClose = 13.82
	morningBlocks[0].Quote.Change = -0.79
	morningBlocks[0].Quote.ChangePct = -5.72
	morningBlocks[0].Quote.Open = 13.41
	morningBlocks[0].Quote.High = 13.80
	morningBlocks[0].Quote.Low = 13.01
	morningBlocks[0].Quote.Turnover = "5.23亿"
	morningBlocks[0].Quote.TurnoverRate = "5.89%"
	morningBlocks[0].Quote.Amplitude = "5.72%"
	morningBlocks[0].Quote.PE = "474.98"
	morningBlocks[0].Quote.MarketCap = "86.20亿"
	morningBlocks[0].Quote.Intraday = []runner.QuotePoint{
		{Time: "09:30", Price: 13.41, Avg: 13.41, Volume: 48611},
		{Time: "09:31", Price: 13.40, Avg: 13.515, Volume: 139546},
		{Time: "09:32", Price: 13.50, Avg: 13.508, Volume: 57220},
		{Time: "09:33", Price: 13.44, Avg: 13.504, Volume: 32126},
		{Time: "09:34", Price: 13.23, Avg: 13.454, Volume: 61907},
		{Time: "09:35", Price: 13.40, Avg: 13.444, Volume: 27644},
		{Time: "09:36", Price: 13.03, Avg: 13.431, Volume: 22293},
	}

	// Wide tier (672px dual-column: quote + kv left, 5-level orderbook right).
	wideNote := makeNote("q-wide", TierWide)
	wideNote.Headline = "贵州茅台 现价 13.03 (-5.72%) · 成交 5.23亿"
	wideNote.Metric = "-5.72%"
	wideNote.Blocks = morningBlocks
	ww, wh := StickyDimensionsForNote(wideNote)
	wideTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, wideNote)
	}, ww, wh, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		wideTT.SetScale(2)
	}
	wideTT.Frame()
	for _, want := range []string{"贵州茅台", "600519.SH", "13.03", "-0.79", "-5.72%", "买1", "卖1", "盘口与估值快照"} {
		if !wideTT.HasText(want) {
			t.Fatalf("expected Wide quote card to render %q, texts=%v", want, wideTT.Texts())
		}
	}
	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_stock_quote_wide_2x.png")); err == nil {
			_ = png.Encode(f, wideTT.Image())
			_ = f.Close()
		}
	}
}

func TestEditNodeHistoryLatestToggleAndCollapse(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 40, 0, 0, time.Local)
	d := &drop.Drop{
		ID:      "a-stock-quote",
		Name:    "a-stock-quote",
		Title:   "A股实时行情",
		Engine:  "shell",
		Output:  drop.OutputSticky,
		History: drop.HistoryAll,
	}

	var savedPatch drop.ConfigPatch
	var saveCalled bool
	ctrl := NewController(Callbacks{
		OnUpdateDropConfig: func(target *drop.Drop, patch drop.ConfigPatch) error {
			saveCalled = true
			savedPatch = patch
			target.History = patch.History
			return nil
		},
	})
	ctrl.Theme = ThemeModePlasma
	ctrl.Drops = []*drop.Drop{d}
	ctrl.SetRunHistory([]runner.RunHistoryRecord{
		{Key: "r3", DropID: d.ID, Title: d.Title, Time: now.Add(-1 * time.Minute), Status: "pass", Passed: true, Headline: "run-3"},
		{Key: "r2", DropID: d.ID, Title: d.Title, Time: now.Add(-10 * time.Minute), Status: "pass", Passed: true, Headline: "run-2"},
		{Key: "r1", DropID: d.ID, Title: d.Title, Time: now.Add(-20 * time.Minute), Status: "pass", Passed: true, Headline: "run-1"},
	})
	if len(ctrl.NodeHistoryFor(d.ID)) != 3 {
		t.Fatalf("expected 3 initial history items, got %d", len(ctrl.NodeHistoryFor(d.ID)))
	}

	ctrl.OpenEditNode(d.ID)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	for _, want := range []string{"运行历史", "保留历史", "仅留最新 1 条"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Edit Node view to render %q, texts=%v", want, tt.Texts())
		}
	}

	if err := tt.Click("运行历史:仅留最新 1 条"); err != nil {
		t.Fatalf("Click(仅留最新 1 条) failed: %v", err)
	}
	tt.Frame()
	if !ctrl.IsEditNodeDirty() {
		t.Fatal("expected IsEditNodeDirty()=true after toggling history mode")
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		tt.SetScale(2)
		tt.Frame()
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_edit_node_history_toggle_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
		tt.SetScale(1)
	}

	if err := tt.Click("保存节点配置"); err != nil {
		t.Fatalf("Click(保存节点配置) failed: %v", err)
	}
	if !saveCalled || savedPatch.History != drop.HistoryLatest {
		t.Fatalf("expected ConfigPatch.History=latest, saved=%v patch=%+v", saveCalled, savedPatch)
	}
	if hist := ctrl.NodeHistoryFor(d.ID); len(hist) != 1 || hist[0].Headline != "run-3" {
		t.Fatalf("expected strictly 1 newest history record (run-3) after saving latest mode, got %+v", hist)
	}
}

func TestV22FocusCardWithQuoteAndMultiRowParamsNeverClipsFooter(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 46, 0, 0, time.Local)
	d := &drop.Drop{
		ID:         "a-stock-quote",
		Name:       "a-stock-quote",
		Title:      "A股实时行情",
		Engine:     "shell",
		RunScript:  "./scripts/run.sh",
		Output:     drop.OutputSticky,
		History:    drop.HistoryLatest,
		Card:       "quote",
		CardBlocks: []string{"quote", "kv"},
		Params: []drop.ParamSpec{
			{
				Key:     "stock",
				Label:   "股票",
				Default: "贵州茅台",
				Options: []string{"贵州茅台", "宁德时代", "比亚迪", "中际旭创"},
			},
		},
	}

	ctrl := NewController(Callbacks{})
	ctrl.Theme = ThemeModePlasma
	ctrl.Drops = []*drop.Drop{d}
	ctrl.OpenBoard()
	ctrl.FocusRootID = d.ID
	ctrl.SelectedID = d.ID
	ctrl.BoardViewMode = "focus"
	ctrl.SetRunHistory([]runner.RunHistoryRecord{
		{
			Key:      "r-0946",
			DropID:   d.ID,
			Title:    d.Title,
			Time:     now,
			Status:   "pass",
			Passed:   true,
			Metric:   "-9.41%",
			Headline: "贵州茅台 现价 12.52 (-9.41%) · 成交 11.34亿",
			Summary:  []string{"昨收 13.82", "今开 13.41"},
			Blocks: []runner.CardBlock{
				{
					Type: "quote",
					Quote: &runner.QuoteBlock{
						Symbol:       "600519.SH",
						Name:         "贵州茅台",
						Market:       "A股 · 深证主板",
						MarketColor:  "cn",
						Status:       "交易中",
						QuoteTime:    "12-15 09:46",
						Price:        12.52,
						PrevClose:    13.82,
						Change:       -1.30,
						ChangePct:    -9.41,
						Open:         13.41,
						High:         13.80,
						Low:          12.44,
						Turnover:     "11.34亿",
						TurnoverRate: "13.21%",
						Amplitude:    "9.84%",
						PE:           "456.39",
						MarketCap:    "82.83亿",
						Intraday: []runner.QuotePoint{
							{Time: "09:30", Price: 13.41, Avg: 13.41, Volume: 48611},
							{Time: "09:34", Price: 13.23, Avg: 13.45, Volume: 61907},
							{Time: "09:38", Price: 12.73, Avg: 13.31, Volume: 53655},
							{Time: "09:42", Price: 12.44, Avg: 13.09, Volume: 94045},
							{Time: "09:46", Price: 12.52, Avg: 12.98, Volume: 16093},
						},
						Candles: []runner.QuoteCandle{
							{Date: "2026-12-11", Open: 14.14, High: 15.20, Low: 13.78, Close: 14.22, Volume: 3131841},
							{Date: "2026-12-14", Open: 15.10, High: 15.11, Low: 12.80, Close: 13.82, Volume: 2777058},
							{Date: "2026-12-15", Open: 13.41, High: 13.80, Low: 12.44, Close: 12.51, Volume: 874677},
						},
					},
				},
				{
					Type:  "kv",
					Title: "盘口与估值快照",
					Items: []runner.KVItem{
						{Key: "买一 / 卖一", Value: "12.50 (650手) / 12.52 (407手)"},
						{Key: "成交量 / 额", Value: "87.36万手 · 11.34亿"},
					},
				},
			},
			LogPath: "/tmp/20261215-094604-a-stock-quote.md",
		},
	})

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	if strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")) != "" {
		tt.SetScale(2)
	}
	tt.Frame()

	for _, want := range []string{"贵州茅台", "600519.SH", "12.52", "-9.41%", "分时", "日K", "股票: 贵州茅台", "股票: 中际旭创"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Focus card to render %q, texts=%v", want, tt.Texts())
		}
	}

	// Assert footer CTAs and parameter chips stay completely unclipped inside the Focus output card bounds.
	reRunRect, okRun := tt.Find("重新运行")
	pinRect, okPin := tt.Find("钉到桌面")
	if !okRun || !okPin {
		t.Fatalf("expected Focus footer buttons 重新运行 & 钉到桌面, okRun=%v okPin=%v texts=%v", okRun, okPin, tt.Texts())
	}
	if reRunRect.Y+reRunRect.H > float32(BoardHeight)-20 || pinRect.Y+pinRect.H > float32(BoardHeight)-20 || pinRect.H < 24 {
		t.Fatalf("expected Focus footer completely unclipped above board bottom, rerun=%+v pin=%+v", reRunRect, pinRect)
	}

	if proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR")); proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "proof_v22_focus_stock_quote_no_clip_2x.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
}

func TestDropsWatchOptionsIsRecursive(t *testing.T) {
	opts := dropsWatchOptions()
	if !opts.Recursive {
		t.Fatalf("expected dropsWatchOptions().Recursive=true so DROP.md edits inside subdirectories hot-reload")
	}
	if opts.Debounce <= 0 {
		t.Fatalf("expected positive Debounce, got %v", opts.Debounce)
	}
}

func makeLiveStockTestDrop() *drop.Drop {
	return &drop.Drop{
		ID:     "a-stock-quote",
		Name:   "a-stock-quote",
		Title:  "A股实时行情",
		Card:   "quote",
		Output: drop.OutputSticky,
		LiveBlocks: []drop.LiveBlockSpec{
			{
				ID:           "stock-live",
				Blocks:       []string{"quote", "kv"},
				Source:       "./scripts/run.sh",
				Trigger:      []string{"open", "interval", "manual"},
				Interval:     "15s",
				Cooldown:     "3s",
				TimeoutSec:   5,
				UpdateHeader: true,
				Place:        "replace",
			},
		},
	}
}

func TestLiveBlocksMultiStickyIsolation(t *testing.T) {
	stickiesChanged := 0
	var manualCalls []string
	ctrl := NewController(Callbacks{
		OnStickiesChange: func(_ []*StickyNote) {
			stickiesChanged++
		},
		OnRefreshLiveBlock: func(scopeKey, dropID, blockID, reason string, params map[string]string, inputText string, _ []string) {
			manualCalls = append(manualCalls, fmt.Sprintf("%s|%s|%s|%s|%s", scopeKey, dropID, blockID, params["stock"], inputText))
		},
	})
	d := makeLiveStockTestDrop()
	ctrl.Drops = []*drop.Drop{d}

	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local)
	noteSH := &StickyNote{
		ID:        "st-sh",
		DropID:    d.ID,
		Title:     d.Title,
		Metric:    "0.00%",
		Headline:  "旧上证Headline",
		Tier:      TierStandard,
		Passed:    true,
		Status:    "pass",
		Params:    map[string]string{"stock": "上证指数"},
		InputText: "000001.SH",
		CreatedAt: t0,
		UpdatedAt: t0,
	}
	noteDF := &StickyNote{
		ID:        "st-df",
		DropID:    d.ID,
		Title:     d.Title,
		Metric:    "0.00%",
		Headline:  "旧示例Headline",
		Tier:      TierStandard,
		Passed:    true,
		Status:    "pass",
		Params:    map[string]string{"stock": "示例科技"},
		InputText: "300001.SZ",
		CreatedAt: t0,
		UpdatedAt: t0,
	}
	ctrl.Stickies = []*StickyNote{noteSH, noteDF}

	t1 := t0.Add(2 * time.Minute)
	ctrl.ApplyLiveBlockResult(StickyScopeKey(noteSH.ID), "stock-live", runner.LiveBlockResult{
		BlockID:  "stock-live",
		Metric:   "+0.42%",
		Headline: "上证指数 3392.18",
		Blocks: []runner.CardBlock{{
			Type:  "quote",
			Quote: &runner.QuoteBlock{Symbol: "000001.SH", Name: "上证指数", Price: 3392.18, PrevClose: 3378.00, Change: 14.18, ChangePct: 0.42},
		}},
	}, nil, t1)
	ctrl.ApplyLiveBlockResult(StickyScopeKey(noteDF.ID), "stock-live", runner.LiveBlockResult{
		BlockID:  "stock-live",
		Metric:   "+4.85%",
		Headline: "示例科技 16.42",
		Blocks: []runner.CardBlock{{
			Type:  "quote",
			Quote: &runner.QuoteBlock{Symbol: "300001.SZ", Name: "示例科技", Price: 16.42, PrevClose: 15.66, Change: 0.76, ChangePct: 4.85},
		}},
	}, nil, t1)

	if stickiesChanged != 0 {
		t.Fatalf("live updates must NEVER trigger stickies persistence, got %d calls", stickiesChanged)
	}
	if noteSH.Metric != "0.00%" || noteDF.Metric != "0.00%" {
		t.Fatalf("live updates must NOT mutate persisted StickyNote structs")
	}

	// Render noteDF and click its manual refresh button -> verifies exact card context isolation.
	wPx, hPx := StickyDimensionsForNote(noteDF)
	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, noteDF)
	}, wPx, hPx, ui.TesterOptions{Dark: true, Now: t1})
	tt.Frame()

	for _, want := range []string{"示例科技", "300001.SZ", "16.42", "+4.85%", "10:02"} {
		if !tt.HasText(want) {
			t.Fatalf("expected 示例科技 live sticky to show %q, texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("上证指数") {
		t.Fatalf("cross-talk detected: 示例科技 sticky rendered 上证指数, texts=%v", tt.Texts())
	}

	tt.Click("立即刷新:stock-live")
	if len(manualCalls) != 1 || manualCalls[0] != "sticky:st-df|a-stock-quote|stock-live|示例科技|300001.SZ" {
		t.Fatalf("expected card-scoped manual refresh for 示例科技, got %v", manualCalls)
	}
}

func TestLiveBlocksStaleWhileRevalidateAndNoop(t *testing.T) {
	ctrl := NewController(Callbacks{})
	d := makeLiveStockTestDrop()
	ctrl.Drops = []*drop.Drop{d}
	sk := FocusScopeKey(d.ID)
	t1 := time.Date(2026, 12, 15, 10, 15, 0, 0, time.Local)

	ctrl.ApplyLiveBlockResult(sk, "stock-live", runner.LiveBlockResult{
		BlockID: "stock-live",
		Metric:  "+1.25%",
		Blocks: []runner.CardBlock{{
			Type:  "quote",
			Quote: &runner.QuoteBlock{Symbol: "000001.SH", Name: "上证指数", Price: 3420.50, PrevClose: 3378.00, Change: 42.50, ChangePct: 1.25},
		}},
	}, nil, t1)

	// Noop 3 minutes later leaves previous data & 10:15 timestamp untouched.
	ctrl.ApplyLiveBlockResult(sk, "stock-live", runner.LiveBlockResult{BlockID: "stock-live", Noop: true}, nil, t1.Add(3*time.Minute))
	card := ResultCardData{DropID: d.ID, Title: d.Title, Metric: "0.00%"}
	ctrl.ApplyLiveOverlay(d, &card, sk, false, nil, "", nil)
	if card.UpdatedHHMM != "10:15" || len(card.Blocks) != 1 || card.Blocks[0].Quote.Price != 3420.50 {
		t.Fatalf("expected noop to preserve 10:15 quote data, got %+v", card)
	}

	// Offline/error keeps SWR data while marking Offline=true with error tooltip.
	ctrl.ApplyLiveBlockResult(sk, "stock-live", runner.LiveBlockResult{}, fmt.Errorf("network timeout (5s)"), t1.Add(5*time.Minute))
	cardErr := ResultCardData{DropID: d.ID, Title: d.Title}
	ctrl.ApplyLiveOverlay(d, &cardErr, sk, false, nil, "", nil)
	if len(cardErr.Blocks) != 1 || cardErr.Blocks[0].Quote.Price != 3420.50 {
		t.Fatalf("SWR failure: expected previous quote data preserved, got %+v", cardErr.Blocks)
	}
	badge, ok := cardErr.LiveBadges[0]
	if !ok || !badge.Offline || !strings.Contains(badge.ErrorText, "timeout") || badge.UpdatedHHMM != "10:15" {
		t.Fatalf("expected offline badge with preserved HH:MM and error text, got %+v ok=%v", badge, ok)
	}
}

func TestLiveBlocksHistoricalSnapshotReadOnly(t *testing.T) {
	ctrl := NewController(Callbacks{})
	d := makeLiveStockTestDrop()
	ctrl.Drops = []*drop.Drop{d}
	sk := FocusScopeKey(d.ID)
	t1 := time.Date(2026, 12, 15, 14, 30, 0, 0, time.Local)

	ctrl.ApplyLiveBlockResult(sk, "stock-live", runner.LiveBlockResult{
		BlockID: "stock-live",
		Metric:  "+9.99%",
		Blocks: []runner.CardBlock{{
			Type:  "quote",
			Quote: &runner.QuoteBlock{Symbol: "000001.SH", Name: "实时覆盖", Price: 9999.0},
		}},
	}, nil, t1)

	histCard := ResultCardData{
		DropID:      d.ID,
		Title:       d.Title,
		Metric:      "-0.50%",
		UpdatedHHMM: "09:45",
		Blocks: []runner.CardBlock{{
			Type:  "quote",
			Quote: &runner.QuoteBlock{Symbol: "000001.SH", Name: "历史快照", Price: 3350.0},
		}},
	}
	ctrl.ApplyLiveOverlay(d, &histCard, sk, true, nil, "", nil)
	if histCard.Metric != "-0.50%" || histCard.UpdatedHHMM != "09:45" || histCard.Blocks[0].Quote.Name != "历史快照" || len(histCard.LiveBadges) != 0 {
		t.Fatalf("historical snapshot was modified by live overlay: %+v", histCard)
	}
}

func TestLiveBlocksVisualRender(t *testing.T) {
	ctrl := NewController(Callbacks{})
	d := makeLiveStockTestDrop()
	ctrl.Drops = []*drop.Drop{d}
	t0 := time.Date(2026, 12, 15, 10, 32, 0, 0, time.Local)

	note := &StickyNote{
		ID:         "st-vis",
		DropID:     d.ID,
		Title:      d.Title,
		CardPreset: "quote",
		Tier:       TierStandard,
		Passed:     true,
		Status:     "pass",
		Params:     map[string]string{"stock": "上证指数"},
		CreatedAt:  t0,
		UpdatedAt:  t0,
	}
	ctrl.Stickies = []*StickyNote{note}
	sk := StickyScopeKey(note.ID)

	ctrl.ApplyLiveBlockResult(sk, "stock-live", runner.LiveBlockResult{
		BlockID: "stock-live",
		Metric:  "+1.18%",
		Blocks: []runner.CardBlock{
			{
				Type: "quote",
				Quote: &runner.QuoteBlock{
					Symbol:      "000001.SH",
					Name:        "上证指数",
					Market:      "指数 · 上交所",
					Status:      "盘中交易",
					QuoteTime:   "10:32",
					Price:       3412.64,
					PrevClose:   3372.84,
					Change:      39.80,
					ChangePct:   1.18,
					Open:        3379.10,
					High:        3418.22,
					Low:         3375.40,
					Turnover:    "4862亿",
					Amplitude:   "1.27%",
					MarketColor: "cn",
					Intraday: []runner.QuotePoint{
						{Time: "09:30", Price: 3379.10, Avg: 3379.10, Volume: 12000},
						{Time: "09:45", Price: 3388.40, Avg: 3384.00, Volume: 14500},
						{Time: "10:00", Price: 3396.20, Avg: 3388.20, Volume: 13200},
						{Time: "10:15", Price: 3404.80, Avg: 3393.50, Volume: 15800},
						{Time: "10:32", Price: 3412.64, Avg: 3398.90, Volume: 18400},
					},
				},
			},
			{
				Type:  "kv",
				Title: "核心指标",
				Items: []runner.KVItem{
					{Key: "今开 / 昨收", Value: "3379.10 / 3372.84"},
					{Key: "成交额", Value: "4862 亿"},
				},
			},
		},
	}, nil, t0)

	wPx, hPx := StickyDimensionsForNote(note)
	ttLive := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, wPx, hPx, ui.TesterOptions{Dark: true, Now: t0})
	proofDir := strings.TrimSpace(os.Getenv("ONEDROP_RENDER_PROOF_DIR"))
	if proofDir != "" {
		ttLive.SetScale(2)
	}
	ttLive.Frame()
	if !ttLive.HasText("上证指数") || !ttLive.HasText("3412.64") || !ttLive.HasText("10:32") {
		t.Fatalf("expected live quote badge & chart rendered, texts=%v", ttLive.Texts())
	}
	if proofDir != "" {
		_ = os.MkdirAll(proofDir, 0o755)
		if f, err := os.Create(filepath.Join(proofDir, "live_block_quote_2x.png")); err == nil {
			_ = png.Encode(f, ttLive.Image())
			_ = f.Close()
		}
	}

	// Now simulate offline/timeout error while preserving SWR chart & rendering amber 离线 badge.
	ctrl.ApplyLiveBlockResult(sk, "stock-live", runner.LiveBlockResult{}, fmt.Errorf("live script timeout (5s)"), t0.Add(15*time.Second))
	ttOff := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, wPx, hPx, ui.TesterOptions{Dark: true, Now: t0.Add(15 * time.Second)})
	if proofDir != "" {
		ttOff.SetScale(2)
	}
	ttOff.Frame()
	if !ttOff.HasText("10:32 · 离线") || !ttOff.HasText("3412.64") {
		t.Fatalf("expected SWR preserved quote + amber 10:32 · 离线 badge, texts=%v", ttOff.Texts())
	}
	if proofDir != "" {
		if f, err := os.Create(filepath.Join(proofDir, "live_block_offline_swr_2x.png")); err == nil {
			_ = png.Encode(f, ttOff.Image())
			_ = f.Close()
		}
	}
}

func TestDiagnosticReportAndForgeErrorBanner(t *testing.T) {
	tmp := t.TempDir()
	dropsDir := filepath.Join(tmp, "drops")
	logsDir := filepath.Join(tmp, "logs")
	runtimeDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(filepath.Join(dropsDir, "broken-node"), 0o755)
	_ = os.MkdirAll(logsDir, 0o755)
	_ = os.MkdirAll(runtimeDir, 0o755)
	_ = os.WriteFile(filepath.Join(dropsDir, "broken-node", "DROP.md"), []byte("---\nname: broken-node\ntitle: 坏节点\nengine: bogus\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "config.yaml"), []byte("decision_agent: claude\ndefault_agent: grok\nvars:\n  workspace: /tmp\n"), 0o644)
	logFile, wErr := runner.WriteRunLog(logsDir, runner.RunRequest{
		PlanID: "forge",
		RunID:  "abcd",
		Drop:   &drop.Drop{ID: "forge-drop", Title: "新建节点"},
	}, "claude", "", false, runner.DropResult{
		Status:        "fail",
		Headline:      "新建节点 失败",
		FailureReason: "timeout",
	}, nil, "raw-stderr")
	if wErr != nil || logFile == "" {
		t.Fatalf("WriteRunLog failed: %v", wErr)
	}

	cfg := Config{
		ConfigPath:   filepath.Join(tmp, "config.yaml"),
		DropsDir:     dropsDir,
		LogsDir:      logsDir,
		RuntimeDir:   runtimeDir,
		RegistryPath: filepath.Join(tmp, "registry.yaml"),
		StickiesPath: filepath.Join(runtimeDir, "stickies.json"),
	}
	rep := BuildDiagnosticReport(context.Background(), cfg, DiagnosticOptions{})
	if len(rep.Validation.Errors) == 0 || len(rep.RecentFailures) != 1 || rep.RecentFailures[0].DropID != "forge-drop" {
		t.Fatalf("expected validation error & forge failure log captured, got %+v", rep)
	}
	prompt := FormatAgentPrompt(rep, "新建节点报错: invalid forge JSON")
	for _, want := range []string{"~/.onedrop/config.yaml", "给 AI Agent 的全量排障地图", "broken-node", logFile, "invalid forge JSON", "onedrop doctor --ping"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected agent prompt to contain %q, got:\n%s", want, prompt)
		}
	}

	// Render Forge screen with ForgeError and verify "复制给 Agent 排查" invokes callback with error + log path.
	var copiedHint, openedLog string
	ctrl := NewController(Callbacks{
		OnOpenPath:       func(p string) { openedLog = p },
		OnCopyDiagnostic: func(h string) { copiedHint = h },
	})
	ctrl.BoardOpen = true
	ctrl.ForgeOpen = true
	ctrl.ForgeError = "forge agent failed: timeout"
	ctrl.ForgeLogPath = logFile

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: time.Now()})
	tt.Frame()
	if !tt.HasText("forge agent failed: timeout") || !tt.HasText("查看日志") || !tt.HasText("复制给 Agent 排查") {
		t.Fatalf("expected Forge error banner buttons, texts=%v", tt.Texts())
	}
	tt.Click("查看失败详情日志")
	if openedLog != logFile {
		t.Fatalf("expected 查看日志 click to open %q, got %q", logFile, openedLog)
	}
	tt.Click("复制完整诊断包发给自己的 AI Agent")
	if !strings.Contains(copiedHint, "forge agent failed: timeout") || !strings.Contains(copiedHint, logFile) {
		t.Fatalf("expected CopyDiagnostic hint with error & logPath, got %q", copiedHint)
	}
}

func TestUninstallKeepDataVsPurgeAll(t *testing.T) {
	setupFakeInstall := func(t *testing.T) (Config, string, string, string, string, string) {
		t.Helper()
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		appDir := filepath.Join(tmp, "Applications", "OneDrop.app")
		binDir := filepath.Join(home, ".local", "bin")
		dataDir := filepath.Join(home, ".onedrop")
		dropsDir := filepath.Join(dataDir, "drops")
		logsDir := filepath.Join(dataDir, "logs")
		runtimeDir := filepath.Join(dataDir, "runtime")
		devSkillTarget := filepath.Join(tmp, "dev-repo", "skills", "onedrop-workflow")
		skillLink := filepath.Join(home, ".agents", "skills", "onedrop-workflow")

		_ = os.MkdirAll(filepath.Join(appDir, "Contents", "MacOS"), 0o755)
		_ = os.WriteFile(filepath.Join(appDir, "Contents", "MacOS", "OneDrop"), []byte("bin"), 0o755)
		_ = os.MkdirAll(binDir, 0o755)
		cliLink := filepath.Join(binDir, "onedrop")
		_ = os.Symlink(filepath.Join(appDir, "Contents", "MacOS", "OneDrop"), cliLink)

		_ = os.MkdirAll(filepath.Join(dropsDir, "my-drop"), 0o755)
		_ = os.WriteFile(filepath.Join(dropsDir, "my-drop", "DROP.md"), []byte("---\nname: my-drop\ntitle: 测试\ndescription: d\n---\n## Process\nok\n"), 0o644)
		_ = os.MkdirAll(logsDir, 0o755)
		_ = os.WriteFile(filepath.Join(logsDir, "20261215-120000-my-drop-abcd.md"), []byte("log"), 0o644)
		_ = os.MkdirAll(runtimeDir, 0o755)

		_ = os.MkdirAll(devSkillTarget, 0o755)
		_ = os.WriteFile(filepath.Join(devSkillTarget, "SKILL.md"), []byte("keep-dev-repo-file"), 0o644)
		_ = os.MkdirAll(filepath.Dir(skillLink), 0o755)
		_ = os.Symlink(devSkillTarget, skillLink)

		cfg := Config{
			ConfigPath:   filepath.Join(dataDir, "config.yaml"),
			DropsDir:     dropsDir,
			LogsDir:      logsDir,
			RuntimeDir:   runtimeDir,
			RegistryPath: filepath.Join(dataDir, "registry.yaml"),
			StickiesPath: filepath.Join(runtimeDir, "stickies.json"),
		}
		return cfg, home, appDir, cliLink, skillLink, devSkillTarget
	}

	// 1. Keep data mode removes App + CLI but leaves ~/.onedrop/ and Skill intact.
	cfg1, home1, app1, cli1, skill1, dev1 := setupFakeInstall(t)
	opts1 := UninstallOptions{
		AppBundlePath:   app1,
		HomeDir:         home1,
		CLICandidates:   []string{cli1},
		SkillPaths:      []string{skill1},
		RemoveAllData:   false,
		SkipProcessStop: true,
	}
	plan1 := DiscoverUninstallPlan(context.Background(), cfg1, opts1)
	if plan1.DropsCount != 1 || plan1.LogsCount != 1 || plan1.AppBundle != app1 || len(plan1.CLILinks) != 1 {
		t.Fatalf("unexpected UninstallPlan: %+v", plan1)
	}
	dryRep := ExecuteUninstall(context.Background(), plan1, UninstallOptions{DryRun: true, RemoveAllData: false, HomeDir: home1})
	if !dryRep.DryRun || len(dryRep.Kept) == 0 {
		t.Fatalf("expected DryRun to populate Kept without deleting, got %+v", dryRep)
	}
	if _, err := os.Stat(app1); err != nil {
		t.Fatalf("DryRun modified disk: %v", err)
	}

	rep1 := ExecuteUninstall(context.Background(), plan1, opts1)
	if len(rep1.Errors) > 0 {
		t.Fatalf("keep-data uninstall errors: %v", rep1.Errors)
	}
	if _, err := os.Lstat(app1); !os.IsNotExist(err) {
		t.Fatalf("expected app bundle removed")
	}
	if _, err := os.Lstat(cli1); !os.IsNotExist(err) {
		t.Fatalf("expected CLI symlink removed")
	}
	if _, err := os.Stat(filepath.Join(cfg1.DropsDir, "my-drop", "DROP.md")); err != nil {
		t.Fatalf("expected user drops kept in keep-data mode: %v", err)
	}

	// 2. Purge all mode removes App + CLI + Skill symlink + ~/.onedrop/, WITHOUT touching devSkillTarget!
	cfg2, home2, app2, cli2, skill2, dev2 := setupFakeInstall(t)
	opts2 := UninstallOptions{
		AppBundlePath:   app2,
		HomeDir:         home2,
		CLICandidates:   []string{cli2},
		SkillPaths:      []string{skill2},
		RemoveAllData:   true,
		SkipProcessStop: true,
	}
	plan2 := DiscoverUninstallPlan(context.Background(), cfg2, opts2)
	rep2 := ExecuteUninstall(context.Background(), plan2, opts2)
	if len(rep2.Errors) > 0 {
		t.Fatalf("purge-all uninstall errors: %v", rep2.Errors)
	}
	for _, gone := range []string{app2, cli2, skill2, plan2.DataDir} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed on full purge", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(dev2, "SKILL.md")); err != nil {
		t.Fatalf("SYMLINK SAFETY FAILURE: dev repo skill target was deleted: %v", err)
	}
	_ = dev1
}

func TestSettingsUninstallConfirmationFlow(t *testing.T) {
	var calls []bool
	ctrl := NewController(Callbacks{
		OnUninstallApp: func(removeAll bool) {
			calls = append(calls, removeAll)
		},
	})
	now := time.Date(2026, 12, 15, 17, 30, 0, 0, time.Local)
	ctrl.OpenUnifiedSettings(2)

	tt := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	tt.Frame()

	uninstRect, ok := tt.Find("卸载OneDrop")
	if !ok || uninstRect.Y+uninstRect.H > float32(BoardHeight)-36 {
		t.Fatalf("expected 卸载OneDrop unclipped inside Settings Directory tab, ok=%v rect=%+v", ok, uninstRect)
	}

	// Open inline confirmation prompt -> test keep-data click.
	tt.Click("卸载OneDrop")
	tt.Frame()
	if !ctrl.UninstallPromptOpen || !tt.HasText("是否连同 ~/.onedrop/") {
		t.Fatalf("expected uninstall scope prompt shown, open=%v texts=%v", ctrl.UninstallPromptOpen, tt.Texts())
	}
	keepRect, okKeep := tt.Find("仅卸载应用和CLI")
	if !okKeep || keepRect.Y+keepRect.H > float32(BoardHeight)-36 {
		t.Fatalf("expected keep-data button unclipped inside Settings, ok=%v rect=%+v", okKeep, keepRect)
	}
	tt.Click("仅卸载应用和CLI")
	if len(calls) != 1 || calls[0] != false {
		t.Fatalf("expected OnUninstallApp(false) on keep-data click, got %v", calls)
	}

	// Open again -> verify 2-step arming for full purge!
	ctrl.OpenUninstallPrompt()
	tt.Frame()
	tt.Click("彻底移除全部指令和CLI")
	tt.Frame()
	if len(calls) != 1 || !ctrl.IsUninstallPurgeArmed(now) || !tt.HasText("确认清空全部？") {
		t.Fatalf("first purge click must arm 2-step guard instead of immediate purge, calls=%v texts=%v", calls, tt.Texts())
	}
	tt.Click("彻底移除全部指令和CLI")
	if len(calls) != 2 || calls[1] != true {
		t.Fatalf("second purge click must invoke OnUninstallApp(true), got %v", calls)
	}
}

func TestEdgeCompletedAutoAckTTLAndDismiss(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 45, 0, 0, time.Local)
	bTrue := true
	stickyDrop := &drop.Drop{
		ID:      "stock-quote",
		Title:   "A股实时行情",
		Engine:  "claude",
		Output:  drop.OutputSticky,
		Enabled: &bTrue,
	}
	copyDrop := &drop.Drop{
		ID:      "clip-copy",
		Title:   "快捷复制",
		Engine:  "claude",
		Output:  drop.OutputCopy,
		Enabled: &bTrue,
	}
	silentDrop := &drop.Drop{
		ID:      "panel-only",
		Title:   "面板输出",
		Engine:  "claude",
		Output:  drop.OutputCard,
		Enabled: &bTrue,
	}
	failDrop := &drop.Drop{
		ID:      "build-check",
		Title:   "编译检查",
		Engine:  "claude",
		Output:  drop.OutputCard,
		Enabled: &bTrue,
	}

	var copiedText string
	ctrl := NewController(Callbacks{
		OnCopy: func(text string) { copiedText = text },
	})
	ctrl.Drops = []*drop.Drop{stickyDrop, copyDrop, silentDrop, failDrop}

	// 1. Sticky-landed StatusPass: auto-acks after 4s, pauses while hovered, preserves UnreadRunKeys,
	//    and keeps NeedsAnimationFrame == false after the 900ms completion sweep.
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-sticky", DropID: stickyDrop.ID, Status: runner.StatusRunning}, now)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  "p-sticky",
		DropID:  stickyDrop.ID,
		Status:  runner.StatusPass,
		LogPath: "/tmp/sticky.log",
		Result:  &runner.DropResult{Passed: true, Status: "pass", Headline: "上证指数 3613.51", Content: "详细行情"},
	}, now.Add(500*time.Millisecond))

	if len(ctrl.Stickies) != 1 {
		t.Fatalf("expected desktop sticky created on completion, got %d", len(ctrl.Stickies))
	}
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 1 || f != 0 {
		t.Fatalf("expected (0,1,0) immediately after sticky completion, got (%d,%d,%d)", r, p, f)
	}
	if !ctrl.HasPendingDockAutoAck() {
		t.Fatal("expected HasPendingDockAutoAck() == true before TTL expiry")
	}

	// At 3.5s after completion (now + 4.0s): still visible, and NeedsAnimationFrame == false after 900ms sweep.
	ctrl.Tick(now.Add(4 * time.Second))
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 1 || f != 0 {
		t.Fatalf("expected completed capsule still visible at 3.5s, got (%d,%d,%d)", r, p, f)
	}
	if ctrl.NeedsAnimationFrame(now.Add(4 * time.Second)) {
		t.Fatal("expected NeedsAnimationFrame == false after 900ms completion sweep (even while auto-ack pending)")
	}

	// At 4.5s after completion while hovering: auto-ack pauses until cursor leaves!
	ctrl.EdgeHovering = true
	if ctrl.Tick(now.Add(5 * time.Second)) {
		t.Fatal("expected auto-ack paused while EdgeHovering == true")
	}
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 1 || f != 0 {
		t.Fatalf("expected completed capsule preserved while hovered, got (%d,%d,%d)", r, p, f)
	}

	// Unhover and Tick -> clears to (0,0,0), preserves UnreadRunKeys for Board History!
	ctrl.EdgeHovering = false
	if !ctrl.Tick(now.Add(5*time.Second + 100*time.Millisecond)) {
		t.Fatal("expected Tick to return changed=true when auto-ack expires")
	}
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 0 || f != 0 {
		t.Fatalf("expected dock count (0,0,0) after 4s sticky auto-ack, got (%d,%d,%d)", r, p, f)
	}
	if !ctrl.UnreadRunKeys["/tmp/sticky.log"] {
		t.Fatal("expected UnreadRunKeys preserved for Board History after dock auto-ack")
	}
	if ctrl.HasPendingDockAutoAck() {
		t.Fatal("expected HasPendingDockAutoAck() == false after expiry")
	}

	// 2. OutputCopy also uses 4s TTL.
	tCopy := now.Add(10 * time.Second)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-copy", DropID: copyDrop.ID, Status: runner.StatusRunning}, tCopy)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-copy",
		DropID: copyDrop.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "已复制", Content: "hello world"},
	}, tCopy.Add(200*time.Millisecond))
	if copiedText != "hello world" {
		t.Fatalf("expected OnCopy called, got %q", copiedText)
	}
	ctrl.Tick(tCopy.Add(4 * time.Second))
	if _, p, _ := ctrl.DockTrafficCounts(); p != 1 {
		t.Fatalf("expected copy completion badge visible at 3.8s, got p=%d", p)
	}
	ctrl.Tick(tCopy.Add(4*time.Second + 200*time.Millisecond))
	if _, p, _ := ctrl.DockTrafficCounts(); p != 0 {
		t.Fatalf("expected copy completion badge auto-acked after 4s, got p=%d", p)
	}

	// 3. OutputPanel uses 9s silent TTL and supports inline dismiss button without opening Board.
	tSilent := now.Add(20 * time.Second)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-silent", DropID: silentDrop.ID, Status: runner.StatusRunning}, tSilent)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-silent",
		DropID: silentDrop.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "面板完成"},
	}, tSilent)
	ctrl.Tick(tSilent.Add(8 * time.Second))
	if _, p, _ := ctrl.DockTrafficCounts(); p != 1 {
		t.Fatalf("expected silent completion badge still visible at 8s (<9s TTL), got p=%d", p)
	}
	// Render completed capsule and click inline `忽略已完成提示`.
	cw, ch := EdgeDockDimensionsForState(0, 1, 0, false)
	passTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, cw, ch, ui.TesterOptions{Dark: true, Now: tSilent.Add(8 * time.Second)})
	passTT.Frame()
	if dismissRect, ok := passTT.Find("忽略已完成提示"); !ok || dismissRect.X+dismissRect.W > float32(cw) {
		t.Fatalf("expected 忽略已完成提示 inside %dx%d capsule, ok=%v rect=%+v", cw, ch, ok, dismissRect)
	}
	if err := passTT.Click("忽略已完成提示"); err != nil {
		t.Fatalf("click 忽略已完成提示 failed: %v", err)
	}
	if _, p, _ := ctrl.DockTrafficCounts(); p != 0 || ctrl.BoardOpen {
		t.Fatalf("expected inline dismiss to clear pass badge without opening board, p=%d boardOpen=%v", p, ctrl.BoardOpen)
	}

	// Verify 9s expiry path cleanly too.
	tSilent2 := now.Add(35 * time.Second)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-silent-2", DropID: silentDrop.ID, Status: runner.StatusRunning}, tSilent2)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-silent-2",
		DropID: silentDrop.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "面板完成2"},
	}, tSilent2)
	ctrl.Tick(tSilent2.Add(9 * time.Second))
	if _, p, _ := ctrl.DockTrafficCounts(); p != 0 {
		t.Fatalf("expected silent completion badge auto-acked at 9s, got p=%d", p)
	}

	// 4. StatusFail never auto-acks even after 60s; renders 224x38 crimson capsule with `忽略异常提示`.
	tFail := now.Add(50 * time.Second)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-fail", DropID: failDrop.ID, Status: runner.StatusRunning}, tFail)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-fail",
		DropID: failDrop.ID,
		Status: runner.StatusFail,
		Error:  "exit status 1",
	}, tFail)
	ctrl.Tick(tFail.Add(60 * time.Second))
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 0 || f != 1 {
		t.Fatalf("expected StatusFail never auto-acked after 60s, got (%d,%d,%d)", r, p, f)
	}
	fw, fh := EdgeDockDimensionsForState(0, 0, 1, false)
	if fw != 224 || fh != EdgeRunningHeight {
		t.Fatalf("expected pure failure capsule 224x%d, got %dx%d", EdgeRunningHeight, fw, fh)
	}
	failTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, fw, fh, ui.TesterOptions{Dark: true, Now: tFail.Add(60 * time.Second)})
	failTT.Frame()
	if !failTT.HasText("异常") {
		t.Fatalf("expected failure capsule to display '异常', texts=%v", failTT.Texts())
	}
	if dismissRect, ok := failTT.Find("忽略异常提示"); !ok || dismissRect.X+dismissRect.W > float32(fw) {
		t.Fatalf("expected 忽略异常提示 inside %dx%d capsule, ok=%v rect=%+v", fw, fh, ok, dismissRect)
	}
	if err := failTT.Click("忽略异常提示"); err != nil {
		t.Fatalf("click 忽略异常提示 failed: %v", err)
	}
	if r, p, f := ctrl.DockTrafficCounts(); r != 0 || p != 0 || f != 0 || ctrl.BoardOpen {
		t.Fatalf("expected inline fail dismiss to clear (0,0,0) without opening board, got (%d,%d,%d) boardOpen=%v", r, p, f, ctrl.BoardOpen)
	}

	// 5. Clicking on a Sticky Note acknowledges its node and clears (0,1,0) -> (0,0,0).
	tSticky2 := now.Add(120 * time.Second)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-sticky-2", DropID: stickyDrop.ID, Status: runner.StatusRunning}, tSticky2)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-sticky-2",
		DropID: stickyDrop.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "上证指数 3620.00"},
	}, tSticky2)
	if _, p, _ := ctrl.DockTrafficCounts(); p != 1 {
		t.Fatalf("expected (0,1,0) before clicking sticky note, got p=%d", p)
	}
	note := ctrl.Stickies[0]
	sw, sh := StickyDimensionsForNote(note)
	stickyTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderStickyNote(c, ctrl, note)
	}, sw, sh, ui.TesterOptions{Dark: true, Now: tSticky2})
	stickyTT.Frame()
	stickyTT.ClickAt(float32(sw)*0.5, float32(sh)*0.5)
	if _, p, _ := ctrl.DockTrafficCounts(); p != 0 {
		t.Fatalf("expected pointer click on sticky note to acknowledge node and clear p to 0, got p=%d", p)
	}
}

func TestEdgeCapsuleStarArcLaunchAndAimGeometry(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 50, 0, 0, time.Local)
	var launched []*drop.Plan
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) {
			launched = append(launched, p)
		},
	})
	ctrl.Drops = seedTestDrops(t)

	// Pick 3 standalone drops (no upstream/downstream After chain) so each launch has 1 node.
	hasAfterRef := make(map[string]bool)
	for _, d := range ctrl.Drops {
		for _, dep := range d.After {
			hasAfterRef[d.ID] = true
			hasAfterRef[dep] = true
		}
	}
	var standalone []*drop.Drop
	for _, d := range ctrl.Drops {
		if d.IsEnabled() && !hasAfterRef[d.ID] && !ctrl.effectiveDispatchSpec().IsConfirmOnly(d.ID) {
			standalone = append(standalone, d)
		}
	}
	if len(standalone) < 3 {
		t.Fatalf("expected at least 3 standalone drops, got %d", len(standalone))
	}

	// 1. In completed capsule (0,1,0): hovering anywhere along the horizontal capsule >= 170ms wakes Star Arc,
	//    while opening the Radar suppresses arc trigger cleanly.
	doneDrop := standalone[0]
	ctrl.HandleNodeUpdate(runner.NodeUpdate{PlanID: "p-done", DropID: doneDrop.ID, Status: runner.StatusRunning}, now)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p-done",
		DropID: doneDrop.ID,
		Status: runner.StatusPass,
		Result: &runner.DropResult{Passed: true, Status: "pass", Headline: "已完成任务"},
	}, now)
	cw, ch := EdgeDockDimensionsForState(0, 1, 0, false)
	capTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, cw, ch, ui.TesterOptions{Dark: true, Now: now})
	capTT.Frame()

	// Hover right-side capsule body -> dwell 250ms -> EdgeArcOpen wakes!
	capTT.Move(float32(cw)-30, float32(ch)*0.5)
	capTT.Advance(250 * time.Millisecond)
	capTT.Frame()
	if !ctrl.EdgeArcOpen || !ctrl.EdgeArcTriggerHover {
		t.Fatalf("expected hovering horizontal capsule body to wake Star Arc, open=%v trig=%v", ctrl.EdgeArcOpen, ctrl.EdgeArcTriggerHover)
	}

	// Opening EdgeRadar suppresses EdgeArcTriggerHover without conflict.
	ctrl.EdgeRadarOpen = true
	capTT.Frame()
	if ctrl.EdgeArcTriggerHover {
		t.Fatalf("expected EdgeRadarOpen to suppress Star Arc trigger")
	}
	ctrl.EdgeRadarOpen = false
	ctrl.CloseEdgeArc()
	capTT.Frame()

	// Hover left 22x22 orb (19,19) -> dwell 200ms -> EdgeArcOpen also wakes cleanly!
	capTT.Move(19, 19)
	capTT.Advance(200 * time.Millisecond)
	capTT.Frame()
	if !ctrl.EdgeArcOpen || !ctrl.EdgeArcTriggerHover {
		t.Fatalf("expected >=170ms dwell on capsule left orb to wake Star Arc, open=%v trig=%v", ctrl.EdgeArcOpen, ctrl.EdgeArcTriggerHover)
	}

	// Clicking a Star Arc pearl launches another task directly while staying collapsed, clears fading pass badge,
	// and transitions cleanly to single-running capsule (1,0,0)!
	secondDrop := standalone[1]
	ctrl.TriggerCollapsedArcDrop(secondDrop.ID, nil, now.Add(300*time.Millisecond))
	if len(launched) != 1 || ctrl.BoardOpen || ctrl.EdgeArcOpen {
		t.Fatalf("expected Star Arc launch from completed capsule, launched=%d board=%v arc=%v", len(launched), ctrl.BoardOpen, ctrl.EdgeArcOpen)
	}
	if r, p, f := ctrl.DockTrafficCounts(); r != 1 || p != 0 || f != 0 {
		t.Fatalf("expected fading pass badge cleared to (1,0,0) on new launch, got (%d,%d,%d)", r, p, f)
	}

	// 2. While running (1,0,0): scroll on left orb opens Star Arc, and launching another node becomes concurrent (2,0,0).
	rw, rh := EdgeDockDimensionsForState(1, 0, 0, false)
	runTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, rw, rh, ui.TesterOptions{Dark: true, Now: now.Add(400 * time.Millisecond)})
	runTT.Frame()
	runTT.Move(19, 19)
	runTT.Wheel(19, 19, 0, 120)
	runTT.Frame()
	if !ctrl.EdgeArcOpen {
		t.Fatal("expected wheel scroll on running capsule left orb to open Star Arc")
	}
	thirdDrop := standalone[2]
	ctrl.TriggerCollapsedArcDrop(thirdDrop.ID, nil, now.Add(500*time.Millisecond))
	if len(launched) != 2 {
		t.Fatalf("expected second concurrent plan launched, got %d", len(launched))
	}
	if r, _, _ := ctrl.DockTrafficCounts(); r != 2 {
		t.Fatalf("expected concurrent running count 2, got %d", r)
	}

	// 3. Verify EdgeArcAimAngleFor(..., isCapsule=true) keeps all visible settled pearls vertically clear of the 38px horizontal capsule body.
	wa := mygo.Rectangle{X: 0, Y: 28, Width: 1440, Height: 872}
	ctrl.CloseEdgeArc()
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcBloom = 1.0
	ctrl.EdgeArcWheelIdx = 0
	ctrl.EdgeArcHotIdx = -1
	positions := []struct {
		name   string
		sx, sy float32
	}{
		{name: "center", sx: 720, sy: 240},
		{name: "right-edge", sx: 1440 - 200, sy: 320},
		{name: "bottom-edge", sx: 900, sy: 870},
		{name: "left-edge", sx: 40, sy: 320},
	}
	for _, pos := range positions {
		aim := EdgeArcAimAngleFor(pos.sx, pos.sy, wa, true)
		ctrl.EdgeArcAim = aim
		ctrl.EdgeArcAimTarget = aim
		ctrl.EdgeArcAimInit = true
		_, _, _, _, _, _, slots := computeEdgeArcSlots(ctrl, pos.sx, pos.sy, 1.0, false)
		if len(slots) == 0 {
			t.Fatalf("%s: expected visible Star Arc slots", pos.name)
		}
		for _, sl := range slots {
			vertClear := float32(math.Abs(float64(sl.Y-pos.sy))) - sl.Diam*0.5
			if vertClear < 18.5 {
				t.Fatalf("%s: pearl %d (%s) overlaps 38px horizontal capsule vertically: |%.1f - %.1f| - %.1f/2 = %.2f < 18.5",
					pos.name, sl.Idx, sl.Drop.ID, sl.Y, pos.sy, sl.Diam, vertClear)
			}
		}
	}
}

func TestGlobalAndPerNodeLogCleanupFlows(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local)
	logsDir := t.TempDir()

	bTrue := true
	dAlpha := &drop.Drop{ID: "alpha-node", Title: "行情速览", Engine: "shell", Output: drop.OutputSticky, Enabled: &bTrue}
	dBeta := &drop.Drop{ID: "beta-node", Title: "代码巡检", Engine: "claude", Output: drop.OutputCard, Enabled: &bTrue}
	dRun := &drop.Drop{ID: "running-node", Title: "后台长任务", Engine: "claude", Output: drop.OutputCard, Enabled: &bTrue}

	var calls []struct {
		dropID    string
		olderThan time.Duration
	}

	var ctrl *Controller
	syncDiskLogs := func() {
		ctrl.RecentLogs = runner.ListRunLogs(logsDir, 40)
		ctrl.SetRunHistory(runner.ListRunHistory(logsDir, 40))
		ctrl.SetLogSummary(runner.SummarizeRunLogs(logsDir, now))
	}

	ctrl = NewController(Callbacks{
		OnClearLogs: func(dropID string, olderThan time.Duration) (int, int64, error) {
			calls = append(calls, struct {
				dropID    string
				olderThan time.Duration
			}{dropID: dropID, olderThan: olderThan})
			var (
				removed int
				freed   int64
				err     error
			)
			switch {
			case dropID != "":
				removed, freed, err = runner.ClearDropRunLogs(logsDir, dropID)
			case olderThan > 0:
				removed, freed, err = runner.ClearRunLogsBefore(logsDir, now.Add(-olderThan))
			default:
				removed, freed, err = runner.ClearAllRunLogs(logsDir)
			}
			syncDiskLogs()
			return removed, freed, err
		},
	})
	ctrl.Drops = []*drop.Drop{dAlpha, dBeta, dRun}

	// Write 2 logs for alpha (one 10d old) and 1 for beta.
	pAlphaOld, err := runner.WriteRunLog(logsDir, runner.RunRequest{PlanID: "p1", RunID: "r1", Drop: dAlpha}, "shell", "", false, runner.DropResult{Passed: true, Status: "pass", Headline: "alpha-old"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.WriteRunLog(logsDir, runner.RunRequest{PlanID: "p2", RunID: "r2", Drop: dAlpha}, "shell", "", false, runner.DropResult{Passed: true, Status: "pass", Headline: "alpha-new"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	pBeta, err := runner.WriteRunLog(logsDir, runner.RunRequest{PlanID: "p3", RunID: "r3", Drop: dBeta}, "claude", "sonnet", false, runner.DropResult{Passed: true, Status: "pass", Headline: "beta-new"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	oldTS := now.Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(pAlphaOld, oldTS, oldTS); err != nil {
		t.Fatal(err)
	}
	syncDiskLogs()

	// Seed live states (alpha/beta finished, running-node active) + pinned sticky + unread key.
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  "p2",
		DropID:  dAlpha.ID,
		Status:  runner.StatusPass,
		LogPath: pAlphaOld,
		Result:  &runner.DropResult{Passed: true, Status: "pass", Headline: "alpha-new"},
	}, now)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID:  "p3",
		DropID:  dBeta.ID,
		Status:  runner.StatusPass,
		LogPath: pBeta,
		Result:  &runner.DropResult{Passed: true, Status: "pass", Headline: "beta-new"},
	}, now)
	ctrl.HandleNodeUpdate(runner.NodeUpdate{
		PlanID: "p4",
		DropID: dRun.ID,
		Status: runner.StatusRunning,
	}, now)
	if len(ctrl.Stickies) != 1 {
		t.Fatalf("expected 1 pinned sticky note for alpha, got %d", len(ctrl.Stickies))
	}

	// 1. Single-Node Settings: displays per-node log count, 2-step arms, and clears ONLY alpha-node.
	ctrl.OpenEditNode(dAlpha.ID)
	editTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	editTT.Frame()
	if !editTT.HasText("共 2 条") {
		t.Fatalf("expected per-node log summary '共 2 条' in Edit Node view, texts=%v", editTT.Texts())
	}
	if err := editTT.Click("清理节点日志"); err != nil {
		t.Fatalf("click 清理节点日志 (arm) failed: %v", err)
	}
	editTT.Frame()
	if !ctrl.IsClearNodeLogsArmed(now) || !editTT.HasText("确认清理？") || len(calls) != 0 {
		t.Fatalf("expected first click to arm per-node log cleanup without calling OnClearLogs, armed=%v calls=%d texts=%v",
			ctrl.IsClearNodeLogsArmed(now), len(calls), editTT.Texts())
	}
	if err := editTT.Click("清理节点日志"); err != nil {
		t.Fatalf("click 清理节点日志 (confirm) failed: %v", err)
	}
	editTT.Frame()
	if len(calls) != 1 || calls[0].dropID != dAlpha.ID || calls[0].olderThan != 0 {
		t.Fatalf("expected OnClearLogs(alpha-node, 0), got %+v", calls)
	}
	if cnt, _ := ctrl.NodeLogStats(dAlpha.ID, now); cnt != 0 {
		t.Fatalf("expected alpha-node log count 0 after clear, got %d", cnt)
	}
	if cntBeta, _ := ctrl.NodeLogStats(dBeta.ID, now); cntBeta != 1 {
		t.Fatalf("expected beta-node log count preserved (1), got %d", cntBeta)
	}
	if len(ctrl.Stickies) != 1 || ctrl.Stickies[0].LogPath != "" {
		t.Fatalf("expected pinned sticky preserved with cleared LogPath, stickies=%+v", ctrl.Stickies)
	}
	if ctrl.NodeStates[dRun.ID] == nil || ctrl.NodeStates[dRun.ID].Status != runner.StatusRunning {
		t.Fatalf("expected active running NodeState preserved, got %+v", ctrl.NodeStates[dRun.ID])
	}

	// Re-add an old log + recent log for global Settings tests.
	pAlphaOld2, err := runner.WriteRunLog(logsDir, runner.RunRequest{PlanID: "p5", RunID: "r5", Drop: dAlpha}, "shell", "", false, runner.DropResult{Passed: true, Status: "pass", Headline: "alpha-old-2"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(pAlphaOld2, oldTS, oldTS); err != nil {
		t.Fatal(err)
	}
	syncDiskLogs()

	// 2. Global Settings Tab 2: shows summary, fits uninstall controls cleanly above BoardHeight-36,
	//    supports "清理 7 天前", and 2-step "清空全部日志".
	ctrl.OpenUnifiedSettings(2)
	setTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	setTT.Frame()

	if !setTT.HasText("共 2 条本地日志") {
		t.Fatalf("expected global log summary '共 2 条本地日志', texts=%v", setTT.Texts())
	}
	if uninstRect, ok := setTT.Find("卸载OneDrop"); !ok || uninstRect.Y+uninstRect.H > float32(BoardHeight)-36 {
		t.Fatalf("expected 卸载OneDrop unclipped in Settings Directory tab, ok=%v rect=%+v", ok, uninstRect)
	}
	// Also check when UninstallPromptOpen == true so expanded confirmation fits!
	ctrl.OpenUninstallPrompt()
	setTT.Frame()
	if keepRect, ok := setTT.Find("仅卸载应用和CLI"); !ok || keepRect.Y+keepRect.H > float32(BoardHeight)-36 {
		t.Fatalf("expected expanded uninstall prompt unclipped with log row present, ok=%v rect=%+v", ok, keepRect)
	}
	ctrl.CancelUninstallPrompt()
	setTT.Frame()

	// Click "清理7天前日志" -> removes the 10-day-old log, keeps beta-node's recent log.
	if err := setTT.Click("清理7天前日志"); err != nil {
		t.Fatalf("click 清理7天前日志 failed: %v", err)
	}
	setTT.Frame()
	if len(calls) != 2 || calls[1].dropID != "" || calls[1].olderThan != 7*24*time.Hour {
		t.Fatalf("expected OnClearLogs(\"\", 7d), got %+v", calls[1])
	}
	if sum := ctrl.EffectiveLogSummary(now); sum.TotalCount != 1 {
		t.Fatalf("expected 1 recent log left after 7d cleanup, got %+v", sum)
	}

	// Click "清空全部日志" (1st click arms, 2nd click clears all, preserves active running state).
	if err := setTT.Click("清空全部日志"); err != nil {
		t.Fatalf("click 清空全部日志 (arm) failed: %v", err)
	}
	setTT.Frame()
	if !ctrl.IsClearLogsArmed(now) || !setTT.HasText("确认清空？") || len(calls) != 2 {
		t.Fatalf("expected 1st click on 清空全部日志 to arm confirmation, armed=%v calls=%d", ctrl.IsClearLogsArmed(now), len(calls))
	}
	if err := setTT.Click("清空全部日志"); err != nil {
		t.Fatalf("click 清空全部日志 (confirm) failed: %v", err)
	}
	setTT.Frame()
	if len(calls) != 3 || calls[2].dropID != "" || calls[2].olderThan != 0 {
		t.Fatalf("expected OnClearLogs(\"\", 0), got %+v", calls[2])
	}
	if sum := ctrl.EffectiveLogSummary(now); sum.TotalCount != 0 {
		t.Fatalf("expected 0 logs after ClearAllLogs, got %+v", sum)
	}
	if len(ctrl.UnreadRunKeys) != 0 {
		t.Fatalf("expected UnreadRunKeys cleared, got %+v", ctrl.UnreadRunKeys)
	}
	if ctrl.NodeStates[dBeta.ID] != nil {
		t.Fatalf("expected finished NodeState cleared on ClearAllLogs, got %+v", ctrl.NodeStates[dBeta.ID])
	}
	if ctrl.NodeStates[dRun.ID] == nil || ctrl.NodeStates[dRun.ID].Status != runner.StatusRunning {
		t.Fatalf("expected running NodeState preserved on ClearAllLogs, got %+v", ctrl.NodeStates[dRun.ID])
	}
}

func TestCancelDecideSilentResetAndPreservesPendingDispatch(t *testing.T) {
	now := time.Now()
	cancelCalls := 0
	var decideCalls int
	ctrl := NewController(Callbacks{
		OnDecideRoute: func(in drop.DropInput, fromCollapsed bool) {
			decideCalls++
		},
		OnDecideRouteWithCorrection: func(in drop.DropInput, prevNodeIDs []string, hint string, fromCollapsed bool) {
			decideCalls++
		},
		OnCancelDecide: func() {
			cancelCalls++
		},
	})
	ctrl.Drops = []*drop.Drop{
		{
			ID: "ext-only", Name: "ext-only", Title: "日志抽取", Mode: drop.ModeQuick,
			Match:   drop.MatchRule{Kinds: []string{"file"}, Extensions: []string{".log"}},
			Process: "ok",
		},
		{
			ID: "img-only", Name: "img-only", Title: "图片识别", Mode: drop.ModeQuick,
			Match:   drop.MatchRule{Kinds: []string{"image"}},
			Process: "ok",
		},
	}
	ctrl.Audio = NewSoundEngine()

	// 1. Collapsed Smart Dispatch -> CancelDecide clears Deciding + StagedInput silently (no BoardOpen, no error toast).
	ctrl.HandleCollapsedInput(nil, "请帮我汇总这条不明格式的段落", "clipboard", now)
	if !ctrl.Deciding || decideCalls != 1 {
		t.Fatalf("expected Deciding=true after ambiguous collapsed input, deciding=%v calls=%d", ctrl.Deciding, decideCalls)
	}
	seqBefore := ctrl.DecideSeq

	// Test clicking Edge Strip "取消匹配" via headless UI Tester!
	w, h := EdgeWindowDimensionsForState(0, 0, 0, true)
	edgeTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderEdgeStrip(c, ctrl)
	}, w, h, ui.TesterOptions{Dark: true, Now: now})
	edgeTT.Frame()
	if !edgeTT.HasText("匹配中…") {
		t.Fatalf("expected Edge Strip to render 匹配中… while Deciding=true, texts=%v", edgeTT.Texts())
	}
	if err := edgeTT.Click("取消匹配"); err != nil {
		t.Fatalf("expected clickable 取消匹配 (×) button in Edge Strip: %v", err)
	}
	if ctrl.Deciding || cancelCalls != 1 || ctrl.BoardOpen || ctrl.StagedInput != nil {
		t.Fatalf("expected clean silent cancel from Edge Strip, deciding=%v cancelCalls=%d boardOpen=%v staged=%v",
			ctrl.Deciding, cancelCalls, ctrl.BoardOpen, ctrl.StagedInput)
	}
	if ctrl.Toast != "" {
		t.Fatalf("expected zero error toast on user cancel, got %q", ctrl.Toast)
	}
	if ctrl.CmdVFX.Kind != "cancel-decide" {
		t.Fatalf("expected cancel-decide VFX burst, got %+v", ctrl.CmdVFX)
	}

	// Late/canceled callback from the canceled sequence must be silently dropped.
	ctrl.ApplyDecisionResultWithSeq(drop.ClassifyInput(nil, "late", "clipboard"), nil, context.Canceled, true, seqBefore, now.Add(20*time.Millisecond))
	if ctrl.BoardOpen || ctrl.Toast != "" {
		t.Fatalf("stale canceled callback leaked into UI state: boardOpen=%v toast=%q", ctrl.BoardOpen, ctrl.Toast)
	}

	// 2. Re-analysis inside PendingDispatch -> HandleBoardEscape + Board "取消匹配" × cancels ONLY deciding and keeps PendingDispatch.
	in := drop.ClassifyInput(nil, "https://docs.example.com/doc/90128471", "clipboard")
	ctrl.ApplyDecisionResult(in, &runner.DecisionResult{
		Action:  "run",
		NodeIDs: []string{ctrl.Drops[0].ID},
		Confirm: true,
		Reason:  "推荐节点",
	}, nil, false, now)
	if ctrl.PendingDispatch == nil || !ctrl.BoardOpen {
		t.Fatalf("expected PendingDispatch open")
	}
	ctrl.PendingDispatch.CorrectionText = "改用另一节点"
	ctrl.SubmitDispatchCorrection(now)
	if !ctrl.Deciding {
		t.Fatalf("expected Deciding=true during re-analysis")
	}

	boardTT := ui.NewTesterWith(func(c *ui.Context) {
		RenderLogicBoard(c, ctrl)
	}, BoardWidth, BoardHeight, ui.TesterOptions{Dark: true, Now: now})
	boardTT.Frame()
	if err := boardTT.Click("取消匹配"); err != nil {
		t.Fatalf("expected clickable 取消匹配 (×) pill in Board header: %v", err)
	}
	if ctrl.Deciding || cancelCalls != 2 || ctrl.PendingDispatch == nil || !ctrl.BoardOpen {
		t.Fatalf("expected Board × cancel to stop deciding while keeping PendingDispatch intact, deciding=%v cancels=%d pending=%v boardOpen=%v",
			ctrl.Deciding, cancelCalls, ctrl.PendingDispatch != nil, ctrl.BoardOpen)
	}

	// 3. HandleBoardEscape prioritizes canceling Deciding over closing PendingDispatch/Board.
	ctrl.SubmitDispatchCorrection(now)
	ctrl.HandleBoardEscape()
	if ctrl.Deciding || cancelCalls != 3 || ctrl.PendingDispatch == nil || !ctrl.BoardOpen {
		t.Fatalf("expected Esc to cancel Deciding first while keeping PendingDispatch, deciding=%v cancels=%d pending=%v",
			ctrl.Deciding, cancelCalls, ctrl.PendingDispatch != nil)
	}
}

func TestHandleCmdVTriggerPointAndShootAllSurfaces(t *testing.T) {
	now := time.Now()
	var ranPlans []*drop.Plan
	var decideCalls int
	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) { ranPlans = append(ranPlans, p) },
		OnDecideRoute: func(in drop.DropInput, fromCollapsed bool) {
			decideCalls++
		},
	})
	ctrl.Drops = []*drop.Drop{
		{
			ID: "ext-only", Name: "ext-only", Title: "日志抽取", Mode: drop.ModeQuick,
			Match:   drop.MatchRule{Kinds: []string{"file"}, Extensions: []string{".log"}},
			Process: "ok",
		},
		{
			ID: "img-only", Name: "img-only", Title: "图片识别", Mode: drop.ModeQuick,
			Match:   drop.MatchRule{Kinds: []string{"image"}},
			Process: "ok",
		},
	}
	arcDrops := ctrl.EdgeArcDrops()
	if len(arcDrops) == 0 {
		t.Fatal("expected seeded arc drops")
	}
	targetDrop := arcDrops[0]

	// 1. Pointer outside all OneDrop surfaces -> returns false (does not hijack OS Cmd+V).
	if ctrl.HandleCmdVTrigger(nil, "some text", now) {
		t.Fatal("expected HandleCmdVTrigger to return false when pointer is not hovering OneDrop")
	}

	// 2. Empty clipboard while hovering Edge Sphere -> stays collapsed, fires edge-empty FX (no Board popup).
	ctrl.EdgeHovering = true
	if !ctrl.HandleCmdVTrigger(nil, "   ", now) {
		t.Fatal("expected empty clipboard on hovered Edge Sphere to handle feedback cleanly")
	}
	if ctrl.BoardOpen || ctrl.CmdVFX.Kind != "edge-empty" {
		t.Fatalf("expected collapsed edge-empty FX without popping board, boardOpen=%v fx=%+v", ctrl.BoardOpen, ctrl.CmdVFX)
	}

	// 3. Hovering a Star-Arc pearl -> point-and-shoot directly to THAT pearl's node, staying collapsed.
	ctrl.EdgeArcHovering = true
	ctrl.EdgeArcHotIdx = 0
	if !ctrl.HandleCmdVTrigger(nil, "hello clipboard", now) {
		t.Fatal("expected Cmd+V on hovered Star-Arc pearl to trigger direct run")
	}
	if ctrl.BoardOpen || len(ranPlans) != 1 || ranPlans[0].Nodes[targetDrop.ID] == nil {
		t.Fatalf("expected direct run on %q while staying collapsed, boardOpen=%v plans=%d", targetDrop.ID, ctrl.BoardOpen, len(ranPlans))
	}
	if ctrl.CmdVFX.Kind != "arc-pearl" || ctrl.CmdVFX.DropID != targetDrop.ID {
		t.Fatalf("expected arc-pearl FX targeting %q, got %+v", targetDrop.ID, ctrl.CmdVFX)
	}

	// 4. Hovering Edge Sphere (with ambiguous payload) -> triggers collapsed Smart Dispatch + edge-sphere FX.
	ctrl.EdgeArcHovering = false
	ctrl.EdgeArcHotIdx = -1
	ctrl.EdgeHovering = true
	if !ctrl.HandleCmdVTrigger(nil, "需要智能路由的一段自由文本", now) {
		t.Fatal("expected Cmd+V on hovered Edge Sphere to trigger Smart Dispatch")
	}
	if !ctrl.Deciding || decideCalls != 1 || ctrl.CmdVFX.Kind != "edge-sphere" {
		t.Fatalf("expected deciding + edge-sphere FX, deciding=%v calls=%d fx=%+v", ctrl.Deciding, decideCalls, ctrl.CmdVFX)
	}
	ctrl.Deciding = false

	// 5. Board Overview hovered card -> point-and-shoot directly to hovered card even when Board is unfocused-hover.
	ctrl.BoardOpen = true
	ctrl.BoardViewMode = "overview"
	ctrl.OverviewHoverCardID = targetDrop.ID
	if !ctrl.HandleCmdVTrigger(nil, "card direct input", now) {
		t.Fatal("expected Cmd+V on Overview hovered card to run that card directly")
	}
	if len(ranPlans) != 2 || ranPlans[1].Nodes[targetDrop.ID] == nil || ctrl.CmdVFX.Kind != "board-card" {
		t.Fatalf("expected board-card direct run for %q, plans=%d fx=%+v", targetDrop.ID, len(ranPlans), ctrl.CmdVFX)
	}

	// 6. Board Overview Blackhole (no card hovered) -> Smart Dispatch + board-blackhole FX.
	ctrl.BoardViewMode = "overview"
	ctrl.OverviewHoverCardID = ""
	if !ctrl.HandleCmdVTrigger(nil, "需要智能调度判断的模糊文本", now) {
		t.Fatal("expected Cmd+V over Overview blackhole to trigger Smart Dispatch")
	}
	if !ctrl.Deciding || decideCalls != 2 || ctrl.CmdVFX.Kind != "board-blackhole" {
		t.Fatalf("expected blackhole deciding + FX, deciding=%v calls=%d fx=%+v", ctrl.Deciding, decideCalls, ctrl.CmdVFX)
	}
	ctrl.Deciding = false

	// 7. Board Focus View -> feeds clipboard directly to SelectedID.
	ctrl.BoardViewMode = "focus"
	ctrl.SelectedID = targetDrop.ID
	if !ctrl.HandleCmdVTrigger(nil, "focus view input", now) {
		t.Fatal("expected Cmd+V in Focus View to run SelectedID directly")
	}
	if len(ranPlans) != 3 || ranPlans[2].Nodes[targetDrop.ID] == nil || ctrl.CmdVFX.Kind != "focus-node" {
		t.Fatalf("expected focus-node direct run for %q, plans=%d fx=%+v", targetDrop.ID, len(ranPlans), ctrl.CmdVFX)
	}

	// 8. Subview open (Settings) -> returns false so Settings inputs remain untouched.
	ctrl.SettingsOpen = true
	if ctrl.HandleCmdVTrigger(nil, "should ignore", now) {
		t.Fatal("expected HandleCmdVTrigger to ignore when SettingsOpen is true")
	}
}

func TestEdgeArcAnchorCenteredUnderCapsule(t *testing.T) {
	ax, ay := EdgeArcAnchorLocal(true, 225, 38)
	if ax != 112.5 || ay != 19 {
		t.Fatalf("expected centered capsule Star Arc anchor (112.5, 19), got (%.1f, %.1f)", ax, ay)
	}
	ix, iy := EdgeArcAnchorLocal(false, 66, 66)
	if ix != 33 || iy != 33 {
		t.Fatalf("expected centered idle Star Arc anchor (33, 33), got (%.1f, %.1f)", ix, iy)
	}
	if !EdgeArcTriggerHit(true, 19, 19, 225, 38) {
		t.Fatal("expected left particle orb (19, 19) to wake Star Arc in capsule mode")
	}
	if !EdgeArcTriggerHit(true, 112.5, 19, 225, 38) {
		t.Fatal("expected capsule center (112.5, 19) to wake Star Arc in capsule mode")
	}
	if !EdgeArcTriggerHit(true, 195, 19, 225, 38) {
		t.Fatal("expected right-side capsule body (195, 19) to wake Star Arc in capsule mode")
	}
	if EdgeArcTriggerHit(true, -4, 19, 225, 38) || EdgeArcTriggerHit(true, 230, 19, 225, 38) {
		t.Fatal("expected coordinates outside capsule bounds NOT to wake Star Arc")
	}
}

func TestHoverTypeSubmitCancelAndEmptyCmdV(t *testing.T) {
	now := time.Now()
	var ranPlans []*drop.Plan
	var decideInputs []drop.DropInput
	var cmdVCalled int

	ctrl := NewController(Callbacks{
		OnRunPlan: func(p *drop.Plan) { ranPlans = append(ranPlans, p) },
		OnDecideRoute: func(in drop.DropInput, fromCollapsed bool) {
			decideInputs = append(decideInputs, in)
		},
		OnHoverTypeCmdV: func() {
			cmdVCalled++
		},
	})
	ctrl.Drops = []*drop.Drop{
		{
			ID: "ext-only", Name: "ext-only", Title: "日志抽取", Mode: drop.ModeQuick,
			Match:   drop.MatchRule{Kinds: []string{"file"}, Extensions: []string{".log"}},
			Process: "ok",
		},
		{
			ID: "img-only", Name: "img-only", Title: "智能助手问题排查超长指令名称截断测试", Mode: drop.ModeQuick,
			Match:   drop.MatchRule{Kinds: []string{"image"}},
			Process: "ok",
		},
	}

	// 1. Open in-place 38px input capsule -> empty input Cmd+V fires OnHoverTypeCmdV instead of inserting text.
	ctrl.OpenHoverType()
	cw0, ch0 := EdgeDockDimensionsForController(ctrl)
	if cw0 != EdgeInputWidth || ch0 != EdgeRunningHeight {
		t.Fatalf("expected general input capsule size (%d,%d), got (%d,%d)", EdgeInputWidth, EdgeRunningHeight, cw0, ch0)
	}
	htTT := ui.NewTesterWith(func(c *ui.Context) {
		cw, ch := EdgeDockDimensionsForController(ctrl)
		ui.Box(c).Size(float32(cw), float32(ch)).Children(func() {
			RenderEdgeStrip(c, ctrl)
		})
	}, EdgeInputPinnedWidth, EdgeRunningHeight, ui.TesterOptions{Dark: true, Now: now})
	htTT.Frame()
	htTT.SetClipboard("ignored when empty")
	htTT.Key(ui.Cmd, ui.KeyV)
	htTT.Frame()
	if cmdVCalled != 1 || ctrl.HoverTypeText != "" {
		t.Fatalf("expected empty capsule Cmd+V to trigger OnHoverTypeCmdV once, calls=%d text=%q", cmdVCalled, ctrl.HoverTypeText)
	}

	// 2. Non-empty input + Cmd+V pastes text natively without triggering OnHoverTypeCmdV.
	htTT.Type("排查 ")
	htTT.SetClipboard("prod-v")
	htTT.Key(ui.Cmd, ui.KeyV)
	htTT.Frame()
	if cmdVCalled != 1 || !strings.Contains(ctrl.HoverTypeText, "prod-v") {
		t.Fatalf("expected non-empty Cmd+V to paste text natively, calls=%d text=%q", cmdVCalled, ctrl.HoverTypeText)
	}

	// 3. Pressing Enter submits typed text through collapsed Smart Dispatch while keeping Board closed.
	htTT.Key(0, ui.KeyEnter)
	htTT.Frame()
	if ctrl.BoardOpen || ctrl.HoverTypeOpen || ctrl.HoverTypeText != "" || len(decideInputs) != 1 || decideInputs[0].Text != "排查 prod-v" {
		t.Fatalf("expected Enter to submit to collapsed Smart Dispatch, board=%v open=%v txt=%q inputs=%+v",
			ctrl.BoardOpen, ctrl.HoverTypeOpen, ctrl.HoverTypeText, decideInputs)
	}
	ctrl.Deciding = false

	// 4. Esc clears and collapses in-place input capsule cleanly back to 66x66 sphere.
	ctrl.OpenHoverType()
	htTT.Frame()
	htTT.Type("暂存参数")
	htTT.Key(0, ui.KeyEscape)
	htTT.Frame()
	if ctrl.HoverTypeOpen || ctrl.HoverTypeText != "" {
		t.Fatalf("expected Esc to clear & close input capsule, open=%v txt=%q", ctrl.HoverTypeOpen, ctrl.HoverTypeText)
	}
	if wIdle, hIdle := EdgeDockDimensionsForController(ctrl); wIdle != EdgeStripWidth || hIdle != EdgeStripHeight {
		t.Fatalf("expected collapsed sphere dimensions after Esc, got (%d,%d)", wIdle, hIdle)
	}

	// 5. Scheme 1 Space-press tactile input + Star-Arc pearl locking + Backspace unpin + drag isolation:
	//    a) Casual hover on sphere OR pearl NEVER auto-opens HoverType, while CanArmHoverSpace() is true.
	ctrl.EdgeHovering = true
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcHovering = false
	if ctrl.ShouldShowHoverType() {
		t.Fatalf("Scheme 1 regression: casual sphere hover must NEVER open input capsule automatically")
	}
	if !ctrl.CanArmHoverSpace() {
		t.Fatalf("expected CanArmHoverSpace() true on idle hovered sphere")
	}
	ctrl.EdgeArcHovering = true
	ctrl.EdgeArcHotIdx = 0
	if ctrl.ShouldShowHoverType() || !ctrl.CanArmHoverSpace() {
		t.Fatalf("Scheme 1 regression: casual pearl hover must never open input capsule, yet still allow Space arming")
	}

	//    b) Sphere Space press -> 115ms physical dip (Space disarmed immediately) -> Tick opens 292x38 capsule & retracts Star Arc.
	ctrl.EdgeArcHovering = false
	ctrl.EdgeArcHotIdx = -1
	t0 := now.Add(time.Second)
	if !ctrl.TriggerSpacePress(t0) {
		t.Fatalf("expected TriggerSpacePress(sphere) to succeed")
	}
	if !ctrl.SpacePressPending || ctrl.ShouldShowHoverType() || ctrl.CanArmHoverSpace() {
		t.Fatalf("expected pending depression before 115ms release, pending=%v show=%v canArm=%v",
			ctrl.SpacePressPending, ctrl.ShouldShowHoverType(), ctrl.CanArmHoverSpace())
	}
	ctrl.Tick(t0.Add(120 * time.Millisecond))
	if !ctrl.HoverTypeOpen || !ctrl.ShouldShowHoverType() || ctrl.EdgeArcOpen || ctrl.HoverTypePinnedDropID != "" {
		t.Fatalf("expected Tick after 115ms to open 38px input capsule & retract Star Arc, open=%v show=%v arc=%v pin=%q",
			ctrl.HoverTypeOpen, ctrl.ShouldShowHoverType(), ctrl.EdgeArcOpen, ctrl.HoverTypePinnedDropID)
	}
	ctrl.CloseHoverType()

	//    c) Star-Arc pearl Space press locks THAT pearl inside 336x38 capsule (Icon + Truncated Title) & Enter runs it directly;
	//       Backspace when input is empty unpins cleanly back to 292x38!
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcHovering = true
	ctrl.EdgeArcHotIdx = 1 // img-only
	t1 := now.Add(2 * time.Second)
	if !ctrl.TriggerSpacePress(t1) || ctrl.SpacePressPinnedDropID != "img-only" {
		t.Fatalf("expected TriggerSpacePress on pearl #1 to capture img-only, pin=%q", ctrl.SpacePressPinnedDropID)
	}
	ctrl.Tick(t1.Add(120 * time.Millisecond))
	if !ctrl.HoverTypeOpen || ctrl.HoverTypePinnedDropID != "img-only" || ctrl.EdgeArcOpen {
		t.Fatalf("expected pearl Space release to lock img-only and retract arc, open=%v pin=%q arc=%v",
			ctrl.HoverTypeOpen, ctrl.HoverTypePinnedDropID, ctrl.EdgeArcOpen)
	}
	if wp, hp := EdgeDockDimensionsForController(ctrl); wp != EdgeInputPinnedWidth || hp != EdgeRunningHeight {
		t.Fatalf("expected pinned capsule size (%d,%d), got (%d,%d)", EdgeInputPinnedWidth, EdgeRunningHeight, wp, hp)
	}
	htTT.Frame()
	htTT.Key(0, ui.KeyBackspace)
	htTT.Frame()
	if ctrl.HoverTypePinnedDropID != "" {
		t.Fatalf("expected Backspace on empty pinned capsule to unpin back to Smart Dispatch, pin=%q", ctrl.HoverTypePinnedDropID)
	}
	// Re-pin & submit typed params
	ctrl.HoverTypePinnedDropID = "img-only"
	htTT.Frame()
	htTT.Type("识别截图")
	htTT.Key(0, ui.KeyEnter)
	htTT.Frame()
	if ctrl.BoardOpen || ctrl.HoverTypeOpen || len(ranPlans) != 1 || ranPlans[0].Nodes["img-only"] == nil || ranPlans[0].Input.Text != "识别截图" {
		t.Fatalf("expected locked pearl capsule Enter to run img-only directly with typed params, board=%v open=%v plans=%d",
			ctrl.BoardOpen, ctrl.HoverTypeOpen, len(ranPlans))
	}

	//    d) Direct Star-Arc pearl left-click remains 100% untouched historical behavior.
	clear(ctrl.NodeStates)
	ctrl.EdgeHovering = true
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcHovering = true
	ctrl.EdgeArcHotIdx = 0
	ctrl.TriggerCollapsedArcDrop("ext-only", nil, now)
	if ctrl.BoardOpen || ctrl.HoverTypeOpen || len(ranPlans) != 2 || ranPlans[1].Nodes["ext-only"] == nil {
		t.Fatalf("expected direct Star-Arc pearl click to launch ext-only untouched, board=%v hover=%v plans=%d",
			ctrl.BoardOpen, ctrl.HoverTypeOpen, len(ranPlans))
	}

	// 6. Edge press / drag isolation regression:
	//    - Pressing the idle 66x66 sphere suppresses Space/HoverType and completes drag cleanly.
	clear(ctrl.NodeStates)
	ctrl.EdgeHovering = true
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcHovering = false
	ctrl.SetDockPos(100, 120)
	ctrl.BeginEdgePress(6, 33, 1.0)
	if !ctrl.IsEdgePressing() || ctrl.ShouldShowHoverType() || ctrl.CanArmHoverSpace() {
		t.Fatalf("regression: pressing edge sphere must suppress HoverType & Space arming, pressing=%v show=%v canArm=%v",
			ctrl.IsEdgePressing(), ctrl.ShouldShowHoverType(), ctrl.CanArmHoverSpace())
	}
	if dragged := ctrl.MoveEdgePress(24, 45); !dragged {
		t.Fatalf("expected MoveEdgePress beyond slop to enter drag")
	}
	if ended := ctrl.EndEdgePress(); !ended {
		t.Fatalf("expected EndEdgePress to finish completed drag")
	}
	if ctrl.DockPos == nil || ctrl.DockPos.X != 118 || ctrl.DockPos.Y != 132 {
		t.Fatalf("expected completed edge drag to update DockPos cleanly to (118, 132), got %+v", ctrl.DockPos)
	}

	// 7. Optional @2x visual proof renders for Scheme 1 in-place obsidian input capsules.
	if outDir := os.Getenv("ONEDROP_RENDER_DIR"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		renderCap := func(name string, dark bool, pinID, text string) {
			c2 := NewController(Callbacks{})
			c2.Drops = ctrl.Drops
			c2.HoverTypeOpen = true
			c2.HoverTypePinnedDropID = pinID
			c2.HoverTypeText = text
			pw, ph := EdgeDockDimensionsForController(c2)
			wTotal, hTotal := pw+24, ph+24
			cmpTT := ui.NewTesterWith(func(c *ui.Context) {
				bg := ui.Hex("#FFFFFF")
				if dark {
					bg = ui.Hex("#090A0D")
				}
				ui.Box(c).Size(float32(wTotal), float32(hTotal)).Background(bg).Children(func() {
					ui.Box(c).Absolute().Left(12).Top(12).Size(float32(pw), float32(ph)).Children(func() {
						RenderEdgeStrip(c, c2)
					})
				})
			}, wTotal, hTotal, ui.TesterOptions{Dark: dark, Now: now})
			cmpTT.SetScale(2)
			cmpTT.Frame()
			if f, err := os.Create(filepath.Join(outDir, name)); err == nil {
				_ = png.Encode(f, cmpTT.Image())
				_ = f.Close()
			}
		}
		renderCap("capsule_input_general_dark_2x.png", true, "", "排查 prod-v 超时")
		renderCap("capsule_input_pinned_dark_2x.png", true, "img-only", "")
		renderCap("capsule_input_pinned_white_2x.png", false, "img-only", "")
	}
}

func TestResolveEdgeResizeXMidScreenStability(t *testing.T) {
	wa := mygo.Rectangle{X: 0, Y: 31, Width: 1512, Height: 851}
	idleW := EdgeStripWidth + EdgeShadowPad*2
	pinnedW := EdgeInputPinnedWidth + EdgeShadowPad*2
	unpinnedW := EdgeInputWidth + EdgeShadowPad*2
	runW := EdgeRunningWidth + EdgeShadowPad*2

	// Both just left of mid-screen (x=680, center=719 < 756) and just right of mid-screen (x=730, center=769 > 756):
	// expanding -> resizing between capsule widths -> collapsing back to idle sphere must ALWAYS return to exact startX.
	for _, tc := range []struct {
		name      string
		startX    int
		wantRight bool
	}{
		{name: "just-left-of-center", startX: 680, wantRight: false},
		{name: "just-right-of-center", startX: 730, wantRight: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			curX, set, right := resolveEdgeResizeX(tc.startX, idleW, pinnedW, wa, false, false)
			if !set || right != tc.wantRight {
				t.Fatalf("expand anchor = (set=%v right=%v), want (true, %v)", set, right, tc.wantRight)
			}
			// While expanded, unpinning (348 -> 304) and running (304 -> 322) preserve anchor side even across wa mid-X.
			curX, set, right = resolveEdgeResizeX(curX, pinnedW, unpinnedW, wa, set, right)
			if !set || right != tc.wantRight {
				t.Fatalf("unpin anchor drifted: (set=%v right=%v)", set, right)
			}
			curX, set, right = resolveEdgeResizeX(curX, unpinnedW, runW, wa, set, right)
			if !set || right != tc.wantRight {
				t.Fatalf("run anchor drifted: (set=%v right=%v)", set, right)
			}
			// Collapsing back to idle sphere clears anchor lock and restores the exact original sphere X!
			endX, set, right := resolveEdgeResizeX(curX, runW, idleW, wa, set, right)
			if set || right {
				t.Fatalf("expected anchor lock cleared on collapse, got (set=%v right=%v)", set, right)
			}
			if endX != tc.startX {
				t.Fatalf("sphere teleported on collapse: got X=%d, want exact startX=%d", endX, tc.startX)
			}
		})
	}
}

func TestSpacePressImmediatelyZerosEdgeArcBloom(t *testing.T) {
	now := time.Date(2026, 12, 17, 17, 20, 0, 0, time.Local)
	ctrl := NewController(Callbacks{})
	ctrl.Drops = seedTestDrops(t)
	ctrl.EdgeHovering = true
	ctrl.EdgeArcOpen = true
	ctrl.EdgeArcBloom = 1.0
	ctrl.EdgeArcHovering = true
	ctrl.EdgeArcHotIdx = 0

	if !ctrl.TriggerSpacePress(now) {
		t.Fatal("expected TriggerSpacePress to arm when Star Arc pearl is hovered")
	}
	if !ctrl.Tick(now.Add(120 * time.Millisecond)) {
		t.Fatal("expected Tick past 115ms to open input capsule")
	}
	if !ctrl.HoverTypeOpen {
		t.Fatal("expected HoverTypeOpen=true after Space press completes")
	}
	if ctrl.EdgeArcOpen || ctrl.EdgeArcBloom != 0 {
		t.Fatalf("expected Star Arc collapsed with bloom==0, got open=%v bloom=%.3f", ctrl.EdgeArcOpen, ctrl.EdgeArcBloom)
	}
}
