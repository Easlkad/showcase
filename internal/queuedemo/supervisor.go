package queuedemo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"time"
)

var ErrCooldown = errors.New("wait before stopping another worker")
var ErrNoWorker = errors.New("demo worker is restarting")

// Supervisor owns exactly one child; no Docker socket, PID input or shell.
type Supervisor struct {
	mu                   sync.Mutex
	child                *exec.Cmd
	nextKill             time.Time
	Kills                int
	state                string
	generation           int
	startedAt, crashedAt time.Time
}

func (s *Supervisor) Run(ctx context.Context) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, path, "-worker")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			return err
		}
		s.mu.Lock()
		s.child = cmd
		s.state = "running"
		s.generation++
		s.startedAt = time.Now().UTC()
		s.mu.Unlock()
		_ = cmd.Wait()
		s.mu.Lock()
		s.child = nil
		s.state = "crashed"
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
		s.mu.Lock()
		s.state = "restarting"
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
	return nil
}

func (s *Supervisor) Kill() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Now().Before(s.nextKill) {
		return ErrCooldown
	}
	if s.child == nil {
		return ErrNoWorker
	}
	if err := s.child.Process.Kill(); err != nil {
		return err
	}
	s.nextKill = time.Now().Add(30 * time.Second)
	s.Kills++
	s.state = "crashed"
	s.crashedAt = time.Now().UTC()
	return nil
}

type WorkerSnapshot struct {
	State                string
	Generation           int
	StartedAt, CrashedAt time.Time
}

func (s *Supervisor) Snapshot() WorkerSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.state
	if state == "" {
		state = "restarting"
	}
	return WorkerSnapshot{state, s.generation, s.startedAt, s.crashedAt}
}

func (s *Supervisor) Status() (bool, int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seconds := max(0, int(time.Until(s.nextKill).Seconds())+1)
	return s.child != nil, s.Kills, seconds
}
