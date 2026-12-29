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
	"sort"

	"k8s.io/client-go/kubernetes"
)

// fetchViewData fetches the header, rows, and per-row metrics for the current view.
func fetchViewData(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	state *LiveState,
) (header []string, data [][]string, metrics []ResourceMetrics, err error) {
	if state.efficiencyActive() {
		header, data, err = fetchEfficiencyData(ctx, state)
		return header, data, nil, err
	}
	switch state.mode {
	case ViewNamespaces:
		return fetchNamespaceData(ctx, state)
	case ViewPods:
		return fetchPodData(ctx, state.selectedNamespace, state)
	case ViewNodes:
		return fetchNodeData(ctx, state)
	case ViewDeployments:
		return fetchDeploymentData(ctx, k8sClient, state.selectedNamespace, state.showRawResources)
	case ViewGPUs:
		header, data, err = fetchGPUData(ctx, state.lister)
		return header, data, nil, err
	}
	return nil, nil, nil, nil
}

// rowSortKey holds the fields that the live view sort modes compare.
type rowSortKey struct {
	healthy  bool
	name     string
	cpu, mem float64
}

// sortRowsByMode sorts rows for a sort mode. Status sort puts unhealthy rows
// first, then orders by CPU usage descending; CPU and memory sort descending.
func sortRowsByMode[T any](data []T, mode SortMode, key func(*T) rowSortKey) {
	switch mode {
	case SortByStatus, SortByName, SortByCPU, SortByMemory:
	default:
		return
	}
	less := func(i, j int) bool {
		a, b := key(&data[i]), key(&data[j])
		switch mode {
		case SortByStatus:
			if a.healthy != b.healthy {
				return !a.healthy
			}
			return a.cpu > b.cpu
		case SortByName:
			return a.name < b.name
		case SortByCPU:
			return a.cpu > b.cpu
		case SortByMemory:
			return a.mem > b.mem
		}
		return false
	}
	sort.Slice(data, less)
}
