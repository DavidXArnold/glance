package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/viper"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
)

// efficiencyFixture returns listers for one measured Deployment pod and one
// bare pod without metrics.
func efficiencyFixture() (clusterLister, *metricsCache) {
	controller := true
	web := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "ns", Name: "web-abc-1", Labels: map[string]string{"pod-template-hash": "abc"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web-abc", Controller: &controller}},
		},
		Spec: v1.PodSpec{Containers: []v1.Container{{Name: "app", Resources: v1.ResourceRequirements{
			Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse("1"), v1.ResourceMemory: resource.MustParse("1Gi")},
		}}}},
		Status: v1.PodStatus{Phase: v1.PodRunning},
	}
	bare := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "bare"}, Status: v1.PodStatus{Phase: v1.PodPending}}

	client := metricsfake.NewSimpleClientset()
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &metricsv1beta1.PodMetricsList{Items: []metricsv1beta1.PodMetrics{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "web-abc-1"},
			Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: v1.ResourceList{
				v1.ResourceCPU: resource.MustParse("100m"), v1.ResourceMemory: resource.MustParse("512Mi"),
			}}},
		}}}, nil
	})
	return apiLister{client: fake.NewClientset(web, bare)}, newMetricsCache(client, defaultMetricsMinInterval)
}

func TestRenderEfficiencyReport(t *testing.T) {
	lister, metrics := efficiencyFixture()
	report, err := collectEfficiencyReport(context.Background(), lister, metrics, "ns", core.GroupByWorkload)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := renderEfficiencyReport(&buf, &report, outputOptions{format: outputFormatTxt}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"deployment/web", "100m / 1.0", "10%", "900m", "50%", "512.00Mi", "cpu over",
		"pod/bare", usageNA, "TOTAL", "1 of 2 pods have no metrics",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("txt output lacks %q:\n%s", want, buf.String())
		}
	}

	buf.Reset()
	if err := renderEfficiencyReport(&buf, &report, outputOptions{format: outputFormatJSON}); err != nil {
		t.Fatal(err)
	}
	var decoded core.EfficiencyReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Rows) != 2 || decoded.Rows[0].CPUMillicores.Unused != 900 {
		t.Errorf("decoded JSON = %+v", decoded)
	}
	if strings.Contains(buf.String(), `"Findings": null`) {
		t.Error("JSON findings should be [] rather than null")
	}
}

// TestEfficiencyNeedsMetrics checks that the static command reports missing
// metrics instead of showing everything as unmeasured.
func TestEfficiencyNeedsMetrics(t *testing.T) {
	client := metricsfake.NewSimpleClientset()
	client.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("the server could not find the requested resource (get pods.metrics.k8s.io)")
	})
	_, err := collectEfficiencyReport(context.Background(), apiLister{client: fake.NewClientset()},
		newMetricsCache(client, 0), "ns", core.GroupByPod)
	if err == nil || !strings.Contains(err.Error(), "metrics-server") {
		t.Errorf("err = %v, want a metrics-server error", err)
	}
}

func TestParseEfficiencyFlags(t *testing.T) {
	if g, err := parseEfficiencyGroup("workloads"); err != nil || g != core.GroupByWorkload {
		t.Errorf("plural group: got %q, %v", g, err)
	}
	if _, err := parseEfficiencyGroup("node"); err == nil {
		t.Error("invalid --by should fail")
	}
	if _, err := parseEfficiencySort("status"); err == nil {
		t.Error("invalid --sort-by should fail")
	}
}

func TestFetchEfficiencyData(t *testing.T) {
	viper.Set("selector", "")
	lister, metrics := efficiencyFixture()
	tests := []struct {
		name      string
		mode      ViewMode
		namespace string
		want      []string // first column
	}{
		{"pods", ViewPods, "ns", []string{"web-abc-1", "bare"}},
		{"pods in all namespaces", ViewPods, "", []string{"ns/web-abc-1", "ns/bare"}},
		{"deployments only", ViewDeployments, "ns", []string{"web"}},
		{"namespaces", ViewNamespaces, "", []string{"ns"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &LiveState{
				lister: lister, metrics: metrics, mode: tt.mode, selectedNamespace: tt.namespace,
				showEfficiency: true, podLimit: 100, sortMode: SortByStatus,
			}
			header, rows, rowMetrics, err := fetchViewData(context.Background(), nil, state)
			if err != nil {
				t.Fatal(err)
			}
			if rowMetrics != nil {
				t.Error("efficiency rows should not get progress bars")
			}
			var got []string
			for _, r := range rows {
				if len(r) != len(header) {
					t.Errorf("row %v does not match header %v", r, header)
				}
				got = append(got, r[0])
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("rows = %v, want %v", got, tt.want)
			}
		})
	}

	// The toggle does not affect views without efficiency.
	if (&LiveState{showEfficiency: true, mode: ViewNodes}).efficiencyActive() {
		t.Error("efficiency should not apply to the nodes view")
	}
}

func TestEfficiencyColumnWidths(t *testing.T) {
	for _, by := range []core.EfficiencyGroup{core.GroupByPod, core.GroupByWorkload} {
		columns := 1 + len(efficiencyColumns(by))
		widths := efficiencyColumnWidths(168, columns)
		if len(widths) != columns {
			t.Fatalf("%s: %d widths for %d columns", by, len(widths), columns)
		}
		total := columns - 1 // separators
		for _, w := range widths {
			total += w
		}
		if total != 168 {
			t.Errorf("%s: widths %v fill %d of 168", by, widths, total)
		}
		if got := efficiencyColumnWidths(80, columns); got != nil {
			t.Errorf("%s: narrow terminal widths = %v, want nil", by, got)
		}
	}
}
