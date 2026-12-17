package main

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestDisposableName(t *testing.T) {
	got := disposableName("kube-lab", time.Unix(1700000000, 0))
	if want := "kube-lab-1700000000000000000"; got != want {
		t.Fatalf("disposableName = %q, want %q", got, want)
	}
	if len(got) > 63 || !regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`).MatchString(got) {
		t.Fatalf("not a valid DNS-1123 label: %q", got)
	}
}

func TestProvisionDeletesWithUIDPrecondition(t *testing.T) {
	cs := fake.NewSimpleClientset()
	// The fake clientset does not assign UIDs, so give created namespaces one.
	cs.PrependReactor("create", "namespaces", func(a k8stesting.Action) (bool, runtime.Object, error) {
		a.(k8stesting.CreateAction).GetObject().(*corev1.Namespace).UID = "test-uid"
		return false, nil, nil
	})
	var pre *metav1.Preconditions
	cs.PrependReactor("delete", "namespaces", func(a k8stesting.Action) (bool, runtime.Object, error) {
		pre = a.(k8stesting.DeleteAction).GetDeleteOptions().Preconditions
		return false, nil, nil
	})
	if err := provision(context.Background(), cs); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if pre == nil || pre.UID == nil || *pre.UID != "test-uid" {
		t.Fatalf("delete precondition UID = %+v, want test-uid", pre)
	}
}

func TestProvisionCleansUpWhenReadBackFails(t *testing.T) {
	cs := fake.NewSimpleClientset()
	deleted := false
	cs.PrependReactor("delete", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		deleted = true
		return false, nil, nil
	})
	cs.PrependReactor("get", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("boom")
	})
	if err := provision(context.Background(), cs); err == nil {
		t.Fatal("expected an error from the failed read-back")
	}
	if !deleted {
		t.Fatal("namespace was not cleaned up after the failed read-back")
	}
}

func TestWaitGoneTimesOut(t *testing.T) {
	cs := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "stuck"}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := waitGone(ctx, cs, "stuck"); err == nil {
		t.Fatal("expected an error when the namespace never disappears")
	}
}
