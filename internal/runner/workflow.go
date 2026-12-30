package runner

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"onedrop/internal/drop"
)

//go:embed onedrop_sdk.py
var embeddedWorkflowSDK []byte

// WorkflowAdapter executes `engine: workflow` Python orchestration scripts (`run_script: ./scripts/workflow.py`)
// using Antigravity `run-workflow`-style primitives (`phase`, `agent`, `shell`, `parallel`, `pipeline`, `finish`)
// while delegating every `agent(...)` call to OneDrop's multi-vendor adapters (`grok`/`claude`/`codex`/`agy`).
type WorkflowAdapter struct {
	orch   *Orchestrator
	python string
}

// NewWorkflowAdapter creates a WorkflowAdapter backed by orch's multi-agent adapters.
func NewWorkflowAdapter(orch *Orchestrator) *WorkflowAdapter {
	return &WorkflowAdapter{
		orch:   orch,
		python: "python3",
	}
}

func (a *WorkflowAdapter) Name() string { return "workflow" }

type wfRPCRequest struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type wfRPCResponse struct {
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

type wfAgentParams struct {
	Phase        string `json:"phase"`
	Prompt       string `json:"prompt"`
	Schema       string `json:"schema"`
	Engine       string `json:"engine"`
	Model        string `json:"model"`
	Role         string `json:"role"`
	Permission   string `json:"permission"`
	KeepSession  *bool  `json:"keep_session,omitempty"`
	Session      string `json:"session,omitempty"`
	SessionReset string `json:"session_reset,omitempty"`
	CWD          string `json:"cwd"`
	TimeoutSec   int    `json:"timeout_sec"`
}

type wfShellParams struct {
	Cmd        string `json:"cmd"`
	CWD        string `json:"cwd"`
	TimeoutSec int    `json:"timeout_sec"`
}

// Run launches python3 with the embedded OneDrop Workflow SDK, opens an ephemeral local Unix
// socket RPC server to handle concurrent `agent()`/`shell()`/`phase()`/`finish()` calls, and
// returns the final structured JSON result.
func (a *WorkflowAdapter) Run(ctx context.Context, req RunRequest, onStep func(StepEvent)) ([]byte, string, error) {
	scriptPath := req.Drop.ResolvedRunScript()
	if scriptPath == "" {
		return nil, "", errors.New("workflow chip missing run_script")
	}
	if _, err := os.Stat(scriptPath); err != nil {
		return nil, "", fmt.Errorf("workflow script not found: %w", err)
	}

	sdkFile, err := os.CreateTemp("", "onedrop-sdk-*.py")
	if err != nil {
		return nil, "", fmt.Errorf("write workflow sdk: %w", err)
	}
	sdkPath := sdkFile.Name()
	_, _ = sdkFile.Write(embeddedWorkflowSDK)
	_ = sdkFile.Close()
	defer func() { _ = os.Remove(sdkPath) }()

	// Keep Unix socket path short (< 104 bytes on macOS).
	sockPath := filepath.Join(os.TempDir(), fmt.Sprintf("pd-wf-%s.sock", req.RunID))
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, "", fmt.Errorf("listen workflow rpc socket: %w", err)
	}
	_ = os.Chmod(sockPath, 0o600)
	defer func() {
		_ = ln.Close()
		_ = os.Remove(sockPath)
	}()

	started := time.Now()
	emitStep := func(text string) {
		if onStep != nil && strings.TrimSpace(text) != "" {
			onStep(StepEvent{At: time.Since(started), Text: text})
		}
	}

	var (
		finishMu   sync.Mutex
		finishJSON []byte
		subCalls   atomic.Int32
	)
	maxSub := req.Drop.MaxSubAgents
	if maxSub <= 0 {
		maxSub = 8
	}

	rpcCtx, rpcCancel := context.WithCancel(ctx)
	defer rpcCancel()

	var rpcWG sync.WaitGroup
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			rpcWG.Add(1)
			go func(c net.Conn) {
				defer rpcWG.Done()
				defer func() { _ = c.Close() }()
				a.handleRPCConn(rpcCtx, c, req, &subCalls, maxSub, emitStep, func(fin []byte) {
					finishMu.Lock()
					finishJSON = fin
					finishMu.Unlock()
				})
			}(conn)
		}
	}()

	wfCtxPayload, _ := json.Marshal(map[string]any{
		"kind":          string(req.Input.Kind),
		"files":         req.Input.Files,
		"input_file":    req.InputFile,
		"input_text":    req.InputText,
		"prev_output":   req.PrevOutput,
		"prev_file":     req.PrevFile,
		"out_dir":       req.OutDir,
		"work_dir":      req.WorkDir,
		"drop_dir":      req.Drop.Dir,
		"references":    req.Drop.References,
		"summary":       req.Input.Summary,
		"source":        req.Input.Source,
		"params":        req.Params,
		"vars":          req.Vars,
		"registry_path": req.RegistryPath,
		"registry":      req.NeighborEntries,
	})

	pyBin := a.python
	if pyBin == "" {
		pyBin = "python3"
	}
	cmd := exec.Command(pyBin, "-u", sdkPath, scriptPath)
	if req.WorkDir != "" {
		cmd.Dir = expandHomePath(req.WorkDir)
	}
	dropDir := ""
	if req.Drop != nil {
		dropDir = req.Drop.Dir
	}
	env := buildProcessEnv(
		dropDir,
		filepath.Dir(sdkPath),
		append(RequestEnv(req),
			"ONEDROP_RPC_SOCK="+sockPath,
			"ONEDROP_WORKFLOW_CTX="+string(wfCtxPayload),
		)...,
	)
	cmd.Env = env

	emitStep("启动 Python 多 Agent 编排: " + filepath.Base(scriptPath))
	rawLog, waitErr := StreamCommandPGID(ctx, cmd, nil)

	rpcCancel()
	_ = ln.Close()
	rpcWG.Wait()

	finishMu.Lock()
	final := finishJSON
	finishMu.Unlock()

	if len(final) > 0 {
		return final, rawLog, nil
	}
	if waitErr != nil {
		return nil, rawLog, waitErr
	}
	return []byte(strings.TrimSpace(rawLog)), rawLog, nil
}

func (a *WorkflowAdapter) handleRPCConn(
	ctx context.Context,
	conn net.Conn,
	parentReq RunRequest,
	subCalls *atomic.Int32,
	maxSub int,
	emitStep func(string),
	onFinish func([]byte),
) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	if !sc.Scan() {
		return
	}
	var rpcReq wfRPCRequest
	if err := json.Unmarshal(sc.Bytes(), &rpcReq); err != nil {
		writeRPCResp(conn, wfRPCResponse{Error: "invalid RPC request: " + err.Error()})
		return
	}

	switch rpcReq.Method {
	case "phase":
		var p struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(rpcReq.Params, &p)
		emitStep("◆ 阶段 · " + strings.TrimSpace(p.Name))
		writeRPCResp(conn, wfRPCResponse{Result: true})

	case "log":
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(rpcReq.Params, &p)
		emitStep("· " + truncateStr(p.Text, 72))
		writeRPCResp(conn, wfRPCResponse{Result: true})

	case "finish":
		onFinish(append([]byte(nil), rpcReq.Params...))
		emitStep("✓ 编排完成")
		writeRPCResp(conn, wfRPCResponse{Result: true})

	case "shell":
		var p wfShellParams
		if err := json.Unmarshal(rpcReq.Params, &p); err != nil {
			writeRPCResp(conn, wfRPCResponse{Error: err.Error()})
			return
		}
		timeout := time.Duration(p.TimeoutSec) * time.Second
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		sctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		workDir := p.CWD
		if workDir == "" {
			workDir = parentReq.WorkDir
		}
		cmd := exec.Command("sh", "-c", p.Cmd)
		if workDir != "" {
			cmd.Dir = expandHomePath(workDir)
		}
		dropDir := ""
		if parentReq.Drop != nil {
			dropDir = parentReq.Drop.Dir
		}
		cmd.Env = buildProcessEnv(dropDir, "", RequestEnv(parentReq)...)
		emitStep("↳ [shell] " + truncateStr(p.Cmd, 44))
		out, err := StreamCommandPGID(sctx, cmd, nil)
		exitCode := 0
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				exitCode = ee.ExitCode()
			} else {
				exitCode = -1
			}
		}
		writeRPCResp(conn, wfRPCResponse{Result: map[string]any{
			"exit_code": exitCode,
			"output":    strings.TrimSpace(out),
		}})

	case "agent":
		var p wfAgentParams
		if err := json.Unmarshal(rpcReq.Params, &p); err != nil {
			writeRPCResp(conn, wfRPCResponse{Error: err.Error()})
			return
		}
		if n := int(subCalls.Add(1)); n > maxSub {
			writeRPCResp(conn, wfRPCResponse{Error: fmt.Sprintf("exceeded max_sub_agents limit (%d) declared for %s", maxSub, parentReq.Drop.ID)})
			return
		}
		resVal, err := a.invokeSubAgent(ctx, parentReq, p, emitStep)
		if err != nil {
			writeRPCResp(conn, wfRPCResponse{Error: err.Error()})
			return
		}
		writeRPCResp(conn, wfRPCResponse{Result: resVal})

	default:
		writeRPCResp(conn, wfRPCResponse{Error: fmt.Sprintf("unknown workflow RPC method %q", rpcReq.Method)})
	}
}

func (a *WorkflowAdapter) invokeSubAgent(
	ctx context.Context,
	parentReq RunRequest,
	p wfAgentParams,
	emitStep func(string),
) (any, error) {
	if a.orch == nil {
		return nil, errors.New("workflow orchestrator unavailable")
	}
	opts := a.orch.Options()

	// Resolution priority (100% DROP.md-autonomous, never blocked by global Settings):
	//   workflow.py call arg > DROP.md agents[role] > DROP.md top-level > global fallback
	engine := strings.TrimSpace(p.Engine)
	model := strings.TrimSpace(p.Model)
	keepPtr := p.KeepSession
	sessionMode := drop.SessionMode(strings.ToLower(strings.TrimSpace(p.Session)))
	sessionReset := strings.ToLower(strings.TrimSpace(p.SessionReset))
	if parentReq.Drop != nil && len(parentReq.Drop.Agents) > 0 {
		if bind, ok := parentReq.Drop.Agents[strings.TrimSpace(p.Role)]; ok {
			if engine == "" {
				engine = bind.Engine
			}
			if model == "" {
				model = bind.Model
			}
			if keepPtr == nil {
				keepPtr = bind.KeepSession
			}
			if sessionMode == "" {
				sessionMode = bind.Session
			}
			if sessionReset == "" {
				sessionReset = bind.SessionReset
			}
		}
	}
	if keepPtr == nil && parentReq.Drop != nil {
		keepPtr = parentReq.Drop.KeepSession
	}
	if sessionMode == "" && parentReq.Drop != nil {
		sessionMode = parentReq.Drop.Session
	}
	if sessionReset == "" && parentReq.Drop != nil {
		sessionReset = parentReq.Drop.SessionReset
	}

	permExplicit := strings.TrimSpace(p.Permission) != ""
	subDrop := &drop.Drop{
		ID:                 parentReq.Drop.ID + "-sub",
		Name:               parentReq.Drop.Name,
		Title:              p.Role,
		Mode:               drop.ModeQuick,
		Engine:             engine,
		Model:              model,
		KeepSession:        keepPtr,
		Session:            sessionMode,
		SessionReset:       sessionReset,
		MCP:                parentReq.Drop.MCP,
		Permission:         p.Permission,
		PermissionExplicit: permExplicit,
		TimeoutSec:         p.TimeoutSec,
		Process:            p.Prompt,
	}
	if subDrop.Permission == "" {
		subDrop.Permission = "readonly"
	}
	if subDrop.Title == "" {
		subDrop.Title = "子 Agent"
	}

	engName := ResolveEngine(subDrop, opts)
	if engName == "workflow" || engName == "shell" {
		return nil, fmt.Errorf("workflow agent() cannot invoke %q; use shell() instead", engName)
	}
	adapter, ok := a.orch.adapters[engName]
	if !ok {
		return nil, fmt.Errorf("agent adapter %q not registered", engName)
	}
	resolvedModel := ResolveModel(subDrop, opts)
	effSessionMode := ResolveSessionMode(subDrop, opts)
	keepSession := effSessionMode == drop.SessionKeep || effSessionMode == drop.SessionContinue
	sessKey := parentReq.Drop.ID
	if r := strings.TrimSpace(p.Role); r != "" {
		sessKey += ":" + r
	}
	var resumeSID string
	turn := 1
	if effSessionMode == drop.SessionContinue && a.orch.sessions != nil {
		resumeSID, turn = a.orch.sessions.Lookup(sessKey, engName, subDrop.SessionReset, time.Now())
	}

	roleTag := p.Role
	if roleTag == "" {
		roleTag = truncateStr(p.Prompt, 26)
	}
	modelTag := ""
	if resolvedModel != "" {
		modelTag = "·" + resolvedModel
	}
	subID := newHex(4)
	subStart := time.Now()
	emitSub := func(st Status, summary string) {
		if parentReq.OnSubAgent != nil {
			parentReq.OnSubAgent(SubAgentEvent{
				ID:      subID,
				Phase:   strings.TrimSpace(p.Phase),
				Role:    roleTag,
				Engine:  engName,
				Model:   resolvedModel,
				Status:  st,
				Elapsed: time.Since(subStart),
				Summary: summary,
			})
		}
	}
	emitStep(fmt.Sprintf("↳ [%s%s] %s", engName, modelTag, roleTag))
	emitSub(StatusRunning, "")

	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	workDir := p.CWD
	if workDir == "" {
		workDir = parentReq.WorkDir
	}

	// Support free-form string schema or arbitrary JSON object/array schema cleanly.
	schemaOverride := strings.TrimSpace(p.Schema)
	wantString := false
	if schemaOverride == "" || schemaOverride == `{"type":"string"}` || schemaOverride == `{"type": "string"}` {
		wantString = true
		schemaOverride = `{"type":"object","properties":{"result":{"type":"string"}},"required":["result"]}`
	}
	promptBody := p.Prompt
	if parentReq.Drop != nil && len(parentReq.Drop.References) > 0 {
		var rb strings.Builder
		rb.WriteString("\n\nAvailable on-demand references (read only if needed):\n")
		for _, rf := range parentReq.Drop.References {
			fmt.Fprintf(&rb, "- %s: %s\n", rf.Name, rf.Path)
		}
		promptBody += rb.String()
	}
	if wantString {
		promptBody += "\n\nReturn ONLY valid JSON: {\"result\":\"<your concise answer>\"}."
	} else {
		if strings.Contains(schemaOverride, `"suggestions"`) && strings.TrimSpace(parentReq.NeighborCatalog) != "" && (parentReq.Drop == nil || parentReq.Drop.AllowsSuggestNext()) {
			promptBody += "\n\nNode Registry (autonomously decide whether to populate optional `suggestions` 0..3 items with registered node IDs, or `[]` when none needed):\n" + parentReq.NeighborCatalog
		}
		promptBody += "\n\nReturn ONLY valid JSON matching the requested schema."
	}
	subDrop.Process = promptBody

	var capturedSID string
	subReq := RunRequest{
		PlanID:          parentReq.PlanID,
		RunID:           subID,
		Drop:            subDrop,
		Input:           parentReq.Input,
		InputFile:       parentReq.InputFile,
		InputText:       parentReq.InputText,
		OutDir:          parentReq.OutDir,
		WorkDir:         workDir,
		SessionID:       newUUIDv4(),
		ResumeSessionID: resumeSID,
		Model:           resolvedModel,
		Permission:      ResolvePermission(subDrop, opts),
		KeepSession:     keepSession,
		Params:          parentReq.Params,
		Vars:            parentReq.Vars,
		SchemaOverride:  schemaOverride,
		OnSessionID:     func(sid string) { capturedSID = sid },
	}
	rawOut, subRawLog, err := adapter.Run(actx, subReq, nil)
	if u := ExtractUsageFromRawLog(subRawLog); !u.IsZero() && parentReq.OnUsage != nil {
		parentReq.OnUsage(u)
	}
	if err != nil && subReq.ResumeSessionID != "" && actx.Err() == nil {
		if a.orch.sessions != nil {
			a.orch.sessions.Reset(sessKey)
		}
		turn = 1
		subReq.ResumeSessionID = ""
		subReq.SessionID = newUUIDv4()
		capturedSID = ""
		rawOut, subRawLog, err = adapter.Run(actx, subReq, nil)
		if u := ExtractUsageFromRawLog(subRawLog); !u.IsZero() && parentReq.OnUsage != nil {
			parentReq.OnUsage(u)
		}
	}
	if err == nil && effSessionMode == drop.SessionContinue && a.orch.sessions != nil {
		finalSID := capturedSID
		if finalSID == "" {
			finalSID = subReq.ResumeSessionID
		}
		if finalSID == "" {
			finalSID = subReq.SessionID
		}
		a.orch.sessions.Record(sessKey, engName, finalSID, turn, time.Now())
	}
	if err != nil {
		emitSub(StatusFail, err.Error())
		return nil, fmt.Errorf("sub-agent %s (%s) failed: %w", engName, roleTag, err)
	}

	candidate := extractJSONObject(rawOut)
	if wantString {
		var box struct {
			Result string `json:"result"`
		}
		if err := json.Unmarshal(candidate, &box); err == nil && box.Result != "" {
			emitSub(StatusPass, truncateStr(box.Result, 44))
			return box.Result, nil
		}
		outStr := strings.TrimSpace(string(rawOut))
		emitSub(StatusPass, truncateStr(outStr, 44))
		return outStr, nil
	}

	var parsed any
	if err := json.Unmarshal(candidate, &parsed); err != nil {
		emitSub(StatusFail, "invalid JSON")
		return nil, fmt.Errorf("sub-agent %s returned invalid JSON: %w", engName, err)
	}
	emitSub(StatusPass, "structured JSON ok")
	return parsed, nil
}

func writeRPCResp(conn net.Conn, resp wfRPCResponse) {
	data, _ := json.Marshal(resp)
	data = append(data, '\n')
	_, _ = conn.Write(data)
}
