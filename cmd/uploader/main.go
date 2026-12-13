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

// Command uploader is the job pod's uploader sidecar. It waits for SIGTERM,
// which Kubernetes sends only after the cli container has exited, then uploads
// the artifacts and writes the S3 URIs to its termination message.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/shawnazar/switchyard/internal/redact"
	"github.com/shawnazar/switchyard/internal/upload"
)

const terminationLog = "/dev/termination-log"

func main() {
	cfg, err := upload.FromEnv(os.Getenv)
	if err != nil {
		write(upload.Report{Errors: []string{err.Error()}})
		fmt.Fprintln(os.Stderr, redact.String(err.Error()))
		os.Exit(1)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop

	timeout := 100 * time.Second
	if s, err := strconv.Atoi(os.Getenv(upload.EnvTimeoutSeconds)); err == nil && s > 0 {
		timeout = time.Duration(s) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r := upload.Upload(ctx, cfg)
	write(r) // redacts r.Errors in place
	for _, e := range r.Errors {
		fmt.Fprintln(os.Stderr, e)
	}
	// Exit 0 even after errors: they are in the report, and a sidecar's exit code
	// does not decide the pod's outcome.
}

// write puts the report in the termination message. Errors can quote S3 or
// network messages; they are redacted before they leave the pod.
func write(r upload.Report) {
	redact.Strings(r.Errors)
	b, err := json.Marshal(r)
	if err != nil || len(b) > 4096 {
		b = []byte(`{"errors":["report too large"]}`)
	}
	_ = os.WriteFile(terminationLog, b, 0o600)
}
