package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"onedrop/internal/runner"
)

// WindowPos remembers a floating window's top-left screen coordinates across restarts.
type WindowPos struct {
	X int `yaml:"x"`
	Y int `yaml:"y"`
}

// Smart Dispatch execution modes (independent of individual nodes' DROP.md config).
const (
	DispatchModeAuto    = "auto"    // 分析后自动执行（默认）
	DispatchModeConfirm = "confirm" // 分析后确认再执行（防误判，支持纠错）
	DispatchModeOff     = "off"     // 仅按节点规则精确匹配

	ThemeModeMono   = "mono"   // 静谧黑曜
	ThemeModePlasma = "plasma" // 等离子星环（默认）
)

// NormalizeTheme normalizes raw theme names into mono | plasma.
func NormalizeTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ThemeModePlasma, "v18", "amber", "color":
		return ThemeModePlasma
	case ThemeModeMono, "obsidian", "v19", "v20", "v21":
		return ThemeModeMono
	default:
		return ""
	}
}

// NormalizeDispatchMode normalizes raw config values into auto | confirm | off.
func NormalizeDispatchMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DispatchModeConfirm:
		return DispatchModeConfirm
	case DispatchModeOff:
		return DispatchModeOff
	case DispatchModeAuto:
		return DispatchModeAuto
	default:
		return ""
	}
}

// UserConfig persists OneDrop preferences to ~/.onedrop/config.yaml.
// DecisionAgent / DecisionModel / DispatchMode configure Smart Dispatch (independent of
// individual nodes' own DROP.md engine/model configuration).
type UserConfig struct {
	DecisionAgent     string                           `yaml:"decision_agent,omitempty"`
	DecisionModel     string                           `yaml:"decision_model,omitempty"`
	DispatchMode      string                           `yaml:"dispatch_mode,omitempty"` // auto (default) | confirm | off
	DecisionAuto      *bool                            `yaml:"decision_auto,omitempty"` // legacy compat
	DefaultAgent      string                           `yaml:"default_agent,omitempty"`
	Model             string                           `yaml:"model,omitempty"`
	DefaultPermission string                           `yaml:"default_permission,omitempty"` // readonly | controlled | full
	Engines           map[string]runner.EngineDefaults `yaml:"engines,omitempty"`            // per-engine default model & permission
	Vars              map[string]string                `yaml:"vars,omitempty"`               // global user variables ({{vars.k}} / ONEDROP_VAR_K)
	DefaultCWD        string                           `yaml:"default_cwd,omitempty"`        // fallback agent launch directory (default ~/.onedrop/workspace)
	TerminalApp       string                           `yaml:"terminal_app,omitempty"`       // custom macOS terminal app or path (empty -> Terminal.app)
	KeepSession       bool                             `yaml:"keep_session,omitempty"`       // default false: zero-trace external CLI
	SentinelsPaused   bool                             `yaml:"sentinels_paused,omitempty"`
	ReducedMotion     bool                             `yaml:"reduced_motion,omitempty"`
	Theme             string                           `yaml:"theme,omitempty"`         // plasma (default 等离子星环) | mono (静谧黑曜)
	SoundEnabled      *bool                            `yaml:"sound_enabled,omitempty"` // default true (星环连击 black-hole SFX)
	DockPos           *WindowPos                       `yaml:"dock_pos,omitempty"`
	BoardPos          *WindowPos                       `yaml:"board_pos,omitempty"`
}

// EffectiveTheme returns the normalized UI theme ("plasma" | "mono"), defaulting to ThemeModePlasma.
func (u UserConfig) EffectiveTheme() string {
	if th := NormalizeTheme(u.Theme); th != "" {
		return th
	}
	return ThemeModePlasma
}

// EffectiveSoundEnabled reports whether black-hole spatial SFX are enabled (default true).
func (u UserConfig) EffectiveSoundEnabled() bool {
	if u.SoundEnabled != nil {
		return *u.SoundEnabled
	}
	return true
}

// EffectiveDispatchMode returns the active Smart Dispatch mode, honoring legacy decision_auto.
func (u UserConfig) EffectiveDispatchMode() string {
	if m := NormalizeDispatchMode(u.DispatchMode); m != "" {
		return m
	}
	if u.DecisionAuto != nil && !*u.DecisionAuto {
		return DispatchModeOff
	}
	return DispatchModeAuto
}

// EffectiveDecisionAuto reports whether Smart Dispatch is enabled (auto or confirm).
func (u UserConfig) EffectiveDecisionAuto() bool {
	return u.EffectiveDispatchMode() != DispatchModeOff
}

// RunOptions converts UserConfig into runner.RunOptions.
func (u UserConfig) RunOptions() runner.RunOptions {
	agent := u.DefaultAgent
	if canon, ok := runner.ParseAgentID(agent); ok {
		agent = canon
	} else {
		agent = runner.DefaultAgentID
	}
	decAgent := u.DecisionAgent
	if canon, ok := runner.ParseAgentID(decAgent); ok {
		decAgent = canon
	} else {
		decAgent = agent
	}
	decModel := strings.TrimSpace(u.DecisionModel)
	if decModel == "" && u.DecisionAgent == "" {
		decModel = strings.TrimSpace(u.Model)
	}
	return runner.RunOptions{
		DecisionAgent:     decAgent,
		DecisionModel:     decModel,
		DefaultAgent:      agent,
		Model:             strings.TrimSpace(u.Model),
		DefaultPermission: strings.ToLower(strings.TrimSpace(u.DefaultPermission)),
		Engines:           normalizeEngineDefaultsMap(u.Engines),
		Vars:              cloneVarsMap(u.Vars),
		DefaultWorkDir:    strings.TrimSpace(u.DefaultCWD),
		KeepSession:       u.KeepSession,
	}
}

func normalizeEngineDefaultsMap(in map[string]runner.EngineDefaults) map[string]runner.EngineDefaults {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]runner.EngineDefaults, len(in))
	for rawKey, val := range in {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if canon, ok := runner.ParseAgentID(key); ok {
			key = canon
		}
		if key == "" {
			continue
		}
		val.Model = strings.TrimSpace(val.Model)
		val.Permission = strings.ToLower(strings.TrimSpace(val.Permission))
		if val.Model == "" && val.Permission == "" {
			continue
		}
		out[key] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneVarsMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		ck := strings.TrimSpace(k)
		if ck != "" {
			out[ck] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// LoadUserConfig loads ~/.onedrop/config.yaml, falling back to safe defaults.
func LoadUserConfig(path string) UserConfig {
	autoTrue := true
	soundTrue := true
	cfg := UserConfig{
		DecisionAgent: runner.DefaultAgentID,
		DecisionAuto:  &autoTrue,
		DefaultAgent:  runner.DefaultAgentID,
		Theme:         ThemeModePlasma,
		SoundEnabled:  &soundTrue,
	}
	if strings.TrimSpace(path) == "" {
		return cfg
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	var raw UserConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return cfg
	}
	if canon, ok := runner.ParseAgentID(raw.DefaultAgent); ok {
		cfg.DefaultAgent = canon
	}
	if canon, ok := runner.ParseAgentID(raw.DecisionAgent); ok {
		cfg.DecisionAgent = canon
	} else {
		cfg.DecisionAgent = cfg.DefaultAgent
	}
	cfg.Model = strings.TrimSpace(raw.Model)
	cfg.DefaultPermission = strings.ToLower(strings.TrimSpace(raw.DefaultPermission))
	cfg.Engines = normalizeEngineDefaultsMap(raw.Engines)
	cfg.Vars = cloneVarsMap(raw.Vars)
	cfg.DefaultCWD = strings.TrimSpace(raw.DefaultCWD)
	cfg.TerminalApp = strings.TrimSpace(raw.TerminalApp)
	cfg.DecisionModel = strings.TrimSpace(raw.DecisionModel)
	if cfg.DecisionModel == "" && raw.DecisionAgent == "" {
		cfg.DecisionModel = cfg.Model
	}
	if m := NormalizeDispatchMode(raw.DispatchMode); m != "" {
		cfg.DispatchMode = m
	}
	if raw.DecisionAuto != nil {
		v := *raw.DecisionAuto
		cfg.DecisionAuto = &v
	}
	cfg.KeepSession = raw.KeepSession
	cfg.SentinelsPaused = raw.SentinelsPaused
	cfg.ReducedMotion = raw.ReducedMotion
	if th := NormalizeTheme(raw.Theme); th != "" {
		cfg.Theme = th
	}
	if raw.SoundEnabled != nil {
		v := *raw.SoundEnabled
		cfg.SoundEnabled = &v
	}
	if raw.DockPos != nil {
		p := *raw.DockPos
		cfg.DockPos = &p
	}
	if raw.BoardPos != nil {
		p := *raw.BoardPos
		cfg.BoardPos = &p
	}
	return cfg
}

// SaveUserConfig persists cfg to ~/.onedrop/config.yaml.
func SaveUserConfig(path string, cfg UserConfig) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	header := "# OneDrop configuration (default zero-trace external CLI; local logs in ~/.onedrop/logs/)\n"
	return os.WriteFile(path, append([]byte(header), data...), 0o644)
}

// StickyLine is one copyable, checkable bullet inside a pinned desktop glass sticky note.
type StickyLine struct {
	Text    string `json:"text"`
	Checked bool   `json:"checked,omitempty"`
}

// StickyNote represents a persistent, independent Liquid Glass sticky panel pinned to the desktop.
type StickyNote struct {
	ID              string                  `json:"id"`
	DropID          string                  `json:"drop_id"`
	Title           string                  `json:"title"`
	Metric          string                  `json:"metric,omitempty"`
	Headline        string                  `json:"headline"`
	Lines           []StickyLine            `json:"lines,omitempty"`
	Content         string                  `json:"content,omitempty"`
	OutputFiles     []string                `json:"output_files,omitempty"`
	LogPath         string                  `json:"log_path,omitempty"`
	EngineBadge     string                  `json:"engine_badge,omitempty"`
	CardPreset      string                  `json:"card_preset,omitempty"` // auto | dashboard | reply | briefing | diff | alert | mini
	Size            string                  `json:"size,omitempty"`        // mini | compact | wide | board
	Tier            string                  `json:"tier,omitempty"`        // peek | standard | wide
	AllowedTiers    []string                `json:"allowed_tiers,omitempty"`
	PeekBlocks      []string                `json:"peek_blocks,omitempty"`
	Expanded        bool                    `json:"expanded,omitempty"`   // false -> peek card; true -> standard/wide detail card
	Position        string                  `json:"position,omitempty"`   // top-right | bottom-right | top-left | bottom-left | right-center | remember
	ActiveTab       string                  `json:"active_tab,omitempty"` // summary | detail
	Passed          bool                    `json:"passed"`               // false -> crimson accent alert panel
	Status          string                  `json:"status,omitempty"`     // pass | warn | fail (3-state semantic verdict)
	Checks          []runner.CheckResult    `json:"checks,omitempty"`     // read-only auto-evaluated checks (✓ / ✗)
	Blocks          []runner.CardBlock      `json:"blocks,omitempty"`     // 12 structured native Metal card blocks
	Links           []runner.ArtifactLink   `json:"links,omitempty"`
	Suggestions     []runner.NextSuggestion `json:"suggestions,omitempty"`  // post-run next-step node suggestions
	SessionMode     string                  `json:"session_mode,omitempty"` // ephemeral | keep | continue
	SessionID       string                  `json:"session_id,omitempty"`
	SessionTurn     int                     `json:"session_turn,omitempty"`
	Steps           []string                `json:"steps,omitempty"`
	Transcript      string                  `json:"transcript,omitempty"`
	ExternalKey     string                  `json:"external_key,omitempty"`
	CallerDropID    string                  `json:"caller_drop_id,omitempty"`
	RelayDepth      int                     `json:"relay_depth,omitempty"`
	Params          map[string]string       `json:"params,omitempty"`
	InputText       string                  `json:"input_text,omitempty"`
	InputFiles      []string                `json:"input_files,omitempty"`
	CWD             string                  `json:"cwd,omitempty"`
	InlineActions   map[string]string       `json:"inline_actions,omitempty"`
	ExpiresAt       time.Time               `json:"expires_at,omitempty"`
	DismissOnAction bool                    `json:"dismiss_on_action,omitempty"`
	X               int                     `json:"x,omitempty"`
	Y               int                     `json:"y,omitempty"`
	UserMoved       bool                    `json:"user_moved,omitempty"`
	CreatedAt       time.Time               `json:"created_at"`
	UpdatedAt       time.Time               `json:"updated_at,omitempty"`
}

// EffectiveStatus returns the normalized 3-state verdict ("pass" | "warn" | "fail") for a sticky note.
func (n *StickyNote) EffectiveStatus() string {
	if n == nil {
		return "pass"
	}
	switch strings.ToLower(strings.TrimSpace(n.Status)) {
	case "fail", "failed", "error":
		return "fail"
	case "warn", "warning":
		return "warn"
	case "pass":
		if !n.Passed {
			return "fail"
		}
		return "pass"
	}
	// Legacy notes written before Status existed: distinguish explicit failure from uninitialized struct literals.
	if !n.Passed && !n.UpdatedAt.IsZero() {
		return "fail"
	}
	return "pass"
}

// StickyDimensions returns the expanded native window width and height for a sticky size preset.
func StickyDimensions(size string) (int, int) {
	return StickyDimensionsFor(size, true)
}

// StickyDimensionsFor returns the medium (compact-landing) or expanded window dimensions for a sticky note.
func StickyDimensionsFor(size string, expanded bool) (int, int) {
	s := strings.ToLower(strings.TrimSpace(size))
	if !expanded {
		switch s {
		case "mini":
			return 260, 136
		case "wide", "board":
			return 344, 188
		default:
			return 328, 178
		}
	}
	switch s {
	case "mini":
		return 328, 232
	case "wide":
		return 480, 420
	case "board":
		return 580, 560
	default:
		return StickyWidth, StickyHeight
	}
}

// EffectiveAllowedTiers returns the ordered allowed density tiers for this sticky note.
func (n *StickyNote) EffectiveAllowedTiers() []string {
	if n == nil || len(n.AllowedTiers) == 0 {
		return []string{TierPeek, TierStandard, TierWide}
	}
	seen := make(map[string]bool, len(n.AllowedTiers))
	out := make([]string, 0, len(n.AllowedTiers))
	for _, raw := range n.AllowedTiers {
		t := strings.ToLower(strings.TrimSpace(raw))
		switch t {
		case TierPeek, TierStandard, TierWide:
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 {
		return []string{TierPeek, TierStandard, TierWide}
	}
	return out
}

// EffectiveTier returns the normalized active tier (peek | standard | wide) constrained to AllowedTiers.
func (n *StickyNote) EffectiveTier() string {
	if n == nil {
		return TierPeek
	}
	allowed := n.EffectiveAllowedTiers()
	t := strings.ToLower(strings.TrimSpace(n.Tier))
	switch t {
	case TierPeek, TierStandard, TierWide:
		if t == TierPeek && n.Expanded {
			t = TierStandard
		}
	default:
		if n.Expanded {
			t = TierStandard
		} else {
			t = TierPeek
		}
	}
	for _, a := range allowed {
		if a == t {
			return t
		}
	}
	return allowed[0]
}

// StickyDimensionsForNote computes window dimensions tailored to note tier, size, and actual content density.
func StickyDimensionsForNote(note *StickyNote) (int, int) {
	if note == nil {
		return StickyDimensionsFor("compact", false)
	}
	hasQuote := strings.EqualFold(strings.TrimSpace(note.CardPreset), "quote")
	for _, b := range note.Blocks {
		if b.Type == "quote" {
			hasQuote = true
			break
		}
	}
	tier := note.EffectiveTier()
	size := strings.ToLower(strings.TrimSpace(note.Size))
	if tier == TierPeek {
		return StickyDimensionsFor(note.Size, false)
	}
	if tier == TierWide {
		if size == "board" {
			return StickyDimensionsFor("board", true)
		}
		h := 440
		w := 600
		if hasQuote {
			w = 672
			h = 524
		}
		if sugExtra := estimateSuggestionsWindowPadding(len(note.Suggestions)); sugExtra > 38 {
			extra := sugExtra - 38
			if extra > 120 {
				extra = 120
			}
			h += extra
		}
		return w, h
	}
	w, h := StickyDimensionsFor(note.Size, true)
	if hasQuote {
		if w < 404 {
			w = 404
		}
		if h < 496 {
			h = 496
		}
	}
	sugExtra := estimateSuggestionsWindowPadding(len(note.Suggestions))
	if sugExtra > 0 && h < 460 {
		maxExpanded := h + 72
		if maxExpanded > 460 {
			maxExpanded = 460
		}
		h = maxExpanded
	}
	if !hasQuote && len(note.Blocks) == 0 && len(note.Lines) <= 2 && len(note.Content) < 120 && len(note.Checks) == 0 && len(note.OutputFiles) == 0 {
		if minH := 232 + sugExtra; h > minH && note.ActiveTab != "detail" {
			return w, minH
		}
	}
	if len(note.Blocks) > 0 && note.ActiveTab != "detail" {
		est := 162 + estimateBlocksHeight(note.Blocks) + sugExtra
		if est < h {
			floorH := 248 + sugExtra
			if floorH > h {
				floorH = h
			}
			if est < floorH {
				est = floorH
			}
			h = est
		}
	}
	return w, h
}

func estimateBlocksHeight(blocks []runner.CardBlock) int {
	total := 0
	for _, b := range blocks {
		switch b.Type {
		case "metrics":
			rows := (len(b.Metrics) + 2) / 3
			if rows < 1 {
				rows = 1
			}
			total += 16 + rows*52
		case "bars":
			total += 22 + len(b.Bars)*24
		case "table":
			total += 32 + len(b.Rows)*26
		case "kv":
			total += 16 + len(b.Items)*24
		case "snippet":
			lines := strings.Count(b.Code, "\n") + 1
			if lines > 8 {
				lines = 8
			}
			total += 34 + lines*16
		case "links":
			total += 14 + len(b.Links)*28
		case "callout":
			total += 56
		case "timeline":
			total += 18 + len(b.Steps)*36
		case "checklist":
			total += 18 + len(b.Checklist)*26
		case "diff":
			lines := len(b.DiffLines)
			if lines > 8 {
				lines = 8
			}
			total += 34 + lines*17
		case "image":
			total += 160
		case "actions":
			total += 42
		case "markdown":
			total += 84
		case "quote":
			total += 310
		}
	}
	return total
}

// LoadStickies reads persisted desktop sticky notes from ~/.onedrop/stickies.json.
func LoadStickies(path string) []*StickyNote {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var notes []*StickyNote
	if err := json.Unmarshal(data, &notes); err != nil {
		return nil
	}
	return notes
}

// SaveStickies persists desktop sticky notes cleanly to ~/.onedrop/stickies.json.
func SaveStickies(path string, notes []*StickyNote) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(notes, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
