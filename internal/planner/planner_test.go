package planner

import (
	"reflect"
	"testing"
)

func TestPlan(t *testing.T) {
	const uid = "uid-1"
	d := Desired{Namespace: "kp-a-1", UID: uid}
	deleting := Desired{Namespace: "kp-a-1", UID: uid, Deleting: true}
	owned := Observed{NamespaceExists: true, Managed: true, EnvironmentUID: uid}

	tests := []struct {
		name string
		d    Desired
		o    Observed
		want []ActionType
	}{
		{"missing namespace is created", d, Observed{}, []ActionType{CreateNamespace}},
		{"owned namespace is untouched", d, owned, nil},
		{"foreign namespace blocks", d, Observed{NamespaceExists: true, Managed: true, EnvironmentUID: "other"}, []ActionType{Blocked}},
		{"unmarked namespace blocks", d, Observed{NamespaceExists: true}, []ActionType{Blocked}},
		{"deleting owned namespace deletes it", deleting, owned, []ActionType{DeleteNamespace}},
		{"deleting without namespace does nothing", deleting, Observed{}, nil},
		{"deleting foreign namespace blocks, never deletes", deleting, Observed{NamespaceExists: true}, []ActionType{Blocked}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Plan(tt.d, tt.o)
			var types []ActionType
			for _, a := range got {
				types = append(types, a.Type)
			}
			if !reflect.DeepEqual(types, tt.want) {
				t.Fatalf("Plan = %v, want %v", types, tt.want)
			}
		})
	}
}

func FuzzPlan(f *testing.F) {
	const uid = "uid-1"
	f.Add("kp-a-1", uid, false, false, false, "")
	f.Add("kp-a-1", uid, true, true, true, uid)
	f.Add("kp-a-1", uid, true, true, false, "other")

	f.Fuzz(func(t *testing.T, name, uid string, exists, managed, deleting bool, observedUID string) {
		d := Desired{Namespace: name, UID: uid, Deleting: deleting}
		o := Observed{NamespaceExists: exists, Managed: managed, EnvironmentUID: observedUID}
		got := Plan(d, o)

		if again := Plan(d, o); !reflect.DeepEqual(got, again) {
			t.Fatalf("Plan is not deterministic: %v != %v", got, again)
		}
		if len(got) > 1 {
			t.Fatalf("expected at most one action, got %v", got)
		}

		owned := exists && managed && observedUID == uid
		for _, a := range got {
			if a.Type == DeleteNamespace && !owned {
				t.Fatalf("planned delete of an unowned namespace: %+v", a)
			}
			if a.Type == CreateNamespace && exists {
				t.Fatalf("planned create over an existing namespace (adoption): %+v", a)
			}
			if a.Target != name {
				t.Fatalf("action targets %q, want %q", a.Target, name)
			}
		}

		if !exists && !deleting && (len(got) != 1 || got[0].Type != CreateNamespace) {
			t.Fatalf("missing namespace and not deleting must create, got %v", got)
		}
	})
}
