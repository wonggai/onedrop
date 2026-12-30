package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/runner"
)

type toneStyle struct {
	Bg     ui.Color
	Border ui.Color
	Ink    ui.Color
	Bar    ui.Color
}

func resolveBlockTone(tone string, th ThemeTokens) toneStyle {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "green", "pass", "ok", "emerald":
		return toneStyle{
			Bg:     ui.RGBA(16, 185, 129, 0.10),
			Border: ui.RGBA(52, 211, 153, 0.28),
			Ink:    ui.Hex("#6EE7B7"),
			Bar:    ui.Hex("#34D399"),
		}
	case "amber", "warn", "warning", "yellow":
		return toneStyle{
			Bg:     ui.RGBA(245, 158, 11, 0.11),
			Border: ui.RGBA(251, 191, 36, 0.30),
			Ink:    ui.Hex("#FCD34D"),
			Bar:    ui.Hex("#FBBF24"),
		}
	case "red", "fail", "error", "danger", "crimson":
		return toneStyle{
			Bg:     th.FailBg,
			Border: th.FailBorder,
			Ink:    th.FailText,
			Bar:    ui.Hex("#F87171"),
		}
	case "blue", "info", "cyan":
		return toneStyle{
			Bg:     ui.RGBA(59, 130, 246, 0.11),
			Border: ui.RGBA(96, 165, 250, 0.30),
			Ink:    ui.Hex("#93C5FD"),
			Bar:    ui.Hex("#60A5FA"),
		}
	case "purple", "violet", "indigo":
		return toneStyle{
			Bg:     ui.RGBA(139, 92, 246, 0.11),
			Border: ui.RGBA(167, 139, 250, 0.30),
			Ink:    ui.Hex("#C4B5FD"),
			Bar:    ui.Hex("#A78BFA"),
		}
	default:
		return toneStyle{
			Bg:     ui.RGBA(255, 255, 255, 0.036),
			Border: ui.RGBA(255, 255, 255, 0.08),
			Ink:    th.TextPrimary,
			Bar:    ui.Hex("#A1A1AA"),
		}
	}
}

func metricDotColor(tone string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "green", "pass", "ok", "emerald":
		return ui.Hex("#34d399")
	case "amber", "warn", "warning", "yellow":
		return ui.Hex("#fbbf24")
	case "red", "fail", "error", "danger", "crimson":
		return ui.Hex("#fb7185")
	case "blue", "info", "cyan":
		return ui.Hex("#60a5fa")
	default:
		return ui.Hex("#767885")
	}
}

// resolveCalloutStyle styles callout blocks with OneDrop's quiet obsidian neutral surface and
// optional semantic status dot (only for pass/warn/fail), with zero AI-slop left stripes or sparkle icons.
func resolveCalloutStyle(tone string, th ThemeTokens) (bg, brd, headCol, dotCol ui.Color, showDot bool) {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "amber", "warn", "warning", "yellow":
		return ui.RGBA(245, 158, 11, 0.06), ui.RGBA(245, 158, 11, 0.20), ui.Hex("#fcd34d"), ui.Hex("#fbbf24"), true
	case "red", "fail", "error", "danger", "crimson":
		return ui.RGBA(244, 63, 94, 0.065), ui.RGBA(244, 63, 94, 0.22), th.FailText, ui.Hex("#fb7185"), true
	case "green", "pass", "ok", "emerald":
		return ui.RGBA(16, 185, 129, 0.055), ui.RGBA(52, 211, 153, 0.18), ui.Hex("#6ee7b7"), ui.Hex("#34d399"), true
	default:
		// Quiet neutral obsidian card: matches Home Page & KV well, zero blue/violet wash, zero left bar.
		return ui.RGBA(255, 255, 255, 0.032), ui.RGBA(255, 255, 255, 0.075), th.TextPrimary, ui.Transparent, false
	}
}

func renderBlockHeader(c *ui.Context, iconName, title string, th ThemeTokens) {
	if title == "" {
		return
	}
	ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
		if iconName != "" {
			ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
				paintWonderIcon(p, iconName, r, th.TextMuted)
			})
		}
		ui.Text(c, title).FontSize(10.5).FontWeight(650).TextColor(th.TextMuted).SingleLine()
	})
}

// renderMediumBlockPreview draws a tailored compact preview inside Peek-tier sticky cards.
func renderMediumBlockPreview(c *ui.Context, blocks []runner.CardBlock, width float32, th ThemeTokens) bool {
	return renderPeekBlockPreview(c, blocks, nil, width, ResultCardCtx{Theme: th, Tier: TierPeek})
}

// renderPeekBlockPreview renders the highest-priority block matching peekOrder (or archetype/registry default).
func renderPeekBlockPreview(c *ui.Context, blocks []runner.CardBlock, peekOrder []string, width float32, ctx ResultCardCtx) bool {
	if len(blocks) == 0 {
		return false
	}
	order := peekOrder
	if len(order) == 0 {
		order = []string{"quote", "metrics", "bars", "checklist", "diff", "callout", "kv", "table", "snippet", "timeline", "links", "image", "markdown"}
	}
	for _, want := range order {
		r := LookupBlockRenderer(want)
		if r == nil {
			continue
		}
		for i := range blocks {
			if blocks[i].Type == want && r.RenderPeek(c, blocks[i], width, ctx) {
				return true
			}
		}
	}
	// Fallback: try any remaining block type whose renderer supports Peek.
	for i := range blocks {
		if r := LookupBlockRenderer(blocks[i].Type); r != nil && r.RenderPeek(c, blocks[i], width, ctx) {
			return true
		}
	}
	return false
}

// renderResultBlocks renders the 12 native Metal card block types uniformly across Sticky Notes and Focus Panel.
func renderResultBlocks(c *ui.Context, ctrl *Controller, scopeKey, stickyID, dropID string, blocks []runner.CardBlock, width float32, th ThemeTokens, now time.Time) {
	renderResultBlocksWithCtx(c, blocks, width, ResultCardCtx{
		Ctrl:     ctrl,
		Theme:    th,
		Now:      now,
		ScopeKey: scopeKey,
		StickyID: stickyID,
		DropID:   dropID,
		Tier:     TierStandard,
	})
}

func renderResultBlocksWithCtx(c *ui.Context, blocks []runner.CardBlock, width float32, ctx ResultCardCtx) {
	if len(blocks) == 0 {
		return
	}
	if len(ctx.Blocks) == 0 {
		ctx.Blocks = blocks
	}
	ui.Column(c).Width(width).Gap(8).Children(func() {
		for bIdx, blk := range blocks {
			c.Key(fmt.Sprintf("%s:blk:%d:%s", ctx.ScopeKey, bIdx, blk.Type))
			if !ctx.ReadOnly {
				if badge, ok := ctx.LiveBadges[bIdx]; ok {
					renderLiveBlockBadgeBar(c, badge, width, ctx)
				}
			}
			if r := LookupBlockRenderer(blk.Type); r != nil {
				r.RenderFull(c, blk, bIdx, width, ctx)
			}
		}
		if blocksContainType(blocks, "actions") {
			renderInlineStickyActionStatus(c, ctx.Ctrl, ctx.StickyID, ctx.DropID, width, ctx.Theme)
		}
	})
}

func renderLiveBlockBadgeBar(c *ui.Context, badge LiveBlockBadge, width float32, ctx ResultCardCtx) {
	th := ctx.Theme
	statusTxt := "动态块"
	dotCol := ui.Hex("#34D399")
	txtCol := th.TextMuted
	if badge.Loading {
		statusTxt = "刷新中…"
		dotCol = ui.Hex("#60A5FA")
		if badge.UpdatedHHMM != "" {
			statusTxt = badge.UpdatedHHMM + " · 刷新中…"
		}
	} else if badge.Offline {
		statusTxt = "离线"
		dotCol = ui.Hex("#FBBF24")
		txtCol = ui.Hex("#FCD34D")
		if badge.UpdatedHHMM != "" {
			statusTxt = badge.UpdatedHHMM + " · 离线"
		}
	} else if badge.UpdatedHHMM != "" {
		statusTxt = badge.UpdatedHHMM
	}

	c.Key(fmt.Sprintf("%s:live-badge:%s", ctx.ScopeKey, badge.BlockID))
	ui.Row(c).Width(width).AlignItems(ui.Center).Justify(ui.End).Gap(6).Children(func() {
		pill := ui.Row(c).
			Height(18).
			Padding(0, 7).
			Radius(9).
			Background(ui.RGBA(255, 255, 255, 0.032)).
			Border(0.7, ui.RGBA(255, 255, 255, 0.07)).
			AlignItems(ui.Center).
			Gap(4)
		if badge.Offline && badge.ErrorText != "" {
			pill = pill.Tooltip(badge.ErrorText)
		} else {
			pill = pill.Tooltip("局部动态块（仅当前卡片可见时刷新，不写磁盘日志）")
		}
		pill.Children(func() {
			ui.Box(c).Size(5, 5).Radius(2.5).Background(dotCol).Shrink(0)
			tEl := ui.Text(c, statusTxt).FontSize(9.6).FontWeight(560).TextColor(txtCol).SingleLine()
			applySmartMono(tEl, statusTxt)
			if badge.ManualAllowed {
				c.Key(fmt.Sprintf("%s:live-refresh:%s", ctx.ScopeKey, badge.BlockID))
				btn := ui.Box(c).
					Size(14, 14).
					Radius(4).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("立即刷新:" + badge.BlockID).
					Tooltip("立即刷新动态块")
				btn.Draw(func(p *ui.Painter, r ui.Rect) {
					iconCol := th.TextSecondary
					if btn.Hovered() {
						p.Fill(r, ui.RGBA(255, 255, 255, 0.12), 4)
						iconCol = th.TextPrimary
					}
					paintWonderIcon(p, "refresh", ui.Rect{X: r.X + 2, Y: r.Y + 2, W: 10, H: 10}, iconCol)
				})
				if btn.Clicked() && ctx.Ctrl != nil {
					ctx.Ctrl.TriggerManualLiveRefresh(ctx.ScopeKey, ctx.DropID, badge.BlockID, ctx.LiveParams, ctx.LiveInputText, ctx.LiveInputFiles)
				}
			}
		})
	})
}

func renderInlineStickyActionStatus(c *ui.Context, ctrl *Controller, stickyID, dropID string, width float32, th ThemeTokens) {
	if ctrl == nil {
		return
	}
	actionStateKey := stickyID
	if actionStateKey == "" {
		actionStateKey = "focus:" + dropID
	}
	if ctrl.StickyActionRunning[actionStateKey] {
		ui.Row(c).Width(width).Padding(6, 9).Radius(8).Background(th.AccentPillBg).Border(0.7, th.AccentPillBorder).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "◌ 正在执行本地动作…").FontSize(10.4).TextColor(th.AccentPillInk).SingleLine()
		})
	} else if out, ok := ctrl.StickyActionOutputs[actionStateKey]; ok && strings.TrimSpace(out) != "" {
		bg := ui.Hex("#07080b")
		brd := ui.RGBA(52, 211, 153, 0.24)
		ink := ui.Hex("#a7f3d0")
		if strings.HasPrefix(out, "FAIL:") {
			bg = th.FailBg
			brd = th.FailBorder
			ink = th.FailText
		}
		ui.Column(c).Width(width).Padding(7, 10).Radius(9).Background(bg).Border(0.8, brd).Gap(2).Children(func() {
			ui.Text(c, "动作输出").FontSize(9.8).FontWeight(650).TextColor(ink).SingleLine()
			ui.Text(c, compactPreview(out, 220)).Font(fontCodeMono).FontSize(10.2).LineHeight(1.50).TextColor(ink)
		})
	}
}

func registerBuiltinBlockRenderers() {
	registerQuoteBlockRenderer()
	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "metrics", priority: 100,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			limit := len(picked.Metrics)
			if limit > 3 {
				limit = 3
			}
			if limit == 0 {
				return false
			}
			tileW := (width - float32(limit-1)*6) / float32(limit)
			ui.Row(c).Width(width).Gap(6).Children(func() {
				for i := 0; i < limit; i++ {
					m := picked.Metrics[i]
					st := resolveBlockTone(m.Tone, th)
					dotCol := metricDotColor(m.Tone)
					ui.Column(c).
						Width(tileW).
						Padding(6, 8).
						Radius(9).
						Background(th.InputBg).
						Border(0.8, ui.RGBA(255, 255, 255, 0.065)).
						Gap(2).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
								ui.Text(c, compactPreview(m.Label, 10)).FontSize(9.8).TextColor(th.TextMuted).SingleLine()
								ui.Box(c).Size(5.5, 5.5).Radius(3).Background(dotCol).Shrink(0)
							})
							vEl := ui.Text(c, compactPreview(m.Value, 10)).FontSize(13.2).FontWeight(700).TextColor(st.Ink).SingleLine()
							applySmartMono(vEl, m.Value)
						})
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			th := ctx.Theme
			narrow := width < 330
			cols := 3
			if len(block.Metrics) == 2 || narrow {
				cols = 2
			} else if len(block.Metrics) >= 4 && width >= 430 {
				cols = 4
			}
			if block.Title != "" {
				renderBlockHeader(c, "sliders", block.Title, th)
			}
			gap := float32(7)
			tileW := (width - float32(cols-1)*gap) / float32(cols)
			for start := 0; start < len(block.Metrics); start += cols {
				end := start + cols
				if end > len(block.Metrics) {
					end = len(block.Metrics)
				}
				ui.Row(c).Width(width).Gap(gap).Children(func() {
					for i := start; i < end; i++ {
						m := block.Metrics[i]
						st := resolveBlockTone(m.Tone, th)
						dotCol := metricDotColor(m.Tone)
						ui.Column(c).
							Width(tileW).
							Padding(8, 10).
							Radius(10).
							Background(th.InputBg).
							Border(0.8, ui.RGBA(255, 255, 255, 0.065)).
							Gap(3).
							Children(func() {
								ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
									ui.Text(c, compactPreview(m.Label, 14)).FontSize(10.2).TextColor(th.TextMuted).SingleLine()
									ui.Box(c).Size(5.5, 5.5).Radius(3).Background(dotCol).Shrink(0)
								})
								vEl := ui.Text(c, compactPreview(m.Value, 16)).FontSize(16.0).FontWeight(700).LetterSpacing(-0.2).TextColor(st.Ink).SingleLine()
								applySmartMono(vEl, m.Value)
								if m.Hint != "" {
									hEl := ui.Text(c, compactPreview(m.Hint, 18)).FontSize(9.8).TextColor(ui.Hex("#767885")).SingleLine()
									applySmartMono(hEl, m.Hint)
								}
							})
					}
				})
			}
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "bars", priority: 50,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if len(picked.Bars) == 0 {
				return false
			}
			limit := len(picked.Bars)
			if limit > 2 {
				limit = 2
			}
			ui.Column(c).Width(width).Gap(5).Children(func() {
				for i := 0; i < limit; i++ {
					b := picked.Bars[i]
					st := resolveBlockTone(b.Tone, th)
					ratio := clamp01(float32(b.Value))
					if ratio < 0.04 && b.Value > 0 {
						ratio = 0.04
					}
					disp := b.Display
					if disp == "" {
						disp = fmt.Sprintf("%.0f%%", b.Value*100)
					}
					ui.Column(c).Width(width).Gap(3).Children(func() {
						ui.Row(c).Width(width).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, compactPreview(b.Label, 16)).FontSize(10.4).TextColor(th.TextSecondary).SingleLine()
							dEl := ui.Text(c, disp).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
							applySmartMono(dEl, disp)
						})
						ui.Box(c).Size(width, 5).Radius(3).Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, ui.RGBA(255, 255, 255, 0.06), 3)
							p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, st.Bar, 3)
						})
					})
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			th := ctx.Theme
			innerW := width - 22
			ui.Column(c).
				Width(width).
				Padding(9, 11).
				Radius(10).
				Background(th.InputBg).
				Border(0.8, ui.RGBA(255, 255, 255, 0.065)).
				Gap(7).
				Children(func() {
					renderBlockHeader(c, "sliders", block.Title, th)
					for _, bar := range block.Bars {
						b := bar
						st := resolveBlockTone(b.Tone, th)
						ratio := clamp01(float32(b.Value))
						if ratio < 0.03 && b.Value > 0 {
							ratio = 0.03
						}
						disp := b.Display
						if disp == "" {
							disp = fmt.Sprintf("%.0f%%", b.Value*100)
						}
						ui.Column(c).Width(innerW).Gap(3).Children(func() {
							ui.Row(c).Width(innerW).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
								ui.Text(c, compactPreview(b.Label, 20)).FontSize(10.6).TextColor(th.TextSecondary).SingleLine()
								dEl := ui.Text(c, compactPreview(disp, 12)).FontSize(10.2).TextColor(th.TextMuted).SingleLine()
								applySmartMono(dEl, disp)
							})
							ui.Box(c).Size(innerW, 5).Radius(3).Draw(func(p *ui.Painter, r ui.Rect) {
								p.Fill(r, ui.RGBA(255, 255, 255, 0.06), 3)
								p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, st.Bar, 3)
							})
						})
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "table", priority: 60,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if len(picked.Rows) == 0 {
				return false
			}
			limit := len(picked.Rows)
			if limit > 2 {
				limit = 2
			}
			ui.Column(c).Width(width).Gap(2).Children(func() {
				for r := 0; r < limit; r++ {
					var parts []string
					for cIdx := 0; cIdx < len(picked.Rows[r]) && cIdx < 3; cIdx++ {
						parts = append(parts, compactPreview(picked.Rows[r][cIdx].Text, 12))
					}
					ui.Text(c, strings.Join(parts, "  ·  ")).FontSize(10.4).TextColor(th.TextSecondary).SingleLine()
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			th := ctx.Theme
			narrow := width < 330
			colCount := len(block.Columns)
			if colCount == 0 && len(block.Rows) > 0 {
				colCount = len(block.Rows[0])
			}
			if colCount == 0 {
				return
			}
			maxCols := colCount
			if narrow && maxCols > 3 {
				maxCols = 3
			}
			colW := (width - 20) / float32(maxCols)
			ui.Column(c).
				Width(width).
				Radius(10).
				Clip().
				Background(th.InputBg).
				Border(0.8, ui.RGBA(255, 255, 255, 0.068)).
				Gap(0).
				Children(func() {
					if block.Title != "" {
						ui.Box(c).Width(width).Padding(7, 10, 4, 10).Children(func() {
							renderBlockHeader(c, "list", block.Title, th)
						})
					}
					if len(block.Columns) > 0 {
						ui.Row(c).
							Width(width).
							Padding(7, 10).
							Background(ui.Hex("#121319")).
							BorderWidth(0, 0, 0.8, 0).
							BorderColor(ui.RGBA(255, 255, 255, 0.08)).
							Children(func() {
								for ci := 0; ci < maxCols && ci < len(block.Columns); ci++ {
									ui.Text(c, compactPreview(block.Columns[ci], 14)).FontSize(10.0).FontWeight(600).TextColor(th.TextMuted).Width(colW).SingleLine()
								}
							})
					}
					maxRows := len(block.Rows)
					if maxRows > 8 {
						maxRows = 8
					}
					for rIdx := 0; rIdx < maxRows; rIdx++ {
						row := block.Rows[rIdx]
						isLast := rIdx == maxRows-1
						rEl := ui.Row(c).Width(width).Padding(6.5, 10).AlignItems(ui.Center)
						if !isLast {
							rEl = rEl.BorderWidth(0, 0, 0.8, 0).BorderColor(ui.RGBA(255, 255, 255, 0.045))
						}
						rEl.Children(func() {
							for ci := 0; ci < maxCols && ci < len(row); ci++ {
								cell := row[ci]
								col := th.TextSecondary
								weight := 480
								if cell.Tone != "" {
									col = resolveBlockTone(cell.Tone, th).Ink
									weight = 580
								} else if ci == 0 {
									col = th.TextPrimary
									weight = 600
								}
								cEl := ui.Text(c, compactPreview(cell.Text, 18)).FontSize(10.8).FontWeight(weight).TextColor(col).Width(colW).SingleLine()
								applySmartMono(cEl, cell.Text)
							}
						})
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "kv", priority: 70,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if len(picked.Items) == 0 {
				return false
			}
			limit := len(picked.Items)
			if limit > 2 {
				limit = 2
			}
			ui.Column(c).Width(width).Gap(3).Children(func() {
				for i := 0; i < limit; i++ {
					kv := picked.Items[i]
					ui.Row(c).Width(width).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, compactPreview(kv.Key, 12)).FontSize(10.4).TextColor(ui.Hex("#7c7e8a")).Width(76).SingleLine()
						vEl := ui.Text(c, compactPreview(kv.Value, 26)).FontSize(10.6).TextColor(th.TextSecondary).Grow(1).SingleLine()
						applySmartMono(vEl, kv.Value)
					})
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, blockIndex int, width float32, ctx ResultCardCtx) {
			ctrl, th, now, scopeKey := ctx.Ctrl, ctx.Theme, ctx.Now, ctx.ScopeKey
			narrow := width < 330
			innerW := width - 10
			ui.Column(c).
				Width(width).
				Padding(5, 5).
				Radius(10).
				Background(th.InputBg).
				Border(0.8, ui.RGBA(255, 255, 255, 0.065)).
				Gap(0).
				Children(func() {
					if block.Title != "" {
						ui.Box(c).Padding(4, 6, 5, 6).Children(func() {
							renderBlockHeader(c, "list", block.Title, th)
						})
					}
					keyW := float32(116)
					keyMaxRunes := 18
					if narrow {
						keyW = 102
						keyMaxRunes = 16
					}
					for iIdx, item := range block.Items {
						kvIdx := iIdx
						kv := item
						isLast := kvIdx == len(block.Items)-1
						c.Key(fmt.Sprintf("%s:kv:%d:%d", scopeKey, blockIndex, kvIdx))
						valCol := ui.Hex("#e4e4e7")
						if strings.TrimSpace(kv.Tone) != "" {
							valCol = resolveBlockTone(kv.Tone, th).Ink
						}
						valW := innerW - 12 - keyW - 10
						if kv.Copy {
							valW -= 21
						}
						if valW < 60 {
							valW = 60
						}
						shortSingle := !strings.Contains(kv.Value, "\n") && len([]rune(kv.Value)) <= 24
						row := ui.Row(c).
							Width(innerW).
							Padding(5.5, 6).
							Radius(6).
							Gap(10)
						if shortSingle {
							row = row.AlignItems(ui.Center)
						} else {
							row = row.AlignItems(ui.Start)
						}
						if kv.Copy {
							row = applyHoverLift(row, 6, false).Cursor(ui.CursorPointer).Label("复制字段:" + kv.Key)
						}
						row.Children(func() {
							ui.Text(c, compactPreview(kv.Key, keyMaxRunes)).FontSize(10.6).FontWeight(520).LineHeight(1.42).TextColor(ui.Hex("#7c7e8a")).Width(keyW).Shrink(0).SingleLine()
							vEl := ui.Text(c, kv.Value).FontSize(10.8).FontWeight(500).LineHeight(1.42).TextColor(valCol).Width(valW).MinWidth(0).MaxWidth(valW).ClipX()
							applySmartMono(vEl, kv.Value)
							if kv.Copy {
								ui.Box(c).Size(11, 11).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
									paintWonderIcon(p, "copy", r, th.TextMuted)
								})
							}
						})
						if kv.Copy && row.Clicked() {
							if ctrl != nil && ctrl.Callbacks.OnCopy != nil {
								ctrl.Callbacks.OnCopy(kv.Value)
							}
							if ctrl != nil {
								ctrl.ShowToast("✓ 已复制 "+kv.Key, now)
							}
						}
						if !isLast {
							ui.Box(c).Padding(0, 6).Children(func() {
								ui.Box(c).Width(innerW - 12).Height(0.8).Background(ui.RGBA(255, 255, 255, 0.045))
							})
						}
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "snippet", priority: 95,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if strings.TrimSpace(picked.Code) == "" {
				return false
			}
			line := strings.Split(strings.TrimSpace(picked.Code), "\n")[0]
			ui.Box(c).Width(width).Padding(5, 8).Radius(7).Background(th.InputBg).Children(func() {
				ui.Text(c, compactPreview(line, 36)).Font(fontCodeMono).FontSize(10.2).TextColor(th.TextSecondary).SingleLine()
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, blockIndex int, width float32, ctx ResultCardCtx) {
			ctrl, th, now, scopeKey := ctx.Ctrl, ctx.Theme, ctx.Now, ctx.ScopeKey
			ui.Column(c).
				Width(width).
				Padding(9, 11).
				Radius(11).
				Background(th.InputBg).
				Border(0.8, ui.RGBA(255, 255, 255, 0.08)).
				Gap(6).
				Children(func() {
					ui.Row(c).Width(width - 22).AlignItems(ui.Center).Children(func() {
						lbl := block.Title
						if lbl == "" {
							lbl = block.Language
						}
						if lbl == "" {
							lbl = "代码片段"
						}
						ui.Row(c).AlignItems(ui.Center).Gap(5).Grow(1).Children(func() {
							ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "code", r, th.AccentPillInk)
							})
							lEl := ui.Text(c, lbl).FontSize(10.6).FontWeight(620).TextColor(th.AccentPillInk).SingleLine()
							applySmartMono(lEl, lbl)
						})
						c.Key(fmt.Sprintf("%s:snip-cp:%d", scopeKey, blockIndex))
						cpBtn := ui.Row(c).Height(21).Padding(0, 8).Radius(6).Background(ui.RGBA(255, 255, 255, 0.05)).Border(0.7, ui.RGBA(255, 255, 255, 0.11)).AlignItems(ui.Center).Gap(4).Cursor(ui.CursorPointer).Label("复制代码")
						applyHoverLift(cpBtn, 6, false).Children(func() {
							ui.Box(c).Size(10, 10).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "copy", r, ui.Hex("#e4e4e7"))
							})
							ui.Text(c, "复制").FontSize(10.0).FontWeight(600).TextColor(ui.Hex("#e4e4e7")).SingleLine()
						})
						if cpBtn.Clicked() {
							if ctrl != nil && ctrl.Callbacks.OnCopy != nil {
								ctrl.Callbacks.OnCopy(block.Code)
							}
							if ctrl != nil {
								ctrl.ShowToast("✓ 已复制代码", now)
							}
						}
					})
					ui.Text(c, block.Code).Font(fontCodeMono).FontSize(10.8).LineHeight(1.52).TextColor(ui.Hex("#E4E4E7"))
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "links", priority: 30,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			if len(picked.Links) == 0 {
				return false
			}
			limit := len(picked.Links)
			if limit > 2 {
				limit = 2
			}
			ui.Column(c).Width(width).Gap(2).Children(func() {
				for i := 0; i < limit; i++ {
					lk := picked.Links[i]
					ui.Text(c, compactPreview(lk.Label+": "+lk.Value, 36)).FontSize(10.4).TextColor(ctx.Theme.AccentPillInk).SingleLine()
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, blockIndex int, width float32, ctx ResultCardCtx) {
			ctrl, th, now, scopeKey := ctx.Ctrl, ctx.Theme, ctx.Now, ctx.ScopeKey
			ui.Column(c).Width(width).Gap(5).Children(func() {
				renderBlockHeader(c, "link", block.Title, th)
				ui.Row(c).Width(width).Gap(6).Wrap().Children(func() {
					for lIdx, lkItem := range block.Links {
						linkIndex := lIdx
						lk := lkItem
						isFile := lk.Kind == "file"
						bg := th.AccentPillBg
						brd := th.AccentPillBorder
						ink := th.AccentPillInk
						if isFile {
							bg = ui.RGBA(255, 255, 255, 0.045)
							brd = ui.RGBA(255, 255, 255, 0.10)
							ink = ui.Hex("#d4d4d8")
						}
						c.Key(fmt.Sprintf("%s:lnk:%d:%d", scopeKey, blockIndex, linkIndex))
						chip := ui.Row(c).
							Height(25).
							Padding(0, 9).
							Radius(8).
							Background(bg).
							Border(0.8, brd).
							AlignItems(ui.Center).
							Gap(5).
							Cursor(ui.CursorPointer).
							Label("打开链接:" + lk.Label)
						applyHoverLift(chip, 8, false).Children(func() {
							iconName := "link"
							if isFile {
								iconName = "file"
							} else if lk.Kind == "copy" {
								iconName = "copy"
							}
							ui.Box(c).Size(11, 11).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, iconName, r, ink)
							})
							lbl := lk.Label
							if lbl == "" {
								lbl = compactPreview(lk.Value, 24)
							}
							lEl := ui.Text(c, compactPreview(lbl, 22)).FontSize(10.5).FontWeight(560).TextColor(ink).SingleLine()
							applySmartMono(lEl, lbl)
						})
						if chip.Clicked() && ctrl != nil {
							if lk.Kind == "copy" {
								if ctrl.Callbacks.OnCopy != nil {
									ctrl.Callbacks.OnCopy(lk.Value)
								}
								ctrl.ShowToast("✓ 已复制", now)
							} else if ctrl.Callbacks.OnOpenPath != nil {
								ctrl.Callbacks.OnOpenPath(lk.Value)
							}
						}
					}
				})
			})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "callout", priority: 90,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			bg, brd, headCol, dotCol, showDot := resolveCalloutStyle(picked.Tone, ctx.Theme)
			txt := picked.Text
			if picked.Title != "" {
				txt = picked.Title + " · " + txt
			}
			ui.Row(c).
				Width(width).
				Padding(6, 10).
				Radius(9).
				Background(bg).
				Border(0.8, brd).
				AlignItems(ui.Center).
				Gap(6).
				Children(func() {
					if showDot {
						ui.Box(c).Size(5.5, 5.5).Radius(3).Background(dotCol).Shrink(0)
					}
					ui.Text(c, compactPreview(txt, 38)).FontSize(10.8).TextColor(headCol).Grow(1).SingleLine()
				})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			bg, brd, headCol, dotCol, showDot := resolveCalloutStyle(block.Tone, ctx.Theme)
			ui.Column(c).
				Width(width).
				Padding(9, 11).
				Radius(10).
				Background(bg).
				Border(0.8, brd).
				Gap(4).
				Children(func() {
					if block.Title != "" {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							if showDot {
								ui.Box(c).Size(5.5, 5.5).Radius(3).Background(dotCol).Shrink(0)
							}
							ui.Text(c, block.Title).FontSize(11.0).FontWeight(600).LineHeight(1.40).TextColor(headCol)
						})
					}
					if block.Text != "" {
						ui.Text(c, block.Text).FontSize(10.8).LineHeight(1.50).TextColor(ui.Hex("#b4b6c4"))
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "timeline", priority: 40,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if len(picked.Steps) == 0 {
				return false
			}
			limit := len(picked.Steps)
			if limit > 2 {
				limit = 2
			}
			ui.Column(c).Width(width).Gap(2).Children(func() {
				for i := 0; i < limit; i++ {
					st := picked.Steps[i]
					ui.Row(c).Width(width).Gap(6).AlignItems(ui.Center).Children(func() {
						if st.Time != "" {
							tEl := ui.Text(c, st.Time).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
							applySmartMono(tEl, st.Time)
						}
						ui.Text(c, compactPreview(st.Title, 28)).FontSize(10.5).TextColor(th.TextSecondary).Grow(1).SingleLine()
					})
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			th := ctx.Theme
			ui.Column(c).
				Width(width).
				Padding(8, 11).
				Radius(10).
				Background(th.InputBg).
				Border(0.8, ui.RGBA(255, 255, 255, 0.065)).
				Gap(6).
				Children(func() {
					renderBlockHeader(c, "clock", block.Title, th)
					for sIdx, step := range block.Steps {
						st := step
						dotCol := metricDotColor(st.Tone)
						isLast := sIdx == len(block.Steps)-1
						ui.Row(c).Width(width - 22).Gap(9).Children(func() {
							ui.Column(c).Width(10).Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Size(6, 6).Draw(func(p *ui.Painter, r ui.Rect) {
									p.Fill(r, dotCol, 3)
								})
								if !isLast {
									ui.Box(c).Size(1, 20).Margin(3, 0, 0, 0).Background(ui.RGBA(255, 255, 255, 0.09))
								}
							})
							ui.Column(c).Grow(1).Gap(2).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
									if st.Time != "" {
										tEl := ui.Text(c, st.Time).FontSize(10.0).TextColor(ui.Hex("#7c7f8c")).SingleLine()
										applySmartMono(tEl, st.Time)
									}
									ui.Text(c, st.Title).FontSize(11.0).FontWeight(560).LineHeight(1.40).TextColor(ui.Hex("#d4d4d8")).Grow(1)
								})
								if st.Detail != "" {
									ui.Text(c, st.Detail).FontSize(10.4).LineHeight(1.42).TextColor(th.TextMuted)
								}
							})
						})
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "checklist", priority: 82,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if len(picked.Checklist) == 0 {
				return false
			}
			done := 0
			for _, it := range picked.Checklist {
				if it.Checked {
					done++
				}
			}
			ui.Column(c).Width(width).Gap(3).Children(func() {
				ui.Text(c, fmt.Sprintf("待办进度 %d/%d", done, len(picked.Checklist))).FontSize(10.2).FontWeight(580).TextColor(ui.Hex("#6EE7B7")).SingleLine()
				shown := 0
				for _, it := range picked.Checklist {
					if shown >= 2 {
						break
					}
					if it.Checked && len(picked.Checklist) > 2 {
						continue
					}
					shown++
					prefix := "☐ "
					col := th.TextSecondary
					if it.Checked {
						prefix = "☑ "
						col = th.TextMuted
					}
					ui.Text(c, prefix+compactPreview(it.Text, 30)).FontSize(10.8).TextColor(col).SingleLine()
				}
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, blockIndex int, width float32, ctx ResultCardCtx) {
			ctrl, th := ctx.Ctrl, ctx.Theme
			ro := ctx.ReadOnly
			done := 0
			for _, it := range block.Checklist {
				if it.Checked {
					done++
				}
			}
			total := max(1, len(block.Checklist))
			pct := clamp01(float32(done) / float32(total))
			ui.Column(c).
				Width(width).
				Gap(5).
				Children(func() {
					ui.Row(c).Width(width).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ttl := block.Title
						if ttl == "" {
							ttl = "核验清单"
						}
						ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
							renderBlockHeader(c, "list", ttl, th)
							if ro {
								ui.Box(c).Padding(1, 6).Radius(999).Background(ui.RGBA(245, 158, 11, 0.12)).Border(0.7, ui.RGBA(251, 191, 36, 0.28)).Children(func() {
									ui.Text(c, "只读").FontSize(9.4).FontWeight(600).TextColor(ui.Hex("#FCD34D")).SingleLine()
								})
							}
						})
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Box(c).Size(54, 4).Radius(2).Draw(func(p *ui.Painter, r ui.Rect) {
								p.Fill(r, ui.RGBA(255, 255, 255, 0.08), 2)
								if pct > 0 {
									p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * pct, H: r.H}, ui.Hex("#34d399"), 2)
								}
							})
							ui.Text(c, fmt.Sprintf("%d/%d", done, len(block.Checklist))).Font(fontCodeMono).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
						})
					})
					for iIdx, chkItem := range block.Checklist {
						itemIdx := iIdx
						chk := chkItem
						c.Key(fmt.Sprintf("%s:chk:%d:%d", ctx.ScopeKey, blockIndex, itemIdx))
						bg := ui.RGBA(255, 255, 255, 0.032)
						brd := ui.RGBA(255, 255, 255, 0.065)
						txtCol := ui.Hex("#ececf0")
						if chk.Checked {
							bg = ui.RGBA(16, 185, 129, 0.045)
							brd = ui.RGBA(52, 211, 153, 0.20)
							txtCol = th.TextMuted
						}
						if ro {
							txtCol = th.TextMuted
						}
						row := ui.Row(c).
							Width(width).
							Padding(7, 10).
							Radius(9).
							Background(bg).
							Border(0.8, brd).
							AlignItems(ui.Center).
							Gap(8).
							Label("勾选:" + chk.Text)
						if !ro {
							row = applyHoverLift(row, 9, false).Cursor(ui.CursorPointer)
						}
						row.Children(func() {
							ui.Box(c).Size(14, 14).Radius(7).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								if chk.Checked {
									p.Fill(r, ui.RGBA(16, 185, 129, 0.16), 7)
									p.Stroke(r, ui.Hex("#34D399"), 7, 1.3)
								} else {
									p.Stroke(r, ui.RGBA(255, 255, 255, 0.28), 7, 1.3)
								}
							}).Children(func() {
								if chk.Checked {
									ui.Box(c).Size(14, 14).Padding(2.5).Draw(func(p *ui.Painter, r ui.Rect) {
										paintWonderIcon(p, "check", r, ui.Hex("#6ee7b7"))
									})
								}
							})
							ui.Column(c).Grow(1).Gap(1).Children(func() {
								ui.Text(c, chk.Text).FontSize(11.2).LineHeight(1.40).TextColor(txtCol)
								if chk.Hint != "" {
									hEl := ui.Text(c, chk.Hint).FontSize(9.8).TextColor(th.TextMuted)
									applySmartMono(hEl, chk.Hint)
								}
							})
						})
						if !ro && row.Clicked() && ctrl != nil {
							ctrl.ToggleStickyChecklist(ctx.StickyID, ctx.DropID, blockIndex, itemIdx)
						}
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "diff", priority: 75,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			adds, dels := 0, 0
			for _, dl := range picked.DiffLines {
				switch dl.Kind {
				case "add":
					adds++
				case "del":
					dels++
				}
			}
			title := picked.DiffTitle
			if title == "" {
				title = "代码变更"
			}
			ui.Row(c).Width(width).AlignItems(ui.Center).Gap(6).Children(func() {
				tEl := ui.Text(c, compactPreview(title, 20)).FontSize(10.8).TextColor(th.TextPrimary).Grow(1).SingleLine()
				applySmartMono(tEl, title)
				ui.Text(c, fmt.Sprintf("+%d", adds)).Font(fontCodeMono).FontSize(10.5).FontWeight(700).TextColor(ui.Hex("#6EE7B7")).SingleLine()
				ui.Text(c, fmt.Sprintf("-%d", dels)).Font(fontCodeMono).FontSize(10.5).FontWeight(700).TextColor(th.FailText).SingleLine()
			})
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			th := ctx.Theme
			ui.Column(c).
				Width(width).
				Radius(10).
				Clip().
				Background(ui.Hex("#07080b")).
				Border(0.8, ui.RGBA(255, 255, 255, 0.08)).
				Gap(0).
				Children(func() {
					title := block.DiffTitle
					if title == "" {
						title = block.Title
					}
					if title == "" {
						title = "代码 Diff"
					}
					adds, dels := 0, 0
					for _, dl := range block.DiffLines {
						switch dl.Kind {
						case "add":
							adds++
						case "del":
							dels++
						}
					}
					ui.Row(c).
						Width(width).
						Padding(6, 10).
						Background(ui.RGBA(255, 255, 255, 0.035)).
						BorderWidth(0, 0, 0.8, 0).
						BorderColor(ui.RGBA(255, 255, 255, 0.06)).
						AlignItems(ui.Center).
						Gap(6).
						Children(func() {
							ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "code", r, ui.Hex("#9ea4b0"))
							})
							tEl := ui.Text(c, title).FontSize(10.2).FontWeight(600).TextColor(ui.Hex("#9ea4b0")).Grow(1).SingleLine()
							applySmartMono(tEl, title)
							if adds > 0 || dels > 0 {
								ui.Text(c, fmt.Sprintf("+%d", adds)).Font(fontCodeMono).FontSize(10.0).FontWeight(700).TextColor(ui.Hex("#6EE7B7")).SingleLine()
								ui.Text(c, fmt.Sprintf("-%d", dels)).Font(fontCodeMono).FontSize(10.0).FontWeight(700).TextColor(th.FailText).SingleLine()
							}
						})
					maxLines := len(block.DiffLines)
					const diffDisplayCap = 64
					if maxLines > diffDisplayCap {
						maxLines = diffDisplayCap
					}
					ui.Column(c).Width(width).Padding(5, 0).Gap(1).Children(func() {
						for i := 0; i < maxLines; i++ {
							dl := block.DiffLines[i]
							bg := ui.Transparent
							col := ui.Hex("#9ca3af")
							switch dl.Kind {
							case "add":
								bg = ui.RGBA(16, 185, 129, 0.10)
								col = ui.Hex("#6EE7B7")
							case "del":
								bg = ui.RGBA(244, 63, 94, 0.10)
								col = th.FailText
							case "hunk":
								bg = ui.RGBA(255, 255, 255, 0.02)
								col = ui.Hex("#7c7f8c")
							}
							ui.Box(c).Width(width).Padding(1.5, 10).Background(bg).Children(func() {
								ui.Text(c, dl.Text).Font(fontCodeMono).FontSize(10.2).LineHeight(1.48).TextColor(col)
							})
						}
						if extra := len(block.DiffLines) - maxLines; extra > 0 {
							ui.Box(c).Width(width).Padding(3, 10).Children(func() {
								ui.Text(c, fmt.Sprintf("… 另有 %d 行变更（可在「详情」查看完整说明）", extra)).FontSize(9.8).TextColor(th.TextMuted).SingleLine()
							})
						}
					})
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "image", priority: 35,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			capTxt := picked.Caption
			if capTxt == "" {
				capTxt = filepath.Base(picked.ImagePath)
			}
			ui.Text(c, "🖼 "+compactPreview(capTxt, 32)).FontSize(10.6).TextColor(th.TextSecondary).SingleLine()
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, blockIndex int, width float32, ctx ResultCardCtx) {
			ctrl, th, scopeKey := ctx.Ctrl, ctx.Theme, ctx.ScopeKey
			ui.Column(c).
				Width(width).
				Padding(8, 8).
				Radius(10).
				Background(th.InputBg).
				Border(0.8, ui.RGBA(255, 255, 255, 0.075)).
				Gap(5).
				Children(func() {
					if ctrl != nil {
						if src, ok := ctrl.CachedImage(block.ImagePath); ok && src != nil {
							iw, ih := ui.ImageSize(src)
							maxW := width - 16
							dispW := maxW
							dispH := float32(130)
							if iw > 0 && ih > 0 {
								dispH = dispW * (ih / iw)
								if dispH > 180 {
									dispH = 180
									dispW = dispH * (iw / ih)
								}
							}
							ui.Image(c, src).Size(dispW, dispH).Radius(7)
							goto caption
						}
					}
					c.Key(fmt.Sprintf("%s:img-open:%d", scopeKey, blockIndex))
					{
						fallback := ui.Row(c).Width(width-16).Padding(7, 9).Radius(8).Background(ui.RGBA(255, 255, 255, 0.04)).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("打开图片")
						fallback.Children(func() {
							ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "image", r, th.TextSecondary)
							})
							ui.Text(c, compactPreview(filepath.Base(block.ImagePath), 28)).Font(fontCodeMono).FontSize(10.4).TextColor(th.TextSecondary).Grow(1).SingleLine()
						})
						if fallback.Clicked() && ctrl != nil && ctrl.Callbacks.OnOpenPath != nil {
							ctrl.Callbacks.OnOpenPath(block.ImagePath)
						}
					}
				caption:
					if block.Caption != "" {
						ui.Text(c, block.Caption).FontSize(10.2).TextColor(th.TextMuted)
					}
				})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "actions", priority: 10,
		peekFn: func(*ui.Context, runner.CardBlock, float32, ResultCardCtx) bool { return false },
		fullFn: func(c *ui.Context, block runner.CardBlock, blockIndex int, width float32, ctx ResultCardCtx) {
			ctrl, th, now, scopeKey := ctx.Ctrl, ctx.Theme, ctx.Now, ctx.ScopeKey
			narrow := width < 330
			ro := ctx.ReadOnly
			perRow := 3
			if narrow {
				perRow = 2
			}
			ui.Column(c).Width(width).Gap(5).Children(func() {
				if block.Title != "" {
					renderBlockHeader(c, "play", block.Title, th)
				}
				for start := 0; start < len(block.Actions); start += perRow {
					end := start + perRow
					if end > len(block.Actions) {
						end = len(block.Actions)
					}
					ui.Row(c).Width(width).Gap(6).Children(func() {
						for aIdx := start; aIdx < end; aIdx++ {
							act := block.Actions[aIdx]
							btnTitle := resolveCardActionDisplayTitle(ctrl, ctx.DropID, ctx.CallerDropID, act)
							isSafeCopy := act.Kind == "copy" || act.Kind == "copy_checked" || act.Kind == "copy_unchecked"
							disabled := ro && !isSafeCopy

							c.Key(fmt.Sprintf("%s:act:%d:%d:%s", scopeKey, blockIndex, aIdx, act.ID))
							bg := ui.RGBA(255, 255, 255, 0.06)
							brd := ui.RGBA(255, 255, 255, 0.12)
							txtCol := th.TextPrimary
							lightSurf := false
							if disabled {
								bg = ui.RGBA(255, 255, 255, 0.025)
								brd = ui.RGBA(255, 255, 255, 0.05)
								txtCol = th.TextMuted
							} else {
								switch act.Tone {
								case "primary":
									bg = ui.Hex("#F4F4F5")
									brd = ui.Transparent
									txtCol = th.InkDark
									lightSurf = true
								case "danger":
									bg = th.FailBg
									brd = th.FailBorder
									txtCol = th.FailText
								}
							}
							growFactor := float32(1)
							if act.Tone == "primary" && len([]rune(btnTitle)) > 14 && (end-start) >= 2 && width >= 360 {
								growFactor = 1.85
							}
							btn := ui.Box(c).
								Grow(growFactor).
								Height(29).
								Padding(0, 12).
								Radius(8).
								Background(bg).
								Border(0.8, brd).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Label(btnTitle)
							if !disabled {
								btn = applyHoverLift(btn, 8, lightSurf).Cursor(ui.CursorPointer)
							}
							btn.Children(func() {
								ui.Text(c, btnTitle).FontSize(11.0).FontWeight(640).TextColor(txtCol).SingleLine()
							})
							if !disabled && btn.Clicked() && ctrl != nil {
								ctrl.TriggerBlockAction(ctx.StickyID, ctx.DropID, ctx.Blocks, act, now)
							}
						}
					})
				}
			})
		},
	})

	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "markdown", priority: 20,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			th := ctx.Theme
			if strings.TrimSpace(picked.Markdown) == "" {
				return false
			}
			first := strings.Split(strings.TrimSpace(picked.Markdown), "\n")[0]
			ui.Text(c, compactPreview(first, 40)).FontSize(10.8).TextColor(th.TextSecondary).SingleLine()
			return true
		},
		fullFn: func(c *ui.Context, block runner.CardBlock, _ int, width float32, ctx ResultCardCtx) {
			ui.Box(c).
				Width(width).
				Padding(8, 10).
				Radius(10).
				Clip().
				Background(ctx.Theme.InputBg).
				Border(0.7, ui.RGBA(255, 255, 255, 0.07)).
				Children(func() {
					renderMarkdownBlock(c, ctx.Ctrl, block.Markdown, width-20, ctx.Theme, true)
				})
		},
	})
}
