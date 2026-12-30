package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/egoist/mygo"

	"onedrop/internal/runner"
	onedropui "onedrop/internal/ui"
)

//go:embed resources/tray_icon.png
var trayIconPNG []byte

//go:embed skills/onedrop-workflow/SKILL.md
var companionSkillMD []byte

//go:embed skills/onedrop-learn/SKILL.md
var learnSkillMD []byte

//go:embed skills/onedrop-workflow/scripts/validate_drop.py
var companionSkillValidator []byte

//go:embed CARD_SPEC.md
var cardSpecMD []byte

func defaultPaths(home string) onedropui.Config {
	root := filepath.Join(home, ".onedrop")
	if override := strings.TrimSpace(os.Getenv("ONEDROP_HOME")); override != "" {
		root = override
	}
	return onedropui.Config{
		DropsDir:         filepath.Join(root, "drops"),
		RegistryPath:     filepath.Join(root, "registry.yaml"),
		LogsDir:          filepath.Join(root, "logs"),
		RuntimeDir:       filepath.Join(root, "runtime"),
		ConfigPath:       filepath.Join(root, "config.yaml"),
		StickiesPath:     filepath.Join(root, "stickies.json"),
		TrayIconPNG:      trayIconPNG,
		InstallSkillFunc: func() (string, error) { return installCompanionSkill(home) },
		InstallCLIFunc:   func() (string, bool, error) { return onedropui.InstallCLISymlink("") },
	}
}

// installCompanionSkill installs both authoring and learning skills and returns
// the workflow directory containing the shared validator.
func installCompanionSkill(home string) (string, error) {
	if home == "" {
		return "", fmt.Errorf("home directory is empty")
	}
	if _, err := installOneDropSkill(home, "onedrop-learn", learnSkillMD, nil); err != nil {
		return "", err
	}
	return installOneDropSkill(home, "onedrop-workflow", companionSkillMD, companionSkillValidator)
}

func installOneDropSkill(home, name string, md, validator []byte) (string, error) {
	agentsDir := filepath.Join(home, ".agents", "skills", name)
	// Preserve an existing developer symlink pointing to a live skill directory.
	isLiveSymlink := false
	if fi, err := os.Lstat(agentsDir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if _, err := os.Stat(filepath.Join(agentsDir, "SKILL.md")); err == nil {
			isLiveSymlink = true
		}
	}
	if !isLiveSymlink {
		if err := os.MkdirAll(agentsDir, 0o755); err != nil {
			return "", fmt.Errorf("create skill dir: %w", err)
		}
		if err := os.WriteFile(filepath.Join(agentsDir, "SKILL.md"), md, 0o644); err != nil {
			return "", fmt.Errorf("write SKILL.md: %w", err)
		}
		if len(validator) > 0 {
			scriptsDir := filepath.Join(agentsDir, "scripts")
			if err := os.MkdirAll(scriptsDir, 0755); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(scriptsDir, "validate_drop.py"), validator, 0o755); err != nil {
				return "", fmt.Errorf("write validate_drop.py: %w", err)
			}
		}
	}
	claudeSkillsDir := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(claudeSkillsDir, 0o755); err == nil {
		claudeLink := filepath.Join(claudeSkillsDir, name)
		if _, err := os.Lstat(claudeLink); os.IsNotExist(err) {
			_ = os.Symlink(agentsDir, claudeLink)
		}
	}
	return agentsDir, nil
}

func main() {
	if isCLIInvocation(os.Args[1:]) {
		runner.HydrateLoginPATH()
		home, _ := os.UserHomeDir()
		cfg := defaultPaths(home)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runCLI(ctx, cfg, os.Args[1:])
		stop()
		os.Exit(code)
	}

	demoMode := flag.Bool("demo", false, "open Optical Logic Board immediately on launch")
	flag.Parse()

	runner.HydrateLoginPATH()

	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatalf("resolve home dir: %v", err)
	}
	cfg := defaultPaths(home)
	cfg.DemoMode = *demoMode

	_ = os.MkdirAll(cfg.DropsDir, 0o755)
	_ = os.MkdirAll(cfg.LogsDir, 0o755)
	_ = os.MkdirAll(cfg.RuntimeDir, 0o755)

	orch := runner.NewOrchestrator(cfg.LogsDir, cfg.RuntimeDir)
	appUI := onedropui.NewApp(cfg, orch)

	mygo.App.WhenReady(func() {
		if err := appUI.Start(); err != nil {
			log.Fatalf("start OneDrop UI: %v", err)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
