package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/runner"
)

// ResultCardViewOpts configures how RenderResultCardBody renders within a host container.
type ResultCardViewOpts struct {
	Host        string // "board" | "sticky"
	ScopeKey    string
	StickyID    string
	Tier        string // TierPeek | TierStandard | TierWide
	ActiveTab   string // "summary" | "detail"
	OnTabChange func(tab string)
	Width       float32
	MaxBodyH    float32
	ReadOnly    bool
	AllowSplit  bool
	Now         time.Time
}

// RenderResultCardBody renders the unified ResultCard body shared between Board Focus Card
// and Floating Desktop Sticky Notes across all three density tiers (Peek / Standard / Wide).
func RenderResultCardBody(c *ui.Context, ctrl *Controller, data ResultCardData, th ThemeTokens, opts ResultCardViewOpts) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	tier := opts.Tier
	if tier == "" {
		tier = TierStandard
	}
	w := opts.Width
	if w < 120 {
		w = 240
	}
	ctx := ResultCardCtx{
		Ctrl:           ctrl,
		Theme:          th,
		Now:            now,
		ScopeKey:       opts.ScopeKey,
		StickyID:       opts.StickyID,
		DropID:         data.DropID,
		CallerDropID:   data.CallerDropID,
		Blocks:         data.Blocks,
		LiveBadges:     data.LiveBadges,
		LiveParams:     data.LiveParams,
		LiveInputText:  data.LiveInputText,
		LiveInputFiles: data.LiveInputFiles,
		Tier:           tier,
		ReadOnly:       opts.ReadOnly,
		Host:           opts.Host,
	}

	validSugs := (*Controller)(nil).ValidCardSuggestions(data.DropID, data.Suggestions)
	if ctrl != nil {
		validSugs = ctrl.ValidCardSuggestions(data.DropID, data.Suggestions)
	}

	if tier == TierPeek {
		renderCardPeekBody(c, data, validSugs, th, w, ctx)
		return
	}

	bodyBlocks, actionBlocks, bodyBadges := splitPinnedActionBlocks(data.Blocks, data.LiveBadges)
	if hasResumeCallerAction(ctrl, data.DropID, data.CallerDropID, actionBlocks) {
		// Suppress duplicate caller suggestion while an explicit "Confirm & Resume Caller" action button is pinned.
		filtered := make([]runner.NextSuggestion, 0, len(validSugs))
		for _, s := range validSugs {
			if s.Drop != data.CallerDropID {
				filtered = append(filtered, s)
			}
		}
		validSugs = filtered
	}
	scrollData := data
	scrollData.Blocks = bodyBlocks
	scrollData.LiveBadges = bodyBadges

	hasSummary := hasSummaryContent(data)
	hasDetail := hasDetailContent(data)
	activeTab := opts.ActiveTab
	if activeTab != "detail" {
		activeTab = "summary"
	}
	if !hasSummary && hasDetail {
		activeTab = "detail"
	}
	if activeTab == "detail" && !hasDetail {
		activeTab = "summary"
	}

	bodyH := opts.MaxBodyH
	if bodyH <= 0 {
		bodyH = 220
	}

	actionDockH := float32(0)
	if activeTab == "summary" && len(actionBlocks) > 0 {
		actionDockH = estimatePinnedActionDockHeight(ctrl, opts.StickyID, data.DropID, actionBlocks, w)
	}
	sugH := estimateSuggestionsBarHeight(ctrl, opts.ScopeKey, validSugs, w)

	contentH := bodyH
	dockGapCount := 0
	if actionDockH > 0 {
		if contentH-actionDockH-8 >= 72 {
			contentH -= actionDockH + 8
			dockGapCount++
		} else {
			// Extremely tight container fallback: keep actions inline inside scroll rather than clipping.
			actionDockH = 0
			scrollData = data
		}
	}
	summaryCtx := ctx
	summaryCtx.Blocks = scrollData.Blocks
	summaryCtx.LiveBadges = scrollData.LiveBadges
	if sugH > 0 {
		if contentH-sugH-8 >= 64 {
			contentH -= sugH + 8
			dockGapCount++
		} else {
			sugH = 0
		}
	}
	outerGap := float32(0)
	if dockGapCount > 0 {
		outerGap = 8
	}

	hlCol := th.TextPrimary
	if data.Status == "fail" && len(data.Blocks) == 0 && len(data.Checks) == 0 {
		hlCol = th.FailText
	}
	headlineTxt := strings.TrimSpace(data.Headline)

	// Diff-centric cards need full horizontal width (~560px) for unified code hunks & decision tables;
	// detail prose remains 1 click away via the top 汇总 | 详情 segmented toggle.
	isDiffCentric := strings.EqualFold(data.Archetype, "diff") || blocksContainType(bodyBlocks, "diff")
	splitCols := tier == TierWide && opts.AllowSplit && !isDiffCentric && w >= 540 && hasSummary && hasDetail
	if splitCols {
		leftW := float32(int(w * 0.48))
		rightW := w - leftW - 19
		ui.Column(c).Width(w).Height(bodyH).Gap(outerGap).Children(func() {
			ui.Column(c).Width(w).Height(contentH).Gap(7).Children(func() {
				if headlineTxt != "" {
					ui.Text(c, headlineTxt).FontSize(12.2).FontWeight(620).LineHeight(1.42).TextColor(hlCol).Shrink(0)
				}
				ui.Row(c).Width(w).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Gap(9).Children(func() {
					ui.Column(c).Width(leftW).AlignSelf(ui.Stretch).MinHeight(0).Children(func() {
						ui.Scroll(c).Width(leftW).Grow(1).MinHeight(0).Children(func() {
							renderCardSummaryContent(c, ctrl, scrollData, nil, th, leftW-6, summaryCtx, false)
						})
					})
					ui.Box(c).Width(1).AlignSelf(ui.Stretch).Background(ui.RGBA(255, 255, 255, 0.08))
					ui.Column(c).
						Width(rightW).
						AlignSelf(ui.Stretch).
						MinHeight(0).
						Radius(11).
						Background(ui.RGBA(255, 255, 255, 0.024)).
						Border(0.8, ui.RGBA(255, 255, 255, 0.075)).
						Children(func() {
							ui.Scroll(c).Width(rightW).Grow(1).MinHeight(0).Children(func() {
								ui.Column(c).Width(rightW-6).Padding(10, 12).Children(func() {
									renderCardDetailContent(c, ctrl, data, th, rightW-30, opts)
								})
							})
						})
				})
			})
			if actionDockH > 0 {
				renderPinnedActionDock(c, actionBlocks, w, ctx)
			}
			if sugH > 0 {
				renderCardSuggestionsBar(c, ctrl, data, validSugs, th, w, opts)
			}
		})
		return
	}

	var inlineSugs []runner.NextSuggestion
	if len(validSugs) > 0 && sugH == 0 {
		inlineSugs = validSugs
	}
	scrollInnerW := w - 6
	if scrollInnerW < 100 {
		scrollInnerW = w
	}
	ui.Column(c).Width(w).Height(bodyH).Gap(outerGap).Children(func() {
		ui.Column(c).Width(w).Height(contentH).Gap(7).Children(func() {
			if headlineTxt != "" {
				ui.Text(c, headlineTxt).FontSize(12.0).FontWeight(610).LineHeight(1.42).TextColor(hlCol).Shrink(0)
			}
			if hasSummary && hasDetail {
				renderCardSegmentedToggle(c, opts.Host, opts.ScopeKey, w, activeTab, th, opts.OnTabChange)
			}
			ui.Scroll(c).Width(w).Grow(1).MinHeight(0).Children(func() {
				if activeTab == "detail" && hasDetail {
					renderCardDetailContent(c, ctrl, data, th, scrollInnerW, opts)
				} else {
					renderCardSummaryContent(c, ctrl, scrollData, inlineSugs, th, scrollInnerW, summaryCtx, false)
				}
			})
		})
		if actionDockH > 0 {
			renderPinnedActionDock(c, actionBlocks, w, ctx)
		}
		if sugH > 0 {
			renderCardSuggestionsBar(c, ctrl, data, validSugs, th, w, opts)
		}
	})
}

func splitPinnedActionBlocks(blocks []runner.CardBlock, liveBadges map[int]LiveBlockBadge) (bodyBlocks, actionBlocks []runner.CardBlock, bodyBadges map[int]LiveBlockBadge) {
	if len(blocks) == 0 {
		return nil, nil, liveBadges
	}
	if len(liveBadges) > 0 {
		bodyBadges = make(map[int]LiveBlockBadge, len(liveBadges))
	}
	for idx, b := range blocks {
		if strings.EqualFold(strings.TrimSpace(b.Type), "actions") && len(b.Actions) > 0 {
			actionBlocks = append(actionBlocks, b)
		} else {
			if bdg, ok := liveBadges[idx]; ok {
				bodyBadges[len(bodyBlocks)] = bdg
			}
			bodyBlocks = append(bodyBlocks, b)
		}
	}
	return bodyBlocks, actionBlocks, bodyBadges
}

func resolveCardActionDisplayTitle(ctrl *Controller, dropID, callerDropID string, act runner.BlockAction) string {
	title := strings.TrimSpace(act.Title)
	if title == "" {
		title = act.ID
	}
	if ctrl == nil || callerDropID == "" || dropID == "" {
		return title
	}
	d := ctrl.DropByID(dropID)
	if d == nil || len(d.Actions) == 0 {
		return title
	}
	decl, ok := d.Actions[strings.TrimSpace(act.ID)]
	if !ok || !decl.ResumeCaller {
		return title
	}
	caller := ctrl.DropByID(callerDropID)
	if caller == nil || strings.TrimSpace(caller.Title) == "" {
		return title
	}
	return title + " · 并继续 " + strings.TrimSpace(caller.Title)
}

func hasResumeCallerAction(ctrl *Controller, dropID, callerDropID string, actionBlocks []runner.CardBlock) bool {
	if ctrl == nil || callerDropID == "" || dropID == "" || len(actionBlocks) == 0 {
		return false
	}
	d := ctrl.DropByID(dropID)
	if d == nil || len(d.Actions) == 0 {
		return false
	}
	for _, blk := range actionBlocks {
		for _, act := range blk.Actions {
			if decl, ok := d.Actions[strings.TrimSpace(act.ID)]; ok && decl.ResumeCaller {
				return true
			}
		}
	}
	return false
}

func estimatePinnedActionDockHeight(ctrl *Controller, stickyID, dropID string, actionBlocks []runner.CardBlock, w float32) float32 {
	if len(actionBlocks) == 0 {
		return 0
	}
	perRow := 3
	if w < 330 {
		perRow = 2
	}
	total := float32(8) // top divider padding
	for i, blk := range actionBlocks {
		if i > 0 {
			total += 6
		}
		if strings.TrimSpace(blk.Title) != "" {
			total += 20
		}
		rows := (len(blk.Actions) + perRow - 1) / perRow
		if rows < 1 {
			rows = 1
		}
		total += float32(rows)*29 + float32(max(0, rows-1))*6
	}
	if ctrl != nil {
		key := stickyID
		if key == "" {
			key = "focus:" + dropID
		}
		if ctrl.StickyActionRunning[key] {
			total += 36
		} else if out := strings.TrimSpace(ctrl.StickyActionOutputs[key]); out != "" {
			lines := min(3, strings.Count(out, "\n")+1)
			total += float32(28 + lines*15)
		}
	}
	return total
}

func renderPinnedActionDock(c *ui.Context, actionBlocks []runner.CardBlock, w float32, ctx ResultCardCtx) {
	dockCtx := ctx
	ui.Column(c).
		Width(w).
		Padding(7, 0, 0, 0).
		BorderWidth(0.8, 0, 0, 0).
		BorderColor(ui.RGBA(255, 255, 255, 0.08)).
		Gap(6).
		Shrink(0).
		Children(func() {
			for idx, blk := range actionBlocks {
				c.Key(fmt.Sprintf("%s:pinned-act-blk:%d", ctx.ScopeKey, idx))
				if r := LookupBlockRenderer("actions"); r != nil {
					r.RenderFull(c, blk, 100+idx, w, dockCtx)
				}
			}
			renderInlineStickyActionStatus(c, ctx.Ctrl, ctx.StickyID, ctx.DropID, w, ctx.Theme)
		})
}

func renderCardPeekBody(c *ui.Context, data ResultCardData, validSugs []runner.NextSuggestion, th ThemeTokens, w float32, ctx ResultCardCtx) {
	hlCol := th.TextPrimary
	if data.Status == "fail" {
		hlCol = th.FailText
	}
	ui.Column(c).Width(w).Gap(5).Children(func() {
		if data.Headline != "" || len(validSugs) > 0 {
			ui.Row(c).Width(w).AlignItems(ui.Center).Gap(6).Children(func() {
				hlMax := 52
				if len(validSugs) > 0 {
					hlMax = 38
				}
				if data.Headline != "" {
					ui.Text(c, compactPreview(data.Headline, hlMax)).FontSize(12.0).FontWeight(620).TextColor(hlCol).Grow(1).SingleLine()
				} else {
					ui.Spacer(c)
				}
				if len(validSugs) > 0 {
					ui.Row(c).
						Height(18).
						Padding(0, 7).
						Radius(9).
						Background(ui.RGBA(255, 255, 255, 0.05)).
						Border(0.65, ui.RGBA(255, 255, 255, 0.10)).
						AlignItems(ui.Center).
						Shrink(0).
						Children(func() {
							ui.Text(c, fmt.Sprintf("%d 建议", len(validSugs))).FontSize(9.6).FontWeight(560).TextColor(th.TextSecondary).SingleLine()
						})
				}
			})
		}
		arch := LookupCardArchetype(data.Archetype)
		peekOrder := data.PeekBlocks
		if len(peekOrder) == 0 {
			peekOrder = arch.PeekOrder
		}
		rendered := renderPeekBlockPreview(c, data.Blocks, peekOrder, w, ctx)
		if !rendered && len(data.Summary) > 0 {
			for i, line := range data.Summary {
				if i >= 2 {
					break
				}
				ui.Row(c).Width(w).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(4, 4).Radius(2).Background(th.TextMuted)
					ui.Text(c, compactPreview(line, 38)).FontSize(11.0).TextColor(th.TextSecondary).Grow(1).SingleLine()
				})
			}
			rendered = true
		}
		if !rendered && len(data.Checks) > 0 {
			for i, chk := range data.Checks {
				if i >= 2 {
					break
				}
				col := th.TraceDone
				mark := "✓ "
				if !chk.Passed {
					col = th.FailText
					mark = "✗ "
				}
				txt := strings.TrimSpace(chk.Label)
				if txt == "" {
					txt = chk.ID
				}
				ui.Text(c, compactPreview(mark+txt, 38)).FontSize(11.0).TextColor(col).SingleLine()
			}
		}
	})
}

func hasSummaryContent(data ResultCardData) bool {
	return data.Headline != "" ||
		len(data.Blocks) > 0 ||
		len(data.LivePendingBadges) > 0 ||
		len(data.Summary) > 0 ||
		len(data.Checks) > 0 ||
		len(data.Links) > 0 ||
		len(data.Suggestions) > 0 ||
		len(data.OutputFiles) > 0
}

func hasDetailContent(data ResultCardData) bool {
	md := strings.TrimSpace(data.DetailMD)
	hl := strings.TrimSpace(data.Headline)
	return (md != "" && md != hl) ||
		len(data.Steps) > 0 ||
		strings.TrimSpace(data.Transcript) != "" ||
		strings.TrimSpace(data.SessionInfo) != ""
}

// renderCardSegmentedToggle renders V22 frosted neutral 汇总 | 详情 tabs hugging their content width (.rc-seg).
func renderCardSegmentedToggle(c *ui.Context, host, scopeKey string, w float32, activeTab string, th ThemeTokens, onChange func(string)) {
	prefix := "结果视图:"
	if host == "sticky" {
		prefix = "贴板切换:"
	}
	tabs := []struct {
		id    string
		title string
	}{
		{"summary", "汇总"},
		{"detail", "详情"},
	}
	ui.Row(c).Width(w).AlignItems(ui.Center).Children(func() {
		ui.Row(c).
			Radius(8).
			Background(ui.RGBA(255, 255, 255, 0.04)).
			Border(0.8, ui.RGBA(255, 255, 255, 0.08)).
			Padding(2, 2).
			Gap(2).
			AlignItems(ui.Center).
			Children(func() {
				for _, tab := range tabs {
					isAct := activeTab == tab.id
					bg := ui.Transparent
					col := ui.Hex("#8c8e99")
					weight := 560
					if isAct {
						bg = ui.RGBA(255, 255, 255, 0.12)
						col = th.TextPrimary
						weight = 620
					}
					c.Key(scopeKey + ":seg:" + tab.id)
					btn := ui.Box(c).
						Height(21).
						Padding(0, 10).
						Radius(6).
						Background(bg).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Cursor(ui.CursorPointer).
						Label(prefix + tab.title)
					btn.Children(func() {
						ui.Text(c, tab.title).FontSize(10.6).FontWeight(weight).TextColor(col).SingleLine()
					})
					if btn.Clicked() && onChange != nil && activeTab != tab.id {
						onChange(tab.id)
					}
				}
			})
	})
}

func renderCardSummaryContent(c *ui.Context, ctrl *Controller, data ResultCardData, inlineSugs []runner.NextSuggestion, th ThemeTokens, w float32, ctx ResultCardCtx, showHeadline bool) {
	ui.Column(c).Width(w).Gap(9).Children(func() {
		if showHeadline && data.Headline != "" {
			hlCol := th.TextPrimary
			if data.Status == "fail" {
				hlCol = th.FailText
			}
			ui.Text(c, data.Headline).FontSize(12.0).FontWeight(610).LineHeight(1.42).TextColor(hlCol)
		}

		blocks := data.Blocks
		if len(blocks) == 0 && len(data.Summary) > 0 {
			if kvBlock, ok := buildAutoKVBlock(data.Summary); ok {
				blocks = []runner.CardBlock{kvBlock}
			}
		}

		if !ctx.ReadOnly && len(data.LivePendingBadges) > 0 {
			for _, pb := range data.LivePendingBadges {
				renderLiveBlockBadgeBar(c, pb, w, ctx)
			}
		}
		if len(blocks) > 0 {
			renderResultBlocksWithCtx(c, blocks, w, ctx)
		} else if len(data.Summary) > 0 {
			ui.Column(c).Width(w).Gap(5).Children(func() {
				for idx, line := range data.Summary {
					lnTxt := line
					c.Key(fmt.Sprintf("%s:sum:%d", ctx.ScopeKey, idx))
					row := ui.Row(c).
						Width(w).
						Radius(9).
						Background(ui.RGBA(255, 255, 255, 0.035)).
						Border(0.7, ui.RGBA(255, 255, 255, 0.075)).
						Padding(7, 10).
						Gap(8).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(fmt.Sprintf("复制要点:%d", idx))
					applyHoverLift(row, 9, false).Children(func() {
						ui.Box(c).Size(5, 5).Radius(2.5).Shrink(0).Background(th.TextMuted)
						renderInlineMarkdownText(c, lnTxt, 11.4, th.TextPrimary, th.TextPrimary).Grow(1)
					})
					if row.Clicked() && ctrl != nil {
						if ctrl.Callbacks.OnCopy != nil {
							ctrl.Callbacks.OnCopy(lnTxt)
						}
						ctrl.ShowToast("已复制摘要", ctx.Now)
					}
				}
			})
		}

		if len(data.Checks) > 0 {
			ui.Column(c).Width(w).Gap(5).Children(func() {
				for idx, chk := range data.Checks {
					bg := ui.RGBA(16, 185, 129, 0.08)
					brd := ui.RGBA(52, 211, 153, 0.24)
					ink := ui.Hex("#6ee7b7")
					mark := "✓ "
					if !chk.Passed {
						bg = th.FailBg
						brd = ui.RGBA(244, 63, 94, 0.28)
						ink = th.FailText
						mark = "✕ "
					}
					c.Key(fmt.Sprintf("%s:chk:%d", ctx.ScopeKey, idx))
					ui.Column(c).
						Width(w).
						Radius(10).
						Background(bg).
						Border(0.8, brd).
						Padding(8, 10).
						Gap(2).
						Children(func() {
							title := chk.ID
							if chk.Label != "" {
								if title != "" {
									title += " · " + chk.Label
								} else {
									title = chk.Label
								}
							}
							ui.Text(c, mark+title).FontSize(11.2).FontWeight(640).TextColor(ink)
							if chk.Evidence != "" {
								ev := ui.Text(c, compactPreview(chk.Evidence, 64)).FontSize(10.4).LineHeight(1.42).TextColor(ui.Hex("#9ea4b0"))
								applySmartMono(ev, chk.Evidence)
							}
						})
				}
			})
		}

		if len(data.Links) > 0 && !blocksContainType(blocks, "links") {
			ui.Row(c).Width(w).Gap(6).Wrap().Children(func() {
				for idx, lk := range data.Links {
					c.Key(fmt.Sprintf("%s:link:%d", ctx.ScopeKey, idx))
					label := lk.Label
					if label == "" {
						label = compactPreview(lk.Value, 18)
					}
					chip := ui.Row(c).
						Height(25).
						Padding(0, 9).
						Radius(8).
						Background(th.AccentPillBg).
						Border(0.8, th.AccentPillBorder).
						Gap(5).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					chip.Children(func() {
						ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
							paintWonderIcon(p, "link", r, th.AccentPillInk)
						})
						lblEl := ui.Text(c, label).FontSize(10.5).FontWeight(560).TextColor(th.AccentPillInk).SingleLine()
						applySmartMono(lblEl, label)
					})
					if chip.Clicked() && ctrl != nil && ctrl.Callbacks.OnCopy != nil {
						ctrl.Callbacks.OnCopy(lk.Value)
					}
				}
			})
		}

		if len(data.OutputFiles) > 0 {
			ui.Row(c).Width(w).Gap(6).Wrap().Children(func() {
				for idx, fpath := range data.OutputFiles {
					c.Key(fmt.Sprintf("%s:ofile:%d", ctx.ScopeKey, idx))
					base := filepath.Base(fpath)
					fChip := ui.Row(c).
						Height(25).
						Padding(0, 9).
						Radius(8).
						Background(ui.RGBA(255, 255, 255, 0.045)).
						Border(0.8, ui.RGBA(255, 255, 255, 0.10)).
						Gap(5).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					fChip.Children(func() {
						ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
							paintWonderIcon(p, "file", r, th.TextSecondary)
						})
						ui.Text(c, compactPreview(base, 24)).Font(fontCodeMono).FontSize(10.2).TextColor(th.TextSecondary).SingleLine()
					})
					if fChip.Clicked() && ctrl != nil && ctrl.Callbacks.OnOpenPath != nil {
						ctrl.Callbacks.OnOpenPath(fpath)
					}
				}
			})
		}

		if len(inlineSugs) > 0 {
			renderCardSuggestionsBar(c, ctrl, data, inlineSugs, th, w, ResultCardViewOpts{
				Host:     ctx.Host,
				ScopeKey: ctx.ScopeKey,
				StickyID: ctx.StickyID,
				Tier:     ctx.Tier,
				Width:    w,
				ReadOnly: ctx.ReadOnly,
				Now:      ctx.Now,
			})
		}
	})
}

func renderCardDetailContent(c *ui.Context, ctrl *Controller, data ResultCardData, th ThemeTokens, w float32, opts ResultCardViewOpts) {
	traceItems := compactTimelineStrings(data.Steps)
	rawTranscript := strings.TrimSpace(data.Transcript)
	if isRawStreamJSON(rawTranscript) {
		rawTranscript = ""
	}
	if rawTranscript != "" && rawTranscript == strings.TrimSpace(data.DetailMD) {
		rawTranscript = ""
	}
	hasTrace := len(traceItems) > 0 || rawTranscript != "" || strings.TrimSpace(data.SessionInfo) != ""

	ui.Column(c).Width(w).Gap(8).Children(func() {
		if strings.TrimSpace(data.DetailMD) != "" {
			renderMarkdownBlock(c, ctrl, data.DetailMD, w, th, false)
		} else if !hasTrace {
			ui.Text(c, "暂无补充详情").FontSize(11.2).TextColor(th.TextMuted)
		}

		if hasTrace {
			expanded := isCardTraceExpanded(ctrl, opts.ScopeKey, opts.StickyID)
			c.Key(opts.ScopeKey + ":trace-toggle")
			hdr := ui.Row(c).
				Width(w).
				Height(28).
				Padding(0, 9).
				Radius(8).
				Background(ui.RGBA(255, 255, 255, 0.035)).
				Border(0.7, ui.RGBA(255, 255, 255, 0.08)).
				AlignItems(ui.Center).
				Gap(6).
				Cursor(ui.CursorPointer).
				Label("切换执行过程明细")
			hdr.Children(func() {
				iconName := "list"
				if expanded {
					iconName = "collapse"
				}
				ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
					paintWonderIcon(p, iconName, r, th.TextSecondary)
				})
				ui.Text(c, "执行过程 / 会话记录").FontSize(10.6).FontWeight(580).TextColor(ui.Hex("#9a9da9")).Grow(1).SingleLine()
				if len(traceItems) > 0 {
					ui.Text(c, fmt.Sprintf("%d 条", len(traceItems))).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
				}
				actionTxt := "展开"
				if expanded {
					actionTxt = "收起"
				}
				ui.Text(c, actionTxt).FontSize(10.0).TextColor(th.TextSecondary).SingleLine()
			})
			if hdr.Clicked() && ctrl != nil {
				ctrl.ToggleCardTraceExpanded(opts.ScopeKey, opts.StickyID)
			}

			if expanded {
				ui.Column(c).
					Width(w).
					Radius(9).
					Background(ui.RGBA(255, 255, 255, 0.02)).
					Border(0.7, ui.RGBA(255, 255, 255, 0.065)).
					Padding(8, 10).
					Gap(5).
					Children(func() {
						if strings.TrimSpace(data.SessionInfo) != "" {
							sEl := ui.Text(c, data.SessionInfo).FontSize(10.0).TextColor(th.TraceActive).SingleLine()
							applySmartMono(sEl, data.SessionInfo)
						}
						for idx, item := range traceItems {
							c.Key(fmt.Sprintf("%s:step:%d", opts.ScopeKey, idx))
							renderCompactedStepRow(c, item, w-20, th)
						}
						if rawTranscript != "" {
							renderMarkdownBlock(c, ctrl, rawTranscript, w-20, th, true)
						}
					})
			}
		}
	})
}

func isCardTraceExpanded(ctrl *Controller, scopeKey, stickyID string) bool {
	if ctrl == nil {
		return false
	}
	if ctrl.CardTraceExpanded != nil && scopeKey != "" && ctrl.CardTraceExpanded[scopeKey] {
		return true
	}
	if ctrl.ExpandedStepNotes != nil && stickyID != "" && ctrl.ExpandedStepNotes[stickyID] {
		return true
	}
	return false
}

func blocksContainType(blocks []runner.CardBlock, typ string) bool {
	for _, b := range blocks {
		if strings.EqualFold(strings.TrimSpace(b.Type), typ) {
			return true
		}
	}
	return false
}

// renderCardGhostIconBtn renders a V22 quiet borderless ghost 28x28 icon button (.out-ghost-btn) shared by card footers.
func renderCardGhostIconBtn(c *ui.Context, key, wonderIcon, aria string, th ThemeTokens, onClick func()) {
	c.Key(key)
	btn := ui.Box(c).
		Size(28, 28).
		Radius(8).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(aria).
		Tooltip(aria)
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		icoCol := ui.Hex("#9a9da9")
		if btn.Hovered() {
			p.Fill(r, ui.RGBA(255, 255, 255, 0.08), 8)
			icoCol = th.TextPrimary
		}
		paintWonderIcon(p, wonderIcon, ui.Rect{X: r.X + 7.5, Y: r.Y + 7.5, W: 13, H: 13}, icoCol)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}
