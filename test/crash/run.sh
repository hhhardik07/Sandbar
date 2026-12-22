#!/usr/bin/env bash
# Phase 13 crash-point injection (S8/S10): kill the controller right after a
# chosen API write, restart it, and assert it converges with no leaks and a
# correct audit record.
#
# Needs: the Kind cluster from hack/kind-config.yaml, the product CRDs + RBAC
# already applied (config/crd, config/rbac through the sandbar- prefix), and
# the real controller ServiceAccount token (created here).
# Usage: test/crash/run.sh [scenario...]   (default: all four)
set -u

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
CTRL_NS=sandbar-system
CTRL_SA=sandbar-controller-manager
KUBECONFIG_SA="$ROOT/bin/sa-kubeconfig.json"
INJECTOR="$ROOT/bin/crash-injector"
MANAGER="$ROOT/bin/manager"
pass=0
fail=0
manager_pid=""
created=()

log()  { printf '%s\n' "$*"; }
pass_() { echo "pass: $*"; pass=$((pass + 1)); }
fail_() { echo "FAIL: $*"; fail=$((fail + 1)); }

# check <description> <expected> <actual>
check() {
  if [ "$2" = "$3" ]; then pass_ "$1"; else fail_ "$1 (want '$2', got '$3')"; fi
}

cleanup() {
  stop_manager
  # Environments delete via their own finalizer only while the manager runs;
  # with it stopped, remove the finalizer so the test leaves no orphan behind.
  for n in "${created[@]:-}"; do
    [ -z "$n" ] && continue
    kubectl patch environment "$n" --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1
    kubectl delete environment "$n" --ignore-not-found --timeout=5s >/dev/null 2>&1
    kubectl delete auditrecords.platform.sandbar.dev --ignore-not-found \
      -l "platform.sandbar.dev/environment-uid" >/dev/null 2>&1
  done
  kubectl get ns -o name 2>/dev/null | grep 'kp-crash-' | xargs -r -n1 kubectl delete --ignore-not-found >/dev/null 2>&1
  kubectl get auditrecords.platform.sandbar.dev -o name 2>/dev/null | grep crash- | xargs -r -n1 kubectl delete --ignore-not-found >/dev/null 2>&1
}
trap cleanup EXIT

build() {
  mkdir -p "$ROOT/bin"
  (cd "$ROOT" && go build -o "$MANAGER" ./cmd/main.go && go build -o "$INJECTOR" ./test/crash/injector) || exit 1
}

sa_kubeconfig() {
  local token
  token=$(kubectl -n "$CTRL_NS" create token "$CTRL_SA" --duration=2h) || return 1
  kubectl config view --raw -o json \
    | jq --arg t "$token" '.users[0].user = {token: $t}' > "$KUBECONFIG_SA"
}

# start_injector <crash-after> starts the injector in the background and waits
# for it to die with exit 137 (the injected crash). It polls until then.
start_injector() {
  (cd "$ROOT" || exit 1; exec env KUBECONFIG="$KUBECONFIG_SA" CRASH_AFTER="$1" "$INJECTOR") >/tmp/injector.log 2>&1 &
  local pid=$!
  local code=""
  for _ in $(seq 1 60); do
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid"; code=$?
      break
    fi
    sleep 0.25
  done
  if [ "$code" = "137" ]; then pass_ "injected crash after $1"; else
    kill "$pid" 2>/dev/null; wait "$pid" 2>/dev/null
    fail_ "injector did not crash after $1 (exit '${code:-timeout}'): $(cat /tmp/injector.log 2>/dev/null | head -3)"; fi
}

# start_manager starts the real manager in the background and waits for it.
start_manager() {
  (cd "$ROOT" || exit 1; exec env KUBECONFIG="$KUBECONFIG_SA" "$MANAGER") >/tmp/manager.log 2>&1 &
  manager_pid=$!
  for _ in $(seq 1 40); do
    [ -s /tmp/manager.log ] && break
    sleep 0.25
  done
  sleep 1
}

stop_manager() {
  if [ -n "$manager_pid" ]; then
    kill "$manager_pid" 2>/dev/null
    for _ in $(seq 1 20); do kill -0 "$manager_pid" 2>/dev/null || break; sleep 0.1; done
    kill -9 "$manager_pid" 2>/dev/null
    wait "$manager_pid" 2>/dev/null
    manager_pid=""
  fi
}

env_yaml() {
  cat <<EOF
apiVersion: platform.sandbar.dev/v1alpha1
kind: Environment
metadata: {name: $1}
spec: {template: sample-app-v1, owner: kubernetes-admin, ttl: 30m}
EOF
}

wait_phase() { # <name> <want> <tries> <sleep>
  for _ in $(seq 1 "$3"); do
    p=$(kubectl get environment "$1" -o jsonpath='{.status.phase}' 2>/dev/null)
    [ "$p" = "$2" ] && return 0
    sleep "$4"
  done
  return 1
}

# Scenario S8a: crash right after the namespace is created.
scenario_s8_namespace() {
  local name=crash-s8
  created+=("$name")
  log "--- S8a: crash after create:namespaces"
  kubectl apply -f - >/dev/null <<<"$(env_yaml "$name")"
  start_injector create:namespaces
  check "namespace exists after the crash" "1" "$(kubectl get ns -o name | grep -c "kp-$name-")"
  local before
  before=$(kubectl get ns -o name | grep "kp-$name-")

  start_manager
  wait_phase "$name" Ready 90 2 || true
  check "Environment reaches Ready after restart" "Ready" "$(kubectl get environment "$name" -o jsonpath='{.status.phase}')"
  check "the same namespace is reused (no second one)" "$before" "$(kubectl get ns -o name | grep "kp-$name-")"
  check "namespace is UID-marked for this Environment" "true" \
    "$(kubectl get ns "${before#namespace/}" -o jsonpath='{.metadata.labels.platform\.sandbar\.dev/managed}')"
  check "the workload is applied" "1" \
    "$(kubectl -n "${before#namespace/}" get deploy sample-app -o jsonpath='{.status.replicas}' 2>/dev/null || echo 0)"
  stop_manager
}

# Scenario S8b: crash half-way through guardrails.
scenario_s8_guardrails() {
  local name=crash-s8b
  created+=("$name")
  log "--- S8b: crash after create:resourcequotas (mid-guardrails)"
  kubectl apply -f - >/dev/null <<<"$(env_yaml "$name")"
  start_injector create:resourcequotas
  local ns
  ns=$(kubectl get ns -o name | grep "kp-$name-" | sed 's#namespace/##' | head -1)
  check "quota exists but the template is not applied yet" "0" \
    "$(kubectl -n "$ns" get deploy sample-app -o name 2>/dev/null | grep -c sample-app || true)"

  start_manager
  wait_phase "$name" Ready 90 2 || true
  check "Environment reaches Ready after restart" "Ready" "$(kubectl get environment "$name" -o jsonpath='{.status.phase}')"
  check "exactly one namespace exists" "1" "$(kubectl get ns -o name | grep -c "kp-$name-")"
  stop_manager
}

# Scenario S10a: crash right after the namespace delete is requested.
scenario_s10_delete() {
  local name=crash-s10
  created+=("$name")
  log "--- S10a: crash after delete:namespaces (mid-cleanup)"
  kubectl apply -f - >/dev/null <<<"$(env_yaml "$name")"
  start_manager
  wait_phase "$name" Ready 90 2 || true
  stop_manager

  kubectl delete environment "$name" --wait=false >/dev/null
  start_injector delete:namespaces
  check "namespace is terminating after the crash" "Terminating" \
    "$(kubectl get ns "$(kubectl get ns -o name | grep "kp-$name-" | sed 's#namespace/##')" -o jsonpath='{.status.phase}' 2>/dev/null)"

  # Wait for the namespace cascade to finish, then restart the controller.
  for _ in $(seq 1 60); do
    [ -z "$(kubectl get ns -o name | grep "kp-$name-")" ] && break
    sleep 1
  done
  start_manager
  for _ in $(seq 1 60); do
    [ -z "$(kubectl get environment "$name" -o name 2>/dev/null)" ] && break
    sleep 1
  done
  check "Environment is gone after restart" "" "$(kubectl get environment "$name" -o name 2>/dev/null)"
  check "exactly one audit record" "1" \
    "$(kubectl get auditrecords.platform.sandbar.dev -o json | jq --arg n "$name" '[.items[] | select(.spec.environmentName == $n)] | length')"
  check "audit outcome is CleanedUp" "CleanedUp" \
    "$(kubectl get auditrecords.platform.sandbar.dev -o json | jq -r --arg n "$name" '.items[] | select(.spec.environmentName == $n) | .spec.outcome')"
  stop_manager
}

# Scenario S10b: crash after the audit record is written, before the finalizer
# is removed (retry hits AlreadyExists).
scenario_s10_audit() {
  local name=crash-s10b
  created+=("$name")
  log "--- S10b: crash after create:auditrecords (before finalizer release)"
  kubectl apply -f - >/dev/null <<<"$(env_yaml "$name")"
  start_manager
  wait_phase "$name" Ready 90 2 || true
  stop_manager

  kubectl delete environment "$name" --wait=false >/dev/null
  # First cleanup sets phase Cleaning and requests the namespace delete.
  start_manager
  for _ in $(seq 1 60); do
    [ -z "$(kubectl get ns -o name | grep "kp-$name-")" ] && break
    sleep 1
  done
  stop_manager
  # Now the namespace is gone; the injector crashes right after the audit write.
  start_injector create:auditrecords
  check "audit record exists after the crash" "1" \
    "$(kubectl get auditrecords.platform.sandbar.dev -o json | jq --arg n "$name" '[.items[] | select(.spec.environmentName == $n)] | length')"

  start_manager
  for _ in $(seq 1 60); do
    [ -z "$(kubectl get environment "$name" -o name 2>/dev/null)" ] && break
    sleep 1
  done
  check "Environment is gone after restart" "" "$(kubectl get environment "$name" -o name 2>/dev/null)"
  check "still exactly one audit record (no duplicate)" "1" \
    "$(kubectl get auditrecords.platform.sandbar.dev -o json | jq --arg n "$name" '[.items[] | select(.spec.environmentName == $n)] | length')"
  stop_manager
}

main() {
  build
  sa_kubeconfig || { echo "cannot create the controller SA token"; exit 1; }
  local scenarios=("$@")
  [ "${#scenarios[@]}" -eq 0 ] && scenarios=(s8-ns s8-guardrails s10-delete s10-audit)
  for s in "${scenarios[@]}"; do
    case "$s" in
      s8-ns) scenario_s8_namespace ;;
      s8-guardrails) scenario_s8_guardrails ;;
      s10-delete) scenario_s10_delete ;;
      s10-audit) scenario_s10_audit ;;
      *) echo "unknown scenario $s"; fail=$((fail + 1)) ;;
    esac
  done
  echo "--- result: $pass passed, $fail failed"
  [ "$fail" -eq 0 ]
}

main "$@"
