/*
Copyright 2025 David Arnold
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/spf13/viper"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

func TestTotalsKeepUnitCase(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	nm := NodeMap{"n1": {Status: nodeStatusReady}}
	cpu, mem := resource.MustParse("531m"), resource.MustParse("746Mi")
	capCPU, capMem := resource.MustParse("6"), resource.MustParse("12Gi")
	totals := &Totals{
		TotalUsageCPU: &cpu, TotalAllocatableCPU: &capCPU, TotalAllocatedCPUrequests: &cpu, TotalAllocatedCPULimits: &cpu,
		TotalUsageMemory: &mem, TotalAllocatableMemory: &capMem,
		TotalAllocatedMemoryRequests: &mem, TotalAllocatedMemoryLimits: &mem,
	}
	outputs := map[string]string{
		"txt":    captureOutput(func() { table(&nm, totals, nodeColumnsFor(outputOptions{format: outputFormatTxt})) }),
		"pretty": captureOutput(func() { _ = renderPretty(&nm, totals) }),
	}
	for name, out := range outputs {
		for _, want := range []string{"531m", "746.00Mi", "1 node "} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: missing %q in:\n%s", name, want, out)
			}
		}
		for _, bad := range []string{"531M", "746.00MI", "NODES"} {
			if strings.Contains(out, bad) {
				t.Errorf("%s: totals contain uppercased %q in:\n%s", name, bad, out)
			}
		}
	}
}

// Every line of the summary box must have the same width, however long the
// API server's host and the context name are.
func TestSummaryBoxStaysAligned(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	nm := NodeMap{"n1": {Status: nodeStatusReady}}
	q := resource.MustParse("1")
	totals := &Totals{
		ClusterInfo: ClusterInfo{
			Host:          "https://0123456789ABCDEF0123456789ABCDEF.gr7.us-east-1.eks.amazonaws.com",
			MasterVersion: "v1.35.11-eks-1234567",
			Context:       "arn:aws:eks:us-east-1:123456789012:cluster/" + strings.Repeat("long-", 20),
		},
		TotalUsageCPU: &q, TotalAllocatableCPU: &q, TotalAllocatedCPUrequests: &q,
		TotalUsageMemory: &q, TotalAllocatableMemory: &q, TotalAllocatedMemoryRequests: &q,
	}
	out := captureOutput(func() { printClusterSummary(&nm, totals) })
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if w := text.StringWidthWithoutEscSequences(line); w != getTerminalWidth() {
			t.Errorf("line is %d wide, want %d: %s", w, getTerminalWidth(), line)
		}
	}
	if !strings.Contains(out, totals.ClusterInfo.MasterVersion) {
		t.Errorf("version missing from:\n%s", out)
	}
}

func TestContextAndClusterHonorFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	kubeconfig := `apiVersion: v1
kind: Config
current-context: dev
contexts:
- {name: dev, context: {cluster: dev-cluster, user: u}}
- {name: prod, context: {cluster: prod-cluster, user: u}}
clusters:
- {name: dev-cluster, cluster: {server: "https://dev"}}
- {name: prod-cluster, cluster: {server: "https://prod"}}
users:
- {name: u, user: {}}
`
	if err := os.WriteFile(path, []byte(kubeconfig), 0600); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, context, cluster, wantContext, wantCluster string }{
		{"current context", "", "", "dev", "dev-cluster"},
		{"--context", "prod", "", "prod", "prod-cluster"},
		{"--cluster", "", "prod-cluster", "dev", "prod-cluster"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gc, err := NewGlanceConfig()
			if err != nil {
				t.Fatal(err)
			}
			*gc.configFlags.KubeConfig = path
			*gc.configFlags.Context = tt.context
			*gc.configFlags.ClusterName = tt.cluster
			gotContext, gotCluster := getContextAndCluster(gc)
			if gotContext != tt.wantContext || gotCluster != tt.wantCluster {
				t.Errorf("got %q, %q; want %q, %q", gotContext, gotCluster, tt.wantContext, tt.wantCluster)
			}
			if got := getClusterName(gc); got != tt.wantCluster {
				t.Errorf("getClusterName = %q, want %q", got, tt.wantCluster)
			}
		})
	}
}

func TestPodsWithoutMetricsShowUnknownUsage(t *testing.T) {
	pod := func(name string, phase v1.PodPhase) *v1.Pod {
		return &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name},
			Status:     v1.PodStatus{Phase: phase},
		}
	}
	pods := []*v1.Pod{
		pod("measured", v1.PodRunning), pod("unmeasured", v1.PodRunning), pod("done", v1.PodSucceeded),
	}
	measured := metricsv1beta1.PodMetrics{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "measured"},
		Containers: []metricsv1beta1.ContainerMetrics{{Usage: v1.ResourceList{v1.ResourceCPU: resource.MustParse("5m")}}},
	}
	rows := podSummaryRows(pods, &metricsv1beta1.PodMetricsList{Items: []metricsv1beta1.PodMetrics{measured}})

	var all []ResourceMetrics
	for i, want := range []string{"5m / 0", "n/a / 0", "0 / 0"} {
		cells, m := formatPodRow(&rows[i], &LiveState{})
		if cells[2] != want {
			t.Errorf("%s: CPU usage = %q, want %q", rows[i].Name, cells[2], want)
		}
		all = append(all, m)
	}
	// Unknown usage must not drag the averages down.
	if got := calculateSummaryStats(all).TotalItems; got != 2 {
		t.Errorf("summary counts %d pods, want 2", got)
	}

	noMetrics := processNamespacePods("ns", pods[1:], nil, &LiveState{})
	if got := noMetrics.row[2]; got != "n/a / 0" {
		t.Errorf("namespace without metrics: CPU usage = %q, want n/a", got)
	}
	empty := processNamespacePods("ns", nil, nil, &LiveState{})
	if got := empty.row[2]; got != "0 / 0" {
		t.Errorf("empty namespace: CPU usage = %q, want 0", got)
	}
}

func TestLiveDeploymentsRawAndSummary(t *testing.T) {
	client := fake.NewSimpleClientset(&appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web"},
		Spec: appsv1.DeploymentSpec{Template: v1.PodTemplateSpec{Spec: v1.PodSpec{Containers: []v1.Container{{
			Resources: v1.ResourceRequirements{Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse("1500m")}},
		}}}}},
	})
	for raw, want := range map[bool]string{true: "1500m / 0", false: "1.5 / 0"} {
		_, rows, metrics, err := fetchDeploymentData(context.Background(), client, "ns", raw)
		if err != nil {
			t.Fatal(err)
		}
		if rows[0][2] != want {
			t.Errorf("raw=%v: CPU = %q, want %q", raw, rows[0][2], want)
		}
		if got := calculateSummaryStats(metrics).TotalItems; got != 0 {
			t.Errorf("deployments have no usage, but the summary counts %d", got)
		}
	}
}
