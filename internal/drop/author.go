package drop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	hardcodedUserPathRe     = regexp.MustCompile(`(?:^|[\s"'])(/Users/[^/\s"']+|/home/[^/\s"']+)`)
	unquotedTemplateLineRe  = regexp.MustCompile(`^[a-zA-Z0-9_-]+\s*:\s*\{\{`)
	explicitVerificationTag = regexp.MustCompile(`^\[V\d+\]`)
)

// CreateDropSpec defines options for creating a new OneDrop node via CLI (`onedrop create`).
type CreateDropSpec struct {
	ID           string
	Title        string
	Description  string
	Engine       string      // "" | claude | codex | grok | agy | shell | workflow
	Model        string      // optional model override
	CWD          string      // optional working directory or "{{vars.repo}}"
	Mode         Mode        // "" (quick) | quick | verified
	Output       OutputMode  // "" (card) | card | sticky | copy | file
	Session      SessionMode // "" (ephemeral) | ephemeral | keep | continue
	Card         string      // "" | auto | dashboard | reply | briefing | diff | alert | mini
	StickyTier   string      // "" | peek | standard | wide | silent
	MatchExts    []string    // optional file extensions e.g. [".log", ".txt"]
	MatchRegex   string      // optional text regex
	WatchAt      string      // optional wall-clock schedule e.g. "workdays 09:30"
	WatchEvery   string      // optional interval e.g. "15m"
	Process      string      // Markdown instructions under ## Process
	Verification []string    // optional verification items under ## Verification
	RunScriptSH  string      // optional scripts/run.sh body (auto chmod 0755)
	Overwrite    bool
}

// CreateDrop creates a validated DROP.md directory under dropsDir and updates registry.yaml.
func CreateDrop(dropsDir, registryPath string, spec CreateDropSpec) (*Drop, error) {
	id := strings.ToLower(strings.TrimSpace(spec.ID))
	if id == "" {
		return nil, fmt.Errorf("node id is required (kebab-case, e.g. pr-audit)")
	}
	if !kebabRe.MatchString(id) {
		return nil, fmt.Errorf("node id %q must be kebab-case (lowercase letters, digits, hyphens)", id)
	}
	if strings.TrimSpace(dropsDir) == "" {
		return nil, fmt.Errorf("drops directory is empty")
	}
	if err := os.MkdirAll(dropsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create drops dir: %w", err)
	}

	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = id
	}
	desc := strings.TrimSpace(spec.Description)
	if desc == "" {
		desc = title
	}

	existing, _ := LoadAll(dropsDir)
	dropDir := filepath.Join(dropsDir, id)
	if !spec.Overwrite {
		if _, err := os.Stat(filepath.Join(dropDir, "DROP.md")); err == nil {
			return nil, fmt.Errorf("节点 %q 已存在（如需覆盖请加 --force，或使用 onedrop edit %s）", id, id)
		}
		if dup, reason := FindDuplicateOrSimilar(existing, id, title); dup != nil {
			return nil, fmt.Errorf("发现相似已有节点 %q (%s, %s)；请优先复用 onedrop edit %s 或加 --force", dup.ID, dup.Title, reason, dup.ID)
		}
	}

	engine := strings.ToLower(strings.TrimSpace(spec.Engine))
	if engine == "default" {
		engine = ""
	}
	hasRunSH := strings.TrimSpace(spec.RunScriptSH) != ""
	if hasRunSH && engine == "" {
		engine = "shell"
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(formatYAMLScalarLine("name", id) + "\n")
	b.WriteString(formatYAMLScalarLine("title", title) + "\n")
	b.WriteString(formatYAMLScalarLine("description", desc) + "\n")
	if engine != "" {
		b.WriteString(formatYAMLScalarLine("engine", engine) + "\n")
	}
	if m := strings.TrimSpace(spec.Model); m != "" {
		b.WriteString(formatYAMLScalarLine("model", m) + "\n")
	}
	if cwd := strings.TrimSpace(spec.CWD); cwd != "" {
		b.WriteString(formatYAMLScalarLine("cwd", cwd) + "\n")
	}
	mode := spec.Mode
	if len(spec.Verification) > 0 && mode == "" {
		mode = ModeVerified
	}
	if mode == ModeVerified {
		b.WriteString("mode: verified\n")
	}
	if spec.Output != "" && spec.Output != OutputCard {
		b.WriteString(formatYAMLScalarLine("output", string(spec.Output)) + "\n")
	}
	if spec.Session != "" && spec.Session != SessionEphemeral {
		b.WriteString(formatYAMLScalarLine("session", string(spec.Session)) + "\n")
	}
	if c := strings.ToLower(strings.TrimSpace(spec.Card)); c != "" && c != "auto" {
		b.WriteString(formatYAMLScalarLine("card", c) + "\n")
	}
	if hasRunSH {
		b.WriteString("run_script: ./scripts/run.sh\n")
	}
	if st := strings.ToLower(strings.TrimSpace(spec.StickyTier)); st != "" && st != "peek" {
		b.WriteString("sticky:\n")
		b.WriteString("  " + formatYAMLScalarLine("default_tier", st) + "\n")
	}
	if len(spec.MatchExts) > 0 || strings.TrimSpace(spec.MatchRegex) != "" {
		b.WriteString("match:\n")
		if len(spec.MatchExts) > 0 {
			quoted := make([]string, 0, len(spec.MatchExts))
			for _, ext := range spec.MatchExts {
				e := strings.TrimSpace(ext)
				if e == "" {
					continue
				}
				if !strings.HasPrefix(e, ".") {
					e = "." + e
				}
				quoted = append(quoted, fmt.Sprintf("%q", e))
			}
			if len(quoted) > 0 {
				b.WriteString("  extensions: [" + strings.Join(quoted, ", ") + "]\n")
			}
		}
		if rx := strings.TrimSpace(spec.MatchRegex); rx != "" {
			b.WriteString("  " + formatYAMLScalarLine("text_regex", rx) + "\n")
		}
	}
	if strings.TrimSpace(spec.WatchAt) != "" || strings.TrimSpace(spec.WatchEvery) != "" {
		b.WriteString("watch:\n")
		if at := strings.TrimSpace(spec.WatchAt); at != "" {
			b.WriteString("  " + formatYAMLScalarLine("at", at) + "\n")
		}
		if ev := strings.TrimSpace(spec.WatchEvery); ev != "" {
			b.WriteString("  " + formatYAMLScalarLine("every", ev) + "\n")
		}
	}
	b.WriteString("---\n\n")
	b.WriteString("## Process\n\n")
	proc := strings.TrimSpace(spec.Process)
	if proc == "" {
		if hasRunSH {
			proc = "1. 执行 `./scripts/run.sh` 并整理结构化执行结果。"
		} else {
			proc = fmt.Sprintf("1. 围绕「%s」分析输入内容并给出清晰结论与关键证据。", title)
		}
	}
	b.WriteString(proc + "\n")

	if len(spec.Verification) > 0 || mode == ModeVerified {
		b.WriteString("\n## Verification\n\n")
		items := spec.Verification
		if len(items) == 0 {
			items = []string{"核心结论均有具体输入或命令输出作为证据支撑"}
		}
		for i, rawItem := range items {
			it := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawItem), "-"))
			it = strings.TrimSpace(it)
			if it == "" {
				continue
			}
			if explicitVerificationTag.MatchString(it) {
				b.WriteString("- " + it + "\n")
			} else {
				b.WriteString(fmt.Sprintf("- [V%d] %s\n", i+1, it))
			}
		}
	}

	if err := os.MkdirAll(dropDir, 0o755); err != nil {
		return nil, fmt.Errorf("create node dir: %w", err)
	}
	if hasRunSH {
		scriptsDir := filepath.Join(dropDir, "scripts")
		if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
			return nil, fmt.Errorf("create scripts dir: %w", err)
		}
		shBody := strings.TrimSpace(spec.RunScriptSH)
		if !strings.HasPrefix(shBody, "#!") {
			shBody = "#!/usr/bin/env bash\nset -euo pipefail\n\n" + shBody
		}
		shPath := filepath.Join(scriptsDir, "run.sh")
		if err := os.WriteFile(shPath, []byte(shBody+"\n"), 0o755); err != nil {
			return nil, fmt.Errorf("write run.sh: %w", err)
		}
	}

	return writeAndValidateDropMD(dropsDir, registryPath, id, []byte(b.String()))
}

// CreateDropFromRaw writes raw DROP.md bytes for id (creating `<dropsDir>/<id>/DROP.md`), validates it,
// and rolls back on schema error unless valid.
func CreateDropFromRaw(dropsDir, registryPath, id string, rawDropMD []byte, overwrite bool) (*Drop, error) {
	if len(bytesTrimSpace(rawDropMD)) == 0 {
		return nil, fmt.Errorf("stdin DROP.md content is empty")
	}
	normID := strings.ToLower(strings.TrimSpace(id))
	parsedPreview, err := ParseBytes(normID, "", "DROP.md", rawDropMD)
	if err != nil {
		return nil, err
	}
	if normID == "" {
		normID = parsedPreview.Name
	}
	if normID != parsedPreview.Name {
		return nil, fmt.Errorf("目录 ID %q 与 frontmatter name %q 不一致", normID, parsedPreview.Name)
	}

	existing, _ := LoadAll(dropsDir)
	dropDir := filepath.Join(dropsDir, normID)
	existedBefore := false
	if _, statErr := os.Stat(filepath.Join(dropDir, "DROP.md")); statErr == nil {
		existedBefore = true
		if !overwrite {
			return nil, fmt.Errorf("节点 %q 已存在（如需覆盖请加 --force）", normID)
		}
	} else if !overwrite {
		if dup, reason := FindDuplicateOrSimilar(existing, normID, parsedPreview.Title); dup != nil {
			return nil, fmt.Errorf("发现相似已有节点 %q (%s, %s)；请优先复用或加 --force", dup.ID, dup.Title, reason)
		}
	}

	if err := os.MkdirAll(dropDir, 0o755); err != nil {
		return nil, err
	}
	d, writeErr := writeAndValidateDropMD(dropsDir, registryPath, normID, rawDropMD)
	if writeErr != nil && !existedBefore {
		_ = os.RemoveAll(dropDir)
	}
	return d, writeErr
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func writeAndValidateDropMD(dropsDir, registryPath, id string, content []byte) (*Drop, error) {
	dropDir := filepath.Join(dropsDir, id)
	dropMD := filepath.Join(dropDir, "DROP.md")
	if err := os.WriteFile(dropMD, content, 0o644); err != nil {
		return nil, fmt.Errorf("write DROP.md: %w", err)
	}
	d, _, errs := ValidateDropDir(dropDir)
	if len(errs) > 0 {
		return nil, fmt.Errorf("DROP.md 校验未通过:\n  - %s", strings.Join(errs, "\n  - "))
	}
	allDrops, _ := LoadAll(dropsDir)
	if registryPath == "" {
		registryPath = filepath.Join(filepath.Dir(dropsDir), "registry.yaml")
	}
	_ = SyncRegistry(registryPath, dropsDir, allDrops)
	return d, nil
}

// ValidateDropDir performs native Go validation on a `<dropsDir>/<id>` directory (frontmatter, sections,
// privacy path rules, script existence, executable permissions, and shell syntax).
func ValidateDropDir(dropDir string) (*Drop, []string, []string) {
	cleanDir := filepath.Clean(strings.TrimSpace(dropDir))
	fi, err := os.Stat(cleanDir)
	if err != nil || !fi.IsDir() {
		return nil, nil, []string{fmt.Sprintf("目录不存在: %s", cleanDir)}
	}
	dropMD := filepath.Join(cleanDir, "DROP.md")
	rawBytes, err := os.ReadFile(dropMD)
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("缺少 DROP.md: %s", dropMD)}
	}

	d, warnings, errs := validateDropContent(cleanDir, rawBytes)
	if d != nil {
		if info, err := os.Stat(dropMD); err == nil {
			d.ModTime = info.ModTime()
		}
	}
	return d, warnings, errs
}

// validateDropContent checks a candidate using the target directory's existing
// scripts and references without publishing it to the directory watcher.
func validateDropContent(cleanDir string, rawBytes []byte) (*Drop, []string, []string) {
	var warnings, errs []string
	if fm, _, splitErr := splitFrontmatter(rawBytes); splitErr == nil {
		for idx, line := range strings.Split(string(fm), "\n") {
			trimmed := strings.TrimSpace(line)
			if idxPos := strings.Index(trimmed, " #"); idxPos > 0 {
				trimmed = strings.TrimSpace(trimmed[:idxPos])
			}
			if unquotedTemplateLineRe.MatchString(trimmed) {
				errs = append(errs, fmt.Sprintf("frontmatter 第 %d 行包含未加引号的模板变量 {{...}}，请用双引号包裹: %s", idx+2, trimmed))
			}
		}
	}

	d, parseErr := ParseBytes(filepath.Base(cleanDir), cleanDir, filepath.Join(cleanDir, "DROP.md"), rawBytes)
	if parseErr != nil {
		errs = append(errs, parseErr.Error())
		return nil, warnings, errs
	}

	dirBase := filepath.Base(cleanDir)
	if d.Name != "" && dirBase != "" && d.Name != dirBase {
		warnings = append(warnings, fmt.Sprintf("frontmatter name %q 与目录名 %q 不一致（运行时以目录名 %q 作为 ID）", d.Name, dirBase, dirBase))
	}
	if strings.TrimSpace(d.Process) == "" && !d.IsShell() && !d.IsWorkflow() {
		errs = append(errs, "缺少非空的 ## Process 执行说明")
	}
	if d.Mode == ModeVerified && len(d.Verifications) == 0 {
		errs = append(errs, "mode: verified 要求在 ## Verification 下至少声明一条 `- [V1] ...` 核验项")
	}

	if strings.TrimSpace(d.CWD) != "" && hardcodedUserPathRe.MatchString(d.CWD) {
		errs = append(errs, fmt.Sprintf("cwd %q 硬编码了个人用户路径；请改用 \"{{vars.<key>}}\"（在 ~/.onedrop/config.yaml 配置）", d.CWD))
	}
	for aid, act := range d.Actions {
		if act.Kind == "shell" && hardcodedUserPathRe.MatchString(act.Command) {
			errs = append(errs, fmt.Sprintf("actions.%s.command 硬编码了个人用户路径；请放入 scripts/ 或改用 {{vars.<key>}}", aid))
		}
	}

	if strings.TrimSpace(d.RunScript) != "" {
		resolved := d.ResolvedRunScript()
		if sfi, statErr := os.Stat(resolved); statErr != nil || sfi.IsDir() {
			errs = append(errs, fmt.Sprintf("run_script 文件不存在: %s", d.RunScript))
		}
	}
	if strings.TrimSpace(d.VerifyScript) != "" {
		resolved := d.ResolvedVerifyScript()
		if sfi, statErr := os.Stat(resolved); statErr != nil || sfi.IsDir() {
			errs = append(errs, fmt.Sprintf("verify_script 文件不存在: %s", d.VerifyScript))
		}
	}
	for _, lb := range d.LiveBlocks {
		resolved, resErr := d.ResolvedLiveSource(lb)
		if resErr != nil {
			errs = append(errs, resErr.Error())
			continue
		}
		sfi, statErr := os.Stat(resolved)
		if statErr != nil || sfi.IsDir() {
			errs = append(errs, fmt.Sprintf("live_blocks[%s].source 文件不存在: %s", lb.ID, lb.Source))
			continue
		}
		if sfi.Mode()&0o111 == 0 {
			errs = append(errs, fmt.Sprintf("live_blocks[%s].source 缺少可执行权限 (chmod +x): %s", lb.ID, lb.Source))
		}
	}
	if d.IsWorkflow() {
		wfPath := filepath.Join(cleanDir, "scripts", "workflow.py")
		if strings.HasSuffix(strings.TrimSpace(d.RunScript), ".py") {
			wfPath = d.ResolvedRunScript()
		}
		wfBytes, wfErr := os.ReadFile(wfPath)
		if wfErr != nil {
			errs = append(errs, "engine: workflow 需要存在 scripts/workflow.py（或指向 .py 的 run_script）")
		} else if !strings.Contains(string(wfBytes), "finish(") {
			errs = append(errs, "workflow.py 必须调用 finish(...) 输出结构化结果")
		}
	}

	scriptsDir := filepath.Join(cleanDir, "scripts")
	if entries, rdErr := os.ReadDir(scriptsDir); rdErr == nil {
		bashBin, _ := exec.LookPath("bash")
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".sh") {
				continue
			}
			shPath := filepath.Join(scriptsDir, ent.Name())
			if sfi, statErr := os.Stat(shPath); statErr == nil {
				if sfi.Mode()&0o111 == 0 {
					errs = append(errs, fmt.Sprintf("脚本缺少可执行权限 (chmod +x): scripts/%s", ent.Name()))
				}
			}
			if bashBin != "" {
				if out, synErr := exec.Command(bashBin, "-n", shPath).CombinedOutput(); synErr != nil {
					errs = append(errs, fmt.Sprintf("bash -n 语法检查失败 scripts/%s: %s", ent.Name(), strings.TrimSpace(string(out))))
				}
			}
		}
	}

	return d, warnings, errs
}

// ValidateDispatchFile validates ~/.onedrop/DISPATCH.md against known node IDs in dropsDir.
func ValidateDispatchFile(dispatchPath, dropsDir string) []string {
	var errs []string
	data, err := os.ReadFile(dispatchPath)
	if err != nil {
		return []string{fmt.Sprintf("读取 DISPATCH.md 失败: %v", err)}
	}
	spec, err := ParseDispatchBytes(data)
	if err != nil {
		return []string{fmt.Sprintf("DISPATCH.md 解析失败: %v", err)}
	}

	known := make(map[string]bool)
	if entries, rdErr := os.ReadDir(dropsDir); rdErr == nil {
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			if _, statErr := os.Stat(filepath.Join(dropsDir, ent.Name(), "DROP.md")); statErr == nil {
				known[ent.Name()] = true
			}
		}
	}
	if len(known) == 0 || spec == nil {
		return nil
	}
	for _, id := range spec.ManualOnly {
		if id != "" && !known[id] {
			errs = append(errs, fmt.Sprintf("DISPATCH.md manual_only 引用了不存在的节点 %q", id))
		}
	}
	for _, id := range spec.ConfirmOnly {
		if id != "" && !known[id] {
			errs = append(errs, fmt.Sprintf("DISPATCH.md confirm_only 引用了不存在的节点 %q", id))
		}
	}
	flowIDs := make([]string, 0, len(spec.Flows))
	for fid := range spec.Flows {
		flowIDs = append(flowIDs, fid)
	}
	sort.Strings(flowIDs)
	for _, fid := range flowIDs {
		fl := spec.Flows[fid]
		for _, stage := range fl.Stages {
			for _, nid := range stage {
				if nid != "" && !known[nid] {
					errs = append(errs, fmt.Sprintf("DISPATCH.md flows.%s 引用了不存在的节点 %q", fid, nid))
				}
			}
		}
	}
	sort.Strings(errs)
	return errs
}

// ValidateWorkspace validates all nodes under dropsDir, checks DAG acyclicity/dependencies, and checks DISPATCH.md if present.
func ValidateWorkspace(dropsDir, dispatchPath string) (validCount int, warnings []string, errs []string) {
	entries, err := os.ReadDir(dropsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil, nil
		}
		return 0, nil, []string{fmt.Sprintf("读取节点目录失败: %v", err)}
	}
	var loaded []*Drop
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		dir := filepath.Join(dropsDir, ent.Name())
		if _, statErr := os.Stat(filepath.Join(dir, "DROP.md")); os.IsNotExist(statErr) {
			continue
		}
		d, wList, eList := ValidateDropDir(dir)
		for _, w := range wList {
			warnings = append(warnings, fmt.Sprintf("[%s] %s", ent.Name(), w))
		}
		if len(eList) > 0 {
			for _, e := range eList {
				errs = append(errs, fmt.Sprintf("[%s] %s", ent.Name(), e))
			}
			continue
		}
		if d != nil {
			d.ID = ent.Name()
			loaded = append(loaded, d)
			validCount++
		}
	}
	if len(loaded) > 0 {
		if dagErr := ValidateDAG(loaded); dagErr != nil {
			errs = append(errs, fmt.Sprintf("[DAG] %v", dagErr))
		}
		known := make(map[string]bool, len(loaded))
		for _, d := range loaded {
			known[d.ID] = true
			if d.Name != "" {
				known[d.Name] = true
			}
		}
		for _, d := range loaded {
			for _, r := range d.Relays {
				if r.Drop != "" && !known[r.Drop] {
					errs = append(errs, fmt.Sprintf("[%s] relays 引用了不存在的节点 %q", d.ID, r.Drop))
				}
			}
		}
	}
	if strings.TrimSpace(dispatchPath) != "" {
		if _, statErr := os.Stat(dispatchPath); statErr == nil {
			for _, de := range ValidateDispatchFile(dispatchPath, dropsDir) {
				errs = append(errs, "[DISPATCH.md] "+de)
			}
		}
	}
	return validCount, warnings, errs
}
