package main

import (
	"regexp"
	"testing"
	"time"
)

func TestDisposableName(t *testing.T) {
	got := disposableName("kube-lab", time.Unix(1700000000, 0))
	if want := "kube-lab-1700000000"; got != want {
		t.Fatalf("disposableName = %q, want %q", got, want)
	}
	if len(got) > 63 || !regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`).MatchString(got) {
		t.Fatalf("not a valid DNS-1123 label: %q", got)
	}
}
