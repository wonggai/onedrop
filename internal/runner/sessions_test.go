package runner

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"onedrop/internal/drop"
)

type recordingSessionAdapter struct {
	name      string
	mu        sync.Mutex
	seenReqs  []RunRequest
	failOnce  bool
	nextExtID string
}

func (a *recordingSessionAdapter) Name() string { return a.name }

func (a *recordingSessionAdapter) Run(_ context.Context, req RunRequest, _ func(StepEvent)) ([]byte, string, error) {
	a.mu.Lock()
	a.seenReqs = append(a.seenReqs, req)
	fail := a.failOnce && req.ResumeSessionID != ""
	if fail {
		a.failOnce = false
	}
	extID := a.nextExtID
	a.mu.Unlock()

	if fail {
		return nil, "session not found", errors.New("external session expired")
	}
	if req.OnSessionID != nil {
		if req.ResumeSessionID != "" {
			req.OnSessionID(req.ResumeSessionID)
		} else if extID != "" {
			req.OnSessionID(extID)
		} else {
			req.OnSessionID(req.SessionID)
		}
	}
	return []byte(`{"headline":"ok","metric":"1","summary":["done"],"content":"ok"}`), "raw", nil
}

func TestSessionStoreResetPolicies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store := NewSessionStore(path)

	day1 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.Local)
	store.Record("brief", "grok", "sid-1", 1, day1)

	// Same day -> continues turn 2.
	sid, turn := store.Lookup("brief", "grok", "daily", day1.Add(2*time.Hour))
	if sid != "sid-1" || turn != 2 {
		t.Fatalf("expected sid-1 turn 2, got %q turn %d", sid, turn)
	}
	// Next day -> daily reset expires it.
	sid, turn = store.Lookup("brief", "grok", "daily", day1.Add(24*time.Hour))
	if sid != "" || turn != 1 {
		t.Fatalf("expected daily reset, got %q turn %d", sid, turn)
	}

	// Turn-count reset ("2"): turn 1 -> 2 allowed; after recording turn 2 -> turn 3 resets.
	store.Record("counter", "claude", "sid-c1", 1, day1)
	if sid, turn := store.Lookup("counter", "claude", "2", day1); sid != "sid-c1" || turn != 2 {
		t.Fatalf("expected turn 2 continue, got %q %d", sid, turn)
	}
	store.Record("counter", "claude", "sid-c1", 2, day1)
	if sid, turn := store.Lookup("counter", "claude", "2", day1); sid != "" || turn != 1 {
		t.Fatalf("expected reset at limit 2, got %q %d", sid, turn)
	}
}

func TestOrchestratorSessionContinueSelfHealingAndManualReset(t *testing.T) {
	logsDir := t.TempDir()
	runtimeDir := t.TempDir()
	fake := &recordingSessionAdapter{name: "grok", nextExtID: "ext-grok-001"}
	orch := NewOrchestrator(logsDir, runtimeDir, fake)

	d, err := drop.ParseBytes("daily-brief", t.TempDir(), "/tmp/DROP.md", []byte(`---
name: daily-brief
title: 每日早报
engine: grok
session: continue
session_reset: never
---
## Process
整理进展
`))
	if err != nil {
		t.Fatal(err)
	}

	runOnce := func() NodeUpdate {
		plan, err := drop.BuildPlan([]*drop.Drop{d}, []string{d.ID}, drop.DropInput{Kind: drop.KindText, Source: "sentinel"})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan NodeUpdate, 1)
		orch.RunPlan(plan, func(u NodeUpdate) {
			if u.Status == StatusPass || u.Status == StatusFail {
				done <- u
			}
		})
		return <-done
	}

	// Turn 1: fresh session, records external ID ext-grok-001.
	u1 := runOnce()
	if u1.Status != StatusPass || u1.SessionTurn != 1 || u1.SessionID != "ext-grok-001" || u1.SessionMode != drop.SessionContinue {
		t.Fatalf("unexpected turn 1 update: %+v", u1)
	}

	// Turn 2: must resume ext-grok-001.
	u2 := runOnce()
	if u2.Status != StatusPass || u2.SessionTurn != 2 || u2.SessionID != "ext-grok-001" {
		t.Fatalf("unexpected turn 2 update: %+v", u2)
	}
	if fake.seenReqs[1].ResumeSessionID != "ext-grok-001" || !fake.seenReqs[1].KeepSession {
		t.Fatalf("expected turn 2 to resume ext-grok-001, got %+v", fake.seenReqs[1])
	}

	// Turn 3: simulate externally deleted session -> self-heals to fresh session ext-grok-002 transparently!
	fake.mu.Lock()
	fake.failOnce = true
	fake.nextExtID = "ext-grok-002"
	fake.mu.Unlock()
	u3 := runOnce()
	if u3.Status != StatusPass || u3.SessionTurn != 1 || u3.SessionID != "ext-grok-002" {
		t.Fatalf("expected self-healing retry to ext-grok-002 turn 1, got %+v", u3)
	}

	// Manual ResetSession clears saved session -> next turn starts fresh at turn 1.
	orch.ResetSession(d.ID)
	fake.mu.Lock()
	fake.nextExtID = "ext-grok-003"
	fake.mu.Unlock()
	u4 := runOnce()
	if u4.Status != StatusPass || u4.SessionTurn != 1 || u4.SessionID != "ext-grok-003" {
		t.Fatalf("expected fresh session after ResetSession, got %+v", u4)
	}
}
