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
)

const probeName = "sandbar-probe"

// probeScript checks that the template Service is unreachable (negative
// control) while the API server is reachable (positive control: the probe's own
// network and DNS really work, so a blocked app is policy, not breakage).
const probeScript = `
if wget -T 3 -qO- http://sample-app >/dev/null 2>&1; then echo NEGATIVE_FAILED; else echo NEGATIVE_OK; fi
if nc -z -w 3 kubernetes.default.svc 443 >/dev/null 2>&1; then echo POSITIVE_OK; else echo POSITIVE_FAILED; fi
`

// verifyIsolation runs the probe pod in the environment namespace and reports
// whether isolation is proven. done is false while the probe has not finished.
func (r *EnvironmentReconciler) verifyIsolation(ctx context.Context, nsName string) (done, isolated bool, detail string, err error) {
	probe := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: probeName, Namespace: nsName}}
	err = r.Get(ctx, client.ObjectKeyFromObject(probe), probe)
	if apierrors.IsNotFound(err) {
		probe = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: probeName, Namespace: nsName},
			Spec: corev1.PodSpec{
				RestartPolicy: corev1.RestartPolicyNever,
				Containers: []corev1.Container{{
					Name:    "probe",
					Image:   "busybox:1.36",
					Command: []string{"/bin/sh", "-c", probeScript},
				}},
			},
		}
		if err := r.Create(ctx, probe); err != nil && !apierrors.IsAlreadyExists(err) {
			return false, false, "", fmt.Errorf("create probe: %w", err)
		}
		return false, false, "probe started", nil
	}
	if err != nil {
		return false, false, "", fmt.Errorf("get probe: %w", err)
	}

	switch probe.Status.Phase {
	case corev1.PodSucceeded:
		logs, err := r.podLogs(ctx, nsName, probeName)
		if err != nil {
			return false, false, "", err
		}
		_ = r.Delete(ctx, probe)
		return true, parseIsolationLogs(logs), strings.Join(strings.Fields(logs), " "), nil
	case corev1.PodFailed:
		_ = r.Delete(ctx, probe)
		return true, false, "probe failed: " + probe.Status.Message, nil
	}
	return false, false, "probe running", nil
}

// parseIsolationLogs reports whether the probe proved both controls.
func parseIsolationLogs(logs string) bool {
	return strings.Contains(logs, "NEGATIVE_OK") && strings.Contains(logs, "POSITIVE_OK")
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
