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

package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

func TestReportRoundTrip(t *testing.T) {
	reset := metav1.NewTime(time.Date(2026, 12, 11, 17, 0, 0, 0, time.UTC))
	in := Report{
		Result: switchyardv1alpha1.RunResultQuotaExhausted,
		Quota: &switchyardv1alpha1.QuotaStatus{
			Exhausted: new(true),
			ResetsAt:  &reset,
			Meters:    []switchyardv1alpha1.QuotaMeter{{Kind: "five_hour", Utilization: "1", ResetsAt: &reset}},
		},
		Usage: &switchyardv1alpha1.Usage{InputTokens: new(int64(10)), CostUSD: "0.01"},
	}
	path := filepath.Join(t.TempDir(), "termination-log")
	if err := in.Write(path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ParseReport(b)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result != in.Result || !out.Quota.ResetsAt.Equal(&reset) || out.Quota.Meters[0].Kind != "five_hour" || *out.Usage.InputTokens != 10 {
		t.Fatalf("round trip changed the report: %+v", out)
	}
}

func TestReportTooLarge(t *testing.T) {
	_, err := Report{Result: switchyardv1alpha1.RunResultFailed, Message: strings.Repeat("x ", MaxReportBytes)}.Encode()
	if !errors.Is(err, ErrReportTooLarge) {
		t.Fatalf("want ErrReportTooLarge, got %v", err)
	}
}

func TestReportNeedsResult(t *testing.T) {
	if _, err := (Report{}).Encode(); err == nil {
		t.Fatal("encoded a report with no result")
	}
	if _, err := ParseReport([]byte(`{"message":"x"}`)); err == nil {
		t.Fatal("parsed a report with no result")
	}
}

func TestEncodeRedactsTheMessage(t *testing.T) {
	tok := "ghp_" + strings.Repeat("Qz7", 12)
	b, err := Report{Result: switchyardv1alpha1.RunResultFailed, Message: "push failed: " + tok}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), tok) {
		t.Fatalf("token in report: %s", b)
	}
}
