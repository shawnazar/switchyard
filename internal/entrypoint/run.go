/*
Copyright 2026 The switchyard Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package entrypoint wraps a coding CLI in the job pod's cli container. It starts
// the CLI unmodified with the task's settings, captures its stream, enforces the
// timeout, builds the patch, and reports the outcome to the controller through
// the runner contract (exit code and termination message). It never changes
// prompts or responses.
package entrypoint

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

// Settings are the task settings the CLI receives, read from the runner env.
type Settings struct {
	Model           string
	Effort          string
	MaxTurns        int
	MaxBudgetUSD    string
	PermissionMode  switchyardv1alpha1.PermissionMode
	AllowedTools    []string
	DisallowedTools []string
}

// Outcome is what an adapter learned from the CLI's stream.
type Outcome struct {
	// Result is the CLI's final result event, written as result.json. Nil if none.
	Result []byte
	// IsError is true when the final result reports an error.
	IsError bool
	// LimitHit is true when the CLI reported a usage limit.
	LimitHit bool
	Quota    *switchyardv1alpha1.QuotaStatus
	Usage    *switchyardv1alpha1.Usage
	Message  string
}

// Adapter holds what differs per CLI.
type Adapter interface {
	// Args are the CLI's arguments for these settings. The prompt goes to stdin.
	Args(Settings) []string
	// Env is the environment the CLI gets on top of the base allowlist.
	Env() []string
	// PassEnv names variables copied from the entrypoint's environment, such as the login token.
	PassEnv() []string
	// Observe sees each line of the CLI's stdout, in order.
	Observe(line []byte)
	// Outcome is called once the CLI has exited.
	Outcome() Outcome
}

// Options for one run.
type Options struct {
	CLI        string // CLI binary
	Git        string // git binary for the patch; default "git"
	Workspace  string
	OutputDir  string
	Scratch    string // private scratch space; default os.TempDir()
	Commit     string
	Prompt     string
	Settings   Settings
	Timeout    time.Duration
	KillGrace  time.Duration // between SIGTERM and SIGKILL; default 10s
	PatchLimit int64         // default 10 MiB
	Getenv     func(string) string
	Stderr     io.Writer
}

const (
	defaultKillGrace  = 10 * time.Second
	defaultPatchLimit = 10 << 20
	exitFailed        = 1
)

// FromEnv reads Options from the runner contract's environment.
func FromEnv(getenv func(string) string) (Options, error) {
	o := Options{
		Workspace: getenv(runner.EnvWorkspace),
		OutputDir: getenv(runner.EnvOutputDir),
		Commit:    getenv(runner.EnvCommit),
		Prompt:    getenv(runner.EnvPrompt),
		Getenv:    getenv,
		Settings: Settings{
			Model:           getenv(runner.EnvModel),
			Effort:          getenv(runner.EnvEffort),
			MaxBudgetUSD:    getenv(runner.EnvMaxBudgetUSD),
			PermissionMode:  switchyardv1alpha1.PermissionMode(getenv(runner.EnvPermissionMode)),
			AllowedTools:    lines(getenv(runner.EnvAllowedTools)),
			DisallowedTools: lines(getenv(runner.EnvDisallowedTools)),
		},
	}
	if o.OutputDir == "" {
		o.OutputDir = runner.DefaultOutputDir
	}
	if f := getenv(runner.EnvPromptFile); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return o, fmt.Errorf("reading prompt: %w", err)
		}
		o.Prompt = string(b)
	}
	if o.Prompt == "" || o.Workspace == "" || o.Commit == "" {
		return o, errors.New("prompt, workspace and commit must be set")
	}
	if v := getenv(runner.EnvMaxTurns); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return o, fmt.Errorf("%s must be a positive integer", runner.EnvMaxTurns)
		}
		o.Settings.MaxTurns = n
	}
	secs, err := strconv.Atoi(getenv(runner.EnvTimeoutSeconds))
	if err != nil || secs < 1 {
		return o, fmt.Errorf("%s must be a positive integer", runner.EnvTimeoutSeconds)
	}
	o.Timeout = time.Duration(secs) * time.Second
	return o, nil
}

// Run runs the CLI once and returns the report and the container's exit code.
func Run(ctx context.Context, a Adapter, o Options) (runner.Report, int) {
	o = withDefaults(o)
	if err := os.MkdirAll(o.OutputDir, 0o700); err != nil {
		return failed(err), exitFailed
	}
	stream, err := os.Create(filepath.Join(o.OutputDir, runner.StreamFile))
	if err != nil {
		return failed(err), exitFailed
	}
	defer func() { _ = stream.Close() }()

	runCtx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	cmd := exec.Command(o.CLI, a.Args(o.Settings)...)
	cmd.Dir = o.Workspace
	cmd.Env = environment(a, o)
	cmd.Stdin = strings.NewReader(o.Prompt)
	cmd.Stderr = o.Stderr
	// Its own process group, so the timeout and the cleanup reach every
	// subprocess the agent started, not just the CLI.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return failed(err), exitFailed
	}
	if err := cmd.Start(); err != nil {
		return failed(fmt.Errorf("starting the CLI: %w", err)), exitFailed
	}
	pgid := cmd.Process.Pid

	copied := make(chan error, 1)
	go func() { copied <- copyLines(stdout, stream, a) }()
	stopped := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			_ = syscall.Kill(-pgid, syscall.SIGTERM)
			select {
			case <-stopped:
			case <-time.After(o.KillGrace):
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		case <-stopped:
		}
	}()
	copyErr := <-copied
	waitErr := cmd.Wait()
	close(stopped)
	// Nothing the agent started may outlive the CLI: the patch is built next.
	_ = syscall.Kill(-pgid, syscall.SIGKILL)

	timedOut := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	out := a.Outcome()
	if out.Result != nil {
		if err := os.WriteFile(filepath.Join(o.OutputDir, runner.ResultFile), out.Result, 0o600); err != nil {
			return failed(err), exitFailed
		}
	}
	rep := runner.Report{Quota: out.Quota, Usage: out.Usage, Message: out.Message}

	patch, patchErr := Patch(context.Background(), o.Git, o.Workspace, o.Commit, o.Scratch, o.PatchLimit)
	if patchErr == nil {
		if err := os.WriteFile(filepath.Join(o.OutputDir, runner.PatchFile), patch, 0o600); err != nil {
			return failed(err), exitFailed
		}
	}

	switch {
	case out.LimitHit:
		rep.Result = switchyardv1alpha1.RunResultQuotaExhausted
		return rep, runner.ExitQuotaExhausted
	case timedOut:
		rep.Result = switchyardv1alpha1.RunResultTimeout
		rep.Message = fmt.Sprintf("stopped after %s", o.Timeout)
		return rep, runner.ExitTimeout
	case waitErr != nil || copyErr != nil || out.IsError || out.Result == nil:
		rep.Result = switchyardv1alpha1.RunResultFailed
		if rep.Message == "" {
			rep.Message = firstErr(waitErr, copyErr, errors.New("the CLI reported no result")).Error()
		}
		return rep, exitFailed
	case errors.Is(patchErr, ErrPatchTooLarge):
		rep.Result = switchyardv1alpha1.RunResultPatchTooLarge
		rep.Message = patchErr.Error()
		return rep, exitFailed
	case patchErr != nil:
		rep.Result = switchyardv1alpha1.RunResultFailed
		rep.Message = "building the patch: " + patchErr.Error()
		return rep, exitFailed
	}
	rep.Result = switchyardv1alpha1.RunResultSucceeded
	return rep, 0
}

func withDefaults(o Options) Options {
	if o.Git == "" {
		o.Git = "git"
	}
	if o.Scratch == "" {
		o.Scratch = os.TempDir()
	}
	if o.KillGrace <= 0 {
		o.KillGrace = defaultKillGrace
	}
	if o.PatchLimit <= 0 {
		o.PatchLimit = defaultPatchLimit
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Stderr == nil {
		o.Stderr = os.Stderr
	}
	return o
}

// environment is the CLI's whole environment: a fixed base, the adapter's
// variables, the variables it passes through, TRACEPARENT, the proxy
// variables, and OTEL_*.
// Nothing else from the pod reaches the CLI.
func environment(a Adapter, o Options) []string {
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	for _, k := range []string{"HOME", "TMPDIR", "TRACEPARENT",
		"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy"} {
		if v := o.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	for _, k := range a.PassEnv() {
		if v := o.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "OTEL_") {
			env = append(env, kv)
		}
	}
	return append(env, a.Env()...)
}

func copyLines(r io.Reader, w io.Writer, a Adapter) error {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if _, werr := w.Write(line); werr != nil {
				return werr
			}
			a.Observe(bytes.TrimRight(line, "\r\n"))
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func failed(err error) runner.Report {
	return runner.Report{Result: switchyardv1alpha1.RunResultFailed, Message: err.Error()}
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func lines(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
