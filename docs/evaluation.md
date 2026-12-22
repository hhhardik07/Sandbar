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
- `test/admission-guards/over-permission.sh` — 13/13 on Kind.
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
