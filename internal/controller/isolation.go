package controller

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
)

// probeName embeds the Environment UID so a tenant cannot pre-create a pod
// that the controller would mistake for its own probe.
func probeName(env *platformv1alpha1.Environment) string {
	uid := strings.ReplaceAll(string(env.UID), "-", "")
	if len(uid) > 8 {
		uid = uid[:8]
	}
	return "sandbar-probe-" + uid
}

// probeScript checks that target is unreachable (negative control) while the
// API server is reachable (positive control: the probe's own network and DNS
// really work, so a blocked app is policy, not breakage). target may be empty
// when the template has no Service.
func probeScript(target string) string {
	var b strings.Builder
	if target != "" {
		fmt.Fprintf(&b, "if wget -T 3 -qO- http://%s >/dev/null 2>&1; then echo NEGATIVE_FAILED; else echo NEGATIVE_OK; fi\n", target)
	}
	b.WriteString("if nc -z -w 3 kubernetes.default.svc 443 >/dev/null 2>&1; then echo POSITIVE_OK; else echo POSITIVE_FAILED; fi\n")
	return b.String()
}

// probeTarget returns the template's Service name, or "" if it has none.
func probeTarget(env *platformv1alpha1.Environment) (string, error) {
	objects, err := templateObjects(env.Spec.Template, NamespaceName(env))
	if err != nil {
		return "", err
	}
	for _, o := range objects {
		if svc, ok := o.(*corev1.Service); ok {
			return svc.Name, nil
		}
	}
	return "", nil
}

// verifyIsolation runs the probe pod in the environment namespace and reports
// whether isolation is proven. done is false while the probe has not finished.
func (r *EnvironmentReconciler) verifyIsolation(ctx context.Context, env *platformv1alpha1.Environment) (done, isolated bool, detail string, err error) {
	nsName := NamespaceName(env)
	name := probeName(env)
	probe := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: nsName}}
	err = r.Get(ctx, client.ObjectKeyFromObject(probe), probe)
	if apierrors.IsNotFound(err) {
		target, err := probeTarget(env)
		if err != nil {
			return false, false, "", err
		}
		probe = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: nsName,
				Labels:    map[string]string{MarkerEnvironmentUID: string(env.UID)},
			},
			Spec: corev1.PodSpec{
				RestartPolicy: corev1.RestartPolicyNever,
				Containers: []corev1.Container{{
					Name:    "probe",
					Image:   "busybox:1.36",
					Command: []string{"/bin/sh", "-c", probeScript(target)},
				}},
			},
		}
		if err := r.Create(ctx, probe); err != nil {
			return false, false, "", fmt.Errorf("create probe: %w", err)
		}
		return false, false, "probe started", nil
	}
	if err != nil {
		return false, false, "", fmt.Errorf("get probe: %w", err)
	}
	if probe.Labels[MarkerEnvironmentUID] != string(env.UID) {
		return false, false, "", fmt.Errorf("probe pod %s exists but is not owned by this Environment", name)
	}

	switch probe.Status.Phase {
	case corev1.PodSucceeded:
		logs, err := r.podLogs(ctx, nsName, name)
		if err != nil {
			return false, false, "", err
		}
		isolated := parseIsolationLogs(logs)
		if isolated {
			// Only a passing probe is removed, so a failed one stays put and a
			// broken CNI does not spin a new pod every requeue.
			_ = r.Delete(ctx, probe)
		}
		return true, isolated, strings.Join(strings.Fields(logs), " "), nil
	case corev1.PodFailed:
		// Keep the failed pod as evidence; the condition reports why.
		return true, false, "probe failed: " + probe.Status.Message, nil
	}
	return false, false, "probe running", nil
}

// parseIsolationLogs reports whether the probe proved the controls: the app
// must never be reachable, the API server must be.
func parseIsolationLogs(logs string) bool {
	return strings.Contains(logs, "POSITIVE_OK") && !strings.Contains(logs, "NEGATIVE_FAILED")
}

func (r *EnvironmentReconciler) podLogs(ctx context.Context, ns, name string) (string, error) {
	cs, err := kubernetes.NewForConfig(r.Config)
	if err != nil {
		return "", fmt.Errorf("build clientset: %w", err)
	}
	raw, err := cs.CoreV1().Pods(ns).GetLogs(name, &corev1.PodLogOptions{}).Do(ctx).Raw()
	if err != nil {
		return "", fmt.Errorf("read probe logs: %w", err)
	}
	return string(raw), nil
}
