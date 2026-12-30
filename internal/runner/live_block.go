package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"onedrop/internal/drop"
)

const maxLiveOutputBytes = 1024 * 1024 // 1 MiB cap per stream

var (
	liveSDKOnce sync.Once
	liveSDKDir  string
)

func sdkDirForLive(scriptPath string) string {
	if !strings.EqualFold(filepath.Ext(strings.TrimSpace(scriptPath)), ".py") {
		return ""
	}
	liveSDKOnce.Do(func() {
		dir, err := os.MkdirTemp("", "onedrop-live-sdk-*")
		if err != nil {
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "onedrop_sdk.py"), embeddedWorkflowSDK, 0o644); err != nil {
			_ = os.RemoveAll(dir)
			return
		}
		liveSDKDir = dir
	})
	return liveSDKDir
}

// LiveBlockRequest describes a zero-trace deterministic script execution for a live card slot.
type LiveBlockRequest struct {
	Drop       *drop.Drop
	Spec       drop.LiveBlockSpec
	Reason     string            // "open" | "interval" | "manual"
	Params     map[string]string // immutable card snapshot params
	InputText  string
	InputFiles []string
	Vars       map[string]string
	WorkDir    string
}

// LiveBlockResult holds the structured output produced by a deterministic live block script.
type LiveBlockResult struct {
	BlockID  string        `json:"block_id"`
	Noop     bool          `json:"noop,omitempty"`
	Blocks   []CardBlock   `json:"blocks,omitempty"`
	Headline string        `json:"headline,omitempty"`
	Metric   string        `json:"metric,omitempty"`
	Status   string        `json:"status,omitempty"`
	Duration time.Duration `json:"duration_ms"`
}

type rawLivePayload struct {
	Noop     bool            `json:"noop,omitempty"`
	Type     string          `json:"type,omitempty"`
	Status   json.RawMessage `json:"status,omitempty"`
	Headline json.RawMessage `json:"headline,omitempty"`
	Metric   json.RawMessage `json:"metric,omitempty"`
	Blocks   rawJSONArray    `json:"blocks,omitempty"`
}

type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.max > 0 && c.buf.Len() < c.max {
		rem := c.max - c.buf.Len()
		if len(p) > rem {
			_, _ = c.buf.Write(p[:rem])
		} else {
			_, _ = c.buf.Write(p)
		}
	}
	return len(p), nil
}

// RunLiveBlock executes a drop-local deterministic script inside its own PGID with zero disk log writes.
func RunLiveBlock(ctx context.Context, req LiveBlockRequest) (LiveBlockResult, error) {
	started := time.Now()
	if req.Drop == nil {
		return LiveBlockResult{}, errors.New("missing drop")
	}
	scriptPath, err := req.Drop.ResolvedLiveSource(req.Spec)
	if err != nil {
		return LiveBlockResult{}, err
	}
	fi, statErr := os.Stat(scriptPath)
	if statErr != nil || fi.IsDir() {
		return LiveBlockResult{}, fmt.Errorf("live script missing: %s", req.Spec.Source)
	}

	reason := strings.ToLower(strings.TrimSpace(req.Reason))
	switch reason {
	case "open", "interval", "manual":
	default:
		reason = "open"
	}

	timeout := req.Spec.EffectiveTimeout()
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	extraEnv := []string{
		"ONEDROP_DROP_ID=" + req.Drop.ID,
		"ONEDROP_DROP_DIR=" + req.Drop.Dir,
		"ONEDROP_LIVE=1",
		"ONEDROP_LIVE_BLOCK_ID=" + req.Spec.ID,
		"ONEDROP_LIVE_REASON=" + reason,
	}
	if len(req.InputText) <= 16*1024 {
		extraEnv = append(extraEnv, "ONEDROP_INPUT_TEXT="+req.InputText)
	}
	if len(req.InputFiles) > 0 {
		extraEnv = append(extraEnv, "ONEDROP_INPUT_FILE="+req.InputFiles[0])
		joined := strings.Join(req.InputFiles, "\n")
		if len(joined) <= 16*1024 {
			extraEnv = append(extraEnv, "ONEDROP_INPUT_FILES="+joined)
		}
	}
	for k, v := range req.Vars {
		if norm := normalizeEnvIdent(k); norm != "" {
			extraEnv = append(extraEnv, "ONEDROP_VAR_"+norm+"="+v)
		}
	}
	for k, v := range req.Params {
		if norm := normalizeEnvIdent(k); norm != "" {
			extraEnv = append(extraEnv, "ONEDROP_PARAM_"+norm+"="+v)
		}
	}

	cmd := exec.Command(scriptPath)
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		workDir = strings.TrimSpace(req.Drop.CWD)
	}
	if workDir != "" {
		expanded := expandHomePath(workDir)
		if info, err := os.Stat(expanded); err == nil && info.IsDir() {
			cmd.Dir = expanded
		}
	}
	if cmd.Dir == "" && req.Drop.Dir != "" {
		cmd.Dir = req.Drop.Dir
	}
	cmd.Env = buildProcessEnv(req.Drop.Dir, sdkDirForLive(scriptPath), extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var stdout, stderr cappedBuffer
	stdout.max = maxLiveOutputBytes
	stderr.max = maxLiveOutputBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return LiveBlockResult{}, fmt.Errorf("start live script: %w", err)
	}
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(80 * time.Millisecond):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-done
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return LiveBlockResult{BlockID: req.Spec.ID, Duration: time.Since(started)}, fmt.Errorf("live script timeout (%s)", timeout)
		}
		return LiveBlockResult{BlockID: req.Spec.ID, Duration: time.Since(started)}, runCtx.Err()
	}

	dur := time.Since(started)
	if waitErr != nil {
		errTxt := strings.TrimSpace(stderr.buf.String())
		if errTxt == "" {
			errTxt = strings.TrimSpace(stdout.buf.String())
		}
		if errTxt != "" {
			return LiveBlockResult{BlockID: req.Spec.ID, Duration: dur}, fmt.Errorf("%v: %s", waitErr, errTxt)
		}
		return LiveBlockResult{BlockID: req.Spec.ID, Duration: dur}, waitErr
	}

	rawOut := bytes.TrimSpace(stdout.buf.Bytes())
	if len(rawOut) == 0 {
		return LiveBlockResult{BlockID: req.Spec.ID, Duration: dur}, errors.New("live script produced empty output")
	}

	candidate := extractJSONObject(rawOut)
	var parsed rawLivePayload
	if err := json.Unmarshal(candidate, &parsed); err != nil {
		return LiveBlockResult{BlockID: req.Spec.ID, Duration: dur}, fmt.Errorf("invalid live JSON: %w", err)
	}
	if parsed.Noop {
		return LiveBlockResult{
			BlockID:  req.Spec.ID,
			Noop:     true,
			Duration: dur,
		}, nil
	}

	var decoded []CardBlock
	if len(parsed.Blocks) > 0 {
		for _, rb := range parsed.Blocks {
			var blk CardBlock
			if err := json.Unmarshal(rb, &blk); err == nil {
				decoded = append(decoded, blk)
			}
		}
	} else if strings.TrimSpace(parsed.Type) != "" {
		var single CardBlock
		if err := json.Unmarshal(candidate, &single); err == nil {
			decoded = append(decoded, single)
		}
	}

	allowed := make(map[string]bool, len(req.Spec.Blocks))
	for _, bt := range req.Spec.Blocks {
		allowed[strings.ToLower(strings.TrimSpace(bt))] = true
	}
	sanitized := sanitizeBlocks(decoded, req.Drop)
	filtered := make([]CardBlock, 0, len(sanitized))
	for _, blk := range sanitized {
		if allowed[strings.ToLower(strings.TrimSpace(blk.Type))] {
			filtered = append(filtered, blk)
		}
	}
	if len(filtered) == 0 {
		return LiveBlockResult{BlockID: req.Spec.ID, Duration: dur}, fmt.Errorf("live script returned no blocks matching %v", req.Spec.Blocks)
	}

	return LiveBlockResult{
		BlockID:  req.Spec.ID,
		Blocks:   filtered,
		Headline: strings.TrimSpace(coerceJSONString(parsed.Headline)),
		Metric:   strings.TrimSpace(coerceJSONString(parsed.Metric)),
		Status:   strings.ToLower(strings.TrimSpace(coerceJSONString(parsed.Status))),
		Duration: dur,
	}, nil
}
