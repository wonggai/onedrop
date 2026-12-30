package drop

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	kebabRe         = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	liveBlockIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	verificationRe  = regexp.MustCompile(`^-\s*\[(V\d+)\]\s+(.+)$`)
	wfEngineRe      = regexp.MustCompile(`engine\s*=\s*["']([a-zA-Z0-9_-]+)["']`)
	validBlockTypes = map[string]bool{
		"metrics": true, "bars": true, "table": true, "kv": true, "snippet": true,
		"links": true, "callout": true, "timeline": true, "checklist": true, "diff": true,
		"image": true, "actions": true, "markdown": true, "quote": true,
	}
	forbiddenLiveBinaries = map[string]bool{
		"claude": true, "codex": true, "grok": true, "agy": true, "antigravity": true,
	}
)

// ParseFile reads and validates a DROP.md file on disk.
func ParseFile(path string) (*Drop, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	fallbackID := filepath.Base(dir)
	d, err := ParseBytes(fallbackID, dir, path, data)
	if err != nil {
		return nil, err
	}
	d.ModTime = info.ModTime()
	return d, nil
}

// ParseBytes parses and validates raw DROP.md bytes.
func ParseBytes(fallbackID, dir, filePath string, data []byte) (*Drop, error) {
	fm, body, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}

	var d Drop
	if err := yaml.Unmarshal(fm, &d); err != nil {
		return nil, fmt.Errorf("invalid yaml frontmatter: %w", err)
	}

	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" {
		d.Name = fallbackID
	}
	if !kebabRe.MatchString(d.Name) {
		return nil, fmt.Errorf("name %q must be kebab-case", d.Name)
	}

	d.Title = strings.TrimSpace(d.Title)
	if d.Title == "" {
		d.Title = d.Name
	}
	d.Description = strings.TrimSpace(d.Description)

	if d.Mode == "" {
		d.Mode = ModeQuick
	}
	if d.Mode != ModeQuick && d.Mode != ModeVerified {
		return nil, fmt.Errorf("unsupported mode %q (want quick|verified)", d.Mode)
	}

	if d.Output == "" {
		d.Output = OutputCard
	}
	switch d.Output {
	case OutputCard, OutputSticky, OutputCopy, OutputFile:
	default:
		return nil, fmt.Errorf("unsupported output %q (want card|sticky|copy|file)", d.Output)
	}

	d.Engine = strings.ToLower(strings.TrimSpace(d.Engine))
	if d.Engine == "" && dir != "" {
		// Skill-like auto-discovery: if scripts/workflow.py sits beside DROP.md, activate workflow engine automatically.
		autoWF := filepath.Join(dir, "scripts", "workflow.py")
		if info, err := os.Stat(autoWF); err == nil && !info.IsDir() {
			d.Engine = "workflow"
			if strings.TrimSpace(d.RunScript) == "" {
				d.RunScript = "./scripts/workflow.py"
			}
		}
	}
	switch d.Engine {
	case "", "default", "claude", "codex", "grok", "agy", "shell", "workflow":
	default:
		return nil, fmt.Errorf("unsupported engine %q", d.Engine)
	}
	if d.Engine == "default" {
		d.Engine = ""
	}
	d.Model = strings.TrimSpace(d.Model)

	d.MCP = strings.ToLower(strings.TrimSpace(d.MCP))
	if d.MCP == "" {
		d.MCP = "inherit"
	}
	if d.MCP != "none" && d.MCP != "inherit" {
		return nil, fmt.Errorf("unsupported mcp %q (want none|inherit)", d.MCP)
	}

	if d.Isolation == "" {
		d.Isolation = "inplace"
	}
	if d.Isolation != "inplace" && d.Isolation != "worktree" {
		return nil, fmt.Errorf("unsupported isolation %q (want inplace|worktree)", d.Isolation)
	}

	d.Permission = strings.ToLower(strings.TrimSpace(d.Permission))
	if d.Permission != "" {
		d.PermissionExplicit = true
	} else {
		d.Permission = "readonly"
	}
	if d.Permission != "readonly" && d.Permission != "controlled" && d.Permission != "full" {
		return nil, fmt.Errorf("unsupported permission %q", d.Permission)
	}

	if d.TimeoutSec <= 0 {
		if d.IsShell() {
			d.TimeoutSec = 30
		} else {
			d.TimeoutSec = 180
		}
	}
	d.Effort = strings.ToLower(strings.TrimSpace(d.Effort))
	switch d.Effort {
	case "", "low", "medium", "high":
	default:
		return nil, fmt.Errorf("unsupported effort %q (want low|medium|high)", d.Effort)
	}
	if d.MaxBudgetUSD <= 0 {
		d.MaxBudgetUSD = 1.00
	}
	if d.MaxSubAgents <= 0 {
		d.MaxSubAgents = 8
	}
	for role, bind := range d.Agents {
		bind.Engine = strings.ToLower(strings.TrimSpace(bind.Engine))
		bind.Model = strings.TrimSpace(bind.Model)
		bind.Session = SessionMode(strings.ToLower(strings.TrimSpace(string(bind.Session))))
		bind.SessionReset = strings.ToLower(strings.TrimSpace(bind.SessionReset))
		if err := validateSessionPolicy(bind.Session, bind.SessionReset); err != nil {
			return nil, fmt.Errorf("agents.%s: %w", role, err)
		}
		d.Agents[strings.TrimSpace(role)] = bind
	}
	d.Session = SessionMode(strings.ToLower(strings.TrimSpace(string(d.Session))))
	d.SessionReset = strings.ToLower(strings.TrimSpace(d.SessionReset))
	if err := validateSessionPolicy(d.Session, d.SessionReset); err != nil {
		return nil, err
	}
	d.History = HistoryMode(strings.ToLower(strings.TrimSpace(string(d.History))))
	switch d.History {
	case "", HistoryAll, HistoryLatest:
	default:
		return nil, fmt.Errorf("unsupported history %q (want all|latest)", d.History)
	}
	if err := validateStickySpec(&d.Sticky); err != nil {
		return nil, err
	}
	if err := validateCardSpec(&d); err != nil {
		return nil, err
	}
	d.ConfirmPolicy = strings.ToLower(strings.TrimSpace(d.ConfirmPolicy))
	switch d.ConfirmPolicy {
	case "", "always", "agent", "never":
	default:
		return nil, fmt.Errorf("unsupported confirm_policy %q (want always|agent|never)", d.ConfirmPolicy)
	}

	// Normalize Match rules & compile regex upfront for <1ms routing.
	if d.Match.Priority == 0 {
		d.Match.Priority = 50
	}
	for i, ext := range d.Match.Extensions {
		e := strings.ToLower(strings.TrimSpace(ext))
		if e != "" && !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		d.Match.Extensions[i] = e
	}
	if rawRe := strings.TrimSpace(d.Match.TextRegex); rawRe != "" {
		compiled, err := regexp.Compile(rawRe)
		if err != nil {
			return nil, fmt.Errorf("invalid match.text_regex %q: %w", rawRe, err)
		}
		d.Match.compiledRegex = compiled
	}
	if rawURLRe := strings.TrimSpace(d.Match.URLRegex); rawURLRe != "" {
		compiled, err := regexp.Compile(rawURLRe)
		if err != nil {
			return nil, fmt.Errorf("invalid match.url_regex %q: %w", rawURLRe, err)
		}
		d.Match.compiledURLRegex = compiled
	}

	// Validate WatchSpec when configured.
	if every := strings.TrimSpace(d.Watch.Every); every != "" {
		dur, err := time.ParseDuration(every)
		if err != nil || dur <= 0 {
			return nil, fmt.Errorf("invalid watch.every %q", every)
		}
	}
	if err := d.Watch.CompileSchedules(); err != nil {
		return nil, err
	}
	d.Watch.Missed = strings.ToLower(strings.TrimSpace(d.Watch.Missed))
	if d.Watch.Missed == "" {
		d.Watch.Missed = "skip"
	}
	switch d.Watch.Missed {
	case "skip", "run_once":
	default:
		return nil, fmt.Errorf("unsupported watch.missed %q (want skip|run_once)", d.Watch.Missed)
	}
	if d.Watch.NotifyOn == "" {
		d.Watch.NotifyOn = "change"
	}
	switch d.Watch.NotifyOn {
	case "change", "alert", "always":
	default:
		return nil, fmt.Errorf("unsupported watch.notify_on %q (want change|alert|always)", d.Watch.NotifyOn)
	}

	// Normalize After list.
	cleanedAfter := make([]string, 0, len(d.After))
	for _, a := range d.After {
		id := strings.TrimSpace(a)
		if id == "" {
			continue
		}
		if id == d.Name {
			return nil, fmt.Errorf("drop %q cannot depend on itself in after", d.Name)
		}
		cleanedAfter = append(cleanedAfter, id)
	}
	d.After = cleanedAfter

	// Normalize and validate declarative conditional Relays list.
	if len(d.Relays) > 0 {
		cleanedRelays := make([]RelaySpec, 0, len(d.Relays))
		seenRelays := make(map[string]bool, len(d.Relays))
		for _, r := range d.Relays {
			targetID := strings.ToLower(strings.TrimSpace(r.Drop))
			if targetID == "" {
				return nil, fmt.Errorf("drop %q has relays item with empty drop target", d.Name)
			}
			if !kebabRe.MatchString(targetID) {
				return nil, fmt.Errorf("drop %q has invalid relays.drop %q (must be kebab-case)", d.Name, r.Drop)
			}
			if targetID == d.Name {
				return nil, fmt.Errorf("drop %q cannot declare itself in relays", d.Name)
			}
			if seenRelays[targetID] {
				continue
			}
			seenRelays[targetID] = true
			cleanedRelays = append(cleanedRelays, RelaySpec{
				Drop:   targetID,
				When:   strings.TrimSpace(r.When),
				Return: r.Return,
			})
		}
		d.Relays = cleanedRelays
	}

	d.ID = d.Name
	d.Dir = dir
	d.FilePath = filePath
	d.Body = strings.TrimSpace(body)

	if err := validateLiveBlocks(&d); err != nil {
		return nil, err
	}

	proc, checks := parseSections(d.Body)
	d.Process = proc
	d.Verifications = checks

	if d.IsShell() || d.IsWorkflow() {
		if strings.TrimSpace(d.RunScript) == "" {
			return nil, fmt.Errorf("engine: %s requires run_script", d.Engine)
		}
	} else if d.Process == "" {
		return nil, fmt.Errorf("missing ## Process section")
	}

	if d.Mode == ModeVerified && len(d.Verifications) == 0 {
		return nil, fmt.Errorf("mode: verified requires at least one `- [V1] ...` item in ## Verification")
	}

	if dir != "" {
		d.References = scanReferences(dir)
	}
	if d.IsWorkflow() {
		d.WorkflowEngines = scanWorkflowEngines(&d)
	}

	return &d, nil
}

func scanReferences(dropDir string) []ReferenceFile {
	refDir := filepath.Join(dropDir, "references")
	entries, err := os.ReadDir(refDir)
	if err != nil {
		return nil
	}
	var out []ReferenceFile
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, ReferenceFile{
			Name: e.Name(),
			Path: filepath.Join(refDir, e.Name()),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func scanWorkflowEngines(d *Drop) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		e := strings.ToLower(strings.TrimSpace(raw))
		if e == "" || e == "default" || e == "workflow" || seen[e] {
			return
		}
		seen[e] = true
		out = append(out, e)
	}
	for _, b := range d.Agents {
		add(b.Engine)
	}
	if scriptPath := d.ResolvedRunScript(); scriptPath != "" {
		if data, err := os.ReadFile(scriptPath); err == nil {
			for _, m := range wfEngineRe.FindAllStringSubmatch(string(data), -1) {
				if len(m) == 2 {
					add(m[1])
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func splitFrontmatter(data []byte) ([]byte, string, error) {
	norm := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	trimmed := bytes.TrimSpace(norm)
	if !bytes.HasPrefix(trimmed, []byte("---\n")) {
		return nil, "", fmt.Errorf("DROP.md must start with YAML frontmatter (---)")
	}
	rest := trimmed[4:]
	idx := bytes.Index(rest, []byte("\n---\n"))
	if idx < 0 {
		if bytes.HasSuffix(rest, []byte("\n---")) {
			return rest[:len(rest)-4], "", nil
		}
		return nil, "", fmt.Errorf("unterminated YAML frontmatter (missing closing ---)")
	}
	return rest[:idx], string(rest[idx+5:]), nil
}

func parseSections(body string) (process string, checks []VerificationItem) {
	lines := strings.Split(body, "\n")
	var section string
	var procLines []string
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "## ") {
			heading := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "## ")))
			switch {
			case strings.HasPrefix(heading, "process"):
				section = "process"
			case strings.HasPrefix(heading, "verification"):
				section = "verification"
			default:
				section = "other"
			}
			continue
		}
		switch section {
		case "process":
			procLines = append(procLines, raw)
		case "verification":
			if m := verificationRe.FindStringSubmatch(line); len(m) == 3 {
				checks = append(checks, VerificationItem{
					ID:   strings.TrimSpace(m[1]),
					Text: strings.TrimSpace(m[2]),
				})
			}
		}
	}
	process = strings.TrimSpace(strings.Join(procLines, "\n"))
	if process == "" && len(checks) == 0 {
		// Allow concise quick DROP.md bodies without an explicit ## Process header.
		process = strings.TrimSpace(body)
	}
	return process, checks
}

func validateSessionPolicy(mode SessionMode, reset string) error {
	switch mode {
	case "", SessionEphemeral, SessionKeep, SessionContinue:
	default:
		return fmt.Errorf("unsupported session %q (want ephemeral|keep|continue)", mode)
	}
	switch reset {
	case "", "never", "daily", "weekly":
		return nil
	default:
		n, err := strconv.Atoi(reset)
		if err != nil || n <= 0 {
			return fmt.Errorf("unsupported session_reset %q (want never|daily|weekly|<positive int>)", reset)
		}
		return nil
	}
}

func validateStickySpec(s *StickySpec) error {
	if s == nil {
		return nil
	}
	s.DefaultTier = strings.ToLower(strings.TrimSpace(s.DefaultTier))
	switch s.DefaultTier {
	case "", "peek", "standard", "wide", "silent":
	default:
		return fmt.Errorf("unsupported sticky.default_tier %q (want peek|standard|wide|silent)", s.DefaultTier)
	}
	if len(s.Tiers) > 0 {
		normTiers := make([]string, 0, len(s.Tiers))
		seen := make(map[string]bool, len(s.Tiers))
		for _, raw := range s.Tiers {
			t := strings.ToLower(strings.TrimSpace(raw))
			if t == "" {
				continue
			}
			switch t {
			case "peek", "standard", "wide":
				if !seen[t] {
					seen[t] = true
					normTiers = append(normTiers, t)
				}
			default:
				return fmt.Errorf("unsupported sticky.tiers item %q (want peek|standard|wide)", t)
			}
		}
		s.Tiers = normTiers
	}
	s.BoardDefaultTier = strings.ToLower(strings.TrimSpace(s.BoardDefaultTier))
	switch s.BoardDefaultTier {
	case "", "standard", "wide":
	default:
		return fmt.Errorf("unsupported sticky.board_default_tier %q (want standard|wide)", s.BoardDefaultTier)
	}
	if len(s.PeekBlocks) > 0 {
		normPeek := make([]string, 0, len(s.PeekBlocks))
		seen := make(map[string]bool, len(s.PeekBlocks))
		for _, raw := range s.PeekBlocks {
			bt := strings.ToLower(strings.TrimSpace(raw))
			if bt == "" {
				continue
			}
			if validBlockTypes[bt] {
				if !seen[bt] {
					seen[bt] = true
					normPeek = append(normPeek, bt)
				}
			} else {
				return fmt.Errorf("unsupported sticky.peek_blocks item %q", bt)
			}
		}
		s.PeekBlocks = normPeek
	}
	s.Size = strings.ToLower(strings.TrimSpace(s.Size))
	switch s.Size {
	case "", "mini", "compact", "wide", "board":
	default:
		return fmt.Errorf("unsupported sticky.size %q (want mini|compact|wide|board)", s.Size)
	}
	s.ResultDisplay = strings.ToLower(strings.TrimSpace(s.ResultDisplay))
	switch s.ResultDisplay {
	case "", "medium", "expanded", "silent":
	default:
		return fmt.Errorf("unsupported sticky.result_display %q (want medium|expanded|silent)", s.ResultDisplay)
	}
	s.Position = strings.ToLower(strings.TrimSpace(s.Position))
	switch s.Position {
	case "", "top-right", "bottom-right", "top-left", "bottom-left", "right-center", "remember":
	default:
		return fmt.Errorf("unsupported sticky.position %q (want top-right|bottom-right|top-left|bottom-left|right-center|remember)", s.Position)
	}
	s.DefaultTab = strings.ToLower(strings.TrimSpace(s.DefaultTab))
	switch s.DefaultTab {
	case "", "summary", "detail":
	default:
		return fmt.Errorf("unsupported sticky.default_tab %q (want summary|detail)", s.DefaultTab)
	}
	return nil
}

func validateCardSpec(d *Drop) error {
	d.Card = strings.ToLower(strings.TrimSpace(d.Card))
	switch d.Card {
	case "", "auto", "dashboard", "reply", "briefing", "diff", "alert", "mini", "quote":
	default:
		return fmt.Errorf("unsupported card %q (want auto|dashboard|reply|briefing|diff|alert|mini|quote)", d.Card)
	}
	if len(d.CardBlocks) > 0 {
		cleaned := make([]string, 0, len(d.CardBlocks))
		for _, raw := range d.CardBlocks {
			bt := strings.ToLower(strings.TrimSpace(raw))
			if bt == "" {
				continue
			}
			if validBlockTypes[bt] {
				cleaned = append(cleaned, bt)
			} else {
				return fmt.Errorf("unsupported card_blocks item %q", bt)
			}
		}
		d.CardBlocks = cleaned
	}
	if len(d.Actions) > 0 {
		norm := make(map[string]ActionSpec, len(d.Actions))
		for k, act := range d.Actions {
			id := strings.TrimSpace(k)
			if id == "" {
				return fmt.Errorf("actions key cannot be empty")
			}
			act.Title = strings.TrimSpace(act.Title)
			if act.Title == "" {
				act.Title = id
			}
			act.Kind = strings.ToLower(strings.TrimSpace(act.Kind))
			if act.Kind == "" && strings.TrimSpace(act.Command) != "" {
				act.Kind = "shell"
			}
			switch act.Kind {
			case "shell":
				if strings.TrimSpace(act.Command) == "" {
					return fmt.Errorf("actions.%s (kind=shell) requires command", id)
				}
			case "run_drop":
				if strings.TrimSpace(act.Drop) == "" {
					return fmt.Errorf("actions.%s (kind=run_drop) requires drop", id)
				}
			case "rerun", "copy", "copy_checked", "copy_unchecked", "open":
			default:
				return fmt.Errorf("actions.%s has unsupported kind %q", id, act.Kind)
			}
			act.Tone = strings.ToLower(strings.TrimSpace(act.Tone))
			switch act.Tone {
			case "", "primary", "ghost", "danger":
			default:
				return fmt.Errorf("actions.%s has unsupported tone %q (want primary|ghost|danger)", id, act.Tone)
			}
			act.ThenDrop = strings.TrimSpace(act.ThenDrop)
			norm[id] = act
		}
		d.Actions = norm
	}
	return nil
}

func validateLiveBlocks(d *Drop) error {
	if d == nil || len(d.LiveBlocks) == 0 {
		return nil
	}
	seenIDs := make(map[string]bool, len(d.LiveBlocks))
	for i := range d.LiveBlocks {
		lb := &d.LiveBlocks[i]
		lb.ID = strings.TrimSpace(lb.ID)
		if !liveBlockIDRe.MatchString(lb.ID) {
			return fmt.Errorf("live_blocks[%d].id %q must match ^[a-z0-9][a-z0-9_-]*$", i, lb.ID)
		}
		if seenIDs[lb.ID] {
			return fmt.Errorf("duplicate live_blocks.id %q", lb.ID)
		}
		seenIDs[lb.ID] = true

		if len(lb.Blocks) == 0 {
			return fmt.Errorf("live_blocks[%s]: blocks cannot be empty", lb.ID)
		}
		normBlocks := make([]string, 0, len(lb.Blocks))
		seenBlk := make(map[string]bool, len(lb.Blocks))
		for _, raw := range lb.Blocks {
			bt := strings.ToLower(strings.TrimSpace(raw))
			if bt == "" {
				continue
			}
			if !validBlockTypes[bt] {
				return fmt.Errorf("live_blocks[%s]: unsupported block type %q", lb.ID, bt)
			}
			if !seenBlk[bt] {
				seenBlk[bt] = true
				normBlocks = append(normBlocks, bt)
			}
		}
		if len(normBlocks) == 0 {
			return fmt.Errorf("live_blocks[%s]: blocks cannot be empty", lb.ID)
		}
		lb.Blocks = normBlocks

		lb.Source = strings.TrimSpace(lb.Source)
		if _, err := d.ResolvedLiveSource(*lb); err != nil {
			return err
		}
		base := strings.ToLower(filepath.Base(lb.Source))
		if forbiddenLiveBinaries[base] {
			return fmt.Errorf("live_blocks[%s]: source %q cannot invoke an LLM CLI directly", lb.ID, lb.Source)
		}

		if len(lb.Trigger) == 0 {
			lb.Trigger = []string{"open", "manual"}
		} else {
			normTrig := make([]string, 0, len(lb.Trigger))
			seenTrig := make(map[string]bool, len(lb.Trigger))
			for _, raw := range lb.Trigger {
				tr := strings.ToLower(strings.TrimSpace(raw))
				if tr == "" {
					continue
				}
				switch tr {
				case "open", "interval", "manual":
					if !seenTrig[tr] {
						seenTrig[tr] = true
						normTrig = append(normTrig, tr)
					}
				default:
					return fmt.Errorf("live_blocks[%s]: unsupported trigger %q (want open|interval|manual)", lb.ID, tr)
				}
			}
			if len(normTrig) == 0 {
				return fmt.Errorf("live_blocks[%s]: trigger cannot be empty", lb.ID)
			}
			lb.Trigger = normTrig
		}

		lb.Interval = strings.TrimSpace(lb.Interval)
		if lb.HasTrigger("interval") && lb.Interval == "" {
			return fmt.Errorf("live_blocks[%s]: trigger interval requires interval >= 5s", lb.ID)
		}
		if lb.Interval != "" {
			dur, err := time.ParseDuration(lb.Interval)
			if err != nil || dur < 5*time.Second {
				return fmt.Errorf("live_blocks[%s]: interval %q must parse to >= 5s", lb.ID, lb.Interval)
			}
		}

		lb.Cooldown = strings.TrimSpace(lb.Cooldown)
		if lb.Cooldown != "" {
			dur, err := time.ParseDuration(lb.Cooldown)
			if err != nil || dur < 0 {
				return fmt.Errorf("live_blocks[%s]: invalid cooldown %q", lb.ID, lb.Cooldown)
			}
		}

		if lb.TimeoutSec < 0 {
			return fmt.Errorf("live_blocks[%s]: timeout_sec must be positive", lb.ID)
		}
		if lb.TimeoutSec == 0 {
			lb.TimeoutSec = 5
		}
		if lb.TimeoutSec > 30 {
			return fmt.Errorf("live_blocks[%s]: timeout_sec %d exceeds max 30s", lb.ID, lb.TimeoutSec)
		}

		lb.Place = strings.ToLower(strings.TrimSpace(lb.Place))
		switch lb.Place {
		case "", "replace", "top", "bottom":
		default:
			return fmt.Errorf("live_blocks[%s]: unsupported place %q (want replace|top|bottom)", lb.ID, lb.Place)
		}
	}
	return nil
}
