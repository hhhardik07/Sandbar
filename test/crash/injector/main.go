// crash-injector runs the Environment reconciler in a poll loop and exits
// (code 137, like SIGKILL) right after one chosen API write, to simulate a
// controller crash at that exact point. Test-only helper for test/crash/run.sh.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
	"github.com/hhhardik07/Sandbar/internal/controller"
)

func main() {
	after := os.Getenv("CRASH_AFTER")
	if after == "" {
		fmt.Fprintln(os.Stderr, "CRASH_AFTER must be set, e.g. create:namespaces")
		os.Exit(2)
	}
	cfg, err := ctrl.GetConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "load kubeconfig:", err)
		os.Exit(2)
	}
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := platformv1alpha1.AddToScheme(scheme); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	base, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, "build client:", err)
		os.Exit(2)
	}

	// The crash is injected on the controller's own client; the list call below
	// uses the unwrapped client so it never triggers the crash.
	crashing := &crashClient{Client: base, after: after}
	r := &controller.EnvironmentReconciler{Client: crashing, Scheme: scheme, Config: cfg}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	for {
		var list platformv1alpha1.EnvironmentList
		if err := base.List(ctx, &list); err == nil {
			for i := range list.Items {
				req := ctrl.Request{NamespacedName: types.NamespacedName{Name: list.Items[i].Name}}
				if _, err := r.Reconcile(ctx, req); err != nil {
					fmt.Fprintln(os.Stderr, "reconcile:", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// crashClient exits right after a successful Create, Update or Delete of the
// resource named in after ("create:namespaces", "update:environments", ...).
type crashClient struct {
	client.Client
	after string
}

func (c *crashClient) maybeCrash(op string, obj client.Object) {
	if c.after == op+":"+resourceOf(obj) {
		fmt.Fprintf(os.Stderr, "injected crash after %s %s\n", op, obj.GetName())
		os.Exit(137)
	}
}

func (c *crashClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	err := c.Client.Create(ctx, obj, opts...)
	if err == nil {
		c.maybeCrash("create", obj)
	}
	return err
}

func (c *crashClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	err := c.Client.Update(ctx, obj, opts...)
	if err == nil {
		c.maybeCrash("update", obj)
	}
	return err
}

func (c *crashClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	err := c.Client.Delete(ctx, obj, opts...)
	if err == nil {
		c.maybeCrash("delete", obj)
	}
	return err
}

// resourceOf maps the objects the controller writes to their API resource name.
func resourceOf(obj client.Object) string {
	switch obj.(type) {
	case *corev1.Namespace:
		return "namespaces"
	case *corev1.ResourceQuota:
		return "resourcequotas"
	case *platformv1alpha1.Environment:
		return "environments"
	case *platformv1alpha1.AuditRecord:
		return "auditrecords"
	}
	return ""
}
