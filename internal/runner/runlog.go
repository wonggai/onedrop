package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"onedrop/internal/drop"
)

const defaultMaxRunLogs = 100

// RunLogEntry summarizes one local run log stored strictly under ~/.onedrop/logs/.
type RunLogEntry struct {
	Path      string
	Name      string
	ModTime   time.Time
	SizeBytes int64
}

// RunLogSummary summarizes local run logs under ~/.onedrop/logs/ for UI settings views.
type RunLogSummary struct {
	TotalCount  int
	TotalBytes  int64
	Older7Count int
	Older7Bytes int64
	ByDropCount map[string]int
	ByDropBytes map[string]int64
}

// RunHistoryRecord holds parsed structured metadata from a local OneDrop markdown run log.
type RunHistoryRecord struct {
	Key          string
	DropID       string
	Title        string
	Time         time.Time
	Status       string // "pass" | "warn" | "fail"
	Passed       bool
	EngineModel  string
	Duration     time.Duration
	Usage        TokenUsage
	InputSummary string
	InputFile    string
	Metric       string
	Headline     string
	Summary      []string
	Checks       []CheckResult
	OutputFiles  []string
	Links        []ArtifactLink
	Blocks       []CardBlock
	Suggestions  []NextSuggestion
	Content      string
	LogPath      string
}

type persistedCardPayload struct {
	Blocks      []CardBlock      `json:"blocks,omitempty"`
	Links       []ArtifactLink   `json:"links,omitempty"`
	Suggestions []NextSuggestion `json:"suggestions,omitempty"`
}

// WriteRunLog persists a self-contained local execution record under logsDir so OneDrop retains
// full history & diagnostics even when external Agent CLI sessions are zero-trace (keep_session: false).
func WriteRunLog(
	logsDir string,
	req RunRequest,
	agentName, model string,
	keepSession bool,
	res DropResult,
	steps []StepEvent,
	rawLog string,
) (string, error) {
	return WriteRunLogWithMetrics(logsDir, req, agentName, model, keepSession, res, steps, rawLog, 0, TokenUsage{})
}

// WriteRunLogWithMetrics extends WriteRunLog with elapsed duration and normalized token usage.
func WriteRunLogWithMetrics(
	logsDir string,
	req RunRequest,
	agentName, model string,
	keepSession bool,
	res DropResult,
	steps []StepEvent,
	rawLog string,
	duration time.Duration,
	usage TokenUsage,
) (string, error) {
	if strings.TrimSpace(logsDir) == "" {
		return "", nil
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return "", fmt.Errorf("create logs dir: %w", err)
	}

	now := time.Now()
	fname := fmt.Sprintf("%s-%s-%s.md", now.Format("20060102-150405"), req.Drop.ID, req.RunID)
	path := filepath.Join(logsDir, fname)

	modelLabel := model
	if modelLabel == "" {
		if agentName == "shell" {
			modelLabel = "0-token-script"
		} else {
			modelLabel = "default"
		}
	}
	traceLabel := "zero-trace (external CLI session discarded)"
	extSID := ""
	if keepSession {
		traceLabel = "retained in external CLI"
		extSID = extractSessionIDFromRawLog(rawLog)
		if extSID == "" {
			extSID = strings.TrimSpace(req.ResumeSessionID)
		}
		if extSID == "" && (agentName == "claude" || agentName == "grok") {
			extSID = strings.TrimSpace(req.SessionID)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# OneDrop Run Log: %s (%s)\n\n", req.Drop.Title, req.Drop.ID)
	fmt.Fprintf(&b, "- Time: %s\n", now.Format(time.RFC3339))
	fmt.Fprintf(&b, "- PlanID / RunID: `%s` / `%s`\n", req.PlanID, req.RunID)
	fmt.Fprintf(&b, "- Status: **%s**\n", strings.ToUpper(res.Status))
	fmt.Fprintf(&b, "- Engine / Model: `%s` / `%s`\n", agentName, modelLabel)
	if duration > 0 {
		fmt.Fprintf(&b, "- Duration: %.2fs\n", duration.Seconds())
	}
	if !usage.IsZero() {
		if usage.CostUSD > 0 {
			fmt.Fprintf(&b, "- Tokens: net=%d (in=%d, out=%d, cache_write=%d, cache_read=%d, cost=$%.4f)\n",
				usage.Net(), usage.Input, usage.Output, usage.CacheWrite, usage.CacheRead, usage.CostUSD)
		} else {
			fmt.Fprintf(&b, "- Tokens: net=%d (in=%d, out=%d, cache_write=%d, cache_read=%d)\n",
				usage.Net(), usage.Input, usage.Output, usage.CacheWrite, usage.CacheRead)
		}
	}
	fmt.Fprintf(&b, "- External Session: %s\n", traceLabel)
	if extSID != "" {
		fmt.Fprintf(&b, "- External Session ID: `%s`\n", extSID)
	}
	if req.Input.Summary != "" {
		fmt.Fprintf(&b, "- Input: %s (%s)\n", req.Input.Summary, req.Input.Kind)
	}
	if req.InputFile != "" {
		fmt.Fprintf(&b, "- Input File: `%s`\n", req.InputFile)
	}
	if res.Metric != "" {
		fmt.Fprintf(&b, "- Metric: `%s`\n", res.Metric)
	}
	fmt.Fprintf(&b, "- Headline: %s\n", res.Headline)
	if res.FailureReason != "" {
		fmt.Fprintf(&b, "- Failure Reason: %s\n", res.FailureReason)
	}

	if len(res.Summary) > 0 {
		b.WriteString("\n## Summary\n")
		for _, item := range res.Summary {
			fmt.Fprintf(&b, "- %s\n", item)
		}
	}
	if len(res.Checks) > 0 {
		b.WriteString("\n## Verification Checklist\n")
		for _, chk := range res.Checks {
			mark := "PASS"
			if !chk.Passed {
				mark = "FAIL"
			}
			fmt.Fprintf(&b, "- [%s] %s (%s) — %s\n", mark, chk.ID, chk.Label, chk.Evidence)
		}
	}
	if len(res.OutputFiles) > 0 {
		b.WriteString("\n## Output Files\n")
		for _, f := range res.OutputFiles {
			fmt.Fprintf(&b, "- `%s`\n", f)
		}
	}
	if len(res.Blocks) > 0 || len(res.Links) > 0 || len(res.Suggestions) > 0 {
		if rawCard, err := json.Marshal(persistedCardPayload{
			Blocks:      res.Blocks,
			Links:       res.Links,
			Suggestions: res.Suggestions,
		}); err == nil {
			fmt.Fprintf(&b, "\n## Structured Card JSON\n```json\n%s\n```\n", string(rawCard))
		}
	}
	if res.Content != "" {
		fmt.Fprintf(&b, "\n## Output Content\n```\n%s\n```\n", tailString(res.Content, 16000))
	}
	if len(steps) > 0 {
		b.WriteString("\n## Timeline\n")
		for _, s := range steps {
			fmt.Fprintf(&b, "- %.2fs: %s\n", s.At.Seconds(), s.Text)
		}
	}
	if strings.TrimSpace(res.ScriptOutput) != "" {
		fmt.Fprintf(&b, "\n## Verify Script Output\n```\n%s\n```\n", tailString(strings.TrimSpace(res.ScriptOutput), 4000))
	}
	if strings.TrimSpace(rawLog) != "" {
		fmt.Fprintf(&b, "\n## Raw Tail\n```\n%s\n```\n", tailString(strings.TrimSpace(rawLog), 6000))
	}

	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("write run log: %w", err)
	}
	if req.Drop != nil && req.Drop.KeepLatestHistoryOnly() {
		PruneDropRunLogs(logsDir, req.Drop.ID, 1)
	}
	RotateRunLogs(logsDir, defaultMaxRunLogs)
	return path, nil
}

// ListRunLogs returns the newest local run logs under logsDir (newest first).
func ListRunLogs(logsDir string, limit int) []RunLogEntry {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return nil
	}
	var out []RunLogEntry
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, RunLogEntry{
			Path:      filepath.Join(logsDir, e.Name()),
			Name:      e.Name(),
			ModTime:   info.ModTime(),
			SizeBytes: info.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].Name > out[j].Name
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ListRunHistory parses up to limit newest run logs under logsDir into structured history records.
func ListRunHistory(logsDir string, limit int) []RunHistoryRecord {
	entries := ListRunLogs(logsDir, limit)
	out := make([]RunHistoryRecord, 0, len(entries))
	for _, entry := range entries {
		rec, err := ParseRunLog(entry.Path)
		if err != nil {
			continue
		}
		if rec.Time.IsZero() {
			rec.Time = entry.ModTime
		}
		out = append(out, rec)
	}
	return out
}

// ParseRunLog parses a OneDrop markdown run log written by WriteRunLog back into a RunHistoryRecord.
func ParseRunLog(path string) (RunHistoryRecord, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return RunHistoryRecord{}, err
	}
	rec := RunHistoryRecord{
		Key:     path,
		LogPath: path,
		Status:  "pass",
		Passed:  true,
	}
	base := filepath.Base(path)
	if len(base) > 16 && base[8] == '-' && base[15] == '-' {
		if ts, err := time.ParseInLocation("20060102-150405", base[:15], time.Local); err == nil {
			rec.Time = ts
		}
		rest := strings.TrimSuffix(base[16:], ".md")
		if lastDash := strings.LastIndex(rest, "-"); lastDash > 0 {
			rec.DropID = rest[:lastDash]
		} else {
			rec.DropID = rest
		}
	}

	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	section := ""
	inCode := false
	var contentLines []string
	var cardJSONLines []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if section == "content" || section == "card_json" {
			if strings.HasPrefix(trimmed, "```") {
				if !inCode {
					inCode = true
					continue
				}
				inCode = false
				section = ""
				continue
			}
			if inCode || !strings.HasPrefix(trimmed, "## ") {
				if strings.HasPrefix(trimmed, "## ") && !inCode {
					section = ""
				} else {
					if section == "content" {
						contentLines = append(contentLines, line)
					} else {
						cardJSONLines = append(cardJSONLines, line)
					}
					continue
				}
			}
		}

		if strings.HasPrefix(trimmed, "# OneDrop Run Log:") && rec.Title == "" {
			head := strings.TrimSpace(strings.TrimPrefix(trimmed, "# OneDrop Run Log:"))
			if lidx := strings.LastIndex(head, "("); lidx > 0 && strings.HasSuffix(head, ")") {
				id := strings.TrimSpace(head[lidx+1 : len(head)-1])
				if id != "" {
					rec.DropID = id
				}
				rec.Title = strings.TrimSpace(head[:lidx])
			} else {
				rec.Title = head
			}
			continue
		}

		if strings.HasPrefix(trimmed, "## ") {
			secName := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
			switch {
			case strings.HasPrefix(secName, "summary"):
				section = "summary"
			case strings.HasPrefix(secName, "verification"):
				section = "checks"
			case strings.HasPrefix(secName, "output files"):
				section = "output_files"
			case strings.HasPrefix(secName, "structured card json"):
				section = "card_json"
			case strings.HasPrefix(secName, "output content"):
				section = "content"
			default:
				section = "other"
			}
			continue
		}

		if section == "" && strings.HasPrefix(trimmed, "- ") {
			switch {
			case strings.HasPrefix(trimmed, "- Time:"):
				rawTime := strings.TrimSpace(strings.TrimPrefix(trimmed, "- Time:"))
				if ts, err := time.Parse(time.RFC3339, rawTime); err == nil {
					rec.Time = ts
				}
			case strings.HasPrefix(trimmed, "- Status:"):
				rawSt := strings.ToLower(strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- Status:")), "*` "))
				switch rawSt {
				case "fail", "failed", "error":
					rec.Status = "fail"
					rec.Passed = false
				case "warn", "warning":
					rec.Status = "warn"
					rec.Passed = true
				default:
					rec.Status = "pass"
					rec.Passed = true
				}
			case strings.HasPrefix(trimmed, "- Engine / Model:"):
				rec.EngineModel = strings.TrimSpace(strings.TrimPrefix(trimmed, "- Engine / Model:"))
			case strings.HasPrefix(trimmed, "- Duration:"):
				rawDur := strings.TrimSpace(strings.TrimPrefix(trimmed, "- Duration:"))
				if sec, err := strconv.ParseFloat(strings.TrimSuffix(rawDur, "s"), 64); err == nil && sec > 0 {
					rec.Duration = time.Duration(sec * float64(time.Second))
				}
			case strings.HasPrefix(trimmed, "- Tokens:"):
				rec.Usage = parseRunLogTokensLine(strings.TrimPrefix(trimmed, "- Tokens:"))
			case strings.HasPrefix(trimmed, "- Input:"):
				rawIn := strings.TrimSpace(strings.TrimPrefix(trimmed, "- Input:"))
				if idx := strings.LastIndex(rawIn, " ("); idx > 0 && strings.HasSuffix(rawIn, ")") {
					rawIn = strings.TrimSpace(rawIn[:idx])
				}
				rec.InputSummary = rawIn
			case strings.HasPrefix(trimmed, "- Input File:"):
				rec.InputFile = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- Input File:")), "`")
			case strings.HasPrefix(trimmed, "- Metric:"):
				rec.Metric = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- Metric:")), "`")
			case strings.HasPrefix(trimmed, "- Headline:"):
				rec.Headline = strings.TrimSpace(strings.TrimPrefix(trimmed, "- Headline:"))
			}
			continue
		}

		switch section {
		case "summary":
			if strings.HasPrefix(trimmed, "- ") {
				item := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
				if item != "" {
					rec.Summary = append(rec.Summary, item)
				}
			}
		case "checks":
			if strings.HasPrefix(trimmed, "- [") {
				chk := parseRunLogCheckLine(trimmed)
				if chk.ID != "" {
					rec.Checks = append(rec.Checks, chk)
				}
			}
		case "output_files":
			if strings.HasPrefix(trimmed, "- ") {
				fp := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), "`")
				if fp != "" {
					rec.OutputFiles = append(rec.OutputFiles, fp)
				}
			}
		}
	}

	if rec.Title == "" {
		rec.Title = rec.DropID
	}
	if len(contentLines) > 0 {
		rec.Content = strings.TrimSpace(strings.Join(contentLines, "\n"))
	}
	if len(cardJSONLines) > 0 {
		rawCard := strings.TrimSpace(strings.Join(cardJSONLines, "\n"))
		if rawCard != "" {
			var payload persistedCardPayload
			if err := json.Unmarshal([]byte(rawCard), &payload); err == nil {
				rec.Blocks = payload.Blocks
				rec.Links = payload.Links
				rec.Suggestions = payload.Suggestions
			}
		}
	}
	if rec.InputSummary == "" && rec.InputFile != "" {
		rec.InputSummary = filepath.Base(rec.InputFile)
	}
	if rec.Headline == "" && len(rec.Summary) > 0 {
		rec.Headline = rec.Summary[0]
	}
	if rec.DropID == "" && rec.Title == "" && rec.Headline == "" {
		return RunHistoryRecord{}, fmt.Errorf("unrecognized run log format: %s", path)
	}
	return rec, nil
}

var runLogKVRE = regexp.MustCompile(`(in|out|cache_write|cache_read|cost)=(\$?[0-9]+(?:\.[0-9]+)?)`)

func parseRunLogTokensLine(raw string) TokenUsage {
	var u TokenUsage
	for _, m := range runLogKVRE.FindAllStringSubmatch(raw, -1) {
		if len(m) != 3 {
			continue
		}
		key, val := m[1], strings.TrimPrefix(m[2], "$")
		switch key {
		case "in":
			if v, err := strconv.ParseInt(val, 10, 64); err == nil {
				u.Input = v
			}
		case "out":
			if v, err := strconv.ParseInt(val, 10, 64); err == nil {
				u.Output = v
			}
		case "cache_write":
			if v, err := strconv.ParseInt(val, 10, 64); err == nil {
				u.CacheWrite = v
			}
		case "cache_read":
			if v, err := strconv.ParseInt(val, 10, 64); err == nil {
				u.CacheRead = v
			}
		case "cost":
			if v, err := strconv.ParseFloat(val, 64); err == nil {
				u.CostUSD = v
			}
		}
	}
	return u
}

func parseRunLogCheckLine(line string) CheckResult {
	passed := true
	rest := line
	switch {
	case strings.HasPrefix(rest, "- [PASS] "):
		passed = true
		rest = strings.TrimPrefix(rest, "- [PASS] ")
	case strings.HasPrefix(rest, "- [FAIL] "):
		passed = false
		rest = strings.TrimPrefix(rest, "- [FAIL] ")
	default:
		return CheckResult{}
	}
	parts := strings.SplitN(rest, " — ", 2)
	head := strings.TrimSpace(parts[0])
	evidence := ""
	if len(parts) == 2 {
		evidence = strings.TrimSpace(parts[1])
	}
	id := head
	label := ""
	if lidx := strings.Index(head, " ("); lidx > 0 && strings.HasSuffix(head, ")") {
		id = strings.TrimSpace(head[:lidx])
		label = strings.TrimSpace(head[lidx+2 : len(head)-1])
	}
	return CheckResult{
		ID:       id,
		Label:    label,
		Passed:   passed,
		Evidence: evidence,
	}
}

// RotateRunLogs keeps at most maxKeep newest .md logs under logsDir.
func RotateRunLogs(logsDir string, maxKeep int) {
	if maxKeep <= 0 {
		return
	}
	all := ListRunLogs(logsDir, 0)
	for i := maxKeep; i < len(all); i++ {
		_ = os.Remove(all[i].Path)
	}
}

var runLogHeaderDropIDRE = regexp.MustCompile(`^#\s+OneDrop Run Log:\s+.*\(([^()]+)\)\s*$`)

func readRunLogDropID(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 384)
	n, _ := f.Read(buf)
	if n <= 0 {
		return ""
	}
	line := strings.SplitN(string(buf[:n]), "\n", 2)[0]
	if m := runLogHeaderDropIDRE.FindStringSubmatch(strings.TrimSpace(line)); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// PruneDropRunLogs removes older local run logs belonging strictly to dropID, keeping at most maxKeep newest entries.
func PruneDropRunLogs(logsDir, dropID string, maxKeep int) {
	if strings.TrimSpace(logsDir) == "" || strings.TrimSpace(dropID) == "" || maxKeep < 0 {
		return
	}
	all := ListRunLogs(logsDir, 0)
	kept := 0
	for _, entry := range all {
		if readRunLogDropID(entry.Path) != dropID {
			continue
		}
		kept++
		if kept > maxKeep {
			_ = os.Remove(entry.Path)
		}
	}
}

// SummarizeRunLogs aggregates counts and byte sizes across all local .md run logs under logsDir.
func SummarizeRunLogs(logsDir string, now time.Time) RunLogSummary {
	if now.IsZero() {
		now = time.Now()
	}
	sum := RunLogSummary{
		ByDropCount: make(map[string]int),
		ByDropBytes: make(map[string]int64),
	}
	if strings.TrimSpace(logsDir) == "" {
		return sum
	}
	cutoff7 := now.Add(-7 * 24 * time.Hour)
	for _, entry := range ListRunLogs(logsDir, 0) {
		sum.TotalCount++
		sum.TotalBytes += entry.SizeBytes
		if entry.ModTime.Before(cutoff7) {
			sum.Older7Count++
			sum.Older7Bytes += entry.SizeBytes
		}
		if id := readRunLogDropID(entry.Path); id != "" {
			sum.ByDropCount[id]++
			sum.ByDropBytes[id] += entry.SizeBytes
		}
	}
	return sum
}

// ClearAllRunLogs removes all .md run logs under logsDir while preserving non-log files.
func ClearAllRunLogs(logsDir string) (removed int, freedBytes int64, err error) {
	if strings.TrimSpace(logsDir) == "" {
		return 0, 0, nil
	}
	return removeMatchingRunLogs(ListRunLogs(logsDir, 0), func(_ RunLogEntry) bool { return true })
}

// ClearRunLogsBefore removes .md run logs under logsDir whose modification time is strictly before cutoff.
func ClearRunLogsBefore(logsDir string, cutoff time.Time) (removed int, freedBytes int64, err error) {
	if strings.TrimSpace(logsDir) == "" {
		return 0, 0, nil
	}
	return removeMatchingRunLogs(ListRunLogs(logsDir, 0), func(entry RunLogEntry) bool {
		return entry.ModTime.Before(cutoff)
	})
}

// ClearDropRunLogs removes all .md run logs belonging strictly to dropID under logsDir.
func ClearDropRunLogs(logsDir, dropID string) (removed int, freedBytes int64, err error) {
	if strings.TrimSpace(logsDir) == "" || strings.TrimSpace(dropID) == "" {
		return 0, 0, nil
	}
	return removeMatchingRunLogs(ListRunLogs(logsDir, 0), func(entry RunLogEntry) bool {
		return readRunLogDropID(entry.Path) == dropID
	})
}

func removeMatchingRunLogs(entries []RunLogEntry, match func(RunLogEntry) bool) (removed int, freedBytes int64, firstErr error) {
	for _, entry := range entries {
		if !match(entry) {
			continue
		}
		if err := os.Remove(entry.Path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
		freedBytes += entry.SizeBytes
	}
	return removed, freedBytes, firstErr
}

var retainedSessionJSONRE = regexp.MustCompile(`"(?:conversation_id|session_id|thread_id)"\s*:\s*"([^"]+)"`)

func hasUnresolvedTemplate(s string) bool {
	return strings.Contains(s, "{{") && strings.Contains(s, "}}")
}

func renderTemplateCWD(rawCWD, dropDir string, params, vars map[string]string) string {
	rawCWD = strings.TrimSpace(rawCWD)
	if rawCWD == "" {
		return ""
	}
	tplVars := make(map[string]string, len(vars)*2+len(params)+1)
	if strings.TrimSpace(dropDir) != "" {
		tplVars["drop_dir"] = dropDir
	}
	for k, v := range vars {
		ck := strings.TrimSpace(k)
		if ck != "" {
			tplVars["vars."+ck] = v
			tplVars[ck] = v
		}
	}
	for k, v := range params {
		ck := strings.TrimSpace(k)
		if ck != "" {
			tplVars[ck] = v
		}
	}
	return expandHomePath(drop.RenderTemplate(rawCWD, tplVars))
}

func renderDropCWD(d *drop.Drop, params, vars map[string]string) string {
	if d == nil || strings.TrimSpace(d.CWD) == "" {
		return ""
	}
	return renderTemplateCWD(d.CWD, d.Dir, params, vars)
}

func extractSessionIDFromRawLog(rawLog string) string {
	for _, line := range strings.Split(rawLog, "\n") {
		if sid := extractSessionID([]byte(line)); sid != "" {
			return sid
		}
	}
	return ""
}

func extractRetainedSessionIDFromLog(logPath string) string {
	logPath = strings.TrimSpace(logPath)
	if logPath == "" {
		return ""
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		return ""
	}
	content := string(raw)
	if !strings.Contains(content, "- External Session: retained in external CLI") {
		return ""
	}
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- External Session ID:") {
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "- External Session ID:"))
			val = strings.TrimSpace(strings.Trim(val, "`\"'"))
			if val != "" {
				return val
			}
		}
	}
	if sid := extractSessionIDFromRawLog(content); sid != "" {
		return sid
	}
	if m := retainedSessionJSONRE.FindStringSubmatch(content); len(m) == 2 {
		if sid := strings.TrimSpace(m[1]); sid != "" {
			return sid
		}
	}
	return ""
}

// HandoffCommandFor constructs a terminal command to inspect or resume from a local OneDrop run log.
func HandoffCommandFor(logPath string, d *drop.Drop, opts RunOptions) string {
	var parts []string
	cwd := renderDropCWD(d, nil, opts.Vars)
	if cwd == "" || hasUnresolvedTemplate(cwd) {
		dropDir := ""
		if d != nil {
			dropDir = d.Dir
		}
		defCWD := renderTemplateCWD(opts.DefaultWorkDir, dropDir, nil, opts.Vars)
		if defCWD != "" && !hasUnresolvedTemplate(defCWD) {
			cwd = defCWD
		} else {
			cwd = ""
		}
	}
	if cwd != "" {
		parts = append(parts, fmt.Sprintf("cd %q", cwd))
	}
	eng := ResolveEngine(d, opts)
	if eng == "shell" {
		eng = opts.DefaultAgent
		if canon, ok := ParseAgentID(eng); ok {
			eng = canon
		} else {
			eng = DefaultAgentID
		}
	}
	model := ResolveModel(d, opts)
	modelFlag := ""
	if model != "" {
		modelFlag = fmt.Sprintf(" --model %q", model)
	}
	resumeSID := ""
	if d == nil || (!d.IsShell() && !d.IsWorkflow()) {
		resumeSID = extractRetainedSessionIDFromLog(logPath)
	}
	if resumeSID != "" {
		switch eng {
		case "codex":
			parts = append(parts, fmt.Sprintf(`codex%s resume %q`, modelFlag, resumeSID))
		case "grok":
			parts = append(parts, fmt.Sprintf(`grok%s -r %q`, modelFlag, resumeSID))
		case "agy":
			parts = append(parts, fmt.Sprintf(`agy%s -r %q`, modelFlag, resumeSID))
		default:
			parts = append(parts, fmt.Sprintf(`claude%s --resume %q`, modelFlag, resumeSID))
		}
		return strings.Join(parts, " && ")
	}
	prompt := "请基于 OneDrop 本地运行日志继续排查"
	if logPath != "" {
		prompt = fmt.Sprintf("请阅读 OneDrop 本地运行日志 %s 并继续处理或排查", logPath)
	}
	switch eng {
	case "codex":
		parts = append(parts, fmt.Sprintf(`codex%s %q`, modelFlag, prompt))
	case "grok":
		parts = append(parts, fmt.Sprintf(`grok%s %q`, modelFlag, prompt))
	case "agy":
		parts = append(parts, fmt.Sprintf(`agy%s -i %q`, modelFlag, prompt))
	default:
		if logPath != "" {
			parts = append(parts, fmt.Sprintf(`claude%s --append-system-prompt-file %q "请基于 OneDrop 本地运行日志继续排查"`, modelFlag, logPath))
		} else {
			parts = append(parts, fmt.Sprintf(`claude%s %q`, modelFlag, prompt))
		}
	}
	return strings.Join(parts, " && ")
}

func tailString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	start := len(s) - maxLen
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return "...\n" + s[start:]
}
