package drop

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Mode controls whether a drop runs as a fast transform or a strict verified workflow.
type Mode string

const (
	ModeQuick    Mode = "quick"
	ModeVerified Mode = "verified"
)

// OutputMode controls the default landing surface for a drop's result.
type OutputMode string

const (
	OutputCard   OutputMode = "card"
	OutputSticky OutputMode = "sticky"
	OutputCopy   OutputMode = "copy"
	OutputFile   OutputMode = "file"
)

// InputKind classifies a user drop or trigger payload.
type InputKind string

const (
	KindFile      InputKind = "file"
	KindImage     InputKind = "image"
	KindURL       InputKind = "url"
	KindText      InputKind = "text"
	KindClipboard InputKind = "clipboard"
	KindSentinel  InputKind = "sentinel"
)

// SessionMode controls whether an Agent CLI discards, keeps, or continues its external session.
type SessionMode string

const (
	SessionEphemeral SessionMode = "ephemeral" // default: zero external history; local OneDrop logs only
	SessionKeep      SessionMode = "keep"      // new session each run, retained in external CLI history
	SessionContinue  SessionMode = "continue"  // reuse the same external session ID across runs
)

// HistoryMode controls how many local OneDrop run logs (~/.onedrop/logs/) are retained per node.
type HistoryMode string

const (
	HistoryAll    HistoryMode = "all"    // default: retain run history logs
	HistoryLatest HistoryMode = "latest" // retain strictly the newest 1 run log for this node
)

// StickySpec controls how a desktop result sticky panel is sized, placed, tiered, and refreshed.
type StickySpec struct {
	DefaultTier      string   `yaml:"default_tier,omitempty"`       // peek | standard | wide | silent
	Tiers            []string `yaml:"tiers,omitempty"`              // allowed transitions: subset of [peek, standard, wide]
	BoardDefaultTier string   `yaml:"board_default_tier,omitempty"` // standard | wide (initial tier in Main Board Focus View)
	PeekBlocks       []string `yaml:"peek_blocks,omitempty"`        // explicit block types prioritized in Peek tier
	Size             string   `yaml:"size,omitempty"`               // mini | compact | wide | board
	ResultDisplay    string   `yaml:"result_display,omitempty"`     // legacy alias: medium | expanded | silent
	Position         string   `yaml:"position,omitempty"`           // top-right | bottom-right | top-left | bottom-left | right-center | remember
	DefaultTab       string   `yaml:"default_tab,omitempty"`        // summary | detail
	Replace          *bool    `yaml:"replace,omitempty"`            // nil -> true (refresh existing sticky for same drop)
	PinOnFail        *bool    `yaml:"pin_on_fail,omitempty"`        // nil -> true (pin failure panel so alerts are never missed)
}

// ActionSpec declares a pre-approved interactive action bound to a drop result card.
// AI output may trigger shell commands only by referencing declared action keys here.
type ActionSpec struct {
	Title        string `yaml:"title"`
	Kind         string `yaml:"kind,omitempty"`          // shell | rerun | run_drop | copy | copy_checked | copy_unchecked | open
	Command      string `yaml:"command,omitempty"`       // shell command; supports {{checked_items}}, {{unchecked_items}}, {{drop_id}}
	Drop         string `yaml:"drop,omitempty"`          // target drop ID when kind == run_drop
	Target       string `yaml:"target,omitempty"`        // path/URL/payload when kind == open or copy
	Tone         string `yaml:"tone,omitempty"`          // primary | ghost | danger
	Confirm      bool   `yaml:"confirm,omitempty"`       // prompt confirmation before shell execution
	ResumeCaller bool   `yaml:"resume_caller,omitempty"` // when true & shell exits 0, auto-close sticky and resume suspended CallerDropID
	ThenDrop     string `yaml:"then_drop,omitempty"`     // optional explicit downstream drop ID to run after shell exits 0
}

// LiveBlockSpec declares a zero-trace declarative dynamic block slot refreshed only while visible.
type LiveBlockSpec struct {
	ID           string   `yaml:"id" json:"id"`
	Blocks       []string `yaml:"blocks" json:"blocks"`
	Source       string   `yaml:"source" json:"source"`
	Trigger      []string `yaml:"trigger,omitempty" json:"trigger,omitempty"`         // open | interval | manual
	Interval     string   `yaml:"interval,omitempty" json:"interval,omitempty"`       // e.g. "15s", >= 5s
	Cooldown     string   `yaml:"cooldown,omitempty" json:"cooldown,omitempty"`       // default "3s"
	TimeoutSec   int      `yaml:"timeout_sec,omitempty" json:"timeout_sec,omitempty"` // default 5, max 30
	UpdateHeader bool     `yaml:"update_header,omitempty" json:"update_header,omitempty"`
	Place        string   `yaml:"place,omitempty" json:"place,omitempty"` // replace (default) | top | bottom
}

// EffectiveTriggers returns normalized triggers for this live block (defaults to ["open", "manual"]).
func (s LiveBlockSpec) EffectiveTriggers() []string {
	if len(s.Trigger) == 0 {
		return []string{"open", "manual"}
	}
	return s.Trigger
}

// HasTrigger reports whether name ("open" | "interval" | "manual") is enabled for this live block.
func (s LiveBlockSpec) HasTrigger(name string) bool {
	want := strings.ToLower(strings.TrimSpace(name))
	for _, t := range s.EffectiveTriggers() {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return true
		}
	}
	return false
}

// ParsedInterval returns the interval duration (0 when unset or invalid).
func (s LiveBlockSpec) ParsedInterval() time.Duration {
	raw := strings.TrimSpace(s.Interval)
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// ParsedCooldown returns the open-trigger debounce duration (defaults to 3s).
func (s LiveBlockSpec) ParsedCooldown() time.Duration {
	raw := strings.TrimSpace(s.Cooldown)
	if raw == "" {
		return 3 * time.Second
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 3 * time.Second
	}
	return d
}

// EffectiveTimeout returns the execution timeout clamped to 1s..30s (defaults to 5s).
func (s LiveBlockSpec) EffectiveTimeout() time.Duration {
	sec := s.TimeoutSec
	if sec <= 0 {
		sec = 5
	}
	if sec > 30 {
		sec = 30
	}
	return time.Duration(sec) * time.Second
}

// EffectivePlace returns normalized placement ("replace" | "top" | "bottom").
func (s LiveBlockSpec) EffectivePlace() string {
	switch strings.ToLower(strings.TrimSpace(s.Place)) {
	case "top", "bottom":
		return strings.ToLower(strings.TrimSpace(s.Place))
	default:
		return "replace"
	}
}

// RelaySpec declares an explicit conditional helper-node delegation edge on a drop
// (e.g. web-release --[合并冲突]--> qa-conflict-resolver) while keeping the helper
// an independent reusable public node rather than an unconditional serial `after:` child.
type RelaySpec struct {
	Drop   string `yaml:"drop"`
	When   string `yaml:"when,omitempty"`   // concise condition label rendered on the dashed optical conduit
	Return *bool  `yaml:"return,omitempty"` // nil -> true (auto-resume caller after helper completes / confirms)
}

// ShouldReturn reports whether completing the helper node should return to this caller (defaults to true).
func (r RelaySpec) ShouldReturn() bool {
	if r.Return == nil {
		return true
	}
	return *r.Return
}

// EffectiveTiers returns the ordered allowed density tiers for a sticky note ("peek", "standard", "wide").
func (s StickySpec) EffectiveTiers(cardPreset string) []string {
	if len(s.Tiers) > 0 {
		out := make([]string, 0, len(s.Tiers))
		seen := make(map[string]bool, len(s.Tiers))
		for _, raw := range s.Tiers {
			t := strings.ToLower(strings.TrimSpace(raw))
			if (t == "peek" || t == "standard" || t == "wide") && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if strings.EqualFold(strings.TrimSpace(s.Size), "board") || strings.EqualFold(strings.TrimSpace(cardPreset), "diff") {
		return []string{"peek", "wide"}
	}
	return []string{"peek", "standard", "wide"}
}

// EffectiveDefaultTier returns the initial desktop sticky landing tier ("peek" | "standard" | "wide" | "silent").
func (s StickySpec) EffectiveDefaultTier(cardPreset string) string {
	allowed := s.EffectiveTiers(cardPreset)
	hasTier := func(want string) bool {
		for _, a := range allowed {
			if a == want {
				return true
			}
		}
		return false
	}

	dt := strings.ToLower(strings.TrimSpace(s.DefaultTier))
	switch dt {
	case "silent":
		return "silent"
	case "peek", "standard", "wide":
		if hasTier(dt) {
			return dt
		}
		return allowed[0]
	}

	switch strings.ToLower(strings.TrimSpace(s.ResultDisplay)) {
	case "silent":
		return "silent"
	case "expanded":
		if (strings.EqualFold(strings.TrimSpace(s.Size), "board") || strings.EqualFold(strings.TrimSpace(cardPreset), "diff")) && hasTier("wide") {
			return "wide"
		}
		if hasTier("standard") {
			return "standard"
		}
		return allowed[len(allowed)-1]
	case "medium":
		if hasTier("peek") {
			return "peek"
		}
		return allowed[0]
	}

	if strings.EqualFold(strings.TrimSpace(s.Size), "board") {
		return "wide"
	}
	return allowed[0]
}

// EffectiveBoardDefaultTier returns the initial Focus output tier on the Logic Board ("standard" | "wide").
func (s StickySpec) EffectiveBoardDefaultTier() string {
	if strings.EqualFold(strings.TrimSpace(s.BoardDefaultTier), "wide") {
		return "wide"
	}
	return "standard"
}

// EffectivePeekBlocks returns the explicit normalized block order for Peek rendering, if configured.
func (s StickySpec) EffectivePeekBlocks() []string {
	if len(s.PeekBlocks) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.PeekBlocks))
	seen := make(map[string]bool, len(s.PeekBlocks))
	for _, raw := range s.PeekBlocks {
		b := strings.ToLower(strings.TrimSpace(raw))
		if b != "" && !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out
}

// EffectiveDisplay returns medium | expanded | silent for desktop result sticky landing state.
func (s StickySpec) EffectiveDisplay() string {
	switch strings.ToLower(strings.TrimSpace(s.DefaultTier)) {
	case "silent":
		return "silent"
	case "standard", "wide":
		return "expanded"
	case "peek":
		return "medium"
	}
	switch strings.ToLower(strings.TrimSpace(s.ResultDisplay)) {
	case "expanded", "silent", "medium":
		return strings.ToLower(strings.TrimSpace(s.ResultDisplay))
	default:
		if strings.EqualFold(strings.TrimSpace(s.Size), "board") {
			return "expanded"
		}
		return "medium"
	}
}

// EffectiveSize returns mini | compact | wide | board (defaults to compact).
func (s StickySpec) EffectiveSize() string {
	switch strings.ToLower(strings.TrimSpace(s.Size)) {
	case "mini", "wide", "board", "compact":
		return strings.ToLower(strings.TrimSpace(s.Size))
	default:
		return "compact"
	}
}

// EffectivePosition returns the normalized screen anchor.
func (s StickySpec) EffectivePosition() string {
	switch strings.ToLower(strings.TrimSpace(s.Position)) {
	case "top-right", "bottom-right", "top-left", "bottom-left", "right-center", "remember":
		return strings.ToLower(strings.TrimSpace(s.Position))
	default:
		return "top-right"
	}
}

// EffectiveDefaultTab returns summary or detail.
func (s StickySpec) EffectiveDefaultTab() string {
	if strings.EqualFold(strings.TrimSpace(s.DefaultTab), "detail") {
		return "detail"
	}
	return "summary"
}

// ShouldReplace reports whether new completions refresh the existing sticky for this drop in place.
func (s StickySpec) ShouldReplace() bool {
	if s.Replace == nil {
		return true
	}
	return *s.Replace
}

// ShouldPinOnFail reports whether failed runs should also surface a red-accented sticky panel.
func (s StickySpec) ShouldPinOnFail() bool {
	if s.PinOnFail == nil {
		return true
	}
	return *s.PinOnFail
}

// AgentBinding pins an exact engine, optional model, and external session policy
// for a named role inside DROP.md, completely independent of global Settings.
type AgentBinding struct {
	Engine       string      `yaml:"engine,omitempty"`
	Model        string      `yaml:"model,omitempty"`
	KeepSession  *bool       `yaml:"keep_session,omitempty"`
	Session      SessionMode `yaml:"session,omitempty"`       // ephemeral | keep | continue
	SessionReset string      `yaml:"session_reset,omitempty"` // never | daily | weekly | <N>
}

// ReferenceFile represents one on-demand reference asset under <dropDir>/references/.
type ReferenceFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// VerificationItem represents one mandatory check inside `## Verification` (mode: verified).
type VerificationItem struct {
	ID   string
	Text string
}

// ParamSpec declares a mouse-clickable runtime parameter for one-click direct tasks (`task: true`).
type ParamSpec struct {
	Key     string   `yaml:"key"`
	Label   string   `yaml:"label,omitempty"`
	Default string   `yaml:"default,omitempty"`
	Options []string `yaml:"options,omitempty"`
}

// DisplayLabel returns Label when set, otherwise Key.
func (ps ParamSpec) DisplayLabel() string {
	if s := strings.TrimSpace(ps.Label); s != "" {
		return s
	}
	return strings.TrimSpace(ps.Key)
}

// MatchRule defines <1ms deterministic routing rules for incoming files, images, URLs, or text.
type MatchRule struct {
	Kinds        []string `yaml:"kinds,omitempty"`         // file | image | url | text | clipboard
	Extensions   []string `yaml:"extensions,omitempty"`    // e.g. [".log", ".out"] (applies to files)
	FilenameGlob string   `yaml:"filename_glob,omitempty"` // pipe-separated globs, e.g. "*err*|*.log"
	URLRegex     string   `yaml:"url_regex,omitempty"`     // regex against URL inputs
	TextRegex    string   `yaml:"text_regex,omitempty"`    // regex against text / file sample
	MinFiles     int      `yaml:"min_files,omitempty"`     // minimum number of dropped files (e.g. batch workflow)
	MinLines     int      `yaml:"min_lines,omitempty"`     // minimum line count for multi-line text
	Priority     int      `yaml:"priority,omitempty"`      // higher ranks first (default 50)
	AutoRun      bool     `yaml:"auto_run,omitempty"`      // auto-trigger when unambiguously matched

	compiledRegex    *regexp.Regexp
	compiledURLRegex *regexp.Regexp
}

// HasRules reports whether this drop declares any input matching rules.
func (m MatchRule) HasRules() bool {
	return len(m.Kinds) > 0 || len(m.Extensions) > 0 || strings.TrimSpace(m.FilenameGlob) != "" || strings.TrimSpace(m.URLRegex) != "" || strings.TrimSpace(m.TextRegex) != "" || m.MinFiles > 0 || m.MinLines > 0
}

// WatchSpec configures an optional two-stage zero-cost sentinel (timer, wall-clock schedule, and/or directory watcher).
type WatchSpec struct {
	Every       string `yaml:"every,omitempty"`        // e.g. "2m", "5m"
	At          string `yaml:"at,omitempty"`           // human shorthand, e.g. "09:00", "weekdays 09:30", "fri 17:30"
	Cron        string `yaml:"cron,omitempty"`         // standard 5-field cron, e.g. "0 9 * * 1-5"
	Missed      string `yaml:"missed,omitempty"`       // skip (default) | run_once (catch up after sleep)
	Dir         string `yaml:"dir,omitempty"`          // e.g. "~/Downloads"
	ProbeScript string `yaml:"probe_script,omitempty"` // deterministic $0 pre-check script
	NotifyOn    string `yaml:"notify_on,omitempty"`    // change (default) | alert | always

	compiledSchedules []*CronSchedule
}

// IsConfigured reports whether an interval, wall-clock schedule, or directory sentinel is declared.
func (w WatchSpec) IsConfigured() bool {
	return strings.TrimSpace(w.Every) != "" || strings.TrimSpace(w.At) != "" || strings.TrimSpace(w.Cron) != "" || strings.TrimSpace(w.Dir) != ""
}

// Interval parses WatchSpec.Every into a time.Duration (0 when unset or invalid).
func (w WatchSpec) Interval() time.Duration {
	if strings.TrimSpace(w.Every) == "" {
		return 0
	}
	d, err := time.ParseDuration(strings.TrimSpace(w.Every))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// Drop represents a single rule chip loaded from ~/.onedrop/drops/<id>/DROP.md.
type Drop struct {
	Name          string                  `yaml:"name"`
	Title         string                  `yaml:"title"`
	Description   string                  `yaml:"description"`
	Enabled       *bool                   `yaml:"enabled,omitempty"`       // nil -> true
	Task          bool                    `yaml:"task,omitempty"`          // true -> 1-click direct task (制定任务)
	Mode          Mode                    `yaml:"mode,omitempty"`          // quick (default) | verified
	Output        OutputMode              `yaml:"output,omitempty"`        // card (default) | sticky | copy | file
	Engine        string                  `yaml:"engine,omitempty"`        // "" / default | claude | codex | grok | agy | shell | workflow
	Model         string                  `yaml:"model,omitempty"`         // optional per-rule model override
	KeepSession   *bool                   `yaml:"keep_session,omitempty"`  // legacy boolean alias; overridden by session:
	Session       SessionMode             `yaml:"session,omitempty"`       // ephemeral (default) | keep | continue
	SessionReset  string                  `yaml:"session_reset,omitempty"` // never (default) | daily | weekly | <N>
	History       HistoryMode             `yaml:"history,omitempty"`       // all (default) | latest (retain strictly latest 1 log)
	Sticky        StickySpec              `yaml:"sticky,omitempty"`        // desktop result panel size/position/tab/replace
	MCP           string                  `yaml:"mcp,omitempty"`           // none (default) | inherit
	CWD           string                  `yaml:"cwd,omitempty"`
	AddDirs       []string                `yaml:"add_dirs,omitempty"`
	Isolation     string                  `yaml:"isolation,omitempty"`  // inplace (default) | worktree
	Permission    string                  `yaml:"permission,omitempty"` // readonly (default) | controlled | full
	RunScript     string                  `yaml:"run_script,omitempty"` // script path when engine == shell
	VerifyScript  string                  `yaml:"verify_script,omitempty"`
	TimeoutSec    int                     `yaml:"timeout_sec,omitempty"`
	Effort        string                  `yaml:"effort,omitempty"` // "" | low | medium | high (reasoning effort hint for supported engines)
	MaxBudgetUSD  float64                 `yaml:"max_budget_usd,omitempty"`
	MaxSubAgents  int                     `yaml:"max_sub_agents,omitempty"` // default 8 cap for workflow.py fan-out
	Agents        map[string]AgentBinding `yaml:"agents,omitempty"`         // per-role agent/model/session bindings
	Params        []ParamSpec             `yaml:"params,omitempty"`         // mouse-clickable runtime parameters
	After         []string                `yaml:"after,omitempty"`          // upstream drop IDs for serial DAG chaining
	Match         MatchRule               `yaml:"match,omitempty"`
	Watch         WatchSpec               `yaml:"watch,omitempty"`
	Card          string                  `yaml:"card,omitempty"`           // auto | dashboard | reply | briefing | diff | alert | mini
	CardBlocks    []string                `yaml:"card_blocks,omitempty"`    // optional preferred order of block types
	Actions       map[string]ActionSpec   `yaml:"actions,omitempty"`        // pre-approved interactive actions whitelist
	SuggestNext   *bool                   `yaml:"suggest_next,omitempty"`   // nil -> true (allow post-run next-step node suggestions)
	ConfirmPolicy string                  `yaml:"confirm_policy,omitempty"` // "" (default write->confirm) | always | agent | never
	AutoRelay     bool                    `yaml:"auto_relay,omitempty"`     // true -> allow validated auto:true,confirm:false suggestions to relay automatically
	Relays        []RelaySpec             `yaml:"relays,omitempty"`         // declarative conditional helper edges + auto-relay whitelist
	LiveBlocks    []LiveBlockSpec         `yaml:"live_blocks,omitempty"`    // zero-trace declarative dynamic block slots

	// Derived runtime fields (not serialized).
	ID                 string             `yaml:"-"`
	Dir                string             `yaml:"-"`
	FilePath           string             `yaml:"-"`
	PermissionExplicit bool               `yaml:"-"`
	Process            string             `yaml:"-"`
	Verifications      []VerificationItem `yaml:"-"`
	References         []ReferenceFile    `yaml:"-"`
	WorkflowEngines    []string           `yaml:"-"` // statically discovered engines from agents: & workflow.py
	Body               string             `yaml:"-"`
	ModTime            time.Time          `yaml:"-"`
}

// IsEnabled reports whether this rule chip is enabled on the logic board.
func (d *Drop) IsEnabled() bool {
	if d == nil {
		return false
	}
	if d.Enabled == nil {
		return true
	}
	return *d.Enabled
}

// AllowsSuggestNext reports whether this node participates in emitting post-run next-step node suggestions.
func (d *Drop) AllowsSuggestNext() bool {
	if d == nil {
		return false
	}
	if d.SuggestNext == nil {
		return true
	}
	return *d.SuggestNext
}

// EffectiveHistory returns the normalized local run history retention policy for this drop.
func (d *Drop) EffectiveHistory() HistoryMode {
	if d != nil && strings.EqualFold(strings.TrimSpace(string(d.History)), string(HistoryLatest)) {
		return HistoryLatest
	}
	return HistoryAll
}

// KeepLatestHistoryOnly reports whether this drop retains strictly the latest single run log.
func (d *Drop) KeepLatestHistoryOnly() bool {
	return d.EffectiveHistory() == HistoryLatest
}

// IsWrite reports whether this drop permits repository/filesystem mutation.
func (d *Drop) IsWrite() bool {
	return d != nil && d.Permission != "" && d.Permission != "readonly"
}

// EffectiveAutoRelay reports whether conditional automatic relay is enabled on this drop
// (either explicitly via `auto_relay: true` or implicitly via declared `relays:` edges).
func (d *Drop) EffectiveAutoRelay() bool {
	return d != nil && (d.AutoRelay || len(d.Relays) > 0)
}

// FindRelay looks up a declared conditional relay specification targeting targetID.
func (d *Drop) FindRelay(targetID string) (RelaySpec, bool) {
	if d == nil {
		return RelaySpec{}, false
	}
	want := strings.ToLower(strings.TrimSpace(targetID))
	if want == "" {
		return RelaySpec{}, false
	}
	for _, r := range d.Relays {
		if strings.EqualFold(strings.TrimSpace(r.Drop), want) {
			return r, true
		}
	}
	return RelaySpec{}, false
}

// RequiresSuggestionConfirm evaluates whether triggering this drop from a suggestion requires human confirmation,
// honoring DISPATCH.md confirm_only, DROP.md confirm_policy (always | agent | never), and Agent risk judgment.
func (d *Drop) RequiresSuggestionConfirm(agentConfirm, dispatchConfirmOnly bool) bool {
	if dispatchConfirmOnly {
		return true
	}
	if d == nil {
		return agentConfirm
	}
	switch strings.ToLower(strings.TrimSpace(d.ConfirmPolicy)) {
	case "always":
		return true
	case "never":
		return false
	case "agent":
		return agentConfirm
	default:
		return agentConfirm || d.IsWrite()
	}
}

// IsShell reports whether this chip runs as a zero-token local shell script.
func (d *Drop) IsShell() bool {
	return d != nil && strings.EqualFold(strings.TrimSpace(d.Engine), "shell")
}

// IsWorkflow reports whether this chip runs as a Python multi-agent orchestration workflow.
func (d *Drop) IsWorkflow() bool {
	return d != nil && strings.EqualFold(strings.TrimSpace(d.Engine), "workflow")
}

// EffectiveCard returns the normalized card preset (auto|dashboard|reply|briefing|diff|alert|mini).
func (d *Drop) EffectiveCard() string {
	if d == nil {
		return "auto"
	}
	switch strings.ToLower(strings.TrimSpace(d.Card)) {
	case "dashboard", "reply", "briefing", "diff", "alert", "mini", "quote":
		return strings.ToLower(strings.TrimSpace(d.Card))
	default:
		return "auto"
	}
}

// EffectiveStickySize returns the sticky size considering card: mini when sticky.size is unset.
func (d *Drop) EffectiveStickySize() string {
	if d == nil {
		return "compact"
	}
	if strings.TrimSpace(d.Sticky.Size) != "" {
		return d.Sticky.EffectiveSize()
	}
	if d.EffectiveCard() == "mini" {
		return "mini"
	}
	return "compact"
}

// ResolvedRunScript returns the clean absolute path to run_script, or empty if unset.
func (d *Drop) ResolvedRunScript() string {
	return resolveRelative(d.Dir, d.RunScript)
}

// ResolvedVerifyScript returns the clean absolute path to verify_script, or empty if unset.
func (d *Drop) ResolvedVerifyScript() string {
	return resolveRelative(d.Dir, d.VerifyScript)
}

// ResolvedProbeScript returns the clean absolute path to watch.probe_script, or empty if unset.
func (d *Drop) ResolvedProbeScript() string {
	return resolveRelative(d.Dir, d.Watch.ProbeScript)
}

// HasLiveBlocks reports whether this drop declares any declarative dynamic blocks.
func (d *Drop) HasLiveBlocks() bool {
	return d != nil && len(d.LiveBlocks) > 0
}

// LiveBlockByID looks up a declared live block slot by ID.
func (d *Drop) LiveBlockByID(id string) *LiveBlockSpec {
	if d == nil {
		return nil
	}
	want := strings.TrimSpace(id)
	for i := range d.LiveBlocks {
		if d.LiveBlocks[i].ID == want {
			return &d.LiveBlocks[i]
		}
	}
	return nil
}

// ResolvedLiveSource validates and resolves spec.Source strictly inside d.Dir.
func (d *Drop) ResolvedLiveSource(spec LiveBlockSpec) (string, error) {
	src := strings.TrimSpace(spec.Source)
	if src == "" {
		return "", fmt.Errorf("live_blocks[%s]: empty source", spec.ID)
	}
	if filepath.IsAbs(src) || strings.HasPrefix(src, "~") {
		return "", fmt.Errorf("live_blocks[%s]: source must be a drop-local relative path, got %q", spec.ID, src)
	}
	if strings.ContainsAny(src, " \t\n\r;|&$`") {
		return "", fmt.Errorf("live_blocks[%s]: source must be a single relative script path, got %q", spec.ID, src)
	}
	cleanRel := filepath.Clean(src)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("live_blocks[%s]: source escapes drop directory: %q", spec.ID, src)
	}
	if d == nil || strings.TrimSpace(d.Dir) == "" {
		return cleanRel, nil
	}
	absDir, err := filepath.Abs(d.Dir)
	if err != nil {
		return "", fmt.Errorf("live_blocks[%s]: resolve drop dir: %w", spec.ID, err)
	}
	joined := filepath.Clean(filepath.Join(absDir, cleanRel))
	rel, err := filepath.Rel(absDir, joined)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("live_blocks[%s]: source escapes drop directory: %q", spec.ID, src)
	}
	// Resolve symlinks if target exists so symlink escapes out of d.Dir are blocked too.
	if realDir, err := filepath.EvalSymlinks(absDir); err == nil {
		if realTarget, err := filepath.EvalSymlinks(joined); err == nil {
			if rRel, err := filepath.Rel(realDir, realTarget); err != nil || rRel == "." || rRel == ".." || strings.HasPrefix(rRel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("live_blocks[%s]: source symlink escapes drop directory: %q", spec.ID, src)
			}
		}
	}
	return joined, nil
}

func resolveRelative(baseDir, rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	if filepath.IsAbs(rel) {
		return filepath.Clean(rel)
	}
	if baseDir == "" {
		return filepath.Clean(rel)
	}
	return filepath.Clean(filepath.Join(baseDir, rel))
}

// Category classifies the chip for Optical Logic Board filtering: "sentinel" | "task" | "drop".
func (d *Drop) Category() string {
	if d == nil {
		return "drop"
	}
	if d.Watch.IsConfigured() {
		return "sentinel"
	}
	if d.Task {
		return "task"
	}
	return "drop"
}

// MatchBadge returns a compact UI badge summarizing what triggers this chip (e.g. ".log", "🖼", "⏱5m", "制定任务").
func (d *Drop) MatchBadge() string {
	if d == nil {
		return ""
	}
	if d.Watch.IsConfigured() {
		if d.Watch.Every != "" {
			return "⏱" + d.Watch.Every
		}
		return "📂监听"
	}
	if d.Task && !d.Match.HasRules() {
		if d.Mode == ModeVerified {
			return "任务·验收"
		}
		return "制定任务"
	}
	if len(d.After) > 0 && !d.Match.HasRules() {
		return "↳串行"
	}
	if len(d.Match.Extensions) > 0 {
		if len(d.Match.Extensions) == 1 {
			return d.Match.Extensions[0]
		}
		return d.Match.Extensions[0] + "+"
	}
	for _, k := range d.Match.Kinds {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "image":
			return "图片"
		case "url":
			return "链接"
		case "text", "clipboard":
			return "文本"
		case "file":
			return "文件"
		}
	}
	return "手动"
}

// EngineBadge returns a crisp badge describing the chip's configured engine/model.
func (d *Drop) EngineBadge(defaultAgent string) string {
	if d == nil {
		return defaultAgent
	}
	eng := strings.ToLower(strings.TrimSpace(d.Engine))
	if eng == "shell" {
		return "shell·0T"
	}
	if eng == "workflow" {
		if len(d.WorkflowEngines) > 0 {
			joined := strings.Join(d.WorkflowEngines, "+")
			if len(joined) > 13 {
				joined = joined[:12] + "…"
			}
			return "WF·" + joined
		}
		return "WF·混编"
	}
	locked := eng != "" && eng != "default"
	if !locked {
		eng = strings.ToLower(strings.TrimSpace(defaultAgent))
		if eng == "" {
			eng = "claude"
		}
	}
	if m := strings.TrimSpace(d.Model); m != "" {
		short := m
		if len(short) > 12 {
			short = short[:12]
		}
		return eng + "·" + short
	}
	if locked {
		return eng + "★"
	}
	return eng
}

// LoadError records a DROP.md that failed parsing or validation.
type LoadError struct {
	Path string
	Err  error
}

func (e LoadError) Error() string {
	return fmt.Sprintf("%s: %v", e.Path, e.Err)
}

// DropInput carries a normalized file, image, URL, clipboard, or sentinel trigger payload.
type DropInput struct {
	Kind    InputKind
	Files   []string
	Text    string
	Source  string // "drop" | "clipboard" | "snip" | "sentinel" | "manual"
	Summary string // human-readable 1-line label (e.g. "error.log" or "剪贴板 (14 行)")
}

// MatchResult describes one rule chip that matched a DropInput.
type MatchResult struct {
	Drop    *Drop
	Score   int
	Reason  string
	AutoRun bool
}

// PlanNode represents one chip inside a DAG execution plan.
type PlanNode struct {
	Drop          *Drop
	Layer         int      // 0 = entry (parallel root), >0 = serial downstream stage
	UpstreamIDs   []string // parent IDs included in this plan
	DownstreamIDs []string // child IDs included in this plan
}

// Plan describes an executable DAG of parallel branches and serial chains for one trigger event.
type Plan struct {
	ID                string
	Input             DropInput
	Params            map[string]string // optional runtime parameter selections for one-click direct tasks
	NodeHints         map[string]string // optional per-node sub-task focus hints injected by Smart Dispatch / Suggestions
	NodeInputs        map[string]string // optional per-node targeted input text overrides (multi-suggestion concurrent runs)
	InitialPrevOutput string            // optional upstream card output passed via run_drop / suggestion action
	InitialPrevFile   string            // optional upstream artifact path passed via run_drop / suggestion action
	CallerDropID      string            // optional suspended upstream caller node ID to resume after helper finishes
	RelayDepth        int               // auto-relay hop count (capped to prevent cyclic ping-pong)
	EntryIDs          []string
	Nodes             map[string]*PlanNode
	Layers            [][]string // deterministic topological layers; nodes within one layer execute in parallel
}

// NodeCount returns the total number of chips in the plan.
func (p *Plan) NodeCount() int {
	if p == nil {
		return 0
	}
	return len(p.Nodes)
}

// HasParallel reports whether any topological layer executes 2+ chips concurrently.
func (p *Plan) HasParallel() bool {
	if p == nil {
		return false
	}
	for _, layer := range p.Layers {
		if len(layer) > 1 {
			return true
		}
	}
	return false
}

// HasSerial reports whether the plan contains at least one upstream -> downstream chain.
func (p *Plan) HasSerial() bool {
	return p != nil && len(p.Layers) > 1
}

// RenderTemplate substitutes {{key}} placeholders with values from vars.
func RenderTemplate(text string, vars map[string]string) string {
	if text == "" || len(vars) == 0 {
		return text
	}
	out := text
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

// ShareBundle serializes a single drop + its scripts/ and references/ into a portable JSON file.
type ShareBundle struct {
	FormatVersion int               `json:"format_version"`
	Name          string            `json:"name"`
	DropMD        string            `json:"drop_md"`
	Scripts       map[string]string `json:"scripts,omitempty"`    // relative path under scripts/ -> content
	References    map[string]string `json:"references,omitempty"` // relative path under references/ -> content
}
