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

// Package runner holds the contract between the CLI container of a job pod
// and the controller: exit codes, artifact file names and the report written
// to the container's termination message. The real entrypoint (#28) and the
// fake CLI used in tests both follow it.
package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/redact"
)

// Exit codes of the CLI container. Any other non-zero code is an ordinary failure.
const (
	// ExitQuotaExhausted means the CLI hit a usage limit (EX_TEMPFAIL).
	ExitQuotaExhausted = 75
	// ExitTimeout means the wrapper stopped the CLI at timeoutSeconds.
	ExitTimeout = 124
	// ExitCommitMismatch means the clone container could not check out the requested commit.
	ExitCommitMismatch = 3
)

// Artifact file names in the output directory, uploaded by the uploader container.
const (
	StreamFile = "stream.jsonl"
	ResultFile = "result.json"
	PatchFile  = "patch.diff"
)

// Environment variables and defaults for where the CLI container writes.
const (
	EnvOutputDir          = "SWITCHYARD_OUTPUT_DIR"
	DefaultOutputDir      = "/switchyard/out"
	EnvTerminationLog     = "SWITCHYARD_TERMINATION_LOG"
	DefaultTerminationLog = "/dev/termination-log"
)

// Environment variables the job builder sets on the CLI container and the
// entrypoint reads. Settings that are not set are left to the CLI's defaults.
const (
	EnvPrompt          = "SWITCHYARD_PROMPT"      // inline prompt or one from a Secret
	EnvPromptFile      = "SWITCHYARD_PROMPT_FILE" // path of a prompt mounted from a ConfigMap
	EnvWorkspace       = "SWITCHYARD_WORKSPACE"
	EnvCommit          = "SWITCHYARD_COMMIT"
	EnvModel           = "SWITCHYARD_MODEL"
	EnvEffort          = "SWITCHYARD_EFFORT"
	EnvMaxTurns        = "SWITCHYARD_MAX_TURNS"
	EnvTimeoutSeconds  = "SWITCHYARD_TIMEOUT_SECONDS"
	EnvMaxBudgetUSD    = "SWITCHYARD_MAX_BUDGET_USD"
	EnvPermissionMode  = "SWITCHYARD_PERMISSION_MODE"  // a v1alpha1.PermissionMode
	EnvAllowedTools    = "SWITCHYARD_ALLOWED_TOOLS"    // newline-separated
	EnvDisallowedTools = "SWITCHYARD_DISALLOWED_TOOLS" // newline-separated
)

// MaxReportBytes is the kubelet's limit for a termination message.
const MaxReportBytes = 4096

// ErrReportTooLarge is returned when an encoded report does not fit in a termination message.
var ErrReportTooLarge = errors.New("report exceeds the termination message limit")

// Report is what the CLI container writes to its termination message.
// It holds only results and figures, never prompts, output or credentials.
type Report struct {
	Result  switchyardv1alpha1.RunResult    `json:"result"`
	Message string                          `json:"message,omitempty"`
	Quota   *switchyardv1alpha1.QuotaStatus `json:"quota,omitempty"`
	Usage   *switchyardv1alpha1.Usage       `json:"usage,omitempty"`
}

// Encode returns the report as JSON, or ErrReportTooLarge.
func (r Report) Encode() ([]byte, error) {
	if r.Result == "" {
		return nil, errors.New("report has no result")
	}
	// The message can quote the CLI's own errors; never let it carry a credential.
	r.Message = redact.String(r.Message)
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxReportBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrReportTooLarge, len(b))
	}
	return b, nil
}

// Write encodes the report and writes it to path.
func (r Report) Write(path string) error {
	b, err := r.Encode()
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// ParseReport decodes a termination message. Unknown fields are ignored.
func ParseReport(b []byte) (Report, error) {
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return Report{}, err
	}
	if r.Result == "" {
		return Report{}, errors.New("report has no result")
	}
	return r, nil
}
