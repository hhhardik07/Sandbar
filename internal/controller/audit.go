package controller

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
)

// auditRecordName is deterministic per Environment UID, so a retried cleanup
// writes the same record instead of a second one.
func auditRecordName(env *platformv1alpha1.Environment) string {
	return "env-" + string(env.UID)
}

// writeAudit stores the terminal AuditRecord before the finalizer is released.
// The controller can create and read records but never update or delete them,
// so a retry after a partial write sees AlreadyExists and keeps the first one.
func (r *EnvironmentReconciler) writeAudit(ctx context.Context, env *platformv1alpha1.Environment, nsName string, actions []string, cleanupErr error) error {
	rec := &platformv1alpha1.AuditRecord{
		ObjectMeta: metav1.ObjectMeta{
			Name:   auditRecordName(env),
			Labels: map[string]string{MarkerEnvironmentUID: string(env.UID)},
		},
		Spec: platformv1alpha1.AuditRecordSpec{
			EnvironmentName: env.Name,
			EnvironmentUID:  string(env.UID),
			Owner:           env.Spec.Owner,
			Template:        env.Spec.Template,
			CreatedAt:       env.CreationTimestamp,
			ExpiresAt:       env.Status.ExpiresAt,
			PolicyDecision:  platformv1alpha1.AuditPolicyDecision,
			CleanupReason:   cleanupReason(env, r.now()),
			NamespaceName:   nsName,
			Actions:         actions,
			Outcome:         platformv1alpha1.AuditOutcomeCleanedUp,
			RecordedAt:      metav1.NewTime(r.now()),
		},
	}
	if cleanupErr != nil {
		rec.Spec.Outcome = "Failed"
		rec.Spec.Errors = []string{cleanupErr.Error()}
	}
	if err := r.Create(ctx, rec); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("write audit record %s: %w", rec.Name, err)
	}
	return nil
}

// cleanupReason decides why an Environment is being removed. The expiry path
// records the Expiring phase before it requests deletion, but cleanup moves the
// phase to Cleaning, so the persisted expiry timestamp is the durable signal.
func cleanupReason(env *platformv1alpha1.Environment, now time.Time) string {
	if env.Status.ExpiresAt != nil && !now.Before(env.Status.ExpiresAt.Time) {
		return platformv1alpha1.CleanupReasonTTLExpired
	}
	return platformv1alpha1.CleanupReasonDeletedByUser
}
