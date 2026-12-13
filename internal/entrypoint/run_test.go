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

package entrypoint

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

const (
	fakeModeEnv = "FAKE_CC_MODE"
	kSubtype    = "subtype"
	kIsError    = "is_error"
	vSuccess    = "success"
	kType       = "type"
	kResult     = "result"
)

// TestMain doubles as a fake Claude Code binary when FAKE_CC_MODE is set: the
// tests run this test binary as the CLI.
func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeModeEnv); mode != "" {
		os.Exit(fakeCLI(mode))
	}
	os.Exit(m.Run())
}

func emit(v any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func fakeCLI(mode string) int {
	prompt, _ := io.ReadAll(os.Stdin)
	keys := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		keys = append(keys, strings.SplitN(kv, "=", 2)[0])
	}
	emit(map[string]any{kType: "system", kSubtype: "init", "env": keys, "args": os.Args[1:]})
	switch mode {
	case vSuccess:
		_ = os.WriteFile("out.txt", prompt, 0o600)
		emit(map[string]any{kType: "rate_limit_event", "rate_limit_info": map[string]any{
			"status": "allowed_warning", "utilization": 0.8, "resetsAt": 1_798_000_000, "rateLimitType": "seven_day"}})
		emit(map[string]any{kType: kResult, kSubtype: vSuccess, kIsError: false, kResult: "done",
			"num_turns": 3, "duration_ms": 1200, "total_cost_usd": 0.0123,
			"usage": map[string]any{"input_tokens": 100, "output_tokens": 20, "cache_read_input_tokens": 5}})
		return 0
	case "limit":
		emit(map[string]any{kType: "rate_limit_event", "rate_limit_info": map[string]any{
			"status": "rejected", "utilization": 1, "resetsAt": 1_798_000_000_000, "rateLimitType": "five_hour"}})
		emit(map[string]any{kType: kResult, kSubtype: "error_during_execution", kIsError: true,
			"errors": []string{"usage limit"}})
		return 1
	case "leak":
		// A CLI that quotes a credential in its error, as a misbehaving tool or a
		// prompt injection might.
		emit(map[string]any{kType: kResult, kSubtype: "error_during_execution", kIsError: true,
			"errors": []string{"auth failed with token " + leakedToken() + " for https://x-access-token:" + leakedToken() + "@git.example.com"}})
		return 1
	case "max-turns":
		emit(map[string]any{kType: kResult, kSubtype: "error_max_turns", kIsError: true, "num_turns": 2})
		return 1
	case "no-result":
		return 0
	case "big":
		_ = os.WriteFile("big.txt", []byte(strings.Repeat("x", 8192)), 0o600)
		emit(map[string]any{kType: kResult, kSubtype: vSuccess, kResult: "done"})
		return 0
	case "hang":
		child := exec.Command(os.Args[0])
		child.Env = []string{fakeModeEnv + "=sleep"}
		_ = child.Start()
		_ = os.WriteFile(os.Getenv("FAKE_PID_FILE"), []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		time.Sleep(time.Hour)
	case "sleep":
		signalIgnore()
		time.Sleep(time.Hour)
	}
	return 2
}

// signalIgnore makes the grandchild ignore SIGTERM, so only SIGKILL of the group stops it.
func signalIgnore() { signal.Ignore(syscall.SIGTERM) }

// testAdapter is ClaudeCode plus the fake's mode, so the fake gets it through
// the same environment allowlist the real CLI gets.
type testAdapter struct {
	*ClaudeCode
	extra []string
}

func (a *testAdapter) Env() []string { return append(a.ClaudeCode.Env(), a.extra...) }

func newTestAdapter(t *testing.T, extra ...string) *testAdapter {
	t.Helper()
	cc, err := NewClaudeCode()
	if err != nil {
		t.Fatal(err)
	}
	return &testAdapter{ClaudeCode: cc, extra: extra}
}

type run struct {
	rep    runner.Report
	code   int
	ws     string
	out    string
	stream []map[string]any
}

func runFake(t *testing.T, mode string, edit func(*Options), extra ...string) run {
	t.Helper()
	ws, commit := repo(t)
	out := filepath.Join(t.TempDir(), "out")
	env := map[string]string{"HOME": t.TempDir(), TokenEnv: "REPLACE_ME-token", "ANTHROPIC_API_KEY": "REPLACE_ME-key",
		"ANTHROPIC_BASE_URL": "https://proxy.example.com", "OTEL_SERVICE_NAME": "x"}
	o := Options{
		CLI: os.Args[0], Workspace: ws, OutputDir: out, Scratch: t.TempDir(), Commit: commit,
		Prompt: "do the thing", Timeout: 30 * time.Second, KillGrace: 200 * time.Millisecond,
		Settings: Settings{Model: "m", MaxTurns: 5, AllowedTools: []string{"Read", "Bash(git log *)"}},
		Getenv:   func(k string) string { return env[k] }, Stderr: io.Discard,
	}
	if edit != nil {
		edit(&o)
	}
	a := newTestAdapter(t, append([]string{fakeModeEnv + "=" + mode}, extra...)...)
	rep, code := Run(context.Background(), a, o)
	r := run{rep: rep, code: code, ws: ws, out: out}
	if f, err := os.Open(filepath.Join(out, runner.StreamFile)); err == nil {
		defer func() { _ = f.Close() }()
		for s := bufio.NewScanner(f); s.Scan(); {
			var m map[string]any
			if json.Unmarshal(s.Bytes(), &m) == nil {
				r.stream = append(r.stream, m)
			}
		}
	}
	return r
}

func TestSuccess(t *testing.T) {
	r := runFake(t, vSuccess, nil)
	if r.code != 0 || r.rep.Result != switchyardv1alpha1.RunResultSucceeded {
		t.Fatalf("exit %d, report %+v", r.code, r.rep)
	}
	u := r.rep.Usage
	if u == nil || *u.InputTokens != 100 || *u.OutputTokens != 20 || *u.CacheReadTokens != 5 || *u.Turns != 3 ||
		u.CostUSD != "0.0123" {
		t.Errorf("usage %+v", u)
	}
	if r.rep.Quota == nil || r.rep.Quota.Exhausted != nil || r.rep.Quota.Meters[0].Kind != "seven_day" ||
		r.rep.Quota.Meters[0].Utilization != "0.8" {
		t.Errorf("quota %+v", r.rep.Quota)
	}
	for _, f := range []string{runner.StreamFile, runner.ResultFile, runner.PatchFile} {
		if _, err := os.Stat(filepath.Join(r.out, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	patch, _ := os.ReadFile(filepath.Join(r.out, runner.PatchFile))
	if !strings.Contains(string(patch), "+do the thing") {
		t.Errorf("patch lacks the CLI's change (the prompt arrives on stdin):\n%s", patch)
	}
}

func TestCLIGetsOnlyAllowlistedEnvAndSafeFlags(t *testing.T) {
	r := runFake(t, vSuccess, nil)
	init := r.stream[0]
	rawEnv := init["env"].([]any)
	env := make([]string, 0, len(rawEnv))
	for _, k := range rawEnv {
		env = append(env, k.(string))
	}
	for _, bad := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"} {
		if slices.Contains(env, bad) {
			t.Errorf("CLI got %s", bad)
		}
	}
	for _, want := range []string{TokenEnv, "HOME", "PATH", "CLAUDE_CODE_SUBPROCESS_ENV_SCRUB",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_AUTOUPDATER"} {
		if !slices.Contains(env, want) {
			t.Errorf("CLI lacks %s (got %v)", want, env)
		}
	}
	rawArgs := init["args"].([]any)
	args := make([]string, 0, len(rawArgs))
	for _, a := range rawArgs {
		args = append(args, a.(string))
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--print", "--output-format stream-json", "--setting-sources user",
		"--permission-mode bypassPermissions", "--model m", "--max-turns 5", "--allowedTools=Bash(git log *)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %s", want, joined)
		}
	}
}

func TestProxyEnvReachesTheCLI(t *testing.T) {
	a := testAdapterStub{}
	env := map[string]string{"HTTPS_PROXY": "http://proxy.example.com:3128", "no_proxy": ".svc", "FTP_PROXY": "x"}
	got := environment(a, Options{Getenv: func(k string) string { return env[k] }})
	for _, want := range []string{"HTTPS_PROXY=http://proxy.example.com:3128", "no_proxy=.svc"} {
		if !slices.Contains(got, want) {
			t.Errorf("CLI env lacks %s: %v", want, got)
		}
	}
	if slices.Contains(got, "FTP_PROXY=x") {
		t.Errorf("CLI env has FTP_PROXY: %v", got)
	}
}

type testAdapterStub struct{ Adapter }

func (testAdapterStub) Env() []string     { return nil }
func (testAdapterStub) PassEnv() []string { return nil }

func TestPermissionModes(t *testing.T) {
	c := &ClaudeCode{}
	for mode, want := range map[switchyardv1alpha1.PermissionMode]string{
		"": "bypassPermissions", switchyardv1alpha1.PermissionModeBypassPermissions: "bypassPermissions",
		switchyardv1alpha1.PermissionModeAcceptEdits: "acceptEdits", switchyardv1alpha1.PermissionModeDontAsk: "dontAsk",
	} {
		args := strings.Join(c.Args(Settings{PermissionMode: mode}), " ")
		if !strings.Contains(args, "--permission-mode "+want) || strings.Contains(args, "dangerously") {
			t.Errorf("%q: %s", mode, args)
		}
	}
}

func TestUsageLimit(t *testing.T) {
	r := runFake(t, "limit", nil)
	if r.code != runner.ExitQuotaExhausted || r.rep.Result != switchyardv1alpha1.RunResultQuotaExhausted {
		t.Fatalf("exit %d, report %+v", r.code, r.rep)
	}
	q := r.rep.Quota
	want := time.Unix(1_798_000_000, 0).UTC()
	if q == nil || q.Exhausted == nil || !*q.Exhausted || q.ResetsAt == nil || !q.ResetsAt.Time.Equal(want) ||
		q.Meters[0].Kind != "five_hour" || q.Meters[0].Utilization != "1" {
		t.Fatalf("quota %+v", q)
	}
	if _, err := r.rep.Encode(); err != nil {
		t.Fatal(err)
	}
}

func TestMaxTurnsIsFailed(t *testing.T) {
	r := runFake(t, "max-turns", nil)
	if r.code != 1 || r.rep.Result != switchyardv1alpha1.RunResultFailed ||
		!strings.Contains(r.rep.Message, "error_max_turns") {
		t.Fatalf("exit %d, report %+v", r.code, r.rep)
	}
}

// leakedToken is token-shaped, built at run time so secret scanners ignore this file.
func leakedToken() string { return "sk-ant-oat01-" + strings.Repeat("Qz7", 30) }

func TestReportNeverCarriesAToken(t *testing.T) {
	r := runFake(t, "leak", nil)
	b, err := r.rep.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), leakedToken()) || strings.Contains(string(b), "Qz7Qz7") {
		t.Fatalf("token in the termination report: %s", b)
	}
	if !strings.Contains(string(b), "[REDACTED]") || !strings.Contains(string(b), "auth failed") {
		t.Fatalf("want a redacted but useful message, got %s", b)
	}
}

func TestNoResultIsFailed(t *testing.T) {
	r := runFake(t, "no-result", nil)
	if r.code != 1 || r.rep.Result != switchyardv1alpha1.RunResultFailed {
		t.Fatalf("exit %d, report %+v", r.code, r.rep)
	}
}

func TestRunPatchTooLarge(t *testing.T) {
	r := runFake(t, "big", func(o *Options) { o.PatchLimit = 1024 })
	if r.code != 1 || r.rep.Result != switchyardv1alpha1.RunResultPatchTooLarge {
		t.Fatalf("exit %d, report %+v", r.code, r.rep)
	}
	if _, err := os.Stat(filepath.Join(r.out, runner.PatchFile)); err == nil {
		t.Error("an oversized patch was written")
	}
}

func TestTimeoutKillsTheWholeProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	start := time.Now()
	r := runFake(t, "hang", func(o *Options) { o.Timeout = time.Second }, "FAKE_PID_FILE="+pidFile)
	if r.code != runner.ExitTimeout || r.rep.Result != switchyardv1alpha1.RunResultTimeout {
		t.Fatalf("exit %d, report %+v", r.code, r.rep)
	}
	if time.Since(start) > 15*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(b))
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("subprocess %d that ignores SIGTERM outlived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{
		runner.EnvWorkspace: "/workspace", runner.EnvCommit: "abc", runner.EnvPrompt: "p",
		runner.EnvTimeoutSeconds: "60", runner.EnvMaxTurns: "7", runner.EnvAllowedTools: "Read\nBash(git log *)\n",
	}
	o, err := FromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if o.Timeout != time.Minute || o.Settings.MaxTurns != 7 || len(o.Settings.AllowedTools) != 2 ||
		o.OutputDir != runner.DefaultOutputDir {
		t.Errorf("%+v", o)
	}
	env[runner.EnvTimeoutSeconds] = "soon"
	if _, err := FromEnv(func(k string) string { return env[k] }); err == nil {
		t.Error("accepted a bad timeout")
	}
}
