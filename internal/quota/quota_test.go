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

package quota

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

type wantMeter struct {
	Kind        string `json:"kind"`
	Utilization string `json:"utilization"`
	ResetsAt    string `json:"resetsAt"`
}

type fixture struct {
	File       string `json:"file"`
	Provenance string `json:"provenance"`
	Want       struct {
		Subtype     string      `json:"subtype"`
		IsError     bool        `json:"isError"`
		LimitHit    bool        `json:"limitHit"`
		ResetsAt    string      `json:"resetsAt"`
		Turns       *int32      `json:"turns"`
		InputTokens *int64      `json:"inputTokens"`
		CostUSD     string      `json:"costUSD"`
		Meters      []wantMeter `json:"meters"`
	} `json:"want"`
}

func TestEveryCLIHasValidRules(t *testing.T) {
	entries, err := rulesFS.ReadDir("rules")
	if err != nil || len(entries) == 0 {
		t.Fatal("no rules embedded")
	}
	for _, e := range entries {
		cli := strings.TrimSuffix(e.Name(), ".yaml")
		r, err := Load(cli)
		if err != nil {
			t.Fatalf("%s: %v", cli, err)
		}
		if r.CLI != cli {
			t.Errorf("%s declares cli %q", e.Name(), r.CLI)
		}
		if _, err := os.Stat(filepath.Join("testdata", cli, "fixtures.yaml")); err != nil {
			t.Errorf("%s has no fixtures", cli)
		}
	}
}

func TestFixtures(t *testing.T) {
	dirs, _ := filepath.Glob(filepath.Join("testdata", "*", "fixtures.yaml"))
	for _, manifest := range dirs {
		cli := filepath.Base(filepath.Dir(manifest))
		rules, err := Load(cli)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		var fixtures []fixture
		if err := yaml.UnmarshalStrict(b, &fixtures); err != nil {
			t.Fatalf("%s: %v", manifest, err)
		}
		for _, f := range fixtures {
			t.Run(cli+"/"+f.File, func(t *testing.T) {
				if f.Provenance != "captured" && f.Provenance != "synthetic" {
					t.Fatalf("provenance %q", f.Provenance)
				}
				data, err := os.ReadFile(filepath.Join("testdata", cli, f.File))
				if err != nil {
					t.Fatal(err)
				}
				d := NewDetector(rules)
				for s := bufio.NewScanner(bytes.NewReader(data)); s.Scan(); {
					d.Observe(s.Bytes())
				}
				checkOutcome(t, d.Outcome(), f)
			})
		}
	}
}

func checkOutcome(t *testing.T, got Outcome, f fixture) {
	t.Helper()
	w := f.Want
	if got.Result == nil || got.Subtype != w.Subtype || got.IsError != w.IsError || got.LimitHit != w.LimitHit {
		t.Fatalf("subtype %q isError %v limitHit %v, want %+v", got.Subtype, got.IsError, got.LimitHit, w)
	}
	if w.ResetsAt != "" && (got.Quota == nil || got.Quota.ResetsAt == nil ||
		got.Quota.ResetsAt.UTC().Format("2006-01-02T15:04:05Z") != w.ResetsAt) {
		t.Errorf("resetsAt %+v, want %s", got.Quota, w.ResetsAt)
	}
	if w.Turns != nil && (got.Usage.Turns == nil || *got.Usage.Turns != *w.Turns) {
		t.Errorf("turns %v, want %d", got.Usage.Turns, *w.Turns)
	}
	if w.InputTokens != nil && (got.Usage.InputTokens == nil || *got.Usage.InputTokens != *w.InputTokens) {
		t.Errorf("inputTokens %v, want %d", got.Usage.InputTokens, *w.InputTokens)
	}
	if got.Usage.CostUSD != w.CostUSD {
		t.Errorf("costUSD %q, want %q", got.Usage.CostUSD, w.CostUSD)
	}
	var meters []wantMeter
	if got.Quota != nil {
		for _, m := range got.Quota.Meters {
			wm := wantMeter{Kind: m.Kind, Utilization: m.Utilization}
			if m.ResetsAt != nil {
				wm.ResetsAt = m.ResetsAt.UTC().Format("2006-01-02T15:04:05Z")
			}
			meters = append(meters, wm)
		}
	}
	if len(meters) != len(w.Meters) {
		t.Fatalf("meters %+v, want %+v", meters, w.Meters)
	}
	for i := range meters {
		if meters[i] != w.Meters[i] {
			t.Errorf("meter %d: %+v, want %+v", i, meters[i], w.Meters[i])
		}
	}
}

// TestFixtureLint keeps credentials and personal data out of every fixture.
func TestFixtureLint(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "*", "*"))
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, problem := range Lint(b) {
			t.Errorf("%s: %s (scrub it with go run ./hack/scrub-fixture)", f, problem)
		}
	}
}

func TestScrubCleansWhatLintFinds(t *testing.T) {
	dirty := []byte(`{"token":"sk-ant-oat01-abcdefghijklmnop","email":"jane.doe@gmail.com","cwd":"/Users/jane/src/app",` +
		`"home":"/home/jdoe/.claude","session_id":"3f6c2a10-8b1e-4c55-9d0a-7e2b4c6d8e9f",` +
		`"account_uuid":"9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d","again":"3f6c2a10-8b1e-4c55-9d0a-7e2b4c6d8e9f",` +
		`"jwt":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0","ok":"user@example.com"}`)
	if n := len(Lint(dirty)); n < 7 {
		t.Fatalf("lint found only %d problems: %v", n, Lint(dirty))
	}
	clean := Scrub(dirty)
	if problems := Lint(clean); len(problems) > 0 {
		t.Fatalf("still present after scrub: %v\n%s", problems, clean)
	}
	s := string(clean)
	if strings.Count(s, "00000000-0000-0000-0000-000000000001") != 2 {
		t.Errorf("the same id did not keep one placeholder: %s", s)
	}
	if !strings.Contains(s, "user@example.com") || strings.Contains(s, "jane") || strings.Contains(s, "jdoe") {
		t.Errorf("scrubbed output: %s", s)
	}
}

func TestParseRejectsBadRules(t *testing.T) {
	for _, bad := range []string{
		// no result.match
		"cli: x\nversion: 1\n",
		// no version
		"cli: x\nversion: 0\nresult: {match: {type: result}}\n",
		// unknown key
		"cli: x\nversion: 1\nresult: {match: {type: r}}\nbogus: 1\n",
		// bad regexp
		"cli: x\nversion: 1\nresult: {match: {type: r}}\nlimitMessages: ['(']\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
