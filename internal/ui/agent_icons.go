package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// Official vector brand icons parsed once at package init (zero runtime alloc, crisp at any DPI).
var (
	// Claude Code: Anthropic 12-ray terracotta starburst + compact bottom-right `>_` terminal mark.
	svgClaudeDark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <g transform="translate(0.4, 0.4) scale(0.84)">
    <path fill="#D97757" d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z"/>
  </g>
  <path fill="none" stroke="#CBD5E1" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="M15.2 17.0l2.8 2.1-2.8 2.1M19.4 22.0h3.6"/>
</svg>`))

	svgClaudeLight = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <g transform="translate(0.4, 0.4) scale(0.84)">
    <path fill="#D97757" d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z"/>
  </g>
  <path fill="none" stroke="#334155" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="M15.2 17.0l2.8 2.1-2.8 2.1M19.4 22.0h3.6"/>
</svg>`))

	// Codex: official OpenAI 6-petal interwoven blossom knot (monochrome, adapts to dark/light surface).
	svgCodex = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <path fill="currentColor" d="M22.2819 9.8211a5.9847 5.9847 0 0 0-.5157-4.9108 6.0462 6.0462 0 0 0-6.5098-2.9A6.0651 6.0651 0 0 0 4.9807 4.1818a5.9847 5.9847 0 0 0-3.9977 2.9 6.0462 6.0462 0 0 0 .7427 7.0966 5.98 5.98 0 0 0 .511 4.9107 6.051 6.051 0 0 0 6.5146 2.9001A5.9847 5.9847 0 0 0 13.2599 24a6.0557 6.0557 0 0 0 5.7718-4.2058 5.9894 5.9894 0 0 0 3.9977-2.9001 6.0557 6.0557 0 0 0-.7475-7.0729zm-9.022 12.6081a4.4755 4.4755 0 0 1-2.8764-1.0408l.1419-.0804 4.7783-2.7582a.7948.7948 0 0 0 .3927-.6813v-6.7369l2.02 1.1686a.071.071 0 0 1 .038.052v5.5826a4.504 4.504 0 0 1-4.4945 4.4944zm-9.6607-4.1254a4.4708 4.4708 0 0 1-.5346-3.0137l.142.0852 4.783 2.7582a.7712.7712 0 0 0 .7806 0l5.8428-3.3685v2.3324a.0804.0804 0 0 1-.0332.0615L9.74 19.9502a4.4992 4.4992 0 0 1-6.1408-1.6464zM2.3408 7.8956a4.485 4.485 0 0 1 2.3655-1.9728V11.6a.7664.7664 0 0 0 .3879.6765l5.8144 3.3543-2.0201 1.1685a.0757.0757 0 0 1-.071 0l-4.8303-2.7865A4.504 4.504 0 0 1 2.3408 7.872zm16.5963 3.8558L13.1038 8.364 15.1192 7.2a.0757.0757 0 0 1 .071 0l4.8303 2.7913a4.4944 4.4944 0 0 1-.6765 8.1042v-5.6772a.79.79 0 0 0-.407-.667zm2.0107-3.0231l-.142-.0852-4.7735-2.7818a.7759.7759 0 0 0-.7854 0L9.409 9.2297V6.8974a.0662.0662 0 0 1 .0284-.0615l4.8303-2.7866a4.4992 4.4992 0 0 1 6.6802 4.66zM8.3065 12.863l-2.02-1.1638a.0804.0804 0 0 1-.038-.0567V6.0742a4.4992 4.4992 0 0 1 7.3757-3.4537l-.142.0805L8.704 5.459a.7948.7948 0 0 0-.3927.6813zm1.0976-2.3654l2.602-1.4998 2.6069 1.4998v2.9994l-2.5974 1.4997-2.6067-1.4997Z"/>
</svg>`))

	// Grok Build: official xAI orbital black-hole crescent + bold diagonal slash (monochrome).
	svgGrok = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <path fill="currentColor" d="M9.27 15.29l7.978-5.897c.391-.29.95-.177 1.137.272.98 2.369.542 5.215-1.41 7.169-1.951 1.954-4.667 2.382-7.149 1.406l-2.711 1.257c3.889 2.661 8.611 2.003 11.562-.953 2.341-2.344 3.066-5.539 2.388-8.42l.006.007c-.983-4.232.242-5.924 2.75-9.383.06-.082.12-.164.179-.248l-3.301 3.305v-.01L9.267 15.292M7.623 16.723c-2.792-2.67-2.31-6.801.071-9.184 1.761-1.763 4.647-2.483 7.166-1.425l2.705-1.25a7.808 7.808 0 00-1.829-1A8.975 8.975 0 005.984 5.83c-2.533 2.536-3.33 6.436-1.962 9.764 1.022 2.487-.653 4.246-2.34 6.022-.599.63-1.199 1.259-1.682 1.925l7.62-6.815"/>
</svg>`))

	// Antigravity: official Google Antigravity rainbow-gradient smooth arch ribbon.
	svgAgy = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <defs>
    <linearGradient id="agyMain" x1="2" y1="21" x2="22" y2="20" gradientUnits="userSpaceOnUse">
      <stop offset="0%" stop-color="#06B6D4"/>
      <stop offset="28%" stop-color="#34A853"/>
      <stop offset="52%" stop-color="#FBBC05"/>
      <stop offset="76%" stop-color="#4285F4"/>
      <stop offset="100%" stop-color="#2563EB"/>
    </linearGradient>
    <linearGradient id="agyTop" x1="12" y1="2.4" x2="12" y2="14.5" gradientUnits="userSpaceOnUse">
      <stop offset="0%" stop-color="#EA4335"/>
      <stop offset="48%" stop-color="#F97316" stop-opacity="0.88"/>
      <stop offset="100%" stop-color="#4285F4" stop-opacity="0"/>
    </linearGradient>
  </defs>
  <path fill="url(#agyMain)" d="M4.2 20.6C2.9 20.6 2.2 19.3 2.8 18.1C4.9 14.0 6.8 9.2 8.7 5.2C10.0 2.6 14.0 2.6 15.3 5.2C17.2 9.2 19.1 14.0 21.2 18.1C21.8 19.3 21.1 20.6 19.8 20.6C18.5 20.6 17.5 19.8 16.7 18.5C15.5 16.5 14.1 14.4 12.0 14.4C9.9 14.4 8.5 16.5 7.3 18.5C6.5 19.8 5.5 20.6 4.2 20.6Z"/>
  <path fill="url(#agyTop)" d="M4.2 20.6C2.9 20.6 2.2 19.3 2.8 18.1C4.9 14.0 6.8 9.2 8.7 5.2C10.0 2.6 14.0 2.6 15.3 5.2C17.2 9.2 19.1 14.0 21.2 18.1C21.8 19.3 21.1 20.6 19.8 20.6C18.5 20.6 17.5 19.8 16.7 18.5C15.5 16.5 14.1 14.4 12.0 14.4C9.9 14.4 8.5 16.5 7.3 18.5C6.5 19.8 5.5 20.6 4.2 20.6Z"/>
</svg>`))

	// Local Shell: crisp terminal prompt `>_`.
	svgShell = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <path fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" d="M4.5 6.5L10.8 12L4.5 17.5M12.5 17.5H19.5"/>
</svg>`))

	// Multi-Agent Workflow DAG icon.
	svgWorkflow = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <path fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" d="M7.5 12H11.5L16.2 7.2M11.5 12L16.2 16.8"/>
  <circle cx="5.2" cy="12" r="2.7" fill="currentColor"/>
  <circle cx="18.2" cy="6.2" r="2.5" fill="currentColor"/>
  <circle cx="18.2" cy="17.8" r="2.5" fill="currentColor"/>
</svg>`))
)

// paintStandardAgentIcon draws the official brand vector icon for each supported engine.
func paintStandardAgentIcon(p *ui.Painter, r ui.Rect, engine string, onLight bool) {
	eng := strings.ToLower(strings.TrimSpace(engine))
	monoCol := ui.Hex("#f8fafc")
	if onLight {
		monoCol = ui.Hex("#0f172a")
	}

	switch eng {
	case "claude":
		if onLight {
			p.Image(svgClaudeLight, r, ui.Contain)
		} else {
			p.Image(svgClaudeDark, r, ui.Contain)
		}
	case "codex":
		p.Icon(svgCodex, r, monoCol)
	case "grok":
		p.Icon(svgGrok, r, monoCol)
	case "agy":
		p.Image(svgAgy, r, ui.Contain)
	case "shell":
		col := ui.Hex("#22c55e")
		if onLight {
			col = ui.Hex("#15803d")
		}
		p.Icon(svgShell, r, col)
	case "workflow":
		col := ui.Hex("#f59e0b")
		if onLight {
			col = ui.Hex("#b45309")
		}
		p.Icon(svgWorkflow, r, col)
	default:
		p.Fill(ui.Rect{X: r.X + r.W*0.35, Y: r.Y + r.H*0.35, W: r.W * 0.30, H: r.H * 0.30}, monoCol.Alpha(0.75), r.W*0.15)
	}
}

// AgentDisplayName returns the human-facing brand label for an agent engine identifier.
func AgentDisplayName(engine string) string {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "codex":
		return "ChatGPT"
	case "claude":
		return "Claude"
	case "grok":
		return "Grok"
	case "agy":
		return "Antigravity"
	case "shell":
		return "Shell"
	case "workflow":
		return "Workflow"
	default:
		return engine
	}
}

// Wonder 16x16 1.25px monochrome UI SVGs parsed once at package init.
var wonderIcons = map[string]*ui.SVG{
	"log": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <rect x="2.75" y="2.25" width="10.5" height="11.5" rx="2" stroke="currentColor" stroke-width="1.25"/>
  <path d="M5.25 5.75h5.5M5.25 8.25h5.5M5.25 10.75h3.25" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" opacity="0.85"/>
</svg>`)),
	"terminal": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <rect x="2.25" y="3" width="11.5" height="10" rx="2" stroke="currentColor" stroke-width="1.25"/>
  <path d="M5 6.25L7.25 8 5 9.75M8.5 9.75h2.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"serial": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M4.25 3.25v4.25a2.5 2.5 0 0 0 2.5 2.5h5.25" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
  <path d="M9.75 7.75L12 10l-2.25 2.25" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"reset": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M3.2 6.2A5.25 5.25 0 0 1 12.65 4.8M12.8 9.8A5.25 5.25 0 0 1 3.35 11.2" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
  <path d="M12.85 2.6v2.45H10.4M3.15 13.4v-2.45H5.6" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
  <circle cx="8" cy="8" r="1.15" fill="currentColor"/>
</svg>`)),
	"clipboard": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M5.75 3.25H4.5A1.5 1.5 0 0 0 3 4.75v8A1.5 1.5 0 0 0 4.5 14.25h7a1.5 1.5 0 0 0 1.5-1.5v-8a1.5 1.5 0 0 0-1.5-1.5h-1.25" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
  <rect x="5.75" y="1.75" width="4.5" height="2.75" rx="1" stroke="currentColor" stroke-width="1.25"/>
  <path d="M5.75 8h4.5M5.75 10.75h3" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" opacity="0.72"/>
</svg>`)),
	"crop": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M2.75 5.5V4.25A1.5 1.5 0 0 1 4.25 2.75H5.5M10.5 2.75h1.25a1.5 1.5 0 0 1 1.5 1.5V5.5M13.25 10.5v1.25a1.5 1.5 0 0 1-1.5 1.5H10.5M5.5 13.25H4.25a1.5 1.5 0 0 1-1.5-1.5V10.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
  <circle cx="8" cy="8" r="1.4" stroke="currentColor" stroke-width="1.25"/>
</svg>`)),
	"pin": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M9.8 2.6l3.6 3.6-.9.9-1.1-.4-2.3 2.3.5 1.9-.9.9-2.2-2.2-2.9 2.9-.8-.8 2.9-2.9-2.2-2.2.9-.9 1.9.5 2.3-2.3-.4-1.1.8-.9z" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/>
</svg>`)),
	"adjust": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M5.25 2.5v3.25M5.25 9.25v4.25M10.75 2.5v6.25M10.75 12.25v1.25" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
  <circle cx="5.25" cy="7.5" r="1.65" stroke="currentColor" stroke-width="1.25"/>
  <circle cx="10.75" cy="10.5" r="1.65" stroke="currentColor" stroke-width="1.25"/>
</svg>`)),
	"arrow-left": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M9.75 3.75L5.5 8l4.25 4.25" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"arrow-up": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M8 12.75V3.5M4.25 7.25L8 3.5l3.75 3.75" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"plus": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M8 3.25v9.5M3.25 8h9.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round"/>
</svg>`)),
	"play": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M5.25 3.6l7.2 4.4-7.2 4.4V3.6z" fill="currentColor"/>
</svg>`)),
	"refresh": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M12.75 8a4.75 4.75 0 1 1-1.35-3.32M12.75 2.75v2.75H10" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"folder": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M2.25 4.5A1.5 1.5 0 0 1 3.75 3h2.4l1.35 1.5h4.75a1.5 1.5 0 0 1 1.5 1.5v5.5a1.5 1.5 0 0 1-1.5 1.5h-8.5a1.5 1.5 0 0 1-1.5-1.5v-7z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
</svg>`)),
	"file": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M4.25 2.25h4.75L12.25 5.5v7a1.25 1.25 0 0 1-1.25 1.25H4.25A1.25 1.25 0 0 1 3 12.5v-9a1.25 1.25 0 0 1 1.25-1.25z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
  <path d="M8.75 2.25V5.75h3.5" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
</svg>`)),
	"copy": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <rect x="5.5" y="5.5" width="7.75" height="7.75" rx="1.6" stroke="currentColor" stroke-width="1.25"/>
  <path d="M10.5 5.5V4.25A1.5 1.5 0 0 0 9 2.75H4.25A1.5 1.5 0 0 0 2.75 4.25V9a1.5 1.5 0 0 0 1.5 1.5H5.5" stroke="currentColor" stroke-width="1.25"/>
</svg>`)),
	"share": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M8 9.75V2.75M5.25 5.25L8 2.5l2.75 2.75M3.25 9.25v2.5A1.5 1.5 0 0 0 4.75 13.25h6.5a1.5 1.5 0 0 0 1.5-1.5v-2.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"trash": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M3 4.5h10M6 4.5V3.25A1 1 0 0 1 7 2.25h2a1 1 0 0 1 1 1V4.5M4.5 4.5l.6 8.1a1.4 1.4 0 0 0 1.4 1.3h3a1.4 1.4 0 0 0 1.4-1.3l.6-8.1" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"bell": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M4.25 6.75a3.75 3.75 0 1 1 7.5 0c0 2.6.9 3.6 1.25 4.15H3c.35-.55 1.25-1.55 1.25-4.15zM6.75 12.75a1.25 1.25 0 0 0 2.5 0" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"spark": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M8 2.25l1.35 4.4L13.75 8l-4.4 1.35L8 13.75l-1.35-4.4L2.25 8l4.4-1.35L8 2.25z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
</svg>`)),
	"check": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M3.5 8.5l3 3 6-6.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"vol-on": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M2.75 6.25h2.4l3.35-2.85v9.2L5.15 9.75h-2.4a.75.75 0 0 1-.75-.75V7a.75.75 0 0 1 .75-.75z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
  <path d="M10.75 5.65a3.3 3.3 0 0 1 0 4.7M12.5 3.9a5.8 5.8 0 0 1 0 8.2" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"/>
</svg>`)),
	"vol-off": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M2.75 6.25h2.4l3.35-2.85v9.2L5.15 9.75h-2.4a.75.75 0 0 1-.75-.75V7a.75.75 0 0 1 .75-.75z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
  <path d="M11 6l3 4M14 6l-3 4" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
</svg>`)),
	"history": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M2.65 7.65a5.35 5.35 0 1 1 1.45 4.05" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>
  <path d="M2.5 4.2v3.2h3.2" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>
  <path d="M8 5.2v3l2.1 1.3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"stats": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M3.5 12.75V9.25M8 12.75V4.25M12.5 12.75V6.75" stroke="currentColor" stroke-width="1.45" stroke-linecap="round"/>
</svg>`)),
	"caret-down": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12" fill="none">
  <path d="M3 4.5L6 7.5L9 4.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"caret-up": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 12 12" fill="none">
  <path d="M3 7.5L6 4.5L9 7.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"expand": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M9.5 2.75h3.75V6.5M6.5 13.25H2.75V9.5M13.1 2.9L9.25 6.75M2.9 13.1l3.85-3.85" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"collapse": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M10.25 2.5v3.25h3.25M5.75 13.5v-3.25H2.5M13.25 2.75L10.25 5.75M2.75 13.25l3-3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"expand-h": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M5.25 4.75L2 8l3.25 3.25M10.75 4.75L14 8l-3.25 3.25M2.4 8h4.35M13.6 8H9.25" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"collapse-h": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M3.25 4.75L6.5 8l-3.25 3.25M12.75 4.75L9.5 8l3.25 3.25M1.75 8h4.5M14.25 8h-4.5" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"chev-l": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M9.75 4L5.75 8l4 4" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"chev-r": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M6.25 4l4 4-4 4" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"stop": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <rect x="4" y="4" width="8" height="8" rx="1.5" fill="currentColor"/>
</svg>`)),
	"link": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M6.5 9.5l3-3M5.75 7.25l-1.5 1.5a2.12 2.12 0 0 0 3 3l1.5-1.5M10.25 8.75l1.5-1.5a2.12 2.12 0 0 0-3-3l-1.5 1.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
</svg>`)),
	"code": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M5.5 4.75L2.5 8l3 3.25M10.5 4.75l3 3.25-3 3.25M9 3.5L7 12.5" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"image": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <rect x="2.25" y="3" width="11.5" height="10" rx="1.75" stroke="currentColor" stroke-width="1.25"/>
  <circle cx="5.75" cy="6.25" r="1" fill="currentColor"/>
  <path d="M2.5 11.25l3.25-3 2.5 2.25 2.25-2 3.25 3" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"alert": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M8 2.5L2.25 12.75h11.5L8 2.5z" stroke="currentColor" stroke-width="1.25" stroke-linejoin="round"/>
  <path d="M8 6.25v3.25" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>
  <circle cx="8" cy="11.25" r=".7" fill="currentColor"/>
</svg>`)),
	"clock": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <circle cx="8" cy="8" r="5.5" stroke="currentColor" stroke-width="1.25"/>
  <path d="M8 4.75v3.5l2.25 1.35" stroke="currentColor" stroke-width="1.25" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`)),
	"list": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M5.5 4.25h8M5.5 8h8M5.5 11.75h8" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>
  <circle cx="2.75" cy="4.25" r=".8" fill="currentColor"/>
  <circle cx="2.75" cy="8" r=".8" fill="currentColor"/>
  <circle cx="2.75" cy="11.75" r=".8" fill="currentColor"/>
</svg>`)),
	"sliders": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"/>
  <circle cx="5.5" cy="4.5" r="1.4" fill="currentColor"/>
  <circle cx="10.5" cy="8" r="1.4" fill="currentColor"/>
  <circle cx="6.5" cy="11.5" r="1.4" fill="currentColor"/>
</svg>`)),
	"target": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none">
  <circle cx="8" cy="8" r="5.5" stroke="currentColor" stroke-width="1.25"/>
  <circle cx="8" cy="8" r="2.75" stroke="currentColor" stroke-width="1.2"/>
  <circle cx="8" cy="8" r=".95" fill="currentColor"/>
</svg>`)),
}

// wonderSVG returns the registered 16x16 Wonder UI SVG for name, or nil if unknown.
func wonderSVG(name string) *ui.SVG {
	return wonderIcons[strings.ToLower(strings.TrimSpace(name))]
}

// paintWonderIcon renders a registered Wonder 16x16 UI icon in col fitted into r.
func paintWonderIcon(p *ui.Painter, name string, r ui.Rect, col ui.Color) {
	if p == nil {
		return
	}
	if svg := wonderSVG(name); svg != nil {
		p.Icon(svg, r, col)
	}
}
