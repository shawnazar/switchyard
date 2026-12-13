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

// Command clone is the clone init container. It checks out SWITCHYARD_COMMIT of
// SWITCHYARD_GIT_URL into SWITCHYARD_WORKSPACE, using SWITCHYARD_GIT_TOKEN if set,
// and writes a report to the termination message.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/shawnazar/switchyard/internal/clone"
	"github.com/shawnazar/switchyard/internal/redact"
	"github.com/shawnazar/switchyard/internal/runner"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	rep, code := clone.Run(ctx, clone.Options{
		GitURL:    os.Getenv("SWITCHYARD_GIT_URL"),
		Commit:    os.Getenv(runner.EnvCommit),
		Token:     os.Getenv("SWITCHYARD_GIT_TOKEN"),
		Workspace: os.Getenv(runner.EnvWorkspace),
	})
	stop()
	log := os.Getenv(runner.EnvTerminationLog)
	if log == "" {
		log = runner.DefaultTerminationLog
	}
	if err := rep.Write(log); err != nil {
		fmt.Fprintln(os.Stderr, "clone: writing report:", err)
	}
	if rep.Message != "" {
		fmt.Fprintln(os.Stderr, "clone:", redact.String(rep.Message))
	}
	os.Exit(code)
}
