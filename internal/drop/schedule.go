package drop

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule represents one compiled 5-field wall-clock schedule (minute hour dom month dow).
type CronSchedule struct {
	mins    [60]bool
	hours   [24]bool
	doms    [32]bool // 1..31
	months  [13]bool // 1..12
	dows    [7]bool  // 0=Sun..6=Sat
	domWild bool
	dowWild bool
}

var weekdayAliases = map[string][]int{
	"sun":       {0},
	"sunday":    {0},
	"mon":       {1},
	"monday":    {1},
	"tue":       {2},
	"tuesday":   {2},
	"wed":       {3},
	"wednesday": {3},
	"thu":       {4},
	"thursday":  {4},
	"fri":       {5},
	"friday":    {5},
	"sat":       {6},
	"saturday":  {6},
	"daily":     {0, 1, 2, 3, 4, 5, 6},
	"everyday":  {0, 1, 2, 3, 4, 5, 6},
	"weekday":   {1, 2, 3, 4, 5},
	"weekdays":  {1, 2, 3, 4, 5},
	"workday":   {1, 2, 3, 4, 5},
	"workdays":  {1, 2, 3, 4, 5},
	"weekend":   {0, 6},
	"weekends":  {0, 6},
}

// ParseCron compiles a standard 5-field cron expression ("min hour dom month dow").
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron must have 5 fields (min hour dom month dow), got %q", expr)
	}
	var cs CronSchedule
	if err := parseCronField(fields[0], 0, 59, nil, cs.mins[:]); err != nil {
		return nil, fmt.Errorf("cron minute %q: %w", fields[0], err)
	}
	if err := parseCronField(fields[1], 0, 23, nil, cs.hours[:]); err != nil {
		return nil, fmt.Errorf("cron hour %q: %w", fields[1], err)
	}
	cs.domWild = fields[2] == "*"
	if err := parseCronField(fields[2], 1, 31, nil, cs.doms[:]); err != nil {
		return nil, fmt.Errorf("cron day-of-month %q: %w", fields[2], err)
	}
	if err := parseCronField(fields[3], 1, 12, nil, cs.months[:]); err != nil {
		return nil, fmt.Errorf("cron month %q: %w", fields[3], err)
	}
	cs.dowWild = fields[4] == "*"
	dowNames := map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
	if err := parseCronField(fields[4], 0, 7, dowNames, cs.dows[:]); err != nil {
		return nil, fmt.Errorf("cron day-of-week %q: %w", fields[4], err)
	}
	return &cs, nil
}

func parseCronField(field string, minVal, maxVal int, names map[string]int, dst []bool) error {
	for _, part := range strings.Split(field, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			return fmt.Errorf("empty list item")
		}
		step := 1
		if idx := strings.IndexByte(part, '/'); idx >= 0 {
			s, err := strconv.Atoi(strings.TrimSpace(part[idx+1:]))
			if err != nil || s <= 0 {
				return fmt.Errorf("invalid step in %q", part)
			}
			step = s
			part = strings.TrimSpace(part[:idx])
		}
		var lo, hi int
		switch {
		case part == "*" || part == "":
			lo, hi = minVal, maxVal
			if maxVal == 7 && len(dst) == 7 {
				hi = 6
			}
		case strings.Contains(part, "-"):
			bounds := strings.SplitN(part, "-", 2)
			a, err := parseCronAtom(bounds[0], minVal, maxVal, names)
			if err != nil {
				return err
			}
			b, err := parseCronAtom(bounds[1], minVal, maxVal, names)
			if err != nil {
				return err
			}
			if a > b {
				return fmt.Errorf("range %d-%d out of order", a, b)
			}
			lo, hi = a, b
		default:
			v, err := parseCronAtom(part, minVal, maxVal, names)
			if err != nil {
				return err
			}
			lo, hi = v, v
		}
		for v := lo; v <= hi; v += step {
			idx := v
			if maxVal == 7 && idx == 7 {
				idx = 0
			}
			if idx < 0 || idx >= len(dst) {
				return fmt.Errorf("value %d out of bounds", v)
			}
			dst[idx] = true
		}
	}
	return nil
}

func parseCronAtom(tok string, minVal, maxVal int, names map[string]int) (int, error) {
	tok = strings.ToLower(strings.TrimSpace(tok))
	if names != nil {
		if v, ok := names[tok]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(tok)
	if err != nil || v < minVal || v > maxVal {
		return 0, fmt.Errorf("invalid value %q (want %d..%d)", tok, minVal, maxVal)
	}
	return v, nil
}

// ParseAt compiles human-readable time shorthand such as:
// "09:00", "09:00,18:00", "weekdays 09:30", "fri 17:30", "mon,wed,fri 08:45".
func ParseAt(spec string) ([]*CronSchedule, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	var out []*CronSchedule
	for _, clause := range strings.Split(spec, ";") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		tokens := strings.Fields(clause)
		var dows []int
		timeSpec := ""
		switch len(tokens) {
		case 1:
			dows = []int{0, 1, 2, 3, 4, 5, 6}
			timeSpec = tokens[0]
		case 2:
			dayPart := strings.ToLower(tokens[0])
			for _, dTok := range strings.Split(dayPart, ",") {
				dTok = strings.TrimSpace(dTok)
				vals, ok := weekdayAliases[dTok]
				if !ok {
					return nil, fmt.Errorf("invalid watch.at day selector %q", dTok)
				}
				dows = append(dows, vals...)
			}
			timeSpec = tokens[1]
		default:
			return nil, fmt.Errorf("invalid watch.at expression %q (try \"09:00\" or \"weekdays 09:30\")", clause)
		}

		for _, hm := range strings.Split(timeSpec, ",") {
			hm = strings.TrimSpace(hm)
			parts := strings.SplitN(hm, ":", 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid watch.at time %q (want HH:MM)", hm)
			}
			hour, err1 := strconv.Atoi(parts[0])
			minute, err2 := strconv.Atoi(parts[1])
			if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
				return nil, fmt.Errorf("invalid watch.at time %q (want 00:00..23:59)", hm)
			}
			var cs CronSchedule
			cs.mins[minute] = true
			cs.hours[hour] = true
			for d := 1; d <= 31; d++ {
				cs.doms[d] = true
			}
			for m := 1; m <= 12; m++ {
				cs.months[m] = true
			}
			for _, w := range dows {
				cs.dows[w] = true
			}
			cs.domWild = true
			cs.dowWild = len(dows) >= 7
			out = append(out, &cs)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty watch.at expression")
	}
	return out, nil
}

// Matches reports whether t (truncated to minute) matches this CronSchedule.
func (cs *CronSchedule) Matches(t time.Time) bool {
	if cs == nil {
		return false
	}
	if !cs.months[int(t.Month())] || !cs.hours[t.Hour()] || !cs.mins[t.Minute()] {
		return false
	}
	domOK := cs.doms[t.Day()]
	dowOK := cs.dows[int(t.Weekday())]
	if !cs.domWild && !cs.dowWild {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// Next returns the first scheduled wall-clock minute strictly after t (within 366 days).
func (cs *CronSchedule) Next(after time.Time) (time.Time, bool) {
	if cs == nil {
		return time.Time{}, false
	}
	cur := after.Truncate(time.Minute).Add(time.Minute)
	limit := cur.Add(366 * 24 * time.Hour)
	for !cur.After(limit) {
		if !cs.months[int(cur.Month())] {
			cur = time.Date(cur.Year(), cur.Month()+1, 1, 0, 0, 0, 0, cur.Location())
			continue
		}
		domOK := cs.doms[cur.Day()]
		dowOK := cs.dows[int(cur.Weekday())]
		dayMatch := domOK && dowOK
		if !cs.domWild && !cs.dowWild {
			dayMatch = domOK || dowOK
		}
		if !dayMatch {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, cur.Location())
			continue
		}
		if !cs.hours[cur.Hour()] {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour()+1, 0, 0, 0, cur.Location())
			continue
		}
		if cs.mins[cur.Minute()] {
			return cur, true
		}
		cur = cur.Add(time.Minute)
	}
	return time.Time{}, false
}

// Prev returns the most recent scheduled wall-clock minute at or before t (within 8 days).
func (cs *CronSchedule) Prev(atOrBefore time.Time) (time.Time, bool) {
	if cs == nil {
		return time.Time{}, false
	}
	cur := atOrBefore.Truncate(time.Minute)
	limit := cur.Add(-8 * 24 * time.Hour)
	for !cur.Before(limit) {
		if cs.Matches(cur) {
			return cur, true
		}
		cur = cur.Add(-time.Minute)
	}
	return time.Time{}, false
}

// CompileSchedules compiles watch.at and watch.cron into one unified slice of CronSchedules.
func (w *WatchSpec) CompileSchedules() error {
	w.compiledSchedules = nil
	if strings.TrimSpace(w.At) != "" {
		scheds, err := ParseAt(w.At)
		if err != nil {
			return err
		}
		w.compiledSchedules = append(w.compiledSchedules, scheds...)
	}
	if strings.TrimSpace(w.Cron) != "" {
		cs, err := ParseCron(w.Cron)
		if err != nil {
			return err
		}
		w.compiledSchedules = append(w.compiledSchedules, cs)
	}
	return nil
}

// HasWallClock reports whether watch.at or watch.cron is configured.
func (w WatchSpec) HasWallClock() bool {
	return len(w.compiledSchedules) > 0 || strings.TrimSpace(w.At) != "" || strings.TrimSpace(w.Cron) != ""
}

// NextSchedule returns the earliest upcoming wall-clock trigger strictly after now.
func (w WatchSpec) NextSchedule(now time.Time) (time.Time, bool) {
	scheds := w.effectiveSchedules()
	var best time.Time
	for _, cs := range scheds {
		t, ok := cs.Next(now)
		if ok && (best.IsZero() || t.Before(best)) {
			best = t
		}
	}
	return best, !best.IsZero()
}

// PrevSchedule returns the most recent wall-clock trigger at or before now.
func (w WatchSpec) PrevSchedule(now time.Time) (time.Time, bool) {
	scheds := w.effectiveSchedules()
	var best time.Time
	for _, cs := range scheds {
		t, ok := cs.Prev(now)
		if ok && (best.IsZero() || t.After(best)) {
			best = t
		}
	}
	return best, !best.IsZero()
}

func (w WatchSpec) effectiveSchedules() []*CronSchedule {
	if len(w.compiledSchedules) > 0 {
		return w.compiledSchedules
	}
	cp := w
	_ = cp.CompileSchedules()
	return cp.compiledSchedules
}

// ScheduleSummary formats a concise, plain-Chinese label showing the next trigger time.
func (w WatchSpec) ScheduleSummary(now time.Time) string {
	if next, ok := w.NextSchedule(now); ok {
		return formatNextScheduleLabel(now, next)
	}
	if strings.TrimSpace(w.Every) != "" {
		return "每 " + strings.TrimSpace(w.Every)
	}
	if strings.TrimSpace(w.Dir) != "" {
		return "监听目录"
	}
	return ""
}

func formatNextScheduleLabel(now, next time.Time) string {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	target := time.Date(next.Year(), next.Month(), next.Day(), 0, 0, 0, 0, next.Location())
	days := int(target.Sub(today).Hours() / 24)
	hm := next.Format("15:04")
	switch days {
	case 0:
		return "今天 " + hm
	case 1:
		return "明天 " + hm
	default:
		wdNames := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
		if days < 7 {
			return wdNames[int(next.Weekday())] + " " + hm
		}
		return next.Format("01-02 15:04")
	}
}
