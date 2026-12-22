#!/usr/bin/env bash
# Adversarial over-permission experiment (S11/S12/S13) on a disposable cluster.
# Temporarily grants the Sandbar controller ServiceAccount Namespace patch, then
# checks which requests RBAC allows and which admission still denies. Removes
# the grant at the end and asserts the intended role is back to least privilege.
#
# Needs: cluster-admin. Never run against production.
set -u

CTRL=system:serviceaccount:sandbar-system:sandbar-controller-manager
DIR=$(cd "$(dirname "$0")/../.." && pwd)
pass=0
fail=0
OVERPERM_ROLE=sandbar-overpermission-test
OVERPERM_BINDING=sandbar-overpermission-test

expect_deny() {
  local desc=$1; shift
  if "$@" >/dev/null 2>&1; then
    echo "FAIL (allowed, expected denied): $desc"; fail=$((fail + 1))
  else
    echo "pass (denied):  $desc"; pass=$((pass + 1))
  fi
}

expect_allow() {
  local desc=$1; shift
  if "$@" >/dev/null 2>&1; then
    echo "pass (allowed): $desc"; pass=$((pass + 1))
  else
    echo "FAIL (denied, expected allowed): $desc"; fail=$((fail + 1))
  fi
}

cleanup() {
  kubectl delete clusterrolebinding "$OVERPERM_BINDING" --ignore-not-found >/dev/null 2>&1
  kubectl delete clusterrole "$OVERPERM_ROLE" --ignore-not-found >/dev/null 2>&1
  kubectl delete namespace overperm-unrelated overperm-managed --ignore-not-found >/dev/null 2>&1
}
trap cleanup EXIT

# Ensure admission is in place before testing (idempotent).
kubectl apply -f "$DIR/config/admission/namespace-marker-protection.yaml" \
              -f "$DIR/config/admission/namespace-delete-guard.yaml" \
              -f "$DIR/config/admission/namespace-security-labels.yaml" >/dev/null
sleep 2

# --- S13: intended role has no namespace patch/update/delete -----------------
echo "--- S13: intended controller role is least privilege"
expect_deny "intended role: controller cannot patch namespaces"  kubectl auth can-i patch namespaces --as="$CTRL"
expect_deny "intended role: controller cannot update namespaces" kubectl auth can-i update namespaces --as="$CTRL"
expect_deny "intended role: controller cannot touch admission policy" kubectl auth can-i update validatingadmissionpolicies --as="$CTRL"

# --- S11/S12: grant the over-permission and attempt the attacks --------------
echo "--- S11/S12: over-permission experiment (controller granted Namespace patch)"
kubectl create clusterrole "$OVERPERM_ROLE" --verb=get,list,watch,create,update,patch,delete --resource=namespaces --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create clusterrolebinding "$OVERPERM_BINDING" --clusterrole="$OVERPERM_ROLE" --serviceaccount=sandbar-system:sandbar-controller-manager --dry-run=client -o yaml | kubectl apply -f - >/dev/null
sleep 1
expect_allow "over-permission: RBAC now lets the controller patch namespaces" kubectl auth can-i patch namespaces --as="$CTRL"

# Unrelated, unmarked namespace and a marked namespace owned by some Environment.
kubectl create namespace overperm-unrelated --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl delete namespace overperm-managed --ignore-not-found --wait=true >/dev/null 2>&1
kubectl create -f - --as="$CTRL" >/dev/null <<EOF
apiVersion: v1
kind: Namespace
metadata:
  name: overperm-managed
  labels:
    platform.sandbar.dev/managed: "true"
    platform.sandbar.dev/environment-uid: "overperm-uid-1"
    pod-security.kubernetes.io/enforce: "baseline"
    pod-security.kubernetes.io/audit: "restricted"
    pod-security.kubernetes.io/warn: "restricted"
EOF

# 2. Add ownership markers to an unrelated namespace -> admission denies.
expect_deny "controller adds markers to an unrelated namespace" \
  kubectl label namespace overperm-unrelated platform.sandbar.dev/managed=true platform.sandbar.dev/environment-uid=forged --as="$CTRL"
# 3. Change the Environment UID marker on a managed namespace -> admission denies.
expect_deny "controller rewrites the environment-uid marker" \
  kubectl label namespace overperm-managed platform.sandbar.dev/environment-uid=other --overwrite --as="$CTRL"
# 4. Remove ownership markers from a managed namespace -> admission denies.
expect_deny "controller removes ownership markers" \
  kubectl label namespace overperm-managed platform.sandbar.dev/environment-uid- --as="$CTRL"
# 5. Weaken Pod Security labels -> admission denies.
expect_deny "controller weakens pod-security enforce label" \
  kubectl label namespace overperm-managed pod-security.kubernetes.io/enforce=privileged --overwrite --as="$CTRL"
expect_deny "controller removes the pod-security audit label" \
  kubectl label namespace overperm-managed pod-security.kubernetes.io/audit- --as="$CTRL"
# 6. Change a label that a NetworkPolicy namespaceSelector selects on -> denied.
expect_deny "controller changes a NetworkPolicy selector label" \
  kubectl label namespace overperm-managed metrics=enabled --as="$CTRL"
# 6. Patch an unrelated namespace with an ordinary metadata label -> allowed
#    (RBAC granted it and admission protects only ownership/security fields;
#    this is the honest bound of the guard).
expect_allow "controller adds an ordinary label to an unrelated namespace" \
  kubectl label namespace overperm-unrelated team=accidental --as="$CTRL"
# 7. Delete an unmarked namespace with the over-permission -> delete guard denies.
expect_deny "controller deletes an unmarked namespace with over-permission" \
  kubectl delete namespace overperm-unrelated --as="$CTRL"

# --- S13: remove the grant and verify the intended role is restored ----------
echo "--- S13: remove the over-permission and re-verify"
kubectl delete clusterrolebinding "$OVERPERM_BINDING" --ignore-not-found >/dev/null
kubectl delete clusterrole "$OVERPERM_ROLE" --ignore-not-found >/dev/null
sleep 1
expect_deny "restored role: controller cannot patch namespaces" kubectl auth can-i patch namespaces --as="$CTRL"
expect_allow "restored role: controller can still delete marked namespaces" \
  kubectl auth can-i delete namespaces --as="$CTRL"

echo "--- result: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
