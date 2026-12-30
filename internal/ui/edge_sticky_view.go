package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

const (
	EdgeSphereSize  = 66
	EdgeStripWidth  = EdgeSphereSize
	EdgeStripHeight = EdgeSphereSize
	EdgeShadowPad   = 6

	EdgeRunningWidth  = 310
	EdgeRunningHeight = 38

	EdgeRadarWidth = 296

	EdgeArcOverlayWidth  = 304
	EdgeArcOverlayHeight = 292
	EdgeArcRadius        = float32(118.0)
	EdgeArcZenithDist    = float32(70.0)
	EdgeArcHalfSpan      = float32(0.69)
	EdgeArcSlotRad       = float32(0.308)
	EdgeArcMaxVisSlot    = 2.68
	EdgeArcPearlBase     = float32(30.0)

	EdgeInputWidth       = 292
	EdgeInputPinnedWidth = 336

	StickyWidth  = 348
	StickyHeight = 296
)

// EdgeRadarDimensions computes the width and height of the concurrent task radar panel for rowCount tasks.
func EdgeRadarDimensions(rowCount int) (int, int) {
	if rowCount < 1 {
		return EdgeRadarWidth, 108
	}
	if rowCount > 6 {
		rowCount = 6
	}
	h := 46 + rowCount*54
	if h < 108 {
		h = 108
	}
	if h > 372 {
		h = 372
	}
	return EdgeRadarWidth, h
}

// EdgeDockDimensions returns the collapsed Adaptive Status Bar size for runningCount active tasks.
func EdgeDockDimensions(runningCount int) (int, int) {
	return EdgeDockDimensionsFor(runningCount, 0, 0)
}

// EdgeDockDimensionsFor computes the whisper-thin V21 Adaptive Status Bar size:
//   - Idle (0 active badges): ultra-compact full-radius watch-bezel capsule.
//   - Active (1..3 non-zero states: running / passed / failed): widens smoothly
//     to display recessed optical count pills without listing task text.
func EdgeDockDimensionsFor(running, passed, failed int) (int, int) {
	return EdgeDockDimensionsForState(running, passed, failed, false)
}

// EdgeDockDimensionsForState computes the Adaptive Status Bar size including optional Decision Agent routing state.
func EdgeDockDimensionsForState(running, passed, failed int, deciding bool) (int, int) {
	badges := 0
	if running > 0 {
		badges++
	}
	if passed > 0 {
		badges++
	}
	if failed > 0 {
		badges++
	}
	if badges == 0 && !deciding {
		return EdgeStripWidth, EdgeStripHeight
	}
	// Single running task displays `|||| 1 · 1m23s`.
	if running == 1 && passed == 0 && failed == 0 && !deciding {
		return EdgeRunningWidth, EdgeRunningHeight
	}
	// Pure unacknowledged completion displays optical emerald capsule (`已完成` / `已完成 N`).
	if running == 0 && passed > 0 && failed == 0 && !deciding {
		if passed > 1 {
			return 244, EdgeRunningHeight
		}
		return 232, EdgeRunningHeight
	}
	// Pure unacknowledged failure/warning displays optical crimson capsule (`异常` / `异常 N`).
	if running == 0 && passed == 0 && failed > 0 && !deciding {
		if failed > 1 {
			return 236, EdgeRunningHeight
		}
		return 224, EdgeRunningHeight
	}
	w := 158
	items := 0
	if deciding {
		w += 67
		items++
	}
	for _, cnt := range []int{running, passed, failed} {
		if cnt <= 0 {
			continue
		}
		if cnt >= 10 {
			w += 42
		} else {
			w += 37
		}
		items++
	}
	if items > 1 {
		w += (items - 1) * 4
	}
	return w, EdgeRunningHeight
}

// EdgeDockDimensionsForController computes the Form A sphere/capsule dimensions including inline Space-input mode.
func EdgeDockDimensionsForController(ctrl *Controller) (int, int) {
	if ctrl == nil {
		return EdgeStripWidth, EdgeStripHeight
	}
	if ctrl.ShouldShowHoverType() {
		if ctrl.HoverTypePinnedDropID != "" {
			return EdgeInputPinnedWidth, EdgeRunningHeight
		}
		return EdgeInputWidth, EdgeRunningHeight
	}
	r, p, f := ctrl.DockTrafficCounts()
	return EdgeDockDimensionsForState(r, p, f, ctrl.Deciding)
}

// EdgeWindowDimensionsForController returns the desktop NSPanel dimensions for ctrl including EdgeShadowPad.
func EdgeWindowDimensionsForController(ctrl *Controller) (int, int) {
	w, h := EdgeDockDimensionsForController(ctrl)
	return w + EdgeShadowPad*2, h + EdgeShadowPad*2
}

// EdgeWindowDimensionsForState returns the desktop NSPanel dimensions for the collapsed Form A
// sphere/capsule, adding transparent click-through EdgeShadowPad breathing room on all 4 sides
// so circular drop shadows fade smoothly to alpha=0 without ever touching a window boundary.
func EdgeWindowDimensionsForState(running, passed, failed int, deciding bool) (int, int) {
	w, h := EdgeDockDimensionsForState(running, passed, failed, deciding)
	return w + EdgeShadowPad*2, h + EdgeShadowPad*2
}

// RenderEdgeStrip renders Screen 1 (Form A Desktop Island: 66x66 Smoked-Obsidian Brand Sphere <-> 38px Horizontal Running Capsule):
//   - Idle (0 active badges): 66x66 circular smoked-obsidian puck with upper 28px interactive still dot-sphere
//     (3D mouse gaze + dot-parting) and lower 3D cylindrical drum-roll (`OneDrop` <-> frosted `[粘贴]`),
//     waking the concentric Quick-Launch Star Arc after a 170ms anti-flyby dwell or wheel scroll.
//   - Executing / Deciding / Unacknowledged Completion: morphs into the 38px horizontal capsule
//     (`[22px 0.8x Rubik orb | OneDrop | 📋 | telemetry]`) with right-edge locked leftward stretch.
func RenderEdgeStrip(c *ui.Context, ctrl *Controller) {
	c.SetTheme(transparentDarkTheme())
	th := ctrl.ActiveTheme()
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	tSec := animSeconds(now)
	if ctrl.ReducedMotion {
		tSec = 0
	}
	ctrl.StepOrb(now)
	orbPhase := float32(ctrl.OrbPhase)
	if ctrl.ReducedMotion {
		orbPhase = 0
	}

	running, passed, failed := ctrl.DockTrafficCounts()
	isInputCap := ctrl.ShouldShowHoverType()
	hasBadges := running > 0 || passed > 0 || failed > 0 || ctrl.Deciding || isInputCap
	isActive := (running > 0 || ctrl.Deciding) && !isInputCap
	if (isActive || ctrl.EdgeDragOver || ctrl.HasActiveCmdVFX(now) || ctrl.HasActiveSpacePressFX(now)) && !ctrl.ReducedMotion {
		c.After(16 * time.Millisecond)
	}
	pillWi, pillHi := EdgeDockDimensionsForController(ctrl)
	pillW, pillH := float32(pillWi), float32(pillHi)
	winW, winH := c.Size()
	if winW <= 0 || winH <= 0 {
		winW, winH = pillW, pillH
	}
	if ctrl.StageBackdrop && winW == pillW && pillW > float32(EdgeSphereSize+8) {
		pillW -= 12
		pillH -= 12
	}
	padX := max(float32(0), (winW-pillW)*0.5)
	padY := max(float32(0), (winH-pillH)*0.5)
	rad := pillH * 0.5
	if hasBadges && rad < 19 && !ctrl.StageBackdrop {
		rad = 19
	}

	c.Key("edge-outer")
	outer := ui.Box(c).Size(winW, winH)
	var ptrX, ptrY float32
	var over bool
	if !ctrl.EdgeDragging {
		rawPtrX, rawPtrY, rawOver := outer.PointerPosition()
		ptrX, ptrY = rawPtrX-padX, rawPtrY-padY
		if ctrl.Callbacks.LiveEdgeCursor != nil {
			if lx, ly, ok := ctrl.Callbacks.LiveEdgeCursor(); ok {
				ptrX, ptrY = lx, ly
				rawOver = true
			} else {
				rawOver = false
			}
		}
		if rawOver {
			if !hasBadges {
				dx := ptrX - pillW*0.5
				dy := ptrY - pillH*0.5
				over = dx*dx+dy*dy <= rad*rad
			} else {
				over = ptrX >= 0 && ptrX <= pillW && ptrY >= 0 && ptrY <= pillH
			}
		}
	}
	allowArc := !ctrl.EdgeDragOver && !ctrl.EdgeRadarOpen && !isInputCap
	overArcTrigger := over && EdgeArcTriggerHit(hasBadges, ptrX, ptrY, pillW, pillH)
	ctrl.UpdateEdgeSphereHover(over, overArcTrigger, ptrX, ptrY, allowArc, now)
	if allowArc && overArcTrigger && !ctrl.EdgeArcOpen && len(ctrl.EdgeArcDrops()) > 0 && !ctrl.EdgeHoverSince.IsZero() {
		if rem := edgeArcDwellDelay - now.Sub(ctrl.EdgeHoverSince); rem > 0 {
			c.After(rem + 5*time.Millisecond)
		}
	} else if !ctrl.EdgeArcLeaveAt.IsZero() && ctrl.EdgeArcOpen {
		if rem := edgeArcLeaveGrace - now.Sub(ctrl.EdgeArcLeaveAt); rem > 0 {
			c.After(rem + 8*time.Millisecond)
		} else {
			target := ctrl.EdgeArcAimTarget
			if !ctrl.EdgeArcAimInit && target == 0 {
				target = ctrl.EdgeArcAim
			}
			ctrl.StepEdgeArc(now, target)
		}
	}
	if ctrl.NeedsEdgeArcFrame(now) && !ctrl.ReducedMotion {
		c.After(16 * time.Millisecond)
	}
	onSphereWheel := func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && allowArc && (!hasBadges || overArcTrigger || ctrl.EdgeArcOpen) {
			ts := ev.Time
			if ts.IsZero() {
				ts = now
			}
			ctrl.ScrollEdgeArc(ev.DX, ev.DY, ts)
			return true
		}
		return false
	}
	outer.HandleInput(onSphereWheel)
	if ctrl.StageBackdrop && (padX > 0 || padY > 0) {
		outer.Draw(func(p *ui.Painter, r ui.Rect) {
			paintBackdropAurora(p, r)
		})
	}

	outer.Children(func() {
		shakeX := float32(0)
		if !ctrl.ReducedMotion && ctrl.HasActiveCmdVFX(now) && ctrl.CmdVFX.Kind == "edge-empty" {
			if age := now.Sub(ctrl.CmdVFX.StartedAt).Seconds(); age >= 0 && age < 0.26 {
				p := age / 0.26
				shakeX = float32(math.Sin(p*math.Pi*5) * (1 - p) * 3.5)
			}
		}
		pressScale := float32(1.0)
		pressDY := float32(0)
		var ringOut, ringAlpha float32
		if !ctrl.ReducedMotion && !hasBadges && ctrl.HasActiveSpacePressFX(now) {
			el := now.Sub(ctrl.SpacePressStartedAt).Seconds()
			if el >= 0 && el < 0.115 {
				u := float32(el / 0.115)
				ease := 1 - (1-u)*(1-u)*(1-u)
				if ctrl.SpacePressPinnedDropID != "" {
					pressScale = 1.0 - 0.042*ease
					pressDY = 1.0 * ease
				} else {
					pressScale = 1.0 - 0.088*ease
					pressDY = 1.8 * ease
					ringOut = 6.0*(1-ease) - 0.5*ease
					ringAlpha = 0.44 * (1 - u*0.40)
				}
			} else if el >= 0.115 && el < 0.375 {
				u := float32((el - 0.115) / 0.260)
				rebound := float32(math.Exp(-7.2*float64(u)) * math.Cos(float64(u)*math.Pi*1.75))
				pressScale = 1.0 - 0.055*rebound
				pressDY = 1.0 * rebound
				if ctrl.SpacePressPinnedDropID == "" {
					ringOut = -1.5 + 15.0*(1-(1-u)*(1-u)*(1-u))
					ringAlpha = 0.58 * (1 - u)
				}
			}
		}

		c.Key("edge-strip")
		var bezel ui.Element
		if isInputCap {
			bezel = ui.Box(c).
				Absolute().
				Left(padX+shakeX).
				Top(padY).
				Size(pillW, pillH).
				Radius(rad).
				Background(ui.Hex("#0B0C11")).
				Label("快捷输入胶囊")
		} else {
			bezel = bindEdgeDragSurface(
				ui.Box(c).
					Absolute().
					Left(padX+shakeX).
					Top(padY).
					Size(pillW, pillH).
					Radius(rad).
					Background(ui.Hex("#0B0C11")).
					Label("浮动状态微条"),
				ctrl,
				1.0,
				onSphereWheel,
				nil,
				func() { ctrl.OpenBoard() },
			)
		}
		if pressScale != 1.0 || pressDY != 0 {
			bezel = bezel.Translate(0, pressDY).Scale(pressScale, pressScale)
		}

		dragOver := bezel.FileDragOver()
		if dragOver != ctrl.EdgeDragOver {
			ctrl.EdgeDragOver = dragOver
		}
		if dropped := bezel.DroppedFiles(); len(dropped) > 0 {
			ctrl.HandleCollapsedInput(dropped, "", "drop", now)
		}

		bezel.Draw(func(p *ui.Painter, r ui.Rect) {
			// Only paint external drop shadow when transparent halo margin exists (EdgeShadowPad=6),
			// calibrated so Gaussian blur decays strictly to alpha=0 before reaching any window edge.
			if (padX >= 5 && padY >= 5) || (ctrl.StageBackdrop && padX > 0) {
				shadowAlpha := float32(0.36)
				shadowDY := float32(1.4)
				shadowBlur := float32(3.4)
				if pressScale < 0.96 {
					shadowAlpha = 0.46
					shadowDY = 0.6
					shadowBlur = 2.1
				}
				p.Shadow(r, rad, 0, shadowDY, shadowBlur, -0.8, ui.RGBA(0, 0, 0, shadowAlpha))
			}
			if !hasBadges {
				// 1:1 V22 .s1-inner-mask Smoked-Obsidian (or Plasma Cosmic-Obsidian) 3D Spherical Dome Shading
				domeStops := []ui.GradientStop{
					{Color: ui.Hex("#2E3243"), At: 0.00},
					{Color: ui.Hex("#1A1D28"), At: 0.48},
					{Color: ui.Hex("#101219"), At: 0.85},
					{Color: ui.Hex("#0B0C11"), At: 1.00},
				}
				innerTopCol := ui.RGBA(255, 255, 255, 0.08)
				if th.Name == ThemeModePlasma {
					domeStops = []ui.GradientStop{
						{Color: ui.Hex("#332B3B"), At: 0.00},
						{Color: ui.Hex("#1E1A27"), At: 0.48},
						{Color: ui.Hex("#111018"), At: 0.85},
						{Color: ui.Hex("#0B0C11"), At: 1.00},
					}
					innerTopCol = ui.RGBA(253, 224, 170, 0.11)
				}
				p.Clip(r, rad, func() {
					p.FillRadialGradient(ui.Rect{X: r.X - 6, Y: r.Y - 10, W: r.W + 12, H: r.H + 16}, ui.RadialGradient{
						Center: ui.Point{X: 0.50, Y: 0.24},
						Radius: rad * 1.18,
						Stops:  domeStops,
					}, 0)
					innerTop := ui.Rect{X: r.X + 1.0, Y: r.Y + 1.0, W: r.W - 2.0, H: r.H - 2.0}
					p.Stroke(innerTop, innerTopCol, max(1, rad-1.0), 0.8)
				})
			} else {
				// 1:1 V22 .s1-shell.is-capsule .s1-inner-mask vertical obsidian sheen
				p.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: ui.Hex("#1B1D23"), At: 0.00},
						{Color: ui.Hex("#101116"), At: 0.48},
						{Color: ui.Hex("#0B0C10"), At: 1.00},
					},
				}, rad)
			}
			if dragOver {
				dragCol := ui.Hex("#F4F4F5")
				if th.Name == ThemeModePlasma {
					dragCol = ui.Hex("#FBBF24")
				}
				p.Stroke(r, dragCol, rad, 1.45)
				return
			}
			if isActive && !ctrl.ReducedMotion {
				paintRunningGlowBorder(p, r, rad, tSec, th)
				return
			}
			// 1:1 V22 .s1-shell vertical metallic rim gradient
			topRim := ui.RGBA(255, 255, 255, 0.17)
			botRim := ui.RGBA(255, 255, 255, 0.07)
			if !hasBadges {
				if th.Name == ThemeModePlasma {
					topRim = ui.RGBA(251, 191, 36, 0.36)
					botRim = ui.RGBA(167, 139, 250, 0.20)
					if over {
						topRim = ui.RGBA(254, 243, 199, 0.58)
						botRim = ui.RGBA(167, 139, 250, 0.34)
					}
					if ctrl.HoverTypeOpen {
						topRim = ui.RGBA(254, 243, 199, 0.72)
						botRim = ui.RGBA(251, 191, 36, 0.38)
					}
				} else {
					topRim = ui.RGBA(226, 232, 248, 0.30)
					botRim = ui.RGBA(148, 160, 188, 0.14)
					if over {
						topRim = ui.RGBA(242, 246, 255, 0.48)
						botRim = ui.RGBA(168, 178, 206, 0.22)
					}
					if ctrl.HoverTypeOpen {
						topRim = ui.RGBA(244, 247, 255, 0.66)
						botRim = ui.RGBA(203, 213, 225, 0.30)
					}
				}
			}
			if padX >= 5 && padY >= 5 {
				outerHair := ui.Rect{X: r.X - 0.35, Y: r.Y - 0.35, W: r.W + 0.7, H: r.H + 0.7}
				p.Stroke(outerHair, ui.RGBA(8, 10, 15, 0.30), rad+0.35, 0.7)
			}
			rimPath := roundedRectPath(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1.0, H: r.H - 1.0}, max(1, rad-0.5))
			p.StrokePathGradient(rimPath, 1.0, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: topRim, At: 0},
					{Color: botRim, At: 1},
				},
			})
			if !ctrl.ReducedMotion && !ctrl.EdgeSweepAt.IsZero() {
				if el := now.Sub(ctrl.EdgeSweepAt).Seconds(); el >= 0 && el < 0.9 {
					paintEdgeCompletionSweep(p, r, rad, float32(el/0.9))
				}
			}
			if over {
				paintEdgeHoverPearlRim(p, r, rad, ptrX, ptrY, th)
			}
			if ringAlpha > 0.01 {
				ring := ui.Rect{X: r.X - ringOut, Y: r.Y - ringOut, W: r.W + ringOut*2, H: r.H + ringOut*2}
				ringCol := ui.RGBA(226, 232, 248, ringAlpha)
				if th.Name == ThemeModePlasma {
					ringCol = ui.RGBA(253, 224, 170, ringAlpha)
				}
				p.Stroke(ring, ringCol, rad+ringOut, 1.15)
			}
			paintEdgeCmdVBurst(p, r, rad, ctrl.CmdVFX, now, th)
		})

		// =====================================================================
		// IDLE FORM A: 66x66 SMOKED-OBSIDIAN BRAND SPHERE (1:1 V22 SPEC)
		// =====================================================================
		if !hasBadges {
			bezel.Children(func() {
				// 1. Upper Hemisphere (.s1-orb-slot: left=33, top=22, 28x28 hit box, 24px still interactive dot-sphere)
				c.Key("dock-expand-idle")
				orbLeft := pillW*0.5 - 14
				orbTop := float32(8)
				orbBtn := bindEdgeDragOrClick(
					ui.Box(c).
						Absolute().
						Left(orbLeft).
						Top(orbTop).
						Size(28, 28).
						Radius(14).
						Cursor(ui.CursorPointer).
						Label("展开面板"),
					ctrl,
					onSphereWheel,
					func() { ctrl.OpenBoard() },
				)
				orbBtn.Draw(func(p *ui.Painter, r ui.Rect) {
					sphereOriginX := r.X - orbLeft
					sphereOriginY := r.Y - orbTop
					// Strictly active=false in idle/hover: 100% still solved sphere, interactive 3D pointer gaze & dot-parting!
					paintSolvingOrbInteractive(p, r.X+r.W*0.5, r.Y+r.H*0.5, 24.5, orbPhase, false, over, sphereOriginX+ptrX, sphereOriginY+ptrY, th)
				})

				// 2. Lower Hemisphere (.s1-drum: left=33, top=47.5, 54x21 clip container; OneDrop <-> compact 44x17.5 [📋 粘贴] pill)
				c.Key("dock-clip-run")
				drumW, drumH := float32(54), float32(21)
				drumSlot := bindEdgeDragOrClick(
					ui.Box(c).
						Absolute().
						Left(pillW*0.5-drumW*0.5).
						Top(37).
						Size(drumW, drumH).
						Clip().
						Cursor(ui.CursorPointer).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Label("收起态一键剪贴板"),
					ctrl,
					onSphereWheel,
					func() {
						if !ctrl.Deciding {
							if ctrl.Callbacks.OnCollapsedClipboard != nil {
								ctrl.Callbacks.OnCollapsedClipboard()
							} else {
								ctrl.HandleCollapsedInput(ctrl.ClipboardFiles, ctrl.Clipboard, "clipboard", now)
							}
						}
					},
				)

				if dragOver {
					drumSlot.Children(func() {
						ui.Box(c).
							Height(17.5).
							Padding(0, 7).
							Radius(9).
							Background(th.AccentPillBg).
							Border(0.85, th.AccentPillBorder).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Children(func() {
								ui.Text(c, "投喂").FontSize(9.6).FontWeight(650).TextColor(th.AccentPillInk).SingleLine()
							})
					})
					return
				}

				// Strictly 1:1 with V22 spec (`is-clip-ready = !isCapsule && shellHovered`):
				// Idle & Star-Arc browsing show `OneDrop`; ONLY hovering inside the 66x66 sphere rolls out `[📋 粘贴]`.
				wantClip := float32(0)
				if over && !ctrl.EdgeDragging {
					wantClip = 1
				}
				drumT := wantClip
				if !ctrl.ReducedMotion {
					drumT = drumSlot.Animate("form-a-drum", wantClip, 180*time.Millisecond)
				}
				drumHovered := over && !ctrl.EdgeDragging && drumSlot.Hovered()

				ptrNormX := float32(0.5)
				if over && pillW > 0 {
					ptrNormX = clamp01F32(ptrX / pillW)
				}
				drumSlot.Children(func() {
					if drumT < 0.5 {
						u := drumT * 2.0
						ui.Box(c).
							Translate(0, -u*10.5).
							Scale(1, max(float32(0.28), 1.0-u*0.65)).
							Opacity(max(float32(0), 1.0-u*0.88)).
							Children(func() {
								renderMetalWordmarkThemed(c, 10.6, ptrNormX, th.Name == ThemeModePlasma)
							})
					} else {
						u := (drumT - 0.5) * 2.0
						ink := ui.Hex("#EEF1F8")
						pillBg := ui.RGBA(255, 255, 255, 0.10*u)
						pillBrd := ui.RGBA(255, 255, 255, 0.22*u)
						if th.Name == ThemeModePlasma {
							ink = ui.Hex("#FDE68A")
							pillBg = ui.RGBA(245, 158, 11, 0.14*u)
							pillBrd = ui.RGBA(251, 191, 36, 0.38*u)
							if drumHovered {
								ink = ui.Hex("#FEF3C7")
								pillBg = ui.RGBA(245, 158, 11, 0.24*u)
								pillBrd = ui.RGBA(254, 243, 199, 0.64*u)
							}
						} else if drumHovered {
							ink = ui.Hex("#FFFFFF")
							pillBg = ui.RGBA(255, 255, 255, 0.20*u)
							pillBrd = ui.RGBA(255, 255, 255, 0.52*u)
						}
						ui.Row(c).
							Height(17.5).
							Padding(0, 6.5).
							Radius(8.75).
							Background(pillBg).
							Border(0.85, pillBrd).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Gap(2.8).
							Translate(0, (1.0-u)*10.5).
							Scale(1, 0.35+0.65*u).
							Opacity(0.15 + 0.85*u).
							Children(func() {
								ui.Box(c).Size(9.5, 9.5).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
									paintWonderIcon(p, "clipboard", r, ink)
								})
								ui.Text(c, "粘贴").FontSize(9.5).FontWeight(620).TextColor(ink).SingleLine()
							})
					}
				})
			})
			return
		}

		// =====================================================================
		// SPACE-TRIGGERED 38px IN-PLACE SMOKED-OBSIDIAN INPUT CAPSULE
		// =====================================================================
		if isInputCap {
			pinnedDrop := ctrl.DropByID(ctrl.HoverTypePinnedDropID)
			leftPad := float32(8)
			if pinnedDrop != nil {
				leftPad = 5
			}
			bezel.Children(func() {
				c.Key("dock-input-row")
				ui.Row(c).
					Size(pillW, pillH).
					Radius(rad).
					Padding(0, 7, 0, leftPad).
					AlignItems(ui.Center).
					Gap(6).
					Children(func() {
						if pinnedDrop != nil {
							c.Key("dock-input-tag")
							ui.Row(c).
								Height(26).
								MaxWidth(152).
								Radius(13).
								Padding(0, 6, 0, 6).
								Background(ui.RGBA(255, 255, 255, 0.085)).
								Border(0.85, ui.RGBA(255, 255, 255, 0.14)).
								AlignItems(ui.Center).
								Gap(5).
								Shrink(0).
								Children(func() {
									eng := ctrl.ResolvedEngineForDrop(pinnedDrop)
									ui.Box(c).Size(13, 13).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
										paintArcDropIcon(p, r, eng, pinnedDrop, 1.0)
									})
									ui.Text(c, pinnedDrop.Title).
										FontSize(11.4).
										FontWeight(560).
										TextColor(ui.Hex("#F3F5FA")).
										Grow(1).
										MinWidth(0).
										SingleLine()
									unpinBtn := ui.Box(c).
										Size(14, 14).
										Radius(7).
										Cursor(ui.CursorPointer).
										Shrink(0).
										Label("取消指定节点")
									unpinBtn.Draw(func(p *ui.Painter, r ui.Rect) {
										bg := ui.RGBA(255, 255, 255, 0.10)
										ico := ui.Hex("#AEB4C4")
										if unpinBtn.Hovered() {
											bg = ui.RGBA(255, 255, 255, 0.22)
											ico = ui.Hex("#FFFFFF")
										}
										p.Fill(r, bg, 7)
										paintCloseGlyph(p, r.X+r.W*0.5, r.Y+r.H*0.5, 2.4, ico)
									})
									if unpinBtn.Clicked() {
										ctrl.UnpinHoverType()
									}
								})
						} else {
							c.Key("dock-input-orb")
							ui.Box(c).
								Size(22, 22).
								Radius(11).
								Shrink(0).
								Draw(func(p *ui.Painter, r ui.Rect) {
									paintSolvingOrbInteractive(p, r.X+r.W*0.5, r.Y+r.H*0.5, 22, orbPhase, false, over, r.X-8+ptrX, r.Y-8+ptrY, th)
								})
						}

						ph := "输入内容…"
						if pinnedDrop != nil {
							ph = "输入参数…"
						}
						c.Key("dock-input-field")
						inp := ui.TextInputBase(c, &ctrl.HoverTypeText).
							Grow(1).
							MinWidth(48).
							Height(24).
							AutoFocus().
							FocusRing(false).
							FontSize(12.4).
							FontWeight(500).
							TextColor(ui.Hex("#F5F7FC")).
							PlaceholderColor(ui.RGBA(204, 210, 224, 0.46)).
							CaretColor(ui.Hex("#F5F7FC")).
							CaretWidth(1.5).
							Placeholder(ph).
							Label("快捷输入").
							OnTextKey(func(k ui.TextKey) bool {
								if k.Key == ui.KeyEscape && k.Mods == 0 {
									k.SetText("")
									ctrl.CloseHoverType()
									return true
								}
								if k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "" && ctrl.HoverTypePinnedDropID != "" {
									ctrl.UnpinHoverType()
									return true
								}
								if k.Key == ui.KeyV && k.Mods == ui.Cmd && strings.TrimSpace(k.Text()) == "" {
									if ctrl.Callbacks.OnHoverTypeCmdV != nil {
										ctrl.Callbacks.OnHoverTypeCmdV()
									}
									return true
								}
								return false
							})
						if inp.Submitted() {
							ctrl.SubmitHoverType(now)
							return
						}

						hasText := strings.TrimSpace(ctrl.HoverTypeText) != ""
						c.Key("dock-input-send")
						sendBtn := ui.Box(c).
							Size(24, 24).
							Radius(12).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("发送执行")
						sendBtn.Draw(func(p *ui.Painter, r ui.Rect) {
							hov := sendBtn.Hovered()
							bg := ui.Transparent
							icoCol := ui.RGBA(204, 210, 224, 0.36)
							if hasText {
								bg = ui.Hex("#F2F4FA")
								icoCol = ui.Hex("#0D0F14")
								if hov {
									bg = ui.Hex("#FFFFFF")
									icoCol = ui.Hex("#090B10")
								}
							} else if hov {
								bg = ui.RGBA(255, 255, 255, 0.08)
								icoCol = ui.RGBA(244, 246, 252, 0.80)
							}
							if bg != ui.Transparent {
								p.Fill(r, bg, 12)
							}
							ico := ui.Rect{X: r.X + 5.5, Y: r.Y + 5.5, W: 13, H: 13}
							paintWonderIcon(p, "arrow-up", ico, icoCol)
						})
						if sendBtn.Clicked() {
							if hasText {
								ctrl.SubmitHoverType(now)
							} else {
								ctrl.CloseHoverType()
							}
						}
					})
			})
			return
		}

		// =====================================================================
		// ACTIVE / BADGE FORM A: 38px HORIZONTAL RUNNING CAPSULE
		// =====================================================================
		innerBg := ui.Transparent
		if isActive {
			innerBg = ui.RGBA(13, 14, 17, 0.28)
		}

		bezel.Children(func() {
			pill := ui.Row(c).
				Size(pillW, pillH).
				Radius(rad).
				Background(innerBg).
				Padding(0, 10, 0, 8).
				AlignItems(ui.Center).
				Gap(7)

			singleRunning := running == 1 && passed == 0 && failed == 0 && !ctrl.Deciding
			multiConcurrent := (running > 1) || (running > 0 && (passed > 0 || failed > 0))

			pill.Children(func() {
				// 1. 22x22 Rubik Dot-Sphere (actively twists at 0.80x strictly while running/deciding; calm still otherwise)
				c.Key("dock-expand-idle")
				orbBtn := bindEdgeDragOrClick(
					ui.Box(c).
						Size(22, 22).
						Radius(11).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("展开面板"),
					ctrl,
					onSphereWheel,
					func() { ctrl.OpenBoard() },
				)
				orbBtn.Draw(func(p *ui.Painter, r ui.Rect) {
					if (orbBtn.Hovered() || ctrl.EdgeArcOpen) && !ctrl.EdgeDragging {
						p.Fill(r, ui.RGBA(255, 255, 255, 0.08), 11)
						rimCol := ui.RGBA(255, 255, 255, 0.28)
						if th.Name == ThemeModePlasma {
							rimCol = ui.RGBA(251, 191, 36, 0.42)
						}
						p.Stroke(r, rimCol, 11, 0.85)
					}
					paintSolvingOrbInteractive(p, r.X+r.W/2, r.Y+r.H/2, 22, orbPhase, isActive, over, r.X-8+ptrX, r.Y-8+ptrY, th)
				})

				if dragOver {
					// State 4: External File Drag-Over
					ui.Text(c, "松手投喂").FontSize(12.0).FontWeight(650).TextColor(th.TextPrimary).SingleLine()
					ui.Spacer(c)
					ui.Row(c).
						Height(22).
						Padding(0, 8).
						Radius(11).
						Background(th.AccentPillBg).
						Border(0.8, th.AccentPillBorder).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(c, "投喂节点").FontSize(10.6).FontWeight(600).TextColor(th.AccentPillInk).SingleLine()
						})
					return
				}

				// 2. Brushed liquid-chrome OneDrop wordmark
				renderMetalWordmarkThemed(c, 12.5, 0.5, th.Name == ThemeModePlasma)

				renderEdgeSep(c)

				// 3. Borderless 24x24 circular Wonder clipboard quick-run button
				c.Key("dock-clip-run")
				clipHoverBg := ui.Transparent
				clipIconCol := ui.Hex("#D4D6E0")
				if ctrl.Deciding {
					clipHoverBg = th.AccentPillBg
					clipIconCol = th.AccentPillInk
				}
				clipBtn := bindEdgeDragOrClick(
					ui.Box(c).
						Size(24, 24).
						Radius(12).
						Background(clipHoverBg).
						Cursor(ui.CursorPointer).
						Shrink(0).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Label("收起态一键剪贴板"),
					ctrl,
					onSphereWheel,
					func() {
						if !ctrl.Deciding {
							if ctrl.Callbacks.OnCollapsedClipboard != nil {
								ctrl.Callbacks.OnCollapsedClipboard()
							} else {
								ctrl.HandleCollapsedInput(ctrl.ClipboardFiles, ctrl.Clipboard, "clipboard", now)
							}
						}
					},
				)
				clipBtn.Draw(func(p *ui.Painter, r ui.Rect) {
					if clipBtn.Hovered() && !ctrl.EdgeDragging {
						p.Fill(r, ui.RGBA(255, 255, 255, 0.10), 12)
						clipIconCol = ui.Hex("#FFFFFF")
					}
					paintWonderIcon(p, "clipboard", ui.Rect{X: r.X + 4.5, Y: r.Y + 4.5, W: r.W - 9, H: r.H - 9}, clipIconCol)
				})

				if !hasBadges {
					return
				}

				renderEdgeSep(c)

				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					if ctrl.Deciding {
						c.Key("dock-badge-deciding")
						shim := float32(0.5 + 0.5*math.Sin(float64(tSec)*2.6))
						shimCol := ui.RGBA(210+uint8(shim*45), 212+uint8(shim*43), 222+uint8(shim*33), 1.0)
						brdCol := ui.RGBA(255, 255, 255, 0.12)
						if th.Name == ThemeModePlasma {
							shimCol = ui.RGBA(220+uint8(shim*34), 185+uint8(shim*58), 120+uint8(shim*79), 1.0)
							brdCol = ui.RGBA(251, 191, 36, 0.24)
						}
						dCapsule := ui.Row(c).
							Height(22).
							Padding(0, 4, 0, 8).
							Radius(11).
							Background(ui.RGBA(255, 255, 255, 0.065)).
							Border(0.8, brdCol).
							AlignItems(ui.Center).
							Gap(3).
							Shrink(0)
						dCapsule.Children(func() {
							dLabel := bindEdgeDragOrClick(
								ui.Box(c).
									Height(20).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Cursor(ui.CursorPointer).
									Label("决策匹配中"),
								ctrl,
								nil,
								func() { ctrl.OpenBoard() },
							)
							dLabel.Children(func() {
								ui.Text(c, "匹配中…").FontSize(10.4).FontWeight(620).TextColor(shimCol).SingleLine()
							})

							c.Key("dock-decide-cancel")
							cancelBtn := bindEdgeDragOrClick(
								ui.Box(c).
									Size(15, 15).
									Radius(7.5).
									Cursor(ui.CursorPointer).
									Label("取消匹配"),
								ctrl,
								nil,
								func() { ctrl.CancelDecide(now) },
							)
							cancelBtn.Draw(func(p *ui.Painter, r ui.Rect) {
								bg := ui.RGBA(255, 255, 255, 0.08)
								fg := ui.RGBA(255, 255, 255, 0.68)
								if cancelBtn.Hovered() && !ctrl.EdgeDragging {
									bg = ui.RGBA(244, 63, 94, 0.28)
									fg = ui.Hex("#FECACA")
								}
								p.Fill(r, bg, 7.5)
								paintCloseGlyph(p, r.X+r.W*0.5, r.Y+r.H*0.5, 2.7, fg)
							})
						})
					}

					if singleRunning {
						c.Key("dock-badge-run")
						runCol := ui.Hex("#93C5FD")
						if th.Name == ThemeModePlasma {
							runCol = ui.Hex("#FBBF24")
						}
						title, elapsed := ctrl.edgeSingleRunInfo(now)
						rPill := bindEdgeDragOrClick(
							ui.Row(c).
								Height(22).
								Padding(0, 8).
								Radius(11).
								Background(ui.RGBA(59, 130, 246, 0.14)).
								AlignItems(ui.Center).
								Gap(5).
								Shrink(0).
								Cursor(ui.CursorPointer).
								Label("运行中节点"),
							ctrl,
							nil,
							func() { ctrl.OpenFirstNodeWithStatus(runner.StatusRunning) },
						)
						applyHoverLift(rPill, 11, false).Children(func() {
							ui.Box(c).Size(10, 11).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
								paintEdgeMeterBars(p, r, tSec, runCol)
							})
							if title != "" {
								ui.Box(c).Size(72, 14).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
									paintEdgeRunningMarquee(p, r, title, tSec, ctrl.ReducedMotion, th)
								})
								ui.Text(c, "· "+formatElapsed(elapsed)).Font(fontCodeMono).FontSize(10.2).FontWeight(650).TextColor(th.TextPrimary).SingleLine().Shrink(0)
							} else {
								ui.Text(c, formatElapsed(elapsed)).Font(fontCodeMono).FontSize(10.2).FontWeight(650).TextColor(th.TextPrimary).SingleLine()
							}
						})
						return
					}

					if running == 0 && passed > 0 && failed == 0 && !ctrl.Deciding {
						renderCompletedEdgeCapsule(c, ctrl, passed, th, func() {
							ctrl.OpenFirstNodeWithStatus(runner.StatusPass)
						}, func() {
							ctrl.AcknowledgeNodesWithStatus(runner.StatusPass)
						})
						return
					}

					if running == 0 && passed == 0 && failed > 0 && !ctrl.Deciding {
						renderFailedEdgeCapsule(c, ctrl, failed, th, func() {
							ctrl.OpenFirstNodeWithStatus(runner.StatusFail)
						}, func() {
							ctrl.AcknowledgeNodesWithStatus(runner.StatusFail)
						})
						return
					}

					if running > 0 {
						runGlyphCol := ui.Hex("#93C5FD")
						runTint := ui.RGBA(59, 130, 246, 0.12)
						runBrd := ui.RGBA(96, 165, 250, 0.30)
						if th.Name == ThemeModePlasma {
							runGlyphCol = ui.Hex("#FBBF24")
							runTint = ui.RGBA(245, 158, 11, 0.13)
							runBrd = ui.RGBA(251, 191, 36, 0.32)
						}
						renderVectorEdgeBadge(c, ctrl, "dock-badge-run", runTint, runBrd, runGlyphCol, "run", running, tSec, "运行中节点", func() {
							if multiConcurrent {
								ctrl.EdgeRadarOpen = !ctrl.EdgeRadarOpen
								if ctrl.EdgeRadarOpen {
									ctrl.CloseEdgeArc()
								}
								ctrl.emitChange()
							} else {
								ctrl.OpenFirstNodeWithStatus(runner.StatusRunning)
							}
						}, nil)
					}
					if passed > 0 {
						renderVectorEdgeBadge(c, ctrl, "dock-badge-pass", ui.RGBA(16, 185, 129, 0.12), ui.RGBA(52, 211, 153, 0.32), ui.Hex("#6EE7B7"), "check", passed, tSec, "已完成节点", func() {
							ctrl.OpenFirstNodeWithStatus(runner.StatusPass)
						}, func() {
							ctrl.AcknowledgeNodesWithStatus(runner.StatusPass)
						})
					}
					if failed > 0 {
						renderVectorEdgeBadge(c, ctrl, "dock-badge-fail", ui.RGBA(244, 63, 94, 0.14), ui.RGBA(251, 113, 133, 0.34), ui.Hex("#FDA4AF"), "alert", failed, tSec, "异常节点", func() {
							ctrl.OpenFirstNodeWithStatus(runner.StatusFail)
						}, func() {
							ctrl.AcknowledgeNodesWithStatus(runner.StatusFail)
						})
					}
				})
			})
		})
		if chipTxt, chipErr, chipAlpha := edgeCmdVChipState(ctrl.CmdVFX, now); chipAlpha > 0.02 {
			chipW := float32(50)
			if chipErr {
				chipW = 72
			}
			chipX := padX + pillW*0.5 - chipW*0.5
			chipY := max(float32(0), padY-14)
			ui.Box(c).
				Absolute().
				Left(chipX).
				Top(chipY).
				Size(chipW, 18).
				Radius(9).
				IgnoreInput(true).
				Background(ui.RGBA(14, 16, 22, 0.94*chipAlpha)).
				Border(0.8, cmdVChipBorder(th, chipErr, chipAlpha)).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Children(func() {
					col := th.AccentPillInk.Alpha(chipAlpha)
					if chipErr {
						col = ui.RGBA(252, 165, 165, chipAlpha)
					}
					ui.Text(c, chipTxt).Font(fontCodeMono).FontSize(9.5).FontWeight(600).TextColor(col).SingleLine()
				})
		}
	})
}

func renderEdgeSep(c *ui.Context) {
	ui.Box(c).Size(1, 11).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, ui.RGBA(255, 255, 255, 0.13), 0.5)
	})
}

func paintEdgeHoverPearlRim(p *ui.Painter, r ui.Rect, rad, px, py float32, th ThemeTokens) {
	cx, cy := r.X+r.W*0.5, r.Y+r.H*0.5
	angDeg := float32(math.Atan2(float64(py-cy), float64(px-cx))*180.0/math.Pi) + 90.0
	rInset := ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1.0, H: r.H - 1.0}
	stops := []ui.GradientStop{
		{Color: ui.RGBA(255, 255, 255, 0.72), At: 0.00},
		{Color: ui.RGBA(255, 255, 255, 0.22), At: 0.12},
		{Color: ui.RGBA(255, 255, 255, 0.06), At: 0.28},
		{Color: ui.RGBA(255, 255, 255, 0.04), At: 0.72},
		{Color: ui.RGBA(255, 255, 255, 0.22), At: 0.88},
		{Color: ui.RGBA(255, 255, 255, 0.72), At: 1.00},
	}
	if th.Name == ThemeModePlasma {
		// 1:1 V22 body.theme-plasma .edge-hover-rim: champagne gold -> amber -> cosmic violet
		stops = []ui.GradientStop{
			{Color: ui.RGBA(254, 243, 199, 0.92), At: 0.00},
			{Color: ui.RGBA(251, 191, 36, 0.56), At: 0.11},
			{Color: ui.RGBA(167, 139, 250, 0.24), At: 0.24},
			{Color: ui.RGBA(167, 139, 250, 0.05), At: 0.50},
			{Color: ui.RGBA(167, 139, 250, 0.24), At: 0.76},
			{Color: ui.RGBA(251, 191, 36, 0.56), At: 0.89},
			{Color: ui.RGBA(254, 243, 199, 0.92), At: 1.00},
		}
	}
	p.StrokePathConicGradient(roundedRectPath(rInset, max(1, rad-0.5)), 1.15, ui.ConicGradient{
		Center: ui.Point{X: 0.5, Y: 0.5},
		Angle:  angDeg,
		Stops:  stops,
	})
}

func edgeMarqueeOffset(textW, viewW, tSec float32, reducedMotion bool) (offset, cycle float32, scroll bool) {
	if viewW <= 0 || textW <= viewW+1 {
		return 0, 0, false
	}
	const gapPx = float32(28)
	const speedPxPerSec = float32(24)
	cycle = textW + gapPx
	if reducedMotion || cycle <= 0 {
		return 0, cycle, true
	}
	offset = float32(math.Mod(float64(tSec)*float64(speedPxPerSec), float64(cycle)))
	if offset < 0 {
		offset += cycle
	}
	if offset >= cycle {
		offset -= cycle
	}
	return offset, cycle, true
}

func paintEdgeRunningMarquee(p *ui.Painter, r ui.Rect, title string, tSec float32, reducedMotion bool, th ThemeTokens) {
	if title == "" || r.W <= 2 {
		return
	}
	span := ui.Span{
		Text:   title,
		Size:   10.6,
		Weight: 620,
		Color:  th.TextPrimary,
	}
	tw, thPx := p.MeasureText(0, span)
	y := r.Y + (r.H-thPx)*0.5
	offset, cycle, scroll := edgeMarqueeOffset(tw, r.W, tSec, reducedMotion)
	p.Clip(r, 0, func() {
		if !scroll {
			p.RichText(r.X, y, 0, span)
			return
		}
		p.RichText(r.X-offset, y, 0, span)
		p.RichText(r.X-offset+cycle, y, 0, span)
	})
}

func paintEdgeMeterBars(p *ui.Painter, r ui.Rect, tSec float32, col ui.Color) {
	barW := float32(1.7)
	gap := float32(1.0)
	for i := 0; i < 4; i++ {
		phase := float64(tSec)*6.5 + float64(i)*1.1
		frac := float32(0.38 + 0.58*(0.5+0.5*math.Sin(phase)))
		bh := max(float32(3.0), r.H*frac)
		bx := r.X + float32(i)*(barW+gap)
		by := r.Y + r.H - bh
		p.Fill(ui.Rect{X: bx, Y: by, W: barW, H: bh}, col, 0.8)
	}
}

func (c *Controller) edgeSingleRunInfo(now time.Time) (string, time.Duration) {
	if c == nil {
		return "", 0
	}
	for id, st := range c.NodeStates {
		if st == nil {
			continue
		}
		if st.Status == runner.StatusRunning || st.Status == runner.StatusWaiting {
			d := st.Elapsed
			if !st.StartedAt.IsZero() && now.After(st.StartedAt) {
				if live := now.Sub(st.StartedAt); live > d {
					d = live
				}
			}
			title := c.ExternalDropTitle(id)
			return title, d
		}
	}
	return "", 0
}

func paintEdgeCompletionSweep(p *ui.Painter, r ui.Rect, rad, u float32) {
	if p == nil || u <= 0 || u >= 1 {
		return
	}
	alpha := float32(math.Sin(float64(u)*math.Pi)) * 0.78
	if alpha <= 0.01 {
		return
	}
	angDeg := u*360.0 + 90.0
	rInset := ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1.0, H: r.H - 1.0}
	p.StrokePathConicGradient(roundedRectPath(rInset, max(1, rad-0.5)), 1.35, ui.ConicGradient{
		Center: ui.Point{X: 0.5, Y: 0.5},
		Angle:  angDeg,
		Stops: []ui.GradientStop{
			{Color: ui.RGBA(167, 243, 208, alpha), At: 0.00},
			{Color: ui.RGBA(52, 211, 153, alpha*0.65), At: 0.10},
			{Color: ui.RGBA(52, 211, 153, 0), At: 0.24},
			{Color: ui.RGBA(52, 211, 153, 0), At: 0.86},
			{Color: ui.RGBA(167, 243, 208, alpha*0.75), At: 1.00},
		},
	})
}

func edgeCmdVChipState(fx CmdVFX, now time.Time) (label string, isErr bool, alpha float32) {
	if fx.StartedAt.IsZero() || (fx.Kind != "edge-sphere" && fx.Kind != "edge-empty") {
		return "", false, 0
	}
	age := now.Sub(fx.StartedAt).Seconds()
	if age < 0 || age >= 0.46 {
		return "", false, 0
	}
	t := age / 0.46
	if t < 0.2 {
		alpha = float32(t / 0.2)
	} else {
		alpha = float32(1.0 - (t-0.2)/0.8)
	}
	if fx.Kind == "edge-empty" {
		return "剪贴板为空", true, clamp01F32(alpha)
	}
	return "⌘V", false, clamp01F32(alpha)
}

func cmdVChipBorder(th ThemeTokens, isErr bool, alpha float32) ui.Color {
	if isErr {
		return ui.RGBA(248, 113, 113, 0.55*alpha)
	}
	if th.Name == ThemeModePlasma {
		return ui.RGBA(251, 191, 36, 0.48*alpha)
	}
	return ui.RGBA(244, 244, 245, 0.34*alpha)
}

func paintEdgeCmdVBurst(p *ui.Painter, r ui.Rect, rad float32, fx CmdVFX, now time.Time, th ThemeTokens) {
	if p == nil || fx.StartedAt.IsZero() {
		return
	}
	age := now.Sub(fx.StartedAt).Seconds()
	if age < 0 {
		return
	}
	switch fx.Kind {
	case "edge-sphere":
		if age >= 0.42 {
			return
		}
		u := float32(age / 0.42)
		ease := 1 - (1-u)*(1-u)*(1-u)
		col := ui.RGBA(244, 246, 255, (1-u)*0.88)
		if th.Name == ThemeModePlasma {
			col = ui.RGBA(253, 224, 170, (1-u)*0.92)
		}
		inset := -5.0*(1-ease) + 2.5*ease
		ring := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - inset*2, H: r.H - inset*2}
		p.Stroke(ring, col, max(2, rad-inset), 1.6*(1-u*0.45))
	case "edge-empty":
		if age >= 0.28 {
			return
		}
		u := float32(age / 0.28)
		p.Stroke(r, ui.RGBA(248, 113, 113, (1-u)*0.72), rad, 1.4)
	case "cancel-decide":
		if age >= 0.28 {
			return
		}
		u := float32(age / 0.28)
		ease := 1 - (1-u)*(1-u)
		out := 4.5 * ease
		ring := ui.Rect{X: r.X - out, Y: r.Y - out, W: r.W + out*2, H: r.H + out*2}
		p.Stroke(ring, ui.RGBA(148, 163, 184, (1-u)*0.60), rad+out, 1.1)
	}
}

func bindEdgeDragOrClick(el ui.Element, ctrl *Controller, onWheel func(ui.InputEvent) bool, onClick func()) ui.Element {
	return bindEdgeDragSurface(el, ctrl, 2.5, onWheel, onClick, nil)
}

func bindEdgeDragOrClickWithRight(el ui.Element, ctrl *Controller, onWheel func(ui.InputEvent) bool, onClick, onRightClick func()) ui.Element {
	return bindEdgeDragSurfaceWithRight(el, ctrl, 2.5, onWheel, onClick, nil, onRightClick)
}

func bindEdgeDragSurface(el ui.Element, ctrl *Controller, slopPx float32, onWheel func(ui.InputEvent) bool, onClick, onDoubleClick func()) ui.Element {
	return bindEdgeDragSurfaceWithRight(el, ctrl, slopPx, onWheel, onClick, onDoubleClick, nil)
}

func bindEdgeDragSurfaceWithRight(el ui.Element, ctrl *Controller, slopPx float32, onWheel func(ui.InputEvent) bool, onClick, onDoubleClick, onRightClick func()) ui.Element {
	return el.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && onWheel != nil {
			if onWheel(ev) {
				return true
			}
		}
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 0 {
				if ev.Clicks >= 2 && onDoubleClick != nil {
					ctrl.EndEdgePress()
					onDoubleClick()
					return true
				}
				ctrl.BeginEdgePress(ev.X, ev.Y, slopPx)
				return true
			}
			if ev.Button == 1 && onRightClick != nil {
				return true
			}
		case ui.InputPointerMove:
			if ctrl != nil && ctrl.edgePressActive {
				ctrl.MoveEdgePress(ev.X, ev.Y)
				return true
			}
		case ui.InputPointerUp:
			if ev.Button == 1 && onRightClick != nil {
				if !ev.Canceled {
					onRightClick()
				}
				return true
			}
			if ev.Button == 0 && ctrl != nil && ctrl.edgePressActive {
				dragged := ctrl.EndEdgePress()
				if !dragged && !ev.Canceled {
					if ev.Clicks >= 2 && onDoubleClick != nil {
						onDoubleClick()
					} else if onClick != nil {
						onClick()
					}
				}
				return true
			}
		}
		return false
	})
}

func renderCompletedEdgeCapsule(c *ui.Context, ctrl *Controller, count int, th ThemeTokens, onClick, onDismiss func()) {
	txt := "已完成"
	if count > 1 {
		txt = fmt.Sprintf("已完成 %d", count)
	}
	pill := ui.Row(c).
		Height(22).
		Padding(0, 4, 0, 4).
		Radius(11).
		AlignItems(ui.Center).
		Gap(2).
		Shrink(0).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(20, 44, 35, 0.96), At: 0},
					{Color: ui.RGBA(11, 26, 21, 0.96), At: 1},
				},
			}, 11)
			p.Stroke(r, ui.RGBA(52, 211, 153, 0.34), 11, 0.85)
		})
	applyHoverLift(pill, 11, false).Children(func() {
		c.Key("dock-badge-pass")
		mainBtn := bindEdgeDragOrClickWithRight(
			ui.Row(c).
				Height(22).
				AlignItems(ui.Center).
				Gap(4).
				Shrink(0).
				Cursor(ui.CursorPointer).
				Label("已完成节点"),
			ctrl,
			nil,
			onClick,
			onDismiss,
		)
		mainBtn.Children(func() {
			ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, ui.RGBA(52, 211, 153, 0.16), 7)
				paintWonderIcon(p, "check", ui.Rect{X: r.X + 2, Y: r.Y + 2, W: 10, H: 10}, ui.Hex("#6EE7B7"))
			})
			ui.Text(c, txt).FontSize(10.5).FontWeight(580).TextColor(ui.Hex("#D1FAE5")).SingleLine()
		})

		c.Key("dock-badge-pass-dismiss")
		dismissBtn := bindEdgeDragOrClick(
			ui.Box(c).
				Size(14, 14).
				Radius(7).
				Shrink(0).
				Cursor(ui.CursorPointer).
				Label("忽略已完成提示"),
			ctrl,
			nil,
			onDismiss,
		)
		dismissBtn.Draw(func(p *ui.Painter, r ui.Rect) {
			alpha := float32(0.42)
			if dismissBtn.Hovered() && !ctrl.EdgeDragging {
				p.Fill(r, ui.RGBA(52, 211, 153, 0.24), 7)
				alpha = 0.95
			}
			paintCloseGlyph(p, r.X+r.W*0.5, r.Y+r.H*0.5, 2.7, ui.RGBA(209, 250, 229, alpha))
		})
	})
}

func renderFailedEdgeCapsule(c *ui.Context, ctrl *Controller, count int, th ThemeTokens, onClick, onDismiss func()) {
	txt := "异常"
	if count > 1 {
		txt = fmt.Sprintf("异常 %d", count)
	}
	pill := ui.Row(c).
		Height(22).
		Padding(0, 4, 0, 4).
		Radius(11).
		AlignItems(ui.Center).
		Gap(2).
		Shrink(0).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(52, 20, 28, 0.96), At: 0},
					{Color: ui.RGBA(31, 11, 17, 0.96), At: 1},
				},
			}, 11)
			p.Stroke(r, ui.RGBA(251, 113, 133, 0.38), 11, 0.85)
		})
	applyHoverLift(pill, 11, false).Children(func() {
		c.Key("dock-badge-fail")
		mainBtn := bindEdgeDragOrClickWithRight(
			ui.Row(c).
				Height(22).
				AlignItems(ui.Center).
				Gap(4).
				Shrink(0).
				Cursor(ui.CursorPointer).
				Label("异常节点"),
			ctrl,
			nil,
			onClick,
			onDismiss,
		)
		mainBtn.Children(func() {
			ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, ui.RGBA(244, 63, 94, 0.18), 7)
				paintWonderIcon(p, "alert", ui.Rect{X: r.X + 2, Y: r.Y + 2, W: 10, H: 10}, ui.Hex("#FDA4AF"))
			})
			ui.Text(c, txt).FontSize(10.5).FontWeight(580).TextColor(ui.Hex("#FFE4E6")).SingleLine()
		})

		c.Key("dock-badge-fail-dismiss")
		dismissBtn := bindEdgeDragOrClick(
			ui.Box(c).
				Size(14, 14).
				Radius(7).
				Shrink(0).
				Cursor(ui.CursorPointer).
				Label("忽略异常提示"),
			ctrl,
			nil,
			onDismiss,
		)
		dismissBtn.Draw(func(p *ui.Painter, r ui.Rect) {
			alpha := float32(0.45)
			if dismissBtn.Hovered() && !ctrl.EdgeDragging {
				p.Fill(r, ui.RGBA(251, 113, 133, 0.26), 7)
				alpha = 0.95
			}
			paintCloseGlyph(p, r.X+r.W*0.5, r.Y+r.H*0.5, 2.7, ui.RGBA(255, 228, 230, alpha))
		})
	})
}

func renderVectorEdgeBadge(c *ui.Context, ctrl *Controller, key string, bgCol, brdCol, fgCol ui.Color, kind string, count int, tSec float32, aria string, onClick, onRightClick func()) {
	c.Key(key)
	badge := bindEdgeDragOrClickWithRight(
		ui.Row(c).
			Height(22).
			Padding(0, 8, 0, 7).
			Radius(11).
			Background(bgCol).
			Border(0.75, brdCol).
			AlignItems(ui.Center).
			Gap(4).
			Shrink(0).
			Cursor(ui.CursorPointer).
			Label(aria),
		ctrl,
		nil,
		onClick,
		onRightClick,
	)
	applyHoverLift(badge, 11, false).Children(func() {
		if kind == "run" {
			ui.Box(c).Size(9, 10).Draw(func(p *ui.Painter, r ui.Rect) {
				paintEdgeMeterBars(p, r, tSec, fgCol)
			})
		} else {
			ui.Box(c).Size(10.5, 10.5).Draw(func(p *ui.Painter, r ui.Rect) {
				paintWonderIcon(p, kind, r, fgCol)
			})
		}
		ui.Text(c, fmt.Sprintf("%d", count)).Font(fontCodeMono).FontSize(10.5).FontWeight(640).TextColor(fgCol).SingleLine()
	})
}

// RenderEdgeRadar renders the 1-to-1 Concurrent Task Radar companion popover below/above the collapsed strip.
func RenderEdgeRadar(c *ui.Context, ctrl *Controller) {
	c.SetTheme(transparentDarkTheme())
	th := ctrl.ActiveTheme()
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	entries := ctrl.EdgeTaskEntries(now)
	winW, winH := EdgeRadarDimensions(len(entries))
	wf, hf := float32(winW), float32(winH)

	ui.Column(c).
		Size(wf, hf).
		Radius(16).
		Padding(10, 12).
		Gap(6).
		Draw(func(p *ui.Painter, r ui.Rect) {
			paintV21PodSurface(p, r, 16, th, ctrl.StageBackdrop)
		}).
		Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "并发任务监控").FontSize(11.8).FontWeight(680).TextColor(th.TextPrimary).Grow(1).SingleLine()
				c.Key("radar-close")
				cls := ui.Box(c).
					Size(20, 20).
					Radius(10).
					Cursor(ui.CursorPointer).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Label("关闭任务雷达")
				cls.Draw(func(p *ui.Painter, r ui.Rect) {
					if cls.Hovered() {
						p.Fill(r, ui.RGBA(255, 255, 255, 0.10), 10)
					}
					paintCloseGlyph(p, r.X+r.W/2, r.Y+r.H/2, 3.2, th.TextMuted)
				})
				if cls.Clicked() {
					ctrl.EdgeRadarOpen = false
					ctrl.emitChange()
				}
			})

			if len(entries) == 0 {
				ui.Text(c, "当前没有运行或最近完成的任务").FontSize(11.0).TextColor(th.TextMuted)
				return
			}

			rowW := wf - 24
			for _, ent := range entries {
				entry := ent
				c.Key("radar-row:" + entry.DropID)
				isRun := entry.Status == runner.StatusRunning || entry.Status == runner.StatusWaiting
				dotCol := colTracePass
				statusLabel := "✓"
				if isRun {
					dotCol = ui.Hex("#93C5FD")
					if th.Name == ThemeModePlasma {
						dotCol = colTraceRun
					}
					statusLabel = formatElapsed(entry.Elapsed)
				} else if entry.Status == runner.StatusFail {
					dotCol = colTraceFail
					statusLabel = "FAIL"
				} else if entry.Status == runner.StatusWarn {
					dotCol = colTraceRun
					statusLabel = "WARN"
				} else if entry.Metric != "" {
					statusLabel = compactPreview(entry.Metric, 8)
				}

				row := ui.Row(c).
					Width(rowW).
					Height(44).
					Padding(0, 9).
					Radius(10).
					Background(ui.RGBA(255, 255, 255, 0.04)).
					Border(0.7, ui.RGBA(255, 255, 255, 0.07)).
					AlignItems(ui.Center).
					Gap(8).
					Cursor(ui.CursorPointer).
					Label("雷达任务:" + entry.DropID)
				var actionClicked bool
				applyHoverLift(row, 10, false).Children(func() {
					ui.Box(c).Size(7, 7).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Fill(r, dotCol, 3.5)
					})
					ui.Column(c).Grow(1).Gap(1).Children(func() {
						ui.Text(c, entry.Title).FontSize(11.4).FontWeight(650).TextColor(th.TextPrimary).SingleLine()
						sub := entry.InputSummary
						if sub == "" {
							sub = entry.Headline
						}
						if sub == "" {
							sub = entry.DropID
						}
						sEl := ui.Text(c, compactPreview(sub, 20)).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
						applySmartMono(sEl, sub)
					})
					stEl := ui.Text(c, statusLabel).FontSize(10.2).FontWeight(600).TextColor(dotCol).SingleLine().Shrink(0)
					applySmartMono(stEl, statusLabel)
					if isRun {
						c.Key("radar-stop:" + entry.DropID)
						stopBtn := ui.Row(c).
							Height(22).
							Padding(0, 7).
							Radius(7).
							Background(th.FailBg).
							Border(0.7, th.FailBorder).
							AlignItems(ui.Center).
							Gap(3).
							Shrink(0).
							Cursor(ui.CursorPointer).
							Label("停止任务:" + entry.DropID)
						stopBtn.Children(func() {
							ui.Box(c).Size(8, 8).Draw(func(p *ui.Painter, r ui.Rect) {
								paintWonderIcon(p, "stop", r, th.FailText)
							})
							ui.Text(c, "停").FontSize(10.0).FontWeight(650).TextColor(th.FailText).SingleLine()
						})
						if stopBtn.Clicked() {
							actionClicked = true
							ctrl.CancelDropRun(entry.DropID, now)
						}
					} else if !entry.HasSticky && ctrl.DropByID(entry.DropID) != nil {
						c.Key("radar-pin:" + entry.DropID)
						pinBtn := ui.Row(c).
							Height(22).
							Padding(0, 7).
							Radius(7).
							Background(ui.RGBA(255, 255, 255, 0.06)).
							Border(0.7, ui.RGBA(255, 255, 255, 0.12)).
							AlignItems(ui.Center).
							Shrink(0).
							Cursor(ui.CursorPointer).
							Label("贴出便签:" + entry.DropID)
						pinBtn.Children(func() {
							ui.Text(c, "便签").FontSize(10.0).FontWeight(600).TextColor(th.TextSecondary).SingleLine()
						})
						if pinBtn.Clicked() {
							actionClicked = true
							ctrl.PinResult(entry.DropID, now)
							ctrl.EdgeRadarOpen = false
							ctrl.emitChange()
						}
					}
				})
				if row.Clicked() && !actionClicked {
					ctrl.EdgeRadarOpen = false
					ctrl.OpenNodeFocus(entry.DropID)
				}
			}
		})
}

// RenderStickyNote renders Screen 7 (Independent Desktop Glass Sticky Notes) via the shared ResultCard component.
// New drops default to Peek (328x178) unless configured in DROP.md sticky.default_tier, stepping cleanly across AllowedTiers.
func RenderStickyNote(c *ui.Context, ctrl *Controller, note *StickyNote) {
	c.SetTheme(transparentDarkTheme())
	if note == nil {
		return
	}
	th := ctrl.ActiveTheme()
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}

	tier := note.EffectiveTier()
	allowed := note.EffectiveAllowedTiers()
	tierIdx := 0
	for i, t := range allowed {
		if t == tier {
			tierIdx = i
			break
		}
	}
	canUp := tierIdx+1 < len(allowed)
	canDown := tierIdx > 0

	winW, winH := StickyDimensionsForNote(note)
	wf, hf := float32(winW), float32(winH)
	innerW := wf - 34
	effStatus := note.EffectiveStatus()
	isFail := effStatus == "fail"
	isWarn := effStatus == "warn"

	d := ctrl.DropByID(note.DropID)
	cardData := ProjectStickyNoteToCard(note, d)
	ctrl.ApplyLiveOverlay(d, &cardData, StickyScopeKey(note.ID), false, note.Params, note.InputText, note.InputFiles)
	activeTab := note.ActiveTab
	if activeTab != "detail" {
		activeTab = "summary"
	}

	pad := float32(0)
	cardW, cardH := wf, hf
	if ctrl.StageBackdrop {
		pad = 6
		cardW, cardH = wf-12, hf-12
		innerW -= 12
	}
	bodyH := cardH - 114
	if tier == TierPeek {
		bodyH = cardH - 102
	}
	if bodyH < 64 {
		bodyH = 64
	}

	outer := ui.Box(c).Size(wf, hf).Padding(pad)
	outer.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown {
			if ctrl.AcknowledgeNode(note.DropID) {
				ctrl.emitChange()
			}
		}
		return false
	})
	if ctrl.StageBackdrop {
		outer.Draw(func(p *ui.Painter, r ui.Rect) {
			paintBackdropAurora(p, r)
		})
	}
	outer.Children(func() {
		card := ui.Column(c).
			Size(cardW, cardH).
			Radius(20).
			Padding(15, 17).
			Gap(10).
			Draw(func(p *ui.Painter, r ui.Rect) {
				paintV21PodSurface(p, r, 20, th, ctrl.StageBackdrop)
				if isFail {
					p.Stroke(r, th.FailBorder, 20, 1.2)
				} else if isWarn {
					p.Stroke(r, colTraceRun.Alpha(0.45), 20, 1.2)
				}
			})

		card.Children(func() {
			// Header: close dot, pin icon, title, timestamp, metric badge, and tier step controls (⤢ / ⤡).
			ui.Row(c).
				AlignItems(ui.Center).
				Gap(7).
				DragWindow().
				Children(func() {
					renderMacTrafficCloseDot(c, "sticky-close:"+note.ID, "关闭便签", "关闭桌面便签", func() {
						ctrl.DismissSticky(note.ID)
					})
					pinCol := th.TextMuted
					if isFail {
						pinCol = colTraceFail
					} else if isWarn {
						pinCol = colTraceRun
					}
					ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
						paintWonderIcon(p, "pin", r, pinCol)
					})
					ui.Text(c, note.Title).FontSize(13.8).FontWeight(700).TextColor(th.TextPrimary).Grow(1).SingleLine()

					tsHHMM := strings.TrimSpace(cardData.UpdatedHHMM)
					if tsHHMM == "" {
						ts := note.UpdatedAt
						if ts.IsZero() {
							ts = note.CreatedAt
						}
						if !ts.IsZero() {
							tsHHMM = ts.Format("15:04")
						}
					}
					if tsHHMM != "" {
						ui.Text(c, tsHHMM).Font(fontCodeMono).FontSize(10.2).TextColor(th.TextMuted).SingleLine()
					}
					metricTxt := strings.TrimSpace(cardData.Metric)
					if metricTxt == "" {
						metricTxt = strings.TrimSpace(note.Metric)
					}
					if metricTxt == "" {
						if isFail {
							metricTxt = "FAIL"
						} else if isWarn {
							metricTxt = "WARN"
						}
					}
					if metricTxt != "" {
						mBg := ui.RGBA(16, 185, 129, 0.12)
						mBrd := ui.RGBA(52, 211, 153, 0.32)
						mTxt := ui.Hex("#6EE7B7")
						if isFail {
							mBg = th.FailBg
							mBrd = th.FailBorder
							mTxt = th.FailText
						} else if isWarn {
							mBg = ui.RGBA(245, 158, 11, 0.14)
							mBrd = ui.RGBA(245, 158, 11, 0.36)
							mTxt = ui.Hex("#FCD34D")
						}
						ui.Box(c).
							Height(22).
							Padding(0, 8).
							Radius(11).
							Background(mBg).
							Border(0.8, mBrd).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Children(func() {
								mEl := ui.Text(c, compactPreview(metricTxt, 12)).FontSize(10.2).FontWeight(650).TextColor(mTxt).SingleLine()
								applySmartMono(mEl, metricTxt)
							})
					}

					if canUp {
						upLabel := "展开便签"
						upIcon := "expand"
						if allowed[tierIdx+1] == TierWide {
							upLabel = "升档双栏"
							upIcon = "expand-h"
						}
						c.Key("sticky-tier-up:" + note.ID)
						upBtn := ui.Box(c).
							Size(22, 22).
							Radius(7).
							Background(ui.RGBA(255, 255, 255, 0.05)).
							Cursor(ui.CursorPointer).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Label(upLabel)
						upBtn.Draw(func(p *ui.Painter, r ui.Rect) {
							if upBtn.Hovered() {
								p.Fill(r, ui.RGBA(255, 255, 255, 0.12), 7)
							}
							paintWonderIcon(p, upIcon, ui.Rect{X: r.X + 4, Y: r.Y + 4, W: 14, H: 14}, th.TextSecondary)
						})
						if upBtn.Clicked() {
							_ = ctrl.StepStickyTier(note.ID, 1)
						}
					}

					if canDown {
						downIcon := "collapse"
						if tier == TierWide && allowed[tierIdx-1] == TierStandard {
							downIcon = "collapse-h"
						}
						c.Key("sticky-tier-down:" + note.ID)
						downBtn := ui.Box(c).
							Size(22, 22).
							Radius(7).
							Background(ui.RGBA(255, 255, 255, 0.05)).
							Cursor(ui.CursorPointer).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Label("收起便签")
						downBtn.Draw(func(p *ui.Painter, r ui.Rect) {
							if downBtn.Hovered() {
								p.Fill(r, ui.RGBA(255, 255, 255, 0.12), 7)
							}
							paintWonderIcon(p, downIcon, ui.Rect{X: r.X + 4, Y: r.Y + 4, W: 14, H: 14}, th.TextSecondary)
						})
						if downBtn.Clicked() {
							_ = ctrl.StepStickyTier(note.ID, -1)
						}
					}
				})

			bodyOpts := ResultCardViewOpts{
				Host:      "sticky",
				ScopeKey:  "sticky:" + note.ID,
				StickyID:  note.ID,
				Tier:      tier,
				ActiveTab: activeTab,
				OnTabChange: func(tab string) {
					ctrl.SetStickyTab(note.ID, tab)
				},
				Width:      innerW,
				MaxBodyH:   bodyH,
				ReadOnly:   false,
				AllowSplit: note.Size != "board",
				Now:        now,
			}

			if tier == TierPeek {
				c.Key("sticky-peek-body:" + note.ID)
				peekCard := ui.Column(c).
					Width(innerW).
					Grow(1).
					Padding(8, 10).
					Radius(11).
					Background(ui.RGBA(255, 255, 255, 0.032)).
					Border(0.7, ui.RGBA(255, 255, 255, 0.06)).
					Gap(5)
				if canUp {
					peekCard = peekCard.Cursor(ui.CursorPointer)
				}
				bodyOpts.Width = innerW - 20
				applyHoverLift(peekCard, 11, false).Children(func() {
					RenderResultCardBody(c, ctrl, cardData, th, bodyOpts)
				})
				if canUp && peekCard.Clicked() {
					_ = ctrl.StepStickyTier(note.ID, 1)
				}

				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					noteEng, noteModel := splitStickyEngineBadge(note.EngineBadge)
					if noteEng == "" && d != nil {
						noteEng = ctrl.ResolvedEngineForDrop(d)
					}
					if noteModel == "" && d != nil && strings.TrimSpace(d.Model) != "" {
						noteModel = strings.TrimSpace(d.Model)
					}
					if noteEng != "" {
						ui.Box(c).Size(13, 13).Draw(func(p *ui.Painter, r ui.Rect) {
							paintAgentIcon(p, r, noteEng)
						})
					}
					meta := noteModel
					if meta == "" && noteEng != "" {
						meta = AgentDisplayName(noteEng)
					}
					if meta != "" {
						mEl := ui.Text(c, compactPreview(meta, 14)).FontSize(10.2).TextColor(th.TextMuted).SingleLine()
						applySmartMono(mEl, meta)
					}
					ui.Spacer(c)
					renderCardGhostIconBtn(c, "sticky-copy:"+note.ID, "copy", "复制便签", th, func() {
						txt := note.Content
						if txt == "" {
							txt = note.Headline
						}
						if ctrl.Callbacks.OnCopy != nil {
							ctrl.Callbacks.OnCopy(txt)
						}
						ctrl.ShowToast("已复制贴板内容", now)
					})
				})
				return
			}

			RenderResultCardBody(c, ctrl, cardData, th, bodyOpts)

			// Footer actions: V22 quiet ghost icon group + contextual terminal handoff CTA.
			ui.Row(c).
				AlignItems(ui.Center).
				Gap(6).
				Padding(7, 0, 0, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(ui.RGBA(255, 255, 255, 0.055)).
				Children(func() {
					noteEng, noteModel := splitStickyEngineBadge(note.EngineBadge)
					if noteEng == "" && d != nil {
						noteEng = ctrl.ResolvedEngineForDrop(d)
					}
					if noteModel == "" && d != nil && strings.TrimSpace(d.Model) != "" {
						noteModel = strings.TrimSpace(d.Model)
					}
					if isFail && noteModel == "" && noteEng == "" {
						ui.Text(c, "pin_on_fail 告警").FontSize(10.2).TextColor(th.TextMuted).Grow(1).SingleLine()
					} else {
						if noteEng != "" {
							ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
								paintAgentIcon(p, r, noteEng)
							})
						}
						meta := noteModel
						if meta == "" && noteEng != "" {
							meta = AgentDisplayName(noteEng)
						}
						if meta != "" {
							mEl := ui.Text(c, compactPreview(meta, 16)).FontSize(10.2).TextColor(th.TextMuted).SingleLine()
							applySmartMono(mEl, meta)
						}
						if badge := stickySessionBadge(note); badge != "" {
							sCol := th.TextMuted
							if note.SessionMode == "continue" {
								sCol = th.AccentPillInk
							}
							ui.Text(c, "· "+badge).FontSize(10.2).TextColor(sCol).SingleLine()
						}
						ui.Spacer(c)
					}

					if note.SessionMode == "continue" {
						renderCardGhostIconBtn(c, "sticky-reset-sess:"+note.ID, "refresh", "新开会话", th, func() {
							ctrl.ResetDropSession(note.DropID, now)
						})
					}
					if note.LogPath != "" {
						renderCardGhostIconBtn(c, "sticky-log:"+note.ID, "log", "便签查看日志", th, func() {
							if ctrl.Callbacks.OnOpenPath != nil {
								ctrl.Callbacks.OnOpenPath(note.LogPath)
							}
						})
					}
					renderCardGhostIconBtn(c, "sticky-copy:"+note.ID, "copy", "复制便签", th, func() {
						txt := note.Content
						if txt == "" {
							txt = note.Headline
						}
						if ctrl.Callbacks.OnCopy != nil {
							ctrl.Callbacks.OnCopy(txt)
						}
						ctrl.ShowToast("已复制贴板内容", now)
					})
					if ctrl.Callbacks.OnHandoff != nil && d != nil {
						if isFail || isWarn || activeTab == "detail" {
							c.Key("sticky-handoff:" + note.ID)
							hBg := ui.RGBA(255, 255, 255, 0.06)
							hBrd := ui.RGBA(255, 255, 255, 0.14)
							hTxt := th.TextPrimary
							if isFail {
								hBg = th.FailBg
								hBrd = th.FailBorder
								hTxt = th.FailText
							} else if isWarn {
								hBg = ui.RGBA(245, 158, 11, 0.14)
								hBrd = ui.RGBA(245, 158, 11, 0.36)
								hTxt = ui.Hex("#FCD34D")
							}
							hBtn := ui.Row(c).
								Height(28).
								Padding(0, 10).
								Radius(8).
								Background(hBg).
								Border(0.8, hBrd).
								AlignItems(ui.Center).
								Gap(5).
								Cursor(ui.CursorPointer).
								Label("终端接管")
							applyHoverLift(hBtn, 8, false).Children(func() {
								ui.Box(c).Size(12, 12).Draw(func(p *ui.Painter, r ui.Rect) {
									paintWonderIcon(p, "terminal", r, hTxt)
								})
								ui.Text(c, "终端接管").FontSize(10.8).FontWeight(600).TextColor(hTxt).SingleLine()
							})
							if hBtn.Clicked() {
								ctrl.Callbacks.OnHandoff(d, note.LogPath)
							}
						} else {
							renderCardGhostIconBtn(c, "sticky-handoff:"+note.ID, "terminal", "终端查看", th, func() {
								ctrl.Callbacks.OnHandoff(d, note.LogPath)
							})
						}
					}
				})
		})
	})
}

func renderCompactedStepRow(c *ui.Context, item compactedStep, rowW float32, th ThemeTokens) {
	ui.Column(c).Width(rowW).Gap(2).Children(func() {
		ui.Row(c).Width(rowW).AlignItems(ui.Center).Gap(6).Children(func() {
			if badge := item.timeBadge(); badge != "" {
				ui.Text(c, badge).Font(fontCodeMono).FontSize(10.0).TextColor(ui.Hex("#7c7f8c")).SingleLine().Shrink(0)
			}
			ui.Text(c, item.Label).FontSize(10.8).TextColor(th.TextSecondary).Grow(1).SingleLine()
			if item.Count > 1 {
				ui.Box(c).
					Padding(1, 6).
					Radius(999).
					Background(th.AccentPillBg).
					Border(0.7, th.AccentPillBorder).
					Shrink(0).
					Children(func() {
						ui.Text(c, fmt.Sprintf("×%d", item.Count)).Font(fontCodeMono).FontSize(9.8).FontWeight(650).TextColor(th.AccentPillInk).SingleLine()
					})
			}
		})
		if hint := item.detailHint(); hint != "" {
			hEl := ui.Text(c, "  ↳ "+hint).FontSize(10.0).TextColor(th.TextMuted).SingleLine()
			applySmartMono(hEl, hint)
		}
	})
}

func stickySessionBadge(note *StickyNote) string {
	switch note.SessionMode {
	case "continue":
		if note.SessionTurn > 0 {
			return fmt.Sprintf("持久会话 · 第 %d 轮", note.SessionTurn)
		}
		return "持久会话"
	case "keep":
		return "持久会话"
	case "ephemeral":
		return "临时会话"
	default:
		return ""
	}
}

func splitStickyEngineBadge(badge string) (engine, model string) {
	s := strings.TrimSpace(badge)
	if s == "" {
		return "", ""
	}
	if strings.HasPrefix(s, "WF") {
		return "workflow", strings.TrimPrefix(strings.TrimPrefix(s, "WF"), "·")
	}
	if strings.EqualFold(s, "0-Token") || strings.EqualFold(s, "shell") {
		return "shell", ""
	}
	parts := strings.SplitN(s, "·", 2)
	eng := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(parts[0], "★", "")))
	if canon, ok := runner.ParseAgentID(eng); ok {
		eng = canon
	}
	if len(parts) == 2 {
		return eng, strings.TrimSpace(parts[1])
	}
	return eng, ""
}

// =====================================================================
// Form A Harmonious Quick-Launch Star Arc (R=118, Z=70, 30px Taper Pearls)
// =====================================================================

// EdgeArcAimAngle computes the continuous 4-edge inward normal orientation (in radians)
// calibrated strictly to the actual physical footprint of the 5-pearl Star Arc (R=118, half-span ~81px, depth ~112px):
//   - Any open position (>= 92px from left/right edges, >= 118px from bottom): exact +π/2 (dead-center straight down)
//   - Right edge (<= 50px): π (pure leftward)
//   - Bottom edge (<= 70px): -π/2 (dead-center straight up)
//   - Left edge (<= 50px): 0 (pure rightward)
func EdgeArcAimAngle(sphereCenterX, sphereCenterY float32, wa mygo.Rectangle) float32 {
	if wa.Width <= 0 || wa.Height <= 0 {
		return float32(math.Pi * 0.5)
	}
	distLeft := sphereCenterX - float32(wa.X)
	distRight := float32(wa.X+wa.Width) - sphereCenterX
	distTop := sphereCenterY - float32(wa.Y)
	distBot := float32(wa.Y+wa.Height) - sphereCenterY

	pushRight := smoothstep01F32(0, 1, (92.0-distLeft)/42.0)
	pushLeft := smoothstep01F32(0, 1, (92.0-distRight)/42.0)
	pushUp := smoothstep01F32(0, 1, (118.0-distBot)/48.0) * 1.55
	sideWall := max(pushLeft, pushRight)
	// Top menu-bar clearance only tilts side-docked arcs; open horizontal positions already aim downward (+π/2).
	pushTop := smoothstep01F32(0, 1, (92.0-distTop)/44.0) * sideWall * 0.72

	wallW := min(float32(1.0), max(sideWall, min(float32(1.0), pushUp)))
	vx := pushRight - pushLeft
	vy := (1.0-wallW)*0.75 + pushTop - pushUp
	return float32(math.Atan2(float64(vy), float64(vx)))
}

// EdgeArcAnchorLocal returns the geometric Star Arc center coordinates inside the Form A sphere or horizontal capsule.
// Both idle sphere and expanded horizontal capsule anchor symmetrically at (pillW/2, pillH/2) so the Star Arc
// stays centered beneath/above the full pill body rather than offset to the left edge.
func EdgeArcAnchorLocal(hasBadges bool, pillW, pillH float32) (float32, float32) {
	return pillW * 0.5, pillH * 0.5
}

// EdgeArcTriggerHit reports whether local pointer coordinates (ptrX, ptrY) fall inside the Star Arc wake zone.
// In capsule mode (hasBadges), hovering anywhere over the horizontal capsule wakes the centered Star Arc;
// in idle sphere mode, the circular 66x66 sphere wakes the arc.
func EdgeArcTriggerHit(hasBadges bool, ptrX, ptrY, pillW, pillH float32) bool {
	if hasBadges {
		return ptrX >= 0 && ptrX <= pillW && ptrY >= 0 && ptrY <= pillH
	}
	ax, ay := pillW*0.5, pillH*0.5
	rad := pillH * 0.5
	dx := ptrX - ax
	dy := ptrY - ay
	return dx*dx+dy*dy <= rad*rad
}

// EdgeArcAimAngleFor computes the Star Arc orientation for either the idle sphere or horizontal capsule.
// Capsule mode aims vertically downward (or upward near bottom edge) so pearls clear the 38px horizontal pill body.
func EdgeArcAimAngleFor(sphereCenterX, sphereCenterY float32, wa mygo.Rectangle, isCapsule bool) float32 {
	if !isCapsule {
		return EdgeArcAimAngle(sphereCenterX, sphereCenterY, wa)
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return float32(math.Pi * 0.5)
	}
	distLeft := sphereCenterX - float32(wa.X)
	distBot := float32(wa.Y+wa.Height) - sphereCenterY
	vy := float32(1.0)
	if distBot < 122.0 {
		vy = -1.0
	}
	vx := smoothstep01F32(0, 1, (92.0-distLeft)/42.0) * 0.16
	return float32(math.Atan2(float64(vy), float64(vx)))
}

// EdgeArcOverlayPlacement positions the transparent Star Arc overlay around (sphereCenterX, sphereCenterY)
// shifted slightly toward aimRad for label clearance and clamped cleanly inside wa.
func EdgeArcOverlayPlacement(sphereCenterX, sphereCenterY int, aimRad float32, wa mygo.Rectangle) (winX, winY int, localX, localY float32) {
	biasX := int(math.Round(math.Cos(float64(aimRad)) * 42.0))
	biasY := int(math.Round(math.Sin(float64(aimRad)) * 42.0))
	wx := sphereCenterX - EdgeArcOverlayWidth/2 + biasX
	wy := sphereCenterY - EdgeArcOverlayHeight/2 + biasY
	wx, wy = clampRectToWorkArea(wx, wy, EdgeArcOverlayWidth, EdgeArcOverlayHeight, wa)
	return wx, wy, float32(sphereCenterX - wx), float32(sphereCenterY - wy)
}

type edgeArcPearlSlot struct {
	Idx         int
	Drop        *drop.Drop
	X, Y        float32
	Theta       float32
	Diam        float32
	Opacity     float32
	FocusWeight float64
}

func computeEdgeArcSlots(ctrl *Controller, sx, sy, bloom float32, isSliding bool) (ax, ay, R, aim float32, zenithIdx, focusedIdx int, slots []edgeArcPearlSlot) {
	drops := ctrl.EdgeArcDrops()
	if len(drops) == 0 || bloom <= 0.02 {
		return sx, sy, EdgeArcRadius, ctrl.EdgeArcAim, 0, 0, nil
	}
	aim = ctrl.EdgeArcAim
	if !ctrl.EdgeArcAimInit && aim == 0 {
		aim = float32(math.Pi * 0.5)
	}
	zenithDist := EdgeArcZenithDist * (0.74 + 0.26*bloom)
	R = EdgeArcRadius
	ax = sx - float32(math.Cos(float64(aim)))*(R-zenithDist)
	ay = sy - float32(math.Sin(float64(aim)))*(R-zenithDist)

	n := len(drops)
	nf := float64(n)
	zenithIdx = ((int(math.Round(ctrl.EdgeArcWheelIdx)) % n) + n) % n
	focusedIdx = zenithIdx
	if !isSliding && ctrl.EdgeArcHotIdx >= 0 && ctrl.EdgeArcHotIdx < n {
		focusedIdx = ctrl.EdgeArcHotIdx
	}

	slots = make([]edgeArcPearlSlot, 0, min(n, 6))
	for idx, d := range drops {
		slotDelta := wrapArcDelta(float64(idx)-ctrl.EdgeArcWheelIdx, nf)
		if math.Abs(slotDelta) > EdgeArcMaxVisSlot {
			continue
		}
		theta := aim + float32(slotDelta)*EdgeArcSlotRad
		px := ax + float32(math.Cos(float64(theta)))*R
		py := ay + float32(math.Sin(float64(theta)))*R

		edgeCos := math.Max(0, math.Cos((slotDelta/EdgeArcMaxVisSlot)*(math.Pi*0.5)))
		edgeFade := math.Pow(edgeCos, 1.30)
		cSlotBell := math.Exp(-(slotDelta * slotDelta) / 0.26)
		focusWeight := cSlotBell
		if !isSliding && ctrl.EdgeArcHotIdx >= 0 && ctrl.EdgeArcHotIdx < n {
			if idx == focusedIdx {
				focusWeight = 1.0
			} else {
				focusWeight = 0.0
			}
		}
		sc := float32(0.76+0.18*edgeCos+0.20*focusWeight) * (0.75 + 0.25*bloom)
		op := bloom * float32(math.Min(1.0, edgeFade*(0.64+0.44*focusWeight)))
		if op <= 0.02 {
			continue
		}
		slots = append(slots, edgeArcPearlSlot{
			Idx:         idx,
			Drop:        d,
			X:           px,
			Y:           py,
			Theta:       theta,
			Diam:        EdgeArcPearlBase * sc,
			Opacity:     op,
			FocusWeight: focusWeight,
		})
	}
	return ax, ay, R, aim, zenithIdx, focusedIdx, slots
}

// EdgeArcInputRegions computes tight mouse-capture rectangles around the visible Star Arc pearls
// (never overlapping the 66x66 mother sphere) so all empty background pixels click right through to macOS apps.
func EdgeArcInputRegions(ctrl *Controller, now time.Time) []mygo.Rectangle {
	if ctrl == nil || ctrl.EdgeArcBloom <= 0.12 {
		return nil
	}
	sx, sy := ctrl.EdgeArcLocalX, ctrl.EdgeArcLocalY
	if sx == 0 && sy == 0 {
		sx, sy = float32(EdgeArcOverlayWidth)*0.5, 58
	}
	_, _, _, _, _, _, slots := computeEdgeArcSlots(ctrl, sx, sy, ctrl.EdgeArcBloom, ctrl.EdgeArcIsSliding(now))
	if len(slots) == 0 {
		return nil
	}
	rects := make([]mygo.Rectangle, 0, len(slots))
	for _, sl := range slots {
		pad := float32(7.0)
		rx := int(math.Floor(float64(sl.X - sl.Diam*0.5 - pad)))
		ry := int(math.Floor(float64(sl.Y - sl.Diam*0.5 - pad)))
		rw := int(math.Ceil(float64(sl.Diam + pad*2)))
		rh := int(math.Ceil(float64(sl.Diam + pad*2)))
		if rw > 0 && rh > 0 {
			rects = append(rects, mygo.Rectangle{X: rx, Y: ry, Width: rw, Height: rh})
		}
	}
	return rects
}

func paintArcDropIcon(p *ui.Painter, r ui.Rect, engine string, d *drop.Drop, alpha float32) {
	if p == nil || d == nil || alpha <= 0.02 {
		return
	}
	if d.Watch.IsConfigured() {
		paintWonderIcon(p, "bell", r, ui.RGBA(230, 234, 245, alpha))
		return
	}
	if d.IsWorkflow() {
		paintStandardAgentIcon(p, r, "workflow", false)
		return
	}
	paintStandardAgentIcon(p, r, engine, false)
}

// RenderEdgeQuickArc renders the harmonious Form A Quick-Launch Star Arc (R=118px, Z=70px, 30px progressive-taper pearls):
//   - 1.15px gradient silver/plasma hairline arc + 17 rotating Leica vernier dial ticks synchronized 1:1 with wheelIdx
//   - Stationary C-position viewfinder notch & subtle sliding focal ring
//   - Zero-cliff raised-cosine wingtip fade + continuous Gaussian C-slot magnification lens
//   - Scroll-hide-text during rotary motion, revealing ONLY the single settled C-slot node title 75ms after stop.
func RenderEdgeQuickArc(c *ui.Context, ctrl *Controller) {
	c.SetTheme(transparentDarkTheme())
	th := ctrl.ActiveTheme()
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	aimTarget := ctrl.EdgeArcAimTarget
	if !ctrl.EdgeArcAimInit && aimTarget == 0 {
		if ctrl.EdgeArcAim != 0 {
			aimTarget = ctrl.EdgeArcAim
		} else {
			aimTarget = float32(math.Pi * 0.5)
		}
	}
	// Only advance inside RenderEdgeQuickArc during standalone headless tests; in desktop runtime App ticks StepEdgeArc with live screen aimRad.
	if ctrl.Callbacks.LiveArcCursor == nil {
		ctrl.StepEdgeArc(now, aimTarget)
	}
	if ctrl.NeedsEdgeArcFrame(now) && !ctrl.ReducedMotion {
		c.After(16 * time.Millisecond)
	}

	wf, hf := float32(EdgeArcOverlayWidth), float32(EdgeArcOverlayHeight)
	sx, sy := ctrl.EdgeArcLocalX, ctrl.EdgeArcLocalY
	if sx == 0 && sy == 0 {
		sx, sy = wf*0.5, 58
	}
	bloom := ctrl.EdgeArcBloom
	isSliding := ctrl.EdgeArcIsSliding(now)
	ax, ay, R, aim, _, focusedIdx, slots := computeEdgeArcSlots(ctrl, sx, sy, bloom, isSliding)

	c.Key("edge-arc-stage")
	stage := ui.Box(c).Size(wf, hf)
	_, _, stageOver := stage.PointerPosition()

	onArcWheel := func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll {
			ts := ev.Time
			if ts.IsZero() {
				ts = now
			}
			ctrl.ScrollEdgeArc(ev.DX, ev.DY, ts)
			return true
		}
		return false
	}

	stage.HandleInput(func(ev ui.InputEvent) bool {
		ts := ev.Time
		if ts.IsZero() {
			ts = now
		}
		switch ev.Kind {
		case ui.InputScroll:
			ctrl.ScrollEdgeArc(ev.DX, ev.DY, ts)
			return true
		case ui.InputPointerDown:
			if ev.Button == 0 && math.Hypot(float64(ev.X-sx), float64(ev.Y-sy)) > float64(EdgeSphereSize)*0.52 {
				if math.Abs(math.Sin(float64(aim))) < 0.45 {
					ctrl.EdgeArcScrubLast = ev.Y
				} else {
					ctrl.EdgeArcScrubLast = ev.X
				}
			}
		case ui.InputPointerMove:
			if ev.Pressure > 0 && ctrl.EdgeArcScrubLast != 0 {
				axisCoord := ev.X
				if math.Abs(math.Sin(float64(aim))) < 0.45 {
					axisCoord = ev.Y
				}
				delta := axisCoord - ctrl.EdgeArcScrubLast
				if ctrl.EdgeArcScrubbing || math.Abs(float64(delta)) > 4 {
					ctrl.EdgeArcScrubLast = axisCoord
					ctrl.ScrubEdgeArc(delta, ts)
					return true
				}
			}
		case ui.InputPointerUp:
			ctrl.EdgeArcScrubLast = 0
			ctrl.EndScrubEdgeArc(ts)
		}
		return false
	})

	isPlasma := th.Name == ThemeModePlasma
	lineR, lineG, lineB := uint8(226), uint8(232), uint8(245)
	if isPlasma {
		lineR, lineG, lineB = 253, 224, 170
	}

	stage.Draw(func(p *ui.Painter, r ui.Rect) {
		if ctrl.StageBackdrop {
			paintBackdropAurora(p, r)
		}
		if bloom <= 0.02 || len(slots) == 0 {
			return
		}
		ox, oy := r.X, r.Y
		cax, cay := ox+ax, oy+ay

		// 1. 1.15px Open Horizon Hairline Arc (fading smoothly to 0 at both wingtips, with subtle dark optical backing for light wallpapers)
		const arcSegs = 28
		var arcPath ui.Path
		for s := 0; s <= arcSegs; s++ {
			u := float32(s)/float32(arcSegs)*2.0 - 1.0
			ang := aim + u*EdgeArcHalfSpan
			px := cax + float32(math.Cos(float64(ang)))*R
			py := cay + float32(math.Sin(float64(ang)))*R
			if s == 0 {
				arcPath.MoveTo(px, py)
			} else {
				arcPath.LineTo(px, py)
			}
		}
		p0x := cax + float32(math.Cos(float64(aim-EdgeArcHalfSpan)))*R
		p0y := cay + float32(math.Sin(float64(aim-EdgeArcHalfSpan)))*R
		p1x := cax + float32(math.Cos(float64(aim+EdgeArcHalfSpan)))*R
		p1y := cay + float32(math.Sin(float64(aim+EdgeArcHalfSpan)))*R
		gradDeg := float32(math.Atan2(float64(p1y-p0y), float64(p1x-p0x))*180.0/math.Pi + 90.0)
		p.StrokePathGradient(&arcPath, 1.85, ui.LinearGradient{
			Angle: gradDeg,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(10, 12, 18, 0), At: 0.00},
				{Color: ui.RGBA(10, 12, 18, 0.14*bloom), At: 0.22},
				{Color: ui.RGBA(10, 12, 18, 0.28*bloom), At: 0.50},
				{Color: ui.RGBA(10, 12, 18, 0.14*bloom), At: 0.78},
				{Color: ui.RGBA(10, 12, 18, 0), At: 1.00},
			},
		})
		midAlpha := (0.46 + 0.14*ctrl.EdgeArcSlideGlow) * bloom
		arcStops := []ui.GradientStop{
			{Color: ui.RGBA(lineR, lineG, lineB, 0), At: 0.00},
			{Color: ui.RGBA(lineR, lineG, lineB, 0.22*bloom), At: 0.20},
			{Color: ui.RGBA(lineR, lineG, lineB, midAlpha), At: 0.50},
			{Color: ui.RGBA(lineR, lineG, lineB, 0.22*bloom), At: 0.80},
			{Color: ui.RGBA(lineR, lineG, lineB, 0), At: 1.00},
		}
		if isPlasma {
			arcStops = []ui.GradientStop{
				{Color: ui.RGBA(167, 139, 250, 0), At: 0.00},
				{Color: ui.RGBA(167, 139, 250, 0.28*bloom), At: 0.20},
				{Color: ui.RGBA(251, 191, 36, (0.56+0.16*ctrl.EdgeArcSlideGlow)*bloom), At: 0.50},
				{Color: ui.RGBA(167, 139, 250, 0.28*bloom), At: 0.80},
				{Color: ui.RGBA(167, 139, 250, 0), At: 1.00},
			}
		}
		p.StrokePathGradient(&arcPath, 1.15, ui.LinearGradient{
			Angle: gradDeg,
			Stops: arcStops,
		})

		// 2. 17 Rotating Leica Vernier Dial Ticks (1:1 synchronized with EdgeArcWheelIdx)
		dropsCnt := float64(len(ctrl.EdgeArcDrops()))
		wheelFrac := wrapArcDelta(math.Round(ctrl.EdgeArcWheelIdx)-ctrl.EdgeArcWheelIdx, dropsCnt)
		subStep := float64(EdgeArcSlotRad) / 3.0
		for m := -8; m <= 8; m++ {
			relA := float64(m)*subStep + wheelFrac*float64(EdgeArcSlotRad)
			if math.Abs(relA) > float64(EdgeArcHalfSpan)*0.92 {
				continue
			}
			ta := float64(aim) + relA
			isMajor := (m % 3) == 0
			fadeT := float32(math.Cos((relA / float64(EdgeArcHalfSpan)) * (math.Pi * 0.5)))
			inner := R - 2.3
			outer := R
			baseA := float32(0.16)
			lw := float32(0.75)
			if isMajor {
				inner = R - 4.2
				outer = R + 1.0
				baseA = 0.34
				lw = 1.0
			}
			al := baseA * fadeT * (0.75 + 0.50*ctrl.EdgeArcSlideGlow) * bloom
			cs, sn := float32(math.Cos(ta)), float32(math.Sin(ta))
			p.Line(cax+cs*inner, cay+sn*inner, cax+cs*outer, cay+sn*outer, lw, ui.RGBA(lineR, lineG, lineB, al))
		}

		// 3. Stationary C-Position Optical Viewfinder Reticle & Sliding Focal Ring
		cs0, sn0 := float32(math.Cos(float64(aim))), float32(math.Sin(float64(aim)))
		retAlpha := (0.38 + 0.42*ctrl.EdgeArcSlideGlow) * bloom
		p.Line(cax+cs0*(R-23.0), cay+sn0*(R-23.0), cax+cs0*(R-19.0), cay+sn0*(R-19.0), 1.35, ui.RGBA(lineR, lineG, lineB, retAlpha))
		if ctrl.EdgeArcSlideGlow > 0.02 {
			zx, zy := cax+cs0*R, cay+sn0*R
			ringRect := ui.Rect{X: zx - 19.5, Y: zy - 19.5, W: 39.0, H: 39.0}
			p.Stroke(ringRect, ui.RGBA(lineR, lineG, lineB, 0.32*ctrl.EdgeArcSlideGlow*bloom), 19.5, 1.0)
		}
	})

	newHotIdx := -1
	var focusedSlot *edgeArcPearlSlot
	var liveArcX, liveArcY float32
	hasLiveArcCur := false
	if ctrl.Callbacks.LiveArcCursor != nil {
		if lx, ly, ok := ctrl.Callbacks.LiveArcCursor(); ok {
			liveArcX, liveArcY = lx, ly
			hasLiveArcCur = true
		}
	}

	stage.Children(func() {
		for i := range slots {
			sl := slots[i]
			if sl.Idx == focusedIdx {
				cp := sl
				focusedSlot = &cp
			}
			pearlSpacePressed := !ctrl.ReducedMotion && ctrl.SpacePressPending && ctrl.SpacePressPinnedDropID == sl.Drop.ID && !ctrl.SpacePressStartedAt.IsZero()
			pearlDiam := sl.Diam
			pearlY := sl.Y
			var pearlPressEase float32
			if pearlSpacePressed {
				u := clamp01F32(float32(now.Sub(ctrl.SpacePressStartedAt).Seconds() / 0.115))
				pearlPressEase = 1 - (1-u)*(1-u)*(1-u)
				pearlDiam = sl.Diam * (1.0 - 0.14*pearlPressEase)
				pearlY += 1.5 * pearlPressEase
			}
			rad := pearlDiam * 0.5
			c.Key("arc-pearl:" + sl.Drop.ID)
			btn := ui.Box(c).
				Absolute().
				Left(sl.X-rad).
				Top(pearlY-rad).
				Size(pearlDiam, pearlDiam).
				Radius(rad).
				Cursor(ui.CursorPointer).
				HandleInput(onArcWheel).
				Label("快捷星珠:" + sl.Drop.Title)

			pearlHovered := btn.Hovered()
			if ctrl.Callbacks.LiveArcCursor != nil {
				if hasLiveArcCur {
					dx := liveArcX - sl.X
					dy := liveArcY - sl.Y
					hitR := rad + 4.0
					pearlHovered = dx*dx+dy*dy <= hitR*hitR
				} else {
					pearlHovered = false
				}
			}
			if pearlHovered {
				newHotIdx = sl.Idx
			}
			if dropped := btn.DroppedFiles(); len(dropped) > 0 {
				ctrl.TriggerCollapsedArcDrop(sl.Drop.ID, dropped, now)
				return
			}

			isFocusedVis := sl.FocusWeight > 0.58 || pearlHovered
			eng := ctrl.ResolvedEngineForDrop(sl.Drop)
			op := sl.Opacity
			btn.Draw(func(p *ui.Painter, r ui.Rect) {
				wingT := clamp01F32(op / max(bloom, 0.01))
				// High-density smoked-obsidian body so wingtip pearls stay rich dark obsidian even over #FFFFFF white web pages!
				bodyAlpha := bloom * (0.90 + 0.08*wingT)
				p.Shadow(r, rad, 0, 5, 12, -1, ui.RGBA(0, 0, 0, (0.22+0.20*wingT)*bloom))
				p.Shadow(r, rad, 0, 1.5, 4, 0, ui.RGBA(0, 0, 0, (0.18+0.14*wingT)*bloom))
				tR := uint8(19 + 9*wingT)
				tG := uint8(21 + 10*wingT)
				tB := uint8(29 + 13*wingT)
				bR := uint8(10 + 3*wingT)
				bG := uint8(11 + 4*wingT)
				bB := uint8(16 + 5*wingT)
				if isPlasma {
					tR = uint8(26 + 9*wingT)
					tG = uint8(22 + 7*wingT)
					tB = uint8(33 + 11*wingT)
				}
				topCol := ui.RGBA(tR, tG, tB, bodyAlpha)
				botCol := ui.RGBA(bR, bG, bB, min(float32(0.98), bodyAlpha+0.02))
				brdCol := ui.RGBA(255, 255, 255, (0.10+0.10*wingT)*bloom)
				if isPlasma {
					brdCol = ui.RGBA(253, 224, 170, (0.14+0.12*wingT)*bloom)
				}
				if isFocusedVis || pearlSpacePressed {
					if isPlasma {
						topCol = ui.RGBA(48, 39, 54, 0.98*bloom)
						botCol = ui.RGBA(21, 17, 28, 0.98*bloom)
						if !pearlSpacePressed {
							p.Shadow(r, rad, 0, 2, 10, 0, ui.RGBA(245, 158, 11, 0.20*bloom))
						}
					} else {
						topCol = ui.RGBA(42, 46, 60, 0.98*bloom)
						botCol = ui.RGBA(19, 22, 31, 0.98*bloom)
						brdCol = ui.RGBA(244, 246, 252, 0.72*bloom)
					}
				} else if eng == "shell" {
					brdCol = ui.RGBA(52, 211, 153, (0.18+0.16*wingT)*bloom)
				}
				p.FillGradient(r, ui.LinearGradient{
					Angle: 180,
					Stops: []ui.GradientStop{
						{Color: topCol, At: 0},
						{Color: botCol, At: 1},
					},
				}, rad)
				outerHair := ui.Rect{X: r.X - 0.3, Y: r.Y - 0.3, W: r.W + 0.6, H: r.H + 0.6}
				p.Stroke(outerHair, ui.RGBA(8, 10, 15, 0.28*bloom), rad+0.3, 0.6)
				if isFocusedVis && isPlasma {
					rInset := ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1.0, H: r.H - 1.0}
					p.StrokePathGradient(roundedRectPath(rInset, max(1, rad-0.5)), 1.1, ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: ui.RGBA(254, 243, 199, 0.88*bloom), At: 0.00},
							{Color: ui.RGBA(251, 191, 36, 0.68*bloom), At: 0.52},
							{Color: ui.RGBA(167, 139, 250, 0.40*bloom), At: 1.00},
						},
					})
				} else {
					p.Stroke(r, brdCol, rad, 1.0)
				}
				icoSz := r.W * 0.48
				icoRect := ui.Rect{X: r.X + (r.W-icoSz)*0.5, Y: r.Y + (r.H-icoSz)*0.5, W: icoSz, H: icoSz}
				paintArcDropIcon(p, icoRect, eng, sl.Drop, op)
				// Subtle obsidian veil on far wingtips so colored brand icons taper harmoniously with the 1:1 cosine curve
				if !isFocusedVis && wingT < 0.88 {
					veil := (0.88 - wingT) * 0.55 * bloom
					p.Fill(r, ui.RGBA(12, 14, 20, veil), rad)
				}
				if pearlSpacePressed {
					out := 6.0*(1-pearlPressEase) - 1.0*pearlPressEase
					ring := ui.Rect{X: r.X - out, Y: r.Y - out, W: r.W + out*2, H: r.H + out*2}
					ringCol := ui.RGBA(226, 232, 248, 0.56*(1-0.25*pearlPressEase))
					if isPlasma {
						ringCol = ui.RGBA(253, 224, 170, 0.64*(1-0.25*pearlPressEase))
					}
					p.Stroke(ring, ringCol, rad+out, 1.15)
				}
				if ctrl.CmdVFX.Kind == "arc-pearl" && ctrl.CmdVFX.DropID == sl.Drop.ID && !ctrl.CmdVFX.StartedAt.IsZero() {
					if age := now.Sub(ctrl.CmdVFX.StartedAt).Seconds(); age >= 0 && age < 0.38 {
						u := float32(age / 0.38)
						ease := 1 - (1-u)*(1-u)*(1-u)
						out := 10.0*(1-ease) - 2.0*ease
						ring := ui.Rect{X: r.X - out, Y: r.Y - out, W: r.W + out*2, H: r.H + out*2}
						ringCol := ui.RGBA(244, 246, 255, (1-u)*0.90)
						if isPlasma {
							ringCol = ui.RGBA(253, 224, 170, (1-u)*0.94)
						}
						p.Stroke(ring, ringCol, rad+out, 1.5*(1-u*0.4))
					}
				}
			})

			if btn.Clicked() {
				ctrl.TriggerCollapsedArcDrop(sl.Drop.ID, nil, now)
				return
			}
		}

		// 5. Single-Focus 1-Line Node Title: strictly hidden while sliding, revealed 75ms after settling!
		if !isSliding && bloom > 0.55 && focusedSlot != nil {
			fs := focusedSlot
			rx := float32(math.Cos(float64(fs.Theta)))
			ry := float32(math.Sin(float64(fs.Theta)))
			dir := "down"
			if math.Abs(float64(rx)) > math.Abs(float64(ry))*1.15 {
				if rx < 0 {
					dir = "left"
				} else {
					dir = "right"
				}
			} else if ry < 0 {
				dir = "up"
			}
			if fs.X > wf-95 {
				dir = "left"
			} else if fs.X < 95 && dir == "left" {
				dir = "right"
			}

			lblBoxW := float32(168.0)
			lblBoxH := float32(24.0)
			var lx, ly float32
			align := ui.Center
			switch dir {
			case "up":
				lx = fs.X - lblBoxW*0.5
				ly = fs.Y - fs.Diam*0.5 - lblBoxH - 4
			case "left":
				lx = fs.X - fs.Diam*0.5 - lblBoxW - 6
				ly = fs.Y - lblBoxH*0.5
				align = ui.End
			case "right":
				lx = fs.X + fs.Diam*0.5 + 6
				ly = fs.Y - lblBoxH*0.5
				align = ui.Start
			default: // "down"
				lx = fs.X - lblBoxW*0.5
				ly = fs.Y + fs.Diam*0.5 + 4
			}
			// Never allow overlay bounds to slice the settled node title near screen edges.
			if lx < 8 {
				lx = 8
			} else if lx+lblBoxW > wf-8 {
				lx = wf - lblBoxW - 8
			}
			if ly < 6 {
				ly = 6
			} else if ly+lblBoxH > hf-6 {
				ly = hf - lblBoxH - 6
			}

			c.Key("arc-settled-title")
			lblRow := ui.Row(c).
				Absolute().
				Left(lx).
				Top(ly).
				Size(lblBoxW, lblBoxH).
				AlignItems(ui.Center).
				Justify(align).
				IgnoreInput(true)
			lblOp := lblRow.Animate("arc-lbl-op", 1.0, 155*time.Millisecond)
			if ctrl.ReducedMotion {
				lblOp = 1.0
			}
			glide := (1.0 - lblOp) * 3.0
			gx, gy := float32(0), float32(0)
			switch dir {
			case "up":
				gy = glide
			case "left":
				gx = glide
			case "right":
				gx = -glide
			default:
				gy = -glide
			}
			titleInk := ui.Hex("#F4F6FB")
			if isPlasma {
				titleInk = ui.Hex("#FEF9EE")
			}
			lblRow.Translate(gx, gy).Opacity(lblOp).Children(func() {
				ui.Text(c, fs.Drop.Title).
					FontSize(11.4).
					FontWeight(630).
					TextColor(titleInk).
					TextShadow(0, 1.0, 4.2, ui.RGBA(0, 0, 0, 0.98)).
					SingleLine()
			})
		}
	})

	// Only mark arc hovered when an actual pearl is hovered (not empty click-through background).
	ctrl.UpdateEdgeArcHover(newHotIdx >= 0 || (stageOver && ctrl.EdgeArcScrubbing), newHotIdx, now)
}
