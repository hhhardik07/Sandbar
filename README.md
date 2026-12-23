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
# build the image (push it to a registry the cluster can pull from, or load it
# into Kind as in "Local cluster" below)
docker build -t sandbar/controller:dev .

# install CRDs, RBAC, the manager and the admission policies
make deploy IMG=sandbar/controller:dev
```

`make deploy` applies `config/default` (CRDs, RBAC, manager) and then
`config/admission` (ValidatingAdmissionPolicies + bindings). The admission
policies are applied separately because the default overlay's `namePrefix`
would rename them, and those names are referenced by the controller identity.

Uninstall with `make undeploy`.

### Local cluster

```bash
make kind-up                                  # pins k8s 1.37 + installs Calico
docker build -t sandbar/controller:dev .
kind load docker-image sandbar/controller:dev --name sandbar
make deploy IMG=sandbar/controller:dev
```

`make kind-up` creates a Kind cluster from `hack/kind-config.yaml` (the node
image is pinned to v1.37.0 and Kind's default CNI is disabled, since kindnet does
not enforce NetworkPolicy) and installs **Calico v3.33.1** before waiting for
the node to become Ready. A plain `kind create` without Calico leaves the node
NotReady and no NetworkPolicy enforced.

Verify the install:

```bash
kubectl -n sandbar-system get deploy                 # 1/1
kubectl get environments.platform.sandbar.dev        # after creating one
```

## Use it

```yaml
apiVersion: platform.sandbar.dev/v1alpha1
kind: Environment
metadata:
  name: auth-refactor
spec:
  template: sample-app-v1   # the only approved template for now
  owner: kubernetes-admin   # MUST be `kubectl auth whoami`'s username
  ttl: 4h                   # 1m..24h
```

```bash
# the CLI plugin: `kubectl sandbar ...` (built from cmd/kubectl-sandbar)
go build -o bin/kubectl-sandbar ./cmd/kubectl-sandbar
export PATH="$PWD/bin:$PATH"

kubectl apply -f environment.yaml
kubectl get environments.platform.sandbar.dev
kubectl sandbar status auth-refactor
kubectl sandbar explain auth-refactor        # live or, after deletion, the audit record
kubectl sandbar cleanup plan auth-refactor   # what would be deleted; deletes nothing
kubectl sandbar plan -f environment.yaml     # local plan + server-side dry-run admission
```

`owner` must equal the username the API server reports for your kubeconfig
(`kubectl auth whoami -o jsonpath='{.status.userInfo.username}'`) — an
`owner: alice` YAML applied by `kubernetes-admin` is rejected by admission with
`spec.owner must match the authenticated caller`. The shipped sample
`config/samples/platform_v1alpha1_environment.yaml` uses `owner: hardik`; change
it to your caller or apply as `hardik`.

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
  cluster administrator (or anyone with the shipped viewer/editor/admin role,
  which can read `auditrecords`) can read them, and an admin can delete them.
  The payload is CEL-immutable, so nobody edits a record. They are
  write-restricted, not tamper-proof.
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
