package acp

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// SpawnOptions configures how SpawnClient launches an ACP Agent subprocess.
type SpawnOptions struct {
	Command  string
	Args     []string
	Dir      string
	Env      []string
	OnStderr func(line string)
}

// SpawnedClient wraps a Client connected to a managed ACP Agent subprocess.
type SpawnedClient struct {
	*Client
	cmd       *exec.Cmd
	stdin     io.Closer
	stderrWG  sync.WaitGroup
	closeOnce sync.Once
}

// SpawnClient launches an ACP Agent subprocess and connects a Client to its stdin/stdout.
func SpawnClient(ctx context.Context, opts SpawnOptions, handler ClientHandler) (*SpawnedClient, error) {
	if opts.Command == "" {
		return nil, fmt.Errorf("acp: SpawnOptions.Command is required")
	}
	cmd := exec.Command(opts.Command, opts.Args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if len(opts.Env) > 0 {
		cmd.Env = opts.Env
	}
	configureProcessGroup(cmd)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("acp stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("acp start %s: %w", opts.Command, err)
	}

	sc := &SpawnedClient{
		Client: NewClient(stdoutPipe, stdinPipe, handler),
		cmd:    cmd,
		stdin:  stdinPipe,
	}

	sc.stderrWG.Add(1)
	go func() {
		defer sc.stderrWG.Done()
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			if opts.OnStderr != nil {
				opts.OnStderr(scanner.Text())
			}
		}
	}()

	// If the caller's lifetime ctx is canceled, clean up the subprocess automatically.
	go func() {
		select {
		case <-ctx.Done():
			_ = sc.Shutdown(context.Background())
		case <-sc.Done():
		}
	}()

	return sc, nil
}

// PID returns the OS process ID of the spawned ACP Agent.
func (s *SpawnedClient) PID() int {
	if s.cmd != nil && s.cmd.Process != nil {
		return s.cmd.Process.Pid
	}
	return 0
}

// Shutdown closes stdin, waits gracefully for exit, and terminates the process tree if needed.
func (s *SpawnedClient) Shutdown(ctx context.Context) error {
	var waitErr error
	s.closeOnce.Do(func() {
		_ = s.Client.Close()
		_ = s.stdin.Close()

		done := make(chan error, 1)
		go func() {
			s.stderrWG.Wait()
			done <- s.cmd.Wait()
		}()

		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()

		select {
		case waitErr = <-done:
		case <-ctx.Done():
			killProcessGroup(s.cmd)
			waitErr = <-done
		case <-timer.C:
			killProcessGroup(s.cmd)
			waitErr = <-done
		}
	})
	return waitErr
}
