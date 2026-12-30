package ui

import "github.com/egoist/mygo/ui"

// ThemeTokens defines the data-driven V21/V22 color and optical-fx palette for OneDrop.
// Theme A ("plasma", default): 等离子星环 — warm amber-gold (#F59E0B/#FBBF24) + amethyst-violet (#A78BFA).
// Theme B ("mono"): 静谧黑曜 — restrained obsidian with silver mist.
type ThemeTokens struct {
	Name, DisplayName                                                                 string
	Desk, Well, PodTop, PodBot, PodBorder                                             ui.Color
	CardBg, CardBorder, CardDoneBg, CardDoneBorder, CardRunInnerBg, OutRunBg, InputBg ui.Color
	TextPrimary, TextSecondary, TextMuted, InkDark                                    ui.Color
	AccentPillBg, AccentPillBorder, AccentPillInk, RunTagInk, BarOnBg                 ui.Color
	TraceActive, TraceActiveHalo, TraceDone, TraceIdle, TraceFail                     ui.Color
	GlowEdgeR, GlowEdgeG, GlowEdgeB                                                   uint8
	GlowMistR, GlowMistG, GlowMistB                                                   uint8
	GlowEdgeMax, GlowMistMax                                                          float32
	VortexR, VortexG, VortexB                                                         uint8
	Vortex2R, Vortex2G, Vortex2B                                                      uint8
	DispatchBg, DispatchBorder, FailBg, FailBorder, FailText                          ui.Color
}

// ThemeMono returns the V21 default 静谧黑曜 palette (restrained obsidian + silver mist).
func ThemeMono() ThemeTokens {
	return ThemeTokens{
		Name:             ThemeModeMono,
		DisplayName:      "静谧黑曜",
		Desk:             ui.Hex("#090a0d"),
		Well:             ui.Hex("#08090c"),
		PodTop:           ui.Hex("#14151a"),
		PodBot:           ui.Hex("#0b0c10"),
		PodBorder:        ui.RGBA(255, 255, 255, 0.085),
		CardBg:           ui.Hex("#131419"),
		CardBorder:       ui.RGBA(255, 255, 255, 0.075),
		CardDoneBg:       ui.Hex("#121c1d"),
		CardDoneBorder:   ui.RGBA(52, 211, 153, 0.24),
		CardRunInnerBg:   ui.RGBA(18, 19, 24, 0.86),
		OutRunBg:         ui.RGBA(16, 17, 22, 0.88),
		InputBg:          ui.Hex("#0a0b0f"),
		TextPrimary:      ui.Hex("#f4f4f5"),
		TextSecondary:    ui.Hex("#c8cad4"),
		TextMuted:        ui.Hex("#8b8d98"),
		InkDark:          ui.Hex("#090a0c"),
		AccentPillBg:     ui.RGBA(255, 255, 255, 0.06),
		AccentPillBorder: ui.RGBA(255, 255, 255, 0.14),
		AccentPillInk:    ui.Hex("#f4f4f5"),
		RunTagInk:        ui.Hex("#e4e4e7"),
		BarOnBg:          ui.RGBA(244, 244, 248, 0.78),
		TraceActive:      ui.RGBA(244, 244, 248, 0.28),
		TraceActiveHalo:  ui.RGBA(255, 255, 255, 0.24),
		TraceDone:        ui.RGBA(52, 211, 153, 0.34),
		TraceIdle:        ui.RGBA(255, 255, 255, 0.06),
		TraceFail:        ui.RGBA(244, 63, 94, 0.48),
		GlowEdgeR:        255,
		GlowEdgeG:        255,
		GlowEdgeB:        255,
		GlowMistR:        245,
		GlowMistG:        246,
		GlowMistB:        250,
		GlowEdgeMax:      0.34,
		GlowMistMax:      0.13,
		VortexR:          242,
		VortexG:          246,
		VortexB:          255,
		Vortex2R:         152,
		Vortex2G:         160,
		Vortex2B:         182,
		DispatchBg:       ui.RGBA(255, 255, 255, 0.05),
		DispatchBorder:   ui.RGBA(255, 255, 255, 0.18),
		FailBg:           ui.RGBA(244, 63, 94, 0.10),
		FailBorder:       ui.RGBA(244, 63, 94, 0.34),
		FailText:         ui.Hex("#fda4af"),
	}
}

// ThemePlasma returns the V21 等离子星环 palette (warm amber #F59E0B/#FBBF24 + violet #A78BFA mist).
func ThemePlasma() ThemeTokens {
	return ThemeTokens{
		Name:             ThemeModePlasma,
		DisplayName:      "等离子星环",
		Desk:             ui.Hex("#090a0d"),
		Well:             ui.Hex("#08090c"),
		PodTop:           ui.Hex("#16171d"),
		PodBot:           ui.Hex("#0b0c11"),
		PodBorder:        ui.RGBA(255, 255, 255, 0.085),
		CardBg:           ui.Hex("#131419"),
		CardBorder:       ui.RGBA(255, 255, 255, 0.075),
		CardDoneBg:       ui.Hex("#121c1d"),
		CardDoneBorder:   ui.RGBA(52, 211, 153, 0.24),
		CardRunInnerBg:   ui.RGBA(23, 21, 31, 0.86),
		OutRunBg:         ui.RGBA(19, 18, 27, 0.88),
		InputBg:          ui.Hex("#0a0b0f"),
		TextPrimary:      ui.Hex("#f4f4f5"),
		TextSecondary:    ui.Hex("#c8cad4"),
		TextMuted:        ui.Hex("#8b8d98"),
		InkDark:          ui.Hex("#090a0c"),
		AccentPillBg:     ui.RGBA(245, 158, 11, 0.14),
		AccentPillBorder: ui.RGBA(245, 158, 11, 0.36),
		AccentPillInk:    ui.Hex("#fcd34d"),
		RunTagInk:        ui.Hex("#fbbf24"),
		BarOnBg:          ui.Hex("#fbbf24"),
		TraceActive:      ui.RGBA(245, 158, 11, 0.56),
		TraceActiveHalo:  ui.RGBA(245, 158, 11, 0.42),
		TraceDone:        ui.RGBA(52, 211, 153, 0.34),
		TraceIdle:        ui.RGBA(255, 255, 255, 0.06),
		TraceFail:        ui.RGBA(244, 63, 94, 0.48),
		GlowEdgeR:        251,
		GlowEdgeG:        191,
		GlowEdgeB:        36,
		GlowMistR:        167,
		GlowMistG:        139,
		GlowMistB:        250,
		GlowEdgeMax:      0.52,
		GlowMistMax:      0.18,
		VortexR:          253,
		VortexG:          224,
		VortexB:          170,
		Vortex2R:         167,
		Vortex2G:         139,
		Vortex2B:         250,
		DispatchBg:       ui.RGBA(245, 158, 11, 0.11),
		DispatchBorder:   ui.RGBA(251, 191, 36, 0.36),
		FailBg:           ui.RGBA(244, 63, 94, 0.10),
		FailBorder:       ui.RGBA(244, 63, 94, 0.34),
		FailText:         ui.Hex("#fda4af"),
	}
}

// ActiveTheme returns the ThemeTokens matching name (via NormalizeTheme), defaulting to ThemePlasma().
func ActiveTheme(name string) ThemeTokens {
	if NormalizeTheme(name) == ThemeModeMono {
		return ThemeMono()
	}
	return ThemePlasma()
}
