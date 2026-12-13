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

package main

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

const envMode = "FAKECLI_MODE"

var clock = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

type result struct {
	code     int
	out, log string
	stdout   string
	stderr   string
}

func runFake(t *testing.T, ctx context.Context, env map[string]string) result {
	t.Helper()
	dir := t.TempDir()
	r := result{out: filepath.Join(dir, "out"), log: filepath.Join(dir, "termination-log")}
	env[runner.EnvOutputDir] = r.out
	env[runner.EnvTerminationLog] = r.log
	var stdout, stderr bytes.Buffer
	r.code = run(ctx, func(k string) string { return env[k] }, func() time.Time { return clock }, &stdout, &stderr)
	r.stdout, r.stderr = stdout.String(), stderr.String()
	return r
}

func readReport(t *testing.T, path string) runner.Report {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := runner.ParseReport(b)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func streamLines(t *testing.T, dir string) int {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, runner.StreamFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n := 0
	for s := bufio.NewScanner(f); s.Scan(); n++ {
	}
	return n
}

func TestSucceed(t *testing.T) {
	r := runFake(t, context.Background(), map[string]string{})
	if r.code != 0 {
		t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
	}
	for _, name := range []string{runner.StreamFile, runner.ResultFile, runner.PatchFile} {
		if _, err := os.Stat(filepath.Join(r.out, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	if n := streamLines(t, r.out); n != 3 {
		t.Errorf("stream has %d lines, want 3", n)
	}
	rep := readReport(t, r.log)
	if rep.Result != switchyardv1alpha1.RunResultSucceeded || rep.Usage == nil || *rep.Usage.Turns != 3 {
		t.Errorf("unexpected report %+v", rep)
	}
}

func TestQuota(t *testing.T) {
	env := map[string]string{envMode: "quota", "FAKECLI_RESET_AFTER": "90m"}
	r := runFake(t, context.Background(), env)
	if r.code != runner.ExitQuotaExhausted {
		t.Fatalf("exit %d, want %d", r.code, runner.ExitQuotaExhausted)
	}
	rep := readReport(t, r.log)
	want := clock.Add(90 * time.Minute)
	if rep.Result != switchyardv1alpha1.RunResultQuotaExhausted || rep.Quota == nil ||
		!rep.Quota.ResetsAt.Time.Equal(want) {
		t.Fatalf("unexpected report %+v", rep)
	}
	if len(rep.Quota.Meters) != 2 || rep.Quota.Meters[0].Kind != "five_hour" {
		t.Errorf("unexpected meters %+v", rep.Quota.Meters)
	}
	if _, err := os.Stat(filepath.Join(r.out, runner.ResultFile)); err == nil {
		t.Error("quota run wrote a result file")
	}
}

func TestModeFromPrompt(t *testing.T) {
	r := runFake(t, context.Background(), map[string]string{
		runner.EnvPrompt: "Summarize open TODOs.\n  fakecli-mode: quota\n"})
	if r.code != runner.ExitQuotaExhausted {
		t.Fatalf("exit %d, want %d", r.code, runner.ExitQuotaExhausted)
	}
	r = runFake(t, context.Background(), map[string]string{
		envMode: "succeed", runner.EnvPrompt: "fakecli-mode: quota"})
	if r.code != 0 {
		t.Fatalf("FAKECLI_MODE should win over the prompt, exit %d", r.code)
	}
}

func TestCrash(t *testing.T) {
	r := runFake(t, context.Background(), map[string]string{envMode: "crash"})
	if r.code != exitCrash {
		t.Fatalf("exit %d, want %d", r.code, exitCrash)
	}
	if _, err := os.Stat(r.log); err == nil {
		t.Error("crash wrote a report")
	}
}

func TestHangStopsOnSignal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	r := runFake(t, ctx, map[string]string{envMode: "hang"})
	if r.code != exitSignal {
		t.Fatalf("exit %d, want %d", r.code, exitSignal)
	}
	if _, err := os.Stat(r.log); err == nil {
		t.Error("hang wrote a report")
	}
}

func TestDelayIsInterruptible(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	r := runFake(t, ctx, map[string]string{"FAKECLI_DELAY": "1h"})
	if r.code != exitSignal || time.Since(start) > 10*time.Second {
		t.Fatalf("exit %d after %s", r.code, time.Since(start))
	}
}

func TestBadInput(t *testing.T) {
	for _, env := range []map[string]string{
		{envMode: "explode"},
		{"FAKECLI_DELAY": "soon"},
		{"FAKECLI_RESET_AFTER": "-1h"},
	} {
		if r := runFake(t, context.Background(), env); r.code != exitUsage {
			t.Errorf("%v: exit %d, want %d", env, r.code, exitUsage)
		}
	}
}
