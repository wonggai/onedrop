package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
	onedropui "onedrop/internal/ui"
)

func TestIsCLIInvocationLaunchServicesCompatibility(t *testing.T) {
	if isCLIInvocation(nil) || isCLIInvocation([]string{}) {
		t.Fatal("empty args must launch GUI mode")
	}
	if isCLIInvocation([]string{"-demo"}) || isCLIInvocation([]string{"-psn_0_49152", "-NSDocumentRevisionsDebugMode"}) {
		t.Fatal("GUI / macOS LaunchServices flags must stay in GUI mode")
	}
	for _, args := range [][]string{
		{"--help"},
		{"-v"},
		{"notify", "--title", "Build"},
		{"list"},
		{"skill"},
	} {
		if !isCLIInvocation(args) {
			t.Fatalf("expected %v to route to CLI mode", args)
		}
	}
}

func newTestCLIConfig(t *testing.T) (onedropui.Config, *onedropui.Controller, *sync.Mutex, func()) {
	t.Helper()
	root := t.TempDir()
	cfg := onedropui.Config{
		DropsDir:     filepath.Join(root, "drops"),
		RegistryPath: filepath.Join(root, "registry.yaml"),
		LogsDir:      filepath.Join(root, "logs"),
		RuntimeDir:   filepath.Join(root, "runtime"),
		ConfigPath:   filepath.Join(root, "config.yaml"),
		StickiesPath: filepath.Join(root, "stickies.json"),
	}
	var mu sync.Mutex
	var srv *onedropui.IPCServer
	ctrl := onedropui.NewController(onedropui.Callbacks{
		OnStickyInteraction: func(stickyID, actionID string, checked, unchecked []string, dismissed bool) {
			if srv != nil {
				srv.ResolveStickyInteraction(stickyID, actionID, checked, unchecked, dismissed)
			}
		},
	})
	var err error
	srv, err = onedropui.NewIPCServer(cfg.RuntimeDir, ctrl, func(fn func()) {
		mu.Lock()
		defer mu.Unlock()
		fn()
	}, func() {
		drops, _ := drop.LoadAll(cfg.DropsDir)
		ctrl.Drops = drops
	}, nil)
	if err != nil {
		t.Fatalf("start test IPC server: %v", err)
	}
	return cfg, ctrl, &mu, func() { srv.Stop() }
}

func TestCLINodeAuthoringValidationAndHeadlessRun(t *testing.T) {
	cfg, ctrl, mu, cleanup := newTestCLIConfig(t)
	defer cleanup()
	ctx := context.Background()

	run := func(stdinStr string, isPipe bool, args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		var r *strings.Reader
		if stdinStr != "" {
			r = strings.NewReader(stdinStr)
		} else {
			r = strings.NewReader("")
		}
		code := runCLIWithIO(ctx, cfg, args, r, isPipe, &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// 1. On-demand zero-install Skill / Schema / Examples output.
	code, skillOut, _ := run("", false, "skill")
	if code != 0 || !strings.Contains(skillOut, "onedrop create") || !strings.Contains(skillOut, "onedrop notify") {
		t.Fatalf("expected embedded SKILL.md on stdout, code=%d out=%q", code, skillOut)
	}
	code, schemaOut, _ := run("", false, "schema")
	if code != 0 || !strings.Contains(schemaOut, "metrics | bars | table | kv") {
		t.Fatalf("expected 12-block schema summary, code=%d out=%q", code, schemaOut)
	}

	// 2. Native `onedrop create` (flags after positional ID!) -> auto hot-reloads daemon + passes `onedrop validate`.
	code, out, errOut := run("", false,
		"create", "health-probe",
		"--title", "本地探针",
		"--desc", "0 Token 本地健康检查",
		"--run-sh", `echo '{"status":"pass","metric":"1ms","headline":"本地探针正常","summary":["端口: 8080"]}'`,
	)
	if code != 0 {
		t.Fatalf("onedrop create failed (code=%d): err=%s out=%s", code, errOut, out)
	}
	mu.Lock()
	daemonDrops := len(ctrl.Drops)
	mu.Unlock()
	if daemonDrops != 1 {
		t.Fatalf("expected running daemon to auto-reload newly created drop, got %d", daemonDrops)
	}

	code, valOut, valErr := run("", false, "validate", "health-probe")
	if code != 0 || !strings.Contains(valOut, "PASS:") {
		t.Fatalf("onedrop validate failed: code=%d out=%q err=%q", code, valOut, valErr)
	}

	// 3. `onedrop edit` updates output & default sticky tier cleanly.
	code, _, editErr := run("", false, "edit", "health-probe", "--output", "sticky", "--tier", "standard")
	if code != 0 {
		t.Fatalf("onedrop edit failed: %s", editErr)
	}

	// 4. `onedrop list --json` outputs valid JSON catalog.
	code, listJSON, _ := run("", false, "list", "--json")
	if code != 0 {
		t.Fatalf("onedrop list --json failed")
	}
	var listed []nodeListJSONItem
	if err := json.Unmarshal([]byte(listJSON), &listed); err != nil || len(listed) != 1 || listed[0].Output != "sticky" {
		t.Fatalf("unexpected list --json payload: err=%v items=%+v", err, listed)
	}

	// 5. `onedrop run --headless --pin --json` executes 0-Token shell node and pins result to desktop daemon!
	code, runOut, runErr := run("", false, "run", "health-probe", "--headless", "--pin", "--json")
	if code != 0 {
		t.Fatalf("onedrop run --headless failed (code=%d): err=%s out=%s", code, runErr, runOut)
	}
	if !strings.Contains(runOut, "本地探针正常") {
		t.Fatalf("expected structured JSON output from run --headless, got:\n%s", runOut)
	}
	mu.Lock()
	pinnedCount := len(ctrl.Stickies)
	mu.Unlock()
	if pinnedCount != 1 {
		t.Fatalf("expected --pin to push result sticky to daemon, got %d", pinnedCount)
	}

	// 6. `onedrop rm` removes the node cleanly.
	code, _, rmErr := run("", false, "rm", "health-probe")
	if code != 0 {
		t.Fatalf("onedrop rm failed: %s", rmErr)
	}
}

func TestCLINotifyWrapAndWaitExitCodes(t *testing.T) {
	cfg, ctrl, mu, cleanup := newTestCLIConfig(t)
	defer cleanup()
	ctx := context.Background()

	run := func(stdinStr string, isPipe bool, args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		code := runCLIWithIO(ctx, cfg, args, strings.NewReader(stdinStr), isPipe, &outBuf, &errBuf)
		return code, outBuf.String(), errBuf.String()
	}

	// 1. Piped 12-block JSON via stdin.
	piped := `{"key":"hook-1","title":"Claude Stop","status":"pass","headline":"代码修改完毕","blocks":[{"type":"kv","items":[{"key":"文件","value":"3 处"}]}]}`
	code, _, errOut := run(piped, true, "notify")
	if code != 0 {
		t.Fatalf("piped JSON notify failed: %s", errOut)
	}
	mu.Lock()
	if len(ctrl.Stickies) != 1 || ctrl.Stickies[0].Title != "Claude Stop" {
		mu.Unlock()
		t.Fatalf("expected piped JSON sticky, got %+v", ctrl.Stickies)
	}
	mu.Unlock()

	// 2. `onedrop wrap --only-fail`: exit 0 stays quiet; exit 7 preserves exit code 7 and pops fail card with snippet!
	code, _, _ = run("", false, "wrap", "--key", "build-job", "--only-fail", "--", "/bin/sh", "-c", "exit 0")
	if code != 0 {
		t.Fatalf("expected wrap exit 0, got %d", code)
	}
	mu.Lock()
	for _, n := range ctrl.Stickies {
		if n.ExternalKey == "build-job" {
			mu.Unlock()
			t.Fatal("expected --only-fail passing command not to pop a sticky card")
		}
	}
	mu.Unlock()

	code, _, _ = run("", false, "wrap", "--key", "build-job", "--only-fail", "--", "/bin/sh", "-c", "echo 'compile failed: undefined foo' >&2; exit 7")
	if code != 7 {
		t.Fatalf("expected wrap to preserve child exit code 7, got %d", code)
	}
	mu.Lock()
	var failSticky *onedropui.StickyNote
	for _, n := range ctrl.Stickies {
		if n.ExternalKey == "build-job" {
			failSticky = n
		}
	}
	mu.Unlock()
	if failSticky == nil || failSticky.EffectiveStatus() != "fail" || !strings.Contains(failSticky.Content, "undefined foo") {
		t.Fatalf("expected fail sticky with captured stderr tail, got %+v", failSticky)
	}

	// 3. `onedrop notify --wait`: dismiss (`×`) returns exit code 130 with `"dismissed":true`.
	doneCh := make(chan struct {
		code int
		out  string
	}, 1)
	go func() {
		c, o, _ := run("", false, "notify", "--wait", "--key", "gate-dismiss", "--title", "审批", "--action", "ok!:同意")
		doneCh <- struct {
			code int
			out  string
		}{code: c, out: o}
	}()

	var waitNoteID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, n := range ctrl.Stickies {
			if n.ExternalKey == "gate-dismiss" {
				waitNoteID = n.ID
			}
		}
		mu.Unlock()
		if waitNoteID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if waitNoteID == "" {
		t.Fatal("timed out waiting for gate-dismiss sticky")
	}
	mu.Lock()
	ctrl.DismissSticky(waitNoteID)
	mu.Unlock()

	res := <-doneCh
	if res.code != 130 || !strings.Contains(res.out, `"dismissed":true`) {
		t.Fatalf("expected exit 130 and dismissed:true JSON on sticky dismiss, got code=%d out=%q", res.code, res.out)
	}
}

func TestCLILiveBlockZeroTraceAndFlags(t *testing.T) {
	tmp := t.TempDir()
	dropsDir := filepath.Join(tmp, "drops")
	logsDir := filepath.Join(tmp, "logs")
	dropDir := filepath.Join(dropsDir, "demo-live")
	scriptsDir := filepath.Join(dropDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(scriptsDir, "live.sh")
	scriptBody := `#!/bin/bash
if [ "$ONEDROP_LIVE_REASON" = "interval" ]; then
  echo '{"noop": true}'
  exit 0
fi
printf '{"status":"pass","metric":"%s","headline":"param=%s text=%s","blocks":[{"type":"kv","items":[{"key":"k","value":"%s"}]}]}\n' \
  "$ONEDROP_PARAM_SYM" "$ONEDROP_PARAM_SYM" "$ONEDROP_INPUT_TEXT" "$ONEDROP_PARAM_SYM"
`
	if err := os.WriteFile(scriptPath, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	dropMD := `---
name: demo-live
title: 动态演示
description: 测试 CLI live 命令
params:
  - key: sym
    label: 代码
    default: AAPL
live_blocks:
  - id: ticker
    blocks: [kv]
    source: ./scripts/live.sh
    trigger: [open, interval, manual]
    interval: 10s
    update_header: true
---
## Process
展示实时指标。
`
	if err := os.WriteFile(filepath.Join(dropDir, "DROP.md"), []byte(dropMD), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := onedropui.Config{
		DropsDir:     dropsDir,
		LogsDir:      logsDir,
		RegistryPath: filepath.Join(tmp, "registry.yaml"),
		ConfigPath:   filepath.Join(tmp, "config.yaml"),
	}
	run := func(args ...string) (int, string, string) {
		var outBuf, errBuf bytes.Buffer
		c := runCLIWithIO(context.Background(), cfg, args, strings.NewReader(""), false, &outBuf, &errBuf)
		return c, outBuf.String(), errBuf.String()
	}

	// 1. --reason open + --param + --text + --json
	code, out, errOut := run("live", "demo-live", "--reason", "open", "--param", "sym=MSFT", "--text", "hello", "--json")
	if code != 0 {
		t.Fatalf("expected exit 0 from live --json, got %d stderr=%q out=%q", code, errOut, out)
	}
	if !strings.Contains(out, `"block_id": "ticker"`) || !strings.Contains(out, `"metric": "MSFT"`) || !strings.Contains(out, `text=hello`) {
		t.Fatalf("unexpected live JSON output: %s", out)
	}

	// 2. --reason interval -> noop
	code, out, errOut = run("live", "demo-live", "--reason", "interval")
	if code != 0 || !strings.Contains(out, "NOOP [demo-live.ticker]") {
		t.Fatalf("expected NOOP output on interval, code=%d out=%q err=%q", code, out, errOut)
	}

	// 3. Zero trace check: logsDir must remain completely empty!
	entries, _ := os.ReadDir(logsDir)
	if len(entries) != 0 {
		t.Fatalf("expected 0 log files written during onedrop live, found %d", len(entries))
	}

	// 4. Unknown --block returns non-zero cleanly.
	if code, _, _ := run("live", "demo-live", "--block", "missing"); code == 0 {
		t.Fatal("expected non-zero exit for unknown --block")
	}

	// 5. Inspect --json includes live_blocks metadata.
	code, inspOut, _ := run("inspect", "demo-live", "--json")
	if code != 0 || !strings.Contains(inspOut, `"live_blocks"`) {
		t.Fatalf("expected inspect --json to expose live_blocks, code=%d out=%q", code, inspOut)
	}
}

func TestCLIDoctorTextJSONPrompt(t *testing.T) {
	tmp := t.TempDir()
	dropsDir := filepath.Join(tmp, "drops")
	logsDir := filepath.Join(tmp, "logs")
	runtimeDir := filepath.Join(tmp, "runtime")
	_ = os.MkdirAll(filepath.Join(dropsDir, "ok-node"), 0o755)
	_ = os.MkdirAll(filepath.Join(dropsDir, "bad-node"), 0o755)
	_ = os.MkdirAll(logsDir, 0o755)
	_ = os.MkdirAll(runtimeDir, 0o755)

	_ = os.WriteFile(filepath.Join(dropsDir, "ok-node", "DROP.md"), []byte("---\nname: ok-node\ntitle: 正常\ndescription: ok\n---\n## Process\nok\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dropsDir, "bad-node", "DROP.md"), []byte("---\nname: bad-node\ntitle: 坏掉\nengine: nope\n---\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "config.yaml"), []byte("decision_agent: claude\ndefault_agent: grok\n"), 0o644)

	logPath, err := runner.WriteRunLog(logsDir, runner.RunRequest{
		PlanID: "forge",
		RunID:  "1234",
		Drop:   &drop.Drop{ID: "forge-drop", Title: "新建节点"},
	}, "claude", "", false, runner.DropResult{
		Status:        "fail",
		Headline:      "新建节点 失败",
		FailureReason: "timeout",
	}, nil, "raw-log")
	if err != nil {
		t.Fatal(err)
	}

	cfg := onedropui.Config{
		ConfigPath:   filepath.Join(tmp, "config.yaml"),
		DropsDir:     dropsDir,
		LogsDir:      logsDir,
		RuntimeDir:   runtimeDir,
		RegistryPath: filepath.Join(tmp, "registry.yaml"),
		StickiesPath: filepath.Join(runtimeDir, "stickies.json"),
	}
	run := func(args ...string) (int, string) {
		var outBuf, errBuf bytes.Buffer
		c := runCLIWithIO(context.Background(), cfg, args, strings.NewReader(""), false, &outBuf, &errBuf)
		return c, outBuf.String()
	}

	// Default text report surfaces validation error, failure log path, and troubleshooting map.
	code, txt := run("doctor")
	if code != 1 {
		t.Fatalf("expected non-zero exit when workspace has invalid node, got %d", code)
	}
	for _, want := range []string{"bad-node", logPath, "给 AI Agent 的全量排障地图"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("expected doctor output to include %q, got:\n%s", want, txt)
		}
	}

	// --json emits valid DiagnosticReport JSON.
	_, jsonOut := run("doctor", "--json")
	var parsed onedropui.DiagnosticReport
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("invalid doctor --json output: %v\n%s", err, jsonOut)
	}
	if len(parsed.Validation.Errors) == 0 || len(parsed.RecentFailures) != 1 {
		t.Fatalf("expected validation error and 1 failure in JSON report, got %+v", parsed)
	}

	// --prompt emits ready-to-paste Agent prompt.
	_, promptOut := run("doctor", "--prompt")
	if !strings.Contains(promptOut, "请帮我排查本机 OneDrop 遇到的问题") || !strings.Contains(promptOut, logPath) {
		t.Fatalf("unexpected doctor --prompt output:\n%s", promptOut)
	}
}

func TestCLIUninstallInteractiveAndFlags(t *testing.T) {
	setup := func(t *testing.T) (onedropui.Config, string, string, string, string) {
		t.Helper()
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		appDir := filepath.Join(tmp, "Applications", "OneDrop.app")
		binDir := filepath.Join(home, ".local", "bin")
		dataDir := filepath.Join(home, ".onedrop")
		dropsDir := filepath.Join(dataDir, "drops")
		logsDir := filepath.Join(dataDir, "logs")
		runtimeDir := filepath.Join(dataDir, "runtime")
		skillLink := filepath.Join(home, ".agents", "skills", "onedrop-workflow")
		devTarget := filepath.Join(tmp, "dev-skill")

		_ = os.MkdirAll(filepath.Join(appDir, "Contents", "MacOS"), 0o755)
		_ = os.WriteFile(filepath.Join(appDir, "Contents", "MacOS", "OneDrop"), []byte("bin"), 0o755)
		_ = os.MkdirAll(binDir, 0o755)
		cliLink := filepath.Join(binDir, "onedrop")
		_ = os.Symlink(filepath.Join(appDir, "Contents", "MacOS", "OneDrop"), cliLink)
		_ = os.MkdirAll(filepath.Join(dropsDir, "demo-node"), 0o755)
		_ = os.WriteFile(filepath.Join(dropsDir, "demo-node", "DROP.md"), []byte("---\nname: demo-node\ntitle: 测试\ndescription: d\n---\n## Process\nok\n"), 0o644)
		_ = os.MkdirAll(logsDir, 0o755)
		_ = os.MkdirAll(runtimeDir, 0o755)
		_ = os.MkdirAll(devTarget, 0o755)
		_ = os.WriteFile(filepath.Join(devTarget, "SKILL.md"), []byte("safe"), 0o644)
		_ = os.MkdirAll(filepath.Dir(skillLink), 0o755)
		_ = os.Symlink(devTarget, skillLink)

		cfg := onedropui.Config{
			ConfigPath:   filepath.Join(dataDir, "config.yaml"),
			DropsDir:     dropsDir,
			LogsDir:      logsDir,
			RuntimeDir:   runtimeDir,
			RegistryPath: filepath.Join(dataDir, "registry.yaml"),
			StickiesPath: filepath.Join(runtimeDir, "stickies.json"),
		}
		defaultUninstallOptsForTest = func(_ onedropui.Config) onedropui.UninstallOptions {
			return onedropui.UninstallOptions{
				AppBundlePath:   appDir,
				HomeDir:         home,
				CLICandidates:   []string{cliLink},
				SkillPaths:      []string{skillLink},
				SkipProcessStop: true,
			}
		}
		t.Cleanup(func() { defaultUninstallOptsForTest = nil })
		return cfg, appDir, cliLink, skillLink, dataDir
	}

	// 1. Choice "0" cancels cleanly without removing anything.
	cfg0, app0, cli0, skill0, data0 := setup(t)
	var out0, err0 bytes.Buffer
	code0 := runCLIWithIO(context.Background(), cfg0, []string{"uninstall"}, strings.NewReader("0\n"), true, &out0, &err0)
	if code0 != 0 || !strings.Contains(out0.String(), "已取消卸载") {
		t.Fatalf("expected cancel on option 0, code=%d out=%q err=%q", code0, out0.String(), err0.String())
	}
	if _, err := os.Stat(app0); err != nil {
		t.Fatalf("cancel must preserve app: %v", err)
	}
	_ = cli0
	_ = skill0
	_ = data0

	// 2. Choice "1" removes App + CLI while keeping ~/.onedrop/ and Skill.
	cfg1, app1, cli1, skill1, data1 := setup(t)
	var out1, err1 bytes.Buffer
	code1 := runCLIWithIO(context.Background(), cfg1, []string{"uninstall"}, strings.NewReader("1\n"), true, &out1, &err1)
	if code1 != 0 {
		t.Fatalf("choice 1 failed: code=%d out=%q err=%q", code1, out1.String(), err1.String())
	}
	if _, err := os.Lstat(app1); !os.IsNotExist(err) {
		t.Fatalf("expected app removed on choice 1")
	}
	if _, err := os.Lstat(cli1); !os.IsNotExist(err) {
		t.Fatalf("expected cli removed on choice 1")
	}
	if _, err := os.Stat(filepath.Join(data1, "drops", "demo-node", "DROP.md")); err != nil {
		t.Fatalf("expected instructions preserved on choice 1: %v", err)
	}
	if _, err := os.Lstat(skill1); err != nil {
		t.Fatalf("expected skill preserved on choice 1: %v", err)
	}

	// 3. Choice "2" removes App + CLI + Skill symlink + ~/.onedrop/.
	cfg2, app2, cli2, skill2, data2 := setup(t)
	var out2, err2 bytes.Buffer
	code2 := runCLIWithIO(context.Background(), cfg2, []string{"uninstall"}, strings.NewReader("2\n"), true, &out2, &err2)
	if code2 != 0 {
		t.Fatalf("choice 2 failed: code=%d out=%q err=%q", code2, out2.String(), err2.String())
	}
	for _, gone := range []string{app2, cli2, skill2, data2} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed on choice 2", gone)
		}
	}

	// 4. --all --yes skips interactive prompt cleanly.
	cfg3, app3, _, _, data3 := setup(t)
	var out3, err3 bytes.Buffer
	code3 := runCLIWithIO(context.Background(), cfg3, []string{"uninstall", "--all", "--yes"}, strings.NewReader(""), true, &out3, &err3)
	if code3 != 0 {
		t.Fatalf("--all --yes failed: code=%d err=%q", code3, err3.String())
	}
	if _, err := os.Lstat(app3); !os.IsNotExist(err) {
		t.Fatalf("expected app removed on --all --yes")
	}
	if _, err := os.Lstat(data3); !os.IsNotExist(err) {
		t.Fatalf("expected data removed on --all --yes")
	}
}
