package ui

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

var mdTableSepLineRe = regexp.MustCompile(`^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$`)

// normalizeMarkdownForRender repairs common LLM Markdown quirks before feeding CommonMark+GFM:
//  1. Splits a table header glued onto preceding prose on the same line, e.g.:
//     "**对照表**（生产 vs 预发）| 项 | 生产 | 预发 |\n|---|---|---|"
//  2. Ensures a blank line precedes a table block when directly following prose.
func normalizeMarkdownForRender(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	if !strings.Contains(src, "|") {
		return src
	}
	lines := strings.Split(src, "\n")
	out := make([]string, 0, len(lines)+4)
	inFence := false
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			out = append(out, ln)
			continue
		}
		if !inFence && i+1 < len(lines) && mdTableSepLineRe.MatchString(lines[i+1]) {
			if pipeIdx := strings.IndexByte(ln, '|'); pipeIdx > 0 {
				prefix := strings.TrimSpace(ln[:pipeIdx])
				tableHdr := strings.TrimSpace(ln[pipeIdx:])
				if prefix != "" && strings.Contains(tableHdr, "|") {
					if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
						out = append(out, "")
					}
					out = append(out, prefix, "", tableHdr)
					continue
				}
			}
			if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
				out = append(out, "")
			}
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// markdownOptions returns a stable cached *markdown.Options tuned for OneDrop's active theme.
func (c *Controller) markdownOptions(th ThemeTokens, compact bool) *markdown.Options {
	slot := 0
	if compact {
		slot = 1
	}
	if c.mdThemeName != th.Name {
		c.mdThemeName = th.Name
		c.mdOpts = [2]*markdown.Options{}
	}
	if c.mdOpts[slot] != nil {
		return c.mdOpts[slot]
	}

	fontSize := float32(11.6)
	tableMaxCol := float32(16)
	if compact {
		fontSize = 10.9
		tableMaxCol = 11.5
	}
	mdTh := &markdown.Theme{
		FontSize:            fontSize,
		CodeFont:            fontCodeMono,
		LineHeight:          1.50,
		CodeLineHeight:      1.38,
		Text:                th.TextSecondary,
		Muted:               th.TextMuted,
		Link:                th.AccentPillInk,
		Strong:              th.TextPrimary,
		StrongWeight:        650,
		Code:                th.TextPrimary,
		CodeBackground:      ui.RGBA(255, 255, 255, 0.085),
		CodeSize:            0.88,
		InlineCodeSize:      0.90,
		BlockSpacing:        0.55,
		ItemSpacing:         0.22,
		ListIndent:          1.3,
		QuoteBar:            th.AccentPillBorder,
		QuoteBarWidth:       2.5,
		QuoteText:           th.TextMuted,
		Rule:                ui.RGBA(255, 255, 255, 0.10),
		CodeBlockBackground: ui.Hex("#07080b"),
		CodeBlockBorder:     ui.RGBA(255, 255, 255, 0.08),
		CodeBlockRadius:     8,
		CodeBlockPadding:    0.65,
		TableBorder:         ui.RGBA(255, 255, 255, 0.12),
		TableHeader:         ui.RGBA(255, 255, 255, 0.06),
		TableStripe:         ui.RGBA(255, 255, 255, 0.024),
		TableCellPadding:    [2]float32{0.52, 0.34},
		TableMaxColumn:      tableMaxCol,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.20, Weight: 700, Color: th.TextPrimary, Top: 0.70, Bottom: 0.35},
			{Size: 1.12, Weight: 680, Color: th.TextPrimary, Top: 0.60, Bottom: 0.30},
			{Size: 1.05, Weight: 650, Color: th.TextPrimary, Top: 0.50, Bottom: 0.25},
			{Size: 1.00, Weight: 640, Color: th.TextPrimary, Top: 0.45, Bottom: 0.20},
			{Size: 0.96, Weight: 620, Color: th.TextSecondary, Top: 0.40, Bottom: 0.18},
			{Size: 0.92, Weight: 600, Color: th.TextMuted, Top: 0.35, Bottom: 0.16},
		},
	}

	opts := &markdown.Options{
		Theme:    mdTh,
		WrapCode: true,
	}
	if c.Callbacks.OnOpenPath != nil {
		onOpen := c.Callbacks.OnOpenPath
		opts.OnLink = func(dest string) {
			if dest != "" {
				onOpen(dest)
			}
		}
	}
	c.mdOpts[slot] = opts
	return opts
}

// renderMarkdownBlock renders CommonMark+GFM Markdown natively with OneDrop's obsidian/plasma theme.
func renderMarkdownBlock(c *ui.Context, ctrl *Controller, src string, width float32, th ThemeTokens, compact bool) ui.Element {
	clean := normalizeMarkdownForRender(src)
	var opts *markdown.Options
	if ctrl != nil {
		opts = ctrl.markdownOptions(th, compact)
	}
	el := markdown.View(c, clean, opts)
	if width > 0 {
		el = el.Width(width)
	}
	return el
}

// renderInlineMarkdownText renders lightweight inline `code` and **bold** spans without
// intercepting clicks on parent rows (used inside clickable summary bullets).
func renderInlineMarkdownText(c *ui.Context, text string, fontSize float32, baseCol, strongCol ui.Color) ui.Element {
	if !strings.ContainsAny(text, "`*") {
		return ui.Text(c, text).FontSize(fontSize).TextColor(baseCol)
	}
	spans := parseInlineMarkdownSpans(text, fontSize, baseCol, strongCol)
	if len(spans) <= 1 {
		return ui.Text(c, text).FontSize(fontSize).TextColor(baseCol)
	}
	return ui.RichText(c, spans...).FontSize(fontSize).TextColor(baseCol)
}

func parseInlineMarkdownSpans(text string, fontSize float32, baseCol, strongCol ui.Color) []ui.Span {
	var spans []ui.Span
	appendPlain := func(s string) {
		if s == "" {
			return
		}
		spans = append(spans, ui.Span{Text: s, Size: fontSize, Color: baseCol})
	}
	i := 0
	plainStart := 0
	for i < len(text) {
		if text[i] == '`' {
			if end := strings.IndexByte(text[i+1:], '`'); end > 0 {
				appendPlain(text[plainStart:i])
				codeTxt := text[i+1 : i+1+end]
				spans = append(spans, ui.Span{
					Text:       codeTxt,
					Font:       fontCodeMono,
					Size:       fontSize * 0.90,
					Color:      strongCol,
					Background: ui.RGBA(255, 255, 255, 0.085),
					Radius:     3.5,
					PaddingX:   3.5,
					PaddingY:   1.0,
				})
				i = i + 1 + end + 1
				plainStart = i
				continue
			}
		}
		if i+1 < len(text) && text[i] == '*' && text[i+1] == '*' {
			if end := strings.Index(text[i+2:], "**"); end > 0 {
				appendPlain(text[plainStart:i])
				boldTxt := text[i+2 : i+2+end]
				spans = append(spans, ui.Span{
					Text:   boldTxt,
					Size:   fontSize,
					Weight: 650,
					Color:  strongCol,
				})
				i = i + 2 + end + 2
				plainStart = i
				continue
			}
		}
		i++
	}
	appendPlain(text[plainStart:])
	return spans
}
