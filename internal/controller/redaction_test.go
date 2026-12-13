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

package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

// notes records every Event the reconciler emits.
type notes struct {
	mu  sync.Mutex
	all []string
}

func (n *notes) Eventf(_, _ runtime.Object, eventtype, reason, action, note string, args ...any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.all = append(n.all, eventtype+" "+reason+" "+action+" "+fmt.Sprintf(note, args...))
}

func (n *notes) AnnotatedEventf(regarding, related runtime.Object, _ map[string]string,
	eventtype, reason, action, note string, args ...any) {
	n.Eventf(regarding, related, eventtype, reason, action, note, args...)
}

var _ = Describe("Redaction", func() {
	// A token-shaped secret, built at run time so secret scanners ignore this file.
	secret := "Qz7" + strings.Repeat("Xk9", 20)
	token := "sk-ant-oat01-" + secret

	It("never puts a token from a pod report in status, Events, conditions, account state or logs", func() {
		e := newEnv(ctx, "rex")
		rec := &notes{}
		e.tasks.Recorder = rec
		t := e.task("leaky", false)
		got, _ := e.reconcile(t, 2)

		// The report bypasses runner.Report.Encode, as a container that ignores
		// the contract would.
		raw, err := json.Marshal(map[string]any{
			"result":  "Failed",
			"message": "auth failed: " + token + " at https://user:" + secret + "@git.example.com",
			"quota":   map[string]any{"meters": []map[string]any{{"kind": token[:60]}}},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(len(raw)).To(BeNumerically("<=", runner.MaxReportBytes))
		finishJob(got, got.Status.JobName, false,
			&corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error", Message: string(raw)},
			&corev1.ContainerStateTerminated{ExitCode: 0},
			&corev1.ContainerStateTerminated{ExitCode: 0, Message: `{"errors":["PUT failed: Authorization: Bearer ` + secret + `"]}`})

		var logs bytes.Buffer
		var logMu sync.Mutex
		logger := funcr.New(func(prefix, args string) {
			logMu.Lock()
			defer logMu.Unlock()
			logs.WriteString(prefix + " " + args + "\n")
		}, funcr.Options{Verbosity: 10})
		lctx := logr.NewContext(ctx, logger)
		for range 2 {
			_, err := e.tasks.Reconcile(lctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(t)})
			Expect(err).NotTo(HaveOccurred())
		}
		_, err = e.accounts.Reconcile(lctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(e.account)})
		Expect(err).NotTo(HaveOccurred())

		final := &switchyardv1alpha1.AgentTask{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(t), final)).To(Succeed())
		Expect(final.Status.Attempts).NotTo(BeEmpty())
		Expect(final.Status.Attempts[0].Message).To(ContainSubstring("auth failed"))
		taskJSON, _ := json.Marshal(final)
		accJSON, _ := json.Marshal(e.getAccount())

		for what, text := range map[string]string{
			"task":    string(taskJSON),
			"account": string(accJSON),
			"events":  strings.Join(rec.all, "\n"),
			"logs":    logs.String(),
		} {
			Expect(text).NotTo(ContainSubstring(secret), "%s carries the secret", what)
		}
		Expect(rec.all).NotTo(BeEmpty(), "the finish Event was emitted and checked")
	})
})
