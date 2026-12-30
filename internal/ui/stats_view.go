package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/runner"
)

func renderHeaderStatsButton(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	c.Key("hdr-stats")
	bg := ui.Hex("#15161c")
	brd := ui.RGBA(255, 255, 255, 0.09)
	if ctrl.StatsOpen {
		bg = ui.Hex("#20222c")
		brd = th.AccentPillBorder
	}
	btn := ui.Box(c).
		Size(28, 28).
		Radius(999).
		Background(bg).
		Border(0.8, brd).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Shrink(0).
		Label("执行统计").
		Tooltip("查看节点执行次数、耗时与 Token 消耗")
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		iconCol := th.TextSecondary
		if ctrl.StatsOpen || btn.Hovered() {
			iconCol = th.TextPrimary
		}
		paintWonderIcon(p, "stats", ui.Rect{X: r.X + 7, Y: r.Y + 7, W: 14, H: 14}, iconCol)
	})
	if btn.Clicked() {
		ctrl.OpenStats(now)
	}
}

func renderStatsRangeBar(c *ui.Context, ctrl *Controller, th ThemeTokens) {
	labels := []string{"今天", "7天", "30天", "全部"}
	const (
		trackW = float32(248)
		trackH = float32(32)
		slotW  = trackW / 4.0 // 62
		trackR = trackH * 0.5 // 16
	)
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	pos := ctrl.EffectiveStatsRangePos(now)
	signedVel := ctrl.StatsRangeSignedVelocity(now)
	speedAbs := float32(math.Abs(float64(signedVel)))

	c.Key("stats-range-tabs")
	track := ui.Row(c).
		Size(trackW, trackH).
		Radius(trackR).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer)

	track.HandleInput(func(ev ui.InputEvent) bool {
		evTime := ev.Time
		if evTime.IsZero() {
			evTime = now
		}
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 0 {
				ctrl.BeginStatsRangeDrag(ev.X, evTime)
				return true
			}
		case ui.InputPointerMove:
			ctrl.MoveStatsRangePointer(ev.X, trackW, evTime)
			return ctrl.StatsRangeDragging
		case ui.InputPointerUp:
			if ev.Button == 0 && ctrl.StatsRangeDragging {
				ctrl.EndStatsRangeDrag(ev.X, trackW, ev.Canceled, evTime)
				return true
			}
		}
		return false
	})

	isPlasma := th.Name == ThemeModePlasma
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, ui.Hex("#0a0b0e"), trackR)
		trackInset := ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1.0, H: r.H - 1.0}
		p.StrokePath(roundedRectPath(trackInset, max(1, trackR-0.5)), 0.9, ui.RGBA(255, 255, 255, 0.08))

		stretchX := 1.0 + clampFloat32(speedAbs*0.16, 0, 0.14)
		squashY := 1.0 / float32(math.Sqrt(float64(stretchX)))
		baseW := slotW - 4.0
		baseH := trackH - 4.0
		pillW := baseW * stretchX
		pillH := baseH * squashY
		pillR := pillH * 0.5
		capCX := r.X + slotW*(pos+0.5)
		minCX := r.X + 2.0 + pillW*0.5
		maxCX := r.X + r.W - 2.0 - pillW*0.5
		if capCX < minCX {
			capCX = minCX
		} else if capCX > maxCX {
			capCX = maxCX
		}
		pillRect := ui.Rect{
			X: capCX - pillW*0.5,
			Y: r.Y + (r.H-pillH)*0.5,
			W: pillW,
			H: pillH,
		}

		pillBg := ui.RGBA(255, 255, 255, 0.085)
		pillBrd := ui.RGBA(255, 255, 255, 0.16)
		if isPlasma {
			pillBg = th.AccentPillBg
			pillBrd = th.AccentPillBorder
		}
		p.Clip(r, trackR, func() {
			p.Fill(pillRect, pillBg, pillR)
			inset := ui.Rect{X: pillRect.X + 0.5, Y: pillRect.Y + 0.5, W: pillRect.W - 1.0, H: pillRect.H - 1.0}
			p.StrokePath(roundedRectPath(inset, max(1, pillR-0.5)), 0.9, pillBrd)
		})
	})

	hoverActive := track.Hovered() || ctrl.StatsRangeDragging
	mutedCol := ui.Hex("#85858b")
	hoverCol := ui.Hex("#d4d4d8")
	activeCol := ui.Hex("#ededed")
	if isPlasma {
		activeCol = th.AccentPillInk
	}
	track.Children(func() {
		for idx, title := range labels {
			tabIdx := idx
			c.Key(fmt.Sprintf("stats-range:%d", tabIdx))
			lensProx := clampFloat32(1.0-float32(math.Abs(float64(float32(tabIdx)-pos)))/0.62, 0, 1)
			lblCol := blendColorsRGBA(mutedCol, activeCol, lensProx)
			if hoverActive && lensProx < 0.85 {
				slotCX := slotW * (float32(tabIdx) + 0.5)
				hoverProx := clampFloat32(1.0-float32(math.Abs(float64(ctrl.StatsRangeMouseX-slotCX)))/(slotW*0.75), 0, 1)
				lblCol = blendColorsRGBA(lblCol, hoverCol, hoverProx*(1.0-lensProx))
			}
			weight := 400
			if lensProx > 0.5 {
				weight = 500
			}
			ui.Box(c).
				Size(slotW, trackH).
				Radius(trackR).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Label("时间窗:" + title).
				Children(func() {
					ui.Text(c, title).FontSize(12.0).FontWeight(weight).TextColor(lblCol).SingleLine()
				})
		}
	})
}

func renderStatsView(c *ui.Context, ctrl *Controller, th ThemeTokens, w, h float32, now time.Time) {
	sum := ctrl.StatsSnapshot(now)

	const (
		padX       = float32(20)
		summaryH   = float32(101)
		tableHdrH  = float32(32)
		sysFooterH = float32(48)
		rowH       = float32(44)
	)
	innerW := w - padX*2
	if innerW < 320 {
		innerW = 320
	}
	colNode := float32(math.Round(float64(innerW) * 0.36))
	colRuns := float32(math.Round(float64(innerW) * 0.10))
	colRate := float32(math.Round(float64(innerW) * 0.14))
	colDur := float32(math.Round(float64(innerW) * 0.15))
	colTok := innerW - colNode - colRuns - colRate - colDur

	hasSys := sum.SystemRow != nil && sum.TotalRuns > 0
	footerReserve := float32(0)
	if hasSys {
		footerReserve = sysFooterH
	}
	listH := h - summaryH - tableHdrH - footerReserve
	if listH < 88 {
		listH = 88
	}

	c.Key("stats-root")
	ui.Box(c).Size(w, h).Children(func() {
		ui.Column(c).Size(w, h).Children(func() {
			renderStatsSummaryStrip(c, ctrl, sum, w, padX, summaryH)

			if sum.TotalRuns == 0 {
				renderStatsEmptyState(c, ctrl, th, w, h-summaryH)
				return
			}

			renderStatsTableHeader(c, ctrl, th, w, padX, tableHdrH, colNode, colRuns, colRate, colDur, colTok)

			ui.Scroll(c).Size(w, listH).Children(func() {
				ui.Column(c).Width(w).Children(func() {
					for idx, row := range sum.Nodes {
						renderStatsNodeRow(c, ctrl, th, sum.MaxNodeNetTokens, row, idx, w, padX, rowH, colNode, colRuns, colRate, colDur, colTok)
					}
				})
			})

			if hasSys {
				renderStatsSystemRow(c, *sum.SystemRow, w, padX, sysFooterH, colNode, colRuns, colRate, colDur, colTok)
			}
		})

		if ctrl.StatsTipOpen != "" {
			renderStatsTipOverlay(c, ctrl, w, h, padX, innerW)
		}
	})
}

func renderStatsSummaryStrip(c *ui.Context, ctrl *Controller, sum runner.StatsSummary, w, padX, summaryH float32) {
	innerW := w - padX*2
	colW := innerW / 4.0

	runsVal := fmt.Sprintf("%d", sum.TotalRuns)
	runsSub := fmt.Sprintf("Shell %d · 系统调度 %d", sum.ShellRuns, sum.SystemRuns)

	tokVal := formatStatsTokens(sum.NetTokens)
	tokSub := fmt.Sprintf("缓存读 %s", formatStatsTokens(sum.CacheReadTokens))
	if sum.TotalCostUSD > 0 {
		tokSub = fmt.Sprintf("缓存读 %s · Claude $%.2f", formatStatsTokens(sum.CacheReadTokens), sum.TotalCostUSD)
	} else if sum.TotalRuns == 0 {
		tokSub = "缓存读 0"
	}

	rateVal := "—"
	rateSub := "暂无已完成样本"
	if sum.SuccessRate >= 0 {
		rateVal = fmt.Sprintf("%.1f%%", sum.SuccessRate)
		rateSub = fmt.Sprintf("%d 成功 · %d 告警 · %d 失败", sum.PassCount, sum.WarnCount, sum.FailCount)
	}

	durVal := "—"
	durSub := "P95 — · Shell —"
	if sum.AvgDurationMs > 0 {
		durVal = formatStatsDurMs(sum.AvgDurationMs)
		shellStr := "—"
		if sum.HasShell && sum.ShellAvgDurationMs > 0 {
			shellStr = formatStatsDurMs(sum.ShellAvgDurationMs)
		}
		durSub = fmt.Sprintf("P95 %s · Shell %s", formatStatsDurMs(sum.P95DurationMs), shellStr)
	}

	ui.Row(c).
		Size(w, summaryH).
		Padding(16, padX).
		AlignItems(ui.Center).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, ui.RGBA(255, 255, 255, 0.06), 0)
			for i := 1; i <= 3; i++ {
				dx := r.X + padX + colW*float32(i)
				p.Fill(ui.Rect{X: dx, Y: r.Y + 16, W: 1, H: r.H - 32}, ui.RGBA(255, 255, 255, 0.06), 0)
			}
		}).
		Children(func() {
			renderStatsSummaryCol(c, ctrl, "runs", "执行次数", "", runsVal, runsSub, colW, 0, 16)
			renderStatsSummaryCol(c, ctrl, "tok", "净 Token", "tok", tokVal, tokSub, colW, 16, 16)
			renderStatsSummaryCol(c, ctrl, "rate", "完成率", "rate", rateVal, rateSub, colW, 16, 16)
			renderStatsSummaryCol(c, ctrl, "dur", "平均耗时", "", durVal, durSub, colW, 16, 0)
		})
}

func renderStatsSummaryCol(c *ui.Context, ctrl *Controller, key, label, tipKey, val, sub string, colW, padL, padR float32) {
	c.Key("st-sum:" + key)
	ui.Column(c).
		Width(colW).
		Padding(0, padR, 0, padL).
		Gap(4).
		Children(func() {
			ui.Row(c).Height(16).AlignItems(ui.Center).Children(func() {
				if tipKey == "" {
					ui.Text(c, label).FontSize(12.0).FontWeight(400).TextColor(ui.Hex("#85858b")).SingleLine()
					return
				}
				c.Key("st-tip-btn:" + tipKey)
				btn := ui.Box(c).
					Height(16).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label(label + "口径说明")
				btn.Draw(func(p *ui.Painter, r ui.Rect) {
					lineCol := ui.RGBA(255, 255, 255, 0.22)
					if btn.Hovered() || ctrl.StatsTipOpen == tipKey {
						lineCol = ui.RGBA(255, 255, 255, 0.52)
					}
					p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 0.8, W: r.W, H: 0.8}, lineCol, 0)
				})
				btn.Children(func() {
					lblCol := ui.Hex("#85858b")
					if btn.Hovered() || ctrl.StatsTipOpen == tipKey {
						lblCol = ui.Hex("#ededed")
					}
					ui.Text(c, label).FontSize(12.0).FontWeight(400).TextColor(lblCol).SingleLine()
				})
				if btn.Clicked() {
					ctrl.ToggleStatsTip(tipKey)
				}
			})
			ui.Text(c, val).Font(fontCodeMono).FontSize(24.0).FontWeight(500).TextColor(ui.Hex("#ededed")).SingleLine()
			ui.Text(c, sub).Font(fontCodeMono).FontSize(11.0).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
		})
}

func renderStatsTableHeader(c *ui.Context, ctrl *Controller, th ThemeTokens, w, padX, hdrH, colNode, colRuns, colRate, colDur, colTok float32) {
	type sortCol struct {
		key   string
		label string
		width float32
		right bool
	}
	cols := []sortCol{
		{key: "name", label: "节点", width: colNode, right: false},
		{key: "runs", label: "次数", width: colRuns, right: true},
		{key: "rate", label: "完成率", width: colRate, right: true},
		{key: "dur", label: "平均耗时", width: colDur, right: true},
		{key: "tokens", label: "净 Token", width: colTok, right: true},
	}

	ui.Row(c).
		Size(w, hdrH).
		Padding(0, padX).
		AlignItems(ui.Center).
		Background(ui.Hex("#0e0f14")).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, ui.RGBA(255, 255, 255, 0.06), 0)
		}).
		Children(func() {
			for _, col := range cols {
				sc := col
				c.Key("st-sort:" + sc.key)
				active := ctrl.StatsSortKey == sc.key
				just := ui.Start
				if sc.right {
					just = ui.End
				}
				btn := ui.Row(c).
					Size(sc.width, hdrH).
					Padding(0, 8).
					AlignItems(ui.Center).
					Justify(just).
					Gap(4).
					Cursor(ui.CursorPointer).
					Label("按" + sc.label + "排序")

				lblCol := ui.Hex("#71717a")
				if active {
					lblCol = ui.Hex("#ededed")
					if th.Name == ThemeModePlasma {
						lblCol = th.AccentPillInk
					}
				} else if btn.Hovered() {
					lblCol = ui.Hex("#d4d4d8")
				}

				btn.Children(func() {
					ui.Text(c, sc.label).FontSize(11.0).FontWeight(500).TextColor(lblCol).SingleLine()
					iconName := "caret-down"
					if active && ctrl.StatsSortAsc {
						iconName = "caret-up"
					}
					icoCol := lblCol
					if !active {
						if btn.Hovered() {
							icoCol = ui.RGBA(212, 212, 216, 0.65)
						} else {
							icoCol = ui.RGBA(113, 113, 122, 0.35)
						}
					}
					ui.Box(c).Size(10, 10).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
						paintWonderIcon(p, iconName, r, icoCol)
					})
				})
				if btn.Clicked() {
					ctrl.ToggleStatsSort(sc.key)
				}
			}
		})
}

func renderStatsNodeRow(c *ui.Context, ctrl *Controller, th ThemeTokens, maxNetTok int64, row runner.NodeStatsRow, idx int, w, padX, rowH, colNode, colRuns, colRate, colDur, colTok float32) {
	c.Key(fmt.Sprintf("st-row:%d:%s", idx, row.DropID))
	el := ui.Row(c).
		Size(w, rowH).
		Padding(0, padX).
		AlignItems(ui.Center)

	if !row.Removed {
		el = el.Cursor(ui.CursorPointer)
	} else {
		el = el.Opacity(0.55)
	}

	hovered := !row.Removed && el.Hovered()
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		if hovered {
			p.Fill(r, ui.RGBA(255, 255, 255, 0.028), 0)
		}
		p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, ui.RGBA(255, 255, 255, 0.045), 0)
	})

	subMeta := formatStatsEngineModel(row.Engine, row.Model)
	if row.Removed {
		if subMeta != "" {
			subMeta += " · 已移除"
		} else {
			subMeta = "已移除"
		}
	}

	el.Children(func() {
		// 1. Node column
		ui.Row(c).Size(colNode, rowH).Padding(0, 8).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Box(c).Size(18, 18).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
				paintAgentIcon(p, ui.Rect{X: r.X + 1.5, Y: r.Y + 1.5, W: 15, H: 15}, row.Engine)
			})
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
				ui.Text(c, compactPreview(row.Title, 28)).FontSize(12.5).FontWeight(500).TextColor(ui.Hex("#ededed")).SingleLine()
				if subMeta != "" {
					ui.Text(c, compactPreview(subMeta, 34)).Font(fontCodeMono).FontSize(10.8).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
				}
			})
			if hovered {
				ui.Box(c).Size(12, 12).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
					paintWonderIcon(p, "chev-r", r, ui.Hex("#a1a1aa"))
				})
			}
		})

		// 2. Runs column
		ui.Row(c).Size(colRuns, rowH).Padding(0, 8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
			ui.Text(c, fmt.Sprintf("%d", row.Runs)).Font(fontCodeMono).FontSize(12.0).FontWeight(500).TextColor(ui.Hex("#ededed")).SingleLine()
		})

		// 3. Success rate column
		ui.Column(c).Size(colRate, rowH).Padding(0, 8).AlignItems(ui.End).Justify(ui.Center).Gap(1).Children(func() {
			rateTxt := "—"
			rateCol := ui.Hex("#ededed")
			if row.SuccessRate >= 0 {
				rateTxt = fmt.Sprintf("%.1f%%", row.SuccessRate)
				if row.SuccessRate < 85.0 {
					rateCol = ui.Hex("#e07a7f")
				}
			}
			ui.Text(c, rateTxt).Font(fontCodeMono).FontSize(12.0).FontWeight(500).TextColor(rateCol).SingleLine()
			if row.Warn > 0 {
				ui.Text(c, fmt.Sprintf("%d 次告警", row.Warn)).Font(fontCodeMono).FontSize(10.5).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
			}
		})

		// 4. Latency column
		ui.Column(c).Size(colDur, rowH).Padding(0, 8).AlignItems(ui.End).Justify(ui.Center).Gap(1).Children(func() {
			ui.Text(c, formatStatsDurMs(row.AvgDurationMs)).Font(fontCodeMono).FontSize(12.0).FontWeight(500).TextColor(ui.Hex("#ededed")).SingleLine()
			p95Txt := "P95 —"
			if row.P95DurationMs > 0 {
				p95Txt = "P95 " + formatStatsDurMs(row.P95DurationMs)
			}
			ui.Text(c, p95Txt).Font(fontCodeMono).FontSize(10.5).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
		})

		// 5. Net tokens column
		ui.Column(c).Size(colTok, rowH).Padding(0, 8).AlignItems(ui.End).Justify(ui.Center).Gap(2).Children(func() {
			if row.NetTokens == 0 && strings.EqualFold(row.Engine, "shell") {
				ui.Text(c, "0").Font(fontCodeMono).FontSize(12.0).FontWeight(500).TextColor(ui.Hex("#85858b")).SingleLine()
				ui.Text(c, "本地脚本").FontSize(10.5).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
				return
			}
			isLead := maxNetTok > 0 && row.NetTokens == maxNetTok && row.NetTokens > 0
			pct := float32(0)
			if maxNetTok > 0 && row.NetTokens > 0 {
				pct = float32(row.NetTokens) / float32(maxNetTok)
				if pct < 0.06 {
					pct = 0.06
				}
			}
			barCol := ui.RGBA(255, 255, 255, 0.20)
			if isLead {
				barCol = ui.RGBA(255, 255, 255, 0.72)
				if th.Name == ThemeModePlasma {
					barCol = ui.Hex("#fbbf24")
				}
			}
			ui.Row(c).AlignItems(ui.Center).Justify(ui.End).Gap(8).Children(func() {
				ui.Text(c, formatStatsTokens(row.NetTokens)).Font(fontCodeMono).FontSize(12.0).FontWeight(500).TextColor(ui.Hex("#ededed")).SingleLine()
				ui.Box(c).Size(44, 2).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
					p.Fill(r, ui.RGBA(255, 255, 255, 0.06), 1)
					if pct > 0 {
						p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * pct, H: r.H}, barCol, 1)
					}
				})
			})
			tokSub := "缓存 " + formatStatsTokens(row.CacheReadTokens)
			if row.CostUSD > 0 {
				tokSub = fmt.Sprintf("$%.2f · 缓存 %s", row.CostUSD, formatStatsTokens(row.CacheReadTokens))
			}
			ui.Text(c, tokSub).Font(fontCodeMono).FontSize(10.5).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
		})
	})

	if !row.Removed && el.Clicked() {
		ctrl.OpenNodeFocus(row.DropID)
	}
}

func renderStatsSystemRow(c *ui.Context, row runner.NodeStatsRow, w, padX, rowH, colNode, colRuns, colRate, colDur, colTok float32) {
	c.Key("st-row-system")
	ui.Row(c).
		Size(w, rowH).
		Padding(0, padX).
		AlignItems(ui.Center).
		Background(ui.Hex("#0d0e13")).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ui.RGBA(255, 255, 255, 0.08), 0)
		}).
		Children(func() {
			ui.Row(c).Size(colNode, rowH).Padding(0, 8).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Size(18, 18).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
					paintWonderIcon(p, "sliders", ui.Rect{X: r.X + 2, Y: r.Y + 2, W: 14, H: 14}, ui.Hex("#71717a"))
				})
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
					ui.Text(c, row.Title).FontSize(12.5).FontWeight(400).TextColor(ui.Hex("#a1a1aa")).SingleLine()
					if row.SystemDetail != "" {
						ui.Text(c, row.SystemDetail).Font(fontCodeMono).FontSize(10.8).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
					}
				})
			})

			ui.Row(c).Size(colRuns, rowH).Padding(0, 8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				ui.Text(c, fmt.Sprintf("%d", row.Runs)).Font(fontCodeMono).FontSize(12.0).FontWeight(400).TextColor(ui.Hex("#a1a1aa")).SingleLine()
			})

			ui.Row(c).Size(colRate, rowH).Padding(0, 8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				rateTxt := "—"
				if row.SuccessRate >= 0 {
					rateTxt = fmt.Sprintf("%.1f%%", row.SuccessRate)
				}
				ui.Text(c, rateTxt).Font(fontCodeMono).FontSize(12.0).FontWeight(400).TextColor(ui.Hex("#a1a1aa")).SingleLine()
			})

			ui.Column(c).Size(colDur, rowH).Padding(0, 8).AlignItems(ui.End).Justify(ui.Center).Gap(1).Children(func() {
				ui.Text(c, formatStatsDurMs(row.AvgDurationMs)).Font(fontCodeMono).FontSize(12.0).FontWeight(400).TextColor(ui.Hex("#a1a1aa")).SingleLine()
				p95Txt := "P95 —"
				if row.P95DurationMs > 0 {
					p95Txt = "P95 " + formatStatsDurMs(row.P95DurationMs)
				}
				ui.Text(c, p95Txt).Font(fontCodeMono).FontSize(10.5).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
			})

			ui.Column(c).Size(colTok, rowH).Padding(0, 8).AlignItems(ui.End).Justify(ui.Center).Gap(1).Children(func() {
				ui.Text(c, formatStatsTokens(row.NetTokens)).Font(fontCodeMono).FontSize(12.0).FontWeight(400).TextColor(ui.Hex("#a1a1aa")).SingleLine()
				tokSub := "缓存 " + formatStatsTokens(row.CacheReadTokens)
				if row.CostUSD > 0 {
					tokSub = fmt.Sprintf("$%.2f · 缓存 %s", row.CostUSD, formatStatsTokens(row.CacheReadTokens))
				}
				ui.Text(c, tokSub).Font(fontCodeMono).FontSize(10.5).FontWeight(400).TextColor(ui.Hex("#71717a")).SingleLine()
			})
		})
}

func renderStatsEmptyState(c *ui.Context, ctrl *Controller, th ThemeTokens, w, h float32) {
	ui.Column(c).
		Size(w, h).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(8).
		Padding(24, 20).
		Children(func() {
			ui.Text(c, "当前时间窗暂无执行记录").FontSize(13.0).FontWeight(500).TextColor(ui.Hex("#ededed")).SingleLine()
			ui.Text(c, "拖入文件、触发定时哨兵或切换更长周期后将自动汇总").FontSize(11.0).TextColor(ui.Hex("#71717a")).SingleLine()
			if ctrl.StatsRange != runner.StatsRangeAll {
				c.Key("st-empty-all")
				btn := ui.Box(c).
					Height(28).
					Padding(0, 12).
					Margin(4, 0, 0, 0).
					Radius(8).
					Background(ui.Hex("#15161c")).
					Border(0.8, ui.RGBA(255, 255, 255, 0.12)).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("查看全部记录")
				btn.Children(func() {
					ui.Text(c, "查看全部记录").FontSize(11.4).FontWeight(500).TextColor(th.TextPrimary).SingleLine()
				})
				if btn.Clicked() {
					ctrl.SetStatsRange(3, time.Now())
				}
			}
		})
}

func renderStatsTipOverlay(c *ui.Context, ctrl *Controller, w, h, padX, innerW float32) {
	c.Key("st-tip-backdrop")
	backdrop := ui.Box(c).
		Absolute().
		Left(0).
		Top(0).
		Size(w, h).
		Background(ui.RGBA(0, 0, 0, 0.01))
	if backdrop.Clicked() {
		ctrl.StatsTipOpen = ""
		ctrl.emitChange()
	}

	colW := innerW / 4.0
	leftX := padX + colW
	title := "净消耗 = 输入 + 输出 + 缓存写入"
	body := "缓存读单独列于副标，避免多轮工具调用造成虚高；Claude 等直报费用同步附于副标，不额外折算未知单价。"
	if ctrl.StatsTipOpen == "rate" {
		leftX = padX + colW*2
		title = "完成率 = (Pass + Warn) / (Pass + Warn + Fail)"
		body = "Warn（如巡检报出业务告警）计为正常完成；手动取消与上游阻塞不计入分母。"
	}

	c.Key("st-tip-card")
	ui.Column(c).
		Absolute().
		Left(leftX).
		Top(36).
		Width(252).
		Padding(10, 12).
		Radius(10).
		Gap(4).
		Background(ui.Hex("#14151a")).
		Border(0.9, ui.RGBA(255, 255, 255, 0.14)).
		Shadow(0, 12, 28, 0, ui.RGBA(0, 0, 0, 0.52)).
		Children(func() {
			ui.Text(c, title).FontSize(11.2).FontWeight(500).TextColor(ui.Hex("#ededed"))
			ui.Text(c, body).FontSize(10.8).LineHeight(1.48).TextColor(ui.Hex("#a1a1aa"))
		})
}

func formatStatsTokens(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n >= 1_000_000 {
		s := fmt.Sprintf("%.2f", float64(n)/1e6)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		return s + "M"
	}
	if n >= 1_000 {
		s := fmt.Sprintf("%.1f", float64(n)/1e3)
		s = strings.TrimSuffix(s, ".0")
		return s + "k"
	}
	return fmt.Sprintf("%d", n)
}

func formatStatsDurMs(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	totalSec := (ms + 500) / 1000
	mins := totalSec / 60
	secs := totalSec % 60
	return fmt.Sprintf("%dm %02ds", mins, secs)
}

func formatStatsEngineModel(engine, model string) string {
	engLabel := AgentDisplayName(engine)
	mod := strings.TrimSpace(model)
	if engLabel == "" {
		return mod
	}
	if mod == "" {
		return engLabel
	}
	return engLabel + " · " + mod
}
