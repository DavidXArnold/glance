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
	core "gitlab.com/davidxarnold/glance/pkg/core"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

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
