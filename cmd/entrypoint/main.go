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

// Command entrypoint runs a coding CLI in the job pod's cli container and
// reports the outcome through the runner contract. The CLI binary is
// SWITCHYARD_CLI_PATH, default "claude".
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/entrypoint"
	"github.com/shawnazar/switchyard/internal/redact"
	"github.com/shawnazar/switchyard/internal/runner"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	rep, code := run(ctx)
	stop()
	log := os.Getenv(runner.EnvTerminationLog)
	if log == "" {
		log = runner.DefaultTerminationLog
	}
	if err := rep.Write(log); err != nil {
		fmt.Fprintln(os.Stderr, "entrypoint: writing report:", err)
	}
	fmt.Fprintf(os.Stderr, "entrypoint: %s %s\n", rep.Result, redact.String(rep.Message))
	os.Exit(code)
}

func run(ctx context.Context) (runner.Report, int) {
	o, err := entrypoint.FromEnv(os.Getenv)
	if err != nil {
		return runner.Report{Result: switchyardv1alpha1.RunResultFailed, Message: err.Error()}, 1
	}
	o.CLI = os.Getenv("SWITCHYARD_CLI_PATH")
	if o.CLI == "" {
		o.CLI = "claude"
	}
	cc, err := entrypoint.NewClaudeCode()
	if err != nil {
		return runner.Report{Result: switchyardv1alpha1.RunResultFailed, Message: err.Error()}, 1
	}
	return entrypoint.Run(ctx, cc, o)
}
