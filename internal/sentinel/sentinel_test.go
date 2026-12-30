package sentinel

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"onedrop/internal/drop"
)

func TestTwoStageSentinelSuppressesUnchangedAndWakesOnChangeOrAlert(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.txt")
	if err := os.WriteFile(stateFile, []byte("ok-v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	scriptsDir := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	probeScript := filepath.Join(scriptsDir, "probe.sh")
	body := "#!/bin/sh\ncat \"" + stateFile + "\"\n"
	if err := os.WriteFile(probeScript, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	d, err := drop.ParseBytes("ci-watch", dir, filepath.Join(dir, "DROP.md"), []byte(`---
name: ci-watch
title: CI 守望
watch:
  every: 2m
  probe_script: ./scripts/probe.sh
  notify_on: change
---
## Process
汇报 CI 变化
`))
	if err != nil {
		t.Fatal(err)
	}

	var fires atomic.Int32
	mgr := NewManager(func(_ *drop.Drop, _ drop.DropInput) {
		fires.Add(1)
	})
	defer mgr.Stop()

	ctx := context.Background()
	// 1st healthy tick establishes baseline silently (0 alerts, 0 tokens).
	if mgr.EvalTimerTick(ctx, d) {
		t.Fatal("initial healthy baseline tick should stay silent")
	}
	// 2nd identical tick must also stay silent.
	if mgr.EvalTimerTick(ctx, d) {
		t.Fatal("unchanged tick should stay silent")
	}
	if fires.Load() != 0 {
		t.Fatalf("expected 0 fires for unchanged state, got %d", fires.Load())
	}

	// State changes -> sentinel MUST wake immediately!
	if err := os.WriteFile(stateFile, []byte("build-failed-503"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mgr.EvalTimerTick(ctx, d) || fires.Load() != 1 {
		t.Fatalf("expected wake on state change, fires=%d", fires.Load())
	}

	// Master pause suppresses ticks cleanly.
	mgr.SetPaused(true)
	if err := os.WriteFile(stateFile, []byte("recovered-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if mgr.EvalTimerTick(ctx, d) || fires.Load() != 1 {
		t.Fatalf("paused sentinel must not fire, fires=%d", fires.Load())
	}
}

func TestWallClockScheduleAndMissedRunOncePersistence(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "sentinel_state.json")
	d, err := drop.ParseBytes("daily-brief", t.TempDir(), "/tmp/DROP.md", []byte(`---
name: daily-brief
title: 每日早报
watch:
  at: "09:00"
  missed: run_once
---
## Process
整理每日早报
`))
	if err != nil {
		t.Fatal(err)
	}

	var fires atomic.Int32
	mgr := NewManager(func(_ *drop.Drop, _ drop.DropInput) {
		fires.Add(1)
	})
	mgr.SetStatePath(statePath)

	ctx := context.Background()
	// Day 1 at 08:30: establish baseline silently (does not fire immediately).
	day1Before := time.Date(2026, 12, 10, 8, 30, 0, 0, time.Local)
	if mgr.EvalScheduleTick(ctx, d, day1Before) || fires.Load() != 0 {
		t.Fatalf("baseline tick at 08:30 must not fire, fires=%d", fires.Load())
	}
	// Day 1 at 09:00: exact on-time fire!
	day1Nine := time.Date(2026, 12, 10, 9, 0, 10, 0, time.Local)
	if !mgr.EvalScheduleTick(ctx, d, day1Nine) || fires.Load() != 1 {
		t.Fatalf("expected on-time fire at 09:00, fires=%d", fires.Load())
	}
	// Repeating within same minute must not double-fire.
	if mgr.EvalScheduleTick(ctx, d, day1Nine.Add(20*time.Second)) || fires.Load() != 1 {
		t.Fatalf("must not double-fire same slot, fires=%d", fires.Load())
	}

	// Simulate app restart after laptop slept past Day 2 09:00 -> wakes at 10:15 -> missed: run_once catches up ONCE!
	mgr2 := NewManager(func(_ *drop.Drop, _ drop.DropInput) {
		fires.Add(1)
	})
	mgr2.SetStatePath(statePath)
	day2Late := time.Date(2026, 12, 11, 10, 15, 0, 0, time.Local)
	if !mgr2.EvalScheduleTick(ctx, d, day2Late) || fires.Load() != 2 {
		t.Fatalf("expected missed: run_once catch-up after restart, fires=%d", fires.Load())
	}
	// Subsequent tick at 10:16 must NOT re-fire.
	if mgr2.EvalScheduleTick(ctx, d, day2Late.Add(time.Minute)) || fires.Load() != 2 {
		t.Fatalf("must not re-fire after catch-up, fires=%d", fires.Load())
	}
}
