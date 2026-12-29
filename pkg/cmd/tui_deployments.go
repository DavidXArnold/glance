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

	"k8s.io/client-go/kubernetes"
)

func fetchDeploymentData(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	namespace string,
	showRaw bool,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := []string{
		headerDeployment, headerStatus, headerCPURequests, headerMemoryRequests,
		"REPLICAS", "READY", "AVAILABLE",
	}

	// Use shared aggregation helper so that static and live deployment views stay in sync.
	deploySummaries, err := CollectDeploymentStats(ctx, k8sClient, namespace, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list deployments: %w", err)
	}

	rows := make([][]string, 0, len(deploySummaries))
	metrics := make([]ResourceMetrics, 0, len(deploySummaries))

	for _, ds := range deploySummaries {
		cpuReq := ds.CPUReq
		cpuLimit := ds.CPULimit
		memReq := ds.MemReq
		memLimit := ds.MemLimit

		rows = append(rows, []string{
			ds.Name,
			ds.Status,
			formatResourceRatio(cpuReq, cpuLimit, false, showRaw),
			formatResourceRatio(memReq, memLimit, true, showRaw),
			fmt.Sprintf("%d", ds.Replicas),
			fmt.Sprintf("%d", ds.Ready),
			fmt.Sprintf("%d", ds.Available),
		})

		metrics = append(metrics, ResourceMetrics{
			CPURequest:  float64(cpuReq.MilliValue()) / 1000.0,
			CPULimit:    float64(cpuLimit.MilliValue()) / 1000.0,
			CPUCapacity: float64(cpuLimit.MilliValue()) / 1000.0,
			MemRequest:  float64(memReq.Value()),
			MemLimit:    float64(memLimit.Value()),
			MemCapacity: float64(memLimit.Value()),
			NoUsage:     true, // Deployments don't have direct usage metrics
		})
	}

	return header, rows, metrics, nil
}
