package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"onedrop/internal/drop"
)

type flexStrings []string

func (f *flexStrings) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '[' {
		var rawItems []json.RawMessage
		if err := json.Unmarshal(trimmed, &rawItems); err == nil {
			out := make([]string, 0, len(rawItems))
			for _, item := range rawItems {
				if s := strings.TrimSpace(coerceJSONString(item)); s != "" {
					out = append(out, s)
				}
			}
			*f = out
			return nil
		}
	}
	if single := strings.TrimSpace(coerceJSONString(trimmed)); single != "" {
		*f = []string{single}
	}
	return nil
}

// rawJSONArray accepts a JSON array, a single JSON object (wrapped as 1-element slice), or null/empty without failing envelope decode.
type rawJSONArray []json.RawMessage

func (a *rawJSONArray) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err == nil {
			*a = items
			return nil
		}
	}
	if trimmed[0] == '{' {
		cp := make(json.RawMessage, len(trimmed))
		copy(cp, trimmed)
		*a = []json.RawMessage{cp}
	}
	return nil
}

type rawAgentPayload struct {
	Status        json.RawMessage `json:"status,omitempty"`
	FailureReason json.RawMessage `json:"failure_reason,omitempty"`
	Headline      json.RawMessage `json:"headline"`
	Metric        json.RawMessage `json:"metric,omitempty"`
	Summary       flexStrings     `json:"summary,omitempty"`
	Content       json.RawMessage `json:"content,omitempty"`
	OutputFiles   flexStrings     `json:"output_files,omitempty"`
	Links         rawJSONArray    `json:"links,omitempty"`
	Blocks        rawJSONArray    `json:"blocks,omitempty"`
	Suggestions   rawJSONArray    `json:"suggestions,omitempty"`
	Checks        rawJSONArray    `json:"checks,omitempty"`
}

func looksLikeJSONAttempt(trimmed []byte) bool {
	s := strings.TrimSpace(string(trimmed))
	if strings.HasPrefix(s, "{") {
		return true
	}
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "```json")
}

func hasEnvelopeFields(p rawAgentPayload) bool {
	return strings.TrimSpace(coerceJSONString(p.Headline)) != "" ||
		len(p.Blocks) > 0 ||
		len(p.Checks) > 0 ||
		len(p.Summary) > 0 ||
		strings.TrimSpace(coerceJSONString(p.Content)) != ""
}

var reJSONStringField = map[string]*regexp.Regexp{
	"headline":       regexp.MustCompile(`"headline"\s*:\s*"((?:\\.|[^"\\])*)"`),
	"metric":         regexp.MustCompile(`"metric"\s*:\s*"((?:\\.|[^"\\])*)"`),
	"status":         regexp.MustCompile(`"status"\s*:\s*"((?:\\.|[^"\\])*)"`),
	"failure_reason": regexp.MustCompile(`"failure_reason"\s*:\s*"((?:\\.|[^"\\])*)"`),
	"content":        regexp.MustCompile(`"content"\s*:\s*"((?:\\.|[^"\\])*)"`),
}

func extractSalvagedField(src, field string) string {
	re := reJSONStringField[field]
	if re == nil {
		return ""
	}
	m := re.FindStringSubmatch(src)
	if len(m) != 2 {
		return ""
	}
	var decoded string
	if err := json.Unmarshal([]byte(`"`+m[1]+`"`), &decoded); err == nil {
		return strings.TrimSpace(decoded)
	}
	return strings.TrimSpace(m[1])
}

var (
	reOneDropSuggestionsFence = regexp.MustCompile("(?s)```onedrop-suggestions\\s*\\n(\\[.*?\\])\\s*\\n```")
	reMarkdownLink            = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)`)
	reBareURL                 = regexp.MustCompile(`https?://[^\s<>)"'\]]+`)
	reListPrefix              = regexp.MustCompile(`^(?:[-*+]\s+(?:\[[ xX]\]\s+)?|\d+[.)、]\s+)`)
)

func stripMarkdownDecor(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#>")
	s = strings.TrimSpace(s)
	s = reListPrefix.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

func isMarkdownRuleOrTableSep(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		return true
	}
	stripped := strings.Trim(trimmed, "-=_*|: ")
	return stripped == ""
}

func parseMarkdownQuickResult(plain string, d *drop.Drop) DropResult {
	res := DropResult{
		Passed: true,
		Status: "pass",
	}

	cleanMD := strings.TrimSpace(plain)
	if m := reOneDropSuggestionsFence.FindStringSubmatchIndex(cleanMD); len(m) == 4 {
		rawArr := cleanMD[m[2]:m[3]]
		var sugs []NextSuggestion
		if err := json.Unmarshal([]byte(rawArr), &sugs); err == nil && len(sugs) > 0 {
			res.Suggestions = sanitizeSuggestionsBasic(sugs, d)
		}
		cleanMD = strings.TrimSpace(cleanMD[:m[0]] + "\n" + cleanMD[m[1]:])
	}

	rawLines := strings.Split(strings.ReplaceAll(cleanMD, "\r\n", "\n"), "\n")
	var firstMeaningful string
	var bulletLines []string
	var bodyLines []string
	inFence := false
	for _, rl := range rawLines {
		trimmed := strings.TrimSpace(rl)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || isMarkdownRuleOrTableSep(trimmed) {
			continue
		}
		cleaned := stripMarkdownDecor(trimmed)
		if cleaned == "" {
			continue
		}
		if firstMeaningful == "" {
			firstMeaningful = cleaned
		}
		if !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "|") {
			if reListPrefix.MatchString(trimmed) {
				if len(bulletLines) < 4 {
					bulletLines = append(bulletLines, cleaned)
				}
			} else if len(bodyLines) < 4 {
				bodyLines = append(bodyLines, cleaned)
			}
		}
	}

	headline := "执行完成"
	if firstMeaningful != "" {
		headline = truncateStr(firstMeaningful, 72)
	}
	res.Headline = headline
	if len(bulletLines) > 0 {
		res.Summary = bulletLines
	} else if len(bodyLines) > 0 {
		res.Summary = bodyLines
	} else if firstMeaningful != "" {
		res.Summary = []string{firstMeaningful}
	}

	seenURL := make(map[string]bool)
	addLink := func(label, url string) {
		url = strings.TrimRight(strings.TrimSpace(url), ".,;。，；）)")
		if url == "" || seenURL[url] || len(res.Links) >= 6 {
			return
		}
		seenURL[url] = true
		label = strings.TrimSpace(label)
		if label == "" {
			label = "打开链接"
		}
		res.Links = append(res.Links, ArtifactLink{Label: label, Value: url})
	}
	for _, m := range reMarkdownLink.FindAllStringSubmatch(cleanMD, -1) {
		addLink(m[1], m[2])
	}
	for _, u := range reBareURL.FindAllString(cleanMD, -1) {
		addLink("", u)
	}

	res.Content = cleanMD
	if cleanMD != "" && strings.TrimSpace(cleanMD) != strings.TrimSpace(res.Headline) {
		res.Blocks = []CardBlock{{Type: "markdown", Markdown: cleanMD}}
	}
	return res
}

// RunVerifyScript executes a deterministic verification script inside its own PGID.
func RunVerifyScript(ctx context.Context, scriptPath, workDir string, extraEnv []string) (exitCode int, output string, err error) {
	cmd := exec.Command(scriptPath)
	if workDir != "" {
		cmd.Dir = workDir
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	if err := cmd.Start(); err != nil {
		return -1, "", fmt.Errorf("start verify script: %w", err)
	}
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case waitErr := <-done:
		out := strings.TrimSpace(buf.String())
		if waitErr == nil {
			return 0, out, nil
		}
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return exitErr.ExitCode(), out, nil
		}
		return -1, out, waitErr
	case <-ctx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(80 * time.Millisecond):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-done
		}
		return -1, strings.TrimSpace(buf.String()), ctx.Err()
	}
}

// EvaluateResult evaluates chip output under either quick mode (structured or plain shell text)
// or verified mode (strict anti-hallucination V1..Vn non-empty evidence + verify_script exit 0).
func EvaluateResult(ctx context.Context, d *drop.Drop, workDir string, rawOutput []byte, execErr error, extraEnv []string) DropResult {
	res := DropResult{Status: "fail"}
	trimmed := bytes.TrimSpace(rawOutput)

	var parsed rawAgentPayload
	var parseErr error
	var candidate []byte
	if len(trimmed) == 0 {
		parseErr = errors.New("empty output")
	} else {
		candidate = extractJSONObject(trimmed)
		if err := json.Unmarshal(candidate, &parsed); err != nil {
			parseErr = fmt.Errorf("invalid structured JSON: %w", err)
		} else if d.Mode != drop.ModeVerified && !looksLikeJSONAttempt(trimmed) && !hasEnvelopeFields(parsed) {
			// Markdown prose containing an incidental JSON snippet (e.g. code block or
			// onedrop-suggestions fence) is NOT a DropResult JSON envelope.
			parseErr = errors.New("non-envelope markdown content")
		}
	}

	// Quick mode gracefully accepts plain Markdown/text output without forcing --json-schema
	// (never raw `{...}` JSON code).
	if d.Mode != drop.ModeVerified && parseErr != nil && execErr == nil && len(trimmed) > 0 {
		if !looksLikeJSONAttempt(trimmed) {
			return parseMarkdownQuickResult(string(trimmed), d)
		}
		// Truncated/malformed JSON payload: salvage readable string fields if present; never plaster raw JSON onto card titles.
		rawStr := string(candidate)
		if salvagedHead := extractSalvagedField(rawStr, "headline"); salvagedHead != "" && !strings.HasPrefix(salvagedHead, "{") {
			res.Headline = salvagedHead
			res.Metric = extractSalvagedField(rawStr, "metric")
			res.Content = extractSalvagedField(rawStr, "content")
			if res.Content != "" {
				res.Summary = nonEmptyLines(res.Content, 3)
			}
			salvagedStatus := strings.ToLower(extractSalvagedField(rawStr, "status"))
			if salvagedStatus == "fail" || salvagedStatus == "failed" || salvagedStatus == "error" {
				reason := extractSalvagedField(rawStr, "failure_reason")
				if reason == "" {
					reason = salvagedHead
				}
				res.Passed = false
				res.Status = "fail"
				res.FailureReason = reason
				return res
			}
			res.Passed = true
			res.Status = "warn"
			return res
		}
		res.Headline = "结构化结果解析异常（详见运行日志）"
		res.FailureReason = parseErr.Error()
		res.Content = string(trimmed)
		res.Passed = false
		res.Status = "fail"
		return res
	}

	res.Headline = strings.TrimSpace(coerceJSONString(parsed.Headline))
	res.Metric = strings.TrimSpace(coerceJSONString(parsed.Metric))
	res.Summary = cleanStringSlice(parsed.Summary)
	res.Content = strings.TrimSpace(coerceJSONString(parsed.Content))
	res.OutputFiles = cleanStringSlice(parsed.OutputFiles)
	for _, rl := range parsed.Links {
		var lk ArtifactLink
		if err := json.Unmarshal(rl, &lk); err == nil {
			lk.Label = strings.TrimSpace(lk.Label)
			lk.Value = strings.TrimSpace(lk.Value)
			if lk.Label != "" || lk.Value != "" {
				res.Links = append(res.Links, lk)
			}
		}
	}
	decodedBlocks := make([]CardBlock, 0, len(parsed.Blocks))
	for _, rb := range parsed.Blocks {
		var blk CardBlock
		if err := json.Unmarshal(rb, &blk); err == nil {
			decodedBlocks = append(decodedBlocks, blk)
		}
	}
	res.Blocks = sanitizeBlocks(decodedBlocks, d)
	if len(parsed.Suggestions) > 0 {
		decodedSug := make([]NextSuggestion, 0, len(parsed.Suggestions))
		for _, rs := range parsed.Suggestions {
			var sug NextSuggestion
			if err := json.Unmarshal(rs, &sug); err == nil {
				decodedSug = append(decodedSug, sug)
			}
		}
		res.Suggestions = sanitizeSuggestionsBasic(decodedSug, d)
	}
	if res.Content == "" && len(res.Summary) > 0 {
		res.Content = strings.Join(res.Summary, "\n")
	}

	var failures []string
	allOK := true
	if execErr != nil {
		allOK = false
		failures = append(failures, fmt.Sprintf("execution error: %v", execErr))
	}
	if parseErr != nil {
		allOK = false
		failures = append(failures, parseErr.Error())
	}

	if d.Mode == drop.ModeVerified {
		byID := make(map[string]CheckResult, len(parsed.Checks))
		for _, rc := range parsed.Checks {
			var c CheckResult
			if err := json.Unmarshal(rc, &c); err == nil {
				byID[strings.TrimSpace(c.ID)] = c
			}
		}
		for _, expected := range d.Verifications {
			got, ok := byID[expected.ID]
			chk := CheckResult{ID: expected.ID, Label: expected.Text}
			if !ok {
				chk.Passed = false
				chk.Evidence = "missing verification entry"
				allOK = false
				failures = append(failures, expected.ID+" missing")
			} else {
				chk.Evidence = strings.TrimSpace(got.Evidence)
				if !got.Passed {
					chk.Passed = false
					allOK = false
					failures = append(failures, expected.ID+" failed")
				} else if chk.Evidence == "" {
					chk.Passed = false
					chk.Evidence = "rejected: empty evidence"
					allOK = false
					failures = append(failures, expected.ID+" empty evidence")
				} else {
					chk.Passed = true
				}
			}
			res.Checks = append(res.Checks, chk)
		}
	}

	scriptOK := true
	if scriptPath := d.ResolvedVerifyScript(); scriptPath != "" {
		code, out, runErr := RunVerifyScript(ctx, scriptPath, workDir, extraEnv)
		res.ScriptExitCode = &code
		res.ScriptOutput = out
		if runErr != nil || code != 0 {
			scriptOK = false
			if runErr != nil {
				failures = append(failures, fmt.Sprintf("verify_script error: %v", runErr))
			} else {
				failures = append(failures, fmt.Sprintf("verify_script exited %d", code))
			}
		}
	}

	if allOK && scriptOK && res.Headline != "" {
		// One-way downgrade policy: the Agent may downgrade a technically successful CLI run
		// to "warn" (business alert / partial result) or "fail" (missing MCP / prerequisites),
		// but can never upgrade a failed technical/verification check to "pass".
		parsedStatus := strings.ToLower(strings.TrimSpace(coerceJSONString(parsed.Status)))
		parsedReason := strings.TrimSpace(coerceJSONString(parsed.FailureReason))
		switch parsedStatus {
		case "fail", "failed", "error":
			reason := parsedReason
			if reason == "" {
				reason = res.Headline
			}
			res.Passed = false
			res.Status = "fail"
			res.FailureReason = reason
			return res
		case "warn", "warning", "degraded", "partial":
			res.Passed = true
			res.Status = "warn"
			return res
		default:
			res.Passed = true
			res.Status = "pass"
			return res
		}
	}
	if allOK && scriptOK && res.Headline == "" {
		failures = append(failures, "missing headline")
	}
	res.Passed = false
	res.Status = "fail"
	res.FailureReason = strings.Join(failures, "; ")
	if res.Headline == "" {
		res.Headline = res.FailureReason
	}
	return res
}

// extractJSONObject strips optional Markdown code fences or surrounding prose around a single balanced JSON object.
func extractJSONObject(raw []byte) []byte {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return raw
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return []byte(s)
	}
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			inner := s[nl+1:]
			if end := strings.LastIndex(inner, "```"); end >= 0 {
				s = strings.TrimSpace(inner[:end])
				if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
					return []byte(s)
				}
			}
		}
	}
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return raw
	}
	depth := 0
	inStr := false
	esc := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return []byte(s[start : i+1])
			}
		}
	}
	return raw
}

func nonEmptyLines(raw string, maxLines int) []string {
	var out []string
	for _, ln := range strings.Split(raw, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
			if len(out) >= maxLines {
				break
			}
		}
	}
	return out
}

func cleanStringSlice(in []string) []string {
	var out []string
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes-1]) + "…"
}

func sanitizeBlocks(raw []CardBlock, d *drop.Drop) []CardBlock {
	if len(raw) == 0 {
		return nil
	}
	out := make([]CardBlock, 0, len(raw))
	for _, b := range raw {
		b.Type = strings.ToLower(strings.TrimSpace(b.Type))
		b.Title = strings.TrimSpace(b.Title)
		b.Tone = strings.ToLower(strings.TrimSpace(b.Tone))
		switch b.Type {
		case "metrics":
			var cleaned []MetricItem
			for _, m := range b.Metrics {
				if strings.TrimSpace(m.Label) == "" && strings.TrimSpace(m.Value) == "" {
					continue
				}
				m.Label = strings.TrimSpace(m.Label)
				m.Value = strings.TrimSpace(m.Value)
				m.Tone = strings.ToLower(strings.TrimSpace(m.Tone))
				m.Hint = strings.TrimSpace(m.Hint)
				cleaned = append(cleaned, m)
			}
			b.Metrics = cleaned
			if len(b.Metrics) == 0 {
				continue
			}
		case "bars":
			var maxVal float64
			var cleaned []BarItem
			for _, bar := range b.Bars {
				if strings.TrimSpace(bar.Label) == "" {
					continue
				}
				bar.Label = strings.TrimSpace(bar.Label)
				bar.Display = strings.TrimSpace(bar.Display)
				bar.Tone = strings.ToLower(strings.TrimSpace(bar.Tone))
				if bar.Value < 0 {
					bar.Value = 0
				}
				if bar.Value > maxVal {
					maxVal = bar.Value
				}
				cleaned = append(cleaned, bar)
			}
			if maxVal > 1.0 {
				for i := range cleaned {
					cleaned[i].Value = cleaned[i].Value / maxVal
				}
			}
			b.Bars = cleaned
			if len(b.Bars) == 0 {
				continue
			}
		case "table":
			if len(b.Columns) == 0 && len(b.Rows) == 0 {
				continue
			}
		case "kv":
			var cleaned []KVItem
			for _, it := range b.Items {
				if strings.TrimSpace(it.Key) == "" && strings.TrimSpace(it.Value) == "" {
					continue
				}
				it.Key = strings.TrimSpace(it.Key)
				it.Value = strings.TrimSpace(it.Value)
				it.Tone = strings.ToLower(strings.TrimSpace(it.Tone))
				cleaned = append(cleaned, it)
			}
			b.Items = cleaned
			if len(b.Items) == 0 {
				continue
			}
		case "snippet":
			b.Code = strings.TrimSpace(b.Code)
			if b.Code == "" {
				continue
			}
			b.Language = strings.TrimSpace(b.Language)
		case "links":
			var cleaned []LinkItem
			for _, lk := range b.Links {
				if strings.TrimSpace(lk.Value) == "" && strings.TrimSpace(lk.Label) == "" {
					continue
				}
				lk.Label = strings.TrimSpace(lk.Label)
				lk.Value = strings.TrimSpace(lk.Value)
				lk.Kind = strings.ToLower(strings.TrimSpace(lk.Kind))
				cleaned = append(cleaned, lk)
			}
			b.Links = cleaned
			if len(b.Links) == 0 {
				continue
			}
		case "callout":
			RepairCalloutBlock(&b)
			b.Title = strings.TrimSpace(b.Title)
			b.Text = strings.TrimSpace(b.Text)
			if b.Text == "" && b.Title == "" {
				continue
			}
		case "timeline":
			var cleaned []TimelineItem
			for _, st := range b.Steps {
				if strings.TrimSpace(st.Title) == "" && strings.TrimSpace(st.Detail) == "" {
					continue
				}
				st.Time = strings.TrimSpace(st.Time)
				st.Title = strings.TrimSpace(st.Title)
				st.Detail = strings.TrimSpace(st.Detail)
				st.Tone = strings.ToLower(strings.TrimSpace(st.Tone))
				cleaned = append(cleaned, st)
			}
			b.Steps = cleaned
			if len(b.Steps) == 0 {
				continue
			}
		case "checklist":
			var cleaned []ChecklistItem
			for idx, chk := range b.Checklist {
				chk.Text = strings.TrimSpace(chk.Text)
				if chk.Text == "" {
					continue
				}
				chk.ID = strings.TrimSpace(chk.ID)
				if chk.ID == "" {
					chk.ID = fmt.Sprintf("item-%d", idx+1)
				}
				chk.Hint = strings.TrimSpace(chk.Hint)
				cleaned = append(cleaned, chk)
			}
			b.Checklist = cleaned
			if len(b.Checklist) == 0 {
				continue
			}
		case "diff":
			b.DiffTitle = strings.TrimSpace(b.DiffTitle)
			if len(b.DiffLines) == 0 && strings.TrimSpace(b.Patch) != "" {
				b.DiffLines = parsePatchLines(b.Patch)
			}
			b.Patch = ""
			if len(b.DiffLines) == 0 {
				continue
			}
		case "image":
			b.ImagePath = strings.TrimSpace(b.ImagePath)
			b.Caption = strings.TrimSpace(b.Caption)
			if b.ImagePath == "" {
				continue
			}
		case "actions":
			var cleaned []BlockAction
			for _, act := range b.Actions {
				id := strings.TrimSpace(act.ID)
				act.Title = strings.TrimSpace(act.Title)
				act.Kind = strings.ToLower(strings.TrimSpace(act.Kind))
				act.Drop = strings.TrimSpace(act.Drop)
				act.Target = strings.TrimSpace(act.Target)
				act.Tone = strings.ToLower(strings.TrimSpace(act.Tone))

				// Enforce whitelist from DROP.md actions: map for shell commands.
				if d != nil && len(d.Actions) > 0 {
					if decl, ok := d.Actions[id]; ok {
						if act.Title == "" {
							act.Title = decl.Title
						}
						act.Kind = decl.Kind
						if act.Drop == "" {
							act.Drop = decl.Drop
						}
						if act.Target == "" {
							act.Target = decl.Target
						}
						if act.Tone == "" {
							act.Tone = decl.Tone
						}
						if decl.Confirm {
							act.Confirm = true
						}
						cleaned = append(cleaned, act)
						continue
					}
				}
				// Undeclared shell actions are stripped to prevent LLM shell injection.
				if act.Kind == "shell" {
					continue
				}
				switch act.Kind {
				case "rerun", "run_drop", "copy", "copy_checked", "copy_unchecked", "open":
					if act.Title != "" || id != "" {
						if act.Title == "" {
							act.Title = id
						}
						cleaned = append(cleaned, act)
					}
				}
			}
			b.Actions = cleaned
			if len(b.Actions) == 0 {
				continue
			}
		case "markdown":
			b.Markdown = strings.TrimSpace(b.Markdown)
			if b.Markdown == "" {
				continue
			}
		case "quote":
			if b.Quote == nil {
				continue
			}
			q := *b.Quote
			q.Symbol = strings.TrimSpace(q.Symbol)
			q.Name = strings.TrimSpace(q.Name)
			q.Market = strings.TrimSpace(q.Market)
			q.MarketColor = strings.ToLower(strings.TrimSpace(q.MarketColor))
			q.Currency = strings.TrimSpace(q.Currency)
			q.Status = strings.TrimSpace(q.Status)
			q.QuoteTime = strings.TrimSpace(q.QuoteTime)
			q.Volume = strings.TrimSpace(q.Volume)
			q.Turnover = strings.TrimSpace(q.Turnover)
			q.TurnoverRate = strings.TrimSpace(q.TurnoverRate)
			q.Amplitude = strings.TrimSpace(q.Amplitude)
			q.PE = strings.TrimSpace(q.PE)
			q.MarketCap = strings.TrimSpace(q.MarketCap)
			if q.Price <= 0 && q.Symbol == "" && q.Name == "" {
				continue
			}
			if len(q.Stats) > 0 {
				stats := make([]QuoteStat, 0, len(q.Stats))
				for _, st := range q.Stats {
					st.Label = strings.TrimSpace(st.Label)
					st.Value = strings.TrimSpace(st.Value)
					st.Tone = strings.TrimSpace(st.Tone)
					if st.Label != "" && st.Value != "" {
						stats = append(stats, st)
					}
				}
				q.Stats = stats
			}
			if len(q.Intraday) > 0 {
				pts := make([]QuotePoint, 0, len(q.Intraday))
				for _, pt := range q.Intraday {
					pt.Time = strings.TrimSpace(pt.Time)
					if pt.Price > 0 {
						pts = append(pts, pt)
					}
				}
				q.Intraday = pts
			}
			if len(q.Candles) > 0 {
				cds := make([]QuoteCandle, 0, len(q.Candles))
				for _, cd := range q.Candles {
					cd.Date = strings.TrimSpace(cd.Date)
					if cd.Close > 0 {
						cds = append(cds, cd)
					}
				}
				q.Candles = cds
			}
			b.Quote = &q
		default:
			continue
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil
	}
	if d != nil && len(d.CardBlocks) > 0 {
		out = orderBlocksByDropSpec(out, d.CardBlocks)
	}
	return out
}

const maxNextSuggestions = 3

func sanitizeSuggestionsBasic(raw []NextSuggestion, currentDrop *drop.Drop) []NextSuggestion {
	if len(raw) == 0 || (currentDrop != nil && !currentDrop.AllowsSuggestNext()) {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]NextSuggestion, 0, min(len(raw), maxNextSuggestions))
	for _, s := range raw {
		s.Drop = strings.TrimSpace(s.Drop)
		s.Title = strings.TrimSpace(s.Title)
		s.Input = strings.TrimSpace(s.Input)
		s.Hint = strings.TrimSpace(s.Hint)
		s.Why = strings.TrimSpace(s.Why)
		if s.Drop == "" {
			continue
		}
		dedupKey := strings.ToLower(s.Drop) + "\x00" + s.Input
		if seen[dedupKey] {
			continue
		}
		seen[dedupKey] = true
		if s.Title == "" {
			s.Title = "继续排查 · " + s.Drop
		}
		out = append(out, s)
		if len(out) >= maxNextSuggestions {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FilterAndGuardSuggestions deterministically validates post-run suggestions against the installed
// enabled node registry and ~/.onedrop/DISPATCH.md guardrails:
//   - strips non-existent or disabled drop IDs (zero hallucinated dead links)
//   - strips redundant self-loops and static `after:` direct children that already auto-run
//   - enforces `Confirm = true` whenever the target node is write-capable or listed in `confirm_only`
//   - caps suggestions at max 3 high-signal items.
func FilterAndGuardSuggestions(
	raw []NextSuggestion,
	currentDrop *drop.Drop,
	currentInputText string,
	allDrops []*drop.Drop,
	dispatchSpec *drop.DispatchSpec,
) []NextSuggestion {
	cleaned := sanitizeSuggestionsBasic(raw, currentDrop)
	if len(cleaned) == 0 {
		return nil
	}
	if len(allDrops) == 0 {
		return cleaned
	}
	curID := ""
	if currentDrop != nil {
		curID = strings.TrimSpace(currentDrop.ID)
	}
	curInput := strings.TrimSpace(currentInputText)

	enabledByID := make(map[string]*drop.Drop, len(allDrops))
	autoChained := make(map[string]bool)
	for _, d := range allDrops {
		if d == nil || !d.IsEnabled() {
			continue
		}
		enabledByID[d.ID] = d
		if curID != "" {
			for _, up := range d.After {
				if strings.TrimSpace(up) == curID {
					autoChained[d.ID] = true
					break
				}
			}
		}
	}

	out := make([]NextSuggestion, 0, len(cleaned))
	for _, s := range cleaned {
		target := enabledByID[s.Drop]
		if target == nil || autoChained[s.Drop] {
			continue
		}
		if curID != "" && s.Drop == curID {
			// Only allow self-suggestion when proposing a distinct extracted sub-target input.
			if s.Input == "" || s.Input == curInput {
				continue
			}
		}
		if s.Title == "" || s.Title == "继续排查 · "+s.Drop {
			s.Title = target.Title
		}
		s.Confirm = target.RequiresSuggestionConfirm(s.Confirm, dispatchSpec != nil && dispatchSpec.IsConfirmOnly(s.Drop))
		if s.Confirm {
			s.Auto = false
		}
		out = append(out, s)
		if len(out) >= maxNextSuggestions {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var (
	reLeakedSingleQuoteTail = regexp.MustCompile(`'\s*,\s*'([a-z_]+)'\s*:`)
	reSingleQuoteKV         = regexp.MustCompile(`'([a-z_]+)'\s*:\s*'([^']*)'`)
)

// RepairCalloutBlock strips malformed single-quoted JSON key-value tails leaked into
// callout Title/Text (e.g. "foo','tone':'danger',") and recovers any embedded tone/text.
func RepairCalloutBlock(b *CardBlock) {
	if b == nil || !strings.EqualFold(strings.TrimSpace(b.Type), "callout") {
		return
	}
	extract := func(src string) (clean string, kv map[string]string) {
		loc := reLeakedSingleQuoteTail.FindStringIndex(src)
		if loc == nil {
			return strings.TrimSpace(src), nil
		}
		clean = strings.TrimSpace(src[:loc[0]])
		clean = strings.TrimRight(clean, `'", `)
		tail := src[loc[0]:]
		kv = make(map[string]string)
		for _, m := range reSingleQuoteKV.FindAllStringSubmatch(tail, -1) {
			if len(m) == 3 {
				kv[strings.ToLower(strings.TrimSpace(m[1]))] = strings.TrimSpace(m[2])
			}
		}
		return clean, kv
	}

	if cleanTitle, kv := extract(b.Title); kv != nil {
		b.Title = cleanTitle
		if b.Tone == "" {
			if t := strings.ToLower(kv["tone"]); t != "" {
				b.Tone = t
			}
		}
		if b.Text == "" {
			if txt := kv["text"]; txt != "" {
				b.Text = txt
			}
		}
	}
	if cleanText, kv := extract(b.Text); kv != nil {
		b.Text = cleanText
		if b.Tone == "" {
			if t := strings.ToLower(kv["tone"]); t != "" {
				b.Tone = t
			}
		}
	}
}

func parsePatchLines(patch string) []DiffLine {
	lines := strings.Split(strings.TrimSpace(patch), "\n")
	out := make([]DiffLine, 0, len(lines))
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "@@"):
			out = append(out, DiffLine{Kind: "hunk", Text: line})
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			out = append(out, DiffLine{Kind: "add", Text: line})
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			out = append(out, DiffLine{Kind: "del", Text: line})
		default:
			out = append(out, DiffLine{Kind: "ctx", Text: line})
		}
		if len(out) >= 120 {
			break
		}
	}
	return out
}

func orderBlocksByDropSpec(blocks []CardBlock, preferred []string) []CardBlock {
	if len(blocks) <= 1 || len(preferred) == 0 {
		return blocks
	}
	used := make([]bool, len(blocks))
	ordered := make([]CardBlock, 0, len(blocks))
	for _, want := range preferred {
		for i, b := range blocks {
			if !used[i] && b.Type == want {
				ordered = append(ordered, b)
				used[i] = true
			}
		}
	}
	for i, b := range blocks {
		if !used[i] {
			ordered = append(ordered, b)
		}
	}
	return ordered
}

// RunWhitelistedAction executes a shell action declared in Drop.Actions within its own PGID.
// Undeclared action IDs fail closed so AI JSON output can never trigger arbitrary shell execution.
func RunWhitelistedAction(ctx context.Context, d *drop.Drop, workDir, actionID string, checkedItems, uncheckedItems []string) (int, string, error) {
	return RunWhitelistedActionWithContext(ctx, d, workDir, actionID, checkedItems, uncheckedItems, "", nil)
}

// RunWhitelistedActionWithContext executes a whitelisted shell action with full card content and global user vars.
func RunWhitelistedActionWithContext(
	ctx context.Context,
	d *drop.Drop,
	workDir, actionID string,
	checkedItems, uncheckedItems []string,
	cardContent string,
	userVars map[string]string,
) (int, string, error) {
	if d == nil {
		return -1, "", errors.New("drop is nil")
	}
	decl, ok := d.Actions[strings.TrimSpace(actionID)]
	if !ok || decl.Kind != "shell" || strings.TrimSpace(decl.Command) == "" {
		return -1, "", fmt.Errorf("action %q is not a whitelisted shell action in %s/DROP.md", actionID, d.ID)
	}
	if workDir == "" {
		workDir = d.CWD
	}
	return runShellActionCommand(ctx, decl.Command, workDir, d.ID, d.Dir, actionID, checkedItems, uncheckedItems, cardContent, userVars)
}

// RunInlineShellActionWithContext executes a trusted local CLI-registered inline shell action on an external sticky card.
func RunInlineShellActionWithContext(
	ctx context.Context,
	rawCommand, workDir, actionID string,
	checkedItems, uncheckedItems []string,
	cardContent string,
	userVars map[string]string,
) (int, string, error) {
	if strings.TrimSpace(rawCommand) == "" {
		return -1, "", fmt.Errorf("inline shell command for action %q is empty", actionID)
	}
	return runShellActionCommand(ctx, rawCommand, workDir, "external", workDir, actionID, checkedItems, uncheckedItems, cardContent, userVars)
}

func runShellActionCommand(
	ctx context.Context,
	rawCommand, workDir, dropID, dropDir, actionID string,
	checkedItems, uncheckedItems []string,
	cardContent string,
	userVars map[string]string,
) (int, string, error) {
	if strings.Contains(rawCommand, "{{checked_items}}") && len(checkedItems) == 0 {
		return -1, "", errors.New("请先在 Checklist 中勾选至少一项")
	}
	if strings.Contains(rawCommand, "{{unchecked_items}}") && len(uncheckedItems) == 0 {
		return -1, "", errors.New("没有未勾选项可执行")
	}
	rawVars := map[string]string{
		"drop_dir": dropDir,
	}
	for k, v := range userVars {
		ck := strings.TrimSpace(k)
		if ck != "" {
			rawVars["vars."+ck] = v
			rawVars[ck] = v
		}
	}
	workDir = expandHomePath(drop.RenderTemplate(workDir, rawVars))
	if workDir == "" {
		workDir = dropDir
	}

	tplVars := map[string]string{
		"checked_items":   shellJoinQuoted(checkedItems),
		"unchecked_items": shellJoinQuoted(uncheckedItems),
		"content":         shellQuoteArg(cardContent),
		"drop_id":         shellQuoteArg(dropID),
		"drop_dir":        shellQuoteArg(dropDir),
		"cwd":             shellQuoteArg(workDir),
	}
	for k, v := range userVars {
		ck := strings.TrimSpace(k)
		if ck != "" {
			tplVars["vars."+ck] = shellQuoteArg(v)
			if _, reserved := tplVars[ck]; !reserved {
				tplVars[ck] = shellQuoteArg(v)
			}
		}
	}
	cmdStr := drop.RenderTemplate(rawCommand, tplVars)

	cmd := exec.Command("/bin/zsh", "-lc", cmdStr)
	if workDir != "" {
		cmd.Dir = workDir
	}
	extra := []string{
		"ONEDROP_DROP_ID=" + dropID,
		"ONEDROP_DROP_DIR=" + dropDir,
		"ONEDROP_ACTION_ID=" + actionID,
		"ONEDROP_CHECKED_ITEMS=" + strings.Join(checkedItems, "\n"),
		"ONEDROP_UNCHECKED_ITEMS=" + strings.Join(uncheckedItems, "\n"),
	}
	if len(cardContent) <= 32*1024 {
		extra = append(extra, "ONEDROP_CONTENT="+cardContent)
	}
	for k, v := range userVars {
		if norm := normalizeEnvIdent(k); norm != "" {
			extra = append(extra, "ONEDROP_VAR_"+norm+"="+v)
		}
	}
	cmd.Env = buildProcessEnv(dropDir, "", extra...)

	runCtx := ctx
	if runCtx == nil {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}
	out, err := StreamCommandPGID(runCtx, cmd, nil)
	out = strings.TrimSpace(out)
	if err == nil {
		return 0, out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), out, err
	}
	return -1, out, err
}

func shellQuoteArg(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func shellJoinQuoted(items []string) string {
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, shellQuoteArg(it))
	}
	return strings.Join(parts, " ")
}
