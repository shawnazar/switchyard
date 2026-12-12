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

package slots

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

const (
	operatorNS = "switchyard-system"
	commit     = "3f2a9c1e5b7d4a6f8e0c2b4d6a8f0e2c4b6d8a0f"
	image      = "registry.example.com/cli@sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

var k8s client.Client

func TestMain(m *testing.M) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Println("skipping slots tests: KUBEBUILDER_ASSETS is not set (run make test)")
		os.Exit(0)
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	cfg, err := env.Start()
	if err != nil {
		panic(err)
	}
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = switchyardv1alpha1.AddToScheme(scheme)
	k8s, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		panic(err)
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: operatorNS}}
	if err := k8s.Create(context.Background(), ns); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = env.Stop()
	os.Exit(code)
}

func newSlots() *Slots { return &Slots{Client: k8s, Reader: k8s, Namespace: operatorNS} }

func account(t *testing.T, owner string, max int32) *switchyardv1alpha1.AgentAccount {
	t.Helper()
	t.Cleanup(func() { deleteLeases(t, owner+"-claude-code") })
	return &switchyardv1alpha1.AgentAccount{
		ObjectMeta: metav1.ObjectMeta{Name: owner + "-claude-code", Namespace: operatorNS},
		Spec:       switchyardv1alpha1.AgentAccountSpec{CLI: switchyardv1alpha1.CLIClaudeCode, Owner: owner, MaxConcurrent: max},
	}
}

func task(t *testing.T, name string) *switchyardv1alpha1.AgentTask {
	t.Helper()
	held := true
	tk := &switchyardv1alpha1.AgentTask{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: switchyardv1alpha1.AgentTaskSpec{
			CLI: switchyardv1alpha1.CLIClaudeCode, Image: image, AccountRef: "x-claude-code", Held: &held,
			Prompt:    "p",
			Workspace: switchyardv1alpha1.Workspace{GitURL: "https://git.example.com/app.git", Commit: commit},
		},
	}
	if err := k8s.Create(context.Background(), tk); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.IgnoreNotFound(k8s.Delete(context.Background(), tk)) })
	return tk
}

func deleteTask(t *testing.T, tk *switchyardv1alpha1.AgentTask) {
	t.Helper()
	if err := k8s.Delete(context.Background(), tk); err != nil {
		t.Fatal(err)
	}
}

func deleteLeases(t *testing.T, account string) {
	t.Helper()
	var leases coordinationv1.LeaseList
	if err := k8s.List(context.Background(), &leases, client.InNamespace(operatorNS)); err != nil {
		t.Fatal(err)
	}
	for i := range leases.Items {
		if leases.Items[i].Annotations[AccountAnnotation] == account {
			_ = k8s.Delete(context.Background(), &leases.Items[i])
		}
	}
}

func mustAcquire(t *testing.T, s *Slots, a *switchyardv1alpha1.AgentAccount, tk *switchyardv1alpha1.AgentTask) string {
	t.Helper()
	name, err := s.Acquire(context.Background(), a, tk)
	if err != nil {
		t.Fatalf("acquire for %s: %v", tk.Name, err)
	}
	return name
}

func TestAcquireUpToMaxConcurrent(t *testing.T) {
	ctx := context.Background()
	s, a := newSlots(), account(t, "amy", 2)
	t1, t2, t3 := task(t, "amy-1"), task(t, "amy-2"), task(t, "amy-3")

	if got := mustAcquire(t, s, a, t1); got != "amy-claude-code-0" {
		t.Errorf("first slot %q", got)
	}
	if got := mustAcquire(t, s, a, t2); got != "amy-claude-code-1" {
		t.Errorf("second slot %q", got)
	}
	if _, err := s.Acquire(ctx, a, t3); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("third acquire: want ErrNoSlot, got %v", err)
	}
	if n, _ := s.Active(ctx, a.Name); n != 2 {
		t.Errorf("active %d, want 2", n)
	}
}

func TestDefaultIsOneSlot(t *testing.T) {
	s, a := newSlots(), account(t, "ben", 0)
	mustAcquire(t, s, a, task(t, "ben-1"))
	if _, err := s.Acquire(context.Background(), a, task(t, "ben-2")); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("want ErrNoSlot, got %v", err)
	}
}

func TestAcquireIsIdempotent(t *testing.T) {
	s, a := newSlots(), account(t, "cal", 3)
	t1 := task(t, "cal-1")
	first := mustAcquire(t, s, a, t1)
	if again := mustAcquire(t, s, a, t1); again != first {
		t.Fatalf("re-acquire gave %q, want %q", again, first)
	}
	if n, _ := s.Active(context.Background(), a.Name); n != 1 {
		t.Errorf("active %d, want 1", n)
	}
}

func TestReleaseFreesTheSlot(t *testing.T) {
	ctx := context.Background()
	s, a := newSlots(), account(t, "dee", 1)
	t1, t2 := task(t, "dee-1"), task(t, "dee-2")
	name := mustAcquire(t, s, a, t1)

	if err := s.Release(ctx, name, t2.UID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(ctx, a, t2); !errors.Is(err, ErrNoSlot) {
		t.Fatal("a release by a task that does not hold the slot freed it")
	}
	if err := s.Release(ctx, name, t1.UID); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, name, t1.UID); err != nil {
		t.Fatalf("second release: %v", err)
	}
	mustAcquire(t, s, a, t2)
}

func TestTakeoverWhenHolderIsDeleted(t *testing.T) {
	s, a := newSlots(), account(t, "eve", 1)
	t1, t2 := task(t, "eve-1"), task(t, "eve-2")
	name := mustAcquire(t, s, a, t1)
	deleteTask(t, t1)
	if got := mustAcquire(t, s, a, t2); got != name {
		t.Fatalf("took %q, want %q", got, name)
	}
}

func TestTakeoverWhenHolderFinished(t *testing.T) {
	ctx := context.Background()
	s, a := newSlots(), account(t, "fay", 1)
	t1, t2 := task(t, "fay-1"), task(t, "fay-2")
	mustAcquire(t, s, a, t1)

	t1.Status.Phase = switchyardv1alpha1.RunPhaseSucceeded
	if err := k8s.Status().Update(ctx, t1); err != nil {
		t.Fatal(err)
	}
	mustAcquire(t, s, a, t2)
}

func TestTakeoverWhenNameIsReused(t *testing.T) {
	s, a := newSlots(), account(t, "gus", 1)
	old := task(t, "gus-1")
	mustAcquire(t, s, a, old)
	deleteTask(t, old)
	reused := task(t, "gus-1")
	if reused.UID == old.UID {
		t.Fatal("expected a new UID")
	}
	mustAcquire(t, s, a, reused)
}

func TestNoTakeoverByTimeAlone(t *testing.T) {
	ctx := context.Background()
	s, a := newSlots(), account(t, "hal", 1)
	t1 := task(t, "hal-1")
	name := mustAcquire(t, s, a, t1)

	lease := &coordinationv1.Lease{}
	if err := k8s.Get(ctx, client.ObjectKey{Namespace: operatorNS, Name: name}, lease); err != nil {
		t.Fatal(err)
	}
	if lease.Spec.LeaseDurationSeconds != nil {
		t.Error("slot lease has a duration")
	}
	ancient := metav1.NewMicroTime(lease.Spec.AcquireTime.AddDate(-1, 0, 0))
	lease.Spec.AcquireTime, lease.Spec.RenewTime = &ancient, &ancient
	if err := k8s.Update(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(ctx, a, task(t, "hal-2")); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("an old lease of a live task was taken over: %v", err)
	}
}

func TestConcurrentAcquire(t *testing.T) {
	ctx := context.Background()
	s, a := newSlots(), account(t, "ivy", 3)
	tasks := make([]*switchyardv1alpha1.AgentTask, 12)
	for i := range tasks {
		tasks[i] = task(t, fmt.Sprintf("ivy-%d", i))
	}
	var (
		mu    sync.Mutex
		got   = map[string]string{}
		wg    sync.WaitGroup
		other []error
	)
	for _, tk := range tasks {
		wg.Go(func() {
			name, err := s.Acquire(ctx, a, tk)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				if prev, dup := got[name]; dup {
					other = append(other, fmt.Errorf("%s held by %s and %s", name, prev, tk.Name))
				}
				got[name] = tk.Name
			case !errors.Is(err, ErrNoSlot) && !apierrors.IsConflict(err):
				other = append(other, err)
			}
		})
	}
	wg.Wait()
	if len(other) > 0 {
		t.Fatal(other)
	}
	if len(got) != 3 {
		t.Fatalf("%d slots held, want 3: %v", len(got), got)
	}
}
