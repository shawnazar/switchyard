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

// Package slots limits how many tasks run at once on an AgentAccount. Each of
// the account's maxConcurrent slots is a coordination.k8s.io Lease named
// <account>-<i> in the operator namespace, held by an AgentTask UID.
//
// A slot is taken by Create; AlreadyExists means it is busy. A busy slot is
// taken over only when its holder task is gone or has finished, never because
// time passed. Takeover is an Update guarded by resourceVersion, so of two
// racing reconciles exactly one wins.
package slots

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
)

// Lease labels and annotations.
const (
	// SlotLabel marks Leases that are account slots, so they can be listed apart from others.
	SlotLabel = "switchyard.shawnazar.me/slot"
	// AccountAnnotation names the AgentAccount a slot belongs to. It is an
	// annotation because account names can exceed the 63-character label limit.
	AccountAnnotation       = "switchyard.shawnazar.me/account"
	TaskNamespaceAnnotation = "switchyard.shawnazar.me/task-namespace"
	TaskNameAnnotation      = "switchyard.shawnazar.me/task-name"
)

// ErrNoSlot means every slot of the account is held by a live task.
var ErrNoSlot = errors.New("no free slot on the account")

// Slots manages account slots in one namespace.
type Slots struct {
	// Client writes Leases.
	Client client.Client
	// Reader reads Leases and AgentTasks. Use the manager's API reader, not the
	// cache: a stale cache could miss a slot this task just took and hand it a
	// second one, or miss a new holder task and take its slot.
	Reader client.Reader
	// Namespace is the operator namespace, where the Leases live.
	Namespace string
}

// MaxConcurrent returns the account's slot count, applying the default of 1.
func MaxConcurrent(account *switchyardv1alpha1.AgentAccount) int {
	if account.Spec.MaxConcurrent > 0 {
		return int(account.Spec.MaxConcurrent)
	}
	return 1
}

// LeaseName returns the name of slot i of an account.
func LeaseName(account string, i int) string {
	return account + "-" + strconv.Itoa(i)
}

// Acquire gives the task a slot on the account and returns the Lease name. It is
// idempotent: a task that already holds a slot gets the same one back. It returns
// ErrNoSlot when every slot is held by a live task.
func (s *Slots) Acquire(
	ctx context.Context, account *switchyardv1alpha1.AgentAccount, task *switchyardv1alpha1.AgentTask,
) (string, error) {
	n := MaxConcurrent(account)
	holder := string(task.UID)
	if holder == "" {
		return "", errors.New("task has no UID")
	}
	// A task already holding a slot keeps it, even after maxConcurrent shrinks.
	held, err := s.heldBy(ctx, account.Name, holder)
	if err != nil || held != "" {
		return held, err
	}
	for i := range n {
		name := LeaseName(account.Name, i)
		err := s.Client.Create(ctx, s.newLease(name, account.Name, task))
		if err == nil {
			return name, nil
		}
		if !apierrors.IsAlreadyExists(err) {
			return "", fmt.Errorf("creating lease %s: %w", name, err)
		}
		won, err := s.takeOver(ctx, name, account.Name, task)
		if err != nil {
			return "", err
		}
		if won {
			return name, nil
		}
	}
	return "", ErrNoSlot
}

// Release frees the slot if the task holds it. A missing Lease or one held by
// another task is left alone.
func (s *Slots) Release(ctx context.Context, leaseName string, task types.UID) error {
	lease := &coordinationv1.Lease{}
	err := s.Reader.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: leaseName}, lease)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if holderOf(lease) != string(task) {
		return nil
	}
	err = s.Client.Delete(ctx, lease, client.Preconditions{
		UID: &lease.UID, ResourceVersion: &lease.ResourceVersion,
	})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		// Gone already, or changed hands after our read: either way not ours to delete.
		return nil
	}
	return err
}

// Active counts the account's held slots.
func (s *Slots) Active(ctx context.Context, account string) (int32, error) {
	leases, err := s.list(ctx)
	if err != nil {
		return 0, err
	}
	var n int32
	for i := range leases {
		if leases[i].Annotations[AccountAnnotation] == account && holderOf(&leases[i]) != "" {
			n++
		}
	}
	return n, nil
}

func (s *Slots) heldBy(ctx context.Context, account, holder string) (string, error) {
	leases, err := s.list(ctx)
	if err != nil {
		return "", err
	}
	for i := range leases {
		if leases[i].Annotations[AccountAnnotation] == account && holderOf(&leases[i]) == holder {
			return leases[i].Name, nil
		}
	}
	return "", nil
}

func (s *Slots) list(ctx context.Context) ([]coordinationv1.Lease, error) {
	var leases coordinationv1.LeaseList
	if err := s.Reader.List(ctx, &leases, client.InNamespace(s.Namespace), client.HasLabels{SlotLabel}); err != nil {
		return nil, fmt.Errorf("listing slot leases: %w", err)
	}
	return leases.Items, nil
}

// takeOver claims a busy slot if its holder is gone or finished. It reports whether this task now holds it.
func (s *Slots) takeOver(
	ctx context.Context, name, account string, task *switchyardv1alpha1.AgentTask,
) (bool, error) {
	lease := &coordinationv1.Lease{}
	if err := s.Reader.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: name}, lease); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil // freed meanwhile; the next Acquire call will get it
		}
		return false, err
	}
	if holderOf(lease) == string(task.UID) {
		return true, nil
	}
	alive, err := s.holderAlive(ctx, lease)
	if err != nil || alive {
		return false, err
	}
	fresh := s.newLease(name, account, task)
	lease.Labels, lease.Annotations, lease.Spec = fresh.Labels, fresh.Annotations, fresh.Spec
	// Update carries the resourceVersion we read, so a concurrent takeover makes this a conflict.
	err = s.Client.Update(ctx, lease)
	if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("taking over lease %s: %w", name, err)
	}
	return true, nil
}

// holderAlive reports whether the task named on the Lease still exists with the
// holder UID and has not finished. A task being deleted still counts as alive:
// its finalizer releases the slot once its Job is gone.
func (s *Slots) holderAlive(ctx context.Context, lease *coordinationv1.Lease) (bool, error) {
	holder := holderOf(lease)
	if holder == "" {
		return false, nil
	}
	key := client.ObjectKey{
		Namespace: lease.Annotations[TaskNamespaceAnnotation],
		Name:      lease.Annotations[TaskNameAnnotation],
	}
	if key.Namespace == "" || key.Name == "" {
		return false, nil
	}
	task := &switchyardv1alpha1.AgentTask{}
	err := s.Reader.Get(ctx, key, task)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if string(task.UID) != holder {
		return false, nil // the name was reused by a new task
	}
	switch task.Status.Phase {
	case switchyardv1alpha1.RunPhaseSucceeded, switchyardv1alpha1.RunPhaseFailed:
		return false, nil
	}
	return true, nil
}

func (s *Slots) newLease(name, account string, task *switchyardv1alpha1.AgentTask) *coordinationv1.Lease {
	holder := string(task.UID)
	now := metav1.NewMicroTime(metav1.Now().Time)
	return &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: s.Namespace,
			Labels:    map[string]string{SlotLabel: "true", "app.kubernetes.io/managed-by": "switchyard"},
			Annotations: map[string]string{
				AccountAnnotation:       account,
				TaskNamespaceAnnotation: task.Namespace,
				TaskNameAnnotation:      task.Name,
			},
		},
		// No leaseDurationSeconds: a slot never expires by time alone.
		Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder, AcquireTime: &now},
	}
}

func holderOf(lease *coordinationv1.Lease) string {
	if lease.Spec.HolderIdentity == nil {
		return ""
	}
	return *lease.Spec.HolderIdentity
}
