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
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
)

func validEnvironment(name string) *platformv1alpha1.Environment {
	return &platformv1alpha1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: platformv1alpha1.EnvironmentSpec{
			Template: "sample-app-v1",
			Owner:    "hardik",
			TTL:      metav1.Duration{Duration: time.Hour},
		},
	}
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
			controllerReconciler := &EnvironmentReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			// TODO(user): Add more specific assertions depending on your controller's reconciliation logic.
			// Example: If you expect a certain status condition after reconciliation, verify it here.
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
