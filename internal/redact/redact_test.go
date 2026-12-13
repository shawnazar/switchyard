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

package redact

import (
	"strings"
	"testing"
)

// Fake credentials, assembled at run time so secret scanners do not flag this file.
func fake(prefix string, n int) string { return prefix + strings.Repeat("Qz7", n/3+1)[:n] }

func TestString(t *testing.T) {
	cases := []struct {
		name, in, secret string
	}{
		{"anthropic key", "error: invalid x-api-key " + fake("sk-ant-api03-", 90), fake("sk-ant-api03-", 90)},
		{"anthropic oauth", "token " + fake("sk-ant-oat01-", 90) + " expired", fake("sk-ant-oat01-", 90)},
		{"provider key", "key=" + fake("sk-proj-", 40), fake("sk-proj-", 40)},
		{"github token", "fatal: auth failed for " + fake("ghp_", 36), fake("ghp_", 36)},
		{"github fine-grained", fake("github_pat_", 60), fake("github_pat_", 60)},
		{"gitlab token", fake("glpat-", 20), fake("glpat-", 20)},
		{"aws key id", "AWS_ACCESS_KEY_ID " + "AKIA" + strings.Repeat("Z", 16), "AKIA" + strings.Repeat("Z", 16)},
		{"jwt", "bad jwt " + fake("eyJ", 20) + "." + fake("eyJ", 30) + "." + fake("", 20), fake("eyJ", 30)},
		{"bearer header", "Authorization: Bearer abcdef0123456789xyz", "abcdef0123456789xyz"},
		{"key value", `{"password": "hunter2hunter2"}`, "hunter2hunter2"},
		{"url credentials", "fatal: unable to access 'https://x-access-token:s3cr3tvalue@git.example.com/r.git/'", "s3cr3tvalue"},
		{"opaque", "secret blob " + fake("", 48), fake("", 48)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := String(tc.in)
			if strings.Contains(got, tc.secret) {
				t.Fatalf("secret survived: %q", got)
			}
			if !strings.Contains(got, Placeholder) {
				t.Fatalf("no placeholder in %q", got)
			}
		})
	}
}

func TestStringKeepsOrdinaryText(t *testing.T) {
	for _, in := range []string{
		"",
		"result: error_max_turns",
		"the repository's HEAD is not the requested commit 0123456789abcdef0123456789abcdef01234567",
		"image registry.example.com/agents/cc@sha256:" + strings.Repeat("ab", 32),
		"s3://runs/team-a/summarize-todos/6f0d3c1a-1111-4222-8333-944455556666/0/result.json: access denied",
		"stopped after 30m0s",
		"the login Secret or key is missing in the task's namespace",
	} {
		if got := String(in); got != in {
			t.Errorf("changed ordinary text:\n in: %q\nout: %q", in, got)
		}
	}
}

func TestStrings(t *testing.T) {
	got := Strings([]string{"ok", fake("ghp_", 36)})
	if got[0] != "ok" || got[1] != Placeholder {
		t.Fatalf("got %q", got)
	}
}
