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
	"fmt"
	"strings"

	"gopkg.in/inf.v0"
	"k8s.io/apimachinery/pkg/api/resource"
)

// formatResourceRatio formats CPU or memory as "used / total" ratio
// For CPU: "10.2 / 17" (cores)
// For memory: "44.7Gi / 66Gi" (binary units)
func formatResourceRatio(used, total *resource.Quantity, isMemory, showRaw bool) string {
	if showRaw {
		// Raw mode: show Kubernetes resource strings
		usedStr := "0"
		totalStr := "0"
		if used != nil && !used.IsZero() {
			usedStr = used.String()
		}
		if total != nil && !total.IsZero() {
			totalStr = total.String()
		}
		return fmt.Sprintf("%s / %s", usedStr, totalStr)
	}

	// Ratio mode: human-readable format
	if isMemory {
		return fmt.Sprintf("%s / %s", formatBytes(used), formatBytes(total))
	}
	return fmt.Sprintf("%s / %s", formatMilliCPU(used), formatMilliCPU(total))
}

// formatUsageRatio formats usage against total like formatResourceRatio, with
// usage as usageNA when it is unknown because no metrics were reported.
func formatUsageRatio(used, total *resource.Quantity, isMemory, showRaw, noUsage bool) string {
	ratio := formatResourceRatio(used, total, isMemory, showRaw)
	if !noUsage {
		return ratio
	}
	_, limit, _ := strings.Cut(ratio, " / ")
	return usageNA + " / " + limit
}

func formatMilliCPU(q *resource.Quantity) string {
	if q == nil || q.IsZero() {
		return "0"
	}
	cores := float64(q.MilliValue()) / 1000.0
	// For values >= 1 core, show as cores
	if cores >= 1.0 {
		return fmt.Sprintf("%.1f", cores)
	}
	// For values < 1 core, show in millicores with 'm' suffix
	return fmt.Sprintf("%dm", q.MilliValue())
}

func formatBytes(q *resource.Quantity) string {
	if q == nil || q.IsZero() {
		return "0"
	}

	bytes := q.Value()
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
	)

	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.2fGi", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.2fMi", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.2fKi", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%dB", bytes)
	}
}

func multiplyQuantity(q *resource.Quantity, multiplier int) *resource.Quantity {
	if q == nil {
		return resource.NewQuantity(0, resource.BinarySI)
	}
	// Multiply exactly: Value() would round 100m up to one whole core.
	product := new(inf.Dec).Mul(q.AsDec(), inf.NewDec(int64(multiplier), 0))
	return resource.NewDecimalQuantity(*product, q.Format)
}
