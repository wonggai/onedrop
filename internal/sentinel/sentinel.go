package sentinel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

// TriggerFunc is invoked when a sentinel detects a qualifying change, alert, or matching file.
type TriggerFunc func(d *drop.Drop, input drop.DropInput)

// Manager coordinates two-stage 0-token timer sentinels and directory file-watch sentinels.
type Manager struct {
	onTrigger TriggerFunc

	mu            sync.Mutex
	paused        bool
	statePath     string
	cancel        context.CancelFunc
	lastHashes    map[string]string    // dropID -> sha256(probe exit + output)
	seenFiles     map[string]time.Time // dropID|path -> last modtime
	lastWallClock map[string]time.Time // dropID -> last wall-clock trigger/baseline
}

// NewManager creates a Sentinel Manager. Call Sync whenever the drop library reloads.
func NewManager(onTrigger TriggerFunc) *Manager {
	return &Manager{
		onTrigger:     onTrigger,
		lastHashes:    make(map[string]string),
		seenFiles:     make(map[string]time.Time),
		lastWallClock: make(map[string]time.Time),
	}
}

// SetStatePath configures persistent storage for wall-clock last-run timestamps (used by missed: run_once).
func (m *Manager) SetStatePath(path string) {
	m.mu.Lock()
	m.statePath = strings.TrimSpace(path)
	m.loadStateLocked()
	m.mu.Unlock()
}

func (m *Manager) loadStateLocked() {
	if m.statePath == "" {
		return
	}
	data, err := os.ReadFile(m.statePath)
	if err != nil {
		return
	}
	var saved map[string]time.Time
	if json.Unmarshal(data, &saved) == nil {
		for k, v := range saved {
			if !v.IsZero() {
				m.lastWallClock[k] = v
			}
		}
	}
}

func (m *Manager) saveStateLocked() {
	if m.statePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.statePath), 0o755)
	data, err := json.MarshalIndent(m.lastWallClock, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(m.statePath, data, 0o644)
}

// SetPaused toggles the master sentinel pause switch without discarding watch registrations.
func (m *Manager) SetPaused(paused bool) {
	m.mu.Lock()
	m.paused = paused
	m.mu.Unlock()
}

// Paused reports whether all background sentinels are currently paused.
func (m *Manager) Paused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.paused
}

// Stop halts all active timer and directory sentinel goroutines.
func (m *Manager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Sync restarts sentinel goroutines for all currently enabled drops with watch configurations.
func (m *Manager) Sync(drops []*drop.Drop) {
	m.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.cancel = cancel
	m.mu.Unlock()

	for _, d := range drops {
		if d == nil || !d.IsEnabled() || !d.Watch.IsConfigured() {
			continue
		}
		item := d
		if iv := item.Watch.Interval(); iv > 0 {
			go m.runTimerLoop(ctx, item, iv)
		}
		if item.Watch.HasWallClock() {
			go m.runWallClockLoop(ctx, item)
		}
		if dir := expandHome(item.Watch.Dir); dir != "" {
			go m.runDirLoop(ctx, item, dir)
		}
	}
}

func (m *Manager) runTimerLoop(ctx context.Context, d *drop.Drop, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.Paused() {
				continue
			}
			m.EvalTimerTick(ctx, d)
		}
	}
}

func (m *Manager) runWallClockLoop(ctx context.Context, d *drop.Drop) {
	// Immediate check on startup/reload for missed: run_once catch-up.
	if !m.Paused() {
		m.EvalScheduleTick(ctx, d, time.Now())
	}
	for {
		now := time.Now()
		wait := 30 * time.Second
		if next, ok := d.Watch.NextSchedule(now); ok {
			if delta := time.Until(next); delta > 0 && delta < wait {
				wait = delta + 200*time.Millisecond
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			if m.Paused() {
				continue
			}
			m.EvalScheduleTick(ctx, d, time.Now())
		}
	}
}

// EvalScheduleTick evaluates one wall-clock (watch.at / watch.cron) check at `now`,
// handling exact triggers and sleep-missed `missed: run_once` catch-up without duplicates.
func (m *Manager) EvalScheduleTick(ctx context.Context, d *drop.Drop, now time.Time) bool {
	if d == nil || !d.Watch.HasWallClock() || m.Paused() {
		return false
	}
	prev, ok := d.Watch.PrevSchedule(now)
	if !ok {
		return false
	}

	m.mu.Lock()
	lastRun, hasLast := m.lastWallClock[d.ID]
	if !hasLast {
		// Brand-new schedule: fire only if we are right on its scheduled minute; otherwise baseline at now.
		if now.Sub(prev) < time.Minute {
			m.lastWallClock[d.ID] = prev
			m.saveStateLocked()
			m.mu.Unlock()
			return m.EvalTimerTick(ctx, d)
		}
		m.lastWallClock[d.ID] = now
		m.saveStateLocked()
		m.mu.Unlock()
		return false
	}
	if !prev.After(lastRun) {
		m.mu.Unlock()
		return false
	}
	// A scheduled slot occurred after lastRun.
	onTime := now.Sub(prev) < 2*time.Minute
	shouldRun := onTime || d.Watch.Missed == "run_once"
	m.lastWallClock[d.ID] = prev
	m.saveStateLocked()
	m.mu.Unlock()

	if !shouldRun {
		return false
	}
	return m.EvalTimerTick(ctx, d)
}

// EvalTimerTick runs one two-stage sentinel evaluation for d (exported for deterministic tests).
// Stage 1 runs probe_script at $0; Stage 2 only wakes onTrigger when notify_on criteria match.
func (m *Manager) EvalTimerTick(ctx context.Context, d *drop.Drop) bool {
	if d == nil || m.Paused() {
		return false
	}
	probePath := d.ResolvedProbeScript()
	if probePath == "" {
		// Pure agent timer (no probe_script): trigger directly when not paused.
		if m.onTrigger != nil {
			m.onTrigger(d, drop.DropInput{
				Kind:    drop.KindSentinel,
				Source:  "sentinel",
				Summary: "⏱ " + d.Title,
			})
		}
		return true
	}

	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	code, out, err := runner.RunVerifyScript(probeCtx, probePath, d.Dir, nil)
	if err != nil && code == -1 {
		out = strings.TrimSpace(out + "\n" + err.Error())
	}

	sig := hashProbe(code, out)
	m.mu.Lock()
	prev, hasPrev := m.lastHashes[d.ID]
	m.lastHashes[d.ID] = sig
	m.mu.Unlock()

	shouldFire := false
	switch d.Watch.NotifyOn {
	case "always":
		shouldFire = true
	case "alert":
		shouldFire = code != 0
	default: // "change"
		shouldFire = (!hasPrev && code != 0) || (hasPrev && prev != sig)
	}

	if !shouldFire {
		return false
	}
	if m.onTrigger != nil {
		summary := fmt.Sprintf("⏱ %s (状态变化)", d.Title)
		if code != 0 {
			summary = fmt.Sprintf("⏱ %s (告警 exit %d)", d.Title, code)
		}
		m.onTrigger(d, drop.DropInput{
			Kind:    drop.KindSentinel,
			Text:    out,
			Source:  "sentinel",
			Summary: summary,
		})
	}
	return true
}

func (m *Manager) runDirLoop(ctx context.Context, d *drop.Drop, dir string) {
	watcher, err := mygo.WatchFiles(ctx, dir, mygo.FileWatchOptions{
		Debounce: 400 * time.Millisecond,
	})
	if err != nil {
		return
	}
	for {
		events, err := watcher.Next(ctx)
		if err != nil {
			return
		}
		if m.Paused() {
			continue
		}
		for _, ev := range events {
			if ev.Op == mygo.FileRemove {
				continue
			}
			info, err := os.Stat(ev.Path)
			if err != nil || info.IsDir() {
				continue
			}
			dedupeKey := d.ID + "|" + ev.Path
			m.mu.Lock()
			lastMod := m.seenFiles[dedupeKey]
			if !lastMod.IsZero() && !info.ModTime().After(lastMod) {
				m.mu.Unlock()
				continue
			}
			m.seenFiles[dedupeKey] = info.ModTime()
			m.mu.Unlock()

			in := drop.ClassifyInput([]string{ev.Path}, "", "sentinel")
			if d.Match.HasRules() && len(drop.Route([]*drop.Drop{d}, in)) == 0 {
				continue
			}
			if m.onTrigger != nil {
				m.onTrigger(d, in)
			}
		}
	}
}

func hashProbe(code int, out string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", code, strings.TrimSpace(out))))
	return hex.EncodeToString(h[:8])
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return filepath.Clean(p)
}
