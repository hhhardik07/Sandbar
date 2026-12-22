# Sandbar

A Kubernetes operator for short-lived, isolated environments. You declare an
`Environment`; Sandbar creates a guarded namespace for it, applies an
approved template, verifies network isolation with a probe, expires it on its
TTL, and cleans it up — leaving a retained audit record that explains what
happened.

It is a learning-built project, not a production-hardened platform. The
limitations section is part of the product.

## What it gives you

- **Declarative environments**: an `Environment` object (cluster-scoped)
  with a template, an owner and a TTL.
- **A guarded namespace**: deterministic name `kp-<name>-<short-uid>`, ownership
  markers set at creation, Pod Security labels, a quota, a LimitRange, a
  default-deny NetworkPolicy and a per-environment ServiceAccount.
- **Verified isolation**: a probe pod checks the app is unreachable *and* the
  API server is reachable, so "blocked" is proven to be policy, not breakage.
- **Explainable cleanup**: TTL → Expiring → grace period → namespace deletion →
  `AuditRecord` that outlives the `Environment`.
- **API-server enforcement**: admission policies (not just Go code) refuse
  ownership-marker forgery and unmarked namespace deletion.

## Install

Requires: Kubernetes with a **NetworkPolicy-enforcing CNI** (Calico in the dev
setup; kindnet will not enforce), and a container image built from this repo.

```bash
# build the image and push it somewhere the cluster can pull from
make docker-build IMG=your-registry/sandbar:0.1.0
make docker-push  IMG=your-registry/sandbar:0.1.0

# install CRDs, RBAC, the manager and the admission policies
make deploy IMG=your-registry/sandbar:0.1.0
```

`make deploy` applies `config/default` (CRDs, RBAC, manager) and then
`config/admission` (ValidatingAdmissionPolicies + bindings). The admission
policies are applied separately because the default overlay's `namePrefix`
would rename them, and those names are referenced by the controller identity.

Uninstall with `make undeploy`.

### Local cluster

```bash
kind create cluster --name sandbar --config hack/kind-config.yaml   # v1.37.0 + Calico
kind load docker-image your-registry/sandbar:0.1.0 --name sandbar
make deploy IMG=your-registry/sandbar:0.1.0
```

`hack/kind-config.yaml` disables Kind's default CNI so Calico provides
NetworkPolicy enforcement.

## Use it

```yaml
apiVersion: platform.sandbar.dev/v1alpha1
kind: Environment
metadata:
  name: auth-refactor
spec:
  template: sample-app-v1   # the only approved template for now
  owner: alice              # must be the authenticated caller (admission-checked)
  ttl: 4h                   # 1m..24h
```

```bash
kubectl apply -f environment.yaml
kubectl get environments.platform.sandbar.dev
kubectl kubectl-sandbar status auth-refactor
kubectl kubectl-sandbar explain auth-refactor        # live or, after deletion, the audit record
kubectl kubectl-sandbar cleanup plan auth-refactor   # what would be deleted; deletes nothing
kubectl kubectl-sandbar plan -f environment.yaml     # local plan + server-side dry-run admission
```

The CLI is `cmd/kubectl-sandbar`; as a kubectl plugin it is invoked as
`kubectl sandbar <command>` (the binary is named `kubectl-sandbar`).

The `Environment` lifecycle: `Pending → Provisioning → Configuring → Verifying
→ Ready ⇄ Drifted → Expiring → Cleaning`; `Failed` from any step. `Rejected` is
a declared terminal phase that the current controller never sets. `Deleted`
lives in the retained `AuditRecord`, not as a phase.

## Limitations (read these)

- **A namespace is not a security boundary.** All namespaces share the kernel
  and the API server. Sandbar's isolation is *network* isolation via
  NetworkPolicy — a hostile tenant needs separate clusters or vCluster.
- **Admission enforces ownership, not a full history.** A ValidatingAdmissionPolicy
  cannot look up the related `Environment` object. The guard proves an identity
  did not forge markers and the controller only deletes marked namespaces; it
  does not prove a namespace still matches a live `Environment`.
- **Audit records are in etcd.** They survive `Environment` deletion, but a
  cluster administrator can read or delete them. They are write-restricted, not
  tamper-proof.
- **No `EnvironmentPolicy` CRD.** The plan sketches one; TTL bounds (1m..24h)
  and the template allowlist are hardcoded in the CRD schema and the template
  catalog.
- **Only one template (`sample-app-v1`)** is bundled (nginx + Service).
- **Metrics are behind the default controller-runtime secure server**; there is
  no custom metric for reconcile outcomes.
- **`make deploy` requires the controller image to exist.** There is no image in
  a registry by default.

## Develop

```bash
make test          # envtest + unit tests
make lint          # golangci-lint (needs `make golangci-lint` first)
make manifests     # regenerate CRDs and RBAC
make generate      # regenerate deepcopy
```

Tests: `go test ./...` (envtest needs the envtest binaries in `bin/`; `make
test` fetches them). Live checks:

- `test/admission-guards/verify.sh` — 6-point admission matrix on a live cluster.
- `test/admission-guards/over-permission.sh` — the over-permission experiment
  (S11/S12/S13).
- `test/crash/run.sh` — crash-point injection S8/S10 against Kind.

## Repository layout

- `api/v1alpha1/` — `Environment` and `AuditRecord` types.
- `internal/controller/` — reconciler, guardrails, template apply, isolation
  probe, drift detection, audit.
- `internal/planner/` — pure plan function.
- `internal/state/` — phase transition table.
- `cmd/kubectl-sandbar/` — CLI plugin.
- `config/` — kustomize overlays (CRDs, RBAC, manager, admission).
- `docs/` — decisions, learning notes, threat model, architecture.
- `test/` — admission guards, crash injection, e2e scaffolding.

## Status

Phases 0–12 of the implementation plan are built and tested. Phase 13
(evaluation, threat model, baseline comparison) is partly done: crash-point
injection and the over-permission experiment are in; the baseline comparison
and the full written evaluation are not.
