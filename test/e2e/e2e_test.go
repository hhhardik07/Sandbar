//go:build e2e
// +build e2e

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

package e2e

import (
	"fmt"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
	"github.com/hhhardik07/Sandbar/internal/controller"
	"github.com/hhhardik07/Sandbar/test/utils"
)

// owner is filled in BeforeSuite from the authenticated caller.
var owner string

func kubectlApply(manifest string) (string, error) {
	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(manifest)
	return utils.Run(cmd)
}

func environmentManifest(name, owner, ttl string) string {
	return fmt.Sprintf(`apiVersion: platform.sandbar.dev/v1alpha1
kind: Environment
metadata:
  name: %s
spec:
  template: sample-app-v1
  owner: %s
  ttl: %s
`, name, owner, ttl)
}

func getEnvironment(name string) (*platformv1alpha1.Environment, error) {
	env := &platformv1alpha1.Environment{}
	err := k8s.Get(ctx, client.ObjectKey{Name: name}, env)
	return env, err
}

// waitReady waits for the Environment to reach the Ready phase.
func waitReady(name string) *platformv1alpha1.Environment {
	var env *platformv1alpha1.Environment
	Eventually(func(g Gomega) {
		var err error
		env, err = getEnvironment(name)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(env.Status.Phase).To(Equal(platformv1alpha1.PhaseReady))
	}, 3*time.Minute, 2*time.Second).Should(Succeed())
	return env
}

// deleteEnvironment removes an Environment, waits for its namespace to be
// deleted, and removes its retained audit record so tests leave no trace.
func deleteEnvironment(name string) {
	cmd := exec.Command("kubectl", "delete", "environment", name, "--ignore-not-found", "--wait=false")
	_, _ = utils.Run(cmd)
	Eventually(func(g Gomega) {
		_, err := getEnvironment(name)
		g.Expect(err).To(HaveOccurred(), "Environment still exists")
	}, 2*time.Minute, 2*time.Second).Should(Succeed())

	cmd = exec.Command("sh", "-c",
		fmt.Sprintf("kubectl get auditrecords.platform.sandbar.dev -o json | jq -r '.items[] | select(.spec.environmentName==%q) | .metadata.name' | xargs -r -n1 kubectl delete auditrecord.platform.sandbar.dev --ignore-not-found", name))
	_, _ = utils.Run(cmd)
}

var _ = Describe("Environment lifecycle", Ordered, func() {
	It("reaches Ready with verified isolation and a marked namespace", func() {
		name := "e2e-ready"
		_, err := kubectlApply(environmentManifest(name, owner, "10m"))
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { deleteEnvironment(name) })

		env := waitReady(name)
		nsName := env.Status.NamespaceName
		Expect(nsName).To(Equal(controller.NamespaceName(env)))
		Expect(meta.IsStatusConditionTrue(env.Status.Conditions, "Isolated")).To(BeTrue())

		ns := &corev1.Namespace{}
		Expect(k8s.Get(ctx, client.ObjectKey{Name: nsName}, ns)).To(Succeed())
		Expect(ns.Labels).To(HaveKeyWithValue(controller.MarkerManaged, controller.MarkerManagedValue))
		Expect(ns.Labels).To(HaveKeyWithValue(controller.MarkerEnvironmentUID, string(env.UID)))
		Expect(ns.Labels).To(HaveKeyWithValue("pod-security.kubernetes.io/enforce", "baseline"))
	})

	It("deletes the namespace and retains an AuditRecord that explain reads", func() {
		name := "e2e-audit"
		_, err := kubectlApply(environmentManifest(name, owner, "10m"))
		Expect(err).NotTo(HaveOccurred())

		env := waitReady(name)
		nsName := env.Status.NamespaceName
		uid := env.UID

		cmd := exec.Command("kubectl", "delete", "environment", name, "--wait=false")
		_, err = utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred())

		Eventually(func(g Gomega) {
			_, err := getEnvironment(name)
			g.Expect(err).To(HaveOccurred())
		}, 2*time.Minute, 2*time.Second).Should(Succeed())
		Expect(k8s.Get(ctx, client.ObjectKey{Name: nsName}, &corev1.Namespace{})).To(HaveOccurred())

		rec := &platformv1alpha1.AuditRecord{}
		Expect(k8s.Get(ctx, client.ObjectKey{Name: "env-" + string(uid)}, rec)).To(Succeed())
		Expect(rec.Spec.EnvironmentName).To(Equal(name))
		Expect(rec.Spec.Outcome).To(Equal(platformv1alpha1.AuditOutcomeCleanedUp))
		Expect(rec.Spec.CleanupReason).To(Equal(platformv1alpha1.CleanupReasonDeletedByUser))

		// explain reads the retained record after the Environment is gone.
		cmd = exec.Command("go", "run", "./cmd/kubectl-sandbar", "explain", name)
		out, err := utils.Run(cmd)
		Expect(err).NotTo(HaveOccurred())
		Expect(out).To(ContainSubstring("AUDIT RECORD"))
		Expect(out).To(ContainSubstring("DeletedByUser"))

		cmd = exec.Command("kubectl", "delete", "auditrecords.platform.sandbar.dev", rec.Name, "--ignore-not-found")
		_, _ = utils.Run(cmd)
	})

	It("refuses an owner that is not the caller", func() {
		_, err := kubectlApply(environmentManifest("e2e-wrong-owner", "someone-else", "10m"))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("spec.owner must match the authenticated caller"))
	})

	It("refuses a TTL over the policy limit", func() {
		_, err := kubectlApply(environmentManifest("e2e-too-long", owner, "48h"))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("ttl must be at most 24h"))
	})
})
