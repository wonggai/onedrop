package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"onedrop/internal/drop"
)

const DefaultAgentID = "claude"

// AgentSpec describes a supported external Agent CLI and its curated model presets.
type AgentSpec struct {
	ID         string
	Label      string
	ShortLabel string
	Binary     string
	Models     []string
}

var supportedAgents = []AgentSpec{
	{
		ID:         "claude",
		Label:      "Claude Code",
		ShortLabel: "Claude",
		Binary:     "claude",
		Models:     []string{"sonnet", "opus", "haiku"},
	},
	{
		ID:         "codex",
		Label:      "Codex CLI",
		ShortLabel: "Codex",
		Binary:     "codex",
		Models:     []string{"gpt-5.3-codex", "gpt-5.4", "o4-mini"},
	},
	{
		ID:         "grok",
		Label:      "Grok CLI",
		ShortLabel: "Grok",
		Binary:     "grok",
		Models:     []string{"grok-4.5", "grok-4.6", "grok-4.7"},
	},
	{
		ID:         "agy",
		Label:      "Antigravity CLI",
		ShortLabel: "AGY",
		Binary:     "agy",
		Models:     []string{"gemini-4-neon-high", "gemini-4-neon-medium", "claude-sonnet-5-5-high"},
	},
}

// SupportedAgents returns all built-in external Agent CLI specs in UI order.
func SupportedAgents() []AgentSpec {
	out := make([]AgentSpec, len(supportedAgents))
	for i, s := range supportedAgents {
		s.Models = append([]string(nil), s.Models...)
		out[i] = s
	}
	return out
}

// ParseAgentID normalizes canonical agent IDs and common aliases.
func ParseAgentID(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claude", "claude-code", "cc":
		return "claude", true
	case "codex", "openai-codex":
		return "codex", true
	case "grok", "grok-cli":
		return "grok", true
	case "agy", "antigravity":
		return "agy", true
	default:
		return "", false
	}
}

// FindAgentSpec returns metadata for id, defaulting to Claude Code if unknown.
func FindAgentSpec(id string) AgentSpec {
	canon, ok := ParseAgentID(id)
	if !ok {
		canon = DefaultAgentID
	}
	for _, s := range supportedAgents {
		if s.ID == canon {
			s.Models = append([]string(nil), s.Models...)
			return s
		}
	}
	return supportedAgents[0]
}

// ResolveEngine resolves the effective execution adapter for drop d under global opts.
// Priority: d.Engine ("shell" | "workflow" | specific agent) > opts.DefaultAgent > DefaultAgentID.
func ResolveEngine(d *drop.Drop, opts RunOptions) string {
	if d != nil {
		eng := strings.ToLower(strings.TrimSpace(d.Engine))
		if eng == "shell" || eng == "workflow" {
			return eng
		}
		if eng != "" && eng != "default" {
			if canon, ok := ParseAgentID(eng); ok {
				return canon
			}
			return eng
		}
	}
	if canon, ok := ParseAgentID(opts.DefaultAgent); ok {
		return canon
	}
	return DefaultAgentID
}

// ResolveModel resolves the effective model override (per-drop > per-engine default > global default > empty CLI default).
func ResolveModel(d *drop.Drop, opts RunOptions) string {
	effEng := ResolveEngine(d, opts)
	if d != nil {
		if d.IsShell() || d.IsWorkflow() {
			return ""
		}
		if m := strings.TrimSpace(d.Model); m != "" {
			return m
		}
	}
	if len(opts.Engines) > 0 {
		if eb, ok := opts.Engines[effEng]; ok {
			if m := strings.TrimSpace(eb.Model); m != "" {
				return m
			}
		}
	}
	if d != nil {
		// If the drop pins a DIFFERENT engine than the user's global default, do not apply
		// the global model from another agent vendor (avoid passing a Claude model to Codex).
		if eng := strings.ToLower(strings.TrimSpace(d.Engine)); eng != "" && eng != "default" {
			if canon, ok := ParseAgentID(eng); ok {
				eng = canon
			}
			globalEng := opts.DefaultAgent
			if canon, ok := ParseAgentID(globalEng); ok {
				globalEng = canon
			} else {
				globalEng = DefaultAgentID
			}
			if eng != globalEng {
				return ""
			}
		}
	}
	return strings.TrimSpace(opts.Model)
}

// ResolvePermission resolves the effective permission (explicit DROP.md > per-engine default > global default > readonly).
func ResolvePermission(d *drop.Drop, opts RunOptions) string {
	if d != nil {
		if d.PermissionExplicit {
			if p := normalizePermission(d.Permission); p != "" {
				return p
			}
		}
		// Synthetic internal drops constructed in Go with non-readonly Permission but PermissionExplicit=false.
		if p := normalizePermission(d.Permission); p != "" && p != "readonly" {
			return p
		}
	}
	effEng := ResolveEngine(d, opts)
	if len(opts.Engines) > 0 {
		if eb, ok := opts.Engines[effEng]; ok {
			if p := normalizePermission(eb.Permission); p != "" {
				return p
			}
		}
	}
	if p := normalizePermission(opts.DefaultPermission); p != "" {
		return p
	}
	if d != nil {
		if p := normalizePermission(d.Permission); p != "" {
			return p
		}
	}
	return "readonly"
}

// ResolveKeepSession resolves whether external Agent CLI sessions are retained.
// Default is false (zero-trace external CLI; full logs remain strictly inside ~/.onedrop/logs/).
func ResolveKeepSession(d *drop.Drop, opts RunOptions) bool {
	mode := ResolveSessionMode(d, opts)
	return mode == drop.SessionKeep || mode == drop.SessionContinue
}

// SchemaForRequest returns the enforced JSON schema for req.
func SchemaForRequest(req RunRequest) string {
	if strings.TrimSpace(req.SchemaOverride) != "" {
		return req.SchemaOverride
	}
	return SchemaForDrop(req.Drop)
}

var cardBlockTypeProps = map[string][]string{
	"metrics":   {"metrics"},
	"bars":      {"bars"},
	"table":     {"columns", "rows"},
	"kv":        {"items"},
	"snippet":   {"language", "code", "copy"},
	"links":     {"links"},
	"callout":   {"text"},
	"timeline":  {"steps"},
	"checklist": {"checklist"},
	"diff":      {"diff_title", "patch", "diff_lines"},
	"image":     {"image_path", "caption"},
	"markdown":  {"markdown"},
	"actions":   {"actions"},
	"quote":     {"quote"},
}

var cardBlockPromptSpecs = []struct {
	Type string
	Hint string
}{
	{"metrics", "metrics ({metrics:[{label,value,tone,hint}]})"},
	{"bars", "bars ({bars:[{label,value,display,tone}]})"},
	{"table", "table ({columns:[...],rows:[[{text,tone}]]})"},
	{"kv", "kv ({items:[{key,value,copy:bool,tone}]})"},
	{"snippet", "snippet ({title,language,code,copy:bool})"},
	{"links", "links ({links:[{label,value,kind}]})"},
	{"callout", "callout ({tone,title,text})"},
	{"timeline", "timeline ({steps:[{time,title,detail,tone}]})"},
	{"checklist", "checklist ({checklist:[{id,text,checked:bool,hint}]})"},
	{"diff", "diff ({diff_title,patch})"},
	{"image", "image ({image_path,caption})"},
	{"actions", "actions ({actions:[{id,title,kind,drop,target,tone,confirm:bool}]})"},
}

func cardBlockPromptLine(cardBlocks []string) string {
	if len(cardBlocks) == 0 {
		all := make([]string, 0, len(cardBlockPromptSpecs))
		for _, spec := range cardBlockPromptSpecs {
			all = append(all, spec.Hint)
		}
		return strings.Join(all, ", ")
	}
	want := make(map[string]bool, len(cardBlocks))
	for _, bt := range cardBlocks {
		want[strings.ToLower(strings.TrimSpace(bt))] = true
	}
	selected := make([]string, 0, len(cardBlocks))
	for _, spec := range cardBlockPromptSpecs {
		if want[spec.Type] {
			selected = append(selected, spec.Hint)
		}
	}
	if len(selected) == 0 {
		all := make([]string, 0, len(cardBlockPromptSpecs))
		for _, spec := range cardBlockPromptSpecs {
			all = append(all, spec.Hint)
		}
		return strings.Join(all, ", ")
	}
	return strings.Join(selected, ", ")
}

func SchemaForDrop(d *drop.Drop) string {
	base := QuickSchemaJSON
	if d != nil && d.Mode == drop.ModeVerified {
		base = VerifiedSchemaJSON
	}
	if d == nil {
		return base
	}
	needPruneBlocks := len(d.CardBlocks) > 0
	needPruneSuggestions := !d.AllowsSuggestNext()
	if !needPruneBlocks && !needPruneSuggestions {
		return base
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(base), &root); err != nil {
		return base
	}
	props, _ := root["properties"].(map[string]any)
	if props == nil {
		return base
	}
	if needPruneSuggestions {
		delete(props, "suggestions")
	}
	if needPruneBlocks {
		keep := map[string]bool{"type": true, "title": true, "tone": true}
		for _, bt := range d.CardBlocks {
			for _, field := range cardBlockTypeProps[strings.ToLower(strings.TrimSpace(bt))] {
				keep[field] = true
			}
		}
		if blocksNode, ok := props["blocks"].(map[string]any); ok {
			if itemsNode, ok := blocksNode["items"].(map[string]any); ok {
				if itemProps, ok := itemsNode["properties"].(map[string]any); ok {
					for k := range itemProps {
						if !keep[k] {
							delete(itemProps, k)
						}
					}
				}
			}
		}
	}
	encoded, err := json.Marshal(root)
	if err != nil {
		return base
	}
	return string(encoded)
}

// NeedsStructuredSchema reports whether req requires strict JSON Schema enforcement
// (--json-schema / StructuredOutput). Standard quick drops default to fast native
// Markdown output (matching direct CLI speed without JSON repackaging overhead) unless
// machine-parsed control fields (verified checks, auto-relay, interactive actions,
// output files, or explicit schema overrides) are required.
func NeedsStructuredSchema(req RunRequest) bool {
	if strings.TrimSpace(req.SchemaOverride) != "" {
		return true
	}
	d := req.Drop
	if d == nil {
		return false
	}
	if d.Mode == drop.ModeVerified {
		return true
	}
	if d.AutoRelay || len(d.Relays) > 0 || len(d.Actions) > 0 {
		return true
	}
	if d.Output == drop.OutputFile {
		return true
	}
	return false
}

// BuildPrompt renders the headless prompt for req, injecting file, text, params, and serial upstream context.
func BuildPrompt(req RunRequest) string {
	d := req.Drop
	if strings.TrimSpace(req.SchemaOverride) != "" {
		return d.Process
	}
	structured := NeedsStructuredSchema(req)
	vars := buildTemplateVars(req)
	proc := drop.RenderTemplate(d.Process, vars)

	var b strings.Builder
	fmt.Fprintf(&b, "You are executing OneDrop chip %q (%s) in headless mode.\n", d.Title, d.ID)
	if req.InputFile != "" {
		fmt.Fprintf(&b, "Primary input file: %s\n", req.InputFile)
	}
	if len(req.Input.Files) > 1 {
		fmt.Fprintf(&b, "All dropped files: %s\n", strings.Join(req.Input.Files, ", "))
	}
	if req.PrevOutput != "" {
		fmt.Fprintf(&b, "\nUpstream serial chip output:\n%s\n", truncateStr(req.PrevOutput, 4000))
	}
	if req.PrevFile != "" {
		fmt.Fprintf(&b, "Upstream serial chip artifact file: %s\n", req.PrevFile)
	}
	if hint := strings.TrimSpace(req.DispatchHint); hint != "" {
		fmt.Fprintf(&b, "Dispatch sub-task focus for this node: %s\n", hint)
	}
	if req.OutDir != "" && d.Output == drop.OutputFile {
		fmt.Fprintf(&b, "If you generate output files for the user to drag out, save them under: %s and list their absolute paths in output_files.\n", req.OutDir)
	}
	if req.EffectivePermission() == "readonly" {
		b.WriteString("Constraint: Strictly read-only inspection. Do NOT write, create, or modify any files.\n")
	}
	if len(d.References) > 0 {
		b.WriteString("Available on-demand reference files (read only if needed):\n")
		for _, rf := range d.References {
			fmt.Fprintf(&b, "- %s: %s\n", rf.Name, rf.Path)
		}
	}
	fmt.Fprintf(&b, "\n## Process\n%s\n", proc)
	if req.InputText != "" && !strings.Contains(d.Process, "{{input_text}}") {
		fmt.Fprintf(&b, "\n## Input Content\n%s\n", truncateStr(req.InputText, 6000))
	}
	if d.Mode == drop.ModeVerified && len(d.Verifications) > 0 {
		b.WriteString("\n## Mandatory Verification Checklist\n")
		for _, v := range d.Verifications {
			fmt.Fprintf(&b, "- [%s] %s\n", v.ID, drop.RenderTemplate(v.Text, vars))
		}
		b.WriteString("\nUse any available authorized local capability (MCP tools, Skills, or CLI within permission constraints) to accomplish the goal. Return ONLY valid JSON matching the schema with status (\"pass\"|\"warn\"|\"fail\"), headline, metric, summary, content, optional blocks, optional suggestions, and concrete non-empty evidence for every V* check. Set status=\"fail\" (with failure_reason) only when the core task could not be completed through any valid available path; set status=\"warn\" if completed with alerts or partial degradation.\n")
	} else if structured {
		b.WriteString("\nUse any available authorized local capability (MCP tools, Skills, or CLI within permission constraints) to accomplish the goal. Return ONLY valid JSON matching the schema: {\"status\":\"pass\"|\"warn\"|\"fail\",\"failure_reason\":\"\",\"headline\":\"...\",\"metric\":\"short badge\",\"summary\":[\"bullet 1\",\"bullet 2\",\"bullet 3\"],\"content\":\"full copyable result\",\"output_files\":[],\"links\":[],\"blocks\":[],\"suggestions\":[]}. Set status=\"fail\" (with failure_reason) only when the core task could not be completed through any valid available path; set status=\"warn\" when completed with alerts/anomalies or partial degradation; set status=\"pass\" when completed cleanly.\n")
	} else {
		b.WriteString("\nUse any available authorized local capability (MCP tools, Skills, or CLI within permission constraints) to accomplish the goal. Reply directly in concise, well-structured Markdown (start with a short `#` title or one-line conclusion; do not wrap your reply in JSON).\n")
	}
	if structured {
		if cardPreset := d.EffectiveCard(); cardPreset != "auto" || len(d.CardBlocks) > 0 || len(d.Actions) > 0 {
			fmt.Fprintf(&b, "\n## Native Card Layout (card=%s)\n", cardPreset)
			fmt.Fprintf(&b, "Populate structured `blocks` array when suitable for rich UI rendering. Supported block types: %s.\n", cardBlockPromptLine(d.CardBlocks))
			if len(d.CardBlocks) > 0 {
				fmt.Fprintf(&b, "Preferred block order: %s\n", strings.Join(d.CardBlocks, ", "))
			}
			if len(d.Actions) > 0 {
				var ids []string
				for k, a := range d.Actions {
					ids = append(ids, fmt.Sprintf("%s(%s:%s)", k, a.Kind, a.Title))
				}
				fmt.Fprintf(&b, "Pre-approved interactive actions (reference exact ID in actions block): %s\n", strings.Join(ids, ", "))
			}
		}
	}
	if catalog := strings.TrimSpace(req.NeighborCatalog); catalog != "" && d.AllowsSuggestNext() {
		regHeader := "## Node Registry & Optional Next-Step `suggestions`\n"
		if strings.TrimSpace(req.RegistryPath) != "" {
			regHeader = fmt.Sprintf("## Node Registry (`%s`) & Optional Next-Step `suggestions`\n", req.RegistryPath)
		}
		b.WriteString("\n" + regHeader)
		b.WriteString("Registered nodes available on this machine:\n")
		b.WriteString(catalog)
		if structured {
			b.WriteString("\nBased on your analysis and the registry above (you may read a candidate node's `DROP.md` `path` if needed), autonomously decide whether to recommend any follow-up node(s):\n")
			b.WriteString("- When one or more registered nodes are a natural next step, populate `suggestions` (`0..3` items): `{\"drop\":\"<registered-id>\",\"title\":\"concise action label\",\"input\":\"targeted input for that node\",\"hint\":\"focus context\",\"why\":\"brief reason\",\"confirm\":false,\"auto\":false}` (your current output is passed automatically as upstream context; set `\"confirm\": true` for high-risk mutations needing user approval, `\"confirm\": false` for safe/low-risk steps, and `\"auto\": true` only when automatic immediate handoff/resume is desired).\n")
			b.WriteString("- When no follow-up node is needed, return `\"suggestions\": []`.\n")
		} else {
			b.WriteString("\nOnly if a registered node above is a clearly needed follow-up step, append a fenced ```onedrop-suggestions JSON array (`0..3` items of `{\"drop\":\"<id>\",\"title\":\"...\",\"input\":\"...\",\"why\":\"...\"}`) at the very end; otherwise omit it completely.\n")
		}
	}
	return b.String()
}

func buildTemplateVars(req RunRequest) map[string]string {
	dropDir := ""
	if req.Drop != nil {
		dropDir = req.Drop.Dir
	}
	vars := map[string]string{
		"input_file":    req.InputFile,
		"input_text":    req.InputText,
		"prev_output":   req.PrevOutput,
		"prev_file":     req.PrevFile,
		"out_dir":       req.OutDir,
		"drop_dir":      dropDir,
		"dispatch_hint": req.DispatchHint,
	}
	for k, v := range req.Vars {
		ck := strings.TrimSpace(k)
		if ck == "" {
			continue
		}
		vars["vars."+ck] = v
		if _, reserved := vars[ck]; !reserved {
			vars[ck] = v
		}
	}
	for k, v := range req.Params {
		ck := strings.TrimSpace(k)
		if ck != "" {
			vars[ck] = v
		}
	}
	return vars
}

func normalizeEnvIdent(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// RequestEnv builds safe environment variables passed to shell scripts and verification scripts.
func RequestEnv(req RunRequest) []string {
	dropID := ""
	dropDir := ""
	if req.Drop != nil {
		dropID = req.Drop.ID
		dropDir = req.Drop.Dir
	}
	env := []string{
		"ONEDROP_PLAN_ID=" + req.PlanID,
		"ONEDROP_RUN_ID=" + req.RunID,
		"ONEDROP_DROP_ID=" + dropID,
		"ONEDROP_DROP_DIR=" + dropDir,
		"ONEDROP_INPUT_KIND=" + string(req.Input.Kind),
		"ONEDROP_INPUT_FILE=" + req.InputFile,
		"ONEDROP_PREV_FILE=" + req.PrevFile,
		"ONEDROP_OUT_DIR=" + req.OutDir,
	}
	// Cap inline env text to 16KB; larger payloads are already materialized in ONEDROP_INPUT_FILE.
	if len(req.InputText) <= 16*1024 {
		env = append(env, "ONEDROP_INPUT_TEXT="+req.InputText)
	}
	if len(req.PrevOutput) <= 16*1024 {
		env = append(env, "ONEDROP_PREV_OUTPUT="+req.PrevOutput)
	}
	if hint := strings.TrimSpace(req.DispatchHint); hint != "" && len(hint) <= 4*1024 {
		env = append(env, "ONEDROP_DISPATCH_HINT="+hint)
	}
	if strings.TrimSpace(req.RegistryPath) != "" {
		env = append(env, "ONEDROP_REGISTRY_PATH="+req.RegistryPath)
	}
	if len(req.NeighborEntries) > 0 {
		if rawNeighbors, err := json.Marshal(req.NeighborEntries); err == nil && len(rawNeighbors) <= 16*1024 {
			env = append(env, "ONEDROP_NEIGHBOR_NODES="+string(rawNeighbors))
		}
	}
	for k, v := range req.Vars {
		if norm := normalizeEnvIdent(k); norm != "" {
			env = append(env, "ONEDROP_VAR_"+norm+"="+v)
		}
	}
	for k, v := range req.Params {
		if norm := normalizeEnvIdent(k); norm != "" {
			env = append(env, "ONEDROP_PARAM_"+norm+"="+v)
		}
	}
	return env
}

func buildProcessEnv(dropDir, sdkDir string, extra ...string) []string {
	env := os.Environ()
	var overrides []string
	if dropDir != "" {
		scriptsDir := filepath.Join(dropDir, "scripts")
		if info, err := os.Stat(scriptsDir); err == nil && info.IsDir() {
			curPath := os.Getenv("PATH")
			if curPath != "" {
				overrides = append(overrides, "PATH="+scriptsDir+string(os.PathListSeparator)+curPath)
			} else {
				overrides = append(overrides, "PATH="+scriptsDir)
			}
		}
	}
	if sdkDir != "" {
		curPy := os.Getenv("PYTHONPATH")
		if curPy != "" {
			overrides = append(overrides, "PYTHONPATH="+sdkDir+string(os.PathListSeparator)+curPy)
		} else {
			overrides = append(overrides, "PYTHONPATH="+sdkDir)
		}
		overrides = append(overrides, "ONEDROP_SDK_DIR="+sdkDir)
	}
	overrides = append(overrides, extra...)
	return append(env, overrides...)
}

// ShellAdapter runs zero-token local scripts declared via `engine: shell` + `run_script`.
type ShellAdapter struct{}

func NewShellAdapter() *ShellAdapter { return &ShellAdapter{} }
func (a *ShellAdapter) Name() string { return "shell" }

func (a *ShellAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	script := req.Drop.ResolvedRunScript()
	if script == "" {
		return nil, "", errors.New("shell chip missing run_script")
	}
	started := time.Now()
	if onStep != nil {
		onStep(StepEvent{At: 0, Text: "执行本地脚本 " + filepath.Base(script)})
	}
	sdkDir := ""
	if tmpDir, err := os.MkdirTemp("", "onedrop-py-sdk-*"); err == nil {
		sdkFile := filepath.Join(tmpDir, "onedrop_sdk.py")
		if writeErr := os.WriteFile(sdkFile, embeddedWorkflowSDK, 0o644); writeErr == nil {
			sdkDir = tmpDir
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()
	}
	cmd := exec.Command(script)
	if req.WorkDir != "" {
		cmd.Dir = expandHomePath(req.WorkDir)
	}
	dropDir := ""
	if req.Drop != nil {
		dropDir = req.Drop.Dir
	}
	cmd.Env = buildProcessEnv(dropDir, sdkDir, RequestEnv(req)...)

	var lines []string
	rawLog, err := StreamCommandPGID(ctx, cmd, func(line string) {
		lines = append(lines, line)
	})
	if onStep != nil {
		onStep(StepEvent{At: time.Since(started), Text: "本地脚本执行结束"})
	}
	return []byte(strings.TrimSpace(rawLog)), rawLog, err
}

var (
	claudePermFlags = map[string][]string{
		// Auto-approve non-interactive headless execution so native MCP & Skills never block on approval prompts,
		// while explicitly stripping file-mutation tools from the toolset in readonly mode.
		"readonly":   {"--dangerously-skip-permissions", "--disallowedTools", "Edit,Write,NotebookEdit"},
		"controlled": {"--permission-mode", "acceptEdits"},
		"full":       {"--dangerously-skip-permissions"},
	}
	codexPermFlags = map[string][]string{
		"readonly":   {"--sandbox", "read-only"},
		"controlled": {"--sandbox", "workspace-write"},
		"full":       {"--dangerously-bypass-approvals-and-sandbox"},
	}
	grokPermFlags = map[string][]string{
		// Match interactive terminal `always-approve` capability in headless `-p` mode so MCP, Skills, and read-only
		// CLI fallback chains execute without prompt deadlocks, while stripping Write/Edit tools for readonly safety.
		"readonly":   {"--always-approve", "--disallowed-tools", "Write,Edit", "--deny", "Write", "--deny", "Edit"},
		"controlled": {"--always-approve"},
		"full":       {"--permission-mode", "bypassPermissions"},
	}
	agyPermFlags = map[string][]string{
		// Run under native `--mode auto` so terminal sandbox, risky-command guards, and the user's
		// `~/.gemini/antigravity-cli/settings.json` permission rules are respected; only `full` bypasses prompts.
		"readonly":   {"--mode", "auto"},
		"controlled": {"--mode", "auto"},
		"full":       {"--dangerously-skip-permissions"},
	}
)

// ClaudeCodeAdapter invokes `claude -p` in headless structured mode with zero-trace enforcement.
type ClaudeCodeAdapter struct {
	Binary      string
	ProjectsDir string
}

func NewClaudeCodeAdapter() *ClaudeCodeAdapter {
	home, _ := os.UserHomeDir()
	return &ClaudeCodeAdapter{
		Binary:      "claude",
		ProjectsDir: filepath.Join(home, ".claude", "projects"),
	}
}

func (a *ClaudeCodeAdapter) Name() string { return "claude" }

func (a *ClaudeCodeAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	bin := a.Binary
	if bin == "" {
		bin = "claude"
	}
	d := req.Drop
	args := []string{
		"-p", BuildPrompt(req),
		"--output-format", "stream-json",
		"--verbose",
	}
	if NeedsStructuredSchema(req) {
		args = append(args, "--json-schema", SchemaForRequest(req))
	}
	if req.ResumeSessionID != "" {
		args = append(args, "--resume", req.ResumeSessionID)
	} else {
		if !req.KeepSession {
			args = append(args, "--no-session-persistence")
		}
		if req.SessionID != "" {
			args = append(args, "--session-id", req.SessionID)
		}
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if d != nil && d.Effort != "" {
		args = append(args, "--effort", d.Effort)
	}
	if d.MCP == "none" {
		args = append(args, "--strict-mcp-config")
	}
	if flags, ok := claudePermFlags[req.EffectivePermission()]; ok {
		args = append(args, flags...)
	}
	if d.MaxBudgetUSD > 0 {
		args = append(args, "--max-budget-usd", fmt.Sprintf("%.2f", d.MaxBudgetUSD))
	}
	for _, dir := range effectiveAddDirs(req) {
		args = append(args, "--add-dir", dir)
	}

	var seenSID string
	defer func() {
		if !req.KeepSession && req.ResumeSessionID == "" && req.SessionID != "" && a.ProjectsDir != "" {
			sweepClaudeSession(a.ProjectsDir, req.SessionID)
		}
	}()

	onSID := func(sid string) {
		seenSID = sid
		if req.OnSessionID != nil {
			req.OnSessionID(sid)
		}
	}

	var out []byte
	var rawLog string
	var err error
	if d != nil && d.MCP != "none" && req.ResumeSessionID == "" {
		runCtx, cancelRun := context.WithCancel(ctx)
		var toolSearchCount int
		var loopDetected bool
		guardedStep := func(ev StepEvent) {
			if onStep != nil {
				onStep(ev)
			}
			if strings.Contains(ev.Text, "ToolSearch") {
				toolSearchCount++
				if toolSearchCount >= 5 {
					loopDetected = true
					cancelRun()
				}
			} else if !strings.Contains(ev.Text, "Probe") && !strings.HasPrefix(ev.Text, "执行 echo ") {
				toolSearchCount = 0
			}
		}
		out, rawLog, err = runStreamJSONCLI(runCtx, bin, args, req, guardedStep, onSID)
		cancelRun()
		if loopDetected && ctx.Err() == nil {
			if onStep != nil {
				onStep(StepEvent{Text: "检测到 ToolSearch 循环，切换直连工具重试"})
			}
			retryArgs := make([]string, 0, len(args)+2)
			for i := 0; i < len(args); i++ {
				if args[i] == "--session-id" && i+1 < len(args) {
					i++
					continue
				}
				retryArgs = append(retryArgs, args[i])
			}
			retryArgs = append(retryArgs, "--settings", `{"env":{"ENABLE_TOOL_SEARCH":"false"}}`)
			out, rawLog, err = runStreamJSONCLI(ctx, bin, retryArgs, req, onStep, onSID)
		}
	} else {
		out, rawLog, err = runStreamJSONCLI(ctx, bin, args, req, onStep, onSID)
	}
	if err == nil && seenSID == "" && req.OnSessionID != nil {
		if req.ResumeSessionID != "" {
			req.OnSessionID(req.ResumeSessionID)
		} else if req.SessionID != "" {
			req.OnSessionID(req.SessionID)
		}
	}
	return out, rawLog, err
}

func sweepClaudeSession(projectsDir, sessionID string) {
	target := sessionID + ".jsonl"
	_ = filepath.WalkDir(projectsDir, func(path string, de os.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return nil
		}
		if de.Name() == target {
			_ = os.Remove(path)
		}
		return nil
	})
}

// CodexAdapter invokes OpenAI `codex exec --json`.
type CodexAdapter struct{ Binary string }

func NewCodexAdapter() *CodexAdapter { return &CodexAdapter{Binary: "codex"} }
func (a *CodexAdapter) Name() string { return "codex" }

func (a *CodexAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	bin := a.Binary
	if bin == "" {
		bin = "codex"
	}
	structured := NeedsStructuredSchema(req)
	var schemaPath string
	if structured {
		schemaFile, err := os.CreateTemp("", "onedrop-codex-schema-*.json")
		if err != nil {
			return nil, "", err
		}
		schemaPath = schemaFile.Name()
		_, _ = schemaFile.WriteString(SchemaForRequest(req))
		_ = schemaFile.Close()
		defer func() { _ = os.Remove(schemaPath) }()
	}

	outFile, err := os.CreateTemp("", "onedrop-codex-out-*.json")
	if err != nil {
		return nil, "", err
	}
	outPath := outFile.Name()
	_ = outFile.Close()
	defer func() { _ = os.Remove(outPath) }()

	var args []string
	if req.ResumeSessionID != "" {
		args = []string{"exec", "resume", req.ResumeSessionID, "--json", "-o", outPath}
	} else {
		args = []string{"exec", "--json", "-o", outPath}
		if structured && schemaPath != "" {
			args = append(args, "--output-schema", schemaPath)
		}
		if !req.KeepSession {
			args = append(args, "--ephemeral")
		}
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if flags, ok := codexPermFlags[req.EffectivePermission()]; ok {
		args = append(args, flags...)
	}
	for _, dir := range effectiveAddDirs(req) {
		args = append(args, "--add-dir", dir)
	}
	args = append(args, BuildPrompt(req))

	cmd := exec.Command(bin, args...)
	if req.WorkDir != "" {
		cmd.Dir = expandHomePath(req.WorkDir)
	}
	dropDir := ""
	if req.Drop != nil {
		dropDir = req.Drop.Dir
	}
	cmd.Env = buildProcessEnv(dropDir, "", RequestEnv(req)...)

	started := time.Now()
	var finalJSON []byte
	var streamErr string
	rawLog, waitErr := StreamCommandPGID(ctx, cmd, func(line string) {
		if req.OnSessionID != nil {
			if sid := extractSessionID([]byte(line)); sid != "" {
				req.OnSessionID(sid)
			}
		}
		step, msgJSON, errMsg := parseCodexLine([]byte(line))
		if step != "" && onStep != nil {
			onStep(StepEvent{At: time.Since(started), Text: step})
		}
		if len(msgJSON) > 0 {
			finalJSON = msgJSON
		}
		if errMsg != "" {
			streamErr = errMsg
		}
	})
	if data, err := os.ReadFile(outPath); err == nil {
		if trimmed := strings.TrimSpace(string(data)); trimmed != "" {
			finalJSON = []byte(trimmed)
		}
	}
	if waitErr != nil && streamErr == "" {
		return finalJSON, rawLog, waitErr
	}
	if streamErr != "" {
		return finalJSON, rawLog, errors.New(streamErr)
	}
	return finalJSON, rawLog, nil
}

// GrokAdapter invokes `grok -p --output-format stream-json`.
type GrokAdapter struct{ Binary string }

func NewGrokAdapter() *GrokAdapter  { return &GrokAdapter{Binary: "grok"} }
func (a *GrokAdapter) Name() string { return "grok" }

func (a *GrokAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	bin := a.Binary
	if bin == "" {
		bin = "grok"
	}
	args := []string{
		"-p", BuildPrompt(req),
		"--output-format", "stream-json",
	}
	if NeedsStructuredSchema(req) {
		args = append(args, "--json-schema", SchemaForRequest(req))
	}
	if req.ResumeSessionID != "" {
		args = append(args, "-r", req.ResumeSessionID)
	} else if req.SessionID != "" {
		args = append(args, "-s", req.SessionID)
	}
	if !req.KeepSession && req.ResumeSessionID == "" {
		args = append(args, "--no-memory")
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.WorkDir != "" {
		args = append(args, "--cwd", req.WorkDir)
	}
	if flags, ok := grokPermFlags[req.EffectivePermission()]; ok {
		args = append(args, flags...)
	}
	// Note: Grok CLI rejects `--add-dir` in headless mode ("additionalDirectories is not supported:
	// a session works only in its cwd"), while still reading absolute file paths outside cwd.

	var seenSID string
	defer func() {
		if req.KeepSession || req.ResumeSessionID != "" {
			return
		}
		sid := seenSID
		if sid == "" {
			sid = req.SessionID
		}
		if sid != "" {
			cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = exec.CommandContext(cctx, bin, "sessions", "delete", sid).Run()
		}
	}()

	out, rawLog, err := runStreamJSONCLI(ctx, bin, args, req, onStep, func(sid string) {
		seenSID = sid
		if req.OnSessionID != nil {
			req.OnSessionID(sid)
		}
	})
	if err == nil && seenSID == "" && req.OnSessionID != nil {
		if req.ResumeSessionID != "" {
			req.OnSessionID(req.ResumeSessionID)
		} else if req.SessionID != "" {
			req.OnSessionID(req.SessionID)
		}
	}
	return out, rawLog, err
}

// AgyAdapter invokes `agy -p --output-format stream-json`.
type AgyAdapter struct{ Binary string }

func NewAgyAdapter() *AgyAdapter   { return &AgyAdapter{Binary: "agy"} }
func (a *AgyAdapter) Name() string { return "agy" }

func (a *AgyAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	bin := a.Binary
	if bin == "" {
		bin = "agy"
	}
	args := []string{
		"-p", BuildPrompt(req),
		"--output-format", "stream-json",
		"--disable-slash-commands",
	}
	if NeedsStructuredSchema(req) {
		args = append(args, "--json-schema", SchemaForRequest(req))
	}
	if req.ResumeSessionID != "" {
		args = append(args, "-r", req.ResumeSessionID)
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if flags, ok := agyPermFlags[req.EffectivePermission()]; ok {
		args = append(args, flags...)
	}
	for _, dir := range effectiveAddDirs(req) {
		args = append(args, "--add-dir", dir)
	}

	var convID string
	defer func() {
		if !req.KeepSession && req.ResumeSessionID == "" && convID != "" {
			cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = exec.CommandContext(cctx, bin, "conversations", "clean", "--yes", convID).Run()
		}
	}()

	return runStreamJSONCLI(ctx, bin, args, req, onStep, func(sid string) {
		convID = sid
		if req.OnSessionID != nil {
			req.OnSessionID(sid)
		}
	})
}

func runStreamJSONCLI(ctx context.Context, bin string, args []string, req RunRequest, onStep func(StepEvent), onSessionID func(string)) ([]byte, string, error) {
	cmd := exec.Command(bin, args...)
	if req.WorkDir != "" {
		cmd.Dir = expandHomePath(req.WorkDir)
	}
	dropDir := ""
	if req.Drop != nil {
		dropDir = req.Drop.Dir
	}
	cmd.Env = buildProcessEnv(dropDir, "", RequestEnv(req)...)

	started := time.Now()
	var finalJSON []byte
	var streamErr string
	var permErr string
	var toolErr string

	rawLog, waitErr := StreamCommandPGID(ctx, cmd, func(line string) {
		if onSessionID != nil {
			if sid := extractSessionID([]byte(line)); sid != "" {
				onSessionID(sid)
			}
		}
		trimmed := strings.TrimSpace(line)
		lowerTrimmed := strings.ToLower(trimmed)
		if strings.HasPrefix(lowerTrimmed, "permission required:") || strings.HasPrefix(lowerTrimmed, "jetski: no output produced") {
			permErr = trimmed
		}
		step, resJSON, isResult, errMsg := parseCommonStreamLine([]byte(line))
		if step != "" && onStep != nil {
			onStep(StepEvent{At: time.Since(started), Text: step})
		}
		if isResult {
			if len(resJSON) > 0 {
				finalJSON = resJSON
			}
			if errMsg != "" {
				streamErr = errMsg
			}
		} else if errMsg != "" {
			toolErr = errMsg
		}
	})
	if len(finalJSON) == 0 {
		if fb := extractFallbackJSON(rawLog); len(fb) > 0 {
			finalJSON = fb
		}
	}
	if streamErr == "" && len(finalJSON) == 0 {
		if permErr != "" {
			streamErr = permErr
		} else if toolErr != "" {
			streamErr = toolErr
		}
	}
	if waitErr != nil && streamErr == "" {
		return finalJSON, rawLog, waitErr
	}
	if streamErr != "" {
		return finalJSON, rawLog, errors.New(streamErr)
	}
	return finalJSON, rawLog, nil
}

// effectiveAddDirs merges explicit DROP.md add_dirs with unique parent directories of
// dropped/materialized input files outside req.WorkDir so sandboxed CLIs can read them.
func effectiveAddDirs(req RunRequest) []string {
	seen := make(map[string]bool)
	workClean := ""
	if strings.TrimSpace(req.WorkDir) != "" {
		workClean = filepath.Clean(expandHomePath(req.WorkDir))
	}
	var out []string
	add := func(raw string) {
		p := strings.TrimSpace(raw)
		if p == "" {
			return
		}
		clean := filepath.Clean(expandHomePath(p))
		if clean == "" || clean == "." || seen[clean] {
			return
		}
		if workClean != "" && (clean == workClean || strings.HasPrefix(clean, workClean+string(filepath.Separator))) {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	if req.Drop != nil {
		for _, dir := range req.Drop.AddDirs {
			add(dir)
		}
	}
	for _, f := range req.Input.Files {
		if strings.TrimSpace(f) != "" {
			add(filepath.Dir(f))
		}
	}
	if strings.TrimSpace(req.InputFile) != "" {
		add(filepath.Dir(req.InputFile))
	}
	return out
}

func expandHomePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(trimmed, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

type agyStepUpdate struct {
	ConversationID string `json:"conversation_id"`
	State          string `json:"state"`
	StepType       string `json:"step_type"`
	ToolName       string `json:"tool_name"`
	ToolInfo       *struct {
		Name       string          `json:"name"`
		Parameters json.RawMessage `json:"parameters"`
		Error      *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"tool_info"`
}

type agyResultPayload struct {
	ConversationID string `json:"conversation_id"`
	Status         string `json:"status"`
	Response       string `json:"response"`
	Error          string `json:"error"`
	DeniedActions  []struct {
		Action      string `json:"action"`
		DisplayName string `json:"display_name"`
	} `json:"denied_actions"`
}

type commonStreamEvent struct {
	Type             string          `json:"type"`
	Event            string          `json:"event"`
	Subtype          string          `json:"subtype"`
	SessionID        string          `json:"session_id"`
	ConversationID   string          `json:"conversation_id"`
	ThreadID         string          `json:"thread_id"`
	IsError          bool            `json:"is_error"`
	Result           json.RawMessage `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	StepUpdate       *agyStepUpdate  `json:"step_update"`
	Message          *struct {
		Content []struct {
			Type  string          `json:"type"`
			Name  string          `json:"name"`
			Text  string          `json:"text"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
	ToolCall *struct {
		ShellToolCall *struct {
			Args *struct {
				Command     string `json:"command"`
				Description string `json:"description"`
			} `json:"args"`
			Result *struct {
				SpawnError *struct {
					Error string `json:"error"`
				} `json:"spawnError"`
			} `json:"result"`
		} `json:"shellToolCall"`
		Function *struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Args      json.RawMessage `json:"args"`
		} `json:"function"`
		MCPToolCall *struct {
			Args *struct {
				ToolName  string          `json:"toolName"`
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
				Params    json.RawMessage `json:"params"`
			} `json:"args"`
		} `json:"mcpToolCall"`
	} `json:"tool_call"`
}

func extractSessionID(line []byte) string {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" || trimmed[0] != '{' {
		return ""
	}
	var ev commonStreamEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return ""
	}
	if strings.TrimSpace(ev.SessionID) != "" {
		return strings.TrimSpace(ev.SessionID)
	}
	if strings.TrimSpace(ev.ConversationID) != "" {
		return strings.TrimSpace(ev.ConversationID)
	}
	if strings.TrimSpace(ev.ThreadID) != "" {
		return strings.TrimSpace(ev.ThreadID)
	}
	if ev.StepUpdate != nil && strings.TrimSpace(ev.StepUpdate.ConversationID) != "" {
		return strings.TrimSpace(ev.StepUpdate.ConversationID)
	}
	if ev.Event == "result" && len(ev.Result) > 0 && ev.Result[0] == '{' {
		var ar agyResultPayload
		if json.Unmarshal(ev.Result, &ar) == nil && strings.TrimSpace(ar.ConversationID) != "" {
			return strings.TrimSpace(ar.ConversationID)
		}
	}
	return ""
}

func parseCommonStreamLine(line []byte) (step string, resJSON []byte, isResult bool, errMsg string) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" || trimmed[0] != '{' {
		return "", nil, false, ""
	}
	var ev commonStreamEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return "", nil, false, ""
	}
	switch ev.Type {
	case "assistant":
		if ev.Message != nil {
			for _, blk := range ev.Message.Content {
				if blk.Type == "tool_use" && blk.Name != "" {
					return formatToolStepLabel(blk.Name, blk.Input), nil, false, ""
				}
			}
		}
	case "tool_call":
		if ev.ToolCall != nil {
			switch ev.Subtype {
			case "started":
				if sh := ev.ToolCall.ShellToolCall; sh != nil && sh.Args != nil {
					label := strings.TrimSpace(sh.Args.Description)
					if label == "" {
						label = strings.TrimSpace(sh.Args.Command)
					}
					if label != "" {
						return "执行 " + truncateStr(label, 48), nil, false, ""
					}
				}
				if fn := ev.ToolCall.Function; fn != nil && strings.TrimSpace(fn.Name) != "" {
					return formatToolStepLabel(fn.Name, fn.Arguments, fn.Args), nil, false, ""
				}
				if mc := ev.ToolCall.MCPToolCall; mc != nil && mc.Args != nil {
					name := strings.TrimSpace(mc.Args.ToolName)
					if name == "" {
						name = strings.TrimSpace(mc.Args.Name)
					}
					if name != "" {
						return formatToolStepLabel(name, mc.Args.Arguments, mc.Args.Params), nil, false, ""
					}
				}
			case "completed":
				if sh := ev.ToolCall.ShellToolCall; sh != nil && sh.Result != nil && sh.Result.SpawnError != nil {
					if e := strings.TrimSpace(sh.Result.SpawnError.Error); e != "" {
						return "", nil, false, e
					}
				}
			}
		}
	case "result":
		isResult = true
		var resStr string
		if len(ev.Result) > 0 {
			_ = json.Unmarshal(ev.Result, &resStr)
		}
		if len(ev.StructuredOutput) > 0 && string(ev.StructuredOutput) != "null" {
			resJSON = ev.StructuredOutput
		} else if strings.TrimSpace(resStr) != "" {
			resJSON = []byte(strings.TrimSpace(resStr))
		}
		if ev.IsError {
			errMsg = strings.TrimSpace(resStr)
			if errMsg == "" {
				errMsg = "agent returned error"
			}
		}
	case "":
		switch ev.Event {
		case "step_update":
			if su := ev.StepUpdate; su != nil && su.StepType == "tool" {
				if su.State == "ACTIVE" {
					name := strings.TrimSpace(su.ToolName)
					var params json.RawMessage
					if su.ToolInfo != nil {
						if name == "" {
							name = strings.TrimSpace(su.ToolInfo.Name)
						}
						params = su.ToolInfo.Parameters
					}
					if name != "" {
						return formatToolStepLabel(name, params), nil, false, ""
					}
				} else if su.State == "ERROR" && su.ToolInfo != nil && su.ToolInfo.Error != nil {
					if e := strings.TrimSpace(su.ToolInfo.Error.Message); e != "" {
						return "", nil, false, e
					}
				}
			}
		case "result":
			isResult = true
			if len(ev.Result) > 0 && ev.Result[0] == '{' {
				var ar agyResultPayload
				if json.Unmarshal(ev.Result, &ar) == nil {
					if strings.TrimSpace(ar.Response) != "" {
						resJSON = []byte(strings.TrimSpace(ar.Response))
					}
					if len(resJSON) == 0 && len(ar.DeniedActions) > 0 {
						names := make([]string, 0, len(ar.DeniedActions))
						for _, da := range ar.DeniedActions {
							lbl := strings.TrimSpace(da.DisplayName)
							if lbl == "" {
								lbl = strings.TrimSpace(da.Action)
							}
							if lbl != "" {
								names = append(names, lbl)
							}
						}
						if len(names) > 0 {
							errMsg = fmt.Sprintf("agy 无头模式权限被拒 (%s)", strings.Join(names, ", "))
						} else {
							errMsg = "agy 无头模式权限被拒"
						}
					} else if strings.TrimSpace(ar.Error) != "" {
						errMsg = strings.TrimSpace(ar.Error)
					} else if st := strings.TrimSpace(ar.Status); st != "" && st != "SUCCESS" {
						errMsg = "agy status: " + st
					}
				}
			}
		}
	}
	return "", resJSON, isResult, errMsg
}

func normalizeShortToolName(name string) string {
	s := strings.TrimSpace(name)
	if strings.HasPrefix(s, "mcp__") {
		if idx := strings.LastIndex(s, "__"); idx >= 0 && idx+2 < len(s) {
			s = s[idx+2:]
		}
	}
	return s
}

func decodeJSONObject(raw json.RawMessage) map[string]any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var obj map[string]any
	if trimmed[0] == '{' {
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			return obj
		}
	}
	if trimmed[0] == '"' {
		var inner string
		if json.Unmarshal([]byte(trimmed), &inner) == nil {
			innerTrimmed := strings.TrimSpace(inner)
			if strings.HasPrefix(innerTrimmed, "{") && json.Unmarshal([]byte(innerTrimmed), &obj) == nil {
				return obj
			}
		}
	}
	return nil
}

func anyToJSONObject(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case string:
		trimmed := strings.TrimSpace(x)
		if strings.HasPrefix(trimmed, "{") {
			var obj map[string]any
			if json.Unmarshal([]byte(trimmed), &obj) == nil {
				return obj
			}
		}
	}
	return nil
}

func formatToolStepLabel(name string, rawArgs ...json.RawMessage) string {
	tool := normalizeShortToolName(name)
	var top map[string]any
	for _, r := range rawArgs {
		if obj := decodeJSONObject(r); len(obj) > 0 {
			top = obj
			break
		}
	}

	var nested map[string]any
	if top != nil {
		for _, k := range []string{"arguments", "args", "params", "input"} {
			if sub := anyToJSONObject(top[k]); len(sub) > 0 {
				nested = sub
				break
			}
		}
	}

	lookupStr := func(keys ...string) string {
		for _, k := range keys {
			for _, m := range []map[string]any{nested, top} {
				if m == nil {
					continue
				}
				if v, ok := m[k]; ok && v != nil {
					if s, ok := v.(string); ok {
						if tr := strings.TrimSpace(s); tr != "" {
							return tr
						}
					} else if f, ok := v.(float64); ok {
						return fmt.Sprintf("%.0f", f)
					}
				}
			}
		}
		return ""
	}

	if tool == "use_tool" || tool == "call_tool" || tool == "mcp_tool" || tool == "call_mcp_tool" {
		if inner := lookupStr("tool_name", "toolName", "ToolName", "name", "tool", "method"); inner != "" {
			tool = normalizeShortToolName(inner)
		}
	}

	if tool == "search_tool" {
		if q := lookupStr("query", "q", "keyword"); q != "" {
			return "检索工具 " + truncateStr(q, 36)
		}
		return "检索工具"
	}

	hintKeys := []string{"cluster", "env", "tag", "level", "logLevel", "status", "errNo", "query", "pattern", "path", "file_path", "Path", "command", "CommandLine", "url", "service"}
	hints := make([]string, 0, 2)
	seenHint := make(map[string]bool, 2)
	for _, k := range hintKeys {
		val := lookupStr(k)
		if val == "" {
			continue
		}
		if k == "path" || k == "file_path" || k == "Path" {
			val = filepath.Base(val)
		}
		val = truncateStr(val, 20)
		if !seenHint[val] {
			seenHint[val] = true
			hints = append(hints, val)
			if len(hints) >= 2 {
				break
			}
		}
	}

	if len(hints) == 0 {
		return "调用 " + tool
	}
	return truncateStr("调用 "+tool+" · "+strings.Join(hints, " · "), 56)
}

type codexStreamEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Text    string `json:"text"`
	} `json:"item"`
}

func parseCodexLine(line []byte) (step string, msgJSON []byte, errMsg string) {
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" || trimmed[0] != '{' {
		return "", nil, ""
	}
	var ev codexStreamEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		return "", nil, ""
	}
	switch ev.Type {
	case "error", "turn.failed":
		if ev.Message != "" {
			return "", nil, ev.Message
		}
		if ev.Error != nil && ev.Error.Message != "" {
			return "", nil, ev.Error.Message
		}
		return "", nil, "codex execution failed"
	case "item.started", "item.completed":
		if ev.Item == nil {
			return "", nil, ""
		}
		if ev.Item.Type == "command_execution" && ev.Type == "item.started" && ev.Item.Command != "" {
			return "执行 " + truncateStr(ev.Item.Command, 44), nil, ""
		}
		if ev.Item.Type == "agent_message" {
			t := strings.TrimSpace(ev.Item.Text)
			if strings.HasPrefix(t, "{") {
				return "", []byte(t), ""
			}
		}
	}
	return "", nil, ""
}

func extractFallbackJSON(rawLog string) []byte {
	lines := strings.Split(rawLog, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
			continue
		}
		var p rawAgentPayload
		if err := json.Unmarshal([]byte(trimmed), &p); err == nil && strings.TrimSpace(coerceJSONString(p.Headline)) != "" {
			return []byte(trimmed)
		}
	}
	return nil
}
