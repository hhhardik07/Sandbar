# Sandbar — evaluation and evidence

This file records what has actually been demonstrated, with the commands that
reproduce it, and what has not been measured yet.

## Evidence

| ID | Scenario | Evidence | Command / where |
|---|---|---|---|
| S1 | TTL expires → cleanup + retained reason | live on Kind: `Expiring` → `Cleaning` → audit `TTLExpired` | `test/crash/run.sh`, controller tests |
| S2 | TTL exceeds policy → rejected | CRD CEL: `<1m` / `>24h` rejected; envtest covers both | `go test ./internal/controller/` |
| S3 | Existing/protected namespace refused | planner `Blocked`; controller refuses adoption; namespace unchanged | `internal/planner` fuzz + controller test |
| S4 | Cleanup identity targets unowned namespace | admission denies (VAP `sandbar-namespace-delete-guard`) | `test/admission-guards/verify.sh` |
| S5 | Ask why after deletion | `AuditRecord` survives `Environment` deletion; `kubectl sandbar explain` reads it | live + controller test |
| S6 | Preview cleanup without deleting | `kubectl sandbar cleanup plan` prints the plan only | `cmd/kubectl-sandbar` tests |
| S7 | Cross-namespace traffic | probe positive+negative controls pass; isolation proven | live Ready with `Isolated=True` |
| S8 | Controller crashes mid-provision | restart converges, same UID namespace reused, no leak | `test/crash/run.sh` S8a/S8b |
| S9 | Ownership labels spoofed | admission denies add/change/remove | `verify.sh` + `over-permission.sh` |
| S10 | Controller restarts mid-cleanup | cleanup resumes, one audit record | `test/crash/run.sh` S10a/S10b |
| S11 | Accidental namespace patch grant | admission still denies marker forgery, security-label weakening and selector-label changes | `test/admission-guards/over-permission.sh` |
| S12 | Controller tries to patch unrelated namespace | RBAC denies in the intended role; admission blocks protected fields when over-granted | `over-permission.sh` |
| S13 | Role review | no namespace patch/update/delete; `docs/architecture.md` matrix | `over-permission.sh` + `kubectl auth can-i` |

## Current test status (2026-12-22)

- `go test ./...` — green (planner, state, controller 26 specs, CLI, kube-lab).
- `golangci-lint run` — 0 issues.
- `test/admission-guards/verify.sh` — 6/6 on Kind.
- `test/admission-guards/over-permission.sh` — 14/14 on Kind.
- `test/crash/run.sh` — 19/19 on Kind.
- Clean install: `docker build` → `kind load` → `make deploy` → Deployment 1/1,
  Environment reaches `Ready`, delete cascades, audit record written, 0 errors.

## Honest gaps

- **Fair baseline comparison not run.** The planned comparison stack
  (Kyverno `DeletingPolicy`/TTL, ResourceQuota+LimitRange, NetworkPolicy on an
  enforcing CNI, VAP/RBAC, plain `kubectl apply`, Kubernetes audit) has not
  been configured and measured. No comparison table is claimed.
- **Kill criterion** (from the plan): if the baseline matches Sandbar on the
  claimed scenarios, re-scope the claim honestly. That decision needs the
  comparison first.
- **Not reproducible in CI yet.** Crash injection and over-permission scripts
  need a Kind cluster with the product RBAC + admission applied; the GitHub
  workflows run `make test` and the kubebuilder e2e, not these scripts.
- **Recording** of an end-to-end demonstration (video) is not done.

## Definition of Done — evidence map

| Plan DoD item | Evidence |
|---|---|
| User can create an Environment CR | envtest: `accepts a valid environment`; live Kind |
| Owner identity checked against caller | VAP `sandbar-environment-owner`; envtest `denies an Environment whose owner is not the caller` |
| Owner cannot be changed | CRD CEL; envtest `rejects changing the owner` |
| Namespace created with protected markers | `createNamespace`; envtest `creates exactly one marked namespace`; live |
| Refuses to adopt an existing namespace | planner `Blocked`; envtest `refuses to adopt an existing unmarked namespace` |
| Quotas, limits, PSA labels, NetworkPolicy, SA, RBAC applied | envtest guardrail assertions; live Kind |
| Only approved, versioned templates deploy | embedded catalog switch; envtest `rejects a template that is not in the approved catalog` |
| Template execution cannot use controller privileges | applied via impersonation as `system:serviceaccount:<ns>:app`; envtest + live |
| Readiness checks gate Ready | envtest `advances to Verifying only when the workload is available`; probe isolation |
| Isolation tested positive+negative controls | probe script + `parseIsolationLogs` tests; live `Isolated=True` |
| Admission denies unowned namespace deletion | VAP `sandbar-namespace-delete-guard`; `verify.sh` 6/6 |
| Ordinary identities cannot spoof markers | VAP marker policies; `verify.sh` + `over-permission.sh` |
| RBAC documented as a permission matrix | `docs/architecture.md` |
| No unjustified Namespace patch/update/delete | `kubectl auth can-i` checks; `over-permission.sh` |
| Admission blocks marker changes under over-permission | `over-permission.sh` 14/14 |
| PSA labels and namespace-selector labels protected | VAP `sandbar-protect-security-labels`; `over-permission.sh` |
| Controller cannot modify admission policies/bindings | RBAC; `over-permission.sh` |
| TTL enters visible grace period | `reconcileExpiry`; envtest `enters Expiring at the TTL ...` |
| Cleanup verifies ownership before deletion | `cleanup` checks markers + UID precondition; envtest `refuses to delete ... tampered` |
| Finalizer remains until namespace cleanup completes | `cleanup` removes finalizer only after namespace absent; envtest + crash S10 |
| AuditRecord survives Environment deletion | envtest `retains an AuditRecord ...`; live |
| Audit content immutable | CRD CEL `self == oldSelf`; envtest update rejected; live patch rejected |
| Controller restarts safe | `test/crash/run.sh` 19/19 |
| Drift detect-only and respects ownership | `detectDrift` + tests; HPA-aware |
| `plan`, `explain`, `cleanup plan` usable | CLI tests + live |
| Baseline and limitations documented | `docs/baseline-comparison.md`, README limitations |

## Template-catalog note

The template catalog is compiled into the controller (`templateObjects`): only
`sample-app-v1` exists, and it emits a Deployment and a Service — there is no
input path for arbitrary kinds, RBAC objects or privileged Pod specs, and an
unknown template name is rejected. A future ConfigMap-backed catalog would
need an explicit kind allowlist validator and negative tests.
