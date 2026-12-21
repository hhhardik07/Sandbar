#!/usr/bin/env bash
# Verifies the namespace admission guards on a real cluster (needs cluster-admin).
# Applies the product policies, runs the allow/deny matrix, cleans up, and
# exits non-zero if any expectation fails.
set -u

CTRL=system:serviceaccount:sandbar-system:sandbar-controller-manager
USER=system:serviceaccount:sandbar-system:guard-test-user
DIR=$(cd "$(dirname "$0")/../.." && pwd)
pass=0
fail=0

expect_deny() {
  local desc=$1
  shift
  if "$@" >/dev/null 2>&1; then
    echo "FAIL (allowed, expected denied): $desc"
    fail=$((fail + 1))
  else
    echo "pass (denied):  $desc"
    pass=$((pass + 1))
  fi
}

expect_allow() {
  local desc=$1
  shift
  if "$@" >/dev/null 2>&1; then
    echo "pass (allowed): $desc"
    pass=$((pass + 1))
  else
    echo "FAIL (denied, expected allowed): $desc"
    fail=$((fail + 1))
  fi
}

# Remember what existed before we touch anything, so cleanup never removes a
# real installation (policies, the controller ServiceAccount or its namespace).
preexisting=""
for p in sandbar-protect-markers-create sandbar-protect-markers-update sandbar-namespace-delete-guard; do
  kubectl get validatingadmissionpolicy "$p" >/dev/null 2>&1 && preexisting="$preexisting $p"
done
had_system_ns=""
kubectl get namespace sandbar-system >/dev/null 2>&1 && had_system_ns=1
had_ctrl_sa=""
kubectl -n sandbar-system get serviceaccount sandbar-controller-manager >/dev/null 2>&1 && had_ctrl_sa=1

kubectl apply -f "$DIR/config/admission/namespace-marker-protection.yaml" -f "$DIR/config/admission/namespace-delete-guard.yaml" >/dev/null
# Admission policy changes can take a moment to become effective.
sleep 2
kubectl delete namespace guard-unmarked guard-marked --ignore-not-found --wait=true >/dev/null 2>&1

kubectl create namespace sandbar-system --dry-run=client -o yaml | kubectl apply -f - >/dev/null
for sa in sandbar-controller-manager guard-test-user; do
  kubectl -n sandbar-system create sa "$sa" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
done
kubectl create clusterrole guard-test-controller --verb=get,list,watch,create,delete --resource=namespaces --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create clusterrolebinding guard-test-controller --clusterrole=guard-test-controller --serviceaccount=sandbar-system:sandbar-controller-manager --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create clusterrole guard-test-user --verb=get,list,watch,update,patch --resource=namespaces --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create clusterrolebinding guard-test-user --clusterrole=guard-test-user --serviceaccount=sandbar-system:guard-test-user --dry-run=client -o yaml | kubectl apply -f - >/dev/null

kubectl create namespace guard-unmarked --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create -f - --as="$CTRL" <<EOF >/dev/null
apiVersion: v1
kind: Namespace
metadata:
  name: guard-marked
  labels:
    platform.sandbar.dev/managed: "true"
    platform.sandbar.dev/environment-uid: "verify-uid-123"
EOF

echo "--- matrix:"
expect_deny  "ordinary identity adds ownership markers"   kubectl label namespace guard-unmarked platform.sandbar.dev/managed=true --as="$USER"
expect_deny  "ordinary identity removes ownership markers" kubectl label namespace guard-marked platform.sandbar.dev/managed- --as="$USER"
expect_deny  "controller deletes an unmarked namespace"    kubectl delete namespace guard-unmarked --as="$CTRL"
expect_allow "controller deletes its marked namespace"     kubectl delete namespace guard-marked --wait=false --as="$CTRL"
expect_deny  "controller has no namespace patch (RBAC)"    kubectl auth can-i patch namespaces --as="$CTRL"
expect_deny  "controller has no namespace update (RBAC)"   kubectl auth can-i update namespaces --as="$CTRL"

echo "--- cleanup:"
kubectl delete namespace guard-unmarked --ignore-not-found >/dev/null
kubectl delete clusterrolebinding guard-test-controller guard-test-user --ignore-not-found >/dev/null
kubectl delete clusterrole guard-test-controller guard-test-user --ignore-not-found >/dev/null
kubectl -n sandbar-system delete sa guard-test-user --ignore-not-found >/dev/null
if [ -z "$had_ctrl_sa" ]; then
  kubectl -n sandbar-system delete sa sandbar-controller-manager --ignore-not-found >/dev/null
fi
if [ -z "$had_system_ns" ]; then
  kubectl delete namespace sandbar-system --ignore-not-found >/dev/null 2>&1
fi
for p in sandbar-protect-markers-create sandbar-protect-markers-update sandbar-namespace-delete-guard; do
  case " $preexisting " in *" $p "*) continue ;; esac # it was there before us: keep it
  kubectl delete validatingadmissionpolicybinding "$p" --ignore-not-found >/dev/null
  kubectl delete validatingadmissionpolicy "$p" --ignore-not-found >/dev/null
done

echo "--- result: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
