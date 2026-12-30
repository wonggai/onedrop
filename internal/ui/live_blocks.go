package ui

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

// FocusScopeKey returns the stable live-overlay scope identifier for a Focus View drop.
func FocusScopeKey(dropID string) string {
	return "focus:" + strings.TrimSpace(dropID)
}

// StickyScopeKey returns the stable live-overlay scope identifier for a desktop sticky window.
func StickyScopeKey(stickyID string) string {
	return "sticky:" + strings.TrimSpace(stickyID)
}

// LiveBlockState stores the purely in-memory, zero-disk-write overlay state for one dynamic block slot.
type LiveBlockState struct {
	BlockID     string
	Blocks      []runner.CardBlock
	Headline    string
	Metric      string
	Status      string
	UpdatedAt   time.Time
	LastAttempt time.Time
	Loading     bool
	ErrorText   string
	HasData     bool
}

// LiveBlockBadge carries metadata rendered quietly above the first block of a live-managed slot.
type LiveBlockBadge struct {
	BlockID       string
	UpdatedHHMM   string
	Loading       bool
	Offline       bool
	ErrorText     string
	ManualAllowed bool
}

// SetLiveBlockLoading marks a live slot as actively fetching while preserving any prior SWR data.
func (c *Controller) SetLiveBlockLoading(scopeKey, blockID string, now time.Time) {
	if c == nil || scopeKey == "" || blockID == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.LiveOverlays == nil {
		c.LiveOverlays = make(map[string]map[string]*LiveBlockState)
	}
	byID := c.LiveOverlays[scopeKey]
	if byID == nil {
		byID = make(map[string]*LiveBlockState)
		c.LiveOverlays[scopeKey] = byID
	}
	st := byID[blockID]
	if st == nil {
		st = &LiveBlockState{BlockID: blockID}
		byID[blockID] = st
	}
	st.Loading = true
	st.LastAttempt = now
}

// ApplyLiveBlockResult merges a completed live script fetch into memory using Stale-While-Revalidate semantics.
// Never persists anything to disk and never clears previously valid blocks on error or noop.
func (c *Controller) ApplyLiveBlockResult(scopeKey, blockID string, res runner.LiveBlockResult, err error, now time.Time) bool {
	if c == nil || scopeKey == "" || blockID == "" {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	if c.LiveOverlays == nil {
		c.LiveOverlays = make(map[string]map[string]*LiveBlockState)
	}
	byID := c.LiveOverlays[scopeKey]
	if byID == nil {
		byID = make(map[string]*LiveBlockState)
		c.LiveOverlays[scopeKey] = byID
	}
	st := byID[blockID]
	if st == nil {
		st = &LiveBlockState{BlockID: blockID}
		byID[blockID] = st
	}
	wasLoading := st.Loading
	prevErr := st.ErrorText
	st.Loading = false

	if err != nil {
		st.ErrorText = compactPreview(strings.TrimSpace(err.Error()), 96)
		if st.ErrorText == "" {
			st.ErrorText = "脚本执行失败"
		}
		return true
	}
	if res.Noop {
		st.ErrorText = ""
		return wasLoading || prevErr != ""
	}
	st.Blocks = cloneCardBlocks(res.Blocks)
	st.Headline = res.Headline
	st.Metric = res.Metric
	st.Status = res.Status
	st.UpdatedAt = now
	st.HasData = true
	st.ErrorText = ""
	return true
}

// TriggerManualLiveRefresh requests an immediate zero-trace refresh for one declared live block slot.
func (c *Controller) TriggerManualLiveRefresh(scopeKey, dropID, blockID string, params map[string]string, inputText string, inputFiles []string) {
	if c == nil || c.Callbacks.OnRefreshLiveBlock == nil || scopeKey == "" || dropID == "" || blockID == "" {
		return
	}
	c.Callbacks.OnRefreshLiveBlock(scopeKey, dropID, blockID, "manual", cloneVarsMap(params), inputText, append([]string(nil), inputFiles...))
}

// FocusLiveContext returns the active parameter and input context for a Focus View drop.
func (c *Controller) FocusLiveContext(d *drop.Drop) (params map[string]string, inputText string, inputFiles []string) {
	if c == nil || d == nil {
		return nil, "", nil
	}
	params = c.ResolvedParamsForDrop(d)
	if c.StagedInput != nil {
		inputText = c.StagedInput.Text
		if len(c.StagedInput.Files) > 0 {
			inputFiles = append([]string(nil), c.StagedInput.Files...)
		}
		return params, inputText, inputFiles
	}
	if snap := c.LastRunSnapshot(d.ID); snap != nil {
		inputText = snap.InputText
		if len(snap.InputFiles) > 0 {
			inputFiles = append([]string(nil), snap.InputFiles...)
		}
	}
	return params, inputText, inputFiles
}

// seedLiveResultForPin builds a DropResult from active Focus live overlays when a live node is pinned before any normal run.
func (c *Controller) seedLiveResultForPin(d *drop.Drop, now time.Time) *runner.DropResult {
	if c == nil || d == nil || !d.HasLiveBlocks() {
		return nil
	}
	byID := c.LiveOverlays[FocusScopeKey(d.ID)]
	if len(byID) == 0 {
		return nil
	}
	var blocks []runner.CardBlock
	headline := ""
	metric := ""
	status := "pass"
	for _, spec := range d.LiveBlocks {
		st := byID[spec.ID]
		if st == nil || !st.HasData || len(st.Blocks) == 0 {
			continue
		}
		blocks = append(blocks, cloneCardBlocks(st.Blocks)...)
		if spec.UpdateHeader {
			if st.Headline != "" {
				headline = st.Headline
			}
			if st.Metric != "" {
				metric = st.Metric
			}
		}
		if st.Status != "" {
			status = st.Status
		}
	}
	if len(blocks) == 0 {
		return nil
	}
	if headline == "" {
		headline = d.Description
	}
	return &runner.DropResult{
		Passed:   status != "fail",
		Status:   status,
		Headline: headline,
		Metric:   metric,
		Blocks:   blocks,
	}
}

func (c *Controller) seedStickyLiveOverlays(fromScope, toScope string) {
	if c == nil || fromScope == "" || toScope == "" || c.LiveOverlays == nil {
		return
	}
	src := c.LiveOverlays[fromScope]
	if len(src) == 0 {
		return
	}
	dst := make(map[string]*LiveBlockState, len(src))
	for id, st := range src {
		if st == nil {
			continue
		}
		cp := *st
		cp.Blocks = cloneCardBlocks(st.Blocks)
		dst[id] = &cp
	}
	c.LiveOverlays[toScope] = dst
}

// ApplyLiveOverlay merges in-memory live block updates into cardData right before rendering.
// Historical snapshots (readOnly == true) are never modified.
func (c *Controller) ApplyLiveOverlay(
	d *drop.Drop,
	data *ResultCardData,
	scopeKey string,
	readOnly bool,
	params map[string]string,
	inputText string,
	inputFiles []string,
) {
	if c == nil || d == nil || data == nil || readOnly || !d.HasLiveBlocks() {
		return
	}
	data.LiveParams = cloneVarsMap(params)
	data.LiveInputText = inputText
	data.LiveInputFiles = append([]string(nil), inputFiles...)

	scopeMap := c.LiveOverlays[scopeKey]
	badgesByID := make(map[string]LiveBlockBadge, len(d.LiveBlocks))
	owners := make([]string, len(data.Blocks)) // parallel to data.Blocks: tracks owning live block ID
	var pending []LiveBlockBadge

	for _, spec := range d.LiveBlocks {
		var st *LiveBlockState
		if scopeMap != nil {
			st = scopeMap[spec.ID]
		}
		badge := LiveBlockBadge{
			BlockID:       spec.ID,
			ManualAllowed: spec.HasTrigger("manual"),
		}
		if st != nil {
			badge.Loading = st.Loading
			badge.Offline = st.ErrorText != ""
			badge.ErrorText = st.ErrorText
			if !st.UpdatedAt.IsZero() {
				badge.UpdatedHHMM = st.UpdatedAt.Format("15:04")
			}
		}
		badgesByID[spec.ID] = badge

		allowed := make(map[string]bool, len(spec.Blocks))
		for _, bt := range spec.Blocks {
			allowed[strings.ToLower(strings.TrimSpace(bt))] = true
		}

		if st != nil && st.HasData && len(st.Blocks) > 0 {
			firstIdx := -1
			kept := make([]runner.CardBlock, 0, len(data.Blocks))
			keptOwners := make([]string, 0, len(data.Blocks))
			for idx, blk := range data.Blocks {
				if allowed[strings.ToLower(strings.TrimSpace(blk.Type))] {
					if firstIdx < 0 {
						firstIdx = len(kept)
					}
					continue
				}
				kept = append(kept, blk)
				keptOwners = append(keptOwners, owners[idx])
			}
			over := cloneCardBlocks(st.Blocks)
			overOwners := make([]string, len(over))
			for i := range overOwners {
				overOwners[i] = spec.ID
			}

			var merged []runner.CardBlock
			var mergedOwners []string
			switch spec.EffectivePlace() {
			case "top":
				merged = make([]runner.CardBlock, 0, len(over)+len(kept))
				merged = append(merged, over...)
				merged = append(merged, kept...)
				mergedOwners = make([]string, 0, len(over)+len(kept))
				mergedOwners = append(mergedOwners, overOwners...)
				mergedOwners = append(mergedOwners, keptOwners...)
			case "bottom":
				merged = make([]runner.CardBlock, 0, len(kept)+len(over))
				merged = append(merged, kept...)
				merged = append(merged, over...)
				mergedOwners = make([]string, 0, len(kept)+len(over))
				mergedOwners = append(mergedOwners, keptOwners...)
				mergedOwners = append(mergedOwners, overOwners...)
			default: // replace
				if firstIdx < 0 {
					merged = append(kept, over...)
					mergedOwners = append(keptOwners, overOwners...)
				} else {
					merged = make([]runner.CardBlock, 0, len(kept)+len(over))
					merged = append(merged, kept[:firstIdx]...)
					merged = append(merged, over...)
					merged = append(merged, kept[firstIdx:]...)
					mergedOwners = make([]string, 0, len(kept)+len(over))
					mergedOwners = append(mergedOwners, keptOwners[:firstIdx]...)
					mergedOwners = append(mergedOwners, overOwners...)
					mergedOwners = append(mergedOwners, keptOwners[firstIdx:]...)
				}
			}
			data.Blocks = merged
			owners = mergedOwners

			if spec.UpdateHeader {
				if m := strings.TrimSpace(st.Metric); m != "" {
					data.Metric = m
				}
				if h := strings.TrimSpace(st.Headline); h != "" {
					data.Headline = h
				}
				if !st.UpdatedAt.IsZero() {
					data.UpdatedHHMM = st.UpdatedAt.Format("15:04")
				}
			}
		} else {
			// Tag the first existing block whose type belongs to this slot; otherwise show pending top badge.
			tagged := false
			for idx, blk := range data.Blocks {
				if owners[idx] == "" && allowed[strings.ToLower(strings.TrimSpace(blk.Type))] {
					owners[idx] = spec.ID
					tagged = true
					break
				}
			}
			if !tagged && (badge.Loading || badge.Offline || badge.ManualAllowed) {
				pending = append(pending, badge)
			}
		}
	}

	if data.LiveBadges == nil {
		data.LiveBadges = make(map[int]LiveBlockBadge)
	}
	seenSlots := make(map[string]bool, len(badgesByID))
	for idx, owner := range owners {
		if owner == "" || seenSlots[owner] {
			continue
		}
		seenSlots[owner] = true
		if b, ok := badgesByID[owner]; ok {
			data.LiveBadges[idx] = b
		}
	}
	if len(pending) > 0 {
		data.LivePendingBadges = pending
	}
}

type desiredLiveScope struct {
	ScopeKey   string
	Drop       *drop.Drop
	StickyID   string // empty when Focus View
	Params     map[string]string
	InputText  string
	InputFiles []string
	Vars       map[string]string
	CtxSig     string
}

type activeLiveScope struct {
	desired  desiredLiveScope
	ctx      context.Context
	cancel   context.CancelFunc
	inflight map[string]bool
}

// liveScheduler drives zero-trace, visibility-scoped open/interval/manual refreshes for live_blocks.
type liveScheduler struct {
	app       *App
	mu        sync.Mutex
	scopes    map[string]*activeLiveScope
	cooldowns map[string]time.Time // scopeKey\x00blockID -> last open launch
	lastSig   map[string]string    // scopeKey -> last CtxSig
	closed    bool
}

func newLiveScheduler(app *App) *liveScheduler {
	return &liveScheduler{
		app:       app,
		scopes:    make(map[string]*activeLiveScope),
		cooldowns: make(map[string]time.Time),
		lastSig:   make(map[string]string),
	}
}

func liveContextSig(d *drop.Drop, params map[string]string, inputText string, inputFiles []string) string {
	var b strings.Builder
	if d != nil {
		b.WriteString(d.ID)
		b.WriteByte(0)
		for _, spec := range d.LiveBlocks {
			b.WriteString(spec.ID)
			b.WriteByte('|')
			b.WriteString(spec.Source)
			b.WriteByte('|')
			b.WriteString(spec.Interval)
			b.WriteByte('|')
			b.WriteString(strings.Join(spec.EffectiveTriggers(), ","))
			b.WriteByte(';')
		}
	}
	b.WriteByte(0)
	if len(params) > 0 {
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(params[k])
			b.WriteByte(';')
		}
	}
	b.WriteByte(0)
	b.WriteString(inputText)
	b.WriteByte(0)
	b.WriteString(strings.Join(inputFiles, "\n"))
	return b.String()
}

// Sync reconciles active visible scopes (Focus View latest run + open Sticky windows),
// starting open/interval refreshers for newly visible contexts and immediately cancelling hidden ones.
func (s *liveScheduler) Sync() {
	if s == nil || s.app == nil || s.app.ctrl == nil {
		return
	}
	ctrl := s.app.ctrl
	varsSnap := cloneVarsMap(ctrl.Vars)
	desired := make(map[string]desiredLiveScope)

	// 1. Desktop sticky panels currently open.
	for _, note := range ctrl.Stickies {
		if note == nil || strings.TrimSpace(note.DropID) == "" {
			continue
		}
		d := ctrl.DropByID(note.DropID)
		if d == nil || !d.HasLiveBlocks() {
			continue
		}
		sk := StickyScopeKey(note.ID)
		desired[sk] = desiredLiveScope{
			ScopeKey:   sk,
			Drop:       d,
			StickyID:   note.ID,
			Params:     cloneVarsMap(note.Params),
			InputText:  note.InputText,
			InputFiles: append([]string(nil), note.InputFiles...),
			Vars:       varsSnap,
			CtxSig:     liveContextSig(d, note.Params, note.InputText, note.InputFiles),
		}
	}

	// 2. Focus View on Main Board when actively open and viewing latest (histIdx == 0, non-readonly).
	focusVisible := ctrl.BoardOpen &&
		ctrl.BoardViewMode == "focus" &&
		!ctrl.SettingsOpen &&
		!ctrl.StatsOpen &&
		!ctrl.ForgeOpen &&
		!ctrl.DecisionOpen &&
		ctrl.EditNodeID == "" &&
		strings.TrimSpace(ctrl.SelectedID) != ""
	if focusVisible {
		if d := ctrl.DropByID(ctrl.SelectedID); d != nil && d.HasLiveBlocks() {
			histIdx := 0
			if ctrl.NodeHistoryIdx != nil {
				histIdx = ctrl.NodeHistoryIdx[d.ID]
			}
			if histIdx <= 0 {
				params, inText, inFiles := ctrl.FocusLiveContext(d)
				sk := FocusScopeKey(d.ID)
				desired[sk] = desiredLiveScope{
					ScopeKey:   sk,
					Drop:       d,
					Params:     params,
					InputText:  inText,
					InputFiles: inFiles,
					Vars:       varsSnap,
					CtxSig:     liveContextSig(d, params, inText, inFiles),
				}
			}
		}
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// Cancel scopes no longer visible or whose context/live_blocks config changed.
	for sk, cur := range s.scopes {
		want, keep := desired[sk]
		if !keep || want.CtxSig != cur.desired.CtxSig {
			if cur.cancel != nil {
				cur.cancel()
			}
			delete(s.scopes, sk)
		}
	}

	now := time.Now()
	type launchJob struct {
		scope  *activeLiveScope
		spec   drop.LiveBlockSpec
		reason string
	}
	var toStartOpen []launchJob
	var toStartTicker []*activeLiveScope

	for sk, want := range desired {
		if existing, ok := s.scopes[sk]; ok {
			existing.desired.Drop = want.Drop
			existing.desired.Vars = want.Vars
			continue
		}
		ctxChanged := s.lastSig[sk] != "" && s.lastSig[sk] != want.CtxSig
		s.lastSig[sk] = want.CtxSig
		ctx, cancel := context.WithCancel(context.Background())
		as := &activeLiveScope{
			desired:  want,
			ctx:      ctx,
			cancel:   cancel,
			inflight: make(map[string]bool),
		}
		s.scopes[sk] = as
		for _, spec := range want.Drop.LiveBlocks {
			if !spec.HasTrigger("open") {
				continue
			}
			cdKey := sk + "\x00" + spec.ID
			cd := spec.ParsedCooldown()
			if !ctxChanged && cd > 0 {
				if lastAt, ok := s.cooldowns[cdKey]; ok && now.Sub(lastAt) < cd {
					continue
				}
			}
			s.cooldowns[cdKey] = now
			toStartOpen = append(toStartOpen, launchJob{scope: as, spec: spec, reason: "open"})
		}
		toStartTicker = append(toStartTicker, as)
	}
	s.mu.Unlock()

	for _, job := range toStartOpen {
		s.runOnce(job.scope, job.spec, job.reason)
	}
	for _, as := range toStartTicker {
		s.startTickers(as)
	}
}

// TriggerManual triggers an explicit user refresh on an active or visible scope.
func (s *liveScheduler) TriggerManual(scopeKey, dropID, blockID string, params map[string]string, inputText string, inputFiles []string) {
	if s == nil || s.app == nil || s.app.ctrl == nil {
		return
	}
	d := s.app.ctrl.DropByID(dropID)
	if d == nil {
		return
	}
	spec := d.LiveBlockByID(blockID)
	if spec == nil {
		return
	}
	varsSnap := cloneVarsMap(s.app.ctrl.Vars)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	as := s.scopes[scopeKey]
	if as == nil {
		ctx, cancel := context.WithCancel(context.Background())
		stickyID := ""
		if strings.HasPrefix(scopeKey, "sticky:") {
			stickyID = strings.TrimPrefix(scopeKey, "sticky:")
		}
		as = &activeLiveScope{
			desired: desiredLiveScope{
				ScopeKey:   scopeKey,
				Drop:       d,
				StickyID:   stickyID,
				Params:     cloneVarsMap(params),
				InputText:  inputText,
				InputFiles: append([]string(nil), inputFiles...),
				Vars:       varsSnap,
				CtxSig:     liveContextSig(d, params, inputText, inputFiles),
			},
			ctx:      ctx,
			cancel:   cancel,
			inflight: make(map[string]bool),
		}
		s.scopes[scopeKey] = as
	}
	s.mu.Unlock()
	s.runOnce(as, *spec, "manual")
}

func (s *liveScheduler) startTickers(as *activeLiveScope) {
	if as == nil || as.desired.Drop == nil {
		return
	}
	for _, rawSpec := range as.desired.Drop.LiveBlocks {
		spec := rawSpec
		if !spec.HasTrigger("interval") {
			continue
		}
		iv := spec.ParsedInterval()
		if iv < 5*time.Second {
			continue
		}
		go func() {
			ticker := time.NewTicker(iv)
			defer ticker.Stop()
			for {
				select {
				case <-as.ctx.Done():
					return
				case <-ticker.C:
					s.runOnce(as, spec, "interval")
				}
			}
		}()
	}
}

func (s *liveScheduler) runOnce(as *activeLiveScope, spec drop.LiveBlockSpec, reason string) {
	if s == nil || s.app == nil || as == nil || as.desired.Drop == nil {
		return
	}
	now := time.Now()
	s.mu.Lock()
	if s.closed || as.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	if as.inflight[spec.ID] {
		s.mu.Unlock()
		return
	}
	as.inflight[spec.ID] = true
	scopeKey := as.desired.ScopeKey
	stickyID := as.desired.StickyID
	d := as.desired.Drop
	params := cloneVarsMap(as.desired.Params)
	inText := as.desired.InputText
	inFiles := append([]string(nil), as.desired.InputFiles...)
	vars := cloneVarsMap(as.desired.Vars)
	scopeCtx := as.ctx
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(as.inflight, spec.ID)
			s.mu.Unlock()
		}()

		mygo.RunOnMain(func() {
			if scopeCtx.Err() != nil || s.app.ctrl == nil {
				return
			}
			s.app.ctrl.SetLiveBlockLoading(scopeKey, spec.ID, now)
			s.invalidateScopeWindow(stickyID)
		})

		res, err := runner.RunLiveBlock(scopeCtx, runner.LiveBlockRequest{
			Drop:       d,
			Spec:       spec,
			Reason:     reason,
			Params:     params,
			InputText:  inText,
			InputFiles: inFiles,
			Vars:       vars,
		})
		if scopeCtx.Err() != nil {
			return
		}
		doneAt := time.Now()
		mygo.RunOnMain(func() {
			if scopeCtx.Err() != nil || s.app.ctrl == nil {
				return
			}
			if changed := s.app.ctrl.ApplyLiveBlockResult(scopeKey, spec.ID, res, err, doneAt); changed {
				s.invalidateScopeWindow(stickyID)
			}
		})
	}()
}

func (s *liveScheduler) invalidateScopeWindow(stickyID string) {
	if s == nil || s.app == nil {
		return
	}
	if stickyID != "" {
		if win, ok := s.app.stickyWins[stickyID]; ok && win != nil {
			win.Invalidate()
		}
		return
	}
	if s.app.boardWin != nil && s.app.ctrl != nil && s.app.ctrl.BoardOpen {
		s.app.boardWin.Invalidate()
	}
}

func (s *liveScheduler) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	for k, as := range s.scopes {
		if as != nil && as.cancel != nil {
			as.cancel()
		}
		delete(s.scopes, k)
	}
	s.mu.Unlock()
}
