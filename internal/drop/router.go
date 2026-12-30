package drop

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var (
	// ErrCycleDetected is returned when after: references form a cycle.
	ErrCycleDetected = errors.New("cycle detected in drop serial chain (after)")
)

var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
	".heic": true,
	".bmp":  true,
	".tiff": true,
}

// ClassifyInput normalizes raw dropped file paths and/or text/clipboard into a typed DropInput.
func ClassifyInput(files []string, text string, source string) DropInput {
	cleanFiles := make([]string, 0, len(files))
	for _, f := range files {
		if s := strings.TrimSpace(f); s != "" {
			cleanFiles = append(cleanFiles, filepath.Clean(s))
		}
	}
	trimmedText := strings.TrimSpace(text)

	if len(cleanFiles) > 0 {
		allImages := true
		for _, f := range cleanFiles {
			if !imageExtensions[strings.ToLower(filepath.Ext(f))] {
				allImages = false
				break
			}
		}
		kind := KindFile
		if allImages {
			kind = KindImage
		}
		summary := filepath.Base(cleanFiles[0])
		if len(cleanFiles) > 1 {
			summary = fmt.Sprintf("%s 等 %d 个文件", summary, len(cleanFiles))
		}
		return DropInput{
			Kind:    kind,
			Files:   cleanFiles,
			Text:    trimmedText,
			Source:  source,
			Summary: summary,
		}
	}

	if strings.HasPrefix(trimmedText, "http://") || strings.HasPrefix(trimmedText, "https://") {
		if !strings.ContainsAny(trimmedText, " \t\n\r") {
			return DropInput{
				Kind:    KindURL,
				Text:    trimmedText,
				Source:  source,
				Summary: compactTextSummary(trimmedText, 42),
			}
		}
	}

	kind := KindText
	if source == "clipboard" && trimmedText != "" {
		kind = KindText
	}
	lines := 0
	if trimmedText != "" {
		lines = strings.Count(trimmedText, "\n") + 1
	}
	summary := compactTextSummary(trimmedText, 36)
	if lines > 1 {
		summary = fmt.Sprintf("%s (%d 行)", compactTextSummary(strings.SplitN(trimmedText, "\n", 2)[0], 22), lines)
	}
	return DropInput{
		Kind:    kind,
		Text:    trimmedText,
		Source:  source,
		Summary: summary,
	}
}

// Route evaluates all enabled drops against input in <1ms and returns ranked MatchResults.
func Route(drops []*Drop, input DropInput) []MatchResult {
	return RouteWithDispatch(drops, input, nil)
}

// RouteWithDispatch evaluates enabled drops against input in <1ms, excluding any manual_only drops declared in spec.
func RouteWithDispatch(drops []*Drop, input DropInput, spec *DispatchSpec) []MatchResult {
	sampleText := input.Text
	if sampleText == "" && len(input.Files) > 0 && input.Kind == KindFile {
		sampleText = readSmallTextSample(input.Files[0], 8192)
	}

	var results []MatchResult
	for _, d := range drops {
		if d == nil || !d.IsEnabled() || !d.Match.HasRules() {
			continue
		}
		if spec != nil && spec.IsManualOnly(d.ID) {
			continue
		}
		ok, bonus, reason := matchSingleDrop(d.Match, input, sampleText)
		if !ok {
			continue
		}
		results = append(results, MatchResult{
			Drop:    d,
			Score:   d.Match.Priority*10 + bonus,
			Reason:  reason,
			AutoRun: d.Match.AutoRun,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].Drop.ID < results[j].Drop.ID
	})
	return results
}

func matchSingleDrop(m MatchRule, input DropInput, sampleText string) (matched bool, bonus int, reason string) {
	// 1. Kind check (when specified).
	if len(m.Kinds) > 0 {
		kindOK := false
		for _, k := range m.Kinds {
			kn := strings.ToLower(strings.TrimSpace(k))
			if kn == string(input.Kind) || (kn == "clipboard" && input.Source == "clipboard" && input.Kind == KindText) || (kn == "file" && input.Kind == KindImage) {
				kindOK = true
				break
			}
		}
		if !kindOK {
			return false, 0, ""
		}
	}

	// 2. URL regex check when input is a URL.
	if input.Kind == KindURL {
		if m.compiledURLRegex != nil {
			if !m.compiledURLRegex.MatchString(input.Text) {
				return false, 0, ""
			}
			return true, 40, "链接规则命中"
		}
		if m.compiledRegex != nil {
			if !m.compiledRegex.MatchString(input.Text) {
				return false, 0, ""
			}
			return true, 40, "链接规则命中"
		}
		if len(m.Extensions) > 0 || strings.TrimSpace(m.FilenameGlob) != "" {
			return false, 0, ""
		}
		return true, 10, "链接命中"
	}

	// 3. Minimum dropped file count check (for batch workflows).
	if m.MinFiles > 0 {
		if len(input.Files) < m.MinFiles {
			return false, 0, ""
		}
		bonus += 25
		if reason == "" {
			reason = fmt.Sprintf("批量 %d 文件", len(input.Files))
		}
	}

	// 4. Extension check (applies to files).
	if len(m.Extensions) > 0 {
		if len(input.Files) == 0 {
			return false, 0, ""
		}
		extOK := false
		matchedExt := ""
		for _, f := range input.Files {
			ext := strings.ToLower(filepath.Ext(f))
			for _, want := range m.Extensions {
				if ext == want {
					extOK = true
					matchedExt = want
					break
				}
			}
			if extOK {
				break
			}
		}
		if !extOK {
			return false, 0, ""
		}
		bonus += 30
		reason = "扩展名 " + matchedExt
	}

	// 3. Filename glob check (supports pipe-separated patterns like "*err*|*.log").
	if globSpec := strings.TrimSpace(m.FilenameGlob); globSpec != "" {
		if len(input.Files) == 0 {
			return false, 0, ""
		}
		patterns := strings.Split(globSpec, "|")
		globOK := false
		for _, f := range input.Files {
			base := strings.ToLower(filepath.Base(f))
			for _, pat := range patterns {
				pat = strings.ToLower(strings.TrimSpace(pat))
				if pat == "" {
					continue
				}
				if ok, _ := filepath.Match(pat, base); ok {
					globOK = true
					break
				}
			}
			if globOK {
				break
			}
		}
		if !globOK {
			return false, 0, ""
		}
		bonus += 25
		if reason == "" {
			reason = "文件名匹配"
		}
	}

	// 4. Minimum lines check.
	if m.MinLines > 0 {
		if sampleText == "" || strings.Count(sampleText, "\n")+1 < m.MinLines {
			return false, 0, ""
		}
		bonus += 10
	}

	// 5. Regex check against text/URL or small text file sample.
	if m.compiledRegex != nil {
		if sampleText == "" || !m.compiledRegex.MatchString(sampleText) {
			return false, 0, ""
		}
		bonus += 40
		if reason == "" {
			reason = "内容规则命中"
		}
	}

	if reason == "" {
		reason = string(input.Kind) + " 命中"
	}
	return true, bonus, reason
}

// ValidateDAG verifies that after: references across drops are acyclic.
func ValidateDAG(drops []*Drop) error {
	byID := make(map[string]*Drop, len(drops))
	for _, d := range drops {
		if d != nil {
			byID[d.ID] = d
		}
	}
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(byID))
	var dfs func(id string) error
	dfs = func(id string) error {
		state[id] = visiting
		if d, ok := byID[id]; ok {
			for _, up := range d.After {
				if _, exists := byID[up]; !exists {
					continue
				}
				if state[up] == visiting {
					return fmt.Errorf("%w: %s -> %s", ErrCycleDetected, id, up)
				}
				if state[up] == unvisited {
					if err := dfs(up); err != nil {
						return err
					}
				}
			}
		}
		state[id] = visited
		return nil
	}
	for id := range byID {
		if state[id] == unvisited {
			if err := dfs(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// BuildPlan expands entryIDs together with all enabled serial downstream dependents (via after:)
// into a topologically layered parallel/serial DAG execution plan.
func BuildPlan(allDrops []*Drop, entryIDs []string, input DropInput) (*Plan, error) {
	if len(entryIDs) == 0 {
		return nil, fmt.Errorf("cannot build empty execution plan")
	}
	byID := make(map[string]*Drop, len(allDrops))
	childrenOf := make(map[string][]*Drop)
	for _, d := range allDrops {
		if d == nil {
			continue
		}
		byID[d.ID] = d
		if d.IsEnabled() {
			for _, up := range d.After {
				childrenOf[up] = append(childrenOf[up], d)
			}
		}
	}

	// Collect reachable subgraph starting from entryIDs.
	included := make(map[string]*Drop)
	queue := make([]string, 0, len(entryIDs))
	validEntries := make([]string, 0, len(entryIDs))
	for _, id := range entryIDs {
		d, ok := byID[id]
		if !ok {
			continue
		}
		if _, dup := included[id]; dup {
			continue
		}
		included[id] = d
		validEntries = append(validEntries, id)
		queue = append(queue, id)
	}
	if len(included) == 0 {
		return nil, fmt.Errorf("no valid entry drops found in %v", entryIDs)
	}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range childrenOf[cur] {
			if _, seen := included[child.ID]; !seen {
				included[child.ID] = child
				queue = append(queue, child.ID)
			}
		}
	}

	// Build nodes and in-degrees restricted to the included subgraph.
	nodes := make(map[string]*PlanNode, len(included))
	inDeg := make(map[string]int, len(included))
	for id, d := range included {
		nodes[id] = &PlanNode{Drop: d}
		inDeg[id] = 0
	}
	for id, d := range included {
		for _, up := range d.After {
			if _, ok := included[up]; ok {
				nodes[id].UpstreamIDs = append(nodes[id].UpstreamIDs, up)
				nodes[up].DownstreamIDs = append(nodes[up].DownstreamIDs, id)
				inDeg[id]++
			}
		}
	}
	for _, n := range nodes {
		sort.Strings(n.UpstreamIDs)
		sort.Strings(n.DownstreamIDs)
	}

	// Kahn's layered topological sort: each layer executes in parallel, layers execute serially.
	var layers [][]string
	placed := 0
	for placed < len(nodes) {
		var layer []string
		for id, deg := range inDeg {
			if deg == 0 {
				layer = append(layer, id)
			}
		}
		if len(layer) == 0 {
			return nil, ErrCycleDetected
		}
		sort.Strings(layer)
		layerIdx := len(layers)
		for _, id := range layer {
			nodes[id].Layer = layerIdx
			inDeg[id] = -1
			placed++
		}
		for _, id := range layer {
			for _, down := range nodes[id].DownstreamIDs {
				inDeg[down]--
			}
		}
		layers = append(layers, layer)
	}

	return &Plan{
		ID:       newPlanID(),
		Input:    input,
		EntryIDs: validEntries,
		Nodes:    nodes,
		Layers:   layers,
	}, nil
}

// BuildStagedPlan constructs a parallel/serial DAG execution plan from dynamic dispatch stages
// (e.g. [["node-a", "node-b"], ["node-c"]]) without requiring static `after:` edits in DROP.md,
// while still honoring static `after:` downstream chains attached to any included node.
func BuildStagedPlan(allDrops []*Drop, stages [][]string, hints map[string]string, input DropInput) (*Plan, error) {
	normStages := NormalizeStages(stages)
	if len(normStages) == 0 {
		return nil, fmt.Errorf("cannot build empty staged execution plan")
	}
	cleanHints := make(map[string]string)
	for k, v := range hints {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck != "" && cv != "" {
			cleanHints[ck] = cv
		}
	}
	if len(normStages) == 1 {
		plan, err := BuildPlan(allDrops, normStages[0], input)
		if err != nil {
			return nil, err
		}
		if len(cleanHints) > 0 {
			plan.NodeHints = cleanHints
		}
		return plan, nil
	}

	byID := make(map[string]*Drop, len(allDrops))
	childrenOf := make(map[string][]*Drop)
	for _, d := range allDrops {
		if d == nil {
			continue
		}
		byID[d.ID] = d
		if d.IsEnabled() {
			for _, up := range d.After {
				childrenOf[up] = append(childrenOf[up], d)
			}
		}
	}

	// Filter stages to valid drops and record explicit stage index for each explicitly scheduled node.
	var validStages [][]string
	stageIdxOf := make(map[string]int)
	included := make(map[string]*Drop)
	var queue []string
	for _, st := range normStages {
		var cur []string
		for _, id := range st {
			if d, ok := byID[id]; ok {
				cur = append(cur, id)
				included[id] = d
			}
		}
		if len(cur) > 0 {
			sIdx := len(validStages)
			for _, id := range cur {
				stageIdxOf[id] = sIdx
				queue = append(queue, id)
			}
			validStages = append(validStages, cur)
		}
	}
	if len(validStages) == 0 {
		return nil, fmt.Errorf("no valid drops found in stages %v", stages)
	}
	if len(validStages) == 1 {
		plan, err := BuildPlan(allDrops, validStages[0], input)
		if err != nil {
			return nil, err
		}
		if len(cleanHints) > 0 {
			plan.NodeHints = cleanHints
		}
		return plan, nil
	}

	// Expand reachable static `after:` downstream nodes not explicitly scheduled earlier.
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range childrenOf[cur] {
			if _, seen := included[child.ID]; !seen {
				included[child.ID] = child
				queue = append(queue, child.ID)
			}
		}
	}

	nodes := make(map[string]*PlanNode, len(included))
	inDeg := make(map[string]int, len(included))
	edgeSeen := make(map[string]bool)
	for id, d := range included {
		nodes[id] = &PlanNode{Drop: d}
		inDeg[id] = 0
	}
	addEdge := func(up, down string) {
		if up == down {
			return
		}
		key := up + "->" + down
		if edgeSeen[key] {
			return
		}
		edgeSeen[key] = true
		nodes[down].UpstreamIDs = append(nodes[down].UpstreamIDs, up)
		nodes[up].DownstreamIDs = append(nodes[up].DownstreamIDs, down)
		inDeg[down]++
	}

	// 1. Dynamic stage-to-stage serial dependencies (stage k-1 -> stage k).
	for sIdx := 1; sIdx < len(validStages); sIdx++ {
		for _, up := range validStages[sIdx-1] {
			for _, down := range validStages[sIdx] {
				addEdge(up, down)
			}
		}
	}
	// 2. Static `after:` dependencies that do not invert explicit stage order.
	for id, d := range included {
		downStage, downExplicit := stageIdxOf[id]
		for _, up := range d.After {
			if _, ok := included[up]; !ok {
				continue
			}
			if upStage, upExplicit := stageIdxOf[up]; downExplicit && upExplicit && upStage >= downStage {
				continue
			}
			addEdge(up, id)
		}
	}

	for _, n := range nodes {
		sort.Strings(n.UpstreamIDs)
		sort.Strings(n.DownstreamIDs)
	}

	var layers [][]string
	placed := 0
	for placed < len(nodes) {
		var layer []string
		for id, deg := range inDeg {
			if deg == 0 {
				layer = append(layer, id)
			}
		}
		if len(layer) == 0 {
			return nil, ErrCycleDetected
		}
		sort.Strings(layer)
		lIdx := len(layers)
		for _, id := range layer {
			nodes[id].Layer = lIdx
			inDeg[id] = -1
			placed++
		}
		for _, id := range layer {
			for _, down := range nodes[id].DownstreamIDs {
				inDeg[down]--
			}
		}
		layers = append(layers, layer)
	}

	var hintsOut map[string]string
	if len(cleanHints) > 0 {
		hintsOut = cleanHints
	}
	return &Plan{
		ID:        newPlanID(),
		Input:     input,
		NodeHints: hintsOut,
		EntryIDs:  append([]string(nil), layers[0]...),
		Nodes:     nodes,
		Layers:    layers,
	}, nil
}

func readSmallTextSample(path string, maxBytes int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, maxBytes)
	n, _ := f.Read(buf)
	if n <= 0 {
		return ""
	}
	sample := buf[:n]
	// Reject binary files (NUL byte).
	for _, b := range sample {
		if b == 0 {
			return ""
		}
	}
	return string(sample)
}

func compactTextSummary(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "空输入"
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

func newPlanID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
