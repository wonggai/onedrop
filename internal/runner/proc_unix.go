//go:build unix

package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// StreamCommandPGID starts cmd in its own process group (PGID = PID), streams stdout/stderr lines
// to onLine, and terminates the entire process tree in <200ms on context cancellation.
func StreamCommandPGID(ctx context.Context, cmd *exec.Cmd, onLine func(line string)) (string, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", fmt.Errorf("stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}

	pgid := cmd.Process.Pid
	var (
		mu   sync.Mutex
		logs strings.Builder
		wg   sync.WaitGroup
	)
	readPipe := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			mu.Lock()
			if logs.Len() < 128*1024 {
				logs.WriteString(line)
				logs.WriteByte('\n')
			}
			mu.Unlock()
			if onLine != nil {
				onLine(line)
			}
		}
	}

	wg.Add(2)
	go readPipe(stdout)
	go readPipe(stderr)

	waitDone := make(chan error, 1)
	go func() {
		wg.Wait()
		waitDone <- cmd.Wait()
	}()

	select {
	case waitErr := <-waitDone:
		mu.Lock()
		raw := logs.String()
		mu.Unlock()
		return raw, waitErr
	case <-ctx.Done():
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-waitDone:
		case <-time.After(80 * time.Millisecond):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			select {
			case <-waitDone:
			case <-time.After(80 * time.Millisecond):
			}
		}
		mu.Lock()
		raw := logs.String()
		mu.Unlock()
		return raw, ctx.Err()
	}
}
