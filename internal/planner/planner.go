package planner

// Plan is a pure function: same Desired and Observed always produce the same
// actions. It never proposes deleting a namespace it does not own.

// ActionType is what the planner wants done.
type ActionType string

const (
	// CreateNamespace means the environment namespace is missing.
	CreateNamespace ActionType = "CreateNamespace"
	// DeleteNamespace means the environment is being deleted and owns the namespace.
	DeleteNamespace ActionType = "DeleteNamespace"
	// Blocked means the observed namespace is not owned; a human must look.
	Blocked ActionType = "Blocked"
)

// Desired is what the Environment asks for.
type Desired struct {
	Namespace string
	UID       string
	Deleting  bool
}

// Observed is what currently exists.
type Observed struct {
	NamespaceExists bool
	Managed         bool
	EnvironmentUID  string
}

// Action is one planned step with its reason.
type Action struct {
	Type   ActionType
	Target string
	Reason string
}

// Plan computes the actions that move Observed towards Desired.
func Plan(d Desired, o Observed) []Action {
	owned := o.NamespaceExists && o.Managed && o.EnvironmentUID == d.UID

	if o.NamespaceExists && !owned {
		return []Action{{Type: Blocked, Target: d.Namespace,
			Reason: "namespace exists and is not owned by this environment"}}
	}
	if d.Deleting {
		if owned {
			return []Action{{Type: DeleteNamespace, Target: d.Namespace,
				Reason: "environment is being deleted and owns the namespace"}}
		}
		return nil
	}
	if !o.NamespaceExists {
		return []Action{{Type: CreateNamespace, Target: d.Namespace,
			Reason: "namespace is missing"}}
	}
	return nil
}
