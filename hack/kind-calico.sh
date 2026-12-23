#!/usr/bin/env bash
# Creates a Kind cluster from hack/kind-config.yaml if it does not exist and
# installs Calico (v3.33.1) as the NetworkPolicy-enforcing CNI. Shared by the
# `kind-up` and `setup-test-e2e` Makefile targets.
set -eu

cluster=${1:?usage: kind-calico.sh <cluster-name>}
kind_bin=${KIND:-kind}
kubectl_bin=${KUBECTL:-kubectl}
root=$(cd "$(dirname "$0")/.." && pwd)

if "$kind_bin" get clusters | grep -qx "$cluster"; then
  echo "Kind cluster '$cluster' already exists."
else
  echo "Creating Kind cluster '$cluster'..."
  "$kind_bin" create cluster --name "$cluster" --config "$root/hack/kind-config.yaml"
fi

echo "Installing Calico (NetworkPolicy-enforcing CNI)..."
"$kubectl_bin" apply -f https://raw.githubusercontent.com/projectcalico/calico/v3.33.1/manifests/calico.yaml >/dev/null
"$kubectl_bin" -n kube-system rollout status ds/calico-node --timeout=5m >/dev/null
"$kubectl_bin" -n kube-system rollout status deploy/calico-kube-controllers --timeout=5m >/dev/null
"$kubectl_bin" wait --for=condition=Ready nodes --all --timeout=5m >/dev/null
echo "Kind cluster '$cluster' is ready."
