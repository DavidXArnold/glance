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

	core "gitlab.com/davidxarnold/glance/pkg/core"
	glanceutil "gitlab.com/davidxarnold/glance/pkg/util"
)

// fetchGPUData builds the live GPU view: one row per GPU pool (model and
// accelerator type), one per GPU node, and one per pending GPU pod, followed
// by findings, separated by blank rows.
func fetchGPUData(ctx context.Context, lister clusterLister) ([]string, [][]string, error) {
	header := []string{"NAME", headerGPUModel, "STATE", "GPU REQ/ALLOC", headerFree, "GPU PODS", "OTHER PODS"}

	report, err := collectGPUReport(ctx, lister)
	if err != nil {
		return nil, nil, err
	}
	if len(report.Nodes) == 0 {
		return header, [][]string{{"No GPU nodes found", "", "", "", "", "", ""}}, nil
	}

	blank := make([]string, len(header))
	var data [][]string
	for i := range report.Pools {
		p := &report.Pools[i]
		data = append(data, []string{
			"POOL " + core.ShortAcceleratorName(p.Resource),
			p.Model,
			fmt.Sprintf("largest free %d", p.LargestFreeBlock),
			fmt.Sprintf("%d / %d", p.Requests, p.Allocatable),
			fmt.Sprintf("%d", p.Free),
			"", "",
		})
	}

	data = append(data, blank)
	for i := range report.Nodes {
		n := &report.Nodes[i]
		var free int64
		for _, acc := range n.Accelerators {
			free += acc.Free()
		}
		data = append(data, []string{
			n.Name, n.Model, n.State,
			formatAcceleratorRatios(n.Accelerators, ", "),
			fmt.Sprintf("%d", free),
			fmt.Sprintf("%d", n.GPUPods),
			fmt.Sprintf("%d", n.OtherPods),
		})
	}

	if len(report.Pending) > 0 {
		data = append(data, blank)
		for i := range report.Pending {
			p := &report.Pending[i]
			fits := "pending, fits"
			if !p.Fits {
				fits = "pending, no fit"
			}
			data = append(data, []string{
				p.Namespace + "/" + p.Name, "", fits,
				fmt.Sprintf("%d %s", p.Requested, core.ShortAcceleratorName(p.Resource)),
				fmt.Sprintf("largest %d", p.LargestFreeBlock),
				glanceutil.FormatDuration(p.Age), "",
			})
		}
	}

	if len(report.Findings) > 0 {
		data = append(data, blank)
		for _, f := range report.Findings {
			data = append(data, []string{"! " + gpuFindingTitles[f.Kind], f.Subject, f.Message, "", "", "", ""})
		}
	}
	return header, data, nil
}
