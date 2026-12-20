package state

import (
	"testing"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
)

func TestCanTransition(t *testing.T) {
	tests := []struct {
		from, to platformv1alpha1.EnvironmentPhase
		want     bool
	}{
		{"", platformv1alpha1.PhasePending, true},
		{platformv1alpha1.PhasePending, platformv1alpha1.PhaseProvisioning, true},
		{platformv1alpha1.PhaseProvisioning, platformv1alpha1.PhaseConfiguring, true},
		{platformv1alpha1.PhaseConfiguring, platformv1alpha1.PhaseVerifying, true},
		{platformv1alpha1.PhaseVerifying, platformv1alpha1.PhaseReady, true},
		{platformv1alpha1.PhaseReady, platformv1alpha1.PhaseExpiring, true},
		{platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseCleaning, true},
		{platformv1alpha1.PhaseReady, platformv1alpha1.PhaseReady, true}, // idempotent
		{platformv1alpha1.PhaseFailed, platformv1alpha1.PhaseProvisioning, true},
		{platformv1alpha1.PhaseConfiguring, platformv1alpha1.PhaseExpiring, true},
		{platformv1alpha1.PhaseVerifying, platformv1alpha1.PhaseExpiring, true},
		{platformv1alpha1.PhaseReady, platformv1alpha1.PhaseCleaning, true},

		{platformv1alpha1.PhaseReady, platformv1alpha1.PhasePending, false},
		{platformv1alpha1.PhaseRejected, platformv1alpha1.PhaseReady, false}, // terminal
		{platformv1alpha1.PhaseExpiring, platformv1alpha1.PhaseReady, false},
		{platformv1alpha1.PhaseCleaning, platformv1alpha1.PhaseReady, false},
	}
	for _, tt := range tests {
		if got := CanTransition(tt.from, tt.to); got != tt.want {
			t.Errorf("CanTransition(%q, %q) = %v, want %v", tt.from, tt.to, got, tt.want)
		}
	}
}
