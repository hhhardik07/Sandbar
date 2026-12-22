# Sandbar — architecture

## Pieces

```
kubectl / kubectl-sandbar
        │
        ▼
  Environment (CRD, cluster-scoped)  ──▶  API server admission (VAPs)
        │                                   owner == caller at CREATE
        │                                   markers immutable after CREATE
        │                                   Pod Security labels immutable
        ▼
  Environment controller (one reconciler)
        │  planner.Plan(desired, observed)  → actions + reasons
        │
        ├─ namespace  kp-<name>-<short-uid>   (markers + PSA labels + quota/limits/netpol/SA)
        ├─ template   sample-app-v1            (Deployment + Service, applied as the env's SA)
        ├─ probe      sandbox-probe-<uid>      (isolation controls)
        ├─ drift      owned fields vs live     (detect only, no repair)
        └─ cleanup    TTL → Expiring → grace → Cleaning → namespace gone
                                                   → AuditRecord (created before finalizer release)
```

## Phases

`Pending → Provisioning → Configuring → Verifying → Ready ⇄ Drifted → Expiring
→ Cleaning`; `Failed` from any active step. `Rejected` is declared but never
set. The transition table is `internal/state/state.go`; `advanceTo` refuses
backward or illegal moves.

## Main flow (Reconcile)

1. Add the cleanup finalizer (`platform.sandbar.dev/cleanup`), then provision.
2. Derive `kp-<name>-<short-uid>` from the Environment name and UID.
3. `planner.Plan` decides Create/Blocked/Delete; never adopts an existing
   namespace.
4. `ensureGuardrails`: quota, LimitRange, default-deny NetworkPolicy, the `app`
   ServiceAccount, and a RoleBinding to the shipped `sandbar-template-applier`
   ClusterRole.
5. Drift is checked before apply while Ready/Drifted; **no repair** (detect
   only).
6. `applyTemplate`: server-side apply as the environment's own ServiceAccount
   (`system:serviceaccount:<ns>:app`), field manager `sandbar-template`.
7. Isolation probe: negative control (app unreachable) + positive control (API
   server reachable); both must pass to reach Ready.
8. TTL: past `expiresAt` → Expiring; after `ExpiryGracePeriod` → delete
   request; delete guard admission requires the Expiring phase.
9. Cleanup: check the namespace identity/markers, delete with a UID
   precondition, wait until gone (stuck → `CleanupBlocked` after 5m), write the
   `AuditRecord`, remove the finalizer.
10. Errors are surfaced as a `Degraded` condition and phase `Failed`; the
    error is still returned for controller-runtime backoff.

## Components

- `api/v1alpha1/` — `Environment`, `AuditRecord`; CEL on owner immutability,
  1m..24h TTL, and whole-spec `AuditRecord` immutability.
- `internal/planner/` — pure `Plan` (deterministic, fuzz-tested: no delete of
  unowned namespaces, no adoption).
- `internal/state/` — phase transition table.
- `internal/controller/` — reconciler, guardrails, template catalog (embedded),
  isolation probe, drift, audit.
- `cmd/kubectl-sandbar/` — CLI: `plan`, `plan -f`, `cleanup plan`, `explain`,
  `status`.
- `config/admission/` — five ValidatingAdmissionPolicies + bindings (see below).
- `config/rbac/` — the manager ClusterRole (least privilege), the shipped
  `sandbar-template-applier` ClusterRole, bindings, service account.

## Admission policies

| Policy | Rule |
|---|---|
| `sandbar-environment-owner` | `spec.owner == request.userInfo.username` on CREATE (Deny, Fail) |
| `sandbar-environment-controller-delete` | only the controller may DELETE an Environment, and only in `Expiring` |
| `sandbar-protect-markers-create` | only the controller may set ownership labels on CREATE |
| `sandbar-protect-markers-update` | ownership labels are immutable after CREATE (all identities, controller included) |
| `sandbar-namespace-delete-guard` | the controller may DELETE a namespace only if it carries the markers |
| `sandbar-protect-security-labels` | Pod Security labels and NetworkPolicy namespaceSelector labels on a managed namespace cannot be changed |

They are applied by `make deploy` via `config/admission` (separate from the
default overlay: `namePrefix` would rename them and the names are the API
contract).

## Controller RBAC (permission matrix)

| Resource | Read/watch | Create | Update/patch | Delete |
|---|---|---|---|---|
| Environment | get/list/watch | — | update (finalizer); status via status subresource | delete (expiry) |
| Namespace | get/list/watch | create | — | delete (guarded) |
| AuditRecord | get/list/watch | create | — | — |
| ResourceQuota / LimitRange / NetworkPolicy / ServiceAccount | get/list/watch | create | — | — |
| RoleBinding | get/list/watch | create | — | — |
| Deployment / Service | get/list/watch | — | — | — |
| Pod / Pod log | get/list/watch (pods/log get) | create (probe) | — | delete (probe) |
| HPA | get/list/watch | — | — | — |
| ServiceAccount / User | impersonate | — | — | — |
| ClusterRole | — | — | `bind` on `sandbar-template-applier` only | — |

No namespace `patch`/`update`, no admission-policy verbs, no audit update/delete.

## Trust boundaries (see docs/threat-model.md)

Namespaces share the kernel; a namespace is not a security boundary. Isolation
is network-level (NetworkPolicy enforced by the CNI). Admission is the
API-server backstop for ownership; RBAC is least privilege. A cluster admin is
outside the guarantee.
