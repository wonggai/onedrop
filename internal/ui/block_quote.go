package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/runner"
)

func colorWithAlpha(col ui.Color, a float32) ui.Color {
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	col.A = uint8(math.Round(float64(a * 255)))
	return col
}

type quotePalette struct {
	Dir     int // +1 up | -1 down | 0 flat
	Stroke  ui.Color
	Ink     ui.Color
	PillBg  ui.Color
	PillBrd ui.Color
	AreaTop ui.Color
	AreaBot ui.Color
	UpBar   ui.Color
	DownBar ui.Color
}

func resolveQuotePalette(q *runner.QuoteBlock) quotePalette {
	isUS := q != nil && (strings.EqualFold(q.MarketColor, "us") ||
		(strings.TrimSpace(q.MarketColor) == "" && strings.HasSuffix(strings.ToUpper(strings.TrimSpace(q.Symbol)), ".US")))

	upCol := ui.Hex("#FB7185")
	upInk := ui.Hex("#FDA4AF")
	upBg := ui.RGBA(244, 63, 94, 0.18)
	upBrd := ui.RGBA(251, 113, 133, 0.44)
	upTop := ui.RGBA(244, 63, 94, 0.34)
	upBot := ui.RGBA(244, 63, 94, 0.02)

	downCol := ui.Hex("#34D399")
	downInk := ui.Hex("#6EE7B7")
	downBg := ui.RGBA(16, 185, 129, 0.17)
	downBrd := ui.RGBA(52, 211, 153, 0.42)
	downTop := ui.RGBA(16, 185, 129, 0.32)
	downBot := ui.RGBA(16, 185, 129, 0.02)

	if isUS {
		upCol, downCol = downCol, upCol
		upInk, downInk = downInk, upInk
		upBg, downBg = downBg, upBg
		upBrd, downBrd = downBrd, upBrd
		upTop, downTop = downTop, upTop
		upBot, downBot = downBot, upBot
	}

	dirVal := float64(0)
	if q != nil {
		if math.Abs(q.Change) > 1e-6 {
			dirVal = q.Change
		} else if math.Abs(q.ChangePct) > 1e-6 {
			dirVal = q.ChangePct
		} else if q.PrevClose > 0 && q.Price > 0 {
			dirVal = q.Price - q.PrevClose
		}
	}

	if dirVal > 0 {
		return quotePalette{Dir: 1, Stroke: upCol, Ink: upInk, PillBg: upBg, PillBrd: upBrd, AreaTop: upTop, AreaBot: upBot, UpBar: upCol, DownBar: downCol}
	}
	if dirVal < 0 {
		return quotePalette{Dir: -1, Stroke: downCol, Ink: downInk, PillBg: downBg, PillBrd: downBrd, AreaTop: downTop, AreaBot: downBot, UpBar: upCol, DownBar: downCol}
	}
	flat := ui.Hex("#9A9DA9")
	return quotePalette{
		Dir:     0,
		Stroke:  flat,
		Ink:     flat,
		PillBg:  ui.RGBA(255, 255, 255, 0.06),
		PillBrd: ui.RGBA(255, 255, 255, 0.14),
		AreaTop: ui.RGBA(255, 255, 255, 0.12),
		AreaBot: ui.RGBA(255, 255, 255, 0.01),
		UpBar:   upCol,
		DownBar: downCol,
	}
}

func drawQuoteDirectionTriangle(c *ui.Context, dir int, col ui.Color) {
	if dir == 0 {
		return
	}
	ui.Box(c).Size(7, 7).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		cx := r.X + r.W*0.5
		cy := r.Y + r.H*0.5
		path := &ui.Path{}
		if dir > 0 {
			path.MoveTo(cx, r.Y+0.8).LineTo(r.X+r.W-0.5, cy+2.4).LineTo(r.X+0.5, cy+2.4).Close()
		} else {
			path.MoveTo(r.X+0.5, cy-2.0).LineTo(r.X+r.W-0.5, cy-2.0).LineTo(cx, r.Y+r.H-0.6).Close()
		}
		p.FillPath(path, col)
	})
}

func formatSignedPrice(v float64) string {
	if math.Abs(v) < 0.0005 {
		return "0.00"
	}
	if v > 0 {
		return fmt.Sprintf("+%.2f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

func formatSignedPct(v float64) string {
	if math.Abs(v) < 0.005 {
		return "0.00%"
	}
	if v > 0 {
		return fmt.Sprintf("+%.2f%%", v)
	}
	return fmt.Sprintf("%.2f%%", v)
}

func collectQuoteStats(q *runner.QuoteBlock) []runner.QuoteStat {
	if q == nil {
		return nil
	}
	if len(q.Stats) > 0 {
		return q.Stats
	}
	var out []runner.QuoteStat
	addNum := func(lbl string, v float64) {
		if v <= 0 {
			return
		}
		tone := ""
		if q.PrevClose > 0 {
			if v > q.PrevClose+1e-6 {
				tone = "up"
			} else if v < q.PrevClose-1e-6 {
				tone = "down"
			}
		}
		out = append(out, runner.QuoteStat{Label: lbl, Value: fmt.Sprintf("%.2f", v), Tone: tone})
	}
	addStr := func(lbl, v string) {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, runner.QuoteStat{Label: lbl, Value: s})
		}
	}
	addNum("今开", q.Open)
	addNum("最高", q.High)
	addNum("最低", q.Low)
	addStr("换手率", q.TurnoverRate)
	addStr("成交额", q.Turnover)
	addStr("振幅", q.Amplitude)
	addStr("市盈率", q.PE)
	addStr("总市值", q.MarketCap)
	return out
}

func quoteStatColor(tone string, pal quotePalette, th ThemeTokens) ui.Color {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "up":
		return pal.UpBar
	case "down":
		return pal.DownBar
	case "amber":
		return ui.Hex("#FCD34D")
	default:
		return th.TextPrimary
	}
}

func registerQuoteBlockRenderer() {
	RegisterBlockRenderer(&funcBlockRenderer{
		typ: "quote", priority: 95,
		peekFn: func(c *ui.Context, picked runner.CardBlock, width float32, ctx ResultCardCtx) bool {
			q := picked.Quote
			if q == nil || q.Price <= 0 {
				return false
			}
			th := ctx.Theme
			pal := resolveQuotePalette(q)
			hasSeries := len(q.Intraday) >= 2 || len(q.Candles) >= 2
			ui.Box(c).
				Width(width).
				Padding(7, 9).
				Radius(10).
				Clip().
				Background(th.InputBg).
				Border(0.8, colorWithAlpha(pal.Stroke, 0.28)).
				Children(func() {
					ui.Row(c).Width(width - 18).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Column(c).Grow(1).Gap(2).Clip().Children(func() {
							ui.Text(c, compactPreview(q.Name, 10)).FontSize(12.4).FontWeight(670).TextColor(th.TextPrimary).SingleLine()
							ui.Text(c, compactPreview(q.Symbol, 14)).Font(fontCodeMono).FontSize(9.5).TextColor(th.TextMuted).SingleLine()
						})
						if hasSeries {
							ui.Box(c).Size(68, 26).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								drawQuoteSparkline(p, r, q, pal)
							})
						}
						ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(2).Children(func() {
							ui.Text(c, fmt.Sprintf("%.2f", q.Price)).Font(fontCodeMono).FontSize(15.2).FontWeight(740).TextColor(pal.Ink).SingleLine()
							ui.Box(c).
								Padding(1.5, 6).
								Radius(999).
								Background(pal.PillBg).
								Border(0.8, pal.PillBrd).
								Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
										drawQuoteDirectionTriangle(c, pal.Dir, pal.Ink)
										ui.Text(c, formatSignedPct(q.ChangePct)).Font(fontCodeMono).FontSize(9.6).FontWeight(680).TextColor(pal.Ink).SingleLine()
									})
								})
						})
					})
				})
			return true
		},
		fullFn: renderQuoteBlockFull,
	})
}

func renderQuoteBlockFull(c *ui.Context, block runner.CardBlock, blkIdx int, width float32, ctx ResultCardCtx) {
	q := block.Quote
	if q == nil {
		return
	}
	th, ctrl, scopeKey := ctx.Theme, ctx.Ctrl, ctx.ScopeKey
	pal := resolveQuotePalette(q)
	innerW := width - 22
	if innerW < 180 {
		innerW = 180
	}

	hasIntraday := len(q.Intraday) >= 2
	hasCandles := len(q.Candles) >= 2
	mode := "intraday"
	if ctrl != nil {
		mode = ctrl.QuoteMode(scopeKey)
	}
	if mode == "kline" && !hasCandles {
		mode = "intraday"
	}
	if mode == "intraday" && !hasIntraday && hasCandles {
		mode = "kline"
	}

	ui.Column(c).
		Width(width).
		Padding(9, 11).
		Radius(11).
		Clip().
		Background(th.InputBg).
		Border(0.85, colorWithAlpha(pal.Stroke, 0.30)).
		Gap(8).
		Children(func() {
			// Subtle directional top accent bar for instant up/down recognition.
			ui.Box(c).Width(innerW).Height(2).Radius(1).Background(colorWithAlpha(pal.Stroke, 0.72))

			// 1. Header: Name + Symbol + Market/Status left | Hero Price + Prominent Change Pill right.
			ui.Row(c).Width(innerW).AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(8).Children(func() {
				ui.Column(c).Grow(1).Gap(4).Clip().Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(5).Clip().Children(func() {
						ui.Text(c, compactPreview(q.Name, 14)).FontSize(14.0).FontWeight(690).TextColor(th.TextPrimary).SingleLine()
						if s := strings.TrimSpace(q.Symbol); s != "" {
							ui.Box(c).
								Padding(1, 5.5).
								Radius(4.5).
								Background(ui.RGBA(255, 255, 255, 0.06)).
								Shrink(0).
								Children(func() {
									ui.Text(c, s).Font(fontCodeMono).FontSize(9.8).TextColor(th.TextSecondary).SingleLine()
								})
						}
					})
					var metaParts []string
					if m := strings.TrimSpace(q.Market); m != "" {
						if width < 332 {
							m = strings.TrimPrefix(m, "A股 · ")
						}
						metaParts = append(metaParts, m)
					}
					if st := strings.TrimSpace(q.Status); st != "" {
						metaParts = append(metaParts, st)
					}
					if qt := strings.TrimSpace(q.QuoteTime); qt != "" {
						if width < 332 && len(qt) > 8 {
							// Keep HH:MM cleanly inside narrow Focus / Wide left columns without ellipsis truncation.
							if sp := strings.LastIndex(qt, " "); sp > 0 && sp+1 < len(qt) {
								qt = qt[sp+1:]
							}
						}
						metaParts = append(metaParts, qt)
					}
					if len(metaParts) > 0 {
						ui.Text(c, strings.Join(metaParts, " · ")).Font(fontCodeMono).FontSize(9.5).TextColor(th.TextMuted).SingleLine()
					}
					if q.PrevClose > 0 {
						refLabel := fmt.Sprintf("昨收 %.2f", q.PrevClose)
						if q.Open > 0 {
							refLabel += fmt.Sprintf(" · 今开 %.2f", q.Open)
						}
						ui.Text(c, refLabel).Font(fontCodeMono).FontSize(9.5).TextColor(th.TextSecondary).SingleLine()
					}
				})

				ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
					ui.Text(c, fmt.Sprintf("%.2f", q.Price)).Font(fontCodeMono).FontSize(24.5).FontWeight(760).TextColor(pal.Ink).SingleLine()
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, formatSignedPrice(q.Change)).Font(fontCodeMono).FontSize(11.4).FontWeight(680).TextColor(pal.Ink).SingleLine()
						ui.Box(c).
							Padding(2, 7.5).
							Radius(999).
							Background(pal.PillBg).
							Border(0.9, pal.PillBrd).
							Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(3.5).Children(func() {
									drawQuoteDirectionTriangle(c, pal.Dir, pal.Ink)
									ui.Text(c, formatSignedPct(q.ChangePct)).Font(fontCodeMono).FontSize(11.0).FontWeight(700).TextColor(pal.Ink).SingleLine()
								})
							})
					})
				})
			})

			// 2. Chart Mode Segmented Switcher & Interactive Native Metal Plot.
			if hasIntraday || hasCandles {
				ui.Row(c).Width(innerW).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
					if hasIntraday && hasCandles {
						ui.Row(c).
							Padding(2, 2).
							Radius(7).
							Background(ui.RGBA(255, 255, 255, 0.045)).
							Border(0.7, ui.RGBA(255, 255, 255, 0.09)).
							Gap(2).
							Children(func() {
								modes := []struct {
									id, label string
								}{
									{id: "intraday", label: "分时"},
									{id: "kline", label: "日K"},
								}
								for _, m := range modes {
									active := mode == m.id
									bg := ui.Transparent
									fg := th.TextMuted
									if active {
										bg = ui.RGBA(255, 255, 255, 0.14)
										fg = th.TextPrimary
									}
									c.Key(fmt.Sprintf("%s:qmode:%d:%s", scopeKey, blkIdx, m.id))
									b := ui.Box(c).
										Padding(2.5, 9).
										Radius(5).
										Background(bg).
										Cursor(ui.CursorPointer).
										Label(m.label)
									b.Children(func() {
										ui.Text(c, m.label).FontSize(10.2).FontWeight(630).TextColor(fg).SingleLine()
									})
									if b.Clicked() && ctrl != nil {
										ctrl.SetQuoteMode(scopeKey, m.id)
									}
								}
							})
					} else {
						lbl := "分时走势"
						if mode == "kline" {
							lbl = fmt.Sprintf("近 %d 日日K", len(q.Candles))
						}
						ui.Text(c, lbl).FontSize(10.2).FontWeight(630).TextColor(th.TextSecondary).SingleLine()
					}

					legend := "悬停图表查看精确点位"
					if mode == "intraday" && q.PrevClose > 0 {
						legend = fmt.Sprintf("虚线昨收 %.2f · 黄线均价", q.PrevClose)
					} else if mode == "kline" {
						legend = fmt.Sprintf("近%d日K线 · 黄线MA5", len(q.Candles))
					}
					ui.Text(c, legend).Font(fontCodeMono).FontSize(9.4).TextColor(th.TextMuted).SingleLine()
				})

				chartH := float32(136)
				if ctx.Host == "board" && ctx.Tier != TierWide {
					chartH = 104
				} else if width >= 440 {
					chartH = 146
				}
				c.Key(fmt.Sprintf("%s:qchart:%d:%s", scopeKey, blkIdx, mode))
				chartBox := ui.Box(c).
					Width(innerW).
					Height(chartH).
					Radius(8).
					Clip().
					Background(ui.RGBA(255, 255, 255, 0.018)).
					Border(0.7, ui.RGBA(255, 255, 255, 0.075)).
					Cursor(ui.CursorCrosshair)
				chartBox.Draw(func(p *ui.Painter, r ui.Rect) {
					px, py, over := chartBox.PointerPosition()
					if mode == "kline" {
						drawQuoteKlineChart(p, r, q, pal, th, px, py, over)
					} else {
						drawQuoteIntradayChart(p, r, q, pal, th, px, py, over)
					}
				})
			}

			// 3. Adaptive OHLC & Market Metrics Grid (ZERO overflow across all tiers).
			stats := collectQuoteStats(q)
			if len(stats) > 0 {
				cols := 4
				if innerW < 300 {
					cols = 2
				}
				gap := float32(6)
				cellW := (innerW - float32(cols-1)*gap) / float32(cols)
				ui.Box(c).Width(innerW).Height(1).Background(ui.RGBA(255, 255, 255, 0.06))
				ui.Column(c).
					Width(innerW).
					Gap(6).
					Children(func() {
						for start := 0; start < len(stats); start += cols {
							end := start + cols
							if end > len(stats) {
								end = len(stats)
							}
							ui.Row(c).Width(innerW).Gap(gap).Children(func() {
								for i := start; i < end; i++ {
									st := stats[i]
									valCol := quoteStatColor(st.Tone, pal, th)
									ui.Column(c).Width(cellW).Gap(1.5).Clip().Children(func() {
										ui.Text(c, st.Label).FontSize(9.2).TextColor(th.TextMuted).SingleLine()
										ui.Text(c, st.Value).Font(fontCodeMono).FontSize(10.8).FontWeight(620).TextColor(valCol).SingleLine()
									})
								}
							})
						}
					})
			}
		})
}

func drawQuoteSparkline(p *ui.Painter, r ui.Rect, q *runner.QuoteBlock, pal quotePalette) {
	var vals []float64
	if len(q.Intraday) >= 2 {
		vals = make([]float64, len(q.Intraday))
		for i, pt := range q.Intraday {
			vals[i] = pt.Price
		}
	} else {
		vals = make([]float64, len(q.Candles))
		for i, cd := range q.Candles {
			vals[i] = cd.Close
		}
	}
	if len(vals) < 2 {
		return
	}
	minV, maxV := vals[0], vals[0]
	for _, v := range vals[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	if q.PrevClose > 0 {
		minV = math.Min(minV, q.PrevClose)
		maxV = math.Max(maxV, q.PrevClose)
	}
	span := math.Max(1e-4, maxV-minV)
	padX, padY := float32(2), float32(3)
	pw := r.W - padX*2
	ph := r.H - padY*2
	pts := make([][2]float32, len(vals))
	for i, v := range vals {
		x := r.X + padX + float32(i)/float32(len(vals)-1)*pw
		y := r.Y + padY + ph - float32((v-minV)/span)*ph
		pts[i] = [2]float32{x, y}
	}
	if q.PrevClose >= minV && q.PrevClose <= maxV {
		py := r.Y + padY + ph - float32((q.PrevClose-minV)/span)*ph
		dp := (&ui.Path{}).Dash(0, 2, 2).MoveTo(r.X+padX, py).LineTo(r.X+r.W-padX, py)
		p.StrokePath(dp, 0.9, ui.RGBA(255, 255, 255, 0.28))
	}
	p.StrokePolyline(pts, 1.8, pal.Stroke)
	last := pts[len(pts)-1]
	p.FillPath((&ui.Path{}).Circle(last[0], last[1], 3.8), colorWithAlpha(pal.Stroke, 0.30))
	p.FillPath((&ui.Path{}).Circle(last[0], last[1], 2.0), ui.Hex("#FFFFFF"))
}

func drawQuoteIntradayChart(p *ui.Painter, r ui.Rect, q *runner.QuoteBlock, pal quotePalette, th ThemeTokens, ptrX, _ float32, over bool) {
	n := len(q.Intraday)
	if n < 2 {
		return
	}
	padL, padR := float32(8), float32(8)
	padT, padB := float32(14), float32(5)
	plotW := r.W - padL - padR
	totalH := r.H - padT - padB
	if plotW <= 10 || totalH <= 32 {
		return
	}
	timeRowH := float32(13)
	priceH := (totalH - timeRowH - 4) * 0.74
	labelPad := float32(11)
	innerPriceH := priceH - labelPad*2
	if innerPriceH < 20 {
		innerPriceH = priceH
		labelPad = 0
	}
	plotTop := r.Y + padT + labelPad
	timeY := r.Y + padT + priceH + 3
	sepY := timeY + timeRowH
	volTop := sepY + 3
	volH := r.H - padB - (volTop - r.Y)

	minP, maxP := q.Intraday[0].Price, q.Intraday[0].Price
	if q.PrevClose > 0 {
		minP = math.Min(minP, q.PrevClose)
		maxP = math.Max(maxP, q.PrevClose)
	}
	maxVol := float64(0)
	hasAvg := false
	for _, pt := range q.Intraday {
		if pt.Price < minP {
			minP = pt.Price
		}
		if pt.Price > maxP {
			maxP = pt.Price
		}
		if pt.Avg > 0 {
			hasAvg = true
			if pt.Avg < minP {
				minP = pt.Avg
			}
			if pt.Avg > maxP {
				maxP = pt.Avg
			}
		}
		if pt.Volume > maxVol {
			maxVol = pt.Volume
		}
	}
	rawSpan := math.Max(0.02, maxP-minP)
	minP -= rawSpan * 0.08
	maxP += rawSpan * 0.08
	span := maxP - minP

	mapX := func(i int) float32 {
		return r.X + padL + float32(i)/float32(n-1)*plotW
	}
	mapY := func(v float64) float32 {
		return plotTop + innerPriceH - float32((v-minP)/span)*innerPriceH
	}

	// Top & bottom subtle price plot guides + time/volume divider.
	p.Line(r.X+padL, r.Y+padT, r.X+r.W-padR, r.Y+padT, 0.5, ui.RGBA(255, 255, 255, 0.055))
	p.Line(r.X+padL, r.Y+padT+priceH, r.X+r.W-padR, r.Y+padT+priceH, 0.5, ui.RGBA(255, 255, 255, 0.07))
	p.Line(r.X+padL, sepY, r.X+r.W-padR, sepY, 0.5, ui.RGBA(255, 255, 255, 0.06))

	// Previous close dashed baseline.
	if q.PrevClose > 0 {
		refY := mapY(q.PrevClose)
		dash := (&ui.Path{}).Dash(0, 3, 3).MoveTo(r.X+padL, refY).LineTo(r.X+r.W-padR, refY)
		p.StrokePath(dash, 1.0, ui.RGBA(255, 255, 255, 0.34))
		if math.Abs(float64(refY-(r.Y+padT))) > 12 && math.Abs(float64(refY-(r.Y+padT+priceH))) > 12 {
			p.Text(r.X+padL, refY-11, fmt.Sprintf("昨收 %.2f", q.PrevClose), 8.6, ui.RGBA(205, 208, 218, 0.78))
		}
	}

	// Area fill + VWAP + bold price polyline.
	pts := make([][2]float32, n)
	areaPath := &ui.Path{}
	baseY := r.Y + padT + priceH
	for i, pt := range q.Intraday {
		px, py := mapX(i), mapY(pt.Price)
		pts[i] = [2]float32{px, py}
		if i == 0 {
			areaPath.MoveTo(px, baseY).LineTo(px, py)
		} else {
			areaPath.LineTo(px, py)
		}
	}
	areaPath.LineTo(pts[n-1][0], baseY).Close()
	p.FillPathGradient(areaPath, ui.LinearGradient{From: pal.AreaTop, To: pal.AreaBot, Angle: 180})

	if hasAvg {
		var avgPts [][2]float32
		for i, pt := range q.Intraday {
			if pt.Avg > 0 {
				avgPts = append(avgPts, [2]float32{mapX(i), mapY(pt.Avg)})
			}
		}
		if len(avgPts) >= 2 {
			p.StrokePolyline(avgPts, 1.2, ui.RGBA(251, 191, 36, 0.84))
		}
	}

	p.StrokePolyline(pts, 2.2, pal.Stroke)

	// Glowing live endpoint dot.
	last := pts[n-1]
	p.FillPath((&ui.Path{}).Circle(last[0], last[1], 5.5), colorWithAlpha(pal.Stroke, 0.34))
	p.FillPath((&ui.Path{}).Circle(last[0], last[1], 2.6), ui.Hex("#FFFFFF"))

	// Volume histogram along bottom (clamped max barW so early morning sessions look crisp).
	if maxVol > 0 && volH > 4 {
		barW := plotW / float32(n) * 0.64
		if barW < 2.0 {
			barW = 2.0
		} else if barW > 10.0 {
			barW = 10.0
		}
		for i, pt := range q.Intraday {
			if pt.Volume <= 0 {
				continue
			}
			bh := float32(pt.Volume/maxVol) * volH
			if bh < 1.5 {
				bh = 1.5
			}
			cx := mapX(i)
			col := pal.UpBar
			if i > 0 && pt.Price < q.Intraday[i-1].Price {
				col = pal.DownBar
			}
			p.Fill(ui.Rect{X: cx - barW*0.5, Y: volTop + volH - bh, W: barW, H: bh}, colorWithAlpha(col, 0.68), 0.7)
		}
	}

	// Left price bounds + Right % delta bounds relative to PrevClose.
	p.Text(r.X+padL, r.Y+2, fmt.Sprintf("%.2f", maxP), 8.8, ui.RGBA(212, 212, 216, 0.85))
	p.Text(r.X+padL, baseY-10, fmt.Sprintf("%.2f", minP), 8.8, ui.RGBA(212, 212, 216, 0.85))
	if q.PrevClose > 0 {
		topPct := (maxP - q.PrevClose) / q.PrevClose * 100
		botPct := (minP - q.PrevClose) / q.PrevClose * 100
		topLbl := formatSignedPct(topPct)
		botLbl := formatSignedPct(botPct)
		topCol := th.TextMuted
		if topPct > 0.005 {
			topCol = colorWithAlpha(pal.UpBar, 0.90)
		} else if topPct < -0.005 {
			topCol = colorWithAlpha(pal.DownBar, 0.90)
		}
		botCol := th.TextMuted
		if botPct > 0.005 {
			botCol = colorWithAlpha(pal.UpBar, 0.90)
		} else if botPct < -0.005 {
			botCol = colorWithAlpha(pal.DownBar, 0.90)
		}
		topW := float32(len(topLbl)) * 5.3
		botW := float32(len(botLbl)) * 5.3
		p.Text(r.X+r.W-padR-topW, r.Y+2, topLbl, 8.8, topCol)
		p.Text(r.X+r.W-padR-botW, baseY-10, botLbl, 8.8, botCol)
	}

	// Intraday time axis anchors (start, optional middle, end).
	tStart := q.Intraday[0].Time
	tEnd := q.Intraday[n-1].Time
	p.Text(r.X+padL, timeY, tStart, 8.4, th.TextMuted)
	if n >= 5 && plotW >= 210 {
		tMid := q.Intraday[n/2].Time
		midW := float32(len(tMid)) * 5.0
		p.Text(r.X+padL+plotW*0.5-midW*0.5, timeY, tMid, 8.4, th.TextMuted)
	}
	endW := float32(len(tEnd)) * 5.2
	p.Text(r.X+r.W-padR-endW, timeY, tEnd, 8.4, th.TextMuted)

	// Interactive hover crosshair & floating readout.
	if over && ptrX >= r.X+padL && ptrX <= r.X+r.W-padR {
		ratio := (ptrX - (r.X + padL)) / plotW
		idx := int(math.Round(float64(ratio) * float64(n-1)))
		if idx < 0 {
			idx = 0
		} else if idx >= n {
			idx = n - 1
		}
		pt := q.Intraday[idx]
		hx, hy := pts[idx][0], pts[idx][1]
		p.Line(hx, r.Y+4, hx, r.Y+r.H-4, 0.75, ui.RGBA(255, 255, 255, 0.38))
		p.FillPath((&ui.Path{}).Circle(hx, hy, 3.5), pal.Stroke)
		p.FillPath((&ui.Path{}).Circle(hx, hy, 1.7), ui.Hex("#FFFFFF"))

		pct := 0.0
		if q.PrevClose > 0 {
			pct = (pt.Price - q.PrevClose) / q.PrevClose * 100
		}
		txt := fmt.Sprintf("%s  %.2f  %s", pt.Time, pt.Price, formatSignedPct(pct))
		badgeW := float32(len([]rune(txt)))*5.8 + 12
		p.Fill(ui.Rect{X: r.X + padL, Y: r.Y + 4, W: badgeW, H: 15}, ui.RGBA(12, 13, 18, 0.92), 4)
		p.Stroke(ui.Rect{X: r.X + padL, Y: r.Y + 4, W: badgeW, H: 15}, ui.RGBA(255, 255, 255, 0.16), 4, 0.6)
		p.Text(r.X+padL+6, r.Y+6.5, txt, 9.2, pal.Ink)
	}
}

func drawQuoteKlineChart(p *ui.Painter, r ui.Rect, q *runner.QuoteBlock, pal quotePalette, th ThemeTokens, ptrX, _ float32, over bool) {
	n := len(q.Candles)
	if n < 2 {
		return
	}
	padL, padR := float32(8), float32(8)
	padT, padB := float32(14), float32(5)
	plotW := r.W - padL - padR
	totalH := r.H - padT - padB
	if plotW <= 10 || totalH <= 32 {
		return
	}
	timeRowH := float32(13)
	priceH := (totalH - timeRowH - 4) * 0.74
	labelPad := float32(11)
	innerPriceH := priceH - labelPad*2
	if innerPriceH < 20 {
		innerPriceH = priceH
		labelPad = 0
	}
	plotTop := r.Y + padT + labelPad
	timeY := r.Y + padT + priceH + 3
	sepY := timeY + timeRowH
	volTop := sepY + 3
	volH := r.H - padB - (volTop - r.Y)

	minL, maxH := q.Candles[0].Low, q.Candles[0].High
	maxVol := float64(0)
	for _, cd := range q.Candles {
		if cd.Low < minL {
			minL = cd.Low
		}
		if cd.High > maxH {
			maxH = cd.High
		}
		if cd.Volume > maxVol {
			maxVol = cd.Volume
		}
	}
	rawSpan := math.Max(0.02, maxH-minL)
	minL -= rawSpan * 0.06
	maxH += rawSpan * 0.06
	span := maxH - minL

	stepW := plotW / float32(n)
	bodyW := stepW * 0.58
	if bodyW > 10 {
		bodyW = 10
	} else if bodyW < 2.5 {
		bodyW = 2.5
	}
	mapX := func(i int) float32 {
		return r.X + padL + (float32(i)+0.5)*stepW
	}
	mapY := func(v float64) float32 {
		return plotTop + innerPriceH - float32((v-minL)/span)*innerPriceH
	}

	p.Line(r.X+padL, r.Y+padT+priceH, r.X+r.W-padR, r.Y+padT+priceH, 0.5, ui.RGBA(255, 255, 255, 0.07))
	p.Line(r.X+padL, sepY, r.X+r.W-padR, sepY, 0.5, ui.RGBA(255, 255, 255, 0.06))

	var ma5Pts [][2]float32
	for i, cd := range q.Candles {
		cx := mapX(i)
		isUp := cd.Close >= cd.Open
		col := pal.DownBar
		if isUp {
			col = pal.UpBar
		}
		p.Line(cx, mapY(cd.High), cx, mapY(cd.Low), 1.1, col)
		yo, yc := mapY(cd.Open), mapY(cd.Close)
		topY := yo
		if yc < topY {
			topY = yc
		}
		bh := float32(math.Abs(float64(yc - yo)))
		if bh < 1.5 {
			bh = 1.5
		}
		bodyRect := ui.Rect{X: cx - bodyW*0.5, Y: topY, W: bodyW, H: bh}
		if isUp {
			p.Fill(bodyRect, colorWithAlpha(col, 0.28), 0.5)
			p.Stroke(bodyRect, col, 0.5, 1.0)
		} else {
			p.Fill(bodyRect, col, 0.5)
		}

		if maxVol > 0 && cd.Volume > 0 && volH > 4 {
			vh := float32(cd.Volume/maxVol) * volH
			if vh < 1.5 {
				vh = 1.5
			}
			p.Fill(ui.Rect{X: cx - bodyW*0.5, Y: volTop + volH - vh, W: bodyW, H: vh}, colorWithAlpha(col, 0.66), 0.5)
		}

		start := i - 4
		if start < 0 {
			start = 0
		}
		sum := 0.0
		for j := start; j <= i; j++ {
			sum += q.Candles[j].Close
		}
		ma5Pts = append(ma5Pts, [2]float32{cx, mapY(sum / float64(i-start+1))})
	}
	if len(ma5Pts) >= 2 {
		p.StrokePolyline(ma5Pts, 1.2, ui.RGBA(251, 191, 36, 0.84))
	}

	p.Text(r.X+padL, r.Y+2, fmt.Sprintf("%.2f", maxH-rawSpan*0.08), 8.8, ui.RGBA(212, 212, 216, 0.85))
	p.Text(r.X+padL, r.Y+padT+priceH-10, fmt.Sprintf("%.2f", minL+rawSpan*0.08), 8.8, ui.RGBA(212, 212, 216, 0.85))

	trimDate := func(d string) string {
		if len(d) == 10 && strings.Count(d, "-") == 2 {
			return d[5:]
		}
		return d
	}
	dStart := trimDate(q.Candles[0].Date)
	dEnd := trimDate(q.Candles[n-1].Date)
	p.Text(r.X+padL, timeY, dStart, 8.4, th.TextMuted)
	endW := float32(len(dEnd)) * 5.2
	p.Text(r.X+r.W-padR-endW, timeY, dEnd, 8.4, th.TextMuted)

	if over && ptrX >= r.X+padL && ptrX <= r.X+r.W-padR {
		idx := int((ptrX - (r.X + padL)) / stepW)
		if idx < 0 {
			idx = 0
		} else if idx >= n {
			idx = n - 1
		}
		cd := q.Candles[idx]
		hx := mapX(idx)
		p.Line(hx, r.Y+4, hx, r.Y+r.H-4, 0.75, ui.RGBA(255, 255, 255, 0.38))
		col := pal.DownBar
		if cd.Close >= cd.Open {
			col = pal.UpBar
		}
		txt := fmt.Sprintf("%s 开%.2f 高%.2f 低%.2f 收%.2f", trimDate(cd.Date), cd.Open, cd.High, cd.Low, cd.Close)
		badgeW := float32(len([]rune(txt)))*5.4 + 12
		p.Fill(ui.Rect{X: r.X + padL, Y: r.Y + 4, W: badgeW, H: 15}, ui.RGBA(12, 13, 18, 0.92), 4)
		p.Stroke(ui.Rect{X: r.X + padL, Y: r.Y + 4, W: badgeW, H: 15}, ui.RGBA(255, 255, 255, 0.16), 4, 0.6)
		p.Text(r.X+padL+6, r.Y+6.5, txt, 8.8, col)
	}
}
