package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"onedrop/internal/drop"
)

func TestDefaultPaths(t *testing.T) {
	cfg := defaultPaths("/Users/tester")
	if cfg.DropsDir != filepath.Join("/Users/tester", ".onedrop", "drops") {
		t.Fatalf("unexpected DropsDir: %s", cfg.DropsDir)
	}
	if cfg.LogsDir != filepath.Join("/Users/tester", ".onedrop", "logs") {
		t.Fatalf("unexpected LogsDir: %s", cfg.LogsDir)
	}
	if cfg.StickiesPath != filepath.Join("/Users/tester", ".onedrop", "stickies.json") {
		t.Fatalf("unexpected StickiesPath: %s", cfg.StickiesPath)
	}
	if len(cfg.TrayIconPNG) == 0 {
		t.Fatal("expected embedded trayIconPNG")
	}
	if cfg.InstallSkillFunc == nil {
		t.Fatal("expected InstallSkillFunc configured")
	}
}

func TestInstallCompanionSkillAndValidateBuiltins(t *testing.T) {
	home := t.TempDir()
	installedDir, err := installCompanionSkill(home)
	if err != nil {
		t.Fatalf("installCompanionSkill failed: %v", err)
	}
	for _, base := range []string{".agents", ".claude"} {
		data, err := os.ReadFile(filepath.Join(home, base, "skills", "onedrop-learn", "SKILL.md"))
		if err != nil || !strings.Contains(string(data), "onedrop learn --draft") {
			t.Fatalf("learn skill in %s: %v", base, err)
		}
	}
	skillMD := filepath.Join(installedDir, "SKILL.md")
	if data, err := os.ReadFile(skillMD); err != nil || !strings.Contains(string(data), "name: onedrop-workflow") {
		t.Fatalf("SKILL.md missing or invalid: err=%v", err)
	}
	validator := filepath.Join(installedDir, "scripts", "validate_drop.py")
	if fi, err := os.Stat(validator); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("validate_drop.py missing or not executable: err=%v", err)
	}
	claudeLink := filepath.Join(home, ".claude", "skills", "onedrop-workflow")
	if fi, err := os.Lstat(claudeLink); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected ~/.claude/skills/onedrop-workflow symlink, err=%v", err)
	}

	// Run validate_drop.py against every seeded OneDrop builtin drop.
	dropsDir := t.TempDir()
	if _, err := drop.SeedBuiltins(dropsDir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dropsDir)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{validator}
	for _, e := range entries {
		if e.IsDir() {
			args = append(args, filepath.Join(dropsDir, e.Name()))
		}
	}
	out, err := exec.Command("python3", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("validate_drop.py rejected builtin drops: %v\n%s", err, string(out))
	}

	// Verify a commented scheduled + session: continue + sticky: wide rule passes both Go parser and validate_drop.py.
	schedDir := filepath.Join(t.TempDir(), "daily-brief")
	_ = os.MkdirAll(schedDir, 0o755)
	schedMD := `---
name: daily-brief             # 目录名
title: 每日工作早报            # 贴板标题
output: sticky                # 跑完直接贴桌面
engine: grok                  # 用 grok
model: grok-4.5               # 模型
session: continue             # 接着上次继续聊
session_reset: weekly         # 每周重开一次
watch:
  at: "weekdays 09:00"        # 工作日 9 点后台跑
  missed: run_once            # 合盖错过开盖补一次
sticky:
  size: wide                  # 桌面大贴板
  position: top-right         # 贴在右上角
  default_tab: summary        # 默认看汇总
---

## Process
整理今日重点并承接上次上下文。
`
	if err := os.WriteFile(filepath.Join(schedDir, "DROP.md"), []byte(schedMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := drop.ParseFile(filepath.Join(schedDir, "DROP.md")); err != nil {
		t.Fatalf("Go ParseFile failed on commented scheduled drop: %v", err)
	}
	if out, err := exec.Command("python3", validator, schedDir).CombinedOutput(); err != nil {
		t.Fatalf("validate_drop.py rejected valid commented scheduled drop: %v\n%s", err, string(out))
	}

	// Adversarial check: broken workflow.py without finish() must fail validation.
	badDir := filepath.Join(t.TempDir(), "broken-wf")
	_ = os.MkdirAll(filepath.Join(badDir, "scripts"), 0o755)
	_ = os.WriteFile(filepath.Join(badDir, "DROP.md"), []byte("---\nname: broken-wf\nengine: workflow\n---\n## Process\ntest\n"), 0o644)
	_ = os.WriteFile(filepath.Join(badDir, "scripts", "workflow.py"), []byte("x = await agent('hi')\n"), 0o644)
	if out, err := exec.Command("python3", validator, badDir).CombinedOutput(); err == nil {
		t.Fatalf("expected validate_drop.py to reject workflow without finish(), got OK: %s", string(out))
	}
}
