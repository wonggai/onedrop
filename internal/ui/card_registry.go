package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

const (
	TierPeek     = "peek"
	TierStandard = "standard"
	TierWide     = "wide"
)

// ResultCardData is the single canonical view model shared across Board Focus Card and Desktop Sticky Notes.
type ResultCardData struct {
	ID                string
	DropID            string
	CallerDropID      string
	Title             string
	Archetype         string
	Status            string // pass | warn | fail | running
	Passed            bool
	Metric            string
	Headline          string
	Checks            []runner.CheckResult
	Blocks            []runner.CardBlock
	Summary           []string
	Links             []runner.ArtifactLink
	Suggestions       []runner.NextSuggestion
	OutputFiles       []string
	DetailMD          string
	Steps             []string
	Transcript        string
	PeekBlocks        []string
	SessionInfo       string
	LogPath           string
	UpdatedHHMM       string
	LiveBadges        map[int]LiveBlockBadge
	LivePendingBadges []LiveBlockBadge
	LiveParams        map[string]string
	LiveInputText     string
	LiveInputFiles    []string
}

// ResultCardCtx carries host, tier, theme, and capability context into registered BlockRenderers.
type ResultCardCtx struct {
	Ctrl           *Controller
	Theme          ThemeTokens
	Now            time.Time
	ScopeKey       string
	StickyID       string
	DropID         string
	CallerDropID   string
	Blocks         []runner.CardBlock
	LiveBadges     map[int]LiveBlockBadge
	LiveParams     map[string]string
	LiveInputText  string
	LiveInputFiles []string
	Tier           string
	ReadOnly       bool
	Host           string // "board" | "sticky"
}

// BlockRenderer defines one extensible block unit usable across all host cards and all 3 density tiers.
type BlockRenderer interface {
	Type() string
	PeekPriority() int
	RenderPeek(c *ui.Context, blk runner.CardBlock, width float32, ctx ResultCardCtx) bool
	RenderFull(c *ui.Context, blk runner.CardBlock, blkIdx int, width float32, ctx ResultCardCtx)
}

type funcBlockRenderer struct {
	typ      string
	priority int
	peekFn   func(c *ui.Context, blk runner.CardBlock, width float32, ctx ResultCardCtx) bool
	fullFn   func(c *ui.Context, blk runner.CardBlock, blkIdx int, width float32, ctx ResultCardCtx)
}

func (f *funcBlockRenderer) Type() string      { return f.typ }
func (f *funcBlockRenderer) PeekPriority() int { return f.priority }
func (f *funcBlockRenderer) RenderPeek(c *ui.Context, blk runner.CardBlock, width float32, ctx ResultCardCtx) bool {
	if f.peekFn == nil {
		return false
	}
	return f.peekFn(c, blk, width, ctx)
}
func (f *funcBlockRenderer) RenderFull(c *ui.Context, blk runner.CardBlock, blkIdx int, width float32, ctx ResultCardCtx) {
	if f.fullFn != nil {
		f.fullFn(c, blk, blkIdx, width, ctx)
	}
}

// CardArchetype controls structural defaults and Peek block preference for one card preset.
type CardArchetype struct {
	Name                string
	DefaultExpandedTier string
	PeekOrder           []string
}

var (
	blockRendererRegistry = map[string]BlockRenderer{}
	archetypeRegistry     = map[string]CardArchetype{
		"default": {
			Name:                "default",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"quote", "metrics", "bars", "checklist", "diff", "callout", "kv", "table", "snippet", "timeline", "links", "image", "markdown"},
		},
		"auto": {
			Name:                "auto",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"quote", "metrics", "bars", "checklist", "diff", "callout", "kv", "table", "snippet", "timeline", "links", "image", "markdown"},
		},
		"quote": {
			Name:                "quote",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"quote", "metrics", "kv", "callout"},
		},
		"dashboard": {
			Name:                "dashboard",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"metrics", "callout", "table", "kv", "checklist", "bars"},
		},
		"reply": {
			Name:                "reply",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"snippet", "kv", "callout", "links"},
		},
		"briefing": {
			Name:                "briefing",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"metrics", "checklist", "timeline", "callout"},
		},
		"diff": {
			Name:                "diff",
			DefaultExpandedTier: TierWide,
			PeekOrder:           []string{"callout", "diff", "image", "kv"},
		},
		"alert": {
			Name:                "alert",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"callout", "metrics", "kv", "timeline"},
		},
		"mini": {
			Name:                "mini",
			DefaultExpandedTier: TierStandard,
			PeekOrder:           []string{"metrics", "callout", "timeline"},
		},
	}
)

func init() {
	registerBuiltinBlockRenderers()
}

// RegisterBlockRenderer registers or overrides a CardBlock renderer by Type().
func RegisterBlockRenderer(r BlockRenderer) {
	if r == nil || strings.TrimSpace(r.Type()) == "" {
		return
	}
	blockRendererRegistry[strings.ToLower(strings.TrimSpace(r.Type()))] = r
}

// LookupBlockRenderer retrieves a registered renderer for blockType.
func LookupBlockRenderer(blockType string) BlockRenderer {
	return blockRendererRegistry[strings.ToLower(strings.TrimSpace(blockType))]
}

// RegisterCardArchetype registers or overrides a CardArchetype preset.
func RegisterCardArchetype(a CardArchetype) {
	key := strings.ToLower(strings.TrimSpace(a.Name))
	if key == "" {
		return
	}
	a.Name = key
	archetypeRegistry[key] = a
}

// LookupCardArchetype returns the named archetype or the default archetype.
func LookupCardArchetype(name string) CardArchetype {
	if a, ok := archetypeRegistry[strings.ToLower(strings.TrimSpace(name))]; ok {
		return a
	}
	return archetypeRegistry["default"]
}

// ProjectDropResultToCard projects a rule's DropResult and optional live/historical context
// into the unified ResultCardData ViewModel.
func ProjectDropResultToCard(d *drop.Drop, res *runner.DropResult, snap *NodeLiveState, logPath, hhmm string) ResultCardData {
	if res == nil {
		return ResultCardData{}
	}
	dropID, title, arch := "", "", "auto"
	var peekBlocks []string
	if d != nil {
		dropID = d.ID
		title = d.Title
		arch = d.EffectiveCard()
		peekBlocks = d.Sticky.EffectivePeekBlocks()
	}

	effStatus := strings.ToLower(strings.TrimSpace(res.Status))
	if effStatus == "" {
		if res.Passed {
			effStatus = "pass"
		} else {
			effStatus = "fail"
		}
	}

	blocks := cloneCardBlocks(res.Blocks)
	var fallbackSummary []string
	if len(blocks) == 0 && len(res.Summary) > 0 {
		if kvBlock, ok := buildAutoKVBlock(res.Summary); ok {
			blocks = []runner.CardBlock{kvBlock}
		} else {
			fallbackSummary = append([]string(nil), res.Summary...)
		}
	}

	var steps []string
	var transcript string
	var sessionInfo string
	var callerDropID string
	if snap != nil {
		callerDropID = strings.TrimSpace(snap.CallerDropID)
		steps = make([]string, 0, len(snap.Steps)+len(snap.SubAgents))
		for _, se := range snap.Steps {
			ts := ""
			if se.At > 0 {
				ts = "[" + formatElapsed(se.At) + "] "
			}
			steps = append(steps, ts+se.Text)
		}
		for _, sa := range snap.SubAgents {
			line := fmt.Sprintf("[subagent:%s] %s · %s", sa.Engine, sa.Role, sa.Status)
			if sa.Summary != "" {
				line += " — " + sa.Summary
			}
			steps = append(steps, line)
		}
		if !isRawStreamJSON(snap.RawTail) {
			transcript = strings.TrimSpace(snap.RawTail)
		}
		if transcript == "" {
			transcript = strings.TrimSpace(snap.ErrorText)
		}
		switch snap.SessionMode {
		case drop.SessionContinue:
			if snap.SessionTurn > 0 {
				sessionInfo = fmt.Sprintf("持久会话 · 第 %d 轮", snap.SessionTurn)
			} else {
				sessionInfo = "持久会话"
			}
		case drop.SessionKeep:
			sessionInfo = "持久会话"
		case drop.SessionEphemeral:
			sessionInfo = "临时会话"
		}
	}

	return ResultCardData{
		ID:           "focus:" + dropID,
		DropID:       dropID,
		CallerDropID: callerDropID,
		Title:        title,
		Archetype:    arch,
		Status:       effStatus,
		Passed:       res.Passed,
		Metric:       res.Metric,
		Headline:     res.Headline,
		Checks:       append([]runner.CheckResult(nil), res.Checks...),
		Blocks:       blocks,
		Summary:      fallbackSummary,
		Links:        append([]runner.ArtifactLink(nil), res.Links...),
		Suggestions:  cloneSuggestions(res.Suggestions),
		OutputFiles:  append([]string(nil), res.OutputFiles...),
		DetailMD:     strings.TrimSpace(res.Content),
		Steps:        steps,
		Transcript:   transcript,
		PeekBlocks:   peekBlocks,
		SessionInfo:  sessionInfo,
		LogPath:      logPath,
		UpdatedHHMM:  hhmm,
	}
}

// ProjectStickyNoteToCard projects a floating StickyNote into the same unified ResultCardData ViewModel.
func ProjectStickyNoteToCard(note *StickyNote, d *drop.Drop) ResultCardData {
	if note == nil {
		return ResultCardData{}
	}
	arch := strings.TrimSpace(note.CardPreset)
	if arch == "" && d != nil {
		arch = d.EffectiveCard()
	}
	if arch == "" {
		arch = "auto"
	}
	peekBlocks := append([]string(nil), note.PeekBlocks...)
	if len(peekBlocks) == 0 && d != nil {
		peekBlocks = d.Sticky.EffectivePeekBlocks()
	}

	blocks := cloneCardBlocks(note.Blocks)
	var fallbackSummary []string
	if len(blocks) == 0 && len(note.Lines) > 0 {
		rawLines := make([]string, 0, len(note.Lines))
		for _, ln := range note.Lines {
			if strings.TrimSpace(ln.Text) != "" {
				rawLines = append(rawLines, ln.Text)
			}
		}
		if kvBlock, ok := buildAutoKVBlock(rawLines); ok {
			blocks = []runner.CardBlock{kvBlock}
		} else {
			fallbackSummary = rawLines
		}
	}

	ts := note.UpdatedAt
	if ts.IsZero() {
		ts = note.CreatedAt
	}
	hhmm := ""
	if !ts.IsZero() {
		hhmm = ts.Format("15:04")
	}

	return ResultCardData{
		ID:           note.ID,
		DropID:       note.DropID,
		CallerDropID: strings.TrimSpace(note.CallerDropID),
		Title:        note.Title,
		Archetype:    arch,
		Status:       note.EffectiveStatus(),
		Passed:       note.Passed,
		Metric:       note.Metric,
		Headline:     note.Headline,
		Checks:       append([]runner.CheckResult(nil), note.Checks...),
		Blocks:       blocks,
		Summary:      fallbackSummary,
		Links:        append([]runner.ArtifactLink(nil), note.Links...),
		Suggestions:  cloneSuggestions(note.Suggestions),
		OutputFiles:  append([]string(nil), note.OutputFiles...),
		DetailMD:     strings.TrimSpace(note.Content),
		Steps:        append([]string(nil), note.Steps...),
		Transcript:   strings.TrimSpace(note.Transcript),
		PeekBlocks:   peekBlocks,
		SessionInfo:  stickySessionBadge(note),
		LogPath:      note.LogPath,
		UpdatedHHMM:  hhmm,
	}
}

func buildAutoKVBlock(summary []string) (runner.CardBlock, bool) {
	if len(summary) == 0 {
		return runner.CardBlock{}, false
	}
	items := make([]runner.KVItem, 0, len(summary))
	for _, raw := range summary {
		ln := strings.TrimSpace(raw)
		ln = strings.TrimSpace(strings.TrimLeft(ln, "•-·* "))
		if ln == "" {
			continue
		}
		sep := "："
		k, v, ok := strings.Cut(ln, sep)
		if !ok {
			k, v, ok = strings.Cut(ln, ":")
			if !ok {
				continue
			}
			lowK := strings.ToLower(strings.TrimSpace(k))
			if lowK == "http" || lowK == "https" {
				continue
			}
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" || len([]rune(k)) > 18 {
			continue
		}
		tone := classifyKVLineTone(k, v)
		items = append(items, runner.KVItem{Key: k, Value: v, Tone: tone})
	}
	if len(items) < 2 {
		return runner.CardBlock{}, false
	}
	return runner.CardBlock{Type: "kv", Items: items}, true
}

func classifyKVLineTone(k, v string) string {
	// Strip explicit zero-error negations before scanning for failure/alert keywords.
	clean := v
	for _, neg := range []string{
		"无 error/503", "无error/503", "无 error", "无error",
		"无 503", "无503", "无异常", "无告警", "无失败", "无超时", "无重启",
		"failed=0", "error=0", "errors=0",
	} {
		clean = strings.ReplaceAll(clean, neg, "")
		clean = strings.ReplaceAll(clean, strings.ToUpper(neg), "")
	}
	upperClean := strings.ToUpper(clean)
	switch {
	case strings.Contains(upperClean, "FAIL:") || strings.Contains(clean, "失败") || strings.Contains(clean, "严重异常") || strings.Contains(clean, "崩溃"):
		return "red"
	case strings.Contains(upperClean, "TIMEOUT") || strings.Contains(upperClean, "WARN") || strings.Contains(clean, "FAILED=1") || strings.Contains(upperClean, "FAILED=") && !strings.Contains(upperClean, "FAILED=0") || strings.Contains(clean, "告警") || strings.Contains(clean, "断开") || strings.Contains(clean, "降级"):
		return "amber"
	case strings.HasPrefix(strings.TrimSpace(v), "正常") || strings.Contains(upperClean, "PASS") || strings.Contains(upperClean, "OK"):
		return "green"
	}
	return ""
}
