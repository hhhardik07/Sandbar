# Sandbar — threat model and trust boundaries

This is the honest statement of what Sandbar's safety claims are, who can break
them, and what is out of scope. It accompanies the plan's Phase 3 (admission /
RBAC permission model) and Phase 13 (evaluation).

## What is being protected

1. A `Environment` is only cleaned up by the controller, and the controller
   only deletes namespaces it owns.
2. Ownership markers cannot be forged or rewritten by anyone other than the
   controller's creation of a namespace — and even the controller cannot change
   them after creation.
3. A managed namespace's Pod Security labels cannot be weakened later.
4. The controller cannot use its privileges to delete or modify resources it
   does not own.
5. An environment is isolated at the network level (traffic to the app is
   blocked; API server access works).
6. Cleanup leaves an explanation (`AuditRecord`) that survives the Environment.

## Trust boundaries

| Boundary | What enforces it | What it does NOT cover |
|---|---|---|
| Admission (VAPs) | API server rejects requests from any identity | A cluster admin who edits the policies |
| RBAC | API server rejects unauthorised verbs | A cluster admin who grants itself verbs |
| Controller Go code | Logic in `internal/controller` | A bug in that code — admission is the backstop |
| CNI / NetworkPolicy | The CNI enforces the policy object | A CNI that ignores NetworkPolicy (e.g. kindnet) |
| Namespace isolation | Only network policy + quota + PSA | Shared kernel and API server: not a security boundary |
| AuditRecord | Immutable spec, controller can only create/read | Cluster admin can delete/read records; etcd is not tamper-proof |

The trust boundary is **the API server**. Sandbar's safety comes from what the
API server enforces (admission, RBAC), not from the controller's cooperation.
The controller's own checks are additional, not the guarantee.

## Threat model (attacker capabilities)

- **A buggy controller (the main threat).** Assumed to have correct API
  requests but wrong decisions. Admission rejects the requests that would
  forge ownership, weaken security labels, or delete unmarked namespaces even
  if the controller's Go code asked for them.
- **An ordinary identity with full namespace RBAC.** Cannot add/remove
  ownership markers (admission rejects) and cannot weaken Pod Security labels
  on a managed namespace.
- **A hostile tenant inside its own environment.** Can break its own app;
  cannot escape the namespace's NetworkPolicy or reach other namespaces.
- **Out of scope:** a cluster administrator, a compromised etcd, a compromised
  CNI, or a compromised controller identity with a valid token. These can do
  anything and are explicitly outside the guarantee.

## The over-permission experiment (S11/S12/S13)

Run `test/admission-guards/over-permission.sh` on a disposable cluster
(cluster-admin required). It temporarily grants the controller ServiceAccount
`namespace patch/update/delete`, then proves:

| Attempt | Result |
|---|---|
| controller adds ownership markers to an unrelated namespace | denied (admission) |
| controller rewrites `environment-uid` on a managed namespace | denied (admission) |
| controller removes ownership markers | denied (admission) |
| controller weakens `pod-security.kubernetes.io/enforce` | denied (admission) |
| controller removes the pod-security `audit` label | denied (admission) |
| controller adds an ordinary label to an unrelated namespace | allowed (RBAC) — honest bound |
| controller deletes an unmarked namespace | denied (delete guard) |
| controller updates admission policies | denied (RBAC) |

The intended role has no namespace `patch`/`update`/`delete` and is verified
after the grant is removed. 14/14 checks pass on Kind (2026-12-22).

## Who may read audit records (and retention)

- **Read:** holders of the shipped `sandbar-environment-viewer-role` (or the
  editor/admin roles) may `get/list/watch` `auditrecords`, so
  `kubectl sandbar explain <name>` works for readers after an Environment is
  deleted. The controller reads them too (to explain); it cannot update or
  delete them.
- **Write:** only the controller identity can create records (RBAC). The spec
  is CEL-immutable, so even an admin cannot edit a record.
- **Retention:** administrator-defined. No retention controller ships. An
  admin may delete old records (the `environment-admin-role` includes
  `auditrecords: delete`); `make undeploy` does not remove records.
- **Break-glass:** a cluster-admin can delete any record or change the
  policies — that is outside the guarantee, as with everything else here.

## Control plane / experiences

The controller is not cluster-admin and holds no Namespace
`patch`/`update`/`delete`, no admission-policy verbs and no audit
update/delete (see the permission matrix in `docs/architecture.md`).

## Required invariant

`CanManage(N) does not imply CanRedefineOwnership(N)`.

Ownership is fixed at namespace creation and cannot be redefined later by any
identity, including the controller. The controller's ability to manage a
namespace (create, delete marked ones) never carries the ability to redefine
the markers that authorise management.

## What is missing / known gaps

- No `EnvironmentPolicy` CRD; TTL limits live in CRD CEL.
- The delete guard checks the marker labels, not whether the namespace still
  matches a live `Environment` (a VAP cannot look up related objects).
- The controller identity is `system:serviceaccount:sandbar-system:sandbar-controller-manager`;
  if its token leaks, that identity can do what RBAC allows (it still cannot
  patch namespaces, change admission policies, or delete unmarked namespaces).
- Audit retention/backup is administrator-defined; no retention controller.
- The honest baseline comparison (Phase 13) is not written yet.
