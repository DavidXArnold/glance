package cmd

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
)

// tuiRes returns a CPU and memory resource list.
func tuiRes(cpu, mem string) v1.ResourceList {
	return v1.ResourceList{v1.ResourceCPU: resource.MustParse(cpu), v1.ResourceMemory: resource.MustParse(mem)}
}

// tuiTestNode returns a two-day-old node with 4 CPUs and 16Gi of memory and
// a kind provider ID, which needs no cloud API.
func tuiTestNode(name string, ready bool, labels map[string]string) *v1.Node {
	status := v1.ConditionTrue
	if !ready {
		status = v1.ConditionFalse
	}
	capacity := tuiRes("4", "16Gi")
	return &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Labels: labels, CreationTimestamp: metav1.NewTime(time.Now().Add(-48 * time.Hour)),
		},
		Spec: v1.NodeSpec{ProviderID: "kind://docker/test/" + name},
		Status: v1.NodeStatus{
			Conditions:  []v1.NodeCondition{{Type: v1.NodeReady, Status: status}},
			Allocatable: capacity,
			Capacity:    capacity,
			NodeInfo:    v1.NodeSystemInfo{KubeletVersion: "v1.35.0"},
		},
	}
}

// tuiTestCluster returns a lister and metrics for three nodes:
//   - node-a: Ready, EKS spot node group "general", using 95% of its CPU
//   - node-b: Ready, GKE on-demand pool "batch", using 25%
//   - node-c: NotReady, without metrics
//
// Namespace "web" has two running pods on node-a (frontend-1 using 95% of its
// CPU limit and 75% of its memory limit, frontend-2 10% and 25%), "jobs" a
// running pod on node-b (50% and 50%) and a pending pod without metrics, and
// "empty" has none.
func tuiTestCluster() (clusterLister, *metricsCache) {
	pending := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "jobs", Name: "batch-2"},
		Spec: v1.PodSpec{Containers: []v1.Container{{
			Name: "app", Resources: v1.ResourceRequirements{Requests: tuiRes("1", "1Gi")},
		}}},
		Status: v1.PodStatus{Phase: v1.PodPending},
	}
	objects := []runtime.Object{
		tuiTestNode("node-a", true, map[string]string{
			"eks.amazonaws.com/nodegroup": "general", "eks.amazonaws.com/capacityType": "spot", labelRegion: "us-east-1",
		}),
		tuiTestNode("node-b", true, map[string]string{
			"cloud.google.com/gke-nodepool": "batch", "cloud.google.com/gke-spot": "false",
		}),
		tuiTestNode("node-c", false, nil),
		&v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "web"}},
		&v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "jobs"}},
		&v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "empty"}},
		fakePod("web", "frontend-1", "node-a", nil, tuiRes("1", "1Gi"), tuiRes("2", "2Gi")),
		fakePod("web", "frontend-2", "node-a", nil, tuiRes("500m", "512Mi"), tuiRes("1", "1Gi")),
		fakePod("jobs", "batch-1", "node-b", nil, tuiRes("2", "4Gi"), tuiRes("2", "4Gi")),
		pending,
	}

	metrics := metricsfake.NewSimpleClientset()
	metrics.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &metricsv1beta1.NodeMetricsList{Items: []metricsv1beta1.NodeMetrics{
			{ObjectMeta: metav1.ObjectMeta{Name: "node-a"}, Usage: tuiRes("3800m", "8Gi")},
			{ObjectMeta: metav1.ObjectMeta{Name: "node-b"}, Usage: tuiRes("1", "4Gi")},
		}}, nil
	})
	usage := func(ns, name, cpu, mem string) metricsv1beta1.PodMetrics {
		return metricsv1beta1.PodMetrics{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: tuiRes(cpu, mem)}},
		}
	}
	metrics.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		var items []metricsv1beta1.PodMetrics
		for _, m := range []metricsv1beta1.PodMetrics{
			usage("web", "frontend-1", "1900m", "1536Mi"),
			usage("web", "frontend-2", "100m", "256Mi"),
			usage("jobs", "batch-1", "1", "2Gi"),
		} {
			if ns := action.GetNamespace(); ns == "" || ns == m.Namespace {
				items = append(items, m)
			}
		}
		return true, &metricsv1beta1.PodMetricsList{Items: items}, nil
	})
	return apiLister{client: fake.NewClientset(objects...)}, newMetricsCache(metrics, defaultMetricsMinInterval)
}

// newTestTUIState returns the state the TUI starts with over tuiTestCluster,
// at 160x40, with config writes going to a temporary file.
func newTestTUIState(t *testing.T) *TUIState {
	t.Helper()
	isolateConfig(t)
	lister, metrics := tuiTestCluster()
	state := newTUIState(context.Background(), lister, metrics, nil, tuiOptions{
		refreshInterval: 2 * time.Second,
		nodeLimit:       defaultNodeLimit,
		podLimit:        defaultPodLimit,
		maxConcurrent:   defaultMaxConcurrent,
		sortMode:        SortByStatus,
	})
	state.termWidth, state.termHeight = 160, 40
	return state
}

// column returns column i of each row.
func column(rows [][]string, i int) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row[i])
	}
	return out
}

func TestFetchNodeData(t *testing.T) {
	ctx := context.Background()
	state := newTestTUIState(t)

	header, rows, metrics, err := fetchNodeData(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	wantHeader := []string{headerNode, headerStatus, "CPU ALLOCATED/CAPACITY", "CPU USAGE/CAPACITY",
		"MEMORY ALLOCATED/CAPACITY", "MEMORY USAGE/CAPACITY", headerPods}
	if !slices.Equal(header, wantHeader) {
		t.Errorf("header = %q, want %q", header, wantHeader)
	}
	// Status sort: NotReady first, then the busiest.
	if got := column(rows, 0); !slices.Equal(got, []string{"node-c", "node-a", "node-b"}) {
		t.Errorf("nodes by status = %q", got)
	}
	if rows[0][1] != statusNotReady+" "+nodeStatusNotReady || rows[1][1] != statusReady+" "+nodeStatusReady {
		t.Errorf("status cells = %q, %q", rows[0][1], rows[1][1])
	}
	if !strings.HasPrefix(rows[0][3], usageNA) || !metrics[0].NoUsage {
		t.Errorf("node-c has no metrics but shows usage %q (NoUsage %v)", rows[0][3], metrics[0].NoUsage)
	}
	if rows[1][3] != "3.8 / 4.0" || rows[1][6] != "2" {
		t.Errorf("node-a usage and pods = %q, %q", rows[1][3], rows[1][6])
	}
	if state.totalNodes != 3 {
		t.Errorf("totalNodes = %d, want 3", state.totalNodes)
	}

	// Optional columns, and the node limit.
	state.showNodeVersion, state.showNodeAge, state.showNodeGroup, state.showGPU = true, true, true, true
	state.nodeLimit = 2
	header, rows, _, err = fetchNodeData(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"VERSION", headerAge, "NODE GROUP/POOL", "GPU REQ/ALLOC", headerGPUModel} {
		if !slices.Contains(header, h) {
			t.Errorf("header %q lacks %s", header, h)
		}
	}
	if len(rows) != 2 || state.totalNodes != 3 {
		t.Errorf("limit 2 shows %d of %d nodes", len(rows), state.totalNodes)
	}
	if rows[1][2] != "v1.35.0" || rows[1][3] != "2d0hr" || rows[1][4] != "general" {
		t.Errorf("node-a version, age, group = %q", rows[1][2:5])
	}

	// Filters match the node group or pool, and the capacity type.
	state.showNodeVersion, state.showNodeAge, state.showNodeGroup, state.showGPU = false, false, false, false
	state.nodeLimit = 0
	for _, tt := range []struct {
		group, capacity string
		want            []string
	}{
		{"GEN", "", []string{"node-a"}},
		{"", "on_demand", []string{"node-b"}},
		{"batch", "spot", nil},
	} {
		state.filterNodeGroup, state.filterCapacityType = tt.group, tt.capacity
		if _, rows, _, err = fetchNodeData(ctx, state); err != nil {
			t.Fatal(err)
		}
		if got := column(rows, 0); !slices.Equal(got, tt.want) || state.totalNodes != len(tt.want) {
			t.Errorf("filter %q/%q = %q (total %d), want %q", tt.group, tt.capacity, got, state.totalNodes, tt.want)
		}
	}

	// Cloud columns come from the provider ID and labels; a kind node needs
	// no cloud API.
	state.filterNodeGroup, state.filterCapacityType = "", ""
	viper.Set("show-cloud-provider", true)
	state.showCloudInfo = true
	state.sortMode = SortByName
	header, rows, _, err = fetchNodeData(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if got := header[len(header)-4:]; !slices.Equal(got, []string{"PROVIDER", "REGION", "INSTANCE TYPE", "CAPACITY"}) {
		t.Errorf("cloud header = %q", got)
	}
	if got := rows[0][len(rows[0])-4:]; rows[0][0] != "node-a" || !slices.Equal(got, []string{"KIND", "us-east-1", "", "SPOT"}) {
		t.Errorf("%s cloud cells = %q", rows[0][0], got)
	}
}

func TestFetchPodData(t *testing.T) {
	ctx := context.Background()
	state := newTestTUIState(t)

	header, rows, metrics, err := fetchPodData(ctx, "web", state)
	if err != nil {
		t.Fatal(err)
	}
	wantHeader := []string{headerPod, headerCPURequests, headerCPUUsage, headerMemoryRequests, headerMemoryUsage, headerStatus}
	if !slices.Equal(header, wantHeader) {
		t.Errorf("header = %q, want %q", header, wantHeader)
	}
	if got := column(rows, 0); !slices.Equal(got, []string{"frontend-1", "frontend-2"}) {
		t.Errorf("web pods = %q", got)
	}
	if rows[0][2] != "1.9 / 2.0" || rows[0][5] != statusRunning+" Running" || metrics[0].CPUUsage != 1.9 {
		t.Errorf("frontend-1 = %q, metrics %+v", rows[0], metrics[0])
	}
	if state.totalPods != 2 {
		t.Errorf("totalPods = %d, want 2", state.totalPods)
	}

	// All namespaces, limited to two pods, with the GPU column before STATUS:
	// the pending pod first, then the busiest.
	state.podLimit, state.showGPU = 2, true
	header, rows, _, err = fetchPodData(ctx, "", state)
	if err != nil {
		t.Fatal(err)
	}
	if header[5] != headerGPURequests || header[6] != headerStatus {
		t.Errorf("header = %q", header)
	}
	if got := column(rows, 0); !slices.Equal(got, []string{"batch-2", "frontend-1"}) || state.totalPods != 4 {
		t.Errorf("pods by status = %q of %d", got, state.totalPods)
	}
	if !strings.HasPrefix(rows[0][2], usageNA) || rows[0][6] != statusPending+" Pending" {
		t.Errorf("pending pod = %q", rows[0])
	}

	state.sortMode = SortByMemory
	if _, rows, _, err = fetchPodData(ctx, "", state); err != nil {
		t.Fatal(err)
	}
	if got := column(rows, 0); !slices.Equal(got, []string{"frontend-1", "batch-1"}) {
		t.Errorf("pods by memory = %q", got)
	}
}

func TestFetchNamespaceData(t *testing.T) {
	ctx := context.Background()
	state := newTestTUIState(t)
	state.selectedNamespaceIndex = 5 // out of range: reset to the first

	header, rows, metrics, err := fetchNamespaceData(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if header[0] != headerNamespace || header[len(header)-1] != headerPods {
		t.Errorf("header = %q", header)
	}
	if got := column(rows, 0); !slices.Equal(got, []string{"empty", "jobs", "web"}) {
		t.Errorf("namespaces = %q", got)
	}
	if got := column(rows, 5); !slices.Equal(got, []string{"0", "2", "2"}) {
		t.Errorf("pod counts = %q", got)
	}
	if !slices.Equal(state.namespaceList, []string{"empty", "jobs", "web"}) || state.selectedNamespaceIndex != 0 {
		t.Errorf("namespaceList = %q, index %d", state.namespaceList, state.selectedNamespaceIndex)
	}
	if rows[2][2] != "2.0 / 3.0" || metrics[2].NoUsage {
		t.Errorf("web CPU usage = %q (NoUsage %v)", rows[2][2], metrics[2].NoUsage)
	}

	// CPU sort: web uses 67% of its limits, jobs 50%.
	state.sortMode, state.showGPU = SortByCPU, true
	header, rows, _, err = fetchNamespaceData(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if got := column(rows, 0); !slices.Equal(got, []string{"web", "jobs", "empty"}) {
		t.Errorf("namespaces by cpu = %q", got)
	}
	if header[len(header)-1] != headerGPURequests || rows[0][len(rows[0])-1] != "—" {
		t.Errorf("GPU column = %q / %q", header[len(header)-1], rows[0][len(rows[0])-1])
	}

	// Without metrics, no namespace can be summarized, and usage is n/a
	// except in a namespace without pods.
	failing := metricsfake.NewSimpleClientset()
	failing.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("metrics unavailable")
	})
	state.metrics = newMetricsCache(failing, defaultMetricsMinInterval)
	_, rows, metrics, err = fetchNamespaceData(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		if !metrics[i].NoUsage || (rows[i][5] != "0") != strings.HasPrefix(rows[i][2], usageNA) {
			t.Errorf("%s without metrics = %q (NoUsage %v)", rows[i][0], rows[i][2], metrics[i].NoUsage)
		}
	}
}

// TestFetchViewData checks that each view mode gets its own table.
func TestFetchViewData(t *testing.T) {
	ctx := context.Background()
	state := newTestTUIState(t)
	state.selectedNamespace = "web"
	k8sClient := fake.NewClientset()

	for _, tt := range []struct {
		mode       ViewMode
		efficiency bool
		first      string
	}{
		{ViewNodes, false, headerNode},
		{ViewNamespaces, false, headerNamespace},
		{ViewPods, false, headerPod},
		{ViewDeployments, false, headerDeployment},
		{ViewGPUs, false, "NAME"},
		{ViewPods, true, headerPod},
		{ViewNodes, true, headerNode}, // the nodes view has no efficiency table
	} {
		state.mode, state.showEfficiency = tt.mode, tt.efficiency
		header, _, metrics, err := fetchViewData(ctx, k8sClient, state)
		if err != nil {
			t.Fatalf("%s: %v", getModeString(tt.mode), err)
		}
		if header[0] != tt.first {
			t.Errorf("%s (efficiency %v) header = %q", getModeString(tt.mode), tt.efficiency, header)
		}
		if state.efficiencyActive() && metrics != nil {
			t.Errorf("efficiency rows have no bar metrics, got %d", len(metrics))
		}
	}
	if state.mode = ViewMode(99); getModeString(state.mode) != "UNKNOWN" {
		t.Error("unknown mode should be UNKNOWN")
	}
	if header, data, metrics, err := fetchViewData(ctx, k8sClient, state); header != nil || data != nil || metrics != nil || err != nil {
		t.Errorf("unknown mode fetched %q", header)
	}
}

// apiCalls lists the requests a fake clientset recorded, as sorted
// "verb resource" strings such as "list pods".
func apiCalls(actions []k8stesting.Action) []string {
	var calls []string
	for _, a := range actions {
		calls = append(calls, a.GetVerb()+" "+a.GetResource().Resource)
	}
	slices.Sort(calls)
	return calls
}

// waitForWatches waits until every informer that listed a resource has also
// started watching it. Start returns once the lists have synced, and each
// informer opens its watch a moment later; counting requests before then can
// catch that watch.
func waitForWatches(t *testing.T, client *fake.Clientset) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		listed, watched := map[string]bool{}, map[string]bool{}
		for _, a := range client.Actions() {
			switch a.GetVerb() {
			case "list":
				listed[a.GetResource().Resource] = true
			case "watch":
				watched[a.GetResource().Resource] = true
			}
		}
		if len(listed) > 0 && maps.Equal(listed, watched) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("informers listed %v but are watching only %v", listed, watched)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestTUIRefreshAPICalls pins the API calls each view makes per refresh, on a
// cluster of 20 nodes and 3 namespaces. With the watch cache only the
// Deployments view calls the Kubernetes API. Without it (--watch-cache=false)
// a refresh lists each kind of object once, never once per node or namespace.
// Metrics are fetched once and then reused within the cache interval. These
// numbers are what the TUI costs the API server on a large cluster: change
// them on purpose, not to make the test pass.
func TestTUIRefreshAPICalls(t *testing.T) {
	ctx := context.Background()
	client := fake.NewClientset(syntheticCluster(20, 5, 3)...)
	cache := NewWatchCache(client)
	if err := cache.Start(ctx, 30*time.Second); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(cache.Stop)
	waitForWatches(t, client)

	nodesAndPods := []string{"list nodes", "list pods"}
	pods := []string{"list pods"}
	views := []struct {
		name       string
		mode       ViewMode
		efficiency bool
		cached     []string // Kubernetes API calls per refresh with the watch cache
		uncached   []string // and without it
		metrics    []string // metrics API calls on the first refresh only
	}{
		{"nodes", ViewNodes, false, nil, nodesAndPods, []string{"list nodes"}},
		{"namespaces", ViewNamespaces, false, nil, []string{"list namespaces", "list pods"}, pods},
		{"pods", ViewPods, false, nil, pods, pods},
		{"deployments", ViewDeployments, false, []string{"list deployments"}, []string{"list deployments"}, nil},
		{"gpus", ViewGPUs, false, nil, nodesAndPods, nil},
		{"namespace efficiency", ViewNamespaces, true, nil, pods, pods},
		{"pod efficiency", ViewPods, true, nil, pods, pods},
		{"deployment efficiency", ViewDeployments, true, nil, pods, pods},
	}
	for _, useCache := range []bool{true, false} {
		var lister clusterLister = cache
		if !useCache {
			lister = apiLister{client: client}
		}
		for _, v := range views {
			t.Run(v.name+map[bool]string{true: "/watch cache", false: "/no watch cache"}[useCache], func(t *testing.T) {
				metricsClient := metricsfake.NewSimpleClientset()
				state := &TUIState{
					lister:         lister,
					metrics:        newMetricsCache(metricsClient, defaultMetricsMinInterval),
					maxConcurrent:  defaultMaxConcurrent,
					nodeLimit:      defaultNodeLimit,
					podLimit:       defaultPodLimit,
					sortMode:       SortByStatus,
					showBars:       true,
					mode:           v.mode,
					showEfficiency: v.efficiency,
				}
				wantKube := v.uncached
				if useCache {
					wantKube = v.cached
				}
				for refresh := 1; refresh <= 2; refresh++ {
					client.ClearActions()
					metricsClient.ClearActions()
					if _, _, _, err := fetchViewData(ctx, client, state); err != nil {
						t.Fatalf("refresh %d: %v", refresh, err)
					}
					if got := apiCalls(client.Actions()); !slices.Equal(got, wantKube) {
						t.Errorf("refresh %d: Kubernetes API calls = %q, want %q", refresh, got, wantKube)
					}
					wantMetrics := v.metrics
					if refresh > 1 {
						wantMetrics = nil
					}
					if got := apiCalls(metricsClient.Actions()); !slices.Equal(got, wantMetrics) {
						t.Errorf("refresh %d: metrics API calls = %q, want %q", refresh, got, wantMetrics)
					}
				}
			})
		}
	}
}
