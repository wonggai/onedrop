package drop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// NodeRegistry is the auto-synced ~/.onedrop/registry.yaml catalog read by OneDrop and
// external Agents (Claude / Codex / Grok / Antigravity) to avoid duplicate nodes and
// compose single-node actions into multi-node pipelines via `after:`.
type NodeRegistry struct {
	SchemaVersion int             `yaml:"schema_version"`
	UpdatedAt     string          `yaml:"updated_at"`
	DropsDir      string          `yaml:"drops_dir"`
	Nodes         []RegistryEntry `yaml:"nodes"`
}

// RegistryEntry summarizes one installed DROP.md node in ~/.onedrop/registry.yaml.
type RegistryEntry struct {
	ID          string      `yaml:"id" json:"id"`
	Title       string      `yaml:"title" json:"title"`
	Description string      `yaml:"description,omitempty" json:"description,omitempty"`
	Enabled     bool        `yaml:"enabled" json:"enabled"`
	Engine      string      `yaml:"engine,omitempty" json:"engine,omitempty"`
	Model       string      `yaml:"model,omitempty" json:"model,omitempty"`
	Permission  string      `yaml:"permission,omitempty" json:"permission,omitempty"`
	Task        bool        `yaml:"task,omitempty" json:"task,omitempty"`
	Trigger     string      `yaml:"trigger,omitempty" json:"trigger,omitempty"`
	Kinds       []string    `yaml:"kinds,omitempty" json:"kinds,omitempty"`
	Extensions  []string    `yaml:"extensions,omitempty" json:"extensions,omitempty"`
	After       []string    `yaml:"after,omitempty" json:"after,omitempty"`
	Output      OutputMode  `yaml:"output,omitempty" json:"output,omitempty"`
	Session     SessionMode `yaml:"session,omitempty" json:"session,omitempty"`
	Path        string      `yaml:"path" json:"path"`
}

// BuildRegistry creates a deterministic NodeRegistry snapshot from loaded drops.
func BuildRegistry(dropsDir string, drops []*Drop, now time.Time) NodeRegistry {
	if now.IsZero() {
		now = time.Now()
	}
	entries := make([]RegistryEntry, 0, len(drops))
	for _, d := range drops {
		if d == nil {
			continue
		}
		entries = append(entries, RegistryEntry{
			ID:          d.ID,
			Title:       d.Title,
			Description: d.Description,
			Enabled:     d.IsEnabled(),
			Engine:      d.Engine,
			Model:       d.Model,
			Permission:  d.Permission,
			Task:        d.Task,
			Trigger:     d.MatchBadge(),
			Kinds:       append([]string(nil), d.Match.Kinds...),
			Extensions:  append([]string(nil), d.Match.Extensions...),
			After:       append([]string(nil), d.After...),
			Output:      d.Output,
			Session:     d.Session,
			Path:        d.FilePath,
		})
	}
	return NodeRegistry{
		SchemaVersion: 1,
		UpdatedAt:     now.Format(time.RFC3339),
		DropsDir:      dropsDir,
		Nodes:         entries,
	}
}

// SyncRegistry atomically writes ~/.onedrop/registry.yaml from the current drops slice.
func SyncRegistry(registryPath, dropsDir string, drops []*Drop) error {
	if strings.TrimSpace(registryPath) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(registryPath), 0o755); err != nil {
		return fmt.Errorf("create registry dir: %w", err)
	}
	reg := BuildRegistry(dropsDir, drops, time.Now())
	body, err := yaml.Marshal(reg)
	if err != nil {
		return fmt.Errorf("marshal registry: %w", err)
	}
	header := "# OneDrop Node Registry (auto-synced from ~/.onedrop/drops/*/DROP.md)\n" +
		"# Agents: read this file before creating nodes to avoid duplicates, reuse existing nodes,\n" +
		"# or compose multi-node workflows by referencing upstream IDs in `after:`.\n"
	tmpPath := registryPath + ".tmp"
	if err := os.WriteFile(tmpPath, append([]byte(header), body...), 0o644); err != nil {
		return fmt.Errorf("write registry temp: %w", err)
	}
	return os.Rename(tmpPath, registryPath)
}

// LoadRegistry parses ~/.onedrop/registry.yaml from disk.
func LoadRegistry(registryPath string) (*NodeRegistry, error) {
	data, err := os.ReadFile(registryPath)
	if err != nil {
		return nil, err
	}
	var reg NodeRegistry
	if err := yaml.Unmarshal(data, &reg); err != nil {
		return nil, fmt.Errorf("parse registry.yaml: %w", err)
	}
	return &reg, nil
}

// FindDuplicateOrSimilar checks whether a candidate node collides with an existing node by ID or title.
func FindDuplicateOrSimilar(existing []*Drop, candidateID, candidateTitle string) (*Drop, string) {
	candID := strings.ToLower(strings.TrimSpace(candidateID))
	candTitle := normalizeNodeTitle(candidateTitle)
	for _, d := range existing {
		if d == nil {
			continue
		}
		if candID != "" && strings.EqualFold(strings.TrimSpace(d.ID), candID) {
			return d, fmt.Sprintf("节点 ID %q 已存在（%s）", d.ID, d.Title)
		}
		if candTitle != "" && normalizeNodeTitle(d.Title) == candTitle {
			return d, fmt.Sprintf("已存在同名节点「%s」(%s)", d.Title, d.ID)
		}
	}
	return nil, ""
}

func normalizeNodeTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	repl := strings.NewReplacer(" ", "", "-", "", "_", "", "/", "", "·", "", "：", "", ":", "")
	return repl.Replace(s)
}

// UninstallDrop safely removes d.Dir inside dropsDir and re-syncs registry.yaml immediately.
func UninstallDrop(dropsDir, registryPath string, d *Drop) error {
	if d == nil || strings.TrimSpace(d.Dir) == "" {
		return fmt.Errorf("missing node directory")
	}
	cleanRoot := filepath.Clean(dropsDir)
	cleanDir := filepath.Clean(d.Dir)
	rel, err := filepath.Rel(cleanRoot, cleanDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("refuse uninstalling path outside drops dir: %s", cleanDir)
	}
	if err := os.RemoveAll(cleanDir); err != nil {
		return fmt.Errorf("remove node dir: %w", err)
	}
	remaining, _ := LoadAll(dropsDir)
	return SyncRegistry(registryPath, dropsDir, remaining)
}

// NeighborEntries returns all enabled sibling nodes eligible for post-run next-step suggestions
// after excludeDropID completes, excluding excludeDropID itself and any static `after:` children
// that already run automatically behind excludeDropID.
func NeighborEntries(drops []*Drop, excludeDropID string) []RegistryEntry {
	excl := strings.TrimSpace(excludeDropID)
	out := make([]RegistryEntry, 0, len(drops))
	for _, d := range drops {
		if d == nil || !d.IsEnabled() || d.ID == excl {
			continue
		}
		autoChained := false
		if excl != "" {
			for _, up := range d.After {
				if strings.TrimSpace(up) == excl {
					autoChained = true
					break
				}
			}
		}
		if autoChained {
			continue
		}
		out = append(out, RegistryEntry{
			ID:          d.ID,
			Title:       d.Title,
			Description: d.Description,
			Enabled:     true,
			Engine:      d.Engine,
			Model:       d.Model,
			Permission:  d.Permission,
			Task:        d.Task,
			Trigger:     d.MatchBadge(),
			Kinds:       append([]string(nil), d.Match.Kinds...),
			Extensions:  append([]string(nil), d.Match.Extensions...),
			After:       append([]string(nil), d.After...),
			Output:      d.Output,
			Session:     d.Session,
			Path:        d.FilePath,
		})
	}
	return out
}

// FormatNeighborCatalog formats enabled sibling nodes into a compact 1-line-per-node directory
// (~15-25 tokens per node) for runtime prompt injection.
func FormatNeighborCatalog(drops []*Drop, excludeDropID string) string {
	entries := NeighborEntries(drops, excludeDropID)
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	for i, e := range entries {
		if i > 0 {
			b.WriteByte('\n')
		}
		desc := strings.TrimSpace(e.Description)
		if desc == "" {
			desc = e.Title
		}
		var tags []string
		if len(e.Kinds) > 0 {
			tags = append(tags, "kinds="+strings.Join(e.Kinds, "/"))
		}
		if len(e.Extensions) > 0 {
			tags = append(tags, "ext="+strings.Join(e.Extensions, ","))
		}
		if e.Task {
			tags = append(tags, "direct-task")
		}
		if e.Permission != "" && e.Permission != "readonly" {
			tags = append(tags, "write:"+e.Permission)
		}
		if strings.TrimSpace(e.Path) != "" {
			tags = append(tags, "path="+e.Path)
		}
		meta := ""
		if len(tags) > 0 {
			meta = " [" + strings.Join(tags, "; ") + "]"
		}
		fmt.Fprintf(&b, "- %s (%q): %s%s", e.ID, e.Title, desc, meta)
	}
	return b.String()
}
