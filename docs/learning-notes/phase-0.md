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

## Spike A - API-server deletion guard: PENDING

Next: prove a ValidatingAdmissionPolicy + Binding can deny deletion of an unmarked namespace by the cleanup identity, allow the intended deletion, and stop ordinary identities from forging the protected ownership markers.

## Exit gate status

- [x] Local cluster starts reliably
- [x] Selected CNI enforces the intended policy
- [ ] API server rejects an unowned namespace deletion by the intended controller identity
- [ ] Ownership-marker spoofing is denied
- [x] Selected versions are recorded
