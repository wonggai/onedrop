package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

// SuggestionRunState tracks the real-time execution lifecycle of one suggested follow-up item
// rendered on a Board Focus Card or Desktop Glass Sticky Note.
type SuggestionRunState struct {
	PlanID    string
	DropID    string
	Status    runner.Status // StatusRunning | StatusPass | StatusWarn | StatusFail | StatusCanceled
	StartedAt time.Time
	Elapsed   time.Duration
}

func cloneSuggestions(in []runner.NextSuggestion) []runner.NextSuggestion {
	if len(in) == 0 {
		return nil
	}
	out := make([]runner.NextSuggestion, len(in))
	copy(out, in)
	return out
}

func estimateSuggestionsWindowPadding(count int) int {
	if count <= 0 {
		return 0
	}
	if count > 3 {
		count = 3
	}
	return 38 + count*39
}

// ValidCardSuggestions filters and guards post-run suggestions against the live installed
// enabled node catalog and active ~/.onedrop/DISPATCH.md guardrails.
func (c *Controller) ValidCardSuggestions(srcDropID string, raw []runner.NextSuggestion) []runner.NextSuggestion {
	if len(raw) == 0 {
		return nil
	}
	if c == nil {
		return cloneSuggestions(raw)
	}
	return runner.FilterAndGuardSuggestions(raw, c.DropByID(srcDropID), "", c.Drops, c.effectiveDispatchSpec())
}

// SuggestionFocusIndex returns the currently Tab-highlighted suggestion index (0..count-1), or -1 when none.
func (c *Controller) SuggestionFocusIndex(scopeKey string, count int) int {
	if c == nil || count <= 0 || scopeKey == "" || len(c.SuggestionFocusIdx) == 0 {
		return -1
	}
	idx, ok := c.SuggestionFocusIdx[scopeKey]
	if !ok || idx < 0 || idx >= count {
		return -1
	}
	return idx
}

// CycleSuggestionFocus advances (delta=+1 on Tab) or rewinds (delta=-1 on Shift+Tab) the highlighted suggestion pill.
func (c *Controller) CycleSuggestionFocus(scopeKey string, count int, delta int) {
	if c == nil || count <= 0 || scopeKey == "" {
		return
	}
	if c.SuggestionFocusIdx == nil {
		c.SuggestionFocusIdx = make(map[string]int)
	}
	cur := c.SuggestionFocusIndex(scopeKey, count)
	next := 0
	if cur < 0 {
		if delta < 0 {
			next = count - 1
		} else {
			next = 0
		}
	} else {
		next = ((cur+delta)%count + count) % count
	}
	c.SuggestionFocusIdx[scopeKey] = next
	c.emitChange()
}

// ClearSuggestionFocus clears Tab highlight and tracked run states for scopeKey when a card refreshes.
func (c *Controller) ClearSuggestionFocus(scopeKey string) {
	if c == nil || scopeKey == "" {
		return
	}
	delete(c.SuggestionFocusIdx, scopeKey)
	if len(c.SuggestionRuns) > 0 {
		prefix := scopeKey + "\x00"
		for k := range c.SuggestionRuns {
			if strings.HasPrefix(k, prefix) {
				delete(c.SuggestionRuns, k)
			}
		}
	}
}

func suggestionDispatchKey(scopeKey string, sug runner.NextSuggestion) string {
	return scopeKey + "\x00" + strings.TrimSpace(sug.Drop) + "\x00" + strings.TrimSpace(sug.Input)
}

// SuggestionState returns the tracked live execution state (with refreshed running elapsed)
// for sug inside scopeKey, or nil if never started.
func (c *Controller) SuggestionState(scopeKey string, sug runner.NextSuggestion, now time.Time) *SuggestionRunState {
	if c == nil || scopeKey == "" || len(c.SuggestionRuns) == 0 {
		return nil
	}
	rec, ok := c.SuggestionRuns[suggestionDispatchKey(scopeKey, sug)]
	if !ok || rec == nil {
		return nil
	}
	out := *rec
	if out.Status == runner.StatusRunning || out.Status == runner.StatusWaiting {
		if st := c.NodeStates[out.DropID]; st != nil && st.PlanID != "" && (out.PlanID == "" || st.PlanID == out.PlanID) {
			if st.Status != "" {
				out.Status = st.Status
			}
			if st.Elapsed > 0 {
				out.Elapsed = st.Elapsed
			}
		}
		if (out.Status == runner.StatusRunning || out.Status == runner.StatusWaiting) && !now.IsZero() && !out.StartedAt.IsZero() {
			if d := now.Sub(out.StartedAt); d > out.Elapsed {
				out.Elapsed = d
			}
		}
	}
	return &out
}

// IsSuggestionDispatched reports whether sug has already been launched from scopeKey.
func (c *Controller) IsSuggestionDispatched(scopeKey string, sug runner.NextSuggestion) bool {
	st := c.SuggestionState(scopeKey, sug, time.Time{})
	return st != nil && st.Status != runner.StatusCanceled
}

// HasRunningSuggestion reports whether any tracked card suggestion is currently running or queued.
func (c *Controller) HasRunningSuggestion() bool {
	if c == nil || len(c.SuggestionRuns) == 0 {
		return false
	}
	for _, rec := range c.SuggestionRuns {
		if rec != nil && (rec.Status == runner.StatusRunning || rec.Status == runner.StatusWaiting) {
			return true
		}
	}
	return false
}

// PendingSuggestions returns the subset of sugs that can still be launched (idle, failed, or canceled),
// skipping items that are currently running, queued, or already succeeded.
func (c *Controller) PendingSuggestions(scopeKey string, sugs []runner.NextSuggestion) []runner.NextSuggestion {
	if len(sugs) == 0 {
		return nil
	}
	out := make([]runner.NextSuggestion, 0, len(sugs))
	for _, s := range sugs {
		st := c.SuggestionState(scopeKey, s, time.Time{})
		if st == nil || st.Status == runner.StatusFail || st.Status == runner.StatusCanceled {
			out = append(out, s)
		}
	}
	return out
}

func (c *Controller) markSuggestionsRunning(scopeKey, planID string, sugs []runner.NextSuggestion, now time.Time) {
	if c == nil || scopeKey == "" || len(sugs) == 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.SuggestionRuns == nil {
		c.SuggestionRuns = make(map[string]*SuggestionRunState)
	}
	for _, s := range sugs {
		key := suggestionDispatchKey(scopeKey, s)
		c.SuggestionRuns[key] = &SuggestionRunState{
			PlanID:    planID,
			DropID:    strings.TrimSpace(s.Drop),
			Status:    runner.StatusRunning,
			StartedAt: now,
		}
	}
}

func (c *Controller) syncSuggestionRunsForUpdate(dropID, planID string, status runner.Status, elapsed time.Duration) {
	if c == nil || dropID == "" || len(c.SuggestionRuns) == 0 {
		return
	}
	for _, rec := range c.SuggestionRuns {
		if rec == nil || rec.DropID != dropID {
			continue
		}
		if rec.PlanID != "" && planID != "" && rec.PlanID != planID {
			continue
		}
		rec.Status = status
		if elapsed > 0 {
			rec.Elapsed = elapsed
		} else if !rec.StartedAt.IsZero() && status != runner.StatusRunning && status != runner.StatusWaiting {
			rec.Elapsed = time.Since(rec.StartedAt)
		}
	}
}

func (c *Controller) cancelSuggestionRuns(dropID, planID string) {
	if c == nil || len(c.SuggestionRuns) == 0 {
		return
	}
	for _, rec := range c.SuggestionRuns {
		if rec == nil || (rec.Status != runner.StatusRunning && rec.Status != runner.StatusWaiting) {
			continue
		}
		matchDrop := dropID != "" && rec.DropID == dropID
		matchPlan := planID != "" && rec.PlanID == planID
		if matchDrop || matchPlan {
			rec.Status = runner.StatusCanceled
		}
	}
}

// TriggerSuggestion handles clicking or pressing Enter on one suggested follow-up item:
//   - Running/Waiting: blocks duplicate execution and surfaces an inline toast.
//   - Pass/Warn: opens the completed node in Focus View instead of re-running.
//   - Idle/Fail/Canceled: launches (or queues PendingDispatch for confirm-guarded nodes).
func (c *Controller) TriggerSuggestion(stickyID, srcDropID, scopeKey string, sug runner.NextSuggestion, now time.Time) {
	if c == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if rec := c.SuggestionState(scopeKey, sug, now); rec != nil {
		switch rec.Status {
		case runner.StatusRunning, runner.StatusWaiting:
			title := strings.TrimSpace(sug.Title)
			if title == "" {
				if td := c.DropByID(sug.Drop); td != nil {
					title = td.Title
				} else {
					title = sug.Drop
				}
			}
			c.ShowToast("正在后台运行 · "+compactPreview(title, 20), now)
			return
		case runner.StatusPass, runner.StatusWarn:
			c.OpenNodeFocus(sug.Drop)
			return
		}
	}
	c.TriggerSuggestions(stickyID, srcDropID, scopeKey, []runner.NextSuggestion{sug}, now)
}

// TriggerSuggestions launches one or multiple pending suggested follow-up nodes concurrently, merging
// duplicate target node IDs cleanly, preventing concurrent duplicate launches on an already-running
// drop, and routing write / confirm_only nodes through PendingDispatch confirmation.
func (c *Controller) TriggerSuggestions(stickyID, srcDropID, scopeKey string, sugs []runner.NextSuggestion, now time.Time) {
	if c == nil || len(sugs) == 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	valid := c.ValidCardSuggestions(srcDropID, sugs)
	if len(valid) == 0 {
		c.ShowToast("目标建议节点不可用或未启用", now)
		return
	}

	dSpec := c.effectiveDispatchSpec()
	var entryIDs []string
	var dispatchedSugs []runner.NextSuggestion
	seenDrop := make(map[string]bool, len(valid))
	inputsByDrop := make(map[string][]string, len(valid))
	hintsByDrop := make(map[string][]string, len(valid))
	var titles []string
	needConfirm := false
	skippedBusyTitle := ""

	for _, s := range valid {
		target := c.DropByID(s.Drop)
		if target == nil || !target.IsEnabled() {
			continue
		}
		if rec := c.SuggestionState(scopeKey, s, now); rec != nil && (rec.Status == runner.StatusRunning || rec.Status == runner.StatusWaiting || rec.Status == runner.StatusPass || rec.Status == runner.StatusWarn) {
			if skippedBusyTitle == "" && (rec.Status == runner.StatusRunning || rec.Status == runner.StatusWaiting) {
				skippedBusyTitle = target.Title
			}
			continue
		}
		// Same-drop concurrent collision guard: never spawn a second concurrent run on a drop
		// that is already executing (prevents duplicate stickies and worktree clobbering).
		if live := c.NodeStates[s.Drop]; live != nil && (live.Status == runner.StatusRunning || live.Status == runner.StatusWaiting) {
			if skippedBusyTitle == "" {
				skippedBusyTitle = target.Title
			}
			continue
		}
		if !seenDrop[s.Drop] {
			seenDrop[s.Drop] = true
			entryIDs = append(entryIDs, s.Drop)
		}
		dispatchedSugs = append(dispatchedSugs, s)
		if inp := strings.TrimSpace(s.Input); inp != "" && !containsExactString(inputsByDrop[s.Drop], inp) {
			inputsByDrop[s.Drop] = append(inputsByDrop[s.Drop], inp)
		}
		hint := strings.TrimSpace(s.Hint)
		if hint == "" {
			hint = strings.TrimSpace(s.Title)
		}
		if hint != "" && !containsExactString(hintsByDrop[s.Drop], hint) {
			hintsByDrop[s.Drop] = append(hintsByDrop[s.Drop], hint)
		}
		if s.Title != "" {
			titles = append(titles, s.Title)
		} else {
			titles = append(titles, target.Title)
		}
		if target.RequiresSuggestionConfirm(s.Confirm, dSpec != nil && dSpec.IsConfirmOnly(s.Drop)) {
			needConfirm = true
		}
	}
	if len(entryIDs) == 0 {
		if skippedBusyTitle != "" {
			c.ShowToast(skippedBusyTitle+" 正在运行，完成后可继续执行", now)
		} else {
			c.ShowToast("目标建议均已启动或暂无可执行项", now)
		}
		return
	}

	nodeInputs := make(map[string]string, len(inputsByDrop))
	for id, list := range inputsByDrop {
		if joined := strings.TrimSpace(strings.Join(list, "\n")); joined != "" {
			nodeInputs[id] = joined
		}
	}
	nodeHints := make(map[string]string, len(hintsByDrop))
	for id, list := range hintsByDrop {
		if joined := strings.TrimSpace(strings.Join(list, "；")); joined != "" {
			nodeHints[id] = joined
		}
	}

	rawPrevOut, prevFile := c.cardContextPayload(stickyID, srcDropID)
	prevCallerID, prevRelayDepth := c.cardCallerContext(stickyID, srcDropID)
	nextCallerID := ""
	if len(entryIDs) == 1 {
		nextCallerID = resolveNextCallerDropID(srcDropID, prevCallerID, entryIDs[0])
	}
	srcTitle := srcDropID
	if sd := c.DropByID(srcDropID); sd != nil && strings.TrimSpace(sd.Title) != "" {
		srcTitle = strings.TrimSpace(sd.Title)
	}
	prevOut := strings.TrimSpace(rawPrevOut)
	if prevOut != "" && srcTitle != "" {
		prevOut = fmt.Sprintf("[上游「%s」(%s) 分析结论]\n%s", srcTitle, srcDropID, prevOut)
	}

	var baseInput drop.DropInput
	if len(entryIDs) == 1 && nodeInputs[entryIDs[0]] != "" {
		baseInput = drop.ClassifyInput(nil, nodeInputs[entryIDs[0]], "suggestion")
	} else {
		sum := "承接「" + srcTitle + "」继续排查"
		if srcTitle == "" {
			sum = "承接上游结果继续排查"
		}
		baseInput = drop.DropInput{
			Kind:    drop.KindText,
			Source:  "suggestion",
			Summary: sum,
		}
	}

	if needConfirm {
		reason := "建议继续排查：" + strings.Join(titles, " + ")
		if c.BHT > 0 || c.BHTarget > 0 {
			c.resetBlackHoleInstant()
		}
		c.BoardOpen = true
		c.SettingsOpen = false
		c.ForgeOpen = false
		c.DecisionOpen = false
		c.EditNodeID = ""
		c.StagedInput = &baseInput
		c.PendingDispatch = &PendingDispatch{
			Input:             baseInput,
			NodeIDs:           append([]string(nil), entryIDs...),
			Stages:            [][]string{append([]string(nil), entryIDs...)},
			Hints:             nodeHints,
			NodeInputs:        nodeInputs,
			InitialPrevOutput: prevOut,
			InitialPrevFile:   prevFile,
			CallerDropID:      nextCallerID,
			RelayDepth:        prevRelayDepth,
			OriginalIDs:       append([]string(nil), entryIDs...),
			OriginalStages:    [][]string{append([]string(nil), entryIDs...)},
			Reason:            compactPreview(reason, 42),
			FromSuggestion:    true,
			SuggestionScope:   scopeKey,
			SuggestionItems:   cloneSuggestions(dispatchedSugs),
		}
		c.syncPendingPreviewHighlight()
		c.ShowToast("包含需确认节点 · 请确认后执行", now)
		return
	}

	plan, err := drop.BuildStagedPlan(c.Drops, [][]string{entryIDs}, nodeHints, baseInput)
	if err != nil {
		c.ShowToast("构建后续排查链路失败: "+err.Error(), now)
		return
	}
	if len(nodeInputs) > 0 {
		plan.NodeInputs = nodeInputs
	}
	plan.InitialPrevOutput = prevOut
	plan.InitialPrevFile = prevFile
	plan.CallerDropID = nextCallerID
	plan.RelayDepth = prevRelayDepth
	if len(entryIDs) == 1 {
		plan.Params = c.ResolvedParamsForDrop(c.DropByID(entryIDs[0]))
	}
	c.markSuggestionsRunning(scopeKey, plan.ID, dispatchedSugs, now)

	// Host-aware UX: launching from the Logic Board transitions Focus cleanly to the new plan;
	// launching from a Desktop Glass Sticky keeps the desktop uncluttered without popping the 900px Board!
	if stickyID == "" {
		if c.BHT > 0 || c.BHTarget > 0 {
			c.resetBlackHoleInstant()
		}
		c.BoardOpen = true
		c.SettingsOpen = false
		c.ForgeOpen = false
		c.DecisionOpen = false
		c.EditNodeID = ""
		c.setFocusForPlan(plan, now)
	}
	c.launchPlan(plan, now)
}

func containsExactString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func suggestionsCanBindShortcuts(ctrl *Controller, opts ResultCardViewOpts) bool {
	if ctrl == nil || opts.ReadOnly {
		return false
	}
	if opts.Host == "board" {
		if !ctrl.BoardOpen || ctrl.ForgeOpen || ctrl.SettingsOpen || ctrl.EditNodeID != "" || ctrl.HistoryPopoverOpen || ctrl.PendingDispatch != nil {
			return false
		}
	}
	return true
}

func estimateSuggestionsBarHeight(ctrl *Controller, scopeKey string, sugs []runner.NextSuggestion, width float32) float32 {
	n := len(sugs)
	if n == 0 {
		return 0
	}
	_ = width
	h := float32(22) + float32(n)*34 + float32(max(0, n-1))*5 + 24
	if ctrl != nil && ctrl.SuggestionFocusIndex(scopeKey, n) >= 0 {
		h += 18
	}
	return h
}

func suggestionDistinctContext(title, input string, maxRunes int) string {
	inp := strings.TrimSpace(input)
	if inp == "" {
		return ""
	}
	firstLine := strings.TrimSpace(strings.SplitN(inp, "\n", 2)[0])
	if firstLine == "" || strings.Contains(title, firstLine) {
		return ""
	}
	// Avoid noisy duplication when title already summarizes the main identifiers inside input
	// (e.g. "解冲突 · web-editor (feat-diagram-block)" vs "解决 web-editor feat-diagram-block qa 冲突").
	lowTitle := strings.ToLower(title)
	tokens := strings.Fields(firstLine)
	idTokens := 0
	covered := 0
	for _, tok := range tokens {
		clean := strings.Trim(tok, "(),.:;\"'")
		if len([]rune(clean)) < 3 {
			continue
		}
		isASCIIIdent := false
		for _, r := range clean {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '/' {
				isASCIIIdent = true
				break
			}
		}
		if !isASCIIIdent {
			continue
		}
		idTokens++
		if strings.Contains(lowTitle, strings.ToLower(clean)) {
			covered++
		}
	}
	if idTokens > 0 && covered == idTokens {
		return ""
	}
	return compactPreview(firstLine, maxRunes)
}

func renderCardSuggestionsBar(
	c *ui.Context,
	ctrl *Controller,
	data ResultCardData,
	sugs []runner.NextSuggestion,
	th ThemeTokens,
	w float32,
	opts ResultCardViewOpts,
) {
	if len(sugs) == 0 {
		return
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	ro := opts.ReadOnly
	focusIdx := -1
	if !ro && ctrl != nil {
		focusIdx = ctrl.SuggestionFocusIndex(opts.ScopeKey, len(sugs))
	}

	remaining := sugs
	runningCnt := 0
	if ctrl != nil {
		remaining = ctrl.PendingSuggestions(opts.ScopeKey, sugs)
		for _, s := range sugs {
			if st := ctrl.SuggestionState(opts.ScopeKey, s, now); st != nil && (st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting) {
				runningCnt++
			}
		}
	}

	if suggestionsCanBindShortcuts(ctrl, opts) {
		c.OnWindowShortcut(0, ui.KeyTab, func() {
			ctrl.CycleSuggestionFocus(opts.ScopeKey, len(sugs), 1)
		})
		c.OnWindowShortcut(ui.Shift, ui.KeyTab, func() {
			ctrl.CycleSuggestionFocus(opts.ScopeKey, len(sugs), -1)
		})
		if focusIdx >= 0 && focusIdx < len(sugs) {
			picked := sugs[focusIdx]
			c.OnWindowShortcut(0, ui.KeyEnter, func() {
				ctrl.TriggerSuggestion(opts.StickyID, data.DropID, opts.ScopeKey, picked, now)
			})
		}
		c.OnWindowShortcut(ui.Cmd, ui.KeyEnter, func() {
			if len(remaining) > 0 {
				ctrl.TriggerSuggestions(opts.StickyID, data.DropID, opts.ScopeKey, remaining, now)
			} else {
				ctrl.TriggerSuggestions(opts.StickyID, data.DropID, opts.ScopeKey, sugs, now)
			}
		})
	}

	innerW := w - 20
	if innerW < 100 {
		innerW = 100
	}
	maxTitleRunes := 28
	if w >= 500 {
		maxTitleRunes = 64
	} else if w >= 340 {
		maxTitleRunes = 34
	}
	hoveredIdx := -1

	c.Key(opts.ScopeKey + ":next-suggestions")
	container := ui.Column(c).
		Width(w).
		Radius(12).
		Padding(9, 10).
		Gap(6).
		Draw(func(p *ui.Painter, r ui.Rect) {
			paintV22ObsidianCard(p, r, 12, ui.Hex("#0B0C11"), ui.RGBA(255, 255, 255, 0.08), 0, 0, 0, 0.05)
		})

	container.Children(func() {
		// Top instrument header: quiet title + Tab hint left, dynamic "全部运行 (N) / 运行剩余 (M)" capsule right.
		ui.Row(c).Width(innerW).Height(22).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "建议继续排查").FontSize(10.6).FontWeight(620).TextColor(th.TextSecondary).SingleLine()
			if !ro {
				hintTxt := "Tab 接力"
				if focusIdx >= 0 {
					hintTxt = "Tab 选 · ↵ 跑"
				}
				ui.Text(c, "· "+hintTxt).FontSize(9.6).TextColor(th.TextMuted).SingleLine()
			}
			ui.Spacer(c)

			if len(sugs) >= 2 && !ro {
				if len(remaining) > 0 {
					batchTxt := fmt.Sprintf("全部运行 (%d)", len(sugs))
					if len(remaining) < len(sugs) {
						batchTxt = fmt.Sprintf("运行剩余 (%d)", len(remaining))
					}
					c.Key(opts.ScopeKey + ":sug-run-all")
					allBtn := ui.Row(c).
						Height(22).
						Padding(0, 9).
						Radius(7).
						Background(th.AccentPillBg).
						Border(0.8, th.AccentPillBorder).
						AlignItems(ui.Center).
						Gap(5).
						Shrink(0).
						Cursor(ui.CursorPointer).
						Label("并发执行全部建议")
					applyHoverLift(allBtn, 7, false).Children(func() {
						ui.Box(c).Size(9, 9).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
							paintWonderIcon(p, "play", r, th.AccentPillInk)
						})
						ui.Text(c, batchTxt).FontSize(9.8).FontWeight(640).TextColor(th.AccentPillInk).SingleLine()
						ui.Text(c, "⌘↵").Font(fontCodeMono).FontSize(9.0).TextColor(th.TextMuted).SingleLine()
					})
					if allBtn.Clicked() && ctrl != nil {
						ctrl.TriggerSuggestions(opts.StickyID, data.DropID, opts.ScopeKey, remaining, now)
					}
				} else {
					doneLbl := "已全部完成"
					if runningCnt > 0 {
						doneLbl = "全部运行中"
					}
					ui.Box(c).
						Height(22).
						Padding(0, 8).
						Radius(7).
						Background(ui.RGBA(255, 255, 255, 0.04)).
						Border(0.7, ui.RGBA(255, 255, 255, 0.08)).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Shrink(0).
						Children(func() {
							ui.Text(c, doneLbl).FontSize(9.8).FontWeight(600).TextColor(th.TextMuted).SingleLine()
						})
				}
			}
		})

		usedLabels := make(map[string]int, len(sugs))
		for idx, sug := range sugs {
			isFocused := idx == focusIdx && !ro
			var liveSt *SuggestionRunState
			if ctrl != nil {
				liveSt = ctrl.SuggestionState(opts.ScopeKey, sug, now)
			}
			isRowRunning := liveSt != nil && (liveSt.Status == runner.StatusRunning || liveSt.Status == runner.StatusWaiting)
			isRowDone := liveSt != nil && (liveSt.Status == runner.StatusPass || liveSt.Status == runner.StatusWarn)
			isRowFail := liveSt != nil && liveSt.Status == runner.StatusFail

			targetDrop := (*drop.Drop)(nil)
			targetEng := ""
			if ctrl != nil {
				targetDrop = ctrl.DropByID(sug.Drop)
				if targetDrop != nil {
					targetEng = ctrl.ResolvedEngineForDrop(targetDrop)
				}
			}

			baseLbl := "建议执行:" + sug.Drop
			if cnt := usedLabels[baseLbl]; cnt > 0 {
				baseLbl = fmt.Sprintf("%s:%d", baseLbl, cnt+1)
			}
			usedLabels[baseLbl]++

			rowBg := ui.Hex("#12131A")
			rowBrd := ui.RGBA(255, 255, 255, 0.075)
			txtCol := th.TextPrimary
			switch {
			case ro:
				rowBg = ui.RGBA(255, 255, 255, 0.02)
				rowBrd = ui.RGBA(255, 255, 255, 0.05)
				txtCol = th.TextMuted
			case isRowRunning:
				rowBg = ui.RGBA(245, 158, 11, 0.06)
				if th.Name == ThemeModeMono {
					rowBg = ui.RGBA(255, 255, 255, 0.05)
				}
				rowBrd = th.AccentPillBorder
			case isRowDone:
				rowBg = ui.RGBA(16, 185, 129, 0.055)
				rowBrd = ui.RGBA(52, 211, 153, 0.24)
			case isFocused:
				rowBg = th.AccentPillBg
				rowBrd = th.AccentPillBorder
			}

			c.Key(fmt.Sprintf("%s:sug:%d:%s", opts.ScopeKey, idx, sug.Drop))
			pill := ui.Row(c).
				Width(innerW).
				Height(34).
				Padding(0, 9).
				Radius(9).
				Background(rowBg).
				Border(0.85, rowBrd).
				AlignItems(ui.Center).
				Gap(8).
				Label(baseLbl)
			if !ro {
				pill = applyHoverLift(pill, 9, false).Cursor(ui.CursorPointer)
			}
			hov := pill.Hovered()

			titleTxt := strings.TrimSpace(sug.Title)
			if titleTxt == "" && targetDrop != nil {
				titleTxt = targetDrop.Title
			}
			if titleTxt == "" {
				titleTxt = sug.Drop
			}
			paramPreview := suggestionDistinctContext(titleTxt, sug.Input, 22)

			pill.Children(func() {
				// 1. Instrument icon well (22x22)
				ui.Box(c).
					Size(22, 22).
					Radius(6).
					Background(ui.RGBA(255, 255, 255, 0.045)).
					Border(0.65, ui.RGBA(255, 255, 255, 0.085)).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Shrink(0).
					Children(func() {
						if targetEng != "" {
							ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
								paintAgentIcon(p, r, targetEng)
							})
						} else {
							ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "chev-r", r, th.AccentPillInk)
							})
						}
					})

				// 2. Full readable title + optional non-redundant target badge
				ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, compactPreview(titleTxt, maxTitleRunes)).FontSize(11.2).FontWeight(580).TextColor(txtCol).Shrink(1).SingleLine()
					if paramPreview != "" {
						pEl := ui.Text(c, paramPreview).FontSize(9.8).TextColor(th.TextMuted).Shrink(0).SingleLine()
						applySmartMono(pEl, paramPreview)
					}
				})

				// 3. Right 4-state lifecycle action capsule
				if ro {
					return
				}
				switch {
				case isRowRunning:
					elTxt := "运行中"
					if liveSt.Elapsed > 0 {
						elTxt = "运行中 " + formatElapsed(liveSt.Elapsed)
					}
					ui.Row(c).
						Height(22).
						Padding(0, 8).
						Radius(6).
						Background(th.AccentPillBg).
						Border(0.8, th.AccentPillBorder).
						AlignItems(ui.Center).
						Gap(5).
						Shrink(0).
						Children(func() {
							ui.Box(c).Size(6, 6).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								p.Fill(r, th.AccentPillInk, 3)
							})
							eEl := ui.Text(c, elTxt).FontSize(9.8).FontWeight(620).TextColor(th.AccentPillInk).SingleLine()
							applySmartMono(eEl, elTxt)
						})

				case isRowDone:
					ui.Row(c).
						Height(22).
						Padding(0, 8).
						Radius(6).
						Background(ui.RGBA(16, 185, 129, 0.12)).
						Border(0.75, ui.RGBA(52, 211, 153, 0.30)).
						AlignItems(ui.Center).
						Gap(4).
						Shrink(0).
						Children(func() {
							ui.Box(c).Size(10, 10).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "check", r, ui.Hex("#34d399"))
							})
							ui.Text(c, "查看").FontSize(9.8).FontWeight(620).TextColor(ui.Hex("#6ee7b7")).SingleLine()
						})

				case isRowFail:
					ui.Row(c).
						Height(22).
						Padding(0, 8).
						Radius(6).
						Background(th.FailBg).
						Border(0.75, th.FailBorder).
						AlignItems(ui.Center).
						Gap(4).
						Shrink(0).
						Children(func() {
							ui.Box(c).Size(10, 10).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "refresh", r, th.FailText)
							})
							ui.Text(c, "重试").FontSize(9.8).FontWeight(620).TextColor(th.FailText).SingleLine()
						})

				default:
					if isFocused {
						ui.Box(c).
							Height(18).
							Padding(0, 5).
							Radius(4).
							Background(ui.RGBA(255, 255, 255, 0.06)).
							Border(0.6, ui.RGBA(255, 255, 255, 0.14)).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Shrink(0).
							Children(func() {
								ui.Text(c, "↵").Font(fontCodeMono).FontSize(9.0).FontWeight(650).TextColor(th.AccentPillInk).SingleLine()
							})
					}
					capBg := ui.RGBA(255, 255, 255, 0.055)
					capBrd := ui.RGBA(255, 255, 255, 0.12)
					capInk := th.TextPrimary
					if hov || isFocused {
						capBg = th.TextPrimary
						capBrd = th.TextPrimary
						capInk = th.InkDark
					}
					runLbl := "运行"
					if sug.Confirm {
						runLbl = "确认运行"
					}
					ui.Row(c).
						Height(22).
						Padding(0, 8).
						Radius(6).
						Background(capBg).
						Border(0.75, capBrd).
						AlignItems(ui.Center).
						Gap(4).
						Shrink(0).
						Children(func() {
							ui.Box(c).Size(9, 9).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "play", r, capInk)
							})
							ui.Text(c, runLbl).FontSize(9.8).FontWeight(630).TextColor(capInk).SingleLine()
						})
				}
			})

			if hov {
				hoveredIdx = idx
			}
			if !ro && pill.Clicked() && ctrl != nil {
				ctrl.TriggerSuggestion(opts.StickyID, data.DropID, opts.ScopeKey, sug, now)
			}
		}

		previewIdx := focusIdx
		if hoveredIdx >= 0 {
			previewIdx = hoveredIdx
		}
		if previewIdx >= 0 && previewIdx < len(sugs) {
			ps := sugs[previewIdx]
			detail := strings.TrimSpace(ps.Why)
			distinct := suggestionDistinctContext(ps.Title, ps.Input, 28)
			if distinct == "" && detail == "" {
				distinct = suggestionDistinctContext(ps.Title, ps.Hint, 28)
			}
			if distinct != "" {
				if detail != "" {
					detail += " · " + distinct
				} else {
					detail = distinct
				}
			} else if detail == "" && strings.TrimSpace(ps.Hint) != "" {
				detail = strings.TrimSpace(ps.Hint)
			}
			if detail != "" {
				ui.Box(c).Width(innerW).Padding(2, 0, 1, 2).Children(func() {
					ui.Text(c, compactPreview(detail, 64)).FontSize(9.8).TextColor(th.TextSecondary).Width(innerW - 2).SingleLine()
				})
			}
		}
	})
}
