// kubectl-sandbar: inspect Sandbar environments from the command line.
// Read-only except `plan -f`, which uses a server-side dry-run create.
// (Phase 12 part 1: live Environments only; audit-record commands come later.)
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"text/tabwriter"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	platformv1alpha1 "github.com/hhhardik07/Sandbar/api/v1alpha1"
	"github.com/hhhardik07/Sandbar/internal/controller"
	"github.com/hhhardik07/Sandbar/internal/planner"
)

// Ownership markers and the grace period live in the controller package so the
// CLI cannot drift from the values the controller actually uses.

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], nil); err != nil {
		fmt.Fprintln(os.Stderr, "kubectl-sandbar:", err)
		os.Exit(1)
	}
}

// run executes one subcommand. A nil c builds a real cluster client.
func run(ctx context.Context, args []string, c client.Client) error {
	if c == nil {
		var err error
		c, err = newClient()
		if err != nil {
			return err
		}
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: kubectl sandbar <plan|cleanup plan|explain|status>")
	}
	switch args[0] {
	case "plan":
		fs := flag.NewFlagSet("plan", flag.ContinueOnError)
		file := fs.String("f", "", "Environment manifest to plan and dry-run")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *file != "" {
			return planFile(ctx, c, *file)
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: kubectl sandbar plan <name> | plan -f <env.yaml>")
		}
		return planEnv(ctx, c, fs.Arg(0))
	case "cleanup":
		if len(args) < 3 || args[1] != "plan" {
			return fmt.Errorf("usage: kubectl sandbar cleanup plan <name>")
		}
		return cleanupPlan(ctx, c, args[2])
	case "explain":
		if len(args) != 2 {
			return fmt.Errorf("usage: kubectl sandbar explain <name>")
		}
		return explain(ctx, c, args[1])
	case "status":
		name := ""
		if len(args) > 2 {
			return fmt.Errorf("usage: kubectl sandbar status [name]")
		}
		if len(args) == 2 {
			name = args[1]
		}
		return status(ctx, c, name)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func newClient() (client.Client, error) {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := platformv1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}
	return c, nil
}

func observe(ctx context.Context, c client.Client, name string) (planner.Observed, *corev1.Namespace, error) {
	ns := &corev1.Namespace{}
	var obs planner.Observed
	err := c.Get(ctx, client.ObjectKey{Name: name}, ns)
	if err == nil {
		obs.NamespaceExists = true
		obs.Managed = ns.Labels[controller.MarkerManaged] == "true"
		obs.EnvironmentUID = ns.Labels[controller.MarkerEnvironmentUID]
	} else if client.IgnoreNotFound(err) != nil {
		return obs, nil, fmt.Errorf("get namespace %s: %w", name, err)
	}
	return obs, ns, nil
}

func planEnv(ctx context.Context, c client.Client, name string) error {
	var env platformv1alpha1.Environment
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &env); err != nil {
		return err
	}
	nsName := controller.NamespaceName(&env)
	obs, _, err := observe(ctx, c, nsName)
	if err != nil {
		return err
	}
	deleting := env.DeletionTimestamp != nil ||
		env.Status.Phase == platformv1alpha1.PhaseCleaning
	actions := planner.Plan(planner.Desired{Namespace: nsName, UID: string(env.UID), Deleting: deleting}, obs)
	fmt.Printf("Environment %s (phase %s, namespace %s)\n", env.Name, env.Status.Phase, nsName)
	if env.Status.Phase == platformv1alpha1.PhaseExpiring && !deleting {
		fmt.Println("note: TTL passed; deletion starts after the grace period")
	}
	if len(actions) == 0 {
		fmt.Println("no actions: namespace matches the desired state")
		return nil
	}
	printActions(actions)
	return nil
}

func planFile(ctx context.Context, c client.Client, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var env platformv1alpha1.Environment
	if err := yaml.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	// The namespace name is derived from the UID, which the API server assigns
	// at creation; the local plan cannot know it yet.
	actions := planner.Plan(planner.Desired{Namespace: "(derived from UID at admission)"}, planner.Observed{})
	fmt.Println("LOCAL PLAN")
	printActions(actions)

	fmt.Println("ADMISSION DRY-RUN")
	dry := env.DeepCopy()
	dry.ResourceVersion = ""
	dry.UID = ""
	if err := c.Create(ctx, dry, client.DryRunAll); err != nil {
		fmt.Printf("  denied by the API server: %v\n", err)
		return fmt.Errorf("admission denied")
	}
	fmt.Println("  accepted by the API server (server-side dry run, nothing stored)")
	return nil
}

func cleanupPlan(ctx context.Context, c client.Client, name string) error {
	var env platformv1alpha1.Environment
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &env); err != nil {
		return err
	}
	nsName := controller.NamespaceName(&env)
	obs, ns, err := observe(ctx, c, nsName)
	if err != nil {
		return err
	}
	fmt.Printf("Environment %s (phase %s)\n", env.Name, env.Status.Phase)
	fmt.Printf("namespace: %s\n", nsName)
	if obs.NamespaceExists {
		fmt.Printf("ownership: managed=%q environment-uid=%q\n",
			ns.Labels[controller.MarkerManaged], ns.Labels[controller.MarkerEnvironmentUID])
	} else {
		fmt.Println("ownership: namespace does not exist")
	}
	if env.Status.ExpiresAt != nil {
		exp := env.Status.ExpiresAt.Time
		state := "not expired"
		if now := time.Now(); now.After(exp.Add(controller.ExpiryGracePeriod)) {
			state = "grace period passed; deletion allowed"
		} else if now.After(exp) {
			state = fmt.Sprintf("in grace period (%s left)", exp.Add(controller.ExpiryGracePeriod).Sub(now).Round(time.Second))
		}
		fmt.Printf("expires: %s (%s)\n", exp.Format(time.RFC3339), state)
	}
	actions := planner.Plan(planner.Desired{Namespace: nsName, UID: string(env.UID), Deleting: true}, obs)
	fmt.Println("CLEANUP PLAN (nothing is deleted by this command)")
	if len(actions) == 0 {
		fmt.Println("  nothing to do: no owned namespace exists")
		return nil
	}
	printActions(actions)
	return nil
}

func explain(ctx context.Context, c client.Client, name string) error {
	var env platformv1alpha1.Environment
	err := c.Get(ctx, client.ObjectKey{Name: name}, &env)
	if err == nil {
		fmt.Printf("Environment  %s\n", env.Name)
		fmt.Printf("UID          %s\n", env.UID)
		fmt.Printf("template     %s\n", env.Spec.Template)
		fmt.Printf("owner        %s\n", env.Spec.Owner)
		fmt.Printf("ttl          %s\n", env.Spec.TTL.Duration)
		fmt.Printf("phase        %s\n", env.Status.Phase)
		fmt.Printf("namespace    %s\n", env.Status.NamespaceName)
		if env.Status.ExpiresAt != nil {
			fmt.Printf("expiresAt    %s\n", env.Status.ExpiresAt.Format(time.RFC3339))
		}
		fmt.Println("conditions:")
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		for _, cond := range env.Status.Conditions {
			if _, err := fmt.Fprintf(tw, "  %s	%s	%s	%s	%s\n", cond.Type, cond.Status, cond.Reason,
				cond.LastTransitionTime.Format(time.RFC3339), cond.Message); err != nil {
				return err
			}
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	} else if client.IgnoreNotFound(err) != nil {
		return err
	} else {
		fmt.Printf("Environment  %s (deleted; showing retained audit record)\n", name)
	}

	// Choose the newest retained record by namespace-independent name scan.
	rec, err := latestAudit(ctx, c, name)
	if err != nil {
		return err
	}
	if rec == nil {
		if env.DeletionTimestamp != nil || env.Name == "" {
			fmt.Println("no retained audit record yet (cleanup has not completed)")
		}
		return nil
	}
	printAudit(rec)
	return nil
}

func latestAudit(ctx context.Context, c client.Client, envName string) (*platformv1alpha1.AuditRecord, error) {
	var list platformv1alpha1.AuditRecordList
	if err := c.List(ctx, &list); err != nil {
		return nil, err
	}
	var latest *platformv1alpha1.AuditRecord
	for i := range list.Items {
		if list.Items[i].Spec.EnvironmentName != envName {
			continue
		}
		if latest == nil || list.Items[i].Spec.RecordedAt.After(latest.Spec.RecordedAt.Time) {
			latest = &list.Items[i]
		}
	}
	return latest, nil
}

func printAudit(rec *platformv1alpha1.AuditRecord) {
	fmt.Println("AUDIT RECORD")
	fmt.Printf("  name          %s\n", rec.Name)
	fmt.Printf("  environment   %s (uid %s)\n", rec.Spec.EnvironmentName, rec.Spec.EnvironmentUID)
	fmt.Printf("  owner         %s\n", rec.Spec.Owner)
	fmt.Printf("  template      %s\n", rec.Spec.Template)
	fmt.Printf("  cleanupReason %s\n", rec.Spec.CleanupReason)
	fmt.Printf("  namespace     %s\n", rec.Spec.NamespaceName)
	fmt.Printf("  outcome       %s\n", rec.Spec.Outcome)
	fmt.Printf("  recordedAt    %s\n", rec.Spec.RecordedAt.Format(time.RFC3339))
	if len(rec.Spec.Actions) > 0 {
		fmt.Println("  actions:")
		for _, a := range rec.Spec.Actions {
			fmt.Printf("    - %s\n", a)
		}
	}
	if len(rec.Spec.Errors) > 0 {
		fmt.Println("  errors:")
		for _, e := range rec.Spec.Errors {
			fmt.Printf("    - %s\n", e)
		}
	}
}

func status(ctx context.Context, c client.Client, name string) error {
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAME	PHASE	NAMESPACE	TTL	EXPIRES"); err != nil {
		return err
	}
	if name != "" {
		var env platformv1alpha1.Environment
		if err := c.Get(ctx, client.ObjectKey{Name: name}, &env); err != nil {
			return err
		}
		if err := printStatusRow(tw, &env); err != nil {
			return err
		}
		return tw.Flush()
	}
	var list platformv1alpha1.EnvironmentList
	if err := c.List(ctx, &list); err != nil {
		return err
	}
	for i := range list.Items {
		if err := printStatusRow(tw, &list.Items[i]); err != nil {
			return err
		}
	}
	return tw.Flush()
}

func printStatusRow(tw *tabwriter.Writer, env *platformv1alpha1.Environment) error {
	expires := "-"
	if env.Status.ExpiresAt != nil {
		expires = env.Status.ExpiresAt.Format(time.RFC3339)
	}
	_, err := fmt.Fprintf(tw, "%s	%s	%s	%s	%s\n",
		env.Name, env.Status.Phase, env.Status.NamespaceName, env.Spec.TTL.Duration, expires)
	return err
}

func printActions(actions []planner.Action) {
	for _, a := range actions {
		fmt.Printf("  %-16s %s  (%s)\n", a.Type, a.Target, a.Reason)
	}
}
