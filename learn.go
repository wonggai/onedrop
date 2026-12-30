package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"onedrop/internal/drop"
	onedropui "onedrop/internal/ui"
)

func cmdLearn(ctx context.Context, cfg onedropui.Config, args []string, stdin io.Reader, piped bool, out, stderr io.Writer) int {
	fs := flag.NewFlagSet("learn", flag.ContinueOnError)
	fs.SetOutput(stderr)
	target := fs.String("drop", "", "更新指定节点的正文，保留原 YAML 头")
	fromStdin := fs.Bool("stdin", false, "从标准输入读取脱敏会话摘要，交给决策引擎提炼")
	draft := fs.Bool("draft", false, "从标准输入读取完整 DROP.md 草稿，跳过模型调用")
	apply := fs.String("apply", "", "确认并应用已预览的提案 ID，无需再次调用模型")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "用法: onedrop learn [经验] [--stdin] [--drop <id>] | --draft [--drop <id>] | --apply <提案ID>")
		fs.PrintDefaults()
	}
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"stdin": true, "draft": true, "h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	root := filepath.Join(filepath.Dir(cfg.DropsDir), "learn")
	focus := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if *apply != "" {
		if fs.NFlag() != 1 || fs.NArg() != 0 {
			fs.Usage()
			return 2
		}
		d, err := drop.ApplyLearn(root, cfg.DropsDir, *apply)
		if err != nil {
			return fail(err)
		}
		catalog, _ := drop.LoadAll(cfg.DropsDir)
		err = drop.SyncRegistry(cfg.RegistryPath, cfg.DropsDir, catalog)
		notifyDaemonReloadBestEffort(ctx, cfg)
		fmt.Fprintf(out, "✓ 已应用 [%s] %s\n", d.ID, d.FilePath)
		if err != nil {
			return fail(fmt.Errorf("节点已保存，注册表同步失败: %w", err))
		}
		return 0
	}
	if *draft && (*fromStdin || focus != "") {
		fs.Usage()
		return 2
	}
	var input []byte
	if *draft || *fromStdin || (piped && focus == "") {
		if stdin == nil || !piped {
			fmt.Fprintln(stderr, "请通过管道或重定向提供输入")
			return 2
		}
		const maxInput = 256 * 1024
		var err error
		input, err = io.ReadAll(io.LimitReader(stdin, maxInput+1))
		if err != nil {
			return fail(err)
		}
		if len(input) > maxInput {
			return fail(errors.New("输入超过 256 KiB，请先提炼并脱敏"))
		}
	}
	if len(bytes.TrimSpace(input)) == 0 && focus == "" {
		if len(args) > 0 {
			fs.Usage()
			return 2
		}
		fmt.Fprintln(out, string(learnSkillMD))
		return 0
	}
	before, err := drop.LearnBase(cfg.DropsDir, *target)
	if err != nil {
		return fail(err)
	}
	if !*draft {
		catalog, _ := drop.LoadAll(cfg.DropsDir)
		lesson, err := newConfiguredOrchestrator(cfg).Learn(ctx, catalog, string(before), string(input), focus)
		if err != nil {
			return fail(err)
		}
		switch lesson.Action {
		case "skip":
			fmt.Fprintln(out, "无需变更。", lesson.Reason)
			return 0
		case "reuse":
			fmt.Fprintf(out, "可复用 [%s]，未修改节点。%s\n", lesson.ExistingID, lesson.Reason)
			return 0
		}
		fmt.Fprintln(out, lesson.Reason)
		input = []byte(lesson.DropMD)
	}
	if bytes.Equal(bytes.TrimSpace(before), bytes.TrimSpace(input)) {
		fmt.Fprintln(out, "节点内容未变化。")
		return 0
	}
	p, err := drop.PrepareLearn(cfg.DropsDir, *target, before, input)
	if err != nil {
		return fail(err)
	}
	if *target == "" {
		fmt.Fprintf(out, "新建 [%s]（只读，尚未应用）\n%s\n", p.Node.ID, p.After)
	} else {
		diff := exec.CommandContext(ctx, "/usr/bin/diff", "-u", "-L", "原 DROP.md", "-L", "提案 DROP.md", p.Node.FilePath, "-")
		diff.Stdin = bytes.NewReader(p.After)
		patch, err := diff.Output()
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			return fail(err)
		}
		fmt.Fprintf(out, "更新 [%s]（尚未应用）\n%s\n", p.Node.ID, patch)
	}
	if err := p.Stage(root); err != nil {
		return fail(err)
	}
	fmt.Fprintf(out, "确认后执行 onedrop learn --apply %s\n", p.Token())
	return 0
}
