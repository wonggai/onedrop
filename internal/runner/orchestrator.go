package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"onedrop/internal/drop"
)

// Orchestrator executes parallel branches and serial DAG chains with zero-trace external CLIs
// and local-only OneDrop run logging (~/.onedrop/logs/).
type Orchestrator struct {
	adapters   map[string]Adapter
	logsDir    string
	runtimeDir string
	sessions   *SessionStore
	metrics    MetricsStore

	mu           sync.Mutex
	opts         RunOptions
	catalog      []*drop.Drop
	dispatchSpec *drop.DispatchSpec
	active       map[string]context.CancelFunc // planID -> cancel
}

// NewOrchestrator constructs an Orchestrator with shell, workflow, and built-in Agent adapters.
func NewOrchestrator(logsDir, runtimeDir string, extra ...Adapter) *Orchestrator {
	sessPath := ""
	if runtimeDir != "" {
		sessPath = filepath.Join(runtimeDir, "sessions.json")
	}
	var metricsStore MetricsStore
	if strings.TrimSpace(logsDir) != "" {
		metricsDir := filepath.Join(filepath.Dir(logsDir), "metrics")
		js := NewJSONLMetricsStore(metricsDir)
		_, _ = js.BackfillFromLogsIfEmpty(logsDir)
		metricsStore = js
	}
	o := &Orchestrator{
		adapters: map[string]Adapter{
			"shell":  NewShellAdapter(),
			"claude": NewClaudeCodeAdapter(),
			"codex":  NewCodexAdapter(),
			"grok":   NewGrokAdapter(),
			"agy":    NewAgyAdapter(),
		},
		logsDir:    logsDir,
		runtimeDir: runtimeDir,
		sessions:   NewSessionStore(sessPath),
		metrics:    metricsStore,
		opts:       RunOptions{DefaultAgent: DefaultAgentID},
		active:     make(map[string]context.CancelFunc),
	}
	o.adapters["workflow"] = NewWorkflowAdapter(o)
	for _, a := range extra {
		if a != nil {
			o.adapters[a.Name()] = a
		}
	}
	return o
}

// MetricsStore returns the orchestrator's active execution metrics ledger (may be nil in headless tests).
func (o *Orchestrator) MetricsStore() MetricsStore {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.metrics
}

// SetMetricsStore replaces the active MetricsStore (primarily for tests).
func (o *Orchestrator) SetMetricsStore(s MetricsStore) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.metrics = s
	o.mu.Unlock()
}

func (o *Orchestrator) recordMetric(m RunMetric) {
	ms := o.MetricsStore()
	if ms == nil {
		return
	}
	_ = ms.Append(m)
}

// ResetSession clears any saved reusable session ID for dropID (and its workflow sub-roles).
func (o *Orchestrator) ResetSession(dropID string) {
	if o != nil && o.sessions != nil {
		o.sessions.Reset(dropID)
	}
}

// SetOptions updates global default agent, model, and external session retention policy.
func (o *Orchestrator) SetOptions(opts RunOptions) {
	if canon, ok := ParseAgentID(opts.DefaultAgent); ok {
		opts.DefaultAgent = canon
	} else {
		opts.DefaultAgent = DefaultAgentID
	}
	o.mu.Lock()
	o.opts = opts
	o.mu.Unlock()
}

// Options returns a snapshot of current global RunOptions.
func (o *Orchestrator) Options() RunOptions {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.opts
}

// SetCatalog hot-updates the in-memory installed node catalog and DISPATCH.md guardrails
// so single-node and workflow executions can suggest valid neighbor nodes with zero disk I/O.
func (o *Orchestrator) SetCatalog(drops []*drop.Drop, spec *drop.DispatchSpec) {
	o.mu.Lock()
	if len(drops) > 0 {
		cp := make([]*drop.Drop, len(drops))
		copy(cp, drops)
		o.catalog = cp
	} else {
		o.catalog = nil
	}
	o.dispatchSpec = spec
	o.mu.Unlock()
}

func (o *Orchestrator) resolveCatalog(d *drop.Drop) ([]*drop.Drop, *drop.DispatchSpec) {
	o.mu.Lock()
	cat := o.catalog
	spec := o.dispatchSpec
	o.mu.Unlock()
	if len(cat) > 0 {
		return cat, spec
	}
	if d != nil && strings.TrimSpace(d.Dir) != "" {
		dropsDir := filepath.Dir(d.Dir)
		if loaded, _ := drop.LoadAll(dropsDir); len(loaded) > 0 {
			if spec == nil {
				spec = drop.LoadDispatchFile(drop.DispatchFilePath(dropsDir))
			}
			return loaded, spec
		}
	}
	return nil, spec
}

// CancelPlan stops all running chips belonging to planID (<200ms PGID termination).
func (o *Orchestrator) CancelPlan(planID string) {
	o.mu.Lock()
	cancel := o.active[planID]
	o.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// CancelAll terminates every active DAG plan.
func (o *Orchestrator) CancelAll() {
	o.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(o.active))
	for _, c := range o.active {
		cancels = append(cancels, c)
	}
	o.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

// RunPlan asynchronously executes a layered parallel/serial DAG plan and streams NodeUpdate events.
func (o *Orchestrator) RunPlan(plan *drop.Plan, onUpdate func(NodeUpdate)) string {
	if plan == nil || len(plan.Nodes) == 0 {
		return ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	o.mu.Lock()
	o.active[plan.ID] = cancel
	o.mu.Unlock()

	go o.executePlan(ctx, cancel, plan, onUpdate)
	return plan.ID
}

// RunPlanSync synchronously executes a layered DAG plan under parentCtx (canceling PGID subprocesses on ctx cancel).
func (o *Orchestrator) RunPlanSync(parentCtx context.Context, plan *drop.Plan, onUpdate func(NodeUpdate)) {
	if plan == nil || len(plan.Nodes) == 0 {
		return
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	o.mu.Lock()
	o.active[plan.ID] = cancel
	o.mu.Unlock()

	o.executePlan(ctx, cancel, plan, onUpdate)
}

type nodeOutcome struct {
	status Status
	result DropResult
}

func (o *Orchestrator) executePlan(ctx context.Context, cancel context.CancelFunc, plan *drop.Plan, onUpdate func(NodeUpdate)) {
	defer cancel()
	defer func() {
		o.mu.Lock()
		delete(o.active, plan.ID)
		o.mu.Unlock()
	}()

	// Materialize long input text to a temporary file so scripts & agents never suffer arg/env truncation.
	inputFile := ""
	if len(plan.Input.Files) > 0 {
		inputFile = plan.Input.Files[0]
	} else if strings.TrimSpace(plan.Input.Text) != "" && o.runtimeDir != "" {
		_ = os.MkdirAll(o.runtimeDir, 0o755)
		clipPath := filepath.Join(o.runtimeDir, "input-"+plan.ID+".txt")
		if err := os.WriteFile(clipPath, []byte(plan.Input.Text), 0o600); err == nil {
			inputFile = clipPath
		}
	}

	// Emit initial waiting status for downstream serial nodes so the Optical Logic Board immediately
	// highlights the full planned circuit (running Layer 0 + waiting Layer 1..N).
	for layerIdx, ids := range plan.Layers {
		if layerIdx == 0 {
			continue
		}
		for _, id := range ids {
			if onUpdate != nil {
				onUpdate(NodeUpdate{
					PlanID: plan.ID,
					DropID: id,
					Layer:  layerIdx,
					Status: StatusWaiting,
				})
			}
		}
	}

	var (
		mu       sync.Mutex
		outcomes = make(map[string]nodeOutcome, len(plan.Nodes))
	)

	// Execute layer by layer: all nodes in a layer run in parallel; next layer starts once upstream completes.
	for layerIdx, ids := range plan.Layers {
		if ctx.Err() != nil {
			for _, id := range ids {
				if onUpdate != nil {
					onUpdate(NodeUpdate{PlanID: plan.ID, DropID: id, Layer: layerIdx, Status: StatusCanceled, Error: "已取消"})
				}
			}
			continue
		}

		var wg sync.WaitGroup
		for _, dropID := range ids {
			node := plan.Nodes[dropID]
			if node == nil || node.Drop == nil {
				continue
			}

			// Check upstream serial dependencies.
			mu.Lock()
			blockedBy := ""
			var prevOutputs []string
			prevFile := ""
			for _, upID := range node.UpstreamIDs {
				up, ok := outcomes[upID]
				if !ok || (up.status != StatusPass && up.status != StatusWarn) {
					blockedBy = upID
					break
				}
				txt := strings.TrimSpace(up.result.Content)
				if txt == "" {
					txt = up.result.Headline
				}
				if txt != "" {
					prevOutputs = append(prevOutputs, fmt.Sprintf("[%s] %s", upID, txt))
				}
				if prevFile == "" && len(up.result.OutputFiles) > 0 {
					prevFile = up.result.OutputFiles[0]
				}
			}
			if layerIdx == 0 {
				if len(prevOutputs) == 0 && strings.TrimSpace(plan.InitialPrevOutput) != "" {
					prevOutputs = append(prevOutputs, strings.TrimSpace(plan.InitialPrevOutput))
				}
				if prevFile == "" && strings.TrimSpace(plan.InitialPrevFile) != "" {
					prevFile = strings.TrimSpace(plan.InitialPrevFile)
				}
			}
			mu.Unlock()

			if blockedBy != "" {
				mu.Lock()
				outcomes[dropID] = nodeOutcome{status: StatusBlocked}
				mu.Unlock()
				optsSnap := o.Options()
				o.recordMetric(RunMetric{
					TS:        time.Now(),
					PlanID:    plan.ID,
					DropID:    dropID,
					DropTitle: node.Drop.Title,
					Kind:      "node",
					Engine:    ResolveEngine(node.Drop, optsSnap),
					Model:     ResolveModel(node.Drop, optsSnap),
					Status:    string(StatusBlocked),
					Trigger:   string(plan.Input.Source),
				})
				if onUpdate != nil {
					onUpdate(NodeUpdate{
						PlanID: plan.ID,
						DropID: dropID,
						Layer:  layerIdx,
						Status: StatusBlocked,
						Error:  "上游 " + blockedBy + " 未通过，串行已阻断",
					})
				}
				continue
			}

			wg.Add(1)
			go func(n *drop.PlanNode, lIdx int, prevOut, pFile string) {
				defer wg.Done()
				st, res := o.runSingleNode(ctx, plan, n, lIdx, inputFile, prevOut, pFile, onUpdate)
				mu.Lock()
				outcomes[n.Drop.ID] = nodeOutcome{status: st, result: res}
				mu.Unlock()
			}(node, layerIdx, strings.Join(prevOutputs, "\n\n"), prevFile)
		}
		wg.Wait()
	}
}

func (o *Orchestrator) runSingleNode(
	parentCtx context.Context,
	plan *drop.Plan,
	node *drop.PlanNode,
	layerIdx int,
	inputFile, prevOutput, prevFile string,
	onUpdate func(NodeUpdate),
) (Status, DropResult) {
	d := node.Drop
	runID := newHex(5)
	sessionID := newUUIDv4()
	started := time.Now()

	opts := o.Options()
	engineName := ResolveEngine(d, opts)
	model := ResolveModel(d, opts)
	perm := ResolvePermission(d, opts)
	sessionMode := ResolveSessionMode(d, opts)
	keepSession := sessionMode == drop.SessionKeep || sessionMode == drop.SessionContinue

	var resumeSID string
	sessionTurn := 1
	if sessionMode == drop.SessionContinue && !d.IsShell() && !d.IsWorkflow() && o.sessions != nil {
		resumeSID, sessionTurn = o.sessions.Lookup(d.ID, engineName, d.SessionReset, started)
	}

	var sidMu sync.Mutex
	capturedSID := resumeSID
	setCapturedSID := func(sid string) {
		if strings.TrimSpace(sid) == "" {
			return
		}
		sidMu.Lock()
		capturedSID = strings.TrimSpace(sid)
		sidMu.Unlock()
	}
	getCapturedSID := func() string {
		sidMu.Lock()
		defer sidMu.Unlock()
		return capturedSID
	}

	emit := func(u NodeUpdate) {
		u.PlanID = plan.ID
		u.RunID = runID
		u.DropID = d.ID
		u.Layer = layerIdx
		u.Elapsed = time.Since(started)
		u.AgentUsed = engineName
		u.ModelUsed = model
		u.SessionMode = sessionMode
		u.SessionID = getCapturedSID()
		u.SessionTurn = sessionTurn
		if onUpdate != nil {
			onUpdate(u)
		}
	}

	adapter, ok := o.adapters[engineName]
	if !ok {
		res := DropResult{
			Passed:        false,
			Status:        "fail",
			Headline:      fmt.Sprintf("未注册引擎 %q", engineName),
			FailureReason: fmt.Sprintf("adapter %q not registered", engineName),
		}
		emit(NodeUpdate{Status: StatusFail, Result: &res, Error: res.FailureReason})
		return StatusFail, res
	}

	timeout := time.Duration(d.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	outDir := ""
	if o.runtimeDir != "" {
		outDir = filepath.Join(o.runtimeDir, "artifacts", plan.ID+"-"+d.ID)
		_ = os.MkdirAll(outDir, 0o755)
	}
	workDir := o.resolveWorkDir(d, plan.Params, opts, inputFile)

	var cleanupWT func()
	if perm != "" && perm != "readonly" && d.Isolation == "worktree" && workDir != "" {
		wt, clean, wtErr := PrepareWorktree(ctx, workDir, runID)
		if wtErr != nil {
			res := DropResult{
				Passed:        false,
				Status:        "fail",
				Headline:      "创建隔离 worktree 失败",
				FailureReason: wtErr.Error(),
			}
			emit(NodeUpdate{Status: StatusFail, Result: &res, Error: wtErr.Error()})
			return StatusFail, res
		}
		workDir = wt
		cleanupWT = clean
		defer func() {
			if cleanupWT != nil {
				cleanupWT()
			}
		}()
	}

	dispatchHint := ""
	if len(plan.NodeHints) > 0 {
		dispatchHint = strings.TrimSpace(plan.NodeHints[d.ID])
	}

	nodeInput := plan.Input
	nodeInputFile := inputFile
	nodeInputText := plan.Input.Text
	if len(plan.NodeInputs) > 0 {
		if overrideTxt, ok := plan.NodeInputs[d.ID]; ok && strings.TrimSpace(overrideTxt) != "" {
			nodeInputText = strings.TrimSpace(overrideTxt)
			nodeInput = drop.ClassifyInput(plan.Input.Files, nodeInputText, plan.Input.Source)
			if len(plan.Input.Files) == 0 && o.runtimeDir != "" {
				_ = os.MkdirAll(o.runtimeDir, 0o755)
				perNodeClip := filepath.Join(o.runtimeDir, fmt.Sprintf("input-%s-%s.txt", plan.ID, d.ID))
				if err := os.WriteFile(perNodeClip, []byte(nodeInputText), 0o600); err == nil {
					nodeInputFile = perNodeClip
				}
			}
		}
	}

	catDrops, catSpec := o.resolveCatalog(d)
	var neighborEntries []drop.RegistryEntry
	neighborCatalog := ""
	registryPath := ""
	if d != nil && strings.TrimSpace(d.Dir) != "" {
		candReg := filepath.Join(filepath.Dir(filepath.Dir(d.Dir)), "registry.yaml")
		if _, err := os.Stat(candReg); err == nil {
			registryPath = candReg
		}
	}
	if d.AllowsSuggestNext() && len(catDrops) > 0 {
		neighborEntries = drop.NeighborEntries(catDrops, d.ID)
		neighborCatalog = drop.FormatNeighborCatalog(catDrops, d.ID)
	}

	var (
		usageMu sync.Mutex
		wfUsage TokenUsage
	)

	req := RunRequest{
		PlanID:          plan.ID,
		RunID:           runID,
		Drop:            d,
		Input:           nodeInput,
		InputFile:       nodeInputFile,
		InputText:       nodeInputText,
		DispatchHint:    dispatchHint,
		PrevOutput:      prevOutput,
		PrevFile:        prevFile,
		OutDir:          outDir,
		WorkDir:         workDir,
		SessionID:       sessionID,
		ResumeSessionID: resumeSID,
		Model:           model,
		Permission:      perm,
		KeepSession:     keepSession,
		Params:          plan.Params,
		Vars:            cloneStringMap(opts.Vars),
		RegistryPath:    registryPath,
		NeighborCatalog: neighborCatalog,
		NeighborEntries: neighborEntries,
		OnSubAgent: func(ev SubAgentEvent) {
			evCopy := ev
			emit(NodeUpdate{Status: StatusRunning, SubAgent: &evCopy})
		},
		OnSessionID: setCapturedSID,
		OnUsage: func(u TokenUsage) {
			usageMu.Lock()
			wfUsage.Add(u)
			usageMu.Unlock()
		},
	}

	var (
		stepsMu sync.Mutex
		steps   []StepEvent
	)
	recordStep := func(s StepEvent) {
		stepsMu.Lock()
		steps = append(steps, s)
		stepsMu.Unlock()
		emit(NodeUpdate{Status: StatusRunning, Step: &s})
	}

	emit(NodeUpdate{Status: StatusRunning})
	modelDesc := model
	if modelDesc == "" {
		switch engineName {
		case "shell":
			modelDesc = "0-Token"
		case "workflow":
			modelDesc = "多Agent编排"
		default:
			modelDesc = "默认模型"
		}
	}
	if resumeSID != "" {
		recordStep(StepEvent{At: 0, Text: fmt.Sprintf("续聊第 %d 轮 · %s · %s", sessionTurn, engineName, modelDesc)})
	} else {
		recordStep(StepEvent{At: 0, Text: fmt.Sprintf("启动 %s · %s", engineName, modelDesc)})
	}

	var totalUsage TokenUsage
	outBytes, rawLog, execErr := adapter.Run(ctx, req, recordStep)
	if engineName != "workflow" && engineName != "shell" {
		totalUsage.Add(ExtractUsageFromRawLog(rawLog))
	}
	// Self-healing fallback: if resuming an external session failed (e.g. deleted externally), retry fresh once.
	if execErr != nil && req.ResumeSessionID != "" && !errors.Is(parentCtx.Err(), context.Canceled) {
		recordStep(StepEvent{At: time.Since(started), Text: "旧会话已失效，自动新开会话重试"})
		if o.sessions != nil {
			o.sessions.Reset(d.ID)
		}
		sessionTurn = 1
		req.ResumeSessionID = ""
		req.SessionID = newUUIDv4()
		setCapturedSID("")
		outBytes, rawLog, execErr = adapter.Run(ctx, req, recordStep)
		if engineName != "workflow" && engineName != "shell" {
			totalUsage.Add(ExtractUsageFromRawLog(rawLog))
		}
	}
	if engineName == "workflow" {
		usageMu.Lock()
		totalUsage = wfUsage
		usageMu.Unlock()
	}
	elapsed := time.Since(started)
	if errors.Is(parentCtx.Err(), context.Canceled) {
		o.recordMetric(RunMetric{
			TS:         time.Now(),
			PlanID:     plan.ID,
			RunID:      runID,
			DropID:     d.ID,
			DropTitle:  d.Title,
			Kind:       "node",
			Engine:     engineName,
			Model:      model,
			Status:     string(StatusCanceled),
			DurationMs: elapsed.Milliseconds(),
			Usage:      totalUsage,
			Trigger:    string(plan.Input.Source),
		})
		emit(NodeUpdate{Status: StatusCanceled, Error: "已手动停止"})
		return StatusCanceled, DropResult{Status: "fail", FailureReason: "canceled"}
	}
	if execErr == nil && sessionMode == drop.SessionContinue && !d.IsShell() && !d.IsWorkflow() && o.sessions != nil {
		finalSID := getCapturedSID()
		if finalSID == "" {
			finalSID = req.SessionID
		}
		if finalSID != "" {
			setCapturedSID(finalSID)
			o.sessions.Record(d.ID, engineName, finalSID, sessionTurn, time.Now())
		}
	}

	res := EvaluateResult(ctx, d, workDir, outBytes, execErr, RequestEnv(req))
	// 瞬时故障降级兜底：CLI 以裸 error result + 空输出收尾（如模型 API 瞬时报错）但本次已执行
	// 真实工具操作时，把硬 FAIL 降级为 WARN——timeline/日志/worktree 现场已保留，工作状态可见可恢复。
	stepsMu.Lock()
	toolStepCount := 0
	for _, st := range steps {
		if st.At > 0 {
			toolStepCount++
		}
	}
	stepsMu.Unlock()
	if downgraded, applied := DowngradeTransientAgentError(res, execErr, len(outBytes), toolStepCount, d.Mode == drop.ModeVerified); applied {
		res = downgraded
		recordStep(StepEvent{At: time.Since(started), Text: "瞬时故障降级为 WARN（现场已保留）"})
	}
	if len(res.Suggestions) > 0 {
		res.Suggestions = FilterAndGuardSuggestions(res.Suggestions, d, req.InputText, catDrops, catSpec)
	}
	if cleanupWT != nil && outDir != "" {
		if patchPath, dirtyCnt := CaptureWorktreePatch(workDir, outDir, d.ID, runID); patchPath != "" {
			recordStep(StepEvent{At: time.Since(started), Text: fmt.Sprintf("归档 worktree 补丁 (%d 文件)", dirtyCnt)})
			res.OutputFiles = append(res.OutputFiles, patchPath)
			res.Links = append(res.Links, ArtifactLink{Label: fmt.Sprintf("Worktree Diff (%d)", dirtyCnt), Value: patchPath})
		}
		cleanupWT()
		cleanupWT = nil
	}
	stepsMu.Lock()
	stepsCopy := append([]StepEvent(nil), steps...)
	stepsMu.Unlock()

	logPath, _ := WriteRunLogWithMetrics(o.logsDir, req, engineName, model, keepSession, res, stepsCopy, rawLog, elapsed, totalUsage)
	rawTail := strings.TrimSpace(tailString(strings.TrimSpace(rawLog), 1200))

	finalStatus := StatusFail
	if res.Passed {
		finalStatus = StatusPass
		if res.Status == "warn" {
			finalStatus = StatusWarn
		}
	}
	o.recordMetric(RunMetric{
		TS:         time.Now(),
		PlanID:     plan.ID,
		RunID:      runID,
		DropID:     d.ID,
		DropTitle:  d.Title,
		Kind:       "node",
		Engine:     engineName,
		Model:      model,
		Status:     string(finalStatus),
		DurationMs: elapsed.Milliseconds(),
		Usage:      totalUsage,
		Trigger:    string(plan.Input.Source),
	})

	if res.Passed {
		emit(NodeUpdate{
			Status:  finalStatus,
			Result:  &res,
			LogPath: logPath,
			RawTail: rawTail,
		})
		return finalStatus, res
	}
	emit(NodeUpdate{
		Status:  StatusFail,
		Result:  &res,
		LogPath: logPath,
		RawTail: rawTail,
		Error:   res.FailureReason,
	})
	return StatusFail, res
}

type forgedBundle struct {
	Action     string            `json:"action,omitempty"`      // "create" (default) | "reuse"
	ExistingID string            `json:"existing_id,omitempty"` // populated when action == "reuse"
	Reason     string            `json:"reason,omitempty"`      // concise explanation when reusing
	Name       string            `json:"name"`
	DropMD     string            `json:"drop_md"`
	Scripts    map[string]string `json:"scripts,omitempty"`
	References map[string]string `json:"references,omitempty"`
}

// DuplicateNodeError is returned by ForgeDrop when the requested node duplicates an already
// registered node in ~/.onedrop/registry.yaml, allowing the UI to focus the existing node instead.
type DuplicateNodeError struct {
	Existing *drop.Drop
	Reason   string
}

func (e *DuplicateNodeError) Error() string {
	if e == nil {
		return "duplicate node"
	}
	if strings.TrimSpace(e.Reason) != "" {
		return e.Reason
	}
	if e.Existing != nil {
		return fmt.Sprintf("已存在相似节点「%s」(%s)", e.Existing.Title, e.Existing.ID)
	}
	return "已存在相似节点"
}

const forgeSchemaJSON = `{"type":"object","properties":{"action":{"type":"string","enum":["create","reuse"]},"existing_id":{"type":"string"},"reason":{"type":"string"},"name":{"type":"string"},"drop_md":{"type":"string"},"scripts":{"type":"object","additionalProperties":{"type":"string"}},"references":{"type":"object","additionalProperties":{"type":"string"}}},"required":["action"]}`

const decideSchemaJSON = `{"type":"object","properties":{"action":{"type":"string","enum":["run","none"]},"node_ids":{"type":"array","items":{"type":"string"}},"stages":{"type":"array","items":{"type":"array","items":{"type":"string"}}},"hints":{"type":"object","additionalProperties":{"type":"string"}},"confirm":{"type":"boolean"},"reason":{"type":"string"}},"required":["action","reason"]}`

const refineDispatchSchemaJSON = `{"type":"object","properties":{"dispatch_md":{"type":"string"},"summary":{"type":"string"}},"required":["dispatch_md"]}`

func resolveDecisionEngine(opts RunOptions) (engine, model string) {
	if canon, ok := ParseAgentID(opts.DecisionAgent); ok {
		return canon, strings.TrimSpace(opts.DecisionModel)
	}
	return ResolveEngine(nil, opts), strings.TrimSpace(opts.Model)
}

// DecideNodes invokes the Smart Dispatch Agent (zero-trace) to inspect incoming files or
// clipboard text against ~/.onedrop/registry.yaml and learned user corrections.
func (o *Orchestrator) DecideNodes(ctx context.Context, dropsDir string, drops []*drop.Drop, input drop.DropInput) (*DecisionResult, error) {
	return o.DecideNodesWithFeedback(ctx, dropsDir, drops, input, nil, "")
}

// DecideNodesWithFeedback extends DecideNodes with optional prior rejected suggestion & 1-sentence
// user correction so the Smart Dispatch Agent can immediately re-route on error and respect
// persistent preferences stored in ~/.onedrop/dispatch_feedback.yaml.
func (o *Orchestrator) DecideNodesWithFeedback(
	ctx context.Context,
	dropsDir string,
	drops []*drop.Drop,
	input drop.DropInput,
	prevNodeIDs []string,
	correctionHint string,
) (*DecisionResult, error) {
	dispatchSpec := drop.LoadDispatchFile(drop.DispatchFilePath(dropsDir))

	var enabled []*drop.Drop
	enabledByID := make(map[string]*drop.Drop, len(drops))
	for _, d := range drops {
		if d != nil && d.IsEnabled() && !dispatchSpec.IsManualOnly(d.ID) {
			enabled = append(enabled, d)
			enabledByID[d.ID] = d
		}
	}
	if len(enabled) == 0 {
		return &DecisionResult{Action: "none", Reason: "当前没有可自动调度的已启用节点"}, nil
	}

	opts := o.Options()
	agentName, model := resolveDecisionEngine(opts)
	adapter, ok := o.adapters[agentName]
	if !ok {
		return nil, fmt.Errorf("dispatch agent adapter %q unavailable", agentName)
	}

	var prompt strings.Builder
	prompt.WriteString("You are OneDrop's Smart Dispatch & Orchestration Router. Decide which registered node(s) — and in what parallel/serial stages — should handle the user's incoming input.\n")
	prompt.WriteString("Registered enabled nodes (~/.onedrop/registry.yaml):\n```yaml\n")
	prompt.WriteString(formatRegistryForPrompt(dropsDir, enabled))
	prompt.WriteString("\n```\n")
	if flowsText := dispatchSpec.FormatFlowsForPrompt(); flowsText != "" {
		prompt.WriteString("\nUser-defined named orchestration flows (~/.onedrop/DISPATCH.md):\n```yaml\n")
		prompt.WriteString(flowsText)
		prompt.WriteString("\n```\n")
	}
	if dropsDir != "" {
		fbPath := filepath.Join(filepath.Dir(dropsDir), "dispatch_feedback.yaml")
		if fbText := drop.FormatFeedbackForPrompt(drop.LoadDispatchFeedback(fbPath), 12); fbText != "" {
			prompt.WriteString("\nHistorical user routing corrections (~/.onedrop/dispatch_feedback.yaml — MUST strongly respect these learned preferences):\n```yaml\n")
			prompt.WriteString(fbText)
			prompt.WriteString("\n```\n")
		}
	}
	if baseRules := strings.TrimSpace(dispatchSpec.DefaultMD); baseRules != "" {
		prompt.WriteString("\nBaseline universal dispatch rules:\n")
		prompt.WriteString(baseRules)
		prompt.WriteByte('\n')
	}
	if dispatchSpec.IsCustom && strings.TrimSpace(dispatchSpec.RulesBody) != "" {
		prompt.WriteString("\nUser custom dispatch & orchestration policy (~/.onedrop/DISPATCH.md — HIGHEST PRIORITY, overrides baseline preferences on conflict):\n")
		prompt.WriteString(strings.TrimSpace(dispatchSpec.RulesBody))
		prompt.WriteByte('\n')
	}
	prompt.WriteString("\nIncoming input:\n")
	fmt.Fprintf(&prompt, "- source: %s\n- kind: %s\n- summary: %s\n", input.Source, input.Kind, input.Summary)
	if len(input.Files) > 0 {
		prompt.WriteString("- files:\n")
		for _, f := range input.Files {
			fmt.Fprintf(&prompt, "  - %s\n", filepath.Base(f))
		}
		if input.Kind != drop.KindImage {
			if info, err := os.Stat(input.Files[0]); err == nil && !info.IsDir() && info.Size() > 0 && info.Size() < 2*1024*1024 {
				if raw, err := os.ReadFile(input.Files[0]); err == nil && isLikelyText(raw) {
					if sample := truncateStr(strings.TrimSpace(string(raw)), 1000); sample != "" {
						prompt.WriteString("- file_sample:\n```\n" + sample + "\n```\n")
					}
				}
			}
		}
	}
	if txt := strings.TrimSpace(input.Text); txt != "" {
		prompt.WriteString("- text_content:\n```\n" + truncateStr(txt, 1500) + "\n```\n")
	}
	if hint := strings.TrimSpace(correctionHint); hint != "" {
		prompt.WriteString("\nUser correction on previous suggestion (HIGHEST PRIORITY):\n")
		if len(prevNodeIDs) > 0 {
			fmt.Fprintf(&prompt, "- Previous rejected suggestion: [%s]\n", strings.Join(prevNodeIDs, ", "))
		}
		fmt.Fprintf(&prompt, "- User correction: %s\n", hint)
	}
	prompt.WriteString(`
Output contract:
- Pick ONLY node IDs that exist in the registered list above.
- Single node: set stages: [["node-a"]] and node_ids: ["node-a"] (downstream nodes already linked via static after: run automatically).
- Parallel independent nodes: set stages: [["node-a", "node-b"]] and node_ids: ["node-a", "node-b"].
- Dynamic multi-stage serial pipeline (when step 2 depends on step 1's output): set stages: [["node-a"], ["node-b"]] and node_ids: ["node-a", "node-b"]; optionally populate hints: {"node-b": "concise focus for this step"}.
- Set confirm: true ONLY when user intent is ambiguous toward a mutating/release/push node or custom policy requests confirmation; otherwise confirm: false.
- If NO registered node fits this input, return {"action":"none","node_ids":[],"stages":[],"reason":"简短中文说明缺少什么能力的节点"}.
- Keep reason concise in plain Chinese (<= 24 chars).
Return ONLY valid JSON: {"action":"run"|"none","node_ids":["..."],"stages":[["..."]],"hints":{},"confirm":false,"reason":"..."}.
`)

	synthetic := &drop.Drop{
		ID:         "platform-decision",
		Name:       "platform-decision",
		Title:      "智能调度",
		Mode:       drop.ModeQuick,
		Permission: "readonly",
		MCP:        "none",
		TimeoutSec: 45,
		Process:    prompt.String(),
	}
	// Smart Dispatch is an internal router and must never pollute external CLI session history,
	// regardless of the user's global keep_session preference.
	const keepSession = false
	req := RunRequest{
		PlanID:         "decide",
		RunID:          newHex(4),
		Drop:           synthetic,
		Input:          input,
		InputText:      input.Text,
		WorkDir:        o.defaultWorkDir(opts),
		SessionID:      newUUIDv4(),
		Model:          model,
		KeepSession:    keepSession,
		SchemaOverride: decideSchemaJSON,
	}
	if len(input.Files) > 0 {
		req.InputFile = input.Files[0]
	}

	started := time.Now()
	modelDesc := model
	if modelDesc == "" {
		modelDesc = "默认模型"
	}
	steps := []StepEvent{{At: 0, Text: fmt.Sprintf("启动智能调度 · %s · %s", agentName, modelDesc)}}
	var stepsMu sync.Mutex
	onStep := func(ev StepEvent) {
		stepsMu.Lock()
		steps = append(steps, ev)
		stepsMu.Unlock()
	}

	raw, rawLog, err := adapter.Run(ctx, req, onStep)
	elapsed := time.Since(started)
	usage := ExtractUsageFromRawLog(rawLog)
	stepsMu.Lock()
	steps = append(steps, StepEvent{At: elapsed, Text: "调度分析完成"})
	stepsCopy := append([]StepEvent(nil), steps...)
	stepsMu.Unlock()

	if err != nil {
		logRes := DropResult{
			Passed:        false,
			Status:        "fail",
			Headline:      "智能调度失败",
			FailureReason: err.Error(),
		}
		_, _ = WriteRunLogWithMetrics(o.logsDir, req, agentName, model, keepSession, logRes, stepsCopy, rawLog, elapsed, usage)
		o.recordMetric(RunMetric{
			TS:         time.Now(),
			PlanID:     req.PlanID,
			RunID:      req.RunID,
			DropID:     synthetic.ID,
			DropTitle:  synthetic.Title,
			Kind:       "decision",
			Engine:     agentName,
			Model:      model,
			Status:     "fail",
			DurationMs: elapsed.Milliseconds(),
			Usage:      usage,
			Trigger:    string(input.Source),
		})
		return nil, fmt.Errorf("decision agent failed: %w", err)
	}
	var res DecisionResult
	if err := json.Unmarshal(extractJSONObject(raw), &res); err != nil {
		logRes := DropResult{
			Passed:        false,
			Status:        "fail",
			Headline:      "智能调度返回格式无效",
			Content:       strings.TrimSpace(string(raw)),
			FailureReason: err.Error(),
		}
		_, _ = WriteRunLogWithMetrics(o.logsDir, req, agentName, model, keepSession, logRes, stepsCopy, rawLog, elapsed, usage)
		o.recordMetric(RunMetric{
			TS:         time.Now(),
			PlanID:     req.PlanID,
			RunID:      req.RunID,
			DropID:     synthetic.ID,
			DropTitle:  synthetic.Title,
			Kind:       "decision",
			Engine:     agentName,
			Model:      model,
			Status:     "fail",
			DurationMs: elapsed.Milliseconds(),
			Usage:      usage,
			Trigger:    string(input.Source),
		})
		return nil, fmt.Errorf("invalid decision JSON: %w", err)
	}
	res.Action = strings.ToLower(strings.TrimSpace(res.Action))
	res.Reason = strings.TrimSpace(res.Reason)

	var validStages [][]string
	for _, stage := range res.Stages {
		var cur []string
		for _, rawID := range stage {
			clean := strings.TrimSpace(rawID)
			if clean != "" && enabledByID[clean] != nil {
				cur = append(cur, clean)
			}
		}
		if len(cur) > 0 {
			validStages = append(validStages, cur)
		}
	}
	validStages = drop.NormalizeStages(validStages)

	if len(validStages) == 0 && len(res.NodeIDs) > 0 {
		seen := make(map[string]bool)
		var singleStage []string
		for _, id := range res.NodeIDs {
			clean := strings.TrimSpace(id)
			if clean != "" && !seen[clean] && enabledByID[clean] != nil {
				seen[clean] = true
				singleStage = append(singleStage, clean)
			}
		}
		if len(singleStage) > 0 {
			validStages = [][]string{singleStage}
		}
	}

	res.Stages = validStages
	res.NodeIDs = drop.FlatStageIDs(validStages)
	if len(res.Hints) > 0 {
		inPlan := make(map[string]bool, len(res.NodeIDs))
		for _, id := range res.NodeIDs {
			inPlan[id] = true
		}
		cleanHints := make(map[string]string)
		for k, v := range res.Hints {
			ck := strings.TrimSpace(k)
			cv := strings.TrimSpace(v)
			if inPlan[ck] && cv != "" {
				cleanHints[ck] = cv
			}
		}
		if len(cleanHints) > 0 {
			res.Hints = cleanHints
		} else {
			res.Hints = nil
		}
	}
	if len(res.NodeIDs) == 0 {
		res.Action = "none"
		res.Stages = nil
		res.Confirm = false
	} else {
		res.Action = "run"
		if dispatchSpec.RequiresConfirm(res.NodeIDs) {
			res.Confirm = true
		}
	}

	logRes := DropResult{
		Passed:   true,
		Status:   "pass",
		Metric:   res.Action,
		Headline: "智能调度未命中合适节点",
		Content:  strings.TrimSpace(string(raw)),
	}
	if res.Action == "run" {
		var stageLabels []string
		for _, st := range res.Stages {
			stageLabels = append(stageLabels, strings.Join(st, " + "))
		}
		logRes.Headline = "智能调度 → " + strings.Join(stageLabels, " → ")
	}
	if res.Reason != "" {
		logRes.Summary = []string{res.Reason}
	}
	_, _ = WriteRunLogWithMetrics(o.logsDir, req, agentName, model, keepSession, logRes, stepsCopy, rawLog, elapsed, usage)
	o.recordMetric(RunMetric{
		TS:         time.Now(),
		PlanID:     req.PlanID,
		RunID:      req.RunID,
		DropID:     synthetic.ID,
		DropTitle:  synthetic.Title,
		Kind:       "decision",
		Engine:     agentName,
		Model:      model,
		Status:     "pass",
		DurationMs: elapsed.Milliseconds(),
		Usage:      usage,
		Trigger:    string(input.Source),
	})
	return &res, nil
}

func isLikelyText(data []byte) bool {
	limit := min(len(data), 512)
	for i := 0; i < limit; i++ {
		if data[i] == 0 {
			return false
		}
	}
	return true
}

// AuthoringError attaches the persisted local run log path to Forge/Refine failures so users or
// external AI Agents can inspect full raw output, command details, and generated drafts.
type AuthoringError struct {
	Err     error
	LogPath string
}

func (e *AuthoringError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *AuthoringError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (o *Orchestrator) writeAuthoringLog(
	planID, runID string,
	synthetic *drop.Drop,
	agentName, model, instruction, rawLog, draft string,
	runErr error,
	elapsed time.Duration,
	usage TokenUsage,
) string {
	if o == nil || strings.TrimSpace(o.logsDir) == "" || synthetic == nil {
		return ""
	}
	res := DropResult{
		Passed:   runErr == nil,
		Status:   "pass",
		Headline: synthetic.Title + " 完成",
	}
	var content strings.Builder
	if strings.TrimSpace(instruction) != "" {
		content.WriteString("### 用户指令\n\n")
		content.WriteString(instruction)
		content.WriteString("\n")
	}
	if runErr != nil {
		res.Status = "fail"
		res.Headline = synthetic.Title + " 失败"
		res.FailureReason = runErr.Error()
		content.WriteString("\n### 失败原因\n\n")
		content.WriteString(runErr.Error())
		content.WriteString("\n")
	}
	if strings.TrimSpace(draft) != "" {
		content.WriteString("\n### 生成草稿\n\n```yaml\n")
		content.WriteString(truncateStr(strings.TrimSpace(draft), 4000))
		content.WriteString("\n```\n")
	}
	res.Content = strings.TrimSpace(content.String())
	logPath, _ := WriteRunLogWithMetrics(o.logsDir, RunRequest{
		PlanID:    planID,
		RunID:     runID,
		Drop:      synthetic,
		InputText: instruction,
	}, agentName, model, false, res, nil, rawLog, elapsed, usage)
	return logPath
}

func (o *Orchestrator) failAuthoring(
	planID, runID string,
	synthetic *drop.Drop,
	agentName, model, instruction, rawLog, draft string,
	runErr error,
	elapsed time.Duration,
	usage TokenUsage,
) error {
	logPath := o.writeAuthoringLog(planID, runID, synthetic, agentName, model, instruction, rawLog, draft, runErr, elapsed, usage)
	if logPath == "" {
		return runErr
	}
	return &AuthoringError{Err: runErr, LogPath: logPath}
}

// ForgeDrop generates a validated DROP.md (+ optional scripts/) from a single user sentence and
// optional clipboard context using the Platform Decision Agent (zero-trace).
// It inspects existing registered nodes first to prevent duplicates and enable DAG composition.
func (o *Orchestrator) ForgeDrop(ctx context.Context, dropsDir, instruction, clipText string) (*drop.Drop, error) {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return nil, errors.New("请输入一句话描述你想新建的节点")
	}
	opts := o.Options()
	agentName, model := resolveDecisionEngine(opts)
	adapter, ok := o.adapters[agentName]
	if !ok {
		return nil, fmt.Errorf("agent adapter %q unavailable", agentName)
	}

	existingDrops, _ := drop.LoadAll(dropsDir)
	registrySummary := formatRegistryForPrompt(dropsDir, existingDrops)

	var prompt strings.Builder
	prompt.WriteString("Generate a valid OneDrop node (DROP.md + optional scripts/) as JSON matching the schema.\n")
	prompt.WriteString("User request: " + instruction + "\n")
	if registrySummary != "" {
		prompt.WriteString("\nExisting Node Registry (~/.onedrop/registry.yaml):\n```yaml\n" + registrySummary + "\n```\n")
		prompt.WriteString(`Registry deduplication & composition rules:
- FIRST check the Existing Node Registry above.
- If an existing node ALREADY covers the same single-node job with the same trigger/purpose, DO NOT create a duplicate! Instead return:
  {"action":"reuse","existing_id":"<id>","reason":"简短中文说明为何可直接复用"}
- If the user wants a downstream/chained step building on an existing node, create a new node with a unique kebab-case name and reference the upstream node ID in frontmatter ` + "`after: [<existing_id>]`" + `.
- When creating a new node, set "action":"create" and NEVER reuse an existing node ID or title.
`)
	}
	if strings.TrimSpace(clipText) != "" {
		prompt.WriteString("\nClipboard context provided by user:\n" + truncateStr(clipText, 2500) + "\n")
	}
	if len(opts.Vars) > 0 {
		var keys []string
		for k := range opts.Vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		prompt.WriteString("\nConfigured global variables in ~/.onedrop/config.yaml (`vars:`): " + strings.Join(keys, ", ") + " (reference via `\"{{vars.<key>}}\"` in DROP.md or `onedrop_sdk.get_var(\"<key>\")` / `ONEDROP_VAR_<UPPER_KEY>` in scripts; NEVER hardcode `/Users/...` personal paths or usernames).\n")
	}
	prompt.WriteString(`
DROP.md universal authoring contract:
- name: unique kebab-case ID
- title: concise Chinese display title (4-10 chars)
- description: 1-line summary
- mode: omit for quick (default) or set verified (when user asks for strict checks)
- output: card | sticky | copy | file
- engine: optional (omit for default, or set shell/workflow/claude/codex/grok/agy when user specifies)
- model & permission: omit unless overriding ~/.onedrop/config.yaml per-engine defaults; mcp inherits automatically by default (do not write mcp: inherit).
- cwd: optional working directory (MUST quote YAML values starting with {{, e.g. cwd: "{{vars.workspace}}"); whitelisted shell actions also execute in cwd with <drop_dir>/scripts on PATH.
- session: optional (ephemeral=default zero-trace, keep=save new session, continue=reuse same session across runs); session_reset: optional (never|daily|weekly|<N>)
- agents: optional per-role bindings for workflow.py, e.g. { scanner: { engine: grok, session: ephemeral } }
- match: optional { kinds: [file|image|url|text|clipboard], extensions: [.log], min_files: 0, text_regex: "...", priority: 80 }
- after: optional [upstream-id] for serial chaining with existing nodes in registry.yaml
- watch: optional { at: "weekdays 09:00", cron: "0 9 * * 1-5", every: "5m", missed: "run_once", dir: "~/Downloads", probe_script: "./scripts/probe.sh", notify_on: "change" }
- sticky: optional non-default overrides when output=sticky (e.g. size: wide, default_tier: wide, replace: false)
- Keep frontmatter strictly minimal (omit default fields) and add a short plain-Chinese inline # comment explaining each config line.
- In ## Process, declare the business goal, data/safety guardrails, and output structure — never hardcode personal /Users/... paths or over-constrain a single internal MCP transport name so native MCP, Skills, and CLIs cooperate naturally.
- If engine: shell, set run_script: ./scripts/run.sh and build structured cards via Python ` + "`from onedrop_sdk import emit, get_var, get_registry, suggest, metric, metrics_block, callout, table, kv, snippet, checklist, action, actions_block`" + ` instead of hand-assembling raw JSON.
- If the request needs multi-agent orchestration (different agents/models, if/else pruning, dynamic parallel fan-out), set engine: workflow, run_script: ./scripts/workflow.py, and put a short Python script under scripts["workflow.py"] using top-level await with built-in globals: INPUT, RESULT_SCHEMA, phase(name), log(...), await shell(cmd), await agent(prompt, schema=..., engine=..., model=..., role=..., session=...), await parallel(items, fn), await pipeline(items, fn), finish(headline=..., metric=..., summary=[...], content=...).
- Optional domain checklists/docs can go in references["guide.md"].
- Always include ## Process in DROP.md body (and ## Verification with - [V1] ... if mode: verified).
Return ONLY valid JSON: {"action":"create","name":"...","drop_md":"---\n...","scripts":{},"references":{}} OR {"action":"reuse","existing_id":"...","reason":"..."}.
`)

	synthetic := &drop.Drop{
		ID:         "forge-drop",
		Name:       "forge-drop",
		Title:      "新建节点",
		Mode:       drop.ModeQuick,
		Permission: "readonly",
		MCP:        "none",
		TimeoutSec: 90,
		Process:    prompt.String(),
	}
	forgeStarted := time.Now()
	forgeRunID := newHex(4)
	raw, rawLog, err := adapter.Run(ctx, RunRequest{
		PlanID:         "forge",
		RunID:          forgeRunID,
		Drop:           synthetic,
		WorkDir:        o.defaultWorkDir(opts),
		SessionID:      newUUIDv4(),
		Model:          model,
		KeepSession:    false,
		SchemaOverride: forgeSchemaJSON,
	}, nil)
	forgeElapsed := time.Since(forgeStarted)
	forgeUsage := ExtractUsageFromRawLog(rawLog)
	forgeStatus := "pass"
	if err != nil {
		forgeStatus = "fail"
	}
	o.recordMetric(RunMetric{
		TS:         time.Now(),
		PlanID:     "forge",
		RunID:      forgeRunID,
		DropID:     synthetic.ID,
		DropTitle:  synthetic.Title,
		Kind:       "forge",
		Engine:     agentName,
		Model:      model,
		Status:     forgeStatus,
		DurationMs: forgeElapsed.Milliseconds(),
		Usage:      forgeUsage,
		Trigger:    "manual",
	})
	if err != nil {
		return nil, o.failAuthoring("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, string(raw), fmt.Errorf("forge agent failed: %w", err), forgeElapsed, forgeUsage)
	}
	var fb forgedBundle
	if err := json.Unmarshal(extractJSONObject(raw), &fb); err != nil {
		return nil, o.failAuthoring("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, string(raw), fmt.Errorf("invalid forge output JSON: %w", err), forgeElapsed, forgeUsage)
	}
	if strings.EqualFold(strings.TrimSpace(fb.Action), "reuse") && strings.TrimSpace(fb.ExistingID) != "" {
		for _, ex := range existingDrops {
			if ex != nil && strings.EqualFold(ex.ID, strings.TrimSpace(fb.ExistingID)) {
				return ex, &DuplicateNodeError{Existing: ex, Reason: strings.TrimSpace(fb.Reason)}
			}
		}
	}
	fb.DropMD = normalizeForgedDropMD(fb.DropMD)
	if len(fb.Scripts) > 0 {
		cleanScripts := make(map[string]string, len(fb.Scripts))
		for name, body := range fb.Scripts {
			k := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(name), "./"), "scripts/")
			if k != "" {
				cleanScripts[k] = body
			}
		}
		fb.Scripts = cleanScripts
	}
	parsed, err := drop.ParseBytes(fb.Name, "", "", []byte(fb.DropMD))
	if err != nil {
		return nil, o.failAuthoring("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, fmt.Errorf("generated DROP.md invalid: %w", err), forgeElapsed, forgeUsage)
	}
	// Deterministic Go-side duplicate guard: never overwrite or duplicate an already registered node.
	if dup, reason := drop.FindDuplicateOrSimilar(existingDrops, parsed.Name, parsed.Title); dup != nil {
		return dup, &DuplicateNodeError{Existing: dup, Reason: reason}
	}
	// Syntax-check generated shell (.sh) and Python (.py) scripts before writing to dropsDir.
	for name, body := range fb.Scripts {
		ext := ".sh"
		if strings.HasSuffix(strings.ToLower(name), ".py") {
			ext = ".py"
		}
		tmp, err := os.CreateTemp("", "onedrop-check-*"+ext)
		if err != nil {
			return nil, o.failAuthoring("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, err, forgeElapsed, forgeUsage)
		}
		_, _ = tmp.WriteString(body)
		_ = tmp.Close()
		var out []byte
		var chkErr error
		if ext == ".py" {
			// Verify valid top-level await Python syntax cleanly via ast.PyCF_ALLOW_TOP_LEVEL_AWAIT.
			out, chkErr = exec.Command("python3", "-c", "import ast,sys; compile(open(sys.argv[1]).read(), sys.argv[1], 'exec', flags=ast.PyCF_ALLOW_TOP_LEVEL_AWAIT)", tmp.Name()).CombinedOutput()
		} else {
			out, chkErr = exec.Command("sh", "-n", tmp.Name()).CombinedOutput()
		}
		_ = os.Remove(tmp.Name())
		if chkErr != nil {
			return nil, o.failAuthoring("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, fmt.Errorf("generated script %s syntax error: %s", name, strings.TrimSpace(string(out))), forgeElapsed, forgeUsage)
		}
	}

	bundleBytes, _ := json.Marshal(drop.ShareBundle{
		FormatVersion: 1,
		Name:          fb.Name,
		DropMD:        fb.DropMD,
		Scripts:       fb.Scripts,
		References:    fb.References,
	})
	created, err := drop.ImportDrop(dropsDir, bundleBytes)
	if err != nil {
		return nil, o.failAuthoring("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, err, forgeElapsed, forgeUsage)
	}
	o.writeAuthoringLog("forge", forgeRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, nil, forgeElapsed, forgeUsage)
	updatedDrops, _ := drop.LoadAll(dropsDir)
	_ = drop.SyncRegistry(filepath.Join(filepath.Dir(dropsDir), "registry.yaml"), dropsDir, updatedDrops)
	return created, nil
}

func formatRegistryForPrompt(dropsDir string, drops []*drop.Drop) string {
	if len(drops) == 0 {
		return ""
	}
	var b strings.Builder
	for _, d := range drops {
		if d == nil {
			continue
		}
		fmt.Fprintf(&b, "- id: %s | title: %s | trigger: %s | engine: %s | output: %s",
			d.ID, d.Title, d.MatchBadge(), d.EngineBadge("default"), d.Output)
		if len(d.After) > 0 {
			fmt.Fprintf(&b, " | after: [%s]", strings.Join(d.After, ", "))
		}
		if d.Description != "" {
			fmt.Fprintf(&b, " | desc: %s", truncateStr(d.Description, 90))
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

// RefineDrop uses an Agent (zero-trace) to modify an existing DROP.md (+ optional scripts/) in place
// according to a plain-language instruction, keeping a DROP.md.bak backup before overwriting.
func (o *Orchestrator) RefineDrop(ctx context.Context, d *drop.Drop, instruction string) (*drop.Drop, error) {
	if d == nil || strings.TrimSpace(d.FilePath) == "" {
		return nil, errors.New("未选中可修改的节点")
	}
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return nil, errors.New("请输入想如何修改这个节点")
	}
	currentMD, err := os.ReadFile(d.FilePath)
	if err != nil {
		return nil, fmt.Errorf("read current DROP.md: %w", err)
	}
	opts := o.Options()
	agentName, model := resolveDecisionEngine(opts)
	adapter, ok := o.adapters[agentName]
	if !ok {
		return nil, fmt.Errorf("agent adapter %q unavailable", agentName)
	}

	var prompt strings.Builder
	prompt.WriteString("Update the existing OneDrop node (DROP.md + optional scripts/) based on the user's instruction.\n")
	prompt.WriteString("Keep `name: " + d.Name + "` unchanged so the existing node is updated in place.\n")
	prompt.WriteString("User modification request: " + instruction + "\n\n")
	dropsDir := filepath.Dir(d.Dir)
	if allDrops, _ := drop.LoadAll(dropsDir); len(allDrops) > 0 {
		if regSummary := formatRegistryForPrompt(dropsDir, allDrops); regSummary != "" {
			prompt.WriteString("All registered OneDrop nodes (for optional `after:` composition):\n```yaml\n" + regSummary + "\n```\n\n")
		}
	}
	prompt.WriteString("Current DROP.md:\n```markdown\n" + string(currentMD) + "\n```\n")
	if d.Dir != "" {
		if scriptPath := d.ResolvedRunScript(); scriptPath != "" {
			if body, err := os.ReadFile(scriptPath); err == nil {
				prompt.WriteString("\nCurrent script (" + filepath.Base(scriptPath) + "):\n```\n" + truncateStr(string(body), 3500) + "\n```\n")
			}
		}
	}
	prompt.WriteString(`
Rules:
- Preserve existing unrelated frontmatter fields and ## Process details unless the user asks to change them.
- Keep frontmatter minimal (omit redundant default fields; quote YAML values starting with {{ like cwd: "{{vars.workspace}}"; never hardcode personal /Users/... paths or usernames).
- In ## Process, state business intent & safety guardrails without over-constraining single internal MCP transport names; for engine: shell scripts, use onedrop_sdk card builders.
- Valid engines: claude | codex | grok | agy | shell | workflow (omit engine to follow default).
- Valid output: card | sticky | copy | file. Valid session: ephemeral | keep | continue.
- Only include scripts in "scripts" if you modified or created a script file.
Return ONLY valid JSON: {"name":"` + d.Name + `","drop_md":"---\n...","scripts":{},"references":{}}.
`)

	synthetic := &drop.Drop{
		ID:         "refine-drop",
		Name:       "refine-drop",
		Title:      "修改节点",
		Mode:       drop.ModeQuick,
		Permission: "readonly",
		MCP:        "none",
		TimeoutSec: 90,
		Process:    prompt.String(),
	}
	refineStarted := time.Now()
	refineRunID := newHex(4)
	raw, rawLog, err := adapter.Run(ctx, RunRequest{
		PlanID:         "refine",
		RunID:          refineRunID,
		Drop:           synthetic,
		WorkDir:        o.defaultWorkDir(opts),
		SessionID:      newUUIDv4(),
		Model:          model,
		KeepSession:    false,
		SchemaOverride: forgeSchemaJSON,
	}, nil)
	refineElapsed := time.Since(refineStarted)
	refineUsage := ExtractUsageFromRawLog(rawLog)
	refineStatus := "pass"
	if err != nil {
		refineStatus = "fail"
	}
	o.recordMetric(RunMetric{
		TS:         time.Now(),
		PlanID:     "refine",
		RunID:      refineRunID,
		DropID:     synthetic.ID,
		DropTitle:  synthetic.Title,
		Kind:       "refine",
		Engine:     agentName,
		Model:      model,
		Status:     refineStatus,
		DurationMs: refineElapsed.Milliseconds(),
		Usage:      refineUsage,
		Trigger:    "manual",
	})
	if err != nil {
		return nil, o.failAuthoring("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, string(raw), fmt.Errorf("refine agent failed: %w", err), refineElapsed, refineUsage)
	}
	var fb forgedBundle
	if err := json.Unmarshal(extractJSONObject(raw), &fb); err != nil {
		return nil, o.failAuthoring("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, string(raw), fmt.Errorf("invalid refine output JSON: %w", err), refineElapsed, refineUsage)
	}
	fb.Name = d.Name
	fb.DropMD = normalizeForgedDropMD(fb.DropMD)
	if len(fb.Scripts) > 0 {
		cleanScripts := make(map[string]string, len(fb.Scripts))
		for name, body := range fb.Scripts {
			k := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(name), "./"), "scripts/")
			if k != "" {
				cleanScripts[k] = body
			}
		}
		fb.Scripts = cleanScripts
	}
	if _, err := drop.ParseBytes(d.Name, d.Dir, d.FilePath, []byte(fb.DropMD)); err != nil {
		return nil, o.failAuthoring("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, fmt.Errorf("updated DROP.md invalid: %w", err), refineElapsed, refineUsage)
	}
	for name, body := range fb.Scripts {
		ext := ".sh"
		if strings.HasSuffix(strings.ToLower(name), ".py") {
			ext = ".py"
		}
		tmp, err := os.CreateTemp("", "onedrop-check-*"+ext)
		if err != nil {
			return nil, o.failAuthoring("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, err, refineElapsed, refineUsage)
		}
		_, _ = tmp.WriteString(body)
		_ = tmp.Close()
		var out []byte
		var chkErr error
		if ext == ".py" {
			out, chkErr = exec.Command("python3", "-c", "import ast,sys; compile(open(sys.argv[1]).read(), sys.argv[1], 'exec', flags=ast.PyCF_ALLOW_TOP_LEVEL_AWAIT)", tmp.Name()).CombinedOutput()
		} else {
			out, chkErr = exec.Command("sh", "-n", tmp.Name()).CombinedOutput()
		}
		_ = os.Remove(tmp.Name())
		if chkErr != nil {
			return nil, o.failAuthoring("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, fmt.Errorf("updated script %s syntax error: %s", name, strings.TrimSpace(string(out))), refineElapsed, refineUsage)
		}
	}

	// Backup previous DROP.md before applying the in-place update.
	_ = os.WriteFile(d.FilePath+".bak", currentMD, 0o644)
	bundleBytes, _ := json.Marshal(drop.ShareBundle{
		FormatVersion: 1,
		Name:          d.Name,
		DropMD:        fb.DropMD,
		Scripts:       fb.Scripts,
		References:    fb.References,
	})
	updated, err := drop.ImportDrop(dropsDir, bundleBytes)
	if err != nil {
		return nil, o.failAuthoring("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, err, refineElapsed, refineUsage)
	}
	o.writeAuthoringLog("refine", refineRunID, synthetic, agentName, model, instruction, rawLog, fb.DropMD, nil, refineElapsed, refineUsage)
	allDrops, _ := drop.LoadAll(dropsDir)
	_ = drop.SyncRegistry(filepath.Join(filepath.Dir(dropsDir), "registry.yaml"), dropsDir, allDrops)
	return updated, nil
}

// RefineDispatchMD uses the Platform Decision Agent (zero-trace) to create or update ~/.onedrop/DISPATCH.md
// from a plain-language orchestration instruction, validating YAML/regex/node IDs and keeping a .bak backup.
func (o *Orchestrator) RefineDispatchMD(ctx context.Context, dropsDir, instruction string) (*drop.DispatchSpec, string, error) {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return nil, "", errors.New("请输入想添加或调整的调度编排规则")
	}
	dispatchPath := drop.DispatchFilePath(dropsDir)
	if dispatchPath == "" {
		return nil, "", errors.New("未配置节点目录")
	}

	var existingRaw []byte
	currentMD := drop.DefaultDispatchMD
	if raw, err := os.ReadFile(dispatchPath); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		existingRaw = raw
		currentMD = string(raw)
	}

	allDrops, _ := drop.LoadAll(dropsDir)
	knownIDs := make(map[string]bool, len(allDrops))
	for _, d := range allDrops {
		if d != nil {
			knownIDs[d.ID] = true
		}
	}

	opts := o.Options()
	agentName, model := resolveDecisionEngine(opts)
	adapter, ok := o.adapters[agentName]
	if !ok {
		return nil, "", fmt.Errorf("agent adapter %q unavailable", agentName)
	}

	var prompt strings.Builder
	prompt.WriteString("Update OneDrop's Smart Dispatch & Orchestration policy file (~/.onedrop/DISPATCH.md) based on the user's instruction.\n")
	prompt.WriteString("User instruction: " + instruction + "\n\n")
	if regSummary := formatRegistryForPrompt(dropsDir, allDrops); regSummary != "" {
		prompt.WriteString("Registered nodes (~/.onedrop/registry.yaml — ONLY reference existing node IDs from this list):\n```yaml\n" + regSummary + "\n```\n\n")
	}
	prompt.WriteString("Current DISPATCH.md:\n```markdown\n" + currentMD + "\n```\n\n")
	prompt.WriteString(`DISPATCH.md format contract:
- Optional minimal YAML frontmatter (--- ... ---) followed by Markdown body (## Dispatch Rules).
- Allowed YAML keys:
  - manual_only: [<node-id>, ...]   # nodes excluded from automatic routing/AI dispatch
  - confirm_only: [<node-id>, ...]  # nodes that always show confirmation preview before running
  - flows:                          # named multi-stage parallel/serial flows
      <flow-kebab-id>:
        title: "简短中文标题"
        description: "触发场景说明"
        match: "可选文本正则（仅在需要 <1ms 确定性命中时填写）"
        url_regex: "可选链接正则"
        confirm: false
        stages:
          - [<stage1-parallel-node-id>, ...]
          - [<stage2-serial-node-id>, ...]
        hints:
          <node-id>: "可选单步焦点提示"
- Preserve existing rules in Current DISPATCH.md unless the user asks to modify or remove them.
- Keep YAML minimal with concise Chinese # comments, and write clear natural-language routing/orchestration rules in ## Dispatch Rules.
Return ONLY valid JSON: {"dispatch_md":"---\n...","summary":"一句话中文概括本次修改"}.
`)

	synthetic := &drop.Drop{
		ID:         "refine-dispatch",
		Name:       "refine-dispatch",
		Title:      "编排调度规则",
		Mode:       drop.ModeQuick,
		Permission: "readonly",
		MCP:        "none",
		TimeoutSec: 90,
		Process:    prompt.String(),
	}
	rdStarted := time.Now()
	rdRunID := newHex(4)
	raw, rawLog, err := adapter.Run(ctx, RunRequest{
		PlanID:         "refine-dispatch",
		RunID:          rdRunID,
		Drop:           synthetic,
		WorkDir:        o.defaultWorkDir(opts),
		SessionID:      newUUIDv4(),
		Model:          model,
		KeepSession:    false,
		SchemaOverride: refineDispatchSchemaJSON,
	}, nil)
	rdElapsed := time.Since(rdStarted)
	rdUsage := ExtractUsageFromRawLog(rawLog)
	rdStatus := "pass"
	if err != nil {
		rdStatus = "fail"
	}
	o.recordMetric(RunMetric{
		TS:         time.Now(),
		PlanID:     "refine-dispatch",
		RunID:      rdRunID,
		DropID:     synthetic.ID,
		DropTitle:  synthetic.Title,
		Kind:       "refine",
		Engine:     agentName,
		Model:      model,
		Status:     rdStatus,
		DurationMs: rdElapsed.Milliseconds(),
		Usage:      rdUsage,
		Trigger:    "manual",
	})
	if err != nil {
		return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, string(raw), fmt.Errorf("refine dispatch agent failed: %w", err), rdElapsed, rdUsage)
	}
	var payload struct {
		DispatchMD string `json:"dispatch_md"`
		Summary    string `json:"summary"`
	}
	if err := json.Unmarshal(extractJSONObject(raw), &payload); err != nil {
		return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, string(raw), fmt.Errorf("invalid refine dispatch output JSON: %w", err), rdElapsed, rdUsage)
	}
	cleanedMD := normalizeForgedDropMD(payload.DispatchMD)
	spec, err := drop.ParseDispatchBytes([]byte(cleanedMD))
	if err != nil {
		return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, fmt.Errorf("generated DISPATCH.md invalid: %w", err), rdElapsed, rdUsage)
	}
	if len(knownIDs) > 0 {
		for _, id := range spec.ManualOnly {
			if !knownIDs[id] {
				return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, fmt.Errorf("DISPATCH.md manual_only 引用了不存在的节点 %q", id), rdElapsed, rdUsage)
			}
		}
		for _, id := range spec.ConfirmOnly {
			if !knownIDs[id] {
				return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, fmt.Errorf("DISPATCH.md confirm_only 引用了不存在的节点 %q", id), rdElapsed, rdUsage)
			}
		}
		for fid, fl := range spec.Flows {
			for _, id := range drop.FlatStageIDs(fl.Stages) {
				if !knownIDs[id] {
					return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, fmt.Errorf("DISPATCH.md flows.%s 引用了不存在的节点 %q", fid, id), rdElapsed, rdUsage)
				}
			}
		}
	}
	if len(existingRaw) > 0 {
		_ = os.WriteFile(dispatchPath+".bak", existingRaw, 0o644)
	}
	if err := os.MkdirAll(filepath.Dir(dispatchPath), 0o755); err != nil {
		return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, err, rdElapsed, rdUsage)
	}
	if err := os.WriteFile(dispatchPath, []byte(cleanedMD+"\n"), 0o644); err != nil {
		return nil, "", o.failAuthoring("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, err, rdElapsed, rdUsage)
	}
	o.writeAuthoringLog("refine-dispatch", rdRunID, synthetic, agentName, model, instruction, rawLog, cleanedMD, nil, rdElapsed, rdUsage)
	return spec, strings.TrimSpace(payload.Summary), nil
}

func (o *Orchestrator) defaultWorkDir(opts RunOptions) string {
	if wd := expandHomePath(opts.DefaultWorkDir); wd != "" {
		return wd
	}
	if strings.TrimSpace(o.runtimeDir) != "" {
		ws := filepath.Join(filepath.Dir(o.runtimeDir), "workspace")
		_ = os.MkdirAll(ws, 0o755)
		return ws
	}
	return ""
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (o *Orchestrator) resolveWorkDir(d *drop.Drop, params map[string]string, opts RunOptions, inputFile string) string {
	if wd := renderDropCWD(d, params, opts.Vars); wd != "" {
		return wd
	}
	if def := o.defaultWorkDir(opts); def != "" {
		return def
	}
	if strings.TrimSpace(inputFile) != "" {
		return filepath.Dir(inputFile)
	}
	return ""
}

func normalizeForgedDropMD(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			inner := s[nl+1:]
			if end := strings.LastIndex(inner, "```"); end >= 0 {
				s = strings.TrimSpace(inner[:end])
			}
		}
	}
	if !strings.HasPrefix(s, "---\n") {
		if idx := strings.Index(s, "\n---\n"); idx >= 0 {
			s = strings.TrimSpace(s[idx+1:])
		}
	}
	return s
}

func newHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newUUIDv4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

const (
	pingModelSchemaJSON = `{"type":"object","properties":{"reply":{"type":"string"}},"required":["reply"]}`
	PingModelPrompt     = `快速回答你是什么模型。只用一句话简短直接回答你的模型名称，不要调用任何工具，返回 JSON：{"reply":"..."}。`
)

// PingModel verifies that the given Agent + Model route can complete a minimal zero-footprint
// turn ("快速回答你是什么模型") without persisting any external agent session or calling tools.
func (o *Orchestrator) PingModel(ctx context.Context, agentName, model string) ModelPingResult {
	started := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	opts := o.Options()
	canon, ok := ParseAgentID(agentName)
	if !ok {
		canon = ResolveEngine(nil, opts)
	}
	model = strings.TrimSpace(model)
	adapter, exists := o.adapters[canon]
	if !exists || adapter == nil {
		return ModelPingResult{
			Agent:   canon,
			Model:   model,
			Elapsed: time.Since(started),
			OK:      false,
			ErrText: fmt.Sprintf("未知引擎 %q", agentName),
		}
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		runCtx, cancel = context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
	}

	req := RunRequest{
		PlanID: "ping-" + newHex(4),
		RunID:  newHex(4),
		Drop: &drop.Drop{
			ID:         "model-ping",
			Name:       "model-ping",
			Title:      "模型连通性检测",
			Mode:       drop.ModeQuick,
			Permission: "readonly",
			MCP:        "none",
			TimeoutSec: 25,
			Process:    PingModelPrompt,
		},
		WorkDir:        o.defaultWorkDir(opts),
		SessionID:      newUUIDv4(),
		Model:          model,
		KeepSession:    false,
		SchemaOverride: pingModelSchemaJSON,
	}

	raw, rawLog, err := adapter.Run(runCtx, req, nil)
	elapsed := time.Since(started)
	if err != nil {
		return ModelPingResult{
			Agent:   canon,
			Model:   model,
			Elapsed: elapsed,
			OK:      false,
			ErrText: summarizePingError(err, rawLog),
		}
	}

	reply := extractPingReply(raw)
	if reply == "" {
		return ModelPingResult{
			Agent:   canon,
			Model:   model,
			Elapsed: elapsed,
			OK:      false,
			ErrText: "模型返回空回复",
		}
	}
	return ModelPingResult{
		Agent:   canon,
		Model:   model,
		Reply:   reply,
		Elapsed: elapsed,
		OK:      true,
	}
}

func extractPingReply(raw []byte) string {
	var parsed struct {
		Reply string `json:"reply"`
	}
	if obj := extractJSONObject(raw); len(obj) > 0 {
		_ = json.Unmarshal(obj, &parsed)
	}
	reply := strings.TrimSpace(parsed.Reply)
	if reply == "" {
		txt := strings.TrimSpace(string(raw))
		if txt != "" && !strings.HasPrefix(txt, "{") {
			reply = txt
		}
	}
	reply = strings.Join(strings.Fields(reply), " ")
	return truncateStr(reply, 120)
}

func summarizePingError(err error, rawLog string) string {
	errMsg := strings.TrimSpace(err.Error())
	for _, ln := range strings.Split(strings.TrimSpace(rawLog), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "{") {
			continue
		}
		if errMsg == "" || strings.Contains(errMsg, "exit status") {
			return truncateStr(ln, 120)
		}
		break
	}
	return truncateStr(errMsg, 120)
}
