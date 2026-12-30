package ui

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

// ExternalTaskMeta tracks a live external CLI/CI task driving the 38px desktop running capsule.
type ExternalTaskMeta struct {
	Key       string
	Title     string
	Source    string
	Step      string
	StartedAt time.Time
}

// ExternalNotifyReq describes an external reminder, card update, or task completion payload pushed via CLI/IPC.
type ExternalNotifyReq struct {
	Key             string                  `json:"key,omitempty"`
	Title           string                  `json:"title,omitempty"`
	Headline        string                  `json:"headline,omitempty"`
	Status          string                  `json:"status,omitempty"` // pass | warn | fail
	Metric          string                  `json:"metric,omitempty"`
	CardPreset      string                  `json:"card_preset,omitempty"`
	Tier            string                  `json:"tier,omitempty"`     // peek | standard | wide
	Position        string                  `json:"position,omitempty"` // top-right | bottom-right | top-left | bottom-left | right-center
	Source          string                  `json:"source,omitempty"`   // e.g. CLI | CI | Hook
	CWD             string                  `json:"cwd,omitempty"`
	Summary         []string                `json:"summary,omitempty"`
	Content         string                  `json:"content,omitempty"`
	Checks          []runner.CheckResult    `json:"checks,omitempty"`
	Blocks          []runner.CardBlock      `json:"blocks,omitempty"`
	Links           []runner.ArtifactLink   `json:"links,omitempty"`
	Suggestions     []runner.NextSuggestion `json:"suggestions,omitempty"`
	OutputFiles     []string                `json:"output_files,omitempty"`
	LogPath         string                  `json:"log_path,omitempty"`
	InlineActions   map[string]string       `json:"inline_actions,omitempty"`
	TTLSeconds      int                     `json:"ttl_sec,omitempty"`
	OnlyFail        bool                    `json:"only_fail,omitempty"`
	Silent          bool                    `json:"silent,omitempty"`
	Wait            bool                    `json:"wait,omitempty"`
	DismissOnAction bool                    `json:"dismiss_on_action,omitempty"`
}

// StickyWaitResult is returned to `onedrop notify --wait` callers when the user clicks an action or dismisses the card.
type StickyWaitResult struct {
	StickyID  string   `json:"sticky_id,omitempty"`
	Key       string   `json:"key,omitempty"`
	Action    string   `json:"action"`
	Checked   []string `json:"checked"`
	Unchecked []string `json:"unchecked"`
	Dismissed bool     `json:"dismissed"`
	TimedOut  bool     `json:"timed_out,omitempty"`
}

// IPCRequest is a single newline-delimited JSON command sent over ~/.onedrop/runtime/onedrop.sock.
type IPCRequest struct {
	Op             string            `json:"op"` // ping | notify | task_start | task_step | task_done | dismiss | reload | open_board | trigger_node | dispatch
	Key            string            `json:"key,omitempty"`
	Title          string            `json:"title,omitempty"`
	Step           string            `json:"step,omitempty"`
	Source         string            `json:"source,omitempty"`
	All            bool              `json:"all,omitempty"`
	DropID         string            `json:"drop_id,omitempty"`
	Files          []string          `json:"files,omitempty"`
	Text           string            `json:"text,omitempty"`
	Background     bool              `json:"background,omitempty"`
	WaitTimeoutSec int               `json:"wait_timeout_sec,omitempty"`
	Notify         ExternalNotifyReq `json:"notify,omitempty"`
}

// IPCResponse is the JSON reply returned by the OneDrop Unix Domain Socket server.
type IPCResponse struct {
	OK                bool              `json:"ok"`
	Error             string            `json:"error,omitempty"`
	PID               int               `json:"pid,omitempty"`
	StickyID          string            `json:"sticky_id,omitempty"`
	Key               string            `json:"key,omitempty"`
	DismissedCount    int               `json:"dismissed_count,omitempty"`
	DropsCount        int               `json:"drops_count,omitempty"`
	RunningCount      int               `json:"running_count,omitempty"`
	StickiesCount     int               `json:"stickies_count,omitempty"`
	Suppressed        bool              `json:"suppressed,omitempty"`
	FallbackPersisted bool              `json:"fallback_persisted,omitempty"`
	WaitResult        *StickyWaitResult `json:"wait_result,omitempty"`
}

// NormalizeExternalStatus normalizes pass | warn | fail strings (default "pass").
func NormalizeExternalStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fail", "failed", "error", "err":
		return "fail"
	case "warn", "warning":
		return "warn"
	default:
		return "pass"
	}
}

// StickyByID looks up an active sticky note by ID.
func (c *Controller) StickyByID(stickyID string) *StickyNote {
	if c == nil || stickyID == "" {
		return nil
	}
	for _, n := range c.Stickies {
		if n != nil && n.ID == stickyID {
			return n
		}
	}
	return nil
}

// ExternalDropTitle returns the human-readable title for either a registered DROP.md node or an external task.
func (c *Controller) ExternalDropTitle(dropID string) string {
	if c != nil {
		if d := c.DropByID(dropID); d != nil && strings.TrimSpace(d.Title) != "" {
			return d.Title
		}
		if c.ExternalTasks != nil {
			if meta := c.ExternalTasks[dropID]; meta != nil && strings.TrimSpace(meta.Title) != "" {
				return meta.Title
			}
		}
	}
	trimmed := strings.TrimPrefix(dropID, "ext:")
	if trimmed != "" {
		return trimmed
	}
	return dropID
}

func normalizeExternalKey(raw string) string {
	k := strings.TrimSpace(raw)
	k = strings.TrimPrefix(k, "ext:")
	return k
}

func randomShortID() string {
	var idBuf [4]byte
	_, _ = rand.Read(idBuf[:])
	return hex.EncodeToString(idBuf[:])
}

// ExternalTaskStart registers or refreshes a running external task on the 38px desktop capsule.
func (c *Controller) ExternalTaskStart(key, title, step, source string, now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	normKey := normalizeExternalKey(key)
	if normKey == "" {
		normKey = randomShortID()
	}
	extID := "ext:" + normKey
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = normKey
	}
	cleanStep := strings.TrimSpace(step)
	cleanSrc := strings.TrimSpace(source)
	if cleanSrc == "" {
		cleanSrc = "CLI"
	}
	if c.ExternalTasks == nil {
		c.ExternalTasks = make(map[string]*ExternalTaskMeta)
	}
	c.ExternalTasks[extID] = &ExternalTaskMeta{
		Key:       normKey,
		Title:     cleanTitle,
		Source:    cleanSrc,
		Step:      cleanStep,
		StartedAt: now,
	}
	if c.NodeStates == nil {
		c.NodeStates = make(map[string]*NodeLiveState)
	}
	st := &NodeLiveState{
		PlanID:    "ext-plan:" + normKey,
		RunID:     "ext-run:" + normKey,
		DropID:    extID,
		Status:    runner.StatusRunning,
		StartedAt: now,
		AgentUsed: "shell",
		ModelUsed: cleanSrc,
		DockAck:   true,
	}
	if cleanStep != "" {
		st.Steps = []runner.StepEvent{{At: 0, Text: cleanStep}}
	}
	c.NodeStates[extID] = st
	c.emitChange()
	return normKey
}

// ExternalTaskStep appends a live progress step to a running external task (auto-starting if not yet registered).
func (c *Controller) ExternalTaskStep(key, title, step string, now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	normKey := normalizeExternalKey(key)
	if normKey == "" {
		normKey = "default"
	}
	extID := "ext:" + normKey
	st := c.NodeStates[extID]
	if st == nil || st.Status != runner.StatusRunning {
		return c.ExternalTaskStart(normKey, title, step, "CLI", now)
	}
	cleanStep := strings.TrimSpace(step)
	if meta := c.ExternalTasks[extID]; meta != nil {
		if strings.TrimSpace(title) != "" {
			meta.Title = strings.TrimSpace(title)
		}
		if cleanStep != "" {
			meta.Step = cleanStep
		}
	}
	if cleanStep != "" {
		var el time.Duration
		if !st.StartedAt.IsZero() && now.After(st.StartedAt) {
			el = now.Sub(st.StartedAt)
		}
		st.Steps = append(st.Steps, runner.StepEvent{At: el, Text: cleanStep})
	}
	c.emitChange()
	return normKey
}

// ExternalTaskDone completes an active external task, triggers the completion sweep when idle,
// and lands (or suppresses under --only-fail) the resulting desktop sticky card.
func (c *Controller) ExternalTaskDone(req ExternalNotifyReq, now time.Time) *StickyNote {
	if now.IsZero() {
		now = time.Now()
	}
	normKey := normalizeExternalKey(req.Key)
	req.Key = normKey
	status := NormalizeExternalStatus(req.Status)
	req.Status = status

	var steps []string
	if normKey != "" {
		extID := "ext:" + normKey
		if meta := c.ExternalTasks[extID]; meta != nil {
			if strings.TrimSpace(req.Title) == "" {
				req.Title = meta.Title
			}
			if strings.TrimSpace(req.Source) == "" {
				req.Source = meta.Source
			}
		}
		if st := c.NodeStates[extID]; st != nil {
			wasRunning := st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting
			switch status {
			case "fail":
				st.Status = runner.StatusFail
			case "warn":
				st.Status = runner.StatusWarn
			default:
				st.Status = runner.StatusPass
			}
			st.FinishedAt = now
			if !st.StartedAt.IsZero() && now.After(st.StartedAt) {
				st.Elapsed = now.Sub(st.StartedAt)
			}
			st.DockAck = true
			if req.Metric == "" && st.Elapsed >= 100*time.Millisecond {
				req.Metric = formatExternalDuration(st.Elapsed)
			}
			for _, s := range st.Steps {
				if strings.TrimSpace(s.Text) != "" {
					steps = append(steps, fmt.Sprintf("[%s] %s", formatElapsed(s.At), s.Text))
				}
			}
			st.Result = &runner.DropResult{
				Passed:   status != "fail",
				Status:   status,
				Metric:   req.Metric,
				Headline: req.Headline,
				Summary:  append([]string(nil), req.Summary...),
				Content:  req.Content,
				Blocks:   cloneCardBlocks(req.Blocks),
			}
			if wasRunning && c.RunningCount() == 0 {
				c.EdgeSweepAt = now
			}
		}
	}
	note := c.PushExternalSticky(req, now)
	if note != nil && len(steps) > 0 && len(note.Steps) == 0 {
		note.Steps = steps
		if c.Callbacks.OnStickiesChange != nil {
			c.Callbacks.OnStickiesChange(c.Stickies)
		}
	}
	c.emitChange()
	return note
}

func formatExternalDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d / time.Minute)
	s := int((d % time.Minute) / time.Second)
	return fmt.Sprintf("%dm%02ds", m, s)
}

func hasInteractiveStickyBlocks(blocks []runner.CardBlock) bool {
	for _, b := range blocks {
		if b.Type == "actions" && len(b.Actions) > 0 {
			return true
		}
		if b.Type == "checklist" && len(b.Checklist) > 0 {
			return true
		}
	}
	return false
}

// PushExternalSticky creates or updates an external desktop glass sticky card with smart anti-clutter tiering.
func (c *Controller) PushExternalSticky(req ExternalNotifyReq, now time.Time) *StickyNote {
	if now.IsZero() {
		now = time.Now()
	}
	normKey := normalizeExternalKey(req.Key)
	status := NormalizeExternalStatus(req.Status)
	passed := status != "fail"

	// Self-healing --only-fail: when a keyed task passes, clear any stale fail card for the same key and stay quiet.
	if req.OnlyFail && status == "pass" {
		if normKey != "" {
			c.DismissExternalSticky(normKey, false)
		}
		return nil
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		if normKey != "" {
			title = normKey
		} else {
			title = "OneDrop 提醒"
		}
	}
	headline := strings.TrimSpace(req.Headline)
	if headline == "" {
		if len(req.Summary) > 0 {
			headline = strings.TrimSpace(req.Summary[0])
		} else if firstLine, _, _ := strings.Cut(strings.TrimSpace(req.Content), "\n"); firstLine != "" {
			headline = compactPreview(firstLine, 56)
		} else {
			switch status {
			case "fail":
				headline = "执行失败，请检查详情"
			case "warn":
				headline = "已完成（含告警项）"
			default:
				headline = "任务已完成"
			}
		}
	}

	lines := make([]StickyLine, 0, len(req.Summary))
	for _, s := range req.Summary {
		if ts := strings.TrimSpace(s); ts != "" {
			lines = append(lines, StickyLine{Text: ts})
		}
	}

	allowedTiers := []string{TierPeek, TierStandard, TierWide}
	reqTier := strings.ToLower(strings.TrimSpace(req.Tier))
	var chosenTier string
	switch reqTier {
	case TierPeek, TierStandard, TierWide:
		chosenTier = reqTier
	default:
		if req.Wait || status == "fail" || status == "warn" || hasInteractiveStickyBlocks(req.Blocks) || len(req.Suggestions) > 0 {
			chosenTier = TierStandard
		} else {
			chosenTier = TierPeek
		}
	}
	chosenTier = clampTierToAllowed(chosenTier, allowedTiers)

	size := "compact"
	if chosenTier == TierWide || len(req.Blocks) >= 3 || len(req.Content) > 220 {
		size = "wide"
	}

	srcBadge := strings.TrimSpace(req.Source)
	if srcBadge == "" {
		srcBadge = "CLI"
	}
	engineBadge := srcBadge
	if !strings.Contains(srcBadge, "·") {
		engineBadge = "shell · " + srcBadge
	}

	var expiresAt time.Time
	if req.TTLSeconds > 0 && !req.Wait {
		expiresAt = now.Add(time.Duration(req.TTLSeconds) * time.Second)
	}

	var inlineCopy map[string]string
	if len(req.InlineActions) > 0 {
		inlineCopy = make(map[string]string, len(req.InlineActions))
		for k, v := range req.InlineActions {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				inlineCopy[strings.TrimSpace(k)] = v
			}
		}
	}

	dropID := "ext:cli"
	if normKey != "" {
		dropID = "ext:" + normKey
	}

	blocksCopy := cloneCardBlocks(req.Blocks)
	linksCopy := append([]runner.ArtifactLink(nil), req.Links...)
	sugsCopy := cloneSuggestions(req.Suggestions)
	checksCopy := append([]runner.CheckResult(nil), req.Checks...)
	filesCopy := append([]string(nil), req.OutputFiles...)

	var existing *StickyNote
	if normKey != "" {
		for _, n := range c.Stickies {
			if n != nil && (n.ExternalKey == normKey || n.DropID == dropID) {
				existing = n
				break
			}
		}
	}

	pos := strings.TrimSpace(req.Position)
	if pos == "" {
		pos = "top-right"
	}

	if existing != nil {
		// Release any superseded --wait subscriber before updating in place.
		if c.Callbacks.OnStickyInteraction != nil {
			prevChecked, prevUnchecked := ChecklistItems(existing.Blocks)
			c.Callbacks.OnStickyInteraction(existing.ID, "", prevChecked, prevUnchecked, true)
		}
		existing.DropID = dropID
		existing.ExternalKey = normKey
		existing.Title = title
		existing.Metric = strings.TrimSpace(req.Metric)
		existing.Headline = headline
		existing.Lines = lines
		existing.Content = req.Content
		existing.Transcript = strings.TrimSpace(req.Content)
		existing.OutputFiles = filesCopy
		existing.LogPath = strings.TrimSpace(req.LogPath)
		existing.EngineBadge = engineBadge
		existing.CardPreset = strings.TrimSpace(req.CardPreset)
		existing.Size = size
		existing.AllowedTiers = allowedTiers
		existing.Tier = chosenTier
		existing.Expanded = chosenTier != TierPeek
		if !existing.UserMoved && req.Position != "" {
			existing.Position = pos
		}
		existing.ActiveTab = "summary"
		existing.Passed = passed
		existing.Status = status
		existing.Checks = checksCopy
		existing.Blocks = blocksCopy
		existing.Links = linksCopy
		existing.Suggestions = sugsCopy
		existing.CWD = strings.TrimSpace(req.CWD)
		existing.InlineActions = inlineCopy
		existing.ExpiresAt = expiresAt
		existing.DismissOnAction = req.DismissOnAction || req.Wait
		existing.UpdatedAt = now
		c.ClearSuggestionFocus("sticky:" + existing.ID)
		if c.StickyActionOutputs != nil {
			delete(c.StickyActionOutputs, existing.ID)
		}
		if c.Callbacks.OnStickiesChange != nil {
			c.Callbacks.OnStickiesChange(c.Stickies)
		}
		if !req.Silent {
			c.ShowToast("已更新桌面贴板 · "+title, now)
		}
		c.emitChange()
		return existing
	}

	note := &StickyNote{
		ID:              randomShortID(),
		DropID:          dropID,
		ExternalKey:     normKey,
		Title:           title,
		Metric:          strings.TrimSpace(req.Metric),
		Headline:        headline,
		Lines:           lines,
		Content:         req.Content,
		Transcript:      strings.TrimSpace(req.Content),
		OutputFiles:     filesCopy,
		LogPath:         strings.TrimSpace(req.LogPath),
		EngineBadge:     engineBadge,
		CardPreset:      strings.TrimSpace(req.CardPreset),
		Size:            size,
		Tier:            chosenTier,
		AllowedTiers:    allowedTiers,
		Expanded:        chosenTier != TierPeek,
		Position:        pos,
		ActiveTab:       "summary",
		Passed:          passed,
		Status:          status,
		Checks:          checksCopy,
		Blocks:          blocksCopy,
		Links:           linksCopy,
		Suggestions:     sugsCopy,
		CWD:             strings.TrimSpace(req.CWD),
		InlineActions:   inlineCopy,
		ExpiresAt:       expiresAt,
		DismissOnAction: req.DismissOnAction || req.Wait,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	c.Stickies = append(c.Stickies, note)
	if c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	if !req.Silent {
		c.ShowToast("已贴到桌面 · "+title, now)
	}
	c.emitChange()
	return note
}

// DismissExternalSticky closes matching desktop sticky cards and clears any active external running task for key.
func (c *Controller) DismissExternalSticky(key string, all bool) int {
	normKey := normalizeExternalKey(key)
	extID := ""
	if normKey != "" {
		extID = "ext:" + normKey
	}
	removedCount := 0
	kept := make([]*StickyNote, 0, len(c.Stickies))
	for _, n := range c.Stickies {
		if n == nil {
			continue
		}
		match := false
		if all {
			match = true
		} else if normKey != "" {
			match = n.ExternalKey == normKey || n.ID == normKey || n.DropID == normKey || n.DropID == extID
		}
		if match {
			removedCount++
			c.AcknowledgeNode(n.DropID)
			if c.Callbacks.OnStickyInteraction != nil {
				checked, unchecked := ChecklistItems(n.Blocks)
				c.Callbacks.OnStickyInteraction(n.ID, "", checked, unchecked, true)
			}
		} else {
			kept = append(kept, n)
		}
	}
	if all {
		for id, st := range c.NodeStates {
			if strings.HasPrefix(id, "ext:") && st != nil && (st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting) {
				st.Status = runner.StatusCanceled
				st.DockAck = true
				removedCount++
			}
		}
	} else if extID != "" {
		if st := c.NodeStates[extID]; st != nil && (st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting) {
			st.Status = runner.StatusCanceled
			st.DockAck = true
			removedCount++
		}
	}
	c.Stickies = kept
	if c.Callbacks.OnStickiesChange != nil {
		c.Callbacks.OnStickiesChange(c.Stickies)
	}
	c.emitChange()
	return removedCount
}

// DismissExpiredStickies removes any sticky notes whose TTL ExpiresAt has elapsed, returning the next earliest expiry.
func (c *Controller) DismissExpiredStickies(now time.Time) (dismissed int, nextExpiry time.Time) {
	if c == nil {
		return 0, time.Time{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	kept := make([]*StickyNote, 0, len(c.Stickies))
	for _, n := range c.Stickies {
		if n == nil {
			continue
		}
		if !n.ExpiresAt.IsZero() && !now.Before(n.ExpiresAt) {
			dismissed++
			c.AcknowledgeNode(n.DropID)
			if c.Callbacks.OnStickyInteraction != nil {
				checked, unchecked := ChecklistItems(n.Blocks)
				c.Callbacks.OnStickyInteraction(n.ID, "", checked, unchecked, true)
			}
			continue
		}
		if !n.ExpiresAt.IsZero() && (nextExpiry.IsZero() || n.ExpiresAt.Before(nextExpiry)) {
			nextExpiry = n.ExpiresAt
		}
		kept = append(kept, n)
	}
	if dismissed > 0 {
		c.Stickies = kept
		if c.Callbacks.OnStickiesChange != nil {
			c.Callbacks.OnStickiesChange(c.Stickies)
		}
		c.emitChange()
	}
	return dismissed, nextExpiry
}

// SocketPath returns the Unix Domain Socket path for runtimeDir, falling back to a short deterministic
// /tmp path when runtimeDir exceeds Darwin's 104-byte sun_path limit (e.g. deep temporary test directories).
func SocketPath(runtimeDir string) string {
	cleanDir := strings.TrimSpace(runtimeDir)
	if cleanDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cleanDir = filepath.Join(home, ".onedrop", "runtime")
		} else {
			cleanDir = os.TempDir()
		}
	}
	cand := filepath.Join(cleanDir, "onedrop.sock")
	if len(cand) <= 96 {
		return cand
	}
	sum := sha256.Sum256([]byte(cleanDir))
	return filepath.Join("/tmp", "od-"+hex.EncodeToString(sum[:5])+".sock")
}

// IPCServer hosts the local 0600 Unix Domain Socket for OneDrop CLI ↔ Desktop App communication.
// It uses zero TCP/HTTP ports and consumes 0.0% CPU while idle (kernel blocks on Accept).
type IPCServer struct {
	sockPath  string
	ln        net.Listener
	ctrl      *Controller
	dispatch  func(fn func())
	onReload  func()
	onTrigger func(req IPCRequest) error
	onQuit    func()

	waitMu  sync.Mutex
	waiters map[string][]chan StickyWaitResult

	stopCh   chan struct{}
	stopOnce sync.Once
}

// NewIPCServer creates a Unix Domain Socket IPC server bound to ctrl.
// dispatch runs UI state mutations on the host's main thread (e.g. mygo.RunOnMain, or inline mutex in tests).
func NewIPCServer(
	runtimeDir string,
	ctrl *Controller,
	dispatch func(fn func()),
	onReload func(),
	onTrigger func(req IPCRequest) error,
) (*IPCServer, error) {
	if ctrl == nil {
		return nil, errors.New("controller is nil")
	}
	if dispatch == nil {
		var mu sync.Mutex
		dispatch = func(fn func()) {
			mu.Lock()
			defer mu.Unlock()
			fn()
		}
	}
	sockPath := SocketPath(runtimeDir)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		return nil, fmt.Errorf("mkdir socket dir: %w", err)
	}
	// If an active server already answers on sockPath, do not clobber its socket.
	if conn, err := net.DialTimeout("unix", sockPath, 150*time.Millisecond); err == nil {
		_ = conn.Close()
		return nil, fmt.Errorf("onedrop socket already active at %s", sockPath)
	}
	_ = os.Remove(sockPath)

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", sockPath, err)
	}
	_ = os.Chmod(sockPath, 0o600)

	srv := &IPCServer{
		sockPath:  sockPath,
		ln:        ln,
		ctrl:      ctrl,
		dispatch:  dispatch,
		onReload:  onReload,
		onTrigger: onTrigger,
		waiters:   make(map[string][]chan StickyWaitResult),
		stopCh:    make(chan struct{}),
	}
	go srv.acceptLoop()
	return srv, nil
}

// SetQuitHandler registers an optional callback invoked asynchronously when CLI requests `quit`.
func (s *IPCServer) SetQuitHandler(fn func()) {
	if s != nil {
		s.onQuit = fn
	}
}

// SocketPath returns the active Unix socket path.
func (s *IPCServer) SocketPath() string {
	if s == nil {
		return ""
	}
	return s.sockPath
}

// Stop closes the Unix socket listener and unblocks any pending --wait clients cleanly.
func (s *IPCServer) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
		if s.ln != nil {
			_ = s.ln.Close()
		}
		if s.sockPath != "" {
			_ = os.Remove(s.sockPath)
		}
		s.waitMu.Lock()
		for id, list := range s.waiters {
			for _, ch := range list {
				select {
				case ch <- StickyWaitResult{StickyID: id, Dismissed: true}:
				default:
				}
			}
			delete(s.waiters, id)
		}
		s.waitMu.Unlock()
	})
}

// ResolveStickyInteraction wakes any CLI `--wait` subscribers attached to stickyID.
func (s *IPCServer) ResolveStickyInteraction(stickyID, actionID string, checked, unchecked []string, dismissed bool) {
	if s == nil || stickyID == "" {
		return
	}
	s.waitMu.Lock()
	list := s.waiters[stickyID]
	delete(s.waiters, stickyID)
	s.waitMu.Unlock()

	if len(list) == 0 {
		return
	}
	if checked == nil {
		checked = []string{}
	}
	if unchecked == nil {
		unchecked = []string{}
	}
	res := StickyWaitResult{
		StickyID:  stickyID,
		Action:    actionID,
		Checked:   append([]string(nil), checked...),
		Unchecked: append([]string(nil), unchecked...),
		Dismissed: dismissed,
	}
	for _, ch := range list {
		select {
		case ch <- res:
		default:
		}
	}
}

func (s *IPCServer) registerWaiter(stickyID string) chan StickyWaitResult {
	ch := make(chan StickyWaitResult, 1)
	s.waitMu.Lock()
	s.waiters[stickyID] = append(s.waiters[stickyID], ch)
	s.waitMu.Unlock()
	return ch
}

func (s *IPCServer) removeWaiter(stickyID string, target chan StickyWaitResult) {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	list := s.waiters[stickyID]
	if len(list) == 0 {
		return
	}
	kept := list[:0]
	for _, ch := range list {
		if ch != target {
			kept = append(kept, ch)
		}
	}
	if len(kept) == 0 {
		delete(s.waiters, stickyID)
	} else {
		s.waiters[stickyID] = kept
	}
}

func (s *IPCServer) dispatchSync(fn func()) bool {
	done := make(chan struct{})
	s.dispatch(func() {
		defer close(done)
		fn()
	})
	select {
	case <-done:
		return true
	case <-s.stopCh:
		return false
	}
}

func (s *IPCServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.stopCh:
				return
			default:
			}
			continue
		}
		go s.handleConn(conn)
	}
}

func (s *IPCServer) handleConn(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req IPCRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = writeIPCResponse(conn, IPCResponse{OK: false, Error: "invalid IPC JSON: " + err.Error()})
		return
	}

	var resp IPCResponse
	var waitCh chan StickyWaitResult
	var waitStickyID string
	var waitKey string

	ok := s.dispatchSync(func() {
		now := time.Now()
		switch req.Op {
		case "ping":
			resp = IPCResponse{
				OK:            true,
				PID:           os.Getpid(),
				DropsCount:    len(s.ctrl.Drops),
				RunningCount:  s.ctrl.RunningCount(),
				StickiesCount: len(s.ctrl.Stickies),
			}
		case "notify":
			note := s.ctrl.PushExternalSticky(req.Notify, now)
			if note == nil {
				resp = IPCResponse{OK: true, Key: req.Notify.Key, Suppressed: true}
				return
			}
			resp = IPCResponse{OK: true, StickyID: note.ID, Key: note.ExternalKey}
			if req.Notify.Wait {
				waitStickyID = note.ID
				waitKey = note.ExternalKey
				waitCh = s.registerWaiter(note.ID)
			}
		case "task_start":
			k := s.ctrl.ExternalTaskStart(req.Key, req.Title, req.Step, req.Source, now)
			resp = IPCResponse{OK: true, Key: k, RunningCount: s.ctrl.RunningCount()}
		case "task_step":
			k := s.ctrl.ExternalTaskStep(req.Key, req.Title, req.Step, now)
			resp = IPCResponse{OK: true, Key: k, RunningCount: s.ctrl.RunningCount()}
		case "task_done":
			if req.Notify.Key == "" {
				req.Notify.Key = req.Key
			}
			if req.Notify.Title == "" {
				req.Notify.Title = req.Title
			}
			note := s.ctrl.ExternalTaskDone(req.Notify, now)
			if note == nil {
				resp = IPCResponse{OK: true, Key: req.Notify.Key, Suppressed: true}
				return
			}
			resp = IPCResponse{OK: true, StickyID: note.ID, Key: note.ExternalKey}
			if req.Notify.Wait {
				waitStickyID = note.ID
				waitKey = note.ExternalKey
				waitCh = s.registerWaiter(note.ID)
			}
		case "dismiss":
			n := s.ctrl.DismissExternalSticky(req.Key, req.All)
			resp = IPCResponse{OK: true, DismissedCount: n}
		case "reload":
			if s.onReload != nil {
				s.onReload()
			}
			resp = IPCResponse{OK: true, DropsCount: len(s.ctrl.Drops)}
		case "open_board":
			if strings.TrimSpace(req.DropID) != "" {
				s.ctrl.OpenNodeFocus(strings.TrimSpace(req.DropID))
			} else {
				s.ctrl.OpenBoard()
			}
			resp = IPCResponse{OK: true}
		case "quit":
			resp = IPCResponse{OK: true}
			if s.onQuit != nil {
				qfn := s.onQuit
				go func() {
					time.Sleep(40 * time.Millisecond)
					qfn()
				}()
			}
		case "trigger_node", "dispatch":
			if s.onTrigger != nil {
				if err := s.onTrigger(req); err != nil {
					resp = IPCResponse{OK: false, Error: err.Error()}
					return
				}
				resp = IPCResponse{OK: true, RunningCount: s.ctrl.RunningCount()}
			} else {
				resp = IPCResponse{OK: false, Error: "trigger handler unavailable"}
			}
		default:
			resp = IPCResponse{OK: false, Error: fmt.Sprintf("unknown IPC op %q", req.Op)}
		}
	})
	if !ok {
		return
	}

	if waitCh != nil {
		defer s.removeWaiter(waitStickyID, waitCh)
		var timeoutCh <-chan time.Time
		var timer *time.Timer
		if req.WaitTimeoutSec > 0 {
			timer = time.NewTimer(time.Duration(req.WaitTimeoutSec) * time.Second)
			defer timer.Stop()
			timeoutCh = timer.C
		}
		select {
		case wr := <-waitCh:
			wr.Key = waitKey
			resp.WaitResult = &wr
		case <-timeoutCh:
			var checked, unchecked []string
			s.dispatchSync(func() {
				if note := s.ctrl.StickyByID(waitStickyID); note != nil {
					checked, unchecked = ChecklistItems(note.Blocks)
				}
				s.ctrl.dismissStickyInternal(waitStickyID, false)
			})
			if checked == nil {
				checked = []string{}
			}
			if unchecked == nil {
				unchecked = []string{}
			}
			resp.WaitResult = &StickyWaitResult{
				StickyID:  waitStickyID,
				Key:       waitKey,
				Checked:   checked,
				Unchecked: unchecked,
				Dismissed: true,
				TimedOut:  true,
			}
		case <-s.stopCh:
			return
		}
	}

	_ = writeIPCResponse(conn, resp)
}

func writeIPCResponse(conn net.Conn, resp IPCResponse) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = conn.Write(data)
	return err
}

// SendIPCRequest sends a single request to the running OneDrop desktop daemon over its Unix Domain Socket.
func SendIPCRequest(ctx context.Context, runtimeDir string, req IPCRequest) (IPCResponse, error) {
	sockPath := SocketPath(runtimeDir)
	var d net.Dialer
	d.Timeout = 400 * time.Millisecond
	conn, err := d.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return IPCResponse{}, err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	doneWatch := make(chan struct{})
	defer close(doneWatch)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-doneWatch:
		}
	}()

	payload, err := json.Marshal(req)
	if err != nil {
		return IPCResponse{}, err
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		return IPCResponse{}, err
	}

	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return IPCResponse{}, err
	}
	var resp IPCResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return IPCResponse{}, fmt.Errorf("decode IPC response: %w", err)
	}
	if !resp.OK && resp.Error != "" {
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

// LaunchDesktopAppBackground silently launches OneDrop.app in the background without stealing window focus.
func LaunchDesktopAppBackground() error {
	if bundle := detectCurrentAppBundle(); bundle != "" {
		if err := exec.Command("open", "-g", "-a", bundle).Run(); err == nil {
			return nil
		}
	}
	if fi, err := os.Stat("/Applications/OneDrop.app"); err == nil && fi.IsDir() {
		if err := exec.Command("open", "-g", "-a", "/Applications/OneDrop.app").Run(); err == nil {
			return nil
		}
	}
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return errors.New("cannot locate OneDrop.app or executable")
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	cmd := exec.Command(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd.Start()
}

func detectCurrentAppBundle() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	if idx := strings.Index(exe, ".app/Contents/MacOS/"); idx > 0 {
		return exe[:idx+4]
	}
	return ""
}

// EnsureDaemonAndSend sends req to the active OneDrop daemon, silently auto-launching OneDrop.app if offline
// and falling back to ~/.onedrop/stickies.json persistence when no GUI session is reachable.
func EnsureDaemonAndSend(ctx context.Context, cfg Config, req IPCRequest, autoLaunch bool) (IPCResponse, error) {
	resp, err := SendIPCRequest(ctx, cfg.RuntimeDir, req)
	if err == nil {
		return resp, nil
	}
	if autoLaunch {
		_ = LaunchDesktopAppBackground()
		deadline := time.Now().Add(3500 * time.Millisecond)
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return IPCResponse{}, ctx.Err()
			case <-time.After(80 * time.Millisecond):
			}
			if _, pingErr := SendIPCRequest(ctx, cfg.RuntimeDir, IPCRequest{Op: "ping"}); pingErr == nil {
				return SendIPCRequest(ctx, cfg.RuntimeDir, req)
			}
		}
	}

	// Headless disk fallback so notify / task_done / dismiss never drop user reminders when WindowServer is absent.
	if strings.TrimSpace(cfg.StickiesPath) != "" {
		switch req.Op {
		case "notify", "task_done":
			if req.Notify.Wait {
				return IPCResponse{}, fmt.Errorf("OneDrop 桌面进程未就绪，无法执行 --wait 交互等待: %w", err)
			}
			ctrl := NewController(Callbacks{})
			ctrl.Stickies = LoadStickies(cfg.StickiesPath)
			note := ctrl.PushExternalSticky(req.Notify, time.Now())
			if saveErr := SaveStickies(cfg.StickiesPath, ctrl.Stickies); saveErr == nil {
				if note == nil {
					return IPCResponse{OK: true, Key: req.Notify.Key, Suppressed: true, FallbackPersisted: true}, nil
				}
				return IPCResponse{OK: true, StickyID: note.ID, Key: note.ExternalKey, FallbackPersisted: true}, nil
			}
		case "dismiss":
			ctrl := NewController(Callbacks{})
			ctrl.Stickies = LoadStickies(cfg.StickiesPath)
			n := ctrl.DismissExternalSticky(req.Key, req.All)
			if saveErr := SaveStickies(cfg.StickiesPath, ctrl.Stickies); saveErr == nil {
				return IPCResponse{OK: true, DismissedCount: n, FallbackPersisted: true}, nil
			}
		}
	}
	return IPCResponse{}, err
}

// CLIInstallStatus reports whether `onedrop` is installed as a CLI symlink and reachable in PATH.
type CLIInstallStatus struct {
	Installed  bool
	LinkPath   string
	TargetPath string
	InPATH     bool
}

// ResolveCLITargetBinary locates the canonical OneDrop binary to symlink `onedrop` against.
func ResolveCLITargetBinary() (string, error) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			exe = resolved
		}
		base := filepath.Base(exe)
		if !strings.HasPrefix(base, "ui.test") && !strings.HasSuffix(base, ".test") && !strings.Contains(exe, "/go-build") {
			return exe, nil
		}
	}
	const appBin = "/Applications/OneDrop.app/Contents/MacOS/OneDrop"
	if fi, err := os.Stat(appBin); err == nil && !fi.IsDir() {
		return appBin, nil
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "", errors.New("无法定位 OneDrop 可执行文件")
	}
	return exe, nil
}

func candidateCLILinkDirs(home string) []string {
	var dirs []string
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	return dirs
}

func isDirInPATH(dir string) bool {
	clean := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(entry) == clean {
			return true
		}
	}
	return false
}

func isDirWritable(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	probe := filepath.Join(dir, fmt.Sprintf(".onedrop-probe-%d", os.Getpid()))
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	_ = f.Close()
	_ = os.Remove(probe)
	return true
}

// DetectCLIInstallStatus checks whether `onedrop` is installed in PATH or standard user bin folders.
func DetectCLIInstallStatus() CLIInstallStatus {
	home, _ := os.UserHomeDir()
	if found, err := exec.LookPath("onedrop"); err == nil && found != "" {
		target, _ := filepath.EvalSymlinks(found)
		return CLIInstallStatus{
			Installed:  true,
			LinkPath:   found,
			TargetPath: target,
			InPATH:     true,
		}
	}
	for _, dir := range candidateCLILinkDirs(home) {
		p := filepath.Join(dir, "onedrop")
		if fi, err := os.Lstat(p); err == nil && !fi.IsDir() {
			if _, statErr := os.Stat(p); statErr == nil {
				target, _ := filepath.EvalSymlinks(p)
				return CLIInstallStatus{
					Installed:  true,
					LinkPath:   p,
					TargetPath: target,
					InPATH:     isDirInPATH(dir),
				}
			}
		}
	}
	return CLIInstallStatus{}
}

// InstallCLISymlink creates or refreshes the `onedrop` CLI symlink in a writable PATH directory
// (preferring writable /usr/local/bin or /opt/homebrew/bin when already in PATH, otherwise ~/.local/bin/onedrop).
func InstallCLISymlink(explicitTarget string) (linkPath string, inPATH bool, err error) {
	target := strings.TrimSpace(explicitTarget)
	if target == "" {
		target, err = ResolveCLITargetBinary()
		if err != nil {
			return "", false, err
		}
	}
	home, _ := os.UserHomeDir()

	// Prefer a system/user bin directory that is ALREADY in PATH and writable without sudo.
	var chosenDir string
	for _, sysDir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		if isDirInPATH(sysDir) && isDirWritable(sysDir) {
			chosenDir = sysDir
			break
		}
	}
	if chosenDir == "" && home != "" {
		localBin := filepath.Join(home, ".local", "bin")
		if mkErr := os.MkdirAll(localBin, 0o755); mkErr == nil && isDirWritable(localBin) {
			chosenDir = localBin
		}
	}
	if chosenDir == "" {
		for _, sysDir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
			if isDirWritable(sysDir) {
				chosenDir = sysDir
				break
			}
		}
	}
	if chosenDir == "" {
		return "", false, errors.New("未找到可写的 bin 目录（~/.local/bin、/opt/homebrew/bin 或 /usr/local/bin）")
	}

	linkPath = filepath.Join(chosenDir, "onedrop")
	_ = os.Remove(linkPath)
	if err := os.Symlink(target, linkPath); err != nil {
		return "", false, fmt.Errorf("创建软链 %s -> %s 失败: %w", linkPath, target, err)
	}
	return linkPath, isDirInPATH(chosenDir), nil
}

// BestEffortAutoLinkLocalBin silently ensures ~/.local/bin/onedrop points to the running .app bundle
// when running from a bundled OneDrop.app and no valid `onedrop` symlink exists yet.
func BestEffortAutoLinkLocalBin() {
	if detectCurrentAppBundle() == "" {
		return
	}
	st := DetectCLIInstallStatus()
	if st.Installed && st.TargetPath != "" {
		if _, err := os.Stat(st.TargetPath); err == nil {
			return
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		return
	}
	target, err := ResolveCLITargetBinary()
	if err != nil || target == "" {
		return
	}
	linkPath := filepath.Join(localBin, "onedrop")
	_ = os.Remove(linkPath)
	_ = os.Symlink(target, linkPath)
}

// triggerIPCNodeOnController executes an IPC trigger_node or dispatch request on a live App.
func (a *App) triggerIPCRequest(req IPCRequest) error {
	now := time.Now()
	switch req.Op {
	case "trigger_node":
		dropID := strings.TrimSpace(req.DropID)
		if dropID == "" {
			return errors.New("drop_id is required")
		}
		if a.ctrl.DropByID(dropID) == nil {
			return fmt.Errorf("未找到节点 %q", dropID)
		}
		a.ctrl.HandleBackgroundTrigger(dropID, req.Files, req.Text, "cli", now)
		if !req.Background {
			a.ctrl.AcknowledgeNode(dropID)
		}
		return nil
	case "dispatch":
		a.reloadDispatchSpec()
		if len(req.Files) == 0 && strings.TrimSpace(req.Text) == "" {
			files, text := a.refreshClipboard()
			req.Files, req.Text = files, text
		}
		if req.Background {
			a.ctrl.HandleCollapsedInput(req.Files, req.Text, "cli", now)
		} else {
			a.ctrl.HandleDropOnBlackhole(req.Files, req.Text, "cli", now)
		}
		return nil
	default:
		return fmt.Errorf("unsupported trigger op %q", req.Op)
	}
}

var _ = drop.DropInput{}
