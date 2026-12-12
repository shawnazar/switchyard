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
	"fmt"
	"strings"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/quota"
)

// ClaudeCode adapts the Claude Code CLI in print mode with stream-json output.
// Flags and event fields follow the CLI reference and the Agent SDK message
// types (code.claude.com/docs/en/cli-reference, .../agent-sdk/typescript).
type ClaudeCode struct {
	detector *quota.Detector
}

// NewClaudeCode loads the embedded detection rules for Claude Code.
func NewClaudeCode() (*ClaudeCode, error) {
	r, err := quota.Load("claude-code")
	if err != nil {
		return nil, err
	}
	return &ClaudeCode{detector: quota.NewDetector(r)}, nil
}

// TokenEnv is the login token variable. API key variables are never passed:
// in print mode ANTHROPIC_API_KEY would win over the subscription login.
const TokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

// Args builds the command line. The prompt goes to stdin.
//
// --setting-sources user keeps the untrusted repository's .claude settings from
// loading. The permission mode comes from the task (default bypassPermissions);
// no mode waits for a human.
func (c *ClaudeCode) Args(s Settings) []string {
	args := []string{
		"--print", "--output-format", "stream-json", "--verbose",
		"--setting-sources", "user",
		"--permission-mode", ccPermissionMode(s.PermissionMode),
		"--no-session-persistence",
	}
	if s.Model != "" {
		args = append(args, "--model", s.Model)
	}
	if s.Effort != "" {
		args = append(args, "--effort", s.Effort)
	}
	if s.MaxTurns > 0 {
		args = append(args, "--max-turns", fmt.Sprint(s.MaxTurns))
	}
	if s.MaxBudgetUSD != "" {
		args = append(args, "--max-budget-usd", s.MaxBudgetUSD)
	}
	// One flag per value, so a value can never be read as the next flag's argument.
	for _, t := range s.AllowedTools {
		args = append(args, "--allowedTools="+t)
	}
	for _, t := range s.DisallowedTools {
		args = append(args, "--disallowedTools="+t)
	}
	return args
}

// ccPermissionMode maps the API's mode to the CLI's flag value. Unknown or empty
// values get the API default.
func ccPermissionMode(m switchyardv1alpha1.PermissionMode) string {
	switch m {
	case switchyardv1alpha1.PermissionModeAcceptEdits:
		return "acceptEdits"
	case switchyardv1alpha1.PermissionModeDontAsk:
		return "dontAsk"
	default:
		return "bypassPermissions"
	}
}

// Env turns off the auto-updater and non-essential traffic (no telemetry or
// error reporting from the job), and scrubs credentials from the agent's subprocesses.
func (c *ClaudeCode) Env() []string {
	return []string{
		"CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1",
		"DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}
}

// PassEnv passes only the subscription login token.
func (c *ClaudeCode) PassEnv() []string { return []string{TokenEnv} }

// Observe passes each stream line to the detection rules.
func (c *ClaudeCode) Observe(line []byte) { c.detector.Observe(line) }

// Outcome summarizes the run from what the rules found.
func (c *ClaudeCode) Outcome() Outcome {
	d := c.detector.Outcome()
	out := Outcome{Result: d.Result, IsError: d.IsError, LimitHit: d.LimitHit, Quota: d.Quota, Usage: d.Usage}
	switch {
	case d.LimitHit:
		out.Message = "usage limit reached"
	case d.IsError:
		out.Message = "result: " + d.Subtype
		if len(d.Errors) > 0 {
			out.Message += ": " + truncate(strings.Join(d.Errors, "; "), 500)
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
