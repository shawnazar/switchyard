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

// Package quota reads a CLI's output stream with versioned detection rules: the
// final result, usage figures, quota meters and whether a usage limit was hit.
// Rules are data (rules/<cli>.yaml), embedded in the binary and tested against
// captured, scrubbed output in testdata/<cli>, so a CLI update that changes its
// output shows up as a failing test instead of a silent misread.
package quota

import (
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

//go:embed rules/*.yaml
var rulesFS embed.FS

// Rules describe one CLI's output.
type Rules struct {
	CLI           string      `json:"cli"`
	Version       int         `json:"version"`
	Result        ResultRule  `json:"result"`
	Limits        []LimitRule `json:"limits"`
	LimitMessages []string    `json:"limitMessages"`
	messages      []*regexp.Regexp
}

// ResultRule finds the final result event.
type ResultRule struct {
	Match           map[string]string `json:"match"`
	Subtype         string            `json:"subtype"`
	SuccessSubtypes []string          `json:"successSubtypes"`
	IsError         string            `json:"isError"`
	Errors          string            `json:"errors"`
	Usage           UsagePaths        `json:"usage"`
}

// UsagePaths are dot paths into the result event.
type UsagePaths struct {
	InputTokens     string `json:"inputTokens"`
	OutputTokens    string `json:"outputTokens"`
	CacheReadTokens string `json:"cacheReadTokens"`
	Turns           string `json:"turns"`
	DurationMs      string `json:"durationMs"`
	CostUSD         string `json:"costUSD"`
}

// LimitRule finds rate-limit reports.
type LimitRule struct {
	Match       map[string]string `json:"match"`
	Object      string            `json:"object"`
	Status      string            `json:"status"`
	Exhausted   []string          `json:"exhausted"`
	ResetsAt    string            `json:"resetsAt"`
	Utilization string            `json:"utilization"`
	Kind        []string          `json:"kind"`
	DefaultKind string            `json:"defaultKind"`
}

// Load returns the embedded rules for a CLI.
func Load(cli string) (*Rules, error) {
	b, err := rulesFS.ReadFile("rules/" + cli + ".yaml")
	if err != nil {
		return nil, fmt.Errorf("no detection rules for %q", cli)
	}
	return Parse(b)
}

// Parse reads rules and checks them.
func Parse(b []byte) (*Rules, error) {
	var r Rules
	if err := yaml.UnmarshalStrict(b, &r); err != nil {
		return nil, err
	}
	if r.CLI == "" || r.Version < 1 || len(r.Result.Match) == 0 {
		return nil, fmt.Errorf("rules need cli, version and result.match")
	}
	for _, m := range r.LimitMessages {
		re, err := regexp.Compile("(?i)" + m)
		if err != nil {
			return nil, fmt.Errorf("limitMessages: %w", err)
		}
		r.messages = append(r.messages, re)
	}
	return &r, nil
}

// ID names the rules, such as claude-code/v1.
func (r *Rules) ID() string { return r.CLI + "/v" + strconv.Itoa(r.Version) }

// Outcome is what the rules found in a stream.
type Outcome struct {
	Result   []byte // the raw result event, if any
	Subtype  string
	IsError  bool
	Errors   []string
	LimitHit bool
	Quota    *switchyardv1alpha1.QuotaStatus
	Usage    *switchyardv1alpha1.Usage
}

// Detector applies rules to a stream, one line at a time.
type Detector struct {
	rules    *Rules
	out      Outcome
	resetsAt *metav1.Time
	meters   []switchyardv1alpha1.QuotaMeter
}

// NewDetector starts a detector.
func NewDetector(r *Rules) *Detector { return &Detector{rules: r} }

// Observe reads one line. Lines that are not JSON objects are ignored.
func (d *Detector) Observe(line []byte) {
	var ev map[string]any
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	if matches(ev, d.rules.Result.Match) {
		d.observeResult(line, ev)
		return
	}
	for i := range d.rules.Limits {
		if matches(ev, d.rules.Limits[i].Match) {
			d.observeLimit(&d.rules.Limits[i], ev)
			return
		}
	}
}

func (d *Detector) observeResult(line []byte, ev map[string]any) {
	r := d.rules.Result
	d.out.Result = append([]byte(nil), line...)
	d.out.Subtype, _ = get(ev, r.Subtype).(string)
	isErr, _ := get(ev, r.IsError).(bool)
	d.out.IsError = isErr || (r.Subtype != "" && !slices.Contains(r.SuccessSubtypes, d.out.Subtype))
	d.out.Errors = nil
	if list, ok := get(ev, r.Errors).([]any); ok {
		for _, e := range list {
			if s, ok := e.(string); ok {
				d.out.Errors = append(d.out.Errors, s)
			}
		}
	}
	if text, ok := ev["result"].(string); ok && d.out.IsError {
		d.out.Errors = append(d.out.Errors, text)
	}
	u := r.Usage
	d.out.Usage = &switchyardv1alpha1.Usage{
		InputTokens:     int64At(ev, u.InputTokens),
		OutputTokens:    int64At(ev, u.OutputTokens),
		CacheReadTokens: int64At(ev, u.CacheReadTokens),
		DurationMs:      int64At(ev, u.DurationMs),
	}
	if t := int64At(ev, u.Turns); t != nil {
		d.out.Usage.Turns = new(int32(*t))
	}
	if c, ok := get(ev, u.CostUSD).(float64); ok {
		// The CLI's estimate; on a subscription it is not money spent.
		d.out.Usage.CostUSD = strconv.FormatFloat(c, 'f', 4, 64)
	}
}

func (d *Detector) observeLimit(rule *LimitRule, ev map[string]any) {
	info, ok := get(ev, rule.Object).(map[string]any)
	if rule.Object == "" {
		info, ok = ev, true
	}
	if !ok {
		return
	}
	m := switchyardv1alpha1.QuotaMeter{Kind: rule.DefaultKind}
	for _, k := range rule.Kind {
		if s, ok := get(info, k).(string); ok && s != "" {
			m.Kind = s
			break
		}
	}
	if u, ok := get(info, rule.Utilization).(float64); ok {
		m.Utilization = strconv.FormatFloat(u, 'f', -1, 64)
	}
	if v, ok := get(info, rule.ResetsAt).(float64); ok {
		m.ResetsAt = epoch(v)
	}
	if m.Kind != "" {
		d.meters = upsert(d.meters, m)
	}
	status, _ := get(info, rule.Status).(string)
	if slices.Contains(rule.Exhausted, status) {
		d.out.LimitHit = true
		if m.ResetsAt != nil && (d.resetsAt == nil || m.ResetsAt.After(d.resetsAt.Time)) {
			d.resetsAt = m.ResetsAt
		}
	}
}

// Outcome summarizes what was seen so far.
func (d *Detector) Outcome() Outcome {
	out := d.out
	if !out.LimitHit && out.IsError {
		text := strings.Join(out.Errors, "\n")
		for _, re := range d.rules.messages {
			if re.MatchString(text) {
				out.LimitHit = true
				break
			}
		}
	}
	if out.LimitHit || len(d.meters) > 0 {
		q := &switchyardv1alpha1.QuotaStatus{Meters: slices.Clone(d.meters), ResetsAt: d.resetsAt}
		if out.LimitHit {
			q.Exhausted = new(true)
		}
		out.Quota = q
	}
	return out
}

func matches(ev map[string]any, want map[string]string) bool {
	for k, v := range want {
		if s, _ := get(ev, k).(string); s != v {
			return false
		}
	}
	return len(want) > 0
}

// get reads a dot path such as usage.input_tokens.
func get(v map[string]any, path string) any {
	if path == "" {
		return nil
	}
	var cur any = v
	for part := range strings.SplitSeq(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

func int64At(v map[string]any, path string) *int64 {
	if f, ok := get(v, path).(float64); ok && f >= 0 {
		return new(int64(f))
	}
	return nil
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

func upsert(ms []switchyardv1alpha1.QuotaMeter, m switchyardv1alpha1.QuotaMeter) []switchyardv1alpha1.QuotaMeter {
	for i := range ms {
		if ms[i].Kind == m.Kind {
			ms[i] = m
			return ms
		}
	}
	return append(ms, m)
}
