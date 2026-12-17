// kube-lab: talk to the cluster directly - list, create one disposable
// namespace, read it back, delete only that namespace.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "kube-lab:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{},
	).ClientConfig()
	if err != nil {
		return fmt.Errorf("load kubeconfig: %w", err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return fmt.Errorf("build client: %w", err)
	}
	return provision(ctx, cs)
}

// provision performs the lab operations against cs.
func provision(ctx context.Context, cs kubernetes.Interface) error {
	nss, err := cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list namespaces: %w", err)
	}
	fmt.Printf("namespaces (%d): ", len(nss.Items))
	for i, n := range nss.Items {
		if i > 0 {
			fmt.Print(", ")
		}
		fmt.Print(n.Name)
	}
	fmt.Println()

	pods, err := cs.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list pods: %w", err)
	}
	fmt.Printf("pods in kube-system: %d\n", len(pods.Items))

	name := disposableName("kube-lab", time.Now())
	created, err := cs.CoreV1().Namespaces().Create(ctx,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	fmt.Printf("created namespace %s (uid %s)\n", created.Name, created.UID)
	// Best-effort cleanup: a later error or cancellation must not leak the namespace.
	// The UID precondition keeps this delete safe.
	defer func() {
		_ = cs.CoreV1().Namespaces().Delete(context.WithoutCancel(ctx), created.Name,
			metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &created.UID}})
	}()

	got, err := cs.CoreV1().Namespaces().Get(ctx, created.Name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read back %s: %w", created.Name, err)
	}

	// Delete only the namespace this run created: the UID precondition means a
	// same-named namespace recreated in between is never the one deleted.
	pre := metav1.Preconditions{UID: &got.UID}
	if err := cs.CoreV1().Namespaces().Delete(ctx, got.Name, metav1.DeleteOptions{Preconditions: &pre}); err != nil {
		return fmt.Errorf("delete %s: %w", got.Name, err)
	}
	// Delete is asynchronous: only report success once the namespace is gone.
	if err := waitGone(ctx, cs, got.Name); err != nil {
		return err
	}
	fmt.Printf("deleted namespace %s\n", got.Name)
	return nil
}

// waitGone polls until the namespace no longer exists.
func waitGone(ctx context.Context, cs kubernetes.Interface, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		_, err := cs.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("wait for %s deletion: %w", name, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("namespace %s still present: %w", name, context.Cause(ctx))
		case <-time.After(2 * time.Second):
		}
	}
}

// disposableName returns a DNS-1123 namespace name unique to this run.
func disposableName(prefix string, now time.Time) string {
	return fmt.Sprintf("%s-%d", prefix, now.UnixNano())
}
