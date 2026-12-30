package drop

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LoadAll scans dropsDir/<id>/DROP.md and returns parsed drops sorted deterministically by priority then ID.
func LoadAll(dropsDir string) ([]*Drop, []LoadError) {
	entries, err := os.ReadDir(dropsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []LoadError{{Path: dropsDir, Err: err}}
	}

	var drops []*Drop
	var errs []LoadError
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dropFile := filepath.Join(dropsDir, entry.Name(), "DROP.md")
		if _, err := os.Stat(dropFile); os.IsNotExist(err) {
			continue
		}
		d, err := ParseFile(dropFile)
		if err != nil {
			errs = append(errs, LoadError{Path: dropFile, Err: err})
			continue
		}
		drops = append(drops, d)
	}

	sort.Slice(drops, func(i, j int) bool {
		// Keep entry drops before pure downstream chips, then priority desc, then ID asc.
		iDown := len(drops[i].After) > 0 && !drops[i].Match.HasRules()
		jDown := len(drops[j].After) > 0 && !drops[j].Match.HasRules()
		if iDown != jDown {
			return !iDown
		}
		if drops[i].Match.Priority != drops[j].Match.Priority {
			return drops[i].Match.Priority > drops[j].Match.Priority
		}
		return drops[i].ID < drops[j].ID
	})
	return drops, errs
}

// SetEnabled updates `enabled: true|false` inside d.FilePath frontmatter while preserving body and formatting.
func SetEnabled(d *Drop, enabled bool) error {
	if d == nil || strings.TrimSpace(d.FilePath) == "" {
		return fmt.Errorf("cannot persist enabled state: missing file path")
	}
	raw, err := os.ReadFile(d.FilePath)
	if err != nil {
		return err
	}
	fm, body, err := splitFrontmatter(raw)
	if err != nil {
		return err
	}

	lines := strings.Split(string(fm), "\n")
	wantLine := "enabled: true"
	if !enabled {
		wantLine = "enabled: false"
	}
	replaced := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "enabled:") {
			lines[i] = wantLine
			replaced = true
			break
		}
	}
	if !replaced {
		lines = append(lines, wantLine)
	}
	updated := "---\n" + strings.Join(lines, "\n") + "\n---\n"
	if strings.TrimSpace(body) != "" {
		updated += "\n" + strings.TrimSpace(body) + "\n"
	}
	if err := os.WriteFile(d.FilePath, []byte(updated), 0o644); err != nil {
		return err
	}
	val := enabled
	d.Enabled = &val
	return nil
}

// ConfigPatch carries atomic per-node overrides written back to DROP.md frontmatter.
type ConfigPatch struct {
	Engine            string      // "" (follow default) | claude | codex | grok | agy | shell | workflow
	Model             string      // "" (omit) or explicit model name
	Output            OutputMode  // card | sticky | copy | file
	Session           SessionMode // "" | ephemeral | keep | continue
	History           HistoryMode // "" | all | latest
	CWD               string      // "" (follow global default) or explicit working directory
	HasStickyConfig   bool        // true when sticky.default_tier / sticky.tiers should be synced
	StickyDefaultTier string      // "" | peek | standard | wide | silent
	StickyTiers       []string    // empty -> omit (use default 3-tier flow)
}

// UpdateConfig atomically updates top-level engine/model/output/session keys in d.FilePath
// while preserving other frontmatter blocks, comments, and the full Markdown body.
func UpdateConfig(d *Drop, patch ConfigPatch) error {
	if d == nil || strings.TrimSpace(d.FilePath) == "" {
		return fmt.Errorf("cannot update config: missing file path")
	}
	raw, err := os.ReadFile(d.FilePath)
	if err != nil {
		return err
	}
	fm, body, err := splitFrontmatter(raw)
	if err != nil {
		return err
	}
	lines := strings.Split(string(fm), "\n")
	lines = setTopLevelYAMLKey(lines, "engine", strings.ToLower(strings.TrimSpace(patch.Engine)))
	lines = setTopLevelYAMLKey(lines, "model", strings.TrimSpace(patch.Model))
	lines = setTopLevelYAMLKey(lines, "output", strings.ToLower(strings.TrimSpace(string(patch.Output))))
	sess := strings.ToLower(strings.TrimSpace(string(patch.Session)))
	if sess == string(SessionEphemeral) {
		sess = ""
	}
	lines = setTopLevelYAMLKey(lines, "session", sess)
	hist := strings.ToLower(strings.TrimSpace(string(patch.History)))
	if hist == string(HistoryAll) {
		hist = ""
	}
	lines = setTopLevelYAMLKey(lines, "history", hist)
	lines = setTopLevelYAMLKey(lines, "cwd", strings.TrimSpace(patch.CWD))
	if patch.HasStickyConfig {
		dt := strings.ToLower(strings.TrimSpace(patch.StickyDefaultTier))
		if dt == "peek" && len(patch.StickyTiers) == 0 {
			dt = ""
		}
		lines = setNestedSectionYAMLKey(lines, "sticky", "default_tier", dt)
		tiersVal := ""
		if len(patch.StickyTiers) > 0 {
			cleaned := make([]string, 0, len(patch.StickyTiers))
			for _, t := range patch.StickyTiers {
				t = strings.ToLower(strings.TrimSpace(t))
				if t != "" {
					cleaned = append(cleaned, t)
				}
			}
			if len(cleaned) > 0 {
				tiersVal = "[" + strings.Join(cleaned, ", ") + "]"
			}
		}
		lines = setNestedSectionYAMLKey(lines, "sticky", "tiers", tiersVal)
	}

	updated := "---\n" + strings.Join(lines, "\n") + "\n---\n"
	if strings.TrimSpace(body) != "" {
		updated += "\n" + strings.TrimSpace(body) + "\n"
	}
	parsed, err := ParseBytes(d.ID, d.Dir, d.FilePath, []byte(updated))
	if err != nil {
		return fmt.Errorf("validate updated DROP.md: %w", err)
	}
	if err := os.WriteFile(d.FilePath, []byte(updated), 0o644); err != nil {
		return err
	}
	d.Engine = parsed.Engine
	d.Model = parsed.Model
	d.Output = parsed.Output
	d.Session = parsed.Session
	d.History = parsed.History
	d.CWD = parsed.CWD
	if patch.HasStickyConfig {
		d.Sticky = parsed.Sticky
	}
	return nil
}

// setNestedSectionYAMLKey updates or removes an indented scalar/flow-list key inside a top-level YAML mapping block.
func setNestedSectionYAMLKey(lines []string, section, key, rawVal string) []string {
	secPrefix := section + ":"
	secIdx := -1
	secEnd := len(lines)
	for i, ln := range lines {
		if !strings.HasPrefix(ln, " ") && !strings.HasPrefix(ln, "\t") && strings.HasPrefix(ln, secPrefix) {
			rest := strings.TrimSpace(strings.TrimPrefix(ln, secPrefix))
			if rest == "" || strings.HasPrefix(rest, "#") {
				secIdx = i
				for j := i + 1; j < len(lines); j++ {
					trimmed := strings.TrimSpace(lines[j])
					if trimmed == "" || strings.HasPrefix(lines[j], " ") || strings.HasPrefix(lines[j], "\t") {
						continue
					}
					secEnd = j
					break
				}
				break
			}
		}
	}
	if secIdx < 0 {
		if rawVal == "" {
			return lines
		}
		out := append([]string(nil), lines...)
		out = append(out, section+":", fmt.Sprintf("  %s: %s", key, rawVal))
		return out
	}

	keyPrefix := key + ":"
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:secIdx+1]...)
	replaced := false
	keyIndent := -1
	for i := secIdx + 1; i < secEnd; i++ {
		ln := lines[i]
		trimmed := strings.TrimSpace(ln)
		indent := len(ln) - len(strings.TrimLeft(ln, " "))
		if keyIndent >= 0 {
			if trimmed == "" || indent > keyIndent || strings.HasPrefix(trimmed, "-") && indent >= keyIndent {
				continue
			}
			keyIndent = -1
		}
		if strings.HasPrefix(trimmed, keyPrefix) {
			replaced = true
			keyIndent = indent
			if rawVal != "" {
				pad := strings.Repeat(" ", indent)
				if indent == 0 {
					pad = "  "
				}
				out = append(out, fmt.Sprintf("%s%s: %s", pad, key, rawVal))
			}
			continue
		}
		out = append(out, ln)
	}
	if !replaced && rawVal != "" {
		out = append(out, fmt.Sprintf("  %s: %s", key, rawVal))
	}

	// If sticky: section has no remaining keys left, drop the empty header cleanly.
	hasChildKey := false
	for i := secIdx + 1; i < len(out); i++ {
		tr := strings.TrimSpace(out[i])
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		if strings.HasPrefix(out[i], " ") || strings.HasPrefix(out[i], "\t") {
			hasChildKey = true
		}
		break
	}
	if !hasChildKey && len(out) > secIdx {
		final := make([]string, 0, len(out)-1+len(lines)-secEnd)
		final = append(final, out[:secIdx]...)
		final = append(final, out[secIdx+1:]...)
		final = append(final, lines[secEnd:]...)
		return final
	}

	out = append(out, lines[secEnd:]...)
	return out
}

// setTopLevelYAMLKey replaces, appends, or removes (when val == "") a top-level scalar YAML line.
func setTopLevelYAMLKey(lines []string, key, val string) []string {
	prefix := key + ":"
	out := make([]string, 0, len(lines)+1)
	found := false
	for _, ln := range lines {
		// Only match unindented top-level keys so nested `agents.*.engine` stays untouched.
		if !strings.HasPrefix(ln, " ") && !strings.HasPrefix(ln, "\t") && strings.HasPrefix(ln, prefix) {
			found = true
			if val != "" {
				out = append(out, formatYAMLScalarLine(key, val))
			}
			continue
		}
		out = append(out, ln)
	}
	if !found && val != "" {
		out = append(out, formatYAMLScalarLine(key, val))
	}
	return out
}

func formatYAMLScalarLine(key, val string) string {
	if val == "~" || strings.ContainsAny(val, ":#{}[]&*!|>'\"%@` ") {
		escaped := strings.ReplaceAll(val, `"`, `\"`)
		return fmt.Sprintf(`%s: "%s"`, key, escaped)
	}
	return fmt.Sprintf("%s: %s", key, val)
}

// ExportDrop packs a drop's DROP.md and optional scripts/ into a portable JSON ShareBundle.
func ExportDrop(d *Drop) ([]byte, error) {
	if d == nil || d.FilePath == "" {
		return nil, fmt.Errorf("cannot export drop without file path")
	}
	mdBytes, err := os.ReadFile(d.FilePath)
	if err != nil {
		return nil, fmt.Errorf("read DROP.md: %w", err)
	}
	bundle := ShareBundle{
		FormatVersion: 1,
		Name:          d.Name,
		DropMD:        string(mdBytes),
		Scripts:       collectSubdirFiles(filepath.Join(d.Dir, "scripts")),
		References:    collectSubdirFiles(filepath.Join(d.Dir, "references")),
	}
	return json.MarshalIndent(bundle, "", "  ")
}

func collectSubdirFiles(root string) map[string]string {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil
	}
	out := make(map[string]string)
	_ = filepath.WalkDir(root, func(path string, de fs.DirEntry, walkErr error) error {
		if walkErr != nil || de.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

// ImportDrop validates and installs a ShareBundle into dropsDir/<name>/.
func ImportDrop(dropsDir string, bundleJSON []byte) (*Drop, error) {
	if dropsDir == "" {
		return nil, fmt.Errorf("dropsDir is empty")
	}
	var bundle ShareBundle
	if err := json.Unmarshal(bundleJSON, &bundle); err != nil {
		return nil, fmt.Errorf("invalid .onedrop bundle JSON: %w", err)
	}
	if strings.TrimSpace(bundle.DropMD) == "" {
		return nil, fmt.Errorf("bundle missing drop_md")
	}
	parsed, err := ParseBytes(bundle.Name, "", "", []byte(bundle.DropMD))
	if err != nil {
		return nil, fmt.Errorf("validate imported DROP.md: %w", err)
	}

	targetDir := filepath.Join(dropsDir, parsed.Name)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, fmt.Errorf("create drop dir: %w", err)
	}
	dropPath := filepath.Join(targetDir, "DROP.md")
	if err := os.WriteFile(dropPath, []byte(bundle.DropMD), 0o644); err != nil {
		return nil, fmt.Errorf("write DROP.md: %w", err)
	}

	for rel, content := range bundle.Scripts {
		cleanRel := filepath.Clean(filepath.FromSlash(rel))
		if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
			return nil, fmt.Errorf("unsafe script path %q in bundle", rel)
		}
		dst := filepath.Join(targetDir, "scripts", cleanRel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, []byte(content), 0o755); err != nil {
			return nil, err
		}
	}
	for rel, content := range bundle.References {
		cleanRel := filepath.Clean(filepath.FromSlash(rel))
		if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
			return nil, fmt.Errorf("unsafe reference path %q in bundle", rel)
		}
		dst := filepath.Join(targetDir, "references", cleanRel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			return nil, err
		}
	}
	return ParseFile(dropPath)
}
