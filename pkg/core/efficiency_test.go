package core

import (
	"slices"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

func resources(cpu, memory string) v1.ResourceList {
	list := v1.ResourceList{}
	if cpu != "" {
		list[v1.ResourceCPU] = resource.MustParse(cpu)
	}
	if memory != "" {
		list[v1.ResourceMemory] = resource.MustParse(memory)
	}
	return list
}

func effPod(name string, requests, limits v1.ResourceList, ownerKind, ownerName, hash string) *v1.Pod {
	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name, Labels: map[string]string{}},
		Spec: v1.PodSpec{Containers: []v1.Container{{
			Name: "app", Resources: v1.ResourceRequirements{Requests: requests, Limits: limits},
		}}},
		Status: v1.PodStatus{Phase: v1.PodRunning},
	}
	if hash != "" {
		pod.Labels["pod-template-hash"] = hash
	}
	if ownerKind != "" {
		controller := true
		pod.OwnerReferences = []metav1.OwnerReference{{Kind: ownerKind, Name: ownerName, Controller: &controller}}
	}
	return pod
}

func usageList(usage map[string]v1.ResourceList) *metricsv1beta1.PodMetricsList {
	list := &metricsv1beta1.PodMetricsList{}
	for name, u := range usage {
		list.Items = append(list.Items, metricsv1beta1.PodMetrics{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name},
			Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: u}},
		})
	}
	return list
}

func TestEfficiencyFindings(t *testing.T) {
	tests := []struct {
		name                    string
		requests, limits, usage v1.ResourceList
		want                    []string
	}{
		{"healthy", resources("500m", "512Mi"), nil, resources("250m", "300Mi"), nil},
		{"over", resources("1", "1Gi"), nil, resources("100m", "100Mi"), []string{FindingCPUOver, FindingMemoryOver}},
		{"over but tiny", resources("50m", "64Mi"), nil, resources("1m", "2Mi"), nil},
		{"under", resources("100m", "100Mi"), nil, resources("200m", "200Mi"), []string{FindingCPUUnder, FindingMemoryUnder}},
		{"under but tiny", resources("1m", "1Mi"), nil, resources("5m", "5Mi"), nil},
		{
			"near limit", resources("500m", "512Mi"), resources("500m", "512Mi"), resources("460m", "500Mi"),
			[]string{FindingCPUNearLimit, FindingMemoryNearLimit},
		},
		{"no request", nil, nil, resources("10m", "10Mi"), []string{FindingCPUNoRequest, FindingMemoryNoRequest}},
		{"no memory request", resources("100m", ""), nil, resources("50m", "10Mi"), []string{FindingMemoryNoRequest}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := effPod("p", tt.requests, tt.limits, "", "", "")
			r := BuildEfficiencyReport([]*v1.Pod{pod}, usageList(map[string]v1.ResourceList{"p": tt.usage}), GroupByPod)
			if !slices.Equal(r.Rows[0].Findings, tt.want) {
				t.Errorf("findings = %v, want %v", r.Rows[0].Findings, tt.want)
			}
		})
	}
}

// TestEfficiencyNearLimitPerContainer checks that limits are compared per
// container: one near its own limit counts even if the pod's total is low.
func TestEfficiencyNearLimitPerContainer(t *testing.T) {
	pod := effPod("p", resources("", "100Mi"), resources("", "100Mi"), "", "", "")
	pod.Spec.Containers = append(pod.Spec.Containers, v1.Container{
		Name: "big", Resources: v1.ResourceRequirements{Requests: resources("", "1Gi"), Limits: resources("", "1Gi")},
	})
	m := usageList(map[string]v1.ResourceList{"p": resources("", "95Mi")})
	m.Items[0].Containers = append(m.Items[0].Containers,
		metricsv1beta1.ContainerMetrics{Name: "big", Usage: resources("", "300Mi")})

	r := BuildEfficiencyReport([]*v1.Pod{pod}, m, GroupByPod)
	if !slices.Contains(r.Rows[0].Findings, FindingMemoryNearLimit) {
		t.Errorf("findings = %v, want %s", r.Rows[0].Findings, FindingMemoryNearLimit)
	}
}

func TestEfficiencyAggregation(t *testing.T) {
	req := resources("500m", "")
	pending := effPod("pending", req, nil, "ReplicaSet", "web-abc", "abc")
	pending.Status.Phase = v1.PodPending
	done := effPod("done", req, nil, "Job", "migrate", "")
	done.Status.Phase = v1.PodSucceeded
	pods := []*v1.Pod{
		effPod("old", req, nil, "ReplicaSet", "web-abc", "abc"), // busy: above its request
		effPod("new", req, nil, "ReplicaSet", "web-def", "def"), // idle, other revision
		effPod("noreq", nil, nil, "ReplicaSet", "web-def", "def"),
		pending, done,
		effPod("db-0", req, nil, "StatefulSet", "db", ""),
		effPod("bare", req, nil, "", "", ""),
	}
	usage := usageList(map[string]v1.ResourceList{
		"old": resources("700m", ""), "new": resources("100m", ""), "noreq": resources("50m", ""),
		"done": resources("1m", ""), "db-0": resources("250m", ""), "bare": resources("250m", ""),
	})
	r := BuildEfficiencyReport(pods, usage, GroupByWorkload)

	got := map[string]*WorkloadEfficiency{}
	for i := range r.Rows {
		got[r.Rows[i].Kind+"/"+r.Rows[i].Name] = &r.Rows[i]
	}
	if len(got) != 3 || got["StatefulSet/db"] == nil || got["Pod/bare"] == nil {
		t.Fatalf("rows = %v, want Deployment/web, StatefulSet/db and Pod/bare", got)
	}
	web := got["Deployment/web"]
	if web == nil {
		t.Fatal("both ReplicaSet revisions should be grouped as Deployment/web")
	}
	if web.Pods != 4 || web.MeasuredPods != 3 {
		t.Errorf("pods = %d (%d measured), want 4 (3 measured)", web.Pods, web.MeasuredPods)
	}
	c := web.CPUMillicores
	// The pending pod's request is not waste, the pod without a request does
	// not inflate efficiency, and the busy pod does not hide the idle one.
	if c.Usage != 800 || c.Requests != 1000 || c.Unused != 400 || c.UnrequestedUsage != 50 {
		t.Errorf("cpu = %+v, want usage 800, requests 1000, unused 400, unrequested 50", c)
	}
	if c.Percent == nil || *c.Percent != 80 {
		t.Errorf("percent = %v, want 80", c.Percent)
	}
	if r.Total.CPUMillicores.Requests != 2000 || r.Total.Pods != 6 {
		t.Errorf("total = %+v", r.Total)
	}
	if r.Rows[0].Name != "web" {
		t.Errorf("first row = %s, want web (most unused CPU)", r.Rows[0].Name)
	}

	// One namespace row, and no metrics at all means nothing measured.
	ns := BuildEfficiencyReport(pods, nil, GroupByNamespace)
	if len(ns.Rows) != 1 || ns.Rows[0].MeasuredPods != 0 || ns.Rows[0].CPUMillicores.Percent != nil {
		t.Errorf("namespace rows without metrics = %+v", ns.Rows)
	}
}

// TestEfficiencyWorkloadOwner checks that a ReplicaSet that does not belong
// to a Deployment keeps its own name.
func TestEfficiencyWorkloadOwner(t *testing.T) {
	kind, name := podWorkload(effPod("p", nil, nil, "ReplicaSet", "standalone", ""))
	if kind != "ReplicaSet" || name != "standalone" {
		t.Errorf("got %s/%s, want ReplicaSet/standalone", kind, name)
	}
}
