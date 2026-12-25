/*
Copyright 2026 David Arnold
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
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	v1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/version"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
)

// glanceTestConfig returns a GlanceConfig whose kubeconfig has the current
// context "test-context" for the cluster "test-cluster", so that tests never
// read the user's kubeconfig.
func glanceTestConfig(t *testing.T, output outputOptions) *GlanceConfig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	const kubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: test-cluster
  cluster:
    server: https://test.example:6443
contexts:
- name: test-context
  context:
    cluster: test-cluster
    user: test-user
current-context: test-context
users:
- name: test-user
  user:
    token: test
`
	if err := os.WriteFile(path, []byte(kubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	gc, err := NewGlanceConfig()
	if err != nil {
		t.Fatal(err)
	}
	*gc.configFlags.KubeConfig = path
	gc.restConfig = &rest.Config{Host: "https://test.example:6443"}
	gc.output = output
	return gc
}

// glanceTestNode returns a Ready node with the given capacity and GPUs.
func glanceTestNode(name, cpu, mem string, gpus int64, labels map[string]string) *v1.Node {
	res := v1.ResourceList{v1.ResourceCPU: resource.MustParse(cpu), v1.ResourceMemory: resource.MustParse(mem)}
	if gpus > 0 {
		res[core.ResourceNvidiaGPU] = *resource.NewQuantity(gpus, resource.DecimalSI)
	}
	return &v1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels},
		Spec:       v1.NodeSpec{ProviderID: "aws:///us-east-1a/i-" + name},
		Status: v1.NodeStatus{
			Conditions:  []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionTrue}},
			Allocatable: res,
			Capacity:    res,
			NodeInfo:    v1.NodeSystemInfo{KubeletVersion: "v1.35.0"},
		},
	}
}

// glanceTestClient returns a fake clientset holding objects, whose server
// reports version v1.35.0-test.
func glanceTestClient(objects ...runtime.Object) *fake.Clientset {
	client := fake.NewClientset(objects...)
	client.Discovery().(*fakediscovery.FakeDiscovery).FakedServerVersion = &version.Info{GitVersion: "v1.35.0-test"}
	return client
}

// nodeMetricsClient returns a fake metrics client whose node metrics list
// fails with err or reports usage as node name → {cpu, memory}.
func nodeMetricsClient(err error, usage map[string][2]string) *metricsfake.Clientset {
	client := metricsfake.NewSimpleClientset()
	client.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		if err != nil {
			return true, nil, err
		}
		list := &metricsv1beta1.NodeMetricsList{}
		for name, u := range usage {
			list.Items = append(list.Items, metricsv1beta1.NodeMetrics{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Usage: v1.ResourceList{
					v1.ResourceCPU: resource.MustParse(u[0]), v1.ResourceMemory: resource.MustParse(u[1]),
				},
			})
		}
		return true, list, nil
	})
	return client
}

// failOn makes the clientset fail every verb request on resourceName with err.
func failOn(verb, resourceName string, err error) func(*fake.Clientset) {
	return func(c *fake.Clientset) {
		c.PrependReactor(verb, resourceName, func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, err
		})
	}
}

// captureStderr returns what fn writes to os.Stderr.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() {
		_ = w.Close()
		os.Stderr = old
	}()
	fn()
	_ = w.Close()
	os.Stderr = old
	return <-done
}

// runGlanceK8s runs GlanceK8s and returns its stdout, stderr and error.
func runGlanceK8s(t *testing.T, client *fake.Clientset, metrics *metricsfake.Clientset,
	output outputOptions) (stdout, stderr string, err error) {
	t.Helper()
	gc := glanceTestConfig(t, output)
	stderr = captureStderr(t, func() {
		stdout = captureOutput(func() {
			err = GlanceK8s(context.Background(), client, metrics, gc)
		})
	})
	return stdout, stderr, err
}

// GlanceK8s must return every failure as an error, without printing a
// partial report or exiting the process (#20, #23).
func TestGlanceK8sReturnsErrors(t *testing.T) {
	boom := errors.New("boom")
	notFound := k8serrors.NewNotFound(schema.GroupResource{Group: "metrics.k8s.io", Resource: "nodes"}, "")
	forbidden := k8serrors.NewForbidden(schema.GroupResource{Group: "metrics.k8s.io", Resource: "nodes"}, "",
		errors.New("no access"))
	node := glanceTestNode("n1", "4", "16Gi", 0, nil)

	for _, tt := range []struct {
		name           string
		objects        []runtime.Object
		setup          func(*fake.Clientset)
		metricsErr     error
		requireMetrics bool
		want           string
	}{
		{name: "node list fails", setup: failOn("list", "nodes", boom),
			want: "error getting Node list from host: boom"},
		{name: "no nodes", want: "test-cluster: No Nodes found"},
		{name: "server version fails", objects: []runtime.Object{node}, setup: failOn("get", "version", boom),
			want: "failed to get server version: boom"},
		{name: "pod list fails", objects: []runtime.Object{node}, setup: failOn("list", "pods", boom),
			want: "failed to list pods: boom"},
		{name: "metrics forbidden", objects: []runtime.Object{node}, metricsErr: forbidden,
			want: "failed to get node metrics: "},
		{name: "metrics required but missing", objects: []runtime.Object{node}, metricsErr: notFound,
			requireMetrics: true, want: "metrics-server (metrics.k8s.io) is not available"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetViper(t)
			viper.Set("require-metrics", tt.requireMetrics)
			client := glanceTestClient(tt.objects...)
			if tt.setup != nil {
				tt.setup(client)
			}

			stdout, _, err := runGlanceK8s(t, client, nodeMetricsClient(tt.metricsErr, nil),
				outputOptions{format: outputFormatJSON})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
			if stdout != "" {
				t.Errorf("printed a report despite the error:\n%s", stdout)
			}
		})
	}
}

// glanceTestCluster returns a CPU node in node group "general" and a GPU
// node, each running one pod.
func glanceTestCluster() []runtime.Object {
	cpuMem := func(cpu, mem string) v1.ResourceList {
		return v1.ResourceList{v1.ResourceCPU: resource.MustParse(cpu), v1.ResourceMemory: resource.MustParse(mem)}
	}
	gpuRequest := cpuMem("2", "8Gi")
	gpuRequest[core.ResourceNvidiaGPU] = resource.MustParse("2")
	return []runtime.Object{
		glanceTestNode("cpu-1", "4", "16Gi", 0, map[string]string{"eks.amazonaws.com/nodegroup": "general", "pool": "cpu"}),
		glanceTestNode("gpu-1", "8", "64Gi", 4, map[string]string{"pool": "gpu"}),
		fakePod("shop", "web", "cpu-1", nil, cpuMem("500m", "1Gi"), cpuMem("1", "2Gi")),
		fakePod("ml", "train", "gpu-1", nil, gpuRequest, gpuRequest),
	}
}

func TestGlanceK8sReportsCluster(t *testing.T) {
	resetViper(t)
	metrics := nodeMetricsClient(nil, map[string][2]string{"cpu-1": {"250m", "3Gi"}, "gpu-1": {"1500m", "10Gi"}})
	stdout, stderr, err := runGlanceK8s(t, glanceTestClient(glanceTestCluster()...), metrics,
		outputOptions{format: outputFormatJSON})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stderr != "" {
		t.Errorf("unexpected warnings:\n%s", stderr)
	}

	var snap core.Snapshot
	if err := json.Unmarshal([]byte(stdout), &snap); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	tot := snap.Totals
	for name, got := range map[string]*resource.Quantity{
		"cpu usage": tot.TotalUsageCPU, "cpu requests": tot.TotalAllocatedCPUrequests,
		"allocatable gpus": tot.TotalAllocatableGPU, "requested gpus": tot.TotalAllocatedGPURequests,
	} {
		if got == nil {
			t.Fatalf("%s missing from totals: %+v", name, tot)
		}
	}
	if tot.TotalUsageCPU.MilliValue() != 1750 || tot.TotalAllocatedCPUrequests.MilliValue() != 2500 ||
		tot.TotalAllocatableGPU.Value() != 4 || tot.TotalAllocatedGPURequests.Value() != 2 {
		t.Errorf("totals: usage %s, requests %s, gpus %s / %s", tot.TotalUsageCPU, tot.TotalAllocatedCPUrequests,
			tot.TotalAllocatedGPURequests, tot.TotalAllocatableGPU)
	}
	if tot.ClusterInfo.Host != "https://test.example:6443" || tot.ClusterInfo.MasterVersion != "v1.35.0-test" {
		t.Errorf("cluster info = %+v", tot.ClusterInfo)
	}
	if n := snap.Nodes["cpu-1"]; n == nil || n.NodeGroup != "general" || n.ProviderID != "aws:///us-east-1a/i-cpu-1" {
		t.Errorf("cpu-1 = %+v", n)
	}
	// GPU columns turn on by themselves when the cluster has GPUs.
	if !viper.GetBool("show-gpu") {
		t.Error("show-gpu was not enabled for a cluster with GPUs")
	}
}

func TestGlanceK8sSelectorAndTable(t *testing.T) {
	resetViper(t)
	viper.Set("selector", "pool=gpu")
	metrics := nodeMetricsClient(nil, map[string][2]string{"gpu-1": {"1500m", "10Gi"}})
	stdout, _, err := runGlanceK8s(t, glanceTestClient(glanceTestCluster()...), metrics,
		outputOptions{format: outputFormatTxt})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"context: test-context", "Version: v1.35.0-test", "gpu-1", "TOTALS", "1 node"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("txt output missing %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "cpu-1") {
		t.Errorf("the label selector did not filter out cpu-1:\n%s", stdout)
	}
}

// Without metrics-server, the node view still reports allocation, warns on
// stderr, and leaves usage out instead of reporting zero.
func TestGlanceK8sWithoutMetrics(t *testing.T) {
	resetViper(t)
	notFound := k8serrors.NewNotFound(schema.GroupResource{Group: "metrics.k8s.io", Resource: "nodes"}, "")
	stdout, stderr, err := runGlanceK8s(t, glanceTestClient(glanceTestCluster()...),
		nodeMetricsClient(notFound, nil), outputOptions{format: outputFormatJSON})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stderr, "Warning: metrics-server (metrics.k8s.io) is not available") {
		t.Errorf("missing warning on stderr: %q", stderr)
	}

	var snap core.Snapshot
	if err := json.Unmarshal([]byte(stdout), &snap); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if snap.Totals.TotalUsageCPU != nil || snap.Totals.TotalUsageMemory != nil {
		t.Errorf("usage should be unknown, got %v / %v", snap.Totals.TotalUsageCPU, snap.Totals.TotalUsageMemory)
	}
	if r := snap.Totals.TotalAllocatedCPUrequests; r == nil || r.MilliValue() != 2500 {
		t.Errorf("requests = %v, want 2500m", r)
	}
}

// RunE builds both clients from the kubeconfig and hands them to GlanceK8s;
// against a closed port, the node list fails and the error is returned.
func TestGlanceCmdReturnsClusterErrors(t *testing.T) {
	resetViper(t)
	cmd := NewGlanceCmd()
	cmd.SetArgs([]string{"--kubeconfig", unreachableKubeconfig(t), "--config", filepath.Join(t.TempDir(), "config"),
		"--request-timeout", "2s", "-o", "json"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "error getting Node list from host") {
		t.Fatalf("error = %v, want the node list failure", err)
	}
}
