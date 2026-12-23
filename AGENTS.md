# sandbar - agent guide

Orientation for anyone (human or AI) working in this repo. Authoritative docs:
`README.md`, `docs/architecture.md`, `docs/threat-model.md`,
`docs/evaluation.md`, `docs/baseline-comparison.md`.

## What this is

A Kubernetes operator in Go. An `Environment` CRD asks for a short-lived,
network-isolated namespace; the controller provisions it under a derived name,
applies the approved template, proves isolation with a probe, expires it on TTL
and leaves an immutable `AuditRecord` after deletion. Admission policies enforce
ownership at the API server.

## Layout

```
api/v1alpha1/           Environment, AuditRecord types (+ zz_generated deepcopy)
internal/controller/    reconciler, guardrails, template apply, isolation probe, drift, audit
internal/planner/       pure Plan(desired, observed) -> actions
internal/state/         allowed phase transitions
cmd/main.go             manager entry (registers the Environment controller)
cmd/kubectl-sandbar/    kubectl plugin: plan, cleanup plan, explain, status
cmd/kube-lab/           standalone API client lab (learning aid)
config/crd/             generated CRDs (do not edit; make manifests)
config/rbac/            manager-role (generated), sandbar-template-applier, helper roles
config/admission/       six ValidatingAdmissionPolicies + bindings (applied by make deploy)
config/default/         kustomize overlay for CRDs, RBAC, manager
hack/kind-config.yaml   pinned Kind node + CNI disabled (Calico installed by kind-calico.sh)
test/e2e/               Ginkgo suite on a real Calico Kind cluster (make test-e2e)
test/crash/             crash-point injection S8/S10
test/admission-guards/  verify.sh (6/6) and over-permission.sh (14/14)
test/baseline/          Kyverno baseline used for the comparison
docs/                   architecture, threat-model, evaluation, baseline-comparison, decisions, notes
```

## Commands

```bash
make test        # envtest + unit tests (needs make setup-envtest once)
make lint        # golangci-lint (needs make golangci-lint once)
make manifests generate   # regenerate CRDs/RBAC and deepcopy after API changes
make kind-up     # local Kind cluster from hack/kind-config.yaml + Calico
make deploy IMG=sandbar/controller:dev   # CRDs, RBAC, manager, admission policies
make undeploy
make test-e2e    # e2e suite on a throwaway Calico Kind cluster
```

Local cluster flow:

```bash
make kind-up
docker build -t sandbar/controller:dev .
kind load docker-image sandbar/controller:dev --name sandbar
make deploy IMG=sandbar/controller:dev
```

## Rules that matter

- Never edit generated files by hand: `api/v1alpha1/zz_generated.*`,
  `config/crd/bases/*`, `config/rbac/role.yaml`. Regenerate with
  `make manifests generate`.
- Keep `// +kubebuilder:scaffold:*` markers; controller-gen and the CLI use them.
- `Environment`: cluster-scoped; `spec.owner` must equal the authenticated caller
  and is immutable; `spec.ttl` is 1m..24h (CEL); the phase enum is in
  `api/v1alpha1/environment_types.go`; transitions are in `internal/state`.
- `AuditRecord`: cluster-scoped; the whole spec is CEL-immutable; the controller
  may create/read only; name is `env-<environment-uid>`.
- Namespace name is derived: `kp-<name>-<first 8 of UID>` (never user input);
  markers are `platform.sandbar.dev/managed=true` and
  `platform.sandbar.dev/environment-uid=<UID>`.
- Ownership markers and Pod Security / NetworkPolicy selector labels are
  immutable after creation (admission), for everyone including the controller.
- The controller must not get namespace `patch`/`update`; its ClusterRole only
  binds `sandbar-template-applier`.
- Admission policies live in `config/admission/` and are applied by `make deploy`
  after the overlay (`namePrefix` would rename them and the names are the
  contract). Only the controller identity can write markers.
- `test/e2e` and the security scripts need an enforcing CNI (Calico);
  `make kind-up` / `make setup-test-e2e` install it via `hack/kind-calico.sh`.
- The template catalog is embedded (`templateObjects` in
  `internal/controller/environment_controller.go`, currently `sample-app-v1`).

## Testing map

| What | Command | Where |
|---|---|---|
| planner/state/controller units + envtest | `make test` | `internal/*` |
| CLI | `go test ./cmd/kubectl-sandbar/` | `cmd/kubectl-sandbar` |
| real cluster, product scenarios | `make test-e2e` | `test/e2e` |
| admission matrix | `./test/admission-guards/verify.sh` | live cluster + deploy |
| over-permission experiment | `./test/admission-guards/over-permission.sh` | live cluster + deploy |
| crash recovery S8/S10 | `./test/crash/run.sh` | live cluster + deploy |

## Known limitations (see docs/threat-model.md)

Namespace isolation is network-level, not a kernel boundary; a namespace is not
a security boundary. A cluster admin or a compromised controller identity is out
of scope. Audit records live in etcd (readable by viewer/editor/admin, deletable
by admin, never editable). There is no `EnvironmentPolicy` CRD (TTL bounds are
in the Environment CRD CEL); audit retention is administrator-defined; the
template catalog is embedded.

## Commit convention

One file per commit with a short `area: message` subject, pushed after each.
