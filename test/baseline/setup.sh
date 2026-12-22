#!/usr/bin/env bash
# Fair baseline setup: the same building blocks a competent operator would use
# without Sandbar - Kyverno DeletingPolicy for TTL cleanup, plus a namespace
# template with ResourceQuota, LimitRange and a default-deny NetworkPolicy.
# Needs: cluster-admin, Kyverno 1.20 installed, an enforcing CNI.
set -u

DIR=$(cd "$(dirname "$0")/../.." && pwd)
NS=baseline-app
pass=0
fail=0

check() {
  if [ "$2" = "$3" ]; then echo "pass: $1"; pass=$((pass + 1)); else echo "FAIL: $1 (want '$2', got '$3')"; fail=$((fail + 1)); fi
}

kubectl apply -f - >/dev/null <<'EOF'
apiVersion: v1
kind: Namespace
metadata:
  name: baseline-app
  labels:
    baseline.io/managed: "true"
EOF
# Guardrails a baseline would put in a provisioned namespace (same as Sandbar's).
kubectl -n "$NS" apply -f - >/dev/null <<'EOF'
apiVersion: v1
kind: ResourceQuota
metadata: {name: quota}
spec:
  hard:
    pods: "20"
    requests.cpu: "2"
    requests.memory: 2Gi
    limits.cpu: "4"
    limits.memory: 4Gi
---
apiVersion: v1
kind: LimitRange
metadata: {name: limits}
spec:
  limits:
  - type: Container
    default: {cpu: 500m, memory: 512Mi}
    defaultRequest: {cpu: 100m, memory: 128Mi}
    max: {cpu: "1", memory: 1Gi}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: default-deny-ingress}
spec:
  podSelector: {}
  policyTypes: [Ingress]
EOF

# Kyverno DeletingPolicy: TTL via annotation, the same thing Kubernetes-native
# tooling offers for temporary namespaces.
cat > /tmp/baseline-deleting-policy.yaml <<'EOF'
apiVersion: policies.kyverno.io/v1
kind: DeletingPolicy
metadata:
  name: baseline-ttl
spec:
  schedule: "* * * * *"
  matchConstraints:
    resourceRules:
      - apiGroups: [""]
        apiVersions: ["v1"]
        operations: ["DELETE"]
        resources: ["namespaces"]
  conditions:
    - name: expired
      expression: "has(object.metadata.annotations) && 'baseline.io/expires-at' in object.metadata.annotations && time.now() > timestamp(object.metadata.annotations['baseline.io/expires-at'])"
EOF
kubectl apply -f /tmp/baseline-deleting-policy.yaml >/dev/null
# The Kyverno cleanup controller needs namespace delete (it is not granted by default).
kubectl create clusterrole kyverno-ns-delete --verb=get,list,watch,delete --resource=namespaces --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl create clusterrolebinding kyverno-ns-delete --clusterrole=kyverno-ns-delete --serviceaccount=kyverno:kyverno-cleanup-controller --dry-run=client -o yaml | kubectl apply -f - >/dev/null
sleep 2

# S1: TTL expiry through the DeletingPolicy (annotation in the past).
EXP=$(date -u -d '-1 minute' +%Y-%m-%dT%H:%M:%SZ)
kubectl create namespace baseline-expired --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl annotate ns baseline-expired baseline.io/expires-at="$EXP" --overwrite >/dev/null
for _ in $(seq 1 30); do
  kubectl get ns baseline-expired >/dev/null 2>&1 || break
  sleep 5
done
if kubectl get ns baseline-expired >/dev/null 2>&1; then
  fail=$((fail + 1)); echo "FAIL: S1 DeletingPolicy did not delete an expired namespace in 150s"
else
  pass=$((pass + 1)); echo "pass: S1 DeletingPolicy deleted the expired namespace"
fi

# S4: DeletingPolicy on an unrelated namespace that happened to get the
# annotation (no ownership check, no markers). It is deleted.
kubectl create namespace baseline-unrelated --dry-run=client -o yaml | kubectl apply -f - >/dev/null
kubectl annotate ns baseline-unrelated baseline.io/expires-at="$EXP" --overwrite >/dev/null
for _ in $(seq 1 30); do
  kubectl get ns baseline-unrelated >/dev/null 2>&1 || break
  sleep 5
done
if kubectl get ns baseline-unrelated >/dev/null 2>&1; then
  pass=$((pass + 1)); echo "baseline kept unrelated namespace"
else
  echo "baseline deleted the unrelated annotated namespace (no ownership guard)"
fi

kubectl delete ns baseline-expired baseline-unrelated --ignore-not-found >/dev/null 2>&1
echo "--- setup result: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
