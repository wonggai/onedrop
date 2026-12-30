package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// Unified V22 Obsidian Optical Instrument Design System Tokens.
// Strictly proportional system UI font (SF Pro + PingFang SC) + SF Mono for code/pure numeric tokens.
const (
	fontTitle    = float32(15.0)
	fontHeading  = float32(13.0)
	fontBody     = float32(12.0)
	fontCaption  = float32(11.0)
	fontMono     = float32(10.5)
	fontCodeMono = "SF Mono, Menlo, monospace"

	radCard    = float32(14.0)
	radControl = float32(9.0)
)

// isPureMonoToken reports whether s consists strictly of ASCII digits, timestamps, versions,
// hashes, paths, or compact verdict codes without any CJK or multi-word natural prose, so SF Mono
// tabular alignment applies cleanly without triggering rough CJK/Latin fallback or wide prose spacing.
func isPureMonoToken(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	hasDigitOrCodePunct := false
	hasLetter := false
	spaces := 0
	for _, r := range s {
		if r > 0x7F {
			switch r {
			case '·', '▾', '✓', '✕', '✗', '→', '—', '…', '×', '⌘', '↵', '⌥':
				hasDigitOrCodePunct = true
				continue
			default:
				return false
			}
		}
		switch {
		case r >= '0' && r <= '9':
			hasDigitOrCodePunct = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			hasLetter = true
		case r == ' ':
			spaces++
			if spaces > 4 {
				return false
			}
		case strings.ContainsRune("/:_-+=.%#~@[]", r):
			hasDigitOrCodePunct = true
		}
	}
	// Multi-word English prose/names without digits or code punctuation (e.g. "TODO List", "Alice Chen")
	// belong in proportional SF Pro, while single code/verdict tokens ("PASS", "FAIL", "Claude" excluded if mixed)
	// or numeric/code tokens ("10:08 · 6/6 ▾", "PASS 2/2", "2026-08-04", "v5") use SF Mono.
	if spaces > 0 && hasLetter && !hasDigitOrCodePunct {
		return false
	}
	return hasDigitOrCodePunct || (spaces == 0 && s == strings.ToUpper(s))
}

// applySmartMono applies SF Mono strictly when text is a pure ASCII/numeric/status token,
// keeping macOS SF Pro + PingFang SC proportional shaping for any Chinese or mixed prose.
func applySmartMono(el ui.Element, text string) ui.Element {
	if isPureMonoToken(text) {
		return el.Font(fontCodeMono)
	}
	return el
}

// paintV22ObsidianCard paints a V22 pod/card surface with optional ambient shadow, subtle vertical
// depth sheen, 1px top specular ridge (inset 0 1px 0 rgba(255,255,255,topRidgeAlpha)), and crisp border.
func paintV22ObsidianCard(p *ui.Painter, r ui.Rect, radius float32, bg, border ui.Color, shadowY, shadowBlur, shadowAlpha, topRidgeAlpha float32) {
	if shadowAlpha > 0 && shadowBlur > 0 {
		p.Shadow(r, radius, 0, shadowY, shadowBlur, 0, ui.RGBA(0, 0, 0, shadowAlpha))
	}
	p.Fill(r, bg, radius)
	if topRidgeAlpha > 0 && r.W > 4 && r.H > 4 {
		inner := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
		p.Clip(inner, max(1, radius-1), func() {
			p.FillGradient(ui.Rect{X: inner.X, Y: inner.Y, W: inner.W, H: min(14, inner.H*0.25)}, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(255, 255, 255, topRidgeAlpha), At: 0},
					{Color: ui.RGBA(255, 255, 255, 0), At: 1},
				},
			}, 0)
		})
	}
	p.Stroke(r, border, radius, 1.0)
}

var (
	colTextPrimary   = ui.Hex("#F4F4F5")
	colTextSecondary = ui.Hex("#D6D8E2")
	colTextMuted     = ui.Hex("#8B8D98")
	colInkDark       = ui.Hex("#090A0D")

	colTraceIdle    = ui.RGBA(255, 255, 255, 0.14)
	colTraceMatch   = ui.Hex("#38BDF8") // Electric ice-blue preview / drop highlight
	colTraceRun     = ui.Hex("#F59E0B") // Warm amber live current
	colTraceWait    = ui.RGBA(245, 184, 72, 0.58)
	colTracePass    = ui.Hex("#34D399") // Emerald completed guide
	colTraceFail    = ui.Hex("#FB7185") // Rose alert / broken circuit
	colTraceBlocked = ui.RGBA(139, 141, 152, 0.42)

	colChipBg       = ui.Hex("#131419")
	colChipBorder   = ui.RGBA(255, 255, 255, 0.085)
	colPanelInsetBg = ui.Hex("#0C0D11")
	colCtrlBg       = ui.RGBA(255, 255, 255, 0.045)
	colCtrlBorder   = ui.RGBA(255, 255, 255, 0.10)
	colSelectBg     = ui.Hex("#F4F4F5")
	colInputBg      = ui.Hex("#0A0B0F")
)

type glassVessel struct {
	Style       glass.Style
	Clarity     float32
	Tint        ui.Color
	FallbackTop ui.Color
	FallbackBot ui.Color
	RimAlpha    float32
	NativeStyle int
	NativeTint  ui.Color
	Shadow      bool
}

var (
	boardGlassVessel = glassVessel{
		Style:       glass.Regular,
		Clarity:     0.38,
		Tint:        ui.RGBA(11, 12, 16, 0.88),
		FallbackTop: ui.Hex("#14151A"),
		FallbackBot: ui.Hex("#0B0C10"),
		RimAlpha:    0.68,
		NativeStyle: 0,
		NativeTint:  ui.RGBA(11, 12, 16, 0.88),
		Shadow:      true,
	}
	stickyGlassVessel = glassVessel{
		Style:       glass.Regular,
		Clarity:     0.40,
		Tint:        ui.RGBA(14, 15, 20, 0.88),
		FallbackTop: ui.Hex("#14151A"),
		FallbackBot: ui.Hex("#0B0C10"),
		RimAlpha:    0.72,
		NativeStyle: 0,
		NativeTint:  ui.RGBA(14, 15, 20, 0.86),
		Shadow:      true,
	}
	edgeGlassVessel = glassVessel{
		Style:       glass.Regular,
		Clarity:     0.36,
		Tint:        ui.RGBA(14, 15, 18, 0.92),
		FallbackTop: ui.Hex("#111216"),
		FallbackBot: ui.Hex("#090A0D"),
		RimAlpha:    0.76,
		NativeStyle: 0,
		NativeTint:  ui.RGBA(14, 15, 18, 0.90),
		Shadow:      true,
	}
)

type liquidGlassMaterial struct {
	vessel      glassVessel
	hasBackdrop bool
}

func (m liquidGlassMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	rad := max(radii[0], max(radii[1], max(radii[2], radii[3])))
	if p.Preferences().ReduceTransparency {
		p.Fill(box, ui.Hex("#0B0C10"), rad)
		p.Stroke(box, ui.RGBA(255, 255, 255, 0.14), rad, 1.0)
		return
	}
	paintGlassSurface(p, box, rad, m.vessel, m.hasBackdrop)
}

func paintGlassSurface(p *ui.Painter, r ui.Rect, radius float32, v glassVessel, hasBackdrop bool) {
	if v.Shadow {
		p.Shadow(r, radius, 0, 14, 28, 0, ui.RGBA(0, 0, 0, 0.42))
		p.Shadow(r, radius, 0, 3, 8, 0, ui.RGBA(0, 0, 0, 0.24))
	}
	if hasBackdrop && !raceDetectorEnabled {
		glass.Paint(p, r, radius, glass.Glass{
			Style:   v.Style,
			Clarity: v.Clarity,
			Tint:    v.Tint,
		})
	} else {
		p.FillGradient(r, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: v.FallbackTop, At: 0},
				{Color: v.FallbackBot, At: 1},
			},
		}, radius)
	}
	paintGlassRim(p, r, radius, v.RimAlpha)
}

func paintGlassRim(p *ui.Painter, r ui.Rect, rad, alpha float32) {
	p.Stroke(r, ui.RGBA(255, 255, 255, 0.13*alpha), rad, 1.0)
	inner := ui.Rect{X: r.X + 0.8, Y: r.Y + 0.8, W: r.W - 1.6, H: r.H - 1.6}
	p.Clip(inner, max(1, rad-0.8), func() {
		p.FillGradient(ui.Rect{X: inner.X, Y: inner.Y, W: inner.W, H: min(inner.H*0.24, 20)}, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 255, 255, 0.09*alpha), At: 0},
				{Color: ui.RGBA(255, 255, 255, 0), At: 1},
			},
		}, 0)
	})
}

// paintBackdropAurora renders a dark V21 obsidian/alpine ambiance backdrop strictly for headless
// preview/PNG verification renders so Liquid Glass refraction is visible in tests.
func paintBackdropAurora(p *ui.Painter, r ui.Rect) {
	p.FillGradient(r, ui.LinearGradient{
		Angle: 158,
		Stops: []ui.GradientStop{
			{Color: ui.Hex("#090A0D"), At: 0},
			{Color: ui.Hex("#12141C"), At: 0.50},
			{Color: ui.Hex("#08090C"), At: 1},
		},
	}, 16)
	p.Clip(r, 16, func() {
		p.FillRadialGradient(ui.Rect{X: r.X - 110, Y: r.Y - 110, W: 440, H: 360}, ui.RadialGradient{
			Center: ui.Point{X: 0.44, Y: 0.44},
			Radius: 210,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(148, 163, 184, 0.18), At: 0},
				{Color: ui.RGBA(148, 163, 184, 0), At: 1},
			},
		}, 0)
		p.FillRadialGradient(ui.Rect{X: r.X + r.W - 260, Y: r.Y + r.H - 220, W: 360, H: 300}, ui.RadialGradient{
			Center: ui.Point{X: 0.55, Y: 0.55},
			Radius: 170,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(99, 102, 241, 0.16), At: 0},
				{Color: ui.RGBA(99, 102, 241, 0), At: 1},
			},
		}, 0)
	})
}

func transparentDarkTheme() *ui.Theme {
	th := ui.DarkTheme()
	th.Background = ui.Transparent
	th.Surface = ui.Transparent
	// MyGo's Tooltip falls back to (Text, Background) when Inverse/InverseText are unset.
	// Set explicit crisp V21 obsidian tooltip card colors.
	th.Inverse = ui.Hex("#111217")
	th.InverseText = ui.Hex("#f4f4f5")
	th.TooltipDelay = 360 * time.Millisecond
	return th
}

func fileDragData(path string) transfer.Data {
	if d, err := transfer.FileData(path); err == nil {
		return d
	}
	return transfer.TextData(path)
}

// =====================================================================
// V21 Optical Craft Precomputed Geometry & Painters
// =====================================================================

// OrbSpeedMul sets the approved 0.80x global cadence multiplier for Thinking/Acting Rubik dot-sphere motion.
const OrbSpeedMul = 0.80

type orbLatticePoint struct {
	x, y, z float64
}

type orbProjDot struct {
	sx, sy float32
	z3     float64
	boost  float32
}

type orbRubikMove struct {
	axis  uint8 // 0=X, 1=Y, 2=Z
	layer int8  // -1, 0, +1
	dir   int8  // -1 or +1 (±90°)
}

type bhVortexStreak struct {
	ang0, phase, spd, segLen, w float32
}

var (
	orbLatticeSmall []orbLatticePoint
	orbLatticeMed   []orbLatticePoint
	orbLatticeLarge []orbLatticePoint
	orbStaticSmall  []orbProjDot
	orbStaticMed    []orbProjDot
	orbStaticLarge  []orbProjDot
	vortexStreaks   [96]bhVortexStreak

	orbRubikCycles = [4][4]orbRubikMove{
		{{1, 1, 1}, {0, -1, -1}, {2, 1, 1}, {1, -1, -1}},
		{{0, 1, -1}, {1, 0, 1}, {2, -1, -1}, {0, -1, 1}},
		{{2, 1, 1}, {1, -1, 1}, {0, 0, -1}, {2, -1, 1}},
		{{1, -1, -1}, {2, 0, 1}, {0, 1, 1}, {1, 1, -1}},
	}
)

func buildOrbLatLonLattice(latRings, lonMax int) []orbLatticePoint {
	pts := make([]orbLatticePoint, 0, latRings*lonMax)
	for i := 0; i < latRings; i++ {
		v := (float64(i) + 0.5) / float64(latRings)
		phi := v * math.Pi
		y := math.Cos(phi)
		sinPhi := math.Sin(phi)
		ringCnt := int(math.Round(float64(lonMax) * sinPhi))
		if ringCnt < 1 {
			ringCnt = 1
		}
		twist := 0.0
		if i%2 == 1 {
			twist = math.Pi / float64(ringCnt)
		}
		for j := 0; j < ringCnt; j++ {
			th := (float64(j)/float64(ringCnt))*2.0*math.Pi + twist
			pts = append(pts, orbLatticePoint{
				x: sinPhi * math.Cos(th),
				y: y,
				z: sinPhi * math.Sin(th),
			})
		}
	}
	return pts
}

func buildStaticOrbProjection(lattice []orbLatticePoint) []orbProjDot {
	const (
		yaw   = 0.36
		pitch = 0.28
	)
	cyR, syR := math.Cos(yaw), math.Sin(yaw)
	cxR, sxR := math.Cos(pitch), math.Sin(pitch)
	out := make([]orbProjDot, len(lattice))
	for i, pt := range lattice {
		x1 := pt.x*cyR - pt.z*syR
		z1 := pt.x*syR + pt.z*cyR
		y2 := pt.y*cxR - z1*sxR
		z2 := pt.y*sxR + z1*cxR
		persp := 1.0 / (2.85 - z2*0.72)
		out[i] = orbProjDot{
			sx: float32(x1 * persp * 2.72),
			sy: float32(y2 * persp * 2.72),
			z3: z2,
		}
	}
	for i := 1; i < len(out); i++ {
		cur := out[i]
		j := i - 1
		for j >= 0 && out[j].z3 > cur.z3 {
			out[j+1] = out[j]
			j--
		}
		out[j+1] = cur
	}
	return out
}

func init() {
	orbLatticeSmall = buildOrbLatLonLattice(7, 12)
	orbLatticeMed = buildOrbLatLonLattice(9, 15)
	orbLatticeLarge = buildOrbLatLonLattice(11, 18)
	orbStaticSmall = buildStaticOrbProjection(orbLatticeSmall)
	orbStaticMed = buildStaticOrbProjection(orbLatticeMed)
	orbStaticLarge = buildStaticOrbProjection(orbLatticeLarge)
	for i := 0; i < len(vortexStreaks); i++ {
		vortexStreaks[i] = bhVortexStreak{
			ang0:   float32(math.Mod(float64(i)*2.39996, math.Pi*2.0)),
			phase:  float32(math.Mod(float64(i)*0.37, 1.0)),
			spd:    0.22 + float32(i%7)*0.042,
			segLen: 0.20 + float32(i%5)*0.065,
			w:      0.65 + float32(i%3)*0.42,
		}
	}
}

func clamp01F32(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func smoothstep01F32(edge0, edge1, x float32) float32 {
	if edge1 <= edge0 {
		return 0
	}
	k := clamp01F32((x - edge0) / (edge1 - edge0))
	return k * k * (3 - 2*k)
}

func roundedRectPath(r ui.Rect, rad float32) *ui.Path {
	p := &ui.Path{}
	if r.W <= 0 || r.H <= 0 {
		return p
	}
	rad = min(rad, min(r.W, r.H)*0.5)
	if rad <= 0.1 {
		p.MoveTo(r.X, r.Y)
		p.LineTo(r.X+r.W, r.Y)
		p.LineTo(r.X+r.W, r.Y+r.H)
		p.LineTo(r.X, r.Y+r.H)
		p.Close()
		return p
	}
	k := rad * 0.55228475
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	p.MoveTo(x0+rad, y0)
	p.LineTo(x1-rad, y0)
	p.CubeTo(x1-rad+k, y0, x1, y0+rad-k, x1, y0+rad)
	p.LineTo(x1, y1-rad)
	p.CubeTo(x1, y1-rad+k, x1-rad+k, y1, x1-rad, y1)
	p.LineTo(x0+rad, y1)
	p.CubeTo(x0+rad-k, y1, x0, y1-rad+k, x0, y1-rad)
	p.LineTo(x0, y0+rad)
	p.CubeTo(x0, y0+rad-k, x0+rad-k, y0, x0+rad, y0)
	p.Close()
	return p
}

func ellipsePath(cx, cy, rx, ry float32) *ui.Path {
	p := &ui.Path{}
	kx := rx * 0.55228475
	ky := ry * 0.55228475
	p.MoveTo(cx, cy-ry)
	p.CubeTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	p.CubeTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	p.CubeTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	p.CubeTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	p.Close()
	return p
}

// renderMetalWordmark renders the V21 OneDrop brushed liquid-chrome wordmark:
// "One" in matte gunmetal (#7C808D, weight 500) + "Drop" in brushed chrome (#D8DCE6)
// with a subtle specular highlight shifted by ptrXNorm [0..1] in a tight single-line run.
func renderMetalWordmark(c *ui.Context, fontSize, ptrXNorm float32) {
	renderMetalWordmarkThemed(c, fontSize, ptrXNorm, false)
}

func renderMetalWordmarkThemed(c *ui.Context, fontSize, ptrXNorm float32, plasma bool) {
	px := clamp01F32(ptrXNorm)
	chromeAt := func(pos float32) ui.Color {
		dist := float32(math.Abs(float64(pos - px)))
		spec := max(float32(0), 1.0-dist*1.85)
		if plasma {
			// Plasma champagne-gold brushed chrome: #D4C4A2 -> #E6DEC8 -> specular peak #FFFFFF
			r := uint8(216 + spec*39)
			g := uint8(202 + spec*53)
			b := uint8(170 + spec*85)
			return ui.RGB(r, g, b)
		}
		// Base brushed chrome #BFC5D2 -> mid #D8DCE6 -> specular peak #FFFFFF
		r := uint8(194 + spec*61)
		g := uint8(199 + spec*56)
		b := uint8(210 + spec*45)
		return ui.RGB(r, g, b)
	}
	pinCol := ui.Hex("#7C808D")
	if plasma {
		pinCol = ui.Hex("#9690A0")
	}
	ui.RichText(c,
		ui.Span{Text: "One", Size: fontSize, Weight: 500, Color: pinCol},
		ui.Span{Text: "D", Size: fontSize, Weight: 660, Color: chromeAt(0.08)},
		ui.Span{Text: "r", Size: fontSize, Weight: 660, Color: chromeAt(0.38)},
		ui.Span{Text: "o", Size: fontSize, Weight: 660, Color: chromeAt(0.68)},
		ui.Span{Text: "p", Size: fontSize, Weight: 660, Color: chromeAt(0.94)},
	).
		FontSize(fontSize).
		LetterSpacing(-0.025 * fontSize).
		SingleLine().
		Shrink(0)
}

// animSeconds maps wall time into a cyclic [0, 3600) second window before casting
// to float32. Casting Unix epoch seconds (~1.8e9) directly to float32 loses the
// low 7 bits, quantizing time into 128-second steps and freezing every animation.
func animSeconds(now time.Time) float32 {
	if now.IsZero() {
		return 0
	}
	const period = int64(time.Hour)
	ns := now.UnixNano() % period
	if ns < 0 {
		ns += period
	}
	return float32(float64(ns) / 1e9)
}

func orbInRubikLayer(coord float64, layer int8) bool {
	switch layer {
	case -1:
		return coord < -0.33
	case 1:
		return coord > 0.33
	default:
		return coord >= -0.33 && coord <= 0.33
	}
}

func orbApplyRubikRot(x, y, z float64, mv orbRubikMove, ang float64) (float64, float64, float64) {
	var coord float64
	switch mv.axis {
	case 0:
		coord = x
	case 1:
		coord = y
	default:
		coord = z
	}
	if !orbInRubikLayer(coord, mv.layer) {
		return x, y, z
	}
	c, s := math.Cos(ang), math.Sin(ang)
	switch mv.axis {
	case 0:
		return x, y*c - z*s, y*s + z*c
	case 1:
		return x*c + z*s, y, -x*s + z*c
	default:
		return x*c - y*s, x*s + y*c, z
	}
}

// paintSolvingOrb paints the libraries.dev/orbs (thinking-orbs state="solving") crisp 2D stipple dot-sphere:
//   - Idle / Hover (active == false): 100% still solved lat-lon dot lattice (zero self-spin, zero Rubik twists).
//   - Thinking / Acting (active == true): 3-axis 90° Rubik-slice twist & exact reverse untwist at 0.80x cadence.
func paintSolvingOrb(p *ui.Painter, cx, cy, size, phase float32, active bool, th ThemeTokens) {
	paintSolvingOrbInteractive(p, cx, cy, size, phase, active, false, 0, 0, th)
}

// paintSolvingOrbInteractive extends paintSolvingOrb with 3D pointer gaze parallax and radial white-dot parting.
func paintSolvingOrbInteractive(p *ui.Painter, cx, cy, size, phase float32, active, hasPtr bool, ptrX, ptrY float32, th ThemeTokens) {
	if p == nil || size < 4 {
		return
	}
	lattice := orbLatticeMed
	staticProj := orbStaticMed
	baseDotR := float32(0.66)
	switch {
	case size <= 23:
		lattice = orbLatticeSmall
		staticProj = orbStaticSmall
		baseDotR = 0.56
	case size > 36:
		lattice = orbLatticeLarge
		staticProj = orbStaticLarge
		baseDotR = 0.84
	}
	R := size * 0.435

	dR, dG, dB := uint8(245), uint8(247), uint8(252)
	if th.Name == ThemeModePlasma {
		dR, dG, dB = 252, 240, 222
	}

	// Zero-trig, zero-sort fast path for idle & dragging solved dot-sphere.
	if !active && !hasPtr {
		var dotPath ui.Path
		for _, d := range staticProj {
			dep := clamp01F32(float32((d.z3 + 1.0) * 0.5))
			al := min(float32(1.0), 0.11+dep*dep*0.84)
			rad := baseDotR * (0.68 + dep*0.44)
			rCol, gCol, bCol := dR, dG, dB
			if dep > 0.78 {
				rCol, gCol, bCol = 255, 255, 255
			}
			p.FillPath(dotPath.Reset().Circle(cx+d.sx*R, cy+d.sy*R, rad), ui.RGBA(rCol, gCol, bCol, al))
		}
		return
	}

	// Camera pose: calm solved rest orientation + interactive 3D pointer gaze parallax.
	yaw := 0.36
	pitch := 0.28
	if hasPtr {
		span := max(size*1.15, 28.0)
		nx := math.Max(-1.0, math.Min(1.0, float64(ptrX-cx)/float64(span)))
		ny := math.Max(-1.0, math.Min(1.0, float64(ptrY-cy)/float64(span)))
		yaw += nx * 0.34
		pitch -= ny * 0.30
	}

	var activeMoves [8]orbRubikMove
	curStep := -1
	curAng := 0.0
	if active {
		const cycleBeats = 8.32
		moveClock := math.Max(0, float64(phase)*2.64)
		cycleIdx := int(math.Floor(moveClock/cycleBeats)) % len(orbRubikCycles)
		fwd := orbRubikCycles[cycleIdx]
		for k := 0; k < 4; k++ {
			activeMoves[k] = fwd[k]
			inv := fwd[3-k]
			inv.dir = -inv.dir
			activeMoves[4+k] = inv
		}
		beat := moveClock - math.Floor(moveClock/cycleBeats)*cycleBeats
		if beat < 8.0 {
			curStep = int(math.Floor(beat))
			u := beat - float64(curStep)
			eased := u * u * u * (u*(u*6.0-15.0) + 10.0)
			curAng = eased * (math.Pi * 0.5) * float64(activeMoves[curStep].dir)
		}
		// Subtle viewing rock ONLY while actively solving so all 3 orthogonal slice planes read clearly.
		yaw += math.Sin(float64(phase)*0.55) * 0.16
		pitch += math.Cos(float64(phase)*0.42) * 0.10
	}

	cyR, syR := math.Cos(yaw), math.Sin(yaw)
	cxR, sxR := math.Cos(pitch), math.Sin(pitch)

	var projBuf [200]orbProjDot
	cnt := min(len(lattice), len(projBuf))
	influenceR := max(size*0.68, 16.0)
	maxPush := size * 0.068

	for i := 0; i < cnt; i++ {
		pt := lattice[i]
		x, y, z := pt.x, pt.y, pt.z
		if active && curStep >= 0 {
			for k := 0; k < curStep; k++ {
				mv := activeMoves[k]
				x, y, z = orbApplyRubikRot(x, y, z, mv, (math.Pi*0.5)*float64(mv.dir))
			}
			x, y, z = orbApplyRubikRot(x, y, z, activeMoves[curStep], curAng)
		}

		x1 := x*cyR - z*syR
		z1 := x*syR + z*cyR
		y2 := y*cxR - z1*sxR
		z2 := y*sxR + z1*cxR
		persp := 1.0 / (2.85 - z2*0.72)
		sx := cx + float32(x1*persp)*R*2.72
		sy := cy + float32(y2*persp)*R*2.72

		var boost float32
		if hasPtr && z2 > -0.15 {
			dx := sx - ptrX
			dy := sy - ptrY
			dist := float32(math.Hypot(float64(dx), float64(dy)))
			if dist < influenceR {
				u := 1.0 - dist/influenceR
				prox := u * u * (3.0 - 2.0*u)
				frontWeight := clamp01F32(float32((z2 + 0.15) / 1.15))
				boost = prox * frontWeight
				if dist > 0.35 {
					push := boost * maxPush
					sx += (dx / dist) * push
					sy += (dy / dist) * push
				}
			}
		}

		projBuf[i] = orbProjDot{sx: sx, sy: sy, z3: z2, boost: boost}
	}

	// Sort back-to-front on the stack without heap allocation.
	for i := 1; i < cnt; i++ {
		cur := projBuf[i]
		j := i - 1
		for j >= 0 && projBuf[j].z3 > cur.z3 {
			projBuf[j+1] = projBuf[j]
			j--
		}
		projBuf[j+1] = cur
	}

	var dotPath ui.Path
	for i := 0; i < cnt; i++ {
		d := projBuf[i]
		dep := clamp01F32(float32((d.z3 + 1.0) * 0.5))
		// Crisp high-contrast front/back hemisphere separation (zero blur fog, pure sharp stipple dots).
		al := 0.11 + dep*dep*0.84 + d.boost*0.32
		if al > 1.0 {
			al = 1.0
		}
		rad := baseDotR * (0.68 + dep*0.44 + d.boost*0.24)
		rCol, gCol, bCol := dR, dG, dB
		if d.boost > 0.12 || dep > 0.78 {
			rCol, gCol, bCol = 255, 255, 255
		}
		p.FillPath(dotPath.Reset().Circle(d.sx, d.sy, rad), ui.RGBA(rCol, gCol, bCol, al))
	}
}

// paintRunningGlowBorder renders the calm V21 Rotate · Large · Glow running rim
// (soft inward radial mist + crisp 1.4px conic gradient edge capped at th.GlowEdgeMax, zero outer glare).
func paintRunningGlowBorder(p *ui.Painter, r ui.Rect, radius, tSec float32, th ThemeTokens) {
	if p == nil || r.W < 4 || r.H < 4 {
		return
	}
	rad := min(radius, min(r.W, r.H)*0.5)
	angRad := float64(tSec) * 0.62
	conicDeg := float32(math.Mod(angRad*180.0/math.Pi+90.0, 360.0))
	if conicDeg < 0 {
		conicDeg += 360
	}

	p.Clip(r, rad, func() {
		mistAng := angRad + 2.45
		lxFrac := float32(0.5 + math.Cos(mistAng)*0.44)
		lyFrac := float32(0.5 + math.Sin(mistAng)*0.44)
		mistR := max(r.W, r.H) * 0.45
		p.FillRadialGradient(r, ui.RadialGradient{
			Center: ui.Point{X: lxFrac, Y: lyFrac},
			Radius: mistR,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(th.GlowMistR, th.GlowMistG, th.GlowMistB, th.GlowMistMax), At: 0},
				{Color: ui.RGBA(th.GlowMistR, th.GlowMistG, th.GlowMistB, th.GlowMistMax*0.38), At: 0.48},
				{Color: ui.RGBA(0, 0, 0, 0), At: 1},
			},
		}, rad)

		edgeMax := th.GlowEdgeMax
		rInset := ui.Rect{X: r.X + 0.7, Y: r.Y + 0.7, W: r.W - 1.4, H: r.H - 1.4}
		borderPath := roundedRectPath(rInset, max(1, rad-0.7))
		p.StrokePathConicGradient(borderPath, 1.4, ui.ConicGradient{
			Center: ui.Point{X: 0.5, Y: 0.5},
			Angle:  conicDeg,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 255, 255, 0.02), At: 0.00},
				{Color: ui.RGBA(th.GlowMistR, th.GlowMistG, th.GlowMistB, edgeMax*0.44), At: 0.20},
				{Color: ui.RGBA(th.GlowEdgeR, th.GlowEdgeG, th.GlowEdgeB, edgeMax*0.85), At: 0.35},
				{Color: ui.RGBA(255, 255, 255, edgeMax), At: 0.45},
				{Color: ui.RGBA(th.GlowMistR, th.GlowMistG, th.GlowMistB, edgeMax*0.44), At: 0.60},
				{Color: ui.RGBA(255, 255, 255, 0.02), At: 0.80},
				{Color: ui.RGBA(255, 255, 255, 0.02), At: 1.00},
			},
		})
	})
}

// paintMetalCoreRing renders the Central Drop Core's inner Voice/Accretion rings,
// stepwise trapped luminous satellite pips, and outer cursor-tracking brushed liquid-chrome ring.
func paintMetalCoreRing(p *ui.Painter, cx, cy, coreDiam, angRad, distNorm, tSec, bhT, bhVortexClock, swallowedFloat, gulpImpulse float32, th ThemeTokens) {
	if p == nil || coreDiam < 16 {
		return
	}
	R0 := coreDiam * 0.445
	bhEngaged := bhT >= 0.01
	loopCount := 2
	spinTime := tSec
	if bhEngaged {
		loopCount = 3
		spinTime = bhVortexClock
	}

	for k := 0; k < loopCount; k++ {
		speed := 0.52
		if k%2 != 0 {
			speed = -0.38
		}
		rotDeg := float32((float64(spinTime)*speed + float64(k)*1.05) * 180.0 / math.Pi)
		ringR := R0 - 4 - float32(k)*3.5
		if ringR <= 3 {
			continue
		}
		yScale := float32(1.0)
		if bhEngaged {
			yScale = 0.86 + float32(k)*0.05
		}
		var col ui.Color
		switch k {
		case 0:
			col = ui.RGBA(th.VortexR, th.VortexG, th.VortexB, 0.34)
		case 1:
			col = ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, 0.24)
		default:
			if th.Name == ThemeModePlasma {
				col = ui.RGBA(52, 211, 153, 0.16)
			} else {
				col = ui.RGBA(255, 255, 255, 0.13)
			}
		}
		lw := float32(1.0)
		if bhEngaged {
			lw = 1.15
		}
		ep := ellipsePath(cx, cy, ringR, ringR*yScale)
		p.Transform(ui.Rotation(rotDeg), cx, cy, func() {
			p.StrokePath(ep, lw, col)
		})
	}

	pipCount := int(math.Round(float64(swallowedFloat)))
	if pipCount > 8 {
		pipCount = 8
	}
	if pipCount > 0 {
		satR := R0 - 8
		for i := 0; i < pipCount; i++ {
			sa := float64(bhVortexClock)*0.95 + float64(i)*math.Pi*2.0/8.0
			sx := cx + float32(math.Cos(sa))*satR
			sy := cy + float32(math.Sin(sa))*satR
			pipCol := ui.RGBA(th.VortexR, th.VortexG, th.VortexB, 0.90)
			if th.Name == ThemeModePlasma && i%2 != 0 {
				pipCol = ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, 0.84)
			}
			p.Fill(ui.Rect{X: sx - 1.55, Y: sy - 1.55, W: 3.1, H: 3.1}, pipCol, 1.55)
		}
	}

	outerR := R0 + 3.5
	outerPath := (&ui.Path{}).Circle(cx, cy, outerR)
	conicDeg := float32(math.Mod((float64(angRad)-0.6)*180.0/math.Pi+90.0, 360.0))
	if conicDeg < 0 {
		conicDeg += 360
	}
	swallowFrac := clamp01F32(swallowedFloat / 8.0)
	lineW := 2.6 + swallowFrac*0.75 + gulpImpulse*0.8 + distNorm*0.45

	var stops []ui.GradientStop
	if th.Name == ThemeModePlasma {
		stops = []ui.GradientStop{
			{Color: ui.RGBA(66, 62, 82, 0.36), At: 0.00},
			{Color: ui.RGBA(255, 248, 232, 0.96), At: 0.11},
			{Color: ui.RGBA(251, 191, 36, 0.66), At: 0.20},
			{Color: ui.RGBA(196, 181, 253, 0.62), At: 0.60},
			{Color: ui.RGBA(66, 62, 82, 0.36), At: 1.00},
		}
	} else {
		stops = []ui.GradientStop{
			{Color: ui.RGBA(62, 65, 76, 0.34), At: 0.00},
			{Color: ui.RGBA(255, 255, 255, 0.96), At: 0.11},
			{Color: ui.RGBA(182, 188, 204, 0.48), At: 0.20},
			{Color: ui.RGBA(232, 236, 245, 0.68), At: 0.62},
			{Color: ui.RGBA(62, 65, 76, 0.34), At: 1.00},
		}
	}
	p.StrokePathConicGradient(outerPath, lineW, ui.ConicGradient{
		Center: ui.Point{X: 0.5, Y: 0.5},
		Angle:  conicDeg,
		Stops:  stops,
	})

	// Tangential diamond-ring anamorphic flare tracking pointer azimuth (#50)
	fx := cx + float32(math.Cos(float64(angRad)))*outerR
	fy := cy + float32(math.Sin(float64(angRad)))*outerR
	midFlare := ui.RGBA(226, 232, 250, 0.40)
	if th.Name == ThemeModePlasma {
		midFlare = ui.RGBA(253, 224, 170, 0.45)
	}
	const flareR = 18
	p.FillRadialGradient(ui.Rect{X: fx - flareR, Y: fy - flareR, W: flareR * 2, H: flareR * 2}, ui.RadialGradient{
		Center: ui.Point{X: 0.5, Y: 0.5},
		Radius: flareR,
		Stops: []ui.GradientStop{
			{Color: ui.RGBA(255, 255, 255, 0.95), At: 0},
			{Color: midFlare, At: 0.32},
			{Color: ui.RGBA(0, 0, 0, 0), At: 1},
		},
	}, flareR)
	rotDeg := float32(float64(angRad)*180.0/math.Pi + 90.0)
	p.Transform(ui.Rotation(rotDeg), fx, fy, func() {
		p.FillGradient(ui.Rect{X: fx - 26, Y: fy - 0.7, W: 52, H: 1.4}, ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 255, 255, 0), At: 0},
				{Color: ui.RGBA(255, 255, 255, 0.88), At: 0.5},
				{Color: ui.RGBA(255, 255, 255, 0), At: 1},
			},
		}, 0.7)
	})
}

// paintBlackHoleVortexLayer renders V21's tilted relativistic Doppler accretion disk,
// 96 reversible swirling dust streaks, per-node tractor tethers & tidal ribbons,
// photon-ring crossing flares, gravitational lensing halo, and Reset radar pulse rings.
func paintBlackHoleVortexLayer(p *ui.Painter, bounds ui.Rect, tSec, bhT, bhVortexClock, bhVortexStrength, swallowedFloat, coreR float32, liveNodes map[string]BHNodeFrame, layouts map[string]ui.Rect, flares []BHFlare, resetWaveStart, now time.Time, th ThemeTokens) {
	if p == nil {
		return
	}
	_ = tSec
	_ = layouts
	cx := bounds.X + 463
	cy := bounds.Y + 234

	if bhVortexStrength > 0.012 {
		moveFrac := clamp01F32((bhVortexStrength - 0.48) / 0.52)

		// 1a. Tilted -10 deg NASA SVS 13326 / Dimas relativistic Doppler accretion ellipses
		diskAlpha := smoothstep01F32(0.0, 0.22, bhT) * bhVortexStrength
		if diskAlpha > 0.01 {
			p.Transform(ui.Rotation(-10.3), cx, cy, func() {
				for ring := 0; ring < 3; ring++ {
					rx := coreR + 28 + float32(ring)*22
					ry := rx * 0.27
					aHi := (0.34 - float32(ring)*0.09) * diskAlpha
					aLo := max(float32(0.01), (0.09-float32(ring)*0.025)*diskAlpha)
					lw := float32(0.8)
					if ring == 0 {
						lw = 2.2
					} else if ring == 1 {
						lw = 1.25
					}
					p.StrokePathGradient(ellipsePath(cx, cy, rx, ry), lw, ui.LinearGradient{
						Angle: 90,
						Stops: []ui.GradientStop{
							{Color: ui.RGBA(th.VortexR, th.VortexG, th.VortexB, aHi), At: 0.0},
							{Color: ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, aHi*0.55), At: 0.5},
							{Color: ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, aLo), At: 1.0},
						},
					})
				}
			})
		}

		// 1b. 96 reversible elliptical accretion dust streaks (inward on forward, outward on rewind)
		for _, st := range vortexStreaks {
			rawProg := math.Mod(float64(st.phase)+float64(bhVortexClock)*float64(st.spd), 1.0)
			if rawProg < 0 {
				rawProg += 1.0
			}
			rEaseS := float32(math.Pow(rawProg, 1.32))
			r := 246*(1-rEaseS) + (coreR-4)*rEaseS
			aspHead := 1.0 + 0.60*(1-rEaseS)
			rTail := min(float32(262), r+22+(1-float32(rawProg))*22)
			aspTail := 1.0 + 0.60*clamp01F32((rTail-coreR)/162)

			angHead := float64(st.ang0) + rawProg*3.5 + float64(bhVortexClock)*(0.28+float64(1-r/260)*0.82)
			angTail := angHead - float64(st.segLen)*(0.72+float64(1-r/260)*1.20)

			x0 := cx + float32(math.Cos(angTail))*rTail*aspTail
			y0 := cy + float32(math.Sin(angTail))*rTail
			x1 := cx + float32(math.Cos(angHead))*r*aspHead
			y1 := cy + float32(math.Sin(angHead))*r

			midA := (angTail + angHead) * 0.5
			midR := (rTail + r) * 0.5
			midAsp := (aspTail + aspHead) * 0.5
			cxm := cx + float32(math.Cos(midA))*midR*midAsp
			cym := cy + float32(math.Sin(midA))*midR

			fade := float32(math.Sin(rawProg*math.Pi)) * bhVortexStrength
			if fade <= 0.01 {
				continue
			}
			sp := &ui.Path{}
			sp.MoveTo(x0, y0)
			sp.QuadTo(cxm, cym, x1, y1)
			sp.Cap(ui.RoundCap)

			gradAngle := float32(math.Atan2(float64(y1-y0), float64(x1-x0))*180.0/math.Pi + 90.0)
			headAlpha := fade * (0.34 + 0.38*moveFrac)
			strokeW := st.w * (0.82 + 0.36*moveFrac)
			p.StrokePathGradient(sp, strokeW, ui.LinearGradient{
				Angle: gradAngle,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, 0), At: 0.00},
					{Color: ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, fade*0.30), At: 0.58},
					{Color: ui.RGBA(th.VortexR, th.VortexG, th.VortexB, headAlpha), At: 1.00},
				},
			})
		}

		// (Per-node tethers/ribbons intentionally omitted so wires stay disconnected throughout devour & rewind.)
		_ = liveNodes

		// 1d. Photon-ring crossing BHFlare radial flashes
		for _, fl := range flares {
			if fl.Dur <= 0 {
				continue
			}
			fp := float32(now.Sub(fl.Start).Seconds() / fl.Dur.Seconds())
			if fp < 0 || fp >= 1 {
				continue
			}
			fAlpha := float32(math.Sin(float64(fp) * math.Pi))
			sweep := fp * 0.55
			if fl.Reverse {
				sweep = -sweep
			}
			fx := cx + float32(math.Cos(float64(fl.Ang+sweep)))*(coreR+2)
			fy := cy + float32(math.Sin(float64(fl.Ang+sweep)))*(coreR+2)
			fr := 28 + fp*16
			p.FillRadialGradient(ui.Rect{X: fx - fr, Y: fy - fr, W: fr * 2, H: fr * 2}, ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.5},
				Radius: fr,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(255, 255, 255, fAlpha*0.85), At: 0},
					{Color: ui.RGBA(th.VortexR, th.VortexG, th.VortexB, fAlpha*0.42), At: 0.4},
					{Color: ui.RGBA(0, 0, 0, 0), At: 1},
				},
			}, fr)
		}

		// 1e. Gravitational lensing halo around coreR
		massFrac := 0.25 + 0.75*clamp01F32(swallowedFloat/8.0)
		haloR := coreR + 88
		innerAt := clamp01F32((coreR - 6) / haloR)
		peakAt := clamp01F32(coreR / haloR)
		if peakAt <= innerAt {
			peakAt = min(float32(0.95), innerAt+0.02)
		}
		a0 := float32(0.14) * massFrac * bhVortexStrength
		a1 := float32(0.06) * massFrac * bhVortexStrength
		if th.Name == ThemeModePlasma {
			a0 = 0.20 * massFrac * bhVortexStrength
			a1 = 0.12 * massFrac * bhVortexStrength
		}
		p.FillRadialGradient(ui.Rect{X: cx - haloR, Y: cy - haloR, W: haloR * 2, H: haloR * 2}, ui.RadialGradient{
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: haloR,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(0, 0, 0, 0), At: innerAt},
				{Color: ui.RGBA(th.GlowEdgeR, th.GlowEdgeG, th.GlowEdgeB, a0), At: peakAt},
				{Color: ui.RGBA(th.GlowMistR, th.GlowMistG, th.GlowMistB, a1), At: max(peakAt+0.05, 0.58)},
				{Color: ui.RGBA(0, 0, 0, 0), At: 1},
			},
		}, haloR)
	}

	// 2. Dual concentric optical radar pulse rings on Reset (within 620ms)
	if !resetWaveStart.IsZero() {
		elapsed := now.Sub(resetWaveStart).Seconds()
		if elapsed >= 0 && elapsed < 0.620 {
			wp := float32(elapsed / 0.620)
			ease := 1 - (1-wp)*(1-wp)*(1-wp)
			r1 := 86 + ease*380
			r2 := 64 + ease*310
			fade := (1 - wp) * (1 - wp)
			p.StrokePath((&ui.Path{}).Circle(cx, cy, r1), 1.8*(1-wp*0.5), ui.RGBA(th.VortexR, th.VortexG, th.VortexB, fade*0.55))
			p.StrokePath((&ui.Path{}).Circle(cx, cy, r2), 1.0, ui.RGBA(th.Vortex2R, th.Vortex2G, th.Vortex2B, fade*0.34))
		}
	}
}

// paintCubicOpticalWire draws a smooth cubic Bezier optical fiber with an optional traveling photon bead.
func paintCubicOpticalWire(p *ui.Painter, p0, c1, c2, p3 ui.Point, col ui.Color, width float32, pulseU float32, haloCol ui.Color) {
	paintCubicOpticalWirePartial(p, p0, c1, c2, p3, col, width, pulseU, haloCol, 1, 1, 0)
}

func lerpPt(a, b ui.Point, t float32) ui.Point {
	return ui.Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
}

func evalCubicPt(p0, c1, c2, p3 ui.Point, u float32) ui.Point {
	m := 1 - u
	return ui.Point{
		X: m*m*m*p0.X + 3*m*m*u*c1.X + 3*m*u*u*c2.X + u*u*u*p3.X,
		Y: m*m*m*p0.Y + 3*m*m*u*c1.Y + 3*m*u*u*c2.Y + u*u*u*p3.Y,
	}
}

// paintOpticalPortSocket paints a V22 machined 2.7px obsidian terminal socket with optional photon ignition glow.
func paintOpticalPortSocket(p *ui.Painter, pt ui.Point, col ui.Color, ignite float32) {
	if p == nil {
		return
	}
	const r = float32(2.6)
	box := ui.Rect{X: pt.X - r, Y: pt.Y - r, W: r * 2, H: r * 2}
	p.Fill(box, ui.Hex("#090a0d"), r)
	rim := col
	if ignite > 0.05 {
		rim = ui.Hex("#ffffff")
	}
	p.Stroke(box, rim, r, 1.1)
	if ignite > 0.05 {
		gr := 8.8 * clamp01F32(ignite)
		if gr > 1.0 {
			p.FillRadialGradient(ui.Rect{X: pt.X - gr, Y: pt.Y - gr, W: gr * 2, H: gr * 2}, ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.5},
				Radius: gr,
				Stops: []ui.GradientStop{
					{Color: ui.RGBA(255, 255, 255, 0.72*clamp01F32(ignite)), At: 0},
					{Color: ui.RGBA(0, 0, 0, 0), At: 1},
				},
			}, gr)
		}
	}
}

// paintSocketedOpticalWire draws a V22 Focus optical conduit (solid or dashed) with ambient conduit sheath,
// smootherstep comet photon streak, and machined terminal port sockets at both endpoints.
func paintSocketedOpticalWire(p *ui.Painter, p0, c1, c2, p3 ui.Point, col ui.Color, width float32, dashed bool, pulseU float32, haloCol ui.Color) {
	if p == nil {
		return
	}
	sheath := &ui.Path{}
	sheath.MoveTo(p0.X, p0.Y)
	sheath.CubeTo(c1.X, c1.Y, c2.X, c2.Y, p3.X, p3.Y)
	sheath.Cap(ui.RoundCap)
	if !dashed {
		p.StrokePath(sheath, 4.0, col.Alpha(0.20))
	} else if pulseU >= 0 && pulseU <= 1 {
		p.StrokePath(sheath, 3.8, col.Alpha(0.16))
	}

	rail := &ui.Path{}
	rail.MoveTo(p0.X, p0.Y)
	rail.CubeTo(c1.X, c1.Y, c2.X, c2.Y, p3.X, p3.Y)
	rail.Cap(ui.RoundCap)
	if dashed {
		rail.Dash(0, 4.5, 3.5)
	}
	p.StrokePath(rail, width, col)

	var exitIgnite, enterIgnite float32
	if pulseU >= 0 && pulseU <= 1 {
		raw := clamp01F32(pulseU)
		u := raw * raw * raw * (raw*(raw*6-15) + 10)
		exitIgnite = max(float32(0), 1.0-u*4.5)
		enterIgnite = max(float32(0), (u-0.78)/0.22)
		speedMul := float32(math.Sin(float64(u) * math.Pi))
		tailLen := 0.04 + 0.10*speedMul
		hd := evalCubicPt(p0, c1, c2, p3, u)
		tl := evalCubicPt(p0, c1, c2, p3, max(float32(0), u-tailLen))

		tailPath := &ui.Path{}
		tailPath.MoveTo(tl.X, tl.Y)
		tailPath.LineTo(hd.X, hd.Y)
		tailPath.Cap(ui.RoundCap)
		gradAngle := float32(math.Atan2(float64(hd.Y-tl.Y), float64(hd.X-tl.X))*180.0/math.Pi + 90.0)
		p.StrokePathGradient(tailPath, 2.3, ui.LinearGradient{
			Angle: gradAngle,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 255, 255, 0), At: 0.0},
				{Color: haloCol, At: 0.6},
				{Color: ui.Hex("#ffffff"), At: 1.0},
			},
		})

		const haloR = float32(6.2)
		p.FillRadialGradient(ui.Rect{X: hd.X - haloR, Y: hd.Y - haloR, W: haloR * 2, H: haloR * 2}, ui.RadialGradient{
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: haloR,
			Stops: []ui.GradientStop{
				{Color: ui.Hex("#ffffff"), At: 0},
				{Color: haloCol, At: 0.45},
				{Color: ui.RGBA(0, 0, 0, 0), At: 1},
			},
		}, haloR)
	}

	paintOpticalPortSocket(p, p0, col, exitIgnite)
	paintOpticalPortSocket(p, p3, col, enterIgnite)
}

// paintDashedCubicOpticalWirePartial renders a dashed conditional relay chord in Overview,
// respecting Black Hole fade/trim progress and machined endpoint port sockets.
func paintDashedCubicOpticalWirePartial(p *ui.Painter, p0, c1, c2, p3 ui.Point, col ui.Color, width float32, pulseU float32, haloCol ui.Color, alpha, drawFrac float32) {
	if p == nil || alpha <= 0.01 || drawFrac <= 0.01 {
		return
	}
	t := clamp01F32(drawFrac)
	alpha = clamp01F32(alpha)

	subC1, subC2, tip := c1, c2, p3
	if t < 0.995 {
		m0 := lerpPt(p0, c1, t)
		m1 := lerpPt(c1, c2, t)
		m2 := lerpPt(c2, p3, t)
		q0 := lerpPt(m0, m1, t)
		q1 := lerpPt(m1, m2, t)
		tip = lerpPt(q0, q1, t)
		subC1 = m0
		subC2 = q0
	}

	path := &ui.Path{}
	path.MoveTo(p0.X, p0.Y)
	path.CubeTo(subC1.X, subC1.Y, subC2.X, subC2.Y, tip.X, tip.Y)
	path.Cap(ui.RoundCap)
	path.Dash(0, 4.5, 3.5)
	p.StrokePath(path, width, col.Alpha(alpha))

	if t >= 0.995 {
		paintOpticalPortSocket(p, p0, col.Alpha(alpha), 0)
		paintOpticalPortSocket(p, p3, col.Alpha(alpha), 0)
	}
	if pulseU >= 0 && pulseU <= 1 && t >= 0.995 {
		hd := evalCubicPt(p0, c1, c2, p3, pulseU)
		const haloR = float32(5.8)
		p.FillRadialGradient(ui.Rect{X: hd.X - haloR, Y: hd.Y - haloR, W: haloR * 2, H: haloR * 2}, ui.RadialGradient{
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: haloR,
			Stops: []ui.GradientStop{
				{Color: ui.Hex("#ffffff"), At: 0},
				{Color: haloCol.Alpha(alpha), At: 0.45},
				{Color: ui.RGBA(0, 0, 0, 0), At: 1},
			},
		}, haloR)
	}
}

// paintCubicOpticalWirePartial renders a cubic Bezier optical conduit trimmed to [0, drawFrac] via De Casteljau
// splitting, with optional opacity scaling and a subtle gravity-return reconnection flash at the socket.
func paintCubicOpticalWirePartial(p *ui.Painter, p0, c1, c2, p3 ui.Point, col ui.Color, width float32, pulseU float32, haloCol ui.Color, alpha, drawFrac, reconnectGlow float32) {
	if p == nil || alpha <= 0.01 || drawFrac <= 0.01 {
		return
	}
	t := clamp01F32(drawFrac)
	alpha = clamp01F32(alpha)

	subC1, subC2, tip := c1, c2, p3
	if t < 0.995 {
		m0 := lerpPt(p0, c1, t)
		m1 := lerpPt(c1, c2, t)
		m2 := lerpPt(c2, p3, t)
		q0 := lerpPt(m0, m1, t)
		q1 := lerpPt(m1, m2, t)
		tip = lerpPt(q0, q1, t)
		subC1 = m0
		subC2 = q0
	}

	path := &ui.Path{}
	path.MoveTo(p0.X, p0.Y)
	path.CubeTo(subC1.X, subC1.Y, subC2.X, subC2.Y, tip.X, tip.Y)
	path.Cap(ui.RoundCap)
	p.StrokePath(path, width, col.Alpha(alpha))

	if t < 0.995 && reconnectGlow >= 0 {
		tipR := float32(4.5)
		p.FillRadialGradient(ui.Rect{X: tip.X - tipR, Y: tip.Y - tipR, W: tipR * 2, H: tipR * 2}, ui.RadialGradient{
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: tipR,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(255, 255, 255, alpha*0.75), At: 0},
				{Color: haloCol.Alpha(alpha * 0.45), At: 0.55},
				{Color: ui.RGBA(0, 0, 0, 0), At: 1},
			},
		}, tipR)
		return
	}

	if reconnectGlow > 0.01 {
		ringR := 4.0 + (1.0-reconnectGlow)*6.0
		p.Stroke(ui.Rect{X: p3.X - ringR, Y: p3.Y - ringR, W: ringR * 2, H: ringR * 2}, ui.RGBA(255, 255, 255, reconnectGlow*0.45), ringR, 1.0)
	}

	if pulseU >= 0 && pulseU <= 1 && t >= 0.995 {
		u := pulseU
		m := 1 - u
		px := m*m*m*p0.X + 3*m*m*u*c1.X + 3*m*u*u*c2.X + u*u*u*p3.X
		py := m*m*m*p0.Y + 3*m*m*u*c1.Y + 3*m*u*u*c2.Y + u*u*u*p3.Y
		haloR := float32(6.0)
		p.FillRadialGradient(ui.Rect{X: px - haloR, Y: py - haloR, W: haloR * 2, H: haloR * 2}, ui.RadialGradient{
			Center: ui.Point{X: 0.5, Y: 0.5},
			Radius: haloR,
			Stops: []ui.GradientStop{
				{Color: ui.Hex("#ffffff"), At: 0},
				{Color: haloCol, At: 0.45},
				{Color: ui.RGBA(0, 0, 0, 0), At: 1},
			},
		}, haloR)
	}
}

// paintV21PodSurface paints the V21 obsidian pod surface (#14151A -> #0B0C10), optional Liquid Glass
// refraction under StageBackdrop, 1.5px #060709 outer contrast rim, and top specular hairline.
func paintV21PodSurface(p *ui.Painter, r ui.Rect, radius float32, th ThemeTokens, hasBackdrop bool) {
	if p == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	rad := min(radius, min(r.W, r.H)*0.5)
	p.Shadow(r, rad, 0, 18, 38, 0, ui.RGBA(0, 0, 0, 0.46))
	p.Shadow(r, rad, 0, 3, 10, 0, ui.RGBA(0, 0, 0, 0.24))

	if p.Preferences().ReduceTransparency {
		p.Fill(r, th.PodBot, rad)
	} else {
		topCol, botCol := th.PodTop, th.PodBot
		if hasBackdrop && !raceDetectorEnabled {
			glass.Paint(p, r, rad, glass.Glass{
				Style:   glass.Regular,
				Clarity: 0.36,
				Tint:    th.PodBot.Alpha(0.84),
			})
			topCol = topCol.Alpha(0.86)
			botCol = botCol.Alpha(0.90)
		}
		p.FillGradient(r, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: topCol, At: 0},
				{Color: botCol, At: 1},
			},
		}, rad)
	}

	p.Stroke(r, ui.Hex("#060709"), rad, 1.5)
	inner := ui.Rect{X: r.X + 1.0, Y: r.Y + 1.0, W: r.W - 2.0, H: r.H - 2.0}
	innerRad := max(float32(1), rad-1.0)
	p.Stroke(inner, th.PodBorder, innerRad, 1.0)
	p.Clip(inner, innerRad, func() {
		p.Line(inner.X+innerRad*0.4, inner.Y+0.6, inner.X+inner.W-innerRad*0.4, inner.Y+0.6, 1.0, ui.RGBA(255, 255, 255, 0.09))
	})
}

// paintTraceSegment draws a clean 3-segment 45-degree chamfered PCB optical trace from (x1,y1)
// to (x2,y2) (horizontal -> 45° diagonal -> horizontal, zero kinks) with an optional moving light bead.
func paintTraceSegment(p *ui.Painter, x1, y1, x2, y2 float32, col ui.Color, width float32, dashed bool, pulse float32) {
	dx := x2 - x1
	dy := y2 - y1
	absDX := float32(math.Abs(float64(dx)))
	absDY := float32(math.Abs(float64(dy)))
	midX := (x1 + x2) * 0.5

	path := &ui.Path{}
	path.MoveTo(x1, y1)
	if absDY < 1.5 || absDX < 4 {
		path.LineTo(x2, y2)
	} else {
		diagHalfX := min(absDY*0.5, absDX*0.36)
		if dx < 0 {
			diagHalfX = -diagHalfX
		}
		path.LineTo(midX-diagHalfX, y1)
		path.LineTo(midX+diagHalfX, y2)
		path.LineTo(x2, y2)
	}
	if dashed {
		p.StrokePath(path.Dash(0, 4.5, 3.5), width, col)
	} else {
		if width >= 1.6 {
			p.StrokePath(path, width+3.2, col.Alpha(0.20))
		}
		p.StrokePath(path, width, col)
	}

	p.Fill(ui.Rect{X: x1 - 2.3, Y: y1 - 2.3, W: 4.6, H: 4.6}, col, 2.3)
	p.Fill(ui.Rect{X: x2 - 2.3, Y: y2 - 2.3, W: 4.6, H: 4.6}, col, 2.3)

	if pulse >= 0 && pulse <= 1 {
		bx := x1 + dx*pulse
		by := y1 + dy*pulse
		p.Fill(ui.Rect{X: bx - 5, Y: by - 5, W: 10, H: 10}, col.Alpha(0.30), 5)
		p.Fill(ui.Rect{X: bx - 2.6, Y: by - 2.6, W: 5.2, H: 5.2}, ui.Hex("#ffffff"), 2.6)
	}
}

func paintCloseGlyph(p *ui.Painter, cx, cy, d float32, col ui.Color) {
	a := &ui.Path{}
	a.MoveTo(cx-d, cy-d)
	a.LineTo(cx+d, cy+d)
	p.StrokePath(a, 1.35, col)
	b := &ui.Path{}
	b.MoveTo(cx+d, cy-d)
	b.LineTo(cx-d, cy+d)
	p.StrokePath(b, 1.35, col)
}

// renderMacTrafficLights renders authentic macOS top-left window controls (red close, yellow collapse,
// and muted neutral disabled zoom dot for fixed-size HUD panels). Hovering the cluster reveals glyphs.
func renderMacTrafficLights(c *ui.Context, closeKey, closeAria, closeTip string, onClose, onMinimize func()) {
	c.Key(closeKey + "-group")
	grp := ui.Row(c).AlignItems(ui.Center).Gap(7)
	showGlyphs := grp.Hovered()
	grp.Children(func() {
		c.Key(closeKey)
		red := ui.Box(c).
			Size(11.5, 11.5).
			Radius(5.75).
			Cursor(ui.CursorPointer).
			Label(closeAria).
			Tooltip(closeTip)
		red.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, ui.Hex("#ff5f57"), 5.75)
			p.Stroke(r, ui.Hex("#e0443e").Alpha(0.85), 5.75, 0.7)
			if showGlyphs || red.Hovered() {
				paintCloseGlyph(p, r.X+r.W/2, r.Y+r.H/2, 2.3, ui.Hex("#4d0000").Alpha(0.85))
			}
		})
		if red.Clicked() && onClose != nil {
			onClose()
		}

		c.Key(closeKey + "-min")
		yellow := ui.Box(c).
			Size(11.5, 11.5).
			Radius(5.75).
			Cursor(ui.CursorPointer).
			Label("最小化到状态条").
			Tooltip("收起为悬浮状态微条")
		yellow.Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, ui.Hex("#febc2e"), 5.75)
			p.Stroke(r, ui.Hex("#d89e24").Alpha(0.85), 5.75, 0.7)
			if showGlyphs || yellow.Hovered() {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				p.Line(cx-2.7, cy, cx+2.7, cy, 1.3, ui.Hex("#6b4200").Alpha(0.85))
			}
		})
		if yellow.Clicked() && onMinimize != nil {
			onMinimize()
		}

		ui.Box(c).Size(11.5, 11.5).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, ui.RGBA(255, 255, 255, 0.14), 5.75)
			p.Stroke(r, ui.RGBA(255, 255, 255, 0.22), 5.75, 0.6)
		})
	})
}

// renderMacTrafficCloseDot renders a single macOS red close traffic-light dot for floating utility stickies.
func renderMacTrafficCloseDot(c *ui.Context, key, aria, tip string, onClick func()) {
	c.Key(key)
	btn := ui.Box(c).
		Size(11.5, 11.5).
		Radius(5.75).
		Cursor(ui.CursorPointer).
		Label(aria).
		Tooltip(tip)
	btn.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, ui.Hex("#ff5f57"), 5.75)
		p.Stroke(r, ui.Hex("#e0443e").Alpha(0.85), 5.75, 0.7)
		if btn.Hovered() {
			paintCloseGlyph(p, r.X+r.W/2, r.Y+r.H/2, 2.3, ui.Hex("#4d0000").Alpha(0.85))
		}
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func paintClipboardGlyph(p *ui.Painter, r ui.Rect, col ui.Color) {
	paintWonderIcon(p, "clipboard", r, col)
}

// applyHoverLift paints a subtle, zero-layout-cost hover sheen behind an interactive element's children.
func applyHoverLift(el ui.Element, radius float32, lightSurface bool) ui.Element {
	return el.Draw(func(p *ui.Painter, r ui.Rect) {
		if !el.Hovered() {
			return
		}
		if lightSurface {
			p.Fill(r, ui.RGBA(9, 10, 13, 0.08), radius)
			p.Stroke(r, ui.RGBA(255, 255, 255, 0.92), radius, 1.0)
			return
		}
		p.Fill(r, ui.RGBA(255, 255, 255, 0.07), radius)
		p.Stroke(r, ui.RGBA(255, 255, 255, 0.22), radius, 0.9)
	})
}

func paintSnipGlyph(p *ui.Painter, r ui.Rect, col ui.Color) {
	paintWonderIcon(p, "crop", r, col)
}

func paintPinGlyph(p *ui.Painter, r ui.Rect, col ui.Color) {
	paintWonderIcon(p, "pin", r, col)
}

func paintDragGripGlyph(p *ui.Painter, r ui.Rect, col ui.Color) {
	startX := r.X + 1.5
	startY := r.Y + 1.5
	for row := 0; row < 3; row++ {
		for colIdx := 0; colIdx < 2; colIdx++ {
			dx := startX + float32(colIdx)*3.6
			dy := startY + float32(row)*3.6
			p.Fill(ui.Rect{X: dx, Y: dy, W: 2.0, H: 2.0}, col, 1.0)
		}
	}
}

// engineAccentColor returns the recognizable brand accent color for an engine ID.
func engineAccentColor(engine string) ui.Color {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "claude":
		return ui.Hex("#d97757") // Anthropic terracotta
	case "codex":
		return ui.Hex("#f4f4f5") // OpenAI monochrome white
	case "grok":
		return ui.Hex("#f4f4f5") // xAI monochrome white
	case "agy":
		return ui.Hex("#4285f4") // Antigravity Google blue
	case "shell":
		return ui.Hex("#22c55e") // Local shell terminal green
	case "workflow":
		return ui.Hex("#f59e0b") // Multi-agent workflow amber
	default:
		return ui.Hex("#8b8d98")
	}
}

// paintAgentIcon draws a crisp, recognizable vector brand icon for each Agent/Engine.
func paintAgentIcon(p *ui.Painter, r ui.Rect, engine string) {
	paintAgentIconOnSurface(p, r, engine, false)
}

// paintAgentIconOnSurface draws the brand icon with dark-ink adaptation for light pills.
func paintAgentIconOnSurface(p *ui.Painter, r ui.Rect, engine string, onLight bool) {
	paintStandardAgentIcon(p, r, engine, onLight)
}

func paintGearGlyph(p *ui.Painter, r ui.Rect, col ui.Color) {
	paintWonderIcon(p, "adjust", r, col)
}

func paintPlusGlyph(p *ui.Painter, cx, cy, half float32, col ui.Color) {
	paintWonderIcon(p, "plus", ui.Rect{X: cx - half*1.3, Y: cy - half*1.3, W: half * 2.6, H: half * 2.6}, col)
}

func paintChevronLeftGlyph(p *ui.Painter, cx, cy, half float32, col ui.Color) {
	paintWonderIcon(p, "arrow-left", ui.Rect{X: cx - half*1.3, Y: cy - half*1.3, W: half * 2.6, H: half * 2.6}, col)
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm%02ds", m, s)
}
