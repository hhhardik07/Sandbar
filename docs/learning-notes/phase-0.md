# Phase 0 - feasibility, toolchain and project setup

Started: 2026-12-17
Plan reference: KubePilot_Implementation_Planner_v1.1.md, Phase 0

## Toolchain

See `docs/decisions/0001-platform-versions.md` for the pinned set.

- Go, Docker, git: already on the machine.
- kubectl v1.38.0, kind v0.33.0: user-space binaries in `~/.local/bin` (pacman mirrors were stale).
- Kubebuilder v4.16.0 and setup-envtest: `go install`, copied to `~/.local/bin`. Note: the kubebuilder CLI package is the module root (`sigs.k8s.io/kubebuilder/v4@latest`), not `.../cmd/kubebuilder`.

## Cluster

`hack/kind-config.yaml` pins the Kind node image (Kubernetes v1.37.0) and disables kind's default CNI.

```bash
kind create cluster --name sandbar --config hack/kind-config.yaml
```

## Spike B - NetworkPolicy enforcement: PASSED

Install: Calico v3.33.1 (`manifests/calico.yaml`), pod subnet 192.168.0.0/16 matching Calico's default pool.

Manifests: `test/spike-b-netpol/netpol-enforcement.yaml` (server + client-a + client-b, default-deny ingress, allow client-a only).

Result on 2026-12-17:

| Test | Expected | Observed |
|---|---|---|
| client-a -> server:80 (positive control) | connected | nginx HTML returned, exit 0 |
| client-b -> server:80 (negative control) | blocked | `wget: download timed out`, exit 1 |

The CNI enforces NetworkPolicy: the blocked path is blocked while an allowed path still works, so the negative result is not an artifact of a broken network.

## Spike A - API-server deletion guard: PASSED

Identities/RBAC: `test/spike-a-delete-guard/00-identities.yaml` (cleanup identity: namespaces get/list/watch/create/delete, no update/patch; an over-permissioned `spike-user` to prove admission - not RBAC - protects markers).
Policies: `01-marker-protection-vap.yaml`, `02-delete-guard-vap.yaml`, `03-bindings.yaml` (all bindings `validationActions: [Deny]`, `failurePolicy: Fail`).

Result on 2026-12-17 (Kubernetes v1.37.0):

| Test | Expected | Observed |
|---|---|---|
| cleanup identity deletes unmarked namespace | denied | DENIED by `kubepilot-delete-guard` |
| cleanup identity creates marked namespace | allowed | created |
| ordinary identity (with patch RBAC) adds markers | denied | DENIED by `kubepilot-protect-markers-update` |
| ordinary identity removes markers | denied | DENIED |
| cleanup identity deletes its marked namespace | allowed | deleted |
| cleanup identity `patch`/`update` namespaces | no | no / no |

Key fact: on DELETE, `object` is null and the existing namespace is in `oldObject`; the policy inspects `request.userInfo.username` and `oldObject.metadata.labels`.

## Exit gate status

- [x] Local cluster starts reliably
- [x] Selected CNI enforces the intended policy
- [x] API server rejects an unowned namespace deletion by the intended controller identity
- [x] Ownership-marker spoofing is denied
- [x] Selected versions are recorded
