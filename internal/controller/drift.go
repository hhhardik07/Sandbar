package controller

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
)

// templateFieldOwner is the server-side apply field manager for template objects.
const templateFieldOwner = "sandbar-template"

// detectDrift reports whether fields Sandbar owns were changed by someone else.
// It compares the desired objects with the live ones on exactly those fields.
// (A dry-run apply cannot detect this: the applier still owns its fields, so
// re-applying never conflicts - it just writes the old value back.)
func (r *EnvironmentReconciler) detectDrift(ctx context.Context, nsName string, env *platformv1alpha1.Environment) (drifted bool, detail string, err error) {
	objects, err := templateObjects(env.Spec.Template, nsName)
	if err != nil {
		return false, "", err
	}
	var details []string
	for _, want := range objects {
		got := want.DeepCopyObject().(client.Object)
		if err := r.Get(ctx, client.ObjectKeyFromObject(want), got); err != nil {
			if apierrors.IsNotFound(err) {
				continue // not created yet: nothing to drift from
			}
			return false, "", fmt.Errorf("get %s %s: %w", want.GetObjectKind().GroupVersionKind().Kind, want.GetName(), err)
		}
		details = append(details, ownedFieldDrift(want, got)...)
	}
	if len(details) > 0 {
		return true, strings.Join(details, "; "), nil
	}
	return false, "", nil
}

// ownedFieldDrift lists the fields Sandbar owns whose live value differs from
// the desired one. This is the drift rule table.
func ownedFieldDrift(want, got client.Object) []string {
	var out []string
	switch w := want.(type) {
	case *appsv1.Deployment:
		g := got.(*appsv1.Deployment)
		if g.Spec.Replicas == nil || *g.Spec.Replicas != *w.Spec.Replicas {
			out = append(out, "spec.replicas")
		}
		if len(g.Spec.Template.Spec.Containers) != len(w.Spec.Template.Spec.Containers) {
			out = append(out, "spec.template.spec.containers")
			break
		}
		for i := range w.Spec.Template.Spec.Containers {
			if got, want := g.Spec.Template.Spec.Containers[i].Image, w.Spec.Template.Spec.Containers[i].Image; got != want {
				out = append(out, fmt.Sprintf("spec.template.spec.containers[%d].image (%s != %s)", i, got, want))
			}
		}
	case *corev1.Service:
		g := got.(*corev1.Service)
		if !equality.Semantic.DeepEqual(g.Spec.Selector, w.Spec.Selector) {
			out = append(out, "spec.selector")
		}
		if !equality.Semantic.DeepEqual(g.Spec.Ports, w.Spec.Ports) {
			out = append(out, "spec.ports")
		}
	}
	return out
}
