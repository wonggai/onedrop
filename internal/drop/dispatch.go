package drop

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultDispatchMD is the built-in universal Smart Dispatch & orchestration specification.
// It contains zero business-specific node names and serves both as the active baseline when
// ~/.onedrop/DISPATCH.md is unconfigured and as the starter template on first edit.
const DefaultDispatchMD = `---
# OneDrop 智能调度编排配置（~/.onedrop/DISPATCH.md）
# 保存即热生效；删除或点击「恢复默认」即回到内置通用调度策略。
manual_only: []        # 禁自动触发的节点 ID（仅允许手动点 ▶ 或卡片按钮触发）
confirm_only: []       # 必弹预览确认的节点 ID（即使全局是 auto，命中也先确认再跑）
flows: {}              # 可选命名多阶段组合流（支持 match 正则 <1ms 直达，也供 AI 按意图调用）
# 示例：
# flows:
#   doc-then-metrics:
#     title: 先读文档再查数据
#     match: "先.*总结.*再.*(埋点|数据)"
#     stages:
#       - [node-a]
#       - [node-b]
---

## Dispatch Rules

1. **单意图精准匹配**：输入属于单一明确任务时，优先选最契合的 1 个节点（已通过 ` + "`after:`" + ` 静态串联的下游节点会自动接续，无需重复列出）。
2. **多意图并行与分阶段串行**：
   - 输入同时包含多个互不依赖的独立检查诉求时，放在同一阶段并行（` + "`stages: [[\"node-a\", \"node-b\"]]`" + `）；
   - 输入存在先后依赖（如“先提炼/排查 A，再基于结果执行 B”）时，编排为多阶段串行（` + "`stages: [[\"node-a\"], [\"node-b\"]]`" + `），上一阶段产出自动传入下一阶段，并按需在 ` + "`hints`" + ` 中写明各节点本轮侧重点。
3. **写操作防误触**：当用户意图不够明确，但候选节点涉及发版、推送远端、批量修改代码或数据等写操作时，将 ` + "`confirm`" + ` 设为 ` + "`true`" + ` 先弹预览卡片确认。
`

// DispatchFlow defines a reusable multi-stage parallel/serial orchestration flow in DISPATCH.md.
type DispatchFlow struct {
	ID          string            `yaml:"-"`
	Title       string            `yaml:"title,omitempty"`
	Description string            `yaml:"description,omitempty"`
	Match       string            `yaml:"match,omitempty"`
	URLRegex    string            `yaml:"url_regex,omitempty"`
	Confirm     bool              `yaml:"confirm,omitempty"`
	Stages      [][]string        `yaml:"stages"`
	Hints       map[string]string `yaml:"hints,omitempty"`

	compiledMatch *regexp.Regexp
	compiledURL   *regexp.Regexp
}

// DispatchSpec holds parsed guardrails, named orchestration flows, and natural-language routing
// rules loaded from ~/.onedrop/DISPATCH.md (or DefaultDispatchMD when unconfigured).
type DispatchSpec struct {
	ManualOnly  []string                `yaml:"manual_only,omitempty"`
	ConfirmOnly []string                `yaml:"confirm_only,omitempty"`
	Flows       map[string]DispatchFlow `yaml:"flows,omitempty"`

	RulesBody  string `yaml:"-"`
	DefaultMD  string `yaml:"-"`
	IsCustom   bool   `yaml:"-"`
	ParseError string `yaml:"-"`

	manualSet  map[string]bool
	confirmSet map[string]bool
}

// DefaultDispatchSpec returns the compiled built-in universal DispatchSpec.
func DefaultDispatchSpec() *DispatchSpec {
	spec, err := parseDispatchBytesInternal([]byte(DefaultDispatchMD), false)
	if err != nil {
		return &DispatchSpec{
			RulesBody:  DefaultDispatchMD,
			DefaultMD:  DefaultDispatchMD,
			manualSet:  map[string]bool{},
			confirmSet: map[string]bool{},
		}
	}
	return spec
}

// DispatchFilePath returns ~/.onedrop/DISPATCH.md derived from dropsDir.
func DispatchFilePath(dropsDir string) string {
	if strings.TrimSpace(dropsDir) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(dropsDir), "DISPATCH.md")
}

// LoadDispatchFile loads ~/.onedrop/DISPATCH.md if present; missing or empty files fall back
// silently to DefaultDispatchSpec(), while malformed files fall back cleanly with ParseError set.
func LoadDispatchFile(path string) *DispatchSpec {
	if strings.TrimSpace(path) == "" {
		return DefaultDispatchSpec()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return DefaultDispatchSpec()
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return DefaultDispatchSpec()
	}
	spec, parseErr := ParseDispatchBytes(data)
	if parseErr != nil {
		fallback := DefaultDispatchSpec()
		fallback.ParseError = parseErr.Error()
		return fallback
	}
	return spec
}

// EnsureDispatchFile materializes DefaultDispatchMD on disk when path does not exist or is empty.
func EnsureDispatchFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("dispatch path is empty")
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Size() > 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(DefaultDispatchMD), 0o644)
}

// ResetDispatchFile backs up any existing custom DISPATCH.md to DISPATCH.md.bak and removes path
// so OneDrop returns to the built-in universal DefaultDispatchMD.
func ResetDispatchFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if data, err := os.ReadFile(path); err == nil && len(bytes.TrimSpace(data)) > 0 {
		_ = os.WriteFile(path+".bak", data, 0o644)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ParseDispatchBytes parses raw DISPATCH.md bytes (supporting optional YAML frontmatter + Markdown body,
// or pure Markdown without frontmatter).
func ParseDispatchBytes(data []byte) (*DispatchSpec, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return DefaultDispatchSpec(), nil
	}
	return parseDispatchBytesInternal(data, true)
}

func parseDispatchBytesInternal(data []byte, isCustom bool) (*DispatchSpec, error) {
	norm := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	trimmed := bytes.TrimSpace(norm)

	var spec DispatchSpec
	var body string
	if bytes.HasPrefix(trimmed, []byte("---\n")) || bytes.Equal(trimmed, []byte("---")) {
		fm, mdBody, err := splitFrontmatter(trimmed)
		if err != nil {
			return nil, fmt.Errorf("DISPATCH.md frontmatter error: %w", err)
		}
		if err := yaml.Unmarshal(fm, &spec); err != nil {
			return nil, fmt.Errorf("DISPATCH.md invalid YAML: %w", err)
		}
		body = strings.TrimSpace(mdBody)
	} else {
		body = string(trimmed)
	}

	spec.IsCustom = isCustom
	spec.DefaultMD = extractMarkdownBody(DefaultDispatchMD)
	spec.RulesBody = body
	spec.manualSet = make(map[string]bool, len(spec.ManualOnly))
	spec.confirmSet = make(map[string]bool, len(spec.ConfirmOnly))

	cleanManual := make([]string, 0, len(spec.ManualOnly))
	for _, rawID := range spec.ManualOnly {
		id := strings.TrimSpace(rawID)
		if id != "" && !spec.manualSet[id] {
			spec.manualSet[id] = true
			cleanManual = append(cleanManual, id)
		}
	}
	spec.ManualOnly = cleanManual

	cleanConfirm := make([]string, 0, len(spec.ConfirmOnly))
	for _, rawID := range spec.ConfirmOnly {
		id := strings.TrimSpace(rawID)
		if id != "" && !spec.confirmSet[id] {
			spec.confirmSet[id] = true
			cleanConfirm = append(cleanConfirm, id)
		}
	}
	spec.ConfirmOnly = cleanConfirm

	if len(spec.Flows) > 0 {
		normFlows := make(map[string]DispatchFlow, len(spec.Flows))
		for rawKey, fl := range spec.Flows {
			fid := strings.TrimSpace(rawKey)
			if fid == "" {
				return nil, fmt.Errorf("DISPATCH.md flows key cannot be empty")
			}
			fl.ID = fid
			fl.Title = strings.TrimSpace(fl.Title)
			if fl.Title == "" {
				fl.Title = fid
			}
			fl.Description = strings.TrimSpace(fl.Description)
			cleanStages := NormalizeStages(fl.Stages)
			if len(cleanStages) == 0 {
				return nil, fmt.Errorf("DISPATCH.md flows.%s requires non-empty stages", fid)
			}
			fl.Stages = cleanStages
			if m := strings.TrimSpace(fl.Match); m != "" {
				re, err := regexp.Compile(m)
				if err != nil {
					return nil, fmt.Errorf("DISPATCH.md flows.%s invalid match regex %q: %w", fid, m, err)
				}
				fl.compiledMatch = re
			}
			if u := strings.TrimSpace(fl.URLRegex); u != "" {
				re, err := regexp.Compile(u)
				if err != nil {
					return nil, fmt.Errorf("DISPATCH.md flows.%s invalid url_regex %q: %w", fid, u, err)
				}
				fl.compiledURL = re
			}
			normFlows[fid] = fl
		}
		spec.Flows = normFlows
	}
	return &spec, nil
}

func extractMarkdownBody(raw string) string {
	_, body, err := splitFrontmatter([]byte(raw))
	if err != nil {
		return strings.TrimSpace(raw)
	}
	return strings.TrimSpace(body)
}

// IsManualOnly reports whether dropID is excluded from automatic routing and AI dispatch.
func (s *DispatchSpec) IsManualOnly(dropID string) bool {
	if s == nil {
		return false
	}
	return s.manualSet[strings.TrimSpace(dropID)]
}

// IsConfirmOnly reports whether dropID must pause on confirmation preview before running.
func (s *DispatchSpec) IsConfirmOnly(dropID string) bool {
	if s == nil {
		return false
	}
	return s.confirmSet[strings.TrimSpace(dropID)]
}

// RequiresConfirm reports whether any node in ids is listed in confirm_only.
func (s *DispatchSpec) RequiresConfirm(ids []string) bool {
	if s == nil || len(s.confirmSet) == 0 {
		return false
	}
	for _, id := range ids {
		if s.confirmSet[strings.TrimSpace(id)] {
			return true
		}
	}
	return false
}

// MatchFlow evaluates deterministic regex triggers on named flows in <1ms.
// Returns the matched flow only when all its stage node IDs exist and are enabled.
func (s *DispatchSpec) MatchFlow(drops []*Drop, input DropInput) *DispatchFlow {
	if s == nil || len(s.Flows) == 0 {
		return nil
	}
	enabled := make(map[string]bool, len(drops))
	for _, d := range drops {
		if d != nil && d.IsEnabled() {
			enabled[d.ID] = true
		}
	}
	sample := input.Text
	if sample == "" && len(input.Files) > 0 && input.Kind == KindFile {
		sample = readSmallTextSample(input.Files[0], 8192)
	}
	keys := make([]string, 0, len(s.Flows))
	for k := range s.Flows {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		fl := s.Flows[k]
		if fl.compiledMatch == nil && fl.compiledURL == nil {
			continue
		}
		if fl.compiledURL != nil {
			if input.Kind != KindURL && !strings.Contains(sample, "http") {
				continue
			}
			if !fl.compiledURL.MatchString(sample) {
				continue
			}
		}
		if fl.compiledMatch != nil {
			if sample == "" || !fl.compiledMatch.MatchString(sample) {
				continue
			}
		}
		allValid := true
		for _, id := range FlatStageIDs(fl.Stages) {
			if !enabled[id] || s.IsManualOnly(id) {
				allValid = false
				break
			}
		}
		if allValid {
			matched := fl
			return &matched
		}
	}
	return nil
}

// FormatFlowsForPrompt renders user-defined flows concisely for Smart Dispatch prompt injection.
func (s *DispatchSpec) FormatFlowsForPrompt() string {
	if s == nil || len(s.Flows) == 0 {
		return ""
	}
	keys := make([]string, 0, len(s.Flows))
	for k := range s.Flows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fl := s.Flows[k]
		var stageParts []string
		for _, st := range fl.Stages {
			stageParts = append(stageParts, "["+strings.Join(st, ", ")+"]")
		}
		fmt.Fprintf(&b, "- flow: %s | title: %s | stages: [%s]", fl.ID, fl.Title, strings.Join(stageParts, " -> "))
		if fl.Confirm {
			b.WriteString(" | confirm: true")
		}
		if fl.Description != "" {
			fmt.Fprintf(&b, " | desc: %s", fl.Description)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

// StatusSummary returns a concise 1-line Chinese label for Settings UI display.
func (s *DispatchSpec) StatusSummary() string {
	if s == nil {
		return "内置通用规则生效中"
	}
	if s.ParseError != "" {
		return "DISPATCH.md 格式有误，已回退默认规则"
	}
	if !s.IsCustom {
		return "内置通用规则生效中（未自定义 DISPATCH.md）"
	}
	var tags []string
	if len(s.Flows) > 0 {
		tags = append(tags, fmt.Sprintf("%d 条组合流", len(s.Flows)))
	}
	if len(s.ConfirmOnly) > 0 {
		tags = append(tags, fmt.Sprintf("%d 个必确认", len(s.ConfirmOnly)))
	}
	if len(s.ManualOnly) > 0 {
		tags = append(tags, fmt.Sprintf("%d 个禁自动", len(s.ManualOnly)))
	}
	if len(tags) == 0 {
		return "自定义规则生效中（~/.onedrop/DISPATCH.md）"
	}
	return "自定义规则生效中 · " + strings.Join(tags, " · ")
}

// NormalizeStages trims, deduplicates, and drops empty stages while preserving first-seen stage placement.
func NormalizeStages(raw [][]string) [][]string {
	seen := make(map[string]bool)
	var out [][]string
	for _, stage := range raw {
		var cleanStage []string
		for _, id := range stage {
			cid := strings.TrimSpace(id)
			if cid != "" && !seen[cid] {
				seen[cid] = true
				cleanStage = append(cleanStage, cid)
			}
		}
		if len(cleanStage) > 0 {
			out = append(out, cleanStage)
		}
	}
	return out
}

// FlatStageIDs flattens staged node IDs in execution order without duplicates.
func FlatStageIDs(stages [][]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, st := range stages {
		for _, id := range st {
			cid := strings.TrimSpace(id)
			if cid != "" && !seen[cid] {
				seen[cid] = true
				out = append(out, cid)
			}
		}
	}
	return out
}
