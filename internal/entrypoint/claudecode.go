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
	"encoding/json"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

// ClaudeCode adapts the Claude Code CLI in print mode with stream-json output.
// Flags and event fields follow the CLI reference and the Agent SDK message
// types (code.claude.com/docs/en/cli-reference, .../agent-sdk/typescript).
type ClaudeCode struct {
	result   []byte
	subtype  string
	isError  bool
	errors   []string
	usage    *switchyardv1alpha1.Usage
	limitHit bool
	resetsAt *metav1.Time
	meters   []switchyardv1alpha1.QuotaMeter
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

type ccEvent struct {
	Type          string          `json:"type"`
	Subtype       string          `json:"subtype"`
	IsError       bool            `json:"is_error"`
	Result        json.RawMessage `json:"result"`
	Errors        []string        `json:"errors"`
	NumTurns      *int32          `json:"num_turns"`
	DurationMs    *int64          `json:"duration_ms"`
	TotalCostUSD  *float64        `json:"total_cost_usd"`
	Usage         *ccUsage        `json:"usage"`
	RateLimitInfo *ccRateLimit    `json:"rate_limit_info"`
}

type ccUsage struct {
	InputTokens          *int64 `json:"input_tokens"`
	OutputTokens         *int64 `json:"output_tokens"`
	CacheReadInputTokens *int64 `json:"cache_read_input_tokens"`
}

// ccRateLimit tolerates unknown fields. The SDK documents status, resetsAt and
// utilization but not their units or a per-window kind; rateLimitType is read
// when present. Exact rules come from captured output (#29).
type ccRateLimit struct {
	Status        string   `json:"status"`
	ResetsAt      *float64 `json:"resetsAt"`
	Utilization   *float64 `json:"utilization"`
	RateLimitType string   `json:"rateLimitType"`
}

// Observe parses one stream line. Lines that are not JSON objects are ignored.
func (c *ClaudeCode) Observe(line []byte) {
	var ev ccEvent
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	switch ev.Type {
	case "result":
		c.result = append([]byte(nil), line...)
		c.subtype, c.isError, c.errors = ev.Subtype, ev.IsError || ev.Subtype != "success", ev.Errors
		c.usage = ccUsageOf(ev)
	case "rate_limit_event":
		c.observeLimit(ev.RateLimitInfo)
	}
}

func (c *ClaudeCode) observeLimit(info *ccRateLimit) {
	if info == nil {
		return
	}
	kind := info.RateLimitType
	if kind == "" {
		kind = "unknown"
	}
	m := switchyardv1alpha1.QuotaMeter{Kind: kind}
	if info.Utilization != nil {
		m.Utilization = strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", *info.Utilization), "0"), ".")
		if m.Utilization == "" {
			m.Utilization = "0"
		}
	}
	if info.ResetsAt != nil {
		m.ResetsAt = epoch(*info.ResetsAt)
	}
	c.meters = upsertMeter(c.meters, m)
	if info.Status == "rejected" {
		c.limitHit = true
		if m.ResetsAt != nil && (c.resetsAt == nil || m.ResetsAt.After(c.resetsAt.Time)) {
			c.resetsAt = m.ResetsAt
		}
	}
}

// Outcome summarizes the run.
func (c *ClaudeCode) Outcome() Outcome {
	out := Outcome{Result: c.result, IsError: c.isError, LimitHit: c.limitHit, Usage: c.usage}
	if c.limitHit || len(c.meters) > 0 {
		q := &switchyardv1alpha1.QuotaStatus{Meters: c.meters, ResetsAt: c.resetsAt}
		if c.limitHit {
			q.Exhausted = new(true)
			out.Message = "usage limit reached"
		}
		out.Quota = q
	}
	if c.isError && !c.limitHit {
		out.Message = "result: " + c.subtype
		if len(c.errors) > 0 {
			out.Message += ": " + truncate(strings.Join(c.errors, "; "), 500)
		}
	}
	return out
}

func ccUsageOf(ev ccEvent) *switchyardv1alpha1.Usage {
	u := &switchyardv1alpha1.Usage{Turns: ev.NumTurns, DurationMs: ev.DurationMs}
	if ev.Usage != nil {
		u.InputTokens, u.OutputTokens = ev.Usage.InputTokens, ev.Usage.OutputTokens
		u.CacheReadTokens = ev.Usage.CacheReadInputTokens
	}
	if ev.TotalCostUSD != nil {
		// An estimate from the CLI; on a subscription it is not money spent.
		u.CostUSD = fmt.Sprintf("%.4f", *ev.TotalCostUSD)
	}
	return u
}

// epoch reads a Unix time in seconds or milliseconds.
func epoch(v float64) *metav1.Time {
	if v <= 0 {
		return nil
	}
	sec := int64(v)
	if v > 1e12 {
		sec = int64(v / 1000)
	}
	t := metav1.NewTime(time.Unix(sec, 0).UTC())
	return &t
}

func upsertMeter(ms []switchyardv1alpha1.QuotaMeter, m switchyardv1alpha1.QuotaMeter) []switchyardv1alpha1.QuotaMeter {
	for i := range ms {
		if ms[i].Kind == m.Kind {
			ms[i] = m
			return ms
		}
	}
	return append(ms, m)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
