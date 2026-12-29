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
	"fmt"
	"sort"
	"sync"

	log "github.com/sirupsen/logrus"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsV1beta1api "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

// nsRowData holds data for a single namespace row for parallel processing.
type nsRowData struct {
	row      []string
	metrics  ResourceMetrics
	cpuUsage float64
}

func fetchNamespaceData(
	ctx context.Context,
	state *LiveState,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := []string{
		headerNamespace,
		headerCPURequests,
		headerCPUUsage,
		headerMemoryRequests,
		headerMemoryUsage,
		headerPods,
	}
	if state.showGPU {
		header = append(header, headerGPURequests)
	}

	namespaces, err := state.lister.ListNamespaces(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list namespaces: %w", err)
	}
	allPods, err := state.lister.ListPods(ctx, metav1.NamespaceAll, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to fetch pods: %w", err)
	}
	// Metrics are best-effort: without them usage shows as n/a.
	allPodMetrics, err := state.metrics.PodMetrics(ctx, metav1.NamespaceAll)
	if err != nil {
		log.Debugf("Failed to fetch pod metrics: %v", err)
		allPodMetrics = nil // the client may return an empty list with the error
	}

	// Group pods by namespace
	podsByNS := make(map[string][]*v1.Pod)
	for _, pod := range allPods {
		podsByNS[pod.Namespace] = append(podsByNS[pod.Namespace], pod)
	}

	// Group metrics by namespace+pod
	metricsByPod := make(map[string]*metricsV1beta1api.PodMetrics)
	if allPodMetrics != nil {
		for i := range allPodMetrics.Items {
			pm := &allPodMetrics.Items[i]
			key := pm.Namespace + "/" + pm.Name
			metricsByPod[key] = pm
		}
	}

	// Process namespaces in parallel
	nsData := make([]nsRowData, len(namespaces))
	var wg sync.WaitGroup
	sem := make(chan struct{}, state.maxConcurrent)

	for i, ns := range namespaces {
		wg.Add(1)
		go func(idx int, ns string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			nsData[idx] = processNamespacePods(
				ns, podsByNS[ns], metricsByPod, state,
			)
		}(i, ns)
	}
	wg.Wait()

	// Sort based on sort mode
	switch state.sortMode {
	case SortByName:
		sort.Slice(nsData, func(i, j int) bool {
			return nsData[i].row[0] < nsData[j].row[0]
		})
	case SortByCPU:
		sort.Slice(nsData, func(i, j int) bool {
			return nsData[i].cpuUsage > nsData[j].cpuUsage
		})
	default:
		// Default: sort by name
		sort.Slice(nsData, func(i, j int) bool {
			return nsData[i].row[0] < nsData[j].row[0]
		})
	}

	// Build final rows and metrics
	rows := make([][]string, 0, len(nsData))
	metrics := make([]ResourceMetrics, 0, len(nsData))
	namespaceList := make([]string, 0, len(nsData))
	for _, nd := range nsData {
		rows = append(rows, nd.row)
		if allPodMetrics == nil {
			// Not even empty namespaces can be summarized without metrics.
			nd.metrics.NoUsage = true
		}
		metrics = append(metrics, nd.metrics)
		namespaceList = append(namespaceList, nd.row[0])
	}

	// Store namespace list for navigation
	state.namespaceList = namespaceList

	// Ensure selected index is within bounds
	if state.selectedNamespaceIndex >= len(namespaceList) {
		state.selectedNamespaceIndex = 0
	}

	return header, rows, metrics, nil
}

// processNamespacePods aggregates resource usage for all pods in a single namespace.
func processNamespacePods(
	nsName string,
	pods []*v1.Pod,
	metricsByPod map[string]*metricsV1beta1api.PodMetrics,
	state *LiveState,
) nsRowData {
	cpuReq := resource.NewMilliQuantity(0, resource.DecimalSI)
	cpuLimit := resource.NewMilliQuantity(0, resource.DecimalSI)
	memReq := resource.NewQuantity(0, resource.BinarySI)
	memLimit := resource.NewQuantity(0, resource.BinarySI)
	cpuUsage := resource.NewMilliQuantity(0, resource.DecimalSI)
	memUsage := resource.NewQuantity(0, resource.BinarySI)
	gpuReq := resource.NewQuantity(0, resource.DecimalSI)
	gpuLimit := resource.NewQuantity(0, resource.DecimalSI)

	// Usage is unknown only if pods should be using something and none of
	// them has metrics.
	measured, unmeasured := 0, 0
	for _, pod := range pods {
		// Effective requests/limits as the scheduler computes them (init
		// containers, sidecars, overhead and pod-level resources included).
		r := effectivePodResources(pod)
		cpuReq.Add(r.cpuReq)
		cpuLimit.Add(r.cpuLimit)
		memReq.Add(r.memReq)
		memLimit.Add(r.memLimit)
		gpuReq.Add(r.gpuReq)
		gpuLimit.Add(r.gpuLimit)

		key := pod.Namespace + "/" + pod.Name
		if pm, ok := metricsByPod[key]; ok {
			measured++
			for _, container := range pm.Containers {
				cpuUsage.Add(container.Usage[v1.ResourceCPU])
				memUsage.Add(container.Usage[v1.ResourceMemory])
			}
		} else if !podFinished(pod) {
			unmeasured++
		}
	}
	noUsage := measured == 0 && unmeasured > 0

	cpuUsagePct := float64(0)
	if cpuLimit.MilliValue() > 0 {
		cpuUsagePct = float64(cpuUsage.MilliValue()) / float64(cpuLimit.MilliValue()) * 100
	}

	row := []string{
		nsName,
		formatResourceRatio(cpuReq, cpuLimit, false, state.showRawResources),
		formatUsageRatio(cpuUsage, cpuLimit, false, state.showRawResources, noUsage),
		formatResourceRatio(memReq, memLimit, true, state.showRawResources),
		formatUsageRatio(memUsage, memLimit, true, state.showRawResources, noUsage),
		fmt.Sprintf("%d", len(pods)),
	}
	if state.showGPU {
		if gpuReq.Value() > 0 || gpuLimit.Value() > 0 {
			row = append(row, fmt.Sprintf("%d / %d", gpuReq.Value(), gpuLimit.Value()))
		} else {
			row = append(row, "—")
		}
	}

	metrics := ResourceMetrics{
		CPURequest:  float64(cpuReq.MilliValue()) / 1000.0,
		CPULimit:    float64(cpuLimit.MilliValue()) / 1000.0,
		CPUUsage:    float64(cpuUsage.MilliValue()) / 1000.0,
		CPUCapacity: float64(cpuLimit.MilliValue()) / 1000.0,
		MemRequest:  float64(memReq.Value()),
		MemLimit:    float64(memLimit.Value()),
		MemUsage:    float64(memUsage.Value()),
		MemCapacity: float64(memLimit.Value()),
		NoUsage:     noUsage,
	}

	return nsRowData{
		row:      row,
		metrics:  metrics,
		cpuUsage: cpuUsagePct,
	}
}
