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

// Command fakecli stands in for a coding CLI and its entrypoint in tests.
// It talks to no provider and needs no credentials. FAKECLI_MODE picks the
// behavior:
//
//   - succeed (default): writes stream.jsonl, result.json and patch.diff, reports Succeeded, exits 0.
//   - quota: writes a partial stream, reports QuotaExhausted with a reset time and meters, exits 75.
//   - hang: blocks until it gets SIGTERM or SIGINT, then exits 143 without a report.
//   - crash: writes a partial stream and exits 2 without a report.
//
// When FAKECLI_MODE is unset, a prompt line "fakecli-mode: <mode>" picks the mode,
// so a task can choose it: the Job passes no other environment to the CLI.
//
// FAKECLI_DELAY (a Go duration) waits before acting. FAKECLI_RESET_AFTER (default 1h)
// sets how far ahead the quota reset is. Output goes to SWITCHYARD_OUTPUT_DIR and the
// report to SWITCHYARD_TERMINATION_LOG, as for the real entrypoint.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

const (
	modeSucceed = "succeed"
	modeQuota   = "quota"
	modeHang    = "hang"
	modeCrash   = "crash"

	exitUsage  = 64
	exitCrash  = 2
	exitSignal = 143
	fakePatch  = "diff --git a/TODO.md b/TODO.md\nnew file mode 100644\n" +
		"--- /dev/null\n+++ b/TODO.md\n@@ -0,0 +1 @@\n+fake change\n"
	fakeSummary = "fake run: no provider was called"

	keyType   = "type"
	keyFake   = "fake"
	keyResult = "result"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := run(ctx, os.Getenv, time.Now, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

type fake struct {
	out, log  string
	stream    *os.File
	stdout    io.Writer
	now       func() time.Time
	resetIn   time.Duration
	startedAt time.Time
}

func run(
	ctx context.Context, getenv func(string) string, now func() time.Time, stdout, stderr io.Writer,
) int {
	f := &fake{
		out:       envOr(getenv, runner.EnvOutputDir, runner.DefaultOutputDir),
		log:       envOr(getenv, runner.EnvTerminationLog, runner.DefaultTerminationLog),
		stdout:    stdout,
		now:       now,
		startedAt: now(),
	}
	mode := envOr(getenv, "FAKECLI_MODE", modeFromPrompt(getenv(runner.EnvPrompt)))
	delay, err := duration(getenv, "FAKECLI_DELAY", 0)
	if err == nil {
		f.resetIn, err = duration(getenv, "FAKECLI_RESET_AFTER", time.Hour)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "fakecli:", err)
		return exitUsage
	}
	switch mode {
	case modeSucceed, modeQuota, modeHang, modeCrash:
	default:
		_, _ = fmt.Fprintf(stderr, "fakecli: unknown FAKECLI_MODE %q\n", mode)
		return exitUsage
	}
	if err := os.MkdirAll(f.out, 0o700); err != nil {
		_, _ = fmt.Fprintln(stderr, "fakecli:", err)
		return exitCrash
	}
	f.stream, err = os.Create(filepath.Join(f.out, runner.StreamFile))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "fakecli:", err)
		return exitCrash
	}
	defer func() { _ = f.stream.Close() }()

	f.emit(map[string]any{keyType: "system", "subtype": "init", keyFake: true, "mode": mode})
	if mode == modeHang {
		<-ctx.Done()
		_, _ = fmt.Fprintln(stderr, "fakecli: stopped by signal")
		return exitSignal
	}
	select {
	case <-ctx.Done():
		return exitSignal
	case <-time.After(delay):
	}

	switch mode {
	case modeCrash:
		f.emit(map[string]any{keyType: "assistant", "text": "working"})
		_, _ = fmt.Fprintln(stderr, "fakecli: simulated crash")
		return exitCrash
	case modeQuota:
		return f.quota(stderr)
	default:
		return f.succeed(stderr)
	}
}

func (f *fake) succeed(stderr io.Writer) int {
	usage := f.usage(3)
	f.emit(map[string]any{keyType: "assistant", "text": "working"})
	f.emit(map[string]any{keyType: "result", "subtype": "success", keyResult: fakeSummary})
	result, _ := json.Marshal(map[string]any{keyResult: fakeSummary, keyFake: true, "usage": usage})
	for name, data := range map[string][]byte{runner.ResultFile: result, runner.PatchFile: []byte(fakePatch)} {
		if err := os.WriteFile(filepath.Join(f.out, name), data, 0o600); err != nil {
			_, _ = fmt.Fprintln(stderr, "fakecli:", err)
			return exitCrash
		}
	}
	return f.report(stderr, runner.Report{Result: switchyardv1alpha1.RunResultSucceeded, Usage: usage}, 0)
}

func (f *fake) quota(stderr io.Writer) int {
	reset := metav1.NewTime(f.now().Add(f.resetIn).UTC().Truncate(time.Second))
	weekly := metav1.NewTime(reset.Add(6 * 24 * time.Hour))
	meters := []switchyardv1alpha1.QuotaMeter{
		{Kind: "five_hour", Utilization: "1", ResetsAt: &reset},
		{Kind: "seven_day", Utilization: "0.4", ResetsAt: &weekly},
	}
	f.emit(map[string]any{keyType: "usage_limit", keyFake: true, "resetsAt": reset.Format(time.RFC3339), "meters": meters})
	return f.report(stderr, runner.Report{
		Result:  switchyardv1alpha1.RunResultQuotaExhausted,
		Message: "fake usage limit",
		Quota:   &switchyardv1alpha1.QuotaStatus{Exhausted: new(true), ResetsAt: &reset, Meters: meters},
		Usage:   f.usage(1),
	}, runner.ExitQuotaExhausted)
}

func (f *fake) usage(turns int32) *switchyardv1alpha1.Usage {
	return &switchyardv1alpha1.Usage{
		InputTokens:     new(int64(1200)),
		OutputTokens:    new(int64(300)),
		CacheReadTokens: new(int64(0)),
		Turns:           new(turns),
		DurationMs:      new(f.now().Sub(f.startedAt).Milliseconds()),
		CostUSD:         "0",
	}
}

func (f *fake) report(stderr io.Writer, r runner.Report, code int) int {
	if err := r.Write(f.log); err != nil {
		_, _ = fmt.Fprintln(stderr, "fakecli: writing report:", err)
		return exitCrash
	}
	return code
}

// emit writes one line to the stream file and to stdout, like a CLI's stream output.
func (f *fake) emit(event map[string]any) {
	b, _ := json.Marshal(event)
	b = append(b, '\n')
	_, _ = f.stream.Write(b)
	_, _ = f.stdout.Write(b)
}

// modeFromPrompt returns the mode named on a "fakecli-mode:" line, or succeed.
func modeFromPrompt(prompt string) string {
	for line := range strings.Lines(prompt) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "fakecli-mode:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return modeSucceed
}

func envOr(getenv func(string) string, key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

func duration(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	v := getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s must be a non-negative duration such as 2s, got %q", key, v)
	}
	return d, nil
}
