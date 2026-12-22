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
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
	"github.com/hhhardik07/Sandbar/test/utils"
)

// The suite runs against the Kind cluster named by KIND_CLUSTER (default
// sandbar-test-e2e), created by `make setup-test-e2e` from hack/kind-config.yaml
// with Calico as the NetworkPolicy-enforcing CNI. It never mocks: it talks to
// the real API server with the controller deployed by `make deploy`.

const (
	managerNamespace = "sandbar-system"
	managerImage     = "example.com/sandbar:v0.0.1"
)

var (
	ctx    context.Context
	cancel context.CancelFunc
	k8s    client.Client
)

// TestE2E runs the e2e test suite.
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Sandbar e2e suite")
}

var _ = BeforeSuite(func() {
	ctx, cancel = context.WithCancel(context.Background())

	By("building the manager image")
	cmd := exec.Command("make", "docker-build", fmt.Sprintf("IMG=%s", managerImage))
	_, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Failed to build the manager image")

	By("loading the manager image into the Kind cluster")
	ExpectWithOffset(1, utils.LoadImageToKindClusterWithName(managerImage)).To(Succeed())

	cfg, err := config.GetConfig()
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "load kubeconfig")
	s := runtime.NewScheme()
	ExpectWithOffset(1, clientgoscheme.AddToScheme(s)).To(Succeed())
	ExpectWithOffset(1, platformv1alpha1.AddToScheme(s)).To(Succeed())
	k8s, err = client.New(cfg, client.Options{Scheme: s})
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "build client")

	By("installing the product with make deploy (CRDs, RBAC, manager, admission)")
	cmd = exec.Command("make", "deploy", fmt.Sprintf("IMG=%s", managerImage))
	_, err = utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred(), "Failed to deploy the product")

	waitControllerReady()
	owner = currentUsername()
	ExpectWithOffset(1, owner).NotTo(BeEmpty(), "could not determine the authenticated caller")
})

var _ = AfterSuite(func() {
	By("undeploying the product")
	cmd := exec.Command("make", "undeploy")
	_, _ = utils.Run(cmd)
	// make deploy rewrites the tracked manager image through kustomize edit;
	// restore it so a local run leaves the work tree clean.
	cmd = exec.Command("git", "checkout", "--", "config/manager/kustomization.yaml")
	_, _ = utils.Run(cmd)
	cancel()
})

func waitControllerReady() {
	Eventually(func(g Gomega) {
		cmd := exec.Command("kubectl", "get", "pod", "-l", "control-plane=controller-manager",
			"-n", managerNamespace, "-o", "go-template={{range .items}}{{if not .metadata.deletionTimestamp}}{{.status.phase}} {{end}}{{end}}")
		out, err := utils.Run(cmd)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(strings.TrimSpace(out)).To(Equal("Running"))
	}, 3*time.Minute, 2*time.Second).Should(Succeed())
	// Give the controller a moment to become leader and start reconciling.
	time.Sleep(5 * time.Second)
}

// currentUsername returns the authenticated caller's username from the
// kubeconfig this suite runs with.
func currentUsername() string {
	cmd := exec.Command("kubectl", "auth", "whoami", "-o", "jsonpath={.status.userInfo.username}")
	out, err := utils.Run(cmd)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
