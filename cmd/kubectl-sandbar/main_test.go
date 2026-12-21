package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
	"github.com/hhhardik07/Sandbar/internal/controller"
)

func testClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := platformv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func testEnv() *platformv1alpha1.Environment {
	return &platformv1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: "auth-refactor", UID: "11111111-2222-3333-4444-555555555555"},
		Spec: platformv1alpha1.EnvironmentSpec{
			Template: "sample-app-v1", Owner: "hardik", TTL: metav1.Duration{Duration: 4 * 3600 * 1e9},
		},
		Status: platformv1alpha1.EnvironmentStatus{Phase: platformv1alpha1.PhaseReady},
	}
}

// capture runs f with stdout redirected and returns what it printed.
func capture(t *testing.T, f func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := f()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdout = old
	out, _ := io.ReadAll(r)
	return string(out), runErr
}

const (
	planCmd    = "plan"
	testNSName = "kp-auth-refactor-11111111"
)

func TestPlanEnvMissingNamespace(t *testing.T) {
	env := testEnv()
	c := testClient(t, env)
	out, err := capture(t, func() error { return run(context.Background(), []string{planCmd, env.Name}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "CreateNamespace") {
		t.Fatalf("expected CreateNamespace in plan output, got:\n%s", out)
	}
}

func TestPlanEnvOwnedNamespaceNoActions(t *testing.T) {
	env := testEnv()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNSName, Labels: map[string]string{
		controller.MarkerManaged:        "true",
		controller.MarkerEnvironmentUID: string(env.UID),
	}}}
	c := testClient(t, env, ns)
	out, err := capture(t, func() error { return run(context.Background(), []string{planCmd, env.Name}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no actions") {
		t.Fatalf("expected no actions, got:\n%s", out)
	}
}

func TestCleanupPlanUnownedRefuses(t *testing.T) {
	env := testEnv()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNSName}}
	c := testClient(t, env, ns)
	out, err := capture(t, func() error { return run(context.Background(), []string{"cleanup", planCmd, env.Name}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Blocked") || !strings.Contains(out, "not owned") {
		t.Fatalf("expected Blocked with reason, got:\n%s", out)
	}
	if !strings.Contains(out, "nothing is deleted") {
		t.Fatalf("expected no-delete disclaimer, got:\n%s", out)
	}
}

func TestCleanupPlanOwnedDeletes(t *testing.T) {
	env := testEnv()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNSName, Labels: map[string]string{
		controller.MarkerManaged:        "true",
		controller.MarkerEnvironmentUID: string(env.UID),
	}}}
	c := testClient(t, env, ns)
	out, err := capture(t, func() error { return run(context.Background(), []string{"cleanup", planCmd, env.Name}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "DeleteNamespace") {
		t.Fatalf("expected DeleteNamespace, got:\n%s", out)
	}
}

func TestStatusLists(t *testing.T) {
	c := testClient(t, testEnv())
	out, err := capture(t, func() error { return run(context.Background(), []string{"status"}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "auth-refactor") || !strings.Contains(out, "Ready") {
		t.Fatalf("unexpected status output:\n%s", out)
	}
}

func TestUnknownCommand(t *testing.T) {
	c := testClient(t)
	if _, err := capture(t, func() error { return run(context.Background(), []string{"nope"}, c) }); err == nil {
		t.Fatal("expected an error for an unknown command")
	}
}

func TestPlanFileLocalAndDryRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "env.yaml")
	if err := os.WriteFile(path, []byte(`
apiVersion: platform.sandbar.dev/v1alpha1
kind: Environment
metadata:
  name: auth-refactor
spec:
  template: sample-app-v1
  owner: hardik
  ttl: 4h
`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := testClient(t)
	out, err := capture(t, func() error { return run(context.Background(), []string{planCmd, "-f", path}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "LOCAL PLAN") || !strings.Contains(out, "CreateNamespace") {
		t.Fatalf("expected local plan output, got:\n%s", out)
	}
	if !strings.Contains(out, "ADMISSION DRY-RUN") {
		t.Fatalf("expected admission dry-run section, got:\n%s", out)
	}
}

func TestPlanExpiringIsNotADeletionYet(t *testing.T) {
	env := testEnv()
	env.Status.Phase = platformv1alpha1.PhaseExpiring
	exp := metav1.NewTime(time.Now().Add(time.Minute))
	env.Status.ExpiresAt = &exp
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNSName, Labels: map[string]string{
		controller.MarkerManaged:        controller.MarkerManagedValue,
		controller.MarkerEnvironmentUID: string(env.UID),
	}}}
	c := testClient(t, env, ns)
	out, err := capture(t, func() error { return run(context.Background(), []string{planCmd, env.Name}, c) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "DeleteNamespace") {
		t.Fatalf("expiring before the grace period must not plan a delete, got:\n%s", out)
	}
	if !strings.Contains(out, "grace period") {
		t.Fatalf("expected a grace-period note, got:\n%s", out)
	}
}
