package runner

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"onedrop/internal/drop"
)

// Stats time range keys shared between runner aggregation and UI segmented capsule.
const (
	StatsRangeToday = "today"
	StatsRange7D    = "7d"
	StatsRange30D   = "30d"
	StatsRangeAll   = "all"
)

// TokenUsage captures normalized token accounting across all supported CLI adapters.
// Net() reflects net billed work (Input + Output + CacheWrite), separating CacheRead so
// multi-turn cache hits do not inflate apparent token spend.
type TokenUsage struct {
	Input      int64   `json:"input,omitempty"`
	Output     int64   `json:"output,omitempty"`
	CacheRead  int64   `json:"cache_read,omitempty"`
	CacheWrite int64   `json:"cache_write,omitempty"`
	Thinking   int64   `json:"thinking,omitempty"`
	CostUSD    float64 `json:"cost_usd,omitempty"`
}

// Net returns the net token spend excluding cache reads (Input + Output + CacheWrite).
func (u TokenUsage) Net() int64 {
	total := u.Input + u.Output + u.CacheWrite
	if total < 0 {
		return 0
	}
	return total
}

// IsZero reports whether all token and cost fields are zero.
func (u TokenUsage) IsZero() bool {
	return u.Input <= 0 && u.Output <= 0 && u.CacheRead <= 0 && u.CacheWrite <= 0 && u.Thinking <= 0 && u.CostUSD <= 0
}

// Add accumulates other into u.
func (u *TokenUsage) Add(other TokenUsage) {
	if u == nil {
		return
	}
	u.Input += other.Input
	u.Output += other.Output
	u.CacheRead += other.CacheRead
	u.CacheWrite += other.CacheWrite
	u.Thinking += other.Thinking
	u.CostUSD += other.CostUSD
}

// RunMetric is one append-only execution ledger record stored in ~/.onedrop/metrics/YYYY-MM.jsonl.
type RunMetric struct {
	TS         time.Time  `json:"ts"`
	PlanID     string     `json:"plan_id,omitempty"`
	RunID      string     `json:"run_id,omitempty"`
	DropID     string     `json:"drop_id"`
	DropTitle  string     `json:"drop_title,omitempty"`
	Kind       string     `json:"kind,omitempty"` // node | decision | forge | refine | learn
	Engine     string     `json:"engine"`
	Model      string     `json:"model,omitempty"`
	Status     string     `json:"status"` // pass | warn | fail | canceled | blocked
	DurationMs int64      `json:"duration_ms"`
	Usage      TokenUsage `json:"usage,omitempty"`
	Trigger    string     `json:"trigger,omitempty"` // drop | clipboard | manual | sentinel | chain | relay
	Backfilled bool       `json:"backfilled,omitempty"`
}

// IsSystem reports whether m represents platform-level orchestration or authoring rather than a user node.
func (m RunMetric) IsSystem() bool {
	switch strings.ToLower(strings.TrimSpace(m.Kind)) {
	case "decision", "forge", "refine", "learn":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(m.DropID)) {
	case "platform-decision", "forge-drop", "refine-drop", "refine-dispatch":
		return true
	}
	return false
}

// MetricsStore abstracts lightweight append-and-query persistence for execution statistics.
type MetricsStore interface {
	Append(m RunMetric) error
	Query(since time.Time) ([]RunMetric, error)
}

// JSONLMetricsStore persists RunMetric records in monthly sharded JSONL files under dir.
type JSONLMetricsStore struct {
	dir string

	mu           sync.RWMutex
	loadedAll    bool
	loadedMonths map[string]bool
	records      []RunMetric
}

// NewJSONLMetricsStore returns a monthly-sharded JSONL MetricsStore rooted at dir.
func NewJSONLMetricsStore(dir string) *JSONLMetricsStore {
	return &JSONLMetricsStore{
		dir:          strings.TrimSpace(dir),
		loadedMonths: make(map[string]bool),
	}
}

func (s *JSONLMetricsStore) monthKey(ts time.Time) string {
	return ts.Local().Format("2006-01")
}

func (s *JSONLMetricsStore) monthPath(key string) string {
	return filepath.Join(s.dir, key+".jsonl")
}

// Append persists m to its monthly JSONL file and updates the in-memory cache if that month is loaded.
func (s *JSONLMetricsStore) Append(m RunMetric) error {
	if s == nil || s.dir == "" {
		return nil
	}
	if m.TS.IsZero() {
		m.TS = time.Now()
	}
	if m.Kind == "" {
		if m.IsSystem() {
			m.Kind = inferSystemKind(m.DropID)
		} else {
			m.Kind = "node"
		}
	}
	line, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("marshal run metric: %w", err)
	}
	line = append(line, '\n')

	key := s.monthKey(m.TS)
	path := s.monthPath(key)

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("create metrics dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open metrics file: %w", err)
	}
	_, writeErr := f.Write(line)
	closeErr := f.Close()
	if writeErr != nil {
		return fmt.Errorf("write metrics file: %w", writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close metrics file: %w", closeErr)
	}

	if s.loadedAll || s.loadedMonths[key] {
		s.records = append(s.records, m)
	}
	return nil
}

// Query returns all recorded metrics at or after since (or all records when since is zero).
func (s *JSONLMetricsStore) Query(since time.Time) ([]RunMetric, error) {
	if s == nil || s.dir == "" {
		return nil, nil
	}
	s.mu.Lock()
	if since.IsZero() {
		if err := s.loadAllLocked(); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	} else {
		if err := s.loadMonthsSinceLocked(since); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	out := make([]RunMetric, 0, len(s.records))
	for _, rec := range s.records {
		if !since.IsZero() && rec.TS.Before(since) {
			continue
		}
		out = append(out, rec)
	}
	s.mu.Unlock()
	return out, nil
}

func (s *JSONLMetricsStore) loadAllLocked() error {
	if s.loadedAll {
		return nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			s.loadedAll = true
			return nil
		}
		return err
	}
	var keys []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		key := strings.TrimSuffix(e.Name(), ".jsonl")
		if !s.loadedMonths[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		recs, err := readMetricsJSONLFile(s.monthPath(key))
		if err != nil {
			return err
		}
		s.records = append(s.records, recs...)
		s.loadedMonths[key] = true
	}
	sortMetricsByTime(s.records)
	s.loadedAll = true
	return nil
}

func (s *JSONLMetricsStore) loadMonthsSinceLocked(since time.Time) error {
	if s.loadedAll {
		return nil
	}
	now := time.Now().Local()
	cur := time.Date(since.Local().Year(), since.Local().Month(), 1, 0, 0, 0, 0, time.Local)
	end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	added := false
	for !cur.After(end) {
		key := cur.Format("2006-01")
		if !s.loadedMonths[key] {
			recs, err := readMetricsJSONLFile(s.monthPath(key))
			if err != nil {
				return err
			}
			s.records = append(s.records, recs...)
			s.loadedMonths[key] = true
			added = true
		}
		cur = cur.AddDate(0, 1, 0)
	}
	if added {
		sortMetricsByTime(s.records)
	}
	return nil
}

func sortMetricsByTime(recs []RunMetric) {
	sort.SliceStable(recs, func(i, j int) bool {
		return recs[i].TS.Before(recs[j].TS)
	})
}

func readMetricsJSONLFile(path string) ([]RunMetric, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var out []RunMetric
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] != '{' {
			continue
		}
		var m RunMetric
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			continue
		}
		if m.DropID == "" && m.DropTitle == "" {
			continue
		}
		out = append(out, m)
	}
	if err := sc.Err(); err != nil {
		return out, err
	}
	return out, nil
}

// BackfillFromLogsIfEmpty populates the JSONL store once from existing ~/.onedrop/logs/*.md
// records when no *.jsonl metrics shards exist yet.
func (s *JSONLMetricsStore) BackfillFromLogsIfEmpty(logsDir string) (int, error) {
	if s == nil || s.dir == "" || strings.TrimSpace(logsDir) == "" {
		return 0, nil
	}
	if entries, err := os.ReadDir(s.dir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				return 0, nil
			}
		}
	}

	logEntries := ListRunLogs(logsDir, 0)
	if len(logEntries) == 0 {
		return 0, nil
	}

	count := 0
	// Iterate oldest -> newest so backfilled JSONL lines sit in chronological order.
	for i := len(logEntries) - 1; i >= 0; i-- {
		entry := logEntries[i]
		rec, err := ParseRunLog(entry.Path)
		if err != nil {
			continue
		}
		rawBytes, _ := os.ReadFile(entry.Path)
		rawStr := string(rawBytes)

		usage := rec.Usage
		if usage.IsZero() {
			usage = ExtractUsageFromRawLog(rawStr)
		}
		dur := rec.Duration
		if dur <= 0 {
			dur = ExtractDurationFromRunLog(rawStr)
		}
		eng, mod := parseEngineModelLabel(rec.EngineModel)
		ts := rec.Time
		if ts.IsZero() {
			ts = entry.ModTime
		}
		kind := "node"
		if inferSystemKind(rec.DropID) != "" {
			kind = inferSystemKind(rec.DropID)
		}
		status := strings.ToLower(strings.TrimSpace(rec.Status))
		if status == "" {
			if rec.Passed {
				status = "pass"
			} else {
				status = "fail"
			}
		}
		m := RunMetric{
			TS:         ts,
			DropID:     rec.DropID,
			DropTitle:  rec.Title,
			Kind:       kind,
			Engine:     eng,
			Model:      mod,
			Status:     status,
			DurationMs: dur.Milliseconds(),
			Usage:      usage,
			Backfilled: true,
		}
		if err := s.Append(m); err == nil {
			count++
		}
	}
	return count, nil
}

func inferSystemKind(dropID string) string {
	switch strings.ToLower(strings.TrimSpace(dropID)) {
	case "platform-decision":
		return "decision"
	case "forge-drop":
		return "forge"
	case "refine-drop", "refine-dispatch":
		return "refine"
	default:
		return ""
	}
}

func parseEngineModelLabel(raw string) (engine, model string) {
	parts := strings.SplitN(raw, "/", 2)
	clean := func(s string) string {
		return strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "`"))
	}
	if len(parts) >= 1 {
		engine = strings.ToLower(clean(parts[0]))
	}
	if len(parts) == 2 {
		model = clean(parts[1])
		switch strings.ToLower(model) {
		case "0-token-script", "default", "默认模型", "0-token":
			model = ""
		}
	}
	return engine, model
}

type rawResultUsage struct {
	Type         string          `json:"type"`
	Event        string          `json:"event"`
	DurationMs   float64         `json:"duration_ms"`
	TotalCostUSD float64         `json:"total_cost_usd"`
	Usage        json.RawMessage `json:"usage"`
	ModelUsage   map[string]struct {
		InputTokens              int64   `json:"inputTokens"`
		OutputTokens             int64   `json:"outputTokens"`
		CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
		CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
		ThinkingTokens           int64   `json:"thinkingTokens"`
		CostUSD                  float64 `json:"costUSD"`
	} `json:"modelUsage"`
	Result json.RawMessage `json:"result"`
}

type rawUsageObj struct {
	// snake_case (Claude / AGY)
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CachedInputTokens        int64 `json:"cached_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadSnake           int64 `json:"cache_read_tokens"`
	CacheWriteSnake          int64 `json:"cache_write_tokens"`
	ThinkingSnake            int64 `json:"thinking_tokens"`
	OutputDetails            *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`

	// camelCase (Grok)
	InputCamel      int64 `json:"inputTokens"`
	OutputCamel     int64 `json:"outputTokens"`
	CacheReadCamel  int64 `json:"cacheReadTokens"`
	CacheWriteCamel int64 `json:"cacheWriteTokens"`
	ReasoningCamel  int64 `json:"reasoningTokens"`
}

func decodeUsageObj(raw json.RawMessage) TokenUsage {
	if len(raw) == 0 || string(raw) == "null" {
		return TokenUsage{}
	}
	var u rawUsageObj
	if err := json.Unmarshal(raw, &u); err != nil {
		return TokenUsage{}
	}
	var out TokenUsage
	// Prefer explicit camelCase vs snake_case values without double-counting.
	if u.InputTokens > 0 || u.OutputTokens > 0 || u.CacheReadInputTokens > 0 || u.CacheCreationInputTokens > 0 || u.CacheReadSnake > 0 || u.CachedInputTokens > 0 {
		inp := u.InputTokens
		cacheRead := u.CacheReadInputTokens
		if cacheRead == 0 {
			cacheRead = u.CacheReadSnake
		}
		if u.CachedInputTokens > 0 && cacheRead == 0 {
			cacheRead = u.CachedInputTokens
			if inp >= u.CachedInputTokens {
				inp -= u.CachedInputTokens
			}
		}
		cacheWrite := u.CacheCreationInputTokens
		if cacheWrite == 0 {
			cacheWrite = u.CacheWriteSnake
		}
		thinking := u.ThinkingSnake
		if thinking == 0 && u.OutputDetails != nil {
			thinking = u.OutputDetails.ThinkingTokens
		}
		out = TokenUsage{
			Input:      inp,
			Output:     u.OutputTokens,
			CacheRead:  cacheRead,
			CacheWrite: cacheWrite,
			Thinking:   thinking,
		}
		return out
	}
	out = TokenUsage{
		Input:      u.InputCamel,
		Output:     u.OutputCamel,
		CacheRead:  u.CacheReadCamel,
		CacheWrite: u.CacheWriteCamel,
		Thinking:   u.ReasoningCamel,
	}
	return out
}

// ExtractUsageFromRawLog parses cumulative token usage & reported cost from Claude, Grok,
// AGY, or Codex stream-json output.
func ExtractUsageFromRawLog(rawLog string) TokenUsage {
	var resultUsage TokenUsage
	var hasResultUsage bool
	var turnSum TokenUsage

	for _, line := range strings.Split(rawLog, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			continue
		}
		var ev rawResultUsage
		if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
			continue
		}
		switch {
		case ev.Type == "result":
			u := decodeUsageObj(ev.Usage)
			if len(ev.ModelUsage) > 0 {
				var mSum TokenUsage
				for _, mu := range ev.ModelUsage {
					mSum.Input += mu.InputTokens
					mSum.Output += mu.OutputTokens
					mSum.CacheRead += mu.CacheReadInputTokens
					mSum.CacheWrite += mu.CacheCreationInputTokens
					mSum.Thinking += mu.ThinkingTokens
					mSum.CostUSD += mu.CostUSD
				}
				if u.IsZero() {
					u = mSum
				} else {
					if u.Thinking == 0 {
						u.Thinking = mSum.Thinking
					}
					if u.CostUSD == 0 {
						u.CostUSD = mSum.CostUSD
					}
				}
			}
			if ev.TotalCostUSD > 0 {
				u.CostUSD = ev.TotalCostUSD
			}
			if !u.IsZero() {
				resultUsage = u
				hasResultUsage = true
			}

		case ev.Event == "result" && len(ev.Result) > 0 && ev.Result[0] == '{':
			var ar struct {
				Usage json.RawMessage `json:"usage"`
			}
			if json.Unmarshal(ev.Result, &ar) == nil {
				u := decodeUsageObj(ar.Usage)
				if !u.IsZero() {
					resultUsage = u
					hasResultUsage = true
				}
			}

		case ev.Type == "turn.completed":
			u := decodeUsageObj(ev.Usage)
			if !u.IsZero() {
				turnSum.Add(u)
			}
		}
	}

	if hasResultUsage {
		return resultUsage
	}
	return turnSum
}

var timelineStepRE = regexp.MustCompile(`(?m)^-\s+([0-9]+(?:\.[0-9]+)?)s:\s+`)

// ExtractDurationFromRunLog extracts elapsed run duration from stream-json result events or
// the final OneDrop markdown timeline entry.
func ExtractDurationFromRunLog(rawLog string) time.Duration {
	var best time.Duration
	for _, line := range strings.Split(rawLog, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			continue
		}
		var ev rawResultUsage
		if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
			continue
		}
		if ev.Type == "result" && ev.DurationMs > 0 {
			d := time.Duration(ev.DurationMs) * time.Millisecond
			if d > best {
				best = d
			}
		} else if ev.Event == "result" && len(ev.Result) > 0 && ev.Result[0] == '{' {
			var ar struct {
				DurationSeconds float64 `json:"duration_seconds"`
			}
			if json.Unmarshal(ev.Result, &ar) == nil && ar.DurationSeconds > 0 {
				d := time.Duration(ar.DurationSeconds * float64(time.Second))
				if d > best {
					best = d
				}
			}
		}
	}
	if best > 0 {
		return best
	}
	matches := timelineStepRE.FindAllStringSubmatch(rawLog, -1)
	for _, m := range matches {
		if len(m) == 2 {
			if sec, err := strconv.ParseFloat(m[1], 64); err == nil && sec > 0 {
				d := time.Duration(sec * float64(time.Second))
				if d > best {
					best = d
				}
			}
		}
	}
	return best
}

// NodeStatsRow represents one aggregated node row (or consolidated system row) in the Stats view.
type NodeStatsRow struct {
	DropID          string
	Title           string
	Engine          string
	Model           string
	Runs            int
	Pass            int
	Warn            int
	Fail            int
	SuccessRate     float64 // 0..100, or -1 if denominator is 0
	AvgDurationMs   int64
	P95DurationMs   int64
	NetTokens       int64
	CacheReadTokens int64
	CostUSD         float64
	Removed         bool
	IsSystem        bool
	SystemDetail    string
}

// StatsSummary holds all aggregated KPI figures and table rows for a selected time window.
type StatsSummary struct {
	Range              string
	PeriodLabel        string
	TotalRuns          int
	ShellRuns          int
	SystemRuns         int
	PassCount          int
	WarnCount          int
	FailCount          int
	CanceledCount      int
	SuccessRate        float64 // 0..100, or -1 when no completed outcomes exist
	NetTokens          int64
	CacheReadTokens    int64
	TotalCostUSD       float64
	AvgDurationMs      int64
	P95DurationMs      int64
	ShellAvgDurationMs int64
	HasShell           bool
	MaxNodeNetTokens   int64
	Nodes              []NodeStatsRow
	SystemRow          *NodeStatsRow
}

// StatsRangeStart returns the local start cutoff for rng (or zero time for StatsRangeAll).
func StatsRangeStart(rng string, now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	loc := now.Local()
	midnight := time.Date(loc.Year(), loc.Month(), loc.Day(), 0, 0, 0, 0, loc.Location())
	switch rng {
	case StatsRangeToday:
		return midnight
	case StatsRange7D:
		return midnight.AddDate(0, 0, -6)
	case StatsRange30D:
		return midnight.AddDate(0, 0, -29)
	default:
		return time.Time{}
	}
}

func formatPeriodLabel(rng string, now time.Time, earliest time.Time) string {
	loc := now.Local()
	switch rng {
	case StatsRangeToday:
		return fmt.Sprintf("%d月%d日", int(loc.Month()), loc.Day())
	case StatsRange7D:
		start := loc.AddDate(0, 0, -6)
		if start.Month() == loc.Month() {
			return fmt.Sprintf("%d月%d日 – %d日", int(start.Month()), start.Day(), loc.Day())
		}
		return fmt.Sprintf("%d月%d日 – %d月%d日", int(start.Month()), start.Day(), int(loc.Month()), loc.Day())
	case StatsRange30D:
		start := loc.AddDate(0, 0, -29)
		return fmt.Sprintf("%d月%d日 – %d月%d日", int(start.Month()), start.Day(), int(loc.Month()), loc.Day())
	default:
		if !earliest.IsZero() {
			el := earliest.Local()
			return fmt.Sprintf("%d年%d月起", el.Year(), int(el.Month()))
		}
		return "全部记录"
	}
}

type nodeAccum struct {
	row       NodeStatsRow
	durations []int64
	durSum    int64
	durCount  int64
}

// AggregateStats computes the KPI summary, business node rows, and consolidated system row
// from records inside rng relative to now.
func AggregateStats(records []RunMetric, installedDrops []*drop.Drop, rng string, now time.Time) StatsSummary {
	if now.IsZero() {
		now = time.Now()
	}
	since := StatsRangeStart(rng, now)
	installedByID := make(map[string]*drop.Drop, len(installedDrops))
	for _, d := range installedDrops {
		if d != nil && d.ID != "" {
			installedByID[d.ID] = d
		}
	}

	var (
		earliest     time.Time
		allDurations []int64
		totalDurSum  int64
		totalDurCnt  int64
		shellDurSum  int64
		shellDurCnt  int64

		bizMap = make(map[string]*nodeAccum)
		sysAcc = &nodeAccum{
			row: NodeStatsRow{
				DropID:   "_system",
				Title:    "系统调度与节点创建",
				Engine:   "system",
				IsSystem: true,
			},
		}
		sysDecision int
		sysAuthor   int
	)

	sum := StatsSummary{
		Range:       rng,
		SuccessRate: -1,
	}

	for _, rec := range records {
		if !since.IsZero() && rec.TS.Before(since) {
			continue
		}
		if earliest.IsZero() || (!rec.TS.IsZero() && rec.TS.Before(earliest)) {
			earliest = rec.TS
		}

		status := strings.ToLower(strings.TrimSpace(rec.Status))
		if status == "" {
			status = "pass"
		}
		if status == "canceled" || status == "blocked" {
			sum.CanceledCount++
			continue
		}

		sum.TotalRuns++
		switch status {
		case "warn":
			sum.WarnCount++
		case "fail":
			sum.FailCount++
		default:
			status = "pass"
			sum.PassCount++
		}

		netTok := rec.Usage.Net()
		sum.NetTokens += netTok
		sum.CacheReadTokens += rec.Usage.CacheRead
		sum.TotalCostUSD += rec.Usage.CostUSD

		if rec.DurationMs > 0 {
			allDurations = append(allDurations, rec.DurationMs)
			totalDurSum += rec.DurationMs
			totalDurCnt++
		}
		if strings.EqualFold(strings.TrimSpace(rec.Engine), "shell") {
			sum.ShellRuns++
			sum.HasShell = true
			if rec.DurationMs > 0 {
				shellDurSum += rec.DurationMs
				shellDurCnt++
			}
		}

		if rec.IsSystem() {
			sum.SystemRuns++
			if strings.EqualFold(rec.Kind, "decision") || strings.EqualFold(rec.DropID, "platform-decision") {
				sysDecision++
			} else {
				sysAuthor++
			}
			applyMetricToAccum(sysAcc, rec, status)
			continue
		}

		id := strings.TrimSpace(rec.DropID)
		if id == "" {
			id = strings.TrimSpace(rec.DropTitle)
		}
		acc := bizMap[id]
		if acc == nil {
			title := strings.TrimSpace(rec.DropTitle)
			eng := strings.ToLower(strings.TrimSpace(rec.Engine))
			mod := strings.TrimSpace(rec.Model)
			removed := false
			if d := installedByID[id]; d != nil {
				if strings.TrimSpace(d.Title) != "" {
					title = d.Title
				}
				if eng == "" {
					eng = strings.ToLower(strings.TrimSpace(d.Engine))
				}
				if mod == "" {
					mod = strings.TrimSpace(d.Model)
				}
			} else if len(installedByID) > 0 {
				removed = true
			}
			if title == "" {
				title = id
			}
			acc = &nodeAccum{
				row: NodeStatsRow{
					DropID:  id,
					Title:   title,
					Engine:  eng,
					Model:   mod,
					Removed: removed,
				},
			}
			bizMap[id] = acc
		} else {
			if rec.Engine != "" && acc.row.Engine == "" {
				acc.row.Engine = strings.ToLower(strings.TrimSpace(rec.Engine))
			}
			if rec.Model != "" {
				acc.row.Model = strings.TrimSpace(rec.Model)
			}
		}
		applyMetricToAccum(acc, rec, status)
	}

	sum.PeriodLabel = formatPeriodLabel(rng, now, earliest)
	if denom := sum.PassCount + sum.WarnCount + sum.FailCount; denom > 0 {
		sum.SuccessRate = float64(sum.PassCount+sum.WarnCount) / float64(denom) * 100
	}
	if totalDurCnt > 0 {
		sum.AvgDurationMs = totalDurSum / totalDurCnt
		sum.P95DurationMs = percentile95(allDurations)
	}
	if shellDurCnt > 0 {
		sum.ShellAvgDurationMs = shellDurSum / shellDurCnt
	}

	rows := make([]NodeStatsRow, 0, len(bizMap))
	for _, acc := range bizMap {
		finalizeAccum(&acc.row, acc)
		if acc.row.NetTokens > sum.MaxNodeNetTokens {
			sum.MaxNodeNetTokens = acc.row.NetTokens
		}
		rows = append(rows, acc.row)
	}
	sum.Nodes = rows

	if sysAcc.row.Runs > 0 {
		finalizeAccum(&sysAcc.row, sysAcc)
		var parts []string
		if sysDecision > 0 {
			parts = append(parts, fmt.Sprintf("智能调度 (%d)", sysDecision))
		}
		if sysAuthor > 0 {
			parts = append(parts, fmt.Sprintf("节点维护 (%d)", sysAuthor))
		}
		sysAcc.row.SystemDetail = strings.Join(parts, " · ")
		sum.SystemRow = &sysAcc.row
	}
	return sum
}

func applyMetricToAccum(acc *nodeAccum, rec RunMetric, status string) {
	acc.row.Runs++
	switch status {
	case "warn":
		acc.row.Warn++
	case "fail":
		acc.row.Fail++
	default:
		acc.row.Pass++
	}
	acc.row.NetTokens += rec.Usage.Net()
	acc.row.CacheReadTokens += rec.Usage.CacheRead
	acc.row.CostUSD += rec.Usage.CostUSD
	if rec.DurationMs > 0 {
		acc.durations = append(acc.durations, rec.DurationMs)
		acc.durSum += rec.DurationMs
		acc.durCount++
	}
}

func finalizeAccum(row *NodeStatsRow, acc *nodeAccum) {
	if denom := row.Pass + row.Warn + row.Fail; denom > 0 {
		row.SuccessRate = float64(row.Pass+row.Warn) / float64(denom) * 100
	} else {
		row.SuccessRate = -1
	}
	if acc.durCount > 0 {
		row.AvgDurationMs = acc.durSum / acc.durCount
		row.P95DurationMs = percentile95(acc.durations)
	}
}

func percentile95(vals []int64) int64 {
	n := len(vals)
	if n == 0 {
		return 0
	}
	cp := make([]int64, n)
	copy(cp, vals)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := (95*n+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return cp[idx]
}

// SortNodeStatsRows sorts rows in place by key ("name"|"runs"|"rate"|"dur"|"tokens") and direction.
func SortNodeStatsRows(rows []NodeStatsRow, key string, asc bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		var cmp int
		switch key {
		case "name":
			cmp = strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		case "runs":
			cmp = cmpInt64(int64(a.Runs), int64(b.Runs))
		case "rate":
			cmp = cmpFloat64(a.SuccessRate, b.SuccessRate)
		case "dur":
			cmp = cmpInt64(a.AvgDurationMs, b.AvgDurationMs)
		default: // "tokens"
			cmp = cmpInt64(a.NetTokens, b.NetTokens)
		}
		if cmp == 0 {
			cmp = cmpInt64(int64(a.Runs), int64(b.Runs))
		}
		if cmp == 0 {
			cmp = strings.Compare(a.DropID, b.DropID)
		}
		if asc {
			return cmp < 0
		}
		return cmp > 0
	})
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func cmpFloat64(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
