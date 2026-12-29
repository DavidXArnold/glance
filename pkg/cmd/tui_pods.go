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

	log "github.com/sirupsen/logrus"
	v1 "k8s.io/api/core/v1"
)

// podRowData holds data for a single pod row for sorting and limiting.
type podRowData struct {
	summary   *PodSummaryRow
	isRunning bool
	cpuUsage  float64
	memUsage  float64
}

func fetchPodData(
	ctx context.Context,
	namespace string,
	state *LiveState,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := []string{
		headerPod,
		headerCPURequests,
		headerCPUUsage,
		headerMemoryRequests,
		headerMemoryUsage,
		headerStatus,
	}
	if state.showGPU {
		// Insert GPU column before STATUS
		header = append(header[:len(header)-1], headerGPURequests, header[len(header)-1])
	}

	pods, err := state.lister.ListPods(ctx, namespace, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list pods: %w", err)
	}
	// Metrics are best-effort; without them usage shows as n/a.
	podMetrics, err := state.metrics.PodMetrics(ctx, namespace)
	if err != nil {
		log.Debugf("Failed to fetch pod metrics for namespace %q: %v", namespace, err)
	}

	// Shared row builder so that static and live views stay in sync.
	podSummaries := podSummaryRows(pods, podMetrics)

	state.totalPods = len(podSummaries)

	// Sort on cheap keys first, then format only the rows that are shown:
	// formatting every pod dominated this view's cost on large clusters.
	podData := make([]podRowData, len(podSummaries))
	for i := range podSummaries {
		ps := &podSummaries[i]
		podData[i] = podRowData{
			summary:   ps,
			isRunning: ps.Status == string(v1.PodRunning),
			cpuUsage:  usagePercent(ps.CPUUsage.MilliValue(), ps.CPULimit.MilliValue()),
			memUsage:  usagePercent(ps.MemUsage.Value(), ps.MemLimit.Value()),
		}
	}

	// Status sort puts non-running pods (Pending, Failed, etc.) first.
	sortRowsByMode(podData, state.sortMode, func(p *podRowData) rowSortKey {
		return rowSortKey{healthy: p.isRunning, name: p.summary.Name, cpu: p.cpuUsage, mem: p.memUsage}
	})

	// Apply pod limit
	limit := len(podData)
	if state.podLimit > 0 && state.podLimit < limit {
		limit = state.podLimit
	}

	rows := make([][]string, 0, limit)
	metrics := make([]ResourceMetrics, 0, limit)
	for i := 0; i < limit; i++ {
		row, m := formatPodRow(podData[i].summary, state)
		rows = append(rows, row)
		metrics = append(metrics, m)
	}

	return header, rows, metrics, nil
}

// usagePercent returns used as a percentage of limit, or 0 without a limit.
func usagePercent(used, limit int64) float64 {
	if limit <= 0 {
		return 0
	}
	return float64(used) / float64(limit) * 100
}

// formatPodRow formats one pod's row and bar metrics for the live Pods view.
func formatPodRow(ps *PodSummaryRow, state *LiveState) ([]string, ResourceMetrics) {
	raw := state.showRawResources
	row := []string{
		ps.Name,
		formatResourceRatio(ps.CPUReq, ps.CPULimit, false, raw),
		formatUsageRatio(ps.CPUUsage, ps.CPULimit, false, raw, ps.NoUsage),
		formatResourceRatio(ps.MemReq, ps.MemLimit, true, raw),
		formatUsageRatio(ps.MemUsage, ps.MemLimit, true, raw, ps.NoUsage),
	}
	if state.showGPU {
		row = append(row, formatGPURequests(ps.GPUReq, ps.GPULimit))
	}
	row = append(row, getStatusIcon(ps.Status)+ps.Status)

	metrics := ResourceMetrics{
		CPURequest:  float64(ps.CPUReq.MilliValue()) / 1000.0,
		CPULimit:    float64(ps.CPULimit.MilliValue()) / 1000.0,
		CPUUsage:    float64(ps.CPUUsage.MilliValue()) / 1000.0,
		CPUCapacity: float64(ps.CPULimit.MilliValue()) / 1000.0,
		MemRequest:  float64(ps.MemReq.Value()),
		MemLimit:    float64(ps.MemLimit.Value()),
		MemUsage:    float64(ps.MemUsage.Value()),
		MemCapacity: float64(ps.MemLimit.Value()),
		NoUsage:     ps.NoUsage,
	}
	return row, metrics
}
