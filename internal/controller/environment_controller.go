/*
Copyright 2026 hardik.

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

package controller

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
	"github.com/hhhardik07/Sandbar/internal/planner"
	"github.com/hhhardik07/Sandbar/internal/state"
)

const (
	// cleanupFinalizer keeps the Environment object alive until owned resources are gone.
	cleanupFinalizer = "platform.sandbar.dev/cleanup"
	// markerManaged and markerEnvironmentUID mark namespaces created by Sandbar.
	markerManaged        = "platform.sandbar.dev/managed"
	markerEnvironmentUID = "platform.sandbar.dev/environment-uid"
	// requeueWhileDeleting is how often cleanup re-checks that a namespace is gone.
	requeueWhileDeleting = 2 * time.Second
	// requeueWhileWaiting is how often we re-check while waiting for the workload.
	requeueWhileWaiting = 5 * time.Second
	// requeuePeriodic re-checks guardrails and the namespace even without events.
	requeuePeriodic = 10 * time.Minute
	// gracePeriod is how long an expired Environment may still run before deletion.
	gracePeriod = 2 * time.Minute
	// cleanupBlockedAfter is when a terminating namespace is reported as stuck.
	cleanupBlockedAfter = 5 * time.Minute
	// requeueBlocked is the slow poll for a stuck namespace.
	requeueBlocked = time.Minute
)

// EnvironmentReconciler reconciles a Environment object
type EnvironmentReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// Config builds the per-environment client; nil means the per-env
	// ServiceAccount path is skipped (used by older unit tests).
	Config *rest.Config
	// Now is the clock; nil means time.Now (tests override it).
	Now func() time.Time
}

func (r *EnvironmentReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// +kubebuilder:rbac:groups=platform.sandbar.dev,resources=environments,verbs=get;list;watch;delete
// +kubebuilder:rbac:groups=platform.sandbar.dev,resources=environments/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=platform.sandbar.dev,resources=environments/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups="",resources=resourcequotas,verbs=get;list;watch;create
// +kubebuilder:rbac:groups="",resources=limitranges,verbs=get;list;watch;create
// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch
// +kubebuilder:rbac:groups=rbac.authorization.k8s.io,resources=roles;rolebindings,verbs=get;list;watch;create
// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=impersonate
// +kubebuilder:rbac:groups="",resources=users,verbs=impersonate
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;create;delete
// +kubebuilder:rbac:groups="",resources=pods/log,verbs=get

// Reconcile keeps one marked namespace per Environment in sync with it.
func (r *EnvironmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	var env platformv1alpha1.Environment
	if err := r.Get(ctx, req.NamespacedName, &env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !env.DeletionTimestamp.IsZero() {
		return r.cleanup(ctx, &env)
	}
	phaseBefore := env.Status.Phase

	if !controllerutil.ContainsFinalizer(&env, cleanupFinalizer) {
		controllerutil.AddFinalizer(&env, cleanupFinalizer)
		if err := r.Update(ctx, &env); err != nil {
			return ctrl.Result{}, fmt.Errorf("add finalizer: %w", err)
		}
		// The update triggers another reconcile; the rest runs then.
		return ctrl.Result{}, nil
	}
	advanceTo(&env, platformv1alpha1.PhasePending)

	want := NamespaceName(&env)
	if got := env.Status.NamespaceName; got != "" && got != want {
		return ctrl.Result{}, fmt.Errorf("status namespace %q does not match derived name %q", got, want)
	}

	ns := &corev1.Namespace{}
	err := r.Get(ctx, client.ObjectKey{Name: want}, ns)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("get namespace %s: %w", want, err)
	}
	observed := planner.Observed{
		NamespaceExists: err == nil,
		Managed:         ns.Labels[markerManaged] == "true",
		EnvironmentUID:  ns.Labels[markerEnvironmentUID],
	}
	for _, a := range planner.Plan(planner.Desired{Namespace: want, UID: string(env.UID)}, observed) {
		switch a.Type {
		case planner.CreateNamespace:
			ns = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name: want,
				Labels: map[string]string{
					markerManaged:        "true",
					markerEnvironmentUID: string(env.UID),
					// Pod Security Admission: block clearly unsafe pods, warn on the rest.
					"pod-security.kubernetes.io/enforce": "baseline",
					"pod-security.kubernetes.io/audit":   "restricted",
					"pod-security.kubernetes.io/warn":    "restricted",
				},
			}}
			if err := r.Create(ctx, ns); err != nil {
				return ctrl.Result{}, fmt.Errorf("create namespace %s: %w", want, err)
			}
			log.Info("created namespace", "namespace", want, "reason", a.Reason)
		case planner.Blocked:
			// Never adopt or relabel an existing namespace.
			return ctrl.Result{}, fmt.Errorf("namespace %s: %s", a.Target, a.Reason)
		}
	}

	if err := r.ensureGuardrails(ctx, want); err != nil {
		return ctrl.Result{}, err
	}
	advanceTo(&env, platformv1alpha1.PhaseProvisioning)

	// Drift is detect-only: check before applying, and do not re-apply over it.
	driftChecked, drifted, driftDetail := false, false, ""
	if env.Status.Phase == platformv1alpha1.PhaseReady || env.Status.Phase == platformv1alpha1.PhaseDrifted {
		var err error
		drifted, driftDetail, err = r.detectDrift(ctx, want, &env)
		if err != nil {
			return ctrl.Result{}, err
		}
		driftChecked = true
		if drifted {
			advanceTo(&env, platformv1alpha1.PhaseDrifted)
		} else {
			driftDetail = ""
			advanceTo(&env, platformv1alpha1.PhaseReady)
		}
	}
	if env.Status.Phase != platformv1alpha1.PhaseDrifted {
		if err := r.applyTemplate(ctx, want, &env); err != nil {
			return ctrl.Result{}, err
		}
		advanceTo(&env, platformv1alpha1.PhaseConfiguring)
	}
	ready, err := r.workloadReady(ctx, &env)
	if err != nil {
		return ctrl.Result{}, err
	}
	if ready {
		advanceTo(&env, platformv1alpha1.PhaseVerifying)
	}

	isoDone, isoOK, isoMsg := false, false, ""
	if env.Status.Phase == platformv1alpha1.PhaseVerifying {
		var err error
		isoDone, isoOK, isoMsg, err = r.verifyIsolation(ctx, &env)
		if err != nil {
			return ctrl.Result{}, err
		}
		if isoDone && isoOK {
			advanceTo(&env, platformv1alpha1.PhaseReady)
		}
	}

	// TTL: enter Expiring when the deadline passes, request deletion after the
	// grace period. The guarded cleanup path handles the rest.
	if env.Status.ExpiresAt != nil {
		switch now := r.now(); {
		case !now.Before(env.Status.ExpiresAt.Add(gracePeriod)):
			// The delete guard policy requires the Expiring phase to be recorded first.
			if env.Status.Phase != platformv1alpha1.PhaseExpiring {
				advanceTo(&env, platformv1alpha1.PhaseExpiring)
				if err := r.Status().Update(ctx, &env); err != nil {
					return ctrl.Result{}, fmt.Errorf("update status: %w", err)
				}
			}
			if err := r.Delete(ctx, &env); err != nil {
				return ctrl.Result{}, fmt.Errorf("delete expired environment: %w", err)
			}
			return ctrl.Result{}, nil
		case now.After(env.Status.ExpiresAt.Time):
			advanceTo(&env, platformv1alpha1.PhaseExpiring)
		}
	}

	changed := env.Status.NamespaceName != want || env.Status.Phase != phaseBefore
	env.Status.NamespaceName = want
	expires := metav1.NewTime(env.CreationTimestamp.Add(env.Spec.TTL.Duration))
	if env.Status.ExpiresAt == nil || !env.Status.ExpiresAt.Equal(&expires) {
		env.Status.ExpiresAt = &expires
		changed = true
	}
	changed = meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
		Type:               "NamespaceReady",
		Status:             metav1.ConditionTrue,
		Reason:             "NamespaceExists",
		Message:            "the environment namespace exists",
		ObservedGeneration: env.Generation,
	}) || changed
	changed = meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
		Type:               "GuardrailsReady",
		Status:             metav1.ConditionTrue,
		Reason:             "GuardrailsApplied",
		Message:            "quota, limits, default-deny network policy and the workload service account exist",
		ObservedGeneration: env.Generation,
	}) || changed
	if isoDone {
		st, reason := metav1.ConditionFalse, "ControlsFailed"
		if isoOK {
			st, reason = metav1.ConditionTrue, "ControlsPassed"
		}
		changed = meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
			Type:               "Isolated",
			Status:             st,
			Reason:             reason,
			Message:            isoMsg,
			ObservedGeneration: env.Generation,
		}) || changed
	}
	if driftChecked {
		st, reason := metav1.ConditionFalse, "InSync"
		if drifted {
			st, reason = metav1.ConditionTrue, "FieldConflict"
		}
		changed = meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
			Type:               "Drifted",
			Status:             st,
			Reason:             reason,
			Message:            driftDetail,
			ObservedGeneration: env.Generation,
		}) || changed
	}
	if env.Status.ExpiresAt != nil && r.now().After(env.Status.ExpiresAt.Time) {
		changed = meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
			Type:               "Expired",
			Status:             metav1.ConditionTrue,
			Reason:             "TTLPassed",
			Message:            "TTL passed; the environment is deleted after the grace period",
			ObservedGeneration: env.Generation,
		}) || changed
	}
	if changed {
		if err := r.Status().Update(ctx, &env); err != nil {
			return ctrl.Result{}, fmt.Errorf("update status: %w", err)
		}
	}

	// Periodic re-check: guardrails or the namespace may change without an
	// Environment event. While waiting for the workload, poll sooner; never
	// sleep past the expiry deadline.
	requeue := requeuePeriodic
	if env.Status.Phase == platformv1alpha1.PhaseConfiguring || env.Status.Phase == platformv1alpha1.PhaseVerifying || env.Status.Phase == platformv1alpha1.PhaseExpiring {
		requeue = requeueWhileWaiting
	}
	if env.Status.ExpiresAt != nil {
		if until := env.Status.ExpiresAt.Sub(r.now()); until < requeue {
			requeue = until
			if requeue <= 0 {
				requeue = requeueWhileWaiting
			}
		}
	}
	return ctrl.Result{RequeueAfter: requeue}, nil
}

// cleanup deletes only the namespace this Environment owns, then releases the finalizer.
func (r *EnvironmentReconciler) cleanup(ctx context.Context, env *platformv1alpha1.Environment) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	if !controllerutil.ContainsFinalizer(env, cleanupFinalizer) {
		return ctrl.Result{}, nil
	}

	// Derive the name instead of trusting status: the namespace is created
	// before status is written, so status may still be empty on deletion.
	name := NamespaceName(env)
	ns := &corev1.Namespace{}
	err := r.Get(ctx, client.ObjectKey{Name: name}, ns)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("get namespace %s: %w", name, err)
	}
	observed := planner.Observed{
		NamespaceExists: err == nil,
		Managed:         ns.Labels[markerManaged] == "true",
		EnvironmentUID:  ns.Labels[markerEnvironmentUID],
	}
	for _, a := range planner.Plan(planner.Desired{Namespace: name, UID: string(env.UID), Deleting: true}, observed) {
		switch a.Type {
		case planner.DeleteNamespace:
			// Deletion is starting: make the phase honest.
			if env.Status.Phase != platformv1alpha1.PhaseCleaning {
				advanceTo(env, platformv1alpha1.PhaseCleaning)
				if err := r.Status().Update(ctx, env); err != nil {
					return ctrl.Result{}, fmt.Errorf("update status: %w", err)
				}
			}
			if ns.DeletionTimestamp.IsZero() {
				if err := r.Delete(ctx, ns); err != nil {
					return ctrl.Result{}, fmt.Errorf("delete namespace %s: %w", name, err)
				}
				log.Info("deleting namespace", "namespace", name, "reason", a.Reason)
				return ctrl.Result{RequeueAfter: requeueWhileDeleting}, nil
			}
			// Stuck terminating: surface it instead of looping silently.
			if stuck := r.now().Sub(ns.DeletionTimestamp.Time); stuck > cleanupBlockedAfter {
				meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
					Type:               "CleanupBlocked",
					Status:             metav1.ConditionTrue,
					Reason:             "NamespaceStuckTerminating",
					Message:            fmt.Sprintf("namespace %s has been terminating for %s", name, stuck.Round(time.Second)),
					ObservedGeneration: env.Generation,
				})
				if err := r.Status().Update(ctx, env); err != nil {
					return ctrl.Result{}, fmt.Errorf("update status: %w", err)
				}
				return ctrl.Result{RequeueAfter: requeueBlocked}, nil
			}
			// Wait until the namespace is actually gone before releasing the finalizer.
			return ctrl.Result{RequeueAfter: requeueWhileDeleting}, nil
		case planner.Blocked:
			return ctrl.Result{}, fmt.Errorf("refusing to delete namespace %s: %s", a.Target, a.Reason)
		}
	}

	controllerutil.RemoveFinalizer(env, cleanupFinalizer)
	if err := r.Update(ctx, env); err != nil {
		return ctrl.Result{}, fmt.Errorf("remove finalizer: %w", err)
	}
	return ctrl.Result{}, nil
}

// ensureGuardrails creates the protective objects inside the environment
// namespace. Create-if-missing only: the controller has no patch permission,
// so drift is detected later rather than silently overwritten.
func (r *EnvironmentReconciler) ensureGuardrails(ctx context.Context, nsName string) error {
	objects := []client.Object{
		&corev1.ResourceQuota{
			ObjectMeta: metav1.ObjectMeta{Name: "sandbox-quota", Namespace: nsName},
			Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{
				corev1.ResourcePods:           resource.MustParse("20"),
				corev1.ResourceRequestsCPU:    resource.MustParse("2"),
				corev1.ResourceRequestsMemory: resource.MustParse("2Gi"),
				corev1.ResourceLimitsCPU:      resource.MustParse("4"),
				corev1.ResourceLimitsMemory:   resource.MustParse("4Gi"),
			}},
		},
		&corev1.LimitRange{
			ObjectMeta: metav1.ObjectMeta{Name: "sandbox-limits", Namespace: nsName},
			Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				Default: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("500m"),
					corev1.ResourceMemory: resource.MustParse("512Mi"),
				},
				DefaultRequest: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("100m"),
					corev1.ResourceMemory: resource.MustParse("128Mi"),
				},
				Max: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("1"),
					corev1.ResourceMemory: resource.MustParse("1Gi"),
				},
			}}},
		},
		&networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "default-deny-ingress", Namespace: nsName},
			Spec: networkingv1.NetworkPolicySpec{
				PodSelector: metav1.LabelSelector{},
				PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			},
		},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: nsName}},
		// What the template is allowed to do, and nothing more.
		&rbacv1.Role{
			ObjectMeta: metav1.ObjectMeta{Name: "template-applier", Namespace: nsName},
			Rules: []rbacv1.PolicyRule{
				{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"get", "list", "watch", "create", "patch"}},
				{APIGroups: []string{""}, Resources: []string{"services"}, Verbs: []string{"get", "list", "watch", "create", "patch"}},
			},
		},
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "template-applier", Namespace: nsName},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "app", Namespace: nsName}},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: "template-applier"},
		},
	}
	for _, obj := range objects {
		if err := r.Create(ctx, obj); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create guardrail %s %s/%s: %w", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName(), err)
		}
	}
	return nil
}

// applyTemplate applies the approved template inside the namespace using the
// environment's own ServiceAccount identity, not the controller's.
func (r *EnvironmentReconciler) applyTemplate(ctx context.Context, nsName string, env *platformv1alpha1.Environment) error {
	if r.Config == nil {
		return fmt.Errorf("template client config is not set")
	}
	objects, err := templateObjects(env.Spec.Template, nsName)
	if err != nil {
		return err
	}
	cfg := rest.CopyConfig(r.Config)
	cfg.Impersonate = rest.ImpersonationConfig{
		UserName: "system:serviceaccount:" + nsName + ":app",
	}
	c, err := client.New(cfg, client.Options{Scheme: r.Scheme})
	if err != nil {
		return fmt.Errorf("build template client: %w", err)
	}
	for _, obj := range objects {
		if err := c.Patch(ctx, obj, client.Apply, client.FieldOwner(templateFieldOwner), client.ForceOwnership); err != nil {
			return fmt.Errorf("apply %s %s: %w", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), err)
		}
	}
	return nil
}

// templateObjects is the embedded catalog of administrator-approved templates.
// A ConfigMap-backed catalog replaces it once the format is settled.
func templateObjects(name, nsName string) ([]client.Object, error) {
	switch name {
	case "sample-app-v1":
		labels := map[string]string{"app": "sample-app"}
		replicas := int32(1)
		return []client.Object{
			&appsv1.Deployment{
				TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
				ObjectMeta: metav1.ObjectMeta{Name: "sample-app", Namespace: nsName, Labels: labels},
				Spec: appsv1.DeploymentSpec{
					Replicas: &replicas,
					Selector: &metav1.LabelSelector{MatchLabels: labels},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: labels},
						Spec: corev1.PodSpec{Containers: []corev1.Container{{
							Name:  "web",
							Image: "nginx:alpine",
							Ports: []corev1.ContainerPort{{ContainerPort: 80}},
						}}},
					},
				},
			},
			&corev1.Service{
				TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
				ObjectMeta: metav1.ObjectMeta{Name: "sample-app", Namespace: nsName},
				Spec: corev1.ServiceSpec{
					Selector: labels,
					Ports:    []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt32(80), Protocol: corev1.ProtocolTCP}},
				},
			},
		}, nil
	}
	return nil, fmt.Errorf("template %q is not in the approved catalog", name)
}

// advanceTo moves the phase forward when the state machine permits it from the
// current phase; otherwise it does nothing (never moves backwards).
func advanceTo(env *platformv1alpha1.Environment, to platformv1alpha1.EnvironmentPhase) {
	if env.Status.Phase == to || !state.CanTransition(env.Status.Phase, to) {
		return
	}
	env.Status.Phase = to
}

// workloadReady reports whether the template's Deployment has an available replica.
func (r *EnvironmentReconciler) workloadReady(ctx context.Context, env *platformv1alpha1.Environment) (bool, error) {
	objects, err := templateObjects(env.Spec.Template, NamespaceName(env))
	if err != nil {
		return false, err
	}
	for _, obj := range objects {
		d, ok := obj.(*appsv1.Deployment)
		if !ok {
			continue
		}
		if err := r.Get(ctx, client.ObjectKeyFromObject(d), d); err != nil {
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return false, fmt.Errorf("get workload %s: %w", d.Name, err)
		}
		return d.Status.AvailableReplicas > 0, nil
	}
	return true, nil // nothing to wait for
}

var invalidNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

// NamespaceName derives a deterministic DNS-1123 namespace name from the
// Environment name and UID. The UID distinguishes a deleted-and-recreated
// Environment from its earlier incarnation.
func NamespaceName(env *platformv1alpha1.Environment) string {
	name := strings.Trim(invalidNameChars.ReplaceAllString(strings.ToLower(env.Name), "-"), "-")
	uid := strings.ToLower(strings.ReplaceAll(string(env.UID), "-", ""))
	if len(uid) > 8 {
		uid = uid[:8]
	}
	suffix := "-" + uid
	const prefix = "kp-"
	if max := 63 - len(prefix) - len(suffix); len(name) > max {
		name = strings.TrimRight(name[:max], "-")
	}
	return prefix + name + suffix
}

// SetupWithManager sets up the controller with the Manager.
func (r *EnvironmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Config = mgr.GetConfig()
	return ctrl.NewControllerManagedBy(mgr).
		For(&platformv1alpha1.Environment{}).
		Named("environment").
		Complete(r)
}
