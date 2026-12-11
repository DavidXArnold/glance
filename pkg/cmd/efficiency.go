package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	pt "github.com/jedib0t/go-pretty/v6/table"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/client-go/kubernetes"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

// efficiencyColumns returns the columns after the name, shared by the static
// and live efficiency views. Pod rows have no pod count.
func efficiencyColumns(by core.EfficiencyGroup) []string {
	if by == core.GroupByPod {
		return efficiencyResourceColumns
	}
	return append([]string{headerPods}, efficiencyResourceColumns...)
}

var efficiencyResourceColumns = []string{
	"CPU USED/REQ", "CPU EFF", "CPU UNUSED", "MEM USED/REQ", "MEM EFF", "MEM UNUSED", "FINDINGS",
}

// efficiencyFindingLabels are short forms of findings for table cells.
var efficiencyFindingLabels = map[string]string{
	core.FindingCPUOver:         "cpu over",
	core.FindingCPUUnder:        "cpu under",
	core.FindingCPUNearLimit:    "cpu near limit",
	core.FindingCPUNoRequest:    "cpu no request",
	core.FindingMemoryOver:      "mem over",
	core.FindingMemoryUnder:     "mem under",
	core.FindingMemoryNearLimit: "mem near limit",
	core.FindingMemoryNoRequest: "mem no request",
}

// NewEfficiencyCmd creates the static "glance efficiency" subcommand.
func NewEfficiencyCmd(gc *GlanceConfig) *cobra.Command {
	var allNamespaces bool
	var by, sortBy string
	cmd := &cobra.Command{
		Use:     "efficiency",
		Aliases: []string{"eff"},
		Short:   "Compare CPU and memory usage with requests",
		Long: `Show how much of their CPU and memory requests workloads actually use, the
most unused first.

Findings:
  over        uses under 20% of the request, with at least 100m CPU or 128Mi unused
  under       uses more than the request (by at least 10m CPU or 16Mi)
  near limit  a container uses at least 90% of its limit (CPU throttling, OOM kill)
  no request  a pod has no request for the resource

Usage is a snapshot from metrics-server, not a history: check peak usage
before changing requests. Pods without metrics yet (such as pending pods)
are counted but not compared, and finished pods are skipped.

Uses the kubeconfig context's namespace; pass -n to pick one or -A for all
namespaces. --selector and --field-selector filter pods. Supports
-o txt|pretty|json.`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			group, err := parseEfficiencyGroup(by)
			if err != nil {
				return err
			}
			order, err := parseEfficiencySort(sortBy)
			if err != nil {
				return err
			}

			rc, err := gc.configFlags.ToRESTConfig()
			if err != nil {
				return fmt.Errorf("failed to get kubernetes config: %w", err)
			}
			k8sClient, err := kubernetes.NewForConfig(rc)
			if err != nil {
				return fmt.Errorf("failed to create kubernetes client: %w", err)
			}
			metricsClient, err := metricsclientset.NewForConfig(rc)
			if err != nil {
				return fmt.Errorf("failed to create metrics client: %w", err)
			}

			report, err := collectEfficiencyReport(cmd.Context(), apiLister{client: k8sClient},
				newMetricsCache(metricsClient, defaultMetricsMinInterval),
				resolveNamespace(gc, allNamespaces), group)
			if err != nil {
				return err
			}
			report.Sort(order)
			return renderEfficiencyReport(os.Stdout, &report, viper.GetString("output"))
		},
	}

	addAllNamespacesFlag(cmd, &allNamespaces)
	cmd.Flags().StringVar(&by, "by", string(core.GroupByWorkload), "Group by: workload, pod, namespace")
	cmd.Flags().StringVar(&sortBy, "sort-by", string(core.EfficiencySortCPU),
		"Sort by: cpu (most unused CPU first), memory (most unused memory first), findings, name")
	return cmd
}

func parseEfficiencyGroup(s string) (core.EfficiencyGroup, error) {
	switch g := core.EfficiencyGroup(strings.TrimSuffix(s, "s")); g {
	case core.GroupByWorkload, core.GroupByPod, core.GroupByNamespace:
		return g, nil
	}
	return "", fmt.Errorf("invalid --by %q: use workload, pod, or namespace", s)
}

func parseEfficiencySort(s string) (core.EfficiencySort, error) {
	switch o := core.EfficiencySort(s); o {
	case core.EfficiencySortCPU, core.EfficiencySortMemory, core.EfficiencySortFindings, core.EfficiencySortName:
		return o, nil
	}
	return "", fmt.Errorf("invalid --sort-by %q: use cpu, memory, findings, or name", s)
}

// collectEfficiencyReport lists non-terminated pods (filtered by the selector
// flags) and their metrics, then builds the report.
func collectEfficiencyReport(
	ctx context.Context, lister clusterLister, metrics *metricsCache, namespace string, by core.EfficiencyGroup,
) (core.EfficiencyReport, error) {
	labelSelector, fieldSelector, err := getSelectors()
	if err != nil {
		return core.EfficiencyReport{}, err
	}
	// Unlike other views, this one means nothing without usage.
	podMetrics, err := metrics.PodMetrics(ctx, namespace)
	if err != nil {
		if isMetricsServerNotAvailable(err) {
			return core.EfficiencyReport{}, fmt.Errorf("metrics-server (metrics.k8s.io) is not available; " +
				"efficiency compares usage with requests and needs it")
		}
		return core.EfficiencyReport{}, fmt.Errorf("failed to get pod metrics: %w", err)
	}
	pods, err := lister.ListPods(ctx, namespace, labelSelector,
		fields.AndSelectors(fieldSelector, nonTerminatedPodSelector))
	if err != nil {
		return core.EfficiencyReport{}, fmt.Errorf("failed to list pods: %w", err)
	}
	return core.BuildEfficiencyReport(pods, podMetrics, by), nil
}

// renderEfficiencyReport writes the report as txt, pretty, or json.
func renderEfficiencyReport(w io.Writer, r *core.EfficiencyReport, output string) error {
	if output == outputFormatJSON {
		b, err := json.MarshalIndent(r, "", "\t")
		if err != nil {
			return fmt.Errorf("failed to render efficiency JSON output: %w", err)
		}
		_, err = fmt.Fprintln(w, string(b))
		return err
	}

	if len(r.Rows) == 0 {
		_, err := fmt.Fprintln(w, "No running or pending pods found.")
		return err
	}

	t := pt.NewWriter()
	t.SetOutputMirror(w)
	t.SetStyle(pt.StyleLight)
	if output == outputFormatPretty {
		t.SetStyle(pt.StyleRounded)
	}
	t.Style().Format.Footer = 0 // keep units such as "100m" and "Mi" as they are

	header := pt.Row{headerNamespace}
	footer := pt.Row{"TOTAL"}
	if r.GroupBy != core.GroupByNamespace {
		header = append(header, strings.ToUpper(string(r.GroupBy)))
		footer = append(footer, "")
	}
	for _, c := range efficiencyColumns(r.GroupBy) {
		header = append(header, c)
	}
	t.AppendHeader(header)

	raw := viper.GetBool("show-raw") || viper.GetBool("exact")
	for i := range r.Rows {
		e := &r.Rows[i]
		row := pt.Row{e.Namespace}
		switch r.GroupBy {
		case core.GroupByWorkload:
			row = append(row, strings.ToLower(e.Kind)+"/"+e.Name)
		case core.GroupByPod:
			row = append(row, e.Name)
		}
		t.AppendRow(appendCells(row, efficiencyCells(e, r.GroupBy, raw)))
	}
	t.AppendFooter(appendCells(footer, efficiencyCells(&r.Total, r.GroupBy, raw)))
	t.Render()

	if unmeasured := r.Total.Pods - r.Total.MeasuredPods; unmeasured > 0 {
		_, _ = fmt.Fprintf(w, "%d of %d pods have no metrics and are not compared.\n", unmeasured, r.Total.Pods)
	}
	return nil
}

func appendCells(row pt.Row, cells []string) pt.Row {
	for _, c := range cells {
		row = append(row, c)
	}
	return row
}

// efficiencyCells formats a row's efficiencyColumns.
func efficiencyCells(e *core.WorkloadEfficiency, by core.EfficiencyGroup, raw bool) []string {
	pods := fmt.Sprintf("%d", e.Pods)
	if e.MeasuredPods < e.Pods {
		pods = fmt.Sprintf("%d (%d measured)", e.Pods, e.MeasuredPods)
	}
	labels := make([]string, 0, len(e.Findings))
	for _, f := range e.Findings {
		labels = append(labels, efficiencyFindingLabels[f])
	}

	var cells []string
	if by != core.GroupByPod {
		cells = append(cells, pods)
	}
	cells = append(cells, resourceEfficiencyCells(&e.CPUMillicores, e.MeasuredPods > 0, func(v int64) string {
		q := resource.NewMilliQuantity(v, resource.DecimalSI)
		if raw {
			return q.String()
		}
		return formatMilliCPU(q)
	})...)
	cells = append(cells, resourceEfficiencyCells(&e.MemoryBytes, e.MeasuredPods > 0, func(v int64) string {
		q := resource.NewQuantity(v, resource.BinarySI)
		if raw {
			return q.String()
		}
		return formatBytes(q)
	})...)
	return append(cells, strings.Join(labels, ", "))
}

// resourceEfficiencyCells formats the used/requested, efficiency and unused
// cells of one resource.
func resourceEfficiencyCells(r *core.ResourceEfficiency, measured bool, format func(int64) string) []string {
	switch {
	case !measured:
		return []string{usageNA, usageNA, usageNA}
	case r.Percent == nil:
		return []string{format(r.UnrequestedUsage) + " / none", "—", "—"}
	default:
		return []string{
			format(r.Usage) + " / " + format(r.Requests),
			fmt.Sprintf("%.0f%%", *r.Percent),
			format(r.Unused),
		}
	}
}

// supportsEfficiency reports whether a live view can show efficiency.
func supportsEfficiency(mode ViewMode) bool {
	return mode == ViewNamespaces || mode == ViewPods || mode == ViewDeployments
}

// efficiencyActive reports whether the live view is showing efficiency.
func (s *LiveState) efficiencyActive() bool {
	return s.showEfficiency && supportsEfficiency(s.mode)
}

// fetchEfficiencyData builds the live efficiency rows for the current view.
func fetchEfficiencyData(ctx context.Context, state *LiveState) ([]string, [][]string, error) {
	namespace, group, name := state.selectedNamespace, core.GroupByPod, headerPod
	switch state.mode {
	case ViewNamespaces:
		namespace, group, name = "", core.GroupByNamespace, headerNamespace
	case ViewDeployments:
		group, name = core.GroupByWorkload, headerDeployment
	}

	pods, err := state.lister.ListPods(ctx, namespace, nil, nonTerminatedPodSelector)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list pods: %w", err)
	}
	var podMetrics *metricsv1beta1.PodMetricsList
	if podMetrics, err = state.metrics.PodMetrics(ctx, namespace); err != nil {
		// Without metrics every row shows n/a.
		log.Debugf("Failed to fetch pod metrics for efficiency: %v", err)
		podMetrics = nil
	}

	report := core.BuildEfficiencyReport(pods, podMetrics, group)
	report.Sort(liveEfficiencySort(state.sortMode))

	rows := make([][]string, 0, len(report.Rows))
	names := make([]string, 0, len(report.Rows))
	for i := range report.Rows {
		e := &report.Rows[i]
		if state.mode == ViewDeployments && e.Kind != "Deployment" {
			continue
		}
		if state.mode == ViewPods && state.podLimit > 0 && len(rows) >= state.podLimit {
			break
		}
		rowName := e.Name
		if namespace == "" && state.mode != ViewNamespaces {
			rowName = e.Namespace + "/" + e.Name
		}
		names = append(names, e.Name)
		rows = append(rows, append([]string{rowName}, efficiencyCells(e, group, state.showRawResources)...))
	}

	switch state.mode {
	case ViewNamespaces:
		state.namespaceList = names
		if state.selectedNamespaceIndex >= len(names) {
			state.selectedNamespaceIndex = 0
		}
	case ViewPods:
		state.totalPods = len(report.Rows)
	}
	return append([]string{name}, efficiencyColumns(group)...), rows, nil
}

// liveEfficiencySort maps live sort modes onto efficiency sort orders.
func liveEfficiencySort(mode SortMode) core.EfficiencySort {
	switch mode {
	case SortByName:
		return core.EfficiencySortName
	case SortByCPU:
		return core.EfficiencySortCPU
	case SortByMemory:
		return core.EfficiencySortMemory
	default:
		return core.EfficiencySortFindings
	}
}

// efficiencyColumnWidths sizes the live efficiency table so that the name and
// findings get the room the short numeric columns do not need. It returns nil
// (equal widths) when the terminal is too narrow.
func efficiencyColumnWidths(width, columns int) []int {
	middle := []int{19, 8, 10, 21, 8, 10}
	if columns == len(middle)+3 { // PODS column
		middle = append([]int{14}, middle...)
	}
	rest := width - columns + 1 // column separators
	for _, w := range middle {
		rest -= w
	}
	if columns != len(middle)+2 || rest < 30 {
		return nil
	}
	widths := append([]int{rest / 2}, middle...)
	return append(widths, rest-rest/2)
}
