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

package core

import (
	"sort"

	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

// EfficiencyGroup selects what one row of an efficiency report stands for.
type EfficiencyGroup string

// Efficiency report groupings.
const (
	GroupByWorkload  EfficiencyGroup = "workload"
	GroupByPod       EfficiencyGroup = "pod"
	GroupByNamespace EfficiencyGroup = "namespace"
)

// Efficiency finding kinds.
const (
	FindingCPUOver         = "cpu-over-provisioned"
	FindingCPUUnder        = "cpu-under-provisioned"
	FindingCPUNearLimit    = "cpu-near-limit"
	FindingCPUNoRequest    = "cpu-no-request"
	FindingMemoryOver      = "memory-over-provisioned"
	FindingMemoryUnder     = "memory-under-provisioned"
	FindingMemoryNearLimit = "memory-near-limit"
	FindingMemoryNoRequest = "memory-no-request"
)

// Thresholds for efficiency findings. The absolute minimums keep tiny
// workloads (a 10m request using 1m) from being reported.
const (
	overProvisionedPercent  = 20.0
	underProvisionedPercent = 100.0
	nearLimitPercent        = 90

	minUnusedMillicores = 100
	minUnusedBytes      = 128 << 20
	minExcessMillicores = 10
	minExcessBytes      = 16 << 20
)

// ResourceEfficiency compares usage with requests for one resource, in
// millicores for CPU and bytes for memory. Only pods with metrics count.
type ResourceEfficiency struct {
	// Usage and Requests cover pods that request this resource.
	Usage    int64
	Requests int64
	// Unused is the request left idle, summed per pod so that one pod
	// exceeding its request does not hide waste in another.
	Unused int64
	// Percent is Usage / Requests, or nil when nothing is requested.
	Percent *float64
	// UnrequestedUsage is the usage of pods that do not request this resource.
	UnrequestedUsage int64
}

// WorkloadEfficiency is one row of an efficiency report.
type WorkloadEfficiency struct {
	Namespace string
	// Kind is the controller kind (Deployment, StatefulSet, ...), or Pod or
	// Namespace.
	Kind string
	Name string
	// Pods counts pods that have not terminated; MeasuredPods those with metrics.
	Pods            int
	MeasuredPods    int
	CPUMillicores   ResourceEfficiency
	MemoryBytes     ResourceEfficiency
	Findings        []string
	cpuNoRequest    bool
	memoryNoRequest bool
	cpuNearLimit    bool
	memoryNearLimit bool
}

// EfficiencyReport compares measured usage with requests.
type EfficiencyReport struct {
	GroupBy EfficiencyGroup
	Rows    []WorkloadEfficiency
	Total   WorkloadEfficiency
}

// BuildEfficiencyReport groups pods and compares their usage with their
// effective requests. Terminated pods are skipped, and pods without metrics
// are counted but otherwise left out, so pending pods do not look like waste.
func BuildEfficiencyReport(
	pods []*v1.Pod, podMetrics *metricsv1beta1.PodMetricsList, by EfficiencyGroup,
) EfficiencyReport {
	metrics := make(map[types.NamespacedName]*metricsv1beta1.PodMetrics)
	if podMetrics != nil {
		for i := range podMetrics.Items {
			m := &podMetrics.Items[i]
			metrics[types.NamespacedName{Namespace: m.Namespace, Name: m.Name}] = m
		}
	}

	type key struct{ namespace, kind, name string }
	groups := make(map[key]*WorkloadEfficiency)
	report := EfficiencyReport{GroupBy: by, Rows: []WorkloadEfficiency{}}
	for _, pod := range pods {
		if pod.Status.Phase == v1.PodSucceeded || pod.Status.Phase == v1.PodFailed {
			continue
		}
		k := key{namespace: pod.Namespace}
		switch by {
		case GroupByNamespace:
			k.kind, k.name = "Namespace", pod.Namespace
		case GroupByPod:
			k.kind, k.name = "Pod", pod.Name
		default:
			k.kind, k.name = podWorkload(pod)
		}
		row := groups[k]
		if row == nil {
			row = &WorkloadEfficiency{Namespace: k.namespace, Kind: k.kind, Name: k.name}
			groups[k] = row
		}
		m := metrics[types.NamespacedName{Namespace: pod.Namespace, Name: pod.Name}]
		row.addPod(pod, m)
		report.Total.addPod(pod, m)
	}

	for _, row := range groups {
		row.finish()
		report.Rows = append(report.Rows, *row)
	}
	report.Total.finish()
	// Findings describe individual rows; cluster-wide they would only repeat them.
	report.Total.Findings = []string{}
	report.Sort(EfficiencySortCPU)
	return report
}

// podWorkload returns the kind and name of the workload that owns a pod. A
// Deployment is recognized from its ReplicaSet's name, which ends in the
// pod's pod-template-hash label, without having to read ReplicaSets.
func podWorkload(pod *v1.Pod) (kind, name string) {
	for i := range pod.OwnerReferences {
		ref := &pod.OwnerReferences[i]
		if ref.Controller == nil || !*ref.Controller {
			continue
		}
		hash := pod.Labels["pod-template-hash"]
		if ref.Kind == "ReplicaSet" && hash != "" {
			if deployment, ok := strings.CutSuffix(ref.Name, "-"+hash); ok {
				return "Deployment", deployment
			}
		}
		return ref.Kind, ref.Name
	}
	return "Pod", pod.Name
}

func (w *WorkloadEfficiency) addPod(pod *v1.Pod, m *metricsv1beta1.PodMetrics) {
	w.Pods++
	if m == nil || len(m.Containers) == 0 {
		return
	}
	w.MeasuredPods++

	usageByContainer := make(map[string]v1.ResourceList, len(m.Containers))
	var cpu, memory int64
	for i := range m.Containers {
		usage := m.Containers[i].Usage
		usageByContainer[m.Containers[i].Name] = usage
		cpu += usage.Cpu().MilliValue()
		memory += usage.Memory().Value()
	}

	requests := PodRequests(pod)
	w.cpuNoRequest = w.CPUMillicores.add(cpu, requests.Cpu().MilliValue()) || w.cpuNoRequest
	w.memoryNoRequest = w.MemoryBytes.add(memory, requests.Memory().Value()) || w.memoryNoRequest

	// Limits apply per container, so compare each with its own. Init
	// containers are included for sidecars; others have no metrics.
	for _, containers := range [][]v1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for i := range containers {
			usage, ok := usageByContainer[containers[i].Name]
			if !ok {
				continue
			}
			limits := containers[i].Resources.Limits
			if nearLimit(usage.Cpu().MilliValue(), limits.Cpu().MilliValue()) {
				w.cpuNearLimit = true
			}
			if nearLimit(usage.Memory().Value(), limits.Memory().Value()) {
				w.memoryNearLimit = true
			}
		}
	}
}

func nearLimit(usage, limit int64) bool {
	return limit > 0 && float64(usage) >= float64(limit)*nearLimitPercent/100
}

// add accounts for one pod and reports whether it lacks a request.
func (r *ResourceEfficiency) add(usage, request int64) (noRequest bool) {
	if request == 0 {
		r.UnrequestedUsage += usage
		return true
	}
	r.Usage += usage
	r.Requests += request
	r.Unused += max(request-usage, 0)
	return false
}

// finish computes percentages and findings once all pods are added.
func (w *WorkloadEfficiency) finish() {
	w.Findings = []string{}
	check := func(r *ResourceEfficiency, noRequest, atLimit bool, minUnused, minExcess int64,
		over, under, near, none string) {
		if r.Requests > 0 {
			pct := float64(r.Usage) / float64(r.Requests) * 100
			r.Percent = &pct
			switch {
			case pct < overProvisionedPercent && r.Unused >= minUnused:
				w.Findings = append(w.Findings, over)
			case pct > underProvisionedPercent && r.Usage-r.Requests >= minExcess:
				w.Findings = append(w.Findings, under)
			}
		}
		if atLimit {
			w.Findings = append(w.Findings, near)
		}
		if noRequest {
			w.Findings = append(w.Findings, none)
		}
	}
	check(&w.CPUMillicores, w.cpuNoRequest, w.cpuNearLimit, minUnusedMillicores, minExcessMillicores,
		FindingCPUOver, FindingCPUUnder, FindingCPUNearLimit, FindingCPUNoRequest)
	check(&w.MemoryBytes, w.memoryNoRequest, w.memoryNearLimit, minUnusedBytes, minExcessBytes,
		FindingMemoryOver, FindingMemoryUnder, FindingMemoryNearLimit, FindingMemoryNoRequest)
}

// EfficiencySort orders efficiency report rows.
type EfficiencySort string

// Efficiency report sort orders.
const (
	EfficiencySortCPU      EfficiencySort = "cpu"      // most unused CPU first
	EfficiencySortMemory   EfficiencySort = "memory"   // most unused memory first
	EfficiencySortFindings EfficiencySort = "findings" // rows with findings first, then unused CPU
	EfficiencySortName     EfficiencySort = "name"     // namespace, then name
)

// Sort orders the report's rows; ties fall back to namespace, name and kind.
func (r *EfficiencyReport) Sort(by EfficiencySort) {
	sort.Slice(r.Rows, func(i, j int) bool {
		a, b := &r.Rows[i], &r.Rows[j]
		if by == EfficiencySortFindings {
			if aHas, bHas := len(a.Findings) > 0, len(b.Findings) > 0; aHas != bHas {
				return aHas
			}
		}
		if by == EfficiencySortMemory && a.MemoryBytes.Unused != b.MemoryBytes.Unused {
			return a.MemoryBytes.Unused > b.MemoryBytes.Unused
		}
		if (by == EfficiencySortCPU || by == EfficiencySortFindings) &&
			a.CPUMillicores.Unused != b.CPUMillicores.Unused {
			return a.CPUMillicores.Unused > b.CPUMillicores.Unused
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Kind < b.Kind
	})
}
