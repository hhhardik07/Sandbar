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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
)

func validEnvironment(name string) *platformv1alpha1.Environment {
	return &platformv1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: platformv1alpha1.EnvironmentSpec{
			Template: "sample-app-v1",
			Owner:    "admin", // the identity envtest's client authenticates as
			TTL:      metav1.Duration{Duration: time.Hour},
		},
	}
}

func reconcileEnv(ctx context.Context, name string, now ...time.Time) error {
	r := &EnvironmentReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), Config: cfg}
	if len(now) > 0 {
		n := now[0]
		r.Now = func() time.Time { return n }
	}
	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: name}})
	return err
}

// finalizeNamespace drives the envtest namespace to fully deleted: envtest runs
// no namespace controller, so clearing spec.finalizers via the finalize
// subresource stands in for the cascade.
func finalizeNamespace(ctx context.Context, name string) {
	cs, err := kubernetes.NewForConfig(cfg)
	Expect(err).NotTo(HaveOccurred())
	ns := &corev1.Namespace{}
	err = k8sClient.Get(ctx, client.ObjectKey{Name: name}, ns)
	if client.IgnoreNotFound(err) != nil {
		Expect(err).NotTo(HaveOccurred())
	}
	if err != nil {
		return
	}
	ns.Spec.Finalizers = nil
	_, err = cs.CoreV1().Namespaces().Finalize(ctx, ns, metav1.UpdateOptions{})
	Expect(err).NotTo(HaveOccurred())
	// The finalize call turns the namespace Terminating; delete to complete it.
	_ = k8sClient.Delete(ctx, ns)
	Expect(client.IgnoreNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: name}, ns))).To(Succeed())
}

var _ = Describe("Environment Controller", func() {
	Context("When reconciling a resource", func() {
		const (
			resourceName = "test-resource"
		)

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name: resourceName,
		}
		environment := &platformv1alpha1.Environment{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind Environment")
			err := k8sClient.Get(ctx, typeNamespacedName, environment)
			if err != nil && errors.IsNotFound(err) {
				Expect(k8sClient.Create(ctx, validEnvironment(resourceName))).To(Succeed())
			}
		})

		AfterEach(func() {
			resource := &platformv1alpha1.Environment{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			if errors.IsNotFound(err) {
				return // creation failed earlier; the real failure is reported by that spec
			}
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance Environment")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
		It("should successfully reconcile the resource", func() {
			By("Reconciling the created resource")
			Expect(reconcileEnv(ctx, resourceName)).To(Succeed())
		})
	})

	Context("Namespace lifecycle", func() {
		ctx := context.Background()

		It("creates exactly one marked namespace and records it in status", func() {
			env := validEnvironment("lifecycle-create")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, env)
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
			})

			// First pass adds the finalizer, the next ones provision.
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed()) // idempotent

			want := NamespaceName(env)
			ns := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: want}, ns)).To(Succeed())
			Expect(ns.Labels).To(HaveKeyWithValue(MarkerManaged, "true"))
			Expect(ns.Labels).To(HaveKeyWithValue(MarkerEnvironmentUID, string(env.UID)))
			Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/enforce", "baseline"))

			// Guardrails exist inside the namespace.
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: want, Name: "sandbox-quota"}, &corev1.ResourceQuota{})).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: want, Name: "sandbox-limits"}, &corev1.LimitRange{})).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: want, Name: "default-deny-ingress"}, &networkingv1.NetworkPolicy{})).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: want, Name: "app"}, &corev1.ServiceAccount{})).To(Succeed())

			// The template was applied under the environment's ServiceAccount.
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: want, Name: sampleApp}, &appsv1.Deployment{})).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: want, Name: sampleApp}, &corev1.Service{})).To(Succeed())

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.NamespaceName).To(Equal(want))
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseConfiguring))
			Expect(meta.IsStatusConditionTrue(got.Status.Conditions, "GuardrailsReady")).To(BeTrue())

			list := &corev1.NamespaceList{}
			Expect(k8sClient.List(ctx, list, client.MatchingLabels{MarkerEnvironmentUID: string(env.UID)})).To(Succeed())
			Expect(list.Items).To(HaveLen(1))
		})

		It("refuses to adopt an existing unmarked namespace", func() {
			env := validEnvironment("lifecycle-adopt")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			pre := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}}
			Expect(k8sClient.Create(ctx, pre)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, env)
				_ = k8sClient.Delete(ctx, pre)
			})

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(MatchError(ContainSubstring("not owned")))

			got := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: NamespaceName(env)}, got)).To(Succeed())
			Expect(got.Labels).NotTo(HaveKey(MarkerManaged))
		})

		It("requests namespace deletion and holds the finalizer while the namespace exists", func() {
			env := validEnvironment("lifecycle-delete")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			want := NamespaceName(env)
			Expect(k8sClient.Delete(ctx, env)).To(Succeed())

			// The reconcile requests namespace deletion...
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			ns := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: want}, ns)).To(Succeed())
			Expect(ns.DeletionTimestamp).NotTo(BeNil())

			// ...and keeps the Environment finalizer while the namespace still exists.
			// (envtest runs no namespace controller, so the namespace stays Terminating.)
			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Finalizers).To(ContainElement(CleanupFinalizer))
		})

		It("surfaces a stuck namespace instead of looping silently", func() {
			env := validEnvironment("lifecycle-stuck")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			want := NamespaceName(env)
			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed()) // namespace deletion requested

			// The namespace stays Terminating (envtest has no namespace controller).
			// Time passes: the next reconcile must say so instead of waiting quietly.
			later := time.Now().Add(cleanupBlockedAfter + time.Minute)
			Expect(reconcileEnv(ctx, env.Name, later)).To(Succeed())

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(meta.IsStatusConditionTrue(got.Status.Conditions, "CleanupBlocked")).To(BeTrue())
			Expect(got.Finalizers).To(ContainElement(CleanupFinalizer))
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: want}, &corev1.Namespace{})).To(Succeed())

			// Leave a clean slate for the next spec.
			ns := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: want}, ns)).To(Succeed())
			ns.Finalizers = nil
			Expect(k8sClient.Update(ctx, ns)).To(Succeed())
		})

		It("releases the finalizer when there is no namespace to delete", func() {
			env := validEnvironment("lifecycle-no-namespace")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed()) // finalizer only, no namespace yet

			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			Expect(errors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, &platformv1alpha1.Environment{}))).To(BeTrue())
		})

		It("rejects a template that is not in the approved catalog", func() {
			env := validEnvironment("lifecycle-bad-template")
			env.Spec.Template = "nope-v1"
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, env) })

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed()) // adds the finalizer first
			Expect(reconcileEnv(ctx, env.Name)).To(MatchError(ContainSubstring("approved catalog")))
		})

		It("refuses to delete a namespace whose ownership markers were changed", func() {
			env := validEnvironment("lifecycle-tamper")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			ns := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: NamespaceName(env)}, ns)).To(Succeed())
			ns.Labels[MarkerEnvironmentUID] = "someone-elses-uid"
			Expect(k8sClient.Update(ctx, ns)).To(Succeed())

			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(MatchError(ContainSubstring("not owned")))

			// Neither object was removed.
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: NamespaceName(env)}, &corev1.Namespace{})).To(Succeed())
			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Finalizers).To(ContainElement(CleanupFinalizer))
		})

		It("still cleans up the marked namespace when status was never written", func() {
			env := validEnvironment("lifecycle-orphan")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			want := NamespaceName(env)
			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			got.Status.NamespaceName = ""
			Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			ns := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: want}, ns)).To(Succeed())
			Expect(ns.DeletionTimestamp).NotTo(BeNil()) // deletion requested despite empty status
		})

		It("advances to Verifying only when the workload is available", func() {
			env := validEnvironment("lifecycle-ready")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, env)
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
			})
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseConfiguring))

			dep := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: NamespaceName(env), Name: sampleApp}, dep)).To(Succeed())
			dep.Status.Replicas = 1
			dep.Status.ReadyReplicas = 1
			dep.Status.AvailableReplicas = 1
			Expect(k8sClient.Status().Update(ctx, dep)).To(Succeed())

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseVerifying))
		})

		It("enters Expiring at the TTL and requests deletion after the grace period", func() {
			env := validEnvironment("lifecycle-ttl")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.ExpiresAt).NotTo(BeNil())
			exp := got.Status.ExpiresAt.Time

			// Past the TTL, within the grace period: Expiring, still alive.
			Expect(reconcileEnv(ctx, env.Name, exp.Add(time.Minute))).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseExpiring))
			Expect(got.DeletionTimestamp).To(BeNil())

			// Past TTL + grace: deletion is requested (the guarded cleanup takes over).
			Expect(reconcileEnv(ctx, env.Name, exp.Add(ExpiryGracePeriod+time.Minute))).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.DeletionTimestamp).NotTo(BeNil())
		})

		It("marks Drifted when a field it owns is changed", func() {
			env := validEnvironment("lifecycle-drift")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, env)
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
			})
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			// Pretend the environment reached Ready (the probe needs a real CNI).
			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			got.Status.Phase = platformv1alpha1.PhaseReady
			Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

			// Someone edits a field the template applier owns.
			dep := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: NamespaceName(env), Name: sampleApp}, dep)).To(Succeed())
			dep.Spec.Template.Spec.Containers[0].Image = "nginx:1.27-alpine"
			Expect(k8sClient.Update(ctx, dep)).To(Succeed())

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseDrifted))
			Expect(meta.IsStatusConditionTrue(got.Status.Conditions, "Drifted")).To(BeTrue())
		})

		It("does not report drift when an HPA scales the workload", func() {
			env := validEnvironment("lifecycle-hpa")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, env)
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
			})
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			ns := NamespaceName(env)
			// An HPA owns replicas now, and it scaled the Deployment up.
			hpa := &autoscalingv2.HorizontalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{Name: "sample-hpa", Namespace: ns},
				Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
					ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: sampleApp},
					MinReplicas:    ptr.To[int32](1),
					MaxReplicas:    5,
				},
			}
			Expect(k8sClient.Create(ctx, hpa)).To(Succeed())

			dep := &appsv1.Deployment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: sampleApp}, dep)).To(Succeed())
			dep.Spec.Replicas = ptr.To[int32](3)
			Expect(k8sClient.Update(ctx, dep)).To(Succeed())

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			got.Status.Phase = platformv1alpha1.PhaseReady
			Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseReady))
			Expect(meta.IsStatusConditionFalse(got.Status.Conditions, "Drifted")).To(BeTrue())
		})

		It("derives a different namespace for a recreated Environment with the same name", func() {
			first := validEnvironment("lifecycle-recreate")
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			firstNS := NamespaceName(first)
			Expect(k8sClient.Delete(ctx, first)).To(Succeed())

			second := validEnvironment("lifecycle-recreate")
			Expect(k8sClient.Create(ctx, second)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, second) })
			Expect(NamespaceName(second)).NotTo(Equal(firstNS))
		})

		It("retains an AuditRecord after the Environment is gone", func() {
			env := validEnvironment("lifecycle-audit")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
				// The retained record outlives the Environment on purpose; remove it
				// so the next spec starts clean.
				var list platformv1alpha1.AuditRecordList
				_ = k8sClient.List(ctx, &list, client.MatchingLabels{MarkerEnvironmentUID: string(env.UID)})
				for i := range list.Items {
					_ = k8sClient.Delete(ctx, &list.Items[i])
				}
			})

			// Provision, then simulate the namespace disappearing (envtest has no
			// namespace controller to finish the cascade).
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, &platformv1alpha1.Environment{})).To(Succeed())

			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed()) // requests namespace deletion
			finalizeNamespace(ctx, NamespaceName(env))

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			// The Environment is gone, the record remains.
			Expect(errors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, &platformv1alpha1.Environment{}))).To(BeTrue())
			var list platformv1alpha1.AuditRecordList
			Expect(k8sClient.List(ctx, &list, client.MatchingLabels{MarkerEnvironmentUID: string(env.UID)})).To(Succeed())
			Expect(list.Items).To(HaveLen(1))
			rec := list.Items[0]
			Expect(rec.Spec.EnvironmentName).To(Equal(env.Name))
			Expect(rec.Spec.Owner).To(Equal(env.Spec.Owner))
			Expect(rec.Spec.Template).To(Equal(env.Spec.Template))
			Expect(rec.Spec.Outcome).To(Equal(platformv1alpha1.AuditOutcomeCleanedUp))
			Expect(rec.Spec.CleanupReason).To(Equal(platformv1alpha1.CleanupReasonDeletedByUser))
			Expect(rec.Spec.NamespaceName).To(Equal(NamespaceName(env)))
			Expect(rec.Spec.Actions).NotTo(BeEmpty())

			// The record is immutable: the API server rejects an update.
			rec.Spec.Outcome = "Edited"
			Expect(k8sClient.Update(ctx, &rec)).NotTo(Succeed())
		})

		It("writes TTLExpired as the cleanup reason on expiry, and no record before cleanup", func() {
			env := validEnvironment("lifecycle-audit-ttl")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
				var list platformv1alpha1.AuditRecordList
				_ = k8sClient.List(ctx, &list, client.MatchingLabels{MarkerEnvironmentUID: string(env.UID)})
				for i := range list.Items {
					_ = k8sClient.Delete(ctx, &list.Items[i])
				}
			})
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			exp := got.Status.ExpiresAt.Time

			// Expire: phase Expiring, then the delete request lands.
			Expect(reconcileEnv(ctx, env.Name, exp.Add(time.Minute))).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name, exp.Add(ExpiryGracePeriod+time.Minute))).To(Succeed())

			// The namespace still exists (envtest has no namespace controller), so
			// cleanup must NOT have written a success record yet.
			var list platformv1alpha1.AuditRecordList
			Expect(k8sClient.List(ctx, &list, client.MatchingLabels{MarkerEnvironmentUID: string(env.UID)})).To(Succeed())
			Expect(list.Items).To(BeEmpty())

			// Reconcile the deletion: phase Cleaning, namespace delete requested.
			Expect(reconcileEnv(ctx, env.Name, exp.Add(ExpiryGracePeriod+2*time.Minute))).To(Succeed())

			// Now remove the namespace and let cleanup finish.
			finalizeNamespace(ctx, NamespaceName(env))

			Expect(reconcileEnv(ctx, env.Name, exp.Add(ExpiryGracePeriod+3*time.Minute))).To(Succeed())
			Expect(k8sClient.List(ctx, &list, client.MatchingLabels{MarkerEnvironmentUID: string(env.UID)})).To(Succeed())
			Expect(list.Items).To(HaveLen(1))
			Expect(list.Items[0].Spec.CleanupReason).To(Equal(platformv1alpha1.CleanupReasonTTLExpired))
		})

		It("surfaces a reconcile error as Degraded and phase Failed", func() {
			env := validEnvironment("lifecycle-degraded")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, env) })
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			// An unapproved template makes applyTemplate fail, which must show up
			// in status rather than only in the controller log.
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, env)).To(Succeed())
			env.Spec.Template = "nope-v1"
			Expect(k8sClient.Update(ctx, env)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(MatchError(ContainSubstring("approved catalog")))

			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseFailed))
			Expect(meta.IsStatusConditionTrue(got.Status.Conditions, "Degraded")).To(BeTrue())
			cond := meta.FindStatusCondition(got.Status.Conditions, "Degraded")
			Expect(cond.Message).To(ContainSubstring("approved catalog"))
		})

		It("keeps a failed probe instead of recreating it every requeue", func() {
			env := validEnvironment("lifecycle-probe")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, env)
				_ = k8sClient.Delete(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: NamespaceName(env)}})
			})
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())

			// Put the environment in Verifying, and fake a failed probe pod.
			got := &platformv1alpha1.Environment{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			got.Status.Phase = platformv1alpha1.PhaseVerifying
			Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

			probe := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      probeName(env),
					Namespace: NamespaceName(env),
					Labels:    map[string]string{MarkerEnvironmentUID: string(env.UID)},
				},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever,
					Containers:    []corev1.Container{{Name: "probe", Image: "busybox:1.36"}},
				},
			}
			Expect(k8sClient.Create(ctx, probe)).To(Succeed())
			probe.Status.Phase = corev1.PodFailed
			probe.Status.Message = "boom"
			Expect(k8sClient.Status().Update(ctx, probe)).To(Succeed())

			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			Expect(reconcileEnv(ctx, env.Name)).To(Succeed())
			// The failed probe pod is still there: no recreate loop, and the
			// condition reports the failure.
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: probeName(env), Namespace: NamespaceName(env)}, &corev1.Pod{})).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Name: env.Name}, got)).To(Succeed())
			Expect(meta.IsStatusConditionFalse(got.Status.Conditions, "Isolated")).To(BeTrue())
		})
	})

	Context("API validation", func() {
		ctx := context.Background()

		It("accepts a valid environment", func() {
			env := validEnvironment("valid-env")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
		})

		It("rejects a missing owner", func() {
			env := validEnvironment("no-owner")
			env.Spec.Owner = ""
			err := k8sClient.Create(ctx, env)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("owner"))
		})

		It("rejects a missing template", func() {
			env := validEnvironment("no-template")
			env.Spec.Template = ""
			Expect(k8sClient.Create(ctx, env)).NotTo(Succeed())
		})

		It("rejects a ttl above the maximum", func() {
			env := validEnvironment("ttl-too-long")
			env.Spec.TTL = metav1.Duration{Duration: 25 * time.Hour}
			err := k8sClient.Create(ctx, env)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ttl"))
		})

		It("rejects a ttl below the minimum", func() {
			env := validEnvironment("ttl-too-short")
			env.Spec.TTL = metav1.Duration{Duration: 30 * time.Second}
			Expect(k8sClient.Create(ctx, env)).NotTo(Succeed())
		})

		It("denies an Environment whose owner is not the caller", func() {
			env := validEnvironment("owner-mismatch")
			env.Spec.Owner = "someone-else"
			err := k8sClient.Create(ctx, env)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("spec.owner must match the authenticated caller"))
		})

		It("rejects changing the owner", func() {
			env := validEnvironment("immutable-owner")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())
			env.Spec.Owner = "someone-else"
			err := k8sClient.Update(ctx, env)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("immutable"))
			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
		})

		It("writes status through the status subresource and rejects an invalid phase", func() {
			env := validEnvironment("status-env")
			Expect(k8sClient.Create(ctx, env)).To(Succeed())

			env.Status.Phase = platformv1alpha1.PhaseReady
			Expect(k8sClient.Status().Update(ctx, env)).To(Succeed())

			env.Status.Phase = "Bogus"
			Expect(k8sClient.Status().Update(ctx, env)).NotTo(Succeed())

			Expect(k8sClient.Delete(ctx, env)).To(Succeed())
		})
	})
})
