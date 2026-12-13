package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A namespace the controller does not watch is skipped before any List, which
// a namespace-scoped cache would refuse.
func TestTasksInUnwatchedNamespace(t *testing.T) {
	r := &AgentTaskReconciler{WatchNamespaces: []string{"team-a"}}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system"}}
	if got := r.tasksInNamespace(context.Background(), ns); got != nil {
		t.Fatalf("want no requests, got %v", got)
	}
}
