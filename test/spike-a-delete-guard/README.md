# Spike A - API-server deletion guard

Proves that the API server (ValidatingAdmissionPolicy), not the controller's Go
code, enforces KubePilot's ownership rules on namespaces.

## Setup

```bash
kubectl apply -f 00-identities.yaml
kubectl apply -f 01-marker-protection-vap.yaml
kubectl apply -f 02-delete-guard-vap.yaml
kubectl apply -f 03-bindings.yaml
```

Identities:

- `system:serviceaccount:kubepilot-system:kubepilot-cleanup` - the cleanup
  identity: namespace `get list watch create delete`, **no** `update`/`patch`.
- `system:serviceaccount:kubepilot-system:spike-user` - deliberately
  over-permissioned (has `update`/`patch`) to prove admission, not RBAC,
  protects the markers.

## Test matrix (run as the cluster admin, using impersonation)

```bash
CLEANUP=system:serviceaccount:kubepilot-system:kubepilot-cleanup
USER=system:serviceaccount:kubepilot-system:spike-user

# 1. cleanup deletes an UNMARKED namespace -> DENIED by kubepilot-delete-guard
kubectl delete namespace spike-unmarked --as=$CLEANUP

# 2. cleanup creates a MARKED namespace -> allowed
kubectl create -f - --as=$CLEANUP <<EOF
apiVersion: v1
kind: Namespace
metadata:
  name: kp-spike-marked
  labels:
    kubepilot.dev/managed: "true"
    kubepilot.dev/environment-uid: "spike-uid-123"
EOF

# 3. ordinary identity adds markers to an unmarked namespace -> DENIED
kubectl label namespace spike-unmarked kubepilot.dev/managed=true --as=$USER

# 4. ordinary identity removes markers -> DENIED
kubectl label namespace kp-spike-marked kubepilot.dev/managed- --as=$USER

# 5. cleanup deletes the MARKED namespace it created -> allowed
kubectl delete namespace kp-spike-marked --as=$CLEANUP

# 6. RBAC sanity: no patch/update for the cleanup identity
kubectl auth can-i patch namespaces --as=$CLEANUP    # no
kubectl auth can-i update namespaces --as=$CLEANUP   # no
kubectl auth can-i delete namespaces --as=$CLEANUP   # yes
```

## Observed result (2026-12-17, Kubernetes v1.37.0)

| # | Test | Result |
|---|---|---|
| 1 | cleanup deletes unmarked namespace | DENIED by `kubepilot-delete-guard` |
| 2 | cleanup creates marked namespace | allowed |
| 3 | ordinary identity adds markers | DENIED by `kubepilot-protect-markers-update` |
| 4 | ordinary identity removes markers | DENIED by `kubepilot-protect-markers-update` |
| 5 | cleanup deletes marked namespace | allowed |
| 6 | RBAC: patch/update namespaces | no / no |

## Trust boundary

The API server checks the caller identity and the markers on the namespace it
is about to delete (`oldObject` on DELETE). It does not independently prove the
historical relationship between a namespace and an Environment CR. The marker
is trustworthy because RBAC prevents the cleanup identity from writing markers
onto namespaces it did not create, and because ordinary identities cannot
forge them. A compromised controller identity or cluster administrator is
outside this guarantee.
