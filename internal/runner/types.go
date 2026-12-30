package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"onedrop/internal/drop"
)

// Status represents the lifecycle state of a single chip inside a DAG run.
type Status string

const (
	StatusIdle     Status = "idle"
	StatusWaiting  Status = "waiting"  // serial downstream node waiting for upstream PASS/WARN
	StatusRunning  Status = "running"  // currently executing
	StatusPass     Status = "pass"     // succeeded cleanly
	StatusWarn     Status = "warn"     // completed with business alerts or partial degradation
	StatusFail     Status = "fail"     // failed execution, missing prerequisites, or failed verification
	StatusBlocked  Status = "blocked"  // skipped because a serial upstream node failed
	StatusCanceled Status = "canceled" // canceled by user
)

// CardBlockSchemaJSON is the single canonical JSON Schema for one CardBlock element,
// covering 100% of CardBlock and nested item fields (enforced via reflection test).
const CardBlockSchemaJSON = `{"type":"object","properties":{` +
	`"type":{"type":"string"},` +
	`"title":{"type":"string"},` +
	`"tone":{"type":"string"},` +
	`"text":{"type":"string"},` +
	`"language":{"type":"string"},` +
	`"code":{"type":"string"},` +
	`"copy":{"type":"boolean"},` +
	`"diff_title":{"type":"string"},` +
	`"patch":{"type":"string"},` +
	`"image_path":{"type":"string"},` +
	`"caption":{"type":"string"},` +
	`"markdown":{"type":"string"},` +
	`"columns":{"type":"array","items":{"type":"string"}},` +
	`"rows":{"type":"array","items":{"type":"array","items":{"type":"object","properties":{"text":{"type":"string"},"tone":{"type":"string"}},"required":["text"]}}},` +
	`"metrics":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"value":{"type":"string"},"tone":{"type":"string"},"hint":{"type":"string"}},"required":["label","value"]}},` +
	`"bars":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"value":{"type":"number"},"display":{"type":"string"},"tone":{"type":"string"}},"required":["label","value"]}},` +
	`"items":{"type":"array","items":{"type":"object","properties":{"key":{"type":"string"},"value":{"type":"string"},"copy":{"type":"boolean"},"tone":{"type":"string"}},"required":["key","value"]}},` +
	`"links":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"value":{"type":"string"},"kind":{"type":"string"}},"required":["label","value"]}},` +
	`"steps":{"type":"array","items":{"type":"object","properties":{"time":{"type":"string"},"title":{"type":"string"},"detail":{"type":"string"},"tone":{"type":"string"}},"required":["title"]}},` +
	`"checklist":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"text":{"type":"string"},"checked":{"type":"boolean"},"hint":{"type":"string"}},"required":["text"]}},` +
	`"diff_lines":{"type":"array","items":{"type":"object","properties":{"kind":{"type":"string"},"text":{"type":"string"}},"required":["kind","text"]}},` +
	`"actions":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"title":{"type":"string"},"kind":{"type":"string"},"drop":{"type":"string"},"target":{"type":"string"},"tone":{"type":"string"},"confirm":{"type":"boolean"}},"required":["id"]}},` +
	`"quote":{"type":"object","properties":{` +
	`"symbol":{"type":"string"},` +
	`"name":{"type":"string"},` +
	`"market":{"type":"string"},` +
	`"market_color":{"type":"string"},` +
	`"currency":{"type":"string"},` +
	`"status":{"type":"string"},` +
	`"quote_time":{"type":"string"},` +
	`"price":{"type":"number"},` +
	`"prev_close":{"type":"number"},` +
	`"change":{"type":"number"},` +
	`"change_pct":{"type":"number"},` +
	`"open":{"type":"number"},` +
	`"high":{"type":"number"},` +
	`"low":{"type":"number"},` +
	`"volume":{"type":"string"},` +
	`"turnover":{"type":"string"},` +
	`"turnover_rate":{"type":"string"},` +
	`"amplitude":{"type":"string"},` +
	`"pe":{"type":"string"},` +
	`"market_cap":{"type":"string"},` +
	`"stats":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"value":{"type":"string"},"tone":{"type":"string"}},"required":["label","value"]}},` +
	`"intraday":{"type":"array","items":{"type":"object","properties":{"time":{"type":"string"},"price":{"type":"number"},"avg":{"type":"number"},"volume":{"type":"number"}},"required":["time","price"]}},` +
	`"candles":{"type":"array","items":{"type":"object","properties":{"date":{"type":"string"},"open":{"type":"number"},"high":{"type":"number"},"low":{"type":"number"},"close":{"type":"number"},"volume":{"type":"number"}},"required":["date","open","high","low","close"]}}` +
	`},"required":["symbol","name","price"]}` +
	`},"required":["type"]}`

// NextSuggestionSchemaJSON is the canonical JSON Schema for one post-run next-step node suggestion,
// covering 100% of NextSuggestion fields (enforced via reflection test).
const NextSuggestionSchemaJSON = `{"type":"object","properties":{` +
	`"drop":{"type":"string"},` +
	`"title":{"type":"string"},` +
	`"input":{"type":"string"},` +
	`"hint":{"type":"string"},` +
	`"why":{"type":"string"},` +
	`"confirm":{"type":"boolean"},` +
	`"auto":{"type":"boolean"}` +
	`},"required":["drop","title"]}`

// QuickSchemaJSON defines the lightweight structured output contract for mode: quick drops.
const QuickSchemaJSON = `{"type":"object","properties":{"status":{"type":"string","enum":["pass","warn","fail"]},"failure_reason":{"type":"string"},"headline":{"type":"string"},"metric":{"type":"string"},"summary":{"type":"array","items":{"type":"string"}},"content":{"type":"string"},"output_files":{"type":"array","items":{"type":"string"}},"links":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"value":{"type":"string"}},"required":["label","value"]}},"blocks":{"type":"array","items":` + CardBlockSchemaJSON + `},"suggestions":{"type":"array","items":` + NextSuggestionSchemaJSON + `}},"required":["headline","summary"]}`

// VerifiedSchemaJSON defines the strict anti-hallucination verification contract for mode: verified drops.
const VerifiedSchemaJSON = `{"type":"object","properties":{"status":{"type":"string","enum":["pass","warn","fail"]},"failure_reason":{"type":"string"},"headline":{"type":"string"},"metric":{"type":"string"},"summary":{"type":"array","items":{"type":"string"}},"content":{"type":"string"},"checks":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"passed":{"type":"boolean"},"evidence":{"type":"string"}},"required":["id","passed","evidence"]}},"output_files":{"type":"array","items":{"type":"string"}},"links":{"type":"array","items":{"type":"object","properties":{"label":{"type":"string"},"value":{"type":"string"}},"required":["label","value"]}},"blocks":{"type":"array","items":` + CardBlockSchemaJSON + `},"suggestions":{"type":"array","items":` + NextSuggestionSchemaJSON + `}},"required":["headline","checks"]}`

func coerceJSONString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s
	}
	var num json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&num); err == nil {
		return num.String()
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		return strconv.FormatBool(b)
	}
	return ""
}

func coerceJSONBool(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		return b
	}
	var f float64
	if err := json.Unmarshal(trimmed, &f); err == nil {
		return f != 0
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "", "false", "0", "no", "none", "null", "off":
			return false
		default:
			return true
		}
	}
	return false
}

func coerceJSONFloat(raw json.RawMessage) float64 {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0
	}
	var f float64
	if err := json.Unmarshal(trimmed, &f); err == nil {
		return f
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		clean := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
		if v, err := strconv.ParseFloat(clean, 64); err == nil {
			return v
		}
	}
	return 0
}

// CheckResult records the verdict and evidence for one verified criterion (V1..Vn).
type CheckResult struct {
	ID       string `json:"id"`
	Label    string `json:"label,omitempty"`
	Passed   bool   `json:"passed"`
	Evidence string `json:"evidence"`
}

func (c *CheckResult) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID       json.RawMessage `json:"id"`
		Label    json.RawMessage `json:"label"`
		Passed   json.RawMessage `json:"passed"`
		Evidence json.RawMessage `json:"evidence"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.ID = coerceJSONString(raw.ID)
	c.Label = coerceJSONString(raw.Label)
	c.Passed = coerceJSONBool(raw.Passed)
	c.Evidence = coerceJSONString(raw.Evidence)
	return nil
}

// ArtifactLink holds a copyable link, commit hash, or artifact path.
type ArtifactLink struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

func (a *ArtifactLink) UnmarshalJSON(data []byte) error {
	var raw struct {
		Label json.RawMessage `json:"label"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	a.Label = coerceJSONString(raw.Label)
	a.Value = coerceJSONString(raw.Value)
	return nil
}

// MetricItem represents a single KPI tile in a "metrics" CardBlock.
type MetricItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"` // green | amber | red | blue | purple | neutral
	Hint  string `json:"hint,omitempty"`
}

func (m *MetricItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Label json.RawMessage `json:"label"`
		Value json.RawMessage `json:"value"`
		Tone  json.RawMessage `json:"tone"`
		Hint  json.RawMessage `json:"hint"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	m.Label = coerceJSONString(raw.Label)
	m.Value = coerceJSONString(raw.Value)
	m.Tone = coerceJSONString(raw.Tone)
	m.Hint = coerceJSONString(raw.Hint)
	return nil
}

// BarItem represents a single normalized horizontal bar in a "bars" CardBlock.
type BarItem struct {
	Label   string  `json:"label"`
	Value   float64 `json:"value"`             // 0..1 normalized or positive scalar
	Display string  `json:"display,omitempty"` // formatted trailing label (e.g. "45%")
	Tone    string  `json:"tone,omitempty"`
}

func (b *BarItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Label   json.RawMessage `json:"label"`
		Value   json.RawMessage `json:"value"`
		Display json.RawMessage `json:"display"`
		Tone    json.RawMessage `json:"tone"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	b.Label = coerceJSONString(raw.Label)
	b.Value = coerceJSONFloat(raw.Value)
	b.Display = coerceJSONString(raw.Display)
	b.Tone = coerceJSONString(raw.Tone)
	return nil
}

// TableCell represents one cell in a "table" CardBlock, accepting either a JSON scalar or {text,tone}.
type TableCell struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
}

// UnmarshalJSON decodes either a plain JSON scalar (string/number/bool) or a {text,tone} object.
func (c *TableCell) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] != '{' {
		c.Text = coerceJSONString(trimmed)
		return nil
	}
	var obj struct {
		Text json.RawMessage `json:"text"`
		Tone json.RawMessage `json:"tone"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		c.Text = coerceJSONString(obj.Text)
		c.Tone = strings.ToLower(strings.TrimSpace(coerceJSONString(obj.Tone)))
		return nil
	}
	return nil
}

// KVItem represents one key-value pair in a "kv" CardBlock.
type KVItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Copy  bool   `json:"copy,omitempty"`
	Tone  string `json:"tone,omitempty"`
}

func (k *KVItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Key   json.RawMessage `json:"key"`
		Value json.RawMessage `json:"value"`
		Copy  json.RawMessage `json:"copy"`
		Tone  json.RawMessage `json:"tone"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	k.Key = coerceJSONString(raw.Key)
	k.Value = coerceJSONString(raw.Value)
	k.Copy = coerceJSONBool(raw.Copy)
	k.Tone = coerceJSONString(raw.Tone)
	return nil
}

// LinkItem represents a clickable path, URL, or identifier in a "links" CardBlock.
type LinkItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Kind  string `json:"kind,omitempty"` // url | file | copy
}

func (l *LinkItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Label json.RawMessage `json:"label"`
		Value json.RawMessage `json:"value"`
		Kind  json.RawMessage `json:"kind"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	l.Label = coerceJSONString(raw.Label)
	l.Value = coerceJSONString(raw.Value)
	l.Kind = coerceJSONString(raw.Kind)
	return nil
}

// TimelineItem represents one chronological event in a "timeline" CardBlock.
type TimelineItem struct {
	Time   string `json:"time,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Tone   string `json:"tone,omitempty"`
}

func (t *TimelineItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		Time   json.RawMessage `json:"time"`
		Title  json.RawMessage `json:"title"`
		Detail json.RawMessage `json:"detail"`
		Tone   json.RawMessage `json:"tone"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	t.Time = coerceJSONString(raw.Time)
	t.Title = coerceJSONString(raw.Title)
	t.Detail = coerceJSONString(raw.Detail)
	t.Tone = coerceJSONString(raw.Tone)
	return nil
}

// ChecklistItem represents an interactive checkbox row in a "checklist" CardBlock.
type ChecklistItem struct {
	ID      string `json:"id,omitempty"`
	Text    string `json:"text"`
	Checked bool   `json:"checked,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

func (c *ChecklistItem) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID      json.RawMessage `json:"id"`
		Text    json.RawMessage `json:"text"`
		Checked json.RawMessage `json:"checked"`
		Hint    json.RawMessage `json:"hint"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.ID = coerceJSONString(raw.ID)
	c.Text = coerceJSONString(raw.Text)
	c.Checked = coerceJSONBool(raw.Checked)
	c.Hint = coerceJSONString(raw.Hint)
	return nil
}

// DiffLine represents a single line inside a "diff" CardBlock.
type DiffLine struct {
	Kind string `json:"kind"` // ctx | add | del | hunk
	Text string `json:"text"`
}

func (d *DiffLine) UnmarshalJSON(data []byte) error {
	var raw struct {
		Kind json.RawMessage `json:"kind"`
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	d.Kind = coerceJSONString(raw.Kind)
	d.Text = coerceJSONString(raw.Text)
	return nil
}

// BlockAction represents one action button inside an "actions" CardBlock.
// Note: shell commands MUST resolve via Drop.Actions[ID]; arbitrary shell strings in JSON are ignored.
type BlockAction struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Kind    string `json:"kind,omitempty"`   // shell | rerun | run_drop | copy | copy_checked | copy_unchecked | open
	Drop    string `json:"drop,omitempty"`   // target drop ID for run_drop
	Target  string `json:"target,omitempty"` // path/URL/payload for open/copy
	Tone    string `json:"tone,omitempty"`   // primary | ghost | danger
	Confirm bool   `json:"confirm,omitempty"`
}

func (b *BlockAction) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID      json.RawMessage `json:"id"`
		Title   json.RawMessage `json:"title"`
		Kind    json.RawMessage `json:"kind"`
		Drop    json.RawMessage `json:"drop"`
		Target  json.RawMessage `json:"target"`
		Tone    json.RawMessage `json:"tone"`
		Confirm json.RawMessage `json:"confirm"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	b.ID = coerceJSONString(raw.ID)
	b.Title = coerceJSONString(raw.Title)
	b.Kind = coerceJSONString(raw.Kind)
	b.Drop = coerceJSONString(raw.Drop)
	b.Target = coerceJSONString(raw.Target)
	b.Tone = coerceJSONString(raw.Tone)
	b.Confirm = coerceJSONBool(raw.Confirm)
	return nil
}

// QuotePoint represents one intraday time-price sample for a "quote" CardBlock.
type QuotePoint struct {
	Time   string  `json:"time"`             // e.g. "09:30", "14:55"
	Price  float64 `json:"price"`            // trade price
	Avg    float64 `json:"avg,omitempty"`    // optional VWAP / average line
	Volume float64 `json:"volume,omitempty"` // interval volume
}

func (q *QuotePoint) UnmarshalJSON(data []byte) error {
	var raw struct {
		Time   json.RawMessage `json:"time"`
		Price  json.RawMessage `json:"price"`
		Avg    json.RawMessage `json:"avg"`
		Volume json.RawMessage `json:"volume"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	q.Time = coerceJSONString(raw.Time)
	q.Price = coerceJSONFloat(raw.Price)
	q.Avg = coerceJSONFloat(raw.Avg)
	q.Volume = coerceJSONFloat(raw.Volume)
	return nil
}

// QuoteCandle represents one OHLCV daily bar for a "quote" CardBlock.
type QuoteCandle struct {
	Date   string  `json:"date"` // e.g. "2026-12-14" or "12-14"
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume float64 `json:"volume,omitempty"`
}

func (c *QuoteCandle) UnmarshalJSON(data []byte) error {
	var raw struct {
		Date   json.RawMessage `json:"date"`
		Open   json.RawMessage `json:"open"`
		High   json.RawMessage `json:"high"`
		Low    json.RawMessage `json:"low"`
		Close  json.RawMessage `json:"close"`
		Volume json.RawMessage `json:"volume"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Date = coerceJSONString(raw.Date)
	c.Open = coerceJSONFloat(raw.Open)
	c.High = coerceJSONFloat(raw.High)
	c.Low = coerceJSONFloat(raw.Low)
	c.Close = coerceJSONFloat(raw.Close)
	c.Volume = coerceJSONFloat(raw.Volume)
	return nil
}

// QuoteStat represents one compact metric item in the quote stats strip.
type QuoteStat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"` // optional up|down|flat|amber
}

func (s *QuoteStat) UnmarshalJSON(data []byte) error {
	var raw struct {
		Label json.RawMessage `json:"label"`
		Value json.RawMessage `json:"value"`
		Tone  json.RawMessage `json:"tone"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Label = coerceJSONString(raw.Label)
	s.Value = coerceJSONString(raw.Value)
	s.Tone = coerceJSONString(raw.Tone)
	return nil
}

// QuoteBlock carries real-time market quote data and optional intraday/daily series for native Metal rendering.
type QuoteBlock struct {
	Symbol       string        `json:"symbol"`                  // e.g. "600519.SH"
	Name         string        `json:"name"`                    // e.g. "贵州茅台"
	Market       string        `json:"market,omitempty"`        // e.g. "A股 · 深证主板"
	MarketColor  string        `json:"market_color,omitempty"`  // "cn" (red up/green down) | "us" (green up/red down)
	Currency     string        `json:"currency,omitempty"`      // e.g. "CNY" | "HKD" | "USD"
	Status       string        `json:"status,omitempty"`        // e.g. "交易中" | "已收盘"
	QuoteTime    string        `json:"quote_time,omitempty"`    // e.g. "15:00:03" or "2026-12-14 15:00"
	Price        float64       `json:"price"`                   // latest price
	PrevClose    float64       `json:"prev_close,omitempty"`    // previous close (dashed reference line)
	Change       float64       `json:"change,omitempty"`        // price delta
	ChangePct    float64       `json:"change_pct,omitempty"`    // percent delta, e.g. -2.81
	Open         float64       `json:"open,omitempty"`          // today open
	High         float64       `json:"high,omitempty"`          // day high
	Low          float64       `json:"low,omitempty"`           // day low
	Volume       string        `json:"volume,omitempty"`        // formatted e.g. "277.7万手"
	Turnover     string        `json:"turnover,omitempty"`      // formatted e.g. "38.62亿"
	TurnoverRate string        `json:"turnover_rate,omitempty"` // e.g. "41.98%"
	Amplitude    string        `json:"amplitude,omitempty"`     // e.g. "16.24%"
	PE           string        `json:"pe,omitempty"`            // e.g. "亏损" or "42.8"
	MarketCap    string        `json:"market_cap,omitempty"`    // e.g. "91.43亿"
	Stats        []QuoteStat   `json:"stats,omitempty"`         // optional custom/extra stat strip
	Intraday     []QuotePoint  `json:"intraday,omitempty"`      // intraday minute series
	Candles      []QuoteCandle `json:"candles,omitempty"`       // recent daily OHLCV candles
}

func (q *QuoteBlock) UnmarshalJSON(data []byte) error {
	var raw struct {
		Symbol       json.RawMessage   `json:"symbol"`
		Name         json.RawMessage   `json:"name"`
		Market       json.RawMessage   `json:"market"`
		MarketColor  json.RawMessage   `json:"market_color"`
		Currency     json.RawMessage   `json:"currency"`
		Status       json.RawMessage   `json:"status"`
		QuoteTime    json.RawMessage   `json:"quote_time"`
		Price        json.RawMessage   `json:"price"`
		PrevClose    json.RawMessage   `json:"prev_close"`
		Change       json.RawMessage   `json:"change"`
		ChangePct    json.RawMessage   `json:"change_pct"`
		Open         json.RawMessage   `json:"open"`
		High         json.RawMessage   `json:"high"`
		Low          json.RawMessage   `json:"low"`
		Volume       json.RawMessage   `json:"volume"`
		Turnover     json.RawMessage   `json:"turnover"`
		TurnoverRate json.RawMessage   `json:"turnover_rate"`
		Amplitude    json.RawMessage   `json:"amplitude"`
		PE           json.RawMessage   `json:"pe"`
		MarketCap    json.RawMessage   `json:"market_cap"`
		Stats        []json.RawMessage `json:"stats"`
		Intraday     []json.RawMessage `json:"intraday"`
		Candles      []json.RawMessage `json:"candles"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	q.Symbol = coerceJSONString(raw.Symbol)
	q.Name = coerceJSONString(raw.Name)
	q.Market = coerceJSONString(raw.Market)
	q.MarketColor = strings.ToLower(strings.TrimSpace(coerceJSONString(raw.MarketColor)))
	q.Currency = coerceJSONString(raw.Currency)
	q.Status = coerceJSONString(raw.Status)
	q.QuoteTime = coerceJSONString(raw.QuoteTime)
	q.Price = coerceJSONFloat(raw.Price)
	q.PrevClose = coerceJSONFloat(raw.PrevClose)
	q.Change = coerceJSONFloat(raw.Change)
	q.ChangePct = coerceJSONFloat(raw.ChangePct)
	q.Open = coerceJSONFloat(raw.Open)
	q.High = coerceJSONFloat(raw.High)
	q.Low = coerceJSONFloat(raw.Low)
	q.Volume = coerceJSONString(raw.Volume)
	q.Turnover = coerceJSONString(raw.Turnover)
	q.TurnoverRate = coerceJSONString(raw.TurnoverRate)
	q.Amplitude = coerceJSONString(raw.Amplitude)
	q.PE = coerceJSONString(raw.PE)
	q.MarketCap = coerceJSONString(raw.MarketCap)
	for _, sr := range raw.Stats {
		var st QuoteStat
		if err := json.Unmarshal(sr, &st); err == nil {
			q.Stats = append(q.Stats, st)
		}
	}
	for _, pr := range raw.Intraday {
		var pt QuotePoint
		if err := json.Unmarshal(pr, &pt); err == nil {
			q.Intraday = append(q.Intraday, pt)
		}
	}
	for _, cr := range raw.Candles {
		var cd QuoteCandle
		if err := json.Unmarshal(cr, &cd); err == nil {
			q.Candles = append(q.Candles, cd)
		}
	}
	return nil
}

// CardBlock is one structured visual component rendered natively on Desktop Stickies and Focus Panel.
type CardBlock struct {
	Type      string          `json:"type"` // metrics|bars|table|kv|snippet|links|callout|timeline|checklist|diff|image|actions|markdown|quote
	Title     string          `json:"title,omitempty"`
	Metrics   []MetricItem    `json:"metrics,omitempty"`
	Bars      []BarItem       `json:"bars,omitempty"`
	Columns   []string        `json:"columns,omitempty"`
	Rows      [][]TableCell   `json:"rows,omitempty"`
	Items     []KVItem        `json:"items,omitempty"`
	Language  string          `json:"language,omitempty"`
	Code      string          `json:"code,omitempty"`
	Copy      bool            `json:"copy,omitempty"`
	Links     []LinkItem      `json:"links,omitempty"`
	Tone      string          `json:"tone,omitempty"`
	Text      string          `json:"text,omitempty"`
	Steps     []TimelineItem  `json:"steps,omitempty"`
	Checklist []ChecklistItem `json:"checklist,omitempty"`
	DiffTitle string          `json:"diff_title,omitempty"`
	Patch     string          `json:"patch,omitempty"`
	DiffLines []DiffLine      `json:"diff_lines,omitempty"`
	ImagePath string          `json:"image_path,omitempty"`
	Caption   string          `json:"caption,omitempty"`
	Actions   []BlockAction   `json:"actions,omitempty"`
	Markdown  string          `json:"markdown,omitempty"`
	Quote     *QuoteBlock     `json:"quote,omitempty"`
}

func (b *CardBlock) UnmarshalJSON(data []byte) error {
	var raw struct {
		Type      json.RawMessage   `json:"type"`
		Title     json.RawMessage   `json:"title"`
		Metrics   []json.RawMessage `json:"metrics"`
		Bars      []json.RawMessage `json:"bars"`
		Columns   []json.RawMessage `json:"columns"`
		Rows      []json.RawMessage `json:"rows"`
		Items     []json.RawMessage `json:"items"`
		Language  json.RawMessage   `json:"language"`
		Code      json.RawMessage   `json:"code"`
		Copy      json.RawMessage   `json:"copy"`
		Links     []json.RawMessage `json:"links"`
		Tone      json.RawMessage   `json:"tone"`
		Text      json.RawMessage   `json:"text"`
		Steps     []json.RawMessage `json:"steps"`
		Checklist []json.RawMessage `json:"checklist"`
		DiffTitle json.RawMessage   `json:"diff_title"`
		Patch     json.RawMessage   `json:"patch"`
		DiffLines []json.RawMessage `json:"diff_lines"`
		ImagePath json.RawMessage   `json:"image_path"`
		Caption   json.RawMessage   `json:"caption"`
		Actions   []json.RawMessage `json:"actions"`
		Markdown  json.RawMessage   `json:"markdown"`
		Quote     json.RawMessage   `json:"quote"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	b.Type = coerceJSONString(raw.Type)
	b.Title = coerceJSONString(raw.Title)
	b.Language = coerceJSONString(raw.Language)
	b.Code = coerceJSONString(raw.Code)
	b.Copy = coerceJSONBool(raw.Copy)
	b.Tone = coerceJSONString(raw.Tone)
	b.Text = coerceJSONString(raw.Text)
	b.DiffTitle = coerceJSONString(raw.DiffTitle)
	b.Patch = coerceJSONString(raw.Patch)
	b.ImagePath = coerceJSONString(raw.ImagePath)
	b.Caption = coerceJSONString(raw.Caption)
	b.Markdown = coerceJSONString(raw.Markdown)

	for _, col := range raw.Columns {
		b.Columns = append(b.Columns, coerceJSONString(col))
	}
	for _, rowRaw := range raw.Rows {
		var cellsRaw []json.RawMessage
		if err := json.Unmarshal(rowRaw, &cellsRaw); err == nil {
			row := make([]TableCell, 0, len(cellsRaw))
			for _, cr := range cellsRaw {
				var cell TableCell
				if err := json.Unmarshal(cr, &cell); err == nil {
					row = append(row, cell)
				}
			}
			b.Rows = append(b.Rows, row)
		}
	}
	for _, mr := range raw.Metrics {
		var it MetricItem
		if err := json.Unmarshal(mr, &it); err == nil {
			b.Metrics = append(b.Metrics, it)
		}
	}
	for _, br := range raw.Bars {
		var it BarItem
		if err := json.Unmarshal(br, &it); err == nil {
			b.Bars = append(b.Bars, it)
		}
	}
	for _, ir := range raw.Items {
		var it KVItem
		if err := json.Unmarshal(ir, &it); err == nil {
			b.Items = append(b.Items, it)
		}
	}
	for _, lr := range raw.Links {
		var it LinkItem
		if err := json.Unmarshal(lr, &it); err == nil {
			b.Links = append(b.Links, it)
		}
	}
	for _, sr := range raw.Steps {
		var it TimelineItem
		if err := json.Unmarshal(sr, &it); err == nil {
			b.Steps = append(b.Steps, it)
		}
	}
	for _, cr := range raw.Checklist {
		var it ChecklistItem
		if err := json.Unmarshal(cr, &it); err == nil {
			b.Checklist = append(b.Checklist, it)
		}
	}
	for _, dr := range raw.DiffLines {
		var it DiffLine
		if err := json.Unmarshal(dr, &it); err == nil {
			b.DiffLines = append(b.DiffLines, it)
		}
	}
	for _, ar := range raw.Actions {
		var it BlockAction
		if err := json.Unmarshal(ar, &it); err == nil {
			b.Actions = append(b.Actions, it)
		}
	}
	if qt := bytes.TrimSpace(raw.Quote); len(qt) > 0 && !bytes.Equal(qt, []byte("null")) {
		var qb QuoteBlock
		if err := json.Unmarshal(qt, &qb); err == nil {
			b.Quote = &qb
		}
	}
	return nil
}

// NextSuggestion proposes a context-carrying follow-up node execution after a chip completes
// (Claude suggestion / Codex Tab relay bar).
type NextSuggestion struct {
	Drop    string `json:"drop"`              // target registered node ID
	Title   string `json:"title"`             // concise actionable pill label
	Input   string `json:"input,omitempty"`   // extracted targeted input passed to downstream node
	Hint    string `json:"hint,omitempty"`    // optional downstream DispatchHint focus instruction
	Why     string `json:"why,omitempty"`     // 1-line rationale shown on hover / Tab preview
	Confirm bool   `json:"confirm,omitempty"` // true when high-risk execution requires user confirmation first
	Auto    bool   `json:"auto,omitempty"`    // true when an auto_relay node delegates/resumes automatically without manual click
}

func (s *NextSuggestion) UnmarshalJSON(data []byte) error {
	var raw struct {
		Drop    json.RawMessage `json:"drop"`
		DropID  json.RawMessage `json:"drop_id"`
		Node    json.RawMessage `json:"node"`
		Title   json.RawMessage `json:"title"`
		Label   json.RawMessage `json:"label"`
		Input   json.RawMessage `json:"input"`
		Target  json.RawMessage `json:"target"`
		Hint    json.RawMessage `json:"hint"`
		Why     json.RawMessage `json:"why"`
		Reason  json.RawMessage `json:"reason"`
		Confirm json.RawMessage `json:"confirm"`
		Auto    json.RawMessage `json:"auto"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Drop = strings.TrimSpace(coerceJSONString(raw.Drop))
	if s.Drop == "" {
		s.Drop = strings.TrimSpace(coerceJSONString(raw.DropID))
	}
	if s.Drop == "" {
		s.Drop = strings.TrimSpace(coerceJSONString(raw.Node))
	}
	s.Title = strings.TrimSpace(coerceJSONString(raw.Title))
	if s.Title == "" {
		s.Title = strings.TrimSpace(coerceJSONString(raw.Label))
	}
	s.Input = strings.TrimSpace(coerceJSONString(raw.Input))
	if s.Input == "" {
		s.Input = strings.TrimSpace(coerceJSONString(raw.Target))
	}
	s.Hint = strings.TrimSpace(coerceJSONString(raw.Hint))
	s.Why = strings.TrimSpace(coerceJSONString(raw.Why))
	if s.Why == "" {
		s.Why = strings.TrimSpace(coerceJSONString(raw.Reason))
	}
	s.Confirm = coerceJSONBool(raw.Confirm)
	s.Auto = coerceJSONBool(raw.Auto)
	return nil
}

// DropResult is the authoritative Go-evaluated outcome of running one chip.
type DropResult struct {
	Passed         bool             `json:"passed"`
	Status         string           `json:"status"` // "pass" | "fail"
	Headline       string           `json:"headline"`
	Metric         string           `json:"metric,omitempty"`
	Summary        []string         `json:"summary,omitempty"`
	Content        string           `json:"content,omitempty"`
	OutputFiles    []string         `json:"output_files,omitempty"`
	Links          []ArtifactLink   `json:"links,omitempty"`
	Blocks         []CardBlock      `json:"blocks,omitempty"`
	Suggestions    []NextSuggestion `json:"suggestions,omitempty"`
	Checks         []CheckResult    `json:"checks,omitempty"`
	ScriptExitCode *int             `json:"script_exit_code,omitempty"`
	ScriptOutput   string           `json:"script_output,omitempty"`
	FailureReason  string           `json:"failure_reason,omitempty"`
}

// StepEvent captures one concise milestone emitted during chip execution.
type StepEvent struct {
	At   time.Duration
	Text string
}

// SubAgentEvent tracks one sub-agent call launched inside a `workflow.py` multi-agent orchestration.
type SubAgentEvent struct {
	ID      string
	Phase   string
	Role    string
	Engine  string
	Model   string
	Status  Status
	Elapsed time.Duration
	Summary string
}

// EngineDefaults configures per-engine default model and execution permission in config.yaml.
type EngineDefaults struct {
	Model      string `yaml:"model,omitempty" json:"model,omitempty"`
	Permission string `yaml:"permission,omitempty" json:"permission,omitempty"` // readonly | controlled | full
}

// RunOptions holds platform defaults configured in OneDrop.
// DecisionAgent / DecisionModel power platform-level routing decisions, creating nodes,
// and AI node edits, independent of each node's own DROP.md engine/model configuration.
type RunOptions struct {
	DecisionAgent     string                    // "claude" | "codex" | "grok" | "agy" (empty -> DefaultAgent)
	DecisionModel     string                    // empty -> CLI default model for DecisionAgent
	DefaultAgent      string                    // fallback when a DROP.md omits engine ("claude" | "codex" | "grok" | "agy")
	Model             string                    // fallback model when a DROP.md omits model
	DefaultPermission string                    // optional global default permission ("readonly" | "controlled" | "full")
	Engines           map[string]EngineDefaults // optional per-engine default model & permission
	Vars              map[string]string         // optional user-defined global variables (injected as {{vars.k}} / ONEDROP_VAR_K)
	DefaultWorkDir    string                    // fallback cwd when a DROP.md omits cwd (empty -> ~/.onedrop/workspace)
	KeepSession       bool                      // false (default) -> zero-trace external CLI; all logs stay in ~/.onedrop/logs/
}

// DecisionResult is the structured routing verdict returned by the Platform Decision Agent.
type DecisionResult struct {
	Action  string            `json:"action"`             // "run" | "none"
	NodeIDs []string          `json:"node_ids,omitempty"` // validated enabled node IDs (flattened in execution order)
	Stages  [][]string        `json:"stages,omitempty"`   // multi-stage parallel/serial plan, e.g. [["a","b"],["c"]]
	Hints   map[string]string `json:"hints,omitempty"`    // optional per-node sub-task focus hint
	Confirm bool              `json:"confirm,omitempty"`  // true when confirmation preview is required before running
	Reason  string            `json:"reason,omitempty"`   // concise Chinese explanation
}

// EffectiveStages returns Stages when non-empty, otherwise wraps NodeIDs as a single parallel stage.
func (d *DecisionResult) EffectiveStages() [][]string {
	if d == nil {
		return nil
	}
	if norm := drop.NormalizeStages(d.Stages); len(norm) > 0 {
		return norm
	}
	if len(d.NodeIDs) > 0 {
		return drop.NormalizeStages([][]string{d.NodeIDs})
	}
	return nil
}

// RunRequest describes one isolated chip execution inside a DAG plan.
type RunRequest struct {
	PlanID          string
	RunID           string
	Drop            *drop.Drop
	Input           drop.DropInput
	InputFile       string // resolved path to dropped file OR materialized temp file for long text
	InputText       string // raw text / clipboard payload
	DispatchHint    string // optional per-node sub-task focus hint injected by Smart Dispatch
	PrevOutput      string // upstream serial node's summary/content (empty for Layer 0)
	PrevFile        string // upstream serial node's primary output file (empty if none)
	OutDir          string // isolated per-run artifact directory for generated output files
	WorkDir         string
	SessionID       string
	ResumeSessionID string // non-empty when continuing an existing external CLI session
	Model           string
	Permission      string // effective permission ("readonly" | "controlled" | "full"); falls back to Drop.Permission
	KeepSession     bool
	Params          map[string]string
	Vars            map[string]string    // global user variables from config.yaml
	RegistryPath    string               // path to ~/.onedrop/registry.yaml when available
	NeighborCatalog string               // compact sibling registry snapshot for autonomous next-node decisions
	NeighborEntries []drop.RegistryEntry // structured sibling registry exposed to workflow.py / onedrop_sdk
	SchemaOverride  string               // optional JSON schema override (used by ForgeDrop & workflow sub-agents)
	OnSubAgent      func(SubAgentEvent)  // optional live callback for workflow sub-agent cards
	OnSessionID     func(string)         // optional callback reporting the external CLI's assigned session ID
	OnUsage         func(TokenUsage)     // optional callback reporting sub-agent token usage (workflow)
}

// EffectivePermission returns the resolved execution permission for req.
func (r RunRequest) EffectivePermission() string {
	if p := normalizePermission(r.Permission); p != "" {
		return p
	}
	if r.Drop != nil {
		if p := normalizePermission(r.Drop.Permission); p != "" {
			return p
		}
	}
	return "readonly"
}

func normalizePermission(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "readonly", "controlled", "full":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

// NodeUpdate streams live state transitions for one node inside an active DAG plan.
type NodeUpdate struct {
	PlanID      string
	RunID       string
	DropID      string
	Layer       int
	Status      Status
	Elapsed     time.Duration
	Step        *StepEvent
	SubAgent    *SubAgentEvent
	Result      *DropResult
	LogPath     string // OneDrop local run log under ~/.onedrop/logs/
	RawTail     string
	Error       string
	AgentUsed   string
	ModelUsed   string
	SessionMode drop.SessionMode
	SessionID   string
	SessionTurn int
}

// Adapter executes a single chip against a shell script or headless Agent CLI.
type Adapter interface {
	Name() string
	Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) (output []byte, rawLog string, err error)
}

// ModelPingResult reports a zero-footprint connectivity check for an Agent + Model route.
type ModelPingResult struct {
	Agent   string        `json:"agent"`
	Model   string        `json:"model,omitempty"`
	Reply   string        `json:"reply,omitempty"`
	Elapsed time.Duration `json:"elapsed"`
	OK      bool          `json:"ok"`
	ErrText string        `json:"err_text,omitempty"`
}
