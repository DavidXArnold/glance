package cmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

// NewPodsCmd creates the static "glance pods" subcommand.
func NewPodsCmd(gc *GlanceConfig) *cobra.Command {
	var allNamespaces bool
	var sortBy string
	cmd := &cobra.Command{
		Use:   "pods",
		Short: "Show pod-level resource usage (static view)",
		Long: `Display a static snapshot of pod-level resource requests, limits, and usage.

This mirrors the live Pods view but runs once and exits, suitable for scripting.
Uses the kubeconfig context's namespace; pass -n to pick one or -A for all namespaces.
Respects --selector and --field-selector. Supports -o txt|pretty|wide|json|yaml;
wide adds the QoS class, node and age, and --no-headers prints only the rows.`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Check the flags before contacting the cluster.
			opts, err := parseOutputOptions(cmd, staticOutputFormats)
			if err != nil {
				return err
			}
			order, err := parseStaticSort(sortBy)
			if err != nil {
				return err
			}

			// Resolve REST config to respect kube flags (context, namespace, etc.).
			rc, err := gc.configFlags.ToRESTConfig()
			if err != nil {
				return fmt.Errorf("failed to get kubernetes config: %w", err)
			}
			gc.restConfig = rc

			k8sClient, err := kubernetes.NewForConfig(gc.restConfig)
			if err != nil {
				return fmt.Errorf("failed to create kubernetes client: %w", err)
			}

			// Without a metrics client, usage shows as n/a.
			var metricsClient metricsclientset.Interface
			if mc, err := metricsclientset.NewForConfig(gc.restConfig); err != nil {
				log.Debugf("Failed to create metrics client for pods: %v", err)
			} else {
				metricsClient = mc
			}

			return runPods(cmd.Context(), cmd.OutOrStdout(), k8sClient, metricsClient,
				resolveNamespace(gc, allNamespaces), order, opts)
		},
	}

	addAllNamespacesFlag(cmd, &allNamespaces)
	addStaticSortFlag(cmd, &sortBy, "cpu and memory sort by usage")
	addNoHeadersFlag(cmd)
	return cmd
}

// runPods collects, sorts and prints the static pods view.
func runPods(
	ctx context.Context,
	w io.Writer,
	k8sClient kubernetes.Interface,
	metricsClient metricsclientset.Interface,
	namespace string,
	order staticSort,
	opts outputOptions,
) error {
	selector, fieldSelector, err := getSelectors()
	if err != nil {
		return err
	}
	rows, err := CollectPodStats(ctx, k8sClient, metricsClient, namespace, selector, fieldSelector)
	if err != nil {
		return fmt.Errorf("failed to collect pod stats: %w", err)
	}
	sortPodRows(rows, order)
	return renderPodsStatic(w, rows, opts)
}

// NewDeploymentsCmd creates the static "glance deployments" subcommand.
func NewDeploymentsCmd(gc *GlanceConfig) *cobra.Command {
	var allNamespaces bool
	var sortBy string
	cmd := &cobra.Command{
		Use:   "deployments",
		Short: "Show deployment-level resource usage (static view)",
		Long: `Display a static snapshot of deployment-level resource requests, limits, and replica status.

This mirrors the live Deployments view but runs once and exits.
Uses the kubeconfig context's namespace; pass -n to pick one or -A for all namespaces.
Respects --selector and --field-selector. Supports -o txt|pretty|wide|json|yaml;
wide adds the GPU column and age, and --no-headers prints only the rows.`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Check the flags before contacting the cluster.
			opts, err := parseOutputOptions(cmd, staticOutputFormats)
			if err != nil {
				return err
			}
			order, err := parseStaticSort(sortBy)
			if err != nil {
				return err
			}

			// Resolve REST config to respect kube flags (context, namespace, etc.).
			rc, err := gc.configFlags.ToRESTConfig()
			if err != nil {
				return fmt.Errorf("failed to get kubernetes config: %w", err)
			}
			gc.restConfig = rc

			k8sClient, err := kubernetes.NewForConfig(gc.restConfig)
			if err != nil {
				return fmt.Errorf("failed to create kubernetes client: %w", err)
			}

			return runDeployments(cmd.Context(), cmd.OutOrStdout(), k8sClient,
				resolveNamespace(gc, allNamespaces), order, opts)
		},
	}

	addAllNamespacesFlag(cmd, &allNamespaces)
	addStaticSortFlag(cmd, &sortBy, "cpu and memory sort by requests")
	addNoHeadersFlag(cmd)
	return cmd
}

// runDeployments collects, sorts and prints the static deployments view.
func runDeployments(
	ctx context.Context,
	w io.Writer,
	k8sClient kubernetes.Interface,
	namespace string,
	order staticSort,
	opts outputOptions,
) error {
	selector, fieldSelector, err := getSelectors()
	if err != nil {
		return err
	}
	rows, err := CollectDeploymentStats(ctx, k8sClient, namespace, selector, fieldSelector)
	if err != nil {
		return fmt.Errorf("failed to collect deployment stats: %w", err)
	}
	sortDeploymentRows(rows, order)
	return renderDeploymentsStatic(w, rows, opts)
}

// addAllNamespacesFlag adds kubectl's -A/--all-namespaces flag.
func addAllNamespacesFlag(cmd *cobra.Command, allNamespaces *bool) {
	cmd.Flags().BoolVarP(allNamespaces, "all-namespaces", "A", false,
		"List across all namespaces, overriding the kubeconfig context's namespace and -n")
}

// resolveNamespace returns the namespace a static view should query: all
// namespaces ("") with -A, otherwise -n or the kubeconfig context's
// namespace, which falls back to "default".
func resolveNamespace(gc *GlanceConfig, allNamespaces bool) string {
	if allNamespaces {
		return metav1.NamespaceAll
	}
	namespace, _, err := gc.configFlags.ToRawKubeConfigLoader().Namespace()
	if err != nil {
		log.Debugf("Failed to determine namespace, using %q: %v", metav1.NamespaceDefault, err)
		return metav1.NamespaceDefault
	}
	return namespace
}

// staticSort is a --sort-by order of the static pods and deployments views.
type staticSort string

const (
	staticSortNamespace staticSort = "namespace"
	staticSortName      staticSort = sortByName
	staticSortCPU       staticSort = sortByCPU
	staticSortMemory    staticSort = sortByMemory
	staticSortStatus    staticSort = sortByStatus
)

// addStaticSortFlag adds --sort-by to a static pods or deployments command.
// resourceNote says what cpu and memory sort by.
func addStaticSortFlag(cmd *cobra.Command, sortBy *string, resourceNote string) {
	cmd.Flags().StringVar(sortBy, "sort-by", string(staticSortNamespace),
		"Sort by: namespace, name, cpu, memory (highest first; "+resourceNote+"), "+
			"or status (unhealthy first)")
}

// parseStaticSort parses a --sort-by value. "mem" and "ns" are accepted as
// short forms, as in live mode.
func parseStaticSort(s string) (staticSort, error) {
	switch by := staticSort(strings.ToLower(strings.TrimSpace(s))); by {
	case "", "ns":
		return staticSortNamespace, nil
	case "mem":
		return staticSortMemory, nil
	case staticSortNamespace, staticSortName, staticSortCPU, staticSortMemory, staticSortStatus:
		return by, nil
	}
	return "", fmt.Errorf("invalid --sort-by %q: use namespace, name, cpu, memory, or status", s)
}

// rowOrder holds the values a static row is sorted by.
type rowOrder struct {
	namespace, name string
	healthy         bool
	// cpu (millicores) and memory (bytes) are -1 when unknown, so that rows
	// without metrics sort after every measured row.
	cpu, memory int64
}

// compareRows orders rows for a sort. Ties, and the namespace sort, order by
// namespace and then name, so the output is stable.
func compareRows(a, b rowOrder, by staticSort) int {
	var c int
	switch by {
	case staticSortName:
		c = cmp.Compare(a.name, b.name)
	case staticSortCPU:
		c = cmp.Compare(b.cpu, a.cpu)
	case staticSortMemory:
		c = cmp.Compare(b.memory, a.memory)
	case staticSortStatus:
		// Unhealthy rows first, then the busiest first, as in live mode.
		if a.healthy != b.healthy {
			if !a.healthy {
				return -1
			}
			return 1
		}
		c = cmp.Compare(b.cpu, a.cpu)
	}
	if c != 0 {
		return c
	}
	if c = cmp.Compare(a.namespace, b.namespace); c != 0 {
		return c
	}
	return cmp.Compare(a.name, b.name)
}

// podOrder returns a pod row's sort values: usage, and whether it is
// running or finished successfully.
func podOrder(r *PodSummaryRow) rowOrder {
	o := rowOrder{
		namespace: r.Namespace,
		name:      r.Name,
		healthy: r.Status == string(v1.PodRunning) || r.Status == podStatusCompleted ||
			r.Status == string(v1.PodSucceeded),
		cpu:    -1,
		memory: -1,
	}
	if !r.NoUsage {
		o.cpu, o.memory = milliValue(r.CPUUsage), quantityValue(r.MemUsage)
	}
	return o
}

// deploymentOrder returns a deployment row's sort values: requests, and
// whether every replica is ready.
func deploymentOrder(r *DeploymentSummaryRow) rowOrder {
	return rowOrder{
		namespace: r.Namespace,
		name:      r.Name,
		healthy:   r.Ready >= r.Replicas,
		cpu:       milliValue(r.CPUReq),
		memory:    quantityValue(r.MemReq),
	}
}

// sortPodRows sorts pod rows in place.
func sortPodRows(rows []PodSummaryRow, by staticSort) {
	slices.SortStableFunc(rows, func(a, b PodSummaryRow) int {
		return compareRows(podOrder(&a), podOrder(&b), by)
	})
}

// sortDeploymentRows sorts deployment rows in place.
func sortDeploymentRows(rows []DeploymentSummaryRow, by staticSort) {
	slices.SortStableFunc(rows, func(a, b DeploymentSummaryRow) int {
		return compareRows(deploymentOrder(&a), deploymentOrder(&b), by)
	})
}

// milliValue returns q in thousandths, or 0 when q is nil.
func milliValue(q *resource.Quantity) int64 {
	if q == nil {
		return 0
	}
	return q.MilliValue()
}
