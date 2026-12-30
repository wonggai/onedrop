package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

const (
	BoardWidth  = 960
	BoardHeight = 548

	v21HeaderH  = float32(52)
	v21ChamberW = float32(926)
	v21ChamberH = float32(468)
)

// RenderLogicBoard renders the V21 OneDrop Optical Logic Board (960x548) across all modes:
//   - Screen 2 Mode A: Zoomable Overview Constellation + Random Black-Hole Suction / Time-Reversal
//   - Screen 2 Mode B: Child Node Focus View (3-zone Left -> Right live flow)
//   - Screen 3: Smart Dispatch Confirmation & Error Correction
//   - Screen 4: Edit Node (⚙ 调整节点)
//   - Screen 5: New Node (+ 新建节点)
//   - Screen 6: Unified 3-Tab Settings (智能调度 | 默认运行与外观 | 目录与扩展)
func RenderLogicBoard(c *ui.Context, ctrl *Controller) {
	c.SetTheme(transparentDarkTheme())
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	ctrl.Tick(now)
	if (ctrl.HasActiveAnimation() || ctrl.NeedsBoardOrbFrame()) && !ctrl.ReducedMotion {
		c.After(16 * time.Millisecond)
	}
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		ctrl.HandleBoardEscape()
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyW, func() {
		ctrl.CloseBoard()
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyV, func() {
		if c.FocusTakesText() {
			return
		}
		if ctrl.Callbacks.OnBoardCmdV != nil {
			ctrl.Callbacks.OnBoardCmdV()
		}
	})

	th := ctrl.ActiveTheme()
	tSec := animSeconds(now)
	if ctrl.ReducedMotion {
		tSec = 0
	}

	pad := float32(0)
	cardW := float32(BoardWidth)
	cardH := float32(BoardHeight)
	if ctrl.StageBackdrop {
		pad = 6
		cardW = BoardWidth - 12
		cardH = BoardHeight - 12
	}

	outer := ui.Box(c).Size(BoardWidth, BoardHeight).Padding(pad)
	if ctrl.StageBackdrop {
		outer.Draw(func(p *ui.Painter, r ui.Rect) {
			paintBackdropAurora(p, r)
		})
	}
	outer.Children(func() {
		c.Key("board-surface")
		board := ui.Column(c).
			Size(cardW, cardH).
			Radius(22).
			Clip().
			Draw(func(p *ui.Painter, r ui.Rect) {
				paintV21PodSurface(p, r, 22, th, ctrl.StageBackdrop)
			})

		boardHovered := board.Hovered()
		if boardHovered != ctrl.BoardUnfocusedHover {
			ctrl.BoardUnfocusedHover = boardHovered
			if !boardHovered {
				ctrl.OverviewHoverCardID = ""
			}
			if ctrl.Callbacks.OnHoverWake != nil {
				ctrl.Callbacks.OnHoverWake()
			}
		}

		boardDragOver := board.FileDragOver()
		if dropped := board.DroppedFiles(); len(dropped) > 0 {
			ctrl.CloseSubView()
			ctrl.HandleDropOnBlackhole(dropped, "", "drop", now)
		}
		if boardDragOver {
			board = board.Border(2.0, th.AccentPillBorder)
		}

		board.Children(func() {
			renderV21Header(c, ctrl, th, now)

			bodyH := cardH - v21HeaderH - 1
			bodyW := cardW

			switch {
			case ctrl.ForgeOpen:
				renderNewNodeView(c, ctrl, th, bodyW, bodyH, now)
			case ctrl.SettingsOpen:
				renderUnifiedSettingsView(c, ctrl, th, bodyW, bodyH, now)
			case ctrl.StatsOpen:
				renderStatsView(c, ctrl, th, bodyW, bodyH, now)
			case ctrl.EditNodeID != "":
				renderEditNodeView(c, ctrl, th, bodyW, bodyH, now)
			case ctrl.PendingDispatch != nil || ctrl.DecisionOpen:
				renderSmartDispatchView(c, ctrl, th, bodyW, bodyH, now, tSec)
			default:
				renderBoardChamberHost(c, ctrl, th, bodyW, bodyH, now, tSec)
			}

			if ctrl.HistoryPopoverOpen {
				renderHistoryPopover(c, ctrl, th, cardW, cardH, now)
			}

			if ctrl.Toast != "" {
				ui.Row(c).
					Absolute().
					Left(0).
					Right(0).
					Bottom(14).
					Justify(ui.Center).
					AlignItems(ui.Center).
					IgnoreInput(true).
					Children(func() {
						ui.Box(c).
							MaxWidth(cardW-80).
							Padding(7, 16).
							Radius(999).
							Background(ui.RGBA(12, 13, 18, 0.94)).
							Border(0.9, th.AccentPillBorder).
							Shadow(0, 8, 22, 0, ui.RGBA(0, 0, 0, 0.52)).
							Children(func() {
								ui.Text(c, compactPreview(ctrl.Toast, 54)).FontSize(11.4).FontWeight(560).TextColor(th.AccentPillInk).SingleLine()
							})
					})
			}
		})
	})
}

func renderV21Header(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	inSubView := ctrl.ForgeOpen || ctrl.SettingsOpen || ctrl.StatsOpen || ctrl.EditNodeID != "" || ctrl.DecisionOpen
	isDispatch := ctrl.PendingDispatch != nil && !ctrl.ForgeOpen && !ctrl.SettingsOpen && !ctrl.StatsOpen && ctrl.EditNodeID == ""
	isFocus := !inSubView && !isDispatch && ctrl.BoardViewMode == "focus"

	ptrXNorm := float32(0.5)
	if ctrl.OverviewHovering {
		ptrXNorm = clamp01(ctrl.OverviewPtrX / v21ChamberW)
	}

	ui.Column(c).Children(func() {
		ui.Row(c).
			Height(v21HeaderH).
			Padding(0, 18).
			AlignItems(ui.Center).
			Gap(10).
			DragWindow().
			Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Shrink(0).Children(func() {
					renderMacTrafficLights(c, "hdr-close", "收起面板", "收起为悬浮球 (⌘W / Esc)", func() {
						ctrl.CloseBoard()
					}, func() {
						ctrl.CloseBoard()
					})
					ui.Box(c).Size(1, 14).Background(ui.RGBA(255, 255, 255, 0.12)).Margin(0, 2)

					switch {
					case inSubView:
						renderHeaderBackBtn(c, th, "返回", "返回面板", func() {
							ctrl.CloseSubView()
						})
					case isDispatch:
						renderHeaderBackBtn(c, th, "返回全览", "返回全览", func() {
							ctrl.ExitDispatchToOverview()
						})
					case isFocus:
						renderHeaderBackBtn(c, th, "返回全览", "返回全览", func() {
							ctrl.ReturnToOverview()
						})
					}
				})

				switch {
				case ctrl.ForgeOpen:
					ui.Text(c, "新建节点").FontSize(14.5).FontWeight(700).TextColor(th.TextPrimary).SingleLine().Shrink(0)
					ui.Spacer(c)

				case ctrl.SettingsOpen:
					ui.Text(c, "设置").FontSize(14.5).FontWeight(700).TextColor(th.TextPrimary).SingleLine().Shrink(0)
					ui.Spacer(c)
					renderSettingsTabBar(c, ctrl, th)
					ui.Spacer(c)
					renderHeaderCLIStatusBadge(c, ctrl, th)
					return

				case ctrl.StatsOpen:
					ui.Text(c, "统计").FontSize(14.5).FontWeight(600).TextColor(th.TextPrimary).SingleLine().Shrink(0)
					ui.Spacer(c)
					renderStatsRangeBar(c, ctrl, th)
					ui.Spacer(c)
					sum := ctrl.StatsSnapshot(now)
					ui.Text(c, sum.PeriodLabel).Font(fontCodeMono).FontSize(11.0).TextColor(ui.Hex("#71717a")).SingleLine().Shrink(0)
					return

				case ctrl.EditNodeID != "":
					if d := ctrl.DropByID(ctrl.EditNodeID); d != nil {
						resolvedEng := ctrl.EditEngine
						if strings.TrimSpace(resolvedEng) == "" || strings.EqualFold(resolvedEng, "default") {
							resolvedEng = ctrl.ResolvedEngineForDrop(d)
						}
						ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Shrink(1).MinWidth(0).Children(func() {
							ui.Box(c).Size(16, 16).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintAgentIcon(p, r, resolvedEng)
							})
							ui.Text(c, d.Title).FontSize(14.5).FontWeight(700).TextColor(th.TextPrimary).SingleLine().Shrink(1).MinWidth(0)
						})
					}

				case isFocus:
					c.Key("hdr-home-brand-focus")
					homeFocus := ui.Box(c).Cursor(ui.CursorPointer).Shrink(0).Label("返回首页").Tooltip("返回首页全览")
					homeFocus.Children(func() {
						renderMetalWordmarkThemed(c, 15, ptrXNorm, th.Name == ThemeModePlasma)
					})
					if homeFocus.Clicked() {
						ctrl.ReturnToOverview()
					}
					if drops := ctrl.orderedOverviewDrops(); len(drops) > 0 {
						fd := ctrl.DropByID(ctrl.SelectedID)
						if fd == nil {
							fd = drops[0]
						}
						root := ctrl.DropByID(ctrl.FocusRootID)
						if root != nil && root.ID != fd.ID && ctrl.FocusChainContains(root.ID, fd.ID) {
							c.Key("hdr-focus-root-crumb:" + root.ID)
							rootBtn := ui.Box(c).Cursor(ui.CursorPointer).Shrink(0).Label("切回主节点:" + root.ID)
							rootBtn.Children(func() {
								ui.Text(c, root.Title).FontSize(12.6).FontWeight(580).TextColor(th.TextMuted).SingleLine()
							})
							if rootBtn.Clicked() {
								ctrl.SelectFocusChainNode(root.ID)
							}
							ui.Box(c).Size(11, 11).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "chev-r", r, ui.Hex("#666876"))
							})
						}
						ui.Text(c, fd.Title).FontSize(13.2).FontWeight(650).TextColor(th.TextSecondary).SingleLine().Shrink(1).MinWidth(0)
					}
					if ctrl.Deciding {
						renderBoardDecidingPill(c, ctrl, th, now)
					}
					ui.Spacer(c)

				case isDispatch:
					c.Key("hdr-home-brand-dispatch")
					homeDisp := ui.Box(c).Cursor(ui.CursorPointer).Shrink(0).Label("返回首页").Tooltip("取消并返回首页全览")
					homeDisp.Children(func() {
						renderMetalWordmarkThemed(c, 15, 0.5, th.Name == ThemeModePlasma)
					})
					if homeDisp.Clicked() {
						ctrl.ExitDispatchToOverview()
					}
					ui.Box(c).
						Height(24).
						Padding(0, 10).
						Radius(999).
						Background(th.AccentPillBg).
						Border(0.8, th.AccentPillBorder).
						Shrink(0).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Children(func() {
							ui.Text(c, "待确认调度方案").FontSize(11.0).FontWeight(600).TextColor(th.AccentPillInk).SingleLine()
						})
					if ctrl.Deciding {
						renderBoardDecidingPill(c, ctrl, th, now)
					}
					ui.Spacer(c)

				default:
					renderMetalWordmarkThemed(c, 15, ptrXNorm, th.Name == ThemeModePlasma)
					sub := overviewSubtitle(ctrl)
					ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
						if sub != "" {
							ui.Text(c, sub).FontSize(11.0).TextColor(ui.Hex("#7c7e8a")).SingleLine().Shrink(1).MinWidth(0)
						}
						if ctrl.Deciding {
							renderBoardDecidingPill(c, ctrl, th, now)
						}
						if len(ctrl.LoadErrors) > 0 {
							c.Key("board-load-err")
							errPill := ui.Box(c).
								Height(23).
								Padding(0, 9).
								Radius(999).
								Background(th.FailBg).
								Border(0.8, th.FailBorder).
								Cursor(ui.CursorPointer).
								Shrink(0).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Label("节点解析错误").
								Tooltip("打开格式错误的 DROP.md")
							applyHoverLift(errPill, 999, false).Children(func() {
								ui.Text(c, fmt.Sprintf("⚠ %d", len(ctrl.LoadErrors))).Font(fontCodeMono).FontSize(10.5).FontWeight(700).TextColor(th.FailText).SingleLine()
							})
							if errPill.Clicked() && ctrl.Callbacks.OnOpenPath != nil {
								ctrl.Callbacks.OnOpenPath(ctrl.LoadErrors[0].Path)
							}
						}
					})
				}

				ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					switch {
					case ctrl.ForgeOpen:
						return

					case ctrl.EditNodeID != "":
						if d := ctrl.DropByID(ctrl.EditNodeID); d != nil {
							enabled := d.IsEnabled()
							enTxt := "已启用"
							enBg := ui.RGBA(16, 185, 129, 0.12)
							enBrd := ui.RGBA(52, 211, 153, 0.32)
							enCol := ui.Hex("#6ee7b7")
							if !enabled {
								enTxt = "已停用"
								enBg = ui.Hex("#15161c")
								enBrd = ui.RGBA(255, 255, 255, 0.09)
								enCol = th.TextSecondary
							}
							c.Key("edit-toggle-enabled")
							enBtn := ui.Box(c).
								Height(27).
								Padding(0, 11).
								Radius(999).
								Background(enBg).
								Border(0.8, enBrd).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Cursor(ui.CursorPointer).
								Shrink(0).
								Label("节点开关:" + d.ID)
							applyHoverLift(enBtn, 999, false).Children(func() {
								ui.Text(c, enTxt).FontSize(11.2).FontWeight(600).TextColor(enCol).SingleLine()
							})
							if enBtn.Clicked() && ctrl.Callbacks.OnToggleEnabled != nil {
								ctrl.Callbacks.OnToggleEnabled(d, !enabled)
							}

							renderV21HeaderPill(c, "edit-open-md", "file", "DROP.md", "打开DROP.md", th, func() {
								if ctrl.Callbacks.OnOpenPath != nil {
									ctrl.Callbacks.OnOpenPath(d.FilePath)
								}
							})
							renderV21HeaderPill(c, "edit-share", "share", "分享", "分享节点", th, func() {
								if ctrl.Callbacks.OnShareDrop != nil {
									ctrl.Callbacks.OnShareDrop(d)
								}
							})

							delArmed := ctrl.IsDeleteConfirmPending(now)
							delTxt := "一键卸载"
							if delArmed {
								delTxt = "确认卸载？"
							}
							renderV21HeaderDangerPill(c, "edit-delete", "trash", delTxt, "一键卸载节点", delArmed, th, func() {
								if delArmed {
									ctrl.DeleteEditNode(now)
								} else {
									ctrl.ArmDeleteConfirm(now)
								}
							})
						}

					case isDispatch:
						renderV21HeaderPill(c, "disp-confirm-cfg", "adjust", "确认模式", "智能调度设置", th, func() {
							ctrl.OpenUnifiedSettings(0)
						})
						renderV21HeaderPrimaryPill(c, "hdr-new-node", "plus", "新建节点", "新建节点", th, func() {
							ctrl.OpenForge()
						})

					default:
						// Global Stats & History triggers
						renderHeaderStatsButton(c, ctrl, th, now)
						renderHeaderHistoryButton(c, ctrl, th, now)

						// Settings pill (sound & theme live exclusively in Settings -> 外观与交互)
						renderV21HeaderPill(c, "hdr-settings", "adjust", "设置", "打开设置", th, func() {
							ctrl.OpenUnifiedSettings(ctrl.SettingsTab)
						})

						// Primary + 新建节点 pill
						renderV21HeaderPrimaryPill(c, "hdr-new-node", "plus", "新建节点", "新建节点", th, func() {
							ctrl.OpenForge()
						})
					}
				})
			})
		ui.Box(c).Height(1).Background(ui.RGBA(255, 255, 255, 0.055))
	})
}

func renderBoardDecidingPill(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	c.Key("board-deciding-pill")
	elapsedTxt := ""
	if !ctrl.DecideStartedAt.IsZero() {
		elapsedTxt = formatElapsed(now.Sub(ctrl.DecideStartedAt))
	}
	ui.Row(c).
		Height(23).
		Padding(0, 5, 0, 9).
		Radius(999).
		Background(th.AccentPillBg).
		Border(0.8, th.AccentPillBorder).
		Shrink(0).
		AlignItems(ui.Center).
		Gap(5).
		Children(func() {
			ui.Box(c).Size(5, 5).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, th.AccentPillInk, 2.5)
			})
			ui.Text(c, "匹配中…").FontSize(10.5).FontWeight(600).TextColor(th.AccentPillInk).SingleLine()
			if elapsedTxt != "" {
				ui.Text(c, elapsedTxt).Font(fontCodeMono).FontSize(10.0).FontWeight(550).TextColor(th.AccentPillInk.Alpha(0.88)).SingleLine()
			}
			cancelBtn := ui.Box(c).
				Size(15, 15).
				Radius(7.5).
				Cursor(ui.CursorPointer).
				Label("取消匹配").
				Tooltip("取消智能调度 (Esc)")
			cancelBtn.Draw(func(p *ui.Painter, r ui.Rect) {
				bg := ui.RGBA(255, 255, 255, 0.10)
				fg := th.AccentPillInk
				if cancelBtn.Hovered() {
					bg = ui.RGBA(244, 63, 94, 0.28)
					fg = ui.Hex("#FEE2E2")
				}
				p.Fill(r, bg, 7.5)
				paintCloseGlyph(p, r.X+r.W*0.5, r.Y+r.H*0.5, 2.7, fg)
			})
			if cancelBtn.Clicked() {
				ctrl.CancelDecide(now)
			}
		})
}

func renderHeaderHistoryButton(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	hasUnread := ctrl.HasUnreadHistory()
	hasUnreadFail := ctrl.HasUnreadFailedHistory()
	c.Key("hdr-history")
	bg := ui.Hex("#15161c")
	brd := ui.RGBA(255, 255, 255, 0.09)
	if ctrl.HistoryPopoverOpen {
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
		Label("执行历史").
		Tooltip("查看本地运行历史")
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		iconCol := th.TextSecondary
		if ctrl.HistoryPopoverOpen || btn.Hovered() {
			iconCol = th.TextPrimary
		}
		paintWonderIcon(p, "history", ui.Rect{X: r.X + 7, Y: r.Y + 7, W: 14, H: 14}, iconCol)
		if hasUnread {
			dotCol := colTracePass
			if hasUnreadFail {
				dotCol = colTraceFail
			}
			p.Fill(ui.Rect{X: r.X + r.W - 7.5, Y: r.Y + 2.5, W: 5.5, H: 5.5}, dotCol, 2.75)
		}
	})
	if btn.Clicked() {
		ctrl.ToggleHistoryPopover(now)
	}
}

func renderHistoryPopover(c *ui.Context, ctrl *Controller, th ThemeTokens, cardW, cardH float32, now time.Time) {
	c.Key("history-popover-backdrop")
	backdrop := ui.Box(c).
		Absolute().
		Left(0).
		Top(0).
		Size(cardW, cardH).
		Background(ui.RGBA(0, 0, 0, 0.01))
	if backdrop.Clicked() {
		ctrl.CloseHistoryPopover()
	}

	all := ctrl.AllHistoryRecords()
	filtered := make([]runner.RunHistoryRecord, 0, len(all))
	for _, rec := range all {
		if ctrl.HistoryFilter == "fail" && rec.Passed && rec.Status != "fail" && rec.Status != "warn" {
			continue
		}
		filtered = append(filtered, rec)
	}
	if len(filtered) > 30 {
		filtered = filtered[:30]
	}

	popW := float32(344)
	rowW := popW - 24
	scrollH := float32(280)
	if len(filtered) == 0 {
		scrollH = 92
	} else if est := float32(len(filtered))*56 + 4; est < scrollH {
		scrollH = est
	}
	popH := scrollH + 54

	c.Key("history-popover-panel")
	ui.Column(c).
		Absolute().
		Left(cardW-popW-16).
		Top(56).
		Width(popW).
		Height(popH).
		Radius(16).
		Padding(12, 12).
		Gap(8).
		Background(ui.RGBA(17, 18, 24, 0.96)).
		Border(1.0, ui.RGBA(255, 255, 255, 0.11)).
		Shadow(0, 16, 40, 0, ui.RGBA(0, 0, 0, 0.65)).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "执行历史").FontSize(12.2).FontWeight(700).TextColor(th.TextPrimary).SingleLine()
				if ctrl.HasUnreadHistory() {
					ui.Text(c, "停留 5s 自动已读").FontSize(9.8).TextColor(th.TextMuted).SingleLine()
				}
				ui.Spacer(c)
				renderHistoryFilterPill(c, "all", "全部", ctrl.HistoryFilter != "fail", th, func() {
					ctrl.SetHistoryFilter("all")
				})
				renderHistoryFilterPill(c, "fail", "仅异常", ctrl.HistoryFilter == "fail", th, func() {
					ctrl.SetHistoryFilter("fail")
				})
			})

			if len(filtered) == 0 {
				ui.Box(c).Width(rowW).Height(72).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					msg := "暂无运行历史记录"
					if ctrl.HistoryFilter == "fail" {
						msg = "暂无异常或告警记录"
					}
					ui.Text(c, msg).FontSize(11.4).TextColor(th.TextMuted)
				})
				return
			}

			ui.Scroll(c).Size(rowW, scrollH).Children(func() {
				ui.Column(c).Width(rowW).Gap(5).Children(func() {
					for idx, item := range filtered {
						rec := item
						c.Key(fmt.Sprintf("hist-pop-row:%d:%s", idx, rec.Key))
						dotCol := colTracePass
						if !rec.Passed || rec.Status == "fail" {
							dotCol = colTraceFail
						} else if rec.Status == "warn" {
							dotCol = colTraceRun
						}
						unread := ctrl.IsHistoryUnread(rec)
						rowBg := ui.RGBA(255, 255, 255, 0.032)
						rowBrd := ui.RGBA(255, 255, 255, 0.06)
						if unread {
							rowBg = ui.RGBA(16, 185, 129, 0.065)
							rowBrd = ui.RGBA(52, 211, 153, 0.22)
						}
						row := ui.Column(c).
							Width(rowW).
							Padding(7, 10).
							Radius(10).
							Background(rowBg).
							Border(0.8, rowBrd).
							Gap(3).
							Cursor(ui.CursorPointer).
							Label("历史记录:" + rec.DropID)
						applyHoverLift(row, 10, false).Children(func() {
							ui.Row(c).Width(rowW - 20).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Box(c).Size(6, 6).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
									p.Fill(r, dotCol, 3)
								})
								ui.Text(c, rec.Title).FontSize(11.4).FontWeight(650).TextColor(th.TextPrimary).Grow(1).SingleLine()
								if unread {
									ui.Box(c).
										Padding(1, 5).
										Radius(999).
										Background(ui.RGBA(16, 185, 129, 0.16)).
										Children(func() {
											ui.Text(c, "未读").FontSize(9.0).FontWeight(650).TextColor(ui.Hex("#6ee7b7")).SingleLine()
										})
								}
								hhmm := "--:--"
								if !rec.Time.IsZero() {
									hhmm = rec.Time.Format("15:04")
								}
								ui.Text(c, hhmm).Font(fontCodeMono).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
							})
							sub := rec.InputSummary
							if sub == "" && rec.InputFile != "" {
								sub = filepath.Base(rec.InputFile)
							}
							line := rec.Headline
							if sub != "" && line != "" {
								line = sub + " · " + line
							} else if line == "" {
								line = sub
							}
							if line == "" {
								line = rec.DropID
							}
							ui.Text(c, compactPreview(line, 38)).FontSize(10.4).TextColor(th.TextSecondary).SingleLine()
						})
						if row.Clicked() {
							ctrl.SelectHistoryRecord(rec)
						}
					}
				})
			})
		})
}

func renderHistoryFilterPill(c *ui.Context, id, label string, active bool, th ThemeTokens, onClick func()) {
	c.Key("hist-filter:" + id)
	bg := ui.Transparent
	txtCol := th.TextMuted
	if active {
		bg = ui.RGBA(255, 255, 255, 0.11)
		txtCol = th.TextPrimary
	}
	btn := ui.Box(c).
		Height(22).
		Padding(0, 8).
		Radius(7).
		Background(bg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label("筛选历史:" + label).
		Children(func() {
			ui.Text(c, label).FontSize(10.2).FontWeight(600).TextColor(txtCol).SingleLine()
		})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func overviewSubtitle(ctrl *Controller) string {
	drops := ctrl.orderedOverviewDrops()
	if len(drops) == 0 {
		return "首次使用 · 暂无节点"
	}
	if ctrl.BoardViewMode == "focus" {
		return ""
	}
	if ctrl.IsBlackHoleCollapsed() {
		return fmt.Sprintf("黑洞视界 · %d 节点已收起", len(drops))
	}
	if ctrl.IsBlackHoleActive() {
		absorbed := 0
		for _, id := range ctrl.BHOrder {
			if ctrl.BHPrevU[id] >= 0.86 {
				absorbed++
			}
		}
		if ctrl.BHTarget >= 0.5 {
			return fmt.Sprintf("黑洞吸入中 · %d/%d", absorbed, len(drops))
		}
		return fmt.Sprintf("节点释放中 · %d/%d", max(0, len(drops)-absorbed), len(drops))
	}
	return ""
}

func blendColorsRGBA(a, b ui.Color, t float32) ui.Color {
	t = clampFloat32(t, 0, 1)
	lerpU8 := func(x, y uint8) uint8 {
		return uint8(float32(x) + (float32(y)-float32(x))*t + 0.5)
	}
	return ui.RGBA(lerpU8(a.R, b.R), lerpU8(a.G, b.G), lerpU8(a.B, b.B), (float32(a.A)+(float32(b.A)-float32(a.A))*t)/255.0)
}

func renderSettingsTabBar(c *ui.Context, ctrl *Controller, th ThemeTokens) {
	tabs := []string{"引擎与调度", "外观与交互", "目录与扩展"}
	const (
		trackW = float32(360)
		trackH = float32(34)
		slotW  = trackW / 3.0 // 120
		trackR = trackH * 0.5 // 17 full stadium pill
	)
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	pos := ctrl.EffectiveSettingsTabPos(now)
	signedVel := ctrl.SettingsTabSignedVelocity(now)
	speedAbs := float32(math.Abs(float64(signedVel)))

	c.Key("settings-prism-tabs")
	var track ui.Element
	track = ui.Row(c).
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
				ctrl.BeginSettingsTabDrag(ev.X, evTime)
				return true
			}
		case ui.InputPointerMove:
			ctrl.MoveSettingsTabPointer(ev.X, trackW, evTime)
			return ctrl.SettingsTabDragging
		case ui.InputPointerUp:
			if ev.Button == 0 && ctrl.SettingsTabDragging {
				ctrl.EndSettingsTabDrag(ev.X, trackW, ev.Canceled, evTime)
				return true
			}
		}
		return false
	})

	isPlasma := th.Name == ThemeModePlasma
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		// 1. Recessed obsidian stadium track (#07080b -> #0a0b0e -> #0c0d11 + subtle bottom outer sheen).
		p.FillGradient(r, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ui.Hex("#07080b"), At: 0},
				{Color: ui.Hex("#0a0b0e"), At: 0.45},
				{Color: ui.Hex("#0c0d11"), At: 1},
			},
		}, trackR)
		trackInset := ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1.0, H: r.H - 1.0}
		p.StrokePathGradient(roundedRectPath(trackInset, max(1, trackR-0.5)), 1.0, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 255, 255, 0.085), At: 0},
				{Color: ui.RGBA(255, 255, 255, 0.070), At: 0.55},
				{Color: ui.RGBA(255, 255, 255, 0.105), At: 1},
			},
		})

		hoverF := float32(0)
		if track.Hovered() || ctrl.SettingsTabDragging {
			hoverF = 1.0
		}

		// 2. Speed-stretched + volume-preserving squashed stadium capsule geometry.
		stretchX := 1.0 + clampFloat32(speedAbs*0.19, 0, 0.16)
		squashY := 1.0 / float32(math.Sqrt(float64(stretchX)))
		baseW := slotW * 0.944
		baseH := trackH * 0.870
		pillW := baseW * stretchX
		pillH := baseH * squashY
		pillR := pillH * 0.5
		capCX := r.X + slotW*(pos+0.5)
		minCX := r.X + 2.5 + pillW*0.5
		maxCX := r.X + r.W - 2.5 - pillW*0.5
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

		var tintR, tintG, tintB uint8 = 219, 230, 250
		var domeTop, domeMid, domeBot ui.Color
		if isPlasma {
			tintR, tintG, tintB = 252, 204, 107
			domeTop = ui.Hex("#262320")
			domeMid = ui.Hex("#18181f")
			domeBot = ui.Hex("#101117")
		} else {
			domeTop = ui.Hex("#21242e")
			domeMid = ui.Hex("#171921")
			domeBot = ui.Hex("#101117")
		}

		p.Clip(r, trackR, func() {
			// Cast track shadow under capsule + subtle cursor hover brightening on inactive segments.
			if hoverF > 0 {
				mx := clampFloat32(ctrl.SettingsTabMouseX, 0, r.W)
				spot := ui.Rect{X: r.X + mx - 56, Y: r.Y, W: 112, H: r.H}
				p.FillRadialGradient(spot, ui.RadialGradient{
					Center: ui.Point{X: 0.5, Y: 0.5},
					Radius: 0.5,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(255, 255, 255, 0.045*hoverF), At: 0},
						{Color: ui.RGBA(255, 255, 255, 0), At: 1},
					},
				}, 0)
			}
			p.Shadow(pillRect, pillR, 0, 1.0, 5.0, 0, ui.RGBA(0, 0, 0, 0.44))

			// Liquid glass smoky dome interior + top-dome convex sheen + cursor pearl glint.
			p.FillGradient(pillRect, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: domeTop, At: 0},
					{Color: domeMid, At: 0.52},
					{Color: domeBot, At: 1},
				},
			}, pillR)

			p.Clip(pillRect, pillR, func() {
				p.FillRadialGradient(pillRect, ui.RadialGradient{
					Center: ui.Point{X: 0.5, Y: 0.06},
					Radius: 0.78,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(tintR, tintG, tintB, 0.095+0.05*hoverF), At: 0},
						{Color: ui.RGBA(tintR, tintG, tintB, 0), At: 1},
					},
				}, pillR)
				if hoverF > 0 {
					mxNorm := clampFloat32((r.X+ctrl.SettingsTabMouseX-pillRect.X)/pillRect.W, 0.05, 0.95)
					p.FillRadialGradient(pillRect, ui.RadialGradient{
						Center: ui.Point{X: mxNorm, Y: 0.5},
						Radius: 0.45,
						Stops: []ui.GradientStop{
							{Color: ui.RGBA(tintR, tintG, tintB, 0.14*hoverF), At: 0},
							{Color: ui.RGBA(tintR, tintG, tintB, 0), At: 1},
						},
					}, pillR)
				}
			})

			// 3. 1px multi-stop vertical Fresnel rim.
			pillInset := ui.Rect{X: pillRect.X + 0.5, Y: pillRect.Y + 0.5, W: pillRect.W - 1.0, H: pillRect.H - 1.0}
			rimPath := roundedRectPath(pillInset, max(1, pillR-0.5))
			p.StrokePathGradient(rimPath, 1.05, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(tintR, tintG, tintB, 0.62+0.22*hoverF), At: 0},
					{Color: ui.RGBA(tintR, tintG, tintB, 0.34+0.14*hoverF), At: 0.5},
					{Color: ui.RGBA(tintR, tintG, tintB, 0.22+0.10*hoverF), At: 1},
				},
			})

			// 4. Cursor-tracking pearl rim glint with smooth horizontal falloff (no hard clip seam).
			if hoverF > 0 {
				curX := r.X + clampFloat32(ctrl.SettingsTabMouseX, 0, r.W)
				if curX >= pillRect.X-44 && curX <= pillRect.X+pillRect.W+44 {
					mxNorm := clampFloat32((curX-pillRect.X)/pillRect.W, 0, 1)
					const feather = float32(0.36)
					stops := make([]ui.GradientStop, 0, 5)
					if lo := mxNorm - feather; lo > 0 {
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, 0), At: 0})
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, 0), At: lo})
					} else {
						edgeA := 0.42 * hoverF * (1.0 + lo/feather)
						if edgeA < 0 {
							edgeA = 0
						}
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, edgeA), At: 0})
					}
					if mxNorm > 0.01 && mxNorm < 0.99 {
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, 0.42*hoverF), At: mxNorm})
					}
					if hi := mxNorm + feather; hi < 1 {
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, 0), At: hi})
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, 0), At: 1})
					} else {
						edgeA := 0.42 * hoverF * (1.0 - (1.0-mxNorm)/feather)
						if edgeA < 0 {
							edgeA = 0
						}
						stops = append(stops, ui.GradientStop{Color: ui.RGBA(tintR, tintG, tintB, edgeA), At: 1})
					}
					p.StrokePathGradient(rimPath, 1.15, ui.LinearGradient{
						Angle: 90,
						Stops: stops,
					})
				}
			}

			// 5. Hairline RGB chromatic fringe smoothly feathered along left/right curved end caps.
			dispA := 0.06 + clampFloat32(speedAbs*0.28, 0, 0.34)
			leftR, leftG, leftB := uint8(255), uint8(110), uint8(82)
			rightR, rightG, rightB := uint8(92), uint8(198), uint8(255)
			if signedVel < 0 {
				leftR, leftG, leftB, rightR, rightG, rightB = rightR, rightG, rightB, leftR, leftG, leftB
			}
			p.StrokePathGradient(rimPath, 1.1, ui.LinearGradient{
				Angle: 90,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(leftR, leftG, leftB, dispA), At: 0.00},
					{Color: ui.RGBA(leftR, leftG, leftB, 0), At: 0.14},
					{Color: ui.RGBA(rightR, rightG, rightB, 0), At: 0.86},
					{Color: ui.RGBA(rightR, rightG, rightB, dispA), At: 1.00},
				},
			})
		})
	})

	hoverActive := track.Hovered() || ctrl.SettingsTabDragging
	mutedCol := ui.Hex("#868894")
	hoverCol := ui.Hex("#c4c7d2")
	track.Children(func() {
		for idx, title := range tabs {
			tabIdx := idx
			c.Key(fmt.Sprintf("set-tab:%d", tabIdx))
			lensProx := clampFloat32(1.0-float32(math.Abs(float64(float32(tabIdx)-pos)))/0.62, 0, 1)
			lblCol := blendColorsRGBA(mutedCol, th.TextPrimary, lensProx)
			if hoverActive && lensProx < 0.85 {
				slotCX := slotW * (float32(tabIdx) + 0.5)
				hoverProx := clampFloat32(1.0-float32(math.Abs(float64(ctrl.SettingsTabMouseX-slotCX)))/(slotW*0.75), 0, 1)
				lblCol = blendColorsRGBA(lblCol, hoverCol, hoverProx*(1.0-lensProx))
			}
			weight := 540
			if lensProx > 0.5 {
				weight = 640
			}
			ui.Box(c).
				Size(slotW, trackH).
				Radius(trackR).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Label("设置页签:" + title).
				Children(func() {
					ui.Text(c, title).FontSize(11.5).FontWeight(weight).TextColor(lblCol).SingleLine()
				})
		}
	})
}

func renderHeaderCLIStatusBadge(c *ui.Context, ctrl *Controller, th ThemeTokens) {
	spec := runner.FindAgentSpec(ctrl.DecisionAgent)
	st := ctrl.AgentStatusFor(spec.ID)
	bg := ui.RGBA(16, 185, 129, 0.12)
	brd := ui.RGBA(52, 211, 153, 0.32)
	txtCol := ui.Hex("#6ee7b7")
	label := "就绪"
	if !st.Installed {
		bg = th.FailBg
		brd = th.FailBorder
		txtCol = th.FailText
		label = "未安装"
	}
	c.Key("set-cli-badge")
	badge := ui.Row(c).
		Height(25).
		Padding(0, 10).
		Radius(999).
		Background(bg).
		Border(0.8, brd).
		AlignItems(ui.Center).
		Gap(5).
		Cursor(ui.CursorPointer).
		Label("刷新CLI状态").
		Tooltip("点击重新检测本地 Agent CLI: " + st.Binary)
	applyHoverLift(badge, 999, false).Children(func() {
		ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
			paintAgentIcon(p, r, spec.ID)
		})
		ui.Text(c, label).FontSize(11.0).FontWeight(650).TextColor(txtCol).SingleLine()
	})
	if badge.Clicked() {
		ctrl.RefreshAgentStatuses()
		ctrl.ShowToast("已刷新 CLI 状态", time.Now())
	}
}

func renderBoardChamberHost(c *ui.Context, ctrl *Controller, th ThemeTokens, bodyW, bodyH float32, now time.Time, tSec float32) {
	padH := (bodyW - v21ChamberW) * 0.5
	if padH < 8 {
		padH = 8
	}
	padV := (bodyH - v21ChamberH) * 0.5
	if padV < 6 {
		padV = 6
	}
	ui.Box(c).
		Size(bodyW, bodyH).
		Padding(padV, padH).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Children(func() {
			if ctrl.BoardViewMode == "focus" && len(ctrl.Drops) > 0 {
				renderFocusChamber(c, ctrl, th, now, tSec)
				return
			}
			renderOverviewChamber(c, ctrl, th, now, tSec)
		})
}

// =========================================================================
// SCREEN 2 MODE A: ZOOMABLE OVERVIEW CONSTELLATION + BLACK HOLE SINGULARITY
// =========================================================================

func renderOverviewChamber(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time, tSec float32) {
	drops := ctrl.orderedOverviewDrops()
	c.Key("s2-chamber")
	chamber := ui.Box(c).
		Size(v21ChamberW, v21ChamberH).
		Radius(16).
		Clip().
		Draw(func(p *ui.Painter, r ui.Rect) {
			paintChamberWellSpacetime(p, r, ctrl, th)
		})

	if len(drops) == 0 {
		chamber.Children(func() {
			ui.Column(c).
				Size(v21ChamberW, v21ChamberH).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Gap(12).
				Children(func() {
					ui.Box(c).Size(44, 44).Draw(func(p *ui.Painter, r ui.Rect) {
						paintSolvingOrb(p, r.X+r.W/2, r.Y+r.H/2, 44, orbPhaseForCtrl(ctrl), false, th)
					})
					ui.Text(c, "还没有任何规则节点").FontSize(15.0).FontWeight(640).TextColor(th.TextPrimary)
					ui.Box(c).MaxWidth(340).Children(func() {
						ui.Text(c, "用一句话描述你常做的重复排查、截图提表或定时早报，自动生成标准 DROP.md 节点。").FontSize(12.0).TextColor(th.TextMuted).TextAlign(ui.Center)
					})
					renderV21PrimaryBtn(c, "empty-new-node", "plus", "新建节点", "空态新建节点", th, func() {
						ctrl.OpenForge()
					})
				})
		})
		return
	}

	// Wheel & trackpad pinch zoom (clamped gently ±0.10 per event, locked during black hole).
	chamber.HandleInput(func(ev ui.InputEvent) bool {
		if ctrl.BoardViewMode != "overview" || ctrl.IsBlackHoleActive() {
			return false
		}
		switch ev.Kind {
		case ui.InputScroll:
			raw := -ev.DY * 0.0022
			if !ev.Precise {
				raw = -ev.DY * 0.0016
			}
			if raw == 0 && ev.DX != 0 {
				raw = -ev.DX * 0.0016
			}
			factor := clampFloat32(raw, -0.10, 0.10)
			if factor != 0 {
				ctrl.ApplyZoomDelta(factor, ev.X, ev.Y)
			}
			return true
		case ui.InputZoom:
			factor := clampFloat32(ev.Scale-1.0, -0.10, 0.10)
			if factor != 0 {
				ctrl.ApplyZoomDelta(factor, ev.X, ev.Y)
			}
			return true
		}
		return false
	})

	if px, py, over := chamber.PointerPosition(); over {
		ctrl.OverviewHovering = true
		if !ctrl.IsBlackHoleActive() && ctrl.ZoomScale > 0 {
			ctrl.OverviewPtrX = bhCenterX + (px-bhCenterX-ctrl.PanX)/ctrl.ZoomScale
			ctrl.OverviewPtrY = bhCenterY + (py-bhCenterY-ctrl.PanY)/ctrl.ZoomScale
		} else {
			ctrl.OverviewPtrX = px
			ctrl.OverviewPtrY = py
		}
	} else {
		ctrl.OverviewHovering = false
	}

	liveNodes := ctrl.StepBlackHole(now)
	layouts := ctrl.OverviewNodeLayout()
	bhActive := ctrl.IsBlackHoleActive()

	coreDiam := float32(180)
	if bhActive {
		coreDiam = 180 + ctrl.BHSwallowedFloat*5.25 + ctrl.BHGulpImpulse*5.2
	}
	coreR := coreDiam * 0.5
	pulseU := float32(-1)
	if !ctrl.ReducedMotion && (ctrl.RunningCount() > 0 || len(ctrl.MatchedIDs) > 0) {
		pulseU = float32(math.Mod(float64(tSec)*0.48, 1.0))
	}

	chamber.Children(func() {
		c.Key("s2-zoom-stage")
		zoomStage := ui.Box(c).
			Absolute().
			Left(0).
			Top(0).
			Size(v21ChamberW, v21ChamberH)

		if !bhActive {
			zoom := ctrl.ZoomScale
			if zoom <= 0 {
				zoom = 1.0
			}
			if math.Abs(float64(zoom-1.0)) > 0.0005 || math.Abs(float64(ctrl.PanX)) > 0.05 || math.Abs(float64(ctrl.PanY)) > 0.05 {
				zoomStage = zoomStage.Transform(ui.Scaling(zoom, zoom).Then(ui.Translation(ctrl.PanX, ctrl.PanY))).TransformOrigin(0.5, 0.5)
			}
		}

		zoomStage.Draw(func(p *ui.Painter, r ui.Rect) {
			wireAlpha, wireDraw, wireGlow := blackHoleWireState(ctrl.BHT, ctrl.BHTarget, ctrl.BHReconnectStart, now)

			// 1. Concentric orbit ellipses centered at (463, 234), fading before devour and returning with gravity.
			orbitFade := clamp01(1.0-ctrl.BHT*4.5) * wireAlpha
			if orbitFade > 0.01 {
				cx, cy := r.X+bhCenterX, r.Y+bhCenterY
				paintOrbitEllipse(p, cx, cy, 374, 190, 1.0, ui.RGBA(255, 255, 255, 0.05*orbitFade), true)
				paintOrbitEllipse(p, cx, cy, 258, 138, 1.0, ui.RGBA(255, 255, 255, 0.036*orbitFade), false)
				p.Stroke(ui.Rect{X: cx - 114, Y: cy - 114, W: 228, H: 228}, ui.RGBA(255, 255, 255, 0.065*orbitFade), 114, 1.0)
			}

			// 2. V21 Black-hole vortex, horizon flares & kinetic radar pulse wave.
			paintBlackHoleVortexLayer(
				p, r, tSec, ctrl.BHT, ctrl.BHVortexClock, ctrl.BHVortexStrength,
				ctrl.BHSwallowedFloat, coreR, liveNodes, layouts,
				ctrl.BHFlares, ctrl.ResetWaveStart, now, th,
			)

			// 3. Optical wires: fade before engulfing, hide during devour/rewind, regrow with gravity glow after restore.
			if wireAlpha > 0.01 && wireDraw > 0.01 {
				paintOverviewOpticalWires(p, r, ctrl, drops, layouts, coreR, pulseU, th, wireAlpha, wireDraw, wireGlow)
			}
		})

		zoomStage.Children(func() {
			// Dedicated background drag-pan surface behind core and cards.
			c.Key("s2-pan-bg")
			panBg := ui.Box(c).
				Absolute().
				Left(0).
				Top(0).
				Size(v21ChamberW, v21ChamberH).
				ZIndex(1)
			if !bhActive {
				panBg = panBg.Cursor(ui.CursorGrab)
				if dx, dy, ok := panBg.Dragged(); ok {
					ctrl.ApplyPanDelta(dx, dy)
				}
			}

			// Central Drop Core (ZIndex 8 when black hole active so cards dive behind horizon).
			renderOverviewDropCore(c, ctrl, th, drops, coreDiam, bhActive, now, tSec)

			// All orbital node cards (ZIndex 5).
			ctrl.OverviewHoverCardID = ""
			for _, d := range drops {
				rect, ok := layouts[d.ID]
				if !ok {
					continue
				}
				renderOverviewNodeCard(c, ctrl, th, d, rect, liveNodes[d.ID], now, tSec)
			}
		})

		// Single Bottom-Right Kinetic Reset Button (hidden during black hole).
		if !bhActive {
			renderKineticResetFab(c, ctrl, th, now)
		}
	})
}

func paintOverviewOpticalWires(p *ui.Painter, origin ui.Rect, ctrl *Controller, drops []*drop.Drop, layouts map[string]ui.Rect, coreR, pulseU float32, th ThemeTokens, wireAlpha, wireDraw, wireGlow float32) {
	cx, cy := origin.X+bhCenterX, origin.Y+bhCenterY

	for _, d := range drops {
		rect, ok := layouts[d.ID]
		if !ok {
			continue
		}
		if len(d.After) > 0 && !d.Match.HasRules() && !d.Task {
			// Serial downstream nodes connect from their upstream parent(s).
			continue
		}
		ncx := origin.X + rect.X + rect.W*0.5
		ncy := origin.Y + rect.Y + rect.H*0.5
		ang := math.Atan2(float64(ncy-cy), float64(ncx-cx))
		p0 := ui.Point{
			X: cx + float32(math.Cos(ang))*coreR,
			Y: cy + float32(math.Sin(ang))*coreR,
		}
		p3 := ui.Point{
			X: ncx - float32(math.Cos(ang))*(rect.W*0.40),
			Y: ncy - float32(math.Sin(ang))*(rect.H*0.42),
		}
		mx := (p0.X + p3.X) * 0.5
		col, width, wPulse, halo := overviewWireStyle(ctrl, d.ID, pulseU, th)
		paintCubicOpticalWirePartial(p, p0, ui.Point{X: mx, Y: p0.Y}, ui.Point{X: mx, Y: p3.Y}, p3, col, width, wPulse, halo, wireAlpha, wireDraw, wireGlow)
	}

	// Curved serial chords between after: parents and children.
	for _, d := range drops {
		cr, okC := layouts[d.ID]
		if !okC || len(d.After) == 0 {
			continue
		}
		for _, upID := range d.After {
			pr, okP := layouts[upID]
			if !okP {
				continue
			}
			p0, p3 := serialChordEndpoints(origin, pr, cr)
			midX := (p0.X + p3.X) * 0.5
			archY := float32(-22)
			if p0.Y > origin.Y+bhCenterY {
				archY = 22
			}
			c1 := ui.Point{X: midX - 24, Y: p0.Y + archY}
			c2 := ui.Point{X: midX + 24, Y: p3.Y + archY}
			col, width, wPulse, halo := overviewSerialWireStyle(ctrl, upID, d.ID, pulseU, th)
			paintCubicOpticalWirePartial(p, p0, c1, c2, p3, col, width, wPulse, halo, wireAlpha, wireDraw, wireGlow)
		}
	}

	// Dashed conditional relay chords: quiet at rest to keep orbital symmetry uncluttered;
	// illuminated on card hover or while an active conditional relay handoff is in flight.
	for _, d := range drops {
		pr, okP := layouts[d.ID]
		if !okP || len(d.Relays) == 0 {
			continue
		}
		hoverCaller := ctrl.OverviewHovering && rectContainsPt(pr, ctrl.OverviewPtrX, ctrl.OverviewPtrY)
		for _, rel := range d.Relays {
			cr, okC := layouts[rel.Drop]
			if !okC {
				continue
			}
			active, returning := relayEdgeLiveState(ctrl, d.ID, rel.Drop)
			hoverTarget := ctrl.OverviewHovering && rectContainsPt(cr, ctrl.OverviewPtrX, ctrl.OverviewPtrY)
			if !active && !hoverCaller && !hoverTarget {
				continue
			}
			p0, p3 := serialChordEndpoints(origin, pr, cr)
			if returning {
				p0, p3 = p3, p0
			}
			var c1, c2 ui.Point
			if math.Abs(float64(p3.X-p0.X)) >= 24 {
				hx := (p3.X - p0.X) * 0.44
				c1 = ui.Point{X: p0.X + hx, Y: p0.Y}
				c2 = ui.Point{X: p3.X - hx, Y: p3.Y}
			} else {
				hy := (p3.Y - p0.Y) * 0.44
				c1 = ui.Point{X: p0.X, Y: p0.Y + hy}
				c2 = ui.Point{X: p3.X, Y: p3.Y - hy}
			}
			col := ui.RGBA(244, 244, 248, 0.28)
			if th.Name == ThemeModePlasma {
				col = ui.RGBA(253, 224, 170, 0.38)
			}
			w := float32(1.25)
			wp := float32(-1)
			halo := ui.Transparent
			if active {
				col = th.TraceActive
				w = 1.45
				wp = pulseU
				halo = th.TraceActiveHalo
			}
			paintDashedCubicOpticalWirePartial(p, p0, c1, c2, p3, col, w, wp, halo, wireAlpha, wireDraw)
		}
	}
}

func rectContainsPt(r ui.Rect, x, y float32) bool {
	return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

// relayEdgeLiveState reports whether callerID -> helperID is currently in an active conditional relay
// (or awaiting action / returning back to callerID).
func relayEdgeLiveState(ctrl *Controller, callerID, helperID string) (active bool, returning bool) {
	if ctrl == nil || callerID == "" || helperID == "" {
		return false, false
	}
	if hSt := ctrl.NodeStates[helperID]; hSt != nil && hSt.CallerDropID == callerID {
		if hSt.Status == runner.StatusRunning || hSt.Status == runner.StatusWaiting || blocksContainTypeIfResult(hSt.Result, "actions") {
			return true, false
		}
	}
	if cSt := ctrl.NodeStates[callerID]; cSt != nil {
		if cSt.Status == runner.StatusRunning && cSt.RelayDepth > 0 {
			return true, true
		}
		if cSt.Status == runner.StatusWarn && cSt.Result != nil {
			for _, s := range cSt.Result.Suggestions {
				if strings.EqualFold(strings.TrimSpace(s.Drop), helperID) {
					return true, false
				}
			}
		}
	}
	return false, false
}

func blocksContainTypeIfResult(res *runner.DropResult, want string) bool {
	if res == nil {
		return false
	}
	return blocksContainType(res.Blocks, want)
}

func serialChordEndpoints(origin ui.Rect, pr, cr ui.Rect) (ui.Point, ui.Point) {
	pcx := origin.X + pr.X + pr.W*0.5
	pcy := origin.Y + pr.Y + pr.H*0.5
	ccx := origin.X + cr.X + cr.W*0.5
	ccy := origin.Y + cr.Y + cr.H*0.5
	if math.Abs(float64(ccx-pcx)) >= float64(pr.W*0.6) {
		if ccx >= pcx {
			return ui.Point{X: origin.X + pr.X + pr.W, Y: pcy}, ui.Point{X: origin.X + cr.X, Y: ccy}
		}
		return ui.Point{X: origin.X + pr.X, Y: pcy}, ui.Point{X: origin.X + cr.X + cr.W, Y: ccy}
	}
	if ccy >= pcy {
		return ui.Point{X: pcx, Y: origin.Y + pr.Y + pr.H}, ui.Point{X: ccx, Y: origin.Y + cr.Y}
	}
	return ui.Point{X: pcx, Y: origin.Y + pr.Y}, ui.Point{X: ccx, Y: origin.Y + cr.Y + cr.H}
}

func overviewWireStyle(ctrl *Controller, dropID string, pulseU float32, th ThemeTokens) (ui.Color, float32, float32, ui.Color) {
	if st := ctrl.NodeStates[dropID]; st != nil {
		switch st.Status {
		case runner.StatusRunning:
			return th.TraceActive, 1.5, pulseU, th.TraceActiveHalo
		case runner.StatusWaiting:
			return th.TraceActive.Alpha(0.55), 1.3, pulseU, th.TraceActiveHalo
		case runner.StatusPass:
			active := ctrl.ActivePlan != nil && ctrl.ActivePlan.Nodes[dropID] != nil
			wp := float32(-1)
			if active {
				wp = pulseU
			}
			return th.TraceDone, 1.4, wp, ui.RGBA(52, 211, 153, 0.24)
		case runner.StatusWarn:
			return th.TraceActive, 1.4, -1, th.TraceActiveHalo
		case runner.StatusFail:
			return th.TraceFail, 1.4, -1, ui.RGBA(244, 63, 94, 0.24)
		}
	}
	if ctrl.MatchedIDs[dropID] {
		return th.TraceActive, 1.4, pulseU, th.TraceActiveHalo
	}
	return th.TraceIdle, 1.1, -1, ui.Transparent
}

func overviewSerialWireStyle(ctrl *Controller, upID, downID string, pulseU float32, th ThemeTokens) (ui.Color, float32, float32, ui.Color) {
	upSt := ctrl.NodeStates[upID]
	dnSt := ctrl.NodeStates[downID]
	if dnSt != nil {
		switch dnSt.Status {
		case runner.StatusRunning:
			return th.TraceActive, 1.6, pulseU, th.TraceActiveHalo
		case runner.StatusWaiting:
			if upSt != nil && upSt.Status == runner.StatusRunning {
				return th.TraceActive, 1.4, pulseU, th.TraceActiveHalo
			}
			return th.TraceActive.Alpha(0.55), 1.3, pulseU, th.TraceActiveHalo
		case runner.StatusPass:
			return th.TraceDone, 1.5, -1, ui.RGBA(52, 211, 153, 0.24)
		case runner.StatusFail:
			return th.TraceFail, 1.4, -1, ui.RGBA(244, 63, 94, 0.24)
		}
	}
	if ctrl.MatchedIDs[upID] && ctrl.MatchedIDs[downID] {
		return th.TraceActive, 1.5, pulseU, th.TraceActiveHalo
	}
	return th.TraceIdle, 1.1, -1, ui.Transparent
}

func renderOverviewDropCore(c *ui.Context, ctrl *Controller, th ThemeTokens, drops []*drop.Drop, coreDiam float32, bhActive bool, now time.Time, tSec float32) {
	coreLeft := bhCenterX - coreDiam*0.5
	coreTop := bhCenterY - coreDiam*0.5
	zIdx := 4
	if bhActive {
		zIdx = 8
	}

	c.Key("overview-core-orb")
	core := ui.Column(c).
		Absolute().
		Left(coreLeft).
		Top(coreTop).
		Size(coreDiam, coreDiam).
		Radius(coreDiam * 0.5).
		ZIndex(zIdx).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(4).
		Padding(14).
		Cursor(ui.CursorPointer).
		Label("中央投放核")

	dragOver := core.FileDragOver()
	if dropped := core.DroppedFiles(); len(dropped) > 0 {
		ctrl.HandleDropOnBlackhole(dropped, "", "drop", now)
	}

	angRad := float32(-0.85)
	if bhActive || ctrl.RunningCount() > 0 || ctrl.Deciding {
		angRad = tSec * 0.42
	}
	distNorm := float32(0.42)
	if ctrl.OverviewHovering {
		dx := ctrl.OverviewPtrX - bhCenterX
		dy := ctrl.OverviewPtrY - bhCenterY
		angRad = float32(math.Atan2(float64(dy), float64(dx)))
		distNorm = clamp01(float32(math.Hypot(float64(dx), float64(dy))) / 290.0)
	}

	hoverMag := overviewCoreHoverMag(ctrl)
	if dragOver {
		hoverMag = 1.0
	}

	core.Draw(func(p *ui.Painter, r ui.Rect) {
		rad := r.W * 0.5
		if bhActive {
			p.Shadow(r, rad, 0, 26, 68, 0, ui.RGBA(0, 0, 0, 0.92))
			p.FillRadialGradient(r, ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.5},
				Radius: rad,
				Stops: []ui.GradientStop{
					{Color: ui.Hex("#000000"), At: 0},
					{Color: ui.Hex("#010204"), At: 0.66},
					{Color: ui.Hex("#090b12"), At: 0.89},
					{Color: ui.Hex("#181b28"), At: 1.0},
				},
			}, rad)
			brdCol := ui.RGBA(255, 255, 255, 0.26)
			if th.Name == ThemeModePlasma {
				brdCol = ui.RGBA(253, 224, 170, 0.46)
			}
			p.Stroke(r, brdCol, rad, 1.0)
		} else {
			p.Shadow(r, rad, 0, 24, 56, 0, ui.RGBA(0, 0, 0, 0.72))
			if hoverMag > 0.01 {
				haloR := rad + 22
				cx := r.X + rad
				cy := r.Y + rad
				midCol := ui.RGBA(226, 232, 248, 0.07*hoverMag)
				rimCol := ui.RGBA(255, 255, 255, 0.14*hoverMag)
				if th.Name == ThemeModePlasma {
					midCol = ui.RGBA(167, 139, 250, 0.08*hoverMag)
					rimCol = ui.RGBA(253, 224, 170, 0.16*hoverMag)
				}
				p.FillRadialGradient(ui.Rect{X: cx - haloR, Y: cy - haloR, W: haloR * 2, H: haloR * 2}, ui.RadialGradient{
					Center: ui.Point{X: 0.5, Y: 0.5},
					Radius: haloR,
					Stops: []ui.GradientStop{
						{Color: rimCol, At: 0.68},
						{Color: midCol, At: 0.84},
						{Color: ui.Transparent, At: 1.0},
					},
				}, haloR)
			}
			p.Fill(r, th.InputBg, rad)
			if hoverMag > 0.01 {
				innerGlow := ui.RGBA(255, 255, 255, 0.045*hoverMag)
				if th.Name == ThemeModePlasma {
					innerGlow = ui.RGBA(253, 224, 170, 0.055*hoverMag)
				}
				p.FillRadialGradient(r, ui.RadialGradient{
					Center: ui.Point{X: 0.5, Y: 0.5},
					Radius: rad,
					Stops: []ui.GradientStop{
						{Color: innerGlow, At: 0},
						{Color: ui.Transparent, At: 0.78},
					},
				}, rad)
			}
			brdCol := ui.RGBA(255, 255, 255, 0.10+hoverMag*0.18)
			if th.Name == ThemeModePlasma && hoverMag > 0.01 {
				brdCol = ui.RGBA(253, 224, 170, 0.16+hoverMag*0.24)
			}
			if dragOver || len(ctrl.MatchedList) > 1 {
				brdCol = th.AccentPillBorder
			}
			p.Stroke(r, brdCol, rad, 1.0)
		}
		paintMetalCoreRing(
			p, r.X+r.W*0.5, r.Y+r.H*0.5, coreDiam,
			angRad, distNorm, tSec, ctrl.BHT, ctrl.BHVortexClock,
			ctrl.BHSwallowedFloat, ctrl.BHGulpImpulse, th,
		)
		if !ctrl.CmdVFX.StartedAt.IsZero() && (ctrl.CmdVFX.Kind == "board-blackhole" || ctrl.CmdVFX.Kind == "cancel-decide") {
			if age := now.Sub(ctrl.CmdVFX.StartedAt).Seconds(); age >= 0 {
				if ctrl.CmdVFX.Kind == "board-blackhole" && age < 0.42 {
					u := float32(age / 0.42)
					ease := 1 - (1-u)*(1-u)*(1-u)
					in := -8.0*(1-ease) + 3.0*ease
					ring := ui.Rect{X: r.X + in, Y: r.Y + in, W: r.W - in*2, H: r.H - in*2}
					col := ui.RGBA(244, 246, 255, (1-u)*0.88)
					if th.Name == ThemeModePlasma {
						col = ui.RGBA(253, 224, 170, (1-u)*0.92)
					}
					p.Stroke(ring, col, rad-in, 1.7*(1-u*0.4))
				} else if ctrl.CmdVFX.Kind == "cancel-decide" && age < 0.30 {
					u := float32(age / 0.30)
					ease := 1 - (1-u)*(1-u)
					out := 10.0 * ease
					ring := ui.Rect{X: r.X - out, Y: r.Y - out, W: r.W + out*2, H: r.H + out*2}
					p.Stroke(ring, ui.RGBA(148, 163, 184, (1-u)*0.62), rad+out, 1.2)
				}
			}
		}
	})

	var pillClicked bool
	core.Children(func() {
		orbActive := bhActive || ctrl.RunningCount() > 0 || ctrl.Deciding
		ui.Box(c).Size(44, 44).Draw(func(p *ui.Painter, r ui.Rect) {
			ocx, ocy := r.X+r.W*0.5, r.Y+r.H*0.5
			px := ocx + (ctrl.OverviewPtrX - bhCenterX)
			py := ocy + (ctrl.OverviewPtrY - bhCenterY)
			paintSolvingOrbInteractive(p, ocx, ocy, 44, orbPhaseForCtrl(ctrl), orbActive, ctrl.OverviewHovering, px, py, th)
		})

		titleTxt, subTxt := coreStatusLabels(ctrl, drops, dragOver)
		ui.Text(c, titleTxt).FontSize(12.6).FontWeight(640).TextColor(th.TextPrimary).SingleLine()
		ui.Text(c, subTxt).FontSize(10.0).TextColor(ui.Hex("#8c8e9b")).SingleLine()

		if ctrl.StagedInput != nil && len(ctrl.MatchedList) > 1 && !bhActive {
			c.Key("run-staged-all")
			runAllBtn := ui.Box(c).
				Padding(3, 10).
				Radius(999).
				Background(th.TextPrimary).
				Cursor(ui.CursorPointer).
				Label("全部并行运行")
			applyHoverLift(runAllBtn, 999, true).Children(func() {
				ui.Text(c, fmt.Sprintf("▶ 运行全部 %d 个", len(ctrl.MatchedList))).FontSize(10.4).FontWeight(700).TextColor(th.InkDark).SingleLine()
			})
			if runAllBtn.Clicked() {
				pillClicked = true
				ctrl.RunStagedAll(now)
			}
		}

		if !bhActive {
			ui.Row(c).Gap(5).Margin(2, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				if renderCoreMiniPill(c, "core-clip", "clipboard", "剪贴板", "投喂剪贴板", th) {
					pillClicked = true
					if ctrl.Callbacks.OnFeedClipboard != nil {
						ctrl.Callbacks.OnFeedClipboard()
					} else {
						ctrl.HandleDropOnBlackhole(ctrl.ClipboardFiles, ctrl.Clipboard, "clipboard", now)
					}
				}
				if renderCoreMiniPill(c, "core-snip", "crop", "截屏", "框选截屏投喂", th) {
					pillClicked = true
					if ctrl.Callbacks.OnSnipScreen != nil {
						ctrl.Callbacks.OnSnipScreen()
					}
				}
			})
		}
	})

	if core.Clicked() && !pillClicked {
		ctrl.ToggleBlackHole(now)
	}
}

func coreStatusLabels(ctrl *Controller, drops []*drop.Drop, dragOver bool) (string, string) {
	if dragOver {
		return "松手投喂", "自动匹配对应节点"
	}
	if ctrl.IsBlackHoleCollapsed() {
		return fmt.Sprintf("已收起 · %d 节点", len(drops)), "点击释放全部节点"
	}
	if ctrl.IsBlackHoleActive() {
		absorbed := 0
		for _, id := range ctrl.BHOrder {
			if ctrl.BHPrevU[id] >= 0.86 {
				absorbed++
			}
		}
		if ctrl.BHTarget >= 0.5 {
			return fmt.Sprintf("引力吞噬 · %d/%d", absorbed, len(drops)), "逐个吸入视界"
		}
		return fmt.Sprintf("时间倒流 · %d/%d", max(0, len(drops)-absorbed), len(drops)), "按轨迹逆序释放"
	}
	if ctrl.StagedInput != nil && ctrl.StagedInput.Summary != "" {
		return compactPreview(ctrl.StagedInput.Summary, 14), "点节点运行或点此收起"
	}
	return "拖入任意文件", "点击收放 · 滚轮缩放"
}

func renderCoreMiniPill(c *ui.Context, key, iconName, title, aria string, th ThemeTokens) bool {
	c.Key(key)
	btn := ui.Row(c).
		Padding(3, 8).
		Radius(999).
		Background(ui.RGBA(255, 255, 255, 0.035)).
		Border(0.7, ui.RGBA(255, 255, 255, 0.09)).
		AlignItems(ui.Center).
		Gap(4).
		Cursor(ui.CursorPointer).
		Label(aria)
	applyHoverLift(btn, 999, false).Children(func() {
		ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
			paintWonderIcon(p, iconName, r, th.TextSecondary)
		})
		ui.Text(c, title).FontSize(10.0).TextColor(th.TextSecondary).SingleLine()
	})
	return btn.Clicked()
}

func renderOverviewNodeCard(c *ui.Context, ctrl *Controller, th ThemeTokens, d *drop.Drop, rect ui.Rect, bh BHNodeFrame, now time.Time, tSec float32) {
	hasBH := bh.DropID == d.ID && bh.Phase != "" && bh.Phase != "rest"
	if hasBH && (bh.Phase == "inside" || bh.Opacity <= 0.005) {
		return
	}

	left, top := rect.X, rect.Y
	if hasBH {
		left = bh.X - rect.W*0.5
		top = bh.Y - rect.H*0.5
	}

	st := ctrl.NodeStates[d.ID]
	snap := ctrl.LastRunSnapshot(d.ID)
	hhmm := ctrl.LastCompletedHHMM(d.ID)
	enabled := d.IsEnabled()

	isRunning := st != nil && st.Status == runner.StatusRunning
	isWaiting := st != nil && st.Status == runner.StatusWaiting
	isDone := (st != nil && st.Status == runner.StatusPass) || (st == nil && snap != nil && snap.Status == runner.StatusPass)
	isWarn := (st != nil && st.Status == runner.StatusWarn) || (st == nil && snap != nil && snap.Status == runner.StatusWarn)
	isFail := (st != nil && st.Status == runner.StatusFail) || (st == nil && snap != nil && snap.Status == runner.StatusFail)
	isMatched := ctrl.MatchedIDs[d.ID]
	isDim := !enabled || (ctrl.RunningCount() > 0 && !isRunning && !isWaiting && !isMatched)

	c.Key("chip:" + d.ID)
	box := ui.Box(c).
		Absolute().
		Left(left).
		Top(top).
		Size(rect.W, rect.H).
		Radius(14).
		ZIndex(5).
		Clip().
		Label("节点:" + d.ID)

	if hasBH {
		box = box.IgnoreInput(true).Opacity(bh.Opacity)
		if bh.Phase == "lock" {
			box = box.Transform(ui.Scaling(bh.ScaleX, bh.ScaleY).Then(ui.Rotation(bh.RotDeg))).TransformOrigin(0.5, 0.5)
		} else if bh.Phase == "spiral" {
			sx := max(float32(0.05), bh.ScaleX)
			sy := max(float32(0.05), bh.ScaleY)
			box = box.Transform(
				ui.Scaling(sx, sy).
					Then(ui.Skewing(bh.SkewDeg, 0)).
					Then(ui.Rotation(bh.RotDeg)).
					Then(ui.RotationY(bh.RotYDeg)).
					Then(ui.Perspective(540)),
			).TransformOrigin(0.5, 0.5)
		}
	} else {
		if ctrl.IsBlackHoleActive() {
			box = box.IgnoreInput(true)
		} else {
			box = box.Cursor(ui.CursorPointer)
		}
		if isDim && !box.Hovered() {
			box = box.Opacity(0.62)
		}
	}

	dragOver := box.FileDragOver()
	if dropped := box.DroppedFiles(); len(dropped) > 0 {
		ctrl.HandleDropOnChip(d.ID, dropped, "", "drop", now)
	}

	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if isRunning {
			p.Fill(r, th.CardRunInnerBg, 14)
			paintRunningGlowBorder(p, r, 14, tSec, th)
		} else {
			bg := th.CardBg
			brd := th.CardBorder
			if isDone {
				bg = th.CardDoneBg
				brd = th.CardDoneBorder
			} else if isWarn {
				bg = ui.RGBA(245, 158, 11, 0.08)
				brd = ui.RGBA(245, 158, 11, 0.34)
			} else if isFail {
				bg = th.FailBg
				brd = th.FailBorder
			}
			if dragOver || isMatched {
				brd = th.AccentPillBorder
			} else if hasBH && bh.Phase == "lock" {
				brd = ui.RGBA(255, 255, 255, 0.34)
				if th.Name == ThemeModePlasma {
					brd = ui.RGBA(253, 224, 170, 0.48)
				}
			} else if box.Hovered() {
				brd = ui.RGBA(255, 255, 255, 0.22)
			} else if resetWaveHitsNode(ctrl.ResetWaveStart, now, rect) {
				brd = ui.RGBA(255, 255, 255, 0.30)
				if th.Name == ThemeModePlasma {
					brd = ui.RGBA(251, 191, 36, 0.38)
				}
			}
			paintV22ObsidianCard(p, r, 14, bg, brd, 0, 0, 0, 0.085)
		}

		// Real-time hover neighbor illumination (cleared during Focus or Black Hole).
		if ctrl.BHT < 0.01 && ctrl.OverviewHovering {
			paintNeighborReflection(p, r, rect, ctrl.OverviewPtrX, ctrl.OverviewPtrY, tSec, th)
		}
		if ctrl.CmdVFX.Kind == "board-card" && ctrl.CmdVFX.DropID == d.ID && !ctrl.CmdVFX.StartedAt.IsZero() {
			if age := now.Sub(ctrl.CmdVFX.StartedAt).Seconds(); age >= 0 && age < 0.44 {
				u := float32(age / 0.44)
				ease := 1 - (1-u)*(1-u)*(1-u)
				in := -3.5*(1-ease) + 1.5*ease
				ring := ui.Rect{X: r.X + in, Y: r.Y + in, W: r.W - in*2, H: r.H - in*2}
				col := ui.RGBA(244, 246, 255, (1-u)*0.92)
				if th.Name == ThemeModePlasma {
					col = ui.RGBA(253, 224, 170, (1-u)*0.95)
				}
				p.Stroke(ring, col, max(4, 14-in), 1.6*(1-u*0.4))
			}
		}
	})

	cardHovered := !hasBH && !ctrl.IsBlackHoleActive() && box.Hovered()
	if cardHovered {
		ctrl.OverviewHoverCardID = d.ID
	}
	var quickActionClicked bool
	showQuickCtrl := cardHovered && enabled

	box.Children(func() {
		ui.Column(c).
			Size(rect.W, rect.H).
			Padding(10, 12).
			Justify(ui.SpaceBetween).
			Children(func() {
				// Top row: 18x18 Solving orb (if running) OR status dot + Title + top-right tag (or hover quick ▶ / ■).
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					if isRunning {
						ui.Box(c).Size(18, 18).Draw(func(p *ui.Painter, r ui.Rect) {
							paintSolvingOrb(p, r.X+r.W*0.5, r.Y+r.H*0.5, 18, orbPhaseForCtrl(ctrl), true, th)
						})
					} else {
						dotCol := ui.Hex("#525461")
						if !enabled {
							dotCol = ui.Hex("#3f3f46")
						} else if isDone {
							dotCol = ui.Hex("#34d399")
						} else if isWarn {
							dotCol = ui.Hex("#fbbf24")
						} else if isFail {
							dotCol = ui.Hex("#fb7185")
						} else if isWaiting {
							dotCol = ui.Hex("#fbbf24")
						}
						ui.Box(c).Size(6, 6).Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(r, dotCol, 3)
						})
					}

					titleCol := th.TextPrimary
					if !enabled {
						titleCol = th.TextMuted
					}
					ui.Text(c, d.Title).FontSize(12.0).FontWeight(600).TextColor(titleCol).Grow(1).SingleLine()

					if showQuickCtrl && !isRunning {
						if renderNodeQuickRunCircle(c, "chip-quick-play:"+d.ID, false, "快捷启动:"+d.ID, "立即启动", th) {
							quickActionClicked = true
							ctrl.RunChipManual(d.ID, now)
						}
					} else {
						tagTxt, tagCol := overviewNodeTopTag(d, st, snap, hhmm, isRunning, isWaiting, isDone, isWarn, isFail, enabled, th)
						tagEl := ui.Text(c, tagTxt).FontSize(10.0).FontWeight(600).TextColor(tagCol).SingleLine()
						applySmartMono(tagEl, tagTxt)
						if showQuickCtrl && isRunning {
							if renderNodeQuickRunCircle(c, "chip-quick-stop:"+d.ID, true, "快捷停止:"+d.ID, "停止运行", th) {
								quickActionClicked = true
								ctrl.CancelDropRun(d.ID, now)
							}
						}
					}
				})

				// Bottom row: concise trigger/engine label + right metadata (last HH:MM, serial/relay icon, or PASS metric).
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					leftMeta := overviewNodeLeftMeta(ctrl, d)
					lEl := ui.Text(c, leftMeta).FontSize(10.2).TextColor(ui.Hex("#767885")).Grow(1).SingleLine()
					applySmartMono(lEl, leftMeta)

					if !isRunning && len(d.After) > 0 {
						pLabel := d.After[0]
						if pd := ctrl.DropByID(d.After[0]); pd != nil && pd.Title != "" {
							pLabel = pd.Title
						}
						ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
							ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "serial", r, ui.Hex("#8b8d98"))
							})
							pEl := ui.Text(c, compactPreview(pLabel, 6)).FontSize(10.0).TextColor(ui.Hex("#767885")).SingleLine()
							applySmartMono(pEl, pLabel)
						})
					} else {
						rightMeta := overviewNodeRightMeta(d, st, snap, hhmm)
						if !isRunning && len(d.Relays) > 0 && rightMeta == "—" {
							rLabel := d.Relays[0].Drop
							if rd := ctrl.DropByID(rLabel); rd != nil && rd.Title != "" {
								rLabel = rd.Title
							}
							ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
								ui.Box(c).Size(10, 10).Draw(func(p *ui.Painter, r ui.Rect) {
									paintWonderIcon(p, "refresh", r, ui.Hex("#8b8d98"))
								})
								rEl := ui.Text(c, compactPreview(rLabel, 5)).FontSize(10.0).TextColor(ui.Hex("#767885")).SingleLine()
								applySmartMono(rEl, rLabel)
							})
						} else {
							rightCol := ui.Hex("#767885")
							if isRunning || isWaiting {
								rightCol = th.RunTagInk
							}
							rEl := ui.Text(c, rightMeta).FontSize(10.0).TextColor(rightCol).SingleLine()
							applySmartMono(rEl, rightMeta)
						}
					}
				})

				// 10-segment dot progress bar when running.
				if isRunning {
					lit := int(math.Mod(float64(tSec)*3.2, 10)) + 1
					ui.Row(c).Gap(3).Margin(2, 0, 0, 0).Children(func() {
						for i := 0; i < 10; i++ {
							segCol := ui.RGBA(255, 255, 255, 0.09)
							if i < lit {
								segCol = th.BarOnBg
							}
							ui.Box(c).Grow(1).Height(2.2).Radius(1.5).Background(segCol)
						}
					})
				}
			})
	})

	if !hasBH && !ctrl.IsBlackHoleActive() {
		if box.Clicked() && !quickActionClicked {
			ctrl.OpenNodeFocus(d.ID)
		}
		box.ContextMenu(func(m *ui.Menu) {
			if m.Item("立即运行").Chosen() {
				ctrl.RunChipManual(d.ID, now)
			}
			if m.Item("调整节点").Chosen() {
				ctrl.OpenEditNode(d.ID)
			}
			toggleLabel := "停用"
			if !enabled {
				toggleLabel = "启用"
			}
			if m.Item(toggleLabel).Chosen() && ctrl.Callbacks.OnToggleEnabled != nil {
				ctrl.Callbacks.OnToggleEnabled(d, !enabled)
			}
			if m.Item("打开 DROP.md").Chosen() && ctrl.Callbacks.OnOpenPath != nil {
				ctrl.Callbacks.OnOpenPath(d.FilePath)
			}
		})
		attachDropTooltip(c, box, ctrl, d, false)
	}
}

func overviewNodeTopTag(d *drop.Drop, st, snap *NodeLiveState, hhmm string, isRunning, isWaiting, isDone, isWarn, isFail, enabled bool, th ThemeTokens) (string, ui.Color) {
	if isRunning && st != nil {
		return formatElapsed(st.Elapsed), th.RunTagInk
	}
	if isWaiting {
		return "等待", th.RunTagInk
	}
	if !enabled {
		return "已停用", th.TextMuted
	}
	if hhmm != "" {
		col := ui.Hex("#8c8e99")
		if isDone {
			col = ui.Hex("#6ee7b7")
		} else if isWarn {
			col = ui.Hex("#fbbf24")
		} else if isFail {
			col = th.FailText
		}
		return hhmm, col
	}
	if snap != nil && snap.Result != nil {
		if snap.Result.Status == "warn" {
			return "告警", ui.Hex("#fbbf24")
		}
		if snap.Result.Passed {
			return "已完成", ui.Hex("#6ee7b7")
		}
		return "失败", th.FailText
	}
	return "未运行", ui.Hex("#767885")
}

func overviewNodeLeftMeta(ctrl *Controller, d *drop.Drop) string {
	eng := ctrl.ResolvedEngineForDrop(d)
	if d.IsShell() {
		return d.MatchBadge() + " · 脚本"
	}
	if d.IsWorkflow() {
		return "workflow · 混编"
	}
	if d.Mode == drop.ModeVerified {
		return "强验收 " + AgentDisplayName(eng)
	}
	if len(d.After) > 0 && !d.Match.HasRules() {
		return "串行 · " + AgentDisplayName(eng)
	}
	if d.Watch.IsConfigured() {
		return d.MatchBadge()
	}
	return d.MatchBadge() + " · " + AgentDisplayName(eng)
}

func overviewNodeRightMeta(d *drop.Drop, st, snap *NodeLiveState, hhmm string) string {
	if st != nil && st.Status == runner.StatusRunning {
		if len(st.SubAgents) > 1 {
			return fmt.Sprintf("%d 并发", len(st.SubAgents))
		}
		return "执行中"
	}
	if st != nil && st.Status == runner.StatusWaiting {
		return "排队中"
	}
	if !d.IsEnabled() {
		return "—"
	}
	if snap != nil && snap.Result != nil {
		if snap.Result.Passed && d.Mode == drop.ModeVerified {
			if len(snap.Result.Checks) > 0 {
				return fmt.Sprintf("验收 %d/%d", len(snap.Result.Checks), len(snap.Result.Checks))
			}
			return "验收通过"
		}
		if snap.Result.Status == "warn" {
			return "告警"
		}
		if snap.Result.Passed {
			return "已完成"
		}
		return "失败"
	}
	if hhmm != "" {
		return "已完成"
	}
	return "—"
}

func paintNeighborReflection(p *ui.Painter, r ui.Rect, layout ui.Rect, ptrX, ptrY, tSec float32, th ThemeTokens) {
	ang := math.Atan2(float64(ptrY-bhCenterY), float64(ptrX-bhCenterX))
	dist := clamp01(float32(math.Hypot(float64(ptrX-bhCenterX), float64(ptrY-bhCenterY))) / 290.0)
	if ptrX == 0 && ptrY == 0 {
		ang = float64(tSec * 0.42)
		dist = 0.42
	}
	sx := bhCenterX + float32(math.Cos(ang))*(92+dist*34)
	sy := bhCenterY + float32(math.Sin(ang))*(92+dist*34)
	nearX := clampFloat32(sx, layout.X, layout.X+layout.W)
	nearY := clampFloat32(sy, layout.Y, layout.Y+layout.H)
	dSpec := float32(math.Hypot(float64(sx-nearX), float64(sy-nearY)))
	dPtr := float32(math.Hypot(float64(ptrX-(layout.X+layout.W*0.5)), float64(ptrY-(layout.Y+layout.H*0.5))))

	aSpec := clamp01(1.0-dSpec/245.0) * 0.42
	aPtr := clamp01(1.0-dPtr/185.0) * 0.44
	inten := max(aSpec, aPtr)
	if inten > 0.48 {
		inten = 0.48
	}
	if inten <= 0.01 {
		return
	}

	tint := ui.RGBA(224, 228, 238, inten*0.48)
	rimCol := ui.RGBA(255, 255, 255, inten*0.62)
	if th.Name == ThemeModePlasma {
		tint = ui.RGBA(253, 230, 188, inten*0.50)
		rimCol = ui.RGBA(253, 224, 170, inten*0.65)
	}
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{
			X: clamp01((nearX - layout.X) / max(1, layout.W)),
			Y: clamp01((nearY - layout.Y) / max(1, layout.H)),
		},
		Radius: 120,
		Stops: []ui.GradientStop{
			{Color: ui.RGBA(255, 255, 255, inten), At: 0},
			{Color: tint, At: 0.36},
			{Color: ui.Transparent, At: 0.72},
		},
	}, 14)
	p.Stroke(r, rimCol, 14, 1.0)
}

func resetWaveHitsNode(start, now time.Time, rect ui.Rect) bool {
	if start.IsZero() {
		return false
	}
	el := now.Sub(start).Seconds()
	if el < 0 || el > 0.62 {
		return false
	}
	p := el / 0.62
	ease := 1 - math.Pow(1-p, 3)
	waveR := 86.0 + ease*380.0
	cx := float64(rect.X + rect.W*0.5 - bhCenterX)
	cy := float64(rect.Y + rect.H*0.5 - bhCenterY)
	nodeR := math.Hypot(cx, cy)
	return math.Abs(waveR-nodeR) < 48.0
}

func renderKineticResetFab(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	modified := math.Abs(float64(ctrl.ZoomScale-1.0)) > 0.02 || math.Abs(float64(ctrl.PanX)) > 4 || math.Abs(float64(ctrl.PanY)) > 4
	brd := ui.RGBA(255, 255, 255, 0.10)
	icoCol := ui.Hex("#b4b6c4")
	if modified {
		brd = th.AccentPillBorder
		icoCol = th.AccentPillInk
	}

	spinAngle := float32(0)
	if !ctrl.ResetSpinStart.IsZero() && !ctrl.ReducedMotion {
		p := float64(now.Sub(ctrl.ResetSpinStart)) / float64(560*time.Millisecond)
		if p >= 0 && p < 1 {
			ease := 1 - math.Pow(1-p, 3)
			spinAngle = -360 * float32(ease)
		}
	}

	c.Key("s2-reset-view")
	btn := ui.Box(c).
		Absolute().
		Right(14).
		Bottom(14).
		Size(32, 32).
		Radius(10).
		ZIndex(20).
		Background(ui.RGBA(16, 17, 23, 0.88)).
		Border(1.0, brd).
		Shadow(0, 8, 20, 0, ui.RGBA(0, 0, 0, 0.36)).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label("一键还原星环视角").
		Tooltip("一键还原星环视角（弹性归位 + 光波重置）")

	applyHoverLift(btn, 10, false).Draw(func(p *ui.Painter, r ui.Rect) {
		col := icoCol
		if btn.Hovered() {
			col = th.TextPrimary
		}
		iconR := ui.Rect{X: r.X + 8, Y: r.Y + 8, W: 16, H: 16}
		if spinAngle != 0 {
			p.Transform(ui.Rotation(spinAngle), r.X+r.W*0.5, r.Y+r.H*0.5, func() {
				paintWonderIcon(p, "reset", iconR, col)
			})
		} else {
			paintWonderIcon(p, "reset", iconR, col)
		}
	})
	if btn.Clicked() {
		ctrl.KineticResetView(now)
	}
}

// =========================================================================
// SCREEN 2 MODE B: CHILD NODE FOCUS VIEW (3-ZONE LEFT -> RIGHT LIVE FLOW)
// =========================================================================

type focusChainNode struct {
	drop        *drop.Drop
	rect        ui.Rect
	role        string // "upstream" | "focus" | "downstream" | "relay" | "sibling"
	relayFromID string
	relayWhen   string
	relayReturn bool
}

// renderNodeQuickRunCircle renders a V22 19x19 circular obsidian instrument play/stop button on node cards.
func renderNodeQuickRunCircle(c *ui.Context, key string, isStop bool, aria, tip string, th ThemeTokens) bool {
	c.Key(key)
	btn := ui.Box(c).
		Size(19, 19).
		Radius(9.5).
		Shrink(0).
		Cursor(ui.CursorPointer).
		Label(aria).
		Tooltip(tip)
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		hov := btn.Hovered()
		if isStop {
			bg := th.FailBg
			brd := th.FailBorder
			if hov {
				bg = ui.RGBA(244, 63, 94, 0.24)
				brd = ui.RGBA(251, 113, 133, 0.56)
			}
			p.Fill(r, bg, 9.5)
			p.Stroke(r, brd, 9.5, 0.85)
			paintWonderIcon(p, "stop", ui.Rect{X: r.X + 5.25, Y: r.Y + 5.25, W: 8.5, H: 8.5}, th.FailText)
			return
		}
		if hov {
			p.Fill(r, th.TextPrimary, 9.5)
			paintWonderIcon(p, "play", ui.Rect{X: r.X + 5.1, Y: r.Y + 4.75, W: 9.5, H: 9.5}, th.InkDark)
			return
		}
		bg := ui.RGBA(255, 255, 255, 0.065)
		brd := ui.RGBA(255, 255, 255, 0.16)
		ink := th.TextPrimary
		if th.Name == ThemeModePlasma {
			bg = th.AccentPillBg
			brd = th.AccentPillBorder
			ink = th.AccentPillInk
		}
		p.Fill(r, bg, 9.5)
		p.Stroke(r, brd, 9.5, 0.85)
		paintWonderIcon(p, "play", ui.Rect{X: r.X + 5.1, Y: r.Y + 4.75, W: 9.5, H: 9.5}, ink)
	})
	return btn.Clicked()
}

func renderFocusChamber(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time, tSec float32) {
	selectedDrop := ctrl.DropByID(ctrl.SelectedID)
	if selectedDrop == nil && len(ctrl.Drops) > 0 {
		selectedDrop = ctrl.Drops[0]
		ctrl.SelectedID = selectedDrop.ID
	}
	if selectedDrop == nil {
		ctrl.ReturnToOverview()
		return
	}

	rootDrop := ctrl.DropByID(ctrl.FocusRootID)
	if rootDrop == nil || !ctrl.FocusChainContains(rootDrop.ID, selectedDrop.ID) {
		rootDrop = selectedDrop
		if st := ctrl.NodeStates[selectedDrop.ID]; st != nil && st.CallerDropID != "" {
			if caller := ctrl.DropByID(st.CallerDropID); caller != nil && ctrl.FocusChainContains(caller.ID, selectedDrop.ID) {
				rootDrop = caller
			}
		}
		ctrl.FocusRootID = rootDrop.ID
	}

	nodes := buildFocusChainNodes(ctrl, rootDrop)
	pulseU := float32(-1)
	if !ctrl.ReducedMotion && (ctrl.RunningCount() > 0 || len(ctrl.MatchedIDs) > 0) {
		pulseU = float32(math.Mod(float64(tSec)*0.54, 1.0))
	}

	expanded := ctrl.FocusCardExpanded
	inRect := ui.Rect{X: 18, Y: 136, W: 158, H: 196}
	outRect := ui.Rect{X: 544, Y: 20, W: 356, H: 428}
	if expanded {
		outRect = ui.Rect{X: 120, Y: 18, W: 686, H: 432}
	} else if len(nodes) > 1 {
		inRect = ui.Rect{X: 18, Y: 138, W: 140, H: 192}
		outRect = ui.Rect{X: 564, Y: 20, W: 348, H: 428}
	}

	c.Key("s2-focus-chamber")
	chamber := ui.Box(c).
		Size(v21ChamberW, v21ChamberH).
		Radius(16).
		Clip().
		Draw(func(p *ui.Painter, r ui.Rect) {
			paintChamberWellBg(p, r, th)
			if !expanded {
				paintFocusOpticalWires(p, r, ctrl, rootDrop, selectedDrop, nodes, inRect, outRect, pulseU, th)
			}
		})

	chamber.Children(func() {
		if expanded {
			renderFocusOutputPanel(c, ctrl, th, selectedDrop, outRect, now, tSec)
			return
		}

		// Recessed history depth stack peeking above the floating output panel (V22 Dinggao spatial card stack).
		if hist := ctrl.NodeHistoryFor(selectedDrop.ID); len(hist) > 1 {
			for layerIdx, off := range []struct {
				dx, dy     float32
				bg         ui.Color
				brdAlpha   float32
				ridgeAlpha float32
			}{
				{dx: 15, dy: -12, bg: ui.Hex("#0a0b10"), brdAlpha: 0.055, ridgeAlpha: 0.05},
				{dx: 8, dy: -6, bg: ui.Hex("#0d0e14"), brdAlpha: 0.085, ridgeAlpha: 0.08},
			} {
				layerCfg := off
				c.Key(fmt.Sprintf("focus-depth-layer:%s:%d", selectedDrop.ID, layerIdx))
				ui.Box(c).
					Absolute().
					Left(outRect.X+layerCfg.dx).
					Top(max(6, outRect.Y+layerCfg.dy)).
					Size(outRect.W-layerCfg.dx*2, 28).
					Radius(18).
					IgnoreInput(true).
					Draw(func(p *ui.Painter, r ui.Rect) {
						paintV22ObsidianCard(p, r, 18, layerCfg.bg, ui.RGBA(255, 255, 255, layerCfg.brdAlpha), 0, 0, 0, layerCfg.ridgeAlpha)
					})
			}
		}

		// 1. Left Input Source Column
		renderFocusInputColumn(c, ctrl, th, selectedDrop, inRect, now, tSec)

		// 2. Middle Serial/Parallel/Conditional-Relay DAG Column + Condition Capsules
		renderFocusRelayBadges(c, ctrl, th, nodes)
		for _, fn := range nodes {
			renderFocusChainCard(c, ctrl, th, fn, fn.drop.ID == selectedDrop.ID, now, tSec)
		}

		// 3. Right Output Panel
		renderFocusOutputPanel(c, ctrl, th, selectedDrop, outRect, now, tSec)
	})
}

func buildFocusChainNodes(ctrl *Controller, focus *drop.Drop) []focusChainNode {
	var upstreams []*drop.Drop
	seenUp := make(map[string]bool)
	for _, upID := range focus.After {
		if up := ctrl.DropByID(upID); up != nil && up.ID != focus.ID && !seenUp[up.ID] {
			seenUp[up.ID] = true
			upstreams = append(upstreams, up)
		}
	}

	var downstreams []*drop.Drop
	seenDown := make(map[string]bool)
	for _, d := range ctrl.Drops {
		if d == nil || d.ID == focus.ID || seenUp[d.ID] {
			continue
		}
		for _, pID := range d.After {
			if pID == focus.ID && !seenDown[d.ID] {
				seenDown[d.ID] = true
				downstreams = append(downstreams, d)
				break
			}
		}
	}

	type resolvedRelay struct {
		target *drop.Drop
		spec   drop.RelaySpec
	}
	var relays []resolvedRelay
	seenRelay := make(map[string]bool)
	for _, rSpec := range focus.Relays {
		if rd := ctrl.DropByID(rSpec.Drop); rd != nil && rd.ID != focus.ID && !seenUp[rd.ID] && !seenDown[rd.ID] && !seenRelay[rd.ID] {
			seenRelay[rd.ID] = true
			relays = append(relays, resolvedRelay{target: rd, spec: rSpec})
		}
	}

	var siblings []*drop.Drop
	if ctrl.ActivePlan != nil && ctrl.ActivePlan.Nodes[focus.ID] != nil {
		for _, eid := range ctrl.ActivePlan.EntryIDs {
			if eid == focus.ID || seenUp[eid] || seenDown[eid] || seenRelay[eid] {
				continue
			}
			if sd := ctrl.DropByID(eid); sd != nil {
				siblings = append(siblings, sd)
			}
		}
	}

	// Single node without upstream/downstream/relay/sibling: compact floating 236x90 card with generous breathing room.
	if len(upstreams) == 0 && len(downstreams) == 0 && len(relays) == 0 && len(siblings) == 0 {
		return []focusChainNode{
			{drop: focus, rect: ui.Rect{X: 234, Y: 189, W: 236, H: 90}, role: "focus"},
		}
	}

	// Dedicated V22 2-column Conditional Relay layout (`[172..348] --30px dashed conduit-- [378..554]`).
	if len(upstreams) == 0 && len(downstreams) == 0 && len(relays) > 0 && len(siblings) == 0 {
		if len(relays) == 1 {
			r0 := relays[0]
			return []focusChainNode{
				{drop: focus, rect: ui.Rect{X: 172, Y: 190, W: 176, H: 88}, role: "focus"},
				{
					drop:        r0.target,
					rect:        ui.Rect{X: 378, Y: 190, W: 176, H: 88},
					role:        "relay",
					relayFromID: focus.ID,
					relayWhen:   r0.spec.When,
					relayReturn: r0.spec.ShouldReturn(),
				},
			}
		}
		out := []focusChainNode{
			{drop: focus, rect: ui.Rect{X: 172, Y: 190, W: 176, H: 88}, role: "focus"},
		}
		for i, rl := range relays {
			if i >= 2 {
				break
			}
			out = append(out, focusChainNode{
				drop:        rl.target,
				rect:        ui.Rect{X: 378, Y: 138 + float32(i)*106, W: 176, H: 86},
				role:        "relay",
				relayFromID: focus.ID,
				relayWhen:   rl.spec.When,
				relayReturn: rl.spec.ShouldReturn(),
			})
		}
		return out
	}

	var out []focusChainNode
	switch {
	case len(upstreams) > 0 && len(downstreams) == 0 && len(relays) == 0:
		// Upstream(s) on left, focus on right inside [184..544].
		baseY := float32(186)
		if len(siblings) > 0 {
			baseY = 92
		}
		for i, up := range upstreams {
			if i >= 2 {
				break
			}
			out = append(out, focusChainNode{
				drop: up,
				rect: ui.Rect{X: 184, Y: baseY + float32(i)*102, W: 170, H: 86},
				role: "upstream",
			})
		}
		out = append(out, focusChainNode{
			drop: focus,
			rect: ui.Rect{X: 372, Y: baseY, W: 172, H: 86},
			role: "focus",
		})
		for i, sib := range siblings {
			if i >= 1 {
				break
			}
			out = append(out, focusChainNode{
				drop: sib,
				rect: ui.Rect{X: 184, Y: 272, W: 360, H: 86},
				role: "sibling",
			})
		}

	case len(upstreams) == 0 && (len(downstreams) > 0 || len(relays) > 0):
		// Focus on left, downstream(s)/relay(s) on right inside [180..548].
		totalRight := len(downstreams) + len(relays)
		baseY := float32(188)
		if totalRight > 1 || len(siblings) > 0 {
			baseY = 104
		}
		out = append(out, focusChainNode{
			drop: focus,
			rect: ui.Rect{X: 182, Y: baseY, W: 166, H: 86},
			role: "focus",
		})
		slot := 0
		for _, dn := range downstreams {
			if slot >= 2 {
				break
			}
			out = append(out, focusChainNode{
				drop: dn,
				rect: ui.Rect{X: 380, Y: baseY + float32(slot)*104, W: 166, H: 86},
				role: "downstream",
			})
			slot++
		}
		for _, rl := range relays {
			if slot >= 2 {
				break
			}
			out = append(out, focusChainNode{
				drop:        rl.target,
				rect:        ui.Rect{X: 380, Y: baseY + float32(slot)*104, W: 166, H: 86},
				role:        "relay",
				relayFromID: focus.ID,
				relayWhen:   rl.spec.When,
				relayReturn: rl.spec.ShouldReturn(),
			})
			slot++
		}
		for i, sib := range siblings {
			if i >= 1 {
				break
			}
			out = append(out, focusChainNode{
				drop: sib,
				rect: ui.Rect{X: 182, Y: 278, W: 364, H: 84},
				role: "sibling",
			})
		}

	default:
		// Both upstream and downstream/relay: compact 3-column flow inside [182..546].
		var rightNode focusChainNode
		if len(downstreams) > 0 {
			rightNode = focusChainNode{drop: downstreams[0], rect: ui.Rect{X: 436, Y: 188, W: 110, H: 82}, role: "downstream"}
		} else {
			rl := relays[0]
			rightNode = focusChainNode{
				drop:        rl.target,
				rect:        ui.Rect{X: 436, Y: 188, W: 110, H: 82},
				role:        "relay",
				relayFromID: focus.ID,
				relayWhen:   rl.spec.When,
				relayReturn: rl.spec.ShouldReturn(),
			}
		}
		out = append(out,
			focusChainNode{drop: upstreams[0], rect: ui.Rect{X: 182, Y: 188, W: 112, H: 82}, role: "upstream"},
			focusChainNode{drop: focus, rect: ui.Rect{X: 306, Y: 188, W: 118, H: 82}, role: "focus"},
			rightNode,
		)
	}
	return out
}

func renderFocusRelayBadges(c *ui.Context, ctrl *Controller, th ThemeTokens, nodes []focusChainNode) {
	nodeMap := make(map[string]focusChainNode, len(nodes))
	for _, fn := range nodes {
		nodeMap[fn.drop.ID] = fn
	}
	for _, fn := range nodes {
		if fn.role != "relay" || fn.relayFromID == "" {
			continue
		}
		callerFn, ok := nodeMap[fn.relayFromID]
		if !ok {
			continue
		}
		lbl := strings.TrimSpace(fn.relayWhen)
		if lbl == "" {
			lbl = "条件接力"
		}
		active, _ := relayEdgeLiveState(ctrl, callerFn.drop.ID, fn.drop.ID)
		midX := (callerFn.rect.X + callerFn.rect.W + fn.rect.X) * 0.5
		topY := min(callerFn.rect.Y, fn.rect.Y) - 36
		if !fn.relayReturn {
			topY = min(callerFn.rect.Y, fn.rect.Y) - 30
		}

		tip := fmt.Sprintf("条件接力：触发「%s」时转交 %s", lbl, fn.drop.Title)
		if fn.relayReturn {
			tip += "，处理完成后自动回流续跑"
		}

		c.Key("focus-relay-badge:" + callerFn.drop.ID + "->" + fn.drop.ID)
		ui.Row(c).
			Absolute().
			Left(midX - 84).
			Top(topY).
			Width(168).
			Height(20).
			Justify(ui.Center).
			AlignItems(ui.Center).
			IgnoreInput(true).
			Children(func() {
				bg := ui.Hex("#0e1016")
				brd := ui.RGBA(255, 255, 255, 0.13)
				ink := th.TextSecondary
				if th.Name == ThemeModePlasma {
					brd = ui.RGBA(253, 224, 170, 0.24)
					ink = ui.Hex("#e7d3a8")
				}
				if active {
					bg = ui.Hex("#17130c")
					brd = th.AccentPillBorder
					ink = th.AccentPillInk
					if th.Name == ThemeModeMono {
						bg = ui.Hex("#16171f")
					}
				}
				pill := ui.Row(c).
					Height(20).
					Padding(0, 8).
					Radius(999).
					AlignItems(ui.Center).
					Gap(4).
					Tooltip(tip).
					Draw(func(p *ui.Painter, r ui.Rect) {
						paintV22ObsidianCard(p, r, 999, bg, brd, 2, 8, 0.36, 0.08)
					})
				pill.Children(func() {
					if fn.relayReturn {
						ui.Box(c).Size(10, 10).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
							paintWonderIcon(p, "refresh", r, ink)
						})
					}
					tEl := ui.Text(c, compactPreview(lbl, 8)).FontSize(9.8).FontWeight(600).TextColor(ink).SingleLine()
					applySmartMono(tEl, lbl)
				})
			})
	}
}

func paintFocusOpticalWires(p *ui.Painter, origin ui.Rect, ctrl *Controller, root, selected *drop.Drop, nodes []focusChainNode, inRect, outRect ui.Rect, pulseU float32, th ThemeTokens) {
	srcPt := ui.Point{X: origin.X + inRect.X + inRect.W, Y: origin.Y + inRect.Y + inRect.H*0.5}
	nodeMap := make(map[string]focusChainNode, len(nodes))
	for _, fn := range nodes {
		nodeMap[fn.drop.ID] = fn
	}

	hasSerialDownstreamInList := func(id string) bool {
		for _, fn := range nodes {
			for _, up := range fn.drop.After {
				if up == id {
					return true
				}
			}
		}
		return false
	}

	var rightColumnRects []ui.Rect
	for _, fn := range nodes {
		if fn.role == "downstream" || fn.role == "relay" {
			rightColumnRects = append(rightColumnRects, fn.rect)
		}
	}

	for _, fn := range nodes {
		nr := fn.rect
		nLeft := ui.Point{X: origin.X + nr.X, Y: origin.Y + nr.Y + nr.H*0.5}
		nRight := ui.Point{X: origin.X + nr.X + nr.W, Y: origin.Y + nr.Y + nr.H*0.5}

		col, w, wp, halo := overviewWireStyle(ctrl, fn.drop.ID, pulseU, th)
		if fn.role == "upstream" || fn.role == "sibling" || (fn.role == "focus" && len(root.After) == 0) {
			inDX := max(float32(6), (nLeft.X-srcPt.X)*0.45)
			paintSocketedOpticalWire(p, srcPt, ui.Point{X: srcPt.X + inDX, Y: srcPt.Y}, ui.Point{X: nLeft.X - inDX, Y: nLeft.Y}, nLeft, col, w, false, wp, halo)
		}

		// Solid serial `after:` conduits.
		for _, upID := range fn.drop.After {
			if upFn, ok := nodeMap[upID]; ok {
				upRight := ui.Point{X: origin.X + upFn.rect.X + upFn.rect.W, Y: origin.Y + upFn.rect.Y + upFn.rect.H*0.5}
				scCol, scW, scPulse, scHalo := overviewSerialWireStyle(ctrl, upID, fn.drop.ID, pulseU, th)
				sDX := max(float32(6), (nLeft.X-upRight.X)*0.45)
				paintSocketedOpticalWire(p, upRight, ui.Point{X: upRight.X + sDX, Y: upRight.Y}, ui.Point{X: nLeft.X - sDX, Y: nLeft.Y}, nLeft, scCol, scW, false, scPulse, scHalo)
			}
		}

		// Dashed conditional `relays:` conduit + optional overhead return loop bridge.
		if fn.role == "relay" && fn.relayFromID != "" {
			if callerFn, ok := nodeMap[fn.relayFromID]; ok {
				cRight := ui.Point{X: origin.X + callerFn.rect.X + callerFn.rect.W, Y: origin.Y + callerFn.rect.Y + callerFn.rect.H*0.5}
				active, returning := relayEdgeLiveState(ctrl, callerFn.drop.ID, fn.drop.ID)
				rCol := ui.RGBA(244, 244, 248, 0.22)
				if th.Name == ThemeModePlasma {
					rCol = ui.RGBA(253, 224, 170, 0.28)
				}
				rW := float32(1.25)
				fwdPulse := float32(-1)
				retPulse := float32(-1)
				rHalo := th.TraceActiveHalo
				if active {
					rCol = th.TraceActive
					rW = 1.5
					if returning {
						retPulse = pulseU
					} else {
						fwdPulse = pulseU
					}
				} else if selected != nil && selected.ID == fn.drop.ID {
					if th.Name == ThemeModePlasma {
						rCol = ui.RGBA(253, 224, 170, 0.44)
					} else {
						rCol = ui.RGBA(244, 244, 248, 0.34)
					}
				}
				rDX := max(float32(6), (nLeft.X-cRight.X)*0.45)
				paintSocketedOpticalWire(p, cRight, ui.Point{X: cRight.X + rDX, Y: cRight.Y}, ui.Point{X: nLeft.X - rDX, Y: nLeft.Y}, nLeft, rCol, rW, true, fwdPulse, rHalo)

				if fn.relayReturn {
					retStart := ui.Point{X: origin.X + nr.X + min(float32(42), nr.W*0.30), Y: origin.Y + nr.Y}
					retEnd := ui.Point{X: origin.X + callerFn.rect.X + callerFn.rect.W - min(float32(42), callerFn.rect.W*0.30), Y: origin.Y + callerFn.rect.Y}
					archCtrlY := min(retStart.Y, retEnd.Y) - 35
					paintSocketedOpticalWire(p, retStart, ui.Point{X: retStart.X, Y: archCtrlY}, ui.Point{X: retEnd.X, Y: archCtrlY}, retEnd, rCol.Alpha(0.86), 1.15, true, retPulse, rHalo)
				}
			}
		}

		// Output conduit into Right Output Panel (`outRect`):
		// - Terminal right-column nodes (or single node) connect straight across into outRect.
		// - When `root` has a right-column companion (e.g. conditional relay) and `root` is selected/inspected,
		//   route its main output trace cleanly underneath the right-column card so zero wires cross behind card text.
		isSelected := selected != nil && fn.drop.ID == selected.ID
		if len(rightColumnRects) == 0 {
			outPt := ui.Point{X: origin.X + outRect.X, Y: nRight.Y}
			outPulse := wp
			if outPulse >= 0 {
				outPulse = float32(math.Mod(float64(outPulse)+0.5, 1.0))
			}
			oDX := max(float32(6), (outPt.X-nRight.X)*0.45)
			paintSocketedOpticalWire(p, nRight, ui.Point{X: nRight.X + oDX, Y: nRight.Y}, ui.Point{X: outPt.X - oDX, Y: outPt.Y}, outPt, col, w, false, outPulse, halo)
		} else if fn.role == "downstream" || (fn.role == "relay" && (isSelected || fn.drop.ID == ctrl.SelectedID || (ctrl.NodeStates[fn.drop.ID] != nil && ctrl.NodeStates[fn.drop.ID].Status == runner.StatusRunning))) {
			outPt := ui.Point{X: origin.X + outRect.X, Y: nRight.Y}
			outPulse := wp
			if outPulse >= 0 {
				outPulse = float32(math.Mod(float64(outPulse)+0.5, 1.0))
			}
			isDashedOut := fn.role == "relay" && !isSelected
			oDX := max(float32(5), (outPt.X-nRight.X)*0.45)
			paintSocketedOpticalWire(p, nRight, ui.Point{X: nRight.X + oDX, Y: nRight.Y}, ui.Point{X: outPt.X - oDX, Y: outPt.Y}, outPt, col, w, isDashedOut, outPulse, halo)
		} else if fn.role == "focus" && !hasSerialDownstreamInList(fn.drop.ID) && isSelected {
			maxRightBot := nr.Y + nr.H
			for _, rr := range rightColumnRects {
				if rr.Y+rr.H > maxRightBot {
					maxRightBot = rr.Y + rr.H
				}
			}
			bypassY := origin.Y + min(outRect.Y+outRect.H-26, maxRightBot+28)
			pStart := ui.Point{X: nRight.X, Y: origin.Y + nr.Y + nr.H - 18}
			outPt := ui.Point{X: origin.X + outRect.X, Y: bypassY - 4}
			outPulse := wp
			if outPulse >= 0 {
				outPulse = float32(math.Mod(float64(outPulse)+0.5, 1.0))
			}
			paintSocketedOpticalWire(p, pStart, ui.Point{X: pStart.X + 34, Y: bypassY + 6}, ui.Point{X: outPt.X - 42, Y: bypassY + 6}, outPt, col, w, false, outPulse, halo)
		}
	}
}

func renderFocusInputColumn(c *ui.Context, ctrl *Controller, th ThemeTokens, focus *drop.Drop, rect ui.Rect, now time.Time, tSec float32) {
	st := ctrl.LastRunSnapshot(focus.ID)
	active := st != nil && (st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting)

	c.Key("focus-input-col")
	pad := float32(14)
	gap := float32(5)
	if rect.H <= 220 {
		pad = 10
		gap = 4
	}
	col := ui.Column(c).
		Absolute().
		Left(rect.X).
		Top(rect.Y).
		Size(rect.W, rect.H).
		Radius(20).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Padding(pad).
		Gap(gap).
		Cursor(ui.CursorPointer).
		Label("输入原点返回全览").
		Tooltip("点击返回 Zoom 全览")

	dragOver := col.FileDragOver()
	if dropped := col.DroppedFiles(); len(dropped) > 0 {
		ctrl.HandleDropOnChip(focus.ID, dropped, "", "drop", now)
	}
	col.Draw(func(p *ui.Painter, r ui.Rect) {
		brd := ui.RGBA(255, 255, 255, 0.085)
		if dragOver {
			brd = th.AccentPillBorder
		} else if col.Hovered() {
			brd = ui.RGBA(255, 255, 255, 0.16)
		}
		paintV22ObsidianCard(p, r, 20, ui.Hex("#101116"), brd, 20, 46, 0.48, 0.11)
		if ctrl.CmdVFX.Kind == "focus-node" && ctrl.CmdVFX.DropID == focus.ID && !ctrl.CmdVFX.StartedAt.IsZero() {
			if age := now.Sub(ctrl.CmdVFX.StartedAt).Seconds(); age >= 0 && age < 0.44 {
				u := float32(age / 0.44)
				ease := 1 - (1-u)*(1-u)*(1-u)
				in := -4.0*(1-ease) + 1.5*ease
				ring := ui.Rect{X: r.X + in, Y: r.Y + in, W: r.W - in*2, H: r.H - in*2}
				col := ui.RGBA(244, 246, 255, (1-u)*0.90)
				if th.Name == ThemeModePlasma {
					col = ui.RGBA(253, 224, 170, (1-u)*0.94)
				}
				p.Stroke(ring, col, max(6, 20-in), 1.6*(1-u*0.4))
			}
		}
	})

	colPtrX, colPtrY, colOver := col.PointerPosition()
	var pillClicked bool
	col.Children(func() {
		orbBox := ui.Box(c).Size(44, 44)
		ox, oy, oOver := orbBox.PointerPosition()
		orbBox.Draw(func(p *ui.Painter, r ui.Rect) {
			hasP := colOver || oOver
			px, py := r.X+ox, r.Y+oy
			if !oOver && colOver {
				px = r.X + r.W*0.5 + (colPtrX - rect.W*0.5)
				py = r.Y + r.H*0.5 + (colPtrY - 56.0)
			}
			paintSolvingOrbInteractive(p, r.X+r.W*0.5, r.Y+r.H*0.5, 44, orbPhaseForCtrl(ctrl), active, hasP, px, py, th)
		})

		title := "当前输入"
		switch {
		case focus.IsWorkflow():
			title = "Workflow 输入"
		case focus.Task && !focus.Match.HasRules():
			title = "直跑任务"
		}
		ui.Text(c, title).FontSize(12.8).FontWeight(640).TextColor(th.TextPrimary).SingleLine()
		ui.Text(c, "点击此处返回全览").FontSize(10.0).TextColor(ui.Hex("#8c8e9b")).SingleLine()

		srcLabel := focus.MatchBadge()
		hist := ctrl.NodeHistoryFor(focus.ID)
		histIdx := 0
		if ctrl.NodeHistoryIdx != nil {
			histIdx = ctrl.NodeHistoryIdx[focus.ID]
		}
		if histIdx > 0 && histIdx < len(hist) {
			rec := hist[histIdx]
			if rec.InputFile != "" {
				srcLabel = filepath.Base(rec.InputFile)
			} else if rec.InputSummary != "" {
				srcLabel = rec.InputSummary
			}
		} else if ctrl.ActivePlan != nil && ctrl.ActivePlan.Input.Summary != "" {
			srcLabel = ctrl.ActivePlan.Input.Summary
		} else if ctrl.StagedInput != nil && ctrl.StagedInput.Summary != "" {
			srcLabel = ctrl.StagedInput.Summary
		} else if len(focus.Params) > 0 {
			srcLabel = focus.Params[0].Key + ": " + ctrl.ParamValue(focus, focus.Params[0])
		}
		ui.Box(c).
			Margin(4, 0, 0, 0).
			Padding(3, 10).
			Radius(999).
			Background(th.AccentPillBg).
			Border(0.8, th.AccentPillBorder).
			Children(func() {
				sEl := ui.Text(c, compactPreview(srcLabel, 16)).FontSize(10.4).FontWeight(560).TextColor(th.AccentPillInk).SingleLine()
				applySmartMono(sEl, srcLabel)
			})

		ui.Row(c).Gap(5).Margin(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			if renderCoreMiniPill(c, "focus-clip", "clipboard", "剪贴板", "投喂剪贴板", th) {
				pillClicked = true
				if ctrl.Callbacks.OnFeedClipboard != nil {
					ctrl.Callbacks.OnFeedClipboard()
				} else {
					ctrl.HandleDropOnChip(focus.ID, ctrl.ClipboardFiles, ctrl.Clipboard, "clipboard", now)
				}
			}
			if renderCoreMiniPill(c, "focus-snip", "crop", "截屏", "框选截屏投喂", th) {
				pillClicked = true
				if ctrl.Callbacks.OnSnipScreen != nil {
					ctrl.Callbacks.OnSnipScreen()
				}
			}
		})
	})

	if col.Clicked() && !pillClicked {
		ctrl.ReturnToOverview()
	}
}

func renderFocusChainCard(c *ui.Context, ctrl *Controller, th ThemeTokens, fn focusChainNode, selected bool, now time.Time, tSec float32) {
	d := fn.drop
	rect := fn.rect
	st := ctrl.NodeStates[d.ID]
	snap := ctrl.LastRunSnapshot(d.ID)
	hhmm := ctrl.LastCompletedHHMM(d.ID)
	isRunning := st != nil && st.Status == runner.StatusRunning
	isDone := (st != nil && st.Status == runner.StatusPass) || (st == nil && snap != nil && snap.Status == runner.StatusPass)
	isWarn := (st != nil && st.Status == runner.StatusWarn) || (st == nil && snap != nil && snap.Status == runner.StatusWarn)
	isFail := (st != nil && st.Status == runner.StatusFail) || (st == nil && snap != nil && snap.Status == runner.StatusFail)

	relayActive := false
	if fn.role == "relay" && fn.relayFromID != "" {
		relayActive, _ = relayEdgeLiveState(ctrl, fn.relayFromID, d.ID)
	}

	c.Key("focus-node:" + d.ID)
	card := ui.Box(c).
		Absolute().
		Left(rect.X).
		Top(rect.Y).
		Size(rect.W, rect.H).
		Radius(14).
		Clip().
		Cursor(ui.CursorPointer).
		Label("聚焦节点:" + d.ID)
	if fn.role == "relay" && !selected && !isRunning && !relayActive && !card.Hovered() {
		card = card.Opacity(0.86)
	}

	if dropped := card.DroppedFiles(); len(dropped) > 0 {
		ctrl.HandleDropOnChip(d.ID, dropped, "", "drop", now)
	}

	card.Draw(func(p *ui.Painter, r ui.Rect) {
		if isRunning {
			p.Fill(r, th.CardRunInnerBg, 14)
			paintRunningGlowBorder(p, r, 14, tSec, th)
			return
		}
		bg := th.CardBg
		brd := th.CardBorder
		if isDone {
			bg = th.CardDoneBg
			brd = th.CardDoneBorder
		} else if isWarn {
			bg = ui.RGBA(245, 158, 11, 0.08)
			brd = ui.RGBA(245, 158, 11, 0.34)
		} else if isFail {
			bg = th.FailBg
			brd = th.FailBorder
		}
		if selected {
			brd = ui.RGBA(255, 255, 255, 0.28)
			if th.Name == ThemeModePlasma && !isDone {
				brd = th.AccentPillBorder
			}
		} else if card.Hovered() {
			brd = ui.RGBA(255, 255, 255, 0.22)
		}
		paintV22ObsidianCard(p, r, 14, bg, brd, 14, 34, 0.38, 0.085)
	})

	var runBtnClicked bool
	padH := float32(13)
	if rect.W <= 170 {
		padH = 11
	}
	card.Children(func() {
		ui.Column(c).Size(rect.W, rect.H).Padding(11, padH).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				if isRunning {
					ui.Box(c).Size(18, 18).Draw(func(p *ui.Painter, r ui.Rect) {
						paintSolvingOrb(p, r.X+r.W*0.5, r.Y+r.H*0.5, 18, orbPhaseForCtrl(ctrl), true, th)
					})
				} else {
					dotCol := ui.Hex("#525461")
					if isDone {
						dotCol = ui.Hex("#34d399")
					} else if isWarn {
						dotCol = ui.Hex("#fbbf24")
					} else if isFail {
						dotCol = ui.Hex("#fb7185")
					}
					ui.Box(c).Size(6, 6).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Fill(r, dotCol, 3)
					})
				}
				if fn.role == "downstream" {
					ui.Box(c).Size(11, 11).Draw(func(p *ui.Painter, r ui.Rect) {
						paintWonderIcon(p, "serial", r, th.TextMuted)
					})
				}
				ui.Text(c, d.Title).FontSize(12.0).FontWeight(600).TextColor(th.TextPrimary).Grow(1).SingleLine()
				tagTxt, tagCol := overviewNodeTopTag(d, st, snap, hhmm, isRunning, st != nil && st.Status == runner.StatusWaiting, isDone, isWarn, isFail, d.IsEnabled(), th)
				tEl := ui.Text(c, tagTxt).FontSize(10.0).FontWeight(600).TextColor(tagCol).SingleLine()
				applySmartMono(tEl, tagTxt)
			})

			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				leftMeta := overviewNodeLeftMeta(ctrl, d)
				lEl := ui.Text(c, leftMeta).FontSize(10.0).TextColor(ui.Hex("#767885")).Grow(1).SingleLine()
				applySmartMono(lEl, leftMeta)
				rightCol := ui.Hex("#767885")
				if isRunning || (st != nil && st.Status == runner.StatusWaiting) {
					rightCol = th.RunTagInk
				}
				rightMeta := overviewNodeRightMeta(d, st, snap, hhmm)
				if rightMeta != "" && rightMeta != "—" {
					rEl := ui.Text(c, rightMeta).FontSize(9.8).TextColor(rightCol).SingleLine()
					applySmartMono(rEl, rightMeta)
				}
				if d.IsEnabled() {
					if isRunning {
						if renderNodeQuickRunCircle(c, "focus-card-stop:"+d.ID, true, "节点停止:"+d.ID, "停止 "+d.Title, th) {
							runBtnClicked = true
							ctrl.CancelDropRun(d.ID, now)
						}
					} else {
						if renderNodeQuickRunCircle(c, "focus-card-run:"+d.ID, false, "节点启动:"+d.ID, "启动 "+d.Title, th) {
							runBtnClicked = true
							ctrl.RunChipManual(d.ID, now)
						}
					}
				}
			})

			if isRunning {
				lit := int(math.Mod(float64(tSec)*3.2, 10)) + 1
				ui.Row(c).Gap(3).Margin(2, 0, 0, 0).Children(func() {
					for i := 0; i < 10; i++ {
						segCol := ui.RGBA(255, 255, 255, 0.09)
						if i < lit {
							segCol = th.BarOnBg
						}
						ui.Box(c).Grow(1).Height(2.2).Radius(1.5).Background(segCol)
					}
				})
			}
		})
	})

	if card.Clicked() && !runBtnClicked {
		ctrl.SelectFocusChainNode(d.ID)
	}
	attachDropTooltip(c, card, ctrl, d, false)
}

func renderNodeHistoryStepper(c *ui.Context, ctrl *Controller, dropID string, hist []runner.RunHistoryRecord, histIdx int, hhmm string, th ThemeTokens) {
	if hhmm == "" {
		hhmm = "--:--"
	}
	total := len(hist)
	chronNum := total - histIdx
	if chronNum < 1 {
		chronNum = 1
	}
	ui.Row(c).
		Height(24).
		Padding(0, 3).
		Radius(999).
		Background(ui.RGBA(255, 255, 255, 0.045)).
		Border(0.8, ui.RGBA(255, 255, 255, 0.10)).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			// Chronological direction: left (‹) goes earlier in time (9/9 -> 8/9), right (›) goes newer (8/9 -> 9/9).
			canOlder := histIdx+1 < total
			canNewer := histIdx > 0

			c.Key("node-hist-older:" + dropID)
			olderBtn := ui.Box(c).
				Size(19, 20).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("更早一条历史")
			olderBtn.Draw(func(p *ui.Painter, r ui.Rect) {
				col := th.TextSecondary
				if !canOlder {
					col = ui.RGBA(255, 255, 255, 0.20)
				}
				paintWonderIcon(p, "chev-l", ui.Rect{X: r.X + 4, Y: r.Y + 4.5, W: 11, H: 11}, col)
			})
			if olderBtn.Clicked() && canOlder {
				ctrl.StepNodeHistory(dropID, 1)
			}

			c.Key("node-hist-toggle:" + dropID)
			midBtn := ui.Box(c).
				Height(20).
				Padding(0, 6).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("选择历史记录").
				Children(func() {
					txt := fmt.Sprintf("%s · %d/%d ▾", hhmm, chronNum, total)
					col := ui.Hex("#cfd2dc")
					if histIdx > 0 {
						col = ui.Hex("#FCD34D")
					}
					tEl := ui.Text(c, txt).FontSize(10.0).FontWeight(550).TextColor(col).SingleLine()
					applySmartMono(tEl, txt)
				})
			if midBtn.Clicked() {
				ctrl.NodeHistoryMenuOpen = !ctrl.NodeHistoryMenuOpen
				ctrl.emitChange()
			}

			c.Key("node-hist-newer:" + dropID)
			newerBtn := ui.Box(c).
				Size(19, 20).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("更新一条历史")
			newerBtn.Draw(func(p *ui.Painter, r ui.Rect) {
				col := th.TextSecondary
				if !canNewer {
					col = ui.RGBA(255, 255, 255, 0.20)
				}
				paintWonderIcon(p, "chev-r", ui.Rect{X: r.X + 4, Y: r.Y + 4.5, W: 11, H: 11}, col)
			})
			if newerBtn.Clicked() && canNewer {
				ctrl.StepNodeHistory(dropID, -1)
			}
		})
}

func renderNodeHistoryMenu(c *ui.Context, ctrl *Controller, dropID string, hist []runner.RunHistoryRecord, curIdx int, innerW float32, th ThemeTokens) {
	limit := len(hist)
	if limit > 8 {
		limit = 8
	}
	menuH := float32(limit)*28 + 8
	if menuH > 100 {
		menuH = 100
	}
	ui.Box(c).
		Width(innerW).
		Height(menuH).
		Padding(4, 4).
		Radius(10).
		Background(ui.Hex("#14151c")).
		Border(0.8, ui.RGBA(255, 255, 255, 0.12)).
		Children(func() {
			ui.Scroll(c).Size(innerW-8, menuH-8).Children(func() {
				ui.Column(c).Width(innerW - 8).Gap(3).Children(func() {
					total := len(hist)
					for i := 0; i < limit; i++ {
						idx := i
						rec := hist[idx]
						chronNum := total - idx
						c.Key(fmt.Sprintf("node-hist-opt:%s:%d", dropID, idx))
						active := idx == curIdx
						bg := ui.Transparent
						if active {
							bg = ui.RGBA(255, 255, 255, 0.08)
						}
						hhmm := "--:--"
						if !rec.Time.IsZero() {
							hhmm = rec.Time.Format("15:04")
						}
						dotCol := colTracePass
						if !rec.Passed || rec.Status == "fail" {
							dotCol = colTraceFail
						} else if rec.Status == "warn" {
							dotCol = colTraceRun
						}
						row := ui.Row(c).
							Width(innerW-8).
							Height(24).
							Padding(0, 7).
							Radius(7).
							Background(bg).
							AlignItems(ui.Center).
							Gap(6).
							Cursor(ui.CursorPointer).
							Label(fmt.Sprintf("节点历史项:%d", chronNum)).
							Children(func() {
								ui.Box(c).Size(5, 5).Draw(func(p *ui.Painter, r ui.Rect) {
									p.Fill(r, dotCol, 2.5)
								})
								numLbl := fmt.Sprintf("#%d", chronNum)
								if idx == 0 {
									numLbl += " 最新"
								}
								ui.Text(c, numLbl).FontSize(9.8).FontWeight(580).TextColor(th.TextPrimary).SingleLine()
								ui.Text(c, hhmm).Font(fontCodeMono).FontSize(9.6).TextColor(th.TextMuted).SingleLine()
								msg := rec.Headline
								if rec.InputSummary != "" {
									msg = rec.InputSummary + " · " + msg
								}
								ui.Text(c, compactPreview(msg, 30)).FontSize(10.0).TextColor(th.TextSecondary).Grow(1).SingleLine()
							})
						if row.Clicked() {
							ctrl.SetNodeHistoryIndex(dropID, idx)
						}
					}
				})
			})
		})
}

func orbPhaseForCtrl(ctrl *Controller) float32 {
	if ctrl == nil || ctrl.ReducedMotion {
		return 0
	}
	return float32(ctrl.OrbPhase)
}

func renderFocusOutputPanel(c *ui.Context, ctrl *Controller, th ThemeTokens, d *drop.Drop, rect ui.Rect, now time.Time, tSec float32) {
	snap := ctrl.LastRunSnapshot(d.ID)
	isRunning := snap != nil && (snap.Status == runner.StatusRunning || snap.Status == runner.StatusWaiting)

	c.Key("focus-output-panel")
	panel := ui.Box(c).
		Absolute().
		Left(rect.X).
		Top(rect.Y).
		Size(rect.W, rect.H).
		Radius(18).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if isRunning {
				p.Shadow(r, 18, 0, 24, 56, 0, ui.RGBA(0, 0, 0, 0.52))
				p.Fill(r, th.OutRunBg, 18)
				paintRunningGlowBorder(p, r, 18, tSec, th)
				return
			}
			paintV22ObsidianCard(p, r, 18, ui.Hex("#101116"), ui.RGBA(255, 255, 255, 0.095), 24, 56, 0.52, 0.11)
		})

	innerW := rect.W - 30
	panel.Children(func() {
		ui.Column(c).
			Size(rect.W, rect.H).
			Radius(18).
			Clip().
			Padding(13, 15, 12, 15).
			Gap(8).
			Children(func() {
				// State 1: Running / Waiting (Single / Serial / Multi-Agent Workflow)
				if isRunning {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, d.Title).FontSize(13.0).FontWeight(700).TextColor(th.TextPrimary).Grow(1).SingleLine()
						meta := formatElapsed(snap.Elapsed)
						metaCol := ui.Hex("#8c8e99")
						if len(snap.SubAgents) > 0 {
							meta = fmt.Sprintf("%d 并发 · %s", len(snap.SubAgents), formatElapsed(snap.Elapsed))
							metaCol = th.RunTagInk
						}
						mEl := ui.Text(c, meta).FontSize(11.0).FontWeight(600).TextColor(metaCol).SingleLine()
						applySmartMono(mEl, meta)
					})

					if len(snap.SubAgents) == 0 {
						statusTxt := "执行中"
						if snap.Status == runner.StatusWaiting {
							statusTxt = "等待前置节点完成…"
						} else if len(snap.Steps) > 0 {
							statusTxt = "执行中 · " + compactPreview(snap.Steps[len(snap.Steps)-1].Text, 22)
						}
						sessTxt := "临时会话"
						if d.Session == drop.SessionContinue || d.Session == drop.SessionKeep {
							sessTxt = "持久会话"
						}
						ui.Row(c).
							Width(innerW).
							Padding(7, 10).
							Radius(10).
							Background(th.AccentPillBg).
							Border(0.8, th.AccentPillBorder).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Children(func() {
								ui.Text(c, statusTxt).FontSize(11.0).FontWeight(600).TextColor(th.AccentPillInk).SingleLine()
								ui.Text(c, sessTxt).FontSize(10.2).TextColor(ui.Hex("#8c8e99")).SingleLine()
							})
					}

					scrollH := rect.H - 134
					if len(snap.SubAgents) == 0 {
						scrollH -= 36
					}
					if ctrl.LastDispatch != nil && ctrl.ActivePlan != nil && ctrl.ActivePlan.ID == ctrl.LastDispatch.PlanID {
						scrollH -= 36
					}
					if scrollH < 120 {
						scrollH = 120
					}
					ui.Scroll(c).Size(innerW, scrollH).Children(func() {
						ui.Column(c).Width(innerW).Gap(6).Children(func() {
							for _, sa := range snap.SubAgents {
								sub := sa
								c.Key("focus-sub:" + sub.ID)
								sBadge := formatElapsed(sub.Elapsed)
								sCol := th.RunTagInk
								dot := "◌"
								switch sub.Status {
								case runner.StatusPass:
									sBadge = "完成 " + formatElapsed(sub.Elapsed)
									sCol = ui.Hex("#6ee7b7")
									dot = "●"
								case runner.StatusFail:
									sBadge = "FAIL"
									sCol = th.FailText
									dot = "✗"
								default:
									sBadge = "分析中…"
								}
								ui.Row(c).
									Width(innerW).
									Padding(7, 10).
									Radius(10).
									Background(ui.RGBA(255, 255, 255, 0.035)).
									Border(0.7, ui.RGBA(255, 255, 255, 0.075)).
									AlignItems(ui.Center).
									Gap(6).
									Children(func() {
										ui.Text(c, dot).Font(fontCodeMono).FontSize(10.5).TextColor(sCol)
										ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
											paintAgentIcon(p, r, sub.Engine)
										})
										ui.Text(c, fmt.Sprintf("%s · %s", sub.Role, AgentDisplayName(sub.Engine))).FontSize(10.8).FontWeight(550).TextColor(th.TextPrimary).Grow(1).SingleLine()
										bEl := ui.Text(c, sBadge).FontSize(10.4).FontWeight(600).TextColor(sCol).SingleLine()
										applySmartMono(bEl, sBadge)
									})
							}

							for i, item := range compactStepEvents(snap.Steps) {
								c.Key(fmt.Sprintf("focus-step:%s:%d", d.ID, i))
								renderCompactedStepRow(c, item, innerW, th)
							}
							if snap.RawTail != "" && !isRawStreamJSON(snap.RawTail) {
								ui.Box(c).
									Width(innerW).
									Padding(8, 10).
									Radius(10).
									Background(ui.RGBA(255, 255, 255, 0.028)).
									Children(func() {
										ui.Text(c, compactPreview(snap.RawTail, 110)).FontSize(10.8).TextColor(ui.Hex("#a8aab6"))
									})
							}
							if len(snap.Steps) == 0 && len(snap.SubAgents) == 0 && snap.RawTail == "" {
								ui.Text(c, "后台静默执行中，完成后日志自动留存本地").FontSize(11.2).TextColor(th.TextMuted)
							}
							if snap.Result != nil {
								for _, fp := range snap.Result.OutputFiles {
									renderFocusArtifactChip(c, ctrl, fp, th)
								}
							}
						})
					})

					ui.Spacer(c)

					if ctrl.LastDispatch != nil && ctrl.ActivePlan != nil && ctrl.ActivePlan.ID == ctrl.LastDispatch.PlanID {
						renderV21PostAutoRerouteStrip(c, ctrl, th, innerW, now)
					}

					stopLabel := "停止运行"
					if len(snap.SubAgents) > 0 {
						stopLabel = "停止全部"
					}
					ui.Row(c).
						Width(innerW).
						Padding(8, 0, 0, 0).
						BorderWidth(0.8, 0, 0, 0).
						BorderColor(ui.RGBA(255, 255, 255, 0.065)).
						AlignItems(ui.Center).
						Gap(6).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
								if d.FilePath != "" {
									renderCardGhostIconBtn(c, "run-edit-md:"+d.ID, "file", "打开 DROP.md", th, func() {
										if ctrl.Callbacks.OnOpenPath != nil {
											ctrl.Callbacks.OnOpenPath(d.FilePath)
										} else {
											ctrl.OpenEditNode(d.ID)
										}
									})
								}
								renderCardGhostIconBtn(c, "run-edit-node:"+d.ID, "adjust", "调整节点", th, func() {
									ctrl.OpenEditNode(d.ID)
								})
							})

							ui.Spacer(c)

							renderV21StyledBtn(c, "act-cancel-plan:"+d.ID, "stop", stopLabel, "停止运行", v21BtnStyle{
								height: 28, padH: 12, radius: 8, iconSize: 11, fontSize: 11.0, fontWeight: 620,
								bg: th.FailBg, brd: th.FailBorder, txtCol: th.FailText,
							}, func() {
								ctrl.CancelDropRun(d.ID, now)
							})
						})
					return
				}

				// State 2: Idle with History (Latest or Historical Record Stepper)
				viewRes, viewLogPath, viewHHMM, hist, histIdx, _ := ctrl.ActiveFocusRecord(d.ID)
				if viewRes != nil {
					res := viewRes
					var snapCtx *NodeLiveState
					if histIdx == 0 {
						snapCtx = snap
					}
					cardData := ProjectDropResultToCard(d, res, snapCtx, viewLogPath, viewHHMM)
					liveParams, liveText, liveFiles := ctrl.FocusLiveContext(d)
					ctrl.ApplyLiveOverlay(d, &cardData, FocusScopeKey(d.ID), histIdx > 0, liveParams, liveText, liveFiles)
					if histIdx == 0 && strings.TrimSpace(cardData.UpdatedHHMM) != "" {
						viewHHMM = cardData.UpdatedHHMM
					}

					verdictTxt := "PASS"
					verdictBg := ui.RGBA(16, 185, 129, 0.12)
					verdictBrd := ui.RGBA(52, 211, 153, 0.32)
					verdictInk := ui.Hex("#6ee7b7")
					if !res.Passed || res.Status == "fail" {
						verdictTxt = "FAIL"
						verdictBg = th.FailBg
						verdictBrd = th.FailBorder
						verdictInk = th.FailText
					} else if res.Status == "warn" {
						verdictTxt = "WARN"
						verdictBg = th.AccentPillBg
						verdictBrd = th.AccentPillBorder
						verdictInk = th.AccentPillInk
					}
					if m := strings.TrimSpace(cardData.Metric); m != "" {
						verdictTxt = compactPreview(m, 14)
					} else if res.Metric != "" {
						verdictTxt = compactPreview(res.Metric, 14)
					}

					// Clean Top Bar: Chronological stepper left (no duplicated title in default 3-col mode) + Status & Expand right.
					ui.Row(c).Width(innerW).AlignItems(ui.Center).Gap(7).Children(func() {
						if ctrl.FocusCardExpanded {
							ui.Text(c, d.Title).FontSize(13.5).FontWeight(700).TextColor(th.TextPrimary).SingleLine()
						}
						if len(hist) > 0 {
							renderNodeHistoryStepper(c, ctrl, d.ID, hist, histIdx, viewHHMM, th)
						} else if !ctrl.FocusCardExpanded {
							ui.Text(c, "最新结果").FontSize(10.6).TextColor(th.TextMuted).SingleLine()
						}
						ui.Spacer(c)
						ui.Box(c).
							Height(22).
							Padding(0, 9).
							Radius(999).
							Background(verdictBg).
							Border(0.8, verdictBrd).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Children(func() {
								vEl := ui.Text(c, verdictTxt).FontSize(10.2).FontWeight(650).TextColor(verdictInk).SingleLine()
								applySmartMono(vEl, verdictTxt)
							})

						expIcon := "expand-h"
						expTip := "全宽展开查看"
						if ctrl.FocusCardExpanded {
							expIcon = "collapse-h"
							expTip = "收起回三栏 (Esc)"
						}
						c.Key("focus-expand-toggle:" + d.ID)
						expBtn := ui.Box(c).
							Size(24, 24).
							Radius(7).
							Background(ui.RGBA(255, 255, 255, 0.045)).
							Border(0.7, ui.RGBA(255, 255, 255, 0.095)).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label(expTip).
							Tooltip(expTip)
						applyHoverLift(expBtn, 7, false).Draw(func(p *ui.Painter, r ui.Rect) {
							paintWonderIcon(p, expIcon, ui.Rect{X: r.X + 5.5, Y: r.Y + 5.5, W: 13, H: 13}, th.TextSecondary)
						})
						if expBtn.Clicked() {
							ctrl.ToggleFocusCardExpanded()
						}
					})

					if ctrl.NodeHistoryMenuOpen && len(hist) > 0 {
						renderNodeHistoryMenu(c, ctrl, d.ID, hist, histIdx, innerW, th)
					}

					if histIdx > 0 {
						ui.Row(c).
							Width(innerW).
							Padding(5, 9).
							Radius(9).
							Background(ui.RGBA(245, 158, 11, 0.11)).
							Border(0.8, ui.RGBA(245, 158, 11, 0.28)).
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Children(func() {
								lbl := "正在查看历史记录"
								if viewHHMM != "" {
									lbl += " · " + viewHHMM
								}
								ui.Text(c, lbl).FontSize(10.6).FontWeight(600).TextColor(ui.Hex("#FCD34D")).SingleLine()
								c.Key("hist-back-latest:" + d.ID)
								backBtn := ui.Box(c).
									Padding(2, 8).
									Radius(7).
									Background(ui.RGBA(245, 158, 11, 0.18)).
									Cursor(ui.CursorPointer).
									Label("回最新记录").
									Children(func() {
										ui.Text(c, "回最新").FontSize(10.0).FontWeight(650).TextColor(ui.Hex("#FEF3C7")).SingleLine()
									})
								if backBtn.Clicked() {
									ctrl.SetNodeHistoryIndex(d.ID, 0)
								}
							})
					}

					tier := TierStandard
					if ctrl.FocusCardExpanded {
						tier = TierWide
					}
					bodyH := rect.H - 114
					if histIdx > 0 {
						bodyH -= 42
					}
					if ctrl.NodeHistoryMenuOpen {
						bodyH -= 116
					}
					if ctrl.LastDispatch != nil && snap != nil && snap.PlanID != "" && snap.PlanID == ctrl.LastDispatch.PlanID && histIdx == 0 {
						bodyH -= 46
					}
					if len(d.Params) > 0 {
						pH := estimateParamChipsHeight(d.Params, innerW)
						if pH > 58 {
							pH = 58
						}
						bodyH -= pH + 8
					}
					if bodyH < 100 {
						bodyH = 100
					}

					RenderResultCardBody(c, ctrl, cardData, th, ResultCardViewOpts{
						Host:      "board",
						ScopeKey:  "focus:" + d.ID,
						Tier:      tier,
						ActiveTab: ctrl.FocusCardTabFor(d.ID),
						OnTabChange: func(t string) {
							ctrl.SetFocusCardTab(d.ID, t)
						},
						Width:      innerW,
						MaxBodyH:   bodyH,
						ReadOnly:   histIdx > 0,
						AllowSplit: true,
						Now:        now,
					})
					if len(d.Params) > 0 {
						renderV21ParamChips(c, ctrl, d, innerW, th)
					}

					ui.Spacer(c)

					if ctrl.LastDispatch != nil && snap != nil && snap.PlanID != "" && snap.PlanID == ctrl.LastDispatch.PlanID && histIdx == 0 {
						renderV21PostAutoRerouteStrip(c, ctrl, th, innerW, now)
					}

					// V22 Quiet Ghost Footer (.out-foot-bar): top hairline divider + borderless ghost tools + compact 28px actions.
					ui.Row(c).
						Width(innerW).
						Padding(8, 0, 0, 0).
						BorderWidth(0.8, 0, 0, 0).
						BorderColor(ui.RGBA(255, 255, 255, 0.065)).
						AlignItems(ui.Center).
						Gap(6).
						Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
								renderCardGhostIconBtn(c, "act-copy:"+d.ID, "copy", "复制完整结果", th, func() {
									txt := res.Content
									if txt == "" {
										txt = res.Headline
									}
									if ctrl.Callbacks.OnCopy != nil {
										ctrl.Callbacks.OnCopy(txt)
									}
									ctrl.ShowToast("已复制完整结果", now)
								})
								if viewLogPath != "" {
									renderCardGhostIconBtn(c, "act-log:"+d.ID, "log", "查看本地日志", th, func() {
										if ctrl.Callbacks.OnOpenPath != nil {
											ctrl.Callbacks.OnOpenPath(viewLogPath)
										}
									})
								}
								if ctrl.Callbacks.OnHandoff != nil {
									termTip := "终端查看"
									if !res.Passed || res.Status == "warn" {
										termTip = "终端接管"
									}
									renderCardGhostIconBtn(c, "act-handoff:"+d.ID, "terminal", termTip, th, func() {
										ctrl.Callbacks.OnHandoff(d, viewLogPath)
									})
								}
								renderCardGhostIconBtn(c, "act-edit:"+d.ID, "adjust", "调整节点", th, func() {
									ctrl.OpenEditNode(d.ID)
								})
							})

							ui.Spacer(c)

							renderV21StyledBtn(c, "act-rerun:"+d.ID, "play", "启动", "重新运行", v21BtnStyle{
								height: 28, padH: 10, radius: 8, iconSize: 12, fontSize: 11.0, fontWeight: 560,
								bg: ui.Hex("#17181f"), brd: ui.RGBA(255, 255, 255, 0.10), txtCol: th.TextPrimary,
							}, func() {
								ctrl.RunChipManual(d.ID, now)
							})

							c.Key("act-pin:" + d.ID)
							pinBtn := ui.Row(c).
								Height(28).
								Padding(0, 12).
								Radius(8).
								Background(th.TextPrimary).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Gap(5).
								Cursor(ui.CursorPointer).
								Label("钉到桌面")
							applyHoverLift(pinBtn, 8, true).Children(func() {
								ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
									paintWonderIcon(p, "pin", r, th.InkDark)
								})
								ui.Text(c, "钉到桌面").FontSize(11.0).FontWeight(650).TextColor(th.InkDark).SingleLine()
							})
							if pinBtn.Clicked() {
								ctrl.PinResult(d.ID, now)
							}
						})
					return
				}

				// State 3: Never Run -> if live_blocks populated, render ResultCard directly; otherwise render config KV.
				if d.HasLiveBlocks() {
					liveParams, liveText, liveFiles := ctrl.FocusLiveContext(d)
					liveData := ResultCardData{
						ID:          "live:" + d.ID,
						DropID:      d.ID,
						Title:       d.Title,
						Archetype:   d.EffectiveCard(),
						Status:      "pass",
						Passed:      true,
						PeekBlocks:  d.Sticky.EffectivePeekBlocks(),
						UpdatedHHMM: "",
					}
					ctrl.ApplyLiveOverlay(d, &liveData, FocusScopeKey(d.ID), false, liveParams, liveText, liveFiles)
					if len(liveData.Blocks) > 0 {
						verdictTxt := "实时"
						if m := strings.TrimSpace(liveData.Metric); m != "" {
							verdictTxt = compactPreview(m, 14)
						}
						ui.Row(c).Width(innerW).AlignItems(ui.Center).Gap(7).Children(func() {
							if ctrl.FocusCardExpanded {
								ui.Text(c, d.Title).FontSize(13.5).FontWeight(700).TextColor(th.TextPrimary).SingleLine()
							} else {
								lbl := "实时数据"
								if liveData.UpdatedHHMM != "" {
									lbl = "实时 · " + liveData.UpdatedHHMM
								}
								ui.Text(c, lbl).FontSize(10.6).TextColor(th.TextMuted).SingleLine()
							}
							ui.Spacer(c)
							ui.Box(c).
								Height(22).
								Padding(0, 9).
								Radius(999).
								Background(ui.RGBA(16, 185, 129, 0.12)).
								Border(0.8, ui.RGBA(52, 211, 153, 0.32)).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Children(func() {
									vEl := ui.Text(c, verdictTxt).FontSize(10.2).FontWeight(650).TextColor(ui.Hex("#6ee7b7")).SingleLine()
									applySmartMono(vEl, verdictTxt)
								})

							expIcon := "expand-h"
							expTip := "全宽展开查看"
							if ctrl.FocusCardExpanded {
								expIcon = "collapse-h"
								expTip = "收起回三栏 (Esc)"
							}
							c.Key("focus-expand-toggle:" + d.ID)
							expBtn := ui.Box(c).
								Size(24, 24).
								Radius(7).
								Background(ui.RGBA(255, 255, 255, 0.045)).
								Border(0.7, ui.RGBA(255, 255, 255, 0.095)).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Cursor(ui.CursorPointer).
								Label(expTip).
								Tooltip(expTip)
							applyHoverLift(expBtn, 7, false).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, expIcon, ui.Rect{X: r.X + 5.5, Y: r.Y + 5.5, W: 13, H: 13}, th.TextSecondary)
							})
							if expBtn.Clicked() {
								ctrl.ToggleFocusCardExpanded()
							}
						})

						tier := TierStandard
						if ctrl.FocusCardExpanded {
							tier = TierWide
						}
						bodyH := rect.H - 114
						if len(d.Params) > 0 {
							pH := estimateParamChipsHeight(d.Params, innerW)
							if pH > 58 {
								pH = 58
							}
							bodyH -= pH + 8
						}
						if bodyH < 100 {
							bodyH = 100
						}

						RenderResultCardBody(c, ctrl, liveData, th, ResultCardViewOpts{
							Host:      "board",
							ScopeKey:  FocusScopeKey(d.ID),
							Tier:      tier,
							ActiveTab: ctrl.FocusCardTabFor(d.ID),
							OnTabChange: func(t string) {
								ctrl.SetFocusCardTab(d.ID, t)
							},
							Width:      innerW,
							MaxBodyH:   bodyH,
							ReadOnly:   false,
							AllowSplit: true,
							Now:        now,
						})
						if len(d.Params) > 0 {
							renderV21ParamChips(c, ctrl, d, innerW, th)
						}

						ui.Spacer(c)

						ui.Row(c).
							Width(innerW).
							Padding(8, 0, 0, 0).
							BorderWidth(0.8, 0, 0, 0).
							BorderColor(ui.RGBA(255, 255, 255, 0.065)).
							AlignItems(ui.Center).
							Gap(6).
							Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
									renderCardGhostIconBtn(c, "idle-edit-md:"+d.ID, "file", "打开 DROP.md", th, func() {
										if ctrl.Callbacks.OnOpenPath != nil && d.FilePath != "" {
											ctrl.Callbacks.OnOpenPath(d.FilePath)
										} else {
											ctrl.OpenEditNode(d.ID)
										}
									})
									renderCardGhostIconBtn(c, "idle-edit-node:"+d.ID, "adjust", "调整节点", th, func() {
										ctrl.OpenEditNode(d.ID)
									})
								})

								ui.Spacer(c)

								renderV21StyledBtn(c, "act-run-now:"+d.ID, "play", "启动", "完整执行", v21BtnStyle{
									height: 28, padH: 10, radius: 8, iconSize: 12, fontSize: 11.0, fontWeight: 560,
									bg: ui.Hex("#17181f"), brd: ui.RGBA(255, 255, 255, 0.10), txtCol: th.TextPrimary,
								}, func() {
									ctrl.RunChipManual(d.ID, now)
								})

								c.Key("act-pin:" + d.ID)
								pinBtn := ui.Row(c).
									Height(28).
									Padding(0, 12).
									Radius(8).
									Background(th.TextPrimary).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Gap(5).
									Cursor(ui.CursorPointer).
									Label("钉到桌面")
								applyHoverLift(pinBtn, 8, true).Children(func() {
									ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
										paintWonderIcon(p, "pin", r, th.InkDark)
									})
									ui.Text(c, "钉到桌面").FontSize(11.0).FontWeight(650).TextColor(th.InkDark).SingleLine()
								})
								if pinBtn.Clicked() {
									ctrl.PinResult(d.ID, now)
								}
							})
						return
					}
					if len(liveData.LivePendingBadges) > 0 {
						pCtx := ResultCardCtx{
							Ctrl:           ctrl,
							Theme:          th,
							Now:            now,
							ScopeKey:       FocusScopeKey(d.ID),
							DropID:         d.ID,
							LiveParams:     liveData.LiveParams,
							LiveInputText:  liveData.LiveInputText,
							LiveInputFiles: liveData.LiveInputFiles,
							Host:           "board",
						}
						for _, pb := range liveData.LivePendingBadges {
							renderLiveBlockBadgeBar(c, pb, innerW, pCtx)
						}
					}
				}

				// State 3 fallback: Never Run config KV + [ ▶ 启动 ]
				ui.Row(c).Width(innerW).AlignItems(ui.Center).Gap(7).Children(func() {
					if ctrl.FocusCardExpanded {
						ui.Text(c, d.Title).FontSize(13.5).FontWeight(700).TextColor(th.TextPrimary).SingleLine()
					} else {
						ui.Text(c, "节点配置").FontSize(10.6).TextColor(th.TextMuted).SingleLine()
					}
					ui.Spacer(c)
					ui.Box(c).
						Height(22).
						Padding(0, 9).
						Radius(999).
						Background(ui.RGBA(255, 255, 255, 0.05)).
						Border(0.8, ui.RGBA(255, 255, 255, 0.09)).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Children(func() {
							ui.Text(c, "未运行").FontSize(10.2).FontWeight(600).TextColor(th.TextMuted).SingleLine()
						})
				})

				if desc := strings.TrimSpace(d.Description); desc != "" {
					ui.Text(c, compactPreview(desc, 56)).FontSize(12.4).FontWeight(600).LineHeight(1.42).TextColor(th.TextPrimary)
				}

				resolvedEng := ctrl.ResolvedEngineForDrop(d)
				modelLbl := strings.TrimSpace(d.Model)
				if modelLbl == "" {
					modelLbl = "默认模型"
				}
				engSummary := AgentDisplayName(resolvedEng) + " · " + modelLbl
				if d.IsShell() {
					engSummary = "Shell · 0 Token 脚本"
				} else if d.IsWorkflow() {
					if len(d.WorkflowEngines) > 0 {
						engSummary = "Workflow · " + strings.Join(d.WorkflowEngines, "+")
					} else {
						engSummary = "Workflow · 多 Agent 编排"
					}
				}
				sessLbl := "临时会话（无痕）"
				if d.Session == drop.SessionContinue || d.Session == drop.SessionKeep {
					sessLbl = "持久会话"
				}

				kvItems := []runner.KVItem{
					{Key: "触发规则", Value: dropTriggerSummary(d)},
					{Key: "执行引擎", Value: engSummary},
				}
				if d.IsShell() && strings.TrimSpace(d.RunScript) != "" {
					kvItems = append(kvItems, runner.KVItem{Key: "执行脚本", Value: strings.TrimSpace(d.RunScript)})
				} else {
					kvItems = append(kvItems, runner.KVItem{Key: "会话策略", Value: sessLbl})
				}
				kvItems = append(kvItems, runner.KVItem{Key: "输出方式", Value: dropOutputSummary(d)})
				if len(d.Relays) > 0 {
					r := d.Relays[0]
					relayTitle := r.Drop
					if rd := ctrl.DropByID(r.Drop); rd != nil && strings.TrimSpace(rd.Title) != "" {
						relayTitle = rd.Title
					}
					whenLbl := strings.TrimSpace(r.When)
					if whenLbl != "" {
						relayTitle += " (" + whenLbl + ")"
					}
					kvItems = append(kvItems, runner.KVItem{Key: "条件接力", Value: relayTitle})
				}

				renderResultBlocks(c, ctrl, "focus-idle:"+d.ID, "", d.ID, []runner.CardBlock{
					{Type: "kv", Items: kvItems},
				}, innerW, th, now)

				if len(d.Params) > 0 {
					renderV21ParamChips(c, ctrl, d, innerW, th)
				}

				ui.Spacer(c)

				ui.Row(c).
					Width(innerW).
					Padding(8, 0, 0, 0).
					BorderWidth(0.8, 0, 0, 0).
					BorderColor(ui.RGBA(255, 255, 255, 0.065)).
					AlignItems(ui.Center).
					Gap(6).
					Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
							renderCardGhostIconBtn(c, "idle-edit-md:"+d.ID, "file", "打开 DROP.md", th, func() {
								if ctrl.Callbacks.OnOpenPath != nil && d.FilePath != "" {
									ctrl.Callbacks.OnOpenPath(d.FilePath)
								} else {
									ctrl.OpenEditNode(d.ID)
								}
							})
							renderCardGhostIconBtn(c, "idle-edit-node:"+d.ID, "adjust", "调整节点", th, func() {
								ctrl.OpenEditNode(d.ID)
							})
						})

						ui.Spacer(c)

						c.Key("act-run-now:" + d.ID)
						runBtn := ui.Row(c).
							Height(28).
							Padding(0, 12).
							Radius(8).
							Background(th.TextPrimary).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Gap(5).
							Cursor(ui.CursorPointer).
							Label("启动")
						applyHoverLift(runBtn, 8, true).Children(func() {
							ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "play", r, th.InkDark)
							})
							ui.Text(c, "启动").FontSize(11.0).FontWeight(650).TextColor(th.InkDark).SingleLine()
						})
						if runBtn.Clicked() {
							ctrl.RunChipManual(d.ID, now)
						}
					})
			})
	})
}

func renderFocusArtifactChip(c *ui.Context, ctrl *Controller, fp string, th ThemeTokens) {
	c.Key("drag-out:" + fp)
	chip := ui.Row(c).
		Padding(7, 10).
		Radius(9).
		Background(ui.RGBA(255, 255, 255, 0.032)).
		Border(0.7, ui.RGBA(255, 255, 255, 0.07)).
		AlignItems(ui.Center).
		Gap(6).
		Cursor(ui.CursorPointer).
		DragData(fileDragData(fp)).
		Label("拖出文件:" + filepath.Base(fp)).
		Tooltip("可直接拖到 Finder / 微信 / 飞书，或点击打开")
	applyHoverLift(chip, 9, false).Children(func() {
		ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
			paintWonderIcon(p, "file", r, th.AccentPillInk)
		})
		ui.Text(c, filepath.Base(fp)).Font(fontCodeMono).FontSize(10.6).TextColor(th.TextPrimary).Grow(1).SingleLine()
	})
	if chip.Clicked() && ctrl.Callbacks.OnOpenPath != nil {
		ctrl.Callbacks.OnOpenPath(fp)
	}
}

func estimateParamChipsHeight(params []drop.ParamSpec, innerW float32) float32 {
	if len(params) == 0 {
		return 0
	}
	if innerW < 120 {
		innerW = 120
	}
	totalH := float32(0)
	for gIdx, ps := range params {
		if gIdx > 0 {
			totalH += 5
		}
		rows := 1
		rowW := float32(0)
		labelPrefix := ps.DisplayLabel() + ": "
		for _, opt := range ps.Options {
			txt := labelPrefix + compactPreview(opt, 12)
			w := float32(18) // horizontal padding
			for _, r := range txt {
				if r > 0x7f {
					w += 10.6
				} else {
					w += 6.4
				}
			}
			if w > innerW {
				w = innerW
			}
			if rowW > 0 && rowW+5+w > innerW {
				rows++
				rowW = w
			} else if rowW > 0 {
				rowW += 5 + w
			} else {
				rowW = w
			}
		}
		totalH += float32(rows)*24 + float32(max(0, rows-1))*5
	}
	return totalH
}

func renderV21ParamChips(c *ui.Context, ctrl *Controller, d *drop.Drop, innerW float32, th ThemeTokens) {
	estH := estimateParamChipsHeight(d.Params, innerW)
	drawChips := func(w float32) {
		ui.Column(c).Width(w).Gap(5).Children(func() {
			for _, ps := range d.Params {
				spec := ps
				curVal := ctrl.ParamValue(d, spec)
				ui.Row(c).Width(w).Gap(5).Wrap().Children(func() {
					for _, opt := range spec.Options {
						val := opt
						sel := val == curVal
						c.Key(fmt.Sprintf("param:%s:%s:%s", d.ID, spec.Key, val))
						bg := ui.Hex("#15161c")
						brd := ui.RGBA(255, 255, 255, 0.09)
						txtCol := th.TextSecondary
						if sel {
							bg = th.AccentPillBg
							brd = th.AccentPillBorder
							txtCol = th.AccentPillInk
						}
						chip := ui.Box(c).
							Height(24).
							Padding(0, 9).
							Radius(999).
							Background(bg).
							Border(0.8, brd).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("参数:" + spec.Key + ":" + val)
						applyHoverLift(chip, 999, false).Children(func() {
							lbl := fmt.Sprintf("%s: %s", spec.DisplayLabel(), compactPreview(val, 12))
							lEl := ui.Text(c, lbl).FontSize(10.5).FontWeight(550).TextColor(txtCol).SingleLine()
							applySmartMono(lEl, lbl)
						})
						if chip.Clicked() {
							ctrl.SetParamValue(d.ID, spec.Key, val)
						}
					}
				})
			}
		})
	}
	if estH > 58 {
		ui.Scroll(c).Size(innerW, 58).Children(func() {
			drawChips(innerW - 6)
		})
		return
	}
	drawChips(innerW)
}

func renderV21PostAutoRerouteStrip(c *ui.Context, ctrl *Controller, th ThemeTokens, w float32, now time.Time) {
	ui.Row(c).
		Width(w).
		Padding(5, 8).
		Radius(8).
		Background(ui.RGBA(255, 255, 255, 0.025)).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			ui.Text(c, "智能调度选错了？").FontSize(10.5).TextColor(ui.Hex("#8c8e99")).SingleLine()
			c.Key("post-auto-reroute")
			btn := ui.Box(c).
				Padding(2, 6).
				Radius(6).
				Cursor(ui.CursorPointer).
				Label("选错了改派节点")
			applyHoverLift(btn, 6, false).Children(func() {
				ui.Text(c, "立即改派").FontSize(10.5).FontWeight(600).TextColor(th.AccentPillInk).SingleLine()
			})
			if btn.Clicked() {
				ctrl.RerouteLastDispatch(now)
			}
		})
}

// =========================================================================
// SCREEN 3: SMART DISPATCH CONFIRMATION (NO PAGINATION, FULL SCROLL GRID)
// =========================================================================

func renderSmartDispatchView(c *ui.Context, ctrl *Controller, th ThemeTokens, bodyW, bodyH float32, now time.Time, tSec float32) {
	pd := ctrl.PendingDispatch
	if pd == nil {
		var staged drop.DropInput
		if ctrl.StagedInput != nil {
			staged = *ctrl.StagedInput
		}
		pd = &PendingDispatch{
			Input:  staged,
			Reason: "请点选中间任意节点执行，或输入一句话纠错分析",
		}
	}

	padH := (bodyW - v21ChamberW) * 0.5
	if padH < 8 {
		padH = 8
	}
	padV := (bodyH - v21ChamberH) * 0.5
	if padV < 6 {
		padV = 6
	}

	allDrops := ctrl.orderedOverviewDrops()
	pickedSet := make(map[string]bool, len(pd.NodeIDs))
	for _, id := range pd.NodeIDs {
		pickedSet[id] = true
	}
	if ctrl.PreviewPlan != nil {
		for id := range ctrl.PreviewPlan.Nodes {
			pickedSet[id] = true
		}
	}

	ui.Box(c).Size(bodyW, bodyH).Padding(padV, padH).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Row(c).
			Size(v21ChamberW, v21ChamberH).
			Padding(16).
			Gap(18).
			Radius(16).
			Draw(func(p *ui.Painter, r ui.Rect) {
				paintChamberWellBg(p, r, th)
			}).
			Children(func() {
				// 1. Left Staged Column (168px)
				ui.Column(c).
					Width(168).
					Height(436).
					Padding(16, 12).
					Radius(15).
					Background(ui.Hex("#101116")).
					Border(1.0, ui.RGBA(255, 255, 255, 0.08)).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Gap(10).
					Children(func() {
						orbBox := ui.Box(c).Size(44, 44)
						ox, oy, oOver := orbBox.PointerPosition()
						orbBox.Draw(func(p *ui.Painter, r ui.Rect) {
							paintSolvingOrbInteractive(p, r.X+r.W*0.5, r.Y+r.H*0.5, 44, orbPhaseForCtrl(ctrl), ctrl.Deciding, oOver, r.X+ox, r.Y+oy, th)
						})
						if pd.Input.Summary != "" {
							ui.Box(c).
								Height(24).
								Padding(0, 9).
								Radius(999).
								Background(th.AccentPillBg).
								Border(0.8, th.AccentPillBorder).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Children(func() {
									sEl := ui.Text(c, compactPreview(pd.Input.Summary, 16)).FontSize(10.8).FontWeight(550).TextColor(th.AccentPillInk).SingleLine()
									applySmartMono(sEl, pd.Input.Summary)
								})
						}
						ui.Text(c, "点中间节点改派或右侧直接确认").FontSize(11.0).TextColor(ui.Hex("#8c8e99")).TextAlign(ui.Center)
						renderV21SecondaryBtn(c, "disp-clear-staged", "", "清除暂存", "清除暂存输入", th, func() {
							ctrl.ExitDispatchToOverview()
						})
					})

				// 2. Middle Full Scrollable Grid (NO pagination!)
				midW := float32(394)
				chipW := float32(188)
				ui.Column(c).Width(midW).Height(436).Gap(9).Children(func() {
					chainMeta := fmt.Sprintf("%d 节点", len(allDrops))
					if len(pd.NodeIDs) > 1 {
						chainMeta = fmt.Sprintf("并行 %d 路", len(pd.NodeIDs))
					} else if ctrl.PreviewPlan != nil && ctrl.PreviewPlan.HasSerial() {
						chainMeta = fmt.Sprintf("串行 %d 步", len(ctrl.PreviewPlan.Layers))
					}
					ui.Row(c).Width(midW).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, "推荐链路已高亮（全量滚动点选改派）").FontSize(10.8).TextColor(ui.Hex("#787a86")).SingleLine()
						ui.Text(c, chainMeta).FontSize(10.8).TextColor(ui.Hex("#787a86")).SingleLine()
					})

					ui.Scroll(c).Size(midW, 410).Children(func() {
						ui.Column(c).Width(midW - 6).Gap(10).Children(func() {
							for i := 0; i < len(allDrops); i += 2 {
								ui.Row(c).Width(midW - 6).Gap(10).Children(func() {
									for j := 0; j < 2 && i+j < len(allDrops); j++ {
										d := allDrops[i+j]
										renderDispatchGridChip(c, ctrl, th, d, chipW, pickedSet[d.ID], pd, now)
									}
								})
							}
						})
					})
				})

				// 3. Right Confirmation & Correction Panel (296px)
				renderDispatchRightPanel(c, ctrl, th, pd, now)
			})
	})
}

func renderDispatchGridChip(c *ui.Context, ctrl *Controller, th ThemeTokens, d *drop.Drop, w float32, picked bool, pd *PendingDispatch, now time.Time) {
	isDownstream := len(d.After) > 0 && !d.Match.HasRules() && !d.Task
	hhmm := ctrl.LastCompletedHHMM(d.ID)
	if hhmm == "" {
		hhmm = "—"
	}

	bg := th.CardBg
	brd := ui.RGBA(255, 255, 255, 0.075)
	if picked {
		bg = th.DispatchBg
		brd = th.DispatchBorder
	}

	c.Key("disp-chip:" + d.ID)
	chip := ui.Column(c).
		Width(w).
		Padding(10, 12).
		Gap(5).
		Radius(13).
		Background(bg).
		Border(1.0, brd).
		Cursor(ui.CursorPointer).
		Label("节点:" + d.ID)

	if isDownstream && !picked {
		chip = chip.Opacity(0.76)
	}

	applyHoverLift(chip, 13, false).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			if isDownstream {
				icoCol := ui.Hex("#7c7e8a")
				if picked {
					icoCol = th.AccentPillInk
				}
				ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
					paintWonderIcon(p, "serial", r, icoCol)
				})
			} else if picked {
				ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
					paintWonderIcon(p, "check", r, th.AccentPillInk)
				})
			}
			ui.Text(c, d.Title).FontSize(11.8).FontWeight(600).TextColor(th.TextPrimary).Grow(1).SingleLine()

			tag := hhmm
			tagCol := th.TextMuted
			if picked {
				if isDownstream {
					tag = "自动接力"
				} else {
					tag = "推荐"
				}
				tagCol = th.AccentPillInk
			}
			tEl := ui.Text(c, tag).FontSize(10.0).FontWeight(560).TextColor(tagCol).SingleLine()
			applySmartMono(tEl, tag)
		})

		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(4).Children(func() {
			engLbl := AgentDisplayName(ctrl.ResolvedEngineForDrop(d))
			if d.IsShell() {
				engLbl = "shell · 0 Token"
			}
			eEl := ui.Text(c, engLbl).FontSize(10.0).TextColor(ui.Hex("#767885")).SingleLine()
			applySmartMono(eEl, engLbl)
			rightTxt := d.MatchBadge()
			if picked {
				rightTxt = hhmm
			} else if isDownstream {
				rightTxt = "接上游"
			}
			rEl := ui.Text(c, rightTxt).FontSize(10.0).TextColor(ui.Hex("#767885")).SingleLine()
			applySmartMono(rEl, rightTxt)
		})
	})

	if chip.Clicked() {
		if ctrl.PendingDispatch != nil {
			ctrl.ReassignPendingToNode(d.ID, now)
		} else {
			ctrl.SelectedID = d.ID
			ctrl.emitChange()
		}
	}
	attachDropTooltip(c, chip, ctrl, d, true)
}

func renderDispatchRightPanel(c *ui.Context, ctrl *Controller, th ThemeTokens, pd *PendingDispatch, now time.Time) {
	innerW := float32(266)
	ui.Column(c).
		Width(296).
		Height(436).
		Padding(15).
		Gap(10).
		Radius(15).
		Background(ui.Hex("#101116")).
		Border(1.0, ui.RGBA(255, 255, 255, 0.085)).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "智能调度 · 待确认").FontSize(13.0).FontWeight(700).TextColor(th.TextPrimary).SingleLine()
				c.Key("pending-cancel")
				xBtn := ui.Box(c).
					Height(24).
					Padding(0, 9).
					Radius(8).
					Background(ui.RGBA(255, 255, 255, 0.045)).
					Border(0.8, ui.RGBA(255, 255, 255, 0.10)).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("取消本次调度")
				applyHoverLift(xBtn, 8, false).Children(func() {
					ui.Text(c, "取消").FontSize(10.8).TextColor(th.TextSecondary).SingleLine()
				})
				if xBtn.Clicked() {
					ctrl.ExitDispatchToOverview()
				}
			})

			ui.Column(c).
				Width(innerW).
				Padding(10, 11).
				Gap(4).
				Radius(11).
				Background(ui.RGBA(255, 255, 255, 0.03)).
				Border(0.7, ui.RGBA(255, 255, 255, 0.07)).
				Children(func() {
					if pd.Input.Summary != "" {
						ui.Text(c, "输入 · "+compactPreview(pd.Input.Summary, 24)).FontSize(10.6).FontWeight(560).TextColor(th.AccentPillInk).SingleLine()
					}
					reason := pd.Reason
					if reason == "" {
						reason = "请确认推荐节点，或直接点击中间任意节点改派"
					}
					ui.Text(c, reason).FontSize(11.6).TextColor(ui.Hex("#d4d4d8"))
				})

			ui.Text(c, "将执行：").FontSize(10.8).TextColor(ui.Hex("#8c8e99"))
			targetChain := dispatchChainSummary(ctrl, pd)
			ui.Box(c).
				Width(innerW).
				Padding(9, 11).
				Radius(10).
				Background(th.DispatchBg).
				Border(0.9, th.DispatchBorder).
				Children(func() {
					ui.Text(c, targetChain).FontSize(12.0).FontWeight(600).TextColor(th.AccentPillInk).SingleLine()
				})

			if len(pd.NodeIDs) > 0 {
				c.Key("pending-confirm")
				confirmBtn := ui.Row(c).
					Width(innerW).
					Height(34).
					Radius(9).
					Background(th.TextPrimary).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("确认执行调度")
				applyHoverLift(confirmBtn, 9, true).Children(func() {
					ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
						paintWonderIcon(p, "play", r, th.InkDark)
					})
					lbl := "确认执行"
					if ctrl.PreviewPlan != nil && len(ctrl.PreviewPlan.Layers) > 1 {
						lbl = fmt.Sprintf("确认编排执行 (%d 阶段)", len(ctrl.PreviewPlan.Layers))
					} else if len(pd.NodeIDs) > 1 {
						lbl = fmt.Sprintf("确认并行执行 %d 个节点", len(pd.NodeIDs))
					}
					ui.Text(c, lbl).FontSize(12.0).FontWeight(700).TextColor(th.InkDark).SingleLine()
				})
				if confirmBtn.Clicked() {
					ctrl.ConfirmPendingDispatch(now)
				}
			}

			ui.Text(c, "纠正路由并记住偏好").FontSize(10.8).TextColor(ui.Hex("#8c8e99")).Margin(4, 0, 0, 0)
			c.Key("pending-corr-input")
			corrIn := ui.TextInput(c, &pd.CorrectionText).
				Width(innerW).
				Height(34).
				Label("调度纠错说明").
				Placeholder("例：别跑日志抽取，改为先格式化再排查").
				FontSize(11.2).
				TextColor(th.TextPrimary).
				PlaceholderColor(ui.Hex("#5b5d69")).
				Background(th.InputBg).
				BorderColor(ui.RGBA(255, 255, 255, 0.09)).
				BorderWidth(0.9).
				Radius(10).
				Padding(7, 10)
			if corrIn.Submitted() && !ctrl.Deciding {
				ctrl.SubmitDispatchCorrection(now)
			}

			ui.Spacer(c)

			ui.Row(c).Width(innerW).Gap(8).Children(func() {
				rLbl := "重新分析"
				if ctrl.Deciding {
					rLbl = "分析中…"
				}
				renderV21SecondaryBtn(c, "pending-reanalyze", "refresh", rLbl, "按纠错重新分析", th, func() {
					if !ctrl.Deciding {
						ctrl.SubmitDispatchCorrection(now)
					}
				})
				renderV21SecondaryBtn(c, "pending-new-node", "plus", "新建节点", "带当前输入新建节点", th, func() {
					ctrl.CreateNodeFromPending()
				})
			})
		})
}

func dispatchChainSummary(ctrl *Controller, pd *PendingDispatch) string {
	if pd == nil || len(pd.NodeIDs) == 0 {
		return "请点击中间任意节点执行"
	}
	if ctrl.PreviewPlan != nil && len(ctrl.PreviewPlan.Layers) > 1 {
		var parts []string
		for _, layer := range ctrl.PreviewPlan.Layers {
			var titles []string
			for _, id := range layer {
				if d := ctrl.DropByID(id); d != nil {
					titles = append(titles, d.Title)
				}
			}
			if len(titles) > 0 {
				parts = append(parts, strings.Join(titles, " + "))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " → ")
		}
	}
	var titles []string
	for _, id := range pd.NodeIDs {
		if d := ctrl.DropByID(id); d != nil {
			titles = append(titles, d.Title)
		} else {
			titles = append(titles, id)
		}
	}
	return strings.Join(titles, " + ")
}

// =========================================================================
// SCREEN 4: EDIT NODE VIEW (⚙ 调整节点)
// =========================================================================

func renderEditNodeView(c *ui.Context, ctrl *Controller, th ThemeTokens, w, h float32, now time.Time) {
	d := ctrl.DropByID(ctrl.EditNodeID)
	if d == nil {
		ctrl.CloseSubView()
		return
	}
	editPing := ctrl.ModelPings[ModelPingSlotEditNode]
	outerPadV := float32(18)
	outerGap := float32(14)
	if editPing != nil {
		outerPadV = 12
		outerGap = 10
	}

	ui.Column(c).
		Size(w, h).
		Padding(outerPadV, 22, outerPadV, 22).
		Gap(outerGap).
		Children(func() {
			renderV21WellCard(c, func() {
				// Row 1: Engine selector (默认 + 5 official brand icons with ChatGPT label)
				renderFormRow(c, "执行引擎", th, func() {
					renderV21SegmentPill(c, "edit-eng:默认", "", "默认", "节点引擎:默认", strings.TrimSpace(ctrl.EditEngine) == "", th, func() {
						ctrl.EditEngine = ""
						ctrl.ClearModelPing(ModelPingSlotEditNode)
						ctrl.emitChange()
					})
					engines := []string{"claude", "codex", "grok", "agy", "shell"}
					if d.IsWorkflow() {
						engines = append(engines, "workflow")
					}
					for _, id := range engines {
						engID := id
						disp := AgentDisplayName(engID)
						renderV21EngineIconPill(c, "edit-eng:"+engID, engID, disp, "节点引擎:"+disp, strings.EqualFold(ctrl.EditEngine, engID), th, func() {
							ctrl.EditEngine = engID
							ctrl.ClearModelPing(ModelPingSlotEditNode)
							ctrl.emitChange()
						})
					}
				})

				// Row 2: Model input + Connectivity probe (aligned with Main Settings)
				renderFormRow(c, "执行模型", th, func() {
					c.Key("edit-model-in")
					emIn := ui.TextInput(c, &ctrl.EditModel).
						Height(32).
						Label("节点模型").
						Placeholder("留空使用引擎默认（如 sonnet / grok-4.5 / o4-mini）").
						Font(fontCodeMono).
						FontSize(12.0).
						TextColor(th.TextPrimary).
						PlaceholderColor(ui.Hex("#5b5d69")).
						Background(th.InputBg).
						BorderColor(ui.RGBA(255, 255, 255, 0.09)).
						BorderWidth(0.9).
						Radius(8).
						Padding(6, 12).
						Grow(1)
					if emIn.Changed() {
						ctrl.ClearModelPing(ModelPingSlotEditNode)
					}
					if emIn.Submitted() {
						ctrl.SaveEditNode(now)
					}
					pingLbl := "测试连通"
					if editPing != nil && editPing.Testing {
						pingLbl = "测试中…"
					}
					renderV21SecondaryBtn(c, "edit-ping", "", pingLbl, "测试节点模型", th, func() {
						ctrl.StartModelPing(ModelPingSlotEditNode, now)
					})
				})
				if editPing != nil {
					renderModelPingStatusStrip(c, ModelPingSlotEditNode, editPing, th)
				}

				// Row 3: Launch directory
				renderFormRow(c, "启动目录", th, func() {
					c.Key("edit-cwd-in")
					ecIn := ui.TextInput(c, &ctrl.EditCWD).
						Height(32).
						Label("节点启动目录").
						Placeholder("留空沿用默认目录（如 ~/Documents/workspace）").
						Font(fontCodeMono).
						FontSize(12.0).
						TextColor(th.TextPrimary).
						PlaceholderColor(ui.Hex("#5b5d69")).
						Background(th.InputBg).
						BorderColor(ui.RGBA(255, 255, 255, 0.09)).
						BorderWidth(0.9).
						Radius(8).
						Padding(6, 12).
						Grow(1)
					if ecIn.Submitted() {
						ctrl.SaveEditNode(now)
					}
					renderV21SecondaryBtn(c, "edit-pick-cwd", "folder", "选择文件夹…", "选择节点启动目录", th, func() {
						if ctrl.Callbacks.OnPickDirectory != nil {
							ctrl.Callbacks.OnPickDirectory(ctrl.EditCWD, func(picked string) {
								ctrl.EditCWD = picked
								ctrl.emitChange()
							})
						}
					})
				})

				// Row 4: Output mode + Agent Session + Save button
				renderFormRow(c, "输出方式", th, func() {
					outputs := []struct {
						mode  drop.OutputMode
						label string
					}{
						{drop.OutputCard, "结果卡"},
						{drop.OutputSticky, "桌面便签"},
						{drop.OutputCopy, "自动复制"},
					}
					for _, o := range outputs {
						item := o
						renderV21SegmentPill(c, "edit-out:"+string(item.mode), "", item.label, "节点输出:"+item.label, ctrl.EditOutput == item.mode, th, func() {
							ctrl.EditOutput = item.mode
							ctrl.emitChange()
						})
					}

					ui.Text(c, "Agent 会话").FontSize(12.0).FontWeight(520).TextColor(ui.Hex("#90929f")).Margin(0, 2, 0, 12)
					isPersistent := ctrl.EditSession == drop.SessionContinue || ctrl.EditSession == drop.SessionKeep
					renderV21SegmentPill(c, "edit-sess:ephemeral", "", "临时会话", "节点会话:临时会话", !isPersistent, th, func() {
						ctrl.EditSession = drop.SessionEphemeral
						ctrl.emitChange()
					})
					renderV21SegmentPill(c, "edit-sess:continue", "", "持久会话", "节点会话:持久会话", isPersistent, th, func() {
						ctrl.EditSession = drop.SessionContinue
						ctrl.emitChange()
					})

					ui.Spacer(c)

					dirty := ctrl.IsEditNodeDirty()
					if dirty {
						renderV21PrimaryBtn(c, "edit-save-btn", "", "保存配置", "保存节点配置", th, func() {
							ctrl.SaveEditNode(now)
						})
					} else {
						renderV21SecondaryBtn(c, "edit-save-btn", "", "已保存", "保存节点配置", th, func() {
							ctrl.SaveEditNode(now)
						})
					}
				})

				sessNote := "临时会话：每次独立执行，不写入外部 Agent 历史；完整日志仍保存在本地 ~/.onedrop/logs/。"
				if ctrl.EditSession == drop.SessionContinue || ctrl.EditSession == drop.SessionKeep {
					sessNote = "持久会话：保留外部 Agent 会话并跨次延续上下文，可在桌面便签或终端随时接手/重置。"
				}
				ui.Row(c).Padding(0, 0, 0, 104).Children(func() {
					ui.Text(c, sessNote).FontSize(11.0).TextColor(ui.Hex("#6e707d"))
				})

				// Row 5: Declarative Sticky Card Display Tier & Allowed Tiers (DROP.md sticky.*)
				renderFormRow(c, "卡片形态", th, func() {
					defTiers := []struct {
						id    string
						label string
					}{
						{TierPeek, "迷你"},
						{TierStandard, "标准"},
						{TierWide, "双栏"},
						{"silent", "静默"},
					}
					for _, dt := range defTiers {
						item := dt
						renderV21SegmentPill(c, "edit-tier:"+item.id, "", item.label, "默认着陆:"+item.label, ctrl.EditStickyDefaultTier == item.id, th, func() {
							ctrl.EditStickyDefaultTier = item.id
							ctrl.emitChange()
						})
					}

					ui.Text(c, "流转档位").FontSize(12.0).FontWeight(520).TextColor(ui.Hex("#90929f")).Margin(0, 2, 0, 10)
					presets := []struct {
						id    string
						label string
					}{
						{"3tier", "三档"},
						{"2tier", "两档"},
						{"standard_only", "仅标准"},
						{"wide_only", "仅双栏"},
					}
					for _, p := range presets {
						item := p
						renderV21SegmentPill(c, "edit-tiers:"+item.id, "", item.label, "流转档位:"+item.label, ctrl.EditStickyTiersPreset == item.id, th, func() {
							ctrl.EditStickyTiersPreset = item.id
							ctrl.emitChange()
						})
					}
				})

				// Row 6: Per-Node Local Run History Retention Policy (DROP.md history: all | latest) + Per-Node Log Cleanup
				renderFormRow(c, "运行历史", th, func() {
					histOpts := []struct {
						mode  drop.HistoryMode
						label string
					}{
						{drop.HistoryAll, "保留历史"},
						{drop.HistoryLatest, "仅留最新 1 条"},
					}
					for _, ho := range histOpts {
						item := ho
						renderV21SegmentPill(c, "edit-hist:"+string(item.mode), "", item.label, "运行历史:"+item.label, ctrl.EditHistory == item.mode, th, func() {
							ctrl.EditHistory = item.mode
							ctrl.emitChange()
						})
					}

					ui.Spacer(c)

					nodeCnt, nodeBytes := ctrl.NodeLogStats(d.ID, now)
					nodeLogTxt := "暂无日志"
					if nodeCnt > 0 {
						nodeLogTxt = fmt.Sprintf("共 %d 条 · %s", nodeCnt, formatLogBytes(nodeBytes))
					}
					ui.Text(c, nodeLogTxt).FontSize(11.0).TextColor(ui.Hex("#8c8e9a")).SingleLine()

					armed := ctrl.IsClearNodeLogsArmed(now)
					btnLbl := "清理日志"
					if armed {
						btnLbl = "确认清理？"
					}
					renderV21DangerActionBtn(c, "edit-clear-node-logs", "trash", btnLbl, "清理节点日志", armed, th, func() {
						if nodeCnt == 0 || armed {
							ctrl.ClearDropLogs(d.ID, now)
						} else {
							ctrl.ArmClearNodeLogs(now)
						}
					})
				})
				histNote := "保留历史：保存每次运行记录，可在聚焦视图翻阅历史版本。"
				if ctrl.EditHistory == drop.HistoryLatest {
					histNote = "仅留最新 1 条：不累积历史列表，每次运行自动覆盖上一条（不影响执行统计）。"
				}
				ui.Row(c).Padding(0, 0, 0, 104).Children(func() {
					ui.Text(c, histNote).FontSize(11.0).TextColor(ui.Hex("#6e707d"))
				})
			})

			// Bottom Well Card: AI Rewrite
			renderV21WellCard(c, func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Children(func() {
						ui.Text(c, "改写此节点").FontSize(13.0).FontWeight(700).TextColor(th.TextPrimary).SingleLine()
						ui.Text(c, "自动保留 .bak 备份").FontSize(11.5).TextColor(ui.Hex("#7c7e8a")).SingleLine()
					})
					renderV21AuthoringBadge(c, ctrl, "refine-author-agent", "改写引擎", th)
				})
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					c.Key("refine-input")
					rIn := ui.TextInput(c, &ctrl.RefinePrompt).
						Height(32).
						Label("AI改写节点").
						Placeholder("例：把引擎换成 ChatGPT，补充统计 Top 5 慢查询并自动钉成桌面便签").
						FontSize(12.0).
						TextColor(th.TextPrimary).
						PlaceholderColor(ui.Hex("#5b5d69")).
						Background(th.InputBg).
						BorderColor(ui.RGBA(255, 255, 255, 0.09)).
						BorderWidth(0.9).
						Radius(8).
						Padding(6, 12).
						Grow(1)
					if rIn.Submitted() && !ctrl.Refining {
						ctrl.TriggerRefineNode(now)
					}

					rLbl := "应用改写"
					if ctrl.Refining {
						rLbl = "改写中…"
					}
					renderV21PrimaryBtn(c, "refine-submit", "", rLbl, "AI改写提交", th, func() {
						if !ctrl.Refining {
							ctrl.TriggerRefineNode(now)
						}
					})
				})
				if ctrl.RefineError != "" {
					renderInlineAuthoringErrorBanner(c, ctrl, "refine-err", ctrl.RefineError, ctrl.RefineLogPath, th, now)
				}
			})
		})
}

func renderInlineAuthoringErrorBanner(c *ui.Context, ctrl *Controller, keyPrefix, errText, logPath string, th ThemeTokens, now time.Time) {
	ui.Column(c).
		Padding(9, 12).
		Radius(10).
		Background(th.FailBg).
		Border(0.85, th.FailBorder).
		Gap(7).
		Children(func() {
			ui.Text(c, compactPreview(errText, 180)).FontSize(11.4).LineHeight(1.42).TextColor(th.FailText)
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				if logPath != "" {
					renderV21SecondaryBtn(c, keyPrefix+"-open-log", "log", "查看日志", "查看失败详情日志", th, func() {
						if ctrl.Callbacks.OnOpenPath != nil {
							ctrl.Callbacks.OnOpenPath(logPath)
						}
					})
				}
				renderV21SecondaryBtn(c, keyPrefix+"-copy-diag", "copy", "复制给 Agent 排查", "复制完整诊断包发给自己的 AI Agent", th, func() {
					hint := "操作报错: " + errText
					if logPath != "" {
						hint += "\n失败日志文件: " + logPath
					}
					ctrl.CopyDiagnostic(hint, now)
				})
			})
		})
}

// =========================================================================
// SCREEN 5: NEW NODE VIEW (+ 新建节点)
// =========================================================================

func renderNewNodeView(c *ui.Context, ctrl *Controller, th ThemeTokens, w, h float32, now time.Time) {
	ui.Column(c).
		Size(w, h).
		Padding(18, 22, 20, 22).
		Gap(14).
		Children(func() {
			ui.Text(c, "描述需要自动化的任务，生成并注册 ~/.onedrop/drops/<id>/DROP.md").FontSize(11.8).TextColor(ui.Hex("#8c8e9a"))

			renderV21WellCard(c, func() {
				renderFormRow(c, "偏好引擎", th, func() {
					renderV21SegmentPill(c, "new-eng:自动选择", "", "自动推荐", "新建引擎:自动选择", ctrl.ForgeEngine == "", th, func() {
						ctrl.ForgeEngine = ""
						ctrl.emitChange()
					})
					for _, id := range []string{"claude", "codex", "grok", "agy", "shell"} {
						engID := id
						disp := AgentDisplayName(engID)
						renderV21EngineIconPill(c, "new-eng:"+engID, engID, disp, "新建引擎:"+disp, ctrl.ForgeEngine == engID, th, func() {
							ctrl.ForgeEngine = engID
							ctrl.emitChange()
						})
					}
				})

				renderFormRow(c, "节点描述", th, func() {
					c.Key("forge-input")
					in := ui.TextInput(c, &ctrl.ForgePrompt).
						Bind(&ctrl.ForgeInputHandle).
						Height(34).
						Label("新建节点描述").
						Placeholder("例：拖入 .sql 文件时分析慢查询并给出索引建议，结果钉成桌面便签").
						FontSize(12.0).
						TextColor(th.TextPrimary).
						PlaceholderColor(ui.Hex("#5b5d69")).
						Background(th.InputBg).
						BorderColor(ui.RGBA(255, 255, 255, 0.09)).
						BorderWidth(0.9).
						Radius(10).
						Padding(7, 12).
						Grow(1)
					if ctrl.wantFocusForge {
						ctrl.wantFocusForge = false
						ctrl.ForgeInputHandle.Focus(c)
					}
					if in.Submitted() && !ctrl.Forging {
						ctrl.TriggerForge(now)
					}
				})

				renderFormRow(c, "快捷示例", th, func() {
					examples := []struct {
						label  string
						prompt string
					}{
						{"SQL 慢查询分析", "拖入 .sql 文件时分析慢查询并给出索引建议，结果钉成桌面便签"},
						{"每日 09:00 早报", "每天 09:00 汇总昨日告警与待办，生成桌面便签早报"},
						{"JSON 报错提取", "拖入 debug.json 时零 Token 抽取报错 ID 与摘要"},
					}
					for _, ex := range examples {
						item := ex
						renderV21SegmentPill(c, "new-ex:"+item.label, "", item.label, "示例:"+item.label, false, th, func() {
							ctrl.ForgePrompt = item.prompt
							ctrl.emitChange()
						})
					}
				})
			})

			ui.Spacer(c)

			if ctrl.ForgeError != "" {
				renderInlineAuthoringErrorBanner(c, ctrl, "forge-err", ctrl.ForgeError, ctrl.ForgeLogPath, th, now)
			}

			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				renderV21SecondaryBtn(c, "forge-paste-clip", "clipboard", "粘贴剪贴板作为参考", "填入剪贴板", th, func() {
					if ctrl.Callbacks.OnRefreshClipboard != nil {
						ctrl.Callbacks.OnRefreshClipboard()
					}
					if strings.TrimSpace(ctrl.Clipboard) != "" {
						ctrl.ForgePrompt = "基于这段样例做一个节点：" + compactPreview(ctrl.Clipboard, 56)
						ctrl.emitChange()
					} else {
						ctrl.ShowToast("当前剪贴板为空", now)
					}
				})
				ui.Spacer(c)
				renderV21AuthoringBadge(c, ctrl, "forge-author-agent", "生成引擎", th)
				lbl := "创建节点"
				if ctrl.Forging {
					lbl = "创建中…"
				}
				renderV21PrimaryBtn(c, "forge-submit", "plus", lbl, "创建节点", th, func() {
					if !ctrl.Forging {
						ctrl.TriggerForge(now)
					}
				})
			})
		})
}

// =========================================================================
// SCREEN 6: UNIFIED 3-TAB SETTINGS — SCHEME B (引擎与调度 | 外观与交互 | 目录与扩展)
// =========================================================================

func renderUnifiedSettingsView(c *ui.Context, ctrl *Controller, th ThemeTokens, w, h float32, now time.Time) {
	ui.Column(c).
		Size(w, h).
		Padding(14, 22, 16, 22).
		Gap(10).
		Children(func() {
			switch ctrl.SettingsTab {
			case 1:
				renderSettingsAppearanceTab(c, ctrl, th)
			case 2:
				renderSettingsDirectoryTab(c, ctrl, th, now)
			default:
				renderSettingsDispatchTab(c, ctrl, th, now)
			}

			ui.Spacer(c)

			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
				ui.Text(c, "节点 DROP.md 中的独立配置优先级更高").FontSize(11.0).TextColor(ui.Hex("#787a86")).SingleLine()
				ui.Text(c, "~/.onedrop/config.yaml").Font(fontCodeMono).FontSize(10.5).TextColor(ui.Hex("#5e606d")).SingleLine()
			})
		})
}

func renderSettingsDispatchTab(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	activeDispAgent := runner.FindAgentSpec(ctrl.DecisionAgent)
	activeDefAgent := runner.FindAgentSpec(ctrl.DefaultAgent)
	mode := ctrl.EffectiveDispatchMode()

	ui.Text(c, "拖入内容由调度模型分发；节点未单独指定时走下方默认配置").FontSize(11.4).TextColor(ui.Hex("#8c8e9a"))

	renderV21WellCardCompact(c, func() {
		ui.Text(c, "智能调度").FontSize(10.5).FontWeight(650).TextColor(ui.Hex("#7c7e8c")).SingleLine()

		renderFormRow(c, "调度 Agent", th, func() {
			for _, spec := range runner.SupportedAgents() {
				sp := spec
				disp := AgentDisplayName(sp.ID)
				renderV21EngineIconPill(c, "dec-agent:"+sp.ID, sp.ID, disp, "调度Agent:"+sp.ID, sp.ID == activeDispAgent.ID, th, func() {
					ctrl.SetDecisionAgent(sp.ID)
				})
			}
			c.Key("dec-model-in")
			mIn := ui.TextInput(c, &ctrl.DecisionModel).
				Height(32).
				MaxWidth(220).
				Label("调度模型").
				Placeholder("如 haiku / grok-4.5").
				Font(fontCodeMono).
				FontSize(11.6).
				TextColor(th.TextPrimary).
				PlaceholderColor(ui.Hex("#5b5d69")).
				Background(th.InputBg).
				BorderColor(ui.RGBA(255, 255, 255, 0.09)).
				BorderWidth(0.9).
				Radius(8).
				Padding(6, 10).
				Grow(1)
			if mIn.Changed() || mIn.Submitted() {
				ctrl.SetDecisionModel(ctrl.DecisionModel)
			}
			dispPing := ctrl.ModelPings[ModelPingSlotDispatch]
			dispTestLbl := "测试连通"
			if dispPing != nil && dispPing.Testing {
				dispTestLbl = "测试中…"
			}
			renderV21SecondaryBtn(c, "dec-ping", "", dispTestLbl, "测试调度模型", th, func() {
				ctrl.StartModelPing(ModelPingSlotDispatch, now)
			})
			renderV21SecondaryBtn(c, "dec-health", "refresh", "重检 CLI", "重检调度CLI", th, func() {
				ctrl.RefreshAgentStatuses()
				ctrl.ShowToast("已刷新 CLI 状态", now)
			})
		})
		if dispPing := ctrl.ModelPings[ModelPingSlotDispatch]; dispPing != nil {
			renderModelPingStatusStrip(c, "dispatch", dispPing, th)
		}

		renderFormRow(c, "执行方式", th, func() {
			modes := []struct {
				id    string
				label string
			}{
				{DispatchModeAuto, "分析后自动执行"},
				{DispatchModeConfirm, "分析后确认再执行"},
				{DispatchModeOff, "仅规则精确匹配"},
			}
			for _, m := range modes {
				item := m
				renderV21SegmentPill(c, "dispatch-mode:"+item.id, "", item.label, "执行方式:"+item.label, mode == item.id, th, func() {
					ctrl.SetDispatchMode(item.id)
				})
			}
		})

		renderFormRow(c, "调度规则", th, func() {
			statusColor := ui.Hex("#d4d4d8")
			if ctrl.DispatchSpec != nil && ctrl.DispatchSpec.ParseError != "" {
				statusColor = ui.Hex("#f59e0b")
			}
			ui.Text(c, ctrl.DispatchStatusSummary()).FontSize(11.4).TextColor(statusColor).Grow(1).SingleLine()
			renderV21SecondaryBtn(c, "dec-open-dispatch", "file", "编辑 DISPATCH.md", "打开或创建调度编排规则文件", th, func() {
				if ctrl.Callbacks.OnEditDispatchFile != nil {
					ctrl.Callbacks.OnEditDispatchFile()
				}
			})
			if ctrl.IsCustomDispatchActive() {
				renderV21SecondaryBtn(c, "dec-reset-dispatch", "refresh", "恢复默认", "恢复内置通用调度规则", th, func() {
					if ctrl.Callbacks.OnResetDispatchFile != nil {
						ctrl.Callbacks.OnResetDispatchFile()
					}
				})
			}
		})

		renderFormRow(c, "AI 编排", th, func() {
			c.Key("dec-refine-in")
			rIn := ui.TextInput(c, &ctrl.DispatchRefinePrompt).
				Height(32).
				Label("AI编排调度规则").
				Placeholder("一句话增改调度规则，如：发版节点必弹确认；先读文档再查埋点").
				FontSize(11.3).
				TextColor(th.TextPrimary).
				PlaceholderColor(ui.Hex("#5b5d69")).
				Background(th.InputBg).
				BorderColor(ui.RGBA(255, 255, 255, 0.09)).
				BorderWidth(0.9).
				Radius(8).
				Padding(6, 10).
				Grow(1)
			if rIn.Submitted() && !ctrl.RefiningDispatch {
				ctrl.TriggerRefineDispatch(now)
			}
			btnLbl := "AI 更新规则"
			if ctrl.RefiningDispatch {
				btnLbl = "编排中…"
			}
			renderV21SecondaryBtn(c, "dec-refine-btn", "", btnLbl, "用一句话更新 DISPATCH.md", th, func() {
				ctrl.TriggerRefineDispatch(now)
			})
		})

		renderFormRow(c, "纠错记忆", th, func() {
			fbSummary := "暂无记录（~/.onedrop/dispatch_feedback.yaml）"
			if ctrl.FeedbackCount > 0 {
				fbSummary = fmt.Sprintf("已记录 %d 条偏好（~/.onedrop/dispatch_feedback.yaml）", ctrl.FeedbackCount)
			}
			ui.Text(c, fbSummary).FontSize(11.4).TextColor(ui.Hex("#d4d4d8")).Grow(1).SingleLine()
			renderV21SecondaryBtn(c, "dec-open-fb", "log", "查看", "打开纠错记忆文件", th, func() {
				if ctrl.Callbacks.OnOpenFeedbackFile != nil {
					ctrl.Callbacks.OnOpenFeedbackFile()
				}
			})
			if ctrl.FeedbackCount > 0 {
				renderV21SecondaryBtn(c, "dec-clear-fb", "trash", "清空", "清空纠错记忆", th, func() {
					if ctrl.Callbacks.OnClearFeedback != nil {
						ctrl.Callbacks.OnClearFeedback()
					}
				})
			}
		})

		ui.Box(c).Height(1).Background(ui.RGBA(255, 255, 255, 0.065))

		ui.Text(c, "默认配置").FontSize(10.5).FontWeight(650).TextColor(ui.Hex("#7c7e8c")).SingleLine()

		renderFormRow(c, "默认引擎", th, func() {
			for _, spec := range runner.SupportedAgents() {
				sp := spec
				disp := AgentDisplayName(sp.ID)
				renderV21EngineIconPill(c, "set-agent:"+sp.ID, sp.ID, disp, "Agent:"+sp.ID, sp.ID == activeDefAgent.ID, th, func() {
					ctrl.SetDefaultAgent(sp.ID)
				})
			}
			c.Key("set-model-in")
			mIn := ui.TextInput(c, &ctrl.Model).
				Height(32).
				MaxWidth(240).
				Label("全局模型").
				Placeholder("留空使用默认").
				Font(fontCodeMono).
				FontSize(11.6).
				TextColor(th.TextPrimary).
				PlaceholderColor(ui.Hex("#5b5d69")).
				Background(th.InputBg).
				BorderColor(ui.RGBA(255, 255, 255, 0.09)).
				BorderWidth(0.9).
				Radius(8).
				Padding(6, 10).
				Grow(1)
			if mIn.Changed() || mIn.Submitted() {
				ctrl.SetModel(ctrl.Model)
			}
			defPing := ctrl.ModelPings[ModelPingSlotDefault]
			defTestLbl := "测试连通"
			if defPing != nil && defPing.Testing {
				defTestLbl = "测试中…"
			}
			renderV21SecondaryBtn(c, "set-ping", "", defTestLbl, "测试默认模型", th, func() {
				ctrl.StartModelPing(ModelPingSlotDefault, now)
			})
		})
		if defPing := ctrl.ModelPings[ModelPingSlotDefault]; defPing != nil {
			renderModelPingStatusStrip(c, "default", defPing, th)
		}

		renderFormRow(c, "Agent 会话", th, func() {
			renderV21SegmentPill(c, "set-sess-ephemeral", "", "临时会话", "临时会话", !ctrl.KeepSession, th, func() {
				ctrl.SetKeepSession(false)
			})
			renderV21SegmentPill(c, "set-sess-keep", "", "持久会话", "保留外部会话", ctrl.KeepSession, th, func() {
				ctrl.SetKeepSession(true)
			})
		})
	})
}

func renderModelPingStatusStrip(c *ui.Context, slot string, st *ModelPingState, th ThemeTokens) {
	if st == nil {
		return
	}
	c.Key("ping-status:" + slot)
	modelName := strings.TrimSpace(st.Model)
	if modelName == "" {
		modelName = "CLI 默认"
	}
	elapsedStr := ""
	if st.Elapsed > 0 {
		if st.Elapsed < time.Second {
			elapsedStr = fmt.Sprintf(" · %dms", st.Elapsed.Milliseconds())
		} else {
			elapsedStr = fmt.Sprintf(" · %.1fs", st.Elapsed.Seconds())
		}
	}

	var pillBg, pillBrd, pillInk, msgInk ui.Color
	var pillTxt, msgTxt string
	switch {
	case st.Testing:
		pillBg = ui.RGBA(255, 255, 255, 0.06)
		pillBrd = ui.RGBA(255, 255, 255, 0.14)
		pillInk = th.TextSecondary
		msgInk = th.TextMuted
		pillTxt = "测试中…"
		msgTxt = fmt.Sprintf("正在验证 %s · %s…", st.Agent, modelName)
	case st.OK:
		pillBg = ui.RGBA(16, 185, 129, 0.12)
		pillBrd = ui.RGBA(52, 211, 153, 0.32)
		pillInk = ui.Hex("#6ee7b7")
		msgInk = th.TextPrimary
		pillTxt = "✓ 通路" + elapsedStr
		msgTxt = compactPreview(st.Reply, 64)
	default:
		pillBg = th.FailBg
		pillBrd = th.FailBorder
		pillInk = th.FailText
		msgInk = th.FailText
		pillTxt = "✗ 不通" + elapsedStr
		msgTxt = compactPreview(st.ErrText, 64)
	}

	ui.Row(c).Padding(0, 0, 0, 104).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Box(c).
			Height(22).
			Padding(0, 8).
			Radius(6).
			Background(pillBg).
			Border(0.7, pillBrd).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Children(func() {
				ui.Text(c, pillTxt).FontSize(10.2).FontWeight(620).TextColor(pillInk).SingleLine()
			})
		if msgTxt != "" {
			ui.Text(c, msgTxt).FontSize(11.0).TextColor(msgInk).Grow(1).SingleLine()
		}
	})
}

func renderSettingsAppearanceTab(c *ui.Context, ctrl *Controller, th ThemeTokens) {
	ui.Text(c, "主题与交互动效").FontSize(11.6).TextColor(ui.Hex("#8c8e9a"))

	renderV21WellCard(c, func() {
		renderFormRow(c, "界面主题", th, func() {
			renderThemeSegmentPill(c, "set-th-plasma", true, "等离子星环", th.Name == ThemeModePlasma, th, func() {
				ctrl.SetTheme(ThemeModePlasma)
			})
			renderThemeSegmentPill(c, "set-th-mono", false, "静谧黑曜", th.Name == ThemeModeMono, th, func() {
				ctrl.SetTheme(ThemeModeMono)
			})
		})

		renderFormRow(c, "星环音效", th, func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "收起与展开音效").FontSize(12.0).FontWeight(560).TextColor(th.TextPrimary)
				ui.Text(c, "收起节点与还原画布时播放提示音").FontSize(10.6).TextColor(ui.Hex("#6e707d"))
			})
			renderV22ToggleSwitch(c, "set-bh-sfx", "黑洞空间音效开关", ctrl.SoundEnabled, th, func() {
				ctrl.ToggleSound()
			})
		})

		renderFormRow(c, "减弱动态", th, func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "减弱界面动效").FontSize(12.0).FontWeight(560).TextColor(th.TextPrimary)
				ui.Text(c, "关闭旋转光边与过渡动画").FontSize(10.6).TextColor(ui.Hex("#6e707d"))
			})
			renderV22ToggleSwitch(c, "set-reduced-motion", "减弱动态效果", ctrl.ReducedMotion, th, func() {
				ctrl.ReducedMotion = !ctrl.ReducedMotion
				if ctrl.ReducedMotion {
					ctrl.SettingsTabAnimAt = time.Time{}
					ctrl.SettingsTabPos = float32(ctrl.SettingsTab)
				}
				ctrl.emitConfigChange()
				ctrl.emitChange()
			})
		})
	})
}

func renderSettingsDirectoryTab(c *ui.Context, ctrl *Controller, th ThemeTokens, now time.Time) {
	ui.Text(c, "目录、终端与定时任务").FontSize(11.6).TextColor(ui.Hex("#8c8e9a"))

	sentinelCount := 0
	for _, d := range ctrl.Drops {
		if d != nil && d.IsEnabled() && d.Watch.IsConfigured() {
			sentinelCount++
		}
	}
	sentinelTxt := fmt.Sprintf("%d 个定时任务运行中", sentinelCount)
	sentinelBtnTxt := "暂停全部定时"
	if ctrl.SentinelsPaused {
		sentinelTxt = fmt.Sprintf("已暂停全部定时任务（共 %d 个）", sentinelCount)
		sentinelBtnTxt = "恢复全部定时"
	}

	renderV21WellCardCompact(c, func() {
		renderFormRow(c, "命令行工具", th, func() {
			cliDesc := "onedrop · 外部脚本推送桌面提醒 / Agent 免装 Skill 建节点"
			if ctrl.CLIStatus.Installed && ctrl.CLIStatus.LinkPath != "" {
				short := shortenHomePathForUI(ctrl.CLIStatus.LinkPath)
				if ctrl.CLIStatus.InPATH {
					cliDesc = "已就绪 · " + short
				} else {
					cliDesc = "已链接 · " + short + "（需加入 PATH）"
				}
			}
			ui.Text(c, cliDesc).FontSize(11.6).TextColor(ui.Hex("#d4d4d8")).Grow(1).SingleLine()
			if ctrl.CLIStatus.Installed {
				renderV21SecondaryBtn(c, "set-install-cli", "", "重新链接", "安装CLI到PATH", th, func() {
					ctrl.InstallCLI(now)
				})
			} else {
				renderV21PrimaryBtn(c, "set-install-cli", "", "安装到 PATH", "安装CLI到PATH", th, func() {
					ctrl.InstallCLI(now)
				})
			}
		})

		renderFormRow(c, "配套 Skill", th, func() {
			ui.Text(c, "onedrop-workflow · 可选全局沉淀（不装也可调 onedrop skill）").FontSize(11.6).TextColor(ui.Hex("#d4d4d8")).Grow(1).SingleLine()
			renderV21SecondaryBtn(c, "set-install-skill", "", "安装 / 更新", "安装规则Skill", th, func() {
				if ctrl.Callbacks.OnInstallSkill != nil {
					if _, err := ctrl.Callbacks.OnInstallSkill(); err != nil {
						ctrl.ShowToast("安装失败: "+err.Error(), now)
					} else {
						ctrl.ShowToast("已安装 onedrop-workflow Skill", now)
					}
				}
			})
		})

		renderFormRow(c, "定时哨兵", th, func() {
			ui.Text(c, sentinelTxt).FontSize(11.6).TextColor(ui.Hex("#d4d4d8")).Grow(1).SingleLine()
			renderV21SecondaryBtn(c, "set-toggle-sentinel", "bell", sentinelBtnTxt, "切换定时哨兵状态", th, func() {
				ctrl.ToggleSentinelsPaused()
			})
		})

		renderFormRow(c, "默认目录", th, func() {
			c.Key("set-cwd-in")
			cwdIn := ui.TextInput(c, &ctrl.DefaultCWD).
				Height(32).
				Label("全局启动目录").
				Placeholder("~/.onedrop/workspace").
				Font(fontCodeMono).
				FontSize(11.6).
				TextColor(th.TextPrimary).
				PlaceholderColor(ui.Hex("#5b5d69")).
				Background(th.InputBg).
				BorderColor(ui.RGBA(255, 255, 255, 0.09)).
				BorderWidth(0.9).
				Radius(8).
				Padding(6, 10).
				Grow(1)
			if cwdIn.Changed() || cwdIn.Submitted() {
				ctrl.SetDefaultCWD(ctrl.DefaultCWD)
			}
			renderV21SecondaryBtn(c, "set-pick-cwd", "folder", "选择文件夹…", "选择默认目录", th, func() {
				if ctrl.Callbacks.OnPickDirectory != nil {
					ctrl.Callbacks.OnPickDirectory(ctrl.DefaultCWD, func(picked string) {
						ctrl.SetDefaultCWD(picked)
					})
				}
			})
		})

		renderFormRow(c, "接管终端", th, func() {
			c.Key("set-term-in")
			termIn := ui.TextInput(c, &ctrl.TerminalApp).
				Height(32).
				Label("接管终端路径").
				Placeholder("Terminal.app").
				Font(fontCodeMono).
				FontSize(11.6).
				TextColor(th.TextPrimary).
				PlaceholderColor(ui.Hex("#5b5d69")).
				Background(th.InputBg).
				BorderColor(ui.RGBA(255, 255, 255, 0.09)).
				BorderWidth(0.9).
				Radius(8).
				Padding(6, 10).
				Grow(1)
			if termIn.Changed() || termIn.Submitted() {
				ctrl.SetTerminalApp(ctrl.TerminalApp)
			}
			renderV21SecondaryBtn(c, "set-pick-term", "terminal", "选择应用…", "选择接管终端", th, func() {
				if ctrl.Callbacks.OnPickTerminal != nil {
					ctrl.Callbacks.OnPickTerminal(ctrl.TerminalApp, func(picked string) {
						ctrl.SetTerminalApp(picked)
					})
				}
			})
		})

		renderFormRow(c, "本地数据", th, func() {
			renderV21SecondaryBtn(c, "set-drops-dir", "folder", "节点目录 ~/.onedrop/drops/", "打开节点目录", th, func() {
				if ctrl.Callbacks.OnOpenDropsDir != nil {
					ctrl.Callbacks.OnOpenDropsDir()
				}
			})
			renderV21SecondaryBtn(c, "set-registry-file", "file", "注册表 registry.yaml", "打开注册表", th, func() {
				if ctrl.Callbacks.OnOpenPath != nil {
					ctrl.Callbacks.OnOpenPath(resolveRegistryPath(ctrl))
				}
			})
			renderV21SecondaryBtn(c, "set-logs-dir", "log", "本地日志 ~/.onedrop/logs/", "打开本地日志目录", th, func() {
				if ctrl.Callbacks.OnOpenLogsDir != nil {
					ctrl.Callbacks.OnOpenLogsDir()
				}
			})
			renderV21SecondaryBtn(c, "set-copy-diag", "copy", "复制排障包", "复制全量环境状态、校验错误、最近失败日志与 Agent 排障地图", th, func() {
				ctrl.CopyDiagnostic("", now)
			})
		})

		renderFormRow(c, "运行日志", th, func() {
			logSum := ctrl.EffectiveLogSummary(now)
			logTxt := "暂无本地运行日志（不影响执行统计）"
			if logSum.TotalCount > 0 {
				logTxt = fmt.Sprintf("共 %d 条本地日志 · %s（不影响执行统计）", logSum.TotalCount, formatLogBytes(logSum.TotalBytes))
			}
			ui.Text(c, logTxt).FontSize(11.3).TextColor(ui.Hex("#d4d4d8")).Grow(1).SingleLine()

			renderV21SecondaryBtn(c, "set-clear-old-logs", "", "清理 7 天前", "清理7天前日志", th, func() {
				ctrl.ClearOldLogs(7*24*time.Hour, now)
			})
			clearArmed := ctrl.IsClearLogsArmed(now)
			clearLbl := "清空全部日志"
			if clearArmed {
				clearLbl = "确认清空？"
			}
			renderV21DangerActionBtn(c, "set-clear-all-logs", "trash", clearLbl, "清空全部日志", clearArmed, th, func() {
				if logSum.TotalCount == 0 || clearArmed {
					ctrl.ClearAllLogs(now)
				} else {
					ctrl.ArmClearLogs(now)
				}
			})
		})

		if !ctrl.UninstallPromptOpen {
			renderFormRow(c, "卸载应用", th, func() {
				ui.Text(c, "可选择仅卸载应用与 CLI，或连同 ~/.onedrop/ 指令与数据全部移除").FontSize(11.2).TextColor(ui.Hex("#8c8e9a")).Grow(1).SingleLine()
				renderV21SecondaryBtn(c, "set-uninstall-open", "trash", "卸载 OneDrop…", "卸载OneDrop", th, func() {
					ctrl.OpenUninstallPrompt()
				})
			})
		} else {
			ui.Column(c).
				Padding(9, 12).
				Radius(10).
				Background(th.FailBg).
				Border(0.85, th.FailBorder).
				Gap(7).
				Children(func() {
					ui.Text(c, "是否连同 ~/.onedrop/ 下所有指令、配置、日志与配套 Skill 全部移除？（删除后不可恢复）").FontSize(11.3).FontWeight(560).TextColor(th.FailText)
					ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
						renderV21SecondaryBtn(c, "set-uninstall-keep", "", "仅卸应用与 CLI（保留指令）", "仅卸载应用和CLI", th, func() {
							ctrl.ConfirmUninstallApp(false, now)
						})
						purgeArmed := ctrl.IsUninstallPurgeArmed(now)
						purgeLbl := "全部彻底移除"
						if purgeArmed {
							purgeLbl = "确认清空全部？"
						}
						renderV21HeaderDangerPill(c, "set-uninstall-purge", "trash", purgeLbl, "彻底移除全部指令和CLI", purgeArmed, th, func() {
							if purgeArmed {
								ctrl.ConfirmUninstallApp(true, now)
							} else {
								ctrl.ArmUninstallPurge(now)
							}
						})
						ui.Spacer(c)
						renderV21SecondaryBtn(c, "set-uninstall-cancel", "", "取消", "取消卸载", th, func() {
							ctrl.CancelUninstallPrompt()
						})
					})
				})
		}
	})
}

func renderV21WellCardCompact(c *ui.Context, children func()) {
	ui.Column(c).
		Padding(16, 20).
		Gap(8).
		Radius(16).
		Background(ui.Hex("#0c0d11")).
		Border(0.9, ui.RGBA(255, 255, 255, 0.068)).
		Children(children)
}

func renderV22ToggleSwitch(c *ui.Context, key, aria string, on bool, th ThemeTokens, onClick func()) {
	c.Key(key)
	btn := ui.Box(c).
		Size(40, 22).
		Radius(11).
		Cursor(ui.CursorPointer).
		Shrink(0).
		Label(aria)
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		if on {
			c0, c1 := ui.Hex("#10B981"), ui.Hex("#059669")
			if th.Name == ThemeModePlasma {
				c0, c1 = ui.Hex("#F59E0B"), ui.Hex("#D97706")
			}
			p.FillGradient(r, ui.LinearGradient{
				Angle: 135,
				Stops: []ui.GradientStop{
					{Color: c0, At: 0},
					{Color: c1, At: 1},
				},
			}, 11)
			p.Stroke(r, ui.RGBA(255, 255, 255, 0.22), 11, 0.8)
			p.Line(r.X+10.5, r.Y+7.5, r.X+10.5, r.Y+14.5, 1.4, ui.RGBA(255, 255, 255, 0.85))
			p.Shadow(ui.Rect{X: r.X + 21, Y: r.Y + 3, W: 16, H: 16}, 8, 0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.35))
			p.Fill(ui.Rect{X: r.X + 21, Y: r.Y + 3, W: 16, H: 16}, ui.Hex("#FFFFFF"), 8)
		} else {
			p.Fill(r, ui.Hex("#111218"), 11)
			p.Stroke(r, ui.RGBA(255, 255, 255, 0.14), 11, 0.9)
			p.Stroke(ui.Rect{X: r.X + 27.5, Y: r.Y + 8.0, W: 6, H: 6}, ui.RGBA(255, 255, 255, 0.22), 3, 1.1)
			p.Fill(ui.Rect{X: r.X + 3, Y: r.Y + 3, W: 16, H: 16}, ui.Hex("#646B78"), 8)
		}
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func resolveRegistryPath(ctrl *Controller) string {
	for _, d := range ctrl.Drops {
		if d != nil && strings.TrimSpace(d.Dir) != "" {
			return filepath.Join(filepath.Dir(filepath.Dir(d.Dir)), "registry.yaml")
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".onedrop", "registry.yaml")
}

// =========================================================================
// SCREEN 8: V21 HOVER TOOLTIP & SHARED PRIMITIVES
// =========================================================================

// attachDropTooltip attaches a V22 optical obsidian glass trigger & timing inspector tooltip
// populated from DROP.md across Overview, Focus, and Dispatch (compact) surfaces.
func attachDropTooltip(c *ui.Context, anchor ui.Element, ctrl *Controller, d *drop.Drop, compact bool) {
	if d == nil {
		return
	}
	th := ctrl.ActiveTheme()
	resolvedEng := ctrl.ResolvedEngineForDrop(d)
	hhmm := ctrl.LastCompletedHHMM(d.ID)
	snap := ctrl.LastRunSnapshot(d.ID)
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	rows := buildDropTooltipRows(ctrl, d, now, compact)

	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		minW, maxW := float32(264), float32(316)
		if compact {
			minW, maxW = 224, 272
		}
		tip.AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).
			Margin(0, 0, 8, 0).
			MinWidth(minW).
			MaxWidth(maxW).
			Padding(0).
			Radius(14).
			Shadow(0, 20, 44, 0, ui.RGBA(0, 0, 0, 0.62))
		tip.Draw(func(p *ui.Painter, r ui.Rect) {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(26, 28, 36, 0.98), At: 0},
					{Color: ui.RGBA(13, 14, 19, 0.98), At: 1},
				},
			}, 14)
			p.Stroke(r, ui.RGBA(255, 255, 255, 0.13), 14, 1.0)
			if r.W > 32 {
				specR := ui.Rect{X: r.X + 16, Y: r.Y + 0.8, W: r.W - 32, H: 1.0}
				p.FillGradient(specR, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(255, 255, 255, 0.0), At: 0},
						{Color: ui.RGBA(255, 255, 255, 0.22), At: 0.5},
						{Color: ui.RGBA(255, 255, 255, 0.0), At: 1},
					},
				}, 0.5)
			}
		})
		tip.Children(func() {
			ui.Column(c).AlignItems(ui.Stretch).Children(func() {
				// Zone 1: Header (agent glyph + title + subtle semantic status + 1-line role summary)
				ui.Column(c).Padding(11, 13, 9, 13).Gap(4).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Box(c).Size(15, 15).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
							paintAgentIcon(p, r, resolvedEng)
						})
						ui.Text(c, d.Title).FontSize(12.8).FontWeight(680).TextColor(th.TextPrimary).Grow(1).Shrink(1).MinWidth(0).SingleLine()

						statusText, statusCol := tooltipStatusTag(snap, hhmm, th)
						if statusText != "" {
							dotCol := statusCol
							if statusText == "待命" {
								dotCol = ui.RGBA(148, 154, 170, 0.45)
							}
							ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(0).Children(func() {
								ui.Box(c).Size(5.5, 5.5).Radius(2.75).Background(dotCol)
								ui.Text(c, statusText).FontSize(10.0).FontWeight(560).TextColor(statusCol).SingleLine()
							})
						}
					})
					if !compact {
						if desc := strings.TrimSpace(d.Description); desc != "" {
							ui.Text(c, compactPreview(desc, 44)).FontSize(11.0).TextColor(th.TextSecondary).SingleLine()
						}
					}
				})

				ui.Box(c).Height(1).Background(ui.RGBA(255, 255, 255, 0.065))

				// Zone 2: Structured Trigger / Timing / Upstream / Output KV Body
				ui.Column(c).Padding(9, 13, 10, 13).Gap(7).Children(func() {
					for _, row := range rows {
						r := row
						ui.Row(c).AlignItems(ui.Start).Gap(8).Children(func() {
							ui.Row(c).Width(74).Shrink(0).AlignItems(ui.Center).Gap(5).Padding(1, 0, 0, 0).Children(func() {
								ui.Box(c).Size(12, 12).Shrink(0).Draw(func(p *ui.Painter, rect ui.Rect) {
									paintWonderIcon(p, r.Icon, rect, ui.Hex("#7E8394"))
								})
								ui.Text(c, r.Label).FontSize(10.8).TextColor(ui.Hex("#828799")).SingleLine()
							})
							ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
								ui.Text(c, r.Value).FontSize(11.2).FontWeight(500).TextColor(th.TextPrimary).Shrink(1).MinWidth(0)
								if r.Tag != "" {
									tagBg := ui.RGBA(255, 255, 255, 0.07)
									tagInk := th.TextSecondary
									if r.AccentTag {
										tagBg = th.AccentPillBg
										tagInk = th.AccentPillInk
									}
									ui.Box(c).
										Padding(1, 6).
										Radius(999).
										Background(tagBg).
										Shrink(0).
										Children(func() {
											ui.Text(c, r.Tag).FontSize(9.5).FontWeight(600).TextColor(tagInk).SingleLine()
										})
								}
							})
						})
					}
				})

				// Zone 3: Quiet Engine / Model & Execution Policy Footer
				if !compact {
					ui.Box(c).Height(1).Background(ui.RGBA(255, 255, 255, 0.065))
					engText := AgentDisplayName(resolvedEng)
					if m := compactModelOnly(d); m != "" {
						engText += " · " + m
					}
					metaRight := dropFooterPolicySummary(d)
					ui.Row(c).Padding(7, 13, 9, 13).AlignItems(ui.Center).Gap(8).Children(func() {
						eEl := ui.Text(c, engText).FontSize(10.0).TextColor(ui.Hex("#7E8394")).Grow(1).Shrink(1).MinWidth(0).SingleLine()
						applySmartMono(eEl, engText)
						if metaRight != "" {
							ui.Text(c, metaRight).FontSize(10.0).TextColor(ui.Hex("#717684")).Shrink(0).SingleLine()
						}
					})
				}
			})
		})
	})
}

type tooltipInspectorRow struct {
	Icon      string
	Label     string
	Value     string
	Tag       string
	AccentTag bool
}

func buildDropTooltipRows(ctrl *Controller, d *drop.Drop, now time.Time, compact bool) []tooltipInspectorRow {
	if d == nil {
		return nil
	}
	rows := make([]tooltipInspectorRow, 0, 4)

	// 1. 执行时机
	timingVal, timingTag, timingAccent := tooltipTimingSpec(d, now)
	rows = append(rows, tooltipInspectorRow{
		Icon:      "clock",
		Label:     "执行时机",
		Value:     timingVal,
		Tag:       timingTag,
		AccentTag: timingAccent,
	})

	// 2. 触发条件
	if condVal := tooltipConditionSpec(d); condVal != "" {
		rows = append(rows, tooltipInspectorRow{
			Icon:  "target",
			Label: "触发条件",
			Value: condVal,
		})
	}

	// 3. 上游串联 (only when chained via after:)
	if len(d.After) > 0 {
		upTitles := make([]string, 0, len(d.After))
		for _, id := range d.After {
			name := strings.TrimSpace(id)
			if ctrl != nil {
				if up := ctrl.DropByID(id); up != nil && strings.TrimSpace(up.Title) != "" {
					name = strings.TrimSpace(up.Title)
				}
			}
			if name != "" {
				upTitles = append(upTitles, name)
			}
		}
		if len(upTitles) > 0 {
			rows = append(rows, tooltipInspectorRow{
				Icon:  "serial",
				Label: "上游串联",
				Value: strings.Join(upTitles, "、"),
			})
		}
	}

	// 4. 输出形态 (omitted in compact Dispatch mode)
	if !compact {
		outIcon, outVal := tooltipOutputSpec(d)
		rows = append(rows, tooltipInspectorRow{
			Icon:  outIcon,
			Label: "输出形态",
			Value: outVal,
		})
	}

	return rows
}

func tooltipTimingSpec(d *drop.Drop, now time.Time) (val, tag string, accent bool) {
	var parts []string
	if d.Watch.IsConfigured() {
		every := strings.TrimSpace(d.Watch.Every)
		sched := strings.TrimSpace(d.Watch.ScheduleSummary(now))
		if every != "" {
			parts = append(parts, "每 "+every)
		}
		if next, ok := d.Watch.NextSchedule(now); ok {
			nextLabel := "下次 " + next.Format("01-02 15:04")
			if next.Year() == now.Year() && next.YearDay() == now.YearDay() {
				nextLabel = "下次 " + next.Format("15:04")
			}
			if every == "" && sched != "" && !strings.Contains(sched, next.Format("15:04")) {
				parts = append(parts, sched, nextLabel)
			} else if every == "" && sched != "" && strings.HasPrefix(sched, "今天 ") {
				parts = append(parts, "今天", nextLabel)
			} else {
				parts = append(parts, nextLabel)
			}
		} else if every == "" && sched != "" && strings.TrimSpace(d.Watch.Dir) == "" {
			parts = append(parts, sched)
		}
		if dir := strings.TrimSpace(d.Watch.Dir); dir != "" {
			parts = append(parts, "监听 "+compactPreview(dir, 22))
		}
		if every != "" || d.Watch.HasWallClock() {
			tag = "定时巡检"
			accent = true
		} else if strings.TrimSpace(d.Watch.Dir) != "" {
			tag = "目录监听"
			accent = true
		}
	}
	if d.Match.AutoRun {
		parts = append(parts, "命中即自动执行")
		if tag == "" {
			tag = "自动直跑"
			accent = true
		}
	}
	if d.Task {
		parts = append(parts, "支持无输入一键运行")
	}
	if len(parts) == 0 {
		switch {
		case len(d.After) > 0:
			parts = append(parts, "上游完成后自动接力")
		case d.Match.HasRules():
			parts = append(parts, "匹配输入后手动触发")
		default:
			parts = append(parts, "手动点击运行")
		}
	}
	return strings.Join(parts, " · "), tag, accent
}

func tooltipConditionSpec(d *drop.Drop) string {
	var parts []string
	if len(d.Match.Kinds) > 0 {
		kindLabels := make([]string, 0, len(d.Match.Kinds))
		for _, k := range d.Match.Kinds {
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "url":
				kindLabels = append(kindLabels, "链接")
			case "file":
				kindLabels = append(kindLabels, "文件")
			case "image":
				kindLabels = append(kindLabels, "图片")
			case "text":
				kindLabels = append(kindLabels, "文本")
			case "clipboard":
				kindLabels = append(kindLabels, "剪贴板")
			default:
				if s := strings.TrimSpace(k); s != "" {
					kindLabels = append(kindLabels, s)
				}
			}
		}
		if len(kindLabels) > 0 {
			parts = append(parts, strings.Join(kindLabels, " / "))
		}
	}
	if len(d.Match.Extensions) > 0 {
		exts := d.Match.Extensions
		if len(exts) > 4 {
			parts = append(parts, strings.Join(exts[:4], " ")+"…")
		} else {
			parts = append(parts, strings.Join(exts, " "))
		}
	}
	if glob := strings.TrimSpace(d.Match.FilenameGlob); glob != "" {
		parts = append(parts, compactPreview(glob, 28))
	}
	urlHint := humanizeRegexHint(d.Match.URLRegex, true)
	if urlHint != "" {
		parts = append(parts, urlHint)
	}
	if textHint := humanizeRegexHint(d.Match.TextRegex, false); textHint != "" {
		if urlHint == "" || (!strings.Contains(textHint, urlHint) && !strings.Contains(urlHint, textHint)) {
			parts = append(parts, textHint)
		}
	}
	if d.Match.MinFiles > 1 {
		parts = append(parts, fmt.Sprintf("≥%d 文件", d.Match.MinFiles))
	}
	if d.Match.MinLines > 1 {
		parts = append(parts, fmt.Sprintf("≥%d 行", d.Match.MinLines))
	}
	if len(parts) == 0 {
		if d.Watch.IsConfigured() && !d.Match.HasRules() {
			if strings.TrimSpace(d.Watch.Dir) != "" {
				return "目录文件变动触发"
			}
			return "按计划自动唤醒"
		}
		if !d.Match.HasRules() && d.Task {
			return "无输入要求（直接运行）"
		}
		if badge := strings.TrimSpace(d.MatchBadge()); badge != "" {
			return badge
		}
		return "任意输入"
	}
	return strings.Join(parts, " · ")
}

func tooltipOutputSpec(d *drop.Drop) (icon, val string) {
	switch d.Output {
	case drop.OutputSticky:
		tierLabel := "标准"
		switch d.Sticky.EffectiveDefaultTier(d.Card) {
		case "peek":
			tierLabel = "精简"
		case "wide":
			tierLabel = "宽幅"
		case "silent":
			tierLabel = "静默"
		}
		refreshLabel := "独立贴板"
		if d.Sticky.ShouldReplace() {
			refreshLabel = "原地更新"
		}
		return "pin", "桌面便签 · " + tierLabel + " · " + refreshLabel
	case drop.OutputCopy:
		return "copy", "结果自动复制至剪贴板"
	case drop.OutputFile:
		return "file", "写入本地输出文件"
	default:
		return "list", "主面板结果卡"
	}
}

func dropFooterPolicySummary(d *drop.Drop) string {
	if d == nil {
		return ""
	}
	var parts []string
	switch strings.ToLower(strings.TrimSpace(d.Permission)) {
	case "full":
		parts = append(parts, "完整权限")
	case "controlled":
		parts = append(parts, "受控写入")
	default:
		parts = append(parts, "只读")
	}
	if strings.EqualFold(strings.TrimSpace(d.MCP), "inherit") {
		parts = append(parts, "MCP")
	}
	if d.Session == drop.SessionContinue || d.Session == drop.SessionKeep || (d.Session == "" && d.KeepSession != nil && *d.KeepSession) {
		parts = append(parts, "保留会话")
	}
	return strings.Join(parts, " · ")
}

func humanizeRegexHint(raw string, isURL bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip inline flags, outer anchors, and common word boundaries / tail wildcards.
	for _, prefix := range []string{"(?i)", "(?m)", "(?s)", "^"} {
		s = strings.TrimPrefix(s, prefix)
	}
	s = strings.TrimSuffix(s, "$")
	s = unwrapOuterParens(s)

	repl := strings.NewReplacer(
		`\b`, "",
		`[^\s]+`, "",
		`[^\s]*`, "",
		`\S+`, "",
		`\S*`, "",
		`\.`, ".",
		`\/`, "/",
		`\-`, "-",
		`\_`, "_",
		`\:`, ":",
	)
	s = repl.Replace(s)
	s = stripOptionalHTTPS(s)
	_ = isURL

	branches := splitTopLevelAlternations(s)
	cleaned := make([]string, 0, 3)
	for _, br := range branches {
		hint := cleanRegexBranch(br)
		if hint == "" {
			continue
		}
		dup := false
		for _, prev := range cleaned {
			if prev == hint {
				dup = true
				break
			}
		}
		if !dup {
			cleaned = append(cleaned, hint)
			if len(cleaned) >= 3 {
				break
			}
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	return compactPreview(strings.Join(cleaned, " / "), 36)
}

func unwrapOuterParens(s string) string {
	for len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' {
		depth := 0
		wrapsAll := true
		for i := 0; i < len(s); i++ {
			switch s[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 && i < len(s)-1 {
					wrapsAll = false
				}
			}
			if !wrapsAll {
				break
			}
		}
		if !wrapsAll || depth != 0 {
			break
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func stripOptionalHTTPS(s string) string {
	lower := strings.ToLower(s)
	for _, p := range []string{"https?://", "http://", "https://"} {
		for {
			idx := strings.Index(lower, p)
			if idx < 0 {
				break
			}
			s = s[:idx] + s[idx+len(p):]
			lower = strings.ToLower(s)
		}
	}
	return s
}

func splitTopLevelAlternations(s string) []string {
	var out []string
	depth, bracket := 0, 0
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		switch s[i] {
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '(':
			if bracket == 0 {
				depth++
			}
		case ')':
			if bracket == 0 && depth > 0 {
				depth--
			}
		case '|':
			if depth == 0 && bracket == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func cleanRegexBranch(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Replace bracketed character classes like [a-z0-9_]+ -> *
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '[' {
			end := i + 1
			for end < len(s) && s[end] != ']' {
				if s[end] == '\\' && end+1 < len(s) {
					end++
				}
				end++
			}
			if end < len(s) {
				i = end
				if i+1 < len(s) && (s[i+1] == '+' || s[i+1] == '*') {
					i++
				}
				b.WriteByte('*')
				continue
			}
		}
		b.WriteByte(s[i])
	}
	s = b.String()

	// Simplify parenthesized groups: strip optional (-suffix)?, keep 1..2 items or first/*
	for {
		openIdx := strings.LastIndexByte(s, '(')
		if openIdx < 0 {
			break
		}
		closeRel := strings.IndexByte(s[openIdx:], ')')
		if closeRel < 0 {
			s = s[:openIdx] + s[openIdx+1:]
			continue
		}
		closeIdx := openIdx + closeRel
		inner := s[openIdx+1 : closeIdx]
		inner = strings.TrimPrefix(inner, "?:")
		optional := closeIdx+1 < len(s) && s[closeIdx+1] == '?'
		afterEnd := closeIdx + 1
		if optional {
			afterEnd++
		}
		var rep string
		if optional && !strings.Contains(inner, "|") {
			rep = ""
		} else {
			parts := strings.Split(inner, "|")
			var cleanParts []string
			for _, pt := range parts {
				pt = strings.TrimRight(strings.TrimSpace(pt), "?+")
				if pt != "" {
					cleanParts = append(cleanParts, pt)
				}
			}
			switch {
			case len(cleanParts) == 0:
				rep = ""
			case len(cleanParts) == 1:
				rep = cleanParts[0]
			case len(cleanParts) == 2:
				rep = cleanParts[0] + "|" + cleanParts[1]
			default:
				rep = cleanParts[0] + "/*"
			}
		}
		s = s[:openIdx] + rep + s[afterEnd:]
	}

	s = strings.NewReplacer(
		`\d+`, `*`,
		`\d`, `*`,
		`\w+`, `*`,
		`.*`, ` `,
		`.+`, ` `,
		`?`, ``,
		`+`, ``,
		`{`, ``,
		`}`, ``,
		`\`, ``,
	).Replace(s)

	for strings.Contains(s, "**") {
		s = strings.ReplaceAll(s, "**", "*")
	}
	for strings.Contains(s, "/*/*") {
		s = strings.ReplaceAll(s, "/*/*", "/*")
	}
	fields := strings.Fields(s)
	return strings.TrimRight(strings.Join(fields, " "), "/|.")
}

func tooltipStatusTag(snap *NodeLiveState, hhmm string, th ThemeTokens) (string, ui.Color) {
	if snap != nil && snap.Status == runner.StatusRunning {
		return "运行中 " + formatElapsed(snap.Elapsed), th.RunTagInk
	}
	verdict := ""
	col := th.TextMuted
	if snap != nil && snap.Result != nil {
		if !snap.Result.Passed || snap.Result.Status == "fail" {
			verdict = "失败"
			col = th.FailText
		} else if snap.Result.Status == "warn" {
			verdict = "告警"
			col = th.RunTagInk
		} else {
			verdict = "正常"
			col = ui.Hex("#6ee7b7")
		}
	}
	switch {
	case hhmm != "" && (verdict == "失败" || verdict == "告警"):
		return fmt.Sprintf("上次 %s · %s", hhmm, verdict), col
	case hhmm != "":
		return "上次 " + hhmm, col
	case verdict != "":
		return verdict, col
	default:
		return "待命", th.TextMuted
	}
}

func dropTriggerSummary(d *drop.Drop) string {
	if d == nil {
		return ""
	}
	var parts []string
	if d.Watch.IsConfigured() {
		if sched := d.Watch.ScheduleSummary(time.Now()); sched != "" {
			parts = append(parts, "定时 "+sched)
		}
		if dir := strings.TrimSpace(d.Watch.Dir); dir != "" {
			parts = append(parts, "监听 "+dir)
		}
	}
	if len(d.After) > 0 {
		parts = append(parts, "接上游 "+strings.Join(d.After, ", "))
	}
	if len(d.Match.Extensions) > 0 {
		parts = append(parts, strings.Join(d.Match.Extensions, " / "))
	} else if len(d.Match.Kinds) > 0 {
		parts = append(parts, strings.Join(d.Match.Kinds, " / "))
	}
	if glob := strings.TrimSpace(d.Match.FilenameGlob); glob != "" {
		parts = append(parts, glob)
	}
	if d.Task && len(parts) == 0 {
		parts = append(parts, "一键运行")
	}
	if len(parts) == 0 {
		return d.MatchBadge()
	}
	return strings.Join(parts, " · ")
}

func dropOutputSummary(d *drop.Drop) string {
	if d == nil {
		return "结果卡"
	}
	switch d.Output {
	case drop.OutputSticky:
		return "桌面便签"
	case drop.OutputCopy:
		return "自动复制"
	case drop.OutputFile:
		return "输出文件"
	default:
		return "结果卡"
	}
}

func compactModelOnly(d *drop.Drop) string {
	if d == nil {
		return ""
	}
	if m := strings.TrimSpace(d.Model); m != "" {
		return compactPreview(m, 16)
	}
	return ""
}

// =========================================================================
// V21 SHARED UI HELPERS & PAINTERS
// =========================================================================

func overviewCoreHoverMag(ctrl *Controller) float32 {
	if ctrl == nil || !ctrl.OverviewHovering || ctrl.BHT > 0.015 {
		return 0
	}
	d := float32(math.Hypot(float64(ctrl.OverviewPtrX-bhCenterX), float64(ctrl.OverviewPtrY-bhCenterY)))
	if d >= 135 {
		return 0
	}
	return 0.78 * smoothstep32(0, 1, (135-d)/70.0)
}

func paintChamberWellSpacetime(p *ui.Painter, r ui.Rect, ctrl *Controller, th ThemeTokens) {
	p.Fill(r, th.Well, 16)
	p.Clip(r, 16, func() {
		paintChamberAmbientWash(p, r, th)

		dropMag := overviewCoreHoverMag(ctrl)
		warpWell := float32(0)
		panX, panY := float32(0), float32(0)
		if ctrl != nil {
			warpWell = ctrl.BHT
			panX, panY = ctrl.PanX, ctrl.PanY
		}
		coreX := r.X + bhCenterX + panX
		coreY := r.Y + bhCenterY + panY

		if dropMag > 0.01 && warpWell <= 0.015 {
			spotCol := ui.RGBA(226, 232, 248, 0.13*dropMag)
			spotMid := ui.RGBA(180, 192, 224, 0.055*dropMag)
			if th.Name == ThemeModePlasma {
				spotCol = ui.RGBA(251, 191, 36, 0.14*dropMag)
				spotMid = ui.RGBA(167, 139, 250, 0.07*dropMag)
			}
			const spotR = 195
			p.FillRadialGradient(ui.Rect{X: coreX - spotR, Y: coreY - spotR, W: spotR * 2, H: spotR * 2}, ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.5},
				Radius: spotR,
				Stops: []ui.GradientStop{
					{Color: spotCol, At: 0},
					{Color: spotMid, At: 0.48},
					{Color: ui.Transparent, At: 1.0},
				},
			}, spotR)
		}

		const (
			cols = 42
			rows = 21
		)
		dxStep := r.W / float32(cols)
		dyStep := r.H / float32(rows)
		dotRGB := func(a float32) ui.Color {
			if th.Name == ThemeModePlasma {
				return ui.RGBA(251, 191, 36, a)
			}
			return ui.RGBA(226, 232, 248, a)
		}
		baseCol := dotRGB(0.052)
		hasWarp := warpWell > 0.015
		hasLens := !hasWarp && dropMag > 0.01
		const lensR2 = float32(170.0 * 170.0)
		var baseGridPath ui.Path
		hasBaseDots := false
		for row := 1; row < rows; row++ {
			py0 := r.Y + float32(row)*dyStep
			vy := py0 - coreY
			vy2 := vy * vy
			for col := 1; col < cols; col++ {
				px := r.X + float32(col)*dxStep
				py := py0
				if !hasWarp && !hasLens {
					baseGridPath.Circle(px, py, 0.78)
					hasBaseDots = true
					continue
				}
				vx := px - coreX
				d2 := vx*vx + vy2
				if hasLens && d2 >= lensR2 {
					baseGridPath.Circle(px, py, 0.78)
					hasBaseDots = true
					continue
				}
				d := float32(math.Sqrt(float64(d2)))
				alpha := float32(0.052)
				rad := float32(0.78)
				if hasWarp {
					pull := (4400.0 * warpWell) / (d2 + 2200.0)
					px = coreX + vx*(1.0-pull*0.5)
					py = coreY + vy*(1.0-pull*0.5)
					nearRing := float32(math.Exp(-math.Pow(float64(d-118.0)/48.0, 2)))
					alpha = 0.05 + nearRing*warpWell*0.28
					rad = 0.8 + nearRing*warpWell*0.7
				} else {
					lens := float32(math.Exp(-math.Pow(float64(d)/115.0, 2))) * dropMag
					px = coreX + vx*(1.0+lens*0.16)
					py = coreY + vy*(1.0+lens*0.16)
					alpha = 0.052 + lens*0.22
					rad = 0.78 + lens*0.70
				}
				p.Fill(ui.Rect{X: px - rad, Y: py - rad, W: rad * 2, H: rad * 2}, dotRGB(alpha), rad)
			}
		}
		if hasBaseDots {
			p.FillPath(&baseGridPath, baseCol)
		}
	})
	p.Stroke(r, ui.RGBA(255, 255, 255, 0.055), 16, 1.0)
}

func paintChamberAmbientWash(p *ui.Painter, r ui.Rect, th ThemeTokens) {
	if th.Name == ThemeModePlasma {
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.50, Y: 0.50},
			Radius: r.W * 0.44,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(167, 139, 250, 0.048), At: 0},
				{Color: ui.Transparent, At: 0.72},
			},
		}, 0)
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: 0.54, Y: 0.48},
			Radius: r.W * 0.36,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(251, 191, 36, 0.034), At: 0},
				{Color: ui.Transparent, At: 0.72},
			},
		}, 0)
		return
	}
	p.FillRadialGradient(r, ui.RadialGradient{
		Center: ui.Point{X: 0.50, Y: 0.50},
		Radius: r.W * 0.46,
		Stops: []ui.GradientStop{
			{Color: ui.RGBA(255, 255, 255, 0.022), At: 0},
			{Color: ui.Transparent, At: 0.72},
		},
	}, 0)
}

func paintChamberWellBg(p *ui.Painter, r ui.Rect, th ThemeTokens) {
	p.Fill(r, th.Well, 16)
	p.Clip(r, 16, func() {
		paintChamberAmbientWash(p, r, th)
		dotCol := ui.RGBA(255, 255, 255, 0.038)
		var gridPath ui.Path
		for gx := r.X + 14; gx < r.X+r.W-6; gx += 20 {
			for gy := r.Y + 14; gy < r.Y+r.H-6; gy += 20 {
				gridPath.Circle(gx, gy, 0.6)
			}
		}
		p.FillPath(&gridPath, dotCol)
	})
	p.Stroke(r, ui.RGBA(255, 255, 255, 0.055), 16, 1.0)
}

func paintOrbitEllipse(p *ui.Painter, cx, cy, rx, ry, width float32, col ui.Color, dashed bool) {
	const segs = 72
	var path ui.Path
	for i := 0; i <= segs; i++ {
		ang := float64(i) * 2.0 * math.Pi / float64(segs)
		px := cx + float32(math.Cos(ang))*rx
		py := cy + float32(math.Sin(ang))*ry
		if i == 0 {
			path.MoveTo(px, py)
		} else {
			path.LineTo(px, py)
		}
	}
	if dashed {
		p.StrokePath(path.Dash(0, 3, 5), width, col)
		return
	}
	p.StrokePath(&path, width, col)
}

func paintThemeDot(p *ui.Painter, r ui.Rect, plasma bool) {
	if plasma {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 135,
			Stops: []ui.GradientStop{
				{Color: ui.Hex("#fbbf24"), At: 0},
				{Color: ui.Hex("#a78bfa"), At: 0.6},
				{Color: ui.Hex("#34d399"), At: 1},
			},
		}, r.W*0.5)
		return
	}
	p.FillGradient(r, ui.LinearGradient{
		Angle: 135,
		Stops: []ui.GradientStop{
			{Color: ui.Hex("#f4f4f5"), At: 0},
			{Color: ui.Hex("#686b76"), At: 1},
		},
	}, r.W*0.5)
}

func renderHeaderBackBtn(c *ui.Context, th ThemeTokens, title, aria string, onClick func()) {
	c.Key("hdr-back")
	btn := ui.Row(c).
		Height(27).
		Padding(0, 10).
		Radius(8).
		Background(ui.RGBA(255, 255, 255, 0.045)).
		Border(0.8, ui.RGBA(255, 255, 255, 0.10)).
		AlignItems(ui.Center).
		Gap(5).
		Cursor(ui.CursorPointer).
		Shrink(0).
		Label(aria).
		Tooltip("返回 (Esc)")
	applyHoverLift(btn, 8, false).Children(func() {
		ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
			paintWonderIcon(p, "arrow-left", r, th.TextSecondary)
		})
		ui.Text(c, title).FontSize(11.5).FontWeight(600).TextColor(th.TextPrimary).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

type v21BtnStyle struct {
	height, padH, radius, iconSize, fontSize float32
	fontWeight                               int
	grow                                     bool
	lightSurface                             bool
	bg, brd, txtCol                          ui.Color
}

func renderV21StyledBtn(c *ui.Context, key, wonderIcon, title, aria string, st v21BtnStyle, onClick func()) {
	c.Key(key)
	btn := ui.Row(c).
		Height(st.height).
		Padding(0, st.padH).
		Radius(st.radius).
		Background(st.bg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(5).
		Cursor(ui.CursorPointer).
		Label(aria)
	if st.grow {
		btn = btn.Grow(1)
	} else {
		btn = btn.Shrink(0)
	}
	if st.brd.A > 0 {
		btn = btn.Border(0.8, st.brd)
	}
	applyHoverLift(btn, st.radius, st.lightSurface).Children(func() {
		if wonderIcon != "" {
			ui.Box(c).Size(st.iconSize, st.iconSize).Draw(func(p *ui.Painter, r ui.Rect) {
				paintWonderIcon(p, wonderIcon, r, st.txtCol)
			})
		}
		ui.Text(c, title).FontSize(st.fontSize).FontWeight(st.fontWeight).TextColor(st.txtCol).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func renderV21HeaderPill(c *ui.Context, key, iconName, title, aria string, th ThemeTokens, onClick func()) {
	renderV21StyledBtn(c, key, iconName, title, aria, v21BtnStyle{
		height: 27, padH: 11, radius: 999, iconSize: 13, fontSize: 11.2, fontWeight: 560,
		bg: ui.Hex("#15161c"), brd: ui.RGBA(255, 255, 255, 0.09), txtCol: th.TextSecondary,
	}, onClick)
}

func renderV21HeaderPrimaryPill(c *ui.Context, key, iconName, title, aria string, th ThemeTokens, onClick func()) {
	renderV21StyledBtn(c, key, iconName, title, aria, v21BtnStyle{
		height: 27, padH: 12, radius: 999, iconSize: 13, fontSize: 11.2, fontWeight: 650,
		lightSurface: true, bg: th.TextPrimary, txtCol: th.InkDark,
	}, onClick)
}

func renderV21HeaderDangerPill(c *ui.Context, key, iconName, title, aria string, armed bool, th ThemeTokens, onClick func()) {
	bg, brd, txtCol := th.FailBg, th.FailBorder, th.FailText
	if armed {
		bg = ui.RGBA(244, 63, 94, 0.85)
		brd = ui.Hex("#fecdd3")
		txtCol = ui.Hex("#ffffff")
	}
	renderV21StyledBtn(c, key, iconName, title, aria, v21BtnStyle{
		height: 27, padH: 11, radius: 999, iconSize: 13, fontSize: 11.2, fontWeight: 600,
		bg: bg, brd: brd, txtCol: txtCol,
	}, onClick)
}

func renderV21WellCard(c *ui.Context, children func()) {
	ui.Column(c).
		Padding(16, 18).
		Gap(13).
		Radius(16).
		Background(ui.Hex("#0c0d11")).
		Border(0.9, ui.RGBA(255, 255, 255, 0.068)).
		Children(children)
}

func renderFormRow(c *ui.Context, label string, _ ThemeTokens, content func()) {
	ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, label).FontSize(12.0).FontWeight(520).TextColor(ui.Hex("#90929f")).Width(92).SingleLine()
		ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Wrap().Children(content)
	})
}

func renderV21EngineIconPill(c *ui.Context, key, iconEngine, tooltip, aria string, active bool, th ThemeTokens, onClick func()) {
	c.Key(key)
	bg := ui.Hex("#14151b")
	brd := ui.RGBA(255, 255, 255, 0.09)
	if active {
		bg = ui.RGBA(255, 255, 255, 0.12)
		brd = ui.RGBA(255, 255, 255, 0.22)
	}
	btn := ui.Box(c).
		Size(38, 32).
		Radius(8).
		Background(bg).
		Border(0.8, brd).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(aria).
		Tooltip(tooltip)
	applyHoverLift(btn, 8, false).Children(func() {
		ui.Box(c).Size(18, 18).Draw(func(p *ui.Painter, r ui.Rect) {
			paintAgentIconOnSurface(p, r, iconEngine, false)
		})
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func renderV21SegmentPill(c *ui.Context, key, wonderIcon, label, aria string, active bool, th ThemeTokens, onClick func()) {
	c.Key(key)
	bg := ui.Hex("#14151b")
	brd := ui.RGBA(255, 255, 255, 0.09)
	txtCol := th.TextSecondary
	weight := 520
	if active {
		bg = ui.RGBA(255, 255, 255, 0.12)
		brd = ui.RGBA(255, 255, 255, 0.22)
		txtCol = th.TextPrimary
		weight = 600
	}
	btn := ui.Row(c).
		Height(32).
		Padding(0, 12).
		Radius(8).
		Background(bg).
		Border(0.8, brd).
		AlignItems(ui.Center).
		Gap(6).
		Cursor(ui.CursorPointer).
		Label(aria)
	applyHoverLift(btn, 8, false).Children(func() {
		if wonderIcon != "" {
			ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
				paintWonderIcon(p, wonderIcon, r, txtCol)
			})
		}
		ui.Text(c, label).FontSize(11.8).FontWeight(weight).TextColor(txtCol).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func renderThemeSegmentPill(c *ui.Context, key string, plasma bool, label string, active bool, th ThemeTokens, onClick func()) {
	c.Key(key)
	bg := ui.Hex("#14151b")
	brd := ui.RGBA(255, 255, 255, 0.09)
	txtCol := th.TextSecondary
	weight := 520
	if active {
		bg = ui.RGBA(255, 255, 255, 0.12)
		brd = ui.RGBA(255, 255, 255, 0.22)
		txtCol = th.TextPrimary
		weight = 600
	}
	btn := ui.Row(c).
		Height(32).
		Padding(0, 12).
		Radius(8).
		Background(bg).
		Border(0.8, brd).
		AlignItems(ui.Center).
		Gap(6).
		Cursor(ui.CursorPointer).
		Label("切换主题:" + label)
	applyHoverLift(btn, 8, false).Children(func() {
		ui.Box(c).Size(8, 8).Draw(func(p *ui.Painter, r ui.Rect) {
			paintThemeDot(p, r, plasma)
		})
		ui.Text(c, label).FontSize(11.8).FontWeight(weight).TextColor(txtCol).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func renderV21PrimaryBtn(c *ui.Context, key, wonderIcon, title, aria string, th ThemeTokens, onClick func()) {
	renderV21StyledBtn(c, key, wonderIcon, title, aria, v21BtnStyle{
		height: 32, padH: 14, radius: 8, iconSize: 13, fontSize: 11.8, fontWeight: 620,
		lightSurface: true, bg: th.TextPrimary, txtCol: th.InkDark,
	}, onClick)
}

func renderV21SecondaryBtn(c *ui.Context, key, wonderIcon, title, aria string, th ThemeTokens, onClick func()) {
	renderV21StyledBtn(c, key, wonderIcon, title, aria, v21BtnStyle{
		height: 32, padH: 12, radius: 8, iconSize: 13, fontSize: 11.8, fontWeight: 540,
		bg: ui.Hex("#17181f"), brd: ui.RGBA(255, 255, 255, 0.10), txtCol: th.TextPrimary,
	}, onClick)
}

func renderV21DangerActionBtn(c *ui.Context, key, wonderIcon, title, aria string, armed bool, th ThemeTokens, onClick func()) {
	if !armed {
		renderV21SecondaryBtn(c, key, wonderIcon, title, aria, th, onClick)
		return
	}
	renderV21StyledBtn(c, key, wonderIcon, title, aria, v21BtnStyle{
		height: 32, padH: 12, radius: 8, iconSize: 13, fontSize: 11.8, fontWeight: 600,
		bg: ui.RGBA(244, 63, 94, 0.85), brd: ui.Hex("#fecdd3"), txtCol: ui.Hex("#ffffff"),
	}, onClick)
}

func renderV21MiniBtn(c *ui.Context, key, wonderIcon, title, aria string, th ThemeTokens, onClick func()) {
	renderV21StyledBtn(c, key, wonderIcon, title, aria, v21BtnStyle{
		height: 28, padH: 9, radius: 8, iconSize: 12, fontSize: 11.0, fontWeight: 560,
		grow: true, bg: ui.Hex("#17181f"), brd: ui.RGBA(255, 255, 255, 0.10), txtCol: th.TextPrimary,
	}, onClick)
}

func renderV21AuthoringBadge(c *ui.Context, ctrl *Controller, key, roleLabel string, th ThemeTokens) {
	spec := runner.FindAgentSpec(ctrl.DecisionAgent)
	modelTxt := strings.TrimSpace(ctrl.DecisionModel)
	if modelTxt == "" {
		modelTxt = "默认模型"
	}
	c.Key(key)
	btn := ui.Row(c).
		Height(27).
		Padding(0, 10).
		Radius(999).
		Background(ui.Hex("#15161c")).
		Border(0.8, ui.RGBA(255, 255, 255, 0.09)).
		AlignItems(ui.Center).
		Gap(6).
		Cursor(ui.CursorPointer).
		Label(roleLabel).
		Tooltip("当前使用智能调度 Agent（" + AgentDisplayName(spec.ID) + " · " + modelTxt + "），点击前往设置")
	applyHoverLift(btn, 999, false).Children(func() {
		ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
			paintAgentIcon(p, r, spec.ID)
		})
		ui.Text(c, fmt.Sprintf("%s · %s", roleLabel, compactPreview(modelTxt, 16))).FontSize(11.0).FontWeight(540).TextColor(th.TextSecondary).SingleLine()
	})
	if btn.Clicked() {
		ctrl.OpenUnifiedSettings(0)
	}
}

func compactPreview(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
