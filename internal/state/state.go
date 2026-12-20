package state

import platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"

// transitions lists the allowed phase changes. The zero phase is the start.
// Failed may retry into any active phase; Rejected is terminal.
var transitions = map[platformv1alpha1.EnvironmentPhase][]platformv1alpha1.EnvironmentPhase{
	"":                                 {platformv1alpha1.PhasePending},
	platformv1alpha1.PhasePending:      {platformv1alpha1.PhaseProvisioning, platformv1alpha1.PhaseRejected, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseProvisioning: {platformv1alpha1.PhaseConfiguring, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseConfiguring:  {platformv1alpha1.PhaseVerifying, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseVerifying:    {platformv1alpha1.PhaseReady, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseReady:        {platformv1alpha1.PhaseDrifted, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseDrifted:      {platformv1alpha1.PhaseReady, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseExpiring:     {platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseCleaning:     {platformv1alpha1.PhaseFailed},
	platformv1alpha1.PhaseRejected:     {},
	platformv1alpha1.PhaseFailed:       {platformv1alpha1.PhasePending, platformv1alpha1.PhaseProvisioning, platformv1alpha1.PhaseConfiguring, platformv1alpha1.PhaseVerifying, platformv1alpha1.PhaseReady, platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning},
}

// CanTransition reports whether from -> to is allowed. Staying in the same
// phase is always allowed (idempotent reconcile).
func CanTransition(from, to platformv1alpha1.EnvironmentPhase) bool {
	if from == to {
		return true
	}
	for _, p := range transitions[from] {
		if p == to {
			return true
		}
	}
	return false
}
