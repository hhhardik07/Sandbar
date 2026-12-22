# Baseline comparison (Phase 13, part 2)

Set up on the same Kind cluster (v1.37.0, Calico CNI enforcing NetworkPolicy),
same machine, same day as Sandbar. The baseline is a *competently configured*
plain-Kubernetes stack; it is not deliberately weakened.

## Baseline stack as configured

- **Kyverno v1.20.0** (`install.yaml`), four controllers running.
- **Kyverno `DeletingPolicy`** (`policies.kyverno.io/v1`) with a cron schedule
  `* * * * *` and a CEL condition on an expiry annotation
  (`baseline.io/expires-at`). This is the current TTL-cleanup mechanism;
  the older `CleanupPolicy` is deprecated in v1.19.
- **Guardrails** applied per namespace: ResourceQuota, LimitRange,
  default-deny NetworkPolicy (same values as Sandbar's namespace guardrails).
- **kyverno-cleanup-controller RBAC** extended with `namespaces: get,list,watch,delete`
  via a ClusterRoleBinding — without that, DeletingPolicy cannot delete a
  namespace at all (default role is read-only). This grant is part of the
  baseline configuration, not a Sandbar weakness.
- **Plain `kubectl apply`** to create/adopt namespaces (no CRD, no controller).

## How it was measured

`test/baseline/setup.sh` creates the guardrails, the DeletingPolicy and two
namespaces: one expired, one future-expiring. Timing run: a namespace with
expiry 15s in the future. Manual probes for the ownership/admission scenarios.

## Measured results

| Scenario | Sandbar | Baseline (Kyverno + kubectl) |
|---|---|---|
| S1 TTL expiry → cleanup | Expiring → 2m grace → Cleaning → namespace gone; exact expiry recorded in `AuditRecord` | DeletingPolicy deletes the namespace; measured ~63s after expiry (cron granularity) |
| S2 TTL over limit rejected | CRD CEL: `ttl < 1m` / `> 24h` rejected before storage | no max-TTL policy; `baseline-ttl-max` with `expires-at=2099` **accepted** |
| S2 quota over-limit workload rejected | quota + LimitRange enforce; pod rejected | ResourceQuota + LimitRange enforce; pod rejected (same) |
| S3 request targeting an existing/protected namespace | controller refuses to adopt; planner `Blocked`; namespace unchanged | baseline has no adopt/ownership concept — an operator hand-applies namespaces; any annotated namespace is the policy's target |
| S4 cleanup actor deletes unmarked namespace | admission policy denies (controller identity) | **no** — DeletingPolicy is schedule + annotation only; no ownership/marker check, no controller identity guard |
| S5 "why was X deleted?" after deletion | retained immutable `AuditRecord`, `kubectl sandbar explain` | **no** — namespace and annotation are gone; only Kubernetes Events (expire in 1h) and Kyverno reports/logs |
| S6 preview next cleanup | `cleanup plan` shows target + reason, deletes nothing | `kubectl get namespaces -o json` + computed annotation filter by hand; DeletingPolicy status only shows `lastExecutionTime` |
| S7 isolation verified | probe negative+positive controls, `Isolated=True` | NetworkPolicy object exists; no verification that the CNI enforces it (same CNI, so it does, but nothing proves it) |
| S8 crash recovery | crash-point injection 19/19, resumes/stops safely | DeletingPolicy is cron-driven; restart is harmless (no in-flight state), no mid-lifecycle crash scenario |
| S9 marker spoofing | admission denies add/change/remove of markers | **no protection** — an ordinary user could label a namespace with the expiry annotation and it becomes a deletion target |
| S11 over-permission marker forgery | admission still denies | not applicable; DeletingPolicy trust is the annotation only |
| S13 least privilege | controller role: no namespace patch/update/delete, bind on one ClusterRole | DeletingPolicy requires granting the cleanup controller namespace **delete** globally (baseline role was read-only; we added delete) |

## Honest conclusion

The baseline **matches** Sandbar on: TTL deletion (S1 — it does delete the
namespace), workload quota/limit enforcement (S2 quota), and NetworkPolicy
enforcement (S7, same CNI — the policy object is the same).

The baseline does **not** provide, without extra work: an ownership check
before deleting (S3/S4/S9), a retained per-environment explanation (S5), a
preview of a proposed cleanup (S6), verified isolation (S7 as a *proof*), or a
least-privilege cleanup actor (S13 — it needs global namespace `delete`).

So the honest differentiation is not "TTL cleanup" — Kyverno DeletingPolicy
does that, and does it fine. It is:

1. **cleanup safety** — derived names, markers fixed at creation, admission
   guard on the delete path (the accidental-deletion case: a mistakenly
   annotated or unmarked namespace is not deleted by the controller);
2. **explainability** — a preview (`cleanup plan`) and a retained record that
   outlives the object (`AuditRecord` + `explain`);
3. **verified isolation** — the probe proves the NetworkPolicy works rather
   than assuming the CNI enforces it.

These map exactly to the three differentiation claims in the pitch (Slide 6),
and they are the ones the evidence supports. The kill criterion does **not**
fire: the baseline does not match Sandbar on S3/S4/S5/S6/S9/S13.

## Reproduce

```bash
# Kyverno 1.20 installed (this session: install.yaml applied with --server-side)
./test/baseline/setup.sh     # guardrails + DeletingPolicy + S1 run
```

The script cleans up its namespaces. Kyverno itself (`kubectl delete -f
install.yaml`) and the `kyverno-ns-delete` ClusterRoleBinding were left in
place on the dev cluster for repeat runs; remove them for a clean cluster.

## Caveats

- Measured on one machine, same cluster, same CNI — no performance claims.
- The DeletingPolicy annotation-based baseline is the *simplest* competent
  configuration; a team could add a ValidatingAdmissionPolicy over the
  annotation and a marker-label scheme to mimic parts of Sandbar's guard. That
  is exactly the work Sandbar packages; the comparison records what the
  off-the-shelf baseline gives you without that custom work.
- The `S8`/`S10` crash-point rows are not applicable to the baseline: it has no
  in-flight lifecycle to crash mid-way.
