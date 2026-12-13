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

// Package redact removes credential-shaped strings from text that leaves a
// pod: report messages, upload errors, and the status, Events and logs the
// controller writes from them. It is deliberately broad: a false positive costs
// a less useful message, a miss leaks a login.
package redact

import (
	"regexp"
	"strings"
)

// Placeholder replaces each credential-shaped string.
const Placeholder = "[REDACTED]"

var (
	// Credentials with a known shape.
	knownRE = regexp.MustCompile(strings.Join([]string{
		`sk-ant-[A-Za-z0-9_-]+`,                                   // Anthropic API keys and OAuth tokens
		`sk-[A-Za-z0-9_-]{20,}`,                                   // other provider API keys
		`gh[pousr]_[A-Za-z0-9]{20,}`,                              // GitHub tokens
		`github_pat_[A-Za-z0-9_]{20,}`,                            // GitHub fine-grained tokens
		`glpat-[A-Za-z0-9_-]{20,}`,                                // GitLab tokens
		`(?:AKIA|ASIA)[0-9A-Z]{16}`,                               // AWS access key ids
		`xox[abprs]-[A-Za-z0-9-]{10,}`,                            // Slack tokens
		`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`, // JWTs
	}, "|"))
	// Credentials after a name that says what they are: Authorization headers,
	// key=value and "key": "value" pairs.
	namedRE = regexp.MustCompile(`(?i)((?:authorization|bearer|basic|token|secret|password|passwd|api[_-]?key|access[_-]?key|private[_-]?key|credential)s?["']?\s*[:=]?\s*["']?(?:bearer\s+|basic\s+)?)([^\s"',;&]{8,})`)
	// user:password@ in a URL.
	userinfoRE = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
	// Long runs that look like random key material. Hex alone (commit SHAs,
	// digests) is kept.
	opaqueRE = regexp.MustCompile(`[A-Za-z0-9_+=-]{40,}`)
	hexRE    = regexp.MustCompile(`^[0-9a-fA-F]+$`)
)

// String returns s with every credential-shaped string replaced by Placeholder.
func String(s string) string {
	if s == "" {
		return s
	}
	s = knownRE.ReplaceAllString(s, Placeholder)
	s = userinfoRE.ReplaceAllString(s, "${1}"+Placeholder+"@")
	s = namedRE.ReplaceAllStringFunc(s, func(m string) string {
		sub := namedRE.FindStringSubmatch(m)
		if sub[2] == Placeholder || strings.HasPrefix(sub[2], Placeholder) {
			return m
		}
		return sub[1] + Placeholder
	})
	return opaqueRE.ReplaceAllStringFunc(s, func(m string) string {
		if hexRE.MatchString(m) {
			return m
		}
		return Placeholder
	})
}

// Strings applies String to each element, in place, and returns the slice.
func Strings(ss []string) []string {
	for i := range ss {
		ss[i] = String(ss[i])
	}
	return ss
}
