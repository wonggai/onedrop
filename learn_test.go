package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLearnReviewApplyAndConflict(t *testing.T) {
	cfg, ctrl, mu, stop := newTestCLIConfig(t)
	defer stop()
	run := func(ok bool, input string, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		code := runCLIWithIO(context.Background(), cfg, append([]string{"learn"}, args...), strings.NewReader(input), input != "", &out, &stderr)
		if (code == 0) != ok {
			t.Fatalf("learn %v: %d, out=%s err=%s", args, code, &out, &stderr)
		}
		return out.String()
	}
	token := func(out string) string {
		t.Helper()
		_, id, ok := strings.Cut(out, "onedrop learn --apply ")
		if !ok {
			t.Fatalf("missing preview ID: %s", out)
		}
		return strings.TrimSpace(id)
	}
	if !strings.Contains(run(true, ""), "onedrop-learn") {
		t.Fatal("bare learn should explain capture")
	}
	run(false, "", "--apply", "../test")
	run(false, "", "--drop", "not-found", "--draft")
	run(false, "not a node", "--draft")
	md := "---\nname: audit-log # 节点标识\ntitle: 日志排查 # 名称\ndescription: 提取异常原因 # 用途\n---\n\n## Process\n核对时间。\n"
	for _, bad := range []string{"permission: full", "watch: {every: 5m}", "after: [first]", "actions: {}"} {
		run(false, strings.Replace(md, "name:", bad+"\nname:", 1), "--draft")
	}
	result := run(true, md, "--draft")
	id := token(result)
	path := filepath.Join(cfg.DropsDir, "audit-log", "DROP.md")
	root := filepath.Join(filepath.Dir(cfg.DropsDir), "learn")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("preview published a node")
	}
	if _, err := os.Stat(cfg.RegistryPath); !os.IsNotExist(err) {
		t.Fatal("preview wrote registry")
	}
	if !strings.Contains(result, "permission: readonly") {
		t.Fatal("missing explicit read-only default")
	}
	run(true, "", "--apply", id)
	run(false, "", "--apply", id)
	mu.Lock()
	n := len(ctrl.Drops)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("daemon reloaded %d nodes", n)
	}
	read := func(file string) string {
		t.Helper()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	old := read(path)
	if !strings.Contains(result, old) || !strings.Contains(read(cfg.RegistryPath), "audit-log") {
		t.Fatal("applied document differs from preview or registry missing")
	}
	run(false, md, "--draft")
	run(false, strings.Replace(md, "audit-log", "other-log", 1), "--draft")
	run(false, strings.Replace(old, "readonly", "full", 1), "--draft", "--drop", "audit-log")
	run(false, strings.Replace(old, "audit-log", "other-log", 1), "--draft", "--drop", "audit-log")
	next := old + "列出依据。\n"
	diff := run(true, next, "--draft", "--drop", "audit-log")
	if !strings.Contains(diff, "+列出依据。") || read(path) != old {
		t.Fatalf("unexpected preview %s", diff)
	}
	updateID := token(diff)
	if err := os.WriteFile(path, []byte(old+"并发修改\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run(false, "", "--apply", updateID)
	if !strings.Contains(read(path), "并发修改") {
		t.Fatal("overwrote a newer document")
	}
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, updateID+".md"), []byte(next+"未批准\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run(false, "", "--apply", updateID)
	updateID = token(run(true, next, "--drop", "audit-log", "--draft"))
	run(true, "", "--apply", updateID)
	if read(path) != next || read(filepath.Join(root, updateID+".bak")) != old {
		t.Fatal("update/backup mismatch")
	}
	if out, err := exec.Command("python3", "skills/onedrop-workflow/scripts/validate_drop.py", filepath.Dir(path)).CombinedOutput(); err != nil {
		t.Fatalf("validator: %v %s", err, out)
	}
}
